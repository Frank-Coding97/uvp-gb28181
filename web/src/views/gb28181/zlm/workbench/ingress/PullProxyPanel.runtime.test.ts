import { shallowMount } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import PullProxyPanel from "./PullProxyPanel.vue";
const api = vi.hoisted(() => ({
  list: vi.fn(),
  create: vi.fn(),
  update: vi.fn(),
  remove: vi.fn(),
  setEnabled: vi.fn(),
  start: vi.fn(),
  stop: vi.fn()
}));
const feedback = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn(), warning: vi.fn() }));

vi.mock("@/api/gb28181-zlm-pull-proxy", () => ({
  listPullProxies: api.list,
  createPullProxy: api.create,
  updatePullProxy: api.update,
  deletePullProxy: api.remove,
  setPullProxyEnabled: api.setEnabled,
  startPullProxyStream: api.start,
  stopPullProxyStream: api.stop
}));
vi.mock("@arco-design/web-vue", () => ({
  Message: { success: feedback.success, error: feedback.error, warning: feedback.warning }
}));
vi.mock("@/hooks/usePermission", () => ({ hasPermission: () => true }));
// 控制台只用它的「小窗按钮 → emit update:displayMode」这一条契约：
// ⛔ 宿主不接这个事件，小窗按钮点下去就什么都不会发生（曾经的 bug）。
vi.mock("../../../components/PlayConsoleLinked.vue", async () => {
  const { h } = await import("vue");
  return {
    default: {
      name: "PlayConsoleLinkedStub",
      props: ["visible", "displayMode", "openSeq", "pullProxy", "channel"],
      emits: ["update:visible", "update:displayMode"],
      setup(props: { displayMode?: string }, { emit }: any) {
        return () =>
          h("div", { "data-testid": "console-stub", "data-mode": props.displayMode }, [
            h("button", { "data-testid": "console-mini", onClick: () => emit("update:displayMode", "minimized") }, "小窗")
          ]);
      }
    }
  };
});

const wrappers: ReturnType<typeof shallowMount>[] = [];

beforeEach(() => {
  vi.clearAllMocks();
  vi.useFakeTimers();
  api.list.mockResolvedValue({ code: 0, data: { list: [], total: 0 } });
});

afterEach(() => {
  wrappers.splice(0).forEach(wrapper => wrapper.unmount());
  vi.useRealTimers();
});

function mountPanel() {
  const wrapper = shallowMount(PullProxyPanel, {
    props: { active: true, nodes: [{ id: 1, name: "节点 1" }] as any },
    // shallowMount 默认把控制台也 stub 掉；小窗这条用例要看它内部的按钮，放行。
    global: { stubs: { PlayConsoleLinked: false } }
  });
  wrappers.push(wrapper);
  return wrapper;
}

const labelOf = (wrapper: ReturnType<typeof shallowMount>) => (wrapper.vm as any).refreshButtonLabel as string;

describe("PullProxyPanel 刷新按钮倒计时", () => {
  it("counts down from ten seconds and refreshes when it reaches zero", async () => {
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);
    expect(api.list).toHaveBeenCalledTimes(1);
    expect(labelOf(wrapper)).toBe("刷新（10s）");

    await vi.advanceTimersByTimeAsync(1_000);
    expect(labelOf(wrapper)).toBe("刷新（9s）");

    // 再走 9 秒正好到点：请求发出、倒计时回到 10
    await vi.advanceTimersByTimeAsync(9_000);
    expect(api.list).toHaveBeenCalledTimes(2);
    expect(labelOf(wrapper)).toBe("刷新（10s）");
  });

  it("resets the countdown after a manual refresh so it does not fire right away", async () => {
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(5_000);
    expect(labelOf(wrapper)).toBe("刷新（5s）");

    (wrapper.vm as any).handleManualRefresh();
    await vi.advanceTimersByTimeAsync(0);
    expect(api.list).toHaveBeenCalledTimes(2);
    expect(labelOf(wrapper)).toBe("刷新（10s）");

    // 刚点完的 5 秒内不该再自动刷一次
    await vi.advanceTimersByTimeAsync(5_000);
    expect(api.list).toHaveBeenCalledTimes(2);
  });

  it("stops the countdown while the player console or a dialog is open", async () => {
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);

    (wrapper.vm as any).player.visible = true;
    await vi.advanceTimersByTimeAsync(0);
    expect(labelOf(wrapper)).toBe("刷新");

    await vi.advanceTimersByTimeAsync(20_000);
    expect(api.list).toHaveBeenCalledTimes(1);

    // 关掉控制台后恢复倒计时，并且从满格重新开始
    (wrapper.vm as any).player.visible = false;
    await vi.advanceTimersByTimeAsync(0);
    expect(labelOf(wrapper)).toBe("刷新（10s）");
    await vi.advanceTimersByTimeAsync(10_000);
    expect(api.list).toHaveBeenCalledTimes(2);
  });
});

describe("PullProxyPanel 播放控制台小窗", () => {
  it("接住小窗按钮切出来的 displayMode，关闭后复位成大窗", async () => {
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);

    await wrapper.get("[data-testid='console-mini']").trigger("click");
    expect((wrapper.vm as any).player.displayMode).toBe("minimized");

    // 小窗状态不跨会话：关掉再开必须回到大窗
    (wrapper.vm as any).closePlayer();
    expect((wrapper.vm as any).player.displayMode).toBe("expanded");
  });
});
