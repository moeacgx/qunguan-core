export const DEFAULT_RATE_LIMIT = {
  enabled: false,
  window_seconds: 10,
  max_messages: 3,
  action: "delete",
  mute_minutes: 10,
  notify: true,
  reminder_delete_sec: 5,
};

export function rateLimitDraft(value) {
  return { ...DEFAULT_RATE_LIMIT, ...value, enabled: value?.enabled === true };
}

export function rateLimitSummary(value) {
  const action = {
    delete: "仅删除",
    mute: `删除＋禁言 ${value.mute_minutes} 分钟`,
    ban: "删除＋封禁",
    kick: "删除＋踢出，可重进",
  }[value.action] || "请选择处置方式";
  const seconds = value.window_seconds;
  const window = seconds % 3600 === 0 ? `${seconds / 3600} 小时`
    : seconds % 60 === 0 ? `${seconds / 60} 分钟`
      : `${seconds} 秒`;
  return `每人 ${window} ${value.max_messages} 条 · ${action}`;
}
