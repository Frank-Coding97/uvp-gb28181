<script setup lang="ts">
import { computed } from "vue";
import { Activity, AlertTriangle, CheckCircle2, Loader2, Link2, Play, Signal, Video } from "@lucide/vue";

interface ProbeDurationOption {
  value: number;
  label: string;
}

const props = defineProps<{
  phase: string;
  streamInfo: Record<string, any>;
  playResult: Record<string, any> | null;
  readerCount: number;
  totalReaderCount: number;
  monitorBytesSpeedText: string;
  monitorTotalBytesText: string;
  monitorCollectedAtText: string;
  monitorAudioTrack?: Record<string, any> | null;
  liveMetrics: Record<string, any>;
  probeState: string;
  probeStatusText: string;
  canDiagnosePlayback: boolean;
  probeButtonText: string;
  probeDurationMs: number;
  probeDurations: readonly ProbeDurationOption[];
  probeResult: Record<string, any> | null;
  probeFinishedAt: string;
  formatLoss: (value: number | null) => string;
  /**
   * 拉流代理模式才有：代理自己的配置（源地址/传输/超时/重试/无人观看/音频/录制）。
   *
   * 为什么塞在探针侧栏里：控制台右侧这一列的高度是跟着画面走的，代理模式下
   * 概览 + 探针两张卡填不满，底下会空一大块；把「这一路流是从哪拉的、按什么
   * 策略拉的」放在这里，既补上了空间，也正好是看代理流时最想确认的东西。
   */
  pullProxy?: {
    sourceUrl?: string;
    rtpType?: number;
    timeoutSec?: number;
    retryCount?: number;
    noneReader?: "keep" | "ondemand";
    enableAudio?: boolean;
    enableMp4?: boolean;
  } | null;
}>();

const emit = defineEmits<{
  (event: "startProbe"): void;
  (event: "update:probeDuration", value: number): void;
}>();

const durationModel = computed({
  get: () => props.probeDurationMs,
  set: value => emit("update:probeDuration", Number(value))
});

/** 代理配置的中文档位：别让用户对着 -1 / 0 / 1 猜含义。 */
const pullFacts = computed(() => {
  const proxy = props.pullProxy;
  if (!proxy) return null;
  const retry = Number(proxy.retryCount ?? 0);
  const transport = Number(proxy.rtpType) === 1 ? "UDP" : "TCP";
  const retryText = retry < 0 ? "无限重试" : retry === 0 ? "不重试" : `最多 ${retry} 次`;
  const noneReader = proxy.noneReader === "keep" ? "常驻保留" : "按需拉流";
  return {
    sourceUrl: proxy.sourceUrl || "—",
    // 一行紧凑排下来：右侧这一列的高度是跟着画面走的，四项配置拆成两行会把
    // 「逐帧健康检测」挤出可视区（实测溢出 29px，右侧要多出一条滚动条）。
    meta: `传输 ${transport} · 超时 ${Number(proxy.timeoutSec ?? 10)} 秒 · ${retryText} · 无人观看 ${noneReader}`
  };
});
</script>

