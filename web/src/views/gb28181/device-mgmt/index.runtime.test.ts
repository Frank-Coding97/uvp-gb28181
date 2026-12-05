import { readFile } from "node:fs/promises";
import { join } from "node:path";
import { flushPromises, mount } from "@vue/test-utils";
import { nextTick } from "vue";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import * as maplibreMock from "maplibre-gl";
import { getDictItemsByDictCodeAPI } from "@/api/dictionary";
import type { MapCluster } from "./api";
import DeviceMgmt from "./index.vue";

// maplibre 替身暴露的实例登记处(见下方 vi.mock)。
// 类型上不存在,只能绕过;这些登记处让"地图点位是否真的画出来"变成可断言的事实。
const mapInstances = (maplibreMock as unknown as { __mapInstances: any[] }).__mapInstances;
const markerInstances = (maplibreMock as unknown as { __markerInstances: any[] }).__markerInstances;
const popupInstances = (maplibreMock as unknown as { __popupInstances: any[] }).__popupInstances;

// 一个真实形态的带坐标通道(取自 220 开发库:通道 34020000001320000010,坐标由位置订阅回写)。
// 它落在济南,不在默认视野(北京 zoom10)内 —— 正是"视野外数据看不到"的复现条件。
const coordinatedChannel = {
  id: 3539,
  channelId: "34020000001320000010",
  name: "后置摄像头",
  latitude: 36.662311,
  longitude: 116.995036,
  status: 1,
  positionSource: "mobile"
};

// cross-review round-2 修复回归测试:
// #3 地图兜底定时器销毁清理 / #5 统计只拉当前资产类型 / #6 统计单失败隔离

const storage = new Map<string, string>();
Object.defineProperty(window, "localStorage", {
  configurable: true,
  value: {
    get length() {
      return storage.size;
    },
    clear: () => storage.clear(),
    getItem: (key: string) => storage.get(key) ?? null,
    key: (index: number) => [...storage.keys()][index] ?? null,
    removeItem: (key: string) => storage.delete(key),
    setItem: (key: string, value: string) => storage.set(key, String(value))
  }
});

const api = vi.hoisted(() => ({
  batchDeleteChannels: vi.fn(),
  batchDeleteDevices: vi.fn(),
  removeDevicesFromGroup: vi.fn(),
  createDevice: vi.fn(),
  deleteChannel: vi.fn(),
  deleteDevice: vi.fn(),
  getChannel: vi.fn(),
  getChannelTimeline: vi.fn(),
  getDevice: vi.fn(),
  listChannelMounts: vi.fn(),
  listChannels: vi.fn(),
  listDevices: vi.fn(),
  listDeviceStatusEvents: vi.fn(),
  listMapClusters: vi.fn(),
  listMapMarkers: vi.fn(),
  getMapCenter: vi.fn(),
  saveMapCenter: vi.fn(),
  listDeviceSubscriptions: vi.fn(),
  listMaintenanceOperations: vi.fn(),
  listFirmwareUpgrades: vi.fn(),
  refreshDeviceCatalog: vi.fn(),
  updateCloudRecording: vi.fn(),
  updateChannelStreamTransport: vi.fn(),
  updateChannelStreamIdentification: vi.fn(),
  updateChannel: vi.fn(),
  updateDevice: vi.fn(),
  stopPlay: vi.fn()
}));

const user = vi.hoisted(() => ({
  account: { permissions: ["gb28181:device:view"] as string[] }
}));

vi.mock("./api", () => api);

// 点位卡片走的是 MapLibre Popup（不是自绘浮层），必须有替身，否则
// "点通道 → 弹卡片"这条链路一调就抛 "Popup is not a constructor"。
// ⛔ 刻意放在 vi.mock 工厂外（vi.hoisted）：在工厂内部再声明一个 class 会让
//    shallow 挂载下的 lucide 图标被桩成 icon-stub，连累"标记点里有图标"的既有断言。
const { FakePopup } = vi.hoisted(() => {
  class FakePopup {
    content: unknown;
    lngLat: unknown;
    listeners: Record<string, Array<() => void>> = {};
    static instances: any[] = [];
    constructor() {
      FakePopup.instances.push(this);
    }
    setLngLat(value: unknown) {
      this.lngLat = value;
      return this;
    }
    setDOMContent(content: unknown) {
      this.content = content;
      return this;
    }
    addTo() {
      return this;
    }
    on(event: string, callback: () => void) {
      (this.listeners[event] ??= []).push(callback);
      return this;
    }
    off(event: string, callback: () => void) {
      this.listeners[event] = (this.listeners[event] ?? []).filter(item => item !== callback);
      return this;
    }
    /** 模拟"用户点 × / 地图主动关掉"：真实 MapLibre 是 remove() 之后再 fire('close')。 */
    trigger(event: string) {
      (this.listeners[event] ?? []).forEach(callback => callback());
    }
    remove() {
      const index = FakePopup.instances.indexOf(this);
      if (index >= 0) FakePopup.instances.splice(index, 1);
      this.trigger("close");
    }
  }
  return { FakePopup };
});

vi.mock("maplibre-gl", () => {
  // 实例登记处:地图"首轮不按视野过滤 + 拿到数据自动定位"这条链路要能断言,
  // 否则它整段都是测试盲区(历史上 FakeMap 连 getBounds/fitBounds 都没有)。
  const mapInstances: any[] = [];
  const markerInstances: any[] = [];
  class FakeMap {
    // 可调:用例需要 zoom≥阈值 才能验证"标记点/聚合气泡互斥"
    zoomValue = 12;
    onceCbs: Record<string, (() => void) | undefined> = {};
    onCbs: Record<string, (() => void) | undefined> = {};
    fitBoundsCalls: Array<{ options: Record<string, unknown> }> = [];
    flyToCalls: Array<{ center: [number, number]; zoom: number }> = [];
    /** 「选取默认中心」：点完地图后镜头平移到选中的点 */
    easeToCalls: Array<{ center: [number, number] }> = [];
    /** 相机当前位置。选点态进入时以它作为初始选中点。 */
    centerValue: { lng: number; lat: number } = { lng: 116.3974, lat: 39.9093 };
    /** 真实 canvas（含 style），组件靠 `canvas.style.cursor` 切换十字准星 */
    canvasElement: HTMLCanvasElement = document.createElement("canvas");
    /** 相机"刚好框住某个包围盒"时给出的缩放。undefined 模拟算不出来。 */
    cameraForBoundsZoom: number | undefined = 15.4;
    constructor() {
      mapInstances.push(this);
    }
    addControl() {
      return this;
    }
    // 轨迹图层用到的四个方法。真实 MapLibre 一定有，mock 之前缺了这几位，
    // 于是「切出地图时清理轨迹图层」这条路径一进用例就抛 TypeError。
    private sourceIds = new Set<string>();
    private layerIds = new Set<string>();
    addSource(id: string) {
      this.sourceIds.add(id);
      return this;
    }
    getSource(id: string) {
      return this.sourceIds.has(id) ? { id } : undefined;
    }
    removeSource(id: string) {
      this.sourceIds.delete(id);
      return this;
    }
    addLayer(layer: { id: string }) {
      this.layerIds.add(layer.id);
      return this;
    }
    getLayer(id: string) {
      return this.layerIds.has(id) ? { id } : undefined;
    }
    removeLayer(id: string) {
      this.layerIds.delete(id);
      return this;
    }
    // 只同步触发 load:让兜底定时器在挂载后立即存在;idle 不触发,
    // 保持 mapFirstRender=false 以便验证 12s 兜底路径
    /** 一次性监听队列:真实 MapLibre 的 once 允许挂多个,镜头落位时一起发作并清空 */
    private onceQueue: Record<string, Array<() => void>> = {};
    once(evt: string, cb: () => void) {
      this.onceCbs[evt] = cb;
      (this.onceQueue[evt] ??= []).push(cb);
      if (evt === "load") cb();
    }
    on(evt: string, cb: () => void) {
      this.onCbs[evt] = cb;
    }
    off() {}
    setStyle() {}
    remove() {}
    getZoom() {
      return this.zoomValue;
    }
    getCenter() {
      return this.centerValue;
    }
    getCanvas() {
      return this.canvasElement;
    }
    // 真实 MapLibre 在平移动画结束后发 moveend；同步发掉，
    // "点地图选点 → 镜头过去 → moveend 重取数据"这条链路在用例里才是可验证的。
    easeTo(options: { center: [number, number] }) {
      this.easeToCalls.push(options);
      this.centerValue = { lng: options.center[0], lat: options.center[1] };
      this.finishFlight();
    }
    project([longitude, latitude]: [number, number]) {
      return { x: longitude * 100000, y: latitude * 100000 };
    }
    getBounds() {
      return {
        getSouth: () => 39.3,
        getNorth: () => 40.5,
        getWest: () => 115.4,
        getEast: () => 117.4
      };
    }
    fitBounds(_bounds: unknown, options: Record<string, unknown>) {
      this.fitBoundsCalls.push({ options });
    }
    cameraForBounds() {
      if (this.cameraForBoundsZoom === undefined) return undefined;
      return { center: { lng: 116.99, lat: 36.66 }, zoom: this.cameraForBoundsZoom };
    }
    // 真实 MapLibre 在飞行动画结束后发 moveend。这里同步发,
    // "点击聚合 → 放大 → 重绘"整条链路才能在用例里跑完 —— 否则点击之后的
    // 行为全是盲区(历史上正是这条链路出问题:"点了这个数字之后点就没了")。
    flyTo(options: { center: [number, number]; zoom: number }) {
      this.flyToCalls.push(options);
      this.zoomValue = options.zoom;
      this.finishFlight();
    }
    /**
     * 镜头落位。真实 MapLibre 在动画结束后发 moveend —— 常驻监听和 `once` 监听都收到,
     * 后者收完即摘。用例里也可以直接调它来模拟"飞行结束"(例如先让 flyTo 不落位,
     * 验证"卡片要等动画结束才弹"这条顺序契约)。
     */
    finishFlight() {
      this.onCbs.moveend?.();
      const queue = this.onceQueue.moveend ?? [];
      this.onceQueue.moveend = [];
      queue.forEach(cb => cb());
    }
    resize() {}
  }
  class FakeMarker {
    element: HTMLElement;
    offset: [number, number];
    lngLat: unknown;
    constructor(options: { element: HTMLElement; offset?: [number, number] }) {
      this.element = options.element;
      this.offset = options.offset ?? [0, 0];
    }
    setLngLat(value: unknown) {
      this.lngLat = value;
      return this;
    }
    getElement() {
      return this.element;
    }
    addTo() {
      // ⛔⛔ 复刻 MapLibre 5.x 的真实约束，别改成宽松版：
      //    `Marker.addTo()` 会**立刻**跑一次 `_update()`，里面第一件事是
      //    `smartWrap(this._lngLat, this._flatPos, ...)`。此时 `_lngLat` 还是 undefined 就抛
      //    `TypeError: Cannot read properties of undefined (reading 'lng')`。
      //    后果极具迷惑性：异常在 `element.style.transform = ...` **之前**抛出 ⇒ 标记永远停在
      //    `top:0;left:0`（"卡在左上角"），而且 `_flatPos` 也没初始化 ⇒ 之后每次 `setLngLat()`
      //    都在同一行再抛一次 ⇒ 点地图"选不中"（pick 有更新、针永远不动）。
      //    所以正确写法只能是 `new Marker(...).setLngLat([...]).addTo(map)`。
      //    （2026-10-22 线上就是先 addTo 后 setLngLat，老板看到"标记一直在左上角、没法选点"。）
      if (this.lngLat === undefined) {
        throw new TypeError("Cannot read properties of undefined (reading 'lng')");
      }
      // 只有真正挂上地图才算"在地图上"。remove() 里摘掉 —— 这样
      // __markerInstances 表达的是**当前**的标记集合,而不是"历史上创建过的
      // 所有标记"。否则断言会读到已被移除的残留(上一版 remove() 是空实现,
      // 于是"互斥"这类断言其实一直在拿历史数据比对)。
      if (!markerInstances.includes(this)) markerInstances.push(this);
      return this;
    }
    remove() {
      const index = markerInstances.indexOf(this);
      if (index >= 0) markerInstances.splice(index, 1);
    }
  }
  return {
    default: { Map: FakeMap, Popup: FakePopup, NavigationControl: class {}, AttributionControl: class {} },
    LngLatBounds: class {
      extend() {}
    },
    Marker: FakeMarker,
    __mapInstances: mapInstances,
    __markerInstances: markerInstances,
    __popupInstances: FakePopup.instances
  };
});

vi.mock("@visactor/vchart", () => ({
  default: class {
    renderSync() {}
    release() {}
    resize() {}
    on() {}
  }
}));

