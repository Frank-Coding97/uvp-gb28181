package handler

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"golang.org/x/time/rate"

	gbconfig "uvplatform.com/uvp-gb28181/app/gb28181/config"
	"uvplatform.com/uvp-gb28181/app/gb28181/play"
	"uvplatform.com/uvp-gb28181/app/gb28181/playauth"
	"uvplatform.com/uvp-gb28181/app/gb28181/recording"
	"uvplatform.com/uvp-gb28181/app/gb28181/stream"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/management"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/node"
	"uvplatform.com/uvp-gb28181/app/global/app"
	"uvplatform.com/uvp-gb28181/app/utils/logging"
	"uvplatform.com/uvp-gb28181/app/utils/response"

	"go.uber.org/zap"
)

// PlayStopper 由点播 service 实现:停掉一路流(BYE + closeRtpServer)
// 接口化便于 hook 端点接入,且让 handler 包不依赖 play 包(避免循环导入)
//
// deviceID/channelID 只用于日志定位:ZLM 回调体里没有这两个值,调用方传空,
// 由 play.Service 内部按零 I/O 的来源(内存会话 / 固定流 ID 解析)兜底。
type PlayStopper interface {
	Stop(ctx context.Context, streamID, deviceID, channelID string) error
}

type GenerationPlayStopper interface {
	CurrentLiveRef(streamID string) (stream.LiveRef, bool)
	CleanupPendingLiveRef(streamID string) (stream.LiveRef, bool)
	StopIfCurrent(ctx context.Context, ref stream.LiveRef) (bool, error)
	StopOnNoneReader(ctx context.Context, captured stream.LiveRef) (bool, error)
}

// NoneReaderPolicy 查询流对应通道的无人观看断流策略。
type NoneReaderPolicy interface {
	ShouldCloseOnNoneReader(ctx context.Context, streamID string) (bool, error)
}

// SourceLeaseChecker marks streams that still have an active non-browser
// consumer. ZLM must keep such a source alive even when its reader count is 0.
type SourceLeaseChecker interface {
	HasLease(streamID string) bool
}

// IngressSourcePolicy 是接入管理拉流代理在 hook 侧的判定能力。
//
// 两个方法都以 nodeID 精确定位配置行：同一个相机地址可能被建到不同节点，
// 只看 app/stream 会把别的节点的策略套到这一路流上。
type IngressSourcePolicy interface {
	// NoneReaderDecision 返回 true 表示「无人观看也要保流」。
	NoneReaderDecision(ctx context.Context, nodeID int64, app, stream string) (bool, error)
	// Restore 按配置重建代理，返回 false 表示这路流不归它管。
	Restore(ctx context.Context, nodeID int64, app, stream string) (bool, error)
}

type CombinedSourceLeaseChecker []SourceLeaseChecker

func (checkers CombinedSourceLeaseChecker) HasLease(streamID string) bool {
	for _, checker := range checkers {
		if checker != nil && checker.HasLease(streamID) {
			return true
		}
	}
	return false
}

// KeepaliveCollector 由 heartbeat.Collector 实现:接收 ZLM on_server_keepalive 上报
// 接口化避免 handler 包反向依赖 heartbeat 包
type KeepaliveCollector interface {
	Receive(payload []byte) error
}

// RestartStartedNotifier receives the narrow server-started lifecycle event.
// The implementation advances a previously accepted node restart; it must not
// treat this callback as proof that the node is healthy or converged.
type RestartStartedNotifier interface {
	OnNodeStarted(nodeID int64)
}

// NodeUUIDResolver 把 mediaServerUUID 反查为 nodeID(由 node.Registry 实现)
type NodeUUIDResolver interface {
	IDForUUID(uuid string) (int64, bool)
}

// StreamLocationBinder 流位置表 Bind 端(由 stream.LocationMap 实现)
type StreamLocationBinder interface {
	Bind(streamID string, nodeID int64)
}

type RecordMP4Indexer interface {
	IndexRecordMP4(context.Context, int64, recording.RecordMP4Event) (bool, error)
}

type StreamObserver interface {
	ObserveStream(context.Context, string, bool) error
}

type CombinedStreamObserver []StreamObserver

func (observers CombinedStreamObserver) ObserveStream(ctx context.Context, streamID string, registered bool) error {
	var combined error
	for _, observer := range observers {
		if observer != nil {
			combined = errors.Join(combined, observer.ObserveStream(ctx, streamID, registered))
		}
	}
	return combined
}

type PlaybackMediaSink interface {
	OnPlaybackStreamEnded(context.Context, string, string) error
}

// PlaybackPauseProbe 是 PlaybackMediaSink 的**可选**扩展：让
// `on_rtp_server_timeout` 区分「设备没推流」与「我们让它暂停了」。
//
// ⛔⛔ 回放暂停后设备按协议停发 RTP，ZLM 的 rtp_proxy 超时到点必然触发，
// 这不是设备故障。若照普通超时把会话拆掉，上级 resume 时会拿到
// `400 481 Dialog Does Not Exist`（LiveGBS/WVP 实测必现），表现为
// 「暂停超过十几秒就再也播不回来」。
type PlaybackPauseProbe interface {
	// PlaybackPausedByStream 返回 (是否暂停中, 是否存在该流对应的回放会话)。
	PlaybackPausedByStream(context.Context, string) (bool, bool)
}

// playbackPausedByStream 安全地探测暂停状态；sink 不支持探测时一律返回 false。
func playbackPausedByStream(sink PlaybackMediaSink, streamID string) bool {
	probe, ok := sink.(PlaybackPauseProbe)
	if !ok || streamID == "" {
		return false
	}
	paused, found := probe.PlaybackPausedByStream(context.Background(), streamID)
	return found && paused
}

// FlowReport is the normalized subset of ZLM on_flow_report used by traffic
// accounting. The hook remains fail-open: a collector failure is logged and
// ZLM still receives a successful response so media teardown is not blocked.
type FlowReport struct {
	ID            string
	MediaServerID string
	Schema        string
	VHost         string
	App           string
	Stream        string
	Player        bool
	TotalBytes    uint64
	Duration      int64
	IP            string
	Port          int
}

type FlowCollector interface {
	CollectFlow(context.Context, FlowReport) error
}

type FlowReportNodeResolver interface {
	GetByUUID(string) (*node.Node, bool)
}

type TalkPublishRequest struct {
	NodeID       int64
	App          string
	SourceStream string
	PublishToken string
	PublishID    string
}

type TalkPublishAuthorizer interface {
	AuthorizeTalkPublish(context.Context, TalkPublishRequest) (bool, error)
}

// PushIngestAuthorizer 校验「推流接入」登记的固定密钥。
//
// configured=false 表示这路 app/stream 没有登记过 —— 调用方必须保持历史放行，
// 否则升级当天所有既有推流会被一起挡掉。登记过但停用、密钥不匹配一律拒绝。
type PushIngestAuthorizer interface {
	AuthorizePublish(ctx context.Context, nodeID int64, app, stream, key string) (management.PushIngestPublishDecision, error)
}

// PushIngestKeepAlive 回答「这路推流是不是登记过的推流接入」。
//
// ⛔ 推流接入的观众在平台外部，ZLM 看到的 reader 计数恒为 0；按默认策略回答
// close=true 就等于「推流方一连上、过一会儿就被 ZLM 踢掉」。
// 所以登记过的必须保流，未登记的不归这里管，沿用原有策略。
type PushIngestKeepAlive interface {
	ShouldKeepOnNoneReader(ctx context.Context, nodeID int64, app, stream string) (bool, error)
}

type TalkStreamObserver interface {
	ObserveTalkStream(context.Context, int64, string, string, bool) error
}

type PlayAuthorizer interface {
	VerifyContext(context.Context, string, playauth.Binding) (playauth.Claims, error)
}

// OpenAPIViewerBinder binds an already verified unified OpenAPI token to the
// real ZLM player identity. It is deliberately narrower than the public API.
type OpenAPIViewerBinder interface {
	BindViewer(context.Context, playauth.Claims, playauth.OpenAPIViewerBinding) error
}

type OpenAPIFlowObserver interface {
	CloseViewer(context.Context, playauth.OpenAPIFlowReport) error
}

// OpenAPIRuntimeIdentityResolver reads the current ZLM process identity from
// a trusted control-plane connection. ZLM's standard on_play/on_flow_report
// payloads do not include bootNonce, so HookController must not require that
// client-controlled field to be present.
type OpenAPIRuntimeIdentityResolver interface {
	ResolveOpenAPIRuntimeIdentity(context.Context, string) (string, error)
}

type PlaybackMediaContextResolver interface {
	ResolvePlaybackMediaContext(app, stream, mediaServerID string) (playauth.Binding, error)
}

type ColdPlaybackMediaContextResolver interface {
	ResolveColdPlaybackMediaContext(context.Context, string, string, string) (playauth.Binding, error)
}

type AutoOnDemandNodeResolver interface {
	ResolveAutoOnDemandNode(mediaServerID string) (*node.Node, bool)
}

type AutoOnDemandTargetValidator interface {
	ValidateAutoOnDemandTarget(context.Context, string, string) error
}

type AutoOnDemandDispatcher interface {
	Available() bool
	Submit(play.Request) error
}

type AutoOnDemandSettingsProvider func() gbconfig.FixedAddressPlaybackSettings

var ErrPreviewRuntimeIncomplete = errors.New("management preview runtime must provide classifier and verifier together")

// HookController 接收 ZLMediaKit 的 Hook 回调
// ZLM 以 POST JSON 调用,响应需返回 {"code":0,"msg":"success"}
type HookController struct {
	notifier                       *stream.Notifier     // 流就绪事件分发(由点播 service 订阅,T6 创新3)
	stopper                        PlayStopper          // 无人观看/超时时调用,可为 nil(降级:仅返回 close=true,不发 BYE)
	policy                         NoneReaderPolicy     // 通道级无人观看断流策略,可为 nil(兼容旧行为)
	leaseChecker                   SourceLeaseChecker   // 级联 source lease,可为 nil
	ingressPolicy                  IngressSourcePolicy  // 接入管理拉流代理策略,可为 nil
	collector                      KeepaliveCollector   // on_server_keepalive 转发目标,可为 nil(降级:仅 200 OK)
	resolver                       NodeUUIDResolver     // M2 多节点 UUID 反查,可为 nil(降级:单节点不 Bind)
	binder                         StreamLocationBinder // M2 LocationMap 反向 Bind(防 service.Start 漏 Bind)
	restartMu                      sync.RWMutex
	restartNotifier                RestartStartedNotifier
	recordMP4                      RecordMP4Indexer
	recordResolver                 NodeUUIDResolver
	observer                       StreamObserver
	playbackMedia                  PlaybackMediaSink
	lifecycle                      play.StreamLifecycleRecorder
	flowMu                         sync.RWMutex
	flowResolver                   FlowReportNodeResolver
	flowCollector                  FlowCollector
	talkResolver                   NodeUUIDResolver
	talkAuthorizer                 TalkPublishAuthorizer
	talkObserver                   TalkStreamObserver
	talkMu                         sync.RWMutex
	pushIngest                     PushIngestAuthorizer
	pushIngestKeepAlive            PushIngestKeepAlive
	pushIngestMu                   sync.RWMutex
	playAuthorizer                 PlayAuthorizer
	playResolver                   PlaybackMediaContextResolver
	openAPIViewerBinder            OpenAPIViewerBinder
	openAPIFlowObserver            OpenAPIFlowObserver
	openAPIRuntimeIdentityResolver OpenAPIRuntimeIdentityResolver
	backendOriginObserver          BackendOriginObserver
	playAuthMu                     sync.RWMutex

	previewClassifier management.PreviewClassifier
	previewVerifier   management.PreviewTokenVerifier
	previewMu         sync.RWMutex
	autoMu            sync.RWMutex
	autoResolver      AutoOnDemandNodeResolver
	autoValidator     AutoOnDemandTargetValidator
	autoDispatcher    AutoOnDemandDispatcher
	autoSettings      AutoOnDemandSettingsProvider
	autoLimiter       *rate.Limiter
}

