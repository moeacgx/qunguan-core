<script setup>
import { onBeforeUnmount, ref } from "vue";

const props = defineProps({
  chatId: { type: [String, Number], required: true },
  title: { type: String, required: true },
  request: { type: Function, required: true },
  allowed: Boolean,
});
const emit = defineEmits(["back"]);
const page = ref(null);
const selected = ref(null);
const busy = ref(false);
const notice = ref("");
const error = ref("");
const controller = new AbortController();
const base = "/api/chats/" + props.chatId + "/deleted-members/";

async function submit(action, payload) {
  return props.request(base + action, {
    method: "POST",
    signal: controller.signal,
    body: JSON.stringify(payload),
  });
}

async function scan(offset = 0) {
  if (busy.value || !props.allowed) return;
  busy.value = true;
  error.value = notice.value = "";
  page.value = selected.value = null;
  try {
    const result = await submit("scan", { offset });
    if (!Array.isArray(result.ids) || (result.ids.length && !result.review)) {
      throw new Error("未能取得有效名单，请重新筛查。");
    }
    page.value = result;
  } catch (err) {
    error.value = err.message;
  } finally {
    busy.value = false;
  }
}

async function remove() {
  if (!props.allowed || busy.value || !page.value?.ids.includes(selected.value)) return;
  const target = selected.value;
  busy.value = true;
  try {
    const result = await submit("remove", { target, review: page.value.review });
    if (!result.removed) throw new Error("移出结果待核对，请重新筛查。");
    notice.value = "已移出成员 " + target + "。请重新筛查更新后的名单。";
  } catch (err) {
    error.value = err.message;
  } finally {
    selected.value = page.value = null;
    busy.value = false;
  }
}

onBeforeUnmount(() => controller.abort());
</script>

<template>
  <section class="sheet cleanup" :aria-busy="busy">
    <div class="row">
      <button type="button" class="btn-secondary" :disabled="busy" @click="emit('back')">‹ 返回群设置</button>
      <span class="hint">成员管理</span>
    </div>
    <strong>{{ title }}</strong>
    <p v-if="!allowed" class="error">需要本群管理权限，你和机器人都需要限制成员的权限。</p>
    <template v-else>
      <p class="hint">只列出 Telegram 标记为已注销的普通成员。群主、管理员、机器人和状态不明的账号会跳过。</p>
      <p v-if="error" role="alert" class="error">{{ error }}</p>
      <p v-if="notice" role="status">{{ notice }}</p>
      <section v-if="selected" class="review">
        <h2>确认移出成员 {{ selected }}？</h2>
        <p>执行前会重新核对账号注销状态、群内身份和管理权限。移出后允许重新加入。</p>
        <div class="row">
          <button type="button" class="btn-secondary" :disabled="busy" @click="selected = null">取消</button>
          <button type="button" class="btn-primary remove" :disabled="busy" @click="remove">{{ busy ? '正在复核…' : '确认移出 1 人' }}</button>
        </div>
      </section>
      <template v-else>
        <div v-if="page" aria-live="polite">
          <h2>本页检查 {{ page.scanned }} 人 · 已注销 {{ page.ids.length }} 人</h2>
          <p v-if="page.unknown" class="hint">{{ page.unknown }} 人状态不明，已跳过。</p>
          <p v-if="!page.ids.length">本页没有可清理的账号。</p>
          <ul v-else>
            <li v-for="id in page.ids" :key="id">
              <span>已注销 · {{ id }}</span>
              <button type="button" class="btn-secondary" @click="selected = id">复核</button>
            </li>
          </ul>
          <p class="hint">{{ page.next ? '还有可见成员待检查。' : '本次已查到可见名单末尾。' }}{{ page.ids.length ? ' 名单有效期为 5 分钟。' : '' }}</p>
        </div>
        <div class="row">
          <button type="button" :class="page?.next ? 'btn-secondary' : 'btn-primary'" :disabled="busy" @click="scan()">{{ busy ? '正在筛查…' : page || notice || error ? '重新筛查' : '开始筛查' }}</button>
          <button v-if="page?.next" type="button" class="btn-primary" @click="scan(page.next)">检查下一页</button>
        </div>
      </template>
    </template>
  </section>
</template>

<style scoped>
.cleanup { display: grid; gap: 1rem; }
.cleanup :is(h1,h2,p,ul) { margin: 0; }
.cleanup h2 { font-size: 1rem; overflow-wrap: anywhere; }
.cleanup ul { list-style: none; padding: 0; }
.cleanup li, .cleanup .row { display: flex; align-items: center; justify-content: space-between; gap: .75rem; flex-wrap: wrap; }
.cleanup li { padding: .75rem 0; border-bottom: 1px solid var(--border, #dce1e7); }
.cleanup .review { display: grid; gap: .9rem; }
.cleanup .remove { background: #b3262e; color: #fff; border-color: #b3262e; }
</style>
