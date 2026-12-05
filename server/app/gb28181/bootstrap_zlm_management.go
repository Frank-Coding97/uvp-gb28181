package gb28181

import (
	"context"
	"errors"

	"go.uber.org/zap"

	gbcontrollers "uvplatform.com/uvp-gb28181/app/gb28181/controllers"
	"uvplatform.com/uvp-gb28181/app/gb28181/models"
	gbroutes "uvplatform.com/uvp-gb28181/app/gb28181/routes"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm"
	gbzlmmanagement "uvplatform.com/uvp-gb28181/app/gb28181/zlm/management"
	"uvplatform.com/uvp-gb28181/app/gb28181/zlm/node"
	gbzlmrepo "uvplatform.com/uvp-gb28181/app/gb28181/zlm/repo"
	gbzlmsvc "uvplatform.com/uvp-gb28181/app/gb28181/zlm/service"
	"uvplatform.com/uvp-gb28181/app/global/app"
)

// zlmManagementCoreRuntime owns process-wide dependencies that do not depend
// on an active SIP UAC. Business adapters are rebuilt separately across SIP
// reloads so no controller retains a stopped playback/talk/recording runtime.
type zlmManagementCoreRuntime struct {
	registry        *node.Registry
	executor        *gbzlmmanagement.NodeExecutor
	runtime         *gbzlmmanagement.RuntimeReader
	ledger          *gbzlmrepo.ManagedResourceRepo
	restart         *gbzlmsvc.RestartCoordinator
	overview        *gbzlmmanagement.OverviewSampler
	ffmpegTemplates gbzlmmanagement.FFmpegTemplateRegistry
	// pullProxies 是「接入管理」的拉流代理业务面，同时供 hook 的
	// 无人观看判定与按需重建使用。
	pullProxies *gbzlmmanagement.PullProxyManager
	// pushIngests 是「推流接入」业务面，同时供 hook 的 on_publish 校验密钥。
	pushIngests *gbzlmmanagement.PushIngestManager
}

type zlmManagementBusinessRuntime struct {
	liveSessions           gbzlmmanagement.LiveSessionReader
	liveLocations          gbzlmmanagement.LiveLocationReader
	playbackSessions       gbzlmmanagement.DevicePlaybackReader
	talkSessions           gbzlmmanagement.TalkSessionReader
	recordingSessions      gbzlmmanagement.RecordingSessionReader
	recordingPlanLeases    gbzlmmanagement.LeasePresenceReader
	recordingChannels      gbzlmmanagement.GBChannelReader
	recordingSessionLookup gbzlmmanagement.RecordingSessionLookup
	recordingService       gbzlmmanagement.ExistingRecordingService
	recordingLocation      gbzlmmanagement.GBStreamLocation
}

var zlmManagementCore *zlmManagementCoreRuntime

