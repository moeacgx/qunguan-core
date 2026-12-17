<script setup>
import { computed, onMounted, reactive, ref } from "vue";
import OwnerWorkspace from "./OwnerWorkspace.vue";
import { copyRules, rulePatch } from "./rule-baseline.js";
import CheckRules from "./CheckRules.vue";
import CheckModes from "./CheckModes.vue";
import JevStatus from "./JevStatus.vue";
import RateLimit from "./RateLimit.vue";
import { profileUsesJEV, speechContent } from "./check-modes.js";
import { rateLimitDraft, rateLimitSummary } from "./rate-limit.js";
import ModulePenalties from "./ModulePenalties.vue";
import JoinRequestScreening from "./JoinRequestScreening.vue";
import GroupStatistics from "./GroupStatistics.vue";
import AntiSpam from "./AntiSpam.vue";
import MemberStatistics from "./MemberStatistics.vue";
import { copyPenalties, penaltyDraft, penaltyPatch, penaltyErrors, joinDraft, joinPatch, joinError, saveFailure } from "./penalty-baseline.js";

const config = ref({ local_fixture: false, fixtures: [], owner_configured: false, needs_first_time_setup: false });
const me = ref(null);
const chats = ref([]);
const current = ref(null);
const logs = ref([]);
const joinReviews = computed(() => logs.value.filter(log => log.kind === "join_request"));
const moderationLogs = computed(() => logs.value.filter(log => log.kind !== "join_request"));
const audits = ref([]);
const error = ref("");
const notice = ref("");
const acting = ref(false);
const keywordText = ref("");
const nicknameWords = ref("");
function spamDraft(value) {
  return {
    filters: { ...value?.filters }, allowText: (value?.allow || []).join(" "),
    message_limit: value?.message_limit ?? 1000, name_limit: value?.name_limit ?? 40,
    action: value?.action || "warn", warnings: value?.warnings ?? 3,
    escalation: value?.escalation || "mute", minutes: value?.minutes ?? 60,
    delete_sec: value?.delete_sec ?? 600,
  };
}
function spamPayload(draft) {
  const { allowText, ...payload } = draft;
  payload.allow = allowText.split(/[，,\s]+/).filter(Boolean).map(id => {
    if (!/^-?\d+$/.test(id) || !Number.isSafeInteger(Number(id)) || !Number(id)) throw new Error("请输入有效的白名单 ID");
    return Number(id);
  });
  payload.filters = Object.fromEntries(Object.entries(draft.filters).filter(([, on]) => on));
  return payload;
}
function speechDraft(value) {
  return {
    ...speechContent(value),
    require_channel: value?.require_channel ?? 0,
    nickname_words: [...(value?.nickname_words || [])],
    reminder_delete_sec: value?.reminder_delete_sec ?? 0,
  };
}
const answerText = ref("");
const ruleSection = ref(null);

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
  nickname_direct_only: false,
  bio_direct_only: false,
  nickname_enabled: false,
  bio_enabled: false,
  message_check_enabled: false,
  require_avatar: false,
  require_username: false,
  control_access: "all",
  anti_spam: spamDraft(),
  rate_limit: rateLimitDraft(),
  new_member_restriction: { enabled: false, minutes: 1 },
  speech_checks: speechDraft(),
  statistics_enabled: false,
  member_statistics_enabled: false,
  night_mode: { enabled: false, mode: "mute", start: "00:00", end: "06:00", timezone: "Asia/Shanghai", notify: true },
  jev_model: "",
  moderation_rules: [],
});

