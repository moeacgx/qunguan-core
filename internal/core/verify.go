package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"time"

	"qunguan/internal/captcha"
	"qunguan/internal/model"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

type challenge struct {
	prompt  string
	answer  string
	options []string
}

// 确认私聊入口和题目可用后再限制成员，发送群提示失败时按原权限回滚。
func (s *Service) startVerify(ctx context.Context, chat model.Chat, user tg.User, st model.Settings) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !chat.IsGroup() {
		return false
	}
	if _, ok := s.store.PendingVerify(chat.ID, user.ID); ok {
		return true
	}
	if st.VerifyTimeoutSec < 1 {
		st.VerifyTimeoutSec = 60
	}
	identity := s.botIdentity()
	username := s.botUsername()
	if username == "" {
		s.modlog(chat.ID, user.ID, "verify", "skipped_missing", "缺少机器人私聊入口")
		return false
	}
	bot, err := s.tg.GetChatMember(ctx, chat.ID, identity.ID)
	if err != nil || !bot.Flags().CanRestrictMembers {
		s.modlog(chat.ID, user.ID, "verify", "skipped_no_bot_permission", "不能限制成员，因此不启动验证")
		return false
	}
	id := newID()
	ch, err := s.buildChallenge(st)
	if err != nil {
		s.modlog(chat.ID, user.ID, "verify", "skipped_missing", err.Error())
		return false
	}
	s.revivalMu.Lock()
	defer s.revivalMu.Unlock()
	if err := s.invalidateRecovery(chat.ID, user.ID); err != nil {
		return false
	}
	snap, err := s.capturePrior(ctx, chat.ID, user.ID)
	if err != nil {
		s.modlog(chat.ID, user.ID, "verify", "skipped_missing", err.Error())
		return false
	}
	// Choose a distinctive deadline below Telegram's 366-day cutoff.
	offset, _ := strconv.ParseInt(id[:6], 16, 64)
	until := time.Now().Add(359*24*time.Hour).Unix() + offset%86400
	if err := s.tg.RestrictChatMember(ctx, chat.ID, user.ID, model.ClosedPermissions(), until); err != nil {
		// A transport error can occur after Telegram has already applied the write.
		s.rollbackVerify(ctx, chat.ID, user.ID, snap, until)
		s.modlog(chat.ID, user.ID, "verify", "skipped_api", "不能确认限制成功，已尝试回滚："+err.Error())
		return true
	}
	text := mention(user) + fmt.Sprintf(" 请在 %d 秒内私聊机器人完成入群验证。", st.VerifyTimeoutSec)
	kb := keyboard(row(tg.InlineButton{Text: "去私聊验证", URL: "https://t.me/" + username + "?start=" + verifyStartPrefix + id}))
	if st.RevivalEnabled && s.revivalURL() != "" && !snap.restricted {
		text += "\n验证失败后可私聊发送 /revive 查看复活资格。"
	}
	if st.AdminApproval {
		kb.InlineKeyboard = append(kb.InlineKeyboard, row(btn("✅ 管理员直接放行", "vf:"+id+":approve")))
	}
	msg, err := s.tg.SendMessage(ctx, chat.ID, text, kb)
	if err != nil || msg.MessageID <= 0 {
		s.rollbackVerify(ctx, chat.ID, user.ID, snap, until)
		s.modlog(chat.ID, user.ID, "verify", "skipped_api", "验证消息发送失败，已尝试按原权限回滚")
		return true
	}
	fail := st.VerifyFailAction
	if fail != "restrict" {
		fail = "kick"
	}
	v := model.Verification{
		ID: id, ChatID: chat.ID, UserID: user.ID, Type: st.VerifyType,
		Answer: ch.answer, Prompt: ch.prompt, MaxAttempts: 3,
		VerifyOptions: ch.options, PrivateOnly: true, VerifyBot: identity.ID,
		ExpiresAt: time.Now().Add(time.Duration(st.VerifyTimeoutSec) * time.Second),
		Status:    "pending", MessageID: msg.MessageID, FailAction: fail,
		PriorPerms: snap.perms, PriorUntil: snap.until, PriorKnown: snap.known,
		PriorRestricted: snap.restricted, AppliedUntil: until,
	}
	// 验证锁覆盖入群禁言期间，保留其来源和截止时间供通过验证后使用。
	if st.NewMemberRestriction != nil && st.NewMemberRestriction.Enabled && snap.restricted && snap.perms == model.ClosedPermissions() {
		lock, ok := s.store.MuteLock(chat.ID, user.ID)
		v.NewMemberMuted = ok && lock.NewMember && lock.AppliedUntil == snap.until
	}
	// An explicit verify_failure penalty is fixed now, so changing the group's
	// setting later does not change a session already in flight.
	if p, ok := st.Penalties[model.PenaltyVerifyFailure]; ok {
		pc := p
		v.FailPenalty = &pc
	}
	if err := s.store.PutVerify(v); err != nil {
		_ = s.tg.DeleteMessage(ctx, chat.ID, msg.MessageID)
		s.rollbackVerify(ctx, chat.ID, user.ID, snap, until)
		_ = s.store.Update(func(st *store.State) error {
			delete(st.Verify, id)
			return nil
		})
		slog.Error("save verify", "err", err)
		return true
	}
	s.modlog(chat.ID, user.ID, "verify", "started", st.VerifyType)
	return true
}

