package core

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/ruleengine"
	"qunguan/internal/tg"
)

// 群内命令消息和机器人回执都自动清理，避免管理操作长期占着群聊。
const groupCommandDeleteSec = 30

func (s *Service) HandleUpdate(ctx context.Context, u tg.Update) {
	if s.store.Policy().PauseJoins && u.MyChatMember == nil {
		var id int64
		switch {
		case u.Message != nil:
			id = u.Message.Chat.ID
		case u.EditedMessage != nil:
			id = u.EditedMessage.Chat.ID
		case u.ChannelPost != nil:
			id = u.ChannelPost.Chat.ID
		case u.ChatMember != nil:
			id = u.ChatMember.Chat.ID
		case u.ChatJoinRequest != nil:
			id = u.ChatJoinRequest.Chat.ID
		}
		if id < 0 {
			if chat, ok := s.store.Chat(id); !ok || chat.Removed {
				return
			}
		}
	}
	s.recordStatistics(u)
	switch {
	case u.Message != nil:
		s.onMessage(ctx, u.Message)
	case u.EditedMessage != nil:
		m := u.EditedMessage
		if model.IsGroupType(m.Chat.Type) {
			text := trim(m.Text)
			if text == "" {
				text = trim(m.Caption)
			}
			st := s.store.Settings(m.Chat.ID)
			if !s.checkSpam(ctx, m, true, st, text, skipSpamAI(st, text)) {
				s.checkRepeat(ctx, m, st, nil)
			}
		}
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
	defer s.flushPrivateVerifyNotices(ctx, m.From.ID)
	name, args, isCmd := parseCommand(m.Text)
	if name == "revive" || name == "start" && args == "revive" {
		if m.Chat.ID != m.From.ID || m.SenderChat != nil {
			return
		}
		s.showRevival(ctx, m.From.ID)
		return
	}
	if name == "manage" || name == "start" && args == "manage" {
		s.clearRuleState(m.From.ID)
		s.clearToolInput(m.From.ID)
		s.showMiniEntry(ctx, m.From.ID, 0, 0)
		return
	}
	if name == "findgroup" && m.Chat.ID == m.From.ID && m.SenderChat == nil {
		if err := s.searchCloneGroups(ctx, m.From.ID, args); err != nil {
			s.menuNotice(ctx, m.Chat.ID, err.Error())
		}
		return
	}
	if s.handlePrivateVerify(ctx, m, name, args) {
		return
	}
	if s.handlePrivateRule(ctx, m) {
		return
	}
	if s.activityInput(ctx, m, name) {
		return
	}
	if s.handleToolInput(ctx, m) {
		return
	}
	if !isCmd || (name != "start" && name != "panel") {
		_, _ = s.tg.SendMessage(ctx, m.Chat.ID, "发送 /start 打开管理面板，或发送 /revive 查看受限群聊和复活资格。", nil)
		return
	}
	s.clearRuleState(m.From.ID)
	s.clearToolInput(m.From.ID)
	s.showHome(ctx, m.From.ID, m.Chat.ID, 0)
}

func skipSpamAI(st model.Settings, text string) bool {
	if !st.AntiSpam.Filters["ai"] || !st.MessageCheckEnabled || messageMode(st) == checkOff || text == "" {
		return false
	}
	return ruleengine.New(st.ModerationRules).Match(text, "message").Matched != nil
}

func (s *Service) onGroupMessage(ctx context.Context, m *tg.Message) {
	s.touchChat(m.Chat)
	if m.From != nil {
		s.store.PutUser(m.From.Model())
	}
	for _, u := range m.NewChatMembers {
		s.onJoinAt(ctx, m.Chat, u, m.Date)
	}
	st := s.store.Settings(m.Chat.ID)
	if s.cleanSystem(m, st.Cleanup) {
		return
	}
	if m.SenderChat != nil {
		s.checkSpam(ctx, m, false, st, trim(m.Text), false)
		return
	}
	if m.From == nil || m.From.IsBot {
		return
	}
	text := trim(m.Text)
	if text == "" {
		text = trim(m.Caption)
	}
	if text == "" && !m.HasMedia() && m.RichMessage == nil && m.ViaBot == nil && !hasInlineButtons(m) {
		return
	}
	rateLimitEnabled := st.MessageCheckEnabled && st.RateLimit.Enabled
	managedCommand := false
	if name, args, ok := parseCommand(text); ok {
		if !s.addressedToOtherBot(text) {
			switch name {
			case "kick", "ban", "mute", "unmute":
				if _, err := s.Access(ctx, m.From.ID, m.Chat.ID, "view"); err != nil {
					break
				}
				s.onCommand(ctx, m, name, args)
				s.deleteGroupCommand(ctx, m)
				return
			case "start":
				if args == startGroupPayload {
					if _, err := s.Access(ctx, m.From.ID, m.Chat.ID, "view"); err == nil {
						s.deleteGroupCommand(ctx, m)
						return
					}
					break
				}
				if args != "" {
					break
				}
				if _, err := s.Access(ctx, m.From.ID, m.Chat.ID, "view"); err != nil {
					break
				}
				s.onCommand(ctx, m, name, args)
				s.deleteGroupCommand(ctx, m)
				return
			case "whitelist", "wl", "unwhitelist", "unwl":
				if !s.cmdWhitelist(ctx, m, name == "unwhitelist" || name == "unwl") {
					break
				}
				s.cleanCommand(ctx, m, st)
				return
			}
		}
		if st.AntiSpam.Filters["command"] && !slices.Contains(st.AntiSpam.Allow, m.From.ID) && len(m.Entities) > 0 && m.Entities[0].Type == "bot_command" && m.Entities[0].Offset == 0 {
			managedCommand = true
		}
		if !hasEnabledSpamFilter(st.AntiSpam.Filters) && !rateLimitEnabled && !st.AntiRepeat.Enabled &&
			!st.MessageCheckEnabled && !st.AdEnabled && !(st.KeywordEnabled && len(st.Keywords) > 0) && len(st.ModerationRules) == 0 {
			return
		}
	}
	if s.handleWhitelistKeyword(ctx, m, text) {
		return
	}
	if text != "" && s.handleVerifyText(ctx, m, text) {
		return
	}
	checkProfile := st.MessageCheckEnabled && (st.RequireAvatar || st.RequireUsername || st.SpeechChecks.CheckNickname || st.SpeechChecks.CheckBio ||
		st.SpeechChecks.RequireChannel != 0 || len(st.SpeechChecks.NicknameWords) > 0)
	member, err := s.tg.GetChatMember(ctx, m.Chat.ID, m.From.ID)
	if err != nil {
		s.modlog(m.Chat.ID, m.From.ID, "message", "skipped_unavailable", "无法确认成员身份，不处罚")
		return
	}
	if member.IsManager() {
		s.handleActivities(ctx, m)
		return
	}
	s.trackMemberMessage(m)
	if managedCommand {
		s.cleanCommandWithMember(ctx, m, st, &member)
		return
	}
	if rateLimitEnabled && memberPresent(member) && rateLimitMessageEligible(m) {
		decision := s.consumeRateLimit(time.Now(), m.Chat.ID, m.From.ID, m.MessageID, st.RateLimit)
		if decision.duplicate {
			return
		}
		if decision.exceeded {
			s.enforceRateLimit(ctx, m, st.RateLimit, decision)
			return
		}
	}
	// AI 反垃圾和广告识别共用广告模型，显式发言规则先于模型执行。
	if s.checkSpamWithMember(ctx, m, false, st, text, skipSpamAI(st, text), &member) {
		return
	}
	// 无文字的媒体仍需先经过限速和反垃圾过滤。
	if text == "" && !checkProfile {
		s.checkRepeat(ctx, m, st, &member)
		return
	}
	if checkProfile && s.checkSpeaker(ctx, m, st) {
		return
	}
	if st.AntiSpam.Filters["ai"] && !slices.Contains(st.AntiSpam.Allow, m.From.ID) {
		st.AdEnabled = false
	}
	if !s.moderateMessage(ctx, st, m, m.From.ID, text) {
		return
	}
	if s.checkRepeat(ctx, m, st, &member) {
		return
	}
	if text != "" && memberPresent(member) {
		s.handleActivities(ctx, m)
	}
}

func rateLimitMessageEligible(m *tg.Message) bool {
	return m.MessageID > 0 && m.From != nil && m.From.ID > 0 && !m.From.IsBot && m.SenderChat == nil &&
		!m.AutomaticForward && len(m.NewChatMembers) == 0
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
	s.moderateMessage(ctx, s.store.Settings(m.Chat.ID), m, uid, text)
}

func (s *Service) onCommand(ctx context.Context, m *tg.Message, name, args string) {
	switch name {
	case "start":
		// Telegram posts "/start qg" into a group right after the bot is added through the
		// official picker. It is not a command to answer, and it needs no refresh: the
		// my_chat_member update of the same join already redrew the lists. Stay silent.
		if name == "start" && args == startGroupPayload {
			return
		}
		s.groupCommandNotice(ctx, m.Chat.ID, "请在私聊里发送 /start，群里只处理 /mute、/unmute、/kick 和回复 /ban。")
	case "mute":
		s.cmdMute(ctx, m, args, false)
	case "unmute":
		s.cmdMute(ctx, m, args, true)
	case "ban":
		target, _ := commandTarget(m, args, false)
		if target == 0 {
			s.groupCommandNotice(ctx, m.Chat.ID, "请回复目标成员的消息使用 /ban。")
			return
		}
		if err := s.banWithMessage(ctx, m.From.ID, m.Chat.ID, target, replyMessageIDForTarget(m, target)); err != nil {
			s.groupCommandNotice(ctx, m.Chat.ID, esc(err.Error()))
			return
		}
		s.groupCommandNotice(ctx, m.Chat.ID, "已封禁该成员。")
	case "kick":
		s.cmdKick(ctx, m, args)
	}
}

func (s *Service) deleteGroupCommand(ctx context.Context, m *tg.Message) {
	if m == nil || m.Chat.ID == 0 || m.MessageID <= 0 {
		return
	}
	if err := s.tg.DeleteMessage(ctx, m.Chat.ID, m.MessageID); err != nil {
		actor := int64(0)
		if m.From != nil {
			actor = m.From.ID
		}
		s.modlog(m.Chat.ID, actor, "command", "delete_failed", "群命令消息自动删除失败，已加入清理重试")
		s.scheduleCleanup(m.Chat.ID, m.MessageID, 0)
	}
}

func (s *Service) groupCommandNotice(ctx context.Context, chatID int64, text string) {
	s.sendModerationNotice(ctx, chatID, text, groupCommandDeleteSec)
}

func (s *Service) cmdMute(ctx context.Context, m *tg.Message, args string, unmute bool) {
	target, minutes := commandTarget(m, args, !unmute)
	var err error
	if unmute {
		err = s.Unmute(ctx, m.From.ID, m.Chat.ID, target)
	} else {
		if minutes > 0 {
			minutes = clampMuteMinutes(minutes)
		} else {
			minutes = 0
		}
		err = s.muteWithMessage(ctx, m.From.ID, m.Chat.ID, target, minutes, replyMessageIDForTarget(m, target))
	}
	if err != nil {
		s.groupCommandNotice(ctx, m.Chat.ID, esc(err.Error()))
		return
	}
	if unmute {
		s.groupCommandNotice(ctx, m.Chat.ID, "已解除限制。")
		return
	}
	if minutes <= 0 {
		s.groupCommandNotice(ctx, m.Chat.ID, "已永久限制发言。")
		return
	}
	s.groupCommandNotice(ctx, m.Chat.ID, "已限制发言 "+strconv.Itoa(minutes)+" 分钟。")
}

func (s *Service) cmdKick(ctx context.Context, m *tg.Message, args string) {
	target, _ := commandTarget(m, args, false)
	if err := s.kickWithMessage(ctx, m.From.ID, m.Chat.ID, target, replyMessageIDForTarget(m, target)); err != nil {
		s.groupCommandNotice(ctx, m.Chat.ID, esc(err.Error()))
		return
	}
	s.groupCommandNotice(ctx, m.Chat.ID, "已踢出，对方可以重新加入。")
}

// 仅当被回复消息的作者就是本次处罚目标时，才把它加入删除列表。
func replyMessageIDForTarget(m *tg.Message, target int64) int {
	if m == nil || m.ReplyToMessage == nil || m.ReplyToMessage.From == nil || m.ReplyToMessage.MessageID <= 0 {
		return 0
	}
	if m.ReplyToMessage.From.ID != target {
		return 0
	}
	return m.ReplyToMessage.MessageID
}

func commandTarget(m *tg.Message, args string, withMinutes bool) (int64, int) {
	fields := strings.Fields(args)
	var target int64
	minutes := 0
	if m.ReplyToMessage != nil && m.ReplyToMessage.From != nil {
		target = m.ReplyToMessage.From.ID
	}
	replied := target != 0
	explicitTarget := false
	for i, f := range fields {
		if n, err := strconv.ParseInt(f, 10, 64); err == nil {
			isExplicitID := (!replied && target == 0 && n > 1000) ||
				(replied && !explicitTarget && ((!withMinutes && n > 1000) || n >= 100000 || (len(fields) >= 2 && i == 0 && n > 1000)))
			if isExplicitID {
				target = n
				explicitTarget = true
				continue
			}
			if withMinutes && n > 0 && n < 100000 {
				minutes = int(n)
			}
			continue
		}
		if withMinutes {
			if n, ok := parseMinuteField(f); ok {
				minutes = n
			}
		}
	}
	return target, minutes
}

// parseMinuteField 仅接受 <正整数>m 或 <正整数>M，避免把其他参数误当成分钟数。
func parseMinuteField(f string) (int, bool) {
	raw, ok := strings.CutSuffix(f, "m")
	if !ok {
		raw, ok = strings.CutSuffix(f, "M")
	}
	if !ok || raw == "" {
		return 0, false
	}
	for _, r := range raw {
		if r < '0' || r > '9' {
			return 0, false
		}
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return 0, false
	}
	return n, true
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
		if answer == "admit" {
			return s.approveRequest(ctx, q, sid)
		}
		if answer == "restore" {
			return s.restoreVerificationByAdmin(ctx, q, sid)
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
	if strings.HasPrefix(data, "label:") {
		return nil
	}
	if !strings.HasPrefix(data, "mr:") {
		// Any other page ends a rule wizard, so its old buttons stop working.
		s.clearRuleState(q.From.ID)
	}
	if strings.HasPrefix(data, "wc:") {
		return s.welcomeCallback(ctx, q, mid, strings.TrimPrefix(data, "wc:"))
	}
	if strings.HasPrefix(data, "ax:") {
		return s.activityCallback(ctx, q, privateID, mid, strings.TrimPrefix(data, "ax:"))
	}
	if strings.HasPrefix(data, "nmr:") {
		return s.cbNewMemberRestriction(ctx, q, privateID, mid, strings.TrimPrefix(data, "nmr:"))
	}
	s.clearToolInput(q.From.ID)
	switch {
	case strings.HasPrefix(data, "cl:"):
		return s.cloneCallback(ctx, q, strings.TrimPrefix(data, "cl:"))
	case strings.HasPrefix(data, "mini:"):
		chatID, err := parseChatID(strings.TrimPrefix(data, "mini:"))
		if err != nil {
			return bad("请重新打开管理面板")
		}
		if err := s.policyTarget(q, privateID, mid, chatID); err != nil {
			return err
		}
		s.showMiniEntry(ctx, q.From.ID, mid, chatID)
		return nil
	case data == "list" || data == "groups":
		s.showList(ctx, q.From.ID, privateID, mid)
		return nil
	case data == "home":
		s.showHome(ctx, q.From.ID, privateID, mid)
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
	case strings.HasPrefix(data, "clean:"):
		return s.cbCleanup(ctx, q, privateID, mid, strings.TrimPrefix(data, "clean:"))
	case strings.HasPrefix(data, "tg:"):
		return s.cbToggle(ctx, q, privateID, mid, strings.TrimPrefix(data, "tg:"))
	case strings.HasPrefix(data, "vt:"):
		return s.cbVerifyType(ctx, q, privateID, mid, strings.TrimPrefix(data, "vt:"))
	case strings.HasPrefix(data, "to:"):
		return s.cbTimeout(ctx, q, privateID, mid, strings.TrimPrefix(data, "to:"))
	case strings.HasPrefix(data, "te:"):
		return s.cbEntryTimeout(ctx, q, privateID, mid, strings.TrimPrefix(data, "te:"))
	case strings.HasPrefix(data, "mr:"):
		return s.cbModerateRule(ctx, q, privateID, mid, strings.TrimPrefix(data, "mr:"))
	case strings.HasPrefix(data, "pa:"):
		return s.cbPenalty(ctx, q, privateID, mid, strings.TrimPrefix(data, "pa:"))
	case strings.HasPrefix(data, "jr:"):
		return s.cbJoinRequest(ctx, q, privateID, mid, strings.TrimPrefix(data, "jr:"))
	case strings.HasPrefix(data, "ca:"):
		return s.cbControl(ctx, q, privateID, mid, strings.TrimPrefix(data, "ca:"))
	case strings.HasPrefix(data, "gs:"):
		return s.cbStatistics(ctx, q, privateID, mid, strings.TrimPrefix(data, "gs:"))
	case strings.HasPrefix(data, "mc:"):
		return s.cbMemberStatistics(ctx, q, privateID, mid, strings.TrimPrefix(data, "mc:"))
	case strings.HasPrefix(data, "nm:"):
		return s.cbNight(ctx, q, privateID, mid, strings.TrimPrefix(data, "nm:"))
	case strings.HasPrefix(data, "sp:"):
		return s.cbSpam(ctx, q, privateID, mid, strings.TrimPrefix(data, "sp:"))
	case strings.HasPrefix(data, "rp:"):
		return s.cbRepeat(ctx, q, privateID, mid, strings.TrimPrefix(data, "rp:"))
	case strings.HasPrefix(data, "sc:"):
		return s.cbSpeechChecks(ctx, q, privateID, mid, strings.TrimPrefix(data, "sc:"))
	case strings.HasPrefix(data, "rl:"):
		return s.cbRateLimit(ctx, q, privateID, mid, strings.TrimPrefix(data, "rl:"))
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
	key, setting, explicit := strings.Cut(key, ":")
	if (key == "ad" || key == "keyword") && !s.aiAvailable() {
		return bad("此项当前不可用，请重新打开设置。")
	}
	if key == "nick" || key == "bio" {
		if !validCheckMode(setting) || setting == checkJEV && !s.aiAvailable() {
			return bad("检查方式已失效，请重新打开进群验证")
		}
	} else if explicit && setting != "0" && setting != "1" {
		return bad("按钮无效")
	}
	if !explicit && key != "welcome_reset" {
		return bad("按钮已失效，请重新打开")
	}
	if err := s.policyTarget(q, privateID, mid, chatID); err != nil {
		return err
	}
	value := setting == "1"
	enabled, directOnly := setting != checkOff, setting == checkDirect
	p := SettingsPatch{}
	screen := key
	switch key {
	case "verify":
		p.VerifyEnabled = &value
		screen = "quiz"
	case "welcome":
		p.WelcomeEnabled = &value
	case "welcome_reset":
		text := model.DefaultSettings(chatID).WelcomeText
		p.WelcomeText = &text
		screen = "welcome"
	case "keyword":
		p.KeywordEnabled = &value
		if chat, ok := s.store.Chat(chatID); ok && !chat.IsChannel() {
			screen = "legacy"
		}
	case "ad":
		p.AdEnabled = &value
		screen = "spam"
	case "nick":
		p.NicknameEnabled, p.NicknameDirectOnly = &enabled, &directOnly
		screen = "profile"
	case "bio":
		p.BioEnabled, p.BioDirectOnly = &enabled, &directOnly
		screen = "profile"
	case "avatar":
		p.RequireAvatar = &value
		screen = "speech"
	case "username":
		p.RequireUsername = &value
		screen = "speech"
	case "speech":
		p.MessageCheckEnabled = &value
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
	if err := s.policyTarget(q, privateID, mid, chatID); err != nil {
		return err
	}
	if _, err := s.PatchSettings(ctx, q.From.ID, chatID, SettingsPatch{VerifyType: &typ}); err != nil {
		return err
	}
	return s.showScreen(ctx, q.From.ID, privateID, mid, chatID, "quiz")
}

func (s *Service) cbTimeout(ctx context.Context, q *tg.CallbackQuery, privateID int64, mid int, rest string) error {
	chatText, value, explicit := strings.Cut(rest, ":")
	chatID, err := parseChatID(chatText)
	if err != nil {
		return bad("聊天无效")
	}
	if err := s.policyTarget(q, privateID, mid, chatID); err != nil {
		return err
	}
	next, err := strconv.Atoi(value)
	if !explicit || err != nil || (next != 60 && next != 300 && next != 600) {
		return bad("请选择有效的验证时长")
	}
	if _, err := s.PatchSettings(ctx, q.From.ID, chatID, SettingsPatch{VerifyTimeoutSec: &next}); err != nil {
		return err
	}
	return s.showScreen(ctx, q.From.ID, privateID, mid, chatID, "quiz")
}

func (s *Service) cbEntryTimeout(ctx context.Context, q *tg.CallbackQuery, privateID int64, mid int, rest string) error {
	chatText, value, explicit := strings.Cut(rest, ":")
	chatID, err := parseChatID(chatText)
	if err != nil {
		return bad("聊天无效")
	}
	if err := s.policyTarget(q, privateID, mid, chatID); err != nil {
		return err
	}
	next, err := strconv.Atoi(value)
	if !explicit || err != nil || (next != 30 && next != 60 && next != 120) {
		return bad("请选择有效的入口点击时限")
	}
	if _, err := s.PatchSettings(ctx, q.From.ID, chatID, SettingsPatch{VerifyEntrySec: &next}); err != nil {
		return err
	}
	return s.showScreen(ctx, q.From.ID, privateID, mid, chatID, "quiz")
}
