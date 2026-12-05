import { flushPromises, mount } from "@vue/test-utils";
import { defineComponent, type Component } from "vue";
import { beforeEach, describe, expect, it, vi } from "vitest";

const pullApi = vi.hoisted(() => ({ listPullProxies: vi.fn() }));
const pushApi = vi.hoisted(() => ({ listZLMPushIngests: vi.fn() }));

vi.mock("@/api/gb28181-zlm-pull-proxy", () => pullApi);
vi.mock("@/api/gb28181-zlm-push-ingest", () => pushApi);

import IngressSourceList from "./IngressSourceList.vue";

function pullRow(overrides: Record<string, unknown> = {}) {
  return {
    id: 11,
    name: "大门拉流",
    nodeId: 7,
    nodeName: "zlm-220",
    app: "pull",
    stream: "gate",
    sourceUrl: "rtsp://cam/******",
    timeoutSec: 10,
    rtpType: 0,
    noneReader: "keep",
    retryCount: 0,
    enableAudio: true,
    enableMp4: false,
    enabled: true,
    createdBy: 1,
    createdAt: 0,
    present: true,
    online: true,
    status: 0,
    liveSecs: 5,
    readerCount: 0,
    bytesSpeed: 0,
    rePullCount: 0,
    playbackUrls: { wsFlv: "ws://zlm/pull/gate.live.flv" },
    ...overrides
  };
}

function pushRow(overrides: Record<string, unknown> = {}) {
  return {
    id: 21,
    nodeId: 8,
    nodeName: "zlm-b",
    app: "live",
    stream: "obs",
    name: "OBS 推流",
    secret: "x",
    enabled: true,
    enableAudio: false,
    recordEnabled: false,
    createdBy: 1,
    createdAt: 0,
    rtmpUrl: "",
    rtspUrl: "",
    portsProbed: true,
    online: true,
    readerCount: 0,
    bytesSpeed: 0,
    liveSecs: 1,
    playbackUrls: { wsFlv: "ws://zlm/live/obs.live.flv" },
    ...overrides
  };
}

function page<T>(list: T[], truncated = false) {
  return { code: 0, message: "", data: { list, total: list.length, page: 1, pageSize: 100, truncated } };
}

function mountList(props: Record<string, unknown> = {}, stubs: Record<string, Component | boolean> = {}) {
  return mount(IngressSourceList, { props, global: { stubs } });
}

/** 分页条只在真实环境里是 Arco 组件；测试用桩把 change 事件打出来。 */
const PaginationStub = defineComponent({
  name: "APagination",
  props: { current: { type: Number, default: 1 }, disabled: { type: Boolean, default: false } },
  emits: ["change"],
  template: `<button class="pagination-stub" :disabled="disabled" @click="$emit('change', current + 1)">{{ current }}</button>`
});

