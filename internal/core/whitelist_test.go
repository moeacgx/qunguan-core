package core

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

func TestWhitelistCommandAndJoinBypass(t *testing.T) {
	w := newPWWorld(t)
	grantInvite(t, w)
	w.settings(pwG1, func(s *model.Settings) {
		s.VerifyEnabled = true
		s.VerifyType = "math"
		s.WelcomeEnabled = true
		s.WelcomeText = "欢迎白名单新人"
	})
	w.sayAs(pwG1, pwAdmin, "/whitelist "+itoa(pwTarget))
	if !slices.Contains(w.st.Settings(pwG1).Whitelist, pwTarget) {
		t.Fatalf("whitelist = %v", w.st.Settings(pwG1).Whitelist)
	}
	if w.count("unbanChatMember") != 1 {
		t.Fatalf("unban count = %d, want 1", w.count("unbanChatMember"))
	}
	if !w.said("加入本群白名单并解除封禁") {
		t.Fatal("whitelist confirmation missing")
	}

	// 明确发给其他机器人的命令不能被本机器人执行。
	w.sayAs(pwG1, pwAdmin, "/whitelist@OtherBot 123456789")
	if slices.Contains(w.st.Settings(pwG1).Whitelist, int64(123456789)) || w.count("unbanChatMember") != 1 {
		t.Fatal("command addressed to another bot was executed")
	}
	w.svc.HandleUpdate(context.Background(), tg.Update{Message: &tg.Message{
		Chat:    tg.Chat{ID: pwG1, Type: "supergroup"},
		From:    &tg.User{ID: pwAdmin, FirstName: "管"},
		Caption: "/whitelist@OtherBot 123456790",
	}})
	if slices.Contains(w.st.Settings(pwG1).Whitelist, int64(123456790)) {
		t.Fatal("caption command addressed to another bot was executed")
	}

	// 普通成员不能修改白名单。
	stranger := int64(987654321)
	w.setMember(pwG1, tg.ChatMember{Status: "member", User: tg.User{ID: stranger, FirstName: "路人"}})
	beforeUnbans := w.count("unbanChatMember")
	w.sayAs(pwG1, stranger, "/whitelist 123456789")
	if slices.Contains(w.st.Settings(pwG1).Whitelist, int64(123456789)) || w.count("unbanChatMember") != beforeUnbans {
		t.Fatal("ordinary member changed the whitelist")
	}

	// 白名单成员重新加入时跳过验证和资料检查。
	joined := tg.User{ID: pwTarget, FirstName: "路人"}
	w.setMember(pwG1, tg.ChatMember{Status: "member", User: joined})
	w.svc.HandleUpdate(context.Background(), tg.Update{ChatMember: &tg.ChatMemberUpdated{
		Chat:          tg.Chat{ID: pwG1, Type: "supergroup"},
		From:          tg.User{ID: pwTarget},
		OldChatMember: tg.ChatMember{Status: "left", User: joined},
		NewChatMember: tg.ChatMember{Status: "member", User: joined},
	}})
	if _, ok := w.st.PendingVerify(pwG1, pwTarget); ok {
		t.Fatal("whitelisted member started verification")
	}
	if w.count("restrictChatMember") != 0 {
		t.Fatal("whitelisted member was restricted")
	}
	if !w.said("欢迎白名单新人") {
		t.Fatalf("welcome missing: %v", w.sent)
	}

	w.sayAs(pwG1, pwAdmin, "/unwhitelist "+itoa(pwTarget))
	if slices.Contains(w.st.Settings(pwG1).Whitelist, pwTarget) {
		t.Fatalf("whitelist after removal = %v", w.st.Settings(pwG1).Whitelist)
	}

	// 关键词形式不带 /，执行后自动删除管理员发送的指令消息。
	deletesBefore := w.count("deleteMessage")
	w.sayAs(pwG1, pwAdmin, "NEXbotSave "+itoa(pwTarget))
	if !slices.Contains(w.st.Settings(pwG1).Whitelist, pwTarget) {
		t.Fatalf("keyword whitelist failed = %v", w.st.Settings(pwG1).Whitelist)
	}
	if w.count("deleteMessage") != deletesBefore+1 {
		t.Fatalf("keyword command not auto-deleted: %d", w.count("deleteMessage")-deletesBefore)
	}
	// 普通成员发关键词不会加白名单。
	w.sayAs(pwG1, stranger, "NEXbotSave 123456791")
	if slices.Contains(w.st.Settings(pwG1).Whitelist, int64(123456791)) {
		t.Fatal("ordinary member keyword added whitelist")
	}
}

