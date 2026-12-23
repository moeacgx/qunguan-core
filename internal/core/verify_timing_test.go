package core

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

func TestVerifyEntryAndPrivateTimeoutsSeparate(t *testing.T) {
	w := newPWWorld(t)
	w.settings(pwG1, func(s *model.Settings) {
		s.VerifyEnabled = true
		s.VerifyType = "math"
		s.VerifyEntrySec = 60
		s.VerifyTimeoutSec = 120
	})
	user := tg.User{ID: pwTarget, FirstName: "路人"}
	w.setMember(pwG1, tg.ChatMember{Status: "member", User: user})
	w.svc.HandleUpdate(context.Background(), tg.Update{ChatMember: &tg.ChatMemberUpdated{
		Chat:          tg.Chat{ID: pwG1, Type: "supergroup"},
		From:          user,
		OldChatMember: tg.ChatMember{Status: "left", User: user},
		NewChatMember: tg.ChatMember{Status: "member", User: user},
	}})
	v, ok := w.st.PendingVerify(pwG1, pwTarget)
	if !ok {
		t.Fatal("verification not started")
	}
	if v.TimeoutSec != 120 {
		t.Fatalf("private timeout = %d, want 120", v.TimeoutSec)
	}
	if rem := time.Until(v.ExpiresAt); rem < 50*time.Second || rem > 65*time.Second {
		t.Fatalf("group entry deadline = %s, want about 60s", rem)
	}
	foundEntry := false
	for i, chatID := range w.sentChats {
		if chatID == pwG1 && strings.Contains(w.sent[i], "点击下方按钮进入私聊验证") &&
			(strings.Contains(w.sent[i], "请在 60 秒内") || strings.Contains(w.sent[i], "请在 59 秒内")) {
			foundEntry = true
		}
	}
	if !foundEntry {
		t.Fatalf("group entry message did not show 60s: %v", w.sent)
	}

	privateChat := tg.Chat{ID: pwTarget, Type: "private"}
	w.svc.HandleUpdate(context.Background(), tg.Update{Message: &tg.Message{
		MessageID: 1, From: &tg.User{ID: pwTarget, FirstName: "路人"}, Chat: privateChat,
		Text: "/start vf_" + v.ID,
	}})
	cur, ok := w.st.PendingVerify(pwG1, pwTarget)
	if !ok {
		t.Fatal("verification disappeared after opening private chat")
	}
	if !cur.ExpiresAt.After(v.ExpiresAt) {
		t.Fatalf("private verification deadline %s did not extend past entry deadline %s", cur.ExpiresAt, v.ExpiresAt)
	}
	if rem := time.Until(cur.ExpiresAt); rem < 110*time.Second || rem > 125*time.Second {
		t.Fatalf("private verification deadline = %s, want about 120s", rem)
	}
}

func TestPrivateVerifyTimeoutUsesConfiguredValue(t *testing.T) {
	for _, tc := range []struct {
		in, want int
	}{{0, 60}, {60, 60}, {120, 120}, {300, 300}} {
		if got := privateVerifyTimeoutSec(model.Verification{TimeoutSec: tc.in}); got != tc.want {
			t.Fatalf("privateVerifyTimeoutSec(%d) = %d, want %d", tc.in, got, tc.want)
		}
	}
	if got := verifyEntryTimeoutSec(model.Settings{VerifyTimeoutSec: 300}); got != 60 {
		t.Fatalf("entry timeout without VerifyEntrySec = %d, want 60", got)
	}
	if got := verifyEntryTimeoutSec(model.Settings{VerifyEntrySec: 120, VerifyTimeoutSec: 300}); got != 120 {
		t.Fatalf("entry timeout with configured value = %d, want 120", got)
	}
}

