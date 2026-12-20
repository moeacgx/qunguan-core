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

// SavePrivatePrompt 保存私聊题目和群提醒清理任务。首次点击私聊入口时，
// 将验证截止时间重新起算，避免把群内点击窗口消耗到私聊答题阶段。
func (s *Store) SavePrivatePrompt(expected model.Verification, messageID int, now, answerDeadline time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.st.Verify[expected.ID]
	if v == nil || !SameVerification(*v, expected) || !v.RecheckAt.IsZero() || v.Status != "pending" || v.RecoveryBlocked || !now.Before(v.ExpiresAt) || messageID <= 0 {
		return fmt.Errorf("私聊验证已失效")
	}
	previous := v.PrivateMessageID
	previousExpiresAt := v.ExpiresAt
	if previous == 0 && !answerDeadline.After(now) {
		return fmt.Errorf("私聊验证时限无效")
	}
	task := model.MessageDeletion{ChatID: v.ChatID, MessageID: v.MessageID, DueAt: now}
	if previous > 0 {
		if previous == messageID {
			return nil
		}
		task.ChatID, task.MessageID = v.UserID, previous
	}
	key := deletionKey(task.ChatID, task.MessageID)
	old, exists := s.st.MessageDeletions[key]
	v.PrivateMessageID = messageID
	if previous == 0 {
		v.ExpiresAt = answerDeadline
	}
	s.st.MessageDeletions[key] = task
	if err := s.persist(); err != nil {
		v.PrivateMessageID = previous
		v.ExpiresAt = previousExpiresAt
		if exists {
			s.st.MessageDeletions[key] = old
		} else {
			delete(s.st.MessageDeletions, key)
		}
		return err
	}
	return nil
}