func TestWhitelistedJoinRequestAutoApproves(t *testing.T) {
	w := newPWWorld(t)
	w.settings(pwG1, func(s *model.Settings) {
		s.Whitelist = []int64{pwTarget}
		s.JoinRequestScreening = model.JoinRequestScreening{Enabled: true, CheckNickname: true}
	})
	w.svc.HandleUpdate(context.Background(), tg.Update{ChatJoinRequest: &tg.ChatJoinRequest{
		Chat: tg.Chat{ID: pwG1, Type: "supergroup", Title: "测试群"},
		From: tg.User{ID: pwTarget, FirstName: "路人"},
		Date: time.Now().Unix(),
	}})
	if w.count("approveChatJoinRequest") != 1 {
		t.Fatalf("approveChatJoinRequest = %d, want 1", w.count("approveChatJoinRequest"))
	}
	if w.jevCount() != 0 {
		t.Fatal("whitelisted join request was screened")
	}
	if !w.said("已自动通过入群申请") {
		t.Fatalf("approval notice missing: %v", w.sent)
	}
}

func TestVerificationBanLogsReasonWithoutGroupBanNotice(t *testing.T) {
	w := newPWWorld(t)
	w.pendingVerify(pwG1, "kick", &model.Penalty{Action: model.PenaltyBan}, model.FullPermissions(), false, 0)
	w.svc.Expire(context.Background())
	if w.count("banChatMember") != 1 || w.count("unbanChatMember") != 0 {
		t.Fatalf("ban=%d unban=%d", w.count("banChatMember"), w.count("unbanChatMember"))
	}
	for _, text := range w.sent {
		if strings.Contains(text, "/whitelist") || strings.Contains(text, "封禁原因（点按展开）") {
			t.Fatalf("verification ban sent group ban notice: %q", text)
		}
	}
	detail := w.logDetail(pwG1, "punished_ban")
	if !strings.Contains(detail, "入群验证超时未完成") || !strings.Contains(detail, "算术题") {
		t.Fatalf("ban log detail = %q", detail)
	}
}

func TestVerificationFailureResultSentPrivately(t *testing.T) {
	w := newPWWorld(t)
	w.svc.miniBase = "https://mini.example.org"
	w.settings(pwG1, func(s *model.Settings) { s.RevivalEnabled = true })
	v := w.pendingVerify(pwG1, "kick", &model.Penalty{Action: model.PenaltyBan}, model.FullPermissions(), false, 0)
	v.VerifyBot = pwBot
	if err := w.st.PutVerify(v); err != nil {
		t.Fatal(err)
	}
	w.svc.Expire(context.Background())
	found := false
	for i, chatID := range w.sentChats {
		text := w.sent[i]
		if chatID == pwG1 && strings.Contains(text, "验证未通过") {
			t.Fatalf("verification failure leaked to group: %q", text)
		}
		if chatID == pwTarget && strings.Contains(text, "验证未通过") {
			found = true
			if !strings.Contains(text, "验证原因：入群验证超时未完成（验证方式：算术题）") {
				t.Fatalf("private failure reason missing: %q", text)
			}
			if !strings.Contains(text, "私聊发送 /revive 查看受限群聊") {
				t.Fatalf("private revive instructions missing: %q", text)
			}
		}
	}
	if !found {
		t.Fatalf("private failure result missing: chats=%v sent=%v", w.sentChats, w.sent)
	}
}

func TestVerificationKickResultSentPrivately(t *testing.T) {
	w := newPWWorld(t)
	w.pendingVerify(pwG1, "kick", nil, model.FullPermissions(), false, 0)
	w.svc.Expire(context.Background())
	found := false
	for i, chatID := range w.sentChats {
		text := w.sent[i]
		if chatID == pwG1 && strings.Contains(text, "验证未通过") {
			t.Fatalf("verification kick result leaked to group: %q", text)
		}
		if chatID == pwTarget && strings.Contains(text, "验证未通过，已移出群。可以再次加入。") {
			found = true
		}
	}
	if !found {
		t.Fatalf("private kick result missing: chats=%v sent=%v", w.sentChats, w.sent)
	}
}

