package management

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/node"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/repo"
)

// fakePushIngestStore 只实现管理器用到的存储面。
type fakePushIngestStore struct {
	rows      []gbmodels.GbZLMPushIngest
	nextID    uint64
	queryErr  error
	createErr error
}

func (f *fakePushIngestStore) Create(_ context.Context, row *gbmodels.GbZLMPushIngest) error {
	if f.createErr != nil {
		return f.createErr
	}
	f.nextID++
	row.ID = f.nextID
	f.rows = append(f.rows, *row)
	return nil
}

func (f *fakePushIngestStore) GetByID(_ context.Context, id uint64) (*gbmodels.GbZLMPushIngest, error) {
	for _, row := range f.rows {
		if row.ID == id {
			copied := row
			return &copied, nil
		}
	}
	return nil, repo.ErrPushIngestNotFound
}

func (f *fakePushIngestStore) GetByIdentity(_ context.Context, nodeID int64, app, stream string) (*gbmodels.GbZLMPushIngest, error) {
	if f.queryErr != nil {
		return nil, f.queryErr
	}
	for _, row := range f.rows {
		if row.NodeID == nodeID && row.App == app && row.Stream == stream {
			copied := row
			return &copied, nil
		}
	}
	return nil, repo.ErrPushIngestNotFound
}

func (f *fakePushIngestStore) List(_ context.Context, filter repo.PushIngestFilter) ([]gbmodels.GbZLMPushIngest, error) {
	if f.queryErr != nil {
		return nil, f.queryErr
	}
	return f.rows, nil
}

func (f *fakePushIngestStore) UpdateMeta(_ context.Context, id uint64, meta repo.PushIngestMeta) (*gbmodels.GbZLMPushIngest, error) {
	for i := range f.rows {
		if f.rows[i].ID == id {
			f.rows[i].Name = meta.Name
			f.rows[i].Enabled = meta.Enabled
			f.rows[i].EnableAudio = meta.EnableAudio
			f.rows[i].RecordEnabled = meta.RecordEnabled
			copied := f.rows[i]
			return &copied, nil
		}
	}
	return nil, repo.ErrPushIngestNotFound
}

func (f *fakePushIngestStore) UpdateSecret(_ context.Context, id uint64, secret string) (*gbmodels.GbZLMPushIngest, error) {
	for i := range f.rows {
		if f.rows[i].ID == id {
			f.rows[i].Secret = secret
			copied := f.rows[i]
			return &copied, nil
		}
	}
	return nil, repo.ErrPushIngestNotFound
}

func (f *fakePushIngestStore) Delete(_ context.Context, id uint64) error {
	for i := range f.rows {
		if f.rows[i].ID == id {
			f.rows = append(f.rows[:i], f.rows[i+1:]...)
			return nil
		}
	}
	return repo.ErrPushIngestNotFound
}

type fakePushIngestNodes struct {
	nodes   []*node.Node
	configs map[int64]node.ServerConfig
}

func (f fakePushIngestNodes) List() []*node.Node { return f.nodes }

func (f fakePushIngestNodes) ServerConfig(_ context.Context, nodeID int64) (node.ServerConfig, error) {
	if cfg, ok := f.configs[nodeID]; ok {
		return cfg, nil
	}
	return node.ServerConfig{}, errors.New("not configured")
}

func newPushIngestTestManager(store PushIngestStore) *PushIngestManager {
	return newPushIngestTestManagerWithMedia(store, nil)
}

func newPushIngestTestManagerWithMedia(store PushIngestStore, media PushIngestMediaReader) *PushIngestManager {
	nodes := fakePushIngestNodes{
		nodes: []*node.Node{{ID: 7, Name: "节点 7", Host: "10.0.0.7", State: node.StateActive}},
		configs: map[int64]node.ServerConfig{
			7: {RTMPPort: 11935, RTMPEnabled: true, RTSPPort: 10554, RTSPEnabled: true, HTTPPort: 11980},
		},
	}
	return NewPushIngestManager(store, nodes, media, nil, nil)
}

func TestPushIngestAuthorizePublishKeepsUnregisteredStreamsOpen(t *testing.T) {
	manager := newPushIngestTestManager(&fakePushIngestStore{})
	decision, err := manager.AuthorizePublish(context.Background(), 7, "live", "unknown", "whatever")
	require.NoError(t, err)
	// 没登记过 = 历史行为放行，否则升级当天所有既有推流会被一起挡掉。
	require.False(t, decision.Configured)
	require.True(t, decision.Allowed)
	// 未登记不能下发媒体开关，否则一次陌生推流就改掉 ZLM 的全局默认。
	require.False(t, decision.ApplyProtocol)
}