func NewHookController(notifier *stream.Notifier) *HookController {
	return &HookController{
		notifier:     notifier,
		autoSettings: gbconfig.CurrentFixedAddressPlaybackSettings,
		autoLimiter:  rate.NewLimiter(32, 32),
	}
}

// SetPlayStopper 注入点播停止器(bootstrap 装配 play service 后调用)
func (h *HookController) SetPlayStopper(s PlayStopper) {
	h.stopper = s
}

// SetNoneReaderPolicy 注入通道级无人观看断流策略。
func (h *HookController) SetNoneReaderPolicy(p NoneReaderPolicy) {
	h.policy = p
}

// SetSourceLeaseChecker injects the cascade lease registry without coupling
// the hook package to cascade/media.
func (h *HookController) SetSourceLeaseChecker(checker SourceLeaseChecker) {
	h.leaseChecker = checker
}

// SetIngressSourcePolicy injects the pull-proxy policy used by the
// none-reader and stream-not-found hooks. The implementation lives in
// zlm/management; the hook package stays free of that dependency.
func (h *HookController) SetIngressSourcePolicy(policy IngressSourcePolicy) {
	h.ingressPolicy = policy
}

// SetKeepaliveCollector 注入心跳收集器(bootstrap M2.1 装配 heartbeat.Collector 后调用)
func (h *HookController) SetKeepaliveCollector(c KeepaliveCollector) {
	h.collector = c
}

// SetRestartStartedNotifier connects on_server_started to the node restart
// coordinator. UUID resolution continues to use the registry installed by
// SetMultiNode, keeping unknown callbacks fail-closed.
func (h *HookController) SetRestartStartedNotifier(notifier RestartStartedNotifier) {
	h.restartMu.Lock()
	defer h.restartMu.Unlock()
	h.restartNotifier = notifier
}

// SetMultiNode 注入多节点路由能力(M2.4 bootstrap 多节点装配后调用)
func (h *HookController) SetMultiNode(resolver NodeUUIDResolver, binder StreamLocationBinder) {
	h.resolver = resolver
	h.binder = binder
}

func (h *HookController) SetRecordMP4Indexer(resolver NodeUUIDResolver, indexer RecordMP4Indexer) {
	h.recordResolver = resolver
	h.recordMP4 = indexer
}

func (h *HookController) SetStreamObserver(observer StreamObserver) {
	h.observer = observer
}

func (h *HookController) SetPlaybackMediaSink(sink PlaybackMediaSink) {
	h.playbackMedia = sink
}

func (h *HookController) SetLifecycleRecorder(recorder play.StreamLifecycleRecorder) {
	h.lifecycle = recorder
}

func (h *HookController) SetFlowRuntime(resolver FlowReportNodeResolver, collector FlowCollector) {
	h.flowMu.Lock()
	defer h.flowMu.Unlock()
	h.flowResolver = resolver
	h.flowCollector = collector
}

func (h *HookController) SetTalk(resolver NodeUUIDResolver, authorizer TalkPublishAuthorizer, observer TalkStreamObserver) {
	h.talkMu.Lock()
	defer h.talkMu.Unlock()
	h.talkResolver = resolver
	h.talkAuthorizer = authorizer
	h.talkObserver = observer
}

func (h *HookController) SetPushIngestAuthorizer(authorizer PushIngestAuthorizer) {
	h.pushIngestMu.Lock()
	defer h.pushIngestMu.Unlock()
	h.pushIngest = authorizer
}

func (h *HookController) pushIngestAuthorizer() (PushIngestAuthorizer, NodeUUIDResolver) {
	h.pushIngestMu.RLock()
	defer h.pushIngestMu.RUnlock()
	h.talkMu.RLock()
	defer h.talkMu.RUnlock()
	return h.pushIngest, h.talkResolver
}

// SetPushIngestKeepAlive 注入「推流接入无人观看保流」判定。
// 与密钥校验分开装配：两者用途不同，混在一个接口里会让 on_publish 的测试替身
// 被迫实现它根本用不到的保流方法。
func (h *HookController) SetPushIngestKeepAlive(keepAlive PushIngestKeepAlive) {
	h.pushIngestMu.Lock()
	defer h.pushIngestMu.Unlock()
	h.pushIngestKeepAlive = keepAlive
}

func (h *HookController) pushIngestKeepAliveReader() PushIngestKeepAlive {
	h.pushIngestMu.RLock()
	defer h.pushIngestMu.RUnlock()
	return h.pushIngestKeepAlive
}

func (h *HookController) SetPlayAuthorizer(authorizer PlayAuthorizer) {
	h.playAuthMu.Lock()
	defer h.playAuthMu.Unlock()
	h.playAuthorizer = authorizer
}

func (h *HookController) SetPlaybackMediaContextResolver(resolver PlaybackMediaContextResolver) {
	h.playAuthMu.Lock()
	defer h.playAuthMu.Unlock()
	h.playResolver = resolver
}

func (h *HookController) SetOpenAPIViewerBinder(binder OpenAPIViewerBinder) {
	h.playAuthMu.Lock()
	defer h.playAuthMu.Unlock()
	h.openAPIViewerBinder = binder
}

func (h *HookController) SetOpenAPIFlowObserver(observer OpenAPIFlowObserver) {
	h.playAuthMu.Lock()
	defer h.playAuthMu.Unlock()
	h.openAPIFlowObserver = observer
}

func (h *HookController) SetOpenAPIRuntimeIdentityResolver(resolver OpenAPIRuntimeIdentityResolver) {
	h.playAuthMu.Lock()
	defer h.playAuthMu.Unlock()
	h.openAPIRuntimeIdentityResolver = resolver
}

// SetPreviewRuntime enables the explicit management preview boundary. Both
// dependencies must be present; with either one absent OnPlay retains its
// historical behavior for compatibility with an unassembled T14 runtime.
func (h *HookController) SetPreviewRuntime(classifier management.PreviewClassifier, verifier management.PreviewTokenVerifier) error {
	if (classifier == nil) != (verifier == nil) {
		return ErrPreviewRuntimeIncomplete
	}
	h.previewMu.Lock()
	defer h.previewMu.Unlock()
	h.previewClassifier = classifier
	h.previewVerifier = verifier
	return nil
}

func (h *HookController) SetAutoOnDemandRuntime(
	resolver AutoOnDemandNodeResolver,
	validator AutoOnDemandTargetValidator,
	dispatcher AutoOnDemandDispatcher,
) {
	h.autoMu.Lock()
	defer h.autoMu.Unlock()
	h.autoResolver = resolver
	h.autoValidator = validator
	h.autoDispatcher = dispatcher
}

func (h *HookController) SetAutoOnDemandSettingsProvider(provider AutoOnDemandSettingsProvider) {
	h.autoMu.Lock()
	defer h.autoMu.Unlock()
	if provider == nil {
		h.autoSettings = gbconfig.CurrentFixedAddressPlaybackSettings
		return
	}
	h.autoSettings = provider
}

// hookOK ZLM 期望的标准成功响应
func hookOK(c *gin.Context) {
	response.SetBusinessResult(c, 0, true)
	c.JSON(200, gin.H{"code": 0, "msg": "success"})
}

// hookOKWithProtocol 在放行应答上追加这路推流的媒体开关。
//
// ⛔ 这几个键不是「给前端看的提示」：ZLM 收到 on_publish 响应后执行
// `ProtocolOption(jsonToMini(obj))`（server/WebHook.cpp），会把 enable_audio /
// enable_mp4 真的 load 进这条流的 ProtocolOption —— enable_audio=false 时
// MediaSink::addTrack 直接丢弃音频轨，enable_mp4=true 时 ZLM 自己起录并按
// protocol.mp4_max_second 切片。改这里等于改媒体行为，不能当注释随手动。
//
// ⛔⛔ 值必须传字符串 "1"/"0"，**不能传 JSON 布尔**。
// ZLM 侧是 `stringstream >> bool`（ZLToolKit mini.h 的 as_default<bool>），
// 标准库对 bool 只认 0/1：实测 "true" 解析失败 ⇒ 返回 false。
// 传 JSON true 的结果是「音频被关掉、录制永远打不开」，而且两边都不报错，
// 属于最难查的那种静默失效。
//
// ⛔ 只有登记过且密钥通过的流才带这些键（decision.ApplyProtocol）。未登记时
// 一个键都不带，ZLM 沿用全局配置 —— 否则一次陌生推流就会改掉别人的默认行为。
func hookOKWithProtocol(c *gin.Context, decision management.PushIngestPublishDecision) {
	response.SetBusinessResult(c, 0, true)
	body := gin.H{"code": 0, "msg": "success"}
	if decision.ApplyProtocol {
		body["enable_audio"] = zlmFlag(decision.EnableAudio)
		body["enable_mp4"] = zlmFlag(decision.EnableMP4)
	}
	c.JSON(200, body)
}

// zlmFlag 把布尔转成 ZLM 唯一认得的开关值（"1"/"0"）。
func zlmFlag(enabled bool) string {
	if enabled {
		return "1"
	}
	return "0"
}

func hookLog(c *gin.Context) *zap.Logger {
	if c == nil || c.Request == nil {
		return app.Log(context.Background()).Named("hook")
	}
	return app.Log(c.Request.Context()).Named("hook")
}

// hookAsyncContext keeps the request's immutable logger scope while giving
// detached hook work an independent lifetime from Gin's request context.
func hookAsyncContext(c *gin.Context) context.Context {
	if c == nil || c.Request == nil {
		return context.Background()
	}
	return logging.WithContext(context.Background(), app.Log(c.Request.Context()))
}

// onStreamChangedBody on_stream_changed 回调载荷(只取我们需要的字段)
type onStreamChangedBody struct {
	App           string `json:"app"`
	Stream        string `json:"stream"`
	Regist        bool   `json:"regist"`
	Schema        string `json:"schema"`
	MediaServerID string `json:"mediaServerId"` // M2: ZLM 在 general.mediaServerId 配置的节点 UUID
}

