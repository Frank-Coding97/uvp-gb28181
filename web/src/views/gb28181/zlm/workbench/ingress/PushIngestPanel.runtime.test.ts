import { shallowMount } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import PushIngestPanel from "./PushIngestPanel.vue";

const api = vi.hoisted(() => ({
  list: vi.fn(),
  create: vi.fn(),
  update: vi.fn(),
  reset: vi.fn(),
  stop: vi.fn(),
  remove: vi.fn()
}));
const feedback = vi.hoisted(() => ({ success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() }));

vi.mock("@/api/gb28181-zlm-push-ingest", () => ({
  listZLMPushIngests: api.list,
  createZLMPushIngest: api.create,
  updateZLMPushIngest: api.update,
  resetZLMPushIngestSecret: api.reset,
  stopZLMPushIngestStream: api.stop,
  deleteZLMPushIngest: api.remove
}));
vi.mock("@arco-design/web-vue", () => ({
  Message: { success: feedback.success, error: feedback.error, warning: feedback.warning, info: feedback.info }
}));
vi.mock("@/hooks/usePermission", () => ({ hasPermission: () => true }));
// 控制台本体依赖 canvas / lottie，node 环境加载不了；
// 这里只关心宿主有没有把正确的播放参数递过去，用 stub 顶替。
vi.mock("../../../components/PlayConsoleLinked.vue", async () => {
  const { h } = await import("vue");
  return {
    default: {
      name: "PlayConsoleLinkedStub",
      props: ["visible", "displayMode", "openSeq", "pullProxy", "channel"],
      emits: ["update:visible", "update:displayMode"],
      setup(props: { visible?: boolean }, { emit }: any) {
        return () =>
          h("div", { "data-testid": "console-stub", "data-visible": String(props.visible) }, [
            h("button", { "data-testid": "console-close", onClick: () => emit("update:visible", false) }, "关闭")
          ]);
      }
    }
  };
});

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

describe("PushIngestPanel 播放", () => {
  const row = (patch: Record<string, unknown> = {}) => ({
    id: 1,
    nodeId: 1,
    nodeName: "节点 1",
    app: "live",
    stream: "cam-1",
    name: "会议室",
    secret: "s",
    enabled: true,
    createdBy: 1,
    createdAt: 0,
    rtmpUrl: "rtmp://10.0.0.7:1935/live/cam-1?key=s",
    rtspUrl: "",
    portsProbed: true,
    online: true,
    readerCount: 0,
    bytesSpeed: 0,
    liveSecs: 0,
    playbackUrls: { wsFlv: "ws://10.0.0.7:11980/live/cam-1.live.flv" },
    ...patch
  });

  it("opens the console only when ZLM is actually carrying the stream", async () => {
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);
    const vm = wrapper.vm as any;

    vm.openPlayer(row({ online: false }));
    // 没在推还开控制台，播放器只会停在「等首帧」，用户以为平台坏了
    expect(vm.player.visible).toBe(false);
    expect(feedback.warning).toHaveBeenCalled();

    vm.openPlayer(row());
    expect(vm.player.visible).toBe(true);
    // 播放参数必须原样带过去，否则控制台拿不到地址
    expect(vm.pushIngestPlayback.stream).toBe("cam-1");
    expect(vm.pushIngestPlayback.app).toBe("live");
  });

  it("refuses to play when the node ports were never probed", async () => {
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);
    const vm = wrapper.vm as any;

    // 后端在这种情况下整块不给地址：拼出来的端口必然打不开
    vm.openPlayer(row({ portsProbed: false, playbackUrls: {} }));
    expect(vm.player.visible).toBe(false);
    expect(feedback.warning).toHaveBeenCalled();
  });

  it("pauses auto refresh while the console is open", async () => {
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);
    const vm = wrapper.vm as any;

    vm.openPlayer(row());
    await vi.advanceTimersByTimeAsync(0);
    expect(labelOf(wrapper)).toBe("刷新");

    await vi.advanceTimersByTimeAsync(20_000);
    expect(api.list).toHaveBeenCalledTimes(1);
  });
});

describe("PushIngestPanel 停止", () => {
  const row = (patch: Record<string, unknown> = {}) => ({
    id: 1,
    nodeId: 1,
    nodeName: "节点 1",
    app: "live",
    stream: "cam-1",
    name: "会议室",
    secret: "s",
    enabled: true,
    createdBy: 1,
    createdAt: 0,
    rtmpUrl: "rtmp://10.0.0.7:1935/live/cam-1?key=s",
    rtspUrl: "",
    portsProbed: true,
    online: true,
    readerCount: 0,
    bytesSpeed: 0,
    liveSecs: 0,
    playbackUrls: { wsFlv: "ws://10.0.0.7:11980/live/cam-1.live.flv" },
    ...patch
  });

  it("asks ZLM to close exactly the stream being watched", async () => {
    api.stop.mockResolvedValue({ code: 0, message: "", data: { id: 1, closed: true } });
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);
    const vm = wrapper.vm as any;

    vm.openPlayer(row());
    await vm.stopStream(row());
    await vi.advanceTimersByTimeAsync(0);

    expect(api.stop).toHaveBeenCalledWith(1);
    // 停止不是删除：配置必须留着，否则对方重推还得重新登记一遍
    expect(api.remove).not.toHaveBeenCalled();
    expect(feedback.success).toHaveBeenCalled();
    // 正在看的那路断了，控制台必须一起关，否则停在离线画面
    expect(vm.player.visible).toBe(false);
  });

  it("does not report an error when the stream was already gone", async () => {
    api.stop.mockResolvedValue({ code: 0, message: "", data: { id: 1, closed: false } });
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);

    await (wrapper.vm as any).stopStream(row());

    expect(feedback.error).not.toHaveBeenCalled();
    expect(feedback.info).toHaveBeenCalled();
  });

  it("surfaces upstream failures instead of pretending the stream is gone", async () => {
    api.stop.mockResolvedValue({ code: 500, message: "节点不可达" });
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);

    await (wrapper.vm as any).stopStream(row());

    expect(feedback.error).toHaveBeenCalled();
  });
});
