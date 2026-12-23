package store

import (
	"errors"
	"sort"
	"time"

	"qunguan/internal/model"
)

// 零表示只读平台配置。平台首次接管前，旧群仍使用各自原有的小组件。
func (st *State) turnstileConfig(chatID int64) model.TurnstileConfig {
	if chatID == 0 || st.TurnstileConfig.Revision != 0 {
		return st.TurnstileConfig
	}
	group := st.Settings[chatID]
	if group == nil {
		return model.TurnstileConfig{}
	}
	return model.TurnstileConfig{
		LegacyChatID: chatID, SiteKey: group.TurnstileSiteKey,
		Sealed: group.TurnstileSealed, Rejected: group.TurnstileRejected,
	}
}

func (s *Store) TurnstileConfig(chatID int64) model.TurnstileConfig {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st.turnstileConfig(chatID)
}

var ErrTurnstileChanged = errors.New("人机验证设置已更新，请重新读取后保存")

func (s *Store) PutTurnstileConfig(siteKey, sealed string, revision uint64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	previous := s.st.TurnstileConfig
	if previous.Revision != revision {
		return ErrTurnstileChanged
	}
	s.st.TurnstileConfig = model.TurnstileConfig{SiteKey: siteKey, Sealed: sealed, Revision: revision + 1}
	checks := s.suspendTurnstileLocked(0, time.Now().UTC())
	if err := s.persist(); err != nil {
		s.st.TurnstileConfig = previous
		for v, recheck := range checks {
			v.RecheckAt = recheck
		}
		return err
	}
	return nil
}

// 拒绝响应只能暂停它使用的那一版配置，旧请求不能影响刚保存的密钥。
func (s *Store) RejectTurnstileSecret(expected model.TurnstileConfig) (bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if expected.Sealed == "" || expected.Rejected || s.st.turnstileConfig(expected.LegacyChatID) != expected {
		return false, nil
	}
	now := time.Now().UTC()
	if expected.LegacyChatID == 0 {
		s.st.TurnstileConfig.Rejected = true
		s.st.TurnstileConfig.Revision++
	} else {
		group := s.st.Settings[expected.LegacyChatID]
		group.TurnstileRejected = true
		group.UpdatedAt = now
	}
	s.suspendTurnstileLocked(expected.LegacyChatID, now)
	// 即使持久化暂时失败，也不能在本进程继续按过期处理。
	return true, s.persist()
}

// 密钥变更后废弃旧倒计时。保存新配置失败时调用者用返回值恢复原复查时间。
func (s *Store) suspendTurnstileLocked(chatID int64, now time.Time) map[*model.Verification]time.Time {
	previous := make(map[*model.Verification]time.Time)
	for _, v := range s.st.Verify {
		if (chatID == 0 || v.ChatID == chatID) && v.Type == "turnstile" && v.Status == "pending" && !v.RecoveryBlocked {
			previous[v] = v.RecheckAt
			v.RecheckAt = now
		}
	}
	return previous
}

