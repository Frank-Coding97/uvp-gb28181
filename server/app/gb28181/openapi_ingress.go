package gb28181

import (
	"context"
	"errors"
	"strconv"
	"time"

	"gorm.io/gorm"

	"uvplatform.com/uvp-gb28181/app/gb28181/playurl"
	gbzlmmanagement "uvplatform.com/uvp-gb28181/app/gb28181/zlm/management"
	gbzlmrepo "uvplatform.com/uvp-gb28181/app/gb28181/zlm/repo"
	"uvplatform.com/uvp-gb28181/app/openapi/adapters"
	"uvplatform.com/uvp-gb28181/app/openapi/resource"
)

// openAPIIngressService 是接入管理（推拉流）在 OpenAPI 侧的应用面。
//
// 依赖全部用取值函数而不是指针：SIP 重载会重建 zlmManagementCore，
// adapter 一旦在注册时抓住旧 manager，重载之后所有调用都会打到已停机的实例上。
type openAPIIngressService struct {
	db    func() *gorm.DB
	pull  func() *gbzlmmanagement.PullProxyManager
	push  func() *gbzlmmanagement.PushIngestManager
	nodes func() gbzlmmanagement.PullProxyNodeSource
}

func newOpenAPIIngressService(
	db func() *gorm.DB,
	pull func() *gbzlmmanagement.PullProxyManager,
	push func() *gbzlmmanagement.PushIngestManager,
	nodes func() gbzlmmanagement.PullProxyNodeSource,
) *openAPIIngressService {
	return &openAPIIngressService{db: db, pull: pull, push: push, nodes: nodes}
}

var (
	_ adapters.IngressPullService = (*openAPIIngressService)(nil)
	_ adapters.IngressPushService = (*openAPIIngressService)(nil)
)

// ---------------------------------------------------------------------------
// 拉流代理
// ---------------------------------------------------------------------------

func (s *openAPIIngressService) ListPullProxies(ctx context.Context, scope resource.DepartmentScope, query adapters.IngressPullQuery) (adapters.IngressPage[adapters.IngressPullView], error) {
	manager, deptIDs, err := s.pullContext(ctx, scope)
	if err != nil {
		return adapters.IngressPage[adapters.IngressPullView]{}, err
	}
	// 运行态筛选无法下推 SQL，只能取全量再内存过滤；部门过滤必须下推，
	// 否则每次列表都把别的部门的配置读进内存。
	listQuery := gbzlmmanagement.PullProxyListQuery{NodeID: query.NodeID, Keyword: query.Keyword, AllowedDeptIDs: deptIDs}
	switch query.State {
	case "disabled":
		disabled := false
		listQuery.Enabled = &disabled
	case "online", "offline":
		enabled := true
		listQuery.Enabled = &enabled
	}
	rows, err := manager.List(ctx, listQuery)
	if err != nil {
		return adapters.IngressPage[adapters.IngressPullView]{}, normalizeIngressError(err)
	}
	views := make([]adapters.IngressPullView, 0, len(rows))
	for _, row := range rows {
		if query.State == "online" || query.State == "offline" {
			if (query.State == "online") != row.Online {
				continue
			}
		}
		views = append(views, ingressPullView(row))
	}
	return ingressPage(views, query.Page, query.PageSize), nil
}

func (s *openAPIIngressService) GetPullProxy(ctx context.Context, scope resource.DepartmentScope, id uint64) (adapters.IngressPullView, error) {
	manager, deptIDs, err := s.pullContext(ctx, scope)
	if err != nil {
		return adapters.IngressPullView{}, err
	}
	view, err := manager.Get(ctx, id)
	if err != nil {
		return adapters.IngressPullView{}, normalizeIngressError(err)
	}
	if !ingressDeptVisible(deptIDs, view.OwnerDeptID) {
		// 越权与不存在同错误，不能让人靠换 id 探测别的部门有哪些配置。
		return adapters.IngressPullView{}, adapters.ErrNotFound
	}
	return ingressPullView(*view), nil
}

