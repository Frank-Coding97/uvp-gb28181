import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";

const root = resolve(process.cwd(), "src/views/gb28181/zlm/workbench/ingress");

describe("ingress panels", () => {
  it.each([
    ["ProxyPanel.vue", ["listZLMPullProxies", "listZLMPushProxies", "createZLMPullProxy", "createZLMPushProxy"]],
    ["FFmpegPanel.vue", ["listZLMFFmpegSources", "createZLMFFmpegSource"]],
    ["RTPPanel.vue", ["listZLMRTPServers", "createZLMRTPServer"]]
  ])("%s is node-scoped and uses the backend API", (file, apiNames) => {
    const source = readFileSync(resolve(root, file), "utf8");

    expect(source, file).toContain("useZLMRuntimePolling");
    expect(source, file).toContain("active");
    expect(source, file).toContain("scope");
    expect(source, file).toContain("nodeId");
    for (const apiName of apiNames) expect(source, file).toContain(apiName);
    expect(source, file).not.toContain("index/api");
  });

  it("does not issue a list request for the all-node scope", () => {
    const files = ["ProxyPanel.vue", "FFmpegPanel.vue", "RTPPanel.vue"];
    for (const file of files) {
      const source = readFileSync(resolve(root, file), "utf8");
      expect(source, file).toContain('scope === "all"');
      expect(source, file).toContain('scope !== "all"');
    }
  });

  it("starts every ingress panel with actions instead of a redundant title block", () => {
    // 推流代理已改成「筛选栏 + 直接表格」：操作区挂在 s-layout-search 的 #extra 里，
    // 不再有独立的 .panel-toolbar（2026-12-05）。
    const proxy = readFileSync(resolve(root, "ProxyPanel.vue"), "utf8");
    expect(proxy).not.toMatch(/<header class="panel-toolbar">\s*<div><h2>/);
    expect(proxy).toContain("<s-layout-search");
    expect(proxy).toContain("<template #extra>");
    // 筛选栏在表格之前，表格不再包在卡片里
    expect(proxy.indexOf("<s-layout-search")).toBeLessThan(proxy.indexOf("uvp-data-table"));

    for (const file of ["FFmpegPanel.vue", "RTPPanel.vue"]) {
      const source = readFileSync(resolve(root, file), "utf8");
      expect(source, file).not.toMatch(/<header class="panel-toolbar">\s*<div><h2>/);
      expect(source, file).toMatch(/\.panel-toolbar\s*\{[^}]*justify-content:\s*flex-end;/s);
    }
  });

  it("keeps capability checks functional without persistent support banners", () => {
    for (const file of ["ProxyPanel.vue", "FFmpegPanel.vue", "RTPPanel.vue"]) {
      const source = readFileSync(resolve(root, file), "utf8");
      expect(source, file).not.toContain('class="capability-banner"');
      expect(source, file).toContain("capability");
    }
  });

  it("uses the system list button and a card-free pagination bar", () => {
    for (const file of ["ProxyPanel.vue", "FFmpegPanel.vue", "RTPPanel.vue"]) {
      const source = readFileSync(resolve(root, file), "utf8");
      expect(source, file).toContain("uvp-page-action-btn uvp-refresh-btn");
      expect(source, file).toContain('class="uvp-page-action-btn uvp-create-btn"');
      // 分页器挂在卡片外的独立分页条上，不再由表格自带（否则会被卡片边框框住）
      expect(source, file).toContain(':pagination="false"');
      expect(source, file).not.toContain("tablePagination");
      expect(source, file).toContain('class="ingress-pagination uvp-pagination-bar"');
      expect(source, file).toContain("<a-pagination");
      expect(source, file).toContain("show-total");
      expect(source, file).toContain("show-page-size");
      expect(source, file).toContain("show-jumper");
      expect(source, file).toContain(':page-size-options="[10, 20, 50, 100]"');
    }
    // 推流代理直接是表格，不再套一层卡片容器
    const proxy = readFileSync(resolve(root, "ProxyPanel.vue"), "utf8");
    expect(proxy).not.toContain('class="data-panel"');

    // FFmpeg / RTP 仍保留卡片：分页条必须在卡片之外
    for (const file of ["FFmpegPanel.vue", "RTPPanel.vue"]) {
      const source = readFileSync(resolve(root, file), "utf8");
      const panelStart = source.indexOf('class="data-panel"');
      const panelEnd = source.indexOf("</section>", panelStart);
      expect(source.indexOf('class="ingress-pagination'), file).toBeGreaterThan(panelEnd);
    }
  });
});
