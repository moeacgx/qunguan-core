package core_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"qunguan/internal/captcha"
	"qunguan/internal/core"
	"qunguan/internal/jev"
	"qunguan/internal/model"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

// These tests exercise the real join, message, and callback handlers.
// Passing, a failed challenge send, or a failed save must not grant FullPermissions.

const (
	v2Bot     int64 = 910000004
	v2G1      int64 = -1004101
	v2G2      int64 = -1004102
	v2Chan    int64 = -1004103
	v2User    int64 = 42011
	v2Other   int64 = 42012
	v2Admin   int64 = 43001
	v2Welcome       = "港务欢迎语一次"
)

var (
	v2Until      = time.Now().Add(2 * time.Hour).Unix()
	v2AdminUntil = v2Until + 3600
)

func TestIssue2PassRestoresPriorNotFull(t *testing.T) {
	svc, st, fake, _ := newIssue2(t)
	prior := model.Permissions{CanSendMessages: true, CanInviteUsers: true}
	seedIssue2(t, st, fake, v2G1, "supergroup", "甲群", widePerms(), "math")
	joinIssue2(t, svc, fake, v2G1, v2Joiner(), "restricted", prior, v2Until)

	replyIssue2(svc, fake, v2G1, v2User, mathAnswer(t, fake, v2G1))
	replyIssue2(svc, fake, v2G1, v2User, mathAnswer(t, fake, v2G1))

	if len(fake.restricts) != 2 {
		t.Fatalf("restricts = %+v", fake.restricts)
	}
	if fake.restricts[0].perms != model.ClosedPermissions() || fake.restricts[0].until != 0 {
		t.Fatalf("close = %+v", fake.restricts[0])
	}
	got := fake.restricts[1]
	if got.perms != prior || got.until != v2Until || got.perms == model.FullPermissions() {
		t.Fatalf("restore = %+v, want prior until %d", got, v2Until)
	}
	if fake.count(v2G1, "可以发言了") != 1 || fake.count(v2G1, v2Welcome) != 1 {
		t.Fatalf("messages = %+v", fake.texts(v2G1))
	}
	if _, ok := st.PendingVerify(v2G1, v2User); ok {
		t.Fatal("still pending after pass")
	}
}

func TestIssue2PassRespectsNarrowerGroup(t *testing.T) {
	svc, st, fake, _ := newIssue2(t)
	start := model.Permissions{CanSendMessages: true, CanSendPhotos: true, CanInviteUsers: true}
	seedIssue2(t, st, fake, v2G1, "supergroup", "甲群", start, "math")
	joinIssue2(t, svc, fake, v2G1, v2Joiner(), "member", model.Permissions{}, 0)
	narrow := model.Permissions{CanSendMessages: true}
	fake.setPerms(v2G1, "supergroup", &narrow)

	replyIssue2(svc, fake, v2G1, v2User, mathAnswer(t, fake, v2G1))

	if len(fake.restricts) != 1 || fake.lifts != 1 || fake.members[v2G1][v2User].Status != "member" {
		t.Fatalf("通过验证后应清除个人例外，限制记录 %+v，解限次数 %d", fake.restricts, fake.lifts)
	}
	if fake.chats[v2G1].Permissions == nil || *fake.chats[v2G1].Permissions != narrow {
		t.Fatal("解限改变了群默认权限")
	}
}

func TestIssue2PassKeepsAdminRestriction(t *testing.T) {
	svc, st, fake, _ := newIssue2(t)
	start := model.Permissions{CanSendMessages: true, CanSendPhotos: true}
	seedIssue2(t, st, fake, v2G1, "supergroup", "甲群", start, "math")
	joinIssue2(t, svc, fake, v2G1, v2Joiner(), "member", model.Permissions{}, 0)
	fake.put(v2G1, tg.ChatMember{Status: "restricted", User: v2Joiner(), UntilDate: v2AdminUntil})

	replyIssue2(svc, fake, v2G1, v2User, mathAnswer(t, fake, v2G1))

	m, err := fake.GetChatMember(context.Background(), v2G1, v2User)
	if err != nil {
		t.Fatal(err)
	}
	if fake.lifts != 0 || m.CanSendMessages || m.CanSendPhotos || m.CanInviteUsers || m.CanSendVideos {
		t.Fatalf("admin close was widened: status %s until %d msgs %v", m.Status, m.UntilDate, m.CanSendMessages)
	}
	if m.UntilDate != 0 && m.UntilDate < v2AdminUntil {
		t.Fatalf("admin until shortened to %d", m.UntilDate)
	}
	if fake.count(v2G1, v2Welcome) != 0 || fake.count(v2G1, "可以发言了") != 0 {
		t.Fatalf("announced success while the admin restriction remains: %v", fake.texts(v2G1))
	}
	for _, r := range fake.restricts {
		if r.perms == model.FullPermissions() {
			t.Fatal("full permissions were granted")
		}
	}
}

func TestIssue2PassRefusesWhenGroupPermsMissing(t *testing.T) {
	svc, st, fake, _ := newIssue2(t)
	prior := model.Permissions{CanSendMessages: true, CanInviteUsers: true}
	seedIssue2(t, st, fake, v2G1, "supergroup", "甲群", widePerms(), "qa")
	joinIssue2(t, svc, fake, v2G1, v2Joiner(), "restricted", prior, v2Until)
	fake.failGetChat = true

	replyIssue2(svc, fake, v2G1, v2User, "Harbor")

	if len(fake.restricts) != 1 || fake.restricts[0].perms != model.ClosedPermissions() {
		t.Fatalf("restricts = %+v", fake.restricts)
	}
	m, err := fake.GetChatMember(context.Background(), v2G1, v2User)
	if err != nil {
		t.Fatal(err)
	}
	if m.CanSendMessages || m.CanInviteUsers {
		t.Fatalf("missing group perms still loosened the member: %+v", m.CanSendMessages)
	}
	if fake.count(v2G1, v2Welcome) != 0 || fake.count(v2G1, "可以发言了") != 0 {
		t.Fatalf("welcomed without a safe restore: %v", fake.texts(v2G1))
	}
}

