<script setup lang="ts">
import { computed, onBeforeUnmount, onMounted, reactive, ref, watch } from "vue";
import { Message } from "@arco-design/web-vue";
import { ArrowDownToLine, ArrowUpFromLine, Plus, RefreshCw, ShieldAlert, Trash2 } from "lucide-vue-next";

import {
  createZLMPullProxy,
  createZLMPushProxy,
  deleteZLMPullProxy,
  deleteZLMPushProxy,
  listZLMPullProxies,
  listZLMPushProxies,
  preflightDeleteZLMPullProxy,
  preflightDeleteZLMPushProxy,
  type ZLMCapabilityState,
  type ZLMPullProxyCreateRequest,
  type ZLMProxy,
  type ZLMProxyDeletePreflight,
  type ZLMProxyDeleteRequest,
  type ZLMProxyListQuery,
  type ZLMProxyPage,
  type ZLMPushProxyCreateRequest
} from "@/api/gb28181-zlm-ingress";
import type { MediaNodeCatalogNode, MediaScope } from "@/store/modules/media-workbench";
import { hasPermission } from "@/hooks/usePermission";

import ProxyForm from "../../ProxyForm.vue";
import ZLMDangerActionDialog from "../../components/ZLMDangerActionDialog.vue";
import { formatZLMByteRate, formatZLMDuration, zlmErrorPresentation } from "../../components/zlmFormatters";
import { useZLMRuntimePolling } from "../../composables/useZLMRuntimePolling";
import {
  ingressCapabilityFromError,
  proxyAddressText,
  proxyCapabilityPresentation,
  proxyDeleteDecision,
  type ProxyTab
} from "../../proxyManagementState";
import { boundedPageRows } from "../boundedData";

type PollPayload = { kind: ProxyTab; data: ZLMProxyPage };

const props = withDefaults(
  defineProps<{
    active?: boolean;
    scope?: MediaScope;
    nodes?: readonly MediaNodeCatalogNode[];
    kind?: ProxyTab;
    showTabs?: boolean;
    refreshKey?: number;
    /** 节点选择器是否放进面板内的筛选栏（工作台用）。老页面仍用外壳的 scope 条。 */
    nodeFilter?: boolean;
  }>(),
  {
    active: true,
    scope: "all",
    nodes: () => [],
    kind: "pull",
    showTabs: false,
    refreshKey: 0,
    nodeFilter: false
  }
);

const emit = defineEmits<{ "update:scope": [scope: MediaScope] }>();

const activeTab = ref<ProxyTab>(props.kind);
const pages = reactive({ pull: { page: 1, pageSize: 10 }, push: { page: 1, pageSize: 10 } });

// 筛选条件在服务端生效（列表由后端分页，只过滤当前页会得到「这一页没有」的假空）。
// 来源筛选不用 online：ZLM 能列出来的代理对象一律视为在线，拿它筛永远是全选/全空。
const filters = reactive<{ keyword: string; managed: "" | "managed" | "external" }>({ keyword: "", managed: "" });
const managedOptions = [
  { label: "全部来源", value: "" },
  { label: "管理台", value: "managed" },
  { label: "业务/未知", value: "external" }
];
const nodeOptions = computed(() => props.nodes.map(node => ({ label: node.name || `节点 #${node.id}`, value: node.id })));
/** 面板内节点选择器：直接写回宿主的 scope，避免页面里出现两个节点状态。
 *  「全部节点」没有对应 option（推流代理是节点级列表），映射成空值让下拉显示占位提示，
 *  否则 Arco 会把 modelValue 原样印成 "all"。 */
