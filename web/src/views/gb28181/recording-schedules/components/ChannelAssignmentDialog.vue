<template>
  <a-modal
    :visible="visible"
    :width="'min(1240px, 98vw)'"
    modal-class="uvp-system-dialog channel-assignment-dialog"
    align-center
    :modal-style="{
      height: 'min(860px, calc(100vh - 32px))',
      maxHeight: 'calc(100vh - 32px)',
      display: 'flex',
      flexDirection: 'column'
    }"
    :body-style="{ flex: '1 1 auto', minHeight: 0, maxHeight: 'none', overflow: 'hidden' }"
    :mask-closable="false"
    :esc-to-close="true"
    unmount-on-close
    @update:visible="emit('update:visible', $event)"
    @cancel="close"
  >
    <template #title>
      <div class="assignment-title">
        <span><Link2 :size="18" /></span>
        <div>
          <strong>分配录像计划</strong><small>{{ selectedPlan?.name || "—" }} · 查看已分配通道或继续添加</small>
        </div>
      </div>
    </template>

    <div class="assignment-content">
      <!-- 计划摘要压成一行：旧版是一个 4 列表格块（约 110px 高），把表格挤得只剩表头，
           现在只留「名称 + 状态 + 周期 + 时段 + 已分配数量」，纵向空间全让给数据表。 -->
      <section v-if="selectedPlan" class="assignment-plan-strip">
        <div class="plan-strip-title">
          <span class="plan-strip-label">当前录像计划</span>
          <strong>{{ selectedPlan.name }}</strong>
          <a-tag :color="selectedPlan.enabled ? 'green' : 'gray'">{{ selectedPlan.enabled ? "已启用" : "已停用" }}</a-tag>
        </div>
        <dl class="plan-strip-meta">
          <div>
            <dt>执行周期</dt>
            <dd>{{ selectedPlan.cycle }}</dd>
          </div>
          <div>
            <dt>录像时段</dt>
            <dd>{{ selectedPlan.timeSummary }}</dd>
          </div>
          <div>
            <dt>已分配通道</dt>
            <dd>
              <b>{{ planChannelCount }}</b> 个
            </dd>
          </div>
        </dl>
      </section>
      <a-alert v-else type="error">当前录像计划不存在或已被删除，请关闭后刷新台账。</a-alert>
      <a-alert v-if="selectedPlan && !selectedPlan.enabled && pane === 'assign'" type="warning" class="assignment-plan-warning"
        >当前计划已停用，不能新增分配，请先启用计划。</a-alert
      >

      <!-- 两个视角：已分配（管理/移除）与添加通道（挑设备或通道分配）。
           从台账「已应用通道」链接进来默认落在「已分配」，一眼能看到已经在计划里的通道。 -->
      <div class="assignment-pane-bar">
        <div class="segmented assignment-pane-switch" role="tablist" aria-label="录像计划通道视角">
          <button
            type="button"
            :class="{ active: pane === 'assigned' }"
            :aria-pressed="pane === 'assigned'"
            @click="switchPane('assigned')"
          >
            <ListChecks :size="14" />已分配通道<span>{{ planChannelCount }}</span>
          </button>
          <button
            type="button"
            :class="{ active: pane === 'assign' }"
            :aria-pressed="pane === 'assign'"
            @click="switchPane('assign')"
          >
            <Plus :size="14" />添加通道
          </button>
        </div>
        <span class="pane-hint">{{
          pane === "assigned" ? "这里列出已在本计划内的通道，可勾选批量移出，也可逐个移除" : "按设备或按通道选择，确认后立即生效"
        }}</span>
      </div>

      <section v-if="pane === 'assigned'" class="assignment-assigned-section">
        <div class="assignment-filters assigned-filters">
          <a-input v-model="assignedKeyword" allow-clear placeholder="输入通道名称、编码或所属设备" @press-enter="searchAssigned">
            <template #prefix><Search :size="15" /></template>
          </a-input>
          <a-button type="primary" @click="searchAssigned"
            ><template #icon><Search :size="14" /></template>查询</a-button
          >
          <a-button class="uvp-btn-neutral" @click="resetAssignedSearch">重置</a-button>
          <a-button class="uvp-btn-neutral" :loading="assignedLoading" @click="loadAssigned"
            ><template #icon><RefreshCw :size="14" /></template>刷新</a-button
          >
        </div>

        <!-- 批量操作行：只在有勾选时出现，常驻会把表格高度抢走（这段空间是留给数据的）。 -->
        <div v-if="selectedAssignedKeys.length" class="selection-actions assigned-selection-actions">
          <span class="assigned-selection-count">已选 {{ selectedAssignedKeys.length }} 个通道</span>
          <a-popconfirm
            type="warning"
            ok-text="批量移除"
            cancel-text="取消"
            :ok-button-props="{ status: 'danger' }"
            :disabled="bulkRemoving"
            @ok="removeSelectedChannels"
          >
            <template #content>
              <div class="uvp-confirm-title">从计划中移除选中的 {{ selectedAssignedKeys.length }} 个通道？</div>
              <div class="uvp-confirm-desc">
                这些通道将退出“{{ selectedPlan?.name }}”，录像模式会改为关闭。已录制的内容不受影响。
              </div>
            </template>
            <a-button status="danger" :loading="bulkRemoving" :disabled="bulkRemoving">
              <template #icon><Trash2 :size="14" /></template>批量移除
            </a-button>
          </a-popconfirm>
          <a-link :disabled="bulkRemoving" @click="clearAssignedSelection">清空已选</a-link>
        </div>

        <a-table
          v-model:selected-keys="selectedAssignedKeys"
          class="uvp-data-table assignment-assigned-table"
          row-key="channelId"
          :data="assignedRows"
          :loading="assignedLoading"
          :pagination="assignedPagination"
          :bordered="false"
          :row-selection="assignedRowSelection"
          :scroll="{ x: 920, y: 1 }"
          @page-change="handleAssignedPageChange"
          @page-size-change="handleAssignedPageSizeChange"
        >
          <template #columns>
            <a-table-column title="通道名称" :width="240">
              <template #cell="{ record }"
                ><div class="entity-cell">
                  <span>{{ record.name || "—" }}</span>
                  <small class="entity-code">{{ record.code }}</small>
                </div></template
              >
            </a-table-column>
            <a-table-column title="所属设备" :width="220">
              <template #cell="{ record }"
                ><div class="entity-cell">
                  <span>{{ record.deviceName || "—" }}</span>
                  <small class="entity-code">{{ record.deviceCode }}</small>
                </div></template
              >
            </a-table-column>
            <a-table-column title="在线状态" :width="100" align="center">
              <template #cell="{ record }"
                ><a-badge :status="record.online ? 'success' : 'normal'" :text="deviceStatusLabel(!!record.online)"
              /></template>
            </a-table-column>
            <a-table-column title="执行状态" :width="140" align="center">
              <template #cell="{ record }"
                ><a-tag :color="stateTagColor(record.actualState)">{{ stateLabel(record.actualState) }}</a-tag></template
              >
            </a-table-column>
            <a-table-column title="操作" :width="120" align="center" fixed="right">
              <template #cell="{ record }">
                <!-- ⛔ 移除**不看计划启停**：台账删除前要求「先解除分配」，
                     计划停用后正是最需要清理通道的时候，卡住就再也删不掉计划。 -->
                <a-popconfirm
                  type="warning"
                  ok-text="移除"
                  cancel-text="取消"
                  :ok-button-props="{ status: 'danger' }"
                  :disabled="removingChannelId !== null || bulkRemoving"
                  @ok="removeChannel(record)"
                >
                  <template #content>
                    <div class="uvp-confirm-title">从计划中移除该通道？</div>
                    <div class="uvp-confirm-desc">
                      通道“{{ record.name }}”将退出“{{ selectedPlan?.name }}”，其录像模式会改为关闭。已录制的内容不受影响。
                    </div>
                  </template>
                  <a-link class="uvp-table-action uvp-table-action--delete" :disabled="removingChannelId !== null || bulkRemoving"
                    ><template #icon><Trash2 :size="13" /></template>移除</a-link
                  >
                </a-popconfirm>
              </template>
            </a-table-column>
          </template>
          <template #empty><a-empty description="当前计划下还没有已分配的通道" /></template>
        </a-table>
      </section>

      <section v-else class="assignment-channel-section">
        <div class="assignment-scope-bar">
          <div class="segmented assignment-scope-switch" role="tablist" aria-label="分配范围">
            <button
              type="button"
              :class="{ active: selectionScope === 'device' }"
              :aria-pressed="selectionScope === 'device'"
              @click="switchScope('device')"
            >
              按设备
            </button>
            <button
              type="button"
              :class="{ active: selectionScope === 'channel' }"
              :aria-pressed="selectionScope === 'channel'"
              @click="switchScope('channel')"
            >
              按通道
            </button>
          </div>
          <span class="scope-hint">{{
            selectionScope === "device" ? "选中设备后，将应用到该设备下全部有权限通道" : "按通道精确选择，不影响同设备的其他通道"
          }}</span>
          <span class="scope-count">{{ selectionSummary }}</span>
        </div>

        <div class="assignment-filters">
          <a-input
            v-model="keyword"
            allow-clear
            :placeholder="selectionScope === 'device' ? '输入设备名称或国标编码' : '输入通道名称、编码或所属设备'"
            @press-enter="applySearch"
          >
            <template #prefix><Search :size="15" /></template>
          </a-input>
          <a-select v-model="onlineFilter" :options="onlineFilterOptions" />
          <a-button type="primary" @click="applySearch"
            ><template #icon><Search :size="14" /></template>查询</a-button
          >
          <a-button class="uvp-btn-neutral" @click="resetSearch">重置</a-button>
        </div>

        <!-- 已选清空入口：仅在有勾选时出现，右侧对齐。 -->
        <div v-if="selectedTargetCount" class="selection-actions">
          <a-link @click="clearSelection">清空已选（{{ selectedTargetCount }}）</a-link>
        </div>

        <a-table
          v-if="selectionScope === 'device'"
          v-model:selected-keys="selectedDeviceKeys"
          class="uvp-data-table assignment-channel-table"
          row-key="id"
          :data="assignmentRows"
          :loading="loading"
          :pagination="assignmentPagination"
          :bordered="false"
          :row-selection="deviceRowSelection"
          :row-class="rowClass"
          :scroll="{ x: 860, y: 1 }"
          @page-change="handlePageChange"
          @page-size-change="handlePageSizeChange"
        >
          <template #columns>
            <a-table-column title="设备名称" :width="260">
              <template #cell="{ record }"
                ><div class="entity-cell">
                  <span>{{ record.name || "—" }}</span>
                  <!-- 已占用：名称后跟一个弱化标签，配合整行置灰与禁用勾选 -->
                  <small v-if="record.bound" class="bound-hint">已被录像计划占用</small>
                </div></template
              >
            </a-table-column>
            <a-table-column title="设备 ID" :width="240">
              <template #cell="{ record }"
                ><div class="entity-cell">
                  <small class="entity-code">{{ record.code }}</small>
                </div></template
              >
            </a-table-column>
            <a-table-column title="通道数" :width="110" align="center">
              <template #cell="{ record }"
                ><span class="channel-count">{{ record.channelCount || 0 }}</span></template
              >
            </a-table-column>
            <a-table-column title="在线状态" :width="100" align="center">
              <template #cell="{ record }"
                ><a-badge :status="record.online ? 'success' : 'normal'" :text="deviceStatusLabel(!!record.online)"
              /></template>
            </a-table-column>
          </template>
        </a-table>

        <a-table
          v-else
          v-model:selected-keys="selectedChannelKeys"
          class="uvp-data-table assignment-channel-table"
          row-key="id"
          :data="assignmentRows"
          :loading="loading"
          :pagination="assignmentPagination"
          :bordered="false"
          :row-selection="channelRowSelection"
          :row-class="rowClass"
          :scroll="{ x: 900, y: 1 }"
          @page-change="handlePageChange"
          @page-size-change="handlePageSizeChange"
        >
          <template #columns>
            <a-table-column title="通道名称" :width="240">
              <template #cell="{ record }"
                ><div class="entity-cell">
                  <span>{{ record.name || "—" }}</span>
                  <small v-if="record.bound" class="bound-hint">已被录像计划占用</small>
                </div></template
              >
            </a-table-column>
            <a-table-column title="通道 ID" :width="220">
              <template #cell="{ record }"
                ><div class="entity-cell">
                  <small class="entity-code">{{ record.code }}</small>
                </div></template
              >
            </a-table-column>
            <a-table-column title="所属设备" :width="220"
              ><template #cell="{ record }"
                ><div class="entity-cell">
                  <span>{{ record.deviceCode || "—" }}</span>
                </div></template
              ></a-table-column
            >
            <a-table-column title="在线状态" :width="100" align="center"
              ><template #cell="{ record }"
                ><a-badge :status="record.online ? 'success' : 'normal'" :text="deviceStatusLabel(!!record.online)" /></template
            ></a-table-column>
          </template>
        </a-table>
      </section>
    </div>

    <template #footer>
      <div class="assignment-footer">
        <span>{{ footerHint }}</span>
        <a-space>
          <a-button @click="close" class="uvp-btn-neutral">{{ pane === "assigned" ? "关闭" : "取消" }}</a-button>
          <a-button
            v-if="pane === 'assign'"
            type="primary"
            :loading="submitting"
            :disabled="!selectedPlan?.enabled || !selectedTargetCount"
            @click="confirm"
          >
            <template #icon><Check :size="15" /></template>
            确认分配
          </a-button>
          <a-button v-else type="primary" @click="switchPane('assign')"
            ><template #icon><Plus :size="15" /></template>添加通道</a-button
          >
        </a-space>
      </div>
    </template>
  </a-modal>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from "vue";
