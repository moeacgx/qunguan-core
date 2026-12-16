package core

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"qunguan/internal/jev"
	"qunguan/internal/model"
	"qunguan/internal/ruleengine"
	"qunguan/internal/tg"
)

func (s *Service) modlog(chatID, userID int64, kind, outcome, detail string) {
	if err := s.store.AddLog(chatID, userID, kind, outcome, detail); err != nil {
		slog.Error("modlog", "err", err)
	}
	slog.Info("moderation", "chat", chatID, "user", userID, "kind", kind, "outcome", outcome, "detail", detail)
}

func judgmentDetail(res jev.Result) string {
	return fmt.Sprintf("provider=%s live_model=%t action=%s reason=%s elapsed_ms=%d",
		res.Provider, res.LiveModel, res.Action, res.Reason, res.Elapsed.Milliseconds())
}

// judgeProfile returns true when the user was muted or kicked, so join verification must not also restrict them.
// Lookup errors and model errors do not punish.
func (s *Service) judgeProfile(ctx context.Context, chat model.Chat, user tg.User) bool {
	st := s.store.Settings(chat.ID)
	punished := false
	if st.NicknameEnabled {
		name := trim(user.FirstName + " " + user.LastName)
		if name == "" {
			s.modlog(chat.ID, user.ID, "nickname", "skipped_missing", "没有可判断的昵称")
		} else {
			switch s.applyProfile(ctx, chat, user.ID, "nickname", name) {
			case "kick", "ban":
				return true
			case "mute":
				punished = true
			}
		}
	}
	if st.BioEnabled {
		bio, ok := s.obtainBio(ctx, user.ID)
		if !ok {
			s.modlog(chat.ID, user.ID, "bio", "skipped_missing", "简介不可得，不处罚")
		} else {
			switch s.applyProfile(ctx, chat, user.ID, "bio", bio) {
			case "kick", "ban":
				return true
			case "mute":
				punished = true
			}
		}
	}
	return punished
}

func (s *Service) obtainBio(ctx context.Context, userID int64) (string, bool) {
	ch, err := s.tg.GetChat(ctx, userID)
	if err != nil {
		return "", false
	}
	bio := trim(ch.Bio)
	if bio == "" {
		return "", false
	}
	return bio, true
}

func (s *Service) applyProfile(ctx context.Context, chat model.Chat, userID int64, kind, text string) string {
	st := s.store.Settings(chat.ID)
	eng := ruleengine.New(st.ModerationRules)

	// Check hard rules first
	result := eng.Match(text, kind)
	if result.Matched != nil {
		action := result.Matched.Action
		detail := fmt.Sprintf("rule_id=%s", result.RuleID)
		// The module is switched on (the caller checked) and a rule hit is explicit
		// evidence, so the group's own penalty for it is what happens, and the model
		// is not asked. Without one the rule's own action applies as before.
		if v, ok := configuredPenalty(st, kind); ok {
			return s.penalize(ctx, chat, userID, 0, v, detail+" source=direct penalty=module")
		}
		if action == "delete" {
			s.modlog(chat.ID, userID, kind, "skipped_not_applicable", detail)
			// Fall through to semantic review
		} else {
			return s.penalize(ctx, chat, userID, 0, verdict{action: action}, detail+" source=direct")
		}
	}

	// Check if semantic review is needed
	needsReview := result.NeedsReview

	// Legacy compatibility: always call JEV for enabled nickname/bio checks
	if !needsReview && kind != "message" {
		// Profile checks (nickname/bio) are only triggered when explicitly enabled
		enabled := (kind == "nickname" && st.NicknameEnabled) || (kind == "bio" && st.BioEnabled)
		if !enabled && len(st.ModerationRules) == 0 {
			return ""
		}
		needsReview = enabled
	}

	if !needsReview {
		return ""
	}

	// Semantic review
	res, err := s.judge().Judge(ctx, jev.Request{Kind: kind, Text: text, ChatID: chat.ID, UserID: userID, Policy: jev.Policy{Keywords: st.Keywords}})
	if err != nil {
		s.modlog(chat.ID, userID, kind, "skipped_unavailable", err.Error())
		return ""
	}
	detail := judgmentDetail(res)
	switch res.Action {
	case "allow", "none", "no_action":
		s.modlog(chat.ID, userID, kind, "allowed", detail)
		return "allow"
	case "delete", "mute", "kick":
		v := verdictFor(st, kind, res.Action)
		if v.action == "delete" {
			// No penalty configured for this module and a profile has no message to delete.
			s.modlog(chat.ID, userID, kind, "skipped_not_applicable", "资料判断没有可删除的消息，未改判禁言。"+detail)
			return ""
		}
		return s.penalize(ctx, chat, userID, 0, v, detail)
	default:
		s.modlog(chat.ID, userID, kind, "skipped_unavailable", "未知动作，不处罚。"+detail)
		return ""
	}
}

