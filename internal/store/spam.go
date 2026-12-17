package store

import (
	"maps"
	"time"

	"qunguan/internal/model"
)

// 先持久化去重标记与警告次数，再执行外部操作。重放不重复执行处罚。
func (s *Store) RecordSpam(chatID, userID int64, messageID, threshold int) (int, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	prev := s.st.SpamHistory[chatID]
	var history model.SpamHistory
	if prev != nil {
		if _, exists := prev.Seen[messageID]; exists {
			return 0, false, nil
		}
		history = *prev
		history.Seen = maps.Clone(prev.Seen)
		history.Warnings = maps.Clone(prev.Warnings)
	}
	if history.Seen == nil {
		history.Seen = map[int]time.Time{}
	}
	if history.Warnings == nil {
		history.Warnings = map[int64]int{}
	}
	now := time.Now().UTC()
	if now.Sub(history.Pruned) >= time.Hour {
		for id, at := range history.Seen {
			if now.Sub(at) > 48*time.Hour {
				delete(history.Seen, id)
			}
		}
		history.Pruned = now
	}
	history.Seen[messageID] = now
	count := 0
	if threshold > 0 {
		count = history.Warnings[userID] + 1
		if count >= threshold {
			delete(history.Warnings, userID)
		} else {
			history.Warnings[userID] = count
		}
	}
	s.st.SpamHistory[chatID] = &history
	if err := s.persist(); err != nil {
		if prev == nil {
			delete(s.st.SpamHistory, chatID)
		} else {
			s.st.SpamHistory[chatID] = prev
		}
		return 0, false, err
	}
	return count, true, nil
}
