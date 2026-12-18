<script setup>
import { duration, reminderLabels } from "./verification.js";

defineProps({ kind: { type: String, required: true }, disabled: Boolean });
const seconds = defineModel({ type: [Number, String], required: true });
</script>

<template>
  <section class="reminder-duration">
    <label>{{ reminderLabels[kind] }}保留时长（秒）
      <input type="number" min="0" max="86400" step="1" required v-model.number="seconds" :disabled="disabled" />
    </label>
    <div class="choices" role="group" :aria-label="reminderLabels[kind] + '常用时长'">
      <button v-for="value in [0, 10, 30, 60, 300, 600]" :key="value" type="button" :disabled="disabled"
        :aria-pressed="seconds === value" @click="seconds = value">{{ duration(value) }}</button>
    </div>
  </section>
</template>

<style scoped>
.reminder-duration { clear: both; }
.reminder-duration .choices { display: grid; grid-template-columns: repeat(3, minmax(0, 1fr)); }
</style>
