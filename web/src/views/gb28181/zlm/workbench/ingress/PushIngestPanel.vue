<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from "vue";
import { Message } from "@arco-design/web-vue";
import { ClipboardCopy, CircleStop, KeyRound, Pencil, Play, Plus, RefreshCw, Trash2 } from "lucide-vue-next";
import {
  createZLMPushIngest,
  deleteZLMPushIngest,
  listZLMPushIngests,
  resetZLMPushIngestSecret,
  stopZLMPushIngestStream,
  updateZLMPushIngest,
  type ZLMPushIngest,
  type ZLMPushIngestPage
} from "@/api/gb28181-zlm-push-ingest";
import type { MediaNodeCatalogNode } from "@/store/modules/media-workbench";
import type { PlaybackConsoleDisplayMode } from "@/store/modules/playback-console";
import { hasPermission } from "@/hooks/usePermission";
import PlayConsoleLinked, { type PushIngestPlayback } from "../../../components/PlayConsoleLinked.vue";

const props = withDefaults(
  defineProps<{
    active?: boolean;
    nodes?: readonly MediaNodeCatalogNode[];
  }>(),
  { active: true, nodes: () => [] }
);

const canManage = computed(() => hasPermission("gb28181:zlm:proxy:manage"));

const filters = reactive<{ keyword: string; nodeId: number | undefined }>({ keyword: "", nodeId: undefined });
const page = reactive({ current: 1, pageSize: 10 });
const data = ref<ZLMPushIngestPage | null>(null);
const loading = ref(false);
const loadError = ref<unknown>(null);

const rows = computed(() => data.value?.list ?? []);
const nodeOptions = computed(() => props.nodes.map(node => ({ label: node.name || `节点 #${node.id}`, value: node.id })));
const errorText = computed(() => (loadError.value instanceof Error ? loadError.value.message : "推流接入列表加载失败"));

let requestSeq = 0;

async function load() {
  const seq = ++requestSeq;
  loading.value = true;
  try {
    const response = await listZLMPushIngests({
      page: page.current,
      pageSize: page.pageSize,
      nodeId: filters.nodeId,
      keyword: filters.keyword.trim() || undefined
    });
    if (seq !== requestSeq) return;
    if (response.code !== 0 || !response.data) throw new Error(response.message || "推流接入列表加载失败");
    data.value = response.data;
    loadError.value = null;
  } catch (error) {
    if (seq !== requestSeq) return;
    loadError.value = error;
  } finally {
    if (seq === requestSeq) loading.value = false;
  }
}

function refresh() {
  void load();
}

function changePage(current: number) {
  page.current = current;
  void load();
}

function changePageSize(size: number) {
  page.pageSize = size;
  page.current = 1;
  void load();
}

// ---------------------------------------------------------------------------
// 播放：直接复用播放控制台（直连 app/stream 模式）
//
// 推流接入没有设备/通道，播放地址由后端按节点端口算好放在 playbackUrls 里，
// 控制台只开「视频探针」一栏 —— 云台与画面设置对它不适用，已在内部按此模式关掉。
// ---------------------------------------------------------------------------
const player = reactive({
  visible: false,
  record: null as ZLMPushIngest | null,
  /**
   * 大窗 / 小窗。⛔ 控制台的小窗按钮只 `emit("update:displayMode")`，
   * 状态由宿主持有 —— 不接这个 v-model，点小窗就什么都不会发生。
   */
  displayMode: "expanded" as PlaybackConsoleDisplayMode
});

/** 每次点播放自增：同一路连点两次也要重新开播（控制台按它重置会话）。 */
const playerSeq = ref(0);

const pushIngestPlayback = computed<PushIngestPlayback | null>(() => {
  const record = player.record;
  if (!record) return null;
  return {
    id: record.id,
    name: record.name,
    stream: record.stream,
    app: record.app,
    nodeId: record.nodeId,
    nodeName: record.nodeName,
    // 音频开关关掉时，ZLM 在 on_publish 就已经把音频轨丢了，播放器自然也没声音；
    // 这里跟着传是为了让控制台的 has-audio 判断与实际流一致，
    // 不会出现「开关关了、播放器还在等音频轨」的错位。
    enableAudio: record.enableAudio,
    playbackUrls: record.playbackUrls || {}
  };
});

