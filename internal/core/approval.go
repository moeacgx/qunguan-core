package core

import (
	"context"
	"time"

	"qunguan/internal/tg"
)

// 审批授权仅在当前实例短期有效。重启后回退到正常答题。
type approval struct {
	chat, user, requested int64
	message               int
	expires               time.Time
	approved              bool
}

func (s *Service) invalidateApproval(chat, user int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, a := range s.approvals {
		if a.chat == chat && a.user == user || !time.Now().Before(a.expires) {
			delete(s.approvals, id)
		}
	}
}

func (s *Service) offerApproval(ctx context.Context, r *tg.ChatJoinRequest) {
	if r.Date <= 0 || time.Since(time.Unix(r.Date, 0)) > joinRequestSeenTTL {
		return
	}
	id := newID()
	kb := keyboard(row(btn("✅ 允许进群，跳过本次答题", "vf:"+id+":admit")))
	msg, err := s.tg.SendMessage(ctx, r.Chat.ID, mention(r.From)+" 申请加入群组。", kb)
	if err != nil || msg.MessageID <= 0 {
		return
	}
	expires := time.Unix(r.Date, 0).Add(joinRequestSeenTTL)
	s.mu.Lock()
	if s.approvals == nil {
		s.approvals = make(map[string]approval)
	}
	s.approvals[id] = approval{chat: r.Chat.ID, user: r.From.ID, requested: r.Date, message: msg.MessageID, expires: expires}
	s.mu.Unlock()
	s.scheduleCleanup(r.Chat.ID, msg.MessageID, max(1, int(time.Until(expires).Seconds())))
}

func (s *Service) consumeApproval(chat, user, joined int64) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, a := range s.approvals {
		if a.user == user && a.chat == chat {
			delete(s.approvals, id)
			return a.approved && joined >= a.requested && time.Now().Before(a.expires)
		}
	}
	return false
}

func (s *Service) confirmApprover(ctx context.Context, q *tg.CallbackQuery, chat, user int64, mid int, invite bool) error {
	if q.Message == nil || q.Message.Chat.ID != chat || mid <= 0 || q.Message.MessageID != mid || q.Message.Date <= 0 || q.From.ID <= 0 || q.From.IsBot || q.From.ID == user || !s.store.Settings(chat).AdminApproval {
		return denied("审批已失效或无权操作")
	}
	for _, actor := range []int64{q.From.ID, s.botIdentity().ID} {
		m, err := s.tg.GetChatMember(ctx, chat, actor)
		if err != nil || m.User.ID != actor || !m.IsManager() || invite && !m.Flags().CanInviteUsers || !invite && !m.Flags().CanRestrictMembers {
			return denied("请核对管理员和机器人的审批权限")
		}
	}
	return nil
}

func (s *Service) approveRequest(ctx context.Context, q *tg.CallbackQuery, id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	a, ok := s.approvals[id]
	if !ok || a.approved || !time.Now().Before(a.expires) {
		return bad("该申请已处理或过期")
	}
	if err := s.confirmApprover(ctx, q, a.chat, a.user, a.message, true); err != nil {
		return err
	}
	api, ok := s.tg.(interface {
		ApproveChatJoinRequest(context.Context, int64, int64) error
	})
	if !ok {
		return bad("当前客户端无法批准申请")
	}
	member, err := s.tg.GetChatMember(ctx, a.chat, a.user)
	if err != nil || member.User.ID != a.user || member.Status != "left" {
		return denied("申请人已进群、受限或状态无法确认，请核对群申请列表。")
	}
	if !time.Now().Before(a.expires) || !s.store.Settings(a.chat).AdminApproval {
		return bad("申请已失效")
	}
	delete(s.approvals, id)
	if err := api.ApproveChatJoinRequest(ctx, a.chat, a.user); err != nil {
		return bad("未确认批准成功，请在群申请列表核对")
	}
	a.approved = true
	a.expires = time.Now().Add(2 * time.Minute)
	s.approvals[id] = a
	s.scheduleCleanup(a.chat, a.message, 0)
	s.modlog(a.chat, a.user, "join_request", "approved", "管理员放行 · "+itoa(q.From.ID))
	s.notice(ctx, a.chat, "approval", "已允许进群，本次免答题。")
	return nil
}

// 调用方已持有验证锁。放行和答题、超时处理共用同一条待处理记录。
func (s *Service) approveVerification(ctx context.Context, q *tg.CallbackQuery, id string) error {
	v, ok := s.store.Verify(id)
	if !ok || v.Status != "pending" {
		return bad("验证已结束")
	}
	if err := s.confirmApprover(ctx, q, v.ChatID, v.UserID, v.MessageID, false); err != nil {
		return err
	}
	member, err := s.tg.GetChatMember(ctx, v.ChatID, v.UserID)
	if err != nil || member.User.ID != v.UserID || !stillOurLock(v, member) {
		return bad("成员限制已变化，请管理员核对")
	}
	if _, err = s.activeVerify(v.UserID, id); err != nil {
		return err
	}
	if !s.store.Settings(v.ChatID).AdminApproval {
		return bad("管理员审批已关闭")
	}
	if err = s.passVerify(ctx, v); err != nil {
		return err
	}
	s.modlog(v.ChatID, v.UserID, "verify", "approved", "管理员放行 · "+itoa(q.From.ID))
	return nil
}
