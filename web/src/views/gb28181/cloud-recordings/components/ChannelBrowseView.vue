<template>
  <div class="channel-browse" data-testid="channel-browse">
    <!-- 左侧设备树与设备录像页同一个组件：同一个心智（选通道 → 看录像），
         状态由树自己持久化，所以两个页面切换时展开的层级不会丢。 -->
    <aside class="channel-browse__tree" aria-label="通道选择">
      <ChannelSourceTree
        :selected-channel-id="selectedChannelId"
        allow-offline-select
        @select="handleSelectChannel"
        @select-group="ignoreSelection"
        @favorite-saved="ignoreSelection"
      />
    </aside>

    <div class="channel-browse__body">
      <section class="player-column">
        <div class="player-viewport" data-testid="channel-browse-stage">
          <video
            v-if="sourceUrl"
            ref="videoRef"
            :src="sourceUrl"
            controls
            controlsList="nodownload"
            playsinline
            preload="metadata"
            data-testid="channel-browse-video"
            @error="handleMediaError"
            @loadedmetadata="restorePosition"
            @ended="playNextSegment"
          />
          <div v-else class="player-placeholder">
            <LoaderCircle v-if="accessLoading" :size="34" class="spin" aria-hidden="true" />
            <CircleAlert v-else-if="playerError" :size="40" aria-hidden="true" />
            <Videotape v-else :size="54" :stroke-width="1.3" aria-hidden="true" />
            <span>{{ placeholderText }}</span>
          </div>
          <span v-if="selectedChannel" class="player-overlay">{{ channelTitle }}</span>
        </div>

        <div class="player-caption">
          <div class="player-caption__text">
            <strong data-testid="channel-browse-current">{{
              currentRecording ? formatDateTime(currentRecording.startTime) : "未选择录像段"
            }}</strong>
            <small v-if="currentRecording">
              {{ durationText(currentRecording) }} · {{ formatFileSize(currentRecording.fileSize) }}
            </small>
            <small v-else-if="playerError" class="player-caption__error">{{ playerError }}</small>
            <small v-else>从右侧选择一段录像开始播放</small>
          </div>
          <a-button v-if="playerError" class="uvp-refresh-btn" data-testid="channel-browse-retry" @click="loadAccess(true)">
            重试
          </a-button>
        </div>
      </section>

      <aside class="segment-panel" data-testid="channel-browse-segments">
        <div class="segment-header">
          <div>
            <strong>云端录像</strong>
            <span data-testid="channel-browse-summary">{{ summary }}</span>
          </div>
        </div>

        <div class="segment-query">
          <a-range-picker
            v-model="range"
            class="time-picker"
            aria-label="录像时间范围"
            show-time
            value-format="YYYY-MM-DDTHH:mm:ssZ"
            format="MM-DD HH:mm"
            :allow-clear="false"
            :disabled="!selectedChannel || loading"
          />
          <button
            type="button"
            class="query-submit uvp-btn-primary"
            data-testid="channel-browse-query"
            :disabled="!selectedChannel || loading"
            @click="querySegments"
          >
            <Search :size="14" aria-hidden="true" />
            查询
          </button>
        </div>

        <div v-if="!selectedChannel" class="segment-hint" data-testid="channel-browse-hint">从左侧设备树选择一路通道</div>
        <div v-else-if="loading" class="segment-hint">
          <LoaderCircle :size="14" class="spin" aria-hidden="true" />正在查询云端录像
        </div>
        <div v-else-if="queryError" class="segment-hint segment-hint--error" data-testid="channel-browse-error">
          {{ queryError }}
        </div>
        <div v-else-if="!segments.length" class="segment-hint" data-testid="channel-browse-empty">
          该通道在所选时段没有云端录像
        </div>
        <div v-else class="segment-list">
          <button
            v-for="(record, index) in segments"
            :key="record.id"
            type="button"
            :data-testid="`channel-segment-${index}`"
            :class="['segment-item', { selected: currentRecording?.id === record.id }]"
            :aria-current="currentRecording?.id === record.id ? 'true' : undefined"
            :disabled="!isPlayable(record)"
            @click="playSegment(record)"
          >
            <span class="segment-content">
              <span class="segment-time"> <Clock3 :size="12" aria-hidden="true" />{{ timeSpan(record) }} </span>
              <span class="segment-meta">
                <i>{{ durationText(record) }}</i>
                <i>{{ formatFileSize(record.fileSize) }}</i>
                <i
                  v-if="!isPlayable(record)"
                  :class="['segment-flag', `is-${availabilityPresentation(record.availability).color}`]"
                >
                  {{ availabilityPresentation(record.availability).label }}
                </i>
              </span>
            </span>
          </button>
        </div>
      </aside>
    </div>
  </div>
