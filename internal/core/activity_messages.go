package core

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

func activityMessages(group *model.GroupActivities, kind string) *[]model.GroupMessage {
	if kind == "reply" {
		return &group.Replies
	}
	return &group.Schedules
}

func messageSummary(m model.GroupMessage) string {
	switch m.Mode {
	case "contains":
		return "包含关键词 · " + m.Keyword
	case "exact":
		return "完全匹配 · " + m.Keyword
	case "daily":
		return "每天 · " + m.Next.In(statisticsZone).Format("15:04:05")
	case "weekly":
		t := m.Next.In(statisticsZone)
		day := []string{"日", "一", "二", "三", "四", "五", "六"}[t.Weekday()]
		return "每周" + day + " · " + t.Format("15:04:05")
	default:
		return "单次 · " + m.Next.In(statisticsZone).Format("2006-01-02 15:04:05")
	}
}

func messageList(id int64, kind string, group model.GroupActivities, page int) (string, *tg.InlineKeyboard) {
	list := *activityMessages(&group, kind)
	count := 0
	for _, item := range list {
		if item.Enabled {
			count++
		}
	}
	description := "按北京时间在群里发送消息。"
	if kind == "reply" {
		description = "群员发送关键词时自动回复，优先完全匹配。"
	}
	text := fmt.Sprintf("<b>%s</b>\n\n%s\n\n已开启 %d / %d 条", panelScreens[kind], description, count, len(list))
	kb := keyboard(row(activityButton(id, "➕ 添加"+map[string]string{"reply": "回复", "schedule": "定时消息"}[kind], kind+":add")))
	start, end := pageBounds(page, len(list))
	for _, m := range list[start:end] {
		label := messageSummary(m)
		if kind == "schedule" {
			label += " · " + strings.Join(strings.Fields(m.Text), " ")
		}
		label = clip(label, 28)
		if m.LastError {
			label = "⚠️ " + label
		} else if m.Enabled {
			label = "✅ " + label
		} else {
			label = "⏸ " + label
		}
		kb.InlineKeyboard = append(kb.InlineKeyboard, row(activityButton(id, label, kind+":view:"+m.ID)))
	}
	addPageButtons(kb, id, kind+":page", start, end, len(list))
	if kind == "reply" {
		kb.InlineKeyboard = append(kb.InlineKeyboard, row(activityButton(id, "💬 试发消息", "reply:test")))
	}
	kb.InlineKeyboard = append(kb.InlineKeyboard, row(btn("🔙 返回", "home:"+itoa(id))))
	return text, kb
}

func (a activityMenu) showMessage(ctx context.Context, kind string, m model.GroupMessage) {
	head := "<b>" + panelScreens[kind] + "</b>"
	text := menuBody(head, esc(messageSummary(m)), m.Enabled) + "\n\n" + esc(m.Text)
	if kind == "schedule" && m.Enabled {
		text += "\n\n下次发送（北京时间）\n" + m.Next.In(statisticsZone).Format("2006-01-02 15:04:05")
	}
	if m.LastError {
		text += "\n⚠️ 上次发送未确认，请核对群消息。"
	}
	prefix := "ax:" + itoa(a.id) + ":" + kind + ":"
	suffix := ":" + m.ID + ":" + strconv.Itoa(m.Revision)
	kb := keyboard(
		switchRow(itoa(a.id), "状态", m.Enabled, prefix+"on"+suffix, prefix+"off"+suffix),
		row(btn("✏️ 修改", prefix+"edit"+suffix), btn("🗑 删除", prefix+"ask"+suffix)),
		row(activityBack(a.id, kind)),
	)
	a.show(ctx, text, kb)
}

func (a activityMenu) messageAction(ctx context.Context, kind string, args []string) error {
	if len(args) == 0 {
		return bad("按钮无效")
	}
	group := a.service.store.Activities(a.id)
	action := args[0]
	switch action {
	case "add":
		return a.prompt(ctx, activityDraft{Kind: kind, Step: "mode", Message: model.GroupMessage{ID: newID(), Enabled: true}})
	case "test":
		if kind != "reply" {
			return bad("按钮无效")
		}
		return a.prompt(ctx, activityDraft{Kind: kind, Step: "test"})
	case "page":
		if len(args) != 2 {
			return bad("页码无效")
		}
		page, err := strconv.Atoi(args[1])
		if err != nil {
			return bad("页码无效")
		}
		body, kb := messageList(a.id, kind, group, page)
		a.show(ctx, body, kb)
		return nil
	}
	if len(args) < 2 {
		return bad("按钮无效")
	}
	list := *activityMessages(&group, kind)
	index := slices.IndexFunc(list, func(m model.GroupMessage) bool { return m.ID == args[1] })
	if index < 0 {
		return errActivityChanged
	}
	m := list[index]
	if action == "view" {
		a.showMessage(ctx, kind, m)
		return nil
	}
	if len(args) != 3 || args[2] != strconv.Itoa(m.Revision) {
		return errActivityChanged
	}
	switch action {
	case "edit":
		return a.prompt(ctx, activityDraft{Kind: kind, Step: "mode", Message: m})
	case "ask":
		a.show(ctx, "<b>确认删除这条"+map[string]string{"schedule": "定时消息", "reply": "自动回复"}[kind]+"？</b>\n\n"+esc(messageSummary(m))+"\n"+esc(m.Text), keyboard(row(
			activityButton(a.id, "确认删除", kind+":del:"+m.ID+":"+args[2]), activityButton(a.id, "取消", kind+":view:"+m.ID))))
		return nil
	case "on", "off", "del":
		if action == "on" && kind == "schedule" {
			m.Next = nextOccurrence(m, time.Now())
			if !m.Next.After(time.Now()) {
				return bad("发送时间已过，请修改时间")
			}
		}
		m.Enabled = action == "on"
		return a.saveMessage(ctx, kind, m, action == "del")
	default:
		return bad("按钮无效")
	}
}

