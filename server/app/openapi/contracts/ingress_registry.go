package contracts

import (
	"encoding/json"
	"net/http"
	"strings"
)

// 接入管理（推拉流）的 OpenAPI 契约。
//
// 与设备域的区别：推拉流是「平台自己的接入源」，没有国标编码，资源标识是
// 平台数据库主键。对外仍按字符串传递（`id`），避免第三方 JS 处理大整数时
// 丢精度 —— 与 cloud-record 的 fileId / 快照的 snapshotId 口径一致。
const (
	IngressGroupCode = "ingress-management"
	IngressGroupName = "接入管理"

	IngressPullListScope   = "ingress:pull:list"
	IngressPullInfoScope   = "ingress:pull:info"
	IngressPullCreateScope = "ingress:pull:create"
	IngressPullUpdateScope = "ingress:pull:update"
	IngressPullEnableScope = "ingress:pull:enabled"
	IngressPullStartScope  = "ingress:pull:start"
	IngressPullStopScope   = "ingress:pull:stop"
	IngressPullDeleteScope = "ingress:pull:delete"

	IngressPushListScope   = "ingress:push:list"
	IngressPushInfoScope   = "ingress:push:info"
	IngressPushCreateScope = "ingress:push:create"
	IngressPushUpdateScope = "ingress:push:update"
	IngressPushSecretScope = "ingress:push:secret"
	IngressPushStopScope   = "ingress:push:stop"
	IngressPushDeleteScope = "ingress:push:delete"

	IngressPullAdapterPrefix = "resource.ingress.pull."
	IngressPushAdapterPrefix = "resource.ingress.push."
)

func init() {
	operationDefinitions = append(operationDefinitions,
		ingressPullListOperation(),
		ingressPullInfoOperation(),
		ingressPullCreateOperation(),
		ingressPullUpdateOperation(),
		ingressPullEnableOperation(),
		ingressPullStartOperation(),
		ingressPullStopOperation(),
		ingressPullDeleteOperation(),
		ingressPushListOperation(),
		ingressPushInfoOperation(),
		ingressPushCreateOperation(),
		ingressPushUpdateOperation(),
		ingressPushSecretOperation(),
		ingressPushStopOperation(),
		ingressPushDeleteOperation(),
	)
	// 推拉流的资源标识是平台主键，统一叫 id。
	targetParameters[IngressPullInfoScope] = []string{"id"}
	targetParameters[IngressPullUpdateScope] = []string{"id"}
	targetParameters[IngressPullEnableScope] = []string{"id"}
	targetParameters[IngressPullStartScope] = []string{"id"}
	targetParameters[IngressPullStopScope] = []string{"id"}
	targetParameters[IngressPullDeleteScope] = []string{"id"}
	targetParameters[IngressPushInfoScope] = []string{"id"}
	targetParameters[IngressPushUpdateScope] = []string{"id"}
	targetParameters[IngressPushSecretScope] = []string{"id"}
	targetParameters[IngressPushStopScope] = []string{"id"}
	targetParameters[IngressPushDeleteScope] = []string{"id"}
}

// ingressOperation 收敛 15 个操作的公共字段：分组固定、内外路径一致、
// 版本固定 v1。剩下真正会变的只有方法、语义、风险和 schema。
type ingressOperation struct {
	code         string
	scope        string
	name         string
	description  string
	internalPath string
	sysAPIMethod string
	method       string
	adapterKey   string
	risk         string
	idempotency  string
	confirmation bool
	request      map[string]any
	response     map[string]any
	query        []string
}

func newIngressOperation(def ingressOperation) Operation {
	path := ingressRoutePath(def.code)
	return Operation{
		GroupCode: IngressGroupCode, GroupName: IngressGroupName,
		Code: def.code, Scope: def.scope, Name: def.name, Description: def.description,
		InternalPath: def.internalPath, SysAPIMethod: def.sysAPIMethod,
		// 内部权限元数据里这批接口都归在「流媒体管理」下，与对外分组
		// 「接入管理」不是一回事，别拿 GroupName 顶替（契约测试会逐条比对）。
		SysAPIGroup: "流媒体管理",
		Method:      def.method, GinPath: path, ExternalPath: path,
		AdapterKey: def.adapterKey, AdapterVersion: "v1", ResourceType: "ingress",
		// 推拉流是平台自己的接入面，不走国标信令；两种协议版本的平台都提供，
		// 所以协议版本照常标 2016/2022，标准条款如实写成「平台定义」。
		ProtocolVersions: []string{"2016", "2022"},
		StandardRefs:     []string{"平台接入管理：推拉流由媒体节点承载，不涉及 GB/T 28181 设备信令"},
		RiskLevel:        def.risk, IdempotencyMode: def.idempotency, RequiresConfirmation: def.confirmation,
		RequestSchema: ingressSchemaJSON(def.request), ResponseSchema: ingressSchemaJSON(def.response),
		QueryAllowlist: def.query,
	}
}

