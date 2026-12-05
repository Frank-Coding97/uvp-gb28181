<script setup lang="ts">
import { computed, onMounted, ref } from "vue";
import { ArrowDownToLine, ArrowUpFromLine, RefreshCw, Search, X } from "lucide-vue-next";

import { listPullProxies } from "@/api/gb28181-zlm-pull-proxy";
import { listZLMPushIngests } from "@/api/gb28181-zlm-push-ingest";
import {
  filterIngressSources,
  ingressStreamKey,
  pullProxyToSource,
  pushIngestToSource,
  sortIngressSources,
  type IngressStreamKind,
  type IngressStreamSource
} from "./ingressSourceState";

/**
 * 多屏播放左侧的「推拉流」列表。
 *
 * 数据来自两个跨节点列表接口（拉流代理 / 推流接入），它们返回的 `online` 是
 * **实时查媒体服务器**得到的 —— 推流方断开时 ZLM 不回调平台，只有现查才知道。
 * ⛔ 所以这里**不做自动轮询**：切页签时取一次 + 手动刷新，避免十几路流把 ZLM 问爆。
 */
const props = withDefaults(
  defineProps<{
    /** 已在分屏中的流（`ingressStreamKey` 结果），这些行置灰不可点。 */
    usedStreamKeys?: string[];
  }>(),
  { usedStreamKeys: () => [] }
);

const emit = defineEmits<{ select: [stream: IngressStreamSource] }>();

/** 单页上限（后端 MaxPageSize = 100）；超过就再取一页，最多 200 路。 */
const PAGE_SIZE = 100;
const MAX_PAGES = 2;

const loading = ref(false);
const loadError = ref("");
const rows = ref<IngressStreamSource[]>([]);
const truncated = ref(false);
const keyword = ref("");
const kindFilter = ref<"" | IngressStreamKind>("");
const statusFilter = ref<"" | "online" | "offline">("");

const filtered = computed(() =>
  sortIngressSources(
    filterIngressSources(rows.value, {
      keyword: keyword.value,
      kind: kindFilter.value,
      status: statusFilter.value
    })
  )
);
const onlineCount = computed(() => rows.value.filter(row => row.online).length);

const usedSet = computed(() => new Set(props.usedStreamKeys));

/** 逐页取到 `MAX_PAGES` 或不再截断为止。 */
async function loadAllPages<T>(fetchPage: (page: number) => Promise<{ list: T[]; truncated: boolean }>): Promise<T[]> {
  const collected: T[] = [];
  let more = true;
  for (let page = 1; page <= MAX_PAGES && more; page += 1) {
    const result = await fetchPage(page);
    collected.push(...result.list);
    more = result.truncated;
    if (page === MAX_PAGES) truncated.value = result.truncated;
  }
  return collected;
}

async function load() {
  loading.value = true;
  loadError.value = "";
  truncated.value = false;
  const failures: string[] = [];

  const pullTask = loadAllPages(async page => {
    const response = await listPullProxies({ page, pageSize: PAGE_SIZE });
    if (response.code !== 0 || !response.data) throw new Error(response.message || "拉流代理列表加载失败");
    return { list: response.data.list.map(pullProxyToSource), truncated: response.data.truncated };
  }).catch((error: unknown) => {
    failures.push(error instanceof Error ? error.message : "拉流代理列表加载失败");
    return [] as IngressStreamSource[];
  });

  const pushTask = loadAllPages(async page => {
    const response = await listZLMPushIngests({ page, pageSize: PAGE_SIZE });
    if (response.code !== 0 || !response.data) throw new Error(response.message || "推流接入列表加载失败");
    return { list: response.data.list.map(pushIngestToSource), truncated: response.data.truncated };
  }).catch((error: unknown) => {
    failures.push(error instanceof Error ? error.message : "推流接入列表加载失败");
    return [] as IngressStreamSource[];
  });

  const [pullRows, pushRows] = await Promise.all([pullTask, pushTask]);
  rows.value = [...pullRows, ...pushRows];
  // 只挂一类时另一类照常列出，提示缺了哪一半；两类都挂就是整体失败。
  loadError.value = failures.join("；");
  loading.value = false;
}

function refresh() {
  if (loading.value) return;
  void load();
}

function choose(row: IngressStreamSource) {
  if (usedSet.value.has(ingressStreamKey(row))) return;
  emit("select", row);
}

function statusText(row: IngressStreamSource) {
  if (!row.enabled) return "已停用";
  if (row.online) return "在线";
  return row.kind === "push" ? "未推流" : "未拉流";
}

onMounted(() => {
  void load();
});

defineExpose({ refresh });
</script>