import { Message } from "@arco-design/web-vue";
import { Check, Link2, ListChecks, Plus, RefreshCw, Search, Trash2 } from "@lucide/vue";
import {
  assignRecordingPlan,
  listRecordingPlanChannels,
  listRecordingPlanDevices,
  listRecordingPlanExecutionChannels,
  setRecordingPlanChannelMode,
  type AssignmentOption,
  type PlanChannelStatus
} from "@/api/gb28181-recording-plan";
import type { RecordingSchedule } from "../types";
import { useDeviceStatusLabel } from "../../useDeviceStatusDict";

type AssignmentScope = "device" | "channel";
type OnlineFilter = "all" | "online";
/** 弹窗的两个视角：已分配（管理已有通道）/ 添加通道（挑新通道分配）。 */
export type AssignmentPane = "assigned" | "assign";

const props = withDefaults(
  defineProps<{
    visible: boolean;
    plans: RecordingSchedule[];
    planId?: string;
    /** 当前计划对象（兜底）：新建后立刻接力分配时，台账列表未必刷到这条记录。 */
    plan?: RecordingSchedule | null;
    initialPane?: AssignmentPane;
  }>(),
  {
    plan: null,
    initialPane: "assigned"
  }
);
const emit = defineEmits<{
  (event: "update:visible", value: boolean): void;
  (event: "confirm", payload: { planId: string; scope: AssignmentScope; targetIds: number[]; channelCount: number }): void;
  /** 已分配通道发生变化（移除），台账需要重新读取 channelCount。 */
  (event: "changed"): void;
}>();