func TestReviveQueryShowsVerificationBanReason(t *testing.T) {
	w := newPWWorld(t)
	w.settings(pwG1, func(s *model.Settings) { s.RevivalEnabled = true })
	now := time.Now()
	v := model.Verification{
		ID: "wl-ban-1", ChatID: pwG1, UserID: pwTarget, Type: "turnstile", Status: "timeout",
		RecoveryBot: pwBot, RecoveryKind: "ban", RecoveryBanAt: now.Unix(),
		RecoveryExpires: now.Add(24 * time.Hour).Unix(), VerifyBot: pwBot,
		FailPenalty: &model.Penalty{Action: model.PenaltyBan},
		PriorKnown:  true, AppliedUntil: now.Add(time.Hour).Unix(),
	}
	if err := w.st.PutVerify(v); err != nil {
		t.Fatal(err)
	}
	w.setMember(pwG1, tg.ChatMember{Status: "kicked", User: tg.User{ID: pwTarget, FirstName: "路人"}})
	w.svc.showRevival(context.Background(), pwTarget)
	if len(w.sentChats) == 0 || w.sentChats[len(w.sentChats)-1] != pwTarget {
		t.Fatalf("revive query sent to %v, want private %d", w.sentChats, pwTarget)
	}
	if !w.said("封禁原因：入群验证超时未完成（验证方式：人机验证）") {
		t.Fatalf("revive query missing reason: %v", w.sent)
	}
}

func TestAdminBanDoesNotSendWhitelistNotice(t *testing.T) {
	w := newPWWorld(t)
	if err := w.svc.Ban(context.Background(), pwAdmin, pwG1, pwTarget); err != nil {
		t.Fatal(err)
	}
	if w.count("banChatMember") != 1 {
		t.Fatalf("ban count = %d, want 1", w.count("banChatMember"))
	}
	if w.said("/whitelist") || w.said("封禁原因（点按展开）") {
		t.Fatalf("admin ban sent whitelist ban notice: %v", w.sent)
	}
}

func TestBanNoticeOnPenaltyBan(t *testing.T) {
	w := newPWWorld(t)
	w.settings(pwG1, func(s *model.Settings) { s.Cleanup.Rules = 30 })
	chat, ok := w.st.Chat(pwG1)
	if !ok {
		t.Fatal("missing chat")
	}
	result := w.svc.penalize(context.Background(), chat, pwTarget, 0,
		verdict{action: "ban"}, "反垃圾：链接")
	if result != "ban" || w.count("banChatMember") != 1 {
		t.Fatalf("result=%q bans=%d", result, w.count("banChatMember"))
	}
	if !w.said("反垃圾：链接") || !w.said("<code>NEXbotSave "+itoa(pwTarget)+"</code>") {
		t.Fatalf("ban notice missing: %v", w.sent)
	}
	now := time.Now()
	scheduled := false
	for _, task := range w.st.DueMessageDeletions(now.Add(2 * time.Minute)) {
		if task.ChatID == pwG1 && task.DueAt.After(now.Add(20*time.Second)) && task.DueAt.Before(now.Add(45*time.Second)) {
			scheduled = true
		}
	}
	if !scheduled {
		t.Fatal("ban notice auto deletion is not about 30 seconds")
	}
}

func TestBanNoticeDoesNotLeakRulePattern(t *testing.T) {
	w := newPWWorld(t)
	chat, ok := w.st.Chat(pwG1)
	if !ok {
		t.Fatal("missing chat")
	}
	result := w.svc.penalize(context.Background(), chat, pwTarget, 0,
		verdict{action: "ban"}, "命中关键词「敏感引流词」 rule_id=r1 source=direct")
	if result != "ban" {
		t.Fatalf("result=%q", result)
	}
	if w.said("敏感引流词") || w.said("rule_id") {
		t.Fatalf("internal rule details leaked to group: %v", w.sent)
	}
	if !w.said("发言或资料违反本群审核规则") {
		t.Fatalf("sanitized reason missing: %v", w.sent)
	}
}