func TestVerifyEntryDefaultsAndCloneSummary(t *testing.T) {
	w := newPWWorld(t)
	if got := w.svc.GetGlobalDefaults().VerifyEntrySec; got != 60 {
		t.Fatalf("default global VerifyEntrySec = %d, want 60", got)
	}
	if err := w.svc.PutGlobalDefaults(model.GlobalDefaults{
		VerifyType: "math", VerifyTimeoutSec: 60, VerifyFailAction: "kick", VerifyEntrySec: 0,
	}); err != nil {
		t.Fatal(err)
	}
	if got := w.svc.GetGlobalDefaults().VerifyEntrySec; got != 60 {
		t.Fatalf("normalized global VerifyEntrySec = %d, want 60", got)
	}
	err := w.svc.PutGlobalDefaults(model.GlobalDefaults{
		VerifyType: "math", VerifyTimeoutSec: 60, VerifyFailAction: "kick", VerifyEntrySec: 901,
	})
	if err == nil || !strings.Contains(err.Error(), "入口点击时限需在 1 到 900 秒") {
		t.Fatalf("invalid entry timeout error = %v", err)
	}
	if err := w.svc.PutGlobalDefaults(model.GlobalDefaults{
		VerifyType: "math", VerifyTimeoutSec: 60, VerifyFailAction: "kick", VerifyEntrySec: 120,
	}); err != nil {
		t.Fatal(err)
	}
	if got := w.svc.GetGlobalDefaults().VerifyEntrySec; got != 120 {
		t.Fatalf("saved global VerifyEntrySec = %d, want 120", got)
	}
	const fresh int64 = -1009988776
	if err := w.st.UpsertChat(model.Chat{ID: fresh, Type: "supergroup", Title: "新群"}); err != nil {
		t.Fatal(err)
	}
	if got := w.st.Settings(fresh).VerifyEntrySec; got != 120 {
		t.Fatalf("new group copied VerifyEntrySec = %d, want 120", got)
	}
	legacy := model.DefaultSettings(-1009988777)
	legacy.VerifyEntrySec = 0
	if err := w.st.PutSettings(legacy); err != nil {
		t.Fatal(err)
	}
	if got := w.st.Settings(legacy.ChatID).VerifyEntrySec; got != 60 {
		t.Fatalf("legacy settings VerifyEntrySec = %d, want 60", got)
	}
	if got := cloneValue(model.Settings{VerifyEntrySec: 120, VerifyTimeoutSec: 300}, "duration"); got != "入口 2 分钟 · 验证 5 分钟" {
		t.Fatalf("clone duration summary = %q", got)
	}
}

func TestVerifyKickUnbanFailureGoesPrivate(t *testing.T) {
	t.Run("private delivery", func(t *testing.T) {
		w := newPWWorld(t)
		w.pendingVerify(pwG1, "kick", nil, model.FullPermissions(), false, 0)
		w.fail["unbanChatMember"] = true
		w.svc.Expire(context.Background())
		if w.count("banChatMember") != 1 || w.count("unbanChatMember!failed") != 1 {
			t.Fatalf("ban=%d unban_failed=%d", w.count("banChatMember"), w.count("unbanChatMember!failed"))
		}
		found := false
		for i, chatID := range w.sentChats {
			if chatID == pwG1 && strings.Contains(w.sent[i], "验证未通过") {
				t.Fatalf("verification kick failure leaked to group: %q", w.sent[i])
			}
			if chatID == pwTarget && strings.Contains(w.sent[i], "解除封禁失败") &&
				strings.Contains(w.sent[i], "请联系群管理员处理") {
				found = true
			}
		}
		if !found {
			t.Fatalf("private unban failure result missing: chats=%v sent=%v", w.sentChats, w.sent)
		}
		if !strings.Contains(w.logDetail(pwG1, "punished_kick"), "已封禁但解除封禁失败") {
			t.Fatalf("modlog detail missing: %q", w.logDetail(pwG1, "punished_kick"))
		}
	})
	t.Run("private delivery failure stores notice", func(t *testing.T) {
		w := newPWWorld(t)
		v := w.pendingVerify(pwG1, "kick", nil, model.FullPermissions(), false, 0)
		w.fail["unbanChatMember"] = true
		w.failSend = true
		w.svc.Expire(context.Background())
		saved, ok := w.st.Verify(v.ID)
		if !ok || !strings.Contains(saved.PrivateNotice, "解除封禁失败") ||
			!strings.Contains(saved.PrivateNotice, "请联系群管理员处理") {
			t.Fatalf("private failure notice not saved: %+v ok=%v", saved, ok)
		}
		if w.said("验证未通过") {
			t.Fatalf("verification failure was sent while private delivery failed: %v", w.sent)
		}
	})
}

