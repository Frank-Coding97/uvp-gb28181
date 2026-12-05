import type { PullProxyItem } from "@/api/gb28181-zlm-pull-proxy";
import type { ZLMPushIngest } from "@/api/gb28181-zlm-push-ingest";

/** 多屏播放左侧「推拉流」页签里的一路可选流。 */
export type IngressStreamKind = "pull" | "push";

export interface IngressStreamSource {
  kind: IngressStreamKind;
  id: number;
  /** 用户起的名称，空串表示没填，界面回落显示 stream。 */
  name: string;
  app: string;
  stream: string;
  nodeId: number;
  nodeName: string;
  enableAudio: boolean;
  /** 拉流代理：配置是否启用。推流接入：同样有启用态（停用后拒绝推流）。 */
  enabled: boolean;
  /** 此刻媒体服务器上这路流是否真的在推/在拉。 */
  online: boolean;
  /** 拉流代理独有：ZLM 上代理对象还在不在。推流接入没有这个概念。 */
  present?: boolean;
  /** 平台自己播放用的地址，不带推流密钥。 */
  playbackUrls: Record<string, string | null>;
}

/**
 * 分屏去重键。
 *
 * ⛔ 必须带 nodeId：不同节点上完全可能有同名 `app/stream`，
 *    只按 `app/stream` 去重会把两路不同的流误判成「已在屏」。
 */
export function ingressStreamKey(source: Pick<IngressStreamSource, "nodeId" | "app" | "stream">): string {
  return `${source.nodeId}:${source.app}:${source.stream}`;
}

export function pullProxyToSource(item: PullProxyItem): IngressStreamSource {
  return {
    kind: "pull",
    id: item.id,
    name: item.name || "",
    app: item.app,
    stream: item.stream,
    nodeId: item.nodeId,
    nodeName: item.nodeName,
    enableAudio: item.enableAudio,
    enabled: item.enabled,
    online: item.online,
    present: item.present,
    playbackUrls: item.playbackUrls || {}
  };
}

export function pushIngestToSource(item: ZLMPushIngest): IngressStreamSource {
  return {
    kind: "push",
    id: item.id,
    name: item.name || "",
    app: item.app,
    stream: item.stream,
    nodeId: item.nodeId,
    nodeName: item.nodeName,
    enableAudio: item.enableAudio,
    enabled: item.enabled,
    online: item.online,
    playbackUrls: item.playbackUrls || {}
  };
}

export interface IngressStreamFilter {
  keyword: string;
  kind: "" | IngressStreamKind;
  status: "" | "online" | "offline";
}

export function filterIngressSources(rows: readonly IngressStreamSource[], filter: IngressStreamFilter): IngressStreamSource[] {
  const keyword = filter.keyword.trim().toLowerCase();
  return rows.filter(row => {
    if (filter.kind && row.kind !== filter.kind) return false;
    if (filter.status === "online" && !row.online) return false;
    if (filter.status === "offline" && row.online) return false;
    if (!keyword) return true;
    return [row.name, row.app, row.stream, row.nodeName].filter(Boolean).some(value => value.toLowerCase().includes(keyword));
  });
}

/**
 * 在线的排前面，其余按名称排。
 *
 * 这个列表是「点一下就要出画面」的取流入口，离线的排在最上面只会让人白点。
 */
export function sortIngressSources(rows: readonly IngressStreamSource[]): IngressStreamSource[] {
  return [...rows].sort((left, right) => {
    if (left.online !== right.online) return left.online ? -1 : 1;
    return (left.name || left.stream).localeCompare(right.name || right.stream, "zh-Hans-CN");
  });
}
