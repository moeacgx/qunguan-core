package store

import (
	"errors"
	"time"

	"qunguan/internal/model"
)

func (s *Store) SuspendUnavailableTurnstile(unavailable func(model.Settings) bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	checked := make(map[int64]bool)
	changed := false
	for _, v := range s.st.Verify {
		if v.Type != "turnstile" || v.Status != "pending" || v.RecoveryBlocked || !v.RecheckAt.IsZero() {
			continue
		}
		if _, ok := checked[v.ChatID]; !ok {
			st := s.st.Settings[v.ChatID]
			checked[v.ChatID] = st == nil || unavailable(*st)
		}
		if checked[v.ChatID] {
			v.RecheckAt = time.Now().UTC()
			changed = true
		}
	}
	if !changed {
		return nil
	}
	return s.persist()
}

// 原子修改单条验证记录。写盘失败时回滚，避免产生仅在内存中有效的授权。
func (s *Store) ChangeVerification(id string, change func(*model.Verification) error) error {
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

// 新的成员处罚覆盖待验证和已发出的复活资格。
func (s *Store) BlockRecovery(chat, user int64) error {
	return s.blockRecoveries(chat, user, false)
}

// 机器人失去管理权期间暂停验证，已经发出的游戏资格永久失效。
func (s *Store) SuspendChatVerifications(chat int64) error {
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
		if allMembers && (v.Status == "pending" || v.Status == "passed_waiting_restore") {
			v.RecheckAt = time.Now().UTC()
			changed = true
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
