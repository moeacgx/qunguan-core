package core

import (
	"strings"
	"testing"
)

const entryZeroText = "<b>群管助手就绪</b>\n还没有可管理的群组或频道。先添加机器人并设为管理员，授权后会自动出现；也可点“刷新列表”。"

func TestEntryZeroGroupFirstScreenAndRefresh(t *testing.T) {
	w := newIssue5Bare(t)
	w.say(i5A, "/start")
	first := w.panel(i5A)
	if first.Method != "sendMessage" || first.ParseMode != "HTML" || first.Text != entryZeroText {
		t.Fatalf("first screen: %+v", first)
	}
	if got := strings.Join(i5Texts(first.Markup), "|"); got != "👥 添加到群组|📢 添加到频道|🔄 刷新列表" {
		t.Fatalf("first buttons: %s", got)
	}
	if got := rowShape(first.Markup); got != "2,1" {
		t.Fatalf("first layout: %s", got)
	}
	assertAddLinks(t, first.Markup)
	assertNoLocalLeak(t, first.Text)
	assertNoFeatureLeak(t, first.Text, i5Texts(first.Markup))
	if d := i5Data(first.Markup); d[0] != "" || d[1] != "" || d[2] != "list" {
		t.Fatalf("first callback data: %v", d)
	}

	w.reset()
	w.click(i5A, i5A, first.MessageID, "list")
	again := w.panel(i5A)
	if again.Method != "editMessageText" || again.MessageID != first.MessageID || again.Text != entryZeroText {
		t.Fatalf("refresh: %+v", again)
	}
	if len(w.callsTo("sendMessage", i5A)) != 0 {
		t.Fatal("refresh sent a new message")
	}

	// The picker adds the bot as admin; the list fills in without /start.
	w.reset()
	w.join(i5G1, "supergroup", "南港值班群", i5A)
	if len(w.callsTo("sendMessage", i5A)) != 0 {
		t.Fatal("joining sent a new message instead of redrawing the list")
	}
	list := w.panel(i5A)
	if list.Method != "editMessageText" || list.MessageID != first.MessageID {
		t.Fatalf("join refresh: %+v", list)
	}
	if got := strings.Join(i5Texts(list.Markup), "|"); got != "👥 群 南港值班群|👥 添加到群组|📢 添加到频道|🔄 刷新列表" {
		t.Fatalf("list after join: %s", got)
	}
	assertAddLinks(t, list.Markup)

	// Choose the new group straight from the button.
	w.reset()
	w.click(i5A, i5A, first.MessageID, i5Data(list.Markup)[0])
	home := w.panel(i5A)
	if !strings.Contains(home.Text, "<b>南港值班群</b>") || !strings.Contains(home.Text, "ID：-1005001") {
		t.Fatalf("target page: %s", home.Text)
	}
	if !strings.Contains(strings.Join(i5Texts(home.Markup), "|"), "入群验证") || !strings.Contains(strings.Join(i5Texts(home.Markup), "|"), "切换群组") {
		t.Fatalf("target buttons: %v", i5Texts(home.Markup))
	}
	assertBound(t, home.Markup, i5G1)
	if ans := w.answer(); ans.ShowAlert {
		t.Fatalf("select alert: %+v", ans)
	}
}

func TestEntryPickerStartPayloadIsSilent(t *testing.T) {
	w := newIssue5Bare(t)
	w.say(i5A, "/start")
	w.say(i5M, "/start")
	w.join(i5G1, "supergroup", "南港值班群", i5A)

	w.reset()
	w.groupSays(i5G1, i5A, "/start qg")
	if n := len(w.callsTo("sendMessage", i5G1)); n != 0 {
		t.Fatalf("the picker's /start was answered in the group: %d messages", n)
	}
	mine := w.callsTo("editMessageText", i5A)
	if len(mine) != 0 {
		t.Fatalf("group start payload caused a duplicate list refresh: %+v", mine)
	}

	// A stranger typing the same payload only redraws his own live list.
	w.reset()
	w.groupSays(i5G1, i5M, "/start qg")
	if n := len(w.callsTo("sendMessage", i5G1)); n != 0 {
		t.Fatalf("stranger payload answered in the group: %d", n)
	}
	for _, c := range w.callsTo("editMessageText", i5M) {
		if strings.Contains(strings.Join(i5Texts(c.Markup), "|"), "南港") {
			t.Fatalf("stranger sees the group: %v", i5Texts(c.Markup))
		}
	}

	// A plain /start in a group still gets the old one-line hint.
	w.reset()
	w.groupSays(i5G1, i5A, "/start")
	var hinted bool
	for _, c := range w.callsTo("sendMessage", i5G1) {
		if strings.Contains(c.Text, "请在私聊里发送 /start") && c.Markup == nil {
			hinted = true
		}
	}
	if !hinted {
		t.Fatal("plain group /start lost its hint")
	}
}
