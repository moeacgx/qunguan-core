package core

import (
	"fmt"
	"strings"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

const (
	checkOff    = "off"
	checkDirect = "direct"
	checkJEV    = "jev"
)

func validCheckMode(mode string) bool {
	return mode == checkOff || mode == checkDirect || mode == checkJEV
}

func validMessageMode(mode string) bool {
	return mode == "" || validCheckMode(mode)
}

func messageMode(st model.Settings) string {
	if st.SpeechChecks.MessageMode == "" {
		return checkJEV
	}
	return st.SpeechChecks.MessageMode
}

func profileMode(enabled, directOnly bool) string {
	if !enabled {
		return checkOff
	}
	if directOnly {
		return checkDirect
	}
	return checkJEV
}

func modeRow(id, label, selected, prefix, suffix string) []tg.InlineButton {
	return row(rowLabel(id, label),
		btn(mark(selected == checkOff, "关闭"), prefix+checkOff+suffix),
		btn(mark(selected == checkDirect, "仅直接"), prefix+checkDirect+suffix),
		btn(mark(selected == checkJEV, "直接＋JEV"), prefix+checkJEV+suffix))
}

func usesProfileJEV(nick, bio bool, review model.ProfileReview) bool {
	return nick && !review.NicknameDirectOnly || bio && !review.BioDirectOnly
}

func (s *Service) modelSummary(st model.Settings, screen string) string {
	speech := st.SpeechChecks
	j := st.JoinRequestScreening
	speechAI := st.MessageCheckEnabled && (messageMode(st) == checkJEV || usesProfileJEV(speech.CheckNickname, speech.CheckBio, speech.ProfileReview))
	requestAI := j.Enabled && usesProfileJEV(j.CheckNickname, j.CheckBio, j.ProfileReview)
	joinAI := usesProfileJEV(st.NicknameEnabled, st.BioEnabled, st.ProfileReview)
	var enabled bool
	fallback := "不可用时跳过该项处罚。"
	switch screen {
	case "speech":
		enabled = speechAI
	case "joinreq":
		enabled = requestAI
		fallback = "不可用且无其他明确违规依据时，留给管理员审核。"
	case "verify":
		enabled = joinAI
		fallback = "资料不可用时跳过该项，答题与超时由本地处理。"
	case "spam":
		enabled = st.AntiSpam.Filters["ai"]
		fallback = "先查本地过滤项，广告判断与广告识别共用。" + fallback
	case "ad":
		enabled = st.AdEnabled
		fallback = "与反垃圾 AI 共用广告判断。" + fallback
	case "keyword", "legacy":
		enabled = st.KeywordEnabled && len(st.Keywords) > 0
		fallback = "消息词表开启且非空时独立判断。" + fallback
	case "rules":
		enabled = speechAI || requestAI || joinAI
	case "rate-limit":
		fallback = "本地滚动计数，不调用 JEV。超额消息只执行限速处置。"
	default:
		return ""
	}
	status := s.judgmentStatus(st)
	source := "系统默认"
	if st.JEVModel != "" {
		source = "本群指定"
	}
	name := strings.Join(strings.Fields(status.Model), " ")
	return fmt.Sprintf("\n\n<b>JEV 大模型 · %s</b> · %s\n%s（%s）· 单次 %d 毫秒\n未提供模型列表。%s", onOff(enabled), status.Last, esc(clip(name, 128)), source, status.TimeoutMS, fallback)
}
