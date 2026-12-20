<script setup>
import { computed, onMounted, onUnmounted, ref } from "vue";
import { advance, countdown, createRound, fps, games, practiceSteps } from "./arcade.js";
import { createArcadeScenes } from "./arcade-scenes.js";

const props = defineProps({
  kind: { type: String, required: true },
  challenge: Object,
  request: Function,
});
const emit = defineEmits(["result", "playing"]);
const canvas = ref(null);
const arena = ref(null);
const game = computed(() => games[props.kind]);
const goal = computed(() => props.challenge?.goal || 5);
const mistakes = computed(() => props.challenge?.mistakes || 3);
const active = ref(false);
const score = ref(0);
const lives = ref(3);
const feedback = ref("");
const banner = ref("");
const sound = ref(false);
let round, draw, animation, startAt, audio, expires, pointer, feedbackUntil;
let waiting = false;
let lastPaint = -Infinity;
let disposed = false;

function tone(hz) {
  if (!audio || !sound.value) return;
  const node = audio.createOscillator();
  const gain = audio.createGain();
  node.frequency.value = hz;
  gain.gain.value = 0.06;
  gain.gain.exponentialRampToValueAtTime(0.001, audio.currentTime + 0.14);
  node.connect(gain).connect(audio.destination);
  node.start();
  node.stop(audio.currentTime + 0.15);
}

function toggleSound() {
  if (!window.AudioContext) return;
  audio ??= new AudioContext();
  audio.resume();
  sound.value = !sound.value;
  tone(480);
}

function start() {
  if (active.value) return;
  const steps = props.challenge?.steps || practiceSteps(props.kind);
  round = createRound(props.kind, steps, goal.value, mistakes.value, props.challenge?.total_steps || steps.length);
  startAt = performance.now() + countdown;
  expires = performance.now() + (props.challenge?.seconds || 60) * 1000;
  waiting = false;
  pointer = null;
  score.value = 0;
  lives.value = round.lives;
  banner.value = "准备";
  feedback.value = "";
  active.value = true;
  emit("playing", true);
  arena.value.scrollIntoView({ block: "nearest" });
}

function takeMoves() {
  return { frame: round.frame, moves: round.moves.splice(0) };
}

// 每批目标完成后提交操作帧，服务端只返回下一小批目标。
async function getNextSteps() {
  try {
    const result = await props.request("checkpoint", props.challenge.id, {
      ...takeMoves(),
      version: props.challenge.version,
    });
    if (disposed || !active.value) return;
    if (
      result.protocol !== props.challenge.protocol ||
      result.version !== props.challenge.version ||
      result.total_steps !== round.totalSteps ||
      result.revealed !== round.steps.length + result.steps?.length ||
      !Array.isArray(result.steps) ||
      result.steps.length < 1 ||
      result.steps.length > 2
    ) throw new Error("游戏进度未能同步，请重新挑战。");
    round.steps.push(...result.steps);
    if (waiting) {
      // 仅在网络延迟耗尽已知目标时暂停模拟，实际验证截止时间照常生效。
      startAt = performance.now() - round.frame * 1000 / fps;
      waiting = false;
      banner.value = "";
    }
  } catch (error) {
    if (!disposed && active.value) finish(false, error.message);
  }
}

async function finish(passed, reason) {
  if (!active.value) return;
  active.value = false;
  pointer = null;
  feedback.value = "";
  if (!props.challenge) {
    banner.value = passed ? "试玩通过" : "本局结束";
    emit("playing", false);
    return;
  }
  banner.value = "正在核对结果…";
  try {
    if (!passed) {
      await props.request("abandon", props.challenge.id).catch(() => {});
      if (!disposed) emit("result", false, reason || "本局未通过。");
      return;
    }
    const result = await props.request("finish", props.challenge.id, {
      ...takeMoves(),
      version: props.challenge.version,
    });
    if (!disposed) emit("result", true, result.result);
  } catch (error) {
    if (!disposed) emit("result", false, error.message);
  }
}

