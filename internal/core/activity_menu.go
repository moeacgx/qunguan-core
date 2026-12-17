package core

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

const activityTool = "group-activity"

// 私聊向导沿用面板已有的输入状态，每一步带独立编号，避免旧确认按钮提交新草稿。
type activityDraft struct {
	Kind    string
	Step    string
	Token   string
	Draw    model.Lottery
	Message model.GroupMessage
}

type activityMenu struct {
	id      int64
	user    int64
	mid     int
	service *Service
}

func activityButton(id int64, label, action string) tg.InlineButton {
	return btn(label, "ax:"+itoa(id)+":"+action)
}

func activityBack(id int64, screen string) tg.InlineButton {
	return btn("🔙 返回", "nav:"+itoa(id)+":"+screen)
}

func (a activityMenu) show(ctx context.Context, text string, kb *tg.InlineKeyboard) {
	a.service.present(ctx, a.user, a.user, a.mid, text, kb, a.id)
}

func pageBounds(page, total int) (int, int) {
	if page < 0 || page > (total-1)/8 {
		page = 0
	}
	start := page * 8
	return start, min(total, start+8)
}

func addPageButtons(kb *tg.InlineKeyboard, id int64, action string, start, end, total int) {
	var buttons []tg.InlineButton
	if start > 0 {
		buttons = append(buttons, activityButton(id, "⬅️ 上一页", action+":"+strconv.Itoa(start/8-1)))
	}
	if end < total {
		buttons = append(buttons, activityButton(id, "下一页 ➡️", action+":"+strconv.Itoa(start/8+1)))
	}
	if len(buttons) > 0 {
		kb.InlineKeyboard = append(kb.InlineKeyboard, buttons)
	}
}

func drawStatus(d model.Lottery) string {
	switch d.Status {
	case model.DrawCanceled:
		return "已取消"
	case model.DrawFinished:
		return "已开奖"
	case model.DrawPublishing:
		return "发布中"
	default:
		return "未开奖"
	}
}

func (s *Service) activityHome(chat model.Chat, kind string, page int) (string, *tg.InlineKeyboard) {
	id := chat.ID
	g := s.store.Activities(id)
	if kind != "lottery" {
		return messageList(id, kind, g, page)
	}
	finished, canceled := 0, 0
	for _, d := range g.Draws {
		switch d.Status {
		case model.DrawFinished:
			finished++
		case model.DrawCanceled:
			canceled++
		}
	}
	text := fmt.Sprintf("🎁 <b>[%s] 抽奖</b>\n\n创建的抽奖次数：%d\n\n已开奖：%d\n未开奖：%d\n已取消：%d", esc(clip(chat.Title, 36)), len(g.Draws), finished, len(g.Draws)-finished-canceled, canceled)
	return text, keyboard(
		row(activityButton(id, "➕ 发起抽奖", "types"), activityButton(id, "📕 抽奖记录", "records:all:0")),
		row(activityButton(id, "⚙️ 抽奖设置", "options"), btn("🏠 返回首页", "home:"+itoa(id))),
	)
}

var drawKinds = []string{"🔥 通用抽奖", "Ⓜ️ 积分抽奖", "🥰 群活跃抽奖", "🪁 邀请人数抽奖", "🙋 指定群报到抽奖", "🎰 娱乐抽奖"}

func (a activityMenu) drawTypes(ctx context.Context) {
	var actions []tg.InlineButton
	for i, name := range drawKinds {
		if i == 0 {
			actions = append(actions, activityButton(a.id, name, "methods"))
		} else {
			actions = append(actions, activityButton(a.id, name, "later"))
		}
	}
	kb := two(actions...)
	kb.InlineKeyboard = append(kb.InlineKeyboard, row(activityBack(a.id, "lottery")))
	a.show(ctx, "🎁 <b>发起抽奖</b>\n\n🔥 通用抽奖\n群员发送指定口令参与，支持满人或定时开奖。\n\n其他五种玩法筹备中。", kb)
}

