import { flushPromises, mount } from "@vue/test-utils";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import ChannelSourceTree from "./ChannelSourceTree.vue";

const api = vi.hoisted(() => ({
  listDevices: vi.fn(),
  listChannels: vi.fn(),
  listDirectoryTree: vi.fn()
}));
const favoritesApi = vi.hoisted(() => ({
  listChannelFavoriteGroups: vi.fn(),
  createChannelFavoriteGroup: vi.fn(),
  appendChannelFavoriteGroup: vi.fn(),
  removeChannelFavoriteItem: vi.fn(),
  deleteChannelFavoriteGroup: vi.fn()
}));
const account = vi.hoisted(() => ({ permissions: ["*:*:*"] as string[] }));

vi.mock("../../device-mgmt/api", () => api);
vi.mock("@/api/gb28181", () => favoritesApi);
vi.mock("@/store/modules/user", () => ({ useUserStoreHook: () => ({ account }) }));

const device = (id: number, deviceId: string, name: string) => ({
  id,
  deviceId,
  name,
  alias: "",
  status: 1,
  channelCount: 1,
  channelOnlineCount: 1,
  onlineRate: 1,
  transport: "UDP",
  manufacturer: "",
  model: "",
  firmware: "",
  ip: "",
  port: 5060,
  online: true,
  createdAt: "",
  updatedAt: ""
});

const channel = {
  id: 11,
  channelId: "channel-11",
  deviceId: "device-1",
  name: "东门",
  alias: "",
  status: 1,
  audioEnabled: false
};

function mountTree(extraProps: Record<string, unknown> = {}, slots: Record<string, string> = {}) {
  return mount(ChannelSourceTree, {
    props: { usedChannelIds: [], view: "devices", ...extraProps },
    slots,
    global: {
      stubs: {
        "a-spin": { template: "<div><slot /></div>" },
        "a-pagination": {
          props: ["disabled"],
          emits: ["change"],
          template: "<button data-test='device-pagination' :disabled='disabled' @click='$emit(\"change\", 2)'>下一页</button>"
        },
        "a-select": {
          props: ["modelValue"],
          emits: ["update:modelValue", "change"],
          template:
            "<select :value='modelValue' @change='$emit(\"update:modelValue\", $event.target.value); $emit(\"change\", $event.target.value)'><option value=''></option><slot /></select>"
        },
        "a-option": {
          props: ["value"],
          template: "<option :value='value'><slot /></option>"
        },
        "a-popconfirm": {
          emits: ["ok", "cancel"],
          template: "<div class='popconfirm-stub'><slot /></div>"
        }
      }
    }
  });
}