// ingressRoutePath 把操作码映射成对外路径：ingress.pull.list → /openapi/v1/ingress/pull/list。
func ingressRoutePath(code string) string {
	trimmed := strings.TrimPrefix(code, "ingress.")
	return "/openapi/v1/ingress/" + strings.ReplaceAll(trimmed, ".", "/")
}

func ingressSchemaJSON(schema map[string]any) string {
	if schema == nil {
		return "{}"
	}
	encoded, err := json.Marshal(schema)
	if err != nil {
		// 包级初始化：schema 是我们自己写的固定结构，编码失败说明代码写错了，
		// 静默降级成 "{}" 会让对外契约悄悄丢字段，宁可启动就炸。
		panic("openapi ingress schema is not encodable: " + err.Error())
	}
	return string(encoded)
}

// ingressPageSchema 是列表响应的公共外壳。字段名与设备/通道列表保持一致。
func ingressPageSchema(item map[string]any) map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"items", "page", "pageSize", "total"},
		"properties": map[string]any{
			"items":    map[string]any{"type": "array", "description": "本页结果；没有记录时返回空数组。", "items": item},
			"page":     map[string]any{"type": "integer", "minimum": 1, "description": "当前页码，从 1 开始。"},
			"pageSize": map[string]any{"type": "integer", "minimum": 1, "maximum": 100, "description": "每页条数。"},
			"total":    map[string]any{"type": "integer", "format": "int64", "minimum": 0, "description": "匹配筛选条件的总条数。"},
		},
	}
}

func ingressIDProperty() map[string]any {
	return map[string]any{"type": "string", "pattern": "^[1-9][0-9]{0,19}$", "description": "平台接入配置主键，以字符串表示避免大整数精度丢失。"}
}

func ingressPlaybackURLsProperty() map[string]any {
	return map[string]any{
		"type":        "object",
		"description": "可直接交给播放器的地址，键为 wsFlv / httpFlv / hls 等；节点未开放该协议时对应值为 null。",
		// 值类型必须写明：只写 type: object 时生成器会产出无类型的 Object，
		// 各语言 SDK 就拿不到 Map<String,String>，契约面测试也会判「类型丢失」。
		"additionalProperties": map[string]any{"type": "string", "nullable": true},
	}
}

