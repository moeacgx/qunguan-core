<script setup>
import { onMounted, ref } from "vue";
import ArcadeGame from "./ArcadeGame.vue";
import { arcadeProtocol, games, validChallenge } from "./arcade.js";
import { restrictionLabels } from "./verification.js";

const props = defineProps({ group: Object });
const emit = defineEmits(["back"]);
const groups = ref(props.group ? [props.group] : []);
const incomplete = ref(false);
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
  incomplete.value = false;
  try {
    const directory = await request("list");
    groups.value = directory.groups;
    incomplete.value = !!directory.incomplete;
    if (!groups.value.length && !incomplete.value) message.value = "当前没有受限的群聊。";
  } catch (error) {
    message.value = error.message;
  } finally {
    busy.value = false;
  }
}

async function start(group, choice) {
  if (busy.value || game.value || !group.id || group.reason || !group.remaining) return;
  busy.value = true;
  current.value = group;
  message.value = "";
  try {
    const data = await request("start", group.id, { protocol: arcadeProtocol, choice });
    if (!validChallenge(data) || data.revealed !== data.steps.length) throw new Error("请重新打开复活小游戏。");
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
  if (props.group) return;
  document.title = "我的受限群聊";
  load();
});
</script>

<template>
  <main class="revival-page">
    <header>
      <h1>{{ game || group ? '小游戏复活' : '我的受限群聊' }}</h1>
      <span v-if="game" class="timer">还可重试 {{ game.remaining }} 次</span>
      <button v-else-if="group && !message" type="button" class="back" :disabled="busy" @click="emit('back')">‹ 返回列表</button>
      <button v-else-if="!group && initData && !current" type="button" class="back" :disabled="busy" @click="load">刷新</button>
    </header>
    <section v-if="!initData">
      <h2>从 Telegram 私聊进入</h2>
      <p>向群管机器人发送 <code>/revive</code>，再点「打开复活小游戏」。</p>
      <p>查看受限的群聊和剩余挑战次数。</p>
    </section>
    <template v-else-if="game">
      <p>{{ current.title }}</p>
      <ArcadeGame :key="game.id" :kind="game.kind" :challenge="game" :request="request" @result="result" />
    </template>
    <section v-else-if="message" aria-live="polite">
      <h2>{{ passed ? '挑战通过' : '复活状态' }}</h2>
      <p>{{ message }}</p>
      <button v-if="group || current" class="primary" @click="group ? emit('back') : load()">返回群组列表</button>
    </section>
    <template v-else>
      <p v-if="busy" role="status">正在核对复活资格…</p>
      <p v-else-if="groups.some(item => item.remaining)">每局限时 60 秒，开始挑战即计次。每次验证失败最多挑战 3 次。</p>
      <p v-if="incomplete" role="status">部分群暂时无法核对，请稍后刷新。</p>
      <section v-for="(item, index) in groups" :key="item.id || index">
        <h2>{{ item.title }} · {{ restrictionLabels[item.kind] }}</h2>
        <p v-if="item.verify_reason">{{ item.kind === 'ban' ? '封禁原因：' : '限制原因：' }}{{ item.verify_reason }}</p>
        <p v-if="item.reason || !item.remaining">{{ item.reason || '挑战次数已用完，请联系群管理员。' }}</p>
        <template v-else>
          <p>{{ item.kind === 'ban' ? '通关后解除本次验证封禁，请通过原群链接重新加入。' : '通关后解除本次验证禁言。' }}</p>
          <template v-if="item.choices?.length">
            <p>自选游戏 · 剩 {{ item.remaining }} 次</p>
            <button v-for="key in item.choices" :key="key" class="primary" :disabled="busy" @click="start(item, key)">{{ games[key].name }}</button>
          </template>
          <button v-else class="primary" :disabled="busy" @click="start(item)">开始挑战 · 剩 {{ item.remaining }} 次</button>
        </template>
      </section>
    </template>
  </main>
</template>

<style scoped>
:global(body:has(.revival-page)) { margin: 0; background: var(--tg-theme-secondary-bg-color, #eef5f2); }
main { box-sizing: border-box; max-width: 456px; margin: auto; padding: max(22px, env(safe-area-inset-top)) 18px 30px; overflow-wrap: anywhere; color: var(--tg-theme-text-color, #143f36); font: 16px/1.6 system-ui, sans-serif; }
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
.back { color: #1267bd; padding: 7px 12px; font-size: 14px; }
</style>
