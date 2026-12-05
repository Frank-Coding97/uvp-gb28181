<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from "vue";
import { Message } from "@arco-design/web-vue";
import { ClipboardCopy, KeyRound, Pencil, Plus, RefreshCw, Trash2 } from "lucide-vue-next";
import {
  createZLMPushIngest,
  deleteZLMPushIngest,
  listZLMPushIngests,
  resetZLMPushIngestSecret,
  updateZLMPushIngest,
  type ZLMPushIngest,
  type ZLMPushIngestPage
} from "@/api/gb28181-zlm-push-ingest";
import type { MediaNodeCatalogNode } from "@/store/modules/media-workbench";
import { hasPermission } from "@/hooks/usePermission";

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
// 自动刷新：与拉流代理同一套（刷新按钮上走 10 秒倒计时）
// ⛔ 别改回静默轮询；弹窗开着时必须停表，否则会把正在编辑的那一行换掉。
// ---------------------------------------------------------------------------
const AUTO_REFRESH_SECONDS = 10;
const refreshCountdown = ref(AUTO_REFRESH_SECONDS);
let pollTimer: ReturnType<typeof setInterval> | null = null;

const autoRefreshPaused = computed(() => !props.active || form.visible || editing.value !== null || deleting.value !== null);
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
  name: ""
});
const editing = ref<ZLMPushIngest | null>(null);
const editForm = reactive({ saving: false, name: "", enabled: true });
const deleting = ref<ZLMPushIngest | null>(null);
const deletingBusy = ref(false);
const resetting = ref<ZLMPushIngest | null>(null);
const resettingBusy = ref(false);

function openCreate() {
  form.nodeId = filters.nodeId ?? (props.nodes.length === 1 ? props.nodes[0].id : undefined);
  form.app = "live";
  form.stream = "";
  form.name = "";
  form.visible = true;
}

async function submitCreate() {
  if (!form.nodeId) {
    Message.warning("先选择节点");
    return;
  }
  if (!form.stream.trim()) {
    Message.warning("请填写 Stream");
    return;
  }
  form.saving = true;
  try {
    const response = await createZLMPushIngest({
      nodeId: form.nodeId,
      app: form.app.trim() || undefined,
      stream: form.stream.trim(),
      name: form.name.trim() || undefined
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
}

async function submitEdit() {
  const record = editing.value;
  if (!record) return;
  editForm.saving = true;
  try {
    const response = await updateZLMPushIngest(record.id, { name: editForm.name.trim(), enabled: editForm.enabled });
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

async function toggleEnabled(record: ZLMPushIngest, enabled: boolean) {
  try {
    const response = await updateZLMPushIngest(record.id, { name: record.name, enabled });
    if (response.code !== 0) throw new Error(response.message || "操作失败");
    Message.success(enabled ? "已启用" : "已停用，这路推流会被拒绝");
    await load();
  } catch (error) {
    Message.error(error instanceof Error ? error.message : "操作失败");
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

    <a-table
      :data="rows"
      :loading="loading"
      :pagination="false"
      row-key="id"
      class="uvp-data-table push-ingest-panel__table"
      :scroll="{ x: 1180, y: '100%' }"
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
        <a-table-column title="启用" :width="80" align="center">
          <template #cell="{ record }">
            <a-switch
              size="small"
              :model-value="record.enabled"
              :disabled="!canManage"
              @change="toggleEnabled(record, $event as boolean)"
            />
          </template>
        </a-table-column>
        <a-table-column title="创建时间" :width="150">
          <template #cell="{ record }">{{ formatCreatedAt(record.createdAt) }}</template>
        </a-table-column>
        <a-table-column title="操作" :width="210" fixed="right">
          <template #cell="{ record }">
            <div v-if="canManage" class="uvp-table-actions">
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
            </div>
            <span v-else class="subtle">只读</span>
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
      <a-alert type="info" class="push-ingest-hint">
        推流接入不需要在媒体服务器上创建任何东西：ZLM 本来就在监听推流端口，这里只是把地址和密钥发给你。
      </a-alert>
      <a-form :model="form" layout="vertical">
        <a-form-item label="节点" required extra="地址里的 IP 与端口取自这个节点。">
          <a-select v-model="form.nodeId" placeholder="选择节点" :options="nodeOptions" />
        </a-form-item>
        <div class="push-ingest-form-grid">
          <a-form-item label="App" extra="留空按 live 处理。">
            <a-input v-model="form.app" placeholder="live" allow-clear />
          </a-form-item>
          <a-form-item label="Stream" required extra="推流方要推到的流 ID。">
            <a-input v-model="form.stream" placeholder="camera-01" allow-clear />
          </a-form-item>
        </div>
        <a-form-item label="备注" extra="选填，例如「三楼会议室 NVR」。">
          <a-input v-model="form.name" placeholder="谁在推这路流" allow-clear />
        </a-form-item>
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

.push-ingest-hint {
  margin-bottom: 12px;
}

.push-ingest-form-grid {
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