</template>

<script setup lang="ts">
import { computed, ref } from "vue";
import dayjs from "dayjs";
import { CircleAlert, Clock3, LoaderCircle, Search, Videotape } from "@lucide/vue";
import ChannelSourceTree from "../../components/channel-tree/ChannelSourceTree.vue";
import type { ChannelVO } from "../../device-mgmt/api";
import { contentURL, issueRecordingAccess, listRecordingFiles, type RecordingFile } from "../api";
import { availabilityPresentation, createPlaybackRecovery, recordingErrorPresentation } from "../recordingState";

/**
 * 云端录像「按通道」视图。
 *
 * 和设备录像页长得一样（左树 + 播放器 + 段列表），但底层是两回事：
 * 设备录像靠 SIP 回放会话去设备取流，这里的每一段都是 ZLM 已经落盘的 MP4，
 * 用一次性访问凭据直出。所以播放侧**没有任何会话/通道占用概念**，
 * 切段就是换一个 src。
 *
 * 已知限制（别当 bug 修）：`gb_recording_file.channel_id` 指不到活通道的老录像
 * （设备/通道被删）不会出现在这棵树里，只能在「录像文件」视图按关键词找。
 */
const PAGE_SIZE = 100;

const selectedChannel = ref<ChannelVO | null>(null);
const segments = ref<RecordingFile[]>([]);
const total = ref(0);
const range = ref<string[]>(todayRange());
const loading = ref(false);
const queryError = ref("");

const currentRecording = ref<RecordingFile | null>(null);
const sourceUrl = ref("");
const accessLoading = ref(false);
const playerError = ref("");
const videoRef = ref<HTMLVideoElement | null>(null);

const recovery = createPlaybackRecovery();
let pendingResumeAt: number | null = null;
let queryToken = 0;
let accessToken = 0;

const selectedChannelId = computed(() => selectedChannel.value?.id ?? null);
const channelTitle = computed(() =>
  selectedChannel.value ? selectedChannel.value.name || selectedChannel.value.alias || selectedChannel.value.channelId : ""
);

const placeholderText = computed(() => {
  if (!selectedChannel.value) return "从左侧选择一路通道";
  if (accessLoading.value) return "正在申请播放权限";
  if (playerError.value) return playerError.value;
  return "从右侧选择一段录像开始播放";
});

const summary = computed(() => {
  if (!selectedChannel.value) return "请选择通道";
  if (loading.value) return "正在查询";
  if (queryError.value) return "查询失败";
  if (!segments.value.length) return "所选时段无录像";
  if (total.value > segments.value.length) return `共 ${total.value} 段，仅显示最近 ${segments.value.length} 段`;
  return `共 ${segments.value.length} 段`;
});

function todayRange(): string[] {
  return [dayjs().startOf("day").format("YYYY-MM-DDTHH:mm:ssZ"), dayjs().endOf("day").format("YYYY-MM-DDTHH:mm:ssZ")];
}

function formatDateTime(value: string | null | undefined) {
  if (!value) return "--";
  const parsed = dayjs(value);
  return parsed.isValid() ? parsed.format("YYYY-MM-DD HH:mm:ss") : value;
}

