package routes

import (
	"context"
	"sync"
	"sync/atomic"
	"time"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"gorm.io/gorm"
	"uvplatform.com/uvp-gb28181/app/gb28181/assign"
	gbcascadecontroller "uvplatform.com/uvp-gb28181/app/gb28181/cascade/controller"
	gbcascadeservice "uvplatform.com/uvp-gb28181/app/gb28181/cascade/service"
	gbconfig "uvplatform.com/uvp-gb28181/app/gb28181/config"
	gbcontrollers "uvplatform.com/uvp-gb28181/app/gb28181/controllers"
	"uvplatform.com/uvp-gb28181/app/gb28181/devicecapture"
	gbfirmware "uvplatform.com/uvp-gb28181/app/gb28181/firmware"
	gbhandler "uvplatform.com/uvp-gb28181/app/gb28181/handler"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
	gbplay "uvplatform.com/uvp-gb28181/app/gb28181/play"
	"uvplatform.com/uvp-gb28181/app/gb28181/playauth"
	"uvplatform.com/uvp-gb28181/app/gb28181/ptz"
	gbrecording "uvplatform.com/uvp-gb28181/app/gb28181/recording"
	"uvplatform.com/uvp-gb28181/app/gb28181/recordquery"
	gbsecurity "uvplatform.com/uvp-gb28181/app/gb28181/security"
	"uvplatform.com/uvp-gb28181/app/gb28181/stream"
	"uvplatform.com/uvp-gb28181/app/gb28181/streammonitor"
	"uvplatform.com/uvp-gb28181/app/gb28181/streamprobe"
	"uvplatform.com/uvp-gb28181/app/gb28181/talk"
	"uvplatform.com/uvp-gb28181/app/gb28181/upgrade"
	"uvplatform.com/uvp-gb28181/app/gb28181/videoshare"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/node"
	"uvplatform.com/uvp-gb28181/app/global/app"
	"uvplatform.com/uvp-gb28181/app/openapi/devicecatalog"
)

var deviceController = gbcontrollers.NewDeviceController()
var catalogTreeController = gbcontrollers.NewCatalogTreeController()
var directoryController = gbcontrollers.NewDirectoryController()
var customGroupController = gbcontrollers.NewCustomGroupController()
var playbackSchemeController = gbcontrollers.NewPlaybackSchemeController()
var deviceMgmtController = gbcontrollers.NewDeviceMgmtController()

func SetDeviceTransferBarrier(barrier assign.DeviceTransferBarrier) {
	deviceMgmtController.SetDeviceTransferBarrier(barrier)
}

var mapController = gbcontrollers.NewMapController()
var alarmController = gbcontrollers.NewAlarmController()
var channelFavoriteController = gbcontrollers.NewChannelFavoriteController()
var homeDashboardController = gbcontrollers.NewHomeDashboardController()
var videoShareController atomic.Pointer[gbcontrollers.VideoShareController]
var publicVideoShareController atomic.Pointer[gbcontrollers.PublicVideoShareController]

// streamNotifier 全局流就绪事件分发器(hook 端点 publish,点播 service 订阅)
var streamNotifier = stream.NewNotifier()

// StreamNotifier 暴露给点播 service 使用
func StreamNotifier() *stream.Notifier { return streamNotifier }

var hookController = gbhandler.NewHookController(streamNotifier)
var hookAuthenticator = gbhandler.NewHookAuthenticator()

// playController 点播控制器(注入式:bootstrap 在 SIP/ZLM 初始化完成后通过 SetPlayService 设置 svc)
var playController = gbcontrollers.NewPlayController(nil)
var playAttemptStore gbcontrollers.PlayAttemptStore
var playLifecycleBeginner gbcontrollers.PlayLifecycleBeginner
var playClientFeedbackSigner gbcontrollers.ClientFeedbackSigner
var playClientFeedbackStore gbcontrollers.ClientFeedbackStore
var playLifecycleQueryStore gbcontrollers.PlayLifecycleQueryStore
var streamMonitorController = gbcontrollers.NewStreamMonitorController(nil)
var streamProbeController = gbcontrollers.NewStreamProbeController(nil)
var talkController atomic.Pointer[gbcontrollers.TalkController]
var playService *gbplay.Service
var autoOnDemandMu sync.Mutex
var autoOnDemandPlayService *gbplay.Service
var autoOnDemandDeviceSecurity *playauth.DeviceSecurityStore
var autoOnDemandRegistry autoOnDemandNodeRegistry
var autoOnDemandDispatcher *gbplay.AutoStartDispatcher
var recordingService *gbrecording.Service
var cloudRecordingController = gbcontrollers.NewCloudRecordingController(nil)
var recordingPlanController = gbcontrollers.NewRecordingPlanController()
var cloudRecordingCatalogController atomic.Pointer[gbcontrollers.CloudRecordingCatalogController]
var deviceTrafficController atomic.Pointer[gbcontrollers.DeviceTrafficController]

// dashboardController SIP 监控看板控制器
// provider 由 bootstrap 注入(指向 gb28181.MetricsAggregator)
var dashboardController = gbcontrollers.NewDashboardController(nil)

// platformController 本级 SIP 平台接入信息(只读配置)
var platformController = gbcontrollers.NewPlatformController()

// serviceConfigController 国标服务配置页面的动态配置控制器。
var serviceConfigController = gbcontrollers.NewServiceConfigController()
var securityController = gbcontrollers.NewSecurityController(nil)
var cascadeManagementController *gbcascadecontroller.ManagementController
var sourceLeaseMu sync.Mutex
var cascadeSourceLeaseChecker gbhandler.SourceLeaseChecker
var recordingPlanSourceLeaseChecker gbhandler.SourceLeaseChecker
var recordCacheSourceLeaseChecker gbhandler.SourceLeaseChecker
var videoShareSourceLeaseChecker gbhandler.SourceLeaseChecker
var streamObserverMu sync.Mutex
var recordingStreamObserver gbhandler.StreamObserver
var recordingPlanStreamObserver gbhandler.StreamObserver

var setupController *gbcontrollers.SetupController

// firmwareRepositoryController 固件仓库管理控制器,由 bootstrap 注入
var firmwareRepositoryController *gbcontrollers.FirmwareRepositoryController

// qrController 扫码接入二维码(token 生成 + 免鉴权兑换),由 bootstrap 后置注入
var qrController = gbcontrollers.NewQRController()

// traceController 由 bootstrap 按 Trace 开关后置注入。
var traceController atomic.Pointer[gbcontrollers.TraceController]
var realtimeLogController = gbcontrollers.NewRealtimeLogController()

func init() {
	traceController.Store(gbcontrollers.NewTraceController(nil, nil, nil))
	talkController.Store(gbcontrollers.NewTalkController(nil))
	cloudRecordingCatalogController.Store(gbcontrollers.NewCloudRecordingCatalogController(nil))
	deviceTrafficController.Store(gbcontrollers.NewDeviceTrafficController(nil, nil, nil, nil))
	videoShareController.Store(gbcontrollers.NewVideoShareController(nil))
	publicVideoShareController.Store(gbcontrollers.NewPublicVideoShareController(nil))
}

// zlmNodeController ZLM 节点 CRUD(注入式:bootstrap M1.6 装配 NodeService 后通过 SetZLMNodeController 注入)
var zlmNodeController *gbcontrollers.ZLMNodeController

// zlmConfigController ZLM 节点配置(注入式:同 ZLMNodeController)
var zlmConfigController *gbcontrollers.ZLMConfigController

// zlmSchedulerController ZLM 调度算法切换 + 日志查询(M3 T3.3,后置注入)
var zlmSchedulerController *gbcontrollers.ZLMSchedulerController

// zlmManagementController is the single typed management bundle. It is
// installed once by bootstrap; a nil bundle remains reachable so each
// protected route returns a stable 503 until runtime dependencies are ready.
var zlmManagementController atomic.Pointer[gbcontrollers.ZLMManagementController]

// SetMetricsProvider 由 bootstrap 注入聚合器获取函数,绕开循环依赖
func SetMetricsProvider(p gbcontrollers.AggregatorProvider, snapshots ...gbcontrollers.DashboardSnapshotProvider) {
	dashboardController = gbcontrollers.NewDashboardController(p, snapshots...)
}

func SetSetupController(controller *gbcontrollers.SetupController) { setupController = controller }

func SetServiceConfigSIPTraceReloader(reload gbcontrollers.SIPTraceReloader) {
	serviceConfigController.SetSIPTraceReloader(reload)
}

func SetServiceConfigSIPTraceRuntimeProvider(provider gbcontrollers.SIPTraceRuntimeProvider) {
	serviceConfigController.SetSIPTraceRuntimeProvider(provider)
}

func SetServiceConfigPlaybackCompatibility(policy *gbcontrollers.PlaybackCompatibility) {
	serviceConfigController.SetPlaybackCompatibility(policy)
}

func SetServiceConfigPlayAuthTTLUpdater(updater gbcontrollers.PlayAuthTTLUpdater) {
	serviceConfigController.SetPlayAuthTTLUpdater(updater)
}

func SetVideoShareManager(manager gbcontrollers.VideoShareManager) {
	videoShareController.Store(gbcontrollers.NewVideoShareController(manager))
	if batch, ok := manager.(interface {
		BatchStatus(context.Context, []uint, uint) (map[uint]videoshare.StatusSummary, error)
	}); ok {
		deviceMgmtController.SetVideoShareBatchStatus(batch.BatchStatus)
	} else {
		deviceMgmtController.SetVideoShareBatchStatus(nil)
	}
}

func SetPublicVideoShareResolver(resolver gbcontrollers.PublicVideoShareResolver) {
	publicVideoShareController.Store(gbcontrollers.NewPublicVideoShareController(resolver))
}

func SetPlatformController(controller *gbcontrollers.PlatformController) {
	platformController = controller
}

func SetQRController(controller *gbcontrollers.QRController) { qrController = controller }

func SetTraceController(ctrl *gbcontrollers.TraceController) {
	if ctrl == nil {
		traceController.Store(gbcontrollers.NewTraceController(nil, nil, nil))
		return
	}
	traceController.Store(ctrl)
}

// SetSecurityProvider 由 bootstrap 注入安全聚合/封禁/agent provider。
func SetSecurityProvider(provider gbcontrollers.SecurityProvider) {
	securityController.SetProvider(provider)
}

// SetCascadeManagementController injects the cascade service after database/runtime bootstrap.
// Passing nil deliberately makes the protected endpoints return 503 until the runtime is ready.
func SetCascadeManagementController(controller *gbcascadecontroller.ManagementController) {
	cascadeManagementController = controller
}

// SetCascadeManagementService is a convenience for bootstrap code that already owns the DB handle.
func SetCascadeManagementService(service *gbcascadeservice.ManagementService, db *gorm.DB) {
	if service == nil {
		cascadeManagementController = nil
		return
	}
	cascadeManagementController = gbcascadecontroller.NewManagementController(service, db)
}

type securityRuntimeProvider struct{ runtime *gbsecurity.Runtime }