func TestIssue2MemberWithoutSnapshotDoesNotStart(t *testing.T) {
	svc, st, fake, _ := newIssue2(t)
	seedIssue2(t, st, fake, v2G1, "supergroup", "甲群", widePerms(), "math")
	fake.setPerms(v2G1, "supergroup", nil)
	joinIssue2(t, svc, fake, v2G1, v2Joiner(), "member", model.Permissions{}, 0)

	if len(fake.restricts) != 0 {
		t.Fatalf("started without a prior snapshot: %+v", fake.restricts)
	}
	if _, ok := st.PendingVerify(v2G1, v2User); ok {
		t.Fatal("pending verification without a prior snapshot")
	}
	for _, r := range fake.restricts {
		if r.perms == model.FullPermissions() {
			t.Fatal("full permissions")
		}
	}
}

func TestIssue2RestrictedMemberStartsWhenGroupLookupFails(t *testing.T) {
	svc, st, fake, _ := newIssue2(t)
	prior := model.Permissions{CanSendMessages: true}
	seedIssue2(t, st, fake, v2G1, "supergroup", "甲群", widePerms(), "math")
	fake.failGetChat = true
	joinIssue2(t, svc, fake, v2G1, v2Joiner(), "restricted", prior, v2Until)
	if _, ok := st.PendingVerify(v2G1, v2User); !ok {
		t.Fatal("restricted member should still get a challenge when the group lookup fails")
	}
	if len(fake.restricts) != 1 || fake.restricts[0].perms != model.ClosedPermissions() {
		t.Fatalf("restricts = %+v", fake.restricts)
	}
}

func TestIssue2SendFailureRollsBackPrior(t *testing.T) {
	svc, st, fake, _ := newIssue2(t)
	prior := model.Permissions{CanSendMessages: true, CanInviteUsers: true}
	seedIssue2(t, st, fake, v2G1, "supergroup", "甲群", widePerms(), "math")
	fake.failSend = true
	joinIssue2(t, svc, fake, v2G1, v2Joiner(), "restricted", prior, v2Until)

	if len(fake.restricts) != 2 {
		t.Fatalf("restricts = %+v", fake.restricts)
	}
	got := fake.restricts[1]
	if got.perms != prior || got.until != v2Until || got.perms == model.FullPermissions() {
		t.Fatalf("rollback = %+v", got)
	}
	if _, ok := st.PendingVerify(v2G1, v2User); ok {
		t.Fatal("pending left after send failure")
	}
	if fake.count(v2G1, v2Welcome) != 0 {
		t.Fatal("welcome after send failure")
	}
}

func TestIssue2SaveFailureRollsBackPrior(t *testing.T) {
	svc, st, fake, path := newIssue2(t)
	prior := model.Permissions{CanSendMessages: true, CanInviteUsers: true}
	seedIssue2(t, st, fake, v2G1, "supergroup", "甲群", widePerms(), "math")
	if err := os.Mkdir(path+".tmp", 0o755); err != nil {
		t.Fatal(err)
	}
	joinIssue2(t, svc, fake, v2G1, v2Joiner(), "restricted", prior, v2Until)

	if len(fake.restricts) != 2 {
		t.Fatalf("restricts = %+v", fake.restricts)
	}
	got := fake.restricts[1]
	if got.perms != prior || got.until != v2Until || got.perms == model.FullPermissions() {
		t.Fatalf("rollback = %+v", got)
	}
	st.View(func(state *store.State) {
		for _, v := range state.Verify {
			if v.ChatID == v2G1 && v.UserID == v2User {
				t.Errorf("verification left behind: status %s", v.Status)
			}
		}
	})
	if fake.count(v2G1, v2Welcome) != 0 {
		t.Fatal("welcome after save failure")
	}
}

