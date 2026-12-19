<script setup>
import { computed } from "vue";
import { profileMode } from "./check-modes.js";

const props = defineProps({
  draft: { type: Object, required: true },
  scene: { type: String, required: true },
  disabled: Boolean,
  aiAvailable: { type: Boolean, default: true },
});
const profiles = [["nickname", "昵称"], ["bio", "个人简介"]];
const modes = computed(() => props.aiAvailable
  ? [["off", "关闭"], ["direct", "普通规则"], ["jev", "直接＋JEV"]]
  : [["off", "关闭"], ["direct", "普通规则"]]);

// 仅转换显示值，修改其他选项时保留原先的复核偏好。
function visibleMode(value) {
  return !props.aiAvailable && value === "jev" ? "direct" : value;
}

function setProfile(scope, mode) {
  const field = props.scene === "verify" ? scope + "_enabled" : "check_" + scope;
  props.draft[field] = mode !== "off";
  props.draft[scope + "_direct_only"] = mode === "direct";
}
</script>

<template>
  <div class="check-modes">
    <label v-if="scene === 'speech'">消息内容
      <select :disabled="disabled" :value="visibleMode(draft.message_mode || 'jev')" @change="draft.message_mode = $event.target.value">
        <option v-for="[mode, label] in modes" :key="mode" :value="mode">{{ label }}</option>
      </select>
    </label>
    <label v-for="[scope, name] in profiles" :key="scope">{{ name }}
      <select :disabled="disabled" :value="visibleMode(profileMode(draft, scope, scene === 'verify'))" @change="setProfile(scope, $event.target.value)">
        <option v-for="[mode, label] in modes" :key="mode" :value="mode">{{ label }}</option>
      </select>
    </label>
  </div>
</template>

<style scoped>
.check-modes { display: grid; gap: 8px; margin: 6px 0; }
.check-modes label { display: flex; align-items: center; justify-content: space-between; gap: 8px; margin: 0; font-size: 14px; }
.check-modes select { width: min(65%, 220px); min-height: 40px; padding: 6px 10px; border: 1px solid #b2c2cd; border-radius: 7px; background: white; color: #173247; }
</style>
