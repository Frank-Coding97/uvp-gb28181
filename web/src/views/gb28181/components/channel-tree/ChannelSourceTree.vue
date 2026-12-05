<script setup lang="ts">
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch, type Component } from "vue";
import {
  ArrowLeftRight,
  Camera,
  Cctv,
  ChevronRight,
  Folder,
  FolderTree,
  ListFilter,
  MapPin,
  Play,
  RefreshCw,
  Search,
  Star,
  Trash2,
  X
} from "lucide-vue-next";
import {
  listChannels,
  listDevices,
  listDirectoryTree,
  type ChannelVO,
  type DeviceVO,
  type DirectoryNode
} from "../../device-mgmt/api";
import { deviceTypeIcon } from "../../device-mgmt/deviceType";
import {
  appendChannelFavoriteGroup,
  createChannelFavoriteGroup,
  deleteChannelFavoriteGroup,
  listChannelFavoriteGroups,
  removeChannelFavoriteItem,
  type ChannelFavoriteGroup as ApiFavoriteGroup,
  type ChannelFavoriteInput
} from "@/api/gb28181";
import { hasPermission } from "@/hooks/usePermission";
import { useDeviceStatusLabel } from "../../useDeviceStatusDict";

/** 在线状态文案（`device_status` 字典）。 */
const deviceStatusLabel = useDeviceStatusLabel();

type SourceView = "devices" | "administrative" | "department" | "business" | "favorites";
const preferenceKey = "uvp.gb28181.multi-screen-playback.directory-view";
function readPreference(): SourceView {
  try {
    const saved = window.localStorage.getItem(preferenceKey);
    return saved === "department" || saved === "business" ? saved : "administrative";
  } catch {
    return "administrative";
  }
}
type SourceNodeKind = "directory" | "device" | "channel" | "favorite-group";

export interface FavoriteChannelGroup {
  id: number;
  name: string;
  channels: ChannelVO[];
  unavailableCount?: number;
}

interface SourceTreeNode {
  key: string;
  name: string;
  kind: SourceNodeKind;
  depth: number;
  count: number;
  onlineCount: number;
  status?: number;
  deviceId?: string;
  device?: DeviceVO;
  channel?: ChannelVO;
  favoriteGroup?: FavoriteChannelGroup;
  favoriteGroupId?: number;
  children: SourceTreeNode[];
  staticChildren: SourceTreeNode[];
  hasChildren: boolean;
  expanded: boolean;
  loaded: boolean;
  loading: boolean;
}

const props = defineProps<{
  usedChannelIds?: number[];
  view?: SourceView;
  /**
   * 当前正在查看/播放的通道（主键 id）。
   *
   * 多屏播放不传（视频墙没有"单选中"的概念）；设备录像页要把正在看的通道高亮出来。
   * 只负责视觉，不参与"能不能点"的判断 —— 那是 `usedChannelIds` 的事。
   */
  selectedChannelId?: number | null;
  /**
   * 离线通道是否也能选中。
   *
   * 多屏播放不传（离线通道开不了实时流，点上去也没用，干脆不响应）；
   * 设备录像页要传 —— 设备离线时它的历史录像仍然可能查得到（部分设备断电重启后
   * 目录还在），而且「点了没反应」比「提示设备离线」糟糕得多。
   */
  allowOfflineSelect?: boolean;
  /**
   * 进页面时要把哪一路通道「展开到眼前」。
   *
   * 从通道列表/设备列表带着通道进来时，树还停在省市级、目标行根本不在 DOM 里，
   * 只传 `selectedChannelId` 等于「高亮一个看不见的行」。这里按通道主键定位：
   * 先在当前视图已加载的节点里找，找不到再按设备国标编码找到设备、把它的通道拉一次。
   * 只负责展开 + 滚动，**不 emit select**（通道已经由宿主页面选中了）。
   */
  revealChannel?: { channelId: number; deviceCode?: string } | null;
  /**
   * 是否在页签栏追加一个「推拉流」页签。
   *
   * 只有多屏播放传 true：推拉流是扁平列表（拉流代理 + 推流接入），不是设备目录树，
   * 所以内容区不走 `visibleRows`，而是交给 `#streams` 插槽由宿主渲染。
   * ⛔ 默认 false：设备录像页同样在用这个组件，它没有推拉流概念。
   */
  showStreams?: boolean;
  /**
   * 「推拉流」列表的统计与筛选状态。
   *
   * 统计条和漏斗按钮要跟其它页签一样待在**顶部标题行**（`tree-head`），但那份数据住在
   * 宿主渲染的流列表里，所以由列表通过 `stats` 事件回传、宿主再喂进来。
   */
  streamsStats?: { online: number; offline: number; hasFilters: boolean; filtersOpen: boolean };
}>();

const emit = defineEmits<{
  select: [channel: ChannelVO];
  selectGroup: [group: FavoriteChannelGroup];
  favoriteSaved: [groupName: string, addedCount: number, skippedCount: number];
  "update:view": [view: SourceView];
  /** 「推拉流」页签处于激活态时点了刷新 —— 由宿主去刷新自己的流列表。 */
  refreshStreams: [];
  /** 点了顶部的漏斗按钮 —— 折叠状态归流列表自己管，这里只转发意图。 */
  toggleStreamFilters: [];
  /** 推拉流页签的激活态 —— 宿主据此决定「播放全部」铺通道还是铺流。 */
  "update:streamsActive": [active: boolean];
}>();

const canViewDevices = computed(() => hasPermission("gb28181:device:view"));
const streamStats = computed(() => props.streamsStats ?? { online: 0, offline: 0, hasFilters: false, filtersOpen: false });
const canManageFavorites = computed(() => hasPermission("gb28181:channel-favorite:manage"));
const view = ref<SourceView>(
  props.view === "favorites" && !canManageFavorites.value ? "administrative" : props.view || readPreference()
);
/**
 * 「推拉流」页签是否激活。
 *
 * ⛔ 不复用 `view`：`SourceView` 的每个值都对应 `trees`/`loaded` 里的一棵树，
 *    把 "streams" 塞进去会让所有按 view 取树的逻辑都要判空。这里只做一个
 *    与目录视图并列的开关，激活时内容区换成插槽，目录状态原样保留。
 */
const streamsActive = ref(false);
// 宿主需要知道现在是目录还是流（「播放全部」两种语义），但流视图不进 `view`，只能单独报。
watch(streamsActive, active => emit("update:streamsActive", active));
const trees = ref<Record<SourceView, SourceTreeNode[]>>({
  devices: [],
  administrative: [],
  department: [],
  business: [],
  favorites: []
});
const loaded = ref<Record<SourceView, boolean>>({
  devices: false,
  administrative: false,
  department: false,
  business: false,
  favorites: false
});
const loading = ref(false);
const error = ref("");
const devicePage = ref(1);
const devicePageSize = 50;
const deviceListTotal = ref(0);
const deviceOnlineTotal = ref<number>();
const deviceOfflineTotal = ref<number>();
let deviceTotalsRequest = 0;
const deviceKeyword = ref("");
const appliedDeviceKeyword = ref("");
const deviceStatusFilter = ref<"" | "online" | "offline">("");
const filtersOpen = ref(false);
const hasDeviceFilters = computed(() => Boolean(appliedDeviceKeyword.value || deviceStatusFilter.value));
let refreshTimer: number | null = null;
let deviceSearchTimer: number | null = null;
let refreshInFlight = false;
let unmounted = false;

const allViewOptions: Array<{ value: SourceView; label: string; icon: Component }> = [
  { value: "devices", label: "设备树", icon: Cctv },
  { value: "administrative", label: "行政区划", icon: MapPin },
  { value: "department", label: "部门目录", icon: Folder },
  { value: "business", label: "业务分组", icon: Folder },
  { value: "favorites", label: "我的收藏", icon: Star }
];
const viewOptions = computed(() => allViewOptions.filter(option => option.value !== "favorites" || canManageFavorites.value));