// OnStreamChanged 流注册/注销事件(regist=true 流就绪,false 流消失)
//
// M2 行为:regist=true 时若 payload 含 mediaServerId 且能反查节点,则 Bind LocationMap(兜底)
func (h *HookController) OnStreamChanged(c *gin.Context) {
	var body onStreamChangedBody
	_ = c.ShouldBindJSON(&body)
	if !hookPayloadNodeMatches(c, playauth.HookOnStreamChanged, body.MediaServerID) {
		hookOK(c)
		return
	}
	hookLog(c).Info("ZLM Hook on_stream_changed",
		zap.String("event", "gb28181.hook.stream.changed"),
		zap.String("app", body.App),
		zap.String("stream_id", body.Stream),
		zap.String("schema", body.Schema),
		zap.String("media_server_id", body.MediaServerID),
		zap.Bool("regist", body.Regist))
	if body.App == "rtp" && body.Stream != "" {
		eventName := play.EventHookStreamUnregistered
		stage := play.StageCleanup
		if body.Regist {
			eventName = play.EventHookStreamRegistered
			stage = play.StageMedia
		}
		h.recordLifecycleFact(c, body.Stream, body.MediaServerID, play.LifecycleEvent{
			Stage: stage, EventName: eventName, FactState: play.FactConfirmed,
			Source: play.SourceZLMHook, StreamID: body.Stream,
		})
	}

	// 流就绪 → 通知正在 WaitReady 的点播 service
	if body.Regist && h.notifier != nil && body.Stream != "" {
		h.notifier.Publish(body.Stream)

		// M2: 兜底反向 Bind(防 service.Start 漏写 / ZLM 主动推流场景)
		if h.resolver != nil && h.binder != nil && body.MediaServerID != "" {
			if nodeID, ok := h.resolver.IDForUUID(body.MediaServerID); ok {
				h.binder.Bind(body.Stream, nodeID)
			}
		}
	}
	if body.App != "talk" && h.observer != nil && body.Stream != "" {
		asyncContext := hookAsyncContext(c)
		app.BackgroundWork.Go(func() {
			ctx, cancel := context.WithTimeout(asyncContext, 10*time.Second)
			defer cancel()
			if err := h.observer.ObserveStream(ctx, body.Stream, body.Regist); err != nil {
				app.Log(ctx).Named("hook").Warn("录像流状态联动失败",
					zap.String("event", "gb28181.hook.stream.observer_failed"),
					zap.String("stream_id", body.Stream), zap.Bool("regist", body.Regist), logging.Error(err))
			}
		})
	}
	if !body.Regist && h.playbackMedia != nil && body.Stream != "" {
		// ⛔ 暂停中的回放流会「被下线」：设备停发 RTP ⇒ ZLM 收流超时 ⇒ 关掉 RTP
		// 服务器 ⇒ 流从注册表移除。这只是暂停的**副作用**，不是媒体真的没了。
		// 当成 media-offline 结束会话的话，上级 resume 只能收到 481
		// （实测 LiveGBS 暂停 25 秒必现）。暂停中一律不联动终态。
		if playbackPausedByStream(h.playbackMedia, body.Stream) {
			hookLog(c).Info("回放暂停中，流下线不结束会话",
				zap.String("event", "gb28181.hook.stream.offline_playback_paused"),
				zap.String("stream_id", body.Stream),
				zap.String("media_server_id", body.MediaServerID))
		} else {
			h.notifyPlaybackEnded(hookAsyncContext(c), body.Stream, "media-offline")
		}
	}
	if !body.Regist && body.App == "rtp" && body.Stream != "" && body.MediaServerID != "" {
		if _, _, err := play.ParseFixedStreamID(body.Stream); err == nil {
			stopper, stopperOK := h.stopper.(GenerationPlayStopper)
			nodeID, nodeOK := int64(0), false
			if h.resolver != nil {
				nodeID, nodeOK = h.resolver.IDForUUID(body.MediaServerID)
			}
			if stopperOK && nodeOK {
				if pending, ok := stopper.CleanupPendingLiveRef(body.Stream); ok && pending.NodeID == nodeID {
					cleanupContext := hookAsyncContext(c)
					app.BackgroundWork.Go(func() {
						h.stopCleanupPending(cleanupContext, pending, "stream_unregistered")
					})
				}
			}
		}
	}
	talkResolver, _, talkObserver := h.talkDependencies()
	if body.App == "talk" && talkObserver != nil && talkResolver != nil && body.Stream != "" && body.MediaServerID != "" {
		if nodeID, ok := talkResolver.IDForUUID(body.MediaServerID); ok {
			asyncContext := hookAsyncContext(c)
			app.BackgroundWork.Go(func() {
				ctx, cancel := context.WithTimeout(asyncContext, 15*time.Second)
				defer cancel()
				if err := talkObserver.ObserveTalkStream(ctx, nodeID, body.App, body.Stream, body.Regist); err != nil {
					app.Log(ctx).Named("hook").Warn("对讲流状态联动失败",
						zap.String("event", "gb28181.hook.talk.observer_failed"),
						zap.String("stream_id", body.Stream), zap.Bool("regist", body.Regist), logging.Error(err))
				}
			})
		}
	}
	hookOK(c)
}

// onStreamNoneReaderBody on_stream_none_reader 回调载荷
type onStreamNoneReaderBody struct {
	App           string `json:"app"`
	Stream        string `json:"stream"`
	Schema        string `json:"schema"`
	MediaServerID string `json:"mediaServerId"`
}

// OnStreamNoneReader 无人观看 → ZLM 询问是否关流。
// GB 实时流返回 close=false，由点播 service 按“录像收尾 → BYE → 关 RTP”顺序释放。
func (h *HookController) OnStreamNoneReader(c *gin.Context) {
	var body onStreamNoneReaderBody
	_ = c.ShouldBindJSON(&body)
	hookLog(c).Info("ZLM Hook on_stream_none_reader",
		zap.String("event", "gb28181.hook.stream.none_reader"),
		zap.String("app", body.App), zap.String("stream_id", body.Stream))

	// 接入管理的拉流代理走独立分支：它的观看者是平台外部播放器，
	// 既不该套通道级策略（通道表里根本没有这路流），也不能进 stopper
	// （那是国标 BYE + closeRtpServer 的路径，对拉流代理无效）。
	// ⛔ 必须早返回：落到下面任何一个分支都会把「保流」判成「关」。
	if body.App == management.PullProxyApp {
		h.handlePullProxyNoneReader(c, body)
		return
	}

	// 推流接入：登记过的流必须保活。
	//
	// ⛔ 它的观众在平台外部，ZLM 看到的 reader 恒为 0；继续往下走会落到通道级
	//    策略上（body.Stream 根本不是通道流 ID），大概率得到 close=true，
	//    表现就是「对方推上来二十秒后自己断了」。
	if body.App != "rtp" && body.Stream != "" {
		if keepAlive := h.pushIngestKeepAliveReader(); keepAlive != nil {
			if nodeID, ok := h.hookNodeID(c, body.MediaServerID); ok {
				keep, err := keepAlive.ShouldKeepOnNoneReader(c.Request.Context(), nodeID, body.App, body.Stream)
				if err != nil {
					hookLog(c).Warn("查询推流接入保流策略失败,沿用默认策略",
						zap.String("event", "gb28181.hook.stream.push_ingest_policy_failed"),
						zap.String("app", body.App), zap.String("stream_id", body.Stream), logging.Error(err))
				} else if keep {
					hookLog(c).Info("推流接入无人观看,保持推流",
						zap.String("event", "gb28181.hook.stream.push_ingest_kept"),
						zap.String("app", body.App), zap.String("stream_id", body.Stream),
						zap.Int64("node_id", nodeID))
					response.SetBusinessResult(c, 0, true)
					c.JSON(http.StatusOK, gin.H{"code": 0, "close": false})
					return
				}
			}
		}
	}

	if body.App == "rtp" && body.Stream != "" {
		h.recordLifecycleFact(c, body.Stream, "", play.LifecycleEvent{
			Stage: play.StageStop, EventName: play.EventHookNoneReader, FactState: play.FactInProgress,
			Source: play.SourceZLMHook, StreamID: body.Stream,
		})
	}

	closeStream := true
	policyFailed := false
	if h.leaseChecker != nil && body.Stream != "" && h.leaseChecker.HasLease(body.Stream) {
		closeStream = false
	}
	if closeStream && h.policy != nil && body.Stream != "" {
		var err error
		closeStream, err = h.policy.ShouldCloseOnNoneReader(c.Request.Context(), body.Stream)
		if err != nil {
			hookLog(c).Warn("查询无人观看断流策略失败,沿用默认关闭策略",
				zap.String("event", "gb28181.hook.stream.none_reader_policy_failed"),
				zap.String("stream_id", body.Stream), logging.Error(err))
			closeStream = true
			policyFailed = true
		}
	}

	_, _, fixedErr := play.ParseFixedStreamID(body.Stream)
	isFixedLive := body.App == "rtp" && fixedErr == nil
	_, generationAware := h.stopper.(GenerationPlayStopper)
	_, decimalErr := strconv.ParseUint(body.Stream, 10, 32)
	dynamicLive := (len(body.Stream) == 10 && decimalErr == nil) || zlm.IsSinglePortStreamID(body.Stream)
	asyncContext := hookAsyncContext(c)
	if closeStream && body.App == "rtp" && (isFixedLive || (generationAware && dynamicLive)) {
		// GB live sources use the same generation-bound stop and consumer
		// lease check, including dynamic streams still completing a start.
		closeStream = false
		if !policyFailed {
			if stopper, ok := h.stopper.(GenerationPlayStopper); ok {
				if captured, exists := stopper.CurrentLiveRef(body.Stream); exists {
					app.BackgroundWork.Go(func() {
						ctx, cancel := context.WithTimeout(asyncContext, 5*time.Second)
						defer cancel()
						if _, err := stopper.StopOnNoneReader(ctx, captured); err != nil {
							app.Log(ctx).Named("hook").Warn("固定流无人观看条件断流失败",
								zap.String("event", "gb28181.hook.stream.fixed_stop_failed"),
								zap.String("stream_id", captured.StreamID), logging.Error(err))
						}
					})
				} else if pending, exists := stopper.CleanupPendingLiveRef(body.Stream); exists {
					app.BackgroundWork.Go(func() {
						h.stopCleanupPending(asyncContext, pending, "none_reader")
					})
				}
			}
		}
	} else if closeStream && body.App == "rtp" && h.stopper != nil && body.Stream != "" {
		// 动态 GB 实时流也必须走受控关闭，避免 ZLM 在 StopRecord 前先销毁媒体源。
		closeStream = false
		app.BackgroundWork.Go(func() {
			ctx, cancel := context.WithTimeout(asyncContext, 5*time.Second)
			defer cancel()
			if err := h.stopper.Stop(ctx, body.Stream, "", ""); err != nil {
				app.Log(ctx).Named("hook").Warn("无人观看自动断流失败",
					zap.String("event", "gb28181.hook.stream.stop_failed"),
					zap.String("stream_id", body.Stream), logging.Error(err))
			} else {
				app.Log(ctx).Named("hook").Info("无人观看自动断流",
					zap.String("event", "gb28181.hook.stream.stopped"), zap.String("stream_id", body.Stream))
			}
		})
	} else if closeStream && h.stopper != nil && body.Stream != "" {
		app.BackgroundWork.Go(func() {
			ctx, cancel := context.WithTimeout(asyncContext, 5*time.Second)
			defer cancel()
			if err := h.stopper.Stop(ctx, body.Stream, "", ""); err != nil {
				app.Log(ctx).Named("hook").Warn("无人观看自动断流失败",
					zap.String("event", "gb28181.hook.stream.stop_failed"),
					zap.String("stream_id", body.Stream), logging.Error(err))
			}
		})
	}

	response.SetBusinessResult(c, 0, true)
	c.JSON(200, gin.H{"code": 0, "close": closeStream})
}

