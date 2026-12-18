<script setup>
import { computed, ref, watch } from "vue";

const props = defineProps({
  draft: { type: Object, required: true },
  disabled: Boolean,
});

const units = [
  ["second", "秒", 1],
  ["minute", "分钟", 60],
  ["hour", "小时", 3600],
];
const unit = ref("second");
const multiplier = computed(() => units.find(([key]) => key === unit.value)?.[2] || 1);
const displayedWindow = computed({
  get: () => props.draft.window_seconds / multiplier.value,
  set: value => { props.draft.window_seconds = Number(value) * multiplier.value; },
});

function chooseBestUnit(seconds) {
  if (seconds % 3600 === 0) unit.value = "hour";
  else if (seconds % 60 === 0) unit.value = "minute";
  else unit.value = "second";
}

watch(() => props.draft.window_seconds, chooseBestUnit, { immediate: true });
</script>

<template>
  <section class="rate-limit">
    <div class="rate-head">
      <div>
        <strong>发言限速</strong>
        <p>按群和成员分别滚动计数，超限消息只走此处置。</p>
      </div>
      <label class="rate-switch"><input v-model="draft.enabled" type="checkbox" :disabled="disabled" /> 开启</label>
    </div>
    <div class="rate-grid">
      <label>时段
        <span class="rate-inline">
          <input v-model.number="displayedWindow" type="number" min="1" step="1" :disabled="disabled" />
          <select v-model="unit" :disabled="disabled"><option v-for="[key, label] in units" :key="key" :value="key">{{ label }}</option></select>
        </span>
      </label>
      <label>每人最多条数
        <input v-model.number="draft.max_messages" type="number" min="1" step="1" :disabled="disabled" />
      </label>
      <label>超限处理
        <select v-model="draft.action" :disabled="disabled">
          <option value="delete">仅删除</option>
          <option value="mute">删除＋禁言</option>
          <option value="ban">删除＋封禁，解封后可重进</option>
          <option value="kick">删除＋踢出，可再次加入</option>
        </select>
      </label>
      <label v-if="draft.action === 'mute'">禁言时长（分钟）
        <input v-model.number="draft.mute_minutes" type="number" min="1" max="40000" step="1" :disabled="disabled" />
      </label>
      <label class="rate-check"><span>发送超限提醒</span><input v-model="draft.notify" type="checkbox" :disabled="disabled" /></label>
      <label>提醒删除时间（秒，0 保留）
        <input v-model.number="draft.reminder_delete_sec" type="number" min="0" max="86400" step="1" :disabled="disabled || !draft.notify" />
      </label>
    </div>
    <p class="rate-note">只统计新消息，编辑、重复投递、管理员、机器人、系统事件、验证答案和管理命令不计入。超额消息不延长等待，JEV 不参与限速。</p>
  </section>
</template>

<style scoped>
.rate-limit { display: grid; gap: 10px; margin: 10px 0; padding: 12px; border: 1px solid #d6e2e9; border-radius: 8px; background: #f7fafb; }
.rate-head { display: flex; align-items: flex-start; justify-content: space-between; gap: 12px; }
.rate-head strong { display: block; font-size: 15px; }
.rate-head p, .rate-note { margin: 4px 0 0; color: #4b6076; font-size: 12px; line-height: 1.5; }
.rate-switch, .rate-check { display: flex; align-items: center; gap: 8px; white-space: nowrap; }
.rate-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(220px, 100%), 1fr)); gap: 10px; }
.rate-grid > label { display: grid; align-content: start; gap: 5px; font-size: 13px; font-weight: 600; }
.rate-grid input[type=number], .rate-grid select { box-sizing: border-box; width: 100%; min-width: 0; min-height: 40px; padding: 6px 9px; border: 1px solid #b2c2cd; border-radius: 7px; background: white; }
.rate-inline { display: grid; grid-template-columns: minmax(70px, 1fr) minmax(90px, .7fr); gap: 6px; }
.rate-grid .rate-check { display: flex; align-self: center; justify-content: space-between; min-height: 40px; }
.rate-check input, .rate-switch input { width: 19px; height: 19px; accent-color: #075d71; }
</style>
