package core

import (
	"context"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

const (
	maxGroupWhitelist  = 500
	banNoticeDeleteSec = 30
	banNoticeMaxRunes  = 900
	whitelistKeyword   = "NEXbotSave"
	whitelistReplySec  = 30
)

func isWhitelisted(ids []int64, userID int64) bool {
	return slices.Contains(ids, userID)
}

func verifyTypeLabel(typ string) string {
	switch typ {
	case "math":
		return "算术题"
	case "image":
		return "图片"
	case "grid":
		return "网格"
	case "qa":
		return "自定义问答"
	case "arcade":
		return "小游戏"
	case "turnstile":
		return "人机验证"
	default:
		return typ
	}
}

func verifyFailReason(v model.Verification, status string) string {
	reason := "入群验证未通过"
	switch status {
	case "timeout":
		reason = "入群验证超时未完成"
	case "failed":
		reason = "入群验证答错次数已用完"
	}
	if label := verifyTypeLabel(v.Type); label != "" {
		reason += "（验证方式：" + label + "）"
	}
	return reason
}

// 群内封禁通知只展示适合公开的原因；完整规则、关键词和模型诊断留在审核记录里。
func publicBanReason(detail string) string {
	detail = strings.TrimSpace(detail)
	switch {
	case detail == "":
		return "违反本群规则"
	case strings.HasPrefix(detail, "反垃圾："):
		return detail
	case strings.HasPrefix(detail, "发言限速："):
		return detail
	case strings.HasPrefix(detail, "发言要求未满足"):
		return detail
	default:
		return "发言或资料违反本群审核规则"
	}
}

// 群内多机器人场景下，只处理明确发给本机器人的白名单命令。
func (s *Service) addressedToOtherBot(text string) bool {
	head := strings.TrimSpace(text)
	if i := strings.IndexAny(head, " \t\r\n"); i >= 0 {
		head = head[:i]
	}
	at := strings.IndexByte(head, '@')
	if at < 0 {
		return false
	}
	target := strings.ToLower(strings.TrimSpace(head[at+1:]))
	me := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(s.botIdentity().Username), "@"))
	return target != "" && target != me
}

func commandArguments(m *tg.Message) string {
	raw := m.Text
	if strings.TrimSpace(raw) == "" {
		raw = m.Caption
	}
	raw = strings.TrimSpace(raw)
	i := strings.IndexFunc(raw, unicode.IsSpace)
	if i < 0 {
		return ""
	}
	return strings.TrimSpace(raw[i:])
}

func whitelistKeywordTarget(text string) (target int64, matched, valid bool) {
	text = strings.TrimSpace(text)
	if len(text) < len(whitelistKeyword) || !strings.EqualFold(text[:len(whitelistKeyword)], whitelistKeyword) {
		return 0, false, false
	}
	rest := text[len(whitelistKeyword):]
	if rest != "" {
		r, _ := utf8.DecodeRuneInString(rest)
		if !unicode.IsSpace(r) {
			return 0, false, false
		}
	}
	fields := strings.Fields(strings.NewReplacer(",", " ", "，", " ").Replace(strings.TrimSpace(rest)))
	if len(fields) != 1 {
		return 0, true, false
	}
	id, err := strconv.ParseInt(fields[0], 10, 64)
	if err != nil || id <= 0 {
		return 0, true, false
	}
	return id, true, true
}

func (s *Service) whitelistAdminError(chatID, target int64, err error) string {
	if op, ok := err.(*OpError); ok {
		return op.Msg
	}
	s.modlog(chatID, target, "whitelist", "save_failed", err.Error())
	return "保存白名单失败，请检查服务日志和数据文件写入权限。"
}

func (s *Service) whitelistNotice(ctx context.Context, chatID int64, text string) {
	s.sendModerationNotice(ctx, chatID, text, whitelistReplySec)
}

