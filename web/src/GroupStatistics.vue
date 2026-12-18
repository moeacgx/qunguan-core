<script setup>
import { computed, onBeforeUnmount, ref, watch } from "vue";

const props = defineProps({
  chatId: { type: [String, Number], required: true },
  request: { type: Function, required: true },
});
const period = ref("week");
const category = ref("message");
const report = ref(null);
const loading = ref(false);
const error = ref("");
let generation = 0;
let controller;
const ranks = computed(() => category.value === "message" ? report.value?.message_ranks : report.value?.invite_ranks);

async function load() {
  const requestGeneration = ++generation;
  controller?.abort();
  controller = new AbortController();
  loading.value = true;
  error.value = "";
  report.value = null;
  try {
    const data = await props.request(`/api/chats/${props.chatId}/statistics?period=${period.value}`, { signal: controller.signal });
    if (generation === requestGeneration) report.value = data;
  } catch (requestError) {
    if (generation === requestGeneration) error.value = requestError.message;
  } finally {
    if (generation === requestGeneration) loading.value = false;
  }
}
watch(() => [props.chatId, period.value], load, { immediate: true });
onBeforeUnmount(() => {
  generation++;
  controller?.abort();
});
</script>

<template>
  <div class="statistics">
    <div class="row">
      <label>统计周期
        <select v-model="period">
          <option value="today">今日</option>
          <option value="week">最近 7 天</option>
          <option value="month">本月</option>
        </select>
      </label>
      <button type="button" class="btn-secondary" :disabled="loading" @click="load">刷新统计</button>
    </div>
    <p v-if="loading" role="status">正在读取统计…</p>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <template v-if="report">
      <div class="statistics-totals">
        <span>发言 <strong>{{ report.messages }}</strong> 条</span>
        <span>已归因邀请 <strong>{{ report.invites }}</strong> 人</span>
        <span>进群 <strong>{{ report.joined }}</strong> 人</span>
        <span>退群 <strong>{{ report.left }}</strong> 人</span>
      </div>
      <label>排行类型
        <select v-model="category">
          <option value="message">发言排行</option>
          <option value="invite">邀请排行</option>
        </select>
      </label>
      <ol v-if="ranks?.length" class="statistics-ranking">
        <li v-for="rank in ranks" :key="rank.user_id">
          <span>{{ rank.name }} <small>({{ rank.user_id }})</small></span>
          <strong>{{ rank.count }}</strong>
        </li>
      </ol>
      <p v-else class="hint">这个周期还没有排行数据。</p>
      <div class="statistics-table">
        <table>
          <caption>每日发言与进退群</caption>
          <thead><tr><th>日期</th><th>发言</th><th>邀请</th><th>进群</th><th>退群</th></tr></thead>
          <tbody>
            <tr v-for="day in report.days" :key="day.date">
              <td>{{ day.date }}</td>
              <template v-if="day.recorded"><td>{{ day.messages }}</td><td>{{ day.invites }}</td><td>{{ day.joined }}</td><td>{{ day.left }}</td></template>
              <td v-else colspan="4">暂无记录</td>
            </tr>
          </tbody>
        </table>
      </div>
      <p class="hint">时区为 {{ report.timezone }}。统计开启后收到的事件，保留最近 93 天。邀请排行使用 Telegram 提供的邀请人。</p>
    </template>
  </div>
</template>

<style scoped>
.statistics { display: grid; gap: 1rem; }
.statistics-totals { display: flex; flex-wrap: wrap; gap: 1rem; }
.statistics-ranking { max-height: 22rem; overflow: auto; padding-left: 1.8rem; }
.statistics-ranking li { padding: .4rem; overflow-wrap: anywhere; }
.statistics-ranking strong { margin-left: .75rem; }
.statistics-ranking small { opacity: .7; }
.statistics-table { overflow-x: auto; }
table { width: 100%; border-collapse: collapse; text-align: left; }
caption { text-align: left; margin-bottom: .5rem; }
td, th { padding: .55rem; border-bottom: 1px solid var(--border, #dce1e7); white-space: nowrap; }
</style>
