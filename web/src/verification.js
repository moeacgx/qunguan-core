export const verificationMethods = {
  math: "算术题", image: "图片", grid: "网格", qa: "自定义问答", arcade: "随机小游戏", turnstile: "人机验证",
};

export const restrictionLabels = {
  ban: "已封禁", mute: "已禁言", restrict: "已禁言", limited: "部分权限受限",
};

export function duration(seconds) {
  if (!seconds) return "保留";
  if (seconds % 60 === 0) return seconds / 60 + " 分钟";
  return seconds + " 秒";
}

export function verificationSummary(form) {
  if (!form.verify_enabled) return "关闭";
  const method = verificationMethods[form.verify_type] || "答题";
  return method + " · 入口 " + duration(form.verify_entry_sec || 60) + " / 验证 " + duration(form.verify_timeout_sec);
}

export const reminderLabels = {
  wrong: "答错提示", result: "验证结果", approval: "审批结果", revival: "复活结果", welcome: "欢迎消息",
};

export function reminderSeconds(settings, key) {
  return settings.cleanup?.[key] ?? (key === "welcome" || key === "result" ? 30 : 0);
}
