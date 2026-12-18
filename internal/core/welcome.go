package core

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

const welcomeTool = "welcome-template"

var welcomeVariable = regexp.MustCompile("[{](昵称|用户名|提及|用户ID|群名)[}]")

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
	values := map[string]string{
		"{昵称}": name, "{提及}": name, "{用户名}": handle, "{用户ID}": itoa(user.ID), "{群名}": title,
	}
	// 为私聊预览的标题留出空间，变量展开过长时只截取可见文本，保持链接完整。
	remaining := 3900
	var out strings.Builder
	write := func(text string, link bool) {
		if remaining <= 0 {
			return
		}
		if link {
			out.WriteString("<a href=\"tg://user?id=" + itoa(user.ID) + "\">")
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
		link := key == "{提及}" && !mentioned
		write(values[key], link)
		mentioned = mentioned || link
		pos = match[1]
	}
	write(template[pos:], false)
	return out.String()
}

type welcomeDraft struct {
	Text    string
	Version time.Time
	Append  bool
}

func readWelcomeDraft(panel model.Panel, user, chat int64, mid int) (welcomeDraft, error) {
	var draft welcomeDraft
	if panel.ToolKind != welcomeTool || panel.PrivateChatID != user || panel.SelectedChat != chat || panel.ToolChat != chat ||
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
	button := func(label, action string) tg.InlineButton {
		return btn(label, "wc:"+itoa(chat.ID)+":"+action)
	}
	save := button("✅ 保存", "save")
	cancel := button("❌ 取消", "cancel")
	var text string
	var kb *tg.InlineKeyboard
	if preview {
		text = "<b>消息预览 · 以你为例</b>\n" + renderWelcome(draft.Text, chat.Title, user)
		kb = keyboard(row(button("✏️ 继续编辑", "back")), row(save, cancel))
	} else {
		text = "<b>编辑欢迎消息 · " + esc(chat.Title) + "</b>\n\n<code>" + esc(draft.Text) + "</code>\n\n"
		if draft.Append {
			text += "下一条文字将追加到末尾。"
		} else {
			text += "发送文字替换正文，或点击变量追加到末尾。"
		}
		text += "\n昵称示例为小林，用户名示例为 @lin，缺失时用昵称。提及可点击，用户 ID 为数字，群名取当前群。\n纯文本沿用原有欢迎称呼。"
		kb = keyboard(
			row(button("{昵称}", "{昵称}"), button("{用户名}", "{用户名}"), button("{提及}", "{提及}")),
			row(button("{用户ID}", "{用户ID}"), button("{群名}", "{群名}")),
			row(button(mark(draft.Append, "追加文字"), "append"), button("👁 预览", "preview")),
			row(save, cancel),
		)
	}
	return s.presentToolDraft(ctx, user.ID, chat.ID, mid, welcomeTool, text, kb, draft)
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
		return s.showWelcomeDraft(ctx, q.From, acc.Chat, mid, welcomeDraft{Text: st.WelcomeText, Version: st.UpdatedAt}, false)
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
		if _, err := s.PatchSettings(ctx, user, id, SettingsPatch{WelcomeText: &draft.Text, ExpectedUpdatedAt: &draft.Version}); err != nil {
			return err
		}
		s.clearToolInput(user)
		return s.showScreen(ctx, user, user, mid, id, "welcome")
	case "append":
		draft.Append = !draft.Append
	case "preview", "back":
	default:
		if welcomeVariable.FindString(action) != action || action == "" {
			return bad("欢迎变量无效")
		}
		draft.Text += action
	}
	return s.showWelcomeDraft(ctx, q.From, acc.Chat, mid, draft, action == "preview")
}

func (s *Service) welcomeInput(ctx context.Context, m *tg.Message, panel model.Panel) error {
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
