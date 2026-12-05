<template>
  <div v-if="!canView" class="recording-plans-denied" role="alert">当前账号没有录像计划查看权限。</div>
  <div v-else class="recording-schedules-page">
    <div class="recording-schedules-shell">
      <div class="recording-schedules-toolbar">
        <div class="segmented schedule-view-switch" role="tablist" aria-label="录像计划视图">
          <button
            type="button"
            :class="{ active: activeView === 'plans' }"
            :aria-pressed="activeView === 'plans'"
            @click="selectInternalView('plans')"
          >
            <CalendarClock :size="14" />计划管理<span>{{ planTotal }}</span>
          </button>
          <button
            type="button"
            :class="{ active: activeView === 'status' }"
            :aria-pressed="activeView === 'status'"
            @click="selectInternalView('status')"
          >
            <Activity :size="14" />通道执行状态<span>{{ plannedExecutionChannelCount }}</span>
          </button>
        </div>
        <div class="toolbar-actions">
          <a-button class="uvp-page-action-btn uvp-refresh-btn" @click="refresh"
            ><template #icon><RefreshCw :size="15" /></template>刷新</a-button
          >
          <a-button
            v-if="activeView === 'plans'"
            class="uvp-page-action-btn uvp-create-btn"
            type="primary"
            :disabled="!canMaintain"
            @click="openCreate"
            ><template #icon><Plus :size="15" /></template>新建计划</a-button
          >
        </div>
      </div>

      <a-alert v-if="recordingContextKeyword" type="info" class="recording-context-alert">
        已从录制控制带入流上下文：<code>{{ recordingContextKeyword }}</code
        ><span v-if="recordingContextNodeId"> · 节点 #{{ recordingContextNodeId }}</span
        >。这里只将上下文作为现有执行状态查询条件，数据仍由录像计划接口按原权限返回。
      </a-alert>

      <template v-if="activeView === 'plans'">
        <s-layout-search>
          <template #fields>
            <a-input
              v-model="planFilters.keyword"
              allow-clear
              placeholder="计划名称 / 说明"
              style="width: 260px"
              @press-enter="searchPlans"
            >
              <template #prefix><Search :size="15" /></template>
            </a-input>
            <a-select v-model="planFilters.status" allow-clear placeholder="计划状态" style="width: 150px">
              <a-option value="enabled">已启用</a-option>
              <a-option value="disabled">已停用</a-option>
            </a-select>
          </template>
          <template #actions>
            <a-button type="primary" @click="searchPlans"
              ><template #icon><Search :size="15" /></template>查询</a-button
            >
            <a-button class="uvp-btn-neutral" @click="resetPlanFilters"
              ><template #icon><RotateCcw :size="15" /></template>重置</a-button
            >
          </template>
        </s-layout-search>

        <div class="schedule-table-wrap">
          <a-table
            class="uvp-data-table schedule-data-table"
            row-key="id"
            :data="plans"
            :loading="plansLoading"
            :bordered="false"
            :pagination="planPagination"
            :scroll="planTableScroll"
            @page-change="handlePlanPageChange"
            @page-size-change="handlePlanPageSizeChange"
          >
            <template #columns>
              <a-table-column title="计划名称" :width="226">
                <template #cell="{ record }">
                  <div class="schedule-name-cell">
                    <span class="schedule-icon"><CalendarDays :size="16" /></span>
                    <div>
                      <strong>{{ record.name }}</strong
                      ><small>{{ record.description }}</small>
                    </div>
                  </div>
                </template>
              </a-table-column>
              <a-table-column title="执行周期" :width="132" data-index="cycle" />
              <a-table-column title="录像时段" :width="220">
                <template #cell="{ record }"
                  ><span class="schedule-time"><Clock3 :size="14" />{{ record.timeSummary }}</span></template
                >
              </a-table-column>
              <a-table-column title="已应用通道" :width="126" align="center">
                <template #cell="{ record }">
                  <a-link
                    class="channel-count-link"
                    :title="`查看并管理 ${record.channelCount} 个已应用通道`"
                    :disabled="!canAssign"
                    @click="openAssign(record)"
                    >{{ record.channelCount }} 个</a-link
                  >
                </template>
              </a-table-column>
              <a-table-column title="状态" :width="110" align="center">
                <template #cell="{ record }">
                  <a-switch
                    v-model="record.enabled"
                    :disabled="!canMaintain"
                    :aria-label="`${record.name}${record.enabled ? '停用' : '启用'}`"
                    @change="notifyPlanStatusChange(record)"
                  />
                </template>
              </a-table-column>
              <a-table-column title="最近更新" :width="172" data-index="updatedAt" />
              <a-table-column title="操作" :width="280" align="center" fixed="right">
                <template #cell="{ record }">
                  <div class="uvp-table-actions schedule-actions">
                    <a-link class="uvp-table-action uvp-table-action--detail" @click="openDetail(record)"
                      ><template #icon><Eye :size="13" /></template>查看</a-link
                    >
                    <a-link class="uvp-table-action uvp-table-action--edit" :disabled="!canMaintain" @click="openEdit(record)"
                      ><template #icon><Pencil :size="13" /></template>编辑</a-link
                    >
                    <a-link
                      class="uvp-table-action uvp-table-action--assign"
                      :disabled="!canAssign"
                      @click="openAssign(record, 'assign')"
                      ><template #icon><Link2 :size="13" /></template>分配通道</a-link
                    >
                    <a-popconfirm
                      type="warning"
                      ok-text="删除"
                      cancel-text="取消"
                      :ok-button-props="{ status: 'danger' }"
                      :disabled="!canMaintain || deletingPlanId !== null"
                      @ok="deletePlan(record)"
                    >
                      <template #content>
                        <div class="uvp-confirm-title">删除录像计划？</div>
                        <div class="uvp-confirm-desc">
                          将删除录像计划“{{ record.name }}”。已分配通道的计划无法删除，请先解除分配。
                        </div>
                      </template>
                      <a-link
                        class="uvp-table-action uvp-table-action--delete"
                        :disabled="!canMaintain || deletingPlanId !== null"
                        ><template #icon><Trash2 :size="13" /></template>删除</a-link
                      >
                    </a-popconfirm>
                  </div>
                </template>
              </a-table-column>
            </template>
            <template #empty><a-empty description="当前筛选条件下暂无录像计划" /></template>
          </a-table>
        </div>
      </template>

      <template v-else>
        <div class="execution-workspace">
          <aside class="execution-plan-panel">
            <div class="execution-plan-heading">
              <div><strong>录像计划</strong><span>选择计划查看执行情况</span></div>
              <em>{{ plans.length }}</em>
            </div>
            <s-layout-search class="execution-plan-search">
              <template #fields>
                <a-input v-model="executionPlanKeyword" allow-clear placeholder="搜索计划名称" @input="resetExecutionPlanPaging">
                  <template #prefix><Search :size="14" /></template>
                </a-input>
              </template>
            </s-layout-search>
            <div class="execution-plan-list" @scroll.passive="handleExecutionPlanScroll">
              <button
                v-for="plan in visibleExecutionPlans"
                :key="plan.id"
                type="button"
                :class="['execution-plan-item', { active: selectedExecutionPlanId === plan.id }]"
                @click="selectExecutionPlan(plan.id)"
              >
                <span class="execution-plan-icon"><CalendarDays :size="16" /></span>
                <span class="execution-plan-main">
                  <span class="execution-plan-name"
                    ><strong>{{ plan.name }}</strong
                    ><i :class="{ enabled: plan.enabled }">{{ plan.enabled ? "启用" : "停用" }}</i></span
                  >
                  <small>{{ plan.cycle }} · {{ plan.timeSummary }}</small>
                  <span class="execution-plan-meta"
                    ><b>{{ plan.channelCount }}</b> 个关联通道</span
                  >
                </span>
              </button>
              <a-empty v-if="visibleExecutionPlans.length === 0" description="未找到匹配的录像计划" />
              <div v-else class="execution-plan-list-status">
                <span v-if="hasMoreExecutionPlans">继续滚动加载</span>
                <span v-else>已加载 {{ visibleExecutionPlans.length }} / 共 {{ executionPlanTotal }} 条</span>
              </div>
            </div>
          </aside>

          <section class="execution-channel-panel">
            <header class="execution-channel-header">
              <div class="execution-channel-title">
                <span><Activity :size="18" /></span>
                <div>
                  <strong>{{ selectedExecutionPlan?.name || "请选择录像计划" }}</strong
                  ><small>当前计划关联通道</small>
                </div>
              </div>
              <div v-if="selectedExecutionPlan" class="execution-plan-overview">
                <span
                  ><small>计划状态</small
                  ><b :class="{ enabled: selectedExecutionPlan.enabled }">{{
                    selectedExecutionPlan.enabled ? "已启用" : "已停用"
                  }}</b></span
                >
                <span
                  ><small>当前时段</small><b>{{ selectedExecutionPlan.current }}</b></span
                >
                <span
                  ><small>下次切换</small><b>{{ selectedExecutionPlan.nextChange }}</b></span
                >
              </div>
            </header>

            <s-layout-search class="execution-channel-search">
              <template #fields>
                <a-input
                  v-model="statusFilters.keyword"
                  allow-clear
                  placeholder="设备名称 / 通道名称或编码"
                  style="width: 280px"
                  @press-enter="searchStatus"
                >
                  <template #prefix><Search :size="15" /></template>
                </a-input>
                <a-select v-model="statusFilters.online" allow-clear placeholder="在线状态" style="width: 130px">
                  <a-option value="online">在线</a-option><a-option value="offline">离线</a-option>
                </a-select>
                <a-select v-model="statusFilters.state" allow-clear placeholder="执行状态" style="width: 160px">
                  <a-option value="recording">录像中</a-option><a-option value="waiting_device">等待设备上线</a-option
                  ><a-option value="outside_schedule">时段外</a-option><a-option value="idle">已关闭</a-option>
                </a-select>
              </template>
              <template #actions>
                <a-button type="primary" @click="searchStatus"
                  ><template #icon><Search :size="15" /></template>查询</a-button
                >
                <a-button class="uvp-btn-neutral" @click="resetStatusFilters"
                  ><template #icon><RotateCcw :size="15" /></template>重置</a-button
                >
              </template>
              <template #extra>
                <div class="execution-legend">
                  <span><i class="dot success" />录像中 {{ executionStats.recording }}</span>
                  <span><i class="dot warning" />异常 {{ executionStats.abnormal }}</span>
                  <span><i class="dot neutral" />未执行 {{ executionStats.idle }}</span>
                </div>
              </template>
            </s-layout-search>

            <div class="execution-channel-table-wrap">
              <a-table
                class="uvp-data-table schedule-data-table execution-data-table"
                row-key="id"
                :data="filteredExecutionChannels"
                :loading="executionChannelsLoading"
                :bordered="false"
                :pagination="executionPagination"
                :scroll="executionTableScroll"
                @page-change="handleExecutionPageChange"
                @page-size-change="handleExecutionPageSizeChange"
              >
                <template #columns>
                  <a-table-column title="通道" :width="218"
                    ><template #cell="{ record }"
                      ><div class="entity-cell">
                        <span>{{ record.name }}</span
                        ><small>{{ record.code }}</small>
                      </div></template
                    ></a-table-column
                  >
                  <a-table-column title="所属设备" :width="200"
                    ><template #cell="{ record }"
                      ><div class="entity-cell">
                        <span>{{ record.device }}</span
                        ><small>{{ record.deviceCode }}</small>
                      </div></template
                    ></a-table-column
                  >
                  <a-table-column title="在线状态" :width="104" align="center"
                    ><template #cell="{ record }"
                      ><a-badge
                        :status="record.online ? 'success' : 'normal'"
                        :text="deviceStatusLabel(!!record.online)" /></template
                  ></a-table-column>
                  <a-table-column title="计划命中" :width="104" align="center"
                    ><template #cell="{ record }"
                      ><span :class="['match-state', { matched: record.matched === '是' }]">{{ record.matched }}</span></template
                    ></a-table-column
                  >
                  <a-table-column title="实际状态" :width="144"
                    ><template #cell="{ record }"
                      ><span :class="['execution-state', stateTone(record.state)]"><i />{{ record.state }}</span></template
                    ></a-table-column
                  >
                  <a-table-column title="最近错误" :width="150"
                    ><template #cell="{ record }"
                      ><span :class="{ 'error-text': record.error !== '—' }">{{ record.error }}</span></template
                    ></a-table-column
                  >
                  <a-table-column title="下次切换" :width="152" data-index="next" />
                  <a-table-column title="证据" :width="86" align="center" fixed="right"
                    ><template #cell="{ record }"
                      ><a-link @click="openChannelEvidence(record)">诊断</a-link></template
                    ></a-table-column
                  >
                </template>
                <template #empty><a-empty description="当前计划下暂无符合条件的通道" /></template>
              </a-table>
            </div>
          </section>
        </div>
      </template>
    </div>
  </div>

  <RecordingScheduleDrawer
    v-model:visible="detailVisible"
    mode="detail"
    :plan="activePlan"
    :assigned-channels="detailChannels"
    :channels-loading="detailChannelsLoading"
    :channel-total="detailChannelTotal"
    :channel-page="detailChannelPage"
    :channel-page-size="detailChannelPageSize"
    @channel-page-change="
      detailChannelPage = $event;
      loadDetailChannels();
    "
    @channel-page-size-change="
      detailChannelPageSize = $event;
      detailChannelPage = 1;
      loadDetailChannels();
    "
  />
  <RecordingScheduleEditorDialog v-model:visible="editorVisible" :mode="editorMode" :plan="activePlan" @save="savePlan" />
  <ChannelAssignmentDialog
    v-model:visible="assignmentVisible"
    :plans="plans"
    :plan-id="activePlan?.id"
    :plan="activePlan"
    :initial-pane="assignmentPane"
    @confirm="confirmAssignment"
    @changed="handleAssignmentChanged"
  />
  <!-- ⛔ 取证弹窗同样要房规类（2026-10-15 全仓清查补上），否则面板没底色/圆角、跟别处不像一家。 -->
  <a-modal
    v-model:visible="evidenceVisible"
    :title="evidenceTitle"
    :footer="false"
    width="720px"
    modal-class="uvp-system-dialog recording-evidence-dialog"
  >
    <a-spin :loading="evidenceLoading" class="recording-evidence-spin">
      <pre class="recording-evidence">{{ evidenceText }}</pre>
    </a-spin>
  </a-modal>
