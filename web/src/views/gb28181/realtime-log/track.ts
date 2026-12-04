import type { RealtimeBusinessLogEvent, RealtimeLogFilter } from "@/api/realtime-business-log";

/**
 * 「追踪」= 用一条日志自带的关联字段，把同一串事情全捞出来。
 *
 * 为什么需要：实时日志是一条平铺的流水，一次报障在页面上通常散落在十几行里
 * （接口进入 → 业务判定 → SIP 交互 → 媒体协商 → 失败收尾），中间还夹着别的事。
 * 手点之前只能在搜索框里拼关键字，而关键字是猜的 —— 这就是「看着满屏日志
 * 却定位不出来」的直接原因。点一下关联字段，只看这一串，链路立刻成线。
 *
 * 顺序即优先级：越窄越靠前。requestId 覆盖一次接口调用的全部行；
 * deviceId 覆盖面最广但也最杂，所以放最后。
 */
export const TRACKABLE_KEYS = [
  ["requestId", "请求"],
  ["callId", "SIP 会话"],
  ["operationId", "操作"],
  ["streamId", "流"],
  ["deviceId", "设备"],
  ["channelId", "通道"]
] as const;

export type TrackableKey = (typeof TRACKABLE_KEYS)[number][0];

export interface TrackingTarget {
  key: TrackableKey;
  value: string;
  /** 中文名，直接显示在追踪条上 */
  label: string;
}

/** 取这一行最适合追踪的关联字段；一个都没有就返回 null（这类行不提供追踪入口）。 */
export function pickTrackingTarget(event: RealtimeBusinessLogEvent): TrackingTarget | null {
  for (const [key, label] of TRACKABLE_KEYS) {
    const value = (event[key] || "").trim();
    if (value) return { key, value, label };
  }
  return null;
}

/** 页面侧过滤：追踪时只留同一个关联值，退出追踪时全放行。 */
export function matchesTracking(event: RealtimeBusinessLogEvent, target: TrackingTarget | null): boolean {
  if (!target) return true;
  return (event[target.key] || "").trim() === target.value;
}

/**
 * 服务端过滤条件。
 *
 * ⛔ 必须在服务端过滤，不能只在页面上筛：后端环形缓冲只有 2000 条，
 * 不筛的话要追的那串早被别的日志挤出去了（页面刷新一下前因全没了）。
 * 后端的 RealtimeFilter 认的正是这几个字段名，所以直接同名透传。
 */
export function trackingFilter(target: TrackingTarget | null): RealtimeLogFilter {
  if (!target) return {};
  const filter: RealtimeLogFilter = {};
  filter[target.key] = target.value;
  return filter;
}

/** 追踪条上那句人话：「正在追踪 请求 = abc」。 */
export function describeTracking(target: TrackingTarget | null): string {
  return target ? `${target.label} ${target.value}` : "";
}
