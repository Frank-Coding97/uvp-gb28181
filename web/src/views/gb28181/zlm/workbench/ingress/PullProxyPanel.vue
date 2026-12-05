<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from "vue";
import { Message } from "@arco-design/web-vue";
import { CircleStop, Pencil, Play, Plus, RefreshCw, Trash2 } from "lucide-vue-next";

import {
  createPullProxy,
  deletePullProxy,
  listPullProxies,
  setPullProxyEnabled,
  startPullProxyStream,
  stopPullProxyStream,
  updatePullProxy,
  type PullProxyItem,
  type PullProxyListQuery,
  type PullProxyNoneReader,
  type PullProxyPage,
  type PullProxyUpdateRequest
} from "@/api/gb28181-zlm-pull-proxy";
import type { MediaNodeCatalogNode } from "@/store/modules/media-workbench";
import type { PlaybackConsoleDisplayMode } from "@/store/modules/playback-console";
import { hasPermission } from "@/hooks/usePermission";

import { formatZLMByteRate, formatZLMDuration, zlmErrorPresentation } from "../../components/zlmFormatters";
import PlayConsoleLinked, { type PullProxyPlayback } from "../../../components/PlayConsoleLinked.vue";

const props = withDefaults(
  defineProps<{
    active?: boolean;
    nodes?: readonly MediaNodeCatalogNode[];
  }>(),
  { active: true, nodes: () => [] }
);

interface SourceTemplate {
  key: string;
  label: string;
  /** 卡片上的厂商缩写，两个海康版本靠下方名称区分 */
  abbr: string;
  /** 亮色下的品牌色：缩写、选中边框用它 */
  brand: string;
  /** 暗色下用的品牌色（同色相提亮，保证在深底上有对比度） */
  brandDark: string;
  /** 地址路径：{ch} 通道号、{ch2} 两位补零通道号；
   *  含 {user}/{pass} 时凭据写在路径里（雄迈系），不再用 user:pass@ 前缀。
   *  自定义没有固定路径，由用户直接填完整地址。 */
  path?: string;
  /** 凭据是否嵌在路径参数里（雄迈这类把 user/password 写进 query 的固件） */
  authInPath?: boolean;
  /** 单通道机型（TP-LINK、天视通）没有通道概念，隐藏通道号字段 */
  channel?: boolean;
  /** 悬停说明：密码规则这类最容易填错又最难自查的点，做成 title 不占版面 */
  hint?: string;
}

/** 常用安防厂家模板：用户只填 IP / 端口 / 账号 / 密码，路径自动拼。 */
const sourceTemplates: SourceTemplate[] = [
  { key: "custom", label: "自定义", abbr: "自", brand: "#4e5561", brandDark: "#a3aebd" },
  {
    key: "hik-new",
    label: "海康（新版）",
    abbr: "HK",
    brand: "#d81e06",
    brandDark: "#ff6f5e",
    path: "/Streaming/Channels/{ch}01"
  },
  {
    key: "hik-old",
    label: "海康（老版）",
    abbr: "HK",
    brand: "#a8201a",
    brandDark: "#e8736a",
    path: "/h264/ch{ch}/main/av_stream"
  },
  {
    key: "dahua",
    label: "大华",
    abbr: "DH",
    brand: "#1a5fd0",
    brandDark: "#6fa6ff",
    path: "/cam/realmonitor?channel={ch}&subtype=0"
  },
  { key: "uniview", label: "宇视", abbr: "YS", brand: "#0f8b8d", brandDark: "#4ed3d5", path: "/media/video{ch}" },
  { key: "tiandy", label: "天地伟业", abbr: "TD", brand: "#c2740a", brandDark: "#f2b055", path: "/{ch}/1" },
  {
    key: "tplink",
    label: "TP-LINK/水星",
    abbr: "TP",
    brand: "#00a0e9",
    brandDark: "#5cc6f5",
    path: "/stream1",
    channel: false,
    hint: "TP-LINK 与水星同属普联，路径一致。出厂 RTSP 默认关闭且没有密码，需先在 App 里设置本地密码并开启 RTSP"
  },
  {
    key: "xm",
    label: "雄迈",
    abbr: "XM",
    brand: "#d4622a",
    brandDark: "#f59260",
    path: "/user={user}&password={pass}&channel={ch}&stream=0.sdp?",
    authInPath: true,
    hint: "账号密码写在路径里（XMEye/iCSee 及大量贴牌机）。密码不要含 & 和 ?，会把地址截断"
  },
  {
    key: "topsee",
    label: "天视通",
    abbr: "TS",
    brand: "#6d5bd0",
    brandDark: "#a897f0",
    path: "/mpeg4",
    channel: false,
    hint: "单通道机型，多通道型号路径后缀不同（如 /mpeg4ch2），对不上时改用自定义"
  },
  {
    key: "jovision",
    label: "中维世纪",
    abbr: "ZW",
    brand: "#1f7a8c",
    brandDark: "#5fc0d2",
    path: "/h264/ch{ch2}/main/av_stream"
  },
  { key: "jooan", label: "乔安", abbr: "JA", brand: "#a0522d", brandDark: "#d99669", path: "/{ch}1" },
  {
    key: "ezviz",
    label: "萤石",
    abbr: "EZ",
    brand: "#00b3a4",
    brandDark: "#4ee0d2",
    path: "/ch{ch}/main",
    hint: "密码填机身贴纸上的 6 位验证码，不是萤石 App 的登录密码"
  },
  {
    key: "imou",
    label: "乐橙",
    abbr: "LC",
    brand: "#ff6a00",
    brandDark: "#ffa15c",
    path: "/cam/realmonitor?channel={ch}&subtype=0",
    hint: "密码填设备安全码（机身标签），不是乐橙 App 的登录密码"
  },
  {
    key: "huawei",
    label: "华为好望",
    abbr: "HW",
    brand: "#a30f3c",
    brandDark: "#ef6b91",
    path: "/LiveMedia/ch{ch}/Media1",
    hint: "通道号写 ch1 不是 ch01；子码流把 Media1 换成 Media2"
  }
];

