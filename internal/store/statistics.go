package store

import (
	"maps"
	"time"

	"qunguan/internal/model"
)

// RecordStatistics 在同一把锁中完成去重和计数，轮询重放不会重复记账。
func (s *Store) RecordStatistics(chatID int64, key, day string, at time.Time, speaker, inviter int64, joined, left int) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	settings := s.st.Settings[chatID]
	if settings == nil || !settings.StatisticsEnabled {
		return nil
	}
	now := time.Now().UTC()
	if at.Before(now.AddDate(0, 0, -7)) || at.After(now.Add(5*time.Minute)) {
		return nil
	}
	prev := s.st.Statistics[chatID]
	if prev != nil {
		if _, exists := prev.Seen[key]; exists {
			return nil
		}
	}
	cur := copyStatisticsDay(prev, day)
	cur.Seen[key] = at.Unix()
	if cur.StartedAt.IsZero() {
		cur.StartedAt = now
	}
	cutoff := now.In(time.FixedZone("UTC+8", 8*3600)).AddDate(0, 0, -92).Format("2006-01-02")
	for date := range cur.Days {
		if date < cutoff {
			delete(cur.Days, date)
		}
	}
	expireBefore := now.AddDate(0, 0, -7).Unix()
	for event, stamp := range cur.Seen {
		if stamp < expireBefore {
			delete(cur.Seen, event)
		}
	}
	d := cur.Days[day]
	if speaker != 0 {
		d.Messages[speaker]++
	}
	if inviter != 0 {
		d.Invites[inviter]++
	}
	d.Joined += joined
	d.Left += left
	s.st.Statistics[chatID] = cur
	if err := s.persist(); err != nil {
		s.st.Statistics[chatID] = prev
		return err
	}
	return nil
}

// 写入只复制当天会修改的计数，保留旧对象用于落盘失败时回滚。
func copyStatisticsDay(in *model.ChatStatistics, date string) *model.ChatStatistics {
	out := &model.ChatStatistics{}
	if in != nil {
		out.StartedAt = in.StartedAt
		out.Days = maps.Clone(in.Days)
		out.Seen = maps.Clone(in.Seen)
	}
	if out.Days == nil {
		out.Days = map[string]*model.DailyStatistics{}
	}
	if out.Seen == nil {
		out.Seen = map[string]int64{}
	}
	var day model.DailyStatistics
	if old := out.Days[date]; old != nil {
		day = *old
		day.Messages = maps.Clone(old.Messages)
		day.Invites = maps.Clone(old.Invites)
	}
	if day.Messages == nil {
		day.Messages = map[int64]int{}
	}
	if day.Invites == nil {
		day.Invites = map[int64]int{}
	}
	out.Days[date] = &day
	return out
}

// 写入按日替换对象，报表读取时无需复制去重索引。
func (s *Store) Statistics(chatID int64) model.ChatStatistics {
	s.mu.Lock()
	defer s.mu.Unlock()
	if data := s.st.Statistics[chatID]; data != nil {
		return model.ChatStatistics{StartedAt: data.StartedAt, Days: maps.Clone(data.Days)}
	}
	return model.ChatStatistics{}
}

func (s *Store) HasMemberSample(chatID int64, day string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	data := s.st.Statistics[chatID]
	return data != nil && data.Days[day] != nil && data.Days[day].MemberCount != nil
}

func (s *Store) RecordMemberSample(chatID int64, count int, at time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	settings := s.st.Settings[chatID]
	if settings == nil || !settings.MemberStatisticsEnabled || count < 0 {
		return nil
	}
	zone := time.FixedZone("Asia/Shanghai", 8*60*60)
	day := at.In(zone).Format("2006-01-02")
	prev := s.st.Statistics[chatID]
	cur := copyStatisticsDay(prev, day)
	d := cur.Days[day]
	if d.MemberCount != nil {
		return nil
	}
	d.MemberCount, d.MemberSampleAt = &count, at.UTC()
	cutoff := at.In(zone).AddDate(0, 0, -92).Format("2006-01-02")
	for date := range cur.Days {
		if date < cutoff {
			delete(cur.Days, date)
		}
	}
	s.st.Statistics[chatID] = cur
	if err := s.persist(); err != nil {
		s.st.Statistics[chatID] = prev
		return err
	}
	return nil
}
