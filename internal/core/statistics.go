package core

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"qunguan/internal/model"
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
	var chatID, speaker, inviter, stamp int64
	var joined, left int
	var key string
	switch {
	case u.Message != nil:
		m := u.Message
		if !model.IsGroupType(m.Chat.Type) || m.From == nil || m.From.IsBot || m.SenderChat != nil ||
			(trim(m.Text) == "" && trim(m.Caption) == "" && !m.HasMedia()) || m.MessageID <= 0 {
			return
		}
		chatID, speaker, stamp = m.Chat.ID, m.From.ID, m.Date
		key = fmt.Sprintf("m:%d", m.MessageID)
	case u.ChatMember != nil:
		ev := u.ChatMember
		if ev.OldChatMember.Status == "restricted" && ev.OldChatMember.IsMember == nil || ev.NewChatMember.Status == "restricted" && ev.NewChatMember.IsMember == nil {
			return
		}
		if !model.IsGroupType(ev.Chat.Type) || memberPresent(ev.OldChatMember) == memberPresent(ev.NewChatMember) || ev.NewChatMember.User.IsBot {
			return
		}
		chatID, stamp = ev.Chat.ID, ev.Date
		key = fmt.Sprintf("c:%d:%d:%s:%s", ev.NewChatMember.User.ID, ev.Date, ev.OldChatMember.Status, ev.NewChatMember.Status)
		if memberPresent(ev.NewChatMember) {
			joined = 1
			if ev.InviteLink != nil && !ev.InviteLink.Creator.IsBot && ev.InviteLink.Creator.ID != ev.NewChatMember.User.ID {
				inviter = ev.InviteLink.Creator.ID
			} else if ev.InviteLink == nil && !ev.ViaJoinRequest && !ev.ViaChatFolderInviteLink &&
				ev.From.ID != ev.NewChatMember.User.ID && !ev.From.IsBot {
				inviter = ev.From.ID
			}
		} else {
			left = 1
		}
	default:
		return
	}
	if stamp <= 0 || chatID == 0 {
		return
	}
	at := time.Unix(stamp, 0)
	if err := s.store.RecordStatistics(chatID, key, at.In(statisticsZone).Format("2006-01-02"), at, speaker, inviter, joined, left); err != nil {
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
	case "today", "week", "month":
	default:
		return model.StatisticsReport{}, bad("统计周期无效")
	}
	return s.statisticsReport(chatID, period), nil
}

func (s *Service) statisticsReport(chatID int64, period string) model.StatisticsReport {
	now := time.Now().In(statisticsZone)
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, statisticsZone)
	switch period {
	case "week":
		start = start.AddDate(0, 0, -6)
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
		d := model.StatisticsDay{Date: date.Format("2006-01-02")}
		if saved := data.Days[d.Date]; saved != nil && (saved.Joined > 0 || saved.Left > 0 || len(saved.Messages) > 0 || len(saved.Invites) > 0) {
			d.Recorded, d.Joined, d.Left = true, saved.Joined, saved.Left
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
	report.MessageRanks, report.InviteRanks = s.statisticsRanks(messages), s.statisticsRanks(invites)
	return report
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
	return head + "\n\n📊 群组统计\n状态：" + onOff(st.StatisticsEnabled) +
			"\n统计开启后收到的成员发言和进退群事件。保留最近 93 天，时区为 Asia/Shanghai。\n邀请仅统计 Telegram 提供的邀请人，无法归因的入群仍计入进群人数。",
		two(btn(toggleText(st.StatisticsEnabled, "📊 统计"), "gs:"+id+":toggle:"+boolBit(!st.StatisticsEnabled)+":"+boolBit(st.StatisticsEnabled)),
			btn("💬 今日发言排名", "gs:"+id+":message:today:0"),
			btn("💬 7 日发言排名", "gs:"+id+":message:week:0"),
			btn("💬 本月发言排名", "gs:"+id+":message:month:0"),
			btn("📨 今日邀请排名", "gs:"+id+":invite:today:0"),
			btn("📨 7 日邀请排名", "gs:"+id+":invite:week:0"),
			btn("📨 本月邀请排名", "gs:"+id+":invite:month:0"),
			btn("👥 今日进退群", "gs:"+id+":daily:today:0"),
			btn("👥 7 日统计", "gs:"+id+":daily:week:0"),
			btn("↩️ 返回", "home:"+id))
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
	body := fmt.Sprintf("📊 %s\n发言 %d 条，已归因邀请 %d 人\n进群 %d 人，退群 %d 人\n", map[string]string{"today": "今日", "week": "最近 7 天", "month": "本月"}[p[2]], report.Messages, report.Invites, report.Joined, report.Left)
	kb := []tg.InlineButton{}
	if p[1] == "daily" {
		for _, d := range report.Days {
			if !d.Recorded {
				body += "\n" + d.Date + "  暂无记录"
				continue
			}
			body += fmt.Sprintf("\n%s  发言 %d  邀请 %d  进 %d / 退 %d", d.Date, d.Messages, d.Invites, d.Joined, d.Left)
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
	body += "\n\n从开启后收到的事件开始统计。时区 Asia/Shanghai。"
	kb = append(kb, btn("↩️ 返回统计", "nav:"+p[0]+":statistics"))
	s.present(ctx, q.From.ID, privateID, mid, body, two(kb...), chatID)
	return nil
}
