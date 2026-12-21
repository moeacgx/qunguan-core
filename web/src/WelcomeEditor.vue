<script setup>
import { computed, nextTick, ref } from "vue";
import ReminderDuration from "./ReminderDuration.vue";

const props = defineProps({
  draft: { type: Object, required: true },
  title: { type: String, required: true },
  defaultText: { type: String, required: true },
  disabled: Boolean,
});
const editor = ref(null);
const hasUsername = ref(true);
const showMember = ref(false);
const variables = {
  "{NAME}": "{昵称}", "{GROUPNAME}": "{群名}", "{USERNAME}": "{用户名}",
  "{USERID}": "{用户ID}", "{MENTION}": "{提及}",
};
const pattern = /(@\{NAME\}|\{(?:昵称|NAME|用户名|USERNAME|提及|MENTION|用户ID|USERID|群名|GROUPNAME)\})/;
const plainText = computed(() => props.draft.welcome_text.trim() && !pattern.test(props.draft.welcome_text));
const length = computed(() => Array.from(props.draft.welcome_text).length);
const buttons = computed(() => props.draft.welcome_buttons || []);
const example = computed(() => ({
  "{昵称}": "小林", "{用户名}": hasUsername.value ? "@lin" : "小林", "{提及}": "小林",
  "@{NAME}": "@小林", "{用户ID}": "1720386", "{群名}": props.title,
}));

// 与 Bot 共用变量约定。成员信息通过 Vue 文本节点渲染，不解析用户提供的标签。
const preview = computed(() => {
  const raw = props.draft.welcome_text;
  if (!raw.trim()) return [];
  const text = plainText.value ? "欢迎 {提及}。\n" + raw : raw;
  const parts = [];
  let remaining = 3900;
  let mentioned = false;
  for (const [index, token] of text.split(pattern).entries()) {
    const variable = index % 2 === 1;
    const key = variables[token] ?? token;
    let value = variable ? example.value[key] : token;
    const mention = variable && !mentioned && (key === "{提及}" || key === "@{NAME}");
    if (mention) mentioned = true;
    if (value.length >= remaining) {
      const end = remaining - 1;
      const stripHigh = /[\uD800-\uDBFF]/.test(value[end - 1]);
      value = value.slice(0, stripHigh ? end - 1 : end) + "…";
      parts.push({ value, mention });
      break;
    }
    if (value) parts.push({ value, mention });
    remaining -= value.length;
  }
  return parts;
});
const previewButtons = computed(() => buttons.value.filter(button => button.text.trim() && /^https:\/\/[^\s]+$/i.test(button.url.trim())));

function buttonLayout(button) {
  return button.layout === "single" ? "single" : "double";
}
const previewButtonRows = computed(() => {
  const rows = [];
  let pending = [];
  const flush = () => {
    if (pending.length) {
      rows.push(pending);
      pending = [];
    }
  };
  for (const button of previewButtons.value) {
    if (buttonLayout(button) === "single") {
      flush();
      rows.push([button]);
    } else {
      pending.push(button);
      if (pending.length === 2) flush();
    }
  }
  flush();
  return rows;
});

async function insert(token) {
  const field = editor.value;
  field.setRangeText(token, field.selectionStart, field.selectionEnd, "end");
  props.draft.welcome_text = field.value;
  await nextTick();
  field.focus();
}
function addButton() {
  if (props.disabled) return;
  if (!props.draft.welcome_buttons) props.draft.welcome_buttons = [];
  if (props.draft.welcome_buttons.length < 8) props.draft.welcome_buttons.push({ text: "", url: "", layout: props.draft.welcome_button_layout || "double" });
}
function removeButton(index) {
  if (!props.disabled) props.draft.welcome_buttons.splice(index, 1);
}
</script>

