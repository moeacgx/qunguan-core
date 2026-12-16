<script setup>
import { computed, onMounted, reactive, ref } from "vue";
import OwnerWorkspace from "./OwnerWorkspace.vue";
import { copyRules, rulePatch } from "./rule-baseline.js";
import ModulePenalties from "./ModulePenalties.vue";
import JoinRequestScreening from "./JoinRequestScreening.vue";
import { copyPenalties, penaltyDraft, penaltyPatch, penaltyErrors, joinDraft, joinPatch, joinError, saveFailure } from "./penalty-baseline.js";

const config = ref({ local_fixture: false, fixtures: [], owner_configured: false, needs_first_time_setup: false });
const me = ref(null);
const chats = ref([]);
const current = ref(null);
const profileChecks = [
  { scope: "nickname", flag: "nickname_enabled", label: "昵称检查" },
  { scope: "bio", flag: "bio_enabled", label: "简介检查" },
  { scope: "message", flag: "message_check_enabled", label: "发言检查" },
];
const logs = ref([]);
const audits = ref([]);
const error = ref("");
const notice = ref("");
const targetId = ref("");
const minutes = ref(60);
const keywordText = ref("");
const answerText = ref("");

// Loading and status
const loadingChats = ref(false);
const chatsError = ref("");
const chatLoading = ref(false);
const chatError = ref("");
const chatRecordsError = ref("");
const chatSaving = ref(false);
const chatConflict = ref(false);
const chatRuleBaseline = ref([]);
const chatPenaltyBaseline = ref({});
const chatJoinBaseline = ref(joinDraft());
const penalties = reactive(penaltyDraft({}));
const joinScreening = reactive(joinDraft());
const penaltyFieldErrors = computed(() => penaltyErrors(penalties, chatPenaltyBaseline.value));
const joinFieldError = computed(() => joinError(joinScreening, chatJoinBaseline.value));
const logoutError = ref("");
let chatGeneration = 0;
let settingsSentKinds = { rules: false, penalties: false, join: false };
let chatController;
let chatsGeneration = 0;

// Mobile chat selector
const showMobileChatList = ref(false);

// Confirmation dialogs
const confirmAction = ref(null); // { type, params, label }

// Owner admin
const showOwnerLogin = ref(false);
const ownerPassword = ref("");

// First-time setup
const showFirstTimeSetup = ref(false);
const activationCode = ref("");
const setupPassword = ref("");
const setupConfirmPassword = ref("");

const form = reactive({
  welcome_enabled: false,
  welcome_text: "",
  verify_enabled: false,
  verify_type: "math",
  verify_timeout_sec: 60,
  verify_fail_action: "kick",
  qa_question: "",
  qa_answers: [],
  keyword_enabled: false,
  keywords: [],
  ad_enabled: false,
  nickname_enabled: false,
  bio_enabled: false,
  message_check_enabled: false,
  jev_model: "",
  moderation_rules: [],
});

const isChannel = computed(() => current.value?.chat?.type === "channel");
const readOnly = computed(() => !!current.value?.read_only || !current.value?.can_manage);

async function api(path, opt = {}) {
  const res = await fetch(path, {
    ...opt,
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", ...(opt.headers || {}) },
  });
  const data = await res.json().catch(() => null);
  if (!res.ok) {
    throw Object.assign(new Error(data?.error || `请求失败（${res.status}）`), { status: res.status, code: data?.code });
  }
  if (!data || typeof data !== "object") throw new Error("服务器未返回有效数据");
  return data;
}

async function loadConfig() {
  config.value = await api("/api/auth/config");
  if (!config.value.fixtures) config.value.fixtures = [];
  // Check owner status
  try {
    const status = await api("/api/auth/owner-status");
    config.value.owner_configured = status.configured;
    config.value.needs_first_time_setup = status.needs_first_time_setup;
  } catch {
    config.value.owner_configured = false;
    config.value.needs_first_time_setup = false;
  }
}

async function refreshMe() {
  try {
    const user = await api("/api/me");
    loadingChats.value = true;
    me.value = user;
    await refreshChats();
  } catch (requestError) {
    if (requestError.status !== 401) error.value = requestError.message;
  }
}

async function refreshChats() {
  const generation = ++chatsGeneration;
  loadingChats.value = true;
  chatsError.value = "";
  try {
    const data = await api("/api/chats");
    if (generation !== chatsGeneration) return;
    if (!Array.isArray(data.chats)) throw new Error("服务器未返回有效的群组列表");
    chats.value = data.chats;
    if (current.value && !chats.value.some(view => view.chat.id === current.value.chat.id)) {
      chatGeneration++;
      chatController?.abort();
      current.value = null;
      chatSaving.value = false;
      chatLoading.value = false;
      chatError.value = "该群组已不在可查看列表中。";
    }
  } catch (e) {
    if (generation === chatsGeneration) chatsError.value = e.message;
  } finally {
    if (generation === chatsGeneration) loadingChats.value = false;
  }
}

async function loginFixture(id) {
  error.value = "";
  try {
    await api("/api/auth/local-fixture", { method: "POST", body: JSON.stringify({ id }) });
    await refreshMe();
  } catch (e) {
    error.value = e.message;
  }
}

async function logout() {
  logoutError.value = "";
  try {
    await api("/api/auth/logout", { method: "POST", body: "{}" });
  } catch (requestError) {
    logoutError.value = requestError.message;
    return;
  }
  chatGeneration++;
  chatsGeneration++;
  chatController?.abort();
  me.value = null;
  chats.value = [];
  current.value = null;
  logs.value = [];
  audits.value = [];
  showOwnerLogin.value = false;
  showFirstTimeSetup.value = false;
  error.value = "";
  notice.value = "";
  chatsError.value = "";
  chatError.value = "";
  chatLoading.value = false;
  chatSaving.value = false;
  loadingChats.value = false;
}

function openTelegram() {
  const botUsername = config.value.bot_username;
  window.open(botUsername ? `https://t.me/${botUsername}` : "https://t.me/", "_blank", "noopener,noreferrer");
}

async function initialSetup() {
  error.value = "";
  notice.value = "";
  try {
    const data = await api("/api/auth/initial-setup", {
      method: "POST",
      body: JSON.stringify({
        activation_code: activationCode.value,
        password: setupPassword.value,
        confirm_password: setupConfirmPassword.value,
      }),
    });

    // Clear form
    activationCode.value = "";
    setupPassword.value = "";
    setupConfirmPassword.value = "";
    showFirstTimeSetup.value = false;

    if (data.owner) {
      loadingChats.value = true;
      me.value = data;
      await refreshChats();
      await loadConfig();
    } else {
      notice.value = data.message || "设置成功，请重新登录";
      await loadConfig();
    }
  } catch (e) {
    error.value = e.message;
  }
}

async function ownerLogin() {
  error.value = "";
  try {
    const data = await api("/api/auth/owner-login", {
      method: "POST",
      body: JSON.stringify({ password: ownerPassword.value }),
    });
    loadingChats.value = true;
    me.value = data;
    ownerPassword.value = "";
    showOwnerLogin.value = false;
    await refreshChats();
  } catch (e) {
    error.value = e.message;
  }
}