func (p securityRuntimeProvider) Snapshot() gbcontrollers.SecuritySnapshot {
	s := p.runtime.Snapshot()
	return gbcontrollers.SecuritySnapshot{Mode: s.Mode, Dropped: s.Dropped, Sampled: s.Sampled, Events: s.Events, Bans: s.Bans, Agent: s.Agent, AsOf: s.AsOf}
}
func (p securityRuntimeProvider) Events() []gbsecurity.EventAggregate { return p.runtime.Events() }
func (p securityRuntimeProvider) Bans() []gbsecurity.FirewallBan      { return p.runtime.Bans() }
func (p securityRuntimeProvider) Policy() gbsecurity.SecurityPolicy   { return p.runtime.Policy() }
func (p securityRuntimeProvider) UpdatePolicy(policy gbsecurity.SecurityPolicy, actor string) error {
	return p.runtime.UpdatePolicy(policy, actor)
}
func (p securityRuntimeProvider) Unban(id, actor string) error { return p.runtime.Unban(id, actor) }
func (p securityRuntimeProvider) AccessRules(listType gbsecurity.AccessListType) []gbsecurity.AccessRule {
	return p.runtime.AccessRules(listType)
}
func (p securityRuntimeProvider) CreateAccessRule(rule *gbsecurity.AccessRule, actor string) error {
	return p.runtime.CreateAccessRule(rule, actor)
}
func (p securityRuntimeProvider) UpdateAccessRule(rule gbsecurity.AccessRule, actor string) error {
	return p.runtime.UpdateAccessRule(rule, actor)
}
func (p securityRuntimeProvider) DeleteAccessRule(id uint64, actor string) error {
	return p.runtime.DeleteAccessRule(id, actor)
}
func (p securityRuntimeProvider) AgentStatus() gbsecurity.AgentStatus { return p.runtime.AgentStatus() }
func (p securityRuntimeProvider) Stream() (<-chan gbcontrollers.SecuritySnapshot, func()) {
	in, cancel := p.runtime.Stream()
	out := make(chan gbcontrollers.SecuritySnapshot, 8)
	go func() {
		defer close(out)
		for range in {
			out <- securityRuntimeProvider{runtime: p.runtime}.Snapshot()
		}
	}()
	return out, cancel
}

// SetSecurityRuntime wires the application runtime into the protected API.
func SetSecurityRuntime(runtime *gbsecurity.Runtime) {
	if runtime == nil {
		securityController.SetProvider(nil)
		return
	}
	securityController.SetProvider(securityRuntimeProvider{runtime: runtime})
}

func currentTraceController() *gbcontrollers.TraceController {
	ctrl := traceController.Load()
	if ctrl == nil {
		ctrl = gbcontrollers.NewTraceController(nil, nil, nil)
		traceController.CompareAndSwap(nil, ctrl)
	}
	return ctrl
}

// SetPlayService 由 bootstrap 注入 play service(routes 包先于 service 实例化,故需后置注入)
// 同时把 service 注入到 hookController(无人观看 / RTP 超时 自动断流)
func SetPlayService(svc *gbplay.Service) {
	playService = svc
	sourceLeaseMu.Lock()
	applySourceLeaseCheckers()
	sourceLeaseMu.Unlock()
	rebuildPlayController()
	if svc == nil {
		hookController.SetPlayStopper(nil)
		hookController.SetNoneReaderPolicy(nil)
		hookController.SetPlaybackMediaContextResolver(nil)
		configureAutoOnDemandService(nil)
		return
	}
	if recordingService == nil {
		svc.SetPlaybackRecordingLifecycle(nil)
	} else {
		svc.SetPlaybackRecordingLifecycle(recordingService)
	}
	hookController.SetPlayStopper(svc)
	hookController.SetNoneReaderPolicy(svc)
	hookController.SetPlaybackMediaContextResolver(svc)
	configureAutoOnDemandService(svc)
}

// SetAutoOnDemandDeviceSecurityStore injects the epoch authority for trusted
// fixed-address Hook starts.
func SetAutoOnDemandDeviceSecurityStore(store *playauth.DeviceSecurityStore) {
	autoOnDemandMu.Lock()
	defer autoOnDemandMu.Unlock()
	autoOnDemandDeviceSecurity = store
	configureAutoOnDemandRuntimeLocked(autoOnDemandPlayService, autoOnDemandRegistry)
}

func SetPlayAttemptStore(store gbcontrollers.PlayAttemptStore) {
	playAttemptStore = store
	rebuildPlayController()
}

func SetPlayLifecycleBeginner(store gbcontrollers.PlayLifecycleBeginner) {
	playLifecycleBeginner = store
	rebuildPlayController()
}

func SetPlayClientFeedbackRuntime(signer gbcontrollers.ClientFeedbackSigner, store gbcontrollers.ClientFeedbackStore) {
	playClientFeedbackSigner = signer
	playClientFeedbackStore = store
	rebuildPlayController()
}

func SetPlayLifecycleQueryStore(store gbcontrollers.PlayLifecycleQueryStore) {
	playLifecycleQueryStore = store
	rebuildPlayController()
}

func SetPlayAuthorizer(authorizer gbhandler.PlayAuthorizer) {
	hookController.SetPlayAuthorizer(authorizer)
	gbcontrollers.SetPlayAuthRuntimeReady(authorizer != nil)
	if updater, ok := authorizer.(interface{ SetTTL(time.Duration) error }); ok {
		SetServiceConfigPlayAuthTTLUpdater(updater.SetTTL)
	} else {
		SetServiceConfigPlayAuthTTLUpdater(nil)
	}
}

func SetOpenAPIViewerLifecycle(binder gbhandler.OpenAPIViewerBinder, observer gbhandler.OpenAPIFlowObserver, identityResolver gbhandler.OpenAPIRuntimeIdentityResolver) {
	hookController.SetOpenAPIViewerBinder(binder)
	hookController.SetOpenAPIFlowObserver(observer)
	hookController.SetOpenAPIRuntimeIdentityResolver(identityResolver)
}

func SetStreamMonitorService(service *streammonitor.Service) {
	streamMonitorController = gbcontrollers.NewStreamMonitorController(service)
}

func SetStreamProbeTaskService(service streamprobe.TaskStore) {
	streamProbeController = gbcontrollers.NewStreamProbeController(service)
}

type talkHookAdapter struct{ service *talk.Service }

func (a talkHookAdapter) AuthorizeTalkPublish(ctx context.Context, request gbhandler.TalkPublishRequest) (bool, error) {
	return a.service.AuthorizePublish(ctx, talk.PublishAuthorization{
		NodeID: request.NodeID, App: request.App, SourceStream: request.SourceStream,
		PublishToken: request.PublishToken, PublishID: request.PublishID,
	})
}

func (a talkHookAdapter) ObserveTalkStream(ctx context.Context, nodeID int64, appName, sourceStream string, registered bool) error {
	if registered {
		return a.service.OnPublished(ctx, nodeID, appName, sourceStream)
	}
	return a.service.OnUnpublished(ctx, nodeID, appName, sourceStream)
}

func SetTalkService(service *talk.Service, resolver gbhandler.NodeUUIDResolver) {
	if service == nil || resolver == nil {
		talkController.Store(gbcontrollers.NewTalkController(nil))
		hookController.SetTalk(nil, nil, nil)
		return
	}
	talkController.Store(gbcontrollers.NewTalkController(service))
	adapter := talkHookAdapter{service: service}
	hookController.SetTalk(resolver, adapter, adapter)
}

func rebuildPlayController() {
	options := make([]gbcontrollers.PlayControllerOption, 0, 5)
	if recordingService != nil {
		options = append(options, gbcontrollers.WithPlaybackRecordingStarter(recordingService))
	}
	if playAttemptStore != nil {
		options = append(options, gbcontrollers.WithPlayAttemptStore(playAttemptStore))
	}
	if playLifecycleBeginner != nil {
		options = append(options, gbcontrollers.WithPlayLifecycleBeginner(playLifecycleBeginner))
	}
	if playClientFeedbackSigner != nil && playClientFeedbackStore != nil {
		options = append(options, gbcontrollers.WithClientFeedbackRuntime(playClientFeedbackSigner, playClientFeedbackStore))
	}
	if playLifecycleQueryStore != nil {
		options = append(options, gbcontrollers.WithPlayLifecycleQueryStore(playLifecycleQueryStore))
	}
	playController = gbcontrollers.NewPlayController(playService, options...)
}

// SetZLMNodeController 由 bootstrap M1.6 注入(同 SetPlayService 模式)
func SetZLMNodeController(ctrl *gbcontrollers.ZLMNodeController) {
	zlmNodeController = ctrl
}

// SetZLMConfigController 由 bootstrap M1.6 注入
func SetZLMConfigController(ctrl *gbcontrollers.ZLMConfigController) {
	zlmConfigController = ctrl
}

// SetZLMSchedulerController 由 bootstrap M3 T3.3 注入(算法切换 + 日志)
func SetZLMSchedulerController(ctrl *gbcontrollers.ZLMSchedulerController) {
	zlmSchedulerController = ctrl
}

// SetZLMManagementController injects the typed management HTTP facade after
// the node/runtime services have been assembled by bootstrap.
func SetZLMManagementController(ctrl *gbcontrollers.ZLMManagementController) {
	zlmManagementController.Store(ctrl)
}

func SetHomeDashboardOverview(provider gbcontrollers.HomeDashboardOverview) {
	homeDashboardController.SetOverview(provider)
}

// SetRestartStartedNotifier forwards the process-started lifecycle bridge to
// the global hook controller. Bootstrap owns the concrete coordinator and
// installs it after the hook's node UUID resolver is ready.
func SetRestartStartedNotifier(notifier gbhandler.RestartStartedNotifier) {
	hookController.SetRestartStartedNotifier(notifier)
}

func currentZLMManagementController() *gbcontrollers.ZLMManagementController {
	controller := zlmManagementController.Load()
	if controller == nil {
		candidate := gbcontrollers.NewZLMManagementController(nil)
		if zlmManagementController.CompareAndSwap(nil, candidate) {
			return candidate
		}
		return zlmManagementController.Load()
	}
	return controller
}

// SetKeepaliveCollector 由 bootstrap M2.1 注入(同 SetPlayService 模式)
// 把 heartbeat.Collector 通过 KeepaliveCollector 接口挂到 hookController
func SetKeepaliveCollector(c gbhandler.KeepaliveCollector) {
	hookController.SetKeepaliveCollector(c)
}

// SetCascadeSourceLeaseChecker keeps cascade-owned sources alive while ZLM
// reports no browser readers; the existing none-reader policy remains the
// final browser/reconciler cleanup authority.
func SetCascadeSourceLeaseChecker(checker gbhandler.SourceLeaseChecker) {
	sourceLeaseMu.Lock()
	cascadeSourceLeaseChecker = checker
	applySourceLeaseCheckers()
	sourceLeaseMu.Unlock()
}

// SetRecordingPlanSourceLeaseChecker composes scheduled recording ownership
// with cascade ownership instead of letting the last configured consumer win.
func SetRecordingPlanSourceLeaseChecker(checker gbhandler.SourceLeaseChecker) {
	sourceLeaseMu.Lock()
	recordingPlanSourceLeaseChecker = checker
	applySourceLeaseCheckers()
	sourceLeaseMu.Unlock()
}

// SetRecordCacheSourceLeaseChecker keeps device-recording cache streams alive.
//
// ⛔ 不接这个，缓存任务会「很快成功但文件只有一分多钟」：录制器在 ZLM 眼里不算
// reader，回放流建起来 ~20 秒（streamNoneReaderDelayMS）后 ZLM 就发
// on_stream_none_reader 问平台；平台的 NoneReaderPolicy 拿 pb- 流名去通道表里
// 查（回放流天然不在通道表）→ 查不到 → 判「关」，于是 hook 调 stopper.Stop
// 把正在录制的流拆掉。缓存任务走的就是 recordingplan 的同一条租约通道。
func SetRecordCacheSourceLeaseChecker(checker gbhandler.SourceLeaseChecker) {
	sourceLeaseMu.Lock()
	recordCacheSourceLeaseChecker = checker
	applySourceLeaseCheckers()
	sourceLeaseMu.Unlock()
}