func TestPushIngestAuthorizePublishRequiresTheRegisteredKey(t *testing.T) {
	store := &fakePushIngestStore{}
	manager := newPushIngestTestManager(store)
	created, err := manager.Create(context.Background(), 1, PushIngestCreateInput{OwnerDeptID: 7, NodeID: 7, App: "live", Stream: "cam-1"})
	require.NoError(t, err)
	require.NotEmpty(t, created.Secret)

	decision, err := manager.AuthorizePublish(context.Background(), 7, "live", "cam-1", created.Secret)
	require.NoError(t, err)
	require.True(t, decision.Configured)
	require.True(t, decision.Allowed)
	require.True(t, decision.ApplyProtocol)

	decision, err = manager.AuthorizePublish(context.Background(), 7, "live", "cam-1", "wrong")
	require.NoError(t, err)
	require.True(t, decision.Configured)
	require.False(t, decision.Allowed)
	require.False(t, decision.ApplyProtocol, "密钥不对时不能下发媒体开关")

	// 别的节点上的同名流不受影响。
	decision, err = manager.AuthorizePublish(context.Background(), 8, "live", "cam-1", created.Secret)
	require.NoError(t, err)
	require.True(t, decision.Allowed)
}

func TestPushIngestAuthorizePublishDeniesDisabledAndFailsClosedOnErrors(t *testing.T) {
	store := &fakePushIngestStore{}
	manager := newPushIngestTestManager(store)
	created, err := manager.Create(context.Background(), 1, PushIngestCreateInput{OwnerDeptID: 7, NodeID: 7, App: "live", Stream: "cam-1"})
	require.NoError(t, err)

	disabled := false
	_, err = manager.Update(context.Background(), created.ID, PushIngestPatch{Enabled: &disabled})
	require.NoError(t, err)
	decision, err := manager.AuthorizePublish(context.Background(), 7, "live", "cam-1", created.Secret)
	require.NoError(t, err)
	require.True(t, decision.Configured)
	require.False(t, decision.Allowed, "停用后即使密钥正确也必须拒绝")

	broken := newPushIngestTestManager(&fakePushIngestStore{queryErr: errors.New("db down")})
	decision, err = broken.AuthorizePublish(context.Background(), 7, "live", "cam-1", "k")
	require.Error(t, err)
	require.False(t, decision.Allowed, "查不到就必须拒绝，不能在鉴权失效时放行")
}

func TestPushIngestResetSecretInvalidatesTheOldAddress(t *testing.T) {
	manager := newPushIngestTestManager(&fakePushIngestStore{})
	created, err := manager.Create(context.Background(), 1, PushIngestCreateInput{OwnerDeptID: 7, NodeID: 7, App: "live", Stream: "cam-1"})
	require.NoError(t, err)
	require.Contains(t, created.RTMPURL, "?key="+created.Secret)

	reset, err := manager.ResetSecret(context.Background(), created.ID)
	require.NoError(t, err)
	require.NotEqual(t, created.Secret, reset.Secret)
	require.Contains(t, reset.RTMPURL, "?key="+reset.Secret)

	decision, err := manager.AuthorizePublish(context.Background(), 7, "live", "cam-1", created.Secret)
	require.NoError(t, err)
	require.False(t, decision.Allowed, "重置后旧密钥必须立刻失效")
}

func TestPushIngestBuildsBothProtocolsWithTheNodePorts(t *testing.T) {
	manager := newPushIngestTestManager(&fakePushIngestStore{})
	created, err := manager.Create(context.Background(), 1, PushIngestCreateInput{OwnerDeptID: 7, NodeID: 7, App: "live", Stream: "cam-1"})
	require.NoError(t, err)
	require.Equal(t, "rtmp://10.0.0.7:11935/live/cam-1?key="+created.Secret, created.RTMPURL)
	require.Equal(t, "rtsp://10.0.0.7:10554/live/cam-1?key="+created.Secret, created.RTSPURL)
	require.True(t, created.PortsProbed)
}

func TestPushIngestFallsBackToZLMDefaultPortsWhenNodeConfigIsUnreadable(t *testing.T) {
	nodes := fakePushIngestNodes{nodes: []*node.Node{{ID: 9, Name: "节点 9", Host: "10.0.0.9", State: node.StateActive}}}
	manager := NewPushIngestManager(&fakePushIngestStore{}, nodes, nil, nil, nil)
	created, err := manager.Create(context.Background(), 1, PushIngestCreateInput{OwnerDeptID: 7, NodeID: 9, App: "live", Stream: "cam-9"})
	require.NoError(t, err)
	// 端口读不到时用 ZLM 默认值，并且必须标记出来，界面上要提示。
	require.True(t, strings.HasPrefix(created.RTMPURL, "rtmp://10.0.0.9:1935/live/cam-9?key="))
	require.False(t, created.PortsProbed)
}