const scopeModel = computed<number | undefined>({
  get: () => (props.scope === "all" ? undefined : props.scope),
  set: value => {
    if (typeof value === "number") emit("update:scope", value);
  }
});
const data = reactive<{ pull: ZLMProxyPage | null; push: ZLMProxyPage | null }>({ pull: null, push: null });
const observedCapability = reactive<Record<ProxyTab, ZLMCapabilityState>>({ pull: "unknown", push: "unknown" });
const loading = ref(false);
const loadError = ref<unknown>(null);
const formVisible = ref(false);
const saving = ref(false);
const deleteVisible = ref(false);
const deleteTarget = ref<ZLMProxy | null>(null);
const deletePreview = ref<ZLMProxyDeletePreflight | null>(null);
const deleteLoading = ref(false);
const deleteError = ref<unknown>(null);
const deleting = ref(false);

const nodeId = computed<number | null>(() => (props.scope === "all" ? null : props.scope));
const canPoll = computed(() => props.active && props.scope !== "all");
const currentKind = computed<ProxyTab>(() => (props.showTabs ? activeTab.value : props.kind));
const currentData = computed(() => data[currentKind.value]);
const rows = computed(() => currentData.value?.list ?? []);
const capability = computed<ZLMCapabilityState>(() => currentData.value?.capability ?? observedCapability[currentKind.value]);
const capabilityView = computed(() => proxyCapabilityPresentation(capability.value));
const scopeBlocked = computed(() => props.scope === "all");
const selectedNodeName = computed(
  () => props.nodes.find(node => node.id === nodeId.value)?.name ?? `节点 #${nodeId.value ?? "—"}`
);
const canManage = computed(() => hasPermission("gb28181:zlm:proxy:manage"));
const paused = computed(() => formVisible.value || deleteVisible.value);
const errorPresentation = computed(() => zlmErrorPresentation(loadError.value));
const deletionDecision = computed(() => (deletePreview.value ? proxyDeleteDecision(deletePreview.value) : null));
const deleteImpacts = computed(
  () =>
    (deletePreview.value?.impacts
      ?.map(impact => impact.reason || impact.owner || [impact.resourceType, impact.resourceKey].filter(Boolean).join(" / "))
      .filter(Boolean) as string[]) ?? []
);

const { refresh, nextAt } = useZLMRuntimePolling<PollPayload>({
  nodeId,
  active: canPoll,
  paused,
  intervalMs: 10_000,
  async load(currentNodeId, signal) {
    if (props.scope === "all") throw new Error("全部节点范围不执行节点级代理查询");
    loading.value = true;
    const kind = currentKind.value;
    const paging = pages[kind];
    const query: ZLMProxyListQuery = { page: paging.page, pageSize: paging.pageSize };
    const keyword = filters.keyword.trim();
    if (keyword) query.keyword = keyword;
    if (filters.managed) query.managed = filters.managed;
    const response =
      kind === "pull"
        ? await listZLMPullProxies(currentNodeId, query, signal)
        : await listZLMPushProxies(currentNodeId, query, signal);
    if (response.code !== 0 || !response.data) throw new Error(response.message || "代理列表加载失败");
    return { kind, data: response.data };
  },
  publish(payload) {
    if (payload.kind === currentKind.value) {
      data[payload.kind] = { ...payload.data, list: boundedPageRows(payload.data.list, pages[payload.kind].pageSize) };
    }
    observedCapability[payload.kind] = payload.data.capability;
    loadError.value = null;
    loading.value = false;
  },
  onError(error) {
    observedCapability[currentKind.value] = ingressCapabilityFromError(error);
    loadError.value = error;
    loading.value = false;
  }
});

// ---------------------------------------------------------------------------
// 刷新按钮上的 10 秒倒计时
//
// 轮询节奏由 useZLMRuntimePolling 管，这里只把它的 `nextAt` 翻译成秒数。
// ⛔ 别在这里再起一个「10 秒刷新」定时器：两套节奏会互相打架（一套刷完另一套又刷）。
// 请求在飞 / 弹窗打开 / 全部节点范围时 nextAt 为 null，按钮回到纯「刷新」。
// ---------------------------------------------------------------------------
const AUTO_REFRESH_SECONDS = 10;
/** 每秒走一拍的「现在」，只喂倒计时，不参与任何请求。 */
const nowTick = ref(Date.now());
let nowTimer: ReturnType<typeof setInterval> | null = null;

