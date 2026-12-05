<template>
  <div class="dashboard-shell">
    <header class="dashboard-header">
      <div class="dashboard-title">
        <span class="title-icon"><LayoutDashboard :size="20" /></span>
        <div>
          <small>GB28181 视频接入平台</small>
          <h1>仪表盘</h1>
        </div>
      </div>
      <div class="actions">
        <span class="live"><i />实时数据 · {{ updatedText }}</span>
        <button class="uvp-refresh-btn" :disabled="refreshing" @click="refreshData">
          <RefreshCw :size="15" :class="{ spin: refreshing }" />刷新
        </button>
        <button v-if="!editing" class="uvp-btn-primary" :disabled="!canEditLayout" @click="startEditing">
          <Pencil :size="15" />编辑仪表盘
        </button>
        <template v-if="editing">
          <button :disabled="!canResetLayout" class="uvp-btn-secondary" @click="resetLayout">
            <RotateCcw :size="15" />恢复默认
          </button>
          <button class="uvp-btn-neutral" @click="cancelEditing">取消</button>
          <button class="uvp-btn-primary" :disabled="saving || !canSaveLayout" @click="saveLayout">
            <Save :size="15" />{{ saving ? "保存中" : "保存布局" }}
          </button>
        </template>
      </div>
    </header>

    <section v-if="editing" class="widget-picker">
      <strong>组件</strong>
      <label v-for="widget in layout.widgets" :key="widget.id"
        ><input v-model="widget.visible" type="checkbox" @change="rebuildGrid" />{{ widgetTitle(widget.id) }}</label
      >
      <span class="desktop-edit-hint">拖动卡片调整位置，拖拽边缘调整大小</span
      ><span class="compact-edit-hint">小屏可调整组件显示，拖拽布局请在桌面端操作</span>
    </section>

    <div v-if="layoutLoading" class="loading"><LoaderCircle class="spin" :size="24" />正在加载仪表盘</div>
    <main v-else ref="gridElement" class="grid-stack dashboard-grid" :class="{ editing }">
      <article
        v-for="widget in visibleWidgets"
        :key="widget.id"
        class="grid-stack-item"
        :class="`widget-${widget.id}`"
        :gs-id="widget.id"
        :gs-x="widget.x"
        :gs-y="widget.y"
        :gs-w="widget.w"
        :gs-h="widget.h"
        :gs-min-w="definition(widget.id).minW"
        :gs-max-w="definition(widget.id).maxW"
        :gs-min-h="definition(widget.id).minH"
        :gs-max-h="definition(widget.id).maxH"
      >
        <div
          class="grid-stack-item-content card"
          :class="{ 'drilldown-card': isDashboardDrilldownWidget(widget.id) }"
          :role="!editing && isDashboardDrilldownWidget(widget.id) ? 'button' : undefined"
          :tabindex="!editing && isDashboardDrilldownWidget(widget.id) ? 0 : undefined"
          @click="openWidgetDrilldown(widget.id)"
          @keydown="onWidgetDrilldownKeydown($event, widget.id)"
        >
          <span v-if="editing" class="drag"><GripHorizontal :size="16" /></span>
          <template v-if="widget.id === 'sip-rpm'">
            <CardTitle icon="activity" title="实时 SIP RPM" />
            <div class="kpi">{{ number(sipRpm) }}<small>/min</small></div>
            <p>最近一分钟处理速率</p>
            <MiniTrend :values="sipTrend" color="var(--uvp-warning)" />
          </template>
          <template v-else-if="widget.id === 'sip-today'">
            <CardTitle icon="radio" title="今日 SIP 处理数量" />
            <div class="kpi">{{ number(sipTodayTotal) }}</div>
            <p>
              {{
                sipTodayTotal == null
                  ? "持久化统计暂不可用"
                  : `失败 ${number(sipTodayFailures)} 条${sipCoveragePartial ? " · 部分数据" : ""}`
              }}
            </p>
            <MiniTrend :values="sipTodayTrend" color="var(--uvp-brand-cyan)" />
          </template>
          <template v-else-if="widget.id === 'play-success-24h'">
            <CardTitle icon="play" title="点播成功率（24H）" />
            <div class="kpi">{{ percent(inviteSuccessRate) }}</div>
            <p>{{ playSuccessDescription }}</p>
            <MiniTrend :values="playSuccessTrend" color="var(--uvp-brand)" />
          </template>
          <template v-else-if="widget.id === 'media-traffic-today'">
            <CardTitle icon="traffic" title="今日媒体流量" />
            <div class="kpi">{{ selectedTrafficValue == null ? "--" : bytes(selectedTrafficValue) }}</div>
            <p v-if="selectedTrafficValue != null">
              {{ trafficDescription }}<span v-if="trafficCoveragePartial"> · 统计覆盖不完整</span>
            </p>
            <p v-else>{{ trafficDescription }}暂不可用</p>
            <div class="traffic-legend" role="tablist" aria-label="今日媒体流量方向">
              <button
                type="button"
                role="tab"
                :aria-selected="trafficDirection === 'upstream'"
                :class="{ active: trafficDirection === 'upstream' }"
                @click.stop="trafficDirection = 'upstream'"
              >
                <i class="up" />上行</button
              ><button
                type="button"
                role="tab"
                :aria-selected="trafficDirection === 'downstream'"
                :class="{ active: trafficDirection === 'downstream' }"
                @click.stop="trafficDirection = 'downstream'"
              >
                <i class="down" />下行
              </button>
            </div>
            <MiniTrend :values="selectedTrafficTrend" :color="trafficTrendColor" />
          </template>
          <template v-else-if="widget.id === 'media-runtime'">
            <CardTitle icon="server" title="流媒体运行态" /><span
              v-if="mediaRuntimeCoverageText"
              class="runtime-coverage"
              :class="mediaRuntimeStatus"
              >{{ mediaRuntimeCoverageText }}</span
            >
            <div class="runtime">
              <button type="button" @click.stop="openMediaRuntimeLedger('streams')">
                <small>在线流</small><strong>{{ number(runtimeMetric(mediaRuntimeLedger.totals.streams)) }}</strong></button
              ><button type="button" :title="viewerHint" @click.stop="openMediaRuntimeLedger('viewers')">
                <small>观看者</small><strong>{{ number(runtimeMetric(mediaRuntimeLedger.totals.viewers)) }}</strong></button
              ><button type="button" @click.stop="openMediaRuntimeLedger('sessions')">
                <small>网络会话</small><strong>{{ number(runtimeMetric(mediaRuntimeLedger.totals.sessions)) }}</strong></button
              ><button type="button" @click.stop="openMediaRuntimeLedger('recordings')">
                <small>录制中</small><strong>{{ number(runtimeMetric(mediaRuntimeLedger.totals.recordings)) }}</strong>
              </button>
            </div>
          </template>
          <template v-else-if="widget.id === 'sip-monitor'"><SipDashboardCard class="embedded" /></template>
          <template v-else-if="widget.id === 'device-online-rate'"
            ><CardTitle icon="device" title="设备在线率" /><OnlineDonut
              :online="devices.online"
              :total="devices.total"
              label="设备在线率"
          /></template>
          <template v-else-if="widget.id === 'channel-online-rate'"
            ><CardTitle icon="channel" title="通道在线率" /><OnlineDonut
              :online="channels.online"
              :total="channels.total"
              label="通道在线率"
          /></template>
          <template v-else-if="widget.id === 'platform-info'">
            <CardTitle icon="platform" title="平台信息" />
            <div class="platform-info">
              <span
                ><small>平台版本</small><strong>{{ APP_VERSION_TEXT }}</strong></span
              >
              <span
                ><small>平台运行时间</small><strong>{{ platformUptime }}</strong></span
              >
              <span class="platform-clock"
                ><small>当前时间</small><em>{{ platformClockDate }}</em
                ><span class="clock-time-shell" role="timer" :aria-label="platformClockTime"
                  ><span class="clock-unit-shell"
                    ><Transition name="clock-tick"
                      ><strong :key="platformClockHour" class="clock-unit">{{ platformClockHour }}</strong></Transition
                    ></span
                  ><b>:</b
                  ><span class="clock-unit-shell"
                    ><Transition name="clock-tick"
                      ><strong :key="platformClockMinute" class="clock-unit">{{ platformClockMinute }}</strong></Transition
                    ></span
                  ><b>:</b
                  ><span class="clock-unit-shell"
                    ><Transition name="clock-tick"
                      ><strong :key="platformClockSecond" class="clock-unit">{{ platformClockSecond }}</strong></Transition
                    ></span
                  ></span
                ></span
              >
              <span class="platform-env-cell"
                ><small>部署方式</small><strong>{{ environmentDeployment }}</strong></span
              >
              <span class="platform-env-cell"
                ><small>操作系统</small><strong>{{ environmentOS }}</strong></span
              >
              <span class="platform-env-cell"
                ><small>数据库</small><strong>{{ environmentDatabase }}</strong></span
              >
            </div>
          </template>
          <template v-else-if="widget.id === 'media-rate'">
            <CardTitle icon="rate" title="媒体实时速率" />
            <div class="rate-head">
              <div class="rate-metrics" aria-label="当前媒体实时速率">
                <span class="rate-metric"
                  ><span class="rate-label"><i class="up" />实时上行</span
                  ><strong>{{ bytes(mediaRateSnapshot.upstream) }}<small>/s</small></strong></span
                >
                <span class="rate-metric"
                  ><span class="rate-label"><i class="down" />实时下行</span
                  ><strong>{{ bytes(mediaRateSnapshot.downstream) }}<small>/s</small></strong></span
                >
              </div>
              <span class="rate-sample-state">{{
                mediaRateExact ? "全部媒体节点 · 5 秒采样" : "数据不完整 · 等待全部媒体节点"
              }}</span>
            </div>
            <MediaRateArea :samples="mediaRateSamples" />
          </template>
          <template v-else-if="widget.id === 'media-node-health'">
            <CardTitle icon="health" title="媒体节点健康" />
            <div class="health-content">
              <div class="health-total">
                <strong>{{ healthyNodes }}/{{ mediaOverview?.nodes.length ?? 0 }}</strong
                ><span>节点正常</span>
              </div>
              <div class="health-legend">
                <span><i class="ok" />正常 {{ healthyNodes }}</span
                ><span><i class="warn" />维护 {{ maintenanceNodes }}</span
                ><span><i class="bad" />离线 {{ offlineNodes }}</span>
              </div>
            </div>
          </template>
          <template v-else-if="widget.id === 'active-stream-ranking'">
            <CardTitle icon="ranking" title="活跃流排行" />
            <div class="ranking">
              <div v-for="(item, index) in streamRanking.slice(0, 8)" :key="item.key">
                <span class="rank">{{ index + 1 }}</span
                ><span class="stream"
                  ><strong>{{ item.name }}</strong
                  ><small>{{ item.app }} · 节点 {{ item.nodeId }}</small></span
                ><span class="viewer">{{ item.readers }} 观看</span><strong>{{ bytes(item.bytesSpeed) }}/s</strong>
              </div>
              <p v-if="!streamRanking.length" class="empty">暂无活跃媒体流</p>
            </div>
          </template>
          <template v-else-if="widget.id === 'proxy-summary'">
            <CardTitle icon="proxy" title="推拉流汇总" /><span
              v-if="proxySummary && !proxySummary.runtimeAvailable"
              class="runtime-coverage"
              >运行态不可用</span
            >
            <div class="summary-tiles">
              <span
                ><small>拉流代理 在线/启用</small><strong>{{ proxyPair(proxySummary?.pull) }}</strong></span
              >
              <span
                ><small>推流接入 在线/启用</small><strong>{{ proxyPair(proxySummary?.ingest) }}</strong></span
              >
              <span
                ><small>观看者</small><strong>{{ proxyRuntimeAvailable ? number(proxyReaders) : "--" }}</strong></span
              >
              <span
                ><small>合计速率</small
                ><strong
                  >{{ proxyRuntimeAvailable ? bytes(proxySpeed) : "--" }}<em v-if="proxyRuntimeAvailable">/s</em></strong
                ></span
              >
            </div>
            <p class="summary-note">{{ proxyNote }}</p>
          </template>
          <template v-else-if="widget.id === 'cascade-summary'">
            <CardTitle icon="cascade" title="国标级联汇总" />
            <div class="summary-tiles">
              <span
                ><small>上级平台 在线/总数</small
                ><strong>{{ pairText(cascadeSummary?.online, cascadeSummary?.total) }}</strong></span
              >
              <span
                ><small>已注册</small><strong>{{ number(cascadeSummary?.registered) }}</strong></span
              >
              <span
                ><small>下发通道</small><strong>{{ number(cascadeSummary?.publishedChannels) }}</strong></span
              >
              <span
                ><small>心跳异常</small
                ><strong>{{
                  number(cascadeSummary ? cascadeSummary.heartbeatStale + cascadeSummary.heartbeatUnknown : null)
                }}</strong></span
              >
            </div>
            <p class="summary-note">{{ cascadeNote }}</p>
          </template>
          <template v-else-if="widget.id === 'openapi-summary'">
            <CardTitle icon="openapi" title="OpenAPI 汇总" />
            <div class="summary-tiles">
              <span
                ><small>启用客户端 启用/总数</small
                ><strong>{{ pairText(openapiSummary?.clientsActive, openapiSummary?.clientsTotal) }}</strong></span
              >
              <span
                ><small>今日调用</small><strong>{{ number(openapiSummary?.todayCalls) }}</strong></span
              >
              <span
                ><small>今日成功率</small><strong>{{ percent(openapiSummary?.successRate) }}</strong></span
              >
              <span
                ><small>平均延迟</small><strong>{{ latencyText(openapiSummary?.avgLatencyMs) }}</strong></span
              >
            </div>
            <p class="summary-note">{{ openapiNote }}</p>
          </template>
        </div>
      </article>
    </main>
    <DashboardDrilldownDialog
      :visible="drilldown.visible.value"
      :metric="drilldown.metric.value"
      :range="drilldown.range.value"
      :ranges="drilldown.ranges.value"
      :loading="drilldown.loading.value"
      :stale="drilldown.stale.value"
      :error="drilldown.error.value"
      :result="drilldown.result.value"
      @close="drilldown.close"
      @range="drilldown.setRange"
      @retry="drilldown.reload"
    />
    <MediaRuntimeLedgerDialog
      :visible="mediaLedgerVisible"
      :kind="mediaLedgerKind"
      :ledger="mediaRuntimeLedger"
      @close="mediaLedgerVisible = false"
      @kind="mediaLedgerKind = $event"
      @refresh="refreshData"
    />
  </div>