func setupZLMManagementCore(nodeService *gbzlmsvc.NodeService, restart *gbzlmsvc.RestartCoordinator) {
	clearZLMManagementController()
	if zlmManagementCore != nil {
		if zlmManagementCore.overview != nil {
			zlmManagementCore.overview.Close()
		}
	}
	zlmManagementCore = nil
	if zlmRegistry == nil || nodeService == nil || restart == nil {
		return
	}

	executor := gbzlmmanagement.NewNodeExecutor(zlmRegistry, zlm.NewClientForNode)
	runtime := gbzlmmanagement.NewRuntimeReader(executor)
	ledger := gbzlmrepo.NewManagedResourceRepo(app.DB())
	overview := gbzlmmanagement.NewOverviewSampler(
		gbzlmmanagement.NewOverviewService(gbzlmmanagement.OverviewDependencies{
			Registry: zlmRegistry,
			Runtime:  runtime,
			Media:    runtime,
			Players:  runtime,
		}),
		app.Cache,
	)
	overview.Start(func(err error) {
		if app.ZapLog != nil {
			app.ZapLog.Named("zlm.metrics").Warn("ZLM 媒体实时速率采样失败", zap.String("event", "zlm.metrics.sample_failed"), zap.Error(err))
		}
	})
	pullProxies := gbzlmmanagement.NewPullProxyManager(
		gbzlmmanagement.NewNodeProxyExecutor(executor),
		ledger,
		gbzlmrepo.NewPullProxyRepo(app.DB()),
		pullProxyNodeSource{registry: zlmRegistry, configs: zlmServerConfigCache},
	)
	pushIngests := gbzlmmanagement.NewPushIngestManager(
		gbzlmrepo.NewPushIngestRepo(app.DB()),
		pullProxyNodeSource{registry: zlmRegistry, configs: zlmServerConfigCache},
		// 运行态读的是 ZLM 实际在流的媒体源：推流方断开时 ZLM 不会回调平台，
		// 只有 getMediaList 能回答「此刻还在不在推」。
		runtime,
		// 「断开」走 close_streams：推流接入没有 ZLM 对象可删，只能强制关流。
		gbzlmmanagement.NewNodePushIngestCloser(executor),
	)
	// hook 侧必须在核心装配时就有策略：无人观看回调和按需重建都走它。
	// 传 nil 会让拉流代理退回「没人看就关、关了不会自己起来」的旧行为。
	gbroutes.SetIngressSourcePolicy(pullProxies)
	// 推流接入的密钥校验也必须在核心装配时就位：on_publish 是 ZLM 直接回调，
	// 晚一步注入就会出现「地址已经发出去了但还没开始校验」的窗口。
	gbroutes.SetPushIngestAuthorizer(pushIngests)
	// 无人观看保流：推流接入的观众在平台外部，ZLM 看不到 reader，
	// 不显式保流就会被当成「没人看」关掉。
	gbroutes.SetPushIngestKeepAlive(pushIngests)

	zlmManagementCore = &zlmManagementCoreRuntime{
		registry: zlmRegistry, executor: executor,
		runtime: runtime, ledger: ledger, restart: restart, overview: overview,
		pullProxies: pullProxies, pushIngests: pushIngests,
		// No production allow-list source exists yet. An explicit empty set
		// keeps FFmpeg listing available while create rejects every template
		// instead of accepting arbitrary command text.
		ffmpegTemplates: gbzlmmanagement.NewFFmpegTemplateSet(),
	}
	nodeService.SetNodeImpactProvider(gbzlmmanagement.NewRuntimeNodeImpactProvider(
		gbzlmmanagement.NewExecutorNodeImpactSnapshotReader(executor),
	))
	// 强制移除不可达节点前摘掉引用:设备「首选节点」指向已删节点会让点播带着一个
	// 不存在的 PreferredNodeID 进去,所以这个清理器是 PurgeUnreachable 的前置条件
	// (未装配时该方法 fail-close,宁可不删)。
	nodeService.SetNodeReferenceCleaner(func(ctx context.Context, nodeID int64) (int64, error) {
		tx := app.DB().WithContext(ctx).
			Model(&models.GbDevice{}).
			Where("zlm_node_id = ?", nodeID).
			Update("zlm_node_id", 0)
		return tx.RowsAffected, tx.Error
	})
	installZLMManagementController()
}

func currentZLMManagementBusinessRuntime() zlmManagementBusinessRuntime {
	return zlmManagementBusinessRuntime{
		liveSessions:           playSvc,
		liveLocations:          zlmLocationMap,
		playbackSessions:       playbackRegistry,
		talkSessions:           talkRepo,
		recordingSessions:      recordingRepo,
		recordingPlanLeases:    recordingPlanLeases,
		recordingChannels:      recordingRepo,
		recordingSessionLookup: recordingRepo,
		recordingService:       recordingSvc,
		recordingLocation:      zlmLocationMap,
	}
}

