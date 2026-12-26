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

// 已启用的验证遇到配置故障时保留验证锁，暂停计时，待配置修复后重新发送入口。
func (s *Service) startVerify(ctx context.Context, chat model.Chat, user tg.User, st model.Settings, joined time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !chat.IsGroup() {
		return
	}
	if _, ok := s.store.PendingVerify(chat.ID, user.ID); ok {
		return
	}
	manual := func(reason string) {
		s.modlog(chat.ID, user.ID, "verify", "manual_review", reason)
		s.notice(ctx, chat.ID, "result", mention(user)+" 入群验证无法启动，请管理员核对成员权限和验证设置。")
	}
	if st.VerifyType == "turnstile" && chat.Type != "supergroup" {
		manual("人机验证仅支持超级群，请更换验证方式。")
		return
	}
	privateSec := st.VerifyTimeoutSec
	if privateSec < 1 {
		privateSec = 60
	}
	entrySec := verifyEntryTimeoutSec(st)
	deadline := joined.Add(time.Duration(entrySec) * time.Second)
	if !time.Now().Before(deadline) {
		manual("入群事件延迟，验证期限已过，请管理员核对。")
		return
	}
	identity := s.botIdentity()
	bot, err := s.tg.GetChatMember(ctx, chat.ID, identity.ID)
	if err != nil || bot.User.ID != identity.ID || !bot.IsManager() || !bot.Flags().CanRestrictMembers {
		manual("无法确认机器人有权限限制成员。")
		return
	}
	id := newID()
	ch, err := s.buildChallenge(st)
	if err != nil {
		manual(err.Error())
		return
	}
	s.revivalMu.Lock()
	defer s.revivalMu.Unlock()
	if err := s.invalidateRecovery(chat.ID, user.ID); err != nil {
		manual(err.Error())
		return
	}
	snap, err := s.capturePrior(ctx, chat.ID, user.ID)
	if err != nil {
		manual(err.Error())
		return
	}
	// 验证期间本身就是永久限制。结束验证时再恢复原权限或执行最终处罚。
	var until int64
	if err := s.tg.RestrictChatMember(ctx, chat.ID, user.ID, model.ClosedPermissions(), until); err != nil {
		if st.VerifyType == "turnstile" {
			member, lookupErr := s.tg.GetChatMember(ctx, chat.ID, user.ID)
			if lookupErr != nil || member.User.ID != user.ID || !stillOurLock(model.Verification{AppliedPermanent: true}, member) {
				manual("无法确认验证限制是否生效，请管理员手动核对。")
				return
			}
		} else {
			// 网络中断时 Telegram 可能已执行限制。
			s.rollbackVerify(ctx, chat.ID, user.ID, snap, until)
			s.modlog(chat.ID, user.ID, "verify", "skipped_api", "不能确认限制成功，已尝试回滚："+err.Error())
			return
		}
	}
	fail := st.VerifyFailAction
	if fail != "restrict" {
		fail = "kick"
	}
	v := model.Verification{
		ID: id, ChatID: chat.ID, UserID: user.ID, Type: st.VerifyType,
		Answer: ch.answer, Prompt: ch.prompt, MaxAttempts: 3,
		VerifyOptions: ch.options, PrivateOnly: true, VerifyBot: identity.ID,
		TimeoutSec: privateSec, Status: "pending", FailAction: fail,
		PriorPerms: snap.perms, PriorUntil: snap.until, PriorKnown: snap.known,
		PriorRestricted: snap.restricted, AppliedUntil: until, AppliedPermanent: true,
	}
	// 验证锁覆盖入群禁言期间，保留其来源和截止时间供通过验证后使用。
	if st.NewMemberRestriction != nil && st.NewMemberRestriction.Enabled && snap.restricted && snap.perms == model.ClosedPermissions() {
		lock, ok := s.store.MuteLock(chat.ID, user.ID)
		v.NewMemberMuted = ok && lock.NewMember && !lock.PriorRestricted && lock.AppliedUntil == snap.until
	}
	// An explicit verify_failure penalty is fixed now, so changing the group's
	// setting later does not change a session already in flight.
	if p, ok := st.Penalties[model.PenaltyVerifyFailure]; ok {
		pc := p
		v.FailPenalty = &pc
	}
	problem := s.verificationProblem(v)
	if problem != "" {
		v.RecheckAt = time.Now().Add(15 * time.Second)
	} else {
		entry := v
		entry.TimeoutSec = max(1, int(time.Until(deadline).Seconds()))
		msg, sendErr := s.sendVerifyEntry(ctx, entry, user, st)
		if sendErr != nil || msg.MessageID <= 0 {
			if v.Type != "turnstile" {
				s.rollbackVerify(ctx, chat.ID, user.ID, snap, until)
				s.modlog(chat.ID, user.ID, "verify", "skipped_api", "验证消息发送失败，已尝试按原权限回滚")
				return
			}
			problem = "发送验证入口失败，请检查机器人发言权限。"
			v.RecheckAt = time.Now().Add(15 * time.Second)
		} else {
			v.MessageID = msg.MessageID
			// 入口送达时已经超时，先暂停并交给复查流程重新发题，避免误处罚。
			if !time.Now().Before(deadline) {
				problem = "验证入口发送延迟，等待重新计时。"
				v.RecheckAt = time.Now().Add(15 * time.Second)
			} else {
				v.ExpiresAt = deadline
			}
		}
	}
	if err := s.store.PutVerify(v); err != nil {
		if v.MessageID > 0 {
			_ = s.tg.DeleteMessage(ctx, chat.ID, v.MessageID)
		}
		if v.Type != "turnstile" {
			s.rollbackVerify(ctx, chat.ID, user.ID, snap, until)
		} else {
			manual("保存验证记录失败，成员仍受限，请管理员手动处理。")
		}
		_ = s.store.Update(func(st *store.State) error {
			delete(st.Verify, id)
			return nil
		})
		slog.Error("save verify", "err", err)
		return
	}
	if problem != "" {
		s.reportVerifyPause(ctx, v, problem)
		return
	}
	s.modlog(chat.ID, user.ID, "verify", "started", st.VerifyType)
}