</template>

<script setup lang="ts">
import dayjs from "dayjs";
import { computed, nextTick, onBeforeUnmount, onMounted, ref } from "vue";
import { Message } from "@arco-design/web-vue";
import { GripHorizontal, LayoutDashboard, LoaderCircle, Pencil, RefreshCw, RotateCcw, Save } from "lucide-vue-next";
import "gridstack/dist/gridstack.min.css";
import { fetchSipDashboardSnapshot, fetchSipPlatformInfo, type DashboardSnapshot, type SipPlatformInfo } from "@/api/gb28181";
import { getZLMOverview, type ZLMMediaRateSample, type ZLMOverview } from "@/api/gb28181-zlm-runtime";
import { getSystemEnvironment, type SystemEnvironment } from "@/api/service-upgrade";
import {
  getHomeDashboardLayout,
  getHomeDashboardSummary,
  resetHomeDashboardLayout,
  saveHomeDashboardLayout,
  type CascadeSummary,
  type HomeDashboardSection,
  type HomeDashboardSummary,
  type OpenAPISummary,
  type ProxyKindStat,
  type ProxySummary
} from "@/api/home-dashboard";
import { createDashboardGrid, type DashboardGridHandle } from "./dashboardGridAdapter";
import { APP_VERSION_TEXT } from "@/config/version";
import {
  DASHBOARD_WIDGET_REGISTRY,
  DEFAULT_DASHBOARD_LAYOUT,
  normalizeDashboardLayout,
  type DashboardLayout,
  type DashboardWidgetId
} from "./dashboardRegistry";
import CardTitle from "./components/dashboard/CardTitle.vue";
import MiniTrend from "./components/dashboard/MiniTrend.vue";
import MediaRateArea from "@/views/gb28181/components/MediaRateArea.vue";
import OnlineDonut from "./components/dashboard/OnlineDonut.vue";
import SipDashboardCard from "./components/sip-dashboard/index.vue";
import DashboardDrilldownDialog from "./components/drilldown/DashboardDrilldownDialog.vue";
import MediaRuntimeLedgerDialog from "./components/drilldown/MediaRuntimeLedgerDialog.vue";
import {
  handleDashboardCardDrilldownKeydown,
  isDashboardDrilldownWidget,
  openDashboardCardDrilldown
} from "./dashboardCardDrilldown";
import { buildMediaRuntimeLedger, type MediaRuntimeLedgerKind } from "./dashboardDrilldownState";
import { cumulativeTrend } from "./dashboardState";
import { useDashboardDrilldown } from "./useDashboardDrilldown";
import { hasPermission } from "@/hooks/usePermission";