/** 有没有任一可用播放地址：端口没探测到时后端整块不给，别让播放器空等首帧。 */
function hasPlaybackURL(record: ZLMPushIngest) {
  const urls = record.playbackUrls || {};
  return Boolean(urls.wsFlv || urls.wssFlv || urls.httpFlv || urls.httpsFlv || urls.hls || urls.httpsHls);
}

function openPlayer(record: ZLMPushIngest) {
  // 没在推就开控制台，播放器只会停在「等首帧」，用户会以为平台坏了。
  if (!record.online) {
    Message.warning("这路流现在没推上来，先让对方开始推流。");
    return;
  }
  if (!hasPlaybackURL(record)) {
    Message.warning("节点端口没探测到，拼不出播放地址；先检查节点配置。");
    return;
  }
  player.record = record;
  player.visible = true;
  playerSeq.value += 1;
}

function closePlayer() {
  // 先清记录再关：控制台随之卸载播放器、断掉媒体连接
  player.record = null;
  player.visible = false;
  // 小窗状态不跨会话：下次点播放必须从大窗开始
  player.displayMode = "expanded";
}

/** 正在断开的那条 id：同一时刻只允许一个，避免连点。 */
const stoppingId = ref<number | null>(null);

/**
 * 断开正在推的那一路：调 ZLM close_streams 强制关流，配置保留。
 *
 * ⛔ 只断连接，不是封禁：对方若配了自动重连会立刻推回来，
 *    要真正挡住得停用这条配置或换密钥 —— 这点和拉流代理的「停止」不同。
 */
async function stopStream(record: ZLMPushIngest) {
  if (stoppingId.value !== null) return;
  stoppingId.value = record.id;
  try {
    const response = await stopZLMPushIngestStream(record.id);
    if (response.code !== 0) throw new Error(response.message || "断开失败");
    // 断的正是自己正在看的那路：控制台里流已经没了，留着只会显示离线
    if (player.record?.id === record.id) closePlayer();
    if (response.data?.closed) Message.success("已断开，对方需要重新推流");
    else Message.info("对方已经不在推了");
    await load();
    scheduleAutoRefresh();
  } catch (error) {
    Message.error(error instanceof Error ? error.message : "断开失败");
  } finally {
    stoppingId.value = null;
  }
}

const playerVisible = computed({
  get: () => player.visible,
  set: (value: boolean) => {
    if (value) {
      player.displayMode = "expanded";
      player.visible = true;
    } else closePlayer();
  }
});

// ---------------------------------------------------------------------------
// 自动刷新：与拉流代理同一套（刷新按钮上走 10 秒倒计时）
// ⛔ 别改回静默轮询；弹窗开着时必须停表，否则会把正在编辑的那一行换掉。
// ---------------------------------------------------------------------------
const AUTO_REFRESH_SECONDS = 10;
const refreshCountdown = ref(AUTO_REFRESH_SECONDS);
let pollTimer: ReturnType<typeof setInterval> | null = null;

const autoRefreshPaused = computed(
  () => !props.active || form.visible || editing.value !== null || deleting.value !== null || player.visible
);
const refreshButtonLabel = computed(() => (autoRefreshPaused.value ? "刷新" : `刷新（${refreshCountdown.value}s）`));
const refreshButtonAriaLabel = computed(() =>
  autoRefreshPaused.value ? "刷新推流接入列表" : `刷新推流接入列表，自动刷新倒计时 ${refreshCountdown.value} 秒`
);

function clearPollTimer() {
  if (pollTimer) clearInterval(pollTimer);
  pollTimer = null;
}

function tickRefreshCountdown() {
  if (refreshCountdown.value > 1) {
    refreshCountdown.value -= 1;
    return;
  }
  refreshCountdown.value = AUTO_REFRESH_SECONDS;
  if (loading.value) return;
  void load();
}

function scheduleAutoRefresh() {
  clearPollTimer();
  refreshCountdown.value = AUTO_REFRESH_SECONDS;
  if (autoRefreshPaused.value) return;
  pollTimer = setInterval(tickRefreshCountdown, 1_000);
}

function handleManualRefresh() {
  refresh();
  scheduleAutoRefresh();
}