func TestPushIngestRejectsIdentitiesThatWouldBreakTheAddress(t *testing.T) {
	manager := newPushIngestTestManager(&fakePushIngestStore{})
	// ⛔ 中文、空格、URL 保留字符、点号都会被拼进推流地址的路径：
	//    拼出来的地址看着正常、对方推上来却 404，界面上完全看不出问题。
	for _, stream := range []string{"", "a/b", "a b", "a?b", "a&b", "摄像头", "cam#1", "cam%1", "cam.1"} {
		_, err := manager.Create(context.Background(), 1, PushIngestCreateInput{OwnerDeptID: 7, NodeID: 7, App: "live", Stream: stream})
		require.Error(t, err, "stream=%q 必须被拒绝", stream)
	}
	// app 留空时按惯例落到 live。
	created, err := manager.Create(context.Background(), 1, PushIngestCreateInput{OwnerDeptID: 7, NodeID: 7, Stream: "cam-2"})
	require.NoError(t, err)
	require.Equal(t, PushIngestDefaultApp, created.App)
	// 字母、数字、下划线、连字符是允许的，别把正常名字一起挡掉。
	_, err = manager.Create(context.Background(), 1, PushIngestCreateInput{OwnerDeptID: 7, NodeID: 7, App: "live", Stream: "CAM_01-room"})
	require.NoError(t, err)
}

func TestPushIngestRejectsReservedAppsAndNonASCIIAppNames(t *testing.T) {
	manager := newPushIngestTestManager(&fakePushIngestStore{})
	for _, app := range []string{"rtp", "talk", "直播"} {
		_, err := manager.Create(context.Background(), 1, PushIngestCreateInput{OwnerDeptID: 7, NodeID: 7, App: app, Stream: "cam-1"})
		require.Error(t, err, "app=%q 必须被拒绝", app)
	}
}

func TestPushIngestRejectsDuplicateIdentityOnTheSameNode(t *testing.T) {
	manager := newPushIngestTestManager(&fakePushIngestStore{})
	_, err := manager.Create(context.Background(), 1, PushIngestCreateInput{OwnerDeptID: 7, NodeID: 7, App: "live", Stream: "cam-1"})
	require.NoError(t, err)
	_, err = manager.Create(context.Background(), 1, PushIngestCreateInput{OwnerDeptID: 7, NodeID: 7, App: "live", Stream: "cam-1"})
	require.Error(t, err)
}

// fakePushIngestMedia 模拟 getMediaList：只回 filters 里匹配的那几条。
type fakePushIngestMedia struct {
	items map[int64][]zlm.MediaInfo
	err   error
}

func (f fakePushIngestMedia) GetMediaListFiltered(_ context.Context, nodeID int64, filter zlm.MediaFilter) ([]zlm.MediaInfo, error) {
	if f.err != nil {
		return nil, f.err
	}
	matched := make([]zlm.MediaInfo, 0, len(f.items[nodeID]))
	for _, item := range f.items[nodeID] {
		if filter.App != "" && item.App != filter.App {
			continue
		}
		if filter.Stream != "" && item.Stream != filter.Stream {
			continue
		}
		matched = append(matched, item)
	}
	return matched, nil
}

func TestPushIngestListMarksOnlyTheStreamsZLMIsActuallyCarrying(t *testing.T) {
	store := &fakePushIngestStore{}
	media := fakePushIngestMedia{items: map[int64][]zlm.MediaInfo{
		7: {
			// 同一路流在 getMediaList 里有多条 schema，取第一条即可。
			{Schema: "rtmp", App: "live", Stream: "cam-1", TotalReaderCount: 2, BytesSpeed: 1024, AliveSecond: 30},
			{Schema: "flv", App: "live", Stream: "cam-1", TotalReaderCount: 2},
		},
	}}
	manager := newPushIngestTestManagerWithMedia(store, media)
	_, err := manager.Create(context.Background(), 1, PushIngestCreateInput{OwnerDeptID: 7, NodeID: 7, App: "live", Stream: "cam-1"})
	require.NoError(t, err)
	_, err = manager.Create(context.Background(), 1, PushIngestCreateInput{OwnerDeptID: 7, NodeID: 7, App: "live", Stream: "cam-2"})
	require.NoError(t, err)

	views, err := manager.List(context.Background(), PushIngestListQuery{FullAccess: true})
	require.NoError(t, err)
	require.Len(t, views, 2)
	byStream := map[string]PushIngestView{}
	for _, view := range views {
		byStream[view.Stream] = view
	}
	// 正在推的那路：在线、带观看数与码率。
	require.True(t, byStream["cam-1"].Online)
	require.Equal(t, 2, byStream["cam-1"].ReaderCount)
	require.EqualValues(t, 1024, byStream["cam-1"].BytesSpeed)
	require.EqualValues(t, 30, byStream["cam-1"].LiveSecs)
	// 登记了但没人推的那路：必须明确是离线，不能沿用「登记过就算在线」。
	require.False(t, byStream["cam-2"].Online)
}

