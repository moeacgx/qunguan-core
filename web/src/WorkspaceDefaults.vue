<script setup>
import { computed, onMounted, reactive, ref } from "vue";
import WorkspaceIcon from "./WorkspaceIcon.vue";
import { copyRules, rulePatch } from "./rule-baseline.js";
import CheckRules from "./CheckRules.vue";
import CheckModes from "./CheckModes.vue";
import JevStatus from "./JevStatus.vue";
import RateLimit from "./RateLimit.vue";
import { profileUsesJEV, speechContent } from "./check-modes.js";
import { rateLimitDraft, rateLimitSummary } from "./rate-limit.js";
import ModulePenalties from "./ModulePenalties.vue";
import JoinRequestScreening from "./JoinRequestScreening.vue";
import { copyPenalties, penaltyDraft, penaltyPatch, penaltyErrors, joinDraft, joinPatch, joinError, saveFailure } from "./penalty-baseline.js";

const props = defineProps({ api: { type: Function, required: true } });
const emit = defineEmits(["busy", "refresh"]);
const defaults = reactive({});
const baseline = ref(null);
const ruleBaseline = ref([]);
const penaltyBaseline = ref({});
const joinBaseline = ref(joinDraft());
const penalties = reactive(penaltyDraft({}));
const joinScreening = reactive(joinDraft());
const penaltyFieldErrors = computed(() => penaltyErrors(penalties, penaltyBaseline.value));
const joinFieldError = computed(() => joinError(joinScreening, joinBaseline.value));
const speechAI = computed(() => defaults.message_check_enabled && ((defaults.speech_checks?.message_mode || "jev") === "jev" || profileUsesJEV(defaults.speech_checks || {})));
const requestAI = computed(() => joinScreening.enabled && profileUsesJEV(joinScreening));
const joinAI = computed(() => profileUsesJEV(defaults, true));
const contentAI = computed(() => defaults.ad_enabled || defaults.keyword_enabled && defaults.keywords?.length > 0);
const loading = ref(false);
const saving = ref(false);
const conflictNeedsReload = ref(false);
const staleNeedsReload = ref(false);
const conflictRulesReady = ref(false);
const readingConflictRules = ref(false);
const feedback = ref(null);
const welcomeTextarea = ref(null);
const jevStatus = ref(null);
const keyword = ref("");
const answer = ref("");
const ruleSection = ref(null);
const verificationTypes = [
  ["arcade", "小游戏"], ["image", "图片"], ["grid", "网格"], ["math", "算术"], ["qa", "问答"],
];
const enabledCount = computed(() => [
  defaults.welcome_enabled,
  defaults.verify_enabled,
  defaults.keyword_enabled || defaults.ad_enabled,
  defaults.message_check_enabled,
  defaults.admin_approval,
  defaults.revival_enabled,
].filter(Boolean).length);
const welcomePreview = computed(() => {
  const text = String(defaults.welcome_text || "");
  return text
    .replaceAll("{NAME}", "小林")
    .replaceAll("{昵称}", "小林")
    .replaceAll("{USERNAME}", "@lin")
    .replaceAll("{用户名}", "@lin")
    .replaceAll("{GROUPNAME}", "NexHub AI 技术交流群")
    .replaceAll("{群名}", "NexHub AI 技术交流群")
    .replaceAll("{MENTION}", "@小林")
    .replaceAll("{提及}", "@小林")
    .replaceAll("{USERID}", "1720386")
    .replaceAll("{用户ID}", "1720386");
});
function insertWelcomeVariable(variable) {
  const textarea = welcomeTextarea.value;
  if (!textarea || !defaults.welcome_enabled) return;
  textarea.focus();
  textarea.setRangeText(variable, textarea.selectionStart, textarea.selectionEnd, "end");
  defaults.welcome_text = textarea.value;
}
const switches = [
  ["keyword_enabled", "关键词检查", "用下方词表辅助模型判断。"],
  ["ad_enabled", "广告识别", "识别消息中的推广和引流内容。"],
];

function snapshot() {
  return {
    ...defaults,
    speech_checks: { ...defaults.speech_checks },
    rate_limit: { ...defaults.rate_limit },
    verify_entry_sec: Number(defaults.verify_entry_sec || 60),
    verify_timeout_sec: Number(defaults.verify_timeout_sec),
    moderation_rules: copyRules(defaults.moderation_rules),
  };
}