const favoriteDialogVisible = ref(false);
const favoriteDialogChannel = ref<ChannelVO | null>(null);
const favoriteDialogChannels = ref<ChannelVO[]>([]);
const favoriteDialogMode = ref<"existing" | "new">("new");
const favoriteDialogGroupId = ref("");
const favoriteGroupName = ref("");
const favoriteDialogError = ref("");

const favoriteGroups = ref<FavoriteChannelGroup[]>([]);

function isChannelFavorite(channel: ChannelVO) {
  return favoriteGroups.value.some(group =>
    group.channels.some(item => item.deviceId === channel.deviceId && item.channelId === channel.channelId)
  );
}

function favoriteGroupNode(group: FavoriteChannelGroup, index: number): SourceTreeNode {
  const channelChildren = group.channels.map(channel => ({
    ...channelNode(channel, `favorites:${index}:group:${group.id}`, 1),
    favoriteGroupId: group.id
  }));
  const staticChildren = channelChildren;
  return {
    key: `favorites:group:${group.id}`,
    name: group.name,
    kind: "favorite-group",
    depth: 0,
    count: staticChildren.length,
    onlineCount: group.channels.filter(channel => channel.status === 1).length,
    children: staticChildren,
    staticChildren,
    favoriteGroup: group,
    hasChildren: staticChildren.length > 0,
    expanded: false,
    loaded: false,
    loading: false
  };
}

async function removeFavoriteChannel(node: SourceTreeNode) {
  if (!canManageFavorites.value || !node.channel || !node.favoriteGroupId) return;
  try {
    await removeChannelFavoriteItem(node.favoriteGroupId, {
      deviceCode: node.channel.deviceId,
      channelCode: node.channel.channelId
    });
    await loadFavorites();
  } catch {
    error.value = "移除收藏失败，请稍后重试";
  }
}

async function removeFavoriteGroup(node: SourceTreeNode) {
  if (!canManageFavorites.value || !node.favoriteGroup) return;
  try {
    await deleteChannelFavoriteGroup(node.favoriteGroup.id);
    await loadFavorites();
  } catch {
    error.value = "删除收藏组失败，请稍后重试";
  }
}

function openFavoriteDialog(node: SourceTreeNode) {
  if (!canManageFavorites.value || !node.channel) return;
  openFavoriteDialogForChannels([node.channel]);
}

function openFavoriteDialogForChannels(channels: ChannelVO[]) {
  if (!canManageFavorites.value) return;
  const uniqueChannels = channels.filter(
    (channel, index, list) => channel && list.findIndex(item => item.id === channel.id) === index
  );
  if (!uniqueChannels.length) return;
  favoriteDialogChannels.value = uniqueChannels;
  favoriteDialogChannel.value = uniqueChannels[0];
  favoriteDialogMode.value = favoriteGroups.value.length ? "existing" : "new";
  favoriteDialogGroupId.value = "";
  favoriteGroupName.value = "";
  favoriteDialogError.value = "";
  favoriteDialogVisible.value = true;
}

function closeFavoriteDialog() {
  favoriteDialogVisible.value = false;
  favoriteDialogChannel.value = null;
  favoriteDialogChannels.value = [];
  favoriteDialogGroupId.value = "";
  favoriteGroupName.value = "";
  favoriteDialogError.value = "";
}

async function saveFavoriteGroup() {
  if (!canManageFavorites.value) return;
  const channels = favoriteDialogChannels.value;
  if (!channels.length) return;
  let group: FavoriteChannelGroup | undefined;
  const inputs: ChannelFavoriteInput[] = channels.map(channel => ({
    deviceCode: channel.deviceId,
    channelCode: channel.channelId
  }));
  if (favoriteDialogMode.value === "existing") {
    group = favoriteGroups.value.find(item => String(item.id) === String(favoriteDialogGroupId.value));
    if (!group) {
      favoriteDialogError.value = "请选择要追加的收藏组";
      return;
    }
  } else {
    const name = favoriteGroupName.value.trim();
    if (!name) {
      favoriteDialogError.value = "请输入收藏组名称";
      return;
    }
    try {
      await createChannelFavoriteGroup(name, inputs);
      emit("favoriteSaved", name, channels.length, 0);
      await loadFavorites();
      closeFavoriteDialog();
    } catch (error: any) {
      favoriteDialogError.value =
        error?.response?.data?.data?.errorCode === "CHANNEL_FAVORITE_GROUP_NAME_CONFLICT"
          ? "已存在同名收藏组，请切换“选择已有组”进行追加"
          : "收藏组保存失败，请稍后重试";
    }
    return;
  }
  try {
    const response = await appendChannelFavoriteGroup(group.id, inputs);
    const result = response.data;
    if (!result) throw new Error("收藏组追加失败");
    if (result.addedCount === 0 && result.skippedCount > 0) {
      favoriteDialogError.value = `当前通道已在“${group.name}”中，无需重复收藏`;
      return;
    }
    emit("favoriteSaved", group.name, result.addedCount, result.skippedCount);
    await loadFavorites();
    closeFavoriteDialog();
  } catch {
    favoriteDialogError.value = "收藏组保存失败，请稍后重试";
  }
}

async function loadFavorites() {
  if (!canManageFavorites.value) {
    favoriteGroups.value = [];
    trees.value.favorites = [];
    loaded.value.favorites = true;
    return;
  }
  try {
    const response = await listChannelFavoriteGroups();
    const groups = response.data?.list || [];
    favoriteGroups.value = groups.map((group: ApiFavoriteGroup) => ({
      id: group.id,
      name: group.name,
      unavailableCount: group.unavailableCount,
      channels: (group.items || []).map(item => item.channel).filter((channel): channel is ChannelVO => Boolean(channel))
    }));
  } catch {
    favoriteGroups.value = [];
  }
  const nextNodes = favoriteGroups.value.map(favoriteGroupNode);
  trees.value.favorites = preserveNodeState(nextNodes, trees.value.favorites);
  loaded.value.favorites = true;
}

const currentTree = computed(() => trees.value[view.value]);
const visibleRows = computed(() => {
  const rows: Array<{ node: SourceTreeNode; level: number }> = [];
  const walk = (nodes: SourceTreeNode[], level: number) => {
    nodes.forEach(node => {
      rows.push({ node, level });
      if (node.expanded) walk(node.children, level + 1);
    });
  };
  walk(currentTree.value, 0);
  return rows;
});

function isUsed(channel: ChannelVO) {
  return props.usedChannelIds?.includes(channel.id) || false;
}

function displayName(device: DeviceVO) {
  return device.name || device.alias || device.deviceId;
}

function displayChannelName(channel: ChannelVO) {
  return channel.name || channel.alias || channel.channelId;
}

function directoryNode(node: DirectoryNode, depth = node.depth): SourceTreeNode {
  if (node.device) {
    return {
      ...deviceNode(
        {
          ...node.device,
          status: node.device.online ? 1 : 0,
          channelCount: node.count,
          channelOnlineCount: node.onlineCount
        } as DeviceVO,
        node.key,
        depth
      ),
      key: node.key
    };
  }
  const staticChildren = (node.children || []).map(child => directoryNode(child, depth + 1));
  return {
    key: node.key,
    name: node.name,
    kind: "directory",
    depth,
    count: node.count,
    onlineCount: node.onlineCount,
    children: staticChildren,
    staticChildren,
    hasChildren: staticChildren.length > 0 || node.count > 0,
    expanded: false,
    loaded: false,
    loading: false
  };
}

function deviceNode(device: DeviceVO, parentKey: string, depth: number): SourceTreeNode {
  return {
    key: `${parentKey}:device:${device.id}`,
    name: displayName(device),
    kind: "device",
    depth,
    count: device.channelCount,
    onlineCount: device.channelOnlineCount,
    status: device.status,
    deviceId: device.deviceId,
    device,
    children: [],
    staticChildren: [],
    hasChildren: device.channelCount > 0,
    expanded: false,
    loaded: false,
    loading: false
  };
}

