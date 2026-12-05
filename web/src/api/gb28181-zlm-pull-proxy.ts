import { http } from "@/utils/http";
import { baseUrlApi } from "./utils";
import type { BaseResult } from "./types";

/** 无人观看处理策略：keep = 常驻保流；ondemand = 按需拉流。 */
export type PullProxyNoneReader = "keep" | "ondemand";

export interface PullProxyItem {
  id: number;
  /** 用户起的名称，选填；空串表示没填，界面回落显示流 ID。 */
  name: string;
  nodeId: number;
  nodeName: string;
  app: string;
  stream: string;
  /** 已脱敏的拉流地址（口令固定为 ******）。 */
  sourceUrl: string;
  timeoutSec: number;
  /** 0 = TCP，1 = UDP。 */
  rtpType: number;
  noneReader: PullProxyNoneReader;
  /** -1 表示无限重试。 */
  retryCount: number;
  enableAudio: boolean;
  enableMp4: boolean;
  enabled: boolean;
  /** 归属部门；列表已按当前账号的数据权限过滤，这里只作标识。 */
  ownerDeptId: number;
  /** 归属部门名，仅用于展示（部门改名后会变，别拿它做判断）。 */
  ownerDeptName: string;
  createdBy: number;
  createdAt: number;
  /** ZLM 侧此刻是否存在这个代理对象。 */
  present: boolean;
  online: boolean;
  status: number;
  statusText?: string;
  liveSecs: number;
  readerCount: number;
  bytesSpeed: number;
  rePullCount: number;
  /** 可直接交给第三方播放器的地址；键为 wsFlv / httpFlv / hls 等。 */
  playbackUrls: Record<string, string | null>;
}

export interface PullProxyPage {
  list: PullProxyItem[];
  total: number;
  page: number;
  pageSize: number;
  truncated: boolean;
}

export interface PullProxyListQuery {
  keyword?: string;
  nodeId?: number;
  status?: "all" | "online" | "offline" | "disabled";
  page?: number;
  pageSize?: number;
}

export interface PullProxyCreateRequest {
  /** 名称，选填（≤64 字符）。 */
  name?: string;
  nodeId: number;
  sourceUrl: string;
  timeoutSec?: number;
  rtpType?: number;
  noneReader?: PullProxyNoneReader;
  retryCount?: number;
  enableAudio?: boolean;
  enableMp4?: boolean;
  /** 默认 true。传 false 表示先建配置、暂不拉流。 */
  enabled?: boolean;
}

/** 可编辑项。节点与源地址不可改（流 ID 是地址指纹，改地址等于换一路流）。 */
export interface PullProxyUpdateRequest {
  name?: string;
  timeoutSec?: number;
  rtpType?: number;
  noneReader?: PullProxyNoneReader;
  retryCount?: number;
  enableAudio?: boolean;
  enableMp4?: boolean;
}

export const listPullProxies = (query: PullProxyListQuery = {}, signal?: AbortSignal) => {
  const params = Object.fromEntries(
    Object.entries(query).filter(([, value]) => value !== undefined && value !== null && value !== "")
  );
  const options: { params?: Record<string, unknown>; signal?: AbortSignal } = {};
  if (Object.keys(params).length > 0) options.params = params;
  if (signal) options.signal = signal;
  return http.request<BaseResult<PullProxyPage>>(
    "get",
    baseUrlApi("gb28181/zlm/pull-proxies"),
    Object.keys(options).length > 0 ? options : undefined
  );
};

export const createPullProxy = (request: PullProxyCreateRequest) =>
  http.request<BaseResult<PullProxyItem>>("post", baseUrlApi("gb28181/zlm/pull-proxies"), { data: request });

export const updatePullProxy = (id: number, request: PullProxyUpdateRequest) =>
  http.request<BaseResult<PullProxyItem>>("put", baseUrlApi(`gb28181/zlm/pull-proxies/${id}`), { data: request });

export const setPullProxyEnabled = (id: number, enabled: boolean) =>
  http.request<BaseResult<PullProxyItem>>("post", baseUrlApi(`gb28181/zlm/pull-proxies/${id}/enabled`), {
    data: { enabled }
  });

/** 断开这路流的所有观看者；配置与启用状态保留，点播放可重新拉起。 */
export const stopPullProxyStream = (id: number) =>
  http.request<BaseResult<PullProxyItem>>("post", baseUrlApi(`gb28181/zlm/pull-proxies/${id}/stop`));

/** 把已停止的代理重新拉起来（停止之后点播放走这里）。 */
export const startPullProxyStream = (id: number) =>
  http.request<BaseResult<PullProxyItem>>("post", baseUrlApi(`gb28181/zlm/pull-proxies/${id}/start`));

export const deletePullProxy = (id: number) =>
  http.request<BaseResult<{ id: number }>>("delete", baseUrlApi(`gb28181/zlm/pull-proxies/${id}`));
