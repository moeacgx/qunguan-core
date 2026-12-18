package store

import (
	"errors"
	"qunguan/internal/model"
)

var ErrIntakePaused = errors.New("已暂停新接入")

func (s *Store) Policy() model.PlatformPolicy {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st.Policy
}

func (s *Store) SavePolicy(next model.PlatformPolicy) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	current := s.st.Policy
	if next.Revision != current.Revision {
		return errors.New("全局设置已更新，请刷新后重试")
	}
	next.Revision++
	s.st.Policy = next
	if err := s.persist(); err != nil {
		s.st.Policy = current
		return errors.New("全局设置保存失败")
	}
	return nil
}
