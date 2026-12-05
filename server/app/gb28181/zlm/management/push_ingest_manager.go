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
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm"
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
	UpdateMeta(ctx context.Context, id uint64, meta repo.PushIngestMeta) (*gbmodels.GbZLMPushIngest, error)
	UpdateSecret(ctx context.Context, id uint64, secret string) (*gbmodels.GbZLMPushIngest, error)
	Delete(ctx context.Context, id uint64) error
}

// PushIngestMediaReader 读 ZLM 实际在流的媒体源，用来回答「对方到底推没推」。
//
// ⛔ 不能靠「有没有调用过 on_publish」判断在线：推流方断开时 ZLM 不会通知平台，
//
//	唯一可靠的真相是此刻 getMediaList 里还有没有这一路 app/stream。
type PushIngestMediaReader interface {
	GetMediaListFiltered(ctx context.Context, nodeID int64, filter zlm.MediaFilter) ([]zlm.MediaInfo, error)
}

// PushIngestStreamCloser 主动断开推流方与 ZLM 的连接。
//
// ⛔ 推流接入没有「ZLM 对象」可删（流是对方推上来的），要停只能 close_streams。
// ⛔ 不要走 StreamService.CloseStream：那条路先做设备归属校验，
// 第三方推流不在归属体系里，会被判「不属于本平台」直接拒掉。
type PushIngestStreamCloser interface {
	// CloseAppStream 返回真正关掉的流条数；0 表示查的时候已经没在推了。
	CloseAppStream(ctx context.Context, nodeID int64, app, stream string) (int, error)
}

// PushIngestManager 管理「推流接入」：给一路 app/stream 配固定密钥并下发推流地址。
//
// ⛔ 这里不创建任何 ZLM 对象：ZLM 天生在监听 RTMP/RTSP 端口，推流地址是固定形态，
// 平台要做的只有「把地址发出去」「在 on_publish 里校验」「把流列出来给人看」。
type PushIngestManager struct {
	config PushIngestStore
	nodes  PushIngestNodeSource
	media  PushIngestMediaReader
	closer PushIngestStreamCloser
	// depts 只用于把归属部门 id 翻成部门名；nil 时界面显示兜底文案。
	depts      DeptNameSource
	clock      func() time.Time
	randReader interface{ Read([]byte) (int, error) }
}

func NewPushIngestManager(config PushIngestStore, nodes PushIngestNodeSource, media PushIngestMediaReader, closer PushIngestStreamCloser, depts DeptNameSource) *PushIngestManager {
	return &PushIngestManager{config: config, nodes: nodes, media: media, closer: closer, depts: depts, clock: time.Now, randReader: rand.Reader}
}

// PushIngestCreateInput 是登记一路推流接入的可写字段。
type PushIngestCreateInput struct {
	NodeID int64  `json:"nodeId"`
	App    string `json:"app"`
	Stream string `json:"stream"`
	Name   string `json:"name"`
	// EnableAudio 留空按 true 处理：默认保留声音，静音是显式选择。
	EnableAudio *bool `json:"enableAudio"`
	// RecordEnabled 默认 false：不能让人建一条接入就悄悄开始占磁盘。
	RecordEnabled bool `json:"recordEnabled"`
	// OwnerDeptID 是归属部门，由 HTTP 入口从登录态注入。
	// ⛔ json:"-" 是硬要求：绝不能让客户端自己指定归属部门。
	OwnerDeptID uint64 `json:"-"`
}

// PushIngestPatch 只允许改备注、启用状态与两个媒体开关：
// 节点、app、stream 是身份，密钥有单独的重置入口。
type PushIngestPatch struct {
	Name          string `json:"name"`
	Enabled       *bool  `json:"enabled"`
	EnableAudio   *bool  `json:"enableAudio"`
	RecordEnabled *bool  `json:"recordEnabled"`
}