func (s *Service) sendVerifyEntry(ctx context.Context, v model.Verification, user tg.User, st model.Settings) (tg.Message, error) {
	username := s.botUsername()
	text := mention(user) + fmt.Sprintf(" 请在 %d 秒内点击下方按钮进入私聊验证。点击后会重新开始验证倒计时。", v.TimeoutSec)
	kb := keyboard(row(tg.InlineButton{Text: "🤖 去私聊验证", URL: "https://t.me/" + username + "?start=" + verifyStartPrefix + v.ID}))
	canRevive := v.FailPenalty == nil && v.FailAction == "restrict"
	if v.FailPenalty != nil {
		canRevive = v.FailPenalty.Action == model.PenaltyMute || v.FailPenalty.Action == model.PenaltyBan
	}
	if canRevive && st.RevivalEnabled && s.revivalURL() != "" && !hasExternalPriorRestriction(v) {
		text += "\n🎮 验证失败后，私聊发送 /revive 查看受限群聊和复活资格。"
	}
	if st.AdminApproval {
		kb.InlineKeyboard = append(kb.InlineKeyboard, row(btn("✅ 管理员直接放行", "vf:"+v.ID+":approve")))
	}
	return s.tg.SendMessage(ctx, v.ChatID, text, kb)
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
	case "arcade":
		return challenge{prompt: "请在私聊里完成小游戏。"}, nil
	case "turnstile":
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

const defaultVerifyEntrySec = 60

func verifyEntryTimeoutSec(st model.Settings) int {
	if st.VerifyEntrySec > 0 {
		return st.VerifyEntrySec
	}
	return defaultVerifyEntrySec
}

func privateVerifyTimeoutSec(v model.Verification) int {
	if v.TimeoutSec > 0 {
		return v.TimeoutSec
	}
	return 60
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
	if v.RecoveryBlocked || !v.RecheckAt.IsZero() {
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
	if !v.RecheckAt.IsZero() {
		return model.Verification{}, bad("验证已暂停，恢复后请使用群内最新入口。")
	}
	if !time.Now().Before(v.ExpiresAt) {
		return model.Verification{}, bad("验证已超时")
	}
	return v, nil
}

func (s *Service) submitVerifyAnswer(ctx context.Context, v model.Verification, text string) error {
	if v.Type == "turnstile" || v.Type == "arcade" {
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

var errRestorePending = bad("暂未能解除验证限制，机器人会继续自动重试。")
var errVerifyLockChanged = denied("成员限制已变化，请管理员人工核对。")
var errVerifyFailedNotified = bad("答题次数已用完，验证未通过。")

func (s *Service) passVerify(ctx context.Context, v model.Verification) error {
	s.revivalMu.Lock()
	defer s.revivalMu.Unlock()
	return s.passVerifyLocked(ctx, v)
}

func (s *Service) passVerifyLocked(ctx context.Context, v model.Verification) error {
	if current, ok := s.store.Verify(v.ID); !ok || !store.SameVerification(current, v) || current.RecoveryBlocked || !current.RecheckAt.IsZero() || current.VerifyBot != 0 && current.VerifyBot != s.botIdentity().ID {
		return denied("成员已被另外限制，请管理员核对。")
	}
	// 先记为等待恢复。若在调用 Telegram 前中断，维护任务仍能复查原锁。
	claimed, ok := s.store.ClaimVerify(v, verifyRestoreWaiting)
	if !ok {
		// 入口已检查提交时限，成功核验后若等待外部响应或处罚锁跨过期限，重新发题。
		if !time.Now().Before(v.ExpiresAt) {
			s.pauseVerification(ctx, v, "成员按时提交，核验返回时已过期，等待重新计时。")
			return bad("核验耗时超过剩余时长，请等待群内新入口。")
		}
		return bad("验证状态保存失败，请重试")
	}
	s.clearVerificationPrompt(claimed)
	if remaining := v.PriorUntil - time.Now().Unix(); v.PriorRestricted && remaining > 0 && remaining < 40 {
		s.notice(ctx, v.ChatID, "result", "✅ "+mention(s.verificationUser(v.UserID))+" 验证已通过。原有限制到期后将恢复发言权限。")
		return nil
	}
	// 答案已经入库。权限恢复交给后台重试，成员无需重新答题。
	err := s.completeVerifyPass(ctx, claimed)
	if err == errRestorePending {
		return nil
	}
	return err
}

func (s *Service) verificationUser(id int64) tg.User {
	u, ok := s.store.User(id)
	if !ok {
		return tg.User{ID: id, FirstName: itoa(id)}
	}
	return tg.User{ID: id, FirstName: u.FirstName, LastName: u.LastName, Username: u.Username}
}

func (s *Service) completeVerifyPass(ctx context.Context, claimed model.Verification) error {
	speak, err := s.restoreVerifyPerms(ctx, claimed)
	if err == errVerifyLockChanged {
		s.manualVerification(ctx, claimed, "无法确认原验证限制。")
		return err
	}
	if err != nil {
		s.delayVerifyRestore(ctx, claimed, err.Error())
		return errRestorePending
	}
	if err := s.store.ChangeCurrentVerification(claimed, func(current *model.Verification) error {
		current.Status = "passed"
		current.RecheckAt = time.Time{}
		current.RestoreFailedAt = time.Time{}
		current.RestoreNoticeID = 0
		return nil
	}); err != nil {
		return bad("权限恢复结果未能保存，请联系管理员核对。")
	}
	s.scheduleCleanup(claimed.ChatID, claimed.RestoreNoticeID, 0)
	user := s.verificationUser(claimed.UserID)
	prefix := "✅ " + mention(user) + " "
	if !speak && claimed.NewMemberMuted {
		s.modlog(claimed.ChatID, claimed.UserID, "verify", "passed", "通过验证，仍受发言限制")
		s.notice(ctx, claimed.ChatID, "result", prefix+"验证已通过，当前仍在禁言期。")
	} else if !speak {
		s.modlog(claimed.ChatID, claimed.UserID, "verify", "passed", "原有或管理员限制仍在，没有额外放宽")
		s.notice(ctx, claimed.ChatID, "result", prefix+"验证已通过，但还有其他限制，没有放宽发言。")
		return nil
	} else {
		s.notice(ctx, claimed.ChatID, "result", prefix+"验证通过，可以发言了。")
		s.modlog(claimed.ChatID, claimed.UserID, "verify", "passed", claimed.Type)
	}
	if chat, ok := s.store.Chat(claimed.ChatID); ok {
		s.sendWelcome(ctx, chat, user, s.store.Settings(claimed.ChatID))
	}
	return nil
}

func (s *Service) wrongVerify(ctx context.Context, v model.Verification) error {
	s.revivalMu.Lock()
	defer s.revivalMu.Unlock()
	if v.MaxAttempts > 0 && v.Attempts+1 >= v.MaxAttempts {
		current, ok := s.store.Verify(v.ID)
		if !ok || !store.SameVerification(current, v) || current.RecoveryBlocked || !current.RecheckAt.IsZero() || !time.Now().Before(current.ExpiresAt) {
			return bad("验证状态已变化，请查看群内提示。")
		}
		if _, valid := s.checkVerifyLock(ctx, current); !valid {
			return bad("暂时无法确认原验证限制，请查看群内提示。")
		}
	}
	next, failed, ok := s.store.WrongVerify(v)
	if !ok {
		return bad("验证已结束或暂时无法保存答案")
	}
	if failed {
		if s.applyVerifyFailLocked(ctx, next, "failed") {
			return errVerifyFailedNotified
		}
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
	s.revivalMu.Lock()
	defer s.revivalMu.Unlock()
	delete(s.joins, fmt.Sprintf("%d:%d", chatID, userID))
	if err := s.store.CancelVerificationsOnDeparture(chatID, userID); err != nil {
		slog.Error("save cancelled verification", "chat", chatID, "user", userID, "err", err)
	}
}

// 调用方持有处罚锁，并已在认领失败记录之前核对机器人权限和原验证锁。
func (s *Service) applyVerifyFailLocked(ctx context.Context, v model.Verification, status string) (notified bool) {
	s.clearVerificationPrompt(v)
	if current, ok := s.store.Verify(v.ID); !ok || current.RecoveryBlocked || current.VerifyBot != 0 && current.VerifyBot != s.botIdentity().ID {
		if ok {
			s.modlog(v.ChatID, v.UserID, "verify", "superseded", "已有独立处理记录，交由管理员核对")
		}
		return false
	}
	if v.FailPenalty == nil && v.FailAction != "kick" {
		s.modlog(v.ChatID, v.UserID, "verify", "kept_restricted", status)
		return s.offerRecovery(ctx, v, "restrict", v.AppliedUntil, "验证未通过，发言仍受限。")
	}
	p := model.Penalty{Action: model.PenaltyKick}
	if v.FailPenalty != nil {
		p = *v.FailPenalty
	}
	switch p.Action {
	case model.PenaltyKick:
		if err := s.tg.BanChatMember(ctx, v.ChatID, v.UserID); err != nil {
			s.modlog(v.ChatID, v.UserID, "verify", "skipped_api", status+" 时踢出失败，没有改用其他处罚："+err.Error())
			return false
		}
		if err := s.tg.UnbanChatMember(ctx, v.ChatID, v.UserID); err != nil {
			s.modlog(v.ChatID, v.UserID, "verify", "punished_kick", status+" 已封禁但解除封禁失败，对方暂时不能重新加入")
			return s.sendVerifyResultPrivate(ctx, v, "验证未通过，已移出群，但解除封禁失败，暂时不能重新加入。请联系群管理员处理。", false)
		}
		s.modlog(v.ChatID, v.UserID, "verify", "punished_kick", status)
		return s.sendVerifyResultPrivate(ctx, v, "验证未通过，已移出群。可以再次加入。", false)
	case model.PenaltyBan:
		if err := s.tg.BanChatMember(ctx, v.ChatID, v.UserID); err != nil {
			s.modlog(v.ChatID, v.UserID, "verify", "skipped_api", status+" 时封禁失败，没有改用其他处罚："+err.Error())
			return false
		}
		// 入群验证封禁不另发群通知；记录保留可读原因，管理员可在记录中查看。
		s.modlog(v.ChatID, v.UserID, "verify", "punished_ban", verifyFailReason(v, status))
		return s.offerRecovery(ctx, v, "ban", 0, "验证未通过，已移出群并封禁。")
	case model.PenaltyMute:
		minutes := p.MuteMinutes
		until := mutePenaltyUntil(minutes)
		if err := s.muteAfterVerify(ctx, v, until); err != nil {
			s.modlog(v.ChatID, v.UserID, "verify", "skipped_api", status+" 时改为禁言失败，保持验证限制："+err.Error())
			return false
		}
		duration := "永久"
		if minutes > 0 {
			duration = fmt.Sprintf("%d 分钟", minutes)
		}
		notice := "验证未通过，已禁言 " + duration + "。"
		if minutes == 0 {
			notice = "验证未通过，已永久禁言。"
		}
		s.modlog(v.ChatID, v.UserID, "verify", "punished_mute", fmt.Sprintf("%s %s", status, duration))
		if lock, ok := s.store.MuteLock(v.ChatID, v.UserID); ok && lock.VerificationID == v.ID && !lock.NewMember && (lock.AppliedUntil > 0 || lock.Permanent) {
			return s.offerRecovery(ctx, v, "mute", lock.AppliedUntil, notice)
		} else {
			return s.sendVerifyResultPrivate(ctx, v, "验证未通过，原有限制继续生效。", false)
		}
	default:
		s.modlog(v.ChatID, v.UserID, "verify", "skipped_unavailable", status+" 时处罚动作无法识别，保持验证限制")
		return false
	}
}

// muteAfterVerify replaces the long verification lock with the configured mute.
// until=0 is sent without until_date, which is Telegram's permanent restriction.
// The record it keeps carries the permissions the member had before verification,
// so a later unmute restores those and nothing wider. An earlier restriction that
// is stricter than the mute is kept as it was.
func (s *Service) muteAfterVerify(ctx context.Context, v model.Verification, until int64) error {
	s.muteMu.Lock()
	defer s.muteMu.Unlock()
	if v.PriorRestricted && v.PriorPerms == model.ClosedPermissions() && (v.PriorUntil == 0 || until > 0 && v.PriorUntil >= until) {
		// They were already muted at least as long: put that back and leave it.
		return s.tg.RestrictChatMember(ctx, v.ChatID, v.UserID, v.PriorPerms, v.PriorUntil)
	}
	return s.replaceVerificationMute(ctx, v, mergePriorMute(v, until), v.ID)
}

func mutePenaltyUntil(minutes int) int64 {
	if minutes <= 0 {
		return 0
	}
	return time.Now().Add(time.Duration(minutes) * time.Minute).Unix()
}

func (s *Service) Expire(ctx context.Context) {
	// 只互斥相互重叠的维护轮次，私聊和小程序入口无需等待整批复查。
	if !s.verifySweepMu.TryLock() {
		return
	}
	defer s.verifySweepMu.Unlock()
	for _, v := range s.store.DueVerifications(time.Now()) {
		if ctx.Err() != nil {
			return
		}
		s.processDueVerification(ctx, v)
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
	if err != nil || member.User.ID != userID {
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
		AppliedUntil: applied, AppliedPermanent: applied == 0,
	})
	if err != nil {
		s.modlog(chatID, userID, "verify", "skipped_api", "验证限制回滚结果待核对："+err.Error())
	}
}

// 仅解除本次验证施加的限制。返回值表示成员当前是否可以发言。
func (s *Service) restoreVerifyPerms(ctx context.Context, v model.Verification) (bool, error) {
	return s.restoreVerifyPermsWithOptions(ctx, v, false)
}

func (s *Service) restoreVerifyPermsWithOptions(ctx context.Context, v model.Verification, clampNewMemberShort bool) (bool, error) {
	if !v.PriorKnown {
		return false, fmt.Errorf("没有验证前的权限记录，不放宽")
	}
	chat, err := s.tg.GetChat(ctx, v.ChatID)
	if err != nil || chat.ID != v.ChatID || chat.Permissions == nil {
		return false, verifyPermissionError("读取群默认权限失败", err)
	}
	member, err := s.tg.GetChatMember(ctx, v.ChatID, v.UserID)
	if err != nil || member.User.ID != v.UserID {
		return false, verifyPermissionError("读取成员限制失败", err)
	}
	// 解限响应丢失时，普通成员只需收尾。限制被替换后，旧按钮和自动重试均转人工。
	ownsLock := stillOurLock(v, member)
	if v.Status == verifyRestoreWaiting {
		botChanged := v.VerifyBot != 0 && v.VerifyBot != s.botIdentity().ID
		if botChanged || (member.Status != "member" && !ownsLock) {
			return false, errVerifyLockChanged
		}
	}
	if member.IsManager() || member.Status == "left" || member.Status == "kicked" {
		return member.IsManager(), nil
	}
	group := *chat.Permissions
	if s.store.Settings(v.ChatID).GroupClosed {
		group = model.ClosedPermissions()
	}
	if member.Status == "member" {
		if v.NewMemberMuted && v.PriorRestricted {
			remaining := v.PriorUntil - time.Now().Unix()
			if v.PriorUntil > 0 && remaining < 40 {
				_ = s.store.SetMuteLock(v.ChatID, v.UserID, model.MuteLock{})
				return group.CanSendMessages, nil
			}
			perms := andPerms(group, v.PriorPerms)
			if err := s.tg.RestrictChatMember(ctx, v.ChatID, v.UserID, perms, v.PriorUntil); err != nil {
				return false, verifyPermissionError("应用待恢复的新成员禁言失败", err)
			}
			return perms.CanSendMessages, nil
		}
		return group.CanSendMessages, nil
	}
	if member.Status != "restricted" || !restrictedMemberPresent(member) {
		return false, fmt.Errorf("无法确认成员当前限制，不放宽")
	}
	if !ownsLock {
		// 管理员已接管限制，保留当前状态。
		return member.CanSendMessages && group.CanSendMessages, nil
	}
	// 普通成员及原限制已到期的成员应随群设置变化，不能将群权限固化为个人例外。
	remaining := v.PriorUntil - time.Now().Unix()
	if !v.PriorRestricted || (v.PriorUntil > 0 && remaining <= 0) {
		if err := s.liftVerificationRestriction(ctx, v.ChatID, v.UserID); err != nil {
			return false, err
		}
		return group.CanSendMessages, nil
	}
	until := v.PriorUntil
	if v.PriorUntil != 0 && remaining < 40 {
		if !clampNewMemberShort || !v.NewMemberMuted {
			return false, fmt.Errorf("原限制即将到期，Telegram 会把短期限改成永久")
		}
		until = time.Now().Unix() + 40
	}
	perms := andPerms(group, v.PriorPerms)
	if err := s.tg.RestrictChatMember(ctx, v.ChatID, v.UserID, perms, until); err != nil {
		return false, verifyPermissionError("恢复验证前的成员权限失败", err)
	}
	if clampNewMemberShort && v.NewMemberMuted {
		_ = s.store.SetMuteLock(v.ChatID, v.UserID, model.MuteLock{
			AppliedUntil: until, Permanent: until == 0, NewMember: true,
		})
	}
	return perms.CanSendMessages, nil
}

// 即使解限请求丢失响应，也以 Telegram 回读的成员身份为准。
func (s *Service) liftVerificationRestriction(ctx context.Context, chatID, userID int64) error {
	liftErr := s.tg.LiftChatMemberRestrictions(ctx, chatID, userID)
	member, err := s.tg.GetChatMember(ctx, chatID, userID)
	if err == nil && member.User.ID == userID && member.Status == "member" {
		return nil
	}
	if liftErr != nil {
		return verifyPermissionError("解除验证限制失败", liftErr)
	}
	return verifyPermissionError("未能确认成员已恢复群默认权限", err)
}

func restrictedMemberPresent(member tg.ChatMember) bool {
	return member.IsMember != nil && *member.IsMember
}

func fullyRestricted(member tg.ChatMember) bool {
	return member.Status == "restricted" && restrictedMemberPresent(member) &&
		!member.CanEditTag && !member.CanReactToMessages && permsOfMember(member) == model.ClosedPermissions()
}

func stillOurLock(v model.Verification, member tg.ChatMember) bool {
	if !fullyRestricted(member) {
		return false
	}
	if v.AppliedPermanent {
		return member.UntilDate == 0
	}
	return v.AppliedUntil > 0 && member.UntilDate == v.AppliedUntil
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