// ---------------------------------------------------------------------------
// 复制地址
//
// ⛔ 必须留 execCommand 兜底：局域网 http 下 isSecureContext=false，
//    navigator.clipboard 直接不可用，按钮会「点了没反应」。
// ---------------------------------------------------------------------------
async function copyText(text: string, label: string) {
  if (!text) return;
  try {
    await navigator.clipboard.writeText(text);
    Message.success(`${label}已复制`);
    return;
  } catch {
    const holder = document.createElement("textarea");
    holder.value = text;
    holder.style.position = "fixed";
    holder.style.opacity = "0";
    document.body.appendChild(holder);
    holder.select();
    const copied = document.execCommand("copy");
    document.body.removeChild(holder);
    if (copied) Message.success(`${label}已复制`);
    else Message.error("复制失败，请手动选中地址");
  }
}

// ---------------------------------------------------------------------------
// 新增 / 编辑 / 重置 / 删除
// ---------------------------------------------------------------------------
const form = reactive({
  visible: false,
  saving: false,
  nodeId: undefined as number | undefined,
  app: "live",
  stream: "",
  name: "",
  // 默认保留声音；录制默认关 —— 不能让人建一条接入就悄悄占磁盘。
  enableAudio: true,
  recordEnabled: false
});
const editing = ref<ZLMPushIngest | null>(null);
const editForm = reactive({ saving: false, name: "", enabled: true, enableAudio: true, recordEnabled: false });
const deleting = ref<ZLMPushIngest | null>(null);
const deletingBusy = ref(false);
const resetting = ref<ZLMPushIngest | null>(null);
const resettingBusy = ref(false);

// ---------------------------------------------------------------------------
// app / stream 的字符约束
//
// ⛔ 这两个值会被**原样拼进推流地址的路径**，带中文、空格或 / ? # & % 会拼出一个
//    看起来正常、实际打不开的地址；对方照着推只会得到 404 或鉴权失败。
//    所以输入框直接过滤，表单再校验一层兜底（粘贴、程序赋值都挡得住）。
// ---------------------------------------------------------------------------
const PUSH_INGEST_TOKEN_DISALLOWED = /[^A-Za-z0-9_-]/g;
const PUSH_INGEST_TOKEN_RULE = /^[A-Za-z0-9_-]+$/;

function sanitizePushIngestToken(value: string) {
  return value.replace(PUSH_INGEST_TOKEN_DISALLOWED, "");
}

/**
 * 输入时把非法字符就地删掉。
 *
 * ⛔ 必须手工回写 DOM：过滤后如果结果和上一次的值相同（比如原来就是 "abc"，
 *    用户又打了一个中文），Vue 认为 model 没变、不重渲染，输入框里会留着
 *    "abc中"，而实际提交的是 "abc" —— 界面和真实值对不上，比不拦更糟。
 */
function applyTokenInput(value: string, event: Event | undefined, field: "app" | "stream") {
  const sanitized = sanitizePushIngestToken(value ?? "");
  form[field] = sanitized;
  const target = event?.target as HTMLInputElement | undefined;
  if (target && typeof target.value === "string" && target.value !== sanitized) {
    target.value = sanitized;
  }
}

// 两个具名 handler 而不是模板内联箭头：模板表达式里写参数类型注解会隐式 any。
function onAppInput(value: string, event: Event) {
  applyTokenInput(value, event, "app");
}

function onStreamInput(value: string, event: Event) {
  applyTokenInput(value, event, "stream");
}

const streamRules = [
  { required: true, message: "请填写流 ID" },
  { match: PUSH_INGEST_TOKEN_RULE, message: "只能使用字母、数字、下划线或连字符" }
];
const appRules = [{ match: /^[A-Za-z0-9_-]*$/, message: "只能使用字母、数字、下划线或连字符" }];
const formRef = ref<{ validate?: () => Promise<unknown> } | null>(null);

/**
 * 表单校验。拿不到表单实例（单测里组件是 stub）时直接放行，
 * 由下面的显式判空兜底，别让测试环境变成「点了没反应」。
 */
async function validateForm() {
  const instance = formRef.value;
  if (!instance || typeof instance.validate !== "function") return true;
  try {
    await instance.validate();
    return true;
  } catch {
    return false;
  }
}

function openCreate() {
  form.nodeId = filters.nodeId ?? (props.nodes.length === 1 ? props.nodes[0].id : undefined);
  form.app = "live";
  form.stream = "";
  form.name = "";
  form.enableAudio = true;
  form.recordEnabled = false;
  form.visible = true;
}