func TestIssue2Challenges(t *testing.T) {
	t.Run("image", func(t *testing.T) {
		svc, st, fake, _ := newIssue2(t)
		prior := model.Permissions{CanSendMessages: true}
		seedIssue2(t, st, fake, v2G1, "supergroup", "甲群", widePerms(), "image")
		joinIssue2(t, svc, fake, v2G1, v2Joiner(), "restricted", prior, v2Until)
		msg, ok := fake.photo(v2User)
		if !ok {
			t.Fatal("no captcha image")
		}
		code, err := captcha.Decode(msg.photo)
		if err != nil {
			t.Fatal(err)
		}
		replyIssue2(svc, fake, v2G1, v2Other, code)
		if _, ok := st.PendingVerify(v2G1, v2User); !ok {
			t.Fatal("proxy text cleared the challenge")
		}
		replyIssue2(svc, fake, v2G1, v2User, "NOPE")
		v, ok := st.PendingVerify(v2G1, v2User)
		if !ok || v.Attempts != 1 {
			t.Fatalf("wrong image answer: %+v ok %v", v, ok)
		}
		replyIssue2(svc, fake, v2G1, v2User, code)
		assertRestored(t, fake, prior, v2Until)
	})

	t.Run("grid", func(t *testing.T) {
		svc, st, fake, _ := newIssue2(t)
		prior := model.Permissions{CanSendMessages: true, CanInviteUsers: true}
		seedIssue2(t, st, fake, v2G1, "supergroup", "甲群", widePerms(), "grid")
		joinIssue2(t, svc, fake, v2G1, v2Joiner(), "restricted", prior, v2Until)
		msg, ok := fake.challenge(v2G1)
		if !ok {
			t.Fatal("no grid challenge")
		}
		target := between(msg.text, "「", "」")
		if target == "" {
			t.Fatalf("prompt %q", msg.text)
		}
		replyIssue2(svc, fake, v2G1, v2User, target)
		if _, ok := st.PendingVerify(v2G1, v2User); !ok {
			t.Fatal("grid accepted a text answer")
		}
		if fake.count(v2User, "请点选私聊验证消息里的按钮") == 0 {
			t.Fatal("grid text was not rejected")
		}
		var wrong, right string
		for _, b := range msg.buttons() {
			if b.Text == target {
				right = b.CallbackData
			} else if wrong == "" {
				wrong = b.CallbackData
			}
		}
		if right == "" || wrong == "" {
			t.Fatalf("buttons %+v", msg.buttons())
		}
		clickIssue2(svc, fake, v2Other, wrong)
		if _, ok := st.PendingVerify(v2G1, v2User); !ok {
			t.Fatal("proxy click cleared the grid")
		}
		clickIssue2(svc, fake, v2User, wrong)
		if _, ok := st.PendingVerify(v2G1, v2User); !ok {
			t.Fatal("wrong grid click passed")
		}
		clickIssue2(svc, fake, v2User, right)
		assertRestored(t, fake, prior, v2Until)
		if fake.count(v2G1, v2Welcome) != 1 {
			t.Fatalf("welcome %d", fake.count(v2G1, v2Welcome))
		}
	})

	t.Run("math text and button", func(t *testing.T) {
		svc, st, fake, _ := newIssue2(t)
		prior := model.Permissions{CanSendMessages: true}
		seedIssue2(t, st, fake, v2G1, "supergroup", "甲群", widePerms(), "math")
		joinIssue2(t, svc, fake, v2G1, v2Joiner(), "restricted", prior, v2Until)
		msg, ok := fake.challenge(v2G1)
		if !ok {
			t.Fatal("no math challenge")
		}
		ans := mathAnswer(t, fake, v2G1)
		var data string
		for _, b := range msg.buttons() {
			if b.Text == ans {
				data = b.CallbackData
			}
		}
		if data == "" {
			t.Fatalf("answer %s not on %v", ans, msg.buttons())
		}
		replyIssue2(svc, fake, v2G1, v2User, ans)
		assertRestored(t, fake, prior, v2Until)

		svc2, st2, fake2, _ := newIssue2(t)
		seedIssue2(t, st2, fake2, v2G1, "supergroup", "甲群", widePerms(), "math")
		joinIssue2(t, svc2, fake2, v2G1, v2Joiner(), "restricted", prior, v2Until)
		msg, ok = fake2.challenge(v2G1)
		if !ok {
			t.Fatal("no second math challenge")
		}
		ans = mathAnswer(t, fake2, v2G1)
		for _, b := range msg.buttons() {
			if b.Text == ans {
				data = b.CallbackData
			}
		}
		clickIssue2(svc2, fake2, v2User, data)
		assertRestored(t, fake2, prior, v2Until)
	})

	t.Run("qa", func(t *testing.T) {
		svc, st, fake, _ := newIssue2(t)
		prior := model.Permissions{CanSendMessages: true, CanInviteUsers: true}
		seedIssue2(t, st, fake, v2G1, "supergroup", "甲群", widePerms(), "qa")
		joinIssue2(t, svc, fake, v2G1, v2Joiner(), "restricted", prior, v2Until)
		replyIssue2(svc, fake, v2G1, v2User, "不是答案")
		v, ok := st.PendingVerify(v2G1, v2User)
		if !ok || v.Attempts != 1 || len(fake.bans) != 0 {
			t.Fatalf("first wrong: attempts %+v bans %d", v, len(fake.bans))
		}
		replyIssue2(svc, fake, v2G1, v2Other, "harbor")
		if _, ok := st.PendingVerify(v2G1, v2User); !ok {
			t.Fatal("proxy answer passed qa")
		}
		replyIssue2(svc, fake, v2G1, v2User, "harbor")
		assertRestored(t, fake, prior, v2Until)
	})
}

func TestIssue2WrongAndTimeoutDoNotOpen(t *testing.T) {
	t.Run("three wrong kicks", func(t *testing.T) {
		svc, st, fake, _ := newIssue2(t)
		prior := model.Permissions{CanSendMessages: true}
		seedIssue2(t, st, fake, v2G1, "supergroup", "甲群", widePerms(), "qa")
		joinIssue2(t, svc, fake, v2G1, v2Joiner(), "restricted", prior, v2Until)
		for i := 0; i < 3; i++ {
			replyIssue2(svc, fake, v2G1, v2User, "错")
		}
		if len(fake.bans) != 1 || len(fake.unbans) != 1 {
			t.Fatalf("bans %+v unbans %+v", fake.bans, fake.unbans)
		}
		if len(fake.restricts) != 1 || fake.restricts[0].perms == model.FullPermissions() {
			t.Fatalf("restricts %+v", fake.restricts)
		}
		if fake.count(v2G1, v2Welcome) != 0 {
			t.Fatal("welcome after failure")
		}
	})

	t.Run("timeout kicks", func(t *testing.T) {
		svc, st, fake, _ := newIssue2(t)
		prior := model.Permissions{CanSendMessages: true}
		seedIssue2(t, st, fake, v2G1, "supergroup", "甲群", widePerms(), "math")
		joinIssue2(t, svc, fake, v2G1, v2Joiner(), "restricted", prior, v2Until)
		expirePending(t, st, v2G1, v2User)
		svc.Expire(context.Background())
		if len(fake.bans) != 1 || fake.count(v2G1, v2Welcome) != 0 {
			t.Fatalf("bans %d texts %v", len(fake.bans), fake.texts(v2G1))
		}
		if len(fake.restricts) != 1 || fake.restricts[0].perms == model.FullPermissions() {
			t.Fatalf("restricts %+v", fake.restricts)
		}
	})

	t.Run("timeout keeps restriction", func(t *testing.T) {
		svc, st, fake, _ := newIssue2(t)
		prior := model.Permissions{CanSendMessages: true}
		seedIssue2(t, st, fake, v2G1, "supergroup", "甲群", widePerms(), "math")
		stng := st.Settings(v2G1)
		stng.VerifyFailAction = "restrict"
		if err := st.PutSettings(stng); err != nil {
			t.Fatal(err)
		}
		joinIssue2(t, svc, fake, v2G1, v2Joiner(), "restricted", prior, v2Until)
		expirePending(t, st, v2G1, v2User)
		replyIssue2(svc, fake, v2G1, v2User, mathAnswer(t, fake, v2G1))
		if len(fake.bans) != 0 || fake.count(v2G1, v2Welcome) != 0 || fake.count(v2G1, "可以发言了") != 0 {
			t.Fatalf("bans %d texts %v", len(fake.bans), fake.texts(v2G1))
		}
		m, err := fake.GetChatMember(context.Background(), v2G1, v2User)
		if err != nil {
			t.Fatal(err)
		}
		if m.CanSendMessages || len(fake.restricts) != 1 {
			t.Fatalf("timeout opened %+v restricts %+v", m.CanSendMessages, fake.restricts)
		}
	})
}

