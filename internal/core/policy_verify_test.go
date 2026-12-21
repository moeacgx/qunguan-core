package core

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

const pwLockUntil = int64(1999999999)

func TestPermanentVerificationLockUsesNoTelegramDeadline(t *testing.T) {
	yes := true
	member := tg.ChatMember{Status: "restricted", IsMember: &yes, UntilDate: 0}
	v := model.Verification{AppliedPermanent: true}
	if !stillOurLock(v, member) {
		t.Fatal("permanent verification lock was not recognized")
	}
	member.UntilDate = 123
	if stillOurLock(v, member) {
		t.Fatal("permanent verification lock accepted a timed restriction")
	}
	member.UntilDate = 0
	if stillOurLock(model.Verification{}, member) {
		t.Fatal("legacy verification without a deadline or permanent marker was recognized")
	}
}

// pendingVerify stores a verification that has just timed out and puts the member
// under exactly the lock the verification applied.
func (w *pwWorld) pendingVerify(chat int64, fail string, pen *model.Penalty, prior model.Permissions, priorRestricted bool, priorUntil int64) model.Verification {
	w.t.Helper()
	until := time.Now().Add(300 * 24 * time.Hour).Unix()
	v := model.Verification{
		ID: "pwv-" + fail, ChatID: chat, UserID: pwTarget, Type: "math", Answer: "5", MaxAttempts: 3,
		ExpiresAt: time.Now().Add(-time.Second), Status: "pending", MessageID: 9, FailAction: fail,
		FailPenalty: pen, PriorPerms: prior, PriorKnown: true, PriorRestricted: priorRestricted,
		PriorUntil: priorUntil, AppliedUntil: until,
	}
	if err := w.st.PutVerify(v); err != nil {
		w.t.Fatal(err)
	}
	w.lock(chat, until)
	return v
}

func (w *pwWorld) lock(chat, until int64) {
	yes := true
	w.setMember(chat, tg.ChatMember{Status: "restricted", User: tg.User{ID: pwTarget}, IsMember: &yes, UntilDate: until})
}

