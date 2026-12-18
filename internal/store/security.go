package store

import (
	"encoding/json"
	"errors"
	"maps"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/owner"
)

// 深拷贝凭据，防止 WebAuthn 更新计数器时修改已保存的值。
func (s *Store) Security() owner.Security {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := json.Marshal(s.st.Security)
	if err != nil {
		panic(err)
	}
	var out owner.Security
	if err = json.Unmarshal(data, &out); err != nil {
		panic(err)
	}
	return out
}

// 校验、消耗动态码或恢复码、更新凭据、签发平台会话由同一次落盘完成。
func (s *Store) CommitSecurity(sec owner.Security, session *model.WebSession, keep string, rotate bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	old := s.st.Security
	if old.Revision != sec.Revision {
		return errors.New("安全配置已变化，请重新验证")
	}
	if keep != "" {
		existing := s.st.Sessions[keep]
		if existing == nil || !existing.IsOwner || !time.Now().Before(existing.ExpiresAt) {
			return errors.New("会话已过期")
		}
	}
	before := s.st.Sessions
	after := maps.Clone(before)
	if rotate {
		sec.Revision++
	}
	for id, sess := range after {
		if sess == nil || !time.Now().Before(sess.ExpiresAt) || rotate && sess.IsOwner && id != keep {
			delete(after, id)
		}
	}
	if session != nil {
		dup := *session
		after[session.Token] = &dup
	}
	s.st.Security = sec
	s.st.Sessions = after
	if err := s.persist(); err != nil {
		s.st.Security = old
		s.st.Sessions = before
		return errors.New("安全设置保存失败")
	}
	return nil
}
