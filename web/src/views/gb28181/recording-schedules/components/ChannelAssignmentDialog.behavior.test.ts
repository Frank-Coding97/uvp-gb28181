import { flushPromises, shallowMount } from "@vue/test-utils";
import { beforeEach, describe, expect, it, vi } from "vitest";
import type { RecordingSchedule } from "../types";

const api = vi.hoisted(() => ({
  listRecordingPlanExecutionChannels: vi.fn(),
  listRecordingPlanDevices: vi.fn(),
  listRecordingPlanChannels: vi.fn(),
  assignRecordingPlan: vi.fn(),
  setRecordingPlanChannelMode: vi.fn()
}));
const messages = vi.hoisted(() => ({ success: vi.fn(), warning: vi.fn() }));

vi.mock("@/api/gb28181-recording-plan", () => api);
vi.mock("@arco-design/web-vue", () => ({ Message: messages }));
vi.mock("../../useDeviceStatusDict", () => ({ useDeviceStatusLabel: () => () => "在线" }));

import ChannelAssignmentDialog from "./ChannelAssignmentDialog.vue";

const plan = {
  id: "9",
  name: "测试计划",
  enabled: true,
  description: "",
  cycle: "每天",
  timeSummary: "00:00-24:00",
  channelCount: 3,
  updatedAt: "2026-12-05 10:00",
  current: "—",
  nextChange: "—",
  days: []
} as unknown as RecordingSchedule;

type DialogVm = {
  pane: "assigned" | "assign";
  planChannelCount: number;
  selectedAssignedKeys: number[];
  bulkRemoving: boolean;
  removeChannel: (record: {
    channelId: number;
    name: string;
    code: string;
    deviceName: string;
    deviceCode: string;
    online: boolean;
    actualState: string;
  }) => Promise<void>;
  removeSelectedChannels: () => Promise<void>;
};

function mountDialog(initialPane: "assigned" | "assign" = "assigned") {
  return shallowMount(ChannelAssignmentDialog, {
    props: { visible: true, plans: [plan], planId: plan.id, plan, initialPane },
    global: {
      stubs: {
        "a-modal": true,
        "a-table": true,
        "a-table-column": true,
        "a-input": true,
        "a-select": true,
        "a-button": true,
        "a-alert": true,
        "a-badge": true,
        "a-link": true,
        "a-tag": true,
        "a-popconfirm": true,
        "a-empty": true,
        "a-space": true
      }
    }
  });
}

describe("ChannelAssignmentDialog assignment pane behaviour", () => {
  beforeEach(() => {
    messages.success.mockReset();
    messages.warning.mockReset();
    api.listRecordingPlanExecutionChannels.mockReset().mockResolvedValue({ data: { list: [], total: 3, statusCounts: {} } });
    api.listRecordingPlanDevices.mockReset().mockResolvedValue({ data: { list: [], total: 0 } });
    api.listRecordingPlanChannels.mockReset().mockResolvedValue({ data: { list: [], total: 0 } });
    api.assignRecordingPlan.mockReset();
    api.setRecordingPlanChannelMode.mockReset().mockResolvedValue({ data: null });
  });

  it("opens on the assigned pane and reads the real channel list", async () => {
    const wrapper = mountDialog();
    await flushPromises();
    const vm = wrapper.vm as unknown as DialogVm;

    expect(vm.pane).toBe("assigned");
    expect(api.listRecordingPlanExecutionChannels).toHaveBeenCalledWith(9, expect.objectContaining({ page: 1 }));
    expect(api.listRecordingPlanDevices).not.toHaveBeenCalled();
    expect(vm.planChannelCount).toBe(3);

    // 添加通道入口才拉候选
    await (wrapper.vm as unknown as { switchPane: (pane: string) => void }).switchPane("assign");
    await flushPromises();
    expect(api.listRecordingPlanDevices).toHaveBeenCalledTimes(1);
  });

  it("opens on the candidate pane when entered from the row action", async () => {
    const wrapper = mountDialog("assign");
    await flushPromises();
    expect((wrapper.vm as unknown as DialogVm).pane).toBe("assign");
    expect(api.listRecordingPlanDevices).toHaveBeenCalledTimes(1);
    expect(api.listRecordingPlanExecutionChannels).not.toHaveBeenCalled();
  });

  it("removes a channel by turning its recording mode off, then refreshes the count", async () => {
    const wrapper = mountDialog();
    await flushPromises();
    const vm = wrapper.vm as unknown as DialogVm;
    api.listRecordingPlanExecutionChannels.mockClear();
    // 移除后服务端只剩 2 个通道（第二次读取）
    api.listRecordingPlanExecutionChannels.mockResolvedValue({ data: { list: [], total: 2, statusCounts: {} } });

    await vm.removeChannel({
      channelId: 42,
      name: "北门通道",
      code: "34020000001320000001",
      deviceName: "一号设备",
      deviceCode: "34020000001180000001",
      online: true,
      actualState: "recording"
    });

    expect(api.setRecordingPlanChannelMode).toHaveBeenCalledExactlyOnceWith(42, "off");
    expect(messages.success).toHaveBeenCalledWith("通道“北门通道”已从该计划移除");
    expect(vm.planChannelCount).toBe(2);
    // 移除后重读列表 + 让台账刷新 channelCount
    expect(api.listRecordingPlanExecutionChannels).toHaveBeenCalledTimes(1);
    expect(wrapper.emitted("changed")).toHaveLength(1);
  });

  it("bulk removes every selected channel in batches and counts each outcome", async () => {
    const wrapper = mountDialog();
    await flushPromises();
    const vm = wrapper.vm as unknown as DialogVm;
    api.listRecordingPlanExecutionChannels.mockClear().mockResolvedValue({ data: { list: [], total: 4, statusCounts: {} } });
    // 7 个 > 单批上限 5 ⇒ 必须跨两批全部发出
    api.setRecordingPlanChannelMode.mockImplementation((id: number) =>
      id === 7 ? Promise.reject(new Error("通道已不存在")) : Promise.resolve({ data: null })
    );

    vm.selectedAssignedKeys = [5, 6, 7, 8, 9, 10, 11];
    await vm.removeSelectedChannels();

    expect(api.setRecordingPlanChannelMode).toHaveBeenCalledTimes(7);
    expect(api.setRecordingPlanChannelMode).toHaveBeenCalledWith(5, "off");
    expect(api.setRecordingPlanChannelMode).toHaveBeenCalledWith(11, "off");
    // 一条失败不能把整体说成成功，也不能吞掉它
    expect(messages.warning).toHaveBeenCalledExactlyOnceWith("已移除 6 个通道，1 个移除失败，请刷新后重试失败的通道");
    expect(messages.success).not.toHaveBeenCalled();
    // 勾选与批量锁都要复位，否则按钮会一直转
    expect(vm.selectedAssignedKeys).toEqual([]);
    expect(vm.bulkRemoving).toBe(false);
    expect(wrapper.emitted("changed")).toHaveLength(1);
    // 计数以服务端回读为准（不是本地 7-6 猜出来的）
    expect(vm.planChannelCount).toBe(4);
  });

  it("does not fire when nothing is selected", async () => {
    const wrapper = mountDialog();
    await flushPromises();
    const vm = wrapper.vm as unknown as DialogVm;

    vm.selectedAssignedKeys = [];
    await vm.removeSelectedChannels();

    expect(api.setRecordingPlanChannelMode).not.toHaveBeenCalled();
    expect(messages.success).not.toHaveBeenCalled();
    expect(messages.warning).not.toHaveBeenCalled();
  });
});