func SetVideoShareSourceLeaseChecker(checker gbhandler.SourceLeaseChecker) {
	sourceLeaseMu.Lock()
	videoShareSourceLeaseChecker = checker
	applySourceLeaseCheckers()
	sourceLeaseMu.Unlock()
}

// OtherConsumerSourceLeaseChecker reports leases owned outside scheduled recording.
// The plan orchestrator uses this before releasing its own lease.
func OtherConsumerSourceLeaseChecker() gbhandler.SourceLeaseChecker {
	return otherConsumerSourceLeaseChecker{}
}

type otherConsumerSourceLeaseChecker struct{}

func (otherConsumerSourceLeaseChecker) HasLease(streamID string) bool {
	sourceLeaseMu.Lock()
	checkers := gbhandler.CombinedSourceLeaseChecker{cascadeSourceLeaseChecker, recordCacheSourceLeaseChecker, videoShareSourceLeaseChecker}
	sourceLeaseMu.Unlock()
	return checkers.HasLease(streamID)
}

func applySourceLeaseCheckers() {
	checkers := gbhandler.CombinedSourceLeaseChecker{
		cascadeSourceLeaseChecker, recordingPlanSourceLeaseChecker, videoShareSourceLeaseChecker,
		recordCacheSourceLeaseChecker,
	}
	hookController.SetSourceLeaseChecker(checkers)
	if playService != nil {
		playService.SetSourceLeaseChecker(checkers)
	}
}

// SetDeviceMgmtCatalogTrigger 由 bootstrap 在 SIP UAC 就绪后注入
// handler.CatalogTrigger 满足 controllers.CatalogTrigger 接口(duck typing)。
// OpenAPI 的手动目录刷新复用同一个 SIP 触发器：进程只有一套 UAC，
// 再建一条独立通道只会制造两份真值。
func SetDeviceMgmtCatalogTrigger(t gbhandler.CatalogTrigger) {
	deviceMgmtController.SetCatalogTrigger(t)
	devicecatalog.SetTrigger(t)
}

func SetDeviceMgmtSubscriptionManager(manager gbcontrollers.SubscriptionManager) {
	deviceMgmtController.SetSubscriptionManager(manager)
}

func SetDeviceMgmtPTZSender(sender gbcontrollers.DeviceControlSender) {
	deviceMgmtController.SetPTZSender(sender)
}

func SetDeviceMgmtPTZService(service *ptz.Service) {
	deviceMgmtController.SetPTZService(service)
}

func SetDeviceMgmtPTZRuntime(sender gbcontrollers.DeviceControlSender, service *ptz.Service) {
	deviceMgmtController.SetPTZRuntime(sender, service)
}

func SetDeviceMgmtFirmwareUpgradeService(service *upgrade.Service) {
	deviceMgmtController.SetFirmwareUpgradeService(service)
}

func SetFirmwareRepositoryController(ctrl *gbcontrollers.FirmwareRepositoryController) {
	app.ZapLog.Info("SetFirmwareRepositoryController 被调用",
		zap.String("event", "routes.set_firmware_controller"),
		zap.Bool("ctrl_is_nil", ctrl == nil),
		zap.Bool("before_is_nil", firmwareRepositoryController == nil))
	firmwareRepositoryController = ctrl
	app.ZapLog.Info("SetFirmwareRepositoryController 赋值后",
		zap.String("event", "routes.set_firmware_controller_after"),
		zap.Bool("after_is_nil", firmwareRepositoryController == nil))
}

func SetDeviceMgmtRecordQueryRuntime(service gbcontrollers.RecordQueryService, cfg gbconfig.RecordQueryConfig, metrics *recordquery.Metrics) {
	deviceMgmtController.SetRecordQueryRuntime(service, cfg, metrics)
}

func SetDeviceMgmtPlaybackRuntime(service gbcontrollers.PlaybackSessionService, snapshots gbcontrollers.PlaybackSnapshotResolver) {
	deviceMgmtController.SetPlaybackRuntime(service, snapshots)
}

func SetDeviceMgmtCaptureRuntime(registry *devicecapture.Registry) {
	deviceMgmtController.SetCaptureRuntime(registry)
}

// SetHookMultiNode 由 bootstrap M2.4 注入多节点反向 Bind 能力
// 让 OnStreamChanged 收到 payload.mediaServerId 后,反查 nodeID 给 LocationMap.Bind 兜底
func SetHookMultiNode(resolver gbhandler.NodeUUIDResolver, binder gbhandler.StreamLocationBinder) {
	hookController.SetMultiNode(resolver, binder)
	registry, _ := resolver.(autoOnDemandNodeRegistry)
	configureAutoOnDemandRegistry(registry)
}

func SetHookLifecycleRecorder(recorder gbplay.StreamLifecycleRecorder) {
	hookController.SetLifecycleRecorder(recorder)
}

// SetIngressSourcePolicy 注入接入管理拉流代理策略：无人观看判定 + 按需重建。
// 由 bootstrap 在 ZLM 管理核心装配完成后调用；传 nil 表示回到「一律关流」的旧行为。
func SetIngressSourcePolicy(policy gbhandler.IngressSourcePolicy) {
	hookController.SetIngressSourcePolicy(policy)
}

// SetPushIngestAuthorizer 注入推流接入的密钥校验器。
// 传 nil 会退回「普通推流一律放行」的旧行为。
func SetPushIngestAuthorizer(authorizer gbhandler.PushIngestAuthorizer) {
	hookController.SetPushIngestAuthorizer(authorizer)
}

// SetPushIngestKeepAlive 注入推流接入的无人观看保流判定。
// 传 nil 会退回「无人观看就关流」，第三方推流会在推上来一会儿后被 ZLM 踢掉。
func SetPushIngestKeepAlive(keepAlive gbhandler.PushIngestKeepAlive) {
	hookController.SetPushIngestKeepAlive(keepAlive)
}

func SetHookAuthResolver(resolver gbhandler.HookAuthNodeResolver) {
	hookAuthenticator.SetResolver(resolver)
}

// SetHookRetiredObserver 注入"已退休节点"观察器：让认证 miss 时能分辨
// 「平台不认识它」与「平台自己删过它、只是还没撤干净」（见 handler.HookRetiredObserver）。
func SetHookRetiredObserver(observer gbhandler.HookRetiredObserver) {
	hookAuthenticator.SetRetiredObserver(observer)
}

type autoOnDemandNodeRegistry interface {
	gbhandler.AutoOnDemandNodeResolver
	Get(int64) (*node.Node, bool)
	IsAutoOnDemandReady(int64) bool
	List() []*node.Node
}

type autoOnDemandTargetValidator struct {
	channels gbplay.ChannelRepo
}

func (v autoOnDemandTargetValidator) ValidateAutoOnDemandTarget(ctx context.Context, deviceID, channelID string) error {
	channel, err := v.channels.FindChannel(ctx, deviceID, channelID)
	if err != nil {
		return err
	}
	if channel == nil {
		return gbplay.ErrChannelNotFound
	}
	return nil
}

func configureAutoOnDemandService(service *gbplay.Service) {
	autoOnDemandMu.Lock()
	defer autoOnDemandMu.Unlock()
	registry := autoOnDemandRegistry
	if service == nil {
		registry = nil
		autoOnDemandDeviceSecurity = nil
	}
	configureAutoOnDemandRuntimeLocked(service, registry)
}

func configureAutoOnDemandRegistry(registry autoOnDemandNodeRegistry) {
	autoOnDemandMu.Lock()
	defer autoOnDemandMu.Unlock()
	configureAutoOnDemandRuntimeLocked(autoOnDemandPlayService, registry)
}

func configureAutoOnDemandRuntimeLocked(service *gbplay.Service, registry autoOnDemandNodeRegistry) {
	hookController.SetAutoOnDemandRuntime(nil, nil, nil)
	if autoOnDemandDispatcher != nil {
		_ = autoOnDemandDispatcher.Stop()
		autoOnDemandDispatcher = nil
	}
	autoOnDemandPlayService = service
	autoOnDemandRegistry = registry
	if service == nil || registry == nil {
		return
	}

	knownNodeIDs := make([]int64, 0)
	for _, mediaNode := range registry.List() {
		if autoOnDemandNodeAllowed(registry, mediaNode.ID) {
			knownNodeIDs = append(knownNodeIDs, mediaNode.ID)
		}
	}
	ensurer := gbplay.NewAutoOnDemandEnsurer(service, autoOnDemandDeviceSecurity)
	dispatcher := gbplay.NewAutoStartDispatcher(ensurer, gbplay.AutoStartDispatcherOptions{
		KnownNodeIDs: knownNodeIDs,
		NodeAllowed: func(nodeID int64) bool {
			return autoOnDemandNodeAllowed(registry, nodeID)
		},
	})
	autoOnDemandDispatcher = dispatcher
	hookController.SetAutoOnDemandRuntime(
		registry,
		autoOnDemandTargetValidator{channels: gbplay.NewChannelRepo()},
		dispatcher,
	)
}

func autoOnDemandNodeAllowed(registry autoOnDemandNodeRegistry, nodeID int64) bool {
	mediaNode, ok := registry.Get(nodeID)
	return ok && mediaNode != nil && mediaNode.IsActive() && !mediaNode.IsNearCapacity() &&
		registry.IsAutoOnDemandReady(nodeID)
}

func SetPlaybackMediaSink(sink gbhandler.PlaybackMediaSink) {
	hookController.SetPlaybackMediaSink(sink)
}

func SetFlowRuntime(resolver gbhandler.FlowReportNodeResolver, collector gbhandler.FlowCollector) {
	hookController.SetFlowRuntime(resolver, collector)
}

func SetDeviceTrafficController(controller *gbcontrollers.DeviceTrafficController) {
	if controller == nil {
		controller = gbcontrollers.NewDeviceTrafficController(nil, nil, nil, nil)
	}
	deviceTrafficController.Store(controller)
}

func currentDeviceTrafficController() *gbcontrollers.DeviceTrafficController {
	controller := deviceTrafficController.Load()
	if controller == nil {
		controller = gbcontrollers.NewDeviceTrafficController(nil, nil, nil, nil)
		deviceTrafficController.CompareAndSwap(nil, controller)
	}
	return controller
}

func SetRecordingService(service *gbrecording.Service, resolver gbhandler.NodeUUIDResolver, indexer gbhandler.RecordMP4Indexer) {
	recordingService = service
	if playService != nil {
		if service == nil {
			playService.SetPlaybackRecordingLifecycle(nil)
		} else {
			playService.SetPlaybackRecordingLifecycle(service)
		}
	}
	if service == nil {
		cloudRecordingController.SetManager(nil)
	} else {
		cloudRecordingController.SetManager(service)
	}
	rebuildPlayController()
	hookController.SetRecordMP4Indexer(resolver, indexer)
	streamObserverMu.Lock()
	recordingStreamObserver = service
	applyStreamObservers()
	streamObserverMu.Unlock()
}

func SetRecordingPlanStreamObserver(observer gbhandler.StreamObserver) {
	streamObserverMu.Lock()
	recordingPlanStreamObserver = observer
	applyStreamObservers()
	streamObserverMu.Unlock()
}

