<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from "vue";
import { Message } from "@arco-design/web-vue";
import { Copy, Pencil, Plus, RefreshCw, Trash2, Video } from "lucide-vue-next";

import {
  createPullProxy,
  deletePullProxy,
  listPullProxies,
  setPullProxyEnabled,
  updatePullProxy,
  type PullProxyItem,
  type PullProxyListQuery,
  type PullProxyNoneReader,
  type PullProxyPage,
  type PullProxyUpdateRequest
} from "@/api/gb28181-zlm-pull-proxy";
import type { MediaNodeCatalogNode } from "@/store/modules/media-workbench";
import { hasPermission } from "@/hooks/usePermission";

import { formatZLMByteRate, formatZLMDuration, zlmErrorPresentation } from "../../components/zlmFormatters";

const props = withDefaults(
  defineProps<{
    active?: boolean;
    nodes?: readonly MediaNodeCatalogNode[];
  }>(),
  { active: true, nodes: () => [] }
);

/** 常用安防厂家的 RTSP 地址模板。选中只填格式，用户替换 IP / 账号 / 通道号。 */
const sourceTemplates = [
  { label: "海康（新版）", value: "rtsp://admin:12345@192.168.1.64:554/Streaming/Channels/101" },
  { label: "海康（老版）", value: "rtsp://admin:12345@192.168.1.64:554/h264/ch1/main/av_stream" },
  { label: "大华", value: "rtsp://admin:12345@192.168.1.64:554/cam/realmonitor?channel=1&subtype=0" },
  { label: "宇视", value: "rtsp://admin:12345@192.168.1.64:554/media/video1" },
  { label: "天地伟业", value: "rtsp://admin:12345@192.168.1.64:554/1/1" },
  { label: "自定义", value: "" }
];

const noneReaderOptions = [
  { label: "常驻保流", value: "keep", hint: "没人看也不断开，地址长期可用" },
  { label: "按需拉流", value: "ondemand", hint: "没人看就关流，有人播放时自动重连" }
];

const canManage = computed(() => hasPermission("gb28181:zlm:proxy:manage"));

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

let pollTimer: ReturnType<typeof setInterval> | null = null;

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

onMounted(() => {
  void load();
  pollTimer = setInterval(() => {
    if (props.active && !form.visible && !address.visible && !loading.value) void load();
  }, 8_000);
});

onBeforeUnmount(() => {
  if (pollTimer) clearInterval(pollTimer);
});

// ---------------------------------------------------------------------------
// 创建 / 编辑
// ---------------------------------------------------------------------------

const form = reactive({
  visible: false,
  editing: null as PullProxyItem | null,
  saving: false,
  nodeId: undefined as number | undefined,
  sourceUrl: "",
  timeoutSec: 10,
  rtpType: 0,
  noneReader: "keep" as PullProxyNoneReader,
  retryCount: -1,
  enableAudio: false,
  enableMp4: false,
  enabled: true
});

const formTitle = computed(() => (form.editing ? "编辑拉流代理" : "创建拉流代理"));
const generatedStream = computed(() => form.editing?.stream ?? "保存后按地址自动生成");
const nodeOptions = computed(() => props.nodes.map(node => ({ label: node.name || `节点 #${node.id}`, value: node.id })));

function openCreate() {
  form.editing = null;
  form.nodeId = filters.nodeId ?? props.nodes[0]?.id;
  form.sourceUrl = "";
  form.timeoutSec = 10;
  form.rtpType = 0;
  form.noneReader = "keep";
  form.retryCount = -1;
  form.enableAudio = false;
  form.enableMp4 = false;
  form.enabled = true;
  form.visible = true;
}

function openEdit(record: PullProxyItem) {
  form.editing = record;
  form.nodeId = record.nodeId;
  form.sourceUrl = record.sourceUrl;
  form.timeoutSec = record.timeoutSec;
  form.rtpType = record.rtpType;
  form.noneReader = record.noneReader;
  form.retryCount = record.retryCount;
  form.enableAudio = record.enableAudio;
  form.enableMp4 = record.enableMp4;
  form.enabled = record.enabled;
  form.visible = true;
}

function applyTemplate(value: string) {
  if (value) form.sourceUrl = value;
}

