export function copyRules(rules) {
  return (rules || []).map(rule => ({ ...rule }));
}

function comparableRules(rules) {
  return rules.map(({ id, kind, pattern, scope, mode, action, disabled }) => [id, kind, pattern, scope, mode, action, !!disabled]);
}

export function rulePatch(draft, baseline) {
  const rules = draft.map(rule => ({ ...rule, action: rule.mode === "review" ? "" : rule.action }));
  if (JSON.stringify(comparableRules(rules)) === JSON.stringify(comparableRules(baseline))) return {};
  return { moderation_rules: rules, expected_moderation_rules: copyRules(baseline) };
}
