package adapters

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	catalogruntime "uvplatform.com/uvp-gb28181/app/openapi/catalog/runtime"
	"uvplatform.com/uvp-gb28181/app/openapi/contracts"
	"uvplatform.com/uvp-gb28181/app/openapi/resource"
)

// 接入管理（推拉流）的 OpenAPI 适配器。
//
// 与设备域的差别：资源标识是平台主键（字符串形式的数字），没有国标编码，
// 因此不存在「设备代次」「通道归属」这类校验，权限只剩一条：归属部门是否
// 在当前客户端的数据范围内。这条判定由 IngressPullService / IngressPushService
// 的实现负责（它们能拿到 db 和 manager），adapter 只做形状转换与错误归一。

const (
	IngressPullListAdapterKey   = "resource.ingress.pull.list.v1"
	IngressPullInfoAdapterKey   = "resource.ingress.pull.info.v1"
	IngressPullCreateAdapterKey = "resource.ingress.pull.create.v1"
	IngressPullUpdateAdapterKey = "resource.ingress.pull.update.v1"
	IngressPullEnableAdapterKey = "resource.ingress.pull.enabled.v1"
	IngressPullStartAdapterKey  = "resource.ingress.pull.start.v1"
	IngressPullStopAdapterKey   = "resource.ingress.pull.stop.v1"
	IngressPullDeleteAdapterKey = "resource.ingress.pull.delete.v1"

	IngressPushListAdapterKey   = "resource.ingress.push.list.v1"
	IngressPushInfoAdapterKey   = "resource.ingress.push.info.v1"
	IngressPushCreateAdapterKey = "resource.ingress.push.create.v1"
	IngressPushUpdateAdapterKey = "resource.ingress.push.update.v1"
	IngressPushSecretAdapterKey = "resource.ingress.push.reset.v1"
	IngressPushStopAdapterKey   = "resource.ingress.push.stop.v1"
	IngressPushDeleteAdapterKey = "resource.ingress.push.delete.v1"
)

// IngressPullView 是拉流代理的对外形状。
//
// ⛔ 不要直接返回内部 management.PullProxyView：它带 ownerDeptId / createdBy
// 这类内部标识，一旦进了公开契约就再也收不回来。
type IngressPullView struct {
	ID           string            `json:"id"`
	Name         string            `json:"name"`
	NodeID       int64             `json:"nodeId"`
	NodeName     string            `json:"nodeName"`
	App          string            `json:"app"`
	Stream       string            `json:"stream"`
	SourceURL    string            `json:"sourceUrl"`
	TimeoutSec   int               `json:"timeoutSec"`
	RTPType      int               `json:"rtpType"`
	NoneReader   string            `json:"noneReader"`
	RetryCount   int               `json:"retryCount"`
	EnableAudio  bool              `json:"enableAudio"`
	EnableMP4    bool              `json:"enableMp4"`
	Enabled      bool              `json:"enabled"`
	CreatedAt    time.Time         `json:"createdAt"`
	Present      bool              `json:"present"`
	Online       bool              `json:"online"`
	Status       int               `json:"status"`
	StatusText   string            `json:"statusText"`
	LiveSecs     int64             `json:"liveSecs"`
	ReaderCount  int               `json:"readerCount"`
	BytesSpeed   uint64            `json:"bytesSpeed"`
	RePullCount  int               `json:"rePullCount"`
	PlaybackURLs map[string]string `json:"playbackUrls"`
}

// IngressPushView 是推流接入的对外形状。secret 与带 key 的地址必须返回：
// 这个能力的核心用途就是把地址交给推流方。
type IngressPushView struct {
	ID            string            `json:"id"`
	NodeID        int64             `json:"nodeId"`
	NodeName      string            `json:"nodeName"`
	App           string            `json:"app"`
	Stream        string            `json:"stream"`
	Name          string            `json:"name"`
	Secret        string            `json:"secret"`
	Enabled       bool              `json:"enabled"`
	EnableAudio   bool              `json:"enableAudio"`
	RecordEnabled bool              `json:"recordEnabled"`
	RTMPURL       string            `json:"rtmpUrl"`
	RTSPURL       string            `json:"rtspUrl"`
	PortsProbed   bool              `json:"portsProbed"`
	Online        bool              `json:"online"`
	ReaderCount   int               `json:"readerCount"`
	BytesSpeed    uint64            `json:"bytesSpeed"`
	LiveSecs      int64             `json:"liveSecs"`
	PlaybackURLs  map[string]string `json:"playbackUrls"`
	CreatedAt     time.Time         `json:"createdAt"`
}