// handlePullProxyNoneReader 回答「接入管理的拉流代理无人观看时关不关」。
//
// keep（常驻保流）→ close=false，ZLM 继续拉；
// ondemand（按需拉流）→ close=true，ZLM 关流，下一个播放器请求会触发
// on_stream_not_found，由 Restore 按配置重新拉起。
//
// ⛔ 判定失败时回落到 close=true：一次数据库抖动不该把所有接入源钉成
// 「永不关流」，宁可关掉等下次请求重建。
func (h *HookController) handlePullProxyNoneReader(c *gin.Context, body onStreamNoneReaderBody) {
	closeStream := true
	if h.ingressPolicy != nil && body.Stream != "" {
		if nodeID, ok := h.hookNodeID(c, body.MediaServerID); ok {
			keep, err := h.ingressPolicy.NoneReaderDecision(c.Request.Context(), nodeID, body.App, body.Stream)
			if err != nil {
				hookLog(c).Warn("查询拉流代理无人观看策略失败,按关闭处理",
					zap.String("event", "gb28181.hook.stream.pull_policy_failed"),
					zap.String("app", body.App), zap.String("stream_id", body.Stream), logging.Error(err))
			} else if keep {
				closeStream = false
				hookLog(c).Info("拉流代理无人观看,保持拉流",
					zap.String("event", "gb28181.hook.stream.pull_kept"),
					zap.String("app", body.App), zap.String("stream_id", body.Stream),
					zap.Int64("node_id", nodeID))
			} else {
				hookLog(c).Info("拉流代理无人观看,按需关流",
					zap.String("event", "gb28181.hook.stream.pull_released"),
					zap.String("app", body.App), zap.String("stream_id", body.Stream),
					zap.Int64("node_id", nodeID))
			}
		}
	}
	response.SetBusinessResult(c, 0, true)
	c.JSON(http.StatusOK, gin.H{"code": 0, "close": closeStream})
}

// hookNodeID 把 hook 载荷里的 mediaServerId 解析成本地节点主键。
// 载荷没带时回落到 hook 鉴权阶段已经验证过的节点身份。
func (h *HookController) hookNodeID(c *gin.Context, mediaServerID string) (int64, bool) {
	if h.resolver == nil {
		return 0, false
	}
	uuid := strings.TrimSpace(mediaServerID)
	if uuid == "" {
		if identity, ok := AuthenticatedHookNode(c); ok {
			uuid = identity.MediaServerUUID
		}
	}
	if uuid == "" {
		return 0, false
	}
	return h.resolver.IDForUUID(uuid)
}

// onRtpServerTimeoutBody on_rtp_server_timeout 回调载荷
type onRtpServerTimeoutBody struct {
	StreamID      string   `json:"stream_id"`
	App           string   `json:"app"`
	SSRC          hookSSRC `json:"ssrc"`
	MediaServerID string   `json:"mediaServerId"`
}

type hookSSRC string

func (s *hookSSRC) UnmarshalJSON(data []byte) error {
	raw := strings.Trim(strings.TrimSpace(string(data)), "\"")
	if raw == "" || raw == "null" {
		*s = ""
		return nil
	}
	value, err := strconv.ParseUint(raw, 10, 64)
	if err != nil || value > 9_999_999_999 {
		return fmt.Errorf("invalid ssrc")
	}
	*s = hookSSRC(fmt.Sprintf("%010d", value))
	return nil
}

// OnRtpServerTimeout RTP 收流超时 → 设备实际没推流,清理会话
func (h *HookController) OnRtpServerTimeout(c *gin.Context) {
	var body onRtpServerTimeoutBody
	_ = c.ShouldBindJSON(&body)
	if !hookPayloadNodeMatches(c, playauth.HookOnRTPServerTimeout, body.MediaServerID) {
		hookOK(c)
		return
	}
	hookLog(c).Info("ZLM Hook on_rtp_server_timeout",
		zap.String("event", "gb28181.hook.rtp_timeout"),
		zap.String("stream_id", body.StreamID), zap.String("ssrc", string(body.SSRC)),
		zap.String("media_server_id", body.MediaServerID))
	if body.App == "rtp" && body.StreamID != "" {
		h.recordLifecycleFact(c, body.StreamID, body.MediaServerID, play.LifecycleEvent{
			Stage: play.StageMedia, EventName: play.EventHookRTPTimeout, FactState: play.FactFailed,
			Source: play.SourceZLMHook, StreamID: body.StreamID, SSRC: string(body.SSRC),
			ReasonCode: play.ReasonMediaTimeout,
		})
	}

	_, _, fixedErr := play.ParseFixedStreamID(body.StreamID)
	isFixedLive := body.App == "rtp" && fixedErr == nil
	if isFixedLive {
		stopper, stopperOK := h.stopper.(GenerationPlayStopper)
		nodeID, nodeOK := int64(0), false
		if h.resolver != nil && body.MediaServerID != "" {
			nodeID, nodeOK = h.resolver.IDForUUID(body.MediaServerID)
		}
		if stopperOK && nodeOK && body.SSRC != "" {
			current, ok := stopper.CurrentLiveRef(body.StreamID)
			if !ok {
				current, ok = stopper.CleanupPendingLiveRef(body.StreamID)
			}
			if ok && current.NodeID == nodeID && current.SSRC == string(body.SSRC) {
				asyncContext := hookAsyncContext(c)
				app.BackgroundWork.Go(func() {
					ctx, cancel := context.WithTimeout(asyncContext, 5*time.Second)
					defer cancel()
					if _, err := stopper.StopIfCurrent(ctx, current); err != nil {
						app.Log(ctx).Named("hook").Warn("RTP 超时条件清理会话失败",
							zap.String("event", "gb28181.hook.rtp_timeout_stop_failed"),
							zap.String("stream_id", current.StreamID), logging.Error(err))
					}
				})
			}
		}
	} else if h.stopper != nil && body.StreamID != "" {
		if playbackPausedByStream(h.playbackMedia, body.StreamID) {
			// ⛔ 回放正被上级暂停：设备按协议停发 RTP，超时是我们自己造成的，
			// 不能当「设备没推流」拆会话 —— 拆了以后上级 resume 只能收到
			// 481/黑屏。这里只让 RTP 收流按 ZLM 的策略结束，会话保留。
			hookLog(c).Info("回放暂停中，RTP 超时不拆会话",
				zap.String("event", "gb28181.hook.rtp_timeout_playback_paused"),
				zap.String("stream_id", body.StreamID),
				zap.String("media_server_id", body.MediaServerID))
			hookOK(c)
			return
		}
		asyncContext := hookAsyncContext(c)
		app.BackgroundWork.Go(func() {
			ctx, cancel := context.WithTimeout(asyncContext, 5*time.Second)
			defer cancel()
			// 回调体只有 stream_id/ssrc,device/channel 由 play.Service 兜底
			if err := h.stopper.Stop(ctx, body.StreamID, "", ""); err != nil {
				app.Log(ctx).Named("hook").Warn("RTP 超时清理会话失败",
					zap.String("event", "gb28181.hook.rtp_timeout_stop_failed"),
					zap.String("stream_id", body.StreamID), logging.Error(err))
			}
		})
	}
	if h.playbackMedia != nil && body.StreamID != "" {
		h.notifyPlaybackEnded(hookAsyncContext(c), body.StreamID, "rtp-timeout")
	}
	hookOK(c)
}

// stopCleanupPending 的条件清理失败 → `gb28181.hook.stream.cleanup_failed`。
//
// `reasonCode` 是**受控短码**（触发清理的那条路径），不是给人读的句子；
// 人类可读的"是哪条路径"已由事件名 + reason_code 回答，句子只会让字段无法聚合。
func (h *HookController) stopCleanupPending(base context.Context, ref stream.LiveRef, reasonCode string) {
	stopper, ok := h.stopper.(GenerationPlayStopper)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(base, 5*time.Second)
	defer cancel()
	if _, err := stopper.StopIfCurrent(ctx, ref); err != nil {
		app.Log(ctx).Named("hook").Warn("未完成的固定流会话条件清理失败",
			zap.String("event", "gb28181.hook.stream.cleanup_failed"),
			zap.String("stream_id", ref.StreamID), zap.String("reason_code", reasonCode), logging.Error(err))
	}
}

func (h *HookController) notifyPlaybackEnded(base context.Context, streamID, reason string) {
	app.BackgroundWork.Go(func() {
		ctx, cancel := context.WithTimeout(base, 5*time.Second)
		defer cancel()
		if err := h.playbackMedia.OnPlaybackStreamEnded(ctx, streamID, reason); err != nil && !errors.Is(err, context.Canceled) {
			app.Log(ctx).Named("hook").Debug("回放媒体终态未命中活动会话",
				zap.String("event", "gb28181.hook.playback_ended_unmatched"),
				zap.String("stream_id", streamID), zap.String("reason", reason), logging.Error(err))
		}
	})
}

type onPublishBody struct {
	App           string `json:"app"`
	Stream        string `json:"stream"`
	Params        string `json:"params"`
	ID            string `json:"id"`
	MediaServerID string `json:"mediaServerId"`
}

// OnPublish 普通推流保持放行；talk app 必须通过一次性会话授权。
func (h *HookController) OnPublish(c *gin.Context) {
	var body onPublishBody
	_ = c.ShouldBindJSON(&body)
	if !hookPayloadNodeMatches(c, playauth.HookOnPublish, body.MediaServerID) {
		hookDenied(c, "hook payload node mismatch")
		return
	}
	if body.App != "talk" {
		// 推流接入：登记过密钥的 app/stream 必须带对 key；没登记的保持历史放行。
		allowed, decision := h.authorizePushIngest(c, body)
		if !allowed {
			return
		}
		hookOKWithProtocol(c, decision)
		return
	}
	talkResolver, talkAuthorizer, _ := h.talkDependencies()
	if talkResolver == nil || talkAuthorizer == nil || body.MediaServerID == "" {
		hookDenied(c, "talk publish authorization unavailable")
		return
	}
	nodeID, ok := talkResolver.IDForUUID(body.MediaServerID)
	if !ok {
		hookDenied(c, "unknown media server")
		return
	}
	params, err := url.ParseQuery(strings.TrimPrefix(body.Params, "?"))
	if err != nil {
		hookDenied(c, "invalid talk publish parameters")
		return
	}
	allowed, err := talkAuthorizer.AuthorizeTalkPublish(c.Request.Context(), TalkPublishRequest{
		NodeID: nodeID, App: body.App, SourceStream: body.Stream,
		PublishToken: params.Get("token"), PublishID: body.ID,
	})
	if err != nil || !allowed {
		hookDenied(c, "talk publish denied")
		return
	}
	hookOK(c)
}