function fillForm(s) {
  form.welcome_enabled = !!s.welcome_enabled;
  form.welcome_text = s.welcome_text || "";
  form.verify_enabled = !!s.verify_enabled;
  form.verify_type = s.verify_type || "math";
  form.verify_timeout_sec = s.verify_timeout_sec || 60;
  form.jev_model = s.jev_model || "";
  form.verify_fail_action = s.verify_fail_action || "kick";
  form.qa_question = s.qa_question || "";
  form.qa_answers = [...(s.qa_answers || [])];
  form.keyword_enabled = !!s.keyword_enabled;
  form.keywords = [...(s.keywords || [])];
  form.ad_enabled = !!s.ad_enabled;
  form.nickname_enabled = !!s.nickname_enabled;
  form.bio_enabled = !!s.bio_enabled;
  form.message_check_enabled = !!s.message_check_enabled;
  chatRuleBaseline.value = copyRules(s.moderation_rules);
  form.moderation_rules = copyRules(s.moderation_rules);
  chatPenaltyBaseline.value = copyPenalties(s.penalties);
  Object.assign(penalties, penaltyDraft(s.penalties));
  chatJoinBaseline.value = joinDraft(s.join_request_screening);
  Object.assign(joinScreening, joinDraft(s.join_request_screening));
  keywordText.value = "";
  answerText.value = "";
}

async function readChatRecords(id, generation, signal) {
  const results = await Promise.allSettled([
    api(`/api/chats/${id}/logs`, { signal }),
    api(`/api/chats/${id}/audits`, { signal }),
  ]);
  if (generation !== chatGeneration) return;
  const [logResult, auditResult] = results;
  logs.value = logResult.value?.logs || [];
  audits.value = auditResult.value?.audits || [];
  chatRecordsError.value = results.some(result => result.status === "rejected") ? "部分记录未能读取。" : "";
}

async function openChat(id, reload = false) {
  const sameChat = String(current.value?.chat.id) === String(id);
  showMobileChatList.value = false;
  if (sameChat && (!reload || chatSaving.value)) return;
  const generation = ++chatGeneration;
  chatController?.abort();
  const controller = new AbortController();
  chatController = controller;
  chatLoading.value = true;
  chatError.value = "";
  if (!sameChat) {
    current.value = null;
    error.value = "";
    notice.value = "";
    targetId.value = "";
    minutes.value = 60;
    confirmAction.value = null;
    chatSaving.value = false;
    chatConflict.value = false;
    chatRecordsError.value = "";
    logs.value = [];
    audits.value = [];
  }
  try {
    const view = await api(`/api/chats/${id}`, { signal: controller.signal });
    if (generation !== chatGeneration) return;
    if (!view.settings || String(view.chat?.id) !== String(id)) throw new Error("服务器未返回对应的群组设置");
    current.value = view;
    fillForm(view.settings);
    error.value = "";
    notice.value = "";
    chatConflict.value = false;
    readChatRecords(id, generation, controller.signal);
  } catch (requestError) {
    if (generation !== chatGeneration) return;
    if (sameChat) error.value = `未能重新读取，当前草稿仍保留：${requestError.message}`;
    else chatError.value = requestError.message;
  } finally {
    if (generation === chatGeneration) chatLoading.value = false;
  }
}

function settingsBody() {
  const body = {
    keyword_enabled: form.keyword_enabled,
    keywords: form.keywords,
    ad_enabled: form.ad_enabled,
  };
  if (!isChannel.value) {
    Object.assign(body, {
      jev_model: form.jev_model.trim(),
      welcome_enabled: form.welcome_enabled,
      welcome_text: form.welcome_text,
      verify_enabled: form.verify_enabled,
      verify_type: form.verify_type,
      verify_timeout_sec: Number(form.verify_timeout_sec),
      verify_fail_action: form.verify_fail_action,
      qa_question: form.qa_question,
      qa_answers: form.qa_answers,
      nickname_enabled: form.nickname_enabled,
      bio_enabled: form.bio_enabled,
      message_check_enabled: form.message_check_enabled,
      ...rulePatch(form.moderation_rules, chatRuleBaseline.value),
      ...penaltyPatch(penalties, chatPenaltyBaseline.value),
      ...joinPatch(joinScreening, chatJoinBaseline.value),
    });
  }
  return body;
}

async function save() {
  if (chatSaving.value || chatConflict.value || readOnly.value) return;
  const generation = chatGeneration;
  const id = current.value.chat.id;
  if (keywordText.value.trim() || answerText.value.trim()) {
    error.value = "还有未加入列表的关键词或答案，请先点击对应的添加按钮。";
    return;
  }
  if (!isChannel.value && (Object.keys(penaltyFieldErrors.value).length || joinFieldError.value)) {
    error.value = "处罚或申请审核设置有误，请按各项提示修改后再保存。";
    return;
  }
  chatSaving.value = true;
  error.value = "";
  notice.value = "";
  try {
    const body = settingsBody();
    settingsSentKinds = {
      rules: Object.hasOwn(body, "moderation_rules"),
      penalties: Object.hasOwn(body, "penalties"),
      join: Object.hasOwn(body, "join_request_screening"),
    };
    const settings = await api(`/api/chats/${id}/settings`, {
      method: "PUT",
      body: JSON.stringify(body),
    });
    if (generation !== chatGeneration) return;
    if (!Object.hasOwn(settings, "moderation_rules")) {
      chatConflict.value = true;
      throw new Error("服务器未返回新的设置，请先重新读取。");
    }
    current.value = { ...current.value, settings };
    fillForm(settings);
    notice.value = "已保存";
  } catch (e) {
    if (generation !== chatGeneration) return;
    const failure = saveFailure(e, settingsSentKinds);
    if (failure.kind === "stale") chatConflict.value = true;
    error.value = failure.message;
  } finally {
    if (generation === chatGeneration) chatSaving.value = false;
  }
}

function addWord(list, text) {
  const v = text.trim();
  if (!v || list.includes(v)) return list;
  return [...list, v];
}

// Moderation rule helpers
function addModerationRule(list) {
  const newRule = {
    id: `rule_${crypto.randomUUID().replaceAll("-", "").slice(0, 26)}`,
    kind: "keyword",
    pattern: "",
    scope: "message",
    mode: "direct",
    action: "mute",
  };
  return [...list, newRule];
}

function removeModerationRule(list, id) {
  return list.filter(r => r.id !== id);
}

async function act(path, body) {
  const generation = chatGeneration;
  const id = current.value.chat.id;
  error.value = "";
  notice.value = "";
  try {
    await api(`/api/chats/${id}${path}`, {
      method: "POST",
      body: JSON.stringify(body || {}),
    });
    if (generation !== chatGeneration) return;
    if (path === "/open" || path === "/close") current.value.settings.group_closed = path === "/close";
    notice.value = "已执行";
    confirmAction.value = null;
    readChatRecords(id, generation, chatController?.signal);
  } catch (e) {
    if (generation === chatGeneration) error.value = e.message;
  }
}

function prepareAction(type, params, label) {
  confirmAction.value = { type, params, label };
}

function executeConfirmedAction() {
  if (!confirmAction.value) return;
  const { type, params } = confirmAction.value;
  act(type, params);
}

function typeLabel(t) {
  if (t === "channel") return "频道";
  if (t === "supergroup") return "超级群";
  if (t === "group") return "群组";
  return t;
}

onMounted(async () => {
  try {
    await loadConfig();
  } catch (requestError) {
    error.value = requestError.message;
  }

  // Show first-time setup if needed
  if (config.value.needs_first_time_setup) {
    showFirstTimeSetup.value = true;
  } else {
    await refreshMe();
  }
});
</script>

