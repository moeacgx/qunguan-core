<script setup>
import { onMounted, onUnmounted, ref } from "vue";
import ArcadeGame from "./ArcadeGame.vue";
import { arcadeProtocol, validChallenge } from "./arcade.js";

const params = new URLSearchParams(location.hash.slice(1));
const initData = window.Telegram?.WebApp?.initData || params.get("tgWebAppData");
const verificationId = new URLSearchParams(location.search).get("id");
const challenge = ref(null);
const remaining = ref(0);
let timer;
const busy = ref(false);
const message = ref("");
const passed = ref(false);

async function request(action, id, fields = {}) {
  const response = await fetch("/api/revive", {
    method: "POST",
    headers: { "Content-Type": "application/json", "X-QG-Client": "mini" },
    signal: AbortSignal.timeout(15000),
    body: JSON.stringify({ action: `verify-${action}`, id, init_data: initData, protocol: arcadeProtocol, ...fields }),
  }).catch(() => {
    throw new Error("连接中断，请返回私聊重新打开验证小程序。");
  });
  const data = await response.json().catch(() => null);
  if (!response.ok || !data) throw new Error(data?.error || "验证已结束，请返回群组。 ");
  return data;
}

async function start() {
  if (busy.value || challenge.value || !initData || !verificationId) return;
  busy.value = true;
  message.value = "";
  try {
    const data = await request("start", verificationId);
    if (!validChallenge(data) || data.revealed !== data.steps.length) throw new Error("验证版本已更新，请重新打开按钮。 ");
    challenge.value = data;
    const deadline = Date.now() + data.seconds * 1000;
    remaining.value = data.seconds;
    timer = setInterval(() => {
      remaining.value = Math.max(0, Math.ceil((deadline - Date.now()) / 1000));
    }, 500);
  } catch (error) {
    message.value = error.message;
  } finally {
    busy.value = false;
  }
}

function finish(ok, text) {
  clearInterval(timer);
  challenge.value = null;
  passed.value = ok;
  message.value = text || (ok ? "验证通过，请返回群组。" : "本局未通过，可以在倒计时结束前重试。 ");
}

onUnmounted(() => clearInterval(timer));

onMounted(() => {
  document.title = "进群小游戏验证";
  if (!initData || !verificationId) message.value = "请从机器人私聊里的「打开验证小程序」按钮进入。";
  else start();
});
</script>

<template>
  <main>
    <header><h1>进群小游戏验证</h1><small v-if="challenge">剩余 {{ remaining }} 秒</small></header>
    <template v-if="challenge">
      <p>验证通过后即可回到群组发言。游戏由本群设置随机分配。</p>
      <ArcadeGame :key="challenge.id" :kind="challenge.kind" :challenge="challenge" :request="request" @result="finish" />
    </template>
    <section v-else aria-live="polite">
      <h2>{{ passed ? "验证通过" : "验证状态" }}</h2>
      <p>{{ busy ? "正在准备随机小游戏…" : message }}</p>
      <button v-if="!passed && initData && verificationId" class="primary" :disabled="busy" @click="start">{{ busy ? "准备中…" : "重新打开随机游戏" }}</button>
    </section>
  </main>
</template>

<style scoped>
:global(body) { margin: 0; background: var(--tg-theme-secondary-bg-color, #eef5f2); color: var(--tg-theme-text-color, #143f36); font: 16px/1.6 system-ui, sans-serif; }
main { box-sizing: border-box; width: 100%; max-width: 448px; margin: auto; padding: max(16px, env(safe-area-inset-top)) 14px max(24px, env(safe-area-inset-bottom)); }
main :deep(.arcade), main :deep(.scene) { box-sizing: border-box; min-width: 0; max-width: 100%; }
main :deep(canvas) { display: block; width: 100%; max-width: 100%; height: auto; }
header { display: flex; flex-wrap: wrap; justify-content: space-between; align-items: center; gap: 8px; }
h1,h2 { margin: 0; font-size: 22px; } h2 { font-size: 18px; }
small { color: #12735e; background: #d8f4e9; padding: 3px 8px; border-radius: 7px; font-weight: 650; }
section { padding: 18px; background: var(--tg-theme-bg-color, white); margin: 12px 0; border-radius: 18px; }
.primary { border: 0; border-radius: 12px; width: 100%; padding: 11px; background: #12735e; color: white; font: inherit; }
.primary:disabled { opacity: .6; }
</style>
