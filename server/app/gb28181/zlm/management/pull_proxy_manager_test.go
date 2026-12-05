package management_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"

	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/management"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/node"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/repo"
)

type fakePullExecutor struct {
	added    []zlm.StreamProxyRequest
	addNodes []int64
	deleted  []string
	listed   map[int64][]zlm.StreamProxyInfo
	addErr   error
	listErr  error
	nextKey  string
}

func (f *fakePullExecutor) AddPull(_ context.Context, nodeID int64, request zlm.StreamProxyRequest) (*zlm.ProxyCreateResult, error) {
	if f.addErr != nil {
		return nil, f.addErr
	}
	f.added = append(f.added, request)
	f.addNodes = append(f.addNodes, nodeID)
	key := f.nextKey
	if key == "" {
		key = "__defaultVhost__/" + request.App + "/" + request.Stream
	}
	return &zlm.ProxyCreateResult{Key: key}, nil
}

func (f *fakePullExecutor) AddPush(context.Context, int64, zlm.StreamPusherProxyRequest) (*zlm.ProxyCreateResult, error) {
	return nil, errors.New("not implemented")
}

func (f *fakePullExecutor) ListPull(_ context.Context, nodeID int64, _ ...string) ([]zlm.StreamProxyInfo, error) {
	if f.listErr != nil {
		return nil, f.listErr
	}
	return f.listed[nodeID], nil
}

func (f *fakePullExecutor) ListPush(context.Context, int64, ...string) ([]zlm.StreamPusherProxyInfo, error) {
	return nil, nil
}

func (f *fakePullExecutor) DeletePull(_ context.Context, nodeID int64, key string) (*zlm.ProxyDeleteResult, error) {
	f.deleted = append(f.deleted, key)
	// 真实 ZLM 删掉之后列表里就没有这条了；假执行器必须跟着清，
	// 否则「停止后 present=false」永远验不出来。
	if items, ok := f.listed[nodeID]; ok {
		kept := make([]zlm.StreamProxyInfo, 0, len(items))
		for _, item := range items {
			if item.Key != key {
				kept = append(kept, item)
			}
		}
		f.listed[nodeID] = kept
	}
	return &zlm.ProxyDeleteResult{Key: key, Hit: true}, nil
}

func (f *fakePullExecutor) DeletePush(context.Context, int64, string) (*zlm.ProxyDeleteResult, error) {
	return nil, errors.New("not implemented")
}

type fakePullNodes struct {
	nodes []*node.Node
}

func (f fakePullNodes) List() []*node.Node { return f.nodes }

func (f fakePullNodes) ServerConfig(context.Context, int64) (node.ServerConfig, error) {
	return node.ServerConfig{HTTPPort: 8080, HLSEnabled: true}, nil
}

// newPullProxyManager 建一个跑在内存库上的管理器。
// depts 可选：不传时列表只出兜底文案，测部门名时传 fakeDeptNames。
func newPullProxyManager(t *testing.T, depts ...management.DeptNameSource) (*management.PullProxyManager, *fakePullExecutor, *gorm.DB) {
	t.Helper()
	db, err := gorm.Open(sqlite.Open("file:"+t.Name()+"?mode=memory&cache=shared"), &gorm.Config{})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&gbmodels.GbZLMPullProxy{}, &gbmodels.GbZLMManagedResource{}))

	var deptSource management.DeptNameSource
	if len(depts) > 0 {
		deptSource = depts[0]
	}
	executor := &fakePullExecutor{}
	nodes := fakePullNodes{nodes: []*node.Node{{ID: 3, Name: "node-a", State: node.StateActive}}}
	manager := management.NewPullProxyManager(
		executor,
		repo.NewManagedResourceRepo(db),
		repo.NewPullProxyRepo(db),
		nodes,
		deptSource,
	)
	return manager, executor, db
}