function timeSpan(record: RecordingFile) {
  const start = record.startTime ? dayjs(record.startTime) : null;
  const end = record.endTime ? dayjs(record.endTime) : null;
  if (!start?.isValid()) return "--:--:--";
  const endText = end?.isValid() ? end.format("HH:mm:ss") : "未知结束";
  return `${start.format("HH:mm:ss")} - ${endText}`;
}

function durationText(record: RecordingFile) {
  const seconds = record.timeLen != null ? Number(record.timeLen) : Number.NaN;
  if (!Number.isFinite(seconds) || seconds <= 0) return "--";
  const whole = Math.floor(seconds);
  return [Math.floor(whole / 3600), Math.floor((whole % 3600) / 60), whole % 60]
    .map(item => String(item).padStart(2, "0"))
    .join(":");
}

function formatFileSize(value: number | null | undefined) {
  if (value == null || !Number.isFinite(Number(value))) return "--";
  const bytes = Number(value);
  if (bytes >= 1024 ** 3) return `${(bytes / 1024 ** 3).toFixed(2)} GB`;
  if (bytes >= 1024 ** 2) return `${(bytes / 1024 ** 2).toFixed(1)} MB`;
  if (bytes >= 1024) return `${Math.round(bytes / 1024)} KB`;
  return `${bytes} B`;
}

function isPlayable(record: RecordingFile) {
  return availabilityPresentation(record.availability).canAccess;
}

function ignoreSelection() {
  // 树上点分组（收藏夹分组等）不改变当前通道：这里只接「点通道」。
}

async function loadSegments() {
  if (!selectedChannel.value) {
    segments.value = [];
    total.value = 0;
    loading.value = false;
    return;
  }
  const token = ++queryToken;
  loading.value = true;
  queryError.value = "";
  try {
    const response = await listRecordingFiles({
      page: 1,
      pageSize: PAGE_SIZE,
      channelId: String(selectedChannel.value.id),
      ...(range.value.length === 2 ? { start: range.value[0], end: range.value[1] } : {})
    });
    if (token !== queryToken) return;
    const rows = response.data.list ?? [];
    // 后端按 start_time DESC 返回（最近的在最前）；段列表要按时间正序，
    // 这样「播完自动接下一段」才是顺着时间往下走。
    segments.value = rows.slice().reverse();
    total.value = response.data.total ?? rows.length;
  } catch (error) {
    if (token !== queryToken) return;
    segments.value = [];
    total.value = 0;
    queryError.value = recordingErrorPresentation(error);
  } finally {
    if (token === queryToken) loading.value = false;
  }
}

function querySegments() {
  void loadSegments();
}

function resetPlayback() {
  accessToken += 1;
  currentRecording.value = null;
  sourceUrl.value = "";
  playerError.value = "";
  accessLoading.value = false;
  pendingResumeAt = null;
  recovery.reset();
}

function handleSelectChannel(channel: ChannelVO) {
  if (selectedChannel.value?.id === channel.id) return;
  selectedChannel.value = channel;
  resetPlayback();
  range.value = todayRange();
  void loadSegments();
}

async function loadAccess(resetRecovery = false) {
  const record = currentRecording.value;
  if (!record) return;
  if (resetRecovery) recovery.reset();
  const token = ++accessToken;
  accessLoading.value = true;
  playerError.value = "";
  try {
    const response = await issueRecordingAccess(record.id, "play");
    if (token === accessToken) sourceUrl.value = contentURL(record.id, response.data.capability);
  } catch (error) {
    if (token !== accessToken) return;
    sourceUrl.value = "";
    playerError.value = recordingErrorPresentation(error);
  } finally {
    if (token === accessToken) accessLoading.value = false;
  }
}

function playSegment(record: RecordingFile) {
  if (!isPlayable(record)) return;
  currentRecording.value = record;
  sourceUrl.value = "";
  playerError.value = "";
  pendingResumeAt = null;
  void loadAccess(true);
}

