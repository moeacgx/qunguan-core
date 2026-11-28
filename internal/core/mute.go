package core

import (
	"context"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

func ownsMute(lock model.MuteLock, m tg.ChatMember) bool {
	return m.Status == "restricted" && restrictedMemberPresent(m) &&
		m.UntilDate == lock.AppliedUntil && permsOfMember(m) == model.ClosedPermissions()
}

func (s *Service) applyMute(ctx context.Context, chatID, target, until int64) error {
	s.muteMu.Lock()
	defer s.muteMu.Unlock()
	m, err := s.tg.GetChatMember(ctx, chatID, target)
	if err != nil || (m.Status != "member" && !(m.Status == "restricted" && restrictedMemberPresent(m))) {
		return denied("无法确认目标成员，未执行")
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
	if m.Status == "restricted" {
		if permsOfMember(m) == model.ClosedPermissions() && (m.UntilDate == 0 || m.UntilDate >= until) {
			return nil
		}
		until = max(until, m.UntilDate)
	}
	lock.AppliedUntil = until
	// Persist before calling Telegram: a lost response must not discard the snapshot.
	if err := s.store.SetMuteLock(chatID, target, lock); err != nil {
		return bad("无法保存禁言前的权限，未执行")
	}
	if err := s.tg.RestrictChatMember(ctx, chatID, target, model.ClosedPermissions(), until); err != nil {
		// If Telegram confirms the older owned mute is still active, keep its snapshot usable.
		if owned {
			if current, lookupErr := s.tg.GetChatMember(ctx, chatID, target); lookupErr == nil && ownsMute(previous, current) {
				_ = s.store.SetMuteLock(chatID, target, previous)
			}
		}
		return bad("禁言接口失败，没有改用其他处罚")
	}
	return nil
}

func (s *Service) releaseMute(ctx context.Context, chatID, target int64, configured model.Permissions) error {
	s.muteMu.Lock()
	defer s.muteMu.Unlock()
	m, err := s.tg.GetChatMember(ctx, chatID, target)
	if err != nil {
		return denied("无法确认目标成员，未执行")
	}
	if m.Status == "member" {
		return nil
	}
	lock, known := s.store.MuteLock(chatID, target)
	if !known || !ownsMute(lock, m) {
		return bad("当前限制不是本机器人记录的禁言，不放宽")
	}
	chat, err := s.tg.GetChat(ctx, chatID)
	if err != nil || chat.Permissions == nil {
		return bad("读不到当前群权限，不放宽")
	}
	perms := andPerms(configured, *chat.Permissions)
	var until int64
	if lock.PriorRestricted {
		remaining := lock.PriorUntil - time.Now().Unix()
		if lock.PriorUntil == 0 || remaining > 0 {
			if lock.PriorUntil != 0 && remaining < 40 {
				return bad("原限制即将到期，暂不恢复，以免 Telegram 改成永久")
			}
			perms, until = andPerms(perms, lock.PriorPerms), lock.PriorUntil
		}
	}
	if err := s.tg.RestrictChatMember(ctx, chatID, target, perms, until); err != nil {
		return bad("解除限制失败")
	}
	if err := s.store.SetMuteLock(chatID, target, model.MuteLock{}); err != nil {
		return bad("限制已恢复，但清除禁言记录失败")
	}
	return nil
}
