<script setup>
import { computed } from "vue";
import { PENALTY_KEYS, MAX_MUTE_MINUTES } from "./penalty-baseline.js";

const props = defineProps({
  draft: { type: Object, required: true },
  baseline: { type: Object, default: () => ({}) },
  form: { type: Object, required: true },
  errors: { type: Object, default: () => ({}) },
  disabled: Boolean,
  // true/false 来自群详情的 bot_can_restrict；null 表示没有具体群可核对（如新群默认模板）。
  botCanRestrict: { type: Boolean, default: null },
  modules: { type: Array, default: () => PENALTY_KEYS },
});

const catalog = {
  verify_failure: { title: "入群验证失败", flag: "verify_enabled", trigger: "新成员在限时内未通过验证，或答错次数用尽时触发。" },
  keyword: { title: "关键词", flag: "keyword_enabled", trigger: "消息命中词表且判定违规时触发。" },
  ad: { title: "广告", flag: "ad_enabled", trigger: "消息被判定为推广或引流时触发。" },
  nickname: { title: "昵称", flag: "nickname_enabled", speech: "check_nickname", trigger: "发言或进群时，昵称被判定违规时触发。" },
  bio: { title: "个人简介", flag: "bio_enabled", speech: "check_bio", trigger: "发言或进群时，个人简介被判定违规时触发。读取不到简介则跳过。" },
  message: { title: "发言检查", flag: "message_check_enabled", trigger: "发言检查判定违规时触发。" },
};
const cards = computed(() => props.modules.map(key => {
  const item = catalog[key];
  const speechOn = item.speech && props.form.message_check_enabled && props.form.speech_checks?.[item.speech];
  return { key, ...item, on: props.form[item.flag] || speechOn, saved: !!props.baseline?.[key] };
}));

function pick(key, action) {
  props.draft[key].action = action;
}
const needsRestrict = key => props.botCanRestrict === false && props.draft[key].action !== "";
</script>

<template>
  <div class="mp-list">
    <section v-for="card in cards" :key="card.key" class="mp-card" :class="{ 'mp-off': !card.on }" :aria-labelledby="`mp-${card.key}`">
      <div class="mp-head">
        <strong :id="`mp-${card.key}`">{{ card.title }}</strong>
        <span class="mp-state" :class="{ 'mp-state-on': card.on }">{{ card.on ? "已启用" : "未启用" }}</span>
      </div>
      <p class="mp-trigger">{{ card.trigger }}</p>
      <div class="mp-fields">
        <label class="mp-field"><span>违规处置</span>
          <select :value="draft[card.key].action" :disabled="disabled" @change="pick(card.key, $event.target.value)">
            <option value="" :disabled="card.saved">{{ card.saved ? "请选择处罚" : card.key === "verify_failure" ? (form.verify_fail_action === "restrict" ? "保持限制" : "默认踢出") : "按检查结果处理" }}</option>
            <option value="mute">禁言</option>
            <option value="kick">踢出，可再次入群</option>
            <option value="ban">封禁，直至解封</option>
          </select>
        </label>
        <label v-if="draft[card.key].action === 'mute'" class="mp-field"><span>禁言时长（分钟，0 表示永久）</span>
          <input v-model.number="draft[card.key].mute_minutes" type="number" min="0" :max="MAX_MUTE_MINUTES" step="1" :disabled="disabled" />
        </label>
      </div>
      <p v-if="errors[card.key]" class="mp-error" role="alert">{{ errors[card.key] }}</p>
      <p v-else-if="draft[card.key].action === 'mute' && draft[card.key].mute_minutes === 0" class="mp-muted">Telegram 会显示为永久禁言，只有管理员手动解除后才会恢复发言。</p>
      <p v-if="needsRestrict(card.key)" class="mp-warn">机器人目前没有“限制成员”权限，该处罚暂时无法执行。</p>
      <p v-if="!card.on && draft[card.key].action" class="mp-muted">该模块尚未启用，处罚会在启用后生效。</p>
    </section>
  </div>
</template>

<style scoped>
.mp-list { display: grid; gap: 10px; }
.mp-card { display: grid; gap: 6px; padding: 11px 13px; border: 1px solid #d6e2e9; border-radius: 8px; background: #f7fafb; }
.mp-off { background: #fafbfc; }
.mp-head { display: flex; justify-content: space-between; align-items: center; gap: 8px; }
.mp-state { padding: 2px 8px; border-radius: 5px; background: #eaf0f4; color: #344f64; font-size: 12px; font-weight: 700; }
.mp-state-on { background: #def2eb; color: #145c4b; }
.mp-trigger, .mp-muted { margin: 0; font-size: 12px; color: #4b6076; }
.mp-fields { display: grid; grid-template-columns: repeat(auto-fit, minmax(160px, 1fr)); gap: 8px; }
.mp-field { display: grid; gap: 4px; font-size: 13px; font-weight: 600; }
.mp-field select, .mp-field input { min-height: 44px; padding: 6px 10px; border: 1px solid #b2c2cd; border-radius: 7px; background: #fff; }
.mp-error { margin: 0; color: #9d332d; font-size: 13px; }
.mp-warn { margin: 0; color: #8a5a00; font-size: 13px; }
</style>
