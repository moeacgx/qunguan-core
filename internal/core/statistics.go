package core

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

var statisticsZone = time.FixedZone("Asia/Shanghai", 8*60*60)

func memberPresent(m tg.ChatMember) bool {
	switch m.Status {
	case "member", "administrator", "creator":
		return true
	case "restricted":
		return restrictedMemberPresent(m)
	default:
		return false
	}
}

func (s *Service) recordStatistics(u tg.Update) {
	var chatID, stamp int64
	var event store.StatisticsEvent
	switch {
	case u.Message != nil:
		m := u.Message
		if !model.IsGroupType(m.Chat.Type) || m.From == nil || m.From.IsBot || m.SenderChat != nil ||
			(trim(m.Text) == "" && trim(m.Caption) == "" && !m.HasMedia()) || m.MessageID <= 0 {
			return
		}
		chatID, event.Speaker, stamp = m.Chat.ID, m.From.ID, m.Date
		event.Key = fmt.Sprintf("m:%d", m.MessageID)
	case u.ChatMember != nil:
		ev := u.ChatMember
		if ev.OldChatMember.Status == "restricted" && ev.OldChatMember.IsMember == nil || ev.NewChatMember.Status == "restricted" && ev.NewChatMember.IsMember == nil {
			return
		}
		if !model.IsGroupType(ev.Chat.Type) || memberPresent(ev.OldChatMember) == memberPresent(ev.NewChatMember) || ev.NewChatMember.User.IsBot {
			return
		}
		chatID, stamp = ev.Chat.ID, ev.Date
		event.Member, event.Actor = ev.NewChatMember.User.ID, ev.From.ID
		event.UpdateID = u.UpdateID
		event.Key = fmt.Sprintf("c:%d:%d:%s:%s", event.Member, ev.Date, ev.OldChatMember.Status, ev.NewChatMember.Status)
		event.Joined = memberPresent(ev.NewChatMember)
		event.Kicked = ev.NewChatMember.Status == "kicked"
		if event.Joined {
			if ev.InviteLink != nil && !ev.InviteLink.Creator.IsBot && ev.InviteLink.Creator.ID != ev.NewChatMember.User.ID {
				event.Inviter = ev.InviteLink.Creator.ID
			} else if ev.InviteLink == nil && !ev.ViaJoinRequest && !ev.ViaChatFolderInviteLink &&
				ev.From.ID != ev.NewChatMember.User.ID && !ev.From.IsBot {
				event.Inviter = ev.From.ID
			}
		}
	default:
		return
	}
	if stamp <= 0 || chatID == 0 {
		return
	}
	if err := s.store.RecordStatistics(chatID, time.Unix(stamp, 0), event); err != nil {
		s.modlog(chatID, 0, "statistics", "save_failed", "统计写入失败")
	}
}

func (s *Service) Statistics(ctx context.Context, actor, chatID int64, period string) (model.StatisticsReport, error) {
	view, err := s.ChatDetail(ctx, actor, chatID)
	if err != nil {
		return model.StatisticsReport{}, err
	}
	if !view.Chat.IsGroup() {
		return model.StatisticsReport{}, bad("统计仅适用于群组")
	}
	switch period {
	case "today", "week", "30d", "month":
	default:
		return model.StatisticsReport{}, bad("统计周期无效")
	}
	return s.statisticsReport(chatID, period), nil
}

// 实时人数仅用于小程序展示，查询失败时仍可读取历史数据，不覆盖每日首次采样。
func (s *Service) StatisticsOverview(ctx context.Context, actor, chatID int64, period string) (model.StatisticsReport, error) {
	report, err := s.Statistics(ctx, actor, chatID, period)
	if err != nil {
		return report, err
	}
	if count, err := s.currentMemberCount(ctx, chatID); err == nil {
		now := time.Now().In(statisticsZone)
		if now.Format(time.DateOnly) != report.Days[len(report.Days)-1].Date {
			report = s.statisticsReport(chatID, period)
		}
		report.CurrentCount, report.CurrentAt = &count, &now
	}
	return report, nil
}

