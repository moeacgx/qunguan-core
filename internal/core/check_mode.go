package core

import (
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
		btn(mark(selected == checkJEV, "直接＋AI"), prefix+checkJEV+suffix))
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
	switch screen {
	case "speech":
		enabled = speechAI
	case "joinreq":
		enabled = requestAI
	case "profile":
		enabled = joinAI
	case "spam":
		enabled = st.AntiSpam.Filters["ai"] || st.AdEnabled
	case "keyword", "legacy":
		enabled = st.KeywordEnabled && len(st.Keywords) > 0
	case "rules":
		for _, rule := range st.ModerationRules {
			if !rule.Disabled && rule.Mode == "review" {
				enabled = true
				break
			}
		}
	}
	if !enabled {
		return ""
	}
	status := s.judgmentStatus(st)
	if !status.Configured || s.store.Policy().PauseAI {
		return "\n⚠️ AI 审核暂不可用 · " + status.Last
	}
	return "\n<b>AI 审核：</b>" + esc(clip(status.Model, 32))
}