</template>

<script setup lang="ts">
import { computed, onBeforeUnmount, reactive, ref, watch } from "vue";
import { Message } from "@arco-design/web-vue";
import dayjs from "dayjs";
import {
  Activity,
  CalendarClock,
  CalendarDays,
  Clock3,
  Eye,
  Link2,
  Pencil,
  Plus,
  RefreshCw,
  RotateCcw,
  Search,
  Trash2
} from "@lucide/vue";
import {
  createRecordingPlan,
  deleteRecordingPlan,
  diagnoseRecordingPlanChannel,
  getRecordingPlan,
  getRecordingPlanChannelTimeline,
  listRecordingPlanExecutionChannels,
  listRecordingPlans,
  setRecordingPlanEnabled,
  updateRecordingPlan,
  type PlanChannelStatus,
  type RecordingPlanInput,
  type RecordingPlanPeriod
} from "@/api/gb28181-recording-plan";
import RecordingScheduleDrawer from "./components/RecordingScheduleDrawer.vue";
import RecordingScheduleEditorDialog from "./components/RecordingScheduleEditorDialog.vue";
import ChannelAssignmentDialog from "./components/ChannelAssignmentDialog.vue";
import type { RecordingSchedule, ScheduleChannel, ScheduleDay } from "./types";
import { hasPermission } from "@/hooks/usePermission";
import { useDeviceStatusLabel } from "../useDeviceStatusDict";

