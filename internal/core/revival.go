package core

import (
	"context"
	"crypto/rand"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/tg"
	"qunguan/internal/tglogin"
)

const revivalTries = 3
const revivalLife = time.Minute

type revivalGame struct {
	owner        int64
	verification string
	deadline     time.Time
	answer       []int
}

type RevivalInput struct {
	InitData string `json:"init_data"`
	Action   string `json:"action"`
	ID       string `json:"id"`
	Answer   []int  `json:"answer"`
}

type revivalChoice struct {
	ID        string `json:"id"`
	Title     string `json:"title"`
	Kind      string `json:"kind"`
	Remaining int    `json:"remaining"`
}

func (s *Service) revivalURL() string {
	if s.store.Policy().PauseRevival {
		return ""
	}
	u, err := url.Parse(s.publicBase)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return ""
	}
	return strings.TrimRight(s.publicBase, "/") + "/revive"
}

func revivalButton(address string) tg.InlineButton {
	return tg.InlineButton{Text: "🎮 打开复活小游戏", WebApp: &tg.WebAppInfo{URL: address}}
}

func (s *Service) recoveryChoices(user int64) []revivalChoice {
	list := []revivalChoice{}
	for _, v := range s.store.Recoveries(s.botIdentity().ID, user) {
		chat, ok := s.store.Chat(v.ChatID)
		if !ok || chat.Removed || v.RecoveryKind == "ban" && !v.RecoveryConfirmed || !s.store.Settings(v.ChatID).RevivalEnabled {
			continue
		}
		list = append(list, revivalChoice{v.ID, chat.Title, v.RecoveryKind, max(0, revivalTries-v.RecoveryTries)})
	}
	return list
}

func (s *Service) hasRevival(user int64) bool { return len(s.recoveryChoices(user)) > 0 }

func (s *Service) showRevival(ctx context.Context, user int64) {
	address := s.revivalURL()
	text := "只有进群验证失败造成的禁言或封禁可以复活。"
	var kb *tg.InlineKeyboard
	if address == "" {
		text = "小游戏暂未配置，请联系管理员。"
	} else if s.hasRevival(user) {
		text = "🎮 验证复活\n\n按顺序点亮 4 个水果。每次验证失败最多挑战 3 次。"
		kb = keyboard(row(revivalButton(address)))
	} else {
		text += "当前没有可复活的记录。"
	}
	_, _ = s.tg.SendMessage(ctx, user, text, kb)
}

// 仅在验证处罚已实际执行时发放资格，历史记录、叠加禁言、踢出和其他处罚均不补发。
func (s *Service) offerRecovery(ctx context.Context, v model.Verification, kind string, until int64, notice string) {
	defer func() { s.notice(ctx, v.ChatID, "result", notice) }()
	if !s.store.Settings(v.ChatID).RevivalEnabled || !v.PriorKnown || v.PriorRestricted || v.NewMemberMuted {
		return
	}
	bot := s.botIdentity()
	if bot.ID <= 0 || s.revivalURL() == "" {
		return
	}
	expires := time.Now().Add(24 * time.Hour).Unix()
	if until > 0 && until < expires {
		expires = until
	}
	if err := s.store.ChangeRecovery(v.ID, func(current *model.Verification) error {
		if current.RecoveryBlocked || current.RecoveryBot != 0 || (current.Status != "timeout" && current.Status != "failed") {
			return bad("复活资格已失效")
		}
		current.RecoveryBot = bot.ID
		current.RecoveryKind = kind
		current.RecoveryUntil = until
		current.RecoveryExpires = expires
		return nil
	}); err != nil {
		s.modlog(v.ChatID, v.UserID, "revive", "save_failed", "复活资格保存失败")
		return
	}
	if bot.Username != "" {
		notice += "\n<a href=\"https://t.me/" + esc(bot.Username) + "?start=revive\">🎮 私聊机器人申请复活</a>"
	}
}

// 调用方持有 revivalMu，先撤销资格，再执行新的限制。
func (s *Service) invalidateRecovery(chat, user int64) error {
	if err := s.store.BlockRecovery(chat, user); err != nil {
		return bad("无法保存限制来源，请稍后再试")
	}
	return nil
}

