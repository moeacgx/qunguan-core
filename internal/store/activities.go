package store

import (
	"qunguan/internal/model"
	"slices"
	"time"
)

// 读取返回只读快照。写入时复制列表，报名表由修改它的调用方按需复制。
func (s *Store) Activities(id int64) model.GroupActivities {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.st.Activities[id]
}

func (s *Store) ChangeActivities(id int64, change func(*model.GroupActivities) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.st.Activities == nil {
		s.st.Activities = make(map[int64]model.GroupActivities)
	}
	prev, exists := s.st.Activities[id]
	next := prev
	next.Draws = slices.Clone(prev.Draws)
	next.Replies = slices.Clone(prev.Replies)
	next.Schedules = slices.Clone(prev.Schedules)
	next.Replied = slices.Clone(prev.Replied)
	if err := change(&next); err != nil {
		return err
	}
	s.st.Activities[id] = next
	if err := s.persist(); err != nil {
		if exists {
			s.st.Activities[id] = prev
		} else {
			delete(s.st.Activities, id)
		}
		return err
	}
	return nil
}

func (s *Store) DueActivities(now time.Time) map[int64]model.GroupActivities {
	s.mu.Lock()
	defer s.mu.Unlock()
	due := map[int64]model.GroupActivities{}
	for id, group := range s.st.Activities {
		chat := s.st.Chats[id]
		if chat == nil || chat.Removed || !chat.IsGroup() {
			continue
		}
		for _, d := range group.Draws {
			if d.Due(now) {
				due[id] = group
				break
			}
		}
		for _, m := range group.Schedules {
			if m.Enabled && !now.Before(m.Next) {
				due[id] = group
				break
			}
		}
	}
	return due
}