func TestWhitelistReleasesPendingVerification(t *testing.T) {
	w := newPWWorld(t)
	grantInvite(t, w)
	w.pendingVerify(pwG1, "kick", &model.Penalty{Action: model.PenaltyBan}, model.FullPermissions(), false, 0)
	w.sayAs(pwG1, pwAdmin, "/whitelist "+itoa(pwTarget))
	if _, ok := w.st.PendingVerify(pwG1, pwTarget); ok {
		t.Fatal("pending verification remains after whitelist add")
	}
	v, ok := w.st.Verify("pwv-kick")
	if !ok || v.Status != "passed" {
		t.Fatalf("verification status = %+v ok=%v", v, ok)
	}
	w.svc.Expire(context.Background())
	if w.count("banChatMember") != 0 {
		t.Fatalf("whitelisted pending verification was banned: %d", w.count("banChatMember"))
	}
}

func TestWhitelistReplyAutoDeletesAfter30Seconds(t *testing.T) {
	w := newPWWorld(t)
	grantInvite(t, w)
	w.sayAs(pwG1, pwAdmin, "NEXbotSave "+itoa(pwTarget))
	now := time.Now()
	scheduled := false
	for _, task := range w.st.DueMessageDeletions(now.Add(2 * time.Minute)) {
		if task.ChatID == pwG1 && task.DueAt.After(now.Add(20*time.Second)) && task.DueAt.Before(now.Add(45*time.Second)) {
			scheduled = true
		}
	}
	if !scheduled {
		t.Fatal("whitelist reply was not scheduled for 30s auto deletion")
	}
}

func TestWhitelistReleasesRestoringVerification(t *testing.T) {
	w := newPWWorld(t)
	w.settings(pwG1, func(s *model.Settings) {
		s.Whitelist = []int64{pwTarget}
	})
	until := time.Now().Add(time.Hour).Unix()
	w.lock(pwG1, until)
	if err := w.st.PutVerify(model.Verification{
		ID: "wl-restore", ChatID: pwG1, UserID: pwTarget, Type: "math",
		Status: verifyRestoreWaiting, VerifyBot: pwBot, PriorKnown: true,
		AppliedUntil: until, MaxAttempts: 3,
	}); err != nil {
		t.Fatal(err)
	}
	joined := tg.User{ID: pwTarget, FirstName: "路人"}
	w.svc.HandleUpdate(context.Background(), tg.Update{ChatMember: &tg.ChatMemberUpdated{
		Chat:          tg.Chat{ID: pwG1, Type: "supergroup"},
		From:          tg.User{ID: pwTarget},
		OldChatMember: tg.ChatMember{Status: "left", User: joined},
		NewChatMember: tg.ChatMember{Status: "member", User: joined},
	}})
	got, ok := w.st.Verify("wl-restore")
	if !ok || got.Status != "passed" || got.RecoveryBlocked {
		t.Fatalf("restoring verification not released: %+v ok=%v", got, ok)
	}
}

func TestWhitelistRespectsControlAccess(t *testing.T) {
	w := newPWWorld(t)
	grantInvite(t, w)
	w.settings(pwG1, func(s *model.Settings) { s.ControlAccess = "creator" })
	w.sayAs(pwG1, pwAdmin, "/whitelist "+itoa(pwTarget))
	if slices.Contains(w.st.Settings(pwG1).Whitelist, pwTarget) {
		t.Fatalf("whitelist changed under creator-only control: %v", w.st.Settings(pwG1).Whitelist)
	}
	if !w.said("当前控制权限不允许") {
		t.Fatalf("control access error missing: %v", w.sent)
	}
}

func TestWhitelistedJoinStillAppliesNewMemberRestriction(t *testing.T) {
	w := newPWWorld(t)
	w.settings(pwG1, func(s *model.Settings) {
		s.Whitelist = []int64{pwTarget}
		s.NewMemberRestriction = &model.NewMemberRestriction{Enabled: true, Minutes: 5}
		s.VerifyEnabled = true
		s.VerifyType = "math"
	})
	joined := tg.User{ID: pwTarget, FirstName: "路人"}
	w.setMember(pwG1, tg.ChatMember{Status: "member", User: joined})
	w.svc.HandleUpdate(context.Background(), tg.Update{ChatMember: &tg.ChatMemberUpdated{
		Chat:          tg.Chat{ID: pwG1, Type: "supergroup"},
		From:          tg.User{ID: pwTarget},
		OldChatMember: tg.ChatMember{Status: "left", User: joined},
		NewChatMember: tg.ChatMember{Status: "member", User: joined},
	}})
	if w.count("restrictChatMember") != 1 {
		t.Fatalf("new member restriction not applied: %d", w.count("restrictChatMember"))
	}
	if _, ok := w.st.PendingVerify(pwG1, pwTarget); ok {
		t.Fatal("whitelisted member started verification")
	}
}