func installZLMManagementController() {
	bundle := newZLMManagementBundle(zlmManagementCore, currentZLMManagementBusinessRuntime())
	if bundle == nil {
		clearZLMManagementController()
		return
	}
	gbroutes.SetZLMManagementController(gbcontrollers.NewZLMManagementController(bundle))
	gbroutes.SetHomeDashboardOverview(bundle.Overview)
}

func clearZLMManagementController() {
	gbroutes.SetZLMManagementController(nil)
	gbroutes.SetHomeDashboardOverview(nil)
}

func teardownZLMManagementCore() {
	clearZLMManagementController()
	gbroutes.SetIngressSourcePolicy(nil)
	gbroutes.SetPushIngestAuthorizer(nil)
	gbroutes.SetRestartStartedNotifier(nil)
	if zlmManagementCore != nil && zlmManagementCore.overview != nil {
		zlmManagementCore.overview.Close()
	}
	zlmManagementCore = nil
}

func newZLMManagementBundle(core *zlmManagementCoreRuntime, business zlmManagementBusinessRuntime) *gbcontrollers.ZLMManagementBundle {
	if core == nil || core.registry == nil || core.executor == nil || core.runtime == nil {
		return nil
	}

	sources := make([]gbzlmmanagement.OwnershipSource, 0, 6)
	if core.ledger != nil {
		sources = append(sources, gbzlmmanagement.NewManagedResourceOwnershipAdapter(core.ledger))
	}
	if business.liveSessions != nil {
		sources = append(sources, gbzlmmanagement.NewLiveOwnershipAdapter(business.liveSessions, business.liveLocations))
	}
	if business.playbackSessions != nil {
		sources = append(sources, gbzlmmanagement.NewDevicePlaybackOwnershipAdapter(business.playbackSessions))
	}
	if business.talkSessions != nil {
		// GbTalkSession does not persist vhost. Passing no claimed vhost keeps
		// matching talk evidence visible but intentionally uncertain/fail-closed.
		sources = append(sources, gbzlmmanagement.NewTalkOwnershipAdapter(business.talkSessions, ""))
	}
	if business.recordingSessions != nil {
		sources = append(sources, gbzlmmanagement.NewRecordingSessionOwnershipAdapter(business.recordingSessions))
	}
	if business.recordingPlanLeases != nil {
		sources = append(sources, gbzlmmanagement.NewRecordingPlanOwnershipAdapter(business.recordingPlanLeases))
	}
	ownership := gbzlmmanagement.NewOwnershipResolver(gbzlmmanagement.OwnershipDependencies{
		Presence: gbzlmmanagement.NewRuntimePresenceReader(core.runtime),
		Sources:  sources,
	})

	bundle := &gbcontrollers.ZLMManagementBundle{
		Streams: gbzlmmanagement.NewStreamService(gbzlmmanagement.StreamServiceDependencies{
			Registry:     core.registry,
			Runtime:      core.runtime,
			Fresh:        nil,
			NodeExecutor: core.executor,
			Ownership:    ownership,
		}),
		Sessions: gbzlmmanagement.NewSessionService(gbzlmmanagement.SessionServiceDependencies{
			Registry:     core.registry,
			Runtime:      core.runtime,
			Fresh:        nil,
			NodeExecutor: core.executor,
		}),
	}

	// Overview 是接口字段（ZLMOverviewAPI），core.overview 是具体指针
	// （*OverviewSampler）。直接写 `Overview: core.overview` 会把一个 **nil 指针
	// 装进非 nil 接口**，于是控制器里那句 `bundle.Overview == nil` 变成假守卫：
	// 请求照样进 GetOverview，在里面解引用 panic（GET /zlm/overview 直崩，
	// 实测于 T14）。先判具体指针再装，控制器看到的 nil 才是真 nil，
	// 走的是 serviceUnavailable 而不是崩溃。
	if core.overview != nil {
		bundle.Overview = core.overview
	}

	if core.pullProxies != nil {
		bundle.PullProxies = core.pullProxies
	}
	if core.pushIngests != nil {
		bundle.PushIngests = core.pushIngests
	}

	if core.ledger != nil {
		proxyExecutor := gbzlmmanagement.NewNodeProxyExecutor(core.executor)
		ingressCapabilities := gbzlmmanagement.NewIngressCapabilityReader(core.runtime)
		bundle.Proxies = gbzlmmanagement.NewProxyService(gbzlmmanagement.ProxyDependencies{
			Executor: proxyExecutor, Ledger: core.ledger, Ownership: ownership, Capability: core.runtime,
		})

		managedOnly := []gbzlmmanagement.OwnershipSource{
			gbzlmmanagement.NewManagedResourceOwnershipAdapter(core.ledger),
		}
		ffmpegClient := gbzlmmanagement.NewFFmpegNodeClientAdapter(core.executor)
		ffmpegOwnership := gbzlmmanagement.NewOwnershipResolver(gbzlmmanagement.OwnershipDependencies{
			Presence: gbzlmmanagement.NewFFmpegPresenceReader(ffmpegClient), Sources: managedOnly,
		})
		templates := core.ffmpegTemplates
		if templates == nil {
			templates = gbzlmmanagement.NewFFmpegTemplateSet()
		}
		bundle.FFmpeg = gbzlmmanagement.NewFFmpegService(gbzlmmanagement.FFmpegDependencies{
			Client: ffmpegClient, Templates: templates, Ledger: core.ledger, Ownership: ffmpegOwnership,
			Capability: ingressCapabilities,
		})

		rtpClient := gbzlmmanagement.NewNodeRTPClientAdapter(core.executor)
		rtpOwnership := gbzlmmanagement.NewOwnershipResolver(gbzlmmanagement.OwnershipDependencies{
			Presence: gbzlmmanagement.NewRTPPresenceReader(rtpClient), Sources: managedOnly,
		})
		bundle.RTP = gbzlmmanagement.NewRTPService(gbzlmmanagement.RTPDependencies{
			Client: rtpClient, Ledger: core.ledger, Ownership: rtpOwnership,
			Capability: ingressCapabilities,
		})
	}

	if business.recordingService != nil && business.recordingChannels != nil && business.recordingLocation != nil {
		bundle.Recording = gbzlmmanagement.NewRecordingOps(gbzlmmanagement.RecordingOpsConfig{
			Executor:                 core.executor,
			Resolver:                 ownership,
			ChannelResolver:          gbzlmmanagement.NewGBChannelResolver(business.recordingChannels, business.recordingLocation),
			ExistingRecordingService: business.recordingService,
			SessionLookup:            business.recordingSessionLookup,
		})
	}
	return bundle
}

// pullProxyNodeSource 把节点注册表与媒体端口缓存接到拉流代理管理器上。
//
// ⛔ 端口配置来自 ZLM 运行时（`[http] port` 等），不能从节点表推断：
// 节点表只存 API 端口，播放端口由 ZLM 配置决定，猜错就会下发一个连不上的地址。
type pullProxyNodeSource struct {
	registry *node.Registry
	configs  *zlm.ServerConfigCache
}

func (s pullProxyNodeSource) List() []*node.Node {
	if s.registry == nil {
		return nil
	}
	return s.registry.List()
}

func (s pullProxyNodeSource) ServerConfig(ctx context.Context, nodeID int64) (node.ServerConfig, error) {
	if s.configs == nil {
		return node.ServerConfig{}, errors.New("media server config cache is not configured")
	}
	// 用 Get 而不是 Refresh：列表页每 8 秒刷一次，Refresh 会每轮都把每个节点
	// 的 getServerConfig 打一遍。端口变更由现有 Invalidate（ZLM 重启/配置热更）覆盖。
	return s.configs.Get(ctx, nodeID)
}
