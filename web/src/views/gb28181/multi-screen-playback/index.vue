<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from "vue";
import {
  AlertTriangle,
  CircleStop,
  Maximize2,
  Minimize2,
  Play,
  RefreshCw,
  Repeat2,
  SlidersHorizontal,
  Square,
  Star,
  X
} from "lucide-vue-next";
import { reportPlaybackClientEvent, startPlay, type PlaybackClientFact, type PlayResult } from "@/api/gb28181";
import { startPullProxyStream } from "@/api/gb28181-zlm-pull-proxy";
import { Message } from "@arco-design/web-vue";
import { usePlaybackConsoleStore } from "@/store/modules/playback-console";
import { useRouteConfigStore } from "@/store/modules/route-config";
import { hasPermission } from "@/hooks/usePermission";
import PlayWindow from "../components/PlayWindow.vue";
import BasicPtzPanel from "./BasicPtzPanel.vue";
import ChannelSourceTree from "../components/channel-tree/ChannelSourceTree.vue";
import IngressSourceList from "./IngressSourceList.vue";
import UnplayedCover from "./UnplayedCover.vue";
import { listChannels, type ChannelVO } from "../device-mgmt/api";
import { resolvePlaybackSource, selectPlaybackSource, type PlaybackSource, type PlaybackURLSet } from "../playbackProtocol";
import { ingressStreamKey, pullProxyToSource, type IngressStreamSource } from "./ingressSourceState";

type LayoutSize = 1 | 4 | 6 | 8 | 9 | 16;
type SlotStatus = "idle" | "requesting" | "playing" | "error" | "offline";
type PtzDirection = "上" | "右上" | "右" | "右下" | "下" | "左下" | "左" | "左上";

interface PlaybackSlot {
  index: number;
  channel: ChannelVO | null;
  /**
   * 推拉流（拉流代理 / 推流接入）。
   *
   * 与 `channel` 互斥：一格要么是国标通道（走点播、有会话），要么是一路接入流
   * （地址现成、没有会话）。⛔ 不要用一个联合类型塞进 `channel` —— 文件里几十处
   * `slot.channel.xxx` 都假定它是设备通道，混进去会让每处都得判类型。
   */
  stream: IngressStreamSource | null;
  status: SlotStatus;
  result: PlayResult | null;
  source: PlaybackSource | null;
  error: string;
  token: number;
}

interface FavoriteChannelGroup {
  id: number;
  name: string;
  channels: ChannelVO[];
}

const layout = ref<LayoutSize>(4);
const focusedIndex = ref<number | null>(null);
const playbackConsole = usePlaybackConsoleStore();
const routeConfig = useRouteConfigStore();
const canViewDevices = computed(() => hasPermission("gb28181:device:view"));
const canStartPlayback = computed(() => hasPermission("gb28181:play:start"));
/**
 * 能不能看到「推拉流」页签。
 *
 * 推拉流的列表接口按菜单授权（`/media/ingress`），没有独立的功能权限码，
 * 所以这里和接入工作台用同一判据：当前账号的菜单树里有接入管理。
 */
const canUseIngressStreams = computed(() =>
  routeConfig.routeList.some((item: { path?: string }) => item.path === "/media/ingress")
);
const canManageFavorites = computed(() => hasPermission("gb28181:channel-favorite:manage"));
const canRenderPtz = computed(() => hasPermission("gb28181:ptz:view") || hasPermission("gb28181:ptz:control"));
const monitorAreaRef = ref<HTMLElement | null>(null);
const isFullscreen = ref(false);
const pollingVisible = ref(false);
type SourceView = "devices" | "administrative" | "department" | "business" | "favorites";
const sourceView = ref<SourceView>();
const sourceTreeRef = ref<{ openFavoriteDialogForChannels?: (channels: ChannelVO[]) => void } | null>(null);
/** 推拉流列表的刷新入口：树组件的刷新按钮在流视图下转发到这里。 */
const ingressSourceRef = ref<{
  refresh?: () => void;
  toggleFilters?: () => void;
  playableStreams?: () => IngressStreamSource[];
} | null>(null);
/** 左侧树当前停在「推拉流」页签 —— 「播放全部」的语义随它变。 */
const streamsTabActive = ref(false);
/** 流列表回传的统计/筛选状态 —— 画在树的标题行里，跟其它页签同一位置。 */
const streamStats = ref({ online: 0, offline: 0, hasFilters: false, filtersOpen: false });
const pollingDraft = reactive({ enabled: false, intervalSeconds: 30, skipOffline: true });
const pollingSettings = reactive({ enabled: false, intervalSeconds: 30, skipOffline: true });
const pollingChannels = ref<ChannelVO[]>([]);
const pollingCursor = ref(0);
const pollingSaving = ref(false);
const pollingError = ref("");
const pollingRemainingSeconds = ref(0);
const playAllLoading = ref(false);
const ptzMotion = ref<{ channelId: number; direction: PtzDirection } | null>(null);
let pollingTimer: ReturnType<typeof setInterval> | null = null;
let pollingCountdownTimer: ReturnType<typeof setInterval> | null = null;
let pollingNextCycleAt = 0;
let pollingCycleRunning = false;
let playAllToken = 0;

function createSlot(index: number): PlaybackSlot {
  return { index, channel: null, stream: null, status: "idle", result: null, source: null, error: "", token: 0 };
}

const slots = reactive<PlaybackSlot[]>(Array.from({ length: 16 }, (_, index) => createSlot(index)));
const visibleSlots = computed(() => slots.slice(0, layout.value));
const usedChannelIds = computed(() => slots.flatMap(slot => (slot.channel ? [slot.channel.id] : [])));
/** 已在屏的推拉流（`节点:app:stream`）—— 同名流在不同节点是两路，键必须带节点。 */
const usedStreamKeys = computed(() => slots.flatMap(slot => (slot.stream ? [ingressStreamKey(slot.stream)] : [])));
const focusedSlot = computed(() => (focusedIndex.value == null ? null : slots[focusedIndex.value] || null));
const hasPlayingSlots = computed(() =>
  slots.some(
    slot =>
      slotOccupied(slot) &&
      (slot.status === "playing" || slot.status === "requesting" || slot.status === "error" || slot.status === "offline")
  )
);

/** 一格是不是已经装了东西（通道或推拉流）。 */
function slotOccupied(slot: PlaybackSlot) {
  return Boolean(slot.channel || slot.stream);
}

function slotTitle(slot: PlaybackSlot) {
  if (slot.channel) return slot.channel.name || slot.channel.alias || slot.channel.channelId;
  return slot.stream ? slot.stream.name || slot.stream.stream : "";
}

/** 标题下面那行标识：通道是「设备/通道」，推拉流是「app/stream」。 */
function slotSubtitle(slot: PlaybackSlot) {
  if (slot.channel) return `${slot.channel.deviceId} / ${slot.channel.channelId}`;
  return slot.stream ? `${slot.stream.app}/${slot.stream.stream}` : "";
}

function slotNodeName(slot: PlaybackSlot) {
  return slot.result?.node?.name || slot.stream?.nodeName || "";
}

/**
 * 这路流有没有声音。
 *
 * ⛔ 推拉流的 `enableAudio` 是**流级**开关：关掉时 ZLM 在 on_publish 后直接丢弃
 *    音频轨，所有观看者都没有声音。它和通道的 `audioEnabled` 语义一致，都交给播放器
 *    决定建不建音频链路。
 */
