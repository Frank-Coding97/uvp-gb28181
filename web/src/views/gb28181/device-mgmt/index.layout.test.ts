import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";

import { hasMarkup, hasRuleBlock, ruleBlocks, squash } from "@/test/source-assert";

const source = readFileSync(resolve(process.cwd(), "src/views/gb28181/device-mgmt/index.vue"), "utf8");

describe("device management toolbar layout", () => {
  it("omits the talk audio codec from device forms and save requests", () => {
    expect(source).not.toContain('field="talkAudioCodec"');
    expect(source).not.toMatch(/\btalkAudioCodec\s*:/);
  });

  it("opens the shared playback console instead of mounting a route-local player", () => {
    expect(source).toContain('import { usePlaybackConsoleStore } from "@/store/modules/playback-console"');
    expect(source).toContain("playbackConsole.open(record);");
    expect(source).not.toContain("<PlayConsoleLinked");
  });

  it("uses one workspace-wide toolbar before the catalog and content panes", () => {
    const toolbarIndex = source.indexOf('class="workspace-toolbar"');
    const catalogIndex = source.indexOf('class="catalog-pane"');
    const contentIndex = source.indexOf('class="content-pane"');

    expect(toolbarIndex).toBeGreaterThan(-1);
    expect(toolbarIndex).toBeLessThan(catalogIndex);
    expect(toolbarIndex).toBeLessThan(contentIndex);
    expect(source).not.toContain('class="device-stats-zone"');
    expect(source).not.toContain('class="snow-fill-inner device-mgmt-page"');
    expect(source).not.toContain('class="content-topbar"');
    expect(source).not.toContain('class="main-head"');
  });

  it("removes unused controls and names the view buttons", () => {
    expect(source).not.toContain("<SlidersHorizontal");
    expect(source).not.toContain("<Settings2");
    expect(source).not.toContain("<Download");
    expect(source).toContain(':aria-label="`${item.label}视图`"');
    expect(source).toContain(':aria-pressed="viewMode === item.value"');
  });

  it("keeps status beside the right-aligned action group", () => {
    const statusIndex = source.indexOf('class="device-stats"');
    const actionsIndex = source.indexOf('class="toolbar-actions"');

    expect(statusIndex).toBeGreaterThan(-1);
    expect(actionsIndex).toBeGreaterThan(-1);
    expect(statusIndex).toBeLessThan(actionsIndex);
    for (const control of ['class="cmdk"', 'class="view-switch"', "create-device-btn", "refresh-control", "status-select"]) {
      expect(source.indexOf(control)).toBeGreaterThan(actionsIndex);
    }
    expect(source).toContain(".workspace-toolbar :deep(.uvp-search-panel__fields)");
    expect(source).toContain("flex: 1 1 100%;");
  });

  it("orders toolbar controls by usage frequency", () => {
    const controls = ['class="view-switch"', 'class="cmdk"', "status-select", "refresh-control", "create-device-btn"];
    const positions = controls.map(control => source.indexOf(control));

    expect(positions.every(position => position > -1)).toBe(true);
    expect(positions).toEqual([...positions].sort((left, right) => left - right));
    expect(source).not.toContain("order: 10;");
  });

  it("uses the outer page shell as the only workspace surface", () => {
    const workspaceRule = source.match(/\.workspace\s*\{([^}]*)\}/)?.[1] || "";
    const toolbarSurfaceRule = source.match(/\.workspace-toolbar :deep\(\.uvp-search-panel__surface\)\s*\{([^}]*)\}/)?.[1] || "";
    const paneRule = source.match(/\.catalog-pane,\s*\.content-pane\s*\{([^}]*)\}/)?.[1] || "";
    const catalogRule = source.match(/\.catalog-pane\s*\{([^}]*)\}/)?.[1] || "";

    expect(workspaceRule).toContain("gap: 0;");
    expect(toolbarSurfaceRule).toContain("background: transparent;");
    expect(toolbarSurfaceRule).toContain("border-radius: 0;");
    expect(toolbarSurfaceRule).toContain("box-shadow: none;");
    expect(paneRule).not.toContain("background:");
    expect(paneRule).not.toContain("border-radius:");
    expect(paneRule).not.toContain("box-shadow:");
    expect(catalogRule).toContain("border-right: 1px solid var(--uvp-panel-border);");
  });

  it("keeps device and channel lists available while exposing device context actions", () => {
    expect(source).toContain("<DirectoryPanel");
    expect(source).toContain('@device-select="onDirectoryDeviceSelect"');
    expect(source).not.toContain("<DeviceTreePanel");
    expect(source).not.toContain('class="navigation-tabs"');
    expect(source).not.toContain("DeviceBatchManager");
    expect(source).toContain('class="segmented asset-kind-switch"');
    expect(source).toContain('data-asset-kind="device"');
    expect(source).toContain('data-asset-kind="channel"');
    expect(source).toContain(':data="devices"');
    expect(source).toContain(':data="channels"');
    expect(source).toContain('title="所属设备"');
    for (const action of [
      "openDevice",
      "handleRefreshDeviceCatalog",
      "openStatusEvents",
      "openSubscriptionManager",
      "openEditDeviceModal",
      // ⛔ 2026-11-04：设备头「更多」下拉里的删除项仍然只能弹窗 —— doption 一点下拉就收起，
      //   挂在它身上的 a-popconfirm 会随之卸载。所以这里钉的是弹窗入口
      //   requestDeleteDeviceFromMenu，而不是执行函数 handleDeleteDevice（后者的气泡入口
      //   在表格行内与卡片按钮上，由各页面自己的用例覆盖）。
      "requestDeleteDeviceFromMenu"
    ]) {
      expect(source).toContain(`${action}(selectedDevice)`);
    }
  });

  it("sizes both action columns for every action they can render at once", () => {
    const flat = squash(source);

    // 设备表与通道表各有 7 个动作(通道「直播中」会多出一个「停止」);列宽不够时,
    // 那一行的按钮会溢出单元格、被表格右缘裁掉,并让该行看起来与表头「错位」。
    for (const dataSource of [':data="channels"', ':data="devices"']) {
      const tableStart = flat.indexOf(dataSource);
      const tableEnd = flat.indexOf("</a-table>", tableStart);
      expect(tableStart).toBeGreaterThan(-1);
      expect(tableEnd).toBeGreaterThan(tableStart);

      const table = flat.slice(tableStart, tableEnd);
      const columnStart = table.indexOf('title="操作"');
      expect(columnStart).toBeGreaterThan(-1);
      const column = table.slice(columnStart, table.indexOf("</a-table-column>", columnStart));

      const actionCount = (column.match(/uvp-table-action--/g) || []).length;
      const width = Number(column.match(/:width="(\d+)"/)?.[1]);
      // 单个动作 50px(内边距 4+4、图标 13、图标与文字间隙 3、两个汉字 26)+ 动作间 1px gap
      // + 单元格左右各 16px 内边距
      const required = actionCount * 50 + (actionCount - 1) + 32;

      expect(actionCount).toBeGreaterThan(0);
      expect(width).toBeGreaterThanOrEqual(required);
    }
  });

  it("centers both action columns so the gaps on either side stay symmetric", () => {
    // ⛔ 契约：操作列必须 align="center"（全仓列表页主流写法）。
    //   `.uvp-table-actions` 是 inline-flex，只在自己盒子内居中；单元格默认左对齐 ⇒
    //   列宽 400/420 而按钮组只有 ~350，整组贴左、右侧空出一大截
    //   （2026-11-04 老板截图指出"全部居左了"）。
    const flat = squash(source);

    for (const dataSource of [':data="channels"', ':data="devices"']) {
      const tableStart = flat.indexOf(dataSource);
      const tableEnd = flat.indexOf("</a-table>", tableStart);
      expect(tableStart).toBeGreaterThan(-1);
      expect(tableEnd).toBeGreaterThan(tableStart);

      const table = flat.slice(tableStart, tableEnd);
      const columnStart = table.indexOf('title="操作"');
      expect(columnStart).toBeGreaterThan(-1);
      const column = table.slice(columnStart, table.indexOf("</a-table-column>", columnStart));

      expect(column, `${dataSource} 的操作列要居中`).toContain('align="center"');
    }
  });

  it("only pins the action column when the table viewport is wide enough", () => {
    // ⛔ 固定列会「永久吃掉」一块可视宽度：操作列要 400/420px，容器一窄，
    //   中间的「流传输模式 / 播放码流」等列就被压在固定列底下，横滚也像"没这列"
    //   （2026-11-04 老板反馈"表格模式怎么没有流传输模式的选择，卡片上就有"）。
    //   所以固定与否必须跟着容器宽度走，不许写死 fixed="right"。
    expect(source).not.toMatch(/title="操作"[^>]*fixed="right"/);
    expect(source.match(/:fixed="stickTableActions \? 'right' : ''"/g)).toHaveLength(2);
    expect(source).toContain("const stickTableActions = computed(() => tableViewWidth.value >= 900)");
    expect(source).toContain('ref="tableViewRef"');
  });

  it("keeps the double-click drilldown free of any floating hint", () => {
    // 2026-10-05 老板要求去掉设备列表上跟随光标的「双击进入通道」浮层。
    // 双击下钻本身保留(onDeviceDblclick 仍在),这里钉住"不要再挂回来"。
    expect(source).not.toContain("DrilldownHint");
    expect(source).not.toContain("drilldown-hint");
    expect(source).not.toContain("双击进入通道");
    expect(source).not.toContain("@mousemove=");
    expect(source).not.toContain("@mouseleave=");
  });

  it("keeps offline channel snapshots at normal color and opacity", () => {
    expect(source).not.toContain(".channel-snapshot.offline { color: var(--uvp-text-tertiary); opacity: 0.72; }");
    expect(source).not.toContain("filter: grayscale(1);");
    expect(source).not.toContain(".channel-snapshot.offline .channel-snapshot-image");
  });

  it("refreshes overwritten snapshot files when snapshotAt changes", () => {
    expect(source).toContain("function snapshotImageUrl");
    expect(source).toContain("snapshotAt");
    expect(source).toContain(':src="snapshotImageUrl(record)"');
    expect(source).toContain(':src="snapshotImageUrl(item)"');
    expect(source).not.toContain(':src="record.snapshotUrl"');
    expect(source).not.toContain(':src="item.snapshotUrl"');
  });

  it("does not expose SIP trace launch actions from device management", () => {
    expect(source).not.toContain("启动 SIP 诊断窗口");
    expect(source).not.toContain("startDeviceTraceCapture");
    expect(source).not.toContain("traceCaptureStarting");
    expect(source).not.toContain("trace-capture-action");
    expect(source).not.toContain("icon-btn.trace-capture");
  });

  it("uses a control icon for the channel operation entry instead of the generic more icon", () => {
    const flat = squash(source);

    // 通道表格：截取「操作」这条动作本身的 <a-link> 片段(别拿整表,那会带上别人)
    const tableAnchor = flat.indexOf("openChannelOperations(record)");
    expect(tableAnchor).toBeGreaterThan(-1);
    const tableStart = flat.lastIndexOf("<a-link", tableAnchor);
    const tableAction = flat.slice(tableStart, flat.indexOf("</a-link>", tableStart));
    expect(tableAction).toContain("<Joystick");
    expect(tableAction).not.toContain("MoreHorizontal");
    expect(tableAction).toContain("<span>操作</span>");

    // 通道卡片：「通道操作」那颗图标按钮
    const cardAnchor = flat.indexOf('aria-label="通道操作"');
    expect(cardAnchor).toBeGreaterThan(-1);
    const cardStart = flat.lastIndexOf("<button", cardAnchor);
    const cardButton = flat.slice(cardStart, flat.indexOf("</button>", cardStart));
    expect(cardButton).toContain("<Joystick");
    expect(cardButton).not.toContain("MoreHorizontal");
  });

  it("edits the device alias, media node and protocol without overriding reported hardware metadata", () => {
    const modalStart = source.indexOf("<!-- 编辑设备 Modal -->");
    const modalEnd = source.indexOf("<!-- 编辑通道 Modal -->", modalStart);
    const modal = source.slice(modalStart, modalEnd);

    expect(modal).toContain('field="zlmNodeId" label="ZLM 节点"');
    expect(modal).toContain(':loading="zlmNodesLoading"');
    expect(source).toContain('value: 0, label: "自动调度"');
    expect(modal).not.toContain('field="manufacturer"');
    expect(modal).not.toContain('field="model"');
    expect(modal).not.toContain('field="firmware"');
    expect(source).toContain("listZLMNodes");
    expect(source).toContain("zlmNodesError");
  });

  it("lays out the device editor in two columns with a full-width password field", () => {
    const modal = source.split("<!-- 编辑设备 Modal -->")[1]?.split("<!-- 编辑通道 Modal -->")[0] || "";

    expect(modal).toContain('class="edit-device-form"');
    expect(modal).toContain('class="edit-device-password"');
    expect(hasRuleBlock(source, ".edit-device-form", "grid-template-columns: repeat(2, minmax(0, 1fr));")).toBe(true);
  });

  it("exposes separate device maintenance actions in the selected device context", () => {
    for (const component of ["DeviceRebootDialog", "DeviceFirmwareUpgradeDialog", "DeviceMaintenanceRecordsDialog"]) {
      expect(source).toContain(component);
    }
    expect(source).not.toContain("DeviceMaintenanceDialog");
    expect(source).not.toContain("DeviceFirmwareUpgradeDrawer");
    expect(source).toContain("DeviceMaintenanceRecordsDialog");
    expect(source).not.toContain("DeviceMaintenanceRecordsDrawer");
    for (const target of ["selectedDevice"]) {
      expect(source).toContain(`openDeviceUpgrade(${target})`);
      expect(source).toContain(`openDeviceReboot(${target})`);
      expect(source).toContain(`openMaintenanceRecords(${target})`);
    }
    const detailStart = source.indexOf("drawerTarget?.type === 'device' && deviceDetail");
    const detailEnd = source.indexOf("</a-drawer>", detailStart);
    const detail = source.slice(detailStart, detailEnd);
    expect(detail).not.toContain("openDeviceUpgrade");
    expect(detail).not.toContain("openDeviceReboot");
    expect(detail).not.toContain("openMaintenanceRecords");
    expect(source).toContain('v-model:visible="upgradeVisible"');
    expect(source).toContain("<DeviceFirmwareUpgradeDialog");
    expect(source).toContain('v-model:visible="rebootVisible"');
    expect(source).toContain('v-model:visible="recordsVisible"');
    expect(source).toContain("<DeviceMaintenanceRecordsDialog");
    expect(source).toContain("<a-modal");

    const playback = readFileSync(resolve(process.cwd(), "src/views/gb28181/components/PlayConsoleLinked.vue"), "utf8");
    expect(playback).not.toContain("远程重启父设备");
    expect(playback).not.toContain("runAdvancedAction('teleboot')");
  });
});

