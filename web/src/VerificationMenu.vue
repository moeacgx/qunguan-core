<script setup>
import { computed } from "vue";
import WorkspaceIcon from "./WorkspaceIcon.vue";
import { duration, verificationSummary } from "./verification.js";

const props = defineProps({
  form: { type: Object, required: true },
  screening: { type: Object, required: true },
  penalty: { type: Object, required: true },
  supergroup: Boolean,
  problem: String,
});
const emit = defineEmits(["open"]);
const penaltyText = computed(() => {
  const action = props.penalty.action || props.form.verify_fail_action;
  if (action === "mute") return props.penalty.mute_minutes === 0 ? "永久禁言" : "禁言 " + props.penalty.mute_minutes + " 分钟";
  return { kick: "踢出", ban: "封禁", restrict: "保持禁言" }[action] || "踢出";
});
const afterJoin = computed(() => {
  const f = props.form;
  const profiles = [];
  if (f.nickname_enabled) profiles.push("昵称");
  if (f.bio_enabled) profiles.push("简介");
  const entries = [
    { key: "method", name: "验证方式与时限", value: verificationSummary(f), active: f.verify_enabled },
    { key: "profile", name: "进群资料检查", value: profiles.join("、") || "关闭", active: profiles.length > 0 },
  ];
  if (f.verify_enabled) {
    entries.push({ key: "penalty", name: "超时处罚", value: penaltyText.value });
    if (props.supergroup) {
      const pool = f.verify_type === "arcade" || f.revival_enabled ? f.revival_games.length + " 款 · " : "";
      entries.push({ key: "games", name: "小游戏与复活", value: pool + (f.revival_enabled ? "复活开启" : "复活关闭") });
    }
  }
  if (f.verify_enabled || (props.supergroup && props.screening.enabled)) {
    const seconds = f.verify_enabled ? f.cleanup.result : f.cleanup.approval;
    const name = f.verify_enabled ? "验证结果" : "审批结果";
    const status = f.verify_enabled && f.verify_result_disabled ? "已关闭" : seconds ? " " + duration(seconds) + "后删除" : "保留";
    entries.push({ key: "cleanup", name: "消息清理", value: name + status });
  }
  return entries;
});
</script>

<template>
  <fieldset v-if="supergroup" class="verify-menu">
    <legend>进群前</legend>
    <button type="button" @click="emit('open', 'request')">
      <span>入群申请审核</span>
      <span :class="{ active: screening.enabled }">{{ screening.enabled ? '开启' : '关闭' }}</span>
      <WorkspaceIcon name="arrow" />
    </button>
  </fieldset>
  <fieldset class="verify-menu">
    <legend>进群后</legend>
    <button v-for="item in afterJoin" :key="item.key" type="button" @click="emit('open', item.key)">
      <span>{{ item.name }}</span>
      <span :class="{ active: item.active }">{{ item.value }}</span>
      <WorkspaceIcon name="arrow" />
    </button>
    <p v-if="form.verify_enabled && form.verify_type === 'turnstile' && problem" role="status" class="error">{{ problem }}</p>
  </fieldset>
</template>

<style scoped>
.verify-menu legend { color: var(--sub); font-size: 13px; margin: 0; }
.verify-menu button { width: 100%; display: grid; align-items: center; grid-template-columns: auto minmax(0, 1fr) 14px; gap: 8px; text-align: left; background: var(--paper); color: inherit; min-height: 53px; padding: 12px 0; border-radius: 0; }
.verify-menu button + button { border-top: 1px solid var(--line); }
.verify-menu button span:nth-child(2) { font-size: 13px; font-weight: 400; text-align: right; overflow-wrap: anywhere; color: var(--sub); }
.verify-menu button span.active { color: #087538; }
.verify-menu button .ow-icon { width: 14px; height: 14px; color: #8293a7; }
</style>
