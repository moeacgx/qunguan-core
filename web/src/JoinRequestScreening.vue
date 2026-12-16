<script setup>
import { computed } from "vue";

defineEmits(["refresh"]);
const props = defineProps({
  reviews: { type: Array, default: () => [] },
  draft: { type: Object, required: true },
  error: { type: String, default: "" },
  disabled: Boolean,
  // 以下来自群详情；null 表示没有具体群可核对（如新群默认模板），不显示权限提示。
  chatType: { type: String, default: "" },
  botCanInvite: { type: Boolean, default: null },
});

// 缺字段不当作授权：只有明确为 false 才提示不足，明确为 true 才视为具备。
const typeUnsupported = computed(() => props.chatType !== "" && props.chatType !== "supergroup");
const missingInvite = computed(() => props.botCanInvite === false);
const unknownInvite = computed(() => props.chatType !== "" && props.botCanInvite === null);
const blocked = computed(() => typeUnsupported.value || missingInvite.value);
</script>

<template>
  <div class="jr-box">
    <p class="jr-note">申请审核独立于入群验证：只处理需要管理员批准的入群申请，不影响已经入群的成员。</p>
    <label class="jr-toggle">
      <span><strong>启用申请审核</strong><small>沿用本群昵称和简介规则，未命中时由 JEV 复核。</small></span>
      <input v-model="draft.enabled" type="checkbox" :disabled="disabled" />
    </label>
    <fieldset class="jr-checks" :disabled="disabled || !draft.enabled">
      <legend>检查内容</legend>
      <label class="jr-check"><input v-model="draft.check_nickname" type="checkbox" /><span>昵称</span></label>
      <label class="jr-check"><input v-model="draft.check_bio" type="checkbox" /><span>简介（可选，读取不到则跳过）</span></label>
    </fieldset>
    <ul class="jr-rules">
      <li>判定违规：拒绝本次申请，申请人之后仍可再次申请。</li>
      <li>其他情况（含 JEV 超时、失败、无法判断）：不处理，留待管理员人工审批。</li>
    </ul>
    <p v-if="error" class="jr-error" role="alert">{{ error }}</p>
    <p v-if="typeUnsupported" class="jr-warn" role="status">申请审核只适用于超级群，当前群类型暂不支持。</p>
    <p v-else-if="missingInvite" class="jr-warn" role="status">机器人缺少“邀请用户”管理员权限，无法处理入群申请。请在 Telegram 中授予后刷新。</p>
    <p v-else-if="unknownInvite" class="jr-muted">暂未获取到机器人的邀请权限，保存后以服务器执行时的检查为准。</p>
    <p v-if="draft.enabled && blocked" class="jr-muted">满足群类型和权限要求后才能开启。</p>
    <section v-if="chatType === 'supergroup'" class="jr-history">
      <div class="jr-toggle">
        <strong>近期申请记录</strong>
        <button class="btn-secondary" type="button" @click="$emit('refresh')">刷新记录</button>
      </div>
      <p v-if="!reviews.length" class="jr-muted">暂无近期申请记录</p>
      <article v-for="review in reviews" :key="review.id">
        <strong>申请人 {{ review.user_id }}</strong> · {{ new Date(review.at).toLocaleString('zh-CN') }}
        <p>{{ review.detail }}</p>
      </article>
    </section>
  </div>
</template>

<style scoped>
.jr-history { max-height: 360px; overflow-y: auto; }
.jr-history article { padding: 10px 0; font-size: 13px; border-bottom: 1px solid #d6e2e9; }
.jr-history article p { margin: 6px 0 0; white-space: pre-line; overflow-wrap: anywhere; line-height: 1.6; }
.jr-box { display: grid; gap: 10px; }
.jr-note, .jr-muted { margin: 0; font-size: 13px; color: #4b6076; }
.jr-toggle { display: flex; justify-content: space-between; align-items: center; gap: 10px; min-height: 50px; border-bottom: 1px solid #d6e2e9; cursor: pointer; }
.jr-toggle strong, .jr-toggle small { display: block; }
.jr-toggle small { color: #4b6076; font-size: 12px; }
.jr-toggle input, .jr-check input { width: 21px; height: 21px; margin: 0; accent-color: #075d71; }
.jr-checks { display: grid; gap: 4px; margin: 0; padding: 0; border: 0; }
.jr-checks legend { padding: 0; margin-bottom: 4px; font-size: 14px; font-weight: 680; }
.jr-check { display: flex; align-items: center; gap: 10px; min-height: 44px; }
.jr-rules { margin: 0; padding-left: 18px; font-size: 13px; color: #4b6076; }
.jr-error { margin: 0; color: #9d332d; font-size: 13px; }
.jr-warn { margin: 0; padding: 8px 10px; border: 1px solid #e6c98a; border-radius: 7px; background: #fff7e3; color: #6b4a00; font-size: 13px; }
</style>
