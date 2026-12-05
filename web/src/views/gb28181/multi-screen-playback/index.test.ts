import { flushPromises, mount } from "@vue/test-utils";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { createPinia, setActivePinia } from "pinia";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { nextTick } from "vue";

const api = vi.hoisted(() => ({
  listChannels: vi.fn()
}));
const favoriteDialog = vi.hoisted(() => ({ opened: false, channels: [] as ChannelVO[] }));
const playback = vi.hoisted(() => ({
  startPlay: vi.fn(),
  reportPlaybackClientEvent: vi.fn(),
  stopPlay: vi.fn(),
  controlPtz: vi.fn(),
  getControlCapabilities: vi.fn()
}));
const message = vi.hoisted(() => ({
  success: vi.fn(),
  info: vi.fn(),
  warning: vi.fn(),
  error: vi.fn()
}));
const account = vi.hoisted(() => ({ permissions: ["*:*:*"] as string[] }));
/** 菜单树：`/media/ingress` 在不在，决定左侧有没有「推拉流」页签。 */
const routeStore = vi.hoisted(() => ({ routeList: [] as Array<{ path: string }> }));
const pullProxyApi = vi.hoisted(() => ({ startPullProxyStream: vi.fn() }));
const ingressList = vi.hoisted(() => ({ refreshed: 0, filterToggles: 0 }));

vi.mock("../device-mgmt/api", () => api);
vi.mock("@/api/gb28181", () => playback);
vi.mock("@/api/gb28181-zlm-pull-proxy", () => pullProxyApi);
vi.mock("@/store/modules/user", () => ({ useUserStoreHook: () => ({ account }) }));
vi.mock("@/store/modules/route-config", () => ({ useRouteConfigStore: () => routeStore }));
vi.mock("@arco-design/web-vue", () => ({ Message: message }));
vi.mock("./IngressSourceList.vue", () => ({
  default: {
    name: "IngressSourceList",
    props: ["usedStreamKeys"],
    emits: ["select", "stats"],
    setup(_props: unknown, { expose }: { expose: (value: unknown) => void }) {
      expose({
        refresh: () => (ingressList.refreshed += 1),
        toggleFilters: () => (ingressList.filterToggles += 1),
        // 「播放全部」在流页签下就吃这份顺序
        playableStreams: () => [
          {
            kind: "pull",
            id: 11,
            name: "大门拉流",
            app: "pull",
            stream: "gate",
            nodeId: 7,
            nodeName: "zlm-220",
            enableAudio: true,
            enabled: true,
            online: true,
            present: true,
            playbackUrls: { wsFlv: "ws://zlm/pull/gate.live.flv" }
          },
          {
            kind: "push",
            id: 21,
            name: "OBS 推流",
            app: "live",
            stream: "obs",
            nodeId: 8,
            nodeName: "zlm-b",
            enableAudio: false,
            enabled: true,
            online: true,
            playbackUrls: { wsFlv: "ws://zlm/live/obs.live.flv" }
          },
          {
            // 拉流代理报离线只是「此刻没在拉」，播放全部要现场把它拉起来
            kind: "pull",
            id: 13,
            name: "离线拉流",
            app: "pull",
            stream: "warehouse",
            nodeId: 7,
            nodeName: "zlm-220",
            enableAudio: false,
            enabled: true,
            online: false,
            present: false,
            playbackUrls: { wsFlv: "ws://zlm/pull/warehouse.live.flv" }
          }
        ]
      });
      return {};
    },
    template: `
            <div data-test="ingress-source-list" :data-used="JSON.stringify(usedStreamKeys || [])">
                <button data-test="ingress-pull-online" @click="$emit('select', {
                    kind: 'pull', id: 11, name: '大门拉流', app: 'pull', stream: 'gate', nodeId: 7, nodeName: 'zlm-220',
                    enableAudio: true, enabled: true, online: true, present: true,
                    playbackUrls: { wsFlv: 'ws://zlm/pull/gate.live.flv' }
                })">大门拉流</button>
                <button data-test="ingress-pull-stopped" @click="$emit('select', {
                    kind: 'pull', id: 12, name: '仓库拉流', app: 'pull', stream: 'warehouse', nodeId: 7, nodeName: 'zlm-220',
                    enableAudio: false, enabled: true, online: false, present: false,
                    playbackUrls: { wsFlv: 'ws://zlm/pull/warehouse.live.flv' }
                })">仓库拉流</button>
                <button data-test="ingress-pull-disabled" @click="$emit('select', {
                    kind: 'pull', id: 13, name: '停用拉流', app: 'pull', stream: 'off', nodeId: 7, nodeName: 'zlm-220',
                    enableAudio: false, enabled: false, online: false, present: false, playbackUrls: {}
                })">停用拉流</button>
                <button data-test="ingress-push-online" @click="$emit('select', {
                    kind: 'push', id: 21, name: 'OBS 推流', app: 'live', stream: 'obs', nodeId: 8, nodeName: 'zlm-b',
                    enableAudio: false, enabled: true, online: true,
                    playbackUrls: { wsFlv: 'ws://zlm/live/obs.live.flv' }
                })">OBS 推流</button>
                <button data-test="ingress-push-offline" @click="$emit('select', {
                    kind: 'push', id: 22, name: '待推流', app: 'live', stream: 'idle', nodeId: 8, nodeName: 'zlm-b',
                    enableAudio: true, enabled: true, online: false, playbackUrls: {}
                })">待推流</button>
            </div>
        `
  }
}));
vi.mock("../components/channel-tree/ChannelSourceTree.vue", () => ({
  default: {
    name: "ChannelSourceTree",
    props: ["usedChannelIds", "view", "showStreams"],
    emits: ["select", "selectGroup", "favoriteSaved", "refreshStreams", "update:streamsActive"],
    setup(_props: unknown, { expose }: { expose: (value: unknown) => void }) {
      expose({
        openFavoriteDialogForChannels: (channels: ChannelVO[]) => {
          favoriteDialog.opened = true;
          favoriteDialog.channels = channels;
        }
      });
      return { favoriteDialog };
    },
    template: `
            <div data-test="playback-source-tree" :data-view="view" :data-show-streams="String(Boolean(showStreams))">
                <button data-test="source-channel-1" @click="$emit('select', {
                    id: 1, channelId: 'channel-1', deviceId: 'device-1', name: '东门', status: 1, audioEnabled: false
                })">东门</button>
                <button data-test="source-channel-2" @click="$emit('select', {
                    id: 2, channelId: 'channel-2', deviceId: 'device-2', name: '西门', status: 1, audioEnabled: false
                })">西门</button>
                <button data-test="favorite-group-1" @click="$emit('selectGroup', {
                    id: 'group-1', name: '重点通道', channels: [{ id: 3, channelId: 'channel-3', deviceId: 'device-1', name: '后门', status: 1, audioEnabled: false }]
                })">重点通道</button>
                <button data-test="favorite-saved" @click="$emit('favoriteSaved', '重点设备', 1, 0)">收藏成功</button>
                <button data-test="tree-refresh-streams" @click="$emit('refreshStreams')">刷新流</button>
                <button data-test="tree-enter-streams" @click="$emit('update:streamsActive', true)">进推拉流</button>
                <button data-test="tree-leave-streams" @click="$emit('update:streamsActive', false)">回目录</button>
                <span v-if="favoriteDialog.opened" data-test="favorite-dialog-opened" />
                <slot name="streams" />
            </div>
        `
  }
}));
vi.mock("../components/PlayWindow.vue", () => ({
  default: {
    name: "PlayWindow",
    props: ["url", "zlmWebrtc"],
    emits: ["first-frame", "player-error"],
    template: `<div class="mock-play-window" :data-url="url" :data-zlm-webrtc="String(Boolean(zlmWebrtc))">
            <button data-test="mock-first-frame" @click="$emit('first-frame', { event: 'first_frame', clientElapsedMs: 120 })" />
            <button data-test="mock-player-error" @click="$emit('player-error', { event: 'player_error', code: 'player_timeout', clientElapsedMs: 240 })" />
        </div>`
  }
}));
import MultiScreenPlayback from "./index.vue";
import type { ChannelVO } from "../device-mgmt/api";
import { usePlaybackConsoleStore } from "@/store/modules/playback-console";

