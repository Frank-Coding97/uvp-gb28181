import { shallowMount } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import PushIngestPanel from "./PushIngestPanel.vue";

const api = vi.hoisted(() => ({
  list: vi.fn(),
  create: vi.fn(),
  update: vi.fn(),
  reset: vi.fn(),
  remove: vi.fn()
}));
const feedback = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn(), warning: vi.fn() }));

vi.mock("@/api/gb28181-zlm-push-ingest", () => ({
  listZLMPushIngests: api.list,
  createZLMPushIngest: api.create,
  updateZLMPushIngest: api.update,
  resetZLMPushIngestSecret: api.reset,
  deleteZLMPushIngest: api.remove
}));
vi.mock("@arco-design/web-vue", () => ({
  Message: { success: feedback.success, error: feedback.error, warning: feedback.warning }
}));
vi.mock("@/hooks/usePermission", () => ({ hasPermission: () => true }));

const emptyPage = { code: 0, message: "", data: { list: [], total: 0, page: 1, pageSize: 10 } };
const wrappers: ReturnType<typeof shallowMount>[] = [];

beforeEach(() => {
  vi.clearAllMocks();
  vi.useFakeTimers();
  api.list.mockResolvedValue(emptyPage);
});

afterEach(() => {
  wrappers.splice(0).forEach(wrapper => wrapper.unmount());
  vi.useRealTimers();
});

function mountPanel() {
  const wrapper = shallowMount(PushIngestPanel, {
    props: { active: true, nodes: [{ id: 1, name: "节点 1" }] as any }
  });
  wrappers.push(wrapper);
  return wrapper;
}

const labelOf = (wrapper: ReturnType<typeof shallowMount>) => (wrapper.vm as any).refreshButtonLabel as string;

describe("PushIngestPanel 刷新按钮倒计时", () => {
  it("counts down from ten seconds and refreshes when it reaches zero", async () => {
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);
    expect(api.list).toHaveBeenCalledTimes(1);
    expect(labelOf(wrapper)).toBe("刷新（10s）");

    await vi.advanceTimersByTimeAsync(1_000);
    expect(labelOf(wrapper)).toBe("刷新（9s）");

    await vi.advanceTimersByTimeAsync(9_000);
    expect(api.list).toHaveBeenCalledTimes(2);
    expect(labelOf(wrapper)).toBe("刷新（10s）");
  });

  it("stops the clock while a dialog is open", async () => {
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);
    (wrapper.vm as any).openCreate();
    await vi.advanceTimersByTimeAsync(0);
    expect(labelOf(wrapper)).toBe("刷新");

    await vi.advanceTimersByTimeAsync(20_000);
    expect(api.list).toHaveBeenCalledTimes(1);
  });
});

describe("PushIngestPanel 新增推流地址", () => {
  it("posts the node, app and stream and reloads the list", async () => {
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);
    api.create.mockResolvedValue({ code: 0, message: "", data: { id: 1 } });

    const vm = wrapper.vm as any;
    vm.openCreate();
    vm.form.nodeId = 1;
    vm.form.stream = "cam-1";
    vm.form.name = "会议室";
    await vm.submitCreate();

    expect(api.create).toHaveBeenCalledWith({ nodeId: 1, app: "live", stream: "cam-1", name: "会议室" });
    expect(api.list).toHaveBeenCalledTimes(2);
    expect(vm.form.visible).toBe(false);
  });

  it("refuses to submit without a node or stream", async () => {
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);
    const vm = wrapper.vm as any;

    vm.openCreate();
    vm.form.nodeId = undefined;
    vm.form.stream = "cam-1";
    await vm.submitCreate();
    expect(feedback.warning).toHaveBeenCalled();
    expect(api.create).not.toHaveBeenCalled();

    vm.form.nodeId = 1;
    vm.form.stream = "   ";
    await vm.submitCreate();
    expect(api.create).not.toHaveBeenCalled();
  });
});
