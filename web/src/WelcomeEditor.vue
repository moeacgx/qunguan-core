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
const variables = ["昵称", "用户名", "提及", "用户ID", "群名"];
const pattern = /\{(昵称|用户名|提及|用户ID|群名)\}/;
const plainText = computed(() => props.draft.welcome_text.trim() && !pattern.test(props.draft.welcome_text));
const length = computed(() => Array.from(props.draft.welcome_text).length);
const example = computed(() => ({
  昵称: "小林", 用户名: hasUsername.value ? "@lin" : "小林", 提及: "小林", 用户ID: "1720386", 群名: props.title,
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
    let value = variable ? example.value[token] : token;
    const mention = variable && token === "提及" && !mentioned;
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

async function insert(name) {
  const field = editor.value;
  field.setRangeText("{" + name + "}", field.selectionStart, field.selectionEnd, "end");
  props.draft.welcome_text = field.value;
  await nextTick();
  field.focus();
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
    <textarea id="welcome-body" ref="editor" aria-label="欢迎内容" v-model="draft.welcome_text" :disabled="disabled" rows="4" placeholder="欢迎 {提及} 加入{群名}！" />
    <small :class="{ error: length > 1000 }">{{ length }} / 1000 字</small>
    <div v-if="!disabled" class="row variables">
      <button v-for="name in variables" :key="name" type="button" @click="insert(name)">{{ '{' + name + '}' }}</button>
    </div>
    <small>昵称为小林，用户名为 @lin，缺失时用昵称。提及可点击，用户 ID 为 1720386，群名取当前群。</small>
    <small v-if="plainText">纯文本沿用原有欢迎称呼。插入变量后按模板排版。</small>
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
      <small v-if="showMember && preview.some(part => part.mention)">示例成员 · 小林 · {{ hasUsername ? '@lin' : '无用户名' }} · 1720386</small>
    </div>
    <ReminderDuration v-if="draft.welcome_enabled" v-model="draft.cleanup.welcome" kind="welcome" :disabled="disabled" />
  </fieldset>
</template>

<style scoped>
.welcome-line { display: flex; justify-content: space-between; align-items: center; gap: 8px; margin-bottom: 6px; }
.welcome-editor .variables { gap: 5px; }
.welcome-editor .variables button, .welcome-editor .welcome-line button { padding: 6px 9px; font-size: 13px; }
.welcome-editor .mention { display: inline; padding: 0; min-height: 0; background: none; color: #1267bd; }
.greeting-preview p { overflow-wrap: anywhere; }
</style>
