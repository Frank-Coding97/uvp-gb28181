package management

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/gb28181/playurl"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/node"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/repo"
)

const (
	// PullProxyApp 是接入管理创建的拉流代理固定使用的应用名。
	// 与国标流的 rtp、预览的 live 区分开，运维一眼能看出这是外部拉流。
	PullProxyApp = "pull"
	// PullProxyStreamPrefix 是自动生成流 ID 的前缀。
	PullProxyStreamPrefix = "pull_"

	PullProxyDefaultTimeoutSec = 10
	PullProxyMaxTimeoutSec     = 60
	// PullProxyInfiniteRetry 与 ZLM 上游默认值一致：断线无限重试。
	PullProxyInfiniteRetry = -1
	PullProxyMaxRetryCount = 100
	// pullProxyOnlineWait 是「重建后等首帧」的上限。ZLM 拉流是异步的，
	// 通常 200~500ms 出流；等太久会把「点播放」拖成转圈。
	pullProxyOnlineWait = 3 * time.Second
	// pullProxyOnlinePollInterval 是等首帧时的轮询间隔。
	pullProxyOnlinePollInterval = 120 * time.Millisecond
)

// PullProxyNodeSource 提供节点快照与媒体端口，用来校验目标节点和拼播放地址。
type PullProxyNodeSource interface {
	List() []*node.Node
	ServerConfig(ctx context.Context, nodeID int64) (node.ServerConfig, error)
}

// PullProxyManager 管理「接入管理」里的拉流代理。
//
// 与通用 ProxyService 的分工：ProxyService 是 ZLM 资源的通用浏览器（面向运维，
// 看的是 ZLM 此刻有什么）；本管理器是**产品功能**，管的是「用户想要什么」——
// 配置持久化、按需重拉、播放地址下发。
type PullProxyManager struct {
	executor ProxyExecutor
	ledger   *repo.ManagedResourceRepo
	config   *repo.PullProxyRepo
	nodes    PullProxyNodeSource
	// depts 只用于把归属部门 id 翻成部门名；nil 时界面显示兜底文案。
	depts DeptNameSource
	clock func() time.Time
	// streamLocks 让同一路流的「查状态 → 重建」串行执行。
	// ⛔ 不串行会互相踩：前端点播放走 StartStream、播放器握手触发 hook 的
	//    on_stream_not_found 走 Restore，两边各做一次「删 + 建」，
	//    后一个的 remove 正好把前一个刚建好的流删掉 ⇒ 播放器 websocketError。
	streamLocks sync.Map // map[string]*sync.Mutex
}

func NewPullProxyManager(
	executor ProxyExecutor,
	ledger *repo.ManagedResourceRepo,
	config *repo.PullProxyRepo,
	nodes PullProxyNodeSource,
	depts DeptNameSource,
) *PullProxyManager {
	return &PullProxyManager{executor: executor, ledger: ledger, config: config, nodes: nodes, depts: depts, clock: time.Now}
}

// PullProxyCreateInput 是创建表单的可写字段。应用名与流 ID 由服务端生成，
// 源地址是用户唯一必须手填的项。
type PullProxyCreateInput struct {
	// Name 是给人看的名称，选填；不填时界面回落显示流 ID。
	Name        string `json:"name"`
	NodeID      int64  `json:"nodeId"`
	SourceURL   string `json:"sourceUrl"`
	TimeoutSec  int    `json:"timeoutSec"`
	RTPType     int    `json:"rtpType"`
	NoneReader  string `json:"noneReader"`
	RetryCount  int    `json:"retryCount"`
	EnableAudio bool   `json:"enableAudio"`
	EnableMP4   bool   `json:"enableMp4"`
	// Enabled 为空表示按默认值 true 处理：先建配置、暂不拉流时传 false。
	Enabled *bool `json:"enabled"`
	// OwnerDeptID 是归属部门，由 HTTP 入口从登录态注入。
	// ⛔ json:"-" 是硬要求：绝不能让客户端自己指定归属部门，否则可以往
	// 任意部门塞配置，等于绕过数据权限。
	OwnerDeptID uint64 `json:"-"`
}

// PullProxyPatch 是可编辑字段。源地址与节点不可改：
// 流 ID 是源地址的指纹，改地址等于换一路流，应当删除后重建。
// ⛔ 启用状态不在这里：它要连带建/拆 ZLM 代理，走独立的 SetEnabled 接口。
// 名称可以改，且不影响 ZLM 侧代理对象（不进重建判据）。
type PullProxyPatch struct {
	Name        string `json:"name"`
	TimeoutSec  int    `json:"timeoutSec"`
	RTPType     int    `json:"rtpType"`
	NoneReader  string `json:"noneReader"`
	RetryCount  int    `json:"retryCount"`
	EnableAudio bool   `json:"enableAudio"`
	EnableMP4   bool   `json:"enableMp4"`
}

