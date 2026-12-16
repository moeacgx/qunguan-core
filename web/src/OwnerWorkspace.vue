<script setup>
import { computed, nextTick, onBeforeUnmount, onMounted, ref, watch } from "vue";
import WorkspaceDefaults from "./WorkspaceDefaults.vue";
import WorkspaceIcon from "./WorkspaceIcon.vue";
import WorkspaceSystem from "./WorkspaceSystem.vue";
import "./workspace.css";

const props = defineProps({
  api: { type: Function, required: true },
  me: { type: Object, required: true },
  chats: { type: Array, required: true },
  loadingChats: Boolean,
  chatsError: String,
  chatLoading: Boolean,
  chatError: String,
  logoutError: String,
  current: Object,
});
const emit = defineEmits(["logout", "refresh-chats", "open-chat"]);
const sections = [
  { id: "dashboard", title: "仪表盘", short: "仪表盘", intro: "查看机器人运行情况，安排新群接入。" },
  { id: "groups", title: "群组与频道", short: "群组频道", intro: "选择已接入的群组或频道，查看当前权限并修改它自己的设置。" },
  { id: "system", title: "系统设置", short: "系统设置", intro: "管理机器人身份、Bot Token 和 JEV 审核接口。" },
  { id: "defaults", title: "新群默认模板", short: "新群默认", intro: "仅影响之后首次接入的新群，不会改动已接入的群组。需要调整某个群时，请进入该群的设置。" },
];
const stageTitle = ref(null);
const status = ref(null);
const statusError = ref("");
const statusLoading = ref(false);
const activity = ref({ state: "loading", rows: [] });
const workspaceBusy = ref(false);
const maxActivityChats = 12;
let activityLoad = 0;
let activityController;

function readRoute() {
  const [section, id] = window.location.hash.slice(1).split("/");
  return sections.some(item => item.id === section)
    ? { section, id: section === "groups" && /^-?\d+$/.test(id || "") ? id : "" }
    : { section: "dashboard", id: "" };
}

const route = ref(readRoute());
const active = computed(() => sections.find(item => item.id === route.value.section));
const hasDetail = computed(() => route.value.id && String(props.current?.chat.id) === route.value.id);
const isGroup = view => ["group", "supergroup"].includes(view.chat.type);
const groups = computed(() => props.chats.filter(isGroup));
const channels = computed(() => props.chats.filter(view => view.chat.type === "channel"));
const botName = computed(() => status.value?.bot_username || "");
const countsReady = computed(() => !props.loadingChats && !props.chatsError);
const displayName = computed(() => props.me.first_name || "所有者");
const overview = computed(() => [
  { icon: "bot", label: "机器人", state: status.value?.bot_state, states: { running: "运行中", unconfigured: "未配置", unknown: "状态未知" }, hint: botName.value ? `@${botName.value}` : "Telegram 机器人身份" },
  { icon: "pulse", label: "消息轮询", state: status.value?.polling_state, states: { running: "运行中", stopped: "已停止" }, hint: "接收 Telegram 的更新" },
  { icon: "spark", label: "JEV 审核", state: status.value?.jev_state, states: { running: "已启用", unconfigured: "未配置", unknown: "状态未知" }, hint: "可在系统设置中测试连接" },
  { icon: "clock", label: "过期检查", state: typeof status.value?.expire_running === "boolean" ? (status.value.expire_running ? "running" : "stopped") : null, states: { running: "运行中", stopped: "已停止" }, hint: "处理过期的验证与限制" },
]);
const isBotUnconfigured = computed(() => status.value?.bot_state === "unconfigured");
const showOnboarding = computed(() => isBotUnconfigured.value || (countsReady.value && !props.chats.length));
const actions = [
  { id: "groups", title: "管理已接入的群组与频道", detail: "选择群，查看权限并修改该群设置" },
  { id: "system", title: "管理机器人与接口", detail: "验证和启用 Token，测试 JEV 连接" },
  { id: "defaults", title: "编辑新群默认模板", detail: "仅影响之后首次接入的新群" },
];
const activityLabels = {
  admin_granted: "管理员权限已确认", admin_revoked: "管理员权限已撤销",
  bot_joined: "机器人已接入", bot_removed: "机器人已离开", settings: "群设置变更",
  keyword: "关键词检查", ad: "广告识别", message: "发言检查", nickname: "昵称检查", bio: "简介检查",
  mute: "禁言", unmute: "解除禁言", kick: "移出成员", open: "开启发言", close: "关闭发言",
};
const timeFormat = new Intl.DateTimeFormat("zh-CN", { dateStyle: "short", timeStyle: "short" });

