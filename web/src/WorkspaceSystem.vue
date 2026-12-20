<script setup>
import { computed, onMounted, reactive, ref, watch } from "vue";
import WorkspaceIcon from "./WorkspaceIcon.vue";

const props = defineProps({
  api: { type: Function, required: true },
  status: { type: Object, default: null },
  statusError: { type: String, default: "" },
});
const emit = defineEmits(["refresh", "busy"]);
const token = ref("");
const candidate = ref(null);
const tokenBusy = ref("");
const tokenFeedback = ref(null);
const modelDefinitions = [
  { id: "jev", title: "JEV 审核", icon: "spark", stage: "当前接入", description: "入群申请、资料和消息复核使用的审核服务。" },
  { id: "text", title: "文本审核", icon: "message", stage: "待接入", description: "为文本内容审核准备独立的模型端点。" },
  { id: "vision", title: "图片识别", icon: "brand", stage: "待接入", description: "为图片内容识别准备独立的视觉模型端点。" },
  { id: "nsfw", title: "色情内容拦截", icon: "security", stage: "后续扩展", description: "预留给图片和媒体色情内容识别，接入后再启用。" },
];
const modelConfigs = reactive({
  text: { enabled: false, base_url: "", model: "", timeout_ms: 5000, configured: false, key_set: false, key: "" },
  vision: { enabled: false, base_url: "", model: "", timeout_ms: 5000, configured: false, key_set: false, key: "" },
  nsfw: { enabled: false, base_url: "", model: "", timeout_ms: 5000, configured: false, key_set: false, key: "" },
});
const modelBusy = ref("");
const modelFeedback = ref(null);
const jev = reactive({ base_url: "", key: "", model: "", timeout_ms: 1500 });
const savedJev = ref(null);
const jevBusy = ref("");
const jevFeedback = ref(null);
const turnstile = ref(null);
const siteKey = ref("");
const secret = ref("");
const turnstileBusy = ref("");
const turnstileFeedback = ref(null);
const keepSecret = computed(() => turnstile.value?.secret_set && turnstile.value.site_key === siteKey.value.trim());
const tokenLabel = computed(() => ({ running: "运行中", unconfigured: "未配置", unknown: "状态未知" })[props.status?.bot_state] || (props.statusError ? "读取失败" : "待确认"));
const cleanedUrl = computed(() => jev.base_url.trim().replace(/\/+$/, ""));
const canReuseKey = computed(() => savedJev.value?.configured === true && cleanedUrl.value === savedJev.value.base_url);

watch([tokenBusy, modelBusy, jevBusy, turnstileBusy], () => emit("busy", Boolean(tokenBusy.value || modelBusy.value || jevBusy.value || turnstileBusy.value)), { flush: "sync" });
watch(() => [jev.base_url, jev.key, jev.model, jev.timeout_ms], () => {
  if (jevFeedback.value?.test) jevFeedback.value = null;
}, { flush: "sync" });

function setFeedback(target, kind, text, test = false) {
  target.value = { kind, text, test };
}

async function validateToken() {
  if (tokenBusy.value) return;
  candidate.value = null;
  tokenFeedback.value = null;
  tokenBusy.value = "validate";
  try {
    const result = await props.api("/api/owner/token-validate", { method: "POST", body: JSON.stringify({ token: token.value.trim() }) });
    if (result.ok !== true || !result.bot_id) throw new Error("服务器未确认候选机器人身份");
    candidate.value = result;
    token.value = "";
  } catch (error) {
    setFeedback(tokenFeedback, "error", error.message);
  } finally {
    tokenBusy.value = "";
  }
}

async function commitToken() {
  if (!candidate.value || tokenBusy.value) return;
  tokenBusy.value = "commit";
  tokenFeedback.value = null;
  try {
    const result = await props.api("/api/owner/token-commit", { method: "POST", body: "{}" });
    if (result.ok !== true) throw new Error("服务器未确认 Token 已生效");
    candidate.value = null;
    setFeedback(tokenFeedback, "success", "Token 已提交。运行状态以服务器重新读取的结果为准。");
    emit("refresh");
  } catch (error) {
    candidate.value = null;
    setFeedback(tokenFeedback, "error", `${error.message}。请重新验证 Token。`);
  } finally {
    tokenBusy.value = "";
  }
}

