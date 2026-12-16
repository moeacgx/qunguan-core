import assert from "node:assert/strict";
import { readFile } from "node:fs/promises";
import { test } from "node:test";
import { setImmediate } from "node:timers/promises";
import { compileScript, parse } from "@vue/compiler-sfc";
import { createRenderer } from "vue";

const filename = "WorkspaceDefaults.vue";
const source = await readFile(new URL(filename, import.meta.url), "utf8");
const { descriptor } = parse(source, { filename });
const script = compileScript(descriptor, { id: filename }).content
  .replace('"vue"', JSON.stringify(import.meta.resolve("vue")))
  .replace('"./WorkspaceIcon.vue"', '"data:text/javascript,export default {}"')
  .replace('"./CheckRules.vue"', '"data:text/javascript,export default {}"')
  .replace('"./ModulePenalties.vue"', '"data:text/javascript,export default {}"')
  .replace('"./JoinRequestScreening.vue"', '"data:text/javascript,export default {}"')
  .replace('"./penalty-baseline.js"', JSON.stringify(new URL("./penalty-baseline.js", import.meta.url)))
  .replace('"./rule-baseline.js"', JSON.stringify(new URL("./rule-baseline.js", import.meta.url)));
const { default: WorkspaceDefaults } = await import(`data:text/javascript,${encodeURIComponent(script)}`);

const original = { id: "rule-1", kind: "keyword", pattern: "原始规则", scope: "message", mode: "direct", action: "mute" };
const latest = { ...original, pattern: "其他会话的规则" };
const fixture = (rule = original) => ({
  welcome_enabled: true, welcome_text: "欢迎", verify_type: "math", verify_timeout_sec: 30,
  moderation_rules: [rule],
});
const conflict = (status = 409, code = "rules_conflict") => Object.assign(new Error("规则版本已失效"), { status, code });

async function mountDefaults(...responses) {
  const calls = [];
  const api = async (path, options) => {
    assert.equal(path, "/api/owner/global-defaults");
    calls.push(options ? { method: options.method, body: JSON.parse(options.body) } : { method: "GET" });
    assert.ok(responses.length, "收到意外的 API 请求");
    const response = responses.shift();
    if (response instanceof Error) throw response;
    return response;
  };
  let state;
  const renderer = createRenderer({ createComment: () => ({}), insert() {} });
  renderer.createApp({
    ...WorkspaceDefaults,
    setup(props, context) {
      state = WorkspaceDefaults.setup(props, context);
      return () => null;
    },
  }, { api }).mount({});
  await setImmediate();
  assert.ok(state.baseline.value);
  state.defaults.moderation_rules[0].pattern = "未保存的规则";
  return { state, calls };
}

test("409 立即锁住保存；重读失败时保留旧草稿，重试读取成功也不自动解锁", async () => {
  let failRead;
  const failedRead = new Promise((_, reject) => { failRead = reject; });
  const { state, calls } = await mountDefaults(fixture(), conflict(), failedRead, fixture(latest));
  const saving = state.saveDefaults();
  await setImmediate();
  assert.deepEqual(calls.map(({ method }) => method), ["GET", "PUT", "GET"]);
  assert.equal(state.conflictNeedsReload.value, true);
  await state.saveDefaults();
  failRead(new Error("重读网络超时"));
  await saving;

  assert.match(state.feedback.value.text, /重读网络超时/);
  assert.equal(state.defaults.moderation_rules[0].pattern, "未保存的规则");
  assert.deepEqual(state.ruleBaseline.value, [original]);
  state.discardConflictingRuleDraft();
  await state.saveDefaults();
  assert.equal(calls.length, 3);

  state.keyword.value = "未加入的关键词";
  await state.readConflictRules();
  await state.saveDefaults();
  assert.equal(calls.length, 4);
  assert.equal(state.conflictNeedsReload.value, true);
  assert.equal(state.defaults.moderation_rules[0].pattern, "未保存的规则");
  assert.equal(state.keyword.value, "未加入的关键词");
});