func TestPullProxyStreamIDIsStablePerSourceURL(t *testing.T) {
	first := management.PullProxyStreamID("rtsp://user:pass@192.168.1.10:554/Streaming/Channels/101")
	again := management.PullProxyStreamID("rtsp://user:pass@192.168.1.10:554/Streaming/Channels/101")
	other := management.PullProxyStreamID("rtsp://user:pass@192.168.1.11:554/Streaming/Channels/101")

	require.Equal(t, first, again, "同一地址必须永远生成同一个流 ID")
	require.NotEqual(t, first, other)
	require.Len(t, first, len(management.PullProxyStreamPrefix)+8)
	require.Regexp(t, `^pull_[0-9a-f]{8}$`, first)
}

func TestPullProxyCreateWritesConfigAndUsesPlatformPolicy(t *testing.T) {
	manager, executor, db := newPullProxyManager(t)
	created, err := manager.Create(context.Background(), 42, management.PullProxyCreateInput{OwnerDeptID: 7,
		NodeID: 3, SourceURL: "rtsp://admin:secret@192.168.1.10:554/Streaming/Channels/101",
		TimeoutSec: 12, RTPType: 1, NoneReader: gbmodels.PullProxyNoneReaderKeep, RetryCount: -1,
		EnableAudio: true,
	})
	require.NoError(t, err)
	require.Equal(t, management.PullProxyApp, created.App)
	require.Equal(t, management.PullProxyStreamID("rtsp://admin:secret@192.168.1.10:554/Streaming/Channels/101"), created.Stream)
	require.True(t, created.Enabled)

	require.Len(t, executor.added, 1)
	request := executor.added[0]
	require.Equal(t, int64(3), executor.addNodes[0])
	require.Equal(t, -1, request.RetryCount)
	require.Equal(t, 1, request.RTPType)
	require.Equal(t, float64(12), request.TimeoutSec)
	// auto_close 恒为 0：关不关由平台在 hook 里决定，ZLM 不能自己关。
	require.NotNil(t, request.AutoClose)
	require.Equal(t, 0, *request.AutoClose)
	require.NotNil(t, request.EnableAudio)
	require.Equal(t, 1, *request.EnableAudio)
	require.NotNil(t, request.EnableMP4)
	require.Equal(t, 0, *request.EnableMP4)

	var stored gbmodels.GbZLMPullProxy
	require.NoError(t, db.First(&stored).Error)
	require.Equal(t, uint64(42), stored.CreatedBy)
	require.Equal(t, "rtsp://admin:secret@192.168.1.10:554/Streaming/Channels/101", stored.SourceURL)

	// 列表对外必须脱敏：口令不能回到浏览器。
	require.NotContains(t, created.SourceURL, "secret")
	require.Contains(t, created.SourceURL, "admin:******@")
}

func TestPullProxyCreateRejectsDuplicateSourceOnSameNode(t *testing.T) {
	manager, _, _ := newPullProxyManager(t)
	input := management.PullProxyCreateInput{OwnerDeptID: 7, NodeID: 3, SourceURL: "rtsp://192.168.1.10:554/live", TimeoutSec: 10}
	_, err := manager.Create(context.Background(), 1, input)
	require.NoError(t, err)

	_, err = manager.Create(context.Background(), 1, input)
	require.Error(t, err)
}

func TestPullProxyNoneReaderDecisionFollowsStoredPolicy(t *testing.T) {
	manager, _, _ := newPullProxyManager(t)
	ctx := context.Background()

	keep, err := manager.Create(ctx, 1, management.PullProxyCreateInput{OwnerDeptID: 7,
		NodeID: 3, SourceURL: "rtsp://192.168.1.10:554/keep", TimeoutSec: 10,
		NoneReader: gbmodels.PullProxyNoneReaderKeep,
	})
	require.NoError(t, err)
	onDemand, err := manager.Create(ctx, 1, management.PullProxyCreateInput{OwnerDeptID: 7,
		NodeID: 3, SourceURL: "rtsp://192.168.1.10:554/ondemand", TimeoutSec: 10,
		NoneReader: gbmodels.PullProxyNoneReaderOnDemand,
	})
	require.NoError(t, err)

	decision, err := manager.NoneReaderDecision(ctx, 3, management.PullProxyApp, keep.Stream)
	require.NoError(t, err)
	require.True(t, decision, "keep 策略必须保流")

	decision, err = manager.NoneReaderDecision(ctx, 3, management.PullProxyApp, onDemand.Stream)
	require.NoError(t, err)
	require.False(t, decision, "ondemand 策略必须关流")

	// 未登记的流不改变平台原有行为。
	decision, err = manager.NoneReaderDecision(ctx, 3, management.PullProxyApp, "pull_00000000")
	require.NoError(t, err)
	require.False(t, decision)
}