<template>
  <fieldset class="welcome-editor">
    <legend>欢迎设置</legend>
    <label><input type="checkbox" v-model="draft.welcome_enabled" :disabled="disabled" /> 开启进群欢迎</label>
    <div class="welcome-line">
      <label for="welcome-body">欢迎消息</label>
      <button v-if="!disabled" type="button" @click="draft.welcome_text = defaultText">恢复默认</button>
    </div>
    <small id="welcome-help" class="welcome-help">
      示例　欢迎@{NAME}加入{GROUPNAME}！
      <span class="variable-list">
        <span v-for="(name, token) in variables" :key="token">
          <button type="button" :disabled="disabled" @click="insert(name)">{{ name }}</button> 或
          <button type="button" :disabled="disabled" @click="insert(token)">{{ token }}</button>
        </span>
        <span>带 @ 提及 <button type="button" :disabled="disabled" @click="insert('@{NAME}')">@{NAME}</button></span>
      </span>
      <template v-if="!disabled">点按变量可插入正文。</template>仅首处提及可点击，缺少用户名时显示昵称。
    </small>
    <textarea id="welcome-body" ref="editor" aria-label="欢迎内容" aria-describedby="welcome-help" v-model="draft.welcome_text" :disabled="disabled" rows="4" placeholder="欢迎@{NAME}加入{GROUPNAME}！" />
    <small :class="{ error: length > 1000 }">{{ length }} / 1000 字</small>
    <small v-if="plainText">纯文本沿用原有欢迎称呼。插入变量后按模板排版。</small>
    <section class="welcome-buttons" aria-labelledby="welcome-buttons-title">
      <div class="welcome-line">
        <strong id="welcome-buttons-title">消息按钮</strong>
        <button v-if="!disabled && buttons.length < 8" type="button" @click="addButton">➕ 添加按钮</button>
      </div>
      <small>按钮显示在欢迎消息下方。每个按钮填写文字、HTTPS 链接和排列方式，最多 8 个。</small>
      <div v-if="buttons.length" class="welcome-button-list">
        <div v-for="(button, index) in buttons" :key="index" class="welcome-button-row">
          <input v-model="button.text" :disabled="disabled" maxlength="64" placeholder="按钮文字" />
          <input v-model="button.url" :disabled="disabled" maxlength="2048" placeholder="https://example.com" inputmode="url" />
          <select v-model="button.layout" :disabled="disabled" aria-label="按钮排列">
            <option value="double">与相邻按钮并列</option>
            <option value="single">单独一行</option>
          </select>
          <button type="button" :disabled="disabled" @click="removeButton(index)">删除</button>
        </div>
      </div>
      <small v-if="buttons.some(button => !button.text.trim() || !/^https:\/\/[^\s]+$/i.test(button.url.trim()))" class="error">每个按钮都需要填写文字和 HTTPS 链接。</small>
    </section>
    <div class="greeting-preview">
      <div class="welcome-line">
        <small>消息预览</small>
        <button type="button" @click="hasUsername = !hasUsername">{{ hasUsername ? '模拟无用户名' : '模拟有用户名' }}</button>
      </div>
      <p v-if="preview.length">
        <template v-for="(part, index) in preview" :key="index">
          <button v-if="part.mention" type="button" class="mention" :aria-expanded="showMember" @click="showMember = !showMember">{{ part.value }}</button>
          <template v-else>{{ part.value }}</template>
        </template>
      </p>
      <p v-else>正文为空，跳过发送。</p>
      <div v-if="previewButtonRows.length" class="preview-buttons">
        <div v-for="(row, rowIndex) in previewButtonRows" :key="rowIndex" class="preview-button-row" :class="{ single: row.length === 1 }">
          <span v-for="button in row" :key="button.text + button.url">{{ button.text }}</span>
        </div>
      </div>
      <small v-if="showMember && preview.some(part => part.mention)">示例成员 · 小林 · {{ hasUsername ? '@lin' : '无用户名' }} · 1720386</small>
    </div>
    <ReminderDuration v-if="draft.welcome_enabled" v-model="draft.cleanup.welcome" kind="welcome" :disabled="disabled" />
  </fieldset>
</template>

<style scoped>
.welcome-line { display: flex; justify-content: space-between; align-items: center; gap: 8px; margin-bottom: 6px; }
.welcome-editor .welcome-line button { padding: 6px 9px; font-size: 13px; }
.welcome-help { margin-bottom: 8px; }
.variable-list { display: flex; flex-wrap: wrap; gap: 0 14px; margin: 4px 0; }
.variable-list > span { white-space: nowrap; }
.welcome-editor .mention, .welcome-help button { display: inline; padding: 0; min-height: 0; background: none; color: #1267bd; }
.welcome-help button { line-height: 1.9; font-size: 13px; }
.welcome-help button:disabled { opacity: 1; color: inherit; }
.greeting-preview p { overflow-wrap: anywhere; }
.welcome-buttons { margin-top: 14px; }
.welcome-buttons > small { display: block; margin-bottom: 8px; }
.welcome-button-list { display: grid; gap: 8px; }
.welcome-button-row { display: grid; grid-template-columns: minmax(90px, 0.8fr) minmax(150px, 1.5fr) minmax(140px, 1fr) auto; gap: 8px; align-items: center; }
.welcome-button-row button { padding: 6px 9px; }
.preview-buttons { display: grid; gap: 6px; margin-top: 8px; }
.preview-button-row { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 6px; }
.preview-button-row.single { grid-template-columns: 1fr; }
.preview-buttons span { padding: 6px 12px; border-radius: 8px; background: #e4efff; color: #1267bd; }
.error { color: #c53939; }
@media (max-width: 560px) {
  .welcome-button-row { grid-template-columns: 1fr auto; }
  .welcome-button-row input:nth-child(2), .welcome-button-row select { grid-column: 1 / -1; }
}
</style>