func (a activityMenu) drawRecords(ctx context.Context, filter string, page int) {
	g := a.service.store.Activities(a.id)
	var matches []model.Lottery
	for _, d := range g.Draws {
		if filter == "all" || filter == d.Status || filter == model.DrawOpen && d.Status == model.DrawPublishing {
			matches = append(matches, d)
		}
	}
	var tabs []tg.InlineButton
	for _, item := range []struct{ key, title string }{{"all", "全部"}, {model.DrawOpen, "未开奖"}, {model.DrawFinished, "已开奖"}, {model.DrawCanceled, "已取消"}} {
		tabs = append(tabs, activityButton(a.id, mark(item.key == filter, item.title), "records:"+item.key+":0"))
	}
	kb := keyboard(tabs)
	start, end := pageBounds(page, len(matches))
	for _, d := range matches[start:end] {
		label := fmt.Sprintf("%s · %s · %d 人", drawStatus(d), clip(d.Prize, 15), d.Count)
		kb.InlineKeyboard = append(kb.InlineKeyboard, row(activityButton(a.id, label, "draw:"+d.ID)))
	}
	addPageButtons(kb, a.id, "records:"+filter, start, end, len(matches))
	kb.InlineKeyboard = append(kb.InlineKeyboard, row(activityBack(a.id, "lottery")))
	a.show(ctx, fmt.Sprintf("📕 <b>抽奖记录</b>\n\n共 %d 场", len(matches)), kb)
}

func (a activityMenu) drawDetail(ctx context.Context, action, key string) error {
	s := a.service
	if action == "cancel" {
		err := s.store.ChangeActivities(a.id, func(g *model.GroupActivities) error {
			d := findDraw(g, key)
			if d == nil || d.Status != model.DrawOpen || d.Due(time.Now()) {
				return errActivityChanged
			}
			d.Status = model.DrawCanceled
			d.Participants = nil
			d.RetryAt = time.Now()
			return nil
		})
		if err != nil {
			return err
		}
	}
	g := s.store.Activities(a.id)
	d := findDraw(&g, key)
	if d == nil {
		return bad("找不到这场抽奖")
	}
	if action == "askcancel" && d.Status == model.DrawOpen {
		a.show(ctx, fmt.Sprintf("<b>确认取消「%s」？</b>\n\n已有 %d 人参与。取消后停止报名，保留记录。", esc(d.Prize), d.Count), keyboard(row(activityButton(a.id, "确认取消", "cancel:"+key), activityButton(a.id, "继续抽奖", "draw:"+key))))
		return nil
	}
	text := drawPost(*d) + fmt.Sprintf("\n\n%s · %d 人参与", drawStatus(*d), d.Count)
	if d.Status == model.DrawFinished {
		text = s.drawResult(*d)
	}
	if d.Note != "" {
		text += "\n⚠️ " + esc(d.Note)
	}
	kb := keyboard()
	if d.Status == model.DrawOpen {
		kb.InlineKeyboard = append(kb.InlineKeyboard, row(activityButton(a.id, "🔄 刷新人数", "draw:"+key), activityButton(a.id, "取消抽奖", "askcancel:"+key)))
	}
	kb.InlineKeyboard = append(kb.InlineKeyboard, row(activityButton(a.id, "📕 抽奖记录", "records:all:0"), activityBack(a.id, "lottery")))
	a.show(ctx, text, kb)
	return nil
}

func optionValues(opt *model.LotteryOptions) []*bool {
	return []*bool{&opt.PinPost, &opt.PinResult, &opt.Clean, &opt.ShowChannel, &opt.Push}
}

var optionTitles = []string{"🔝 发布置顶", "🔝 结果置顶", "🧹 删除口令", "📣 显示频道", "📥 推送频道"}

func optionSummary(opt model.LotteryOptions) string {
	var selected []string
	for i, flag := range optionValues(&opt) {
		if *flag {
			selected = append(selected, optionTitles[i])
		}
	}
	if len(selected) == 0 {
		return "附加设置已关闭"
	}
	return strings.Join(selected, " · ")
}