func TestPullProxyRestoreSkipsDisabledAndRebuildsEnabled(t *testing.T) {
	manager, executor, _ := newPullProxyManager(t)
	ctx := context.Background()
	created, err := manager.Create(ctx, 1, management.PullProxyCreateInput{OwnerDeptID: 7,
		NodeID: 3, SourceURL: "rtsp://192.168.1.10:554/live", TimeoutSec: 10,
	})
	require.NoError(t, err)

	// 停用后不应被按需重拉。
	_, err = manager.SetEnabled(ctx, created.ID, false)
	require.NoError(t, err)
	handled, err := manager.Restore(ctx, 3, management.PullProxyApp, created.Stream)
	require.NoError(t, err)
	require.False(t, handled)

	// 重新启用后，on_stream_not_found 能把它拉起来。
	_, err = manager.SetEnabled(ctx, created.ID, true)
	require.NoError(t, err)
	handled, err = manager.Restore(ctx, 3, management.PullProxyApp, created.Stream)
	require.NoError(t, err)
	require.True(t, handled)
	require.NotEmpty(t, executor.added)
}

func TestPullProxyListMergesRuntimeStatePerNode(t *testing.T) {
	manager, executor, _ := newPullProxyManager(t)
	ctx := context.Background()
	created, err := manager.Create(ctx, 1, management.PullProxyCreateInput{OwnerDeptID: 7,
		NodeID: 3, SourceURL: "rtsp://192.168.1.10:554/live", TimeoutSec: 10,
	})
	require.NoError(t, err)

	executor.listed = map[int64][]zlm.StreamProxyInfo{
		3: {{
			Key: "__defaultVhost__/pull/" + created.Stream, Status: 0, StatusStr: "ok",
			LiveSecs: 30, TotalReaderCount: 2, BytesSpeed: 1024,
			Src: &zlm.ProxyMediaTuple{VHost: "__defaultVhost__", App: management.PullProxyApp, Stream: created.Stream},
		}},
	}
	views, err := manager.List(ctx, management.PullProxyListQuery{FullAccess: true})
	require.NoError(t, err)
	require.Len(t, views, 1)
	require.True(t, views[0].Present)
	require.True(t, views[0].Online)
	require.Equal(t, 2, views[0].ReaderCount)
	require.Equal(t, "node-a", views[0].NodeName)
	require.NotEmpty(t, views[0].PlaybackURLs.HTTPFLV)
}

func TestPullProxyListKeepsRowWhenNodeIsUnreachable(t *testing.T) {
	manager, executor, _ := newPullProxyManager(t)
	ctx := context.Background()
	_, err := manager.Create(ctx, 1, management.PullProxyCreateInput{OwnerDeptID: 7,
		NodeID: 3, SourceURL: "rtsp://192.168.1.10:554/live", TimeoutSec: 10,
	})
	require.NoError(t, err)

	executor.listErr = errors.New("node down")
	views, err := manager.List(ctx, management.PullProxyListQuery{FullAccess: true})
	require.NoError(t, err)
	require.Len(t, views, 1, "节点不可达不能把配置行从列表里抹掉")
	require.False(t, views[0].Present)
	require.False(t, views[0].Online)
}

func TestPullProxyCreateCanSaveWithoutPulling(t *testing.T) {
	manager, executor, _ := newPullProxyManager(t)
	disabled := false
	created, err := manager.Create(context.Background(), 1, management.PullProxyCreateInput{OwnerDeptID: 7,
		NodeID: 3, SourceURL: "rtsp://192.168.1.10:554/later", TimeoutSec: 10, Enabled: &disabled,
	})
	require.NoError(t, err)
	require.False(t, created.Enabled)
	require.Empty(t, executor.added, "关闭启用时不应向 ZLM 发起拉流")
	require.False(t, created.Present)
}