/** 通道在线状态文案（`device_status` 字典）。 */
const deviceStatusLabel = useDeviceStatusLabel();

const pane = ref<AssignmentPane>("assigned");
const selectionScope = ref<AssignmentScope>("device");
const selectedDeviceKeys = ref<number[]>([]);
const selectedChannelKeys = ref<number[]>([]);
const keyword = ref("");
const appliedKeyword = ref("");
const onlineFilter = ref<OnlineFilter>("all");
const paginationState = reactive({ current: 1, pageSize: 20 });
const selectedPlan = computed(
  () => props.plans.find(item => item.id === props.planId) || (props.plan?.id === props.planId ? props.plan : null)
);

/* ---------- 已分配通道 ---------- */
const assignedData = ref<PlanChannelStatus[]>([]);
const assignedTotal = ref(0);
const assignedLoading = ref(false);
const assignedKeyword = ref("");
const appliedAssignedKeyword = ref("");
const assignedPaginationState = reactive({ current: 1, pageSize: 20 });
const removingChannelId = ref<number | null>(null);
/** 已分配表的勾选（批量移除用）。 */
const selectedAssignedKeys = ref<number[]>([]);
const bulkRemoving = ref(false);
/**
 * 批量移除的并发上限：每一次移除都是独立的 PATCH（服务端单独事务），
 * 全量并发会在通道多时把连接池打满，一批 5 个既有速度又不至于压垮服务端。
 */