const props = withDefaults(
  defineProps<{
    active?: boolean;
    stream?: unknown;
    nodeId?: unknown;
  }>(),
  {
    active: false
  }
);

const emit = defineEmits<{
  stats: [value: { enabledPlanTotal?: number | null; abnormalChannelTotal?: number | null }];
}>();

/** 通道在线状态文案（`device_status` 字典）。 */
const deviceStatusLabel = useDeviceStatusLabel();

function safeContext(value: unknown, maxLength: number) {
  const scalar = Array.isArray(value) ? value[0] : value;
  if (typeof scalar !== "string" && typeof scalar !== "number") return "";
  const normalized = String(scalar).trim().slice(0, maxLength);
  return /[:][/][/]|[\u0000-\u001f\u007f]/.test(normalized) ? "" : normalized;
}

const recordingContextKeyword = computed(() => safeContext(props.stream, 128));
const recordingContextNodeId = computed(() => {
  const value = safeContext(props.nodeId, 20);
  return /^\d+$/.test(value) ? value : "";
});
const canView = computed(() => hasPermission("gb28181:recording-plan:view"));
const canMaintain = computed(() => hasPermission("gb28181:recording-plan:maintain"));
const canAssign = computed(() => hasPermission("gb28181:recording-plan:assign"));
const dayNames = ["周一", "周二", "周三", "周四", "周五", "周六", "周日"];
const plans = ref<RecordingSchedule[]>([]);
const executionPlans = ref<RecordingSchedule[]>([]);
const executionChannels = ref<ScheduleChannel[]>([]);
const planTotal = ref(0);
const executionPlanTotal = ref(0);
const executionChannelTotal = ref(0);
const executionStatusCounts = ref<Record<string, number>>({});
const plansLoading = ref(false);
const deletingPlanId = ref<string | null>(null);
const executionPlansLoading = ref(false);
const executionChannelsLoading = ref(false);
const detailChannels = ref<ScheduleChannel[]>([]);
const detailChannelTotal = ref(0);
const detailChannelPage = ref(1);
const detailChannelPageSize = ref(10);
const detailChannelsLoading = ref(false);

const activeView = ref<"plans" | "status">(recordingContextKeyword.value ? "status" : "plans");
const detailVisible = ref(false);
const editorVisible = ref(false);
const assignmentVisible = ref(false);
/** 打开分配弹窗时落在哪个视角：台账「已应用通道」→ 已分配；「分配通道」/新建后 → 添加通道。 */
const assignmentPane = ref<"assigned" | "assign">("assigned");
const editorMode = ref<"create" | "edit">("create");
const activePlan = ref<RecordingSchedule | null>(null);
const selectedExecutionPlanId = ref("");
const executionPlanKeyword = ref("");
const executionPlanPageSize = 30;
const executionPlanPage = ref(1);
const planFilters = reactive({ keyword: "", status: "" });
const statusFilters = reactive({ keyword: recordingContextKeyword.value, online: "", state: "" });
const planPageState = reactive({ current: 1, pageSize: 10 });
const executionPageState = reactive({ current: 1, pageSize: 10 });
/* ⛔⛔ `y` 不能省：只给 `x` 时 Arco 不拆「表头 / 表体」两个滚动容器，整张表退化成
   一个 `overflow-y: hidden` 的内容块 —— 表头不冻结、行数超出时最后几行直接被裁掉
   （2026-10-22 实机：10 行数据只显示 9 行半，且没有任何纵向滚动条）。
   基准写法同 `system/login-log`：空表不设 `y`（避免空白撑满一屏），有行才设。
   ⛔ `minWidth` 必须等于各列 `width` 之和（计划表 226+132+220+126+110+172+280=1266，
   执行表 218+200+104+104+144+150+152+86=1158）：小于列宽和时 Arco 会把列**等比压缩**
   到容器宽度，操作列被压窄 ⇒ 内容溢出 ⇒ 底部常年挂一条只能拖十几像素的横向滚动条。 */
