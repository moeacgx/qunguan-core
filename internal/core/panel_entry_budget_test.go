package core

import (
	"strings"
	"testing"

	"qunguan/internal/model"
)

const i5G3 = int64(-1005009)

// openPanels opens the first screen for the owner, A and B and returns their message ids.
func openPanels(w *i5World) (owner, a, b int) {
	w.say(i5Owner, "/start")
	w.say(i5A, "/start")
	w.say(i5B, "/start")
	return w.panel(i5Owner).MessageID, w.panel(i5A).MessageID, w.panel(i5B).MessageID
}

// The web side may already have written the new admin record before the event arrives.
// The redraw must follow the event's own old and new member, not that cache.
func TestEntryRefreshWhenCacheAlreadyWarm(t *testing.T) {
	w := newIssue5(t)
	_, aMsg, _ := openPanels(w)
	now := i5Person(i5A, "管理", "administrator")
	if err := w.st.PutAdmin(model.Admin{ChatID: i5G2, UserID: i5A, Status: now.Status, Flags: now.Flags()}); err != nil {
		t.Fatalf("warm cache: %v", err)
	}
	w.reset()
	w.memberChange(i5G2, "supergroup", "北岸通知群", "member", now)
	edits := w.callsTo("editMessageText", i5A)
	if len(edits) != 1 || edits[0].MessageID != aMsg {
		t.Fatalf("warm-cache grant did not redraw A's list once: %+v", edits)
	}
	if !strings.Contains(strings.Join(i5Texts(edits[0].Markup), "|"), "👥 群 北岸通知群") {
		t.Fatalf("list after warm-cache grant: %v", i5Texts(edits[0].Markup))
	}
	if len(w.callsTo("sendMessage", i5A)) != 0 {
		t.Fatal("warm-cache grant sent a new message")
	}

	// And the revoke direction with an already-revoked cache.
	gone := i5Person(i5A, "管理", "member")
	if err := w.st.PutAdmin(model.Admin{ChatID: i5G2, UserID: i5A, Status: gone.Status, Flags: gone.Flags()}); err != nil {
		t.Fatalf("warm cache: %v", err)
	}
	w.reset()
	w.memberChange(i5G2, "supergroup", "北岸通知群", "administrator", gone)
	edits = w.callsTo("editMessageText", i5A)
	if len(edits) != 1 || strings.Contains(strings.Join(i5Texts(edits[0].Markup), "|"), "北岸") {
		t.Fatalf("warm-cache revoke did not drop the chat: %+v", edits)
	}
}

// A change in one group for one person touches only that person's open list, and asks
// Telegram nothing.
func TestEntryBudgetAdminChangeTouchesOnlyThatUser(t *testing.T) {
	w := newIssue5(t)
	ownerMsg, _, _ := openPanels(w)
	w.reset()
	w.memberChange(i5G2, "supergroup", "北岸通知群", "member", i5Person(i5A, "管理", "administrator"))

	if n := len(w.callsOf("editMessageText")); n != 1 {
		t.Fatalf("edits = %d, want 1: %+v", n, w.callsOf("editMessageText"))
	}
	for _, id := range []int64{i5B, i5Owner, i5M} {
		if n := len(w.callsTo("editMessageText", id)); n != 0 {
			t.Fatalf("unrelated user %d got %d edits", id, n)
		}
	}
	for _, m := range []string{"getChatMember", "getChatAdministrators", "getChat", "sendMessage"} {
		if n := len(w.callsOf(m)); n != 0 {
			t.Fatalf("%s called %d times for one admin change", m, n)
		}
	}
	_ = ownerMsg
	t.Logf("admin change: %d calls in total (edit=1, getChatMember=0, getChatAdministrators=0)", len(w.calls))
}

// The bot joining a new group redraws only the owner and the group's own managers. The
// other group's manager and a plain member are never looked at.
func TestEntryBudgetBotJoinTouchesOnlyRelatedPanels(t *testing.T) {
	w := newIssue5(t)
	w.say(i5M, "/start")
	openPanels(w)
	w.reset()
	w.join(i5G3, "supergroup", "新增值班群", i5A)

	got := map[int64]int{}
	for _, c := range w.callsOf("editMessageText") {
		got[c.ChatID]++
	}
	if got[i5A] != 1 || got[i5Owner] != 1 || len(got) != 2 {
		t.Fatalf("edits by user = %v, want only A and owner once each", got)
	}
	if n := len(w.callsOf("getChatMember")); n != 0 {
		t.Fatalf("list redraw ran %d live permission lookups", n)
	}
	if n := len(w.callsOf("getChatAdministrators")); n != 1 {
		t.Fatalf("getChatAdministrators = %d, want 1 (the join's own sync)", n)
	}
	if n := len(w.callsOf("sendMessage")); n != 0 {
		t.Fatalf("join sent %d new messages", n)
	}
	t.Logf("bot join: %d calls in total (edit=2, getChatAdministrators=1, getChatMember=0)", len(w.calls))
}

// The redraw is a display hint from stored records. A button pressed afterwards is still
// checked live, so a stale record cannot grant anything.
func TestEntryStaleCacheNeverGrantsAccess(t *testing.T) {
	w := newIssue5(t)
	_, aMsg, _ := openPanels(w)
	stale := i5Person(i5A, "管理", "administrator")
	if err := w.st.PutAdmin(model.Admin{ChatID: i5G2, UserID: i5A, Status: stale.Status, Flags: stale.Flags()}); err != nil {
		t.Fatalf("stale cache: %v", err)
	}
	w.reset()
	w.memberChange(i5G1, "supergroup", "南港值班群", "member", i5Person(i5A, "管理", "administrator"))
	edits := w.callsTo("editMessageText", i5A)
	if len(edits) != 1 || !strings.Contains(strings.Join(i5Texts(edits[0].Markup), "|"), "👥 群 北岸通知群") {
		t.Fatalf("stale record should only show as a hint: %+v", edits)
	}
	frozen := w.snaps()
	w.reset()
	w.click(i5A, i5A, aMsg, "sel:-1005002")
	if ans := w.answer(); !ans.ShowAlert || !strings.Contains(ans.Alert, "权限") {
		t.Fatalf("stale button was not refused: %+v", ans)
	}
	if len(w.callsOf("getChatMember")) == 0 {
		t.Fatal("button press did not run a live check")
	}
	w.reset()
	w.click(i5A, i5A, aMsg, "tg:-1005002:welcome")
	if ans := w.answer(); !ans.ShowAlert {
		t.Fatalf("stale toggle was accepted: %+v", ans)
	}
	if w.snap(i5G2) != frozen[i5G2] {
		t.Fatal("stale record let a toggle write settings")
	}
}
