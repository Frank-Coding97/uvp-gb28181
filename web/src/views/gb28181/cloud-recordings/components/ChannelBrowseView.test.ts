import { flushPromises, mount } from "@vue/test-utils";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { defineComponent } from "vue";
import dayjs from "dayjs";

const api = vi.hoisted(() => ({
  listRecordingFiles: vi.fn(),
  issueRecordingAccess: vi.fn(),
  contentURL: vi.fn((id: string, capability: string) => `/content/${id}?cap=${capability}`)
}));

vi.mock("../api", async importOriginal => ({ ...(await importOriginal<typeof import("../api")>()), ...api }));

import ChannelBrowseView from "./ChannelBrowseView.vue";

const treeStub = defineComponent({
  name: "ChannelSourceTree",
  emits: ["select", "selectGroup", "favoriteSaved"],
  template:
    "<div><button data-testid='pick-channel' @click=\"$emit('select', { id: 9, name: '东门', alias: '', channelId: '34020000001320000001', deviceId: '34020000001110000001' })\">东门</button></div>"
});

const stubs = {
  ChannelSourceTree: treeStub,
  "a-range-picker": { template: "<div data-testid='range-picker' />" },
  "a-button": { template: "<button><slot /></button>" }
};

function segment(id: string, startTime: string, availability = "available") {
  return {
    id,
    fileKey: `key-${id}`,
    channelId: "9",
    channelCode: "34020000001320000001",
    channelName: "东门",
    deviceId: "34020000001110000001",
    deviceName: "一号 NVR",
    node: { id: "8", name: "边缘节点 A", state: "online" },
    fileName: `${id}.mp4`,
    startTime,
    endTime: new Date(Date.parse(startTime) + 30 * 60 * 1000).toISOString(),
    timeLen: 1800,
    fileSize: 104857600,
    source: "hook",
    metadataState: "complete",
    availability,
    recordDate: null,
    discoveredAt: null,
    lastSeenAt: null,
    missingAt: null
  };
}

function pageResult(list: unknown[], total = list.length) {
  return { code: 0, message: "", data: { list, total, page: 1, pageSize: 100 } };
}

describe("channel browse view", () => {
  beforeEach(() => {
    api.listRecordingFiles.mockReset();
    api.issueRecordingAccess.mockReset();
    api.contentURL.mockClear();
    api.issueRecordingAccess.mockResolvedValue({ data: { capability: "cap-1" } });
  });

  it("asks the user to pick a channel before querying", async () => {
    const wrapper = mount(ChannelBrowseView, { global: { stubs } });
    await flushPromises();

    expect(wrapper.get("[data-testid='channel-browse-hint']").text()).toContain("从左侧设备树选择一路通道");
    expect(api.listRecordingFiles).not.toHaveBeenCalled();
  });

  it("queries by channel primary key and lists segments in chronological order", async () => {
    api.listRecordingFiles.mockResolvedValue(
      pageResult([segment("2", "2026-12-05T10:30:00Z"), segment("1", "2026-12-05T10:00:00Z")])
    );
    const wrapper = mount(ChannelBrowseView, { global: { stubs } });
    await wrapper.get("[data-testid='pick-channel']").trigger("click");
    await flushPromises();

    expect(api.listRecordingFiles).toHaveBeenCalledTimes(1);
    const query = api.listRecordingFiles.mock.calls[0][0];
    expect(query.channelId).toBe("9");
    expect(query.page).toBe(1);
    expect(query.pageSize).toBe(100);
    expect(query.start).toBeTruthy();
    expect(query.end).toBeTruthy();

    // 后端是 start_time DESC，界面上必须反过来（早 → 晚），播完才能顺着接下一段。
    const items = wrapper.findAll("[data-testid^='channel-segment-']");
    expect(items).toHaveLength(2);
    // 段卡显示的是**本地时间**，所以期望值也按本地时区格式化，别写死 UTC 小时数。
    expect(items[0].text()).toContain(dayjs("2026-12-05T10:00:00Z").format("HH:mm:ss"));
    expect(items[1].text()).toContain(dayjs("2026-12-05T10:30:00Z").format("HH:mm:ss"));
  });

  it("issues a one-shot access capability and mounts the video", async () => {
    api.listRecordingFiles.mockResolvedValue(pageResult([segment("1", "2026-12-05T10:00:00Z")]));
    const wrapper = mount(ChannelBrowseView, { global: { stubs } });
    await wrapper.get("[data-testid='pick-channel']").trigger("click");
    await flushPromises();

    await wrapper.get("[data-testid='channel-segment-0']").trigger("click");
    await flushPromises();

    expect(api.issueRecordingAccess).toHaveBeenCalledWith("1", "play");
    expect(api.contentURL).toHaveBeenCalledWith("1", "cap-1");
    expect(wrapper.get("[data-testid='channel-browse-video']").attributes("src")).toBe("/content/1?cap=cap-1");
  });

  it("disables segments the node cannot serve", async () => {
    api.listRecordingFiles.mockResolvedValue(
      pageResult([segment("1", "2026-12-05T10:00:00Z", "node_offline"), segment("2", "2026-12-05T10:30:00Z")])
    );
    const wrapper = mount(ChannelBrowseView, { global: { stubs } });
    await wrapper.get("[data-testid='pick-channel']").trigger("click");
    await flushPromises();

    const items = wrapper.findAll("[data-testid^='channel-segment-']");
    // 反转后顺序是 [可播(10:30), 节点离线(10:00)]
    expect(items[0].attributes("disabled")).toBeUndefined();
    expect(items[1].attributes("disabled")).toBeDefined();
    expect(items[1].text()).toContain("节点离线");
  });

  it("chains the next playable segment when one ends", async () => {
    api.listRecordingFiles.mockResolvedValue(
      pageResult([segment("2", "2026-12-05T10:30:00Z"), segment("1", "2026-12-05T10:00:00Z")])
    );
    const wrapper = mount(ChannelBrowseView, { global: { stubs } });
    await wrapper.get("[data-testid='pick-channel']").trigger("click");
    await flushPromises();

    await wrapper.get("[data-testid='channel-segment-0']").trigger("click");
    await flushPromises();
    await wrapper.get("[data-testid='channel-browse-video']").trigger("ended");
    await flushPromises();

    expect(api.issueRecordingAccess).toHaveBeenNthCalledWith(2, "2", "play");
  });

  it("keeps the current channel query when refresh() is called by the host page", async () => {
    api.listRecordingFiles.mockResolvedValue(pageResult([segment("1", "2026-12-05T10:00:00Z")]));
    const wrapper = mount(ChannelBrowseView, { global: { stubs } });
    await wrapper.get("[data-testid='pick-channel']").trigger("click");
    await flushPromises();

    (wrapper.vm as unknown as { refresh: () => void }).refresh();
    await flushPromises();

    expect(api.listRecordingFiles).toHaveBeenCalledTimes(2);
    expect(api.listRecordingFiles.mock.calls[1][0].channelId).toBe("9");
  });

  it("surfaces query failures instead of an empty list", async () => {
    api.listRecordingFiles.mockRejectedValue({ response: { status: 503 } });
    const wrapper = mount(ChannelBrowseView, { global: { stubs } });
    await wrapper.get("[data-testid='pick-channel']").trigger("click");
    await flushPromises();

    expect(wrapper.get("[data-testid='channel-browse-error']").text()).toContain("录像节点暂不可用");
  });
});