const routeQuery = vi.hoisted(() => ({ returnKey: undefined as string | undefined }));
vi.mock("vue-router", () => ({
  useRoute: () => ({ query: routeQuery, params: {}, path: "/gb28181/devices" }),
  useRouter: () => ({ push: vi.fn(), replace: vi.fn() }),
  onBeforeRouteLeave: vi.fn(),
  createRouter: () => ({
    install: vi.fn(),
    push: vi.fn(),
    replace: vi.fn(),
    beforeEach: vi.fn(),
    afterEach: vi.fn(),
    onError: vi.fn(),
    addRoute: vi.fn(),
    getRoutes: () => [],
    currentRoute: { value: { query: {} } }
  }),
  createWebHashHistory: () => ({})
}));

vi.mock("@/api/dictionary", () => ({
  getDictItemsByDictCodeAPI: vi.fn().mockResolvedValue({ code: 0, message: "", data: [] })
}));

// 主题 store 的 darkMode 必须能被用例改：底图现在不提供手动切换，只跟系统主题走，
// 不给一个共享 ref 就整条"换底图"链路都测不到。
const themeState = vi.hoisted(() => ({ darkMode: null as unknown as { value: boolean } }));
vi.mock("@/store/modules/theme-config", async () => {
  const { ref } = await import("vue");
  themeState.darkMode ??= ref(false);
  return { useThemeConfig: () => ({ darkMode: themeState.darkMode }) };
});

vi.mock("@/store/modules/user", () => ({
  useUserStoreHook: () => user
}));

// 点播/停流：页面调的是 `@/api/gb28181` 里的真函数，不桩掉就会真的发请求。
// 用 importOriginal 保留同模块的其它导出，避免连累其它组件模块的静态 import。
const gbApi = vi.hoisted(() => ({
  startPlay: vi.fn(),
  stopPlay: vi.fn()
}));

vi.mock("@/api/gb28181", async importOriginal => ({
  ...(await importOriginal<Record<string, unknown>>()),
  startPlay: gbApi.startPlay,
  stopPlay: gbApi.stopPlay
}));

// 播放控制台是全局单例（layout 里的 PlayConsoleHost），必须共享同一个 open 才能断言。
const playbackConsoleMock = vi.hoisted(() => ({ open: vi.fn(), close: vi.fn() }));

vi.mock("@/store/modules/playback-console", () => ({
  usePlaybackConsoleStore: () => playbackConsoleMock
}));

vi.mock("@arco-design/web-vue", () => ({
  Message: { success: vi.fn(), error: vi.fn(), warning: vi.fn(), info: vi.fn() },
  Modal: { confirm: vi.fn() }
}));

function okList(total = 0, list: unknown[] = []) {
  return { code: 0, message: "", data: { total, list } };
}

function lastDevicePageRequest() {
  return api.listDevices.mock.calls
    .map(([params]) => params)
    .filter(params => params.pageSize !== 1)
    .at(-1);
}

/** 手工控制请求何时返回，用来观察"请求在飞"那一瞬间的界面状态。 */
function deferred<T>() {
  let resolve!: (value: T) => void;
  const promise = new Promise<T>(done => {
    resolve = done;
  });
  return { promise, resolve };
}

const pagedDevice = {
  id: 31,
  deviceId: "34020000002000000031",
  name: "园区 NVR",
  online: true,
  status: 1,
  channelCount: 4,
  channelOnlineCount: 3
};

/**
 * 读页面源码本身。用于"样式挂在哪"这类只能从源码判断的断言(运行时拿不到
 * scoped 编译结果)。兼容从仓库根或 web/ 启动 vitest 两种 cwd。
 */
async function readPageSource() {
  for (const prefix of ["", "web/"]) {
    try {
      return await readFile(join(process.cwd(), `${prefix}src/views/gb28181/device-mgmt/index.vue`), "utf8");
    } catch {
      // 换个候选前缀继续
    }
  }
  throw new Error("找不到 index.vue,无法校验样式作用域");
}

/**
 * 聚合气泡的夹具。默认两路通道 —— **count>1 才叫聚合**。
 * count===1 走的是"落单通道直接画标记点"那条分支,不该出现在气泡用例里。
 */
function clusterOf(overrides: Partial<MapCluster> & Pick<MapCluster, "centerLat" | "centerLng">): MapCluster {
  return {
    count: 2,
    onlineCount: 2,
    onlineRate: 1,
    minLat: overrides.centerLat,
    maxLat: overrides.centerLat,
    minLng: overrides.centerLng,
    maxLng: overrides.centerLng,
    single: null,
    ...overrides
  };
}

// 未注册的全局组件(unplugin-vue-components 注入)在测试环境不会渲染 slot,
// 统一透传 slot 让模板内容可断言
const passthroughStub = {
  template: "<div><slot /><slot name='fields' /><slot name='title' /><slot name='footer' /></div>"
};

/**
 * @param options.teleport 关掉 VTU 对 `<Teleport>` 的默认桩（`shallow` 下它会把整个
 *   teleport 摊成一对注释，内容根本不渲染）。视频小窗是 Teleport 进 MapLibre popup 的，
 *   要断言里面的按钮就必须打开真实 teleport。
 */
function mountPage(options: { teleport?: boolean } = {}) {
  return mount(DeviceMgmt, {
    shallow: true,
    global: {
      stubs: {
        ...(options.teleport ? { teleport: false } : {}),
        DirectoryPanel: {
          name: "DirectoryPanel",
          props: ["modelValue", "resourceFilter", "selectedDeviceId"],
          emits: ["select", "deviceSelect", "clearSelection", "update:modelValue", "viewChange"],
          setup(props: any, { emit }: { emit: (event: string, ...args: any[]) => void }) {
            const chooseView = (view: string) => {
              emit("update:modelValue", {
                ...props.modelValue,
                view,
                listReset: { page: 1, clearSelection: true }
              });
              emit("viewChange", view);
            };
            const chooseDirectory = () => {
              const node = {
                key: `${props.modelValue.view}:test-root`,
                name: "测试目录",
                type: "area",
                count: 12,
                onlineCount: 8,
                depth: 1,
                children: []
              };
              emit("update:modelValue", {
                ...props.modelValue,
                selectedKey: { ...props.modelValue.selectedKey, [props.modelValue.view]: node.key },
                listReset: { page: 1, clearSelection: true }
              });
              emit("select", node);
            };
            return {
              refresh: vi.fn(),
              sync: vi.fn(),
              chooseView,
              chooseDirectory,
              chooseDevice: () =>
                emit("deviceSelect", {
                  id: 31,
                  name: "园区 NVR",
                  alias: "",
                  deviceId: "34020000002000000031",
                  online: true,
                  status: 1,
                  channelCount: 4,
                  channelOnlineCount: 3
                })
            };
          },
          template: `<section>
            <button data-testid="select-device-a" @click="chooseDevice">目录内设备 A</button>
            <button data-testid="select-directory" @click="chooseDirectory">选择目录</button>
            <button data-testid="directory-administrative" @click="chooseView('administrative')">行政区划</button>
            <button data-testid="directory-department" @click="chooseView('department')">部门目录</button>
            <button data-testid="directory-business" @click="chooseView('business')">业务分组</button>
          </section>`
        },
        SubscriptionDialog: true,
        // 地图视角左栏换成可定位通道树：桩要能广播 locate / focus / scopeChange，
        // 否则"点击定位"整条链路在 index 层没有覆盖（组件自身有独立用例）。
        MapChannelTree: {
          name: "MapChannelTree",
          props: ["scopeValue", "scopeLabel", "selectedChannelId", "status", "keyword"],
          emits: ["locate", "focus", "scopeChange", "update:keyword"],
          setup(_props: any, { emit }: { emit: (event: string, ...args: any[]) => void }) {
            const patrolChannel = {
              id: 3539,
              channelId: "34020000001320000010",
              deviceId: "34020000002000000001",
              name: "巡逻通道",
              alias: "",
              status: 1,
              longitude: 117.05,
              latitude: 36.685,
              positionSource: "mobile"
            };
            return {
              refresh: vi.fn(),
              locateFirst: () => emit("locate", patrolChannel),
              focusDevice: () =>
                emit("focus", {
                  deviceId: "34020000002000000001",
                  name: "巡逻一组",
                  alias: "",
                  online: true,
                  channels: [
                    patrolChannel,
                    { ...patrolChannel, id: 3540, channelId: "34020000001320000011", longitude: 117.12, latitude: 36.71 }
                  ]
                }),
              chooseScope: () =>
                emit("scopeChange", {
                  view: "department",
                  node: {
                    key: "department:dept:3",
                    name: "园区",
                    type: "organization",
                    readOnly: true,
                    count: 1,
                    onlineCount: 1,
                    depth: 0,
                    children: []
                  }
                })
            };
          },
          template: `<section>
            <button data-testid="map-tree-locate" @click="locateFirst">定位通道</button>
            <button data-testid="map-tree-focus" @click="focusDevice">定位设备</button>
            <button data-testid="map-tree-scope" @click="chooseScope">选范围</button>
          </section>`
        },
        CustomGroupEditor: true,
        AddToGroupDialog: true,
        "s-layout-search": passthroughStub,
        "a-table": passthroughStub,
        "a-table-column": passthroughStub,
        "a-drawer": passthroughStub,
        "a-modal": passthroughStub,
        "a-form": passthroughStub,
        "a-form-item": passthroughStub,
        "a-input": {
          props: ["modelValue", "disabled"],
          emits: ["update:modelValue"],
          template: `<input :value="modelValue" :disabled="disabled" @input="$emit('update:modelValue', $event.target.value)" />`
        },
        "a-input-password": passthroughStub,
        "a-button": { props: ["disabled"], template: `<button :disabled="disabled"><slot /></button>` },
        "a-select": {
          name: "ASelect",
          props: ["modelValue", "disabled"],
          emits: ["update:modelValue", "change"],
          template: `<div><button type="button" data-testid="select-online" @click="$emit('update:modelValue', 'online')">在线</button><slot /></div>`
        },
        "a-option": passthroughStub,
        "a-optgroup": passthroughStub,
        "a-doption": { props: ["disabled"], template: `<button :disabled="disabled"><slot /></button>` },
        "a-pagination": {
          props: ["current", "pageSize", "total", "pageSizeOptions"],
          emits: ["change", "pageSizeChange"],
          template: `<div class="stub-pagination" :data-current="current" :data-page-size="pageSize" :data-page-size-options="pageSizeOptions?.join(',')">
            <button type="button" data-testid="go-page-10" @click="$emit('change', 10)">10</button>
          </div>`
        },
        "a-tooltip": passthroughStub,
        "a-dropdown": { template: "<div><slot /><slot name='content' /></div>" },
        "a-spin": passthroughStub,
        "a-empty": passthroughStub,
        "a-switch": passthroughStub,
        "a-slider": passthroughStub,
        "a-timeline": passthroughStub,
        "a-timeline-item": passthroughStub,
        "a-link": passthroughStub,
        "a-image": passthroughStub
      }
    }
  });
}

