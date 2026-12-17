// 旧资料开关为真时默认继续使用 JEV。未设置正文档位的旧群同样沿用原判断。
export function profileMode(draft, scope, onJoin = false) {
  const enabled = onJoin ? draft[scope + "_enabled"] : draft["check_" + scope];
  if (!enabled) return "off";
  return draft[scope + "_direct_only"] ? "direct" : "jev";
}

export function profileUsesJEV(draft, onJoin = false) {
  return ["nickname", "bio"].some(scope => profileMode(draft, scope, onJoin) === "jev");
}

export function speechContent(value) {
  return {
    message_mode: value?.message_mode || "",
    check_nickname: !!value?.check_nickname,
    check_bio: !!value?.check_bio,
    nickname_direct_only: !!value?.nickname_direct_only,
    bio_direct_only: !!value?.bio_direct_only,
  };
}