func TestPolicyVerify_FailurePenalties(t *testing.T) {
	t.Run("mute replaces the long lock and keeps the prior permissions for unmute", func(t *testing.T) {
		w := newPWWorld(t)
		prior := model.FullPermissions()
		w.pendingVerify(pwG1, "kick", &model.Penalty{Action: "mute", MuteMinutes: 15}, prior, false, 0)
		w.svc.Expire(context.Background())
		c, ok := w.last("restrictChatMember")
		if !ok {
			t.Fatal("no mute call")
		}
		muteUntilNear(t, c, 15)
		if w.count("banChatMember") != 0 {
			t.Fatal("a mute penalty must not ban")
		}
		lock, known := w.st.MuteLock(pwG1, pwTarget)
		if !known || lock.AppliedUntil != c.Until || lock.PriorPerms != prior {
			t.Fatalf("mute record must carry the prior permissions: %+v known=%v", lock, known)
		}
		if !w.said("禁言 15 分钟") {
			t.Fatal("the group was not told about the mute")
		}
	})
	t.Run("mute keeps an earlier, longer or permanent mute", func(t *testing.T) {
		w := newPWWorld(t)
		w.pendingVerify(pwG1, "kick", &model.Penalty{Action: "mute", MuteMinutes: 15}, model.ClosedPermissions(), true, 0)
		w.svc.Expire(context.Background())
		c, ok := w.last("restrictChatMember")
		if !ok || c.Perms != model.ClosedPermissions() || c.Until != 0 {
			t.Fatalf("a permanent earlier mute must be put back as it was: %+v", c)
		}
	})
	t.Run("zero mute duration applies a permanent mute", func(t *testing.T) {
		w := newPWWorld(t)
		w.pendingVerify(pwG1, "kick", &model.Penalty{Action: "mute", MuteMinutes: 0}, model.FullPermissions(), false, 0)
		w.svc.Expire(context.Background())
		c, ok := w.last("restrictChatMember")
		if !ok || c.Perms != model.ClosedPermissions() || c.Until != 0 {
			t.Fatalf("zero mute duration must omit the Telegram deadline: %+v", c)
		}
		lock, known := w.st.MuteLock(pwG1, pwTarget)
		if !known || !lock.Permanent || lock.AppliedUntil != 0 {
			t.Fatalf("permanent mute record: %+v known=%v", lock, known)
		}
		if !w.said("已永久禁言") {
			t.Fatal("the group was not told about the permanent mute")
		}
	})
	t.Run("kick lets the member come back", func(t *testing.T) {
		w := newPWWorld(t)
		w.pendingVerify(pwG1, "restrict", &model.Penalty{Action: "kick"}, model.FullPermissions(), false, 0)
		w.svc.Expire(context.Background())
		if w.count("banChatMember") != 1 || w.count("unbanChatMember") != 1 {
			t.Fatalf("kick: ban=%d unban=%d", w.count("banChatMember"), w.count("unbanChatMember"))
		}
		if !w.said("可以再次加入") {
			t.Fatal("re-entry not announced")
		}
	})
	t.Run("a failed unban is not announced as re-entry", func(t *testing.T) {
		w := newPWWorld(t)
		w.fail["unbanChatMember"] = true
		w.pendingVerify(pwG1, "kick", &model.Penalty{Action: "kick"}, model.FullPermissions(), false, 0)
		w.svc.Expire(context.Background())
		if w.said("可以再次加入") {
			t.Fatal("told the group the member may rejoin although the unban failed")
		}
		if !w.said("解除封禁失败") || !w.logged(pwG1, "punished_kick") {
			t.Fatal("the failed unban must be reported and logged")
		}
	})
	t.Run("legacy kick with a failed unban is not announced as re-entry either", func(t *testing.T) {
		w := newPWWorld(t)
		w.fail["unbanChatMember"] = true
		w.pendingVerify(pwG1, "kick", nil, model.FullPermissions(), false, 0)
		w.svc.Expire(context.Background())
		if w.said("可以再次加入") {
			t.Fatal("legacy path announced re-entry after a failed unban")
		}
	})
	t.Run("ban keeps the member out", func(t *testing.T) {
		w := newPWWorld(t)
		w.pendingVerify(pwG1, "kick", &model.Penalty{Action: "ban"}, model.FullPermissions(), false, 0)
		w.svc.Expire(context.Background())
		if w.count("banChatMember") != 1 || w.count("unbanChatMember") != 0 {
			t.Fatalf("ban: ban=%d unban=%d", w.count("banChatMember"), w.count("unbanChatMember"))
		}
		if w.said("可以再次加入") {
			t.Fatal("a ban must not say the member can rejoin")
		}
	})
	t.Run("no restrict right on the bot means no punishment", func(t *testing.T) {
		w := newPWWorld(t)
		w.setMember(pwG1, w.botMember(false, true, false))
		w.pendingVerify(pwG1, "kick", &model.Penalty{Action: "ban"}, model.FullPermissions(), false, 0)
		w.svc.Expire(context.Background())
		if n := w.writes(); n != 0 {
			t.Fatalf("wrote %d times without permission", n)
		}
		if !w.logged(pwG1, "skipped_no_bot_permission") {
			t.Fatal("not logged")
		}
	})
	t.Run("an admin who replaced our lock is left alone", func(t *testing.T) {
		w := newPWWorld(t)
		v := w.pendingVerify(pwG1, "kick", &model.Penalty{Action: "ban"}, model.FullPermissions(), false, 0)
		w.lock(pwG1, v.AppliedUntil+12345)
		w.svc.Expire(context.Background())
		if n := w.writes(); n != 0 {
			t.Fatalf("touched a restriction that is not ours: %d writes", n)
		}
	})
	t.Run("failed ban call keeps the verification lock and reports nothing", func(t *testing.T) {
		w := newPWWorld(t)
		w.fail["banChatMember"] = true
		w.pendingVerify(pwG1, "kick", &model.Penalty{Action: "ban"}, model.FullPermissions(), false, 0)
		w.svc.Expire(context.Background())
		if w.said("禁止再次加入") || w.logged(pwG1, "punished_ban") {
			t.Fatal("a failed ban was reported as done")
		}
	})
}