func (s *Service) observeRestriction(ev *tg.ChatMemberUpdated) {
	if ev.From.ID == s.botIdentity().ID {
		// 永久封禁没有独特的到期时间，必须观察到本机器人从验证锁转为封禁的事件。
		if ev.NewChatMember.Status == "kicked" {
			s.revivalMu.Lock()
			defer s.revivalMu.Unlock()
			for _, v := range s.store.Recoveries(ev.From.ID, ev.NewChatMember.User.ID) {
				if v.ChatID == ev.Chat.ID && v.RecoveryKind == "ban" && stillOurLock(v, ev.OldChatMember) && ev.NewChatMember.UntilDate == v.RecoveryUntil {
					_ = s.store.ChangeRecovery(v.ID, func(current *model.Verification) error { current.RecoveryConfirmed = true; return nil })
				}
			}
		}
		return
	}
	if ev.NewChatMember.Status != "restricted" && ev.NewChatMember.Status != "kicked" && ev.OldChatMember.Status != "restricted" && ev.OldChatMember.Status != "kicked" {
		return
	}
	s.revivalMu.Lock()
	defer s.revivalMu.Unlock()
	if err := s.invalidateRecovery(ev.Chat.ID, ev.NewChatMember.User.ID); err != nil {
		s.modlog(ev.Chat.ID, ev.NewChatMember.User.ID, "revive", "save_failed", err.Error())
	}
}

func (s *Service) checkRecovery(ctx context.Context, id string, user int64) (model.Verification, error) {
	v, ok := s.store.Verify(id)
	unavailable := denied("当前限制不符合复活条件，请联系管理员。")
	if !ok || v.UserID != user || v.RecoveryBot != s.botIdentity().ID || v.RecoveryBot <= 0 || v.RecoveryBlocked || !v.PriorKnown || v.PriorRestricted || v.NewMemberMuted || v.RecoveryExpires <= time.Now().Unix() || (v.Status != "failed" && v.Status != "timeout") {
		return v, unavailable
	}
	chat, found := s.store.Chat(v.ChatID)
	st := s.store.Settings(v.ChatID)
	if !found || chat.Removed || chat.Type != "supergroup" || !st.RevivalEnabled || st.GroupClosed {
		return v, unavailable
	}
	if _, night := s.store.NightLock(v.ChatID); night {
		return v, denied("请在夜间模式结束后再试。")
	}
	if _, pending := s.store.PendingVerify(v.ChatID, user); pending {
		return v, unavailable
	}
	bot, err := s.tg.GetChatMember(ctx, v.ChatID, v.RecoveryBot)
	if err != nil || bot.User.ID != v.RecoveryBot || !bot.IsManager() || !bot.Flags().CanRestrictMembers {
		return v, denied("暂时无法确认机器人的管理权限。")
	}
	member, err := s.tg.GetChatMember(ctx, v.ChatID, user)
	if err != nil || member.User.ID != user {
		return v, denied("暂时无法核对当前限制。")
	}
	switch v.RecoveryKind {
	case "ban":
		if !v.RecoveryConfirmed || v.FailPenalty == nil || v.FailPenalty.Action != model.PenaltyBan || member.Status != "kicked" || member.UntilDate != v.RecoveryUntil {
			return v, unavailable
		}
	case "mute":
		lock, exists := s.store.MuteLock(v.ChatID, user)
		if v.FailPenalty == nil || v.FailPenalty.Action != model.PenaltyMute || !exists || lock.PriorRestricted || lock.NewMember || lock.AppliedUntil != v.RecoveryUntil || !ownsMute(lock, member) {
			return v, unavailable
		}
	case "restrict":
		if v.FailPenalty != nil || v.FailAction != "restrict" || !stillOurLock(v, member) {
			return v, unavailable
		}
	default:
		return v, unavailable
	}
	return v, nil
}

