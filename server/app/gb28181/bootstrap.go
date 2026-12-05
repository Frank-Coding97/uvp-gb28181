package gb28181

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"uvplatform.com/uvp-gb28181/app/gb28181/catalog"
	"uvplatform.com/uvp-gb28181/app/gb28181/civilcode"
	gbconfig "uvplatform.com/uvp-gb28181/app/gb28181/config"
	gbcontrollers "uvplatform.com/uvp-gb28181/app/gb28181/controllers"
	gbdashboard "uvplatform.com/uvp-gb28181/app/gb28181/dashboard"
	"uvplatform.com/uvp-gb28181/app/gb28181/device"
	"uvplatform.com/uvp-gb28181/app/gb28181/devicecapture"
	"uvplatform.com/uvp-gb28181/app/gb28181/firmware"
	gbhandler "uvplatform.com/uvp-gb28181/app/gb28181/handler"
	"uvplatform.com/uvp-gb28181/app/gb28181/metrics"
	gbmodels "uvplatform.com/uvp-gb28181/app/gb28181/models"
	"uvplatform.com/uvp-gb28181/app/gb28181/play"
	"uvplatform.com/uvp-gb28181/app/gb28181/play/reconciler"
	"uvplatform.com/uvp-gb28181/app/gb28181/playauth"
	gbplayback "uvplatform.com/uvp-gb28181/app/gb28181/playback"
	"uvplatform.com/uvp-gb28181/app/gb28181/ptz"
	"uvplatform.com/uvp-gb28181/app/gb28181/recordcache"
	gbrecording "uvplatform.com/uvp-gb28181/app/gb28181/recording"
	"uvplatform.com/uvp-gb28181/app/gb28181/recordingplan"
	"uvplatform.com/uvp-gb28181/app/gb28181/recordquery"
	gbroutes "uvplatform.com/uvp-gb28181/app/gb28181/routes"
	gbsecurity "uvplatform.com/uvp-gb28181/app/gb28181/security"
	gbsetup "uvplatform.com/uvp-gb28181/app/gb28181/setup"
	gbsip "uvplatform.com/uvp-gb28181/app/gb28181/sip"
	"uvplatform.com/uvp-gb28181/app/gb28181/snapshot"
	"uvplatform.com/uvp-gb28181/app/gb28181/stream"
	"uvplatform.com/uvp-gb28181/app/gb28181/streammonitor"
	"uvplatform.com/uvp-gb28181/app/gb28181/streamprobe"
	"uvplatform.com/uvp-gb28181/app/gb28181/subscribe"
	gbtalk "uvplatform.com/uvp-gb28181/app/gb28181/talk"
	gbtrace "uvplatform.com/uvp-gb28181/app/gb28181/trace"
	"uvplatform.com/uvp-gb28181/app/gb28181/trace/diagnosis"
	"uvplatform.com/uvp-gb28181/app/gb28181/traffic"
	"uvplatform.com/uvp-gb28181/app/gb28181/uac"
	"uvplatform.com/uvp-gb28181/app/gb28181/upgrade"
	"uvplatform.com/uvp-gb28181/app/gb28181/videoshare"
	gbzlm "uvplatform.com/uvp-gb28181/app/gb28181/zlm"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/heartbeat"
	gbzlmmanagement "uvplatform.com/uvp-gb28181/app/gb28181/zlm/management"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/node"
	gbzlmprobe "uvplatform.com/uvp-gb28181/app/gb28181/zlm/probe"
	gbzlmrepo "uvplatform.com/uvp-gb28181/app/gb28181/zlm/repo"
	gbzlmsched "uvplatform.com/uvp-gb28181/app/gb28181/zlm/scheduler"
	gbzlmsvc "uvplatform.com/uvp-gb28181/app/gb28181/zlm/service"
	"uvplatform.com/uvp-gb28181/app/global/app"
	"uvplatform.com/uvp-gb28181/app/logcleanup"
	openapiadapters "uvplatform.com/uvp-gb28181/app/openapi/adapters"
	openapidevicesessions "uvplatform.com/uvp-gb28181/app/openapi/device_sessions"
	openapideviceconfig "uvplatform.com/uvp-gb28181/app/openapi/deviceconfig"
	openapideviceupgrade "uvplatform.com/uvp-gb28181/app/openapi/deviceupgrade"
	openapiplay "uvplatform.com/uvp-gb28181/app/openapi/play"
	"uvplatform.com/uvp-gb28181/app/openapi/processauthority"
	openapiptz "uvplatform.com/uvp-gb28181/app/openapi/ptz"
	openapirecording "uvplatform.com/uvp-gb28181/app/openapi/recording"
	openapivoice "uvplatform.com/uvp-gb28181/app/openapi/voice"
	"uvplatform.com/uvp-gb28181/app/scheduler/executors"
	"uvplatform.com/uvp-gb28181/app/utils/asyncgroup"
	"uvplatform.com/uvp-gb28181/app/utils/cachehelper"
	"uvplatform.com/uvp-gb28181/app/utils/datascope"
	"uvplatform.com/uvp-gb28181/app/utils/logging"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"gorm.io/gorm"
)

// schedulerPickerAdapter 把 scheduler.Manager 适配为 play.NodePicker(避免反向依赖 play 包)
type schedulerPickerAdapter struct {
	m *gbzlmsched.Manager
}

func (a schedulerPickerAdapter) Pick(ctx context.Context, inv play.PickContext) (*node.Node, error) {
	return a.m.Pick(ctx, gbzlmsched.InviteContext{
		DeviceID:        inv.DeviceID,
		ChannelID:       inv.ChannelID,
		StreamID:        inv.StreamID,
		PreferredNodeID: inv.PreferredNodeID,
	})
}

// schedulerLogRepoAdapter 把 repo.GormSchedulerLogRepo 适配为 scheduler.SchedulerLogRepo
//
// 两边各自定义同构 struct 避免 repo → scheduler 反向依赖,这里手工字段映射。
type schedulerLogRepoAdapter struct {
	inner *gbzlmrepo.GormSchedulerLogRepo
}

var _ gbzlmsched.SchedulerLogRepo = schedulerLogRepoAdapter{}
var _ gbzlmsched.SchedulerLogFilteredRepo = schedulerLogRepoAdapter{}

func (a schedulerLogRepoAdapter) Insert(ctx context.Context, l gbzlmsched.SchedulerLog) error {
	return a.inner.Insert(ctx, gbzlmrepo.SchedulerLogRow{
		ID:           l.ID,
		HappenedAt:   l.HappenedAt,
		Algorithm:    l.Algorithm,
		NodeID:       l.NodeID,
		NodeName:     l.NodeName,
		StreamID:     l.StreamID,
		DeviceID:     l.DeviceID,
		ChannelID:    l.ChannelID,
		ErrorMessage: l.ErrorMessage,
	})
}

func (a schedulerLogRepoAdapter) List(ctx context.Context, limit int) ([]gbzlmsched.SchedulerLog, error) {
	rows, err := a.inner.List(ctx, limit)
	if err != nil {
		return nil, err
	}
	return schedulerLogRowsToDomain(rows), nil
}

// ListFiltered keeps the production adapter on the repository's typed,
// parameterized query path. Without this optional method LogService falls
// back to List(1000), which can silently miss older matching rows.
func (a schedulerLogRepoAdapter) ListFiltered(ctx context.Context, filter gbzlmsched.SchedulerLogFilter) ([]gbzlmsched.SchedulerLog, error) {
	rows, err := a.inner.ListFiltered(ctx, schedulerLogFilterToRepo(filter))
	if err != nil {
		return nil, err
	}
	return schedulerLogRowsToDomain(rows), nil
}

func schedulerLogRowsToDomain(rows []gbzlmrepo.SchedulerLogRow) []gbzlmsched.SchedulerLog {
	out := make([]gbzlmsched.SchedulerLog, 0, len(rows))
	for _, r := range rows {
		out = append(out, gbzlmsched.SchedulerLog{
			ID:           r.ID,
			HappenedAt:   r.HappenedAt,
			Algorithm:    r.Algorithm,
			NodeID:       r.NodeID,
			NodeName:     r.NodeName,
			StreamID:     r.StreamID,
			DeviceID:     r.DeviceID,
			ChannelID:    r.ChannelID,
			ErrorMessage: r.ErrorMessage,
		})
	}
	return out
}

func schedulerLogFilterToRepo(filter gbzlmsched.SchedulerLogFilter) gbzlmrepo.SchedulerLogFilter {
	algorithm := filter.Algorithm
	if algorithm == "" {
		algorithm = filter.Policy
	}
	return gbzlmrepo.SchedulerLogFilter{
		From:      filter.From,
		To:        filter.To,
		NodeID:    filter.NodeID,
		Algorithm: algorithm,
		Policy:    filter.Policy,
		Result:    string(filter.Result),
		StreamID:  filter.StreamID,
		Limit:     filter.Limit,
	}
}

func (a schedulerLogRepoAdapter) PruneOlderThan(ctx context.Context, t time.Time) (int64, error) {
	return a.inner.PruneOlderThan(ctx, t)
}

type sipRuntimeServer interface {
	SetRecorder(metrics.Recorder)
	SetErrorHandler(func(error))
	SetPTZMessageProcessor(gbhandler.PTZMessageProcessor)
	SetRecordInfoSink(gbhandler.RecordInfoSink)
	SetSnapshotSink(gbhandler.SnapshotSink)
	SetPlaybackEndSink(gbhandler.PlaybackEndSink)
	SetSubscriptionWaker(gbhandler.SubscriptionWaker)
	SetSubscriptionNotifier(gbhandler.SubscriptionNotifier)
	SetAlarmMessageProcessor(gbhandler.AlarmMessageProcessor)
	Start() error
	UAC() *uac.UAC
	Shutdown(context.Context) error
}

func diagnosisSinkForServer(server sipRuntimeServer) diagnosis.DiagnosticSink {
	provider, ok := server.(interface{ TraceRuntime() gbtrace.Runtime })
	if !ok {
		return diagnosis.NoopSink{}
	}
	return gbtrace.DiagnosisSinkFromRuntime(provider.TraceRuntime())
}

var playbackService *gbplayback.Service
var playbackRegistry *gbplayback.Registry
var deviceCaptureRegistry *devicecapture.Registry

func SetPlaybackService(service *gbplayback.Service, snapshots gbcontrollers.PlaybackSnapshotResolver) {
	playbackService = service
	if service == nil {
		gbroutes.SetDeviceMgmtPlaybackRuntime(nil, nil)
		gbroutes.SetPlaybackMediaSink(nil)
		if sipServer != nil {
			sipServer.SetPlaybackEndSink(nil)
			if u := sipServer.UAC(); u != nil {
				u.SetPlaybackEndHook(nil)
			}
		}
		return
	}
	gbroutes.SetDeviceMgmtPlaybackRuntime(service, snapshots)
	gbroutes.SetPlaybackMediaSink(service)
	if sipServer != nil {
		sipServer.SetPlaybackEndSink(service)
		if u := sipServer.UAC(); u != nil {
			u.SetPlaybackEndHook(func(ctx context.Context, metadata uac.PlaybackDialogMetadata, reason string) error {
				return service.OnPlaybackMediaEnded(ctx, metadata.CallID, metadata.DeviceID, reason)
			})
		}
	}
}

type sipRuntimeFactory func(gbconfig.Config) (sipRuntimeServer, error)

// sipServer 持有全局 SIP 服务实例,供优雅关闭引用
var sipServer sipRuntimeServer
var sipLifecycleMu sync.Mutex

var securityRuntime *gbsecurity.Runtime

// SecurityRuntime exposes the live SIP security composition for diagnostics.
func SecurityRuntime() *gbsecurity.Runtime { return securityRuntime }

var sipRuntimeStatus = gbsetup.NewRuntimeStatus()

// SIPRuntimeStatus exposes the current SIP runtime state to setup controllers.
func SIPRuntimeStatus() *gbsetup.RuntimeStatus { return sipRuntimeStatus }

// subscriptionService and subscriptionScheduler share the SIP UAC lifecycle.
var subscriptionService *subscribe.Service
var subscriptionScheduler *subscribe.Scheduler
var ptzService *ptz.Service
var ptzScheduler ptzSchedulerLifecycle
var firmwareUpgradeService *upgrade.Service
var firmwareRepoService *firmware.RepositoryService
var firmwareTokenService *firmware.DownloadTokenService
var recordQueryService *recordquery.Service
var recordQueryMetrics *recordquery.Metrics
var playbackMetrics *gbplayback.Metrics
var positionHistoryPruneCancel context.CancelFunc
var streamProbeWorkerCancel context.CancelFunc

type ptzSchedulerLifecycle interface {
	Start(context.Context)
	Stop()
}

// offlineScanner 离线扫描器
var offlineScanner *device.OfflineScanner

// zlmClient 全局 ZLM 客户端(deprecated M3 TF.2 删,M1 单节点过渡期保留)
var zlmClient *gbzlm.Client

// zlmRegistry 节点注册表(M1 新增)
var zlmRegistry *node.Registry
var zlmServerConfigCache *gbzlm.ServerConfigCache

// zlmScheduler M2 新增,持有当前激活的调度算法(roundrobin / M3 weighted / leastload)
// SIP play 改造(T2.4)从这里取节点。装配失败则为 nil,调用方自己降级。
var zlmScheduler *gbzlmsched.Manager

// zlmLocationMap M2.4 新增,streamID → nodeID 索引(给多节点 play/service + hook 端点用)
var zlmLocationMap *stream.LocationMap

// playSvc 全局点播 service(routes 用 GetPlayService 取)
var playSvc *play.Service

// playAuthMetrics records fixed-outcome authorization counters in memory.
var playAuthMetrics *playauth.Metrics

// playSessions 全局点播会话管理(让 hook 端点 on_stream_none_reader/on_rtp_server_timeout 也能查到)
var playSessions = uac.NewSessionManager()

// metricsAgg 全局指标聚合器(供 controllers/dashboard 暴露,供 SIP 路径埋点)
var metricsAgg *metrics.Aggregator
var metricsRecorder metrics.Recorder
var metricsPersistCancel context.CancelFunc
var dashboardRetentionCancel context.CancelFunc
var playLifecycleStore *gbdashboard.PlayLifecycleStore
var playLifecycleRecorder *play.AsyncLifecycleRecorder

// metricsCleanupStop 控制 TTL 清理 goroutine 退出
var metricsCleanupStop chan struct{}

// heartbeatCancel 控制 Watcher goroutine 退出(M2 新增)
var heartbeatCancel context.CancelFunc
var trafficCancel context.CancelFunc
var trafficResolver *traffic.AttributionResolver
var trafficRealtime *traffic.RealtimeStore

// playReconciler 兜底对账 goroutine(通道播放状态显示 T7 新增)
var playReconciler *reconciler.Reconciler

var recordingSvc *gbrecording.Service
var recordingRepo *gbrecording.GormRepo
var recordingReconciler *gbrecording.Reconciler
var recordingCatalogScheduler *gbrecording.CatalogReconcileScheduler
var recordingCatalogService *gbrecording.CatalogService
var recordingPlanEngine *recordingplan.Engine
var recordingPlanLeases *play.SourceLeaseRegistry
var recordCacheLeases *play.SourceLeaseRegistry
var videoShareLeases *play.SourceLeaseRegistry
var videoShareService *videoshare.Service
var videoShareExpiryCancel context.CancelFunc
var videoShareExpiryDone <-chan struct{}
var talkSvc *gbtalk.Service
var talkRepo *gbtalk.GormRepo
var talkCleanupWorker *gbtalk.CleanupWorker

// zlmSchedulerLog 调度日志服务(T3.3 新增,可为 nil 降级)
var zlmSchedulerLog *gbzlmsched.LogService

// schedulerLogCancel 控制调度日志 worker + prune ticker 退出
var schedulerLogCancel context.CancelFunc

// PlayService 返回点播 service(可能为 nil,gb28181 未启用 / UAC 初始化失败时)
func PlayService() *play.Service { return playSvc }

func PlayAuthorizationMetrics() *playauth.Metrics { return playAuthMetrics }

// SIPTraceRuntimeEnabled reports whether the current SIP transport has trace
// hooks attached. It intentionally does not treat a degraded trace store
// as disabled; storage health is exposed by the trace health API.
func SIPTraceRuntimeEnabled() bool {
	sipLifecycleMu.Lock()
	defer sipLifecycleMu.Unlock()
	traceServer, ok := sipServer.(interface{ TraceRuntime() gbtrace.Runtime })
	return ok && traceServer.TraceRuntime() != nil
}

// MetricsAggregator 返回全局聚合器(controllers/dashboard 用)
func MetricsAggregator() *metrics.Aggregator { return metricsAgg }

// ZLMRegistry 返回全局节点注册表(M1 新增,供 controllers / test 用)
func ZLMRegistry() *node.Registry { return zlmRegistry }

// ZLMScheduler 返回全局调度器 Manager(M2 新增,供 SIP play 改造 / test 用)
// 可能为 nil:DB 不可达或 Switch 全部失败时
func ZLMScheduler() *gbzlmsched.Manager { return zlmScheduler }