// PullProxyView 是列表/详情返回给前端的形状。
//
// 运行态字段全部实时来自 ZLM：配置行存在但代理不在，表示「按需模式下当前
// 无人观看」，不是故障。
type PullProxyView struct {
	ID          uint64 `json:"id"`
	Name        string `json:"name"`
	NodeID      int64  `json:"nodeId"`
	NodeName    string `json:"nodeName"`
	App         string `json:"app"`
	Stream      string `json:"stream"`
	SourceURL   string `json:"sourceUrl"`
	TimeoutSec  int    `json:"timeoutSec"`
	RTPType     int    `json:"rtpType"`
	NoneReader  string `json:"noneReader"`
	RetryCount  int    `json:"retryCount"`
	EnableAudio bool   `json:"enableAudio"`
	EnableMP4   bool   `json:"enableMp4"`
	Enabled     bool   `json:"enabled"`
	// OwnerDeptID 是归属部门，前端据此判断「这条不是我这个部门建的」。
	OwnerDeptID uint64 `json:"ownerDeptId"`
	// OwnerDeptName 是 ownerDeptId 对应的部门名，只用于展示。
	// ⛔ 前端不要拿它做任何判断：部门改名后历史值会变，权限只认 id。
	OwnerDeptName string `json:"ownerDeptName"`
	CreatedBy     uint64 `json:"createdBy"`
	CreatedAt     int64  `json:"createdAt"`

	// Present 表示 ZLM 侧此刻存在这个代理对象。
	Present     bool   `json:"present"`
	Online      bool   `json:"online"`
	Status      int    `json:"status"`
	StatusText  string `json:"statusText,omitempty"`
	LiveSecs    int64  `json:"liveSecs"`
	ReaderCount int    `json:"readerCount"`
	BytesSpeed  uint64 `json:"bytesSpeed"`
	RePullCount int    `json:"rePullCount"`

	PlaybackURLs playurl.URLs `json:"playbackUrls"`
}

// PullProxyListQuery 是跨节点列表的查询条件。
type PullProxyListQuery struct {
	NodeID  int64
	Enabled *bool
	Keyword string
	// AllowedDeptIDs / FullAccess 是数据权限：由 HTTP 入口按登录态解析后下推，
	// ⛔ 零值（false + 空集合）是 fail-closed，会返回空列表。
	AllowedDeptIDs []uint
	FullAccess     bool
}

// Create 校验并创建一路拉流代理。
func (m *PullProxyManager) Create(ctx context.Context, actorUserID uint64, in PullProxyCreateInput) (*PullProxyView, error) {
	if err := m.requireDependencies(); err != nil {
		return nil, err
	}
	if actorUserID == 0 {
		return nil, NewValidationError(map[string]string{"actor": "is required"})
	}
	// 归属部门为空说明调用方没解析登录态。落库成 0 之后这行在数据权限下
	// 谁都看不见（连创建人自己都看不到），等于凭空造孤儿，必须在这里拒绝。
	if in.OwnerDeptID == 0 {
		return nil, NewValidationError(map[string]string{"ownerDeptId": "当前账号未分配部门，无法创建拉流代理"})
	}
	if in.NodeID <= 0 {
		return nil, NewValidationError(map[string]string{"nodeId": "is required"})
	}
	mediaNode, err := m.requireActiveNode(ctx, in.NodeID)
	if err != nil {
		return nil, err
	}
	parsed, err := parseProxyURL(in.SourceURL, pullProxySchemes)
	if err != nil {
		return nil, NewValidationError(map[string]string{"sourceUrl": "必须是受支持的拉流地址"})
	}
	normalized, err := normalizePullProxyConfig(in.TimeoutSec, in.RTPType, in.NoneReader, in.RetryCount)
	if err != nil {
		return nil, err
	}
	if err := validatePullProxyName(in.Name); err != nil {
		return nil, err
	}
	stream := PullProxyStreamID(in.SourceURL)
	if _, err := m.config.GetByIdentity(ctx, in.NodeID, PullProxyApp, stream); err == nil {
		return nil, NewValidationError(map[string]string{"sourceUrl": "该地址在本节点已创建过拉流代理"})
	} else if !errors.Is(err, repo.ErrPullProxyNotFound) {
		return nil, err
	}

	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	var key string
	if enabled {
		key, err = m.addProxy(ctx, in.NodeID, stream, in.SourceURL, normalized, in.EnableAudio, in.EnableMP4)
		if err != nil {
			return nil, err
		}
	}

	row := &gbmodels.GbZLMPullProxy{
		Name:        normalizePullProxyName(in.Name),
		NodeID:      in.NodeID,
		App:         PullProxyApp,
		Stream:      stream,
		SourceURL:   in.SourceURL,
		TimeoutSec:  normalized.TimeoutSec,
		RTPType:     normalized.RTPType,
		NoneReader:  normalized.NoneReader,
		RetryCount:  normalized.RetryCount,
		EnableAudio: in.EnableAudio,
		EnableMP4:   in.EnableMP4,
		Enabled:     enabled,
		OwnerDeptID: in.OwnerDeptID,
		CreatedBy:   actorUserID,
	}
	if err := m.config.Create(ctx, row); err != nil {
		// ZLM 已经建好了代理，配置落库失败必须回滚，否则会出现
		// 「ZLM 里有一条没人管、删不掉的流」。
		if key != "" {
			m.deleteProxyBestEffort(ctx, in.NodeID, key)
		}
		return nil, err
	}
	if key != "" {
		m.registerLedgerBestEffort(ctx, actorUserID, in.NodeID, key, stream, parsed, in.SourceURL)
	}

	view := m.viewFromRow(*row, mediaNode)
	view.SourceURL = redactPullProxyURL(in.SourceURL)
	m.fillDeptName(ctx, &view)
	if enabled {
		view.Present, view.Online, view.StatusText = true, true, "created"
	}
	view.PlaybackURLs = m.playbackURLs(ctx, in.NodeID, mediaNode, stream)
	return &view, nil
}