const refreshCountdown = computed(() => {
  if (!canPoll.value || paused.value || !nextAt.value) return null;
  const remain = Math.ceil((nextAt.value - nowTick.value) / 1_000);
  return Math.max(0, Math.min(AUTO_REFRESH_SECONDS, remain));
});
const refreshButtonLabel = computed(() => (refreshCountdown.value === null ? "刷新" : `刷新（${refreshCountdown.value}s）`));

onMounted(() => {
  nowTimer = setInterval(() => {
    nowTick.value = Date.now();
  }, 1_000);
});

onBeforeUnmount(() => {
  if (nowTimer) clearInterval(nowTimer);
  nowTimer = null;
});

watch(currentKind, () => {
  closeDelete();
  loadError.value = null;
  if (canPoll.value) refresh();
});

watch([nodeId, () => props.active], ([nextNodeId, nextActive]) => {
  data.pull = null;
  data.push = null;
  observedCapability.pull = "unknown";
  observedCapability.push = "unknown";
  formVisible.value = false;
  closeDelete();
  loading.value = Boolean(nextNodeId && nextActive);
});

watch(
  () => props.refreshKey,
  (next, previous) => {
    if (next !== previous && canPoll.value) refresh();
  }
);

// 筛选条件变化时回到第 1 页：留在第 3 页上看一个只剩 2 条的结果只会显示空表。
watch(
  () => [filters.keyword, filters.managed],
  () => {
    pages[currentKind.value].page = 1;
    if (canPoll.value) refresh();
  }
);

function warnNodeScope() {
  Message.warning("请先选择具体媒体节点；全部节点范围不支持节点级接入操作。");
}

function openCreate() {
  if (!props.active || scopeBlocked.value) return warnNodeScope();
  if (!canManage.value || !capabilityView.value.actionable) return;
  formVisible.value = true;
}

async function createProxy(request: ZLMPullProxyCreateRequest | ZLMPushProxyCreateRequest) {
  if (!props.active || props.scope === "all" || nodeId.value === null) return warnNodeScope();
  const currentNodeId = nodeId.value;
  saving.value = true;
  try {
    const response =
      currentKind.value === "pull"
        ? await createZLMPullProxy(currentNodeId, request as ZLMPullProxyCreateRequest)
        : await createZLMPushProxy(currentNodeId, request as ZLMPushProxyCreateRequest);
    if (response.code !== 0 || !response.data) throw new Error(response.message || "代理创建失败");
    formVisible.value = false;
    Message.success(`代理 ${response.data.key} 已由后端确认创建`);
    refresh();
  } catch (error) {
    Message.error(zlmErrorPresentation(error).label);
  } finally {
    saving.value = false;
  }
}

function deleteRequest(target: ZLMProxy, fingerprint?: string): ZLMProxyDeleteRequest {
  return { nodeId: target.nodeId, key: target.key, media: { ...target.media }, ...(fingerprint ? { fingerprint } : {}) };
}

async function openDelete(target: ZLMProxy) {
  if (!props.active || props.scope === "all" || nodeId.value === null) return warnNodeScope();
  if (target.nodeId !== nodeId.value || !canManage.value || capability.value !== "supported") return;
  deleteTarget.value = { ...target, media: { ...target.media } };
  deletePreview.value = null;
  deleteError.value = null;
  deleteVisible.value = true;
  deleteLoading.value = true;
  try {
    const request = deleteRequest(target, target.provenanceFingerprint);
    const response =
      target.kind === "pull_proxy"
        ? await preflightDeleteZLMPullProxy(nodeId.value, target.key, request)
        : await preflightDeleteZLMPushProxy(nodeId.value, target.key, request);
    if (response.code !== 0 || !response.data) throw new Error(response.message || "代理删除预检失败");
    deletePreview.value = response.data;
  } catch (error) {
    deleteError.value = error;
  } finally {
    deleteLoading.value = false;
  }
}