func startSIPRuntime(cfg gbconfig.Config, recorder metrics.Recorder, status *gbsetup.RuntimeStatus, factory sipRuntimeFactory) (sipRuntimeServer, error) {
	status.MarkStarting()
	server, err := factory(cfg)
	if err != nil {
		status.MarkFailed(err.Error())
		return server, err // A partially constructed instance still owns resources.
	}
	server.SetRecorder(recorder)
	server.SetErrorHandler(func(err error) {
		status.MarkFailed(err.Error())
	})
	if err := server.Start(); err != nil {
		status.MarkFailed(err.Error())
		return server, err
	}
	status.MarkRunning()
	return server, nil
}

func startControlPlane(cfg gbconfig.Config, authority *processauthority.Authority) bool {
	app.ZapLog.Info("startControlPlane 开始执行", zap.String("event", "bootstrap.start"))
	configureVideoShareManager()
	setupCivilCodeService()
	cascadeCipher, err := loadCascadeCredentialCipher()
	credentialWarningReported := cascadeCredentialWarningNeeded(err, false)
	if credentialWarningReported {
		warnCascadeCredentialKeyUnavailable()
	}
	setupCascadeManagement(nil, cascadeCipher, nil)
	sipReload := func() error { return ReloadSIP(authority) }
	mediaDefaultsReload := func() error { return reloadZLMPlatformMediaDefaults() }
	reload := func() error {
		var reloadErr error
		if err := sipReload(); err != nil {
			reloadErr = errors.Join(reloadErr, err)
		}
		// SIP and media-node runtime are independent consumers of the same
		// persisted wizard row; a transient SIP restart failure must not leave
		// a newly saved Hook/Stream default unapplied.
		if err := mediaDefaultsReload(); err != nil {
			reloadErr = errors.Join(reloadErr, err)
		}
		return reloadErr
	}
	setupController := gbcontrollers.NewSetupController(app.DB(), sipRuntimeStatus, nil, sipReload)
	setupController.SetPlatformMediaDefaultsReloader(mediaDefaultsReload)
	gbroutes.SetSetupController(setupController)
	gbroutes.SetServiceConfigSIPTraceReloader(reload)
	logcleanup.SetSIPReloader(reload)
	gbroutes.SetServiceConfigSIPTraceRuntimeProvider(SIPTraceRuntimeEnabled)
	gbroutes.SetPlatformController(gbcontrollers.NewConfiguredPlatformController(
		app.DB(), sipRuntimeStatus, cfg.Enabled, cfg.SIP.Transport,
	))
	gbroutes.SetQRController(gbcontrollers.NewConfiguredQRController(
		app.DB(), app.Cache, cfg.SIP.Transport,
	))

	// 固件仓库管理
	app.ZapLog.Info("初始化固件仓库控制器", zap.String("event", "bootstrap.firmware_repository"))
	firmwareRepoService = firmware.NewRepositoryService(app.DB())
	firmwareTokenService = firmware.NewDownloadTokenService(app.Cache)
	ctrl := gbcontrollers.NewFirmwareRepositoryController(
		app.DB(),
		firmwareRepoService,
		firmwareTokenService,
		"uploads",
	)
	app.ZapLog.Info("固件仓库控制器已创建", zap.String("event", "bootstrap.firmware_repository_created"), zap.Bool("is_nil", ctrl == nil))
	gbroutes.SetFirmwareRepositoryController(ctrl)

	metricsAgg = metrics.NewAggregator()
	metricsRecorder = metricsAgg
	var persistentDashboard *metrics.PersistentDashboardSnapshot
	if db := app.DB(); db != nil && db.Migrator().HasTable(&gbmodels.GbSipMetricMinute{}) && db.Migrator().HasTable(&gbmodels.GbSipMetricFlush{}) && db.Migrator().HasTable(&gbmodels.GbSipMetricGap{}) {
		persistent := metrics.NewPersistentRecorder(db, metricsAgg)
		persistCtx, cancel := context.WithCancel(context.Background())
		metricsPersistCancel = cancel
		metricsRecorder = persistent
		persistDone := make(chan struct{})
		metricsPersistDone = persistDone
		go func() {
			defer close(persistDone)
			persistent.Run(persistCtx, time.Second)
		}()
		persistentDashboard = metrics.NewPersistentDashboardSnapshot(db, metricsAgg, time.Local)
	}
	metricsCleanupStop = make(chan struct{})
	cleanupDone := make(chan struct{})
	metricsCleanupDone = cleanupDone
	go func() {
		defer close(cleanupDone)
		runMetricsCleanup(metricsAgg, metricsCleanupStop)
	}()
	if persistentDashboard != nil {
		gbroutes.SetMetricsProvider(func() *metrics.Aggregator { return metricsAgg }, persistentDashboard)
	} else {
		gbroutes.SetMetricsProvider(func() *metrics.Aggregator { return metricsAgg })
	}
	if db := app.DB(); db != nil && db.Migrator().HasTable(&gbmodels.GbPlayAttempt{}) {
		gbroutes.SetPlayAttemptStore(gbdashboard.NewPlayAttemptStore(db))
		if db.Migrator().HasTable(&gbmodels.GbPlayLifecycleEvent{}) {
			playLifecycleStore = gbdashboard.NewPlayLifecycleStore(db)
			playLifecycleRecorder = play.NewAsyncLifecycleRecorder(playLifecycleStore, 256)
			gbroutes.SetPlayLifecycleBeginner(playLifecycleStore)
			gbroutes.SetPlayLifecycleQueryStore(playLifecycleStore)
			gbroutes.SetHookLifecycleRecorder(playLifecycleRecorder)
		} else {
			playLifecycleStore = nil
			playLifecycleRecorder = nil
			gbroutes.SetPlayLifecycleBeginner(nil)
			gbroutes.SetPlayLifecycleQueryStore(nil)
			gbroutes.SetHookLifecycleRecorder(nil)
		}
		dashboardRetentionCancel, dashboardRetentionDone = startDashboardRetentionRuntimeTracked(db, 24*time.Hour, func(result gbdashboard.RetentionResult, err error) {
			if err != nil {
				app.ZapLog.Warn("清理仪表盘历史事实失败", zap.String("event", "gb28181.cleanup.dashboard_facts_failed"), zap.Error(err))
				return
			}
			if result.Total() > 0 {
				app.ZapLog.Info("清理过期仪表盘历史事实", zap.String("event", "gb28181.cleanup.dashboard_facts_done"), zap.Int64("deleted", result.Total()))
			}
		})
	} else {
		gbroutes.SetPlayAttemptStore(nil)
		gbroutes.SetPlayLifecycleBeginner(nil)
		gbroutes.SetPlayLifecycleQueryStore(nil)
		gbroutes.SetHookLifecycleRecorder(nil)
		playLifecycleStore = nil
		playLifecycleRecorder = nil
	}
	setupTraceController(cfg, nil)
	setupZLMRegistry(cfg)
	setupTrafficRuntime()
	setupZLMScheduler()
	setupZLMSchedulerLog()
	setupZLMSchedulerController()

	if zlmRegistry != nil {
		adapter := gbzlm.NewServiceAdapter(cfg.Media)
		tuning := gbzlmsvc.MediaTuning{
			HookBaseURL:             cfg.Media.HookBaseURL,
			HookRequireTLS:          cfg.Media.HookRequireTLS,
			HookHost:                cfg.Media.HookHost,
			HookPort:                cfg.Media.HookPort,
			StreamNoneReaderTimeout: cfg.Media.StreamNoneReaderTimeout,
			RTPServerTimeout:        cfg.Media.RTPServerTimeout,
		}
		// gb_sip_config 是引导保存的持久化来源；启动时把平台级媒体地址
		// 注入节点运行时。不存在配置时继续使用 config.yml defaults。
		if row, err := gbsetup.NewSIPConfigRepository(app.DB()).Get(context.Background()); err == nil && row != nil {
			// 留空的媒体地址在这里落成实际地址（局域网跟随选中的网卡；公网的
			// SDP/Stream 跟随公网接入 IP、Hook 走监听网卡）。
			// ⛔ 库里存的仍是空值 —— 换网卡后下次装配自动跟着变，不需要用户回去重填。
			mediaPolicy := gbsetup.SystemMediaAddressPolicy(row.DeploymentMode, row.ListenIP, row.AdvertiseIP)
			tuning.HookIP = firstNonEmpty(row.HookIP, mediaPolicy.HookIP)
			tuning.StreamIP = firstNonEmpty(row.StreamIP, mediaPolicy.StreamIP, cfg.ZLM.EffectivePlaybackHost())
			zlmRegistry.SetPlatformPlaybackHost(tuning.StreamIP)
			// SDP 地址是设备回推RTP 的目标,与播放地址是两个独立旋钮
			// (NAT / 端口映射场景下两者常常不同)。
			zlmRegistry.SetPlatformSDPIP(firstNonEmpty(row.SDPIP, mediaPolicy.SDPIP))
		} else if err != nil {
			app.ZapLog.Debug("读取平台媒体网络默认值失败,沿用 YAML 配置", zap.String("event", "zlm.platform_media_defaults_load_failed"), zap.Error(err))
		}
		nodeSvc := gbzlmsvc.NewNodeService(zlmRegistry, adapter, tuning)
		playbackCompatibility := gbcontrollers.NewPlaybackCompatibility(zlmRegistry)
		nodeSvc.SetPlaybackCompatibility(playbackCompatibility)
		gbroutes.SetServiceConfigPlaybackCompatibility(playbackCompatibility)
		if err := playbackCompatibility.Reconcile(); err != nil {
			app.ZapLog.Error("单端口节点与固定播放地址配置冲突修复失败，请检查配置文件写入权限", zap.Error(err))
		}

		restartCoordinator := gbzlmsvc.NewRestartCoordinator(zlmRegistry)
		zlmNodeService = nodeSvc
		zlmRestartCoordinator = restartCoordinator
		nodeSvc.SetRestartCoordinator(restartCoordinator)
		nodeSvc.SetLogger(app.ZapLog)

		// 节点退役：删掉一个 media node 之后，对端 ZLM 不会知道，它会继续回调平台
		// （现场实测 8640 行/天）。这里把"撤销对端 hook"所需的凭据留在独立表里，
		// 并装上协调器：删行后异步解约，残留回调时按退避自愈（见 zlm/service/retired_node.go）。
		retiredIndex := node.NewRetirementIndex(gbzlmrepo.NewMetaNodeRetiredRepo(app.DB()))
		loadCtx, loadCancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := retiredIndex.LoadAll(loadCtx); err != nil {
			// 装不上不影响启动：后果只是"重启后认不出已退休的 uuid"，退回 node_unknown + 折叠。
			app.ZapLog.Warn("装载已退休媒体节点凭据失败",
				zap.String("event", "zlm.node.retire_index_load_failed"), zap.Error(err))
		}
		loadCancel()
		retiredCoordinator := gbzlmsvc.NewRetiredNodeCoordinator(retiredIndex, adapter)
		retiredCoordinator.SetLogger(app.ZapLog)
		nodeSvc.SetRetiredNodeCoordinator(retiredCoordinator)
		gbroutes.SetHookRetiredObserver(retiredCoordinator)

		cfgSvc := gbzlmsvc.NewConfigService(zlmRegistry, adapter)
		cfgSvc.SetLogger(app.ZapLog)
		// 页面改的 WebRTC 端口要写回部署端口规划，否则 ctl.sh 下次启动会按旧值
		// 重写 config.ini（端口的真源在 config.env，不在 ZLM）。文件不存在时
		// PersistWebRTCPorts 返回 ErrPortPlanUnavailable ⇒ 接口 fail-closed 拒绝，
		// 不会出现"页面改了、重启又变回去"的假成功。
		cfgSvc.SetPortPlan(gbzlmsvc.NewPortPlan(filepath.Join(app.BasePath, "config", "config.env")))
		gbroutes.SetZLMNodeController(gbcontrollers.NewZLMNodeController(nodeSvc))
		gbroutes.SetZLMConfigController(gbcontrollers.NewZLMConfigController(cfgSvc))
		setupZLMManagementCore(nodeSvc, restartCoordinator)
		gbroutes.SetRestartStartedNotifier(restartCoordinator)
		app.ZapLog.Info("GB28181 ZLM 节点/配置 controller 已装配")

		collector := heartbeat.NewCollectorWithNotifier(zlmRegistry, nodeSvc, restartCoordinator)
		gbroutes.SetKeepaliveCollector(collector)
		watcher := heartbeat.NewWatcherWithNotifier(zlmRegistry, heartbeat.RealClock(), 30*time.Second, 90*time.Second, restartCoordinator)
		var hbCtx context.Context
		hbCtx, heartbeatCancel = context.WithCancel(context.Background())
		heartbeatDone = watcher.Start(hbCtx)
		app.ZapLog.Info("GB28181 ZLM 心跳 Collector / Watcher 已启动", zap.String("event", "gb28181.lifecycle.heartbeat_watcher_started"),
			zap.Duration("check_interval", 30*time.Second),
			zap.Duration("offline_threshold", 90*time.Second))

		threadPoller := heartbeat.NewThreadLoadPoller(zlmRegistry, adapter, 30*time.Second)
		threadLoadDone = threadPoller.Start(hbCtx)
		app.ZapLog.Info("GB28181 ZLM 线程负载 Poller 已启动", zap.String("event", "gb28181.lifecycle.thread_load_poller_started"), zap.Duration("interval", 30*time.Second))

		convergenceDone := make(chan struct{})
		configConvergenceDone = convergenceDone
		go func() {
			defer close(convergenceDone)
			initialCtx, cancel := context.WithTimeout(hbCtx, 30*time.Second)
			for _, result := range nodeSvc.ApplyActiveConfigs(initialCtx) {
				if result.Err != nil {
					app.ZapLog.Warn("GB28181 ZLM 节点配置启动收敛失败",
						zap.String("event", "zlm.node.config_converge_failed"),
						zap.Int64("node_id", result.NodeID), zap.String("name", result.Name), zap.Error(result.Err))
					continue
				}
				app.ZapLog.Info("GB28181 ZLM 节点配置启动收敛完成",
					zap.String("event", "zlm.node.config_converged"),
					zap.Int64("node_id", result.NodeID), zap.String("name", result.Name))
			}
			cancel()

			ticker := time.NewTicker(30 * time.Second)
			defer ticker.Stop()
			for {
				select {
				case <-hbCtx.Done():
					return
				case <-ticker.C:
					for _, mediaNode := range zlmRegistry.ListActive() {
						if !zlmRegistry.IsAutoOnDemandReady(mediaNode.ID) {
							nodeSvc.ScheduleConfigConvergence(mediaNode.ID)
						}
					}
				}
			}
		}()
	}

	zlmClient = pickInitialClient(cfg)
	if zlmClient == nil {
		app.ZapLog.Warn("GB28181 ZLM 初始 Client 未构造(Registry 空),跳过 Hook 配置下发",
			zap.String("event", "zlm.client.unavailable"))
		return credentialWarningReported
	}
	return credentialWarningReported
}

func configureVideoShareManager() {
	db := app.DB()
	configuredStateDir := ""
	if app.ConfigYml != nil {
		configuredStateDir = app.ConfigYml.GetString("processauthority.state_dir")
	}
	stateDir, err := processauthority.PrepareStateDir(configuredStateDir)
	if err != nil {
		gbroutes.SetVideoShareManager(nil)
		app.ZapLog.Warn("视频分享持久目录不可用", zap.String("event", "video_share.state_unavailable"), logging.Error(err))
		return
	}
	signer, err := videoshare.LoadOrCreateSigner(filepath.Join(stateDir, "video-share"))
	if err != nil {
		gbroutes.SetVideoShareManager(nil)
		app.ZapLog.Warn("视频分享签名密钥不可用", zap.String("event", "video_share.signer_unavailable"), logging.Error(err))
		return
	}
	service, err := videoshare.NewService(db, signer, videoShareLifetime, videoshare.NewTransactionalAuthorizer())
	if err != nil {
		gbroutes.SetVideoShareManager(nil)
		app.ZapLog.Warn("视频分享服务不可用", zap.String("event", "video_share.service_unavailable"), logging.Error(err))
		return
	}
	gbroutes.SetVideoShareManager(service)
	gbroutes.SetPublicVideoShareResolver(service)
	videoShareService = service
	videoShareExpiryCancel, videoShareExpiryDone = startVideoShareExpiryRuntime(service, 5*time.Second)
	videoShareLeases = play.NewSourceLeaseRegistry()
	gbroutes.SetVideoShareSourceLeaseChecker(videoShareLeases)
}

func videoShareLifetime() time.Duration {
	return time.Duration(gbconfig.CurrentVideoShareTTLSeconds()) * time.Second
}