defineOptions({ name: "Home" });
const gridElement = ref<HTMLElement | null>(null);
const layout = ref<DashboardLayout>(clone(DEFAULT_DASHBOARD_LAYOUT));
const savedLayout = ref<DashboardLayout>(clone(DEFAULT_DASHBOARD_LAYOUT));
const revision = ref(0),
  editing = ref(false),
  saving = ref(false),
  refreshing = ref(false),
  layoutLoading = ref(true);
const updatedAt = ref<Date | null>(null),
  sipSnapshot = ref<DashboardSnapshot | null>(null),
  mediaOverview = ref<ZLMOverview | null>(null);
const mediaRuntimeStatus = ref<"loading" | "complete" | "partial" | "unavailable">("loading");
const clockNow = ref(new Date());
const platformInfo = ref<SipPlatformInfo | null>(null);
const systemEnvironment = ref<SystemEnvironment | null>(null);
const dashboardSummary = ref<HomeDashboardSummary | null>(null);
// 推拉流 / 级联 / OpenAPI 三张汇总卡的数据单独走 groups=ops：
// 不勾这三张卡就完全不发这次请求，也不挤进 aggregate 的 4 秒超时预算里。
const opsSummary = ref<HomeDashboardSummary | null>(null);
const devices = ref({ total: 0, online: 0 }),
  channels = ref({ total: 0, online: 0 });
type TrafficDirection = "upstream" | "downstream";
const trafficDirection = ref<TrafficDirection>("upstream");
const drilldown = useDashboardDrilldown();
const mediaLedgerVisible = ref(false),
  mediaLedgerKind = ref<MediaRuntimeLedgerKind>("streams");
const mediaRateSamples = ref<ZLMMediaRateSample[]>([]);
let grid: DashboardGridHandle | null = null,
  timer: ReturnType<typeof setInterval> | null = null,
  clockTimer: ReturnType<typeof setInterval> | null = null;

const canEditLayout = computed(() => hasPermission("gb28181:home:layout:save") || hasPermission("gb28181:home:layout:reset"));
const canSaveLayout = computed(() => hasPermission("gb28181:home:layout:save"));
const canResetLayout = computed(() => hasPermission("gb28181:home:layout:reset"));
const canViewSipConfig = computed(() => hasPermission("gb28181:sip:config:view"));

const visibleWidgets = computed(() => layout.value.widgets.filter(item => item.visible));
const updatedText = computed(() => (updatedAt.value ? dayjs(updatedAt.value).format("HH:mm:ss") : "等待首帧"));
const sipTrend = computed(() => sipSnapshot.value?.pulse.samples.slice(-24).map(item => item.msgPerSec) ?? []);
const sipSummary = computed(() => {
  const sip = dashboardSummary.value?.sip;
  if (!sip || !["ok", "partial"].includes(sip.status)) return null;
  return sip.data;
});
/**
 * 今日 SIP 处理数量的走势 = **今日累计事务数**，与卡片大字同源。
 *
 * ⛔ 原来取系列的最后 24 个点画（= 最近 24 分钟的每分钟增量）：既和大字（今日累计）
 *    不同量纲，也永远不会攀升；再加上 MiniTrend 按自身最大值归一化，曲线被压成一条直线。
 */
const sipTodayTrend = computed(() => cumulativeTrend(sipSummary.value?.series?.map(item => item.transactions) ?? []));
const sipRpm = computed(() => {
  const values = sipSnapshot.value?.pulse.samples ?? [];
  return values.length ? values.reduce((sum, item) => sum + item.msgPerSec, 0) : null;
});
const sipTodayTotal = computed(() => sipSummary.value?.transactions ?? null);
const sipTodayFailures = computed(() => sipSummary.value?.failure ?? null);
const sipCoveragePartial = computed(() => dashboardSummary.value?.sip?.status === "partial");
const playSummary = computed(() => {
  const play = dashboardSummary.value?.play;
  if (!play || !["ok", "partial"].includes(play.status)) return null;
  return play.data;
});
const inviteSuccessRate = computed<number | null>(() => {
  const rate = playSummary.value?.rate;
  return typeof rate === "number" && Number.isFinite(rate) ? Math.min(1, Math.max(0, rate)) : null;
});
/**
 * 点播成功率趋势 = 后端按小时分好的 24 个桶，**空桶（rate == null）跳过**。
 *
 * ⛔ 旧实现是前端每 5 秒把"当前 24H 成功率"push 进数组：最多 2 分钟样本、刷新即清空，
 *    而 24H 滚动成功率在 2 分钟内几乎不变 ⇒ 永远是一条水平线（用户 2026-11-16 报的问题）。
 * ⛔ 空桶不能当 0%：那是"这段时间没人点播"，不是"点播全失败"。
 */