<template>
  <div :class="{ app: !me?.owner }">
    <!-- Mobile header with chat selector -->
    <div v-if="me && !me.owner && chats.length > 0" class="mobile-header">
      <button class="chat-selector" @click="showMobileChatList = !showMobileChatList">
        <span class="icon">≡</span>
        <div v-if="current" class="current-chat-info">
          <strong>{{ current.chat.title || "未命名" }}</strong>
          <small>{{ typeLabel(current.chat.type) }}</small>
        </div>
        <div v-else class="current-chat-info">
          <strong>选择群组</strong>
          <small>{{ chats.length }} 个可用</small>
        </div>
      </button>
    </div>

    <!-- Mobile chat list overlay -->
    <div v-if="!me?.owner && showMobileChatList" class="mobile-overlay" @click="showMobileChatList = false">
      <div class="mobile-chat-list" @click.stop>
        <div class="mobile-chat-header">
          <h2>切换群组</h2>
          <button class="close-btn" @click="showMobileChatList = false">×</button>
        </div>
        <ul>
          <li v-for="c in chats" :key="c.chat.id">
            <button
              :class="{ on: current && current.chat.id === c.chat.id }"
              @click="openChat(c.chat.id)"
            >
              <b>{{ c.chat.title || "未命名" }}</b>
              <span>{{ typeLabel(c.chat.type) }} {{ c.read_only ? "只读" : "" }}</span>
            </button>
          </li>
        </ul>
      </div>
    </div>

    <aside v-if="!me?.owner">
      <div class="brand">
        <span>QunGuan</span>
        <small>群管理台</small>
      </div>
      <template v-if="me">
        <div class="user-info">
          <p class="who">{{ me.first_name }} <code>{{ me.id }}</code></p>
        </div>
        <div class="sidebar-actions">
          <button class="btn-logout" @click="logout">{{ me.first_name }} · 退出</button>
        </div>
        <div class="chat-list">
          <h3 class="section-title">我的群组</h3>
          <div v-if="loadingChats" class="loading-state">
            <p>加载中...</p>
          </div>
          <div v-else-if="chatsError" class="error-state">
            <p><strong>加载失败</strong></p>
            <button class="btn-primary btn-small" @click="refreshChats">重试</button>
          </div>
          <ul v-else-if="chats.length > 0" class="chat-list-compact">
            <li class="list-header">
              <span class="count-badge">{{ chats.length }}</span>
            </li>
            <li v-for="c in chats" :key="c.chat.id">
              <button
                :class="{ on: current && current.chat.id === c.chat.id }"
                @click="openChat(c.chat.id)"
              >
                <b>{{ c.chat.title || "未命名" }}</b>
                <span class="chat-meta">
                  <span class="type">{{ typeLabel(c.chat.type) }}</span>
                  <span v-if="c.read_only" class="badge">只读</span>
                </span>
              </button>
            </li>
          </ul>
          <div v-else class="empty-state">
            <p class="empty-icon">∅</p>
            <p class="empty-text">暂无群组</p>
          </div>
        </div>
      </template>
      <template v-else>
        <div class="auth-panel">
          <p class="auth-note">登录基于 Telegram 签名验证。</p>
          <div v-if="config.local_fixture" class="fixtures">
            <p class="fixture-note">测试夹具</p>
            <button v-for="f in config.fixtures" :key="f.id" class="fixture-btn" @click="loginFixture(f.id)">
              {{ f.label }}
            </button>
          </div>
          <div class="owner-auth">
            <button class="btn-secondary" @click="showOwnerLogin = !showOwnerLogin">
              {{ showOwnerLogin ? "✕" : "👤" }} 所有者
            </button>
          </div>
        </div>
      </template>
    </aside>
    <component
      :is="me?.owner ? OwnerWorkspace : 'main'"
      v-bind="me?.owner ? { api, me, chats, loadingChats, chatsError, chatLoading, chatError, current, logoutError } : {}"
      @open-chat="openChat"
      @refresh-chats="refreshChats"
      @logout="logout"
    >
      <div v-if="!me?.owner && (logoutError || chatError)" class="error" role="alert">{{ logoutError || chatError }}</div>
      <div v-if="error" class="error" role="alert">
        <strong>错误：</strong>{{ error }}
      </div>
      <div v-if="notice" class="notice" role="status">{{ notice }}</div>

      <!-- Confirmation dialog -->
      <div v-if="confirmAction" class="modal-overlay" @click="confirmAction = null">
        <div class="modal confirm-dialog" @click.stop>
          <h2>确认操作</h2>
          <p class="confirm-message">{{ confirmAction.label }}</p>
          <div class="confirm-target" v-if="current">
            <p><strong>当前群组：</strong>{{ current.chat.title }}</p>
            <p v-if="confirmAction.params.target_id">
              <strong>目标用户 ID：</strong>{{ confirmAction.params.target_id }}
            </p>
            <p v-if="confirmAction.params.minutes">
              <strong>禁言时长：</strong>{{ confirmAction.params.minutes }} 分钟
            </p>
          </div>
          <div class="modal-actions">
            <button class="btn-primary" @click="executeConfirmedAction">确认执行</button>
            <button class="btn-secondary" @click="confirmAction = null">取消</button>
          </div>
        </div>
      </div>

      <!-- First-time setup form -->
      <section v-if="showFirstTimeSetup" class="sheet first-time-setup">
        <h2>首次设置</h2>
        <p class="hint">欢迎使用群管。首次使用需要设置管理员密码。</p>
        <div class="info-box">
          <h3>安全说明</h3>
          <ul>
            <li>首次设置只能在本机完成，拒绝公网抢注</li>
            <li>激活码仅可使用一次，使用后立即失效</li>
            <li>请设置强密码（至少 12 个字符）</li>
            <li>完成设置后请妥善保管密码</li>
          </ul>
        </div>
        <form @submit.prevent="initialSetup">
          <div class="form-group">
            <label for="activation-code">激活码</label>
            <p class="field-note">激活码已通过受控渠道提供，请从本机安全文件获取</p>
            <input
              id="activation-code"
              type="text"
              v-model="activationCode"
              placeholder="请输入激活码"
              required
              autocomplete="off"
            />
          </div>
          <div class="form-group">
            <label for="setup-password">设置密码</label>
            <p class="field-note">至少 12 个字符</p>
            <input
              id="setup-password"
              type="password"
              v-model="setupPassword"
              placeholder="请输入密码"
              required
              minlength="12"
            />
          </div>
          <div class="form-group">
            <label for="confirm-password">确认密码</label>
            <input
              id="confirm-password"
              type="password"
              v-model="setupConfirmPassword"
              placeholder="请再次输入密码"
              required
              minlength="12"
            />
          </div>
          <button type="submit" class="btn-primary btn-large">完成设置</button>
        </form>
      </section>

      <!-- Owner login form -->
      <section v-if="showOwnerLogin && !showFirstTimeSetup" class="sheet owner-form">
        <h2>所有者登录</h2>
        <p class="hint">登录后可使用所有者工作台。</p>
        <form @submit.prevent="ownerLogin">
          <div class="form-group">
            <label for="owner-password">所有者密码</label>
            <input
              id="owner-password"
              type="password"
              v-model="ownerPassword"
              placeholder="请输入密码"
              required
            />
          </div>
          <div class="form-actions">
            <button type="submit" class="btn-primary">登录</button>
            <button type="button" class="btn-secondary" @click="showOwnerLogin = false">取消</button>
          </div>
        </form>
      </section>

      <section v-if="!me && !showOwnerLogin && !showFirstTimeSetup" class="hero">
        <div class="hero-container">
          <div class="hero-header">
            <h1>QunGuan</h1>
            <p class="hero-subtitle">Telegram 群组管理台</p>
          </div>
          <div class="feature-list">
            <div class="feature">
              <span class="feature-icon">📋</span>
              <h3>统一管理</h3>
              <p>在一处查看和编辑所有群组设置</p>
            </div>
            <div class="feature">
              <span class="feature-icon">🔐</span>
              <h3>权限控制</h3>
              <p>基于 Telegram 签名验证身份</p>
            </div>
            <div class="feature">
              <span class="feature-icon">✅</span>
              <h3>内容审核</h3>
              <p>入群验证、关键词检查、成员管理</p>
            </div>
          </div>
        </div>
      </section>

      <section v-else-if="me && !me.owner && !current" class="hero">
        <div class="hero-container">
          <div v-if="loadingChats" class="status-box loading">
            <p class="status-icon">⏳</p>
            <h2>正在加载群组...</h2>
            <p>请稍候，获取权限群组列表中</p>
          </div>

          <div v-else-if="chatsError" class="status-box error">
            <p class="status-icon">⚠</p>
            <h2>加载失败</h2>
            <p class="status-detail">{{ chatsError }}</p>
            <button class="btn-primary" @click="refreshChats">重试加载</button>
          </div>

          <div v-else-if="chats.length === 0" class="status-box empty">
            <p class="status-icon">∅</p>
            <h2>暂无群组</h2>
            <p>仅显示你可以管理的群组和频道。也可在 Telegram 私聊中使用群管面板。</p>
            <div class="actions-group">
              <button class="btn-primary btn-large" @click="openTelegram">打开 Telegram</button>
              <button class="btn-secondary" @click="refreshChats">
                🔄 刷新列表
              </button>
            </div>
          </div>

          <div v-else class="status-box success">
            <p class="status-icon">👈</p>
            <h2>选择左侧群组管理</h2>
            <p>共有 <strong>{{ chats.length }}</strong> 个群组可管理</p>
          </div>
        </div>
      </section>
      <section v-else-if="current" class="sheet">
        <header>
          <div>
            <h1>{{ current.chat.title }}</h1>
            <p>群 ID {{ current.chat.id }} · {{ typeLabel(current.chat.type) }}</p>
            <p class="hint">你的权限：{{ current.role === 'owner_view' ? '所有者只读查看' : current.role === 'creator' ? '群主' : current.role === 'administrator' ? '管理员' : current.role }} · {{ readOnly ? '不能修改此群设置' : '可修改此群设置' }}</p>
          </div>
          <div class="flags">
            <span>机器人限制成员 {{ current.bot_can_restrict ? "有" : "无" }}</span>
            <span>机器人删除消息 {{ current.bot_can_delete ? "有" : "无" }}</span>
            <span>机器人邀请用户 {{ current.bot_can_invite_users === true ? "有" : current.bot_can_invite_users === false ? "无" : "未知" }}</span>
          </div>
        </header>

        <form @submit.prevent="save">
          <fieldset class="chat-form-fields" :disabled="chatSaving || chatLoading">
            <legend class="ow-visually-hidden">群组设置</legend>
          <fieldset>
            <legend>关键词与广告</legend>
            <label v-if="!isChannel">本群 JEV 模型
              <input v-model.trim="form.jev_model" maxlength="128" placeholder="留空使用系统默认模型" :disabled="readOnly" />
            </label>
            <label><input type="checkbox" v-model="form.keyword_enabled" :disabled="readOnly" /> 关键词检查</label>
            <label><input type="checkbox" v-model="form.ad_enabled" :disabled="readOnly" /> 广告识别</label>
            <p class="hint">词表会交给模型接口，本地不直接按词处罚。接口超时或失败时不处罚。</p>
            <div class="pills">
              <span v-for="(w, i) in form.keywords" :key="w">{{ w }} <button type="button" :disabled="readOnly" @click="form.keywords.splice(i, 1)">×</button></span>
            </div>
            <div class="row" v-if="!readOnly">
              <input v-model="keywordText" placeholder="添加一个关键词" />
              <button type="button" @click="form.keywords = addWord(form.keywords, keywordText); keywordText = ''">添加</button>
            </div>
            <ModulePenalties v-if="!isChannel" :modules="['keyword', 'ad']" :draft="penalties" :baseline="chatPenaltyBaseline" :form="form" :errors="penaltyFieldErrors" :disabled="readOnly" :bot-can-restrict="current.bot_can_restrict" />
          </fieldset>

          <fieldset v-if="!isChannel">
            <legend>入群与欢迎</legend>
            <label><input type="checkbox" v-model="form.welcome_enabled" :disabled="readOnly" /> 欢迎语</label>
            <textarea v-model="form.welcome_text" :disabled="readOnly" rows="3"></textarea>
            <label><input type="checkbox" v-model="form.verify_enabled" :disabled="readOnly" /> 入群验证</label>
            <div class="row">
              <select v-model="form.verify_type" :disabled="readOnly">
                <option value="image">图片</option>
                <option value="grid">网格</option>
                <option value="math">算术</option>
                <option value="qa">问答</option>
              </select>
              <input type="number" min="1" max="900" v-model.number="form.verify_timeout_sec" :disabled="readOnly" />
            </div>
            <input v-model="form.qa_question" :disabled="readOnly" placeholder="自定义问题" />
            <div class="pills">
              <span v-for="(w, i) in form.qa_answers" :key="w">{{ w }} <button type="button" :disabled="readOnly" @click="form.qa_answers.splice(i, 1)">×</button></span>
            </div>
            <div class="row" v-if="!readOnly">
              <input v-model="answerText" placeholder="可接受的答案" />
              <button type="button" @click="form.qa_answers = addWord(form.qa_answers, answerText); answerText = ''">添加</button>
            </div>
            <ModulePenalties :modules="['verify_failure']" :draft="penalties" :baseline="chatPenaltyBaseline" :form="form" :errors="penaltyFieldErrors" :disabled="readOnly" :bot-can-restrict="current.bot_can_restrict" />
          </fieldset>

          <fieldset v-for="item in isChannel ? [] : profileChecks" :key="item.scope">
            <legend>{{ item.label }}</legend>
            <label><input type="checkbox" v-model="form[item.flag]" :disabled="readOnly" /> 启用{{ item.label }}</label>
            <ModulePenalties :modules="[item.scope]" :draft="penalties" :baseline="chatPenaltyBaseline" :form="form" :errors="penaltyFieldErrors" :disabled="readOnly" :bot-can-restrict="current.bot_can_restrict" />
          </fieldset>

          <fieldset v-if="!isChannel">
            <legend>入群申请审核</legend>
            <JoinRequestScreening :draft="joinScreening" :error="joinFieldError" :disabled="readOnly" :chat-type="current.chat.type" :bot-can-invite="current.bot_can_invite_users ?? null" />
          </fieldset>

          <fieldset v-if="!isChannel">
            <legend>本地硬规则</legend>
            <p class="field-note">本地规则优先于 JEV 复核。设置命中即处理或提交 JEV 复核。</p>
            <div class="rules-container">
              <div v-for="(rule, idx) in form.moderation_rules" :key="rule.id" class="rule-card">
                <div class="rule-header">
                  <label><input type="checkbox" v-model="rule.disabled" :true-value="true" :false-value="false" :disabled="readOnly" /> 停用</label>
                  <select v-model="rule.kind" class="rule-select" :disabled="readOnly">
                    <option value="keyword">关键词</option>
                    <option value="domain">域名</option>
                  </select>
                  <input v-model="rule.pattern" placeholder="输入规则内容" class="rule-input" :disabled="readOnly" />
                  <button v-if="!readOnly" type="button" class="btn-icon" @click="form.moderation_rules = removeModerationRule(form.moderation_rules, rule.id)" title="删除规则">×</button>
                </div>
                <div class="rule-row">
                  <div class="form-group">
                    <label class="small-label">检查范围</label>
                    <select v-model="rule.scope" :disabled="readOnly">
                      <option value="message">发言</option>
                      <option value="nickname">昵称</option>
                      <option value="bio">简介</option>
                    </select>
                  </div>
                  <div class="form-group">
                    <label class="small-label">处理方式</label>
                    <select v-model="rule.mode" :disabled="readOnly" @change="(e) => { if (rule.mode === 'review') rule.action = ''; }">
                      <option value="direct">命中即处理</option>
                      <option value="review">JEV 复核</option>
                    </select>
                  </div>
                  <div v-if="rule.mode === 'direct'" class="form-group">
                    <label class="small-label">处罚</label>
                    <select v-model="rule.action" :disabled="readOnly">
                      <option value="">-- 选择处罚 --</option>
                      <option value="allow">明确放行</option>
                      <option value="delete">删除</option>
                      <option value="mute">限制发言</option>
                      <option value="kick">踢出</option>
                    </select>
                  </div>
                </div>
              </div>
            </div>
            <button v-if="!readOnly" type="button" class="btn-secondary" @click="form.moderation_rules = addModerationRule(form.moderation_rules)">➕ 添加规则</button>
          </fieldset>

          <p v-if="isChannel" class="hint">频道只保留关键词和广告识别。入群验证、欢迎、禁言、踢人、开关群都不在这里。</p>
          <button v-if="!readOnly" type="submit" :disabled="chatConflict">{{ chatSaving ? '正在保存…' : `保存到「${current.chat.title || '未命名'}」` }}</button>
          <p v-else class="hint">当前是只读。所有者可以查看，但不能代替管理员改设置。</p>
          <div v-if="chatConflict" class="error" role="alert">
            <p>规则基线已失效。当前草稿未被覆盖，请记录需要的改动，再重新读取后手动编辑。</p>
            <button type="button" class="btn-secondary" @click="openChat(current.chat.id, true)">放弃当前改动并重新读取</button>
          </div>
          </fieldset>
        </form>

        <div v-if="!isChannel && !readOnly" class="ops">
          <h2>成员与群状态</h2>
          <div class="actions-grid">
            <div class="action-group">
              <label for="target-id">目标用户 ID</label>
              <input
                id="target-id"
                v-model="targetId"
                type="number"
                placeholder="输入用户 ID"
              />
            </div>
            <div class="action-group">
              <label for="mute-minutes">禁言时长（分钟）</label>
              <input
                id="mute-minutes"
                type="number"
                v-model.number="minutes"
                min="1"
              />
            </div>
          </div>
          <div class="action-buttons">
            <button
              type="button"
              class="btn-warning"
              :disabled="!targetId"
              @click="prepareAction('/mute', { target_id: Number(targetId), minutes }, `禁言用户 ${targetId}，时长 ${minutes} 分钟`)"
            >
              禁言
            </button>
            <button
              type="button"
              class="btn-primary"
              :disabled="!targetId"
              @click="prepareAction('/unmute', { target_id: Number(targetId) }, `解除用户 ${targetId} 的禁言`)"
            >
              解除禁言
            </button>
            <button
              type="button"
              class="btn-danger"
              :disabled="!targetId"
              @click="prepareAction('/kick', { target_id: Number(targetId) }, `踢出用户 ${targetId}`)"
            >
              踢出
            </button>
          </div>
          <div class="group-status">
            <p class="status-label">
              群发言状态：
              <span :class="current.settings.group_closed ? 'status-closed' : 'status-open'">
                {{ current.settings.group_closed ? "已关闭" : "正常开启" }}
              </span>
            </p>
            <div class="action-buttons">
              <button
                type="button"
                class="btn-danger"
                :disabled="current.settings.group_closed"
                @click="prepareAction('/close', {}, `关闭群 ${current.chat.title} 的发言权限`)"
              >
                关闭群发言
              </button>
              <button
                type="button"
                class="btn-primary"
                :disabled="!current.settings.group_closed"
                @click="prepareAction('/open', {}, `恢复群 ${current.chat.title} 的发言权限`)"
              >
                恢复发言
              </button>
            </div>
          </div>
        </div>

        <p v-if="chatRecordsError" role="alert" class="error">{{ chatRecordsError }}</p>
        <div class="split">
          <div>
            <h2>加入与权限记录</h2>
            <ol>
              <li v-for="a in audits" :key="a.id"><code>{{ a.kind }}</code> {{ a.detail }}</li>
            </ol>
          </div>
          <div>
            <h2>判断记录</h2>
            <ol>
              <li v-for="a in logs" :key="a.id"><code>{{ a.kind }}</code> {{ a.outcome }} <span>{{ a.detail }}</span></li>
            </ol>
          </div>
        </div>
      </section>
    </component>
  </div>