function slotAudioEnabled(slot: PlaybackSlot) {
  if (slot.channel) return slot.channel.audioEnabled === true;
  return slot.stream?.enableAudio === true;
}

/** 有没有浏览器能用的播放地址（节点端口没探测到时是空对象）。 */
function hasPlaybackURL(urls: Record<string, string | null> | null | undefined) {
  const value = urls || {};
  return Boolean(value.wsFlv || value.wssFlv || value.httpFlv || value.httpsFlv || value.hls || value.httpsHls);
}
const pollingProgressDegrees = computed(() => {
  if (!pollingSettings.intervalSeconds) return 0;
  return Math.round(Math.min(1, pollingRemainingSeconds.value / pollingSettings.intervalSeconds) * 360);
});
const ptzDirectionByAction: Record<string, PtzDirection> = {
  left_up: "左上",
  up: "上",
  right_up: "右上",
  left: "左",
  right: "右",
  left_down: "左下",
  down: "下",
  right_down: "右下"
};

const layoutOptions: Array<{ value: LayoutSize; label: string; cells: number }> = [
  { value: 1, label: "一分屏", cells: 1 },
  { value: 4, label: "四分屏", cells: 4 },
  { value: 6, label: "六分屏", cells: 6 },
  { value: 8, label: "八分屏", cells: 8 },
  { value: 9, label: "九分屏", cells: 9 },
  { value: 16, label: "十六分屏", cells: 16 }
];

function slotGridClass() {
  return `slot-grid layout-${layout.value}`;
}

function channelIsUsed(channel: ChannelVO) {
  return slots.some(slot => slot.channel?.id === channel.id);
}

function resetSlot(slot: PlaybackSlot) {
  slot.token += 1;
  slot.channel = null;
  slot.stream = null;
  slot.status = "idle";
  slot.result = null;
  slot.source = null;
  slot.error = "";
}

async function playSlot(target: PlaybackSlot, silentRequestError = false) {
  if (target.stream) return playStreamSlot(target);
  if (!canStartPlayback.value || !target.channel) return false;
  const channel = target.channel;
  const token = target.token + 1;
  target.token = token;
  target.status = "requesting";
  target.result = null;
  target.source = null;
  target.error = "";
  try {
    const response = silentRequestError
      ? await startPlay(channel.deviceId, channel.channelId, { silent: true })
      : await startPlay(channel.deviceId, channel.channelId);
    if (!canStartPlayback.value || target.token !== token || target.channel?.id !== channel.id) return false;
    if (response.code !== 0 || !response.data) throw new Error(response.message || "点播失败");
    target.result = response.data;
    target.source = resolvePlaybackSource(response.data, window.location.protocol === "https:");
    target.status = target.source ? "playing" : "error";
    target.error = target.source ? "" : "后端没有返回浏览器可用的播放地址";
    return Boolean(target.source);
  } catch (error: any) {
    if (target.token !== token || target.channel?.id !== channel.id) return false;
    target.status = "error";
    // 优先用后端 message：点播失败的真实原因（对端状态码 + reason，例如
    // "对端拒绝点播: 400 none rtp data receive on udp://…"）只在这里，
    // axios 自带的 "Request failed with status code 400" 没有任何排查价值。
    target.error = error?.response?.data?.message || error?.message || "点播失败，请重试";
    return false;
  }
}

/**
 * 播一路推拉流。
 *
 * 和通道的区别：**没有点播会话**，地址由列表接口直接给（`playbackUrls`），
 * 播放只是拿地址去握手。所以这里既不产生 `result`，也不上报客户端播放事实。
 *
 * 两类流的前置条件不一样：
 * - 拉流代理可以「拉起」：ZLM 上没在跑就调 start，接口返回的运行态直接用来播放；
 * - 推流接入只能「等」：对方不推就没有流，拉起是做不到的，只能提示。
 */
async function playStreamSlot(target: PlaybackSlot): Promise<boolean> {
  const stream = target.stream;
  if (!stream) return false;
  const token = target.token + 1;
  target.token = token;
  target.status = "requesting";
  target.result = null;
  target.source = null;
  target.error = "";

  const stillSame = () => target.token === token && target.stream?.id === stream.id && target.stream?.kind === stream.kind;

  try {
    let current = stream;

    if (current.kind === "pull") {
      if (!current.enabled) throw new Error("代理已停用，启用后才能播放");
      // ⛔ 只在「确实没在跑」时拉起：start 会重建代理，正在看的人会被全部踢掉。
      if (!current.present || !current.online) {
        const response = await startPullProxyStream(current.id);
        if (!stillSame()) return false;
        if (response.code !== 0 || !response.data) throw new Error(response.message || "拉起代理失败");
        current = pullProxyToSource(response.data);
        target.stream = current;
        // 后端已经等过首帧（最多几秒）；还没出流就开播放器，握手必然失败，
        // 用户看到的是 websocketError，比一句「还没就绪」更难懂。
        if (!current.online) throw new Error("拉流还没就绪，稍等一下再点播放");
      }
    } else if (!current.online) {
      target.status = "offline";
      target.error = "对方还没有推流，等它推上来后再点一次";
      return false;
    }

    if (!hasPlaybackURL(current.playbackUrls)) {
      throw new Error("节点端口没探测到，拼不出播放地址；先检查节点配置");
    }

    const source = selectPlaybackSource(current.playbackUrls as PlaybackURLSet, undefined, window.location.protocol === "https:");
    if (!stillSame()) return false;
    if (!source) throw new Error("这路流没有浏览器可用的播放地址");
    target.source = source;
    target.status = "playing";
    return true;
  } catch (error: any) {
    if (!stillSame()) return false;
    target.status = "error";
    target.error = error?.response?.data?.message || error?.message || "播放失败，请重试";
    return false;
  }
}

async function assignStream(stream: IngressStreamSource) {
  if (!canUseIngressStreams.value) return;
  playAllToken += 1;
  if (pollingSettings.enabled) stopPolling();
  if (usedStreamKeys.value.includes(ingressStreamKey(stream))) {
    Message.warning(`${stream.name || stream.stream} 已在分屏中`);
    return;
  }
  const target =
    visibleSlots.value.find(slot => !slotOccupied(slot)) ||
    (focusedSlot.value && slotOccupied(focusedSlot.value) && focusedSlot.value.index < layout.value ? focusedSlot.value : null);
  if (!target) {
    Message.warning("当前布局已满，请先聚焦一个格子再替换");
    return;
  }
  target.channel = null;
  target.stream = stream;
  focusedIndex.value = target.index;
  await playSlot(target);
}

async function assignChannel(channel: ChannelVO) {
  if (!canStartPlayback.value) return;
  playAllToken += 1;
  if (pollingSettings.enabled) stopPolling();
  if (channelIsUsed(channel)) {
    Message.warning(`${channel.name || channel.channelId} 已在分屏中`);
    return;
  }
  if (channel.status !== 1) {
    Message.warning("离线通道不能开始实时播放");
    return;
  }
  const target =
    visibleSlots.value.find(slot => !slotOccupied(slot)) ||
    (focusedSlot.value && slotOccupied(focusedSlot.value) && focusedSlot.value.index < layout.value ? focusedSlot.value : null);
  if (!target) {
    Message.warning("当前布局已满，请先聚焦一个格子再替换");
    return;
  }
  target.stream = null;
  target.channel = channel;
  focusedIndex.value = target.index;
  await playSlot(target);
}

