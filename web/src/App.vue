<script setup>
import { computed, defineAsyncComponent, onMounted, reactive, ref, watch } from "vue";

import MiniWorkspace from "./MiniWorkspace.vue";
import WelcomeEditor from "./WelcomeEditor.vue";
import VerificationMenu from "./VerificationMenu.vue";
import ReminderDuration from "./ReminderDuration.vue";
import { verificationMethods, reminderLabels, reminderSeconds, restrictionLabels } from "./verification.js";
import { games } from "./arcade.js";
import "./mini.css";
import { copyRules, rulePatch } from "./rule-baseline.js";
import CheckRules from "./CheckRules.vue";
import CheckModes from "./CheckModes.vue";
import RateLimit from "./RateLimit.vue";
import { speechContent } from "./check-modes.js";
import { rateLimitDraft, rateLimitSummary } from "./rate-limit.js";
import ModulePenalties from "./ModulePenalties.vue";
import JoinRequestScreening from "./JoinRequestScreening.vue";
import GroupStatistics from "./GroupStatistics.vue";
import AntiSpam from "./AntiSpam.vue";
import AntiRepeat from "./AntiRepeat.vue";
import { copyPenalties, penaltyDraft, penaltyPatch, penaltyErrors, joinDraft, joinPatch, joinError, saveFailure } from "./penalty-baseline.js";

const config = ref({});
const me = ref(null);
const chats = ref([]);
const restricted = ref([]);
const restrictionsIncomplete = ref(false);
const revivalGroup = ref(null);
const current = ref(null);
const Revival = defineAsyncComponent(() => import("./Revival.vue"));
const CloneSettings = defineAsyncComponent(() => import("./CloneSettings.vue"));
const DeletedMembers = defineAsyncComponent(() => import("./DeletedMembers.vue"));
const cloneApplying = ref(false);
const launch = new URLSearchParams(location.search);
const initialTool = computed(() => String(current.value?.chat.id) === launch.get("chat") ? launch.get("tool") : "");
const ArcadeGame = defineAsyncComponent(() => import("./ArcadeGame.vue"));
const preview = ref("");
const verifyPane = ref("");
watch(verifyPane, () => { preview.value = ""; });
watch(() => current.value?.chat.id, () => {
  verifyPane.value = "";
  preview.value = "";
});

function setGameMode(mode) {
  form.revival_mode = mode;
  if (mode === "fixed") form.revival_games = [form.revival_games[0] || "race"];
}