func configureVideoSharePlayback(service *play.Service) {
	if videoShareService == nil {
		return
	}
	if service == nil {
		videoShareService.SetPlaybackPreparer(nil)
		return
	}
	videoShareService.SetPlaybackPreparer(videoSharePlayPreparer{service: service, db: app.DB(), leases: videoShareLeases, origin: configureVideoShareBackendOrigin(service)})
}

type videoSharePlayPreparer struct {
	service *play.Service
	db      *gorm.DB
	leases  *play.SourceLeaseRegistry
	origin  play.BackendOriginResolver
}

func (p videoSharePlayPreparer) Prepare(ctx context.Context, share *gbmodels.GbChannelVideoShare) (videoshare.PlaybackSource, error) {
	if p.service == nil || p.db == nil || p.leases == nil || zlmRegistry == nil || zlmServerConfigCache == nil || share == nil || share.DeviceEpoch == 0 {
		return videoshare.PlaybackSource{}, videoshare.ErrViewerUnavailable
	}
	var channel gbmodels.GbChannel
	if err := p.db.WithContext(ctx).Select("channel_id").Where("id = ? AND deleted_at IS NULL", share.ChannelPK).Take(&channel).Error; err != nil {
		return videoshare.PlaybackSource{}, err
	}
	consumer := "video-share:" + share.PublicID + ":" + share.Generation + ":" + uuid.NewString()
	req := play.AuthorizedRequest{DeviceID: share.DeviceID, ChannelID: channel.ChannelID, DeviceEpoch: int64(share.DeviceEpoch)}
	var result *play.Result
	var lease *play.SourceLease
	var err error
	if gbconfig.CurrentPlayAuthSettings().BindClientIP {
		result, lease, err = p.service.StartAuthorizedWithBackendOrigin(ctx, req, p.leases, consumer, p.origin)
	} else {
		result, lease, err = p.service.StartAuthorizedWithSourceLease(ctx, req, p.leases, consumer)
	}
	if err != nil {
		return videoshare.PlaybackSource{}, err
	}
	if result == nil || result.StreamID == "" || result.Generation == 0 {
		_ = lease.Release()
		return videoshare.PlaybackSource{}, videoshare.ErrViewerUnavailable
	}
	if result.Node == nil {
		_ = lease.Release()
		return videoshare.PlaybackSource{}, videoshare.ErrViewerUnavailable
	}
	mediaNode, exists := zlmRegistry.Get(result.Node.ID)
	if !exists {
		_ = lease.Release()
		return videoshare.PlaybackSource{}, videoshare.ErrViewerUnavailable
	}
	config, err := zlmServerConfigCache.Refresh(ctx, result.Node.ID)
	if err != nil {
		_ = lease.Release()
		return videoshare.PlaybackSource{}, videoshare.ErrViewerUnavailable
	}
	httpFLV, hls, err := videoShareInternalURLs(result, mediaNode, config, gbconfig.CurrentPlayAuthSettings().Enabled)
	if err != nil {
		_ = lease.Release()
		return videoshare.PlaybackSource{}, err
	}
	return videoshare.PlaybackSource{
		StreamID: result.StreamID, Generation: result.Generation, HTTPFLVURL: httpFLV, HLSURL: hls,
		Release: func() { _ = lease.Release() },
	}, nil
}

// ZLM serves its API and media on the same HTTP listener. Use the registered
// API ingress (which may map the runtime listener port), never PlaybackHost.
func videoShareInternalURLs(result *play.Result, mediaNode *node.Node, config node.ServerConfig, authRequired bool) (string, string, error) {
	if result == nil || result.Node == nil || mediaNode == nil || mediaNode.ID <= 0 || result.Node.ID != mediaNode.ID ||
		mediaNode.MediaServerUUID == "" || mediaNode.State == node.StateOffline || mediaNode.RecoveryRequired ||
		result.App == "" || result.StreamID == "" || config.HTTPPort <= 0 || mediaNode.APIPort <= 0 || mediaNode.APIPort > 65535 {
		return "", "", videoshare.ErrViewerUnavailable
	}
	host := strings.TrimSpace(mediaNode.Host)
	if host == "" || strings.ContainsAny(host, "/?#@\\ \t\r\n") ||
		(strings.ContainsAny(host, ":[]") && net.ParseIP(strings.Trim(host, "[]")) == nil) {
		return "", "", videoshare.ErrViewerUnavailable
	}
	config.HTTPPort = mediaNode.APIPort
	urls := play.BuildPlaybackURLs(host, config, result.App, result.StreamID)
	token := ""
	for _, raw := range []*string{result.URLs.HTTPFLV, result.URLs.HTTPSFLV, result.URLs.HLS, result.URLs.HTTPSHLS} {
		if raw == nil || *raw == "" {
			continue
		}
		parsed, err := url.Parse(*raw)
		if err != nil {
			return "", "", videoshare.ErrViewerUnavailable
		}
		current := parsed.Query().Get(playauth.QueryParameter)
		if token != "" && current != token {
			return "", "", videoshare.ErrViewerUnavailable
		}
		token = current
	}
	if authRequired && token == "" {
		return "", "", videoshare.ErrViewerUnavailable
	}
	if token != "" {
		var err error
		urls, err = playauth.DecorateURLs(urls, token)
		if err != nil {
			return "", "", videoshare.ErrViewerUnavailable
		}
	}
	hls := ""
	if urls.HLS != nil {
		hls = *urls.HLS
	}
	return *urls.HTTPFLV, hls, nil
}

func startDashboardRetentionRuntime(db *gorm.DB, interval time.Duration, report func(gbdashboard.RetentionResult, error)) context.CancelFunc {
	cancel, _ := startDashboardRetentionRuntimeTracked(db, interval, report)
	return cancel
}

func startDashboardRetentionRuntimeTracked(db *gorm.DB, interval time.Duration, report func(gbdashboard.RetentionResult, error)) (context.CancelFunc, <-chan struct{}) {
	if db == nil || !db.Migrator().HasTable(&gbmodels.GbSipMetricMinute{}) || !db.Migrator().HasTable(&gbmodels.GbSipMetricFlush{}) ||
		!db.Migrator().HasTable(&gbmodels.GbSipMetricGap{}) || !db.Migrator().HasTable(&gbmodels.GbPlayAttempt{}) {
		return nil, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		gbdashboard.NewDashboardRetention(db, 500).Run(ctx, interval, report)
	}()
	return cancel, done
}

// Start 启动 GB28181 SIP 服务 + 离线扫描器(在 HTTP 服务阻塞等待信号之前调用)
// 若 gb28181.enabled=false 则跳过。SIP 未配置时不启 SIP 依赖,由前端引导页录入并触发热启动。
func Start(authority *processauthority.Authority) {
	sipLifecycleMu.Lock()
	defer sipLifecycleMu.Unlock()
	if stopping {
		if app.ZapLog != nil {
			// C03：纯流程叙述，等价于"这次调用没发生"（进程正在停，SIP 当然不再启）。
			// 判据②答不出动作。⚠️ 这条**没有 `zap.Field`**，脚本口径（要求段内有 `zap.`）
			// 看不见它，所以降级不会体现在任何指标里 —— 复核靠 grep 这一行。
			app.ZapLog.Info("GB28181 SIP 已进入停止流程,拒绝重复启动")
		}
		return
	}
	if sipServer != nil || securityRuntime != nil || playbackService != nil || ptzService != nil || ptzScheduler != nil {
		if app.ZapLog != nil {
			app.ZapLog.Warn("GB28181 旧运行时尚未释放,拒绝重复启动",
				zap.String("event", "gb28181.sip.duplicate_start_rejected"))
		}
		return
	}

	if _, err := authorizedRootIntentStore(app.DB(), authority); err != nil {
		sipRuntimeStatus.MarkFailed(err.Error())
		app.ZapLog.Error("GB28181 缺少有效进程授权，拒绝启动", zap.String("event", "gb28181.sip.start_rejected_unauthorized"), zap.Error(err))
		return
	}
	cfg := gbconfig.Load()
	if !cfg.Enabled {
		sipRuntimeStatus.MarkDisabled()
		app.ZapLog.Info("GB28181 未启用,跳过 SIP 服务启动")
		return
	}
	credentialWarningReported := startControlPlane(cfg, authority)

	// 老 stack 升级迁移:如果 DB 空 + YAML 有 SIP 段 + gb_device 有历史数据 → 一次性 seed.
	// 幂等,首启后 DB 有数据下次调用直接 skip.
	if migrated, err := gbsetup.MigrateYAMLToDB(context.Background(), app.DB(), app.ConfigYml); err != nil {
		app.ZapLog.Warn("GB28181 SIP YAML 一次性迁移失败,忽略继续", zap.String("event", "gb28181.sip.config_migration_failed"), zap.Error(err))
	} else if migrated {
		app.ZapLog.Info("GB28181 SIP 老 stack YAML 配置已迁移到 gb_sip_config,可在 config.yml 移除 gb28181.sip.* 段")
	}

	sipCfg, ok, err := loadSIPConfigFromDB(cfg)
	if err != nil {
		sipRuntimeStatus.MarkFailed(err.Error())
		app.ZapLog.Error("GB28181 SIP 配置加载失败,后台继续启动", zap.String("event", "gb28181.sip.config_load_failed"), zap.Error(err))
		return
	}
	if !ok {
		sipRuntimeStatus.MarkUnconfigured()
		// C03：**这是首启的正常态**，不是异常 —— 等前端引导页录入 SIP 配置，此刻什么都没坏。
		// 打 WARN 的后果是每台新装的机器第一次启动就报一条"WARN"，把等级信号稀释掉。
		app.ZapLog.Info("GB28181 SIP 尚未配置,跳过 SIP 依赖并继续启动后台(等待引导页录入)")
		return
	}
	if err := gbconfig.EnsurePlayAuthActiveKey(app.ConfigYml); err != nil {
		if gbconfig.CurrentPlayAuthSettings().Enabled {
			sipRuntimeStatus.MarkFailed(err.Error())
			app.ZapLog.Error("GB28181 播放鉴权密钥初始化失败", zap.String("event", "gb28181.playauth.key_init_failed"), zap.Error(err))
			return
		}
		// 降 INFO（C03.④ 顺带翻出的**反向**错配）：走到这里说明 `playauth.Enabled` 本来就是
		// 关的 —— 也就是说这次失败**没有牺牲任何东西**（密钥在鉴权关闭时无人使用），
		// 答不出 levels.md 判据②的"降了什么"。上面那支（鉴权开着却没密钥）才是 ERROR。
		// 保持 WARN 会让"每一台没开鉴权的机器"启动时都多一条告警。
		app.ZapLog.Info("GB28181 播放鉴权密钥初始化失败,鉴权保持关闭", zap.String("event", "gb28181.playauth.key_init_failed_auth_off"), zap.Error(err))
	}

	if err := startSIPDependencies(sipCfg, authority, credentialWarningReported); err != nil {
		app.ZapLog.Error("GB28181 SIP 服务启动失败", zap.String("event", "gb28181.sip.start_failed"), zap.Error(err))
		return
	}
}

// loadSIPConfigFromDB 是唯一的 SIP 配置来源:数据库 gb_sip_config.
// 无记录 → (base, false, nil):走引导流程
// 有记录且合法 → (fullCfg, true, nil)
// 有记录但字段非法 → (base, false, err):记录到 runtime,不启 SIP
func loadSIPConfigFromDB(base gbconfig.Config) (gbconfig.Config, bool, error) {
	row, err := gbsetup.NewSIPConfigRepository(app.DB()).Get(context.Background())
	if err != nil {
		return base, false, err
	}
	if row == nil {
		return base, false, nil
	}
	base.SIP = gbconfig.SIPConfig{
		ListenIP:         row.ListenIP,
		AdvertiseIP:      row.AdvertiseIP,
		DynamicAdvertise: row.DeploymentMode == gbsetup.DeploymentLAN && row.ListenIP == "0.0.0.0",
		Port:             row.Port,
		Transport:        base.SIP.Transport,
		Domain:           row.Domain,
		ServerID:         row.ServerID,
		Password:         row.Password,
		XGBVersion:       base.SIP.XGBVersion,
		// UDPRecvBufferKB 是纯运行时元参数（不是设备/平台身份数据），
		// 权威源仍在 YAML。这里必须显式带过来 —— 上面是整体赋值，
		// 漏掉就会被静默清零，然后 SetReadBuffer 回落到 208KB 默认值。
		UDPRecvBufferKB: base.SIP.UDPRecvBufferKB,
	}
	// Deprecated single-node playback paths still read cfg.ZLM.PlaybackHost /
	// SDPIP; carry the persisted platform defaults into that runtime too.
	// Node-level PlaybackHost / SDPIP remain authoritative in the registry path.
	// 留空时同样落到按网卡推断出的地址，与上面 registry 那条路径保持一致。
	mediaPolicy := gbsetup.SystemMediaAddressPolicy(row.DeploymentMode, row.ListenIP, row.AdvertiseIP)
	if streamIP := firstNonEmpty(row.StreamIP, mediaPolicy.StreamIP); streamIP != "" {
		base.ZLM.PlaybackHost = streamIP
	}
	if sdpIP := firstNonEmpty(row.SDPIP, mediaPolicy.SDPIP); sdpIP != "" {
		base.ZLM.SDPIP = sdpIP
	}
	if len(base.SIP.Transport) == 0 {
		base.SIP.Transport = []string{"udp", "tcp"}
	}
	return base, true, nil
}

// firstNonEmpty 返回第一个去空格后非空的值。
//
// 用途：媒体地址（Hook / SDP / Stream）的运行时兜底 —— 配置里留空时依次落到
// 「按当前网卡推断出的地址」→「YAML 里的旧地址」。留空是**正常的**编辑结果
// （向导里选真实网卡就能不填），不是错误状态。
func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

// currentSIPPort 读平台**当前生效**的 SIP 端口，供防火墙代理对齐 nft 规则。
//
// 读不到（首次启动、引导页还没填）就返回 0 =「平台还不知道」：
// 代理会保持它自己的 `--sip-port`，等下一轮握手再对齐。
func currentSIPPort() uint16 {
	db := app.DB()
	if db == nil {
		return 0
	}
	row, err := gbsetup.NewSIPConfigRepository(db).Get(context.Background())
	if err != nil || row == nil || row.Port <= 0 || row.Port > 65535 {
		return 0
	}
	return uint16(row.Port)
}

func setupSecurityRuntime() *gbsecurity.Runtime {
	clock := gbsecurity.RealClock()
	socketPath := os.Getenv("UVP_GB28181_FIREWALL_SOCKET")
	if socketPath == "" {
		socketPath = "/run/uvp/firewall-agent.sock"
	}
	agent := gbsecurity.NewFirewallAgentClient(socketPath, 2*time.Second)
	// ⛔⛔ 两层包装都必须有：
	//   ① SetSIPPort —— 绿色包的 SIP 端口是引导页写进 gb_sip_config 的（晚于启动），
	//      代理必须按平台当前端口重建 nft 规则，否则 dport 匹配不到真实报文，
	//      界面显示"内核封禁已生效"而内核一条没拦。
	//   ② SocketPresenceClient —— 没有代理的部署（绿色包非 root 启动、代理崩溃）
	//      不能把"切保护模式"变成 400 英文 dial 错误：按 unsupported 降级，
	//      应用层准入继续丢弃报文，前端显示"主机防火墙 降级"。
	if unixAgent, ok := agent.(*gbsecurity.UnixFirewallClient); ok {
		unixAgent.SetSIPPort(currentSIPPort())
		agent = gbsecurity.NewSocketPresenceClient(unixAgent, socketPath)
	}
	secret := []byte(os.Getenv("UVP_GB28181_NONCE_SECRET"))
	// ⛔ 必须挂在两条装配路径上(持久化 / 内存降级都算):准入层对 INVITE 的那道
	// 闸门只认「被叫编码是已认证设备」,而级联点播的被叫是发布出去的通道编号,
	// 必然不在该表里 ⇒ 不挂这个判定器,上级每一次点播都会被静默丢弃(unknown_invite_rate)。
	peerTrust := newCascadePlatformPeerTrust(app.DB())
	if app.DB() != nil {
		store := gbsecurity.NewGormStore(app.DB())
		runtime, err := gbsecurity.NewPersistentRuntime(context.Background(), store, clock, agent, secret)
		if err == nil {
			runtime.SetPeerTrustResolver(peerTrust)
			gbroutes.SetSecurityRuntime(runtime)
			return runtime
		}
		app.ZapLog.Warn("GB28181 安全持久化运行时装配失败,降级为内存 protect 并关闭新增IP自动封禁",
			zap.String("event", "gb28181.security.runtime_fallback"), zap.Error(err))
	}
	runtime := gbsecurity.NewRuntime(gbsecurity.DefaultPolicy(), clock, agent, secret)
	// Without authenticated-device history an automatic source ban could lock
	// out a legitimate shared egress. Admission still rejects unsafe packets.
	runtime.SetAutoBanEnabled(false)
	runtime.SetPeerTrustResolver(peerTrust)
	gbroutes.SetSecurityRuntime(runtime)
	return runtime
}