const dirty = computed(() => !!baseline.value && (
  JSON.stringify(snapshot()) !== JSON.stringify(baseline.value)
  || Object.keys(penaltyPatch(penalties, penaltyBaseline.value)).length > 0
  || Object.keys(joinPatch(joinScreening, joinBaseline.value)).length > 0
));

function applyDefaults(data) {
  if (typeof data.welcome_enabled !== "boolean" || typeof data.verify_timeout_sec !== "number") {
    throw new Error("服务器未返回有效的新群默认设置");
  }
  Object.assign(defaults, {
    revision: data.revision || 0,
    admin_approval: !!data.admin_approval,
    revival_enabled: !!data.revival_enabled,
    reminder_seconds: data.reminder_seconds || 0,
    spam_filter: !!data.spam_filter,
    welcome_enabled: data.welcome_enabled,
    welcome_text: data.welcome_text,
    verify_enabled: data.verify_enabled,
    verify_type: data.verify_type,
    verify_entry_sec: data.verify_entry_sec || 60,
    verify_timeout_sec: data.verify_timeout_sec,
    verify_fail_action: data.verify_fail_action,
    qa_question: data.qa_question,
    qa_answers: [...(data.qa_answers || [])],
    keyword_enabled: data.keyword_enabled,
    keywords: [...(data.keywords || [])],
    ad_enabled: data.ad_enabled,
    nickname_enabled: data.nickname_enabled,
    bio_enabled: data.bio_enabled,
    nickname_direct_only: !!data.nickname_direct_only,
    bio_direct_only: !!data.bio_direct_only,
    message_check_enabled: data.message_check_enabled,
    speech_checks: speechContent(data.speech_checks),
    rate_limit: rateLimitDraft(data.rate_limit),
    require_avatar: !!data.require_avatar,
    require_username: !!data.require_username,
    moderation_rules: copyRules(data.moderation_rules),
  });
  ruleBaseline.value = copyRules(data.moderation_rules);
  penaltyBaseline.value = copyPenalties(data.penalties);
  Object.assign(penalties, penaltyDraft(data.penalties));
  joinBaseline.value = joinDraft(data.join_request_screening);
  Object.assign(joinScreening, joinDraft(data.join_request_screening));
  baseline.value = JSON.parse(JSON.stringify(snapshot()));
  keyword.value = "";
  answer.value = "";
}

async function loadDefaults() {
  if (conflictNeedsReload.value) return;
  loading.value = true;
  feedback.value = null;
  try {
    const [defaultsResult, statusResult] = await Promise.allSettled([
      props.api("/api/owner/global-defaults"),
      props.api("/api/owner/system-status"),
    ]);
    if (defaultsResult.status === "rejected") throw defaultsResult.reason;
    applyDefaults(defaultsResult.value);
    if (statusResult.status === "fulfilled") {
      const system = statusResult.value;
      const defaultModel = system.jev_default_model || "jev-guard";
      let last = "已配置，暂无判断";
      if (system.jev_state === "unconfigured") last = "未配置";
      else if (system.jev_state === "unknown") last = "模型状态未知";
      jevStatus.value = {
        default_model: defaultModel,
        model: system.jev_model || defaultModel,
        timeout_ms: system.jev_timeout_ms || 1500,
        last,
      };
    } else jevStatus.value = null;
  } catch (error) {
    feedback.value = { kind: "error", text: error.message };
  } finally {
    loading.value = false;
  }
}

async function readConflictRules() {
  if (!conflictNeedsReload.value || conflictRulesReady.value || readingConflictRules.value) return;
  readingConflictRules.value = true;
  try {
    const data = await props.api("/api/owner/global-defaults");
    if (data.moderation_rules !== null && !Array.isArray(data.moderation_rules)) {
      throw new Error("服务器未返回有效的默认规则");
    }
    ruleBaseline.value = copyRules(data.moderation_rules);
    conflictRulesReady.value = true;
    feedback.value = { kind: "error", text: "已读取服务器上的最新规则，旧草稿仍保留。请放弃规则草稿并载入最新规则后再保存。" };
  } catch (error) {
    feedback.value = { kind: "error", text: `重新读取规则失败：${error.message}。草稿仍保留，暂不能保存。` };
  } finally {
    readingConflictRules.value = false;
  }
}

function discardConflictingRuleDraft() {
  if (!conflictNeedsReload.value || !conflictRulesReady.value || saving.value) return;
  defaults.moderation_rules = copyRules(ruleBaseline.value);
  baseline.value.moderation_rules = copyRules(ruleBaseline.value);
  conflictRulesReady.value = false;
  conflictNeedsReload.value = false;
  feedback.value = { kind: "success", text: "已放弃规则草稿并载入最新规则，其他设置的改动仍保留。" };
}