const BULK_REMOVE_CONCURRENCY = 5;
const assignedRowSelection = computed(() => ({
  type: "checkbox" as const,
  showCheckedAll: true
}));
/**
 * 计划当前已分配通道数：**以服务端返回为准**，本地只做「移除成功 -1」的即时反馈
 * （台账 props 在弹窗打开期间是快照，不跟着变）。
 */
const planChannelCount = ref(0);

/* ---------- 添加通道候选 ---------- */
const assignmentOptions = ref<AssignmentOption[]>([]);
const total = ref(0);
const loading = ref(false);
const submitting = ref(false);
const onlineFilterOptions = computed(() =>
  selectionScope.value === "device"
    ? [
        { label: "全部设备", value: "all" },
        { label: "仅显示在线设备", value: "online" }
      ]
    : [
        { label: "全部通道", value: "all" },
        { label: "仅显示在线通道", value: "online" }
      ]
);
const selectedTargetCount = computed(() =>
  selectionScope.value === "device" ? selectedDeviceKeys.value.length : selectedChannelKeys.value.length
);
const selectionSummary = computed(() =>
  selectionScope.value === "device"
    ? `已选 ${selectedDeviceKeys.value.length} 台设备`
    : `已选 ${selectedChannelKeys.value.length} 个通道`
);

/**
 * 已被录像计划占用的候选**不可勾选**（老板选方案B：提交前就告知结果）。
 *
 * ⛔⛔ Arco 表格的「按行禁用」**只认数据行上的 `record.disabled`**：
 * 实测 `rowSelection.disabled`（哪怕写成按行返回的函数）**完全不生效** ——
 * `table-operation-td.js` 里是 `"disabled": Boolean(props.record.disabled)`。
 * 所以这里给候选行**注入** disabled 字段，而不是配 rowSelection。
 * （rowSelection 只负责 type/showCheckedAll。）
 */
type AssignmentRow = AssignmentOption & { disabled?: boolean };
function rowDisabled(record: AssignmentOption): boolean {
  return !!record.bound;
}
/** 已占用行的行class，供置灰样式命中（Arco 不会自动加）。 */
function rowClass(record: AssignmentOption): string {
  return record.bound ? "row-bounded" : "";
}
const deviceRowSelection = computed(() => ({
  type: "checkbox" as const,
  showCheckedAll: true
}));
const channelRowSelection = computed(() => ({
  type: "checkbox" as const,
  showCheckedAll: true
}));
/** 候选数据：注入按行 disabled（Arco 只认 record.disabled）。 */
const assignmentRows = computed<AssignmentRow[]>(() =>
  assignmentOptions.value.map(item => ({ ...item, disabled: rowDisabled(item) }))
);
const footerSummary = computed(() => {
  if (!selectedPlan.value) return "未找到当前录像计划";
  if (selectionScope.value === "device")
    return `将为 ${selectedDeviceKeys.value.length} 台设备下当前有权限的通道分配“${selectedPlan.value.name}”`;
  return `将为 ${selectedChannelKeys.value.length} 个通道分配“${selectedPlan.value.name}”`;
});
const footerHint = computed(() => {
  if (!selectedPlan.value) return "未找到当前录像计划";
  if (pane.value === "assigned")
    return `本计划已分配 ${planChannelCount.value} 个通道；勾选后批量移除，或逐行移除——移除后通道退出计划、录像模式改为关闭`;
  return footerSummary.value;
});
const assignmentPagination = computed(() => ({
  current: paginationState.current,
  pageSize: paginationState.pageSize,
  total: total.value,
  showTotal: true,
  showJumper: true,
  showPageSize: true,
  pageSizeOptions: [20, 50, 100]
}));
const assignedPagination = computed(() => ({
  current: assignedPaginationState.current,
  pageSize: assignedPaginationState.pageSize,
  total: assignedTotal.value,
  showTotal: true,
  showJumper: true,
  showPageSize: true,
  pageSizeOptions: [20, 50, 100]
}));
/** 已分配通道的展示行：接口字段是 channelName/channelCode，表格里统一成 name/code。 */
type AssignedRow = {
  channelId: number;
  name: string;
  code: string;
  deviceName: string;
  deviceCode: string;
  online: boolean;
  actualState: string;
};
const assignedRows = computed<AssignedRow[]>(() =>
  assignedData.value.map(item => ({
    channelId: item.channelId,
    name: item.channelName,
    code: item.channelCode,
    deviceName: item.deviceName,
    deviceCode: item.deviceCode,
    online: item.online,
    actualState: item.actualState
  }))
);

function stateLabel(state: string): string {
  if (state === "recording") return "录像中";
  if (state === "waiting_device" || state === "recovering") return "等待设备上线";
  if (state === "outside_schedule") return "时段外";
  return "已关闭";
}
function stateTagColor(state: string): string {
  if (state === "recording") return "green";
  if (state === "waiting_device" || state === "recovering") return "orange";
  return "gray";
}

function close() {
  emit("update:visible", false);
}