// startSIPDependencies 启动 SIP server + 所有依赖 UAC 的服务(点播/订阅/离线扫描等).
// 幂等:reload 时可先 stopSIPDependencies 再调这里.
func startSIPDependencies(cfg gbconfig.Config, authority *processauthority.Authority, credentialWarningReported bool) error {
	return startSIPDependenciesWithFactory(cfg, authority, func(cfg gbconfig.Config) (sipRuntimeServer, error) {
		// device 包通过接口接入 TCP 断链通知，避免 sip -> handler -> device -> sip 的反向依赖。
		return gbsip.NewServer(cfg,
			gbsip.WithSecurityRuntime(securityRuntime),
			gbsip.WithDeviceLinkSink(device.NewLinkWatcher(app.DB(), app.ZapLog)),
		)
	}, credentialWarningReported)
}

// Caller holds sipLifecycleMu. Register every owned object before any later
// fallible assembly; rollback must preserve the original instance on failure.
func startSIPDependenciesWithFactory(cfg gbconfig.Config, authority *processauthority.Authority, factory sipRuntimeFactory, credentialWarning ...bool) (err error) {
	if sipServer != nil || securityRuntime != nil || playbackService != nil || ptzService != nil || ptzScheduler != nil {
		return errors.New("GB28181 旧运行时尚未释放,拒绝替换")
	}
	deviceDB := app.DB()
	deviceIntents, err := authorizedRootIntentStore(deviceDB, authority)
	if err != nil {
		return err
	}
	deviceSecurity := playauth.NewDeviceSecurityStore(deviceDB)
	deviceOperations, err := playauth.NewAuthorizedDeviceOperationBarrier(deviceSecurity, authority)
	if err != nil {
		return err
	}
	gbroutes.SetAutoOnDemandDeviceSecurityStore(deviceSecurity)
	securityRuntime = setupSecurityRuntime()
	defer func() {
		if err != nil {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			err = errors.Join(err, stopSIPDependencies(ctx))
			cancel()
			sipRuntimeStatus.MarkFailed(err.Error())
		}
	}()
	srv, err := startSIPRuntime(cfg, metricsRecorder, sipRuntimeStatus, factory)
	sipServer = srv
	if err != nil {
		return err
	}
	if deviceDB == nil || srv.UAC() == nil {
		return fmt.Errorf("装配持久回放恢复缺少数据库或 UAC: %w", uac.ErrPlaybackUnavailable)
	}
	// ⛔ 装配前必须再校验一次：gbconfig.Load() 刻意吞掉 record_query/playback 的校验错误
	// (它服务一大批不关心这些参数的调用方)，不补这一步的话，「时区库缺失」(Windows 目标机
	// 没装 Go ⇒ LoadLocation 必失败 ⇒ Location 为 nil)和「某个上限被写成 0」会塌成同一句
	// invalid_argument: recordquery: invalid argument，现场完全无法判断该改什么。
	var handlerTimeoutSec int
	if app.ConfigYml != nil {
		handlerTimeoutSec = app.ConfigYml.GetInt("httpserver.handler_timeout")
	}
	if validationErr := cfg.ValidateRecordRuntime(handlerTimeoutSec); validationErr != nil {
		sipRuntimeStatus.MarkFailed(validationErr.Error())
		return fmt.Errorf("装配设备录像查询 service 失败: %w", validationErr)
	}
	var newPTZService *ptz.Service
	var newPTZScheduler ptzSchedulerLifecycle
	var newFirmwareUpgradeService *upgrade.Service
	if u := srv.UAC(); u != nil {
		newRecordQueryService, queryErr := recordquery.NewService(u, recordquery.Options{
			Timeout:            cfg.RecordQuery.Timeout(),
			MaxActiveQueries:   cfg.RecordQuery.MaxActiveQueries,
			MaxRecordsPerQuery: cfg.RecordQuery.MaxRecordsPerQuery,
			ResultTTL:          cfg.RecordQuery.ResultTTL(),
			Location:           cfg.RecordQuery.Location,
		})
		if queryErr != nil {
			sipRuntimeStatus.MarkFailed(queryErr.Error())
			return fmt.Errorf("装配设备录像查询 service 失败: %w", queryErr)
		}
		recordQueryService = newRecordQueryService
		recordQueryMetrics = recordquery.NewMetrics()
		srv.SetRecordInfoSink(newRecordQueryService)
		gbroutes.SetDeviceMgmtRecordQueryRuntime(newRecordQueryService, cfg.RecordQuery, recordQueryMetrics)
		newPTZService, err = ptz.NewAuthorizedService(deviceDB, u, time.Now, deviceIntents, deviceOperations)
		if err != nil {
			newRecordQueryService.Close()
			recordQueryService = nil
			recordQueryMetrics = nil
			gbroutes.SetDeviceMgmtRecordQueryRuntime(nil, gbconfig.RecordQueryConfig{}, nil)
			srv.SetRecordInfoSink(nil)
			sipRuntimeStatus.MarkFailed(err.Error())
			return fmt.Errorf("装配 PTZ service 失败: %w", err)
		}
		newPTZScheduler = ptz.NewScheduler(newPTZService)
		srv.SetPTZMessageProcessor(newPTZService)
		if app.DB() != nil {
			newFirmwareUpgradeService, err = upgrade.NewAuthorizedService(app.DB(), u, newPTZService, time.Now, deviceOperations)
			if err != nil {
				newRecordQueryService.Close()
				recordQueryService = nil
				recordQueryMetrics = nil
				gbroutes.SetDeviceMgmtRecordQueryRuntime(nil, gbconfig.RecordQueryConfig{}, nil)
				srv.SetRecordInfoSink(nil)
				sipRuntimeStatus.MarkFailed(err.Error())
				return fmt.Errorf("装配设备固件升级 service 失败: %w", err)
			}
			// 注入固件仓库服务（用于固件仓库模式）
			newFirmwareUpgradeService.SetFirmwareRepositoryServices(firmwareRepoService, firmwareTokenService, "")
			setter, ok := srv.(interface {
				SetUpgradeProcessor(gbhandler.UpgradeMessageProcessor)
			})
			if !ok {
				newRecordQueryService.Close()
				recordQueryService = nil
				recordQueryMetrics = nil
				gbroutes.SetDeviceMgmtRecordQueryRuntime(nil, gbconfig.RecordQueryConfig{}, nil)
				srv.SetRecordInfoSink(nil)
				sipRuntimeStatus.MarkFailed("SIP server 未提供设备升级消息路由")
				return errors.New("SIP server 未提供设备升级消息路由")
			}
			setter.SetUpgradeProcessor(newFirmwareUpgradeService)
		}
	}
	sipQuiesce = nil
	sipGenerationBackground = &asyncgroup.Group{}
	sipServer = srv
	credentialWarningReported := len(credentialWarning) > 0 && credentialWarning[0]
	if traceServer, ok := srv.(interface{ TraceRuntime() gbtrace.Runtime }); ok {
		setupTraceController(cfg, traceServer.TraceRuntime())
	}

	// 装配依赖 UAC 的 processor(手动 catalog 刷新按钮、PTZ、订阅、告警)
	if u := srv.UAC(); u != nil {
		gbroutes.SetDeviceMgmtCatalogTrigger(gbhandler.NewUACCatalogTrigger(u))
		gbhandler.SetCapabilityRefresher(gbhandler.NewCapabilityRefresher(deviceDB, newPTZService, 4))
		ptzService = newPTZService
		ptzScheduler = newPTZScheduler
		firmwareUpgradeService = newFirmwareUpgradeService
		gbroutes.SetDeviceMgmtPTZRuntime(u, ptzService)
		if err := openAPIPTZRoot.Replace(openapiptz.NewDispatcher(deviceDB, ptzService)); err != nil {
			return fmt.Errorf("发布 OpenAPI PTZ 运行时失败: %w", err)
		}
		gbroutes.SetDeviceMgmtFirmwareUpgradeService(firmwareUpgradeService)
		captureRoot := deviceCaptureBaseDir()
		deviceCaptureRegistry = devicecapture.NewRegistry(captureRoot)
		gbroutes.SetDeviceMgmtCaptureRuntime(deviceCaptureRegistry)
		srv.SetSnapshotSink(deviceCaptureRegistry)
		ptzScheduler.Start(context.Background())
		subscriptionService = subscribe.NewService(app.DB(), u, time.Now)
		gbroutes.SetDeviceMgmtSubscriptionManager(subscriptionService)
		subscriptionService.SetProcessor(gbmodels.SubscriptionKindCatalog, subscribe.NewCatalogProcessor(catalog.New(app.DB())))
		subscriptionService.SetProcessor(gbmodels.SubscriptionKindMobilePosition, subscribe.NewPositionProcessor(app.DB(), time.Now))
		alarmProcessor := subscribe.NewAlarmProcessor(app.DB(), time.Now)
		alarmProcessor.SetRelay(cascadeAlarmNotificationBridge{})
		subscriptionService.SetProcessor(gbmodels.SubscriptionKindAlarm, alarmProcessor)
		ptzProcessor := subscribe.NewPTZProcessor(newPTZService)
		ptzProcessor.SetRelay(cascadePTZNotificationBridge{})
		subscriptionService.SetProcessor(gbmodels.SubscriptionKindPTZPrecisePosition, ptzProcessor)
		subscriptionScheduler = subscribe.NewScheduler(subscriptionService, 30*time.Second)
		subscriptionScheduler.Start(context.Background())
		srv.SetSubscriptionWaker(subscriptionService)
		srv.SetSubscriptionNotifier(subscriptionService)
		srv.SetAlarmMessageProcessor(subscriptionService)
	}
	startPositionHistoryPruner()

	offlineScanner = device.NewOfflineScanner(
		cfg.Device.OfflineScanInterval,
		cfg.Device.KeepaliveTimeoutCount,
		cfg.Device.KeepaliveGraceSeconds,
	)
	offlineScanner.Start()
	app.ZapLog.Info("GB28181 离线扫描器已启动", zap.String("event", "gb28181.lifecycle.offline_scanner_started"), zap.Int("interval_seconds", cfg.Device.OfflineScanInterval))

	playAuthSettings := gbconfig.CurrentPlayAuthSettings()
	activePlayKey, previousPlayKey := gbconfig.PlayAuthKeyMaterialFrom(app.ConfigYml)
	playSigner, signerErr := buildPlaySigner(
		playAuthSettings,
		activePlayKey,
		previousPlayKey,
		app.ConfigYml.GetString("token.jwttokensignkey"),
		cfg.ZLM.Secret,
	)
	var playAuthorization *playauth.AuthorizationService
	// The same UAC owns this worker through ShutdownPlaybackIntents. Do not
	// create a second runner/stop owner or cancel it when assembly returns.
	// ⛔ 这个回调是**每秒一次**的巡检结果，不是一次操作的结果。未结清往往持续几小时甚至
	//    几天（等设备应答、等旧进程退出），直接 Error 就是每秒一条：现场 36 分钟攒了
	//    1718 条同文本 ERROR，占该日志全部事件的三分之一，把真故障全淹了。
	//    走 Repeats：首次一条、之后每分钟一条（带 suppressed_count）、恢复一条。
	playbackRecoveryRepeat := logging.RepeatKey{Component: "gb28181", Event: playbackRecoveryIncompleteEvent}
	if _, err := srv.UAC().StartPlaybackRecovery(context.Background(),
		playauth.NewDeviceCleanupStore(deviceDB), deviceIntents, deviceOperations,
		func(_ uac.PlaybackRecoveryTick, err error) {
			repeats := appLogRepeats()
			if err == nil {
				if repeats != nil {
					repeats.Recovered(playbackRecoveryRepeat)
				}
				return
			}
			if repeats != nil {
				repeats.Fail(playbackRecoveryRepeat, err)
				return
			}
			app.ZapLog.Error("持久回放恢复尚未完成", zap.String("event", playbackRecoveryIncompleteEvent), zap.Error(err))
		}); err != nil {
		return fmt.Errorf("装配持久回放恢复失败: %w", err)
	}
	gbroutes.SetDeviceTransferBarrier(deviceOperations)
	playAuthMetrics = nil
	if signerErr != nil {
		gbroutes.SetPlayAuthorizer(nil)
		if playAuthSettings.Enabled {
			return fmt.Errorf("装配 GB28181 播放鉴权失败: %w", signerErr)
		}
		app.ZapLog.Warn("GB28181 播放鉴权 signer 未装配，播放鉴权保持关闭")
	} else if playSigner != nil {
		playAuthMetrics = playauth.NewMetrics()
		playAuthorization = playauth.NewAuthorizationService(
			playSigner,
			playauth.NewAuthorizationRegistry(),
			playauth.WithAuthorizationMetrics(playAuthMetrics),
			playauth.WithDeviceSecurityAuthority(deviceSecurity),
			playauth.WithDeviceOperationBarrier(deviceOperations),
		)
		gbroutes.SetPlayAuthorizer(playAuthorization)
		app.ZapLog.Info("GB28181 播放鉴权服务已装配")
	} else {
		gbroutes.SetPlayAuthorizer(nil)
	}
	if playSigner != nil && playLifecycleStore != nil {
		gbroutes.SetPlayClientFeedbackRuntime(playSigner, playLifecycleStore)
	} else {
		gbroutes.SetPlayClientFeedbackRuntime(nil, nil)
	}
	// 装配点播 service(依赖 SIP UAC + ZLM 客户端 + 流就绪 Notifier)
	if u := srv.UAC(); u != nil {
		if zlmRegistry != nil && zlmScheduler != nil {
			zlmLocationMap = stream.NewLocationMap()
			if trafficRealtime != nil {
				gbroutes.SetDeviceTrafficController(gbcontrollers.NewDeviceTrafficController(app.DB(), trafficRealtime, zlmRegistry, zlmLocationMap))
			}
			// 通道快照 service(播放触发)—— 优先尝试装配,失败/nil 都不影响主链路
			snapshotSvc := buildSnapshotService()
			opts := []play.Option{
				play.WithDeviceOperationBarrier(deviceOperations),
				play.WithURLResolver(play.NewURLResolver(zlmServerConfigCache)),
				play.WithDiagnosticSink(diagnosisSinkForServer(srv)),
			}
			if playLifecycleRecorder != nil {
				opts = append(opts, play.WithLifecycleRecorder(playLifecycleRecorder), play.WithStreamLifecycleRecorder(playLifecycleRecorder))
			}
			if trafficResolver != nil {
				opts = append(opts, play.WithLiveReadyObserver(func(session play.LiveSession) {
					trafficResolver.RegisterLive(traffic.LiveBinding{
						NodeID: session.NodeID, StreamID: session.StreamID, Generation: session.Generation,
						DeviceCode: session.DeviceID, ChannelCode: session.ChannelID,
					})
				}))
			}
			if snapshotSvc != nil {
				opts = append(opts, play.WithSnapshotService(snapshotSvc))
				app.ZapLog.Info("GB28181 通道快照 service 已装配")
			}
			if playAuthorization != nil {
				opts = append(opts, play.WithPlayTokenIssuer(playAuthorization))
			}
			playSvc = play.NewWithScheduler(cfg,
				schedulerPickerAdapter{m: zlmScheduler},
				zlmRegistry,
				zlmLocationMap,
				u, playSessions, gbroutes.StreamNotifier(),
				play.NewDeviceRepo(), play.NewChannelRepo(), opts...)
			playSvc.BeginRecovery()
			recoveryCtx, recoveryCancel := context.WithTimeout(context.Background(), 30*time.Second)
			recoveryStats, recoveryErr := playSvc.RecoverLiveSessions(recoveryCtx)
			recoveryCancel()
			if recoveryErr != nil {
				return fmt.Errorf("恢复 GB28181 实时点播会话失败: %w", recoveryErr)
			}
			playSvc.FinishRecovery()
			gbroutes.SetPlayService(playSvc)
			configureVideoSharePlayback(playSvc)
			gbroutes.SetStreamMonitorService(streammonitor.NewService(zlmRegistry, zlmLocationMap, nil, time.Now))
			setupStreamProbeRuntime(streamprobe.NewService(zlmRegistry, zlmLocationMap, nil, 5*time.Second, time.Now))
			gbroutes.SetHookMultiNode(zlmRegistry, zlmLocationMap)
			app.ZapLog.Info("GB28181 点播 service 已装配(多节点 + scheduler)", zap.String("event", "gb28181.lifecycle.play_service_assembled"),
				zap.Int("recovery_scanned", recoveryStats.Scanned),
				zap.Int("recovery_restored", recoveryStats.Restored),
				zap.Int("recovery_cleaned", recoveryStats.Cleaned),
				zap.Int("recovery_skipped", recoveryStats.Skipped),
				zap.Int("recovery_failed", recoveryStats.Failed))
		} else {
			opts := []play.Option{play.WithDiagnosticSink(diagnosisSinkForServer(srv)), play.WithDeviceOperationBarrier(deviceOperations)}
			if playLifecycleRecorder != nil {
				opts = append(opts, play.WithLifecycleRecorder(playLifecycleRecorder), play.WithStreamLifecycleRecorder(playLifecycleRecorder))
			}
			if playAuthorization != nil {
				opts = append(opts, play.WithPlayTokenIssuer(playAuthorization))
			}
			playSvc = play.NewWithScheduler(cfg, nil, nil, nil, u, playSessions, gbroutes.StreamNotifier(),
				play.NewDeviceRepo(), play.NewChannelRepo(), opts...)
			gbroutes.SetPlayService(playSvc)
			configureVideoSharePlayback(playSvc)
			app.ZapLog.Info("GB28181 点播 service 已装配(单节点 deprecated;通道快照仅多节点路径启用)")
		}
	} else {
		app.ZapLog.Warn("GB28181 UAC 不可用,点播 service 跳过装配")
	}
	if playSvc != nil {
		openAPIDispatcher := openapiplay.NewDispatcher(deviceDB, playSvc, &openAPIViewerRuntimeSnapshotter{registry: zlmRegistry})
		if err := openAPIPlayRoot.Replace(openAPIDispatcher); err != nil {
			return fmt.Errorf("发布 OpenAPI 实时播放运行时失败: %w", err)
		}
		identityResolver := &openAPIHookRuntimeIdentityResolver{registry: zlmRegistry}
		gbroutes.SetOpenAPIViewerLifecycle(openAPIDispatcher, openAPIDispatcher, identityResolver)
	} else {
		openAPIPlayRoot.Clear()
		gbroutes.SetOpenAPIViewerLifecycle(nil, nil, nil)
	}
	setupPlaybackRuntime(cfg, srv.UAC(), deviceOperations, deviceIntents)
	if err := setupCascadeVideoRuntime(srv); err != nil {
		return fmt.Errorf("装配级联点播失败: %w", err)
	}
	// Upstream registration can trigger an INVITE as soon as it succeeds. Install
	// the video dialog handler only after both the playback service and its
	// runtime are ready, so the first upstream request cannot race assembly.
	if err := startCascadeRuntime(cfg, srv, credentialWarningReported); err != nil {
		app.ZapLog.Error("国标级联运行时装配失败,设备侧 SIP 继续运行", zap.String("event", "gb28181.cascade.assemble_failed"), zap.Error(err))
	} else {
		app.ZapLog.Info("国标级联运行时已装配")
	}
	setupTalkRuntime(cfg, srv)
	setupRecordingRuntime(cfg)
	// 录像缓存依赖回放服务与录像查询快照，必须排在它们之后。
	setupRecordCacheRuntime()
	installZLMManagementController()

	// 装配兜底对账 reconciler(通道播放状态显示 T7 新增)
	// spec AC10-AC16: 5min 定期扫描 gb_channel.stream_id 跟 ZLM 真实流状态对齐,
	// 消除 hook 丢包 / 进程重启导致的假阳性.
	// 只在 playSvc 装配成功 + 配置未禁用 + 多节点路径下启用.
	if playSvc != nil && cfg.Play.ReconcileIntervalSec > 0 {
		if zlmRegistry != nil && zlmLocationMap != nil {
			interval := time.Duration(cfg.Play.ReconcileIntervalSec) * time.Second
			playReconciler = reconciler.New(interval, playSvc,
				reconciler.WithRegistry(zlmRegistry),
				reconciler.WithLocationMap(zlmLocationMap),
			)
			playReconciler.Start(context.Background())
			app.ZapLog.Info("GB28181 点播对账 reconciler 已启动", zap.String("event", "gb28181.lifecycle.play_reconciler_started"),
				zap.Duration("interval", interval))
		} else {
			app.ZapLog.Info("GB28181 点播对账 reconciler 跳过装配(单节点路径 deprecated,无 registry/locationMap)")
		}
	} else if playSvc != nil {
		app.ZapLog.Info("GB28181 点播对账 reconciler 未启用(reconcile_interval_sec=0)")
	}
	// 设备清理水位对账: 归属迁移会抬高 access_epoch 让媒体闸门 fail-closed,
	// 这里是唯一把它追平的地方 —— 不装配则被转移的设备永久无法点播.
	if err := startDeviceCleanupReconciler(playSvc,
		playauth.NewDeviceCleanupStore(deviceDB), deviceIntents); err != nil {
		return err
	}
	openAPIRecordings := openapirecording.NewDispatcher(
		openapirecording.NewGormTargetResolver(deviceDB), recordQueryService,
		recordQueryService.Snapshots(), playbackService,
		openapirecording.Config{
			Location: cfg.RecordQuery.Location, MaxRangeHours: cfg.RecordQuery.MaxRangeHours,
			DefaultProtocol: gbconfig.CurrentDefaultPlaybackProtocol(), Secure: true,
		},
	)
	openAPIAdapterRegistrations := openapiadapters.NewMaintenanceAdapterRegistrations(
		openapiadapters.NewGormMaintenanceResolver(deviceDB), newPTZService,
		openapiadapters.NewGormMaintenanceOperationReader(deviceDB),
	)
	openAPIAdapterRegistrations = append(openAPIAdapterRegistrations, openapiadapters.NewChannelRefreshAdapterRegistrations(
		openapiadapters.NewGormMaintenanceResolver(deviceDB), newPTZService, openapiadapters.NewGormMaintenanceOperationReader(deviceDB),
	)...)
	openAPIAdapterRegistrations = append(openAPIAdapterRegistrations,
		openapiadapters.NewDeviceConfigAdapterRegistrations(openapideviceconfig.New(deviceDB, newPTZService))...)
	openAPIAdapterRegistrations = append(openAPIAdapterRegistrations, openapideviceupgrade.NewDispatcher(deviceDB, newFirmwareUpgradeService).Registrations()...)
	openAPIAdapterRegistrations = append(openAPIAdapterRegistrations, openapirecording.NewAdapterRegistrations(openAPIRecordings)...)
	// 接入管理（推拉流）：manager 用取值函数而不是直接抓指针 —— SIP 重载会
	// 重建 zlmManagementCore，抓旧指针的 adapter 重载后全部打空。
	openAPIIngress := newOpenAPIIngressService(
		func() *gorm.DB { return app.DB() },
		func() *gbzlmmanagement.PullProxyManager {
			if zlmManagementCore == nil {
				return nil
			}
			return zlmManagementCore.pullProxies
		},
		func() *gbzlmmanagement.PushIngestManager {
			if zlmManagementCore == nil {
				return nil
			}
			return zlmManagementCore.pushIngests
		},
		func() gbzlmmanagement.PullProxyNodeSource {
			return pullProxyNodeSource{registry: zlmRegistry, configs: zlmServerConfigCache}
		},
	)
	openAPIAdapterRegistrations = append(openAPIAdapterRegistrations,
		openapiadapters.NewIngressAdapterRegistrations(openAPIIngress, openAPIIngress)...)
	openAPIVoice := openapivoice.NewDispatcher(openapivoice.NewGormTargetResolver(deviceDB), talkSvc)
	openAPIAdapterRegistrations = append(openAPIAdapterRegistrations, openapivoice.NewAdapterRegistrations(openAPIVoice)...)
	// 图像库（读列表、取图、批量删图）只依赖**库行 + 磁盘目录**：设备离线、
	// 设备接入入口暂不可用也照样要能翻历史图，所以它先于抓图单独注册。
	if deviceCaptureRegistry == nil {
		app.ZapLog.Info("OpenAPI 设备抓图与图像库能力未绑定(缺少 SIP 抓图注册表)",
			zap.String("event", "openapi.device_snapshot.unavailable"))
	} else {
		openAPILibrary := openapidevicesessions.NewService(openapidevicesessions.Config{
			DB: deviceDB, Captures: deviceCaptureRegistry,
		})
		openAPIAdapterRegistrations = append(openAPIAdapterRegistrations,
			openapiadapters.NewDeviceSessionLibraryAdapterRegistrations(openAPILibrary)...)
		// UploadURL is resolved per request by the shared trusted ingress middleware.
		openAPICaptures := openapidevicesessions.NewService(openapidevicesessions.Config{
			DB: deviceDB, Captures: deviceCaptureRegistry, Commands: newPTZService, UploadURL: openapidevicesessions.RequestUploadURL,
		})
		openAPIAdapterRegistrations = append(openAPIAdapterRegistrations,
			openapiadapters.NewDeviceSessionCaptureAdapterRegistrations(openAPICaptures)...)
	}
	if eventRegistrations, err := openAPIDeviceEventAdapterRegistrations(deviceDB, subscriptionService); err != nil {
		app.ZapLog.Info("OpenAPI 设备事件能力未绑定(需要稳定的 UVP_OPENAPI_MASTER_KEY 和 SIP subscription service)",
			zap.String("event", "openapi.device_events.unavailable"))
	} else {
		openAPIAdapterRegistrations = append(openAPIAdapterRegistrations, eventRegistrations...)
	}
	if err := BindOpenAPIOperationAdapters(openAPIAdapterRegistrations); err != nil {
		return fmt.Errorf("绑定 OpenAPI 设备操作 adapter 失败: %w", err)
	}
	return nil
}