func (s *Service) buildChallenge(st model.Settings) (challenge, error) {
	switch st.VerifyType {
	case "image":
		code, err := captcha.Code(5)
		if err != nil {
			return challenge{}, err
		}
		return challenge{prompt: "请回复图片中的字符。", answer: code}, nil
	case "grid":
		labels := []string{"船只", "灯塔", "锚", "海鸥", "缆绳", "罗盘", "浮标", "码头", "风帆"}
		order := shuffle(len(labels))
		shuffled := make([]string, len(labels))
		for i, p := range order {
			shuffled[i] = labels[p]
		}
		idx := randInt(0, len(shuffled)-1)
		target := shuffled[idx]
		return challenge{prompt: fmt.Sprintf("请点选「%s」。", target), answer: strconv.Itoa(idx), options: shuffled}, nil
	case "math":
		a, b := randInt(2, 9), randInt(1, 8)
		op := "+"
		ans := a + b
		if randInt(0, 1) == 0 && a > b {
			op = "-"
			ans = a - b
		}
		var options []string
		for _, n := range uniqueOpts(ans) {
			options = append(options, strconv.Itoa(n))
		}
		return challenge{prompt: fmt.Sprintf("%d %s %d = ?", a, op, b), answer: strconv.Itoa(ans), options: options}, nil
	case "qa":
		if trim(st.QAQuestion) == "" || len(st.QAAnswers) == 0 {
			return challenge{}, fmt.Errorf("问答未配置完整，不启动验证")
		}
		return challenge{
			prompt: st.QAQuestion,
			answer: strings.Join(st.QAAnswers, "\n"),
		}, nil
	case "turnstile":
		if status, _ := s.turnstileConfig(st); status.Problem != "" {
			return challenge{}, fmt.Errorf("%s", status.Problem)
		}
		return challenge{prompt: "请打开小程序完成 Cloudflare 人机验证。"}, nil
	default:
		return challenge{}, fmt.Errorf("未知验证类型 %s，不启动验证", st.VerifyType)
	}
}

func randInt(min, max int) int {
	if max < min {
		max = min
	}
	span := max - min + 1
	b := make([]byte, 1)
	_, _ = rand.Read(b)
	return min + int(b[0])%span
}

func shuffle(n int) []int {
	idx := make([]int, n)
	for i := range idx {
		idx[i] = i
	}
	for i := n - 1; i > 0; i-- {
		j := randInt(0, i)
		idx[i], idx[j] = idx[j], idx[i]
	}
	return idx
}