// PushIngestView 是列表返回的形状。密钥与完整地址一并返回 —— 这个页面的
// 核心用途就是「把地址复制给推流方」，藏起来等于不能用。
type PushIngestView struct {
	ID       uint64 `json:"id"`
	NodeID   int64  `json:"nodeId"`
	NodeName string `json:"nodeName"`
	App      string `json:"app"`
	Stream   string `json:"stream"`
	Name     string `json:"name"`
	Secret   string `json:"secret"`
	Enabled  bool   `json:"enabled"`
	// EnableAudio=false 表示这路流在 ZLM 侧就没有音频轨（不是播放静音）。
	EnableAudio bool `json:"enableAudio"`
	// RecordEnabled=true 表示对方一推上来 ZLM 就自动录 MP4，文件进云端录像。
	RecordEnabled bool `json:"recordEnabled"`
	// OwnerDeptID 是归属部门，前端据此判断「这条不是我这个部门建的」。
	OwnerDeptID uint64 `json:"ownerDeptId"`
	// OwnerDeptName 是 ownerDeptId 对应的部门名，只用于展示。
	// ⛔ 前端不要拿它做任何判断：部门改名后历史值会变，权限只认 id。
	OwnerDeptName string `json:"ownerDeptName"`
	CreatedBy     uint64 `json:"createdBy"`
	CreatedAt     int64  `json:"createdAt"`

	// RTMPURL / RTSPURL 已带 ?key=。节点没开对应协议时为空串。
	RTMPURL string `json:"rtmpUrl"`
	RTSPURL string `json:"rtspUrl"`
	// PortsProbed 为 false 表示节点端口没读到，地址用了 ZLM 默认端口。
	PortsProbed bool `json:"portsProbed"`

	// Online 表示此刻 ZLM 里确实存在这一路 app/stream，也就是「对方正在推」。
	// 它由 getMediaList 实时判断，不是「历史上推过一次」。
	Online      bool   `json:"online"`
	ReaderCount int    `json:"readerCount"`
	BytesSpeed  uint64 `json:"bytesSpeed"`
	LiveSecs    int64  `json:"liveSecs"`

	// PlaybackURLs 是给平台自己播放用的地址（不带 key）。
	// 空对象表示节点端口没探测到，前端不能开播放器 —— 拼出来的端口必然打不开。
	PlaybackURLs playurl.URLs `json:"playbackUrls"`
}

// PushIngestListQuery 是跨节点列表的查询条件。
type PushIngestListQuery struct {
	NodeID  int64
	Keyword string
	// AllowedDeptIDs / FullAccess 是数据权限：由 HTTP 入口按登录态解析后下推。
	// ⛔ 零值（false + 空集合）是 fail-closed，会返回空列表。
	AllowedDeptIDs []uint
	FullAccess     bool
}