// setupStreamProbeRuntime wires the asynchronous Redis-backed probe queue.
// Redis is deliberately required here: falling back to an in-memory queue
// would lose tasks on restart and break deduplication across workers.
func setupStreamProbeRuntime(service *streamprobe.Service) {
	if service == nil || sipGenerationBackground == nil {
		gbroutes.SetStreamProbeTaskService(nil)
		return
	}
	client, ok := cachehelper.RedisClient(app.Cache)
	if !ok {
		gbroutes.SetStreamProbeTaskService(nil)
		app.ZapLog.Warn("GB28181 视频探针异步队列未装配: Redis 缓存不可用", zap.String("event", "gb28181.stream_probe.redis_unavailable"))
		return
	}
	store := streamprobe.NewRedisTaskStore(client, service)
	workerCtx, cancel := context.WithCancel(context.Background())
	streamProbeWorkerCancel = cancel
	consumer := "gb28181-probe-" + uuid.NewString()
	if !sipGenerationBackground.Go(func() { store.RunWorker(workerCtx, consumer, 1) }) {
		cancel()
		streamProbeWorkerCancel = nil
		gbroutes.SetStreamProbeTaskService(nil)
		app.ZapLog.Warn("GB28181 视频探针异步 worker 未启动: SIP 后台已停止", zap.String("event", "gb28181.stream_probe.worker_rejected"))
		return
	}
	gbroutes.SetStreamProbeTaskService(store)
	app.ZapLog.Info("GB28181 视频探针异步队列已装配", zap.String("event", "gb28181.stream_probe.worker_started"))
}

func buildPlaySigner(settings gbconfig.PlayAuthSettings, active, previous, jwtSecret, zlmSecret string) (*playauth.Signer, error) {
	active = strings.TrimSpace(active)
	previous = strings.TrimSpace(previous)
	if active == "" && !settings.Enabled {
		return nil, nil
	}
	if active == "" {
		return nil, playauth.ErrKeyInvalid
	}
	for _, reused := range []string{strings.TrimSpace(jwtSecret), strings.TrimSpace(zlmSecret)} {
		if reused != "" && active == reused {
			return nil, fmt.Errorf("%w: active key must not reuse another application secret", playauth.ErrKeyInvalid)
		}
		if previous != "" && reused != "" && previous == reused {
			return nil, fmt.Errorf("%w: previous key must not reuse another application secret", playauth.ErrKeyInvalid)
		}
	}
	activeKey := playauth.KeyMaterial{Secret: []byte(active)}
	var signer *playauth.Signer
	var err error
	if previous == "" {
		signer, err = playauth.NewKeyring(activeKey, nil)
	} else {
		previousKey := playauth.KeyMaterial{Secret: []byte(previous)}
		signer, err = playauth.NewKeyring(activeKey, &previousKey)
	}
	if err != nil {
		return nil, err
	}
	ttlSeconds := settings.TTLSeconds
	if ttlSeconds == 0 {
		ttlSeconds = gbconfig.DefaultPlayAuthTTLSeconds
	}
	if err := signer.SetTTL(time.Duration(ttlSeconds) * time.Second); err != nil {
		return nil, err
	}
	return signer, nil
}

// stopSIPDependencies 反向拆解 startSIPDependencies 建立的运行时状态.
// 用于配置热重启 —— 供 Reload 调用,不涉及 control plane 组件.
func stopSIPDependencies(ctx context.Context) error {
	// Revoke transfer admission before stopping the barrier's runtime. A new
	// facade is published only after its recovery worker has been registered.
	gbroutes.SetDeviceTransferBarrier(nil)
	// Remove the facade before stopping any dependency it can call. Reload
	// installs a fresh bundle only after all new business runtimes are ready.
	runtime := captureSIPShutdownSnapshot()
	err := stopSIPDependenciesSnapshot(ctx, runtime)
	if err == nil {
		clearSIPShutdownGlobals()
	}
	return err
}

// alignPlaybackIntentBinding 保证 ServiceConfig.Intents 与实际 opener 的 Intent 子步骤能力一致。
//
// 回放的持久意图路径要求 RTP 侧实现 IntentRTPFactory;legacy opener(*zlmRTPOpener)
// 只有普通 Open,Service.Create 在进入持久意图分支时会做工厂断言
// (playback/service.go 的 s.rtp.(IntentRTPFactory)),断言失败直接返回 ErrRTPUnavailable。
// 该错误不是 ServiceError,mapPlaybackServiceError 落到兜底分支,对外表现为
// 502 + 「回放控制失败」,且不建会话、不调度媒体节点、不发 SIP INVITE。
//
// 因此 Intents 非 nil 时必须只与具备 Intent 能力的 opener 搭配;
// 不匹配时返回 (nil, true) 表示已降级到 legacy 绑定,由调用方记录告警。
func alignPlaybackIntentBinding(opener gbplayback.RTPOpener, intents *playauth.DeviceOperationIntentStore) (*playauth.DeviceOperationIntentStore, bool) {
	if intents == nil {
		return nil, false
	}
	if _, ok := opener.(gbplayback.IntentRTPFactory); ok {
		return intents, false
	}
	return nil, true
}

func setupPlaybackRuntime(cfg gbconfig.Config, inviter *uac.UAC, deviceOperations *playauth.DeviceOperationBarrier, intents *playauth.DeviceOperationIntentStore) {
	if inviter == nil || deviceOperations == nil || recordQueryService == nil || zlmRegistry == nil || zlmScheduler == nil ||
		zlmLocationMap == nil || zlmServerConfigCache == nil {
		SetPlaybackService(nil, nil)
		playbackRegistry = nil
		playbackMetrics = nil
		app.ZapLog.Info("GB28181 设备录像回放 service 跳过装配(UAC/RecordInfo/ZLM 依赖未就绪)")
		return
	}
	opener := gbplayback.NewZLMRTPOpener(zlmRegistry, zlmLocationMap, nil)
	intents, legacyBinding := alignPlaybackIntentBinding(opener, intents)
	if legacyBinding {
		app.ZapLog.Warn("GB28181 设备录像回放运行在 legacy 媒体路径(装配的 opener 不具备 Intent 子步骤能力,已关闭持久回放意图;若继续传入 Intents 会让每次创建会话以 502 失败)",
			zap.String("event", "gb28181.lifecycle.playback_legacy_binding"))
	}
	playbackMetrics = &gbplayback.Metrics{}
	registry := gbplayback.NewRegistry(gbplayback.RegistryConfig{
		IdleTimeout: cfg.Playback.IdleTimeout(),
		MaxSession:  cfg.Playback.MaxSession(),
		Metrics:     playbackMetrics,
	})
	playbackRegistry = registry
	service := gbplayback.NewService(
		registry,
		gbplayback.NewZLMNodePicker(zlmScheduler, cfg.SIP.ServerID),
		opener,
		uac.NewPlaybackAdapter(inviter),
		gbplayback.NewZLMMediaWaiter(zlmRegistry, zlmLocationMap, gbroutes.StreamNotifier(), zlmServerConfigCache, nil),
		gbplayback.ServiceConfig{ServerID: cfg.SIP.ServerID, MediaWait: cfg.Playback.MediaWait(), Metrics: playbackMetrics, DeviceOperations: deviceOperations, Intents: intents,
			RequireIntents: func() bool { return false }},
	)
	if trafficResolver != nil {
		service.SetMediaReadyObserver(func(session gbplayback.Session) {
			nodeID, _ := strconv.ParseInt(session.NodeID, 10, 64)
			trafficResolver.RegisterPlayback(traffic.PlaybackBinding{
				NodeID: nodeID, StreamID: session.StreamID, SessionID: session.ID,
				DeviceCode: session.DeviceID, ChannelCode: session.ChannelID, MediaKind: traffic.MediaKindPlayback,
			})
		})
	}
	service.StartSweeper(context.Background(), time.Second)
	SetPlaybackService(service, recordQueryService.Snapshots())
	app.ZapLog.Info("GB28181 设备录像回放 service 已装配(ZLM scheduler + Playback UAC)")
}