describe("map channel card actions", () => {
  const ACTION_VARIANTS = ["play", "trajectory", "location", "detail"] as const;
  const TINTED = ["trajectory", "location", "detail"] as const;

  it("gives every card action its own color instead of four identical white buttons", () => {
    const colors = new Set<string>();
    for (const variant of ACTION_VARIANTS) {
      expect(hasRuleBlock(source, `:deep(.map-channel-card__action--${variant})`, "color:", "background:")).toBe(true);
      const block = ruleBlocks(source, `:deep(.map-channel-card__action--${variant})`).join(" ");
      colors.add(/color:\s*([^;]+);/.exec(block)?.[1] ?? "");
    }
    expect(colors.size).toBe(ACTION_VARIANTS.length);

    // 只有主行动「播放视频」允许用实心底色，另外三颗必须是同色低透明底（四块饱和色并排像调色板）
    expect(hasRuleBlock(source, ":deep(.map-channel-card__action--play)", "background: var(--uvp-solid-bg")).toBe(true);
    for (const variant of TINTED) {
      expect(ruleBlocks(source, `:deep(.map-channel-card__action--${variant})`).join(" ")).toContain("rgb(");
    }
  });

  it("greys out every no-permission action again, because the variant color beats the generic :disabled rule", () => {
    // ⛔ 踩过：`.map-channel-card__action:disabled` 只改了文字色，而被 `--trajectory/--location/--detail`
    //    这类按类写的配色覆盖 ⇒ 没权限的按钮还是彩色的，看着像能点。必须逐个显式补。
    for (const variant of TINTED) {
      expect(hasRuleBlock(source, `:deep(.map-channel-card__action--${variant}:disabled)`, "color: #c9cdd4")).toBe(true);
      expect(hasRuleBlock(source, `:deep(.map-dark .map-channel-card__action--${variant}:disabled)`, "color: #5c6675")).toBe(
        true
      );
    }
  });

  it("pulls the popup close button off the card corner so it stops covering the channel name", () => {
    const closeButton = ruleBlocks(source, ":deep(.maplibregl-popup-close-button)").join(" ");
    expect(closeButton).toContain("top:");
    expect(closeButton).toContain("right:");
    expect(closeButton).toContain("width:");
    // 标题一侧留出让位空间，否则长通道名会钻到 × 底下
    expect(hasRuleBlock(source, ":deep(.map-channel-card__head)", "padding-right:")).toBe(true);
  });

  it("replaces the UA focus ring with the project focus ring on the raw card buttons", () => {
    // 这四颗是原生 <button>，不处理就是浏览器的 1px 默认焦点环（深色卡片上像没擦干净的描边）
    expect(hasRuleBlock(source, ":deep(.map-channel-card__action:focus)", "outline: none")).toBe(true);
    expect(hasRuleBlock(source, ":deep(.map-channel-card__action:focus-visible)", "outline: 2px solid var(--uvp-brand")).toBe(
      true
    );
  });
});

