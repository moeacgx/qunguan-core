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
	model.PenaltyVerifyFailure: "🛡️ 验证失败",
	model.PenaltyKeyword:       "🔑 关键词",
	model.PenaltyAd:            "🚫 广告识别",
	model.PenaltyNickname:      "🪪 昵称检查",
	model.PenaltyBio:           "📝 简介检查",
	model.PenaltyMessage:       "💬 发言检查",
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
	model.PenaltyNickname:      "nick",
	model.PenaltyBio:           "bio",
	model.PenaltyMessage:       "speech",
	model.PenaltyKeyword:       "keyword",
	model.PenaltyAd:            "ad",
}

func penaltyButton(id, kind string, st model.Settings) tg.InlineButton {
	cur := penaltyOf(st, kind)
	label := penaltyText(cur)
	if cur == nil && kind == model.PenaltyVerifyFailure {
		label = failLabel(st.VerifyFailAction)
	}
	return btn("⚖️ 违规处置 · "+label, "pa:"+id+":"+kind+":v:v")
}

func renderPenaltyKind(head, id, kind string, st model.Settings) (string, *tg.InlineKeyboard) {
	cur := penaltyOf(st, kind)
	exp := penaltyCode(cur)
	mk := func(label, code string) tg.InlineButton {
		icon := map[string]string{"m10": "🔇", "m30": "🔇", "m60": "🔇", "m1440": "🔇", "k": "👢", "b": "🚫"}[code]
		return btn(markIcon(exp == code, icon, label), "pa:"+id+":"+kind+":"+code+":"+exp)
	}
	text := head + "\n\n" + penaltyLabels[kind] + "处罚\n当前：" + penaltyText(cur)
	items := []tg.InlineButton{
		mk("禁言 10 分钟", "m10"), mk("禁言 30 分钟", "m30"), mk("禁言 60 分钟", "m60"), mk("禁言 1 天", "m1440"),
		mk("踢出可重进", "k"), mk("封禁至解封", "b"),
	}
	if cur != nil {
		items = append(items, btn("🔄 恢复未设置", "pa:"+id+":"+kind+":n:"+exp))
	}
	items = append(items, btn("↩️ 返回", "nav:"+id+":"+penaltyPages[kind]))
	return text, two(items...)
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
	exp := joinReqCode(j)
	text := head + fmt.Sprintf("\n\n入群申请审核：%s\n检查昵称：%s\n检查简介：%s\n明确违规时拒绝本次申请；拿不准的申请保持待审。开启需要机器人是管理员并有“邀请用户”权限。",
		onOff(j.Enabled), onOff(j.CheckNickname), onOff(j.CheckBio))
	return text, two(
		btn(toggleText(j.Enabled, "📨 申请审核"), "jr:"+id+":en:"+boolBit(!j.Enabled)+":"+exp),
		btn(toggleText(j.CheckNickname, "🪪 检查昵称"), "jr:"+id+":nk:"+boolBit(!j.CheckNickname)+":"+exp),
		btn(toggleText(j.CheckBio, "📝 检查简介"), "jr:"+id+":bio:"+boolBit(!j.CheckBio)+":"+exp),
		btn("🔄 刷新审核记录", "nav:"+id+":joinreq"),
		back,
	)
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
