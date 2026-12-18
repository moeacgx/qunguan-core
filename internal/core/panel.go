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
		return "✅ " + label
	}
	return label
}

func checkboxLabel(selected bool, label string) string {
	if selected {
		return mark(true, label)
	}
	return "⬜ " + label
}

func keyboard(rows ...[]tg.InlineButton) *tg.InlineKeyboard {
	return &tg.InlineKeyboard{InlineKeyboard: rows}
}

func row(items ...tg.InlineButton) []tg.InlineButton { return items }

// 左侧栏目只标明这一行的用途，点击时不修改设置。
func rowLabel(id, label string) tg.InlineButton {
	return btn(label+"：", "label:"+id)
}

func switchRow(id, label string, enabled bool, on, off string) []tg.InlineButton {
	return row(rowLabel(id, label), btn(mark(enabled, "开启"), on), btn(mark(!enabled, "关闭"), off))
}

func statusRow(id, key string, enabled bool) []tg.InlineButton {
	return toggleRow(id, "状态", key, enabled)
}

func toggleRow(id, label, key string, enabled bool) []tg.InlineButton {
	prefix := "tg:" + id + ":" + key
	return switchRow(id, label, enabled, prefix+":1", prefix+":0")
}

func menuBody(head, description string, enabled bool) string {
	status := "关闭"
	if enabled {
		status = "开启 ✅"
	}
	return head + "\n\n" + description + "\n\n<b>状态：</b>" + status
}

func durationText(seconds int) string {
	if seconds < 60 {
		return fmt.Sprintf("%d 秒", seconds)
	}
	if seconds%60 == 0 {
		return fmt.Sprintf("%d 分钟", seconds/60)
	}
	return fmt.Sprintf("%d 分 %d 秒", seconds/60, seconds%60)
}

func reminderText(seconds int) string {
	if seconds == 0 {
		return "保留"
	}
	return durationText(seconds) + "后删除"
}

