package management

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/gb28181/playurl"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/node"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/repo"
)

const (
	// PushIngestDefaultApp 与 ZLM 的惯例一致；国标流用 rtp、预览用 live，
	// 第三方推流默认落在 live。
	PushIngestDefaultApp = "live"

	pushIngestSecretBytes    = 18 // 24 个 base64url 字符，够用且好念
	pushIngestMaxNameRunes   = 64
	pushIngestMaxAppRunes    = 64
	pushIngestMaxStreamRunes = 128

	// 节点配置读不到时的兜底端口。ZLM 默认值，界面会标注「端口未探测」。
	pushIngestFallbackRTMPPort = 1935
	pushIngestFallbackRTSPPort = 554
)

// PushIngestNodeSource 与拉流代理共用同一个节点源（节点快照 + 媒体端口缓存），
// 端口只能来自 ZLM 运行时，不能从节点表推断。
type PushIngestNodeSource = PullProxyNodeSource

// PushIngestStore 是管理器需要的最小存储面。
// ⛔ 用接口而不是 *repo.PushIngestRepo：密钥校验是安全判定，必须能脱离数据库单测。
type PushIngestStore interface {
	Create(ctx context.Context, row *gbmodels.GbZLMPushIngest) error
	GetByID(ctx context.Context, id uint64) (*gbmodels.GbZLMPushIngest, error)
	GetByIdentity(ctx context.Context, nodeID int64, app, stream string) (*gbmodels.GbZLMPushIngest, error)
	List(ctx context.Context, filter repo.PushIngestFilter) ([]gbmodels.GbZLMPushIngest, error)
	UpdateMeta(ctx context.Context, id uint64, name string, enabled bool) (*gbmodels.GbZLMPushIngest, error)
	UpdateSecret(ctx context.Context, id uint64, secret string) (*gbmodels.GbZLMPushIngest, error)
	Delete(ctx context.Context, id uint64) error
}

// PushIngestManager 管理「推流接入」：给一路 app/stream 配固定密钥并下发推流地址。
//
// ⛔ 这里不创建任何 ZLM 对象：ZLM 天生在监听 RTMP/RTSP 端口，推流地址是固定形态，
// 平台要做的只有「把地址发出去」和「在 on_publish 里校验」。
type PushIngestManager struct {
	config     PushIngestStore
	nodes      PushIngestNodeSource
	clock      func() time.Time
	randReader interface{ Read([]byte) (int, error) }
}

func NewPushIngestManager(config PushIngestStore, nodes PushIngestNodeSource) *PushIngestManager {
	return &PushIngestManager{config: config, nodes: nodes, clock: time.Now, randReader: rand.Reader}
}

// PushIngestCreateInput 是登记一路推流接入的可写字段。
type PushIngestCreateInput struct {
	NodeID int64  `json:"nodeId"`
	App    string `json:"app"`
	Stream string `json:"stream"`
	Name   string `json:"name"`
}

// PushIngestPatch 只允许改备注与启用状态：
// 节点、app、stream 是身份，密钥有单独的重置入口。
type PushIngestPatch struct {
	Name    string `json:"name"`
	Enabled *bool  `json:"enabled"`
}

// PushIngestView 是列表返回的形状。密钥与完整地址一并返回 —— 这个页面的
// 核心用途就是「把地址复制给推流方」，藏起来等于不能用。
type PushIngestView struct {
	ID        uint64 `json:"id"`
	NodeID    int64  `json:"nodeId"`
	NodeName  string `json:"nodeName"`
	App       string `json:"app"`
	Stream    string `json:"stream"`
	Name      string `json:"name"`
	Secret    string `json:"secret"`
	Enabled   bool   `json:"enabled"`
	CreatedBy uint64 `json:"createdBy"`
	CreatedAt int64  `json:"createdAt"`

	// RTMPURL / RTSPURL 已带 ?key=。节点没开对应协议时为空串。
	RTMPURL string `json:"rtmpUrl"`
	RTSPURL string `json:"rtspUrl"`
	// PortsProbed 为 false 表示节点端口没读到，地址用了 ZLM 默认端口。
	PortsProbed bool `json:"portsProbed"`
}