func uniqueOpts(ans int) []int {
	raw := []int{ans, ans + 1, ans + 2, ans - 1}
	seen := map[int]bool{}
	var out []int
	for _, n := range raw {
		if n < 0 || seen[n] {
			continue
		}
		seen[n] = true
		out = append(out, n)
	}
	order := shuffle(len(out))
	shuffled := make([]int, len(out))
	for i, p := range order {
		shuffled[i] = out[p]
	}
	return shuffled
}

func isVerifyText(kind string) bool {
	return kind == "image" || kind == "qa" || kind == "math"
}

func (s *Service) handleVerifyText(ctx context.Context, m *tg.Message, text string) bool {
	if m.SenderChat != nil {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.store.PendingVerify(m.Chat.ID, m.From.ID)
	if !ok {
		return false
	}
	if !time.Now().Before(v.ExpiresAt) {
		return true
	}
	if v.PrivateOnly {
		return m.ReplyToMessage != nil && m.ReplyToMessage.MessageID == v.MessageID
	}
	if v.Type == "grid" {
		s.notice(ctx, m.Chat.ID, "wrong", "请点选验证按钮，不要只发文字。")
		return true
	}
	// An exact group reply also works when an admin has already lifted the mute.
	if m.ReplyToMessage == nil || m.ReplyToMessage.MessageID != v.MessageID || !isVerifyText(v.Type) {
		return false
	}
	_ = s.submitVerifyAnswer(ctx, v, text)
	return true
}

func answerMatches(v model.Verification, text string) bool {
	switch v.Type {
	case "qa":
		for _, a := range strings.Split(v.Answer, "\n") {
			if a != "" && sameAnswer(text, a) {
				return true
			}
		}
		return false
	default:
		return sameAnswer(text, v.Answer)
	}
}

func (s *Service) submitVerifyCallback(ctx context.Context, q *tg.CallbackQuery, sessionID, answer string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if answer == "approve" {
		return s.approveVerification(ctx, q, sessionID)
	}
	v, err := s.activeVerify(q.From.ID, sessionID)
	if err != nil {
		return err
	}
	if q.Message == nil || q.Message.MessageID <= 0 {
		return bad("请使用验证消息里的按钮")
	}
	if q.Message.Chat.Type == "private" {
		if q.Message.Chat.ID != q.From.ID || v.PrivateMessageID == 0 || q.Message.MessageID != v.PrivateMessageID {
			return bad("请使用本次私聊验证消息里的按钮")
		}
	} else if v.PrivateOnly {
		return bad("请在机器人私聊中完成验证")
	} else if !model.IsGroupType(q.Message.Chat.Type) || q.Message.Chat.ID != v.ChatID || q.Message.MessageID != v.MessageID {
		return bad("请使用本次群内的验证消息")
	}
	if v.Type != "grid" && v.Type != "math" {
		return bad("该验证不接受按钮答案")
	}
	if err := s.submitVerifyAnswer(ctx, v, answer); err != nil {
		return err
	}
	if v.PrivateOnly {
		_, _ = s.tg.SendMessage(ctx, v.UserID, "验证已通过，请返回原群。", nil)
	}
	return nil
}

func (s *Service) activeVerify(actor int64, id string) (model.Verification, error) {
	v, ok := s.store.Verify(id)
	if !ok || v.ChatID == 0 || v.MessageID <= 0 {
		return model.Verification{}, bad("验证不存在")
	}
	if actor == 0 || v.UserID != actor || v.VerifyBot != 0 && v.VerifyBot != s.botIdentity().ID {
		return model.Verification{}, denied("这道验证不是给你的")
	}
	current, ok := s.store.PendingVerify(v.ChatID, v.UserID)
	if !ok || current.ID != id || v.RecoveryBlocked {
		return model.Verification{}, bad("验证已结束")
	}
	if !time.Now().Before(v.ExpiresAt) {
		return model.Verification{}, bad("验证已超时")
	}
	return v, nil
}

func (s *Service) submitVerifyAnswer(ctx context.Context, v model.Verification, text string) error {
	if v.Type == "turnstile" {
		return bad("请通过私聊小程序完成人机验证。")
	}
	if !time.Now().Before(v.ExpiresAt) {
		return bad("验证已超时")
	}
	if answerMatches(v, text) {
		return s.passVerify(ctx, v)
	}
	return s.wrongVerify(ctx, v)
}

const verifyRestoreWaiting = "passed_waiting_restore"

func (s *Service) passVerify(ctx context.Context, v model.Verification) error {
	s.revivalMu.Lock()
	defer s.revivalMu.Unlock()
	return s.passVerifyLocked(ctx, v)
}

func (s *Service) passVerifyLocked(ctx context.Context, v model.Verification) error {
	if !time.Now().Before(v.ExpiresAt) {
		return bad("验证已超时")
	}
	if current, ok := s.store.Verify(v.ID); !ok || current.RecoveryBlocked || current.VerifyBot != 0 && current.VerifyBot != s.botIdentity().ID {
		return denied("成员已被另外限制，请管理员核对。")
	}
	status := "passed"
	if remaining := v.PriorUntil - time.Now().Unix(); v.PriorRestricted && remaining > 0 && remaining < 40 {
		status = verifyRestoreWaiting
	}
	claimed, ok := s.store.ClaimVerify(v.ID, status)
	if !ok {
		return bad("验证状态保存失败，请重试")
	}
	s.clearVerificationPrompt(claimed)
	if status == verifyRestoreWaiting {
		s.notice(ctx, v.ChatID, "result", "验证已通过。原有限制到期后将恢复发言权限。")
		return nil
	}
	return s.completeVerifyPass(ctx, claimed)
}

func (s *Service) completeVerifyPass(ctx context.Context, claimed model.Verification) error {
	speak, err := s.restoreVerifyPerms(ctx, claimed)
	if err != nil {
		s.modlog(claimed.ChatID, claimed.UserID, "verify", "skipped_api", "答案正确，但恢复权限失败，不会因此放宽或踢出："+err.Error())
		s.notice(ctx, claimed.ChatID, "result", "验证已通过，但恢复发言失败。请管理员手动解除限制。")
		return bad("答案正确，但恢复发言失败，请联系管理员")
	}
	if !speak && claimed.NewMemberMuted {
		s.modlog(claimed.ChatID, claimed.UserID, "verify", "passed", "通过验证，仍受发言限制")
		s.notice(ctx, claimed.ChatID, "result", "验证已通过，当前仍在禁言期。")
	} else if !speak {
		s.modlog(claimed.ChatID, claimed.UserID, "verify", "passed", "原有或管理员限制仍在，没有额外放宽")
		s.notice(ctx, claimed.ChatID, "result", "验证已通过，但还有其他限制，没有放宽发言。")
		return nil
	} else {
		s.notice(ctx, claimed.ChatID, "result", "验证通过，可以发言了。")
		s.modlog(claimed.ChatID, claimed.UserID, "verify", "passed", claimed.Type)
	}
	if u, ok := s.store.User(claimed.UserID); ok {
		chat, _ := s.store.Chat(claimed.ChatID)
		s.sendWelcome(ctx, chat, tg.User{ID: u.ID, FirstName: u.FirstName, LastName: u.LastName, Username: u.Username}, s.store.Settings(claimed.ChatID))
	}
	return nil
}

func (s *Service) wrongVerify(ctx context.Context, v model.Verification) error {
	next, failed, ok := s.store.WrongVerify(v.ID)
	if !ok {
		return bad("验证已结束或暂时无法保存答案")
	}
	if failed {
		s.applyVerifyFail(ctx, next, "failed")
		return bad("答题次数已用完，验证未通过。")
	}
	text := fmt.Sprintf("答案不对，还可以再试 %d 次。", next.MaxAttempts-next.Attempts)
	if !v.PrivateOnly {
		s.notice(ctx, v.ChatID, "wrong", text)
	}
	return bad(text)
}

func (s *Service) cancelVerifyOnDeparture(chatID, userID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.joins, fmt.Sprintf("%d:%d", chatID, userID))
	if pending, ok := s.store.PendingVerify(chatID, userID); ok {
		s.clearVerificationPrompt(pending)
	}
	if err := s.store.Update(func(st *store.State) error {
		for _, v := range st.Verify {
			if v.ChatID == chatID && v.UserID == userID && (v.Status == "pending" || v.Status == verifyRestoreWaiting) {
				v.Status = "cancelled"
			}
		}
		return nil
	}); err != nil {
		slog.Error("save cancelled verification", "chat", chatID, "user", userID, "err", err)
	}
}

