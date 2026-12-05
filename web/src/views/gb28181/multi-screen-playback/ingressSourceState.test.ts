import { describe, expect, it } from "vitest";

import {
  filterIngressSources,
  ingressStreamKey,
  pullProxyToSource,
  pushIngestToSource,
  sortIngressSources,
  type IngressStreamSource
} from "./ingressSourceState";

function pull(overrides: Partial<IngressStreamSource> = {}): IngressStreamSource {
  return {
    kind: "pull",
    id: 1,
    name: "大门",
    app: "pull",
    stream: "gate",
    nodeId: 7,
    nodeName: "zlm-220",
    enableAudio: true,
    enabled: true,
    online: true,
    present: true,
    playbackUrls: { wsFlv: "ws://zlm/pull/gate.live.flv" },
    ...overrides
  };
}

function push(overrides: Partial<IngressStreamSource> = {}): IngressStreamSource {
  return {
    kind: "push",
    id: 2,
    name: "OBS",
    app: "live",
    stream: "obs",
    nodeId: 8,
    nodeName: "zlm-b",
    enableAudio: false,
    enabled: true,
    online: true,
    playbackUrls: { wsFlv: "ws://zlm/live/obs.live.flv" },
    ...overrides
  };
}

describe("ingress source state", () => {
  it("keys a stream by node, app and stream so same-name streams on different nodes stay distinct", () => {
    expect(ingressStreamKey(pull())).toBe("7:pull:gate");
    // 同一对 app/stream 在另一个节点上是另一路流
    expect(ingressStreamKey(pull({ nodeId: 9 }))).not.toBe(ingressStreamKey(pull()));
  });

  it("maps both list payloads into one shape and keeps the runtime flags", () => {
    const pullSource = pullProxyToSource({
      id: 11,
      name: "",
      nodeId: 7,
      nodeName: "zlm-220",
      app: "pull",
      stream: "gate",
      sourceUrl: "rtsp://cam/******",
      timeoutSec: 10,
      rtpType: 0,
      noneReader: "keep",
      retryCount: 0,
      enableAudio: true,
      enableMp4: false,
      enabled: true,
      ownerDeptId: 7,
      ownerDeptName: "安保部",
      createdBy: 1,
      createdAt: 0,
      present: true,
      online: false,
      status: 1,
      liveSecs: 0,
      readerCount: 0,
      bytesSpeed: 0,
      rePullCount: 0,
      playbackUrls: { wsFlv: "ws://zlm/pull/gate.live.flv" }
    });
    expect(pullSource).toMatchObject({ kind: "pull", id: 11, name: "", online: false, present: true });
    expect(pullSource.playbackUrls).toEqual({ wsFlv: "ws://zlm/pull/gate.live.flv" });

    const pushSource = pushIngestToSource({
      id: 21,
      nodeId: 8,
      nodeName: "zlm-b",
      app: "live",
      stream: "obs",
      name: "OBS",
      secret: "x",
      enabled: true,
      enableAudio: false,
      recordEnabled: false,
      ownerDeptId: 7,
      ownerDeptName: "安保部",
      createdBy: 1,
      createdAt: 0,
      rtmpUrl: "",
      rtspUrl: "",
      portsProbed: true,
      online: true,
      readerCount: 0,
      bytesSpeed: 0,
      liveSecs: 3,
      playbackUrls: { wsFlv: "ws://zlm/live/obs.live.flv" }
    });
    // 推流接入没有「代理对象」概念，present 必须留空，否则会被当成拉流代理判「没在跑」
    expect(pushSource).toMatchObject({ kind: "push", id: 21, online: true });
    expect(pushSource.present).toBeUndefined();
  });

  it("filters by kind, online state and a keyword across name, id and node", () => {
    const rows = [pull(), pull({ id: 3, name: "仓库", stream: "warehouse", online: false }), push()];

    expect(filterIngressSources(rows, { keyword: "", kind: "", status: "" })).toHaveLength(3);
    expect(filterIngressSources(rows, { keyword: "", kind: "push", status: "" })).toEqual([push()]);
    expect(filterIngressSources(rows, { keyword: "", kind: "", status: "offline" })).toEqual([rows[1]]);
    expect(filterIngressSources(rows, { keyword: "仓库", kind: "", status: "" })).toEqual([rows[1]]);
    expect(filterIngressSources(rows, { keyword: "zlm-b", kind: "", status: "" })).toEqual([push()]);
    expect(filterIngressSources(rows, { keyword: "gate", kind: "", status: "" })).toEqual([rows[0]]);
  });

  it("puts online streams first so the list does not open on rows that cannot play", () => {
    const rows = [pull({ id: 3, name: "乙", online: false }), push({ name: "甲", online: true })];
    expect(sortIngressSources(rows).map(row => row.name)).toEqual(["甲", "乙"]);
    // 不改入参
    expect(rows.map(row => row.name)).toEqual(["乙", "甲"]);
  });
});