describe("map live video card", () => {
  it("keeps live video on the map instead of a half-screen modal", () => {
    // ⛔ 别再退回 `a-modal` + 960px：那一屏正是"点了播放就看不见地图"，而看视频的人往往
    //    还要在地图上找下一个点位。小窗形态（贴点位、随地图平移）才是这一屏该有的。
    expect(source).not.toContain("map-video-modal");
    expect(source).not.toContain('class="map-video-body"');
    expect(source).toContain('class="map-video-card"');
  });

  it("teleports the card into the popup instead of stuffing DOM into MapLibre by hand", () => {
    // MapLibre 只认 DOM 节点：直接把 PlayWindow 塞进 setDOMContent 会变成无主节点
    // （props 不更新、也不会走 unmount ⇒ 播放器实例泄漏）。
    expect(hasMarkup(source, '<Teleport v-if="videoPopupHost" :to="videoPopupHost">')).toBe(true);
  });

  it("keeps the disabled look on the two solid actions in dark mode too", () => {
    // ⛔ `:deep(.map-dark .x--play)` 与 `:deep(.x--play:disabled)` 同优先级（都是 3 个类级
    //    选择器），深色块写在后面 ⇒ 深色实心蓝会把浅色禁用灰盖掉，
    //    表现是"离线/无权限时按钮还是亮蓝色、看着能点"。
    for (const variant of ["play", "console"]) {
      expect(hasRuleBlock(source, `:deep(.map-dark .map-channel-card__action--${variant}:disabled)`, "color: #5c6675")).toBe(
        true
      );
    }
    for (const variant of ["console", "stop"]) {
      expect(hasRuleBlock(source, `:deep(.map-channel-card__action--${variant})`, "color:", "background:")).toBe(true);
    }
  });
});

