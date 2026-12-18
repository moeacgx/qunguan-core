<script setup>
import { onMounted, onUnmounted, ref } from "vue";

const id = new URLSearchParams(location.search).get("id");
const initData = window.Telegram?.WebApp?.initData || new URLSearchParams(location.hash.slice(1)).get("tgWebAppData");
const widget = ref(null);
const phase = ref("loading");
const message = ref("正在核对入群记录…");
const remaining = ref(0);
let widgetId, timer, script;
let disposed = false;

async function request(action, token) {
  const response = await fetch("/api/verify/turnstile", {
    method: "POST",
    headers: { "Content-Type": "application/json", "X-QG-Client": "mini" },
    body: JSON.stringify({ id, init_data: initData, action, token }),
    signal: AbortSignal.timeout(15000),
  }).catch(() => { throw new Error("连接中断，请返回私聊核对验证状态。"); });
  const data = await response.json().catch(() => null);
  if (!response.ok || !data) throw new Error(data?.error || "暂时无法确认验证结果。");
  return data;
}

function clearWidget() {
  clearInterval(timer);
  if (widgetId != null) window.turnstile?.remove(widgetId);
  widgetId = null;
}

function fail(text) {
  if (disposed || phase.value === "passed") return;
  phase.value = "error";
  message.value = text;
  clearWidget();
}

async function submit(token) {
  if (disposed || phase.value !== "ready") return;
  phase.value = "sending";
  message.value = "正在确认验证结果…";
  clearInterval(timer);
  try {
    const data = await request("submit", token);
    if (!data.result) throw new Error("暂时无法确认验证结果。");
    phase.value = "passed";
    message.value = data.result;
    clearWidget();
  } catch (error) {
    fail(error.message);
  }
}

function loadWidget() {
  if (window.turnstile) return Promise.resolve();
  return new Promise((resolve, reject) => {
    script = document.createElement("script");
    script.src = "https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit";
    script.referrerPolicy = "no-referrer";
    script.onload = resolve;
    script.onerror = () => reject(new Error("无法加载 Cloudflare 验证组件。"));
    document.head.appendChild(script);
  });
}

async function open() {
  if (!id || !initData) {
    phase.value = "outside";
    message.value = "请先点击群里的「去私聊验证」，再从机器人私聊打开人机验证。";
    return;
  }
  phase.value = "loading";
  message.value = "正在加载人机验证…";
  try {
    const data = await request("open");
    if (disposed) return;
    remaining.value = data.seconds;
    const expires = Date.now() + data.seconds * 1000;
    timer = setInterval(() => {
      remaining.value = Math.max(0, Math.ceil((expires - Date.now()) / 1000));
      if (!remaining.value) fail("本次验证已超时，请返回机器人私聊查看处理结果。");
    }, 500);
    await loadWidget();
    if (disposed || phase.value !== "loading") return;
    phase.value = "ready";
    message.value = "请完成下方验证，结果将自动提交。";
    widgetId = window.turnstile.render(widget.value, {
      sitekey: data.site_key, action: "join", cData: data.binding, size: "flexible", retry: "never",
      callback: submit,
      "expired-callback": () => fail("令牌已过期，请重新验证。"),
      "error-callback": () => fail("人机验证暂不可用，请重试或联系管理员。"),
    });
  } catch (error) {
    fail(error.message);
  }
}

onMounted(open);
onUnmounted(() => {
  disposed = true;
  clearWidget();
  script?.remove();
});
</script>

<template>
  <main>
    <header>
      <h1>入群验证</h1>
      <span v-if="phase === 'ready'">剩余 {{ remaining }} 秒</span>
    </header>
    <section>
      <strong>Cloudflare Turnstile</strong>
      <p role="status">{{ message }}</p>
      <div ref="widget"></div>
      <button v-if="phase === 'error'" type="button" @click="open">重新验证</button>
    </section>
  </main>
</template>

<style scoped>
:global(body) { margin: 0; background: var(--tg-theme-secondary-bg-color, #eef5f2); color: var(--tg-theme-text-color, #143f36); font: 16px/1.6 system-ui, sans-serif; }
main { max-width: 420px; margin: auto; padding: max(22px, env(safe-area-inset-top)) 10px 30px; }
header { display: flex; align-items: center; justify-content: space-between; margin: 0 6px 16px; }
h1 { margin: 0; font-size: 24px; }
section { padding: 18px 10px; border-radius: 18px; background: var(--tg-theme-bg-color, #fff); }
strong, p { margin: 8px 6px; }
button { margin-top: 8px; width: 100%; border: 0; border-radius: 12px; color: white; background: #12735e; font: inherit; padding: 10px; cursor: pointer; }
</style>
