import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";
import {
  buildProxyCreateRequest,
  ingressCapabilityFromError,
  proxyAddressText,
  proxyCapabilityPresentation,
  proxyDeleteDecision
} from "./proxyManagementState";

const base = {
  schema: "rtsp",
  vhost: "__defaultVhost__",
  app: "live",
  stream: "camera-1",
  url: "rtsp://user:secret@example.test/live?token=hidden",
  retryCount: "",
  rtpType: "",
  timeoutSec: ""
};

describe("proxy management state", () => {
  it("keeps clear optional numbers omitted and rejects malformed strings without clamping", () => {
    const valid = buildProxyCreateRequest("pull", base);
    expect(valid.errors).toEqual({});
    expect(valid.request).toEqual({
      media: { schema: "rtsp", vhost: "__defaultVhost__", app: "live", stream: "camera-1" },
      sourceUrl: base.url
    });

    const invalid = buildProxyCreateRequest("pull", {
      ...base,
      retryCount: "11",
      rtpType: "1.5",
      timeoutSec: "0.05"
    });
    expect(invalid.request).toBeUndefined();
    expect(invalid.errors).toMatchObject({
      retryCount: expect.any(String),
      rtpType: expect.any(String),
      timeoutSec: expect.any(String)
    });
  });

  it("only enables mutations for supported capabilities", () => {
    expect(proxyCapabilityPresentation("supported").actionable).toBe(true);
    expect(proxyCapabilityPresentation("unsupported")).toMatchObject({ actionable: false, label: "节点不支持" });
    expect(proxyCapabilityPresentation("unknown")).toMatchObject({ actionable: false, label: "能力未探测" });
  });

  it("keeps explicit unsupported responses distinct from failed probes", () => {
    expect(ingressCapabilityFromError({ response: { status: 422 } })).toBe("unsupported");
    expect(ingressCapabilityFromError({ response: { status: 503 } })).toBe("unknown");
    expect(ingressCapabilityFromError(new Error("network"))).toBe("unknown");
  });

  it("uses only the backend redacted display and fails closed on ownership", () => {
    const summary = {
      scheme: "rtsp",
      host: "example.test",
      fingerprint: "sha256",
      hasUserInfo: true,
      hasSensitiveQuery: true,
      display: "rtsp://example.test"
    };
    expect(proxyAddressText(summary)).toBe("rtsp://example.test");
    expect(proxyDeleteDecision({ status: "managed", present: true, presenceKnown: true })).toMatchObject({ allowed: true });
    expect(proxyDeleteDecision({ status: "owned", present: true, presenceKnown: true })).toMatchObject({ allowed: false });
    expect(proxyDeleteDecision({ status: "unknown", present: true, presenceKnown: false })).toMatchObject({ allowed: false });
  });

  it("derives the push schema from the target address instead of asking for it twice", () => {
    const result = buildProxyCreateRequest("push", { ...base, schema: "rtsp", url: "rtmp://media.example/live/out" });
    expect(result.errors).toEqual({});
    expect(result.request).toMatchObject({
      media: { schema: "rtmp", app: "live", stream: "camera-1" },
      targetUrl: "rtmp://media.example/live/out"
    });
  });

  it("only sends rtpType when the push target is RTSP", () => {
    const rtmp = buildProxyCreateRequest("push", { ...base, url: "rtmp://media.example/live/out", rtpType: "1" });
    expect(rtmp.request).not.toHaveProperty("rtpType");

    const rtsp = buildProxyCreateRequest("push", { ...base, url: "rtsp://media.example/live/out", rtpType: "1" });
    expect(rtsp.request).toMatchObject({ rtpType: 1 });
  });

  it("does not report a hidden schema error when the push target is malformed", () => {
    const result = buildProxyCreateRequest("push", { ...base, url: "media.example/live" });
    expect(result.request).toBeUndefined();
    expect(Object.keys(result.errors)).toEqual(["url"]);
  });

  it("uses one page with pull/push tabs, typed polling, preflight and result refresh", () => {
    const source = readFileSync(resolve(process.cwd(), "src/views/gb28181/zlm/ProxyManagement.vue"), "utf8");
    const panel = readFileSync(resolve(process.cwd(), "src/views/gb28181/zlm/workbench/ingress/ProxyPanel.vue"), "utf8");
    expect(source).toContain("LegacyIngressShell");
    expect(source).toContain("ProxyPanel");
    expect(panel).toContain('key=\"pull\"');
    expect(panel).toContain('key=\"push\"');
    expect(panel).toContain("useZLMRuntimePolling");
    expect(panel).toContain("preflightDeleteZLMPullProxy");
    expect(panel).toContain("preflightDeleteZLMPushProxy");
    expect(panel).toContain("refresh");
    expect(panel).not.toContain("index/api");
    expect(panel).not.toContain("http.request");
  });
});