function channelNode(channel: ChannelVO, parentKey: string, depth: number): SourceTreeNode {
  return {
    key: `${parentKey}:channel:${channel.id}`,
    name: displayChannelName(channel),
    kind: "channel",
    depth,
    count: 0,
    onlineCount: channel.status === 1 ? 1 : 0,
    status: channel.status,
    deviceId: channel.deviceId,
    channel,
    children: [],
    staticChildren: [],
    hasChildren: false,
    expanded: false,
    loaded: true,
    loading: false
  };
}

function responseList<T>(response: any): T[] {
  if (response?.code !== 0) throw new Error(response?.message || "设备树加载失败");
  return response.data?.list || [];
}

function resourceFilter() {
  return {
    assetKind: "channel" as const,
    ...(appliedDeviceKeyword.value ? { q: appliedDeviceKeyword.value } : {}),
    ...(deviceStatusFilter.value ? { status: deviceStatusFilter.value } : {})
  };
}

async function loadDeviceList(summaryOnly = false) {
  const q = appliedDeviceKeyword.value || undefined;
  const status = deviceStatusFilter.value || undefined;
  const params = {
    ...(q ? { q } : {}),
    ...(status ? { status } : {}),
    page: summaryOnly ? 1 : devicePage.value,
    pageSize: summaryOnly ? 1 : devicePageSize
  };
  const request = ++deviceTotalsRequest;
  const response = summaryOnly ? await listDevices(params, { showErrorMessage: false }) : await listDevices(params);
  if (request === deviceTotalsRequest && response?.code === 0) {
    deviceOnlineTotal.value = response.data?.onlineTotal;
    deviceOfflineTotal.value = response.data?.offlineTotal;
  }
  return response;
}

function preserveNodeState(nextNodes: SourceTreeNode[], previousNodes: SourceTreeNode[], keepChildren = false) {
  const previousByKey = new Map(previousNodes.map(node => [node.key, node]));
  return nextNodes.map(node => {
    const previous = previousByKey.get(node.key);
    if (!previous) return node;
    node.expanded = node.hasChildren && previous.expanded;
    if (keepChildren) {
      // 定时静默刷新：先把旧的子节点原样带着，等新数据回来再整块替换。
      // 原来的做法是当场清空子节点、再异步拉回来，中间那一下子项不在 DOM 里，
      // 看起来就像「先折叠再展开」。
      node.children = previous.children;
      node.loaded = previous.loaded;
      return node;
    }
    if (!node.hasChildren) return node;
    node.loaded = false;
    if (node.kind === "device") {
      node.children = [];
    } else if (node.kind === "directory") {
      node.staticChildren = preserveNodeState(node.staticChildren, previous.children);
      node.children = node.staticChildren;
    }
    return node;
  });
}

async function loadRoot(nextView: SourceView = view.value, force = false, silent = false) {
  if (nextView === "favorites" && !canManageFavorites.value) return;
  if (nextView !== "favorites" && !canViewDevices.value) {
    error.value = "当前账号没有设备查看权限";
    return;
  }
  if (
    nextView !== "devices" &&
    canViewDevices.value &&
    (force || deviceOnlineTotal.value === undefined || deviceOfflineTotal.value === undefined)
  ) {
    void loadDeviceList(true).catch(() => undefined);
  }
  if (loaded.value[nextView] && !force) return;
  if (!silent) loading.value = true;
  error.value = "";
  try {
    if (nextView === "favorites") {
      await loadFavorites();
    } else if (nextView === "devices") {
      const response = await loadDeviceList();
      const devices = responseList<DeviceVO>(response);
      deviceListTotal.value = response.data?.total || 0;
      const maxPage = Math.max(1, Math.ceil(deviceListTotal.value / devicePageSize));
      if (devicePage.value > maxPage) {
        devicePage.value = maxPage;
        await loadRoot(nextView, true, silent);
        return;
      }
      const nextNodes = devices.map(device => deviceNode(device, "root", 0));
      trees.value.devices = preserveNodeState(nextNodes, trees.value.devices, silent);
    } else {
      const directories = responseList<DirectoryNode>(await listDirectoryTree(nextView, resourceFilter()));
      const nextNodes = directories.map(node => directoryNode(node));
      trees.value[nextView] = preserveNodeState(nextNodes, trees.value[nextView], silent);
    }
    loaded.value[nextView] = true;
  } catch (reason: any) {
    error.value = reason?.message || "设备树加载失败";
    if (!loaded.value[nextView]) trees.value[nextView] = [];
  } finally {
    if (!silent) loading.value = false;
  }
}

/**
 * 只负责把某个节点的子节点查回来，不写回节点本身。
 * `loadNodeChildren`（用户点开）和 `reloadExpandedNodes`（定时刷新）都复用它，
 * 后者靠「先拿数据、再一次性替换」来避免展开分支中途空一拍。
 */
async function fetchNodeChildren(node: SourceTreeNode): Promise<SourceTreeNode[] | null> {
  if (!canViewDevices.value || !node.hasChildren) return null;
  if (node.kind === "device" && node.deviceId) {
    const channels = responseList<ChannelVO>(
      await listChannels({ deviceId: node.deviceId, ...resourceFilter(), page: 1, pageSize: 200 })
    );
    return channels.map(channel => channelNode(channel, node.key, node.depth + 1));
  }
  if (node.kind === "directory") {
    if (view.value !== "business") {
      // New directory projections already contain their directly assigned devices.
      return node.staticChildren;
    }
    const channels = responseList<ChannelVO>(
      await listChannels({
        directoryView: "business",
        directoryKey: node.key,
        ...resourceFilter(),
        page: 1,
        pageSize: 200
      })
    );
    return [...node.staticChildren, ...channels.map(channel => channelNode(channel, node.key, node.depth + 1))];
  }
  return null;
}

async function loadNodeChildren(node: SourceTreeNode) {
  if (!canViewDevices.value || node.loaded || node.loading || !node.hasChildren) return;
  node.loading = true;
  error.value = "";
  try {
    const children = await fetchNodeChildren(node);
    if (children) node.children = children;
    node.loaded = true;
  } catch (reason: any) {
    error.value = reason?.message || "设备树节点加载失败";
  } finally {
    node.loading = false;
  }
}

async function toggle(node: SourceTreeNode) {
  if (!node.hasChildren) return;
  const key = node.key;
  if (!node.expanded) await loadNodeChildren(node);
  // 拉子节点期间树可能被静默刷新重建过 ⇒ 按 key 取回当前对象再翻状态，
  // 否则这次点击会落在一个已经不在渲染树里的旧对象上，看起来就是「点了没反应」。
  const fresh = findNodeByKey(currentTree.value, key);
  if (!fresh || !fresh.hasChildren) return;
  if (!fresh.loaded) await loadNodeChildren(fresh);
  fresh.expanded = !fresh.expanded;
}

/**
 * 通道行能不能点。
 * ⛔ 模板里的 `:disabled` 和 `choose()` 里的判断必须共用这一个函数 ——
 *    按钮 disabled 之后 click 根本不触发，只改 choose 是死代码。
 */
function channelSelectable(node: SourceTreeNode) {
  if (node.kind !== "channel") return true;
  if (node.channel && isUsed(node.channel)) return false;
  return props.allowOfflineSelect === true || node.status === 1;
}

async function choose(node: SourceTreeNode) {
  if (node.kind === "channel") {
    if (node.channel && channelSelectable(node)) emit("select", node.channel);
    return;
  }
  await toggle(node);
}

async function changeView(nextView: SourceView) {
  // 点任意目录页签都意味着「离开推拉流」：先退出流视图再判同值，
  // 否则在流视图下点回当前目录页签会命中 `nextView === view` 直接 return，界面卡在流列表上。
  streamsActive.value = false;
  if (nextView === view.value) return;
  if (nextView === "favorites" && !canManageFavorites.value) return;
  view.value = nextView;
  emit("update:view", nextView);
  if (nextView === "administrative" || nextView === "department" || nextView === "business") {
    try {
      window.localStorage.setItem(preferenceKey, nextView);
    } catch {
      /* Selection still works without storage. */
    }
  }
  await loadRoot(nextView);
}

