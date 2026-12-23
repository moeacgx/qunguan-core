package core

import (
	"context"
	"fmt"
	"strings"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

const rateLimitSeenTTL = 24 * time.Hour

func rateWindowText(seconds int64) string {
	switch {
	case seconds%3600 == 0:
		return fmt.Sprintf("%d 小时", seconds/3600)
	case seconds%60 == 0:
		return fmt.Sprintf("%d 分钟", seconds/60)
	default:
		return fmt.Sprintf("%d 秒", seconds)
	}
}

type rateLimitKey struct {
	chatID int64
	userID int64
}

type rateLimitMessage struct {
	expiresAt time.Time
}

type rateLimitState struct {
	configFingerprint string
	lastMessageID     int
	lastActivity      time.Time
	messages          []rateLimitMessage
	lastNotice        time.Time
	noticePending     bool
	pendingNoticeAt   time.Time
}

type rateLimitDecision struct {
	duplicate bool
	exceeded  bool
	notify    bool
	key       rateLimitKey
	noticeAt  time.Time
}

type rateWindowConfig struct {
	Enabled       bool  `json:"enabled"`
	WindowSeconds int64 `json:"window_seconds"`
	MaxMessages   int   `json:"max_messages"`
}

func validateRateLimit(value model.RateLimit) error {
	if value.WindowSeconds < 1 || value.WindowSeconds > model.MaxRateLimitWindowSeconds {
		return bad("限速时段需为正整数秒数")
	}
	if value.MaxMessages < 1 {
		return bad("限速条数需为正整数")
	}
	switch value.Action {
	case "delete", "kick", "ban":
	case "mute":
		if value.MuteMinutes < 1 || value.MuteMinutes > model.MaxMuteMinutes {
			return bad("限速禁言时长需为 1 到 40000 分钟")
		}
	default:
		return bad("请选择有效的限速处置方式")
	}
	if value.ReminderDeleteSec < 0 || value.ReminderDeleteSec > 86400 {
		return bad("限速提醒保留时间需为 0 到 86400 秒")
	}
	return nil
}

func (s *Service) consumeRateLimit(now time.Time, chatID, userID int64, messageID int, cfg model.RateLimit) rateLimitDecision {
	key := rateLimitKey{chatID: chatID, userID: userID}
	fingerprint := settingsFingerprint(rateWindowConfig{
		Enabled: cfg.Enabled, WindowSeconds: cfg.WindowSeconds, MaxMessages: cfg.MaxMessages,
	})
	s.rateLimitMu.Lock()
	defer s.rateLimitMu.Unlock()
	if s.rateLimit == nil {
		s.rateLimit = make(map[rateLimitKey]*rateLimitState)
	}
	state := s.rateLimit[key]
	if state == nil {
		state = &rateLimitState{}
		s.rateLimit[key] = state
	}
	if state.configFingerprint != fingerprint {
		state.configFingerprint = fingerprint
		state.messages = nil
		state.lastNotice = time.Time{}
		state.noticePending = false
		state.pendingNoticeAt = time.Time{}
	}
	if messageID <= state.lastMessageID {
		return rateLimitDecision{duplicate: true, key: key}
	}
	state.lastMessageID = messageID
	state.lastActivity = now
	for len(state.messages) > 0 && !now.Before(state.messages[0].expiresAt) {
		state.messages[0] = rateLimitMessage{}
		state.messages = state.messages[1:]
	}
	decision := rateLimitDecision{key: key}
	if len(state.messages) >= cfg.MaxMessages {
		decision.exceeded = true
		window := time.Duration(cfg.WindowSeconds) * time.Second
		if cfg.Notify && !state.noticePending && (state.lastNotice.IsZero() || now.Sub(state.lastNotice) >= window) {
			state.noticePending = true
			state.pendingNoticeAt = now
			decision.notify = true
			decision.noticeAt = now
		}
		return decision
	}
	state.messages = append(state.messages, rateLimitMessage{expiresAt: now.Add(time.Duration(cfg.WindowSeconds) * time.Second)})
	return decision
}

func (s *Service) finishRateLimitNotice(decision rateLimitDecision, sent bool) {
	s.rateLimitMu.Lock()
	defer s.rateLimitMu.Unlock()
	state := s.rateLimit[decision.key]
	if state == nil || !state.noticePending || !state.pendingNoticeAt.Equal(decision.noticeAt) {
		return
	}
	state.noticePending = false
	state.pendingNoticeAt = time.Time{}
	if sent {
		state.lastNotice = decision.noticeAt
	}
}

func (s *Service) pruneRateLimits(ctx context.Context) {
	if ctx.Err() != nil {
		return
	}
	now := time.Now()
	s.rateLimitMu.Lock()
	defer s.rateLimitMu.Unlock()
	for key, state := range s.rateLimit {
		for len(state.messages) > 0 && !now.Before(state.messages[0].expiresAt) {
			state.messages[0] = rateLimitMessage{}
			state.messages = state.messages[1:]
		}
		if len(state.messages) == 0 && !state.noticePending && now.Sub(state.lastActivity) >= rateLimitSeenTTL {
			delete(s.rateLimit, key)
		}
	}
}

func (s *Service) enforceRateLimit(ctx context.Context, m *tg.Message, cfg model.RateLimit, decision rateLimitDecision) {
	chat, ok := s.store.Chat(m.Chat.ID)
	if !ok || chat.Removed {
		s.finishRateLimitNotice(decision, false)
		return
	}
	detail := fmt.Sprintf("发言限速：每人 %s 最多 %d 条", rateWindowText(cfg.WindowSeconds), cfg.MaxMessages)
	if err := s.guardAutoTarget(ctx, chat, m.From.ID); err != nil {
		s.modlog(chat.ID, m.From.ID, "rate_limit", "skipped_unavailable", err.Error()+"。"+detail)
		s.notifyRateLimit(ctx, m, cfg, decision, "目标身份或权限无法确认，未执行超限处置。")
		return
	}
	bot, err := s.tg.GetChatMember(ctx, chat.ID, s.botIdentity().ID)
	if err != nil {
		s.modlog(chat.ID, m.From.ID, "rate_limit", "skipped_unavailable", "无法确认机器人权限，未执行超限处置。"+detail)
		s.notifyRateLimit(ctx, m, cfg, decision, "无法确认机器人权限，未执行超限处置。")
		return
	}
	deleted, extra := s.deleteAndPenalize(ctx, chat, m, bot, verdict{action: cfg.Action, minutes: cfg.MuteMinutes}, detail)
	message := rateLimitResultText(deleted, cfg.Action, extra)
	outcome := "partial"
	if !extra.partial && deleted && (cfg.Action == "delete" || extra.action != "") {
		outcome = "punished"
	} else if !deleted && extra.action == "" {
		outcome = "skipped_api"
	}
	s.modlog(chat.ID, m.From.ID, "rate_limit", outcome, message+detail)
	if extra.action == "ban" {
		if decision.notify {
			note := "已删除超限消息"
			if !deleted {
				note = "超限消息删除失败"
			}
			sent := s.notifyBanWith(ctx, chat.ID, m.From.ID, publicBanReason(detail), cfg.ReminderDeleteSec, note)
			s.finishRateLimitNotice(decision, sent)
		}
		return
	}
	s.notifyRateLimit(ctx, m, cfg, decision, message)
}

// 限速和复读都先删本条消息，附加处罚单独核验权限并记录执行结果。
func (s *Service) deleteAndPenalize(ctx context.Context, chat model.Chat, m *tg.Message, bot tg.ChatMember, v verdict, detail string) (bool, ratePenaltyResult) {
	deleted := false
	if !bot.Flags().CanDeleteMessages {
		s.modlog(chat.ID, m.From.ID, "delete", "skipped_no_bot_permission", "机器人没有删除消息权限。"+detail)
	} else if err := s.tg.DeleteMessage(ctx, chat.ID, m.MessageID); err != nil {
		s.modlog(chat.ID, m.From.ID, "delete", "skipped_api", "消息删除失败。"+detail)
	} else {
		deleted = true
		s.modlog(chat.ID, m.From.ID, "delete", "punished_delete", detail)
	}
	switch v.action {
	case "mute", "permanent", "ban", "kick":
		return deleted, s.penalizeWithBotResult(ctx, chat, m.From.ID, 0, v, detail, bot)
	}
	return deleted, ratePenaltyResult{}
}

func rateLimitResultText(deleted bool, action string, extra ratePenaltyResult) string {
	var parts []string
	if deleted {
		parts = append(parts, "已删除超限消息")
	} else {
		parts = append(parts, "超限消息删除失败")
	}
	if action == "delete" && deleted {
		parts = append(parts, "仅删除，无附加处罚")
	}
	if extra.message != "" {
		parts = append(parts, extra.message)
	}
	return strings.Join(parts, "，") + "。"
}

func (s *Service) notifyRateLimit(ctx context.Context, m *tg.Message, cfg model.RateLimit, decision rateLimitDecision, result string) {
	if !decision.notify {
		return
	}
	body := fmt.Sprintf("%s 每人 %s 最多发 %d 条，%s", mention(*m.From), rateWindowText(cfg.WindowSeconds), cfg.MaxMessages, strings.TrimSpace(result))
	s.finishRateLimitNotice(decision, s.sendModerationNotice(ctx, m.Chat.ID, body, cfg.ReminderDeleteSec))
}