func TestPrivateVerifyEntryNearExpiryUsesEnterTime(t *testing.T) {
	w := newPWWorld(t)
	user := tg.User{ID: pwTarget, FirstName: "路人"}
	w.setMember(pwG1, tg.ChatMember{Status: "member", User: user})
	until := time.Now().Add(time.Hour).Unix()
	v := model.Verification{
		ID: "near-expiry", ChatID: pwG1, UserID: pwTarget, Type: "qa", Answer: "2", Prompt: "问题A",
		MaxAttempts: 3, PrivateOnly: true, VerifyBot: pwBot, TimeoutSec: 120,
		Status: "pending", MessageID: 9, ExpiresAt: time.Now().Add(400 * time.Millisecond),
		PriorKnown: true, PriorPerms: model.FullPermissions(), AppliedUntil: until,
	}
	if err := w.st.PutVerify(v); err != nil {
		t.Fatal(err)
	}
	w.sendDelay = 600 * time.Millisecond
	w.svc.HandleUpdate(context.Background(), tg.Update{Message: &tg.Message{
		MessageID: 1, From: &user, Chat: tg.Chat{ID: pwTarget, Type: "private"},
		Text: "/start vf_" + v.ID,
	}})
	cur, ok := w.st.Verify(v.ID)
	if !ok || cur.PrivateMessageID <= 0 {
		t.Fatalf("near-expiry prompt was rejected: %+v ok=%v sent=%v", cur, ok, w.sent)
	}
	if rem := time.Until(cur.ExpiresAt); rem < 110*time.Second || rem > 125*time.Second {
		t.Fatalf("private verification deadline = %s, want about 120s", rem)
	}
}

func TestResumeOldGroupVerificationKeepsTimeout(t *testing.T) {
	t.Run("old in-group verification", func(t *testing.T) {
		w := newPWWorld(t)
		until := time.Now().Add(time.Hour).Unix()
		w.lock(pwG1, until)
		v := model.Verification{
			ID: "legacy-resume", ChatID: pwG1, UserID: pwTarget, Type: "math", Status: "pending",
			PrivateOnly: false, MessageID: 9, TimeoutSec: 180, RecheckAt: time.Now(),
			ExpiresAt: time.Now().Add(-time.Minute), PriorKnown: true, PriorPerms: model.FullPermissions(),
			AppliedUntil: until, MaxAttempts: 3, Answer: "1", Prompt: "1",
		}
		if err := w.st.PutVerify(v); err != nil {
			t.Fatal(err)
		}
		w.svc.resumeChallenge(context.Background(), v, w.st.Settings(pwG1), tg.User{ID: pwTarget, FirstName: "路人"})
		cur, ok := w.st.Verify(v.ID)
		if !ok || !cur.RecheckAt.IsZero() {
			t.Fatalf("verification not resumed: %+v ok=%v", cur, ok)
		}
		if rem := time.Until(cur.ExpiresAt); rem < 170*time.Second || rem > 185*time.Second {
			t.Fatalf("legacy resume timeout = %s, want about 180s", rem)
		}
	})
	t.Run("private-only verification uses entry timeout", func(t *testing.T) {
		w := newPWWorld(t)
		w.settings(pwG1, func(s *model.Settings) {
			s.VerifyEntrySec = 60
			s.VerifyTimeoutSec = 120
		})
		until := time.Now().Add(time.Hour).Unix()
		w.lock(pwG1, until)
		v := model.Verification{
			ID: "private-resume", ChatID: pwG1, UserID: pwTarget, Type: "math", Status: "pending",
			PrivateOnly: true, MessageID: 9, TimeoutSec: 180, RecheckAt: time.Now(),
			ExpiresAt: time.Now().Add(-time.Minute), PriorKnown: true, PriorPerms: model.FullPermissions(),
			AppliedUntil: until, MaxAttempts: 3, Answer: "1", Prompt: "1",
		}
		if err := w.st.PutVerify(v); err != nil {
			t.Fatal(err)
		}
		w.svc.resumeChallenge(context.Background(), v, w.st.Settings(pwG1), tg.User{ID: pwTarget, FirstName: "路人"})
		cur, ok := w.st.Verify(v.ID)
		if !ok || cur.PrivateMessageID != 0 {
			t.Fatalf("private verification not resumed: %+v ok=%v", cur, ok)
		}
		if rem := time.Until(cur.ExpiresAt); rem < 50*time.Second || rem > 65*time.Second {
			t.Fatalf("private-only resume timeout = %s, want about 60s", rem)
		}
	})
}