// IngressPage 是两类列表共用的分页外壳。
type IngressPage[T any] struct {
	Items    []T   `json:"items"`
	Page     int   `json:"page"`
	PageSize int   `json:"pageSize"`
	Total    int64 `json:"total"`
}

// IngressPullQuery 是拉流列表的筛选条件。
type IngressPullQuery struct {
	Keyword  string
	NodeID   int64
	State    string
	Page     int
	PageSize int
}

// IngressPushQuery 是推流列表的筛选条件（推流没有运行态筛选）。
type IngressPushQuery struct {
	Keyword  string
	NodeID   int64
	Page     int
	PageSize int
}

// IngressPullCreate 是新建拉流代理的可写字段。NodeID 为 0 表示由平台选节点。
type IngressPullCreate struct {
	Name        string
	NodeID      int64
	SourceURL   string
	TimeoutSec  *int
	RTPType     *int
	NoneReader  *string
	RetryCount  *int
	EnableAudio *bool
	EnableMP4   *bool
	Enabled     *bool
}

// IngressPullPatch 是部分更新：nil 表示保留原值。
//
// ⛔ 不能把 nil 当成零值直接写库：内部 Update 是全量覆盖语义，未传字段
// 会被清零（超时变 0、重试变 0、音频被关掉），必须由服务实现先读后合并。
type IngressPullPatch struct {
	Name        *string
	TimeoutSec  *int
	RTPType     *int
	NoneReader  *string
	RetryCount  *int
	EnableAudio *bool
	EnableMP4   *bool
}

// IngressPushCreate 是新建推流接入的可写字段。NodeID 为 0 表示由平台选节点。
type IngressPushCreate struct {
	NodeID        int64
	App           string
	Stream        string
	Name          string
	EnableAudio   *bool
	RecordEnabled bool
}

// IngressPushPatch 是部分更新：nil 表示保留原值。
type IngressPushPatch struct {
	Name          *string
	Enabled       *bool
	EnableAudio   *bool
	RecordEnabled *bool
}

// IngressPullService 是拉流代理的应用面。
type IngressPullService interface {
	ListPullProxies(context.Context, resource.DepartmentScope, IngressPullQuery) (IngressPage[IngressPullView], error)
	GetPullProxy(context.Context, resource.DepartmentScope, uint64) (IngressPullView, error)
	CreatePullProxy(context.Context, resource.DepartmentScope, IngressPullCreate) (IngressPullView, error)
	UpdatePullProxy(context.Context, resource.DepartmentScope, uint64, IngressPullPatch) (IngressPullView, error)
	SetPullProxyEnabled(context.Context, resource.DepartmentScope, uint64, bool) (IngressPullView, error)
	StartPullProxy(context.Context, resource.DepartmentScope, uint64) (IngressPullView, error)
	StopPullProxy(context.Context, resource.DepartmentScope, uint64) (IngressPullView, error)
	DeletePullProxy(context.Context, resource.DepartmentScope, uint64) error
}

// IngressPushService 是推流接入的应用面。
type IngressPushService interface {
	ListPushIngests(context.Context, resource.DepartmentScope, IngressPushQuery) (IngressPage[IngressPushView], error)
	GetPushIngest(context.Context, resource.DepartmentScope, uint64) (IngressPushView, error)
	CreatePushIngest(context.Context, resource.DepartmentScope, IngressPushCreate) (IngressPushView, error)
	UpdatePushIngest(context.Context, resource.DepartmentScope, uint64, IngressPushPatch) (IngressPushView, error)
	ResetPushIngestSecret(context.Context, resource.DepartmentScope, uint64) (IngressPushView, error)
	StopPushIngestStream(context.Context, resource.DepartmentScope, uint64) (IngressPushStopResult, error)
	DeletePushIngest(context.Context, resource.DepartmentScope, uint64) error
}

// IngressPushStopResult 是断开推流的结果：closed=false 表示调用时已经没在推，
// 这不是失败，界面刷新一下就对了。
type IngressPushStopResult struct {
	ID     string `json:"id"`
	Closed bool   `json:"closed"`
}

type ingressAdapter struct {
	key, scope, method string
	pull               IngressPullService
	push               IngressPushService
}

