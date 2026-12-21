<script setup>
import { computed, reactive, watch } from "vue";

const props = defineProps({
  draft: { type: Object, required: true },
  disabled: Boolean,
  canDelete: Boolean,
  canRestrict: Boolean,
  supergroup: Boolean,
});

const scopes = [["self", "同账号重发"], ["cross", "跨账号重发"]];
const intervals = [30, 60, 180, 360, 720, 1440];
const modes = {
  exact: "逐字比较原文，保留大小写、空格和表情。",
  smart: "忽略大小写、空白、装饰符号和表情，保留价格与联系方式。",
  similar: "在智能匹配基础上识别少量改字和随机尾缀。少于 20 个有效字时使用智能匹配。",
};
const custom = reactive({});
watch(() => props.draft, draft => {
  for (const [key] of scopes) custom[key] = !intervals.includes(draft[key].interval_minutes);
}, { immediate: true });

function chooseInterval(key, value) {
  custom[key] = value === "custom";
  if (!custom[key]) props.draft[key].interval_minutes = Number(value);
}

const needsRestriction = computed(() => scopes.some(([key]) => {
  const rule = props.draft[key];
  return rule.enabled && !["delete", "warn"].includes(rule.action);
}));
</script>

<template>
  <fieldset :disabled="disabled" class="repeat">
    <label class="master"><strong>阻止复读机</strong><input type="checkbox" v-model="draft.enabled" /></label>
    <small>本群相同内容需要间隔一段时间才能重发。管理员、机器人和反垃圾白名单豁免。</small>
    <template v-if="draft.enabled">
      <p v-if="!canDelete" class="error">请先授予机器人删除消息权限。</p>
      <p v-else-if="needsRestriction && !canRestrict" class="error">当前处罚需要机器人具备限制成员权限。</p>
      <p v-if="!draft.self.enabled && !draft.cross.enabled" class="error">请至少开启一种重发检测。</p>
      <section v-for="[key, label] in scopes" :key="key">
        <label class="scope"><strong>{{ label }}</strong><input type="checkbox" v-model="draft[key].enabled" /></label>
        <div v-if="draft[key].enabled" class="fields">
          <label>重发间隔
            <select :aria-label="label + '间隔'" :value="custom[key] ? 'custom' : draft[key].interval_minutes" @change="chooseInterval(key, $event.target.value)">
              <option v-for="minutes in intervals" :key="minutes" :value="minutes">{{ minutes < 60 ? minutes + ' 分钟' : minutes / 60 + ' 小时' }}</option>
              <option value="custom">自定义</option>
            </select>
          </label>
          <label>违规处置
            <select :aria-label="label + '处置'" v-model="draft[key].action">
              <option value="delete">仅删除</option>
              <option value="warn">删除＋警告</option>
              <option value="mute" :disabled="!supergroup">删除＋临时禁言</option>
              <option value="permanent" :disabled="!supergroup">删除＋永久禁言</option>
              <option value="kick">删除＋踢出</option>
              <option value="ban">删除＋封禁</option>
            </select>
          </label>
          <label v-if="custom[key]">间隔（分钟）
            <input v-model.number="draft[key].interval_minutes" type="number" required min="1" max="1440" step="1" />
          </label>
          <label v-if="draft[key].action === 'mute'">禁言（分钟）
            <input v-model.number="draft[key].mute_minutes" type="number" required min="1" max="40000" step="1" />
          </label>
        </div>
        <small v-if="draft[key].enabled && !supergroup && ['mute', 'permanent'].includes(draft[key].action)">普通群请选择禁言以外的处置方式。</small>
      </section>
      <label>内容识别
        <select v-model="draft.mode">
          <option value="exact">精确匹配</option>
          <option value="smart">智能匹配</option>
          <option value="similar">相似匹配</option>
        </select>
      </label>
      <small>{{ modes[draft.mode] }}</small>
      <label v-if="draft.mode === 'similar'">相似度（70%–99%）
        <input type="number" min="70" max="99" step="1" required v-model.number="draft.similarity" />
      </label>
      <details>
        <summary>更多设置</summary>
        <label>最短有效字数<input type="number" required min="1" max="4096" step="1" v-model.number="draft.min_length" /></label>
        <label>检测无文字的相同图片、视频和文件<input type="checkbox" v-model="draft.media" /></label>
        <small>带文字的媒体按说明判定。重复发布和撤回消息都不会延长间隔。</small>
        <label>群内提醒，30 秒后删除<input type="checkbox" v-model="draft.notify" /></label>
        <small>同一成员 30 秒内最多提醒一次。选择「删除＋警告」时仍会发送警告。</small>
      </details>
    </template>
  </fieldset>
</template>

<style scoped>
.repeat .master { margin-top: 0; background: var(--tint); font-size: 16px; }
.repeat section { margin: 12px 0; padding-bottom: 10px; border-bottom: 1px solid var(--line); }
.repeat .scope { margin: 0; padding: 0; min-height: 38px; background: transparent; font-size: 15px; }
.fields { display: grid; grid-template-columns: minmax(0, 2fr) minmax(0, 3fr); gap: 8px 10px; }
.fields label { margin: 2px 0; font-size: 13px; font-weight: 550; }
.fields :is(select, input) { font-size: 14px; font-weight: 400; }
.repeat .error { margin-top: 8px; }
@container (max-width: 335px) { .fields { grid-template-columns: 1fr; } }
</style>