func TestIssue2ExpiredCallbackCannotReplay(t *testing.T) {
	svc, st, fake, _ := newIssue2(t)
	prior := model.Permissions{CanSendMessages: true, CanInviteUsers: true}
	seedIssue2(t, st, fake, v2G1, "supergroup", "甲群", widePerms(), "math")
	joinIssue2(t, svc, fake, v2G1, v2Joiner(), "restricted", prior, v2Until)
	msg, ok := fake.challenge(v2G1)
	if !ok {
		t.Fatal("no challenge")
	}
	ans := mathAnswer(t, fake, v2G1)
	var data string
	for _, b := range msg.buttons() {
		if b.Text == ans {
			data = b.CallbackData
		}
	}
	expirePending(t, st, v2G1, v2User)
	clickIssue2(svc, fake, v2User, data)
	if len(fake.bans) != 0 {
		t.Fatal("expired callback produced punishment")
	}
	svc.Expire(context.Background())
	if len(fake.bans) != 1 || fake.count(v2G1, v2Welcome) != 0 || fake.count(v2G1, "可以发言了") != 0 {
		t.Fatalf("expired correct answer bans %d texts %v", len(fake.bans), fake.texts(v2G1))
	}
	clickIssue2(svc, fake, v2User, data)
	if len(fake.bans) != 1 {
		t.Fatalf("replay banned again: %+v", fake.bans)
	}
	if len(fake.answers) == 0 || !strings.Contains(fake.answers[len(fake.answers)-1].text, "验证已结束") {
		t.Fatalf("replay answer %+v", fake.answers)
	}
	for _, r := range fake.restricts {
		if r.perms == model.FullPermissions() {
			t.Fatal("expired replay granted full permissions")
		}
	}
}

func TestIssue2DuplicateJoinAndPassDoNotRepeatWelcome(t *testing.T) {
	svc, st, fake, _ := newIssue2(t)
	seedIssue2(t, st, fake, v2G1, "supergroup", "甲群", widePerms(), "math")
	stng := st.Settings(v2G1)
	stng.VerifyEnabled = false
	if err := st.PutSettings(stng); err != nil {
		t.Fatal(err)
	}
	user := v2Joiner()
	joinIssue2(t, svc, fake, v2G1, user, "member", model.Permissions{}, 0)
	svc.HandleUpdate(context.Background(), tg.Update{Message: &tg.Message{
		Chat:           tg.Chat{ID: v2G1, Type: "supergroup", Title: "甲群"},
		NewChatMembers: []tg.User{user},
	}})
	if fake.count(v2G1, v2Welcome) != 1 || len(fake.restricts) != 0 {
		t.Fatalf("welcome %d restricts %+v", fake.count(v2G1, v2Welcome), fake.restricts)
	}

	svc, st, fake, _ = newIssue2(t)
	prior := model.Permissions{CanSendMessages: true}
	seedIssue2(t, st, fake, v2G1, "supergroup", "甲群", widePerms(), "qa")
	joinIssue2(t, svc, fake, v2G1, user, "restricted", prior, v2Until)
	svc.HandleUpdate(context.Background(), tg.Update{Message: &tg.Message{
		Chat: tg.Chat{ID: v2G1, Type: "supergroup"}, NewChatMembers: []tg.User{user},
	}})
	if fake.count(v2G1, "秒内") != 1 {
		t.Fatalf("challenges %d", fake.count(v2G1, "秒内"))
	}
	replyIssue2(svc, fake, v2G1, v2User, "harbor")
	replyIssue2(svc, fake, v2G1, v2User, "harbor")
	if fake.count(v2G1, v2Welcome) != 1 || fake.count(v2G1, "可以发言了") != 1 {
		t.Fatalf("texts %v", fake.texts(v2G1))
	}
	assertRestored(t, fake, prior, v2Until)
}