function removeSlot(slot: PlaybackSlot) {
  resetSlot(slot);
  if (focusedIndex.value === slot.index) focusedIndex.value = null;
}

async function retrySlot(slot: PlaybackSlot) {
  if (slot.stream) {
    if (!canUseIngressStreams.value) return;
    await playSlot(slot);
    return;
  }
  if (!canStartPlayback.value || !slot.channel) return;
  await playSlot(slot);
}

function focusSlot(slot: PlaybackSlot) {
  focusedIndex.value = slot.index;
}

function handlePtzActionChange(value: { channelId: number; action: string } | null) {
  const direction = value ? ptzDirectionByAction[value.action] : null;
  ptzMotion.value = value && direction ? { channelId: value.channelId, direction } : null;
}

function openConsole(slot: PlaybackSlot) {
  if (!canStartPlayback.value || !slot.channel) return;
  focusSlot(slot);
  playbackConsole.open(slot.channel);
}

function setLayout(value: LayoutSize) {
  layout.value = value;
  if (focusedIndex.value != null && focusedIndex.value >= value) focusedIndex.value = null;
  if (pollingSettings.enabled) {
    pollingCursor.value = 0;
    void runPollingCycle();
    schedulePolling();
  }
}

function stopAll() {
  const hadChannels = slots.some(slot => slotOccupied(slot));
  playAllToken += 1;
  stopPolling();
  slots.forEach(resetSlot);
  focusedIndex.value = null;
  playbackConsole.close();
  Message.info(hadChannels ? "已停止并清空全部画面" : "当前没有可停止的画面");
}

async function playAll() {
  if (playAllLoading.value) return;
  // 站在「推拉流」页签上时，用户要铺满墙的是流，不是国标通道
  if (streamsTabActive.value) {
    await playAllStreams();
    return;
  }
  if (!canStartPlayback.value || !canViewDevices.value) return;
  const token = playAllToken + 1;
  playAllToken = token;
  stopPolling();
  playAllLoading.value = true;
  try {
    const channels = await loadPlaybackChannels(true);
    if (token !== playAllToken) return;
    slots.forEach(resetSlot);
    focusedIndex.value = null;
    const batch = channels.slice(0, layout.value);
    if (!batch.length) {
      Message.info("当前没有在线通道");
      return;
    }
    await Promise.all(
      batch.map((channel, index) => {
        const slot = slots[index];
        slot.channel = channel;
        return playSlot(slot);
      })
    );
  } catch (reason: any) {
    if (token === playAllToken) Message.error(reason?.message || "加载在线通道失败");
  } finally {
    playAllLoading.value = false;
  }
}

/**
 * 把列表里可播的流按顺序铺满当前布局。
 *
 * 拉流代理报「离线」只代表此刻没在拉，点播能把它拉起来，所以照样铺；
 * 推流接入没在推就是真没有，列表那边已经筛掉了。拉不起来的流自己会落到错误格子里。
 */
async function playAllStreams() {
  if (!canUseIngressStreams.value) return;
  const token = playAllToken + 1;
  playAllToken = token;
  stopPolling();
  playAllLoading.value = true;
  try {
    const streams = ingressSourceRef.value?.playableStreams?.() ?? [];
    if (token !== playAllToken) return;
    slots.forEach(resetSlot);
    focusedIndex.value = null;
    const batch = streams.slice(0, layout.value);
    if (!batch.length) {
      Message.info("当前列表里没有可播放的推拉流");
      return;
    }
    await Promise.all(
      batch.map((stream, index) => {
        const slot = slots[index];
        slot.channel = null;
        slot.stream = stream;
        return playSlot(slot);
      })
    );
  } finally {
    playAllLoading.value = false;
  }
}

async function openFavorites() {
  if (!canManageFavorites.value) return;
  const channels = slots.flatMap(slot => (slot.channel ? [slot.channel] : []));
  if (!channels.length) {
    Message.info("请先播放至少一路通道，再收藏当前播放通道");
    return;
  }
  sourceTreeRef.value?.openFavoriteDialogForChannels?.(channels);
}

function handleFavoriteSaved(groupName: string, addedCount: number, skippedCount: number) {
  if (skippedCount && addedCount) {
    Message.success(`已将 ${addedCount} 个通道加入收藏组“${groupName}”，${skippedCount} 个通道已在组内`);
    return;
  }
  if (skippedCount) {
    Message.info(`收藏组“${groupName}”已包含当前通道，无需重复收藏`);
    return;
  }
  Message.success(`已将 ${addedCount} 个通道加入收藏组“${groupName}”`);
}

async function playFavoriteGroup(group: FavoriteChannelGroup) {
  if (!canManageFavorites.value || !canStartPlayback.value || playAllLoading.value) return;
  const token = playAllToken + 1;
  playAllToken = token;
  stopPolling();
  playAllLoading.value = true;
  try {
    const channels = group.channels || [];
    if (token !== playAllToken) return;
    slots.forEach(resetSlot);
    focusedIndex.value = null;
    const batch = channels.slice(0, layout.value);
    if (!batch.length) {
      Message.info(`收藏组“${group.name}”暂无在线通道`);
      return;
    }
    await Promise.all(
      batch.map((channel, index) => {
        const slot = slots[index];
        slot.channel = channel;
        return playSlot(slot);
      })
    );
    Message.success(`已播放收藏组“${group.name}”的 ${batch.length} 路通道`);
  } catch (reason: any) {
    if (token === playAllToken) Message.error(reason?.message || "加载收藏组通道失败");
  } finally {
    playAllLoading.value = false;
  }
}

async function toggleFullscreen() {
  try {
    if (document.fullscreenElement) {
      await document.exitFullscreen();
    } else if (monitorAreaRef.value?.requestFullscreen) {
      await monitorAreaRef.value.requestFullscreen();
    } else {
      Message.warning("当前浏览器不支持全屏显示");
    }
  } catch {
    Message.error("浏览器未允许进入全屏");
  } finally {
    syncFullscreenState();
  }
}

function syncFullscreenState() {
  isFullscreen.value = document.fullscreenElement === monitorAreaRef.value;
}

function openPollingSettings() {
  if (!canStartPlayback.value || !canViewDevices.value) return;
  pollingDraft.enabled = pollingSettings.enabled;
  pollingDraft.intervalSeconds = pollingSettings.intervalSeconds;
  pollingDraft.skipOffline = pollingSettings.skipOffline;
  pollingError.value = "";
  pollingVisible.value = true;
}

function stopPolling() {
  if (pollingTimer) clearInterval(pollingTimer);
  if (pollingCountdownTimer) clearInterval(pollingCountdownTimer);
  pollingTimer = null;
  pollingCountdownTimer = null;
  pollingNextCycleAt = 0;
  pollingRemainingSeconds.value = 0;
  pollingSettings.enabled = false;
}

watch([canStartPlayback, canViewDevices], ([canPlay, canView]) => {
  if (!canPlay || !canView) stopPolling();
});

function togglePolling() {
  if (!canStartPlayback.value || !canViewDevices.value) return;
  if (!pollingSettings.enabled) {
    openPollingSettings();
    return;
  }
  stopPolling();
  pollingVisible.value = false;
  Message.info("轮询已停止");
}