// NewIngressAdapterRegistrations 注册 15 个接入管理操作。
func NewIngressAdapterRegistrations(pull IngressPullService, push IngressPushService) []catalogruntime.AdapterRegistration {
	definitions := []struct{ key, scope, method string }{
		{IngressPullListAdapterKey, contracts.IngressPullListScope, "GET"},
		{IngressPullInfoAdapterKey, contracts.IngressPullInfoScope, "GET"},
		{IngressPullCreateAdapterKey, contracts.IngressPullCreateScope, "POST"},
		{IngressPullUpdateAdapterKey, contracts.IngressPullUpdateScope, "POST"},
		{IngressPullEnableAdapterKey, contracts.IngressPullEnableScope, "POST"},
		{IngressPullStartAdapterKey, contracts.IngressPullStartScope, "POST"},
		{IngressPullStopAdapterKey, contracts.IngressPullStopScope, "POST"},
		{IngressPullDeleteAdapterKey, contracts.IngressPullDeleteScope, "POST"},
		{IngressPushListAdapterKey, contracts.IngressPushListScope, "GET"},
		{IngressPushInfoAdapterKey, contracts.IngressPushInfoScope, "GET"},
		{IngressPushCreateAdapterKey, contracts.IngressPushCreateScope, "POST"},
		{IngressPushUpdateAdapterKey, contracts.IngressPushUpdateScope, "POST"},
		{IngressPushSecretAdapterKey, contracts.IngressPushSecretScope, "POST"},
		{IngressPushStopAdapterKey, contracts.IngressPushStopScope, "POST"},
		{IngressPushDeleteAdapterKey, contracts.IngressPushDeleteScope, "POST"},
	}
	result := make([]catalogruntime.AdapterRegistration, 0, len(definitions))
	for _, definition := range definitions {
		adapter := &ingressAdapter{key: definition.key, scope: definition.scope, method: definition.method, pull: pull, push: push}
		result = append(result, catalogruntime.AdapterRegistration{
			Key: adapter.key, ContractVersion: ResourceAdapterContractVersion, Adapter: adapter,
		})
	}
	return result
}

func (a *ingressAdapter) Key() string { return a.key }

