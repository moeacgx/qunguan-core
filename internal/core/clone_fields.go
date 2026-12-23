package core

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"unicode/utf8"

	"qunguan/internal/model"
)

// 两端只传选项编号。值从来源群的已保存设置读取，不允许客户端提供配置对象。
type cloneOption struct {
	Key    string `json:"key"`
	Group  string `json:"group"`
	Label  string `json:"label"`
	Common bool   `json:"common,omitempty"`
	List   bool   `json:"list,omitempty"`
}

var cloneOptions = []cloneOption{
	{Key: "verify", Group: "入群验证", Label: "启用私聊验证"},
	{Key: "mode", Group: "入群验证", Label: "验证方式", Common: true},
	{Key: "duration", Group: "入群验证", Label: "验证时限", Common: true},
	{Key: "games", Group: "入群验证", Label: "游戏池", Common: true},
	{Key: "failure", Group: "入群验证", Label: "超时与答错处罚"},
	{Key: "questions", Group: "入群验证", Label: "问答题目与答案"},
	{Key: "approval", Group: "入群验证", Label: "管理员放行"},
	{Key: "revival", Group: "入群验证", Label: "小游戏复活"},
	{Key: "screening", Group: "入群验证", Label: "入群申请审核"},
	{Key: "nickname", Group: "资料检查", Label: "入群昵称检查"},
	{Key: "bio", Group: "资料检查", Label: "入群简介检查"},
	{Key: "avatar", Group: "资料检查", Label: "发言要求头像"},
	{Key: "username", Group: "资料检查", Label: "发言要求用户名"},
	{Key: "speech", Group: "发言与反垃圾", Label: "发言检查开关"},
	{Key: "rate", Group: "发言与反垃圾", Label: "发言限速与处理", Common: true},
	{Key: "ads", Group: "发言与反垃圾", Label: "广告识别", Common: true},
	{Key: "keyword", Group: "发言与反垃圾", Label: "关键词检查开关"},
	{Key: "words", Group: "发言与反垃圾", Label: "消息违禁词表", List: true},
	{Key: "names", Group: "发言与反垃圾", Label: "昵称禁用词表", List: true},
	{Key: "rules", Group: "发言与反垃圾", Label: "自定义审核规则", List: true},
	{Key: "filters", Group: "发言与反垃圾", Label: "反垃圾过滤条件"},
	{Key: "cleanup", Group: "群日常", Label: "系统消息清理", Common: true},
	{Key: "welcome", Group: "群日常", Label: "发送欢迎语"},
	{Key: "greeting", Group: "群日常", Label: "欢迎语文案"},
	{Key: "night", Group: "群日常", Label: "夜间模式"},
	{Key: "mute", Group: "群日常", Label: "新成员禁言"},
	{Key: "stats", Group: "群日常", Label: "群组统计"},
	{Key: "members", Group: "群日常", Label: "人数统计"},
}

func cloneGameMode(st model.Settings) string {
	if st.RevivalMode == "" {
		return "random"
	}
	return st.RevivalMode
}

func cloneMode(enabled, direct bool) string {
	if !enabled {
		return "关闭"
	}
	if direct {
		return "仅直接"
	}
	return "直接＋AI"
}