func applyStreamObservers() {
	hookController.SetStreamObserver(gbhandler.CombinedStreamObserver{recordingStreamObserver, recordingPlanStreamObserver})
}

func SetCloudRecordingCatalogService(service gbcontrollers.CloudRecordingCatalogAPI) {
	cloudRecordingCatalogController.Store(gbcontrollers.NewCloudRecordingCatalogController(service))
}

func currentCloudRecordingCatalogController() *gbcontrollers.CloudRecordingCatalogController {
	controller := cloudRecordingCatalogController.Load()
	if controller == nil {
		controller = gbcontrollers.NewCloudRecordingCatalogController(nil)
		cloudRecordingCatalogController.CompareAndSwap(nil, controller)
	}
	return controller
}

// RegisterRoutes 注册 GB28181 业务路由到已带鉴权的 protected 组
// 在底座 routes.InitRoutes 的 protected 块中调用
func RegisterRoutes(protected *gin.RouterGroup) {
	gb := protected.Group("/gb28181")
	{
		home := gb.Group("/home")
		{
			home.GET("/summary", homeDashboardController.Summary)
			home.GET("/drilldown/sip", homeDashboardController.SIPHistory)
			home.GET("/drilldown/play", homeDashboardController.PlayHistory)
			home.GET("/drilldown/traffic", homeDashboardController.TrafficHistory)
			home.GET("/layout", homeDashboardController.GetLayout)
			home.PUT("/layout", homeDashboardController.SaveLayout)
			home.DELETE("/layout", homeDashboardController.ResetLayout)
		}
		favorites := gb.Group("/channel-favorite-groups")
		{
			favorites.GET("", channelFavoriteController.List)
			favorites.POST("", channelFavoriteController.Create)
			favorites.POST("/:id/channels", channelFavoriteController.Append)
			favorites.DELETE("/:id/channels", channelFavoriteController.Remove)
			favorites.DELETE("/:id", channelFavoriteController.Delete)
		}
		channelShares := gb.Group("/channel-shares/:id")
		{
			channelShares.GET("", func(c *gin.Context) { videoShareController.Load().Status(c) })
			channelShares.PUT("", func(c *gin.Context) { videoShareController.Load().SetEnabled(c) })
			channelShares.POST("/link", func(c *gin.Context) { videoShareController.Load().AcquireLink(c) })
			channelShares.POST("/regenerate", func(c *gin.Context) { videoShareController.Load().Regenerate(c) })
		}
		cloudRecordings := gb.Group("/cloud-recordings")
		{
			cloudRecordings.GET("/files", func(c *gin.Context) { currentCloudRecordingCatalogController().ListFiles(c) })
			cloudRecordings.GET("/files/options", func(c *gin.Context) { currentCloudRecordingCatalogController().FileOptions(c) })
			cloudRecordings.POST("/files/batch-delete", func(c *gin.Context) { currentCloudRecordingCatalogController().DeleteFiles(c) })
			cloudRecordings.GET("/files/:id", func(c *gin.Context) { currentCloudRecordingCatalogController().FileDetail(c) })
			cloudRecordings.DELETE("/files/:id", func(c *gin.Context) { currentCloudRecordingCatalogController().DeleteFile(c) })
			cloudRecordings.POST("/files/:id/access", func(c *gin.Context) { currentCloudRecordingCatalogController().IssueAccess(c) })
			cloudRecordings.POST("/files/:id/downloads", func(c *gin.Context) { currentCloudRecordingCatalogController().CreateDownload(c) })
			cloudRecordings.GET("/downloads/:taskId", func(c *gin.Context) { currentCloudRecordingCatalogController().DownloadStatus(c) })
			cloudRecordings.DELETE("/downloads/:taskId", func(c *gin.Context) { currentCloudRecordingCatalogController().CancelDownload(c) })
			cloudRecordings.GET("/active", func(c *gin.Context) { currentCloudRecordingCatalogController().ActiveSessions(c) })
			cloudRecordings.POST("/active/:id/stop", func(c *gin.Context) { currentCloudRecordingCatalogController().StopActiveSession(c) })
			cloudRecordings.GET("/reconciliations", func(c *gin.Context) { currentCloudRecordingCatalogController().Reconciliations(c) })
			cloudRecordings.POST("/reconciliations", func(c *gin.Context) { currentCloudRecordingCatalogController().TriggerReconciliation(c) })
		}
		// 录像缓存：设备录像的「服务器后台缓存 + 任务管理」。
		// ⛔ 用闭包间接取控制器，装配晚于路由注册时也能命中（与 cloud-recordings 同风格）。
		recordCache := gb.Group("/record-cache")
		{
			recordCache.POST("/tasks", func(c *gin.Context) { gbcontrollers.RecordCacheRuntime().Create(c) })
			recordCache.GET("/tasks", func(c *gin.Context) { gbcontrollers.RecordCacheRuntime().List(c) })
			recordCache.GET("/tasks/:taskId", func(c *gin.Context) { gbcontrollers.RecordCacheRuntime().Detail(c) })
			recordCache.POST("/tasks/:taskId/cancel", func(c *gin.Context) { gbcontrollers.RecordCacheRuntime().Cancel(c) })
			recordCache.DELETE("/tasks/:taskId", func(c *gin.Context) { gbcontrollers.RecordCacheRuntime().Delete(c) })
			// 收藏 / 取消收藏：收藏的录像不参与保留期自动清理。
			recordCache.POST("/tasks/:taskId/favorite", func(c *gin.Context) { gbcontrollers.RecordCacheRuntime().SetFavorite(c) })
			recordCache.GET("/tasks/:taskId/content", func(c *gin.Context) { gbcontrollers.RecordCacheRuntime().Content(c) })
			// 票据下载：建一次（带票据 cookie + 免鉴权地址）、查状态、取消。
			// 真正下文件的 `…/downloads/:downloadId/content` 在 RegisterContentRoutes
			// 里注册成**免鉴权**路由 —— 浏览器自己的下载带不了 JWT 头。
			recordCache.POST("/tasks/:taskId/downloads", func(c *gin.Context) { gbcontrollers.RecordCacheRuntime().CreateDownload(c) })
			recordCache.GET("/downloads/:downloadId", func(c *gin.Context) { gbcontrollers.RecordCacheRuntime().DownloadStatus(c) })
			recordCache.DELETE("/downloads/:downloadId", func(c *gin.Context) { gbcontrollers.RecordCacheRuntime().CancelDownload(c) })
		}
		recordingPlans := gb.Group("/recording-plans")
		{
			recordingPlans.GET("", recordingPlanController.Page)
			recordingPlans.POST("", recordingPlanController.Create)
			recordingPlans.PATCH("/channels/:channelId/recording-mode", recordingPlanController.SetChannelMode)
			recordingPlans.GET("/channels/:channelId/diagnosis", recordingPlanController.DiagnoseChannel)
			recordingPlans.GET("/channels/:channelId/timeline", recordingPlanController.ChannelTimeline)
			recordingPlans.GET("/:id", recordingPlanController.Detail)
			recordingPlans.PUT("/:id", recordingPlanController.Update)
			recordingPlans.DELETE("/:id", recordingPlanController.Delete)
			recordingPlans.PATCH("/:id/status", recordingPlanController.SetEnabled)
			recordingPlans.GET("/:id/assignment-options/devices", recordingPlanController.SearchDevices)
			recordingPlans.GET("/:id/assignment-options/channels", recordingPlanController.SearchChannels)
			recordingPlans.POST("/:id/assignments", recordingPlanController.Assign)
			recordingPlans.GET("/:id/channels", recordingPlanController.PlanChannels)
		}
		alarms := gb.Group("/alarms")
		{
			alarms.GET("", alarmController.List)
			alarms.POST("/batch-delete", alarmController.BatchDelete)
			alarms.POST("/clear-all", alarmController.ClearAll)
			alarms.GET("/:id", alarmController.Detail)
			alarms.DELETE("/:id", alarmController.Delete)
		}
		deviceTraffic := gb.Group("/device-traffic")
		{
			deviceTraffic.GET("/summary", func(c *gin.Context) { currentDeviceTrafficController().Summary(c) })
			deviceTraffic.GET("/trend", func(c *gin.Context) { currentDeviceTrafficController().Trend(c) })
			deviceTraffic.GET("/realtime", func(c *gin.Context) { currentDeviceTrafficController().Realtime(c) })
			deviceTraffic.GET("/sessions", func(c *gin.Context) { currentDeviceTrafficController().Sessions(c) })
			deviceTraffic.GET("/coverage", func(c *gin.Context) { currentDeviceTrafficController().Coverage(c) })
			deviceTraffic.GET("/viewers", func(c *gin.Context) { currentDeviceTrafficController().Viewers(c) })
			deviceTraffic.POST("/viewers/kick", func(c *gin.Context) { currentDeviceTrafficController().KickViewer(c) })
		}
		dev := gb.Group("/device")
		{
			dev.GET("/list", deviceController.List)
			dev.GET("/:deviceId", deviceController.GetByDeviceID)
			dev.PATCH("/:deviceId", deviceController.Update)
			dev.GET("/:deviceId/channels", deviceController.ListChannels)
		}
		streamProbes := gb.Group("/stream-probes")
		{
			streamProbes.POST("/:streamId", func(c *gin.Context) { streamProbeController.Run(c) })
			streamProbes.GET("/operations/:operationId", func(c *gin.Context) { streamProbeController.Get(c) })
		}
		// 点播:用闭包间接调用,以便后置注入的 playController 也能命中
		play := gb.Group("/play")
		{
			play.GET("/lifecycles", func(c *gin.Context) { playController.LifecycleList(c) })
			play.GET("/lifecycles/:lifecycleId", func(c *gin.Context) { playController.LifecycleDetail(c) })
			play.POST("/lifecycles/:lifecycleId/client-events", func(c *gin.Context) { playController.ClientEvent(c) })
			play.POST("/:deviceId/:channelId", func(c *gin.Context) { playController.Start(c) })
			play.DELETE("/:streamId", func(c *gin.Context) { playController.Stop(c) })
			play.GET("/:streamId/monitor", func(c *gin.Context) { streamMonitorController.Get(c) })
		}
		// SIP 信令看板(只读快照接口,后续 T2.1 加 SSE /stream)
		sipGroup := gb.Group("/sip/dashboard")
		{
			sipGroup.GET("/snapshot", func(c *gin.Context) { dashboardController.Snapshot(c) })
			sipGroup.GET("/stream", func(c *gin.Context) { dashboardController.Stream(c) })
		}
		gb.GET("/sip/platform", func(c *gin.Context) { platformController.Info(c) })
		serviceConfig := gb.Group("/sip/service-config")
		{
			serviceConfig.GET("", serviceConfigController.GetServiceConfig)
			serviceConfig.PUT("", serviceConfigController.UpdateServiceConfig)
		}
		setup := gb.Group("/sip/setup")
		{
			setup.GET("/status", setupRoute(func(controller *gbcontrollers.SetupController, c *gin.Context) { controller.Status(c) }))
			setup.GET("/network-interfaces", setupRoute(func(controller *gbcontrollers.SetupController, c *gin.Context) { controller.NetworkInterfaces(c) }))
			setup.PUT("/config", setupRoute(func(controller *gbcontrollers.SetupController, c *gin.Context) { controller.SaveConfig(c) }))
			setup.POST("/skip", setupRoute(func(controller *gbcontrollers.SetupController, c *gin.Context) { controller.Skip(c) }))
		}
		// 扫码接入:生成一次性 token(兑换端点在 RegisterPublicRoutes,免鉴权)
		gb.POST("/sip/qr/token", func(c *gin.Context) { qrController.GenerateToken(c) })
		playbackSchemes := gb.Group("/playback-schemes")
		{
			playbackSchemes.GET("", playbackSchemeController.List)
			playbackSchemes.GET("/:id", playbackSchemeController.Detail)
			playbackSchemes.POST("", playbackSchemeController.Create)
			playbackSchemes.PATCH("/:id", playbackSchemeController.Rename)
			playbackSchemes.PUT("/:id/layout", playbackSchemeController.ReplaceLayout)
			playbackSchemes.DELETE("/:id", playbackSchemeController.Delete)
		}
		traceGroup := gb.Group("/sip-traces")
		{
			traceGroup.GET("/health", func(c *gin.Context) { currentTraceController().Health(c) })
			traceGroup.GET("/messages", func(c *gin.Context) { currentTraceController().ListMessages(c) })
			traceGroup.GET("/messages/:id", func(c *gin.Context) { currentTraceController().GetMessage(c) })
			traceGroup.GET("/sessions", func(c *gin.Context) { currentTraceController().ListSessions(c) })
			traceGroup.GET("/sessions/stats", func(c *gin.Context) { currentTraceController().SessionStats(c) })
			traceGroup.GET("/stream", func(c *gin.Context) { currentTraceController().Stream(c) })
			traceGroup.GET("/sessions/:callId/messages", func(c *gin.Context) { currentTraceController().ListSessionMessages(c) })
			traceGroup.POST("/captures/:id/stop", func(c *gin.Context) { currentTraceController().StopCapture(c) })
		}
		logs := gb.Group("/logs")
		{
			logs.GET("/stream", realtimeLogController.Stream)
		}
		securityGroup := gb.Group("/security")
		{
			securityGroup.GET("/snapshot", securityController.Snapshot)
			securityGroup.GET("/events", securityController.Events)
			securityGroup.GET("/bans", securityController.Bans)
			securityGroup.POST("/bans/:id/unban", securityController.Unban)
			securityGroup.GET("/access-rules", securityController.AccessRules)
			securityGroup.POST("/access-rules", securityController.CreateAccessRule)
			securityGroup.PUT("/access-rules/:id", securityController.UpdateAccessRule)
			securityGroup.DELETE("/access-rules/:id", securityController.DeleteAccessRule)
			securityGroup.GET("/policy", securityController.Policy)
			securityGroup.PUT("/policy", securityController.UpdatePolicy)
			securityGroup.GET("/agent/health", securityController.AgentHealth)
			securityGroup.GET("/stream", securityController.Stream)
		}
		cascade := gb.Group("/cascade")
		{
			cascade.GET("/platforms", cascadeRoute(func(ctrl *gbcascadecontroller.ManagementController, c *gin.Context) { ctrl.List(c) }))
			cascade.POST("/platforms", cascadeRoute(func(ctrl *gbcascadecontroller.ManagementController, c *gin.Context) { ctrl.Create(c) }))
			cascade.GET("/platforms/:id", cascadeRoute(func(ctrl *gbcascadecontroller.ManagementController, c *gin.Context) { ctrl.Get(c) }))
			cascade.PUT("/platforms/:id", cascadeRoute(func(ctrl *gbcascadecontroller.ManagementController, c *gin.Context) { ctrl.Update(c) }))
			cascade.DELETE("/platforms/:id", cascadeRoute(func(ctrl *gbcascadecontroller.ManagementController, c *gin.Context) { ctrl.Delete(c) }))
			cascade.POST("/platforms/:id/enable", cascadeRoute(func(ctrl *gbcascadecontroller.ManagementController, c *gin.Context) { ctrl.SetEnabled(c) }))
			cascade.POST("/platforms/:id/disable", cascadeRoute(func(ctrl *gbcascadecontroller.ManagementController, c *gin.Context) { ctrl.SetEnabled(c) }))
			cascade.PUT("/platforms/:id/enabled", cascadeRoute(func(ctrl *gbcascadecontroller.ManagementController, c *gin.Context) { ctrl.SetEnabled(c) }))
			cascade.POST("/platforms/:id/push-catalog", cascadeRoute(func(ctrl *gbcascadecontroller.ManagementController, c *gin.Context) { ctrl.PushCatalog(c) }))
			cascade.GET("/platforms/:id/shares", cascadeRoute(func(ctrl *gbcascadecontroller.ManagementController, c *gin.Context) { ctrl.GetShares(c) }))
			cascade.PUT("/platforms/:id/shares", cascadeRoute(func(ctrl *gbcascadecontroller.ManagementController, c *gin.Context) { ctrl.ReplaceShares(c) }))
			cascade.GET("/platforms/:id/business-group", cascadeRoute(func(ctrl *gbcascadecontroller.ManagementController, c *gin.Context) { ctrl.GetBusinessGroup(c) }))
			cascade.PUT("/platforms/:id/business-group", cascadeRoute(func(ctrl *gbcascadecontroller.ManagementController, c *gin.Context) { ctrl.ReplaceBusinessGroup(c) }))
			cascade.PUT("/platforms/:id/publish-group", cascadeRoute(func(ctrl *gbcascadecontroller.ManagementController, c *gin.Context) { ctrl.SetPublishGroup(c) }))
			// Plan-compatible aliases keep channel terminology available to existing clients.
			cascade.GET("/platforms/:id/channels", cascadeRoute(func(ctrl *gbcascadecontroller.ManagementController, c *gin.Context) { ctrl.GetShares(c) }))
			cascade.POST("/platforms/:id/channels/share", cascadeRoute(func(ctrl *gbcascadecontroller.ManagementController, c *gin.Context) { ctrl.ReplaceShares(c) }))
			cascade.POST("/platforms/:id/channels/unshare", cascadeRoute(func(ctrl *gbcascadecontroller.ManagementController, c *gin.Context) { ctrl.ReplaceShares(c) }))
		}
		// ZLM 集群管理(M1+,后置注入 zlmNodeController)
		zlm := gb.Group("/zlm")
		{
			registerZLMManagementRoutes(zlm)
			zlm.GET("/nodes", zlmNodeRoute(func(ctrl *gbcontrollers.ZLMNodeController, c *gin.Context) { ctrl.List(c) }))
			zlm.POST("/nodes", zlmNodeRoute(func(ctrl *gbcontrollers.ZLMNodeController, c *gin.Context) { ctrl.Create(c) }))
			zlm.POST("/nodes/probe", zlmNodeRoute(func(ctrl *gbcontrollers.ZLMNodeController, c *gin.Context) { ctrl.ProbeCreate(c) }))
			zlm.GET("/nodes/:id", zlmNodeRoute(func(ctrl *gbcontrollers.ZLMNodeController, c *gin.Context) { ctrl.Get(c) }))
			zlm.PUT("/nodes/:id", zlmNodeRoute(func(ctrl *gbcontrollers.ZLMNodeController, c *gin.Context) { ctrl.Update(c) }))
			zlm.DELETE("/nodes/:id", zlmNodeRoute(func(ctrl *gbcontrollers.ZLMNodeController, c *gin.Context) { ctrl.Delete(c) }))
			zlm.POST("/nodes/:id/enable", zlmNodeRoute(func(ctrl *gbcontrollers.ZLMNodeController, c *gin.Context) { ctrl.Enable(c) }))
			zlm.POST("/nodes/:id/disable", zlmNodeRoute(func(ctrl *gbcontrollers.ZLMNodeController, c *gin.Context) { ctrl.Disable(c) }))
			zlm.POST("/nodes/:id/maintenance", zlmNodeRoute(func(ctrl *gbcontrollers.ZLMNodeController, c *gin.Context) { ctrl.SetMaintenance(c) }))
			zlm.POST("/nodes/:id/activate", zlmNodeRoute(func(ctrl *gbcontrollers.ZLMNodeController, c *gin.Context) { ctrl.Activate(c) }))
			zlm.POST("/nodes/:id/kick", zlmNodeRoute(func(ctrl *gbcontrollers.ZLMNodeController, c *gin.Context) { ctrl.KickSessions(c) }))
			zlm.GET("/nodes/:id/restart", zlmNodeRoute(func(ctrl *gbcontrollers.ZLMNodeController, c *gin.Context) { ctrl.RestartStatus(c) }))
			zlm.POST("/nodes/:id/restart", zlmNodeRoute(func(ctrl *gbcontrollers.ZLMNodeController, c *gin.Context) { ctrl.Restart(c) }))
			// 配置子路由(共享同一 group,挂在 /nodes/:id/config)
			zlm.GET("/nodes/:id/config", zlmConfigRoute(func(ctrl *gbcontrollers.ZLMConfigController, c *gin.Context) { ctrl.Get(c) }))
			zlm.PUT("/nodes/:id/config", zlmConfigRoute(func(ctrl *gbcontrollers.ZLMConfigController, c *gin.Context) { ctrl.Update(c) }))
			zlm.POST("/nodes/:id/config/test-connection", zlmConfigRoute(func(ctrl *gbcontrollers.ZLMConfigController, c *gin.Context) { ctrl.TestConnection(c) }))
			// 调度算法 + 调度日志(M3 T3.3)
			zlm.GET("/scheduler", zlmSchedulerRoute(func(ctrl *gbcontrollers.ZLMSchedulerController, c *gin.Context) { ctrl.GetScheduler(c) }))
			zlm.PUT("/scheduler", zlmSchedulerRoute(func(ctrl *gbcontrollers.ZLMSchedulerController, c *gin.Context) { ctrl.SwitchScheduler(c) }))
			zlm.GET("/scheduler/logs", zlmSchedulerRoute(func(ctrl *gbcontrollers.ZLMSchedulerController, c *gin.Context) { ctrl.ListSchedulerLogs(c) }))
		}
		// 设备管理页(B1-B4 新建,plan §4.2)
		dmgmt := gb.Group("/device-mgmt")
		{
			// B1 catalogtree:目录树
			dmgmt.GET("/catalog/tree", catalogTreeController.Tree)
			dmgmt.GET("/directory/tree", directoryController.Tree)
			dmgmt.POST("/custom-groups", customGroupController.Create)
			dmgmt.PATCH("/custom-groups/:id", customGroupController.Rename)
			dmgmt.POST("/custom-groups/:id/move", customGroupController.Move)
			dmgmt.DELETE("/custom-groups/:id", customGroupController.Delete)
			dmgmt.POST("/custom-groups/:id/devices", customGroupController.AddDevices)
			dmgmt.POST("/custom-groups/:id/devices/remove", customGroupController.RemoveDevices)
			dmgmt.GET("/catalog/tree/:id", catalogTreeController.Node)
			dmgmt.GET("/catalog/tree/:id/children", catalogTreeController.Children)
			dmgmt.GET("/catalog/tree/:id/subtree", catalogTreeController.Subtree)
			dmgmt.GET("/catalog/anomaly/count", catalogTreeController.AnomalyCount)
			// B2 devicemgmt:设备列表 + 通道列表 + 详情 + 多挂载 + timeline
			dmgmt.GET("/devices", deviceMgmtController.ListDevices)
			dmgmt.GET("/permission-workbench/summary", deviceMgmtController.PermissionWorkbenchSummary)
			dmgmt.POST("/permission-workbench/devices/resolve", deviceMgmtController.ResolvePermissionWorkbenchDevices)
			dmgmt.POST("/permission-workbench/grants/query", deviceMgmtController.QueryPermissionWorkbenchGrants)
			dmgmt.POST("/permission-workbench/grants/apply", deviceMgmtController.ApplyPermissionWorkbenchGrants)
			dmgmt.GET("/permission-workbench/grant-targets", deviceMgmtController.SearchPermissionWorkbenchGrantTargets)
			dmgmt.POST("/permission-workbench/assignments", deviceMgmtController.ApplyPermissionWorkbenchAssignments)
			dmgmt.POST("/permission-workbench/assignments/departments", deviceMgmtController.ApplyPermissionWorkbenchDepartmentAssignment)
			dmgmt.POST("/device", deviceMgmtController.CreateDevice)
			dmgmt.GET("/device/:id", deviceMgmtController.GetDevice)
			dmgmt.POST("/device/:id/reboot", deviceMgmtController.RebootDevice)
			dmgmt.GET("/device/:id/maintenance-operations", deviceMgmtController.ListMaintenanceOperations)
			dmgmt.POST("/device/:id/firmware-upgrade", deviceMgmtController.UpgradeDeviceFirmware)
			dmgmt.GET("/device/:id/firmware-upgrades", deviceMgmtController.ListFirmwareUpgrades)
			// 固件仓库管理（CRUD + 生成下载链接需要鉴权）
			dmgmt.POST("/firmware-repository", func(c *gin.Context) { firmwareRepositoryController.Upload(c) })
			dmgmt.GET("/firmware-repository", func(c *gin.Context) { firmwareRepositoryController.List(c) })
			dmgmt.GET("/firmware-repository/:id", func(c *gin.Context) { firmwareRepositoryController.GetByID(c) })
			dmgmt.PATCH("/firmware-repository/:id/status", func(c *gin.Context) { firmwareRepositoryController.UpdateStatus(c) })
			dmgmt.DELETE("/firmware-repository/:id", func(c *gin.Context) { firmwareRepositoryController.Delete(c) })
			dmgmt.POST("/firmware-repository/:id/download-link", func(c *gin.Context) { firmwareRepositoryController.GenerateDownloadLink(c) })
			dmgmt.GET("/device/:id/status-events", deviceMgmtController.ListDeviceStatusEvents)
			dmgmt.GET("/device/:id/subscriptions", deviceMgmtController.ListSubscriptions)
			dmgmt.PATCH("/device/:id/subscriptions/:kind", deviceMgmtController.UpdateSubscription)
			dmgmt.POST("/device/:id/subscriptions/:kind/renew", deviceMgmtController.RenewSubscription)
			dmgmt.GET("/device/:id/alarms", deviceMgmtController.ListAlarms)
			dmgmt.GET("/channels", deviceMgmtController.ListChannels)
			dmgmt.GET("/channel/:id", deviceMgmtController.GetChannel)
			dmgmt.GET("/channel/:id/record-query/options", deviceMgmtController.GetRecordQueryOptions)
			dmgmt.POST("/channel/:id/record-query", deviceMgmtController.QueryDeviceRecords)
			dmgmt.POST("/channel/:id/playback-sessions", deviceMgmtController.CreatePlaybackSession)
			dmgmt.POST("/channel/:id/download-sessions", deviceMgmtController.CreateDownloadSession)
			dmgmt.POST("/channel/:id/snapshot-sessions", deviceMgmtController.CreateSnapshotSession)
			dmgmt.GET("/channel/:id/snapshot-sessions/:sessionId", deviceMgmtController.GetSnapshotSession)
			// 图像库稳定读接口:按 gb_channel_snapshot.id 取图,凭证是 JWT + gb28181:device:snapshot。
			// ⛔ 路径走 gbmodels.SnapshotLibraryRoutePath(组内相对路径),与迁移里登记的
			// sys_api 全路径(SnapshotLibraryAPIPath)由同一个定义绑定,不会写歪。
			// 另有一条**免鉴权**的 `…/device-snapshots/uploads/:token/:filename`(见 RegisterContentRoutes),
			// 那条的凭证是会话令牌、会随会话过期,只服务"刚下发那一批"的即时预览。两条都要留。
			dmgmt.GET(gbmodels.SnapshotLibraryRoutePath, deviceMgmtController.SnapshotContent)
			// 图像库**列表**接口:按通道/时间段/来源翻历史抓拍图(只出元数据 + 取图地址)。
			// ⛔ 与上面那条读图接口是**两条不同层的路径**(`/snapshots` 与 `/snapshots/:id/content`),
			// 不是一条 —— gin 允许两者共存(GET 同方法不同深度),但少注册一条的表现是
			// "页面打得开、列表永远空"(404 被前端当成空数组),而不是报错。
			dmgmt.GET(gbmodels.SnapshotListRoutePath, deviceMgmtController.ListSnapshots)
			// 图像库**批量下载**：把选中的图打成**一个 zip** 流式返回（老板 2026-11-04 要求）。
			// ⛔ 为什么不是前端逐张下载：浏览器会把连续多次 `<a download>` 当弹窗批量拦截，
			//    表现是"提示下了 20 张、目录里只有 8 个"；也不能让前端 fetch 每张再拼包
			//    （200 张原图要全攒在标签页内存里）。
			// ⛔ 与 `/snapshots/:id/content` 在同一层混排了静态段 `archive` 与参数段 `:id`：
			//    gin v1.11 允许（注册不 panic），两段深度也不同，不会互相吃掉。
			dmgmt.GET(gbmodels.SnapshotArchiveRoutePath, deviceMgmtController.ArchiveSnapshots)
			// 图像库**批量删除**：与列表同一条路径、不同方法。
			// ⛔ 用同一个常量而不是手写字面量：删接口的 sys_api 授权走全路径
			// (SnapshotListAPIPath)，与列表共用 ⇒ 不用新增一条授权记录。
			// ⚠️ 若将来要单独授权（只读账号不许删），必须另开一条路径常量并登记新的 sys_api，
			// 否则同一条路径会共用同一份授权，权限拆分不成立。
			dmgmt.DELETE(gbmodels.SnapshotListRoutePath, deviceMgmtController.DeleteSnapshots)
			dmgmt.GET("/channel/:id/playback-sessions/:sessionId", deviceMgmtController.GetPlaybackSession)
			dmgmt.POST("/channel/:id/playback-sessions/:sessionId/actions", deviceMgmtController.ActionPlaybackSession)
			dmgmt.DELETE("/channel/:id/playback-sessions/:sessionId", deviceMgmtController.DeletePlaybackSession)
			dmgmt.PATCH("/channel/:id", deviceMgmtController.UpdateChannel)
			dmgmt.PATCH("/channel/:id/cloud-recording", cloudRecordingController.Update)
			dmgmt.GET("/channel/:id/mounts", deviceMgmtController.ListChannelMounts)
			dmgmt.GET("/channel/:id/timeline", deviceMgmtController.ChannelTimeline)
			dmgmt.GET("/channel/:id/control-capabilities", deviceMgmtController.GetControlCapabilities)
			dmgmt.GET("/channel/:id/device-status", deviceMgmtController.GetDeviceStatus)
			dmgmt.GET("/channel/:id/storage-cards", deviceMgmtController.GetChannelStorageCards)
			// 存储卡格式化（GB/T 28181-2022 A.2.3.1.13，破坏性：清空卡上录像）。
			// ⛔ 它**必须**是独立路由，不能做成 `/device-control` 的一个 action：
			// 那条路由整条绑 `gb28181:device:control`，塞进去的话"独立权限码
			// gb28181:device:format_sd"在 casbin 层与普通设备控制同权，门禁形同虚设。
			// 路径走 gbmodels.StorageCardFormatRoutePath（组内相对路径），与迁移里登记的
			// sys_api 全路径（StorageCardFormatAPIPath）由同一个定义绑定，不会写歪。
			dmgmt.POST(gbmodels.StorageCardFormatRoutePath, deviceMgmtController.FormatStorageCard)
			// 目标跟踪（GB/T 28181-2022 A.2.3.1.14，**无应答命令**）。
			// 读=平台最近一次下发的意图、写=下发一条新指令；同路径按方法分档
			// （读 gb28181:ptz:view / 写 gb28181:ptz:control，照 video-params 先例）。
			// ⛔ 读接口读的**不是设备状态**：标准里没有查询目标跟踪的命令，
			// 返回体里的 deviceAcknowledged 恒 false，前端必须照此措辞。
			// 路径走 gbmodels.TargetTrackRoutePath（组内相对路径），与迁移里登记的
			// sys_api 全路径（TargetTrackAPIPath）由同一个定义绑定，不会写歪。
			dmgmt.GET(gbmodels.TargetTrackRoutePath, deviceMgmtController.GetChannelTargetTrack)
			dmgmt.POST(gbmodels.TargetTrackRoutePath, deviceMgmtController.SetChannelTargetTrack)
			// 视频参数属性(GB/T 28181-2022 A.2.1.13):读走 ConfigDownload,写走 DeviceConfig。
			// ⛔ 两者同路径不同方法,权限也分档:读 gb28181:ptz:view、写 gb28181:ptz:control。
			dmgmt.GET("/channel/:id/video-params", deviceMgmtController.GetChannelVideoParams)
			dmgmt.POST("/channel/:id/video-params", deviceMgmtController.ApplyChannelVideoParams)
			// 配置家族(GB/T 28181 A.2.1.12/15/16/17/19/23 等):读走 ConfigDownload,写走 DeviceConfig。
			// ⛔ 与 video-params 是**两条独立链路**(各有一张落库表、各有对账粒度),所以路径也分开:
			// 把它们合成一条会让"视频参数按码流分行"与"其余按类型整块"两种粒度互相污染。
			// 权限分档与 video-params 一致:读 gb28181:ptz:view、写 gb28181:ptz:control。
			dmgmt.GET("/channel/:id/device-configs", deviceMgmtController.GetChannelDeviceConfigs)
			dmgmt.POST("/channel/:id/device-configs", deviceMgmtController.ApplyChannelDeviceConfigs)
			dmgmt.POST("/channel/:id/device-control", deviceMgmtController.ControlDevice)
			dmgmt.POST(gbcontrollers.TalkCreateRoute, func(c *gin.Context) { talkController.Load().Create(c) })
			dmgmt.GET("/channel/:id/talk-sessions/:sessionId", func(c *gin.Context) { talkController.Load().Get(c) })
			dmgmt.DELETE("/channel/:id/talk-sessions/:sessionId", func(c *gin.Context) { talkController.Load().Delete(c) })
			// 上行入口:浏览器把 WHIP 发布请求发给平台,由平台转发到媒体节点。
			dmgmt.POST(gbcontrollers.TalkUplinkRoute, func(c *gin.Context) { talkController.Load().Uplink(c) })
			dmgmt.POST("/channel/:id/ptz", deviceMgmtController.ControlPTZ)
			dmgmt.POST("/channel/:id/ptz/precise", deviceMgmtController.ControlPTZPrecise)
			dmgmt.POST("/channel/:id/ptz/extended", deviceMgmtController.ControlPTZExtended)
			dmgmt.POST("/channel/:id/ptz/presets", deviceMgmtController.CreatePTZPreset)
			dmgmt.POST("/channel/:id/ptz/presets/:presetId/call", deviceMgmtController.CallPTZPreset)
			dmgmt.DELETE("/channel/:id/ptz/presets/:presetId", deviceMgmtController.DeletePTZPreset)
			dmgmt.POST("/channel/:id/ptz/cruise", deviceMgmtController.ControlPTZCruise)
			dmgmt.POST("/channel/:id/ptz/cruise/tracks", deviceMgmtController.CreateCruiseTrack)
			// 雨刷(GB/T 28181 A.3.7 表 A.11:`8CH` 开 / `8DH` 关,字节5 = 辅助开关编号)。
			// ⛔ 独立路由,**不是** `/ptz/extended` 的一个 action:标准在这一节只命名了
			//    「取值为'1'表示雨刷控制」,把"只允许编号 1"钉在路由+控制器上;
			//    `/ptz/extended` 继续拒绝通用 `aux_on`/`aux_off`,那条约束有测试锁着。
			// 权限跟随 gb28181:ptz:control(雨刷与变倍/聚焦/光圈同属镜头/云台立即动作),
			// 不另开权限码 —— 新码不会被既有权角色自动授予,会造成"按钮点了没反应"。
			dmgmt.POST("/channel/:id/ptz/wiper", deviceMgmtController.ControlPTZWiper)
			dmgmt.GET("/channel/:id/ptz/home-position", deviceMgmtController.GetPTZHomePosition)
			dmgmt.PATCH("/channel/:id/ptz/home-position", deviceMgmtController.UpdatePTZHomePosition)
			dmgmt.GET("/channel/:id/ptz/presets", deviceMgmtController.ListPTZPresets)
			dmgmt.GET("/channel/:id/ptz/precise-status", deviceMgmtController.GetPTZState)
			dmgmt.GET("/channel/:id/ptz/cruise-tracks", deviceMgmtController.ListCruiseTracks)
			dmgmt.GET("/channel/:id/ptz/cruise-tracks/:trackId", deviceMgmtController.GetCruiseTrack)
			dmgmt.GET("/channel/:id/ptz/operations/:operationId", deviceMgmtController.GetPTZOperation)
			dmgmt.PATCH("/channel/:id/stream-transport", deviceMgmtController.UpdateChannelStreamTransport)
			// 删除(单/批,硬 cascade — 用户主动删)
			dmgmt.DELETE("/device/:id", deviceMgmtController.DeleteDevice)
			dmgmt.POST("/device/batch-delete", deviceMgmtController.BatchDeleteDevices)
			dmgmt.DELETE("/channel/:id", deviceMgmtController.DeleteChannel)
			dmgmt.POST("/channel/batch-delete", deviceMgmtController.BatchDeleteChannels)
			// 手动 Catalog 刷新(bootstrap 未装配 CatalogTrigger 时,handler 内部返 503)
			dmgmt.POST("/device/:id/catalog/refresh", deviceMgmtController.RefreshDeviceCatalog)
			dmgmt.GET("/device/:id/catalog/refresh/:operationId", deviceMgmtController.GetDeviceCatalogRefreshProgress)
			dmgmt.GET("/device/:id/sip-trace-capture", func(c *gin.Context) { currentTraceController().ActiveCapture(c) })
			dmgmt.POST("/device/:id/sip-trace-captures", func(c *gin.Context) { currentTraceController().StartCapture(c) })
			// B3 map:地图视图
			dmgmt.GET("/map/markers", mapController.Markers)
			dmgmt.GET("/map/clusters", mapController.Clusters)
			dmgmt.GET("/map/no-coord-count", mapController.NoCoordCount)
			// 地图视角左栏的「可定位通道树」：只列有坐标的通道，按设备分组。
			// ⛔ 它和 markers 共用同一套过滤参数（q/status/directoryView/directoryKey），
			//   但**不吃视野框** —— 树是全局索引，不能跟着拖动地图变化。
			dmgmt.GET("/map/channel-tree", mapController.ChannelTree)
			// 轨迹:只有会发 MobilePosition 的移动设备(执法仪/车载)有数据,固定枪机恒空。
			// 与 markers 同一条数据权限闸门(控制器内按 gb_channel 的归属做可见性校验)。
			dmgmt.GET("/map/trajectory", mapController.Trajectory)
			// 默认中心点:读=所有人(地图视图初始化要用)、写=管理员。
			// 同路径按方法分档，与 target-track / video-params 的做法一致。
			dmgmt.GET("/map/center", mapController.GetCenter)
			dmgmt.PUT("/map/center", mapController.SetCenter)
		}
	}
}

