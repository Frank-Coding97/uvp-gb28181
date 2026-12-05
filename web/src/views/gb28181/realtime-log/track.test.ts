import { describe, expect, it } from "vitest";
import type { RealtimeBusinessLogEvent } from "@/api/realtime-business-log";
import { describeTracking, matchesTracking, pickTrackingTarget, trackingFilter } from "./track";

function event(partial: Partial<RealtimeBusinessLogEvent>): RealtimeBusinessLogEvent {
  return {
    schemaVersion: "1",
    eventId: "e",
    instanceId: "i",
    sequence: 1,
    occurredAt: "2026-12-04T11:37:22.949+08:00",
    observedAt: "2026-12-04T11:37:22.949+08:00",
    level: "error",
    module: "app",
    event: "gb28181.play.failed",
    message: "点播失败",
    ...partial
  };
}

describe("realtime log tracking", () => {
  it("picks the narrowest correlation field first", () => {
    expect(pickTrackingTarget(event({ requestId: "req-a", callId: "call-a" }))).toEqual({
      key: "requestId",
      value: "req-a",
      label: "请求"
    });
    expect(pickTrackingTarget(event({ callId: "call-a", deviceId: "34020000001320000077" }))).toEqual({
      key: "callId",
      value: "call-a",
      label: "SIP 会话"
    });
  });

  it("falls back to the device when nothing narrower exists", () => {
    // 设备侧上报的日志没有 request_id / call_id，只能按设备串。
    expect(pickTrackingTarget(event({ deviceId: "34020000001320000077" }))?.key).toBe("deviceId");
  });

  it("offers no entry when the row carries no correlation field", () => {
    expect(pickTrackingTarget(event({}))).toBeNull();
    // 空串不算有值，否则会追到一个永远匹配不上的空目标。
    expect(pickTrackingTarget(event({ requestId: "   " }))).toBeNull();
  });

  it("filters the page to the tracked value only", () => {
    const target = pickTrackingTarget(event({ requestId: "req-a" }));
    expect(matchesTracking(event({ requestId: "req-a", event: "http.access" }), target)).toBe(true);
    expect(matchesTracking(event({ requestId: "req-b" }), target)).toBe(false);
    // 退出追踪必须全放行。
    expect(matchesTracking(event({ requestId: "req-b" }), null)).toBe(true);
  });

  it("pushes the same field to the server so the ring buffer does not drop it", () => {
    const target = pickTrackingTarget(event({ callId: "call-a" }));
    expect(trackingFilter(target)).toEqual({ callId: "call-a" });
    expect(trackingFilter(null)).toEqual({});
    expect(describeTracking(target)).toBe("SIP 会话 call-a");
    expect(describeTracking(null)).toBe("");
  });
});