// 源拉不通时必须给 4xx + 人话原因：这条曾经是 500 internal_error，
// 把「摄像头拒了密码」报成「平台挂了」，排查方向直接被带偏。
func TestPullProxyCreateMapsUpstreamRefusalToClientError(t *testing.T) {
	manager, executor, db := newPullProxyManager(t)
	executor.addErr = fmt.Errorf("%w: addStreamProxy code=-1 msg=DESCRIBE:401 Unauthorized", zlm.ErrIngressRejected)

	_, err := manager.Create(context.Background(), 1, management.PullProxyCreateInput{OwnerDeptID: 7,
		NodeID: 3, SourceURL: "rtsp://admin:Tudou%401997@192.168.10.203:554/Streaming/Channels/101", TimeoutSec: 10,
	})
	require.Error(t, err)

	typed, ok := management.AsManagementError(err)
	require.True(t, ok)
	require.Equal(t, management.CodeUpstreamRejected, typed.Code)
	require.Equal(t, http.StatusUnprocessableEntity, typed.HTTPStatus())
	require.Contains(t, typed.Message, "拒绝认证", "要直接告诉用户是凭据被拒，不是平台故障")
	require.Contains(t, typed.Message, "401 Unauthorized", "原始原因要保留，便于排查")

	var count int64
	require.NoError(t, db.Model(&gbmodels.GbZLMPullProxy{}).Count(&count).Error)
	require.Zero(t, count, "拉流失败不能落库")
}

// 传输层/响应残缺仍按内部错误处理，不能伪装成「用户填错了」。
func TestPullProxyCreateKeepsInternalErrorForMalformedResponse(t *testing.T) {
	manager, executor, _ := newPullProxyManager(t)
	executor.addErr = fmt.Errorf("%w: addStreamProxy 缺少 data.key", zlm.ErrIngressResponse)

	_, err := manager.Create(context.Background(), 1, management.PullProxyCreateInput{OwnerDeptID: 7,
		NodeID: 3, SourceURL: "rtsp://admin:secret@192.168.1.10:554/live", TimeoutSec: 10,
	})
	require.Error(t, err)

	typed, ok := management.AsManagementError(err)
	require.True(t, ok)
	require.Equal(t, management.CodeInternal, typed.Code)
	require.Equal(t, http.StatusInternalServerError, typed.HTTPStatus())
}

// 表格上直接切「音频 / 录制」走的是更新接口：必须拆掉旧代理重建，
// 且其余配置不能被这次局部改动冲掉（前端会把整份可编辑配置带回来）。
func TestPullProxyUpdateRebuildsWhenAudioToggled(t *testing.T) {
	manager, executor, db := newPullProxyManager(t)
	created, err := manager.Create(context.Background(), 1, management.PullProxyCreateInput{OwnerDeptID: 7,
		NodeID: 3, SourceURL: "rtsp://admin:secret@192.168.1.10:554/Streaming/Channels/101", TimeoutSec: 10,
	})
	require.NoError(t, err)
	require.Len(t, executor.added, 1)

	// 让假执行器「看见」ZLM 上已有的代理，否则拆旧那一步会被跳过（真实环境里它是存在的）
	executor.listed = map[int64][]zlm.StreamProxyInfo{
		3: {{Key: "__defaultVhost__/pull/" + created.Stream, Src: &zlm.ProxyMediaTuple{App: management.PullProxyApp, Stream: created.Stream}}},
	}

	_, err = manager.Update(context.Background(), created.ID, management.PullProxyPatch{
		TimeoutSec: 10, RTPType: 0, NoneReader: gbmodels.PullProxyNoneReaderKeep, RetryCount: 0, EnableAudio: true,
	})
	require.NoError(t, err)

	require.Len(t, executor.deleted, 1, "改音频必须先把旧代理拆掉")
	require.Len(t, executor.added, 2, "拆完要按新参数重新拉流")
	rebuilt := executor.added[1]
	require.NotNil(t, rebuilt.EnableAudio)
	require.Equal(t, 1, *rebuilt.EnableAudio)
	require.NotNil(t, rebuilt.EnableMP4)
	require.Equal(t, 0, *rebuilt.EnableMP4, "只切音频不能把录制一起打开")
	require.Equal(t, float64(10), rebuilt.TimeoutSec, "其余配置要原样带过去")
	require.Equal(t, 0, rebuilt.RTPType)

	var stored gbmodels.GbZLMPullProxy
	require.NoError(t, db.First(&stored, created.ID).Error)
	require.True(t, stored.EnableAudio)
}