func (s *Service) showList(ctx context.Context, userID, privateChat int64, messageID int) {
	text, kb := s.listView(ctx, userID)
	if url := s.revivalURL(); url != "" && s.hasRevival(userID) {
		if kb == nil {
			kb = keyboard()
		}
		kb.InlineKeyboard = append(kb.InlineKeyboard, row(revivalButton(url)))
	}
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
	if s.store.Policy().PauseJoins {
		intro += "\n平台已暂停新群和频道接入。"
	}
	if len(chats) == 0 {
		intro += "\n暂无可管理的群组或频道。"
		if !s.store.Policy().PauseJoins {
			intro += "请添加机器人并设为管理员。"
		}
		return intro, s.listKeyboard(nil)
	}
	intro += "\n选择要管理的群组或频道："
	for _, c := range chats {
		if c.Chat.Removed {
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
	if acc.ReadOnly || !acc.Member.IsManager() {
		return denied("你已没有该聊天的管理权限")
	}
	screen, args, _ := strings.Cut(screen, ":")
	if screen == "penalty-back" {
		p, _ := s.store.Panel(userID)
		if p.SelectedChat != chatID || !validRuleChoice(p.PenaltyOrigin, "speech", "verify", "legacy") {
			return bad("该按钮已失效，请重新打开群设置")
		}
		screen = p.PenaltyOrigin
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
	settings := s.store.Settings(chatID)
	if screen == "verify" {
		settings = s.publicSettings(settings)
	}
	version := settings.UpdatedAt
	var text string
	var kb *tg.InlineKeyboard
	if screen == "rules" || screen == "penalties" {
		if acc.ReadOnly {
			return denied("只读账号无法管理规则或处罚")
		}
		text, kb, err = s.ruleMenu(userID, chatID, screen, args, settings)
		if err != nil {
			return err
		}
	} else {
		text, kb = s.renderScreen(acc, screen, settings)
	}
	if a := actionOf(ctx); a != nil {
		a.renderVersion = &version
	}
	if screen == "home" && kb != nil && !acc.ReadOnly {
		last := len(kb.InlineKeyboard) - 1
		if len(kb.InlineKeyboard[last]) == 1 {
			kb.InlineKeyboard[last] = append(kb.InlineKeyboard[last], s.miniButton(chatID))
		} else {
			kb.InlineKeyboard = append(kb.InlineKeyboard, row(s.miniButton(chatID)))
		}
	}
	if screen == "verify" && acc.Chat.Type == "supergroup" && s.store.Policy().PauseRevival {
		text += "\n平台已暂停小游戏复活。"
	} else if screen == "verify" && settings.RevivalEnabled && s.revivalURL() == "" {
		text += "\n请先为小程序配置 HTTPS 入口。"
	}
	text += s.modelSummary(settings, screen)
	if acc.ReadOnly {
		if screen != "home" {
			text = "👁 只读 · " + text
		}
		kb = oneEach(btn("🔃 切换", "list"))
	}
	s.present(ctx, userID, privateChat, messageID, text, kb, chatID)
	return nil
}

func groupOnly(screen string) bool {
	switch screen {
	case "system-cleanup", "schedule", "reply", "lottery", "verify", "welcome", "speech", "rate-limit", "rules", "legacy", "penalties", "joinreq", "reviews", "control", "statistics", "members", "night", "spam-penalty", "new-member":
		return true
	default:
		return false
	}
}

// 首页和子页使用同一份功能名称。
var panelScreens = map[string]string{
	"system-cleanup": "🧹 群系统消息",
	"schedule":       "⏰ 定时消息", "reply": "💬 自动回复", "lottery": "🎁 抽奖",
	"home": "", "verify": "🤖 进群验证", "welcome": "🎉 进群欢迎",
	"keyword": "🔇 违禁词", "rules": "🔇 违禁词规则",
	"speech": "🔦 发言检查", "rate-limit": "⏱ 发言限速", "joinreq": "📨 入群申请审核", "reviews": "📋 最近审核记录",
	"statistics": "📊 群组统计", "members": "📈 人数统计", "control": "⚙️ 控制权限",
	"night": "🌙 夜间模式", "spam": "📨 反垃圾", "spam-penalty": "🚷 反垃圾惩罚", "new-member": "🔒 新成员限制",
	"legacy": "📁 词表与处罚", "penalties": "⚖️ 本群处罚",
}

func (s *Service) renderScreen(acc Access, screen string, st model.Settings) (string, *tg.InlineKeyboard) {
	if screen == "home" {
		return panelHome(acc)
	}
	head := "<b>" + panelScreens[screen] + "</b>"
	id := itoa(acc.Chat.ID)
	back := btn("🔙 返回", "home:"+id)
	switch screen {
	case "system-cleanup":
		return renderSystemCleanup(head, id, st)
	case "lottery", "schedule", "reply":
		return s.activityHome(acc.Chat, screen, 0)
	case "control":
		return s.renderControl(head, id, st)
	case "statistics":
		return s.renderStatistics(head, id, st)
	case "members":
		return renderMemberStatistics(head, id, st)
	case "spam", "spam-penalty":
		if acc.Chat.IsChannel() {
			return menuBody(head, "检查频道消息中的广告，仅处理可删除的消息。", st.AdEnabled),
				keyboard(toggleRow(id, "AI 广告识别", "ad", st.AdEnabled), row(back))
		}
		return renderSpam(head, id, st, screen == "spam-penalty")
	case "new-member":
		return renderNewMemberRestriction(head, id, *st.NewMemberRestriction)
	case "night":
		return renderNight(head, id, st)
	case "verify":
		return renderVerify(head, id, st, acc.Chat.Type == "supergroup", back)
	case "welcome":
		body := menuBody(head, "新成员进群后，自动发送欢迎消息。", st.WelcomeEnabled)
		body += "\n\n<b>消息预览</b>\n" + esc(clip(st.WelcomeText, 120))
		return body, keyboard(
			statusRow(id, screen, st.WelcomeEnabled),
			row(cleanupButton(id, "welcome", st), btn("🔄 恢复默认", "tg:"+id+":welcome_reset")),
			row(back),
		)
	case "keyword":
		body := menuBody(head, fmt.Sprintf("检查消息中的违禁词。词表共 %d 项，可在小程序编辑。", len(st.Keywords)), st.KeywordEnabled)
		return body, keyboard(statusRow(id, screen, st.KeywordEnabled), row(back))
	case "speech":
		return renderSpeech(head, id, st, back)
	case "rate-limit":
		return renderRateLimit(head, id, st, acc.Bot)
	case "legacy":
		return renderLegacy(head, id, st)
	case "joinreq":
		return renderJoinReqScreen(head, id, st, btn("🔙 返回进群验证", "nav:"+id+":verify"))
	case "reviews":
		return head + s.recentJoinReviews(acc.Chat.ID), two(btn("🔄 刷新记录", "nav:"+id+":reviews"), btn("🔙 返回申请审核", "nav:"+id+":joinreq"))
	default:
		return panelHome(acc)
	}
}

func renderVerify(head, id string, st model.Settings, supergroup bool, back tg.InlineButton) (string, *tg.InlineKeyboard) {
	body := head + "\n\n进群后先查资料，再私聊验证。"
	rows := [][]tg.InlineButton{}
	if supergroup {
		body = head + "\n\n进群前审核申请，进群后检查资料并私聊验证。"
		rows = append(rows, row(
			btn("📨 入群申请审核 · "+onOff(st.JoinRequestScreening.Enabled), "nav:"+id+":joinreq"),
			btn("📋 审核记录", "nav:"+id+":reviews"),
		))
	}
	body += "\n\n<b>私聊验证：</b>" + onOff(st.VerifyEnabled)
	body += "\n<b>验证时长：</b>" + durationText(st.VerifyTimeoutSec)
	body += "\n<b>超时处理：</b>" + verifyPenaltyText(st)
	if st.VerifyType == "qa" && (trim(st.QAQuestion) == "" || len(st.QAAnswers) == 0) {
		body += "\n\n⚠️ 请先在小程序填写问题和答案。"
	}
	if !supergroup {
		body += "\n\nTurnstile 需要限制新成员发言，仅支持超级群。"
	} else if st.VerifyType == "turnstile" && st.TurnstileStatus != nil && st.TurnstileStatus.Problem != "" {
		body += "\n\n" + esc(st.TurnstileStatus.Problem) + "，请在群管小程序配置。"
		if st.VerifyEnabled {
			body += "验证已暂停计时，修复后自动复查。"
		}
	}
	modes := row(rowLabel(id, "模式"))
	for _, mode := range []struct{ key, label string }{{"math", "算术"}, {"image", "图片"}, {"grid", "网格"}, {"qa", "问答"}} {
		modes = append(modes, btn(mark(st.VerifyType == mode.key, mode.label), "vt:"+id+":"+mode.key))
	}
	if supergroup {
		modes = append(modes, btn(mark(st.VerifyType == "turnstile", "人机"), "vt:"+id+":turnstile"))
	}
	times := row(rowLabel(id, "验证时长"))
	for _, minutes := range []int{1, 5, 10} {
		seconds := minutes * 60
		times = append(times, btn(mark(st.VerifyTimeoutSec == seconds, strconv.Itoa(minutes)+"分钟"), "to:"+id+":"+strconv.Itoa(seconds)))
	}
	rows = append(rows,
		modeRow(id, "昵称", profileMode(st.NicknameEnabled, st.NicknameDirectOnly), "tg:"+id+":nick:", ""),
		modeRow(id, "个人简介", profileMode(st.BioEnabled, st.BioDirectOnly), "tg:"+id+":bio:", ""),
		row(rulesButton(id, "verify"), penaltiesButton(id, "verify")),
		toggleRow(id, "私聊验证", "verify", st.VerifyEnabled),
		modes,
		times,
		optionRow(id, "管理员放行", "approval-toggle", st.AdminApproval),
		verifyPenaltyRow(id, st),
		row(cleanupButton(id, "wrong", st), cleanupButton(id, "result", st)),
	)
	more := row(btn("⚖️ 更多超时处罚", "pa:"+id+":"+model.PenaltyVerifyFailure+":v:v"))
	if supergroup {
		rows = append(rows, optionRow(id, "小游戏复活", "revive", st.RevivalEnabled))
		more = append(more, cleanupButton(id, "revival", st))
	}
	rows = append(rows, more, row(back))
	return body, keyboard(rows...)
}

func panelHome(acc Access) (string, *tg.InlineKeyboard) {
	id := itoa(acc.Chat.ID)
	title := strings.Join(strings.Fields(acc.Chat.Title), " ")
	if title == "" {
		title = "未命名"
	}
	label := "<b>" + esc(title) + "</b>"
	if acc.ReadOnly {
		label = "👁 只读 · " + label
	} else {
		label = "⏳ 正在设置 " + label + "，请选择要更改的项目\n"
	}
	text := label + "\nID：" + id
	if acc.Chat.IsChannel() {
		return text, two(
			btn(panelScreens["keyword"], "nav:"+id+":keyword"),
			btn(panelScreens["spam"], "nav:"+id+":spam"),
			btn("🔃 切换频道", "list"),
		)
	}
	items := []tg.InlineButton{
		btn(panelScreens["schedule"], "nav:"+id+":schedule"),
		btn(panelScreens["reply"], "nav:"+id+":reply"),
		btn(panelScreens["verify"], "nav:"+id+":verify"),
		btn(panelScreens["welcome"], "nav:"+id+":welcome"),
		btn(panelScreens["statistics"], "nav:"+id+":statistics"),
		btn(panelScreens["members"], "nav:"+id+":members"),
		btn(panelScreens["control"], "nav:"+id+":control"),
		btn(panelScreens["night"], "nav:"+id+":night"),
		btn(panelScreens["speech"], "nav:"+id+":speech"),
		btn(panelScreens["spam"], "nav:"+id+":spam"),
		rulesButton(id, "home"),
		btn(panelScreens["lottery"], "nav:"+id+":lottery"),
	}
	if acc.Chat.Type == "supergroup" {
		items = append(items, btn(panelScreens["new-member"], "nav:"+id+":new-member"))
	}
	return text, two(append(items, btn("🔃 切换群", "list"))...)
}

func (s *Service) present(ctx context.Context, userID, privateChat int64, messageID int, text string, kb *tg.InlineKeyboard, selected int64) {
	page := s.prepareMenu(ctx, userID, selected, kb)
	if messageID > 0 {
		_, err := s.tg.EditMessageText(ctx, privateChat, messageID, text, kb)
		if err == nil || strings.Contains(strings.ToLower(err.Error()), "message is not modified") {
			s.savePanelDisplay(ctx, userID, messageID, selected, page)
			return
		}
	}
	msg, err := s.tg.SendMessage(ctx, privateChat, text, kb)
	if err != nil {
		if a := actionOf(ctx); a != nil {
			a.failed = true
		}
		return
	}
	s.savePanelDisplay(ctx, userID, msg.MessageID, selected, page)
}

// savePanelDisplay updates only the display fields (MessageID, SelectedChat) of the stored
// panel, preserving all rule-editing state (RuleStep, RuleDraft, RuleActor, etc.).
func (s *Service) savePanelDisplay(ctx context.Context, userID int64, messageID int, selected int64, page *menuPage) {
	err := s.store.UpdatePanel(userID, func(p *model.Panel) error {
		if p.SelectedChat != selected {
			p.RuleList = model.RuleListView{}
			p.PenaltyOrigin = ""
		}
		p.MessageID = messageID
		p.SelectedChat = selected
		return nil
	})
	if err == nil {
		s.publishMenu(userID, messageID, page)
	} else if a := actionOf(ctx); a != nil {
		a.failed = true
	}
}

func parseChatID(s string) (int64, error) {
	return strconv.ParseInt(strings.TrimSpace(s), 10, 64)
}