function activateStreams() {
  if (!props.showStreams || streamsActive.value) return;
  streamsActive.value = true;
}

/** 顶部刷新按钮：两种视图各刷各的，宿主拿不到树内部状态，所以这里分流。 */
function handleRefresh() {
  if (streamsActive.value) {
    emit("refreshStreams");
    return;
  }
  void refresh();
}

async function changeDevicePage(page: number) {
  if (!canViewDevices.value || page === devicePage.value) return;
  devicePage.value = page;
  await loadRoot(view.value, true);
}

function cancelDeviceSearch() {
  if (deviceSearchTimer === null) return;
  window.clearTimeout(deviceSearchTimer);
  deviceSearchTimer = null;
}

async function applyDeviceSearch() {
  if (!canViewDevices.value) return;
  cancelDeviceSearch();
  const keyword = deviceKeyword.value.trim();
  deviceKeyword.value = keyword;
  appliedDeviceKeyword.value = keyword;
  devicePage.value = 1;
  invalidateResourceViews();
  await refresh();
}

function scheduleDeviceSearch() {
  cancelDeviceSearch();
  deviceSearchTimer = window.setTimeout(() => {
    deviceSearchTimer = null;
    void applyDeviceSearch();
  }, 300);
}

async function clearDeviceSearch() {
  if (!canViewDevices.value) return;
  deviceKeyword.value = "";
  await applyDeviceSearch();
}

async function changeDeviceStatus(status: "" | "online" | "offline") {
  if (!canViewDevices.value || status === deviceStatusFilter.value) return;
  deviceStatusFilter.value = status;
  devicePage.value = 1;
  invalidateResourceViews();
  await refresh();
}

function invalidateResourceViews() {
  deviceTotalsRequest++;
  deviceOnlineTotal.value = undefined;
  deviceOfflineTotal.value = undefined;
  for (const key of ["devices", "administrative", "department", "business"] as const) {
    loaded.value[key] = false;
    trees.value[key] = [];
  }
}

/**
 * 逐个把已经展开的节点重新拉一遍。
 * 顺序是「先拉数据，再整体替换 children」，所以展开的分支在整轮刷新过程中一直有内容，
 * 不会出现「子项先消失、再冒出来」的闪动。
 */
async function reloadExpandedNodes(nodes: SourceTreeNode[]) {
  for (const node of nodes) {
    if (!node.expanded || !node.hasChildren) continue;
    try {
      const children = await fetchNodeChildren(node);
      if (children) {
        node.children = preserveNodeState(children, node.children);
        node.loaded = true;
      }
    } catch {
      // 静默刷新失败就留着上一批子节点，别把用户正在看的树清掉。
      continue;
    }
    await reloadExpandedNodes(node.children);
  }
}

async function refresh(silent = false) {
  if (view.value === "favorites" ? !canManageFavorites.value : !canViewDevices.value) return;
  if (refreshInFlight) return;
  refreshInFlight = true;
  try {
    await loadRoot(view.value, true, silent);
    if (error.value) return;
    await reloadExpandedNodes(currentTree.value);
  } finally {
    refreshInFlight = false;
  }
}

function nodeIcon(node: SourceTreeNode) {
  if (node.kind === "channel") return Camera;
  if (node.kind === "device") return deviceTypeIcon(node.device?.deviceType);
  if (node.kind === "favorite-group") return Star;
  return node.key.startsWith("administrative:") || node.key.startsWith("national:") ? MapPin : Folder;
}

function nodeStatus(node: SourceTreeNode) {
  if (node.kind === "channel") return deviceStatusLabel(node.status === 1);
  if (node.kind === "device") return deviceStatusLabel(node.status === 1);
  if (node.kind === "favorite-group")
    return node.favoriteGroup?.unavailableCount
      ? `${node.count} 个通道，${node.favoriteGroup.unavailableCount} 个不可用`
      : `${node.count} 个通道`;
  return node.count ? `${node.onlineCount}/${node.count}` : "空";
}

/* ------------------------------------------------------------------ *
 * 「展开到目标通道」：从通道列表/设备列表带着通道进来时定位并高亮
 * ------------------------------------------------------------------ */
const treeContent = ref<HTMLElement | null>(null);
let revealToken = 0;

function findNodePath(
  nodes: SourceTreeNode[],
  match: (node: SourceTreeNode) => boolean,
  ancestors: SourceTreeNode[] = []
): SourceTreeNode[] | null {
  for (const node of nodes) {
    if (match(node)) return [...ancestors, node];
    if (!node.children.length) continue;
    const found = findNodePath(node.children, match, [...ancestors, node]);
    if (found) return found;
  }
  return null;
}

function findNodeByKey(nodes: SourceTreeNode[], key: string): SourceTreeNode | null {
  for (const node of nodes) {
    if (node.key === key) return node;
    const found = findNodeByKey(node.children, key);
    if (found) return found;
  }
  return null;
}

/**
 * 自上而下把路径展开：目录的静态子节点是现成的，只有设备需要真去拉一次通道。
 *
 * ⛔ 全程按 **key** 重新取节点，不要图省事直接改传进来的那个对象。
 *    每次拉子节点都要等一次网络，而 10 秒一次的静默刷新（`refresh`）会在等待期间
 *    把整棵树重建一遍（所有节点对象换成新的）。这时拿着旧对象写 `expanded`，
 *    等于写在一份已经不在渲染树里的副本上 —— 现象就是「带着通道进来，只展开到省/市，
 *    设备节点仍然是折叠的」。等待期间被重建过（`loaded` 又变回 false）就再拉一次。
 */
async function expandTreePath(path: SourceTreeNode[]) {
  for (const target of path) {
    const key = target.key;
    for (let attempt = 0; attempt < 3; attempt += 1) {
      const node = findNodeByKey(currentTree.value, key);
      if (!node || !node.hasChildren) break;
      if (!node.loaded) await loadNodeChildren(node);
      const fresh = findNodeByKey(currentTree.value, key);
      if (!fresh) break;
      if (!fresh.loaded && attempt < 2) continue;
      fresh.expanded = true;
      break;
    }
  }
}

function scrollTreeRowIntoView(key: string) {
  const row = treeContent.value?.querySelector<HTMLElement>(`[data-node-key="${key}"]`);
  // jsdom 没有 scrollIntoView，测试环境跳过滚动即可。
  row?.scrollIntoView?.({ block: "center" });
}

async function revealChannelInTree(request: { channelId: number; deviceCode?: string } | null | undefined) {
  if (!request || request.channelId <= 0 || !canViewDevices.value) return;
  // 连续两次进入（点了另一路通道）时只认最后一次，避免旧的那次把树滚回去。
  const token = ++revealToken;
  if (!loaded.value[view.value]) await loadRoot(view.value);
  if (token !== revealToken) return;
  const isTargetChannel = (node: SourceTreeNode) => node.kind === "channel" && node.channel?.id === request.channelId;
  let path = findNodePath(currentTree.value, isTargetChannel);
  // 通道行还没加载出来（设备没展开过）⇒ 用国标编码找到设备，再把它的通道拉回来。
  if (!path && request.deviceCode) {
    const devicePath = findNodePath(currentTree.value, node => node.kind === "device" && node.deviceId === request.deviceCode);
    if (devicePath) {
      await expandTreePath(devicePath);
      if (token !== revealToken) return;
      path = findNodePath(currentTree.value, isTargetChannel);
      // 设备刚拉回来就撞上静默刷新时，子节点可能又被换掉了，等一拍再补找一次。
      if (!path) {
        await nextTick();
        if (token !== revealToken) return;
        path = findNodePath(currentTree.value, isTargetChannel);
      }
    }
  }
  if (!path) return;
  await expandTreePath(path);
  if (token !== revealToken) return;
  await nextTick();
  scrollTreeRowIntoView(path[path.length - 1].key);
}