// 「停止」只清运行态：ZLM 侧代理对象删掉（所有观看者立刻断开），
// 配置与启用状态都不动 —— 否则停一次就要重新建一遍配置。
func TestPullProxyStopStreamRemovesProxyButKeepsConfig(t *testing.T) {
	manager, executor, db := newPullProxyManager(t)
	ctx := context.Background()
	created, err := manager.Create(ctx, 1, management.PullProxyCreateInput{OwnerDeptID: 7,
		NodeID: 3, SourceURL: "rtsp://admin:secret@192.168.1.10:554/Streaming/Channels/101", TimeoutSec: 10,
	})
	require.NoError(t, err)
	require.Len(t, executor.added, 1)

	// 让假执行器「看见」ZLM 上已有的代理，否则删除那一步会被跳过
	executor.listed = map[int64][]zlm.StreamProxyInfo{
		3: {{Key: "__defaultVhost__/pull/" + created.Stream, TotalReaderCount: 3,
			Src: &zlm.ProxyMediaTuple{App: management.PullProxyApp, Stream: created.Stream}}},
	}

	view, err := manager.StopStream(ctx, created.ID)
	require.NoError(t, err)
	require.Len(t, executor.deleted, 1, "停止必须把 ZLM 侧代理对象删掉，否则观看者断不开")
	// ⛔ 不能只关流：代理对象留着会让列表显示成「拉流失败」，而且没有人再拉
	require.False(t, view.Present)

	var stored gbmodels.GbZLMPullProxy
	require.NoError(t, db.First(&stored, created.ID).Error)
	require.True(t, stored.Enabled, "停止不是停用，配置仍然是启用的")
	require.Equal(t, created.Stream, stored.Stream)
}

// 停止之后点播放：按配置把流重新拉起来，且不需要先把「启用」打开。
func TestPullProxyStartStreamRebuildsWithoutTouchingEnabled(t *testing.T) {
	manager, executor, db := newPullProxyManager(t)
	ctx := context.Background()
	created, err := manager.Create(ctx, 1, management.PullProxyCreateInput{OwnerDeptID: 7,
		NodeID: 3, SourceURL: "rtsp://admin:secret@192.168.1.10:554/Streaming/Channels/101", TimeoutSec: 10,
	})
	require.NoError(t, err)

	_, err = manager.StopStream(ctx, created.ID)
	require.NoError(t, err)
	executor.deleted = nil
	executor.added = nil

	view, err := manager.StartStream(ctx, created.ID)
	require.NoError(t, err)
	require.Len(t, executor.added, 1, "启动要重新 addStreamProxy")
	require.NotNil(t, view)

	var stored gbmodels.GbZLMPullProxy
	require.NoError(t, db.First(&stored, created.ID).Error)
	require.True(t, stored.Enabled)
}

// 已停用的代理不允许「启动」：那是启用该做的事，混在一起会绕开 enabled 语义。
func TestPullProxyStartStreamRejectsDisabledProxy(t *testing.T) {
	manager, _, _ := newPullProxyManager(t)
	ctx := context.Background()
	created, err := manager.Create(ctx, 1, management.PullProxyCreateInput{OwnerDeptID: 7,
		NodeID: 3, SourceURL: "rtsp://admin:secret@192.168.1.10:554/Streaming/Channels/101", TimeoutSec: 10,
	})
	require.NoError(t, err)
	_, err = manager.SetEnabled(ctx, created.ID, false)
	require.NoError(t, err)

	_, err = manager.StartStream(ctx, created.ID)
	require.Error(t, err)
	var validationErr *management.ValidationError
	require.ErrorAs(t, err, &validationErr)
	require.Equal(t, management.CodeInvalidRequest, validationErr.Code)
}

