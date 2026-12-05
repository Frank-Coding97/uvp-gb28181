import { mount } from "@vue/test-utils";
import { readFileSync } from "node:fs";
import { resolve } from "node:path";
import { describe, expect, it } from "vitest";
import MiniTrend from "./MiniTrend.vue";

const source = readFileSync(resolve(process.cwd(), "src/views/home/components/dashboard/MiniTrend.vue"), "utf8");

describe("MiniTrend", () => {
  it("renders a smooth line with a matching gradient area", () => {
    const wrapper = mount(MiniTrend, { props: { values: [1, 3, 2, 4], color: "#0faaa6" } });
    const line = wrapper.get("path.mini-trend__line");
    const area = wrapper.get("path.mini-trend__area");
    const gradientId = wrapper.get("linearGradient").attributes("id");

    expect(line.attributes("d")).toContain(" C ");
    expect(line.attributes("stroke")).toBe("#0faaa6");
    expect(area.attributes("d")).toContain("L 100 60 L 0 60 Z");
    expect(area.attributes("fill")).toBe(`url(#${gradientId})`);
    expect(wrapper.get("stop").attributes("stop-color")).toBe("#0faaa6");
  });

  it("keeps an empty real-data series on a flat baseline", () => {
    const wrapper = mount(MiniTrend, { props: { values: [], color: "#2563eb" } });
    expect(wrapper.get("path.mini-trend__line").attributes("d")).toContain("M 0 54");
  });

  it("fades the area out towards the baseline instead of a flat fill", () => {
    const wrapper = mount(MiniTrend, { props: { values: [1, 2], color: "#0faaa6" } });
    const opacities = wrapper.findAll("stop").map(stop => Number(stop.attributes("stop-opacity")));

    expect(opacities.length).toBeGreaterThanOrEqual(3);
    expect(opacities[0]).toBeGreaterThan(opacities[opacities.length - 1]);
    expect(opacities[opacities.length - 1]).toBeLessThan(0.05);
  });

  it("widens the chart to a share of the card and pins it to the bottom right", () => {
    expect(source).toMatch(/\.mini-trend\s*\{[^}]*width:\s*38%;[^}]*max-width:\s*98px;/s);
    expect(source).toMatch(/\.mini-trend\s*\{[^}]*right:\s*10px;[^}]*bottom:\s*8px;/s);
  });

  it("cross-fades between series so refreshed numbers do not jump", () => {
    expect(source).toContain('<Transition name="mini-trend-swap"');
    expect(source).toMatch(/\.mini-trend-swap-enter-active[^{]*\{[^}]*transition:/s);
    const wrapper = mount(MiniTrend, { props: { values: [1, 2], color: "#0faaa6" } });
    expect(wrapper.findAll("g.mini-trend__series")).toHaveLength(1);
  });
});