func (a activityMenu) options(ctx context.Context, access Access, args []string) error {
	opt := a.service.store.Activities(a.id).Options
	if len(args) > 0 {
		if len(args) != 3 || args[1] != "1" && args[1] != "0" {
			return bad("按钮无效")
		}
		idx, err := strconv.Atoi(args[0])
		values := optionValues(&opt)
		if err != nil || idx < 0 || idx >= len(values) || args[2] != settingsFingerprint(opt) {
			return errActivityChanged
		}
		enable := args[1] == "1"
		if enable && idx >= 3 && opt.ChannelID == 0 {
			return bad("请先绑定公共抽奖频道")
		}
		if enable && idx < 2 && (!access.Bot.Flags().CanPinMessages || !access.Member.Flags().CanPinMessages) {
			return denied("你和机器人都需要置顶权限")
		}
		if enable && idx == 2 && (!access.Bot.Flags().CanDeleteMessages || !access.Member.Flags().CanDeleteMessages) {
			return denied("你和机器人都需要删除消息权限")
		}
		*values[idx] = enable
		err = a.service.store.ChangeActivities(a.id, func(g *model.GroupActivities) error {
			if settingsFingerprint(g.Options) != args[2] {
				return errActivityChanged
			}
			g.Options = opt
			return nil
		})
		if err != nil {
			return err
		}
	}
	text := "⚙️ <b>抽奖设置</b>\n\n新建抽奖时生效。开启删除口令后，参与消息会在 5 分钟后删除。\n\n显示频道会在公告中附上频道名，推送频道会同步发布公告。"
	channel := "🔗 绑定抽奖频道"
	if opt.ChannelID != 0 {
		channel = "🔗 @" + opt.ChannelName + " · 修改"
	}
	kb := keyboard()
	for i, value := range optionValues(&opt) {
		prefix := "ax:" + itoa(a.id) + ":options:" + strconv.Itoa(i) + ":"
		suffix := ":" + settingsFingerprint(opt)
		kb.InlineKeyboard = append(kb.InlineKeyboard, switchRow(itoa(a.id), optionTitles[i], *value, prefix+"1"+suffix, prefix+"0"+suffix))
	}
	kb.InlineKeyboard = append(kb.InlineKeyboard, row(activityButton(a.id, channel, "bind")), row(activityBack(a.id, "lottery")))
	a.show(ctx, text, kb)
	return nil
}

func (s *Service) activityCallback(ctx context.Context, q *tg.CallbackQuery, private int64, mid int, rest string) error {
	id, raw, err := splitChatRest(rest)
	if err != nil {
		return err
	}
	if err = s.policyTarget(q, private, mid, id); err != nil {
		return err
	}
	access, err := s.Access(ctx, q.From.ID, id, "settings")
	if err != nil {
		return err
	}
	if !access.Chat.IsGroup() {
		return denied("请先选择群组")
	}
	a := activityMenu{id: id, user: q.From.ID, mid: mid, service: s}
	parts := strings.Split(raw, ":")
	action, args := parts[0], parts[1:]
	if action == "step" && len(args) == 2 {
		p, ok := s.store.Panel(a.user)
		var draft activityDraft
		if !ok || !validActivityPanel(p, a) || json.Unmarshal([]byte(p.ToolExpected), &draft) != nil || args[0] != draft.Token {
			return errActivityChanged
		}
		return a.advance(ctx, access, draft, args[1], "")
	}
	if action == "later" {
		return bad("这个玩法正在筹备中，先试试通用抽奖吧。")
	}
	s.clearToolInput(a.user)
	switch action {
	case "types":
		a.drawTypes(ctx)
	case "methods":
		a.show(ctx, "🎁 <b>创建通用抽奖</b>\n\n群员在群里回复指定口令参与。\n\n请选择开奖方式。", keyboard(row(activityButton(id, "满人开奖", "full"), activityButton(id, "定时开奖", "timed")), row(activityButton(id, "🔙 返回选择抽奖类型", "types"))))
	case "full", "timed", "bind":
		draft := activityDraft{Kind: "lottery", Step: action, Draw: model.Lottery{ID: newID(), Options: s.store.Activities(id).Options}}
		return a.prompt(ctx, draft)
	case "options":
		return a.options(ctx, access, args)
	case "records":
		if len(args) != 2 {
			return bad("记录按钮无效")
		}
		page, err := strconv.Atoi(args[1])
		if err != nil {
			return bad("页码无效")
		}
		a.drawRecords(ctx, args[0], page)
	case "draw", "askcancel", "cancel":
		if len(args) != 1 {
			return bad("记录按钮无效")
		}
		return a.drawDetail(ctx, action, args[0])
	case "reply", "schedule":
		return a.messageAction(ctx, action, args)
	default:
		return bad("按钮无效")
	}
	return nil
}

