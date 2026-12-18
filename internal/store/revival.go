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

// 新的处罚覆盖待验证和已发出的复活资格。封禁来源不明时按不可恢复处理。
func (s *Store) BlockRecovery(chat, user int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	var changed []*model.Verification
	for _, v := range s.st.Verify {
		if v.ChatID != chat || v.UserID != user || v.RecoveryBlocked {
			continue
		}
		if v.RecoveryKind == "" && v.Status != "pending" && v.Status != "passed_waiting_restore" && v.Status != "failed" && v.Status != "timeout" {
			continue
		}
		v.RecoveryBlocked = true
		changed = append(changed, v)
	}
	if len(changed) == 0 {
		return nil
	}
	if err := s.persist(); err != nil {
		for _, v := range changed {
			v.RecoveryBlocked = false
		}
		return err
	}
	return nil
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