// authorizePushIngest 校验推流接入的固定密钥，并给出这路流的媒体开关。
//
// 口径由「国标服务配置 → 推流鉴权」总开关决定：
//   - 关闭：任何人都可以推，完全回到历史行为；
//   - 开启：必须带对密钥才能推 —— 没登记过的流一律拒绝，登记过但密钥不对也拒绝。
//
// ⛔ 鉴权与媒体开关是两件事：鉴权关闭只代表「谁都能推」，不代表「登记过的配置失效」。
// 密钥校验通过的登记行仍然会下发 enable_audio / enable_mp4；没通过的（停用、密钥错）
// 一律不下发 —— 否则一次错误推流就能改掉这路流的音视频行为。
//
// ⛔ 国标点播 / 回放的 rtp 推流必须豁免：它走的是平台自己的收流端口，
//
//	把它一起挡掉等于「打开推流鉴权后所有设备点播全挂」。
//
// ⛔ 对讲走 app=talk，在 OnPublish 里已单独分支，不会进到这里。
func (h *HookController) authorizePushIngest(c *gin.Context, body onPublishBody) (bool, management.PushIngestPublishDecision) {
	authEnabled := gbconfig.PushAuthEnabled()
	// rtp 是平台自己的收流端口，不归推流接入管，也不能被媒体开关影响。
	if body.App == "rtp" {
		return true, management.PushIngestPublishDecision{}
	}
	authorizer, _ := h.pushIngestAuthorizer()
	if authorizer == nil {
		if !authEnabled {
			return true, management.PushIngestPublishDecision{}
		}
		// 开关开着却没有任何鉴权实现：这种部署本身不完整，按 fail-closed 拒绝并留痕，
		// 否则「必须带密钥」会静默退化成「谁都能推」。
		hookLog(c).Warn("推流鉴权已开启但鉴权器未装配,拒绝推流",
			zap.String("event", "hook.on_publish.push_ingest_unavailable"),
			zap.String("app", body.App), zap.String("stream", body.Stream))
		hookDenied(c, "publish authorization unavailable")
		return false, management.PushIngestPublishDecision{}
	}
	nodeID, ok := h.pushIngestNodeID(c, body.MediaServerID)
	if !ok {
		if !authEnabled {
			// 定位不到节点就无从判断这路流归谁，只放行、不下发任何协议参数。
			return true, management.PushIngestPublishDecision{}
		}
		// 开启模式下不能猜着放行。
		hookLog(c).Warn("推流鉴权无法定位媒体节点,拒绝推流",
			zap.String("event", "hook.on_publish.push_ingest_unknown_node"),
			zap.String("app", body.App), zap.String("stream", body.Stream),
			zap.String("media_server_id", body.MediaServerID))
		hookDenied(c, "unknown media server")
		return false, management.PushIngestPublishDecision{}
	}
	params, err := url.ParseQuery(strings.TrimPrefix(body.Params, "?"))
	if err != nil {
		hookDenied(c, "invalid publish parameters")
		return false, management.PushIngestPublishDecision{}
	}
	decision, err := authorizer.AuthorizePublish(c.Request.Context(), nodeID, body.App, body.Stream, params.Get("key"))
	if err != nil {
		if !authEnabled {
			// 鉴权关闭时查询失败不该打断推流：放行，但配置读不到就什么都不下发。
			return true, management.PushIngestPublishDecision{}
		}
		// 库里查不到就先拒绝：宁可这路推流失败，也不能在鉴权失效时放行。
		hookLog(c).Warn("推流接入鉴权查询失败", zap.String("event", "hook.on_publish.push_ingest_failed"),
			zap.Int64("node_id", nodeID), zap.String("app", body.App), zap.String("stream", body.Stream), zap.Error(err))
		hookDenied(c, "publish authorization unavailable")
		return false, management.PushIngestPublishDecision{}
	}
	// ⛔ 顺序不能反：AuthorizePublish 对「没登记过」返回 Allowed=true（历史放行口径），
	//    先判 Allowed 会把未登记的推流直接放过去，等于开关没生效。
	if !decision.Configured {
		if !authEnabled {
			return true, decision
		}
		hookLog(c).Info("推流鉴权开启,拒绝未登记的推流", zap.String("event", "hook.on_publish.push_ingest_unregistered"),
			zap.Int64("node_id", nodeID), zap.String("app", body.App), zap.String("stream", body.Stream))
		hookDenied(c, "publish requires registration")
		return false, management.PushIngestPublishDecision{}
	}
	if decision.Allowed {
		return true, decision
	}
	if !authEnabled {
		// 鉴权关闭：密钥错了也放行，但这条配置的媒体开关不生效。
		return true, management.PushIngestPublishDecision{}
	}
	hookLog(c).Info("推流接入密钥校验未通过", zap.String("event", "hook.on_publish.push_ingest_denied"),
		zap.Int64("node_id", nodeID), zap.String("app", body.App), zap.String("stream", body.Stream))
	hookDenied(c, "publish key rejected")
	return false, management.PushIngestPublishDecision{}
}

// pushIngestNodeID 解析 hook 载荷对应的本地节点。
//
// ⛔ 单节点部署不会装配 UUID→节点 的解析器（SetHookMultiNode 只在多节点分支调用），
//
//	此时必须回落到 hook 认证阶段已经验证过的节点身份，否则开启推流鉴权后
//	单节点环境会把所有第三方推流都判成「定位不到节点」。
func (h *HookController) pushIngestNodeID(c *gin.Context, mediaServerID string) (int64, bool) {
	if nodeID, ok := h.hookNodeID(c, mediaServerID); ok {
		return nodeID, true
	}
	if identity, ok := AuthenticatedHookNode(c); ok && identity.ID > 0 {
		return identity.ID, true
	}
	return 0, false
}

func (h *HookController) talkDependencies() (NodeUUIDResolver, TalkPublishAuthorizer, TalkStreamObserver) {
	h.talkMu.RLock()
	defer h.talkMu.RUnlock()
	return h.talkResolver, h.talkAuthorizer, h.talkObserver
}

type onPlayBody struct {
	ID            string `json:"id"`
	BootNonce     string `json:"bootNonce"`
	Protocol      string `json:"protocol"`
	App           string `json:"app"`
	Stream        string `json:"stream"`
	Schema        string `json:"schema"`
	VHost         string `json:"vhost"`
	Params        string `json:"params"`
	MediaServerID string `json:"mediaServerId"`
	IP            string `json:"ip"`
}

type onFlowReportBody struct {
	Params        string `json:"params"`
	ID            string `json:"id"`
	MediaServerID string `json:"mediaServerId"`
	BootNonce     string `json:"bootNonce"`
	Protocol      string `json:"protocol"`
	Schema        string `json:"schema"`
	VHost         string `json:"vhost"`
	App           string `json:"app"`
	Stream        string `json:"stream"`
	Player        bool   `json:"player"`
	TotalBytes    uint64 `json:"totalBytes"`
	Duration      int64  `json:"duration"`
	IP            string `json:"ip"`
	Port          int    `json:"port"`
}

// OnFlowReport receives a player/publisher final byte counter. Processing is
// deliberately fail-open because returning a non-zero hook result can make
// ZLM retry or delay media teardown.
func (h *HookController) OnFlowReport(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 32<<10)
	var body onFlowReportBody
	if err := c.ShouldBindJSON(&body); err != nil {
		hookOK(c)
		return
	}
	if !hookPayloadNodeMatches(c, playauth.HookOnFlowReport, body.MediaServerID) {
		h.ignoreFlowReport(c, body.Stream, "payload_node_mismatch")
		return
	}
	h.observeOpenAPIFlow(c, body)
	if body.App == "rtp" && body.Stream != "" {
		h.recordLifecycleFact(c, body.Stream, body.MediaServerID, play.LifecycleEvent{
			Stage: play.StageMedia, EventName: play.EventHookFlowReported, FactState: play.FactConfirmed,
			Source: play.SourceZLMHook, StreamID: body.Stream,
		})
	}
	resolver, collector := h.flowDependencies()
	if resolver == nil || collector == nil {
		hookOK(c)
		return
	}
	mediaNode, ok := resolver.GetByUUID(body.MediaServerID)
	if !ok || mediaNode == nil || mediaNode.MediaServerUUID != body.MediaServerID {
		h.ignoreFlowReport(c, body.Stream, "node_unknown")
		return
	}
	err := collector.CollectFlow(c.Request.Context(), FlowReport{
		ID: body.ID, MediaServerID: body.MediaServerID, Schema: body.Schema,
		VHost: body.VHost, App: body.App, Stream: body.Stream,
		Player: body.Player, TotalBytes: body.TotalBytes, Duration: body.Duration,
		IP: body.IP, Port: body.Port,
	})
	if err != nil {
		hookLog(c).Warn("ZLM on_flow_report 计量失败",
			zap.String("event", "gb28181.hook.flow.collect_failed"),
			zap.String("stream_id", body.Stream),
			zap.String("media_server_id", body.MediaServerID),
			zap.Bool("player", body.Player),
			logging.Error(err))
	}
	hookOK(c)
}

func (h *HookController) recordLifecycleFact(c *gin.Context, streamID, mediaServerID string, event play.LifecycleEvent) {
	if h.lifecycle == nil || streamID == "" {
		return
	}
	nodeID := int64(0)
	if identity, ok := AuthenticatedHookNode(c); ok {
		nodeID = identity.ID
	} else if h.resolver != nil && mediaServerID != "" {
		nodeID, _ = h.resolver.IDForUUID(mediaServerID)
	}
	event.NodeID = nodeID
	h.lifecycle.RecordByStream(c.Request.Context(), streamID, nodeID, event)
}

type onStreamNotFoundBody struct {
	MediaServerID string `json:"mediaServerId"`
	VHost         string `json:"vhost"`
	App           string `json:"app"`
	Schema        string `json:"schema"`
	Stream        string `json:"stream"`
	Params        string `json:"params"`
}

func (h *HookController) OnStreamNotFound(c *gin.Context) {
	resolver, validator, dispatcher, settingsProvider := h.autoOnDemandDependencies()
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	var body onStreamNotFoundBody
	decoder := json.NewDecoder(c.Request.Body)
	if err := decoder.Decode(&body); err != nil {
		h.denyAutoOnDemand(c, body.Stream, "payload_invalid")
		return
	}
	if err := ensureJSONEOF(decoder); err != nil {
		h.denyAutoOnDemand(c, body.Stream, "payload_invalid")
		return
	}
	if !hookPayloadNodeMatches(c, playauth.HookOnStreamNotFound, body.MediaServerID) {
		h.denyAutoOnDemand(c, body.Stream, "payload_node_mismatch")
		return
	}
	// 接入管理的拉流代理：按配置表重建代理（按需拉流）。
	// ⛔ 必须在自动点播的 app=="rtp" 判定之前分流：这类流的 app 固定是 pull。
	if body.App == management.PullProxyApp {
		h.handlePullProxyNotFound(c, body)
		return
	}
	if resolver == nil || validator == nil || dispatcher == nil || settingsProvider == nil || !dispatcher.Available() {
		h.denyAutoOnDemand(c, body.Stream, "runtime_unavailable")
		return
	}
	deviceID, channelID, err := play.ParseFixedStreamID(body.Stream)
	if body.MediaServerID == "" || body.VHost != "__defaultVhost__" || body.App != "rtp" ||
		!validAutoOnDemandSchema(body.Schema) || err != nil {
		h.denyAutoOnDemand(c, body.Stream, "media_scope_invalid")
		return
	}
	settings := settingsProvider()
	authSettings := gbconfig.CurrentPlayAuthSettings()
	if !settings.FixedAddressEnabled || !settings.AutoOnDemandEnabled {
		h.denyAutoOnDemand(c, body.Stream, "feature_disabled")
		return
	}
	mediaNode, ok := resolver.ResolveAutoOnDemandNode(body.MediaServerID)
	if !ok || mediaNode == nil || mediaNode.ID == 0 || !mediaNode.IsActive() || mediaNode.IsNearCapacity() ||
		mediaNode.MediaServerUUID != body.MediaServerID {
		h.denyAutoOnDemand(c, body.Stream, "node_unavailable")
		return
	}
	if h.autoLimiter == nil || !h.autoLimiter.Allow() {
		h.denyAutoOnDemand(c, body.Stream, "global_rate_limited")
		return
	}
	var claims playauth.Claims
	var authorizationID string
	if authSettings.Enabled {
		params, err := url.ParseQuery(strings.TrimPrefix(body.Params, "?"))
		if err != nil {
			h.denyAutoOnDemand(c, body.Stream, "params_invalid")
			return
		}
		playToken, ok := singleValue(params, playauth.QueryParameter)
		var verified bool
		claims, verified = h.verifyAutoStartToken(c.Request.Context(), playToken, playauth.Binding{
			DeviceID: deviceID, ChannelID: channelID, App: body.App,
			Stream: body.Stream, MediaServerID: body.MediaServerID,
		})
		if !ok || !verified {
			h.denyAutoOnDemand(c, body.Stream, "play_auth_invalid")
			return
		}
		authorizationID = claims.AuthorizationGeneration
	}
	validateCtx, cancel := context.WithTimeout(c.Request.Context(), 500*time.Millisecond)
	err = validator.ValidateAutoOnDemandTarget(validateCtx, deviceID, channelID)
	cancel()
	if err != nil {
		h.denyAutoOnDemand(c, body.Stream, "target_invalid")
		return
	}
	if err := dispatcher.Submit(play.Request{
		DeviceID: deviceID, ChannelID: channelID, DeviceEpoch: claims.DeviceEpoch,
		Trigger: "on_stream_not_found", RequiredNode: mediaNode.ID,
		AuthorizationID: authorizationID,
	}); err != nil {
		h.denyAutoOnDemand(c, body.Stream, autoOnDemandAdmissionReason(err))
		return
	}
	// 这里原本还有一个 `reason="accepted"` —— 它和事件名（`.accepted`）说的是同一件事，
	// 满足不了判据②（看到它要做什么动作），是纯噪声字段，去掉。
	hookLog(c).Info("自动点播 Hook 已接收",
		zap.String("event", "gb28181.hook.auto_on_demand.accepted"),
		zap.String("device_id", deviceID),
		zap.String("channel_id", channelID),
		zap.Int64("node_id", mediaNode.ID))
	response.SetBusinessResult(c, 0, true)
	c.JSON(http.StatusOK, gin.H{"code": 0, "msg": "success", "close": false})
}

