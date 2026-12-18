<script setup>
import { computed, onBeforeUnmount, onMounted, ref } from "vue";

const props = defineProps({
  chatId: { type: [String, Number], required: true },
  request: { type: Function, required: true },
});
const emit = defineEmits(["back", "applying"]);
const steps = { fields: "选配置", targets: "选目标群", preview: "预览差异", result: "应用结果" };
const draft = ref(null);
const pending = ref("");
const error = ref("");
const stale = ref(false);
const search = ref("");
const area = ref(null);
const controller = new AbortController();
const sections = computed(() => {
  const groups = new Map();
  for (const field of draft.value?.fields || []) {
    if (!groups.has(field.group)) groups.set(field.group, []);
    groups.get(field.group).push(field);
  }
  return Array.from(groups, ([title, fields]) => ({ title, fields, count: fields.filter(f => f.selected).length }));
});
const selectedFields = computed(() => draft.value?.fields.filter(f => f.selected) || []);
const hasLists = computed(() => selectedFields.value.some(f => f.list));
const selectedGroups = computed(() => draft.value?.targets.filter(t => t.selected) || []);
const matches = computed(() => {
  const term = search.value.trim().toLowerCase();
  return (draft.value?.targets || []).filter(t => t.title.toLowerCase().includes(term) || String(t.id).includes(term));
});
const available = computed(() => matches.value.filter(t => t.allowed));
const changes = group => (group.changes || []).filter(c => c.selected && !c.reason);
const groupsToApply = computed(() => selectedGroups.value.filter(t => !t.reason && changes(t).length));
const count = computed(() => groupsToApply.value.reduce((total, t) => total + changes(t).length, 0));
const applied = computed(() => selectedGroups.value.filter(t => t.applied > 0).length);
const locked = computed(() => !!pending.value || stale.value);

async function send(action, key = "", target = 0) {
  if (pending.value || (stale.value && action !== "open")) return;
  pending.value = action;
  error.value = "";
  if (action === "apply") emit("applying", true);
  const current = draft.value;
  try {
    const next = await props.request("/api/chats/" + props.chatId + "/clone", {
      method: "POST", signal: controller.signal,
      body: JSON.stringify({ action, revision: current?.revision || "", key, target }),
    });
    if (!next.revision || !Object.hasOwn(steps, next.stage) || !Array.isArray(next.fields) || !Array.isArray(next.targets)) {
      throw new Error("未能读取克隆进度，请重新同步。");
    }
    draft.value = next;
    if (action === "open" || action === "search" || current?.stage !== next.stage) search.value = next.search;
    stale.value = false;
    if (current && current.stage !== next.stage) area.value?.scrollIntoView({ block: "start" });
  } catch (err) {
    if (controller.signal.aborted) return;
    stale.value = err.status === 409 || err.status === 403 || !err.status || action === "apply";
    error.value = err.status === 409 ? "另一端的选择或来源配置已更新，请同步进度后核对。" : err.message;
    if (action === "apply" && !err.status) error.value = "暂时无法确认结果，请同步进度查看各群状态。";
  } finally {
    pending.value = "";
    if (action === "apply") emit("applying", false);
  }
}

async function selectMatches() {
  if (search.value.trim() !== draft.value.search) await send("search", search.value.trim());
  if (!error.value && !stale.value && draft.value.stage === "targets") await send("all");
}
function resume() {
  if (!document.hidden && !pending.value) send("open");
}
onMounted(() => {
  send("open");
  document.addEventListener("visibilitychange", resume);
});
onBeforeUnmount(() => {
  document.removeEventListener("visibilitychange", resume);
  controller.abort();
});
</script>