const planTableScroll = computed(() => ({
  x: "100%",
  minWidth: 1266,
  ...(plans.value.length ? { y: "100%" } : {})
}));
const executionTableScroll = computed(() => ({
  x: "100%",
  minWidth: 1158,
  ...(executionChannels.value.length ? { y: "100%" } : {})
}));
const evidenceVisible = ref(false);
const evidenceLoading = ref(false);
const evidenceTitle = ref("通道诊断与时间线");
const evidenceText = ref("尚未加载证据");
let generation = 0;

const visibleExecutionPlans = computed(() => executionPlans.value);
const hasMoreExecutionPlans = computed(() => executionPlans.value.length < executionPlanTotal.value);
const plannedExecutionChannelCount = computed(() => executionPlans.value.reduce((total, plan) => total + plan.channelCount, 0));
const selectedExecutionPlan = computed(
  () => executionPlans.value.find(plan => plan.id === selectedExecutionPlanId.value) || null
);
const filteredExecutionChannels = computed(() => executionChannels.value);
const executionStats = computed(() => ({
  recording: executionStatusCounts.value.recording || 0,
  abnormal: Object.entries(executionStatusCounts.value)
    .filter(([state]) => !["recording", "idle", "outside_schedule"].includes(state))
    .reduce((sum, [, count]) => sum + count, 0),
  idle: (executionStatusCounts.value.idle || 0) + (executionStatusCounts.value.outside_schedule || 0)
}));

const planPagination = computed(() => ({
  current: planPageState.current,
  pageSize: planPageState.pageSize,
  total: planTotal.value,
  showTotal: true,
  showJumper: true,
  showPageSize: true,
  pageSizeOptions: [10, 20, 50, 100]
}));
const executionPagination = computed(() => ({
  current: executionPageState.current,
  pageSize: executionPageState.pageSize,
  total: executionChannelTotal.value,
  showTotal: true,
  showJumper: true,
  showPageSize: true,
  pageSizeOptions: [10, 20, 50, 100]
}));

function searchPlans() {
  planPageState.current = 1;
  void loadPlans();
}
function searchStatus() {
  executionPageState.current = 1;
  void loadExecutionChannels();
}
function resetPlanFilters() {
  Object.assign(planFilters, { keyword: "", status: "" });
  searchPlans();
}
function resetStatusFilters() {
  Object.assign(statusFilters, { keyword: "", online: "", state: "" });
  searchStatus();
}
function selectExecutionPlan(planId: string) {
  selectedExecutionPlanId.value = planId;
  executionPageState.current = 1;
  void loadExecutionChannels();
}
function resetExecutionPlanPaging() {
  executionPlanPage.value = 1;
  executionPlans.value = [];
  void loadExecutionPlans(false);
}
function loadMoreExecutionPlans() {
  if (!hasMoreExecutionPlans.value || executionPlansLoading.value) return;
  executionPlanPage.value += 1;
  void loadExecutionPlans(true);
}
function handleExecutionPlanScroll(event: Event) {
  const target = event.currentTarget as HTMLElement;
  const nearVerticalEnd = target.scrollHeight - target.scrollTop - target.clientHeight <= 48;
  const nearHorizontalEnd = target.scrollWidth - target.scrollLeft - target.clientWidth <= 48;
  if (nearVerticalEnd || nearHorizontalEnd) loadMoreExecutionPlans();
}
function handlePlanPageChange(current: number) {
  planPageState.current = current;
  void loadPlans();
}
function handlePlanPageSizeChange(pageSize: number) {
  planPageState.pageSize = pageSize;
  planPageState.current = 1;
  void loadPlans();
}
function handleExecutionPageChange(current: number) {
  executionPageState.current = current;
  void loadExecutionChannels();
}
function handleExecutionPageSizeChange(pageSize: number) {
  executionPageState.pageSize = pageSize;
  executionPageState.current = 1;
  void loadExecutionChannels();
}
function selectInternalView(view: "plans" | "status") {
  if (activeView.value === view) return;
  activeView.value = view;
  if (!props.active || !canView.value) return;
  if (view === "plans") void loadPlans();
  else void loadExecutionPlans(false);
}
function refresh() {
  const request = activeView.value === "plans" ? loadPlans() : loadExecutionPlans(false);
  void Promise.all([request, loadEnabledPlanTotal()]).then(() => Message.success("录像计划数据已刷新"));
}
async function notifyPlanStatusChange(plan: RecordingSchedule) {
  const next = plan.enabled;
  try {
    await setRecordingPlanEnabled(Number(plan.id), next);
    Message.success(`录像计划“${plan.name}”已${next ? "启用" : "停用"}`);
    await loadEnabledPlanTotal();
  } catch {
    plan.enabled = !next;
  }
}
async function openDetail(plan: RecordingSchedule) {
  const response = await getRecordingPlan(Number(plan.id));
  activePlan.value = toSchedule(response.data);
  detailChannelPage.value = 1;
  detailVisible.value = true;
  void loadDetailChannels();
}
function openCreate() {
  activePlan.value = null;
  editorMode.value = "create";
  editorVisible.value = true;
}
async function openEdit(plan: RecordingSchedule | null) {
  if (!plan) return;
  const response = await getRecordingPlan(Number(plan.id));
  detailVisible.value = false;
  activePlan.value = toSchedule(response.data);
  editorMode.value = "edit";
  editorVisible.value = true;
}
function openAssign(plan?: RecordingSchedule | null, pane: "assigned" | "assign" = "assigned") {
  activePlan.value = plan || plans.value.find(item => item.enabled) || null;
  assignmentPane.value = pane;
  assignmentVisible.value = true;
}
async function savePlan(plan: RecordingSchedule) {
  const editing = editorMode.value === "edit" && Boolean(activePlan.value?.id);
  const response = editing
    ? await updateRecordingPlan(Number(activePlan.value?.id), toPlanInput(plan))
    : await createRecordingPlan(toPlanInput(plan));
  editorVisible.value = false;
  activePlan.value = toSchedule(response.data);
  // ⭐ 新建计划后直接接力到「分配通道」：计划没有通道等于没生效，
  // 旧流程是关掉编辑器就结束，用户还得自己再去找那一行点「分配通道」。
  const nextStep = !editing && canAssign.value;
  Message.success(editing ? "计划已更新" : nextStep ? "计划已创建，请继续为它分配通道" : "计划已创建");
  // ⛔ 先开弹窗再刷列表：台账刷新失败不该把「下一步」吞掉；
  // 弹窗内部对「列表里还没这条计划」有 props.plan 兜底。
  if (nextStep) openAssign(activePlan.value, "assign");
  await Promise.allSettled([loadPlans(), loadEnabledPlanTotal()]);
}
async function handleAssignmentChanged() {
  // 弹窗内移除通道后，台账的 channelCount 与执行状态都要重新读服务端。
  await Promise.allSettled([loadPlans(), loadEnabledPlanTotal()]);
  if (activeView.value === "status") void loadExecutionPlans(false);
}
async function confirmAssignment(payload: {
  planId: string;
  scope: "device" | "channel";
  targetIds: number[];
  channelCount: number;
}) {
  assignmentVisible.value = false;
  Message.success(
    payload.scope === "device"
      ? `已按设备为 ${payload.channelCount} 个通道分配录像计划`
      : `已为 ${payload.targetIds.length} 个通道分配录像计划`
  );
  await Promise.all([loadPlans(), loadExecutionPlans(false)]);
}
// ⛔ 2026-11-04 起删除走 a-popconfirm 气泡（确认步骤在模板里），这里只负责执行。
async function deletePlan(plan: RecordingSchedule) {
  if (!canMaintain.value || deletingPlanId.value !== null) return;
  deletingPlanId.value = plan.id;
  try {
    await deleteRecordingPlan(Number(plan.id));
    Message.success(`录像计划“${plan.name}”已删除`);
    // 删除已成功，刷新失败不应让用户再次提交删除；请求层负责展示接口错误。
    await Promise.allSettled([loadPlans(), loadEnabledPlanTotal()]);
  } catch {
    // 请求层已展示后端错误（如"已分配通道不能删除"），用户可再次点删除重试。
  } finally {
    deletingPlanId.value = null;
  }
}
function stateTone(state: ScheduleChannel["state"]) {
  if (state === "录像中") return "success";
  if (state === "等待设备上线") return "warning";
  return "neutral";
}