// Update 修改可编辑配置。无人观看策略或音频/录制变化需要重建代理才生效，
// 这里对运行中的代理做「删旧建新」，保证 ZLM 侧参数与配置一致。
func (m *PullProxyManager) Update(ctx context.Context, id uint64, patch PullProxyPatch) (*PullProxyView, error) {
	if err := m.requireDependencies(); err != nil {
		return nil, err
	}
	row, err := m.config.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	normalized, err := normalizePullProxyConfig(patch.TimeoutSec, patch.RTPType, patch.NoneReader, patch.RetryCount)
	if err != nil {
		return nil, err
	}
	if err := validatePullProxyName(patch.Name); err != nil {
		return nil, err
	}
	// ⛔ 名称不进重建判据：改名字只是改库里的展示字段，ZLM 侧代理对象一个参数都没变，
	// 跟着重建会把正在观看的播放器全部断流。
	needsRebuild := normalized.NoneReader != row.NoneReader ||
		normalized.RTPType != row.RTPType ||
		normalized.TimeoutSec != row.TimeoutSec ||
		normalized.RetryCount != row.RetryCount ||
		patch.EnableAudio != row.EnableAudio ||
		patch.EnableMP4 != row.EnableMP4

	updated, err := m.config.UpdateConfig(ctx, id, gbmodels.GbZLMPullProxy{
		Name:        normalizePullProxyName(patch.Name),
		TimeoutSec:  normalized.TimeoutSec,
		RTPType:     normalized.RTPType,
		NoneReader:  normalized.NoneReader,
		RetryCount:  normalized.RetryCount,
		EnableAudio: patch.EnableAudio,
		EnableMP4:   patch.EnableMP4,
	})
	if err != nil {
		return nil, err
	}
	if needsRebuild && updated.Enabled {
		if err := m.rebuildProxy(ctx, *updated); err != nil {
			return nil, err
		}
	}
	mediaNode, _ := m.requireActiveNode(ctx, updated.NodeID)
	view := m.viewFromRow(*updated, mediaNode)
	view.SourceURL = redactPullProxyURL(updated.SourceURL)
	m.fillDeptName(ctx, &view)
	view.PlaybackURLs = m.playbackURLs(ctx, updated.NodeID, mediaNode, updated.Stream)
	m.fillRuntime(ctx, &view)
	return &view, nil
}

// SetEnabled 启停代理。停用只删 ZLM 侧代理对象，配置行保留，因此可以随时重新启用。
func (m *PullProxyManager) SetEnabled(ctx context.Context, id uint64, enabled bool) (*PullProxyView, error) {
	if err := m.requireDependencies(); err != nil {
		return nil, err
	}
	row, err := m.config.GetByID(ctx, id)
	if err != nil {
		return nil, err
	}
	if enabled {
		// 已启用也重建：节点重启、按需回收后 ZLM 上可能已经没有代理对象，
		// 点「启用」就是让配置与运行态重新对齐的最直接动作。
		if err := m.rebuildProxy(ctx, *row); err != nil {
			return nil, err
		}
	} else {
		m.removeProxy(ctx, row.NodeID, row.App, row.Stream)
	}
	if err := m.config.SetEnabled(ctx, id, enabled); err != nil {
		return nil, err
	}
	row.Enabled = enabled
	mediaNode, _ := m.requireActiveNode(ctx, row.NodeID)
	view := m.viewFromRow(*row, mediaNode)
	view.SourceURL = redactPullProxyURL(row.SourceURL)
	m.fillDeptName(ctx, &view)
	view.PlaybackURLs = m.playbackURLs(ctx, row.NodeID, mediaNode, row.Stream)
	m.fillRuntime(ctx, &view)
	return &view, nil
}