<template>
  <div class="panel probe-panel" :class="{ 'is-pull': Boolean(pullProxy) }" data-testid="linked-side-probe">
    <section class="stream-brief probe-card" data-testid="stream-brief">
      <div class="section-hd first">
        <span class="section-title"><Signal :size="13" />概览</span>
        <span class="section-meta">2 秒刷新 · {{ monitorCollectedAtText }}</span>
      </div>
      <div class="stream-brief-overview">
        <div>
          <span>当前观看</span>
          <strong>{{ readerCount }}</strong>
          <small>累计 {{ totalReaderCount }}</small>
        </div>
        <div>
          <span>数据速率</span>
          <strong>{{ monitorBytesSpeedText }}</strong>
          <small>累计 {{ monitorTotalBytesText }}</small>
        </div>
        <div>
          <span>媒体节点</span>
          <strong :title="streamInfo.nodeName">{{ streamInfo.nodeName }}</strong>
          <small :title="streamInfo.nodeHost">{{ streamInfo.nodeHost }}</small>
        </div>
        <div>
          <span>流 ID</span>
          <strong :title="streamInfo.streamId || '—'">{{ streamInfo.streamId || "—" }}</strong>
          <!-- 拉流代理没有 SSRC，只有应用名；没有 SSRC 时不要显示成「SSRC —」。 -->
          <small :title="`${streamInfo.ssrc ? `SSRC ${streamInfo.ssrc} · ` : ''}APP ${playResult?.app || '—'}`">
            <template v-if="streamInfo.ssrc">SSRC {{ streamInfo.ssrc }} · </template>APP
            {{ playResult?.app || "—" }}
          </small>
        </div>
      </div>

      <div class="stream-brief-split">
        <section class="stream-brief-kind video">
          <header><Video :size="12" />视频</header>
          <div class="stream-brief-rows">
            <div>
              <span>编码</span><strong>{{ streamInfo.videoCodec }}</strong>
            </div>
            <div>
              <span>分辨率</span><strong>{{ streamInfo.resolution }}</strong>
            </div>
            <div>
              <span>帧率</span><strong>{{ streamInfo.videoFps || "—" }}</strong>
            </div>
            <div>
              <span>丢包</span>
              <strong :class="{ warn: (liveMetrics.videoLoss ?? 0) > 0.005, err: (liveMetrics.videoLoss ?? 0) > 0.02 }">
                {{ formatLoss(liveMetrics.videoLoss) }}
              </strong>
            </div>
          </div>
        </section>
        <section class="stream-brief-kind audio">
          <header><Activity :size="12" />音频</header>
          <div class="stream-brief-rows">
            <div>
              <span>编码</span><strong>{{ streamInfo.audioCodec }}</strong>
            </div>
            <div>
              <span>采样率</span><strong>{{ streamInfo.audioSampleRate ? `${streamInfo.audioSampleRate} Hz` : "—" }}</strong>
            </div>
            <div>
              <span>声道</span><strong>{{ monitorAudioTrack?.channels || "—" }}</strong>
            </div>
            <div>
              <span>丢包</span>
              <strong :class="{ warn: (liveMetrics.audioLoss ?? 0) > 0.005, err: (liveMetrics.audioLoss ?? 0) > 0.02 }">
                {{ formatLoss(liveMetrics.audioLoss) }}
              </strong>
            </div>
          </div>
        </section>
      </div>
    </section>

    <!-- 拉流配置：只有代理模式才有。这一列的高度跟着画面走，代理模式下概览 + 探针
         填不满、底下会空一块 —— 把「这路流是从哪拉的、按什么策略拉的」放这里，
         既补上空间，也正好是看代理流时最想确认的信息。 -->
    <section v-if="pullFacts" class="probe-card pull-config" data-testid="pull-config">
      <div class="pull-config-hd">
        <span class="section-title"><Link2 :size="12" />拉流配置</span>
        <span class="section-meta">口令已脱敏</span>
      </div>
      <p class="pull-config-source" :title="pullFacts.sourceUrl">{{ pullFacts.sourceUrl }}</p>
      <p class="pull-config-meta">{{ pullFacts.meta }}</p>
    </section>

    <section class="probe-card" data-testid="probe-check">
      <div class="section-hd first">
        <span class="section-title"><Activity :size="13" />逐帧健康检测</span>
        <span class="probe-status" :class="probeState"><span class="dot"></span>{{ probeStatusText }}</span>
      </div>

      <div v-if="canDiagnosePlayback" class="probe-action-row">
        <a-button
          type="primary"
          size="small"
          html-type="button"
          class="probe-action"
          data-testid="probe-start"
          :disabled="phase !== 'playing' || probeState === 'sampling'"
          @click="emit('startProbe')"
        >
          <Loader2 v-if="probeState === 'sampling'" :size="14" class="spin" />
          <Play v-else :size="14" />
          <span>{{ probeButtonText }}</span>
        </a-button>
        <a-select
          v-model="durationModel"
          class="probe-duration"
          data-testid="probe-duration"
          aria-label="采样时长"
          :disabled="probeState === 'sampling'"
        >
          <a-option v-for="duration in probeDurations" :key="duration.value" :value="duration.value">
            {{ duration.label }}
          </a-option>
        </a-select>
      </div>

      <div class="probe-summary" :class="{ muted: probeState !== 'complete' }">
        <div>
          <span>采样时长</span
          ><strong>{{ probeResult ? (probeResult.summary.sampleDurationMs / 1000).toFixed(2) : "—" }}<em>s</em></strong>
        </div>
        <div>
          <span>采集帧数</span><strong>{{ probeResult?.summary.frameCount ?? "—" }}<em>帧</em></strong>
        </div>
        <div>
          <span>采样流量</span
          ><strong>{{ probeResult ? Math.round(probeResult.summary.totalBytes / 1024) : "—" }}<em>KB</em></strong>
        </div>
      </div>

      <div
        v-if="probeState === 'complete'"
        class="probe-verdict"
        :class="{ warning: probeResult?.health.status === 'warning', error: probeResult?.health.status === 'error' }"
        :title="`完成于 ${probeFinishedAt} · ${probeResult?.health.issues?.[0]?.message || '未发现异常帧间隔'}`"
      >
        <CheckCircle2 v-if="probeResult?.health.status === 'ok'" :size="14" />
        <AlertTriangle v-else :size="14" />
        <strong>{{ probeResult?.health.status === "ok" ? "流健康，帧序与时间戳连续" : "检测发现需要关注的问题" }}</strong>
      </div>
    </section>
  </div>