func (a activityMenu) saveMessage(ctx context.Context, kind string, m model.GroupMessage, remove bool) error {
	err := a.service.store.ChangeActivities(a.id, func(g *model.GroupActivities) error {
		list := activityMessages(g, kind)
		index := -1
		for i, other := range *list {
			if other.ID == m.ID {
				index = i
				continue
			}
			if !remove && kind == "reply" && other.Mode == m.Mode && strings.EqualFold(other.Keyword, m.Keyword) {
				return bad("已存在相同的关键词和匹配方式")
			}
		}
		if index < 0 && (m.Revision != 0 || remove) || index >= 0 && (*list)[index].Revision != m.Revision {
			return errActivityChanged
		}
		if remove {
			*list = slices.Delete(*list, index, index+1)
			return nil
		}
		if kind == "schedule" && m.Enabled && !m.Next.After(time.Now()) {
			return bad("请重新设置未来的发送时间")
		}
		m.Revision++
		if index < 0 {
			*list = append([]model.GroupMessage{m}, *list...)
		} else {
			(*list)[index] = m
		}
		return nil
	})
	if err != nil {
		return err
	}
	a.service.clearToolInput(a.user)
	if remove {
		body, kb := messageList(a.id, kind, a.service.store.Activities(a.id), 0)
		a.show(ctx, body, kb)
	} else {
		a.showMessage(ctx, kind, m)
	}
	return nil
}

func (a activityMenu) advanceMessage(ctx context.Context, d activityDraft, action, input string) error {
	m := &d.Message
	if action == "keep" && m.Revision > 0 {
		switch d.Step {
		case "when":
			input = m.Next.In(statisticsZone).Format("2006-01-02 15:04:05")
		case "keyword":
			input = m.Keyword
		case "text":
			input = m.Text
		default:
			return errActivityChanged
		}
		action = "input"
	}
	if d.Step != "mode" && d.Step != "save" && (action != "input" || input == "") {
		return bad("请按提示发送文字")
	}
	switch d.Step {
	case "mode":
		if d.Kind == "reply" && (action == "exact" || action == "contains") {
			d.Step = "keyword"
		} else if d.Kind == "schedule" && (action == "once" || action == "daily" || action == "weekly") {
			d.Step = "when"
		} else {
			return bad("请选择上方的模式")
		}
		m.Mode = action
	case "keyword":
		if utf8.RuneCountInString(input) > 80 || strings.ContainsAny(input, "\r\n") || strings.HasPrefix(input, "/") {
			return bad("请发送 1–80 字的单行关键词，避开斜杠命令")
		}
		m.Keyword = input
		d.Step = "text"
	case "when":
		next, err := activityTime(input, time.Now(), m.Mode == "daily")
		if err != nil {
			return err
		}
		m.Next = next
		m.LastError = false
		d.Step = "text"
	case "text":
		if utf8.RuneCountInString(input) > 1500 {
			return bad("内容最多 1500 字")
		}
		m.Text = input
		d.Step = "save"
	case "save":
		if action == "save" {
			return a.saveMessage(ctx, d.Kind, *m, false)
		}
		if action != "trial" || d.Kind != "reply" {
			return bad("请选择保存或返回修改")
		}
		d.Step = "trial"
	case "test", "trial":
		rules := a.service.store.Activities(a.id).Replies
		if d.Step == "trial" {
			test := *m
			test.Enabled = true
			rules = []model.GroupMessage{test}
		}
		result := "没有匹配的回复。"
		if r := matchReply(rules, input); r != nil {
			result = "<b>匹配结果</b>\n\n" + esc(r.Text)
		}
		if d.Step == "trial" {
			if _, err := a.service.tg.SendMessage(ctx, a.user, result, nil); err != nil {
				return bad("试发失败，请重试")
			}
			d.Step = "save"
			return a.prompt(ctx, d)
		}
		a.service.clearToolInput(a.user)
		a.show(ctx, result, oneEach(activityButton(a.id, "💬 再试一次", "reply:test"), activityBack(a.id, "reply")))
		return nil
	default:
		return errActivityChanged
	}
	return a.prompt(ctx, d)
}