for (const [status, code] of [[409, "rules_conflict"], [428, "rules_baseline_required"]]) {
  test(`${status} 重读只更新独立基线，显式放弃规则草稿后才能保存`, async () => {
    const { state, calls } = await mountDefaults(fixture(), conflict(status, code), fixture(latest), { ok: true }, fixture(latest));
    state.defaults.welcome_text = "未保存的欢迎语";
    await state.saveDefaults();

    assert.deepEqual(state.ruleBaseline.value, [latest]);
    assert.equal(state.defaults.moderation_rules[0].pattern, "未保存的规则");
    assert.equal(state.defaults.welcome_text, "未保存的欢迎语");
    assert.equal(state.conflictNeedsReload.value, true);
    await state.saveDefaults();
    assert.equal(calls.length, 3);

    state.discardConflictingRuleDraft();
    assert.equal(state.conflictNeedsReload.value, false);
    assert.deepEqual(state.defaults.moderation_rules, [latest]);
    state.defaults.moderation_rules[0].pattern = "重载后编辑";
    await state.saveDefaults();
    assert.equal(calls[3].body.welcome_text, "未保存的欢迎语");
    assert.deepEqual(calls[3].body.expected_moderation_rules, [latest]);
    assert.equal(calls[3].body.moderation_rules[0].pattern, "重载后编辑");
    assert.equal(calls[4].method, "GET");
  });
}

for (const error of [new Error("网络断开"), conflict(409, "other_conflict"), Object.assign(new Error("请求失败（428）"), { status: 428 })]) {
  test(`普通保存错误不触发冲突锁，可用原草稿重试（${error.code || error.message}）`, async () => {
    const { state, calls } = await mountDefaults(fixture(), error, { ok: true }, fixture(latest));
    await state.saveDefaults();
    assert.equal(state.feedback.value.text, error.message);
    assert.equal(state.conflictNeedsReload.value, false);
    assert.equal(calls.length, 2);
    assert.equal(state.defaults.moderation_rules[0].pattern, "未保存的规则");
    await state.saveDefaults();
    assert.deepEqual(calls[2], calls[1]);
    assert.equal(calls[3].method, "GET");
  });
}

test("规则写入确认后重读服务器分配的规则 ID 作为后续基线", async () => {
  const created = { ...original, id: "server-id", pattern: "新规则" };
  const { state, calls } = await mountDefaults(fixture(), { ok: true }, fixture(created), { ok: true }, fixture(created));
  state.defaults.moderation_rules = [{ ...created, id: "" }];
  await state.saveDefaults();
  assert.deepEqual(calls.map(({ method }) => method), ["GET", "PUT", "GET"]);
  assert.deepEqual(state.ruleBaseline.value, [created]);
  state.defaults.moderation_rules[0].pattern = "再次编辑";
  await state.saveDefaults();
  assert.deepEqual(calls[3].body.expected_moderation_rules, [created]);
});

test("只改处罚时 PUT 只带被改的键和读取时的原始项，申请审核整组带三个布尔基线", async () => {
  const base = fixture();
  base.penalties = { keyword: { action: "mute", mute_minutes: 30 } };
  base.join_request_screening = { enabled: false, check_nickname: false, check_bio: false };
  const { state, calls } = await mountDefaults(base, { ok: true }, base);
  state.penalties.keyword.action = "kick";
  state.penalties.message.action = "ban";
  state.joinScreening.enabled = true;
  state.joinScreening.check_nickname = true;
  await state.saveDefaults();
  const body = calls[1].body;
  assert.deepEqual(body.penalties, { keyword: { action: "kick" }, message: { action: "ban" } });
  assert.deepEqual(body.expected_penalties, { keyword: { action: "mute", mute_minutes: 30 }, message: null });
  assert.deepEqual(body.join_request_screening, { enabled: true, check_nickname: true, check_bio: false });
  assert.deepEqual(body.expected_join_request_screening, { enabled: false, check_nickname: false, check_bio: false });
});

test("服务器缺少处罚和申请审核字段时读取不改写旧模板，未改动不提交这两组", async () => {
  const { state, calls } = await mountDefaults(fixture(), { ok: true }, fixture());
  assert.deepEqual(state.penaltyBaseline.value, {});
  assert.equal(state.penalties.message.action, "");
  assert.equal(state.joinScreening.enabled, false);
  await state.saveDefaults();
  const body = calls[1].body;
  for (const key of ["penalties", "expected_penalties", "join_request_screening", "expected_join_request_screening"]) {
    assert.ok(!Object.hasOwn(body, key), `${key} 不应被提交`);
  }
});

test("开启 mute 但时长不合法或申请审核没选检查项时，保存被拦下且不发请求", async () => {
  const { state, calls } = await mountDefaults(fixture(), { ok: true });
  state.penalties.ad.action = "mute";
  state.penalties.ad.mute_minutes = 0;
  await state.saveDefaults();
  assert.equal(calls.length, 1);
  assert.match(state.feedback.value.text, /处罚或申请审核/);
  state.penalties.ad.mute_minutes = 10;
  state.joinScreening.enabled = true;
  await state.saveDefaults();
  assert.equal(calls.length, 1);
});