// StopStream 断开这路代理流的所有观看者，配置与启用状态都保留。
//
// ⛔ 用「删 ZLM 代理对象」而不是 close_streams：close_streams 只关流，
// 代理对象还挂在 ZLM 列表里 ⇒ 列表会显示成「拉流失败」，而且没有人再拉；
// 删掉代理之后 present=false，播放器下次来要地址会触发 on_stream_not_found，
// 由 Restore 按配置重建 —— 「停了还能再播」的闭环才是通的。
//
// 与 SetEnabled(false) 的区别：这里不动 enabled 字段。停止只是清运行态，
// 配置仍然是启用的，点播放就能重新拉起来。
func (m *PullProxyManager) StopStream(ctx context.Context, id uint64) (*PullProxyView, error) {
	if err := m.requireDependencies(); err != nil {
		return nil, err
	}
	row, err := m.pullProxyRow(ctx, id)
	if err != nil {
		return nil, err
	}
	m.removeProxy(ctx, row.NodeID, row.App, row.Stream)
	return m.runtimeView(ctx, *row), nil
}

// StartStream 保证这路流在跑，供「停止」之后点播放、或列表数据过期时调用。
func (m *PullProxyManager) StartStream(ctx context.Context, id uint64) (*PullProxyView, error) {
	if err := m.requireDependencies(); err != nil {
		return nil, err
	}
	row, err := m.pullProxyRow(ctx, id)
	if err != nil {
		return nil, err
	}
	if !row.Enabled {
		return nil, NewValidationError(map[string]string{"enabled": "代理已停用，请先启用"})
	}
	return m.ensureRunning(ctx, *row)
}

// ensureRunning 让这路流处于可播状态：已经在跑就原样返回，确实没在跑才重建。
//
// ⛔⛔ 不能无条件 rebuild：列表里的「未拉流」可能是过期数据（流其实还活着），
// 删掉重建会把正在看的人全部踢掉；播放器紧接着去握手，正好撞在重建窗口里，
// 就报 websocketError（2026-12-05 实测踩过：日志里 rtsp 刚 regist=true
// 立刻 regist=false，再靠 hook 的 on_stream_not_found 才重新拉起来）。
func (m *PullProxyManager) ensureRunning(ctx context.Context, row gbmodels.GbZLMPullProxy) (*PullProxyView, error) {
	unlock := m.lockStream(row.NodeID, row.App, row.Stream)
	defer unlock()

	if runningPullProxy(ctx, m, row) {
		return m.runtimeView(ctx, row), nil
	}
	if err := m.rebuildProxy(ctx, row); err != nil {
		return nil, err
	}
	return m.waitOnline(ctx, row), nil
}

// waitOnline 给 ZLM 一点时间把首帧拉出来。
//
// 拉流是异步的：addStreamProxy 一返回就放播放器进来，握手常常赶在流就绪之前。
// 等不到也不报错 —— 源站慢的情况交给播放器的「重试」，别把一次慢握手变成失败。
func (m *PullProxyManager) waitOnline(ctx context.Context, row gbmodels.GbZLMPullProxy) *PullProxyView {
	deadline := m.clock().Add(pullProxyOnlineWait)
	for {
		view := m.runtimeView(ctx, row)
		if view.Online || !m.clock().Before(deadline) {
			return view
		}
		select {
		case <-ctx.Done():
			return view
		case <-time.After(pullProxyOnlinePollInterval):
		}
	}
}

// runningPullProxy 判断 ZLM 上这路流此刻是不是活的（代理对象在、且最近一次拉流成功）。
// 只查运行态，不拼播放地址，hook 里调用也够轻。
func runningPullProxy(ctx context.Context, m *PullProxyManager, row gbmodels.GbZLMPullProxy) bool {
	probe := PullProxyView{NodeID: row.NodeID, App: row.App, Stream: row.Stream}
	m.fillRuntime(ctx, &probe)
	return probe.Present && probe.Online
}

// lockStream 把同一路流的运行态操作串起来（查状态 → 重建 必须是一个原子动作）。
func (m *PullProxyManager) lockStream(nodeID int64, app, stream string) func() {
	key := fmt.Sprintf("%d|%s|%s", nodeID, app, stream)
	value, _ := m.streamLocks.LoadOrStore(key, &sync.Mutex{})
	mu, ok := value.(*sync.Mutex)
	if !ok {
		return func() {}
	}
	mu.Lock()
	return mu.Unlock
}

// pullProxyRow 取配置行；不存在时转成字段级错误。
// ⛔ 直接把 repo 的 ErrPullProxyNotFound 往上抛会漏成 500 —— 那是请求里的 id
// 不存在，不是平台故障。
func (m *PullProxyManager) pullProxyRow(ctx context.Context, id uint64) (*gbmodels.GbZLMPullProxy, error) {
	row, err := m.config.GetByID(ctx, id)
	if err != nil {
		if errors.Is(err, repo.ErrPullProxyNotFound) {
			return nil, NewValidationError(map[string]string{"id": "拉流代理配置不存在"})
		}
		return nil, err
	}
	return row, nil
}