async function confirm() {
  if (!selectedPlan.value || !selectedTargetCount.value) return;
  const targetIds = selectionScope.value === "device" ? selectedDeviceKeys.value : selectedChannelKeys.value;
  submitting.value = true;
  try {
    const response = await assignRecordingPlan(Number(selectedPlan.value.id), {
      type: selectionScope.value,
      ids: [...targetIds]
    });
    const conflicts = response.data.items.filter(item => item.status !== "assigned").length;
    // ⚠️ 必须把「已被其他计划占用」单独挑出来说：笼统的"M 项未分配"让用户不知道
    // 该换哪几个（此前正是这个缺口）。这里按 status 分类计数。
    const takenCount = response.data.items.filter(item => item.status === "conflict").length;
    if (conflicts) {
      const assigned = response.data.assignedCount;
      if (takenCount && takenCount === conflicts) {
        Message.warning(`成功分配 ${assigned} 个通道，${takenCount} 个已被其他录像计划占用，未分配`);
      } else {
        Message.warning(
          `成功分配 ${assigned} 个通道，${conflicts} 项未分配${takenCount ? `（其中 ${takenCount} 个已被其他录像计划占用）` : ""}`
        );
      }
    }
    emit("confirm", {
      planId: selectedPlan.value.id,
      scope: selectionScope.value,
      targetIds: [...targetIds],
      channelCount: response.data.assignedCount
    });
  } finally {
    submitting.value = false;
  }
}

/** 从计划里移除一个已分配通道：复用「录相模式切换」接口把通道模式置为关闭，
 * 服务端会同时删除计划绑定、清掉计划状态（见 AssignmentService.SetMode）。 */
async function removeChannel(record: AssignedRow) {
  if (!selectedPlan.value || removingChannelId.value !== null || bulkRemoving.value) return;
  removingChannelId.value = record.channelId;
  try {
    await setRecordingPlanChannelMode(record.channelId, "off");
    planChannelCount.value = Math.max(0, planChannelCount.value - 1);
    Message.success(`通道“${record.name}”已从该计划移除`);
    emit("changed");
    await loadAssigned();
  } finally {
    removingChannelId.value = null;
  }
}

/**
 * 批量移除勾选的已分配通道。
 *
 * 与单行移除走同一个接口（`recording-mode = off`），差别只在**逐条成败单独计数**：
 * 通道多时个别会失败（设备刚被删、通道被别处占用等），不能当作整体成功，
 * 也不能因为一个失败就回滚其余已生效的移除（服务端每条都是独立事务，没有批量事务）。
 */
async function removeSelectedChannels() {
  if (!selectedPlan.value || bulkRemoving.value) return;
  const ids = [...selectedAssignedKeys.value];
  if (!ids.length) return;
  bulkRemoving.value = true;
  let succeeded = 0;
  let failed = 0;
  try {
    for (let start = 0; start < ids.length; start += BULK_REMOVE_CONCURRENCY) {
      const batch = ids.slice(start, start + BULK_REMOVE_CONCURRENCY);
      const results = await Promise.allSettled(batch.map(id => setRecordingPlanChannelMode(id, "off")));
      for (const result of results) {
        if (result.status === "fulfilled") succeeded += 1;
        else failed += 1;
      }
    }
  } finally {
    bulkRemoving.value = false;
    selectedAssignedKeys.value = [];
    // 只按成功数递减，失败的通道仍在计划里（随后的 loadAssigned 会用服务端 total 校正）。
    planChannelCount.value = Math.max(0, planChannelCount.value - succeeded);
    if (succeeded && failed) {
      Message.warning(`已移除 ${succeeded} 个通道，${failed} 个移除失败，请刷新后重试失败的通道`);
    } else if (succeeded) {
      Message.success(`已从该计划移除 ${succeeded} 个通道`);
    } else {
      Message.warning("批量移除失败，请刷新后重试");
    }
    if (succeeded) emit("changed");
    await loadAssigned();
  }
}

function clearAssignedSelection() {
  selectedAssignedKeys.value = [];
}

function switchPane(next: AssignmentPane) {
  if (pane.value === next) return;
  pane.value = next;
  if (next === "assigned") void loadAssigned();
  else void loadOptions();
}

function switchScope(scope: AssignmentScope) {
  selectionScope.value = scope;
  keyword.value = "";
  appliedKeyword.value = "";
  onlineFilter.value = "all";
  paginationState.current = 1;
  void loadOptions();
}

function applySearch() {
  appliedKeyword.value = keyword.value;
  paginationState.current = 1;
  void loadOptions();
}

function resetSearch() {
  keyword.value = "";
  appliedKeyword.value = "";
  onlineFilter.value = "all";
  paginationState.current = 1;
  void loadOptions();
}

function searchAssigned() {
  appliedAssignedKeyword.value = assignedKeyword.value;
  assignedPaginationState.current = 1;
  // 查询后表格内容整体换掉，留着旧勾选会误删「看不见的行」。
  clearAssignedSelection();
  void loadAssigned();
}

function resetAssignedSearch() {
  assignedKeyword.value = "";
  appliedAssignedKeyword.value = "";
  assignedPaginationState.current = 1;
  clearAssignedSelection();
  void loadAssigned();
}

function clearSelection() {
  if (selectionScope.value === "device") selectedDeviceKeys.value = [];
  else selectedChannelKeys.value = [];
}

function handlePageChange(current: number) {
  paginationState.current = current;
  void loadOptions();
}

function handlePageSizeChange(pageSize: number) {
  paginationState.pageSize = pageSize;
  paginationState.current = 1;
  void loadOptions();
}

