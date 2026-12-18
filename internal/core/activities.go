package core

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"qunguan/internal/model"
	"qunguan/internal/tg"
	"slices"
	"strings"
	"time"
)

var errActivityChanged = errors.New("这项内容已更新，请重新打开")

func findDraw(g *model.GroupActivities, key string) *model.Lottery {
	for i := range g.Draws {
		if g.Draws[i].ID == key {
			return &g.Draws[i]
		}
	}
	return nil
}

func drawCondition(d model.Lottery) string {
	if d.Limit > 0 {
		return fmt.Sprintf("满 %d 人开奖", d.Limit)
	}
	return d.Deadline.In(statisticsZone).Format("2006-01-02 15:04:05") + " 开奖（北京时间）"
}

func drawPost(d model.Lottery) string {
	text := fmt.Sprintf("🎁 <b>%s</b> · %d 份\n\n%s\n发送 <code>%s</code> 参与，每人限一次。", esc(d.Prize), d.Slots, drawCondition(d), esc(d.Keyword))
	if d.Options.ShowChannel {
		text += "\n\n📣 抽奖频道 @" + esc(d.Options.ChannelName)
	}
	return text
}

func (s *Service) drawResult(d model.Lottery) string {
	if d.Status == model.DrawCanceled {
		return "🎁 <b>" + esc(d.Prize) + "</b>\n\n本次抽奖已取消。"
	}
	result := fmt.Sprintf("🎁 <b>%s · 已开奖</b>\n\n参与 %d 人，中奖 %d 人", esc(d.Prize), d.Count, len(d.Winners))
	if d.Count == 0 {
		return result + "\n本次无人参与。"
	}
	for _, uid := range d.Winners {
		user, ok := s.store.User(uid)
		name := itoa(uid)
		if ok {
			name = clip(strings.Join(strings.Fields(user.Display()), " "), 22)
			if name == "" {
				name = itoa(uid)
			}
		}
		result += fmt.Sprintf("\n🎉 <a href=\"tg://user?id=%d\">%s</a>", uid, esc(name))
	}
	return result
}

func (s *Service) checkDrawChannel(ctx context.Context, actor, id int64, push bool) (string, error) {
	if id >= 0 {
		return "", bad("请填写公共频道的数字 ID")
	}
	a, err := s.Access(ctx, actor, id, "settings")
	if err != nil || !a.Chat.IsChannel() {
		return "", denied("请先将你和机器人都设为该频道的管理员")
	}
	if push && (!a.Bot.Flags().CanPostMessages || !a.Member.Flags().CanPostMessages) {
		return "", denied("你和机器人都需要频道发布权限")
	}
	ch, err := s.tg.GetChat(ctx, id)
	if err != nil || ch.ID != id || ch.Type != "channel" || ch.Username == "" {
		return "", bad("请使用有公开用户名的频道")
	}
	return ch.Username, nil
}

func (s *Service) pinDraw(ctx context.Context, id int64, mid int) bool {
	api, ok := s.tg.(tg.PinAPI)
	return ok && api.PinChatMessage(ctx, id, mid) == nil
}

