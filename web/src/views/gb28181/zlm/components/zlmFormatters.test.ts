import { describe, expect, it } from "vitest";

import {
  formatZLMByteRate,
  formatZLMBytes,
  formatZLMDuration,
  formatZLMProtocol,
  zlmErrorPresentation,
  zlmFreshnessPresentation
} from "./zlmFormatters";

describe("ZLM shared formatters", () => {
  it("formats byte, rate, duration and protocol values consistently", () => {
    expect(formatZLMBytes(0)).toBe("0 B");
    expect(formatZLMBytes(1536)).toBe("1.5 KB");
    expect(formatZLMByteRate(1_048_576)).toBe("1 MB/s");
    expect(formatZLMDuration(3661)).toBe("1小时 1分 1秒");
    expect(formatZLMProtocol("http-flv")).toBe("HTTP-FLV");
    expect(formatZLMProtocol("webrtc")).toBe("WebRTC");
  });

  it("returns explicit freshness text in addition to a visual tone", () => {
    const now = Date.parse("2026-08-30T00:00:30Z");
    expect(zlmFreshnessPresentation("2026-08-30T00:00:25Z", now)).toMatchObject({ label: "实时", tone: "success" });
    expect(zlmFreshnessPresentation("2026-08-30T00:00:00Z", now)).toMatchObject({ label: "延迟 30 秒", tone: "warning" });
    expect(zlmFreshnessPresentation(null, now)).toMatchObject({ label: "暂无采样", tone: "neutral" });
  });

  it("maps status/code without exposing raw backend error text", () => {
    expect(zlmErrorPresentation({ response: { status: 503, data: { message: "secret=http://internal" } } })).toMatchObject({
      label: "媒体节点暂不可用",
      retryable: true
    });
    expect(zlmErrorPresentation({ response: { status: 409 } })).toMatchObject({ label: "目标状态已变化，请重新确认" });
    expect(zlmErrorPresentation(new Error("apiSecret=hidden"))).toMatchObject({ label: "请求失败，请稍后重试" });
  });

  it("shows a safe receive configuration reason for rejected node updates", () => {
    const detail =
      "单端口监听未启用或端口不一致：节点配置端口为 20000，填写端口为 10000。请核对端口；修改节点服务配置后需重启媒体节点再保存";
    expect(zlmErrorPresentation({ response: { status: 400, data: { message: detail } } })).toMatchObject({
      label: detail,
      retryable: false
    });
    expect(
      zlmErrorPresentation({
        response: {
          status: 400,
          data: {
            message: "apiSecret=hidden",
            data: { reason: "rtp_listener_mismatch" }
          }
        }
      })
    ).toMatchObject({ label: "单端口监听未启用或端口不一致，请检查节点服务配置并重启媒体节点", retryable: false });
  });
});

describe("upstream rejection presentation", () => {
  it("shows the operator-facing reason the backend built for a refused pull", () => {
    const detail = "源设备拒绝认证，请检查用户名和密码（DESCRIBE:401 Unauthorized）";
    expect(
      zlmErrorPresentation({ response: { status: 422, data: { code: "upstream_rejected", message: detail } } })
    ).toMatchObject({ label: detail, retryable: false });
  });

  it("falls back to a fixed label when the message is not one of ours", () => {
    expect(
      zlmErrorPresentation({
        response: { status: 422, data: { code: "upstream_rejected", message: "secret=abc http://internal" } }
      })
    ).toMatchObject({ label: "源地址拉流失败，请检查地址与凭据", retryable: false });
  });

  it("keeps the unsupported-capability wording for a plain 422", () => {
    expect(zlmErrorPresentation({ response: { status: 422 } })).toMatchObject({
      label: "当前节点不支持此能力",
      retryable: false
    });
  });
});
