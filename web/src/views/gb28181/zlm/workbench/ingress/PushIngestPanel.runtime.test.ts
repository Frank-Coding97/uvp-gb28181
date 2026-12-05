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

    // 音频默认开、录制默认关：这两个值必须一起提交，否则后端拿不到用户的选择。
    expect(api.create).toHaveBeenCalledWith({
      nodeId: 1,
      app: "live",
      stream: "cam-1",
      name: "会议室",
      enableAudio: true,
      recordEnabled: false
    });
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

describe("PushIngestPanel 流 ID 校验", () => {
  it("strips everything that would break the push URL", async () => {
    const wrapper = mountPanel();
    const vm = wrapper.vm as any;

    // 中文、空格、URL 保留字符、点号都会被拼进地址路径，拼出来能看不能推
    expect(vm.sanitizePushIngestToken("摄像头 01")).toBe("01");
    expect(vm.sanitizePushIngestToken("cam#1?x=2&y=%3")).toBe("cam1x2y3");
    // 正常名字不能被误伤
    expect(vm.sanitizePushIngestToken("CAM_01-room")).toBe("CAM_01-room");
  });

  it("refuses to create when nothing usable is left after filtering", async () => {
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);
    const vm = wrapper.vm as any;

    vm.openCreate();
    vm.form.nodeId = 1;
    // 用户只输了中文，过滤后是空串
    vm.form.stream = "";
    await vm.submitCreate();

    expect(api.create).not.toHaveBeenCalled();
    expect(feedback.warning).toHaveBeenCalled();
  });

  it("creates with the sanitized identity when the name is legal", async () => {
    api.create.mockResolvedValue({ code: 0, message: "", data: { id: 9 } });
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);
    const vm = wrapper.vm as any;

    vm.openCreate();
    vm.form.nodeId = 1;
    vm.form.app = "live";
    vm.form.stream = "camera-01";
    await vm.submitCreate();

    expect(api.create).toHaveBeenCalledWith(expect.objectContaining({ stream: "camera-01" }));
  });
});

describe("PushIngestPanel 输入过滤", () => {
  it("rewrites the input box even when filtering leaves the model unchanged", async () => {
    const wrapper = mountPanel();
    const vm = wrapper.vm as any;
    vm.openCreate();
    vm.form.stream = "abc";

    const input = document.createElement("input");
    input.value = "abc中";
    vm.applyTokenInput("abc中", { target: input } as unknown as Event, "stream");

    expect(vm.form.stream).toBe("abc");
    // ⛔ 模型没变时 Vue 不会重渲染，必须手工把输入框改回去，
    //    否则界面显示 abc中、实际提交 abc，用户完全看不出来。
    expect(input.value).toBe("abc");
  });
});

describe("PushIngestPanel 媒体开关", () => {
  const row = (patch: Record<string, unknown> = {}) => ({
    id: 1,
    nodeId: 1,
    nodeName: "节点 1",
    app: "live",
    stream: "cam-1",
    name: "会议室",
    secret: "s",
    enabled: true,
    enableAudio: true,
    recordEnabled: false,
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

  it("submits both switches when editing", async () => {
    api.update.mockResolvedValue({ code: 0, message: "", data: { id: 1 } });
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);
    const vm = wrapper.vm as any;

    vm.openEdit(row());
    // 打开编辑要回填当前值，不能一保存就把配置重置成默认
    expect(vm.editForm.enableAudio).toBe(true);
    expect(vm.editForm.recordEnabled).toBe(false);

    vm.editForm.enableAudio = false;
    vm.editForm.recordEnabled = true;
    await vm.submitEdit();

    expect(api.update).toHaveBeenCalledWith(1, {
      name: "会议室",
      enabled: true,
      enableAudio: false,
      recordEnabled: true
    });
  });

  it("keeps the console in sync with the audio switch", async () => {
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);
    const vm = wrapper.vm as any;

    vm.openPlayer(row());
    expect(vm.pushIngestPlayback.enableAudio).toBe(true);

    vm.closePlayer();
    // 关掉音频后播放器不能还按「有音频」去等音轨
    vm.openPlayer(row({ enableAudio: false }));
    expect(vm.pushIngestPlayback.enableAudio).toBe(false);
  });

  it("toggles audio straight from the table without dropping the name", async () => {
    api.update.mockResolvedValue({ code: 0, message: "", data: { id: 1 } });
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);
    const vm = wrapper.vm as any;

    await vm.toggleMedia(row({ recordEnabled: true }), "audio");

    // ⛔ name 必须一起提交：后端 Update 的 Name 是值字段，漏传会把备注写空。
    // ⛔ 另一列的值也要原样带上，不能因为只切音频就把录制带回默认 false。
    expect(api.update).toHaveBeenCalledWith(1, {
      name: "会议室",
      enableAudio: false,
      recordEnabled: true
    });
    expect(api.list).toHaveBeenCalledTimes(2);
  });

  it("toggles recording from the table and says it applies on the next push", async () => {
    api.update.mockResolvedValue({ code: 0, message: "", data: { id: 1 } });
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);
    const vm = wrapper.vm as any;

    await vm.toggleMedia(row({ online: true }), "record");
    expect(api.update).toHaveBeenCalledWith(1, {
      name: "会议室",
      enableAudio: true,
      recordEnabled: true
    });
    // 在推的时候改开关不会影响当前这路流，提示里必须讲清楚
    expect(feedback.success.mock.calls[0][0]).toContain("重新推流后生效");

    feedback.success.mockClear();
    await vm.toggleMedia(row({ online: false }), "record");
    expect(feedback.success.mock.calls[0][0]).not.toContain("重新推流后生效");
  });

  it("ignores a second switch click while the first one is in flight", async () => {
    // 放在对象里而不是裸变量：赋值发生在 Promise 执行器内部，
    // 裸 let 在调用点会被 TS 窄化成 null，调用签名变成 never。
    const gate: { release?: (value: unknown) => void } = {};
    api.update.mockImplementation(
      () =>
        new Promise(resolve => {
          gate.release = resolve;
        })
    );
    const wrapper = mountPanel();
    await vi.advanceTimersByTimeAsync(0);
    const vm = wrapper.vm as any;

    const first = vm.toggleMedia(row(), "audio");
    // 同一时刻只允许一格在飞，否则后到的那次会用旧值把前一次覆盖回去
    await vm.toggleMedia(row(), "record");
    expect(api.update).toHaveBeenCalledTimes(1);

    gate.release?.({ code: 0, message: "", data: { id: 1 } });
    await first;
    expect(vm.toggling).toBeNull();
  });
});