func validActivityPanel(p model.Panel, a activityMenu) bool {
	return p.ToolKind == activityTool && p.PrivateChatID == a.user && p.ToolChat == a.id && p.SelectedChat == a.id && p.MessageID == a.mid && p.ToolPromptID == a.mid && time.Now().Before(p.ToolExpiresAt)
}

func (s *Service) activityInput(ctx context.Context, m *tg.Message, command string) bool {
	if m.Chat.ID != m.From.ID || command == "start" || command == "panel" {
		return false
	}
	p, ok := s.store.Panel(m.From.ID)
	if !ok || p.ToolKind != activityTool {
		return false
	}
	a := activityMenu{id: p.SelectedChat, user: m.From.ID, mid: p.MessageID, service: s}
	if m.ReplyToMessage != nil && m.ReplyToMessage.MessageID != a.mid && command != "cancel" {
		_, _ = s.tg.SendMessage(ctx, a.user, "请回复最新一条设置提示，或发送 /cancel 退出。", nil)
		return true
	}
	if command == "cancel" {
		s.clearToolInput(a.user)
		_ = s.showScreen(ctx, a.user, a.user, 0, a.id, "home")
		return true
	}
	var d activityDraft
	if !validActivityPanel(p, a) || json.Unmarshal([]byte(p.ToolExpected), &d) != nil {
		s.clearToolInput(a.user)
		_, _ = s.tg.SendMessage(ctx, a.user, "输入已过期，发送 /start 重新打开。", nil)
		return true
	}
	access, err := s.Access(ctx, a.user, a.id, "settings")
	if err == nil && !access.Chat.IsGroup() {
		err = denied("请选择群组")
	}
	if err == nil {
		current, exists := s.store.Panel(a.user)
		if !exists || !validActivityPanel(current, a) || current.ToolExpected != p.ToolExpected {
			return true
		}
		a.mid = 0
		err = a.advance(ctx, access, d, "input", trim(m.Text))
	}
	if err != nil {
		_, _ = s.tg.SendMessage(ctx, a.user, esc(err.Error()), nil)
	}
	return true
}

