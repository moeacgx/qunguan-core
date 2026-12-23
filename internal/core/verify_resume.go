package core

import (
	"context"
	"log/slog"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

// 迁移后主密钥可能未就绪。轮询和超时任务启动前暂停旧挑战，恢复配置后给成员完整作答时间。
func (s *Service) pauseUnavailableTurnstile() {
	err := s.store.SuspendUnavailableTurnstile(func(cfg model.TurnstileConfig) bool {
		status, _ := s.turnstileConfig(cfg)
		return status.Problem != ""
	})
	if err != nil {
		slog.Error("Turnstile 暂停状态保存失败，请检查数据文件写入权限")
	}
}

func (s *Service) verificationProblem(v model.Verification) string {
	if v.Status != "pending" {
		return ""
	}
	if v.PrivateOnly && s.botUsername() == "" {
		return "请核对机器人的私聊用户名。"
	}
	if v.Type == "arcade" && s.verifyURL() == "" {
		return "小游戏缺少 HTTPS 入口"
	}
	if v.Type == "turnstile" && !s.turnstileAvailable(v.ChatID) {
		return "人机验证暂不可用，恢复后将自动复查。"
	}
	return ""
}

func (s *Service) reportVerifyPause(ctx context.Context, v model.Verification, reason string) {
	s.modlog(v.ChatID, v.UserID, "verify", "paused", reason)
	s.notice(ctx, v.ChatID, "result", "成员 "+itoa(v.UserID)+" 的入群验证已暂停。请管理员核对机器人权限和小程序设置，恢复后将自动复查。")
}

// 远端查询期间验证可能已结束，只暂停仍匹配查询快照的记录。
func (s *Service) pauseVerification(ctx context.Context, v model.Verification, reason string) {
	if !v.RecheckAt.IsZero() {
		return
	}
	err := s.store.ChangeCurrentVerification(v, func(current *model.Verification) error {
		current.RecheckAt = time.Now().Add(15 * time.Second)
		return nil
	})
	if err == store.ErrVerificationChanged {
		return
	}
	if err != nil {
		s.modlog(v.ChatID, v.UserID, "verify", "save_failed", "验证暂停状态保存失败，请管理员核对。")
	}
	s.reportVerifyPause(ctx, v, reason)
}

func (s *Service) manualVerification(ctx context.Context, v model.Verification, reason string) {
	err := s.store.ReviewVerification(v)
	if err == store.ErrVerificationChanged {
		return
	}
	if err != nil {
		s.modlog(v.ChatID, v.UserID, "verify", "save_failed", "转人工状态保存失败")
		return
	}
	s.modlog(v.ChatID, v.UserID, "verify", "manual_review", reason)
	s.notice(ctx, v.ChatID, "result", "成员 "+itoa(v.UserID)+" 的验证已转人工。"+esc(reason)+"请管理员核对当前限制。")
}

// 每条记录独立复查。查询 Telegram 和重新发题期间，其他成员可以继续私聊、答题。
func (s *Service) processDueVerification(ctx context.Context, v model.Verification) {
	if v.Status == verifyRestoreWaiting {
		// 首次恢复也会短暂处于等待状态，跳过正在提交的请求。
		if !s.revivalMu.TryLock() {
			return
		}
		s.revivalMu.Unlock()
		_ = s.retryVerifyRestore(ctx, v, 0)
		return
	}
	current, ok := s.store.Verify(v.ID)
	if !ok || !store.SameVerification(current, v) {
		return
	}
	if v.RecoveryBlocked {
		s.manualVerification(ctx, v, "原验证身份或限制来源已变化。")
		return
	}
	// 管理员已把成员加入白名单：不再重新发题或按超时处罚，直接释放待验证限制。
	if v.Status == "pending" && (v.VerifyBot == 0 || v.VerifyBot == s.botIdentity().ID) && isWhitelisted(s.store.Settings(v.ChatID).Whitelist, v.UserID) {
		if !s.revivalMu.TryLock() {
			return
		}
		if ctx.Err() == nil {
			if _, err := s.releaseVerificationForWhitelistLocked(ctx, v.ChatID, v.UserID); err != nil {
				s.modlog(v.ChatID, v.UserID, "whitelist", "release_failed", err.Error())
			}
		}
		s.revivalMu.Unlock()
		return
	}
	if problem := s.verificationProblem(v); problem != "" {
		s.pauseVerification(ctx, v, problem)
		return
	}
	if v.Status == "pending" && v.RecheckAt.IsZero() && s.turnstile.awaitingResult(v) {
		return
	}
	user, valid := s.checkVerifyLock(ctx, v)
	if !valid || ctx.Err() != nil {
		return
	}
	if v.Status == "pending" && !v.RecheckAt.IsZero() {
		s.resumeChallenge(ctx, v, s.store.Settings(v.ChatID), user)
		return
	}
	// 处罚处理中可能更换了成员限制。锁忙时下一轮重新查询，避免排队后沿用旧的远端状态。
	if !s.revivalMu.TryLock() {
		return
	}
	defer s.revivalMu.Unlock()
	if ctx.Err() != nil || !s.verificationStillCurrent(v) {
		return
	}
	if time.Now().Before(v.ExpiresAt) || s.turnstile.awaitingResult(v) {
		return
	}
	if claimed, ok := s.store.ClaimVerify(v, "timeout"); ok {
		s.applyVerifyFailLocked(ctx, claimed, "timeout")
	}
}

func (s *Service) verificationStillCurrent(v model.Verification) bool {
	current, ok := s.store.Verify(v.ID)
	if !ok || !store.SameVerification(current, v) || current.RecoveryBlocked || v.VerifyBot != 0 && v.VerifyBot != s.botIdentity().ID {
		return false
	}
	chat, ok := s.store.Chat(v.ChatID)
	if !ok || chat.Removed || !chat.IsGroup() {
		return false
	}
	if v.Type != "turnstile" || v.Status == verifyRestoreWaiting {
		return true
	}
	// 平台轮换密钥会更新所有待验证记录的复查时间，前面的快照比较会拒绝旧记录。
	return chat.Type == "supergroup" && s.store.Settings(v.ChatID).ChatID == v.ChatID && s.turnstileAvailable(v.ChatID)
}

func (s *Service) verifyBotPermission(ctx context.Context, chat model.Chat) error {
	if chat.Removed {
		return denied("机器人已离开该群")
	}
	botID := s.botIdentity().ID
	bot, err := s.tg.GetChatMember(ctx, chat.ID, botID)
	if err != nil || botID <= 0 || bot.User.ID != botID {
		return verifyPermissionError("查询机器人管理权限失败", err)
	}
	if !bot.IsManager() || !bot.Flags().CanRestrictMembers {
		return denied("机器人缺少限制成员权限")
	}
	return nil
}

func (s *Service) checkVerifyLock(ctx context.Context, v model.Verification) (tg.User, bool) {
	botID := s.botIdentity().ID
	chat, found := s.store.Chat(v.ChatID)
	if !found || v.VerifyBot != 0 && v.VerifyBot != botID || v.Type == "turnstile" && chat.Type != "supergroup" {
		s.manualVerification(ctx, v, "原验证群或机器人身份已变化。")
		return tg.User{}, false
	}
	if err := s.verifyBotPermission(ctx, chat); err != nil {
		if v.RecheckAt.IsZero() {
			s.modlog(v.ChatID, v.UserID, "verify", "skipped_no_bot_permission", "等待机器人恢复限制成员权限。")
		}
		s.pauseVerification(ctx, v, err.Error())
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
	entrySec := verifyEntryTimeoutSec(st)
	// 老版本群内题目没有私聊选项，保留原消息和回调绑定。
	var msg tg.Message
	if v.PrivateOnly {
		var err error
		entry := v
		entry.TimeoutSec = entrySec
		msg, err = s.sendVerifyEntry(ctx, entry, user, st)
		if err != nil || msg.MessageID <= 0 {
			return
		}
	}
	s.revivalMu.Lock()
	if !s.verificationStillCurrent(v) || ctx.Err() != nil {
		s.revivalMu.Unlock()
		s.scheduleCleanup(v.ChatID, msg.MessageID, 0)
		return
	}
	err := s.store.ChangeCurrentVerification(v, func(current *model.Verification) error {
		current.RecheckAt = time.Time{}
		timeout := v.TimeoutSec
		if v.PrivateOnly {
			timeout = entrySec
		}
		current.ExpiresAt = time.Now().Add(time.Duration(timeout) * time.Second)
		if v.PrivateOnly {
			current.MessageID = msg.MessageID
			current.PrivateMessageID = 0
		}
		return nil
	})
	s.revivalMu.Unlock()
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
