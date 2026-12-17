<script setup>
defineProps({ draft: { type: Object, required: true }, disabled: Boolean });
const options = {
  ai: "AI 屏蔽垃圾广告", sender: "屏蔽频道马甲", channel: "屏蔽频道转发", user: "屏蔽用户转发",
  external: "屏蔽外部引用", editmedia: "屏蔽编辑后的媒体", edited: "屏蔽编辑消息", rich: "屏蔽富文本",
  link: "屏蔽链接", mention: "屏蔽 @用户", command: "清除命令消息", emoji: "屏蔽自定义贴纸和表情",
  long: "屏蔽超长消息", name: "屏蔽超长昵称",
};
const penalties = { mute: "禁言", kick: "踢出，可重新加入", ban: "踢出并封禁" };
</script>

<template>
  <fieldset :disabled="disabled">
    <legend>反垃圾</legend>
    <slot />
    <div class="filters">
      <label v-for="(label, key) in options" :key="key"><input type="checkbox" v-model="draft.filters[key]" /> {{ label }}</label>
    </div>
    <p class="hint">每项独立开启。频道马甲和命令仅删除消息。管理员和白名单豁免本模块。</p>
    <div class="row">
      <label v-if="draft.filters.long">消息字数上限<input type="number" required min="1" max="4096" v-model.number="draft.message_limit" /></label>
      <label v-if="draft.filters.name">昵称字数上限<input type="number" required min="1" max="256" v-model.number="draft.name_limit" /></label>
    </div>
    <label>违规处置
      <select v-model="draft.action">
        <option value="warn">警告</option><option value="delete">仅删除</option>
        <option v-for="(label, key) in penalties" :key="key" :value="key">{{ label }}</option>
      </select>
    </label>
    <template v-if="draft.action === 'warn'">
      <label>警告次数
        <select v-model.number="draft.warnings"><option v-for="n in 5" :key="n" :value="n">{{ n }}</option></select>
      </label>
      <label>达到警告次数时
        <select v-model="draft.escalation"><option v-for="(label, key) in penalties" :key="key" :value="key">{{ label }}</option></select>
      </label>
      <label>提醒删除时间（秒，0 保留）<input v-model.number="draft.delete_sec" type="number" required min="0" max="86400" /></label>
    </template>
    <label v-if="draft.action === 'mute' || (draft.action === 'warn' && draft.escalation === 'mute')">禁言时长（分钟）
      <input v-model.number="draft.minutes" type="number" min="1" max="40000" required />
    </label>
    <label>白名单（用户或频道 ID，用空格或逗号分隔）
      <textarea v-model="draft.allowText" rows="2"></textarea>
    </label>
  </fieldset>
</template>

<style scoped>
.filters { display: grid; grid-template-columns: repeat(auto-fit, minmax(min(190px, 100%), 1fr)); gap: 8px; }
.filters label { display: flex; align-items: center; gap: 6px; min-height: 36px; }
</style>