const playSuccessTrend = computed(() =>
  (playSummary.value?.series ?? []).map(item => item.rate).filter((rate): rate is number => typeof rate === "number")
);
const playSuccessDescription = computed(() => {
  const play = dashboardSummary.value?.play;
  if (play?.status === "empty") return "近 24 小时暂无点播样本";
  if (!playSummary.value || inviteSuccessRate.value == null)
    return play?.data?.staleStarted
      ? `暂无终态样本 · ${number(play.data.staleStarted)} 条超时未终态`
      : "近 24 小时点播统计暂不可用";
  const incomplete = playSummary.value.staleStarted ? ` · ${number(playSummary.value.staleStarted)} 条超时未终态` : "";
  return `近 24 小时 ${number(playSummary.value.success)}/${number(playSummary.value.attempts)} 次媒体流就绪${incomplete}`;
});
const mediaRateExact = computed(() => {
  const sampled = mediaOverview.value?.metrics.mediaTrafficSampledNodes ?? 0;
  return sampled > 0 && sampled === mediaOverview.value?.metrics.sampledNodeCount;
});
const mediaRateSnapshot = computed(() =>
  mediaRateExact.value
    ? {
        upstream: mediaOverview.value?.metrics.upstreamBytesPerSecond ?? 0,
        downstream: mediaOverview.value?.metrics.downstreamBytesPerSecond ?? 0
      }
    : { upstream: null, downstream: null }
);
const todayTraffic = computed(() => {
  const traffic = dashboardSummary.value?.traffic;
  if (!traffic || !["ok", "partial"].includes(traffic.status)) return null;
  return traffic.data;
});
const selectedTrafficValue = computed<number | null>(
  () => todayTraffic.value?.[trafficDirection.value === "upstream" ? "upstreamBytes" : "downstreamBytes"] ?? null
);
/**
 * 流量趋势 = 后端给的小时增量序列，**不是**"打开页面以来的累计值采样"。
 *
 * ⛔ 旧实现是前端每 5 秒把当前累计值 push 进数组（最多 24 个样本 = 2 分钟，刷新即归零），
 *    画出来必然是一条略斜的直线 —— 用户 2026-11-16 报"一直是平的、没有波动"。
 *    现在数据源是 gb_device_traffic_hourly 的每小时增量，白天高、深夜低，才有形状。
 */
const selectedTrafficTrend = computed(() => {
  const series = todayTraffic.value?.series ?? [];
  return series.map(item => (trafficDirection.value === "upstream" ? item.upstreamBytes : item.downstreamBytes));
});
const trafficDescription = computed(() => (trafficDirection.value === "upstream" ? "今日累计上行流量" : "今日已结算下行流量"));
const trafficTrendColor = computed(() => (trafficDirection.value === "upstream" ? "var(--uvp-brand)" : "var(--uvp-brand-cyan)"));
const trafficCoveragePartial = computed(() => dashboardSummary.value?.traffic?.status === "partial");
const mediaRuntimeLedger = computed(() => buildMediaRuntimeLedger(mediaOverview.value, dashboardSummary.value?.bindings?.data));
/** 观看者按远端 IP 去重：一人多路只算一位，鼠标悬停给出背后真实连接数。 */
const viewerHint = computed(() => {
  const ledger = mediaRuntimeLedger.value;
  if (!ledger.audience.available) return "后端未提供按地址聚合口径，当前显示观看连接数";
  return `按远端地址去重；共 ${ledger.totals.connections} 条播放连接`;
});
const mediaRuntimeCoverageText = computed(() =>
  mediaRuntimeStatus.value === "unavailable"
    ? "数据不可用"
    : mediaRuntimeLedger.value.partial || mediaRuntimeStatus.value === "partial"
      ? "部分数据"
      : ""
);
const platformUptime = computed(() => {
  if (!canViewSipConfig.value) return "--";
  const startedAt = Date.parse(platformInfo.value?.runtime.startedAt ?? "");
  if (!Number.isFinite(startedAt)) return platformInfo.value?.runtime.state === "running" ? "等待启动时间" : "未运行";
  return duration(Math.max(0, (updatedAt.value?.getTime() ?? Date.now()) - startedAt));
});
// 平台信息卡片的运行环境三项：与「服务升级」页保持同一套中文口径，无数据时统一 --
const DEPLOYMENT_LABELS: Record<string, string> = {
  standalone: "绿色包部署",
  systemd: "系统服务部署",
  compose: "Docker Compose 部署",
  docker: "Docker 部署"
};
const OS_LABELS: Record<string, string> = { linux: "Linux", windows: "Windows", darwin: "macOS" };
const DATABASE_LABELS: Record<string, string> = {
  mysql: "MySQL",
  postgresql: "PostgreSQL",
  sqlserver: "SQL Server",
  sqlite: "SQLite"
};
const environmentDeployment = computed(() => {
  const value = systemEnvironment.value?.deployment;
  return (value && DEPLOYMENT_LABELS[value]) || value || "--";
});
const environmentOS = computed(() => {
  const env = systemEnvironment.value;
  if (!env?.os) return "--";
  const name = OS_LABELS[env.os] || env.os;
  return env.arch ? `${name} ${env.arch}` : name;
});
const environmentDatabase = computed(() => {
  const value = systemEnvironment.value?.database;
  return (value && DATABASE_LABELS[value]) || value || "--";
});
const platformClockDate = computed(() => dayjs(clockNow.value).format("YYYY年MM月DD日"));
const platformClockTime = computed(() => dayjs(clockNow.value).format("HH:mm:ss"));
const platformClockHour = computed(() => dayjs(clockNow.value).format("HH"));
const platformClockMinute = computed(() => dayjs(clockNow.value).format("mm"));
const platformClockSecond = computed(() => dayjs(clockNow.value).format("ss"));
const healthyNodes = computed(
  () => mediaOverview.value?.nodes.filter(item => item.state === "active" && item.status === "fresh").length ?? 0
);
const maintenanceNodes = computed(() => mediaOverview.value?.nodes.filter(item => item.state === "maintenance").length ?? 0);
const offlineNodes = computed(() => mediaOverview.value?.nodes.filter(item => item.state === "offline").length ?? 0);
const streamRanking = computed(() => {
  const grouped = new Map<
    string,
    { key: string; name: string; app: string; nodeId: number; readers: number; bytesSpeed: number }
  >();
  for (const item of mediaOverview.value?.streams ?? []) {
    const key = `${item.nodeId}/${item.media.vhost}/${item.media.app}/${item.media.stream}`;
    const value = grouped.get(key) ?? {
      key,
      name: item.media.stream,
      app: item.media.app,
      nodeId: item.nodeId,
      readers: 0,
      bytesSpeed: 0
    };
    value.readers += item.readerCount;
    value.bytesSpeed += item.bytesSpeed;
    grouped.set(key, value);
  }
  const values = [...grouped.values()].sort((a, b) => b.readers - a.readers || b.bytesSpeed - a.bytesSpeed);
  const max = Math.max(...values.map(item => item.bytesSpeed), 1);
  return values.map(item => ({ ...item, bar: Math.max(4, Math.round((item.bytesSpeed / max) * 100)) }));
});

const OPS_WIDGET_IDS: DashboardWidgetId[] = ["proxy-summary", "cascade-summary", "openapi-summary"];
const needsOpsSummary = computed(() => layout.value.widgets.some(item => item.visible && OPS_WIDGET_IDS.includes(item.id)));
function opsSection<T>(section: HomeDashboardSection<T> | undefined): T | null {
  if (!section || !["ok", "partial", "empty"].includes(section.status)) return null;
  return section.data;
}
const proxySummary = computed(() => opsSection<ProxySummary>(opsSummary.value?.proxies));
const cascadeSummary = computed(() => opsSection<CascadeSummary>(opsSummary.value?.cascade));
const openapiSummary = computed(() => opsSection<OpenAPISummary>(opsSummary.value?.openapi));
/**
 * ⛔ 运行态不可用时 online 恒为 0，那是「不知道」不是「都不在线」：
 *    这一位为 false 时，在线数、观看者、速率一律显示「--」。
 */