<template>
  <div class="ingress-source">
    <div class="ingress-source-summary" role="status">
      <span>在线 {{ onlineCount }}</span>
      <span class="divider" aria-hidden="true">/</span>
      <span>共 {{ rows.length }}</span>
      <button
        class="ingress-source-refresh uvp-refresh-btn"
        type="button"
        :disabled="loading"
        aria-label="刷新推拉流列表"
        title="刷新推拉流列表"
        @click="refresh"
      >
        <RefreshCw :size="13" :class="{ spin: loading }" />
      </button>
    </div>

    <div class="ingress-source-search">
      <label class="ingress-source-search-field">
        <Search :size="13" aria-hidden="true" />
        <input
          v-model="keyword"
          data-test="ingress-source-search"
          type="search"
          aria-label="搜索流名称、标识或节点"
          placeholder="搜索流名称、标识或节点"
        />
      </label>
      <button v-if="keyword" type="button" aria-label="清空搜索" title="清空搜索" @click="keyword = ''">
        <X :size="13" />
      </button>
    </div>

    <div class="ingress-source-filters">
      <div role="group" aria-label="按类型筛选">
        <button type="button" :class="{ active: kindFilter === '' }" @click="kindFilter = ''">全部</button>
        <button type="button" :class="{ active: kindFilter === 'pull' }" @click="kindFilter = 'pull'">拉流代理</button>
        <button type="button" :class="{ active: kindFilter === 'push' }" @click="kindFilter = 'push'">推流接入</button>
      </div>
      <div role="group" aria-label="按状态筛选">
        <button type="button" :class="{ active: statusFilter === '' }" @click="statusFilter = ''">不限</button>
        <button type="button" :class="{ active: statusFilter === 'online' }" @click="statusFilter = 'online'">在线</button>
        <button type="button" :class="{ active: statusFilter === 'offline' }" @click="statusFilter = 'offline'">离线</button>
      </div>
    </div>

    <div v-if="loadError" class="ingress-source-error" role="alert">
      {{ loadError }}<button type="button" class="uvp-refresh-text" @click="refresh">重试</button>
    </div>

    <div class="ingress-source-list" role="group" aria-label="推拉流列表">
      <button
        v-for="row in filtered"
        :key="`${row.kind}-${row.id}`"
        class="ingress-source-row"
        :class="{ used: usedSet.has(ingressStreamKey(row)), offline: !row.online || !row.enabled }"
        :data-test="`ingress-source-row-${row.kind}-${row.id}`"
        type="button"
        :disabled="usedSet.has(ingressStreamKey(row))"
        :title="usedSet.has(ingressStreamKey(row)) ? '已在分屏中' : '点击上屏'"
        @click="choose(row)"
      >
        <span class="ingress-source-kind" :class="row.kind" aria-hidden="true">
          <ArrowDownToLine v-if="row.kind === 'pull'" :size="12" />
          <ArrowUpFromLine v-else :size="12" />
        </span>
        <span class="ingress-source-text">
          <span class="ingress-source-name">{{ row.name || row.stream }}</span>
          <span class="ingress-source-meta">{{ row.app }}/{{ row.stream }} · {{ row.nodeName || `节点 #${row.nodeId}` }}</span>
        </span>
        <span class="ingress-source-status" :class="{ online: row.online && row.enabled }">{{ statusText(row) }}</span>
      </button>
      <div v-if="!loading && !filtered.length" class="ingress-source-empty">
        {{ rows.length ? "没有符合条件的流" : "暂无拉流代理或推流接入" }}
      </div>
      <div v-if="truncated" class="ingress-source-hint">列表较长，只显示前 {{ PAGE_SIZE * MAX_PAGES }} 路，请用搜索缩小范围</div>
    </div>
  </div>
</template>

<style scoped>
.ingress-source {
  display: flex;
  flex: 1;
  flex-direction: column;
  min-height: 0;
}

.ingress-source-summary {
  display: flex;
  flex: 0 0 auto;
  gap: 4px;
  align-items: center;
  padding: 0 12px;
  margin: 0 0 8px;
  font-size: 11px;
  color: var(--uvp-text-tertiary);
}

.ingress-source-summary .divider {
  opacity: 0.6;
}

.ingress-source-refresh {
  display: inline-grid;
  flex: 0 0 auto;
  place-items: center;

  /* ⛔ width 与 min-width 必须同写：uvp-refresh-btn 真源给了 min-width:72px，
     只写 width 会被它压成 72×22 的扁条。 */
  width: 22px;
  min-width: 22px;
  height: 22px;
  padding: 0;
  margin-left: auto;
  color: var(--uvp-text-tertiary);
  cursor: pointer;
  background: transparent;
  border: 0;
  border-radius: 4px;
}

