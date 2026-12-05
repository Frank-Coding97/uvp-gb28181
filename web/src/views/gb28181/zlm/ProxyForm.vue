<script setup lang="ts">
import { computed, reactive, ref, watch } from "vue";
import type { ZLMCapabilityState, ZLMPullProxyCreateRequest, ZLMPushProxyCreateRequest } from "@/api/gb28181-zlm-ingress";
import { listZLMNodeStreams } from "@/api/gb28181-zlm-runtime";
import { buildProxyCreateRequest, proxyCapabilityPresentation, type ProxyFormState, type ProxyTab } from "./proxyManagementState";

const props = defineProps<{
  visible: boolean;
  kind: ProxyTab;
  capability: ZLMCapabilityState;
  permitted: boolean;
  loading?: boolean;
  /** 流转发的源流要从当前节点的在线流里挑，没有节点就退回手填。 */
  nodeId?: number | null;
}>();

const emit = defineEmits<{
  "update:visible": [visible: boolean];
  submit: [request: ZLMPullProxyCreateRequest | ZLMPushProxyCreateRequest];
}>();

const EMPTY_FORM: ProxyFormState = {
  schema: "rtsp",
  vhost: "__defaultVhost__",
  app: "live",
  stream: "",
  url: "",
  retryCount: "",
  rtpType: "",
  timeoutSec: ""
};

const form = reactive<ProxyFormState>({ ...EMPTY_FORM });
const errors = reactive<Record<string, string>>({});
const capability = computed(() => proxyCapabilityPresentation(props.capability));
const canSubmit = computed(() => capability.value.actionable && props.permitted && !props.loading);

const isPush = computed(() => props.kind === "push");

/** 当前节点的在线流。流转发只能转发本机已有的流，手敲 app/stream 太容易写错。 */
const streamRows = ref<Array<{ app: string; stream: string; vhost: string; schema: string }>>([]);
const streamLoading = ref(false);
const streamError = ref("");

const appOptions = computed(() => {
  const apps = [...new Set(streamRows.value.map(row => row.app).filter(Boolean))];
  return apps.map(app => ({ label: app, value: app }));
});

/**
 * Stream 选项必须按 app/stream 去重。
 *
 * ⛔ ZLM 的 getMediaList 是「一路流 × 每种协议」一行：同一路 live/aaa 会同时
 *    以 rtmp / rtsp / hls / flv 出现好几次。直接 map 出来就是下拉里一串一模一样的
 *    「aaa」，而且 Arco 用 value 当 key —— 重复 value 会让每一项都渲染成选中态
 *    （整片浅蓝底），看着像坏了。
 */
const streamOptions = computed(() => {
  const app = form.app.trim();
  const seen = new Set<string>();
  const options: Array<{ label: string; value: string }> = [];
  for (const row of streamRows.value) {
    if (app && row.app !== app) continue;
    if (!row.stream || seen.has(row.stream)) continue;
    seen.add(row.stream);
    options.push({ label: row.stream, value: row.stream });
  }
  return options;
});

const streamHint = computed(() => {
  if (streamError.value) return streamError.value;
  if (!props.nodeId) return "先选择节点才能列出在线流，也可以直接手填。";
  if (streamLoading.value) return "正在读取当前节点的在线流…";
  if (!streamRows.value.length) return "当前节点没有在线流，可以直接手填。";
  return "从当前节点的在线流中选择，也可以直接手填。";
});

/** RTP 类型只对 RTSP 推流有意义，选 RTMP 时既不显示也不提交。 */
const targetScheme = computed(() => {
  const raw = form.url.trim();
  const match = /^([a-zA-Z][a-zA-Z0-9+.-]*):\/\//.exec(raw);
  return match ? match[1].toLowerCase() : "";
});
const showRtpType = computed(() => !isPush.value || targetScheme.value === "" || targetScheme.value.startsWith("rtsp"));
const rtpOptions = [
  { label: "TCP（默认）", value: "" },
  { label: "UDP", value: "1" },
  { label: "组播", value: "2" }
];

async function loadStreamOptions() {
  streamRows.value = [];
  streamError.value = "";
  if (!isPush.value || !props.nodeId) return;
  streamLoading.value = true;
  try {
    const response = await listZLMNodeStreams(props.nodeId, { page: 1, pageSize: 200 });
    if (response.code !== 0 || !response.data) throw new Error(response.message || "在线流加载失败");
    streamRows.value = (response.data.list ?? []).map(item => ({
      app: item.media?.app ?? "",
      stream: item.media?.stream ?? "",
      vhost: item.media?.vhost ?? "",
      schema: item.media?.schema ?? ""
    }));
  } catch (error) {
    streamError.value = error instanceof Error ? error.message : "在线流加载失败，可直接手填";
  } finally {
    streamLoading.value = false;
  }
}

/** 选中在线流后把隐藏的 vhost 一起带上，避免默认 vhost 与实际流不匹配。 */
function applySelectedStream(stream: string) {
  const row = streamRows.value.find(item => item.stream === stream && item.app === form.app.trim());
  if (row?.vhost) form.vhost = row.vhost;
  validate();
}

function clearErrors() {
  Object.keys(errors).forEach(key => delete errors[key]);
}

function reset() {
  Object.assign(form, { ...EMPTY_FORM });
  clearErrors();
  void loadStreamOptions();
}

watch(
  () => [props.visible, props.kind] as const,
  ([visible]) => {
    if (visible) reset();
  }
);

// 弹窗开着时换节点只重读在线流，不把已经填了一半的表单清空。
watch(
  () => props.nodeId,
  () => {
    if (props.visible) void loadStreamOptions();
  }
);