function closeDelete() {
  if (deleting.value) return;
  deleteVisible.value = false;
  deleteTarget.value = null;
  deletePreview.value = null;
  deleteError.value = null;
}

async function confirmDelete(payload: { fingerprint: string }) {
  if (!props.active || props.scope === "all" || nodeId.value === null) return warnNodeScope();
  const target = deleteTarget.value;
  const preview = deletePreview.value;
  if (
    !target ||
    target.nodeId !== nodeId.value ||
    !preview ||
    !deletionDecision.value?.allowed ||
    payload.fingerprint !== preview.fingerprint
  )
    return;
  deleting.value = true;
  try {
    const request = deleteRequest(target, preview.fingerprint);
    const response =
      target.kind === "pull_proxy"
        ? await deleteZLMPullProxy(nodeId.value, target.key, request)
        : await deleteZLMPushProxy(nodeId.value, target.key, request);
    if (response.code !== 0 || !response.data || (!response.data.removed && !response.data.alreadyAbsent)) {
      throw new Error(response.message || "后端未确认代理已删除");
    }
    deleteVisible.value = false;
    Message.success(response.data.alreadyAbsent ? "后端回读确认代理已不存在" : "代理已删除并完成账本回读");
    refresh();
  } catch (error) {
    deleteError.value = error;
  } finally {
    deleting.value = false;
  }
}

function changePage(page: number) {
  pages[currentKind.value].page = page;
  if (canPoll.value) refresh();
}

function changePageSize(pageSize: number) {
  pages[currentKind.value].pageSize = pageSize;
  pages[currentKind.value].page = 1;
  if (canPoll.value) refresh();
}
</script>