</template>

<style>
:root {
  color-scheme: light;
  --ink: #1c2430;
  --paper: #f3efe6;
  --card: #fffdf8;
  --line: #d9d1c3;
  --green: #0f6e56;
  --green-hover: #0d5d4a;
  --red: #8d2f2f;
  --red-hover: #6b2323;
  --orange: #c5721a;
  --orange-hover: #a05e15;
  --focus: #2563eb;
  --text-secondary: #5c6570;
}

* {
  box-sizing: border-box;
}

body {
  margin: 0;
  font-family: "Segoe UI", "Microsoft YaHei", "PingFang SC", sans-serif;
  color: var(--ink);
  background: var(--paper);
  line-height: 1.6;
}

button, input, select, textarea {
  font: inherit;
  color: inherit;
}

button {
  border-radius: 4px;
  transition: all 0.2s ease;
  min-height: 44px;
  min-width: 44px;
}

button:hover:not(:disabled) {
  transform: translateY(-1px);
  box-shadow: 0 2px 4px rgba(0, 0, 0, 0.1);
}

button:focus-visible {
  outline: 2px solid var(--focus);
  outline-offset: 2px;
}

button:disabled {
  opacity: 0.5;
  cursor: not-allowed;
}

input:focus-visible,
select:focus-visible,
textarea:focus-visible {
  outline: 2px solid var(--focus);
  outline-offset: 1px;
}