func (s *Service) statisticsReport(chatID int64, period string) model.StatisticsReport {
	now := time.Now().In(statisticsZone)
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, statisticsZone)
	switch period {
	case "week":
		start = start.AddDate(0, 0, -6)
	case "30d":
		start = start.AddDate(0, 0, -29)
	case "month":
		start = time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, statisticsZone)
	}
	data := s.store.Statistics(chatID)
	report := model.StatisticsReport{
		Enabled: s.store.Settings(chatID).StatisticsEnabled, Period: period, Timezone: "Asia/Shanghai",
		StartedAt: data.StartedAt, Days: []model.StatisticsDay{},
	}
	messages, invites := map[int64]int{}, map[int64]int{}
	for date := start; !date.After(now); date = date.AddDate(0, 0, 1) {
		sample := memberCountDay(data, date)
		d := model.StatisticsDay{
			Date: sample.Date, MemberCount: sample.Count, MemberSampleAt: sample.At,
			MemberChange: sample.Change, MemberPercent: sample.Percent,
		}
		if saved := data.Days[d.Date]; saved != nil && (saved.Counts != nil || saved.Joined > 0 || saved.Left > 0 || len(saved.Messages) > 0 || len(saved.Invites) > 0) {
			d.Recorded, d.Joined, d.Left = true, saved.Joined, saved.Left
			d.NetGrowth = d.Joined - d.Left
			for user, count := range saved.Messages {
				messages[user] += count
				d.Messages += count
			}
			for user, count := range saved.Invites {
				invites[user] += count
				d.Invites += count
			}
		}
		report.Messages += d.Messages
		report.Invites += d.Invites
		report.Joined += d.Joined
		report.Left += d.Left
		report.Days = append(report.Days, d)
	}
	report.NetGrowth = report.Joined - report.Left
	report.Details = statisticsDetails(report.Days, data)
	report.MessageRanks, report.InviteRanks = s.statisticsRanks(messages), s.statisticsRanks(invites)
	return report
}

// 从今天倒推，每个账号首次遇到的状态就是截止目前的状态。
// 同一账号可分别计入多天的入群人数，整个周期只计一次。
func statisticsDetails(days []model.StatisticsDay, saved model.ChatStatistics) *model.StatisticsDetails {
	latest := make(map[int64]model.DailyMembership)
	joined := make(map[int64]bool)
	var total model.StatisticsDetails
	var collected bool
	for i := len(days) - 1; i >= 0; i-- {
		day := &days[i]
		if !day.Recorded {
			continue
		}
		data := saved.Days[day.Date]
		if data.Counts == nil {
			total.Partial = true
			continue
		}
		collected = true
		d := &model.StatisticsDetails{StatisticsCounts: *data.Counts}
		day.Details = d
		total.Partial = total.Partial || d.Partial
		total.Passed += d.Passed
		total.Failed += d.Failed
		total.Timeout += d.Timeout
		total.Voluntary += d.Voluntary
		total.Removed += d.Removed
		total.Unknown += d.Unknown
		for user, state := range data.Members {
			if _, known := latest[user]; !known {
				latest[user] = state
			}
			if !state.Joined {
				continue
			}
			d.UniqueJoined++
			if latest[user].At <= saved.LastPause {
				d.RetentionInterrupted = true
				total.RetentionInterrupted = true
			} else if latest[user].Present {
				d.Retained++
			}
			joined[user] = true
		}
	}
	if !collected {
		return nil
	}
	total.UniqueJoined = len(joined)
	for user := range joined {
		if latest[user].At > saved.LastPause && latest[user].Present {
			total.Retained++
		}
	}
	return &total
}

func (s *Service) statisticsRanks(counts map[int64]int) []model.StatisticsRank {
	out := []model.StatisticsRank{}
	for userID, count := range counts {
		name := itoa(userID)
		if user, ok := s.store.User(userID); ok {
			name = user.Display()
		}
		out = append(out, model.StatisticsRank{UserID: userID, Name: name, Count: count})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Count == out[j].Count {
			return out[i].UserID < out[j].UserID
		}
		return out[i].Count > out[j].Count
	})
	if len(out) > 100 {
		out = out[:100]
	}
	return out
}

func (s *Service) renderStatistics(head, id string, st model.Settings) (string, *tg.InlineKeyboard) {
	body := head + "\n\n每日人数记录群人数变化，群组活动统计发言、邀请、进退群、验证结果和新成员留存。"
	prefix := "gs:" + id + ":"
	suffix := ":" + boolBit(st.StatisticsEnabled)
	memberPrefix := "mc:" + id + ":toggle:"
	memberSuffix := ":" + boolBit(st.MemberStatisticsEnabled)
	periods := func(label, kind string) []tg.InlineButton {
		key := prefix + kind + ":"
		return row(rowLabel(id, label), btn("今日", key+"today:0"), btn("近7天", key+"week:0"), btn("近30天", key+"30d:0"), btn("本月", key+"month:0"))
	}
	rows := keyboard(
		switchRow(id, "每日人数", st.MemberStatisticsEnabled, memberPrefix+"1"+memberSuffix, memberPrefix+"0"+memberSuffix),
		switchRow(id, "群组活动", st.StatisticsEnabled, prefix+"toggle:1"+suffix, prefix+"toggle:0"+suffix),
		memberPeriods(id, 0),
		periods("发言排行", "message"), periods("邀请排行", "invite"), periods("进退群", "daily"))
	if address := s.MiniAppURL(); address != "" {
		rows.InlineKeyboard = append(rows.InlineKeyboard, row(tg.InlineButton{Text: "📊 查看统计图表", WebApp: &tg.WebAppInfo{URL: address + "?chat=" + id + "&tool=stats"}}))
	}
	rows.InlineKeyboard = append(rows.InlineKeyboard, row(btn("🔙 返回", "home:"+id)))
	return body, rows
}