function resetPollingCountdown() {
  pollingNextCycleAt = Date.now() + pollingSettings.intervalSeconds * 1000;
  pollingRemainingSeconds.value = pollingSettings.intervalSeconds;
}

function updatePollingCountdown() {
  pollingRemainingSeconds.value = Math.max(0, Math.ceil((pollingNextCycleAt - Date.now()) / 1000));
}

function schedulePolling() {
  if (pollingTimer) clearInterval(pollingTimer);
  if (pollingCountdownTimer) clearInterval(pollingCountdownTimer);
  pollingTimer = null;
  pollingCountdownTimer = null;
  if (!pollingSettings.enabled) return;
  resetPollingCountdown();
  pollingTimer = setInterval(() => {
    resetPollingCountdown();
    void runPollingCycle();
  }, pollingSettings.intervalSeconds * 1000);
  pollingCountdownTimer = setInterval(updatePollingCountdown, 1000);
}

function channelPage(response: any) {
  if (response?.code !== 0) throw new Error(response?.message || "加载轮询通道失败");
  return response.data;
}

async function loadPlaybackChannels(onlineOnly: boolean) {
  if (!canViewDevices.value) return [];
  const params = { status: onlineOnly ? ("online" as const) : undefined, page: 1, pageSize: 200 };
  const firstPage = channelPage(await listChannels(params));
  const channels = [...(firstPage?.list || [])] as ChannelVO[];
  const pageCount = Math.ceil((firstPage?.total || channels.length) / params.pageSize);
  if (pageCount > 1) {
    const responses = await Promise.all(
      Array.from({ length: pageCount - 1 }, (_, index) => listChannels({ ...params, page: index + 2 }))
    );
    responses.forEach(response => channels.push(...(channelPage(response)?.list || [])));
  }
  return channels;
}

async function runPollingCycle() {
  if (
    !canStartPlayback.value ||
    !canViewDevices.value ||
    !pollingSettings.enabled ||
    pollingCycleRunning ||
    !pollingChannels.value.length
  )
    return;
  pollingCycleRunning = true;
  try {
    const channelCount = pollingChannels.value.length;
    const cycleStart = pollingCursor.value;
    let attemptedCount = 0;
    let failedSlots = slots.slice(0, Math.min(layout.value, channelCount));
    slots.forEach(resetSlot);
    focusedIndex.value = null;
    while (pollingSettings.enabled && failedSlots.length && attemptedCount < channelCount) {
      const attemptSlots = failedSlots.slice(0, channelCount - attemptedCount);
      const results = await Promise.all(
        attemptSlots.map(slot => {
          const channel = pollingChannels.value[(cycleStart + attemptedCount) % channelCount];
          attemptedCount += 1;
          slot.channel = channel;
          if (channel.status !== 1) {
            slot.status = "offline";
            return false;
          }
          return playSlot(slot, true);
        })
      );
      const failedChannels = attemptSlots.flatMap((slot, index) => (!results[index] && slot.channel ? [slot.channel] : []));
      if (failedChannels.length) {
        const names = failedChannels.map(channel => `“${channel.name || channel.channelId}”`).join("、");
        const hasNextChannel = attemptedCount < channelCount;
        const skippedLabel = failedChannels.length > 1 ? "这些通道" : "该通道";
        Message.warning(
          hasNextChannel
            ? `${names}点播失败，已跳过${skippedLabel}，继续点播下一个通道`
            : `${names}点播失败，本轮已无其他候选通道`
        );
      }
      failedSlots = attemptSlots.filter((_slot, index) => !results[index]);
    }
    pollingCursor.value = (cycleStart + attemptedCount) % channelCount;
  } finally {
    pollingCycleRunning = false;
  }
}

async function savePollingSettings() {
  if (!canStartPlayback.value || !canViewDevices.value) return;
  pollingError.value = "";
  const intervalSeconds = Math.min(3600, Math.max(5, Number(pollingDraft.intervalSeconds) || 30));
  pollingSettings.intervalSeconds = intervalSeconds;
  pollingSettings.skipOffline = pollingDraft.skipOffline;
  if (!pollingDraft.enabled) {
    stopPolling();
    pollingVisible.value = false;
    Message.success(`轮询设置已保存，间隔 ${intervalSeconds} 秒`);
    return;
  }
  pollingSaving.value = true;
  try {
    const channels = await loadPlaybackChannels(pollingDraft.skipOffline);
    if (!channels.length) throw new Error("当前没有可轮询的通道");
    pollingChannels.value = channels;
    pollingCursor.value = 0;
    pollingSettings.enabled = true;
    await runPollingCycle();
    schedulePolling();
    pollingVisible.value = false;
    Message.success(`轮询已启动，共 ${channels.length} 路通道`);
  } catch (reason: any) {
    stopPolling();
    pollingError.value = reason?.message || "启动轮询失败";
  } finally {
    pollingSaving.value = false;
  }
}

function statusLabel(slot: PlaybackSlot) {
  return {
    idle: "空闲",
    requesting: "建立中",
    playing: "播放中",
    error: "播放失败",
    offline: "流已离线"
  }[slot.status];
}

function statusTone(slot: PlaybackSlot) {
  return {
    idle: "idle",
    requesting: "loading",
    playing: "playing",
    error: "error",
    offline: "offline"
  }[slot.status];
}

function onPlayerError(slot: PlaybackSlot, message: string) {
  if (!slotOccupied(slot)) return;
  slot.status = "error";
  slot.error = message || "播放器拉流失败";
}

/** 树组件在「推拉流」页签下点了刷新 —— 转给流列表（它的在线状态是实时查的）。 */
function refreshStreams() {
  ingressSourceRef.value?.refresh?.();
}

function toggleStreamFilters() {
  ingressSourceRef.value?.toggleFilters?.();
}

function reportClientPlaybackFact(slot: PlaybackSlot, fact: PlaybackClientFact) {
  const result = slot.result;
  if (!result?.lifecycleId || !result.clientFeedbackToken) return;
  void reportPlaybackClientEvent(result.lifecycleId, result.clientFeedbackToken, fact).catch(() => undefined);
}

onMounted(() => document.addEventListener("fullscreenchange", syncFullscreenState));
onBeforeUnmount(() => {
  playAllToken += 1;
  stopPolling();
  document.removeEventListener("fullscreenchange", syncFullscreenState);
  slots.forEach(slot => {
    slot.token += 1;
  });
});
</script>