// ingressPullObjectSchema 是拉流代理列表与详情共用的完整对象。
func ingressPullObjectSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"description":          "平台拉流代理配置及实时运行态。sourceUrl 中的口令固定显示为 ******；present 只表示 ZLM 侧此刻存在代理对象，不等于有人观看。",
		"additionalProperties": false,
		"required": []string{
			"id", "name", "nodeId", "nodeName", "app", "stream", "sourceUrl",
			"timeoutSec", "rtpType", "noneReader", "retryCount", "enableAudio", "enableMp4",
			"enabled", "createdAt", "present", "online", "status", "statusText",
			"liveSecs", "readerCount", "bytesSpeed", "rePullCount", "playbackUrls",
		},
		"properties": map[string]any{
			"id":           ingressIDProperty(),
			"name":         map[string]any{"type": "string", "description": "用户填写的名称；未填写时为空字符串，界面回落显示流标识。"},
			"nodeId":       map[string]any{"type": "integer", "format": "int64", "description": "承载该代理的媒体节点编号。"},
			"nodeName":     map[string]any{"type": "string", "description": "媒体节点名称；节点已删除时为空字符串。"},
			"app":          map[string]any{"type": "string", "description": "媒体应用名，接入管理固定为 pull。"},
			"stream":       map[string]any{"type": "string", "description": "流标识，由源地址指纹生成，同一地址永远相同。"},
			"sourceUrl":    map[string]any{"type": "string", "description": "已脱敏的源地址：保留协议、账号、主机与路径，口令替换为 ******。"},
			"timeoutSec":   map[string]any{"type": "integer", "description": "拉流超时时间，单位秒。"},
			"rtpType":      map[string]any{"type": "integer", "description": "RTP 传输方式：0 TCP，1 UDP。", "enum": []int{0, 1}},
			"noneReader":   map[string]any{"type": "string", "description": "无人观看策略：keep 常驻保流，ondemand 无人时关流、下次播放再拉起。", "enum": []string{"keep", "ondemand"}},
			"retryCount":   map[string]any{"type": "integer", "description": "断线重试次数，-1 表示无限重试。"},
			"enableAudio":  map[string]any{"type": "boolean", "description": "是否保留音频轨。"},
			"enableMp4":    map[string]any{"type": "boolean", "description": "是否录制 MP4 到节点磁盘。"},
			"enabled":      map[string]any{"type": "boolean", "description": "配置是否启用。停用后配置保留，可随时重新启用。"},
			"createdAt":    map[string]any{"type": "string", "format": "date-time", "description": "配置创建时间。"},
			"present":      map[string]any{"type": "boolean", "description": "ZLM 侧此刻是否存在该代理对象。false 不代表故障：按需模式下无人观看时会被回收。"},
			"online":       map[string]any{"type": "boolean", "description": "ZLM 最近一次拉流是否成功。present=true 且 online=false 表示代理在但流是断的。"},
			"status":       map[string]any{"type": "integer", "description": "ZLM 返回的最近一次拉流状态码，0 表示成功。"},
			"statusText":   map[string]any{"type": "string", "description": "状态码对应的可读说明；没有时为空字符串。"},
			"liveSecs":     map[string]any{"type": "integer", "description": "当前这路流已持续的时间，单位秒；未在拉流时为 0。"},
			"readerCount":  map[string]any{"type": "integer", "description": "当前观看连接数。"},
			"bytesSpeed":   map[string]any{"type": "integer", "description": "当前码率，单位字节每秒。"},
			"rePullCount":  map[string]any{"type": "integer", "description": "ZLM 记录的重连次数。"},
			"playbackUrls": ingressPlaybackURLsProperty(),
		},
	}
}

// ingressPushObjectSchema 是推流接入列表与详情共用的完整对象。
func ingressPushObjectSchema() map[string]any {
	return map[string]any{
		"type":                 "object",
		"description":          "平台推流接入配置及实时运行态。推流地址已带 key，可直接交给推流方；online 只表示此刻 ZLM 里存在这一路流。",
		"additionalProperties": false,
		"required": []string{
			"id", "nodeId", "nodeName", "app", "stream", "name", "secret",
			"enabled", "enableAudio", "recordEnabled", "rtmpUrl", "rtspUrl", "portsProbed",
			"online", "readerCount", "bytesSpeed", "liveSecs", "playbackUrls", "createdAt",
		},
		"properties": map[string]any{
			"id":            ingressIDProperty(),
			"nodeId":        map[string]any{"type": "integer", "format": "int64", "description": "接收推流的媒体节点编号。"},
			"nodeName":      map[string]any{"type": "string", "description": "媒体节点名称；节点已删除时为空字符串。"},
			"app":           map[string]any{"type": "string", "description": "媒体应用名，默认 live。"},
			"stream":        map[string]any{"type": "string", "description": "流标识，由调用方指定。"},
			"name":          map[string]any{"type": "string", "description": "备注名称；未填写时为空字符串。"},
			"secret":        map[string]any{"type": "string", "description": "推流密钥。重置后旧地址立即失效。"},
			"enabled":       map[string]any{"type": "boolean", "description": "是否接受推流。停用后带旧密钥的推流会被拒绝。"},
			"enableAudio":   map[string]any{"type": "boolean", "description": "是否保留音频轨。false 表示 ZLM 侧直接丢弃音频。"},
			"recordEnabled": map[string]any{"type": "boolean", "description": "对方推上来是否自动录 MP4 进云端录像。"},
			"rtmpUrl":       map[string]any{"type": "string", "description": "推流地址（RTMP，已带 key）；节点未开放 RTMP 时为空字符串。"},
			"rtspUrl":       map[string]any{"type": "string", "description": "推流地址（RTSP，已带 key）；节点未开放 RTSP 时为空字符串。"},
			"portsProbed":   map[string]any{"type": "boolean", "description": "false 表示节点端口未读到，地址按 ZLM 默认端口拼装。"},
			"online":        map[string]any{"type": "boolean", "description": "此刻 ZLM 里是否存在这一路流，即对方是否正在推。"},
			"readerCount":   map[string]any{"type": "integer", "description": "当前观看连接数。"},
			"bytesSpeed":    map[string]any{"type": "integer", "description": "当前码率，单位字节每秒。"},
			"liveSecs":      map[string]any{"type": "integer", "description": "这路流已持续的时间，单位秒；未在推流时为 0。"},
			"playbackUrls":  ingressPlaybackURLsProperty(),
			"createdAt":     map[string]any{"type": "string", "format": "date-time", "description": "配置创建时间。"},
		},
	}
}

