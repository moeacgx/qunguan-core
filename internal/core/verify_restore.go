package core

import (
	"context"
	"errors"
	"fmt"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

// 群里只显示失败步骤和 Telegram 错误类别，避免转发带请求地址的原始错误。
func verifyPermissionError(step string, err error) error {
	kind, code := tg.ClassifyError(err)
	switch kind {
	case "bot_api":
		if code == 429 {
			return errors.New(step + "（Telegram 请求过于频繁，429）")
		}
		if code == 403 {
			return errors.New(step + "（Telegram 拒绝访问，403）")
		}
		return fmt.Errorf("%s（Telegram 错误码 %d）", step, code)
	case "transport":
		return errors.New(step + "（连接 Telegram 失败）")
	case "response_read", "response_decode", "response_payload":
		return errors.New(step + "（无法读取 Telegram 响应）")
	default:
		return errors.New(step)
	}
}

// 调用方持有 revivalMu。复查时间会在每次失败后顺延，提醒始终从首次失败起算。
func (s *Service) delayVerifyRestore(ctx context.Context, v model.Verification, reason string) {
	now := time.Now().UTC()
	current, err := s.store.DelayVerifyRestore(v, now)
	if err == store.ErrVerificationChanged {
		return
	}
	if err != nil {
		s.modlog(v.ChatID, v.UserID, "verify", "save_failed", "保存权限恢复重试时间失败")
		return
	}
	if v.RestoreFailedAt.IsZero() {
		s.modlog(v.ChatID, v.UserID, "verify", "restore_pending", "验证已通过，等待自动重试。"+reason)
		return
	}
	if current.RestoreNoticeID != 0 || now.Sub(current.RestoreFailedAt) < time.Minute || ctx.Err() != nil {
		return
	}
	if s.store.Settings(v.ChatID).VerifyResultDisabled || !s.verificationStillCurrent(current) {
		return
	}
	text := "⚠️ " + mention(s.verificationUser(v.UserID)) + " 已通过入群验证，1 分钟后仍未确认权限恢复。\n" +
		"原因：" + esc(reason) + "。\n机器人会继续重试，请管理员核对成员权限。"
	var kb *tg.InlineKeyboard
	// 旧记录缺少原机器人身份，无法安全绑定管理员按钮。
	if v.VerifyBot > 0 {
		kb = keyboard(row(btn("🔓 管理员解除验证限制", "vf:"+v.ID+":restore")))
	}
	msg, err := s.tg.SendMessage(ctx, v.ChatID, text, kb)
	if err != nil || msg.MessageID <= 0 {
		return
	}
	// 提醒与验证记录绑定。恢复、转人工或退群时清理按钮。
	if err := s.store.ChangeCurrentVerification(current, func(record *model.Verification) error {
		record.RestoreNoticeID = msg.MessageID
		return nil
	}); err != nil {
		s.scheduleCleanup(v.ChatID, msg.MessageID, 0)
		return
	}
	s.modlog(v.ChatID, v.UserID, "verify", "restore_notice", reason)
}

// 自动复查和管理员按钮共用同一条恢复路径。先查权限，再持锁复核记录和成员限制。
func (s *Service) retryVerifyRestore(ctx context.Context, v model.Verification, actorID int64) error {
	current, ok := s.store.Verify(v.ID)
	if !ok || v.Status != verifyRestoreWaiting || !store.SameVerification(current, v) {
		return bad("本次验证已处理或状态已变化。")
	}
	chat, found := s.store.Chat(v.ChatID)
	if v.RecoveryBlocked || !v.PriorKnown || !found || !chat.IsGroup() ||
		v.VerifyBot != 0 && v.VerifyBot != s.botIdentity().ID || v.Type == "turnstile" && chat.Type != "supergroup" {
		s.manualVerification(ctx, v, "原验证身份或限制来源已变化。")
		return denied("限制来源已变化，请人工核对。")
	}
	if remaining := v.PriorUntil - time.Now().Unix(); v.PriorRestricted && remaining > 0 && remaining < 40 {
		return bad("原有限制即将到期，机器人会在到期后自动恢复。")
	}
	var botErr error
	if actorID == 0 {
		botErr = s.verifyBotPermission(ctx, chat)
	}
	if !s.revivalMu.TryLock() {
		return bad("机器人正在处理成员限制，请稍后再试。")
	}
	defer s.revivalMu.Unlock()
	if botErr != nil {
		s.delayVerifyRestore(ctx, v, botErr.Error())
		return botErr
	}
	if ctx.Err() != nil || !s.verificationStillCurrent(v) {
		return bad("验证状态已变化，请稍后再试。")
	}
	return s.completeVerifyPass(ctx, v)
}

func (s *Service) restoreVerificationByAdmin(ctx context.Context, q *tg.CallbackQuery, id string) error {
	v, ok := s.store.Verify(id)
	if !ok || v.Status != verifyRestoreWaiting || v.RecoveryBlocked || !v.PriorKnown || v.UserID <= 0 ||
		v.RestoreFailedAt.IsZero() || time.Since(v.RestoreFailedAt) < time.Minute || v.RestoreNoticeID <= 0 {
		return bad("本次验证限制已处理或按钮已失效。")
	}
	m := q.Message
	if m == nil || m.Date <= 0 || !model.IsGroupType(m.Chat.Type) || m.Chat.ID != v.ChatID || m.MessageID != v.RestoreNoticeID ||
		v.VerifyBot <= 0 || v.VerifyBot != s.botIdentity().ID || m.From == nil || m.From.ID != v.VerifyBot {
		return denied("请使用原群内机器人发送的解限提醒。")
	}
	if q.From.ID <= 0 || q.From.IsBot || q.From.ID == v.UserID {
		return denied("请由有权限的群管理员操作。")
	}
	// 实时核对操作者和机器人双方的限制成员权限。
	if _, err := s.Access(ctx, q.From.ID, v.ChatID, "restrict"); err != nil {
		return err
	}
	if err := s.retryVerifyRestore(ctx, v, q.From.ID); err != nil {
		return err
	}
	s.modlog(v.ChatID, v.UserID, "verify", "restored_by_admin", "管理员解除验证限制 · "+itoa(q.From.ID))
	return nil
}