// PushIngestListQuery 是跨节点列表的查询条件。
type PushIngestListQuery struct {
	NodeID  int64
	Keyword string
}

func (m *PushIngestManager) List(ctx context.Context, query PushIngestListQuery) ([]PushIngestView, error) {
	if m == nil || m.config == nil {
		return nil, NewServiceUnavailableError("", "push ingest service is not configured")
	}
	rows, err := m.config.List(ctx, repo.PushIngestFilter{NodeID: query.NodeID, Keyword: query.Keyword})
	if err != nil {
		return nil, err
	}
	nodes := m.nodeIndex()
	// 端口按节点取一次，避免每行都打一遍 getServerConfig。
	configs := make(map[int64]pushIngestPorts, len(nodes))
	views := make([]PushIngestView, 0, len(rows))
	for _, row := range rows {
		mediaNode := nodes[row.NodeID]
		view := PushIngestView{
			ID: row.ID, NodeID: row.NodeID, App: row.App, Stream: row.Stream,
			Name: row.Name, Secret: row.Secret, Enabled: row.Enabled,
			CreatedBy: row.CreatedBy, CreatedAt: row.CreatedAt.UnixMilli(),
		}
		if mediaNode != nil {
			view.NodeName = mediaNode.Name
			ports, ok := configs[row.NodeID]
			if !ok {
				ports = m.serverConfig(ctx, row.NodeID)
				configs[row.NodeID] = ports
			}
			view.RTMPURL, view.RTSPURL, view.PortsProbed = buildPushIngestURLs(mediaNode, ports, row.App, row.Stream, row.Secret)
		}
		views = append(views, view)
	}
	return views, nil
}

func (m *PushIngestManager) Create(ctx context.Context, actorUserID uint64, in PushIngestCreateInput) (*PushIngestView, error) {
	if m == nil || m.config == nil {
		return nil, NewServiceUnavailableError("", "push ingest service is not configured")
	}
	if actorUserID == 0 {
		return nil, NewValidationError(map[string]string{"actor": "is required"})
	}
	if in.NodeID <= 0 {
		return nil, NewValidationError(map[string]string{"nodeId": "is required"})
	}
	mediaNode := m.nodeIndex()[in.NodeID]
	if mediaNode == nil {
		return nil, NewValidationError(map[string]string{"nodeId": "节点不存在"})
	}
	if !mediaNode.IsActive() {
		return nil, NewValidationError(map[string]string{"nodeId": "节点当前不可用"})
	}
	app, stream, name, err := normalizePushIngestFields(in.App, in.Stream, in.Name)
	if err != nil {
		return nil, err
	}
	if _, err := m.config.GetByIdentity(ctx, in.NodeID, app, stream); err == nil {
		return nil, NewValidationError(map[string]string{"stream": "该节点下已登记过同名的推流地址"})
	} else if !errors.Is(err, repo.ErrPushIngestNotFound) {
		return nil, err
	}
	secret, err := m.newSecret()
	if err != nil {
		return nil, NewInternalError(nodeIDString(in.NodeID), "推流密钥生成失败", err)
	}
	row := &gbmodels.GbZLMPushIngest{
		NodeID: in.NodeID, App: app, Stream: stream, Name: name,
		Secret: secret, Enabled: true, CreatedBy: actorUserID,
	}
	if err := m.config.Create(ctx, row); err != nil {
		if errors.Is(err, repo.ErrPushIngestConflict) {
			return nil, NewValidationError(map[string]string{"stream": "该节点下已登记过同名的推流地址"})
		}
		return nil, err
	}
	view := m.viewOf(*row, mediaNode, m.serverConfig(ctx, in.NodeID))
	return &view, nil
}