function validate() {
  const result = buildProxyCreateRequest(props.kind, form);
  clearErrors();
  Object.assign(errors, result.errors);
  return result;
}

function submit() {
  if (!canSubmit.value) return;
  const result = validate();
  if (result.request) emit("submit", result.request);
}

function close() {
  if (!props.loading) emit("update:visible", false);
}
</script>

<template>
  <a-modal
    :visible="visible"
    modal-class="uvp-system-dialog"
    :width="680"
    :footer="false"
    :mask-closable="false"
    unmount-on-close
    @cancel="close"
  >
    <template #title>创建{{ kind === "pull" ? "拉流代理" : "流转发" }}</template>
    <a-alert v-if="!capability.actionable" type="warning">{{ capability.label }}，创建操作保持禁用。</a-alert>
    <a-alert v-else-if="!permitted" type="warning">当前账号缺少代理管理权限。</a-alert>
    <a-form :model="form" layout="vertical" class="proxy-form" @submit-success="submit">
      <template v-if="isPush">
        <div class="form-grid form-grid--media">
          <a-form-item label="App" required :validate-status="errors.app ? 'error' : undefined" :help="errors.app">
            <a-select
              v-model="form.app"
              :options="appOptions"
              :loading="streamLoading"
              allow-search
              allow-create
              placeholder="live"
              @change="validate"
            />
          </a-form-item>
          <a-form-item
            label="Stream"
            required
            :validate-status="errors.stream ? 'error' : undefined"
            :help="errors.stream || streamHint"
          >
            <a-select
              v-model="form.stream"
              :options="streamOptions"
              :loading="streamLoading"
              allow-search
              allow-create
              placeholder="camera-01"
              @change="applySelectedStream"
            />
          </a-form-item>
        </div>
      </template>
      <div v-else class="form-grid form-grid--media">
        <a-form-item label="Schema" required :validate-status="errors.schema ? 'error' : undefined" :help="errors.schema">
          <a-input v-model="form.schema" allow-clear placeholder="rtsp" @blur="validate" />
        </a-form-item>
        <a-form-item label="VHost" required :validate-status="errors.vhost ? 'error' : undefined" :help="errors.vhost">
          <a-input v-model="form.vhost" allow-clear placeholder="__defaultVhost__" @blur="validate" />
        </a-form-item>
        <a-form-item label="App" required :validate-status="errors.app ? 'error' : undefined" :help="errors.app">
          <a-input v-model="form.app" allow-clear placeholder="live" @blur="validate" />
        </a-form-item>
        <a-form-item label="Stream" required :validate-status="errors.stream ? 'error' : undefined" :help="errors.stream">
          <a-input v-model="form.stream" allow-clear placeholder="camera-01" @blur="validate" />
        </a-form-item>
      </div>
      <a-form-item
        :label="kind === 'pull' ? '源地址' : '目标地址'"
        required
        :validate-status="errors.url ? 'error' : undefined"
        :help="
          errors.url ||
          (kind === 'pull'
            ? '完整地址仅在本次创建请求中提交；列表只展示后端脱敏摘要。'
            : '推流去向，支持 rtmp:// 与 rtsp://；协议会自动同步到 Schema，不需要再选一次。')
        "
      >
        <a-input
          v-if="isPush"
          v-model="form.url"
          allow-clear
          autocomplete="off"
          placeholder="rtmp://media.example/live/out"
          @blur="validate"
        />
        <a-input-password
          v-else
          v-model="form.url"
          allow-clear
          autocomplete="off"
          placeholder="rtsp://camera.example/live"
          @blur="validate"
        />
      </a-form-item>
      <div class="form-grid">
        <a-form-item
          label="重试次数"
          :validate-status="errors.retryCount ? 'error' : undefined"
          :help="errors.retryCount || '留空用默认 3 次，范围 0–10。'"
        >
          <a-input v-model="form.retryCount" allow-clear inputmode="numeric" placeholder="留空" @blur="validate" />
        </a-form-item>
        <a-form-item
          label="超时（秒）"
          :validate-status="errors.timeoutSec ? 'error' : undefined"
          :help="errors.timeoutSec || '留空用默认 5 秒，范围 0.1–30。'"
        >
          <a-input v-model="form.timeoutSec" allow-clear inputmode="decimal" placeholder="留空" @blur="validate" />
        </a-form-item>
        <a-form-item
          v-if="showRtpType"
          label="RTP 类型"
          :validate-status="errors.rtpType ? 'error' : undefined"
          :help="errors.rtpType || (isPush ? '仅 RTSP 推流使用，RTMP 不提交该参数。' : '0 / 1 / 2；留空使用后端默认值。')"
        >
          <a-select v-if="isPush" v-model="form.rtpType" :options="rtpOptions" @change="validate" />
          <a-input v-else v-model="form.rtpType" allow-clear inputmode="numeric" placeholder="留空" @blur="validate" />
        </a-form-item>
      </div>
      <div class="form-actions">
        <a-button :disabled="loading" @click="close" class="uvp-btn-neutral">取消</a-button>
        <a-button type="primary" html-type="submit" :loading="loading" :disabled="!canSubmit">确认创建</a-button>
      </div>
    </a-form>
  </a-modal>
</template>

<style scoped>
.proxy-form {
  margin-top: 16px;
}
.form-grid {
  display: grid;
  grid-template-columns: repeat(3, minmax(0, 1fr));
  gap: 12px;
}
.form-grid--media {
  grid-template-columns: repeat(2, minmax(0, 1fr));
}
.form-actions {
  display: flex;
  gap: 8px;
  justify-content: flex-end;
  margin-top: 8px;
}

@media (width <= 700px) {
  .form-grid,
  .form-grid--media {
    grid-template-columns: 1fr;
  }
}
</style>