<template>
  <section ref="area" class="sheet clone" :aria-busy="!!pending">
    <div class="line">
      <button class="mini-back" type="button" :disabled="!!pending" @click="emit('back')">‹ 返回群设置</button>
      <button type="button" class="mini-back" :disabled="!!pending" @click="send('open')">同步进度</button>
    </div>
    <p v-if="error" class="error" role="alert">{{ error }}</p>
    <p v-if="!draft && pending" role="status">读取来源群配置…</p>
    <template v-if="draft">
      <p class="sub">从 {{ draft.title }} 的已保存设置复制 · 与 Bot 私聊共享进度</p>
      <ol class="steps" aria-label="克隆进度">
        <li v-for="(label, step) in steps" :key="step" :aria-current="draft.stage === step ? 'step' : undefined">{{ label }}</li>
      </ol>
      <template v-if="draft.stage === 'fields'">
        <div class="line">
          <b>已选 {{ selectedFields.length }} 项</b>
          <div><button type="button" class="mini-back" :disabled="locked" @click="send('common')">常用项</button>
          <button type="button" class="mini-back" :disabled="locked" @click="send('clear')">清空</button></div>
        </div>
        <details v-for="(section, index) in sections" :key="section.title" :open="index === 0">
          <summary>{{ section.title }} <small>{{ section.count }} / {{ section.fields.length }}</small></summary>
          <button type="button" class="mini-back section-action" :disabled="locked" @click="send('section', section.title)">
            {{ section.count === section.fields.length ? '取消本类' : '选中本类' }}
          </button>
          <label v-for="field in section.fields" :key="field.key" class="choice">
            <input type="checkbox" :checked="field.selected" :disabled="locked" @click.prevent="send('field',field.key)" />
            <span>{{ field.label }}<small>{{ field.value }}</small></span>
          </label>
        </details>
        <div v-if="hasLists" class="line option-mode">
          <label for="clone-mode">词表与自定义规则</label>
          <select id="clone-mode" :value="draft.replace ? 'replace' : 'merge'" :disabled="locked" @change="send('list-mode',$event.target.value)">
            <option value="merge">合并去重</option><option value="replace">覆盖目标列表</option>
          </select>
        </div>
        <p class="sub">白名单、指定频道、管理权限、成员资料和历史记录由各群独立维护。</p>
      </template>
      <template v-else-if="draft.stage === 'targets'">
        <input type="search" v-model="search" maxlength="64" placeholder="搜索群名或群 ID" aria-label="搜索目标群" :disabled="locked" @keyup.enter="send('search', search.trim())" />
        <div class="line"><b>已选 {{ selectedGroups.length }} 个群</b>
          <button type="button" class="mini-back" :disabled="locked || !available.length" @click="selectMatches">{{ available.length && available.every(t => t.selected) ? '取消全选' : '全选匹配群' }}</button>
        </div>
        <p v-if="!matches.length" class="sub">没有匹配的其他群组。</p>
        <label v-for="target in matches" :key="target.id" class="choice">
          <input type="checkbox" :checked="target.selected" :disabled="locked || !target.allowed" @click.prevent="send('target','',target.id)" />
          <span>{{ target.title }}<small>{{ target.id }} · {{ target.kind === 'supergroup' ? '超级群' : '普通群' }}{{ target.allowed ? '' : ' · 仅可查看' }}</small></span>
        </label>
      </template>
      <template v-else-if="draft.stage === 'preview'">
        <p>取消某一项，只影响对应的群。</p>
        <p v-if="hasLists" :class="draft.replace ? 'warn' : 'sub'">{{ draft.replace ? '选中的词表和审核规则将覆盖目标列表，包括空列表。' : '词表与审核规则将合并去重，已有条目保留原顺序。' }}</p>
        <article v-for="target in selectedGroups" :key="target.id">
          <div class="line head"><b>{{ target.title }}<small>{{ target.id }}</small></b><span>{{ changes(target).length }} 项</span></div>
          <p v-if="target.reason" class="reason">{{ target.reason }}</p>
          <label v-for="change in target.changes" :key="change.key" class="choice">
            <input type="checkbox" :checked="change.selected" :disabled="locked || !!change.reason" @click.prevent="send('change',change.key,target.id)" />
            <span>{{ change.label }}<small v-if="change.reason">{{ change.reason }}</small>
              <small v-else>{{ change.before }} → <strong>{{ change.after }}</strong></small>
            </span>
          </label>
        </article>
        <p v-if="!count" class="sub">当前没有待应用的变更。</p>
      </template>
      <template v-else>
        <h2>已应用 {{ applied }} 群，跳过 {{ selectedGroups.length - applied }} 群</h2>
        <details v-for="target in selectedGroups" :key="target.id" :open="!!target.reason">
          <summary>{{ target.title }} · {{ target.applied ? '已应用 ' + target.applied + ' 项' : '已跳过' }}</summary>
          <p class="reason" v-if="target.reason">{{ target.reason }}</p>
          <div class="choice" v-for="change in target.changes" :key="change.key">
            <span>{{ change.label }}<small>{{ change.reason || (!change.selected ? '保留原设置' : target.applied ? change.after : '已跳过') }}</small></span>
          </div>
        </details>
      </template>
      <footer class="line">
        <button v-if="['targets','preview'].includes(draft.stage)" type="button" class="btn-secondary" :disabled="locked" @click="send('back')">上一步</button>
        <button v-if="draft.stage === 'fields'" type="button" class="btn-primary" :disabled="locked || !selectedFields.length" @click="send('targets')">{{ pending === 'targets' ? '核对权限中…' : '选择目标群 →' }}</button>
        <button v-if="draft.stage === 'targets'" type="button" class="btn-primary" :disabled="locked || !selectedGroups.length" @click="send('preview')">{{ pending === 'preview' ? '读取差异…' : '预览 ' + selectedGroups.length + ' 个群的差异' }}</button>
        <button v-if="draft.stage === 'preview'" type="button" class="btn-primary" :disabled="locked || !count" @click="send('apply')">{{ pending === 'apply' ? '应用中…' : '一键应用 · ' + groupsToApply.length + ' 群 ' + count + ' 项' }}</button>
        <button v-if="draft.stage === 'result'" type="button" class="btn-primary" :disabled="locked" @click="send('reset')">重新克隆</button>
      </footer>
    </template>
  </section>