func grantInvite(t *testing.T, w *pwWorld) {
	t.Helper()
	w.setMember(pwG1, tg.ChatMember{
		Status: "administrator", User: tg.User{ID: pwAdmin, FirstName: "管"},
		CanManageChat: true, CanDeleteMessages: true, CanRestrictMembers: true, CanInviteUsers: true,
	})
}

func TestRevivalBanResultGoesToPrivateChat(t *testing.T) {
	w := newPWWorld(t)
	w.svc.sendRevivalResult(context.Background(), model.Verification{
		ChatID: pwG1, UserID: pwTarget, RecoveryKind: "ban",
	}, "已解除本次验证封禁，请通过原群链接重新加入。")
	if len(w.sentChats) != 1 || w.sentChats[0] != pwTarget {
		t.Fatalf("ban revival result sent to %v, want private %d", w.sentChats, pwTarget)
	}
	if !w.said("已解除本次验证封禁") || !w.said("测试群") {
		t.Fatalf("ban revival message = %v", w.sent)
	}
	w.svc.sendRevivalResult(context.Background(), model.Verification{
		ChatID: pwG1, UserID: pwTarget, RecoveryKind: "mute",
	}, "已解除本次验证禁言。")
	if len(w.sentChats) != 2 || w.sentChats[1] != pwG1 {
		t.Fatalf("mute revival result sent to %v, want group %d", w.sentChats, pwG1)
	}
}

func TestWhitelistedJoinReappliesNewMemberMuteWhenTelegramReportsMember(t *testing.T) {
	w := newPWWorld(t)
	w.settings(pwG1, func(s *model.Settings) {
		s.Whitelist = []int64{pwTarget}
		s.NewMemberRestriction = &model.NewMemberRestriction{Enabled: true, Minutes: 5}
	})
	oldUntil := time.Now().Add(time.Hour).Unix()
	w.lock(pwG1, oldUntil)
	const id = "wl-member-restore"
	if err := w.st.PutVerify(model.Verification{
		ID: id, ChatID: pwG1, UserID: pwTarget, Type: "math",
		Status: verifyRestoreWaiting, VerifyBot: pwBot, PriorKnown: true,
		PriorPerms: model.FullPermissions(), AppliedUntil: oldUntil, MaxAttempts: 3,
	}); err != nil {
		t.Fatal(err)
	}
	w.failGet[pwTarget] = true
	joinedAt := time.Now().Unix()
	joined := tg.User{ID: pwTarget, FirstName: "路人"}
	w.svc.HandleUpdate(context.Background(), tg.Update{ChatMember: &tg.ChatMemberUpdated{
		Chat:          tg.Chat{ID: pwG1, Type: "supergroup"},
		From:          joined,
		Date:          joinedAt,
		OldChatMember: tg.ChatMember{Status: "left", User: joined},
		NewChatMember: tg.ChatMember{Status: "member", User: joined},
	}})
	pending, ok := w.st.Verify(id)
	if !ok || pending.Status != verifyRestoreWaiting || !pending.PriorRestricted ||
		pending.PriorPerms != model.ClosedPermissions() || !pending.NewMemberMuted {
		t.Fatalf("new member restriction not merged into restoring record: %+v ok=%v", pending, ok)
	}
	wantUntil := joinedAt + 5*60
	if pending.PriorUntil != wantUntil {
		t.Fatalf("pending mute until = %d, want %d", pending.PriorUntil, wantUntil)
	}

	// Telegram already reports a plain member when the restore retry runs; the
	// merged new-member mute must still be applied.
	w.setMember(pwG1, tg.ChatMember{Status: "member", User: joined})
	w.failGet[pwTarget] = false
	if err := w.svc.retryVerifyRestore(context.Background(), pending, 0); err != nil {
		t.Fatalf("restore retry failed: %v", err)
	}
	done, _ := w.st.Verify(id)
	if done.Status != "passed" {
		t.Fatalf("verification status = %q", done.Status)
	}
	member, err := w.svc.tg.GetChatMember(context.Background(), pwG1, pwTarget)
	if err != nil || member.Status != "restricted" || member.UntilDate != wantUntil || permsOfMember(member) != model.ClosedPermissions() {
		t.Fatalf("new member mute not applied after restore retry: %+v err=%v", member, err)
	}
	lock, ok := w.st.MuteLock(pwG1, pwTarget)
	if !ok || !lock.NewMember || lock.AppliedUntil != wantUntil {
		t.Fatalf("mute lock = %+v ok=%v", lock, ok)
	}
}