/* Mobile header */
.mobile-header {
  display: none;
  background: var(--ink);
  padding: 12px;
  position: sticky;
  top: 0;
  z-index: 100;
}

.chat-selector {
  width: 100%;
  display: flex;
  align-items: center;
  gap: 12px;
  background: #2a3340;
  color: #f3efe6;
  border: 1px solid #3c4656;
  padding: 12px;
  text-align: left;
  min-height: 56px;
}

.chat-selector .icon {
  font-size: 24px;
  line-height: 1;
}

.current-chat-info {
  flex: 1;
  display: flex;
  flex-direction: column;
  gap: 2px;
}

.current-chat-info strong {
  font-size: 16px;
}

.current-chat-info small {
  font-size: 13px;
  color: #b7ad9f;
}

/* Mobile overlay */
.mobile-overlay {
  display: none;
  position: fixed;
  inset: 0;
  background: rgba(0, 0, 0, 0.5);
  z-index: 200;
  animation: fadeIn 0.2s ease;
}

.mobile-chat-list {
  position: absolute;
  top: 0;
  left: 0;
  width: 85%;
  max-width: 320px;
  height: 100%;
  background: var(--ink);
  color: #f3efe6;
  overflow-y: auto;
  animation: slideIn 0.3s ease;
}

.mobile-chat-header {
  display: flex;
  justify-content: space-between;
  align-items: center;
  padding: 16px;
  border-bottom: 1px solid #3c4656;
}

