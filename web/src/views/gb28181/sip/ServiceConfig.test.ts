import { flushPromises, mount } from "@vue/test-utils";
import { beforeEach, describe, expect, it, vi } from "vitest";
import ServiceConfig from "./ServiceConfig.vue";

const api = vi.hoisted(() => ({
  fetchServiceConfig: vi.fn(),
  updateServiceConfig: vi.fn(),
  fetchPTZDefaultSpeedConfig: vi.fn(),
  updatePTZDefaultSpeedConfig: vi.fn(),
  fetchDefaultChannelStreamTransportConfig: vi.fn(),
  updateDefaultChannelStreamTransportConfig: vi.fn(),
  fetchDefaultPlaybackProtocolConfig: vi.fn(),
  updateDefaultPlaybackProtocolConfig: vi.fn(),
  fetchFixedAddressPlaybackConfig: vi.fn(),
  updateFixedAddressPlaybackConfig: vi.fn(),
  fetchPlayAuthConfig: vi.fn(),
  updatePlayAuthConfig: vi.fn(),
  fetchPlaybackSettingsConfig: vi.fn(),
  updatePlaybackSettingsConfig: vi.fn(),
  fetchGlobalSubscriptionConfig: vi.fn(),
  updateGlobalSubscriptionConfig: vi.fn(),
  fetchDefaultChannelAudioConfig: vi.fn(),
  updateDefaultChannelAudioConfig: vi.fn(),
  fetchPositionHistoryConfig: vi.fn(),
  updatePositionHistoryConfig: vi.fn(),
  fetchSDPExtensionConfig: vi.fn(),
  updateSDPExtensionConfig: vi.fn(),
  fetchSyncChannelsOnOnlineConfig: vi.fn(),
  updateSyncChannelsOnOnlineConfig: vi.fn(),
  fetchIgnoreChannelOfflineStatusNotifyConfig: vi.fn(),
  updateIgnoreChannelOfflineStatusNotifyConfig: vi.fn(),
  fetchOnlineOnHeartbeatConfig: vi.fn(),
  updateOnlineOnHeartbeatConfig: vi.fn(),
  fetchSaveAlarmMessagesConfig: vi.fn(),
  updateSaveAlarmMessagesConfig: vi.fn(),
  fetchSIPCommandTimeoutConfig: vi.fn(),
  updateSIPCommandTimeoutConfig: vi.fn(),
  fetchPreallocationModeConfig: vi.fn(),
  updatePreallocationModeConfig: vi.fn(),
  fetchSIPLogConfig: vi.fn(),
  updateSIPLogConfig: vi.fn(),
  fetchCloudRecordingRetentionConfig: vi.fn(),
  updateCloudRecordingRetentionConfig: vi.fn()
}));

const aggregateSections = [
  ["positionHistory", "fetchPositionHistoryConfig", "updatePositionHistoryConfig"],
  ["cloudRecordingRetention", "fetchCloudRecordingRetentionConfig", "updateCloudRecordingRetentionConfig"],
  ["sdpExtension", "fetchSDPExtensionConfig", "updateSDPExtensionConfig"],
  ["syncChannelsOnOnline", "fetchSyncChannelsOnOnlineConfig", "updateSyncChannelsOnOnlineConfig"],
  ["onlineOnHeartbeat", "fetchOnlineOnHeartbeatConfig", "updateOnlineOnHeartbeatConfig"],
  ["saveAlarmMessages", "fetchSaveAlarmMessagesConfig", "updateSaveAlarmMessagesConfig"],
  ["sipCommandTimeout", "fetchSIPCommandTimeoutConfig", "updateSIPCommandTimeoutConfig"],
  ["preallocationMode", "fetchPreallocationModeConfig", "updatePreallocationModeConfig"],
  [
    "ignoreChannelOfflineStatusNotify",
    "fetchIgnoreChannelOfflineStatusNotifyConfig",
    "updateIgnoreChannelOfflineStatusNotifyConfig"
  ],
  ["ptzDefaultSpeed", "fetchPTZDefaultSpeedConfig", "updatePTZDefaultSpeedConfig"],
  ["defaultChannelStreamTransport", "fetchDefaultChannelStreamTransportConfig", "updateDefaultChannelStreamTransportConfig"],
  ["defaultPlaybackProtocol", "fetchDefaultPlaybackProtocolConfig", "updateDefaultPlaybackProtocolConfig"],
  ["globalSubscriptions", "fetchGlobalSubscriptionConfig", "updateGlobalSubscriptionConfig"],
  ["defaultChannelAudio", "fetchDefaultChannelAudioConfig", "updateDefaultChannelAudioConfig"],
  ["playbackSettings", "fetchPlaybackSettingsConfig", "updatePlaybackSettingsConfig"],
  ["fixedAddressPlayback", "fetchFixedAddressPlaybackConfig", "updateFixedAddressPlaybackConfig"],
  ["playAuth", "fetchPlayAuthConfig", "updatePlayAuthConfig"],
  ["sipLog", "fetchSIPLogConfig", "updateSIPLogConfig"]
] as const;

let aggregateSnapshot: Record<string, any> = {};
let cascadeSnapshot = {
  userAgent: "RegionalGateway/1.0",
  platformName: "Regional platform",
  manufacturer: "Vendor",
  model: "Gateway",
  civilCode: "340200",
  address: "Monitoring center"
};

function installAggregateApiMocks() {
  api.fetchServiceConfig.mockImplementation(async () => {
    const results = await Promise.all(
      aggregateSections.map(async ([section, fetchName]) => [section, (await api[fetchName]()).data] as const)
    );
    aggregateSnapshot = Object.fromEntries(results.map(([section, value]) => [section, structuredClone(value)]));
    aggregateSnapshot.cascade = structuredClone(cascadeSnapshot);
    aggregateSnapshot.videoShare = { defaultEnabled: false, ttlSeconds: 300 };
    return { code: 0, message: "", data: structuredClone(aggregateSnapshot) };
  });
  api.updateServiceConfig.mockImplementation(async (payload: Record<string, any>) => {
    const next = structuredClone(aggregateSnapshot);
    next.videoShare = structuredClone(payload.videoShare);
    next.cascade = structuredClone(payload.cascade);
    cascadeSnapshot = structuredClone(payload.cascade);
    for (const [section, , updateName] of aggregateSections) {
      if (JSON.stringify(payload[section]) === JSON.stringify(aggregateSnapshot[section])) continue;
      const value = payload[section];
      const legacyValue =
        section === "sdpExtension" ||
        section === "defaultChannelAudio" ||
        section === "syncChannelsOnOnline" ||
        section === "onlineOnHeartbeat" ||
        section === "saveAlarmMessages" ||
        section === "preallocationMode" ||
        section === "ignoreChannelOfflineStatusNotify"
          ? value.enabled
          : section === "ptzDefaultSpeed"
            ? value.level
            : section === "defaultChannelStreamTransport"
              ? value.transport
              : section === "defaultPlaybackProtocol"
                ? value.protocol
                : section === "sipLog"
                  ? { enabled: value.enabled }
                  : section === "sipCommandTimeout"
                    ? value.timeoutSec
                    : section === "globalSubscriptions"
                      ? value.items
                      : value;
      const response = await api[updateName](legacyValue);
      if (response.code !== 0) return response;
      next[section] = structuredClone(response.data);
    }
    aggregateSnapshot = next;
    return { code: 0, message: "保存成功", data: structuredClone(next) };
  });
}

const dictionaryApi = vi.hoisted(() => ({
  getDictItemsByDictCodeAPI: vi.fn()
}));

vi.mock("@/api/gb28181", () => api);
vi.mock("@/api/dictionary", () => dictionaryApi);
vi.mock("@arco-design/web-vue", () => ({
  Message: { success: vi.fn(), error: vi.fn(), warning: vi.fn() }
}));

const ButtonStub = {
  props: ["disabled", "loading"],
  emits: ["click"],
  template: `<button :disabled="disabled || loading" @click="$emit('click')"><slot name="icon" /><slot /></button>`
};

const SwitchStub = {
  props: ["modelValue", "disabled", "loading"],
  emits: ["update:modelValue"],
  template: `<button :disabled="disabled || loading" @click="$emit('update:modelValue', !modelValue)">{{ modelValue }}</button>`
};