func (m *PushIngestManager) Update(ctx context.Context, id uint64, patch PushIngestPatch) (*PushIngestView, error) {
	if m == nil || m.config == nil {
		return nil, NewServiceUnavailableError("", "push ingest service is not configured")
	}
	current, err := m.config.GetByID(ctx, id)
	if err != nil {
		return nil, pushIngestRowError(err)
	}
	enabled := current.Enabled
	if patch.Enabled != nil {
		enabled = *patch.Enabled
	}
	name := strings.TrimSpace(patch.Name)
	if utf8.RuneCountInString(name) > pushIngestMaxNameRunes {
		return nil, NewValidationError(map[string]string{"name": "备注过长"})
	}
	updated, err := m.config.UpdateMeta(ctx, id, name, enabled)
	if err != nil {
		return nil, pushIngestRowError(err)
	}
	view := m.viewOf(*updated, m.nodeIndex()[updated.NodeID], m.serverConfig(ctx, updated.NodeID))
	return &view, nil
}

// ResetSecret 换一个密钥。旧地址立刻失效，调用方要把新地址重新发出去。
func (m *PushIngestManager) ResetSecret(ctx context.Context, id uint64) (*PushIngestView, error) {
	if m == nil || m.config == nil {
		return nil, NewServiceUnavailableError("", "push ingest service is not configured")
	}
	secret, err := m.newSecret()
	if err != nil {
		return nil, NewInternalError("", "推流密钥生成失败", err)
	}
	updated, err := m.config.UpdateSecret(ctx, id, secret)
	if err != nil {
		return nil, pushIngestRowError(err)
	}
	view := m.viewOf(*updated, m.nodeIndex()[updated.NodeID], m.serverConfig(ctx, updated.NodeID))
	return &view, nil
}

func (m *PushIngestManager) Delete(ctx context.Context, id uint64) error {
	if m == nil || m.config == nil {
		return NewServiceUnavailableError("", "push ingest service is not configured")
	}
	if err := m.config.Delete(ctx, id); err != nil {
		return pushIngestRowError(err)
	}
	return nil
}

// AuthorizePublish 供 on_publish 钩子校验推流密钥。
//
// 返回 configured=false 表示这路 app/stream 没有登记过 —— 保持历史行为放行，
// 否则升级当天所有既有推流会被一起挡掉。
// 登记过但停用、或密钥不匹配一律拒绝；数据库出错也拒绝（fail-closed）。
func (m *PushIngestManager) AuthorizePublish(ctx context.Context, nodeID int64, app, stream, key string) (configured bool, allowed bool, err error) {
	if m == nil || m.config == nil || nodeID <= 0 {
		return false, true, nil
	}
	row, err := m.config.GetByIdentity(ctx, nodeID, app, stream)
	if errors.Is(err, repo.ErrPushIngestNotFound) {
		return false, true, nil
	}
	if err != nil {
		return true, false, err
	}
	if !row.Enabled {
		return true, false, nil
	}
	// 定长比较，避免按字节提前返回泄露前缀。
	return true, subtle.ConstantTimeCompare([]byte(row.Secret), []byte(key)) == 1, nil
}

func (m *PushIngestManager) nodeIndex() map[int64]*node.Node {
	if m == nil || m.nodes == nil {
		return map[int64]*node.Node{}
	}
	nodes := m.nodes.List()
	index := make(map[int64]*node.Node, len(nodes))
	for _, candidate := range nodes {
		if candidate != nil {
			index[candidate.ID] = candidate
		}
	}
	return index
}

// pushIngestPorts 把「端口」与「端口是不是真的读到了」绑在一起。
// ⛔ 两者必须分开：兜底端口能拼出地址，但那个地址不一定连得上，
// 界面要能据此提示「端口未探测」。
type pushIngestPorts struct {
	cfg    node.ServerConfig
	probed bool
}