func (s *openAPIIngressService) CreatePullProxy(ctx context.Context, scope resource.DepartmentScope, in adapters.IngressPullCreate) (adapters.IngressPullView, error) {
	manager, _, err := s.pullContext(ctx, scope)
	if err != nil {
		return adapters.IngressPullView{}, err
	}
	nodeID := in.NodeID
	if nodeID <= 0 {
		nodeID, err = s.pickNode()
		if err != nil {
			return adapters.IngressPullView{}, err
		}
	}
	input := gbzlmmanagement.PullProxyCreateInput{
		Name: in.Name, NodeID: nodeID, SourceURL: in.SourceURL,
		OwnerDeptID: uint64(scope.OwnerDeptID),
	}
	if in.TimeoutSec != nil {
		input.TimeoutSec = *in.TimeoutSec
	}
	if in.RTPType != nil {
		input.RTPType = *in.RTPType
	}
	if in.NoneReader != nil {
		input.NoneReader = *in.NoneReader
	}
	if in.RetryCount != nil {
		input.RetryCount = *in.RetryCount
	}
	if in.EnableAudio != nil {
		input.EnableAudio = *in.EnableAudio
	}
	if in.EnableMP4 != nil {
		input.EnableMP4 = *in.EnableMP4
	}
	input.Enabled = in.Enabled
	view, err := manager.Create(ctx, uint64(scope.OwnerDeptID), input)
	if err != nil {
		return adapters.IngressPullView{}, normalizeIngressError(err)
	}
	return ingressPullView(*view), nil
}

func (s *openAPIIngressService) UpdatePullProxy(ctx context.Context, scope resource.DepartmentScope, id uint64, patch adapters.IngressPullPatch) (adapters.IngressPullView, error) {
	manager, deptIDs, err := s.pullContext(ctx, scope)
	if err != nil {
		return adapters.IngressPullView{}, err
	}
	current, err := manager.Get(ctx, id)
	if err != nil {
		return adapters.IngressPullView{}, normalizeIngressError(err)
	}
	if !ingressDeptVisible(deptIDs, current.OwnerDeptID) {
		return adapters.IngressPullView{}, adapters.ErrNotFound
	}
	// ⛔ 内部 Update 是全量覆盖语义：没传的字段会被清零（超时变 0、
	// 音频被关）。这里必须先读当前值补齐，未传即保留。
	merged := gbzlmmanagement.PullProxyPatch{
		Name: current.Name, TimeoutSec: current.TimeoutSec, RTPType: current.RTPType,
		NoneReader: current.NoneReader, RetryCount: current.RetryCount,
		EnableAudio: current.EnableAudio, EnableMP4: current.EnableMP4,
	}
	if patch.Name != nil {
		merged.Name = *patch.Name
	}
	if patch.TimeoutSec != nil {
		merged.TimeoutSec = *patch.TimeoutSec
	}
	if patch.RTPType != nil {
		merged.RTPType = *patch.RTPType
	}
	if patch.NoneReader != nil {
		merged.NoneReader = *patch.NoneReader
	}
	if patch.RetryCount != nil {
		merged.RetryCount = *patch.RetryCount
	}
	if patch.EnableAudio != nil {
		merged.EnableAudio = *patch.EnableAudio
	}
	if patch.EnableMP4 != nil {
		merged.EnableMP4 = *patch.EnableMP4
	}
	view, err := manager.Update(ctx, id, merged)
	if err != nil {
		return adapters.IngressPullView{}, normalizeIngressError(err)
	}
	return ingressPullView(*view), nil
}

func (s *openAPIIngressService) SetPullProxyEnabled(ctx context.Context, scope resource.DepartmentScope, id uint64, enabled bool) (adapters.IngressPullView, error) {
	manager, err := s.requirePullInScope(ctx, scope, id)
	if err != nil {
		return adapters.IngressPullView{}, err
	}
	view, err := manager.SetEnabled(ctx, id, enabled)
	if err != nil {
		return adapters.IngressPullView{}, normalizeIngressError(err)
	}
	return ingressPullView(*view), nil
}

