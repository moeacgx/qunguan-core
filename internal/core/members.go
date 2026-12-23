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
	if ev.Chat.Type == "supergroup" && (removed || !ev.NewChatMember.IsManager() || !ev.NewChatMember.Flags().CanRestrictMembers) {
		s.revivalMu.Lock()
		err := s.store.SuspendChatVerifications(ev.Chat.ID)
		s.revivalMu.Unlock()
		if err != nil {
			s.modlog(ev.Chat.ID, 0, "revive", "save_failed", "机器人权限变化，旧复活资格失效标记保存失败")
		}
	}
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
	s.observeRestriction(ev)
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
	departed := next.Status == "left" || next.Status == "kicked" ||
		(next.Status == "restricted" && ev.NewChatMember.IsMember != nil && !*ev.NewChatMember.IsMember)
	if departed {
		s.invalidateApproval(ev.Chat.ID, user.ID)
		_ = s.store.AddAudit(ev.Chat.ID, user.ID, "member_left", next.Status)
		if model.IsGroupType(ev.Chat.Type) {
			s.cancelVerifyOnDeparture(ev.Chat.ID, user.ID)
		}
	}
	// 退群或其他管理员接管个人限制后，旧的入群记录不再授权机器人解禁。
	if ev.Chat.Type == "supergroup" && (departed || (ev.From.ID != 0 && ev.From.ID != botID && ev.OldChatMember.Status == "restricted")) {
		s.forgetNewMemberMute(ev, departed)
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
	wasOutside := old == "left" || old == "kicked" || old == "" || (old == "restricted" && ev.OldChatMember.IsMember != nil && !*ev.OldChatMember.IsMember)
	joined := wasOutside && !next.IsManager() && memberPresent(ev.NewChatMember)
	if joined && !user.IsBot {
		s.onJoinAt(ctx, ev.Chat, user, ev.Date)
	}
}