describe("row action palette", () => {
  // ⛔ 老板 2026-11-04：「这些按钮都需要用不同的颜色，我不想让它用统一的颜色」。
  //    曾经把整排统一成一支紫被当场否掉；也曾漏配 `--delete`（按钮退回默认蓝，
  //    跟「播放/通道」同色，看着就像没配）。这两条是那次踩坑留下的防回归。
  const markup = source.slice(0, source.indexOf("<style"));
  const used = [...new Set([...markup.matchAll(/uvp-table-action--([a-z]+)/g)].map(m => m[1]))];

  it("gives every row action its own colour, no shared hue", () => {
    expect(used.length).toBeGreaterThan(4);
    const colours = new Map<string, string>();
    for (const variant of used) {
      const rule = source.match(new RegExp(`\\.uvp-table-action--${variant}\\)\\s*\\{[^}]*color:\\s*([^;]+);`));
      expect(rule, `行内操作 --${variant} 没有配色规则（会退回默认色，跟别的动作撞色）`).toBeTruthy();
      colours.set(variant, rule![1].trim());
    }
    const summary = [...colours].map(([k, v]) => `${k}=${v}`).join(", ");
    expect(new Set(colours.values()).size, `有两个动作用了同一个颜色：${summary}`).toBe(colours.size);
  });

  it("keeps a dark-mode variant for every row action", () => {
    for (const variant of used) {
      const rule = source.match(new RegExp(`:global\\(body\\[arco-theme="dark"\\][^)]*--${variant}\\)\\s*\\{`));
      expect(rule, `行内操作 --${variant} 缺暗色分支（暗底上会发闷，和相邻按钮分不清）`).toBeTruthy();
    }
  });
});

