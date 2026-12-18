import assert from "node:assert/strict";
import { test } from "node:test";
import { copyRules, rulePatch } from "./rule-baseline.js";

const original = { id: "welcome_filter", kind: "keyword", pattern: "推广", scope: "message", mode: "direct", action: "mute" };

test("未编辑硬规则时不发送规则与基线", () => {
  assert.deepEqual(rulePatch([{ ...original }], [original]), {});
});

test("编辑规则不会改变原始基线，复核规则不携带处罚动作", () => {
  const draft = copyRules([original]);
  draft[0].pattern = "引流";
  draft[0].mode = "review";
  assert.deepEqual(rulePatch(draft, [original]), {
    moderation_rules: [{ ...original, pattern: "引流", mode: "review", action: "" }],
    expected_moderation_rules: [original],
  });
  assert.equal(original.pattern, "推广");
});

test("移除最后一条规则发送显式空数组", () => {
  assert.deepEqual(rulePatch([], [original]), { moderation_rules: [], expected_moderation_rules: [original] });
});