// OwnerDeptOf 返回这条配置的归属部门，供 HTTP 入口做数据权限校验。
//
// ⛔ 不在这里做权限判断：manager 层拿不到 gin.Context（hook 侧也调它），
// 归属判定必须留在有登录态的入口层。这里只如实回答「它归哪个部门」。
func (m *PullProxyManager) OwnerDeptOf(ctx context.Context, id uint64) (uint64, error) {
	row, err := m.pullProxyRow(ctx, id)
	if err != nil {
		return 0, err
	}
	return row.OwnerDeptID, nil
}

// Get 读取单条配置并附上运行态，供 OpenAPI 详情与部分更新使用。
//
// ⛔ 这里不做部门过滤：归属判定必须在有登录态/客户端身份的入口层做，
// 越权与不存在要返回同一个错误，否则可以靠换 id 探测别的部门有哪些配置。
func (m *PullProxyManager) Get(ctx context.Context, id uint64) (*PullProxyView, error) {
	if err := m.requireDependencies(); err != nil {
		return nil, err
	}
	row, err := m.pullProxyRow(ctx, id)
	if err != nil {
		return nil, err
	}
	return m.runtimeView(ctx, *row), nil
}

// runtimeView 组装带运行态的单行视图（Stop/Start 共用）。
func (m *PullProxyManager) runtimeView(ctx context.Context, row gbmodels.GbZLMPullProxy) *PullProxyView {
	mediaNode, _ := m.requireActiveNode(ctx, row.NodeID)
	view := m.viewFromRow(row, mediaNode)
	view.SourceURL = redactPullProxyURL(row.SourceURL)
	m.fillDeptName(ctx, &view)
	view.PlaybackURLs = m.playbackURLs(ctx, row.NodeID, mediaNode, row.Stream)
	m.fillRuntime(ctx, &view)
	return &view
}

// fillDeptName 给单行视图补部门名（列表走批量版本，这里只查一条）。
func (m *PullProxyManager) fillDeptName(ctx context.Context, view *PullProxyView) {
	if view == nil {
		return
	}
	view.OwnerDeptName = deptDisplayName(deptNameIndex(ctx, m.depts, []uint64{view.OwnerDeptID}), view.OwnerDeptID)
}

// Delete 删除代理与配置行。
func (m *PullProxyManager) Delete(ctx context.Context, id uint64) error {
	if err := m.requireDependencies(); err != nil {
		return err
	}
	row, err := m.config.GetByID(ctx, id)
	if err != nil {
		return err
	}
	m.removeProxy(ctx, row.NodeID, row.App, row.Stream)
	if err := m.config.Delete(ctx, id); err != nil {
		return err
	}
	m.tombstoneLedgerBestEffort(ctx, row.NodeID, row.App, row.Stream)
	return nil
}

// List 汇总所有节点的拉流代理：配置来自本库，运行态逐个节点问 ZLM。
//
// 单个节点不可达不会让整页失败：该节点的行仍然返回（Present=false），
// 由前端展示为「节点离线」。
func (m *PullProxyManager) List(ctx context.Context, query PullProxyListQuery) ([]PullProxyView, error) {
	if err := m.requireDependencies(); err != nil {
		return nil, err
	}
	rows, err := m.config.List(ctx, repo.PullProxyFilter{
		NodeID:         query.NodeID,
		Enabled:        query.Enabled,
		Keyword:        query.Keyword,
		AllowedDeptIDs: query.AllowedDeptIDs,
		FullAccess:     query.FullAccess,
	})
	if err != nil {
		return nil, err
	}
	nodes := m.nodeIndex(ctx)
	runtimeByNode := make(map[int64]map[string]zlm.StreamProxyInfo)
	for _, row := range rows {
		if _, loaded := runtimeByNode[row.NodeID]; loaded {
			continue
		}
		items, err := m.executor.ListPull(ctx, row.NodeID)
		if err != nil {
			runtimeByNode[row.NodeID] = map[string]zlm.StreamProxyInfo{}
			continue
		}
		index := make(map[string]zlm.StreamProxyInfo, len(items))
		for _, item := range items {
			if item.Src == nil {
				continue
			}
			index[item.Src.App+"/"+item.Src.Stream] = item
		}
		runtimeByNode[row.NodeID] = index
	}

	// 端口配置按节点取一次：一页里同一节点可能有十几行，
	// 每行都问一次节点 API 会把列表接口拖成秒级。
	type nodePorts struct {
		cfg node.ServerConfig
		ok  bool
	}
	ports := make(map[int64]nodePorts, len(nodes))
	// 部门名整页查一次：一页可能横跨多个部门，逐行查会把列表拖成 N 次 SQL。
	deptIDs := make([]uint64, 0, len(rows))
	for _, row := range rows {
		deptIDs = append(deptIDs, row.OwnerDeptID)
	}
	deptNames := deptNameIndex(ctx, m.depts, deptIDs)
	views := make([]PullProxyView, 0, len(rows))
	for _, row := range rows {
		mediaNode := nodes[row.NodeID]
		view := m.viewFromRow(row, mediaNode)
		view.OwnerDeptName = deptDisplayName(deptNames, row.OwnerDeptID)
		view.SourceURL = redactPullProxyURL(row.SourceURL)
		if item, ok := runtimeByNode[row.NodeID][row.App+"/"+row.Stream]; ok {
			applyProxyRuntime(&view, item)
		}
		entry, seen := ports[row.NodeID]
		if !seen {
			cfg, err := m.nodes.ServerConfig(ctx, row.NodeID)
			entry = nodePorts{cfg: cfg, ok: err == nil}
			ports[row.NodeID] = entry
		}
		if mediaNode != nil && entry.ok {
			view.PlaybackURLs = playurl.Build(mediaNode.EffectivePlaybackHost(), entry.cfg, PullProxyApp, row.Stream)
		}
		views = append(views, view)
	}
	return views, nil
}