function modelState(definition) {
  if (definition.id === "jev") {
    return props.status?.jev_state === "running" ? "已接入" : props.status?.jev_state === "unknown" ? "状态未知" : "待配置";
  }
  const cfg = modelConfigs[definition.id];
  if (cfg?.configured && cfg.enabled) return "已保存 · 待接入";
  if (cfg?.configured) return "已保存 · 未启用";
  return definition.stage;
}

async function loadModels() {
  modelBusy.value = "load";
  modelFeedback.value = null;
  try {
    const result = await props.api("/api/owner/model-configs");
    if (!result.configs || typeof result.configs !== "object") throw new Error("服务器未返回有效的模型配置");
    applyModelConfigs(result.configs);
  } catch (error) {
    setFeedback(modelFeedback, "error", error.message);
  } finally {
    modelBusy.value = "";
  }
}

function applyModelConfigs(configs) {
  for (const definition of modelDefinitions) {
    if (definition.id === "jev") continue;
    const saved = configs[definition.id] || {};
    Object.assign(modelConfigs[definition.id], {
      enabled: saved.enabled === true,
      base_url: saved.base_url || "",
      model: saved.model || "",
      timeout_ms: Number(saved.timeout_ms) || 5000,
      configured: saved.configured === true,
      key_set: saved.key_set === true,
      key: "",
    });
  }
}

async function saveModels() {
  if (modelBusy.value) return;
  modelBusy.value = "save";
  modelFeedback.value = null;
  try {
    const configs = Object.fromEntries(modelDefinitions.filter(definition => definition.id !== "jev").map(definition => {
      const cfg = modelConfigs[definition.id];
      return [definition.id, {
        enabled: cfg.enabled,
        base_url: cfg.base_url.trim(),
        model: cfg.model.trim(),
        timeout_ms: Number(cfg.timeout_ms),
        key: cfg.key.trim() || (cfg.key_set ? "***已配置***" : ""),
      }];
    }));
    const result = await props.api("/api/owner/model-configs", {
      method: "PUT",
      body: JSON.stringify({ configs }),
    });
    if (result.ok !== true) throw new Error("服务器未确认模型配置已保存");
    if (!result.configs || typeof result.configs !== "object") throw new Error("服务器未返回保存后的模型配置");
    applyModelConfigs(result.configs);
    setFeedback(modelFeedback, "success", "模型能力配置已保存。文本、图片识别和色情拦截接入运行时后才会生效。");
    modelBusy.value = "";
  } catch (error) {
    setFeedback(modelFeedback, "error", error.message);
    modelBusy.value = "";
  }
}

async function readJev() {
  const result = await props.api("/api/owner/jev-config");
  if (typeof result.configured !== "boolean" || typeof result.timeout_ms !== "number") throw new Error("服务器未返回有效的 JEV 配置");
  savedJev.value = { configured: result.configured, base_url: result.base_url || "" };
  Object.assign(jev, { base_url: result.base_url || "", key: "", model: result.model || "", timeout_ms: result.timeout_ms });
}

async function loadJev() {
  jevBusy.value = "load";
  jevFeedback.value = null;
  try {
    await readJev();
  } catch (error) {
    setFeedback(jevFeedback, "error", error.message);
  } finally {
    jevBusy.value = "";
  }
}

async function submitJev(mode, form) {
  if (jevBusy.value || !form.reportValidity()) return;
  if (!jev.key.trim() && !canReuseKey.value) {
    setFeedback(jevFeedback, "error", "首次配置或更换地址时，请输入对应的 API 密钥。");
    return;
  }
  jevBusy.value = mode;
  jevFeedback.value = null;
  let written = false;
  try {
    const result = await props.api(mode === "test" ? "/api/owner/jev-test" : "/api/owner/jev-config", {
      method: mode === "test" ? "POST" : "PUT",
      body: JSON.stringify({ ...jev, base_url: cleanedUrl.value, key: jev.key.trim() || "***已配置***", timeout_ms: Number(jev.timeout_ms) }),
    });
    if (result.ok !== true) throw new Error("服务器未确认操作结果");
    if (mode === "test") {
      setFeedback(jevFeedback, "success", "当前表单配置连接成功，尚未保存本次改动。", true);
    } else {
      written = true;
      jev.key = "";
      await readJev();
      setFeedback(jevFeedback, "success", "JEV 配置已保存并重新读取。");
    }
  } catch (error) {
    if (written) savedJev.value = null;
    setFeedback(jevFeedback, "error", written ? `服务器已确认写入，但无法重新读取：${error.message}` : error.message, mode === "test");
  } finally {
    if (written) emit("refresh");
    jevBusy.value = "";
  }
}