const speechAI = computed(() => form.message_check_enabled && (
  (form.speech_checks.message_mode || "jev") === "jev" || profileUsesJEV(form.speech_checks)
));
const requestAI = computed(() => joinScreening.enabled && profileUsesJEV(joinScreening));
const joinAI = computed(() => profileUsesJEV(form, true));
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
  form.nickname_direct_only = !!s.nickname_direct_only;
  form.bio_direct_only = !!s.bio_direct_only;
  form.message_check_enabled = !!s.message_check_enabled;
  form.require_avatar = !!s.require_avatar;
  form.require_username = !!s.require_username;
  form.control_access = s.control_access || "all";
  form.anti_spam = spamDraft(s.anti_spam);
  form.rate_limit = rateLimitDraft(s.rate_limit);
  form.new_member_restriction = { enabled: false, minutes: 1, ...s.new_member_restriction };
  form.speech_checks = speechDraft(s.speech_checks);
  nicknameWords.value = form.speech_checks.nickname_words.join("\n");
  form.statistics_enabled = !!s.statistics_enabled;
  form.member_statistics_enabled = !!s.member_statistics_enabled;
  form.night_mode = { enabled: false, mode: "mute", start: "00:00", end: "06:00", timezone: "Asia/Shanghai", notify: true, ...s.night_mode };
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
      expected_updated_at: current.value.settings.updated_at,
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
      nickname_direct_only: form.nickname_direct_only,
      bio_direct_only: form.bio_direct_only,
      message_check_enabled: form.message_check_enabled,
      ...rulePatch(form.moderation_rules, chatRuleBaseline.value),
      ...penaltyPatch(penalties, chatPenaltyBaseline.value),
      ...joinPatch(joinScreening, chatJoinBaseline.value),
    });
    // 表单只提交有修改的常规字段，避免覆盖管理员刚在私聊切换的开关。
    for (const key of ["keyword_enabled", "ad_enabled", "verify_enabled", "welcome_enabled", "nickname_enabled", "bio_enabled", "nickname_direct_only", "bio_direct_only", "message_check_enabled"]) {
      if (body[key] === !!current.value.settings[key]) delete body[key];
    }
    const spam = spamPayload(form.anti_spam);
    const savedSpam = spamPayload(spamDraft(current.value.settings.anti_spam));
    if (JSON.stringify(spam) !== JSON.stringify(savedSpam)) {
      body.anti_spam = spam;
      body.expected_anti_spam = savedSpam;
    }
    const rateLimit = rateLimitDraft(form.rate_limit);
    const expectedRateLimit = rateLimitDraft(current.value.settings.rate_limit);
    if (JSON.stringify(rateLimit) !== JSON.stringify(expectedRateLimit)) {
      body.rate_limit = rateLimit;
      body.expected_rate_limit = expectedRateLimit;
    }
    const speech = speechDraft(form.speech_checks);
    speech.nickname_words = nicknameWords.value.split("\n").map(word => word.trim()).filter(Boolean);
    const previous = speechDraft(current.value.settings.speech_checks);
    if (JSON.stringify(speech) !== JSON.stringify(previous)) {
      body.speech_checks = speech;
      body.expected_speech_checks = previous;
    }
    if (form.control_access !== (current.value.settings.control_access || "all")) {
      body.control_access = form.control_access;
      body.expected_control_access = current.value.settings.control_access || "all";
    }
    if (form.statistics_enabled !== !!current.value.settings.statistics_enabled) {
      body.statistics_enabled = form.statistics_enabled;
      body.expected_statistics_enabled = !!current.value.settings.statistics_enabled;
    }
    if (form.member_statistics_enabled !== !!current.value.settings.member_statistics_enabled) {
      body.member_statistics_enabled = form.member_statistics_enabled;
      body.expected_member_statistics_enabled = !!current.value.settings.member_statistics_enabled;
    }
    if (JSON.stringify(form.night_mode) !== JSON.stringify(current.value.settings.night_mode)) {
      body.night_mode = { ...form.night_mode };
      body.expected_night_mode = current.value.settings.night_mode;
    }
    const savedRestriction = current.value.settings.new_member_restriction ?? { enabled: false, minutes: 1 };
    const restriction = form.new_member_restriction;
    if (current.value.chat.type === "supergroup" && (restriction.enabled !== savedRestriction.enabled || restriction.minutes !== savedRestriction.minutes)) {
      if (!Number.isInteger(restriction.minutes) || restriction.minutes < 0 || restriction.minutes > 40000) {
        throw new Error("新成员禁言时长需为 0 到 40000 的整数分钟数");
      }
      body.new_member_restriction = { ...form.new_member_restriction };
      body.expected_new_member_restriction = savedRestriction;
    }
    for (const key of ["require_avatar", "require_username"]) {
      if (form[key] !== !!current.value.settings[key]) body[key] = form[key];
    }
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
    const jev = { ...current.value.jev };
    const model = settings.jev_model || jev.default_model;
    if (model !== jev.model) {
      jev.model = model;
      jev.last = jev.configured ? "已配置，暂无判断" : "未配置";
    }
    current.value = { ...current.value, settings, jev };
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
    notice.value = "已执行";
    confirmAction.value = null;
    readChatRecords(id, generation, chatController?.signal);
  } catch (e) {
    if (generation === chatGeneration) error.value = e.message;
  }
}

function prepareAction(type, target) {
  const labels = { mute: "禁言", unmute: "解除禁言", kick: "踢出，允许再次加入", ban: "封禁，禁止再次加入" };
  const params = { target_id: target };
  if (type === "mute") params.minutes = 60;
  confirmAction.value = { type: `/${type}`, params, label: labels[type], chat: current.value.chat.id };
}