func (s *Service) forgetNewMemberMute(ev *tg.ChatMemberUpdated, departed bool) {
	chatID, userID := ev.Chat.ID, ev.NewChatMember.User.ID
	s.muteMu.Lock()
	defer s.muteMu.Unlock()
	lock, ok := s.store.MuteLock(chatID, userID)
	if !ok || !lock.NewMember {
		return
	}
	if !departed && (!ownsMute(lock, ev.OldChatMember) || ownsMute(lock, ev.NewChatMember)) {
		return
	}
	if err := s.store.SetMuteLock(chatID, userID, model.MuteLock{}); err != nil {
		s.modlog(chatID, userID, "new_member", "save_failed", "清除已失效的入群限制记录失败")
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

func (s *Service) onJoinAt(ctx context.Context, chat tg.Chat, user tg.User, joined int64) {
	if joined <= 0 || joined > time.Now().Unix() {
		joined = time.Now().Unix()
	}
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
	if !ok || stored.Removed {
		return
	}
	st := s.store.Settings(chat.ID)
	skipQuiz := s.consumeApproval(chat.ID, user.ID, joined)
	whitelisted := isWhitelisted(st.Whitelist, user.ID)
	if whitelisted {
		// 白名单成员可能带着上次未完成的验证/恢复记录重新入群，先完成放行，不能直接标记为失效。
		s.revivalMu.Lock()
		released, releaseErr := s.releaseVerificationForWhitelistLocked(ctx, chat.ID, user.ID)
		var revokeErr error
		if releaseErr == nil {
			revokeErr = s.store.RevokeRecoveryEligibility(chat.ID, user.ID)
		}
		s.revivalMu.Unlock()
		if releaseErr != nil {
			s.modlog(chat.ID, user.ID, "whitelist", "release_failed", releaseErr.Error())
			return
		}
		if revokeErr != nil {
			s.modlog(chat.ID, user.ID, "whitelist", "revoke_failed", revokeErr.Error())
			return
		}
		st = s.store.Settings(chat.ID)
		if st.NewMemberRestriction != nil && st.NewMemberRestriction.Enabled && stored.Type == "supergroup" {
			if !s.applyNewMemberRestrictionAfterRestore(ctx, stored.ID, user.ID, joined, *st.NewMemberRestriction) {
				s.applyNewMemberRestriction(ctx, stored.ID, user.ID, joined, *st.NewMemberRestriction)
			}
		}
		s.modlog(chat.ID, user.ID, "whitelist", "join_bypass", "白名单成员跳过资料检查与入群验证")
		if !released {
			s.sendWelcome(ctx, stored, user, st)
		}
		return
	}
	if _, pending := s.store.PendingVerify(chat.ID, user.ID); pending {
		return
	}
	s.revivalMu.Lock()
	revokeErr := s.invalidateRecovery(chat.ID, user.ID)
	s.revivalMu.Unlock()
	if revokeErr != nil {
		return
	}
	if s.judgeProfile(ctx, stored, user) {
		return
	}
	st = s.store.Settings(chat.ID)
	if st.NewMemberRestriction != nil && st.NewMemberRestriction.Enabled && stored.Type == "supergroup" {
		s.applyNewMemberRestriction(ctx, stored.ID, user.ID, joined, *st.NewMemberRestriction)
	}
	if st.VerifyEnabled && !(st.AdminApproval && skipQuiz) {
		s.startVerify(ctx, stored, user, st, time.Unix(joined, 0))
		return
	}
	s.sendWelcome(ctx, stored, user, st)
}

// 先建立入群禁言，验证流程会记录它的原始截止时间，答对后仅恢复剩余限制。
func (s *Service) applyNewMemberRestriction(ctx context.Context, chatID, userID, joined int64, rule model.NewMemberRestriction) {
	if rule.Minutes < 0 || rule.Minutes > model.MaxMuteMinutes || userID <= 0 {
		return
	}
	if _, pending := s.store.PendingVerify(chatID, userID); pending {
		return
	}
	bot, err := s.tg.GetChatMember(ctx, chatID, s.botIdentity().ID)
	if err != nil || !bot.IsManager() || !bot.Flags().CanRestrictMembers {
		s.modlog(chatID, userID, "new_member", "skipped_no_bot_permission", "无法确认机器人限制成员权限")
		return
	}
	s.muteMu.Lock()
	defer s.muteMu.Unlock()
	member, err := s.tg.GetChatMember(ctx, chatID, userID)
	if err != nil || !memberPresent(member) || member.IsManager() || member.User.IsBot {
		return
	}
	var until int64
	if rule.Minutes > 0 {
		until = joined + int64(rule.Minutes)*60
		if until-time.Now().Unix() < 40 {
			s.modlog(chatID, userID, "new_member", "skipped_expiry", "入群消息延迟，剩余时长过短或已到期")
			return
		}
		// 长期个人权限无法由更短的临时禁言覆盖，否则到期将丢失原限制。
		if member.Status == "restricted" && (member.UntilDate == 0 || member.UntilDate > until) {
			s.modlog(chatID, userID, "new_member", "kept_restricted", "保留原有的长期个人限制")
			return
		}
	}
	if current := s.store.Settings(chatID).NewMemberRestriction; current == nil || *current != rule {
		return
	}
	if member.Status == "restricted" && permsOfMember(member) == model.ClosedPermissions() && (member.UntilDate == 0 || member.UntilDate == until) {
		return
	}
	if err := s.applyMemberMute(ctx, chatID, userID, until, member, true); err != nil {
		s.modlog(chatID, userID, "new_member", "skipped_api", err.Error())
		return
	}
	s.modlog(chatID, userID, "new_member", "restricted", "新成员禁言："+newMemberDuration(rule.Minutes))
}

// 验证恢复正在后台重试时，把本次入群的新成员禁言合并进待恢复记录，由恢复流程一并落实。
// 返回 true 表示已接管处理，调用方不再执行立即禁言。
func (s *Service) applyNewMemberRestrictionAfterRestore(ctx context.Context, chatID, userID, joined int64, rule model.NewMemberRestriction) bool {
	if rule.Minutes < 0 || rule.Minutes > model.MaxMuteMinutes || userID <= 0 {
		return false
	}
	var until int64
	if rule.Minutes > 0 {
		until = joined + int64(rule.Minutes)*60
	}
	s.revivalMu.Lock()
	defer s.revivalMu.Unlock()
	v, ok := s.store.RestoringVerification(chatID, userID)
	if !ok {
		return false
	}
	if rule.Minutes > 0 && until-time.Now().Unix() < 40 {
		s.modlog(chatID, userID, "new_member", "skipped_expiry", "入群消息延迟，剩余时长过短或已到期")
		return true
	}
	if rule.Minutes > 0 && v.PriorRestricted && (v.PriorUntil == 0 || v.PriorUntil > until) {
		s.modlog(chatID, userID, "new_member", "kept_restricted", "保留原有的长期个人限制")
		return true
	}
	if v.PriorRestricted && v.PriorPerms == model.ClosedPermissions() && v.PriorUntil == until {
		return true
	}
	if err := s.store.MergeNewMemberMuteIntoRestore(v.ID, chatID, userID, until); err != nil {
		s.modlog(chatID, userID, "new_member", "save_failed", "待恢复的新成员禁言保存失败："+err.Error())
		return true
	}
	s.modlog(chatID, userID, "new_member", "restricted_pending_restore", "新成员禁言将在验证恢复后生效："+newMemberDuration(rule.Minutes))
	return true
}

func (s *Service) sendWelcome(ctx context.Context, chat model.Chat, user tg.User, st model.Settings) {
	if !st.WelcomeEnabled || trim(st.WelcomeText) == "" || chat.IsChannel() {
		return
	}
	text := renderWelcome(st.WelcomeText, chat.Title, user)
	s.sendModerationNoticeWithKeyboard(ctx, chat.ID, text, st.Cleanup.Welcome, welcomeMessageKeyboard(st.WelcomeButtons, st.WelcomeButtonLayout))
}