.mobile-chat-header h2 {
  font-size: 18px;
  margin: 0;
}

.close-btn {
  font-size: 32px;
  line-height: 1;
  background: none;
  border: none;
  color: #f3efe6;
  padding: 0;
  min-width: 32px;
  min-height: 32px;
}

@keyframes fadeIn {
  from { opacity: 0; }
  to { opacity: 1; }
}

@keyframes slideIn {
  from { transform: translateX(-100%); }
  to { transform: translateX(0); }
}

/* Layout */
.app {
  display: grid;
  grid-template-columns: 280px 1fr;
  min-height: 100vh;
}

aside {
  background: var(--ink);
  color: #f3efe6;
  padding: 24px 18px;
  overflow-y: auto;
}

.brand {
  display: flex;
  flex-direction: column;
  gap: 4px;
  margin-bottom: 24px;
}

.brand span {
  font-size: 28px;
  letter-spacing: 0.08em;
  font-weight: 600;
}

.brand small {
  font-size: 13px;
  color: #b7ad9f;
}

.user-info {
  margin-bottom: 16px;
  padding: 12px;
  background: rgba(255, 255, 255, 0.05);
  border-radius: 6px;
}

.who {
  margin: 0;
  font-size: 15px;
  display: flex;
  align-items: center;
  gap: 8px;
  flex-wrap: wrap;
}

.tag {
  display: inline-block;
  background: var(--green);
  color: white;
  padding: 2px 8px;
  border-radius: 3px;
  font-size: 12px;
  margin: 8px 0 0 0;
}

.permission-note {
  font-size: 13px;
  color: #b7ad9f;
  margin: 8px 0 16px 0;
  line-height: 1.5;
}

.sidebar-actions {
  display: flex;
  flex-direction: column;
  gap: 8px;
  margin-bottom: 20px;
}

aside button {
  width: 100%;
  text-align: left;
  background: transparent;
  color: #f3efe6;
  border: 1px solid #3c4656;
  padding: 10px 12px;
  min-height: 44px;
}

aside button:hover:not(:disabled) {
  background: rgba(255, 255, 255, 0.08);
  border-color: #4a5464;
}

aside button.on {
  border-color: #d7b15e;
  background: rgba(215, 177, 94, 0.1);
}

.ghost {
  width: auto;
}

.btn-logout {
  color: #9ca3af !important;
  border-color: #374151 !important;
  font-size: 13px;
  padding: 6px 12px !important;
  background: transparent !important;
}

.btn-logout:hover {
  color: #e5e7eb !important;
  border-color: #4b5563 !important;
  background: rgba(255, 255, 255, 0.05) !important;
}

.actions-group {
  display: flex;
  gap: 12px;
  margin-top: 24px;
  flex-wrap: wrap;
}

.btn-large {
  padding: 14px 28px !important;
  font-size: 16px !important;
  font-weight: 600 !important;
}

.btn-small {
  padding: 6px 12px !important;
  font-size: 13px !important;
}

.count-badge {
  display: inline-block;
  background: #0f7360;
  color: #dcfce7;
  padding: 2px 10px;
  border-radius: 12px;
  font-size: 12px;
  font-weight: 600;
}

.chat-list-compact {
  padding: 0;
  margin: 0;
  list-style: none;
}

.chat-list-compact .list-header {
  margin-bottom: 8px;
  padding: 0;
}

.section-title {
  font-size: 13px;
  text-transform: uppercase;
  letter-spacing: 0.05em;
  color: #b7ad9f;
  margin: 0 0 12px 0;
  font-weight: 600;
}

/* Loading, error, and empty states */
.loading-state,
.error-state,
.empty-state {
  padding: 24px;
  text-align: center;
  border-radius: 6px;
  margin-top: 12px;
}

.loading-state {
  background: #f0f4f8;
  color: var(--text-secondary);
}

.loading-state p {
  margin: 0;
  font-size: 14px;
}

.error-state {
  background: #f8e6e6;
  border: 1px solid #f4c8c8;
}

.error-state p {
  margin: 4px 0;
}

.error-state strong {
  color: var(--red);
}

.error-detail {
  font-size: 13px;
  color: var(--text-secondary);
  margin-bottom: 12px !important;
}

.error-state button {
  margin-top: 12px;
}

.empty-state {
  background: #f9fafb;
  padding: 32px 24px;
  border: 1px dashed var(--line);
}

.empty-icon {
  font-size: 48px;
  margin: 0 0 16px 0;
  line-height: 1;
}

.empty-text {
  color: var(--text-secondary);
  margin: 0;
  font-size: 15px;
  font-weight: 500;
}

.hero {
  margin: 32px 0;
}

.hero-container {
  max-width: 900px;
  margin: 0 auto;
}

.hero-header {
  text-align: center;
  margin-bottom: 48px;
  padding: 40px 0;
}

.hero-header h1 {
  font-size: 44px;
  font-weight: 700;
  letter-spacing: -0.02em;
  margin: 0 0 8px 0;
  color: var(--green);
}

.hero-subtitle {
  font-size: 18px;
  color: var(--text-secondary);
  margin: 0;
  line-height: 1.4;
}

.feature-list {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(240px, 1fr));
  gap: 24px;
  margin-bottom: 48px;
}

.feature {
  background: var(--card);
  padding: 28px 24px;
  border-radius: 8px;
  border: 1px solid var(--line);
  text-align: center;
  transition: all 0.3s ease;
}

.feature:hover {
  border-color: var(--green);
  box-shadow: 0 4px 12px rgba(15, 110, 86, 0.1);
}

.feature-icon {
  display: block;
  font-size: 44px;
  margin-bottom: 16px;
  line-height: 1;
}

.feature h3 {
  font-size: 17px;
  margin: 0 0 12px 0;
  color: var(--ink);
  font-weight: 600;
}

.feature p {
  margin: 0;
  font-size: 14px;
  color: var(--text-secondary);
  line-height: 1.6;
}

.status-box {
  background: var(--card);
  border-radius: 8px;
  padding: 48px 32px;
  text-align: center;
  border: 1px solid var(--line);
  min-height: 400px;
  display: flex;
  flex-direction: column;
  justify-content: center;
  align-items: center;
}