func (m *PushIngestManager) List(ctx context.Context, query PushIngestListQuery) ([]PushIngestView, error) {
	if m == nil || m.config == nil {
		return nil, NewServiceUnavailableError("", "push ingest service is not configured")
	}
	rows, err := m.config.List(ctx, repo.PushIngestFilter{
		NodeID:         query.NodeID,
		Keyword:        query.Keyword,
		AllowedDeptIDs: query.AllowedDeptIDs,
		FullAccess:     query.FullAccess,
	})
	if err != nil {
		return nil, err
	}
	nodes := m.nodeIndex()
	// 端口与运行态都按节点取一次：一页里同一节点可能有十几行，
	// 每行都问一次会把列表接口拖成秒级。
	configs := make(map[int64]pushIngestPorts, len(nodes))
	mediaByNode := make(map[int64]map[string]zlm.MediaInfo, len(nodes))
	// 部门名整页查一次：一页可能横跨多个部门，逐行查会把列表拖成 N 次 SQL。
	deptIDs := make([]uint64, 0, len(rows))
	for _, row := range rows {
		deptIDs = append(deptIDs, row.OwnerDeptID)
	}
	deptNames := deptNameIndex(ctx, m.depts, deptIDs)
	views := make([]PushIngestView, 0, len(rows))
	for _, row := range rows {
		mediaNode := nodes[row.NodeID]
		ports, ok := configs[row.NodeID]
		if !ok {
			ports = m.serverConfig(ctx, row.NodeID)
			configs[row.NodeID] = ports
		}
		index, loaded := mediaByNode[row.NodeID]
		if !loaded {
			index = m.mediaIndexFor(ctx, row.NodeID)
			mediaByNode[row.NodeID] = index
		}
		view := m.viewOf(row, mediaNode, ports)
		view.OwnerDeptName = deptDisplayName(deptNames, row.OwnerDeptID)
		if item, hit := index[row.App+"/"+row.Stream]; hit {
			applyPushIngestRuntime(&view, item)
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
	// 归属部门为空说明调用方没解析登录态。落库成 0 之后这行在数据权限下
	// 谁都看不见，等于凭空造孤儿，必须在这里拒绝。
	if in.OwnerDeptID == 0 {
		return nil, NewValidationError(map[string]string{"ownerDeptId": "当前账号未分配部门，无法创建推流接入"})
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
		OwnerDeptID:   in.OwnerDeptID,
		EnableAudio:   in.EnableAudio == nil || *in.EnableAudio,
		RecordEnabled: in.RecordEnabled,
	}
	if err := m.config.Create(ctx, row); err != nil {
		if errors.Is(err, repo.ErrPushIngestConflict) {
			return nil, NewValidationError(map[string]string{"stream": "该节点下已登记过同名的推流地址"})
		}
		return nil, err
	}
	view := m.viewOf(*row, mediaNode, m.serverConfig(ctx, in.NodeID))
	m.fillDeptName(ctx, &view)
	m.fillRuntime(ctx, &view)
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
	enableAudio := current.EnableAudio
	if patch.EnableAudio != nil {
		enableAudio = *patch.EnableAudio
	}
	recordEnabled := current.RecordEnabled
	if patch.RecordEnabled != nil {
		recordEnabled = *patch.RecordEnabled
	}
	name := strings.TrimSpace(patch.Name)
	if utf8.RuneCountInString(name) > pushIngestMaxNameRunes {
		return nil, NewValidationError(map[string]string{"name": "备注过长"})
	}
	updated, err := m.config.UpdateMeta(ctx, id, repo.PushIngestMeta{
		Name: name, Enabled: enabled, EnableAudio: enableAudio, RecordEnabled: recordEnabled,
	})
	if err != nil {
		return nil, pushIngestRowError(err)
	}
	view := m.viewOf(*updated, m.nodeIndex()[updated.NodeID], m.serverConfig(ctx, updated.NodeID))
	m.fillDeptName(ctx, &view)
	m.fillRuntime(ctx, &view)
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
	m.fillDeptName(ctx, &view)
	m.fillRuntime(ctx, &view)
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

// OwnerDeptOf 返回这条配置的归属部门，供 HTTP 入口做数据权限校验。
//
// ⛔ 不在这里做权限判断：on_publish 回调也走这一层，那边没有登录态，
// 判定必须留在有登录态的入口层。
func (m *PushIngestManager) OwnerDeptOf(ctx context.Context, id uint64) (uint64, error) {
	if m == nil || m.config == nil {
		return 0, NewServiceUnavailableError("", "push ingest service is not configured")
	}
	row, err := m.config.GetByID(ctx, id)
	if err != nil {
		return 0, pushIngestRowError(err)
	}
	return row.OwnerDeptID, nil
}

// Get 读取单条配置并附上运行态，供 OpenAPI 详情与部分更新使用。
//
// ⛔ 与 PullProxyManager.Get 同理：不在 manager 做部门判定，越权与不存在
// 由入口层统一映射成同一个「未找到」。
func (m *PushIngestManager) Get(ctx context.Context, id uint64) (*PushIngestView, error) {
	if m == nil || m.config == nil {
		return nil, NewServiceUnavailableError("", "push ingest service is not configured")
	}
	row, err := m.config.GetByID(ctx, id)
	if err != nil {
		return nil, pushIngestRowError(err)
	}
	view := m.viewOf(*row, m.nodeIndex()[row.NodeID], m.serverConfig(ctx, row.NodeID))
	m.fillDeptName(ctx, &view)
	m.fillRuntime(ctx, &view)
	return &view, nil
}

// PushIngestStopResult 是断开一路推流的结果。
type PushIngestStopResult struct {
	ID uint64 `json:"id"`
	// Closed=false 表示点下去的时候 ZLM 里已经没有这路流了（对方自己断了）。
	// 这不是失败：界面刷新一下状态就对了，不该弹红字。
	Closed bool `json:"closed"`
}

// StopStream 主动断开正在推的那一路。
//
// ⛔ 只断开连接，不碰配置：对方若配了自动重连会立刻推回来，
// 这不是 bug —— 要真正挡住只能停用这条配置或换密钥。
func (m *PushIngestManager) StopStream(ctx context.Context, id uint64) (*PushIngestStopResult, error) {
	if m == nil || m.config == nil {
		return nil, NewServiceUnavailableError("", "push ingest service is not configured")
	}
	if m.closer == nil {
		return nil, NewServiceUnavailableError("", "push ingest stream closer is not configured")
	}
	row, err := m.config.GetByID(ctx, id)
	if err != nil {
		return nil, pushIngestRowError(err)
	}
	closed, err := m.closer.CloseAppStream(ctx, row.NodeID, row.App, row.Stream)
	if err != nil {
		return nil, NewInternalError(nodeIDString(row.NodeID), "断开推流失败", err)
	}
	return &PushIngestStopResult{ID: id, Closed: closed > 0}, nil
}

// PushIngestPublishDecision 是 on_publish 需要的全部结论：放不放行，以及
// 这路流在 ZLM 侧要怎么处理。
//
// ⛔ 协议参数只在「登记过且密钥通过」时下发（ApplyProtocol=true）。
// 未登记的流如果被顺手改了 enable_audio / enable_mp4，等于用一次推流就改掉
// ZLM 的全局默认行为，其他推流会被牵连。
type PushIngestPublishDecision struct {
	Configured bool
	Allowed    bool

	ApplyProtocol bool
	// EnableAudio=false ⇒ ZLM 丢弃音频轨（纯视频流）。
	EnableAudio bool
	// EnableMP4=true ⇒ ZLM 自动录 MP4，文件通过 on_record_mp4 回到平台。
	EnableMP4 bool
}

// AuthorizePublish 供 on_publish 钩子校验推流密钥，并给出媒体开关。
//
// 返回 Configured=false 表示这路 app/stream 没有登记过 —— 保持历史行为放行，
// 否则升级当天所有既有推流会被一起挡掉。
// 登记过但停用、或密钥不匹配一律拒绝；数据库出错也拒绝（fail-closed）。
func (m *PushIngestManager) AuthorizePublish(ctx context.Context, nodeID int64, app, stream, key string) (PushIngestPublishDecision, error) {
	if m == nil || m.config == nil || nodeID <= 0 {
		return PushIngestPublishDecision{Allowed: true}, nil
	}
	row, err := m.config.GetByIdentity(ctx, nodeID, app, stream)
	if errors.Is(err, repo.ErrPushIngestNotFound) {
		return PushIngestPublishDecision{Allowed: true}, nil
	}
	if err != nil {
		return PushIngestPublishDecision{Configured: true}, err
	}
	if !row.Enabled {
		return PushIngestPublishDecision{Configured: true}, nil
	}
	// 定长比较，避免按字节提前返回泄露前缀。
	allowed := subtle.ConstantTimeCompare([]byte(row.Secret), []byte(key)) == 1
	return PushIngestPublishDecision{
		Configured: true, Allowed: allowed,
		ApplyProtocol: allowed,
		EnableAudio:   row.EnableAudio,
		EnableMP4:     row.RecordEnabled,
	}, nil
}

// ShouldKeepOnNoneReader 回答「这路推流无人观看时保不保」。
//
// ⛔ 登记过的推流接入必须保流：它的观众在平台外部，ZLM 的 reader 计数恒为 0，
// 按默认策略回答 close=true 就等于「推流方一连上、过一会儿就被 ZLM 踢掉」。
// 返回 false 只表示「不归我管」或「已停用」，让调用方沿用原有策略。
func (m *PushIngestManager) ShouldKeepOnNoneReader(ctx context.Context, nodeID int64, app, stream string) (bool, error) {
	if m == nil || m.config == nil || nodeID <= 0 {
		return false, nil
	}
	row, err := m.config.GetByIdentity(ctx, nodeID, app, stream)
	if errors.Is(err, repo.ErrPushIngestNotFound) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return row.Enabled, nil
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
		EnableAudio: row.EnableAudio, RecordEnabled: row.RecordEnabled,
		OwnerDeptID: row.OwnerDeptID, CreatedBy: row.CreatedBy, CreatedAt: row.CreatedAt.UnixMilli(),
	}
	if mediaNode != nil {
		view.NodeName = mediaNode.Name
		view.RTMPURL, view.RTSPURL, view.PortsProbed = buildPushIngestURLs(mediaNode, ports, row.App, row.Stream, row.Secret)
		// 播放地址只在端口真的读到时给：兜底端口拼出来的 http-flv 一定打不开，
		// 播放器会一直停在「等首帧」，比直接不给地址更难排查。
		if ports.probed {
			view.PlaybackURLs = playurl.Build(mediaNode.EffectivePlaybackHost(), ports.cfg, row.App, row.Stream)
		}
	}
	return view
}

// mediaIndexFor 按节点拉一次 getMediaList 并按 app/stream 建索引。
//
// 读不到就返回空索引：调用方据此把这一节点下所有行标成「未推流」，
// 与「对方确实没推」在界面上是同一个结论 —— 平台看不到这路流。
func (m *PushIngestManager) mediaIndexFor(ctx context.Context, nodeID int64) map[string]zlm.MediaInfo {
	if m.media == nil || nodeID <= 0 {
		return nil
	}
	items, err := m.media.GetMediaListFiltered(ctx, nodeID, zlm.MediaFilter{})
	if err != nil {
		return nil
	}
	return indexPushIngestMedia(items)
}

// indexPushIngestMedia 一路 app/stream 在 getMediaList 里可能有多条
// （rtmp / flv / hls 各一条 schema），状态、观看数与码率都是同一路流的，
// 保留第一条即可。
func indexPushIngestMedia(items []zlm.MediaInfo) map[string]zlm.MediaInfo {
	index := make(map[string]zlm.MediaInfo, len(items))
	for _, item := range items {
		key := item.App + "/" + item.Stream
		if _, exists := index[key]; exists {
			continue
		}
		index[key] = item
	}
	return index
}

// applyPushIngestRuntime 把 ZLM 运行态贴到视图上。
//
// ⛔ 「能列出来」本身就等于在线（ZLM 的 getMediaList 只返回存活媒体源），
//
//	所以这里不用再判 item.Online —— 那个字段恒为 true，判了等于没判。
func applyPushIngestRuntime(view *PushIngestView, item zlm.MediaInfo) {
	view.Online = true
	view.ReaderCount = item.TotalReaderCount
	view.BytesSpeed = item.BytesSpeed
	view.LiveSecs = int64(item.AliveSecond)
}

// fillRuntime 给单行视图补运行态（Create / Update / 重置密钥返回时用）。
// 列表页走批量索引，不要每行调这个。
func (m *PushIngestManager) fillRuntime(ctx context.Context, view *PushIngestView) {
	if view == nil || m.media == nil || view.NodeID <= 0 {
		return
	}
	items, err := m.media.GetMediaListFiltered(ctx, view.NodeID, zlm.MediaFilter{App: view.App, Stream: view.Stream})
	if err != nil {
		return
	}
	for _, item := range items {
		if item.App == view.App && item.Stream == view.Stream {
			applyPushIngestRuntime(view, item)
			return
		}
	}
}

// fillDeptName 给单行视图补部门名（列表走批量版本，这里只查一条）。
func (m *PushIngestManager) fillDeptName(ctx context.Context, view *PushIngestView) {
	if view == nil {
		return
	}
	view.OwnerDeptName = deptDisplayName(deptNameIndex(ctx, m.depts, []uint64{view.OwnerDeptID}), view.OwnerDeptID)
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
	// rtp 是国标点播、talk 是对讲专用的 App：被第三方推流占用会让 hook 的
	// 分支互相干扰（保流、点播收尾、对讲鉴权都按 app 分流）。
	if app == "rtp" || app == "talk" {
		fields["app"] = "rtp / talk 是平台保留的 App"
	}
	if utf8.RuneCountInString(name) > pushIngestMaxNameRunes {
		fields["name"] = "备注过长"
	}
	if len(fields) > 0 {
		return "", "", "", NewValidationError(fields)
	}
	return app, stream, name, nil
}

// validatePushIngestToken 只放行字母、数字、下划线与连字符。
//
// ⛔ app/stream 会被**原样拼进推流地址的路径**：中文、空白或 / ? # & % 都能拼出
// 一个看起来正常、实际打不开的地址，对方照着推只会得到 404 或鉴权失败，
// 而界面上一切正常 —— 这类错误排查成本极高，必须在入口挡掉。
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
		if !isPushIngestTokenRune(r) {
			fields[field] = "只能使用字母、数字、下划线或连字符"
			return nil
		}
	}
	return nil
}

func isPushIngestTokenRune(r rune) bool {
	switch {
	case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9':
		return true
	case r == '-', r == '_':
		return true
	}
	return false
}

// pushIngestRowError 把 repo 的 NotFound 翻成字段级 400。
// ⛔ 直接透传会让控制器报 500：ErrPushIngestNotFound 不在管理错误的映射表里。
func pushIngestRowError(err error) error {
	if errors.Is(err, repo.ErrPushIngestNotFound) {
		return NewValidationError(map[string]string{"id": "推流接入配置不存在"})
	}
	return err
}