func whitelistTarget(m *tg.Message, args string) (int64, bool) {
	if raw := strings.TrimSpace(args); raw != "" {
		fields := strings.Fields(strings.NewReplacer(",", " ", "，", " ").Replace(raw))
		if len(fields) == 0 {
			return 0, false
		}
		id, err := strconv.ParseInt(fields[0], 10, 64)
		if err != nil || id <= 0 {
			return 0, false
		}
		return id, true
	}
	if m.ReplyToMessage != nil && m.ReplyToMessage.From != nil && !m.ReplyToMessage.From.IsBot && m.ReplyToMessage.From.ID > 0 {
		return m.ReplyToMessage.From.ID, true
	}
	return 0, false
}

// AddWhitelist 将成员加入本群入群白名单，并解除封禁，使其可重新申请或加入。
// 仅群管理员可操作；真实权限由 Access 实时查询 Telegram。
func (s *Service) AddWhitelist(ctx context.Context, actor, chatID, target int64) (bool, error) {
	acc, err := s.Access(ctx, actor, chatID, "restrict")
	if err != nil {
		return false, err
	}
	if !acc.Chat.IsGroup() {
		return false, denied("白名单仅适用于群组")
	}
	if target <= 0 || target == s.botIdentity().ID {
		return false, bad("用户 ID 无效")
	}
	// 白名单会让该成员之后的入群申请由机器人自动批准，需具备相同的邀请成员权限。
	if !acc.Member.Flags().CanInviteUsers {
		return false, denied("你没有邀请用户权限，不能添加可自动通过入群申请的白名单。")
	}
	_, clientCanApprove := s.tg.(interface {
		ApproveChatJoinRequest(context.Context, int64, int64) error
	})
	autoApprove := acc.Chat.Type == "supergroup" && acc.Bot.Flags().CanInviteUsers && clientCanApprove
	s.revivalMu.Lock()
	defer s.revivalMu.Unlock()
	if _, err := s.store.UpdateSettings(chatID, func(st *model.Settings) error {
		if !controlAllowed(acc.Member, st.ControlAccess) {
			return denied("当前控制权限不允许你配置机器人")
		}
		if isWhitelisted(st.Whitelist, target) {
			return nil
		}
		if len(st.Whitelist) >= maxGroupWhitelist {
			return bad(fmt.Sprintf("本群白名单最多 %d 人", maxGroupWhitelist))
		}
		st.Whitelist = append(st.Whitelist, target)
		return nil
	}); err != nil {
		return false, err
	}
	s.modlog(chatID, target, "whitelist", "added", "操作者 "+itoa(actor))

	member, memberErr := s.tg.GetChatMember(ctx, chatID, target)
	// 解封后才可重新申请或通过群链接加入。只有被封禁的成员会被 Telegram 解封。
	// UnbanChatMember 使用 only_if_banned，对仍在群内的待验证成员是安全的空操作。
	unbanErr := s.tg.UnbanChatMember(ctx, chatID, target)
	if unbanErr != nil {
		s.modlog(chatID, target, "whitelist", "unban_failed", "操作者 "+itoa(actor))
	}
	// 如果成员当前仍在群里等待验证，直接按通过处理，避免白名单后仍被锁住或按超时处罚。
	released, releaseErr := s.releaseVerificationForWhitelistLocked(ctx, chatID, target)
	// 只在对应限制已经解除时撤销旧复活资格；仍在禁言/受限的成员保留原有自助恢复资格。
	revokeEligibility := false
	switch {
	case memberErr != nil:
		revokeEligibility = false
	case released && releaseErr == nil:
		revokeEligibility = true
	case member.Status == "restricted":
		revokeEligibility = false
	case member.Status == "kicked":
		revokeEligibility = unbanErr == nil
	default:
		revokeEligibility = true
	}
	var revokeErr error
	if revokeEligibility {
		revokeErr = s.store.RevokeRecoveryEligibility(chatID, target)
		if revokeErr != nil {
			s.modlog(chatID, target, "whitelist", "revoke_failed", revokeErr.Error())
		}
	}
	if unbanErr != nil {
		return autoApprove, bad("已加入本群白名单，但解除封禁失败，请管理员在群成员列表手动解封。")
	}
	if releaseErr != nil {
		s.modlog(chatID, target, "whitelist", "release_failed", releaseErr.Error())
		return autoApprove, bad("已加入本群白名单，但当前验证限制未自动解除，请管理员核对成员状态。")
	}
	if revokeErr != nil {
		return autoApprove, bad("已加入本群白名单，但旧复活资格撤销失败，请管理员核对。")
	}
	return autoApprove, nil
}

