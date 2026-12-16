<script setup>
import { computed } from "vue";

const props = defineProps({
  rules: { type: Array, required: true },
  scope: { type: String, required: true },
  disabled: Boolean,
  penalty: String,
});
const visible = computed(() => props.rules.filter(rule => rule.scope === props.scope));

function addRule() {
  props.rules.push({ id: "", kind: "keyword", pattern: "", scope: props.scope, mode: "review", action: "" });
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
      <strong>检查规则 · {{ visible.length }}</strong>
      <button v-if="!disabled" type="button" :disabled="rules.length >= 200" @click="addRule">添加规则</button>
    </div>
    <small>按顺序采用首条明确结论。其余情况交给 JEV 复核。</small>
    <div v-for="(rule, index) in visible" :key="rule.id || `draft-${index}`" class="rule-item">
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
      <label>命中后
        <select :value="rule.mode === 'review' ? 'review' : rule.action" :disabled="disabled" @change="choose(rule, $event.target.value)">
          <option value="review">JEV 复核</option>
          <option value="allow">明确放行</option>
          <option v-if="scope === 'message' || rule.action === 'delete'" value="delete">违规 · 删除消息</option>
          <option value="mute">违规 · 禁言</option>
          <option value="kick">违规 · 踢出</option>
        </select>
      </label>
      <small v-if="penalty && rule.mode === 'direct' && rule.action !== 'allow'">违规时优先执行本功能的处置设置。</small>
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