func TestRevivalBanPrivateFailureStoresNotice(t *testing.T) {
	w := newPWWorld(t)
	v := model.Verification{
		ID: "revive-notice", ChatID: pwG1, UserID: pwTarget, Type: "math",
		Status: "timeout", RecoveryKind: "ban", RecoveryBot: pwBot,
	}
	if err := w.st.PutVerify(v); err != nil {
		t.Fatal(err)
	}
	w.failSend = true
	w.svc.sendRevivalResult(context.Background(), v, "已解除本次验证封禁，请通过原群链接重新加入。")
	saved, ok := w.st.Verify(v.ID)
	if !ok || !strings.Contains(saved.PrivateNotice, "已通过复活挑战") ||
		!strings.Contains(saved.PrivateNotice, "已解除本次验证封禁") {
		t.Fatalf("revival private failure notice not saved: %+v ok=%v", saved, ok)
	}
	w.failSend = false
	w.svc.flushPrivateVerifyNotices(context.Background(), pwTarget)
	if !w.said("已解除本次验证封禁") {
		t.Fatalf("stored revival notice not delivered: %v", w.sent)
	}
	cleared, _ := w.st.Verify(v.ID)
	if cleared.PrivateNotice != "" {
		t.Fatalf("revival notice not cleared after delivery: %q", cleared.PrivateNotice)
	}
}

func TestWhitelistClearsStaleFailureNotice(t *testing.T) {
	w := newPWWorld(t)
	grantInvite(t, w)
	w.setMember(pwG1, tg.ChatMember{Status: "kicked", User: tg.User{ID: pwTarget, FirstName: "路人"}})
	v := model.Verification{
		ID: "old-fail-notice", ChatID: pwG1, UserID: pwTarget, Type: "math", Status: "failed",
		VerifyBot: pwBot, FailPenalty: &model.Penalty{Action: model.PenaltyBan},
		RecoveryBot: pwBot, RecoveryKind: "ban", RecoveryBanAt: time.Now().Unix(),
		RecoveryExpires: time.Now().Add(24 * time.Hour).Unix(),
		PriorKnown:      true, AppliedUntil: time.Now().Add(time.Hour).Unix(),
		PrivateNotice: "验证未通过，已移出群并封禁。",
	}
	if err := w.st.PutVerify(v); err != nil {
		t.Fatal(err)
	}
	w.sayAs(pwG1, pwAdmin, "/whitelist "+itoa(pwTarget))
	got, ok := w.st.Verify(v.ID)
	if !ok || !got.RecoveryBlocked || got.PrivateNotice != "" {
		t.Fatalf("whitelist did not clear stale notice: %+v ok=%v", got, ok)
	}
	before := len(w.sent)
	w.svc.flushPrivateVerifyNotices(context.Background(), pwTarget)
	if len(w.sent) != before || w.said("验证未通过") {
		t.Fatalf("stale failure notice was delivered after whitelist: %v", w.sent)
	}
}

func TestWhitelistDeleteFailureSchedulesRetry(t *testing.T) {
	w := newPWWorld(t)
	grantInvite(t, w)
	w.fail["deleteMessage"] = true
	w.sayAs(pwG1, pwAdmin, "/whitelist "+itoa(pwTarget))
	if w.count("deleteMessage!failed") != 1 {
		t.Fatalf("delete failure calls = %d", w.count("deleteMessage!failed"))
	}
	found := false
	for _, task := range w.st.DueMessageDeletions(time.Now().Add(time.Second)) {
		if task.ChatID == pwG1 && task.MessageID == 55 {
			found = true
		}
	}
	if !found {
		t.Fatal("failed whitelist command delete was not scheduled for cleanup retry")
	}
}