func (s *Service) finishVerify(ctx context.Context, v model.Verification, status string) {
	claimed, ok := s.store.ClaimVerify(v.ID, status)
	if !ok {
		return
	}
	s.applyVerifyFail(ctx, claimed, status)
}

func (s *Service) applyVerifyFail(ctx context.Context, v model.Verification, status string) {
	s.clearVerificationPrompt(v)
	s.revivalMu.Lock()
	defer s.revivalMu.Unlock()
	if current, ok := s.store.Verify(v.ID); !ok || current.RecoveryBlocked || current.VerifyBot != 0 && current.VerifyBot != s.botIdentity().ID {
		if ok {
			s.modlog(v.ChatID, v.UserID, "verify", "superseded", "已有独立处理记录，交由管理员核对")
		}
		return
	}
	if v.FailPenalty != nil {
		s.applyVerifyPenalty(ctx, v, status, *v.FailPenalty)
		return
	}
	if v.FailAction == "kick" {
		member, err := s.tg.GetChatMember(ctx, v.ChatID, v.UserID)
		if err != nil || !stillOurLock(v, member) {
			s.modlog(v.ChatID, v.UserID, "verify", "skipped_api", status+" 时无法确认原验证限制，不踢出")
			return
		}
		if err := s.tg.BanChatMember(ctx, v.ChatID, v.UserID); err != nil {
			s.modlog(v.ChatID, v.UserID, "verify", "skipped_api", status+" 时踢出失败，没有改用其他处罚："+err.Error())
			return
		}
		if err := s.tg.UnbanChatMember(ctx, v.ChatID, v.UserID); err != nil {
			s.modlog(v.ChatID, v.UserID, "verify", "punished_kick", status+" 已封禁但解除封禁失败，对方暂时不能重新加入")
			s.notice(ctx, v.ChatID, "result", "验证未通过，已移出群，但解除封禁失败，暂时不能重新加入。请管理员手动解除。")
			return
		}
		s.modlog(v.ChatID, v.UserID, "verify", "punished_kick", status)
		s.notice(ctx, v.ChatID, "result", "验证未通过，已移出群。可以再次加入。")
		return
	}
	member, err := s.tg.GetChatMember(ctx, v.ChatID, v.UserID)
	if err != nil || member.User.ID != v.UserID || !stillOurLock(v, member) {
		s.modlog(v.ChatID, v.UserID, "verify", "superseded", "无法确认原验证限制，未发放复活资格")
		return
	}
	s.modlog(v.ChatID, v.UserID, "verify", "kept_restricted", status)
	s.offerRecovery(ctx, v, "restrict", v.AppliedUntil, "验证未通过，发言仍受限。")
}

