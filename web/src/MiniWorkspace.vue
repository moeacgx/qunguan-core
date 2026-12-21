<script setup>
import { computed, nextTick, onMounted, onUnmounted, ref } from "vue";
import WorkspaceIcon from "./WorkspaceIcon.vue";
import { verificationSummary } from "./verification.js";

const props = defineProps({
  view: { type: Object, required: true },
  form: { type: Object, required: true },
  screening: { type: Object, required: true },
  dirty: Boolean,
  busy: Boolean,
  initialTool: String,
  readOnly: Boolean,
});
const emit = defineEmits(["switch", "logout", "discard", "navigate"]);
const page = ref("overview");
const tabs = ref(["overview"]);
const search = ref("");
const drawer = ref(false);
const collapsed = ref(false);
const pending = ref("");
const content = ref(null);
const menuButton = ref(null);
const searchInput = ref(null);
const stayButton = ref(null);
const tabBar = ref(null);
const narrow = window.matchMedia("(max-width: 870px)");
const mobile = ref(narrow.matches);
const chat = computed(() => props.view.chat);
const channel = computed(() => chat.value.type === "channel");
const overviewTitle = computed(() => channel.value ? "频道概览" : "群概览");
const title = computed(() => chat.value.title || String(chat.value.id));
const shortName = computed(() => Array.from(title.value.trim()).slice(0, 2).join(""));
const avatarBroken = ref(false);
const avatarURL = computed(() => {
  const path = props.view.avatar_url;
  if (!path) return "";
  const separator = path.includes("?") ? "&" : "?";
  return path + separator + "client=mini";
});
function avatarFailed() {
  avatarBroken.value = true;
}
const role = computed(() => {
  if (props.view.role === "creator") return channel.value ? "频道主" : "群主";
  return "管理员";
});
const accessLabels = { all: "所有管理员", creator: "仅群主", promote: "可添加管理员的成员", restrict: "可封禁成员的管理员" };
const verifyPane = defineModel("verifyPane", { type: String, default: "" });
function backToSummary() {
  verifyPane.value = "";
  nextTick(() => {
    content.value?.scrollTo(0, 0);
    content.value?.focus({ preventScroll: true });
  });
}
const catalog = computed(() => {
  const f = props.form;
  const request = props.screening;
  const group = !channel.value;
  const available = props.view.jev?.configured === true;
  const supergroup = chat.value.type === "supergroup";
  const rules = f.moderation_rules;
  const enabled = rules.filter(rule => !rule.disabled).length;
  const checks = f.speech_checks;
  const spamCount = Object.entries(f.anti_spam.filters).filter(([key, on]) => key !== "ai" && on).length;
  const ad = available && (f.ad_enabled || f.anti_spam.filters.ai);
  const verify = f.verify_enabled || f.nickname_enabled || f.bio_enabled || (supergroup && request.enabled);
  const items = [];
  function add(id, name, category, icon, color, active, description, summary) {
    items.push({ id, name, category, icon, color, active, description, summary });
  }
  if (group) {
    const admission = [];
    if (supergroup && request.enabled) admission.push("申请审核");
    if (f.nickname_enabled || f.bio_enabled) admission.push("资料检查");
    if (f.verify_enabled && f.verify_type === "turnstile" && (!supergroup || !props.view.settings.turnstile_available)) {
      admission.push("人机验证 · 暂停计时");
    } else if (f.verify_enabled) admission.push(verificationSummary(f));
    if (supergroup && f.verify_enabled && f.revival_enabled) admission.push(props.view.revival_problem || "小游戏复活");
    add("verify", "进群验证", "新成员", "defaults", "#39a773", verify, supergroup ? "管理入群申请、资料检查、私聊验证与小游戏复活" : "管理资料检查与私聊验证", admission.join("、") || "新成员可直接进群");
    add("welcome", "进群欢迎", "新成员", "welcome", "#348af3", f.welcome_enabled, "新成员加入时发送欢迎消息", f.welcome_buttons?.length ? `消息按钮 ${f.welcome_buttons.length} 个` : (f.welcome_text || "编辑欢迎内容"));
    if (supergroup) {
      const limit = f.new_member_restriction;
      add("new", "新成员限制", "新成员", "clock", "#9165ea", limit.enabled, "设置入群后的禁言时长", limit.enabled ? (limit.minutes ? "禁言 " + limit.minutes + " 分钟" : "永久禁言") : "入群后不额外禁言");
    }
  }
  if (group || available) {
    const repeat = group && f.anti_repeat.enabled;
    const filters = (repeat ? "阻止复读机 · " : "") + "已启用 " + spamCount + " 项过滤" + (ad ? " · AI 广告开启" : "");
    add("spam", "反垃圾", "消息管理", "filter", "#438cf3", group ? repeat || ad || spamCount > 0 : f.ad_enabled,
      group ? "阻止复读机、过滤垃圾消息和异常转发" : "识别频道消息中的广告", group ? filters : (f.ad_enabled ? "广告识别已开启" : "广告识别已关闭"));
    add("rules", group ? "违禁词规则" : "关键词", "消息管理", "ban", "#ea6473", (group && enabled > 0) || (available && f.keyword_enabled),
      group ? "设置关键词和网址的适用范围" : "管理频道消息词表", group ? "已启用 " + enabled + " / " + rules.length + " 条规则" : f.keywords.length + " 个关键词");
  }
  if (group) {
    const fields = [[checks.message_mode !== "off", "消息"], [f.require_avatar, "头像"], [f.require_username, "用户名"], [checks.check_nickname, "昵称"], [checks.check_bio, "简介"], [checks.require_channel, "频道订阅"]];
    const selected = fields.filter(([on]) => on).map(([,name]) => name);
    add("speech", "发言检查", "消息管理", "message", "#3ca870", f.message_check_enabled, "检查成员资料、消息内容与发言频率", selected.join("、") || "选择检查项");
    add("night", "夜间模式", "消息管理", "moon", "#7560cc", f.night_mode.enabled, "定时限制发言或媒体", f.night_mode.start + " – " + f.night_mode.end + (f.night_mode.mode === "mute" ? " · 全员禁言" : " · 禁止媒体"));
    if (!props.readOnly) add("clone", "克隆配置", "统计与管理", "defaults", "#348af3", null, "选择本群设置，批量应用到其他群", "选择配置 · 预览差异 · 一键应用");
    add("deleted-members", "清理死号", "统计与管理", "ban", "#ea6473", null, "复核并移出已注销的普通成员", "逐人确认");
    add("members", "人数统计", "统计与管理", "pulse", "#3daa77", f.member_statistics_enabled, "按天记录群成员人数和变化", "查看人数趋势");
    add("stats", "群组统计", "统计与管理", "chart", "#8d68e5", f.statistics_enabled, "查看发言排行、邀请和进退群数据", "按时间查看统计");
    add("access", "控制权限", "统计与管理", "key", "#e49a37", null, "指定可以配置机器人的管理员", accessLabels[f.control_access]);
  }
  add("records", "操作记录", "统计与管理", "audit", "#438cf3", null, "查看权限变化与审核结果", "加入与权限记录 · 判断记录");
  return items;
});
const currentPage = computed(() => catalog.value.find(item => item.id === page.value));
const tabItems = computed(() => tabs.value.map(id => id === "overview" ? { id, name: overviewTitle.value } : catalog.value.find(entry => entry.id === id)).filter(Boolean));
const sections = computed(() => {
  const text = search.value.trim().toLowerCase();
  const groups = new Map();
  for (const item of catalog.value) {
    if (text && !(item.name + item.category + item.description).toLowerCase().includes(text)) continue;
    if (!groups.has(item.category)) groups.set(item.category, []);
    groups.get(item.category).push(item);
  }
  return Array.from(groups);
});
function updateWidth() {
  mobile.value = narrow.matches;
  drawer.value = false;
}
function toggleMenu() {
  if (!mobile.value) {
    collapsed.value = !collapsed.value;
    return;
  }
  drawer.value = !drawer.value;
  nextTick(() => (drawer.value ? searchInput : menuButton).value?.focus());
}
function removeTab(id) {
  tabs.value = tabs.value.filter(tab => tab !== id);
}
function closeTab(id) {
  if (id === "overview" || props.busy || pending.value) return;
  if (id === page.value) {
    // 关闭当前页先走已有的草稿确认，选择继续编辑时保留标签。
    go("close");
    return;
  }
  removeTab(id);
  nextTick(() => tabBar.value?.querySelector('[aria-current="page"]')?.focus({ preventScroll: true }));
}
function go(next) {
  if (props.busy || pending.value) return;
  drawer.value = false;
  if (next === page.value) {
    if (next === "verify" && verifyPane.value) backToSummary();
    search.value = "";
    return;
  }
  if (props.dirty) {
    pending.value = next;
    nextTick(() => stayButton.value?.focus());
    return;
  }
  visit(next);
}
function visit(next) {
  if (next === "switch" || next === "logout") {
    emit(next);
    return;
  }
  if (next === "close") {
    const index = tabItems.value.findIndex(item => item.id === page.value);
    next = tabItems.value[index - 1]?.id ?? "overview";
    removeTab(page.value);
  }
  search.value = "";
  page.value = next;
  if (!tabs.value.includes(next)) tabs.value.push(next);
  emit("navigate");
  nextTick(() => {
    content.value?.scrollTo(0, 0);
    content.value?.focus({ preventScroll: true });
    tabBar.value?.querySelector(".mini-tab.current")?.scrollIntoView({ block: "nearest", inline: "nearest" });
  });
}
function discardAndLeave() {
  const target = pending.value;
  pending.value = "";
  emit("discard");
  visit(target);
}
function back() {
  if (pending.value) pending.value = "";
  else if (drawer.value) toggleMenu();
  else if (page.value === "verify" && verifyPane.value) backToSummary();
  else go(page.value === "overview" ? "switch" : "overview");
}
onMounted(() => {
  narrow.addEventListener("change", updateWidth);
  if (props.initialTool && catalog.value.some(item => item.id === props.initialTool)) visit(props.initialTool);
});
onUnmounted(() => narrow.removeEventListener("change", updateWidth));
</script>