func (a activityMenu) prompt(ctx context.Context, d activityDraft) error {
	d.Token = newID()
	step := func(label, action string) tg.InlineButton {
		return activityButton(a.id, label, "step:"+d.Token+":"+action)
	}
	text := "<b>" + panelScreens[d.Kind] + "</b>\n\n"
	kb := keyboard()
	switch d.Step {
	case "bind":
		text += "请发送你和机器人共同管理的公共频道 ID。发送 0 解除绑定。"
	case "full":
		text += "👉 请回复多少人参与后开奖。"
	case "timed":
		text += "请回复开奖时间（北京时间）。\n例如 <code>" + time.Now().In(statisticsZone).Add(time.Hour).Format("2006-01-02 15:04:05") + "</code>"
	case "key":
		text += "请发送参与口令，例如 <code>参加抽奖</code>。"
	case "prize":
		text += "请发送奖品名称。"
	case "slots":
		text += "请发送中奖人数，每人限中一次（1–30 人）。"
	case "publish":
		text = "<b>确认发布到「" + esc(clip(a.service.chatTitle(a.id), 32)) + "」</b>\n\n" + drawPost(d.Draw) + "\n\n" + optionSummary(d.Draw.Options)
		if d.Draw.Options.Push {
			text += "\n同步发布到 @" + esc(d.Draw.Options.ChannelName)
		}
		kb.InlineKeyboard = append(kb.InlineKeyboard, row(step("🎁 确认发布", "publish")))
	case "test":
		text += "发送一条群消息，私聊查看匹配结果。"
	case "mode":
		if d.Kind == "reply" {
			text += "请选择关键词匹配方式。"
			kb.InlineKeyboard = append(kb.InlineKeyboard, row(step(mark(d.Message.Mode == "exact", "完全匹配"), "exact"), step(mark(d.Message.Mode == "contains", "包含关键词"), "contains")))
		} else {
			text += "请选择发送频率（北京时间）。"
			kb.InlineKeyboard = append(kb.InlineKeyboard, row(step("单次", "once"), step("每天", "daily"), step("每周", "weekly")))
		}
	case "keyword":
		text += "请发送触发关键词。"
	case "when":
		text += "请发送首次发送时间（北京时间）。\n例如 <code>" + time.Now().In(statisticsZone).Add(time.Hour).Format("2006-01-02 15:04") + "</code>"
		if d.Message.Mode == "daily" {
			text += "\n每天发送也可以直接输入 <code>09:00</code>。"
		}
		if d.Message.Mode == "weekly" {
			text += "\n之后每周同一天、同一时间发送。"
		}
	case "text":
		text += "请发送消息内容（最多 1500 字）。"
	case "save":
		text += esc(messageSummary(d.Message))
		if d.Kind == "schedule" && d.Message.Mode != "once" {
			text += "\n首次发送（北京时间）\n" + d.Message.Next.In(statisticsZone).Format("2006-01-02 15:04:05")
		}
		text += "\n\n" + esc(d.Message.Text)
		if d.Kind == "reply" {
			kb.InlineKeyboard = append(kb.InlineKeyboard, row(step("💬 试发匹配", "trial")))
		}
		label := "✅ 保存并开启"
		if !d.Message.Enabled {
			label = "💾 保存修改"
		}
		kb.InlineKeyboard = append(kb.InlineKeyboard, row(step(label, "save")))
	case "trial":
		text += "输入一句话，试试这条回复规则。"
	default:
		return bad("创建步骤已过期")
	}
	if d.Message.Revision > 0 {
		switch d.Step {
		case "keyword", "when", "text":
			value := d.Message.Keyword
			if d.Step == "when" {
				value = d.Message.Next.In(statisticsZone).Format("2006-01-02 15:04:05")
			}
			if d.Step == "text" {
				value = d.Message.Text
			}
			text += "\n\n当前内容\n<code>" + esc(value) + "</code>"
			kb.InlineKeyboard = append(kb.InlineKeyboard, row(step("保留当前内容", "keep")))
		}
	}
	cancel := activityBack(a.id, d.Kind)
	cancel.Text = "❌ 取消"
	if d.Step == "bind" {
		cancel = activityButton(a.id, "❌ 取消", "options")
	}
	if d.Step == "full" || d.Step == "timed" {
		text += "\n\n发送 /cancel 返回首页。"
		kb.InlineKeyboard = append(kb.InlineKeyboard, row(activityButton(a.id, "🔙 上一步", "methods"), cancel))
	} else if previousStep(d) != "" {
		kb.InlineKeyboard = append(kb.InlineKeyboard, row(step("🔙 上一步", "back"), cancel))
	} else {
		kb.InlineKeyboard = append(kb.InlineKeyboard, row(cancel))
	}
	raw, err := json.Marshal(d)
	if err != nil {
		return err
	}
	prior, ok := a.service.store.Panel(a.user)
	if !ok || prior.SelectedChat != a.id || (a.mid != 0 && a.mid != prior.MessageID) {
		return errActivityChanged
	}
	page := a.service.prepareMenu(ctx, a.user, a.id, kb)
	if a.mid == 0 {
		msg, sendErr := a.service.tg.SendMessage(ctx, a.user, text, kb)
		if sendErr != nil || msg.MessageID <= 0 {
			return bad("发送输入提示失败，请重试")
		}
		a.mid = msg.MessageID
	} else {
		if _, editErr := a.service.tg.EditMessageText(ctx, a.user, a.mid, text, kb); editErr != nil && !tg.IsMessageNotModified(editErr) {
			return bad("面板已过期，请重新打开")
		}
	}
	a.service.publishMenu(a.user, a.mid, page)
	return a.service.store.UpdatePanel(a.user, func(p *model.Panel) error {
		if p.SelectedChat != a.id || p.MessageID != prior.MessageID || p.PrivateChatID != a.user || p.ToolExpected != prior.ToolExpected {
			return errActivityChanged
		}
		p.MessageID = a.mid
		p.ToolKind, p.ToolExpected, p.ToolChat, p.ToolPromptID = activityTool, string(raw), a.id, a.mid
		p.ToolExpiresAt = time.Now().Add(10 * time.Minute)
		return nil
	})
}