func (s *Store) SuspendUnavailableTurnstile(unavailable func(model.TurnstileConfig) bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	checked := make(map[int64]bool)
	changed := false
	for _, v := range s.st.Verify {
		if v.Type != "turnstile" || v.Status != "pending" || v.RecoveryBlocked || !v.RecheckAt.IsZero() {
			continue
		}
		if _, ok := checked[v.ChatID]; !ok {
			checked[v.ChatID] = s.st.Settings[v.ChatID] == nil || unavailable(s.st.turnstileConfig(v.ChatID))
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

// 后台任务读取快照后会释放锁查询 Telegram。按原消息、期限和限制来源核对是否仍是同一轮。
func SameVerification(v, expected model.Verification) bool {
	if v.FailPenalty != expected.FailPenalty && (v.FailPenalty == nil || expected.FailPenalty == nil || *v.FailPenalty != *expected.FailPenalty) {
		return false
	}
	return v.ID == expected.ID && v.Status == expected.Status && v.Type == expected.Type &&
		v.ChatID == expected.ChatID && v.UserID == expected.UserID && v.VerifyBot == expected.VerifyBot &&
		v.PrivateOnly == expected.PrivateOnly && v.Answer == expected.Answer && v.MaxAttempts == expected.MaxAttempts &&
		v.MessageID == expected.MessageID && v.PrivateMessageID == expected.PrivateMessageID &&
		v.PriorKnown == expected.PriorKnown && v.PriorRestricted == expected.PriorRestricted &&
		v.PriorUntil == expected.PriorUntil && v.PriorPerms == expected.PriorPerms &&
		v.NewMemberMuted == expected.NewMemberMuted && v.FailAction == expected.FailAction &&
		v.Attempts == expected.Attempts && v.AppliedUntil == expected.AppliedUntil && v.AppliedPermanent == expected.AppliedPermanent &&
		v.RecoveryBlocked == expected.RecoveryBlocked && v.RecheckAt.Equal(expected.RecheckAt) &&
		v.RestoreFailedAt.Equal(expected.RestoreFailedAt) && v.RestoreNoticeID == expected.RestoreNoticeID &&
		v.ExpiresAt.Equal(expected.ExpiresAt)
}

var ErrVerificationChanged = errors.New("验证记录已变化")

func (s *Store) ChangeCurrentVerification(expected model.Verification, change func(*model.Verification) error) error {
	return s.ChangeVerification(expected.ID, func(current *model.Verification) error {
		if !SameVerification(*current, expected) {
			return ErrVerificationChanged
		}
		return change(current)
	})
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
		if v.ChatID != chat || !allMembers && v.UserID != user {
			continue
		}
		if !allMembers && v.PrivateNotice != "" {
			v.PrivateNotice = ""
			changed = true
		}
		if v.RecoveryBlocked {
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
		if v.PrivateNotice != "" {
			v.PrivateNotice = ""
		}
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

// RestoringVerification 返回该成员已通过但尚未确认解限的记录，用于白名单等放行路径完成恢复。
func (s *Store) RestoringVerification(chatID, userID int64) (model.Verification, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.st.Verify {
		if v.ChatID == chatID && v.UserID == userID && v.Status == "passed_waiting_restore" {
			return *v, true
		}
	}
	return model.Verification{}, false
}

// RevokeRecoveryEligibility 只撤销旧的失败/超时复活资格，不触碰仍待验证或待恢复的记录。
func (s *Store) RevokeRecoveryEligibility(chatID, userID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	changed := false
	for _, v := range s.st.Verify {
		if v.ChatID != chatID || v.UserID != userID {
			continue
		}
		if v.Status == "pending" || v.Status == "passed_waiting_restore" {
			continue
		}
		if v.PrivateNotice != "" {
			v.PrivateNotice = ""
			changed = true
		}
		if v.RecoveryBlocked {
			continue
		}
		if v.RecoveryKind == "" && v.Status != "failed" && v.Status != "timeout" {
			continue
		}
		v.RecoveryBlocked = true
		changed = true
	}
	if changed {
		return s.persist()
	}
	return nil
}

// SetPrivateNotice 为尚未建立私聊的成员暂存验证结果，等待其下次私聊时补发。
func (s *Store) SetPrivateNotice(id, text string) error {
	if id == "" || text == "" {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.st.Verify[id]
	if v == nil {
		return nil
	}
	previous := v.PrivateNotice
	v.PrivateNotice = text
	if err := s.persist(); err != nil {
		v.PrivateNotice = previous
		return err
	}
	return nil
}

func (s *Store) PrivateNotices(user int64) []model.Verification {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []model.Verification
	for _, v := range s.st.Verify {
		if v.UserID == user && v.PrivateNotice != "" {
			out = append(out, *v)
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].ExpiresAt.Equal(out[j].ExpiresAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].ExpiresAt.Before(out[j].ExpiresAt)
	})
	return out
}

// LatestVerifyPenalty 返回该成员本群最新一条仍有效、未转人工的验证失败或超时记录。
func (s *Store) LatestVerifyPenalty(bot, chatID, userID int64) (model.Verification, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var best model.Verification
	found := false
	for _, v := range s.st.Verify {
		if v.ChatID != chatID || v.UserID != userID || v.Type == "" || v.RecoveryBlocked {
			continue
		}
		if v.VerifyBot != 0 && v.VerifyBot != bot {
			continue
		}
		if v.Status != "failed" && v.Status != "timeout" {
			continue
		}
		if !found || v.ExpiresAt.After(best.ExpiresAt) || v.ExpiresAt.Equal(best.ExpiresAt) && v.ID > best.ID {
			best = *v
			found = true
		}
	}
	return best, found
}

func (s *Store) ClearPrivateNotice(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.st.Verify[id]
	if v == nil || v.PrivateNotice == "" {
		return nil
	}
	previous := v.PrivateNotice
	v.PrivateNotice = ""
	if err := s.persist(); err != nil {
		v.PrivateNotice = previous
		return err
	}
	return nil
}

// MergeNewMemberMuteIntoRestore 原子合并待恢复验证与新成员禁言锁，写盘失败时两者一起回滚。
func (s *Store) MergeNewMemberMuteIntoRestore(id string, chatID, userID, until int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.st.Verify[id]
	if v == nil || v.Status != "passed_waiting_restore" || v.ChatID != chatID || v.UserID != userID {
		return errors.New("验证恢复状态已变化")
	}
	if !v.PriorKnown {
		return errors.New("没有验证前的权限记录，不合并新成员禁言")
	}
	prevVerify := *v
	key := adminKey(chatID, userID)
	prevLock, hadLock := s.st.Mutes[key]
	v.PriorRestricted = true
	v.PriorPerms = model.ClosedPermissions()
	v.PriorUntil = until
	v.NewMemberMuted = true
	s.st.Mutes[key] = model.MuteLock{
		AppliedUntil: until, Permanent: until == 0, NewMember: true,
		PriorRestricted: prevVerify.PriorRestricted, PriorPerms: prevVerify.PriorPerms, PriorUntil: prevVerify.PriorUntil,
	}
	if err := s.persist(); err != nil {
		*v = prevVerify
		if hadLock {
			s.st.Mutes[key] = prevLock
		} else {
			delete(s.st.Mutes, key)
		}
		return err
	}
	return nil
}

// 仅匹配仍在当前成员身上的验证锁，不能把其他禁言当成验证。
func (s *Store) VerificationLock(chat, user, until int64) (model.Verification, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, v := range s.st.Verify {
		if v.ChatID == chat && v.UserID == user && v.PriorKnown && v.AppliedUntil == until && (until > 0 || v.AppliedPermanent) && (v.Status == "pending" || v.Status == "passed_waiting_restore" || v.Status == "failed" || v.Status == "timeout") {
			return *v, true
		}
	}
	return model.Verification{}, false
}