<template>
  <div class="snow-fill gb28181-page multi-screen-page">
    <section class="source-panel" aria-label="设备树和云台控制">
      <ChannelSourceTree
        ref="sourceTreeRef"
        v-model:view="sourceView"
        :used-channel-ids="usedChannelIds"
        :show-streams="canUseIngressStreams"
        :streams-stats="streamStats"
        @update:streams-active="streamsTabActive = $event"
        @select="assignChannel"
        @select-group="playFavoriteGroup"
        @favorite-saved="handleFavoriteSaved"
        @refresh-streams="refreshStreams"
        @toggle-stream-filters="toggleStreamFilters"
      >
        <template #streams>
          <IngressSourceList
            ref="ingressSourceRef"
            :used-stream-keys="usedStreamKeys"
            @select="assignStream"
            @stats="streamStats = $event"
          />
        </template>
      </ChannelSourceTree>
      <BasicPtzPanel v-if="canRenderPtz" :channel="focusedSlot?.channel || null" @action-change="handlePtzActionChange" />
    </section>

    <main ref="monitorAreaRef" class="monitor-area" :class="{ fullscreen: isFullscreen }">
      <!-- 全屏时操作栏默认滑出屏幕外，靠这条顶部感应带把鼠标「接」回来 -->
      <div v-if="isFullscreen" class="toolbar-reveal-zone" aria-hidden="true" />
      <div class="monitor-toolbar">
        <div class="layout-switcher" role="group" aria-label="选择分屏布局">
          <button
            v-for="option in layoutOptions"
            :key="option.value"
            type="button"
            :data-test="`layout-${option.value}`"
            :class="{ active: layout === option.value }"
            :aria-label="option.label"
            :aria-pressed="layout === option.value"
            :title="option.label"
            @click="setLayout(option.value)"
          >
            <span class="layout-glyph" :class="`glyph-${option.value}`" aria-hidden="true"
              ><i v-for="cell in option.cells" :key="cell"
            /></span>
          </button>
        </div>
        <span class="toolbar-divider" aria-hidden="true" />
        <div class="playback-actions" role="group" aria-label="批量播放控制">
          <button
            :disabled="!canManageFavorites"
            type="button"
            data-test="my-favorites"
            aria-label="收藏当前播放通道"
            title="收藏当前播放通道"
            @click="openFavorites"
          >
            <Star :size="17" aria-hidden="true" />
          </button>
          <button
            type="button"
            data-test="play-all"
            :disabled="playAllLoading || pollingSaving"
            :aria-label="playAllLoading ? '正在播放全部' : '播放全部'"
            :title="playAllLoading ? '正在加载可播放画面' : streamsTabActive ? '播放全部推拉流' : '播放全部'"
            @click="playAll"
          >
            <RefreshCw v-if="playAllLoading" :size="17" class="spin" aria-hidden="true" /><Play
              v-else
              :size="17"
              aria-hidden="true"
            />
          </button>
          <button
            type="button"
            data-test="stop-all"
            :disabled="!hasPlayingSlots"
            aria-label="停止全部"
            title="停止全部"
            @click="stopAll"
          >
            <CircleStop :size="17" aria-hidden="true" />
          </button>
          <button
            type="button"
            data-test="fullscreen"
            :aria-label="isFullscreen ? '退出全屏' : '视频墙全屏'"
            :title="isFullscreen ? '退出全屏' : '视频墙全屏'"
            @click="toggleFullscreen"
          >
            <Minimize2 v-if="isFullscreen" :size="17" aria-hidden="true" /><Maximize2 v-else :size="17" aria-hidden="true" />
          </button>
          <button
            type="button"
            class="polling-control"
            data-test="polling-settings"
            :class="{ active: pollingSettings.enabled, counting: pollingRemainingSeconds > 0 }"
            :aria-label="
              pollingSettings.enabled
                ? pollingRemainingSeconds > 0
                  ? `停止轮询，距离下一轮还有 ${pollingRemainingSeconds} 秒`
                  : '停止轮询'
                : '轮询设置'
            "
            :title="pollingSettings.enabled ? '停止轮询' : '轮询设置'"
            @click="togglePolling"
          >
            <span
              v-if="pollingSettings.enabled && pollingRemainingSeconds > 0"
              class="polling-countdown"
              data-test="polling-countdown"
              role="timer"
              aria-live="off"
              :aria-label="`距离下一轮轮询还有 ${pollingRemainingSeconds} 秒`"
              :data-remaining-seconds="pollingRemainingSeconds"
            >
              <span class="countdown-ring" :style="{ '--polling-progress': `${pollingProgressDegrees}deg` }" aria-hidden="true"
                ><strong>{{ pollingRemainingSeconds }}</strong></span
              >
            </span>
            <RefreshCw
              v-else-if="pollingSettings.enabled"
              data-test="polling-starting"
              :size="17"
              class="spin"
              aria-hidden="true"
            />
            <Repeat2 v-else :size="17" aria-hidden="true" />
          </button>
        </div>
      </div>

      <div :class="slotGridClass()" aria-label="多屏播放格子">
        <article
          v-for="slot in visibleSlots"
          :key="slot.index"
          class="screen-slot"
          :class="{ focused: focusedIndex === slot.index, empty: !slotOccupied(slot) }"
          data-test="screen-slot"
          tabindex="0"
          @click="focusSlot(slot)"
          @keydown.enter="focusSlot(slot)"
        >
          <template v-if="slotOccupied(slot)">
            <div class="slot-topline">
              <div class="slot-title">
                <span class="status-dot" :class="statusTone(slot)" aria-hidden="true" /><span class="slot-channel-name">{{
                  slotTitle(slot)
                }}</span
                ><span class="slot-status">{{ statusLabel(slot) }}</span
                ><span v-if="slotNodeName(slot)" class="slot-node-name">节点 {{ slotNodeName(slot) }}</span>
              </div>
              <div class="slot-actions">
                <!-- 控制台只认国标通道：推拉流没有点播会话、没有云台，打开也是空壳 -->
                <button
                  v-if="slot.channel"
                  class="slot-action"
                  type="button"
                  :data-test="`slot-console-${slot.index}`"
                  aria-label="打开通道控制台"
                  title="打开通道控制台"
                  @click.stop="openConsole(slot)"
                >
                  <SlidersHorizontal :size="15" aria-hidden="true" />
                </button>
                <button
                  class="slot-action danger"
                  type="button"
                  :data-test="`slot-remove-${slot.index}`"
                  aria-label="关闭当前播放"
                  title="关闭当前播放"
                  @click.stop="removeSlot(slot)"
                >
                  <X :size="15" aria-hidden="true" />
                </button>
              </div>
            </div>
            <div class="slot-body">
              <PlayWindow
                v-if="slot.status === 'playing' && slot.source"
                :url="slot.source.url"
                :zlm-webrtc="slot.source.zlmWebrtc"
                :has-audio="slotAudioEnabled(slot)"
                @error="onPlayerError(slot, $event)"
                @first-frame="reportClientPlaybackFact(slot, $event)"
                @player-error="reportClientPlaybackFact(slot, $event)"
              />
              <div v-else-if="slot.status === 'requesting'" class="slot-state">
                <RefreshCw :size="24" class="spin" aria-hidden="true" /><strong>正在建立媒体链路</strong
                ><span>{{ slotSubtitle(slot) }}</span>
              </div>
              <div v-else-if="slot.status === 'error'" class="slot-state error-state" role="alert">
                <AlertTriangle :size="24" aria-hidden="true" /><strong>{{ slot.error }}</strong
                ><button class="uvp-refresh-text text-action" type="button" @click.stop="retrySlot(slot)">
                  <RefreshCw :size="14" aria-hidden="true" />重试
                </button>
              </div>
              <div v-else-if="slot.status === 'offline'" class="slot-state offline-state" role="status">
                <AlertTriangle :size="24" aria-hidden="true" /><strong>{{ slot.error || "通道离线" }}</strong
                ><span>{{ slotSubtitle(slot) }}</span>
              </div>
              <div v-else class="slot-state"><Square :size="24" aria-hidden="true" /><strong>画面暂不可用</strong></div>
              <div
                v-if="slot.status === 'playing' && slot.channel && ptzMotion?.channelId === slot.channel.id"
                class="ptz-direction-indicator"
                data-test="ptz-direction-indicator"
                :data-direction="ptzMotion.direction"
                role="status"
                :aria-label="`云台正在向${ptzMotion.direction}移动`"
              >
                <span class="ptz-direction-stack">
                  <span class="ptz-direction-chevron front" aria-hidden="true" />
                  <span class="ptz-direction-chevron middle" aria-hidden="true" />
                  <span class="ptz-direction-chevron back" aria-hidden="true" />
                </span>
              </div>
            </div>
          </template>
          <UnplayedCover v-else :index="slot.index" />
        </article>
      </div>
      <div v-if="pollingVisible" class="polling-backdrop" @click.self="pollingVisible = false">
        <section class="polling-settings" role="dialog" aria-modal="true" aria-labelledby="polling-title">
          <header>
            <div><Repeat2 :size="18" aria-hidden="true" /><strong id="polling-title">轮询设置</strong></div>
            <button type="button" aria-label="关闭轮询设置" title="关闭" @click="pollingVisible = false">
              <X :size="17" aria-hidden="true" />
            </button>
          </header>
          <div class="polling-form">
            <label class="checkbox-row polling-enabled-row"
              ><input v-model="pollingDraft.enabled" data-test="polling-enabled" type="checkbox" /><span>启用轮询</span></label
            >
            <label for="polling-interval">轮询间隔</label>
            <div class="interval-input">
              <input
                id="polling-interval"
                v-model.number="pollingDraft.intervalSeconds"
                data-test="polling-interval"
                type="number"
                min="5"
                max="3600"
                step="5"
              /><span>秒</span>
            </div>
            <label class="checkbox-row"
              ><input v-model="pollingDraft.skipOffline" type="checkbox" /><span>跳过离线通道</span></label
            >
            <p v-if="pollingError" class="polling-error" role="alert">{{ pollingError }}</p>
          </div>
          <footer>
            <button type="button" class="dialog-secondary" :disabled="pollingSaving" @click="pollingVisible = false">取消</button
            ><button
              type="button"
              class="dialog-primary"
              data-test="save-polling"
              :disabled="pollingSaving"
              @click="savePollingSettings"
            >
              {{ pollingSaving ? "加载中" : "保存" }}
            </button>
          </footer>
        </section>
      </div>
    </main>
  </div>