</template>

<style scoped lang="scss">
.panel {
  display: grid;
  gap: 10px;
}
.probe-panel {
  gap: 8px;
}

/* 代理模式：这一列要和左边画面等高。
 * ⛔ 用 flex 而不是 grid 的 auto/1fr/auto：grid 里两条 auto 轨道会按 align-content
 *    把剩余空间分走，1fr 反而被压到比内容还矮 ⇒ 拉流配置卡溢出到探针卡上（实测重叠）。
 *    改成 flex 后只有中间那张卡 flex:1，另外两张各按内容高。 */
.probe-panel.is-pull {
  display: flex;
  flex-direction: column;
  height: 100%;
}

/* 多出来的高度给「概览」卡：它内部的视频/音频两块本来就是按行拉伸的，
 * 长高不会露出空膛。⛔ 别让「拉流配置」去长——那张卡长高以后地址和配置之间
 * 会空出一大块，看着像渲染坏了（1920×1080 实测中间空 ~100px）。 */
.probe-panel.is-pull > .probe-card.stream-brief {
  flex: 1 1 auto;
}

/* ⛔ 别在这加 `.probe-panel.is-pull > .probe-card { flex: 0 0 auto }` 这种一把梭：
 *    它的权重（3 个类）会压过上面 `.stream-brief` 那条，概览卡就长不起来了。 */

/* ⛔ 必须写成 .probe-card.pull-config：`.probe-card { display: grid }` 在文件后面，
 *    单类名会被它按源码顺序压过去。 */