async function submitCreate() {
  if (!form.nodeId) {
    Message.warning("先选择节点");
    return;
  }
  // 输入框已经过滤过非法字符，这里再校验一次：粘贴、程序赋值都可能绕过去。
  if (!(await validateForm())) return;
  if (!form.stream.trim()) {
    Message.warning("请填写流 ID");
    return;
  }
  form.saving = true;
  try {
    const response = await createZLMPushIngest({
      nodeId: form.nodeId,
      app: form.app.trim() || undefined,
      stream: form.stream.trim(),
      name: form.name.trim() || undefined,
      enableAudio: form.enableAudio,
      recordEnabled: form.recordEnabled
    });
    if (response.code !== 0 || !response.data) throw new Error(response.message || "创建失败");
    form.visible = false;
    Message.success("推流地址已生成");
    await load();
    scheduleAutoRefresh();
  } catch (error) {
    Message.error(error instanceof Error ? error.message : "创建失败");
  } finally {
    form.saving = false;
  }
}

function openEdit(record: ZLMPushIngest) {
  editing.value = record;
  editForm.name = record.name;
  editForm.enabled = record.enabled;
  editForm.enableAudio = record.enableAudio;
  editForm.recordEnabled = record.recordEnabled;
}

async function submitEdit() {
  const record = editing.value;
  if (!record) return;
  editForm.saving = true;
  try {
    const response = await updateZLMPushIngest(record.id, {
      name: editForm.name.trim(),
      enabled: editForm.enabled,
      enableAudio: editForm.enableAudio,
      recordEnabled: editForm.recordEnabled
    });
    if (response.code !== 0) throw new Error(response.message || "保存失败");
    editing.value = null;
    Message.success("已保存");
    await load();
  } catch (error) {
    Message.error(error instanceof Error ? error.message : "保存失败");
  } finally {
    editForm.saving = false;
  }
}

// ---------------------------------------------------------------------------
// 表格上直接切开关
//
// 三个开关（启用 / 音频 / 录制）共用一份「正在提交」状态：同一时刻只允许一格
// 在飞，否则连点两列会各发一次 PUT，后到的那次用旧值把前一次覆盖回去。
// ---------------------------------------------------------------------------
type RowToggleField = "enabled" | "audio" | "record";

const toggling = ref<{ id: number; field: RowToggleField } | null>(null);
const isToggling = (id: number, field: RowToggleField) => toggling.value?.id === id && toggling.value?.field === field;

async function toggleEnabled(record: ZLMPushIngest, enabled: boolean) {
  if (toggling.value !== null) return;
  toggling.value = { id: record.id, field: "enabled" };
  try {
    // ⛔ name 必须带上：后端 Update 的 Name 是值字段（不是 *string），
    //    漏传等于把备注清空 —— 切个开关顺手把名字弄没了。
    const response = await updateZLMPushIngest(record.id, { name: record.name, enabled });
    if (response.code !== 0) throw new Error(response.message || "操作失败");
    Message.success(enabled ? "已启用" : "已停用，这路推流会被拒绝");
    await load();
    scheduleAutoRefresh();
  } catch (error) {
    Message.error(error instanceof Error ? error.message : "操作失败");
  } finally {
    toggling.value = null;
  }
}

/**
 * 表格上直接切音频 / 录制。
 *
 * ⛔ 只对「下一次推流」生效：这两个值是在 on_publish 应答里下发给 ZLM 的，
 *    此刻已经在推的那路流轨道早就建好了，改配置不会回头去动它。
 *    提示里必须写清「对方重推后生效」，否则用户点了看不到变化会以为按钮坏了。
 */
async function toggleMedia(record: ZLMPushIngest, field: "audio" | "record") {
  if (toggling.value !== null) return;
  toggling.value = { id: record.id, field };
  const nextAudio = field === "audio" ? !record.enableAudio : record.enableAudio;
  const nextRecord = field === "record" ? !record.recordEnabled : record.recordEnabled;
  try {
    // ⛔ 同 toggleEnabled：name 是值字段，漏传会被写空。
    const response = await updateZLMPushIngest(record.id, {
      name: record.name,
      enableAudio: nextAudio,
      recordEnabled: nextRecord
    });
    if (response.code !== 0) throw new Error(response.message || "操作失败");
    const label = field === "audio" ? "音频" : "录制";
    const on = field === "audio" ? nextAudio : nextRecord;
    Message.success(`${on ? "已开启" : "已关闭"}${label}${record.online ? "，对方重新推流后生效" : ""}`);
    await load();
    scheduleAutoRefresh();
  } catch (error) {
    Message.error(error instanceof Error ? error.message : "操作失败");
  } finally {
    toggling.value = null;
  }
}