func stopPTZRuntime() error {
	gbhandler.SetCapabilityRefresher(nil)
	openAPIPTZRoot.Clear()
	gbroutes.SetDeviceMgmtPTZRuntime(nil, nil)
	if sipServer != nil {
		if setter, ok := sipServer.(interface {
			SetPTZMessageProcessor(gbhandler.PTZMessageProcessor)
		}); ok {
			setter.SetPTZMessageProcessor(nil)
		}
	}
	if ptzService != nil {
		ptzService.Retire()
	}
	if ptzScheduler != nil {
		ptzScheduler.Stop()
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if owner, ok := ptzScheduler.(interface{ FlushResults(context.Context) error }); ok {
		if err := owner.FlushResults(ctx); err != nil {
			return err
		}
	}
	if ptzService != nil {
		if err := ptzService.FlushResults(ctx); err != nil {
			return err
		}
	}
	ptzScheduler = nil
	ptzService = nil
	return nil
}

// recordCacheService 持有「设备录像缓存到服务器」的任务编排器（供优雅关闭引用）。
var recordCacheService *recordcache.Service

// recordCacheDownloads 是录像缓存「票据下载」的任务登记处。
//
// ⛔ 与云端录像**各用一个实例**：两者的并发预算、票据命名空间、生命周期
// 互不干扰，共用一份会让"缓存下载占满额度导致云录像下不了"这类问题极难排查。
var recordCacheDownloads *gbrecording.DownloadRegistry

// setupRecordCacheRuntime 装配设备录像缓存任务的编排器。
//
// 编排是**轮询驱动**的（每 TickInterval 扫一遍 queued/running 任务），
// 所以进程重启后不需要额外的恢复流程：库里状态是什么，下一轮 tick 就接着推。
// recordCacheLeasesAdapter 把 play.SourceLeaseRegistry 适配成 recordcache.SourceLeases。
//
// ⛔ Go 的接口是结构化匹配，但**方法签名里的具名类型必须逐字相同**：
// registry.Acquire 返回 *play.SourceLease，与 recordcache.SourceLease 是不同类型，
// 直接传会报 `wrong type for method Acquire` —— 看着像"少了个方法"，
// 其实只是返回类型不同名。包一层适配即可。
type recordCacheLeasesAdapter struct{ registry *play.SourceLeaseRegistry }

func (a recordCacheLeasesAdapter) Acquire(streamID string, generation uint64, consumer string) recordcache.SourceLease {
	if a.registry == nil {
		return nil
	}
	return a.registry.Acquire(streamID, generation, consumer)
}

func setupRecordCacheRuntime() {
	if app.DB() == nil || playbackService == nil || recordQueryService == nil || zlmRegistry == nil {
		recordCacheService = nil
		recordCacheLeases = nil
		recordCacheDownloads = nil
		gbcontrollers.SetRecordCacheRuntime(nil)
		gbroutes.SetRecordCacheSourceLeaseChecker(nil)
		app.ZapLog.Info("GB28181 录像缓存 service 跳过装配(DB/回放/录像查询/ZLM 依赖未就绪)",
			zap.String("event", "gb28181.lifecycle.record_cache_skipped"))
		return
	}
	repo := recordcache.NewGormRepo(app.DB())
	// ⛔ 保流租约：录制器在 ZLM 眼里不算 reader，回放流建起来 ~20 秒后
	// （general.streamNoneReaderDelayMS=20000）ZLM 就会问平台要不要关；
	// 平台的通道级策略拿 pb- 流名去通道表查不到 → 判「关」→ 正在录制的流被拆。
	// 走 recordingplan 的同一条租约通道登记后，hook 会回 close=false 保住流。
	recordCacheLeases = play.NewSourceLeaseRegistry()
	recordCacheDownloads = gbrecording.NewDownloadRegistry(gbrecording.DownloadRegistryConfig{})
	service := recordcache.NewService(recordcache.Options{
		Repo:     repo,
		Targets:  repo,
		Playback: playbackService,
		Leases:   recordCacheLeasesAdapter{registry: recordCacheLeases},
		// 真实时长/大小来自 gb_recording_file（on_record_mp4 hook 已准确入库）；
		// ZLM 的 getMp4RecordFile 不回这两项，只有它会让进度永远停在 0。
		FileIndex: recordcache.NewGormSegmentFileIndex(app.DB()),
		Snapshots: recordQueryService.Snapshots(),
		Nodes:     zlmRegistry,
		Client:    func(n *node.Node) recordcache.Recorder { return gbzlm.NewClientForNode(n) },
		// 同源下载复用云端录像那套代理（Range 透传 + Content-Disposition + 超时/中断处理）。
		Content: gbrecording.NewContentProxy(),
		// 票据下载（浏览器原生下载）：见 recordcache/download.go。
		Downloads: recordCacheDownloads,
		Speed:     recordcache.NewGormSpeedSource(app.DB()),
		// 保留天数与服务配置页的「云端录像默认保留天数」是**同一个值**：
		// 缓存产出与云端录像产出走同一条保留策略，不另起一套配置。
		RetentionDays: gbcontrollers.CloudRecordingRetentionDays,
		TailTolerance: func() time.Duration {
			return time.Duration(gbconfig.CurrentRecordCacheTailToleranceSec()) * time.Second
		},
		DefaultProtocol: gbconfig.CurrentDefaultPlaybackProtocol(),
	})
	gbroutes.SetRecordCacheSourceLeaseChecker(recordCacheLeases)
	service.Start(context.Background())
	recordCacheService = service
	gbcontrollers.SetRecordCacheRuntime(service)
	app.ZapLog.Info("GB28181 录像缓存 service 已装配(服务器后台缓存 + 任务管理)",
		zap.String("event", "gb28181.lifecycle.record_cache_ready"))
}

// CloseRecordCacheRuntime 停止编排循环并卸载控制器。
func CloseRecordCacheRuntime() {
	if recordCacheService != nil {
		// Close 会释放全部保流租约（残留租约会让 ZLM 一直不回收那些流）。
		recordCacheService.Close()
		recordCacheService = nil
	}
	gbroutes.SetRecordCacheSourceLeaseChecker(nil)
	recordCacheLeases = nil
	if recordCacheDownloads != nil {
		// 关掉登记处会取消所有在途下载（浏览器那边表现为下载中断）。
		recordCacheDownloads.Close()
		recordCacheDownloads = nil
	}
	gbcontrollers.SetRecordCacheRuntime(nil)
}

func setupRecordingRuntime(cfg gbconfig.Config) {
	if playSvc == nil || zlmRegistry == nil || zlmLocationMap == nil {
		recordingRepo = nil
		recordingSvc = nil
		gbroutes.SetRecordingService(nil, nil, nil)
		app.ZapLog.Info("GB28181 云端录像 service 跳过装配(play/registry/locationMap 未就绪)")
		return
	}
	repo := gbrecording.NewGormRepo(app.DB())
	recordingRepo = repo
	recordingSvc = gbrecording.NewService(repo, zlmLocationMap, zlmRegistry,
		func(n *node.Node) gbrecording.RecorderClient { return gbzlm.NewClientForNode(n) })
	indexer := gbrecording.NewFileIndexer(repo, zlmLocationMap)
	gbroutes.SetRecordingService(recordingSvc, zlmRegistry, indexer)
	recordingPlanLeases = play.NewSourceLeaseRegistry()
	recordingPlanLive := play.NewSystemLiveEnsurer(playSvc, playauth.NewDeviceSecurityStore(app.DB()))
	recordingPlanOrchestrator := recordingplan.NewOrchestrator(recordingPlanLive, recordingSvc, recordingPlanLeases, playSvc)
	recordingPlanOrchestrator.SetCombinedLeaseChecker(gbroutes.OtherConsumerSourceLeaseChecker())
	planEnabled := cfg.Recording.PlanEnabled
	recordingPlanEngine = recordingplan.NewEngine(app.DB(), recordingPlanOrchestrator, recordingplan.EngineOptions{
		InstanceID: uuid.NewString(), BatchSize: 200, Workers: 8, DeviceConcurrency: 2,
		BoundaryJitter: 5 * time.Second, LeaseTTL: 15 * time.Second, Enabled: &planEnabled,
	})
	recordingPlanEngine.SetLiveCurrentProvider(playSvc)
	executors.SetRecordingPlanRuntime(recordingPlanEngine)
	device.SetStatusObserver(recordingPlanEngine)
	gbroutes.SetRecordingPlanSourceLeaseChecker(recordingPlanLeases)
	gbroutes.SetRecordingPlanStreamObserver(recordingPlanEngine)
	app.ZapLog.Info("GB28181 云端录像 service / Hook 已装配")

	if cfg.Recording.ReconcileIntervalSec <= 0 {
		app.ZapLog.Info("GB28181 云端录像周期对账未启用(reconcile_interval_sec=0)")
	} else {
		interval := time.Duration(cfg.Recording.ReconcileIntervalSec) * time.Second
		recordingReconciler = gbrecording.NewReconciler(repo, recordingSvc, interval, 10*time.Second)
		recordingReconciler.Start(context.Background())
		app.ZapLog.Info("GB28181 云端录像 reconciler 已启动", zap.String("event", "gb28181.lifecycle.recording_reconciler_started"), zap.Duration("interval", interval))
	}

	catalogReconciler := gbrecording.NewCatalogReconciler(repo, zlmLocationMap, zlmRegistry,
		func(n *node.Node) gbrecording.CatalogRecordClient { return gbzlm.NewClientForNode(n) })
	catalogReconciler.ConfigureLookbackDays(cfg.Recording.CatalogPeriodicLookbackDays, cfg.Recording.CatalogManualLookbackDays)
	catalogInterval := time.Duration(cfg.Recording.CatalogReconcileIntervalSec) * time.Second
	recordingCatalogScheduler = gbrecording.NewCatalogReconcileScheduler(catalogReconciler, zlmRegistry, catalogInterval, 10*time.Second)
	recordingCatalogScheduler.Start(context.Background())

	var capabilitySigner *gbrecording.CapabilitySigner
	jwtRootKey := strings.TrimSpace(app.ConfigYml.GetString("token.jwttokensignkey"))
	capabilityKey := strings.TrimSpace(os.Getenv(strings.TrimSpace(cfg.Recording.CapabilityKeyEnv)))
	explicitCapabilityKey := capabilityKey != ""
	keySource := "应用根密钥派生"
	if !explicitCapabilityKey {
		derivedKey, err := gbrecording.DeriveCapabilityKey([]byte(jwtRootKey))
		if err != nil {
			app.ZapLog.Warn("GB28181 云端录像 capability 密钥无法派生(JWT 根密钥为空)")
		} else {
			capabilityKey = string(derivedKey)
		}
	} else {
		keySource = "环境变量"
	}
	keyReused := explicitCapabilityKey && (capabilityKey == jwtRootKey || capabilityKey == cfg.ZLM.Secret)
	if !keyReused && explicitCapabilityKey {
		for _, n := range zlmRegistry.List() {
			if capabilityKey == n.APISecret {
				keyReused = true
				break
			}
		}
	}
	if keyReused {
		app.ZapLog.Warn("GB28181 云端录像 capability 密钥拒绝装配(禁止复用 JWT/ZLM secret)")
	} else if signer, err := gbrecording.NewCapabilitySigner([]byte(capabilityKey), "recording-v1"); err != nil {
		app.ZapLog.Warn("GB28181 云端录像 capability 密钥未配置或长度不足")
	} else {
		capabilitySigner = signer
		app.ZapLog.Info("GB28181 云端录像 capability signer 已装配", zap.String("event", "gb28181.lifecycle.recording_signer_assembled"), zap.String("key_source", keySource))
	}
	catalogService := gbrecording.NewCatalogService(gbrecording.CatalogServiceConfig{
		Repo: repo, Nodes: zlmRegistry, Scheduler: recordingCatalogScheduler, Signer: capabilitySigner,
		ResolveAccess: func(ctx context.Context, userID uint) (gbrecording.CatalogAccess, error) {
			access, err := datascope.ResolveOwnerDeptAccessByUserID(ctx, app.DB(), userID)
			if errors.Is(err, datascope.ErrOwnerDeptAccessDenied) {
				return gbrecording.CatalogAccess{}, gbrecording.ErrCatalogAccessRevoked
			}
			return gbrecording.CatalogAccess{FullAccess: access.FullAccess, DeptIDs: access.DeptIDs}, err
		},
		CheckPermission: func(_ context.Context, userID uint, path, method string) (bool, error) {
			if app.CasbinV2 == nil {
				return false, errors.New("casbin unavailable")
			}
			return app.CasbinV2.Enforce(fmt.Sprintf("user_%d", userID), path, method, "")
		},
		NewDownloader:    func(n *node.Node) gbrecording.ContentDownloader { return gbzlm.NewClientForNode(n) },
		NewFileClient:    func(n *node.Node) gbrecording.CatalogFileClient { return gbzlm.NewClientForNode(n) },
		RecordingStopper: recordingSvc,
		Downloads:        gbrecording.NewDownloadRegistry(gbrecording.DownloadRegistryConfig{}),
	})
	recordingCatalogService = catalogService
	gbroutes.SetCloudRecordingCatalogService(catalogService)
	app.ZapLog.Info("GB28181 云端录像目录对账已装配", zap.String("event", "gb28181.lifecycle.recording_catalog_assembled"), zap.Duration("interval", catalogInterval))
}

type broadcastSIPAdapter struct{ service *gbtalk.Service }

func (a broadcastSIPAdapter) PrepareBroadcastInvite(ctx context.Context, request gbhandler.BroadcastInviteRequest) (gbhandler.BroadcastInviteResponse, error) {
	prepared, err := a.service.PrepareBroadcastInvite(ctx, gbtalk.BroadcastInvite{
		PeerID: request.PeerID, TargetID: request.TargetID, CallID: request.CallID, CSeq: request.CSeq, SDP: request.SDP,
	})
	return gbhandler.BroadcastInviteResponse{SessionID: prepared.SessionID, AnswerSDP: prepared.AnswerSDP}, err
}

func (a broadcastSIPAdapter) OnBroadcastAck(ctx context.Context, callID string) error {
	return a.service.OnBroadcastAck(ctx, callID)
}

func (a broadcastSIPAdapter) OnBroadcastBye(ctx context.Context, callID string) error {
	return a.service.OnBroadcastBye(ctx, callID)
}

type broadcastRuntimeServer interface {
	SetBroadcastMessageProcessor(gbhandler.BroadcastMessageProcessor)
	SetBroadcastInviteProcessor(gbhandler.BroadcastInviteProcessor)
	ByeBroadcast(context.Context, string) error
}

func setupTalkRuntime(cfg gbconfig.Config, server sipRuntimeServer) {
	var inviter *uac.UAC
	var broadcastRuntime broadcastRuntimeServer
	if server != nil {
		inviter = server.UAC()
		if runtime, ok := server.(broadcastRuntimeServer); ok {
			broadcastRuntime = runtime
		}
	}
	if talkSvc != nil || talkCleanupWorker != nil {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		if err := stopTalkRuntime(ctx); err != nil && app.ZapLog != nil {
			app.ZapLog.Warn("重装 TALK runtime 时旧实例收尾失败", zap.String("event", "gb28181.talk.runtime_stop_failed"), logging.Error(err))
		}
		cancel()
	}
	if inviter == nil || app.DB() == nil || zlmRegistry == nil || zlmScheduler == nil || zlmLocationMap == nil || zlmServerConfigCache == nil {
		talkRepo = nil
		gbroutes.SetTalkService(nil, nil)
		app.ZapLog.Info("GB28181 语音对讲 service 跳过装配(依赖未就绪)")
		return
	}
	if !app.DB().Migrator().HasTable(&gbmodels.GbTalkSession{}) {
		talkRepo = nil
		gbroutes.SetTalkService(nil, nil)
		app.ZapLog.Warn("GB28181 语音对讲表未迁移,service 跳过装配")
		return
	}
	repo := gbtalk.NewGormRepo(app.DB())
	service := gbtalk.NewService(
		repo, zlmRegistry, zlmLocationMap,
		schedulerPickerAdapter{m: zlmScheduler}, zlmServerConfigCache, time.Now,
	)
	service.ConfigureActivation(gbtalk.ActivationDependencies{
		Inviter: inviter, Targets: gbtalk.NewGormTargetLoader(app.DB()),
		Platform:        gbtalk.ActivationPlatform{ServerID: cfg.SIP.ServerID},
		BroadcastSender: inviter, BroadcastDialogs: broadcastRuntime,
	})
	recoveryCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	if err := service.Recover(recoveryCtx); err != nil {
		app.ZapLog.Warn("GB28181 语音对讲启动恢复存在清理失败", zap.String("event", "gb28181.talk.startup_cleanup_failed"), zap.Error(err))
	}
	cancel()
	talkSvc = service
	talkRepo = repo
	gbroutes.SetTalkService(service, zlmRegistry)
	if broadcastRuntime != nil {
		broadcastRuntime.SetBroadcastMessageProcessor(service)
		broadcastRuntime.SetBroadcastInviteProcessor(broadcastSIPAdapter{service: service})
	}
	background := sipGenerationBackground
	if background == nil {
		background = &asyncgroup.Group{}
		sipGenerationBackground = background
	}
	inviter.SetTalkByeHandler(func(metadata uac.TalkDialogMetadata) {
		if !background.Go(func() {
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			if err := service.OnRemoteBye(ctx, metadata.CallID); err != nil {
				app.ZapLog.Warn("设备 TALK BYE 清理失败", zap.String("event", "gb28181.talk.remote_bye_cleanup_failed"), zap.String("call_id", metadata.CallID), zap.Error(err))
			}
		}) {
			app.Log(context.Background()).Named("talk").Warn("TALK BYE 清理未接纳",
				zap.String("event", "talk.remote_bye_cleanup_rejected"))
		}
	})
	talkCleanupWorker = service.StartCleanupWorker(time.Second)
	app.ZapLog.Info("GB28181 语音对讲 service / Hook / 租约扫描已装配")
}

func stopTalkRuntime(ctx context.Context) error {
	var stopErr error
	if talkCleanupWorker != nil {
		talkCleanupWorker.Stop()
		talkCleanupWorker = nil
	}
	service := talkSvc
	if broadcastRuntime, ok := sipServer.(broadcastRuntimeServer); ok {
		broadcastRuntime.SetBroadcastMessageProcessor(nil)
		broadcastRuntime.SetBroadcastInviteProcessor(nil)
	}
	if sipServer != nil {
		if sipServer.UAC() != nil {
			sipServer.UAC().SetTalkByeHandler(nil)
		}
	}
	if service != nil {
		if err := service.Shutdown(ctx); err != nil {
			stopErr = err
			app.Log(ctx).Named("talk").Warn("Talk shutdown incomplete", zap.String("event", "talk.shutdown_incomplete"), logging.Error(err))
		}
	}
	talkSvc = nil
	talkRepo = nil
	gbroutes.SetTalkService(nil, nil)
	return stopErr
}

// ReloadSIP 触发一次热重启:关旧 SIP 依赖 → 从 DB 重新读配置 → 启新的.
// 由 SetupController.SaveConfig 保存后调用,让用户不需要重启进程.
// 失败时 runtime state 会被 MarkFailed,不 panic.
func ReloadSIP(authority *processauthority.Authority) error {
	reloadMu.Lock()
	defer reloadMu.Unlock()

	cfg := gbconfig.Load()
	sipLifecycleMu.Lock()
	if stopping {
		sipLifecycleMu.Unlock()
		return errors.New("gb28181 正在停止,拒绝 SIP 热重载")
	}
	sipLifecycleMu.Unlock()
	if !cfg.Enabled {
		return errors.New("gb28181 未在 config.yml 启用,无法热启动")
	}
	sipCfg, ok, err := loadSIPConfigFromDB(cfg)
	if err != nil {
		sipRuntimeStatus.MarkFailed(err.Error())
		return err
	}
	if !ok {
		sipRuntimeStatus.MarkUnconfigured()
		return errors.New("DB 里没有 SIP 配置,无法热启动")
	}
	if err := gbconfig.EnsurePlayAuthActiveKey(app.ConfigYml); err != nil {
		if gbconfig.CurrentPlayAuthSettings().Enabled {
			sipRuntimeStatus.MarkFailed(err.Error())
			return fmt.Errorf("初始化播放鉴权密钥失败: %w", err)
		}
		// 降 INFO：判定同 Start 里那一处（鉴权本就关闭 → 没牺牲任何能力），见上文注释。
		app.ZapLog.Info("GB28181 播放鉴权密钥初始化失败,鉴权保持关闭", zap.String("event", "gb28181.playauth.reload_key_init_failed_auth_off"), zap.Error(err))
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	run, err := reloadSIPGeneration(ctx)
	if err != nil {
		sipRuntimeStatus.MarkFailed(err.Error())
		return err
	}
	if run != nil {
		if err := run.generation.Wait(ctx); err != nil {
			if shutdownDone(run.generation) {
				finishReloadGeneration(run, err)
			}
			sipRuntimeStatus.MarkFailed(err.Error())
			return err
		}
		finishReloadGeneration(run, nil)
	}
	sipLifecycleMu.Lock()
	if stopping {
		sipLifecycleMu.Unlock()
		return errors.New("gb28181 正在停止,拒绝 SIP 热重载")
	}
	err = startSIPDependencies(sipCfg, authority, false)
	sipLifecycleMu.Unlock()
	if err != nil {
		sipRuntimeStatus.MarkFailed(err.Error())
		return err
	}
	return nil
}

// reloadZLMPlatformMediaDefaults reloads the Hook/Stream defaults saved by the
// SIP setup wizard and applies them to every active media node. It is kept
// separate from ReloadSIP so a SIP restart and a ZLM convergence failure are
// reported independently through the shared setup save result.
func reloadZLMPlatformMediaDefaults() error {
	if zlmNodeService == nil || app.DB() == nil {
		return nil
	}
	row, err := gbsetup.NewSIPConfigRepository(app.DB()).Get(context.Background())
	if err != nil {
		return fmt.Errorf("读取平台媒体网络默认值失败: %w", err)
	}
	if row == nil {
		return nil
	}
	// 热重载同样要带上「留空 ⇒ 跟随网卡」的兜底，否则保存后进程内生效的地址
	// 会和下次重启后装配出来的地址不一致（表现为「重启一次才好」）。
	mediaPolicy := gbsetup.SystemMediaAddressPolicy(row.DeploymentMode, row.ListenIP, row.AdvertiseIP)
	streamHost := firstNonEmpty(row.StreamIP, mediaPolicy.StreamIP, gbconfig.Load().ZLM.EffectivePlaybackHost())
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	return zlmNodeService.ReloadPlatformMediaDefaults(ctx,
		firstNonEmpty(row.HookIP, mediaPolicy.HookIP),
		firstNonEmpty(row.SDPIP, mediaPolicy.SDPIP),
		streamHost)
}

func setupTraceController(cfg gbconfig.Config, runtime gbtrace.Runtime) {
	access := gbcontrollers.NewGormTraceAdminAccess(app.DB())
	var query gbcontrollers.TraceQueryService
	var capture gbcontrollers.TraceCaptureService
	if cfg.Trace.Enabled {
		query = gbtrace.QueryServiceFromRuntime(runtime)
		if app.DB() != nil {
			capture = gbtrace.NewCaptureService(app.DB(), access, time.Now)
		}
	}
	traceCtrl := gbcontrollers.NewTraceController(query, capture, access)
	// SSE stream hub 从 module 拿,给 TraceController.Stream 用
	if streamer, ok := runtime.(interface{ StreamHub() *gbtrace.StreamHub }); ok && cfg.Trace.Enabled {
		traceCtrl.SetStreamProvider(traceStreamProvider{hub: streamer.StreamHub()})
	}
	gbroutes.SetTraceController(traceCtrl)
}

// traceStreamProvider 适配 TraceStreamProvider 接口
type traceStreamProvider struct {
	hub *gbtrace.StreamHub
}

func (p traceStreamProvider) Hub() *gbtrace.StreamHub { return p.hub }

// setupZLMRegistry 启动时从 DB 加载所有节点;若空表,用 yaml cfg.ZLM seed 第一节点
// DB 不可达则 registry 为 nil(继续走 deprecated 单节点路径,降级容错)
func setupZLMRegistry(cfg gbconfig.Config) {
	if app.DB() == nil {
		app.ZapLog.Warn("GB28181 DB 不可用,跳过 ZLM Registry 装配(走 deprecated 单节点路径)",
			zap.String("event", "zlm.registry.db_unavailable"))
		return
	}
	repo := gbzlmrepo.NewMetaNodeRepo(app.DB())
	reg := node.NewRegistry(repo)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := reg.LoadAll(ctx); err != nil {
		app.ZapLog.Warn("GB28181 ZLM Registry LoadAll 失败,可能 meta_node 表未建",
			zap.String("event", "zlm.registry.load_failed"), zap.Error(err))
		return
	}
	if len(reg.List()) == 0 && cfg.ZLM.Host != "" {
		// 空表 + yaml 有配置 → seed 第一节点(单节点过渡)
		seeded, err := seedDefaultNode(ctx, reg, cfg, defaultZLMConfigRead)
		if err != nil {
			app.ZapLog.Warn("GB28181 ZLM 默认节点 seed 失败",
				zap.String("event", "zlm.node.default_seed_failed"), zap.Error(err))
		} else {
			app.Log(ctx).Named("zlm.node").Info("GB28181 ZLM 已 seed 默认节点",
				zap.String("event", "zlm.node.default_seeded"),
				zap.Int64("node_id", seeded.Node.ID),
				zap.String("uuid", seeded.Node.MediaServerUUID),
				zap.String("endpoint", seeded.Node.HTTPEndpoint()),
				zap.Int("rtp_port_start", seeded.RTPPortStart),
				zap.Int("rtp_port_end", seeded.RTPPortEnd),
				zap.String("source", seeded.RangeSource))
		}
	}
	zlmRegistry = reg
	gbroutes.SetHookAuthResolver(reg)
	zlmServerConfigCache = gbzlm.NewServerConfigCache(gbzlm.FetchViaRegistry(reg))
	app.ZapLog.Info("GB28181 ZLM Registry 已装配",
		zap.String("event", "zlm.registry.ready"), zap.Int("nodes", len(reg.List())))

	// 启动主动探活:治"重启后 30 秒点播黑洞"(spec: zlm-startup-probe)
	// 独立 goroutine 不阻塞主流程;失败降级 = 当前行为(等 ZLM 下次心跳翻转)
	startupProbeDone = runStartupProbe(reg)
}

// seedDefaultNode 空表 + yaml 有配置时登记"默认节点"(单节点过渡)。
//
// 收流范围尽量取端点实际配置 —— 真源是 ZLM 自己的 `[rtp_proxy] port_range`
// (见 node.ParseRTPPortRange 顶部注释):平台登记值只用来算端口容量,登记段比实际段
// 大时调度会一直以为节点很空,直到 ZLM 端口真的耗光、推流开始失败。所以首启就尽量
// 问一次 ZLM,而不是写死出厂默认。
//
// ⛔ 但**首启时 ZLM 完全可能还没起来**(绿色包重启、平台与 ZLM 分开启动都常见),
// 所以这一步必须 best-effort + 短超时:探不到就回退出厂默认,并把 RangeSource 标成
// default 让现场一眼看出这条记录是"猜的"。永久偏差由启动探活兜底 —— 探活成功后会
// 用端点实际配置再纠正一次(probe.Prober 的 RangeReconciler)。
func seedDefaultNode(ctx context.Context, reg *node.Registry, cfg gbconfig.Config, read zlmConfigReader) (seedOutcome, error) {
	// ⛔⛔ 节点身份标识**优先取配置的固定值**，为空才随机。
	//   随机的后果不是"多点随机"这么简单：它会被 apply.go 通过
	//   setServerConfig **持久化进 ZLM 的 config.ini**
	//   （ZLM 把 setServerConfig 的结果写回自己的配置文件），
	//   于是随机值一旦落盘就固化下来 —— 此后即便改了配置，
	//   ZLM 那侧也不会跟着变，hook 归属校验就再也对不上。
	//   绿色包/交付场景必须给固定值（见 ZLMConfig.MediaServerID 注释）。
	uuidStr := strings.TrimSpace(cfg.ZLM.MediaServerID)
	if uuidStr == "" {
		uuidStr = uuid.NewString()
	}
	start, end, source := resolveSeedRTPRangeWith(ctx, cfg, read)
	added, err := reg.Add(ctx, node.Node{
		Name:            "zlm-default",
		Host:            cfg.ZLM.Host,
		PlaybackHost:    cfg.ZLM.PlaybackHost,
		APIPort:         cfg.ZLM.HTTPPort,
		APISecret:       cfg.ZLM.Secret,
		MediaServerUUID: uuidStr,
		Weight:          50,
		State:           node.StateActive,
		RTPPortStart:    start,
		RTPPortEnd:      end,
	})
	if err != nil {
		return seedOutcome{}, err
	}
	return seedOutcome{Node: added, RTPPortStart: start, RTPPortEnd: end, RangeSource: source}, nil
}

// seedOutcome 默认节点 seed 的结果。
//
// 把"收流范围是探到的还是猜的"显式带出来:日志要能一眼看出这条记录可不可信,
// 测试也要能断言"探测成功时登记的是端点实际段，而不是写死的出厂默认"。
type seedOutcome struct {
	Node         *node.Node
	RTPPortStart int
	RTPPortEnd   int
	RangeSource  string // "probe" = 端点实际配置;"default" = 回退出厂默认
}

// defaultZLMConfigRead 生产读法:直接问目标 ZLM 要整份配置。
func defaultZLMConfigRead(ctx context.Context, target *node.Node) (map[string]string, error) {
	return gbzlm.NewClientForNode(target).GetServerConfig(ctx)
}

// zlmConfigReader 读一台 ZLM 的完整配置(生产:defaultZLMConfigRead;测试:打桩)。
// 抽成参数是为了让"探测失败必须回退"这条分支可被确定性测到,而不是靠连不通的地址。
type zlmConfigReader func(ctx context.Context, target *node.Node) (map[string]string, error)

func resolveSeedRTPRangeWith(ctx context.Context, cfg gbconfig.Config, read zlmConfigReader) (start, end int, source string) {
	start, end = seedRTPRangeFallback()
	source = "default"
	probeCtx, cancel := context.WithTimeout(ctx, seedRTPRangeProbeTimeout)
	defer cancel()
	candidate := node.Node{Host: cfg.ZLM.Host, APIPort: cfg.ZLM.HTTPPort, APISecret: cfg.ZLM.Secret}
	config, err := read(probeCtx, &candidate)
	if err != nil {
		// ⛔ 这条 warn 必须留着：探测失败会**静默**回退出厂默认 30000-35000，
		//   而节点照样登记成功、探活照样 pass ⇒ 现场只会看到「点播没画面」，
		//   完全指不到"登记的收流段和 ZLM 实际段不一致"。
		//   实测：容器版把 ZLM 起在 53004/53014-53063，seed 却登记 30000-35000。
		if app.ZapLog != nil {
			app.ZapLog.Warn("GB28181 ZLM 收流段探测失败,回退出厂默认",
				zap.String("event", "zlm.seed.rtp_range_probe_failed"),
				zap.String("endpoint", candidate.HTTPEndpoint()),
				zap.Bool("secret_set", candidate.APISecret != ""),
				zap.Error(err))
		}
		return start, end, "default"
	}
	if detected := node.ParseServerConfig(config); detected.RTPPortRangeStart > 0 {
		return detected.RTPPortRangeStart, detected.RTPPortRangeEnd, "probe"
	}
	if app.ZapLog != nil {
		app.ZapLog.Warn("GB28181 ZLM 收流段解析失败,回退出厂默认",
			zap.String("event", "zlm.seed.rtp_range_parse_failed"),
			zap.String("endpoint", candidate.HTTPEndpoint()),
			zap.String("raw", config["rtp_proxy.port_range"]))
	}
	return start, end, "default"
}

// seedRTPRangeFallback ZLM 出厂默认收流段(30000-35000)。探测不到时按它登记,
// 与本次改动之前的行为一致 —— 不许把 0 写进库(那会让容量计算直接归零)。
func seedRTPRangeFallback() (int, int) { return 30000, 35000 }

// seedRTPRangeProbeTimeout 首启探测收流范围的上限。
//
// ⛔ 必须短:ZLM 比平台晚起是常态,seed 不能因此拖住整个启动流程。
const seedRTPRangeProbeTimeout = 2 * time.Second

// runStartupProbe 对 Registry 中所有节点跑一次主动探活。
//
// 独立 goroutine 内执行,3 秒超时,不阻塞 bootstrap。
// 探活成功 → registry.MarkActive(节点 State 从 offline 翻回 active,内存+DB)
// 探活失败 → 保持 State 不动(下次 ZLM 心跳到达时 Collector 会自愈)
func runStartupProbe(reg *node.Registry) <-chan struct{} {
	done := make(chan struct{})
	factory := func(n *node.Node) gbzlmprobe.Client { return gbzlm.NewClientForNode(n) }
	prober := gbzlmprobe.New(reg, factory, 3*time.Second, app.ZapLog)
	// 探活已把端点整份配置拿回来了，顺手把登记的收流范围对齐到真源（见 seedDefaultNode）。
	prober.SetRangeReconciler(reg)
	go func() {
		defer close(done)
		// 独立 background ctx:探活是一次性任务,不跟 heartbeat 生命周期绑定
		// (heartbeatCancel 此时还没建;单节点探活最多 3s 就退,不会泄漏)
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		prober.Run(ctx)
	}()
	return done
}

func setupTrafficRuntime() {
	gbroutes.SetFlowRuntime(nil, nil)
	trafficResolver = nil
	trafficRealtime = nil
	if trafficCancel != nil {
		trafficCancel()
		trafficCancel = nil
	}
	db := app.DB()
	if db == nil || zlmRegistry == nil {
		app.ZapLog.Info("GB28181 流量统计跳过装配(DB/ZLM Registry 未就绪)")
		return
	}
	for _, model := range []interface{}{
		&gbmodels.GbDeviceTrafficSession{}, &gbmodels.GbDeviceTrafficDaily{}, &gbmodels.GbDeviceTrafficHourly{}, &gbmodels.GbDeviceTrafficGap{},
	} {
		if !db.Migrator().HasTable(model) {
			app.ZapLog.Warn("GB28181 流量统计表未迁移,运行时跳过装配")
			return
		}
	}
	repo, err := traffic.NewGormRepository(db)
	if err != nil {
		app.ZapLog.Warn("GB28181 流量统计仓储装配失败", zap.String("event", "gb28181.traffic.repository_assemble_failed"), zap.Error(err))
		return
	}
	resolver := traffic.NewAttributionResolver()
	realtime := traffic.NewRealtimeStore(2 * time.Minute)
	flow := traffic.NewFlowService(repo, resolver, zlmRegistry, time.Now)
	sam := traffic.NewSampler(zlmRegistry, nil, repo, resolver, realtime, time.Now)
	ctx, cancel := context.WithCancel(context.Background())
	trafficCancel = cancel
	trafficResolver = resolver
	trafficRealtime = realtime
	gbroutes.SetFlowRuntime(zlmRegistry, flow)
	gbroutes.SetDeviceTrafficController(gbcontrollers.NewDeviceTrafficController(db, realtime, zlmRegistry, zlmLocationMap))
	trafficDone = sam.Start(ctx, time.Minute)
	trafficPrunerDone = traffic.StartSessionPruner(ctx, repo, time.Now, func(err error) {
		app.ZapLog.Warn("GB28181 终态流量会话清理失败", zap.String("event", "gb28181.traffic.session_cleanup_failed"), zap.Error(err))
	})
	app.ZapLog.Info("GB28181 流量统计 Hook / 采样器已装配", zap.String("event", "gb28181.lifecycle.traffic_hook_assembled"), zap.Duration("interval", time.Minute))
}

// setupZLMScheduler 装配调度器 Manager(M2 新增)
//
// 流程:
//  1. zlmRegistry 为 nil → 跳过,Manager 留空(SIP play 改造侧自降级到首节点)
//  2. 从 scheduler_setting 表读 algorithm 名(单行 id=1)
//  3. Manager.Switch(algorithm);失败 fallback "roundrobin";再失败留 nil
func setupZLMScheduler() {
	if zlmRegistry == nil {
		app.ZapLog.Warn("GB28181 ZLM Registry 未装配,跳过 Scheduler 装配",
			zap.String("event", "zlm.scheduler.registry_unavailable"))
		return
	}
	factory := gbzlmsched.NewFactory(zlmRegistry)
	manager := gbzlmsched.NewManager(factory)

	algorithm := "roundrobin"
	if app.DB() != nil {
		settingRepo := gbzlmrepo.NewSchedulerSettingRepo(app.DB())
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		s, err := settingRepo.GetCurrent(ctx)
		switch {
		case err != nil:
			app.ZapLog.Warn("GB28181 scheduler_setting 读取失败,fallback roundrobin",
				zap.String("event", "zlm.scheduler.setting_read_failed"), zap.Error(err))
		case s == nil:
			app.ZapLog.Info("GB28181 scheduler_setting 表空,fallback roundrobin")
		default:
			algorithm = s.Algorithm
		}
	}

	if err := manager.Switch(algorithm); err != nil {
		app.ZapLog.Warn("GB28181 Scheduler.Switch 失败,fallback roundrobin",
			zap.String("event", "zlm.scheduler.switch_failed"),
			zap.String("requested", algorithm), zap.Error(err))
		if err2 := manager.Switch("roundrobin"); err2 != nil {
			app.ZapLog.Error("GB28181 Scheduler 装配失败(roundrobin fallback 也失败,Manager 留空)",
				zap.String("event", "zlm.scheduler.assemble_failed"),
				zap.Error(err2))
			return
		}
		algorithm = "roundrobin"
	}
	zlmScheduler = manager
	app.ZapLog.Info("GB28181 ZLM Scheduler 已装配", zap.String("event", "gb28181.lifecycle.zlm_scheduler_assembled"), zap.String("algorithm", algorithm))
}

// setupZLMSchedulerLog 装配调度日志写入服务，过期清理由平台任务负责。
//
// 流程:
//  1. zlmScheduler 为 nil → 跳过(没 Manager 就没 Pick,没日志可写)
//  2. app.DB() 为 nil → 跳过(无 DB 持久化能力)
//  3. 起 LogService(buffer 1000)+ Manager.SetLogService 注入
//
// 整套通过 schedulerLogCancel 控制退出。
func setupZLMSchedulerLog() {
	if zlmScheduler == nil {
		app.ZapLog.Warn("GB28181 Scheduler 未装配,跳过调度日志服务",
			zap.String("event", "zlm.scheduler_log.skipped"))
		return
	}
	if app.DB() == nil {
		app.ZapLog.Warn("GB28181 DB 不可用,跳过调度日志服务",
			zap.String("event", "zlm.scheduler_log.db_unavailable"))
		return
	}
	inner := gbzlmrepo.NewGormSchedulerLogRepo(app.DB())
	adapter := schedulerLogRepoAdapter{inner: inner}
	svc := gbzlmsched.NewLogService(adapter, 1000)
	ctx, cancel := context.WithCancel(context.Background())
	svc.Start(ctx)

	zlmScheduler.SetLogService(svc)
	zlmSchedulerLog = svc
	schedulerLogCancel = cancel

	pruneDone := make(chan struct{})
	close(pruneDone)
	schedulerLogDone = pruneDone
	app.ZapLog.Info("GB28181 ZLM 调度日志服务已启动(buffer=1000, retention=platform-scheduler)")
}

// setupZLMSchedulerController 装配算法切换 + 日志查询 controller(M3 T3.3)
//
// 依赖 zlmScheduler(必须)+ zlmSchedulerLog(可空)+ scheduler_setting repo(可空)。
// 没 Manager 则跳过(没意义);DB 不可用则 SettingWriter 传 nil(切换仅内存)。
func setupZLMSchedulerController() {
	if zlmScheduler == nil {
		app.ZapLog.Warn("GB28181 Scheduler 未装配,跳过 Scheduler Controller",
			zap.String("event", "zlm.controller.scheduler_skipped"))
		return
	}
	var settingWriter gbcontrollers.SchedulerSettingWriter
	if app.DB() != nil {
		settingWriter = gbzlmrepo.NewSchedulerSettingRepo(app.DB())
	}
	ctrl := gbcontrollers.NewZLMSchedulerController(zlmScheduler, zlmSchedulerLog, settingWriter)
	gbroutes.SetZLMSchedulerController(ctrl)
	app.ZapLog.Info("GB28181 ZLM Scheduler Controller 已装配")
}

// pickInitialClient 取 Registry 首节点构造 Client(Apply Hook 配置用)
// Registry 在本函数之前已通过 setupZLMRegistry 加载并按需 yaml→DB seed,
// 因此正常路径下 List() 必然非空;若 DB 不可达 / seed 失败则返回 nil,上层降级跳过下发。
func pickInitialClient(_ gbconfig.Config) *gbzlm.Client {
	if zlmRegistry == nil {
		return nil
	}
	list := zlmRegistry.List()
	if len(list) == 0 {
		return nil
	}
	return gbzlm.NewClientForNode(list[0])
}

// runMetricsCleanup 周期清理过期配对(防内存泄漏);30s TTL
func runMetricsCleanup(a *metrics.Aggregator, stop <-chan struct{}) {
	tk := time.NewTicker(30 * time.Second)
	defer tk.Stop()
	for {
		select {
		case <-stop:
			return
		case <-tk.C:
			if n := a.CleanupExpiredPairs(30 * time.Second); n > 0 {
				app.ZapLog.Debug("GB28181 metrics 配对清理", zap.String("event", "gb28181.cleanup.metrics_pairs_pruned"), zap.Int("cleaned", n))
			}
		}
	}
}

// civilCodeServiceAdapter 适配 civilcode.Service 到 catalog.CivilCodeLookup 接口
type civilCodeServiceAdapter struct {
	svc *civilcode.Service
}

func (a *civilCodeServiceAdapter) Lookup(code string) interface{} {
	return a.svc.Lookup(code) // *SysCivilCode → interface{}
}

// setupCivilCodeService 初始化行政区划字典服务 + warm cache + 注入到 catalog
//
// 流程:
//  1. app.DB() 为 nil → 跳过(无 DB,catalog 4 层兜底降级到 L4:000000)
//  2. 构造 civilcode.Service + WarmCache(~3500 行,~400KB)
//  3. 注入到 catalog.SetCivilCodeLookup(L1/L2 校验字典存在性用)
//
// WarmCache 失败(表不存在 / 迁移未跑)→ zap.Warn + 跳过注入,catalog 降级 L4
func setupCivilCodeService() {
	if app.DB() == nil {
		app.ZapLog.Warn("GB28181 DB 不可用,跳过 CivilCode 字典服务(catalog 4 层兜底降级 L4:000000)")
		return
	}
	if seeded, err := civilcode.SeedIfEmpty(app.DB()); err != nil {
		app.ZapLog.Warn("GB28181 CivilCode 字典 seed 失败,catalog 4 层兜底可能降级 L4", zap.String("event", "gb28181.civilcode.seed_failed"),
			zap.Error(err))
	} else if seeded > 0 {
		app.ZapLog.Info("GB28181 CivilCode 字典 seed 完成", zap.String("event", "gb28181.civilcode.seeded"), zap.Int("count", seeded))
	}
	svc := civilcode.NewService(app.DB())
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := svc.WarmCache(ctx); err != nil {
		app.ZapLog.Warn("GB28181 CivilCode WarmCache 失败(可能 sys_civil_code 表未建),catalog 4 层兜底降级 L4", zap.String("event", "gb28181.civilcode.warm_cache_failed"),
			zap.Error(err))
		return
	}
	catalog.SetCivilCodeLookup(&civilCodeServiceAdapter{svc: svc})
	app.ZapLog.Info("GB28181 CivilCode 字典服务已装配", zap.String("event", "gb28181.lifecycle.civilcode_assembled"), zap.Int("count", svc.AllCount()))
}

func startPositionHistoryPruner() {
	if positionHistoryPruneCancel != nil || app.DB() == nil {
		return
	}
	ctx, cancel := context.WithCancel(context.Background())
	positionHistoryPruneCancel = cancel
	pruneDone := make(chan struct{})
	positionHistoryPruneDone = pruneDone
	go func() {
		defer close(pruneDone)
		prune := func() {
			deleted, err := subscribe.PrunePositionHistory(ctx, app.DB(), time.Now(), subscribe.PositionHistoryRetentionDays())
			if err != nil {
				app.ZapLog.Warn("清理位置历史失败", zap.String("event", "gb28181.cleanup.location_history_failed"), zap.Error(err))
				return
			}
			if deleted > 0 {
				app.ZapLog.Info("清理过期位置历史", zap.String("event", "gb28181.cleanup.location_history_done"), zap.Int64("deleted", deleted))
			}
		}
		prune()
		ticker := time.NewTicker(24 * time.Hour)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				prune()
			}
		}
	}()
}

