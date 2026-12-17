package core

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

func btn(text, data string) tg.InlineButton {
	return tg.InlineButton{Text: text, CallbackData: data}
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func two(items ...tg.InlineButton) *tg.InlineKeyboard {
	if len(items) == 0 {
		return nil
	}
	var rows [][]tg.InlineButton
	var row []tg.InlineButton
	for _, b := range items {
		row = append(row, b)
		if len(row) == 2 {
			rows = append(rows, row)
			row = nil
		}
	}
	if len(row) > 0 {
		rows = append(rows, row)
	}
	return &tg.InlineKeyboard{InlineKeyboard: rows}
}

func mark(on bool, label string) string {
	if on {
		return "● " + label
	}
	return label
}

func markIcon(on bool, icon, label string) string {
	if on {
		return mark(true, label)
	}
	return icon + " " + label
}

func (s *Service) showList(ctx context.Context, userID, privateChat int64, messageID int) {
	text, kb := s.listView(ctx, userID)
	s.present(ctx, userID, privateChat, messageID, text, kb, 0)
}

func (s *Service) listView(ctx context.Context, userID int64) (string, *tg.InlineKeyboard) {
	chats, _ := s.VisibleChats(ctx, userID)
	return s.renderList(userID, chats)
}

// renderList draws the first screen from an already resolved chat set.
func (s *Service) renderList(userID int64, chats []ChatView) (string, *tg.InlineKeyboard) {
	var b []tg.InlineButton
	intro := "<b>群管助手就绪</b>"
	if len(chats) == 0 {
		intro += "\n还没有可管理的群组或频道。先添加机器人并设为管理员，授权后会自动出现；也可点“刷新列表”。"
		return intro, s.listKeyboard(nil)
	}
	intro += "\n选择要管理的群组或频道："
	for _, c := range chats {
		if c.Chat.Removed && userID != s.owner {
			continue
		}
		label := "👥 群 "
		if c.Chat.IsChannel() {
			label = "📢 频道 "
		}
		title := c.Chat.Title
		if title == "" {
			title = itoa(c.Chat.ID)
		}
		if utf8.RuneCountInString(title) > 16 {
			title = string([]rune(title)[:16])
		}
		if c.ReadOnly {
			if c.Chat.IsChannel() {
				label = "👁 只读频道 "
			} else {
				label = "👁 只读群 "
			}
		}
		b = append(b, btn(label+title, "sel:"+itoa(c.Chat.ID)))
	}
	return intro, s.listKeyboard(b)
}

func (s *Service) showScreen(ctx context.Context, userID, privateChat int64, messageID int, chatID int64, screen string) error {
	acc, err := s.Access(ctx, userID, chatID, "view")
	if err != nil {
		return err
	}
	if userID != s.owner && (acc.ReadOnly || !acc.Member.IsManager()) {
		return denied("你已没有该聊天的管理权限")
	}
	if _, ok := panelScreens[screen]; !ok {
		return bad("没有这项功能")
	}
	if screen == "new-member" && acc.Chat.Type != "supergroup" {
		return denied("新成员限制仅适用于超级群")
	}
	if acc.Chat.IsChannel() && groupOnly(screen) {
		return denied("频道没有这项群功能")
	}
	text, kb := s.renderScreen(acc, screen)
	if acc.ReadOnly {
		kb = two(btn("🔄 切换", "list"), btn("↩️ 返回", "list"))
	}
	s.present(ctx, userID, privateChat, messageID, text, kb, chatID)
	return nil
}

func groupOnly(screen string) bool {
	switch screen {
	case "verify", "welcome", "nick", "bio", "speech", "rules-message", "rules-nickname", "rules-bio", "joinreq", "control", "statistics", "members", "night", "spam", "spam-penalty", "new-member":
		return true
	default:
		return false
	}
}

// panelScreens are the private-panel pages that already have a working action.
// Anything else is rejected instead of being rendered as a home screen.
var panelScreens = map[string]struct{}{
	"home": {}, "verify": {}, "welcome": {}, "keyword": {}, "ad": {},
	"nick": {}, "bio": {}, "speech": {}, "rules-message": {}, "rules-nickname": {}, "rules-bio": {},
	"joinreq": {}, "control": {}, "statistics": {}, "members": {}, "night": {}, "spam": {}, "spam-penalty": {}, "new-member": {},
}

func (s *Service) renderScreen(acc Access, screen string) (string, *tg.InlineKeyboard) {
	st := s.store.Settings(acc.Chat.ID)
	head := s.head(acc, st)
	id := itoa(acc.Chat.ID)
	back := btn("↩️ 返回", "home:"+id)
	switch screen {
	case "control":
		return s.renderControl(head, id, st)
	case "statistics":
		return s.renderStatistics(head, id, st)
	case "members":
		return renderMemberStatistics(head, id, st)
	case "spam", "spam-penalty":
		return renderSpam(head, id, st.AntiSpam, screen == "spam-penalty")
	case "new-member":
		return renderNewMemberRestriction(head, id, *st.NewMemberRestriction)
	case "night":
		return renderNight(head, id, st)
	case "verify":
		body := head + fmt.Sprintf("\n\n入群验证：%s\n类型：%s\n超时：%d 秒\n问答：%s",
			onOff(st.VerifyEnabled), verifyLabel(st.VerifyType), st.VerifyTimeoutSec, qaState(st))
		return body, two(
			btn(toggleText(st.VerifyEnabled, "🛡️ 验证"), "tg:"+id+":verify"),
			btn("⏱️ 超时 "+strconv.Itoa(st.VerifyTimeoutSec)+" 秒", "to:"+id),
			btn(markIcon(st.VerifyType == "image", "🖼️", "图片"), "vt:"+id+":image"),
			btn(markIcon(st.VerifyType == "grid", "🔲", "网格"), "vt:"+id+":grid"),
			btn(markIcon(st.VerifyType == "math", "➗", "算术"), "vt:"+id+":math"),
			btn(markIcon(st.VerifyType == "qa", "❓", "问答"), "vt:"+id+":qa"),
			penaltyButton(id, model.PenaltyVerifyFailure, st),
			back,
		)
	case "welcome":
		preview := st.WelcomeText
		if utf8.RuneCountInString(preview) > 120 {
			preview = string([]rune(preview)[:120]) + "…"
		}
		body := head + "\n\n欢迎语：" + onOff(st.WelcomeEnabled) + "\n" + esc(preview)
		return body, two(
			btn(toggleText(st.WelcomeEnabled, "👋 欢迎语"), "tg:"+id+":welcome"),
			btn("🔄 恢复默认文案", "tg:"+id+":welcome_default"),
			back,
		)
	case "keyword":
		body := head + fmt.Sprintf("\n\n关键词：%s（%d）\n词表在管理页修改。判断走模型接口；超时、缺词或接口故障都不会处罚。", onOff(st.KeywordEnabled), len(st.Keywords))
		toggle := btn(toggleText(st.KeywordEnabled, "🔑 关键词"), "tg:"+id+":keyword")
		if acc.Chat.IsChannel() {
			return body, two(toggle, back)
		}
		return body, two(toggle, penaltyButton(id, model.PenaltyKeyword, st), back)
	case "ad":
		body := head + "\n\n广告识别：" + onOff(st.AdEnabled) + "\n由模型接口判断。接口不可用时不删消息。"
		toggle := btn(toggleText(st.AdEnabled, "🚫 广告识别"), "tg:"+id+":ad")
		if acc.Chat.IsChannel() {
			return body, two(toggle, back)
		}
		return body, two(toggle, penaltyButton(id, model.PenaltyAd, st), back)
	case "nick":
		body := head + "\n\n昵称检查：" + onOff(st.NicknameEnabled) + "\n没有昵称或接口失败时跳过。"
		return body, two(btn(toggleText(st.NicknameEnabled, "🪪 昵称检查"), "tg:"+id+":nick"), penaltyButton(id, model.PenaltyNickname, st), btn("📋 检查规则", "nav:"+id+":rules-nickname"), back)
	case "bio":
		body := head + "\n\n简介检查：" + onOff(st.BioEnabled) + "\n拿不到简介就跳过，不会当成违规。"
		return body, two(btn(toggleText(st.BioEnabled, "📝 简介检查"), "tg:"+id+":bio"), penaltyButton(id, model.PenaltyBio, st), btn("📋 检查规则", "nav:"+id+":rules-bio"), back)
	case "speech":
		body := head + fmt.Sprintf("\n\n发言检查：%s\n必须设置头像：%s\n必须设置用户名：%s", onOff(st.MessageCheckEnabled), onOff(st.RequireAvatar), onOff(st.RequireUsername))
		body += "\n开启发言检查后生效。缺少资料时按发言处置执行，未设置处置时仅提示。"
		body += fmt.Sprintf("\n必须设置姓氏：%s\n订阅频道：%d\n昵称禁止词：%d 项\n提醒删除：%d 秒",
			onOff(st.SpeechChecks.RequireLastName), st.SpeechChecks.RequireChannel, len(st.SpeechChecks.NicknameWords), st.SpeechChecks.ReminderDeleteSec)
		items := []tg.InlineButton{
			btn(toggleText(st.MessageCheckEnabled, "💬 发言检查"), "tg:"+id+":speech"),
			penaltyButton(id, model.PenaltyMessage, st),
			btn(toggleText(st.RequireAvatar, "🖼️ 头像要求"), "tg:"+id+":avatar"),
			btn(toggleText(st.RequireUsername, "👤 用户名要求"), "tg:"+id+":username"),
		}
		items = append(items, speechButtons(id, st)...)
		items = append(items, btn("📋 检查规则", "nav:"+id+":rules-message"), back)
		return body, two(items...)
	case "rules-message", "rules-nickname", "rules-bio":
		scope := strings.TrimPrefix(screen, "rules-")
		return s.renderRulesScreen(head, id, st, scope)
	case "joinreq":
		text, kb := renderJoinReqScreen(head, id, st.JoinRequestScreening, back)
		return text + s.recentJoinReviews(acc.Chat.ID), kb
	default:
		return s.home(acc, st)
	}
}

func (s *Service) home(acc Access, st model.Settings) (string, *tg.InlineKeyboard) {
	id := itoa(acc.Chat.ID)
	if acc.Chat.IsChannel() {
		text := s.head(acc, st) + fmt.Sprintf("\n\n关键词：%s（%d）\n广告识别：%s",
			onOff(st.KeywordEnabled), len(st.Keywords), onOff(st.AdEnabled))
		return text, two(
			btn("🔑 关键词", "nav:"+id+":keyword"),
			btn("🚫 广告识别", "nav:"+id+":ad"),
			btn("🔄 切换", "list"),
			btn("↩️ 返回", "list"),
		)
	}
	text := s.head(acc, st) + fmt.Sprintf("\n\n验证：%s（%s）\n欢迎：%s\n关键词：%s（%d）\n广告：%s\n昵称：%s\n简介：%s\n发言检查：%s",
		onOff(st.VerifyEnabled), verifyLabel(st.VerifyType), onOff(st.WelcomeEnabled),
		onOff(st.KeywordEnabled), len(st.Keywords), onOff(st.AdEnabled),
		onOff(st.NicknameEnabled), onOff(st.BioEnabled), onOff(st.MessageCheckEnabled))
	items := []tg.InlineButton{
		btn("🛡️ 入群验证", "nav:"+id+":verify"),
		btn("👋 欢迎语", "nav:"+id+":welcome"),
		btn("🔑 关键词", "nav:"+id+":keyword"),
		btn("🚫 广告识别", "nav:"+id+":ad"),
		btn("🪪 昵称检查", "nav:"+id+":nick"),
		btn("📝 简介检查", "nav:"+id+":bio"),
		btn("💬 发言检查", "nav:"+id+":speech"),
		btn("📨 入群申请审核", "nav:"+id+":joinreq"),
		btn("📊 群组统计", "nav:"+id+":statistics"),
		btn("📈 人数统计", "nav:"+id+":members"),
		btn("⚙️ 控制权限", "nav:"+id+":control"),
		btn("🌙 夜间模式", "nav:"+id+":night"),
		btn("📨 反垃圾", "nav:"+id+":spam"),
	}
	if acc.Chat.Type == "supergroup" {
		items = append(items, btn("🔒 新成员限制", "nav:"+id+":new-member"))
	}
	items = append(items, btn("🔄 切换群组", "list"), btn("↩️ 返回", "list"))
	return text, two(items...)
}

func (s *Service) head(acc Access, st model.Settings) string {
	title := acc.Chat.Title
	if title == "" {
		title = "未命名"
	}
	role := "管理员"
	if acc.ReadOnly {
		role = "只读（平台所有者可见，但不能代为操作）"
	}
	modelName := st.JEVModel
	if modelName == "" {
		modelName = "系统默认"
	}
	return "<b>" + esc(title) + "</b>\nID：" + itoa(acc.Chat.ID) + "\n类型：" + esc(acc.Chat.TypeLabel()) +
		"\n你的身份：" + role + "\n机器人：" + esc(botPermText(acc.Bot.Flags())) + "\nJEV 模型：" + esc(modelName)
}

func (s *Service) present(ctx context.Context, userID, privateChat int64, messageID int, text string, kb *tg.InlineKeyboard, selected int64) {
	if messageID > 0 {
		if _, err := s.tg.EditMessageText(ctx, privateChat, messageID, text, kb); err == nil {
			s.savePanelDisplay(userID, messageID, selected)
			return
		}
	}
	msg, err := s.tg.SendMessage(ctx, privateChat, text, kb)
	if err != nil {
		return
	}
	s.savePanelDisplay(userID, msg.MessageID, selected)
}

// savePanelDisplay updates only the display fields (MessageID, SelectedChat) of the stored
// panel, preserving all rule-editing state (RuleStep, RuleDraft, RuleActor, etc.).
func (s *Service) savePanelDisplay(userID int64, messageID int, selected int64) {
	_ = s.store.UpdatePanel(userID, func(p *model.Panel) error {
		p.MessageID = messageID
		p.SelectedChat = selected
		return nil
	})
}
func toggleText(enabled bool, name string) string {
	if enabled {
		return "关闭" + name
	}
	return "开启" + name
}

func verifyLabel(t string) string {
	switch t {
	case "image":
		return "图片"
	case "grid":
		return "网格"
	case "qa":
		return "问答"
	case "math":
		return "算术"
	default:
		return t
	}
}

func failLabel(a string) string {
	if a == "restrict" {
		return "保持限制"
	}
	return "踢出"
}

func qaState(st model.Settings) string {
	if trim(st.QAQuestion) == "" || len(st.QAAnswers) == 0 {
		return "未配置，开启后也不会误拦"
	}
	return "已配置"
}

func parseChatID(s string) (int64, error) {
	return strconv.ParseInt(strings.TrimSpace(s), 10, 64)
}
