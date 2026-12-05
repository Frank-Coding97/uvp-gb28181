import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";

const root = resolve(process.cwd(), "src/views/gb28181/zlm");

describe("ingress workbench composition", () => {
  it("uses the extracted ingress panels for every view", () => {
    const source = readFileSync(resolve(root, "workbench/IngressManagement.vue"), "utf8");

    expect(source).toContain("ProxyPanel");
    expect(source).toContain("PullProxyPanel");
    expect(source).toContain("PushIngestPanel");
    // FFmpeg 源与 RTP 服务已下线（模板从未登记、转码跑不通、也不落库），
    // 接入管理只保留拉流 / 推流 / 转发三条路径。
    expect(source).not.toContain("FFmpegPanel");
    expect(source).not.toContain("RTPPanel");
    expect(source).toContain(':active="active"');
    expect(source).toContain(':scope="workspace.scope.value"');
  });

  it("keeps the old page as a compatibility shell", () => {
    const source = readFileSync(resolve(root, "ProxyManagement.vue"), "utf8");
    expect(source).toContain("LegacyIngressShell");
    expect(source).toContain("Panel");
    expect(source).not.toContain("listZLMNodes");
    expect(source).not.toContain("useZLMRuntimePolling");
  });
});