func TestPolicyVerify_PassUsesCurrentGroupPermissions(t *testing.T) {
	w := newPWWorld(t)
	prior := model.FullPermissions()
	v := w.pendingVerify(pwG1, "restrict", nil, prior, false, 0)
	narrow := model.Permissions{CanSendMessages: true, CanSendPhotos: true}
	w.settings(pwG1, func(st *model.Settings) { st.MemberPerms = narrow })

	speak, err := w.svc.restoreVerifyPerms(context.Background(), v)
	if err != nil {
		t.Fatal(err)
	}
	if !speak {
		t.Fatal("current group permissions allow members to speak")
	}
	call, ok := w.last("restrictChatMember")
	if !ok || call.Perms == narrow || call.Until != 0 || !call.Perms.CanManageTopics || !call.Perms.CanChangeInfo {
		t.Fatalf("应移除原验证限制并继承群权限，实际请求 %+v", call)
	}
}

func TestPolicyVerify_InFlightSessionKeepsItsOwnRule(t *testing.T) {
	// A verification that began before the group set a penalty finishes the old way.
	w := newPWWorld(t)
	w.pendingVerify(pwG1, "kick", nil, model.FullPermissions(), false, 0)
	w.settings(pwG1, func(s *model.Settings) { s.Penalties["verify_failure"] = model.Penalty{Action: "ban"} })
	w.svc.Expire(context.Background())
	if w.count("banChatMember") != 1 || w.count("unbanChatMember") != 1 {
		t.Fatalf("old session must kick, not ban: ban=%d unban=%d", w.count("banChatMember"), w.count("unbanChatMember"))
	}
}

func TestPolicyVerify_NewSessionCapturesPenaltyAndIgnoresLaterChanges(t *testing.T) {
	w := newPWWorld(t)
	w.settings(pwG1, func(s *model.Settings) {
		s.VerifyEnabled, s.VerifyType, s.VerifyTimeoutSec = true, "math", 30
		s.Penalties["verify_failure"] = model.Penalty{Action: "mute", MuteMinutes: 20}
	})
	w.svc.HandleUpdate(context.Background(), tg.Update{ChatMember: &tg.ChatMemberUpdated{
		Chat: tg.Chat{ID: pwG1, Type: "supergroup"}, From: tg.User{ID: pwTarget},
		OldChatMember: tg.ChatMember{Status: "left", User: tg.User{ID: pwTarget}},
		NewChatMember: tg.ChatMember{Status: "member", User: tg.User{ID: pwTarget, FirstName: "路人"}},
	}})
	v, ok := w.st.PendingVerify(pwG1, pwTarget)
	if !ok {
		t.Fatalf("verification did not start; calls=%+v", w.calls)
	}
	if v.FailPenalty == nil || v.FailPenalty.Action != "mute" || v.FailPenalty.MuteMinutes != 20 {
		t.Fatalf("explicit penalty not captured: %+v", v.FailPenalty)
	}
	// The group changes its mind; this session still follows what it started with.
	w.settings(pwG1, func(s *model.Settings) { s.Penalties["verify_failure"] = model.Penalty{Action: "ban"} })
	v.ExpiresAt = time.Now().Add(-time.Second)
	if err := w.st.PutVerify(v); err != nil {
		t.Fatal(err)
	}
	w.svc.Expire(context.Background())
	if w.count("banChatMember") != 0 {
		t.Fatal("a later setting changed a session in flight")
	}
	c, _ := w.last("restrictChatMember")
	muteUntilNear(t, c, 20)
}

