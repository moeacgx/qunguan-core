package core

import (
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"slices"
	"time"

	"qunguan/internal/deleted"
)

type memberReview struct {
	actor, chat, bot int64
	ids              []int64
	expires          time.Time
}

type DeletedMembers struct {
	deleted.Page
	Review string `json:"review,omitempty"`
}

func (s *Service) cleanupAccess(ctx context.Context, actor, chatID int64) (Access, error) {
	acc, err := s.Access(ctx, actor, chatID, "restrict")
	if err != nil {
		return Access{}, err
	}
	if !acc.Chat.IsGroup() || acc.ReadOnly || !controlAllowed(acc.Member, s.store.Settings(chatID).ControlAccess) || acc.Member.User.ID != actor || acc.Bot.User.ID != s.botIdentity().ID {
		return Access{}, denied("需具有本群管理和限制成员权限。")
	}
	if s.deletedReader == nil {
		return Access{}, bad("注销查询尚未配置，请联系平台所有者设置 Telegram 应用 ID 和 Hash。")
	}
	return acc, nil
}

func memberLookupError(err error) error {
	if errors.Is(err, deleted.ErrBusy) {
		return bad(deleted.ErrBusy.Error())
	}
	return bad("暂时无法核实注销状态，请稍后重新筛查。")
}

func (s *Service) ScanDeletedMembers(ctx context.Context, actor, chatID int64, offset int) (DeletedMembers, error) {
	if offset < 0 || offset > 2147483447 {
		return DeletedMembers{}, bad("分页位置无效。")
	}
	acc, err := s.cleanupAccess(ctx, actor, chatID)
	if err != nil {
		return DeletedMembers{}, err
	}
	bot := acc.Bot.User.ID
	token := s.botToken()
	page, err := s.deletedReader.Scan(ctx, token, bot, chatID, acc.Chat.Type, offset)
	if err != nil {
		return DeletedMembers{}, memberLookupError(err)
	}
	if s.botIdentity().ID != bot || token != s.botToken() {
		return DeletedMembers{}, bad("机器人已切换，请重新打开面板。")
	}
	result := DeletedMembers{Page: page}
	now := time.Now()
	s.reviewMu.Lock()
	defer s.reviewMu.Unlock()
	for key, old := range s.memberReviews {
		if !now.Before(old.expires) || old.actor == actor && old.chat == chatID {
			delete(s.memberReviews, key)
		}
	}
	if len(page.IDs) > 0 {
		result.Review = rand.Text()
		s.memberReviews[result.Review] = memberReview{actor: actor, chat: chatID, bot: bot, ids: slices.Clone(page.IDs), expires: now.Add(5 * time.Minute)}
	}
	return result, nil
}

// 复核凭据只对生成它的管理员、群、机器人及该页被标记的成员有效。
func (s *Service) memberReviewValid(key string, actor, chatID, target int64, consume bool) bool {
	s.reviewMu.Lock()
	defer s.reviewMu.Unlock()
	review, ok := s.memberReviews[key]
	if !ok || review.actor != actor || review.chat != chatID || review.bot != s.botIdentity().ID || !time.Now().Before(review.expires) || !slices.Contains(review.ids, target) {
		return false
	}
	if consume {
		delete(s.memberReviews, key)
	}
	return true
}

func (s *Service) RemoveDeletedMember(ctx context.Context, actor, chatID, target int64, review string) error {
	stale := bad("名单已过期或发生变化，请重新筛查。")
	if target <= 0 || target == actor || target == s.botIdentity().ID || !s.memberReviewValid(review, actor, chatID, target, false) {
		return stale
	}
	acc, err := s.cleanupAccess(ctx, actor, chatID)
	if err != nil {
		return err
	}
	token := s.botToken()
	confirmed, err := s.deletedReader.Confirm(ctx, token, acc.Bot.User.ID, target)
	if err != nil {
		return memberLookupError(err)
	}
	if !confirmed {
		return bad("无法再次确认账号已注销，已跳过。")
	}
	// 网络查询可能耗时，执行前锁定机器人身份并重新获取权限和群内状态。
	if !s.tokenMu.TryLock() {
		return bad("机器人正忙，请稍后再试。")
	}
	defer s.tokenMu.Unlock()
	if token != s.botToken() || s.botIdentity().ID != acc.Bot.User.ID {
		return stale
	}
	if _, err := s.cleanupAccess(ctx, actor, chatID); err != nil {
		return err
	}
	s.revivalMu.Lock()
	defer s.revivalMu.Unlock()
	member, err := s.tg.GetChatMember(ctx, chatID, target)
	if err != nil || member.User.ID != target || member.User.IsBot || member.Status != "member" {
		return bad("成员已离开、身份有变或暂时无法核实，已跳过。")
	}
	if !s.memberReviewValid(review, actor, chatID, target, true) {
		return stale
	}
	if err := s.removeCheckedMember(ctx, actor, chatID, target, true); err != nil {
		return err
	}
	_ = s.store.AddAudit(chatID, actor, "deleted_member_removed", fmt.Sprintf("确认注销并移出成员 %d", target))
	return nil
}