func (s *openAPIIngressService) StartPullProxy(ctx context.Context, scope resource.DepartmentScope, id uint64) (adapters.IngressPullView, error) {
	manager, err := s.requirePullInScope(ctx, scope, id)
	if err != nil {
		return adapters.IngressPullView{}, err
	}
	view, err := manager.StartStream(ctx, id)
	if err != nil {
		return adapters.IngressPullView{}, normalizeIngressError(err)
	}
	return ingressPullView(*view), nil
}

func (s *openAPIIngressService) StopPullProxy(ctx context.Context, scope resource.DepartmentScope, id uint64) (adapters.IngressPullView, error) {
	manager, err := s.requirePullInScope(ctx, scope, id)
	if err != nil {
		return adapters.IngressPullView{}, err
	}
	view, err := manager.StopStream(ctx, id)
	if err != nil {
		return adapters.IngressPullView{}, normalizeIngressError(err)
	}
	return ingressPullView(*view), nil
}

func (s *openAPIIngressService) DeletePullProxy(ctx context.Context, scope resource.DepartmentScope, id uint64) error {
	manager, err := s.requirePullInScope(ctx, scope, id)
	if err != nil {
		return err
	}
	return normalizeIngressError(manager.Delete(ctx, id))
}

// ---------------------------------------------------------------------------
// 推流接入
// ---------------------------------------------------------------------------

func (s *openAPIIngressService) ListPushIngests(ctx context.Context, scope resource.DepartmentScope, query adapters.IngressPushQuery) (adapters.IngressPage[adapters.IngressPushView], error) {
	manager, deptIDs, err := s.pushContext(ctx, scope)
	if err != nil {
		return adapters.IngressPage[adapters.IngressPushView]{}, err
	}
	rows, err := manager.List(ctx, gbzlmmanagement.PushIngestListQuery{
		NodeID: query.NodeID, Keyword: query.Keyword, AllowedDeptIDs: deptIDs,
	})
	if err != nil {
		return adapters.IngressPage[adapters.IngressPushView]{}, normalizeIngressError(err)
	}
	views := make([]adapters.IngressPushView, 0, len(rows))
	for _, row := range rows {
		views = append(views, ingressPushView(row))
	}
	return ingressPage(views, query.Page, query.PageSize), nil
}

func (s *openAPIIngressService) GetPushIngest(ctx context.Context, scope resource.DepartmentScope, id uint64) (adapters.IngressPushView, error) {
	manager, deptIDs, err := s.pushContext(ctx, scope)
	if err != nil {
		return adapters.IngressPushView{}, err
	}
	view, err := manager.Get(ctx, id)
	if err != nil {
		return adapters.IngressPushView{}, normalizeIngressError(err)
	}
	if !ingressDeptVisible(deptIDs, view.OwnerDeptID) {
		return adapters.IngressPushView{}, adapters.ErrNotFound
	}
	return ingressPushView(*view), nil
}

func (s *openAPIIngressService) CreatePushIngest(ctx context.Context, scope resource.DepartmentScope, in adapters.IngressPushCreate) (adapters.IngressPushView, error) {
	manager, _, err := s.pushContext(ctx, scope)
	if err != nil {
		return adapters.IngressPushView{}, err
	}
	nodeID := in.NodeID
	if nodeID <= 0 {
		nodeID, err = s.pickNode()
		if err != nil {
			return adapters.IngressPushView{}, err
		}
	}
	view, err := manager.Create(ctx, uint64(scope.OwnerDeptID), gbzlmmanagement.PushIngestCreateInput{
		NodeID: nodeID, App: in.App, Stream: in.Stream, Name: in.Name,
		EnableAudio: in.EnableAudio, RecordEnabled: in.RecordEnabled,
		OwnerDeptID: uint64(scope.OwnerDeptID),
	})
	if err != nil {
		return adapters.IngressPushView{}, normalizeIngressError(err)
	}
	return ingressPushView(*view), nil
}

