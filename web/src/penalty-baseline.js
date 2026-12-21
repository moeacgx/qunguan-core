export const PENALTY_KEYS = ["verify_failure", "keyword", "ad", "nickname", "bio", "message"];
export const PENALTY_ACTIONS = ["mute", "kick", "ban"];
export const DEFAULT_MUTE_MINUTES = 60;
export const MAX_MUTE_MINUTES = 40000;

// 服务端按 code 和状态区分三类过期基线：409 表示别处已改，428 表示缺基线；两者都整次未写入。
const STALE_CODES = {
  settings_conflict: { scope: "settings", status: 409 },
  rules_conflict: { scope: "rules", status: 409 },
  rules_baseline_required: { scope: "rules", status: 428 },
  penalties_conflict: { scope: "penalties", status: 409 },
  penalties_baseline_required: { scope: "penalties", status: 428 },
  join_request_conflict: { scope: "join", status: 409 },
  join_request_baseline_required: { scope: "join", status: 428 },
};
const SENT_LABELS = { rules: "本地规则", penalties: "处罚设置", join: "申请审核" };

// kind: stale（过期基线，锁住保存、保留草稿）、permission（权限不足，不锁）、other（普通错误，不锁）。
export function saveFailure(error, sent = {}) {
  const text = String(error?.message || "保存失败").replace(/[。.]$/, "");
  const hit = STALE_CODES[error?.code];
  if (hit && hit.status === error.status) {
    const labels = Object.keys(SENT_LABELS).filter(key => sent[key]).map(key => SENT_LABELS[key]);
    const note = labels.length > 1 ? `（本次同时提交了${labels.join("、")}，整次都没有写入）` : "";
    return { kind: "stale", scope: hit.scope, message: `${text}${note}。草稿已保留，不会自动重发。` };
  }
  if (error?.code === "bot_missing_invite_users") {
    return { kind: "permission", scope: "join", message: `${text}（设置未写入，草稿已保留，授予权限后可直接重试）` };
  }
  return { kind: "other", scope: "", message: String(error?.message || "保存失败") };
}

function rawItem(penalties, key) {
  const item = penalties && typeof penalties === "object" ? penalties[key] : undefined;
  return item && typeof item === "object" ? item : undefined;
}

// 服务器原样返回的处罚项；缺键表示该模块未配置，沿用旧行为。
export function copyPenalties(penalties) {
  const out = {};
  for (const key of PENALTY_KEYS) {
    const item = rawItem(penalties, key);
    if (item) out[key] = { ...item };
  }
  return out;
}

// 表单草稿：action 为空表示未配置；时长仅用于界面初始化，不代表已保存。
export function penaltyDraft(penalties) {
  const draft = {};
  for (const key of PENALTY_KEYS) {
    const item = rawItem(penalties, key);
    draft[key] = {
      action: typeof item?.action === "string" ? item.action : "",
      mute_minutes: Number.isInteger(item?.mute_minutes) ? item.mute_minutes : DEFAULT_MUTE_MINUTES,
    };
  }
  return draft;
}

function normalized(item) {
  if (!item || !item.action) return null;
  return item.action === "mute" ? { action: "mute", mute_minutes: Number(item.mute_minutes) } : { action: item.action };
}

export function changedPenaltyKeys(draft, baseline) {
  return PENALTY_KEYS.filter(key => {
    const next = normalized(draft?.[key]);
    return next !== null && JSON.stringify(next) !== JSON.stringify(normalized(rawItem(baseline, key)));
  });
}

// 只提交改过的处罚项；expected_penalties 带读取时的原始项值，原来缺键传 null。
export function penaltyPatch(draft, baseline) {
  const keys = changedPenaltyKeys(draft, baseline);
  if (!keys.length) return {};
  const penalties = {};
  const expected = {};
  for (const key of keys) {
    penalties[key] = normalized(draft[key]);
    const original = rawItem(baseline, key);
    expected[key] = original ? { ...original } : null;
  }
  return { penalties, expected_penalties: expected };
}

// 只校验改过的项：选 mute 必须有 0..40000 的整数时长，0 表示永久；未改的旧项不拦截保存。
export function penaltyErrors(draft, baseline) {
  const errors = {};
  for (const key of changedPenaltyKeys(draft, baseline)) {
    const item = draft[key];
    if (!PENALTY_ACTIONS.includes(item.action)) errors[key] = "请选择有效的处罚方式。";
    else if (item.action === "mute" && !(Number.isInteger(item.mute_minutes) && item.mute_minutes >= 0 && item.mute_minutes <= MAX_MUTE_MINUTES)) {
      errors[key] = `禁言时长需为 0 到 ${MAX_MUTE_MINUTES} 分钟的整数，0 表示永久。`;
    }
  }
  return errors;
}

export function joinDraft(value) {
  return {
    enabled: value?.enabled === true,
    check_nickname: value?.check_nickname === true,
    check_bio: value?.check_bio === true,
    nickname_direct_only: value?.nickname_direct_only === true,
    bio_direct_only: value?.bio_direct_only === true,
  };
}

// 申请审核整组提交，expected_join_request_screening 带读取时的全部检查项和判断方式。
export function joinPatch(draft, baseline) {
  const next = joinDraft(draft);
  const base = joinDraft(baseline);
  if (JSON.stringify(next) === JSON.stringify(base)) return {};
  return { join_request_screening: next, expected_join_request_screening: base };
}

export function joinError(draft, baseline) {
  const next = joinDraft(draft);
  if (JSON.stringify(next) === JSON.stringify(joinDraft(baseline))) return "";
  return next.enabled && !next.check_nickname && !next.check_bio ? "开启申请审核后，至少选择昵称或简介其中一项。" : "";
}