func (s *Service) cbStatistics(ctx context.Context, q *tg.CallbackQuery, privateID int64, mid int, rest string) error {
	p := strings.Split(rest, ":")
	if len(p) != 4 {
		return bad("统计按钮无效")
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
			return bad("统计按钮无效")
		}
		value, expected := p[2] == "1", p[3] == "1"
		if _, err := s.PatchSettings(ctx, q.From.ID, chatID, SettingsPatch{StatisticsEnabled: &value, ExpectedStatisticsEnabled: &expected}); err != nil {
			return err
		}
		return s.showScreen(ctx, q.From.ID, privateID, mid, chatID, "statistics")
	}
	report, err := s.Statistics(ctx, q.From.ID, chatID, p[2])
	if err != nil {
		return err
	}
	page, err := strconv.Atoi(p[3])
	if err != nil || page < 0 || page > 4 {
		return bad("统计页码无效")
	}
	periodName := map[string]string{"today": "今日", "week": "最近 7 天", "30d": "最近 30 天", "month": "本月"}[p[2]]
	body := fmt.Sprintf("<b>📊 %s</b>\n发言 %d 条，邀请 %d 人次\n进群 %d 人次，退群 %d 人次，净增长 %+d\n", periodName, report.Messages, report.Invites, report.Joined, report.Left, report.NetGrowth)
	kb := []tg.InlineButton{}
	if p[1] == "daily" {
		if d := report.Details; d != nil {
			body += fmt.Sprintf("验证通过 %d，失败 %d，超时 %d\n主动退群 %d，被动移出 %d，原因未知 %d\n", d.Passed, d.Failed, d.Timeout, d.Voluntary, d.Removed, d.Unknown)
			if d.RetentionInterrupted {
				body += "统计曾暂停，部分成员状态未知，暂无法计算留存率。\n"
			} else if d.UniqueJoined > 0 {
				body += fmt.Sprintf("新成员留存率 %.1f%%（%d / %d 人仍在群）\n", 100*float64(d.Retained)/float64(d.UniqueJoined), d.Retained, d.UniqueJoined)
			} else {
				body += "新成员留存率 —\n"
			}
			if d.Partial {
				body += "验证、离群原因和留存仅汇总已采集的记录。\n"
			}
		} else {
			body += "尚未采集验证、离群原因和留存数据。\n"
		}
		for _, d := range report.Days {
			if !d.Recorded {
				body += "\n" + d.Date + "  暂无记录"
				continue
			}
			body += fmt.Sprintf("\n%s  发言 %d  邀请 %d  进 %d / 退 %d  净增 %+d", d.Date, d.Messages, d.Invites, d.Joined, d.Left, d.NetGrowth)
		}
	} else {
		ranks := report.MessageRanks
		title := "发言排行"
		if p[1] == "invite" {
			ranks = report.InviteRanks
			title = "邀请排行"
		} else if p[1] != "message" {
			return bad("统计类型无效")
		}
		body += "\n" + title + " · 前 100 名\n"
		if len(ranks) == 0 {
			body += "暂无记录"
		}
		for index := page * 20; index < min(len(ranks), (page+1)*20); index++ {
			r := ranks[index]
			name := []rune(r.Name)
			if len(name) > 32 {
				name = name[:32]
			}
			body += fmt.Sprintf(`%s%d. <a href="tg://user?id=%d">%s</a> · %d`, "\n", index+1, r.UserID, esc(strings.Join(strings.Fields(string(name)), " ")), r.Count)
		}
		prefix := "gs:" + p[0] + ":" + p[1] + ":" + p[2] + ":"
		if page > 0 {
			kb = append(kb, btn("⬅️ 上一页", prefix+strconv.Itoa(page-1)))
		}
		if len(ranks) > (page+1)*20 {
			kb = append(kb, btn("➡️ 下一页", prefix+strconv.Itoa(page+1)))
		}
	}
	body += "\n\n按北京时间统计，邀请仅计入能确认邀请人的记录。"
	rows := keyboard()
	if len(kb) > 0 {
		rows.InlineKeyboard = append(rows.InlineKeyboard, kb)
	}
	rows.InlineKeyboard = append(rows.InlineKeyboard, row(btn("🔙 返回", "nav:"+p[0]+":statistics")))
	s.present(ctx, q.From.ID, privateID, mid, body, rows, chatID)
	return nil
}