func (s *openAPIIngressService) UpdatePushIngest(ctx context.Context, scope resource.DepartmentScope, id uint64, patch adapters.IngressPushPatch) (adapters.IngressPushView, error) {
	manager, err := s.requirePushInScope(ctx, scope, id)
	if err != nil {
		return adapters.IngressPushView{}, err
	}
	// ⛔ 名称不能直接透传空串：manager 的 UpdateMeta 是覆盖写，
	// 未传 name 会变成「清空备注」。必须先读当前值。
	current, err := manager.Get(ctx, id)
	if err != nil {
		return adapters.IngressPushView{}, normalizeIngressError(err)
	}
	name := current.Name
	if patch.Name != nil {
		name = *patch.Name
	}
	view, err := manager.Update(ctx, id, gbzlmmanagement.PushIngestPatch{
		Enabled: patch.Enabled, EnableAudio: patch.EnableAudio, RecordEnabled: patch.RecordEnabled,
		Name: name,
	})
	if err != nil {
		return adapters.IngressPushView{}, normalizeIngressError(err)
	}
	return ingressPushView(*view), nil
}

func (s *openAPIIngressService) ResetPushIngestSecret(ctx context.Context, scope resource.DepartmentScope, id uint64) (adapters.IngressPushView, error) {
	manager, err := s.requirePushInScope(ctx, scope, id)
	if err != nil {
		return adapters.IngressPushView{}, err
	}
	view, err := manager.ResetSecret(ctx, id)
	if err != nil {
		return adapters.IngressPushView{}, normalizeIngressError(err)
	}
	return ingressPushView(*view), nil
}

func (s *openAPIIngressService) StopPushIngestStream(ctx context.Context, scope resource.DepartmentScope, id uint64) (adapters.IngressPushStopResult, error) {
	manager, err := s.requirePushInScope(ctx, scope, id)
	if err != nil {
		return adapters.IngressPushStopResult{}, err
	}
	result, err := manager.StopStream(ctx, id)
	if err != nil {
		return adapters.IngressPushStopResult{}, normalizeIngressError(err)
	}
	stop := adapters.IngressPushStopResult{ID: ingressIDText(id)}
	if result != nil {
		stop.Closed = result.Closed
	}
	return stop, nil
}

func (s *openAPIIngressService) DeletePushIngest(ctx context.Context, scope resource.DepartmentScope, id uint64) error {
	manager, err := s.requirePushInScope(ctx, scope, id)
	if err != nil {
		return err
	}
	return normalizeIngressError(manager.Delete(ctx, id))
}

// ---------------------------------------------------------------------------
// 内部辅助
// ---------------------------------------------------------------------------

// pullContext 解析部门范围并取当前 manager。
func (s *openAPIIngressService) pullContext(ctx context.Context, scope resource.DepartmentScope) (*gbzlmmanagement.PullProxyManager, []uint, error) {
	if s == nil || s.pull == nil {
		return nil, nil, adapters.ErrUnavailable
	}
	manager := s.pull()
	if manager == nil {
		return nil, nil, adapters.ErrUnavailable
	}
	deptIDs, err := s.resolveDepartments(ctx, scope)
	if err != nil {
		return nil, nil, err
	}
	return manager, deptIDs, nil
}

func (s *openAPIIngressService) pushContext(ctx context.Context, scope resource.DepartmentScope) (*gbzlmmanagement.PushIngestManager, []uint, error) {
	if s == nil || s.push == nil {
		return nil, nil, adapters.ErrUnavailable
	}
	manager := s.push()
	if manager == nil {
		return nil, nil, adapters.ErrUnavailable
	}
	deptIDs, err := s.resolveDepartments(ctx, scope)
	if err != nil {
		return nil, nil, err
	}
	return manager, deptIDs, nil
}