function handleAssignedPageChange(current: number) {
  assignedPaginationState.current = current;
  // 勾选只在当前页有效：翻页后留着旧勾选会让批量移除动到看不见的行。
  clearAssignedSelection();
  void loadAssigned();
}

function handleAssignedPageSizeChange(pageSize: number) {
  assignedPaginationState.pageSize = pageSize;
  assignedPaginationState.current = 1;
  clearAssignedSelection();
  void loadAssigned();
}

async function loadAssigned() {
  if (!selectedPlan.value) return;
  assignedLoading.value = true;
  try {
    const response = await listRecordingPlanExecutionChannels(Number(selectedPlan.value.id), {
      keyword: appliedAssignedKeyword.value,
      page: assignedPaginationState.current,
      pageSize: assignedPaginationState.pageSize
    });
    assignedData.value = response.data.list;
    assignedTotal.value = response.data.total;
    // 未加筛选时的 total 就是计划全量通道数（筛选时只更新表格，不动计数）。
    if (!appliedAssignedKeyword.value) planChannelCount.value = response.data.total;
  } finally {
    assignedLoading.value = false;
  }
}

async function loadOptions() {
  if (!selectedPlan.value) return;
  loading.value = true;
  try {
    const params = {
      keyword: appliedKeyword.value,
      online: onlineFilter.value,
      page: paginationState.current,
      pageSize: paginationState.pageSize
    };
    const response =
      selectionScope.value === "device"
        ? await listRecordingPlanDevices(Number(selectedPlan.value.id), params)
        : await listRecordingPlanChannels(Number(selectedPlan.value.id), params);
    assignmentOptions.value = response.data.list;
    total.value = response.data.total;
  } finally {
    loading.value = false;
  }
}

watch(
  // 计划和「打开」一起看：换计划时（理论上不会在弹窗内发生，但保底）也要重新初始化，
  // 否则会留着上一个计划的候选/已选。
  () => [props.visible, props.planId] as const,
  ([visible]) => {
    if (!visible) return;
    pane.value = props.initialPane;
    selectionScope.value = "device";
    selectedDeviceKeys.value = [];
    selectedChannelKeys.value = [];
    keyword.value = "";
    appliedKeyword.value = "";
    onlineFilter.value = "all";
    paginationState.current = 1;
    assignedKeyword.value = "";
    appliedAssignedKeyword.value = "";
    assignedPaginationState.current = 1;
    assignedData.value = [];
    assignedTotal.value = 0;
    selectedAssignedKeys.value = [];
    bulkRemoving.value = false;
    planChannelCount.value = selectedPlan.value?.channelCount ?? 0;
    if (pane.value === "assigned") void loadAssigned();
    else void loadOptions();
  },
  { immediate: true }
);
// 台账 props 刷新（例如移除后返回台账）只同步计数，不打断当前视角与已选。
watch(
  () => selectedPlan.value?.channelCount,
  next => {
    if (typeof next === "number") planChannelCount.value = next;
  }
);
watch(onlineFilter, () => {
  if (pane.value !== "assign") return;
  paginationState.current = 1;
  void loadOptions();
});
</script>

<style scoped lang="scss">
.assignment-title {
  display: flex;
  gap: 10px;
  align-items: center;
  min-width: 0;
}
.assignment-title > span {
  display: grid;
  flex: 0 0 auto;
  place-items: center;
  width: 34px;
  height: 34px;
  color: #16845f;
  background: rgb(22 132 95 / 10%);
  border-radius: 8px;
}
.assignment-title > div {
  display: flex;
  flex-direction: column;
  min-width: 0;
}
.assignment-title strong {
  font-size: 15px;
}
.assignment-title small {
  font-size: 12px;
  color: var(--uvp-text-tertiary);
}

/* ⛔⛔ 滚动条只能出现在**表格表体**上，弹窗自身与全屏遮罩都不许有。
   实测（1440x900 / 1280x720 / 1280x577 三档）：修复前有两条多余竖向滚动条 ——
     ① `.arco-modal-wrapper`：Arco 的 `align-center` 靠 `white-space:nowrap` +
        高度 100% 的 `::after` 做垂直居中，`inline-block` 的弹窗把 wrapper 的
        scrollHeight 撑到 1108px（视口仅 577px）⇒ 全屏右侧一条大滚动条；
     ② `.arco-modal-body`：`:body-style` 的 `overflowY:auto` 让 777px 内容
        挤在 406px 可用高度里滚动 ⇒ 弹窗内一条大滚动条，表格被压到只剩表头。
   修法：wrapper 禁滚（同 RecordScheduleDrawer 的既有做法）+ body 改成
   「固定块 + 弹性表格」的 flex 纵向布局，滚动下沉到 `.arco-table-body`。 */

/* ⛔ `.arco-modal-body` 必须自己变成 flex 容器：本仓全局给弹窗 body 的 padding 是
   `22px 24px` 且 `box-sizing: content-box`（实测），所以 body 作为 flex item 时
   `clientHeight` 含 padding，而它若还是 `display:block`，内部 `.assignment-content`
   就只能按内容高度收缩（实测 637px 的 body 里只分到 486px，表格可用高度被压成 0）。
   这里用 scoped `:deep()` 接管：body 不滚、内部纵向 flex、滚动只交给表体。 */
.channel-assignment-dialog :deep(.arco-modal-body) {
  display: flex;
  flex-direction: column;
  min-height: 0;
  overflow: hidden;
}

