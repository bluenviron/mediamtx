<script setup lang="ts">
import { onMounted, onUnmounted, ref, watch } from "vue";
import { init, use, graphic, type ECharts } from "echarts/core";
import { LineChart } from "echarts/charts";
import { GridComponent, TooltipComponent } from "echarts/components";
import { SVGRenderer } from "echarts/renderers";
import { time, type Point } from "./data";
use([LineChart, GridComponent, TooltipComponent, SVGRenderer]);

const props = defineProps<{ history: Point[]; dark: boolean }>();
const span = ref(1);
const container = ref<HTMLDivElement>();
let chart: ECharts;
const observer = new ResizeObserver(() => chart?.resize());
function draw() {
  if (!chart || !props.history.length) return;
  const end = props.history.at(-1)!.time;
  const start = end - span.value * 60000;
  const points = props.history.filter((p) => p.time >= start);
  const ink = props.dark ? "#a0adc4" : "#707b90";
  const colors = ["#1682ff", props.dark ? "#ae8bff" : "#8d64f9"];
  chart.setOption({
    animation: false,
    grid: { left: 38, right: 22, top: 14, bottom: 30 },
    tooltip: {
      trigger: "axis",
      confine: true,
      backgroundColor: props.dark ? "#222c3d" : "#fff",
      borderWidth: 0,
      textStyle: { color: props.dark ? "#fff" : "#23314b", fontSize: 12 },
      axisPointer: { lineStyle: { color: ink, type: "dashed" } },
      valueFormatter: (value: number) => value.toFixed(3) + " Mbps",
    },
    xAxis: {
      type: "time",
      min: start,
      max: end,
      splitNumber: 5,
      minInterval: span.value * 10000,
      axisLabel: {
        formatter: time,
        margin: 12,
        color: ink,
        fontSize: 11,
        hideOverlap: true,
      },
      axisLine: { show: false },
      axisTick: { show: false },
    },
    yAxis: {
      type: "value",
      min: 0,
      splitNumber: 4,
      axisLabel: { color: ink, fontSize: 11 },
      splitLine: {
        lineStyle: {
          type: "dashed",
          color: props.dark ? "#354054" : "#e6ebf1",
        },
      },
    },
    series: (["in", "out"] as const).map((key, i) => ({
      name: i ? "出站" : "入站",
      type: "line",
      smooth: 0.28,
      showSymbol: points.length === 1,
      symbol: "circle",
      symbolSize: 6,
      data: points.map((p) => [p.time, p[key] / 1e6]),
      color: colors[i],
      lineStyle: { width: 2.6 },
      areaStyle: {
        color: new graphic.LinearGradient(0, 0, 0, 1, [
          { offset: 0, color: colors[i] + "45" },
          { offset: 1, color: colors[i] + "02" },
        ]),
      },
    })),
  });
}
onMounted(() => {
  chart = init(container.value, undefined, { renderer: "svg" });
  observer.observe(container.value!);
  draw();
});
onUnmounted(() => {
  observer.disconnect();
  chart?.dispose();
});
watch([() => props.history, span, () => props.dark], draw);
</script>
<template>
  <article class="panel trend">
    <header class="flex justify-between items-center">
      <h2>带宽趋势</h2>
      <div class="segments">
        <button
          v-for="n in [1, 5, 15]"
          :key="n"
          :aria-pressed="span === n"
          @click="span = n"
        >
          {{ n }} 分钟
        </button>
      </div>
    </header>
    <div class="legend flex items-center gap-4">
      <span><i class="blue"></i>入站</span
      ><span><i class="purple"></i>出站</span><span>Mbps</span>
    </div>
    <div
      class="graph"
      ref="container"
      aria-label="入站与出站带宽折线图"
      role="img"
    ></div>
  </article>
</template>