<template>
  <section class="ingress-panel" aria-label="代理接入管理">
    <a-tabs v-if="showTabs" v-model:active-key="activeTab" class="proxy-tabs">
      <a-tab-pane key="pull" title="拉流代理"
        ><template #title
          ><span class="tab-title"><ArrowDownToLine :size="15" />拉流代理</span></template
        ></a-tab-pane
      >
      <a-tab-pane key="push" title="流转发"
        ><template #title
          ><span class="tab-title"><ArrowUpFromLine :size="15" />流转发</span></template
        ></a-tab-pane
      >
    </a-tabs>

    <!-- 筛选栏一律用 s-layout-search（控件 40px 高、浅底、10px 圆角、聚焦蓝边都在组件里），
         ⛔ 不要在这里再写控件尺寸/配色：页面级规则特异性会压过组件。 -->
    <s-layout-search class="proxy-search">
      <template #fields>
        <a-input v-model="filters.keyword" allow-clear placeholder="搜索媒体身份或地址" style="width: 280px" />
        <a-select v-if="nodeFilter" v-model="scopeModel" placeholder="选择节点" style="width: 180px" :options="nodeOptions" />
        <a-select v-model="filters.managed" style="width: 150px" :options="managedOptions" />
      </template>
      <template #extra>
        <a-button
          class="uvp-page-action-btn uvp-refresh-btn proxy-refresh-btn"
          :loading="loading"
          :disabled="!canPoll"
          :aria-label="refreshCountdown === null ? '刷新代理列表' : `刷新代理列表，自动刷新倒计时 ${refreshCountdown} 秒`"
          @click="refresh"
          ><template #icon><RefreshCw :size="15" /></template>{{ refreshButtonLabel }}</a-button
        >
        <a-button
          class="uvp-page-action-btn uvp-create-btn"
          type="primary"
          :disabled="!props.active || !canManage || !capabilityView.actionable || scopeBlocked"
          @click="openCreate"
          ><template #icon><Plus :size="15" /></template>创建代理</a-button
        >
      </template>
    </s-layout-search>

    <div v-if="scopeBlocked" class="scope-warning" role="status">
      <strong>全部节点范围</strong><span>代理列表和所有节点级写操作都需要先选择一个具体节点。</span>
    </div>

    <div v-if="loadError && !currentData" class="state-box state-box--error" role="alert">
      <ShieldAlert :size="28" /><strong>{{ errorPresentation.label }}</strong
      ><a-button @click="refresh" class="uvp-refresh-btn">重新加载</a-button>
    </div>
    <div v-else-if="scopeBlocked" class="state-box" role="status">
      <strong>请选择具体节点</strong><span>全部节点模式不会发起逐节点代理查询。</span>
    </div>
    <template v-else>
      <div v-if="currentData?.truncated" class="result-notice">节点返回内容已截断，请缩小范围。</div>
      <a-table :data="rows" :loading="loading" :pagination="false" row-key="key" class="uvp-data-table" :scroll="{ x: 1000 }">
        <template #columns>
          <a-table-column title="媒体身份" :width="200"
            ><template #cell="{ record }"
              ><strong class="media-key" :title="`${record.media.app}/${record.media.stream}`"
                >{{ record.media.app }}/{{ record.media.stream }}</strong
              >
              <div class="subtle">{{ record.media.schema }} · {{ record.media.vhost }}</div></template
            ></a-table-column
          >
          <a-table-column title="地址摘要" :width="220" ellipsis tooltip
            ><template #cell="{ record }"
              ><code>{{ proxyAddressText(record.source || record.target) }}</code>
              <div class="subtle">
                {{
                  (record.source || record.target)?.hasUserInfo || (record.source || record.target)?.hasSensitiveQuery
                    ? "认证信息已隐藏"
                    : "不返回路径与查询参数"
                }}
              </div></template
            ></a-table-column
          >
          <a-table-column title="真实状态" :width="130"
            ><template #cell="{ record }"
              ><a-tag :color="record.online ? 'green' : 'red'">{{ record.online ? "在线" : "失败/离线" }}</a-tag>
              <div class="subtle" :title="record.statusText || `code ${record.status}`">
                {{ record.statusText || `code ${record.status}` }}
              </div></template
            ></a-table-column
          >
          <a-table-column title="运行信息" :width="140"
            ><template #cell="{ record }"
              ><div>{{ formatZLMDuration(record.liveSecs) }}</div>
              <div class="subtle" :title="`${formatZLMByteRate(record.bytesSpeed)} · ${record.totalReaderCount} 读者`">
                {{ formatZLMByteRate(record.bytesSpeed) }} · {{ record.totalReaderCount }} 读者
              </div></template
            ></a-table-column
          >
          <a-table-column title="重试" :width="110"
            ><template #cell="{ record }">拉 {{ record.rePullCount }} / 推 {{ record.rePublishCount }}</template></a-table-column
          >
          <a-table-column title="来源" :width="100"
            ><template #cell="{ record }"
              ><a-tag :color="record.managed ? 'blue' : 'orange'">{{ record.managed ? "管理台" : "业务/未知" }}</a-tag></template
            ></a-table-column
          >
          <a-table-column title="操作" fixed="right" :width="100" align="center"
            ><template #cell="{ record }"
              ><div class="uvp-table-actions">
                <a-link
                  class="uvp-table-action uvp-table-action--delete"
                  :disabled="!props.active || !canManage || capability !== 'supported' || !record.managed || scopeBlocked"
                  @click="openDelete(record)"
                  ><template #icon><Trash2 :size="14" /></template>删除</a-link
                >
              </div></template
            ></a-table-column
          >
        </template>
      </a-table>
    </template>
    <div v-if="!loadError && !scopeBlocked && currentData" class="ingress-pagination uvp-pagination-bar">
      <a-pagination
        :current="currentData.page"
        :page-size="currentData.pageSize"
        :total="currentData.total"
        :page-size-options="[10, 20, 50, 100]"
        show-total
        show-page-size
        show-jumper
        @change="changePage"
        @page-size-change="changePageSize"
      />
    </div>

    <ProxyForm
      v-model:visible="formVisible"
      :kind="currentKind"
      :capability="capability"
      :permitted="props.active && canManage && !scopeBlocked"
      :loading="saving"
      :node-id="nodeId"
      @submit="createProxy"
    />
    <ZLMDangerActionDialog
      v-if="props.active && deletePreview && deletionDecision?.allowed && deleteTarget && !scopeBlocked"
      v-model:visible="deleteVisible"
      :node-id="deleteTarget.nodeId"
      :node-name="selectedNodeName"
      :target-key="deleteTarget.key"
      :target-label="`${deleteTarget.media.app}/${deleteTarget.media.stream}`"
      :fingerprint="deletePreview.fingerprint"
      :impacts="deleteImpacts"
      :confirm-phrase="`删除代理 ${deleteTarget.key}`"
      :require-reason="false"
      action-label="确认删除"
      :busy="deleting"
      @confirm="confirmDelete"
      @stale="closeDelete"
    />
    <!-- ⛔ 预检弹窗要挂房规类（2026-10-15 全仓清查补上）：`footer=false` + 自放「关闭」按钮，
         不挂就只是一块裸面板，底色/圆角/头部内边距全缺。 -->
    <a-modal
      v-else
      :visible="deleteVisible"
      :footer="false"
      :width="540"
      unmount-on-close
      modal-class="uvp-system-dialog ingress-preflight-dialog"
      @cancel="closeDelete"
    >
      <template #title>代理删除预检</template>
      <div v-if="deleteLoading" class="preflight-state"><a-spin /><span>正在读取后端真实状态与归属…</span></div>
      <div v-else class="preflight-state" :class="{ 'state-box--error': deleteError }">
        <strong>{{ deleteError ? zlmErrorPresentation(deleteError).label : deletionDecision?.reason }}</strong
        ><a-button @click="closeDelete" class="uvp-btn-neutral">关闭</a-button>
      </div>
    </a-modal>
  </section>