/** 断线重试给中文档位，别让用户对着 -1 猜含义。 */
const retryPresets = [
  { label: "不重试", value: 0 },
  { label: "无限重试", value: -1 },
  { label: "最多 5 次", value: 5 },
  { label: "最多 10 次", value: 10 },
  { label: "最多 20 次", value: 20 }
];

const rtpTypeOptions = [
  { label: "TCP", value: 0 },
  { label: "UDP", value: 1 }
];

const canManage = computed(() => hasPermission("gb28181:zlm:proxy:manage"));

const statusOptions = [
  { label: "全部状态", value: "all" },
  { label: "在线", value: "online" },
  { label: "离线", value: "offline" },
  { label: "已停用", value: "disabled" }
];

const filters = reactive<{ keyword: string; nodeId: number | undefined; status: PullProxyListQuery["status"] }>({
  keyword: "",
  nodeId: undefined,
  status: "all"
});
const page = reactive({ current: 1, pageSize: 10 });
const data = ref<PullProxyPage | null>(null);
const rows = computed(() => data.value?.list ?? []);
const loading = ref(false);
const loadError = ref<unknown>(null);
const errorText = computed(() => zlmErrorPresentation(loadError.value).label);

function query(): PullProxyListQuery {
  return {
    keyword: filters.keyword.trim() || undefined,
    nodeId: filters.nodeId,
    status: filters.status,
    page: page.current,
    pageSize: page.pageSize
  };
}

async function load() {
  if (!props.active) return;
  loading.value = true;
  try {
    const response = await listPullProxies(query());
    if (response.code !== 0 || !response.data) throw new Error(response.message || "拉流代理列表加载失败");
    data.value = response.data;
    loadError.value = null;
  } catch (error) {
    loadError.value = error;
  } finally {
    loading.value = false;
  }
}

function refresh(resetPage = false) {
  if (resetPage) page.current = 1;
  void load();
}

watch(
  () => [filters.keyword, filters.nodeId, filters.status],
  () => refresh(true)
);

watch(
  () => props.active,
  next => {
    if (next) void load();
  }
);

// ---------------------------------------------------------------------------
// 创建 / 编辑
// ---------------------------------------------------------------------------

const form = reactive({
  visible: false,
  editing: null as PullProxyItem | null,
  saving: false,
  /** 给人看的名称，选填。流 ID 是地址指纹，现场分不清谁是谁，所以留这一项 */
  name: "",
  /** 选中的厂家模板 key，默认「自定义」 */
  templateKey: "custom",
  nodeId: undefined as number | undefined,
  sourceUrl: "",
  timeoutSec: 10,
  rtpType: 0,
  /** 新建默认按需拉流：没人看就关，下次有人看再拉，省带宽也省节点资源 */
  noneReader: "ondemand" as PullProxyNoneReader,
  retryCount: 0,
  enableAudio: false,
  enableMp4: false
});

/** 厂家模板下拆开填的几项；切换厂家时保留，只换路径。 */
const endpoint = reactive({
  ip: "",
  port: 554 as number | undefined,
  username: "admin",
  password: "",
  channel: 1 as number | undefined
});

const formTitle = computed(() => (form.editing ? "编辑拉流代理" : "创建拉流代理"));
/** 无人观看策略只有两档，用滑钮表达：开 = 按需拉流，关 = 常驻保流。 */
const onDemandPull = computed({
  get: () => form.noneReader === "ondemand",
  set: (value: boolean) => {
    form.noneReader = value ? "ondemand" : "keep";
  }
});
const activeTemplate = computed(() => sourceTemplates.find(item => item.key === form.templateKey) ?? sourceTemplates[0]);
const generatedStream = computed(() => form.editing?.stream ?? "保存后按地址自动生成");
const nodeOptions = computed(() => props.nodes.map(node => ({ label: node.name || `节点 #${node.id}`, value: node.id })));
const retryOptions = computed(() => {
  const options = [...retryPresets];
  if (!options.some(item => item.value === form.retryCount)) {
    options.push({ label: `最多 ${form.retryCount} 次`, value: form.retryCount });
  }
  return options;
});

/** 通道号两种写法：{ch} 原样，{ch2} 补到两位（中维、华为要求 ch01 这种）。 */
function fillPath(path: string, username: string, password: string): string {
  const channel = String(endpoint.channel ?? 1);
  return path
    .replace("{user}", username)
    .replace("{pass}", password)
    .replace("{ch2}", channel.padStart(2, "0"))
    .replace("{ch}", channel);
}

/** 由 IP/端口/账号/通道拼出的地址；自定义模板直接回用户手填的那串。 */
const builtSourceUrl = computed(() => {
  const template = activeTemplate.value;
  if (!template.path) return form.sourceUrl.trim();
  const ip = endpoint.ip.trim();
  if (!ip) return "";
  const username = endpoint.username.trim();
  const host = `${ip}:${endpoint.port ?? 554}`;
  // 雄迈这类把凭据写在路径参数里，拼在 @ 前面设备不认，且编码了也不认（& ? 必须原样）
  if (template.authInPath) return `rtsp://${host}${fillPath(template.path, username, endpoint.password)}`;
  // 账号密码里可能有 @ : / 等字符，不编码会把 URL 拆坏
  const auth = username
    ? `${encodeURIComponent(username)}${endpoint.password ? `:${encodeURIComponent(endpoint.password)}` : ""}@`
    : "";
  return `rtsp://${auth}${host}${fillPath(template.path, username, endpoint.password)}`;
});

const effectiveSourceUrl = computed(() => (form.editing ? form.sourceUrl : builtSourceUrl.value));