const InputNumberStub = {
  props: ["modelValue", "disabled"],
  emits: ["update:modelValue"],
  template: `<input type="number" :disabled="disabled" :value="modelValue" @input="$emit('update:modelValue', Number($event.target.value))" />`
};

const InputStub = {
  props: ["modelValue", "disabled"],
  emits: ["update:modelValue"],
  template: `<input type="text" :disabled="disabled" :value="modelValue" @input="$emit('update:modelValue', $event.target.value)" />`
};

const SliderStub = {
  props: ["modelValue", "min", "max", "step", "disabled"],
  emits: ["update:modelValue"],
  template: `<input type="range" :min="min" :max="max" :step="step" :disabled="disabled" :value="modelValue" @input="$emit('update:modelValue', Number($event.target.value))" />`
};

const SelectStub = {
  props: ["modelValue", "disabled", "loading", "type"],
  emits: ["update:modelValue"],
  template: `<select :disabled="disabled || loading" :value="modelValue" @change="$emit('update:modelValue', $event.target.value)"><slot /></select>`
};

const OptionStub = {
  props: ["value"],
  template: `<option :value="value"><slot /></option>`
};

const CheckboxGroupStub = {
  props: ["modelValue", "disabled"],
  emits: ["update:modelValue"],
  template: `<div data-checkbox-group>{{ modelValue.join(",") }}<slot /></div>`
};

const CheckboxStub = {
  props: ["value"],
  template: `<span><slot /></span>`
};

function mountPage() {
  return mount(ServiceConfig, {
    global: {
      stubs: {
        "a-tabs": { template: `<div><slot name="extra" /><slot /></div>` },
        "a-tab-pane": { template: `<section><slot /></section>` },
        "a-card": { template: `<div><slot /></div>` },
        "a-form": { template: `<form><slot /></form>` },
        "a-row": { template: `<div><slot /></div>` },
        "a-col": {
          props: ["span"],
          template: `<div :data-span="span"><slot /></div>`
        },
        "a-form-item": {
          props: ["field", "label", "tooltip", "validateStatus", "help"],
          template: `<label :data-field="field" :data-tooltip="tooltip" :data-validate-status="validateStatus">{{ label }}<slot /><slot name="extra" />{{ help }}</label>`
        },
        "a-button": ButtonStub,
        "a-switch": SwitchStub,
        "a-slider": SliderStub,
        "a-input-number": InputNumberStub,
        "a-input": InputStub,
        "s-number-field": InputNumberStub,
        "a-radio-group": SelectStub,
        "a-radio": OptionStub,
        "a-checkbox-group": CheckboxGroupStub,
        "a-checkbox": CheckboxStub,
        "router-link": { props: ["to"], template: `<a :href="to.path"><slot /></a>` },
        "a-select": SelectStub,
        "a-option": OptionStub
      }
    }
  });
}