// RemoveWhitelist 将成员移出本群入群白名单，不改变其当前成员或封禁状态。
func (s *Service) RemoveWhitelist(ctx context.Context, actor, chatID, target int64) error {
	acc, err := s.Access(ctx, actor, chatID, "settings")
	if err != nil {
		return err
	}
	if !acc.Chat.IsGroup() {
		return denied("白名单仅适用于群组")
	}
	if target <= 0 {
		return bad("用户 ID 无效")
	}
	if _, err := s.store.UpdateSettings(chatID, func(st *model.Settings) error {
		if !controlAllowed(acc.Member, st.ControlAccess) {
			return denied("当前控制权限不允许你配置机器人")
		}
		found := false
		for _, id := range st.Whitelist {
			if id == target {
				found = true
				break
			}
		}
		if !found {
			return bad("该用户不在本群白名单中")
		}
		next := st.Whitelist[:0]
		for _, id := range st.Whitelist {
			if id == target {
				continue
			}
			next = append(next, id)
		}
		if len(next) == 0 {
			st.Whitelist = nil
		} else {
			st.Whitelist = append([]int64(nil), next...)
		}
		return nil
	}); err != nil {
		return err
	}
	s.modlog(chatID, target, "whitelist", "removed", "操作者 "+itoa(actor))
	return nil
}

func (s *Service) cmdWhitelist(ctx context.Context, m *tg.Message, remove bool) bool {
	text := m.Text
	if strings.TrimSpace(text) == "" {
		text = m.Caption
	}
	if s.addressedToOtherBot(text) {
		return false
	}
	chat, ok := s.store.Chat(m.Chat.ID)
	if !ok || !chat.IsGroup() {
		return false
	}
	// 普通成员的消息不能被白名单指令提前放行，应继续走限速、反垃圾和内容检查。
	if _, err := s.Access(ctx, m.From.ID, m.Chat.ID, "view"); err != nil {
		return false
	}
	defer s.deleteWhitelistCommand(ctx, m)
	args := commandArguments(m)
	if !remove && strings.TrimSpace(args) == "" && (m.ReplyToMessage == nil || m.ReplyToMessage.From == nil || m.ReplyToMessage.From.IsBot) {
		if _, err := s.Access(ctx, m.From.ID, m.Chat.ID, "settings"); err != nil {
			s.whitelistNotice(ctx, m.Chat.ID, "❌ "+esc(s.whitelistAdminError(m.Chat.ID, 0, err)))
			return true
		}
		count := len(s.store.Settings(m.Chat.ID).Whitelist)
		s.whitelistNotice(ctx, m.Chat.ID, fmt.Sprintf(
			"📋 <b>本群入群白名单</b>\n当前共 %d 人。\n管理员发送 <code>NEXbotSave 用户ID</code> 添加，<code>/unwhitelist 用户ID</code> 移除。", count))
		return true
	}
	target, ok := whitelistTarget(m, args)
	if !ok {
		usage := "用法：<code>/whitelist 用户数字ID</code>（也可以回复该成员的消息）"
		if remove {
			usage = "用法：<code>/unwhitelist 用户数字ID</code>（也可以回复该成员的消息）"
		}
		s.whitelistNotice(ctx, m.Chat.ID, usage)
		return true
	}
	if remove {
		if err := s.RemoveWhitelist(ctx, m.From.ID, m.Chat.ID, target); err != nil {
			s.whitelistNotice(ctx, m.Chat.ID, "❌ "+esc(s.whitelistAdminError(m.Chat.ID, target, err)))
			return true
		}
		s.whitelistNotice(ctx, m.Chat.ID, "✅ 已将 <code>"+itoa(target)+"</code> 移出本群白名单。")
		return true
	}
	s.addWhitelistAndReply(ctx, m, target)
	return true
}