const proxyRuntimeAvailable = computed(() => proxySummary.value?.runtimeAvailable === true);
function proxyPair(stat: ProxyKindStat | undefined) {
  if (!stat) return "--";
  return `${proxyRuntimeAvailable.value ? number(stat.online) : "--"}/${number(stat.enabled)}`;
}
function pairText(online: number | undefined | null, total: number | undefined | null) {
  if (online == null || total == null) return "--";
  return `${number(online)}/${number(total)}`;
}
function latencyText(value: number | undefined | null) {
  if (value == null || !Number.isFinite(value)) return "--";
  return value >= 1000 ? `${(value / 1000).toFixed(1)}s` : `${Math.round(value)}ms`;
}
const proxyReaders = computed(() =>
  proxySummary.value ? proxySummary.value.pull.readers + proxySummary.value.ingest.readers : null
);
const proxySpeed = computed(() =>
  proxySummary.value ? proxySummary.value.pull.bytesSpeed + proxySummary.value.ingest.bytesSpeed : null
);
const proxyNote = computed(() => {
  const summary = proxySummary.value;
  if (!summary) return "暂无推拉流配置";
  if (!summary.runtimeAvailable) return "未取得媒体节点运行态，在线数与速率暂不可用";
  const offlinePull = Math.max(0, summary.pull.enabled - summary.pull.online);
  const offlineIngest = Math.max(0, summary.ingest.enabled - summary.ingest.online);
  if (offlinePull + offlineIngest === 0) return "已启用的拉流/推流全部在线";
  return `已启用但离线：拉流 ${offlinePull} 路 · 推流 ${offlineIngest} 路`;
});
const cascadeNote = computed(() => {
  const summary = cascadeSummary.value;
  if (!summary) return "暂无上级平台";
  if (summary.lastError) return `最近错误：${summary.lastError.platformName} · ${summary.lastError.code}`;
  const abnormal = summary.heartbeatStale + summary.heartbeatUnknown;
  if (abnormal > 0) return `心跳异常 ${abnormal} 个平台`;
  return `${summary.enabled} 个已启用平台 · 下发设备 ${number(summary.publishedDevices)} 台`;
});
const OPENAPI_REASON_LABELS: Record<string, string> = {
  RATE_LIMITED: "触发限流",
  QUOTA_EXCEEDED: "超出配额",
  DEVICE_OFFLINE: "设备离线",
  AUTHENTICATION_FAILED: "鉴权失败",
  REQUEST_EXPIRED: "请求过期",
  REQUEST_REPLAYED: "重放拦截",
  CAPABILITY_DENIED: "无能力授权",
  CAPABILITY_NOT_SUPPORTED: "能力不支持",
  RESOURCE_NOT_FOUND: "资源不存在",
  CONFLICT: "状态冲突",
  SERVICE_UNAVAILABLE: "服务不可用",
  INVALID_REQUEST: "参数不合法",
  process_interrupted: "进程中断"
};
const openapiNote = computed(() => {
  const summary = openapiSummary.value;
  if (!summary) return "暂无 OpenAPI 客户端";
  if (summary.todayCalls === 0) return `${summary.clientsActive} 个客户端启用中 · 今日暂无调用`;
  const top = summary.failureReasons[0];
  if (!top) return `今日 ${number(summary.todaySuccess)} 次调用全部成功`;
  return `失败最多：${OPENAPI_REASON_LABELS[top.key] ?? top.key} ${number(top.count)} 次`;
});
function clone(value: DashboardLayout): DashboardLayout {
  return { schemaVersion: value.schemaVersion, widgets: value.widgets.map(item => ({ ...item, settings: {} })) };
}
function definition(id: DashboardWidgetId) {
  return DASHBOARD_WIDGET_REGISTRY.find(item => item.layout.id === id)!;
}
function widgetTitle(id: DashboardWidgetId): string {
  return {
    "sip-rpm": "实时 SIP RPM",
    "sip-today": "今日 SIP 处理数量",
    "play-success-24h": "点播成功率",
    "media-traffic-today": "今日媒体流量",
    "media-runtime": "流媒体运行态",
    "sip-monitor": "GB28181 SIP 协议监控",
    "device-online-rate": "设备在线率",
    "channel-online-rate": "通道在线率",
    "media-rate": "媒体实时速率",
    "media-node-health": "媒体节点健康",
    "active-stream-ranking": "活跃流排行",
    "platform-info": "平台信息",
    "proxy-summary": "推拉流汇总",
    "cascade-summary": "国标级联汇总",
    "openapi-summary": "OpenAPI 汇总"
  }[id];
}
function openMediaRuntimeLedger(kind: MediaRuntimeLedgerKind) {
  if (editing.value) return;
  mediaLedgerKind.value = kind;
  mediaLedgerVisible.value = true;
}
function openWidgetDrilldown(id: DashboardWidgetId) {
  openDashboardCardDrilldown(
    id,
    editing.value,
    metric => {
      void drilldown.open(metric);
    },
    () => openMediaRuntimeLedger("streams")
  );
}
function onWidgetDrilldownKeydown(event: KeyboardEvent, id: DashboardWidgetId) {
  handleDashboardCardDrilldownKeydown(
    event,
    id,
    editing.value,
    metric => {
      void drilldown.open(metric);
    },
    () => openMediaRuntimeLedger("streams")
  );
}

