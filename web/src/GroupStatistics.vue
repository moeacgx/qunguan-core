<script setup>
import { computed, nextTick, onBeforeUnmount, ref, watch } from "vue";
import MemberStatistics from "./MemberStatistics.vue";
import StatisticsTrend from "./StatisticsTrend.vue";

const props = defineProps({
  chatId: { type: [String, Number], required: true },
  request: { type: Function, required: true },
});
const periods = { today: "今日", week: "近 7 天", "30d": "近 30 天", month: "本月" };
const period = ref("week");
const category = ref("message");
const section = ref("成员变化");
const report = ref(null);
const selected = ref(0);
const charts = ref(null);
const expanded = ref(false);
const loading = ref(false);
const error = ref("");
let controller;

const days = computed(() => report.value?.days ?? []);
const day = computed(() => days.value[selected.value]);
const details = computed(() => report.value?.details);
const ranks = computed(() => category.value === "message" ? report.value?.message_ranks : report.value?.invite_ranks);
const format = value => value == null ? "—" : value.toLocaleString("zh-CN");
const percent = value => value.toLocaleString("zh-CN", { maximumFractionDigits: 2, signDisplay: "exceptZero" }) + "%";
const clock = time => new Date(time).toLocaleTimeString("zh-CN", { timeZone: report.value.timezone, hour12: false, hour: "2-digit", minute: "2-digit" });
function retention(data) {
  if (!data?.unique_joined || data.retention_interrupted) return "—";
  return (100 * data.retained / data.unique_joined).toFixed(1) + "%";
}
function growth(value) {
  return value > 0 ? "+" + format(value) : format(value);
}
function growthClass(value) {
  if (value > 0) return "positive";
  if (value < 0) return "negative";
}
function activity(d, key) {
  return d.recorded ? d[key] : null;
}

// 每种视图共用一个日期游标。没有采集的日子在图上留空，已记录的零值照常显示。
const sections = {
  成员变化: {
    line: { title: "群人数", unit: "人", read: d => d.member_count },
    bars: { title: "每日净增长", unit: "人次", read: d => activity(d, "net_growth"), signed: true },
    columns: ["群人数", "进群", "退群", "净增"],
    cells: d => [format(d.member_count), format(activity(d, "joined")), format(activity(d, "left")), growth(activity(d, "net_growth"))],
  },
  发言邀请: {
    line: { title: "每日发言", unit: "条", read: d => activity(d, "messages") },
    bars: { title: "已归因邀请", unit: "人次", read: d => activity(d, "invites") },
    columns: ["发言", "邀请"],
    cells: d => [format(activity(d, "messages")), format(activity(d, "invites"))],
  },
  验证结果: {
    line: { title: "验证通过", unit: "次", read: d => d.details?.passed },
    bars: { title: "失败与超时合计", unit: "次", read: d => d.details ? d.details.failed + d.details.timeout : null },
    columns: ["通过", "失败", "超时", "留存率"],
    cells: d => [format(d.details?.passed), format(d.details?.failed), format(d.details?.timeout), retention(d.details)],
  },
  离群原因: {
    line: { title: "主动退群", unit: "人次", read: d => d.details?.voluntary },
    bars: { title: "被动移出", unit: "人次", read: d => d.details?.removed },
    columns: ["主动", "被动", "未知", "合计"],
    cells: d => [format(d.details?.voluntary), format(d.details?.removed), format(d.details?.unknown), format(activity(d, "left"))],
  },
};
const view = computed(() => sections[section.value]);
const lineValues = computed(() => days.value.map(view.value.line.read));
const barValues = computed(() => days.value.map(view.value.bars.read));
const selectedCells = computed(() => view.value.cells(day.value));
const rows = computed(() => days.value.map((d, index) => ({ date: d.date, index, cells: view.value.cells(d) })).reverse());
const periodTotals = computed(() => {
  const activityTotals = days.value.some(d => d.recorded) ? report.value : null;
  const counts = details.value;
  return [
    ["进群", format(activityTotals?.joined)], ["退群", format(activityTotals?.left)],
    ["净增长", growth(activityTotals?.net_growth)], ["验证通过", format(counts?.passed)],
    ["验证失败", format(counts?.failed)], ["验证超时", format(counts?.timeout)],
    ["主动退群", format(counts?.voluntary)], ["被动移出", format(counts?.removed)],
    ["发言条数", format(activityTotals?.messages)], ["邀请人次", format(activityTotals?.invites)],
  ];
});
async function showDay(index) {
  selected.value = index;
  expanded.value = true;
  await nextTick();
  charts.value?.scrollIntoView({ block: "start", behavior: "smooth" });
}