function formatTime(value) {
  const time = new Date(value);
  return Number.isFinite(time.getTime()) ? timeFormat.format(time) : "时间未知";
}

function routeHref(section, id = "") {
  return `#${section}${id ? `/${id}` : ""}`;
}

function navigate(event, section, id = "") {
  if (event.metaKey || event.ctrlKey || event.altKey || event.shiftKey) return;
  event.preventDefault();
  if (workspaceBusy.value) return;
  const href = routeHref(section, id);
  if (location.hash !== href) history.pushState(null, "", href);
  syncRoute(true);
}

function syncRoute(focus = false) {
  const next = readRoute();
  if (next.section === route.value.section && next.id === route.value.id) return;
  if (workspaceBusy.value) {
    history.replaceState(null, "", routeHref(route.value.section, route.value.id));
    return;
  }
  route.value = next;
  if (focus) nextTick(() => stageTitle.value?.focus({ preventScroll: true }));
  window.scrollTo(0, 0);
}

function handleHashChange() {
  syncRoute();
}

async function readStatus() {
  if (statusLoading.value) return;
  statusLoading.value = true;
  statusError.value = "";
  try {
    const result = await props.api("/api/owner/system-status");
    if (!result.bot_state || !result.polling_state || !result.jev_state) throw new Error("服务器未返回完整的运行状态");
    status.value = result;
  } catch (error) {
    status.value = null;
    statusError.value = error.message;
  } finally {
    statusLoading.value = false;
  }
}

async function readActivity() {
  const generation = ++activityLoad;
  activityController?.abort();
  if (route.value.section !== "dashboard") return;
  if (!countsReady.value) {
    activity.value = { state: props.chatsError ? "error" : "loading", rows: [] };
    return;
  }
  if (!props.chats.length) {
    activity.value = { state: "ready", rows: [] };
    return;
  }
  const controller = new AbortController();
  activityController = controller;
  activity.value = { state: "loading", rows: [] };
  const recentChats = [...props.chats].sort((first, second) => String(second.chat.updated_at || "").localeCompare(String(first.chat.updated_at || ""))).slice(0, maxActivityChats);
  const requests = recentChats.flatMap(({ chat }) => [["audits", "权限记录"], ["logs", "审核记录"]].map(async ([resource, label]) => {
    const data = await props.api(`/api/chats/${chat.id}/${resource}`, { signal: controller.signal });
    if (!(resource in data)) throw new Error("服务器未返回记录");
    return (data[resource] || []).map(row => ({ ...row, key: `${chat.id}/${resource}/${row.id}`, chat, label }));
  }));
  const results = await Promise.allSettled(requests);
  if (generation !== activityLoad) return;
  const rows = results.filter(result => result.status === "fulfilled").flatMap(result => result.value)
    .sort((first, second) => String(second.at || "").localeCompare(String(first.at || ""))).slice(0, 6);
  const failed = results.filter(result => result.status === "rejected").length;
  activity.value = { state: failed === results.length ? "error" : "ready", rows, partial: failed > 0, limited: props.chats.length > maxActivityChats };
}

function refreshDashboard() {
  readStatus();
  emit("refresh-chats");
}