// applyVerifyPenalty carries out the group's explicit verify_failure penalty. It
// acts only while our own verification lock is still the member's restriction and
// the bot can still restrict; otherwise the member stays as the verification left
// them and nothing is reported as a punishment.
func (s *Service) applyVerifyPenalty(ctx context.Context, v model.Verification, status string, p model.Penalty) {
	member, err := s.tg.GetChatMember(ctx, v.ChatID, v.UserID)
	if err != nil || !stillOurLock(v, member) {
		s.modlog(v.ChatID, v.UserID, "verify", "skipped_api", status+" 时无法确认原验证限制，不处罚")
		return
	}
	identity := s.botIdentity()
	bot, err := s.tg.GetChatMember(ctx, v.ChatID, identity.ID)
	if err != nil {
		s.modlog(v.ChatID, v.UserID, "verify", "skipped_unavailable", status+" 时无法确认机器人权限，不处罚")
		return
	}
	if !bot.Flags().CanRestrictMembers {
		s.modlog(v.ChatID, v.UserID, "verify", "skipped_no_bot_permission", status+" 时机器人没有限制成员的权限，保持验证限制")
		return
	}
	switch p.Action {
	case model.PenaltyKick:
		if err := s.tg.BanChatMember(ctx, v.ChatID, v.UserID); err != nil {
			s.modlog(v.ChatID, v.UserID, "verify", "skipped_api", status+" 时踢出失败，没有改用其他处罚："+err.Error())
			return
		}
		if err := s.tg.UnbanChatMember(ctx, v.ChatID, v.UserID); err != nil {
			s.modlog(v.ChatID, v.UserID, "verify", "punished_kick", status+" 已封禁但解除封禁失败，对方暂时不能重新加入")
			s.notice(ctx, v.ChatID, "result", "验证未通过，已移出群，但解除封禁失败，暂时不能重新加入。请管理员手动解除。")
			return
		}
		s.modlog(v.ChatID, v.UserID, "verify", "punished_kick", status)
		s.notice(ctx, v.ChatID, "result", "验证未通过，已移出群。可以再次加入。")
	case model.PenaltyBan:
		if err := s.tg.BanChatMember(ctx, v.ChatID, v.UserID); err != nil {
			s.modlog(v.ChatID, v.UserID, "verify", "skipped_api", status+" 时封禁失败，没有改用其他处罚："+err.Error())
			return
		}
		s.modlog(v.ChatID, v.UserID, "verify", "punished_ban", status)
		s.offerRecovery(ctx, v, "ban", 0, "验证未通过，已移出群并禁止再次加入。")
	case model.PenaltyMute:
		minutes := clampMuteMinutes(p.MuteMinutes)
		if err := s.muteAfterVerify(ctx, v, minutes); err != nil {
			s.modlog(v.ChatID, v.UserID, "verify", "skipped_api", status+" 时改为禁言失败，保持验证限制："+err.Error())
			return
		}
		s.modlog(v.ChatID, v.UserID, "verify", "punished_mute", fmt.Sprintf("%s %d 分钟", status, minutes))
		if lock, ok := s.store.MuteLock(v.ChatID, v.UserID); ok && lock.VerificationID == v.ID && !lock.NewMember && lock.AppliedUntil > 0 {
			s.offerRecovery(ctx, v, "mute", lock.AppliedUntil, fmt.Sprintf("验证未通过，已禁言 %d 分钟。", minutes))
		} else {
			s.notice(ctx, v.ChatID, "result", "验证未通过，原有限制继续生效。")
		}
	default:
		s.modlog(v.ChatID, v.UserID, "verify", "skipped_unavailable", status+" 时处罚动作无法识别，保持验证限制")
	}
}

