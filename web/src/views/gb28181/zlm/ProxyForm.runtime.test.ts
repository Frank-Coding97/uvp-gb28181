import { shallowMount } from "@vue/test-utils";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import ProxyForm from "./ProxyForm.vue";

const api = vi.hoisted(() => ({ listStreams: vi.fn() }));

vi.mock("@/api/gb28181-zlm-runtime", () => ({ listZLMNodeStreams: api.listStreams }));

const wrappers: ReturnType<typeof shallowMount>[] = [];

beforeEach(() => {
  vi.clearAllMocks();
});

afterEach(() => {
  wrappers.splice(0).forEach(wrapper => wrapper.unmount());
});

function mountForm(props: Record<string, unknown> = {}) {
  const wrapper = shallowMount(ProxyForm, {
    props: { visible: false, kind: "push", capability: "supported", permitted: true, nodeId: 7, ...props }
  });
  wrappers.push(wrapper);
  return wrapper;
}

/** ZLM 的 getMediaList 是「一路流 × 每种协议」一行，同一路流会出现好几次。 */
function streamPage(rows: Array<{ app: string; stream: string; schema: string; vhost?: string }>) {
  return {
    code: 0,
    message: "",
    data: {
      list: rows.map(row => ({
        media: { app: row.app, stream: row.stream, schema: row.schema, vhost: row.vhost ?? "__defaultVhost__" }
      })),
      total: rows.length,
      page: 1,
      pageSize: 200
    }
  };
}

const flush = async () => {
  await Promise.resolve();
  await Promise.resolve();
};

describe("ProxyForm 流转发的 Stream 下拉", () => {
  it("lists each stream once even though ZLM reports one row per schema", async () => {
    api.listStreams.mockResolvedValue(
      streamPage([
        { app: "live", stream: "aaa", schema: "rtmp" },
        { app: "live", stream: "aaa", schema: "rtsp" },
        { app: "live", stream: "aaa", schema: "hls" },
        { app: "live", stream: "aaa", schema: "flv" },
        { app: "live", stream: "aaa", schema: "ts" },
        { app: "live", stream: "bbb", schema: "rtmp" },
        { app: "live", stream: "bbb", schema: "hls" }
      ])
    );
    const wrapper = mountForm();
    // 真实路径是「弹窗由关到开」，watch 才会去读在线流；直接挂成 visible=true 不触发。
    await wrapper.setProps({ visible: true });
    await flush();

    // ⛔ 不去重就是截图里那一串一模一样的「aaa」；重复 value 还会让 Arco
    //    把每一项都当成选中态（整片浅蓝底）。
    expect((wrapper.vm as any).streamOptions).toEqual([
      { label: "aaa", value: "aaa" },
      { label: "bbb", value: "bbb" }
    ]);
  });

  it("narrows the options to the chosen app", async () => {
    api.listStreams.mockResolvedValue(
      streamPage([
        { app: "live", stream: "cam-1", schema: "rtmp" },
        { app: "live", stream: "cam-1", schema: "hls" },
        { app: "other", stream: "cam-2", schema: "rtmp" }
      ])
    );
    const wrapper = mountForm();
    // 真实路径是「弹窗由关到开」，watch 才会去读在线流；直接挂成 visible=true 不触发。
    await wrapper.setProps({ visible: true });
    await flush();

    const vm = wrapper.vm as any;
    // 表单默认 app=live，所以一开始只该看到 live 下的流
    expect(vm.streamOptions.map((item: { value: string }) => item.value)).toEqual(["cam-1"]);

    vm.form.app = "other";
    await flush();
    expect(vm.streamOptions.map((item: { value: string }) => item.value)).toEqual(["cam-2"]);
  });

  it("does not read node streams for a pull proxy", async () => {
    const wrapper = mountForm({ kind: "pull" });
    await wrapper.setProps({ visible: true });
    await flush();
    // 拉流代理的源是外部地址，跟本机在线流无关，不该白跑一次请求
    expect(api.listStreams).not.toHaveBeenCalled();
  });
});