// handlePullProxyNotFound 处理接入管理拉流代理的 on_stream_not_found。
//
// 播放器来要一路不存在的 pull 流时，按配置表把它重新拉起来。
// 同步执行：addStreamProxy 通常在几百毫秒内返回，ZLM 的 hook 超时是秒级；
// 异步反而会让「重建失败」永远只留在日志里，播放器只能盲重试。
func (h *HookController) handlePullProxyNotFound(c *gin.Context, body onStreamNotFoundBody) {
	if h.ingressPolicy == nil || body.Stream == "" {
		h.denyAutoOnDemand(c, body.Stream, "runtime_unavailable")
		return
	}
	nodeID, ok := h.hookNodeID(c, body.MediaServerID)
	if !ok {
		h.denyAutoOnDemand(c, body.Stream, "node_unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), 5*time.Second)
	defer cancel()
	handled, err := h.ingressPolicy.Restore(ctx, nodeID, body.App, body.Stream)
	if err != nil {
		hookLog(c).Warn("按需重建拉流代理失败",
			zap.String("event", "gb28181.hook.stream.pull_restore_failed"),
			zap.String("app", body.App), zap.String("stream_id", body.Stream),
			zap.Int64("node_id", nodeID), logging.Error(err))
		h.denyAutoOnDemand(c, body.Stream, "pull_restore_failed")
		return
	}
	if !handled {
		h.denyAutoOnDemand(c, body.Stream, "pull_proxy_unmanaged")
		return
	}
	hookLog(c).Info("按需重建拉流代理",
		zap.String("event", "gb28181.hook.stream.pull_restored"),
		zap.String("app", body.App), zap.String("stream_id", body.Stream),
		zap.Int64("node_id", nodeID))
	response.SetBusinessResult(c, 0, true)
	c.JSON(http.StatusOK, gin.H{"code": 0, "msg": "success"})
}

// OnPlay authorizes every real-time rtp pull when playback authorization is
// enabled. Non-live applications retain their existing behavior.
func (h *HookController) OnPlay(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 16<<10)
	var body onPlayBody
	if err := c.ShouldBindJSON(&body); err != nil {
		h.denyPlayback(c, body.Stream, "tampered", "invalid playback request")
		return
	}
	if !hookPayloadNodeMatches(c, playauth.HookOnPlay, body.MediaServerID) {
		h.denyPlayback(c, body.Stream, "wrong_resource", "hook payload node mismatch")
		return
	}
	if h.handleBackendOriginProbe(c, body) {
		return
	}
	if classifier, verifier := h.previewDependencies(); classifier != nil && verifier != nil {
		class, playToken, mediaToken, ok := classifyPreviewHookParams(classifier, c.Request.Context(), body)
		if !ok {
			h.denyPlayback(c, body.Stream, "preview_classification_failed", "invalid playback authorization")
			return
		}
		switch class {
		case management.PreviewResourceNonGBPreviewable:
			if mediaToken == "" {
				h.denyPlayback(c, body.Stream, "missing", "invalid playback authorization")
				return
			}
			_, err := verifier.Verify(mediaToken, management.PreviewBinding{
				NodeUUID: body.MediaServerID, VHost: body.VHost, Schema: body.Schema,
				App: body.App, Stream: body.Stream, ClientIP: body.IP,
			})
			if err != nil {
				h.denyPlayback(c, body.Stream, "wrong_resource", "playback authorization denied")
				return
			}
			hookOK(c)
			return
		case management.PreviewResourceLegacyPublic:
			if playToken != "" || mediaToken != "" {
				h.denyPlayback(c, body.Stream, "wrong_resource", "playback authorization denied")
				return
			}
			hookOK(c)
			return
		case management.PreviewResourceGB:
			if body.App != "rtp" {
				h.denyPlayback(c, body.Stream, "wrong_resource", "playback authorization denied")
				return
			}
			if mediaToken != "" {
				h.denyPlayback(c, body.Stream, "wrong_resource", "playback authorization denied")
				return
			}
		case management.PreviewResourceUnknownConflicted:
			h.denyPlayback(c, body.Stream, "wrong_resource", "playback authorization denied")
			return
		default:
			h.denyPlayback(c, body.Stream, "wrong_resource", "playback authorization denied")
			return
		}
	}
	if body.App != "rtp" {
		hookOK(c)
		return
	}
	settings := gbconfig.CurrentPlayAuthSettings()
	params, err := url.ParseQuery(strings.TrimPrefix(body.Params, "?"))
	if err != nil {
		h.denyPlayback(c, body.Stream, "tampered", "invalid playback authorization")
		return
	}
	playToken, hasPlayToken := singleValue(params, playauth.QueryParameter)
	if !settings.Enabled && !hasPlayToken {
		hookOK(c)
		return
	}
	if body.Stream == "" || body.MediaServerID == "" {
		h.denyPlayback(c, body.Stream, "wrong_resource", "playback authorization denied")
		return
	}

	h.playAuthMu.RLock()
	authorizer := h.playAuthorizer
	resolver := h.playResolver
	h.playAuthMu.RUnlock()
	if authorizer == nil || resolver == nil {
		h.denyPlayback(c, body.Stream, "unavailable", "playback authorization unavailable")
		return
	}
	binding, err := resolver.ResolvePlaybackMediaContext(body.App, body.Stream, body.MediaServerID)
	if errors.Is(err, play.ErrPlaybackMediaNotCurrent) {
		coldResolver, ok := resolver.(ColdPlaybackMediaContextResolver)
		if !ok {
			err = play.ErrPlaybackMediaStateUncertain
		} else {
			probeCtx, cancel := context.WithTimeout(c.Request.Context(), 500*time.Millisecond)
			binding, err = coldResolver.ResolveColdPlaybackMediaContext(probeCtx, body.App, body.Stream, body.MediaServerID)
			cancel()
		}
	}
	if err != nil {
		h.denyPlayback(c, body.Stream, "media_context_invalid", "playback authorization denied")
		return
	}
	binding.BindClientIP = settings.BindClientIP
	binding.ClientIP = body.IP
	if !hasPlayToken {
		h.denyPlayback(c, body.Stream, "missing", "invalid playback authorization")
		return
	}
	claims, err := authorizer.VerifyContext(c.Request.Context(), playToken, binding)
	if err != nil {
		h.denyPlayback(c, body.Stream, string(playauth.MetricOutcomeForError(playToken, err)), "playback authorization denied")
		return
	}
	if binding.MediaGeneration == 0 && binding.BindClientIP {
		verifier, ok := authorizer.(playauth.ContextVerifiedClientAutoStartVerifier)
		if !ok || verifier.MarkVerifiedClientSourceContext(c.Request.Context(), playToken, claims, binding) != nil {
			h.denyPlayback(c, body.Stream, "unavailable", "playback authorization unavailable")
			return
		}
	}
	if claims.OpenAPIClientID > 0 {
		h.playAuthMu.RLock()
		binder := h.openAPIViewerBinder
		identityResolver := h.openAPIRuntimeIdentityResolver
		h.playAuthMu.RUnlock()
		protocol, ok := openAPIHookProtocol(body.Protocol, body.Schema)
		// ZLM appends the signaling session to WebRTC params before on_play.
		// Require a single matching value so a caller-supplied session cannot
		// redirect the final ICE flow report to another viewer.
		if protocol == "webrtc" {
			session, single := singleValue(params, "session")
			ok = ok && single && session == body.ID
		}
		if !ok || binder == nil || body.ID == "" || claims.MediaServerID != body.MediaServerID || claims.MediaGeneration == 0 {
			h.denyPlayback(c, body.Stream, "openapi_binding_invalid", "playback authorization denied")
			return
		}
		bootNonce, ok := h.resolveOpenAPIBootNonce(c.Request.Context(), identityResolver, body.MediaServerID, body.BootNonce)
		if !ok {
			h.denyPlayback(c, body.Stream, "openapi_runtime_identity_unavailable", "playback authorization denied")
			return
		}
		bindCtx, cancel := context.WithTimeout(c.Request.Context(), time.Second)
		bindErr := binder.BindViewer(bindCtx, claims, playauth.OpenAPIViewerBinding{
			NodeUUID: body.MediaServerID, BootNonce: bootNonce, Identifier: body.ID,
			Protocol: protocol, Schema: body.Schema, VHost: body.VHost, App: body.App,
			Stream: body.Stream, MediaGeneration: claims.MediaGeneration,
		})
		cancel()
		if bindErr != nil {
			h.denyPlayback(c, body.Stream, "openapi_viewer_binding_failed", "playback authorization denied")
			return
		}
	}
	hookLog(c).Info("播放鉴权 Hook 已放行",
		zap.String("event", "gb28181.hook.play.authorized"),
		zap.String("result", "verified"),
		zap.String("stream_id", body.Stream),
		zap.String("media_server_id", body.MediaServerID),
		zap.String("correlation_id", playauth.CorrelationID(claims.AuthorizationGeneration)))
	hookOK(c)
}

// openAPIHookProtocol combines the socket transport with the media schema.
// ZLM reports rtmp for FLV media carried over HTTP/WS, and hls/rtc for
// protocols whose transport is not exposed by older nodes.
func openAPIHookProtocol(protocol, schema string) (string, bool) {
	if protocol == "" {
		protocol = schema
	}
	switch protocol {
	case "http", "https", "ws", "wss":
		var family string
		switch schema {
		case "http", "https", "ws", "wss":
			if schema != protocol {
				return "", false
			}
			family = "flv"
		case "rtmp":
			family = "flv"
		case "fmp4", "ts":
			family = schema
		case "hls":
			if protocol != "http" && protocol != "https" {
				return "", false
			}
			if protocol == "http" {
				return "hls", true
			}
			return "https-hls", true
		case "rtc":
			if protocol == "http" || protocol == "https" {
				return "webrtc", true
			}
			return "", false
		default:
			return "", false
		}
		return protocol + "-" + family, true
	case "hls":
		return "hls", schema == "hls"
	case "rtc", "webrtc":
		return "webrtc", schema == "rtc"
	case "rtmp", "rtmps":
		return protocol, schema == "rtmp"
	case "rtsp", "rtsps":
		return protocol, schema == "rtsp"
	default:
		return "", false
	}
}

func (h *HookController) observeOpenAPIFlow(c *gin.Context, body onFlowReportBody) {
	if !body.Player || body.ID == "" || body.MediaServerID == "" {
		return
	}
	protocol, ok := openAPIHookProtocol(body.Protocol, body.Schema)
	if !ok {
		return
	}
	h.playAuthMu.RLock()
	observer := h.openAPIFlowObserver
	identityResolver := h.openAPIRuntimeIdentityResolver
	identity, authenticated := AuthenticatedHookNode(c)
	h.playAuthMu.RUnlock()
	if observer == nil || !authenticated || identity.MediaServerUUID != body.MediaServerID {
		return
	}
	bootNonce, ok := h.resolveOpenAPIBootNonce(c.Request.Context(), identityResolver, body.MediaServerID, body.BootNonce)
	if !ok {
		return
	}
	identifier := body.ID
	if protocol == "webrtc" {
		// The final report's socket ID belongs to ICE, not the HTTP signaling
		// session admitted by on_play. Use ZLM's original admission identity.
		params, err := url.ParseQuery(strings.TrimPrefix(body.Params, "?"))
		if err != nil {
			return
		}
		session, ok := singleValue(params, "session")
		if !ok || session == "" {
			return
		}
		identifier = session
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), time.Second)
	err := observer.CloseViewer(ctx, playauth.OpenAPIFlowReport{
		NodeUUID: body.MediaServerID, BootNonce: bootNonce, Identifier: identifier,
		Protocol: protocol, Schema: body.Schema, VHost: body.VHost, App: body.App, Stream: body.Stream, Player: true,
	})
	cancel()
	if err != nil && app.ZapLog != nil {
		app.ZapLog.Warn("OpenAPI viewer close failed", zap.String("event", "gb28181.hook.openapi_viewer.close_failed"))
	}
}