func ingressPullListQuery() []string {
	// ⛔ 不能用 status 当参数名：parseMetadata 对 status 有固定白名单
	// （只认 online/offline/unknown），而拉流还有 disabled。用 state 避开这层
	// 通用校验，由 adapter 自己解释 all/online/offline/disabled。
	return []string{"keyword", "nodeId", "state", "page", "pageSize"}
}

func ingressPushListQuery() []string {
	return []string{"keyword", "nodeId", "page", "pageSize"}
}

func ingressPullListOperation() Operation {
	return newIngressOperation(ingressOperation{
		code: "ingress.pull.list", scope: IngressPullListScope, name: "拉流代理列表",
		description:  "分页查询当前客户端部门范围内可见的拉流代理配置，并附上各节点实时运行态。state 是运行态筛选（all/online/offline/disabled），无法下推到 SQL，因此按全量取回后在内存里过滤。节点不可达只影响该节点行的在线标记，不会让整页失败。",
		internalPath: "/api/gb28181/zlm/pull-proxies", sysAPIMethod: http.MethodGet,
		method: http.MethodGet, adapterKey: IngressPullAdapterPrefix + "list.v1",
		risk: RiskRead, idempotency: IdempotencyNone,
		response: ingressPageSchema(ingressPullObjectSchema()), query: ingressPullListQuery(),
	})
}

func ingressPullInfoOperation() Operation {
	return newIngressOperation(ingressOperation{
		code: "ingress.pull.info", scope: IngressPullInfoScope, name: "拉流代理详情",
		description:  "读取单条拉流代理配置及实时运行态。越权与不存在返回同一错误，不能靠换 id 探测别的部门有哪些配置。",
		internalPath: "/api/gb28181/zlm/pull-proxies", sysAPIMethod: http.MethodGet,
		method: http.MethodGet, adapterKey: IngressPullAdapterPrefix + "info.v1",
		risk: RiskRead, idempotency: IdempotencyNone,
		response: ingressPullObjectSchema(),
	})
}

func ingressPullCreateOperation() Operation {
	return newIngressOperation(ingressOperation{
		code: "ingress.pull.create", scope: IngressPullCreateScope, name: "新建拉流代理",
		description:  "按源地址新建一路拉流代理。流标识由源地址指纹生成，同一地址在同一节点只能有一条配置。nodeId 不传时由平台选择一个可用节点。创建后返回的 playbackUrls 可直接播放。",
		internalPath: "/api/gb28181/zlm/pull-proxies", sysAPIMethod: http.MethodPost,
		method: http.MethodPost, adapterKey: IngressPullAdapterPrefix + "create.v1",
		risk: RiskControl, idempotency: IdempotencyOptional,
		request: map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"sourceUrl"},
			"properties": map[string]any{
				"name":        map[string]any{"type": "string", "maxLength": 64, "description": "名称，选填。"},
				"nodeId":      map[string]any{"type": "integer", "format": "int64", "minimum": 1, "description": "目标媒体节点编号；不传时平台自动选择。"},
				"sourceUrl":   map[string]any{"type": "string", "minLength": 1, "maxLength": 2048, "description": "拉流源地址，支持 rtsp/rtmp/http-flv 等；可含账号口令，查询时会被脱敏。"},
				"timeoutSec":  map[string]any{"type": "integer", "minimum": 1, "maximum": 60, "description": "拉流超时秒数，默认 10。"},
				"rtpType":     map[string]any{"type": "integer", "enum": []int{0, 1}, "description": "0 TCP（默认），1 UDP。"},
				"noneReader":  map[string]any{"type": "string", "enum": []string{"keep", "ondemand"}, "description": "无人观看策略，默认 keep。"},
				"retryCount":  map[string]any{"type": "integer", "minimum": -1, "maximum": 100, "description": "断线重试次数，-1 无限，默认 0。"},
				"enableAudio": map[string]any{"type": "boolean", "description": "是否保留音频轨。"},
				"enableMp4":   map[string]any{"type": "boolean", "description": "是否录制 MP4。"},
				"enabled":     map[string]any{"type": "boolean", "description": "默认 true。传 false 表示先建配置、暂不拉流。"},
			},
		},
		response: ingressPullObjectSchema(),
	})
}

