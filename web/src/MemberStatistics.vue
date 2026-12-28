<script setup>
import { computed } from "vue";
import WorkspaceIcon from "./WorkspaceIcon.vue";

const props = defineProps({
  report: { type: Object, required: true },
  loading: Boolean,
});
defineEmits(["refresh"]);
const updatedAt = computed(() => props.report.current_at && new Date(props.report.current_at).toLocaleString("zh-CN", {
  timeZone: props.report.timezone, month: "numeric", day: "numeric", hour: "2-digit", minute: "2-digit", hour12: false,
}));
const metrics = computed(() => {
  const { days, current_count: current } = props.report;
  const start = days[0].member_count;
  const today = days.at(-1).member_count;
  const change = current != null && start != null ? current - start : null;
  return [
    { label: "今日增长", value: current != null && today != null ? current - today : null },
    { label: "周期增长", value: change },
    { label: "增长率", value: start && change != null ? change / start : null, percent: true },
  ];
});

function formatMetric({ value, percent }) {
  if (value == null) return "—";
  return value.toLocaleString("zh-CN", {
    style: percent ? "percent" : "decimal", signDisplay: "exceptZero",
    minimumFractionDigits: percent ? 1 : 0, maximumFractionDigits: percent ? 2 : 0,
  });
}
</script>

<template>
  <div class="member-summary">
    <div class="member-header">
      <div aria-live="polite">
        当前群人数
        <strong>{{ report.current_count?.toLocaleString("zh-CN") ?? "—" }}</strong>
      </div>
      <button type="button" :disabled="loading" @click="$emit('refresh')">
        <WorkspaceIcon name="refresh" />{{ loading ? "更新中…" : "刷新人数" }}
      </button>
    </div>
    <small v-if="updatedAt">{{ updatedAt }} 更新 · 北京时间</small>
    <small v-else>暂时无法获取实时人数，可点击刷新重试。</small>
    <div class="member-metrics">
      <div v-for="item in metrics" :key="item.label">
        <small>{{ item.label }}</small>
        <b :class="{ increase: item.value > 0, decrease: item.value < 0 }">{{ formatMetric(item) }}</b>
      </div>
    </div>
    <small v-if="report.current_count != null && metrics[1].value == null" class="sample-hint">缺少周期首日的人数采样，暂无法计算周期增长。</small>
  </div>
</template>

<style scoped>
.member-summary { padding: 14px; border-radius: 13px; background: linear-gradient(110deg, var(--tint), #f4f9ff); }
.member-header { display: flex; justify-content: space-between; align-items: center; gap: 6px; }
.member-header strong { display: block; font-size: 32px; line-height: 1.3; letter-spacing: -.6px; }
.member-header button { display: flex; gap: 6px; align-items: center; background: var(--paper); font-size: 13px; }
.member-header svg { width: 16px; height: 16px; }
.member-metrics { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); margin-top: 12px; border-top: 1px solid #d2e3f6; padding-top: 10px; }
.member-metrics div + div { padding-left: 10px; border-left: 1px solid #d2e3f6; }
.member-metrics b { font-size: clamp(14px, 4.5vw, 18px); overflow-wrap: anywhere; }
.increase { color: #087753; }
.decrease { color: #bc3846; }
.sample-hint { margin-top: 8px; }
</style>