func TestPrivateNoticesSortedAndFlushedAtMostFive(t *testing.T) {
	w := newPWWorld(t)
	base := time.Now().Add(time.Minute)
	for i := 0; i < 6; i++ {
		id := "pn-" + itoa(int64(i))
		if err := w.st.PutVerify(model.Verification{
			ID: id, ChatID: pwG1, UserID: pwTarget, Type: "math", Status: "failed",
			PrivateNotice: "待补发" + itoa(int64(i)),
			ExpiresAt:     base.Add(time.Duration(i) * time.Minute),
		}); err != nil {
			t.Fatal(err)
		}
	}
	notices := w.st.PrivateNotices(pwTarget)
	if len(notices) != 6 {
		t.Fatalf("private notices = %d", len(notices))
	}
	for i, n := range notices {
		if n.ID != "pn-"+itoa(int64(i)) {
			t.Fatalf("notice order[%d] = %s", i, n.ID)
		}
	}
	w.svc.flushPrivateVerifyNotices(context.Background(), pwTarget)
	if len(w.sent) != 5 {
		t.Fatalf("flushed notices = %d, want 5: %v", len(w.sent), w.sent)
	}
	for i := 0; i < 5; i++ {
		if w.sent[i] != "待补发"+itoa(int64(i)) {
			t.Fatalf("flushed[%d] = %q", i, w.sent[i])
		}
	}
	last, ok := w.st.Verify("pn-5")
	if !ok || last.PrivateNotice == "" {
		t.Fatalf("sixth notice should remain pending: %+v ok=%v", last, ok)
	}
}

func TestPrivateVerifyLinkHandledBeforeFlushingNotices(t *testing.T) {
	w := newPWWorld(t)
	user := tg.User{ID: pwTarget, FirstName: "路人"}
	w.setMember(pwG1, tg.ChatMember{Status: "member", User: user})
	until := time.Now().Add(time.Hour).Unix()
	v := model.Verification{
		ID: "priority", ChatID: pwG1, UserID: pwTarget, Type: "qa", Answer: "2", Prompt: "验证问题A",
		MaxAttempts: 3, PrivateOnly: true, VerifyBot: pwBot, TimeoutSec: 120,
		Status: "pending", MessageID: 9, ExpiresAt: time.Now().Add(time.Minute),
		PriorKnown: true, PriorPerms: model.FullPermissions(), AppliedUntil: until,
	}
	if err := w.st.PutVerify(v); err != nil {
		t.Fatal(err)
	}
	for i, text := range []string{"旧通知A", "旧通知B"} {
		if err := w.st.PutVerify(model.Verification{
			ID: "old-" + itoa(int64(i)), ChatID: pwG1, UserID: pwTarget, Type: "math", Status: "timeout",
			PrivateNotice: text, ExpiresAt: time.Now().Add(time.Duration(i+1) * time.Minute),
		}); err != nil {
			t.Fatal(err)
		}
	}
	w.svc.HandleUpdate(context.Background(), tg.Update{Message: &tg.Message{
		MessageID: 1, From: &user, Chat: tg.Chat{ID: pwTarget, Type: "private"},
		Text: "/start vf_" + v.ID,
	}})
	if len(w.sent) != 3 || !strings.Contains(w.sent[0], "验证问题A") {
		t.Fatalf("verify link prompt was not handled before notices: %v", w.sent)
	}
	if w.sent[1] != "旧通知A" || w.sent[2] != "旧通知B" {
		t.Fatalf("deferred notices order = %v", w.sent)
	}
}

