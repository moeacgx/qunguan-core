package core

import (
	"context"
	"fmt"
	"time"

	"qunguan/internal/jev"
	"qunguan/internal/model"
	"qunguan/internal/ruleengine"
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

// onJoinRequest screens one chat_join_request. It is off unless the group turned
// join_request_screening on. The only thing it can do is decline this one request,
// and only on explicit evidence (a direct rule with a punishing action, or a live
// JEV verdict of mute/kick). No evidence, a missing permission, a missing bio or
// any lookup or JEV failure leaves the request for a human admin. It never
// approves, never bans, never restricts.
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
	if !scr.Enabled || (!scr.CheckNickname && !scr.CheckBio) {
		return
	}
	if !s.onceJoinRequest(chat.ID, r.From.ID, r.Date) {
		return
	}
	s.store.PutUser(r.From.Model())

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

	var evidence string
	if scr.CheckNickname {
		name := trim(r.From.FirstName + " " + r.From.LastName)
		if name == "" {
			s.modlog(chat.ID, r.From.ID, "nickname", "skipped_missing", "申请人没有可判断的昵称")
		} else if why, hit := s.screenProfile(ctx, st, chat, r.From.ID, "nickname", name); hit {
			evidence = why
		}
	}
	if evidence == "" && scr.CheckBio {
		if bio, ok := s.joinRequestBio(ctx, r); !ok {
			s.modlog(chat.ID, r.From.ID, "bio", "skipped_missing", "简介不可得，不据此拒绝")
		} else if why, hit := s.screenProfile(ctx, st, chat, r.From.ID, "bio", bio); hit {
			evidence = why
		}
	}
	if evidence == "" {
		s.modlog(chat.ID, r.From.ID, "join_request", "kept_manual", "没有明确违规证据，保留人工审批")
		return
	}
	if err := decliner.DeclineChatJoinRequest(ctx, chat.ID, r.From.ID); err != nil {
		s.modlog(chat.ID, r.From.ID, "join_request", "skipped_api", "拒绝申请失败，申请仍留给管理员")
		return
	}
	s.modlog(chat.ID, r.From.ID, "join_request", "declined", evidence)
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

// screenProfile reports whether text is an explicit violation and why. A direct
// rule counts only when its action punishes (mute/kick); a delete rule has nothing
// to delete here and falls through to the model, like profile checks at join time.
func (s *Service) screenProfile(ctx context.Context, st model.Settings, chat model.Chat, userID int64, kind, text string) (string, bool) {
	res := ruleengine.New(st.ModerationRules).Match(text, kind)
	if m := res.Matched; m != nil {
		detail := fmt.Sprintf("rule_id=%s source=direct kind=%s", res.RuleID, kind)
		if m.Action == "mute" || m.Action == "kick" {
			return detail, true
		}
		s.modlog(chat.ID, userID, kind, "skipped_not_applicable", detail)
	}
	out, err := s.judge().Judge(ctx, jev.Request{
		Kind: kind, Text: text, ChatID: chat.ID, UserID: userID, Policy: jev.Policy{Keywords: st.Keywords},
	})
	if err != nil {
		s.modlog(chat.ID, userID, kind, "skipped_unavailable", err.Error())
		return "", false
	}
	detail := judgmentDetail(out)
	switch out.Action {
	case "mute", "kick":
		return detail + " source=semantic_review kind=" + kind, true
	case "allow", "none", "no_action":
		s.modlog(chat.ID, userID, kind, "allowed", detail)
	default:
		s.modlog(chat.ID, userID, kind, "skipped_not_applicable", "资料判断没有给出可拒绝申请的结论。"+detail)
	}
	return "", false
}
