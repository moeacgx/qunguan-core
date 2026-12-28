package core

import (
	"context"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

type MemberCountDay struct {
	Date    string     `json:"date"`
	Count   *int       `json:"count"`
	At      *time.Time `json:"at"`
	Change  *int       `json:"change"`
	Percent *float64   `json:"percent"`
}

type MemberCountReport struct {
	Enabled  bool             `json:"enabled"`
	Timezone string           `json:"timezone"`
	Days     []MemberCountDay `json:"days"`
}

// 群维护每分钟执行一次，复用现有生命周期，随服务关闭取消。
func (s *Service) maintainGroups(ctx context.Context) {
	s.maintenanceMu.Lock()
	defer s.maintenanceMu.Unlock()
	if ctx.Err() != nil || s.botIdentity().ID == 0 {
		return
	}

	for _, chat := range s.store.Chats() {
		if ctx.Err() != nil {
			return
		}
		if !chat.IsGroup() || chat.Removed {
			continue
		}
		s.reconcileNight(ctx, chat.ID)
		s.sampleMembers(ctx, chat.ID)
	}
}

func (s *Service) sampleMembers(ctx context.Context, chatID int64) {
	if !s.store.Settings(chatID).MemberStatisticsEnabled {
		return
	}
	today := time.Now().In(statisticsZone).Format("2006-01-02")
	if s.store.HasMemberSample(chatID, today) {
		return
	}
	count, err := s.currentMemberCount(ctx, chatID)
	if err != nil {
		slog.Warn("群人数采集失败", "chat", chatID)
		return
	}
	if err := s.store.RecordMemberSample(chatID, count, time.Now()); err != nil {
		slog.Error("群人数保存失败", "chat", chatID)
	}
}

func (s *Service) currentMemberCount(ctx context.Context, chatID int64) (int, error) {
	api, ok := s.tg.(tg.MemberCountAPI)
	if !ok {
		return 0, bad("暂时无法读取群人数")
	}
	requestCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return api.GetChatMemberCount(requestCtx, chatID)
}

func memberCountDay(data model.ChatStatistics, date time.Time) MemberCountDay {
	day := MemberCountDay{Date: date.Format(time.DateOnly)}
	saved := data.Days[day.Date]
	if saved == nil || saved.MemberCount == nil {
		return day
	}
	count, at := *saved.MemberCount, saved.MemberSampleAt
	day.Count, day.At = &count, &at
	previous := date.AddDate(0, 0, -1).Format(time.DateOnly)
	if prev := data.Days[previous]; prev != nil && prev.MemberCount != nil {
		change := count - *prev.MemberCount
		day.Change = &change
		if *prev.MemberCount > 0 {
			percent := float64(change) * 100 / float64(*prev.MemberCount)
			day.Percent = &percent
		}
	}
	return day
}

func (s *Service) MemberStatistics(ctx context.Context, actor, chatID int64, days int) (MemberCountReport, error) {
	view, err := s.ChatDetail(ctx, actor, chatID)
	if err != nil {
		return MemberCountReport{}, err
	}
	if !view.Chat.IsGroup() || (days != 7 && days != 30) {
		return MemberCountReport{}, bad("人数统计仅支持群组最近 7 天或 30 天")
	}
	data := s.store.Statistics(chatID)
	now := time.Now().In(statisticsZone)
	report := MemberCountReport{Enabled: view.Settings.MemberStatisticsEnabled, Timezone: "Asia/Shanghai", Days: []MemberCountDay{}}
	for offset := days - 1; offset >= 0; offset-- {
		day := memberCountDay(data, now.AddDate(0, 0, -offset))
		report.Days = append(report.Days, day)
	}
	return report, nil
}

func memberPeriods(id string, days int) []tg.InlineButton {
	return row(rowLabel(id, "人数趋势"), btn(mark(days == 7, "近7天"), "mc:"+id+":view:7:0"), btn(mark(days == 30, "近30天"), "mc:"+id+":view:30:0"))
}

func (s *Service) cbMemberStatistics(ctx context.Context, q *tg.CallbackQuery, privateID int64, mid int, rest string) error {
	p := strings.Split(rest, ":")
	if len(p) != 4 {
		return bad("人数统计按钮无效")
	}
	chatID, err := parseChatID(p[0])
	if err != nil {
		return bad("聊天无效")
	}
	if err := s.policyTarget(q, privateID, mid, chatID); err != nil {
		return err
	}
	if p[1] == "toggle" {
		if (p[2] != "0" && p[2] != "1") || (p[3] != "0" && p[3] != "1") {
			return bad("人数统计按钮无效")
		}
		value, expected := p[2] == "1", p[3] == "1"
		if _, err := s.PatchSettings(ctx, q.From.ID, chatID, SettingsPatch{MemberStatisticsEnabled: &value, ExpectedMemberStatisticsEnabled: &expected}); err != nil {
			return err
		}
		return s.showScreen(ctx, q.From.ID, privateID, mid, chatID, "statistics")
	}
	if p[1] != "view" {
		return bad("人数统计按钮无效")
	}
	days, _ := strconv.Atoi(p[2])
	report, err := s.MemberStatistics(ctx, q.From.ID, chatID, days)
	if err != nil {
		return err
	}
	body := fmt.Sprintf("<b>📈 近 %d 天群人数</b>\n按北京时间统计\n", days)
	body += "\n" + memberTrend(report.Days) + "\n"
	for _, day := range report.Days {
		if day.Count == nil {
			body += "\n" + day.Date + "  未采集"
		} else if day.Change == nil {
			body += fmt.Sprintf("\n%s  %d 人", day.Date, *day.Count)
		} else {
			body += fmt.Sprintf("\n%s  %d 人（%+d）", day.Date, *day.Count, *day.Change)
			if day.Percent != nil {
				body += fmt.Sprintf(" %+.1f%%", *day.Percent)
			}
		}
	}
	s.present(ctx, q.From.ID, privateID, mid, body, keyboard(memberPeriods(p[0], days), row(btn("🔙 返回", "nav:"+p[0]+":statistics"))), chatID)
	return nil
}

// 柱高按本周期的最小、最大样本缩放，空缺处用点标记。
func memberTrend(days []MemberCountDay) string {
	low, high := -1, 0
	for _, day := range days {
		if day.Count == nil {
			continue
		}
		if low < 0 || *day.Count < low {
			low = *day.Count
		}
		if *day.Count > high {
			high = *day.Count
		}
	}
	if low < 0 {
		return "暂无人数样本"
	}
	bars := []rune("▁▂▃▄▅▆▇█")
	var trend strings.Builder
	for _, day := range days {
		if day.Count == nil {
			trend.WriteRune('·')
			continue
		}
		level := 3
		if high != low {
			level = (*day.Count - low) * (len(bars) - 1) / (high - low)
		}
		trend.WriteRune(bars[level])
	}
	return fmt.Sprintf("<code>%s</code>\n最低 %d 人 · 最高 %d 人", trend.String(), low, high)
}
