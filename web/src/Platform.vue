<script setup>
import { onMounted, ref } from "vue";
import OwnerWorkspace from "./OwnerWorkspace.vue";
import WorkspaceIcon from "./WorkspaceIcon.vue";
import { supportsKeys, verifyDevice } from "./passkeys.js";
import "./platform.css";

const config = ref(null);
const authenticated = ref(false);
const busy = ref(false);
const message = ref("");
const pass = ref("");
const confirmation = ref("");
const activation = ref("");
const code = ref("");
const recovery = ref(false);
const localhost = location.hostname === "127.0.0.1" ? `${location.protocol}//localhost:${location.port}/` : "";
async function api(path, options = {}) {
  const response = await fetch(path, { ...options, credentials: "same-origin", cache: "no-store", headers: { "Content-Type": "application/json" } });
  const result = await response.json().catch(() => null);
  if (response.status === 401 && authenticated.value && !(path === "/api/owner/security" && options.method === "POST")) {
    authenticated.value = false;
    message.value = "登录已过期，请重新登录。";
    await readConfig();
  }
  if (!response.ok || !result) throw Object.assign(new Error(result?.error || "请求失败，请重试。"), {status:response.status, code:result?.code});
  return result;
}
async function readConfig() { config.value = await api("/api/auth/config"); }
async function init() {
  busy.value = true;
  message.value = "";
  try {
    await readConfig();
    try { authenticated.value = (await api("/api/me")).owner === true; }
    catch (e) { if (e.status !== 401) throw e; }
  } catch (e) { message.value = e.message; }
  finally { busy.value = false; }
}
async function login(useKey = false) {
  if (busy.value) return;
  busy.value = true;
  message.value = "";
  try {
    let result;
    if (useKey) {
      const begin = await api("/api/auth/passkey/start", {method:"POST", body:"{}"});
      result = await verifyDevice(api, begin, false);
    } else {
      const first = config.value.needs_first_time_setup;
      const data = first ? {activation_code:activation.value.trim(), password:pass.value, confirm_password:confirmation.value} : {password:pass.value,code:code.value.trim()};
      result = await api(first ? "/api/auth/initial-setup" : "/api/auth/owner-login", {method:"POST",body:JSON.stringify(data)});
    }
    if (result.owner !== true) { await readConfig(); throw new Error(result.message || "请重新登录"); }
    authenticated.value = true;
  } catch (e) { message.value = e.message; await readConfig().catch(() => {}); }
  finally { pass.value = confirmation.value = activation.value = code.value = ""; busy.value = false; }
}
async function logout() {
  try {
    await api("/api/auth/logout", {method:"POST",body:"{}"});
    authenticated.value = false;
    recovery.value = false;
    await init();
  } catch(e) {message.value=e.message;}
}
onMounted(init);
</script>
<template>
  <OwnerWorkspace v-if="authenticated" :api="api" :logout-error="message" @logout="logout" />
  <main v-else class="nx-login nx-scope">
    <section class="nx-auth">
      <div class="nx-brand"><img src="/nex-logo.svg" alt="" /><span>NEX</span></div>
      <h1>{{ config?.needs_first_time_setup ? '初始化平台后台' : '平台管理后台' }}</h1>
      <p>{{ config?.needs_first_time_setup ? '使用本机激活码设置所有者密码。' : '使用平台所有者账号登录' }}</p>
      <p v-if="message" class="nx-error" role="alert">{{ message }}</p>
      <form v-if="config" @submit.prevent="login()">
        <label v-if="config.needs_first_time_setup">激活码<input type="password" required autocomplete="off" v-model="activation" /></label>
        <label>所有者密码<input type="password" required :autocomplete="config.needs_first_time_setup ? 'new-password' : 'current-password'" :minlength="config.needs_first_time_setup ? 12 : 1" v-model="pass" :placeholder="config.needs_first_time_setup ? '至少 12 个字符' : '输入登录密码'" /></label>
        <label v-if="config.needs_first_time_setup">确认密码<input type="password" required autocomplete="new-password" v-model="confirmation" /></label>
        <template v-else-if="config.totp">
          <label>{{ recovery ? '一次性恢复码' : '验证器动态码' }}<input v-model.trim="code" :inputmode="recovery ? 'text' : 'numeric'" :maxlength="recovery ? 19 : 6" autocomplete="one-time-code" required :placeholder="recovery ? '输入一枚未使用的恢复码' : '输入 6 位动态码'" /></label>
          <button type="button" class="nx-link" @click="recovery=!recovery;code=''">{{ recovery ? '使用验证器' : '改用恢复码' }}</button>
        </template>
        <button class="nx-primary full" :disabled="busy">{{ busy ? '正在验证…' : config.needs_first_time_setup ? '设置密码并进入' : '登录平台' }}</button>
        <template v-if="config.passkeys && !config.needs_first_time_setup">
          <a v-if="localhost" class="nx-ghost full" :href="localhost">在 localhost 使用通行密钥</a>
          <button v-else class="nx-ghost full" type="button" :disabled="busy || !supportsKeys" @click="login(true)">使用通行密钥登录</button>
        </template>
      </form>
      <button v-else-if="!busy" class="nx-ghost full" @click="init">重新加载</button>
      <p v-else>正在加载…</p>
      <div class="nx-help">管理自己的群组或频道？<a v-if="config?.bot_username" :href="`https://t.me/${config.bot_username}?start=manage`" rel="noreferrer">打开 Telegram 机器人 ↗</a><span v-else>请从 Telegram 机器人进入</span></div>
    </section>
  </main>
</template>