function openCreate() {
  form.editing = null;
  form.name = "";
  form.templateKey = "custom";
  form.nodeId = filters.nodeId ?? props.nodes[0]?.id;
  form.sourceUrl = "";
  form.timeoutSec = 10;
  form.rtpType = 0;
  form.noneReader = "ondemand";
  form.retryCount = 0;
  form.enableAudio = false;
  form.enableMp4 = false;
  endpoint.ip = "";
  endpoint.port = 554;
  endpoint.username = "admin";
  endpoint.password = "";
  endpoint.channel = 1;
  form.visible = true;
}

function openEdit(record: PullProxyItem) {
  form.editing = record;
  form.name = record.name;
  form.nodeId = record.nodeId;
  form.sourceUrl = record.sourceUrl;
  form.timeoutSec = record.timeoutSec;
  form.rtpType = record.rtpType;
  form.noneReader = record.noneReader;
  form.retryCount = record.retryCount;
  form.enableAudio = record.enableAudio;
  form.enableMp4 = record.enableMp4;
  form.visible = true;
}

/** 切到「自定义」时把已拼好的地址带过去，用户接着改，不用从零敲；
 *  切回厂家模板时若还没填 IP，就试着从手填地址里反解出来。 */
function selectTemplate(key: string) {
  if (form.editing) return;
  const generated = builtSourceUrl.value;
  if (key === "custom") {
    if (generated) form.sourceUrl = generated;
  } else if (!endpoint.ip) {
    absorbEndpointFromUrl(form.sourceUrl);
  }
  form.templateKey = key;
}

function absorbEndpointFromUrl(raw: string) {
  const text = raw.trim();
  if (!text) return;
  try {
    const url = new URL(text);
    if (url.hostname) endpoint.ip = url.hostname;
    if (url.port) endpoint.port = Number(url.port);
    if (url.username) endpoint.username = decodeURIComponent(url.username);
    if (url.password) endpoint.password = decodeURIComponent(url.password);
  } catch {
    // 手填的地址不是合法 URL 就保持原样，让用户自己补
  }
}