async function loadLayout() {
  try {
    const response = await getHomeDashboardLayout();
    layout.value = normalizeDashboardLayout(response.data.layout);
    revision.value = response.data.revision;
  } catch {
    layout.value = clone(DEFAULT_DASHBOARD_LAYOUT);
  }
  savedLayout.value = clone(layout.value);
  layoutLoading.value = false;
  await nextTick();
  initGrid();
}
async function refreshData() {
  if (refreshing.value) return;
  refreshing.value = true;
  const opsNeeded = needsOpsSummary.value;
  const results = await Promise.allSettled([
    fetchSipDashboardSnapshot({ window: "60s", precision: "1s" }),
    getZLMOverview(),
    canViewSipConfig.value ? fetchSipPlatformInfo() : Promise.resolve(null),
    getHomeDashboardSummary(["assets", "aggregate"]),
    getSystemEnvironment(),
    // 三张汇总卡没勾就不发这次请求：它们各自要查不同的表，没必要陪着 5 秒轮询一起跑。
    opsNeeded ? getHomeDashboardSummary(["ops"]) : Promise.resolve(null)
  ]);
  const [sip, overview, platform, summary, environment, ops] = results;
  if (sip.status === "fulfilled") sipSnapshot.value = sip.value.data;
  if (overview.status === "fulfilled") {
    mediaOverview.value = overview.value.data;
    mediaRuntimeStatus.value = overview.value.data.partial ? "partial" : "complete";
    mediaRateSamples.value = overview.value.data.mediaRateSamples ?? [];
  } else mediaRuntimeStatus.value = "unavailable";
  if (!canViewSipConfig.value) platformInfo.value = null;
  else if (platform.status === "fulfilled" && platform.value) platformInfo.value = platform.value.data;
  if (environment.status === "fulfilled" && environment.value) systemEnvironment.value = environment.value.data;
  if (summary.status === "fulfilled") {
    dashboardSummary.value = summary.value.data;
    const assets = dashboardSummary.value.assets;
    if (assets && ["ok", "partial", "empty"].includes(assets.status)) {
      devices.value = { total: assets.data.devices.total, online: assets.data.devices.online };
      channels.value = { total: assets.data.channels.total, online: assets.data.channels.online };
    }
    // ⛔ 这里不再自攒趋势样本：成功率与流量的序列都由后端随 summary 一起给
    //    （前端自攒只有"打开页面后这 2 分钟"，且一刷新就归零，画出来是假的平线）。
  } else dashboardSummary.value = null;
  // ops 失败时保留上一帧：三张卡都比「整块清空」更怕闪。
  if (ops.status === "fulfilled" && ops.value) opsSummary.value = ops.value.data;
  else if (!opsNeeded) opsSummary.value = null;
  updatedAt.value = new Date();
  refreshing.value = false;
}
function initGrid() {
  grid?.destroy();
  // GridStack mutates DOM attributes; restore canonical geometry before rebuilding.
  for (const element of Array.from(gridElement.value?.children ?? [])) {
    const item = layout.value.widgets.find(widget => widget.id === element.getAttribute("gs-id"));
    if (!item) continue;
    const limits = definition(item.id);
    for (const [key, value] of Object.entries({
      x: item.x,
      y: item.y,
      w: item.w,
      h: item.h,
      "min-w": limits.minW,
      "max-w": limits.maxW,
      "min-h": limits.minH,
      "max-h": limits.maxH
    }))
      element.setAttribute(`gs-${key}`, String(value));
  }
  grid = gridElement.value
    ? createDashboardGrid(gridElement.value, undefined, {
        onChange(items) {
          for (const value of items) {
            const item = layout.value.widgets.find(widget => widget.id === value.id);
            if (item) Object.assign(item, value);
          }
        }
      })
    : null;
  grid?.setEditing(editing.value);
}
async function rebuildGrid() {
  await nextTick();
  initGrid();
}
function startEditing() {
  if (!canEditLayout.value) return;
  savedLayout.value = clone(layout.value);
  editing.value = true;
  grid?.setEditing(true);
}
function cancelEditing() {
  layout.value = clone(savedLayout.value);
  editing.value = false;
  rebuildGrid();
}
async function saveLayout() {
  if (!canSaveLayout.value) return;
  saving.value = true;
  try {
    const response = await saveHomeDashboardLayout(revision.value, normalizeDashboardLayout(layout.value));
    revision.value = response.data.revision;
    layout.value = normalizeDashboardLayout(response.data.layout);
    savedLayout.value = clone(layout.value);
    editing.value = false;
    Message.success("仪表盘布局已保存");
    await rebuildGrid();
  } catch (error: any) {
    error?.response?.status === 409 ? Message.warning("布局已在其他页面更新，请刷新后重试") : Message.error("仪表盘布局保存失败");
  } finally {
    saving.value = false;
  }
}
async function resetLayout() {
  if (!canResetLayout.value) return;
  try {
    const response = await resetHomeDashboardLayout();
    revision.value = response.data.revision;
    layout.value = normalizeDashboardLayout(response.data.layout);
    savedLayout.value = clone(layout.value);
    Message.success("已恢复默认布局");
    await rebuildGrid();
  } catch {
    Message.error("恢复默认布局失败");
  }
}
function number(value: number | null | undefined) {
  return value == null || !Number.isFinite(value) ? "--" : value.toLocaleString("zh-CN");
}
function runtimeMetric(value: number) {
  return mediaOverview.value ? value : null;
}
function percent(value: number | null | undefined) {
  return value == null ? "--" : `${(value * 100).toFixed(1)}%`;
}
function bytes(value: number | null | undefined) {
  if (value == null || !Number.isFinite(value)) return "--";
  if (value >= 1024 ** 3) return `${(value / 1024 ** 3).toFixed(1)} GB`;
  if (value >= 1024 ** 2) return `${(value / 1024 ** 2).toFixed(1)} MB`;
  if (value >= 1024) return `${(value / 1024).toFixed(1)} KB`;
  return `${value.toFixed(0)} B`;
}
function duration(milliseconds: number) {
  const totalMinutes = Math.floor(milliseconds / 60_000);
  const days = Math.floor(totalMinutes / 1440),
    hours = Math.floor((totalMinutes % 1440) / 60),
    minutes = totalMinutes % 60;
  return days ? `${days} 天 ${hours} 小时` : hours ? `${hours} 小时 ${minutes} 分钟` : `${minutes} 分钟`;
}
onMounted(async () => {
  await Promise.all([loadLayout(), refreshData()]);
  timer = setInterval(refreshData, 5_000);
  clockTimer = setInterval(() => {
    clockNow.value = new Date();
  }, 1_000);
});
onBeforeUnmount(() => {
  if (timer) clearInterval(timer);
  if (clockTimer) clearInterval(clockTimer);
  grid?.destroy();
});
</script>

<style scoped lang="scss">
.dashboard-shell {
  min-height: 100%;
  padding: 18px;
  color: var(--uvp-text-primary);
}
.dashboard-header {
  display: flex;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 12px;
}
.dashboard-title {
  display: flex;
  gap: 12px;
  align-items: center;
}
.dashboard-title h1 {
  margin: 1px 0 0;
  font-size: 24px;
}
.dashboard-title small,
.card p {
  color: var(--uvp-text-tertiary);
}
.title-icon {
  display: grid;
  place-items: center;
  width: 42px;
  height: 42px;
  color: var(--uvp-brand);
  background: var(--uvp-brand-soft);
  border-radius: 9px;
}
.actions {
  display: flex;
  gap: 8px;
  align-items: center;
}

// ⛔ 尺寸与配色一律走全局语义类（uvp-btn-primary / -secondary / -neutral /
//    uvp-refresh-btn，唯一真源 web/src/styles/uvp-buttons.scss）。
//    2026-11-04 前这里自持一套 .secondary 白底灰字 + 36px 高，
//    导致仪表盘刷新按钮是全站唯一"没上色"的按钮，且比别的页面高 2px。
.live {
  display: flex;
  gap: 7px;
  align-items: center;
  margin-right: 4px;
  font-size: 12px;
  color: var(--uvp-text-secondary);
}
.live i {
  width: 7px;
  height: 7px;
  background: var(--uvp-brand-cyan);
  border-radius: 50%;
  box-shadow: 0 0 0 4px color-mix(in srgb, var(--uvp-brand-cyan) 12%, transparent);
}
.widget-picker {
  display: flex;
  gap: 14px;
  align-items: center;
  padding: 10px 14px;
  margin-bottom: 12px;
  overflow-x: auto;
  font-size: 12px;
  background: var(--uvp-panel-bg);
  border: 1px solid var(--uvp-panel-border);
  border-radius: 9px;
}
.widget-picker label {
  display: inline-flex;
  gap: 5px;
  align-items: center;
  white-space: nowrap;
}
.widget-picker > span {
  margin-left: auto;
  color: var(--uvp-text-tertiary);
  white-space: nowrap;
}
.loading {
  display: grid;
  gap: 10px;
  place-content: center;
  justify-items: center;
  min-height: 420px;
  color: var(--uvp-text-secondary);
}
.dashboard-grid {
  margin: -6px;
}
.card {
  position: relative;
  box-sizing: border-box;
  container-type: inline-size;
  padding: 15px;
  overflow: hidden;
  background: var(--uvp-panel-bg);
  border: 1px solid var(--uvp-panel-border);
  border-radius: var(--uvp-panel-radius);
  box-shadow: var(--uvp-panel-shadow);
}
.dashboard-grid > .grid-stack-item > .grid-stack-item-content.card {
  overflow: hidden;
}