describe("ChannelSourceTree", () => {
  beforeEach(() => {
    account.permissions = ["*:*:*"];
    const storage = new Map<string, string>();
    Object.defineProperty(window, "localStorage", {
      configurable: true,
      value: {
        getItem: (key: string) => storage.get(key) ?? null,
        setItem: (key: string, value: string) => storage.set(key, value),
        clear: () => storage.clear()
      }
    });
    api.listDevices.mockReset();
    api.listChannels.mockReset();
    api.listDirectoryTree.mockReset();
    favoritesApi.listChannelFavoriteGroups.mockReset();
    favoritesApi.createChannelFavoriteGroup.mockReset();
    favoritesApi.appendChannelFavoriteGroup.mockReset();
    favoritesApi.removeChannelFavoriteItem.mockReset();
    favoritesApi.deleteChannelFavoriteGroup.mockReset();
    api.listDevices.mockImplementation(async (params: { page?: number }) => {
      const id = params.page === 2 ? 2 : 1;
      const name = id === 1 ? "一号设备" : "二号设备";
      const item = { ...device(id, `device-${id}`, name), deviceType: id === 2 ? "platform" : "ipc" };
      return { code: 0, data: { list: [item], total: 120, onlineTotal: 1, offlineTotal: 119 } };
    });
    api.listChannels.mockResolvedValue({ code: 0, data: { list: [channel] } });
    api.listDirectoryTree.mockResolvedValue({
      code: 0,
      data: {
        list: [{ key: "national:area:370000", name: "山东省", type: "area", count: 1, onlineCount: 1, depth: 0, children: [] }]
      }
    });
    favoritesApi.listChannelFavoriteGroups.mockResolvedValue({ code: 0, data: { list: [] } });
  });

  afterEach(() => {
    vi.useRealTimers();
  });

  it("defaults to administrative and restores the department preference", async () => {
    const options = { global: { stubs: { "a-spin": { template: "<div><slot /></div>" } } } };
    const wrapper = mount(ChannelSourceTree, options);
    await flushPromises();
    expect(wrapper.get("[data-test=source-view-administrative]").attributes("aria-selected")).toBe("true");
    await wrapper.get("[data-test=source-view-department]").trigger("click");
    await flushPromises();
    wrapper.unmount();
    const restored = mount(ChannelSourceTree, options);
    await flushPromises();
    expect(restored.get("[data-test=source-view-department]").attributes("aria-selected")).toBe("true");
    restored.unmount();
  });

  it("shows source views and nests channels below an expanded device", async () => {
    const wrapper = mountTree();
    await flushPromises();

    expect(wrapper.findAll("[role=tab]").map(node => node.text())).toEqual([
      "设备树",
      "行政区划",
      "部门目录",
      "业务分组",
      "我的收藏"
    ]);
    // 页签不再横向滚动（窄栏里滚成两个 + 箭头最难看，见 2026-11-21 改版），
    // 五个视图全量渲染在等分网格里，容器再窄也只换行、不隐藏。
    expect(wrapper.findAll(".tree-views [role=tab]")).toHaveLength(5);
    expect(wrapper.find(".tree-view-scroll").exists()).toBe(false);
    expect(wrapper.find("[data-test=source-view-devices] .lucide-cctv").exists()).toBe(true);
    expect(wrapper.find("[data-test=source-view-administrative] .lucide-map-pin").exists()).toBe(true);
    expect(wrapper.find("[data-test=source-view-department] .lucide-folder").exists()).toBe(true);
    expect(wrapper.find("[data-test=source-view-favorites] .lucide-star").exists()).toBe(true);
    // 头部与「设备列表」页的 .directory-head 同构：有标题；设备总数只出现在底部条，
    // 头部不许重复（下面 device-total 的断言就是守这个）。
    expect(wrapper.get(".tree-title").text()).toBe("设备目录");
    expect(wrapper.find(".tree-head .lucide-router").exists()).toBe(false);
    expect(wrapper.find(".tree-head .device-total").exists()).toBe(false);
    expect(wrapper.get(".tree-pagination .device-total").text()).toBe("共 120 台");
    expect(wrapper.get(".tree-head .tree-summary .online").element.parentElement?.textContent?.trim()).toBe("在线 1");
    expect(wrapper.get(".tree-head .tree-summary .offline").element.parentElement?.textContent?.trim()).toBe("离线 119");
    expect(wrapper.get("[data-test=device-filter-toggle]").attributes("aria-expanded")).toBe("false");
    // 搜索框常显（与设备列表页的「搜索目录」同构），筛选面板只负责设备状态
    expect(wrapper.find("[data-test=device-search]").exists()).toBe(true);
    expect(wrapper.find("[data-test=device-status-online]").exists()).toBe(false);
    await wrapper.get("[data-test=device-filter-toggle]").trigger("click");
    expect(wrapper.get("[data-test=device-filter-toggle]").attributes("aria-expanded")).toBe("true");
    expect(wrapper.find("[data-test=device-status-online]").exists()).toBe(true);
    expect(wrapper.text()).toContain("一号设备");
    expect(wrapper.get('[data-node-key="root:device:1"] .tree-node svg').classes()).toContain("lucide-cctv");
    expect(wrapper.get('[data-node-key="root:device:1"] .node-status-dot').classes()).toContain("online");
    expect(wrapper.get('[data-node-key="root:device:1"] .node-status-dot').attributes("title")).toBe("在线");
    expect(wrapper.find('[data-node-key="root:device:1"] .node-status').exists()).toBe(false);
    await wrapper.get('[data-node-key="root:device:1"] .twist-button').trigger("click");
    await flushPromises();

    expect(api.listChannels).toHaveBeenCalledWith(expect.objectContaining({ deviceId: "device-1" }));
    expect(wrapper.text()).toContain("东门");
    expect(wrapper.get('[data-node-key="root:device:1:channel:11"] .tree-node svg').classes()).toContain("lucide-camera");
    await wrapper.get('[data-node-key="root:device:1:channel:11"] .tree-node').trigger("click");
    expect(wrapper.emitted("select")?.[0]?.[0]).toMatchObject({ id: 11, name: "东门" });
  });

  // 设备录像页要能点离线通道（设备断电重启后历史录像往往还查得到），
  // 多屏播放不能（离线开不了实时流）。默认行为必须保持「点不动」。
  it("keeps offline channels unselectable unless the host page opts in", async () => {
    api.listChannels.mockResolvedValue({ code: 0, data: { list: [{ ...channel, status: 0 }] } });

    const strict = mountTree();
    await flushPromises();
    await strict.get('[data-node-key="root:device:1"] .twist-button').trigger("click");
    await flushPromises();
    await strict.get('[data-node-key="root:device:1:channel:11"] .tree-node').trigger("click");
    expect(strict.emitted("select")).toBeUndefined();
    strict.unmount();

    const lenient = mountTree({ allowOfflineSelect: true });
    await flushPromises();
    await lenient.get('[data-node-key="root:device:1"] .twist-button').trigger("click");
    await flushPromises();
    await lenient.get('[data-node-key="root:device:1:channel:11"] .tree-node').trigger("click");
    expect(lenient.emitted("select")?.[0]?.[0]).toMatchObject({ id: 11, name: "东门" });
    lenient.unmount();
  });

  // 从通道列表带着通道进来：树得自己展开到那一路，否则「选中」的是一个看不见的行。
  it("reveals the channel handed in by the host page", async () => {
    const wrapper = mountTree({ revealChannel: { channelId: 11, deviceCode: "device-1" }, selectedChannelId: 11 });
    await flushPromises();

    // 设备没展开过 ⇒ 通道行还不存在，必须先按国标编码找到设备、再把它的通道拉回来
    expect(api.listChannels).toHaveBeenCalledWith(expect.objectContaining({ deviceId: "device-1" }));
    expect(wrapper.get('[data-node-key="root:device:1"]').attributes("aria-expanded")).toBe("true");
    expect(wrapper.get('[data-node-key="root:device:1:channel:11"]').classes()).toContain("selected");
    // 只展开 + 高亮，不能再 emit 一次 select：宿主页面已经选中它了，重复触发会重查录像
    expect(wrapper.emitted("select")).toBeUndefined();
  });

  // ⛔ 设备通道要等一次网络请求，而 10 秒一次的静默刷新会在这期间把整棵树重建
  //    （所有节点对象换成新的）。旧实现把 `expanded` 写在被换掉的旧对象上，
  //    现象就是「带着通道进来，只展开到省/市，设备节点仍然是折叠的」。
  it("keeps the reveal when the tree is rebuilt while the device channels are loading", async () => {
    let finishFirstLoad: (value: unknown) => void = () => undefined;
    let firstLoad = true;
    const payload = { code: 0, data: { list: [channel] } };
    api.listChannels.mockImplementation(() => {
      if (!firstLoad) return Promise.resolve(payload);
      firstLoad = false;
      return new Promise(resolve => {
        finishFirstLoad = resolve;
      });
    });

    const wrapper = mountTree({ revealChannel: { channelId: 11, deviceCode: "device-1" }, selectedChannelId: 11 });
    await flushPromises();

    // 通道还在路上时用户（或定时器）触发一次整树刷新
    await wrapper.get("button.tree-refresh").trigger("click");
    await flushPromises();
    finishFirstLoad(payload);
    await flushPromises();

    expect(wrapper.get('[data-node-key="root:device:1"]').attributes("aria-expanded")).toBe("true");
    expect(wrapper.get('[data-node-key="root:device:1:channel:11"]').classes()).toContain("selected");
    wrapper.unmount();
  });

  it("does not load persistent favorites for a guest, only greys the entry", async () => {
    account.permissions = ["gb28181:device:view", "gb28181:play:start"];
    const wrapper = mountTree();
    await flushPromises();

    expect(wrapper.find("[data-test=source-view-favorites]").exists()).toBe(false);
    expect(favoritesApi.listChannelFavoriteGroups).not.toHaveBeenCalled();
    // ⭐ 权限改造（2026-10-11）：收藏入口不再从模板里消失，改为 `:disabled="!canManageFavorites"`
    //    （访客默认不展开设备，DOM 里不一定有行，所以这里钉模板契约而不是 DOM）。
    const source = readFileSync(
      resolve(process.cwd(), "src/views/gb28181/components/channel-tree/ChannelSourceTree.vue"),
      "utf8"
    );
    expect(source).toContain(':disabled="!canManageFavorites"');
    expect(wrapper.find(".favorite-dialog-backdrop").exists()).toBe(false);
    wrapper.unmount();
  });

  it("keeps the selected source view visually and semantically distinct", async () => {
    const wrapper = mountTree();
    await flushPromises();

    const devicesTab = wrapper.get("[data-test=source-view-devices]");
    const nationalTab = wrapper.get("[data-test=source-view-administrative]");
    expect(devicesTab.classes()).toContain("active");
    expect(devicesTab.attributes("aria-selected")).toBe("true");
    expect(nationalTab.classes()).not.toContain("active");
    expect(nationalTab.attributes("aria-selected")).toBe("false");

    await nationalTab.trigger("click");
    await flushPromises();

    expect(devicesTab.classes()).not.toContain("active");
    expect(devicesTab.attributes("aria-selected")).toBe("false");
    expect(nationalTab.classes()).toContain("active");
    expect(nationalTab.attributes("aria-selected")).toBe("true");
  });

  it("opens a group dialog when favoriting a channel and shows the group in my favorites", async () => {
    favoritesApi.createChannelFavoriteGroup.mockResolvedValue({
      code: 0,
      data: {
        id: 1,
        name: "园区重点设备",
        items: [{ id: 1, deviceCode: "device-1", channelCode: "channel-11", channel: { ...channel } }],
        availableCount: 1,
        unavailableCount: 0
      }
    });
    favoritesApi.listChannelFavoriteGroups.mockResolvedValueOnce({ code: 0, data: { list: [] } }).mockResolvedValue({
      code: 0,
      data: {
        list: [
          {
            id: 1,
            name: "园区重点设备",
            items: [{ id: 1, deviceCode: "device-1", channelCode: "channel-11", channel: { ...channel } }],
            availableCount: 1,
            unavailableCount: 0
          }
        ]
      }
    });
    const wrapper = mountTree();
    await flushPromises();

    await wrapper.get('[data-node-key="root:device:1"] .twist-button').trigger("click");
    await flushPromises();
    await wrapper.get('[data-node-key="root:device:1:channel:11"] .favorite-toggle').trigger("click");
    expect(wrapper.find("[data-test=favorite-group-name]").exists()).toBe(true);
    await wrapper.get("[data-test=favorite-group-name]").setValue("园区重点设备");
    await wrapper.get("[data-test=save-favorite-group]").trigger("click");
    expect(favoritesApi.createChannelFavoriteGroup).toHaveBeenCalledWith("园区重点设备", [
      { deviceCode: "device-1", channelCode: "channel-11" }
    ]);

    await wrapper.get("[data-test=source-view-favorites]").trigger("click");
    await flushPromises();
    expect(wrapper.text()).toContain("园区重点设备");
    expect(wrapper.get('[data-node-key^="favorites:group:"] .node-status').text()).toBe("1 个通道");
    await wrapper.get('[data-node-key^="favorites:group:"] .twist-button').trigger("click");
    expect(wrapper.text()).toContain("东门");
  });

  it("keeps the existing-group tab enabled when there are no groups", async () => {
    const wrapper = mountTree();
    await flushPromises();
    await wrapper.get('[data-node-key="root:device:1"] .twist-button').trigger("click");
    await flushPromises();
    await wrapper.get('[data-node-key="root:device:1:channel:11"] .favorite-toggle').trigger("click");

    const existingTab = wrapper.get('.favorite-dialog [role="tab"]');
    expect(existingTab.attributes("disabled")).toBeUndefined();
    await existingTab.trigger("click");
    expect(existingTab.attributes("aria-selected")).toBe("true");
    expect(wrapper.text()).toContain("暂无已有组，请切换到“新建组”");
  });

  it("appends a channel to a selected existing group", async () => {
    favoritesApi.listChannelFavoriteGroups.mockResolvedValue({
      code: 0,
      data: {
        list: [
          {
            id: 1,
            name: "园区重点设备",
            items: [
              {
                id: 12,
                deviceCode: "device-1",
                channelCode: "channel-12",
                channel: { ...channel, id: 12, channelId: "channel-12", name: "西门" }
              }
            ],
            availableCount: 1,
            unavailableCount: 0
          }
        ]
      }
    });
    favoritesApi.appendChannelFavoriteGroup.mockResolvedValue({
      code: 0,
      data: { requestedCount: 1, addedCount: 1, skippedCount: 0 }
    });
    const wrapper = mountTree();
    await flushPromises();

    await wrapper.get('[data-node-key="root:device:1"] .twist-button').trigger("click");
    await flushPromises();
    await wrapper.get('[data-node-key="root:device:1:channel:11"] .favorite-toggle').trigger("click");
    expect((wrapper.get("[data-test=favorite-group-select]").element as HTMLSelectElement).value).toBe("");
    await wrapper.get("[data-test=favorite-group-select]").setValue("1");
    await wrapper.get("[data-test=save-favorite-group]").trigger("click");
    await flushPromises();

    expect(favoritesApi.appendChannelFavoriteGroup).toHaveBeenCalledWith(1, [
      { deviceCode: "device-1", channelCode: "channel-11" }
    ]);
    expect(wrapper.emitted("favoriteSaved")?.[0]).toEqual(["园区重点设备", 1, 0]);
    expect(wrapper.find("[data-test=favorite-group-select]").exists()).toBe(false);
  });

  it("does not show an append action for a channel already in favorites", async () => {
    favoritesApi.listChannelFavoriteGroups.mockResolvedValue({
      code: 0,
      data: {
        list: [
          {
            id: 1,
            name: "园区重点设备",
            items: [{ id: 1, deviceCode: "device-1", channelCode: "channel-11", channel }],
            availableCount: 1,
            unavailableCount: 0
          }
        ]
      }
    });
    const wrapper = mountTree();
    await flushPromises();

    await wrapper.get('[data-node-key="root:device:1"] .twist-button').trigger("click");
    await flushPromises();

    expect(wrapper.find('[data-node-key="root:device:1:channel:11"] .favorite-toggle').exists()).toBe(false);
  });

  it("rejects creating a group with an existing name", async () => {
    favoritesApi.listChannelFavoriteGroups.mockResolvedValue({
      code: 0,
      data: { list: [{ id: 1, name: "园区重点设备", items: [], availableCount: 0, unavailableCount: 0 }] }
    });
    favoritesApi.createChannelFavoriteGroup.mockRejectedValue({
      response: { data: { data: { errorCode: "CHANNEL_FAVORITE_GROUP_NAME_CONFLICT" } } }
    });
    const wrapper = mountTree();
    await flushPromises();

    await wrapper.get('[data-node-key="root:device:1"] .twist-button').trigger("click");
    await flushPromises();
    await wrapper.get('[data-node-key="root:device:1:channel:11"] .favorite-toggle').trigger("click");
    await wrapper.get('.favorite-dialog [role="tab"]:not([aria-selected="true"])').trigger("click");
    await wrapper.get("[data-test=favorite-group-name]").setValue("园区重点设备");
    await wrapper.get("[data-test=save-favorite-group]").trigger("click");

    expect(wrapper.text()).toContain("已存在同名收藏组，请切换“选择已有组”进行追加");
    expect(wrapper.find("[data-test=favorite-group-name]").exists()).toBe(true);
  });

  it("centers the favorite dialog over the whole page", () => {
    const source = readFileSync(
      resolve(process.cwd(), "src/views/gb28181/components/channel-tree/ChannelSourceTree.vue"),
      "utf8"
    );

    expect(source).toMatch(/\.favorite-dialog-backdrop\s*\{[^}]*position:\s*fixed;[^}]*inset:\s*0;/s);
  });

  it("keeps indented tree rows inside the scroll container", () => {
    const source = readFileSync(
      resolve(process.cwd(), "src/views/gb28181/components/channel-tree/ChannelSourceTree.vue"),
      "utf8"
    );

    expect(source).toMatch(/\.tree-row\s*\{[^}]*box-sizing:\s*border-box;/s);
  });

  it("emits a quick-play action for a favorite group", async () => {
    favoritesApi.listChannelFavoriteGroups.mockResolvedValue({
      code: 0,
      data: {
        list: [
          {
            id: 1,
            name: "园区重点设备",
            items: [{ id: 1, deviceCode: "device-1", channelCode: "channel-11", channel }],
            availableCount: 1,
            unavailableCount: 0
          }
        ]
      }
    });
    const wrapper = mountTree();
    await flushPromises();
    await wrapper.get("[data-test=source-view-favorites]").trigger("click");
    await flushPromises();

    const playButton = wrapper.get('[data-test^="favorite-group-play-"]');
    expect(playButton.find(".lucide-play").exists()).toBe(true);
    expect(playButton.text()).toBe("");
    await playButton.trigger("click");
    expect(wrapper.emitted("selectGroup")?.[0]?.[0]).toMatchObject({ name: "园区重点设备" });
  });

  it("uses a delete icon for removing a favorite group", async () => {
    favoritesApi.listChannelFavoriteGroups.mockResolvedValue({
      code: 0,
      data: {
        list: [
          {
            id: 1,
            name: "园区重点设备",
            items: [{ id: 1, deviceCode: "device-1", channelCode: "channel-11", channel }],
            availableCount: 1,
            unavailableCount: 0
          }
        ]
      }
    });
    const wrapper = mountTree();
    await flushPromises();
    await wrapper.get("[data-test=source-view-favorites]").trigger("click");
    await flushPromises();

    const groupRow = wrapper.get('[data-node-key="favorites:group:1"]');
    expect(groupRow.find(".favorite-remove .lucide-trash-2").exists()).toBe(true);
    await groupRow.get(".twist-button").trigger("click");
    await flushPromises();
    const channelRow = wrapper.get('[data-node-key="favorites:0:group:1:channel:11"]');
    expect(channelRow.find(".favorite-remove .lucide-trash-2").exists()).toBe(true);

    const source = readFileSync(
      resolve(process.cwd(), "src/views/gb28181/components/channel-tree/ChannelSourceTree.vue"),
      "utf8"
    );
    expect(source).toMatch(/\.favorite-remove\s*\{[^}]*color:\s*var\(--uvp-danger\);/s);
    expect(source).toMatch(/\.favorite-play\s*\{[^}]*width:\s*22px;[^}]*margin-right:\s*0;/s);
    expect(source).toMatch(/\.favorite-remove\s*\{[^}]*width:\s*20px;[^}]*margin-right:\s*0;/s);
    expect(source).toContain("<a-popconfirm");
    expect(source).not.toContain("window.confirm");
    expect(source.replace(/\s+/g, " ")).toContain('<a-select id="favorite-group-select"');
    expect(source).not.toContain('<select id="favorite-group-select"');
  });

  it("refreshes every ten seconds without collapsing expanded devices", async () => {
    vi.useFakeTimers();
    const wrapper = mountTree();
    await flushPromises();
    await wrapper.get('[data-node-key="root:device:1"] .twist-button').trigger("click");
    await flushPromises();

    expect(wrapper.get('[data-node-key="root:device:1"]').attributes("aria-expanded")).toBe("true");
    expect(api.listDevices).toHaveBeenCalledTimes(1);
    await vi.advanceTimersByTimeAsync(10_000);
    await flushPromises();

    expect(api.listDevices).toHaveBeenCalledTimes(2);
    expect(wrapper.get('[data-node-key="root:device:1"]').attributes("aria-expanded")).toBe("true");
    expect(wrapper.text()).toContain("东门");
    wrapper.unmount();
    await vi.advanceTimersByTimeAsync(10_000);
    expect(api.listDevices).toHaveBeenCalledTimes(2);
  });

  it("keeps the expanded branch mounted while the automatic refresh is still in flight", async () => {
    vi.useFakeTimers();
    const wrapper = mountTree();
    await flushPromises();
    await wrapper.get('[data-node-key="root:device:1"] .twist-button').trigger("click");
    await flushPromises();
    expect(wrapper.find('[data-node-key="root:device:1:channel:11"]').exists()).toBe(true);

    // 刷新时把通道请求挂住，模拟网络还没回来。
    let release: ((value: any) => void) | undefined;
    api.listChannels.mockImplementationOnce(
      () =>
        new Promise(resolve => {
          release = resolve;
        })
    );

    await vi.advanceTimersByTimeAsync(10_000);
    await flushPromises();

    // 关键断言：请求还没回来这一拍，子项不能先消失（否则看起来就是折叠又展开）。
    expect(wrapper.get('[data-node-key="root:device:1"]').attributes("aria-expanded")).toBe("true");
    expect(wrapper.find('[data-node-key="root:device:1:channel:11"]').exists()).toBe(true);

    release?.({ code: 0, data: { list: [channel] } });
    await flushPromises();
    expect(wrapper.find('[data-node-key="root:device:1:channel:11"]').exists()).toBe(true);
    wrapper.unmount();
  });

  it("refreshes every ten seconds without collapsing an expanded favorite group", async () => {
    vi.useFakeTimers();
    favoritesApi.listChannelFavoriteGroups.mockResolvedValue({
      code: 0,
      data: {
        list: [
          {
            id: 1,
            name: "园区重点设备",
            items: [{ id: 1, deviceCode: "device-1", channelCode: "channel-11", channel: { ...channel } }],
            availableCount: 1,
            unavailableCount: 0
          }
        ]
      }
    });

    const wrapper = mountTree();
    await flushPromises();
    await wrapper.get("[data-test=source-view-favorites]").trigger("click");
    await flushPromises();

    const groupSelector = '[data-node-key="favorites:group:1"]';
    await wrapper.get(`${groupSelector} .twist-button`).trigger("click");
    await flushPromises();

    expect(wrapper.get(groupSelector).attributes("aria-expanded")).toBe("true");
    expect(wrapper.text()).toContain("东门");

    await vi.advanceTimersByTimeAsync(10_000);
    await flushPromises();

    expect(favoritesApi.listChannelFavoriteGroups).toHaveBeenCalledTimes(2);
    expect(wrapper.get(groupSelector).attributes("aria-expanded")).toBe("true");
    expect(wrapper.text()).toContain("东门");
    wrapper.unmount();
  });

  it("keeps the expanded tree when an automatic refresh fails", async () => {
    vi.useFakeTimers();
    const wrapper = mountTree();
    await flushPromises();
    await wrapper.get('[data-node-key="root:device:1"] .twist-button').trigger("click");
    await flushPromises();
    api.listDevices.mockRejectedValueOnce(new Error("temporary failure"));

    await vi.advanceTimersByTimeAsync(10_000);
    await flushPromises();

    expect(wrapper.get('[data-node-key="root:device:1"]').attributes("aria-expanded")).toBe("true");
    expect(wrapper.text()).toContain("东门");
    wrapper.unmount();
  });

  it.each(["administrative", "department", "business", "favorites"])(
    "loads and refreshes device status totals directly in the %s tab",
    async view => {
      const wrapper = mountTree({ view });
      await flushPromises();

      expect(wrapper.get(".tree-summary").text()).toMatch(/在线 1\s*离线 119/);
      expect(api.listDevices).toHaveBeenLastCalledWith({ page: 1, pageSize: 1 }, { showErrorMessage: false });
      expect(wrapper.find(".tree-pagination").exists()).toBe(false);

      api.listDevices.mockResolvedValueOnce({ code: 0, data: { onlineTotal: 2, offlineTotal: 118 } });
      await wrapper.get("button.tree-refresh").trigger("click");
      await flushPromises();

      expect(wrapper.get(".tree-summary").text()).toMatch(/在线 2\s*离线 118/);
      wrapper.unmount();
    }
  );

  it("keeps directory results when status totals fail", async () => {
    api.listDevices.mockRejectedValueOnce(new Error("status unavailable"));
    const wrapper = mountTree({ view: "administrative" });
    await flushPromises();

    expect(wrapper.get(".tree-summary").text()).toMatch(/在线 —\s*离线 —/);
    expect(wrapper.text()).toContain("山东省");
    expect(wrapper.find(".tree-error").exists()).toBe(false);
    wrapper.unmount();
  });

  it("paginates the flat device tree with fifty devices per page", async () => {
    const wrapper = mountTree();
    await flushPromises();

    expect(api.listDevices).toHaveBeenLastCalledWith({ page: 1, pageSize: 50 });
    await wrapper.get("[data-test=device-pagination]").trigger("click");
    await flushPromises();

    expect(api.listDevices).toHaveBeenLastCalledWith({ page: 2, pageSize: 50 });
    expect(wrapper.text()).toContain("二号设备");
    expect(wrapper.get('[data-node-key="root:device:2"] .tree-node svg').classes()).toContain("lucide-network");
  });

  it("keeps pagination visible with a single page and with no results", async () => {
    api.listDevices.mockResolvedValueOnce({
      code: 0,
      data: { list: [device(1, "device-1", "一号设备")], total: 1, onlineTotal: 1, offlineTotal: 0 }
    });

    const wrapper = mountTree();
    await flushPromises();

    expect(wrapper.get(".tree-pagination .device-total").text()).toBe("共 1 台");
    expect(wrapper.get("[data-test=device-pagination]").attributes("disabled")).toBeDefined();

    api.listDevices.mockResolvedValueOnce({ code: 0, data: { list: [], total: 0, onlineTotal: 0, offlineTotal: 0 } });
    await wrapper.get("button.tree-refresh").trigger("click");
    await flushPromises();

    expect(wrapper.get(".tree-pagination .device-total").text()).toBe("共 0 台");
    expect(wrapper.get("[data-test=device-pagination]").attributes("disabled")).toBeDefined();
    wrapper.unmount();
  });

  it("searches devices on the server and resets pagination", async () => {
    vi.useFakeTimers();
    const wrapper = mountTree();
    await flushPromises();
    await wrapper.get("[data-test=device-pagination]").trigger("click");
    await flushPromises();
    await wrapper.get("[data-test=device-filter-toggle]").trigger("click");

    await wrapper.get("[data-test=device-search]").setValue("  UVP-Sim  ");
    await vi.advanceTimersByTimeAsync(300);
    await flushPromises();

    expect(api.listDevices).toHaveBeenLastCalledWith({ q: "UVP-Sim", page: 1, pageSize: 50 });
    await vi.advanceTimersByTimeAsync(10_000);
    await flushPromises();
    expect(api.listDevices).toHaveBeenLastCalledWith({ q: "UVP-Sim", page: 1, pageSize: 50 });

    await wrapper.get("[data-test=clear-device-search]").trigger("click");
    await flushPromises();
    expect(api.listDevices).toHaveBeenLastCalledWith({ page: 1, pageSize: 50 });
    wrapper.unmount();
  });

  it("filters devices by status and combines it with the search keyword", async () => {
    vi.useFakeTimers();
    const wrapper = mountTree();
    await flushPromises();
    await wrapper.get("[data-test=device-pagination]").trigger("click");
    await flushPromises();
    await wrapper.get("[data-test=device-filter-toggle]").trigger("click");
    api.listDevices.mockResolvedValueOnce({
      code: 0,
      data: { list: [device(3, "device-3", "离线设备")], total: 60, onlineTotal: 2, offlineTotal: 60 }
    });
    await wrapper.get("[data-test=device-status-offline]").trigger("click");
    await flushPromises();

    expect(api.listDevices).toHaveBeenLastCalledWith({ status: "offline", page: 1, pageSize: 50 });
    expect(wrapper.get(".tree-pagination .device-total").text()).toBe("共 60 台");
    expect(wrapper.get(".tree-summary").text()).toContain("离线 60");
    expect(wrapper.get("[data-test=device-status-offline]").attributes("aria-pressed")).toBe("true");
    expect(wrapper.get("[data-test=device-filter-toggle]").classes()).toContain("active");

    await wrapper.get("[data-test=device-search]").setValue("摄像机");
    await vi.advanceTimersByTimeAsync(300);
    await flushPromises();

    expect(api.listDevices).toHaveBeenLastCalledWith({ q: "摄像机", status: "offline", page: 1, pageSize: 50 });
    wrapper.unmount();
  });

  it("uses embedded department devices without querying a second device list", async () => {
    api.listDirectoryTree.mockResolvedValue({
      code: 0,
      data: {
        list: [
          {
            key: "department:dept:1",
            name: "研发",
            type: "department",
            depth: 0,
            count: 1,
            onlineCount: 1,
            children: [
              {
                key: "department:device:1",
                name: "一号设备",
                type: "device",
                depth: 1,
                count: 1,
                onlineCount: 1,
                device: { id: 1, deviceId: "device-1", name: "一号设备", alias: "", online: true, deviceType: "nvr" }
              }
            ]
          }
        ]
      }
    });
    const wrapper = mountTree();
    await flushPromises();
    api.listDevices.mockClear();
    await wrapper.get("[data-test=source-view-department]").trigger("click");
    await flushPromises();
    await wrapper.get('[data-node-key="department:dept:1"] .twist-button').trigger("click");
    await flushPromises();
    expect(api.listDevices).not.toHaveBeenCalled();
    expect(wrapper.get('[data-node-key="department:device:1"] .tree-node svg').classes()).toContain("lucide-hard-drive");
    await wrapper.get('[data-node-key="department:device:1"] .twist-button').trigger("click");
    await flushPromises();
    await wrapper.get('[data-node-key="department:device:1:channel:11"] .tree-node').trigger("click");
    expect(wrapper.emitted("select")?.[0]?.[0]).toMatchObject({ id: 11 });
    wrapper.unmount();
  });

  it("queries business channels with directory and resource filters", async () => {
    const wrapper = mountTree();
    await flushPromises();
    await wrapper.get("[data-test=source-view-business]").trigger("click");
    await flushPromises();
    await wrapper.get("[data-test=device-filter-toggle]").trigger("click");
    await wrapper.get("[data-test=device-status-online]").trigger("click");
    await flushPromises();
    expect(api.listDirectoryTree).toHaveBeenLastCalledWith("business", { assetKind: "channel", status: "online" });
    await wrapper.get('[data-node-key="national:area:370000"] .twist-button').trigger("click");
    await flushPromises();
    expect(api.listChannels).toHaveBeenLastCalledWith(
      expect.objectContaining({ directoryView: "business", directoryKey: "national:area:370000", status: "online" })
    );
    expect(wrapper.text()).toContain("东门");
    wrapper.unmount();
  });

  it("hides the stream tab unless the host page asks for it", async () => {
    const wrapper = mountTree();
    await flushPromises();
    expect(wrapper.find("[data-test=source-view-streams]").exists()).toBe(false);
    wrapper.unmount();
  });

  it("swaps the tree body for the streams slot without touching the directory state", async () => {
    const wrapper = mountTree({ showStreams: true }, { streams: `<div data-test="streams-body">推拉流列表</div>` });
    await flushPromises();
    expect(wrapper.find("[data-test=streams-body]").exists()).toBe(false);
    expect(wrapper.find(".tree-search").exists()).toBe(true);

    await wrapper.get("[data-test=source-view-streams]").trigger("click");
    expect(wrapper.find("[data-test=streams-body]").exists()).toBe(true);
    // 宿主靠这个才知道「播放全部」该铺通道还是铺流
    expect(wrapper.emitted("update:streamsActive")?.[0]).toEqual([true]);
    // 目录专属的搜索和筛选不该留在流视图里；标题行的统计换成推拉流自己的
    expect(wrapper.find(".tree-search").exists()).toBe(false);
    expect(wrapper.get(".tree-summary").attributes("aria-label")).toBe("推拉流状态统计");
    expect(wrapper.find("[data-test=device-filter-toggle]").exists()).toBe(false);
    expect(wrapper.get(".tree-title").text()).toContain("接入流目录");
    // 同一时刻只能有一个页签是选中态：目录页签的状态被保留，但不能再亮着
    expect(wrapper.get("[data-test=source-view-streams]").classes()).toContain("active");
    expect(wrapper.get("[data-test=source-view-devices]").classes()).not.toContain("active");
    expect(wrapper.get("[data-test=source-view-devices]").attributes("aria-selected")).toBe("false");

    // 点回「当前」目录页签也必须真的退回流视图（同值早退会卡在列表上）
    await wrapper.get("[data-test=source-view-devices]").trigger("click");
    await flushPromises();
    expect(wrapper.find("[data-test=streams-body]").exists()).toBe(false);
    expect(wrapper.find(".tree-search").exists()).toBe(true);
    expect(wrapper.get(".tree-title").text()).toContain("设备目录");
    expect(wrapper.emitted("update:streamsActive")?.at(-1)).toEqual([false]);
    expect(wrapper.get("[data-test=source-view-devices]").classes()).toContain("active");
    expect(wrapper.get("[data-test=source-view-streams]").classes()).not.toContain("active");
    wrapper.unmount();
  });

  it("forwards the refresh button to the stream list while the stream tab is active", async () => {
    const wrapper = mountTree({ showStreams: true }, { streams: `<div data-test="streams-body" />` });
    await flushPromises();
    api.listDevices.mockClear();

    await wrapper.get("[data-test=source-view-streams]").trigger("click");
    await wrapper.get(".tree-refresh").trigger("click");
    await flushPromises();
    expect(wrapper.emitted("refreshStreams")).toHaveLength(1);
    // 流视图下的刷新不该顺手再拉一遍设备列表
    expect(api.listDevices).not.toHaveBeenCalled();
    wrapper.unmount();
  });

  it("keeps the stream stats and filter button in the header row like the other tabs", async () => {
    const wrapper = mountTree(
      { showStreams: true, streamsStats: { online: 2, offline: 1, hasFilters: true, filtersOpen: true } },
      { streams: `<div data-test="streams-body" />` }
    );
    await flushPromises();
    await wrapper.get("[data-test=source-view-streams]").trigger("click");

    // ⛔ 统计条必须和「设备目录」那一行同一个位置（标题行），不能另起一行压在页签下面
    const summary = wrapper.get(".tree-head .tree-summary");
    expect(summary.text()).toContain("在线 2");
    expect(summary.text()).toContain("离线 1");
    expect(wrapper.get(".tree-head [data-test=ingress-filter-toggle]").classes()).toContain("active");
    expect(wrapper.find("[data-test=device-filter-toggle]").exists()).toBe(false);

    await wrapper.get("[data-test=ingress-filter-toggle]").trigger("click");
    expect(wrapper.emitted("toggleStreamFilters")).toHaveLength(1);
    wrapper.unmount();
  });
});
