<script setup>
import { computed, onMounted, onUnmounted, ref } from "vue";
import WorkspaceDefaults from "./WorkspaceDefaults.vue";
import WorkspaceSystem from "./WorkspaceSystem.vue";
import WorkspaceIcon from "./WorkspaceIcon.vue";
import PlatformSecurity from "./PlatformSecurity.vue";
import "./workspace.css";

const props = defineProps({ api: {type: Function, required: true}, logoutError: String });
const emit = defineEmits(["logout"]);
const sections = [
  ["dashboard", "平台总览", "总览"], ["system", "全局设置", "全局"],
  ["defaults", "新群默认模板", "模板"], ["groups", "接入管理", "接入"],
  ["audit", "操作记录", "记录"], ["security", "后台安全", "安全"],
];
function readPage() {
  return sections.find(item => item[0] === location.hash.slice(1))?.[0] || "dashboard";
}
const page = ref(readPage());
const title = computed(() => sections.find(item => item[0] === page.value)[1]);
const data = ref(null), draft = ref({}), error = ref(""), notice = ref("");
const busy = ref(false), refreshing = ref(false), review = ref(false);
const query = ref(""), filter = ref("all"), detail = ref(null);
const active = computed(() => data.value.entries.filter(e => !e.removed));
const groups = computed(() => active.value.filter(e => e.type !== "channel"));
const channels = computed(() => active.value.length - groups.value.length);
const matches = computed(() => data.value.entries.filter(e => {
  if (filter.value === "removed" ? !e.removed : e.removed) return false;
  if (filter.value === "channel" && e.type !== "channel") return false;
  if (filter.value === "group" && e.type === "channel") return false;
  return `${e.title} ${e.id}`.toLowerCase().includes(query.value.trim().toLowerCase());
}));
const fields = [
  ["pause_joins", "允许新群和频道接入", "暂停后，已接入的群和频道继续运行。"],
  ["pause_ai", "允许 JEV 审核", "暂停时保留群内设置，继续使用直接规则。"],
  ["pause_revival", "开放复活小游戏", "仅允许已启用此功能的群使用。"],
];
const changes = computed(() => fields.filter(([key]) => data.value?.policy[key] !== draft.value[key]));
const badges = { bot_joined: "机器人已接入", bot_removed: "机器人已移除", bot_permissions: "机器人权限变更" };
const reviewNames = {
  join_request: "入群申请", rule_match: "规则命中", nickname: "昵称", bio: "个人简介",
  ad: "广告", mute_decision: "禁言判定", keyword: "关键词", rate_limit: "发言限速",
  spam: "反垃圾", message: "发言检查",
};
const reviewCounts = computed(() => Object.entries(data.value?.review_kinds || {}).sort((a, b) => b[1] - a[1]));
const displayTime = date => new Date(date).toLocaleString("zh-CN",{month:"2-digit",day:"2-digit",hour:"2-digit",minute:"2-digit"});
function aiStatus(e) {
  if (e.removed) return "已移除";
  if (!e.ai) return "群内关闭";
  if (data.value.policy.pause_ai) return "平台暂停";
  return e.ai_active ? "已启用" : "待配置";
}
function navigate(next) {
  if (busy.value) return;
  location.hash = next;
  syncPage();
}
function syncPage() {
  if (busy.value) { history.replaceState(null,"",`#${page.value}`); return; }
  if (page.value === readPage()) return;
  page.value = readPage();
  detail.value = null; review.value = false; notice.value = "";
  if (data.value) draft.value = {...data.value.policy};
  window.scrollTo(0,0);
}
async function refresh() {
  if (refreshing.value) return;
  refreshing.value = true; error.value = "";
  try {
    const hasDraft = data.value && changes.value.length > 0;
    const next = await props.api("/api/owner/overview");
    data.value = next;
    if (!hasDraft || next.policy.revision !== draft.value.revision) {
      if (hasDraft) notice.value = "其他设备已修改全局设置，请按最新状态重新选择。";
      draft.value = {...next.policy};
      review.value = false;
    }
    if (detail.value) detail.value = next.entries.find(e => e.id === detail.value.id);
  } catch (e) { error.value = e.message; }
  finally { refreshing.value = false; }
}
async function save() {
  if (!review.value || busy.value || !changes.value.length) return;
  busy.value = true; error.value = notice.value = "";
  try {
    data.value = await props.api("/api/owner/policy", {method:"PUT", body:JSON.stringify(draft.value)});
    draft.value = {...data.value.policy};
    notice.value = "全局设置已生效";
    review.value = false;
  } catch(e) { error.value = e.message; }
  finally { busy.value = false; }
}
onMounted(() => { window.addEventListener("hashchange",syncPage); refresh(); });
onUnmounted(() => window.removeEventListener("hashchange",syncPage));
</script>
<template>
  <div class="owner-workspace nx-layout nx-scope">
    <aside class="nx-rail">
      <div class="nx-brand"><img src="/nex-logo.svg" alt="" /><div><strong>NEX</strong><small>OWNER CONSOLE</small></div></div>
      <nav aria-label="平台管理">
        <button v-for="[key,name,short] in sections" :key="key" :aria-current="page===key?'page':undefined" :disabled="busy" @click="navigate(key)">
          <WorkspaceIcon :name="key" /><span class="nx-wide">{{name}}</span><span class="nx-small">{{short}}</span>
        </button>
      </nav>
      <div class="nx-foot">平台所有者</div>
    </aside>
    <main class="nx-main">
      <header class="nx-head"><div class="nx-breadcrumb"><span>工作区</span><b>/</b><h1>{{title}}</h1></div><div class="nx-actions">
        <button class="nx-icon" title="刷新平台状态" aria-label="刷新平台状态" :disabled="busy || refreshing" @click="refresh"><WorkspaceIcon name="refresh" /></button>
        <button class="nx-ghost" :disabled="busy" @click="emit('logout')">退出</button>
      </div></header>
      <p v-if="error || logoutError" class="nx-error" role="alert">{{error || logoutError}}</p>
      <p v-if="notice" class="nx-note" role="status">{{notice}}</p>
      <p v-if="!data && refreshing">正在读取平台状态…</p>
      <template v-if="data">
        <template v-if="page==='dashboard'">
          <div class="nx-line nx-status"><span class="nx-pill" :class="{dim:data.policy.pause_joins}">{{data.policy.pause_joins?'暂停新接入':'公开免费接入'}}</span><small>{{displayTime(data.as_of)}} 更新</small></div>
          <div class="nx-metrics">
            <button v-for="[name,count,key,ic] in [['接入群组',groups.length,'group','groups'],['接入频道',channels,'channel','welcome'],['今日审核',data.today_reviews,'audit','filter']]" :key="key" class="nx-panel" @click="query='';filter=key==='audit'?'all':key;navigate(key==='audit'?'audit':'groups')">
              <span class="nx-tile"><WorkspaceIcon :name="ic" /></span><small>{{name}}</small><strong>{{count==null?'—':count.toLocaleString('zh-CN')}}</strong>
            </button>
          </div>
          <div class="nx-two"><button class="nx-panel nx-shortcut" @click="navigate('system')"><span class="nx-tile"><WorkspaceIcon name="system" /></span><div><h2>全局设置</h2><small>接入策略、人机验证、机器人与 AI 服务</small></div><WorkspaceIcon name="arrow" /></button>
            <button class="nx-panel nx-shortcut" @click="navigate('defaults')"><span class="nx-tile"><WorkspaceIcon name="defaults" /></span><div><h2>新群默认模板</h2><small>仅首次接入时复制 · v{{data.template}}</small></div><WorkspaceIcon name="arrow" /></button></div>
          <section class="nx-panel"><h2>服务状态</h2>
            <button class="nx-line" @click="navigate('system')"><span>{{data.status.bot_username?'@'+data.status.bot_username:'机器人'}}</span><b>{{data.status.polling_running?'轮询中':data.status.bot_configured?'已停止':'待配置'}}</b></button>
            <button class="nx-line" @click="navigate('system')"><span>JEV 审核</span><b>{{data.policy.pause_ai?'平台暂停':data.status.jev_state==='running'?'已配置':'待配置'}}</b></button>
            <button class="nx-line" @click="navigate('system')"><span>Telegram 小程序</span><b>{{data.mini_url?'已设置入口':'待配置 HTTPS'}}</b></button>
            <div class="nx-line"><span>验证与提醒清理</span><b>{{data.status.expire_running?'运行中':'已停止'}}</b></div>
          </section>
        </template>
        <template v-if="page==='system'">
          <section class="nx-panel"><h2>全站功能</h2>
            <div v-for="[key,name,desc] in fields" :key="key" class="nx-line"><div><strong>{{name}}</strong><small>{{desc}}</small></div>
              <button class="nx-toggle" role="switch" :aria-label="name" :aria-checked="!draft[key]" :disabled="busy || refreshing" @click="draft[key]=!draft[key];review=false;notice='' "><span></span></button>
            </div>
            <div v-if="review" class="nx-note"><strong>确认影响范围</strong><p v-for="[key,name] in changes" :key="key">{{name}}将{{draft[key]?'关闭':'开启'}}。{{key==='pause_joins'?'仅影响新的接入。':`适用于当前 ${active.length} 个接入对象及后续接入。`}}</p></div>
            <div v-if="changes.length" class="nx-actions"><button class="nx-ghost" :disabled="busy" @click="draft={...data.policy};review=false">撤销</button><button class="nx-primary" :disabled="busy || refreshing" @click="review ? save() : review=true">{{review?'确认保存':'查看影响并保存'}}</button></div>
          </section>
          <section class="nx-panel">
            <h2>群管小程序</h2>
            <template v-if="data.mini_url">
              <p>{{data.mini_url}}</p>
              <small>在机器人私聊发送 /manage，点击「📱 打开群管小程序」。</small>
            </template>
            <p v-else>待接入公网 HTTPS。将 <code>QG_MINI_BASE</code> 设为小程序的 HTTPS 根地址，重启后在私聊发送 /manage。</p>
          </section>
          <WorkspaceSystem :api="api" :status="data.status" :status-error="error" @refresh="refresh" @busy="busy=$event" />
        </template>
        <WorkspaceDefaults v-if="page==='defaults'" :api="api" @busy="busy=$event" @refresh="refresh" />
        <template v-if="page==='groups'">
          <section v-if="detail" class="nx-panel"><button class="nx-link" @click="detail=null">‹ 接入列表</button><h2>{{detail.title}}</h2>
            <div class="nx-line"><span>接入 ID</span><code>{{detail.id}}</code></div>
            <div class="nx-line"><span>机器人状态</span>{{detail.removed?'已移除':detail.bot_status==='administrator'?'管理员':'已接入'}}</div>
            <div class="nx-line"><span>已选择 AI 判断</span>{{detail.ai?'是':'否'}}</div>
            <div class="nx-line"><span>AI 实际状态</span>{{aiStatus(detail)}}</div>
            <template v-if="detail.type!=='channel'">
              <div class="nx-line"><span>接入时模板</span>{{detail.template?'v'+detail.template:'早期配置'}}</div>
              <div class="nx-line"><span>验证时长</span>{{detail.quiz?detail.seconds%60===0?detail.seconds/60+' 分钟':detail.seconds+' 秒':'已关闭'}}</div>
              <div class="nx-line"><span>审批放行</span>{{detail.approval?'已启用':'已关闭'}}</div>
              <div class="nx-line"><span>发言限速</span>{{detail.speech?detail.limit:'发言检查已暂停'}}</div>
              <div class="nx-line"><span>复活小游戏</span>{{detail.removed?'已移除':!detail.revival?'群内关闭':data.policy.pause_revival?'平台暂停':!data.mini_url?'待配置 HTTPS':'已启动'}}</div>
              <div class="nx-line"><span>违禁词规则</span>{{detail.rules}} 条</div>
            </template>
          </section>
          <section v-else class="nx-panel"><input type="search" v-model="query" placeholder="搜索群名、频道或 ID" aria-label="搜索接入记录" />
            <div class="nx-actions"><button v-for="[id,text] in [['all','全部'],['group','群组'],['channel','频道'],['removed','已移除']]" :key="id" :class="filter===id?'nx-primary':'nx-ghost'" @click="filter=id">{{text}}</button></div>
            <p v-if="!matches.length">暂无匹配的接入记录。</p>
            <button v-for="e in matches" :key="e.id" class="nx-line" @click="detail=e"><div><strong>{{e.title || e.id}}</strong><small>{{e.type==='channel'?'频道':'群组'}} · {{e.id}}</small></div><small>{{e.removed?'已移除':'AI '+aiStatus(e)}}</small><WorkspaceIcon name="arrow" /></button>
          </section>
        </template>
        <section v-if="page==='audit'" class="nx-panel">
          <h2>今日审核记录 · {{ data.today_reviews.toLocaleString('zh-CN') }} 条</h2>
          <p v-if="!reviewCounts.length">今天还没有审核记录。</p>
          <div class="nx-line" v-for="[kind,count] in reviewCounts" :key="kind">
            <span>{{ reviewNames[kind] || kind }}</span><strong>{{ count.toLocaleString('zh-CN') }}</strong>
          </div>
        </section>
        <section v-if="page==='audit' || page==='dashboard'" class="nx-panel">
          <div class="nx-line"><h2>{{page==='audit'?'最近操作':'操作记录'}}</h2><button v-if="page==='dashboard'" class="nx-link" @click="navigate('audit')">查看更多 ›</button></div>
          <p v-if="!data.activity?.length">暂无平台操作记录。</p>
          <div v-for="e in (data.activity || []).slice(0,page==='audit'?100:4)" :key="e.id" class="nx-line"><div><strong>{{badges[e.kind] || e.detail}}</strong><small>{{e.chat_id || '平台所有者'}}</small></div><small>{{displayTime(e.at)}}</small></div>
        </section>
        <PlatformSecurity v-if="page==='security'" :api="api" @busy="busy=$event" @changed="refresh" />
      </template>
    </main>
  </div>
</template>