describe("ServiceConfig edit mode", () => {
  beforeEach(() => {
    cascadeSnapshot = {
      userAgent: "RegionalGateway/1.0",
      platformName: "Regional platform",
      manufacturer: "Vendor",
      model: "Gateway",
      civilCode: "340200",
      address: "Monitoring center"
    };
    api.fetchServiceConfig.mockReset();
    api.updateServiceConfig.mockReset();
    api.fetchPositionHistoryConfig.mockReset();
    api.updatePositionHistoryConfig.mockReset();
    api.fetchSDPExtensionConfig.mockReset();
    api.updateSDPExtensionConfig.mockReset();
    api.fetchPTZDefaultSpeedConfig.mockReset();
    api.updatePTZDefaultSpeedConfig.mockReset();
    api.fetchDefaultChannelStreamTransportConfig.mockReset();
    api.updateDefaultChannelStreamTransportConfig.mockReset();
    api.fetchDefaultPlaybackProtocolConfig.mockReset();
    api.updateDefaultPlaybackProtocolConfig.mockReset();
    api.fetchFixedAddressPlaybackConfig.mockReset();
    api.updateFixedAddressPlaybackConfig.mockReset();
    api.fetchPlayAuthConfig.mockReset();
    api.updatePlayAuthConfig.mockReset();
    api.fetchPlaybackSettingsConfig.mockReset();
    api.updatePlaybackSettingsConfig.mockReset();
    api.fetchGlobalSubscriptionConfig.mockReset();
    api.updateGlobalSubscriptionConfig.mockReset();
    api.fetchDefaultChannelAudioConfig.mockReset();
    api.updateDefaultChannelAudioConfig.mockReset();
    api.fetchSyncChannelsOnOnlineConfig.mockReset();
    api.updateSyncChannelsOnOnlineConfig.mockReset();
    api.fetchIgnoreChannelOfflineStatusNotifyConfig.mockReset();
    api.updateIgnoreChannelOfflineStatusNotifyConfig.mockReset();
    api.fetchOnlineOnHeartbeatConfig.mockReset();
    api.updateOnlineOnHeartbeatConfig.mockReset();
    api.fetchSaveAlarmMessagesConfig.mockReset();
    api.updateSaveAlarmMessagesConfig.mockReset();
    api.fetchSIPCommandTimeoutConfig.mockReset();
    api.updateSIPCommandTimeoutConfig.mockReset();
    api.fetchPreallocationModeConfig.mockReset();
    api.updatePreallocationModeConfig.mockReset();
    api.fetchSIPLogConfig.mockReset();
    api.updateSIPLogConfig.mockReset();
    api.fetchCloudRecordingRetentionConfig.mockReset();
    api.updateCloudRecordingRetentionConfig.mockReset();
    dictionaryApi.getDictItemsByDictCodeAPI.mockReset();
    api.fetchPositionHistoryConfig.mockResolvedValue({ code: 0, message: "", data: { enabled: true, retentionDays: 7 } });
    api.fetchSDPExtensionConfig.mockResolvedValue({ code: 0, message: "", data: { enabled: false } });
    api.fetchPTZDefaultSpeedConfig.mockResolvedValue({ code: 0, message: "", data: { level: 8 } });
    api.fetchDefaultChannelStreamTransportConfig.mockResolvedValue({ code: 0, message: "", data: { transport: "TCP-Passive" } });
    api.fetchDefaultPlaybackProtocolConfig.mockResolvedValue({ code: 0, message: "", data: { protocol: "ws-flv" } });
    api.fetchPlaybackSettingsConfig.mockResolvedValue({
      code: 0,
      message: "",
      data: { playTimeoutMs: 10000, onDemandLive: true, cloudRecordingEnabled: false }
    });
    api.fetchFixedAddressPlaybackConfig.mockResolvedValue({
      code: 0,
      message: "",
      data: { fixedAddressEnabled: false, autoOnDemandEnabled: false }
    });
    api.fetchPlayAuthConfig.mockResolvedValue({
      code: 0,
      message: "",
      data: { authEnabled: false, authBindClientIP: false, authTTLSeconds: 120 }
    });
    dictionaryApi.getDictItemsByDictCodeAPI.mockResolvedValue({
      code: 0,
      message: "",
      data: {
        list: [
          { id: 1, name: "WebRTC（低延迟）", value: "webrtc", status: 1, dictId: 1 },
          { id: 2, name: "WS-FLV", value: "ws-flv", status: 1, dictId: 1 },
          { id: 3, name: "HTTP-FLV", value: "http-flv", status: 1, dictId: 1 },
          { id: 4, name: "HLS", value: "hls", status: 1, dictId: 1 }
        ]
      }
    });
    api.fetchGlobalSubscriptionConfig.mockResolvedValue({ code: 0, message: "", data: { items: [] } });
    api.fetchDefaultChannelAudioConfig.mockResolvedValue({ code: 0, message: "", data: { enabled: true } });
    api.updatePositionHistoryConfig.mockResolvedValue({
      code: 0,
      message: "保存成功",
      data: { enabled: false, retentionDays: 7 }
    });
    api.updateSDPExtensionConfig.mockResolvedValue({ code: 0, message: "保存成功", data: { enabled: true } });
    api.updateGlobalSubscriptionConfig.mockResolvedValue({
      code: 0,
      message: "保存成功",
      data: { items: ["catalog", "alarm"] }
    });
    api.updateDefaultChannelAudioConfig.mockResolvedValue({ code: 0, message: "保存成功", data: { enabled: false } });
    api.updatePTZDefaultSpeedConfig.mockResolvedValue({ code: 0, message: "保存成功", data: { level: 10 } });
    api.updateDefaultChannelStreamTransportConfig.mockResolvedValue({ code: 0, message: "保存成功", data: { transport: "UDP" } });
    api.updateDefaultPlaybackProtocolConfig.mockResolvedValue({ code: 0, message: "保存成功", data: { protocol: "webrtc" } });
    api.updatePlaybackSettingsConfig.mockResolvedValue({
      code: 0,
      message: "保存成功",
      data: { playTimeoutMs: 15000, onDemandLive: false, cloudRecordingEnabled: true }
    });
    api.updateFixedAddressPlaybackConfig.mockResolvedValue({
      code: 0,
      message: "保存成功",
      data: { fixedAddressEnabled: true, autoOnDemandEnabled: true }
    });
    api.updatePlayAuthConfig.mockResolvedValue({
      code: 0,
      message: "保存成功",
      data: { authEnabled: true, authBindClientIP: true, authTTLSeconds: 120 }
    });
    api.fetchSyncChannelsOnOnlineConfig.mockResolvedValue({ code: 0, message: "", data: { enabled: true } });
    api.updateSyncChannelsOnOnlineConfig.mockResolvedValue({ code: 0, message: "保存成功", data: { enabled: false } });
    api.fetchIgnoreChannelOfflineStatusNotifyConfig.mockResolvedValue({ code: 0, message: "", data: { enabled: false } });
    api.updateIgnoreChannelOfflineStatusNotifyConfig.mockResolvedValue({ code: 0, message: "保存成功", data: { enabled: true } });
    api.fetchOnlineOnHeartbeatConfig.mockResolvedValue({ code: 0, message: "", data: { enabled: true } });
    api.updateOnlineOnHeartbeatConfig.mockResolvedValue({ code: 0, message: "保存成功", data: { enabled: false } });
    api.fetchSaveAlarmMessagesConfig.mockResolvedValue({ code: 0, message: "", data: { enabled: true } });
    api.updateSaveAlarmMessagesConfig.mockResolvedValue({ code: 0, message: "保存成功", data: { enabled: false } });
    api.fetchSIPCommandTimeoutConfig.mockResolvedValue({ code: 0, message: "", data: { timeoutSec: 10 } });
    api.updateSIPCommandTimeoutConfig.mockResolvedValue({ code: 0, message: "保存成功", data: { timeoutSec: 30 } });
    api.fetchPreallocationModeConfig.mockResolvedValue({ code: 0, message: "", data: { enabled: false } });
    api.updatePreallocationModeConfig.mockResolvedValue({ code: 0, message: "保存成功", data: { enabled: true } });
    api.fetchSIPLogConfig.mockResolvedValue({ code: 0, message: "", data: { enabled: false, applied: true } });
    api.updateSIPLogConfig.mockResolvedValue({
      code: 0,
      message: "保存成功",
      data: { enabled: true, applied: true }
    });
    api.fetchCloudRecordingRetentionConfig.mockResolvedValue({ code: 0, message: "", data: { retentionDays: 7 } });
    api.updateCloudRecordingRetentionConfig.mockResolvedValue({
      code: 0,
      message: "保存成功",
      data: { retentionDays: 7 }
    });
    installAggregateApiMocks();
  });

  it("reuses the system configuration page layout primitives", async () => {
    const wrapper = mountPage();
    await flushPromises();

    expect(api.fetchServiceConfig).toHaveBeenCalledOnce();
    expect(wrapper.find(".service-config-page").exists()).toBe(true);
    expect(wrapper.find(".uvp-system-tabs").exists()).toBe(true);
    expect(wrapper.find(".service-config-shell").exists()).toBe(false);
    expect(wrapper.findAll(".uvp-system-panel")).toHaveLength(3);
    expect(wrapper.findAll(".uvp-system-form")).toHaveLength(3);
    expect(wrapper.findAll(".uvp-config-view")).toHaveLength(0);
    expect(wrapper.findAll(".uvp-config-badge")).toHaveLength(0);
    expect(wrapper.findAll("input[type='number']")).toHaveLength(6);
    expect(wrapper.findAll("input[type='number']").every(input => input.classes().includes("service-config-number-input"))).toBe(
      true
    );
  });

  it("moves configuration descriptions into form-item tooltips", async () => {
    const wrapper = mountPage();
    await flushPromises();

    // 设备接入入口由平台统一管理，不属于用户可配置项。
    expect(wrapper.findAll("[data-tooltip]")).toHaveLength(36);
    expect(wrapper.find("[data-field='deviceTimeSync']").attributes("data-tooltip")).toContain("默认关闭");
    expect(wrapper.find("[data-field='saveMobilePositionHistory']").attributes("data-tooltip")).toBe(
      "关闭后仍更新设备和通道的最新位置，不再新增轨迹点。"
    );
    expect(wrapper.find("[data-field='sipLogEnabled']").attributes("data-tooltip")).toContain("保存后会热重载 SIP 服务");
    expect(wrapper.find("[data-field='qrProvisionBaseUrl']").exists()).toBe(false);
    expect(wrapper.find("[data-field='snapshotUploadBaseUrl']").exists()).toBe(false);
  });

  it("loads and saves the recording cache tail tolerance", async () => {
    const wrapper = mountPage();
    await flushPromises();

    const field = wrapper.find("[data-field='recordCacheTailToleranceSec'] input[type='number']");
    expect(field.element).toHaveProperty("value", "2");
    await field.setValue("5");
    const save = wrapper.findAll("button").find(button => button.text().includes("保存配置"))!;
    await save.trigger("click");
    await flushPromises();

    expect(api.updateServiceConfig).toHaveBeenLastCalledWith(expect.objectContaining({ recordCacheTailToleranceSec: 5 }));
  });

  it("saves the push authorization switch with the aggregate", async () => {
    const wrapper = mountPage();
    await flushPromises();

    // 默认开启（后端缺省即 true），先确认页面初值没有被当成 false。
    const field = wrapper.find("[data-field='pushAuthEnabled']");
    expect(field.text()).toContain("true");

    await field.find("button").trigger("click");
    const save = wrapper.findAll("button").find(button => button.text().includes("保存配置"))!;
    await save.trigger("click");
    await flushPromises();

    // ⛔ 必须显式带上 pushAuth：不带的话后端按「保留现值」处理，
    //    用户的关闭操作会被静默吞掉。
    expect(api.updateServiceConfig).toHaveBeenLastCalledWith(expect.objectContaining({ pushAuth: { authEnabled: false } }));
  });

  it("does not submit removed device access fields with the aggregate save", async () => {
    const wrapper = mountPage();
    await flushPromises();

    await wrapper.find("[data-field='recordCacheTailToleranceSec'] input[type='number']").setValue("5");
    const save = wrapper.findAll("button").find(button => button.text().includes("保存配置"))!;
    await save.trigger("click");
    await flushPromises();

    const payload = api.updateServiceConfig.mock.calls.at(-1)?.[0];
    expect(payload).toEqual(expect.objectContaining({ recordCacheTailToleranceSec: 5 }));
    expect(payload).not.toHaveProperty("deviceAccess");
    expect(payload).not.toHaveProperty("qrProvisionBaseUrl");
    expect(payload).not.toHaveProperty("snapshotUploadBaseUrl");
  });

  it("loads shared cascade metadata and resets or saves it with the page actions", async () => {
    const wrapper = mountPage();
    await flushPromises();
    const platformName = wrapper.find("[data-field='cascade.platformName'] input");
    expect((platformName.element as HTMLInputElement).value).toBe("Regional platform");
    const save = wrapper.findAll("button").find(button => button.text().includes("保存配置"))!;
    const reset = wrapper.findAll("button").find(button => button.text().includes("重置"))!;
    expect(save.element).toHaveProperty("disabled", true);
    await platformName.setValue("New platform");
    expect(wrapper.find(".service-config-unsaved").exists()).toBe(true);
    await reset.trigger("click");
    expect((platformName.element as HTMLInputElement).value).toBe("Regional platform");
    await platformName.setValue("New platform");
    await save.trigger("click");
    await flushPromises();
    expect(api.updateServiceConfig).toHaveBeenLastCalledWith(
      expect.objectContaining({
        cascade: { ...cascadeSnapshot, platformName: "New platform" }
      })
    );
    expect(wrapper.find(".service-config-unsaved").exists()).toBe(false);
  });

  it("blocks saving invalid cascade header values and administrative codes", async () => {
    const wrapper = mountPage();
    await flushPromises();
    const civilCode = wrapper.find("[data-field='cascade.civilCode'] input");
    await civilCode.setValue("34020x");
    const save = wrapper.findAll("button").find(button => button.text().includes("保存配置"))!;
    expect(save.element).toHaveProperty("disabled", true);
    expect(wrapper.find("[data-field='cascade.civilCode']").attributes("data-validate-status")).toBe("error");
    await civilCode.setValue("340200");
    await wrapper.find("[data-field='cascade.userAgent'] input").setValue(" ");
    expect(save.element).toHaveProperty("disabled", true);
    expect(api.updateServiceConfig).not.toHaveBeenCalled();
  });

  it("联动固定播放地址与自动点播开关", async () => {
    api.fetchFixedAddressPlaybackConfig.mockResolvedValue({
      code: 0,
      message: "",
      data: { fixedAddressEnabled: true, autoOnDemandEnabled: true }
    });
    api.fetchPlayAuthConfig.mockResolvedValue({
      code: 0,
      message: "",
      data: { authEnabled: false, authBindClientIP: false, authTTLSeconds: 120 }
    });
    const wrapper = mountPage();
    await flushPromises();

    const fixedSwitch = wrapper.find("[data-field='fixedAddressEnabled'] button");
    const autoSwitch = wrapper.find("[data-field='autoOnDemandEnabled'] button");
    expect(fixedSwitch.element).toHaveProperty("disabled", false);

    expect(fixedSwitch.element).toHaveProperty("disabled", false);
    expect(autoSwitch.element).toHaveProperty("disabled", false);

    await fixedSwitch.trigger("click");
    await flushPromises();
    expect(fixedSwitch.text()).toBe("false");
    expect(autoSwitch.text()).toBe("false");
    expect(autoSwitch.element).toHaveProperty("disabled", true);
    expect(api.updateFixedAddressPlaybackConfig).not.toHaveBeenCalled();
  });

  it("有已启用单端口节点时关闭并禁用固定地址及自动点播，说明节点和处理入口", async () => {
    api.fetchFixedAddressPlaybackConfig.mockResolvedValue({
      code: 0,
      data: {
        fixedAddressEnabled: true,
        autoOnDemandEnabled: true,
        singlePortNodes: [
          { id: 7, name: "北京单端口节点" },
          { id: 8, name: "上海节点" }
        ]
      }
    });
    const wrapper = mountPage();
    await flushPromises();

    for (const field of ["fixedAddressEnabled", "autoOnDemandEnabled"]) {
      const control = wrapper.get(`[data-field='${field}'] button`);
      expect(control.element).toHaveProperty("disabled", true);
      expect(control.text()).toBe("false");
    }
    expect(wrapper.text()).toContain("北京单端口节点、上海节点");
    expect(wrapper.text()).toContain("存在已启用的单端口媒体节点");
    expect(wrapper.get('a[href="/media/nodes"]').text()).toContain("节点管理");
    expect(api.updateServiceConfig).not.toHaveBeenCalled();
  });

  it("无已启用单端口节点时保持关闭但允许手动开启固定地址", async () => {
    api.fetchFixedAddressPlaybackConfig.mockResolvedValue({
      code: 0,
      data: { fixedAddressEnabled: false, autoOnDemandEnabled: false, singlePortNodes: [] }
    });
    const wrapper = mountPage();
    await flushPromises();
    const fixed = wrapper.get("[data-field='fixedAddressEnabled'] button");
    expect(fixed.text()).toBe("false");
    expect(fixed.element).toHaveProperty("disabled", false);
    await fixed.trigger("click");
    expect(fixed.text()).toBe("true");
  });

  it("旧页面保存遇到单端口冲突时刷新固定地址状态并保留其他草稿", async () => {
    const wrapper = mountPage();
    await flushPromises();
    await wrapper.get("[data-field='fixedAddressEnabled'] button").trigger("click");
    await wrapper.get("[data-field='cascade.platformName'] input").setValue("尚未保存的平台名称");
    api.updateServiceConfig.mockResolvedValue({ code: 400, message: "存在已启用的单端口媒体节点，不能开启固定播放地址" });
    api.fetchFixedAddressPlaybackConfig.mockResolvedValue({
      code: 0,
      data: { fixedAddressEnabled: false, autoOnDemandEnabled: false, singlePortNodes: [{ id: 7, name: "新单端口节点" }] }
    });
    await wrapper
      .findAll("button")
      .find(button => button.text().includes("保存配置"))!
      .trigger("click");
    await flushPromises();

    expect(api.fetchServiceConfig).toHaveBeenCalledTimes(2);
    expect(wrapper.get("[data-field='fixedAddressEnabled'] button").element).toHaveProperty("disabled", true);
    expect(wrapper.text()).toContain("新单端口节点");
    expect((wrapper.get("[data-field='cascade.platformName'] input").element as HTMLInputElement).value).toBe(
      "尚未保存的平台名称"
    );
  });

  it("完整提交两个开关并按响应原子更新", async () => {
    api.fetchFixedAddressPlaybackConfig.mockResolvedValue({
      code: 0,
      message: "",
      data: { fixedAddressEnabled: true, autoOnDemandEnabled: false }
    });
    api.fetchPlayAuthConfig.mockResolvedValue({
      code: 0,
      message: "",
      data: { authEnabled: true, authBindClientIP: false, authTTLSeconds: 120 }
    });
    api.updateFixedAddressPlaybackConfig.mockResolvedValue({
      code: 0,
      message: "保存成功",
      data: { fixedAddressEnabled: true, autoOnDemandEnabled: true }
    });
    const wrapper = mountPage();
    await flushPromises();
    await wrapper.find("[data-field='autoOnDemandEnabled'] button").trigger("click");
    await wrapper
      .findAll("button")
      .find(button => button.text().includes("保存"))
      ?.trigger("click");
    await flushPromises();

    expect(api.updateFixedAddressPlaybackConfig).toHaveBeenCalledOnce();
    expect(api.updateFixedAddressPlaybackConfig).toHaveBeenCalledWith({
      fixedAddressEnabled: true,
      autoOnDemandEnabled: true
    });
    expect(wrapper.find("[data-field='autoOnDemandEnabled'] button").text()).toBe("true");
  });

  it("固定播放地址保存失败时整体恢复服务端状态", async () => {
    api.fetchFixedAddressPlaybackConfig.mockResolvedValue({
      code: 0,
      message: "",
      data: { fixedAddressEnabled: true, autoOnDemandEnabled: true }
    });
    api.updateFixedAddressPlaybackConfig.mockResolvedValue({
      code: 400,
      message: "固定播放地址关闭时不能启用自动点播",
      data: { fixedAddressEnabled: true, autoOnDemandEnabled: true }
    });
    const wrapper = mountPage();
    await flushPromises();
    await wrapper.find("[data-field='fixedAddressEnabled'] button").trigger("click");
    await wrapper
      .findAll("button")
      .find(button => button.text().includes("保存"))
      ?.trigger("click");
    await flushPromises();

    expect(api.updateFixedAddressPlaybackConfig).toHaveBeenCalledWith({
      fixedAddressEnabled: false,
      autoOnDemandEnabled: false
    });
    expect(wrapper.find("[data-field='fixedAddressEnabled'] button").text()).toBe("true");
    expect(wrapper.find("[data-field='autoOnDemandEnabled'] button").text()).toBe("true");
  });

  it("重置时同时恢复固定播放地址与自动点播", async () => {
    api.fetchFixedAddressPlaybackConfig.mockResolvedValue({
      code: 0,
      message: "",
      data: { fixedAddressEnabled: true, autoOnDemandEnabled: false }
    });
    api.fetchPlayAuthConfig.mockResolvedValue({
      code: 0,
      message: "",
      data: { authEnabled: true, authBindClientIP: false, authTTLSeconds: 120 }
    });
    const wrapper = mountPage();
    await flushPromises();
    await wrapper.find("[data-field='autoOnDemandEnabled'] button").trigger("click");
    await wrapper
      .findAll("button")
      .find(button => button.text().includes("重置"))
      ?.trigger("click");
    await flushPromises();

    expect(api.updateFixedAddressPlaybackConfig).not.toHaveBeenCalled();
    expect(wrapper.find("[data-field='fixedAddressEnabled'] button").text()).toBe("true");
    expect(wrapper.find("[data-field='autoOnDemandEnabled'] button").text()).toBe("false");
  });

  it("OpenAPI持久保护锁定鉴权并显示配置冲突", async () => {
    api.fetchPlayAuthConfig.mockResolvedValue({
      code: 0,
      message: "",
      data: {
        authEnabled: true,
        authBindClientIP: false,
        authTTLSeconds: 120,
        authRequiredByOpenAPI: true,
        authConfigConflict: true
      }
    });
    const wrapper = mountPage();
    await flushPromises();
    const authSwitch = wrapper.find("[data-field='authEnabled'] button");
    expect(authSwitch.element).toHaveProperty("disabled", true);
    expect(wrapper.text()).toContain("停用 OpenAPI 不会解除此保护");
    expect(wrapper.text()).toContain("配置文件请求关闭鉴权，当前仍强制开启");
    await authSwitch.trigger("click");
    expect(api.updatePlayAuthConfig).not.toHaveBeenCalled();
    wrapper.unmount();
  });

  it("联动播放鉴权与客户端 IP 绑定开关", async () => {
    api.fetchPlayAuthConfig.mockResolvedValue({
      code: 0,
      message: "",
      data: { authEnabled: true, authBindClientIP: true, authTTLSeconds: 120 }
    });
    const wrapper = mountPage();
    await flushPromises();

    const authSwitch = wrapper.find("[data-field='authEnabled'] button");
    const bindIPSwitch = wrapper.find("[data-field='authBindClientIP'] button");
    expect(authSwitch.element).toHaveProperty("disabled", false);

    expect(authSwitch.element).toHaveProperty("disabled", false);
    expect(bindIPSwitch.element).toHaveProperty("disabled", false);

    await authSwitch.trigger("click");
    await flushPromises();
    expect(authSwitch.text()).toBe("false");
    expect(bindIPSwitch.text()).toBe("false");
    expect(bindIPSwitch.element).toHaveProperty("disabled", true);
  });

  it("已保存自动点播时允许关闭播放鉴权", async () => {
    api.fetchFixedAddressPlaybackConfig.mockResolvedValue({
      code: 0,
      message: "",
      data: { fixedAddressEnabled: true, autoOnDemandEnabled: true }
    });
    api.fetchPlayAuthConfig.mockResolvedValue({
      code: 0,
      message: "",
      data: { authEnabled: true, authBindClientIP: false, authTTLSeconds: 120 }
    });
    api.updatePlayAuthConfig.mockResolvedValue({
      code: 0,
      message: "保存成功",
      data: { authEnabled: false, authBindClientIP: false, authTTLSeconds: 120 }
    });
    const wrapper = mountPage();
    await flushPromises();
    await wrapper.find("[data-field='authEnabled'] button").trigger("click");
    await wrapper
      .findAll("button")
      .find(button => button.text().includes("保存"))
      ?.trigger("click");
    await flushPromises();

    expect(wrapper.find("[data-field='authEnabled'] button").text()).toBe("false");
    expect(wrapper.find("[data-field='autoOnDemandEnabled'] button").text()).toBe("true");
    expect(api.updatePlayAuthConfig).toHaveBeenCalledWith({
      authEnabled: false,
      authBindClientIP: false,
      authTTLSeconds: 120
    });
  });

  it("完整提交播放鉴权公开配置且不包含密钥", async () => {
    const wrapper = mountPage();
    await flushPromises();
    await wrapper.find("[data-field='authEnabled'] button").trigger("click");
    await wrapper.find("[data-field='authBindClientIP'] button").trigger("click");
    await wrapper.find("[data-field='authTTLSeconds'] input").setValue("300");
    await wrapper
      .findAll("button")
      .find(button => button.text().includes("保存"))
      ?.trigger("click");
    await flushPromises();

    expect(api.updatePlayAuthConfig).toHaveBeenCalledOnce();
    expect(api.updatePlayAuthConfig).toHaveBeenCalledWith({
      authEnabled: true,
      authBindClientIP: true,
      authTTLSeconds: 300
    });
    expect(JSON.stringify(api.updatePlayAuthConfig.mock.calls[0][0])).not.toContain("key");
  });

  it("凭证有效期超出范围时不允许保存", async () => {
    const wrapper = mountPage();
    await flushPromises();
    await wrapper.find("[data-field='authTTLSeconds'] input").setValue("59");
    await flushPromises();

    const saveButton = wrapper.findAll("button").find(button => button.text().includes("保存"));
    expect(saveButton?.element).toHaveProperty("disabled", true);
    expect(wrapper.text()).toContain("请输入 60-3600 之间的整数");
    expect(api.updatePlayAuthConfig).not.toHaveBeenCalled();
  });

  it("播放鉴权保存失败时恢复服务端快照", async () => {
    api.fetchPlayAuthConfig.mockResolvedValue({
      code: 0,
      message: "",
      data: { authEnabled: true, authBindClientIP: false, authTTLSeconds: 120 }
    });
    api.updatePlayAuthConfig.mockRejectedValue(new Error("保存失败"));
    const wrapper = mountPage();
    await flushPromises();
    await wrapper.find("[data-field='authBindClientIP'] button").trigger("click");
    await wrapper
      .findAll("button")
      .find(button => button.text().includes("保存"))
      ?.trigger("click");
    await flushPromises();

    expect(wrapper.find("[data-field='authEnabled'] button").text()).toBe("true");
    expect(wrapper.find("[data-field='authBindClientIP'] button").text()).toBe("false");
  });

  it("展示播放鉴权有效期和 IP 网络限制", async () => {
    const wrapper = mountPage();
    await flushPromises();

    expect(wrapper.find("[data-field='authEnabled']").attributes("data-tooltip")).toContain("按配置有效期");
    expect(wrapper.find("[data-field='authEnabled']").attributes("data-tooltip")).toContain("新连接");
    expect(wrapper.find("[data-field='authEnabled']").attributes("data-tooltip")).toContain("裸地址");
    expect(wrapper.find("[data-field='authBindClientIP']").attributes("data-tooltip")).toContain("NAT");
    expect(wrapper.find("[data-field='authBindClientIP']").attributes("data-tooltip")).toContain("VPN");
    expect(wrapper.find("[data-field='authTTLSeconds']").attributes("data-tooltip")).toContain("已签发凭证");
    expect(wrapper.find("[data-field='authTTLSeconds']").attributes("data-tooltip")).toContain("默认 120 秒");
  });

  it("removes unsupported legacy WVP configuration placeholders", async () => {
    const wrapper = mountPage();
    await flushPromises();

    expect(wrapper.text()).not.toContain("使用来源请求ip作为streamIp");
    expect(wrapper.text()).not.toContain("是否使用设备来源IP作为回复IP");
    expect(wrapper.text()).not.toContain("缺少国标ID是否给所有上级发送消息");
    expect(wrapper.text()).not.toContain("设置notify缓存队列最大长度");
  });

  it("keeps controls editable by default and only persists on save", async () => {
    const wrapper = mountPage();
    await flushPromises();

    const switchButton = wrapper.findAll("button").find(button => button.text() === "true");
    expect(switchButton?.element).toHaveProperty("disabled", false);
    expect(api.updatePositionHistoryConfig).not.toHaveBeenCalled();

    await switchButton?.trigger("click");
    expect(api.updatePositionHistoryConfig).not.toHaveBeenCalled();

    const saveButton = wrapper.findAll("button").find(button => button.text().includes("保存"));
    await saveButton?.trigger("click");
    await flushPromises();

    expect(api.updatePositionHistoryConfig).toHaveBeenCalledOnce();
    expect(api.updatePositionHistoryConfig).toHaveBeenCalledWith({ enabled: false, retentionDays: 7 });
    expect(wrapper.text()).toContain("保存");
  });

  it("edits and persists the retention days from the migrated position history settings", async () => {
    api.updatePositionHistoryConfig.mockResolvedValue({
      code: 0,
      message: "保存成功",
      data: { enabled: true, retentionDays: 30 }
    });
    const wrapper = mountPage();
    await flushPromises();

    const retentionDaysInput = wrapper.find("input[type='number']");
    expect(retentionDaysInput.element).toHaveProperty("disabled", false);
    await retentionDaysInput.setValue("30");

    const saveButton = wrapper.findAll("button").find(button => button.text().includes("保存"));
    await saveButton?.trigger("click");
    await flushPromises();

    expect(api.updatePositionHistoryConfig).toHaveBeenCalledWith({ enabled: true, retentionDays: 30 });
  });

  it("falls back to seven retention days for an older backend response", async () => {
    api.fetchPositionHistoryConfig.mockResolvedValue({ code: 0, message: "", data: { enabled: true } });
    const wrapper = mountPage();
    await flushPromises();

    expect(wrapper.find("input[type='number']").element).toHaveProperty("value", "7");
  });

  it("restores the saved value when reset", async () => {
    const wrapper = mountPage();
    await flushPromises();

    const switchButton = wrapper.findAll("button").find(button => button.text() === "true");
    await switchButton?.trigger("click");
    expect(wrapper.text()).toContain("false");

    const cancelButton = wrapper.findAll("button").find(button => button.text().includes("重置"));
    await cancelButton?.trigger("click");

    expect(api.updatePositionHistoryConfig).not.toHaveBeenCalled();
    expect(wrapper.text()).toContain("true");
    expect(wrapper.text()).toContain("保存");
  });

  it("loads, edits and saves the SDP compatibility mode only after explicit save", async () => {
    const wrapper = mountPage();
    await flushPromises();

    expect(api.fetchSDPExtensionConfig).toHaveBeenCalledOnce();
    expect(wrapper.text()).toContain("扩展 SDP 兼容模式");
    expect(wrapper.find("[data-field='sdpExtension']").attributes("data-tooltip")).toContain("一般设备无需开启");

    const falseSwitch = wrapper.find("[data-field='sdpExtension'] button");
    expect(falseSwitch?.element).toHaveProperty("disabled", false);

    expect(falseSwitch?.element).toHaveProperty("disabled", false);
    await falseSwitch?.trigger("click");
    expect(api.updateSDPExtensionConfig).not.toHaveBeenCalled();

    const saveButton = wrapper.findAll("button").find(button => button.text().includes("保存"));
    await saveButton?.trigger("click");
    await flushPromises();

    expect(api.updateSDPExtensionConfig).toHaveBeenCalledWith(true);
  });

  it("keeps the device time sync switch off by default and saves it through the aggregate config", async () => {
    const wrapper = mountPage();
    await flushPromises();

    expect(wrapper.find("[data-field='deviceTimeSync']").attributes("data-tooltip")).toContain("默认关闭");
    const timeSyncSwitch = wrapper.find("[data-field='deviceTimeSync'] button");
    expect(timeSyncSwitch.text()).toBe("false");

    await timeSyncSwitch.trigger("click");
    const saveButton = wrapper.findAll("button").find(button => button.text().includes("保存配置"))!;
    await saveButton.trigger("click");
    await flushPromises();

    expect(api.updateServiceConfig).toHaveBeenLastCalledWith(expect.objectContaining({ deviceTimeSync: { enabled: true } }));
  });

  it("presents and saves the PTZ default speed as a 1-10 level slider", async () => {
    const wrapper = mountPage();
    await flushPromises();

    expect(wrapper.text()).toContain("云台默认速度");
    expect(wrapper.text()).toContain("8 档");
    const speedSlider = wrapper.get("input[type='range']");
    expect(speedSlider.attributes()).toMatchObject({ min: "1", max: "10", step: "1" });
    expect(speedSlider.element).toHaveProperty("value", "8");
    expect(speedSlider.element).toHaveProperty("disabled", false);

    expect(speedSlider.element).toHaveProperty("disabled", false);
    await speedSlider.setValue("10");
    expect(wrapper.text()).toContain("10 档");
    const saveButton = wrapper.findAll("button").find(button => button.text().includes("保存"));
    await saveButton?.trigger("click");
    await flushPromises();

    expect(api.updatePTZDefaultSpeedConfig).toHaveBeenCalledWith(10);
  });

  it("loads and saves the default stream transport for newly discovered channels", async () => {
    const wrapper = mountPage();
    await flushPromises();

    expect(api.fetchDefaultChannelStreamTransportConfig).toHaveBeenCalledOnce();
    expect(wrapper.text()).toContain("新通道默认流传输模式");
    expect(wrapper.find("[data-field='defaultChannelStreamTransport']").attributes("data-tooltip")).toContain(
      "仅影响之后通过 Catalog 新发现的通道"
    );
    const transportSelect = wrapper
      .findAll("label")
      .find(label => label.text().includes("新通道默认流传输模式"))
      ?.find("select");
    expect(transportSelect?.classes()).toContain("stream-transport-select");
    expect(transportSelect?.element).toHaveProperty("value", "TCP-Passive");
    expect(transportSelect?.element).toHaveProperty("disabled", false);

    expect(transportSelect?.element).toHaveProperty("disabled", false);
    await transportSelect?.setValue("UDP");

    const saveButton = wrapper.findAll("button").find(button => button.text().includes("保存"));
    await saveButton?.trigger("click");
    await flushPromises();

    expect(api.updateDefaultChannelStreamTransportConfig).toHaveBeenCalledWith("UDP");
  });

  it("loads, saves, and cancels the default playback protocol", async () => {
    const wrapper = mountPage();
    await flushPromises();

    expect(api.fetchDefaultPlaybackProtocolConfig).toHaveBeenCalledOnce();
    expect(dictionaryApi.getDictItemsByDictCodeAPI).toHaveBeenCalledWith("gb28181_playback_protocol");
    const field = wrapper.find("[data-field='defaultProtocol']");
    expect(field.text()).toContain("默认播放协议");
    expect(field.find(".playback-protocol-select").exists()).toBe(true);
    expect(field.findAll("option").map(option => option.text())).toEqual(["WebRTC（低延迟）", "WS-FLV", "HTTP-FLV", "HLS"]);
    const select = field.get("select");
    expect(select.element).toHaveProperty("value", "ws-flv");
    expect(select.element).toHaveProperty("disabled", false);

    await select.setValue("webrtc");
    const cancelButton = wrapper.findAll("button").find(button => button.text().includes("重置"));
    await cancelButton?.trigger("click");
    expect(select.element).toHaveProperty("value", "ws-flv");

    await select.setValue("webrtc");
    const saveButton = wrapper.findAll("button").find(button => button.text().includes("保存"));
    await saveButton?.trigger("click");
    await flushPromises();
    expect(api.updateDefaultPlaybackProtocolConfig).toHaveBeenCalledWith("webrtc");
    expect(select.element).toHaveProperty("value", "webrtc");
  });

  it("loads, cancels, and saves the global playback settings as one aggregate", async () => {
    const wrapper = mountPage();
    await flushPromises();

    expect(api.fetchPlaybackSettingsConfig).toHaveBeenCalledOnce();
    expect(wrapper.text()).toContain("点播超时时间（毫秒）");
    expect(wrapper.text()).toContain("按需直播");
    expect(wrapper.text()).not.toContain("是否开启无人观看自动停止");
    expect(wrapper.find("[data-field='onDemandLive']").attributes("data-tooltip")).toContain("新通道默认值");
    expect(wrapper.find("[data-field='cloudRecordingEnabled']").attributes("data-tooltip")).toContain("新通道默认值");

    const timeout = wrapper.find("[data-field='playTimeoutMs'] input[type='number']");
    const onDemand = wrapper.find("[data-field='onDemandLive'] button");
    const recording = wrapper.find("[data-field='cloudRecordingEnabled'] button");
    expect(timeout.element).toHaveProperty("value", "10000");
    expect(timeout.element).toHaveProperty("disabled", false);
    expect(onDemand.text()).toBe("true");
    expect(recording.text()).toBe("false");

    await timeout.setValue("15000");
    await onDemand.trigger("click");
    await recording.trigger("click");
    const cancelButton = wrapper.findAll("button").find(button => button.text().includes("重置"));
    await cancelButton?.trigger("click");
    expect(timeout.element).toHaveProperty("value", "10000");
    expect(onDemand.text()).toBe("true");
    expect(recording.text()).toBe("false");
    expect(api.updatePlaybackSettingsConfig).not.toHaveBeenCalled();

    await timeout.setValue("15000");
    await onDemand.trigger("click");
    await recording.trigger("click");
    const saveButton = wrapper.findAll("button").find(button => button.text().includes("保存"));
    await saveButton?.trigger("click");
    await flushPromises();

    expect(api.updatePlaybackSettingsConfig).toHaveBeenCalledOnce();
    expect(api.updatePlaybackSettingsConfig).toHaveBeenCalledWith({
      playTimeoutMs: 15000,
      onDemandLive: false,
      cloudRecordingEnabled: true
    });
  });

  it("restores all playback settings when the aggregate save fails", async () => {
    api.updatePlaybackSettingsConfig.mockRejectedValue(new Error("保存失败"));
    const wrapper = mountPage();
    await flushPromises();

    const timeout = wrapper.find("[data-field='playTimeoutMs'] input[type='number']");
    const onDemand = wrapper.find("[data-field='onDemandLive'] button");
    const recording = wrapper.find("[data-field='cloudRecordingEnabled'] button");
    await timeout.setValue("15000");
    await onDemand.trigger("click");
    await recording.trigger("click");
    const saveButton = wrapper.findAll("button").find(button => button.text().includes("保存"));
    await saveButton?.trigger("click");
    await flushPromises();

    expect(timeout.element).toHaveProperty("value", "10000");
    expect(onDemand.text()).toBe("true");
    expect(recording.text()).toBe("false");
  });

  it("blocks aggregate save when the play timeout is outside the supported range", async () => {
    const wrapper = mountPage();
    await flushPromises();

    const timeout = wrapper.find("[data-field='playTimeoutMs'] input[type='number']");
    await timeout.setValue("999");
    const saveButton = wrapper.findAll("button").find(button => button.text().includes("保存"));
    expect(saveButton?.element).toHaveProperty("disabled", true);
    await saveButton?.trigger("click");
    expect(api.updatePlaybackSettingsConfig).not.toHaveBeenCalled();

    await timeout.setValue("300001");
    expect(saveButton?.element).toHaveProperty("disabled", true);
    expect(api.updatePlaybackSettingsConfig).not.toHaveBeenCalled();
  });

  it("loads and saves global subscription defaults", async () => {
    const wrapper = mountPage();
    await flushPromises();

    expect(api.fetchGlobalSubscriptionConfig).toHaveBeenCalledOnce();
    expect(wrapper.text()).toContain("全局订阅项目");
    expect(wrapper.text()).toContain("目录");
    expect(wrapper.text()).toContain("报警");
    expect(wrapper.text()).toContain("位置");
    expect(wrapper.text()).toContain("PTZ 精准位置变化（2022）");
    const subscriptionField = wrapper.find("[data-field='globalSubscriptionItems']");
    expect(subscriptionField.element.parentElement?.getAttribute("data-span")).toBe("24");
    const formFields = wrapper.findAll("[data-field]").map(field => field.attributes("data-field"));
    expect(formFields.indexOf("globalSubscriptionItems")).toBeGreaterThan(formFields.indexOf("preallocationMode"));

    wrapper.findComponent(CheckboxGroupStub).vm.$emit("update:modelValue", ["catalog", "alarm", "ptz_precise_position"]);
    await wrapper.vm.$nextTick();
    const saveButton = wrapper.findAll("button").find(button => button.text().includes("保存"));
    await saveButton?.trigger("click");
    await flushPromises();

    expect(api.updateGlobalSubscriptionConfig).toHaveBeenCalledWith(["catalog", "alarm", "ptz_precise_position"]);
  });

  it("loads and saves the default audio switch for newly discovered channels", async () => {
    const wrapper = mountPage();
    await flushPromises();

    expect(api.fetchDefaultChannelAudioConfig).toHaveBeenCalledOnce();
    const audioLabel = wrapper.findAll("label").find(label => label.text().includes("全局通道开启音频"));
    expect(wrapper.find("[data-field='defaultChannelAudioEnabled']").attributes("data-tooltip")).toContain(
      "仅影响之后通过 Catalog 新发现的通道"
    );
    const audioSwitch = audioLabel?.find("button");

    await audioSwitch?.trigger("click");
    const saveButton = wrapper.findAll("button").find(button => button.text().includes("保存"));
    await saveButton?.trigger("click");
    await flushPromises();

    expect(api.updateDefaultChannelAudioConfig).toHaveBeenCalledWith(false);
  });

  it("loads and saves the device-online channel synchronization switch", async () => {
    const wrapper = mountPage();
    await flushPromises();

    expect(api.fetchSyncChannelsOnOnlineConfig).toHaveBeenCalledOnce();
    expect(wrapper.text()).toContain("设备上线时同步通道");
    const syncSwitch = wrapper
      .findAll("label")
      .find(label => label.text().includes("设备上线时同步通道"))
      ?.find("button");
    expect(syncSwitch?.element).toHaveProperty("disabled", false);

    expect(syncSwitch?.element).toHaveProperty("disabled", false);
    await syncSwitch?.trigger("click");

    const saveButton = wrapper.findAll("button").find(button => button.text().includes("保存"));
    await saveButton?.trigger("click");
    await flushPromises();

    expect(api.updateSyncChannelsOnOnlineConfig).toHaveBeenCalledWith(false);
  });

  it("loads and saves the SIP trace switch with immediate-apply feedback", async () => {
    const wrapper = mountPage();
    await flushPromises();

    expect(api.fetchSIPLogConfig).toHaveBeenCalledOnce();
    expect(wrapper.text()).toContain("是否开启 SIP 日志");
    expect(wrapper.find("[data-field='sipLogEnabled']").attributes("data-tooltip")).toContain("热重载 SIP 服务");
    const sipLogSwitch = wrapper
      .findAll("label")
      .find(label => label.text().includes("是否开启 SIP 日志"))
      ?.find("button");
    expect(sipLogSwitch?.element).toHaveProperty("disabled", false);

    expect(sipLogSwitch?.element).toHaveProperty("disabled", false);
    await sipLogSwitch?.trigger("click");

    const saveButton = wrapper.findAll("button").find(button => button.text().includes("保存"));
    await saveButton?.trigger("click");
    await flushPromises();

    expect(api.updateSIPLogConfig).toHaveBeenCalledWith({ enabled: true });
  });

  it("no longer renders the SIP retention entry on the service config page", async () => {
    api.fetchSIPLogConfig.mockResolvedValue({
      code: 0,
      message: "",
      data: { enabled: false, retentionDays: 30, applied: true }
    });
    const wrapper = mountPage();
    await flushPromises();

    expect(wrapper.find("[data-field='sipLogRetentionDays']").exists()).toBe(false);
    expect(wrapper.text()).not.toContain("SIP 日志保留天数");
    expect(wrapper.text()).not.toContain("前往日志清理配置");
  });

  it("loads and saves the ignore channel offline status notify switch", async () => {
    const wrapper = mountPage();
    await flushPromises();

    expect(api.fetchIgnoreChannelOfflineStatusNotifyConfig).toHaveBeenCalledOnce();
    expect(wrapper.text()).toContain("忽略通道离线/异常通知");
    expect(wrapper.find("[data-field='ignoreChannelOfflineStatusNotify']").attributes("data-tooltip")).toContain(
      "OFF、VLOST、DEFECT"
    );
    const statusSwitch = wrapper
      .findAll("label")
      .find(label => label.text().includes("忽略通道离线/异常通知"))
      ?.find("button");
    expect(statusSwitch?.element).toHaveProperty("disabled", false);

    expect(statusSwitch?.element).toHaveProperty("disabled", false);
    await statusSwitch?.trigger("click");

    const saveButton = wrapper.findAll("button").find(button => button.text().includes("保存"));
    await saveButton?.trigger("click");
    await flushPromises();

    expect(api.updateIgnoreChannelOfflineStatusNotifyConfig).toHaveBeenCalledWith(true);
  });

  it("loads and saves the online-on-heartbeat switch", async () => {
    const wrapper = mountPage();
    await flushPromises();

    expect(api.fetchOnlineOnHeartbeatConfig).toHaveBeenCalledOnce();
    expect(wrapper.text()).toContain("心跳恢复设备在线状态");
    expect(wrapper.find("[data-field='onlineOnHeartbeat']").attributes("data-tooltip")).toContain("关闭后仍记录最后心跳时间");
    const heartbeatSwitch = wrapper
      .findAll("label")
      .find(label => label.text().includes("心跳恢复设备在线状态"))
      ?.find("button");
    expect(heartbeatSwitch?.element).toHaveProperty("disabled", false);

    expect(heartbeatSwitch?.element).toHaveProperty("disabled", false);
    await heartbeatSwitch?.trigger("click");

    const saveButton = wrapper.findAll("button").find(button => button.text().includes("保存"));
    await saveButton?.trigger("click");
    await flushPromises();

    expect(api.updateOnlineOnHeartbeatConfig).toHaveBeenCalledWith(false);
  });

  it("loads and saves the alarm message storage switch", async () => {
    const wrapper = mountPage();
    await flushPromises();

    expect(api.fetchSaveAlarmMessagesConfig).toHaveBeenCalledOnce();
    expect(wrapper.text()).toContain("是否存储报警消息");
    expect(wrapper.find("[data-field='saveAlarmMessages']").attributes("data-tooltip")).toContain("关闭后仍接收和解析报警通知");
    expect(wrapper.find("[data-field='saveAlarmMessages']").attributes("data-tooltip")).toContain("默认关闭");
    const alarmSwitch = wrapper
      .findAll("label")
      .find(label => label.text().includes("是否存储报警消息"))
      ?.find("button");
    expect(alarmSwitch?.element).toHaveProperty("disabled", false);

    expect(alarmSwitch?.element).toHaveProperty("disabled", false);
    await alarmSwitch?.trigger("click");

    const saveButton = wrapper.findAll("button").find(button => button.text().includes("保存"));
    await saveButton?.trigger("click");
    await flushPromises();

    expect(api.updateSaveAlarmMessagesConfig).toHaveBeenCalledWith(false);
  });

  it("loads and saves the SIP command timeout and preallocation mode", async () => {
    const wrapper = mountPage();
    await flushPromises();

    expect(api.fetchSIPCommandTimeoutConfig).toHaveBeenCalledOnce();
    expect(api.fetchPreallocationModeConfig).toHaveBeenCalledOnce();
    expect(wrapper.text()).toContain("SIP 命令超时时间（秒）");
    expect(wrapper.find("[data-field='preallocationMode']").attributes("data-tooltip")).toContain("未知国标 ID 将被拒绝注册");

    const timeoutInputs = wrapper.findAll("input[type='number']");
    const timeoutInput = timeoutInputs.find(input => input.element.getAttribute("value") === "10");
    expect(timeoutInput?.element).toHaveProperty("disabled", false);
    await timeoutInput?.setValue("30");

    const preallocationSwitch = wrapper
      .findAll("label")
      .find(label => label.text().includes("预分配模式"))
      ?.find("button");
    expect(preallocationSwitch?.element).toHaveProperty("disabled", false);
    await preallocationSwitch?.trigger("click");

    const saveButton = wrapper.findAll("button").find(button => button.text().includes("保存"));
    await saveButton?.trigger("click");
    await flushPromises();

    expect(api.updateSIPCommandTimeoutConfig).toHaveBeenCalledWith(30);
    expect(api.updatePreallocationModeConfig).toHaveBeenCalledWith(true);
  });

  it("shows when the saved SIP trace switch is not applied to the runtime", async () => {
    api.fetchSIPLogConfig.mockResolvedValue({ code: 0, message: "", data: { enabled: true, applied: false } });

    const wrapper = mountPage();
    await flushPromises();

    expect(wrapper.find("[data-field='sipLogEnabled']").attributes("data-tooltip")).toContain("配置尚未应用");
  });

  it("shows the default share switch and all unified expiry choices without disabling expiry", async () => {
    const wrapper = mountPage();
    await flushPromises();
    const toggle = wrapper.get("[data-field='videoShare.defaultEnabled'] button");
    const field = wrapper.get("[data-field='videoShare.ttlSeconds']");
    expect(toggle.text()).toBe("false");
    expect(field.get("select").element).toHaveProperty("value", "300");
    expect(field.get("select").element).toHaveProperty("disabled", false);
    expect(field.findAll("option").map(option => [option.attributes("value"), option.text()])).toEqual([
      ["180", "3 分钟"],
      ["300", "5 分钟"],
      ["1800", "30 分钟"],
      ["3600", "1 小时"],
      ["custom", "自定义"]
    ]);
    expect(toggle.element.closest("label")?.getAttribute("data-tooltip")).toContain("仅影响新注册设备");
    expect(field.attributes("data-tooltip")).toContain("只影响之后生成的链接");
    wrapper.unmount();
  });

  it.each([
    ["180", 180],
    ["300", 300],
    ["1800", 1800],
    ["3600", 3600]
  ])("saves the unified share expiry %s through the aggregate API", async (choice, seconds) => {
    const wrapper = mountPage();
    await flushPromises();
    await wrapper.get("[data-field='videoShare.defaultEnabled'] button").trigger("click");
    await wrapper.get("[data-field='videoShare.ttlSeconds'] select").setValue(choice);
    expect(api.updateServiceConfig).not.toHaveBeenCalled();
    await wrapper
      .findAll("button")
      .find(button => button.text().includes("保存配置"))!
      .trigger("click");
    await flushPromises();
    expect(api.updateServiceConfig).toHaveBeenLastCalledWith(
      expect.objectContaining({
        videoShare: { defaultEnabled: true, ttlSeconds: seconds }
      })
    );
    expect(wrapper.find(".service-config-unsaved").exists()).toBe(false);
    expect(wrapper.get("[data-field='videoShare.defaultEnabled'] button").text()).toBe("true");
    expect(wrapper.get("[data-field='videoShare.ttlSeconds'] select").element).toHaveProperty("value", choice);
    wrapper.unmount();
  });

  it("blocks invalid custom share minutes and saves a valid seven-minute value", async () => {
    const wrapper = mountPage();
    await flushPromises();
    const field = wrapper.get("[data-field='videoShare.ttlSeconds']");
    await field.get("select").setValue("custom");
    const input = field.get("input");
    const save = wrapper.findAll("button").find(button => button.text().includes("保存配置"))!;
    for (const invalid of ["", "0", "-1", "1.5", "9007199254740991"]) {
      await input.setValue(invalid);
      expect(save.element).toHaveProperty("disabled", true);
      expect(field.attributes("data-validate-status")).toBe("error");
      expect(field.text()).toContain("正整数分钟");
      await save.trigger("click");
      expect(api.updateServiceConfig).not.toHaveBeenCalled();
    }
    await input.setValue("7");
    expect(save.element).toHaveProperty("disabled", false);
    await save.trigger("click");
    await flushPromises();
    expect(api.updateServiceConfig).toHaveBeenLastCalledWith(
      expect.objectContaining({
        videoShare: { defaultEnabled: false, ttlSeconds: 420 }
      })
    );
    expect(field.get("select").element).toHaveProperty("value", "custom");
    expect(field.get("input").element).toHaveProperty("value", "7");
    wrapper.unmount();
  });

  it("resets share drafts and keeps the saved snapshot after a failed save", async () => {
    const wrapper = mountPage();
    await flushPromises();
    const field = wrapper.get("[data-field='videoShare.ttlSeconds']");
    const toggle = wrapper.get("[data-field='videoShare.defaultEnabled'] button");
    const reset = wrapper.findAll("button").find(button => button.text().includes("重置"))!;
    const save = wrapper.findAll("button").find(button => button.text().includes("保存配置"))!;
    await toggle.trigger("click");
    await field.get("select").setValue("1800");
    await reset.trigger("click");
    expect(toggle.text()).toBe("false");
    expect(field.get("select").element).toHaveProperty("value", "300");
    expect(api.updateServiceConfig).not.toHaveBeenCalled();
    await toggle.trigger("click");
    await field.get("select").setValue("custom");
    await field.get("input").setValue("7");
    api.updateServiceConfig.mockResolvedValueOnce({ code: 500, message: "保存失败" });
    await save.trigger("click");
    await flushPromises();
    expect(aggregateSnapshot.videoShare).toEqual({ defaultEnabled: false, ttlSeconds: 300 });
    await reset.trigger("click");
    expect(toggle.text()).toBe("false");
    expect(field.get("select").element).toHaveProperty("value", "300");
    expect(wrapper.find(".service-config-unsaved").exists()).toBe(false);
    wrapper.unmount();
  });
});
