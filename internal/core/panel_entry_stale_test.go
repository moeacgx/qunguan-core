package core

import "testing"

func (w *i5World) setFailEdit(v bool) {
	w.mu.Lock()
	w.failEdit = v
	w.mu.Unlock()
}

// A person who deleted the old list message must not get a fresh, unsolicited message
// just because a group was added. Only a deliberate /start or a button sends one.
func TestEntryStaleListIsNotResent(t *testing.T) {
	w := newIssue5Bare(t)
	w.say(i5A, "/start")
	first := w.panel(i5A)

	w.reset()
	w.setFailEdit(true)
	w.join(i5G1, "supergroup", "南港值班群", i5A)
	if n := len(w.callsTo("sendMessage", i5A)); n != 0 {
		t.Fatalf("stale panel got an unsolicited message: %d", n)
	}
	if p := mustPanel(t, w, i5A); p.MessageID != first.MessageID || p.SelectedChat != 0 {
		t.Fatalf("failed refresh rewrote the panel record: %+v", p)
	}

	w.setFailEdit(false)
	w.reset()
	w.say(i5A, "/start")
	got := w.panel(i5A)
	if got.Method != "sendMessage" || len(i5Texts(got.Markup)) != 4 || i5Texts(got.Markup)[0] != "👥 群 南港值班群" {
		t.Fatalf("deliberate /start after the stale refresh: %+v", got)
	}
}