.status-box.loading {
  border: 2px solid #e5f3ee;
  background: #f9fefb;
}

.status-box.error {
  border: 2px solid #f4c8c8;
  background: #fef8f8;
}

.status-box.empty {
  border: 2px dashed var(--line);
  background: #fafbfc;
}

.status-box.success {
  border: 2px solid #c1e4d5;
  background: #f0f9f7;
}

.status-icon {
  font-size: 56px;
  margin-bottom: 16px;
  line-height: 1;
  display: block;
}

.status-box h2 {
  font-size: 24px;
  margin: 0 0 12px 0;
  font-weight: 600;
  color: var(--ink);
}

.status-box p {
  font-size: 15px;
  color: var(--text-secondary);
  margin: 0 0 24px 0;
  line-height: 1.6;
}

.status-detail {
  font-size: 13px;
  background: rgba(0, 0, 0, 0.03);
  padding: 12px;
  border-radius: 4px;
  margin: 12px 0 24px 0 !important;
  font-family: "Cascadia Mono", monospace;
  color: var(--red);
  word-break: break-all;
}

.next-steps {
  text-align: left;
  background: rgba(0, 0, 0, 0.02);
  padding: 24px;
  border-radius: 6px;
  margin-top: 24px;
  border-left: 3px solid var(--green);
}

.next-steps .step {
  font-size: 14px;
  line-height: 1.8;
  margin: 0;
  color: var(--text-secondary);
}

.next-steps .owner-step {
  color: var(--orange);
  font-weight: 500;
  border-left-color: var(--orange);
}

.next-steps strong {
  color: var(--ink);
  font-weight: 600;
}

.auth-panel {
  margin-top: 20px;
}

.auth-note {
  font-size: 14px;
  color: #b7ad9f;
  margin: 0 0 16px 0;
  line-height: 1.6;
}

.role-badge {
  display: inline-block;
  background: var(--green);
  color: white;
  padding: 4px 10px;
  border-radius: 3px;
  font-size: 12px;
  margin: 8px 0 0 0 !important;
  font-weight: 600;
}

.chat-list ul {
  list-style: none;
  padding: 0;
  margin: 0;
}

.chat-list ul button {
  display: flex;
  flex-direction: column;
  align-items: flex-start;
  gap: 4px;
}

.chat-list ul button b {
  font-size: 15px;
  font-weight: 500;
}

.chat-meta {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
  font-size: 12px;
  color: #b7ad9f;
}

.badge, .role {
  background: rgba(255, 255, 255, 0.1);
  padding: 1px 6px;
  border-radius: 3px;
}

.empty, .lead, .auth-note {
  font-size: 14px;
  color: #b7ad9f;
  line-height: 1.6;
}

.fixture-note {
  font-size: 13px;
  color: #f9d87a;
  margin-bottom: 12px;
  padding: 8px;
  background: rgba(249, 216, 122, 0.1);
  border-radius: 4px;
}

.fixture-btn {
  margin: 6px 0;
}

/* Main content */
main {
  padding: 28px;
  overflow-y: auto;
}

code {
  font-family: "Cascadia Mono", "Consolas", ui-monospace, monospace;
  font-size: 12px;
  background: rgba(0, 0, 0, 0.05);
  padding: 2px 4px;
  border-radius: 3px;
}

/* Alert boxes */
.error, .notice {
  padding: 12px 16px;
  border-radius: 6px;
  margin-bottom: 16px;
  line-height: 1.5;
}

.error {
  background: #f8e6e6;
  color: var(--red);
  border: 1px solid #f4c8c8;
}

.notice {
  background: #e5f3ee;
  color: var(--green);
  border: 1px solid #c1e4d5;
}

/* Modal */
.modal-overlay {
  position: fixed;
  inset: 0;
  background: rgba(0, 0, 0, 0.6);
  display: flex;
  align-items: center;
  justify-content: center;
  z-index: 1000;
  animation: fadeIn 0.2s ease;
}

.modal {
  background: var(--card);
  border-radius: 8px;
  padding: 24px;
  max-width: 500px;
  width: 90%;
  box-shadow: 0 8px 24px rgba(0, 0, 0, 0.2);
  animation: modalIn 0.3s ease;
}

@keyframes modalIn {
  from {
    opacity: 0;
    transform: scale(0.9) translateY(-20px);
  }
  to {
    opacity: 1;
    transform: scale(1) translateY(0);
  }
}

.confirm-dialog h2 {
  margin: 0 0 16px 0;
  font-size: 20px;
}

.confirm-message {
  font-size: 16px;
  margin-bottom: 16px;
  line-height: 1.6;
}

.confirm-target {
  background: #fff8e1;
  padding: 12px;
  border-radius: 4px;
  margin-bottom: 20px;
  border: 1px solid #f9d87a;
}

.confirm-target p {
  margin: 4px 0;
  font-size: 14px;
}

.modal-actions {
  display: flex;
  gap: 12px;
  justify-content: flex-end;
}

/* Buttons */
.btn-primary, .btn-secondary, .btn-danger, .btn-warning, .btn-large {
  border: none;
  padding: 10px 20px;
  border-radius: 6px;
  font-weight: 500;
  cursor: pointer;
  min-height: 44px;
}

.btn-primary {
  background: var(--green);
  color: white;
}

.btn-primary:hover:not(:disabled) {
  background: var(--green-hover);
}

.btn-secondary {
  background: #e5e7eb;
  color: var(--ink);
}

.btn-secondary:hover:not(:disabled) {
  background: #d1d5db;
}

.btn-danger {
  background: var(--red);
  color: white;
}

.btn-danger:hover:not(:disabled) {
  background: var(--red-hover);
}

.btn-warning {
  background: var(--orange);
  color: white;
}

.btn-warning:hover:not(:disabled) {
  background: var(--orange-hover);
}

.btn-large {
  padding: 14px 24px;
  font-size: 16px;
  min-height: 52px;
}

/* Hero */
.hero {
  max-width: 800px;
  margin: 40px auto;
}

.hero h1 {
  font-weight: 600;
  letter-spacing: -0.03em;
  margin: 0 0 16px 0;
  font-size: 32px;
}

.hero-note {
  font-size: 16px;
  color: var(--text-secondary);
  line-height: 1.6;
}

.feature-list {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(220px, 1fr));
  gap: 24px;
  margin-top: 32px;
}

.feature {
  background: var(--card);
  padding: 20px;
  border-radius: 8px;
  border: 1px solid var(--line);
}

.feature h3 {
  font-size: 18px;
  margin: 0 0 8px 0;
  color: var(--green);
}

.feature p {
  margin: 0;
  font-size: 14px;
  color: var(--text-secondary);
  line-height: 1.6;
}

/* Sheet */
.sheet {
  background: var(--card);
  border: 1px solid var(--line);
  padding: 24px;
  border-radius: 8px;
  margin-bottom: 20px;
}

.sheet h1 {
  font-weight: 600;
  letter-spacing: -0.03em;
  margin: 0 0 8px 0;
  font-size: 24px;
}

.sheet h2 {
  font-size: 18px;
  margin: 24px 0 16px 0;
  font-weight: 600;
}

header {
  display: flex;
  justify-content: space-between;
  gap: 16px;
  margin-bottom: 24px;
  padding-bottom: 16px;
  border-bottom: 2px solid var(--line);
}