function tick(now) {
  if (disposed) return;
  animation = requestAnimationFrame(tick);
  if (!active.value) {
    if (!round && now - lastPaint >= 1000 / 30 - 1) {
      draw(props.kind, now / 1000);
      lastPaint = now;
    }
    return;
  }
  if (now >= expires) return finish(false, "本局已超时。");
  if (waiting) return;
  const elapsed = now - startAt;
  const targetFrame = Math.floor((elapsed * fps) / 1000);
  if (elapsed >= 0 && targetFrame === round.frame) return;
  banner.value = elapsed < -470 ? "准备" : elapsed < 0 ? "出发！" : "";
  if (now > feedbackUntil) feedback.value = "";
  while (round.frame < targetFrame) {
    const hit = advance(round);
    if (hit === undefined) continue;
    score.value = round.score;
    lives.value = round.lives;
    feedback.value = hit ? "+1" : "失误";
    feedbackUntil = now + 470;
    tone(hit ? 630 : 165);
    if (round.score >= round.goal || !round.lives) return finish(round.score >= round.goal);
    if (round.index === round.steps.length) {
      if (props.challenge && round.index < round.totalSteps) {
        waiting = true;
        banner.value = "正在同步进度…";
        void getNextSteps();
        return;
      }
      return finish(round.score >= round.goal);
    }
  }
  draw(props.kind, now / 1000, round);
}

function input(action) {
  if (!active.value || waiting) return;
  if (props.kind === "orbit" && (performance.now() < startAt || round.inputs.length)) return;
  if (props.kind === "flight") {
    const held = round.inputs.length ? round.inputs.at(-1) === 1 : round.lifting;
    if (held === (action === 1)) return;
  }
  round.inputs.push(action);
}
function press(event) {
  if (!event.isPrimary || event.button !== 0 || !active.value) return;
  event.currentTarget.setPointerCapture(event.pointerId);
  pointer = { x: event.clientX, moved: false };
  if (props.kind !== "race") input(1);
}
function move(event) {
  if (!event.isPrimary || !pointer || props.kind !== "race") return;
  const dx = event.clientX - pointer.x;
  if (Math.abs(dx) > canvas.value.clientWidth * 0.13) {
    input(Math.sign(dx));
    pointer = { x: event.clientX, moved: true };
  }
}
function release(event) {
  if (event?.isPrimary === false) return;
  if (props.kind === "race" && pointer && !pointer.moved && event?.type === "pointerup") {
    const box = canvas.value.getBoundingClientRect();
    input(event.clientX < box.left + box.width / 2 ? -1 : 1);
  }
  if (props.kind === "flight") input(-1);
  pointer = null;
}
function keyboard(event) {
  if (!active.value || event.altKey || event.ctrlKey || event.metaKey) return;
  const key = event.code;
  if (!["KeyA", "KeyD", "ArrowLeft", "ArrowRight", "ArrowUp", "Space"].includes(key)) return;
  event.preventDefault();
  if (event.repeat) return;
  const down = event.type === "keydown";
  if (props.kind === "race" && down) {
    if (key === "KeyA" || key === "ArrowLeft") input(-1);
    if (key === "KeyD" || key === "ArrowRight") input(1);
  } else if (key === "Space" || key === "ArrowUp") {
    if (props.kind === "flight" || (props.kind === "orbit" && down)) input(down ? 1 : -1);
  }
}
onMounted(() => {
  draw = createArcadeScenes(canvas.value);
  window.addEventListener("keydown", keyboard);
  window.addEventListener("keyup", keyboard);
  window.addEventListener("blur", release);
  document.addEventListener("visibilitychange", release);
  if (props.challenge) start();
  animation = requestAnimationFrame(tick);
});
onUnmounted(() => {
  disposed = true;
  cancelAnimationFrame(animation);
  window.removeEventListener("keydown", keyboard);
  window.removeEventListener("keyup", keyboard);
  window.removeEventListener("blur", release);
  document.removeEventListener("visibilitychange", release);
  audio?.close();
});
</script>