func (s *Service) addWhitelistAndReply(ctx context.Context, m *tg.Message, target int64) {
	autoApprove, err := s.AddWhitelist(ctx, m.From.ID, m.Chat.ID, target)
	if err != nil {
		s.whitelistNotice(ctx, m.Chat.ID, "❌ "+esc(s.whitelistAdminError(m.Chat.ID, target, err)))
		return
	}
	text := "✅ 已将 <code>" + itoa(target) + "</code> 加入本群白名单并解除封禁。\n"
	if autoApprove {
		text += "该成员重新申请入群时将自动通过并跳过入群验证。"
	} else {
		text += "⚠️ 机器人缺少「邀请用户」权限，入群申请不会自动批准，需管理员手动通过；通过群链接直接加入仍会跳过验证。"
	}
	s.whitelistNotice(ctx, m.Chat.ID, text)
}

func (s *Service) deleteWhitelistCommand(ctx context.Context, m *tg.Message) {
	if m == nil || m.MessageID <= 0 || m.Chat.ID == 0 {
		return
	}
	if err := s.tg.DeleteMessage(ctx, m.Chat.ID, m.MessageID); err != nil {
		s.modlog(m.Chat.ID, m.From.ID, "whitelist", "command_delete_failed", "白名单命令消息自动删除失败，已加入清理重试")
		s.scheduleCleanup(m.Chat.ID, m.MessageID, 0)
	}
}

func (s *Service) handleWhitelistKeyword(ctx context.Context, m *tg.Message, text string) bool {
	target, matched, valid := whitelistKeywordTarget(text)
	if !matched {
		return false
	}
	chat, ok := s.store.Chat(m.Chat.ID)
	if !ok || !chat.IsGroup() {
		return false
	}
	// 非管理员的普通聊天内容照常进入审核，不能被关键词截走。
	if _, err := s.Access(ctx, m.From.ID, m.Chat.ID, "view"); err != nil {
		return false
	}
	defer s.deleteWhitelistCommand(ctx, m)
	if !valid {
		s.whitelistNotice(ctx, m.Chat.ID, "用法：<code>"+whitelistKeyword+" 用户数字ID</code>")
		return true
	}
	s.addWhitelistAndReply(ctx, m, target)
	return true
}

// 调用方持有 revivalMu。白名单成员若有待验证或等待恢复的记录，先放行限制并结束验证，避免后续超时处罚。
func (s *Service) releaseVerificationForWhitelistLocked(ctx context.Context, chatID, target int64) (bool, error) {
	if v, ok := s.store.RestoringVerification(chatID, target); ok {
		if v.VerifyBot != 0 && v.VerifyBot != s.botIdentity().ID {
			return true, denied("验证记录属于其他机器人，请管理员核对")
		}
		if v.RecoveryBlocked {
			s.manualVerification(ctx, v, "原验证身份或限制来源已变化。")
			return true, denied("验证状态已转人工，请管理员核对")
		}
		err := s.completeVerifyPass(ctx, v)
		if err == errRestorePending {
			return true, nil
		}
		return true, err
	}
	v, ok := s.store.PendingVerify(chatID, target)
	if !ok {
		return false, nil
	}
	if v.VerifyBot != 0 && v.VerifyBot != s.botIdentity().ID {
		return true, denied("验证记录属于其他机器人，请管理员核对")
	}
	if v.RecoveryBlocked {
		s.manualVerification(ctx, v, "原验证身份或限制来源已变化。")
		return true, denied("验证状态已转人工，请管理员核对")
	}
	// 直接完成原子状态转换，不复用 ClaimVerify：白名单是管理员放行，Turnstile 密钥被拒时也应能解除验证限制。
	if err := s.store.ChangeVerification(v.ID, func(cur *model.Verification) error {
		if cur.Status != "pending" || cur.ChatID != chatID || cur.UserID != target {
			return bad("验证状态已变化")
		}
		cur.Status = verifyRestoreWaiting
		cur.RecheckAt = time.Time{}
		cur.RestoreFailedAt = time.Time{}
		cur.RestoreNoticeID = 0
		return nil
	}); err != nil {
		return true, err
	}
	claimed, ok := s.store.Verify(v.ID)
	if !ok {
		return true, nil
	}
	s.clearVerificationPrompt(claimed)
	err := s.completeVerifyPass(ctx, claimed)
	if err == errRestorePending {
		return true, nil
	}
	return true, err
}

