package core

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"qunguan/internal/jev"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

// newIssue5Bare is the issue-5 world with the bot added to no chat at all.
func newIssue5Bare(t *testing.T) *i5World {
	t.Helper()
	w := &i5World{
		t:       t,
		members: map[int64]map[int64]tg.ChatMember{},
		titles:  map[int64]string{},
		kinds:   map[int64]string{},
	}
	w.srv = httptest.NewServer(http.HandlerFunc(w.serve))
	t.Cleanup(w.srv.Close)
	st, err := store.Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	w.st = st
	svc, err := New(st, tg.New(w.srv.URL, i5Token), jev.Disabled{}, Options{Token: i5Token, OwnerID: i5Owner})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	w.svc = svc
	w.reset()
	return w
}

func (w *i5World) callsTo(method string, chatID int64) []i5Call {
	var out []i5Call
	for _, c := range w.callsOf(method) {
		if c.ChatID == chatID {
			out = append(out, c)
		}
	}
	return out
}

// memberChange delivers a chat_member update for a person whose rights changed.
func (w *i5World) memberChange(chatID int64, kind, title, oldStatus string, now tg.ChatMember) {
	w.t.Helper()
	w.setMember(chatID, now)
	w.svc.HandleUpdate(context.Background(), tg.Update{
		ChatMember: &tg.ChatMemberUpdated{
			Chat:          tg.Chat{ID: chatID, Type: kind, Title: title},
			From:          tg.User{ID: i5A, FirstName: "管理"},
			OldChatMember: tg.ChatMember{Status: oldStatus, User: now.User},
			NewChatMember: now,
		},
	})
}

// groupSays delivers a message written inside the supergroup i5G1.
func (w *i5World) groupSays(chatID, from int64, text string) {
	w.t.Helper()
	w.svc.HandleUpdate(context.Background(), tg.Update{
		Message: &tg.Message{
			MessageID: 7,
			From:      &tg.User{ID: from, FirstName: "测"},
			Chat:      tg.Chat{ID: chatID, Type: "supergroup", Title: "南港值班群"},
			Text:      text,
		},
	})
}

func rowShape(kb *tg.InlineKeyboard) string {
	var parts []string
	for _, row := range kb.InlineKeyboard {
		parts = append(parts, strconv.Itoa(len(row)))
	}
	return strings.Join(parts, ",")
}

func TestEntryNoDeadLinksWithoutUsableBotName(t *testing.T) {
	cases := map[string]string{
		"qunguan_bot": "qunguan_bot", "@qunguan_bot": "qunguan_bot",
		"qunguan": "", "uninitialized": "", "Bot": "", "1_bot": "", "": "",
	}
	for in, want := range cases {
		s := &Service{bot: tg.User{ID: i5BotID, Username: in}}
		if got := s.botUsername(); got != want {
			t.Fatalf("botUsername(%q) = %q, want %q", in, got, want)
		}
	}
	if got := (&Service{bot: tg.User{Username: "qunguan_bot"}}).botUsername(); got != "" {
		t.Fatalf("placeholder bot id must not produce links: %q", got)
	}
	w := newIssue5Bare(t)
	w.svc.bot.Username = "uninitialized"
	w.say(i5A, "/start")
	msg := w.panel(i5A)
	if got := strings.Join(i5Texts(msg.Markup), "|"); got != "🔄 刷新列表" {
		t.Fatalf("buttons without a usable bot name: %s", got)
	}
	for _, row := range msg.Markup.InlineKeyboard {
		for _, b := range row {
			if b.URL != "" {
				t.Fatalf("dead link: %+v", b)
			}
		}
	}
}

func TestEntryURLButtonWire(t *testing.T) {
	raw, err := json.Marshal(tg.InlineKeyboard{InlineKeyboard: [][]tg.InlineButton{{
		{Text: "👥 添加到群组", URL: "https://t.me/qunguan_bot?startgroup=qg"},
		{Text: "🔄 刷新列表", CallbackData: "list"},
	}}})
	if err != nil {
		t.Fatal(err)
	}
	var back struct {
		Rows [][]map[string]any `json:"inline_keyboard"`
	}
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	link, cb := back.Rows[0][0], back.Rows[0][1]
	if link["url"] == nil || link["callback_data"] != nil {
		t.Fatalf("url button wire shape: %s", raw)
	}
	if cb["callback_data"] != "list" || cb["url"] != nil {
		t.Fatalf("callback button wire shape: %s", raw)
	}
}
