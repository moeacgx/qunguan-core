import assert from "node:assert/strict";
import { test } from "node:test";
import { copyPenalties, penaltyDraft, penaltyPatch, penaltyErrors, joinPatch, joinError } from "./penalty-baseline.js";

const saved = { keyword: { action: "mute", mute_minutes: 30 }, ad: { action: "kick" } };

test("缺键表示未配置，草稿只做界面初始化且不产生补丁", () => {
  assert.deepEqual(copyPenalties({}), {});
  assert.deepEqual(copyPenalties(undefined), {});
  assert.deepEqual(copyPenalties({ other: { action: "ban" } }), {});
  const draft = penaltyDraft({});
  assert.equal(draft.message.action, "");
  assert.equal(draft.message.mute_minutes, 60);
  assert.deepEqual(penaltyPatch(draft, {}), {});
  assert.deepEqual(penaltyPatch(penaltyDraft(saved), saved), {});
});

test("只提交改过的处罚项，原来缺键的期望值为 null", () => {
  const draft = penaltyDraft(saved);
  draft.nickname.action = "mute";
  assert.deepEqual(penaltyPatch(draft, saved), { penalties: { nickname: { action: "mute", mute_minutes: 60 } }, expected_penalties: { nickname: null } });
  draft.nickname.action = "ban";
  assert.deepEqual(penaltyPatch(draft, saved).penalties, { nickname: { action: "ban" } });
});

test("mute 改为 kick 时省略时长，期望值是读取时的原始项", () => {
  const draft = penaltyDraft(saved);
  draft.keyword.action = "kick";
  assert.deepEqual(penaltyPatch(draft, saved), { penalties: { keyword: { action: "kick" } }, expected_penalties: { keyword: { action: "mute", mute_minutes: 30 } } });
  draft.keyword.action = "mute";
  draft.keyword.mute_minutes = 45;
  assert.deepEqual(penaltyPatch(draft, saved).penalties.keyword, { action: "mute", mute_minutes: 45 });
});

test("不同处罚键互不牵连，读取到的基线不被修改", () => {
  const draft = penaltyDraft(saved);
  draft.ad.action = "ban";
  draft.message.action = "kick";
  const patch = penaltyPatch(draft, saved);
  assert.deepEqual(Object.keys(patch.penalties).sort(), ["ad", "message"]);
  assert.deepEqual(patch.expected_penalties, { ad: { action: "kick" }, message: null });
  assert.deepEqual(saved.ad, { action: "kick" });
});

test("mute 时长必须是 0 到 40000 的整数，0 表示永久，未改动的旧项不拦截保存", () => {
  const draft = penaltyDraft({});
  draft.bio.action = "mute";
  for (const bad of [40001, -1, 1.5, NaN]) {
    draft.bio.mute_minutes = bad;
    assert.ok(penaltyErrors(draft, {}).bio, `时长 ${bad} 应被拒绝`);
  }
  for (const good of [0, 1, 40000]) {
    draft.bio.mute_minutes = good;
    assert.deepEqual(penaltyErrors(draft, {}), {});
  }
  const legacy = { ad: { action: "delete" } };
  assert.deepEqual(penaltyErrors(penaltyDraft(legacy), legacy), {});
  assert.deepEqual(penaltyPatch(penaltyDraft(legacy), legacy), {});
});

test("申请审核未改动不提交，改动时整组提交并带读取时的三个布尔值", () => {
  assert.deepEqual(joinPatch({}, undefined), {});
  const base = { enabled: false, check_nickname: false, check_bio: false };
  assert.deepEqual(joinPatch({ ...base }, base), {});
  assert.deepEqual(joinPatch({ enabled: true, check_nickname: true, check_bio: false }, base), {
    join_request_screening: { enabled: true, check_nickname: true, check_bio: false },
    expected_join_request_screening: base,
  });
});

test("开启申请审核至少选昵称或简介其中一项", () => {
  const base = { enabled: false, check_nickname: false, check_bio: false };
  assert.match(joinError({ enabled: true, check_nickname: false, check_bio: false }, base), /至少/);
  assert.equal(joinError({ enabled: true, check_nickname: false, check_bio: true }, base), "");
  assert.equal(joinError({ ...base }, base), "");
});

import { saveFailure } from "./penalty-baseline.js";

const failure = (status, code, message = "服务器拒绝了保存。") => Object.assign(new Error(message), { status, code });

for (const [status, code, scope] of [
  [409, "rules_conflict", "rules"], [428, "rules_baseline_required", "rules"],
  [409, "penalties_conflict", "penalties"], [428, "penalties_baseline_required", "penalties"],
  [409, "join_request_conflict", "join"], [428, "join_request_baseline_required", "join"],
]) {
  test(`${status} ${code} 归为 ${scope} 过期基线，锁住保存并保留草稿`, () => {
    const result = saveFailure(failure(status, code), { [scope]: true });
    assert.equal(result.kind, "stale");
    assert.equal(result.scope, scope);
    assert.match(result.message, /草稿已保留，不会自动重发/);
  });
}

test("code 和状态必须同时匹配，其余 409/428/500 都是普通错误", () => {
  for (const error of [failure(409, undefined), failure(428, undefined), failure(409, "other_conflict"), failure(500, "penalties_conflict"), failure(409, "penalties_baseline_required"), new Error("网络断开")]) {
    const result = saveFailure(error, { rules: true, penalties: true, join: true });
    assert.equal(result.kind, "other", `${error.status} ${error.code}`);
    assert.equal(result.message, error.message);
  }
});

test("bot_missing_invite_users 是权限不足，不是过期基线，不锁保存", () => {
  const result = saveFailure(failure(409, "bot_missing_invite_users", "机器人没有「邀请用户」权限。"), { join: true });
  assert.equal(result.kind, "permission");
  assert.equal(result.scope, "join");
  assert.match(result.message, /邀请用户/);
  assert.match(result.message, /设置未写入，草稿已保留/);
});

test("同次提交多个字段时说明整次都没有写入，只提交一个字段时不加这句", () => {
  const multi = saveFailure(failure(409, "penalties_conflict"), { rules: true, penalties: true, join: true });
  assert.match(multi.message, /本地规则、处罚设置、申请审核，整次都没有写入/);
  const single = saveFailure(failure(409, "penalties_conflict"), { penalties: true });
  assert.doesNotMatch(single.message, /整次都没有写入/);
});
