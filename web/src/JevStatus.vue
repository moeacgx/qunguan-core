<script setup>
import { computed } from "vue";
const props = defineProps({
  status: { type: Object, required: true },
  model: { type: String, default: "" },
  enabled: Boolean,
  stateLabel: { type: String, default: "本群状态" },
});
const selected = computed(() => props.model.trim() || props.status.default_model);
</script>

<template>
  <div class="jev-status">
    <strong>JEV 大模型 · {{ enabled ? '开启' : '关闭' }}</strong>
    <span>{{ selected }}（{{ model.trim() ? '本群指定' : '系统默认' }}）· 单次 {{ status.timeout_ms }} 毫秒</span>
    <span v-if="selected === status.model">{{ stateLabel }} · {{ status.last }}</span>
    <span v-else>待保存，当前模型为 {{ status.model }} · {{ status.last }}</span>
    <span><slot>模型不可用时跳过该项处罚。</slot></span>
  </div>
</template>

<style scoped>
.jev-status { display: grid; gap: 3px; margin: 8px 0 12px; padding: 10px 12px; background: #f3f8f8; border-left: 3px solid #397d78; border-radius: 4px; font-size: 13px; line-height: 1.55; color: #40576b; overflow-wrap: anywhere; }
.jev-status strong { color: #18594d; }
</style>
