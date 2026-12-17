package store

import "qunguan/internal/model"

func (s *Store) NightLock(chatID int64) (model.NightLock, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	lock, ok := s.st.NightLocks[chatID]
	return lock, ok
}

func (s *Store) PutNightLock(chatID int64, lock *model.NightLock) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev, had := s.st.NightLocks[chatID]
	if lock == nil {
		delete(s.st.NightLocks, chatID)
	} else {
		s.st.NightLocks[chatID] = *lock
	}
	if err := s.persist(); err != nil {
		if had {
			s.st.NightLocks[chatID] = prev
		} else {
			delete(s.st.NightLocks, chatID)
		}
		return err
	}
	return nil
}
