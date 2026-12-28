package store

import (
	"maps"
	"strconv"
	"time"

	"qunguan/internal/model"
)

var statisticsZone = time.FixedZone("Asia/Shanghai", 8*60*60)

type StatisticsEvent struct {
	Key      string
	UpdateID int64
	Speaker  int64
	Inviter  int64
	Member   int64
	Joined   bool
	Actor    int64
	Kicked   bool
}

// RecordStatistics 在同一把锁中完成去重和计数，轮询重放不会重复记账。
func (s *Store) RecordStatistics(chatID int64, at time.Time, event StatisticsEvent) error {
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
	key := event.Key
	// 同一秒内可能退群又重进。先核对旧版去重键，再用更新编号区分事件。
	if event.Member != 0 && event.UpdateID > 0 {
		if prev != nil && prev.Seen[key] != 0 {
			return nil
		}
		key = "u:" + strconv.FormatInt(event.UpdateID, 10)
	}
	if prev != nil {
		if _, exists := prev.Seen[key]; exists {
			return nil
		}
	}
	cur, d := prepareStatisticsDay(prev, at, now)
	cur.Seen[key] = at.Unix()
	if event.Speaker != 0 {
		d.Messages[event.Speaker]++
	}
	if event.Inviter != 0 {
		d.Invites[event.Inviter]++
	}
	if event.Member != 0 {
		recordMembership(d, event, at.Unix())
	}
	s.st.Statistics[chatID] = cur
	if err := s.persist(); err != nil {
		s.st.Statistics[chatID] = prev
		return err
	}
	return nil
}

func recordMembership(d *model.DailyStatistics, event StatisticsEvent, stamp int64) {
	// 消息和验证只改计数，进退群时才复制成员索引。
	if d.Members == nil {
		d.Members = make(map[int64]model.DailyMembership)
	} else {
		d.Members = maps.Clone(d.Members)
	}
	m := d.Members[event.Member]
	m.Joined = m.Joined || event.Joined
	if stamp >= m.At {
		m.At, m.Present = stamp, event.Joined
	}
	d.Members[event.Member] = m
	if event.Joined {
		d.Joined++
		return
	}
	d.Left++
	switch {
	case event.Kicked || event.Actor != 0 && event.Actor != event.Member:
		d.Counts.Removed++
	case event.Actor == event.Member:
		d.Counts.Voluntary++
	default:
		d.Counts.Unknown++
	}
}

func prepareStatisticsDay(prev *model.ChatStatistics, at, now time.Time) (*model.ChatStatistics, *model.DailyStatistics) {
	day := at.In(statisticsZone).Format(time.DateOnly)
	cur := copyStatisticsDay(prev, day)
	if cur.StartedAt.IsZero() {
		cur.StartedAt = now
	}
	cutoff := now.In(statisticsZone).AddDate(0, 0, -92).Format(time.DateOnly)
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
	if d.Counts == nil {
		// 升级当天已有的进退群总数缺少明细，不能归到原因未知或新成员留存中。
		d.Counts = &model.StatisticsCounts{Partial: d.Joined > 0 || d.Left > 0 || len(d.Messages) > 0}
	} else {
		counts := *d.Counts
		d.Counts = &counts
	}
	return cur, d
}

// 离开待答状态时结算一次。统计和验证一起落盘，恢复权限重试不再累计。
func (s *Store) persistVerificationLocked(v *model.Verification, next model.Verification) error {
	previous := *v
	*v = next
	chatID := next.ChatID
	prev := s.st.Statistics[chatID]
	cfg := s.st.Settings[chatID]
	if previous.Status == "pending" && cfg != nil && cfg.StatisticsEnabled {
		var result model.StatisticsCounts
		switch next.Status {
		case "passed_waiting_restore", "passed":
			result.Passed = 1
		case "failed":
			result.Failed = 1
		case "timeout":
			result.Timeout = 1
		}
		if result != (model.StatisticsCounts{}) {
			now := time.Now().UTC()
			cur, d := prepareStatisticsDay(prev, now, now)
			d.Counts.Passed += result.Passed
			d.Counts.Failed += result.Failed
			d.Counts.Timeout += result.Timeout
			s.st.Statistics[chatID] = cur
		}
	}
	if err := s.persist(); err != nil {
		*v = previous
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
		out.LastPause = in.LastPause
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
		return model.ChatStatistics{StartedAt: data.StartedAt, LastPause: data.LastPause, Days: maps.Clone(data.Days)}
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
	day := at.In(statisticsZone).Format(time.DateOnly)
	prev := s.st.Statistics[chatID]
	cur := copyStatisticsDay(prev, day)
	d := cur.Days[day]
	if d.MemberCount != nil {
		return nil
	}
	d.MemberCount, d.MemberSampleAt = &count, at.UTC()
	cutoff := at.In(statisticsZone).AddDate(0, 0, -92).Format(time.DateOnly)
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
