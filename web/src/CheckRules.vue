<script setup>
import { profileMode } from "./check-modes.js";

const props = defineProps({
  rules: { type: Array, required: true },
  settings: { type: Object, required: true },
  screening: { type: Object, required: true },
  disabled: Boolean,
  aiAvailable: { type: Boolean, default: true },
});

const fields = { message: "消息", nickname: "昵称", bio: "个人简介" };
function addRule(kind) {
  props.rules.push({ id: "", kind, pattern: "", scope: "message", mode: kind === "prompt" ? "review" : "direct", action: "", own_action: true });
}
function selected(rule, scope) {
  return rule.scope === "all" || (rule.scope || "").split(",").includes(scope);
}
function toggleScope(rule, scope) {
  const next = Object.keys(fields).filter(key => selected(rule, key) !== (key === scope));
  rule.scope = scope === "all" || next.length === 3 ? "all" : next.join(",");
  if (rule.scope !== "message" && rule.action === "delete") rule.action = "";
}
function effect(rule) {
  if (rule.disabled) return "已停用";
  if (!rule.scope) return "请至少选择一个范围";
  const { settings, screening } = props;
  const speech = settings.speech_checks || {};
  const applies = mode => mode !== "off" && (rule.mode !== "review" || mode === "jev");
  return Object.keys(fields).filter(key => selected(rule, key)).map(key => {
    const places = [];
    const mode = key === "message" ? speech.message_mode || "jev" : profileMode(speech, key);
    if (settings.message_check_enabled && applies(mode)) places.push("发言");
    if (key !== "message") {
      if (screening.enabled && applies(profileMode(screening, key))) places.push("申请审核");
      if (applies(profileMode(settings, key, true))) places.push("进群");
    }
    return fields[key] + " · " + (places.join("、") || "未启用对应检查");
  }).join("　");
}

function removeRule(rule) {
  const index = props.rules.indexOf(rule);
  if (index >= 0) props.rules.splice(index, 1);
}

function choose(rule, value) {
  rule.own_action = value !== "review";
  rule.mode = value === "review" || rule.kind === "prompt" ? "review" : "direct";
  rule.action = value === "review" ? "" : value;
}
</script>

<template>
  <div class="check-rules">
    <div class="rules-heading">
      <strong>共 {{ rules.length }} 条</strong>
      <template v-if="!disabled">
        <button type="button" :disabled="rules.length >= 200" @click="addRule('keyword')">＋ 关键词</button>
        <button type="button" :disabled="rules.length >= 200" @click="addRule('domain')">＋ 域名</button>
        <button v-if="aiAvailable" type="button" :disabled="rules.length >= 200" @click="addRule('prompt')">＋ AI 提示词</button>
      </template>
    </div>
    <small>每条规则可选择多个范围，优先处理明确命中的规则。</small>
    <div v-for="(rule, index) in rules" :key="rule.id || `draft-${index}`" class="rule-item">
      <div class="rules-heading">
        <label><input type="checkbox" :checked="!rule.disabled" :disabled="disabled" @change="rule.disabled = !$event.target.checked" /> 启用规则 {{ index + 1 }}</label>
        <button v-if="!disabled" type="button" @click="removeRule(rule)">移除</button>
      </div>
      <label>匹配类型
        <select v-model="rule.kind" @change="choose(rule, '')" :disabled="disabled">
          <option value="keyword">关键词</option>
          <option value="domain">域名</option>
          <option v-if="aiAvailable" value="prompt">AI 提示词</option>
        </select>
      </label>
      <label v-if="rule.kind === 'prompt'">AI 提示词<textarea v-model="rule.pattern" maxlength="600" rows="3" placeholder="拦截诱导私聊的投资广告，放过反诈提醒。" required :disabled="disabled" /></label>
      <label v-else>匹配内容<input v-model="rule.pattern" type="text" maxlength="128" required :disabled="disabled" /></label>
      <div class="fields">应用于
        <label><input type="checkbox" :checked="rule.scope === 'all'" :disabled="disabled" @change="toggleScope(rule, 'all')" /> 全部</label>
        <label v-for="(label, key) in fields" :key="key"><input type="checkbox" :checked="selected(rule, key)" :disabled="disabled" @change="toggleScope(rule, key)" /> {{ label }}</label>
      </div>
      <label>命中后
        <select :value="rule.mode === 'review' && rule.kind !== 'prompt' ? 'review' : rule.action" :disabled="disabled" required @change="choose(rule, $event.target.value)">
          <option disabled value="">请重新选择处理方式</option>
          <option v-if="rule.scope !== 'message' && rule.action === 'delete'" disabled value="delete">旧动作，修改时请重新选择</option>
          <option v-if="aiAvailable && rule.kind !== 'prompt'" value="review">JEV 复核</option>
          <option v-if="rule.kind !== 'prompt'" value="allow">明确放行</option>
          <option v-if="rule.scope === 'message'" value="delete">违规 · 删除消息</option>
          <option value="mute">违规 · 禁言</option>
          <option value="kick">违规 · 踢出</option>
          <option value="ban">违规 · 封禁</option>
        </select>
      </label>
      <small>{{ effect(rule) }}</small>
    </div>
  </div>
</template>

<style scoped>
.check-rules, .rule-item { display: grid; gap: 8px; min-width: 0; }
.check-rules { margin: 12px 0; }
.fields { display: flex; flex-wrap: wrap; gap: 10px; font-size: 13px; }
.rules-heading { display: flex; flex-wrap: wrap; gap: 8px; justify-content: space-between; align-items: center; }
.rules-heading button { color: #18594d; border: 1px solid #bbd3ce; background: white; border-radius: 7px; padding: 7px 12px; }
.rule-item { padding: 12px; background: #f7fafb; border: 1px solid #d6e2e9; border-radius: 8px; }
.rule-item > label { display: grid; gap: 4px; font-size: 13px; }
.rule-item textarea, .rule-item select, .rule-item input[type=text] { width: 100%; min-width: 0; min-height: 40px; padding: 6px 10px; border-radius: 7px; border: 1px solid #b2c2cd; background: white; }
small { color: #4b6076; }
</style>