// 今日媒体流量卡信息最密（数值 + 两行说明 + 上行/下行切换 + 曲线），
// 说明文字被挤到两行后底部会溢出版心，这里把数值的上边距收紧腾出空间。
.widget-media-traffic-today .kpi {
  margin-top: 14px;
}
.drilldown-card[role="button"] {
  cursor: pointer;
  transition:
    border-color 0.16s ease,
    box-shadow 0.16s ease;
}
.drilldown-card[role="button"]:hover {
  border-color: color-mix(in srgb, var(--uvp-brand) 45%, var(--uvp-panel-border));
}
.drilldown-card[role="button"]:focus-visible {
  outline: 2px solid var(--uvp-brand);
  outline-offset: 2px;
}
.editing .card {
  border-color: color-mix(in srgb, var(--uvp-brand) 45%, var(--uvp-panel-border));
}
.editing .drilldown-card {
  cursor: move;
}
.drag {
  position: absolute;
  top: 4px;
  right: 7px;
  z-index: 3;
  color: var(--uvp-text-tertiary);
  cursor: move;
}
.kpi {
  margin-top: 25px;
  font-size: 29px;
  font-weight: 700;
  line-height: 1;
}
.kpi small {
  margin-left: 3px;
  font-size: 12px;
  font-weight: 500;
  color: var(--uvp-text-tertiary);
}

// 迷你趋势图固定在卡片右下（见 MiniTrend.vue），说明文字让出右侧，避免文字压在曲线上。
.card p {
  max-width: 54%;
  margin-top: 9px;
  font-size: 11px;
  text-wrap: balance;
}
.traffic-legend {
  position: absolute;
  bottom: 13px;
  left: 15px;
  display: flex;
  gap: 10px;
}
.traffic-legend button {
  display: inline-flex;
  gap: 4px;
  align-items: center;
  padding: 0;
  font: inherit;
  font-size: 10px;
  color: var(--uvp-text-tertiary);
  cursor: pointer;
  background: none;
  border: 0;
}
.traffic-legend button.active {
  color: var(--uvp-text-primary);
}
.traffic-legend i {
  width: 7px;
  height: 7px;
  border-radius: 50%;
}
.traffic-legend .up {
  background: var(--uvp-brand);
}
.traffic-legend .down {
  background: var(--uvp-brand-cyan);
}
.runtime-coverage {
  position: absolute;
  top: 14px;
  right: 14px;
  padding: 2px 6px;
  font-size: 10px;
  color: var(--uvp-warning);
  background: color-mix(in srgb, var(--uvp-warning) 10%, transparent);
  border-radius: 999px;
}
.runtime-coverage.unavailable {
  color: var(--uvp-danger);
  background: color-mix(in srgb, var(--uvp-danger) 10%, transparent);
}
.runtime {
  display: grid;
  grid-template-columns: repeat(2, 1fr);
  gap: 4px 12px;
  margin-top: 6px;
}
.runtime button {
  display: flex;
  flex-direction: column;
  gap: 2px;
  padding: 3px;
  color: inherit;
  text-align: left;
  cursor: pointer;
  background: transparent;
  border: 0;
  border-radius: 5px;
}
.runtime button:hover,
.runtime button:focus-visible {
  outline: none;
  background: var(--uvp-brand-soft);
}
.runtime small {
  font-size: 10px;
  line-height: 1;
  color: var(--uvp-text-tertiary);
}
.runtime strong {
  font-size: 20px;
  line-height: 1.05;
}

// 推拉流 / 级联 / OpenAPI 三张汇总卡共用一套栅格：2×2 数字块 + 一行脚注。
// ⛔ 这里故意不用 <button>：这三张卡只读，不能给用户"点了会跳转"的错觉
//    （媒体运行态那四个数字是可点的台账入口，两者不要混用同一套样式）。
.summary-tiles {
  display: grid;
  grid-template-columns: repeat(2, 1fr);
  gap: 10px 14px;
  margin-top: 12px;
}
.summary-tiles > span {
  display: flex;
  flex-direction: column;
  gap: 3px;
  min-width: 0;
}
.summary-tiles small {
  font-size: 11px;
  line-height: 1.2;
  color: var(--uvp-text-tertiary);
  white-space: nowrap;
}
.summary-tiles strong {
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 19px;
  font-weight: 600;
  font-variant-numeric: tabular-nums;
  line-height: 1.05;
  white-space: nowrap;
}
.summary-tiles strong em {
  margin-left: 2px;
  font-size: 11px;
  font-style: normal;
  font-weight: 400;
  color: var(--uvp-text-tertiary);
}
.summary-note {
  padding-top: 8px;
  margin-top: auto;
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 11px;
  line-height: 1.4;
  color: var(--uvp-text-tertiary);
  white-space: nowrap;
}
.widget-proxy-summary .card,
.widget-cascade-summary .card,
.widget-openapi-summary .card {
  display: flex;
  flex-direction: column;
}
.widget-media-node-health .card,
.widget-platform-info .card {
  display: flex;
  flex-direction: column;
}
.platform-info {
  display: grid;
  flex: 1;
  grid-template-columns: 0.8fr 0.9fr 1.3fr;
  gap: 12px 18px;
  align-content: center;
  align-items: center;
  margin-top: 7px;
}
.platform-env-cell strong {
  font-size: 14px;
  font-weight: 600;
  overflow-wrap: anywhere;
  white-space: normal;
}
.platform-info > span {
  display: flex;
  flex-direction: column;
  gap: 5px;
  align-items: center;
  min-width: 0;
  text-align: center;
}
.platform-info small {
  font-size: 11px;
  color: var(--uvp-text-tertiary);
}
.platform-info strong {
  font-size: 20px;
  white-space: nowrap;
}
.platform-clock em {
  font-size: 10px;
  font-style: normal;
  color: var(--uvp-text-tertiary);
  white-space: nowrap;
}
.clock-time-shell {
  display: flex;
  align-items: center;
  justify-content: center;
  width: 108px;
  height: 24px;
  font-variant-numeric: tabular-nums;
}
.clock-time-shell > b {
  width: 8px;
  font-size: 20px;
  font-weight: 600;
  line-height: 24px;
}
.clock-unit-shell {
  position: relative;
  width: 28px;
  height: 24px;
  overflow: hidden;
}
.clock-unit {
  position: absolute;
  inset: 0;
  display: block;
  font-size: 20px;
  line-height: 24px;
  letter-spacing: 0.04em;
}
.clock-tick-enter-active,
.clock-tick-leave-active {
  transition:
    opacity 0.18s ease,
    transform 0.18s ease,
    filter 0.18s ease;
}
.clock-tick-enter-from {
  opacity: 0;
  filter: blur(2px);
  transform: translateY(6px);
}
.clock-tick-leave-to {
  opacity: 0;
  filter: blur(2px);
  transform: translateY(-6px);
}
.embedded {
  gap: 10px;
  height: 100%;
  padding: 0;
  border: 0;
  box-shadow: none;
}

