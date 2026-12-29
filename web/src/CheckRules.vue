<script setup>
import { computed, nextTick, ref } from "vue";
import { profileMode } from "./check-modes.js";

const props = defineProps({
  rules: { type: Array, required: true },
  settings: { type: Object, required: true },
  screening: { type: Object, required: true },
  disabled: Boolean,
  aiAvailable: { type: Boolean, default: true },
});

const fields = { message: "消息", nickname: "昵称", bio: "个人简介" };
const kinds = { keyword: "关键词", domain: "域名", prompt: "AI 提示词" };
const actions = { review: "JEV 复核", allow: "放行", delete: "删消息", mute: "禁言", kick: "踢出", ban: "封禁" };
const list = ref(null);
const draftKeys = new WeakMap();

// 草稿还没有服务端 ID，删除前一条时保留各自的展开状态。
function ruleKey(rule) {
  if (rule.id) return rule.id;
  if (!draftKeys.has(rule)) draftKeys.set(rule, Symbol());
  return draftKeys.get(rule);
}

async function addRule(kind) {
  for (const editor of list.value.querySelectorAll("details[open]")) editor.open = false;
  props.rules.push({ id: "", kind, pattern: "", scope: "message", mode: kind === "prompt" ? "review" : "direct", action: "", own_action: true });
  await nextTick();
  const editor = list.value.querySelector(".rule-item:last-child details");
  editor.open = true;
  editor.querySelector("input, textarea").focus();
  editor.scrollIntoView({ block: "nearest" });
}
function selected(rule, scope) {
  return rule.scope === "all" || (rule.scope || "").split(",").includes(scope);
}
function toggleScope(rule, scope) {
  const next = Object.keys(fields).filter(key => selected(rule, key) !== (key === scope));
  rule.scope = scope === "all" || next.length === 3 ? "all" : next.join(",");
  if (rule.scope !== "message" && rule.action === "delete") rule.action = "";
}
function actionValue(rule) {
  return rule.mode === "review" && rule.kind !== "prompt" ? "review" : rule.action;
}

function coverage(rule) {
  const scopes = Object.keys(fields).filter(key => selected(rule, key));
  const scope = rule.scope === "all" ? "全部" : scopes.map(key => fields[key]).join("、");
  if (!scope) return { scope: "未选范围", detail: "请至少选择一个范围", warning: true };
  if (rule.disabled) return { scope, detail: "已停用" };
  const { settings, screening } = props;
  const speech = settings.speech_checks || {};
  const applies = mode => mode !== "off" && (rule.mode !== "review" || mode === "jev");
  let inactive = 0;
  const detail = scopes.map(key => {
    const places = [];
    const mode = key === "message" ? speech.message_mode || "jev" : profileMode(speech, key);
    if (settings.message_check_enabled && applies(mode)) places.push("发言");
    if (key !== "message") {
      if (screening.enabled && applies(profileMode(screening, key))) places.push("申请审核");
      if (applies(profileMode(settings, key, true))) places.push("进群");
    }
    if (!places.length) inactive++;
    return fields[key] + " · " + (places.join("、") || "未启用对应检查");
  }).join("　");
  if (!inactive) return { scope, detail };
  const status = inactive === scopes.length ? "检查未启用" : "部分未启用";
  return { scope: status + " · " + scope, detail, warning: true };
}