func TestIssue2TwoChatsStayBound(t *testing.T) {
	svc, st, fake, _ := newIssue2(t)
	prior := model.Permissions{CanSendMessages: true}
	seedIssue2(t, st, fake, v2G1, "supergroup", "甲群", widePerms(), "qa")
	seedIssue2(t, st, fake, v2G2, "supergroup", "乙群", widePerms(), "qa")
	setAnswers(t, st, v2G1, "甲口令")
	setAnswers(t, st, v2G2, "乙口令")
	user := v2Joiner()
	joinIssue2(t, svc, fake, v2G1, user, "restricted", prior, v2Until)
	joinIssue2(t, svc, fake, v2G2, user, "restricted", prior, v2Until)

	replyIssue2(svc, fake, v2G2, v2User, "甲口令")
	if _, ok := st.PendingVerify(v2G1, v2User); !ok {
		t.Fatal("group1 cleared by an answer in group2")
	}
	if _, ok := st.PendingVerify(v2G2, v2User); !ok {
		t.Fatal("wrong answer cleared group2")
	}
	replyIssue2(svc, fake, v2G1, v2Other, "甲口令")
	if _, ok := st.PendingVerify(v2G1, v2User); !ok {
		t.Fatal("proxy cleared group1")
	}
	replyIssue2(svc, fake, v2G2, v2User, "乙口令")
	if _, ok := st.PendingVerify(v2G1, v2User); !ok {
		t.Fatal("group2 pass cleared group1")
	}
	if _, ok := st.PendingVerify(v2G2, v2User); ok {
		t.Fatal("group2 still pending")
	}
	replyIssue2(svc, fake, v2G1, v2User, "甲口令")
	if fake.count(v2G1, v2Welcome) != 1 || fake.count(v2G2, v2Welcome) != 1 {
		t.Fatalf("g1 %d g2 %d", fake.count(v2G1, v2Welcome), fake.count(v2G2, v2Welcome))
	}
	for _, r := range fake.restricts {
		if r.perms == model.FullPermissions() {
			t.Fatalf("full permissions on %d", r.chat)
		}
		if r.perms != model.ClosedPermissions() && (r.perms != prior || r.until != v2Until) {
			t.Fatalf("unexpected restore %+v", r)
		}
	}
}

func TestIssue2ChannelHasNoGroupEntry(t *testing.T) {
	ctx := context.Background()
	svc, st, fake, _ := newIssue2(t)
	seedIssue2(t, st, fake, v2G1, "supergroup", "甲群", widePerms(), "math")
	seedIssue2(t, st, fake, v2Chan, "channel", "频道", model.Permissions{}, "math")
	fake.put(v2G1, v2AdminMember())
	fake.put(v2Chan, v2AdminMember())
	svc.HandleUpdate(ctx, tg.Update{Message: &tg.Message{
		From: &tg.User{ID: v2Admin, FirstName: "管理"},
		Chat: tg.Chat{ID: v2Admin, Type: "private"},
		Text: "/start",
	}})
	home := fake.last(v2Admin)
	clickData(t, svc, home, "sel:"+strconv.FormatInt(v2G1, 10))
	group := fake.last(v2Admin)
	if !hasButton(group, "🤖 进群验证") {
		t.Fatalf("group home missing verify: %s buttons %v", group.text, buttonTexts(group))
	}
	clickData(t, svc, group, "list")
	list := fake.last(v2Admin)
	clickData(t, svc, list, "sel:"+strconv.FormatInt(v2Chan, 10))
	ch := fake.last(v2Admin)
	if !strings.Contains(ch.text, "ID："+strconv.FormatInt(v2Chan, 10)) || strings.Contains(ch.text, "JEV") {
		t.Fatalf("channel home %s", ch.text)
	}
	for _, label := range []string{"进群验证", "进群欢迎", "入群验证", "欢迎语", "昵称检查", "简介检查", "发言检查", "开关群", "群权限", "成员管理", "人数统计", "清理死号"} {
		for _, got := range buttonTexts(ch) {
			if strings.Contains(got, label) {
				t.Fatalf("channel shows %s", got)
			}
		}
	}
	before := len(fake.answers)
	for _, screen := range []string{"verify", "welcome", "profile", "quiz", "speech", "members", "member-stats", "statistics"} {
		clickData(t, svc, ch, "nav:"+strconv.FormatInt(v2Chan, 10)+":"+screen)
	}
	if len(fake.answers) < before+8 {
		t.Fatalf("answers %+v", fake.answers)
	}
	for _, a := range fake.answers[before:] {
		if !strings.Contains(a.text, "频道没有这项群功能") {
			t.Fatalf("channel nav %q", a.text)
		}
	}

	n := len(fake.messages)
	joinIssue2(t, svc, fake, v2Chan, v2Joiner(), "member", model.Permissions{}, 0)
	if len(fake.messages) != n || len(fake.restricts) != 0 || fake.count(v2Chan, v2Welcome) != 0 {
		t.Fatalf("channel join messages %d restricts %+v", len(fake.messages)-n, fake.restricts)
	}
}

func assertRestored(t *testing.T, fake *v2TG, prior model.Permissions, until int64) {
	t.Helper()
	if len(fake.restricts) < 2 {
		t.Fatalf("restricts %+v", fake.restricts)
	}
	got := fake.restricts[len(fake.restricts)-1]
	if got.perms != prior || got.until != until || got.perms == model.FullPermissions() {
		t.Fatalf("restore %+v want %+v until %d", got, prior, until)
	}
}

func expirePending(t *testing.T, st *store.Store, chatID, userID int64) {
	t.Helper()
	v, ok := st.PendingVerify(chatID, userID)
	if !ok {
		t.Fatal("no pending verification")
	}
	v.ExpiresAt = time.Now().Add(-time.Second)
	if err := st.PutVerify(v); err != nil {
		t.Fatal(err)
	}
}

func setAnswers(t *testing.T, st *store.Store, chatID int64, answer string) {
	t.Helper()
	stng := st.Settings(chatID)
	stng.QAQuestion = "口令"
	stng.QAAnswers = []string{answer}
	if err := st.PutSettings(stng); err != nil {
		t.Fatal(err)
	}
}

func mathAnswer(t *testing.T, fake *v2TG, chatID int64) string {
	t.Helper()
	msg, ok := fake.challenge(chatID)
	if !ok {
		t.Fatal("no math prompt")
	}
	m := regexp.MustCompile(`(\d+)\s+([+-])\s+(\d+)\s*=`).FindStringSubmatch(msg.text)
	if m == nil {
		t.Fatalf("prompt %q", msg.text)
	}
	a, _ := strconv.Atoi(m[1])
	b, _ := strconv.Atoi(m[3])
	n := a + b
	if m[2] == "-" {
		n = a - b
	}
	return strconv.Itoa(n)
}