// deviceCaptureBaseDir 解析**设备抓拍图片**的落盘基目录。
//
// 语义与 `snapshot.Service` 一致：图片实际落在 `<baseDir>/gb-device-snapshots/<sessionId>/<file>`
// （`devicecapture.Registry.Upload` 里自己拼 `gb-device-snapshots` 这一段，
// 所以这里返回的是**它的父目录**，别返回它本身，否则目录名会重复一层）。
//
// ⛔ 它**刻意不跟通道快照共用** `httpserver.serverroot`。那个目录被
// `engine.Static(serverrootpath, serverroot)`（默认 `/public` → `./resource/public`）
// **免鉴权**挂载：2026-09-20 实测 `curl /public/gb-channel-snapshot/…jpg` → 200 + 47255B 真图。
// 设备抓拍图落在那里，等于把 `snapshotUploadURL` 下发的 token **整条旁路掉** ——
// 图片路径 = 静态根 + 固定两段，任何能访问 IP 的人只要知道路径就能取图，不需要 token。
//
// ⇒ 固定用静态根目录的**兄弟目录**（默认 `./resource`）：既天然不在 `Static` 挂载树里，
// 又能随 `serverroot` 一起被运维改到别的卷上，不必新增配置项。
// 读取一律走 `GET /api/gb28181/device-snapshots/uploads/:token/:filename`（token 即凭证）。
//
// ⚠️ 暴露面澄清：gin 的 `Static` 关闭了目录列举（实测 `/public/` 与 `/public/gb-device-snapshots/`
// 均 404），所以旧行为是"知道确切路径即可读"，**不是**"可遍历"。迁移仍是必要的收敛。
func deviceCaptureBaseDir() string {
	return deviceCaptureBaseDirFor(app.ConfigYml.GetString("httpserver.serverroot"))
}