describe("ingress source list", () => {
  beforeEach(() => {
    pullApi.listPullProxies.mockReset();
    pushApi.listZLMPushIngests.mockReset();
    pullApi.listPullProxies.mockResolvedValue(page([pullRow()]));
    pushApi.listZLMPushIngests.mockResolvedValue(page([pushRow()]));
  });

  it("merges pull proxies and push ingests into one list on mount", async () => {
    const wrapper = mountList();
    await flushPromises();

    expect(pullApi.listPullProxies).toHaveBeenCalledWith({ page: 1, pageSize: 100 });
    expect(pushApi.listZLMPushIngests).toHaveBeenCalledWith({ page: 1, pageSize: 100 });
    const rows = wrapper.findAll(".ingress-source-row");
    expect(rows).toHaveLength(2);
    expect(rows[0].text()).toContain("大门拉流");
    expect(rows[1].text()).toContain("OBS 推流");
    // 统计条画在宿主标题行里，这里只负责把数字报上去
    expect(wrapper.emitted("stats")?.at(-1)?.[0]).toMatchObject({ online: 2, offline: 0, hasFilters: false });
  });

  it("emits the whole stream when a row is clicked", async () => {
    const wrapper = mountList();
    await flushPromises();

    await wrapper.get("[data-test=ingress-source-row-push-21]").trigger("click");
    const emitted = wrapper.emitted("select");
    expect(emitted).toHaveLength(1);
    expect(emitted?.[0][0]).toMatchObject({ kind: "push", id: 21, app: "live", stream: "obs", online: true });
  });

  it("greys out streams already on the wall and refuses to emit them again", async () => {
    const wrapper = mountList({ usedStreamKeys: ["7:pull:gate"] });
    await flushPromises();

    const usedRow = wrapper.get("[data-test=ingress-source-row-pull-11]");
    expect(usedRow.attributes("disabled")).toBeDefined();
    await usedRow.trigger("click");
    expect(wrapper.emitted("select")).toBeUndefined();
  });

  it("keeps the other source when one of the two list calls fails", async () => {
    pullApi.listPullProxies.mockResolvedValue({ code: 500, message: "拉流代理服务不可用", data: null });
    const wrapper = mountList();
    await flushPromises();

    expect(wrapper.text()).toContain("拉流代理服务不可用");
    // 另一半照常可用：整体失败会让用户连能播的推流也看不到
    expect(wrapper.findAll(".ingress-source-row")).toHaveLength(1);
    expect(wrapper.get(".ingress-source-row").text()).toContain("OBS 推流");
  });

  it("filters by keyword and by kind from the collapsed filter panel", async () => {
    const wrapper = mountList();
    await flushPromises();

    await wrapper.get("[data-test=ingress-source-search]").setValue("obs");
    expect(wrapper.findAll(".ingress-source-row")).toHaveLength(1);
    expect(wrapper.get(".ingress-source-row").text()).toContain("OBS 推流");

    await wrapper.get("[data-test=ingress-source-search]").setValue("");
    // 筛选默认收起，和设备树「行政区划」下的一致；漏斗按钮在宿主标题行里，这里只暴露开关
    expect(wrapper.find("#ingress-source-filters").exists()).toBe(false);
    (wrapper.vm as unknown as { toggleFilters: () => void }).toggleFilters();
    await flushPromises();
    expect(wrapper.find("#ingress-source-filters").exists()).toBe(true);

    const kindButtons = wrapper.findAll(".ingress-source-filter-row")[0].findAll("button");
    await kindButtons[1].trigger("click");
    expect(wrapper.findAll(".ingress-source-row")).toHaveLength(1);
    expect(wrapper.get(".ingress-source-row").text()).toContain("大门拉流");
    // 筛选生效时漏斗按钮要亮（宿主按 hasFilters 画），否则用户不知道列表为什么变短
    expect(wrapper.emitted("stats")?.at(-1)?.[0]).toMatchObject({ hasFilters: true, filtersOpen: true });
  });

  it("keeps offline pull proxies in play-all but drops offline pushes", async () => {
    pullApi.listPullProxies.mockResolvedValue(
      page([
        pullRow(),
        pullRow({ id: 12, name: "停用代理", enabled: false }),
        // 拉流代理报离线只是「此刻没在拉」，点播能把它拉起来 ⇒ 照样进「播放全部」
        pullRow({ id: 13, name: "没在拉", online: false, present: false })
      ])
    );
    pushApi.listZLMPushIngests.mockResolvedValue(
      page([
        pushRow(),
        // 推流接入没人推就是真没有，拉起也变不出来 ⇒ 必须在线
        pushRow({ id: 22, name: "没在推", online: false })
      ])
    );
    const wrapper = mountList();
    await flushPromises();

    const streams = (wrapper.vm as unknown as { playableStreams: () => { id: number }[] }).playableStreams();
    // 停用的两类都不要；离线拉流要（现场拉起），离线推流不要
    expect(streams.map(row => row.id).sort()).toEqual([11, 13, 21]);
  });

  it("shows status as a coloured dot instead of text", async () => {
    const wrapper = mountList();
    await flushPromises();

    const dots = wrapper.findAll(".ingress-source-row .ingress-status-dot");
    expect(dots).toHaveLength(2);
    expect(dots[0].classes()).toContain("online");
    expect(dots[0].attributes("aria-label")).toBe("在线");
    // ⛔ 状态不再以文字出现在行内（否则又回到「在线/未拉流」两套写法）
    expect(wrapper.findAll(".ingress-source-row")[0].text()).not.toContain("在线");
  });

  it("pages the list at the bottom like the device tree", async () => {
    const many = Array.from({ length: 60 }, (_, index) => pullRow({ id: 100 + index, name: `流 ${index}`, stream: `s${index}` }));
    pullApi.listPullProxies.mockResolvedValue(page(many));
    pushApi.listZLMPushIngests.mockResolvedValue(page([]));

    const wrapper = mountList({}, { "a-pagination": PaginationStub });
    await flushPromises();

    expect(wrapper.findAll(".ingress-source-row")).toHaveLength(50);
    expect(wrapper.get(".ingress-source-total").text()).toContain("共 60 路");

    await wrapper.get(".pagination-stub").trigger("click");
    expect(wrapper.findAll(".ingress-source-row")).toHaveLength(10);
    expect(wrapper.get(".pagination-stub").text()).toBe("2");

    // 换筛选条件要回到第一页，否则会停在不存在的页码上看着像空列表
    await wrapper.get("[data-test=ingress-source-search]").setValue("流 1");
    expect(wrapper.get(".pagination-stub").text()).toBe("1");
  });

  it("polls every 10 seconds while mounted so a pulled-up stream turns green", async () => {
    vi.useFakeTimers();
    try {
      pullApi.listPullProxies.mockResolvedValue(page([pullRow({ id: 13, name: "没在拉", online: false, present: false })]));
      pushApi.listZLMPushIngests.mockResolvedValue(page([]));
      const wrapper = mountList();
      await vi.advanceTimersByTimeAsync(0);
      expect(pullApi.listPullProxies).toHaveBeenCalledTimes(1);
      expect(wrapper.get(".ingress-source-row .ingress-status-dot").classes()).toContain("offline");

      // 点播把流拉起来了：下一次轮询就该把红点刷成绿点
      pullApi.listPullProxies.mockResolvedValue(page([pullRow({ id: 13, name: "没在拉", online: true })]));
      await vi.advanceTimersByTimeAsync(10_000);
      expect(pullApi.listPullProxies).toHaveBeenCalledTimes(2);
      expect(wrapper.get(".ingress-source-row .ingress-status-dot").classes()).toContain("online");

      // 卸载（切走页签）后必须停表，否则会一直问 ZLM
      wrapper.unmount();
      await vi.advanceTimersByTimeAsync(30_000);
      expect(pullApi.listPullProxies).toHaveBeenCalledTimes(2);
    } finally {
      vi.useRealTimers();
    }
  });
});