func (s *Service) moderateText(ctx context.Context, chat tg.Chat, userID int64, messageID int, text string) {
	stored, ok := s.store.Chat(chat.ID)
	if !ok {
		return
	}
	st := s.store.Settings(chat.ID)
	eng := ruleengine.New(st.ModerationRules)

	// Check hard rules first
	result := eng.Match(text, "message")
	if result.Matched != nil {
		action := result.Matched.Action
		detail := fmt.Sprintf("rule_id=%s source=direct", result.RuleID)
		s.modlog(chat.ID, userID, "rule_match", "verdict_"+action, detail)

		// Channel restrictions
		if stored.IsChannel() && (action == "mute" || action == "kick") {
			s.modlog(chat.ID, userID, "channel", "skipped_not_applicable", "频道不执行禁言或踢出。"+detail)
			return
		}

		s.executeVerdict(ctx, stored, userID, messageID, verdict{action: action}, detail)
		return
	}

	// Check if semantic review is needed
	needsReview := result.NeedsReview

	// Legacy keyword check (always review mode)
	keywordCheckEnabled := false
	if st.KeywordEnabled {
		if len(st.Keywords) == 0 {
			s.modlog(chat.ID, userID, "keyword", "skipped_missing", "没有关键词表，不处罚")
		} else {
			keywordCheckEnabled = true
			needsReview = true
		}
	}

	// Legacy AdEnabled and MessageCheckEnabled (always review mode if no JEV)
	if st.AdEnabled {
		needsReview = true
	}
	if st.MessageCheckEnabled && stored.IsGroup() {
		needsReview = true
	}

	if !needsReview {
		return
	}

	// Semantic review - build judgment jobs
	type job struct {
		kind   string
		module string // the module whose explicit penalty answers this job; "" for none
		policy jev.Policy
	}
	var jobs []job

	// Add review rule jobs (keyword kind for all review rules)
	if len(result.ReviewRules) > 0 {
		// A review rule belongs to no module: its verdict keeps the model's own action.
		jobs = append(jobs, job{kind: "keyword"})
	}

	if keywordCheckEnabled {
		jobs = append(jobs, job{kind: "keyword", module: model.PenaltyKeyword, policy: jev.Policy{Keywords: st.Keywords}})
	}
	if st.AdEnabled {
		jobs = append(jobs, job{kind: "ad", module: model.PenaltyAd})
	}
	if st.MessageCheckEnabled && stored.IsGroup() {
		jobs = append(jobs, job{kind: "mute_decision", module: model.PenaltyMessage})
	}

	if len(jobs) == 0 {
		return
	}

	var best verdict
	bestDetail := ""
	for _, j := range jobs {
		res, err := s.judge().Judge(ctx, jev.Request{
			Kind: j.kind, Text: text, ChatID: chat.ID, UserID: userID, Policy: j.policy,
		})
		if err != nil {
			s.modlog(chat.ID, userID, j.kind, "skipped_unavailable", err.Error())
			continue
		}
		detail := judgmentDetail(res)
		switch res.Action {
		case "allow", "none", "no_action":
			s.modlog(chat.ID, userID, j.kind, "allowed", detail)
		case "delete", "mute", "kick":
			s.modlog(chat.ID, userID, j.kind, "verdict_"+res.Action, detail+" source=semantic_review")
			if v := verdictFor(st, j.module, res.Action); v.stricter(best) {
				best = v
				bestDetail = detail + " source=semantic_review"
			}
		default:
			s.modlog(chat.ID, userID, j.kind, "skipped_unavailable", detail)
		}
	}

	if best.action == "" {
		return
	}

	if stored.IsChannel() && best.action != "delete" {
		s.modlog(chat.ID, userID, "channel", "skipped_not_applicable", "频道不执行禁言或踢出。"+bestDetail)
		return
	}
	s.executeVerdict(ctx, stored, userID, messageID, best, bestDetail)
}

func (s *Service) executeVerdict(ctx context.Context, chat model.Chat, userID int64, messageID int, v verdict, detail string) {
	action := v.action
	identity := s.botIdentity()
	bot, err := s.tg.GetChatMember(ctx, chat.ID, identity.ID)
	if err != nil {
		s.modlog(chat.ID, userID, action, "skipped_unavailable", "无法确认机器人权限，不处罚。"+detail)
		return
	}
	switch action {
	case "delete":
		if !bot.Flags().CanDeleteMessages {
			s.modlog(chat.ID, userID, action, "skipped_no_bot_permission", detail)
			return
		}
		if err := s.tg.DeleteMessage(ctx, chat.ID, messageID); err != nil {
			s.modlog(chat.ID, userID, action, "skipped_api", err.Error())
			return
		}
		s.modlog(chat.ID, userID, action, "punished_delete", detail)
	case "mute", "kick", "ban":
		s.penalize(ctx, chat, userID, messageID, v, detail)
	}
}

