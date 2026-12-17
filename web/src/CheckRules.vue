<script setup>
import { profileMode } from "./check-modes.js";

const props = defineProps({
  rules: { type: Array, required: true },
  settings: { type: Object, required: true },
  screening: { type: Object, required: true },
  disabled: Boolean,
});

function addRule() {
  props.rules.push({ id: "", kind: "keyword", pattern: "", scope: "message", mode: "review", action: "" });
}

function changeScope(rule, scope) {
  rule.scope = scope;
  if (scope !== "message" && rule.action === "delete") rule.action = "";
}

function effect(rule) {
  if (rule.disabled) return "已停用";
  const places = [];
  const { settings, screening } = props;
  if (rule.scope !== "message" && rule.action === "delete") return "旧动作不适用于资料，请重新选择处理方式。";
  const applies = mode => mode !== "off" && (rule.mode !== "review" || mode === "jev");
  const speech = settings.speech_checks;
  const mode = rule.scope === "message" ? speech.message_mode || "jev" : profileMode(speech, rule.scope);
  if (settings.message_check_enabled && applies(mode)) places.push("发言");
  if (rule.scope !== "message") {
    if (screening.enabled && applies(profileMode(screening, rule.scope))) places.push("申请审核");
    if (applies(profileMode(settings, rule.scope, true))) places.push("进群");
  }
  if (places.length) return "生效位置 · " + places.join("、");
  return rule.mode === "review" ? "当前没有流程对该项启用 JEV 复核。" : "对应检查均已关闭，开启后才生效。";
}

function removeRule(rule) {
  const index = props.rules.indexOf(rule);
  if (index >= 0) props.rules.splice(index, 1);
}

function choose(rule, value) {
  rule.mode = value === "review" ? "review" : "direct";
  rule.action = value === "review" ? "" : value;
}
</script>

<template>
  <div class="check-rules">
    <div class="rules-heading">
      <strong>共 {{ rules.length }} 条</strong>
      <button v-if="!disabled" type="button" :disabled="rules.length >= 200" @click="addRule">新增规则</button>
    </div>
    <small>每条规则选择一个范围。按顺序采用首条直接命中的规则，仅「直接＋JEV」在未直接命中时复核。群内违规优先执行对应的处罚设置。</small>
    <div v-for="(rule, index) in rules" :key="rule.id || `draft-${index}`" class="rule-item">
      <div class="rules-heading">
        <label><input type="checkbox" :checked="!rule.disabled" :disabled="disabled" @change="rule.disabled = !$event.target.checked" /> 启用规则 {{ index + 1 }}</label>
        <button v-if="!disabled" type="button" @click="removeRule(rule)">移除</button>
      </div>
      <label>匹配类型
        <select v-model="rule.kind" :disabled="disabled">
          <option value="keyword">关键词</option>
          <option value="domain">域名</option>
        </select>
      </label>
      <label>匹配内容<input v-model="rule.pattern" type="text" maxlength="128" required :disabled="disabled" /></label>
      <label>应用于
        <select :value="rule.scope" :disabled="disabled" @change="changeScope(rule, $event.target.value)">
          <option value="message">消息</option>
          <option value="nickname">昵称</option>
          <option value="bio">个人简介</option>
        </select>
      </label>
      <label>命中后
        <select :value="rule.mode === 'review' ? 'review' : rule.action" :disabled="disabled" required @change="choose(rule, $event.target.value)">
          <option disabled value="">请重新选择处理方式</option>
          <option v-if="rule.scope !== 'message' && rule.action === 'delete'" disabled value="delete">旧动作，修改时请重新选择</option>
          <option value="review">JEV 复核</option>
          <option value="allow">明确放行</option>
          <option v-if="rule.scope === 'message'" value="delete">违规 · 删除消息</option>
          <option value="mute">违规 · 禁言</option>
          <option value="kick">违规 · 踢出</option>
        </select>
      </label>
      <small>{{ effect(rule) }}</small>
    </div>
  </div>
</template>

<style scoped>
.check-rules, .rule-item { display: grid; gap: 8px; min-width: 0; }
.check-rules { margin: 12px 0; }
.rules-heading { display: flex; gap: 8px; justify-content: space-between; align-items: center; }
.rules-heading button { color: #18594d; border: 1px solid #bbd3ce; background: white; border-radius: 7px; padding: 7px 12px; }
.rule-item { padding: 12px; background: #f7fafb; border: 1px solid #d6e2e9; border-radius: 8px; }
.rule-item > label { display: grid; gap: 4px; font-size: 13px; }
.rule-item select, .rule-item input[type=text] { width: 100%; min-width: 0; min-height: 40px; padding: 6px 10px; border-radius: 7px; border: 1px solid #b2c2cd; background: white; }
small { color: #4b6076; }
</style>