function toggleGame(key) {
  if (!form.revival_enabled && form.revival_mode === "fixed") form.revival_mode = "random";
  if (form.revival_mode === "fixed") {
    form.revival_games = [key];
    return;
  }
  if (form.revival_games.includes(key)) {
    form.revival_games = form.revival_games.filter(value => value !== key);
  } else {
    form.revival_games.push(key);
  }
}
const logs = ref([]);
const joinReviews = computed(() => logs.value.filter(log => log.kind === "join_request"));
const moderationLogs = computed(() => logs.value.filter(log => log.kind !== "join_request"));
const audits = ref([]);
const error = ref("");
const notice = ref("");
const acting = ref(false);
const keywordText = ref("");
const nicknameWords = ref("");
function repeatDraft(value) {
  const rule = { enabled: true, interval_minutes: 180, action: "mute", mute_minutes: 30 };
  return {
    enabled: false, mode: "smart", min_length: 10, similarity: 85, media: true, notify: true,
    ...value, self: { ...rule, ...value?.self }, cross: { ...rule, ...value?.cross },
  };
}
function spamDraft(value) {
  return {
    filters: { inline_bot: true, ...value?.filters }, allowText: (value?.allow || []).join(" "),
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
  payload.filters.inline_bot = Boolean(draft.filters.inline_bot);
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
const savedDraft = ref("");
function snapshotDraft() {
  return JSON.stringify([form, penalties, joinScreening, nicknameWords.value, keywordText.value, answerText.value]);
}
const dirty = computed(() => !!current.value && savedDraft.value !== snapshotDraft());
function clearFeedback() {
  error.value = "";
  notice.value = "";
}
function discard() {
  fillForm(current.value.settings);
  clearFeedback();
}
const adMode = computed({
  get() {
    if (form.anti_spam.filters.ai) return form.ad_enabled ? "both" : "spam";
    return form.ad_enabled ? "custom" : "off";
  },
  set(value) {
    form.ad_enabled = value === "custom" || value === "both";
    form.anti_spam.filters.ai = value === "spam" || value === "both";
  },
});

// 加载与保存状态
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

// 操作确认
const confirmAction = ref(null); // { type, params, label }

const miniLoading = ref(true);

const miniSearch = ref("");
const avatarErrors = reactive({});
const restrictedMatches = computed(() => restricted.value.filter(group => group.title.toLowerCase().includes(miniSearch.value.trim().toLowerCase())));
const selectable = computed(() => chats.value.filter(view => `${view.chat.title} ${view.chat.id}`.toLowerCase().includes(miniSearch.value.trim().toLowerCase())));
const form = reactive({
  cleanup: {},
  welcome_enabled: false,
  welcome_text: "",
	welcome_buttons: [],
  welcome_button_layout: "double",
  verify_enabled: false,
  verify_result_disabled: false,
  verify_type: "math",
  verify_entry_sec: 60,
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
  anti_repeat: repeatDraft(),
  rate_limit: rateLimitDraft(),
  new_member_restriction: { enabled: false, minutes: 1 },
  speech_checks: speechDraft(),
  statistics_enabled: false,
  member_statistics_enabled: false,
  night_mode: { enabled: false, mode: "mute", start: "00:00", end: "06:00", timezone: "Asia/Shanghai", notify: true },
  moderation_rules: [],
});

const aiAvailable = computed(() => current.value?.jev?.configured === true);
const supergroup = computed(() => current.value?.chat.type === "supergroup");
const turnstileAvailable = computed(() => supergroup.value && current.value?.settings.turnstile_available === true);
const availableMethods = computed(() => Object.entries(verificationMethods).filter(([mode]) => mode !== "turnstile" || turnstileAvailable.value));
const turnstileProblem = computed(() => turnstileAvailable.value ? "" : "人机验证暂不可用，可选择其他验证方式。");
const verificationReminders = computed(() => {
  const keys = form.verify_enabled ? ["wrong", "result"] : [];
  if (supergroup.value && joinScreening.enabled) keys.push("approval");
  if (supergroup.value && form.verify_enabled && form.revival_enabled) keys.push("revival");
  return keys;
});
const isChannel = computed(() => current.value?.chat?.type === "channel");
const readOnly = computed(() => !!current.value?.read_only || !current.value?.can_manage);

async function api(path, opt = {}) {
  const res = await fetch(path, {
    ...opt,
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", "X-QG-Client": "mini", ...(opt.headers || {}) },
  });
  const data = await res.json().catch(() => null);
  if (!res.ok) {
    throw Object.assign(new Error(data?.error || `请求失败（${res.status}）`), { status: res.status, code: data?.code });
  }
  if (!data || typeof data !== "object") throw new Error("服务器未返回有效数据");
  return data;
}

async function startMini() {
  miniLoading.value = true;
  error.value = "";
  try {
    const params = new URLSearchParams(location.hash.slice(1));
    const data = window.Telegram?.WebApp?.initData || params.get("tgWebAppData");
    config.value = await api("/api/auth/config");
    if (data) {
      me.value = await api("/api/auth/mini", {method:"POST", body:JSON.stringify({init_data:data})});
    } else {
      me.value = await api("/api/me");
    }
    if (me.value?.owner) {me.value = null; throw new Error("请从 Telegram 机器人进入。");}
    const target = new URLSearchParams(location.search).get("chat");
    if (target && /^-[1-9][0-9]{0,15}$/.test(target) && Number.isSafeInteger(Number(target))) {
      await openChat(target);
      if (current.value) return;
    }
    await refreshChats();
  } catch(e) {
    if (e.status !== 401 || location.hash.includes("tgWebAppData")) error.value = e.message;
  } finally { miniLoading.value = false; }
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
    restricted.value = data.restricted ?? [];
    restrictionsIncomplete.value = !!data.incomplete;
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
  restricted.value = [];
  restrictionsIncomplete.value = false;
  revivalGroup.value = null;
  current.value = null;
  logs.value = [];
  audits.value = [];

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
  const start = config.value.mini_configured ? "?start=manage" : "";
  window.open(`https://t.me/${botUsername}${start}`, "_blank", "noopener,noreferrer");
}

function avatarFailed(chatID) {
  avatarErrors[chatID] = true;
}

function miniAvatarURL(path) {
  if (!path) return "";
  const separator = path.includes("?") ? "&" : "?";
  return path + separator + "client=mini";
}

function fillForm(s) {
  preview.value = "";
  form.revival_mode = s.revival_mode || "random";
  form.revival_games = [...(s.revival_games || Object.keys(games))];
  form.admin_approval = !!s.admin_approval;
  form.revival_enabled = !!s.revival_enabled;
  form.cleanup = Object.fromEntries(Object.keys(reminderLabels).map(key => [key, reminderSeconds(s, key)]));
  form.welcome_enabled = !!s.welcome_enabled;
  form.welcome_text = s.welcome_text || "";
	form.welcome_buttons = (s.welcome_buttons || []).map(button => ({ text: button.text || "", url: button.url || "", layout: button.layout || s.welcome_button_layout || "double" }));
  form.welcome_button_layout = s.welcome_button_layout || "double";
  form.verify_enabled = !!s.verify_enabled;
  form.verify_result_disabled = !!s.verify_result_disabled;
  form.verify_type = s.verify_type || "math";
  form.verify_entry_sec = s.verify_entry_sec || 60;
  form.verify_timeout_sec = s.verify_timeout_sec || 60;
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
  form.anti_repeat = repeatDraft(s.anti_repeat);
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
  savedDraft.value = snapshotDraft();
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

function settingsBody(page) {
  const original = current.value.settings;
  const body = { expected_updated_at: original.updated_at };
  if (["verify", "speech", "rules", "spam"].includes(page)) body.expected_ai_available = aiAvailable.value;
  if (page === "verify" || (page === "welcome" && form.welcome_enabled)) {
    const reminders = {};
    const keys = page === "verify" ? verificationReminders.value : ["welcome"];
    for (const key of keys) {
      if (key === "result" && form.verify_result_disabled) continue;
      const seconds = form.cleanup[key];
      if (!Number.isInteger(seconds) || seconds < 0 || seconds > 86400) {
        if (page === "verify") verifyPane.value = "cleanup";
        throw new Error(reminderLabels[key] + "保留时间需为 0 到 86400 秒。");
      }
      if (seconds !== reminderSeconds(original, key)) reminders[key] = seconds;
    }
    if (Object.keys(reminders).length) body.reminder_seconds = reminders;
  }
  function change(key, value, prior = original[key]) {
    if (JSON.stringify(value) === JSON.stringify(prior)) return;
    body[key] = value;
    body[`expected_${key}`] = prior;
  }
  function toggles(...keys) {
    for (const key of keys) {
      if (form[key] !== !!original[key]) body[key] = form[key];
    }
  }
  switch (page) {
    case "verify": {
      toggles("admin_approval", "revival_enabled", "verify_enabled", "verify_result_disabled", "nickname_enabled", "bio_enabled", "nickname_direct_only", "bio_direct_only");
      Object.assign(body, joinPatch(joinScreening, chatJoinBaseline.value));
      const validTimeout = Number.isInteger(form.verify_timeout_sec) && form.verify_timeout_sec >= 1 && form.verify_timeout_sec <= 900;
      const validEntry = Number.isInteger(form.verify_entry_sec) && form.verify_entry_sec >= 1 && form.verify_entry_sec <= 900;
      if (form.verify_enabled && !validTimeout) {
        verifyPane.value = "method";
        throw new Error("验证时限需为 1 到 900 秒。");
      }
      if (form.verify_enabled && !validEntry) {
        verifyPane.value = "method";
        throw new Error("入口点击时限需为 1 到 900 秒。");
      }
      if (form.verify_enabled && (form.revival_enabled || form.verify_type === "arcade") && (form.revival_mode !== (original.revival_mode || "random") ||
          JSON.stringify(form.revival_games) !== JSON.stringify(original.revival_games || Object.keys(games)))) {
        if (!form.revival_games.length) {
          verifyPane.value = "games";
          throw new Error("请至少选择一款游戏。");
        }
        body.revival_mode = form.revival_mode;
        body.revival_games = form.revival_games;
      }
      if (form.verify_enabled && form.verify_type === "turnstile" && !turnstileAvailable.value &&
          (!original.verify_enabled || original.verify_type !== "turnstile")) {
        verifyPane.value = "method";
        throw new Error(turnstileProblem.value);
      }
      if (form.verify_type !== original.verify_type) body.verify_type = form.verify_type;
      if (validEntry && form.verify_entry_sec !== (original.verify_entry_sec || 60)) body.verify_entry_sec = form.verify_entry_sec;
      if (validTimeout && form.verify_timeout_sec !== original.verify_timeout_sec) body.verify_timeout_sec = form.verify_timeout_sec;
      if (form.verify_type === "qa") {
        body.qa_question = form.qa_question;
        body.qa_answers = form.qa_answers;
      }
      break;
    }
    case "welcome":
      toggles("welcome_enabled");
      body.welcome_text = form.welcome_text;
		body.welcome_buttons = form.welcome_buttons;
		body.welcome_button_layout = form.welcome_button_layout;
      break;
    case "new":
      change("new_member_restriction", form.new_member_restriction, original.new_member_restriction ?? { enabled: false, minutes: 1 });
      break;
    case "spam":
      if (aiAvailable.value) toggles("ad_enabled");
      if (!isChannel.value) {
        change("anti_spam", spamPayload(form.anti_spam), spamPayload(spamDraft(original.anti_spam)));
        change("anti_repeat", form.anti_repeat, repeatDraft(original.anti_repeat));
      }
      break;
    case "rules":
      if (aiAvailable.value) {
        toggles("keyword_enabled");
        body.keywords = form.keywords;
      }
      if (!isChannel.value) {
        Object.assign(body, rulePatch(form.moderation_rules, chatRuleBaseline.value));
      }
      break;
    case "speech": {
      toggles("message_check_enabled", "require_avatar", "require_username");
      const speech = speechDraft(form.speech_checks);
      speech.nickname_words = nicknameWords.value.split("\n").map(word => word.trim()).filter(Boolean);
      change("speech_checks", speech, speechDraft(original.speech_checks));
      change("rate_limit", rateLimitDraft(form.rate_limit), rateLimitDraft(original.rate_limit));
      break;
    }
    case "stats":
      change("statistics_enabled", form.statistics_enabled, !!original.statistics_enabled);
      change("member_statistics_enabled", form.member_statistics_enabled, !!original.member_statistics_enabled);
      break;
    case "night":
      change("night_mode", form.night_mode);
      break;
    case "access":
      change("control_access", form.control_access, original.control_access || "all");
      break;
    default:
      throw new Error("请重新打开设置页。");
  }
  // 离开页面时会先处理草稿，处罚组件只提交相对基线有变化的项。
  if (!isChannel.value) Object.assign(body, penaltyPatch(penalties, chatPenaltyBaseline.value));
  return body;
}

async function save(page) {
  if (!dirty.value || chatSaving.value || chatConflict.value || readOnly.value || chatLoading.value) return;
  const generation = chatGeneration;
  const id = current.value.chat.id;
  if (page === "welcome" && Array.from(form.welcome_text).length > 1000) {
    error.value = "欢迎消息最多 1000 个字符。";
    return;
  }
	if (page === "welcome") {
		const invalid = form.welcome_buttons.find(button => !button.text.trim() || !/^https:\/\/[^\s]+$/i.test(button.url.trim()));
		if (invalid) {
			error.value = "每个欢迎按钮都需要填写文字和 HTTPS 链接。";
			return;
		}
	}
  if (page === "new" && !Number.isInteger(form.new_member_restriction.minutes)) {
    error.value = "禁言时长需填写整数分钟。";
    return;
  }
  if (page === "verify" && form.verify_enabled && form.verify_type === "qa" && (!form.qa_question.trim() || !form.qa_answers.length)) {
    verifyPane.value = "method";
    error.value = "请填写问题并至少添加一个答案。";
    return;
  }
  if ((page === "rules" && keywordText.value.trim()) || (page === "verify" && form.verify_enabled && form.verify_type === "qa" && answerText.value.trim())) {
    if (page === "verify") verifyPane.value = "method";
    error.value = "还有未加入列表的关键词或答案，请先点击对应的添加按钮。";
    return;
  }
  if (!isChannel.value && (Object.keys(penaltyFieldErrors.value).length || (page === "verify" && joinFieldError.value))) {
    if (page === "verify") verifyPane.value = joinFieldError.value ? "request" : "penalty";
    error.value = "处罚或申请审核设置有误，请按各项提示修改后再保存。";
    return;
  }
  chatSaving.value = true;
  error.value = "";
  notice.value = "";
  try {
    const body = settingsBody(page);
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
    if (page === "verify") verifyPane.value = "";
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

onMounted(() => {
  document.title = "我的群组与频道";
  startMini();
});
function goList() {
  if (chatSaving.value) return;
  revivalGroup.value = null;
  chatGeneration++;
  chatController?.abort();
  current.value = null;
  confirmAction.value = null;

  error.value = notice.value = "";
  miniSearch.value = "";
  refreshChats();
}
</script>
<template>
  <Revival v-if="revivalGroup" :group="revivalGroup" @back="goList" />
  <main v-else class="mini-root">
    <div v-if="!current && me" class="mini-top">
      <strong>我的群组与频道</strong>
      <button v-if="me" class="mini-back" @click="logout">退出</button>
    </div>
    <div class="error" role="alert" v-if="!current && (logoutError || chatError || error)">{{logoutError || chatError || error}}</div>

      <!-- 群操作确认 -->
      <div v-if="confirmAction" class="modal-overlay" @click.self="!acting && (confirmAction = null)">
        <div class="modal confirm-dialog" role="dialog" aria-modal="true" aria-label="确认操作" @click.stop>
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
            <button class="btn-secondary" :disabled="acting" @click="confirmAction = null">取消</button>
          </div>
        </div>
      </div>

    <section v-if="miniLoading || chatLoading && !current" class="sheet loading" role="status">正在核对群聊和权限…</section>
    <section v-else-if="!me" class="sheet mini-intro">
      <div class="mini-mark">N</div><h1>群管小程序</h1>
      <p v-if="config.mini_configured">在机器人私聊里发送 /manage，点「📱 打开群管小程序」。</p>
      <p v-else-if="config.mini_configured === false">小程序正等待接入公网 HTTPS。现在可以在机器人私聊里发送 /start 管理群组和频道。</p>
      <button v-else class="btn-secondary" @click="startMini">重新连接</button>
      <button v-if="config.bot_username" class="btn-primary" @click="openTelegram">打开 Telegram 机器人</button>
    </section>
    <section v-else-if="!current" class="sheet picker">
      <input v-model="miniSearch" placeholder="搜索群组或频道" aria-label="搜索群组或频道" />
      <p v-if="loadingChats">正在刷新权限…</p>
      <p v-else-if="chatsError" class="error">{{chatsError}}</p>
      <p v-else-if="!selectable.length && !restrictedMatches.length && !restrictionsIncomplete">{{ miniSearch.trim() ? '没有匹配的群组或频道。' : '暂无可管理的群组、频道或受限群聊。' }}</p>
      <section v-if="restrictedMatches.length || restrictionsIncomplete" class="restricted-groups" aria-label="我的受限群聊">
        <h2>我的受限群聊</h2>
        <p v-if="restrictionsIncomplete" class="hint" role="status">部分群暂时无法核对，请稍后刷新。</p>
        <div v-for="(group, index) in restrictedMatches" :key="group.id || index" class="restricted-group">
          <div>
            <b>{{ group.title }}</b> · {{ restrictionLabels[group.kind] }}
            <small v-if="group.verify_reason">{{ group.kind === 'ban' ? '封禁原因：' : '限制原因：' }}{{ group.verify_reason }}</small>
            <small>{{ group.reason || ('小游戏复活 · 剩余 ' + group.remaining + ' 次') }}</small>
          </div>
          <button v-if="group.id && group.remaining && !group.reason" type="button" :disabled="loadingChats || !!chatsError" @click="revivalGroup = group">去复活</button>
        </div>
      </section>
      <h2 v-if="restrictedMatches.length && selectable.length">我管理的群组与频道</h2>
      <button type="button" class="mini-item" :disabled="loadingChats" v-for="view in selectable" :key="view.chat.id" @click="openChat(view.chat.id)">
        <span class="mini-avatar">
          <img v-if="view.avatar_url && !avatarErrors[view.chat.id]" :src="miniAvatarURL(view.avatar_url)" alt="" @error="avatarFailed(view.chat.id)" />
          <span v-else>{{view.chat.type==='channel'?'频':'群'}}</span>
        </span>
        <span><b>{{view.chat.title || view.chat.id}}</b><small>{{typeLabel(view.chat.type)}} · {{view.can_manage?'可管理':'只读'}}</small></span>›
      </button>
      <button type="button" class="btn-secondary" :disabled="loadingChats" @click="refreshChats">刷新列表</button>
    </section>
    <MiniWorkspace v-else v-model:verify-pane="verifyPane" :key="current.chat.id" :initial-tool="initialTool" :view="current" :form="form" :screening="joinScreening" :dirty="dirty"
      :busy="cloneApplying || chatSaving || chatLoading || acting" :read-only="readOnly" @switch="goList" @logout="logout" @discard="discard" @navigate="clearFeedback(); verifyPane = ''; preview = ''">
      <template #feedback>
        <p v-if="logoutError || chatError" class="error" role="alert">{{ logoutError || chatError }}</p>
      </template>
      <template #default="{ page, go }">
        <CloneSettings v-if="page === 'clone'" :chat-id="current.chat.id" :request="api" @back="go('overview')" @applying="cloneApplying = $event" />
        <DeletedMembers v-else-if="page === 'deleted-members'" :chat-id="current.chat.id" :title="current.chat.title || String(current.chat.id)" :allowed="current.can_clean_deleted" :request="api" @back="go('overview')" />
        <form v-else-if="page !== 'records'" @submit.prevent="save(page)">
          <fieldset class="chat-form-fields" :disabled="chatSaving || chatLoading">
          <template v-if="page === 'verify'">
            <VerificationMenu v-if="!verifyPane" :form="form" :screening="joinScreening"
              :penalty="penalties.verify_failure" :supergroup="supergroup" :problem="turnstileProblem" @open="verifyPane = $event" />
            <fieldset v-else-if="verifyPane === 'request' && supergroup">
              <legend>入群申请审核</legend>
              <JoinRequestScreening :reviews="joinReviews" @refresh="readChatRecords(current.chat.id, chatGeneration, chatController?.signal)"
                :draft="joinScreening" :error="joinFieldError" :disabled="readOnly" :chat-type="current.chat.type"
                :bot-can-invite="current.bot_can_invite_users ?? null" :ai-available="aiAvailable" />
              <button v-if="joinScreening.enabled" type="button" class="mini-rule-link" @click="go('rules')">管理违禁词规则　›</button>
            </fieldset>
            <fieldset v-else-if="verifyPane === 'profile'">
              <legend>进群资料检查</legend>
              <CheckModes scene="verify" :draft="form" :disabled="readOnly" :ai-available="aiAvailable" />
              <button v-if="form.nickname_enabled || form.bio_enabled" type="button" class="mini-rule-link" @click="go('rules')">管理违禁词规则　›</button>
            </fieldset>
            <fieldset v-else-if="verifyPane === 'method'">
              <legend>验证方式与时限</legend>
              <label><input type="checkbox" v-model="form.verify_enabled" :disabled="readOnly" /> 入群后私聊验证</label>
              <template v-if="form.verify_enabled">
                <div class="choices verification-modes" role="group" aria-label="验证方式">
                  <button v-for="[mode, label] in availableMethods" :key="mode" type="button" :disabled="readOnly" :aria-pressed="form.verify_type === mode" @click="form.verify_type = mode">{{ label }}</button>
                </div>
                <p v-if="form.verify_type === 'turnstile' && turnstileProblem" class="hint" role="status">{{ turnstileProblem }}</p>
                <label>入口点击时限（秒）
                  <input type="number" min="1" max="900" required v-model.number="form.verify_entry_sec" :disabled="readOnly" />
                </label>
                <div class="choices" role="group" aria-label="常用入口时限">
                  <button v-for="n in [30, 60, 120]" :key="n" type="button" :disabled="readOnly" :aria-pressed="form.verify_entry_sec === n" @click="form.verify_entry_sec = n">{{ n < 60 ? n + ' 秒' : (n / 60) + ' 分钟' }}</button>
                </div>
                <label>验证时长（秒）
                  <input type="number" min="1" max="900" required v-model.number="form.verify_timeout_sec" :disabled="readOnly" />
                </label>
                <div class="choices" role="group" aria-label="常用时长">
                  <button v-for="n in [1, 5, 10]" :key="n" type="button" :disabled="readOnly" :aria-pressed="form.verify_timeout_sec === n * 60" @click="form.verify_timeout_sec = n * 60">{{ n }} 分钟</button>
                </div>
                <template v-if="form.verify_type === 'qa'">
                  <input v-model="form.qa_question" maxlength="200" :disabled="readOnly" placeholder="自定义问题" />
                  <div class="pills">
                    <span v-for="(w, i) in form.qa_answers" :key="w">{{ w }} <button type="button" :disabled="readOnly" @click="form.qa_answers.splice(i, 1)">×</button></span>
                  </div>
                  <div class="row" v-if="!readOnly">
                    <input v-model="answerText" placeholder="可接受的答案" />
                    <button type="button" @click="form.qa_answers = addWord(form.qa_answers, answerText); answerText = ''">添加</button>
                  </div>
                </template>
                <label><input type="checkbox" v-model="form.admin_approval" :disabled="readOnly" /> 管理员一次放行</label>
              </template>
            </fieldset>
            <fieldset v-else-if="verifyPane === 'penalty'">
              <legend>超时处罚</legend>
              <ModulePenalties :modules="['verify_failure']" :draft="penalties" :baseline="chatPenaltyBaseline" :form="form" :errors="penaltyFieldErrors" :disabled="readOnly" :bot-can-restrict="current.bot_can_restrict" />
            </fieldset>
            <fieldset v-else-if="verifyPane === 'games' && supergroup">
              <legend>小游戏验证与复活</legend>
              <label><input type="checkbox" v-model="form.revival_enabled" :disabled="readOnly || !current.can_set_new_member_restriction" /> 允许成员私聊 /revive 复活</label>
              <small v-if="form.revival_enabled">每次入群验证失败后 24 小时内最多挑战 3 次，可解除本次验证造成的禁言或封禁。管理员和其他规则的处罚由群管理员处理。</small>
              <template v-if="form.revival_enabled || form.verify_type === 'arcade'">
                <small v-if="form.verify_type === 'arcade'">入群验证从下方游戏池随机出题。分配方式用于失败后的复活。</small>
                <p v-if="form.revival_enabled && current.revival_problem" class="hint">{{ current.revival_problem }}</p>
                <p v-else-if="form.revival_enabled && (penalties.verify_failure.action || form.verify_fail_action) === 'kick'" class="hint">当前处置为踢出，成员可重新入群，无需复活。</p>
                <p v-else-if="form.revival_enabled && penalties.verify_failure.action === 'ban'" class="hint">验证封禁需核对来源，通关解封后需通过原群链接重新加入。</p>
                <div v-if="form.revival_enabled" class="choices" role="group" aria-label="分配方式">
                  <button v-for="[mode, label] in [['fixed','固定'],['random','随机分配'],['choice','成员自选']]" :key="mode" type="button" :disabled="readOnly || !current.can_set_new_member_restriction" :aria-pressed="form.revival_mode === mode" @click="setGameMode(mode)">{{ label }}</button>
                </div>
                <div class="choices" role="group" aria-label="游戏池">
                  <button v-for="(game, key) in games" :key="key" type="button" :disabled="readOnly || !current.can_set_new_member_restriction" :aria-pressed="form.revival_games.includes(key)" @click="toggleGame(key)">{{ game.name }}</button>
                </div>
                <small v-if="!form.revival_games.length">请至少选择一款游戏。</small>
                <small v-else-if="form.revival_mode === 'random' && form.revival_games.length > 1">重试优先分配没玩过的游戏。</small>
              </template>
              <button v-if="form.revival_enabled || form.verify_type === 'arcade'" class="mini-rule-link" type="button" :aria-expanded="!!preview" @click="preview = preview ? '' : 'race'">{{ preview ? '收起游戏库' : '试玩游戏 · 不消耗次数' }}</button>
              <template v-if="preview && (form.revival_enabled || form.verify_type === 'arcade')">
                <div class="choices" role="group" aria-label="选择试玩游戏">
                  <button v-for="(game, key) in games" :key="key" type="button" :aria-pressed="preview === key" @click="preview = key">{{ game.name }}</button>
                </div>
                <ArcadeGame :key="preview" :kind="preview" />
              </template>
            </fieldset>
            <fieldset v-else-if="verifyPane === 'cleanup'">
              <legend>消息清理</legend>
              <small>输入 0 表示一直保留，最长可设 86400 秒。</small>
              <template v-for="kind in verificationReminders" :key="kind">
                <template v-if="kind === 'result'">
                  <label><input type="checkbox" v-model="form.verify_result_disabled" :true-value="false" :false-value="true" :disabled="readOnly" /> 在群里发送验证结果</label>
                  <small v-if="form.verify_result_disabled">已关闭验证结果，进群欢迎仍按本群设置发送。</small>
                </template>
                <ReminderDuration v-if="kind !== 'result' || !form.verify_result_disabled" v-model="form.cleanup[kind]" :kind="kind" :disabled="readOnly" />
              </template>
            </fieldset>
          </template>

          <WelcomeEditor v-if="page === 'welcome'" :draft="form" :title="current.chat.title || ''"
            :default-text="current.default_welcome_text" :disabled="readOnly" />

          <fieldset v-if="page === 'new'" :disabled="readOnly || !current.can_set_new_member_restriction">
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

          <AntiRepeat v-if="page === 'spam' && !isChannel" :draft="form.anti_repeat" :disabled="readOnly"
            :can-delete="current.bot_can_delete" :can-restrict="current.bot_can_restrict" :supergroup="current.chat.type === 'supergroup'" />
          <fieldset v-if="page === 'spam' && aiAvailable">
            <legend>AI 广告识别</legend>
            <label v-if="isChannel"><input type="checkbox" v-model="form.ad_enabled" :disabled="readOnly" /> 识别频道广告</label>
            <template v-else>
              <div class="choices" role="group" aria-label="广告处理方式">
                <button v-for="[value, label] in [['off','关闭'], ['spam','跟随反垃圾'], ['custom','单独处罚']]" :key="value" type="button" :disabled="readOnly" :aria-pressed="adMode === value" @click="adMode = value">{{ label }}</button>
              </div>
              <p v-if="adMode === 'both'" class="hint">当前同时启用了两种旧设置，白名单成员单独判断，其他成员跟随反垃圾。</p>
              <p v-if="adMode === 'custom'" class="hint">单独处罚按广告规则执行。反垃圾白名单适用于常规过滤和阻止复读机。</p>
              <ModulePenalties v-if="form.ad_enabled" :modules="['ad']" :draft="penalties" :baseline="chatPenaltyBaseline" :form="form" :errors="penaltyFieldErrors" :disabled="readOnly" :bot-can-restrict="current.bot_can_restrict" />
            </template>
          </fieldset>
          <AntiSpam v-if="page === 'spam' && !isChannel" :draft="form.anti_spam" :disabled="readOnly" />

          <fieldset v-if="page === 'rules' && !isChannel">
            <legend>违禁词规则</legend>
            <CheckRules :rules="form.moderation_rules" :settings="form" :screening="joinScreening" :disabled="readOnly" :ai-available="aiAvailable" />
            <p class="hint">发言与进群共用以下资料处罚。申请审核仅拒绝明确违规的本次申请。</p>
            <ModulePenalties :modules="['nickname', 'bio']" :draft="penalties" :baseline="chatPenaltyBaseline" :form="form" :errors="penaltyFieldErrors" :disabled="readOnly" :bot-can-restrict="current.bot_can_restrict" />
          </fieldset>

          <fieldset v-if="page === 'rules' && aiAvailable">
            <legend>消息词表</legend>
            <label><input type="checkbox" v-model="form.keyword_enabled" :disabled="readOnly" /> 启用关键词检查</label>
            <div class="pills">
              <span v-for="(w, i) in form.keywords" :key="w">{{ w }} <button type="button" :disabled="readOnly" @click="form.keywords.splice(i, 1)">×</button></span>
            </div>
            <div class="row" v-if="!readOnly">
              <input v-model="keywordText" placeholder="添加一个关键词" />
              <button type="button" @click="form.keywords = addWord(form.keywords, keywordText); keywordText = ''">添加</button>
            </div>
            <ModulePenalties v-if="!isChannel && form.keyword_enabled" :modules="['keyword']" :draft="penalties" :baseline="chatPenaltyBaseline" :form="form" :errors="penaltyFieldErrors" :disabled="readOnly" :bot-can-restrict="current.bot_can_restrict" />
          </fieldset>

          <fieldset v-if="page === 'speech'">
            <legend>发言检查</legend>
            <label><input type="checkbox" v-model="form.message_check_enabled" :disabled="readOnly" /> 启用发言检查</label>
            <label><input type="checkbox" v-model="form.require_avatar" :disabled="readOnly" /> 必须设置头像</label>
            <label><input type="checkbox" v-model="form.require_username" :disabled="readOnly" /> 必须设置 Telegram 用户名</label>
            <CheckModes v-if="form.message_check_enabled" scene="speech" :draft="form.speech_checks" :disabled="readOnly" :ai-available="aiAvailable" />
            <button type="button" class="mini-rule-link" @click="go('rules')">管理违禁词规则　›</button>
            <label>必须订阅的频道 ID（0 关闭）
              <input type="number" step="1" max="0" required v-model.number="form.speech_checks.require_channel" :disabled="readOnly" />
            </label>
            <p class="hint">请选择你和机器人共同管理的频道。频道查询异常时跳过订阅检查。</p>
            <label>提醒删除时间（秒，0 保留）
              <input type="number" min="0" max="86400" required v-model.number="form.speech_checks.reminder_delete_sec" :disabled="readOnly" />
            </label>
            <p class="hint">头像、用户名、频道订阅或原昵称禁用词未达要求时，按发言处置执行，未设置处置时仅提示。</p>
            <label v-if="!isChannel">发言昵称禁用词（每行一个，最多 50 项）
              <textarea rows="3" v-model="nicknameWords" :disabled="readOnly"></textarea>
            </label>
            <p v-if="!isChannel" class="hint">昵称禁用词只在发言检查开启时生效，按发言要求提醒和处罚。</p>
            <RateLimit :draft="form.rate_limit" :disabled="readOnly" />
            <p class="hint">限速摘要：{{ rateLimitSummary(form.rate_limit) }} · {{ form.message_check_enabled ? '随发言检查运行' : '发言检查关闭时暂停' }}</p>
            <p v-if="form.rate_limit.enabled && !current.bot_can_delete" class="error" role="status">机器人缺少删除消息权限，限速无法删除超额消息。</p>
            <p v-else-if="form.rate_limit.enabled && form.rate_limit.action !== 'delete' && !current.bot_can_restrict" class="error" role="status">当前附加处罚需要机器人限制成员权限。</p>
            <ModulePenalties :modules="['message']" :draft="penalties" :baseline="chatPenaltyBaseline" :form="form" :errors="penaltyFieldErrors" :disabled="readOnly" :bot-can-restrict="current.bot_can_restrict" />
          </fieldset>

          <fieldset v-if="page === 'night'" :disabled="readOnly || !current.can_schedule_night">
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

          <fieldset v-if="page === 'stats'" aria-label="群组统计">
            <p v-if="!dirty && (!form.member_statistics_enabled || !form.statistics_enabled)" class="hint">
              {{ [!form.member_statistics_enabled && '每日人数', !form.statistics_enabled && '群组活动'].filter(Boolean).join('、') }}采集已关闭，可在底部「采集设置」开启。
            </p>
            <GroupStatistics :key="current.chat.id" :chat-id="current.chat.id" :request="api" />
            <details>
              <summary>采集设置</summary>
              <label><input type="checkbox" v-model="form.member_statistics_enabled" :disabled="readOnly" /> 每日人数统计</label>
              <label><input type="checkbox" v-model="form.statistics_enabled" :disabled="readOnly" /> 群组活动统计</label>
              <p class="hint">人数每天采样一次。活动统计记录发言、邀请、进退群和验证结果。</p>
            </details>
          </fieldset>

          <fieldset v-if="page === 'access'">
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
          </fieldset>
          <div v-if="chatConflict" class="error" role="alert">
            <p>群设置已在别处修改，草稿已保留。</p>
            <button type="button" :disabled="chatLoading" @click="openChat(current.chat.id, true)">放弃改动并重新读取</button>
          </div>
          <div class="mini-save">
            <p v-if="error" class="error" role="alert">{{ error }}</p>
            <p v-else-if="notice && !dirty" class="notice" role="status">{{ notice }}</p>
            <small v-else>{{ readOnly ? '仅可查看' : dirty ? '有未保存的修改' : '已同步群设置' }}</small>
            <button v-if="dirty && !readOnly" type="button" :disabled="chatSaving" @click="discard">{{ page === 'welcome' ? '取消' : '撤销' }}</button>
            <button v-if="!readOnly" class="btn-primary" type="submit" :disabled="chatConflict || chatSaving || chatLoading || !dirty">{{ chatSaving ? '保存中…' : '保存设置' }}</button>
          </div>
        </form>
        <p v-if="chatRecordsError && ['records','verify'].includes(page)" role="alert" class="error">{{ chatRecordsError }}</p>
        <p v-if="page === 'records' && notice" class="notice" role="status">{{ notice }}</p>
        <div v-if="page === 'records'" class="split">
          <div>
            <h2>加入与权限记录</h2>
            <p class="hint" v-if="!audits.length">暂无记录</p>
            <ol>
              <li v-for="a in audits" :key="a.id"><code>{{ a.kind }}</code> {{ a.detail }}</li>
            </ol>
          </div>
          <div>
            <h2>判断记录</h2>
            <p class="hint" v-if="!moderationLogs.length">暂无记录</p>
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
      </template>
    </MiniWorkspace>
  </main>
</template>