function validateForm(): string | null {
  // 名称按字符算长度，与后端 utf8.RuneCountInString 一致（一个汉字算 1 个）
  if ([...form.name.trim()].length > 64) return "名称不能超过 64 个字符";
  if (!form.editing) {
    if (!form.nodeId) return "请选择媒体节点";
    if (activeTemplate.value.path && !endpoint.ip.trim()) return "请填写设备 IP";
    // 雄迈这类凭据写在地址参数里：& ? # 会截断地址，且设备不认编码后的写法，只能让用户改密码
    if (activeTemplate.value.authInPath && /[&?#]/.test(endpoint.username + endpoint.password)) {
      return "该厂家的账号密码写在地址里，不能含 & ? # 字符，请先改设备密码";
    }
    const url = effectiveSourceUrl.value;
    if (!url) return "请填写拉流地址";
    if (!/^[a-z][a-z0-9+.-]*:\/\/\S+$/i.test(url)) return "拉流地址必须以 rtsp:// 等协议开头且不能含空格";
  }
  if (form.timeoutSec < 1 || form.timeoutSec > 60) return "超时时间必须在 1-60 秒之间";
  if (form.retryCount < -1 || form.retryCount > 100) return "重试次数必须在 -1（无限）到 100 之间";
  return null;
}

async function submitForm(enable = true) {
  const invalid = validateForm();
  if (invalid) {
    Message.warning(invalid);
    return;
  }
  form.saving = true;
  try {
    if (form.editing) {
      const patch: PullProxyUpdateRequest = {
        name: form.name.trim(),
        timeoutSec: form.timeoutSec,
        rtpType: form.rtpType,
        noneReader: form.noneReader,
        retryCount: form.retryCount,
        enableAudio: form.enableAudio,
        enableMp4: form.enableMp4
      };
      const response = await updatePullProxy(form.editing.id, patch);
      if (response.code !== 0) throw new Error(response.message || "保存失败");
      Message.success("配置已保存");
    } else {
      const response = await createPullProxy({
        name: form.name.trim() || undefined,
        nodeId: form.nodeId!,
        sourceUrl: effectiveSourceUrl.value,
        timeoutSec: form.timeoutSec,
        rtpType: form.rtpType,
        noneReader: form.noneReader,
        retryCount: form.retryCount,
        enableAudio: form.enableAudio,
        enableMp4: form.enableMp4,
        enabled: enable
      });
      if (response.code !== 0 || !response.data) throw new Error(response.message || "创建失败");
      Message.success(`代理已创建：${response.data.stream}`);
    }
    form.visible = false;
    refresh();
  } catch (error) {
    Message.error(zlmErrorPresentation(error).label);
  } finally {
    form.saving = false;
  }
}

// ---------------------------------------------------------------------------
// 启停 / 删除
// ---------------------------------------------------------------------------

/** 行内开关的并发锁：滑钮切到一半要禁用，否则连点会发两次相反请求。
    同一行有三个开关（启用 / 音频 / 录制），用「哪一行哪个开关」定位，互不干扰。 */
type RowToggleField = "enabled" | "audio" | "mp4";
const toggling = ref<{ id: number; field: RowToggleField } | null>(null);
const isToggling = (id: number, field: RowToggleField) => toggling.value?.id === id && toggling.value?.field === field;

async function toggleEnabled(record: PullProxyItem) {
  if (toggling.value !== null) return;
  toggling.value = { id: record.id, field: "enabled" };
  try {
    const response = await setPullProxyEnabled(record.id, !record.enabled);
    if (response.code !== 0) throw new Error(response.message || "操作失败");
    Message.success(record.enabled ? "已停用，代理已从节点移除" : "已启用，正在重新拉流");
    refresh();
  } catch (error) {
    Message.error(zlmErrorPresentation(error).label);
  } finally {
    toggling.value = null;
  }
}

/**
 * 表格上直接切音频 / 录制。
 *
 * ⛔ 更新接口是「整份可编辑配置替换」而不是局部补丁（后端按值比较判是否重建），
 * 只传被改的那一项会把超时、传输模式等清零后被校验打回 ⇒ 必须带上当前全部值。
 */
async function toggleMedia(record: PullProxyItem, field: "audio" | "mp4") {
  if (toggling.value !== null) return;
  toggling.value = { id: record.id, field };
  const nextAudio = field === "audio" ? !record.enableAudio : record.enableAudio;
  const nextMp4 = field === "mp4" ? !record.enableMp4 : record.enableMp4;
  try {
    const response = await updatePullProxy(record.id, {
      // ⛔ 名称必须带上：更新接口是整份可编辑配置替换，漏传会被写空
      name: record.name,
      timeoutSec: record.timeoutSec,
      rtpType: record.rtpType,
      noneReader: record.noneReader,
      retryCount: record.retryCount,
      enableAudio: nextAudio,
      enableMp4: nextMp4
    });
    if (response.code !== 0) throw new Error(response.message || "操作失败");
    const name = field === "audio" ? "音频" : "录制";
    const on = field === "audio" ? nextAudio : nextMp4;
    Message.success(`${on ? "已开启" : "已关闭"}${name}${record.enabled ? "，代理已重建" : ""}`);
    refresh();
  } catch (error) {
    Message.error(zlmErrorPresentation(error).label);
  } finally {
    toggling.value = null;
  }
}

const deleting = ref<PullProxyItem | null>(null);
const deleteBusy = ref(false);

async function confirmDelete() {
  if (!deleting.value) return;
  deleteBusy.value = true;
  try {
    const response = await deletePullProxy(deleting.value.id);
    if (response.code !== 0) throw new Error(response.message || "删除失败");
    Message.success("已删除");
    deleting.value = null;
    refresh();
  } catch (error) {
    Message.error(zlmErrorPresentation(error).label);
  } finally {
    deleteBusy.value = false;
  }
}

// ---------------------------------------------------------------------------
// 播放：直接复用播放控制台（拉流代理模式）
//
// 代理没有设备/通道，地址由列表直接给出，所以控制台只开「视频探针」一栏；
// 云台与画面设置对它不适用，已在控制台内部按 pull 模式关掉。
// ---------------------------------------------------------------------------

const player = reactive({
  visible: false,
  record: null as PullProxyItem | null,
  /**
   * 大窗 / 小窗。⛔ 控制台的小窗按钮只是 `emit("update:displayMode")`，
   * 状态由宿主持有 —— 不接这个 v-model，点小窗就什么都不会发生。
   */
  displayMode: "expanded" as PlaybackConsoleDisplayMode
});

/** 每次点播放自增：同一个代理连点两次也要重新开播（控制台按它重置会话）。 */
const playerSeq = ref(0);

const pullProxyPlayback = computed<PullProxyPlayback | null>(() => {
  const record = player.record;
  if (!record) return null;
  return {
    id: record.id,
    name: record.name,
    stream: record.stream,
    app: record.app,
    nodeId: record.nodeId,
    nodeName: record.nodeName,
    enableAudio: record.enableAudio,
    playbackUrls: record.playbackUrls,
    // 侧栏「拉流配置」要展示的配置项：只读快照，改配置仍回列表页
    sourceUrl: record.sourceUrl,
    rtpType: record.rtpType,
    timeoutSec: record.timeoutSec,
    retryCount: record.retryCount,
    noneReader: record.noneReader,
    enableMp4: record.enableMp4
  };
});

/** 正在停止 / 正在启动的代理 id（同一时刻只允许一个，避免连点把流拉来拉去）。 */
const streamBusy = ref<{ id: number; action: "stop" | "start" } | null>(null);

/**
 * 停止这路流：断开所有观看者（包括第三方播放器），配置保留。
 *
 * ⛔ 后端做的是「删掉 ZLM 侧代理对象」而不是关流：代理对象没了 present=false，
 *    播放器下次来要地址会触发 on_stream_not_found 自动按配置重建，所以停了还能再播。
 */
async function stopStream(record: PullProxyItem) {
  if (streamBusy.value !== null) return;
  streamBusy.value = { id: record.id, action: "stop" };
  try {
    const response = await stopPullProxyStream(record.id);
    if (response.code !== 0) throw new Error(response.message || "操作失败");
    // 停的正是自己正在看的那路：控制台里流已经断了，留着只会显示离线
    if (player.record?.id === record.id) closePlayer();
    Message.success("已停止，观看者已断开");
    refresh();
  } catch (error) {
    Message.error(zlmErrorPresentation(error).label);
  } finally {
    streamBusy.value = null;
  }
}

function openPlayer(record: PullProxyItem) {
  // 停用 / 没拉起来时不开控制台：播放器只会停在等首帧，用户以为卡了
  if (!record.enabled) {
    Message.warning("代理已停用，启用后才能播放。");
    return;
  }
  // 没拉起来、或者代理对象在但最近一次拉流失败（status != 0）都先让后端拉起。
  // ⛔ 别直接开控制台：播放器只会停在等首帧，用户以为卡了。
  if (!record.present || !record.online) {
    void restartAndPlay(record);
    return;
  }
  player.record = record;
  player.visible = true;
  playerSeq.value += 1;
}

/** 停止之后点播放：先让后端把这路流拉起来，出流了再开控制台。 */
async function restartAndPlay(record: PullProxyItem) {
  if (streamBusy.value !== null) return;
  streamBusy.value = { id: record.id, action: "start" };
  try {
    const response = await startPullProxyStream(record.id);
    if (response.code !== 0) throw new Error(response.message || "拉流失败");
    const started = response.data;
    // ⛔ 后端已经等过首帧（最多 3 秒）。还没出流就开控制台，播放器握手必然失败，
    //    用户看到的是「点播未完成 / websocketError」，比一句提示更难懂。
    if (started && !started.online) {
      Message.warning("拉流还没就绪，稍等一下再点播放。");
      refresh();
      return;
    }
    // 用后端刚返回的运行态开控制台：地址与状态都是此刻的，别用列表里的旧行
    player.record = started ?? record;
    player.visible = true;
    playerSeq.value += 1;
  } catch (error) {
    // 源相机不通、节点离线都会走到这里，提示「拉流失败」比「当前没有拉流」更准确
    Message.error(zlmErrorPresentation(error).label);
  } finally {
    streamBusy.value = null;
  }
}

function closePlayer() {
  // 先清记录再关：控制台随之卸载播放器、断掉媒体连接
  player.record = null;
  player.visible = false;
  // 小窗状态不跨会话：下次点播放必须从大窗开始
  player.displayMode = "expanded";
}

const playerVisible = computed({
  get: () => player.visible,
  set: (value: boolean) => {
    if (value) {
      // 每次开播都从大窗开始：上一个代理缩成小窗的状态不该留给下一个
      player.displayMode = "expanded";
      player.visible = true;
    } else closePlayer();
  }
});

async function copyText(text: string) {
  try {
    if (navigator.clipboard && window.isSecureContext) {
      await navigator.clipboard.writeText(text);
    } else {
      // http + 局域网 IP 不是安全上下文，navigator.clipboard 不可用。
      const textarea = document.createElement("textarea");
      textarea.value = text;
      textarea.style.position = "fixed";
      textarea.style.opacity = "0";
      document.body.appendChild(textarea);
      textarea.select();
      document.execCommand("copy");
      document.body.removeChild(textarea);
    }
    Message.success("已复制");
  } catch {
    Message.error("复制失败，请手动选中复制");
  }
}

// ---------------------------------------------------------------------------
// 展示辅助
// ---------------------------------------------------------------------------

function statusTag(record: PullProxyItem): { text: string; color: string } {
  if (!record.enabled) return { text: "已停用", color: "gray" };
  if (record.online) return { text: "在线", color: "green" };
  if (!record.present) return { text: "未拉流", color: "orange" };
  return { text: "拉流失败", color: "red" };
}

function noneReaderText(value: PullProxyNoneReader): string {
  return value === "ondemand" ? "按需拉流" : "常驻保流";
}

/** 运行列第二行：码率 · 观看数。列很窄，截断时靠 title 看全。 */
function runSummary(record: PullProxyItem): string {
  return record.present ? `${formatZLMByteRate(record.bytesSpeed)} · ${record.readerCount} 观看` : "当前无拉流";
}

function formatCreatedAt(value: number): string {
  if (!value) return "—";
  const date = new Date(value);
  const pad = (input: number) => String(input).padStart(2, "0");
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

function changePage(next: number) {
  page.current = next;
  void load();
}

function changePageSize(size: number) {
  page.pageSize = size;
  page.current = 1;
  void load();
}

// ---------------------------------------------------------------------------
// 自动刷新：刷新按钮上走 10 秒倒计时
//
// ⛔ 别改回「静默轮询」：按钮上看不出下一次什么时候刷，用户刚手动刷完又会被刷一次。
// ⛔ 弹窗（创建/编辑、播放控制台）开着时必须停表：自动刷新会把用户正在操作的那一行换掉，
//    播放控制台手里的 record 也随之失效。
// ---------------------------------------------------------------------------
const AUTO_REFRESH_SECONDS = 10;
const refreshCountdown = ref(AUTO_REFRESH_SECONDS);
let pollTimer: ReturnType<typeof setInterval> | null = null;

const autoRefreshPaused = computed(() => !props.active || form.visible || player.visible);
const refreshButtonLabel = computed(() => (autoRefreshPaused.value ? "刷新" : `刷新（${refreshCountdown.value}s）`));
const refreshButtonAriaLabel = computed(() =>
  autoRefreshPaused.value ? "刷新拉流代理列表" : `刷新拉流代理列表，自动刷新倒计时 ${refreshCountdown.value} 秒`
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
  // 上一拍还在飞就跳过这一拍：叠在一起只会让两张表的行互相覆盖
  if (loading.value) return;
  void load();
}

function scheduleAutoRefresh() {
  clearPollTimer();
  refreshCountdown.value = AUTO_REFRESH_SECONDS;
  if (autoRefreshPaused.value) return;
  pollTimer = setInterval(tickRefreshCountdown, 1_000);
}

/** 手动刷新：先请求，再把倒计时重置回 10 秒，否则刚点完一两秒又被自动刷一次。 */
function handleManualRefresh() {
  refresh();
  scheduleAutoRefresh();
}

watch(autoRefreshPaused, scheduleAutoRefresh);

onMounted(() => {
  void load();
  scheduleAutoRefresh();
});

onBeforeUnmount(clearPollTimer);
</script>

<template>
  <section class="pull-proxy-panel">
    <s-layout-search class="pull-proxy-search">
      <template #fields>
        <a-input
          v-model="filters.keyword"
          allow-clear
          placeholder="搜索名称、流 ID 或拉流地址"
          style="width: 300px"
          @press-enter="refresh(true)"
        />
        <a-select v-model="filters.nodeId" allow-clear placeholder="全部节点" style="width: 180px" :options="nodeOptions" />
        <a-select v-model="filters.status" style="width: 150px" :options="statusOptions" />
      </template>
      <template #extra>
        <a-button
          class="uvp-page-action-btn uvp-refresh-btn pull-proxy-refresh"
          :loading="loading"
          :aria-label="refreshButtonAriaLabel"
          @click="handleManualRefresh"
        >
          <template #icon><RefreshCw :size="14" /></template>
          {{ refreshButtonLabel }}
        </a-button>
        <a-button v-if="canManage" class="uvp-page-action-btn uvp-create-btn" type="primary" @click="openCreate">
          <template #icon><Plus :size="14" /></template>
          创建拉流代理
        </a-button>
      </template>
    </s-layout-search>

    <div v-if="loadError" class="pull-proxy-panel__error" role="alert">
      <span>{{ errorText }}</span>
      <a-button size="small" @click="refresh()">重新加载</a-button>
    </div>

    <a-table
      :data="rows"
      :loading="loading"
      :pagination="false"
      row-key="id"
      class="uvp-data-table pull-proxy-panel__table"
      :scroll="{ x: 1640, y: '100%' }"
    >
      <template #columns>
        <a-table-column title="名称" :width="150">
          <template #cell="{ record }">
            <div class="pull-proxy-name" :class="{ 'is-empty': !record.name }" :title="record.name || '未命名'">
              {{ record.name || "未命名" }}
            </div>
            <code class="subtle" :title="record.stream">{{ record.stream }}</code>
          </template>
        </a-table-column>
        <a-table-column title="拉流地址" :width="300" ellipsis tooltip>
          <template #cell="{ record }">
            <code>{{ record.sourceUrl || "—" }}</code>
          </template>
        </a-table-column>
        <a-table-column title="节点" :width="140" ellipsis>
          <template #cell="{ record }">{{ record.nodeName || `#${record.nodeId}` }}</template>
        </a-table-column>
        <!-- 管理员能看见多个部门的配置，只给 id 认不出是谁的 -->
        <a-table-column title="归属部门" :width="120" ellipsis tooltip>
          <template #cell="{ record }">{{ record.ownerDeptName || "—" }}</template>
        </a-table-column>
        <a-table-column title="状态" :width="130">
          <template #cell="{ record }">
            <a-tag :color="statusTag(record).color">{{ statusTag(record).text }}</a-tag>
            <div class="subtle">{{ noneReaderText(record.noneReader) }}</div>
          </template>
        </a-table-column>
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
              :model-value="record.enableMp4"
              :loading="isToggling(record.id, 'mp4')"
              :disabled="!canManage || toggling !== null"
              @change="toggleMedia(record, 'mp4')"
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
              @change="toggleEnabled(record)"
            />
          </template>
        </a-table-column>
        <a-table-column title="运行" :width="140">
          <template #cell="{ record }">
            <div>{{ record.present ? formatZLMDuration(record.liveSecs) : "—" }}</div>
            <div class="subtle" :title="runSummary(record)">{{ runSummary(record) }}</div>
          </template>
        </a-table-column>
        <a-table-column title="创建时间" :width="150">
          <template #cell="{ record }">{{ formatCreatedAt(record.createdAt) }}</template>
        </a-table-column>
        <a-table-column title="操作" :width="260" fixed="right">
          <template #cell="{ record }">
            <div class="uvp-table-actions">
              <a-link class="uvp-table-action uvp-table-action--play" @click="openPlayer(record)">
                <template #icon><Play :size="14" /></template>
                <span>播放</span>
              </a-link>
              <!-- 流在 ZLM 上活着才给「停止」：断了之后没什么可停的 -->
              <a-link
                v-if="canManage && record.present"
                class="uvp-table-action uvp-table-action--stop"
                @click="stopStream(record)"
              >
                <template #icon><CircleStop :size="14" /></template>
                <span>停止</span>
              </a-link>
              <template v-if="canManage">
                <a-link class="uvp-table-action uvp-table-action--edit" @click="openEdit(record)">
                  <template #icon><Pencil :size="14" /></template>
                  <span>编辑</span>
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

    <div class="pull-proxy-panel__pagination uvp-pagination-bar">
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

    <!-- 创建 / 编辑 -->
    <a-modal v-model:visible="form.visible" :title="formTitle" :width="720" unmount-on-close modal-class="uvp-system-dialog">
      <a-form :model="form" layout="vertical" class="pull-proxy-form">
        <!-- 名称放最前：先给这路流一个能认出来的名字，后面填地址时心里有数 -->
        <a-form-item label="名称" extra="选填，例如「大门口 4G 球机」。不填时列表显示流 ID。">
          <a-input v-model="form.name" :max-length="64" show-word-limit placeholder="给这路流起个名字" allow-clear />
        </a-form-item>

        <!-- 第一行：厂家模板卡片（自定义排第一且默认选中） -->
        <a-form-item v-if="!form.editing" label="厂家模板">
          <div class="pull-proxy-templates">
            <button
              v-for="template in sourceTemplates"
              :key="template.key"
              type="button"
              class="pull-proxy-templates__card"
              :class="{ 'is-active': form.templateKey === template.key }"
              :style="`--tpl-light:${template.brand};--tpl-dark:${template.brandDark}`"
              :title="template.hint || template.label"
              @click="selectTemplate(template.key)"
            >
              <span class="pull-proxy-templates__glyph">{{ template.abbr }}</span>
              <span class="pull-proxy-templates__label">{{ template.label }}</span>
              <svg
                v-if="form.templateKey === template.key"
                class="pull-proxy-templates__check"
                viewBox="0 0 24 24"
                fill="none"
                stroke="currentColor"
                stroke-width="2.6"
                stroke-linecap="round"
                stroke-linejoin="round"
                aria-hidden="true"
              >
                <path d="M5 12.5l4.4 4.4L19 7.6" />
              </svg>
            </button>
          </div>
        </a-form-item>

        <!-- 编辑：源地址不可改 -->
        <a-form-item v-if="form.editing" label="拉流地址">
          <a-input :model-value="form.sourceUrl" readonly />
        </a-form-item>

        <!-- 自定义：直接填完整地址 -->
        <a-form-item v-else-if="form.templateKey === 'custom'" label="拉流地址">
          <a-input v-model="form.sourceUrl" placeholder="rtsp://用户名:密码@192.168.1.64:554/..." allow-clear />
        </a-form-item>

        <!-- 厂家模板：填 IP / 端口 / 账号，地址自动生成 -->
        <template v-else>
          <div
            class="pull-proxy-form__row"
            :class="activeTemplate.channel === false ? 'pull-proxy-form__row--host2' : 'pull-proxy-form__row--host'"
          >
            <a-form-item label="设备 IP">
              <a-input v-model="endpoint.ip" placeholder="192.168.1.64" />
            </a-form-item>
            <a-form-item label="端口">
              <a-input-number v-model="endpoint.port" :min="1" :max="65535" hide-button placeholder="554" />
            </a-form-item>
            <a-form-item v-if="activeTemplate.channel !== false" label="通道号">
              <a-input-number v-model="endpoint.channel" :min="1" :max="64" />
            </a-form-item>
          </div>
          <div class="pull-proxy-form__row">
            <a-form-item label="用户名">
              <a-input v-model="endpoint.username" placeholder="admin" />
            </a-form-item>
            <a-form-item label="密码">
              <a-input-password v-model="endpoint.password" placeholder="设备登录密码" />
            </a-form-item>
          </div>
          <a-form-item label="生成的拉流地址">
            <a-input :model-value="builtSourceUrl" readonly placeholder="填写设备 IP 后自动生成">
              <template #suffix>
                <a-link v-if="builtSourceUrl" class="pull-proxy-form__copy" @click="copyText(builtSourceUrl)">复制</a-link>
              </template>
            </a-input>
          </a-form-item>
        </template>

        <div v-if="form.editing" class="pull-proxy-form__row">
          <a-form-item label="应用名">
            <a-input model-value="pull" readonly />
          </a-form-item>
          <a-form-item label="流 ID">
            <a-input :model-value="generatedStream" readonly />
          </a-form-item>
        </div>

        <div class="pull-proxy-form__row">
          <a-form-item label="媒体节点">
            <a-select v-model="form.nodeId" placeholder="选择节点" :options="nodeOptions" :disabled="Boolean(form.editing)" />
          </a-form-item>
          <a-form-item label="超时时间（秒）">
            <a-input-number v-model="form.timeoutSec" :min="1" :max="60" />
          </a-form-item>
        </div>

        <div class="pull-proxy-form__row">
          <a-form-item label="流传输模式">
            <a-select v-model="form.rtpType" :options="rtpTypeOptions" />
          </a-form-item>
          <a-form-item label="断线重试">
            <a-select v-model="form.retryCount" :options="retryOptions" />
          </a-form-item>
        </div>

        <div class="pull-proxy-form__row pull-proxy-form__row--switches">
          <a-form-item label="无人观看时按需拉流">
            <a-switch v-model="onDemandPull" />
          </a-form-item>
          <a-form-item label="开启音频">
            <a-switch v-model="form.enableAudio" />
          </a-form-item>
          <a-form-item label="开启录制">
            <a-switch v-model="form.enableMp4" />
          </a-form-item>
        </div>
      </a-form>

      <template #footer>
        <a-button @click="form.visible = false">取消</a-button>
        <a-button :loading="form.saving" @click="submitForm(false)">
          {{ form.editing ? "保存" : "仅保存" }}
        </a-button>
        <a-button v-if="!form.editing" type="primary" :loading="form.saving" @click="submitForm(true)"> 保存并启用 </a-button>
      </template>
    </a-modal>

    <!-- 播放：直接复用播放控制台（拉流代理模式，只保留视频探针） -->
    <PlayConsoleLinked
      v-model:visible="playerVisible"
      v-model:display-mode="player.displayMode"
      :channel="null"
      :pull-proxy="pullProxyPlayback"
      :open-seq="playerSeq"
    />

    <!-- 删除确认 -->
    <a-modal
      :visible="Boolean(deleting)"
      title="删除拉流代理"
      :width="480"
      :ok-loading="deleteBusy"
      ok-text="确认删除"
      :ok-button-props="{ status: 'danger' }"
      unmount-on-close
      modal-class="uvp-system-dialog"
      @ok="confirmDelete"
      @cancel="deleting = null"
    >
      <p v-if="deleting">
        将删除 <strong>{{ deleting.stream }}</strong
        >（{{ deleting.nodeName || `#${deleting.nodeId}` }}）， 删除后第三方播放器手里的地址会立即失效。
      </p>
    </a-modal>
  </section>
</template>

<style scoped>
.pull-proxy-panel {
  display: flex;
  flex-direction: column;
  gap: 10px;
  height: 100%;
  min-height: 0;

  /* 百分比高度在 flex 链路上会有 1px 取整误差（panel scrollHeight 恒比 clientHeight 多 1），
     不挡住的话内容区右侧就长出一条贯穿全高的竖向滚动条。
     表体滚动交给 a-table 的 scroll.y，这里只负责裁掉那 1px。 */
  overflow: hidden;
}

/* 按钮文案在「刷新」与「刷新（10s）」之间切换，不锁宽度会每十秒抖一下 */
.pull-proxy-refresh {
  justify-content: center;
  min-width: 104px;
}

/* 筛选栏一律用 s-layout-search（控件 40px 高、浅底、10px 圆角、聚焦蓝边都在组件里），
   ⛔ 不要在这里再写控件尺寸/配色：页面级规则特异性 0,2,0 会压过组件，
   一旦和 @media 里的 width:100% 叠加，筛选栏就会变成「一行一个控件」。 */
.pull-proxy-panel__error {
  display: flex;
  gap: 12px;
  align-items: center;
  justify-content: space-between;
  padding: 8px 12px;
  font-size: var(--zlm-fs-caption);
  color: var(--zlm-danger-600);
  background: var(--zlm-danger-50);
  border: 1px solid var(--zlm-danger-200);
  border-radius: var(--zlm-radius-md);
}
.pull-proxy-panel__table {
  flex: 1;
  min-height: 0;
}

/* 操作列四个入口并排，宽度卡在临界值时中文会被压成竖排（「地」/「址」各占一行） */
.pull-proxy-panel__table :deep(.uvp-table-action) {
  white-space: nowrap;
}
.pull-proxy-panel__pagination {
  display: flex;
  justify-content: flex-end;
}

/* 名称列的流 ID、状态/运行列的第二行都挂这个类。列宽收紧后必须能截断，
   否则流 ID 会顶出格子把表格撑出横向滚动条（完整值挂在 title 上）。 */
.pull-proxy-panel__table .subtle {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.subtle {
  font-size: var(--zlm-fs-caption);
  color: var(--zlm-text-3);
}

/* 名称列：没填名称时用灰字「未命名」占位，一眼看出该补 */
.pull-proxy-name {
  overflow: hidden;
  text-overflow: ellipsis;
  font-weight: 600;
  color: var(--zlm-text-1);
  white-space: nowrap;
}
.pull-proxy-name.is-empty {
  font-weight: 400;
  color: var(--zlm-text-3);
}

/* 弹窗表单用 a-form layout="vertical"（与节点、设备等页面同一套），
   ⛔ 不要自写 label 字号/颜色：基准页的标签是 14px/620，自写会退成 12px/400。 */
.pull-proxy-form {
  /* Arco 的 .arco-form 自带 width:100%，这里再给 padding 就会多出 4px（content-box）
     顶到弹窗 body 外面，body 因此长出水平滚动条 ⇒ 必须显式 border-box */
  box-sizing: border-box;
  display: block;

  /* 弹窗内容较长（模板卡片 + 两组字段 + 开关），限高滚动避免撑破视口 */
  max-height: 68vh;
  padding: 2px;
  overflow-y: auto;
}
.pull-proxy-form :deep(.arco-form-item) {
  margin-bottom: 12px;
}
.pull-proxy-form :deep(.arco-form-item-extra) {
  margin-top: 4px;
  line-height: 1.45;
}
.pull-proxy-form__row {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 12px;
}
.pull-proxy-form__row--host {
  grid-template-columns: minmax(0, 2fr) minmax(0, 1fr) minmax(0, 1fr);
}

/* 单通道机型没有通道号，两列均分 */
.pull-proxy-form__row--host2 {
  grid-template-columns: minmax(0, 2fr) minmax(0, 1fr);
}
.pull-proxy-form__row--switches {
  grid-template-columns: repeat(3, minmax(0, 1fr));
}
.pull-proxy-form__copy {
  font-size: 12px;
}

/* 厂家模板卡片：一行六张，图标在上、名称在下；选中态换品牌色边框 + 实心图标 */
.pull-proxy-templates {
  display: grid;
  grid-template-columns: repeat(7, minmax(0, 1fr));
  gap: 8px;
  width: 100%;
}

/* ⛔ 卡片底色一律走 color-mix 叠在主题背景上：
   写死浅色 hex 在暗色下会变成一块白板（踩过，「自定义」卡片尤其明显）。 */
.pull-proxy-templates__card {
  --tpl-brand: var(--tpl-light);

  position: relative;
  display: flex;
  flex-direction: column;
  gap: 6px;
  align-items: center;
  min-width: 0;
  padding: 10px 4px 8px;
  font: inherit;
  cursor: pointer;
  background: var(--uvp-search-control-bg);
  border: 1px solid var(--uvp-search-secondary-btn-border);
  border-radius: 10px;
  transition:
    border-color 0.16s ease,
    background-color 0.16s ease,
    box-shadow 0.16s ease;
}
.pull-proxy-templates__card:hover {
  border-color: var(--tpl-brand);
}
.pull-proxy-templates__card.is-active {
  background: color-mix(in srgb, var(--tpl-brand) 8%, var(--uvp-search-control-bg));
  border-color: var(--tpl-brand);
  box-shadow: 0 0 0 2px color-mix(in srgb, var(--tpl-brand) 16%, transparent);
}

/* 厂商缩写块：未选中是品牌色淡底，选中转实心 */
.pull-proxy-templates__glyph {
  display: inline-flex;
  flex: none;
  align-items: center;
  justify-content: center;
  width: 32px;
  height: 32px;
  font-size: 12px;
  font-weight: 700;
  color: var(--tpl-brand);
  letter-spacing: 0.02em;
  background: color-mix(in srgb, var(--tpl-brand) 12%, transparent);
  border-radius: 8px;
}
.pull-proxy-templates__card.is-active .pull-proxy-templates__glyph {
  color: #ffffff;
  background: var(--tpl-brand);
}
.pull-proxy-templates__label {
  max-width: 100%;
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 12px;
  font-weight: 600;
  color: var(--zlm-text-1);
  white-space: nowrap;
}
.pull-proxy-templates__check {
  position: absolute;
  top: 4px;
  right: 4px;
  width: 11px;
  height: 11px;
  color: var(--tpl-brand);
}

/* 暗色：换成同色相提亮的品牌色，否则深红/深蓝在深底上看不清 */

/* ⛔ `:global(父) .子` 这种写法会被 scoped 编译丢掉后半段（只剩 body 选择器），
   必须把整条选择器塞进 :global()。类名是本页独有，不加 scope 属性不会误伤。 */
:global(body[arco-theme="dark"] .pull-proxy-templates__card) {
  --tpl-brand: var(--tpl-dark);
}

/* 输入框沿用 ZLM 各页统一的「搜索控件」外观（白底 / #dce6f2 边框 / 10px 圆角），
   与 NodeForm 同一套 token；不写会退成 Arco 默认的透明边框 + 9px 圆角。 */
.pull-proxy-form :deep(.arco-input-wrapper),
.pull-proxy-form :deep(.arco-input-password),
.pull-proxy-form :deep(.arco-select-view) {
  box-sizing: border-box;
  background: var(--uvp-search-control-bg) !important;
  border-color: var(--uvp-search-secondary-btn-border) !important;
  border-radius: 10px !important;
  box-shadow: var(--uvp-search-control-shadow) !important;
}
.pull-proxy-form :deep(.arco-input-wrapper:focus-within),
.pull-proxy-form :deep(.arco-input-password:focus-within),
.pull-proxy-form :deep(.arco-select-view-focus) {
  border-color: var(--uvp-brand) !important;
  box-shadow: var(--uvp-search-control-focus-shadow) !important;
}

@media (width <= 900px) {
  .pull-proxy-form__row,
  .pull-proxy-form__row--host,
  .pull-proxy-form__row--host2,
  .pull-proxy-form__row--switches {
    grid-template-columns: 1fr;
  }
  .pull-proxy-templates {
    grid-template-columns: repeat(3, minmax(0, 1fr));
  }
}
</style>
