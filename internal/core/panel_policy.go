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
		if p.MuteMinutes == 0 {
			return "永久禁言"
		}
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
	model.PenaltyAd:            "spam",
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

func renderGroupPenalties(head, id string, st model.Settings, available bool) (string, *tg.InlineKeyboard) {
	body := head + "\n\n进群和发言共用资料处罚。违规申请只会被拒绝。"
	var items []tg.InlineButton
	for _, kind := range []string{model.PenaltyMessage, model.PenaltyNickname, model.PenaltyBio, model.PenaltyKeyword} {
		if kind == model.PenaltyKeyword && !available {
			continue
		}
		b := penaltyButton(id, kind)
		b.Text = penaltyLabels[kind] + " · " + shortPenalty(penaltyOf(st, kind))
		items = append(items, b)
	}
	return body, two(append(items, btn("🔙 返回", "nav:"+id+":penalty-back"))...)
}

func shortPenalty(p *model.Penalty) string {
	if p == nil {
		return "默认"
	}
	if p.Action == model.PenaltyKick {
		return "踢出"
	}
	return penaltyText(p)
}

func renderLegacy(head, id string, st model.Settings, available bool) (string, *tg.InlineKeyboard) {
	checks := st.SpeechChecks
	body := fmt.Sprintf("%s\n\n昵称禁用词 · %d 项 · %s", head, len(checks.NicknameWords), checkStatus(st.MessageCheckEnabled, len(checks.NicknameWords) > 0))
	var rows [][]tg.InlineButton
	if available {
		body += fmt.Sprintf("\n消息词表 · %d 项", len(st.Keywords))
		rows = append(rows, toggleRow(id, "消息词表", "keyword", st.KeywordEnabled))
	}
	rows = append(rows,
		row(btn("✏️ 昵称禁用词", "sc:"+id+":words:input:"+speechFingerprint(checks)), penaltiesButton(id, "legacy")),
		row(btn("🔙 返回规则列表", "nav:"+id+":rules")))
	return body, keyboard(rows...)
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

func kicksAfterVerification(st model.Settings) bool {
	if p := penaltyOf(st, model.PenaltyVerifyFailure); p != nil {
		return p.Action == model.PenaltyKick
	}
	return st.VerifyFailAction != "restrict"
}

func verifyPenaltyButton(id string) tg.InlineButton {
	return btn("⏱ 超时处理", "pa:"+id+":"+model.PenaltyVerifyFailure+":v:v")
}

func renderPenaltyKind(head, id, kind string, st model.Settings) (string, *tg.InlineKeyboard) {
	cur := penaltyOf(st, kind)
	exp := penaltyCode(cur)
	mk := func(label, code string) tg.InlineButton {
		return btn(mark(exp == code, label), "pa:"+id+":"+kind+":"+code+":"+exp)
	}
	text := head + "\n\n选择禁言时长，或直接踢出、封禁。\n\n<b>当前处罚：</b>" + penaltyText(cur)
	if kind == model.PenaltyVerifyFailure {
		text = head + "\n\n超时或答错次数用尽时执行。\n<b>当前处理：</b>" + verifyPenaltyText(st)
		if st.RevivalEnabled && kicksAfterVerification(st) {
			text += "\n⚠️ 踢出后可重新加入，不触发复活。"
		} else if st.RevivalEnabled && cur != nil && cur.Action == model.PenaltyBan {
			text += "\n🎮 本次验证封禁经确认后可通过小游戏解除，解封后需重新入群。"
		}
	}
	kb := keyboard(
		row(rowLabel(id, "禁言"), mk("永久", "m0"), mk("10分", "m10"), mk("30分", "m30"), mk("1小时", "m60")),
		row(mk("1天", "m1440"), mk("踢出（可重进）", "k"), mk("封禁至解封", "b")),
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

func renderJoinReqScreen(head, id string, st model.Settings, back tg.InlineButton, available bool) (string, *tg.InlineKeyboard) {
	j := st.JoinRequestScreening
	exp := ":" + settingsFingerprint(j)
	text := menuBody(head, "进群前拒绝违规申请，其余交给管理员。", j.Enabled)
	if !j.Enabled {
		text += "\n开启前，请授予机器人邀请用户的权限。"
	}
	prefix := "jr:" + id + ":"
	return text, keyboard(switchRow(id, "状态", j.Enabled, prefix+"en:1"+exp, prefix+"en:0"+exp),
		modeRow(id, "昵称", profileMode(j.CheckNickname, j.NicknameDirectOnly), prefix+"nk:", exp, available),
		modeRow(id, "个人简介", profileMode(j.CheckBio, j.BioDirectOnly), prefix+"bio:", exp, available),
		row(rulesButton(id, "joinreq"), btn("📋 审核记录", "nav:"+id+":reviews")),
		row(cleanupButton(id, "approval", st), back))
}

func (s *Service) recentJoinReviews(chatID int64) string {
	var b strings.Builder
	count := 0
	for _, log := range s.groupLogs(chatID) {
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