// serverConfig 读节点媒体端口；读不到时用 ZLM 默认值兜底并标记 probed=false。
func (m *PushIngestManager) serverConfig(ctx context.Context, nodeID int64) pushIngestPorts {
	if m.nodes != nil {
		if cfg, err := m.nodes.ServerConfig(ctx, nodeID); err == nil {
			return pushIngestPorts{cfg: cfg, probed: true}
		}
	}
	return pushIngestPorts{
		cfg: node.ServerConfig{
			RTMPPort: pushIngestFallbackRTMPPort, RTMPEnabled: true,
			RTSPPort: pushIngestFallbackRTSPPort, RTSPEnabled: true,
		},
		probed: false,
	}
}

func (m *PushIngestManager) viewOf(row gbmodels.GbZLMPushIngest, mediaNode *node.Node, ports pushIngestPorts) PushIngestView {
	view := PushIngestView{
		ID: row.ID, NodeID: row.NodeID, App: row.App, Stream: row.Stream,
		Name: row.Name, Secret: row.Secret, Enabled: row.Enabled,
		CreatedBy: row.CreatedBy, CreatedAt: row.CreatedAt.UnixMilli(),
	}
	if mediaNode != nil {
		view.NodeName = mediaNode.Name
		view.RTMPURL, view.RTSPURL, view.PortsProbed = buildPushIngestURLs(mediaNode, ports, row.App, row.Stream, row.Secret)
	}
	return view
}

func (m *PushIngestManager) newSecret() (string, error) {
	buf := make([]byte, pushIngestSecretBytes)
	if _, err := m.randReader.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// buildPushIngestURLs 复用播放地址的构造器：端口与协议开关的判断口径必须一致，
// 否则会出现「播放地址是 11935、推流地址是 1935」这种自相矛盾。
func buildPushIngestURLs(mediaNode *node.Node, ports pushIngestPorts, app, stream, secret string) (rtmp, rtsp string, probed bool) {
	if mediaNode == nil {
		return "", "", false
	}
	urls := playurl.Build(mediaNode.EffectivePlaybackHost(), ports.cfg, app, stream)
	if urls.RTMP != nil {
		rtmp = *urls.RTMP + "?key=" + secret
	}
	if urls.RTSP != nil {
		rtsp = *urls.RTSP + "?key=" + secret
	}
	return rtmp, rtsp, ports.probed
}

func normalizePushIngestFields(app, stream, name string) (string, string, string, error) {
	app = strings.TrimSpace(app)
	if app == "" {
		app = PushIngestDefaultApp
	}
	stream = strings.TrimSpace(stream)
	name = strings.TrimSpace(name)
	fields := map[string]string{}
	if err := validatePushIngestToken("app", app, pushIngestMaxAppRunes, fields); err != nil {
		return "", "", "", err
	}
	if err := validatePushIngestToken("stream", stream, pushIngestMaxStreamRunes, fields); err != nil {
		return "", "", "", err
	}
	if utf8.RuneCountInString(name) > pushIngestMaxNameRunes {
		fields["name"] = "备注过长"
	}
	if len(fields) > 0 {
		return "", "", "", NewValidationError(fields)
	}
	return app, stream, name, nil
}

// validatePushIngestToken 只放行 URL 路径里安全的字符：app/stream 会被直接拼进
// 推流地址，带 / 或空白会拼出一个看起来正常、实际打不开的地址。
func validatePushIngestToken(field, value string, maxRunes int, fields map[string]string) error {
	if value == "" {
		fields[field] = "不能为空"
		return nil
	}
	if utf8.RuneCountInString(value) > maxRunes {
		fields[field] = "过长"
		return nil
	}
	for _, r := range value {
		if r <= ' ' || r == '/' || r == '?' || r == '#' || r == '&' || r == '%' || r == 0x7f {
			fields[field] = "不能包含空白或 / ? # & % 等字符"
			return nil
		}
	}
	return nil
}

// pushIngestRowError 把 repo 的 NotFound 翻成字段级 400。
// ⛔ 直接透传会让控制器报 500：ErrPushIngestNotFound 不在管理错误的映射表里。
func pushIngestRowError(err error) error {
	if errors.Is(err, repo.ErrPushIngestNotFound) {
		return NewValidationError(map[string]string{"id": "推流接入配置不存在"})
	}
	return err
}
