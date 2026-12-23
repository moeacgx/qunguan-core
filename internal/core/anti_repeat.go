package core

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/repeat"
	"qunguan/internal/tg"
)

func validateAntiRepeat(cfg model.AntiRepeat) error {
	if !validRuleChoice(cfg.Mode, "exact", "smart", "similar") {
		return bad("请选择有效的复读匹配方式")
	}
	if cfg.MinLength < 1 || cfg.MinLength > 4096 {
		return bad("最短有效字数需为 1 到 4096")
	}
	if cfg.Similarity < 70 || cfg.Similarity > 99 {
		return bad("相似度需为 70 到 99 的整数百分比")
	}
	if cfg.Enabled && !cfg.Self.Enabled && !cfg.Cross.Enabled {
		return bad("请至少开启一种重发检测，或关闭阻止复读机")
	}
	for _, r := range []model.RepeatRule{cfg.Self, cfg.Cross} {
		if r.IntervalMinutes < 1 || r.IntervalMinutes > 1440 {
			return bad("重发间隔需为 1 到 1440 分钟")
		}
		if r.MuteMinutes < 1 || r.MuteMinutes > model.MaxMuteMinutes {
			return bad("临时禁言需为 1 到 40000 分钟")
		}
		if !validRuleChoice(r.Action, "delete", "warn", "mute", "permanent", "kick", "ban") {
			return bad("请选择有效的复读处罚")
		}
	}
	return nil
}

// 只记录已通过其他审核的发言。编辑事件单独核实身份，且不能提交验证答案。
func (s *Service) checkRepeat(ctx context.Context, m *tg.Message, st model.Settings, member *tg.ChatMember) bool {
	cfg := st.AntiRepeat
	if !cfg.Enabled || !rateLimitMessageEligible(m) || slices.Contains(st.AntiSpam.Allow, m.From.ID) {
		return false
	}
	if validateAntiRepeat(cfg) != nil {
		return false
	}
	chat, ok := s.store.Chat(m.Chat.ID)
	if !ok || !chat.IsGroup() || chat.Removed {
		return false
	}
	if member == nil {
		if m.ReplyToMessage != nil {
			if v, pending := s.store.PendingVerify(chat.ID, m.From.ID); pending && v.MessageID == m.ReplyToMessage.MessageID {
				return false
			}
		}
		live, err := s.tg.GetChatMember(ctx, chat.ID, m.From.ID)
		if err != nil {
			return false
		}
		member = &live
	}
	if member.User.ID != m.From.ID || member.IsManager() || !memberPresent(*member) {
		return false
	}
	decision, err := s.store.Repeats.Check(ctx, m, cfg, time.Now())
	if err != nil {
		slog.Error("复读记录不可用，跳过本次处置", "chat", chat.ID, "err", err)
		return false
	}
	if decision.RetryAt == 0 {
		return decision.Handled
	}
	s.enforceRepeat(ctx, chat, m, cfg, decision)
	return true
}

func (s *Service) enforceRepeat(ctx context.Context, chat model.Chat, m *tg.Message, cfg model.AntiRepeat, d repeat.Decision) {
	user := m.From.ID
	botID := s.botIdentity().ID
	bot, err := s.tg.GetChatMember(ctx, chat.ID, botID)
	if err != nil || bot.User.ID != botID || !bot.IsManager() {
		s.modlog(chat.ID, user, "spam", "skipped_unavailable", "复读处置无法确认机器人权限")
		return
	}
	target, err := s.tg.GetChatMember(ctx, chat.ID, user)
	if err != nil || target.User.ID != user || target.IsManager() || !memberPresent(target) || user == botID {
		s.modlog(chat.ID, user, "spam", "skipped_unavailable", "复读处置无法确认普通成员身份")
		return
	}
	current := s.store.Settings(chat.ID)
	if current.AntiRepeat != cfg || slices.Contains(current.AntiSpam.Allow, user) {
		return
	}
	scope := "跨账号"
	if d.Self {
		scope = "同账号"
	}
	detail := "反垃圾：" + scope + "重复发布，间隔 " + rateWindowText(int64(d.Rule.IntervalMinutes)*60)
	deleted, extra := s.deleteAndPenalize(ctx, chat, m, bot, verdict{action: d.Rule.Action, minutes: d.Rule.MuteMinutes}, detail)
	if !d.Notify {
		return
	}
	if d.Rule.Action == "ban" && extra.action == "ban" {
		note := "已删除本条消息"
		if !deleted {
			note = "本条消息删除失败"
		}
		s.notifyBanWith(ctx, chat.ID, user, publicBanReason(detail), 30, note)
		return
	}
	result := "已删除本条消息"
	if !deleted {
		result = "本条消息删除失败"
	}
	if extra.message != "" {
		result += "，" + extra.message
	}
	if d.Rule.Action == "warn" {
		result += "，请勿重复发布"
	}
	body := fmt.Sprintf("🚫 %s %s重复发布。%s。", mention(*m.From), scope, result)
	if wait := d.RetryAt - time.Now().Unix(); wait > 0 {
		body += "\n本条内容的重发间隔还剩 " + rateWindowText((wait+59)/60*60) + "。"
	}
	if s.sendModerationNotice(ctx, chat.ID, body, 30) && d.Rule.Action == "warn" {
		s.modlog(chat.ID, user, "spam", "warned", detail)
	}
}