func (h *HookController) resolveOpenAPIBootNonce(ctx context.Context, resolver OpenAPIRuntimeIdentityResolver, mediaServerID, supplied string) (string, bool) {
	if resolver == nil {
		return supplied, supplied != ""
	}
	resolveCtx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	bootNonce, err := resolver.ResolveOpenAPIRuntimeIdentity(resolveCtx, mediaServerID)
	if err != nil || bootNonce == "" {
		return "", false
	}
	return bootNonce, true
}

func (h *HookController) previewDependencies() (management.PreviewClassifier, management.PreviewTokenVerifier) {
	h.previewMu.RLock()
	defer h.previewMu.RUnlock()
	return h.previewClassifier, h.previewVerifier
}

func classifyPreviewHookParams(classifier management.PreviewClassifier, ctx context.Context, body onPlayBody) (management.PreviewResourceClass, string, string, bool) {
	_, playToken, mediaToken, ok := parsePreviewHookParams(body.Params)
	if !ok {
		return management.PreviewResourceUnknownConflicted, "", "", false
	}
	class, err := classifier.Classify(ctx, management.PreviewResource{
		NodeUUID: body.MediaServerID, VHost: body.VHost, Schema: body.Schema,
		App: body.App, Stream: body.Stream,
	})
	if err != nil {
		return management.PreviewResourceUnknownConflicted, "", "", false
	}
	return class, playToken, mediaToken, true
}

func parsePreviewHookParams(raw string) (url.Values, string, string, bool) {
	raw = strings.TrimPrefix(raw, "?")
	if raw != "" {
		if strings.Contains(raw, "?") || strings.HasPrefix(raw, "&") || strings.HasSuffix(raw, "&") || strings.Contains(raw, "&&") {
			return nil, "", "", false
		}
	}
	params, err := url.ParseQuery(raw)
	if err != nil {
		return nil, "", "", false
	}
	for key, values := range params {
		if key == "" || len(values) != 1 || strings.TrimSpace(values[0]) == "" {
			return nil, "", "", false
		}
	}
	playToken, playPresent := params[playauth.QueryParameter]
	mediaToken, mediaPresent := params[management.PreviewQueryParameter]
	if (playPresent && (len(playToken) != 1 || strings.TrimSpace(playToken[0]) == "")) ||
		(mediaPresent && (len(mediaToken) != 1 || strings.TrimSpace(mediaToken[0]) == "")) ||
		(playPresent && mediaPresent) {
		return nil, "", "", false
	}
	var playValue, mediaValue string
	if playPresent {
		playValue = playToken[0]
	}
	if mediaPresent {
		mediaValue = mediaToken[0]
	}
	return params, playValue, mediaValue, true
}

// denyPlayback 是 `gb28181.hook.play.denied` 的唯一出口。
//
// `streamID` 拿不到时（JSON 都解不出来）让字段**缺席**而不是打空串：空串会被读日志的
// 人和扫描脚本都当成"已经带了定位字段"，于是"哪条流被拒了"这个问题被一个空值糊过去。
// `reasonCode` 受控短码，取值来自 `playauth.MetricOutcome*` 或本文件里的固定字面量。
//
// 两支都留 `source_ip`：拒绝发生时对方还没通过认证，"是谁在拒"只能由它回答 ——
// 与 `gb28181.hook.auth.rejected`、`gb28181.hook.keepalive.*` 同一处置。
func (h *HookController) denyPlayback(c *gin.Context, streamID, reasonCode, message string) {
	if streamID == "" {
		hookLog(c).Info("播放鉴权 Hook 已拒绝",
			zap.String("event", "gb28181.hook.play.denied"),
			zap.String("reason_code", reasonCode),
			zap.String("source_ip", hookSourceIP(c.Request.RemoteAddr)))
	} else {
		hookLog(c).Info("播放鉴权 Hook 已拒绝",
			zap.String("event", "gb28181.hook.play.denied"),
			zap.String("stream_id", streamID),
			zap.String("reason_code", reasonCode),
			zap.String("source_ip", hookSourceIP(c.Request.RemoteAddr)))
	}
	hookDenied(c, message)
}

func hookDenied(c *gin.Context, message string) {
	response.SetBusinessResult(c, -1, false)
	c.JSON(http.StatusOK, gin.H{"code": -1, "msg": message})
}

func (h *HookController) autoOnDemandDependencies() (
	AutoOnDemandNodeResolver,
	AutoOnDemandTargetValidator,
	AutoOnDemandDispatcher,
	AutoOnDemandSettingsProvider,
) {
	h.autoMu.RLock()
	defer h.autoMu.RUnlock()
	return h.autoResolver, h.autoValidator, h.autoDispatcher, h.autoSettings
}

func (h *HookController) flowDependencies() (FlowReportNodeResolver, FlowCollector) {
	h.flowMu.RLock()
	defer h.flowMu.RUnlock()
	return h.flowResolver, h.flowCollector
}

// ignoreFlowReport 是 `gb28181.hook.flow.ignored` 的唯一出口。
// 它回答的是"这条 flow_report 是谁发的、为什么不算" —— 两个字段缺一不可。
// `source_ip` 与 `stream_id` 的关系是"谁发的"与"哪条流"：前者永远拿得到，后者常常拿不到。
func (h *HookController) ignoreFlowReport(c *gin.Context, streamID, reasonCode string) {
	if streamID == "" {
		hookLog(c).Debug("ZLM on_flow_report 已忽略",
			zap.String("event", "gb28181.hook.flow.ignored"),
			zap.String("reason_code", reasonCode),
			zap.String("source_ip", hookSourceIP(c.Request.RemoteAddr)))
	} else {
		hookLog(c).Debug("ZLM on_flow_report 已忽略",
			zap.String("event", "gb28181.hook.flow.ignored"),
			zap.String("stream_id", streamID),
			zap.String("reason_code", reasonCode),
			zap.String("source_ip", hookSourceIP(c.Request.RemoteAddr)))
	}
	hookOK(c)
}

func (h *HookController) verifyAutoStartToken(ctx context.Context, token string, binding playauth.Binding) (playauth.Claims, bool) {
	h.playAuthMu.RLock()
	authorizer := h.playAuthorizer
	h.playAuthMu.RUnlock()
	verifier, ok := authorizer.(playauth.ContextAutoStartVerifier)
	if !ok || verifier == nil || token == "" {
		return playauth.Claims{}, false
	}
	claims, err := verifier.VerifyForAutoStartContext(ctx, token, binding)
	if err == nil {
		return claims, true
	}
	verifiedClientVerifier, ok := authorizer.(playauth.ContextVerifiedClientAutoStartVerifier)
	if !ok {
		return playauth.Claims{}, false
	}
	claims, err = verifiedClientVerifier.VerifyForVerifiedClientAutoStartContext(ctx, token, binding)
	return claims, err == nil
}

func ensureJSONEOF(decoder *json.Decoder) error {
	var trailing interface{}
	if err := decoder.Decode(&trailing); !errors.Is(err, io.EOF) {
		if err == nil {
			return errors.New("multiple JSON values")
		}
		return err
	}
	return nil
}

func singleValue(values url.Values, key string) (string, bool) {
	items, ok := values[key]
	returnValue := ""
	if ok && len(items) == 1 {
		returnValue = items[0]
	}
	return returnValue, ok && len(items) == 1 && returnValue != ""
}

func validAutoOnDemandSchema(schema string) bool {
	switch strings.ToLower(strings.TrimSpace(schema)) {
	case "fmp4", "http", "https", "ws", "wss", "rtsp", "rtsps", "rtmp", "rtmps", "webrtc":
		return true
	default:
		return false
	}
}

// denyAutoOnDemand 是 `gb28181.hook.auto_on_demand.denied` 的唯一出口。
//
// 多数的拒绝发生在**解析出 stream 之前**（运行时未装配 / JSON 坏 / 节点不匹配），
// 那时"哪条流"的答案就是"还不知道" —— 字段缺席，而不是空串。
// `source_ip` 是同一支里唯一**总是拿得到**的定位字段：它把"哪台 ZLM 发了这个
// 解不出来的请求"钉住，否则这条 Debug 只能说明"某处拒绝过一次"。
func (h *HookController) denyAutoOnDemand(c *gin.Context, streamID, reasonCode string) {
	if streamID == "" {
		hookLog(c).Debug("自动点播 Hook 已拒绝",
			zap.String("event", "gb28181.hook.auto_on_demand.denied"),
			zap.String("reason_code", reasonCode),
			zap.String("source_ip", hookSourceIP(c.Request.RemoteAddr)))
	} else {
		hookLog(c).Debug("自动点播 Hook 已拒绝",
			zap.String("event", "gb28181.hook.auto_on_demand.denied"),
			zap.String("stream_id", streamID),
			zap.String("reason_code", reasonCode),
			zap.String("source_ip", hookSourceIP(c.Request.RemoteAddr)))
	}
	hookDenied(c, "automatic playback unavailable")
}

