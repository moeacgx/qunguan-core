<script setup>
import { computed, onMounted, reactive, ref } from "vue";

const config = ref({ local_fixture: false, fixtures: [], owner_id: 0 });
const me = ref(null);
const chats = ref([]);
const current = ref(null);
const logs = ref([]);
const audits = ref([]);
const error = ref("");
const notice = ref("");
const targetId = ref("");
const minutes = ref(60);
const keywordText = ref("");
const answerText = ref("");

const form = reactive({
  welcome_enabled: false,
  welcome_text: "",
  verify_enabled: false,
  verify_type: "math",
  verify_timeout_sec: 60,
  verify_fail_action: "kick",
  qa_question: "",
  qa_answers: [],
  keyword_enabled: false,
  keywords: [],
  ad_enabled: false,
  nickname_enabled: false,
  bio_enabled: false,
  message_check_enabled: false,
});

const isChannel = computed(() => current.value?.chat?.type === "channel");
const readOnly = computed(() => !!current.value?.read_only || !current.value?.can_manage);

async function api(path, opt = {}) {
  const res = await fetch(path, {
    credentials: "same-origin",
    headers: { "Content-Type": "application/json", ...(opt.headers || {}) },
    ...opt,
  });
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw new Error(data.error || "请求失败");
  }
  return data;
}

async function loadConfig() {
  config.value = await api("/api/auth/config");
  if (!config.value.fixtures) config.value.fixtures = [];
}

async function refreshMe() {
  try {
    me.value = await api("/api/me");
    await refreshChats();
  } catch {
    me.value = null;
  }
}

async function refreshChats() {
  const data = await api("/api/chats");
  chats.value = data.chats || [];
  if (current.value) {
    const still = chats.value.find((c) => c.chat.id === current.value.chat.id);
    if (still) await openChat(still.chat.id);
    else current.value = null;
  }
}

async function loginFixture(id) {
  error.value = "";
  try {
    await api("/api/auth/local-fixture", { method: "POST", body: JSON.stringify({ id }) });
    await refreshMe();
  } catch (e) {
    error.value = e.message;
  }
}

async function logout() {
  await api("/api/auth/logout", { method: "POST", body: "{}" });
  me.value = null;
  chats.value = [];
  current.value = null;
}

function fillForm(s) {
  form.welcome_enabled = !!s.welcome_enabled;
  form.welcome_text = s.welcome_text || "";
  form.verify_enabled = !!s.verify_enabled;
  form.verify_type = s.verify_type || "math";
  form.verify_timeout_sec = s.verify_timeout_sec || 60;
  form.verify_fail_action = s.verify_fail_action || "kick";
  form.qa_question = s.qa_question || "";
  form.qa_answers = [...(s.qa_answers || [])];
  form.keyword_enabled = !!s.keyword_enabled;
  form.keywords = [...(s.keywords || [])];
  form.ad_enabled = !!s.ad_enabled;
  form.nickname_enabled = !!s.nickname_enabled;
  form.bio_enabled = !!s.bio_enabled;
  form.message_check_enabled = !!s.message_check_enabled;
  keywordText.value = "";
  answerText.value = "";
}

async function openChat(id) {
  error.value = "";
  notice.value = "";
  const view = await api("/api/chats/" + id);
  current.value = view;
  fillForm(view.settings);
  logs.value = (await api("/api/chats/" + id + "/logs")).logs || [];
  audits.value = (await api("/api/chats/" + id + "/audits")).audits || [];
}

function settingsBody() {
  const body = {
    keyword_enabled: form.keyword_enabled,
    keywords: form.keywords,
    ad_enabled: form.ad_enabled,
  };
  if (!isChannel.value) {
    Object.assign(body, {
      welcome_enabled: form.welcome_enabled,
      welcome_text: form.welcome_text,
      verify_enabled: form.verify_enabled,
      verify_type: form.verify_type,
      verify_timeout_sec: Number(form.verify_timeout_sec),
      verify_fail_action: form.verify_fail_action,
      qa_question: form.qa_question,
      qa_answers: form.qa_answers,
      nickname_enabled: form.nickname_enabled,
      bio_enabled: form.bio_enabled,
      message_check_enabled: form.message_check_enabled,
    });
  }
  return body;
}