// requirePullInScope 在写操作前确认归属。
//
// ⛔ 必须在调 manager 之前：SetEnabled/Start/Stop/Delete 会真的动 ZLM
// （重建代理、踢掉观看者、删配置），越权放进去就是跨部门操作媒体流。
func (s *openAPIIngressService) requirePullInScope(ctx context.Context, scope resource.DepartmentScope, id uint64) (*gbzlmmanagement.PullProxyManager, error) {
	manager, deptIDs, err := s.pullContext(ctx, scope)
	if err != nil {
		return nil, err
	}
	ownerDeptID, err := manager.OwnerDeptOf(ctx, id)
	if err != nil {
		return nil, normalizeIngressError(err)
	}
	if !ingressDeptVisible(deptIDs, ownerDeptID) {
		return nil, adapters.ErrNotFound
	}
	return manager, nil
}

func (s *openAPIIngressService) requirePushInScope(ctx context.Context, scope resource.DepartmentScope, id uint64) (*gbzlmmanagement.PushIngestManager, error) {
	manager, deptIDs, err := s.pushContext(ctx, scope)
	if err != nil {
		return nil, err
	}
	ownerDeptID, err := manager.OwnerDeptOf(ctx, id)
	if err != nil {
		return nil, normalizeIngressError(err)
	}
	if !ingressDeptVisible(deptIDs, ownerDeptID) {
		return nil, adapters.ErrNotFound
	}
	return manager, nil
}

func (s *openAPIIngressService) resolveDepartments(ctx context.Context, scope resource.DepartmentScope) ([]uint, error) {
	if s == nil || s.db == nil {
		return nil, adapters.ErrUnavailable
	}
	db := s.db()
	if db == nil {
		return nil, adapters.ErrUnavailable
	}
	deptIDs, err := resource.ResolveDepartmentIDs(ctx, db, scope)
	if err != nil {
		if errors.Is(err, resource.ErrResourceNotFound) {
			return nil, adapters.ErrNotFound
		}
		return nil, adapters.ErrUnavailable
	}
	return deptIDs, nil
}

// pickNode 在调用方没指定节点时选一个可用的。
//
// 对外 API 不能让第三方知道内部节点编号，所以必须能自动选；选第一个
// 活跃节点即可 —— 拉流代理是轻量对象，没有负载均衡的必要。
func (s *openAPIIngressService) pickNode() (int64, error) {
	if s == nil || s.nodes == nil {
		return 0, adapters.ErrUnavailable
	}
	source := s.nodes()
	if source == nil {
		return 0, adapters.ErrUnavailable
	}
	for _, node := range source.List() {
		if node != nil && node.IsActive() {
			return node.ID, nil
		}
	}
	// 没有可用节点属于平台状态，不是调用方参数错。
	return 0, adapters.ErrUnavailable
}

func ingressDeptVisible(deptIDs []uint, ownerDeptID uint64) bool {
	for _, id := range deptIDs {
		if uint64(id) == ownerDeptID {
			return true
		}
	}
	return false
}

func ingressIDText(id uint64) string {
	return strconv.FormatUint(id, 10)
}

// ingressPage 按请求的页码切页。总数用过滤后的真实条数，
// 不用 management.Paginate 的 truncated 语义（那个会把 total 截成上限值）。
func ingressPage[T any](items []T, page, pageSize int) adapters.IngressPage[T] {
	normalized := gbzlmmanagement.PageRequest{Page: page, PageSize: pageSize}.Normalize()
	result := adapters.IngressPage[T]{
		Items:    make([]T, 0),
		Page:     normalized.Page,
		PageSize: normalized.PageSize,
		Total:    int64(len(items)),
	}
	start := (normalized.Page - 1) * normalized.PageSize
	if start >= len(items) {
		return result
	}
	end := start + normalized.PageSize
	if end > len(items) {
		end = len(items)
	}
	result.Items = append(result.Items, items[start:end]...)
	return result
}