// 流已经在跑时，点播放（StartStream）不许删+建。
//
// ⛔⛔ 列表里的「未拉流」可能是过期数据。无条件 rebuild 会把正在看的人全部踢掉，
// 而播放器紧接着去握手，正好撞在重建窗口里 ⇒ websocketError（2026-12-05 实测）。
func TestPullProxyStartStreamKeepsRunningProxy(t *testing.T) {
	manager, executor, _ := newPullProxyManager(t)
	ctx := context.Background()
	created, err := manager.Create(ctx, 1, management.PullProxyCreateInput{OwnerDeptID: 7,
		NodeID: 3, SourceURL: "rtsp://admin:secret@192.168.1.10:554/Streaming/Channels/101", TimeoutSec: 10,
	})
	require.NoError(t, err)
	executor.added = nil
	executor.deleted = nil
	executor.listed = map[int64][]zlm.StreamProxyInfo{
		3: {{Key: "__defaultVhost__/pull/" + created.Stream, Status: 0, StatusStr: "success",
			Src: &zlm.ProxyMediaTuple{App: management.PullProxyApp, Stream: created.Stream}}},
	}

	view, err := manager.StartStream(ctx, created.ID)
	require.NoError(t, err)
	require.True(t, view.Online)
	require.Empty(t, executor.deleted, "流活着时不许删代理")
	require.Empty(t, executor.added, "流活着时不许重建")
}

// hook 的 on_stream_not_found 在流活着时同样不能重建。
//
// flv / hls / rtsp 每个协议各会来一次这个 hook，晚到的那次一旦重建，
// 正在看的人立刻断流 —— 日志里 rtsp regist=true 紧跟 regist=false 就是这么来的。
func TestPullProxyRestoreLeavesRunningStreamAlone(t *testing.T) {
	manager, executor, _ := newPullProxyManager(t)
	ctx := context.Background()
	created, err := manager.Create(ctx, 1, management.PullProxyCreateInput{OwnerDeptID: 7,
		NodeID: 3, SourceURL: "rtsp://admin:secret@192.168.1.10:554/Streaming/Channels/101", TimeoutSec: 10,
	})
	require.NoError(t, err)
	executor.added = nil
	executor.deleted = nil
	executor.listed = map[int64][]zlm.StreamProxyInfo{
		3: {{Key: "__defaultVhost__/pull/" + created.Stream, Status: 0,
			Src: &zlm.ProxyMediaTuple{App: management.PullProxyApp, Stream: created.Stream}}},
	}

	handled, err := manager.Restore(ctx, 3, management.PullProxyApp, created.Stream)
	require.NoError(t, err)
	require.True(t, handled)
	require.Empty(t, executor.deleted)
	require.Empty(t, executor.added)
}

// 代理对象还在但最近一次拉流失败（status != 0）时，Restore 必须重建，
// 否则断掉的流永远等不到人拉。
func TestPullProxyRestoreRebuildsDeadProxy(t *testing.T) {
	manager, executor, _ := newPullProxyManager(t)
	ctx := context.Background()
	created, err := manager.Create(ctx, 1, management.PullProxyCreateInput{OwnerDeptID: 7,
		NodeID: 3, SourceURL: "rtsp://admin:secret@192.168.1.10:554/Streaming/Channels/101", TimeoutSec: 10,
	})
	require.NoError(t, err)
	executor.added = nil
	executor.deleted = nil
	executor.listed = map[int64][]zlm.StreamProxyInfo{
		3: {{Key: "__defaultVhost__/pull/" + created.Stream, Status: -1, StatusStr: "connect failed",
			Src: &zlm.ProxyMediaTuple{App: management.PullProxyApp, Stream: created.Stream}}},
	}

	handled, err := manager.Restore(ctx, 3, management.PullProxyApp, created.Stream)
	require.NoError(t, err)
	require.True(t, handled)
	require.Len(t, executor.deleted, 1, "死掉的代理要删掉才能重建")
	require.Len(t, executor.added, 1)
}