// ---------------------------------------------------------------------------
// hook 侧能力
// ---------------------------------------------------------------------------

// NoneReaderDecision 回答「这路接入源无人观看时关不关」。
//
// 返回 keep=false 表示让 ZLM 关流（按需模式），关掉之后下一次播放器请求会
// 触发 on_stream_not_found，由 Restore 重新拉起。
// 未登记的流一律返回 keep=false，即维持平台原有策略，不改变现网行为。
func (m *PullProxyManager) NoneReaderDecision(ctx context.Context, nodeID int64, app, stream string) (bool, error) {
	if m == nil || m.config == nil || nodeID <= 0 {
		return false, nil
	}
	row, err := m.config.GetByIdentity(ctx, nodeID, app, stream)
	if err != nil {
		if errors.Is(err, repo.ErrPullProxyNotFound) {
			return false, nil
		}
		return false, err
	}
	if !row.Enabled {
		return false, nil
	}
	return row.NoneReader == gbmodels.PullProxyNoneReaderKeep, nil
}

// Restore 按配置重建代理，供 on_stream_not_found 在按需模式下调用。
//
// 返回 false 表示这路流不归本管理器管（未登记或已停用），调用方应继续走
// 原有的自动点播判定。
func (m *PullProxyManager) Restore(ctx context.Context, nodeID int64, app, stream string) (bool, error) {
	if m == nil || m.config == nil || nodeID <= 0 {
		return false, nil
	}
	row, err := m.config.GetByIdentity(ctx, nodeID, app, stream)
	if err != nil {
		if errors.Is(err, repo.ErrPullProxyNotFound) {
			return false, nil
		}
		return false, err
	}
	if !row.Enabled {
		return false, nil
	}
	unlock := m.lockStream(nodeID, app, stream)
	defer unlock()
	// ⛔ 代理对象在、最近一次拉流也成功 ⇒ 流是活的，这次 on_stream_not_found
	// 只是某个协议（flv/hls/rtsp 各来一次）晚了一步。重建会把它删掉，
	// 正在看的人立刻断流 —— 而且删完还得靠下一次 hook 才拉回来。
	if runningPullProxy(ctx, m, *row) {
		return true, nil
	}
	return true, m.rebuildProxy(ctx, *row)
}

// ---------------------------------------------------------------------------
// 内部实现
// ---------------------------------------------------------------------------

type pullProxyConfig struct {
	TimeoutSec int
	RTPType    int
	NoneReader string
	RetryCount int
}

func normalizePullProxyConfig(timeoutSec, rtpType int, noneReader string, retryCount int) (pullProxyConfig, error) {
	fields := map[string]string{}
	if timeoutSec == 0 {
		timeoutSec = PullProxyDefaultTimeoutSec
	}
	if timeoutSec < 1 || timeoutSec > PullProxyMaxTimeoutSec {
		fields["timeoutSec"] = fmt.Sprintf("必须在 1-%d 秒之间", PullProxyMaxTimeoutSec)
	}
	if rtpType != 0 && rtpType != 1 {
		fields["rtpType"] = "只能是 0（TCP）或 1（UDP）"
	}
	noneReader = strings.TrimSpace(noneReader)
	if noneReader == "" {
		noneReader = gbmodels.PullProxyNoneReaderKeep
	}
	if noneReader != gbmodels.PullProxyNoneReaderKeep && noneReader != gbmodels.PullProxyNoneReaderOnDemand {
		fields["noneReader"] = "只能是 keep 或 ondemand"
	}
	if retryCount < PullProxyInfiniteRetry || retryCount > PullProxyMaxRetryCount {
		fields["retryCount"] = fmt.Sprintf("必须在 -1（无限）到 %d 之间", PullProxyMaxRetryCount)
	}
	if len(fields) > 0 {
		return pullProxyConfig{}, NewValidationError(fields)
	}
	return pullProxyConfig{TimeoutSec: timeoutSec, RTPType: rtpType, NoneReader: noneReader, RetryCount: retryCount}, nil
}

// PullProxyMaxNameLength 是名称的最大字符数（按字符算，不是字节）。
const PullProxyMaxNameLength = 64