describe("offline status pill", () => {
  // 老板 2026-11-08：设备管理页「当前设备」头部的「离线」胶囊要红色，不能是灰色。
  // `.status-pill` 的默认态就是非 online（离线），同页「运行监控」弹窗的离线态
  // 早就是红色（.status-event-current-status），这里把基础态对齐过去。
  const pill = ruleBlocks(source, ".status-pill").find(block => block.includes("min-width: 60px"));

  it("renders the workspace header pill from the online flag", () => {
    expect(hasMarkup(source, '<span class="status-pill" :class="{ online: selectedDeviceContext.online }"')).toBe(true);
  });

  it("paints the default (offline) pill in danger red", () => {
    expect(pill, ".status-pill 基础规则块不存在").toBeTruthy();
    for (const declaration of ["color: var(--uvp-danger)", "background: var(--uvp-danger-soft)", "var(--uvp-danger-border)"]) {
      expect(pill, `离线胶囊缺 ${declaration}（会退回灰色）`).toContain(declaration);
    }
  });

  it("keeps the online pill cyan and the dot halo following the text colour", () => {
    expect(hasRuleBlock(source, ".status-pill.online", "var(--uvp-brand-cyan)")).toBe(true);
    expect(hasRuleBlock(source, ".status-pill .status-dot", "currentColor 14%")).toBe(true);
  });
});

