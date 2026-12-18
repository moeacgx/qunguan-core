<script setup>
import { onMounted, ref } from "vue";
import ArcadeGame from "./ArcadeGame.vue";
import { games } from "./arcade.js";

const groups = ref([]);
const current = ref(null);
const game = ref(null);
const busy = ref(false);
const message = ref("");
const passed = ref(false);
const params = new URLSearchParams(location.hash.slice(1));
const initData = window.Telegram?.WebApp?.initData || params.get("tgWebAppData");

async function request(action, id, fields = {}) {
  const response = await fetch("/api/revive", {
    method: "POST",
    headers: { "Content-Type": "application/json", "X-QG-Client": "mini" },
    body: JSON.stringify({ action, id, init_data: initData, ...fields }),
    signal: AbortSignal.timeout(15000),
  }).catch(() => {
    throw new Error("连接中断，请返回列表核对复活状态。");
  });
  const data = await response.json().catch(() => null);
  if (!response.ok || !data) throw new Error(data?.error || "请求失败，请重试。");
  return data;
}

async function load() {
  if (!initData || busy.value) return;
  busy.value = true;
  message.value = "";
  passed.value = false;
  current.value = null;
  groups.value = [];
  try {
    groups.value = (await request("list")).groups;
    if (!groups.value.length) message.value = "当前没有符合复活条件的验证记录。";
  } catch (error) {
    message.value = error.message;
  } finally {
    busy.value = false;
  }
}

async function start(group, choice) {
  if (busy.value || game.value || !group.remaining) return;
  busy.value = true;
  current.value = group;
  message.value = "";
  try {
    const data = await request("start", group.id, { protocol: 2, choice });
    if (!Object.hasOwn(games, data.kind) || data.steps?.length !== 4) throw new Error("请重新打开复活小游戏。");
    game.value = data;
  } catch (error) {
    message.value = error.message;
  } finally {
    busy.value = false;
  }
}

function result(ok, text) {
  game.value = null;
  passed.value = ok;
  message.value = text;
}

onMounted(() => {
  document.title = "验证复活";
  load();
});
</script>

<template>
  <main>
    <header>
      <h1>验证复活</h1>
      <span v-if="game" class="timer">还可重试 {{ game.remaining }} 次</span>
    </header>
    <section v-if="!initData">
      <h2>从 Telegram 私聊进入</h2>
      <p>向群管机器人发送 <code>/revive</code>，再点「打开复活小游戏」。</p>
      <p>仅限进群验证失败造成的禁言或封禁。其他处罚请联系群管理员。</p>
    </section>
    <template v-else-if="game">
      <p>{{ current.title }}</p>
      <ArcadeGame :key="game.id" :kind="game.kind" :challenge="game" :request="request" @result="result" />
    </template>
    <section v-else-if="message" aria-live="polite">
      <h2>{{ passed ? '挑战通过' : '复活状态' }}</h2>
      <p>{{ message }}</p>
      <button class="primary" @click="load">返回群组列表</button>
    </section>
    <template v-else>
      <p v-if="busy" role="status">正在核对复活资格…</p>
      <p v-else>每局限时 60 秒，每次验证失败最多挑战 3 次，开局即计次。</p>
      <section v-for="group in groups" :key="group.id">
        <h2>{{ group.title }}</h2>
        <p>{{ group.kind === 'ban' ? '通关后可以重新申请入群。' : '通关后解除本次验证禁言。' }}</p>
        <template v-if="group.choices && group.remaining">
          <p>自选游戏 · 剩 {{ group.remaining }} 次</p>
          <button v-for="key in group.choices" :key="key" class="primary" :disabled="busy" @click="start(group, key)">{{ games[key].name }}</button>
        </template>
        <button v-else class="primary" :disabled="busy || !group.remaining" @click="start(group)">{{ group.remaining ? `开始挑战 · 剩 ${group.remaining} 次` : '次数已用完' }}</button>
      </section>
    </template>
  </main>
</template>

<style scoped>
:global(body) { margin: 0; background: var(--tg-theme-secondary-bg-color, #eef5f2); color: var(--tg-theme-text-color, #143f36); font: 16px/1.6 system-ui, sans-serif; }
main { max-width: 420px; margin: auto; padding: max(22px, env(safe-area-inset-top)) 18px 30px; overflow-wrap: anywhere; }
header { display: flex; align-items: center; justify-content: space-between; margin-bottom: 16px; }
h1, h2 { margin: 0; font-size: 24px; line-height: 1.4; }
h2 { font-size: 18px; }
p { margin: 10px 0; }
section { padding: 20px; background: var(--tg-theme-bg-color, white); margin: 12px 0; border-radius: 18px; }
code, .timer { padding: 3px 8px; border-radius: 6px; color: #10684e; background: #d8f4e9; font-weight: 600; }
button { position: relative; border: 0; background: #fff; border-radius: 15px; cursor: pointer; touch-action: manipulation; font: inherit; }
button:focus-visible { outline: 3px solid #2e94fb; }
.primary { background: #12735e; color: white; padding: 11px; width: 100%; margin-top: 6px; }
.primary:disabled { opacity: .55; }
</style>