/* ⛔ 图表保底 90px（卡片被拖小的时候不能把 y=0 基线和 x 轴标签挤掉），
   但卡片下方有富余高度时要让曲线区自己吃掉，别把空白全留在事务网格下面。
   只许长、不许缩：缩起来会重现「画布高度 > 可见区高度」被 overflow:hidden 裁掉基线的老问题。 */
.embedded :deep(.pulse) {
  flex: 1 0 auto;
}
.embedded :deep(.pulse__chart) {
  flex: 1 1 auto;
  height: auto;
  min-height: 90px;
}
.rate-head {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  align-items: flex-end;
  justify-content: space-between;
  margin: 14px 0 6px;
}
.rate-metrics {
  display: flex;
  gap: 22px;
  min-width: 0;
}
.rate-metric {
  display: flex;
  flex-direction: column;
  gap: 3px;
  min-width: 0;
}
.rate-label {
  display: inline-flex;
  gap: 5px;
  align-items: center;
  font-size: 10px;
  color: var(--uvp-text-tertiary);
}
.rate-label i {
  flex: 0 0 7px;
  width: 7px;
  height: 7px;
  border-radius: 50%;
}
.rate-label .up {
  background: var(--uvp-brand);
}
.rate-label .down {
  background: var(--uvp-brand-cyan);
}
.rate-metric strong {
  font-size: 20px;
  line-height: 1;
  white-space: nowrap;
}
.rate-metric small {
  margin-left: 2px;
  font-size: 10px;
  font-weight: 500;
  color: var(--uvp-text-tertiary);
}
.rate-sample-state {
  font-size: 10px;
  color: var(--uvp-text-tertiary);
  white-space: nowrap;
}
.health-content {
  display: flex;
  flex: 1;
  flex-direction: column;
  justify-content: center;
}
.health-total {
  display: flex;
  gap: 7px;
  align-items: baseline;
  justify-content: center;
  margin: 0 0 24px;
}
.health-total strong {
  font-size: 32px;
}
.health-total span {
  font-size: 11px;
  color: var(--uvp-text-tertiary);
}
.health-legend {
  display: flex;
  justify-content: space-around;
  font-size: 11px;
  color: var(--uvp-text-secondary);
}
.health-legend i {
  display: inline-block;
  width: 7px;
  height: 7px;
  margin-right: 4px;
  border-radius: 50%;
}
.health-legend .ok {
  background: var(--uvp-brand-cyan);
}
.health-legend .warn {
  background: var(--uvp-warning);
}
.health-legend .bad {
  background: var(--uvp-danger);
}
.ranking {
  margin-top: 14px;
}
.ranking > div {
  display: grid;
  grid-template-columns: 26px 1fr 90px 110px;
  gap: 10px;
  align-items: center;
  min-height: 38px;
  font-size: 11px;
  border-bottom: 1px solid var(--uvp-panel-border);
}
.rank {
  color: var(--uvp-text-tertiary);
  text-align: center;
}
.stream {
  display: flex;
  flex-direction: column;
  min-width: 0;
}
.stream strong,
.stream small {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.stream small {
  color: var(--uvp-text-tertiary);
}
.viewer {
  color: var(--uvp-brand-cyan);
}
.ranking > div > strong {
  text-align: right;
}
.empty {
  display: grid;
  place-items: center;
  min-height: 90px;
  color: var(--uvp-text-tertiary);
}
.spin {
  animation: spin 1s linear infinite;
}

@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}

@media (width <=900px) {
  .dashboard-header {
    align-items: flex-start;
  }
  .actions {
    flex-wrap: wrap;
    justify-content: flex-end;
  }
  .live {
    justify-content: flex-end;
    width: 100%;
  }
}

.compact-edit-hint {
  display: none;
}
.widget-media-rate .card {
  display: flex;
  flex-direction: column;
}
.widget-media-rate :deep(.media-rate-area) {
  flex: 1;
  height: auto;
  min-height: 0;
}
.embedded :deep(.pulse__head) {
  flex-wrap: wrap;
  gap: 8px;
}
.embedded :deep(.pulse__legend) {
  flex-wrap: wrap;
}
.embedded :deep(.pulse__legend > span) {
  white-space: nowrap;
}

// 卡片窄到放不下"左文字 + 右曲线"时，才把迷你趋势图压窄。
// 注意：容器查询的宽度按内容盒算（正常 4 列卡片内容盒约 211px），
// 阈值必须低于它，否则标准卡片会被误判成窄卡、曲线又缩回 79px。
@container (max-width:170px) {
  .mini-trend {
    width: clamp(24px, calc(100cqw - 132px), 88px);
  }
}

@container (max-width:520px) {
  .embedded :deep(.summary-bar) {
    grid-template-columns: 1fr;
    gap: 10px;
  }
  .embedded :deep(.summary-bar__divider) {
    display: none;
  }
  .embedded :deep(.summary-bar__stats) {
    gap: 28px;
  }
  .embedded :deep(.pulse__stats) {
    display: block;
    margin: 4px 0 0;
  }
  .embedded :deep(.tx-grid) {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .embedded :deep(.tx-cell__en) {
    display: block;
    margin-left: 0;
  }
}

@container (max-width:400px) {
  .platform-info {
    grid-template-columns: repeat(2, minmax(0, 1fr));
    gap: 12px;
  }
  .platform-info > .platform-clock {
    grid-column: 1/-1;
  }
  .platform-info > span > strong {
    font-size: 17px;
    overflow-wrap: anywhere;
    white-space: normal;
  }
  .ranking > div {
    grid-template-columns: 20px minmax(0, 1fr) auto;
    gap: 6px;
  }
  .ranking > div > strong {
    grid-column: 2/-1;
    font-size: 11px;
  }
}

@media (width <=1279px) {
  .desktop-edit-hint,
  .drag {
    display: none;
  }
  .widget-picker {
    flex-wrap: wrap;
    gap: 12px;
    overflow: visible;
  }
  .widget-picker > .compact-edit-hint {
    display: block;
    width: 100%;
    margin-left: 0;
  }
}

@media (width <=767px) {
  .dashboard-shell {
    padding: 12px;
  }
  .dashboard-header {
    flex-direction: column;
    gap: 12px;
  }
  .dashboard-title {
    min-width: 0;
  }
  .actions {
    flex-wrap: wrap;
    justify-content: flex-start;
    width: 100%;
  }
  .live {
    justify-content: flex-start;
  }
  .actions button {
    min-height: 40px;
  }
  .widget-picker label {
    min-height: 32px;
  }
  .dashboard-grid.gs-1 {
    display: flex;
    flex-direction: column;
    gap: 12px;
    height: auto !important;
    margin: 0;
  }
  .dashboard-grid.gs-1 > .grid-stack-item {
    position: relative;
    inset: auto !important;
    width: 100% !important;
    height: auto !important;
  }
  .dashboard-grid.gs-1 > .grid-stack-item > .card {
    position: relative;
    inset: auto;
    min-height: 160px;
  }
  .dashboard-grid.gs-1 > .widget-media-rate > .card {
    height: 340px;
  }
  .dashboard-grid.gs-1 > .widget-device-online-rate > .card,
  .dashboard-grid.gs-1 > .widget-channel-online-rate > .card {
    height: 300px;
  }
  .dashboard-grid.gs-1 > .widget-media-node-health > .card {
    height: 240px;
  }
  .dashboard-grid.gs-1 > .widget-platform-info > .card {
    min-height: 260px;
  }
  .dashboard-grid.gs-1 > .widget-sip-monitor .embedded {
    height: auto;
  }
  .traffic-legend button {
    min-height: 32px;
  }
}
</style>