onMounted(async () => {
  if (canManageFavorites.value) await loadFavorites();
  await loadRoot();
  if (unmounted) return;
  // 带着通道进来（通道列表 / 设备列表点「录像」）时，把目标行展开到眼前。
  // 放在 loadRoot 之后：树还没数据时找不到设备节点。
  if (props.revealChannel) void revealChannelInTree(props.revealChannel);
  refreshTimer = window.setInterval(() => {
    if (loading.value || visibleRows.value.some(({ node }) => node.loading)) return;
    void refresh(true);
  }, 10_000);
});

// 通道晚到也算：设备录像页是先拿通道主键、再异步查到设备国标编码的，
// `options` 回来后 `revealChannel` 的身份会变一次，这里接着补上定位。
watch(
  () => props.revealChannel,
  request => {
    if (request) void revealChannelInTree(request);
  }
);

watch(
  () => props.view,
  nextView => {
    if (!nextView || nextView === view.value) return;
    if (nextView === "favorites" && !canManageFavorites.value) return;
    // 宿主从外部指定了目录视图（v-model:view），推拉流视图要让位。
    streamsActive.value = false;
    view.value = nextView;
    void loadRoot(nextView);
  }
);

onBeforeUnmount(() => {
  unmounted = true;
  if (refreshTimer) window.clearInterval(refreshTimer);
  cancelDeviceSearch();
});

defineExpose({ openFavoriteDialogForChannels });
</script>