.assignment-content {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  height: 100%;
  min-height: 0;
  color: var(--uvp-text-primary);
}

/* 计划摘要：一行放完（名称 + 状态 + 三项元信息），高度从 ~110px 压到 ~44px。 */
.assignment-plan-strip {
  display: flex;
  flex: 0 0 auto;
  gap: 16px;
  align-items: center;
  justify-content: space-between;
  padding: 8px 14px;
  margin-bottom: 10px;
  background: var(--uvp-search-panel-bg);
  border: 1px solid var(--uvp-list-panel-border);
  border-radius: 10px;
}
.plan-strip-title {
  display: flex;
  gap: 8px;
  align-items: center;
  min-width: 0;
}
.plan-strip-label {
  flex: 0 0 auto;
  font-size: 12px;
  color: var(--uvp-text-tertiary);
}
.plan-strip-title strong {
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 14px;
  white-space: nowrap;
}
.plan-strip-meta {
  display: flex;
  flex: 0 0 auto;
  gap: 18px;
  margin: 0;
}
.plan-strip-meta > div {
  display: flex;
  gap: 6px;
  align-items: baseline;
  min-width: 0;
}
.plan-strip-meta dt {
  font-size: 11px;
  color: var(--uvp-text-tertiary);
}
.plan-strip-meta dd {
  max-width: 260px;
  margin: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 12px;
  color: var(--uvp-text-secondary);
  white-space: nowrap;
}
.plan-strip-meta b {
  font-size: 13px;
  color: var(--uvp-brand-strong);
}
.assignment-plan-warning {
  margin-bottom: 8px;
}

/* 视角切换条：与「按设备/按通道」同一套 segmented 观感，右侧带一句上下文说明。 */
.assignment-pane-bar {
  display: flex;
  flex: 0 0 auto;
  gap: 14px;
  align-items: center;
  justify-content: space-between;
  margin-bottom: 10px;
}
.assignment-pane-switch button {
  min-width: 118px;
}
.pane-hint {
  font-size: 12px;
  color: var(--uvp-text-tertiary);
}

/* 「选择应用对象」整段参与弹性伸缩，内部筛选/说明固定，只有表格吃掉剩余高度 */
.assignment-channel-section {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  min-height: 0;
}
.assignment-assigned-section {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  min-height: 0;
}
.assignment-scope-bar {
  display: flex;
  flex: 0 0 auto;
  gap: 14px;
  align-items: center;
  justify-content: space-between;
  padding: 6px 10px;
  margin-bottom: 8px;
  background: var(--uvp-table-header-bg);
  border: 1px solid var(--uvp-list-panel-border);
  border-radius: 8px;
}
.assignment-scope-switch {
  flex: 0 0 auto;
}
.assignment-scope-switch button {
  min-width: 82px;
}
.scope-hint {
  flex: 1 1 auto;
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 12px;
  color: var(--uvp-text-tertiary);
  white-space: nowrap;
}
.scope-count {
  flex: 0 0 auto;
  font-size: 12px;
  color: var(--uvp-text-secondary);
  white-space: nowrap;
}
.assignment-filters {
  display: grid;
  flex: 0 0 auto;
  grid-template-columns: minmax(0, 1fr) 180px auto auto;
  gap: 8px;
  margin-bottom: 8px;
}
.assigned-filters {
  grid-template-columns: minmax(0, 1fr) auto auto auto;
}
.assignment-filters :deep(.arco-input-wrapper),
.assignment-filters :deep(.arco-select-view) {
  min-height: 38px;
  border-radius: 8px;
}
.assignment-filters :deep(.arco-btn) {
  min-height: 38px;
  border-radius: 8px;
}

/* 已选清空入口：右对齐的轻量操作行。 */
.selection-actions {
  display: flex;
  flex: 0 0 auto;
  align-items: center;
  justify-content: flex-end;
  min-height: 26px;
  font-size: 12px;
}

/* 已分配视角的批量操作行：选中计数 + 批量移除（软红）+ 清空已选。 */
.assigned-selection-actions {
  gap: 12px;
  min-height: 34px;
  margin-bottom: 8px;
}
.assigned-selection-count {
  font-size: 12px;
  font-variant-numeric: tabular-nums;
  color: var(--uvp-text-secondary);
}

/* 表格区：表头/筛选等按内容固定，表格本体 `flex:1` 吃满剩余高度。
   原来的 `min-height: 340px` 会在矮视口下反向撑破 `.arco-modal-body`
   （实测 577px 视口时表格被腰斩到 48px），故改为纯 flex 分配。
   ⛔ 伸缩链必须一路穿过 Arco 的 `.arco-scrollbar` 包装层：它们是
   `display:block; flex:0 1 auto`（实测），不接管的话 `.arco-table-container`
   只按内容高度收缩，表格会被压回 140px（表头+一行+分页的自然高度）。
   ⛔ `height` 要压过 Arco 写在 `.arco-table` 上的内联 `height:100%`
   （`scroll.y` 传字符串时落的），否则 flex 分配同样失效。 */

/* ⛔⛔ `scroll.y` 这里给的是占位值 1，不是「表体高度 1px」，更不是随手写的：
   Arco 只有在 `scroll.y` 为**非空值**时才会拆分表头/表体（`splitTable`），拆开后
   表头才独立固定、只有表体滚动 —— 这正是「滚动条只出现在表格上」的前提。
   但写死正常数字（如 300）会把表体高度钉死、写字符串则被 Arco 落成内联
   `height:100%`，两者都会压掉下面的 flex 分配（实测表格被压回 140px，
   即「表头 + 一行 + 分页」的自然高度）。所以真正的表体高度交给 flex 链 +
   `max-height: none`，`scroll.y` 只负责「触发拆分」。 */