func ingressPullUpdateOperation() Operation {
	return newIngressOperation(ingressOperation{
		code: "ingress.pull.update", scope: IngressPullUpdateScope, name: "编辑拉流代理",
		description:  "修改可编辑项。未传的字段保留原值。节点与源地址不可改：流标识是源地址指纹，换地址等于换一路流，应删除后重建。修改无人观看策略、RTP 方式、超时、重试或音视频开关会重建 ZLM 代理，正在观看的连接会断开。",
		internalPath: "/api/gb28181/zlm/pull-proxies/:id", sysAPIMethod: http.MethodPut,
		method: http.MethodPost, adapterKey: IngressPullAdapterPrefix + "update.v1",
		risk: RiskControl, idempotency: IdempotencyNone,
		request: map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"minProperties":        2,
			"properties": map[string]any{
				"name":        map[string]any{"type": "string", "maxLength": 64, "description": "名称；空字符串表示清空。"},
				"timeoutSec":  map[string]any{"type": "integer", "minimum": 1, "maximum": 60, "description": "拉流超时秒数。"},
				"rtpType":     map[string]any{"type": "integer", "enum": []int{0, 1}, "description": "0 TCP，1 UDP。"},
				"noneReader":  map[string]any{"type": "string", "enum": []string{"keep", "ondemand"}, "description": "无人观看策略。"},
				"retryCount":  map[string]any{"type": "integer", "minimum": -1, "maximum": 100, "description": "断线重试次数。"},
				"enableAudio": map[string]any{"type": "boolean", "description": "是否保留音频轨。"},
				"enableMp4":   map[string]any{"type": "boolean", "description": "是否录制 MP4。"},
			},
		},
		response: ingressPullObjectSchema(),
	})
}

func ingressPullEnableOperation() Operation {
	return newIngressOperation(ingressOperation{
		code: "ingress.pull.enabled", scope: IngressPullEnableScope, name: "启停拉流代理",
		description:  "启用或停用一条拉流代理。停用只拆除 ZLM 侧代理对象、保留配置；启用会按当前配置重新拉起。启用动作会重建代理，正在观看的连接会断开。",
		internalPath: "/api/gb28181/zlm/pull-proxies/:id/enabled", sysAPIMethod: http.MethodPost,
		method: http.MethodPost, adapterKey: IngressPullAdapterPrefix + "enabled.v1",
		risk: RiskControl, idempotency: IdempotencyNone,
		request: map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"enabled"},
			"properties": map[string]any{
				"enabled": map[string]any{"type": "boolean", "description": "true 启用，false 停用。"},
			},
		},
		response: ingressPullObjectSchema(),
	})
}

func ingressPullStartOperation() Operation {
	return newIngressOperation(ingressOperation{
		code: "ingress.pull.start", scope: IngressPullStartScope, name: "拉起拉流代理",
		description:  "保证这路流处于可播状态：已经在拉就原样返回，不重建（重建会把正在看的人踢掉）；确实没在拉才按配置重建。停用状态会返回参数错误，需先启用。",
		internalPath: "/api/gb28181/zlm/pull-proxies/:id/start", sysAPIMethod: http.MethodPost,
		method: http.MethodPost, adapterKey: IngressPullAdapterPrefix + "start.v1",
		risk: RiskMedia, idempotency: IdempotencyNone,
		response: ingressPullObjectSchema(),
	})
}

