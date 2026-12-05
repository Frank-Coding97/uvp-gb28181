<script setup lang="ts">
import { computed, onMounted, onUnmounted, ref, watch } from "vue";
import { ArrowDownToLine, ArrowUpFromLine, Search, X } from "lucide-vue-next";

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
 * **实时查媒体服务器**得到的 —— 推流方断开、拉流被拉起，ZLM 都不会回调平台，
 * 只有现查才知道。不轮询的话列表就永远停在「打开页签那一刻」的快照上：
 * 拉流代理明明被点播拉起来了，行内还是红点。
 *
 * 所以这里按 10 秒**静默轮询**（与设备树同频）。只在组件挂载期间跑 —— 也就是
 * 只在「推拉流」页签激活时跑，切走即停；静默刷新不闪 loading、不重置页码、
 * 失败时保留旧数据。
 */
const props = withDefaults(
  defineProps<{
    /** 已在分屏中的流（`ingressStreamKey` 结果），这些行置灰不可点。 */
    usedStreamKeys?: string[];
  }>(),
  { usedStreamKeys: () => [] }
);

const emit = defineEmits<{
  select: [stream: IngressStreamSource];
  /** 统计与筛选状态回传给宿主 —— 顶部标题行的统计条和漏斗按钮要用（位置由宿主决定）。 */
  stats: [stats: { online: number; offline: number; hasFilters: boolean; filtersOpen: boolean }];
}>();

/** 单页上限（后端 MaxPageSize = 100）；超过就再取一页，最多 200 路。 */
const PAGE_SIZE = 100;
const MAX_PAGES = 2;
/** 列表每页显示行数，与设备树的 `devicePageSize` 对齐。 */
const PAGE_ROWS = 50;
/** 静默轮询间隔，与设备树一致。 */
const POLL_MS = 10_000;

const loading = ref(false);
/** 防并发用的在飞标记，不驱动界面 —— 静默刷新时不该让按钮转圈。 */
let inFlight = false;
/** 手动刷新撞上轮询时排队一次，否则用户点了按钮看着像没反应。 */
let pendingManualRefresh = false;
const loadError = ref("");
const rows = ref<IngressStreamSource[]>([]);
const truncated = ref(false);
const keyword = ref("");
const kindFilter = ref<"" | IngressStreamKind>("");
const statusFilter = ref<"" | "online" | "offline">("");
const filtersOpen = ref(false);
const page = ref(1);

const filtered = computed(() =>
  sortIngressSources(
    filterIngressSources(rows.value, {
      keyword: keyword.value,
      kind: kindFilter.value,
      status: statusFilter.value
    })
  )
);
const filteredTotal = computed(() => filtered.value.length);
const pageRows = computed(() => filtered.value.slice((page.value - 1) * PAGE_ROWS, page.value * PAGE_ROWS));
const onlineCount = computed(() => rows.value.filter(row => row.online && row.enabled).length);
const offlineCount = computed(() => rows.value.length - onlineCount.value);
const hasFilters = computed(() => kindFilter.value !== "" || statusFilter.value !== "");

const usedSet = computed(() => new Set(props.usedStreamKeys));

// 换了筛选条件就回第一页；静默刷新导致总数变化时不能跟着回第一页，
// 否则用户正翻着第 3 页，每 10 秒被拽回顶部。
watch([keyword, kindFilter, statusFilter], () => {
  page.value = 1;
});
watch(filteredTotal, total => {
  const maxPage = Math.max(1, Math.ceil(total / PAGE_ROWS));
  if (page.value > maxPage) page.value = maxPage;
});

function changePage(next: number) {
  page.value = next;
}

function toggleFilters() {
  filtersOpen.value = !filtersOpen.value;
}

// 统计条画在宿主的标题行里，数据这边一变就回传；`immediate` 保证首屏标题行不是空的。
watch(
  [onlineCount, offlineCount, hasFilters, filtersOpen],
  () => {
    emit("stats", {
      online: onlineCount.value,
      offline: offlineCount.value,
      hasFilters: hasFilters.value,
      filtersOpen: filtersOpen.value
    });
  },
  { immediate: true }
);