async function load() {
  controller?.abort();
  controller = new AbortController();
  const { signal } = controller;
  const previousDate = day.value?.date;
  loading.value = true;
  error.value = "";
  try {
    const data = await props.request("/api/chats/" + props.chatId + "/statistics?period=" + period.value, { signal });
    if (signal.aborted) return;
    const previousIndex = data.days.findIndex(d => d.date === previousDate);
    selected.value = previousIndex >= 0 ? previousIndex : data.days.length - 1;
    report.value = data;
  } catch (requestError) {
    if (!signal.aborted) error.value = requestError.message;
  } finally {
    if (!signal.aborted) loading.value = false;
  }
}
watch(() => [props.chatId, period.value], () => {
  report.value = null;
  selected.value = 0;
  expanded.value = false;
  load();
}, { immediate: true });
onBeforeUnmount(() => controller?.abort());
</script>

<template>
  <div class="statistics">
    <MemberStatistics v-if="report" :report="report" :loading="loading" @refresh="load" />
    <p v-else-if="loading" role="status">正在读取统计…</p>
    <div v-if="error" class="error" role="alert">
      {{ error }} <button type="button" @click="load">重试</button>
    </div>
    <div class="tabs" role="group" aria-label="统计周期">
      <button v-for="(label, id) in periods" :key="id" :aria-pressed="period === id" type="button" @click="period = id">{{ label }}</button>
    </div>
    <template v-if="report">
      <section ref="charts" class="charts">
        <div class="tabs" role="group" aria-label="统计图表与明细类型">
          <button v-for="(_, name) in sections" :key="name" type="button" :aria-pressed="section === name" @click="section = name">{{ name }}</button>
        </div>
        <StatisticsTrend v-model="selected" :title="view.line.title" :unit="view.line.unit" :days="days" :values="lineValues"
          :live="section === '成员变化' ? report.current_count : null" />
        <StatisticsTrend v-model="selected" :title="view.bars.title" :unit="view.bars.unit" :days="days" :values="barValues" bars :signed="view.bars.signed" />
        <div class="picker">
          <div class="between">
            <button type="button" aria-label="前一天" :disabled="selected === 0" @click="selected--">‹</button>
            <b aria-live="polite">{{ day.date }}<template v-if="section === '成员变化' && day.member_sample_at"> · {{ clock(day.member_sample_at) }} 采样</template></b>
            <button type="button" aria-label="后一天" :disabled="selected === days.length - 1" @click="selected++">›</button>
          </div>
          <div class="figures">
            <div v-for="(label, i) in view.columns" :key="label">
              <small>{{ label }}</small>
              <strong :class="label === '净增' && day.recorded ? growthClass(day.net_growth) : ''">{{ selectedCells[i] }}</strong>
            </div>
          </div>
          <details :open="expanded" @toggle="expanded = $event.target.open">
            <summary>查看当日明细</summary>
            <p v-if="day.member_count != null">
              群人数 {{ format(day.member_count) }} 人
              <template v-if="day.member_change != null">· 较昨日 {{ growth(day.member_change) }} 人</template>
              <template v-if="day.member_percent != null">（{{ percent(day.member_percent) }}）</template>
            </p>
            <p v-else>当天未采集群人数。</p>
            <template v-if="day.recorded">
              <p>进群 {{ day.joined }} · 退群 {{ day.left }} · 净增长 {{ growth(day.net_growth) }}</p>
              <p>发言 {{ day.messages }} 条 · 邀请 {{ day.invites }} 人次</p>
            </template>
            <p v-else>当天暂无群组活动记录。</p>
            <template v-if="day.details">
              <p>通过 {{ day.details.passed }} · 失败 {{ day.details.failed }} · 超时 {{ day.details.timeout }}</p>
              <p>主动退群 {{ day.details.voluntary }} · 被动移出 {{ day.details.removed }} · 未知 {{ day.details.unknown }}</p>
              <p v-if="day.details.retention_interrupted">统计曾暂停，部分成员状态未知，暂无法计算留存率。</p>
              <p v-else-if="day.details.unique_joined">已记录的 {{ day.details.unique_joined }} 名进群成员中，{{ day.details.retained }} 人仍在群，留存率 {{ retention(day.details) }}。</p>
              <small v-if="day.details.partial">当天仅部分时段采集了明细。</small>
            </template>
            <p v-else-if="day.recorded">当天未采集验证、离群原因和留存数据。</p>
          </details>
        </div>
        <small v-if="days.length > 1">点按或横滑图表切换日期。{{ section === '成员变化' ? '折线取每日首次采样，净增长按进退群事件计算。' : '' }}</small>
      </section>

      <section>
        <div class="between"><h2>进退群与验证</h2><small>{{ periods[period] }}</small></div>
        <div class="retention">
          <div class="between"><b>新成员留存率</b><strong>{{ retention(details) }}</strong></div>
          <small v-if="details?.retention_interrupted">统计曾暂停，部分成员状态未知</small>
          <template v-else-if="details?.unique_joined">
            <progress :value="details.retained" :max="details.unique_joined" aria-label="新成员留存率"></progress>
            <small>去重后 {{ details.unique_joined }} 人进过群，{{ details.retained }} 人仍在群</small>
          </template>
          <small v-else>{{ !details || details.partial ? "缺少入群明细" : "暂无新成员" }}</small>
        </div>
        <div class="counts">
          <div v-for="[label, value] in periodTotals" :key="label" class="between">{{ label }} <b>{{ value }}</b></div>
        </div>
        <small v-if="details">离群原因未知 {{ details.unknown }} 人次</small>
        <small v-if="details?.partial">部分旧记录缺少明细，验证、离群原因和留存仅按已采集的数据计算。</small>
      </section>

      <section>
        <div class="between"><h2>每日明细</h2><small>点日期查看图表</small></div>
        <div class="tabs" role="group" aria-label="每日明细类型">
          <button v-for="(_, name) in sections" :key="name" type="button" :aria-pressed="section === name" @click="section = name">{{ name }}</button>
        </div>
        <div class="daily-table">
          <table :aria-label="'每日' + section">
            <thead><tr><th>日期</th><th v-for="label in view.columns" :key="label">{{ label }}</th></tr></thead>
            <tbody>
              <tr v-for="row in rows" :key="row.date" :class="{ selected: selected === row.index }">
                <td><button type="button" :aria-label="row.date + ' 详情'" @click="showDay(row.index)">{{ row.date.slice(5) }}</button></td>
                <td v-for="(value, i) in row.cells" :key="i">{{ value }}</td>
              </tr>
            </tbody>
          </table>
        </div>
        <small>按北京时间统计，保留最近 93 天。「—」表示未采集或暂无法计算。</small>
      </section>

      <section>
        <div class="between"><h2>群内排行</h2><small>{{ periods[period] }}</small></div>
        <div class="tabs" role="group" aria-label="排行类型">
          <button type="button" :aria-pressed="category === 'message'" @click="category = 'message'">发言排行</button>
          <button type="button" :aria-pressed="category === 'invite'" @click="category = 'invite'">邀请排行</button>
        </div>
        <ol v-if="ranks?.length" class="ranking">
          <li v-for="rank in ranks" :key="rank.user_id">
            <div class="between"><span>{{ rank.name }} <small>{{ rank.user_id }}</small></span><b>{{ rank.count }} {{ category === 'message' ? '条' : '人次' }}</b></div>
          </li>
        </ol>
        <small v-else>这个周期还没有排行数据。</small>
      </section>
    </template>
    <details>
      <summary>这些数字怎么算？</summary>
      <p>今日增长、周期增长分别用当前人数减去今天、周期首日的首次采样人数。增长率按周期首日人数计算。</p>
      <p>净增长是进群人次减去退群人次，包含老成员离群，排除机器人。邀请只统计 Telegram 能确认邀请人的记录。</p>
      <p>留存按账号去重，按最后一次进退群记录判断是否仍在群。退群后重新加入和在群禁言的成员都算留存。</p>
      <p>验证按结束日期记一次，通过含管理员放行。答错次数用尽记失败，超过时限记超时。</p>
      <p>本人离开记主动，被踢或封禁导致离群记被动。验证超时被踢会同时计入超时和被动移出，退群只计一次。</p>
    </details>
  </div>
