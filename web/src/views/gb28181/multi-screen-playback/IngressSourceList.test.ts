import { flushPromises, mount } from "@vue/test-utils";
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

function mountList(props: Record<string, unknown> = {}) {
  return mount(IngressSourceList, { props });
}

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
    expect(wrapper.text()).toContain("在线 2");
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

  it("filters by keyword and by kind from the toolbar", async () => {
    const wrapper = mountList();
    await flushPromises();

    await wrapper.get("[data-test=ingress-source-search]").setValue("obs");
    expect(wrapper.findAll(".ingress-source-row")).toHaveLength(1);
    expect(wrapper.get(".ingress-source-row").text()).toContain("OBS 推流");

    await wrapper.get("[data-test=ingress-source-search]").setValue("");
    const kindButtons = wrapper.findAll(".ingress-source-filters > div")[0].findAll("button");
    await kindButtons[1].trigger("click");
    expect(wrapper.findAll(".ingress-source-row")).toHaveLength(1);
    expect(wrapper.get(".ingress-source-row").text()).toContain("大门拉流");
  });

  it("refreshes on demand without polling", async () => {
    vi.useFakeTimers();
    try {
      const wrapper = mountList();
      await vi.advanceTimersByTimeAsync(0);
      expect(pullApi.listPullProxies).toHaveBeenCalledTimes(1);

      // ⛔ 列表的 online 是实时查媒体服务器的，定时轮询会把 ZLM 问爆
      await vi.advanceTimersByTimeAsync(60_000);
      expect(pullApi.listPullProxies).toHaveBeenCalledTimes(1);

      await wrapper.get(".ingress-source-refresh").trigger("click");
      await vi.advanceTimersByTimeAsync(0);
      expect(pullApi.listPullProxies).toHaveBeenCalledTimes(2);
    } finally {
      vi.useRealTimers();
    }
  });
});