</template>

<style scoped>
.ingress-panel {
  display: flex;
  flex-direction: column;
  gap: 12px;
  min-width: 0;
  padding-bottom: 12px;
  color: var(--zlm-text-2);
}

/* 按钮文案在「刷新」与「刷新（10s）」之间切换，不锁宽度会每十秒抖一下。
   ⛔ 高度/配色由 s-layout-search 与 uvp-buttons 真源管，这里只锁宽度。 */
.proxy-refresh-btn {
  justify-content: center;
  min-width: 104px;
}
.scope-warning {
  display: flex;
  gap: 9px;
  align-items: center;
  padding: 10px 12px;
  font-size: var(--zlm-fs-caption);
  color: var(--zlm-warn-600);
  background: var(--zlm-warn-50);
  border: 1px solid var(--zlm-warn-500);
  border-radius: var(--zlm-radius-md);
}
.proxy-tabs {
  margin-top: -2px;
}
.tab-title {
  display: inline-flex;
  gap: 6px;
  align-items: center;
}
.ingress-pagination {
  display: flex;
  flex-wrap: wrap;
  gap: 12px;
  align-items: center;
  justify-content: flex-end;
  margin-top: 12px;
}

/* 列宽收紧后，第二行的补充信息必须能截断（完整值挂在 title 上），
   否则 app/stream、statusText 这类不定长文本会把表格撑出横向滚动条。 */
.subtle {
  margin-top: 4px;
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: var(--zlm-fs-caption);
  color: var(--zlm-text-3);
  white-space: nowrap;
}
.media-key {
  display: block;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
code {
  font-family: var(--zlm-font-mono);
  color: var(--zlm-text-1);
  overflow-wrap: anywhere;
}
.result-notice {
  padding: 8px 10px;
  font-size: var(--zlm-fs-caption);
  color: var(--zlm-warn-600);
  background: var(--zlm-warn-50);
  border-radius: 8px;
}
.state-box,
.preflight-state {
  display: flex;
  flex-direction: column;
  gap: 10px;
  align-items: center;
  justify-content: center;
  min-height: 180px;
  color: var(--zlm-text-3);
  text-align: center;
}
.state-box--error {
  color: var(--zlm-danger-600);
}

@media (width <= 760px) {
  .scope-warning {
    flex-direction: column;
    align-items: flex-start;
  }
}
</style>