func ingressPullView(view gbzlmmanagement.PullProxyView) adapters.IngressPullView {
	return adapters.IngressPullView{
		ID: ingressIDText(view.ID), Name: view.Name,
		NodeID: view.NodeID, NodeName: view.NodeName, App: view.App, Stream: view.Stream,
		SourceURL: view.SourceURL, TimeoutSec: view.TimeoutSec, RTPType: view.RTPType,
		NoneReader: view.NoneReader, RetryCount: view.RetryCount,
		EnableAudio: view.EnableAudio, EnableMP4: view.EnableMP4, Enabled: view.Enabled,
		CreatedAt: time.UnixMilli(view.CreatedAt).UTC(),
		Present:   view.Present, Online: view.Online, Status: view.Status, StatusText: view.StatusText,
		LiveSecs: view.LiveSecs, ReaderCount: view.ReaderCount, BytesSpeed: view.BytesSpeed, RePullCount: view.RePullCount,
		PlaybackURLs: ingressPlaybackURLs(view.PlaybackURLs),
	}
}

func ingressPushView(view gbzlmmanagement.PushIngestView) adapters.IngressPushView {
	return adapters.IngressPushView{
		ID: ingressIDText(view.ID), NodeID: view.NodeID, NodeName: view.NodeName,
		App: view.App, Stream: view.Stream, Name: view.Name, Secret: view.Secret,
		Enabled: view.Enabled, EnableAudio: view.EnableAudio, RecordEnabled: view.RecordEnabled,
		RTMPURL: view.RTMPURL, RTSPURL: view.RTSPURL, PortsProbed: view.PortsProbed,
		Online: view.Online, ReaderCount: view.ReaderCount, BytesSpeed: view.BytesSpeed, LiveSecs: view.LiveSecs,
		PlaybackURLs: ingressPlaybackURLs(view.PlaybackURLs),
		CreatedAt:    time.UnixMilli(view.CreatedAt).UTC(),
	}
}

func ingressPlaybackURLs(urls playurl.URLs) map[string]string {
	result := make(map[string]string, 12)
	for key, value := range map[string]*string{
		"wsFlv": urls.WSFLV, "httpFlv": urls.HTTPFLV, "wssFlv": urls.WSSFLV, "httpsFlv": urls.HTTPSFLV,
		"wsFmp4": urls.WSFMP4, "httpFmp4": urls.HTTPFMP4, "wssFmp4": urls.WSSFMP4, "httpsFmp4": urls.HTTPSFMP4,
		"hls": urls.HLS, "httpsHls": urls.HTTPSHLS,
		"wsTs": urls.WSTS, "httpTs": urls.HTTPSTS, "wssTs": urls.WSSTS, "httpsTs": urls.HTTPSSTS,
		"webrtc": urls.WebRTC,
	} {
		if value != nil && *value != "" {
			result[key] = *value
		}
	}
	return result
}

// normalizeIngressError 把内部错误归一到 OpenAPI 的公开分类。
//
// ⛔ 上游拒绝（源站连不上、口令错）是调用方可修复的问题，必须落在
// 参数错误而不是 503 —— 否则第三方会一直重试一个永远失败的请求。
func normalizeIngressError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, gbzlmrepo.ErrPullProxyNotFound) || errors.Is(err, gbzlmrepo.ErrPushIngestNotFound) {
		return adapters.ErrNotFound
	}
	var validation *gbzlmmanagement.ValidationError
	if errors.As(err, &validation) {
		return adapters.ErrInvalidRequest
	}
	var managementError *gbzlmmanagement.ManagementError
	if errors.As(err, &managementError) {
		switch managementError.Code {
		case gbzlmmanagement.CodeInvalidRequest, gbzlmmanagement.CodeUpstreamRejected,
			gbzlmmanagement.CodeNodeNotFound, gbzlmmanagement.CodeForbidden,
			gbzlmmanagement.CodeUnsupportedCapability:
			return adapters.ErrInvalidRequest
		default:
			return adapters.ErrUnavailable
		}
	}
	return adapters.ErrUnavailable
}