func (s *Service) publishDraw(ctx context.Context, a Access, actor int64, d model.Lottery) error {
	id := a.Chat.ID
	opt := d.Options
	if (opt.PinPost || opt.PinResult) && (!a.Bot.Flags().CanPinMessages || !a.Member.Flags().CanPinMessages) {
		return denied("请检查置顶权限或关闭置顶设置")
	}
	if opt.Clean && (!a.Bot.Flags().CanDeleteMessages || !a.Member.Flags().CanDeleteMessages) {
		return denied("请检查删除消息权限或关闭删除口令")
	}
	if opt.Push || opt.ShowChannel {
		name, err := s.checkDrawChannel(ctx, actor, opt.ChannelID, opt.Push)
		if err != nil {
			return err
		}
		if name != opt.ChannelName {
			return bad("频道名称有变，请重新绑定")
		}
	}
	if d.Keyword == "" || d.Prize == "" || d.Slots < 1 || d.Slots > 30 || d.Limit < 0 || d.Limit > 0 && d.Limit < d.Slots {
		return bad("请检查抽奖条件和奖品数量")
	}
	d.Status = model.DrawPublishing
	d.Creator = actor
	d.RetryAt = time.Now().Add(2 * time.Minute)
	// 先在群内占用口令和草稿编号，避免重复点击发布两场。
	err := s.store.ChangeActivities(id, func(g *model.GroupActivities) error {
		if g.Options != opt || findDraw(g, d.ID) != nil {
			return errActivityChanged
		}
		if d.Limit == 0 && !d.Deadline.After(time.Now()) {
			return bad("开奖时间已过，请重新设置")
		}
		for _, other := range g.Draws {
			if (other.Status == model.DrawOpen || other.Status == model.DrawPublishing) && other.Keyword == d.Keyword {
				return bad("已有抽奖使用这个口令，请换一个")
			}
		}
		g.Draws = append([]model.Lottery{d}, g.Draws...)
		return nil
	})
	if err != nil {
		return err
	}
	request, stop := context.WithTimeout(ctx, 25*time.Second)
	defer stop()
	msg, sendErr := s.tg.SendMessage(request, id, drawPost(d), nil)
	if sendErr != nil || msg.MessageID <= 0 {
		_ = s.store.ChangeActivities(id, func(g *model.GroupActivities) error {
			item := findDraw(g, d.ID)
			if item == nil || item.Status != model.DrawPublishing {
				return errActivityChanged
			}
			item.Status = model.DrawCanceled
			item.RetryAt = time.Time{}
			item.Note = "群公告发布未确认，请核对群消息。"
			return nil
		})
		return bad("群公告发布未确认，已停止报名，请核对群消息")
	}
	d.MessageID = msg.MessageID
	d.Status = model.DrawOpen
	d.RetryAt = time.Time{}
	if opt.PinPost {
		d.PostPinned = s.pinDraw(request, id, msg.MessageID)
		if !d.PostPinned {
			d.Note = "发布置顶失败。"
		}
	}
	if opt.Push {
		post, err := s.tg.SendMessage(request, opt.ChannelID, "📣 <b>"+esc(a.Chat.Title)+"</b>\n"+drawPost(d), nil)
		if err != nil || post.MessageID <= 0 {
			d.Note += "频道推送未确认。"
		} else {
			d.ChannelMessageID = post.MessageID
		}
	}
	err = s.store.ChangeActivities(id, func(g *model.GroupActivities) error {
		item := findDraw(g, d.ID)
		if item == nil || item.Status != model.DrawPublishing {
			return errActivityChanged
		}
		*item = d
		return nil
	})
	if err != nil {
		_, _ = s.tg.EditMessageText(request, id, msg.MessageID, "抽奖保存失败，已取消。", nil)
		if d.ChannelMessageID > 0 {
			_, _ = s.tg.EditMessageText(request, opt.ChannelID, d.ChannelMessageID, "抽奖保存失败，已取消。", nil)
		}
		return bad("无法保存抽奖，请核对群公告")
	}
	return nil
}

// 在报名或到期的同一次持久化中锁定中奖结果。网络重试只重新展示结果。
func finishDraw(d *model.Lottery, now time.Time) error {
	pool := slices.Collect(maps.Keys(d.Participants))
	for len(pool) > 0 && len(d.Winners) < d.Slots {
		n, err := rand.Int(rand.Reader, big.NewInt(int64(len(pool))))
		if err != nil {
			return err
		}
		i := int(n.Int64())
		d.Winners = append(d.Winners, pool[i])
		pool[i] = pool[len(pool)-1]
		pool = pool[:len(pool)-1]
	}
	d.Participants = nil
	d.Status = model.DrawFinished
	d.RetryAt = now
	return nil
}

