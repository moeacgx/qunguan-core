package core

import (
	"context"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

func ownsMute(lock model.MuteLock, m tg.ChatMember) bool {
	return m.UntilDate == lock.AppliedUntil && fullyRestricted(m)
}

func (s *Service) applyMute(ctx context.Context, chatID, target, until int64) error {
	s.muteMu.Lock()
	defer s.muteMu.Unlock()
	m, err := s.tg.GetChatMember(ctx, chatID, target)
	if err != nil || (m.Status != "member" && !(m.Status == "restricted" && restrictedMemberPresent(m))) {
		return denied("无法确认目标成员，未执行")
	}
	return s.applyMemberMute(ctx, chatID, target, until, m, false)
}

// 调用方持有 muteMu，并已核实目标是当前普通成员。
func (s *Service) applyMemberMute(ctx context.Context, chatID, target, until int64, m tg.ChatMember, newMember bool) error {
	// 验证锁的截止时间或永久标记用于识别来源。新的真实禁言从原始成员权限计算期限。
	if !newMember && m.Status == "restricted" {
		if v, ok := s.store.VerificationLock(chatID, target, m.UntilDate); ok && stillOurLock(v, m) {
			until = mergePriorMute(v, until)
			return s.replaceVerificationMute(ctx, v, until, "")
		}
	}
	previous, known := s.store.MuteLock(chatID, target)
	owned := known && ownsMute(previous, m)
	lock := previous
	if !owned {
		lock = model.MuteLock{PriorRestricted: m.Status == "restricted"}
		if lock.PriorRestricted {
			lock.PriorPerms, lock.PriorUntil = permsOfMember(m), m.UntilDate
		}
	}
	if until > 0 && m.Status == "restricted" {
		if permsOfMember(m) == model.ClosedPermissions() && (m.UntilDate == 0 || m.UntilDate >= until) {
			return nil
		}
		until = max(until, m.UntilDate)
	}
	if until == 0 && m.Status == "restricted" && m.UntilDate == 0 && permsOfMember(m) == model.ClosedPermissions() {
		return nil
	}
	lock.AppliedUntil = until
	lock.VerificationID = ""
	lock.Permanent = until == 0
	lock.NewMember = newMember
	// Persist before calling Telegram: a lost response must not discard the snapshot.
	if err := s.store.SetMuteLock(chatID, target, lock); err != nil {
		return bad("无法保存禁言前的权限，未执行")
	}
	if until > 0 && until-time.Now().Unix() < 40 {
		_ = s.store.SetMuteLock(chatID, target, previous)
		return bad("剩余时间过短，已跳过以免变为永久禁言")
	}
	if err := s.tg.RestrictChatMember(ctx, chatID, target, model.ClosedPermissions(), until); err != nil {
		// 网络错误时以实时状态为准，避免把失败的写入当作自己持有的永久禁言。
		current, lookupErr := s.tg.GetChatMember(ctx, chatID, target)
		if lookupErr == nil && ownsMute(lock, current) {
			return nil
		}
		if lookupErr == nil || lock.Permanent {
			_ = s.store.SetMuteLock(chatID, target, previous)
		}
		return bad("禁言接口失败，没有改用其他处罚")
	}
	return nil
}

func (s *Service) releaseMute(ctx context.Context, chatID, target int64, configured model.Permissions, verificationID string) error {
	s.muteMu.Lock()
	defer s.muteMu.Unlock()
	m, err := s.tg.GetChatMember(ctx, chatID, target)
	if err != nil || m.User.ID != target {
		return denied("无法确认目标成员，未执行")
	}
	if m.Status == "member" && verificationID == "" {
		return nil
	}
	lock, known := s.store.MuteLock(chatID, target)
	if !known || !ownsMute(lock, m) {
		return bad("当前限制不是本机器人记录的禁言，不放宽")
	}
	if verificationID != "" && (lock.VerificationID != verificationID || lock.NewMember || lock.PriorRestricted) {
		return denied("验证禁言已被其他限制覆盖。")
	}
	chat, err := s.tg.GetChat(ctx, chatID)
	if err != nil || chat.Permissions == nil {
		return bad("读不到当前群权限，不放宽")
	}
	remaining := lock.PriorUntil - time.Now().Unix()
	activePrior := lock.PriorRestricted && (lock.PriorUntil == 0 || remaining > 0)
	// 验证失败产生的禁言在复活或管理员解禁后也应回到普通成员状态。
	if lock.VerificationID != "" && !activePrior {
		err = s.liftVerificationRestriction(ctx, chatID, target)
	} else {
		perms := andPerms(configured, *chat.Permissions)
		var until int64
		if activePrior {
			if lock.PriorUntil != 0 && remaining < 40 {
				return bad("原限制即将到期，暂不恢复，以免 Telegram 改成永久")
			}
			perms, until = andPerms(perms, lock.PriorPerms), lock.PriorUntil
		}
		err = s.tg.RestrictChatMember(ctx, chatID, target, perms, until)
	}
	if err != nil {
		return bad("解除限制失败")
	}
	if err := s.store.SetMuteLock(chatID, target, model.MuteLock{}); err != nil {
		return bad("限制已恢复，但清除禁言记录失败")
	}
	return nil
}

// 复活解除验证禁言时，如果新成员禁言仍在有效期内，直接替换回新成员禁言，不先解禁再禁言。
func (s *Service) restoreNewMemberMute(ctx context.Context, v model.Verification, configured model.Permissions) error {
	s.muteMu.Lock()
	defer s.muteMu.Unlock()
	m, err := s.tg.GetChatMember(ctx, v.ChatID, v.UserID)
	if err != nil || m.User.ID != v.UserID {
		return denied("无法确认目标成员，未执行")
	}
	lock, known := s.store.MuteLock(v.ChatID, v.UserID)
	if !known || !ownsMute(lock, m) {
		return bad("当前限制不是本机器人记录的禁言，不放宽")
	}
	if lock.VerificationID != v.ID || lock.NewMember || lock.PriorRestricted {
		return denied("验证禁言已被其他限制覆盖。")
	}
	chat, err := s.tg.GetChat(ctx, v.ChatID)
	if err != nil || chat.Permissions == nil {
		return bad("读不到当前群权限，不放宽")
	}
	targetUntil := v.PriorUntil
	if targetUntil > 0 {
		if now := time.Now().Unix(); targetUntil-now < 40 {
			targetUntil = now + 40
		}
	}
	perms := andPerms(andPerms(configured, *chat.Permissions), v.PriorPerms)
	if err := s.tg.RestrictChatMember(ctx, v.ChatID, v.UserID, perms, targetUntil); err != nil {
		return bad("恢复新成员禁言失败")
	}
	if err := s.store.SetMuteLock(v.ChatID, v.UserID, model.MuteLock{
		AppliedUntil: targetUntil, Permanent: targetUntil == 0, NewMember: true,
	}); err != nil {
		return bad("限制已恢复，但更新禁言记录失败")
	}
	return nil
}

func mergePriorMute(v model.Verification, until int64) int64 {
	if !v.PriorRestricted || until == 0 {
		return until
	}
	if v.PriorUntil == 0 && v.PriorPerms == model.ClosedPermissions() {
		return 0
	}
	return max(until, v.PriorUntil)
}

func (s *Service) replaceVerificationMute(ctx context.Context, v model.Verification, until int64, sourceID string) error {
	previous, _ := s.store.MuteLock(v.ChatID, v.UserID)
	lock := model.MuteLock{AppliedUntil: until, Permanent: until == 0, PriorRestricted: v.PriorRestricted, PriorPerms: v.PriorPerms, PriorUntil: v.PriorUntil}
	lock.VerificationID = sourceID
	if v.NewMemberMuted && previous.NewMember && previous.AppliedUntil == v.PriorUntil {
		lock.PriorPerms, lock.PriorRestricted, lock.PriorUntil = previous.PriorPerms, previous.PriorRestricted, previous.PriorUntil
	}
	if err := s.store.SetMuteLock(v.ChatID, v.UserID, lock); err != nil {
		return bad("无法保存原权限")
	}
	if err := s.tg.RestrictChatMember(ctx, v.ChatID, v.UserID, model.ClosedPermissions(), until); err != nil {
		current, lookupErr := s.tg.GetChatMember(ctx, v.ChatID, v.UserID)
		if lookupErr != nil || !ownsMute(lock, current) {
			if lookupErr == nil {
				_ = s.store.SetMuteLock(v.ChatID, v.UserID, previous)
			}
			return bad("禁言结果待管理员核对")
		}
	}
	return nil
}