func between(s, left, right string) string {
	i := strings.Index(s, left)
	if i < 0 {
		return ""
	}
	rest := s[i+len(left):]
	j := strings.Index(rest, right)
	if j < 0 {
		return ""
	}
	return rest[:j]
}

func widePerms() model.Permissions {
	return model.Permissions{
		CanSendMessages: true, CanSendAudios: true, CanSendDocuments: true,
		CanSendPhotos: true, CanSendVideos: true, CanSendVideoNotes: true,
		CanSendVoiceNotes: true, CanSendPolls: true, CanSendOtherMessages: true,
		CanAddWebPagePreviews: true, CanInviteUsers: true,
	}
}

func v2Joiner() tg.User { return tg.User{ID: v2User, FirstName: "新成员"} }

func v2AdminMember() tg.ChatMember {
	return tg.ChatMember{
		Status: "administrator", User: tg.User{ID: v2Admin, FirstName: "管理"},
		CanManageChat: true, CanRestrictMembers: true, CanDeleteMessages: true, CanChangeInfo: true,
	}
}

func newIssue2(t *testing.T) (*core.Service, *store.Store, *v2TG, string) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "state.json")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	fake := &v2TG{botID: v2Bot, chats: map[int64]tg.Chat{}, members: map[int64]map[int64]tg.ChatMember{}}
	svc, err := core.New(st, fake, jev.Disabled{}, core.Options{MiniBase: "https://mini.example.org"})
	if err != nil {
		t.Fatal(err)
	}
	return svc, st, fake, path
}

func seedIssue2(t *testing.T, st *store.Store, fake *v2TG, id int64, typ, title string, perms model.Permissions, kind string) {
	t.Helper()
	if err := st.UpsertChat(model.Chat{ID: id, Type: typ, Title: title, BotStatus: "administrator"}); err != nil {
		t.Fatal(err)
	}
	stng := model.DefaultSettings(id)
	stng.VerifyEnabled = true
	stng.VerifyType = kind
	stng.VerifyTimeoutSec = 60
	stng.VerifyFailAction = "kick"
	stng.WelcomeEnabled = true
	stng.WelcomeText = v2Welcome
	stng.QAQuestion = "港务口令是什么"
	stng.QAAnswers = []string{"Harbor"}
	if err := st.PutSettings(stng); err != nil {
		t.Fatal(err)
	}
	fake.setPerms(id, typ, &perms)
	fake.put(id, tg.ChatMember{
		Status: "administrator", User: tg.User{ID: v2Bot, IsBot: true, FirstName: "群管"},
		CanManageChat: true, CanRestrictMembers: true, CanDeleteMessages: true,
	})
}

func joinIssue2(t *testing.T, svc *core.Service, fake *v2TG, chatID int64, user tg.User, status string, perms model.Permissions, until int64) {
	t.Helper()
	joinIssue2Group(t, svc, fake, chatID, user, status, perms, until)
	group := fake.last(chatID)
	buttons := group.buttons()
	if len(buttons) == 0 {
		return
	}
	payload, ok := strings.CutPrefix(buttons[0].URL, "https://t.me/issue2_stub_bot?start=vf_")
	if !ok || payload == "" || len(group.photo) != 0 || strings.Contains(group.text, " = ?") {
		t.Fatal("群内应只提供私聊验证入口")
	}
	issue2Private(t, svc, user.ID, "/start vf_"+payload, 0)
	if fake.privatePrompts == nil {
		fake.privatePrompts = make(map[int64]v2Msg)
	}
	fake.privatePrompts[chatID] = fake.last(user.ID)
}

func joinIssue2Group(t *testing.T, svc *core.Service, fake *v2TG, chatID int64, user tg.User, status string, perms model.Permissions, until int64) {
	t.Helper()
	member := tg.ChatMember{Status: status, User: user, UntilDate: until}
	if status == "restricted" {
		applyPerms(&member, perms, until)
	}
	fake.put(chatID, member)
	ch, ok := fake.chats[chatID]
	if !ok {
		t.Fatal("missing chat")
	}
	svc.HandleUpdate(context.Background(), tg.Update{ChatMember: &tg.ChatMemberUpdated{
		Chat:          tg.Chat{ID: chatID, Type: ch.Type, Title: "聊天"},
		OldChatMember: tg.ChatMember{Status: "left", User: user},
		NewChatMember: member,
	}})
}

func replyIssue2(svc *core.Service, fake *v2TG, chatID, userID int64, text string) {
	prompt, _ := fake.challenge(chatID)
	chat := tg.Chat{ID: userID, Type: "private"}
	svc.HandleUpdate(context.Background(), tg.Update{Message: &tg.Message{
		MessageID: 1, From: &tg.User{ID: userID, FirstName: "成员"}, Chat: chat, Text: text,
		ReplyToMessage: &tg.Message{MessageID: prompt.id, Chat: chat, From: &tg.User{ID: fake.botID, IsBot: true}},
	}})
}

func clickIssue2(svc *core.Service, fake *v2TG, userID int64, data string) {
	prompt, _ := fake.challenge(v2G1)
	svc.HandleUpdate(context.Background(), tg.Update{CallbackQuery: &tg.CallbackQuery{
		ID: "cb", From: tg.User{ID: userID, FirstName: "成员"}, Data: data,
		Message: &tg.Message{MessageID: prompt.id, Chat: tg.Chat{ID: userID, Type: "private"}},
	}})
}