describe("collapsed catalog rail", () => {
  // 老板 2026-11-21：收起目录栏后 12px 里露出一根灰白竖杠（目录树的滚动条被挤进来）。
  // 树不卸载（要保展开/选中/滚动位置），但收起时必须整块藏掉。
  it("hides the whole directory panel while collapsed", () => {
    expect(hasRuleBlock(source, ".workspace.catalog-collapsed .catalog-pane :deep(.directory-panel)", "visibility: hidden")).toBe(
      true
    );
  });

  it("keeps the rail narrow enough for just the divider and the toggle button", () => {
    expect(hasRuleBlock(source, ".workspace.catalog-collapsed", "grid-template-columns: 12px")).toBe(true);
    expect(hasRuleBlock(source, ".workspace.catalog-collapsed .catalog-collapse-btn", "left: 12px")).toBe(true);
  });
});

describe("双击操作提示（替换原 8 步新手引导）", () => {
  // 老板 2026-12-04：那套 driver.js 遮罩引导太重 —— 拦着什么都干不了，看完也记不住。
  // 改成列表上方一条提示，只讲「双击能少点好几下」。
  it("不再保留引导的步骤表与锚点", () => {
    expect(source).not.toContain("useGuide");
    expect(source).not.toContain("deviceGuide");
    expect(source).not.toContain("data-guide");
  });

  it("一条提示讲清两个双击动作（列表和卡片都算，点在空白处）", () => {
    expect(hasMarkup(source, 'class="dblclick-hint"')).toBe(true);
    expect(source).toContain("双击<b>设备列表</b>或<b>卡片</b>的空白处进入通道");
    expect(source).toContain("双击<b>通道</b>的空白处直接播放");
  });

  it("关掉后不再自动出现，也不留「召回」开关（老板要求去掉工具栏问号）", () => {
    expect(source).toContain("dismissHint");
    expect(source).toContain("DBLCLICK_HINT_STORAGE_KEY");
    expect(hasRuleBlock(source, ".dblclick-hint__close:hover")).toBe(true);
    // ⛔ 问号叫回来的入口已删除：关掉 = 以后都不出现，想再看只能清 localStorage
    expect(source).not.toContain("toggleHint");
    expect(source).not.toContain("device-hint-trigger");
    expect(source).not.toContain("guide-trigger");
  });

  it("地图视角不显示（那里没有卡片可双击）", () => {
    expect(source).toContain(".content-pane.content-pane-map > .dblclick-hint");
  });
});