// muteAfterVerify replaces the long verification lock with a mute of the
// configured length. The record it keeps carries the permissions the member had
// before verification, so a later unmute restores those and nothing wider. An
// earlier restriction that is stricter than the mute is kept as it was.
func (s *Service) muteAfterVerify(ctx context.Context, v model.Verification, minutes int) error {
	s.muteMu.Lock()
	defer s.muteMu.Unlock()
	until := time.Now().Add(time.Duration(minutes) * time.Minute).Unix()
	if v.PriorRestricted && v.PriorPerms == model.ClosedPermissions() && (v.PriorUntil == 0 || v.PriorUntil >= until) {
		// They were already muted at least as long: put that back and leave it.
		return s.tg.RestrictChatMember(ctx, v.ChatID, v.UserID, v.PriorPerms, v.PriorUntil)
	}
	return s.replaceVerificationMute(ctx, v, mergePriorMute(v, until), v.ID)
}

func (s *Service) Expire(ctx context.Context) {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	for _, v := range s.store.DueVerifications(now) {
		if ctx.Err() != nil {
			return
		}
		s.finishVerify(ctx, v, "timeout")
	}
	var ready []model.Verification
	s.store.View(func(st *store.State) {
		for _, v := range st.Verify {
			if !v.RecoveryBlocked && v.Status == verifyRestoreWaiting && v.PriorUntil <= now.Unix() {
				ready = append(ready, *v)
			}
		}
	})
	for _, v := range ready {
		if ctx.Err() != nil {
			return
		}
		s.revivalMu.Lock()
		current, found := s.store.Verify(v.ID)
		if !found || current.RecoveryBlocked || current.Status != verifyRestoreWaiting || current.VerifyBot != 0 && current.VerifyBot != s.botIdentity().ID {
			s.revivalMu.Unlock()
			continue
		}
		v.Status = "passed"
		if err := s.store.PutVerify(v); err != nil {
			v.Status = verifyRestoreWaiting
			_ = s.store.PutVerify(v)
			s.revivalMu.Unlock()
			continue
		}
		_ = s.completeVerifyPass(ctx, v)
		s.revivalMu.Unlock()
	}
}