.probe-card.pull-config {
  display: flex;
  flex: 0 0 auto;
  flex-direction: column;
  gap: 5px;
  padding: 7px 11px;
  overflow: hidden;
}
.pull-config-hd {
  display: flex;
  flex: 0 0 auto;
  gap: 8px;
  align-items: center;
  justify-content: space-between;
}
.pull-config-source {
  flex: 0 0 auto;
  padding: 5px 8px;
  margin: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  font-family: ui-monospace, Menlo, monospace;
  font-size: 9.5px;
  line-height: 1.45;
  color: var(--uvp-text-secondary);
  white-space: nowrap;
  background: var(--uvp-list-toolbar-bg);
  border: 1px solid var(--uvp-panel-border);
  border-radius: 7px;
}
.pull-config-meta {
  flex: 0 0 auto;
  margin: auto 0 0;
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 9.5px;
  line-height: 1.4;
  color: var(--uvp-text-secondary);
  white-space: nowrap;
}
.section-hd {
  display: flex;
  gap: 8px;
  align-items: center;
  justify-content: space-between;
  margin-top: 10px;
}
.section-hd.first {
  margin-top: 0;
}
.section-title {
  display: inline-flex;
  gap: 6px;
  align-items: center;
  font-size: 11.5px;
  font-weight: 600;
  color: var(--uvp-text-primary);
}
.section-meta {
  display: inline-flex;
  gap: 4px;
  align-items: center;
  font-size: 9.5px;
  color: var(--uvp-text-secondary);
}
.probe-card {
  display: grid;
  gap: 7px;
  padding: 9px 11px;
  background: var(--uvp-list-toolbar-bg);
  border: 1px solid var(--uvp-panel-border);
  border-radius: 10px;
}
.probe-card.stream-brief {
  grid-template-rows: auto minmax(0, 1fr) auto;
  min-height: 0;
}
.stream-brief-overview {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  grid-auto-rows: minmax(0, 1fr);
  background: var(--uvp-list-toolbar-bg);
  border: 1px solid var(--uvp-panel-border);
  border-radius: 8px;
}
.stream-brief-overview > div {
  display: grid;
  gap: 2px;
  min-width: 0;
  padding: 7px 9px;
}
.stream-brief-overview > div:nth-child(2n) {
  border-left: 1px solid var(--uvp-panel-border);
}
.stream-brief-overview > div:nth-child(n + 3) {
  border-top: 1px solid var(--uvp-panel-border);
}
.stream-brief-overview span {
  font-size: 9.5px;
  color: var(--uvp-text-secondary);
}
.stream-brief-overview strong {
  overflow: hidden;
  text-overflow: ellipsis;
  font-family: ui-monospace, Menlo, monospace;
  font-size: 14px;
  font-weight: 650;
  color: var(--uvp-text-primary);
  white-space: nowrap;
}
.stream-brief-overview small {
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 9px;
  color: var(--uvp-text-secondary);
  white-space: nowrap;
}
.stream-brief-split {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 6px;
  align-items: stretch;
  min-height: 0;
}
.stream-brief-kind {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  padding: 7px 9px;
  background: var(--uvp-list-toolbar-bg);
  border: 1px solid var(--uvp-panel-border);
  border-radius: 8px;
}
.stream-brief-kind.audio {
  border-left: 2px solid var(--uvp-brand-cyan);
}
.stream-brief-kind.video {
  border-left: 2px solid var(--uvp-brand);
}
.stream-brief-kind header {
  display: inline-flex;
  gap: 4px;
  align-items: center;
  margin-bottom: 5px;
  font-size: 10px;
  font-weight: 600;
  color: var(--uvp-text-secondary);
}
.stream-brief-rows {
  display: grid;
  gap: 3px;
}
.stream-brief-rows > div {
  display: flex;
  gap: 6px;
  align-items: baseline;
  justify-content: space-between;
  min-width: 0;
}
.stream-brief-rows span {
  flex-shrink: 0;
  font-size: 9.5px;
  color: var(--uvp-text-secondary);
}
.stream-brief-rows strong {
  overflow: hidden;
  text-overflow: ellipsis;
  font-family: ui-monospace, Menlo, monospace;
  font-size: 10.5px;
  font-weight: 600;
  color: var(--uvp-text-primary);
  white-space: nowrap;
}
.stream-brief-rows strong.warn {
  color: var(--uvp-warning);
}
.stream-brief-rows strong.err {
  color: var(--uvp-danger);
}
.probe-status {
  display: inline-flex;
  flex-shrink: 0;
  gap: 5px;
  align-items: center;
  padding: 3px 7px;
  font-size: 9.5px;
  color: var(--uvp-text-secondary);
  background: var(--uvp-list-toolbar-bg);
  border: 1px solid var(--uvp-panel-border);
  border-radius: 999px;
}
.probe-status .dot {
  width: 5px;
  height: 5px;
  background: currentcolor;
  border-radius: 50%;
}
.probe-status.sampling {
  color: var(--uvp-warning);
  border-color: var(--uvp-warning-border);
}
.probe-status.complete {
  color: var(--uvp-brand-cyan);
  border-color: color-mix(in srgb, var(--uvp-brand-cyan) 30%, var(--uvp-panel-border));
}
.probe-action-row {
  display: flex;
  gap: 6px;
  align-items: stretch;
}
.probe-action.arco-btn[type="button"] {
  display: inline-flex;
  flex: 7 1 0;
  gap: 6px;
  align-items: center;
  justify-content: center;
  width: auto;
  min-width: 0;
  min-height: 30px;
  padding: 0 12px;
  font-size: 11.5px;
  font-weight: 600;
  color: var(--uvp-solid-text);
  cursor: pointer;
  background: var(--uvp-solid-bg);
  border: 0;
  border-radius: 7px;
}
.probe-action.arco-btn[type="button"]:hover:not(:disabled) {
  background: var(--uvp-brand-strong);
}
.probe-action.arco-btn[type="button"]:disabled {
  color: var(--uvp-text-disabled);
  cursor: not-allowed;
  background: var(--uvp-dialog-control-bg);
  opacity: 1;
}
:deep(.probe-duration) {
  flex: 3 1 0;
  min-width: 0;
}
.probe-summary {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  background: var(--uvp-list-toolbar-bg);
  border: 1px solid var(--uvp-panel-border);
  border-radius: 8px;
}
.probe-summary > div {
  display: grid;
  gap: 3px;
  min-width: 0;
  padding: 5px 8px;
}
.probe-summary > div + div {
  border-left: 1px solid var(--uvp-panel-border);
}
.probe-summary span {
  font-size: 9.5px;
  color: var(--uvp-text-secondary);
}
.probe-summary strong {
  font-family: ui-monospace, Menlo, monospace;
  font-size: 13px;
  font-weight: 650;
  color: var(--uvp-text-primary);
  white-space: nowrap;
}
.probe-summary em {
  margin-left: 2px;
  font-size: 9px;
  font-style: normal;
  font-weight: 400;
  color: var(--uvp-text-secondary);
}
.probe-summary.muted strong {
  color: var(--uvp-text-secondary);
}
.probe-verdict {
  display: flex;
  gap: 6px;
  align-items: center;
  padding: 7px 10px;
  color: var(--uvp-brand-cyan);
  background: color-mix(in srgb, var(--uvp-brand-cyan) 7%, transparent);
  border: 1px solid color-mix(in srgb, var(--uvp-brand-cyan) 24%, var(--uvp-panel-border));
  border-radius: 8px;
}
.probe-verdict > svg {
  flex-shrink: 0;
}
.probe-verdict strong {
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 10.5px;
  font-weight: 600;
  color: var(--uvp-text-primary);
  white-space: nowrap;
}
</style>