</template>

<style scoped>
.clone { display: grid; gap: 12px; overflow-wrap: anywhere; color: inherit; }
.clone :is(p, h1, h2, ol) { margin: 0; }
.clone .line { display: flex; align-items: center; justify-content: space-between; gap: 8px; flex-wrap: wrap; }
.clone .steps { display: flex; padding: 0; list-style: none; }
.steps li { flex: 1; text-align: center; font-size: 13px; padding: 9px 0; color: #61738a; border-bottom: 2px solid #e5e9ef; }
.steps [aria-current] { font-weight: 700; color: var(--blue, #1479b4); border-color: currentColor; }
.clone details, .clone article { border: 1px solid #dfe5eb; border-radius: 12px; overflow: hidden; min-width: 0; }
.clone summary, .clone .head { padding: 12px; background: var(--surface,#f4f7fa); font-weight: 600; cursor: pointer; }
.clone summary small { float: right; }
.clone .section-action { margin: 4px 8px; }
.clone .choice { margin: 0; display: flex; gap: 12px; align-items: center; border-top: 1px solid #edf1f7; padding: 12px; min-height: 46px; cursor: pointer; }
.clone .choice span { flex: 1; min-width: 0; white-space: pre-line; }
.clone .choice:has(:disabled:not(:checked)) { color: #697587; }
.clone .choice input { margin: 0; width: 19px; height: 19px; flex: none; accent-color: var(--blue, #1479b4); }
.clone small,.clone .sub { display: block; font-size: 13px; font-weight: 400; color: #62748a; line-height: 1.55; }
.clone strong { color: var(--blue, #1479b4); }
.clone .reason { padding: 10px 12px; }
.clone .warn { color: #864405; background: #fff2dc; border-radius: 10px; padding: 10px; }
.clone .option-mode select { width: auto; }
.clone footer { position: sticky; bottom: 0; background: var(--paper, white); padding: 10px 0 max(10px, env(safe-area-inset-bottom)); border-top: 1px solid #e5e9ef; }
.clone footer .btn-primary { flex: 1; }
.clone button:disabled { opacity: .55; cursor: default; }
@media (max-width: 420px) { .clone footer button { padding: 10px 12px; } .clone .steps li { font-size: 12px; } }
</style>