.assignment-channel-table,
.assignment-assigned-table {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  height: auto !important;
  min-height: 0;
}
.assignment-channel-table :deep(.arco-spin),
.assignment-channel-table :deep(.arco-table-container),
.assignment-channel-table :deep(.arco-table-content),
.assignment-channel-table :deep(.arco-table-container > .arco-scrollbar) {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  min-height: 0;
}
.assignment-assigned-table :deep(.arco-spin),
.assignment-assigned-table :deep(.arco-table-container),
.assignment-assigned-table :deep(.arco-table-content),
.assignment-assigned-table :deep(.arco-table-container > .arco-scrollbar) {
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  min-height: 0;
}
.assignment-channel-table :deep(.arco-table-header) {
  flex: 0 0 auto;
}
.assignment-assigned-table :deep(.arco-table-header) {
  flex: 0 0 auto;
}

/* 唯一允许出现竖向滚动条的地方：表体。
   ⛔ `max-height` 必须 `!important`：Arco 会把 `scroll.y` 的值落成表体的**内联**
   `max-height`（实测 `style="max-height: 1px"`），内联优先级高于普通 class 规则，
   不加 `!important` 就会把表体钉死在占位值（实测只剩 1px，只露出表头）。 */
.assignment-channel-table :deep(.arco-table-body) {
  flex: 1 1 auto;
  min-height: 0;
  max-height: none !important;
}
.assignment-assigned-table :deep(.arco-table-body) {
  flex: 1 1 auto;
  min-height: 0;
  max-height: none !important;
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

/* 设备 ID 独占一列后不再挤在名称下方，字号提到与名称同级（12px）才读得清；
   仍保留等宽字体 + 省略号，方便肉眼比对 20 位国标编码。 */
.entity-cell small.entity-code {
  margin-top: 0;
  font-size: 12px;
  color: var(--uvp-text-secondary);
}

/* 已占用标记：与名称同行的弱化小标签（不新增表格列，避免改变已定下的列结构）。 */
.bound-hint {
  margin-top: 2px;
  font-size: 11px;
  color: var(--uvp-text-tertiary);
}

/* 通道数：按设备分配会展开该设备下全部通道，数量要显眼一点。 */
.channel-count {
  font-size: 13px;
  font-variant-numeric: tabular-nums;
  color: var(--uvp-text-secondary);
}

/* ⛔ 已占用的候选整行置灰且禁用勾选。
   用「灰字+ 浅底」而不是 opacity：opacity 会连复选框一起变淡，看起来像"可点"，反而误导。 */
.assignment-channel-table :deep(tr.arco-table-tr.row-bounded) {
  cursor: not-allowed;
}
.assignment-channel-table :deep(tr.arco-table-tr.row-bounded > td) {
  color: var(--uvp-text-tertiary);
  background: var(--uvp-search-panel-bg);
}

.assignment-footer {
  display: flex;
  gap: 12px;
  align-items: center;
  justify-content: space-between;
  width: 100%;
}
.assignment-footer > span {
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 12px;
  color: var(--uvp-text-tertiary);
  white-space: nowrap;
}

@media (width <= 900px) {
  .assignment-plan-strip {
    flex-direction: column;
    gap: 8px;
    align-items: flex-start;
  }
  .plan-strip-meta {
    flex-wrap: wrap;
    gap: 10px 18px;
  }
  .assignment-scope-bar {
    flex-direction: column;
    align-items: flex-start;
  }
  .scope-hint {
    white-space: normal;
  }
  .assignment-filters,
  .assigned-filters {
    grid-template-columns: 1fr;
  }
  .assignment-footer > span {
    display: none;
  }
  .assignment-footer {
    justify-content: flex-end;
  }
}
</style>

<style lang="scss">
/* ⛔ 必须是非 scoped 的全局样式：`.arco-modal-wrapper` 是 Arco 在 body 下另起的
   容器，不在本组件作用域内。`modal-class` 落在 `.arco-modal` 面板上（不是
   wrapper），所以只能用 `:has(> ...)` 选中「装着本弹窗的那一个 wrapper」。

   这里做两件事，缺一不可：

   ① `overflow: hidden` —— Arco 的 `align-center` 靠「`white-space:nowrap` +
      高度 100% 的 `::after`」这套 inline-block 技巧做垂直居中，会把 wrapper 的
      scrollHeight 撑到远超视口（实测 1280x577 下撑到 1108px）⇒ 全屏一条大滚动条。
      禁掉它，滚动只由表格表体承担（同 RecordScheduleDrawer 的既有做法）。

   ② 换成真正的 flex 居中 —— ①禁滚后 `align-center` 那套技巧会退化成
      「贴顶对齐」（实测 top=0、下方却空 138px，上下不对称，看着很别扭）。
      Arco 官方的 align-center 就是这么实现的，**详情弹窗同样贴顶**，
      不是本组件独有。改用 flex 后实测上下各留 69px，真正居中。
      `white-space: normal` 必须一起改：nowrap 会让 flex 容器里的 inline-block
      仍按 nowrap 对齐。
   ⚠️ 不要再改回 `align-center` 属性配套的样式，否则又会贴顶。 */
.arco-modal-wrapper:has(> .channel-assignment-dialog) {
  display: flex;
  align-items: center;
  justify-content: center;
  overflow: hidden;
  white-space: normal;
}
</style>
