package core

import (
	"context"
	"strconv"
	"strings"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

func (s *Service) HandleUpdate(ctx context.Context, u tg.Update) {
	switch {
	case u.Message != nil:
		s.onMessage(ctx, u.Message)
	case u.ChannelPost != nil:
		s.onChannelPost(ctx, u.ChannelPost)
	case u.CallbackQuery != nil:
		s.onCallback(ctx, u.CallbackQuery)
	case u.MyChatMember != nil:
		s.onMyChatMember(ctx, u.MyChatMember)
	case u.ChatMember != nil:
		s.onChatMember(ctx, u.ChatMember)
	case u.ChatJoinRequest != nil:
		s.onJoinRequest(ctx, u.ChatJoinRequest)
	}
}

func (s *Service) onMessage(ctx context.Context, m *tg.Message) {
	if m.Chat.Type == "private" {
		s.onPrivate(ctx, m)
		return
	}
	if model.IsGroupType(m.Chat.Type) {
		s.onGroupMessage(ctx, m)
	}
}

func (s *Service) onPrivate(ctx context.Context, m *tg.Message) {
	if m.From == nil || m.From.IsBot {
		return
	}
	s.store.PutUser(m.From.Model())
	name, args, isCmd := parseCommand(m.Text)
	if s.handlePrivateVerify(ctx, m, name, args) {
		return
	}
	if s.handlePrivateRule(ctx, m) {
		return
	}
	if !isCmd || (name != "start" && name != "panel") {
		_, _ = s.tg.SendMessage(ctx, m.Chat.ID, "发送 /start 打开管理面板。", nil)
		return
	}
	s.clearRuleState(m.From.ID)
	s.showList(ctx, m.From.ID, m.Chat.ID, 0)
}

func (s *Service) onGroupMessage(ctx context.Context, m *tg.Message) {
	s.touchChat(m.Chat)
	if m.From != nil {
		s.store.PutUser(m.From.Model())
	}
	for _, u := range m.NewChatMembers {
		s.onJoin(ctx, m.Chat, u)
	}
	if m.From == nil || m.From.IsBot {
		return
	}
	text := trim(m.Text)
	if text == "" {
		text = trim(m.Caption)
	}
	if text == "" {
		return
	}
	if name, args, ok := parseCommand(text); ok {
		s.onCommand(ctx, m, name, args)
		return
	}
	if s.handleVerifyText(ctx, m, text) {
		return
	}
	member, err := s.tg.GetChatMember(ctx, m.Chat.ID, m.From.ID)
	if err != nil {
		s.modlog(m.Chat.ID, m.From.ID, "message", "skipped_unavailable", "无法确认成员身份，不处罚")
		return
	}
	if member.IsManager() {
		return
	}
	s.moderateText(ctx, m.Chat, m.From.ID, m.MessageID, text)
}

func (s *Service) onChannelPost(ctx context.Context, m *tg.Message) {
	s.touchChat(m.Chat)
	text := trim(m.Text)
	if text == "" {
		text = trim(m.Caption)
	}
	if text == "" {
		return
	}
	var uid int64
	if m.From != nil {
		uid = m.From.ID
		s.store.PutUser(m.From.Model())
	}
	s.moderateText(ctx, m.Chat, uid, m.MessageID, text)
}

func (s *Service) onCommand(ctx context.Context, m *tg.Message, name, args string) {
	switch name {
	case "start", "panel":
		// Telegram posts "/start qg" into a group right after the bot is added through the
		// official picker. It is not a command to answer, and it needs no refresh: the
		// my_chat_member update of the same join already redrew the lists. Stay silent.
		if name == "start" && args == startGroupPayload {
			return
		}
		_, _ = s.tg.SendMessage(ctx, m.Chat.ID, "请在私聊里发送 /start，群里只处理 /mute、/unmute 和 /kick。", nil)
	case "mute":
		s.cmdMute(ctx, m, args, false)
	case "unmute":
		s.cmdMute(ctx, m, args, true)
	case "kick":
		s.cmdKick(ctx, m, args)
	}
}

func (s *Service) cmdMute(ctx context.Context, m *tg.Message, args string, unmute bool) {
	target, minutes := commandTarget(m, args)
	var err error
	if unmute {
		err = s.Unmute(ctx, m.From.ID, m.Chat.ID, target)
	} else {
		minutes = clampMuteMinutes(minutes)
		err = s.Mute(ctx, m.From.ID, m.Chat.ID, target, minutes)
	}
	if err != nil {
		_, _ = s.tg.SendMessage(ctx, m.Chat.ID, esc(err.Error()), nil)
		return
	}
	if unmute {
		_, _ = s.tg.SendMessage(ctx, m.Chat.ID, "已解除限制。", nil)
		return
	}
	_, _ = s.tg.SendMessage(ctx, m.Chat.ID, "已限制发言 "+strconv.Itoa(minutes)+" 分钟。", nil)
}

func (s *Service) cmdKick(ctx context.Context, m *tg.Message, args string) {
	target, _ := commandTarget(m, args)
	if err := s.Kick(ctx, m.From.ID, m.Chat.ID, target); err != nil {
		_, _ = s.tg.SendMessage(ctx, m.Chat.ID, esc(err.Error()), nil)
		return
	}
	_, _ = s.tg.SendMessage(ctx, m.Chat.ID, "已踢出，对方可以重新加入。", nil)
}

func commandTarget(m *tg.Message, args string) (int64, int) {
	fields := strings.Fields(args)
	var target int64
	minutes := 0
	if m.ReplyToMessage != nil && m.ReplyToMessage.From != nil {
		target = m.ReplyToMessage.From.ID
	}
	for _, f := range fields {
		if n, err := strconv.ParseInt(f, 10, 64); err == nil {
			if target == 0 && n > 1000 {
				target = n
				continue
			}
			if n > 0 && n < 100000 {
				minutes = int(n)
			}
		}
	}
	return target, minutes
}

func parseCommand(text string) (string, string, bool) {
	text = strings.TrimSpace(text)
	if !strings.HasPrefix(text, "/") {
		return "", "", false
	}
	head, args, _ := strings.Cut(text, " ")
	if i := strings.IndexByte(head, '@'); i >= 0 {
		head = head[:i]
	}
	name := strings.ToLower(strings.TrimPrefix(head, "/"))
	if name == "" {
		return "", "", false
	}
	return name, strings.TrimSpace(args), true
}

func (s *Service) onCallback(ctx context.Context, q *tg.CallbackQuery) {
	msg := ""
	alert := false
	if err := s.dispatchCallback(ctx, q); err != nil {
		msg = err.Error()
		alert = true
		if len([]rune(msg)) > 180 {
			msg = string([]rune(msg)[:180])
		}
	}
	_ = s.tg.AnswerCallbackQuery(ctx, q.ID, msg, alert)
}

func (s *Service) dispatchCallback(ctx context.Context, q *tg.CallbackQuery) error {
	if strings.HasPrefix(q.Data, "vf:") {
		rest := strings.TrimPrefix(q.Data, "vf:")
		sid, answer, ok := strings.Cut(rest, ":")
		if !ok || sid == "" {
			return bad("验证按钮无效")
		}
		return s.submitVerifyCallback(ctx, q, sid, answer)
	}
	if q.Message == nil {
		return bad("按钮已失效")
	}
	if q.From.ID == 0 {
		return bad("无法确认操作者")
	}
	if q.Message.Chat.Type != "private" || q.Message.Chat.ID == 0 {
		return bad("管理按钮只能在私聊里使用")
	}
	if q.From.ID != q.Message.Chat.ID {
		return bad("只能操作自己的私聊面板")
	}
	// Telegram uses date 0 for an inaccessible callback message.
	if q.Message.Date <= 0 || q.Message.MessageID <= 0 {
		return bad("按钮已失效")
	}
	privateID := q.Message.Chat.ID
	mid := q.Message.MessageID
	data := q.Data
	if !strings.HasPrefix(data, "mr:") {
		// Any other page ends a rule wizard, so its old buttons stop working.
		s.clearRuleState(q.From.ID)
	}
	switch {
	case data == "list":
		s.showList(ctx, q.From.ID, privateID, mid)
		return nil
	case strings.HasPrefix(data, "sel:"):
		id, err := parseChatID(strings.TrimPrefix(data, "sel:"))
		if err != nil {
			return bad("聊天无效")
		}
		return s.showScreen(ctx, q.From.ID, privateID, mid, id, "home")
	case strings.HasPrefix(data, "home:"):
		id, err := parseChatID(strings.TrimPrefix(data, "home:"))
		if err != nil {
			return bad("聊天无效")
		}
		return s.showScreen(ctx, q.From.ID, privateID, mid, id, "home")
	case strings.HasPrefix(data, "nav:"):
		chatID, screen, err := splitChatRest(strings.TrimPrefix(data, "nav:"))
		if err != nil {
			return err
		}
		return s.showScreen(ctx, q.From.ID, privateID, mid, chatID, screen)
	case strings.HasPrefix(data, "tg:"):
		return s.cbToggle(ctx, q, privateID, mid, strings.TrimPrefix(data, "tg:"))
	case strings.HasPrefix(data, "vt:"):
		return s.cbVerifyType(ctx, q, privateID, mid, strings.TrimPrefix(data, "vt:"))
	case strings.HasPrefix(data, "to:"):
		return s.cbTimeout(ctx, q, privateID, mid, strings.TrimPrefix(data, "to:"))
	case strings.HasPrefix(data, "fa:"):
		return s.cbFailAction(ctx, q, privateID, mid, strings.TrimPrefix(data, "fa:"))
	case strings.HasPrefix(data, "og:"):
		return s.cbOpen(ctx, q, privateID, mid, strings.TrimPrefix(data, "og:"), true)
	case strings.HasPrefix(data, "cg:"):
		return s.cbOpen(ctx, q, privateID, mid, strings.TrimPrefix(data, "cg:"), false)
	case strings.HasPrefix(data, "pm:"):
		return s.cbPerm(ctx, q, privateID, mid, strings.TrimPrefix(data, "pm:"))
	case strings.HasPrefix(data, "mr:"):
		return s.cbModerateRule(ctx, q, privateID, mid, strings.TrimPrefix(data, "mr:"))
	case strings.HasPrefix(data, "pa:"):
		return s.cbPenalty(ctx, q, privateID, mid, strings.TrimPrefix(data, "pa:"))
	case strings.HasPrefix(data, "jr:"):
		return s.cbJoinRequest(ctx, q, privateID, mid, strings.TrimPrefix(data, "jr:"))
	default:
		return bad("无法识别的按钮")
	}
}

func splitChatRest(rest string) (int64, string, error) {
	chatS, screen, ok := strings.Cut(rest, ":")
	if !ok || screen == "" {
		return 0, "", bad("按钮无效")
	}
	id, err := parseChatID(chatS)
	if err != nil {
		return 0, "", bad("聊天无效")
	}
	return id, screen, nil
}

func (s *Service) cbToggle(ctx context.Context, q *tg.CallbackQuery, privateID int64, mid int, rest string) error {
	chatID, key, err := splitChatRest(rest)
	if err != nil {
		return err
	}
	cur, err := s.ChatDetail(ctx, q.From.ID, chatID)
	if err != nil {
		return err
	}
	st := cur.Settings
	p := SettingsPatch{}
	screen := "home"
	switch key {
	case "verify":
		v := !st.VerifyEnabled
		p.VerifyEnabled = &v
		screen = "verify"
	case "welcome":
		v := !st.WelcomeEnabled
		p.WelcomeEnabled = &v
		screen = "welcome"
	case "welcome_default":
		text := model.DefaultSettings(chatID).WelcomeText
		on := true
		p.WelcomeText = &text
		p.WelcomeEnabled = &on
		screen = "welcome"
	case "keyword":
		v := !st.KeywordEnabled
		p.KeywordEnabled = &v
		screen = "keyword"
	case "ad":
		v := !st.AdEnabled
		p.AdEnabled = &v
		screen = "ad"
	case "nick":
		v := !st.NicknameEnabled
		p.NicknameEnabled = &v
		screen = "nick"
	case "bio":
		v := !st.BioEnabled
		p.BioEnabled = &v
		screen = "bio"
	case "speech":
		v := !st.MessageCheckEnabled
		p.MessageCheckEnabled = &v
		screen = "speech"
	default:
		return bad("未知设置")
	}
	if _, err := s.PatchSettings(ctx, q.From.ID, chatID, p); err != nil {
		return err
	}
	return s.showScreen(ctx, q.From.ID, privateID, mid, chatID, screen)
}

func (s *Service) cbVerifyType(ctx context.Context, q *tg.CallbackQuery, privateID int64, mid int, rest string) error {
	chatID, typ, err := splitChatRest(rest)
	if err != nil {
		return err
	}
	if _, err := s.PatchSettings(ctx, q.From.ID, chatID, SettingsPatch{VerifyType: &typ}); err != nil {
		return err
	}
	return s.showScreen(ctx, q.From.ID, privateID, mid, chatID, "verify")
}

func (s *Service) cbTimeout(ctx context.Context, q *tg.CallbackQuery, privateID int64, mid int, rest string) error {
	chatID, err := parseChatID(rest)
	if err != nil {
		return bad("聊天无效")
	}
	cur, err := s.ChatDetail(ctx, q.From.ID, chatID)
	if err != nil {
		return err
	}
	next := 60
	switch cur.Settings.VerifyTimeoutSec {
	case 60:
		next = 180
	case 180:
		next = 300
	default:
		next = 60
	}
	if _, err := s.PatchSettings(ctx, q.From.ID, chatID, SettingsPatch{VerifyTimeoutSec: &next}); err != nil {
		return err
	}
	return s.showScreen(ctx, q.From.ID, privateID, mid, chatID, "verify")
}

func (s *Service) cbFailAction(ctx context.Context, q *tg.CallbackQuery, privateID int64, mid int, rest string) error {
	chatID, err := parseChatID(rest)
	if err != nil {
		return bad("聊天无效")
	}
	cur, err := s.ChatDetail(ctx, q.From.ID, chatID)
	if err != nil {
		return err
	}
	next := "restrict"
	if cur.Settings.VerifyFailAction == "restrict" {
		next = "kick"
	}
	if _, err := s.PatchSettings(ctx, q.From.ID, chatID, SettingsPatch{VerifyFailAction: &next}); err != nil {
		return err
	}
	return s.showScreen(ctx, q.From.ID, privateID, mid, chatID, "verify")
}

func (s *Service) cbOpen(ctx context.Context, q *tg.CallbackQuery, privateID int64, mid int, rest string, open bool) error {
	chatID, err := parseChatID(rest)
	if err != nil {
		return bad("聊天无效")
	}
	if err := s.SetGroupOpen(ctx, q.From.ID, chatID, open); err != nil {
		return err
	}
	return s.showScreen(ctx, q.From.ID, privateID, mid, chatID, "gate")
}

func (s *Service) cbPerm(ctx context.Context, q *tg.CallbackQuery, privateID int64, mid int, rest string) error {
	chatID, code, err := splitChatRest(rest)
	if err != nil {
		return err
	}
	cur, err := s.ChatDetail(ctx, q.From.ID, chatID)
	if err != nil {
		return err
	}
	perms := permSet(cur.Settings.MemberPerms, code, !permOn(cur.Settings.MemberPerms, code))
	if err := s.SetMemberPerms(ctx, q.From.ID, chatID, perms); err != nil {
		return err
	}
	return s.showScreen(ctx, q.From.ID, privateID, mid, chatID, "perms")
}
