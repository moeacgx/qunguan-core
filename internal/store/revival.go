package store

import (
	"errors"
	"time"

	"qunguan/internal/model"
)

// 只更新当前验证的复活字段。写盘失败时回滚，避免产生仅在内存中有效的授权。
func (s *Store) ChangeRecovery(id string, change func(*model.Verification) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.st.Verify[id]
	if v == nil {
		return errors.New("验证记录不存在")
	}
	next := *v
	if err := change(&next); err != nil {
		return err
	}
	previous := *v
	*v = next
	if err := s.persist(); err != nil {
		*v = previous
		return err
	}
	return nil
}

// 新的处罚覆盖待验证和已发出的复活资格。机器人失去管理权时，整群的来源都需要重新确认。
func (s *Store) BlockRecovery(chat, user int64) error {
	return s.blockRecoveries(chat, user, false)
}

func (s *Store) BlockChatRecoveries(chat int64) error {
	return s.blockRecoveries(chat, 0, true)
}

func (s *Store) blockRecoveries(chat, user int64, allMembers bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for _, v := range s.st.Verify {
		if v.ChatID != chat || !allMembers && v.UserID != user || v.RecoveryBlocked {
			continue
		}
		if v.RecoveryKind == "" && v.Status != "pending" && v.Status != "passed_waiting_restore" && v.Status != "failed" && v.Status != "timeout" {
			continue
		}
		v.RecoveryBlocked = true
		changed = true
	}
	if !changed {
		return nil
	}
	// 外部管理员的操作已经生效。即使写盘失败，也必须在本进程内拒绝解限。
	return s.persist()
}

func (s *Store) Recoveries(bot, user int64) []model.Verification {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now().Unix()
	var records []model.Verification
	for _, v := range s.st.Verify {
		if v.UserID == user && v.RecoveryBot == bot && v.RecoveryKind != "" && !v.RecoveryBlocked && v.RecoveryExpires > now && (v.Status == "failed" || v.Status == "timeout") {
			records = append(records, *v)
		}
	}
	return records
}

// 仅匹配仍在当前成员身上的验证锁，不能把其他禁言当成验证。
func (s *Store) VerificationLock(chat, user, until int64) (model.Verification, bool) {
	if until <= 0 {
		return model.Verification{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.st.Verify {
		if v.ChatID == chat && v.UserID == user && v.PriorKnown && v.AppliedUntil == until && (v.Status == "pending" || v.Status == "passed_waiting_restore" || v.Status == "failed" || v.Status == "timeout") {
			return *v, true
		}
	}
	return model.Verification{}, false
}
