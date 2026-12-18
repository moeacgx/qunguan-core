package core

import (
	"context"
	"log/slog"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

// 迁移后主密钥可能未就绪。轮询和超时任务启动前暂停旧挑战，恢复配置后给成员完整作答时间。
func (s *Service) pauseUnavailableTurnstile() {
	err := s.store.SuspendUnavailableTurnstile(func(st model.Settings) bool {
		status, _ := s.turnstileConfig(st)
		return status.Problem != ""
	})
	if err != nil {
		slog.Error("Turnstile 暂停状态保存失败，请检查数据文件写入权限")
	}
}

func (s *Service) verificationProblem(v model.Verification, st model.Settings) string {
	if v.Status != "pending" {
		return ""
	}
	if v.PrivateOnly && s.botUsername() == "" {
		return "请核对机器人的私聊用户名。"
	}
	if v.Type == "turnstile" {
		status, _ := s.turnstileConfig(st)
		return status.Problem
	}
	return ""
}

func (s *Service) reportVerifyPause(ctx context.Context, v model.Verification, reason string) {
	s.modlog(v.ChatID, v.UserID, "verify", "paused", reason)
	s.notice(ctx, v.ChatID, "result", "成员 "+itoa(v.UserID)+" 的入群验证已暂停。请管理员核对机器人权限和小程序设置，恢复后将自动复查。")
}

// 调用时持有 mu、revivalMu。故障期间只延后检查，不消耗答题机会或触发失败处罚。
func (s *Service) pauseVerification(ctx context.Context, v model.Verification, reason string) {
	if !v.RecheckAt.IsZero() {
		return
	}
	err := s.store.ChangeVerification(v.ID, func(current *model.Verification) error {
		current.RecheckAt = time.Now().Add(15 * time.Second)
		return nil
	})
	if err != nil {
		s.modlog(v.ChatID, v.UserID, "verify", "save_failed", "验证暂停状态保存失败，请管理员核对。")
	}
	s.reportVerifyPause(ctx, v, reason)
}

func (s *Service) manualVerification(ctx context.Context, v model.Verification, reason string) {
	err := s.store.ChangeVerification(v.ID, func(current *model.Verification) error {
		current.Status = "manual_review"
		current.RecoveryBlocked = true
		return nil
	})
	if err != nil {
		s.modlog(v.ChatID, v.UserID, "verify", "save_failed", "转人工状态保存失败")
		return
	}
	s.clearVerificationPrompt(v)
	s.modlog(v.ChatID, v.UserID, "verify", "manual_review", reason)
	s.notice(ctx, v.ChatID, "result", "成员 "+itoa(v.UserID)+" 的验证已转人工。"+esc(reason)+"请管理员核对当前限制。")
}

// 重新核对机器人、群、成员和验证锁。只在原锁仍然有效时恢复倒计时或执行延迟恢复。
func (s *Service) processDueVerification(ctx context.Context, id string) {
	s.revivalMu.Lock()
	defer s.revivalMu.Unlock()
	v, ok := s.store.Verify(id)
	if !ok || v.Status != "pending" && v.Status != verifyRestoreWaiting {
		return
	}
	if v.RecoveryBlocked {
		s.manualVerification(ctx, v, "原验证身份或限制来源已变化。")
		return
	}
	st := s.store.Settings(v.ChatID)
	if problem := s.verificationProblem(v, st); problem != "" {
		s.pauseVerification(ctx, v, problem)
		return
	}
	user, valid := s.checkVerifyLock(ctx, v)
	if !valid {
		return
	}
	if v.RecheckAt.IsZero() && v.Status == "pending" {
		if claimed, ok := s.store.ClaimVerify(id, "timeout"); ok {
			s.applyVerifyFailLocked(ctx, claimed, "timeout")
		}
		return
	}
	if v.Status == verifyRestoreWaiting {
		if remaining := v.PriorUntil - time.Now().Unix(); v.PriorRestricted && remaining > 0 && remaining < 40 {
			return
		}
		_ = s.completeVerifyPass(ctx, v)
		return
	}
	s.resumeChallenge(ctx, v, st, user)
}

func (s *Service) checkVerifyLock(ctx context.Context, v model.Verification) (tg.User, bool) {
	botID := s.botIdentity().ID
	chat, found := s.store.Chat(v.ChatID)
	if !found || v.VerifyBot != 0 && v.VerifyBot != botID || v.Type == "turnstile" && chat.Type != "supergroup" {
		s.manualVerification(ctx, v, "原验证群或机器人身份已变化。")
		return tg.User{}, false
	}
	bot, err := s.tg.GetChatMember(ctx, v.ChatID, botID)
	if chat.Removed || err != nil || bot.User.ID != botID || !bot.IsManager() || !bot.Flags().CanRestrictMembers {
		if v.RecheckAt.IsZero() {
			s.modlog(v.ChatID, v.UserID, "verify", "skipped_no_bot_permission", "等待机器人恢复限制成员权限。")
		}
		s.pauseVerification(ctx, v, "无法确认机器人限制成员权限。")
		return tg.User{}, false
	}
	member, err := s.tg.GetChatMember(ctx, v.ChatID, v.UserID)
	if err != nil {
		s.pauseVerification(ctx, v, "无法查询当前验证限制。")
		return tg.User{}, false
	}
	if !v.PriorKnown || member.User.ID != v.UserID || !stillOurLock(v, member) {
		s.manualVerification(ctx, v, "无法确认原验证锁。")
		return tg.User{}, false
	}
	return member.User, true
}

func (s *Service) resumeChallenge(ctx context.Context, v model.Verification, st model.Settings, user tg.User) {
	if v.TimeoutSec <= 0 {
		v.TimeoutSec = st.VerifyTimeoutSec
		if v.TimeoutSec <= 0 {
			v.TimeoutSec = 60
		}
	}
	// 老版本群内题目没有私聊选项，保留原消息和回调绑定。
	var msg tg.Message
	if v.PrivateOnly {
		var err error
		msg, err = s.sendVerifyEntry(ctx, v, user, st)
		if err != nil || msg.MessageID <= 0 {
			return
		}
	}
	err := s.store.ChangeVerification(v.ID, func(current *model.Verification) error {
		current.RecheckAt = time.Time{}
		current.ExpiresAt = time.Now().Add(time.Duration(v.TimeoutSec) * time.Second)
		if v.PrivateOnly {
			current.MessageID = msg.MessageID
			current.PrivateMessageID = 0
		}
		return nil
	})
	if err != nil {
		s.scheduleCleanup(v.ChatID, msg.MessageID, 0)
		return
	}
	if v.PrivateOnly {
		s.clearVerificationPrompt(v)
	} else {
		s.notice(ctx, v.ChatID, "result", mention(user)+" 入群验证已恢复，请使用原验证消息作答。")
	}
	s.modlog(v.ChatID, v.UserID, "verify", "resumed", "已核对原验证锁，重新计时。")
}
