<script setup>
import { computed, onBeforeUnmount, ref, watch } from "vue";

const props = defineProps({
  chatId: { type: [String, Number], required: true },
  request: { type: Function, required: true },
});
const days = ref(7);
const report = ref(null);
const error = ref("");
const loading = ref(false);
const maximum = computed(() => Math.max(1, ...(report.value?.days || []).map(day => day.count ?? 0)));
let generation = 0;
let controller;
async function load() {
  const requestGeneration = ++generation;
  controller?.abort();
  controller = new AbortController();
  report.value = null;
  error.value = "";
  loading.value = true;
  try {
    const data = await props.request(`/api/chats/${props.chatId}/member-statistics?days=${days.value}`, { signal: controller.signal });
    if (generation === requestGeneration) report.value = data;
  } catch (requestError) {
    if (generation === requestGeneration) error.value = requestError.message;
  } finally {
    if (generation === requestGeneration) loading.value = false;
  }
}
watch(() => [props.chatId, days.value], load, { immediate: true });
onBeforeUnmount(() => {
  generation++;
  controller?.abort();
});
</script>

<template>
  <div class="members-statistics">
    <div class="row">
      <label>统计周期
        <select v-model.number="days"><option :value="7">最近 7 天</option><option :value="30">最近 30 天</option></select>
      </label>
      <button type="button" class="btn-secondary" :disabled="loading" @click="load">刷新人数</button>
    </div>
    <p v-if="loading" role="status">正在读取人数…</p>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <template v-if="report">
      <div class="member-trend" role="img" aria-label="每日群人数柱状图，详细人数见下方日期列表">
        <div v-for="day in report.days" :key="day.date" class="member-column" :title="`${day.date} · ${day.count ?? '未采集'}`">
          <div class="member-bar" :class="{ missing: day.count === null }" :style="{ height: day.count === null ? '6px' : `${Math.max(1, day.count / maximum * 100)}%` }"></div>
        </div>
      </div>
      <div class="member-dates"><span>{{ report.days[0]?.date }}</span><span>{{ report.days.at(-1)?.date }}</span></div>
      <ol class="member-samples">
        <li v-for="day in report.days" :key="day.date">
          <time>{{ day.date }}</time>
          <span v-if="day.count === null">未采集</span>
          <span v-else>{{ day.count }} 人 <small v-if="day.change !== null">（较昨日 {{ day.change > 0 ? '+' : '' }}{{ day.change }}<template v-if="day.percent != null">，{{ day.percent.toFixed(1) }}%</template>）</small></span>
        </li>
      </ol>
    </template>
    <p class="hint">时区 Asia/Shanghai。开启后每分钟检查，每日保存首次成功查询的人数。缺少采集的日期显示“未采集”，保留最近 93 天。</p>
  </div>
</template>

<style scoped>
.members-statistics { display: grid; gap: .75rem; }
.member-trend { height: 150px; display: flex; align-items: flex-end; gap: 5px; border-bottom: 1px solid var(--border, #dce1e7); padding-top: 1rem; }
.member-column { height: 100%; flex: 1; display: flex; align-items: flex-end; min-width: 0; }
.member-bar { width: 100%; background: var(--primary, #206bc4); border-radius: 3px 3px 0 0; }
.member-bar.missing { background: transparent; border: 1px dashed var(--border, #aeb8c6); }
.member-dates, .member-samples li { display: flex; justify-content: space-between; gap: .75rem; }
.member-dates { font-size: .75rem; opacity: .7; }
.member-samples { list-style: none; padding: 0; max-height: 15rem; overflow: auto; margin: 0; }
.member-samples li { padding: .45rem 0; font-size: .875rem; flex-wrap: wrap; }
.member-samples small { opacity: .7; }
</style>