async function save() {
  error.value = "";
  notice.value = "";
  try {
    await api("/api/chats/" + current.value.chat.id + "/settings", {
      method: "PUT",
      body: JSON.stringify(settingsBody()),
    });
    notice.value = "已保存";
    await openChat(current.value.chat.id);
  } catch (e) {
    error.value = e.message;
  }
}

function addWord(list, text) {
  const v = text.trim();
  if (!v || list.includes(v)) return list;
  return [...list, v];
}

async function act(path, body) {
  error.value = "";
  notice.value = "";
  try {
    await api("/api/chats/" + current.value.chat.id + path, {
      method: "POST",
      body: JSON.stringify(body || {}),
    });
    notice.value = "已执行";
    await openChat(current.value.chat.id);
  } catch (e) {
    error.value = e.message;
  }
}

function typeLabel(t) {
  if (t === "channel") return "频道";
  if (t === "supergroup") return "超级群";
  if (t === "group") return "群组";
  return t;
}

onMounted(async () => {
  await loadConfig();
  await refreshMe();
});
</script>

<template>
  <div class="app">
    <aside>
      <div class="brand">
        <span>群管</span>
        <small>本地管理台</small>
      </div>
      <template v-if="me">
        <p class="who">{{ me.first_name }} <code>{{ me.id }}</code></p>
        <p v-if="me.owner" class="tag">所有者可见全部，操作仍要 Telegram 权限</p>
        <button class="ghost" @click="logout">退出</button>
        <ul>
          <li v-for="c in chats" :key="c.chat.id">
            <button :class="{ on: current && current.chat.id === c.chat.id }" @click="openChat(c.chat.id)">
              <b>{{ c.chat.title || "未命名" }}</b>
              <span>{{ typeLabel(c.chat.type) }} {{ c.read_only ? "只读" : "" }}</span>
            </button>
          </li>
        </ul>
        <p v-if="chats.length === 0" class="empty">没有可显示的聊天。</p>
      </template>
      <template v-else>
        <p class="lead">登录只接受 Telegram 签名。不能自己填一个用户 ID 就进去。</p>
        <div v-if="config.local_fixture" class="fixtures">
          <p>下面这些是本机模拟器签名的夹具，生产构建不会出现。</p>
          <button v-for="f in config.fixtures" :key="f.id" @click="loginFixture(f.id)">{{ f.label }}</button>
        </div>
        <p v-else>请从 Telegram 登录组件带回签名后再提交。</p>
      </template>
    </aside>
    <main>
      <p v-if="error" class="error">{{ error }}</p>
      <p v-if="notice" class="notice">{{ notice }}</p>
      <section v-if="!me" class="hero">
        <h1>把机器人加进群或频道后，在这里看同一份设置。</h1>
        <p>私聊里的按钮和这个页面读写的是同一份数据。频道页面不会出现入群验证、禁言或开关群。</p>
      </section>
      <section v-else-if="!current" class="hero">
        <h1>选择左侧的聊天。</h1>
        <p>列表来自实时成员校验。权限被取消后，这里会消失或变成拒绝。</p>
      </section>
      <section v-else class="sheet">
        <header>
          <div>
            <h1>{{ current.chat.title }}</h1>
            <p>ID {{ current.chat.id }} · {{ typeLabel(current.chat.type) }} · {{ current.role }}</p>
          </div>
          <div class="flags">
            <span>机器人限制成员 {{ current.bot_can_restrict ? "有" : "无" }}</span>
            <span>机器人删除消息 {{ current.bot_can_delete ? "有" : "无" }}</span>
          </div>
        </header>

        <form @submit.prevent="save">
          <fieldset>
            <legend>关键词与广告</legend>
            <label><input type="checkbox" v-model="form.keyword_enabled" :disabled="readOnly" /> 关键词检查</label>
            <label><input type="checkbox" v-model="form.ad_enabled" :disabled="readOnly" /> 广告识别</label>
            <p class="hint">词表会交给模型接口，本地不直接按词处罚。接口超时或失败时不处罚。</p>
            <div class="pills">
              <span v-for="(w, i) in form.keywords" :key="w">{{ w }} <button type="button" :disabled="readOnly" @click="form.keywords.splice(i, 1)">×</button></span>
            </div>
            <div class="row" v-if="!readOnly">
              <input v-model="keywordText" placeholder="添加一个关键词" />
              <button type="button" @click="form.keywords = addWord(form.keywords, keywordText); keywordText = ''">添加</button>
            </div>
          </fieldset>

          <fieldset v-if="!isChannel">
            <legend>入群与欢迎</legend>
            <label><input type="checkbox" v-model="form.welcome_enabled" :disabled="readOnly" /> 欢迎语</label>
            <textarea v-model="form.welcome_text" :disabled="readOnly" rows="3"></textarea>
            <label><input type="checkbox" v-model="form.verify_enabled" :disabled="readOnly" /> 入群验证</label>
            <div class="row">
              <select v-model="form.verify_type" :disabled="readOnly">
                <option value="image">图片</option>
                <option value="grid">网格</option>
                <option value="math">算术</option>
                <option value="qa">问答</option>
              </select>
              <input type="number" min="1" max="900" v-model.number="form.verify_timeout_sec" :disabled="readOnly" />
              <select v-model="form.verify_fail_action" :disabled="readOnly">
                <option value="kick">失败踢出</option>
                <option value="restrict">失败保持限制</option>
              </select>
            </div>
            <input v-model="form.qa_question" :disabled="readOnly" placeholder="自定义问题" />
            <div class="pills">
              <span v-for="(w, i) in form.qa_answers" :key="w">{{ w }} <button type="button" :disabled="readOnly" @click="form.qa_answers.splice(i, 1)">×</button></span>
            </div>
            <div class="row" v-if="!readOnly">
              <input v-model="answerText" placeholder="可接受的答案" />
              <button type="button" @click="form.qa_answers = addWord(form.qa_answers, answerText); answerText = ''">添加</button>
            </div>
            <p class="hint">问答没配对时不会拦人。模型不可用、简介拿不到，也不会当成违规。</p>
          </fieldset>

          <fieldset v-if="!isChannel">
            <legend>发言与资料</legend>
            <label><input type="checkbox" v-model="form.nickname_enabled" :disabled="readOnly" /> 昵称</label>
            <label><input type="checkbox" v-model="form.bio_enabled" :disabled="readOnly" /> 简介（拿不到就跳过）</label>
            <label><input type="checkbox" v-model="form.message_check_enabled" :disabled="readOnly" /> 发言检查</label>
          </fieldset>

          <p v-if="isChannel" class="hint">频道只保留关键词和广告识别。入群验证、欢迎、禁言、踢人、开关群都不在这里。</p>
          <button v-if="!readOnly" type="submit">保存设置</button>
          <p v-else class="hint">当前是只读。所有者可以查看，但不能代替管理员改设置。</p>
        </form>

        <div v-if="!isChannel && !readOnly" class="ops">
          <h2>成员与群状态</h2>
          <div class="row">
            <input v-model="targetId" placeholder="目标用户 ID" />
            <input type="number" v-model.number="minutes" min="1" />
            <button type="button" @click="act('/mute', { target_id: Number(targetId), minutes })">禁言</button>
            <button type="button" @click="act('/unmute', { target_id: Number(targetId) })">解除</button>
            <button type="button" @click="act('/kick', { target_id: Number(targetId) })">踢出</button>
          </div>
          <div class="row">
            <button type="button" @click="act('/close')">关闭群发言</button>
            <button type="button" @click="act('/open')">恢复关闭前权限</button>
          </div>
          <p class="hint">群状态：{{ current.settings.group_closed ? "关闭" : "开启" }}</p>
        </div>

        <div class="split">
          <div>
            <h2>加入与权限记录</h2>
            <ol>
              <li v-for="a in audits" :key="a.id"><code>{{ a.kind }}</code> {{ a.detail }}</li>
            </ol>
          </div>
          <div>
            <h2>判断记录</h2>
            <ol>
              <li v-for="a in logs" :key="a.id"><code>{{ a.kind }}</code> {{ a.outcome }} <span>{{ a.detail }}</span></li>
            </ol>
          </div>
        </div>
      </section>
    </main>
  </div>