// RegisterContentRoutes must be called before the global request-timeout and
// operation-log middleware. Capability verification is performed by the
// controller on every request; JWT and query-logging middleware are omitted.
func RegisterContentRoutes(engine *gin.Engine) {
	engine.GET("/api/public/video-share/viewers/:viewerToken/live.flv", func(c *gin.Context) { publicVideoShareController.Load().ServeHTTPFLV(c) })
	engine.GET("/api/public/video-share/viewers/:viewerToken/hls/index.m3u8", func(c *gin.Context) { publicVideoShareController.Load().ServeHLS(c) })
	engine.GET("/api/public/video-share/viewers/:viewerToken/hls/:resourceID", func(c *gin.Context) { publicVideoShareController.Load().ServeHLS(c) })
	engine.POST("/api/gb28181/cascade-snapshots/uploads/*token", serveCascadeSnapshotUpload)
	engine.PUT("/api/gb28181/cascade-snapshots/uploads/*token", serveCascadeSnapshotUpload)
	// ⛔ 上传路由必须**同时**吃下三种形状，否则真机的报文连路由都进不去：
	//   ① `POST …/uploads/<token>/`（尾斜杠）—— 海康实测就是这条，且路径到 token 就结束，
	//      **没有文件名段**，文件名只在 multipart 部件头里（2026-09-20 真机抓包）；
	//   ② `POST …/uploads/<token>`（无尾斜杠）；
	//   ③ `PUT …/uploads/<token>/<filename>`（旧形态：裸 JPEG + 路径文件名，保留兼容）。
	// ⛔ ①/② 不能用 `:token` 注册了指望 gin 的 `RedirectTrailingSlash` 去 307 兜：
	//    307 要设备跟着重发，而设备不跟随 —— 实测表现是纯文本 `404 page not found`。
	//    所以这里用 catch-all，把"尾斜杠 / 文件名"都作为同一个 token 参数交给控制器解析。
	engine.POST("/api/gb28181/device-snapshots/uploads/*token", deviceMgmtController.UploadDeviceSnapshot)
	engine.PUT("/api/gb28181/device-snapshots/uploads/:token/:filename", deviceMgmtController.UploadDeviceSnapshot)
	engine.GET("/api/gb28181/device-snapshots/uploads/:token/:filename", deviceMgmtController.DeviceSnapshotContent)
	engine.GET("/api/gb28181/cloud-recordings/downloads/:taskId/content", func(c *gin.Context) {
		currentCloudRecordingCatalogController().DownloadContent(c)
	})
	engine.GET("/api/gb28181/cloud-recordings/content/:id", func(c *gin.Context) {
		currentCloudRecordingCatalogController().Content(c)
	})
	// 录像缓存的文件下载：一次性票据（HttpOnly cookie）就是鉴权凭证，免 JWT。
	// ⛔ 与上面云录像那条同理：带 JWT 的入口只负责"签发凭据"，
	// 真正下文件的这条必须在裸 engine 上 —— 浏览器自己的下载请求带不了头。
	engine.GET("/api/gb28181/record-cache/downloads/:downloadId/content", func(c *gin.Context) {
		gbcontrollers.RecordCacheRuntime().DownloadContent(c)
	})
	// 按分片下载：序号在**路径**里，于是票据 cookie 的 Path 也就限定到那一段
	// （放进 query 的话，同一张凭据能被改成任意序号重放）。
	engine.GET("/api/gb28181/record-cache/downloads/:downloadId/segments/:index/content", func(c *gin.Context) {
		gbcontrollers.RecordCacheRuntime().DownloadSegmentContent(c)
	})
	// 固件下载:凭一次性 token 兑换文件内容(token 本身是鉴权凭证,免 JWT)
	// ⛔ 路径取自 firmware.DownloadRoutePath —— 与生成下载链接的那一端同一个常量,
	//   避免"两边各写一份字符串、悄悄写歪"导致点了下载就404(历史上就这么坏过)。
	engine.GET(gbfirmware.DownloadRoutePath+":token", func(c *gin.Context) { firmwareRepositoryController.Download(c) })
}