<template>
  <aside class="playback-source-tree" aria-label="设备树">
    <header class="tree-head">
      <div class="tree-title">
        <FolderTree :size="14" aria-hidden="true" /><span>{{ streamsActive ? "接入流目录" : "设备目录" }}</span>
      </div>
      <div v-if="canViewDevices && !streamsActive" class="tree-summary" role="group" aria-label="设备状态统计">
        <span>
          <i class="filter-status-dot online" aria-hidden="true" />{{ deviceStatusLabel(true) }} {{ deviceOnlineTotal ?? "—" }}
        </span>
        <span>
          <i class="filter-status-dot offline" aria-hidden="true" />{{ deviceStatusLabel(false) }} {{ deviceOfflineTotal ?? "—" }}
        </span>
      </div>
      <div v-if="streamsActive" class="tree-summary" role="group" aria-label="推拉流状态统计">
        <span> <i class="filter-status-dot online" aria-hidden="true" />在线 {{ streamStats.online }} </span>
        <span> <i class="filter-status-dot offline" aria-hidden="true" />离线 {{ streamStats.offline }} </span>
      </div>
      <div class="tree-head-actions">
        <button
          v-if="view !== 'favorites' && !streamsActive"
          class="tree-icon-button tree-filter-toggle"
          :class="{ active: hasDeviceFilters }"
          data-test="device-filter-toggle"
          type="button"
          :aria-label="hasDeviceFilters ? '筛选设备（已启用）' : '筛选设备'"
          :title="hasDeviceFilters ? '筛选设备（已启用）' : '筛选设备'"
          :aria-expanded="filtersOpen"
          aria-controls="device-tree-filters"
          @click="filtersOpen = !filtersOpen"
        >
          <ListFilter :size="14" />
        </button>
        <!-- 推拉流沿用同一个漏斗：折叠状态住在流列表里，这里只转发点击 -->
        <button
          v-if="streamsActive"
          class="tree-icon-button tree-filter-toggle"
          :class="{ active: streamStats.hasFilters }"
          data-test="ingress-filter-toggle"
          type="button"
          :aria-label="streamStats.hasFilters ? '筛选推拉流（已启用）' : '筛选推拉流'"
          :title="streamStats.hasFilters ? '筛选推拉流（已启用）' : '筛选推拉流'"
          :aria-expanded="streamStats.filtersOpen"
          aria-controls="ingress-source-filters"
          @click="emit('toggleStreamFilters')"
        >
          <ListFilter :size="14" />
        </button>
        <button
          class="tree-icon-button tree-refresh uvp-refresh-btn"
          type="button"
          :aria-label="streamsActive ? '刷新推拉流列表' : '刷新设备树'"
          :title="streamsActive ? '刷新推拉流列表' : '刷新设备树'"
          @click="handleRefresh"
        >
          <RefreshCw :size="14" :class="{ spin: loading }" />
        </button>
      </div>
    </header>

    <div class="tree-views" role="tablist" aria-label="设备树视图">
      <button
        v-for="option in viewOptions"
        :key="option.value"
        :data-test="`source-view-${option.value}`"
        type="button"
        role="tab"
        :aria-selected="!streamsActive && view === option.value"
        :class="{ active: !streamsActive && view === option.value }"
        @click="changeView(option.value)"
      >
        <component :is="option.icon" :size="13" aria-hidden="true" /><span>{{ option.label }}</span>
      </button>
      <!-- 推拉流是扁平列表，不进 `view`：激活时只把内容区换成宿主插槽，目录状态原样保留 -->
      <button
        v-if="showStreams"
        data-test="source-view-streams"
        type="button"
        role="tab"
        :aria-selected="streamsActive"
        :class="{ active: streamsActive }"
        @click="activateStreams"
      >
        <ArrowLeftRight :size="13" aria-hidden="true" /><span>推拉流</span>
      </button>
    </div>

    <template v-if="streamsActive">
      <slot name="streams" />
    </template>
    <template v-else>
      <div class="tree-search">
        <!-- label 只包住「图标 + 输入框」：button 属于 labelable 元素，塞进 label 里
           点清空会连带激活输入框，标准里也不允许。 -->
        <label class="tree-search-field">
          <Search :size="13" aria-hidden="true" />
          <input
            v-model="deviceKeyword"
            data-test="device-search"
            type="search"
            aria-label="搜索设备名称或国标编号"
            placeholder="搜索设备名称或国标编号"
            @input="scheduleDeviceSearch"
            @keydown.enter.prevent="applyDeviceSearch"
          />
        </label>
        <button
          v-if="deviceKeyword"
          data-test="clear-device-search"
          type="button"
          aria-label="清空设备搜索"
          title="清空设备搜索"
          @click="clearDeviceSearch"
        >
          <X :size="13" />
        </button>
      </div>

      <div v-if="view !== 'favorites' && filtersOpen" id="device-tree-filters" class="tree-filters" aria-label="设备筛选条件">
        <div class="device-status-filter" role="group" aria-label="设备状态筛选">
          <button
            data-test="device-status-all"
            type="button"
            :aria-pressed="deviceStatusFilter === ''"
            :class="{ active: deviceStatusFilter === '' }"
            @click="changeDeviceStatus('')"
          >
            全部
          </button>
          <button
            data-test="device-status-online"
            type="button"
            :aria-pressed="deviceStatusFilter === 'online'"
            :class="{ active: deviceStatusFilter === 'online' }"
            @click="changeDeviceStatus('online')"
          >
            <i class="filter-status-dot online" aria-hidden="true" />在线
          </button>
          <button
            data-test="device-status-offline"
            type="button"
            :aria-pressed="deviceStatusFilter === 'offline'"
            :class="{ active: deviceStatusFilter === 'offline' }"
            @click="changeDeviceStatus('offline')"
          >
            <i class="filter-status-dot offline" aria-hidden="true" />离线
          </button>
        </div>
      </div>

      <div v-if="error" class="tree-error" role="alert">
        {{ error }}<button type="button" @click="refresh()" class="uvp-refresh-text">重试</button>
      </div>
      <a-spin :loading="loading" class="tree-loading">
        <div ref="treeContent" class="tree-content" role="tree">
          <div
            v-for="{ node, level } in visibleRows"
            :key="node.key"
            class="tree-row"
            :class="{
              used: node.kind === 'channel' && node.channel && isUsed(node.channel),
              selected:
                node.kind === 'channel' && node.channel && selectedChannelId != null && node.channel.id === selectedChannelId,
              offline: (node.kind === 'device' || node.kind === 'channel') && node.status !== 1
            }"
            :style="{ paddingLeft: `${8 + level * 14}px` }"
            :data-node-key="node.key"
            role="treeitem"
            :aria-expanded="node.hasChildren ? node.expanded : undefined"
          >
            <button
              class="twist-button"
              :class="{ hidden: !node.hasChildren, expanded: node.expanded }"
              type="button"
              :disabled="!node.hasChildren || node.loading"
              aria-label="展开或收起"
              @click.stop="toggle(node)"
            >
              <ChevronRight :size="12" />
            </button>
            <button class="tree-node" type="button" :disabled="!channelSelectable(node)" @click="choose(node)">
              <component :is="nodeIcon(node)" :size="13" aria-hidden="true" />
              <span class="node-name">{{ node.name }}</span>
              <span v-if="node.kind === 'directory' || node.kind === 'favorite-group'" class="node-status">{{
                nodeStatus(node)
              }}</span>
              <span
                v-else
                class="node-status-dot"
                :class="node.status === 1 ? 'online' : 'offline'"
                role="img"
                :aria-label="nodeStatus(node)"
                :title="nodeStatus(node)"
              />
            </button>
            <button
              v-if="node.kind === 'channel' && node.channel && !isChannelFavorite(node.channel)"
              class="favorite-toggle"
              type="button"
              aria-label="收藏通道"
              title="收藏通道"
              :disabled="!canManageFavorites"
              @click.stop="openFavoriteDialog(node)"
            >
              <Star :size="14" aria-hidden="true" />
            </button>
            <a-popconfirm
              v-if="node.kind === 'channel' && node.favoriteGroupId"
              :content="`确认移除“${node.channel ? displayChannelName(node.channel) : ''}”吗？`"
              type="warning"
              @ok="removeFavoriteChannel(node)"
              :ok-button-props="{ status: 'danger' }"
            >
              <button
                class="favorite-remove"
                type="button"
                aria-label="移除收藏通道"
                title="移除收藏通道"
                :disabled="!canManageFavorites"
                @click.stop
              >
                <Trash2 :size="13" aria-hidden="true" />
              </button>
            </a-popconfirm>
            <button
              v-if="node.kind === 'favorite-group' && node.favoriteGroup"
              class="favorite-play"
              type="button"
              :data-test="`favorite-group-play-${node.favoriteGroup.id}`"
              aria-label="播放收藏组"
              title="播放收藏组"
              :disabled="!canManageFavorites"
              @click.stop="emit('selectGroup', node.favoriteGroup)"
            >
              <Play :size="14" aria-hidden="true" />
            </button>
            <a-popconfirm
              v-if="node.kind === 'favorite-group' && node.favoriteGroup"
              :content="`确认删除收藏组“${node.favoriteGroup.name}”吗？`"
              type="warning"
              @ok="removeFavoriteGroup(node)"
              :ok-button-props="{ status: 'danger' }"
            >
              <button
                class="favorite-remove"
                type="button"
                aria-label="删除收藏组"
                title="删除收藏组"
                :disabled="!canManageFavorites"
                @click.stop
              >
                <Trash2 :size="13" aria-hidden="true" />
              </button>
            </a-popconfirm>
          </div>
          <div v-if="!loading && !visibleRows.length" class="tree-empty">
            {{
              view === "devices" && hasDeviceFilters
                ? "当前筛选条件下暂无设备"
                : view === "favorites"
                  ? "暂无收藏组"
                  : "暂无设备或通道"
            }}
          </div>
        </div>
      </a-spin>
      <div v-if="view === 'devices' && canViewDevices" class="tree-pagination" :aria-label="`共 ${deviceListTotal} 台设备`">
        <span class="device-total">共 {{ deviceListTotal }} 台</span>
        <a-pagination
          simple
          size="mini"
          :current="devicePage"
          :page-size="devicePageSize"
          :total="Math.max(1, deviceListTotal)"
          :disabled="deviceListTotal <= devicePageSize"
          @change="changeDevicePage"
        />
      </div>
    </template>
    <div v-if="canManageFavorites && favoriteDialogVisible" class="favorite-dialog-backdrop" @click.self="closeFavoriteDialog">
      <section class="favorite-dialog" role="dialog" aria-modal="true" aria-labelledby="favorite-dialog-title">
        <header>
          <strong id="favorite-dialog-title">收藏通道</strong
          ><button type="button" aria-label="关闭收藏组弹窗" title="关闭" @click="closeFavoriteDialog">
            <X :size="16" aria-hidden="true" />
          </button>
        </header>
        <p>
          {{
            favoriteDialogChannels.length > 1
              ? `将当前 ${favoriteDialogChannels.length} 个播放通道加入收藏组`
              : `将“${favoriteDialogChannel ? displayChannelName(favoriteDialogChannel) : ""}”加入收藏组`
          }}
        </p>
        <div class="favorite-dialog-modes" role="tablist" aria-label="收藏方式">
          <button
            type="button"
            role="tab"
            :aria-selected="favoriteDialogMode === 'existing'"
            :class="{ active: favoriteDialogMode === 'existing' }"
            @click="
              favoriteDialogMode = 'existing';
              favoriteDialogError = '';
            "
          >
            选择已有组
          </button>
          <button
            type="button"
            role="tab"
            :aria-selected="favoriteDialogMode === 'new'"
            :class="{ active: favoriteDialogMode === 'new' }"
            @click="
              favoriteDialogMode = 'new';
              favoriteDialogError = '';
            "
          >
            新建组
          </button>
        </div>
        <div v-if="favoriteDialogMode === 'existing'" class="favorite-dialog-field">
          <label for="favorite-group-select">收藏组</label>
          <a-select
            id="favorite-group-select"
            v-model="favoriteDialogGroupId"
            data-test="favorite-group-select"
            aria-label="选择已有收藏组"
            placeholder="请选择收藏组"
            allow-clear
            size="small"
            style="width: 100%"
          >
            <a-option v-for="group in favoriteGroups" :key="group.id" :value="String(group.id)"
              >{{ group.name }}（{{ group.channels.length }} 个）</a-option
            >
          </a-select>
          <span v-if="!favoriteGroups.length" class="favorite-dialog-hint">暂无已有组，请切换到“新建组”</span>
          <span v-else class="favorite-dialog-hint">已在组内的设备不会重复添加</span>
        </div>
        <div v-else class="favorite-dialog-field">
          <label for="favorite-group-name">新建组名称</label>
          <input
            id="favorite-group-name"
            v-model="favoriteGroupName"
            data-test="favorite-group-name"
            type="text"
            maxlength="64"
            autofocus
            placeholder="输入组名，例如：园区重点通道"
            aria-label="新建收藏组名称"
            @keyup.enter="saveFavoriteGroup"
          />
          <span class="favorite-dialog-hint">组名不能与已有组重复</span>
        </div>
        <p v-if="favoriteDialogError" class="favorite-dialog-error" role="alert">{{ favoriteDialogError }}</p>
        <footer>
          <button type="button" class="dialog-secondary" @click="closeFavoriteDialog">取消</button
          ><button type="button" class="dialog-primary" data-test="save-favorite-group" @click="saveFavoriteGroup">
            保存收藏
          </button>
        </footer>
      </section>
    </div>
  </aside>
</template>

<style scoped>
.playback-source-tree {
  position: relative;
  display: flex;
  flex: 1 1 auto;
  flex-direction: column;
  min-width: 0;
  min-height: 0;
  color: var(--uvp-text-secondary);
}
.tree-head,
.tree-head-actions {
  display: flex;
  align-items: center;
}
.tree-head {
  gap: 8px;
  justify-content: space-between;
  height: 42px;
  min-height: 42px;
  padding: 0 10px 0 14px;
  border-bottom: 1px solid var(--uvp-panel-border);
}