watch(() => route.value.id, id => { if (id) emit("open-chat", id); }, { immediate: true });
watch([() => route.value.section, () => props.chats, countsReady], readActivity, { immediate: true });
onMounted(() => {
  window.addEventListener("hashchange", handleHashChange);
  window.addEventListener("popstate", handleHashChange);
  readStatus();
});
onBeforeUnmount(() => {
  window.removeEventListener("hashchange", handleHashChange);
  window.removeEventListener("popstate", handleHashChange);
  activityController?.abort();
});
</script>

<template>
  <div class="owner-workspace">
    <header class="ow-rail">
      <a href="#dashboard" class="ow-brand" @click="navigate($event, 'dashboard')"><span class="ow-brand-mark"><WorkspaceIcon name="brand" /></span><span><strong>群管工作台</strong><small>Telegram 群组管理</small></span></a>
      <nav class="ow-nav" aria-label="工作台导航">
        <a v-for="item in sections" :key="item.id" :href="routeHref(item.id)" :aria-current="route.section === item.id ? 'page' : undefined" @click="navigate($event, item.id)"><WorkspaceIcon :name="item.id" /><span class="ow-nav-full">{{ item.title }}</span><span class="ow-nav-short">{{ item.short }}</span></a>
      </nav>
      <div class="ow-account"><span class="ow-avatar" aria-hidden="true">{{ displayName.slice(0, 1) }}</span><span class="ow-account-name"><strong>{{ displayName }}</strong><small>所有者</small></span><button type="button" class="ow-button ow-icon-button" aria-label="退出登录" :disabled="workspaceBusy" @click="emit('logout')"><WorkspaceIcon name="logout" /></button></div>
    </header>

    <main class="ow-main" id="workspace-main">
      <div class="ow-topbar"><span>工作台 <WorkspaceIcon name="arrow" /> {{ active.title }}</span><a v-if="botName" :href="`https://t.me/${botName}`" class="ow-private" target="_blank" rel="noopener noreferrer">Telegram 私聊 <WorkspaceIcon name="external" /></a></div>
      <div class="ow-content">
        <p v-if="logoutError" class="ow-feedback-error" role="alert">退出未完成：{{ logoutError }}</p>
        <header class="ow-page-head">
          <div><h1 ref="stageTitle" tabindex="-1">{{ hasDetail ? (current.chat.title || '未命名') : active.title }}</h1><p v-if="!route.id">{{ active.intro }}</p></div>
          <button v-if="route.section === 'dashboard'" type="button" class="ow-button ow-page-action" :disabled="statusLoading || loadingChats" @click="refreshDashboard"><WorkspaceIcon name="refresh" /> {{ statusLoading || loadingChats ? '读取中…' : '刷新状态' }}</button>
          <button v-if="route.section === 'groups' && !route.id" type="button" class="ow-button ow-page-action" :disabled="loadingChats" @click="emit('refresh-chats')"><WorkspaceIcon name="refresh" /> {{ loadingChats ? '读取中…' : '刷新列表' }}</button>
        </header>

        <template v-if="route.section === 'dashboard'">
          <section class="ow-overview" aria-label="系统状态概览" :aria-busy="statusLoading">
            <article v-for="item in overview" :key="item.label" class="ow-panel ow-metric">
              <div class="ow-metric-top"><span class="ow-icon-tile"><WorkspaceIcon :name="item.icon" /></span><span class="ow-state-dot" :class="{ 'ow-state-live': item.state === 'running' }" aria-hidden="true"></span></div>
              <h2>{{ item.label }}</h2><strong>{{ item.states[item.state] || (statusLoading ? '读取中' : statusError ? '读取失败' : '状态未知') }}</strong><p>{{ item.hint }}</p>
            </article>
          </section>
          <p v-if="statusError" class="ow-feedback-error" role="alert">未能读取系统状态：{{ statusError }}</p>

          <section v-if="showOnboarding" class="ow-onboarding" aria-labelledby="ow-onboarding-title">
            <div class="ow-onboarding-copy"><h2 id="ow-onboarding-title">{{ isBotUnconfigured ? '先配置机器人，再接入群组' : '接入你的第一个群组' }}</h2><p>{{ isBotUnconfigured ? '当前没有可用的 Bot Token。你仍可以先设置新群的默认规则。' : '在 Telegram 里把机器人加入群组并设为管理员，授予“限制成员”“邀请用户”“删除消息”权限，再回来刷新列表。' }}</p><a v-if="isBotUnconfigured" href="#system" class="ow-button ow-primary" @click="navigate($event, 'system')">配置 Bot Token <WorkspaceIcon name="arrow" /></a><a v-else-if="botName" :href="`https://t.me/${botName}?startgroup=true`" class="ow-button ow-primary" target="_blank" rel="noopener noreferrer">添加到 Telegram 群组 <WorkspaceIcon name="external" /></a><a v-else href="#system" class="ow-button ow-primary" @click="navigate($event, 'system')">检查机器人身份 <WorkspaceIcon name="arrow" /></a></div>
            <ol class="ow-setup-steps">
              <li><span class="ow-step-number" :class="{ 'ow-step-done': status?.bot_configured === true }"><WorkspaceIcon v-if="status?.bot_configured === true" name="check" /><template v-else>1</template></span><span><strong>验证并启用 Token</strong><small>在系统设置中确认机器人身份</small></span></li>
              <li><span class="ow-step-number" :class="{ 'ow-step-done': countsReady && chats.length }"><WorkspaceIcon v-if="countsReady && chats.length" name="check" /><template v-else>2</template></span><span><strong>添加到 Telegram 群或频道</strong><small>授予机器人所需的管理权限</small></span></li>
              <li><span class="ow-step-number" :class="{ 'ow-step-done': countsReady && chats.length }"><WorkspaceIcon v-if="countsReady && chats.length" name="check" /><template v-else>3</template></span><span><strong>刷新并查看接入结果</strong><small v-if="countsReady">{{ groups.length }} 个群组 / {{ channels.length }} 个频道</small><small v-else>接入数量待确认</small></span></li>
            </ol>
          </section>

          <div class="ow-dashboard-bottom">
            <section class="ow-panel ow-quick" aria-labelledby="ow-quick-title"><div class="ow-card-heading"><h2 id="ow-quick-title">快捷操作</h2></div><a v-for="action in actions" :key="action.id" :href="routeHref(action.id)" class="ow-quick-link" @click="navigate($event, action.id)"><span class="ow-icon-tile"><WorkspaceIcon :name="action.id" /></span><span><strong>{{ action.title }}</strong><small>{{ action.detail }}</small></span><WorkspaceIcon name="arrow" /></a></section>
            <section class="ow-panel ow-recent" aria-labelledby="ow-recent-title">
              <div class="ow-card-heading"><h2 id="ow-recent-title">最近记录</h2><a href="#groups" @click="navigate($event, 'groups')">查看群组 <WorkspaceIcon name="arrow" /></a></div>
              <div v-if="activity.state === 'loading'" class="ow-empty" role="status">正在读取记录…</div>
              <div v-else-if="activity.state === 'error'" class="ow-empty"><p role="alert">暂时无法读取最近记录</p><button type="button" class="ow-button" @click="refreshDashboard">重新读取</button></div>
              <div v-else-if="!activity.rows.length" class="ow-empty"><span class="ow-icon-tile"><WorkspaceIcon name="clock" /></span><strong>{{ activity.partial ? '已读取的群组暂无记录' : '暂无记录' }}</strong><p>{{ chats.length ? '审核和权限变更发生后会显示在这里。' : '群组接入后，这里会显示审核和权限变更。' }}</p></div>
              <ul v-else class="ow-records"><li v-for="row in activity.rows" :key="row.key"><a :href="routeHref('groups', row.chat.id)" @click="navigate($event, 'groups', row.chat.id)"><strong>{{ activityLabels[row.kind] || row.label }}</strong><small>{{ row.chat.title || '未命名' }} · {{ row.detail || row.kind }}</small></a><time :datetime="row.at">{{ formatTime(row.at) }}</time></li></ul>
              <p v-if="activity.state === 'ready' && (activity.partial || activity.limited)" class="ow-record-note">{{ activity.partial ? '部分记录读取失败。' : '' }}{{ activity.limited ? `仅汇总最近更新的 ${maxActivityChats} 个群组和频道。` : '' }}</p>
            </section>
          </div>
        </template>

        <WorkspaceSystem v-else-if="route.section === 'system'" :api="api" :status="status" :status-error="statusError" @refresh="refreshDashboard" @busy="workspaceBusy = $event" />
        <WorkspaceDefaults v-else-if="route.section === 'defaults'" :api="api" @busy="workspaceBusy = $event" />

        <template v-else-if="route.id">
          <a href="#groups" class="ow-button ow-back" @click="navigate($event, 'groups')"><WorkspaceIcon name="back" /> 返回群组与频道</a>
          <div v-if="chatLoading" class="ow-panel ow-empty" role="status">正在读取群组设置…</div>
          <div v-else-if="chatError" class="ow-panel ow-empty"><p role="alert">{{ chatError }}</p><button type="button" class="ow-button" @click="emit('open-chat', route.id)">重试</button></div>
          <slot v-else-if="hasDetail" />
        </template>

        <section v-else class="ow-panel ow-group-panel" aria-labelledby="ow-groups-title">
          <div class="ow-card-heading"><h2 id="ow-groups-title">接入列表</h2><span v-if="countsReady" class="ow-muted">{{ groups.length }} 个群组 / {{ channels.length }} 个频道</span></div>
          <div v-if="loadingChats" class="ow-empty" role="status">正在读取群组与频道…</div>
          <div v-else-if="chatsError" class="ow-empty"><p role="alert">{{ chatsError }}</p><button type="button" class="ow-button" @click="emit('refresh-chats')">重新读取</button></div>
          <div v-else-if="!chats.length" class="ow-empty ow-group-empty"><span class="ow-icon-tile"><WorkspaceIcon name="groups" /></span><strong>还没有接入群组或频道</strong><p v-if="isBotUnconfigured">先验证并启用 Bot Token，再将机器人添加到 Telegram 群组或频道。</p><ol v-else class="ow-setup-steps ow-onboarding-guide"><li><span>在 Telegram 打开机器人，选择“添加到群组”。</span></li><li><span>在群成员里把机器人设为管理员，勾选限制成员、邀请用户和删除消息。</span></li><li><span>回到这里点击“刷新列表”，接入的群会出现在下方。</span></li></ol><a v-if="botName" :href="`https://t.me/${botName}?startgroup=true`" class="ow-button ow-primary" target="_blank" rel="noopener noreferrer">添加到群组 <WorkspaceIcon name="external" /></a><a v-else href="#system" class="ow-button ow-primary" @click="navigate($event, 'system')">前往系统设置 <WorkspaceIcon name="arrow" /></a></div>
          <ul v-else class="ow-groups"><li v-for="view in chats" :key="view.chat.id"><a :href="routeHref('groups', view.chat.id)" @click="navigate($event, 'groups', view.chat.id)"><span class="ow-icon-tile"><WorkspaceIcon name="groups" /></span><span class="ow-group-name"><strong>{{ view.chat.title || '未命名' }}</strong><small>{{ view.chat.type === 'channel' ? '频道' : '群组' }} · ID {{ view.chat.id }}<template v-if="view.chat.type !== 'channel' && view.bot_can_restrict === false"> · 机器人缺少“限制成员”权限</template></small></span><span class="ow-badge" :class="{ 'ow-badge-good': view.can_manage }">{{ view.can_manage ? '可管理' : '只读' }}</span><WorkspaceIcon name="arrow" /></a></li></ul>
        </section>
      </div>
    </main>
  </div>
</template>