func TestReviveQueryShowsVerificationBanReasonWhenExpiredOrRevivalOff(t *testing.T) {
	t.Run("revival eligibility expired", func(t *testing.T) {
		w := newPWWorld(t)
		w.settings(pwG1, func(s *model.Settings) { s.RevivalEnabled = true })
		now := time.Now()
		v := model.Verification{
			ID: "rev-expired", ChatID: pwG1, UserID: pwTarget, Type: "turnstile", Status: "timeout",
			RecoveryBot: pwBot, RecoveryKind: "ban", RecoveryBanAt: now.Unix(),
			RecoveryExpires: now.Add(-time.Hour).Unix(), VerifyBot: pwBot,
			FailPenalty: &model.Penalty{Action: model.PenaltyBan}, PriorKnown: true,
			AppliedUntil: now.Add(time.Hour).Unix(),
		}
		if err := w.st.PutVerify(v); err != nil {
			t.Fatal(err)
		}
		w.setMember(pwG1, tg.ChatMember{Status: "kicked", User: tg.User{ID: pwTarget, FirstName: "路人"}})
		w.svc.showRevival(context.Background(), pwTarget)
		if !w.said("封禁原因：入群验证超时未完成（验证方式：人机验证）") {
			t.Fatalf("revive query missing reason after expiry: %v", w.sent)
		}
	})
	t.Run("revival disabled still records and shows ban reason", func(t *testing.T) {
		w := newPWWorld(t)
		now := time.Now()
		until := now.Add(time.Hour).Unix()
		v := model.Verification{
			ID: "fallback-ban", ChatID: pwG1, UserID: pwTarget, Type: "math", Status: "failed",
			VerifyBot: pwBot, FailPenalty: &model.Penalty{Action: model.PenaltyBan},
			PriorKnown: true, AppliedUntil: until, ExpiresAt: now,
		}
		if err := w.st.PutVerify(v); err != nil {
			t.Fatal(err)
		}
		oldMember := tg.ChatMember{Status: "restricted", User: tg.User{ID: pwTarget}, UntilDate: until}
		yes := true
		oldMember.IsMember = &yes
		ev := &tg.ChatMemberUpdated{
			Chat: tg.Chat{ID: pwG1, Type: "supergroup"},
			From: tg.User{ID: pwBot, IsBot: true}, Date: now.Unix(),
			OldChatMember: oldMember,
			NewChatMember: tg.ChatMember{Status: "kicked", User: tg.User{ID: pwTarget, FirstName: "路人"}},
		}
		w.svc.confirmVerificationBan(ev)
		got, ok := w.st.Verify(v.ID)
		if !ok || got.RecoveryBanAt != ev.Date {
			t.Fatalf("RecoveryBanAt = %d want %d (ok=%v)", got.RecoveryBanAt, ev.Date, ok)
		}
		w.setMember(pwG1, tg.ChatMember{Status: "kicked", User: tg.User{ID: pwTarget, FirstName: "路人"}})
		w.svc.showRevival(context.Background(), pwTarget)
		if !w.said("封禁原因：入群验证答错次数已用完（验证方式：算术题）") {
			t.Fatalf("revive query missing reason without revival: %v", w.sent)
		}
	})
}

func TestMergeNewMemberMuteIntoRestoreRejectsUnknownPriorAndRollsBack(t *testing.T) {
	t.Run("rejects unknown prior snapshot", func(t *testing.T) {
		w := newPWWorld(t)
		if err := w.st.PutVerify(model.Verification{
			ID: "merge-unknown", ChatID: pwG1, UserID: pwTarget, Type: "math",
			Status: verifyRestoreWaiting, PriorKnown: false,
		}); err != nil {
			t.Fatal(err)
		}
		until := time.Now().Add(5 * time.Minute).Unix()
		if err := w.st.MergeNewMemberMuteIntoRestore("merge-unknown", pwG1, pwTarget, until); err == nil {
			t.Fatal("merge accepted a record without prior snapshot")
		}
		got, _ := w.st.Verify("merge-unknown")
		if got.PriorKnown || got.PriorRestricted || got.PriorPerms != model.ClosedPermissions() ||
			got.PriorUntil != 0 || got.NewMemberMuted {
			t.Fatalf("rejected merge changed record: %+v", got)
		}
		if _, ok := w.st.MuteLock(pwG1, pwTarget); ok {
			t.Fatal("rejected merge created mute lock")
		}
	})
	t.Run("persist failure restores previous lock", func(t *testing.T) {
		w := newPWWorld(t)
		prev := model.MuteLock{AppliedUntil: 123, Permanent: true}
		if err := w.st.SetMuteLock(pwG1, pwTarget, prev); err != nil {
			t.Fatal(err)
		}
		base := model.Verification{
			ID: "merge-fail", ChatID: pwG1, UserID: pwTarget, Type: "math",
			Status: verifyRestoreWaiting, PriorKnown: true, PriorPerms: model.FullPermissions(),
			AppliedUntil: time.Now().Add(time.Hour).Unix(), MaxAttempts: 3,
		}
		if err := w.st.PutVerify(base); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(w.path+".tmp", 0o755); err != nil {
			t.Fatal(err)
		}
		defer os.Remove(w.path + ".tmp")
		if err := w.st.MergeNewMemberMuteIntoRestore(base.ID, pwG1, pwTarget, time.Now().Add(5*time.Minute).Unix()); err == nil {
			t.Fatal("merge succeeded despite persist failure")
		}
		got, _ := w.st.Verify(base.ID)
		if got.PriorRestricted || got.PriorPerms != base.PriorPerms || got.PriorUntil != base.PriorUntil || got.NewMemberMuted {
			t.Fatalf("verification not rolled back: %+v", got)
		}
		lock, ok := w.st.MuteLock(pwG1, pwTarget)
		if !ok || lock != prev {
			t.Fatalf("mute lock not rolled back: %+v ok=%v", lock, ok)
		}
	})
	t.Run("persist failure removes new lock", func(t *testing.T) {
		w := newPWWorld(t)
		base := model.Verification{
			ID: "merge-fail-new", ChatID: pwG1, UserID: pwTarget, Type: "math",
			Status: verifyRestoreWaiting, PriorKnown: true, PriorPerms: model.FullPermissions(),
			AppliedUntil: time.Now().Add(time.Hour).Unix(), MaxAttempts: 3,
		}
		if err := w.st.PutVerify(base); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(w.path+".tmp", 0o755); err != nil {
			t.Fatal(err)
		}
		defer os.Remove(w.path + ".tmp")
		if err := w.st.MergeNewMemberMuteIntoRestore(base.ID, pwG1, pwTarget, time.Now().Add(5*time.Minute).Unix()); err == nil {
			t.Fatal("merge succeeded despite persist failure")
		}
		if _, ok := w.st.MuteLock(pwG1, pwTarget); ok {
			t.Fatal("new mute lock remained after rollback")
		}
		got, _ := w.st.Verify(base.ID)
		if got.PriorRestricted || got.NewMemberMuted {
			t.Fatalf("verification not rolled back: %+v", got)
		}
	})
}