func ingressPullStopOperation() Operation {
	return newIngressOperation(ingressOperation{
		code: "ingress.pull.stop", scope: IngressPullStopScope, name: "停止拉流代理",
		description:  "断开这路代理流的所有观看者，配置与启用状态都保留，下次播放会重新拉起。",
		internalPath: "/api/gb28181/zlm/pull-proxies/:id/stop", sysAPIMethod: http.MethodPost,
		method: http.MethodPost, adapterKey: IngressPullAdapterPrefix + "stop.v1",
		risk: RiskMedia, idempotency: IdempotencyNone,
		response: ingressPullObjectSchema(),
	})
}

func ingressPullDeleteOperation() Operation {
	return newIngressOperation(ingressOperation{
		code: "ingress.pull.delete", scope: IngressPullDeleteScope, name: "删除拉流代理",
		description:  "删除配置并拆除 ZLM 侧代理。正在观看该流的连接会立即断开，且无法恢复。删除不可撤销，请求体必须显式带 confirmed=true。",
		internalPath: "/api/gb28181/zlm/pull-proxies/:id", sysAPIMethod: http.MethodDelete,
		method: http.MethodPost, adapterKey: IngressPullAdapterPrefix + "delete.v1",
		risk: RiskDestructive, idempotency: IdempotencyNone, confirmation: true,
		request:  ingressConfirmRequest(),
		response: ingressDeleteResponse(),
	})
}

func ingressPushListOperation() Operation {
	return newIngressOperation(ingressOperation{
		code: "ingress.push.list", scope: IngressPushListScope, name: "推流接入列表",
		description:  "分页查询当前客户端部门范围内可见的推流接入配置，并附上实时运行态。online 来自 ZLM 当前媒体源列表，不是「历史上推过一次」。",
		internalPath: "/api/gb28181/zlm/push-ingests", sysAPIMethod: http.MethodGet,
		method: http.MethodGet, adapterKey: IngressPushAdapterPrefix + "list.v1",
		risk: RiskRead, idempotency: IdempotencyNone,
		response: ingressPageSchema(ingressPushObjectSchema()), query: ingressPushListQuery(),
	})
}

func ingressPushInfoOperation() Operation {
	return newIngressOperation(ingressOperation{
		code: "ingress.push.info", scope: IngressPushInfoScope, name: "推流接入详情",
		description:  "读取单条推流接入配置及实时运行态。越权与不存在返回同一错误。",
		internalPath: "/api/gb28181/zlm/push-ingests", sysAPIMethod: http.MethodGet,
		method: http.MethodGet, adapterKey: IngressPushAdapterPrefix + "info.v1",
		risk: RiskRead, idempotency: IdempotencyNone,
		response: ingressPushObjectSchema(),
	})
}

func ingressPushCreateOperation() Operation {
	return newIngressOperation(ingressOperation{
		code: "ingress.push.create", scope: IngressPushCreateScope, name: "新建推流接入",
		description:  "登记一路推流接入并生成固定密钥。返回的 rtmpUrl / rtspUrl 已带 key，可直接交给推流方。同一节点下 app/stream 唯一。nodeId 不传时由平台选择可用节点。",
		internalPath: "/api/gb28181/zlm/push-ingests", sysAPIMethod: http.MethodPost,
		method: http.MethodPost, adapterKey: IngressPushAdapterPrefix + "create.v1",
		risk: RiskControl, idempotency: IdempotencyOptional,
		request: map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"stream"},
			"properties": map[string]any{
				"nodeId":        map[string]any{"type": "integer", "format": "int64", "minimum": 1, "description": "接收推流的媒体节点编号；不传时平台自动选择。"},
				"app":           map[string]any{"type": "string", "maxLength": 64, "description": "媒体应用名，默认 live。"},
				"stream":        map[string]any{"type": "string", "minLength": 1, "maxLength": 128, "description": "流标识，同一节点下唯一。"},
				"name":          map[string]any{"type": "string", "maxLength": 64, "description": "备注名称，选填。"},
				"enableAudio":   map[string]any{"type": "boolean", "description": "是否保留音频轨，默认 true。"},
				"recordEnabled": map[string]any{"type": "boolean", "description": "是否自动录制 MP4，默认 false。"},
			},
		},
		response: ingressPushObjectSchema(),
	})
}

