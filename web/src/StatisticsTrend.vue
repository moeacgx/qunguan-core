<script setup>
import { onBeforeUnmount, onMounted, ref, watch } from "vue";

const props = defineProps({
  title: { type: String, required: true },
  unit: { type: String, required: true },
  days: { type: Array, required: true },
  values: { type: Array, required: true },
  bars: Boolean,
  signed: Boolean,
  live: Number,
});
const selected = defineModel({ type: Number, required: true });
const canvas = ref(null);
let resize;
const left = 46;
const right = 13;
const top = 17;
const bottom = 107;

function format(value) {
  if (value == null) return "未采集";
  const sign = props.signed && value > 0 ? "+" : "";
  return sign + value.toLocaleString("zh-CN");
}

function point(event) {
  const bounds = canvas.value.getBoundingClientRect();
  const fraction = (event.clientX - bounds.left - left) / (bounds.width - left - right);
  selected.value = Math.max(0, Math.min(props.days.length - 1, Math.floor(fraction * props.days.length)));
}
function start(event) {
  canvas.value.setPointerCapture(event.pointerId);
  point(event);
}
function move(event) {
  if (canvas.value.hasPointerCapture(event.pointerId)) point(event);
}

// 折线围绕实际人数缩放。柱形保留零基线，负数向下绘制。
function axis(numbers) {
  const min = Math.min(...numbers);
  const max = Math.max(...numbers);
  if (props.bars) {
    const edge = Math.max(1, Math.abs(min), Math.abs(max));
    return min < 0 ? [-edge, 0, edge] : [0, Math.ceil(edge / 2), 2 * Math.ceil(edge / 2)];
  }
  const padding = Math.max(1, Math.ceil((max - min) * .1));
  const low = Math.max(0, min - padding);
  const step = Math.ceil((max + padding - low) / 2);
  return [low, low + step, low + step * 2];
}