</template>

<style scoped>
.statistics { display: grid; grid-template-columns: minmax(0, 1fr); gap: 14px; font-variant-numeric: tabular-nums; }
.statistics section { display: grid; grid-template-columns: minmax(0, 1fr); gap: 12px; }
.statistics section + section { border-top: 1px solid var(--line); padding-top: 16px; }
.statistics h2 { margin: 0; font-size: 16px; }
.statistics small { font-size: 12px; }
.between { display: flex; align-items: center; justify-content: space-between; gap: 6px; }
.tabs { display: flex; background: var(--surface); border-radius: 10px; padding: 3px; gap: 2px; }
.tabs button { flex: 1; min-width: 0; padding: 6px 0; font-size: 13px; font-weight: 500; color: var(--sub); background: transparent; }
.tabs button[aria-pressed=true] { color: var(--blue); background: var(--paper); box-shadow: 0 1px 5px #326a9a20; border-radius: 7px; font-weight: 650; }
.charts { scroll-margin-top: 10px; }
.picker { border: 1px solid var(--line); border-radius: 11px; overflow: hidden; font-size: 13px; }
.picker > .between { background: var(--surface); padding: 2px 6px; }
.picker button { font-size: 20px; padding: 0 12px; background: transparent; }
.figures { display: flex; text-align: center; padding: 10px 4px; }
.figures > div { flex: 1; overflow-wrap: anywhere; }
.figures strong { font-size: 15px; }
.positive { color: #087753; }
.negative { color: #bc3846; }
.statistics details { margin: 0; border-top: 1px solid var(--line); padding-top: 12px; }
.statistics .picker details { padding: 10px 12px; }
.statistics details p { margin-top: 7px; color: var(--sub); font-size: 13px; }
.retention { padding: 12px; border-radius: 11px; background: var(--surface); }
.retention strong { font-size: 19px; color: var(--blue); }
progress { display: block; margin: 7px 0; width: 100%; accent-color: var(--blue); height: 8px; }
.counts { display: grid; grid-template-columns: repeat(2, minmax(0, 1fr)); gap: 9px 16px; font-size: 13px; }
.counts > div { flex-wrap: wrap; border-bottom: 1px solid var(--line); padding-bottom: 6px; }
.counts b { font-size: 15px; }
.daily-table, .ranking { max-height: 18rem; overflow: auto; }
table { width: 100%; border-collapse: collapse; text-align: right; font-size: 13px; }
td, th { padding: 5px 4px; border-bottom: 1px solid var(--line); white-space: nowrap; }
th { position: sticky; top: 0; color: var(--sub); font-weight: 500; background: var(--paper); }
td:first-child, th:first-child { text-align: left; }
.daily-table button { padding: 4px 2px; background: transparent; }
.selected { background: var(--tint); }
.ranking { margin: 0; padding-left: 1.8rem; }
.ranking li { border-bottom: 1px solid var(--line); padding: 7px 3px; overflow-wrap: anywhere; }
.ranking b { white-space: nowrap; }
@media (max-width: 350px) {
  .tabs button { font-size: 12px; }
  .counts { gap: 7px 10px; }
}
</style>
