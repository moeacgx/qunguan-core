<script setup>
import { computed, onBeforeUnmount, ref, watch } from "vue";

const props = defineProps({
  chatId: { type: [String, Number], required: true },
  request: { type: Function, required: true },
});
const period = ref("week");
const category = ref("message");
const sections = [
  { name: "进退群", columns: ["进群", "退群", "净增长", "留存率"] },
  { name: "验证结果", columns: ["通过", "失败", "超时"] },
  { name: "离群原因", columns: ["主动", "被动", "未知", "合计"] },
  { name: "发言邀请", columns: ["发言", "邀请"] },
];
const section = ref(sections[0]);
const expanded = ref("");
const report = ref(null);
const details = computed(() => report.value?.details);
const days = computed(() => report.value ? [...report.value.days].reverse() : []);
const loading = ref(false);
const error = ref("");
let generation = 0;
let controller;
const ranks = computed(() => category.value === "message" ? report.value?.message_ranks : report.value?.invite_ranks);

function retention(data) {
  if (!data?.unique_joined || data.retention_interrupted) return "—";
  return (100 * data.retained / data.unique_joined).toFixed(1) + "%";
}

function growth(value) {
  return value > 0 ? "+" + value : value;
}

function growthClass(value) {
  if (value > 0) return "positive";
  if (value < 0) return "negative";
}