header p {
  margin: 0;
  font-size: 14px;
  color: var(--text-secondary);
}

.flags {
  display: flex;
  flex-direction: column;
  gap: 6px;
  font-size: 13px;
}

/* Forms */
.form-group {
  margin-bottom: 20px;
}

.form-group label {
  display: block;
  margin-bottom: 6px;
  font-weight: 500;
  font-size: 14px;
}

.field-note {
  font-size: 13px;
  color: var(--text-secondary);
  margin: 4px 0 8px 0;
}

.form-actions {
  display: flex;
  gap: 12px;
  margin-top: 20px;
}

fieldset {
  border: 1px solid var(--line);
  margin: 0 0 20px 0;
  padding: 16px;
  border-radius: 6px;
}

legend {
  padding: 0 8px;
  font-weight: 600;
  font-size: 15px;
}

label {
  display: inline-flex;
  gap: 8px;
  margin: 8px 16px 8px 0;
  align-items: center;
  cursor: pointer;
  min-height: 32px;
}

label input[type="checkbox"] {
  width: 18px;
  height: 18px;
  cursor: pointer;
}

textarea, input, select {
  border: 1px solid var(--line);
  background: #fff;
  padding: 10px 12px;
  border-radius: 4px;
  min-height: 44px;
}

textarea:focus, input:focus, select:focus {
  border-color: var(--focus);
}

textarea,
input[type="text"],
input[type="number"],
input[type="password"],
input[placeholder] {
  width: 100%;
}

textarea {
  resize: vertical;
  min-height: 80px;
  line-height: 1.5;
}

.row {
  display: flex;
  gap: 12px;
  margin: 12px 0;
  flex-wrap: wrap;
}

.pills {
  display: flex;
  gap: 8px;
  flex-wrap: wrap;
  margin: 8px 0;
}

.pills span {
  background: #efe7d8;
  padding: 6px 12px;
  border-radius: 4px;
  display: flex;
  align-items: center;
  gap: 8px;
  font-size: 14px;
}

.pills button {
  background: none;
  border: none;
  font-size: 18px;
  line-height: 1;
  padding: 0;
  min-width: 20px;
  min-height: 20px;
  color: var(--red);
}

.hint {
  color: var(--text-secondary);
  font-size: 13px;
  line-height: 1.5;
  margin: 8px 0;
}

/* Info box */
.info-box {
  background: #fff8e1;
  border: 1px solid #f9d87a;
  border-radius: 6px;
  padding: 16px;
  margin: 16px 0;
}

.info-box h3 {
  font-size: 15px;
  margin: 0 0 12px 0;
  color: #8d6e00;
  font-weight: 600;
}

.info-box ul {
  margin: 0;
  padding-left: 20px;
}

.info-box li {
  font-size: 13px;
  color: #5c5000;
  margin-bottom: 6px;
  line-height: 1.5;
}

.info-box p {
  margin: 0;
  font-size: 14px;
  color: #5c5000;
  line-height: 1.6;
}

/* First-time setup */
.first-time-setup {
  max-width: 540px;
  margin: 40px auto;
}

/* Owner forms */
.owner-form {
  max-width: 480px;
  margin: 40px auto;
}

.chat-form-fields {
  min-width: 0;
  padding: 0;
  border: 0;
  margin: 0;
  background: transparent;
}

/* Operations */
.ops {
  margin-top: 32px;
  padding-top: 24px;
  border-top: 2px solid var(--line);
}

.actions-grid {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 16px;
  margin-bottom: 16px;
}

.action-group label {
  display: block;
  margin-bottom: 8px;
  font-weight: 500;
  font-size: 14px;
}

.action-buttons {
  display: flex;
  gap: 12px;
  flex-wrap: wrap;
  margin-bottom: 20px;
}

.group-status {
  margin-top: 24px;
  padding: 16px;
  background: rgba(0, 0, 0, 0.02);
  border-radius: 6px;
}

.status-label {
  font-size: 15px;
  margin: 0 0 12px 0;
  font-weight: 500;
}

.status-open {
  color: var(--green);
  font-weight: 600;
}

.status-closed {
  color: var(--red);
  font-weight: 600;
}

/* Logs */
.split {
  display: grid;
  grid-template-columns: 1fr 1fr;
  gap: 24px;
  margin-top: 32px;
}

.split h2 {
  font-size: 16px;
  margin: 0 0 12px 0;
}

.split ol {
  padding-left: 20px;
  margin: 0;
}

.split li {
  margin-bottom: 8px;
  font-size: 13px;
  line-height: 1.5;
}

.split code {
  font-weight: 600;
  color: var(--green);
}

.field-note {
  font-size: 12px;
  color: var(--text-secondary);
  margin-top: 4px;
  font-style: italic;
}

/* Moderation Rules */
.rules-container {
  display: flex;
  flex-direction: column;
  gap: 12px;
  margin: 12px 0;
  max-height: 400px;
  overflow-y: auto;
}

.rule-card {
  background: #f9fafb;
  border: 1px solid var(--line);
  border-radius: 6px;
  padding: 12px;
  display: flex;
  flex-direction: column;
  gap: 10px;
}

.rule-header {
  display: flex;
  gap: 8px;
  align-items: center;
}

.rule-select,
.rule-input {
  font-size: 13px;
  padding: 6px 8px;
  border: 1px solid var(--line);
  border-radius: 4px;
  background: white;
}

.rule-select {
  width: 100px;
  min-width: 100px;
}

.rule-input {
  flex: 1;
}

.btn-icon {
  background: none;
  border: 1px solid #ddd;
  border-radius: 4px;
  width: 28px;
  height: 28px;
  padding: 0;
  cursor: pointer;
  color: var(--red);
  font-weight: bold;
  transition: all 0.2s ease;
}

.btn-icon:hover {
  background: #ffe6e6;
  border-color: var(--red);
}

.rule-row {
  display: grid;
  grid-template-columns: repeat(auto-fit, minmax(120px, 1fr));
  gap: 8px;
}

.small-label {
  font-size: 12px;
  font-weight: 600;
  color: var(--text-secondary);
  display: block;
  margin-bottom: 4px;
  text-transform: uppercase;
  letter-spacing: 0.05em;
}

.rule-row select {
  font-size: 13px;
  padding: 6px 8px;
  border: 1px solid var(--line);
  border-radius: 4px;
  background: white;
  width: 100%;
}

@media (max-width: 860px) {
  .dashboard-tabs {
    gap: 4px;
    padding: 0;
  }

  .tab-btn {
    padding: 10px 12px;
    font-size: 12px;
  }

  .status-grid {
    grid-template-columns: repeat(2, 1fr);
  }

  .stats-grid {
    grid-template-columns: repeat(2, 1fr);
  }

  .rule-row {
    grid-template-columns: 1fr;
  }
}

@media (max-width: 760px) {
  .app { display: block; }
  .app:has(.mobile-header) > aside .chat-list { display: none; }
  .app > aside { padding: 12px 16px; }
  .app > aside .brand, .app > aside .user-info, .app > aside .sidebar-actions { margin-bottom: 8px; }
  .app > aside .brand { flex-direction: row; align-items: center; gap: 12px; }
  .app > aside .brand span { font-size: 19px; }
  .app > main { padding: 16px; }
  .app .mobile-header, .app .mobile-overlay { display: block; }
  .app .sheet .row { flex-wrap: wrap; }
}
</style>
