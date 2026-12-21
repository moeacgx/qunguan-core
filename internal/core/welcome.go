package core

import (
	"context"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

const welcomeTool = "welcome-template"

var welcomeVariable = regexp.MustCompile("@[{]NAME[}]|[{](昵称|NAME|用户名|USERNAME|提及|MENTION|用户ID|USERID|群名|GROUPNAME)[}]")

// 只解析模板本身。用户昵称和群名中的花括号、标签和换行按原文显示。
func renderWelcome(template, title string, user tg.User) string {
	if trim(template) == "" {
		return ""
	}
	if !welcomeVariable.MatchString(template) {
		template = "欢迎 {提及}。\n" + template
	}
	name := user.Model().Display()
	handle := name
	if user.Username != "" {
		handle = "@" + user.Username
	}
	userID := itoa(user.ID)
	values := map[string]string{
		"{昵称}": name, "{NAME}": name,
		"{用户名}": handle, "{USERNAME}": handle,
		"{提及}": name, "{MENTION}": name,
		"{用户ID}": userID, "{USERID}": userID,
		"{群名}": title, "{GROUPNAME}": title,
		"@{NAME}": "@" + strings.TrimLeft(name, "@"),
	}
	// 为私聊预览的标题留出空间，变量展开过长时只截取可见文本，保持链接完整。
	remaining := 3900
	var out strings.Builder
	write := func(text string, link bool) {
		if remaining <= 0 {
			return
		}
		if link {
			out.WriteString("<a href=\"tg://user?id=" + userID + "\">")
		}
		for i, r := range text {
			remaining--
			if r > 0xffff {
				remaining--
			}
			if remaining <= 0 {
				text = text[:i] + "…"
				break
			}
		}
		out.WriteString(esc(text))
		if link {
			out.WriteString("</a>")
		}
	}
	pos, mentioned := 0, false
	for _, match := range welcomeVariable.FindAllStringIndex(template, -1) {
		write(template[pos:match[0]], false)
		key := template[match[0]:match[1]]
		link := !mentioned && (key == "{提及}" || key == "{MENTION}" || key == "@{NAME}")
		write(values[key], link)
		mentioned = mentioned || link
		pos = match[1]
	}
	write(template[pos:], false)
	return out.String()
}

type welcomeDraft struct {
	Text         string
	Buttons      []model.WelcomeButton
	ButtonLayout string
	Version      time.Time
	Append       bool
	ButtonInput  bool
	ButtonIndex  int
}

func readWelcomeDraft(panel model.Panel, user, chat int64, mid int) (welcomeDraft, error) {
	var draft welcomeDraft
	if (panel.ToolKind != welcomeTool && panel.ToolKind != "welcome-button") || panel.PrivateChatID != user || panel.SelectedChat != chat || panel.ToolChat != chat ||
		panel.ToolPromptID != mid || panel.MessageID != mid || !time.Now().Before(panel.ToolExpiresAt) ||
		json.Unmarshal([]byte(panel.ToolExpected), &draft) != nil {
		return draft, bad("欢迎消息草稿已过期，请重新编辑。")
	}
	return draft, nil
}

func (s *Service) showWelcomeDraft(ctx context.Context, user tg.User, chat model.Chat, mid int, draft welcomeDraft, preview bool) error {
	if utf8.RuneCountInString(draft.Text) > 1000 {
		return bad("欢迎消息最多 1000 个字符，请缩短后重试。")
	}
	draft.ButtonLayout = normalizeWelcomeButtonLayout(draft.ButtonLayout)
	button := func(label, action string) tg.InlineButton {
		return btn(label, "wc:"+itoa(chat.ID)+":"+action)
	}
	save := button("✅ 保存", "save")
	cancel := button("❌ 取消", "cancel")
	var text string
	var kb *tg.InlineKeyboard
	if preview {
		text = "<b>消息预览 · 以你为例</b>\n" + renderWelcome(draft.Text, chat.Title, user)
		kb = welcomeMessageKeyboard(draft.Buttons, draft.ButtonLayout)
		if kb == nil {
			kb = &tg.InlineKeyboard{}
		}
		kb.InlineKeyboard = append(kb.InlineKeyboard, row(button("✏️ 继续编辑", "back")), row(save, cancel))
	} else {
		text = "<b>编辑欢迎消息 · " + esc(chat.Title) + "</b>\n"
		if draft.Append {
			text += "下一条消息将追加到草稿末尾。"
		} else {
			text += "直接发送完整欢迎语，可换行。"
		}
		text += "点「保存」后生效。\n\n" +
			"<b>可用变量</b>（点按复制）\n" +
			"<code>{NAME}</code> 或 <code>{昵称}</code> → 小林\n" +
			"<code>{GROUPNAME}</code> 或 <code>{群名}</code> → 当前群名\n" +
			"<code>{USERNAME}</code> 或 <code>{用户名}</code> → @lin，缺少时用昵称\n" +
			"<code>{USERID}</code> 或 <code>{用户ID}</code> → 1720386\n" +
			"<code>{MENTION}</code> 或 <code>{提及}</code> → 小林\n" +
			"<code>@{NAME}</code> → @小林。仅首处提及可点击。\n\n" +
			"<b>示例</b>\n<code>欢迎@{NAME}加入{GROUPNAME}！\n请先阅读群规，禁止广告🚫。</code>\n" +
			"纯文本会自动加上欢迎称呼。"
		if trim(draft.Text) != "" {
			text += "\n\n<b>当前草稿</b>\n<code>" + esc(draft.Text) + "</code>"
		}
		if len(draft.Buttons) > 0 {
			text += "\n\n<b>消息按钮</b>（每个按钮可单独设置排列）\n"
			for i, item := range draft.Buttons {
				text += strconv.Itoa(i+1) + ". 【" + welcomeButtonLayoutLabel(item.Layout, draft.ButtonLayout) + "】 " + esc(item.Text) + " · <code>" + esc(item.URL) + "</code>\n"
			}
		}
		kb = keyboard(
			row(button(mark(draft.Append, "追加文字"), "append"), button("👁 预览", "preview")),
			row(button("➕ 添加按钮", "button-add")),
		)
		for i, item := range draft.Buttons {
			layout := welcomeButtonLayout(item.Layout, draft.ButtonLayout)
			nextLayout := model.WelcomeButtonLayoutDouble
			if layout == model.WelcomeButtonLayoutDouble {
				nextLayout = model.WelcomeButtonLayoutSingle
			}
			kb.InlineKeyboard = append(kb.InlineKeyboard, row(
				button("✏️ "+item.Text, "button-edit:"+strconv.Itoa(i)),
				button("↔ "+welcomeButtonLayoutLabel(nextLayout, draft.ButtonLayout), "button-layout:"+strconv.Itoa(i)),
				button("🗑 删除", "button-del:"+strconv.Itoa(i)),
			))
		}
		kb.InlineKeyboard = append(kb.InlineKeyboard,
			row(save, cancel),
		)
	}
	return s.presentToolDraft(ctx, user.ID, chat.ID, mid, welcomeTool, text, kb, draft)
}

func normalizeWelcomeButtonLayout(layout string) string {
	if layout == model.WelcomeButtonLayoutSingle {
		return model.WelcomeButtonLayoutSingle
	}
	return model.WelcomeButtonLayoutDouble
}

func welcomeButtonLayout(layout, fallback string) string {
	if layout == model.WelcomeButtonLayoutSingle || layout == model.WelcomeButtonLayoutDouble {
		return layout
	}
	return normalizeWelcomeButtonLayout(fallback)
}

func welcomeButtonLayoutLabel(layout, fallback string) string {
	if welcomeButtonLayout(layout, fallback) == model.WelcomeButtonLayoutSingle {
		return "单列"
	}
	return "双列"
}

func welcomeMessageKeyboard(buttons []model.WelcomeButton, layout string) *tg.InlineKeyboard {
	rows := make([][]tg.InlineButton, 0, len(buttons))
	pending := make([]tg.InlineButton, 0, 2)
	flush := func() {
		if len(pending) > 0 {
			rows = append(rows, pending)
			pending = nil
		}
	}
	for _, item := range buttons {
		if !validWelcomeButtonURL(item.URL) || strings.TrimSpace(item.Text) == "" {
			continue
		}
		inline := tg.InlineButton{Text: item.Text, URL: item.URL}
		if welcomeButtonLayout(item.Layout, layout) == model.WelcomeButtonLayoutSingle {
			flush()
			rows = append(rows, []tg.InlineButton{inline})
			continue
		}
		pending = append(pending, inline)
		if len(pending) == 2 {
			flush()
		}
	}
	flush()
	if len(rows) == 0 {
		return nil
	}
	return &tg.InlineKeyboard{InlineKeyboard: rows}
}

func (s *Service) welcomeCallback(ctx context.Context, q *tg.CallbackQuery, mid int, rest string) error {
	id, action, err := splitChatRest(rest)
	if err != nil {
		return err
	}
	user := q.From.ID
	if err := s.policyTarget(q, user, mid, id); err != nil {
		return err
	}
	if action == "cancel" {
		s.clearToolInput(user)
		return s.showScreen(ctx, user, user, mid, id, "welcome")
	}
	acc, err := s.Access(ctx, user, id, "settings")
	if err != nil {
		return err
	}
	if !acc.Chat.IsGroup() {
		return denied("请选择群组")
	}
	if action == "edit" {
		st := s.store.Settings(id)
		return s.showWelcomeDraft(ctx, q.From, acc.Chat, mid, welcomeDraft{Text: st.WelcomeText, Buttons: st.WelcomeButtons, ButtonLayout: st.WelcomeButtonLayout, Version: st.UpdatedAt, ButtonIndex: -1}, false)
	}
	if action == "edit-buttons" {
		st := s.store.Settings(id)
		return s.showWelcomeDraft(ctx, q.From, acc.Chat, mid, welcomeDraft{Text: st.WelcomeText, Buttons: st.WelcomeButtons, ButtonLayout: st.WelcomeButtonLayout, Version: st.UpdatedAt, ButtonIndex: -1}, false)
	}
	panel, _ := s.store.Panel(user)
	draft, err := readWelcomeDraft(panel, user, id, mid)
	if err != nil {
		return err
	}
	switch action {
	case "save":
		if trim(draft.Text) == "" {
			return bad("请先发送欢迎消息。")
		}
		if _, err := s.PatchSettings(ctx, user, id, SettingsPatch{WelcomeText: &draft.Text, WelcomeButtons: &draft.Buttons, WelcomeButtonLayout: &draft.ButtonLayout, ExpectedUpdatedAt: &draft.Version}); err != nil {
			return err
		}
		s.clearToolInput(user)
		return s.showScreen(ctx, user, user, mid, id, "welcome")
	case "append":
		draft.Append = !draft.Append
	case "button-add":
		draft.ButtonInput, draft.ButtonIndex = true, -1
		raw, _ := json.Marshal(draft)
		return s.promptToolInput(ctx, q.From.ID, q.From.ID, id, "welcome-button", string(raw))
	case "button-cancel":
		draft.ButtonInput, draft.ButtonIndex = false, -1
		return s.showWelcomeDraft(ctx, q.From, acc.Chat, 0, draft, false)
	case "preview", "back":
	default:
		kind, indexText, ok := strings.Cut(action, ":")
		if !ok || (kind != "button-del" && kind != "button-edit" && kind != "button-layout") {
			return bad("按钮已过期，请直接在欢迎语中填写变量。")
		}
		index, parseErr := strconv.Atoi(indexText)
		if parseErr != nil || index < 0 || index >= len(draft.Buttons) {
			return bad("按钮不存在，请重新打开欢迎设置")
		}
		if kind == "button-del" {
			draft.Buttons = append(draft.Buttons[:index], draft.Buttons[index+1:]...)
			return s.showWelcomeDraft(ctx, q.From, acc.Chat, mid, draft, false)
		}
		if kind == "button-layout" {
			current := welcomeButtonLayout(draft.Buttons[index].Layout, draft.ButtonLayout)
			if current == model.WelcomeButtonLayoutSingle {
				draft.Buttons[index].Layout = model.WelcomeButtonLayoutDouble
			} else {
				draft.Buttons[index].Layout = model.WelcomeButtonLayoutSingle
			}
			return s.showWelcomeDraft(ctx, q.From, acc.Chat, mid, draft, false)
		}
		draft.ButtonInput, draft.ButtonIndex = true, index
		raw, _ := json.Marshal(draft)
		return s.promptToolInput(ctx, q.From.ID, q.From.ID, id, "welcome-button", string(raw))
	}
	return s.showWelcomeDraft(ctx, q.From, acc.Chat, mid, draft, action == "preview")
}

func (s *Service) welcomeInput(ctx context.Context, m *tg.Message, panel model.Panel) error {
	if panel.ToolKind == "welcome-button" {
		return s.welcomeButtonInput(ctx, m, panel)
	}
	draft, err := readWelcomeDraft(panel, m.From.ID, panel.SelectedChat, panel.MessageID)
	if err != nil {
		s.clearToolInput(m.From.ID)
		return err
	}
	if m.MessageID <= panel.MessageID || m.ReplyToMessage != nil && m.ReplyToMessage.MessageID != panel.MessageID {
		return bad("请使用最新的欢迎消息编辑面板。")
	}
	acc, err := s.Access(ctx, m.From.ID, panel.SelectedChat, "settings")
	if err != nil {
		return err
	}
	if draft.Append {
		draft.Text += m.Text
		draft.Append = false
	} else {
		draft.Text = m.Text
	}
	return s.showWelcomeDraft(ctx, *m.From, acc.Chat, 0, draft, false)
}

func (s *Service) welcomeButtonInput(ctx context.Context, m *tg.Message, panel model.Panel) error {
	draft, err := readWelcomeDraft(panel, m.From.ID, panel.SelectedChat, panel.MessageID)
	if err != nil {
		return err
	}
	label, target, ok := strings.Cut(strings.TrimSpace(m.Text), "|")
	if !ok {
		return bad("格式应为：按钮文字 | https://example.com")
	}
	next := append([]model.WelcomeButton(nil), draft.Buttons...)
	if draft.ButtonIndex < 0 {
		next = append(next, model.WelcomeButton{Text: strings.TrimSpace(label), URL: strings.TrimSpace(target), Layout: normalizeWelcomeButtonLayout(draft.ButtonLayout)})
	} else if draft.ButtonIndex >= len(next) {
		return bad("按钮已变更，请重新打开欢迎设置")
	} else {
		button := next[draft.ButtonIndex]
		button.Text = strings.TrimSpace(label)
		button.URL = strings.TrimSpace(target)
		next[draft.ButtonIndex] = button
	}
	draft.Buttons, err = normalizeWelcomeButtons(next, draft.ButtonLayout)
	if err != nil {
		return err
	}
	draft.ButtonInput, draft.ButtonIndex = false, -1
	acc, err := s.Access(ctx, m.From.ID, panel.SelectedChat, "settings")
	if err != nil {
		return err
	}
	return s.showWelcomeDraft(ctx, *m.From, acc.Chat, 0, draft, false)
}