describe("从通道回到设备列表", () => {
  // 老板 2026-12-04：双击进了通道以后不好回去 —— 原来只有筛选行里那个「所属设备」chip，
  // 长得像筛选项，没人认得是返回。改成标题旁一个显式按钮 + Esc。
  it("下钻后给一个显式返回按钮，并且只在有快照时出现", () => {
    expect(source).toContain('data-testid="device-back-btn"');
    expect(source).toContain("返回设备列表");
    // ⛔ 判据必须是快照：只有双击下钻才存得下可恢复的现场
    expect(source).toMatch(/canReturnToDeviceList = computed\(\(\) =>[^)]*deviceListReturnSnapshot\.value/);
  });

  it("Esc 也能退回，但要让路给输入框、弹窗和地图选点", () => {
    expect(source).toContain("handleBackKeydown");
    expect(source).toContain('window.addEventListener("keydown", handleBackKeydown)');
    expect(source).toContain('window.removeEventListener("keydown", handleBackKeydown)');
    for (const guard of ["input, textarea, [contenteditable='true']", ".arco-modal, .arco-drawer", "mapCenterPicking.value"]) {
      expect(source, `Esc 缺守卫：${guard}`).toContain(guard);
    }
  });
});

describe("通道页双击空白返回设备列表", () => {
  // 老板 2026-12-04：进来的手势是「双击空白」，出去也照这个来，别逼人回标题栏找按钮。
  it("页内空白双击绑到返回处理，且只在有快照时认", () => {
    expect(source).toContain('@dblclick="onContentDblclick"');
    expect(source).toContain("function onContentDblclick");
    expect(source).toContain("if (!canReturnToDeviceList.value || isInteractiveDblclick(event)) return;");
  });

  it("排除行/卡片/标题/筛选/分页/地图，剩下才是空白", () => {
    for (const selector of [
      "tr",
      ".device-summary-card",
      ".channel-summary-card",
      ".channel-workspace-header",
      ".filter-chips",
      ".dblclick-hint",
      ".batch-bar",
      ".arco-pagination",
      ".map-view"
    ]) {
      expect(source, `双击空白缺排除项：${selector}`).toContain(`"${selector}"`);
    }
    // ⛔ 表格内部不能整体排除：行末之后的留白是最顺手的「桌面」
    expect(source).not.toContain('".arco-table"');
  });

  it("第二下 mousedown 要吃掉默认行为，否则返回后留下整卡选中", () => {
    expect(source).toContain('@mousedown="onContentMousedown"');
    expect(source).toContain("function onContentMousedown");
    // ⛔ 只挡第二下：第一下还要负责搜索框失焦、拖滚动条
    expect(source).toContain("if (event.detail < 2 || !canReturnToDeviceList.value");
    expect(source).toContain("event.preventDefault();");
  });

  it("提示条在通道页改口，告诉用户双击空白能回去", () => {
    expect(source).toContain("再双击空白处回到设备列表");
  });
});