func (s *Service) Revival(ctx context.Context, in RevivalInput) (any, error) {
	token := s.tokenManager.GetCurrentToken()
	uid, ok := tglogin.MiniAppUser(token, in.InitData, time.Now())
	if !ok || s.revivalURL() == "" {
		return nil, unauth("请从机器人私聊中重新打开小游戏。")
	}
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	if token != s.tokenManager.GetCurrentToken() {
		return nil, unauth("请重新打开小游戏。")
	}
	if in.Action == "list" {
		return map[string]any{"groups": s.recoveryChoices(uid)}, nil
	}
	s.revivalMu.Lock()
	defer s.revivalMu.Unlock()
	if s.store.Policy().PauseRevival {
		return nil, denied("平台已暂停小游戏复活。")
	}
	now := time.Now()
	for id, g := range s.games {
		if !now.Before(g.deadline) {
			delete(s.games, id)
		}
	}
	switch in.Action {
	case "start":
		record, found := s.store.Verify(in.ID)
		if !found || record.UserID != uid {
			return nil, denied("无效的复活记录。")
		}
		if record.RecoveryTries >= revivalTries {
			return nil, denied("挑战次数已用完，请联系管理员。")
		}
		if now.Unix()-record.RecoveryLast < 5 {
			return nil, bad("请稍等几秒后重试。")
		}
		v, err := s.checkRecovery(ctx, in.ID, uid)
		if err != nil {
			return nil, err
		}
		for _, g := range s.games {
			if g.verification == v.ID {
				return nil, bad("当前挑战进行中，请在本局结束后重试。")
			}
		}
		if err = s.store.ChangeRecovery(v.ID, func(r *model.Verification) error {
			r.RecoveryTries++
			r.RecoveryLast = now.Unix()
			return nil
		}); err != nil {
			return nil, bad("无法记录本次挑战")
		}
		if s.games == nil {
			s.games = make(map[string]*revivalGame)
		}
		id := rand.Text()
		board := shuffle(9)
		answer := shuffle(9)[:4]
		end := time.Now().Add(revivalLife)
		hint, tiles, err := fruitPuzzle(board, answer)
		if err != nil {
			return nil, bad("生成挑战失败")
		}
		s.games[id] = &revivalGame{owner: uid, verification: v.ID, deadline: end, answer: answer}
		return map[string]any{"id": id, "board": tiles, "hint": hint, "seconds": int(revivalLife.Seconds())}, nil
	case "finish":
		game := s.games[in.ID]
		if game == nil || game.owner != uid {
			return nil, bad("本局已结束，请重新挑战。")
		}
		delete(s.games, in.ID)
		if !slices.Equal(game.answer, in.Answer) {
			return nil, bad("顺序有误，请重新挑战。")
		}
		v, err := s.checkRecovery(ctx, game.verification, uid)
		if err != nil {
			return nil, err
		}
		st := s.store.Settings(v.ChatID)
		if s.store.Policy().PauseRevival || time.Now().Unix() >= v.RecoveryExpires || !st.RevivalEnabled || st.GroupClosed {
			return nil, denied("复活资格已过期。")
		}
		// 先持久化消费标记。接口超时或进程重启后不能重放旧答案。
		if err = s.store.ChangeRecovery(v.ID, func(current *model.Verification) error {
			if current.RecoveryBlocked || current.RecoveryKind != v.RecoveryKind {
				return denied("限制已经变化")
			}
			current.RecoveryBlocked = true
			return nil
		}); err != nil {
			return nil, bad("无法确认复活状态，请联系管理员。")
		}
		text := "已解除本次验证禁言。"
		switch v.RecoveryKind {
		case "ban":
			err = s.tg.UnbanChatMember(ctx, v.ChatID, uid)
			text = "已解除本次验证封禁，请重新申请入群。"
		case "mute":
			err = s.releaseMute(ctx, v.ChatID, uid, v.PriorPerms)
		case "restrict":
			_, err = s.restoreVerifyPerms(ctx, v)
		}
		if err != nil {
			s.modlog(v.ChatID, uid, "revive", "skipped_api", "解限结果待管理员核实")
			return nil, bad("解限结果待核实，请联系管理员。")
		}
		s.modlog(v.ChatID, uid, "revive", "recovered", fmt.Sprintf("验证 %s · %s", v.ID, v.RecoveryKind))
		s.notice(ctx, v.ChatID, "revival", "成员已通过复活挑战。"+text)
		return map[string]string{"result": text}, nil
	default:
		return nil, bad("无效的挑战操作")
	}
}
