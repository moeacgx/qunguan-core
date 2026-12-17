<script setup>
import { onMounted, onUnmounted, ref } from "vue";

const groups = ref([]);
const current = ref(null);
const game = ref(null);
const picked = ref([]);
const remaining = ref(0);
const busy = ref(false);
const message = ref("");
const passed = ref(false);
const params = new URLSearchParams(location.hash.slice(1));
const initData = window.Telegram?.WebApp?.initData || params.get("tgWebAppData");
let timer;

async function request(action, id, answer) {
  const response = await fetch("/api/revive", {
    method: "POST",
    headers: { "Content-Type": "application/json" },
    body: JSON.stringify({ action, id, answer, init_data: initData }),
  });
  const data = await response.json();
  if (!response.ok) throw new Error(data.error || "请求失败，请重试。");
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

async function start(group) {
  if (busy.value || game.value) return;
  busy.value = true;
  current.value = group;
  message.value = "";
  picked.value = [];
  try {
    game.value = await request("start", group.id);
    remaining.value = game.value.seconds;
    const ends = Date.now() + remaining.value * 1000;
    timer = setInterval(() => {
      remaining.value = Math.max(0, Math.ceil((ends - Date.now()) / 1000));
      if (!remaining.value) {
        clearInterval(timer);
        game.value = null;
        message.value = "本局超时，请重新挑战。";
      }
    }, 250);
  } catch (error) {
    message.value = error.message;
  } finally {
    busy.value = false;
  }
}

async function pick(index) {
  if (busy.value || !game.value || picked.value.includes(index)) return;
  picked.value.push(index);
  if (picked.value.length !== 4) return;
  clearInterval(timer);
  busy.value = true;
  try {
    const data = await request("finish", game.value.id, picked.value);
    message.value = data.result;
    passed.value = true;
  } catch (error) {
    message.value = error.message;
  } finally {
    game.value = null;
    busy.value = false;
  }
}

onMounted(() => {
  document.title = "验证复活";
  window.Telegram?.WebApp?.ready();
  load();
});
onUnmounted(() => clearInterval(timer));
</script>

<template>
  <main>
    <header>
      <h1>验证复活</h1>
      <span v-if="game" class="timer">{{ remaining }} 秒</span>
    </header>
    <section v-if="!initData">
      <h2>从 Telegram 私聊进入</h2>
      <p>向群管机器人发送 <code>/revive</code>，再点「打开复活小游戏」。</p>
      <p>仅限进群验证失败造成的禁言或封禁。其他处罚请联系群管理员。</p>
    </section>
    <template v-else-if="game">
      <p>{{ current.title }}</p>
      <h2>按图示顺序点亮 4 个水果</h2>
      <img class="hint" :src="game.hint" alt="从左到右依次选择对应的水果" />
      <div class="board">
        <button v-for="(src, i) in game.board" :key="i" :disabled="busy || picked.includes(i)" :aria-label="`位置 ${i + 1}`" @click="pick(i)">
          <img :src="src" alt="" />
          <b v-if="picked.includes(i)">{{ picked.indexOf(i) + 1 }}</b>
        </button>
      </div>
      <p role="status">{{ busy ? '正在复查限制…' : `已选择 ${picked.length} / 4` }}</p>
    </template>
    <section v-else-if="message" aria-live="polite">
      <h2>{{ passed ? '挑战通过' : '复活状态' }}</h2>
      <p>{{ message }}</p>
      <button class="primary" @click="load">返回群组列表</button>
    </section>
    <template v-else>
      <p v-if="busy" role="status">正在核对复活资格…</p>
      <p v-else>每局 60 秒，每次验证失败最多挑战 3 次。</p>
      <section v-for="group in groups" :key="group.id">
        <h2>{{ group.title }}</h2>
        <p>{{ group.kind === 'ban' ? '通关后可以重新申请入群。' : '通关后解除本次验证禁言。' }}</p>
        <button class="primary" :disabled="busy || !group.remaining" @click="start(group)">{{ group.remaining ? `开始挑战 · 剩 ${group.remaining} 次` : '次数已用完' }}</button>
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
.hint { width: 90%; display: block; background: #fff; border-radius: 16px; margin: 12px auto 18px; }
.board { display: grid; grid-template-columns: repeat(3, 1fr); gap: 9px; max-width: 360px; margin: auto; }
.board button { display: grid; place-items: center; aspect-ratio: 1; min-width: 0; padding: 6px; box-shadow: 0 2px 1px #234c3a20; }
.board img { width: 88%; max-width: 88px; }
.board b { position: absolute; right: 4px; top: 4px; background: #12735e; color: white; width: 26px; border-radius: 50%; }
.board button:has(b) { box-shadow: inset 0 0 0 3px #168060; background: #e5f8eb; }
</style>
