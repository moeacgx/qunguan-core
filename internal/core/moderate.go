package core

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"qunguan/internal/jev"
	"qunguan/internal/model"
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

func rankAction(a string) int {
	switch a {
	case "kick":
		return 3
	case "mute":
		return 2
	case "delete":
		return 1
	default:
		return 0
	}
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
			switch s.applyProfile(ctx, chat, user.ID, "nickname", name, jev.Policy{}) {
			case "kick":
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
			switch s.applyProfile(ctx, chat, user.ID, "bio", bio, jev.Policy{}) {
			case "kick":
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

func (s *Service) applyProfile(ctx context.Context, chat model.Chat, userID int64, kind, text string, policy jev.Policy) string {
	res, err := s.jev.Judge(ctx, jev.Request{Kind: kind, Text: text, ChatID: chat.ID, UserID: userID, Policy: policy})
	if err != nil {
		s.modlog(chat.ID, userID, kind, "skipped_unavailable", err.Error())
		return ""
	}
	detail := judgmentDetail(res)
	switch res.Action {
	case "allow", "none", "no_action":
		s.modlog(chat.ID, userID, kind, "allowed", detail)
		return "allow"
	case "delete":
		s.modlog(chat.ID, userID, kind, "skipped_not_applicable", "资料判断没有可删除的消息，未改判禁言。"+detail)
		return ""
	case "mute", "kick":
		return s.penalize(ctx, chat, userID, 0, res.Action, detail)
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
	if st.MessageCheckEnabled && stored.IsGroup() {
		jobs = append(jobs, job{kind: "mute_decision"})
	}
	best := ""
	bestDetail := ""
	for _, j := range jobs {
		res, err := s.jev.Judge(ctx, jev.Request{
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
			s.modlog(chat.ID, userID, j.kind, "verdict_"+res.Action, detail)
			if rankAction(res.Action) > rankAction(best) {
				best = res.Action
				bestDetail = detail
			}
		default:
			s.modlog(chat.ID, userID, j.kind, "skipped_unavailable", detail)
		}
	}
	if best == "" {
		return
	}
	if stored.IsChannel() {
		if best == "delete" || best == "mute" || best == "kick" {
			// Mute and kick are group punishments. On a channel only deletion of the post is applicable.
			// Mute/kick verdicts are not converted into a ban; the post is removed only for delete.
			if best != "delete" {
				s.modlog(chat.ID, userID, "channel", "skipped_not_applicable", "频道不执行禁言或踢出。"+bestDetail)
				return
			}
		}
	}
	s.executeVerdict(ctx, stored, userID, messageID, best, bestDetail)
}

func (s *Service) executeVerdict(ctx context.Context, chat model.Chat, userID int64, messageID int, action, detail string) {
	bot, err := s.tg.GetChatMember(ctx, chat.ID, s.bot.ID)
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
	case "mute", "kick":
		s.penalize(ctx, chat, userID, messageID, action, detail)
	}
}

// penalize applies a model mute or kick with the same target, permission, and
// recovery rules as an admin action. It does not invent an admin identity:
// the bot's own live membership is the only permission checked.
func (s *Service) penalize(ctx context.Context, chat model.Chat, userID int64, messageID int, action, detail string) string {
	if chat.IsChannel() {
		s.modlog(chat.ID, userID, action, "skipped_not_applicable", detail)
		return ""
	}
	if err := s.guardAutoTarget(ctx, chat, userID); err != nil {
		s.modlog(chat.ID, userID, action, "skipped_unavailable", err.Error())
		return ""
	}
	bot, err := s.tg.GetChatMember(ctx, chat.ID, s.bot.ID)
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
		until := time.Now().Add(time.Duration(clampMuteMinutes(0)) * time.Minute).Unix()
		if err := s.applyMute(ctx, chat.ID, userID, until); err != nil {
			s.modlog(chat.ID, userID, action, "skipped_api", "禁言接口失败，没有改用其他处罚")
			return ""
		}
		if bot.Flags().CanDeleteMessages && messageID != 0 {
			_ = s.tg.DeleteMessage(ctx, chat.ID, messageID)
		}
		s.modlog(chat.ID, userID, action, "punished_mute", detail)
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
	default:
		return ""
	}
}

func (s *Service) guardAutoTarget(ctx context.Context, chat model.Chat, target int64) error {
	if target == 0 {
		return bad("没有指定成员")
	}
	if target == s.bot.ID {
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
