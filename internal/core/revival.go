package core

import (
	"context"
	"crypto/rand"
	"fmt"
	"slices"
	"strings"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/store"
	"qunguan/internal/tg"
	"qunguan/internal/tglogin"
)

const (
	revivalLife    = time.Minute
	recoveryWindow = 24 * time.Hour
)

type RevivalInput struct {
	InitData string   `json:"init_data"`
	Action   string   `json:"action"`
	ID       string   `json:"id"`
	Protocol int      `json:"protocol"`
	Version  string   `json:"version"`
	Choice   string   `json:"choice"`
	Frame    int      `json:"frame"`
	Moves    [][2]int `json:"moves"`
}

func (s *Service) revivalURL() string {
	if s.store.Policy().PauseRevival {
		return ""
	}
	return s.miniURL("/revive")
}

func revivalButton(address string) tg.InlineButton {
	return tg.InlineButton{Text: "🎮 打开复活小游戏", WebApp: &tg.WebAppInfo{URL: address}}
}

// 新成员禁言属于本群入群流程本身，不视为会阻止复活的外部/管理员原有限制。
func hasExternalPriorRestriction(v model.Verification) bool {
	return v.PriorRestricted && !v.NewMemberMuted
}

func newMemberMuteRemainingNotice(prefix string, priorUntil int64) string {
	if priorUntil == 0 {
		return prefix + "，新成员禁言仍然有效，需由群管理员手动解除。"
	}
	return prefix + "，新成员禁言将在剩余时间结束后自动解除。"
}