const rows = computed(() => props.rules.map(rule => ({ rule, ...coverage(rule) })));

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
  <div ref="list" class="check-rules">
    <div class="rules-heading">
      <strong>共 {{ rules.length }} 条</strong>
      <template v-if="!disabled">
        <button type="button" :disabled="rules.length >= 200" @click="addRule('keyword')">＋ 关键词</button>
        <button type="button" :disabled="rules.length >= 200" @click="addRule('domain')">＋ 域名</button>
        <button v-if="aiAvailable" type="button" :disabled="rules.length >= 200" @click="addRule('prompt')">＋ AI 提示词</button>
      </template>
    </div>
    <small>每条规则可选择多个范围，优先处理明确命中的规则。</small>
    <div v-for="{ rule, scope, detail, warning } in rows" :key="ruleKey(rule)" class="rule-item">
      <details @invalid.capture="$event.currentTarget.open = true">
        <summary :class="{ muted: rule.disabled }">
          <strong :title="rule.pattern">
            <template v-if="!rule.pattern.trim()">添加{{ kinds[rule.kind] }}</template>
            <template v-else>{{ rule.kind === 'keyword' ? '' : kinds[rule.kind] + ' · ' }}{{ rule.pattern }}</template>
          </strong>
          <span :class="{ warning }" :title="detail">{{ scope }}</span>
          <b>{{ actions[actionValue(rule)] || '待选择' }}</b>
        </summary>
        <div class="editor">
          <label v-if="rule.kind === 'prompt'" class="pattern">AI 提示词
            <textarea v-model="rule.pattern" maxlength="600" rows="3" placeholder="拦截诱导私聊的投资广告，放过反诈提醒。" required :disabled="disabled" />
          </label>
          <label v-else class="pattern">匹配内容
            <input v-model="rule.pattern" type="text" maxlength="128" required :disabled="disabled" />
          </label>
          <label>匹配类型
            <select v-model="rule.kind" @change="choose(rule, '')" :disabled="disabled">
              <option value="keyword">关键词</option>
              <option value="domain">域名</option>
              <option v-if="aiAvailable" value="prompt">AI 提示词</option>
            </select>
          </label>
          <label>命中后
            <select :value="actionValue(rule)" :disabled="disabled" required @change="choose(rule, $event.target.value)">
              <option disabled value="">请选择处理方式</option>
              <option v-if="rule.scope !== 'message' && rule.action === 'delete'" disabled value="delete">旧动作，修改时请重新选择</option>
              <option v-if="aiAvailable && rule.kind !== 'prompt'" value="review">JEV 复核</option>
              <option v-if="rule.kind !== 'prompt'" value="allow">明确放行</option>
              <option v-if="rule.scope === 'message'" value="delete">违规 · 删除消息</option>
              <option value="mute">违规 · 禁言</option>
              <option value="kick">违规 · 踢出</option>
              <option value="ban">违规 · 封禁</option>
            </select>
          </label>
          <div class="scopes" role="group" aria-label="应用范围">
            <button type="button" :aria-pressed="rule.scope === 'all'" :disabled="disabled" @click="toggleScope(rule, 'all')">全部</button>
            <button v-for="(label, key) in fields" :key="key" type="button" :aria-pressed="selected(rule, key)" :disabled="disabled" @click="toggleScope(rule, key)">{{ label }}</button>
          </div>
          <div class="rule-footer">
            <small :class="{ warning }">{{ detail }}</small>
            <button v-if="!disabled" class="remove" type="button" @click="removeRule(rule)">移除</button>
          </div>
        </div>
      </details>
      <input class="enabled" type="checkbox" :aria-label="'启用' + kinds[rule.kind] + ' ' + rule.pattern" :checked="!rule.disabled" :disabled="disabled" @change="rule.disabled = !$event.target.checked" />
    </div>
  </div>
</template>

<style scoped>
.check-rules { display: grid; grid-template-columns: minmax(0, 1fr); gap: 6px; margin: 12px 0; min-width: 0; }
.rules-heading, .rule-footer { display: flex; gap: 6px; justify-content: space-between; align-items: center; }
.rules-heading { flex-wrap: wrap; }
.rules-heading button { color: #18594d; border: 1px solid #bbd3ce; background: white; border-radius: 7px; padding: 7px 10px; }
.rule-item { position: relative; border: 1px solid var(--line, #d6e2e9); border-radius: 9px; min-width: 0; }
.rule-item details { margin: 0; }
.rule-item summary {
  display: grid;
  grid-template-columns: auto minmax(0, 1fr) fit-content(44%) auto;
  gap: 8px;
  align-items: center;
  min-height: 46px;
  padding: 0 60px 0 10px;
  cursor: pointer;
  list-style: none;
  font-size: 12px;
  color: var(--sub, #4b6076);
}
summary::-webkit-details-marker { display: none; }
summary::before { content: ""; width: 6px; height: 6px; border: solid currentColor; border-width: 0 1.5px 1.5px 0; transform: rotate(-45deg); }
[open] > summary::before { transform: rotate(45deg); }
summary strong, summary > span { overflow: hidden; white-space: nowrap; text-overflow: ellipsis; }
summary strong { font-size: 14px; color: var(--nx-ink, #142232); }
summary b { color: var(--blue, #18594d); white-space: nowrap; }
summary.muted { opacity: .55; }
.rule-item input.enabled { position: absolute; top: 23px; right: 9px; transform: translateY(-50%); margin: 0; }
.editor {
  display: grid;
  grid-template-columns: minmax(0, 2fr) minmax(0, 3fr);
  gap: 8px;
  padding: 10px;
  border-top: 1px solid var(--line, #d6e2e9);
  background: var(--surface, #f7fafb);
  border-radius: 0 0 9px 9px;
}
.editor label { display: grid; margin: 0; gap: 3px; min-width: 0; font-size: 13px; }
.editor :is(input, textarea, select) {
  width: 100%;
  min-width: 0;
  min-height: 38px;
  margin: 0;
  padding: 6px 8px;
  border: 1px solid var(--line, #b2c2cd);
  border-radius: 7px;
  background: white;
}
.pattern, .scopes, .rule-footer { grid-column: 1 / -1; }
.scopes { display: grid; grid-template-columns: repeat(3, 1fr) 1.4fr; gap: 4px; }
.scopes button { min-height: 34px; padding: 4px 0; border: 1px solid var(--line, #d6e2e9); border-radius: 7px; background: white; font-size: 13px; color: inherit; text-align: center; }
.scopes button[aria-pressed="true"] { background: var(--tint, #e6f1ff); border-color: var(--blue, #1675db); color: #1263bc; }
.rule-footer .remove { flex: none; padding: 4px 8px; background: transparent; color: #b83c49; }
.rule-item .warning { color: #a25b0a; }
small { color: #4b6076; }
</style>