</template>

<style scoped>
@import "@/styles/zlm-tokens.css";

.multi-screen-page {
  display: grid;
  grid-template-columns: 280px minmax(0, 1fr);
  min-height: 0;
  padding: 0;
  font-family: var(--zlm-font-body);
  color: var(--zlm-text-1);
}

.monitor-toolbar,
.slot-topline,
.layout-switcher,
.playback-actions,
.slot-title,
.slot-actions,
.text-action {
  display: flex;
  align-items: center;
}

.source-panel {
  display: grid;
  grid-template-rows: minmax(0, 1fr) auto;
  row-gap: 12px;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
  border-right: 1px solid var(--zlm-border);
}

/* 底部分页条自己就是分隔线：有它就别再留 12px 空隙。
   ⛔ 推拉流的分页条在列表组件内部（`> .ingress-source > ...`），只认 `.tree-pagination`
   会漏掉它 —— 表现就是流页签下面多出一条 12px 白缝、面板比设备树矮一截。 */
.source-panel:has(> .playback-source-tree > .tree-pagination),
.source-panel:has(> .playback-source-tree .ingress-source-pagination) {
  row-gap: 0;
}
.text-action {
  gap: 5px;
  font: inherit;
  font-size: 12px;
  color: var(--zlm-brand-600);
  cursor: pointer;
  background: transparent;
  border: 0;
}

.monitor-area {
  position: relative;
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  padding: 16px;
}
.monitor-area:fullscreen {
  padding: 16px;
  background: var(--zlm-bg);
}
.monitor-toolbar {
  flex: 0 0 auto;
  gap: 10px;
  justify-content: flex-end;
  margin-bottom: 12px;
}

/* 全屏：操作栏抬起悬浮在画面上，默认收起，鼠标移到顶部（或键盘聚焦）才降下来。
   收起用 translateY(-100%) 而不是 display:none，否则没法做过渡动画。 */
.monitor-area.fullscreen .monitor-toolbar {
  position: absolute;
  top: 0;
  right: 0;
  left: 0;
  z-index: 25;
  padding: 10px 16px;
  margin-bottom: 0;
  background: var(--zlm-card);
  border-bottom: 1px solid var(--zlm-border);
  box-shadow: var(--zlm-shadow-sm);
  opacity: 0;
  transform: translateY(-100%);
  transition:
    transform 0.18s ease,
    opacity 0.18s ease;
}
.toolbar-reveal-zone {
  position: absolute;
  top: 0;
  right: 0;
  left: 0;
  z-index: 26;
  height: 8px;
}
.monitor-area.fullscreen .toolbar-reveal-zone:hover ~ .monitor-toolbar,
.monitor-area.fullscreen .monitor-toolbar:hover,
.monitor-area.fullscreen .monitor-toolbar:focus-within {
  opacity: 1;
  transform: translateY(0);
}