func ingressPushUpdateOperation() Operation {
	return newIngressOperation(ingressOperation{
		code: "ingress.push.update", scope: IngressPushUpdateScope, name: "编辑推流接入",
		description:  "修改备注、启用状态与媒体开关。未传的字段保留原值。节点、app、stream 是身份不可改；密钥有单独的重置接口。",
		internalPath: "/api/gb28181/zlm/push-ingests/:id", sysAPIMethod: http.MethodPut,
		method: http.MethodPost, adapterKey: IngressPushAdapterPrefix + "update.v1",
		risk: RiskControl, idempotency: IdempotencyNone,
		request: map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"minProperties":        2,
			"properties": map[string]any{
				"name":          map[string]any{"type": "string", "maxLength": 64, "description": "备注名称；空字符串表示清空。"},
				"enabled":       map[string]any{"type": "boolean", "description": "是否接受推流。"},
				"enableAudio":   map[string]any{"type": "boolean", "description": "是否保留音频轨。"},
				"recordEnabled": map[string]any{"type": "boolean", "description": "是否自动录制 MP4。"},
			},
		},
		response: ingressPushObjectSchema(),
	})
}

func ingressPushSecretOperation() Operation {
	return newIngressOperation(ingressOperation{
		// ⛔ 路径里不能出现连字符：scripts/openapi-spec-guard.py 要求
		// /openapi/v1/<纯小写单词>/... 的短动作路径，写成 reset-secret 会被判违规。
		code: "ingress.push.reset", scope: IngressPushSecretScope, name: "重置推流密钥",
		description:  "换发新密钥。旧推流地址立即失效，必须把新地址重新发给推流方。每次调用都会生成新密钥，重试前请先查询当前地址，避免连续换发。",
		internalPath: "/api/gb28181/zlm/push-ingests/:id/reset", sysAPIMethod: http.MethodPost,
		method: http.MethodPost, adapterKey: IngressPushAdapterPrefix + "reset.v1",
		risk: RiskControl, idempotency: IdempotencyNone,
		response: ingressPushObjectSchema(),
	})
}

func ingressPushStopOperation() Operation {
	return newIngressOperation(ingressOperation{
		code: "ingress.push.stop", scope: IngressPushStopScope, name: "断开推流接入",
		description:  "强制断开对方正在推的这一路流，配置与密钥保留。对方若配了自动重连会立刻推回来。返回 closed=false 表示点下去时已经没在推了，不是失败。",
		internalPath: "/api/gb28181/zlm/push-ingests/:id/stop", sysAPIMethod: http.MethodPost,
		method: http.MethodPost, adapterKey: IngressPushAdapterPrefix + "stop.v1",
		risk: RiskMedia, idempotency: IdempotencyNone,
		response: map[string]any{
			"type":                 "object",
			"additionalProperties": false,
			"required":             []string{"id", "closed"},
			"properties": map[string]any{
				"id":     ingressIDProperty(),
				"closed": map[string]any{"type": "boolean", "description": "是否真的断开了连接；false 表示调用时已经没在推。"},
			},
		},
	})
}

func ingressPushDeleteOperation() Operation {
	return newIngressOperation(ingressOperation{
		code: "ingress.push.delete", scope: IngressPushDeleteScope, name: "删除推流接入",
		description:  "删除配置。删除后该地址与密钥立即失效，正在推的流不受影响但无法再次推流。删除不可撤销，请求体必须显式带 confirmed=true。",
		internalPath: "/api/gb28181/zlm/push-ingests/:id", sysAPIMethod: http.MethodDelete,
		method: http.MethodPost, adapterKey: IngressPushAdapterPrefix + "delete.v1",
		risk: RiskDestructive, idempotency: IdempotencyNone, confirmation: true,
		request:  ingressConfirmRequest(),
		response: ingressDeleteResponse(),
	})
}

func ingressConfirmRequest() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		// confirmed 写进 required：gateway 也会独立校验它为 true，但契约层面
		// 先要求「必须出现」，避免调用方以为可以省略。
		"required": []string{"confirmed"},
		"properties": map[string]any{
			"confirmed": map[string]any{"type": "boolean", "description": "删除确认，必须为 true。"},
		},
	}
}

func ingressDeleteResponse() map[string]any {
	return map[string]any{
		"type":                 "object",
		"additionalProperties": false,
		"required":             []string{"id"},
		"properties": map[string]any{
			"id": ingressIDProperty(),
		},
	}
}