// normalizePullProxyName 只做去空白：名称是纯展示字段，不改写用户输入。
func normalizePullProxyName(name string) string {
	return strings.TrimSpace(name)
}

func validatePullProxyName(name string) error {
	if utf8.RuneCountInString(normalizePullProxyName(name)) > PullProxyMaxNameLength {
		return NewValidationError(map[string]string{"name": fmt.Sprintf("不能超过 %d 个字符", PullProxyMaxNameLength)})
	}
	return nil
}

// PullProxyStreamID 由源地址生成稳定流 ID：同一地址永远同一个 ID，
// 删除重建、平台重启都不变，第三方播放器手里的地址因此长期有效。
func PullProxyStreamID(sourceURL string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(sourceURL)))
	return PullProxyStreamPrefix + hex.EncodeToString(sum[:])[:8]
}

func (m *PullProxyManager) requireDependencies() error {
	if m == nil || m.executor == nil || m.config == nil || m.nodes == nil {
		return NewInternalError("", "pull proxy manager dependencies are not configured")
	}
	return nil
}

func (m *PullProxyManager) requireActiveNode(ctx context.Context, nodeID int64) (*node.Node, error) {
	for _, candidate := range m.nodes.List() {
		if candidate == nil || candidate.ID != nodeID {
			continue
		}
		if !candidate.IsActive() {
			return nil, NewValidationError(map[string]string{"nodeId": "节点当前不可用"})
		}
		return candidate, nil
	}
	return nil, NewValidationError(map[string]string{"nodeId": "节点不存在"})
}

func (m *PullProxyManager) nodeIndex(ctx context.Context) map[int64]*node.Node {
	nodes := m.nodes.List()
	index := make(map[int64]*node.Node, len(nodes))
	for _, candidate := range nodes {
		if candidate != nil {
			index[candidate.ID] = candidate
		}
	}
	return index
}

func (m *PullProxyManager) addProxy(ctx context.Context, nodeID int64, stream, sourceURL string, cfg pullProxyConfig, enableAudio, enableMP4 bool) (string, error) {
	// auto_close 恒为 0：两种无人观看策略都由平台在 hook 里决定，
	// 不让 ZLM 自行关流，否则「按需重拉」会退化成「关了就再也起不来」。
	autoClose := 0
	audio := boolToInt(enableAudio)
	mp4 := boolToInt(enableMP4)
	result, err := m.executor.AddPull(ctx, nodeID, zlm.StreamProxyRequest{
		VHost: "__defaultVhost__", App: PullProxyApp, Stream: stream, URL: sourceURL,
		RetryCount: cfg.RetryCount, RTPType: cfg.RTPType, TimeoutSec: float64(cfg.TimeoutSec),
		AutoClose: &autoClose, EnableAudio: &audio, EnableMP4: &mp4,
	})
	if err != nil {
		return "", normalizeProxyError(err, nodeID)
	}
	if result == nil || strings.TrimSpace(result.Key) == "" {
		return "", NewInternalError(nodeIDString(nodeID), "ZLM 未返回代理 key")
	}
	return strings.TrimSpace(result.Key), nil
}

// rebuildProxy 删掉 ZLM 侧旧代理后按配置重建。
//
// ⛔ 必须先删：addStreamProxy 对已存在的 key 会失败，而按需模式关流之后
// 代理对象可能仍留在 ZLM 列表里（取决于 auto_del），不先删就会「启用了却拉不起来」。
func (m *PullProxyManager) rebuildProxy(ctx context.Context, row gbmodels.GbZLMPullProxy) error {
	cfg := pullProxyConfig{
		TimeoutSec: row.TimeoutSec,
		RTPType:    row.RTPType,
		NoneReader: row.NoneReader,
		RetryCount: row.RetryCount,
	}
	m.removeProxy(ctx, row.NodeID, row.App, row.Stream)
	if _, err := m.addProxy(ctx, row.NodeID, row.Stream, row.SourceURL, cfg, row.EnableAudio, row.EnableMP4); err != nil {
		return err
	}
	return nil
}

// removeProxy 删除 ZLM 侧代理，找不到视为已删除。
func (m *PullProxyManager) removeProxy(ctx context.Context, nodeID int64, app, stream string) {
	if m == nil || m.executor == nil {
		return
	}
	key, ok := m.findProxyKey(ctx, nodeID, app, stream)
	if !ok {
		return
	}
	m.deleteProxyBestEffort(ctx, nodeID, key)
}

func (m *PullProxyManager) deleteProxyBestEffort(ctx context.Context, nodeID int64, key string) {
	if key == "" {
		return
	}
	// 补偿删除必须独立于请求 context：请求被取消时仍要把 ZLM 侧清干净。
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, _ = m.executor.DeletePull(cleanupCtx, nodeID, key)
}

func (m *PullProxyManager) findProxyKey(ctx context.Context, nodeID int64, app, stream string) (string, bool) {
	items, err := m.executor.ListPull(ctx, nodeID)
	if err != nil {
		return "", false
	}
	for _, item := range items {
		if item.Src != nil && item.Src.App == app && item.Src.Stream == stream && item.Key != "" {
			return item.Key, true
		}
	}
	return "", false
}