// 仅在验证处罚已实际执行时发放资格，历史记录、叠加禁言、踢出和其他处罚均不补发。
func (s *Service) offerRecovery(ctx context.Context, v model.Verification, kind string, until int64, notice string) (sent bool) {
	qualified := false
	// 验证失败结果和复活入口只发私聊；失败成员已被移出群，群内通知无意义且会打扰其他成员。
	defer func() { sent = s.sendVerifyResultPrivate(ctx, v, notice, qualified) }()
	if !s.store.Settings(v.ChatID).RevivalEnabled || !v.PriorKnown || hasExternalPriorRestriction(v) {
		return
	}
	// 兼容旧版本在升级前创建的待验证记录：若新成员禁言或验证禁言锁记录了管理员原有限制，仍不发放复活资格。
	if v.NewMemberMuted {
		if lock, ok := s.store.MuteLock(v.ChatID, v.UserID); ok && lock.PriorRestricted && (lock.NewMember || lock.VerificationID == v.ID) {
			return
		}
	}
	if kind == "ban" {
		if v.VerifyBot <= 0 || v.FailPenalty == nil || v.FailPenalty.Action != model.PenaltyBan || until != 0 {
			return
		}
	} else if kind != "mute" && kind != "restrict" {
		return
	}
	if kind == "restrict" && until <= 0 && !v.AppliedPermanent {
		return
	}
	if kind == "mute" && until <= 0 && (v.FailPenalty == nil || v.FailPenalty.Action != model.PenaltyMute || v.FailPenalty.MuteMinutes != 0) {
		return
	}
	bot := s.botIdentity()
	if bot.ID <= 0 || v.VerifyBot != 0 && bot.ID != v.VerifyBot || s.revivalURL() == "" {
		return
	}
	expires := time.Now().Add(recoveryWindow).Unix()
	if until > 0 && until < expires {
		expires = until
	}
	if err := s.store.ChangeCurrentVerification(v, func(current *model.Verification) error {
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
	qualified = true
	return
}

func (s *Service) sendVerifyResultPrivate(ctx context.Context, v model.Verification, notice string, recovery bool) bool {
	if v.UserID <= 0 {
		return false
	}
	title := ""
	if chat, ok := s.store.Chat(v.ChatID); ok && trim(chat.Title) != "" {
		title = "「" + esc(chat.Title) + "」"
	}
	text := "👥 " + title + esc(strings.TrimSpace(notice))
	if v.Type != "" && (v.Status == "timeout" || v.Status == "failed") {
		text += "\n验证原因：" + esc(verifyFailReason(v, v.Status))
	}
	var kb *tg.InlineKeyboard
	if recovery {
		if address := s.revivalURL(); address != "" {
			text += "\n私聊发送 /revive 查看受限群聊。\n🎮 限制生效后 24 小时内最多挑战 3 次，限制到期后资格结束。"
			kb = keyboard(row(revivalButton(address)))
		}
	}
	if _, err := s.tg.SendMessage(ctx, v.UserID, text, kb); err != nil {
		s.modlog(v.ChatID, v.UserID, "verify", "notify_failed", "私聊发送验证结果失败")
		if v.ID != "" {
			if storeErr := s.store.SetPrivateNotice(v.ID, text); storeErr != nil {
				s.modlog(v.ChatID, v.UserID, "verify", "notify_save_failed", "私聊补发通知保存失败")
			}
		}
		return false
	}
	return true
}

func (s *Service) flushPrivateVerifyNotices(ctx context.Context, userID int64) {
	sent := 0
	for _, v := range s.store.PrivateNotices(userID) {
		if sent >= 5 {
			return
		}
		if v.PrivateNotice == "" {
			continue
		}
		if _, err := s.tg.SendMessage(ctx, userID, v.PrivateNotice, nil); err != nil {
			return
		}
		if err := s.store.ClearPrivateNotice(v.ID); err != nil {
			return
		}
		sent++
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
		if ev.Chat.Type == "supergroup" && ev.NewChatMember.Status == "kicked" && ev.NewChatMember.UntilDate == 0 {
			s.confirmVerificationBan(ev)
		}
		return
	}
	if ev.NewChatMember.Status != "restricted" && ev.NewChatMember.Status != "kicked" && ev.OldChatMember.Status != "restricted" && ev.OldChatMember.Status != "kicked" {
		return
	}
	s.revivalMu.Lock()
	defer s.revivalMu.Unlock()
	if challenge, pending := s.store.PendingVerify(ev.Chat.ID, ev.NewChatMember.User.ID); pending {
		if err := s.store.ReviewVerification(challenge); err == nil {
			s.modlog(challenge.ChatID, challenge.UserID, "verify", "manual_review", "管理员或其他来源改变了验证期间的成员限制")
		} else if err != store.ErrVerificationChanged {
			s.modlog(challenge.ChatID, challenge.UserID, "verify", "save_failed", "保存转人工状态和验证提醒清理任务失败")
		}
	}
	if err := s.invalidateRecovery(ev.Chat.ID, ev.NewChatMember.User.ID); err != nil {
		s.modlog(ev.Chat.ID, ev.NewChatMember.User.ID, "revive", "save_failed", err.Error())
	}
}

// 永久封禁没有唯一截止时间。只认本机器人将本轮验证锁直接改为封禁的成员事件。
func (s *Service) confirmVerificationBan(ev *tg.ChatMemberUpdated) {
	user := ev.NewChatMember.User.ID
	if user <= 0 || ev.OldChatMember.User.ID != user || ev.Date <= 0 {
		return
	}
	s.revivalMu.Lock()
	defer s.revivalMu.Unlock()
	v, ok := s.recoveryRecords(user)[ev.Chat.ID]
	if ok {
		if v.RecoveryKind != "ban" || v.RecoveryBanAt != 0 || v.VerifyBot != ev.From.ID || !stillOurLock(v, ev.OldChatMember) {
			return
		}
	} else {
		v, ok = s.store.LatestVerifyPenalty(ev.From.ID, ev.Chat.ID, user)
		if !ok || v.RecoveryBanAt != 0 || v.VerifyBot != ev.From.ID ||
			v.FailPenalty == nil || v.FailPenalty.Action != model.PenaltyBan || !stillOurLock(v, ev.OldChatMember) {
			return
		}
	}
	if err := s.store.ChangeCurrentVerification(v, func(current *model.Verification) error {
		if current.RecoveryBanAt != 0 {
			return store.ErrVerificationChanged
		}
		current.RecoveryBanAt = ev.Date
		if current.RecoveryKind != "" && !recoverySource(*current) {
			return store.ErrVerificationChanged
		}
		return nil
	}); err != nil {
		s.modlog(ev.Chat.ID, user, "revive", "save_failed", "无法确认本次验证封禁来源")
	}
}

func recoverySource(v model.Verification) bool {
	if v.RecoveryBot <= 0 || v.VerifyBot != 0 && v.RecoveryBot != v.VerifyBot || v.RecoveryTries < 0 || v.RecoveryTries > model.MaxRevivalTries {
		return false
	}
	if v.RecoveryBlocked || !v.PriorKnown || hasExternalPriorRestriction(v) || v.AppliedUntil <= 0 && !v.AppliedPermanent || v.RecoveryExpires <= time.Now().Unix() || (v.Status != "failed" && v.Status != "timeout") {
		return false
	}
	switch v.RecoveryKind {
	case "ban":
		// Telegram 的事件时间取自请求完成前，给网络往返和时钟偏差留出一分钟。
		issued := time.Unix(v.RecoveryExpires, 0).Add(-recoveryWindow)
		return v.VerifyBot == v.RecoveryBot && v.RecoveryUntil == 0 && v.RecoveryBanAt > 0 &&
			v.RecoveryBanAt >= issued.Add(-time.Minute).Unix() && v.RecoveryBanAt <= issued.Add(time.Minute).Unix() &&
			v.FailPenalty != nil && v.FailPenalty.Action == model.PenaltyBan
	case "mute":
		return (v.RecoveryUntil >= v.RecoveryExpires || v.RecoveryUntil == 0 && v.FailPenalty != nil && v.FailPenalty.Action == model.PenaltyMute && v.FailPenalty.MuteMinutes == 0) && v.FailPenalty != nil && v.FailPenalty.Action == model.PenaltyMute
	case "restrict":
		return v.RecoveryUntil == v.AppliedUntil && v.FailPenalty == nil && v.FailAction == "restrict" && (v.AppliedUntil > 0 || v.AppliedPermanent)
	}
	return false
}

func (s *Service) recoveryMute(v model.Verification) (model.MuteLock, bool) {
	lock, ok := s.store.MuteLock(v.ChatID, v.UserID)
	return lock, ok && lock.VerificationID == v.ID && !lock.PriorRestricted && !lock.NewMember && lock.AppliedUntil == v.RecoveryUntil
}

func (s *Service) matchesRecovery(v model.Verification, member tg.ChatMember) bool {
	if member.User.ID != v.UserID {
		return false
	}
	switch v.RecoveryKind {
	case "ban":
		return v.RecoveryBanAt > 0 && member.Status == "kicked" && member.UntilDate == 0
	case "mute":
		lock, ok := s.recoveryMute(v)
		return ok && ownsMute(lock, member)
	case "restrict":
		return stillOurLock(v, member)
	}
	return false
}

func (s *Service) checkRecovery(ctx context.Context, id string, user int64) (model.Verification, error) {
	v, ok := s.store.Verify(id)
	unavailable := denied("当前限制不符合复活条件，请联系管理员。")
	if !ok || v.UserID != user || v.RecoveryBot != s.botIdentity().ID || v.RecoveryBot <= 0 || !recoverySource(v) {
		return v, unavailable
	}
	if s.recoveryRecords(user)[v.ChatID].ID != id {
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
	if !s.matchesRecovery(v, member) {
		return v, unavailable
	}
	return v, nil
}

func (s *Service) verifyURL() string { return s.miniURL("/verify-game") }

func (s *Service) expireGames(now time.Time) {
	for id, game := range s.games {
		if !now.Before(game.deadline) {
			delete(s.games, id)
		}
	}
}

func (s *Service) verifyArcade(ctx context.Context, user int64, in RevivalInput) (any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.revivalMu.Lock()
	defer s.revivalMu.Unlock()
	now := time.Now()
	s.expireGames(now)
	if in.Protocol != arcadeProtocol {
		return nil, bad("请从私聊重新打开验证小程序。")
	}
	switch in.Action {
	case "verify-start":
		v, err := s.activeVerify(user, in.ID)
		if err != nil {
			return nil, err
		}
		if v.Type != "arcade" || v.PrivateMessageID <= 0 {
			return nil, bad("请从本次私聊验证按钮进入。")
		}
		seconds := int(time.Until(v.ExpiresAt).Seconds())
		if seconds < 1 {
			return nil, bad("验证已超时。")
		}
		// 重新打开小程序时替换旧局，截止时间仍为入群时确定的时间。
		for id, game := range s.games {
			if game.joinVerification && game.verification == v.ID {
				if now.Sub(game.started) < 2*time.Second {
					return nil, bad("游戏正在启动，请稍后重试。")
				}
				delete(s.games, id)
			}
		}
		pool := revivalPool(s.store.Settings(v.ChatID))
		kind := drawGame(pool, v.VerifyGames)
		if _, ok := arcadeGame(kind); !ok {
			return nil, bad("游戏设置无效，请联系管理员。")
		}
		before := v
		if len(v.VerifyGames) >= len(pool) {
			v.VerifyGames = nil
		}
		v.VerifyGames = append(slices.Clone(v.VerifyGames), kind)
		if err := s.store.ChangeCurrentVerification(before, func(current *model.Verification) error { current.VerifyGames = slices.Clone(v.VerifyGames); return nil }); err != nil {
			return nil, bad("无法保存验证进度，请重试。")
		}
		game, err := newArcadeRound(kind)
		if err != nil {
			return nil, err
		}
		game.joinVerification = true
		game.owner = user
		game.verification = v.ID
		game.started = time.Now()
		game.deadline = v.ExpiresAt
		if s.games == nil {
			s.games = make(map[string]*revivalGame)
		}
		gameID := rand.Text()
		s.games[gameID] = game
		payload := game.challengePayload(game.steps[:game.revealed])
		payload["id"] = gameID
		payload["kind"] = kind
		payload["seconds"] = seconds
		return payload, nil
	case "verify-abandon", "verify-checkpoint", "verify-finish":
		game := s.games[in.ID]
		if game == nil || !game.joinVerification || game.owner != user {
			return nil, bad("本局已结束，请重新打开私聊验证。")
		}
		if in.Version != game.version && in.Action != "verify-abandon" {
			delete(s.games, in.ID)
			return nil, bad("验证版本已更新，请重新打开验证。")
		}
		if in.Action == "verify-abandon" {
			delete(s.games, in.ID)
			return map[string]bool{"ended": true}, nil
		}
		v, err := s.activeVerify(user, game.verification)
		if err != nil || v.Type != "arcade" || v.PrivateMessageID <= 0 {
			delete(s.games, in.ID)
			return nil, bad("验证已结束，请返回群组。")
		}
		checkpoint := in.Action == "verify-checkpoint"
		if checkpoint && game.lastCheckpointFrame == in.Frame && len(game.lastCheckpointSteps) > 0 {
			return game.challengePayload(game.lastCheckpointSteps), nil
		}
		if !game.advance(now, in.Frame, in.Moves, checkpoint) {
			delete(s.games, in.ID)
			return nil, bad("本局操作或时间校验未通过，请重新打开验证。")
		}
		if checkpoint {
			steps, ok := game.nextSteps()
			if !ok {
				delete(s.games, in.ID)
				return nil, bad("游戏进度已结束，请重新打开验证。")
			}
			game.lastCheckpointFrame = in.Frame
			game.lastCheckpointSteps = steps
			return game.challengePayload(steps), nil
		}
		delete(s.games, in.ID)
		if err := s.passVerifyLocked(ctx, v); err != nil {
			return nil, err
		}
		return map[string]string{"result": "验证通过，请返回群组。"}, nil
	default:
		return nil, bad("无效的验证操作。")
	}
}

func (s *Service) Revival(ctx context.Context, in RevivalInput) (any, error) {
	token := s.tokenManager.GetCurrentToken()
	uid, ok := tglogin.MiniAppUser(token, in.InitData, time.Now())
	isJoin := strings.HasPrefix(in.Action, "verify-")
	if !ok || isJoin && s.verifyURL() == "" || !isJoin && s.miniURL("/revive") == "" {
		return nil, unauth("请从机器人私聊中重新打开小游戏。")
	}
	if in.Action == "list" {
		list := s.ChatDirectory(ctx, uid)
		if token != s.tokenManager.GetCurrentToken() {
			return nil, unauth("请重新打开小游戏。")
		}
		return map[string]any{"groups": list.Restricted, "incomplete": list.Incomplete}, nil
	}
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	if token != s.tokenManager.GetCurrentToken() {
		return nil, unauth("请重新打开小游戏。")
	}
	if isJoin {
		return s.verifyArcade(ctx, uid, in)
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
		if in.Protocol != arcadeProtocol {
			return nil, bad("请重新打开复活小程序。")
		}
		record, found := s.store.Verify(in.ID)
		if !found || record.UserID != uid {
			return nil, denied("无效的复活记录。")
		}
		if record.RecoveryTries < 0 || record.RecoveryTries >= model.MaxRevivalTries {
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
			if !g.joinVerification && g.verification == v.ID {
				return nil, bad("当前挑战进行中，请在本局结束后重试。")
			}
		}
		kind := drawRevivalGame(s.store.Settings(v.ChatID), v, in.Choice)
		if !slices.Contains(arcadeKinds(), kind) {
			return nil, bad("请重新读取本群的游戏列表。")
		}
		if err = s.store.ChangeVerification(v.ID, func(r *model.Verification) error {
			if !recoverySource(*r) || r.RecoveryTries != v.RecoveryTries {
				return denied("复活资格已失效。")
			}
			r.RecoveryGames[r.RecoveryTries] = kind
			r.RecoveryTries++
			r.RecoveryLast = time.Now().Unix()
			return nil
		}); err != nil {
			return nil, bad("无法记录本次挑战")
		}
		if s.games == nil {
			s.games = make(map[string]*revivalGame)
		}
		id := rand.Text()
		started := time.Now()
		game, err := newArcadeRound(kind)
		if err != nil {
			return nil, err
		}
		game.owner = uid
		game.verification = v.ID
		game.started = started
		game.deadline = started.Add(revivalLife)
		s.games[id] = game
		payload := game.challengePayload(game.steps[:game.revealed])
		payload["id"] = id
		payload["kind"] = kind
		payload["seconds"] = int(revivalLife.Seconds())
		payload["remaining"] = model.MaxRevivalTries - v.RecoveryTries - 1
		return payload, nil
	case "checkpoint", "finish", "abandon":
		game := s.games[in.ID]
		if game == nil || game.joinVerification || game.owner != uid {
			return nil, bad("本局已结束，请重新挑战。")
		}
		if in.Version != game.version && in.Action != "abandon" {
			delete(s.games, in.ID)
			return nil, bad("游戏版本已更新，请重新挑战。")
		}
		if in.Action == "abandon" {
			delete(s.games, in.ID)
			return map[string]bool{"ended": true}, nil
		}
		record, exists := s.store.Verify(game.verification)
		if !exists || record.UserID != uid || !recoverySource(record) {
			delete(s.games, in.ID)
			return nil, denied("本次限制已变化，请返回受限群聊重新查看。")
		}
		checkpoint := in.Action == "checkpoint"
		if checkpoint && game.lastCheckpointFrame == in.Frame && len(game.lastCheckpointSteps) > 0 {
			return game.challengePayload(game.lastCheckpointSteps), nil
		}
		if !game.advance(now, in.Frame, in.Moves, checkpoint) {
			delete(s.games, in.ID)
			return nil, bad("本局操作或时间校验未通过，请重新挑战。")
		}
		if checkpoint {
			steps, ok := game.nextSteps()
			if !ok {
				delete(s.games, in.ID)
				return nil, bad("游戏进度已结束，请重新挑战。")
			}
			game.lastCheckpointFrame = in.Frame
			game.lastCheckpointSteps = steps
			return game.challengePayload(steps), nil
		}
		delete(s.games, in.ID)
		v, err := s.checkRecovery(ctx, game.verification, uid)
		if err != nil {
			return nil, err
		}
		st := s.store.Settings(v.ChatID)
		if s.store.Policy().PauseRevival || time.Now().Unix() >= v.RecoveryExpires || !st.RevivalEnabled || st.GroupClosed {
			return nil, denied("复活资格已过期。")
		}
		// 先持久化消费标记。接口超时或进程重启后不能重放旧答案。
		if err = s.store.ChangeVerification(v.ID, func(current *model.Verification) error {
			if !recoverySource(*current) || current.RecoveryKind != v.RecoveryKind || current.RecoveryTries != v.RecoveryTries {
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
			text = "已解除本次验证封禁，请通过原群链接重新加入。"
		case "mute":
			if v.NewMemberMuted && (v.PriorUntil == 0 || v.PriorUntil > time.Now().Unix()) {
				err = s.restoreNewMemberMute(ctx, v, st.MemberPerms)
				if err == nil {
					text = newMemberMuteRemainingNotice("已解除本次验证禁言", v.PriorUntil)
				}
			} else {
				err = s.releaseMute(ctx, v.ChatID, uid, st.MemberPerms, v.ID)
			}
		case "restrict":
			var speak bool
			speak, err = s.restoreVerifyPermsWithOptions(ctx, v, true)
			if !speak && err == nil {
				if v.NewMemberMuted {
					text = newMemberMuteRemainingNotice("已解除本次验证限制", v.PriorUntil)
				} else {
					return nil, denied("当前仍有其他限制，请联系管理员。")
				}
			}
		}
		if err != nil {
			s.modlog(v.ChatID, uid, "revive", "skipped_api", "解限结果待管理员核实")
			return nil, bad("解限结果待核实，请联系管理员。")
		}
		s.modlog(v.ChatID, uid, "revive", "recovered", fmt.Sprintf("验证 %s · %s", v.ID, v.RecoveryKind))
		s.sendRevivalResult(ctx, v, text)
		return map[string]string{"result": text}, nil
	default:
		return nil, bad("无效的挑战操作")
	}
}

// 解除验证封禁的成员已经不在群里，结果必须私聊发送；仍在群里的禁言按原逻辑群里提示。
func (s *Service) sendRevivalResult(ctx context.Context, v model.Verification, text string) {
	if v.RecoveryKind == "ban" {
		message := "🎮 已通过复活挑战。" + text
		if chat, ok := s.store.Chat(v.ChatID); ok && trim(chat.Title) != "" {
			message += "\n群组：「" + esc(chat.Title) + "」"
		}
		if _, err := s.tg.SendMessage(ctx, v.UserID, message, nil); err != nil {
			s.modlog(v.ChatID, v.UserID, "revive", "notify_failed", "私聊发送复活结果失败")
			if storeErr := s.store.SetPrivateNotice(v.ID, message); storeErr != nil {
				s.modlog(v.ChatID, v.UserID, "revive", "notify_save_failed", "复活结果补发通知保存失败")
			}
			return
		}
		_ = s.store.ClearPrivateNotice(v.ID)
		return
	}
	_ = s.store.ClearPrivateNotice(v.ID)
	s.notice(ctx, v.ChatID, "revival", "🎮 "+mention(s.verificationUser(v.UserID))+" 已通过复活挑战。"+text)
}