/* 触屏设备没有 hover，收起来就再也点不到了，直接常驻。 */
@media (hover: none) {
  .monitor-area.fullscreen .monitor-toolbar {
    position: static;
    opacity: 1;
    transform: none;
  }
}
.layout-switcher {
  gap: 4px;
}
.layout-switcher button,
.playback-actions button,
.polling-settings header button {
  display: inline-flex;
  align-items: center;
  justify-content: center;
  width: 34px;
  height: 34px;
  padding: 0;
  color: var(--zlm-text-3);
  cursor: pointer;
  background: transparent;
  border: 1px solid transparent;
  border-radius: var(--zlm-radius-sm);
}
.layout-switcher button:hover,
.playback-actions button:hover,
.polling-settings header button:hover {
  color: var(--zlm-text-1);
  background: var(--zlm-fill-2);
  border-color: var(--zlm-border);
}
.layout-switcher button:focus-visible,
.playback-actions button:focus-visible,
.polling-settings button:focus-visible,
.polling-settings input:focus-visible {
  outline: 2px solid var(--zlm-brand-500);
  outline-offset: 2px;
}
.layout-switcher button.active {
  color: var(--zlm-brand-600);
  background: var(--zlm-brand-50);
  border-color: var(--zlm-brand-100);
}
.playback-actions {
  gap: 4px;
}
.playback-actions button.active {
  color: var(--zlm-brand-600);
  background: var(--zlm-brand-50);
  border-color: var(--zlm-brand-200);
  box-shadow: inset 0 -2px 0 var(--zlm-brand-500);
}
.playback-actions button.polling-control.counting {
  flex-shrink: 0;
  width: 44px;
  padding: 0;
}
.polling-countdown {
  display: flex;
  align-items: center;
  justify-content: center;
}
.countdown-ring {
  position: relative;
  display: grid;
  flex: 0 0 26px;
  place-items: center;
  width: 26px;
  height: 26px;
  background: conic-gradient(var(--zlm-brand-500) var(--polling-progress), var(--zlm-brand-100) 0);
  border-radius: 50%;
}
.countdown-ring::before {
  position: absolute;
  inset: 3px;
  content: "";
  background: var(--zlm-brand-50);
  border-radius: 50%;
}
.countdown-ring strong {
  position: relative;
  z-index: 1;
  min-width: 2ch;
  font-size: 10px;
  font-weight: 700;
  font-variant-numeric: tabular-nums;
  line-height: 1;
  color: var(--zlm-brand-700);
  text-align: center;
}
.playback-actions button:disabled {
  color: var(--zlm-text-4);
  cursor: not-allowed;
  opacity: 0.52;
}
.playback-actions button:disabled:hover {
  background: transparent;
  border-color: transparent;
}
.toolbar-divider {
  width: 1px;
  height: 20px;
  background: var(--zlm-border);
}
.layout-glyph {
  display: grid;
  gap: 1px;
  width: 18px;
  height: 18px;
}
.layout-glyph i {
  display: block;
  min-width: 0;
  min-height: 0;
  background: currentColor;
}
.glyph-1 {
  grid-template: 1fr / 1fr;
}
.glyph-4 {
  grid-template: repeat(2, 1fr) / repeat(2, 1fr);
}
.glyph-6,
.glyph-9 {
  grid-template: repeat(3, 1fr) / repeat(3, 1fr);
}
.glyph-8,
.glyph-16 {
  grid-template: repeat(4, 1fr) / repeat(4, 1fr);
}
.glyph-6 i:first-child {
  grid-row: span 2;
  grid-column: span 2;
}
.glyph-8 i:first-child {
  grid-row: span 3;
  grid-column: span 3;
}
.slot-grid {
  display: grid;
  flex: 1 1 auto;
  gap: 1px;
  min-height: 0;
  overflow: hidden;
  background: #4b5563;
  border: 1px solid #4b5563;
  border-radius: var(--zlm-radius-md);
  box-shadow: 0 8px 24px rgb(15 23 42 / 10%);
}
.slot-grid.layout-1 {
  grid-template-rows: minmax(0, 1fr);
  grid-template-columns: minmax(0, 1fr);
}
.slot-grid.layout-4 {
  grid-template-rows: repeat(2, minmax(0, 1fr));
  grid-template-columns: repeat(2, minmax(0, 1fr));
}
.slot-grid.layout-6,
.slot-grid.layout-9 {
  grid-template-rows: repeat(3, minmax(0, 1fr));
  grid-template-columns: repeat(3, minmax(0, 1fr));
}
.slot-grid.layout-8,
.slot-grid.layout-16 {
  grid-template-rows: repeat(4, minmax(0, 1fr));
  grid-template-columns: repeat(4, minmax(0, 1fr));
}
.slot-grid.layout-6 .screen-slot:first-child {
  grid-row: span 2;
  grid-column: span 2;
}
.slot-grid.layout-8 .screen-slot:first-child {
  grid-row: span 3;
  grid-column: span 3;
}
.screen-slot {
  position: relative;
  display: flex;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
  outline: 0;
  background: #0e1014;
  border: 0;
  border-radius: 0;
}
.screen-slot::after {
  position: absolute;
  inset: 0;
  z-index: 7;
  pointer-events: none;
  content: "";
  border: 2px solid transparent;
  border-radius: var(--zlm-radius-md);
  transition:
    border-color var(--zlm-dur-fast) var(--zlm-ease-out),
    box-shadow var(--zlm-dur-fast) var(--zlm-ease-out);
}
.screen-slot:hover::after {
  border-color: rgb(148 163 184 / 38%);
}
.screen-slot:focus-visible,
.screen-slot.focused {
  z-index: 1;
}
.screen-slot:focus-visible::after,
.screen-slot.focused::after {
  border-color: var(--zlm-brand-500);
  box-shadow: inset 0 0 0 1px color-mix(in srgb, var(--zlm-brand-500) 30%, transparent);
}
.screen-slot.empty {
  min-height: 0;
  background: #090b0f;
}
.slot-topline {
  position: absolute;
  top: 0;
  right: 0;
  left: 0;
  z-index: 6;
  display: flex;
  visibility: hidden;
  gap: 8px;
  align-items: center;
  justify-content: space-between;
  min-width: 0;
  min-height: 28px;
  padding: 2px 8px;
  color: #f8fafc;
  pointer-events: none;
  background: rgb(15 23 42 / 72%);
  opacity: 0;
  backdrop-filter: blur(4px);
  transform: translateY(-6px);
  transition:
    opacity var(--zlm-dur-fast) var(--zlm-ease-out),
    transform var(--zlm-dur-fast) var(--zlm-ease-out),
    visibility var(--zlm-dur-fast) var(--zlm-ease-out);
}
.screen-slot:hover .slot-topline,
.screen-slot:focus-within .slot-topline {
  visibility: visible;
  pointer-events: auto;
  opacity: 1;
  transform: translateY(0);
}
.slot-title {
  gap: 7px;
  min-width: 0;
}
.status-dot {
  flex: 0 0 auto;
  width: 6px;
  height: 6px;
  background: #64748b;
  border-radius: 50%;
}
.status-dot.loading {
  background: #38bdf8;
}
.status-dot.playing {
  background: #22c55e;
  box-shadow: 0 0 0 3px rgb(34 197 94 / 12%);
}
.status-dot.error,
.status-dot.offline {
  background: #ef4444;
}
.slot-channel-name {
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 12px;
  font-weight: 700;
  white-space: nowrap;
}
.slot-status {
  font-size: 10px;
  color: #94a3b8;
}
.slot-node-name {
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 10px;
  color: #94a3b8;
  white-space: nowrap;
}
.slot-actions {
  flex: 0 0 auto;
  gap: 4px;
}
.slot-action {
  display: inline-grid;
  place-items: center;
  width: 28px;
  height: 28px;
  padding: 0;
  color: #94a3b8;
  cursor: pointer;
  background: transparent;
  border: 1px solid transparent;
  border-radius: 5px;
  transition:
    color var(--zlm-dur-fast) var(--zlm-ease-out),
    background-color var(--zlm-dur-fast) var(--zlm-ease-out),
    border-color var(--zlm-dur-fast) var(--zlm-ease-out);
}
.slot-action:hover {
  color: #f8fafc;
  background: rgb(51 65 85 / 68%);
  border-color: rgb(100 116 139 / 36%);
}
.slot-action.danger:hover {
  color: #fca5a5;
  background: rgb(127 29 29 / 28%);
  border-color: rgb(248 113 113 / 24%);
}
.slot-action:focus-visible {
  outline: 2px solid #60a5fa;
  outline-offset: 1px;
}
.slot-body {
  position: relative;
  display: flex;
  flex: 1;
  align-items: center;
  justify-content: center;
  min-width: 0;
  min-height: 0;
}
.slot-body :deep(.play-window) {
  width: 100%;
  height: 100%;
  min-height: 100%;
  aspect-ratio: auto;
  border: 0;
  border-radius: 0;
}
.slot-body :deep(.play-window .player),
.slot-body :deep(.play-window video),
.slot-body :deep(.play-window canvas) {
  width: 100% !important;
  height: 100% !important;
}
.slot-body :deep(.play-window video) {
  object-fit: contain !important;
}
.ptz-direction-indicator {
  --ptz-direction-rotation: 0deg;

  position: absolute;
  top: 50%;
  left: 50%;
  z-index: 5;
  display: grid;
  place-items: center;
  width: clamp(72px, 12%, 104px);
  aspect-ratio: 1;
  pointer-events: none;
  transform: translate(-50%, -50%) rotate(var(--ptz-direction-rotation));
}
.ptz-direction-stack {
  position: relative;
  display: block;
  width: 100%;
  height: 100%;
  animation: ptz-direction-flow 0.95s ease-in-out infinite;
  will-change: opacity, transform;
}
.ptz-direction-chevron {
  position: absolute;
  left: 50%;
  display: block;
  width: 76%;
  height: 34%;
  background: rgb(96 165 250 / 82%);
  clip-path: polygon(0 68%, 50% 0, 100% 68%, 80% 100%, 50% 58%, 20% 100%);
  transform: translateX(-50%);
}
.ptz-direction-chevron.front {
  top: 4%;
  filter: drop-shadow(0 2px 8px rgb(15 23 42 / 42%)) drop-shadow(0 0 9px rgb(59 130 246 / 34%));
}
.ptz-direction-chevron.middle {
  top: 32%;
  width: 66%;
  background: rgb(147 197 253 / 48%);
}
.ptz-direction-chevron.back {
  top: 58%;
  width: 56%;
  background: rgb(191 219 254 / 22%);
}
.ptz-direction-indicator[data-direction="右上"] {
  --ptz-direction-rotation: 45deg;
}
.ptz-direction-indicator[data-direction="右"] {
  --ptz-direction-rotation: 90deg;
}
.ptz-direction-indicator[data-direction="右下"] {
  --ptz-direction-rotation: 135deg;
}
.ptz-direction-indicator[data-direction="下"] {
  --ptz-direction-rotation: 180deg;
}
.ptz-direction-indicator[data-direction="左下"] {
  --ptz-direction-rotation: 225deg;
}
.ptz-direction-indicator[data-direction="左"] {
  --ptz-direction-rotation: 270deg;
}
.ptz-direction-indicator[data-direction="左上"] {
  --ptz-direction-rotation: 315deg;
}