func setupRoute(fn func(*gbcontrollers.SetupController, *gin.Context)) gin.HandlerFunc {
	return func(c *gin.Context) {
		if setupController == nil {
			c.JSON(503, gin.H{"code": 503, "msg": "SIP 配置服务尚未装配"})
			return
		}
		fn(setupController, c)
	}
}

// zlmNodeRoute 包裹 handler,未注入时返 503(单节点过渡期 / 配置禁用容错)
func zlmNodeRoute(fn func(*gbcontrollers.ZLMNodeController, *gin.Context)) gin.HandlerFunc {
	return func(c *gin.Context) {
		if zlmNodeController == nil {
			c.JSON(503, gin.H{"code": 503, "msg": "ZLM 节点服务尚未装配"})
			return
		}
		fn(zlmNodeController, c)
	}
}

// zlmConfigRoute 同上
func zlmConfigRoute(fn func(*gbcontrollers.ZLMConfigController, *gin.Context)) gin.HandlerFunc {
	return func(c *gin.Context) {
		if zlmConfigController == nil {
			c.JSON(503, gin.H{"code": 503, "msg": "ZLM 配置服务尚未装配"})
			return
		}
		fn(zlmConfigController, c)
	}
}

// zlmSchedulerRoute 同上(M3 T3.3)
func zlmSchedulerRoute(fn func(*gbcontrollers.ZLMSchedulerController, *gin.Context)) gin.HandlerFunc {
	return func(c *gin.Context) {
		if zlmSchedulerController == nil {
			c.JSON(503, gin.H{"code": 503, "msg": "ZLM Scheduler controller 尚未装配"})
			return
		}
		fn(zlmSchedulerController, c)
	}
}