func cloneValue(st model.Settings, key string) string {
	switch key {
	case "verify":
		return onOff(st.VerifyEnabled)
	case "mode":
		if st.VerifyType == "turnstile" {
			return "人机验证"
		}
		for _, mode := range quizModes {
			if st.VerifyType == mode.key {
				return mode.label
			}
		}
		return "尚未设置"
	case "duration":
		return "入口 " + durationText(verifyEntryTimeoutSec(st)) + " · 验证 " + durationText(st.VerifyTimeoutSec)
	case "games":
		var names []string
		for _, kind := range revivalPool(st) {
			names = append(names, arcadeName(kind))
		}
		return map[string]string{"random": "随机", "fixed": "固定", "choice": "自选"}[cloneGameMode(st)] + " · " + strings.Join(names, "、")
	case "failure":
		return verifyPenaltyText(st)
	case "questions":
		return fmt.Sprintf("%s（%d 个答案）", st.QAQuestion, len(st.QAAnswers))
	case "approval":
		return onOff(st.AdminApproval)
	case "revival":
		return onOff(st.RevivalEnabled)
	case "screening":
		j := st.JoinRequestScreening
		return fmt.Sprintf("%s · 昵称%s · 简介%s", onOff(j.Enabled), cloneMode(j.CheckNickname, j.NicknameDirectOnly), cloneMode(j.CheckBio, j.BioDirectOnly))
	case "nickname":
		return cloneMode(st.NicknameEnabled, st.NicknameDirectOnly)
	case "bio":
		return cloneMode(st.BioEnabled, st.BioDirectOnly)
	case "avatar":
		return onOff(st.RequireAvatar)
	case "username":
		return onOff(st.RequireUsername)
	case "speech":
		return onOff(st.MessageCheckEnabled)
	case "rate":
		r := st.RateLimit
		action := map[string]string{"mute": "禁言", "kick": "踢出", "ban": "封禁", "delete": "删除"}[r.Action]
		if r.Action == "mute" {
			action += fmt.Sprintf(" %d 分钟", r.MuteMinutes)
		}
		return fmt.Sprintf("%s · %d 秒 %d 条 · %s · 提醒%s · %d 秒清理", onOff(r.Enabled), r.WindowSeconds, r.MaxMessages, action, onOff(r.Notify), r.ReminderDeleteSec)
	case "ads":
		return onOff(st.AdEnabled)
	case "keyword":
		return onOff(st.KeywordEnabled)
	case "words":
		return cloneWordText(st.Keywords)
	case "names":
		return cloneWordText(st.SpeechChecks.NicknameWords)
	case "rules":
		items := make([]string, 0, len(st.ModerationRules))
		for _, rule := range st.ModerationRules {
			items = append(items, rule.Pattern)
		}
		return cloneWordText(items)
	case "filters":
		var active []string
		for _, item := range spamOptions {
			if st.AntiSpam.Filters[item.key] {
				active = append(active, item.label)
			}
		}
		if st.AntiSpam.Filters["ai"] {
			active = append(active, "AI 广告")
		}
		if len(active) == 0 {
			active = append(active, "关闭")
		}
		return fmt.Sprintf("%s · 正文 %d 字 · 昵称 %d 字", strings.Join(active, "、"), st.AntiSpam.MessageLimit, st.AntiSpam.NameLimit)
	case "cleanup":
		var names []string
		for _, k := range systemKeys {
			if *systemField(&st.Cleanup, k) {
				names = append(names, cleanupNames[k])
			}
		}
		if len(names) == 0 {
			return "关闭"
		}
		return strings.Join(names, "、")
	case "welcome":
		return onOff(st.WelcomeEnabled)
	case "greeting":
		if strings.TrimSpace(st.WelcomeText) == "" {
			return "空文案"
		}
		return st.WelcomeText
	case "night":
		n := st.NightMode
		mode := "全员禁言"
		if n.Mode == "media" {
			mode = "限制媒体"
		}
		return fmt.Sprintf("%s · %s–%s · %s · %s · 提醒%s", onOff(n.Enabled), n.Start, n.End, n.Timezone, mode, onOff(n.Notify))
	case "mute":
		r := st.NewMemberRestriction
		if r == nil {
			return "关闭"
		}
		if r.Minutes == 0 {
			return onOff(r.Enabled) + " · 永久"
		}
		return fmt.Sprintf("%s · %d 分钟", onOff(r.Enabled), r.Minutes)
	case "stats":
		return onOff(st.StatisticsEnabled)
	case "members":
		return onOff(st.MemberStatisticsEnabled)
	}
	return ""
}

func cloneWordText(list []string) string {
	summary := fmt.Sprintf("%d 条", len(list))
	if len(list) > 0 {
		summary += " · " + strings.Join(list[:min(len(list), 3)], "、")
	}
	if len(list) > 3 {
		summary += "…"
	}
	return summary
}

// 合并时保留目标群的顺序，超过现有上限时整项跳过，防止静默截断。
func cloneWords(old, source []string, replace bool, limit, width int) ([]string, error) {
	items := source
	if !replace {
		items = append(slices.Clone(old), source...)
	}
	for _, item := range items {
		if utf8.RuneCountInString(strings.TrimSpace(item)) > width {
			return nil, bad("词条过长，请调整词表")
		}
	}
	next := cleanList(items, limit+1, width)
	if len(next) > limit {
		return nil, bad(fmt.Sprintf("合并后超过 %d 条上限", limit))
	}
	return next, nil
}

// 规则 ID 属于群内管理按钮。相同规则复用目标 ID，新增规则由原校验器分配新 ID。
func cloneRules(old, source []model.ModerationRule, replace bool) []model.ModerationRule {
	index := make(map[model.ModerationRule]string, len(old))
	for _, r := range old {
		id := r.ID
		r.ID = ""
		index[r] = id
	}
	var out []model.ModerationRule
	if !replace {
		out = slices.Clone(old)
	}
	seen := map[model.ModerationRule]bool{}
	for _, r := range source {
		r.ID = ""
		id, exists := index[r]
		if seen[r] || !replace && exists {
			continue
		}
		seen[r] = true
		r.ID = id
		out = append(out, r)
	}
	return out
}