test("处罚冲突 409 锁住保存并保留草稿，放弃改动重新读取后才解锁", async () => {
  const base = fixture();
  base.penalties = { keyword: { action: "mute", mute_minutes: 30 } };
  const stale = Object.assign(new Error("处罚设置已被其他会话修改"), { status: 409, code: "penalties_conflict" });
  const latestPenalties = { ...fixture(), penalties: { keyword: { action: "ban" } } };
  const { state, calls } = await mountDefaults(base, stale, latestPenalties);
  state.penalties.keyword.action = "kick";
  await state.saveDefaults();
  assert.equal(state.staleNeedsReload.value, true);
  assert.match(state.feedback.value.text, /处罚设置/);
  assert.equal(state.penalties.keyword.action, "kick");
  assert.equal(state.conflictNeedsReload.value, false);
  await state.saveDefaults();
  assert.equal(calls.length, 2);

  await state.reloadAfterStale();
  assert.equal(state.staleNeedsReload.value, false);
  assert.equal(calls.length, 3);
  assert.equal(calls[2].method, "GET");
  assert.equal(state.penalties.keyword.action, "ban");
  assert.deepEqual(state.penaltyBaseline.value, { keyword: { action: "ban" } });
});

const policyFailure = (status, code) => Object.assign(new Error("服务器拒绝了保存"), { status, code });

for (const [status, code] of [[409, "penalties_conflict"], [428, "penalties_baseline_required"], [409, "join_request_conflict"], [428, "join_request_baseline_required"]]) {
  test(`规则、处罚、申请审核同次保存收到 ${status} ${code}：整次未写，三处草稿都保留且不自动重发`, async () => {
    const base = fixture();
    base.penalties = { keyword: { action: "mute", mute_minutes: 30 } };
    base.join_request_screening = { enabled: false, check_nickname: false, check_bio: false };
    const { state, calls } = await mountDefaults(base, policyFailure(status, code));
    state.penalties.keyword.action = "kick";
    state.joinScreening.enabled = true;
    state.joinScreening.check_bio = true;
    await state.saveDefaults();

    const sent = calls[1].body;
    assert.ok(sent.moderation_rules && sent.penalties && sent.join_request_screening, "本次应同时提交三类字段");
    assert.equal(state.staleNeedsReload.value, true);
    assert.equal(state.conflictNeedsReload.value, false);
    assert.match(state.feedback.value.text, /本地规则、处罚设置、申请审核，整次都没有写入/);
    assert.equal(state.defaults.moderation_rules[0].pattern, "未保存的规则");
    assert.equal(state.penalties.keyword.action, "kick");
    assert.equal(state.joinScreening.check_bio, true);
    assert.deepEqual(state.penaltyBaseline.value, { keyword: { action: "mute", mute_minutes: 30 } });
    assert.deepEqual(state.ruleBaseline.value, [original]);
    await state.saveDefaults();
    assert.deepEqual(calls.map(({ method }) => method), ["GET", "PUT"]);
  });
}

test("规则冲突与处罚冲突分开处理：规则冲突走规则锁，不触发处罚锁", async () => {
  const base = fixture();
  base.penalties = { keyword: { action: "mute", mute_minutes: 30 } };
  const { state, calls } = await mountDefaults(base, policyFailure(409, "rules_conflict"), fixture(latest));
  state.penalties.keyword.action = "ban";
  await state.saveDefaults();
  assert.equal(state.conflictNeedsReload.value, true);
  assert.equal(state.staleNeedsReload.value, false);
  assert.equal(state.penalties.keyword.action, "ban");
  assert.equal(calls[2].method, "GET");
});

test("bot_missing_invite_users 和普通错误不误锁，草稿保留，同一份草稿可重试", async () => {
  for (const error of [policyFailure(409, "bot_missing_invite_users"), policyFailure(500, "penalties_conflict"), policyFailure(409, undefined), new Error("网络断开")]) {
    const base = fixture();
    base.join_request_screening = { enabled: false, check_nickname: false, check_bio: false };
    const { state, calls } = await mountDefaults(base, error, { ok: true }, base);
    state.penalties.message.action = "kick";
    state.joinScreening.enabled = true;
    state.joinScreening.check_nickname = true;
    await state.saveDefaults();
    assert.equal(state.staleNeedsReload.value, false, `${error.status} ${error.code}`);
    assert.equal(state.conflictNeedsReload.value, false);
    assert.equal(state.penalties.message.action, "kick");
    assert.equal(state.joinScreening.enabled, true);
    if (error.code === "bot_missing_invite_users") assert.match(state.feedback.value.text, /设置未写入，草稿已保留/);
    await state.saveDefaults();
    assert.deepEqual(calls[2], calls[1]);
    assert.equal(calls[3].method, "GET");
  }
});
