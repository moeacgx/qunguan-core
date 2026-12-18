package core

import (
	"context"
	"strings"
	"testing"

	"qunguan/internal/tg"
)

func TestEntryExistingChatsGrantAndRevoke(t *testing.T) {
	w := newIssue5(t)

	w.say(i5Owner, "/start")
	ot := i5Texts(w.panel(i5Owner).Markup)
	if len(ot) != 6 || !strings.HasPrefix(ot[0], "👁 只读") || strings.Join(ot[3:], "|") != "👥 添加到群组|📢 添加到频道|🔄 刷新列表" {
		t.Fatalf("owner list: %v", ot)
	}

	w.say(i5A, "/start")
	list := w.panel(i5A)
	id := list.MessageID
	if got := strings.Join(i5Texts(list.Markup), "|"); got != "📢 频道 港务广播|👥 群 南港值班群|👥 添加到群组|📢 添加到频道|🔄 刷新列表" {
		t.Fatalf("A list: %s", got)
	}

	// Promoted in the north group while the list is open: it shows up with no /start.
	w.reset()
	w.memberChange(i5G2, "supergroup", "北岸通知群", "member", i5Person(i5A, "管理", "administrator"))
	if len(w.callsTo("sendMessage", i5A)) != 0 {
		t.Fatal("grant sent a new message")
	}
	grown := w.panel(i5A)
	if grown.Method != "editMessageText" || grown.MessageID != id {
		t.Fatalf("grant refresh: %+v", grown)
	}
	if got := strings.Join(i5Texts(grown.Markup), "|"); got != "📢 频道 港务广播|👥 群 北岸通知群|👥 群 南港值班群|👥 添加到群组|📢 添加到频道|🔄 刷新列表" {
		t.Fatalf("list after grant: %s", got)
	}
	if d := i5Data(grown.Markup); d[1] != "sel:-1005002" {
		t.Fatalf("grant data: %v", d)
	}
	assertAddLinks(t, grown.Markup)

	w.reset()
	w.click(i5A, i5A, id, "sel:-1005002")
	home := w.panel(i5A)
	if !strings.Contains(home.Text, "<b>北岸通知群</b>") || !strings.Contains(home.Text, "ID：-1005002") {
		t.Fatalf("granted target: %s", home.Text)
	}
	assertBound(t, home.Markup, i5G2)

	// With a chat page open, a revoke elsewhere leaves that page alone.
	w.reset()
	w.memberChange(i5G1, "supergroup", "南港值班群", "administrator", i5Person(i5A, "管理", "member"))
	if len(w.callsTo("editMessageText", i5A)) != 0 || len(w.callsTo("sendMessage", i5A)) != 0 {
		t.Fatal("revoke elsewhere rewrote an open chat page")
	}

	// Back on the list only what A may still manage is left; the old button is refused.
	w.reset()
	w.click(i5A, i5A, id, "list")
	if got := strings.Join(i5Texts(w.panel(i5A).Markup), "|"); got != "📢 频道 港务广播|👥 群 北岸通知群|👥 添加到群组|📢 添加到频道|🔄 刷新列表" {
		t.Fatalf("list after revoke: %s", got)
	}
	frozen := w.snaps()
	w.reset()
	w.click(i5A, i5A, id, "sel:-1005001")
	if ans := w.answer(); !ans.ShowAlert || !strings.Contains(ans.Alert, "权限") {
		t.Fatalf("revoked select: %+v", ans)
	}
	w.reset()
	w.click(i5A, i5A, id, "tg:-1005001:welcome")
	if ans := w.answer(); !ans.ShowAlert || !strings.Contains(ans.Alert, "权限") {
		t.Fatalf("revoked toggle: %+v", ans)
	}
	if w.snap(i5G1) != frozen[i5G1] {
		t.Fatal("revoked admin changed settings")
	}

	// Revoked while the list is open: the entry disappears with no /start.
	w.reset()
	w.memberChange(i5G2, "supergroup", "北岸通知群", "administrator", i5Person(i5A, "管理", "member"))
	after := w.panel(i5A)
	if after.Method != "editMessageText" || len(w.callsTo("sendMessage", i5A)) != 0 {
		t.Fatalf("revoke refresh: %+v", after)
	}
	if got := strings.Join(i5Texts(after.Markup), "|"); got != "📢 频道 港务广播|👥 添加到群组|📢 添加到频道|🔄 刷新列表" {
		t.Fatalf("list after second revoke: %s", got)
	}

	// The bot is removed from the channel: the list drops it too.
	w.reset()
	old := w.botMember("channel")
	gone := old
	gone.Status = "left"
	gone.CanDeleteMessages = false
	w.setMember(i5Ch, gone)
	w.svc.HandleUpdate(context.Background(), tg.Update{
		MyChatMember: &tg.ChatMemberUpdated{
			Chat:          tg.Chat{ID: i5Ch, Type: "channel", Title: "港务广播"},
			From:          tg.User{ID: i5A, FirstName: "管理"},
			OldChatMember: old,
			NewChatMember: gone,
		},
	})
	if got := strings.Join(i5Texts(w.panel(i5A).Markup), "|"); got != "👥 添加到群组|📢 添加到频道|🔄 刷新列表" {
		t.Fatalf("list after bot left: %s", got)
	}
}