function draw() {
  const el = canvas.value;
  if (!el?.clientWidth) return;
  const width = el.clientWidth;
  const ratio = window.devicePixelRatio || 1;
  el.width = width * ratio;
  el.height = el.clientHeight * ratio;
  const ctx = el.getContext("2d");
  ctx.scale(ratio, ratio);
  const blue = "#187bea";
  const muted = "#61758d";
  function text(label, x, y, align = "center", color = muted, maxWidth = 60) {
    ctx.font = "11px system-ui, sans-serif";
    ctx.textAlign = align;
    ctx.fillStyle = color;
    ctx.fillText(label, x, y, maxWidth);
  }
  function line(x1, y1, x2, y2, color, weight = 1) {
    ctx.beginPath();
    ctx.moveTo(x1, y1);
    ctx.lineTo(x2, y2);
    ctx.strokeStyle = color;
    ctx.lineWidth = weight;
    ctx.stroke();
  }
  const singleDay = props.days.length === 1 && props.live != null;
  const values = singleDay ? [props.values[0], props.live] : props.values;
  const numbers = values.filter(value => value != null);
  const step = (width - left - right) / values.length;
  const x = i => left + (i + .5) * step;
  if (props.bars) {
    const labelWidth = values.length <= 7 ? Math.min(35, step - 1) : 35;
    props.days.forEach((day, i) => {
      if (values.length > 7 && i !== 0 && i !== values.length - 1 && i !== Math.floor(values.length / 2)) return;
      const center = Math.min(x(i), width - 18);
      text(day.date.slice(5).replace("-", "/"), center, 139, "center", i === selected.value ? blue : muted, labelWidth);
    });
  }
  if (!numbers.length) {
    text("本周期暂无可用数据", width / 2, 64, "center", muted, width);
    return;
  }
  const ticks = axis(numbers);
  const y = v => bottom - (v - ticks[0]) * (bottom - top) / (ticks[2] - ticks[0]);
  for (const tick of ticks) {
    line(left, y(tick), width - right, y(tick), tick === 0 ? "#97b0c5" : "#e0e8f3");
    text(format(tick), left - 5, y(tick) + 4, "right", muted, left - 7);
  }
  if (values.length > 1 && !singleDay) {
    ctx.setLineDash([3, 3]);
    line(x(selected.value), top - 6, x(selected.value), bottom + 4, "#85b7ec");
    ctx.setLineDash([]);
  }
  const fill = ctx.createLinearGradient(0, top, 0, bottom);
  fill.addColorStop(0, "#258aff3d");
  fill.addColorStop(1, "#258aff03");
  values.forEach((value, i) => {
    if (props.bars || value == null || values[i - 1] == null) return;
    const prev = y(values[i - 1]);
    ctx.beginPath();
    ctx.moveTo(x(i - 1), bottom);
    ctx.lineTo(x(i - 1), prev);
    ctx.lineTo(x(i), y(value));
    ctx.lineTo(x(i), bottom);
    ctx.fillStyle = fill;
    ctx.fill();
    line(x(i - 1), prev, x(i), y(value), blue, 2.3);
  });
  values.forEach((value, i) => {
    const active = singleDay || i === selected.value;
    if (singleDay) {
      text(i ? "当前" : "首次采样", x(i), 125);
    }
    if (value == null) {
      if (active) text("—", x(i), 65);
      return;
    }
    if (props.bars) {
      const barWidth = Math.min(25, step * .62);
      const color = props.signed ? (value < 0 ? "#d74352" : "#098763") : blue;
      ctx.fillStyle = color;
      ctx.globalAlpha = active ? 1 : .65;
      ctx.fillRect(x(i) - barWidth / 2, y(0), barWidth, y(value) - y(0) || -1);
      ctx.globalAlpha = 1;
      if (active || values.length <= 7) {
        text(format(value), Math.min(x(i), width - 18), y(value) + (value < 0 ? 13 : -5), "center", color, Math.min(40, values.length > 7 ? 32 : step - 2));
      }
    } else {
      ctx.beginPath();
      ctx.arc(x(i), y(value), active ? 4.8 : 2.7, 0, Math.PI * 2);
      ctx.fillStyle = blue;
      ctx.fill();
      ctx.strokeStyle = "white";
      ctx.lineWidth = 1.3;
      ctx.stroke();
      if (active) text(format(value), Math.min(x(i), width - 23), y(value) - 9, "center", blue, 44);
    }
  });
}

onMounted(() => {
  resize = new ResizeObserver(draw);
  resize.observe(canvas.value);
  draw();
});
onBeforeUnmount(() => resize.disconnect());
watch([() => props.values, () => props.live, selected], draw, { flush: "post" });
</script>

<template>
  <div class="trend">
    <div class="heading">
      <b>{{ title }}</b>
      <small>{{ days[selected].date.slice(5) }} · {{ format(values[selected]) }}{{ values[selected] == null ? '' : ' ' + unit }}</small>
    </div>
    <canvas ref="canvas" :class="{ bars }" tabindex="0" role="slider" :aria-label="title + '，选择日期'"
      :aria-valuenow="selected + 1" :aria-valuemin="1" :aria-valuemax="days.length"
      :aria-valuetext="days[selected].date + ' ' + format(values[selected])"
      @pointerdown="start" @pointermove="move"
      @keydown.left.prevent="selected = Math.max(0, selected - 1)"
      @keydown.right.prevent="selected = Math.min(days.length - 1, selected + 1)" />
  </div>
</template>

<style scoped>
.heading { display: flex; align-items: center; justify-content: space-between; gap: 6px; margin-bottom: 4px; }
canvas { display: block; width: 100%; height: 130px; cursor: crosshair; touch-action: pan-y; user-select: none; }
canvas.bars { height: 146px; }
canvas:focus-visible { outline: 2px solid var(--blue); }
</style>