async function loadPlans() {
  if (!props.active || !canView.value) return;
  const requestGeneration = generation;
  plansLoading.value = true;
  try {
    const response = await listRecordingPlans({
      keyword: planFilters.keyword,
      status: planFilters.status,
      page: planPageState.current,
      pageSize: planPageState.pageSize
    });
    if (requestGeneration !== generation || !props.active) return;
    plans.value = response.data.list.map(toSchedule);
    planTotal.value = response.data.total;
  } finally {
    if (requestGeneration === generation) plansLoading.value = false;
  }
}

async function loadEnabledPlanTotal() {
  if (!props.active || !canView.value) return;
  const requestGeneration = generation;
  try {
    const response = await listRecordingPlans({ status: "enabled", page: 1, pageSize: 1 });
    if (requestGeneration !== generation || !props.active) return;
    emit("stats", { enabledPlanTotal: response.data.total });
  } catch {
    if (requestGeneration === generation && props.active) emit("stats", { enabledPlanTotal: null });
  }
}

async function loadExecutionPlans(append: boolean) {
  if (!props.active || !canView.value) return;
  const requestGeneration = generation;
  executionPlansLoading.value = true;
  try {
    if (!append) executionPlanPage.value = 1;
    const response = await listRecordingPlans({
      keyword: executionPlanKeyword.value,
      page: executionPlanPage.value,
      pageSize: executionPlanPageSize
    });
    if (requestGeneration !== generation || !props.active) return;
    const next = response.data.list.map(toSchedule);
    executionPlans.value = append
      ? [...executionPlans.value, ...next.filter(item => !executionPlans.value.some(existing => existing.id === item.id))]
      : next;
    executionPlanTotal.value = response.data.total;
    if (!selectedExecutionPlanId.value && executionPlans.value[0]) {
      selectedExecutionPlanId.value = executionPlans.value[0].id;
      void loadExecutionChannels();
    }
  } finally {
    if (requestGeneration === generation) executionPlansLoading.value = false;
  }
}

async function loadExecutionChannels() {
  if (!props.active || !canView.value) return;
  if (!selectedExecutionPlanId.value) {
    executionChannels.value = [];
    emit("stats", { abnormalChannelTotal: null });
    return;
  }
  const requestGeneration = generation;
  executionChannelsLoading.value = true;
  try {
    const response = await listRecordingPlanExecutionChannels(Number(selectedExecutionPlanId.value), {
      keyword: statusFilters.keyword,
      online: statusFilters.online,
      actualState: statusFilters.state,
      page: executionPageState.current,
      pageSize: executionPageState.pageSize
    });
    if (requestGeneration !== generation || !props.active) return;
    executionChannels.value = response.data.list.map(toScheduleChannel);
    executionChannelTotal.value = response.data.total;
    executionStatusCounts.value = response.data.statusCounts;
    emit("stats", {
      abnormalChannelTotal: Object.entries(response.data.statusCounts)
        .filter(([state]) => !["recording", "idle", "outside_schedule"].includes(state))
        .reduce((sum, [, count]) => sum + count, 0)
    });
  } finally {
    if (requestGeneration === generation) executionChannelsLoading.value = false;
  }
}

async function loadDetailChannels() {
  if (!activePlan.value || !props.active || !canView.value) return;
  const requestGeneration = generation;
  detailChannelsLoading.value = true;
  try {
    const response = await listRecordingPlanExecutionChannels(Number(activePlan.value.id), {
      page: detailChannelPage.value,
      pageSize: detailChannelPageSize.value
    });
    if (requestGeneration !== generation || !props.active) return;
    detailChannels.value = response.data.list.map(toScheduleChannel);
    detailChannelTotal.value = response.data.total;
  } finally {
    if (requestGeneration === generation) detailChannelsLoading.value = false;
  }
}

async function openChannelEvidence(channel: ScheduleChannel) {
  if (!props.active || !canView.value) return;
  evidenceVisible.value = true;
  evidenceLoading.value = true;
  evidenceTitle.value = `${channel.name} · 诊断与时间线`;
  try {
    const [diagnosis, timeline] = await Promise.all([
      diagnoseRecordingPlanChannel(Number(channel.id)),
      getRecordingPlanChannelTimeline(Number(channel.id), { page: 1, pageSize: 50 })
    ]);
    evidenceText.value = JSON.stringify({ diagnosis: diagnosis.data, timeline: timeline.data }, null, 2);
  } finally {
    evidenceLoading.value = false;
  }
}

