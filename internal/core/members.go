package core

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

func (s *Service) onMyChatMember(ctx context.Context, ev *tg.ChatMemberUpdated) {
	if ev.Chat.Type == "private" {
		return
	}
	removed := ev.NewChatMember.Status == "left" || ev.NewChatMember.Status == "kicked"
	ch := model.Chat{
		ID: ev.Chat.ID, Type: ev.Chat.Type, Title: ev.Chat.Title, Username: ev.Chat.Username,
		BotStatus: ev.NewChatMember.Status, BotPerms: ev.NewChatMember.Flags(), Removed: removed,
	}
	if err := s.store.UpsertChat(ch); err != nil {
		slog.Error("upsert chat", "err", err)
		return
	}
	kind := "bot_joined"
	if removed {
		kind = "bot_removed"
	} else if ev.OldChatMember.Status == "administrator" || ev.OldChatMember.Status == "member" || ev.OldChatMember.Status == "creator" {
		kind = "bot_permissions"
	}
	_ = s.store.AddAudit(ch.ID, ev.From.ID, kind, ev.NewChatMember.Status)
	if !removed {
		s.syncAdmins(ctx, ch.ID)
	}
	s.refreshListsForChat(ctx, ch.ID)
}

func (s *Service) syncAdmins(ctx context.Context, chatID int64) {
	botID := s.botIdentity().ID
	admins, err := s.tg.GetChatAdministrators(ctx, chatID)
	if err != nil {
		slog.Warn("getChatAdministrators", "chat", chatID, "err", err)
		return
	}
	seen := map[int64]bool{}
	for _, m := range admins {
		if m.User.ID == 0 {
			continue
		}
		seen[m.User.ID] = true
		s.store.PutUser(m.User.Model())
		prev, had := s.store.Admin(chatID, m.User.ID)
		_ = s.store.PutAdmin(model.Admin{
			ChatID: chatID, UserID: m.User.ID, Status: m.Status, Flags: m.Flags(),
		})
		if m.IsManager() && (!had || !prev.IsManager()) {
			_ = s.store.AddAudit(chatID, m.User.ID, "admin_granted", m.User.FirstName)
		}
	}
	for _, prev := range s.store.AdminsByChat(chatID) {
		if seen[prev.UserID] || !prev.IsManager() || prev.UserID == botID {
			continue
		}
		prev.Status = "member"
		_ = s.store.PutAdmin(prev)
		_ = s.store.AddAudit(chatID, prev.UserID, "admin_revoked", "不在管理员列表")
	}
}

func (s *Service) onChatMember(ctx context.Context, ev *tg.ChatMemberUpdated) {
	botID := s.botIdentity().ID
	if ev.Chat.Type == "private" {
		return
	}
	s.touchChat(ev.Chat)
	if ev.NewChatMember.User.ID == botID {
		s.onMyChatMember(ctx, ev)
		return
	}
	user := ev.NewChatMember.User
	s.store.PutUser(user.Model())
	prev, had := s.store.Admin(ev.Chat.ID, user.ID)
	next := model.Admin{
		ChatID: ev.Chat.ID, UserID: user.ID, Status: ev.NewChatMember.Status, Flags: ev.NewChatMember.Flags(),
	}
	_ = s.store.PutAdmin(next)
	if next.IsManager() && (!had || !prev.IsManager()) {
		_ = s.store.AddAudit(ev.Chat.ID, user.ID, "admin_granted", user.FirstName)
	}
	if had && prev.IsManager() && !next.IsManager() {
		_ = s.store.AddAudit(ev.Chat.ID, user.ID, "admin_revoked", next.Status)
	}
	if next.Status == "left" || next.Status == "kicked" {
		_ = s.store.AddAudit(ev.Chat.ID, user.ID, "member_left", next.Status)
		if model.IsGroupType(ev.Chat.Type) {
			s.cancelVerifyOnDeparture(ev.Chat.ID, user.ID)
		}
	}
	// Whether this person gained or lost the right to manage is read from the event's
	// own old and new member. The stored record may already be current (a web request
	// refreshes it), so it cannot tell. Redraw only their open list, and only for a chat
	// the bot is still in.
	if ev.OldChatMember.IsManager() != next.IsManager() {
		if c, ok := s.store.Chat(ev.Chat.ID); ok && !c.Removed {
			s.refreshListFor(ctx, user.ID)
		}
	}
	old := ev.OldChatMember.Status
	joined := (old == "left" || old == "kicked" || old == "") && (next.Status == "member" || next.Status == "restricted")
	if joined && !user.IsBot {
		s.onJoin(ctx, ev.Chat, user)
	}
}

func (s *Service) touchChat(ch tg.Chat) {
	cur, ok := s.store.Chat(ch.ID)
	if !ok || ch.Type == "private" {
		return
	}
	if ch.Title != "" {
		cur.Title = ch.Title
	}
	if ch.Username != "" {
		cur.Username = ch.Username
	}
	if ch.Type != "" {
		cur.Type = ch.Type
	}
	_ = s.store.UpsertChat(cur)
}

func (s *Service) onceJoin(chatID, userID int64) bool {
	key := fmt.Sprintf("%d:%d", chatID, userID)
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for key, t := range s.joins {
		if now.Sub(t) >= 2*time.Minute {
			delete(s.joins, key)
		}
	}
	if t, ok := s.joins[key]; ok && now.Sub(t) < 2*time.Minute {
		return false
	}
	s.joins[key] = now
	return true
}

func (s *Service) onJoin(ctx context.Context, chat tg.Chat, user tg.User) {
	if user.IsBot || user.ID == s.botIdentity().ID || !model.IsGroupType(chat.Type) {
		return
	}
	if !s.onceJoin(chat.ID, user.ID) {
		return
	}
	s.store.PutUser(user.Model())
	member, err := s.tg.GetChatMember(ctx, chat.ID, user.ID)
	if err == nil && member.IsManager() {
		return
	}
	stored, ok := s.store.Chat(chat.ID)
	if !ok {
		return
	}
	if s.judgeProfile(ctx, stored, user) {
		return
	}
	st := s.store.Settings(chat.ID)
	if st.VerifyEnabled {
		if s.startVerify(ctx, stored, user, st) {
			return
		}
	}
	s.sendWelcome(ctx, stored, user, st)
}

func (s *Service) sendWelcome(ctx context.Context, chat model.Chat, user tg.User, st model.Settings) {
	if !st.WelcomeEnabled || trim(st.WelcomeText) == "" || chat.IsChannel() {
		return
	}
	text := "欢迎 " + mention(user) + "。\n" + esc(st.WelcomeText)
	if _, err := s.tg.SendMessage(ctx, chat.ID, text, nil); err != nil {
		slog.Warn("welcome", "err", err)
	}
}