func TestPushIngestListSurvivesAnUnreachableNode(t *testing.T) {
	store := &fakePushIngestStore{}
	manager := newPushIngestTestManagerWithMedia(store, fakePushIngestMedia{err: errors.New("node down")})
	_, err := manager.Create(context.Background(), 1, PushIngestCreateInput{OwnerDeptID: 7, NodeID: 7, App: "live", Stream: "cam-1"})
	require.NoError(t, err)

	// 节点读不到运行态只是「看不到流」，不能把整个列表打成 500。
	views, err := manager.List(context.Background(), PushIngestListQuery{FullAccess: true})
	require.NoError(t, err)
	require.Len(t, views, 1)
	require.False(t, views[0].Online)
	require.NotEmpty(t, views[0].RTMPURL)
}

func TestPushIngestViewCarriesPlaybackURLsForThePlatformPlayer(t *testing.T) {
	manager := newPushIngestTestManagerWithMedia(&fakePushIngestStore{}, nil)
	created, err := manager.Create(context.Background(), 1, PushIngestCreateInput{OwnerDeptID: 7, NodeID: 7, App: "live", Stream: "cam-1"})
	require.NoError(t, err)
	require.NotNil(t, created.PlaybackURLs.WSFLV)
	require.Equal(t, "ws://10.0.0.7:11980/live/cam-1.live.flv", *created.PlaybackURLs.WSFLV)
	// 播放地址不能带密钥：那是推流方用的凭据，平台自己播放走 on_play 不校验。
	require.NotContains(t, *created.PlaybackURLs.WSFLV, "key=")
}

func TestPushIngestOmitsPlaybackURLsWhenPortsWereNotProbed(t *testing.T) {
	nodes := fakePushIngestNodes{nodes: []*node.Node{{ID: 9, Name: "节点 9", Host: "10.0.0.9", State: node.StateActive}}}
	manager := NewPushIngestManager(&fakePushIngestStore{}, nodes, nil, nil, nil)
	created, err := manager.Create(context.Background(), 1, PushIngestCreateInput{OwnerDeptID: 7, NodeID: 9, App: "live", Stream: "cam-9"})
	require.NoError(t, err)
	// 兜底端口拼不出可用的 http-flv，宁可不给地址也不给一个必然打不开的。
	require.Nil(t, created.PlaybackURLs.WSFLV)
	require.False(t, created.PortsProbed)
}

// fakePushIngestCloser 记录被要求断开的流，并可指定返回条数或错误。
type fakePushIngestCloser struct {
	closed int
	err    error
	calls  []string
}

func (f *fakePushIngestCloser) CloseAppStream(_ context.Context, nodeID int64, app, stream string) (int, error) {
	f.calls = append(f.calls, strings.Join([]string{nodeIDString(nodeID), app, stream}, "/"))
	if f.err != nil {
		return 0, f.err
	}
	return f.closed, nil
}

func newPushIngestStopTestManager(store PushIngestStore, closer PushIngestStreamCloser) *PushIngestManager {
	nodes := fakePushIngestNodes{
		nodes: []*node.Node{{ID: 7, Name: "节点 7", Host: "10.0.0.7", State: node.StateActive}},
		configs: map[int64]node.ServerConfig{
			7: {RTMPPort: 11935, RTMPEnabled: true, HTTPPort: 11980},
		},
	}
	return NewPushIngestManager(store, nodes, nil, closer, nil)
}

// 断开必须精确落在登记的那条身份上：同名的流在别的节点上不该被连带关掉。
func TestPushIngestStopClosesExactlyTheRegisteredStream(t *testing.T) {
	store := &fakePushIngestStore{}
	closer := &fakePushIngestCloser{closed: 2}
	manager := newPushIngestStopTestManager(store, closer)
	created, err := manager.Create(context.Background(), 1, PushIngestCreateInput{OwnerDeptID: 7, NodeID: 7, App: "live", Stream: "cam-1"})
	require.NoError(t, err)

	result, err := manager.StopStream(context.Background(), created.ID)
	require.NoError(t, err)
	require.True(t, result.Closed)
	require.Equal(t, []string{"7/live/cam-1"}, closer.calls)
}