.tree-title {
  display: flex;
  flex: 0 0 auto;
  gap: 7px;
  align-items: center;
  font-size: 13px;
  font-weight: 620;
  color: var(--uvp-text-primary);
}
.tree-summary {
  display: flex;
  flex-wrap: wrap;
  gap: 2px 8px;
  align-items: center;
  margin-left: auto;
  font-size: 11px;
  font-variant-numeric: tabular-nums;
  line-height: 1.2;
  color: var(--uvp-text-secondary);
}
.tree-summary > span {
  display: inline-flex;
  gap: 3px;
  align-items: center;
  white-space: nowrap;
}
.device-total {
  font-size: 10px;
  font-weight: 500;
  color: var(--uvp-text-tertiary);
}
.tree-head-actions {
  flex: 0 0 auto;
  gap: 2px;
}
.tree-icon-button {
  position: relative;
  display: inline-grid;
  place-items: center;
  width: 26px;
  height: 26px;
  padding: 0;
  color: var(--uvp-text-tertiary);
  cursor: pointer;
  background: transparent;
  border: 0;
  border-radius: 5px;
}
.tree-icon-button:hover,
.tree-filter-toggle[aria-expanded="true"],
.tree-filter-toggle.active {
  color: var(--uvp-brand);
  background: var(--uvp-sidebar-active-bg);
}
.tree-filter-toggle.active::after {
  position: absolute;
  top: 4px;
  right: 4px;
  width: 5px;
  height: 5px;
  content: "";
  background: var(--uvp-brand);
  border: 1px solid var(--zlm-card);
  border-radius: 50%;
}

/* 页签不再横向滚动：窄栏里滚成两个 + 箭头的观感最差（见 2026-11-21 老板截图）。
   固定 3 列（与设备列表页的 .directory-switch 同列数）：五个视图排成 3 + 2，
   240px（设备录像）和 280px（多屏播放）下都是同一副摆法，不会再被箭头藏起来。 */
.tree-views {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 2px;
  padding: 2px;
  margin: 10px 12px 8px;
  background: var(--uvp-list-toolbar-bg);
  border: 1px solid var(--uvp-panel-border);
  border-radius: 6px;
}
.tree-views button {
  position: relative;
  display: inline-flex;
  gap: 3px;
  align-items: center;
  justify-content: center;
  min-width: 0;
  height: 28px;
  padding: 0 3px;
  font-size: 11px;
  color: var(--uvp-text-tertiary);
  white-space: nowrap;
  cursor: pointer;
  background: transparent;
  border: 1px solid transparent;
  border-radius: 4px;
  transition:
    color 0.15s ease,
    background 0.15s ease,
    border-color 0.15s ease,
    box-shadow 0.15s ease;
}
.tree-views button > svg {
  flex: 0 0 auto;
}
.tree-views button:hover:not(.active) {
  color: var(--uvp-text-primary);
  background: var(--uvp-sidebar-active-bg);
}
.tree-views button:focus-visible {
  outline: 2px solid var(--uvp-brand);
  outline-offset: 1px;
}
.tree-views button.active {
  font-weight: 650;
  color: var(--uvp-brand-strong, var(--uvp-brand));
  background: var(--uvp-panel-bg);
  box-shadow: 0 0 0 1px var(--uvp-panel-border);
}
.tree-filters {
  flex: 0 0 auto;
  padding: 6px;
  margin: 0 12px 8px;
  border: 1px solid var(--uvp-panel-border);
  border-radius: 6px;
}
.device-status-filter {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 2px;
  margin-bottom: 6px;
}
.device-status-filter button {
  display: flex;
  gap: 5px;
  align-items: center;
  justify-content: center;
  min-width: 0;
  height: 26px;
  padding: 0 4px;
  font: inherit;
  font-size: 11px;
  color: var(--uvp-text-tertiary);
  cursor: pointer;
  background: transparent;
  border: 0;
  border-radius: 4px;
}
.device-status-filter button:hover {
  color: var(--uvp-text-primary);
  background: var(--uvp-sidebar-active-bg);
}
.device-status-filter button.active {
  font-weight: 600;
  color: var(--uvp-text-primary);
  background: var(--uvp-panel-bg);
  box-shadow: 0 0 0 1px var(--uvp-panel-border);
}
.filter-status-dot {
  flex: 0 0 6px;
  width: 6px;
  height: 6px;
  border-radius: 50%;
}
.filter-status-dot.online {
  background: #10b981;
}
.filter-status-dot.offline {
  background: #ef4444;
}