// priorSnap is the member's permissions before this verification closed them.
type priorSnap struct {
	known      bool
	restricted bool
	perms      model.Permissions
	until      int64
}

// capturePrior refuses to start when the previous permissions cannot be recorded.
// A restricted member already has an individual snapshot, so a missing group lookup does not block them.
func (s *Service) capturePrior(ctx context.Context, chatID, userID int64) (priorSnap, error) {
	member, err := s.tg.GetChatMember(ctx, chatID, userID)
	if err != nil {
		return priorSnap{}, fmt.Errorf("读不到成员当前权限，不启动验证")
	}
	if member.IsManager() {
		return priorSnap{}, fmt.Errorf("管理员不需要验证")
	}
	if member.Status == "restricted" && restrictedMemberPresent(member) {
		return priorSnap{
			known: true, restricted: true,
			perms: permsOfMember(member), until: member.UntilDate,
		}, nil
	}
	if member.Status != "member" {
		return priorSnap{}, fmt.Errorf("成员状态 %s，不启动验证", member.Status)
	}
	chat, err := s.tg.GetChat(ctx, chatID)
	if err != nil || chat.Permissions == nil {
		return priorSnap{}, fmt.Errorf("读不到当前群权限，不启动验证")
	}
	return priorSnap{known: true, restricted: false, perms: *chat.Permissions, until: 0}, nil
}

func (s *Service) rollbackVerify(ctx context.Context, chatID, userID int64, snap priorSnap, applied int64) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	_, err := s.restoreVerifyPerms(ctx, model.Verification{
		ChatID: chatID, UserID: userID,
		PriorPerms: snap.perms, PriorUntil: snap.until,
		PriorKnown: snap.known, PriorRestricted: snap.restricted,
		AppliedUntil: applied,
	})
	if err != nil {
		s.modlog(chatID, userID, "verify", "skipped_api", "回滚失败，没有改成全开权限："+err.Error())
	}
}