// 点下去时对方已经自己断了：这不是失败，界面刷新一下状态就对了。
func TestPushIngestStopReportsStreamAlreadyGone(t *testing.T) {
	store := &fakePushIngestStore{}
	manager := newPushIngestStopTestManager(store, &fakePushIngestCloser{closed: 0})
	created, err := manager.Create(context.Background(), 1, PushIngestCreateInput{OwnerDeptID: 7, NodeID: 7, App: "live", Stream: "cam-1"})
	require.NoError(t, err)

	result, err := manager.StopStream(context.Background(), created.ID)
	require.NoError(t, err)
	require.False(t, result.Closed)
}

// 节点连不上必须报错：假装成功会让用户以为流已经断了，实际还在推。
func TestPushIngestStopSurfacesUpstreamFailure(t *testing.T) {
	store := &fakePushIngestStore{}
	manager := newPushIngestStopTestManager(store, &fakePushIngestCloser{err: errors.New("node down")})
	created, err := manager.Create(context.Background(), 1, PushIngestCreateInput{OwnerDeptID: 7, NodeID: 7, App: "live", Stream: "cam-1"})
	require.NoError(t, err)

	_, err = manager.StopStream(context.Background(), created.ID)
	require.Error(t, err)
}

// 没装配断开能力时宁可报「服务不可用」，也不能静默返回成功。
func TestPushIngestStopWithoutCloserIsUnavailable(t *testing.T) {
	manager := newPushIngestTestManager(&fakePushIngestStore{})
	_, err := manager.StopStream(context.Background(), 1)
	require.Error(t, err)
}

// 新建时音频默认开、录制默认关：不能让人建一条接入就悄悄开始占磁盘。
func TestPushIngestCreateDefaultsKeepAudioAndSkipRecording(t *testing.T) {
	manager := newPushIngestTestManager(&fakePushIngestStore{})
	created, err := manager.Create(context.Background(), 1, PushIngestCreateInput{OwnerDeptID: 7, NodeID: 7, App: "live", Stream: "cam-1"})
	require.NoError(t, err)
	require.True(t, created.EnableAudio)
	require.False(t, created.RecordEnabled)
}

// 开关必须真的流到 on_publish 的决策里，否则页面上的勾选框只是个装饰。
func TestPushIngestMediaSwitchesReachThePublishDecision(t *testing.T) {
	manager := newPushIngestTestManager(&fakePushIngestStore{})
	audioOff, recordOn := false, true
	created, err := manager.Create(context.Background(), 1, PushIngestCreateInput{OwnerDeptID: 7,
		NodeID: 7, App: "live", Stream: "cam-1", EnableAudio: &audioOff, RecordEnabled: recordOn,
	})
	require.NoError(t, err)
	require.False(t, created.EnableAudio)
	require.True(t, created.RecordEnabled)

	decision, err := manager.AuthorizePublish(context.Background(), 7, "live", "cam-1", created.Secret)
	require.NoError(t, err)
	require.True(t, decision.ApplyProtocol)
	require.False(t, decision.EnableAudio, "关音频要传到 ZLM")
	require.True(t, decision.EnableMP4, "开录制要传到 ZLM")
}

func TestPushIngestUpdateTogglesMediaSwitches(t *testing.T) {
	manager := newPushIngestTestManager(&fakePushIngestStore{})
	created, err := manager.Create(context.Background(), 1, PushIngestCreateInput{OwnerDeptID: 7, NodeID: 7, App: "live", Stream: "cam-1"})
	require.NoError(t, err)
	require.True(t, created.EnableAudio)

	audioOff, recordOn := false, true
	updated, err := manager.Update(context.Background(), created.ID, PushIngestPatch{
		EnableAudio: &audioOff, RecordEnabled: &recordOn,
	})
	require.NoError(t, err)
	require.False(t, updated.EnableAudio)
	require.True(t, updated.RecordEnabled)
	// 只改开关不能顺手把备注或启用状态清掉。
	require.Equal(t, created.Name, updated.Name)
	require.True(t, updated.Enabled)

	decision, err := manager.AuthorizePublish(context.Background(), 7, "live", "cam-1", created.Secret)
	require.NoError(t, err)
	require.False(t, decision.EnableAudio)
	require.True(t, decision.EnableMP4)
}