/** 一段播完自动接下一段（跳过不可访问的），复刻设备回放的连续观感。 */
function playNextSegment() {
  const list = segments.value;
  const currentId = currentRecording.value?.id;
  const index = currentId ? list.findIndex(item => item.id === currentId) : -1;
  for (let cursor = index + 1; cursor < list.length; cursor += 1) {
    if (isPlayable(list[cursor])) {
      playSegment(list[cursor]);
      return;
    }
  }
}

async function handleMediaError() {
  const position = videoRef.value?.currentTime ?? 0;
  const decision = recovery.next(Number.isFinite(position) ? position : 0);
  if (!decision.retry) {
    playerError.value = "播放失败，请重试";
    return;
  }
  pendingResumeAt = decision.resumeAt;
  await loadAccess(false);
}

function restorePosition() {
  if (videoRef.value && pendingResumeAt !== null) {
    videoRef.value.currentTime = pendingResumeAt;
    pendingResumeAt = null;
  }
}

/** 供宿主页顶部「刷新」按钮调用：只重拉列表，不打断正在播放的画面。 */
function refresh() {
  void loadSegments();
}

defineExpose({ refresh });
</script>

<style scoped>
.channel-browse {
  display: flex;
  flex: 1;
  min-height: 0;
  overflow: hidden;
}
.channel-browse__tree {
  display: flex;
  flex: 0 0 280px;
  flex-direction: column;
  width: 280px;
  max-width: 280px;
  min-height: 0;
  overflow: hidden;
  background: transparent;
  border-right: 1px solid var(--uvp-panel-border);
}
.channel-browse__body {
  display: grid;
  flex: 1;
  grid-template-columns: minmax(0, 1fr) 330px;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
}
.player-column {
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
}
.player-viewport {
  position: relative;
  display: grid;
  flex: 1;
  place-items: center;
  min-height: 220px;
  overflow: hidden;
  background: #000000;
}
.player-viewport video {
  display: block;
  width: 100%;
  height: 100%;
  object-fit: contain;
}
.player-placeholder {
  display: flex;
  flex-direction: column;
  gap: 12px;
  align-items: center;
  padding: 0 24px;
  font-size: 12px;

  /* 舞台底色固定深灰，不跟主题走（同 RecordingPlayerDialog 的口径） */
  color: #89939d;
  text-align: center;
}
.player-overlay {
  position: absolute;
  top: 12px;
  right: 14px;
  left: 14px;
  overflow: hidden;
  text-overflow: ellipsis;
  font:
    11px ui-monospace,
    SFMono-Regular,
    Menlo,
    monospace;
  color: rgb(239 246 255 / 86%);
  white-space: nowrap;
  text-shadow: 0 1px 3px #000000;
}
.player-caption {
  display: flex;
  flex: none;
  gap: 10px;
  align-items: center;
  justify-content: space-between;
  min-height: 52px;
  padding: 8px 12px;
  background: var(--uvp-panel-bg);
  border-top: 1px solid var(--uvp-panel-border);
}
.player-caption__text {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}
.player-caption__text strong {
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 12px;
  white-space: nowrap;
}
.player-caption__text small {
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 10px;
  color: var(--uvp-text-tertiary);
  white-space: nowrap;
}
.player-caption__error {
  color: var(--uvp-danger) !important;
}
.segment-panel {
  display: flex;
  flex-direction: column;
  min-height: 0;
  background: var(--uvp-list-panel-bg);
  border-left: 1px solid var(--uvp-list-panel-border);
}
.segment-header {
  display: flex;
  flex: none;
  align-items: center;
  justify-content: space-between;
  min-height: 52px;
  padding: 8px 10px 8px 12px;
  background: var(--uvp-list-toolbar-bg);
  border-bottom: 1px solid var(--uvp-list-panel-border);
}
.segment-header div {
  display: flex;
  flex-direction: column;
  gap: 2px;
  min-width: 0;
}
.segment-header strong {
  font-size: 13px;
}
.segment-header span {
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 10px;
  color: var(--uvp-text-tertiary);
  white-space: nowrap;
}
.segment-query {
  display: flex;
  flex: none;
  flex-direction: column;
  gap: 6px;
  padding: 8px 10px;
  background: var(--uvp-list-toolbar-bg);
  border-bottom: 1px solid var(--uvp-list-panel-border);
}