describe("multi-screen playback page", () => {
  beforeEach(() => {
    account.permissions = ["*:*:*"];
    setActivePinia(createPinia());
    api.listChannels.mockReset();
    favoriteDialog.opened = false;
    favoriteDialog.channels = [];
    playback.startPlay.mockImplementation(async (_deviceId: string, channelId: string) => ({
      code: 0,
      data: {
        streamId: `stream-${channelId}`,
        ssrc: `ssrc-${channelId}`,
        app: "rtp",
        urls: { wsFlv: `ws://zlm/${channelId}.live.flv` },
        wsflvUrl: `ws://zlm/${channelId}.live.flv`,
        httpFlvUrl: "",
        hlsUrl: "",
        expireAt: 0
      }
    }));
    playback.reportPlaybackClientEvent.mockReset();
    playback.reportPlaybackClientEvent.mockResolvedValue({ code: 0, data: { accepted: true } });
    playback.stopPlay.mockResolvedValue({ code: 0, data: { released: true, streamId: "" } });
    playback.controlPtz.mockResolvedValue({ code: 0, data: { action: "accepted" } });
    playback.getControlCapabilities.mockResolvedValue({
      code: 0,
      data: { basicPtz: { state: "supported", reason: "" } }
    });
    message.success.mockReset();
    message.info.mockReset();
    message.warning.mockReset();
    message.error.mockReset();
    routeStore.routeList = [{ path: "/media/ingress" }];
    ingressList.refreshed = 0;
    pullProxyApi.startPullProxyStream.mockReset();
    pullProxyApi.startPullProxyStream.mockResolvedValue({
      code: 0,
      data: {
        id: 12,
        name: "仓库拉流",
        nodeId: 7,
        nodeName: "zlm-220",
        app: "pull",
        stream: "warehouse",
        sourceUrl: "rtsp://cam/******",
        timeoutSec: 10,
        rtpType: 0,
        noneReader: "keep",
        retryCount: 0,
        enableAudio: false,
        enableMp4: false,
        enabled: true,
        createdBy: 1,
        createdAt: 0,
        present: true,
        online: true,
        status: 0,
        liveSecs: 1,
        readerCount: 0,
        bytesSpeed: 0,
        rePullCount: 0,
        playbackUrls: { wsFlv: "ws://zlm/pull/warehouse.live.flv" }
      }
    });
  });

  it("renders four stable slots and the dedicated playback source tree", async () => {
    const wrapper = mount(MultiScreenPlayback);
    await flushPromises();

    expect(wrapper.find("[data-test=playback-source-tree]").exists()).toBe(true);
    expect(wrapper.findAll("[data-test=screen-slot]")).toHaveLength(4);
    expect(wrapper.findAll(".unplayed-cover")).toHaveLength(4);
    expect(wrapper.find("[data-test=layout-9]").exists()).toBe(true);
    expect(wrapper.find("[data-test=my-favorites] .lucide-star").exists()).toBe(true);
  });

  it("places the source panel and monitor directly in the page without another workspace shell", () => {
    const wrapper = mount(MultiScreenPlayback);
    const page = wrapper.get(".multi-screen-page");

    expect(page.find(".workspace").exists()).toBe(false);
    expect(wrapper.get(".source-panel").element.parentElement).toBe(page.element);
    expect(wrapper.get(".monitor-area").element.parentElement).toBe(page.element);
    wrapper.unmount();
  });

  it("keeps guest batch viewing and polling while hiding favorite persistence and PTZ", async () => {
    account.permissions = [
      "gb28181:device:view",
      "gb28181:play:start",
      "gb28181:play:monitor",
      "gb28181:device-record:query",
      "gb28181:device-record:play"
    ];
    const wrapper = mount(MultiScreenPlayback);
    await flushPromises();

    expect(wrapper.find("[data-test=play-all]").exists()).toBe(true);
    expect(wrapper.find("[data-test=polling-settings]").exists()).toBe(true);
    // ⭐ 权限改造（2026-10-11）：收藏入口保留可见但置灰，不再从工具栏消失。
    expect(wrapper.find("[data-test=my-favorites]").exists()).toBe(true);
    expect(wrapper.get("[data-test=my-favorites]").attributes("disabled")).toBeDefined();
    expect(wrapper.find(".basic-ptz").exists()).toBe(false);

    api.listChannels.mockResolvedValue({
      code: 0,
      data: {
        list: [{ id: 11, channelId: "channel-1", deviceId: "device-1", name: "东门", status: 1, audioEnabled: false }],
        total: 1,
        page: 1,
        pageSize: 200
      }
    });
    await wrapper.get("[data-test=play-all]").trigger("click");
    await flushPromises();
    expect(api.listChannels).toHaveBeenCalled();
    expect(playback.startPlay).toHaveBeenCalled();
    wrapper.unmount();
  });

  it("keeps the monitor toolbar clickable when the mobile workspace shrinks", () => {
    const source = readFileSync(resolve(process.cwd(), "src/views/gb28181/multi-screen-playback/index.vue"), "utf8");

    expect(source).toMatch(/\.monitor-toolbar\s*\{[^}]*flex:\s*0 0 auto;/s);
  });

  it("collapses the monitor toolbar in fullscreen and reveals it from the top edge", async () => {
    const source = readFileSync(resolve(process.cwd(), "src/views/gb28181/multi-screen-playback/index.vue"), "utf8");

    const fullscreenRule = source.match(/\.monitor-area\.fullscreen \.monitor-toolbar\s*\{([^}]*)\}/s)?.[1] ?? "";
    expect(fullscreenRule).toMatch(/position:\s*absolute;/);
    expect(fullscreenRule).toMatch(/transform:\s*translateY\(-100%\);/);
    expect(fullscreenRule).toMatch(/opacity:\s*0;/);
    expect(fullscreenRule).toMatch(/transition:[^;]*transform/s);

    // 收起来以后鼠标没法"悬浮到一个已经滑出屏幕的元素"，必须靠顶部感应带把操作栏接回来
    expect(source).toContain('<div v-if="isFullscreen" class="toolbar-reveal-zone" aria-hidden="true" />');
    expect(source).toMatch(
      /\.monitor-area\.fullscreen \.toolbar-reveal-zone:hover ~ \.monitor-toolbar,\s*\.monitor-area\.fullscreen \.monitor-toolbar:hover,\s*\.monitor-area\.fullscreen \.monitor-toolbar:focus-within\s*\{[^}]*opacity:\s*1;[^}]*transform:\s*translateY\(0\);/s
    );
    expect(source).toMatch(
      /@media \(hover: none\) \{\s*\.monitor-area\.fullscreen \.monitor-toolbar \{[^}]*position:\s*static;/s
    );

    // 轮询设置弹层必须压在悬浮操作栏上面
    expect(source).toMatch(/\.polling-backdrop\s*\{[^}]*z-index:\s*40;/s);

    const wrapper = mount(MultiScreenPlayback);
    expect(wrapper.find(".toolbar-reveal-zone").exists()).toBe(false);
    expect(wrapper.get(".monitor-area").classes()).not.toContain("fullscreen");

    Object.defineProperty(document, "fullscreenElement", {
      configurable: true,
      get: () => wrapper.get(".monitor-area").element
    });
    document.dispatchEvent(new Event("fullscreenchange"));
    await nextTick();

    expect(wrapper.get(".monitor-area").classes()).toContain("fullscreen");
    expect(wrapper.find(".toolbar-reveal-zone").exists()).toBe(true);
    expect(wrapper.find("[data-test=fullscreen]").exists()).toBe(true);

    Object.defineProperty(document, "fullscreenElement", { configurable: true, get: () => null });
    document.dispatchEvent(new Event("fullscreenchange"));
    await nextTick();
    expect(wrapper.find(".toolbar-reveal-zone").exists()).toBe(false);
    wrapper.unmount();
  });

  it("keeps the desktop polling countdown content inside its status button", () => {
    const source = readFileSync(resolve(process.cwd(), "src/views/gb28181/multi-screen-playback/index.vue"), "utf8");

    const pollingRule = source.match(/\.playback-actions button\.polling-control\.counting\s*\{([^}]*)\}/s)?.[1] ?? "";
    expect(pollingRule).toMatch(/width:\s*44px/);
    expect(pollingRule).toMatch(/flex-shrink:\s*0/);
    expect(source).not.toContain('class="countdown-label"');
  });

  it("fills the playback window on tall large-screen slots", () => {
    const source = readFileSync(resolve(process.cwd(), "src/views/gb28181/multi-screen-playback/index.vue"), "utf8");

    expect(source).toMatch(/\.slot-body :deep\(\.play-window\)\s*\{[^}]*height:\s*100%;[^}]*aspect-ratio:\s*auto;/s);
    expect(source).toMatch(/\.slot-body :deep\(\.play-window video\)\s*\{[^}]*object-fit:\s*contain !important;/s);
  });

  it("overlays the channel header on hover and removes the footer layout", async () => {
    const source = readFileSync(resolve(process.cwd(), "src/views/gb28181/multi-screen-playback/index.vue"), "utf8");

    expect(source).toMatch(/\.slot-topline\s*\{[^}]*position:\s*absolute;[^}]*z-index:\s*6;/s);
    const slotToplineRule = source.match(/\.slot-topline\s*\{([^}]*)\}/s)?.[1] ?? "";
    expect(slotToplineRule).toMatch(/min-height:\s*28px/);
    expect(slotToplineRule).toMatch(/background:\s*rgb\(15 23 42 \/ 72%\)/);
    expect(source).toMatch(/\.screen-slot:hover\s+\.slot-topline,\s*\.screen-slot:focus-within\s+\.slot-topline/);
    expect(source).not.toContain('<footer class="slot-footer">');
    // 节点名对通道取点播结果、对推拉流取列表里的节点名，统一走 slotNodeName()
    expect(source).toContain('v-if="slotNodeName(slot)" class="slot-node-name">节点 {{ slotNodeName(slot) }}</span>');
    expect(source).toContain('<SlidersHorizontal :size="15" aria-hidden="true" />');
    expect(source).not.toContain('aria-label="打开通道控制台" title="打开通道控制台" @click.stop="openConsole(slot)"><Maximize2');

    const wrapper = mount(MultiScreenPlayback);
    await wrapper.get("[data-test=source-channel-1]").trigger("click");
    await flushPromises();
    expect(wrapper.find(".slot-footer").exists()).toBe(false);
  });

  it("shows the media node name in the floating channel header", async () => {
    playback.startPlay.mockResolvedValueOnce({
      code: 0,
      data: {
        streamId: "stream-channel-1",
        ssrc: "ssrc-channel-1",
        app: "rtp",
        node: { name: "zlm-220" },
        urls: { wsFlv: "ws://zlm/channel-1.live.flv" },
        wsflvUrl: "ws://zlm/channel-1.live.flv",
        httpFlvUrl: "",
        hlsUrl: "",
        expireAt: 0
      }
    });
    const wrapper = mount(MultiScreenPlayback);
    await wrapper.get("[data-test=source-channel-1]").trigger("click");
    await flushPromises();

    expect(wrapper.get(".slot-node-name").text()).toBe("节点 zlm-220");
  });

  it("opens the singleton playback console and leaves it alive when this route unmounts", async () => {
    const wrapper = mount(MultiScreenPlayback);
    await wrapper.get("[data-test=source-channel-1]").trigger("click");
    await flushPromises();

    await wrapper.get("[data-test=slot-console-0]").trigger("click");
    const consoleStore = usePlaybackConsoleStore();
    expect(consoleStore.visible).toBe(true);
    expect(consoleStore.channel).toEqual(expect.objectContaining({ channelId: "channel-1" }));

    wrapper.unmount();
    expect(consoleStore.visible).toBe(true);
    expect(consoleStore.channel?.channelId).toBe("channel-1");
  });

  it("opens the favorite group dialog for current playback without changing playback", async () => {
    const wrapper = mount(MultiScreenPlayback);
    expect(wrapper.get("[data-test=my-favorites]").attributes("aria-label")).toBe("收藏当前播放通道");
    expect(wrapper.get("[data-test=my-favorites]").attributes("title")).toBe("收藏当前播放通道");
    await wrapper.get("[data-test=source-channel-1]").trigger("click");
    await flushPromises();
    const callsBeforeOpen = playback.startPlay.mock.calls.length;

    await wrapper.get("[data-test=my-favorites]").trigger("click");
    await flushPromises();
    expect(favoriteDialog.opened).toBe(true);
    expect(favoriteDialog.channels).toEqual([expect.objectContaining({ channelId: "channel-1" })]);
    expect(wrapper.get("[data-test=playback-source-tree]").attributes("data-view")).toBeUndefined();
    expect(playback.startPlay).toHaveBeenCalledTimes(callsBeforeOpen);
    expect(wrapper.findAll(".slot-channel-name").map(node => node.text())).toEqual(["东门"]);
  });

  it("asks for a playback channel before opening the favorite group dialog", async () => {
    const wrapper = mount(MultiScreenPlayback);

    await wrapper.get("[data-test=my-favorites]").trigger("click");

    expect(message.info).toHaveBeenCalledWith("请先播放至少一路通道，再收藏当前播放通道");
  });

  it("shows a system message after saving a favorite group", async () => {
    const wrapper = mount(MultiScreenPlayback);

    await wrapper.get("[data-test=favorite-saved]").trigger("click");

    expect(message.success).toHaveBeenCalledWith("已将 1 个通道加入收藏组“重点设备”");
    expect(wrapper.find(".workspace-toast").exists()).toBe(false);
  });

  it("plays all channels from a favorite channel group", async () => {
    api.listChannels.mockResolvedValue({
      code: 0,
      data: { list: [{ id: 3, channelId: "channel-3", deviceId: "device-1", name: "后门", status: 1, audioEnabled: false }] }
    });
    const wrapper = mount(MultiScreenPlayback);

    await wrapper.get("[data-test=favorite-group-1]").trigger("click");
    await flushPromises();

    expect(api.listChannels).not.toHaveBeenCalled();
    expect(playback.startPlay).toHaveBeenCalledWith("device-1", "channel-3");
    expect(wrapper.findAll(".slot-channel-name").map(node => node.text())).toEqual(["后门"]);
    expect(message.success).toHaveBeenCalledWith("已播放收藏组“重点通道”的 1 路通道");
  });

  it.each([
    [1, "layout-1"],
    [4, "layout-4"],
    [6, "layout-6"],
    [8, "layout-8"],
    [9, "layout-9"],
    [16, "layout-16"]
  ])("switches to %i visible playback slots", async (count, layoutClass) => {
    const wrapper = mount(MultiScreenPlayback);

    await wrapper.get(`[data-test=layout-${count}]`).trigger("click");

    expect(wrapper.findAll("[data-test=screen-slot]")).toHaveLength(count);
    expect(wrapper.get("[aria-label=多屏播放格子]").classes()).toContain(layoutClass);
  });

  it("starts independent streams when two sources are assigned", async () => {
    const wrapper = mount(MultiScreenPlayback);
    await flushPromises();

    await wrapper.get("[data-test=source-channel-1]").trigger("click");
    await wrapper.get("[data-test=source-channel-2]").trigger("click");
    await flushPromises();

    expect(wrapper.findAll(".unplayed-cover")).toHaveLength(2);
    expect(playback.startPlay).toHaveBeenNthCalledWith(1, "device-1", "channel-1");
    expect(playback.startPlay).toHaveBeenNthCalledWith(2, "device-2", "channel-2");
    expect(wrapper.findAll(".slot-channel-name").map(node => node.text())).toEqual(["东门", "西门"]);
  });

  it("reports first frame and player error for the active slot lifecycle", async () => {
    playback.startPlay.mockResolvedValueOnce({
      code: 0,
      data: {
        lifecycleId: "life-multi-1",
        clientFeedbackToken: "feedback-multi-1",
        streamId: "stream-channel-1",
        ssrc: "ssrc-channel-1",
        app: "rtp",
        urls: { wsFlv: "ws://zlm/channel-1.live.flv" },
        wsflvUrl: "ws://zlm/channel-1.live.flv",
        httpFlvUrl: "",
        hlsUrl: "",
        expireAt: 0
      }
    });
    const wrapper = mount(MultiScreenPlayback);
    await wrapper.get("[data-test=source-channel-1]").trigger("click");
    await flushPromises();

    await wrapper.get("[data-test=mock-first-frame]").trigger("click");
    await wrapper.get("[data-test=mock-player-error]").trigger("click");

    expect(playback.reportPlaybackClientEvent).toHaveBeenNthCalledWith(1, "life-multi-1", "feedback-multi-1", {
      event: "first_frame",
      clientElapsedMs: 120
    });
    expect(playback.reportPlaybackClientEvent).toHaveBeenNthCalledWith(2, "life-multi-1", "feedback-multi-1", {
      event: "player_error",
      code: "player_timeout",
      clientElapsedMs: 240
    });
  });

  it("keeps an independent protocol snapshot for every new slot", async () => {
    playback.startPlay.mockImplementation(async (_deviceId: string, channelId: string) =>
      channelId === "channel-1"
        ? {
            code: 0,
            data: {
              streamId: "stream-rtc",
              ssrc: "1",
              app: "rtp",
              defaultProtocol: "webrtc",
              protocol: "webrtc",
              url: "http://zlm/index/api/webrtc?stream=one",
              zlmWebrtc: true,
              urls: { webrtc: "http://zlm/index/api/webrtc?stream=one" },
              wsflvUrl: "",
              httpFlvUrl: "",
              hlsUrl: "",
              expireAt: 0
            }
          }
        : {
            code: 0,
            data: {
              streamId: "stream-flv",
              ssrc: "2",
              app: "rtp",
              defaultProtocol: "ws-flv",
              protocol: "ws-flv",
              url: "ws://zlm/two.live.flv",
              zlmWebrtc: false,
              urls: { wsFlv: "ws://zlm/two.live.flv" },
              wsflvUrl: "",
              httpFlvUrl: "",
              hlsUrl: "",
              expireAt: 0
            }
          }
    );
    const wrapper = mount(MultiScreenPlayback);
    await wrapper.get("[data-test=source-channel-1]").trigger("click");
    await wrapper.get("[data-test=source-channel-2]").trigger("click");
    await flushPromises();

    const players = wrapper.findAll(".mock-play-window");
    expect(players[0].attributes("data-url")).toBe("webrtc://zlm/index/api/webrtc?stream=one");
    expect(players[0].attributes("data-zlm-webrtc")).toBe("true");
    expect(players[1].attributes("data-url")).toBe("ws://zlm/two.live.flv");
    expect(players[1].attributes("data-zlm-webrtc")).toBe("false");
  });

  it("shows the focused player's PTZ direction while movement is held", async () => {
    const wrapper = mount(MultiScreenPlayback);
    await wrapper.get("[data-test=source-channel-1]").trigger("click");
    await flushPromises();

    await wrapper.get("[data-test=ptz-up]").trigger("pointerdown");
    const indicator = wrapper.get("[data-test=ptz-direction-indicator]");
    expect(indicator.attributes("data-direction")).toBe("上");
    expect(indicator.attributes("aria-label")).toBe("云台正在向上移动");

    await wrapper.get("[data-test=ptz-up]").trigger("pointerup");
    expect(wrapper.find("[data-test=ptz-direction-indicator]").exists()).toBe(false);
  });

  it("removes one slot locally without stopping the shared channel stream", async () => {
    const wrapper = mount(MultiScreenPlayback);
    await flushPromises();
    await wrapper.get("[data-test=source-channel-1]").trigger("click");
    await flushPromises();

    await wrapper.get("[data-test=slot-remove-0]").trigger("click");
    expect(wrapper.findAll(".slot-channel-name").map(node => node.text())).toEqual([]);
    expect(playback.stopPlay).not.toHaveBeenCalled();
  });

  it("exposes a dedicated close action for each playing slot", async () => {
    const wrapper = mount(MultiScreenPlayback);
    await wrapper.get("[data-test=source-channel-1]").trigger("click");
    await flushPromises();

    const closeButton = wrapper.get("[data-test=slot-remove-0]");
    expect(closeButton.attributes("aria-label")).toBe("关闭当前播放");
    expect(closeButton.attributes("title")).toBe("关闭当前播放");
  });

  it("plays available online channels until the active layout is filled", async () => {
    const channels = Array.from({ length: 8 }, (_, index) => ({
      id: index + 11,
      channelId: `online-channel-${index + 1}`,
      deviceId: `online-device-${index + 1}`,
      name: `在线通道${index + 1}`,
      status: 1,
      audioEnabled: false
    }));
    api.listChannels.mockResolvedValue({ code: 0, data: { list: channels, total: channels.length, page: 1, pageSize: 200 } });
    const wrapper = mount(MultiScreenPlayback);

    await wrapper.get("[data-test=layout-6]").trigger("click");
    expect(wrapper.get("[data-test=play-all]").attributes("disabled")).toBeUndefined();
    await wrapper.get("[data-test=play-all]").trigger("click");
    await flushPromises();

    expect(api.listChannels).toHaveBeenCalledWith({ status: "online", page: 1, pageSize: 200 });
    expect(wrapper.findAll(".mock-play-window")).toHaveLength(6);
    expect(wrapper.findAll(".unplayed-cover")).toHaveLength(0);
    expect(wrapper.findAll(".slot-channel-name").map(node => node.text())).toEqual([
      "在线通道1",
      "在线通道2",
      "在线通道3",
      "在线通道4",
      "在线通道5",
      "在线通道6"
    ]);
    expect(message.error).not.toHaveBeenCalled();
  });

  it("leaves remaining windows covered when online channels are insufficient", async () => {
    const channels = Array.from({ length: 2 }, (_, index) => ({
      id: index + 31,
      channelId: `limited-channel-${index + 1}`,
      deviceId: `limited-device-${index + 1}`,
      name: `有限通道${index + 1}`,
      status: 1,
      audioEnabled: false
    }));
    api.listChannels.mockResolvedValue({ code: 0, data: { list: channels, total: channels.length, page: 1, pageSize: 200 } });
    const wrapper = mount(MultiScreenPlayback);

    await wrapper.get("[data-test=play-all]").trigger("click");
    await flushPromises();

    expect(wrapper.findAll(".mock-play-window")).toHaveLength(2);
    expect(wrapper.findAll(".unplayed-cover")).toHaveLength(2);
  });

  it("stops all players by clearing every visible channel back to covers", async () => {
    const channels = Array.from({ length: 3 }, (_, index) => ({
      id: index + 21,
      channelId: `stop-channel-${index + 1}`,
      deviceId: `stop-device-${index + 1}`,
      name: `停止通道${index + 1}`,
      status: 1,
      audioEnabled: false
    }));
    api.listChannels.mockResolvedValue({ code: 0, data: { list: channels, total: channels.length, page: 1, pageSize: 200 } });
    const wrapper = mount(MultiScreenPlayback);
    await wrapper.get("[data-test=play-all]").trigger("click");
    await flushPromises();

    expect(wrapper.findAll(".mock-play-window")).toHaveLength(3);
    await wrapper.get("[data-test=stop-all]").trigger("click");
    expect(wrapper.findAll(".mock-play-window")).toHaveLength(0);
    expect(wrapper.findAll(".unplayed-cover")).toHaveLength(4);
    expect(wrapper.findAll(".slot-channel-name")).toHaveLength(0);
    expect(playback.stopPlay).not.toHaveBeenCalled();
  });

  it("polls channel groups by the active layout and stops polling with stop all", async () => {
    vi.useFakeTimers();
    const channels = Array.from({ length: 5 }, (_, index) => ({
      id: index + 11,
      channelId: `poll-channel-${index + 1}`,
      deviceId: `poll-device-${index + 1}`,
      name: `轮询通道${index + 1}`,
      status: 1,
      audioEnabled: false
    }));
    api.listChannels.mockResolvedValue({ code: 0, data: { list: channels, total: channels.length, page: 1, pageSize: 200 } });

    try {
      const wrapper = mount(MultiScreenPlayback);
      await wrapper.get("[data-test=polling-settings]").trigger("click");
      await wrapper.get("[data-test=polling-enabled]").setValue(true);
      await wrapper.get("[data-test=polling-interval]").setValue("5");
      await wrapper.get("[data-test=save-polling]").trigger("click");
      await flushPromises();

      expect(api.listChannels).toHaveBeenCalledWith({ status: "online", page: 1, pageSize: 200 });
      expect(wrapper.findAll(".slot-channel-name").map(node => node.text())).toEqual([
        "轮询通道1",
        "轮询通道2",
        "轮询通道3",
        "轮询通道4"
      ]);
      expect(wrapper.get("[data-test=polling-settings]").classes()).toContain("active");
      expect(wrapper.get("[data-test=polling-countdown]").attributes("data-remaining-seconds")).toBe("5");
      expect(wrapper.get("[data-test=polling-countdown]").attributes("aria-label")).toBe("距离下一轮轮询还有 5 秒");

      await vi.advanceTimersByTimeAsync(1000);
      expect(wrapper.get("[data-test=polling-countdown]").attributes("data-remaining-seconds")).toBe("4");

      await vi.advanceTimersByTimeAsync(4000);
      await flushPromises();
      expect(wrapper.findAll(".slot-channel-name").map(node => node.text())).toEqual([
        "轮询通道5",
        "轮询通道1",
        "轮询通道2",
        "轮询通道3"
      ]);
      expect(wrapper.get("[data-test=polling-countdown]").attributes("data-remaining-seconds")).toBe("5");

      await wrapper.get("[data-test=stop-all]").trigger("click");
      const callsAfterStop = playback.startPlay.mock.calls.length;
      await vi.advanceTimersByTimeAsync(5000);
      await flushPromises();
      expect(playback.startPlay).toHaveBeenCalledTimes(callsAfterStop);
      expect(wrapper.findAll(".unplayed-cover")).toHaveLength(4);
      expect(wrapper.get("[data-test=polling-settings]").classes()).not.toContain("active");
      expect(wrapper.find("[data-test=polling-countdown]").exists()).toBe(false);
    } finally {
      vi.useRealTimers();
    }
  });

  it("immediately replaces a failed polling channel without waiting for the interval", async () => {
    const channels = Array.from({ length: 5 }, (_, index) => ({
      id: index + 31,
      channelId: `fallback-channel-${index + 1}`,
      deviceId: `fallback-device-${index + 1}`,
      name: `补位通道${index + 1}`,
      status: 1,
      audioEnabled: false
    }));
    api.listChannels.mockResolvedValue({ code: 0, data: { list: channels, total: channels.length, page: 1, pageSize: 200 } });
    playback.startPlay.mockImplementation(async (_deviceId: string, channelId: string) =>
      channelId === "fallback-channel-1"
        ? { code: 500, message: "点播失败" }
        : {
            code: 0,
            data: {
              streamId: `stream-${channelId}`,
              ssrc: `ssrc-${channelId}`,
              app: "rtp",
              urls: { wsFlv: `ws://zlm/${channelId}.live.flv` },
              wsflvUrl: `ws://zlm/${channelId}.live.flv`,
              httpFlvUrl: "",
              hlsUrl: "",
              expireAt: 0
            }
          }
    );

    const wrapper = mount(MultiScreenPlayback);
    await wrapper.get("[data-test=polling-settings]").trigger("click");
    await wrapper.get("[data-test=polling-enabled]").setValue(true);
    await wrapper.get("[data-test=polling-interval]").setValue("30");
    await wrapper.get("[data-test=save-polling]").trigger("click");
    await flushPromises();

    expect(playback.startPlay).toHaveBeenCalledTimes(5);
    expect(playback.startPlay).toHaveBeenNthCalledWith(1, "fallback-device-1", "fallback-channel-1", { silent: true });
    expect(message.warning).toHaveBeenCalledWith("“补位通道1”点播失败，已跳过该通道，继续点播下一个通道");
    expect(message.error).not.toHaveBeenCalled();
    expect(wrapper.findAll(".slot-channel-name").map(node => node.text())).toEqual([
      "补位通道5",
      "补位通道2",
      "补位通道3",
      "补位通道4"
    ]);
    expect(wrapper.findAll(".mock-play-window")).toHaveLength(4);
  });

  it("stops polling from the active toolbar button without opening the settings dialog", async () => {
    vi.useFakeTimers();
    const channels = Array.from({ length: 5 }, (_, index) => ({
      id: index + 61,
      channelId: `toggle-channel-${index + 1}`,
      deviceId: `toggle-device-${index + 1}`,
      name: `切换通道${index + 1}`,
      status: 1,
      audioEnabled: false
    }));
    api.listChannels.mockResolvedValue({ code: 0, data: { list: channels, total: channels.length, page: 1, pageSize: 200 } });

    try {
      const wrapper = mount(MultiScreenPlayback);
      await wrapper.get("[data-test=polling-settings]").trigger("click");
      await wrapper.get("[data-test=polling-enabled]").setValue(true);
      await wrapper.get("[data-test=polling-interval]").setValue("5");
      await wrapper.get("[data-test=save-polling]").trigger("click");
      await flushPromises();
      const callsBeforeStop = playback.startPlay.mock.calls.length;

      await wrapper.get("[data-test=polling-settings]").trigger("click");
      await flushPromises();

      expect(wrapper.find(".polling-settings").exists()).toBe(false);
      expect(wrapper.get("[data-test=polling-settings]").classes()).not.toContain("active");
      expect(wrapper.find("[data-test=polling-countdown]").exists()).toBe(false);
      expect(wrapper.findAll(".slot-channel-name").map(node => node.text())).toEqual([
        "切换通道1",
        "切换通道2",
        "切换通道3",
        "切换通道4"
      ]);
      expect(message.info).toHaveBeenCalledWith("轮询已停止");

      await vi.advanceTimersByTimeAsync(5000);
      await flushPromises();
      expect(playback.startPlay).toHaveBeenCalledTimes(callsBeforeStop);
    } finally {
      vi.useRealTimers();
    }
  });

  it("tries each polling channel at most once per cycle when all playback requests fail", async () => {
    vi.useFakeTimers();
    const channels = Array.from({ length: 5 }, (_, index) => ({
      id: index + 41,
      channelId: `failed-channel-${index + 1}`,
      deviceId: `failed-device-${index + 1}`,
      name: `失败通道${index + 1}`,
      status: 1,
      audioEnabled: false
    }));
    api.listChannels.mockResolvedValue({ code: 0, data: { list: channels, total: channels.length, page: 1, pageSize: 200 } });
    playback.startPlay.mockResolvedValue({ code: 500, message: "点播失败" });

    try {
      const wrapper = mount(MultiScreenPlayback);
      await wrapper.get("[data-test=polling-settings]").trigger("click");
      await wrapper.get("[data-test=polling-enabled]").setValue(true);
      await wrapper.get("[data-test=polling-interval]").setValue("30");
      await wrapper.get("[data-test=save-polling]").trigger("click");
      await flushPromises();

      expect(playback.startPlay).toHaveBeenCalledTimes(5);
      await vi.advanceTimersByTimeAsync(29_999);
      expect(playback.startPlay).toHaveBeenCalledTimes(5);

      await vi.advanceTimersByTimeAsync(1);
      await flushPromises();
      expect(playback.startPlay).toHaveBeenCalledTimes(10);
    } finally {
      vi.useRealTimers();
    }
  });

  it("does not retry another polling channel after stop all interrupts an in-flight cycle", async () => {
    const channels = Array.from({ length: 5 }, (_, index) => ({
      id: index + 51,
      channelId: `interrupt-channel-${index + 1}`,
      deviceId: `interrupt-device-${index + 1}`,
      name: `中断通道${index + 1}`,
      status: 1,
      audioEnabled: false
    }));
    const resolvePlaybacks: Array<(value: { code: number; message: string }) => void> = [];
    api.listChannels.mockResolvedValue({ code: 0, data: { list: channels, total: channels.length, page: 1, pageSize: 200 } });
    playback.startPlay.mockImplementation(
      () =>
        new Promise(resolve => {
          resolvePlaybacks.push(resolve);
        })
    );

    const wrapper = mount(MultiScreenPlayback);
    await wrapper.get("[data-test=polling-settings]").trigger("click");
    await wrapper.get("[data-test=polling-enabled]").setValue(true);
    await wrapper.get("[data-test=save-polling]").trigger("click");
    await flushPromises();
    expect(playback.startPlay).toHaveBeenCalledTimes(4);
    expect(wrapper.find("[data-test=polling-countdown]").exists()).toBe(false);
    expect(wrapper.get("[data-test=polling-settings]").attributes("aria-label")).toBe("停止轮询");
    expect(wrapper.find("[data-test=polling-starting]").exists()).toBe(true);

    await wrapper.get("[data-test=stop-all]").trigger("click");
    resolvePlaybacks.forEach(resolve => resolve({ code: 500, message: "点播失败" }));
    await flushPromises();

    expect(playback.startPlay).toHaveBeenCalledTimes(4);
    expect(wrapper.findAll(".unplayed-cover")).toHaveLength(4);
  });

  it("provides fullscreen and polling controls", async () => {
    const requestFullscreen = vi.fn().mockResolvedValue(undefined);
    Object.defineProperty(HTMLElement.prototype, "requestFullscreen", {
      configurable: true,
      value: requestFullscreen
    });
    const wrapper = mount(MultiScreenPlayback);

    await wrapper.get("[data-test=fullscreen]").trigger("click");
    expect(requestFullscreen).toHaveBeenCalledTimes(1);
    expect(wrapper.find("[data-test=polling-settings]").exists()).toBe(true);
    expect(wrapper.find(".polling-settings").exists()).toBe(false);

    await wrapper.get("[data-test=polling-settings]").trigger("click");
    expect(wrapper.find(".polling-settings").exists()).toBe(true);
    const interval = wrapper.get<HTMLInputElement>("[data-test=polling-interval]");
    expect(interval.element.value).toBe("30");

    await interval.setValue("45");
    await wrapper.get("[data-test=save-polling]").trigger("click");
    expect(wrapper.find(".polling-settings").exists()).toBe(false);
    expect(message.success).toHaveBeenCalledWith("轮询设置已保存，间隔 45 秒");

    delete (HTMLElement.prototype as Partial<HTMLElement>).requestFullscreen;
  });

  it("shows the stream tab only when the account can reach the ingress workspace", async () => {
    routeStore.routeList = [];
    const wrapper = mount(MultiScreenPlayback);
    await flushPromises();
    expect(wrapper.get("[data-test=playback-source-tree]").attributes("data-show-streams")).toBe("false");
    wrapper.unmount();

    routeStore.routeList = [{ path: "/media/ingress" }];
    const allowed = mount(MultiScreenPlayback);
    await flushPromises();
    expect(allowed.get("[data-test=playback-source-tree]").attributes("data-show-streams")).toBe("true");
    allowed.unmount();
  });

  it("plays an online push stream straight from its playback urls", async () => {
    const wrapper = mount(MultiScreenPlayback);
    await flushPromises();

    await wrapper.get("[data-test=ingress-push-online]").trigger("click");
    await flushPromises();

    // 推拉流不走点播：没有 startPlay，也没有会话结果
    expect(playback.startPlay).not.toHaveBeenCalled();
    expect(pullProxyApi.startPullProxyStream).not.toHaveBeenCalled();
    expect(wrapper.get(".mock-play-window").attributes("data-url")).toBe("ws://zlm/live/obs.live.flv");
    expect(wrapper.get("[data-test=screen-slot]").text()).toContain("OBS 推流");
    // 控制台只认国标通道，流格子不给入口
    expect(wrapper.find("[data-test=slot-console-0]").exists()).toBe(false);
    wrapper.unmount();
  });

  it("explains why an offline push stream cannot be played instead of waiting for a first frame", async () => {
    const wrapper = mount(MultiScreenPlayback);
    await flushPromises();

    await wrapper.get("[data-test=ingress-push-offline]").trigger("click");
    await flushPromises();

    expect(wrapper.find(".mock-play-window").exists()).toBe(false);
    expect(wrapper.get("[data-test=screen-slot]").text()).toContain("对方还没有推流");
    expect(pullProxyApi.startPullProxyStream).not.toHaveBeenCalled();
    wrapper.unmount();
  });

  it("starts a pull proxy that is not running before playing it", async () => {
    const wrapper = mount(MultiScreenPlayback);
    await flushPromises();

    await wrapper.get("[data-test=ingress-pull-stopped]").trigger("click");
    await flushPromises();

    expect(pullProxyApi.startPullProxyStream).toHaveBeenCalledWith(12);
    expect(wrapper.get(".mock-play-window").attributes("data-url")).toBe("ws://zlm/pull/warehouse.live.flv");
    wrapper.unmount();
  });

  it("fills the wall with online streams while the streams tab is active", async () => {
    const wrapper = mount(MultiScreenPlayback);
    await flushPromises();

    await wrapper.get("[data-test=tree-enter-streams]").trigger("click");
    await wrapper.get("[data-test=play-all]").trigger("click");
    await flushPromises();

    // ⛔ 站在推拉流页签上，用户要铺的是流：不该去拉国标通道列表、也不该发点播
    expect(api.listChannels).not.toHaveBeenCalled();
    expect(playback.startPlay).not.toHaveBeenCalled();
    expect(wrapper.findAll("[data-test=screen-slot]")[0].text()).toContain("大门拉流");
    expect(wrapper.findAll("[data-test=screen-slot]")[1].text()).toContain("OBS 推流");

    // 回到目录页签，语义立刻变回国标通道
    await wrapper.get("[data-test=tree-leave-streams]").trigger("click");
    api.listChannels.mockResolvedValue({
      code: 0,
      data: {
        list: [{ id: 11, channelId: "channel-1", deviceId: "device-1", name: "东门", status: 1, audioEnabled: false }],
        total: 1,
        page: 1,
        pageSize: 200
      }
    });
    await wrapper.get("[data-test=play-all]").trigger("click");
    await flushPromises();
    expect(api.listChannels).toHaveBeenCalled();
    expect(wrapper.findAll("[data-test=screen-slot]")[0].text()).toContain("东门");
    wrapper.unmount();
  });

  it("pulls an offline pull proxy up when playing all streams", async () => {
    const wrapper = mount(MultiScreenPlayback);
    await flushPromises();

    await wrapper.get("[data-test=tree-enter-streams]").trigger("click");
    await wrapper.get("[data-test=play-all]").trigger("click");
    await flushPromises();

    // ⛔ 离线只是「没在拉」，不是「拉不了」：播放全部要现场拉起，不能直接跳过
    expect(pullProxyApi.startPullProxyStream).toHaveBeenCalledWith(13);
    wrapper.unmount();
  });

  it("plays a running pull proxy without rebuilding it", async () => {
    const wrapper = mount(MultiScreenPlayback);
    await flushPromises();

    await wrapper.get("[data-test=ingress-pull-online]").trigger("click");
    await flushPromises();

    // ⛔ start 会重建代理、把正在看的人全部踢掉，已经在跑就只能直接用地址
    expect(pullProxyApi.startPullProxyStream).not.toHaveBeenCalled();
    expect(wrapper.get(".mock-play-window").attributes("data-url")).toBe("ws://zlm/pull/gate.live.flv");
    wrapper.unmount();
  });

  it("refuses to play a disabled pull proxy", async () => {
    const wrapper = mount(MultiScreenPlayback);
    await flushPromises();

    await wrapper.get("[data-test=ingress-pull-disabled]").trigger("click");
    await flushPromises();

    expect(pullProxyApi.startPullProxyStream).not.toHaveBeenCalled();
    expect(wrapper.get("[data-test=screen-slot]").text()).toContain("代理已停用");
    wrapper.unmount();
  });

  it("mixes a device channel and a stream on the same wall without duplicating streams", async () => {
    const wrapper = mount(MultiScreenPlayback);
    await flushPromises();

    await wrapper.get("[data-test=source-channel-1]").trigger("click");
    await flushPromises();
    await wrapper.get("[data-test=ingress-pull-online]").trigger("click");
    await flushPromises();

    const slots = wrapper.findAll("[data-test=screen-slot]");
    expect(slots[0].text()).toContain("东门");
    expect(slots[1].text()).toContain("大门拉流");
    // 通道走点播、流走现成地址，两条路径互不影响
    expect(playback.startPlay).toHaveBeenCalledTimes(1);
    expect(wrapper.findAll(".mock-play-window")).toHaveLength(2);

    // 同一路流再点一次不能占第二格
    await wrapper.get("[data-test=ingress-pull-online]").trigger("click");
    await flushPromises();
    expect(message.warning).toHaveBeenCalledWith("大门拉流 已在分屏中");
    expect(wrapper.findAll(".mock-play-window")).toHaveLength(2);
    // 已上屏的流要告知列表置灰
    expect(wrapper.get("[data-test=ingress-source-list]").attributes("data-used")).toContain("7:pull:gate");
    wrapper.unmount();
  });

  it("forwards the tree refresh button to the stream list when the stream tab is active", async () => {
    const wrapper = mount(MultiScreenPlayback);
    await flushPromises();

    await wrapper.get("[data-test=tree-refresh-streams]").trigger("click");
    expect(ingressList.refreshed).toBe(1);
    wrapper.unmount();
  });
});