function toSchedule(plan: {
  id: number;
  name: string;
  description: string;
  enabled: boolean;
  channelCount: number;
  periods: RecordingPlanPeriod[];
  updatedAt: string;
}): RecordingSchedule {
  const days = periodsToDays(plan.periods || []);
  return {
    id: String(plan.id),
    name: plan.name,
    description: plan.description,
    enabled: plan.enabled,
    cycle: cycleLabel(days),
    timeSummary: timeSummary(days),
    channelCount: plan.channelCount,
    updatedAt: dayjs(plan.updatedAt).format("YYYY-MM-DD HH:mm"),
    current: plan.enabled ? "由执行状态实时计算" : "计划已停用",
    nextChange: plan.enabled ? "由调度实时计算" : "—",
    days
  };
}

function periodsToDays(periods: RecordingPlanPeriod[]): ScheduleDay[] {
  return dayNames.map((name, index) => {
    const dayPeriods = periods
      .filter(period => period.weekday === index + 1)
      .map(period => ({ start: slotToTime(period.startSlot), end: slotToTime(period.endSlot) }));
    return { name, enabled: dayPeriods.length > 0, periods: dayPeriods };
  });
}

function toPlanInput(plan: RecordingSchedule): RecordingPlanInput {
  const periods = plan.days.flatMap((day, dayIndex) =>
    day.periods.map(period => ({ weekday: dayIndex + 1, startSlot: timeToSlot(period.start), endSlot: timeToSlot(period.end) }))
  );
  return { name: plan.name, description: plan.description, enabled: plan.enabled, periods };
}

function toScheduleChannel(channel: PlanChannelStatus): ScheduleChannel {
  return {
    id: String(channel.channelId),
    name: channel.channelName,
    code: channel.channelCode,
    device: channel.deviceName || channel.deviceCode,
    deviceCode: channel.deviceCode,
    online: channel.online,
    mode: channel.recordingMode === "continuous" ? "持续录像" : channel.recordingMode === "scheduled" ? "按计划" : "关闭",
    plan: selectedExecutionPlan.value?.name || activePlan.value?.name || "—",
    matched: channel.desiredState === "recording" ? "是" : "否",
    state:
      channel.actualState === "recording"
        ? "录像中"
        : channel.actualState === "waiting_device" || channel.actualState === "recovering"
          ? "等待设备上线"
          : channel.actualState === "outside_schedule"
            ? "时段外"
            : "已关闭",
    error: channel.reasonMessage || "—",
    next: channel.nextTransitionAt ? dayjs(channel.nextTransitionAt).format("MM-DD HH:mm") : "—"
  };
}

function cycleLabel(days: ScheduleDay[]) {
  const enabled = days.filter(day => day.enabled).map(day => day.name);
  if (enabled.length === 7) return "每天";
  if (enabled.join("") === "周一周二周三周四周五") return "周一至周五";
  if (enabled.join("") === "周六周日") return "周末";
  return enabled.join("、") || "未配置";
}
function timeSummary(days: ScheduleDay[]) {
  return (
    days
      .find(day => day.enabled)
      ?.periods.map(period => `${period.start}-${period.end}`)
      .join("，") || "—"
  );
}
function slotToTime(slot: number) {
  return slot === 48 ? "24:00" : `${String(Math.floor(slot / 2)).padStart(2, "0")}:${slot % 2 ? "30" : "00"}`;
}
function timeToSlot(value: string) {
  const [hour, minute] = value.split(":").map(Number);
  return hour * 2 + (minute >= 30 ? 1 : 0);
}

watch(
  [() => props.active, canView],
  ([active, allowed]) => {
    generation += 1;
    if (!active || !allowed) {
      detailVisible.value = false;
      editorVisible.value = false;
      assignmentVisible.value = false;
      evidenceVisible.value = false;
      if (!allowed) emit("stats", { enabledPlanTotal: null, abnormalChannelTotal: null });
      return;
    }
    void loadEnabledPlanTotal();
    if (activeView.value === "plans") void loadPlans();
    else void loadExecutionPlans(false);
  },
  { immediate: true }
);

watch(recordingContextKeyword, value => {
  if (!value || statusFilters.keyword === value) return;
  statusFilters.keyword = value;
  activeView.value = "status";
  if (props.active && canView.value) void loadExecutionPlans(false);
});

onBeforeUnmount(() => {
  generation += 1;
});
defineExpose({ refresh });
</script>