describe("device-mgmt round-2 修复回归", () => {
  beforeEach(() => {
    vi.useFakeTimers();
    routeQuery.returnKey = undefined;
    user.account.permissions = ["gb28181:device:view"];
    vi.mocked(getDictItemsByDictCodeAPI)
      .mockReset()
      .mockResolvedValue({ code: 0, message: "", data: { list: [] } });
    // happy-dom 元素无布局尺寸:容器永远 0 宽会让 ensureMap 无限 rAF 重试
    Object.defineProperty(HTMLElement.prototype, "clientWidth", { get: () => 800, configurable: true });
    Object.defineProperty(HTMLElement.prototype, "clientHeight", { get: () => 600, configurable: true });
    // 登记处跨用例累积,必须清空
    mapInstances.length = 0;
    markerInstances.length = 0;
    popupInstances.length = 0;
    gbApi.startPlay.mockReset();
    gbApi.stopPlay.mockReset().mockResolvedValue({ code: 0, message: "" });
    playbackConsoleMock.open.mockReset();
    playbackConsoleMock.close.mockReset();
    api.listDevices.mockReset().mockResolvedValue(okList());
    api.getDevice.mockReset().mockResolvedValue({
      code: 0,
      data: {
        id: 31,
        name: "园区 NVR",
        alias: "",
        deviceId: "34020000002000000031",
        online: true,
        status: 1,
        channelCount: 4,
        channelOnlineCount: 3
      }
    });
    api.listChannels.mockReset().mockResolvedValue(okList());
    api.updateChannelStreamIdentification.mockReset();
    api.listMapMarkers.mockReset().mockResolvedValue(okList());
    api.listMapClusters.mockReset().mockResolvedValue({ code: 0, message: "", data: { clusters: [] } });
    // 默认"平台还没设过中心"：进地图时不挪镜头，仍按数据包围盒走（与既有用例的假设一致）
    api.getMapCenter.mockReset().mockResolvedValue({ code: 0, message: "", data: { center: null } });
    api.saveMapCenter.mockReset().mockResolvedValue({ code: 0, message: "" });
    api.listDeviceStatusEvents.mockReset().mockResolvedValue(okList());
    api.listDeviceSubscriptions.mockReset().mockResolvedValue(okList());
    api.listMaintenanceOperations.mockReset().mockResolvedValue(okList());
    api.listFirmwareUpgrades.mockReset().mockResolvedValue(okList());
  });

  afterEach(() => {
    window.localStorage.clear();
    vi.useRealTimers();
    vi.unstubAllGlobals();
  });

  it.each([
    { ptzType: 1, name: "球机" },
    { ptzType: 3, name: "固定枪机" },
    { ptzType: 7, name: "多目分割通道" }
  ])("只读账号显示设备上报的摄像头类型 $ptzType：$name", async ({ ptzType, name }) => {
    vi.mocked(getDictItemsByDictCodeAPI).mockResolvedValue({
      code: 0,
      message: "",
      data: { list: [{ id: ptzType, dictId: 1, value: String(ptzType), name, status: 1 }] }
    });
    api.listChannels.mockResolvedValue(okList(1, [{ ...coordinatedChannel, ptzType }]));
    const wrapper = mountPage();
    try {
      await flushPromises();
      await wrapper.get('[data-asset-kind="channel"]').trigger("click");
      await flushPromises();

      expect(wrapper.get(".card-view").text()).toContain(name);
      expect(getDictItemsByDictCodeAPI).toHaveBeenCalledWith("ptz_type");
      expect(wrapper.find(".channel-card-inline-select").exists()).toBe(false);
      expect(api.updateChannel).not.toHaveBeenCalled();
    } finally {
      wrapper.unmount();
    }
  });

  it.each(["门岗", ""])("编辑通道只保留五项，保存别名 %j 不提交其他配置", async alias => {
    user.account.permissions = ["gb28181:device:view", "gb28181:channel:edit", "gb28181:channel:stream-transport:update"];
    const channel = {
      ...coordinatedChannel,
      deviceId: "34020000002000000031",
      alias: "原别名",
      manufacturer: "测试厂商",
      model: "IPC-01",
      ptzType: 3,
      streamTransport: "TCP-Passive",
      onDemandLive: false
    };
    api.listChannels.mockResolvedValue(okList(1, [channel]));
    api.updateChannel.mockResolvedValue({ code: 0, message: "" });
    api.updateChannelStreamTransport.mockResolvedValue({ code: 0, message: "" });
    const wrapper = mountPage();
    await flushPromises();
    await wrapper.get('[data-asset-kind="channel"]').trigger("click");
    await flushPromises();
    await wrapper.get('[aria-label="编辑通道"]').trigger("click");

    const modal = wrapper.get('[title="编辑通道"]');
    expect(modal.findAll("[label]").map(item => item.attributes("label"))).toEqual([
      "通道编号",
      "所属设备",
      "通道名称",
      "通道别名",
      "厂商型号"
    ]);
    expect(modal.findAll("input").map(input => ({ value: input.element.value, disabled: input.element.disabled }))).toEqual([
      { value: channel.channelId, disabled: true },
      { value: channel.deviceId, disabled: true },
      { value: channel.name, disabled: true },
      { value: "原别名", disabled: false },
      { value: "测试厂商 / IPC-01", disabled: true }
    ]);
    await modal.get('[label="通道别名"] input').setValue(alias);
    const otherConfig = {
      ptzType: 6,
      streamTransport: "UDP",
      onDemandLive: true,
      longitude: 117.1,
      latitude: 36.7,
      positionSource: "mobile"
    };
    // 模拟弹窗打开后外部配置已更新，保存别名不能用表单旧值覆盖它们。
    Object.assign(channel, otherConfig);
    await modal
      .findAll("button")
      .find(button => button.text() === "保存")!
      .trigger("click");
    await flushPromises();
    expect(api.updateChannel).toHaveBeenCalledExactlyOnceWith(channel.id, { alias });
    expect(api.updateChannelStreamTransport).not.toHaveBeenCalled();
    expect(channel).toMatchObject({ alias, ...otherConfig });
    expect(modal.attributes("visible")).toBe("false");
    wrapper.unmount();
  });

  it("编辑通道保存失败时保留别名草稿和原数据", async () => {
    user.account.permissions = ["gb28181:device:view", "gb28181:channel:edit"];
    const channel = { ...coordinatedChannel, deviceId: "34020000002000000031", alias: "原别名" };
    api.listChannels.mockResolvedValue(okList(1, [channel]));
    api.updateChannel.mockResolvedValue({ code: 1, message: "保存失败" });
    const wrapper = mountPage();
    await flushPromises();
    await wrapper.get('[data-asset-kind="channel"]').trigger("click");
    await flushPromises();
    await wrapper.get('[aria-label="编辑通道"]').trigger("click");
    const modal = wrapper.get('[title="编辑通道"]');
    await modal.get('[label="通道别名"] input').setValue("新别名");
    await modal
      .findAll("button")
      .find(button => button.text() === "保存")!
      .trigger("click");
    await flushPromises();
    expect(channel.alias).toBe("原别名");
    expect(modal.attributes("visible")).toBe("true");
    expect(modal.get<HTMLInputElement>('[label="通道别名"] input').element.value).toBe("新别名");
    wrapper.unmount();
  });

  it("通道配置随列表刷新同步上下线状态，不重建当前工作区", async () => {
    user.account.permissions = ["gb28181:device:view", "gb28181:ptz:view"];
    const channel = { ...coordinatedChannel, deviceId: "34020000002000000031", status: 0 };
    api.listChannels.mockResolvedValue(okList(1, [channel]));
    const wrapper = mountPage();
    await flushPromises();
    await wrapper.get('[data-asset-kind="channel"]').trigger("click");
    await flushPromises();
    await wrapper.get('[aria-label="通道操作"]').trigger("click");
    await flushPromises();
    const workspace = wrapper.findComponent({ name: "ChannelConfigWorkspace" });
    const workspaceVm = workspace.vm;
    expect(workspace.props("online")).toBe(false);

    for (const status of [1, 0]) {
      api.listChannels.mockResolvedValue(okList(1, [{ ...channel, status }]));
      await vi.advanceTimersByTimeAsync(10_000);
      await flushPromises();
      expect(workspace.props("online")).toBe(status === 1);
      expect(workspace.props("channelOptions")).toEqual([expect.objectContaining({ online: status === 1 })]);
      expect(wrapper.get(".channel-config-online").text()).toBe(status === 1 ? "在线" : "离线");
      expect(wrapper.findComponent({ name: "ChannelConfigWorkspace" }).vm).toBe(workspaceVm);
    }
    wrapper.unmount();
  });

  it("列表不显示工作区提示，选择设备后保留设备信息和操作", async () => {
    const wrapper = mountPage();
    await flushPromises();
    expect(wrapper.find(".channel-workspace-header").exists()).toBe(false);
    await wrapper.get('[data-asset-kind="channel"]').trigger("click");
    await flushPromises();
    expect(wrapper.find(".channel-workspace-header").exists()).toBe(false);
    await wrapper.get('[data-testid="select-device-a"]').trigger("click");
    await flushPromises();
    const header = wrapper.get(".channel-workspace-header");
    expect(header.text()).toContain("园区 NVR");
    expect(header.text()).toContain("设备详情");
    await wrapper.get('[data-asset-kind="device"]').trigger("click");
    await flushPromises();
    expect(wrapper.find(".channel-workspace-header").exists()).toBe(false);
    wrapper.unmount();
  });

  it("keeps frequent device actions visible and secondary actions in the more menu", async () => {
    const wrapper = mountPage();
    await flushPromises();
    await wrapper.get('[data-testid="select-device-a"]').trigger("click");
    await flushPromises();
    const actions = wrapper.get(".device-context-actions");
    // 首项是「返回设备列表」：从树/卡片/表格进到某台设备的通道时都会留快照，所以它常驻在第一格。
    expect(actions.findAll(".device-action").map(button => button.text())).toEqual([
      "返回设备列表",
      "设备详情",
      "刷新目录",
      "运行监控",
      "更多"
    ]);
    expect(actions.find('[aria-label="设备更多操作"]').exists()).toBe(true);
    expect(actions.findAll("button:not(.device-action)").map(button => button.text())).toEqual([
      "订阅管理",
      "编辑设备",
      "固件升级",
      "设备重启",
      "维护记录",
      "删除设备"
    ]);
    expect(
      actions
        .findAll("button")
        .find(button => button.text() === "删除设备")!
        .attributes("disabled")
    ).toBeDefined();
    wrapper.unmount();
  });

  it("没有历史偏好时默认选中卡片视图", async () => {
    api.listDevices.mockResolvedValue(okList(32, []));
    const wrapper = mountPage();
    await flushPromises();

    const cardButton = wrapper.get('[aria-label="卡片视图"]');
    expect(cardButton.attributes("aria-pressed")).toBe("true");
    expect(wrapper.find(".card-view").exists()).toBe(true);
    expect(lastDevicePageRequest()).toMatchObject({ page: 1, pageSize: 12 });
    expect(lastDevicePageRequest()).not.toHaveProperty("sort");
    expect(wrapper.get(".card-pagination").attributes("data-page-size-options")).toContain("9");
    wrapper.unmount();
  });

  it("keeps device asset type while switching directory views and selecting directory nodes", async () => {
    const wrapper = mountPage();
    await flushPromises();
    const channelCallsBefore = api.listChannels.mock.calls.length;

    // 业务分组是唯一的例外（只有目录和通道，没有设备节点），单独用例覆盖；
    // 行政区划 / 部门目录必须保持"切视图不改你在看什么"。
    for (const view of ["department", "administrative"]) {
      await wrapper.get(`[data-testid="directory-${view}"]`).trigger("click");
      await flushPromises();
      expect(wrapper.get('[data-asset-kind="device"]').classes()).toContain("active");
      expect(lastDevicePageRequest()).toMatchObject({ page: 1, pageSize: 12 });
    }

    await wrapper.get('[data-testid="select-directory"]').trigger("click");
    await flushPromises();
    expect(wrapper.get('[data-asset-kind="device"]').classes()).toContain("active");
    expect(lastDevicePageRequest()).toMatchObject({
      directoryView: "administrative",
      directoryKey: "administrative:test-root"
    });
    expect(api.listChannels).toHaveBeenCalledTimes(channelCallsBefore);

    await wrapper.get('[data-testid="select-device-a"]').trigger("click");
    await flushPromises();
    expect(wrapper.get('[data-asset-kind="channel"]').classes()).toContain("active");
    expect(api.listChannels.mock.calls.at(-1)?.[0]).toMatchObject({ deviceId: "34020000002000000031" });
    wrapper.unmount();
  });

  it("业务分组视图强制按通道渲染，离开时还回原来的设备视图", async () => {
    const wrapper = mountPage();
    await flushPromises();
    const channelCallsBefore = api.listChannels.mock.calls.length;

    // 业务分组树里只有目录和通道，选目录若仍按「设备」渲染，会得到一张
    // 挂着目录名的上级平台设备卡片。
    await wrapper.get('[data-testid="directory-business"]').trigger("click");
    await flushPromises();
    expect(wrapper.get('[data-asset-kind="channel"]').classes()).toContain("active");
    expect(api.listChannels.mock.calls.length).toBeGreaterThan(channelCallsBefore);

    await wrapper.get('[data-testid="select-directory"]').trigger("click");
    await flushPromises();
    expect(wrapper.get('[data-asset-kind="channel"]').classes()).toContain("active");

    // 切回部门目录要还原成设备视图，不能被业务分组"带跑偏"。
    await wrapper.get('[data-testid="directory-department"]').trigger("click");
    await flushPromises();
    expect(wrapper.get('[data-asset-kind="device"]').classes()).toContain("active");
    expect(lastDevicePageRequest()).toMatchObject({ page: 1, pageSize: 12 });
    wrapper.unmount();
  });

  it("returns from a device card to the exact device-list page and filters", async () => {
    api.listDevices.mockResolvedValue(
      okList(150, [
        {
          id: 31,
          deviceId: "34020000002000000031",
          name: "园区 NVR",
          online: true,
          status: 1,
          channelCount: 4,
          channelOnlineCount: 3
        }
      ])
    );
    const wrapper = mountPage();
    await flushPromises();

    await wrapper.get('[aria-label="搜索设备名称或通道名称或编码"]').setValue("门口");
    await wrapper.get('[aria-label="搜索设备名称或通道名称或编码"]').trigger("keydown.enter");
    await wrapper.get('[data-testid="select-online"]').trigger("click");
    await flushPromises();
    await wrapper.get('[data-testid="directory-department"]').trigger("click");
    await flushPromises();
    await wrapper.get('[data-testid="select-directory"]').trigger("click");
    await flushPromises();
    await wrapper.get('[data-testid="go-page-10"]').trigger("click");
    await flushPromises();

    expect(lastDevicePageRequest()).toMatchObject({
      q: "门口",
      status: "online",
      directoryView: "department",
      directoryKey: "department:test-root",
      page: 10,
      pageSize: 12
    });
    await wrapper.get("article.device-summary-card").trigger("dblclick");
    await flushPromises();
    expect(wrapper.find('[aria-label="返回设备列表"]').exists()).toBe(true);
    const returnChip = wrapper.get('.filter-chips [aria-label="返回设备列表"]');
    expect(returnChip.classes()).toContain("device-drilldown-chip");
    expect(wrapper.find('[aria-label="清除所属设备筛选"]').exists()).toBe(false);
    expect(wrapper.find(".clear-all").exists()).toBe(false);
    expect(api.listChannels.mock.calls.at(-1)?.[0]).toMatchObject({ deviceId: "34020000002000000031" });

    await returnChip.trigger("click");
    await flushPromises();
    await vi.advanceTimersByTimeAsync(500);
    await flushPromises();
    expect(wrapper.get('[data-asset-kind="device"]').classes()).toContain("active");
    expect(lastDevicePageRequest()).toMatchObject({
      q: "门口",
      status: "online",
      directoryView: "department",
      directoryKey: "department:test-root",
      page: 10,
      pageSize: 12
    });
    expect(wrapper.get('[data-testid="directory-department"]')).toBeTruthy();
    wrapper.unmount();
  });

  it("从左侧设备树进入通道与卡片入口一致：给的是返回原设备列表，不是清除筛选", async () => {
    api.listDevices.mockResolvedValue(
      okList(150, [
        {
          id: 31,
          deviceId: "34020000002000000031",
          name: "园区 NVR",
          online: true,
          status: 1,
          channelCount: 4,
          channelOnlineCount: 3
        }
      ])
    );
    const wrapper = mountPage();
    await flushPromises();
    await wrapper.get('[data-testid="select-online"]').trigger("click");
    await flushPromises();
    await wrapper.get('[data-testid="go-page-10"]').trigger("click");
    await flushPromises();

    wrapper.findComponent({ name: "DirectoryPanel" }).vm.$emit("deviceSelect", {
      id: 31,
      name: "园区 NVR",
      alias: "",
      deviceId: "34020000002000000031",
      online: true
    });
    await flushPromises();

    // 与设备卡片双击进入后同一套界面：能返回原页，而不是一个会把页码和筛选一起清掉的 X。
    expect(wrapper.find('[aria-label="返回设备列表"]').exists()).toBe(true);
    expect(wrapper.find('[aria-label="清除所属设备筛选"]').exists()).toBe(false);
    expect(wrapper.find(".clear-all").exists()).toBe(false);
    expect(api.listChannels.mock.calls.at(-1)?.[0]).toMatchObject({ deviceId: "34020000002000000031" });

    await wrapper.get('.filter-chips [aria-label="返回设备列表"]').trigger("click");
    await flushPromises();
    await vi.advanceTimersByTimeAsync(500);
    await flushPromises();
    expect(wrapper.get('[data-asset-kind="device"]').classes()).toContain("active");
    expect(lastDevicePageRequest()).toMatchObject({ status: "online", page: 10, pageSize: 12 });
    wrapper.unmount();
  });

  it("双击通道页空白处回到设备列表（和双击卡片进入对称）", async () => {
    api.listDevices.mockResolvedValue(
      okList(1, [
        {
          id: 31,
          deviceId: "34020000002000000031",
          name: "园区 NVR",
          online: true,
          status: 1,
          channelCount: 1,
          channelOnlineCount: 1
        }
      ])
    );
    api.listChannels.mockResolvedValue(okList(1, [{ ...coordinatedChannel, deviceId: "34020000002000000031" }]));
    const wrapper = mountPage();
    await flushPromises();
    await wrapper.get("article.device-summary-card").trigger("dblclick");
    await flushPromises();
    expect(wrapper.get('[data-asset-kind="channel"]').classes()).toContain("active");
    expect(wrapper.find('[aria-label="返回设备列表"]').exists()).toBe(true);

    // 页内留白：这里用 content-pane 自身，等价于卡片网格之外的那层底
    await wrapper.get(".content-pane").trigger("dblclick");
    await flushPromises();
    await vi.advanceTimersByTimeAsync(500);
    await flushPromises();

    expect(wrapper.get('[data-asset-kind="device"]').classes()).toContain("active");
    expect(wrapper.find("article.channel-summary-card").exists()).toBe(false);
    wrapper.unmount();
  });

  it("双击空白只挡第二下 mousedown，避免返回后留下整卡选中", async () => {
    // 老板实测：双击空白返回时，浏览器的「双击选词」落到换好的新列表上，整张卡片被选中。
    // 契约：第一下不动（失焦、拖滚动条靠它），第二下吃掉默认行为，卡片上的第二下也不动（可选中复制）。
    api.listDevices.mockResolvedValue(
      okList(1, [
        {
          id: 31,
          deviceId: "34020000002000000031",
          name: "园区 NVR",
          online: true,
          status: 1,
          channelCount: 1,
          channelOnlineCount: 1
        }
      ])
    );
    api.listChannels.mockResolvedValue(okList(1, [{ ...coordinatedChannel, deviceId: "34020000002000000031" }]));
    const wrapper = mountPage();
    await flushPromises();
    await wrapper.get("article.device-summary-card").trigger("dblclick");
    await flushPromises();

    const pane = wrapper.get(".content-pane").element;
    const first = new MouseEvent("mousedown", { bubbles: true, cancelable: true, detail: 1 });
    pane.dispatchEvent(first);
    expect(first.defaultPrevented, "第一下不能被吃：搜索框失焦要靠它").toBe(false);

    const second = new MouseEvent("mousedown", { bubbles: true, cancelable: true, detail: 2 });
    pane.dispatchEvent(second);
    expect(second.defaultPrevented, "第二下要吃掉：它是原生选词的触发点").toBe(true);

    const card = wrapper.get("article.channel-summary-card").element;
    const onCard = new MouseEvent("mousedown", { bubbles: true, cancelable: true, detail: 2 });
    card.dispatchEvent(onCard);
    expect(onCard.defaultPrevented, "卡片上不挡：用户可能想双击选字复制").toBe(false);
    wrapper.unmount();
  });

  it("双击通道卡片只播放，不会顺手把用户退回设备列表", async () => {
    // ⛔ 这条守的是冒泡：卡片 handler 一执行快照就有了，同一次双击再冒到 content-pane，
    //   返回判据立刻成立 —— 不排除卡片就会「刚点播放就退回列表」。
    user.account.permissions = ["gb28181:device:view", "gb28181:play:start"];
    api.listDevices.mockResolvedValue(
      okList(1, [
        {
          id: 31,
          deviceId: "34020000002000000031",
          name: "园区 NVR",
          online: true,
          status: 1,
          channelCount: 1,
          channelOnlineCount: 1
        }
      ])
    );
    api.listChannels.mockResolvedValue(okList(1, [{ ...coordinatedChannel, deviceId: "34020000002000000031" }]));
    const wrapper = mountPage();
    await flushPromises();
    await wrapper.get("article.device-summary-card").trigger("dblclick");
    await flushPromises();

    await wrapper.get("article.channel-summary-card").trigger("dblclick");
    await flushPromises();

    expect(playbackConsoleMock.open).toHaveBeenCalled();
    expect(wrapper.get('[data-asset-kind="channel"]').classes()).toContain("active");
    wrapper.unmount();
  });

  it("clearing channel filters after device drilldown returns to the original device page", async () => {
    api.listDevices.mockResolvedValue(
      okList(150, [{ id: 31, deviceId: "34020000002000000031", name: "园区 NVR", online: true }])
    );
    const wrapper = mountPage();
    await flushPromises();
    await wrapper.get('[data-testid="go-page-10"]').trigger("click");
    await flushPromises();
    await wrapper.get("article.device-summary-card").trigger("dblclick");
    await flushPromises();
    await wrapper.get('[data-testid="select-online"]').trigger("click");
    await flushPromises();
    await wrapper.get(".clear-all").trigger("click");
    await flushPromises();
    expect(wrapper.get('[data-asset-kind="device"]').classes()).toContain("active");
    expect(lastDevicePageRequest()).toMatchObject({ page: 10, pageSize: 12 });
    wrapper.unmount();
  });

  it("discards a pending device-list return snapshot when the user changes the presentation view", async () => {
    api.listDevices.mockResolvedValue(
      okList(1, [
        {
          id: 31,
          deviceId: "34020000002000000031",
          name: "园区 NVR",
          online: true,
          status: 1,
          channelCount: 4,
          channelOnlineCount: 3
        }
      ])
    );
    const wrapper = mountPage();
    await flushPromises();
    await wrapper.get("article.device-summary-card").trigger("dblclick");
    await flushPromises();
    expect(wrapper.find('[aria-label="返回设备列表"]').exists()).toBe(true);

    await wrapper.get('[aria-label="列表视图"]').trigger("click");
    await flushPromises();
    expect(wrapper.find('[aria-label="返回设备列表"]').exists()).toBe(false);
    wrapper.unmount();
  });

  it("满在线设备的通道进度条使用绿色填充状态", async () => {
    api.listDevices.mockResolvedValue(
      okList(1, [
        {
          id: 31,
          deviceId: "34020000002000000031",
          name: "园区 NVR",
          online: true,
          status: 1,
          channelCount: 2,
          channelOnlineCount: 2
        }
      ])
    );

    const wrapper = mountPage();
    await flushPromises();

    const progressBar = wrapper.get(".device-card-channel .progress-bar");
    expect(progressBar.classes()).toContain("healthy");
    expect(progressBar.get(".progress-fill").attributes("style")).toContain("width: 100%");
    wrapper.unmount();
  });

  it("keeps device and channel lists available while directory selection opens the device channel context", async () => {
    const wrapper = mountPage();
    await flushPromises();

    expect(wrapper.find(".asset-kind-switch").exists()).toBe(true);
    expect(wrapper.find('[data-asset-kind="device"]').exists()).toBe(true);
    expect(api.listDevices).toHaveBeenCalled();
    await wrapper.get('[data-asset-kind="channel"]').trigger("click");
    await flushPromises();
    expect(api.listChannels).toHaveBeenCalled();

    expect(wrapper.find('[data-testid="select-device-a"]').exists()).toBe(true);
    await wrapper.get('[data-testid="select-device-a"]').trigger("click");
    await flushPromises();
    expect(api.listChannels).toHaveBeenLastCalledWith(expect.objectContaining({ deviceId: "34020000002000000031" }));
    expect(wrapper.text()).toContain("园区 NVR");

    await wrapper.get('[aria-label="清除所属设备筛选"]').trigger("click");
    await flushPromises();
    expect(api.listChannels.mock.calls.some(([params]) => !params.deviceId && !params.directoryKey && !params.status)).toBe(true);
  });

  it("renders channel cards as visible content rather than inert templates", async () => {
    api.listChannels.mockResolvedValue(
      okList(1, [{ id: 1, channelId: "channel-a", deviceId: "device-a", name: "入口通道", status: 1 }])
    );
    const wrapper = mountPage();
    await flushPromises();
    await wrapper.get('[data-asset-kind="channel"]').trigger("click");
    await flushPromises();
    expect(wrapper.findAll("article.channel-summary-card")).toHaveLength(1);
    expect(wrapper.get("article.channel-summary-card").text()).toContain("入口通道");
    expect(wrapper.find(".card-grid > template").exists()).toBe(false);
    wrapper.unmount();
  });

  it("saves a channel stream choice without changing the current live request", async () => {
    user.account.permissions = ["gb28181:device:view", "gb28181:channel:stream-transport:update"];
    api.listChannels.mockResolvedValue(
      okList(1, [
        {
          id: 1,
          channelId: "channel-a",
          deviceId: "device-a",
          name: "入口",
          status: 1,
          streamId: "live",
          streamIdentification: "stream:0",
          currentStreamIdentification: "stream:0"
        }
      ])
    );
    let resolveSave!: (value: unknown) => void;
    api.updateChannelStreamIdentification.mockReturnValue(
      new Promise(resolve => {
        resolveSave = resolve;
      })
    );
    const wrapper = mountPage();
    await flushPromises();
    await wrapper.get('[data-asset-kind="channel"]').trigger("click");
    await flushPromises();
    const card = wrapper.get("article.channel-summary-card");
    // 一致时不再有任何提示（"已请求所选配置、设备实际码流未确认"那句话 2026-11-16 已按需求删掉，
    // 别再加回来 —— 它对用户没有可操作性）。不一致时的两条提示仍要保留，见下一条用例。
    expect(card.text()).not.toContain("当前直播已请求所选配置");
    expect(card.find(".channel-stream-notice").exists()).toBe(false);
    const select = card
      .findAllComponents({ name: "ASelect" })
      .find((component: any) => component.props("modelValue") === "stream:0");
    expect(select).toBeDefined();
    for (const value of [
      "设备默认",
      "stream:0",
      "stream:1",
      "streamnumber:0",
      "streamnumber:1",
      "streamprofile:0",
      "streamprofile:1",
      "streamMode:MAIN",
      "streamMode:SUB"
    ]) {
      expect(select!.text()).toContain(value);
    }
    select!.vm.$emit("change", "streamMode:SUB");
    select!.vm.$emit("change", "streamMode:SUB");
    await flushPromises();
    expect(api.updateChannelStreamIdentification).toHaveBeenCalledTimes(1);
    expect(api.updateChannelStreamIdentification).toHaveBeenCalledWith(1, "streamMode:SUB");
    expect(select!.props("disabled")).toBe(true);
    resolveSave({ code: 0 });
    await flushPromises();
    expect(select!.props("modelValue")).toBe("streamMode:SUB");
    expect(card.text()).toContain("当前直播未使用所选配置");
    wrapper.unmount();
  });

  it("keeps the selected stream on save failure and hides editing without permission", async () => {
    user.account.permissions = ["gb28181:device:view", "gb28181:channel:stream-transport:update"];
    api.listChannels.mockResolvedValue(
      okList(1, [
        {
          id: 1,
          channelId: "channel-a",
          deviceId: "device-a",
          name: "入口",
          status: 1,
          streamId: "live",
          streamIdentification: "stream:1",
          currentStreamIdentification: null
        }
      ])
    );
    api.updateChannelStreamIdentification.mockResolvedValue({ code: 1, message: "保存失败" });
    const wrapper = mountPage();
    await flushPromises();
    await wrapper.get('[data-asset-kind="channel"]').trigger("click");
    await flushPromises();
    const card = wrapper.get("article.channel-summary-card");
    expect(card.text()).toContain("当前直播请求的码流配置无法确认");
    const select = card
      .findAllComponents({ name: "ASelect" })
      .find((component: any) => component.props("modelValue") === "stream:1");
    expect(select).toBeDefined();
    select!.vm.$emit("change", "");
    await flushPromises();
    expect(select!.props("modelValue")).toBe("stream:1");
    wrapper.unmount();

    user.account.permissions = ["gb28181:device:view"];
    const readonly = mountPage();
    await flushPromises();
    await readonly.get('[data-asset-kind="channel"]').trigger("click");
    await flushPromises();
    expect(readonly.get("article.channel-summary-card").text()).toContain("stream 兼容 · 子码流");
    expect(readonly.get("article.channel-summary-card").findAllComponents({ name: "ASelect" })).toHaveLength(0);
    readonly.unmount();
  });

  it("底图跟随系统主题，换完必须把「正在加载地图」遮罩收掉", async () => {
    window.localStorage.setItem("uvp.gb28181.device-mgmt.view-mode", "map");
    const wrapper = mountPage();
    await flushPromises();
    const view = wrapper.get(".map-view");
    expect(view.attributes("data-basemap")).toBe("light");

    // 1) 手动切换下拉已移除（两套样式只是配色不同、没有卫星），只跟 darkMode 走
    expect(wrapper.find(".map-basemap-select").exists()).toBe(false);

    themeState.darkMode.value = true;
    await flushPromises();
    expect(view.attributes("data-basemap")).toBe("dark");

    // 2) ⛔ 回归点：`.map-state` 是 `inset:0` + 不透明底的整块遮罩，显示条件是
    //    `!mapReady || !mapFirstRender`。早先换底图只挂了 `style.load` 把 mapReady 置 true，
    //    `mapFirstRender` 没人置回 ⇒ 遮罩永远盖着，表现为"换了底图地图没了"。
    mapInstances[0].onceCbs["style.load"]?.();
    await flushPromises();
    expect(wrapper.find(".map-state").exists()).toBe(false);

    themeState.darkMode.value = false;
    await flushPromises();
    expect(view.attributes("data-basemap")).toBe("light");
    mapInstances[0].onceCbs["style.load"]?.();
    await flushPromises();
    expect(wrapper.find(".map-state").exists()).toBe(false);
    wrapper.unmount();
  });

  it("设为默认中心：先在地图上点选、再确认才落库", async () => {
    user.account.permissions = ["*:*:*"];
    window.localStorage.setItem("uvp.gb28181.device-mgmt.view-mode", "map");
    const wrapper = mountPage();
    await flushPromises();
    const map = mapInstances.at(-1)!;

    // 1) 平时点地图不产生任何痕迹（监听常驻，靠标志位判定 —— 这正是不常驻就会漏掉的回归点）
    expect(wrapper.find(".map-center-picker").exists()).toBe(false);
    map.onCbs.click?.({ lngLat: { lng: 117.5, lat: 30.1 } });
    await flushPromises();
    expect(wrapper.find(".map-center-picker").exists()).toBe(false);
    expect(api.saveMapCenter).not.toHaveBeenCalled();

    // 2) 点按钮 = 进入选点态，不是"立刻存当前视野"（这就是被吐槽"别扭"的那一步）
    await wrapper.get(".map-action--center").trigger("click");
    await flushPromises();
    expect(wrapper.get(".map-center-picker").text()).toContain("在地图上点击选择中心点");
    expect(api.saveMapCenter).not.toHaveBeenCalled();
    // 进选点态就先摆一根针在"当前中心"（用户可能只是想把这附近存下来）
    expect(markerInstances).toHaveLength(1);
    expect(markerInstances[0].lngLat).toEqual([116.3974, 39.9093]);

    // 3) 在地图上点一下：读数、选点针、镜头都跟着这个点走
    map.onCbs.click?.({ lngLat: { lng: 117.5, lat: 30.1 } });
    await flushPromises();
    expect(wrapper.get(".map-center-picker__coord").text()).toContain("117.50000");
    expect(markerInstances).toHaveLength(1);
    expect(markerInstances[0].lngLat).toEqual([117.5, 30.1]);
    expect(map.easeToCalls.at(-1)).toMatchObject({ center: [117.5, 30.1] });

    // 4) 确认后才发保存请求，坐标是刚挑的点；退出选点态、摘掉选点针
    await wrapper.get(".map-center-picker__confirm").trigger("click");
    await flushPromises();
    expect(api.saveMapCenter).toHaveBeenCalledTimes(1);
    expect(api.saveMapCenter).toHaveBeenCalledWith(expect.objectContaining({ longitude: 117.5, latitude: 30.1 }));
    expect(wrapper.find(".map-center-picker").exists()).toBe(false);
    expect(markerInstances).toHaveLength(0);
    wrapper.unmount();
  });

  it("选中态按 Esc 直接退出，一颗字节都不落库", async () => {
    user.account.permissions = ["*:*:*"];
    window.localStorage.setItem("uvp.gb28181.device-mgmt.view-mode", "map");
    const wrapper = mountPage();
    await flushPromises();

    await wrapper.get(".map-action--center").trigger("click");
    await flushPromises();
    expect(wrapper.find(".map-center-picker").exists()).toBe(true);

    window.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape" }));
    await flushPromises();
    expect(wrapper.find(".map-center-picker").exists()).toBe(false);
    expect(api.saveMapCenter).not.toHaveBeenCalled();
    // 针和光标一起收干净：留着针下次进来会看见"上一次挑的点"
    expect(markerInstances).toHaveLength(0);
    wrapper.unmount();
  });

  it("forwards the selected device to both map endpoints", async () => {
    // 地图视角的左栏已经换成「可定位通道树」，不再承载"选中某台设备"这个动作；
    // 所以先在列表视角选设备，再切到地图 —— 这正是用户的实际路径。
    window.localStorage.setItem("uvp.gb28181.device-mgmt.view-mode", "list");
    const wrapper = mountPage();
    await flushPromises();
    await wrapper.get('[data-testid="select-device-a"]').trigger("click");
    await flushPromises();
    await wrapper.get('[aria-label="地图视图"]').trigger("click");
    await flushPromises();
    expect(api.listMapMarkers).toHaveBeenLastCalledWith(expect.objectContaining({ deviceId: "34020000002000000031" }));
    expect(api.listMapClusters).toHaveBeenLastCalledWith(expect.objectContaining({ deviceId: "34020000002000000031" }));
    wrapper.unmount();
  });

  it("地图左栏点通道：飞到那个点并弹出点位卡片", async () => {
    window.localStorage.setItem("uvp.gb28181.device-mgmt.view-mode", "map");
    const wrapper = mountPage();
    await flushPromises();
    const map = mapInstances.at(-1)!;
    popupInstances.length = 0;

    await wrapper.get('[data-testid="map-tree-locate"]').trigger("click");
    await flushPromises();

    const flight = map.flyToCalls.at(-1);
    expect(flight.center).toEqual([117.05, 36.685]);
    // 只抬到单点档，不能无条件顶到 maxZoom（用户已经在 18 级看清门牌时点一下会被拉远）
    expect(flight.zoom).toBeGreaterThanOrEqual(16);
    // ⛔ 卡片必须弹出来：坐标由通道自带（视野外的通道在 markers 里查不到）
    expect(popupInstances).toHaveLength(1);
    expect((popupInstances[0].content as HTMLElement).textContent).toContain("巡逻通道");
    wrapper.unmount();
  });

  it("地图左栏点设备：多个点位用包围盒框住", async () => {
    window.localStorage.setItem("uvp.gb28181.device-mgmt.view-mode", "map");
    const wrapper = mountPage();
    await flushPromises();
    const map = mapInstances.at(-1)!;
    map.fitBoundsCalls.length = 0;

    await wrapper.get('[data-testid="map-tree-focus"]').trigger("click");
    await flushPromises();

    expect(map.fitBoundsCalls).toHaveLength(1);
    expect(map.fitBoundsCalls[0].options).toMatchObject({ padding: 80, maxZoom: 16 });
    wrapper.unmount();
  });

  it("左栏范围下拉复用目录状态，地图查询同步收窄", async () => {
    window.localStorage.setItem("uvp.gb28181.device-mgmt.view-mode", "map");
    const wrapper = mountPage();
    await flushPromises();

    await wrapper.get('[data-testid="map-tree-scope"]').trigger("click");
    await flushPromises();

    expect(api.listMapMarkers).toHaveBeenLastCalledWith(
      expect.objectContaining({ directoryView: "department", directoryKey: "department:dept:3" })
    );
    expect(api.listMapClusters).toHaveBeenLastCalledWith(
      expect.objectContaining({ directoryView: "department", directoryKey: "department:dept:3" })
    );
    wrapper.unmount();
  });

  it("ignores late channel responses after changing device scope", async () => {
    const wrapper = mountPage();
    await flushPromises();
    let resolveOld!: (value: any) => void;
    api.listChannels.mockImplementation((params: any) =>
      params.deviceId && !params.status
        ? new Promise(resolve => {
            resolveOld = resolve;
          })
        : Promise.resolve(okList(1, [{ id: 2, channelId: "new-channel", name: "全部通道结果" }]))
    );
    await wrapper.get('[data-testid="select-device-a"]').trigger("click");
    // 从设备树进入设备通道后，顶部是「返回设备列表」而不是 X；切到「设备」再切回「通道」
    // 才是换一次 scope（此时 assetKind 已经是 channel，直接点通道页签是空操作）。
    await wrapper.get('[data-asset-kind="device"]').trigger("click");
    await flushPromises();
    await wrapper.get('[data-asset-kind="channel"]').trigger("click");
    await flushPromises();
    resolveOld(okList(1, [{ id: 1, channelId: "old-channel", name: "迟到的设备通道" }]));
    await flushPromises();
    expect(wrapper.text()).toContain("全部通道结果");
    expect(wrapper.text()).not.toContain("迟到的设备通道");
    wrapper.unmount();
  });

  it("keeps device and department filtering mutually exclusive", async () => {
    const wrapper = mountPage();
    await flushPromises();
    await wrapper.get('[data-testid="select-device-a"]').trigger("click");
    await flushPromises();
    const directory = wrapper.findComponent({ name: "DirectoryPanel" });
    directory.vm.$emit("update:modelValue", {
      view: "department",
      selectedKey: { administrative: null, department: "department:dept:3", business: null }
    });
    directory.vm.$emit("select", { key: "department:dept:3", name: "园区", type: "organization", readOnly: true });
    await flushPromises();
    expect(api.listChannels).toHaveBeenLastCalledWith(
      expect.objectContaining({ directoryView: "department", directoryKey: "department:dept:3" })
    );
    expect(api.listChannels.mock.calls.at(-1)?.[0].deviceId).toBeUndefined();
    directory.vm.$emit("deviceSelect", {
      id: 31,
      name: "园区 NVR",
      alias: "",
      deviceId: "34020000002000000031",
      online: true
    });
    await flushPromises();
    expect(api.listChannels).toHaveBeenLastCalledWith(expect.objectContaining({ deviceId: "34020000002000000031" }));
    expect(api.listChannels.mock.calls.at(-1)?.[0].directoryKey).toBeUndefined();
    // 设备树入口现在和卡片入口一致：顶部是「返回设备列表」。放弃设备口径要切「设备」页签，
    // 再切回「通道」——此时 assetKind 已是 channel，直接点通道页签不会触发重新加载。
    await wrapper.get('[data-asset-kind="device"]').trigger("click");
    await flushPromises();
    await wrapper.get('[data-asset-kind="channel"]').trigger("click");
    await flushPromises();
    expect(api.listChannels.mock.calls.some(([params]) => !params.deviceId && !params.directoryKey && !params.status)).toBe(true);
    wrapper.unmount();
  });

  it.each(["national", "custom"] as const)("maps legacy %s return snapshots to administrative", async directoryView => {
    routeQuery.returnKey = "device-return";
    window.sessionStorage.setItem(
      "uvp.device-record-return:device-return",
      JSON.stringify({
        version: 1,
        viewMode: "list",
        assetKind: "channel",
        navigationMode: "device",
        selectedDeviceId: 31,
        deviceIdFilter: "34020000002000000031",
        keyword: "入口",
        directoryView,
        directorySelectedKey: `${directoryView}:legacy-selection`,
        page: 2,
        listPageSize: 20,
        cardPageSize: 12
      })
    );
    api.getDevice.mockResolvedValue({
      code: 0,
      data: { id: 31, deviceId: "34020000002000000031", name: "返回的设备", online: true }
    });
    const wrapper = mountPage();
    await flushPromises();
    const directory = wrapper.findComponent({ name: "DirectoryPanel" });
    expect(directory.props("modelValue").view).toBe("administrative");
    expect(directory.props("modelValue").selectedKey.administrative).toBeNull();
    expect(api.getDevice).toHaveBeenCalledWith(31);
    expect(wrapper.text()).toContain("返回的设备");
    expect(api.listChannels).toHaveBeenCalledWith(
      expect.objectContaining({ deviceId: "34020000002000000031", q: "入口", page: 2, pageSize: 20 })
    );
    expect(wrapper.find(".asset-kind-switch").exists()).toBe(true);
    wrapper.unmount();
  });

  it("保留用户已保存的列表视图偏好", async () => {
    window.localStorage.setItem("uvp.gb28181.device-mgmt.view-mode", "list");
    const wrapper = mountPage();
    await flushPromises();

    expect(wrapper.get('[aria-label="列表视图"]').attributes("aria-pressed")).toBe("true");
    expect(wrapper.find(".table-view").exists()).toBe(true);
    wrapper.unmount();
  });

  it("defaults to the device list and refreshes statistics for the active asset type", async () => {
    const wrapper = mountPage();
    await flushPromises();

    expect(api.listDevices).toHaveBeenCalledTimes(3); // 主列表 1 + 统计 online/offline 2
    expect(api.listChannels).not.toHaveBeenCalled();
    expect(wrapper.find(".device-management-entry").exists()).toBe(false);
    expect(wrapper.text()).not.toContain("设备管理");
    wrapper.unmount();
  });

  it("includes the current search in online/offline statistics", async () => {
    const wrapper = mountPage();
    await flushPromises();
    await wrapper.get('[data-asset-kind="channel"]').trigger("click");
    await flushPromises();
    api.listChannels.mockClear();

    const search = wrapper.get('[aria-label="搜索设备名称或通道名称或编码"]');
    await search.setValue("门岗");
    await search.trigger("keydown.enter");
    await flushPromises();

    expect(api.listChannels).toHaveBeenCalledWith(expect.objectContaining({ status: "online", q: "门岗" }));
    expect(api.listChannels).toHaveBeenCalledWith(expect.objectContaining({ status: "offline", q: "门岗" }));
    wrapper.unmount();
  });

  it("#6 单个统计请求失败不拖累另一个", async () => {
    // 按 status 参数区分,不依赖调用顺序(主列表无 status)
    api.listChannels.mockImplementation(async (params: { status?: string }) => {
      if (params?.status === "online") throw new Error("online count down");
      if (params?.status === "offline") return okList(7);
      return okList();
    });

    const wrapper = mountPage();
    await flushPromises();
    await wrapper.get('[data-asset-kind="channel"]').trigger("click");
    await flushPromises();

    expect(wrapper.text()).toContain("离线 7");
    wrapper.unmount();
  });

  it("#3a 未销毁时 12s 兜底把底图标记为超时", async () => {
    window.localStorage.setItem("uvp.gb28181.device-mgmt.view-mode", "map");
    const wrapper = mountPage();
    await flushPromises();

    // FakeMap 同步触发 load → 12s 兜底定时器已挂
    expect(vi.getTimerCount()).toBeGreaterThan(0);

    vi.advanceTimersByTime(12000);
    await flushPromises();
    expect(wrapper.text()).toContain("底图加载超时");
    wrapper.unmount();
  });

  it("#3b 销毁地图清除仍挂起的 12s 兜底定时器", async () => {
    window.localStorage.setItem("uvp.gb28181.device-mgmt.view-mode", "map");
    const wrapper = mountPage();
    await flushPromises();

    // 兜底定时器尚挂起时:先推进 800ms,让一次性 resize rAF 与 750ms ring 动画
    // 自然结束,此时仍有地图兜底和自动刷新倒计时两个 timer
    vi.advanceTimersByTime(800);
    await flushPromises();
    expect(vi.getTimerCount()).toBeGreaterThan(1);

    wrapper.unmount();
    // destroyMap 和自动刷新都必须清理,不能留跨实例存活
    expect(vi.getTimerCount()).toBe(0);

    vi.advanceTimersByTime(12000);
    await flushPromises();
    expect(vi.getTimerCount()).toBe(0);
  });

  it("passes top resource filters to the tree and refreshes it manually", async () => {
    const wrapper = mountPage();
    await flushPromises();
    await wrapper.get('[aria-label="搜索设备名称或通道名称或编码"]').setValue(" Gate ");
    await wrapper.get('[data-asset-kind="channel"]').trigger("click");
    await flushPromises();
    const directory = wrapper.findComponent({ name: "DirectoryPanel" });
    expect(directory.props("resourceFilter")).toMatchObject({ assetKind: "channel", q: "Gate" });
    await wrapper.get('[data-testid="refresh-control"]').trigger("click");
    expect(directory.vm.refresh).toHaveBeenCalled();
    wrapper.unmount();
  });

  it("shows a 10-second countdown and refreshes the current view automatically", async () => {
    const wrapper = mountPage();
    await flushPromises();
    await wrapper.get('[data-asset-kind="channel"]').trigger("click");
    await flushPromises();

    const refresh = wrapper.get("[data-testid='refresh-control']");
    expect(refresh.text()).toContain("10s");
    const initialChannelCalls = api.listChannels.mock.calls.length;

    await vi.advanceTimersByTimeAsync(1000);
    expect(refresh.text()).toContain("9s");

    await vi.advanceTimersByTimeAsync(9000);
    await flushPromises();
    expect(api.listChannels.mock.calls.length).toBeGreaterThan(initialChannelCalls);
    expect(wrapper.findComponent({ name: "DirectoryPanel" }).vm.sync).toHaveBeenCalled();
    expect(refresh.text()).toContain("10s");
    wrapper.unmount();
  });

  it("翻页时给可见 loading，10 秒自动刷新只转按钮不盖内容", async () => {
    api.listDevices.mockResolvedValue(okList(150, [pagedDevice]));
    const wrapper = mountPage();
    await flushPromises();
    expect(wrapper.find(".card-grid-loading").exists()).toBe(false);

    // 用户主动翻页：这一轮必须看得见"在加载"
    const paging = deferred<unknown>();
    api.listDevices.mockReturnValueOnce(paging.promise);
    await wrapper.get('[data-testid="go-page-10"]').trigger("click");
    await nextTick();
    expect(wrapper.find(".card-grid-loading").exists()).toBe(true);
    paging.resolve(okList(150, [pagedDevice]));
    await flushPromises();
    expect(wrapper.find(".card-grid-loading").exists()).toBe(false);

    // 10 秒自动刷新：请求确实在飞，但不能把卡片盖住（用户可能正在点按钮）
    const auto = deferred<unknown>();
    api.listDevices.mockReturnValue(auto.promise);
    await vi.advanceTimersByTimeAsync(10_000);
    await nextTick();
    expect(api.listDevices.mock.calls.length).toBeGreaterThan(0);
    expect(wrapper.find(".card-grid-loading").exists()).toBe(false);
    expect(wrapper.get("[data-testid='refresh-control']").html()).toContain("spin");
    auto.resolve(okList(150, [pagedDevice]));
    await flushPromises();
    expect(wrapper.find(".card-grid-loading").exists()).toBe(false);
    wrapper.unmount();
  });

  it("逛一圈地图再回来，视角还是原来的设备视角", async () => {
    api.listDevices.mockResolvedValue(okList(150, [pagedDevice]));
    const wrapper = mountPage();
    await flushPromises();
    expect(wrapper.get('[data-asset-kind="device"]').classes()).toContain("active");

    await wrapper.get('[aria-label="地图视图"]').trigger("click");
    await flushPromises();
    expect(wrapper.find(".map-view").exists()).toBe(true);

    // 地图只按通道打点、进去会被强制切成通道视角，但回来不能带着走
    await wrapper.get('[aria-label="卡片视图"]').trigger("click");
    await flushPromises();
    expect(wrapper.get('[data-asset-kind="device"]').classes()).toContain("active");
    expect(lastDevicePageRequest()).toMatchObject({ page: 1, pageSize: 12 });
    wrapper.unmount();
  });

  it("本来就是通道视角时，进地图再回来仍停在自己选的通道视角", async () => {
    api.listDevices.mockResolvedValue(okList(150, [pagedDevice]));
    api.listChannels.mockResolvedValue(okList(1, []));
    const wrapper = mountPage();
    await flushPromises();

    await wrapper.get('[data-asset-kind="channel"]').trigger("click");
    await flushPromises();
    expect(wrapper.get('[data-asset-kind="channel"]').classes()).toContain("active");

    await wrapper.get('[aria-label="地图视图"]').trigger("click");
    await flushPromises();
    await wrapper.get('[aria-label="列表视图"]').trigger("click");
    await flushPromises();
    expect(wrapper.get('[data-asset-kind="channel"]').classes()).toContain("active");
    wrapper.unmount();
  });

  it("从某台设备的通道列表进地图，切回卡片仍看这台设备的通道", async () => {
    api.listDevices.mockResolvedValue(okList(150, [pagedDevice]));
    const wrapper = mountPage();
    await flushPromises();

    await wrapper.get('[data-testid="select-device-a"]').trigger("click");
    await flushPromises();
    expect(wrapper.get('[data-asset-kind="channel"]').classes()).toContain("active");

    // 上下文是"这台设备的通道"，逛一圈地图回来不能掰成全网设备列表
    await wrapper.get('[aria-label="地图视图"]').trigger("click");
    await flushPromises();
    await wrapper.get('[aria-label="卡片视图"]').trigger("click");
    await flushPromises();
    expect(wrapper.get('[data-asset-kind="channel"]').classes()).toContain("active");
    expect(api.listChannels.mock.calls.at(-1)?.[0]).toMatchObject({ deviceId: "34020000002000000031" });
    wrapper.unmount();
  });

  it("切换设备立即刷新该设备通道统计", async () => {
    const wrapper = mountPage();
    await flushPromises();
    api.listChannels.mockClear();

    await wrapper.get('[data-testid="select-device-a"]').trigger("click");
    await flushPromises();

    // 主列表 1 次 + 统计 online/offline 2 次
    expect(api.listChannels).toHaveBeenCalledTimes(3);
    wrapper.unmount();
  });
  it("opens each device context action directly and preserves upgrade interlock after closing", async () => {
    user.account.permissions = ["*:*:*"];
    window.localStorage.setItem("uvp.gb28181.device-mgmt.view-mode", "card");
    const device = {
      id: 31,
      deviceId: "34020000002000000031",
      name: "北门录像机",
      online: true,
      channelCount: 8,
      channelOnlineCount: 0,
      firmware: "v1",
      effectiveVersion: "2022"
    };
    api.listDevices.mockResolvedValue(okList(1, [device]));
    api.getDevice.mockResolvedValue({ code: 0, data: device });
    const wrapper = mountPage();
    await flushPromises();
    await wrapper.get('[data-testid="select-device-a"]').trigger("click");
    await flushPromises();
    await wrapper
      .findAll("button")
      .find(option => option.text() === "固件升级")!
      .trigger("click");
    await flushPromises();
    const upgrade = wrapper.findComponent({ name: "DeviceFirmwareUpgradeDialog" });
    expect(upgrade.props("visible")).toBe(true);
    const operation = { operationId: "upgrade-31", deviceId: 31, status: "accepted", firmware: "v2" };
    upgrade.vm.$emit("operationUpdated", operation);
    upgrade.vm.$emit("update:visible", false);
    api.listFirmwareUpgrades.mockResolvedValue(okList(1, [operation]));
    await flushPromises();
    expect(wrapper.text()).toContain("升级处理中");
    await wrapper
      .findAll("button")
      .find(option => option.text() === "设备重启")!
      .trigger("click");
    await flushPromises();
    const reboot = wrapper.findComponent({ name: "DeviceRebootDialog" });
    expect(reboot.props("visible")).toBe(true);
    expect(reboot.props("blockedReason")).toContain("升级");
    expect(upgrade.props("visible")).toBe(false);
    reboot.vm.$emit("viewRecords", "reboot-31");
    await flushPromises();
    const records = wrapper.findComponent({ name: "DeviceMaintenanceRecordsDialog" });
    expect(records.props("visible")).toBe(true);
    expect(records.props("initialType")).toBe("reboot");
    expect(records.props("operationId")).toBe("reboot-31");
    expect(reboot.props("visible")).toBe(false);
    wrapper.unmount();
  });

  // ── 地图点位可见性(2026-09-21)───────────────────────────────────────────
  // 现象:只有一个通道带坐标、且该坐标落在默认视野(北京 zoom10)之外时,
  // 地图上什么都看不到。根因是"首轮按视野查询"与"自动定位被 gate 在非空列表上"
  // 构成的死锁:数据在视野外 ⇒ 列表空 ⇒ 不 fit ⇒ 视野不动 ⇒ 数据永远进不了视野。

  it("首轮不按视野过滤,拿到数据后自动定位,随后恢复按视野查询", async () => {
    window.localStorage.setItem("uvp.gb28181.device-mgmt.view-mode", "map");
    api.listMapMarkers.mockReset().mockResolvedValue(okList(1, [coordinatedChannel]));

    const wrapper = mountPage();
    await flushPromises();

    // 首轮查询必须不带视野参数,否则视野外的点位永远查不出来
    const first = api.listMapMarkers.mock.calls[0][0] as Record<string, unknown>;
    expect(first.minLat).toBeUndefined();
    expect(first.maxLat).toBeUndefined();
    expect(first.minLng).toBeUndefined();
    expect(first.maxLng).toBeUndefined();

    // 拿到数据就必须定位,否则点永远进不了视野
    const map = mapInstances[0];
    expect(map.fitBoundsCalls).toHaveLength(1);

    // 定位完成(moveend)后要回到按视野查询,不能每轮都退化成全量
    map.onCbs.moveend?.();
    await flushPromises();
    const calls = api.listMapMarkers.mock.calls;
    const afterFit = calls[calls.length - 1][0] as Record<string, unknown>;
    expect(afterFit.minLat).toBe(39.3);
    expect(afterFit.maxLat).toBe(40.5);
    expect(afterFit.minLng).toBe(115.4);
    expect(afterFit.maxLng).toBe(117.4);

    wrapper.unmount();
  });

  it("单点自动定位钳到街区级,不会一路顶到 maxZoom", async () => {
    window.localStorage.setItem("uvp.gb28181.device-mgmt.view-mode", "map");
    api.listMapMarkers.mockReset().mockResolvedValue(okList(1, [coordinatedChannel]));

    const wrapper = mountPage();
    await flushPromises();

    // 单点视野是退化矩形,不钳制会顶到 mapMaxZoom(22) 直接落到街景级;
    // 但上限又必须高于"单点标记渲染阈值"(14),否则定位完反而看不到点。
    expect(mapInstances[0].fitBoundsCalls[0].options.maxZoom).toBe(16);
    wrapper.unmount();
  });

  it("落单的通道在低 zoom 也直接画标记点,不画写着 1 的气泡", async () => {
    window.localStorage.setItem("uvp.gb28181.device-mgmt.view-mode", "map");
    api.listMapMarkers.mockReset().mockResolvedValue(okList(1, [coordinatedChannel]));
    api.listMapClusters.mockReset().mockResolvedValue({
      code: 0,
      message: "",
      data: {
        clusters: [
          clusterOf({
            centerLat: 36.662311,
            centerLng: 116.995036,
            count: 1,
            onlineCount: 1,
            single: {
              id: 3539,
              channelId: "34020000001320000010",
              deviceId: "34020000002000000001",
              name: "后置摄像头",
              status: 1
            }
          })
        ]
      }
    });

    const wrapper = mountPage();
    await flushPromises();
    const map = mapInstances[0];

    map.zoomValue = 12;
    map.onCbs.moveend?.();
    await flushPromises();

    // 行业惯例(Leaflet.markercluster / Supercluster / 高德):count==1 不聚合。
    // 让唯一那路通道顶着一个写着 "1" 的气泡,用户会以为平台聚合了一个不该聚合的东西,
    // 而且点它只会放大 —— 观感就是"点了这个数字之后标记点没了"。
    expect(markerInstances.map(instance => instance.element.className)).toEqual(["map-channel-marker online"]);
    const icon = markerInstances[0].element.querySelector(".map-channel-pip");
    expect(icon).not.toBeNull();

    wrapper.unmount();
    expect(icon?.innerHTML).toBe("");
  });

  it("低 zoom 多路画聚合气泡,高 zoom 只画标记点,两者互斥", async () => {
    window.localStorage.setItem("uvp.gb28181.device-mgmt.view-mode", "map");
    api.listMapMarkers.mockReset().mockResolvedValue(okList(1, [coordinatedChannel]));
    api.listMapClusters.mockReset().mockResolvedValue({
      code: 0,
      message: "",
      data: {
        clusters: [clusterOf({ centerLat: 36.6623, centerLng: 116.995, count: 3, onlineCount: 2, onlineRate: 2 / 3 })]
      }
    });

    const wrapper = mountPage();
    await flushPromises();
    const map = mapInstances[0];

    // 低 zoom:多路通道画聚合气泡
    map.zoomValue = 12;
    map.onCbs.moveend?.();
    await flushPromises();
    expect(markerInstances.map(instance => instance.element.className)).toEqual(["map-cluster-marker"]);

    // 高 zoom:换成通道标记点,不能再叠一层气泡(同屏两种呈现就是"互斥"要挡的事)
    map.zoomValue = 16;
    map.onCbs.moveend?.();
    await flushPromises();
    expect(markerInstances.map(instance => instance.element.className)).toEqual(["map-channel-marker online"]);

    wrapper.unmount();
  });

  it("点击地图上的通道标记点：先顶到最大层级，动画落位后才弹卡片", async () => {
    window.localStorage.setItem("uvp.gb28181.device-mgmt.view-mode", "map");
    api.listMapMarkers.mockReset().mockResolvedValue(okList(1, [coordinatedChannel]));
    api.listMapClusters.mockReset().mockResolvedValue({ code: 0, message: "", data: { clusters: [] } });

    const wrapper = mountPage();
    await flushPromises();
    const map = mapInstances[0];

    map.zoomValue = 16;
    map.onCbs.moveend?.();
    await flushPromises();
    expect(markerInstances).toHaveLength(1);

    // 飞行中不落位：验证"卡片不许抢在缩放前面弹出来"这条顺序契约
    popupInstances.length = 0;
    const flights: Array<{ center: [number, number]; zoom: number }> = [];
    map.flyTo = (options: { center: [number, number]; zoom: number }) => flights.push(options);
    (markerInstances[0].element as HTMLElement).click();
    await flushPromises();

    expect(flights).toHaveLength(1);
    // 顶到最大层级(22)，并把镜头对到点位上
    expect(flights[0]).toMatchObject({ center: [116.995036, 36.662311], zoom: 22 });
    expect(popupInstances).toHaveLength(0);

    // 动画结束(真实 MapLibre 发 moveend) → 卡片才出现
    map.finishFlight();
    await flushPromises();
    expect(popupInstances).toHaveLength(1);
    expect((popupInstances[0].content as HTMLElement).textContent).toContain("后置摄像头");

    // 已经在最大层级时不再飞一趟，直接弹卡片
    popupInstances.length = 0;
    map.zoomValue = 22;
    map.onCbs.moveend?.();
    await flushPromises();
    expect(markerInstances).toHaveLength(1);
    flights.length = 0;
    (markerInstances[0].element as HTMLElement).click();
    await flushPromises();
    expect(flights).toHaveLength(0);
    expect(popupInstances).toHaveLength(1);

    wrapper.unmount();
  });

  it("点击分散聚合只放大地图，保留所有成员视野，不弹出通道列表", async () => {
    window.localStorage.setItem("uvp.gb28181.device-mgmt.view-mode", "map");
    api.listMapMarkers.mockReset().mockResolvedValue(okList(1, [coordinatedChannel]));
    api.listMapClusters.mockReset().mockResolvedValue({
      code: 0,
      message: "",
      data: {
        clusters: [
          clusterOf({
            centerLat: 36.6623,
            centerLng: 116.995,
            count: 4,
            minLat: 36.65,
            maxLat: 36.67,
            minLng: 116.98,
            maxLng: 117.01
          })
        ]
      }
    });

    const wrapper = mountPage();
    await flushPromises();
    const map = mapInstances[0];

    const bubbleAt = async (zoom: number) => {
      map.zoomValue = zoom;
      map.onCbs.moveend?.();
      await flushPromises();
      // remove() 会摘掉上一批标记,所以这里拿到的一定是"当前地图上"的那一个
      expect(markerInstances).toHaveLength(1);
      return markerInstances[0].element as HTMLElement;
    };

    // 用包围盒相机展开，不能弹出通道选择列表或把成员裁出视野。
    map.cameraForBoundsZoom = 17.5;
    map.flyToCalls.length = 0;
    (await bubbleAt(10)).click();
    expect(map.flyToCalls[0].zoom).toBe(17.5);
    expect(map.flyToCalls[0].center).toEqual({ lng: 116.99, lat: 36.66 });

    // 点太散时保留所有成员的视野，不能强制抬到 15 级。
    map.cameraForBoundsZoom = 11.2;
    map.flyToCalls.length = 0;
    (await bubbleAt(10)).click();
    expect(map.flyToCalls[0].zoom).toBe(11.2);
    expect(popupInstances).toHaveLength(0);

    wrapper.unmount();
  });

  it.each([0, 0.0001])("最大层级同坐标或相邻通道展开为独立标记，点击标记才显示操作（偏移 %s）", async offset => {
    window.localStorage.setItem("uvp.gb28181.device-mgmt.view-mode", "map");
    const channels = [0, 1, 2].map(index => ({
      ...coordinatedChannel,
      id: 6000 + index,
      channelId: `channel-${index}`,
      deviceId: `device-${index}`,
      longitude: coordinatedChannel.longitude + offset * index
    }));
    api.listMapMarkers.mockResolvedValue(okList(3, channels));
    const wrapper = mountPage();
    await flushPromises();
    const map = mapInstances[0];
    map.zoomValue = 16;
    map.cameraForBoundsZoom = 22;
    map.onCbs.moveend?.();
    await flushPromises();

    expect(markerInstances).toHaveLength(1);
    expect(markerInstances[0].element.textContent).toBe("3");
    markerInstances[0].element.click();
    await flushPromises();
    expect(map.flyToCalls.at(-1).zoom).toBe(22);
    expect(markerInstances).toHaveLength(3);
    expect(popupInstances).toHaveLength(0);
    const offsets = markerInstances.map(marker => marker.offset);
    expect(new Set(offsets.map(value => JSON.stringify(value))).size).toBe(3);
    const positions = markerInstances.map(marker => [
      marker.lngLat[0] * 100000 + marker.offset[0],
      marker.lngLat[1] * 100000 + marker.offset[1]
    ]);
    positions.forEach((position, index) => {
      positions.slice(index + 1).forEach(other => {
        expect(Math.hypot(position[0] - other[0], position[1] - other[1])).toBeGreaterThan(32);
      });
    });
    for (const [index, channel] of channels.entries()) {
      expect(markerInstances[index].element.className).toBe("map-channel-marker online");
      expect(markerInstances[index].lngLat).toEqual([channel.longitude, channel.latitude]);
      markerInstances[index].element.click();
      expect(popupInstances.at(-1).content.textContent).toContain(channel.channelId);
      expect(popupInstances.at(-1).content.textContent).toContain("播放视频");
      expect(popupInstances.at(-1).content.textContent).toContain("查看轨迹");
      expect(popupInstances.at(-1).content.querySelector(".map-channel-choice")).toBeNull();
      expect(popupInstances.at(-1).lngLat).toEqual([channel.longitude, channel.latitude]);
    }
    api.listMapMarkers.mockResolvedValue(okList(3, [...channels].reverse()));
    map.onCbs.moveend?.();
    await flushPromises();
    expect(markerInstances.map(marker => marker.offset)).toEqual(offsets);
    wrapper.unmount();
  });

  it("点击完全重合的聚合飞到最大层级，直接显示每路摄像头标记", async () => {
    window.localStorage.setItem("uvp.gb28181.device-mgmt.view-mode", "map");
    const channels = [0, 1, 2].map(index => ({ ...coordinatedChannel, id: 6000 + index, deviceId: `device-${index}` }));
    api.listMapMarkers.mockResolvedValue(okList(3, channels));
    api.listMapClusters.mockResolvedValue({
      code: 0,
      message: "",
      data: {
        clusters: [
          clusterOf({
            centerLat: coordinatedChannel.latitude,
            centerLng: coordinatedChannel.longitude,
            count: 3
          })
        ]
      }
    });
    const wrapper = mountPage();
    await flushPromises();
    markerInstances[0].element.click();
    await flushPromises();
    expect(mapInstances[0].flyToCalls[0]).toMatchObject({
      center: [coordinatedChannel.longitude, coordinatedChannel.latitude],
      zoom: 22
    });
    expect(popupInstances).toHaveLength(0);
    expect(markerInstances).toHaveLength(3);
    expect(markerInstances.every(marker => marker.element.className === "map-channel-marker online")).toBe(true);
    wrapper.unmount();
  });

  it("同一设备的三个分散通道各画一个标记，统计不按设备去重", async () => {
    window.localStorage.setItem("uvp.gb28181.device-mgmt.view-mode", "map");
    const channels = [0, 1, 2].map(index => ({
      ...coordinatedChannel,
      id: 6000 + index,
      deviceId: "same-device",
      longitude: coordinatedChannel.longitude + index * 0.001
    }));
    api.listMapMarkers.mockResolvedValue(okList(3, channels));
    const wrapper = mountPage();
    await flushPromises();
    const map = mapInstances[0];
    map.zoomValue = 16;
    map.onCbs.moveend?.();
    await flushPromises();
    expect(markerInstances.map(marker => marker.element.className)).toEqual(Array(3).fill("map-channel-marker online"));
    wrapper.unmount();
  });

  it("分散簇已经全部框住时继续放大，不能弹列表或停在同层级", async () => {
    window.localStorage.setItem("uvp.gb28181.device-mgmt.view-mode", "map");
    const channels = [0, 1, 2].map(index => ({
      ...coordinatedChannel,
      id: 6000 + index,
      deviceId: `device-${index}`,
      latitude: coordinatedChannel.latitude + index * 0.1
    }));
    api.listMapMarkers.mockResolvedValue(okList(3, channels));
    api.listMapClusters.mockResolvedValue({
      code: 0,
      message: "",
      data: {
        clusters: [
          clusterOf({
            centerLat: coordinatedChannel.latitude,
            centerLng: coordinatedChannel.longitude,
            minLat: channels[0].latitude,
            maxLat: channels[2].latitude,
            count: 3
          })
        ]
      }
    });
    const wrapper = mountPage();
    await flushPromises();
    mapInstances[0].cameraForBoundsZoom = 11.2;
    markerInstances[0].element.click();
    await flushPromises();
    expect(mapInstances[0].flyToCalls[0].zoom).toBeGreaterThan(12);
    expect(popupInstances).toHaveLength(0);
    wrapper.unmount();
  });

  it("地图覆盖物的样式必须走 :deep(),否则 scoped 一条都不生效", async () => {
    // 元素由 JS 动态 createElement、再交给 MapLibre 插进 .map-container 内部,
    // 拿不到 scoped 的 data-v-* 属性 ⇒ 裸选择器**一条都不生效**,
    // 气泡/标记点直接退回浏览器默认 button:白底黑字的方块(历史上地图上那个 "1")。
    const source = await readPageSource();
    for (const cls of ["map-cluster-marker", "map-channel-marker", "map-channel-pip"]) {
      expect(source, `${cls} 的样式必须写成 :deep(.${cls})`).toContain(`:deep(.${cls})`);
      expect(source, `${cls} 不能再出现裸选择器`).not.toMatch(new RegExp(`^\\s*\\.${cls}\\s*[,{]`, "m"));
    }
  });

  it("选点针不许自己写 position/transform（会把 MapLibre 的定位顶掉，针直接看不见）", async () => {
    // ⛔⛔ 这条盯的是一个"界面看着正常、地图上却没点"的坑：
    //    MapLibre 用 `.maplibregl-marker{position:absolute;top:0;left:0}` 定位，再用
    //    `transform: translate()` 挪位置；本组件样式表在 maplibre 之后加载、同优先级，
    //    外层元素只要写一句 `position: relative`（或自己写 transform 去做形状），
    //    就会把这两条顶掉 ⇒ 标记掉回普通文档流、被画布容器裁掉。
    //    表现：提示条和坐标都正常，地图上就是没有那个点（2026-10-22 线上复现）。
    const source = await readPageSource();
    const block = source.match(/:deep\(\.map-center-pin\)\s*\{([^}]*)\}/);
    expect(block, "必须存在 :deep(.map-center-pin) 样式块").not.toBeNull();
    expect(block![1]).not.toMatch(/(^|[\s;])position\s*:/);
    expect(block![1]).not.toMatch(/(^|[\s;])transform\s*:/);
    // 形状画在 SVG 里 ⇒ 同样必须 :deep()，且 SVG 要 display:block（inline 会留基线空隙、针尖上浮）
    expect(source).toContain(":deep(.map-center-pin__body)");
    expect(source).toMatch(/:deep\(\.map-center-pin svg\)\s*\{[^}]*display:\s*block/);
  });

  it("视频小窗宽度必须按 border-box 算，否则超出 popup 的 max-width 会被右侧裁掉", async () => {
    // ⛔⛔ 本项目**没有**全局 `* { box-sizing: border-box }`（只重置了 padding/margin）。
    //    `.map-video-card` 只写 `width:300px; padding:12px` 时，300px 是内容宽度，
    //    盒子实际占 324px；而小窗 popup 的 max-width 只有 304px 且 `overflow:hidden`
    //    ⇒ 右边 20px 被切掉，表现就是"视频画面贴到卡片边缘、停止播放按钮显示不全"。
    const source = await readPageSource();
    const block = source.match(/:deep\(\.map-video-card\)\s*\{([^}]*)\}/);
    expect(block, "必须存在 :deep(.map-video-card) 样式块").not.toBeNull();
    const css = block![1];
    const width = Number(css.match(/(^|[\s;])width:\s*(\d+)px/)![2]);
    const padding = Number(css.match(/(^|[\s;])padding:\s*(\d+)px/)![2]);
    // 小窗 popup 的 max-width：用 `offset: 24` 定位，避免和通道卡片的 280px 混淆
    const popupMax = Number(source.match(/offset:\s*24,\s*maxWidth:\s*"(\d+)px"/)![1]);
    const borderBox = /box-sizing:\s*border-box/.test(css);
    // 盒子实际占位：border-box 时就是 width，否则还得加上两侧内边距
    expect(borderBox ? width : width + padding * 2).toBeLessThanOrEqual(popupMax);
  });

  // ── 实时视频小窗（贴在地图上，不再是 960px 大模态）──────────────────────

  // ⛔ 别直接用 coordinatedChannel 点播：那个夹具只带坐标/状态，**没有 deviceId**，
  //    点播入参是 (设备编码, 通道编码) 两元组，缺设备编码 playFromMap 直接早退。
  const playableChannel = { ...coordinatedChannel, deviceId: "34020000002000000031" };

  /** 进地图 → 点通道标记 → 弹出通道卡片。返回卡片内容节点。 */
  async function openChannelCard(channels: unknown[]) {
    window.localStorage.setItem("uvp.gb28181.device-mgmt.view-mode", "map");
    api.listMapMarkers.mockResolvedValue(okList(channels.length, channels));
    // 视频小窗靠真实 teleport 才渲染得出来，这里统一打开
    const wrapper = mountPage({ teleport: true });
    await flushPromises();
    const map = mapInstances[0];
    map.zoomValue = 16;
    map.onCbs.moveend?.();
    await flushPromises();
    expect(markerInstances).toHaveLength(1);
    markerInstances[0].element.click();
    await flushPromises();
    return { wrapper, content: popupInstances.at(-1).content as HTMLElement };
  }

  it("通道离线时「播放视频」禁用，且一个字节都不往点播接口发", async () => {
    user.account.permissions = ["gb28181:device:view", "gb28181:play:start"];
    const { wrapper, content } = await openChannelCard([{ ...coordinatedChannel, status: 0 }]);

    const play = content.querySelector(".map-channel-card__action--play") as HTMLButtonElement;
    expect(play.disabled).toBe(true);
    // 离线 ≠ 无权限：两种原因的提示必须分开说，否则用户会跑去要权限
    expect(play.title).toBe("通道离线，无法播放");
    play.click();
    await flushPromises();
    expect(gbApi.startPlay).not.toHaveBeenCalled();
    expect(popupInstances).toHaveLength(1); // 还停在通道卡片上，没有切去视频小窗
    wrapper.unmount();
  });

  it("播放视频不再开大模态：在地图点位上弹一块小窗，并给出去控制台的入口", async () => {
    user.account.permissions = ["gb28181:device:view", "gb28181:play:start"];
    gbApi.startPlay.mockResolvedValue({ code: 0, message: "", data: { streamId: "stream-1", httpFlvUrl: "http://zlm/a.flv" } });
    const { wrapper, content } = await openChannelCard([playableChannel]);

    (content.querySelector(".map-channel-card__action--play") as HTMLButtonElement).click();
    await flushPromises();

    expect(gbApi.startPlay).toHaveBeenCalledWith(playableChannel.deviceId, playableChannel.channelId);
    // 通道卡片让位，只剩一张小窗 popup，锚在同一个点位上
    expect(popupInstances).toHaveLength(1);
    const video = popupInstances[0];
    expect(video.lngLat).toEqual([playableChannel.longitude, playableChannel.latitude]);
    const card = (video.content as HTMLElement).querySelector(".map-video-card");
    expect(card, "视频小窗必须 Teleport 进 popup，否则等于没弹").not.toBeNull();
    expect((video.content as HTMLElement).querySelector(".map-video-card__stage")).not.toBeNull();
    expect((video.content as HTMLElement).textContent).toContain("播放控制台");
    expect((video.content as HTMLElement).textContent).toContain(playableChannel.channelId);
    wrapper.unmount();
  });

  it("小窗上的「播放控制台」先把这路流停掉再交给全局控制台（同通道双流会互相顶掉）", async () => {
    user.account.permissions = ["gb28181:device:view", "gb28181:play:start"];
    gbApi.startPlay.mockResolvedValue({ code: 0, message: "", data: { streamId: "stream-1", httpFlvUrl: "http://zlm/a.flv" } });
    const { wrapper, content } = await openChannelCard([playableChannel]);
    (content.querySelector(".map-channel-card__action--play") as HTMLButtonElement).click();
    await flushPromises();

    const consoleButton = (popupInstances[0].content as HTMLElement).querySelector(
      ".map-channel-card__action--console"
    ) as HTMLButtonElement;
    expect(consoleButton.disabled).toBe(false);
    consoleButton.click();
    await flushPromises();

    // ⛔ 顺序有意义：先停流再开控制台，否则控制台那路会被小窗这路顶掉
    expect(gbApi.stopPlay).toHaveBeenCalledWith("stream-1");
    expect(gbApi.stopPlay.mock.invocationCallOrder[0]).toBeLessThan(playbackConsoleMock.open.mock.invocationCallOrder[0]);
    expect(playbackConsoleMock.open).toHaveBeenCalledWith(
      expect.objectContaining({
        id: playableChannel.id,
        channelId: playableChannel.channelId,
        deviceId: playableChannel.deviceId,
        status: 1
      })
    );
    expect(popupInstances).toHaveLength(0);
    wrapper.unmount();
  });

  it("关掉小窗（点 × 或地图把它收掉）必须立刻停流，不能只关 UI", async () => {
    user.account.permissions = ["gb28181:device:view", "gb28181:play:start"];
    gbApi.startPlay.mockResolvedValue({ code: 0, message: "", data: { streamId: "stream-1", httpFlvUrl: "http://zlm/a.flv" } });
    const { wrapper, content } = await openChannelCard([playableChannel]);
    (content.querySelector(".map-channel-card__action--play") as HTMLButtonElement).click();
    await flushPromises();

    // 真实 MapLibre 关 popup 时会 fire('close')，这里模拟用户点 ×
    popupInstances[0].trigger("close");
    await flushPromises();
    expect(gbApi.stopPlay).toHaveBeenCalledWith("stream-1");
    wrapper.unmount();
  });
});