func (s *Service) autoApproveWhitelistedJoinRequest(ctx context.Context, chat model.Chat, r *tg.ChatJoinRequest) bool {
	identity := s.botIdentity()
	bot, err := s.tg.GetChatMember(ctx, chat.ID, identity.ID)
	if err != nil || !bot.IsManager() || !bot.Flags().CanInviteUsers {
		s.modlog(chat.ID, r.From.ID, "join_request", "skipped_no_bot_permission", "白名单自动通过需要机器人「邀请用户」权限，申请留给管理员")
		return false
	}
	api, ok := s.tg.(interface {
		ApproveChatJoinRequest(context.Context, int64, int64) error
	})
	if !ok {
		s.modlog(chat.ID, r.From.ID, "join_request", "skipped_unavailable", "当前客户端不能批准申请，白名单申请留给管理员")
		return false
	}
	if err := api.ApproveChatJoinRequest(ctx, chat.ID, r.From.ID); err != nil {
		s.modlog(chat.ID, r.From.ID, "join_request", "skipped_api", "白名单自动通过失败："+err.Error())
		return false
	}
	s.modlog(chat.ID, r.From.ID, "join_request", "approved_whitelist", "白名单自动通过")
	s.notice(ctx, chat.ID, "approval", "✅ "+mention(r.From)+" 在本群白名单中，已自动通过入群申请。")
	return true
}

// notifyBan 在群内发送可展开的封禁原因和可复制的白名单命令，并安排自动删除。
func (s *Service) notifyBan(ctx context.Context, chatID, userID int64, reason string) bool {
	return s.notifyBanWith(ctx, chatID, userID, reason, banNoticeDeleteSec, "")
}

func (s *Service) notifyBanWith(ctx context.Context, chatID, userID int64, reason string, deleteSec int, note string) bool {
	if userID <= 0 || userID == s.botIdentity().ID {
		return false
	}
	chat, ok := s.store.Chat(chatID)
	if !ok || chat.Removed || !chat.IsGroup() {
		return false
	}
	reason = strings.TrimSpace(reason)
	if reason == "" {
		reason = "违反本群规则"
	}
	if utf8.RuneCountInString(reason) > banNoticeMaxRunes {
		reason = string([]rune(reason)[:banNoticeMaxRunes]) + "…"
	}
	text := "🚫 " + mention(s.verificationUser(userID)) + " 已被封禁\n" +
		"TGID：<code>" + itoa(userID) + "</code>\n" +
		"封禁原因（点按展开）：\n" +
		"<blockquote expandable>" + esc(reason) + "</blockquote>\n" +
		"如被误封，管理员可复制发送到本群加入白名单并解封：\n" +
		"<code>" + whitelistKeyword + " " + itoa(userID) + "</code>"
	if note = strings.TrimSpace(note); note != "" {
		text += "\n处置：" + esc(note)
	}
	return s.sendModerationNotice(ctx, chatID, text, deleteSec)
}