func (m *PullProxyManager) registerLedgerBestEffort(ctx context.Context, actorUserID uint64, nodeID int64, key, stream string, parsed *url.URL, sourceURL string) {
	if m.ledger == nil {
		return
	}
	media := MediaIdentity{Schema: parsed.Scheme, Vhost: "__defaultVhost__", App: PullProxyApp, Stream: stream}
	identity := proxyLedgerIdentity(ProxyKindPull, nodeID, key, media)
	fingerprint := proxyLedgerFingerprint(ProxyKindPull, identity, sourceURL)
	_, _ = m.ledger.Register(ctx, repo.ManagedResourceRegistration{
		Identity: identity, CreatedBy: actorUserID, Fingerprint: fingerprint,
		Summary: "pull source " + redactPullProxyURL(sourceURL),
	})
}

func (m *PullProxyManager) tombstoneLedgerBestEffort(ctx context.Context, nodeID int64, app, stream string) {
	if m.ledger == nil {
		return
	}
	rows, err := m.ledger.List(ctx, repo.ManagedResourceFilter{NodeID: nodeID, ResourceType: ProxyResourceTypePull, App: app, Stream: stream})
	if err != nil {
		return
	}
	for _, row := range rows {
		if row.TombstonedAt != nil {
			continue
		}
		identity := repo.ManagedResourceIdentity{
			NodeID: row.NodeID, ResourceType: row.ResourceType, ResourceKey: row.ResourceKey,
			Schema: row.Schema, Vhost: row.Vhost, App: row.App, Stream: row.Stream,
		}
		_, _ = m.ledger.Tombstone(ctx, identity, m.clock().UTC())
	}
}

func (m *PullProxyManager) viewFromRow(row gbmodels.GbZLMPullProxy, mediaNode *node.Node) PullProxyView {
	view := PullProxyView{
		ID: row.ID, Name: row.Name, NodeID: row.NodeID, App: row.App, Stream: row.Stream,
		TimeoutSec: row.TimeoutSec, RTPType: row.RTPType, NoneReader: row.NoneReader,
		RetryCount: row.RetryCount, EnableAudio: row.EnableAudio, EnableMP4: row.EnableMP4,
		Enabled: row.Enabled, OwnerDeptID: row.OwnerDeptID, CreatedBy: row.CreatedBy, CreatedAt: row.CreatedAt.UnixMilli(),
	}
	if mediaNode != nil {
		view.NodeName = mediaNode.Name
	}
	return view
}

// fillRuntime 给单行视图补上 ZLM 运行态（列表页用批量索引，单行用这个）。
func (m *PullProxyManager) fillRuntime(ctx context.Context, view *PullProxyView) {
	if view == nil || m.executor == nil {
		return
	}
	items, err := m.executor.ListPull(ctx, view.NodeID)
	if err != nil {
		return
	}
	for _, item := range items {
		if item.Src != nil && item.Src.App == view.App && item.Src.Stream == view.Stream {
			applyProxyRuntime(view, item)
			return
		}
	}
}

func applyProxyRuntime(view *PullProxyView, item zlm.StreamProxyInfo) {
	view.Present = true
	view.Status = item.Status
	view.StatusText = safeProxyStatusText(item.StatusStr)
	view.LiveSecs = maxInt64(item.LiveSecs)
	view.ReaderCount = maxInt(item.TotalReaderCount)
	view.BytesSpeed = item.BytesSpeed
	view.RePullCount = maxInt(item.RePullCount)
	// status==0 是 ZLM 的「拉流成功」；非 0 是最近一次失败码，
	// 代理对象还在但流是断的，不能报成在线。
	view.Online = item.Status == 0
}

func (m *PullProxyManager) playbackURLs(ctx context.Context, nodeID int64, mediaNode *node.Node, stream string) playurl.URLs {
	if mediaNode == nil || m.nodes == nil {
		return playurl.URLs{}
	}
	cfg, err := m.nodes.ServerConfig(ctx, nodeID)
	if err != nil {
		return playurl.URLs{}
	}
	return playurl.Build(mediaNode.EffectivePlaybackHost(), cfg, PullProxyApp, stream)
}

// redactPullProxyURL 保留协议、账号、主机与路径，只把口令换成固定掩码。
//
// ⛔ 不能复用 ProxyURLSummary：它只给 scheme+host，运维看不出这是哪个相机的
// 哪条子码流，等于把「地址」这一列做废了。
func redactPullProxyURL(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" {
		return ""
	}
	auth := ""
	if parsed.User != nil {
		username := parsed.User.Username()
		if username == "" {
			auth = "******@"
		} else {
			auth = username + ":******@"
		}
	}
	return parsed.Scheme + "://" + auth + parsed.Host + parsed.EscapedPath()
}

func boolToInt(value bool) int {
	if value {
		return 1
	}
	return 0
}
