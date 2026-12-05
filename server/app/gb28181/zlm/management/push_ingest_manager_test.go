package management

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"

	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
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

func (f *fakePushIngestStore) UpdateMeta(_ context.Context, id uint64, name string, enabled bool) (*gbmodels.GbZLMPushIngest, error) {
	for i := range f.rows {
		if f.rows[i].ID == id {
			f.rows[i].Name = name
			f.rows[i].Enabled = enabled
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
	nodes := fakePushIngestNodes{
		nodes: []*node.Node{{ID: 7, Name: "节点 7", Host: "10.0.0.7", State: node.StateActive}},
		configs: map[int64]node.ServerConfig{
			7: {RTMPPort: 11935, RTMPEnabled: true, RTSPPort: 10554, RTSPEnabled: true},
		},
	}
	return NewPushIngestManager(store, nodes)
}

func TestPushIngestAuthorizePublishKeepsUnregisteredStreamsOpen(t *testing.T) {
	manager := newPushIngestTestManager(&fakePushIngestStore{})
	configured, allowed, err := manager.AuthorizePublish(context.Background(), 7, "live", "unknown", "whatever")
	require.NoError(t, err)
	// 没登记过 = 历史行为放行，否则升级当天所有既有推流会被一起挡掉。
	require.False(t, configured)
	require.True(t, allowed)
}

func TestPushIngestAuthorizePublishRequiresTheRegisteredKey(t *testing.T) {
	store := &fakePushIngestStore{}
	manager := newPushIngestTestManager(store)
	created, err := manager.Create(context.Background(), 1, PushIngestCreateInput{NodeID: 7, App: "live", Stream: "cam-1"})
	require.NoError(t, err)
	require.NotEmpty(t, created.Secret)

	configured, allowed, err := manager.AuthorizePublish(context.Background(), 7, "live", "cam-1", created.Secret)
	require.NoError(t, err)
	require.True(t, configured)
	require.True(t, allowed)

	configured, allowed, err = manager.AuthorizePublish(context.Background(), 7, "live", "cam-1", "wrong")
	require.NoError(t, err)
	require.True(t, configured)
	require.False(t, allowed)

	// 别的节点上的同名流不受影响。
	_, allowed, err = manager.AuthorizePublish(context.Background(), 8, "live", "cam-1", created.Secret)
	require.NoError(t, err)
	require.True(t, allowed)
}

func TestPushIngestAuthorizePublishDeniesDisabledAndFailsClosedOnErrors(t *testing.T) {
	store := &fakePushIngestStore{}
	manager := newPushIngestTestManager(store)
	created, err := manager.Create(context.Background(), 1, PushIngestCreateInput{NodeID: 7, App: "live", Stream: "cam-1"})
	require.NoError(t, err)

	disabled := false
	_, err = manager.Update(context.Background(), created.ID, PushIngestPatch{Enabled: &disabled})
	require.NoError(t, err)
	configured, allowed, err := manager.AuthorizePublish(context.Background(), 7, "live", "cam-1", created.Secret)
	require.NoError(t, err)
	require.True(t, configured)
	require.False(t, allowed, "停用后即使密钥正确也必须拒绝")

	broken := newPushIngestTestManager(&fakePushIngestStore{queryErr: errors.New("db down")})
	_, allowed, err = broken.AuthorizePublish(context.Background(), 7, "live", "cam-1", "k")
	require.Error(t, err)
	require.False(t, allowed, "查不到就必须拒绝，不能在鉴权失效时放行")
}

func TestPushIngestResetSecretInvalidatesTheOldAddress(t *testing.T) {
	manager := newPushIngestTestManager(&fakePushIngestStore{})
	created, err := manager.Create(context.Background(), 1, PushIngestCreateInput{NodeID: 7, App: "live", Stream: "cam-1"})
	require.NoError(t, err)
	require.Contains(t, created.RTMPURL, "?key="+created.Secret)

	reset, err := manager.ResetSecret(context.Background(), created.ID)
	require.NoError(t, err)
	require.NotEqual(t, created.Secret, reset.Secret)
	require.Contains(t, reset.RTMPURL, "?key="+reset.Secret)

	_, allowed, err := manager.AuthorizePublish(context.Background(), 7, "live", "cam-1", created.Secret)
	require.NoError(t, err)
	require.False(t, allowed, "重置后旧密钥必须立刻失效")
}

func TestPushIngestBuildsBothProtocolsWithTheNodePorts(t *testing.T) {
	manager := newPushIngestTestManager(&fakePushIngestStore{})
	created, err := manager.Create(context.Background(), 1, PushIngestCreateInput{NodeID: 7, App: "live", Stream: "cam-1"})
	require.NoError(t, err)
	require.Equal(t, "rtmp://10.0.0.7:11935/live/cam-1?key="+created.Secret, created.RTMPURL)
	require.Equal(t, "rtsp://10.0.0.7:10554/live/cam-1?key="+created.Secret, created.RTSPURL)
	require.True(t, created.PortsProbed)
}

func TestPushIngestFallsBackToZLMDefaultPortsWhenNodeConfigIsUnreadable(t *testing.T) {
	nodes := fakePushIngestNodes{nodes: []*node.Node{{ID: 9, Name: "节点 9", Host: "10.0.0.9", State: node.StateActive}}}
	manager := NewPushIngestManager(&fakePushIngestStore{}, nodes)
	created, err := manager.Create(context.Background(), 1, PushIngestCreateInput{NodeID: 9, App: "live", Stream: "cam-9"})
	require.NoError(t, err)
	// 端口读不到时用 ZLM 默认值，并且必须标记出来，界面上要提示。
	require.True(t, strings.HasPrefix(created.RTMPURL, "rtmp://10.0.0.9:1935/live/cam-9?key="))
	require.False(t, created.PortsProbed)
}

func TestPushIngestRejectsIdentitiesThatWouldBreakTheAddress(t *testing.T) {
	manager := newPushIngestTestManager(&fakePushIngestStore{})
	for _, stream := range []string{"", "a/b", "a b", "a?b", "a&b"} {
		_, err := manager.Create(context.Background(), 1, PushIngestCreateInput{NodeID: 7, App: "live", Stream: stream})
		require.Error(t, err, "stream=%q 必须被拒绝", stream)
	}
	// app 留空时按惯例落到 live。
	created, err := manager.Create(context.Background(), 1, PushIngestCreateInput{NodeID: 7, Stream: "cam-2"})
	require.NoError(t, err)
	require.Equal(t, PushIngestDefaultApp, created.App)
}

func TestPushIngestRejectsDuplicateIdentityOnTheSameNode(t *testing.T) {
	manager := newPushIngestTestManager(&fakePushIngestStore{})
	_, err := manager.Create(context.Background(), 1, PushIngestCreateInput{NodeID: 7, App: "live", Stream: "cam-1"})
	require.NoError(t, err)
	_, err = manager.Create(context.Background(), 1, PushIngestCreateInput{NodeID: 7, App: "live", Stream: "cam-1"})
	require.Error(t, err)
}
