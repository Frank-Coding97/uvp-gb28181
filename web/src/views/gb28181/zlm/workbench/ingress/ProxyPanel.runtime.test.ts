import { shallowMount } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import ProxyPanel from "./ProxyPanel.vue";

const api = vi.hoisted(() => ({
  listPull: vi.fn(),
  listPush: vi.fn(),
  createPull: vi.fn(),
  createPush: vi.fn(),
  deletePull: vi.fn(),
  deletePush: vi.fn(),
  preflightPull: vi.fn(),
  preflightPush: vi.fn()
}));
const feedback = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn(), warning: vi.fn() }));

vi.mock("@/api/gb28181-zlm-ingress", () => ({
  listZLMPullProxies: api.listPull,
  listZLMPushProxies: api.listPush,
  createZLMPullProxy: api.createPull,
  createZLMPushProxy: api.createPush,
  deleteZLMPullProxy: api.deletePull,
  deleteZLMPushProxy: api.deletePush,
  preflightDeleteZLMPullProxy: api.preflightPull,
  preflightDeleteZLMPushProxy: api.preflightPush
}));
vi.mock("@arco-design/web-vue", () => ({
  Message: { success: feedback.success, error: feedback.error, warning: feedback.warning }
}));
vi.mock("@/hooks/usePermission", () => ({ hasPermission: () => true }));
vi.mock("../../ProxyForm.vue", () => ({ default: { template: "<div />" } }));
vi.mock("../../components/ZLMDangerActionDialog.vue", () => ({ default: { template: "<div />" } }));

const page = { code: 0, message: "", data: { list: [], total: 0, page: 1, pageSize: 10, capability: "supported" } };
const wrappers: ReturnType<typeof shallowMount>[] = [];

beforeEach(() => {
  vi.clearAllMocks();
  vi.useFakeTimers();
  api.listPush.mockResolvedValue(page);
});

afterEach(() => {
  wrappers.splice(0).forEach(wrapper => wrapper.unmount());
  vi.useRealTimers();
});

function mountPanel() {
  const wrapper = shallowMount(ProxyPanel, {
    props: { active: true, kind: "push", scope: 1, nodes: [{ id: 1, name: "节点 1" }] as any }
  });
  wrappers.push(wrapper);
  return wrapper;
}

const labelOf = (wrapper: ReturnType<typeof shallowMount>) => (wrapper.vm as any).refreshButtonLabel as string;

describe("ProxyPanel 刷新按钮倒计时", () => {
  it("counts down from ten seconds and refreshes when it reaches zero", async () => {
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);
    expect(api.listPush).toHaveBeenCalledTimes(1);
    expect(labelOf(wrapper)).toBe("刷新（10s）");

    await vi.advanceTimersByTimeAsync(1_000);
    expect(labelOf(wrapper)).toBe("刷新（9s）");

    await vi.advanceTimersByTimeAsync(9_000);
    expect(api.listPush).toHaveBeenCalledTimes(2);
    expect(labelOf(wrapper)).toBe("刷新（10s）");
  });

  it("shows a plain refresh label while a dialog is open or the scope is all-nodes", async () => {
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);
    expect(labelOf(wrapper)).toBe("刷新（10s）");

    (wrapper.vm as any).formVisible = true;
    await vi.advanceTimersByTimeAsync(0);
    expect(labelOf(wrapper)).toBe("刷新");
    wrapper.unmount();

    // 全部节点范围本来就不轮询，倒计时也不该出现
    const blocked = shallowMount(ProxyPanel, {
      props: { active: true, kind: "push", scope: "all", nodes: [{ id: 1, name: "节点 1" }] as any }
    });
    wrappers.push(blocked);
    await vi.advanceTimersByTimeAsync(0);
    expect(labelOf(blocked)).toBe("刷新");
    expect(api.listPush).toHaveBeenCalledTimes(1);
  });
});

describe("ProxyPanel 筛选", () => {
  it("把关键字与来源交给后端，并在筛选变化时回到第一页", async () => {
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);
    expect(api.listPush).toHaveBeenLastCalledWith(1, { page: 1, pageSize: 10 }, expect.anything());

    (wrapper.vm as any).changePage(3);
    await vi.advanceTimersByTimeAsync(0);
    expect(api.listPush).toHaveBeenLastCalledWith(1, { page: 3, pageSize: 10 }, expect.anything());

    const vm = wrapper.vm as any;
    vm.filters.keyword = "  cam-a  ";
    vm.filters.managed = "external";
    await vi.advanceTimersByTimeAsync(0);
    expect(api.listPush).toHaveBeenLastCalledWith(
      1,
      { page: 1, pageSize: 10, keyword: "cam-a", managed: "external" },
      expect.anything()
    );
  });

  it("节点选择器直接写回宿主 scope，不在面板里另存一份", async () => {
    const wrapper = shallowMount(ProxyPanel, {
      props: { active: true, kind: "push", scope: "all", nodes: [{ id: 1, name: "节点 1" }] as any, nodeFilter: true }
    });
    wrappers.push(wrapper);
    await vi.advanceTimersByTimeAsync(0);

    (wrapper.vm as any).scopeModel = 2;
    expect(wrapper.emitted("update:scope")?.[0]).toEqual([2]);
  });
});