func autoOnDemandAdmissionReason(err error) string {
	switch {
	case errors.Is(err, play.ErrAutoStartStopped):
		return "dispatcher_stopped"
	case errors.Is(err, play.ErrAutoStartQueueFull):
		return "queue_full"
	case errors.Is(err, play.ErrAutoStartNodeRateLimited):
		return "node_rate_limited"
	case errors.Is(err, play.ErrAutoStartInvalidRequest):
		return "admission_invalid"
	default:
		return "admission_failed"
	}
}

const maxServerStartedBodyBytes int64 = 64 << 10

var errMultipleServerStartedDocuments = errors.New("multiple server-started documents")

// onServerStartedBody is deliberately narrow. ZLM reportServerStarted expands
// INI keys into one flat JSON object; its payload also contains api.secret and
// other configuration values that must never enter logs or responses.
type onServerStartedBody struct {
	MediaServerID string `json:"general.mediaServerId"`
}

// OnServerStarted records only the lifecycle edge. Restart completion still
// requires a subsequent keepalive and verified configuration convergence.
func (h *HookController) OnServerStarted(c *gin.Context) {
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxServerStartedBodyBytes)
	decoder := json.NewDecoder(c.Request.Body)
	var body onServerStartedBody
	if err := decoder.Decode(&body); err != nil {
		h.writeServerStartedDecodeError(c, err)
		return
	}
	var extra interface{}
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			err = errMultipleServerStartedDocuments
		}
		h.writeServerStartedDecodeError(c, err)
		return
	}
	if !hookPayloadNodeMatches(c, playauth.HookOnServerStarted, body.MediaServerID) {
		hookOK(c)
		return
	}

	// 先把 mediaServerId 解析成注册表里的节点主键，再打日志。
	// 原实现只有一个 `event` 字段，等于说"有节点重启了，但不知道是哪个" ——
	// 而"哪个节点重启了"正是这条 INFO 唯一要回答的问题。
	//
	// 解析不出来时**不再静默 return**：那意味着"节点重启了但重启通知没发下去"，
	// 查不到任何痕迹。三种原因分别落到 reason_code 上。
	nodeID, nodeResolved, unresolvedReason := int64(0), false, ""
	switch {
	case body.MediaServerID == "":
		unresolvedReason = "payload_missing_media_server_id"
	case h.resolver == nil:
		unresolvedReason = "resolver_unavailable"
	default:
		id, ok := h.resolver.IDForUUID(body.MediaServerID)
		if ok {
			nodeID, nodeResolved = id, true
		} else {
			// 节点在 ZLM 侧存在但不在我们注册表里 —— 这正是"ZLM 换了实例/改了
			// mediaServerId，平台侧还认旧的"这类故障的现场，media_server_id 必须留下。
			unresolvedReason = "node_unknown"
		}
	}
	if nodeResolved {
		hookLog(c).Info("ZLM Hook on_server_started",
			zap.String("event", "gb28181.hook.server_started"),
			zap.String("media_server_id", body.MediaServerID),
			zap.Int64("node_id", nodeID))
	} else if body.MediaServerID != "" {
		hookLog(c).Warn("ZLM Hook on_server_started 未能定位节点，重启通知未发出",
			zap.String("event", "gb28181.hook.server_started_node_unresolved"),
			zap.String("media_server_id", body.MediaServerID),
			zap.String("reason_code", unresolvedReason))
	} else {
		// 连 mediaServerId 都没有：定位对象只能是"本进程的这个回调入口"，不是某个节点。
		// `source_ip` 仍要留 —— 它能回答"是不是同一台机器在反复发认不出的回调"，
		// 与 `gb28181.hook.keepalive.*` 的处置一致。
		hookLog(c).Warn("ZLM Hook on_server_started 未能定位节点，重启通知未发出",
			zap.String("event", "gb28181.hook.server_started_node_unresolved"),
			zap.String("reason_code", unresolvedReason),
			zap.String("source_ip", hookSourceIP(c.Request.RemoteAddr)))
	}
	if !nodeResolved {
		hookOK(c)
		return
	}
	h.restartMu.RLock()
	notifier := h.restartNotifier
	h.restartMu.RUnlock()
	if notifier != nil {
		notifier.OnNodeStarted(nodeID)
	}
	h.playAuthMu.RLock()
	identityResolver, _ := h.openAPIRuntimeIdentityResolver.(interface{ OnNodeStarted(int64) })
	h.playAuthMu.RUnlock()
	if identityResolver != nil {
		identityResolver.OnNodeStarted(nodeID)
	}
	hookOK(c)
}

func (h *HookController) writeServerStartedDecodeError(c *gin.Context, err error) {
	var tooLarge *http.MaxBytesError
	if errors.As(err, &tooLarge) {
		response.SetBusinessResult(c, -1, false)
		c.JSON(http.StatusRequestEntityTooLarge, gin.H{"code": -1, "msg": "on_server_started payload too large"})
		return
	}
	response.SetBusinessResult(c, -1, false)
	c.JSON(http.StatusBadRequest, gin.H{"code": -1, "msg": "invalid on_server_started payload"})
}

type onRecordMP4Body struct {
	MediaServerID string  `json:"mediaServerId" binding:"required"`
	VHost         string  `json:"vhost" binding:"required"`
	App           string  `json:"app" binding:"required"`
	Stream        string  `json:"stream" binding:"required"`
	StartTime     int64   `json:"start_time" binding:"required"`
	FileSize      uint64  `json:"file_size"`
	TimeLen       float64 `json:"time_len"`
	FilePath      string  `json:"file_path" binding:"required"`
	FileName      string  `json:"file_name" binding:"required"`
	Folder        string  `json:"folder"`
	URL           string  `json:"url"`
}

func (h *HookController) OnRecordMP4(c *gin.Context) {
	var body onRecordMP4Body
	if err := c.ShouldBindJSON(&body); err != nil || body.StartTime <= 0 || body.TimeLen < 0 {
		response.SetBusinessResult(c, -1, false)
		c.JSON(http.StatusBadRequest, gin.H{"code": -1, "msg": "invalid on_record_mp4 payload"})
		return
	}
	if !hookPayloadNodeMatches(c, playauth.HookOnRecordMP4, body.MediaServerID) {
		hookOK(c)
		return
	}
	if h.recordResolver == nil || h.recordMP4 == nil {
		hookOK(c)
		return
	}
	nodeID, ok := h.recordResolver.IDForUUID(body.MediaServerID)
	if !ok {
		hookLog(c).Warn("忽略未知 ZLM 节点的录像文件",
			zap.String("event", "gb28181.hook.recording.node_unknown"),
			zap.String("media_server_id", body.MediaServerID))
		hookOK(c)
		return
	}
	indexed, err := h.recordMP4.IndexRecordMP4(c.Request.Context(), nodeID, recording.RecordMP4Event{
		VHost: body.VHost, App: body.App, Stream: body.Stream,
		FileName: body.FileName, FilePath: body.FilePath, Folder: body.Folder, URL: body.URL,
		StartTime: time.Unix(body.StartTime, 0), TimeLen: body.TimeLen, FileSize: body.FileSize,
	})
	if err != nil {
		hookLog(c).Warn("写入 ZLM 录像文件索引失败",
			zap.String("event", "gb28181.hook.recording.index_failed"),
			logging.Error(err), zap.Int64("node_id", nodeID))
		response.SetBusinessResult(c, -1, false)
		c.JSON(http.StatusInternalServerError, gin.H{"code": -1, "msg": "persist recording file failed"})
		return
	}
	if !indexed {
		hookLog(c).Warn("忽略无法归属的 ZLM MP4 文件",
			zap.String("event", "gb28181.hook.recording.unassigned"), zap.Int64("node_id", nodeID))
	}
	hookOK(c)
}

// OnServerKeepalive ZLM 节点心跳(每 hook.alive_interval 秒一次,默认 30s)
//
// payload 含 mediaServerId + data{MediaSource, Session, NetThreadLoad[], WorkThreadLoad[], ...}
// 转交给 heartbeat.Collector 解析、写入 node.Registry 内存表。
//
// 失败处理(JSON 坏 / 未知 uuid / collector 未装配):log warn,仍返回 hookOK
// — ZLM 收到非 0 会重试甚至打 onException,业务侧别让心跳路径打扰它。
func (h *HookController) OnServerKeepalive(c *gin.Context) {
	body, err := io.ReadAll(c.Request.Body)
	if err != nil {
		// 连 payload 都没读出来，"是哪个节点的心跳"无从谈起 —— 定位对象是本进程的
		// 这个回调入口（组件级）。但 `source_ip` 仍要留：它是唯一能回答
		// "是不是同一台机器在反复发坏请求"的线索，而 hook 链路没有 call_id 可继承。
		hookLog(c).Warn("ZLM Hook on_server_keepalive 读 body 失败",
			zap.String("event", "gb28181.hook.keepalive.read_failed"),
			zap.String("source_ip", hookSourceIP(c.Request.RemoteAddr)), logging.Error(err))
		hookOK(c)
		return
	}
	var identity struct {
		MediaServerID string `json:"mediaServerId"`
	}
	if json.Unmarshal(body, &identity) == nil && !hookPayloadNodeMatches(c, playauth.HookOnServerKeepalive, identity.MediaServerID) {
		hookOK(c)
		return
	}
	if h.collector == nil {
		// collector 未装配是本进程的装配问题，"定位谁"的答案仍是本进程（组件级豁免）。
		// `source_ip` 同样留下：它能区分"只有这台节点在发"还是"所有节点都在发"。
		hookLog(c).Debug("ZLM Hook on_server_keepalive 收到但 Collector 未装配,忽略",
			zap.String("event", "gb28181.hook.keepalive.collector_unavailable"),
			zap.String("source_ip", hookSourceIP(c.Request.RemoteAddr)))
		hookOK(c)
		return
	}
	if err := h.collector.Receive(body); err != nil {
		// `identity.MediaServerID` 在 :1288 已经解过（虽然只用于节点比对），
		// 这里直接复用：心跳处理失败时"是哪个节点的载荷"就是第一个要看的字段。
		// C02 顺带：字段名原为 `body_len`，与同仓 `body_bytes`（4 处）**同义不同名** ——
		// 裸数字（`zap.Int`）的字段名必须自带单位，"len" 不说单位。
		if identity.MediaServerID != "" {
			hookLog(c).Warn("ZLM Hook on_server_keepalive 处理失败",
				zap.String("event", "gb28181.hook.keepalive.process_failed"),
				zap.String("media_server_id", identity.MediaServerID),
				zap.Int("body_bytes", len(body)), logging.Error(err))
		} else {
			// 载荷里连 mediaServerId 都解不出来 —— "谁的心跳"的答案就是"解不出来"，
			// `media_server_id` 字段缺席而不是打空串；此时 `source_ip` 接棒。
			hookLog(c).Warn("ZLM Hook on_server_keepalive 处理失败（载荷无 mediaServerId）",
				zap.String("event", "gb28181.hook.keepalive.process_failed"),
				zap.String("source_ip", hookSourceIP(c.Request.RemoteAddr)),
				zap.Int("body_bytes", len(body)), logging.Error(err))
		}
	}
	hookOK(c)
}