<template>
  <div class="mini-hub" @keydown.esc.stop="back">
    <button v-if="drawer" type="button" class="mini-mask" aria-label="关闭菜单" @click="toggleMenu"></button>
    <aside v-show="mobile ? drawer : !collapsed" class="mini-side" :inert="!!pending">
      <div class="mini-profile">
        <span class="mini-pic">
          <img v-if="avatarURL && !avatarBroken" :src="avatarURL" alt="" @error="avatarFailed" />
          <span v-else>{{ shortName }}</span>
        </span>
        <div><strong>{{ title }}</strong><small>{{ role }} · {{ readOnly ? '只读' : '可管理' }}</small></div>
        <button v-if="mobile" class="mini-icon-btn" aria-label="关闭菜单" @click="toggleMenu"><WorkspaceIcon name="close" /></button>
      </div>
      <input ref="searchInput" v-model="search" type="search" placeholder="搜索功能" aria-label="搜索功能" />
      <nav aria-label="功能导航">
        <button class="mini-nav" :aria-current="page === 'overview' ? 'page' : undefined" @click="go('overview')">
          <span class="mini-ico"><WorkspaceIcon name="dashboard" /></span>{{ overviewTitle }}
        </button>
        <div v-for="[category, items] in sections" :key="category">
          <p class="mini-category">{{ category }}</p>
          <button v-for="item in items" :key="item.id" class="mini-nav" :aria-current="page === item.id ? 'page' : undefined" @click="go(item.id)">
            <span class="mini-ico" :style="{ backgroundColor: item.color }"><WorkspaceIcon :name="item.icon" /></span>{{ item.name }}
          </button>
        </div>
        <p v-if="!sections.length" class="hint">找不到这个功能</p>
      </nav>
      <button class="mini-nav mini-logout" :disabled="busy" @click="go('logout')"><WorkspaceIcon name="logout" />退出登录</button>
    </aside>
    <div class="mini-main" :inert="drawer || !!pending">
      <div class="mini-bar">
        <button ref="menuButton" class="mini-icon-btn" aria-label="功能菜单" :aria-expanded="mobile ? drawer : !collapsed" @click="toggleMenu"><WorkspaceIcon name="menu" /></button>
        <strong>{{ title }}</strong>
        <button class="mini-switch" :disabled="busy" @click="go('switch')"><WorkspaceIcon name="refresh" />切换</button>
      </div>
      <nav ref="tabBar" class="mini-tabs" aria-label="最近打开">
        <div v-for="item in tabItems" :key="item.id" class="mini-tab" :class="{ current: page === item.id }">
          <button type="button" :aria-current="page === item.id ? 'page' : undefined" :disabled="busy" @click="go(item.id)">{{ item.name }}</button>
          <button v-if="item.id !== 'overview'" type="button" class="mini-tab-close" :aria-label="'关闭' + item.name + '标签'" :disabled="busy" @click="closeTab(item.id)">
            <WorkspaceIcon name="close" />
          </button>
        </div>
      </nav>
      <div ref="content" class="mini-content" tabindex="-1">
        <slot name="feedback" />
        <template v-if="!currentPage">
          <div class="mini-heading">
            <span class="mini-pic">
              <img v-if="avatarURL && !avatarBroken" :src="avatarURL" alt="" @error="avatarFailed" />
              <span v-else>{{ shortName }}</span>
            </span>
            <div><small>{{ overviewTitle }}</small><h1>{{ title }}</h1><p>{{ chat.username ? '@' + chat.username : chat.id }} · {{ role }}{{ readOnly ? ' · 只读' : '' }}</p></div>
          </div>
          <div class="mini-cards">
            <button v-for="item in catalog" :key="item.id" class="mini-card" :disabled="busy" @click="go(item.id)">
              <span class="mini-ico" :style="{ color: item.color }"><WorkspaceIcon :name="item.icon" /></span>
              <span class="mini-copy"><span class="mini-name">{{ item.name }}<small v-if="item.active !== null" class="mini-badge" :class="{ enabled: item.active }">{{ item.active ? '已开启' : '未开启' }}</small></span>
                <span class="mini-description">{{ item.description }}</span><span class="mini-summary" :title="item.summary">{{ item.summary }}</span>
              </span>
              <WorkspaceIcon name="arrow" />
            </button>
          </div>
        </template>
        <div v-else class="mini-detail">
          <div class="mini-tools">
            <h1>{{ currentPage.name }}</h1>
            <button v-if="page === 'verify' && verifyPane" class="mini-back" :disabled="busy" @click="backToSummary">‹ 返回摘要</button>
            <button v-else class="mini-back" :disabled="busy" @click="go('overview')">‹ 返回{{ overviewTitle }}</button>
          </div>
          <slot :page="page" :go="go" />
        </div>
      </div>
    </div>
    <div v-if="pending" class="modal-overlay" @click.self="pending = ''">
      <section role="dialog" aria-modal="true" aria-labelledby="unsaved-title" class="modal">
        <h2 id="unsaved-title">当前设置还没保存</h2>
        <p>离开会丢弃本页修改。</p>
        <div class="modal-actions"><button class="btn-danger" @click="discardAndLeave">放弃修改</button><button ref="stayButton" class="btn-primary" @click="pending = ''">继续编辑</button></div>
      </section>
    </div>
  </div>
</template>