<template>
  <div ref="arena" class="arcade">
    <div class="scene">
      <canvas
        ref="canvas"
        width="800"
        height="832"
        :aria-label="game.name"
        @pointerdown="press"
        @pointermove="move"
        @pointerup="release"
        @pointercancel="release"
        @lostpointercapture="release"
      ></canvas>
      <div class="hud">
        <span>{{ active || banner ? `${game.unit} ${score} / ${goal}` : "自动演示" }}</span>
        <button type="button" @click="toggleSound" :aria-pressed="sound">音效{{ sound ? "开" : "关" }}</button>
        <span v-if="active" class="lives" :aria-label="`还可失误 ${lives} 次`">{{
          "♥".repeat(lives) + "♡".repeat(mistakes - lives)
        }}</span>
      </div>
      <strong v-if="banner || feedback" class="banner" role="status">{{ banner || feedback }}</strong>
    </div>
    <div class="deck">
      <div class="title">
        <b>{{ game.name }}</b
        ><span>失误 {{ mistakes }} 次结束</span>
      </div>
      <p>{{ game.rule }}</p>
      <div v-if="active" class="controls">
        <template v-if="kind === 'race'">
          <button type="button" @click="input(-1)">← 左移</button>
          <button type="button" @click="input(1)">右移 →</button>
        </template>
        <button
          v-else-if="kind === 'flight'"
          type="button"
          @pointerdown="press"
          @pointerup="release"
          @pointercancel="release"
          @lostpointercapture="release"
        >
          按住上升 · 松开下降
        </button>
        <button v-else type="button" @click="input(1)">点按锁定</button>
      </div>
      <button v-else-if="!challenge" type="button" @click="start">{{ banner ? "再玩一局" : "开始试玩" }}</button>
    </div>
  </div>
</template>

<style scoped>
.arcade {
  background: #111b2e;
  border-radius: 20px;
  overflow: hidden;
  color: #fff;
  margin: 12px auto;
  max-width: min(420px, max(275px, 100dvh - 215px));
  user-select: none;
  -webkit-user-select: none;
}
.scene {
  position: relative;
  touch-action: none;
}
canvas {
  display: block;
  width: 100%;
  aspect-ratio: 400/416;
}
.hud,
.title,
.controls {
  display: flex;
  align-items: center;
  justify-content: space-between;
  gap: 8px;
}
.hud {
  position: absolute;
  top: 12px;
  left: 10px;
  right: 10px;
  pointer-events: none;
}
.hud span,
.hud button {
  border: 1px solid #ffffff30;
  background: #0b1735a6;
  border-radius: 24px;
  padding: 7px 10px;
  font: 600 13px/1.3 system-ui;
  color: #fff;
}
.hud .lives {
  font-size: 15px;
  color: #ff8193;
  letter-spacing: 3px;
}
.hud button {
  pointer-events: auto;
  cursor: pointer;
}
.banner {
  position: absolute;
  top: 45%;
  left: 50%;
  transform: translate(-50%, -50%);
  text-shadow: 0 2px 8px #081130;
  font-size: 25px;
  white-space: nowrap;
  pointer-events: none;
}
.deck {
  padding: 12px 15px 16px;
}
.title {
  font-size: 18px;
}
.title span {
  font-size: 12px;
  color: #b6c8db;
}
.deck p {
  margin: 5px 0 12px;
  font-size: 14px;
  color: #d0dcea;
}
.deck button {
  flex: 1;
  width: 100%;
  border: 0;
  font: 700 16px/1.4 system-ui;
  padding: 12px 0;
  background: #79efd0;
  color: #092e2a;
  border-radius: 12px;
  touch-action: none;
  cursor: pointer;
}
.deck button:active {
  background: #40d2a9;
}
</style>
