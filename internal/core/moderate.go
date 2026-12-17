package core

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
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
			switch s.applyProfile(ctx, st, chat, user.ID, "nickname", name) {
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
			switch s.applyProfile(ctx, st, chat, user.ID, "bio", bio) {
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

// 资料审核只给出结论。入群申请和已入群成员分别决定后续操作。
type profileResult struct {
	action string
	detail string
}

func judgmentError(err error) string {
	reason := "JEV 请求失败或响应无效，判断不确定"
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		reason = "JEV 请求超时，判断不确定"
	case strings.Contains(err.Error(), "未配置"):
		reason = "JEV 尚未配置，判断不确定"
	}
	var ce *jev.CallError
	if errors.As(err, &ce) {
		return fmt.Sprintf("%s provider=%s live_model=%t elapsed_ms=%d", reason, ce.Provider, ce.LiveModel, ce.Elapsed.Milliseconds())
	}
	return reason
}

func (s *Service) evaluateProfile(ctx context.Context, st model.Settings, chatID, userID int64, kind, text string) profileResult {
	match := ruleengine.New(st.ModerationRules).Match(text, kind)
	if rule := match.Matched; rule != nil {
		return profileResult{rule.Action, fmt.Sprintf("命中%s「%s」 rule_id=%s source=direct", ruleKindLabel(rule.Kind), rule.Pattern, rule.ID)}
	}
	res, err := s.judge().Judge(ctx, jev.Request{
		Kind: kind, Text: text, ChatID: chatID, UserID: userID, Model: st.JEVModel,
		Policy: jev.Policy{Keywords: st.Keywords},
	})
	if err != nil {
		return profileResult{detail: judgmentError(err)}
	}
	detail := "JEV · " + judgmentDetail(res)
	switch res.Action {
	case "allow", "none", "no_action":
		return profileResult{"allow", detail}
	case "delete", "mute", "kick":
		return profileResult{res.Action, detail}
	default:
		return profileResult{detail: "JEV 未返回有效结论，判断不确定"}
	}
}

func (s *Service) applyProfile(ctx context.Context, st model.Settings, chat model.Chat, userID int64, kind, text string) string {
	result := s.evaluateProfile(ctx, st, chat.ID, userID, kind, text)
	switch result.action {
	case "":
		s.modlog(chat.ID, userID, kind, "skipped_unavailable", result.detail)
		return ""
	case "allow":
		s.modlog(chat.ID, userID, kind, "allowed", result.detail)
		return "allow"
	}
	v := verdictFor(st, kind, result.action)
	if v.action == "delete" {
		s.modlog(chat.ID, userID, kind, "skipped_not_applicable", "资料检查没有可删除的消息。"+result.detail)
		return ""
	}
	return s.penalize(ctx, chat, userID, 0, v, result.detail)
}

// 资料条件独立判断，单次发言只执行一次本模块配置的处置。
func (s *Service) checkSpeaker(ctx context.Context, m *tg.Message, st model.Settings) bool {
	missing := s.extraSpeechMissing(ctx, m, st.SpeechChecks)
	if st.RequireAvatar {
		api, ok := s.tg.(tg.ProfilePhotoAPI)
		if !ok {
			s.modlog(m.Chat.ID, m.From.ID, "message", "skipped_unavailable", "客户端无法查询头像")
		} else if hasPhoto, err := api.HasProfilePhoto(ctx, m.From.ID); err != nil {
			s.modlog(m.Chat.ID, m.From.ID, "message", "skipped_unavailable", "头像查询失败，无法确认头像")
		} else if !hasPhoto {
			missing = append(missing, "头像")
		}
	}
	if st.RequireUsername && trim(m.From.Username) == "" {
		missing = append(missing, "Telegram 用户名")
	}
	if len(missing) == 0 {
		return false
	}
	detail := "发言要求未满足，请设置" + strings.Join(missing, "和") + "。"
	s.modlog(m.Chat.ID, m.From.ID, "message", "requirements_missing", detail)
	s.sendModerationNotice(ctx, m.Chat.ID, mention(*m.From)+" "+detail, st.SpeechChecks.ReminderDeleteSec)
	v, configured := configuredPenalty(st, model.PenaltyMessage)
	if !configured {
		return false
	}
	chat, ok := s.store.Chat(m.Chat.ID)
	if ok && !chat.Removed {
		s.penalize(ctx, chat, m.From.ID, m.MessageID, v, detail)
	}
	return true
}

// 返回消息是否可以继续用于报名和自动回复。
func (s *Service) moderateText(ctx context.Context, st model.Settings, chat tg.Chat, userID int64, messageID int, text string) bool {
	stored, ok := s.store.Chat(chat.ID)
	if !ok {
		return false
	}
	var result ruleengine.MatchResult
	if st.MessageCheckEnabled || stored.IsChannel() {
		result = ruleengine.New(st.ModerationRules).Match(text, "message")
	}
	if result.Matched != nil {
		v := verdictFor(st, model.PenaltyMessage, result.Matched.Action)
		action := v.action
		detail := fmt.Sprintf("命中%s「%s」 rule_id=%s source=direct", ruleKindLabel(result.Matched.Kind), result.Matched.Pattern, result.RuleID)
		if action == "allow" {
			s.modlog(chat.ID, userID, "rule_match", "allowed", detail)
			return true
		}
		s.modlog(chat.ID, userID, "rule_match", "verdict_"+action, detail)

		// Channel restrictions
		if stored.IsChannel() && action != "delete" {
			s.modlog(chat.ID, userID, "channel", "skipped_not_applicable", "频道不执行禁言或踢出。"+detail)
			return false
		}

		s.executeVerdict(ctx, stored, userID, messageID, v, detail)
		return false
	}

	// 同一条消息的复核规则与发言检查共用一次模型请求。
	type job struct {
		kind   string
		policy jev.Policy
	}
	var jobs []job
	if st.KeywordEnabled {
		if len(st.Keywords) == 0 {
			s.modlog(chat.ID, userID, "keyword", "skipped_missing", "没有关键词表，不处罚")
		} else {
			jobs = append(jobs, job{kind: "keyword", policy: jev.Policy{Keywords: st.Keywords}})
		}
	}
	if st.AdEnabled {
		jobs = append(jobs, job{kind: "ad"})
	}
	if st.MessageCheckEnabled && stored.IsGroup() || result.NeedsReview {
		var policy jev.Policy
		for _, rule := range result.ReviewRules {
			policy.Keywords = append(policy.Keywords, rule.Pattern)
		}
		jobs = append(jobs, job{kind: "mute_decision", policy: policy})
	}

	if len(jobs) == 0 {
		return true
	}

	var best verdict
	bestDetail := ""
	for _, j := range jobs {
		res, err := s.judge().Judge(ctx, jev.Request{
			Kind: j.kind, Text: text, ChatID: chat.ID, UserID: userID, Model: st.JEVModel, Policy: j.policy,
		})
		if err != nil {
			s.modlog(chat.ID, userID, j.kind, "skipped_unavailable", judgmentError(err))
			continue
		}
		detail := judgmentDetail(res)
		switch res.Action {
		case "allow", "none", "no_action":
			s.modlog(chat.ID, userID, j.kind, "allowed", detail)
		case "delete", "mute", "kick":
			s.modlog(chat.ID, userID, j.kind, "verdict_"+res.Action, detail+" source=semantic_review")
			if v := verdictFor(st, j.kind, res.Action); v.stricter(best) {
				best = v
				bestDetail = detail + " source=semantic_review"
			}
		default:
			s.modlog(chat.ID, userID, j.kind, "skipped_unavailable", detail)
		}
	}

	if best.action == "" {
		return true
	}

	if stored.IsChannel() && best.action != "delete" {
		s.modlog(chat.ID, userID, "channel", "skipped_not_applicable", "频道不执行禁言或踢出。"+bestDetail)
		return false
	}
	s.executeVerdict(ctx, stored, userID, messageID, best, bestDetail)
	return false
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