/* ⛔ a-range-picker 的根元素拿不到 scoped 属性，样式必须 :deep() */
.segment-query :deep(.time-picker) {
  box-sizing: border-box;
  width: 100%;
  background: var(--uvp-search-control-bg) !important;
  border: 1px solid var(--uvp-search-secondary-btn-border) !important;
  border-radius: 10px !important;
  box-shadow: var(--uvp-search-control-shadow) !important;
}

/* 几何（高/字/圆角/配色）一律交给 uvp-buttons.scss 的 button.uvp-btn-primary，
   这里只声明「占满面板宽度」这一条布局。⛔ 别再往这里加 height / background。 */
.query-submit {
  width: 100%;
}
.segment-hint {
  display: flex;
  flex: 1;
  gap: 6px;
  align-items: center;
  justify-content: center;
  padding: 24px 16px;
  font-size: 11px;
  color: var(--uvp-text-tertiary);
  text-align: center;
}
.segment-hint--error {
  color: var(--uvp-danger);
}
.segment-list {
  flex: 1;
  min-height: 0;
  padding: 4px;
  overflow-y: auto;
}
.segment-item {
  position: relative;
  display: flex;
  align-items: center;
  width: 100%;
  min-height: 62px;
  padding: 9px 11px;
  color: var(--uvp-text-primary);
  text-align: left;
  cursor: pointer;
  background: var(--uvp-table-row-bg);
  border: 1px solid transparent;
  border-bottom-color: var(--uvp-list-panel-border);
  border-radius: 5px;
  transition:
    background-color 170ms ease,
    border-color 170ms ease;
}
.segment-item:hover {
  background: var(--uvp-table-row-hover-bg);
}
.segment-item:focus-visible {
  outline: 2px solid var(--uvp-brand);
  outline-offset: -2px;
}
.segment-item.selected {
  z-index: 1;
  background: var(--uvp-table-row-checked-bg);
  border-color: var(--uvp-brand);
}

/* 段卡片刻意保留原生 button（同设备录像页）：它是内容卡片而非按钮控件，
   禁用态要自己兜。 */
.segment-item:disabled {
  cursor: not-allowed;
  opacity: 0.55;
}
.segment-content {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 4px;
  min-width: 0;
}
.segment-time {
  display: flex;
  gap: 4px;
  align-items: center;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 11px;
  color: var(--uvp-text-secondary);
}
.segment-meta {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
}
.segment-meta i {
  font-size: 10px;
  font-style: normal;
  color: var(--uvp-text-tertiary);
}
.segment-flag.is-green {
  color: var(--uvp-success);
}
.segment-flag.is-orange {
  color: var(--uvp-warning);
}
.segment-flag.is-red {
  color: var(--uvp-danger);
}
.segment-flag.is-gray {
  color: var(--uvp-text-tertiary);
}

@media (width <= 1100px) {
  .channel-browse__body {
    grid-template-columns: minmax(0, 1fr) 300px;
  }
}

@media (width <= 900px) {
  .channel-browse__tree {
    flex: 0 0 240px;
    width: 240px;
    max-width: 240px;
  }
  .channel-browse__body {
    grid-template-rows: minmax(0, 1fr) minmax(0, 1fr);
    grid-template-columns: minmax(0, 1fr);
  }
  .segment-panel {
    border-top: 1px solid var(--uvp-list-panel-border);
    border-left: 0;
  }
}
</style>