func (s *Service) joinDraw(m *tg.Message, key string) {
	id, uid := m.Chat.ID, m.From.ID
	clean := false
	err := s.store.ChangeActivities(id, func(g *model.GroupActivities) error {
		d := findDraw(g, key)
		now := time.Now()
		if d == nil || d.Status != model.DrawOpen || d.Due(now) || m.MessageID <= d.MessageID {
			return errActivityChanged
		}
		clean = d.Options.Clean
		if d.Participants[uid] {
			return errActivityChanged
		}
		d.Participants = maps.Clone(d.Participants)
		if d.Participants == nil {
			d.Participants = make(map[int64]bool)
		}
		d.Participants[uid] = true
		d.Count = len(d.Participants)
		if d.Limit > 0 && d.Count >= d.Limit {
			return finishDraw(d, now)
		}
		return nil
	})
	if err != nil && !errors.Is(err, errActivityChanged) {
		s.modlog(id, uid, "lottery", "failed", "保存报名失败")
		return
	}
	if clean {
		task := model.MessageDeletion{ChatID: id, MessageID: m.MessageID, DueAt: time.Now().Add(5 * time.Minute)}
		if s.store.PutMessageDeletion(task) != nil {
			s.modlog(id, uid, "lottery", "failed", "口令清理安排失败")
		}
	}
}

func matchReply(rules []model.GroupMessage, text string) *model.GroupMessage {
	text = strings.ToLower(trim(text))
	var partial *model.GroupMessage
	for i := range rules {
		r := &rules[i]
		if !r.Enabled || r.Keyword == "" {
			continue
		}
		k := strings.ToLower(r.Keyword)
		if r.Mode == "exact" && text == k {
			return r
		}
		if r.Mode == "contains" && partial == nil && strings.Contains(text, k) {
			partial = r
		}
	}
	return partial
}

func (s *Service) handleActivities(ctx context.Context, m *tg.Message) {
	text := trim(m.Text)
	if text == "" || strings.HasPrefix(text, "/") || m.MessageID <= 0 || m.From.ID <= 0 {
		return
	}
	id := m.Chat.ID
	g := s.store.Activities(id)
	for _, d := range g.Draws {
		if d.Status == model.DrawOpen && d.Keyword == text {
			s.joinDraw(m, d.ID)
			return
		}
	}
	r := matchReply(g.Replies, text)
	if r == nil {
		return
	}
	err := s.store.ChangeActivities(id, func(current *model.GroupActivities) error {
		selected := matchReply(current.Replies, text)
		if selected == nil || *selected != *r || slices.Contains(current.Replied, m.MessageID) {
			return errActivityChanged
		}
		current.Replied = append(current.Replied, m.MessageID)
		if len(current.Replied) > 256 {
			current.Replied = current.Replied[1:]
		}
		return nil
	})
	if err != nil {
		return
	}
	request, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if _, err := s.tg.SendMessage(request, id, esc(r.Text), nil); err != nil {
		s.modlog(id, m.From.ID, "reply", "failed", "自动回复发送失败")
	}
}

func (s *Service) runActivities(ctx context.Context) {
	now := time.Now()
	for id, group := range s.store.DueActivities(now) {
		for _, d := range group.Draws {
			if ctx.Err() != nil {
				return
			}
			if d.Due(now) {
				s.settleDraw(ctx, id, d.ID)
			}
		}
		for _, m := range group.Schedules {
			if ctx.Err() != nil {
				return
			}
			if m.Enabled && !now.Before(m.Next) {
				s.sendScheduled(ctx, id, m)
			}
		}
	}
}