func TestPolicyVerify_NoPenaltyKeepsTheOldBehaviourForNewSessions(t *testing.T) {
	w := newPWWorld(t)
	w.settings(pwG1, func(s *model.Settings) { s.VerifyEnabled, s.VerifyType = true, "math" })
	w.svc.HandleUpdate(context.Background(), tg.Update{ChatMember: &tg.ChatMemberUpdated{
		Chat: tg.Chat{ID: pwG1, Type: "supergroup"}, From: tg.User{ID: pwTarget},
		OldChatMember: tg.ChatMember{Status: "left", User: tg.User{ID: pwTarget}},
		NewChatMember: tg.ChatMember{Status: "member", User: tg.User{ID: pwTarget, FirstName: "路人"}},
	}})
	v, ok := w.st.PendingVerify(pwG1, pwTarget)
	if !ok || v.FailPenalty != nil || v.FailAction != "kick" {
		t.Fatalf("an unset penalty must stay unset: %+v ok=%v", v, ok)
	}
}

// A state file written before penalties existed: no penalties, no screening, no
// fail_penalty on the verification in flight.
func TestPolicyLegacy_OldStateFileBehavesAsBefore(t *testing.T) {
	w := newPWWorld(t)
	w.settings(pwG1, func(s *model.Settings) { adOn(s); s.Penalties["ad"] = model.Penalty{Action: "ban"} })
	w.pendingVerify(pwG1, "kick", nil, model.FullPermissions(), false, 0)

	// Strip every new field from the saved file, exactly as an old build left it.
	raw, err := os.ReadFile(w.path)
	if err != nil {
		t.Fatal(err)
	}
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for _, s := range doc["settings"].(map[string]any) {
		delete(s.(map[string]any), "penalties")
		delete(s.(map[string]any), "join_request_screening")
	}
	for _, v := range doc["verify"].(map[string]any) {
		delete(v.(map[string]any), "fail_penalty")
	}
	delete(doc, "global_defaults")
	out, _ := json.Marshal(doc)
	if strings.Contains(string(out), "penalties") || strings.Contains(string(out), "fail_penalty") {
		t.Fatal("test file still has new fields")
	}
	if err := os.WriteFile(w.path, out, 0o644); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(w.path)
	if err != nil {
		t.Fatal(err)
	}
	w.st = st
	w.svc = w.newService(st)

	got := st.Settings(pwG1)
	if got.Penalties == nil || len(got.Penalties) != 0 || got.JoinRequestScreening != (model.JoinRequestScreening{}) {
		t.Fatalf("legacy group must read empty penalties and screening off: %+v %+v", got.Penalties, got.JoinRequestScreening)
	}
	if !got.AdEnabled {
		t.Fatal("old fields lost")
	}
	// Old group behaviour: a model mute is the 60 minute mute, not a ban.
	w.setJEV(jevSays("mute"))
	// Another member speaks: the target still has a verification pending.
	w.setMember(pwG1, tg.ChatMember{Status: "member", User: tg.User{ID: pwTarget + 1}})
	w.sayAs(pwG1, pwTarget+1, "买")
	c, ok := w.last("restrictChatMember")
	if !ok || w.count("banChatMember") != 0 {
		t.Fatal("old group did not keep the old mute")
	}
	muteUntilNear(t, c, 60)
	// And the old verification in flight still kicks and allows re-entry.
	v, _ := st.Verify("pwv-kick")
	w.lock(pwG1, v.AppliedUntil)
	w.svc.Expire(context.Background())
	if w.count("banChatMember") != 1 || w.count("unbanChatMember") != 1 {
		t.Fatalf("legacy verification: ban=%d unban=%d", w.count("banChatMember"), w.count("unbanChatMember"))
	}
}