async function loadTurnstile() {
  if (turnstileBusy.value) return;
  turnstileBusy.value = "load";
  turnstileFeedback.value = null;
  try {
    const result = await props.api("/api/owner/turnstile-config");
    if (!Number.isInteger(result.revision)) throw new Error("无法读取人机验证设置。");
    turnstile.value = result;
    siteKey.value = result.site_key;
    secret.value = "";
  } catch (error) {
    setFeedback(turnstileFeedback, "error", error.message);
  } finally {
    turnstileBusy.value = "";
  }
}

async function saveTurnstile() {
  if (!turnstile.value || turnstileBusy.value) return;
  turnstileBusy.value = "save";
  turnstileFeedback.value = null;
  try {
    const result = await props.api("/api/owner/turnstile-config", {
      method: "PUT",
      body: JSON.stringify({ site_key: siteKey.value.trim(), secret: secret.value.trim(), revision: turnstile.value.revision }),
    });
    if (!result.secret_set || !Number.isInteger(result.revision)) throw new Error("请重新读取人机验证设置。");
    turnstile.value = result;
    siteKey.value = result.site_key;
    secret.value = "";
    setFeedback(turnstileFeedback, "success", "已保存，所有启用人机验证的群将使用此小组件。");
    emit("refresh");
  } catch (error) {
    if (error.status === 409) {
      turnstile.value = null;
      secret.value = "";
    }
    setFeedback(turnstileFeedback, "error", error.message);
  } finally {
    turnstileBusy.value = "";
  }
}

onMounted(loadJev);
onMounted(loadModels);
onMounted(loadTurnstile);
</script>