// registerZLMManagementRoutes registers only the new typed management
// surface. Existing nodes/config/restart/scheduler handlers remain the
// compatibility truth and are intentionally not duplicated here.
func registerZLMManagementRoutes(zlm *gin.RouterGroup) {
	zlm.GET("/overview", func(c *gin.Context) { currentZLMManagementController().Overview(c) })
	zlm.GET("/streams", func(c *gin.Context) { currentZLMManagementController().StreamList(c) })
	zlm.GET("/nodes/:id/runtime", func(c *gin.Context) { currentZLMManagementController().Runtime(c) })
	zlm.GET("/nodes/:id/streams", func(c *gin.Context) { currentZLMManagementController().NodeStreams(c) })
	zlm.GET("/nodes/:id/streams/detail", func(c *gin.Context) { currentZLMManagementController().StreamDetail(c) })
	zlm.GET("/nodes/:id/streams/viewers", func(c *gin.Context) { currentZLMManagementController().StreamViewers(c) })
	zlm.POST("/nodes/:id/streams/playback-grant", func(c *gin.Context) { currentZLMManagementController().PreviewGrant(c) })
	zlm.GET("/nodes/:id/streams/snapshot", func(c *gin.Context) { currentZLMManagementController().Snapshot(c) })
	zlm.POST("/nodes/:id/streams/close/preflight", func(c *gin.Context) { currentZLMManagementController().PreflightCloseStream(c) })
	zlm.POST("/nodes/:id/streams/close", func(c *gin.Context) { currentZLMManagementController().CloseStream(c) })
	zlm.POST("/nodes/:id/streams/force-close", func(c *gin.Context) { currentZLMManagementController().ForceCloseStream(c) })
	zlm.POST("/nodes/:id/streams/close/batch/preflight", func(c *gin.Context) { currentZLMManagementController().PreflightCloseStreams(c) })
	zlm.POST("/nodes/:id/streams/close/batch", func(c *gin.Context) { currentZLMManagementController().CloseStreams(c) })

	zlm.GET("/sessions/network", func(c *gin.Context) { currentZLMManagementController().AllNetworkSessions(c) })
	zlm.GET("/sessions/viewers", func(c *gin.Context) { currentZLMManagementController().AllSessionViewers(c) })
	zlm.GET("/nodes/:id/sessions/network", func(c *gin.Context) { currentZLMManagementController().NetworkSessions(c) })
	zlm.GET("/nodes/:id/sessions/viewers", func(c *gin.Context) { currentZLMManagementController().SessionViewers(c) })
	zlm.POST("/nodes/:id/sessions/kick", func(c *gin.Context) { currentZLMManagementController().KickSession(c) })

	// 接入管理：跨节点的拉流代理配置（与上面的 ZLM 资源浏览器是两套语义）。
	zlm.GET("/pull-proxies", func(c *gin.Context) { currentZLMManagementController().PullProxyConfigs(c) })
	zlm.POST("/pull-proxies", func(c *gin.Context) { currentZLMManagementController().CreatePullProxyConfig(c) })
	zlm.PUT("/pull-proxies/:id", func(c *gin.Context) { currentZLMManagementController().UpdatePullProxyConfig(c) })
	zlm.POST("/pull-proxies/:id/enabled", func(c *gin.Context) { currentZLMManagementController().SetPullProxyEnabled(c) })
	// 停止只清运行态（断开所有观看者），配置保留；start 供停止后点播放时重新拉起。
	zlm.POST("/pull-proxies/:id/stop", func(c *gin.Context) { currentZLMManagementController().StopPullProxyStream(c) })
	zlm.POST("/pull-proxies/:id/start", func(c *gin.Context) { currentZLMManagementController().StartPullProxyStream(c) })
	zlm.DELETE("/pull-proxies/:id", func(c *gin.Context) { currentZLMManagementController().DeletePullProxyConfig(c) })

	// 推流接入：不创建 ZLM 对象，只登记密钥并下发固定推流地址。
	// 与上面的 pull-proxies 并列，因为两者都是「接入管理」的业务面。
	zlm.GET("/push-ingests", func(c *gin.Context) { currentZLMManagementController().PushIngestConfigs(c) })
	zlm.POST("/push-ingests", func(c *gin.Context) { currentZLMManagementController().CreatePushIngestConfig(c) })
	zlm.PUT("/push-ingests/:id", func(c *gin.Context) { currentZLMManagementController().UpdatePushIngestConfig(c) })
	zlm.POST("/push-ingests/:id/reset", func(c *gin.Context) { currentZLMManagementController().ResetPushIngestSecret(c) })
	// 断开正在推的那一路（不碰配置）；和 pull-proxies 的 stop 一样只在有流时给按钮。
	zlm.POST("/push-ingests/:id/stop", func(c *gin.Context) { currentZLMManagementController().StopPushIngestStream(c) })
	zlm.DELETE("/push-ingests/:id", func(c *gin.Context) { currentZLMManagementController().DeletePushIngestConfig(c) })

	zlm.GET("/nodes/:id/proxies/pull", func(c *gin.Context) { currentZLMManagementController().PullProxies(c) })
	zlm.POST("/nodes/:id/proxies/pull", func(c *gin.Context) { currentZLMManagementController().CreatePullProxy(c) })
	zlm.GET("/nodes/:id/proxies/pull/:key", func(c *gin.Context) { currentZLMManagementController().PullProxy(c) })
	zlm.POST("/nodes/:id/proxies/pull/:key/preflight", func(c *gin.Context) { currentZLMManagementController().PreviewDeletePullProxy(c) })
	zlm.DELETE("/nodes/:id/proxies/pull/:key", func(c *gin.Context) { currentZLMManagementController().DeletePullProxy(c) })
	zlm.GET("/nodes/:id/proxies/push", func(c *gin.Context) { currentZLMManagementController().PushProxies(c) })
	zlm.POST("/nodes/:id/proxies/push", func(c *gin.Context) { currentZLMManagementController().CreatePushProxy(c) })
	zlm.GET("/nodes/:id/proxies/push/:key", func(c *gin.Context) { currentZLMManagementController().PushProxy(c) })
	zlm.POST("/nodes/:id/proxies/push/:key/preflight", func(c *gin.Context) { currentZLMManagementController().PreviewDeletePushProxy(c) })
	zlm.DELETE("/nodes/:id/proxies/push/:key", func(c *gin.Context) { currentZLMManagementController().DeletePushProxy(c) })

	zlm.GET("/nodes/:id/ffmpeg-sources", func(c *gin.Context) { currentZLMManagementController().FFmpegSources(c) })
	zlm.POST("/nodes/:id/ffmpeg-sources", func(c *gin.Context) { currentZLMManagementController().CreateFFmpegSource(c) })
	zlm.POST("/nodes/:id/ffmpeg-sources/:key/preflight", func(c *gin.Context) { currentZLMManagementController().PreflightDeleteFFmpegSource(c) })
	zlm.DELETE("/nodes/:id/ffmpeg-sources/:key", func(c *gin.Context) { currentZLMManagementController().DeleteFFmpegSource(c) })

	zlm.GET("/nodes/:id/rtp-servers", func(c *gin.Context) { currentZLMManagementController().RTPServers(c) })
	zlm.POST("/nodes/:id/rtp-servers", func(c *gin.Context) { currentZLMManagementController().CreateRTPServer(c) })
	zlm.POST("/nodes/:id/rtp-servers/close/preflight", func(c *gin.Context) { currentZLMManagementController().PreflightCloseRTPServer(c) })
	zlm.POST("/nodes/:id/rtp-servers/close", func(c *gin.Context) { currentZLMManagementController().CloseRTPServer(c) })
	zlm.POST("/nodes/:id/rtp-servers/force-close", func(c *gin.Context) { currentZLMManagementController().ForceCloseRTPServer(c) })

	zlm.GET("/nodes/:id/recordings/runtime/status", func(c *gin.Context) { currentZLMManagementController().RecordingStatus(c) })
	zlm.POST("/nodes/:id/recordings/runtime/start/preflight", func(c *gin.Context) { currentZLMManagementController().PreflightRecording(c) })
	zlm.POST("/nodes/:id/recordings/runtime/start", func(c *gin.Context) { currentZLMManagementController().StartRecording(c) })
	zlm.POST("/nodes/:id/recordings/runtime/stop/preflight", func(c *gin.Context) { currentZLMManagementController().PreflightStopRecording(c) })
	zlm.POST("/nodes/:id/recordings/runtime/stop", func(c *gin.Context) { currentZLMManagementController().StopRecording(c) })
	zlm.POST("/nodes/:id/recordings/runtime/force-stop/preflight", func(c *gin.Context) { currentZLMManagementController().PreflightForceStopRecording(c) })
	zlm.POST("/nodes/:id/recordings/runtime/force-stop", func(c *gin.Context) { currentZLMManagementController().ForceStopRecording(c) })
}