// deviceCaptureBaseDirFor 是 [deviceCaptureBaseDir] 的纯函数部分（不读配置，便于单测钉住）。
func deviceCaptureBaseDirFor(serverroot string) string {
	if strings.TrimSpace(serverroot) == "" {
		serverroot = "./resource/public"
	}
	return filepath.Dir(filepath.Clean(serverroot))
}

// buildSnapshotService 通道快照 service 装配。
//
// 依赖:
//   - zlmRegistry:按 nodeID 查节点,构造 zlm.Client 走 getSnap
//   - httpserver.serverroot / serverrootpath:落盘 & URL 前缀（**设备抓拍不用这两个**，
//     见 [deviceCaptureBaseDir]）
//
// 装配失败返 nil,调用侧 opt-out(主链路不受影响)。
func buildSnapshotService() *snapshot.Service {
	if zlmRegistry == nil {
		app.ZapLog.Info("GB28181 通道快照 skip:zlmRegistry 未初始化(单节点部署?)")
		return nil
	}

	serverroot := app.ConfigYml.GetString("httpserver.serverroot")
	serverrootpath := app.ConfigYml.GetString("httpserver.serverrootpath")
	if serverroot == "" {
		serverroot = "./resource/public"
	}
	if serverrootpath == "" {
		serverrootpath = "/public"
	}

	// resolveNode 从 nodeID(字符串)解析出对应 Node;单节点场景空串取首个 active
	resolveNode := func(nodeID string) (*node.Node, error) {
		if nodeID == "" {
			nodes := zlmRegistry.ListActive()
			if len(nodes) == 0 {
				return nil, errors.New("无可用 ZLM 节点")
			}
			return nodes[0], nil
		}
		id, err := strconv.ParseInt(nodeID, 10, 64)
		if err != nil {
			return nil, err
		}
		n, ok := zlmRegistry.Get(id)
		if !ok {
			return nil, errors.New("node 不存在")
		}
		return n, nil
	}

	getClient := func(nodeID string) (snapshot.ZLMClient, error) {
		n, err := resolveNode(nodeID)
		if err != nil {
			return nil, err
		}
		return gbzlm.NewClientForNode(n), nil
	}

	if zlmServerConfigCache == nil {
		return nil
	}

	// BuildStreamURL:构造 ZLM 内部 rtsp 拉流 URL(比 http-flv 稳,让 FFmpeg 拉自己更可靠)
	buildStreamURL := func(ctx context.Context, nodeID, streamID, playToken string) (string, error) {
		n, err := resolveNode(nodeID)
		if err != nil {
			return "", err
		}
		cfg, err := zlmServerConfigCache.Get(ctx, n.ID)
		if err != nil {
			return "", fmt.Errorf("拉 ZLM 端口配置失败: %w", err)
		}
		if cfg.RTSPPort == 0 {
			return "", fmt.Errorf("ZLM node %d 未暴露 rtsp.port", n.ID)
		}
		// ZLM 单端口收流后 stream 落在 rtp app 下(见 play.Service zlmApp 常量)
		return snapshotStreamURL(cfg.RTSPPort, streamID, playToken), nil
	}

	svc := snapshot.New(snapshot.Config{
		UploadRoot:     serverroot,
		URLPrefix:      serverrootpath,
		DelayBefore:    2 * time.Second,
		ZLMTimeout:     5,
		ZLMExpire:      1,
		GetClient:      getClient,
		BuildStreamURL: buildStreamURL,
		Repo:           snapshot.NewGormRepo(app.DB()),
		Logger:         app.ZapLog.Named("gb.snapshot"),
	})
	return svc
}

func snapshotStreamURL(rtspPort int, streamID, playToken string) string {
	streamURL := url.URL{
		Scheme: "rtsp",
		Host:   fmt.Sprintf("127.0.0.1:%d", rtspPort),
		Path:   "/rtp/" + streamID,
	}
	if playToken != "" {
		query := streamURL.Query()
		query.Set(playauth.QueryParameter, playToken)
		streamURL.RawQuery = query.Encode()
	}
	return streamURL.String()
}