func previousStep(d activityDraft) string {
	switch d.Step {
	case "key":
		if d.Draw.Limit > 0 {
			return "full"
		}
		return "timed"
	case "prize":
		return "key"
	case "slots":
		return "prize"
	case "publish":
		return "slots"
	case "keyword", "when":
		return "mode"
	case "text":
		if d.Kind == "reply" {
			return "keyword"
		}
		return "when"
	case "save":
		return "text"
	case "trial":
		return "save"
	}
	return ""
}

func activityTime(input string, now time.Time, daily bool) (time.Time, error) {
	if daily && len(input) == 5 {
		t, err := time.ParseInLocation("15:04", input, statisticsZone)
		if err == nil {
			y, m, d := now.In(statisticsZone).Date()
			at := time.Date(y, m, d, t.Hour(), t.Minute(), 0, 0, statisticsZone)
			if !at.After(now) {
				at = at.AddDate(0, 0, 1)
			}
			return at, nil
		}
	}
	for _, format := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04"} {
		if t, err := time.ParseInLocation(format, input, statisticsZone); err == nil && t.After(now) {
			return t, nil
		}
	}
	return time.Time{}, bad("请按示例填写未来的北京时间")
}

func (a activityMenu) advance(ctx context.Context, access Access, d activityDraft, action, input string) error {
	if action == "back" && previousStep(d) != "" {
		d.Step = previousStep(d)
		return a.prompt(ctx, d)
	}
	if d.Kind != "lottery" {
		return a.advanceMessage(ctx, d, action, input)
	}
	if d.Step == "publish" {
		if action != "publish" {
			return bad("请点击确认发布或返回修改")
		}
		if err := a.service.publishDraw(ctx, access, a.user, d.Draw); err != nil {
			return err
		}
		a.service.clearToolInput(a.user)
		return a.drawDetail(ctx, "draw", d.Draw.ID)
	}
	if action != "input" || input == "" || strings.ContainsAny(input, "\r\n") {
		return bad("请发送一行文字或数字")
	}
	switch d.Step {
	case "bind":
		id, err := strconv.ParseInt(input, 10, 64)
		if err != nil {
			return bad("请输入数字频道 ID")
		}
		name := ""
		if id != 0 {
			name, err = a.service.checkDrawChannel(ctx, a.user, id, false)
			if err != nil {
				return err
			}
		}
		err = a.service.store.ChangeActivities(a.id, func(g *model.GroupActivities) error {
			if g.Options != d.Draw.Options {
				return errActivityChanged
			}
			g.Options.ChannelID, g.Options.ChannelName = id, name
			g.Options.Push, g.Options.ShowChannel = false, false
			return nil
		})
		if err != nil {
			return err
		}
		a.service.clearToolInput(a.user)
		return a.options(ctx, access, nil)
	case "full":
		n, err := strconv.Atoi(input)
		if err != nil || n < 1 || n > 1000000 {
			return bad("请输入 1 到 1000000 的参与人数")
		}
		d.Draw.Limit = n
		d.Step = "key"
	case "timed":
		t, err := activityTime(input, time.Now(), false)
		if err != nil {
			return err
		}
		d.Draw.Deadline = t
		d.Step = "key"
	case "key":
		if utf8.RuneCountInString(input) > 40 || strings.HasPrefix(input, "/") {
			return bad("口令限 40 字，请避开斜杠命令")
		}
		d.Draw.Keyword = input
		d.Step = "prize"
	case "prize":
		if utf8.RuneCountInString(input) > 80 {
			return bad("奖品名称最多 80 字")
		}
		d.Draw.Prize = input
		d.Step = "slots"
	case "slots":
		n, err := strconv.Atoi(input)
		if err != nil || n < 1 || n > 30 || d.Draw.Limit > 0 && n > d.Draw.Limit {
			return bad("中奖人数为 1–30 人，且不能超过参与人数")
		}
		d.Draw.Slots = n
		d.Step = "publish"
	default:
		return errActivityChanged
	}
	return a.prompt(ctx, d)
}