func cascadeRoute(fn func(*gbcascadecontroller.ManagementController, *gin.Context)) gin.HandlerFunc {
	return func(c *gin.Context) {
		if cascadeManagementController == nil {
			c.JSON(503, gin.H{"code": 503, "msg": "国标级联服务尚未装配"})
			return
		}
		fn(cascadeManagementController, c)
	}
}

// RegisterHookRoutes 注册 ZLMediaKit Hook 回调端点到 engine 根(无 /api 前缀)。
// ZLM 以 POST JSON 回调,路径 /index/hook/*；每个事件使用节点专属、事件专属能力凭证。
func RegisterHookRoutes(engine *gin.Engine) {
	hook := engine.Group("/index/hook")
	{
		hook.POST("/on_server_started", hookAuthenticator.Middleware(playauth.HookOnServerStarted, gbhandler.HookRejectNotification), hookController.OnServerStarted)
		hook.POST("/on_server_keepalive", hookAuthenticator.Middleware(playauth.HookOnServerKeepalive, gbhandler.HookRejectNotification), hookController.OnServerKeepalive)
		hook.POST("/on_stream_changed", hookAuthenticator.Middleware(playauth.HookOnStreamChanged, gbhandler.HookRejectNotification), hookController.OnStreamChanged)
		hook.POST("/on_stream_none_reader", hookAuthenticator.Middleware(playauth.HookOnStreamNoneReader, gbhandler.HookRejectNoneReader), hookController.OnStreamNoneReader)
		hook.POST("/on_rtp_server_timeout", hookAuthenticator.Middleware(playauth.HookOnRTPServerTimeout, gbhandler.HookRejectNotification), hookController.OnRtpServerTimeout)
		hook.POST("/on_publish", hookAuthenticator.Middleware(playauth.HookOnPublish, gbhandler.HookRejectAdmission), hookController.OnPublish)
		hook.POST("/on_play", hookAuthenticator.Middleware(playauth.HookOnPlay, gbhandler.HookRejectAdmission), hookController.OnPlay)
		hook.POST("/on_flow_report", hookAuthenticator.Middleware(playauth.HookOnFlowReport, gbhandler.HookRejectNotification), hookController.OnFlowReport)
		hook.POST("/on_stream_not_found", hookAuthenticator.Middleware(playauth.HookOnStreamNotFound, gbhandler.HookRejectAdmission), hookController.OnStreamNotFound)
		hook.POST("/on_record_mp4", hookAuthenticator.Middleware(playauth.HookOnRecordMP4, gbhandler.HookRejectNotification), hookController.OnRecordMP4)
	}
}

// RegisterPublicRoutes 注册免鉴权的 GB28181 端点到 /api 下的 public 组.
//
// Gin 的中间件按**组**挂载而非路径前缀匹配 —— public 与 protected 同为
// api.Group("") 的子组,所以这里既能保留 /api/gb28181/... 路径,又不经过
// JWT / Casbin.设备端没有登录态,一次性 token 是唯一凭据.
func RegisterPublicRoutes(public *gin.RouterGroup) {
	public.POST("/gb28181/sip/qr/exchange", func(c *gin.Context) { qrController.Exchange(c) })
	public.POST("/public/video-share/resolve", gbcontrollers.PublicVideoShareAdmission(), func(c *gin.Context) { publicVideoShareController.Load().Resolve(c) })
	public.POST("/public/video-share/viewers", gbcontrollers.PublicVideoShareAdmission(), func(c *gin.Context) { publicVideoShareController.Load().CreateViewer(c) })
	public.POST("/public/video-share/viewers/status", func(c *gin.Context) { publicVideoShareController.Load().ViewerStatus(c) })
	public.DELETE("/public/video-share/viewers/:viewerToken", func(c *gin.Context) { publicVideoShareController.Load().CloseViewer(c) })
}

// RegisterQRLandingRoute 注册扫码引导页到 engine 根(无 /api 前缀,无鉴权).
//
// 二维码把 token 放在 fragment(#t=...),fragment 不会发给服务端,所以通用扫码
// App 打开这个 URL 只会看到一句引导文案,既不会消费 token 也拿不到密码.
func RegisterQRLandingRoute(engine *gin.Engine) {
	engine.GET("/gb28181/qr", func(c *gin.Context) { qrController.Landing(c) })
}
