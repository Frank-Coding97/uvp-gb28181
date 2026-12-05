import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";

const root = resolve(process.cwd(), "src/views/gb28181/zlm/workbench/ingress");

// FFmpeg 源与 RTP 服务已下线（模板从未登记、交付包的 ffmpeg 无 libx264、且两者都不落库），
// 接入管理只剩流转发这一个节点级面板；拉流/推流是跨节点汇总面板，另有各自的运行时测试。
describe("ingress panels", () => {
  it("ProxyPanel is node-scoped and uses the backend API", () => {
    const source = readFileSync(resolve(root, "ProxyPanel.vue"), "utf8");

    expect(source).toContain("useZLMRuntimePolling");
    expect(source).toContain("active");
    expect(source).toContain("scope");
    expect(source).toContain("nodeId");
    for (const apiName of ["listZLMPullProxies", "listZLMPushProxies", "createZLMPullProxy", "createZLMPushProxy"]) {
      expect(source).toContain(apiName);
    }
    expect(source).not.toContain("index/api");
  });

  it("does not issue a list request for the all-node scope", () => {
    const source = readFileSync(resolve(root, "ProxyPanel.vue"), "utf8");
    expect(source).toContain('scope === "all"');
    expect(source).toContain('scope !== "all"');
  });

  it("starts with actions instead of a redundant title block", () => {
    // 推流代理已改成「筛选栏 + 直接表格」：操作区挂在 s-layout-search 的 #extra 里，
    // 不再有独立的 .panel-toolbar（2026-12-05）。
    const proxy = readFileSync(resolve(root, "ProxyPanel.vue"), "utf8");
    expect(proxy).not.toMatch(/<header class="panel-toolbar">\s*<div><h2>/);
    expect(proxy).toContain("<s-layout-search");
    expect(proxy).toContain("<template #extra>");
    // 筛选栏在表格之前，表格不再包在卡片里
    expect(proxy.indexOf("<s-layout-search")).toBeLessThan(proxy.indexOf("uvp-data-table"));
  });

  it("keeps capability checks functional without persistent support banners", () => {
    const source = readFileSync(resolve(root, "ProxyPanel.vue"), "utf8");
    expect(source).not.toContain('class="capability-banner"');
    expect(source).toContain("capability");
  });

  it("uses the system list button and a card-free pagination bar", () => {
    const source = readFileSync(resolve(root, "ProxyPanel.vue"), "utf8");
    expect(source).toContain("uvp-page-action-btn uvp-refresh-btn");
    expect(source).toContain('class="uvp-page-action-btn uvp-create-btn"');
    // 分页器挂在卡片外的独立分页条上，不再由表格自带（否则会被卡片边框框住）
    expect(source).toContain(':pagination="false"');
    expect(source).not.toContain("tablePagination");
    expect(source).toContain('class="ingress-pagination uvp-pagination-bar"');
    expect(source).toContain("<a-pagination");
    expect(source).toContain("show-total");
    expect(source).toContain("show-page-size");
    expect(source).toContain("show-jumper");
    expect(source).toContain(':page-size-options="[10, 20, 50, 100]"');
    // 推流代理直接是表格，不再套一层卡片容器
    expect(source).not.toContain('class="data-panel"');
  });
});