// restoreVerifyPerms removes only the lock this verification applied.
// It returns whether the member can send messages afterwards.
// Missing information or a wider result leaves the current restriction in place.
func (s *Service) restoreVerifyPerms(ctx context.Context, v model.Verification) (bool, error) {
	if !v.PriorKnown {
		return false, fmt.Errorf("没有验证前的权限记录，不放宽")
	}
	chat, err := s.tg.GetChat(ctx, v.ChatID)
	if err != nil || chat.Permissions == nil {
		return false, fmt.Errorf("读不到当前群权限，不放宽")
	}
	member, err := s.tg.GetChatMember(ctx, v.ChatID, v.UserID)
	if err != nil {
		return false, fmt.Errorf("读不到成员当前限制，不放宽")
	}
	if member.IsManager() || member.Status == "left" || member.Status == "kicked" {
		return member.IsManager(), nil
	}
	if member.Status == "member" {
		return chat.Permissions.CanSendMessages, nil
	}
	if member.Status != "restricted" || !restrictedMemberPresent(member) {
		return false, fmt.Errorf("无法确认成员当前限制，不放宽")
	}
	if !stillOurLock(v, member) {
		// An administrator replaced our lock. Leave their current restriction untouched.
		return member.CanSendMessages && chat.Permissions.CanSendMessages, nil
	}
	perms := andPerms(v.PriorPerms, *chat.Permissions)
	until := v.PriorUntil
	if v.PriorRestricted && until != 0 {
		remaining := until - time.Now().Unix()
		if remaining <= 0 {
			// The original restriction would already have lifted naturally.
			perms, until = *chat.Permissions, 0
		} else if remaining < 40 {
			return false, fmt.Errorf("原限制即将到期，Telegram 会把短期限改成永久")
		}
	}
	if err := s.tg.RestrictChatMember(ctx, v.ChatID, v.UserID, perms, until); err != nil {
		return false, err
	}
	return perms.CanSendMessages, nil
}

func restrictedMemberPresent(member tg.ChatMember) bool {
	return member.IsMember != nil && *member.IsMember
}

func stillOurLock(v model.Verification, member tg.ChatMember) bool {
	return v.AppliedUntil > 0 && member.Status == "restricted" && restrictedMemberPresent(member) && member.UntilDate == v.AppliedUntil && permsOfMember(member) == model.ClosedPermissions()
}

func permsOfMember(m tg.ChatMember) model.Permissions {
	return model.Permissions{
		CanSendMessages: m.CanSendMessages, CanSendAudios: m.CanSendAudios,
		CanSendDocuments: m.CanSendDocuments, CanSendPhotos: m.CanSendPhotos,
		CanSendVideos: m.CanSendVideos, CanSendVideoNotes: m.CanSendVideoNotes,
		CanSendVoiceNotes: m.CanSendVoiceNotes, CanSendPolls: m.CanSendPolls,
		CanSendOtherMessages: m.CanSendOtherMessages, CanAddWebPagePreviews: m.CanAddWebPagePreviews,
		CanInviteUsers: m.CanInviteUsers, CanPinMessages: m.CanPinMessages, CanChangeInfo: m.CanChangeInfo, CanManageTopics: m.CanManageTopics,
	}
}

func andPerms(a, b model.Permissions) model.Permissions {
	return model.Permissions{
		CanSendMessages:       a.CanSendMessages && b.CanSendMessages,
		CanSendAudios:         a.CanSendAudios && b.CanSendAudios,
		CanSendDocuments:      a.CanSendDocuments && b.CanSendDocuments,
		CanSendPhotos:         a.CanSendPhotos && b.CanSendPhotos,
		CanSendVideos:         a.CanSendVideos && b.CanSendVideos,
		CanSendVideoNotes:     a.CanSendVideoNotes && b.CanSendVideoNotes,
		CanSendVoiceNotes:     a.CanSendVoiceNotes && b.CanSendVoiceNotes,
		CanSendPolls:          a.CanSendPolls && b.CanSendPolls,
		CanSendOtherMessages:  a.CanSendOtherMessages && b.CanSendOtherMessages,
		CanAddWebPagePreviews: a.CanAddWebPagePreviews && b.CanAddWebPagePreviews,
		CanInviteUsers:        a.CanInviteUsers && b.CanInviteUsers,
		CanPinMessages:        a.CanPinMessages && b.CanPinMessages,
		CanChangeInfo:         a.CanChangeInfo && b.CanChangeInfo,
		CanManageTopics:       a.CanManageTopics && b.CanManageTopics,
	}
}