@keyframes ptz-direction-flow {
  0%,
  100% {
    opacity: 0.48;
    transform: translateY(5px) scale(0.94);
  }
  50% {
    opacity: 1;
    transform: translateY(-4px) scale(1);
  }
}
.slot-state {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 8px;
  align-items: center;
  justify-content: center;
  min-height: 180px;
  padding: 20px;
  color: #cbd5e1;
  text-align: center;
}
.slot-state strong {
  max-width: 90%;
  font-size: 12px;
  line-height: 1.45;
  color: #f8fafc;
}
.slot-state span {
  font-family: var(--zlm-font-mono);
  font-size: 10px;
  color: #94a3b8;
}
.error-state {
  color: #fca5a5;
}
.error-state strong {
  color: #fecaca;
}
.offline-state {
  color: #fbbf24;
}
.offline-state strong {
  color: #fde68a;
}
.polling-backdrop {
  position: absolute;
  inset: 0;
  z-index: 40; /* 全屏时操作栏是悬浮层（25），弹层必须压过它 */
  display: grid;
  place-items: center;
  background: rgb(15 23 42 / 34%);
}
.polling-settings {
  width: min(360px, calc(100% - 32px));
  color: var(--zlm-text-1);
  background: var(--zlm-card);
  border: 1px solid var(--zlm-border);
  border-radius: var(--zlm-radius-md);
  box-shadow: var(--zlm-shadow-lg);
}
.polling-settings header,
.polling-settings footer {
  display: flex;
  align-items: center;
  padding: 14px 16px;
}
.polling-settings header {
  justify-content: space-between;
  border-bottom: 1px solid var(--zlm-border);
}
.polling-settings header > div {
  display: flex;
  gap: 8px;
  align-items: center;
}
.polling-settings footer {
  gap: 8px;
  justify-content: flex-end;
  border-top: 1px solid var(--zlm-border);
}
.polling-form {
  display: grid;
  grid-template-columns: minmax(0, 1fr) auto;
  gap: 18px 12px;
  align-items: center;
  padding: 20px 16px;
  font-size: 13px;
}
.interval-input {
  display: flex;
  gap: 8px;
  align-items: center;
}
.interval-input input {
  width: 96px;
  height: 34px;
  padding: 0 10px;
  font: inherit;
  color: var(--zlm-text-1);
  background: var(--zlm-bg);
  border: 1px solid var(--zlm-border);
  border-radius: var(--zlm-radius-sm);
}
.interval-input span {
  color: var(--zlm-text-3);
}
.checkbox-row {
  display: flex;
  grid-column: 1 / -1;
  gap: 8px;
  align-items: center;
  cursor: pointer;
}
.polling-enabled-row {
  padding-bottom: 2px;
  border-bottom: 1px solid var(--zlm-border);
}
.checkbox-row input {
  width: 16px;
  height: 16px;
  accent-color: var(--zlm-brand-600);
}
.polling-error {
  grid-column: 1 / -1;
  margin: -6px 0 0;
  font-size: 12px;
  color: var(--zlm-danger);
}
.polling-settings footer button {
  min-width: 64px;
  height: 34px;
  padding: 0 14px;
  font: inherit;
  font-size: 12px;
  cursor: pointer;
  border-radius: var(--zlm-radius-sm);
}
.polling-settings footer button:disabled {
  cursor: wait;
  opacity: 0.6;
}
.dialog-secondary {
  color: var(--zlm-text-2);
  background: var(--zlm-card);
  border: 1px solid var(--zlm-border);
}

/* ⛔ 实心按钮走 --uvp-solid-*：--zlm-brand-600 暗色下是浅蓝(#93c5fd)，白字压上去只有 1.80:1 */
.dialog-primary {
  color: var(--uvp-solid-text);
  background: var(--uvp-solid-bg);
  border: 1px solid var(--uvp-solid-border);
}
.spin {
  animation: spin 900ms linear infinite;
}

@keyframes spin {
  to {
    transform: rotate(360deg);
  }
}

@media (width <= 768px) {
  .multi-screen-page {
    grid-template-columns: 1fr;
    overflow: hidden auto;
  }
  .source-panel {
    min-height: 640px;
    border-right: 0;
    border-bottom: 1px solid var(--zlm-border);
  }
  .monitor-area {
    padding: 12px;
  }
  .slot-grid {
    flex: 0 0 auto;
    grid-auto-rows: clamp(220px, 56vw, 360px);
  }
  .slot-grid.layout-1,
  .slot-grid.layout-4,
  .slot-grid.layout-6,
  .slot-grid.layout-8,
  .slot-grid.layout-9,
  .slot-grid.layout-16 {
    grid-template-rows: none;
    grid-template-columns: 1fr;
  }
  .slot-grid.layout-6 .screen-slot:first-child,
  .slot-grid.layout-8 .screen-slot:first-child {
    grid-row: auto;
    grid-column: auto;
  }
}

@media (width <= 480px) {
  .monitor-toolbar {
    gap: 6px;
    align-items: center;
    justify-content: space-between;
    overflow-x: hidden;
  }
  .layout-switcher,
  .playback-actions {
    flex: 0 0 auto;
    gap: 2px;
  }
  .layout-switcher button,
  .playback-actions button {
    width: 30px;
    height: 30px;
  }
  .playback-actions button.polling-control.counting {
    width: 30px;
    padding: 0;
  }
  .countdown-ring {
    flex-basis: 24px;
    width: 24px;
    height: 24px;
  }
  .layout-glyph {
    width: 16px;
    height: 16px;
  }
  .toolbar-divider {
    display: none;
  }
}

@media (prefers-reduced-motion: reduce) {
  .spin {
    animation: none;
  }
  .screen-slot::after {
    transition: none;
  }
}
</style>