<template>
  <div class="ow-system-grid">
    <section class="ow-panel ow-form-panel ow-model-capabilities" aria-labelledby="ow-models-title">
      <div class="ow-section-heading">
        <span class="ow-icon-tile"><WorkspaceIcon name="spark" /></span>
        <div><h2 id="ow-models-title">AI 模型能力</h2><p>按用途分别保存模型端点，方便后续接入文本、图片和色情内容拦截。</p></div>
      </div>
      <p class="ow-model-note">JEV 是当前已经接入的审核服务。其他能力可以先填写并保存，状态会保持为“待接入”，不会提前触发审核请求。</p>
      <form class="ow-model-form" @submit.prevent="saveModels">
      <div class="ow-model-grid">
        <article v-for="definition in modelDefinitions" :key="definition.id" class="ow-model-card" :class="{ 'ow-model-card-planned': definition.id !== 'jev' }">
          <div class="ow-model-card-head">
            <span class="ow-icon-tile"><WorkspaceIcon :name="definition.icon" /></span>
            <div><h3>{{ definition.title }}</h3><p>{{ definition.description }}</p></div>
            <span class="ow-badge" :class="{ 'ow-badge-good': definition.id === 'jev' && props.status?.jev_state === 'running' }">{{ modelState(definition) }}</span>
          </div>
          <template v-if="definition.id === 'jev'">
            <div class="ow-model-readonly"><strong>当前审核链路</strong><span>{{ props.status?.jev_model || props.status?.jev_default_model || 'jev-guard' }} · {{ props.status?.jev_timeout_ms || 1500 }} 毫秒</span><small>详细地址、密钥和连接测试在下方的 JEV 审核接口中设置。</small></div>
          </template>
          <template v-else>
            <label class="ow-model-switch"><span><strong>允许后续接入</strong><small>接入对应能力后才会读取此开关。</small></span><button type="button" class="nx-toggle" role="switch" :aria-label="definition.title + '启用'" :aria-checked="modelConfigs[definition.id].enabled" :disabled="Boolean(modelBusy)" @click="modelConfigs[definition.id].enabled = !modelConfigs[definition.id].enabled"><span></span></button></label>
            <div class="ow-field-group">
              <label class="ow-field"><span>兼容 API 地址</span><input v-model.trim="modelConfigs[definition.id].base_url" type="url" placeholder="https://api.example.com" /></label>
              <label class="ow-field"><span>模型 ID</span><input v-model.trim="modelConfigs[definition.id].model" type="text" placeholder="填写模型名称" /></label>
              <label class="ow-field"><span>API 密钥</span><input v-model="modelConfigs[definition.id].key" type="password" autocomplete="off" :placeholder="modelConfigs[definition.id].key_set ? '留空保留已保存的密钥' : '输入模型服务密钥'" /></label>
              <label class="ow-field"><span>超时（毫秒）</span><input v-model.number="modelConfigs[definition.id].timeout_ms" type="number" min="1" max="30000" /></label>
            </div>
          </template>
        </article>
      </div>
      <div class="ow-action-row"><button type="submit" class="ow-button ow-primary" :disabled="Boolean(modelBusy)">{{ modelBusy === 'save' ? '正在保存…' : '保存模型能力配置' }}</button><button v-if="modelBusy !== 'load'" type="button" class="ow-button" :disabled="Boolean(modelBusy)" @click="loadModels">重新读取</button></div>
      </form>
      <p v-if="modelBusy === 'load'" role="status">正在读取模型能力配置…</p>
      <p v-if="modelFeedback" :role="modelFeedback.kind === 'error' ? 'alert' : 'status'" :class="'ow-feedback-' + modelFeedback.kind">{{ modelFeedback.text }}</p>
    </section>

    <section class="ow-panel ow-form-panel ow-turnstile" aria-labelledby="ow-turnstile-title">
      <div class="ow-section-heading">
        <span class="ow-icon-tile"><WorkspaceIcon name="defaults" /></span>
        <div>
          <h2 id="ow-turnstile-title">Cloudflare Turnstile</h2>
          <p v-if="turnstile?.hostname">入群人机验证共用此小组件。请允许域名 <strong>{{ turnstile.hostname }}</strong>。</p>
        </div>
        <span v-if="turnstile" class="ow-badge" :class="{ 'ow-badge-good': turnstile.secret_set }">{{ turnstile.secret_set ? '已配置' : '待配置' }}</span>
      </div>
      <p v-if="turnstileBusy === 'load'" role="status">正在读取人机验证配置…</p>
      <button v-else-if="!turnstile" type="button" class="ow-button" @click="loadTurnstile">重新读取人机验证配置</button>
      <form v-else class="ow-field-group" @submit.prevent="saveTurnstile" @input="turnstileFeedback = null">
        <p v-if="turnstile.problem" class="ow-muted">{{ turnstile.problem }}</p>
        <fieldset class="ow-form-fields ow-field-grid" :disabled="!!turnstileBusy || !turnstile.hostname || !turnstile.master_ready">
          <legend class="ow-visually-hidden">人机验证小组件</legend>
          <label class="ow-field"><span>Site Key</span>
            <input v-model.trim="siteKey" type="text" required autocomplete="off" autocapitalize="none" spellcheck="false" placeholder="小组件的公开密钥" />
          </label>
          <label class="ow-field"><span>Secret</span>
            <input v-model="secret" type="password" :required="!keepSecret" autocomplete="new-password" :placeholder="keepSecret ? '已加密保存，更换时填写' : '与 Site Key 配对的密钥'" />
          </label>
        </fieldset>
        <div class="ow-action-row">
          <button type="submit" class="ow-button ow-primary" :disabled="!!turnstileBusy || !turnstile.master_ready || !turnstile.hostname || !siteKey.trim() || !secret.trim()">{{ turnstileBusy === 'save' ? '正在保存…' : '保存人机验证配置' }}</button>
          <small v-if="turnstile.revision && secret.trim()">更换后，正在验证的成员会收到新入口并重新计时。</small>
        </div>
      </form>
      <p v-if="turnstileFeedback" :role="turnstileFeedback.kind === 'error' ? 'alert' : 'status'" :class="'ow-feedback-' + turnstileFeedback.kind">{{ turnstileFeedback.text }}</p>
    </section>

    <section class="ow-panel ow-form-panel" aria-labelledby="ow-bot-title">
      <div class="ow-section-heading"><span class="ow-icon-tile"><WorkspaceIcon name="bot" /></span><div><h2 id="ow-bot-title">机器人身份</h2><p>先验证 Token，再确认启用机器人。</p></div></div>
      <dl class="ow-definition">
        <div><dt>当前状态</dt><dd><span class="ow-badge" :class="{ 'ow-badge-good': status?.bot_state === 'running' }">{{ tokenLabel }}</span></dd></div>
        <div><dt>Telegram 用户名</dt><dd><a v-if="status?.bot_username" :href="`https://t.me/${status.bot_username}`" target="_blank" rel="noopener noreferrer">@{{ status.bot_username }}</a><span v-else>—</span></dd></div>
        <div><dt>机器人 ID</dt><dd>{{ status?.bot_id || "—" }}</dd></div>
      </dl>
      <div v-if="statusError" class="ow-inline-feedback"><p role="alert" class="ow-feedback-error">{{ statusError }}</p><button type="button" class="ow-button" @click="emit('refresh')">重新读取状态</button></div>

      <form class="ow-field-group" @submit.prevent="validateToken">
        <label class="ow-field"><span>新的 Bot Token</span><input v-model="token" type="password" autocomplete="off" required :disabled="Boolean(tokenBusy)" @input="candidate = null; tokenFeedback = null" /></label>
        <p class="ow-muted">验证不会替换正在使用的 Token。请核对候选机器人的身份。</p>
        <button type="submit" class="ow-button" :disabled="Boolean(tokenBusy) || !token.trim()">{{ tokenBusy === 'validate' ? '正在验证…' : '验证 Token' }}</button>
      </form>

      <div v-if="candidate" class="ow-candidate">
        <strong>验证通过，尚未生效</strong>
        <p>{{ candidate.bot_username ? `@${candidate.bot_username} · ` : "" }}ID {{ candidate.bot_id }}</p>
        <div class="ow-action-row"><button type="button" class="ow-button ow-primary" :disabled="Boolean(tokenBusy)" @click="commitToken">{{ tokenBusy === 'commit' ? '正在提交…' : '确认并启用' }}</button><button type="button" class="ow-button" :disabled="Boolean(tokenBusy)" @click="candidate = null">取消本次操作</button></div>
      </div>
      <p v-if="tokenFeedback" :role="tokenFeedback.kind === 'error' ? 'alert' : 'status'" :class="`ow-feedback-${tokenFeedback.kind}`">{{ tokenFeedback.text }}</p>
    </section>

    <section class="ow-panel ow-form-panel" aria-labelledby="ow-jev-title">
      <div class="ow-section-heading"><span class="ow-icon-tile"><WorkspaceIcon name="spark" /></span><div><h2 id="ow-jev-title">JEV 审核接口</h2><p>为内容审核与本地规则复核提供模型判断。</p></div></div>
      <p class="ow-muted">{{ status?.jev_source === 'env' ? '当前实例使用启动环境配置。在此保存后，使用新配置。' : (savedJev?.configured ? '已保存接口配置。是否可用请以连接测试结果为准。' : '配置接口后，可以测试连接再保存。') }}</p>
      <p v-if="jevBusy === 'load'" role="status">正在读取 JEV 配置…</p>
      <button v-else-if="!savedJev" type="button" class="ow-button" @click="loadJev">重新读取 JEV 配置</button>
      <form v-else class="ow-field-group" @submit.prevent="submitJev('save', $event.currentTarget)">
        <fieldset class="ow-form-fields ow-field-group" :disabled="Boolean(jevBusy)">
          <legend class="ow-visually-hidden">JEV 接口参数</legend>
          <label class="ow-field"><span>基础 URL</span><input v-model.trim="jev.base_url" type="url" placeholder="https://jev.example.com" required /></label>
          <label class="ow-field"><span>API 密钥</span><input v-model="jev.key" type="password" autocomplete="off" :placeholder="canReuseKey ? '留空保留已保存的密钥' : '输入接口对应的密钥'" /><small v-if="savedJev.configured && !canReuseKey">更换地址不会复用旧密钥。</small></label>
          <div class="ow-field-grid">
            <label class="ow-field"><span>模型</span><input v-model.trim="jev.model" type="text" placeholder="jev-guard" /></label>
            <label class="ow-field"><span>超时（毫秒）</span><input v-model.number="jev.timeout_ms" type="number" min="1" max="10000" required /></label>
          </div>
          <div class="ow-action-row"><button type="submit" class="ow-button ow-primary">{{ jevBusy === 'save' ? '正在保存…' : '保存配置' }}</button><button type="button" class="ow-button" @click="submitJev('test', $event.currentTarget.form)">{{ jevBusy === 'test' ? '正在测试…' : '测试连接' }}</button></div>
        </fieldset>
      </form>
      <p v-if="jevFeedback" :role="jevFeedback.kind === 'error' ? 'alert' : 'status'" :class="`ow-feedback-${jevFeedback.kind}`">{{ jevFeedback.text }}</p>
    </section>
  </div>
</template>