/* 与「设备列表」页的 .directory-search 同构：整行常显，不再藏进筛选面板 */
.tree-search {
  display: flex;
  flex: 0 0 32px;
  gap: 7px;
  align-items: center;
  height: 32px;
  padding: 0 9px;
  margin: 0 12px 8px;
  color: var(--uvp-text-tertiary);
  background: var(--uvp-page-bg);
  border: 1px solid var(--uvp-panel-border);
  border-radius: 6px;
}
.tree-search-field {
  display: flex;
  flex: 1;
  gap: 7px;
  align-items: center;
  min-width: 0;
  height: 100%;
}
.tree-search-field input {
  flex: 1;
  min-width: 0;
  height: 100%;
  padding: 0;
  font: inherit;
  font-size: 12px;
  color: var(--uvp-text-primary);
  outline: 0;
  background: transparent;
  border: 0;
}
.tree-search:focus-within {
  color: var(--uvp-brand);
  border-color: var(--uvp-brand);
}
.tree-search input::placeholder {
  color: var(--uvp-text-tertiary);
}
.tree-search button {
  display: inline-grid;
  flex: 0 0 22px;
  place-items: center;
  width: 22px;
  height: 22px;
  padding: 0;
  color: var(--uvp-text-tertiary);
  cursor: pointer;
  background: transparent;
  border: 0;
  border-radius: 4px;
}
.tree-search button:hover {
  color: var(--uvp-text-primary);
  background: var(--uvp-sidebar-active-bg);
}
.tree-loading {
  flex: 1;
  min-width: 0;
  min-height: 0;
  overflow: hidden;
}
.tree-content {
  box-sizing: border-box;
  width: 100%;
  min-width: 0;
  height: 100%;
  min-height: 120px;
  padding: 2px 6px 10px;
  overflow: auto;
  scrollbar-gutter: stable;
}
.tree-row {
  box-sizing: border-box;
  display: flex;
  align-items: center;
  width: 100%;
  min-width: 0;
  height: 32px;
  border-radius: 5px;
}
.tree-row:hover {
  background: var(--uvp-sidebar-active-bg);
}
.tree-row.used {
  background: color-mix(in srgb, var(--uvp-brand) 8%, transparent);
}
.tree-row.selected {
  background: var(--uvp-sidebar-active-bg);
  box-shadow: inset 2px 0 0 var(--uvp-brand);
}
.tree-row.selected .node-name {
  font-weight: 500;
  color: var(--uvp-text-primary);
}
.twist-button {
  display: inline-grid;
  flex: 0 0 22px;
  place-items: center;
  width: 22px;
  height: 22px;
  padding: 0;
  color: var(--uvp-text-tertiary);
  cursor: pointer;
  background: transparent;
  border: 0;
  border-radius: 5px;
  transition: transform 0.15s ease;
}
.twist-button:hover:not(:disabled) {
  color: var(--uvp-brand);
  background: var(--uvp-sidebar-active-bg);
}
.twist-button.expanded {
  transform: rotate(90deg);
}
.twist-button.hidden {
  visibility: hidden;
}
.tree-node {
  display: flex;
  flex: 1;
  gap: 8px;
  align-items: center;
  min-width: 0;
  height: 100%;
  padding: 0 8px 0 6px;
  font: inherit;
  color: var(--uvp-text-secondary);
  text-align: left;
  cursor: pointer;
  background: transparent;
  border: 0;
}
.tree-node:disabled {
  cursor: not-allowed;
}
.tree-node > svg {
  flex: 0 0 auto;
  color: var(--uvp-brand);
}
.favorite-toggle {
  display: inline-grid;
  flex: 0 0 24px;
  place-items: center;
  width: 24px;
  height: 24px;
  padding: 0;
  margin-right: 4px;
  color: var(--uvp-text-tertiary);
  cursor: pointer;
  background: transparent;
  border: 0;
  border-radius: 4px;
}
.favorite-toggle:hover,
.favorite-toggle.active {
  color: var(--zlm-warn-500);
  background: var(--uvp-sidebar-active-bg);
}
.favorite-remove {
  display: inline-grid;
  flex: 0 0 20px;
  place-items: center;
  width: 20px;
  height: 22px;
  padding: 0;
  margin-right: 0;
  color: var(--uvp-danger);
  cursor: pointer;
  background: transparent;
  border: 0;
  border-radius: 4px;
}
.favorite-remove:hover {
  color: var(--uvp-danger);
  background: var(--uvp-sidebar-active-bg);
}
.favorite-play {
  display: inline-grid;
  flex: 0 0 22px;
  place-items: center;
  width: 22px;
  height: 22px;
  padding: 0;
  margin-right: 0;
  color: var(--uvp-brand);
  cursor: pointer;
  background: transparent;
  border: 1px solid var(--uvp-panel-border);
  border-radius: 4px;
}
.favorite-play:hover {
  background: var(--uvp-sidebar-active-bg);
  border-color: var(--uvp-brand);
}
.tree-row.offline .tree-node > svg {
  color: var(--uvp-text-tertiary);
}
.tree-row.offline .node-name {
  color: var(--uvp-text-secondary);
}
.node-name {
  flex: 1;
  min-width: 0;
  overflow: hidden;
  text-overflow: ellipsis;
  font-size: 12px;
  color: var(--uvp-text-primary);
  white-space: nowrap;
}
.node-status {
  flex: 0 0 auto;
  font-size: 10px;
  color: var(--uvp-text-tertiary);
}
.node-status-dot {
  position: relative;
  flex: 0 0 18px;
  width: 18px;
  height: 100%;
  margin-left: 8px;
}
.node-status-dot::after {
  position: absolute;
  top: 50%;
  left: 50%;
  width: 6px;
  height: 6px;
  content: "";
  border-radius: 50%;
  transform: translate(-50%, -50%);
}
.node-status-dot.online::after {
  background: #10b981;
}
.node-status-dot.offline::after {
  background: #ef4444;
}
.tree-error {
  display: flex;
  gap: 8px;
  align-items: center;
  padding: 10px 12px;
  font-size: 12px;
  color: var(--uvp-danger);
}
.tree-error button {
  padding: 0;
  font: inherit;
  color: var(--uvp-brand);
  cursor: pointer;
  background: transparent;
  border: 0;
}
.tree-empty {
  display: grid;
  place-items: center;
  min-height: 120px;
  font-size: 12px;
  color: var(--uvp-text-tertiary);
}
.favorite-dialog-backdrop {
  position: fixed;
  inset: 0;
  z-index: 1000;
  display: grid;
  place-items: center;
  padding: 16px;
  background: rgb(15 23 42 / 20%);
}
.favorite-dialog {
  width: min(320px, 100%);
  padding: 16px;
  color: var(--uvp-text-primary);
  background: var(--zlm-card);
  border: 1px solid var(--uvp-panel-border);
  border-radius: 8px;
  box-shadow: 0 12px 30px rgb(15 23 42 / 18%);
}
.favorite-dialog header,
.favorite-dialog footer {
  display: flex;
  gap: 8px;
  align-items: center;
  justify-content: space-between;
}
.favorite-dialog header {
  padding-bottom: 10px;
  border-bottom: 1px solid var(--uvp-panel-border);
}
.favorite-dialog header button {
  display: inline-grid;
  place-items: center;
  width: 26px;
  height: 26px;
  padding: 0;
  color: var(--uvp-text-tertiary);
  cursor: pointer;
  background: transparent;
  border: 0;
  border-radius: 4px;
}
.favorite-dialog header button:hover {
  color: var(--uvp-text-primary);
  background: var(--uvp-sidebar-active-bg);
}
.favorite-dialog > p {
  margin: 12px 0 8px;
  font-size: 12px;
}
.favorite-dialog-modes {
  display: grid;
  grid-template-columns: repeat(2, minmax(0, 1fr));
  gap: 2px;
  padding: 2px;
  margin: 14px 0 12px;
  background: var(--uvp-list-toolbar-bg);
  border: 1px solid var(--uvp-panel-border);
  border-radius: 5px;
}
.favorite-dialog-modes button {
  height: 28px;
  font: inherit;
  font-size: 11px;
  color: var(--uvp-text-tertiary);
  cursor: pointer;
  background: transparent;
  border: 0;
  border-radius: 4px;
}
.favorite-dialog-modes button:hover {
  color: var(--uvp-text-primary);
  background: var(--uvp-sidebar-active-bg);
}
.favorite-dialog-modes button:disabled {
  color: var(--uvp-text-tertiary);
  cursor: not-allowed;
  opacity: 0.55;
}
.favorite-dialog-modes button.active {
  font-weight: 600;
  color: var(--uvp-brand);
  background: var(--uvp-panel-bg);
  box-shadow: 0 0 0 1px var(--uvp-panel-border);
}
.favorite-dialog-field {
  display: grid;
  gap: 6px;
}
.favorite-dialog-field label {
  font-size: 11px;
  color: var(--uvp-text-secondary);
}
.favorite-dialog select {
  box-sizing: border-box;
  width: 100%;
  height: 34px;
  padding: 0 9px;
  font: inherit;
  font-size: 12px;
  color: var(--uvp-text-primary);
  outline: 0;
  background: var(--uvp-panel-bg);
  border: 1px solid var(--uvp-panel-border);
  border-radius: 5px;
}
.favorite-dialog select:focus {
  border-color: var(--uvp-brand);
}
.favorite-dialog input {
  box-sizing: border-box;
  width: 100%;
  height: 34px;
  padding: 0 9px;
  font: inherit;
  font-size: 12px;
  color: var(--uvp-text-primary);
  outline: 0;
  background: var(--uvp-panel-bg);
  border: 1px solid var(--uvp-panel-border);
  border-radius: 5px;
}
.favorite-dialog input:focus {
  border-color: var(--uvp-brand);
}
.favorite-dialog-hint {
  display: block;
  margin-top: 7px;
  font-size: 10px;
  color: var(--uvp-text-tertiary);
}
.favorite-dialog-error {
  font-size: 11px;
  color: var(--uvp-danger);
}
.favorite-dialog footer {
  justify-content: flex-end;
  margin-top: 16px;
}
.favorite-dialog .dialog-secondary,
.favorite-dialog .dialog-primary {
  height: 30px;
  padding: 0 11px;
  font: inherit;
  font-size: 11px;
  cursor: pointer;
  border-radius: 5px;
}
.favorite-dialog .dialog-secondary {
  color: var(--uvp-text-secondary);
  background: transparent;
  border: 1px solid var(--uvp-panel-border);
}
.favorite-dialog .dialog-primary {
  color: var(--uvp-solid-text);
  background: var(--uvp-solid-bg);
  border: 1px solid var(--uvp-brand);
}
.tree-pagination {
  box-sizing: border-box;
  display: flex;
  flex: 0 0 auto;
  flex-wrap: wrap;
  gap: 2px 8px;
  align-items: center;
  justify-content: space-between;
  min-height: 25px;
  padding: 0 12px;
  border-top: 1px solid var(--uvp-panel-border);
}
.spin {
  animation: source-tree-spin 0.9s linear infinite;
}

@keyframes source-tree-spin {
  to {
    transform: rotate(360deg);
  }
}
</style>