func clickData(t *testing.T, svc *core.Service, msg v2Msg, data string) {
	t.Helper()
	svc.HandleUpdate(context.Background(), tg.Update{CallbackQuery: &tg.CallbackQuery{
		ID:   "cb",
		From: tg.User{ID: v2Admin, FirstName: "管理"},
		Data: data,
		Message: &tg.Message{
			MessageID: msg.id,
			Date:      1700000000,
			Chat:      tg.Chat{ID: msg.chat, Type: "private"},
		},
	}})
}

func hasButton(msg v2Msg, label string) bool {
	for _, b := range msg.buttons() {
		if b.Text == label {
			return true
		}
	}
	return false
}

func buttonTexts(msg v2Msg) []string {
	var out []string
	for _, b := range msg.buttons() {
		out = append(out, b.Text)
	}
	return out
}

type v2Restrict struct {
	chat, user int64
	perms      model.Permissions
	until      int64
}

type v2Msg struct {
	chat  int64
	id    int
	text  string
	photo []byte
	kb    *tg.InlineKeyboard
}

func (m v2Msg) buttons() []tg.InlineButton {
	if m.kb == nil {
		return nil
	}
	var out []tg.InlineButton
	for _, row := range m.kb.InlineKeyboard {
		out = append(out, row...)
	}
	return out
}

type v2Answer struct {
	text  string
	alert bool
}

type v2TG struct {
	privatePrompts         map[int64]v2Msg
	botID                  int64
	chats                  map[int64]tg.Chat
	members                map[int64]map[int64]tg.ChatMember
	messages               []v2Msg
	restricts              []v2Restrict
	lifts                  int
	bans                   [][2]int64
	unbans                 [][2]int64
	answers                []v2Answer
	seq                    int
	failSend               bool
	failGetChat            bool
	failRestrictAfterApply bool
}

func (f *v2TG) setPerms(id int64, typ string, p *model.Permissions) {
	var cp *model.Permissions
	if p != nil {
		v := *p
		cp = &v
	}
	ch := f.chats[id]
	ch.ID = id
	ch.Type = typ
	ch.Permissions = cp
	f.chats[id] = ch
}

func (f *v2TG) put(chatID int64, m tg.ChatMember) {
	if f.members[chatID] == nil {
		f.members[chatID] = map[int64]tg.ChatMember{}
	}
	f.members[chatID][m.User.ID] = m
}

func (f *v2TG) count(chat int64, sub string) int {
	n := 0
	for _, m := range f.messages {
		if m.chat == chat && strings.Contains(m.text, sub) {
			n++
		}
	}
	return n
}

func (f *v2TG) texts(chat int64) []string {
	var out []string
	for _, m := range f.messages {
		if m.chat == chat {
			out = append(out, m.text)
		}
	}
	return out
}

func (f *v2TG) last(chat int64) v2Msg {
	for i := len(f.messages) - 1; i >= 0; i-- {
		if f.messages[i].chat == chat {
			return f.messages[i]
		}
	}
	return v2Msg{}
}

func (f *v2TG) challenge(chat int64) (v2Msg, bool) {
	msg, ok := f.privatePrompts[chat]
	return msg, ok
}

func (f *v2TG) photo(chat int64) (v2Msg, bool) {
	for _, m := range f.messages {
		if m.chat == chat && len(m.photo) > 0 {
			return m, true
		}
	}
	return v2Msg{}, false
}

func (f *v2TG) addMsg(chat int64, text string, photo []byte, kb *tg.InlineKeyboard) tg.Message {
	f.seq++
	f.messages = append(f.messages, v2Msg{chat: chat, id: f.seq, text: text, photo: append([]byte(nil), photo...), kb: cloneKB(kb)})
	return tg.Message{MessageID: f.seq}
}

func (f *v2TG) GetMe(context.Context) (tg.User, error) {
	return tg.User{ID: f.botID, IsBot: true, FirstName: "群管", Username: "issue2_stub_bot"}, nil
}

func (f *v2TG) GetChat(_ context.Context, id int64) (tg.Chat, error) {
	if f.failGetChat {
		return tg.Chat{}, errors.New("getChat failed")
	}
	ch, ok := f.chats[id]
	if !ok {
		return tg.Chat{}, errors.New("no chat")
	}
	return ch, nil
}

func (f *v2TG) GetChatMember(_ context.Context, chatID, userID int64) (tg.ChatMember, error) {
	users := f.members[chatID]
	m, ok := users[userID]
	if !ok {
		return tg.ChatMember{}, errors.New("no member")
	}
	return m, nil
}

func (f *v2TG) GetChatAdministrators(_ context.Context, chatID int64) ([]tg.ChatMember, error) {
	var out []tg.ChatMember
	for _, m := range f.members[chatID] {
		if m.IsManager() {
			out = append(out, m)
		}
	}
	return out, nil
}

func (f *v2TG) SendMessage(_ context.Context, chatID int64, text string, kb *tg.InlineKeyboard) (tg.Message, error) {
	if f.failSend {
		return tg.Message{}, errors.New("send failed")
	}
	return f.addMsg(chatID, text, nil, kb), nil
}

func (f *v2TG) EditMessageText(_ context.Context, chatID int64, messageID int, text string, kb *tg.InlineKeyboard) (tg.Message, error) {
	f.messages = append(f.messages, v2Msg{chat: chatID, id: messageID, text: text, kb: cloneKB(kb)})
	return tg.Message{MessageID: messageID}, nil
}

func (f *v2TG) AnswerCallbackQuery(_ context.Context, _, text string, alert bool) error {
	f.answers = append(f.answers, v2Answer{text: text, alert: alert})
	return nil
}

func (f *v2TG) SendPhoto(_ context.Context, chatID int64, png []byte, caption string, kb *tg.InlineKeyboard) (tg.Message, error) {
	if f.failSend {
		return tg.Message{}, errors.New("send failed")
	}
	return f.addMsg(chatID, caption, png, kb), nil
}