<style scoped lang="scss">
.recording-plans-denied {
  display: grid;
  place-items: center;
  height: 100%;
  min-height: 260px;
  color: var(--zlm-danger-600);
  background: var(--uvp-panel-bg);
  border: 1px solid var(--uvp-panel-border);
  border-radius: var(--uvp-panel-radius);
}
.recording-evidence-spin {
  display: block;
  min-height: 260px;
}
.recording-evidence {
  max-height: 520px;
  margin: 0;
  overflow: auto;
  font-family: var(--zlm-font-mono);
  font-size: 12px;
  line-height: 1.6;
  color: var(--zlm-text-2);
  overflow-wrap: anywhere;
  white-space: pre-wrap;
}
.recording-schedules-page {
  box-sizing: border-box;
  width: 100%;
  min-width: 0;
  max-width: 100vw;
  height: 100%;
  min-height: 0;
  overflow: hidden;
  color: var(--uvp-text-primary);
  contain: inline-size;
}
.recording-schedules-shell {
  box-sizing: border-box;
  display: flex;
  flex-direction: column;
  width: 100%;
  min-width: 0;
  max-width: 100%;
  height: 100%;
  min-height: 0;
  overflow: hidden;
}
.recording-schedules-toolbar {
  display: flex;
  flex: 0 0 auto;
  gap: 16px;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 10px;
}
.recording-context-alert {
  flex: 0 0 auto;
  margin-bottom: 10px;
}
.recording-context-alert code {
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
}
.schedule-view-switch button {
  display: inline-flex;
  gap: 6px;
  align-items: center;
}
.schedule-view-switch button > span {
  font-variant-numeric: tabular-nums;
  color: var(--uvp-text-tertiary);
}
.schedule-view-switch button.active > span {
  color: currentColor;
}
.toolbar-actions {
  display: flex;
  flex-wrap: wrap;
  gap: 8px;
  align-items: center;
}
.schedule-table-wrap {
  flex: 1;
  min-width: 0;
  max-width: 100%;
  min-height: 0;
  overflow: hidden;
  border-radius: 6px;
  contain: inline-size;
}
.schedule-table-wrap :deep(.uvp-data-table) {
  height: 100%;
  min-height: 0;
}
.recording-schedules-page :deep(.uvp-search-panel .arco-input-wrapper),
.recording-schedules-page :deep(.uvp-search-panel .arco-select-view) {
  box-sizing: border-box;
  background: var(--uvp-search-control-bg) !important;
  border: 1px solid var(--uvp-search-secondary-btn-border) !important;
  border-radius: 10px !important;
  box-shadow: var(--uvp-search-control-shadow) !important;
}
.recording-schedules-page :deep(.uvp-search-panel .arco-input-wrapper:focus-within),
.recording-schedules-page :deep(.uvp-search-panel .arco-select-view-focus) {
  border-color: var(--uvp-brand) !important;
  box-shadow: var(--uvp-search-control-focus-shadow) !important;
}
.recording-schedules-page :deep(.uvp-search-panel .arco-btn),
.recording-schedules-page :deep(.toolbar-actions .arco-btn) {
  box-sizing: border-box;
  border-radius: 10px;
}
.recording-schedules-page :deep(.uvp-data-table .arco-table-cell) {
  font-size: 14px;
  line-height: 22px;
}
.schedule-name-cell {
  display: flex;
  gap: 10px;
  align-items: center;
  min-width: 0;
}
.schedule-icon {
  display: grid;
  flex: 0 0 auto;
  place-items: center;
  width: 32px;
  height: 32px;
  color: var(--uvp-brand-strong);
  background: var(--uvp-brand-soft);
  border-radius: 8px;
}
.schedule-name-cell > div {
  display: flex;
  flex-direction: column;
  min-width: 0;
}
.schedule-name-cell strong,
.schedule-name-cell small {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.schedule-name-cell strong {
  font-size: 13px;
  font-weight: 650;
}
.schedule-name-cell small {
  margin-top: 2px;
  font-size: 11px;
  color: var(--uvp-text-tertiary);
}
.schedule-time {
  display: inline-flex;
  gap: 6px;
  align-items: center;
  color: var(--uvp-text-secondary);
}
.schedule-time svg {
  color: var(--uvp-text-tertiary);
}
.channel-count-link {
  display: inline-flex;
  padding: 2px 7px;
  font-weight: 650;
  color: var(--uvp-brand-strong) !important;
  text-decoration: underline;
  text-decoration-style: dotted;
  text-underline-offset: 3px;
  cursor: pointer;
  border-radius: 6px;
}
.channel-count-link:hover {
  text-decoration-style: solid;
  background: var(--uvp-brand-soft);
}
.schedule-actions {
  flex-wrap: nowrap;
  white-space: nowrap;
}
.schedule-actions .uvp-table-action--edit:not(.arco-link-disabled) {
  color: #15803d;
}
.schedule-actions .uvp-table-action--edit:not(.arco-link-disabled):hover {
  color: #15803d;
  background: rgb(34 197 94 / 10%);
}
:global(body[arco-theme="dark"] .recording-schedules-page .schedule-actions .uvp-table-action--edit:not(.arco-link-disabled)) {
  color: #4ade80;
}
.schedule-actions .uvp-table-action--assign:not(.arco-link-disabled):hover {
  color: #5a3f89;
}
:global(
  body[arco-theme="dark"] .recording-schedules-page .schedule-actions .uvp-table-action--assign:not(.arco-link-disabled):hover
) {
  color: #c4b5fd;
}
.schedule-actions .uvp-table-action--delete:not(.arco-link-disabled):hover {
  color: var(--uvp-danger);
}
.execution-workspace {
  display: flex;
  flex: 1;
  gap: 12px;
  min-width: 0;
  min-height: 0;
}
.execution-plan-panel {
  box-sizing: border-box;
  display: flex;
  flex-direction: column;
  width: 276px;
  min-width: 276px;
  min-height: 0;
  padding: 16px 14px;
  background: var(--uvp-panel-bg);
  border: 1px solid var(--uvp-panel-border);
  border-radius: 12px;
}
.execution-plan-heading {
  display: flex;
  gap: 12px;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 14px;
}
.execution-plan-heading > div {
  display: flex;
  flex-direction: column;
  min-width: 0;
}
.execution-plan-heading strong {
  font-size: 14px;
  font-weight: 680;
}
.execution-plan-heading span {
  margin-top: 3px;
  font-size: 11px;
  color: var(--uvp-text-tertiary);
}
.execution-plan-heading em {
  display: grid;
  flex: 0 0 auto;
  place-items: center;
  width: 28px;
  height: 24px;
  font-size: 12px;
  font-style: normal;
  font-weight: 680;
  color: var(--uvp-brand-strong);
  background: var(--uvp-brand-soft);
  border-radius: 7px;
}
.execution-plan-search {
  flex: 0 0 auto;
  margin-bottom: 12px;
}
.execution-plan-search :deep(.uvp-search-panel__surface) {
  display: block;
  padding: 0;
  background: transparent;
  border: 0;
  border-radius: 0;
  box-shadow: none;
}
.execution-plan-search :deep(.uvp-search-panel__main),
.execution-plan-search :deep(.uvp-search-panel__fields),
.execution-plan-search :deep(.arco-input-wrapper) {
  width: 100%;
}
.execution-plan-list {
  display: flex;
  flex: 1;
  flex-direction: column;
  gap: 8px;
  min-height: 0;
  padding-right: 3px;
  overflow-y: auto;
}
.execution-plan-list-status {
  flex: 0 0 auto;
  padding: 8px 4px 2px;
  font-size: 11px;
  color: var(--uvp-text-tertiary);
  text-align: center;
}
.execution-plan-item {
  display: flex;
  gap: 10px;
  align-items: flex-start;
  width: 100%;
  min-width: 0;
  padding: 12px;
  color: var(--uvp-text-primary);
  text-align: left;
  cursor: pointer;
  background: transparent;
  border: 1px solid var(--uvp-border-subtle);
  border-radius: 10px;
  transition:
    background-color 0.15s ease,
    border-color 0.15s ease,
    box-shadow 0.15s ease;
}
.execution-plan-item:hover {
  background: var(--uvp-table-row-hover-bg);
  border-color: var(--uvp-panel-border);
}
.execution-plan-item.active {
  background: var(--uvp-brand-soft);
  border-color: color-mix(in srgb, var(--uvp-brand) 42%, transparent);
  box-shadow: inset 3px 0 0 var(--uvp-brand);
}
.execution-plan-icon {
  display: grid;
  flex: 0 0 auto;
  place-items: center;
  width: 30px;
  height: 30px;
  color: var(--uvp-text-tertiary);
  background: var(--uvp-table-header-bg);
  border-radius: 8px;
}
.execution-plan-item.active .execution-plan-icon {
  color: var(--uvp-brand-strong);
  background: var(--uvp-panel-bg);
}
.execution-plan-main {
  display: flex;
  flex: 1;
  flex-direction: column;
  min-width: 0;
}
.execution-plan-name {
  display: flex;
  gap: 8px;
  align-items: center;
  justify-content: space-between;
  min-width: 0;
}
.execution-plan-name strong {
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 13px;
  font-weight: 650;
  white-space: nowrap;
}
.execution-plan-name i {
  flex: 0 0 auto;
  font-size: 10px;
  font-style: normal;
  color: var(--uvp-text-tertiary);
}
.execution-plan-name i.enabled {
  color: rgb(var(--green-6));
}
.execution-plan-main > small {
  margin-top: 5px;
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 10px;
  color: var(--uvp-text-tertiary);
  white-space: nowrap;
}
.execution-plan-meta {
  margin-top: 8px;
  font-size: 11px;
  color: var(--uvp-text-secondary);
}
.execution-plan-meta b {
  font-size: 13px;
  font-weight: 680;
  color: var(--uvp-brand-strong);
}
.execution-channel-panel {
  display: flex;
  flex: 1;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
  background: var(--uvp-panel-bg);
  border: 1px solid var(--uvp-panel-border);
  border-radius: 12px;
}
.execution-channel-header {
  display: flex;
  flex: 0 0 auto;
  gap: 18px;
  align-items: center;
  justify-content: space-between;
  min-height: 76px;
  padding: 14px 18px;
  background: var(--uvp-search-panel-bg);
  border-bottom: 1px solid var(--uvp-panel-border);
}
.execution-channel-title {
  display: flex;
  gap: 10px;
  align-items: center;
  min-width: 180px;
}
.execution-channel-title > span {
  display: grid;
  flex: 0 0 auto;
  place-items: center;
  width: 36px;
  height: 36px;
  color: var(--uvp-brand-strong);
  background: var(--uvp-brand-soft);
  border-radius: 9px;
}
.execution-channel-title > div {
  display: flex;
  flex-direction: column;
  min-width: 0;
}
.execution-channel-title strong {
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 15px;
  font-weight: 680;
  white-space: nowrap;
}
.execution-channel-title small {
  margin-top: 3px;
  font-size: 11px;
  color: var(--uvp-text-tertiary);
}
.execution-plan-overview {
  display: flex;
  align-items: stretch;
  min-width: 0;
}
.execution-plan-overview > span {
  display: flex;
  flex-direction: column;
  gap: 4px;
  min-width: 118px;
  max-width: 230px;
  padding: 0 16px;
  border-left: 1px solid var(--uvp-border-subtle);
}
.execution-plan-overview small {
  font-size: 10px;
  color: var(--uvp-text-tertiary);
}
.execution-plan-overview b {
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 12px;
  font-weight: 620;
  color: var(--uvp-text-secondary);
  white-space: nowrap;
}
.execution-plan-overview b.enabled {
  color: rgb(var(--green-6));
}
.execution-channel-search {
  flex: 0 0 auto;
  margin: 12px;
}
.execution-channel-table-wrap {
  flex: 1;
  min-width: 0;
  min-height: 0;
  margin: 0 12px 12px;
  overflow: hidden;
  border-radius: 8px;
}
.execution-channel-table-wrap :deep(.uvp-data-table) {
  height: 100%;
  min-height: 0;
}
.execution-legend {
  display: flex;
  gap: 14px;
  align-items: center;
  min-height: 44px;
  font-size: 12px;
  color: var(--uvp-text-secondary);
}
.execution-legend span {
  display: inline-flex;
  gap: 5px;
  align-items: center;
  white-space: nowrap;
}
.dot,
.execution-state i {
  width: 7px;
  height: 7px;
  background: var(--uvp-text-disabled);
  border-radius: 50%;
}
.dot.success,
.execution-state.success i {
  background: rgb(var(--green-6));
}
.dot.warning,
.execution-state.warning i {
  background: rgb(var(--orange-6));
}
.entity-cell {
  display: flex;
  flex-direction: column;
  min-width: 0;
}
.entity-cell span,
.entity-cell small {
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}
.entity-cell small {
  margin-top: 2px;
  font-family: ui-monospace, SFMono-Regular, Menlo, monospace;
  font-size: 10px;
  color: var(--uvp-text-tertiary);
}
.match-state {
  color: var(--uvp-text-tertiary);
}
.match-state.matched {
  font-weight: 620;
  color: var(--uvp-brand-strong);
}
.execution-state {
  display: inline-flex;
  gap: 6px;
  align-items: center;
  color: var(--uvp-text-secondary);
}
.execution-state.success {
  color: rgb(var(--green-6));
}
.execution-state.warning,
.error-text {
  color: var(--uvp-warning);
}

@media (width <= 768px) {
  .recording-schedules-toolbar {
    flex-wrap: wrap;
    gap: 10px;
    align-items: stretch;
  }
  .schedule-view-switch {
    flex: 1 0 auto;
  }
  .schedule-view-switch button {
    flex: 1;
    justify-content: center;
  }
  .toolbar-actions {
    justify-content: flex-end;
    width: 100%;
  }
  .recording-schedules-page :deep(.uvp-search-panel__fields),
  .recording-schedules-page :deep(.uvp-search-panel__fields > *) {
    width: 100% !important;
  }
  .execution-legend {
    display: none;
  }
  .execution-workspace {
    flex-direction: column;
    overflow-y: auto;
  }
  .execution-plan-panel {
    flex: 0 0 auto;
    width: auto;
    min-width: 0;
    min-height: 210px;
  }
  .execution-plan-list {
    flex-direction: row;
    overflow: auto hidden;
  }
  .execution-plan-item {
    flex: 0 0 230px;
    width: 230px;
  }
  .execution-channel-panel {
    flex: 0 0 auto;
    min-height: 560px;
  }
  .execution-channel-header {
    flex-direction: column;
    align-items: flex-start;
  }
  .execution-plan-overview {
    width: 100%;
  }
  .execution-plan-overview > span {
    flex: 1;
    min-width: 0;
    padding: 0 10px;
  }
  .execution-plan-overview > span:first-child {
    padding-left: 0;
    border-left: 0;
  }
}
</style>