func TestUnreachablePrivateVerificationNoticeIsDeliveredLater(t *testing.T) {
	w := newPWWorld(t)
	v := model.Verification{ID: "pn-1", ChatID: pwG1, UserID: pwTarget, Type: "math", Status: "timeout"}
	if err := w.st.PutVerify(v); err != nil {
		t.Fatal(err)
	}
	w.failSend = true
	if w.svc.sendVerifyResultPrivate(context.Background(), v, "验证未通过，已移出群并封禁。", false) {
		t.Fatal("send should have failed")
	}
	saved, ok := w.st.Verify("pn-1")
	if !ok || !strings.Contains(saved.PrivateNotice, "验证未通过，已移出群并封禁。") {
		t.Fatalf("pending private notice not saved: %+v", saved)
	}
	w.failSend = false
	w.svc.flushPrivateVerifyNotices(context.Background(), pwTarget)
	if !w.said("验证未通过，已移出群并封禁。") {
		t.Fatalf("deferred private notice not delivered: %v", w.sent)
	}
	cleared, _ := w.st.Verify("pn-1")
	if cleared.PrivateNotice != "" {
		t.Fatalf("pending private notice not cleared: %q", cleared.PrivateNotice)
	}
}

func TestWhitelistedJoinKeepsNewMemberMuteAcrossRestoreRetry(t *testing.T) {
	w := newPWWorld(t)
	w.settings(pwG1, func(s *model.Settings) {
		s.Whitelist = []int64{pwTarget}
		s.NewMemberRestriction = &model.NewMemberRestriction{Enabled: true, Minutes: 5}
	})
	oldUntil := time.Now().Add(time.Hour).Unix()
	w.lock(pwG1, oldUntil)
	if err := w.st.PutVerify(model.Verification{
		ID: "wl-mute-restore", ChatID: pwG1, UserID: pwTarget, Type: "math",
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
	pending, ok := w.st.Verify("wl-mute-restore")
	if !ok || pending.Status != verifyRestoreWaiting || !pending.PriorRestricted ||
		pending.PriorPerms != model.ClosedPermissions() || !pending.NewMemberMuted {
		t.Fatalf("new member restriction not merged into restoring record: %+v ok=%v", pending, ok)
	}
	wantUntil := joinedAt + 5*60
	if pending.PriorUntil != wantUntil {
		t.Fatalf("pending mute until = %d, want %d", pending.PriorUntil, wantUntil)
	}
	w.failGet[pwTarget] = false
	if err := w.svc.retryVerifyRestore(context.Background(), pending, 0); err != nil {
		t.Fatalf("restore retry failed: %v", err)
	}
	done, _ := w.st.Verify("wl-mute-restore")
	if done.Status != "passed" {
		t.Fatalf("verification status = %q", done.Status)
	}
	member, err := w.svc.tg.GetChatMember(context.Background(), pwG1, pwTarget)
	if err != nil || member.Status != "restricted" || member.UntilDate != wantUntil || permsOfMember(member) != model.ClosedPermissions() {
		t.Fatalf("new member mute not applied after restore: %+v err=%v", member, err)
	}
	lock, ok := w.st.MuteLock(pwG1, pwTarget)
	if !ok || !lock.NewMember || lock.AppliedUntil != wantUntil {
		t.Fatalf("mute lock = %+v ok=%v", lock, ok)
	}
}