/** 逐页取到 `MAX_PAGES` 或不再截断为止。 */
async function loadAllPages<T>(
  fetchPage: (page: number) => Promise<{ list: T[]; truncated: boolean }>
): Promise<{ list: T[]; truncated: boolean }> {
  const collected: T[] = [];
  let more = true;
  let truncated = false;
  for (let page = 1; page <= MAX_PAGES && more; page += 1) {
    const result = await fetchPage(page);
    collected.push(...result.list);
    more = result.truncated;
    if (page === MAX_PAGES) truncated = result.truncated;
  }
  return { list: collected, truncated };
}

async function load(options: { silent?: boolean } = {}) {
  if (inFlight) return;
  const silent = options.silent === true;
  inFlight = true;
  if (!silent) {
    loading.value = true;
    loadError.value = "";
  }
  const failures: string[] = [];

  try {
    const pullTask = loadAllPages(async page => {
      const response = await listPullProxies({ page, pageSize: PAGE_SIZE });
      if (response.code !== 0 || !response.data) throw new Error(response.message || "拉流代理列表加载失败");
      return { list: response.data.list.map(pullProxyToSource), truncated: response.data.truncated };
    }).catch((error: unknown) => {
      failures.push(error instanceof Error ? error.message : "拉流代理列表加载失败");
      return { list: [] as IngressStreamSource[], truncated: false };
    });

    const pushTask = loadAllPages(async page => {
      const response = await listZLMPushIngests({ page, pageSize: PAGE_SIZE });
      if (response.code !== 0 || !response.data) throw new Error(response.message || "推流接入列表加载失败");
      return { list: response.data.list.map(pushIngestToSource), truncated: response.data.truncated };
    }).catch((error: unknown) => {
      failures.push(error instanceof Error ? error.message : "推流接入列表加载失败");
      return { list: [] as IngressStreamSource[], truncated: false };
    });

    const [pull, push] = await Promise.all([pullTask, pushTask]);
    // 静默刷新失败就保留旧数据：把列表刷成一半空，比显示过期状态更难理解。
    if (silent && failures.length > 0) return;
    rows.value = [...pull.list, ...push.list];
    truncated.value = pull.truncated || push.truncated;
    // 只挂一类时另一类照常列出，提示缺了哪一半；两类都挂就是整体失败。
    loadError.value = failures.join("；");
  } finally {
    inFlight = false;
    if (!silent) loading.value = false;
    if (pendingManualRefresh) {
      pendingManualRefresh = false;
      void load();
    }
  }
}