// penalize applies a mute, kick or ban with the same target, permission, and
// recovery rules as an admin action. It does not invent an admin identity:
// the bot's own live membership is the only permission checked. It returns the
// action that was actually carried out ("" when nothing was done), so a refused
// or failed call is never reported as a punishment.
func (s *Service) penalize(ctx context.Context, chat model.Chat, userID int64, messageID int, v verdict, detail string) string {
	action := v.action
	if chat.IsChannel() || !chat.IsGroup() {
		s.modlog(chat.ID, userID, action, "skipped_not_applicable", detail)
		return ""
	}
	if err := s.guardAutoTarget(ctx, chat, userID); err != nil {
		s.modlog(chat.ID, userID, action, "skipped_unavailable", err.Error())
		return ""
	}
	identity := s.botIdentity()
	bot, err := s.tg.GetChatMember(ctx, chat.ID, identity.ID)
	if err != nil {
		s.modlog(chat.ID, userID, action, "skipped_unavailable", "无法确认机器人权限，不处罚。"+detail)
		return ""
	}
	if !bot.Flags().CanRestrictMembers {
		s.modlog(chat.ID, userID, action, "skipped_no_bot_permission", detail)
		return ""
	}
	switch action {
	case "mute":
		minutes := clampMuteMinutes(v.minutes)
		until := time.Now().Add(time.Duration(minutes) * time.Minute).Unix()
		if err := s.applyMute(ctx, chat.ID, userID, until); err != nil {
			s.modlog(chat.ID, userID, action, "skipped_api", "禁言接口失败，没有改用其他处罚")
			return ""
		}
		if bot.Flags().CanDeleteMessages && messageID != 0 {
			_ = s.tg.DeleteMessage(ctx, chat.ID, messageID)
		}
		s.modlog(chat.ID, userID, action, "punished_mute", fmt.Sprintf("%d 分钟。%s", minutes, detail))
		return "mute"
	case "kick":
		if err := s.tg.BanChatMember(ctx, chat.ID, userID); err != nil {
			s.modlog(chat.ID, userID, action, "skipped_api", "踢出接口失败，没有改用其他处罚")
			return ""
		}
		if err := s.tg.UnbanChatMember(ctx, chat.ID, userID); err != nil {
			s.modlog(chat.ID, userID, action, "punished_kick", "已封禁但解除封禁失败，对方暂时不能重新加入。"+detail)
			return "kick"
		}
		if bot.Flags().CanDeleteMessages && messageID != 0 {
			_ = s.tg.DeleteMessage(ctx, chat.ID, messageID)
		}
		s.modlog(chat.ID, userID, action, "punished_kick", detail)
		return "kick"
	case "ban":
		// No unban: the member cannot come back until an admin lifts the ban.
		if err := s.tg.BanChatMember(ctx, chat.ID, userID); err != nil {
			s.modlog(chat.ID, userID, action, "skipped_api", "封禁接口失败，没有改用其他处罚")
			return ""
		}
		if bot.Flags().CanDeleteMessages && messageID != 0 {
			_ = s.tg.DeleteMessage(ctx, chat.ID, messageID)
		}
		s.modlog(chat.ID, userID, action, "punished_ban", detail)
		return "ban"
	default:
		return ""
	}
}

func (s *Service) guardAutoTarget(ctx context.Context, chat model.Chat, target int64) error {
	if target == 0 {
		return bad("没有指定成员")
	}
	if target == s.botIdentity().ID {
		return bad("不能对机器人执行")
	}
	tm, err := s.tg.GetChatMember(ctx, chat.ID, target)
	if err != nil {
		return denied("无法确认目标成员，未执行")
	}
	if tm.IsManager() {
		return denied("不能对管理员执行")
	}
	return nil
}

func containsIgnoreCase(text, substr string) bool {
	tl := len(text)
	sl := len(substr)
	if sl > tl {
		return false
	}
	for i := 0; i <= tl-sl; i++ {
		match := true
		for j := 0; j < sl; j++ {
			tc := text[i+j]
			sc := substr[j]
			if tc >= 'A' && tc <= 'Z' {
				tc = tc + 32
			}
			if sc >= 'A' && sc <= 'Z' {
				sc = sc + 32
			}
			if tc != sc {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}