func (s *Service) settleDraw(ctx context.Context, id int64, key string) {
	var d model.Lottery
	err := s.store.ChangeActivities(id, func(g *model.GroupActivities) error {
		item := findDraw(g, key)
		now := time.Now()
		if item == nil || !item.Due(now) {
			return errActivityChanged
		}
		if item.Status == model.DrawPublishing {
			item.Status = model.DrawCanceled
			item.Note = "发布中断，请检查群公告。"
			item.RetryAt = time.Time{}
			return nil
		}
		if item.Status == model.DrawOpen {
			if err := finishDraw(item, now); err != nil {
				return err
			}
		}
		item.Attempts++
		item.RetryAt = now.Add(time.Minute)
		d = *item
		return nil
	})
	if err != nil || d.MessageID == 0 {
		return
	}
	request, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	// 编辑原公告可安全重复执行，也能让旧消息明确显示报名已结束。
	_, err = s.tg.EditMessageText(request, id, d.MessageID, s.drawResult(d), nil)
	sent := err == nil || tg.IsMessageNotModified(err)
	channelOK := true
	if d.ChannelMessageID != 0 {
		_, err = s.tg.EditMessageText(request, d.Options.ChannelID, d.ChannelMessageID, "🎁 "+esc(d.Prize)+" · "+drawStatus(d), nil)
		channelOK = err == nil || tg.IsMessageNotModified(err)
	}
	// 仅解除由本场抽奖置顶的公告，重试频道更新时不重复改动置顶。
	pinUpdated := d.PinUpdated
	if sent && !pinUpdated {
		switch {
		case d.Status == model.DrawFinished && d.Options.PinResult:
			pinUpdated = s.pinDraw(request, id, d.MessageID)
		case d.PostPinned:
			if api, ok := s.tg.(interface {
				UnpinChatMessage(context.Context, int64, int) error
			}); ok {
				pinUpdated = api.UnpinChatMessage(request, id, d.MessageID) == nil
			}
		default:
			pinUpdated = true
		}
	}
	_ = s.store.ChangeActivities(id, func(g *model.GroupActivities) error {
		item := findDraw(g, key)
		if item == nil || d.Attempts != item.Attempts {
			return errActivityChanged
		}
		item.PinUpdated = pinUpdated
		if sent && channelOK && pinUpdated || item.Attempts >= 5 {
			item.RetryAt = time.Time{}
			if !sent {
				item.Note += "群公告更新失败，可在此查看结果。"
			}
			if !channelOK {
				item.Note += "频道公告更新失败。"
			}
			if sent && !pinUpdated {
				item.Note += "公告置顶状态更新失败，请手动检查。"
			}
		}
		return nil
	})
}

func nextOccurrence(m model.GroupMessage, now time.Time) time.Time {
	if m.Mode == "once" || m.Next.After(now) {
		return m.Next
	}
	period := 24 * time.Hour
	if m.Mode == "weekly" {
		period *= 7
	}
	return m.Next.Add((now.Sub(m.Next)/period + 1) * period)
}

func (s *Service) sendScheduled(ctx context.Context, id int64, m model.GroupMessage) {
	// 先领取本期任务，重复调度与重启不会再次发送同一期。
	err := s.store.ChangeActivities(id, func(g *model.GroupActivities) error {
		for i := range g.Schedules {
			item := &g.Schedules[i]
			if *item != m {
				continue
			}
			item.Revision++
			item.Enabled = m.Mode != "once"
			item.Next = nextOccurrence(m, time.Now())
			item.LastError = true
			return nil
		}
		return errActivityChanged
	})
	if err != nil {
		return
	}
	request, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	if _, err := s.tg.SendMessage(request, id, esc(m.Text), nil); err != nil {
		s.modlog(id, 0, "schedule", "failed", "本期定时消息发送未确认")
		return
	}
	_ = s.store.ChangeActivities(id, func(g *model.GroupActivities) error {
		for i := range g.Schedules {
			item := &g.Schedules[i]
			if item.ID == m.ID && item.Revision == m.Revision+1 {
				item.LastError = false
				return nil
			}
		}
		return errActivityChanged
	})
}