function refresh() {
  if (inFlight) {
    pendingManualRefresh = true;
    return;
  }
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

/** 与设备树同一套语义：绿=在线，红=离线，灰=被管理员停用（不是故障，不该染红）。 */
function statusTone(row: IngressStreamSource) {
  if (!row.enabled) return "disabled";
  return row.online ? "online" : "offline";
}

let pollTimer: number | null = null;

onMounted(() => {
  void load();
  // 只在页签激活期间（组件挂载期）轮询：切走就卸载，定时器一起清掉。
  pollTimer = window.setInterval(() => {
    if (loading.value) return;
    void load({ silent: true });
  }, POLL_MS);
});

onUnmounted(() => {
  if (pollTimer !== null) {
    window.clearInterval(pollTimer);
    pollTimer = null;
  }
  pendingManualRefresh = false;
});

/**
 * 「播放全部」要铺的流，顺序与界面一致。
 *
 * ⛔ 拉流代理的 `online` 只代表「此刻 ZLM 有没有在拉」：没人看时它本来就不拉，
 * 报离线但一点就能播。所以拉流代理只按 `enabled` 筛，播放时由 `playStreamSlot`
 * 现场拉起。推流接入相反 —— 对方不推就没有流，拉起也变不出来，必须在线。
 */
function playableStreams() {
  return filtered.value.filter(row => row.enabled && (row.kind === "pull" || row.online));
}

defineExpose({ refresh, toggleFilters, playableStreams });
</script>

<template>
  <div class="ingress-source">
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

    <div v-if="filtersOpen" id="ingress-source-filters" class="ingress-source-filters" aria-label="推拉流筛选条件">
      <div class="ingress-source-filter-row" role="group" aria-label="按类型筛选">
        <button type="button" :aria-pressed="kindFilter === ''" :class="{ active: kindFilter === '' }" @click="kindFilter = ''">
          全部
        </button>
        <button
          type="button"
          :aria-pressed="kindFilter === 'pull'"
          :class="{ active: kindFilter === 'pull' }"
          @click="kindFilter = 'pull'"
        >
          拉流代理
        </button>
        <button
          type="button"
          :aria-pressed="kindFilter === 'push'"
          :class="{ active: kindFilter === 'push' }"
          @click="kindFilter = 'push'"
        >
          推流接入
        </button>
      </div>
      <div class="ingress-source-filter-row" role="group" aria-label="按状态筛选">
        <button
          type="button"
          :aria-pressed="statusFilter === ''"
          :class="{ active: statusFilter === '' }"
          @click="statusFilter = ''"
        >
          不限
        </button>
        <button
          type="button"
          :aria-pressed="statusFilter === 'online'"
          :class="{ active: statusFilter === 'online' }"
          @click="statusFilter = 'online'"
        >
          <i class="ingress-status-dot online" aria-hidden="true" />在线
        </button>
        <button
          type="button"
          :aria-pressed="statusFilter === 'offline'"
          :class="{ active: statusFilter === 'offline' }"
          @click="statusFilter = 'offline'"
        >
          <i class="ingress-status-dot offline" aria-hidden="true" />离线
        </button>
      </div>
    </div>

    <div v-if="loadError" class="ingress-source-error" role="alert">
      {{ loadError }}<button type="button" class="uvp-refresh-text" @click="refresh">重试</button>
    </div>

    <div class="ingress-source-list" role="group" aria-label="推拉流列表">
      <button
        v-for="row in pageRows"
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
        <span
          class="ingress-status-dot"
          :class="statusTone(row)"
          role="img"
          :aria-label="statusText(row)"
          :title="statusText(row)"
        />
      </button>
      <div v-if="!loading && !filteredTotal" class="ingress-source-empty">
        {{ rows.length ? "没有符合条件的流" : "暂无拉流代理或推流接入" }}
      </div>
      <div v-if="truncated" class="ingress-source-hint">列表较长，只显示前 {{ PAGE_SIZE * MAX_PAGES }} 路，请用搜索缩小范围</div>
    </div>

    <div class="ingress-source-pagination" :aria-label="`共 ${filteredTotal} 路流`">
      <span class="ingress-source-total">共 {{ filteredTotal }} 路</span>
      <a-pagination
        simple
        size="mini"
        :current="page"
        :page-size="PAGE_ROWS"
        :total="Math.max(1, filteredTotal)"
        :disabled="filteredTotal <= PAGE_ROWS"
        @change="changePage"
      />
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

/* 与设备树 `.filter-status-dot` / `.node-status-dot` 同一套语义色 */
.ingress-status-dot {
  display: inline-block;
  flex: 0 0 6px;
  width: 6px;
  height: 6px;
  border-radius: 50%;
}

.ingress-status-dot.online {
  background: #10b981;
}

.ingress-status-dot.offline {
  background: #ef4444;
}

.ingress-status-dot.disabled {
  background: var(--uvp-text-tertiary);
  opacity: 0.5;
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

/* 折叠面板：与设备树 `.tree-filters` 同一个外框语言 */
.ingress-source-filters {
  display: flex;
  flex: 0 0 auto;
  flex-direction: column;
  gap: 6px;
  padding: 6px;
  margin: 0 12px 8px;
  border: 1px solid var(--uvp-panel-border);
  border-radius: 6px;
}

.ingress-source-filter-row {
  display: flex;
  gap: 2px;
  padding: 2px;
  background: var(--uvp-list-toolbar-bg);
  border: 1px solid var(--uvp-panel-border);
  border-radius: 6px;
}

.ingress-source-filter-row button {
  display: inline-flex;
  flex: 1;
  gap: 4px;
  align-items: center;
  justify-content: center;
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

.ingress-source-filter-row button:hover:not(.active) {
  color: var(--uvp-text-primary);
  background: var(--uvp-sidebar-active-bg);
}

.ingress-source-filter-row button.active {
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

.ingress-source-pagination {
  box-sizing: border-box;
  display: flex;
  flex: 0 0 auto;
  flex-wrap: wrap;
  gap: 2px 8px;
  align-items: center;
  justify-content: space-between;
  min-height: 25px;
  padding: 0 12px;
  border-top: 1px solid var(--uvp-panel-border);
}

.ingress-source-total {
  font-size: 10px;
  font-weight: 500;
  color: var(--uvp-text-tertiary);
}

.ingress-source-empty,
.ingress-source-hint {
  padding: 12px 6px;
  font-size: 12px;
  color: var(--uvp-text-tertiary);
  text-align: center;
}
</style>