function validateForm(): string | null {
  if (!form.editing) {
    if (!form.nodeId) return "请选择媒体节点";
    if (!/^[a-z][a-z0-9+.-]*:\/\/\S+$/i.test(form.sourceUrl.trim())) return "拉流地址必须以 rtsp:// 等协议开头且不能含空格";
  }
  if (form.timeoutSec < 1 || form.timeoutSec > 60) return "超时时间必须在 1-60 秒之间";
  if (form.retryCount < -1 || form.retryCount > 100) return "重试次数必须在 -1（无限）到 100 之间";
  return null;
}

async function submitForm() {
  const invalid = validateForm();
  if (invalid) {
    Message.warning(invalid);
    return;
  }
  form.saving = true;
  try {
    if (form.editing) {
      const patch: PullProxyUpdateRequest = {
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
        nodeId: form.nodeId!,
        sourceUrl: form.sourceUrl.trim(),
        timeoutSec: form.timeoutSec,
        rtpType: form.rtpType,
        noneReader: form.noneReader,
        retryCount: form.retryCount,
        enableAudio: form.enableAudio,
        enableMp4: form.enableMp4,
        enabled: form.enabled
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

async function toggleEnabled(record: PullProxyItem) {
  try {
    const response = await setPullProxyEnabled(record.id, !record.enabled);
    if (response.code !== 0) throw new Error(response.message || "操作失败");
    Message.success(record.enabled ? "已停用，代理已从节点移除" : "已启用，正在重新拉流");
    refresh();
  } catch (error) {
    Message.error(zlmErrorPresentation(error).label);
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
// 播放地址
// ---------------------------------------------------------------------------

const address = reactive({ visible: false, record: null as PullProxyItem | null });

const addressItems = computed(() => {
  const urls = address.record?.playbackUrls ?? {};
  const labels: Record<string, string> = {
    httpFlv: "HTTP-FLV",
    wsFlv: "WS-FLV",
    hls: "HLS",
    httpsFlv: "HTTPS-FLV",
    httpsHls: "HTTPS-HLS",
    rtsp: "RTSP",
    rtmp: "RTMP"
  };
  return Object.entries(labels)
    .map(([key, label]) => ({ key, label, url: urls[key] }))
    .filter((item): item is { key: string; label: string; url: string } => typeof item.url === "string" && item.url.length > 0);
});

function openAddress(record: PullProxyItem) {
  address.record = record;
  address.visible = true;
}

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
</script>

<template>
  <section class="pull-proxy-panel">
    <div class="pull-proxy-panel__filters">
      <a-input v-model="filters.keyword" placeholder="搜索流 ID 或拉流地址" allow-clear class="pull-proxy-panel__keyword" />
      <a-select
        v-model="filters.nodeId"
        placeholder="全部节点"
        allow-clear
        :options="nodeOptions"
        class="pull-proxy-panel__node"
      />
      <a-select
        v-model="filters.status"
        :options="[
          { label: '全部状态', value: 'all' },
          { label: '在线', value: 'online' },
          { label: '离线', value: 'offline' },
          { label: '已停用', value: 'disabled' }
        ]"
        class="pull-proxy-panel__status"
      />
      <div class="pull-proxy-panel__actions">
        <button type="button" class="uvp-refresh-btn" :disabled="loading" @click="refresh()">
          <RefreshCw :size="14" :class="{ 'is-spinning': loading }" aria-hidden="true" />
          刷新
        </button>
        <a-button v-if="canManage" type="primary" @click="openCreate">
          <template #icon><Plus :size="14" /></template>
          创建拉流代理
        </a-button>
      </div>
    </div>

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
      :scroll="{ x: 1180 }"
    >
      <template #columns>
        <a-table-column title="流 ID" :width="170">
          <template #cell="{ record }">
            <strong>{{ record.stream }}</strong>
            <div class="subtle">{{ record.app }}</div>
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
        <a-table-column title="状态" :width="130">
          <template #cell="{ record }">
            <a-tag :color="statusTag(record).color">{{ statusTag(record).text }}</a-tag>
            <div class="subtle">{{ noneReaderText(record.noneReader) }}</div>
          </template>
        </a-table-column>
        <a-table-column title="运行" :width="170">
          <template #cell="{ record }">
            <div>{{ record.present ? formatZLMDuration(record.liveSecs) : "—" }}</div>
            <div class="subtle">
              {{ record.present ? `${formatZLMByteRate(record.bytesSpeed)} · ${record.readerCount} 观看` : "当前无拉流" }}
            </div>
          </template>
        </a-table-column>
        <a-table-column title="创建时间" :width="150">
          <template #cell="{ record }">{{ formatCreatedAt(record.createdAt) }}</template>
        </a-table-column>
        <a-table-column title="操作" :width="200" fixed="right">
          <template #cell="{ record }">
            <div class="uvp-table-actions">
              <a-link class="uvp-table-action uvp-table-action--view" @click="openAddress(record)">
                <template #icon><Video :size="14" /></template>
                <span>地址</span>
              </a-link>
              <template v-if="canManage">
                <a-link class="uvp-table-action uvp-table-action--edit" @click="openEdit(record)">
                  <template #icon><Pencil :size="14" /></template>
                  <span>编辑</span>
                </a-link>
                <a-link class="uvp-table-action" @click="toggleEnabled(record)">
                  <span>{{ record.enabled ? "停用" : "启用" }}</span>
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
    <a-modal
      v-model:visible="form.visible"
      :title="formTitle"
      :width="640"
      unmount-on-close
      modal-class="uvp-system-dialog"
      :ok-loading="form.saving"
      @ok="submitForm"
    >
      <div class="pull-proxy-form">
        <div class="pull-proxy-form__field">
          <label>拉流地址</label>
          <a-input v-model="form.sourceUrl" placeholder="rtsp://用户名:密码@IP:554/..." :disabled="Boolean(form.editing)" />
          <div v-if="!form.editing" class="pull-proxy-form__templates">
            <span class="subtle">常用模板：</span>
            <a-link v-for="template in sourceTemplates" :key="template.label" @click="applyTemplate(template.value)">
              {{ template.label }}
            </a-link>
          </div>
          <div v-else class="subtle">源地址与流 ID 不可修改；要换地址请删除后重建。</div>
          <div v-if="form.editing" class="subtle">
            修改超时、传输模式、无人观看或音频/录制会重建代理，正在观看的播放器会短暂断开。
          </div>
        </div>

        <div class="pull-proxy-form__row">
          <div class="pull-proxy-form__field">
            <label>应用名</label>
            <a-input model-value="pull" disabled />
          </div>
          <div class="pull-proxy-form__field">
            <label>流 ID</label>
            <a-input :model-value="generatedStream" disabled />
          </div>
        </div>

        <div class="pull-proxy-form__row">
          <div class="pull-proxy-form__field">
            <label>媒体节点</label>
            <a-select v-model="form.nodeId" placeholder="选择节点" :options="nodeOptions" :disabled="Boolean(form.editing)" />
          </div>
          <div class="pull-proxy-form__field">
            <label>超时时间（秒）</label>
            <a-input-number v-model="form.timeoutSec" :min="1" :max="60" />
          </div>
        </div>

        <div class="pull-proxy-form__row">
          <div class="pull-proxy-form__field">
            <label>流传输模式</label>
            <a-radio-group v-model="form.rtpType" type="button">
              <a-radio :value="0">TCP</a-radio>
              <a-radio :value="1">UDP</a-radio>
            </a-radio-group>
          </div>
          <div class="pull-proxy-form__field">
            <label>断线重试</label>
            <a-input-number v-model="form.retryCount" :min="-1" :max="100" />
            <div class="subtle">-1 表示无限重试</div>
          </div>
        </div>

        <div class="pull-proxy-form__field">
          <label>无人观看的处理</label>
          <a-radio-group v-model="form.noneReader" direction="vertical">
            <a-radio v-for="option in noneReaderOptions" :key="option.value" :value="option.value">
              {{ option.label }}
              <span class="subtle">— {{ option.hint }}</span>
            </a-radio>
          </a-radio-group>
        </div>

        <div class="pull-proxy-form__row pull-proxy-form__row--three">
          <div class="pull-proxy-form__field pull-proxy-form__switch">
            <label>启用</label>
            <a-switch v-model="form.enabled" :disabled="Boolean(form.editing)" />
            <div v-if="!form.editing" class="subtle">关闭则只保存配置</div>
          </div>
          <div class="pull-proxy-form__field pull-proxy-form__switch">
            <label>开启音频</label>
            <a-switch v-model="form.enableAudio" />
          </div>
          <div class="pull-proxy-form__field pull-proxy-form__switch">
            <label>开启录制</label>
            <a-switch v-model="form.enableMp4" />
            <div class="subtle">ZLM 本地 MP4，非云端录像</div>
          </div>
        </div>
      </div>
    </a-modal>

    <!-- 播放地址 -->
    <a-modal
      v-model:visible="address.visible"
      title="播放地址"
      :width="620"
      :footer="false"
      unmount-on-close
      modal-class="uvp-system-dialog"
    >
      <div v-if="address.record" class="pull-proxy-address">
        <div class="pull-proxy-address__head">
          <strong>{{ address.record.stream }}</strong>
          <span class="subtle">{{ address.record.nodeName }} · {{ noneReaderText(address.record.noneReader) }}</span>
        </div>
        <div v-if="addressItems.length === 0" class="pull-proxy-address__empty">
          节点未返回可播放地址：请确认节点在线，且 ZLM 已开启对应协议端口。
        </div>
        <div v-for="item in addressItems" :key="item.key" class="pull-proxy-address__row">
          <span class="pull-proxy-address__label">{{ item.label }}</span>
          <code class="pull-proxy-address__url">{{ item.url }}</code>
          <a-link class="uvp-table-action" @click="copyText(item.url)">
            <template #icon><Copy :size="14" /></template>
            <span>复制</span>
          </a-link>
        </div>
      </div>
    </a-modal>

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
}
.pull-proxy-panel__filters {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  align-items: center;
  padding: 10px 12px;
  background: var(--zlm-card);
  border: 1px solid var(--zlm-border);
  border-radius: var(--zlm-radius-lg);
}
.pull-proxy-panel__keyword {
  width: 240px;
}
.pull-proxy-panel__node {
  width: 170px;
}
.pull-proxy-panel__status {
  width: 130px;
}
.pull-proxy-panel__actions {
  display: flex;
  gap: 8px;
  align-items: center;
  margin-left: auto;
}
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
.pull-proxy-panel__pagination {
  display: flex;
  justify-content: flex-end;
}
.subtle {
  font-size: var(--zlm-fs-caption);
  color: var(--zlm-text-3);
}
.is-spinning {
  animation: pull-proxy-spin 0.8s linear infinite;
}

@keyframes pull-proxy-spin {
  to {
    transform: rotate(360deg);
  }
}
.pull-proxy-form {
  display: flex;
  flex-direction: column;
  gap: 14px;
}
.pull-proxy-form__row {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 12px;
}
.pull-proxy-form__row--three {
  grid-template-columns: repeat(3, minmax(0, 1fr));
}
.pull-proxy-form__field {
  display: flex;
  flex-direction: column;
  gap: 6px;
}
.pull-proxy-form__field > label {
  font-size: var(--zlm-fs-caption);
  color: var(--zlm-text-3);
}
.pull-proxy-form__switch {
  flex-flow: row wrap;
  gap: 8px;
  align-items: center;
}
.pull-proxy-form__templates {
  display: flex;
  flex-wrap: wrap;
  gap: 10px;
  align-items: center;
}
.pull-proxy-address {
  display: flex;
  flex-direction: column;
  gap: 10px;
}
.pull-proxy-address__head {
  display: flex;
  flex-direction: column;
  gap: 2px;
}
.pull-proxy-address__row {
  display: flex;
  gap: 10px;
  align-items: center;
}
.pull-proxy-address__label {
  flex: none;
  width: 74px;
  font-size: var(--zlm-fs-caption);
  color: var(--zlm-text-3);
}
.pull-proxy-address__url {
  flex: 1;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.pull-proxy-address__empty {
  padding: 16px;
  font-size: var(--zlm-fs-caption);
  color: var(--zlm-text-3);
  text-align: center;
  background: var(--zlm-fill-2);
  border-radius: var(--zlm-radius-md);
}

@media (width <= 900px) {
  .pull-proxy-form__row {
    grid-template-columns: 1fr;
  }
  .pull-proxy-panel__keyword,
  .pull-proxy-panel__node,
  .pull-proxy-panel__status {
    width: 100%;
  }
  .pull-proxy-panel__actions {
    margin-left: 0;
  }
}
</style>