func (a *ingressAdapter) Execute(ctx context.Context, inv catalogruntime.Invocation) (data any, err error) {
	defer func() {
		if recover() != nil {
			data, err = nil, ErrUnavailable
		}
	}()
	if a == nil || ctx == nil || inv.Scope != a.scope || strings.ToUpper(inv.Method) != a.method {
		return nil, ErrInvalidRequest
	}
	req, ok := inv.Value.(Request)
	if !ok || req.ClientID <= 0 {
		return nil, ErrInvalidRequest
	}
	if err = validateResourceScope(req.ResourceScope); err != nil {
		return nil, err
	}
	// 写操作的 query 必须为空、读操作必须没有 body：两类输入混用说明
	// 请求形状与契约不符，直接拒绝而不是猜。
	if a.method == "GET" {
		if len(inv.Body) != 0 {
			return nil, ErrInvalidRequest
		}
	} else if len(inv.Query) != 0 || len(req.Query) != 0 {
		return nil, ErrInvalidRequest
	}

	switch a.scope {
	case contracts.IngressPullListScope:
		if len(inv.Params) != 0 || a.pull == nil {
			return nil, ErrInvalidRequest
		}
		query, queryErr := ingressPullQuery(req)
		if queryErr != nil {
			return nil, queryErr
		}
		page, listErr := a.pull.ListPullProxies(ctx, req.ResourceScope, query)
		return page, ingressError(listErr)

	case contracts.IngressPullInfoScope:
		id, idErr := ingressTargetID(inv)
		if idErr != nil || a.pull == nil {
			return nil, ErrInvalidRequest
		}
		view, getErr := a.pull.GetPullProxy(ctx, req.ResourceScope, id)
		return view, ingressError(getErr)

	case contracts.IngressPullCreateScope:
		if len(inv.Params) != 0 || a.pull == nil {
			return nil, ErrInvalidRequest
		}
		var input IngressPullCreate
		if decodeResourceUpdate(inv.Body, &input) != nil {
			return nil, ErrInvalidRequest
		}
		view, createErr := a.pull.CreatePullProxy(ctx, req.ResourceScope, input)
		return view, ingressError(createErr)

	case contracts.IngressPullUpdateScope:
		id, idErr := ingressTargetID(inv)
		if idErr != nil || a.pull == nil {
			return nil, ErrInvalidRequest
		}
		var patch IngressPullPatch
		if decodeResourceUpdate(inv.Body, &patch) != nil {
			return nil, ErrInvalidRequest
		}
		view, updateErr := a.pull.UpdatePullProxy(ctx, req.ResourceScope, id, patch)
		return view, ingressError(updateErr)

	case contracts.IngressPullEnableScope:
		id, idErr := ingressTargetID(inv)
		if idErr != nil || a.pull == nil {
			return nil, ErrInvalidRequest
		}
		var body struct {
			Enabled *bool `json:"enabled"`
		}
		if decodeResourceUpdate(inv.Body, &body) != nil || body.Enabled == nil {
			return nil, ErrInvalidRequest
		}
		view, enableErr := a.pull.SetPullProxyEnabled(ctx, req.ResourceScope, id, *body.Enabled)
		return view, ingressError(enableErr)

	case contracts.IngressPullStartScope:
		id, idErr := ingressTargetID(inv)
		if idErr != nil || a.pull == nil {
			return nil, ErrInvalidRequest
		}
		if err = ingressRequireEmptyBody(inv.Body); err != nil {
			return nil, err
		}
		view, startErr := a.pull.StartPullProxy(ctx, req.ResourceScope, id)
		return view, ingressError(startErr)

	case contracts.IngressPullStopScope:
		id, idErr := ingressTargetID(inv)
		if idErr != nil || a.pull == nil {
			return nil, ErrInvalidRequest
		}
		if err = ingressRequireEmptyBody(inv.Body); err != nil {
			return nil, err
		}
		view, stopErr := a.pull.StopPullProxy(ctx, req.ResourceScope, id)
		return view, ingressError(stopErr)

	case contracts.IngressPullDeleteScope:
		id, idErr := ingressTargetID(inv)
		if idErr != nil || a.pull == nil {
			return nil, ErrInvalidRequest
		}
		if err = ingressRequireConfirmed(inv.Body); err != nil {
			return nil, err
		}
		if deleteErr := a.pull.DeletePullProxy(ctx, req.ResourceScope, id); deleteErr != nil {
			return nil, ingressError(deleteErr)
		}
		return map[string]string{"id": strconv.FormatUint(id, 10)}, nil

	case contracts.IngressPushListScope:
		if len(inv.Params) != 0 || a.push == nil {
			return nil, ErrInvalidRequest
		}
		query, queryErr := ingressPushQuery(req)
		if queryErr != nil {
			return nil, queryErr
		}
		page, listErr := a.push.ListPushIngests(ctx, req.ResourceScope, query)
		return page, ingressError(listErr)

	case contracts.IngressPushInfoScope:
		id, idErr := ingressTargetID(inv)
		if idErr != nil || a.push == nil {
			return nil, ErrInvalidRequest
		}
		view, getErr := a.push.GetPushIngest(ctx, req.ResourceScope, id)
		return view, ingressError(getErr)

	case contracts.IngressPushCreateScope:
		if len(inv.Params) != 0 || a.push == nil {
			return nil, ErrInvalidRequest
		}
		var input IngressPushCreate
		if decodeResourceUpdate(inv.Body, &input) != nil {
			return nil, ErrInvalidRequest
		}
		view, createErr := a.push.CreatePushIngest(ctx, req.ResourceScope, input)
		return view, ingressError(createErr)

	case contracts.IngressPushUpdateScope:
		id, idErr := ingressTargetID(inv)
		if idErr != nil || a.push == nil {
			return nil, ErrInvalidRequest
		}
		var patch IngressPushPatch
		if decodeResourceUpdate(inv.Body, &patch) != nil {
			return nil, ErrInvalidRequest
		}
		view, updateErr := a.push.UpdatePushIngest(ctx, req.ResourceScope, id, patch)
		return view, ingressError(updateErr)

	case contracts.IngressPushSecretScope:
		id, idErr := ingressTargetID(inv)
		if idErr != nil || a.push == nil {
			return nil, ErrInvalidRequest
		}
		if err = ingressRequireEmptyBody(inv.Body); err != nil {
			return nil, err
		}
		view, resetErr := a.push.ResetPushIngestSecret(ctx, req.ResourceScope, id)
		return view, ingressError(resetErr)

	case contracts.IngressPushStopScope:
		id, idErr := ingressTargetID(inv)
		if idErr != nil || a.push == nil {
			return nil, ErrInvalidRequest
		}
		if err = ingressRequireEmptyBody(inv.Body); err != nil {
			return nil, err
		}
		result, stopErr := a.push.StopPushIngestStream(ctx, req.ResourceScope, id)
		return result, ingressError(stopErr)

	case contracts.IngressPushDeleteScope:
		id, idErr := ingressTargetID(inv)
		if idErr != nil || a.push == nil {
			return nil, ErrInvalidRequest
		}
		if err = ingressRequireConfirmed(inv.Body); err != nil {
			return nil, err
		}
		if deleteErr := a.push.DeletePushIngest(ctx, req.ResourceScope, id); deleteErr != nil {
			return nil, ingressError(deleteErr)
		}
		return map[string]string{"id": strconv.FormatUint(id, 10)}, nil
	}
	return nil, ErrUnavailable
}