// 只构造选中字段的补丁。与成员绑定的白名单、频道及权限沿用目标群的值。
func clonePatch(src, dst model.Settings, key string, replace bool) (SettingsPatch, error) {
	var p SettingsPatch
	switch key {
	case "verify":
		p.VerifyEnabled = &src.VerifyEnabled
	case "mode":
		p.VerifyType = &src.VerifyType
	case "duration":
		p.VerifyTimeoutSec = &src.VerifyTimeoutSec
		entry := verifyEntryTimeoutSec(src)
		p.VerifyEntrySec = &entry
	case "games":
		pool := slices.Clone(revivalPool(src))
		if !slices.Equal(pool, revivalPool(dst)) || cloneGameMode(src) != cloneGameMode(dst) {
			p.RevivalGames = &pool
			mode := src.RevivalMode
			if mode == "" {
				mode = "random"
			}
			p.RevivalMode = &mode
			p.ExpectedUpdatedAt = &dst.UpdatedAt
		}
	case "failure":
		p.VerifyFailAction = &src.VerifyFailAction
		p.Policy.Penalties = map[string]*model.Penalty{model.PenaltyVerifyFailure: penaltyOf(src, model.PenaltyVerifyFailure)}
		p.Policy.ExpectedPenalties = map[string]*model.Penalty{model.PenaltyVerifyFailure: penaltyOf(dst, model.PenaltyVerifyFailure)}
	case "questions":
		if src.QAQuestion != dst.QAQuestion || !slices.Equal(src.QAAnswers, dst.QAAnswers) {
			p.QAQuestion = &src.QAQuestion
			p.QAAnswers = &src.QAAnswers
		}
	case "approval":
		p.AdminApproval = &src.AdminApproval
	case "revival":
		p.RevivalEnabled = &src.RevivalEnabled
	case "screening":
		j := src.JoinRequestScreening
		p.Policy.JoinRequestScreening = &JoinRequestScreeningPatch{Enabled: &j.Enabled, CheckNickname: &j.CheckNickname, CheckBio: &j.CheckBio, NicknameDirectOnly: &j.NicknameDirectOnly, BioDirectOnly: &j.BioDirectOnly}
		p.Policy.ExpectedJoinRequestScreening = &dst.JoinRequestScreening
	case "nickname":
		p.NicknameEnabled = &src.NicknameEnabled
		p.NicknameDirectOnly = &src.NicknameDirectOnly
	case "bio":
		p.BioEnabled = &src.BioEnabled
		p.BioDirectOnly = &src.BioDirectOnly
	case "avatar":
		p.RequireAvatar = &src.RequireAvatar
	case "username":
		p.RequireUsername = &src.RequireUsername
	case "speech":
		p.MessageCheckEnabled = &src.MessageCheckEnabled
	case "rate":
		p.RateLimit = &src.RateLimit
		p.ExpectedRateLimit = &dst.RateLimit
	case "ads":
		p.AdEnabled = &src.AdEnabled
	case "keyword":
		p.KeywordEnabled = &src.KeywordEnabled
	case "words":
		words, err := cloneWords(dst.Keywords, src.Keywords, replace, 50, 64)
		if err != nil {
			return p, err
		}
		if !slices.Equal(words, dst.Keywords) {
			p.Keywords = &words
		}
	case "names":
		next := dst.SpeechChecks
		words, err := cloneWords(dst.SpeechChecks.NicknameWords, src.SpeechChecks.NicknameWords, replace, 50, 64)
		if err != nil {
			return p, err
		}
		next.NicknameWords = words
		if !slices.Equal(next.NicknameWords, dst.SpeechChecks.NicknameWords) {
			p.SpeechChecks = &next
			p.ExpectedSpeechChecks = &dst.SpeechChecks
		}
	case "rules":
		rules := cloneRules(dst.ModerationRules, src.ModerationRules, replace)
		if !sameRules(rules, dst.ModerationRules) {
			p.ModerationRules = &rules
			p.ExpectedModerationRules = &dst.ModerationRules
		}
	case "filters":
		next := dst.AntiSpam
		next.Filters = maps.Clone(src.AntiSpam.Filters)
		next.NameLimit = src.AntiSpam.NameLimit
		next.MessageLimit = src.AntiSpam.MessageLimit
		p.AntiSpam = &next
		p.ExpectedAntiSpam = &dst.AntiSpam
	case "cleanup": // 仅处理进退群等系统消息，在下方按已有键逐个应用。
	case "welcome":
		p.WelcomeEnabled = &src.WelcomeEnabled
	case "greeting":
		p.WelcomeText = &src.WelcomeText
	case "night":
		p.NightMode = &src.NightMode
		p.ExpectedNightMode = &dst.NightMode
	case "mute":
		p.NewMemberRestriction = src.NewMemberRestriction
		p.ExpectedNewMemberRestriction = dst.NewMemberRestriction
	case "stats":
		p.StatisticsEnabled = &src.StatisticsEnabled
		p.ExpectedStatisticsEnabled = &dst.StatisticsEnabled
	case "members":
		p.MemberStatisticsEnabled = &src.MemberStatisticsEnabled
		p.ExpectedMemberStatisticsEnabled = &dst.MemberStatisticsEnabled
	default:
		return p, bad("未知的配置项")
	}
	return p, nil
}

func applyCloneField(dst *model.Settings, src model.Settings, key string, p SettingsPatch) error {
	if key == "cleanup" {
		for _, k := range systemKeys {
			*systemField(&dst.Cleanup, k) = *systemField(&src.Cleanup, k)
		}
		return nil
	}
	return applyPatch(dst, p)
}
