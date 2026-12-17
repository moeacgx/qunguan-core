package core

import (
	"fmt"
	"strconv"
	"strings"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

// Private-panel pages for per-detector penalties and join-request screening.
// Callback data: pa:<chat>:<kind>:<new>:<exp> and jr:<chat>:<field>:<new>:<exp>.
// <exp> is the value the page showed when it was drawn; it is sent back as the
// expected snapshot, so a press on a stale page is refused instead of overwriting.
// <new>=v on pa only opens the kind page and writes nothing.

var penaltyLabels = map[string]string{
	model.PenaltyVerifyFailure: "🤖 验证失败",
	model.PenaltyKeyword:       "🔇 消息词表",
	model.PenaltyAd:            "🚫 广告识别",
	model.PenaltyNickname:      "🪪 昵称",
	model.PenaltyBio:           "📝 个人简介",
	model.PenaltyMessage:       "🔦 发言检查",
}

const penaltyUnset = "未设置（沿用原有处理）"

func penaltyOf(st model.Settings, kind string) *model.Penalty {
	p, ok := st.Penalties[kind]
	if !ok {
		return nil
	}
	return &p
}

func penaltyText(p *model.Penalty) string {
	if p == nil {
		return penaltyUnset
	}
	switch p.Action {
	case model.PenaltyMute:
		if p.MuteMinutes == 1440 {
			return "禁言 1 天"
		}
		if p.MuteMinutes == 60 {
			return "禁言 1 小时"
		}
		return fmt.Sprintf("禁言 %d 分钟", p.MuteMinutes)
	case model.PenaltyKick:
		return "踢出（可重新加入）"
	case model.PenaltyBan:
		return "封禁至解封"
	}
	return penaltyUnset
}

// penaltyCode: n = not set, k = kick, b = ban, m<minutes> = mute.
func penaltyCode(p *model.Penalty) string {
	if p == nil {
		return "n"
	}
	switch p.Action {
	case model.PenaltyKick:
		return "k"
	case model.PenaltyBan:
		return "b"
	case model.PenaltyMute:
		return "m" + strconv.Itoa(p.MuteMinutes)
	}
	return "n"
}

// parsePenaltyCode returns (nil, true) for "n".
func parsePenaltyCode(c string) (*model.Penalty, bool) {
	var p model.Penalty
	switch {
	case c == "n":
		return nil, true
	case c == "k":
		p = model.Penalty{Action: model.PenaltyKick}
	case c == "b":
		p = model.Penalty{Action: model.PenaltyBan}
	case strings.HasPrefix(c, "m"):
		n, err := strconv.Atoi(c[1:])
		if err != nil {
			return nil, false
		}
		p = model.Penalty{Action: model.PenaltyMute, MuteMinutes: n}
	default:
		return nil, false
	}
	if _, err := ValidatePenalty(p); err != nil {
		return nil, false
	}
	return &p, true
}

var penaltyPages = map[string]string{
	model.PenaltyVerifyFailure: "verify",
	model.PenaltyNickname:      "penalties",
	model.PenaltyBio:           "penalties",
	model.PenaltyMessage:       "penalties",
	model.PenaltyKeyword:       "penalties",
	model.PenaltyAd:            "ad",
}

func checkStatus(enabled, checked bool) string {
	if !checked {
		return "关闭"
	}
	if !enabled {
		return "暂停"
	}
	return "生效"
}

func penaltiesButton(id, origin string) tg.InlineButton {
	return btn("⚖️ 设置处罚", "nav:"+id+":penalties:"+origin)
}

func renderGroupPenalties(head, id string, st model.Settings) (string, *tg.InlineKeyboard) {
	body := head + "\n\n发言和进群共用昵称与个人简介处罚。申请审核仅决定是否拒绝本次申请。"
	var rows [][]tg.InlineButton
	for _, kind := range []string{model.PenaltyMessage, model.PenaltyNickname, model.PenaltyBio, model.PenaltyKeyword} {
		b := penaltyButton(id, kind)
		b.Text = penaltyLabels[kind] + " · " + penaltyText(penaltyOf(st, kind))
		rows = append(rows, row(b))
	}
	rows = append(rows, row(btn("🔙 返回", "nav:"+id+":penalty-back")))
	return body, keyboard(rows...)
}

func renderLegacy(head, id string, st model.Settings) (string, *tg.InlineKeyboard) {
	checks := st.SpeechChecks
	body := fmt.Sprintf("%s\n\n消息词表 · %s · %d 个词\n在网页编辑，交给模型判断。\n\n发言昵称禁用词 · %d 个词 · %s\n按发言要求单独提醒和处罚。", head, onOff(st.KeywordEnabled), len(st.Keywords), len(checks.NicknameWords), checkStatus(st.MessageCheckEnabled, len(checks.NicknameWords) > 0))
	return body, keyboard(toggleRow(id, "消息词表", "keyword", st.KeywordEnabled),
		row(btn("✏️ 发言昵称禁用词", "sc:"+id+":words:input:"+speechFingerprint(checks))),
		row(penaltiesButton(id, "legacy")), row(btn("🔙 返回规则列表", "nav:"+id+":rules")))
}

func verifyPenaltyText(st model.Settings) string {
	if p := penaltyOf(st, model.PenaltyVerifyFailure); p != nil {
		return penaltyText(p)
	}
	if st.VerifyFailAction == "restrict" {
		return "保持禁言"
	}
	return "踢出"
}

func penaltyButton(id, kind string) tg.InlineButton {
	return btn("⚖️ 设置处罚", "pa:"+id+":"+kind+":v:v")
}

func verifyPenaltyRow(id string, st model.Settings) []tg.InlineButton {
	kind := model.PenaltyVerifyFailure
	current := penaltyCode(penaltyOf(st, kind))
	prefix := "vp:" + id + ":" + kind + ":"
	mute := btn("禁言10分钟", prefix+"m10:"+current)
	if strings.HasPrefix(current, "m") || current == "n" && st.VerifyFailAction == "restrict" {
		mute = btn("✅ 禁言", "pa:"+id+":"+kind+":v:v")
	}
	kick := current == "k" || current == "n" && st.VerifyFailAction != "restrict"
	kickButton := btn(mark(kick, "踢出"), prefix+"k:"+current)
	if kick {
		kickButton.CallbackData = "label:" + id
	}
	return row(rowLabel(id, "超时处理"), mute, kickButton)
}

func renderPenaltyKind(head, id, kind string, st model.Settings) (string, *tg.InlineKeyboard) {
	cur := penaltyOf(st, kind)
	exp := penaltyCode(cur)
	mk := func(label, code string) tg.InlineButton {
		return btn(mark(exp == code, label), "pa:"+id+":"+kind+":"+code+":"+exp)
	}
	text := head + "\n\n选择禁言时长，或直接踢出、封禁。\n\n<b>当前处罚：</b>" + penaltyText(cur)
	if kind == model.PenaltyVerifyFailure && cur == nil {
		text += "\n<b>超时处理：</b>" + verifyPenaltyText(st)
	}
	kb := keyboard(
		row(rowLabel(id, "禁言"), mk("10分", "m10"), mk("30分", "m30"), mk("1小时", "m60"), mk("1天", "m1440")),
		row(mk("踢出（可重进）", "k"), mk("封禁至解封", "b")),
	)
	if cur != nil {
		kb.InlineKeyboard = append(kb.InlineKeyboard, row(mk("🔄 恢复默认处理", "n")))
	}
	kb.InlineKeyboard = append(kb.InlineKeyboard, row(btn("🔙 返回", "nav:"+id+":"+penaltyPages[kind])))
	return text, kb
}

func boolBit(v bool) string {
	if v {
		return "1"
	}
	return "0"
}

// joinReqCode is the screening the page showed: enabled, nickname, bio as 0/1.
func joinReqCode(j model.JoinRequestScreening) string {
	return boolBit(j.Enabled) + boolBit(j.CheckNickname) + boolBit(j.CheckBio)
}

func renderJoinReqScreen(head, id string, j model.JoinRequestScreening, back tg.InlineButton) (string, *tg.InlineKeyboard) {
	exp := ":" + joinReqCode(j)
	text := menuBody(head, "超级群中仅拒绝明确违规的申请，其余留给管理员审核。", j.Enabled)
	text += "\n昵称 · " + checkStatus(j.Enabled, j.CheckNickname) + "　个人简介 · " + checkStatus(j.Enabled, j.CheckBio)
	if !j.Enabled {
		text += "\n开启前，请授予机器人邀请用户的权限。"
	}
	field := func(label, key string, on bool) []tg.InlineButton {
		prefix := "jr:" + id + ":" + key + ":"
		return switchRow(id, label, on, prefix+"1"+exp, prefix+"0"+exp)
	}
	return text, keyboard(field("状态", "en", j.Enabled), field("检查昵称", "nk", j.CheckNickname), field("检查个人简介", "bio", j.CheckBio),
		row(rulesButton(id, "joinreq")),
		row(btn("📋 查看审核记录", "nav:"+id+":reviews")), row(back))
}

func (s *Service) recentJoinReviews(chatID int64) string {
	var b strings.Builder
	count := 0
	for _, log := range s.store.Logs(chatID, 40) {
		if log.Kind != "join_request" {
			continue
		}
		fmt.Fprintf(&b, "\n\n<b>申请人 %d</b> · %s UTC\n%s", log.UserID, log.At.UTC().Format("01-02 15:04"), esc(clip(log.Detail, 550)))
		count++
		if count == 2 {
			break
		}
	}
	if count == 0 {
		return "\n\n暂无近期申请记录"
	}
	return b.String()
}