async function confirmReset() {
  const record = resetting.value;
  if (!record) return;
  resettingBusy.value = true;
  try {
    const response = await resetZLMPushIngestSecret(record.id);
    if (response.code !== 0) throw new Error(response.message || "重置失败");
    resetting.value = null;
    Message.success("密钥已重置，旧地址立即失效");
    await load();
  } catch (error) {
    Message.error(error instanceof Error ? error.message : "重置失败");
  } finally {
    resettingBusy.value = false;
  }
}

async function confirmDelete() {
  const record = deleting.value;
  if (!record) return;
  deletingBusy.value = true;
  try {
    const response = await deleteZLMPushIngest(record.id);
    if (response.code !== 0) throw new Error(response.message || "删除失败");
    // 删的正是自己正在看的那路：留着控制台只会显示一个不存在的流
    if (player.record?.id === record.id) closePlayer();
    deleting.value = null;
    Message.success("已删除");
    await load();
  } catch (error) {
    Message.error(error instanceof Error ? error.message : "删除失败");
  } finally {
    deletingBusy.value = false;
  }
}

function formatCreatedAt(value: number) {
  if (!value) return "—";
  return new Date(value).toLocaleString("zh-CN", { hour12: false });
}

/** 已推流时长：ZLM 给的是秒。超过一小时只到分钟，再长也没人关心秒。 */
function formatLiveSecs(seconds: number) {
  if (!seconds || seconds <= 0) return "刚刚接入";
  const hours = Math.floor(seconds / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  if (hours > 0) return `已推 ${hours} 小时 ${minutes} 分`;
  if (minutes > 0) return `已推 ${minutes} 分 ${seconds % 60} 秒`;
  return `已推 ${seconds} 秒`;
}

watch(autoRefreshPaused, scheduleAutoRefresh);
watch(
  () => props.active,
  next => {
    if (next) void load();
  }
);

onMounted(() => {
  void load();
  scheduleAutoRefresh();
});

onBeforeUnmount(clearPollTimer);
</script>

<template>
  <section class="push-ingest-panel">
    <s-layout-search class="push-ingest-search">
      <template #fields>
        <a-input
          v-model="filters.keyword"
          allow-clear
          placeholder="搜索备注、App 或 Stream"
          style="width: 280px"
          @press-enter="handleManualRefresh"
        />
        <a-select v-model="filters.nodeId" allow-clear placeholder="全部节点" style="width: 180px" :options="nodeOptions" />
      </template>
      <template #extra>
        <a-button
          class="uvp-page-action-btn uvp-refresh-btn push-ingest-refresh"
          :loading="loading"
          :aria-label="refreshButtonAriaLabel"
          @click="handleManualRefresh"
        >
          <template #icon><RefreshCw :size="14" /></template>
          {{ refreshButtonLabel }}
        </a-button>
        <a-button v-if="canManage" class="uvp-page-action-btn uvp-create-btn" type="primary" @click="openCreate">
          <template #icon><Plus :size="14" /></template>
          新增推流地址
        </a-button>
      </template>
    </s-layout-search>

    <div v-if="loadError" class="push-ingest-panel__error" role="alert">
      <span>{{ errorText }}</span>
      <a-button size="small" @click="refresh()">重新加载</a-button>
    </div>

    <!-- scroll.x 必须 ≥ 各列 width 之和（170+430+140+120+80+80+80+150+380=1630）：
         写小了 Arco 会按比例压列，操作列又被挤回去。 -->
    <a-table
      :data="rows"
      :loading="loading"
      :pagination="false"
      row-key="id"
      class="uvp-data-table push-ingest-panel__table"
      :scroll="{ x: 1750, y: '100%' }"
    >
      <template #columns>
        <a-table-column title="名称" :width="170">
          <template #cell="{ record }">
            <div class="push-ingest-name" :class="{ 'is-empty': !record.name }" :title="record.name || '未命名'">
              {{ record.name || "未命名" }}
            </div>
            <code class="subtle" :title="`${record.app}/${record.stream}`">{{ record.app }}/{{ record.stream }}</code>
          </template>
        </a-table-column>
        <a-table-column title="推流地址" :width="430">
          <template #cell="{ record }">
            <div v-if="record.rtmpUrl" class="push-ingest-url">
              <code :title="record.rtmpUrl">{{ record.rtmpUrl }}</code>
              <a-link class="uvp-table-action uvp-table-action--view" @click="copyText(record.rtmpUrl, 'RTMP 地址')">
                <template #icon><ClipboardCopy :size="14" /></template>
                <span>复制</span>
              </a-link>
            </div>
            <div v-else class="subtle">节点未开启 RTMP</div>
            <div v-if="record.rtspUrl" class="push-ingest-url subtle-row">
              <code :title="record.rtspUrl">{{ record.rtspUrl }}</code>
              <a-link class="uvp-table-action uvp-table-action--view" @click="copyText(record.rtspUrl, 'RTSP 地址')">
                <template #icon><ClipboardCopy :size="14" /></template>
                <span>复制</span>
              </a-link>
            </div>
          </template>
        </a-table-column>
        <a-table-column title="节点" :width="140" ellipsis>
          <template #cell="{ record }">
            <div>{{ record.nodeName || `#${record.nodeId}` }}</div>
            <div v-if="!record.portsProbed" class="subtle">端口未探测，按默认端口</div>
          </template>
        </a-table-column>
        <!-- 管理员能看见多个部门的配置，只给 id 认不出是谁的 -->
        <a-table-column title="归属部门" :width="120" ellipsis tooltip>
          <template #cell="{ record }">{{ record.ownerDeptName || "—" }}</template>
        </a-table-column>
        <a-table-column title="状态" :width="120">
          <template #cell="{ record }">
            <!-- 在线与否只认 ZLM 此刻在不在流，不认「登记过」也不认「推过一次」 -->
            <div v-if="!record.enabled" class="push-ingest-state is-off">已停用</div>
            <div v-else-if="record.online" class="push-ingest-state is-live">
              <span class="push-ingest-state__dot" aria-hidden="true" />
              推流中
            </div>
            <div v-else class="push-ingest-state">未推流</div>
            <div v-if="record.online" class="subtle" :title="`ZLM 侧观看数 ${record.readerCount}`">
              {{ record.readerCount }} 观看 · {{ formatLiveSecs(record.liveSecs) }}
            </div>
          </template>
        </a-table-column>
        <!--
          音频 / 录制放在表格上直接切，和拉流代理同一套交互。
          ⛔ 开关表示「配置态」而不是「此刻在录 / 此刻有声」：
             两者都要等对方重新推流、ZLM 重新 on_publish 才落到流上。
        -->
        <a-table-column title="音频" :width="80" align="center">
          <template #cell="{ record }">
            <a-switch
              size="small"
              :model-value="record.enableAudio"
              :loading="isToggling(record.id, 'audio')"
              :disabled="!canManage || toggling !== null"
              @change="toggleMedia(record, 'audio')"
            />
          </template>
        </a-table-column>
        <a-table-column title="录制" :width="80" align="center">
          <template #cell="{ record }">
            <a-switch
              size="small"
              :model-value="record.recordEnabled"
              :loading="isToggling(record.id, 'record')"
              :disabled="!canManage || toggling !== null"
              @change="toggleMedia(record, 'record')"
            />
          </template>
        </a-table-column>
        <a-table-column title="启用" :width="80" align="center">
          <template #cell="{ record }">
            <a-switch
              size="small"
              :model-value="record.enabled"
              :loading="isToggling(record.id, 'enabled')"
              :disabled="!canManage || toggling !== null"
              @change="toggleEnabled(record, $event as boolean)"
            />
          </template>
        </a-table-column>
        <a-table-column title="创建时间" :width="150">
          <template #cell="{ record }">{{ formatCreatedAt(record.createdAt) }}</template>
        </a-table-column>
        <!-- 操作列要放下 5 个按钮（播放/停止/编辑/重置密钥/删除）：
             单元格左右内边距吃掉 32px，「重置密钥」比其它多 26px，
             330 只够 4 个，第 5 个会把文字挤成竖排。 -->
        <a-table-column title="操作" :width="380" fixed="right">
          <template #cell="{ record }">
            <div class="uvp-table-actions">
              <!-- 播放对只读用户也开放：这是「看对方推了什么」的唯一入口 -->
              <a-link class="uvp-table-action uvp-table-action--play" @click="openPlayer(record)">
                <template #icon><Play :size="14" /></template>
                <span>播放</span>
              </a-link>
              <!-- 只有真在推的时候才给「停止」：没流可停，点了只会让人困惑 -->
              <a-popconfirm
                v-if="canManage && record.online"
                content="断开后对方需要重新推流；若对方会自动重连，很快又会推上来。确定断开？"
                ok-text="断开"
                @ok="stopStream(record)"
              >
                <a-link class="uvp-table-action uvp-table-action--stop">
                  <template #icon><CircleStop :size="14" /></template>
                  <span>停止</span>
                </a-link>
              </a-popconfirm>
              <template v-if="canManage">
                <a-link class="uvp-table-action uvp-table-action--edit" @click="openEdit(record)">
                  <template #icon><Pencil :size="14" /></template>
                  <span>编辑</span>
                </a-link>
                <a-link class="uvp-table-action uvp-table-action--stop" @click="resetting = record">
                  <template #icon><KeyRound :size="14" /></template>
                  <span>重置密钥</span>
                </a-link>
                <a-link class="uvp-table-action uvp-table-action--delete" @click="deleting = record">
                  <template #icon><Trash2 :size="14" /></template>
                  <span>删除</span>
                </a-link>
              </template>
            </div>
          </template>
        </a-table-column>
      </template>
    </a-table>

    <div class="push-ingest-panel__pagination uvp-pagination-bar">
      <a-pagination
        :current="page.current"
        :page-size="page.pageSize"
        :total="data?.total ?? 0"
        :page-size-options="[10, 20, 50]"
        show-total
        show-page-size
        @change="changePage"
        @page-size-change="changePageSize"
      />
    </div>

    <a-modal v-model:visible="form.visible" title="新增推流地址" :width="640" unmount-on-close modal-class="uvp-system-dialog">
      <a-form ref="formRef" :model="form" layout="vertical">
        <a-form-item label="节点" required extra="地址里的 IP 与端口取自这个节点。">
          <a-select v-model="form.nodeId" placeholder="选择节点" :options="nodeOptions" />
        </a-form-item>
        <div class="push-ingest-form-grid">
          <a-form-item label="App" :rules="appRules" extra="留空按 live 处理；只能用字母、数字、下划线或连字符。">
            <a-input
              :model-value="form.app"
              placeholder="live"
              :max-length="64"
              allow-clear
              @input="onAppInput"
              @clear="form.app = ''"
            />
          </a-form-item>
          <a-form-item
            label="Stream"
            required
            :rules="streamRules"
            extra="自定义，随便输；建议用字母、数字、下划线或连字符，例如 camera-01。"
          >
            <a-input
              :model-value="form.stream"
              placeholder="camera-01"
              :max-length="128"
              allow-clear
              @input="onStreamInput"
              @clear="form.stream = ''"
            />
          </a-form-item>
        </div>
        <a-form-item label="备注" extra="选填，例如「三楼会议室 NVR」。">
          <a-input v-model="form.name" placeholder="谁在推这路流" allow-clear />
        </a-form-item>
        <div class="push-ingest-switches">
          <a-form-item label="音频" extra="关闭后这路流在媒体服务器上就没有音频轨，所有人看到的都是纯视频。">
            <a-switch v-model="form.enableAudio" />
          </a-form-item>
          <a-form-item label="录制" extra="开启后对方一推上来就自动录 MP4，录像进云端录像。">
            <a-switch v-model="form.recordEnabled" />
          </a-form-item>
        </div>
      </a-form>
      <template #footer>
        <a-button :disabled="form.saving" @click="form.visible = false">取消</a-button>
        <a-button type="primary" :loading="form.saving" @click="submitCreate">生成地址</a-button>
      </template>
    </a-modal>

    <a-modal
      :visible="editing !== null"
      title="编辑推流接入"
      :width="560"
      unmount-on-close
      modal-class="uvp-system-dialog"
      @cancel="editing = null"
    >
      <a-form :model="editForm" layout="vertical">
        <a-form-item label="备注">
          <a-input v-model="editForm.name" placeholder="谁在推这路流" allow-clear />
        </a-form-item>
        <a-form-item label="启用" extra="停用后这路推流会被 on_publish 直接拒绝，地址保留。">
          <a-switch v-model="editForm.enabled" />
        </a-form-item>
        <a-form-item label="音频" extra="关闭后这路流在媒体服务器上就没有音频轨，所有人看到的都是纯视频。">
          <a-switch v-model="editForm.enableAudio" />
        </a-form-item>
        <a-form-item label="录制" extra="开启后对方一推上来就自动录 MP4，录像进云端录像。">
          <a-switch v-model="editForm.recordEnabled" />
        </a-form-item>
      </a-form>
      <template #footer>
        <a-button :disabled="editForm.saving" @click="editing = null">取消</a-button>
        <a-button type="primary" :loading="editForm.saving" @click="submitEdit">保存</a-button>
      </template>
    </a-modal>

    <a-modal
      :visible="resetting !== null"
      title="重置推流密钥"
      :width="520"
      unmount-on-close
      modal-class="uvp-system-dialog"
      @cancel="resetting = null"
    >
      <p>重置后旧地址立即失效，正在推的这路流会被断开。记得把新地址重新发给推流方。</p>
      <template #footer>
        <a-button :disabled="resettingBusy" @click="resetting = null">取消</a-button>
        <a-button type="primary" status="warning" :loading="resettingBusy" @click="confirmReset">确认重置</a-button>
      </template>
    </a-modal>

    <a-modal
      :visible="deleting !== null"
      title="删除推流接入"
      :width="520"
      unmount-on-close
      modal-class="uvp-system-dialog"
      @cancel="deleting = null"
    >
      <p>删除后这路地址不再受平台校验，按当前口径会回到「未登记即放行」。确定删除？</p>
      <template #footer>
        <a-button :disabled="deletingBusy" @click="deleting = null">取消</a-button>
        <a-button type="primary" status="danger" :loading="deletingBusy" @click="confirmDelete">确认删除</a-button>
      </template>
    </a-modal>

    <!-- 播放：直接复用播放控制台（直连 app/stream 模式，只保留视频探针） -->
    <PlayConsoleLinked
      v-model:visible="playerVisible"
      v-model:display-mode="player.displayMode"
      :channel="null"
      :pull-proxy="pushIngestPlayback"
      :open-seq="playerSeq"
    />
  </section>
</template>

<style scoped>
.push-ingest-panel {
  display: flex;
  flex-direction: column;
  gap: 12px;
  min-height: 0;
}

/* 按钮文案在「刷新」与「刷新（10s）」之间切换，不锁宽度会每十秒抖一下 */
.push-ingest-refresh {
  justify-content: center;
  min-width: 104px;
}

.push-ingest-name {
  overflow: hidden;
  text-overflow: ellipsis;
  font-weight: 500;
  white-space: nowrap;
}

.push-ingest-name.is-empty {
  color: var(--zlm-text-3);
}

.push-ingest-url {
  display: flex;
  gap: 8px;
  align-items: center;
  min-width: 0;
}

.push-ingest-url code {
  flex: 1;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.push-ingest-url.subtle-row code {
  color: var(--zlm-text-3);
}

/* 推流中：绿点 + 主文字色；未推流/停用保持灰，避免整列花掉 */
.push-ingest-state {
  display: flex;
  gap: 6px;
  align-items: center;
  color: var(--zlm-text-3);
}

.push-ingest-state.is-live {
  color: var(--zlm-success-600);
}

.push-ingest-state.is-off {
  color: var(--zlm-text-3);
}

.push-ingest-state__dot {
  width: 6px;
  height: 6px;
  background: currentcolor;
  border-radius: 50%;
}

.push-ingest-panel__pagination {
  display: flex;
  justify-content: flex-end;
}

.push-ingest-panel__error {
  display: flex;
  gap: 12px;
  align-items: center;
  padding: 8px 12px;
  color: var(--zlm-danger);
  background: var(--zlm-danger-soft);
  border-radius: 8px;
}

.push-ingest-form-grid {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}

/* 两个媒体开关并排，和 App/Stream 同一套栅格 */
.push-ingest-switches {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 12px;
}

.subtle {
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: var(--zlm-fs-caption);
  color: var(--zlm-text-3);
  white-space: nowrap;
}

@media (width <= 700px) {
  .push-ingest-form-grid {
    grid-template-columns: 1fr;
  }
}
</style>