// ingressTargetID 取出并校验资源主键。契约把 id 定义成字符串，这里转成数字：
// 非数字、前导零、0 一律按参数错误处理，不留给下层猜。
func ingressTargetID(inv catalogruntime.Invocation) (uint64, error) {
	if len(inv.Params) != 1 {
		return 0, ErrInvalidRequest
	}
	raw := strings.TrimSpace(inv.Params["id"])
	if raw == "" || len(raw) > 20 {
		return 0, ErrInvalidRequest
	}
	for _, r := range raw {
		if r < '0' || r > '9' {
			return 0, ErrInvalidRequest
		}
	}
	value, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || value == 0 {
		return 0, ErrInvalidRequest
	}
	// "01" 能解析成 1，但同一个主键有两种写法会让幂等键/审计对不上，直接拒绝。
	if strconv.FormatUint(value, 10) != raw {
		return 0, ErrInvalidRequest
	}
	return value, nil
}

func ingressPullQuery(req Request) (IngressPullQuery, error) {
	query := IngressPullQuery{
		Keyword: req.List.Keyword, Page: req.List.Page, PageSize: req.List.PageSize,
	}
	if value, ok := req.Query["keyword"]; ok {
		query.Keyword = value
	}
	if value, ok := req.Query["state"]; ok {
		switch value {
		case "", "all":
			query.State = ""
		case "online", "offline", "disabled":
			query.State = value
		default:
			return query, ErrInvalidRequest
		}
	}
	if value, ok := req.Query["nodeId"]; ok {
		nodeID, err := strconv.ParseInt(value, 10, 64)
		if err != nil || nodeID <= 0 || strconv.FormatInt(nodeID, 10) != value {
			return query, ErrInvalidRequest
		}
		query.NodeID = nodeID
	}
	return query, nil
}

func ingressPushQuery(req Request) (IngressPushQuery, error) {
	query := IngressPushQuery{
		Keyword: req.List.Keyword, Page: req.List.Page, PageSize: req.List.PageSize,
	}
	if value, ok := req.Query["keyword"]; ok {
		query.Keyword = value
	}
	if value, ok := req.Query["nodeId"]; ok {
		nodeID, err := strconv.ParseInt(value, 10, 64)
		if err != nil || nodeID <= 0 || strconv.FormatInt(nodeID, 10) != value {
			return query, ErrInvalidRequest
		}
		query.NodeID = nodeID
	}
	return query, nil
}

// ingressRequireEmptyBody 允许空体，但拒绝任何字段：
// start/stop/reset 没有任何可写项，带了就是误用。
func ingressRequireEmptyBody(body []byte) error {
	if len(body) == 0 {
		return nil
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(body, &fields) != nil || len(fields) != 0 {
		return ErrInvalidRequest
	}
	return nil
}

// ingressRequireConfirmed 复核删除确认。gateway 已经拦过一次，
// 这里再判是因为 adapter 也可能被内部调用，不能只靠一层。
func ingressRequireConfirmed(body []byte) error {
	var fields struct {
		Confirmed bool `json:"confirmed"`
	}
	if decodeResourceUpdate(body, &fields) != nil || !fields.Confirmed {
		return ErrInvalidRequest
	}
	return nil
}

// ingressError 只做「已知归一错误透传、其余一律不可用」。
//
// 归一本身由服务实现负责（它看得懂 management 的 ValidationError 与
// repo 的 NotFound），这里不再二次猜测，避免把内部错误细节带出边界。
//
// ⛔ 越权与不存在必须落到同一个 ErrNotFound：区分开就等于告诉调用方
// 「这个 id 存在，只是不归你」，可以拿来枚举别的部门有哪些配置。
func ingressError(err error) error {
	if err == nil {
		return nil
	}
	for _, known := range []error{ErrNotFound, ErrInvalidRequest, ErrConflict, ErrCapabilityNotSupported, ErrDeviceOffline, ErrUnavailable} {
		if errors.Is(err, known) {
			return err
		}
	}
	return ErrUnavailable
}
