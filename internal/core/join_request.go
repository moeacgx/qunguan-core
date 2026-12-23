package core

import (
	"context"
	"fmt"
	"strings"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

const joinRequestSeenTTL = 10 * time.Minute

// onceJoinRequest reports whether this exact request (chat, user, request date)
// is seen for the first time. Telegram can deliver one update more than once.
func (s *Service) onceJoinRequest(chatID, userID, date int64) bool {
	key := fmt.Sprintf("%d:%d:%d", chatID, userID, date)
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.jrSeen == nil {
		s.jrSeen = map[string]time.Time{}
	}
	for k, t := range s.jrSeen {
		if now.Sub(t) >= joinRequestSeenTTL {
			delete(s.jrSeen, k)
		}
	}
	if _, ok := s.jrSeen[key]; ok {
		return false
	}
	s.jrSeen[key] = now
	return true
}

// 两项检查独立完成。仅拒绝有明确违规证据的本次申请，其他情况留给管理员。
func (s *Service) onJoinRequest(ctx context.Context, r *tg.ChatJoinRequest) {
	if r.From.ID == 0 || r.From.IsBot || r.Chat.ID == 0 {
		return
	}
	chat, ok := s.store.Chat(r.Chat.ID)
	if !ok || chat.Removed || chat.Type != "supergroup" {
		return
	}
	st := s.store.Settings(chat.ID)
	scr := st.JoinRequestScreening
	if !s.onceJoinRequest(chat.ID, r.From.ID, r.Date) {
		return
	}
	s.invalidateApproval(chat.ID, r.From.ID)
	s.store.PutUser(r.From.Model())
	if isWhitelisted(st.Whitelist, r.From.ID) {
		if s.autoApproveWhitelistedJoinRequest(ctx, chat, r) {
			return
		}
		if st.AdminApproval {
			s.offerApproval(ctx, r)
		}
		return
	}
	if !scr.Enabled || (!scr.CheckNickname && !scr.CheckBio) {
		if st.AdminApproval {
			s.offerApproval(ctx, r)
		}
		return
	}

	// can_invite_users is what Telegram requires to decide a request. Read it live;
	// the stored copy may be stale.
	identity := s.botIdentity()
	bot, err := s.tg.GetChatMember(ctx, chat.ID, identity.ID)
	if err != nil {
		s.modlog(chat.ID, r.From.ID, "join_request", "skipped_unavailable", "无法确认机器人权限，申请留给管理员")
		return
	}
	if !bot.IsManager() || !bot.Flags().CanInviteUsers {
		s.modlog(chat.ID, r.From.ID, "join_request", "skipped_no_bot_permission", "机器人没有「邀请用户」权限，申请留给管理员")
		return
	}
	decliner, ok := s.tg.(tg.JoinRequestAPI)
	if !ok {
		s.modlog(chat.ID, r.From.ID, "join_request", "skipped_unavailable", "当前客户端不能拒绝申请，申请留给管理员")
		return
	}

	nickname, bio := "未开启", "未开启"
	var nicknameHit, bioHit bool
	if scr.CheckNickname {
		name := trim(r.From.FirstName + " " + r.From.LastName)
		nickname, nicknameHit = s.screenProfile(ctx, st, chat, r.From.ID, "nickname", name)
	}
	if scr.CheckBio {
		text, _ := s.joinRequestBio(ctx, r)
		bio, bioHit = s.screenProfile(ctx, st, chat, r.From.ID, "bio", text)
	}
	// 同一条记录包含两项依据，交错到达的申请也能对应到各自的结果。
	detail := "昵称：" + nickname + "\n简介：" + bio
	outcome, summary := "kept_manual", "留待人工审批"
	if nicknameHit || bioHit {
		if err := decliner.DeclineChatJoinRequest(ctx, chat.ID, r.From.ID); err != nil {
			outcome, summary = "skipped_api", "拒绝申请失败，请人工确认"
		} else {
			outcome, summary = "declined", "已拒绝本次申请"
		}
	}
	s.modlog(chat.ID, r.From.ID, "join_request", outcome, summary+"\n"+detail)
	if outcome == "kept_manual" && st.AdminApproval {
		s.offerApproval(ctx, r)
	}
	if outcome == "declined" {
		s.notice(ctx, chat.ID, "approval", mention(r.From)+" 的入群申请已拒绝。")
	}
}

// joinRequestBio prefers the bio Telegram put in the request, then asks for the
// user's private chat. An empty answer is "not available", never "no violation".
func (s *Service) joinRequestBio(ctx context.Context, r *tg.ChatJoinRequest) (string, bool) {
	if b := trim(r.Bio); b != "" {
		return b, true
	}
	id := r.UserChatID
	if id == 0 {
		id = r.From.ID
	}
	return s.obtainBio(ctx, id)
}

func (s *Service) screenProfile(ctx context.Context, st model.Settings, chat model.Chat, userID int64, kind, text string) (string, bool) {
	if text == "" {
		return "资料缺失或 Telegram 未提供，无法判断", false
	}
	result := s.evaluateProfile(ctx, st, chat.ID, userID, kind, text, st.JoinRequestScreening.DirectOnly(kind))
	evidence := clip(strings.Join(strings.Fields(result.detail), " "), 220)
	switch result.action {
	case "kick", "mute", "ban":
		return "违规 · " + evidence, true
	case "allow":
		return "放行 · " + evidence, false
	case "delete", "not_applicable":
		return "不确定，资料不适用删除消息 · " + evidence, false
	default:
		return "不确定 · " + evidence, false
	}
}
