<template>
  <div class="mini-trend">
    <svg class="mini-trend__svg" :viewBox="`0 0 100 ${VIEW_H}`" preserveAspectRatio="none" aria-hidden="true">
      <defs>
        <linearGradient :id="gradientId" x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" :stop-color="color" stop-opacity="0.34" />
          <stop offset="52%" :stop-color="color" stop-opacity="0.14" />
          <stop offset="100%" :stop-color="color" stop-opacity="0.02" />
        </linearGradient>
      </defs>
      <Transition name="mini-trend-swap" appear>
        <g :key="seriesKey" class="mini-trend__series">
          <path class="mini-trend__area" :d="areaPath" :fill="`url(#${gradientId})`" />
          <path class="mini-trend__line" :d="linePath" :stroke="color" />
        </g>
      </Transition>
    </svg>
  </div>
</template>

<script setup lang="ts">
import { computed, getCurrentInstance } from "vue";

// 视口高度按卡片实际显示高度取（1:1），避免 preserveAspectRatio="none" 纵向拉伸把曲线压尖。
const VIEW_H = 60;
const PAD_TOP = 8;
const PAD_BOTTOM = 6;

const props = withDefaults(defineProps<{ values: number[]; color?: string }>(), {
  color: "var(--uvp-brand)"
});
const gradientId = `mini-trend-${getCurrentInstance()?.uid ?? 0}`;

const points = computed(() => {
  const baseline = VIEW_H - PAD_BOTTOM;
  if (!props.values.length)
    return [
      { x: 0, y: baseline },
      { x: 100, y: baseline }
    ];
  const max = Math.max(...props.values, 1);
  const step = 100 / Math.max(props.values.length - 1, 1);
  const height = baseline - PAD_TOP;
  const values = props.values.map((value, index) => ({ x: index * step, y: baseline - (value / max) * height }));
  return values.length === 1
    ? [
        { x: 0, y: values[0].y },
        { x: 100, y: values[0].y }
      ]
    : values;
});

const linePath = computed(() =>
  points.value.reduce((path, point, index, values) => {
    if (!index) return `M ${point.x} ${point.y}`;
    const previous = values[index - 1];
    const middle = (previous.x + point.x) / 2;
    return `${path} C ${middle} ${previous.y}, ${middle} ${point.y}, ${point.x} ${point.y}`;
  }, "")
);
const areaPath = computed(() => `${linePath.value} L 100 ${VIEW_H} L 0 ${VIEW_H} Z`);

// 只有数值真的变化才重放淡入淡出，避免 5 秒轮询把卡片晃个不停。
const seriesKey = computed(() => props.values.join(","));
</script>

<style scoped>
.mini-trend {
  position: absolute;
  right: 10px;
  bottom: 8px;
  width: 38%;
  max-width: 98px;
  height: 56px;
  pointer-events: none;
}
.mini-trend__svg {
  display: block;
  width: 100%;
  height: 100%;
  overflow: visible;
}
.mini-trend__area,
.mini-trend__line {
  pointer-events: none;
}
.mini-trend__line {
  fill: none;
  stroke-width: 1.7;
  stroke-linecap: round;
  stroke-linejoin: round;
  vector-effect: non-scaling-stroke;
}

/* 数据切换：旧曲线淡出、新曲线淡入（两层同时在树上即可交叉溶解） */
.mini-trend-swap-enter-active,
.mini-trend-swap-leave-active {
  transition:
    opacity 0.42s ease,
    transform 0.42s cubic-bezier(0.22, 1, 0.36, 1);
}
.mini-trend-swap-enter-from {
  opacity: 0;
  transform: translateY(6px);
}
.mini-trend-swap-leave-to {
  opacity: 0;
}

@media (prefers-reduced-motion: reduce) {
  .mini-trend-swap-enter-active,
  .mini-trend-swap-leave-active {
    transition: opacity 0.01s linear;
  }
  .mini-trend-swap-enter-from {
    transform: none;
  }
}
</style>