.ingress-source-refresh:hover:not(:disabled) {
  color: var(--uvp-text-primary);
  background: var(--uvp-sidebar-active-bg);
}

.ingress-source-search {
  display: flex;
  flex: 0 0 32px;
  gap: 7px;
  align-items: center;
  height: 32px;
  padding: 0 9px;
  margin: 0 12px 8px;
  color: var(--uvp-text-tertiary);
  background: var(--uvp-page-bg);
  border: 1px solid var(--uvp-panel-border);
  border-radius: 6px;
}

.ingress-source-search-field {
  display: flex;
  flex: 1;
  gap: 7px;
  align-items: center;
  min-width: 0;
  height: 100%;
}

.ingress-source-search-field input {
  width: 100%;
  min-width: 0;
  height: 100%;
  font-size: 12px;
  color: var(--uvp-text-primary);
  outline: none;
  background: transparent;
  border: 0;
}

.ingress-source-search button {
  display: inline-grid;
  flex: 0 0 auto;
  place-items: center;
  width: 18px;
  height: 18px;
  padding: 0;
  color: var(--uvp-text-tertiary);
  cursor: pointer;
  background: transparent;
  border: 0;
}

.ingress-source-filters {
  display: flex;
  flex: 0 0 auto;
  flex-direction: column;
  gap: 6px;
  padding: 0 12px 8px;
}

.ingress-source-filters > div {
  display: flex;
  gap: 2px;
  padding: 2px;
  background: var(--uvp-list-toolbar-bg);
  border: 1px solid var(--uvp-panel-border);
  border-radius: 6px;
}

.ingress-source-filters button {
  flex: 1;
  min-width: 0;
  height: 24px;
  padding: 0 4px;
  font-size: 11px;
  color: var(--uvp-text-tertiary);
  white-space: nowrap;
  cursor: pointer;
  background: transparent;
  border: 0;
  border-radius: 4px;
}

.ingress-source-filters button:hover:not(.active) {
  color: var(--uvp-text-primary);
  background: var(--uvp-sidebar-active-bg);
}

.ingress-source-filters button.active {
  font-weight: 500;
  color: var(--uvp-brand-strong, var(--uvp-brand));
  background: var(--uvp-panel-bg);
  box-shadow: 0 0 0 1px var(--uvp-panel-border);
}

.ingress-source-error {
  padding: 6px 12px;
  margin: 0 12px 8px;
  font-size: 12px;
  color: var(--uvp-danger, #d14343);
  background: color-mix(in srgb, var(--uvp-danger, #d14343) 8%, transparent);
  border-radius: 6px;
}

.ingress-source-list {
  flex: 1;
  min-height: 0;
  padding: 2px 6px 10px;
  overflow: auto;
  scrollbar-gutter: stable;
}

.ingress-source-row {
  box-sizing: border-box;
  display: flex;
  gap: 8px;
  align-items: center;
  width: 100%;
  padding: 4px 6px;
  text-align: left;
  cursor: pointer;
  background: transparent;
  border: 0;
  border-radius: 5px;
}

.ingress-source-row:hover:not(:disabled) {
  background: var(--uvp-sidebar-active-bg);
}

.ingress-source-row.used {
  cursor: default;
  background: color-mix(in srgb, var(--uvp-brand) 8%, transparent);
}

.ingress-source-kind {
  display: inline-grid;
  flex: 0 0 20px;
  place-items: center;
  width: 20px;
  height: 20px;
  color: var(--uvp-text-secondary);
  background: var(--uvp-list-toolbar-bg);
  border-radius: 4px;
}

.ingress-source-kind.push {
  color: var(--uvp-brand-strong, var(--uvp-brand));
}

.ingress-source-text {
  display: flex;
  flex: 1;
  flex-direction: column;
  min-width: 0;
}

.ingress-source-name {
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 12px;
  color: var(--uvp-text-primary);
  white-space: nowrap;
}

.ingress-source-row.offline .ingress-source-name {
  color: var(--uvp-text-secondary);
}

.ingress-source-meta {
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 10px;
  color: var(--uvp-text-tertiary);
  white-space: nowrap;
}

.ingress-source-status {
  flex: 0 0 auto;
  font-size: 10px;
  color: var(--uvp-text-tertiary);
}

.ingress-source-status.online {
  color: var(--uvp-success, #10b981);
}

.ingress-source-empty,
.ingress-source-hint {
  padding: 12px 6px;
  font-size: 12px;
  color: var(--uvp-text-tertiary);
  text-align: center;
}
</style>