function addEntry(list, input) {
  const text = input.trim();
  if (text && !list.includes(text)) list.push(text);
}

async function reloadAfterStale() {
  if (!staleNeedsReload.value || saving.value) return;
  staleNeedsReload.value = false;
  await loadDefaults();
  if (!feedback.value) feedback.value = { kind: "success", text: "已放弃本次改动并载入服务器上的最新设置。" };
}

async function saveDefaults() {
  if (saving.value || !baseline.value || conflictNeedsReload.value || staleNeedsReload.value) return;
  if (keyword.value.trim() || answer.value.trim()) {
    feedback.value = { kind: "error", text: "还有未加入列表的关键词或答案，请先点击对应的添加按钮。" };
    return;
  }
  const { moderation_rules: rules, ...draft } = snapshot();
  if (draft.verify_type === "qa" && (!draft.qa_question.trim() || !draft.qa_answers.length)) {
    feedback.value = { kind: "error", text: "问答验证需要填写问题并添加至少一个答案。" };
    return;
  }
  if (Object.keys(penaltyFieldErrors.value).length || joinFieldError.value) {
    feedback.value = { kind: "error", text: "处罚或申请审核设置有误，请按各项提示修改后再保存。" };
    return;
  }
  saving.value = true;
  emit("busy", true);
  feedback.value = null;
  let written = false;
  let sentRules = false;
  let sentPenalties = false;
  let sentJoin = false;
  try {
    const body = {
      ...draft,
      ...rulePatch(rules, ruleBaseline.value),
      ...penaltyPatch(penalties, penaltyBaseline.value),
      ...joinPatch(joinScreening, joinBaseline.value),
    };
    sentRules = Object.hasOwn(body, "moderation_rules");
    sentPenalties = Object.hasOwn(body, "penalties");
    sentJoin = Object.hasOwn(body, "join_request_screening");
    const result = await props.api("/api/owner/global-defaults", {
      method: "PUT",
      body: JSON.stringify(body),
    });
    if (result.ok !== true) throw new Error("服务器未确认保存结果");
    written = true;
    emit("refresh");
    applyDefaults(await props.api("/api/owner/global-defaults"));
    feedback.value = { kind: "success", text: "已保存并重新读取，已接入的群组不受影响。" };
  } catch (error) {
    const failure = saveFailure(error, { rules: sentRules, penalties: sentPenalties, join: sentJoin });
    if (written) {
      baseline.value = null;
      feedback.value = { kind: "error", text: `服务器已确认写入，但无法重新读取：${error.message}` };
    } else if (failure.kind === "stale" && failure.scope === "rules") {
      conflictNeedsReload.value = true;
      feedback.value = { kind: "error", text: `${error.message}。草稿仍保留，正在重新读取规则。` };
      await readConflictRules();
    } else if (failure.kind === "stale") {
      staleNeedsReload.value = true;
      feedback.value = { kind: "error", text: `${failure.message}请放弃改动并重新读取后再改。` };
    } else {
      feedback.value = { kind: "error", text: failure.message };
    }
  } finally {
    saving.value = false;
    emit("busy", false);
  }
}

onMounted(loadDefaults);
</script>