async function executeConfirmedAction() {
  if (acting.value || !confirmAction.value || confirmAction.value.chat !== current.value?.chat.id) return;
  const { type, params } = confirmAction.value;
  acting.value = true;
  try {
    await act(type, params);
  } finally {
    acting.value = false;
  }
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
            <label v-if="confirmAction.type === '/mute'">禁言时长（分钟）
              <input v-model.number="confirmAction.params.minutes" type="number" min="1" max="40000" required />
            </label>
            <p v-if="error" role="alert">{{ error }}</p>
          </div>
          <div class="modal-actions">
            <button class="btn-primary" :disabled="acting || (confirmAction.type === '/mute' && !(Number.isInteger(confirmAction.params.minutes) && confirmAction.params.minutes >= 1 && confirmAction.params.minutes <= 40000))" @click="executeConfirmedAction">确认执行</button>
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
              <p>入群验证、关键词检查、违规处置</p>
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
            <legend>{{ isChannel ? '关键词与广告' : '原有词表与广告' }}</legend>
            <label v-if="!isChannel">本群 JEV 模型
              <input v-model.trim="form.jev_model" maxlength="128" placeholder="留空使用系统默认模型" :disabled="readOnly" />
            </label>
            <label><input type="checkbox" v-model="form.keyword_enabled" :disabled="readOnly" /> 关键词检查</label>
            <label><input type="checkbox" v-model="form.ad_enabled" :disabled="readOnly" /> 广告识别</label>
            <JevStatus :status="current.jev" :model="form.jev_model" :enabled="form.ad_enabled || (form.keyword_enabled && form.keywords.length > 0)">
              消息词表开启且非空时单独判断。广告识别与反垃圾 AI 共用一次判断。模型不可用时跳过该项处罚。
            </JevStatus>
            <p class="hint">服务未提供模型列表。留空使用系统默认模型 {{ current.jev.default_model }}。</p>
            <div class="pills">
              <span v-for="(w, i) in form.keywords" :key="w">{{ w }} <button type="button" :disabled="readOnly" @click="form.keywords.splice(i, 1)">×</button></span>
            </div>
            <div class="row" v-if="!readOnly">
              <input v-model="keywordText" placeholder="添加一个关键词" />
              <button type="button" @click="form.keywords = addWord(form.keywords, keywordText); keywordText = ''">添加</button>
            </div>
            <label v-if="!isChannel">发言昵称禁用词（每行一个，最多 50 项）
              <textarea rows="3" v-model="nicknameWords" :disabled="readOnly"></textarea>
            </label>
            <p v-if="!isChannel" class="hint">昵称禁用词只在发言检查开启时生效，按发言要求提醒和处罚。</p>
            <ModulePenalties v-if="!isChannel" :modules="['keyword', 'ad']" :draft="penalties" :baseline="chatPenaltyBaseline" :form="form" :errors="penaltyFieldErrors" :disabled="readOnly" :bot-can-restrict="current.bot_can_restrict" />
          </fieldset>

          <fieldset v-if="current.chat.type === 'supergroup'" :disabled="readOnly || !current.can_set_new_member_restriction">
            <legend>新成员限制</legend>
            <label><input type="checkbox" v-model="form.new_member_restriction.enabled" :disabled="!current.bot_can_restrict && !form.new_member_restriction.enabled" /> 新成员入群后禁言</label>
            <label>禁言时长（分钟，0 表示永久）
              <input type="number" min="0" max="40000" step="1" required v-model.number="form.new_member_restriction.minutes" />
            </label>
            <p v-if="!current.bot_can_restrict" class="hint">启用前请授予机器人限制成员权限。</p>
            <p v-else-if="!current.can_set_new_member_restriction" class="hint">修改此项需要设置机器人和限制成员的权限。</p>
            <p v-else-if="form.new_member_restriction.minutes === 0" class="hint">永久禁言需要管理员手动解除。关闭开关只影响以后入群的成员。</p>
            <p v-else class="hint">从入群开始计时，验证通过后保留剩余禁言时间。修改只影响以后入群的成员。</p>
          </fieldset>

          <fieldset v-if="!isChannel">
            <legend>群组统计</legend>
            <label><input type="checkbox" v-model="form.statistics_enabled" :disabled="readOnly" /> 开启群组统计</label>
            <GroupStatistics :key="current.chat.id" :chat-id="current.chat.id" :request="api" />
          </fieldset>

          <fieldset v-if="!isChannel">
            <legend>人数统计</legend>
            <label><input type="checkbox" v-model="form.member_statistics_enabled" :disabled="readOnly" /> 开启每日人数统计</label>
            <MemberStatistics :key="current.chat.id" :chat-id="current.chat.id" :request="api" />
          </fieldset>

          <fieldset v-if="!isChannel" :disabled="readOnly || !current.can_schedule_night">
            <legend>夜间模式</legend>
            <p v-if="!current.can_schedule_night" class="hint">需要限制成员权限才能设置夜间模式。</p>
            <label><input type="checkbox" v-model="form.night_mode.enabled" :disabled="readOnly || (!current.bot_can_restrict && !form.night_mode.enabled)" /> 开启夜间模式</label>
            <label>限制模式
              <select v-model="form.night_mode.mode" :disabled="readOnly"><option value="mute">全员禁言</option><option value="media">禁止媒体</option></select>
            </label>
            <div class="row">
              <label>开始时间 <input type="time" v-model="form.night_mode.start" :disabled="readOnly" required /></label>
              <label>结束时间 <input type="time" v-model="form.night_mode.end" :disabled="readOnly" required /></label>
            </div>
            <label>时区 <input v-model="form.night_mode.timezone" :disabled="readOnly" maxlength="64" placeholder="Asia/Shanghai" required /></label>
            <label><input type="checkbox" v-model="form.night_mode.notify" :disabled="readOnly" /> 开始与结束时发送群通知</label>
            <p class="hint">支持跨午夜时段，每分钟检查一次。结束时恢复开始前的群权限。人工修改权限后暂停当晚自动恢复。</p>
            <p v-if="!current.bot_can_restrict" class="hint">机器人需要限制成员权限才能启用夜间模式。</p>
          </fieldset>

          <fieldset v-if="!isChannel">
            <legend>控制权限</legend>
            <label for="control-access">可配置机器人的管理员</label>
            <select id="control-access" v-model="form.control_access" :disabled="readOnly || !current.can_control_access">
              <option value="all">所有管理员</option>
              <option value="promote">拥有添加管理员权限</option>
              <option value="creator">仅创建者</option>
              <option value="restrict">拥有封禁权限</option>
            </select>
            <p class="hint">只有群创建者可以修改控制权限。</p>
          </fieldset>

          <fieldset v-if="!isChannel">
            <legend>进群欢迎</legend>
            <label><input type="checkbox" v-model="form.welcome_enabled" :disabled="readOnly" /> 欢迎语</label>
            <textarea v-model="form.welcome_text" :disabled="readOnly" rows="3"></textarea>
          </fieldset>

          <fieldset v-if="!isChannel">
            <legend>进群验证</legend>
            <CheckModes scene="verify" :draft="form" :disabled="readOnly" />
            <JevStatus :status="current.jev" :model="form.jev_model" :enabled="joinAI">
              进群时独立检查资料，简介缺失或模型不可用时跳过该项。答题和超时由本地处理。
            </JevStatus>
            <a href="#chat-rules" @click.prevent="ruleSection?.scrollIntoView({ block: 'start' })">违禁词规则</a>
            <label><input type="checkbox" v-model="form.verify_enabled" :disabled="readOnly" /> 答题验证</label>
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

          <fieldset v-if="!isChannel">
            <legend>发言检查</legend>
            <label><input type="checkbox" v-model="form.message_check_enabled" :disabled="readOnly" /> 启用发言检查</label>
            <label><input type="checkbox" v-model="form.require_avatar" :disabled="readOnly" /> 必须设置头像</label>
            <label><input type="checkbox" v-model="form.require_username" :disabled="readOnly" /> 必须设置 Telegram 用户名</label>
            <CheckModes scene="speech" :draft="form.speech_checks" :disabled="readOnly" />
            <JevStatus :status="current.jev" :model="form.jev_model" :enabled="speechAI">
              {{ form.message_check_enabled ? '首条直接命中优先。选择「直接＋JEV」时，未命中再交给模型。简介缺失或模型不可用时跳过该项。' : '发言检查已暂停，保留本页选择。' }}
            </JevStatus>
            <a href="#chat-rules" @click.prevent="ruleSection?.scrollIntoView({ block: 'start' })">违禁词规则</a>
            <label>必须订阅的频道 ID（0 关闭）
              <input type="number" step="1" max="0" required v-model.number="form.speech_checks.require_channel" :disabled="readOnly" />
            </label>
            <p class="hint">请选择你和机器人共同管理的频道。频道查询异常时跳过订阅检查。</p>
            <label>提醒删除时间（秒，0 保留）
              <input type="number" min="0" max="86400" required v-model.number="form.speech_checks.reminder_delete_sec" :disabled="readOnly" />
            </label>
            <p class="hint">头像、用户名、频道订阅或原昵称禁用词未达要求时，按发言处置执行，未设置处置时仅提示。</p>
            <RateLimit :draft="form.rate_limit" :disabled="readOnly" />
            <p class="hint">限速摘要：{{ rateLimitSummary(form.rate_limit) }} · {{ form.message_check_enabled ? '随发言检查运行' : '发言检查关闭时暂停' }}</p>
            <p v-if="form.rate_limit.enabled && !current.bot_can_delete" class="error" role="status">机器人缺少删除消息权限，限速无法删除超额消息。</p>
            <p v-else-if="form.rate_limit.enabled && form.rate_limit.action !== 'delete' && !current.bot_can_restrict" class="error" role="status">当前附加处罚需要机器人限制成员权限。</p>
            <ModulePenalties :modules="['message']" :draft="penalties" :baseline="chatPenaltyBaseline" :form="form" :errors="penaltyFieldErrors" :disabled="readOnly" :bot-can-restrict="current.bot_can_restrict" />
          </fieldset>

          <AntiSpam v-if="!isChannel" :draft="form.anti_spam" :disabled="readOnly">
            <JevStatus :status="current.jev" :model="form.jev_model" :enabled="!!form.anti_spam.filters.ai">
              本地过滤未命中时才判断广告，与广告识别共用结果。模型不可用时跳过 AI 处罚。
            </JevStatus>
          </AntiSpam>

          <fieldset v-if="!isChannel">
            <legend>入群申请审核</legend>
            <JevStatus :status="current.jev" :model="form.jev_model" :enabled="requestAI">模型不可用且无其他明确违规依据时，留给管理员审核。</JevStatus>
            <a href="#chat-rules" @click.prevent="ruleSection?.scrollIntoView({ block: 'start' })">违禁词规则</a>
            <JoinRequestScreening :reviews="joinReviews" @refresh="readChatRecords(current.chat.id, chatGeneration, chatController?.signal)" :draft="joinScreening" :error="joinFieldError" :disabled="readOnly" :chat-type="current.chat.type" :bot-can-invite="current.bot_can_invite_users ?? null" />
          </fieldset>

          <fieldset v-if="!isChannel" id="chat-rules" ref="ruleSection">
            <legend>违禁词规则</legend>
            <JevStatus :status="current.jev" :model="form.jev_model" :enabled="speechAI || requestAI || joinAI" />
            <CheckRules :rules="form.moderation_rules" :settings="form" :screening="joinScreening" :disabled="readOnly" />
            <p class="hint">发言与进群共用以下资料处罚。申请审核仅拒绝明确违规的本次申请。</p>
            <ModulePenalties :modules="['nickname', 'bio']" :draft="penalties" :baseline="chatPenaltyBaseline" :form="form" :errors="penaltyFieldErrors" :disabled="readOnly" :bot-can-restrict="current.bot_can_restrict" />
          </fieldset>

          <p v-if="isChannel" class="hint">频道支持关键词和广告识别。</p>
          <button v-if="!readOnly" type="submit" :disabled="chatConflict">{{ chatSaving ? '正在保存…' : `保存到「${current.chat.title || '未命名'}」` }}</button>
          <p v-else class="hint">当前账号只有查看权限。</p>
          <div v-if="chatConflict" class="error" role="alert">
            <p>群设置已在别处修改。当前草稿已保留，请记录需要的改动，再重新读取后手动编辑。</p>
            <button type="button" class="btn-secondary" @click="openChat(current.chat.id, true)">放弃当前改动并重新读取</button>
          </div>
          </fieldset>
        </form>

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
              <li v-for="a in moderationLogs" :key="a.id">
                <code>{{ a.kind }}</code> {{ a.outcome }} · {{ a.user_id }} <span>{{ a.detail }}</span>
                <details v-if="a.user_id > 0 && !isChannel && !readOnly && current.bot_can_restrict">
                  <summary>处理该成员</summary>
                  <div class="action-buttons">
                    <button type="button" @click="prepareAction('mute', a.user_id)">禁言</button>
                    <button type="button" @click="prepareAction('unmute', a.user_id)">解除禁言</button>
                    <button type="button" @click="prepareAction('kick', a.user_id)">踢出</button>
                    <button type="button" class="btn-danger" @click="prepareAction('ban', a.user_id)">封禁</button>
                  </div>
                </details>
              </li>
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

.action-buttons {
  display: flex;
  gap: 12px;
  flex-wrap: wrap;
  margin-bottom: 20px;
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
  overflow-wrap: anywhere;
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
