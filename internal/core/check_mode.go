package core

import (
	"maps"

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

func modeRow(id, label, selected, prefix, suffix string, available bool) []tg.InlineButton {
	if !available {
		return row(rowLabel(id, label),
			btn(mark(selected == checkOff, "关闭"), prefix+checkOff+suffix),
			btn(mark(selected != checkOff, "普通规则"), prefix+checkDirect+suffix))
	}
	return row(rowLabel(id, label),
		btn(mark(selected == checkOff, "关闭"), prefix+checkOff+suffix),
		btn(mark(selected == checkDirect, "仅直接"), prefix+checkDirect+suffix),
		btn(mark(selected == checkJEV, "直接＋AI"), prefix+checkJEV+suffix))
}

func usesProfileJEV(nick, bio bool, review model.ProfileReview) bool {
	return nick && !review.NicknameDirectOnly || bio && !review.BioDirectOnly
}

func reviewRule(rule model.ModerationRule) bool {
	return rule.Kind == "prompt" || rule.Mode == "review"
}

func rulesByReview(rules []model.ModerationRule, review bool) []model.ModerationRule {
	filtered := make([]model.ModerationRule, 0, len(rules))
	for _, rule := range rules {
		if reviewRule(rule) == review {
			filtered = append(filtered, rule)
		}
	}
	return filtered
}

// 关闭复核时只返回普通规则。编辑或克隆普通规则时保留隐藏项及其原有次序。
func keepReviewRules(saved, direct []model.ModerationRule) []model.ModerationRule {
	merged := make([]model.ModerationRule, 0, len(saved))
	for _, rule := range saved {
		if reviewRule(rule) {
			merged = append(merged, rule)
		} else if len(direct) > 0 {
			merged = append(merged, direct[0])
			direct = direct[1:]
		}
	}
	return append(merged, direct...)
}

func withSpamAI(cfg model.AntiSpam, enabled bool) model.AntiSpam {
	cfg.Filters = maps.Clone(cfg.Filters)
	if enabled {
		if cfg.Filters == nil {
			cfg.Filters = make(map[string]bool)
		}
		cfg.Filters["ai"] = true
	} else {
		delete(cfg.Filters, "ai")
	}
	return cfg
}

func groupSettings(st model.Settings, available bool) model.Settings {
	st.JEVModel = ""
	if !available {
		st.AdEnabled, st.KeywordEnabled = false, false
		st.Keywords = []string{}
		st.AntiSpam = withSpamAI(st.AntiSpam, false)
		st.ModerationRules = rulesByReview(st.ModerationRules, false)
	}
	return st
}

// 还原客户端看不到的基线字段，仍由 applyPatch 在同一把锁下校验并写入。
func (p *SettingsPatch) keepInactiveAI(st model.Settings) error {
	p.AdEnabled, p.KeywordEnabled, p.Keywords = nil, nil, nil
	if p.AntiSpam != nil && p.ExpectedAntiSpam != nil {
		active := st.AntiSpam.Filters["ai"]
		next := withSpamAI(*p.AntiSpam, active)
		expected := withSpamAI(*p.ExpectedAntiSpam, active)
		p.AntiSpam, p.ExpectedAntiSpam = &next, &expected
	}
	if p.ModerationRules != nil && p.ExpectedModerationRules != nil {
		if !sameRules(rulesByReview(*p.ExpectedModerationRules, false), rulesByReview(st.ModerationRules, false)) {
			return rulesConflict()
		}
		// 旧客户端可能仍在编辑复核规则。拒绝这次改动，避免把已转为复核的直接规则误当成删除。
		if !sameRules(rulesByReview(*p.ModerationRules, true), rulesByReview(*p.ExpectedModerationRules, true)) {
			return settingsConflict()
		}
		next := keepReviewRules(st.ModerationRules, rulesByReview(*p.ModerationRules, false))
		p.ModerationRules, p.ExpectedModerationRules = &next, &st.ModerationRules
	}
	return nil
}
