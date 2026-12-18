package store

import (
	"fmt"
	"sort"
	"time"

	"qunguan/internal/model"
)

func deletionKey(chatID int64, messageID int) string {
	return fmt.Sprintf("%d:%d", chatID, messageID)
}

func (s *Store) PutMessageDeletion(task model.MessageDeletion) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := deletionKey(task.ChatID, task.MessageID)
	prev, had := s.st.MessageDeletions[key]
	if task.MessageID <= 0 || task.ChatID == 0 {
		return nil
	}
	s.st.MessageDeletions[key] = task
	if err := s.persist(); err != nil {
		if had {
			s.st.MessageDeletions[key] = prev
		} else {
			delete(s.st.MessageDeletions, key)
		}
		return err
	}
	return nil
}

func (s *Store) DueMessageDeletions(now time.Time) []model.MessageDeletion {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := []model.MessageDeletion{}
	for _, task := range s.st.MessageDeletions {
		if !task.DueAt.After(now) {
			out = append(out, task)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].DueAt.Before(out[j].DueAt) })
	if len(out) > 20 {
		out = out[:20]
	}
	return out
}

func (s *Store) RemoveMessageDeletion(task model.MessageDeletion) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := deletionKey(task.ChatID, task.MessageID)
	prev, had := s.st.MessageDeletions[key]
	delete(s.st.MessageDeletions, key)
	if err := s.persist(); err != nil {
		if had {
			s.st.MessageDeletions[key] = prev
		}
		return err
	}
	return nil
}