func (f *v2TG) RestrictChatMember(_ context.Context, chatID, userID int64, perms model.Permissions, until int64) error {
	f.restricts = append(f.restricts, v2Restrict{chat: chatID, user: userID, perms: perms, until: until})
	m := f.members[chatID][userID]
	if m.User.ID == 0 {
		m.User = tg.User{ID: userID}
	}
	applyPerms(&m, perms, until)
	f.put(chatID, m)
	if f.failRestrictAfterApply {
		f.failRestrictAfterApply = false
		return errors.New("lost response after restriction")
	}
	return nil
}

func (f *v2TG) LiftChatMemberRestrictions(_ context.Context, chatID, userID int64) error {
	f.lifts++
	f.put(chatID, tg.ChatMember{Status: "member", User: f.members[chatID][userID].User})
	return nil
}

func (f *v2TG) BanChatMember(_ context.Context, chatID, userID int64) error {
	f.bans = append(f.bans, [2]int64{chatID, userID})
	return nil
}

func (f *v2TG) UnbanChatMember(_ context.Context, chatID, userID int64) error {
	f.unbans = append(f.unbans, [2]int64{chatID, userID})
	return nil
}

func (f *v2TG) DeleteMessage(context.Context, int64, int) error { return nil }

func (f *v2TG) SetChatPermissions(context.Context, int64, model.Permissions) error { return nil }

func (f *v2TG) GetUpdates(context.Context, int64, int) ([]tg.Update, error) { return nil, nil }

func applyPerms(m *tg.ChatMember, p model.Permissions, until int64) {
	m.Status = "restricted"
	isMember := true
	m.IsMember = &isMember
	m.CanManageTopics = p.CanManageTopics
	m.CanSendMessages = p.CanSendMessages
	m.CanSendAudios = p.CanSendAudios
	m.CanSendDocuments = p.CanSendDocuments
	m.CanSendPhotos = p.CanSendPhotos
	m.CanSendVideos = p.CanSendVideos
	m.CanSendVideoNotes = p.CanSendVideoNotes
	m.CanSendVoiceNotes = p.CanSendVoiceNotes
	m.CanSendPolls = p.CanSendPolls
	m.CanSendOtherMessages = p.CanSendOtherMessages
	m.CanAddWebPagePreviews = p.CanAddWebPagePreviews
	m.CanInviteUsers = p.CanInviteUsers
	m.CanPinMessages = p.CanPinMessages
	m.CanChangeInfo = p.CanChangeInfo
	m.UntilDate = until
}

func cloneKB(kb *tg.InlineKeyboard) *tg.InlineKeyboard {
	if kb == nil {
		return nil
	}
	out := &tg.InlineKeyboard{}
	for _, row := range kb.InlineKeyboard {
		out.InlineKeyboard = append(out.InlineKeyboard, append([]tg.InlineButton(nil), row...))
	}
	return out
}

// 群提醒是新人尚未收到私聊题目时的唯一入口，失败后仍需能从原链接重试。
func TestIssue2PrivatePromptHandoff(t *testing.T) {
	for _, kind := range []string{"math", "image", "grid", "qa", "arcade"} {
		t.Run(kind, func(t *testing.T) {
			svc, st, fake, _ := newIssue2(t)
			seedIssue2(t, st, fake, v2G1, "supergroup", "甲群", widePerms(), kind)
			user := v2Joiner()
			member := tg.ChatMember{User: user, Status: "member"}
			fake.put(v2G1, member)
			svc.HandleUpdate(context.Background(), tg.Update{ChatMember: &tg.ChatMemberUpdated{Chat: fake.chats[v2G1], OldChatMember: tg.ChatMember{Status: "left", User: user}, NewChatMember: member}})
			v, ok := st.PendingVerify(v2G1, v2User)
			group := fake.last(v2G1)
			if !ok || !v.PrivateOnly || len(group.buttons()) == 0 || !strings.HasSuffix(group.buttons()[0].URL, "?start=vf_"+v.ID) || len(group.photo) > 0 || strings.Contains(group.text, v.Prompt) {
				t.Fatal("群里应只发本人私聊入口")
			}
			fake.failSend = true
			issue2Private(t, svc, v2User, "/start vf_"+v.ID, 0)
			fake.failSend = false
			issue2Private(t, svc, v2Other, "/start vf_"+v.ID, 0)
			if len(st.DueMessageDeletions(time.Now())) != 0 {
				t.Fatal("发题失败或他人点击时误删群提醒")
			}
			issue2Private(t, svc, v2User, "/start vf_"+v.ID, 0)
			current, ok := st.PendingVerify(v2G1, v2User)
			private := fake.last(v2User)
			tasks := st.DueMessageDeletions(time.Now())
			remaining := time.Until(current.ExpiresAt)
			if !ok || !current.ExpiresAt.After(v.ExpiresAt) || remaining < 50*time.Second || remaining > 65*time.Second || current.PrivateMessageID <= 0 || current.PrivateMessageID != private.id || len(tasks) != 1 || tasks[0].ChatID != v2G1 || tasks[0].MessageID != group.id {
				t.Fatal("未保存私聊题目或错误清理群消息")
			}
			answerDeadline := current.ExpiresAt
			issue2Private(t, svc, v2User, "/start vf_"+v.ID, 0)
			retried, ok := st.PendingVerify(v2G1, v2User)
			if !ok || !retried.ExpiresAt.Equal(answerDeadline) {
				t.Fatal("重复打开私聊验证不应延长完成时间")
			}
			if kind == "arcade" {
				buttons := private.buttons()
				if len(buttons) != 1 || buttons[0].WebApp == nil || buttons[0].WebApp.URL != "https://mini.example.org/verify-game?id="+v.ID {
					t.Fatal("小游戏未绑定本次验证")
				}
			}
		})
	}
}