async function load() {
  const requestGeneration = ++generation;
  controller?.abort();
  controller = new AbortController();
  loading.value = true;
  error.value = "";
  expanded.value = "";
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
      <div class="statistics-totals" aria-live="polite">
        <div>
          净增长
          <strong :class="growthClass(report.net_growth)">{{ growth(report.net_growth) }}</strong>
          <small>进 {{ report.joined }} · 退 {{ report.left }}</small>
        </div>
        <div>
          新成员留存率
          <strong>{{ retention(details) }}</strong>
          <small v-if="details?.retention_interrupted">统计曾暂停，状态不全</small>
          <small v-else-if="details?.unique_joined">{{ details.retained }} / {{ details.unique_joined }} 人仍在群</small>
          <small v-else-if="!details || details.partial">缺少入群明细</small>
          <small v-else>暂无新成员</small>
        </div>
      </div>
      <div class="statistics-counts">
        <span>验证通过 <b>{{ details?.passed ?? "—" }}</b></span>
        <span>失败 / 超时 <b>{{ details?.failed ?? "—" }} / {{ details?.timeout ?? "—" }}</b></span>
        <span>主动退群 <b>{{ details?.voluntary ?? "—" }}</b></span>
        <span>被动移出 <b>{{ details?.removed ?? "—" }}</b></span>
      </div>
      <div>
        <small>离群原因未知 {{ details?.unknown ?? "—" }} 人次 · 发言 {{ report.messages }} 条 · 已归因邀请 {{ report.invites }} 人次</small>
        <p v-if="!report.enabled" class="hint">群组统计已关闭，仅显示已记录的数据。</p>
        <p v-if="details?.partial" class="hint">部分旧记录缺少明细，验证、离群原因和留存仅按已采集的数据计算。</p>
        <details>
          <summary>这些数字怎么算？</summary>
          <p>净增长为进群人次减去退群人次，包含老成员离群。</p>
          <p>留存按账号去重，统计所选日期内进过群的人中，按最后一次进退群记录仍在群的比例。退群后重新加入、仍在群内被禁言的成员都算留存。</p>
          <p>验证按结束日期记一次，通过含管理员放行。答错次数用尽记失败，超过时限记超时。</p>
          <p>本人离开记主动，管理员或机器人踢出、封禁导致离群记被动，无法判断的记未知。验证超时被踢会同时计入超时和被动移出，退群只计一次。</p>
        </details>
      </div>

      <div class="statistics-daily">
        <div class="row"><b>每日明细</b><small>点日期看详情</small></div>
        <div class="choices" role="group" aria-label="明细类型">
          <button v-for="item in sections" :key="item.name" type="button"
            :aria-pressed="section.name === item.name" @click="section = item">{{ item.name }}</button>
        </div>
        <div class="statistics-table">
          <table :aria-label="'每日' + section.name">
            <thead>
              <tr><th>日期</th><th v-for="column in section.columns" :key="column">{{ column }}</th></tr>
            </thead>
            <tbody>
              <template v-for="day in days" :key="day.date">
                <tr :class="{ selected: expanded === day.date }">
                  <td>
                    <button v-if="day.recorded" type="button" :aria-expanded="expanded === day.date"
                      :aria-label="day.date + ' 详情'" @click="expanded = expanded === day.date ? '' : day.date">
                      {{ day.date.slice(5) }}
                    </button>
                    <span v-else>{{ day.date.slice(5) }}</span>
                  </td>
                  <td v-if="!day.recorded" :colspan="section.columns.length">暂无记录</td>
                  <template v-else-if="section.name === '进退群'">
                    <td>{{ day.joined }}</td><td>{{ day.left }}</td>
                    <td :class="growthClass(day.net_growth)">{{ growth(day.net_growth) }}</td>
                    <td>{{ retention(day.details) }}</td>
                  </template>
                  <template v-else-if="section.name === '验证结果'">
                    <td>{{ day.details?.passed ?? "—" }}</td>
                    <td>{{ day.details?.failed ?? "—" }}</td>
                    <td>{{ day.details?.timeout ?? "—" }}</td>
                  </template>
                  <template v-else-if="section.name === '离群原因'">
                    <td>{{ day.details?.voluntary ?? "—" }}</td>
                    <td>{{ day.details?.removed ?? "—" }}</td>
                    <td>{{ day.details?.unknown ?? "—" }}</td>
                    <td>{{ day.left }}</td>
                  </template>
                  <template v-else><td>{{ day.messages }}</td><td>{{ day.invites }}</td></template>
                </tr>
                <tr v-if="expanded === day.date">
                  <td class="day-detail" :colspan="section.columns.length + 1">
                    <div class="row"><b>{{ day.date }}</b><button type="button" @click="expanded = ''">收起</button></div>
                    <p>进群 {{ day.joined }} 次，退群 {{ day.left }} 次，净增长 {{ growth(day.net_growth) }}</p>
                    <template v-if="day.details">
                      <p v-if="day.details.retention_interrupted">统计曾暂停，部分成员的在群状态未知，暂无法计算留存率。</p>
                      <template v-else-if="day.details.unique_joined">
                        <progress :value="day.details.retained" :max="day.details.unique_joined" aria-label="新成员留存率"></progress>
                        <p>已采集入群明细的 {{ day.details.unique_joined }} 人中，仍在群 {{ day.details.retained }} 人，留存率 <b>{{ retention(day.details) }}</b>。</p>
                      </template>
                      <p v-else-if="day.details.partial">缺少入群明细，暂无法计算留存率。</p>
                      <p v-else>当天未记录到新成员，留存率暂不可用。</p>
                      <p>验证通过 {{ day.details.passed }} · 失败 {{ day.details.failed }} · 超时 {{ day.details.timeout }}</p>
                      <p>主动退群 {{ day.details.voluntary }} · 被动移出 {{ day.details.removed }} · 未知 {{ day.details.unknown }}</p>
                      <small v-if="day.details.partial">当天仅部分时段采集了明细。</small>
                    </template>
                    <p v-else>当天未采集验证、离群原因和留存数据。</p>
                  </td>
                </tr>
              </template>
            </tbody>
          </table>
        </div>
        <small class="hint">按北京时间统计，保留最近 93 天。「—」表示未采集或暂无法计算。</small>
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
      <small v-if="category === 'invite'">邀请仅统计 Telegram 能确认邀请人的入群事件。</small>
    </template>
  </div>
</template>

<style scoped>
.statistics { display: grid; grid-template-columns: minmax(0, 1fr); gap: .75rem; font-variant-numeric: tabular-nums; }
.statistics-totals, .statistics-counts { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); }
.statistics-totals { padding: 12px; background: var(--tint); border-radius: 11px; }
.statistics-totals > div + div { padding-left: 12px; border-left: 1px solid #a9c7ee88; }
.statistics-totals strong { display: block; font-size: 25px; color: var(--blue); }
.statistics-totals .positive, .positive { color: #087538; }
.statistics-totals .negative, .negative { color: #b83c49; }
.statistics-counts { gap: 9px 14px; }
.statistics-counts span { display: flex; flex-wrap: wrap; justify-content: space-between; gap: 4px; border-bottom: 1px solid var(--line); padding-bottom: 6px; }
.statistics details p { margin-top: 8px; color: var(--sub); font-size: 13px; }
.statistics-daily .row { justify-content: space-between; margin: 0; }
.statistics-daily .choices { display: grid; grid-template-columns: repeat(4, minmax(0, 1fr)); }
.statistics-ranking { max-height: 22rem; overflow: auto; padding-left: 1.8rem; }
.statistics-ranking li { padding: .4rem; overflow-wrap: anywhere; }
.statistics-ranking strong { margin-left: .75rem; }
.statistics-ranking small { opacity: .7; }
.statistics-table { overflow-x: auto; }
table { width: 100%; border-collapse: collapse; text-align: right; font-size: 13px; }
td, th { padding: 5px 4px; border-bottom: 1px solid var(--line); white-space: nowrap; }
th { color: var(--sub); font-weight: 500; }
td:first-child, th:first-child { text-align: left; }
.statistics-table button { padding: 5px 2px; background: transparent; }
.selected { background: var(--tint); }
.day-detail { padding: 10px; white-space: normal; background: var(--surface); }
.day-detail p { margin: 5px 0; }
progress { width: 100%; accent-color: var(--blue); height: 8px; }
</style>