</template>

<style>
:root {
  color-scheme: light;
  --ink: #1c2430;
  --paper: #f3efe6;
  --card: #fffdf8;
  --line: #d9d1c3;
  --green: #0f6e56;
  --red: #8d2f2f;
}
* { box-sizing: border-box; }
body { margin: 0; font-family: "Segoe UI", "Microsoft YaHei", sans-serif; color: var(--ink); background: var(--paper); }
button, input, select, textarea { font: inherit; color: inherit; }
.app { display: grid; grid-template-columns: 280px 1fr; min-height: 100vh; }
aside { background: var(--ink); color: #f3efe6; padding: 24px 18px; }
.brand { display: flex; flex-direction: column; gap: 4px; margin-bottom: 22px; }
.brand span { font-size: 28px; letter-spacing: 0.08em; }
.brand small, .who, .tag, .empty, .lead { color: #d5ccbe; }
code { font-family: "Cascadia Mono", ui-monospace, monospace; font-size: 12px; }
aside button, main button { border: 1px solid #d9d1c3; background: var(--card); padding: 8px 12px; cursor: pointer; }
aside button { width: 100%; text-align: left; margin: 6px 0; background: transparent; color: #f3efe6; border-color: #3c4656; }
aside button.on { border-color: #d7b15e; }
.ghost { width: auto; }
ul { list-style: none; padding: 0; }
ul button b, ul button span { display: block; }
ul button span { color: #b7ad9f; font-size: 12px; }
main { padding: 28px; }
.hero h1, .sheet h1 { font-weight: 600; letter-spacing: -0.03em; margin: 0 0 8px; }
.sheet { background: var(--card); border: 1px solid var(--line); padding: 22px; }
header { display: flex; justify-content: space-between; gap: 16px; margin-bottom: 18px; }
.flags { display: flex; flex-direction: column; gap: 6px; font-size: 13px; }
fieldset { border: 1px solid var(--line); margin: 0 0 16px; padding: 12px; }
legend { padding: 0 6px; }
label { display: inline-flex; gap: 6px; margin: 6px 12px 6px 0; }
textarea, input, select { border: 1px solid var(--line); background: #fff; padding: 8px; }
textarea, input[type="text"], input[placeholder] { width: 100%; }
.row { display: flex; gap: 8px; margin: 8px 0; flex-wrap: wrap; }
.pills { display: flex; gap: 6px; flex-wrap: wrap; }
.pills span { background: #efe7d8; padding: 4px 8px; }
.hint { color: #5c6570; font-size: 13px; }
.error { background: #f8e6e6; color: var(--red); padding: 8px 12px; }
.notice { background: #e5f3ee; color: var(--green); padding: 8px 12px; }
.split { display: grid; grid-template-columns: 1fr 1fr; gap: 16px; }
ol { padding-left: 18px; }
h2 { font-size: 16px; }
@media (max-width: 860px) {
  .app, .split, header { display: block; }
}
</style>