<template>
  <div class="defaults-page">
    <section class="defaults-hero">
      <div>
        <p class="defaults-eyebrow">新群默认设置</p>
        <h2>把第一套群组规则定下来</h2>
        <p>机器人接入新群时会复制这里的设置，已经接入的群组不会被覆盖。</p>
      </div>
      <div class="defaults-hero-status"><span></span><strong>{{ dirty ? '有待保存改动' : '配置已生效' }}</strong><small>平台所有者</small></div>
    </section>

    <section class="defaults-summary" aria-label="配置概况">
      <div><small>默认配置模块</small><strong>06</strong><span>全部可用</span></div>
      <div><small>已开启能力</small><strong>{{ enabledCount.toString().padStart(2, '0') }}</strong><span>按需调整</span></div>
      <div><small>提醒消息</small><strong>{{ defaults.reminder_seconds ? defaults.reminder_seconds + ' 秒' : '永久' }}</strong><span>新群默认值</span></div>
      <div><small>保存状态</small><strong>{{ dirty ? '待保存' : '已同步' }}</strong><span>仅影响新群</span></div>
    </section>

    <div class="defaults-workbench">
      <nav class="defaults-index" aria-label="设置分区">
        <span class="defaults-index-title">设置分区</span>
        <a class="active" href="#ow-welcome-title"><b>01</b><span><strong>入群欢迎</strong><small>消息与变量</small></span><i>●</i></a>
        <a href="#ow-verify-title"><b>02</b><span><strong>进群验证</strong><small>流程与时限</small></span><i>●</i></a>
        <a href="#ow-content-title"><b>03</b><span><strong>内容防护</strong><small>规则与反垃圾</small></span><i>○</i></a>
        <a href="#ow-join-title"><b>04</b><span><strong>入群申请</strong><small>审核与权限</small></span><i>●</i></a>
        <a href="#default-rules"><b>05</b><span><strong>违禁词规则</strong><small>统一处置</small></span><i>●</i></a>
      </nav>
      <main class="defaults-sections">
        <div class="ow-callout">
          <WorkspaceIcon name="info" />
          <div><strong>仅影响首次接入的新群</strong><p>机器人首次接入新群时复制这份设置。已接入的群组不会同步更新，可在各群内独立修改。</p></div>
        </div>

  <div v-if="loading" class="ow-panel ow-empty" role="status">正在读取默认设置…</div>
  <div v-else-if="!baseline" class="ow-panel ow-empty">
    <p role="alert">{{ feedback?.text }}</p>
    <button type="button" class="ow-button" @click="loadDefaults">重新读取</button>
  </div>

  <form v-else class="ow-default-form" @submit.prevent="saveDefaults">
    <fieldset class="ow-form-fields" :disabled="saving">
      <legend class="ow-visually-hidden">新群默认设置</legend>
      <div class="ow-default-grid">
        <section class="ow-panel ow-form-panel defaults-welcome-card" aria-labelledby="ow-welcome-title">
          <div class="ow-section-heading"><span class="ow-icon-tile"><WorkspaceIcon name="welcome" /></span><div><h2 id="ow-welcome-title">入群欢迎</h2><p>为新成员发送第一条群消息。</p></div><span class="defaults-state">{{ defaults.welcome_enabled ? '已启用' : '已关闭' }}</span></div>
          <div class="defaults-welcome-layout">
            <div class="defaults-editor">
              <label class="ow-toggle"><span><strong>启用欢迎语</strong><small>新成员会在进群后看到这条消息。</small></span><input type="checkbox" v-model="defaults.welcome_enabled" /></label>
              <label class="ow-field"><span>欢迎语内容</span><textarea ref="welcomeTextarea" v-model="defaults.welcome_text" :disabled="!defaults.welcome_enabled" rows="5" maxlength="1000" /></label>
              <div class="defaults-field-helper"><span>变量会在发送时替换成真实内容</span><span>{{ (defaults.welcome_text || '').length }} / 1000</span></div>
              <div class="defaults-variable-bar" aria-label="插入欢迎语变量">
                <button v-for="variable in ['{昵称}', '{用户名}', '{提及}', '{用户ID}', '{群名}']" :key="variable" type="button" :disabled="!defaults.welcome_enabled" @click="insertWelcomeVariable(variable)">{{ variable }}</button>
              </div>
              <div class="defaults-editor-note"><strong>提示</strong><span>可以直接在句子中写入变量，已经接入的群组不会被这套默认模板覆盖。</span></div>
            </div>
            <aside class="defaults-preview" aria-label="欢迎消息预览">
              <div class="defaults-preview-head"><strong>消息预览</strong><span>成员视角</span></div>
              <div class="defaults-message-preview"><div class="defaults-bot-line"><img src="/nex-logo.svg" alt="" /><strong>NEX-bot · 入群欢迎</strong></div><p>{{ welcomePreview }}</p><small>刚刚</small></div>
              <p class="defaults-preview-caption">预览使用模拟成员“小林”和示例群名，仅用于检查排版与变量位置。</p>
            </aside>
          </div>
        </section>

        <section class="ow-panel ow-form-panel" aria-labelledby="ow-verify-title">
          <div class="ow-section-heading"><span class="ow-icon-tile"><WorkspaceIcon name="defaults" /></span><div><h2 id="ow-verify-title">进群验证</h2><p>先查已选资料，再按设置答题。</p></div></div>
          <JevStatus v-if="jevStatus" :status="jevStatus" :enabled="joinAI" state-label="系统状态">模型不可用时跳过资料处罚。答题与超时由本地处理。</JevStatus>
          <CheckModes scene="verify" :draft="defaults" :disabled="saving" />
          <a href="#default-rules" @click.prevent="ruleSection?.scrollIntoView({ block: 'start' })">违禁词规则</a>
          <label class="ow-toggle"><span><strong>答题验证</strong><small>关闭后，新成员无需作答。</small></span><input type="checkbox" v-model="defaults.verify_enabled" /></label>
          <div class="ow-field-grid ow-verify-grid">
            <label class="ow-field"><span>验证方式</span><select v-model="defaults.verify_type" :disabled="!defaults.verify_enabled"><option v-for="[value, label] in verificationTypes" :key="value" :value="value">{{ label }}</option></select></label>
            <label class="ow-field"><span>入口点击时限（秒）</span><input v-model.number="defaults.verify_entry_sec" :disabled="!defaults.verify_enabled" type="number" min="1" max="900" required /></label>
            <label class="ow-field"><span>验证时长（秒）</span><input v-model.number="defaults.verify_timeout_sec" :disabled="!defaults.verify_enabled" type="number" min="1" max="900" required /></label>
          </div>
          <div v-if="defaults.verify_type === 'qa'" class="ow-field-group">
            <label class="ow-field"><span>自定义问题</span><input type="text" v-model="defaults.qa_question" maxlength="200" required /></label>
            <div class="ow-field">
              <label for="ow-answer">可接受的答案</label>
              <ul v-if="defaults.qa_answers.length" class="ow-chips"><li v-for="(item, index) in defaults.qa_answers" :key="item">{{ item }}<button type="button" :aria-label="`移除答案 ${item}`" @click="defaults.qa_answers.splice(index, 1)"><WorkspaceIcon name="close" /></button></li></ul>
              <div class="ow-inline-field"><input id="ow-answer" type="text" v-model="answer" @keydown.enter.prevent="addEntry(defaults.qa_answers, answer); answer = ''" /><button class="ow-button" type="button" @click="addEntry(defaults.qa_answers, answer); answer = ''">添加答案</button></div>
            </div>
          </div>
          <ModulePenalties :modules="['verify_failure']" :draft="penalties" :baseline="penaltyBaseline" :form="defaults" :errors="penaltyFieldErrors" :disabled="saving" :bot-can-restrict="null" />
        </section>

        <section class="ow-panel ow-form-panel" aria-labelledby="ow-content-title">
          <div class="ow-section-heading"><span class="ow-icon-tile"><WorkspaceIcon name="filter" /></span><div><h2 id="ow-content-title">关键词与反垃圾</h2><p>为新群开启的内容检查项。</p></div></div>
          <JevStatus v-if="jevStatus" :status="jevStatus" :enabled="contentAI" state-label="系统状态">消息词表、广告与反垃圾仍按各自开关执行。模型不可用时跳过 AI 处罚。</JevStatus>
          <label v-for="[key, label, hint] in switches" :key="key" class="ow-toggle"><span><strong>{{ label }}</strong><small>{{ hint }}</small></span><input type="checkbox" v-model="defaults[key]" /></label>
          <div class="ow-field">
            <label for="ow-keyword">关键词词表</label>
            <ul v-if="defaults.keywords.length" class="ow-chips"><li v-for="(item, index) in defaults.keywords" :key="item">{{ item }}<button type="button" :aria-label="`移除关键词 ${item}`" @click="defaults.keywords.splice(index, 1)"><WorkspaceIcon name="close" /></button></li></ul>
            <div class="ow-inline-field"><input id="ow-keyword" type="text" v-model="keyword" @keydown.enter.prevent="addEntry(defaults.keywords, keyword); keyword = ''" /><button type="button" class="ow-button" @click="addEntry(defaults.keywords, keyword); keyword = ''">添加关键词</button></div>
          </div>
          <ModulePenalties :modules="['keyword', 'ad']" :draft="penalties" :baseline="penaltyBaseline" :form="defaults" :errors="penaltyFieldErrors" :disabled="saving" :bot-can-restrict="null" />
        </section>

        <section class="ow-panel ow-form-panel">
          <JevStatus v-if="jevStatus" :status="jevStatus" :enabled="speechAI" state-label="系统状态">直接规则优先。选择「直接＋JEV」时，无直接命中再复核。</JevStatus>
          <label class="ow-toggle"><strong>发言检查</strong><input type="checkbox" v-model="defaults.message_check_enabled" /></label>
          <label class="ow-toggle">必须设置头像<input type="checkbox" v-model="defaults.require_avatar" /></label>
          <label class="ow-toggle">必须设置 Telegram 用户名<input type="checkbox" v-model="defaults.require_username" /></label>
          <CheckModes scene="speech" :draft="defaults.speech_checks" :disabled="saving" />
          <RateLimit :draft="defaults.rate_limit" :disabled="saving" />
          <small>限速摘要：{{ rateLimitSummary(defaults.rate_limit) }} · 发言检查关闭时暂停</small>
          <small>按所选范围执行。直接规则优先，选「直接＋JEV」时才复核未命中项。头像或用户名缺失时，按发言处置执行，未设处置时仅提示。</small>
          <a href="#default-rules" @click.prevent="ruleSection?.scrollIntoView({ block: 'start' })">违禁词规则</a>
          <ModulePenalties :modules="['message']" :draft="penalties" :baseline="penaltyBaseline" :form="defaults" :errors="penaltyFieldErrors" :disabled="saving" :bot-can-restrict="null" />
        </section>

        <section class="ow-panel ow-form-panel" aria-labelledby="ow-join-title">
          <div class="ow-section-heading"><span class="ow-icon-tile"><WorkspaceIcon name="groups" /></span><div><h2 id="ow-join-title">入群申请审核</h2><p>只处理需要管理员批准的入群申请。</p></div></div>
          <JevStatus v-if="jevStatus" :status="jevStatus" :enabled="requestAI" state-label="系统状态">模型不可用且无其他明确违规依据时，留给管理员审核。</JevStatus>
          <a href="#default-rules" @click.prevent="ruleSection?.scrollIntoView({ block: 'start' })">违禁词规则</a>
          <JoinRequestScreening :draft="joinScreening" :error="joinFieldError" :disabled="saving" chat-type="" :bot-can-invite="null" />
        </section>

        <section class="ow-panel ow-form-panel nx-scope">
          <h2>新群管理选项</h2>
          <label class="nx-line">管理员一次放行<input type="checkbox" v-model="defaults.admin_approval" /></label>
          <label class="nx-line">验证失败小游戏复活<input type="checkbox" v-model="defaults.revival_enabled" /></label>
          <label class="nx-line">反垃圾 · 屏蔽链接<input type="checkbox" v-model="defaults.spam_filter" /></label>
          <label>发言提醒保留秒数，0 表示永久<input type="number" min="0" max="86400" required v-model.number="defaults.reminder_seconds" /></label>
        </section>
        <section class="ow-panel ow-form-panel" id="default-rules" ref="ruleSection">
          <h2>违禁词规则</h2>
          <JevStatus v-if="jevStatus" :status="jevStatus" :enabled="speechAI || requestAI || joinAI" state-label="系统状态" />
          <CheckRules :rules="defaults.moderation_rules" :settings="defaults" :screening="joinScreening" :disabled="saving" />
          <small>发言和进群共用资料处罚。申请审核只决定是否拒绝申请。</small>
          <ModulePenalties :modules="['nickname', 'bio']" :draft="penalties" :baseline="penaltyBaseline" :form="defaults" :errors="penaltyFieldErrors" :disabled="saving" :bot-can-restrict="null" />
        </section>
      </div>

      <div class="ow-save-strip">
        <div>
          <p :class="feedback && `ow-feedback-${feedback.kind}`" :role="feedback?.kind === 'error' ? 'alert' : 'status'">{{ feedback?.text || (dirty ? '还有未保存的改动。' : '改动仅适用于首次接入的新群。') }}</p>
          <template v-if="conflictNeedsReload">
            <button v-if="conflictRulesReady" type="button" class="ow-button" @click="discardConflictingRuleDraft">放弃规则草稿并载入最新规则</button>
            <button v-else type="button" class="ow-button" :disabled="readingConflictRules" @click="readConflictRules">{{ readingConflictRules ? "正在重新读取规则…" : "重试读取规则" }}</button>
          </template>
          <button v-if="staleNeedsReload" type="button" class="ow-button" :disabled="saving" @click="reloadAfterStale">放弃改动并重新读取</button>
        </div>
        <button type="submit" class="ow-button ow-primary" :disabled="saving || !dirty || conflictNeedsReload || staleNeedsReload">{{ conflictNeedsReload ? "规则冲突，暂不能保存" : staleNeedsReload ? "设置已过期，暂不能保存" : saving ? "正在保存…" : "保存默认设置" }}</button>
      </div>
    </fieldset>
  </form>
      </main>
    </div>
  </div>
</template>
