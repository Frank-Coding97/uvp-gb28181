import { http } from "@/utils/http";
import { baseUrlApi } from "./utils";
import type { BaseResult } from "./types";
import type { ZLMPage, ZLMPageQuery } from "./gb28181-zlm-runtime";

/**
 * 推流接入：给一路 app/stream 配固定密钥并下发推流地址。
 *
 * ⛔ 与「流转发」（ZLM 的 streamPusherProxy）方向相反：
 * 流转发是平台把流推给别人，推流接入是别人推到平台。
 */
export interface ZLMPushIngest {
  id: number;
  nodeId: number;
  nodeName: string;
  app: string;
  stream: string;
  name: string;
  /** 固定密钥，地址以 ?key= 携带；重置后旧地址立即失效。 */
  secret: string;
  enabled: boolean;
  /**
   * 这路推流要不要音频轨。false 时 ZLM 在 on_publish 后直接丢弃音频轨，
   * 所有协议、所有观看者看到的都是纯视频流 —— 不是播放器静音。
   */
  enableAudio: boolean;
  /** 对方一推上来就自动录 MP4，文件进云端录像。 */
  recordEnabled: boolean;
  /** 归属部门；列表已按当前账号的数据权限过滤，这里只作标识。 */
  ownerDeptId: number;
  /** 归属部门名，仅用于展示（部门改名后会变，别拿它做判断）。 */
  ownerDeptName: string;
  createdBy: number;
  createdAt: number;
  /** 已带 ?key=；节点没开对应协议时为空串。 */
  rtmpUrl: string;
  rtspUrl: string;
  /** false 表示节点端口没读到，地址用了 ZLM 默认端口。 */
  portsProbed: boolean;
  /**
   * 此刻 ZLM 里是否真的存在这一路 app/stream —— 也就是「对方正在推」。
   *
   * ⛔ 它是实时运行态，不是「历史上推过一次」；推流方断开时 ZLM 不回调平台，
   *    只有 getMediaList 能回答，所以这个字段只能来自列表接口的实时查询。
   */
  online: boolean;
  readerCount: number;
  bytesSpeed: number;
  liveSecs: number;
  /**
   * 平台自己播放用的地址（不带 key）。节点端口没探测到时是空对象，
   * 此时不能开播放器 —— 拼出来的端口必然打不开。
   */
  playbackUrls: Record<string, string | null>;
}

export type ZLMPushIngestPage = ZLMPage<ZLMPushIngest>;

export interface ZLMPushIngestQuery extends ZLMPageQuery {
  nodeId?: number;
  keyword?: string;
}

export interface ZLMPushIngestCreateRequest {
  nodeId: number;
  app?: string;
  stream: string;
  name?: string;
  /** 不传按 true 处理（保留声音）。 */
  enableAudio?: boolean;
  recordEnabled?: boolean;
}

export interface ZLMPushIngestPatch {
  name?: string;
  enabled?: boolean;
  enableAudio?: boolean;
  recordEnabled?: boolean;
}

export const listZLMPushIngests = (query: ZLMPushIngestQuery = {}, signal?: AbortSignal) => {
  const params = Object.fromEntries(
    Object.entries(query).filter(([, value]) => value !== undefined && value !== null && value !== "")
  );
  const options: { params?: Record<string, unknown>; signal?: AbortSignal } = {};
  if (Object.keys(params).length > 0) options.params = params;
  if (signal) options.signal = signal;
  return http.request<BaseResult<ZLMPushIngestPage>>(
    "get",
    baseUrlApi("gb28181/zlm/push-ingests"),
    Object.keys(options).length > 0 ? options : undefined
  );
};

export const createZLMPushIngest = (request: ZLMPushIngestCreateRequest) =>
  http.request<BaseResult<ZLMPushIngest>>("post", baseUrlApi("gb28181/zlm/push-ingests"), { data: request });

export const updateZLMPushIngest = (id: number, request: ZLMPushIngestPatch) =>
  http.request<BaseResult<ZLMPushIngest>>("put", baseUrlApi(`gb28181/zlm/push-ingests/${id}`), { data: request });

export const resetZLMPushIngestSecret = (id: number) =>
  http.request<BaseResult<ZLMPushIngest>>("post", baseUrlApi(`gb28181/zlm/push-ingests/${id}/reset`));

/**
 * 断开正在推的那一路（close_streams 强制关流，配置不动）。
 *
 * ⛔ 只断连接：对方若配了自动重连会立刻推回来，要真正挡住得停用或换密钥。
 * `closed=false` 表示点下去时对方已经自己断了，不是失败。
 */
export const stopZLMPushIngestStream = (id: number) =>
  http.request<BaseResult<{ id: number; closed: boolean }>>("post", baseUrlApi(`gb28181/zlm/push-ingests/${id}/stop`));

export const deleteZLMPushIngest = (id: number) =>
  http.request<BaseResult<{ id: number }>>("delete", baseUrlApi(`gb28181/zlm/push-ingests/${id}`));
