package core

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"qunguan/internal/jev"
	"qunguan/internal/model"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

// Local fixtures only: a fake Telegram Bot API and a fake JEV endpoint, both
// httptest servers, driven through the real tg.Client and jev.Client.
const (
	pwBot    = int64(7001)
	pwG1     = int64(-1007001)
	pwG2     = int64(-1007002)
	pwTarget = int64(7101)
	pwAdmin  = int64(7201)
)

type pwCall struct {
	Method string
	Chat   int64
	User   int64
	Until  int64
	Perms  model.Permissions
}

type pwWorld struct {
	t          *testing.T
	srv        *httptest.Server
	jevSrv     *httptest.Server
	st         *store.Store
	svc        *Service
	path       string
	mu         sync.Mutex
	members    map[int64]map[int64]tg.ChatMember
	bio        map[int64]string // private-chat bio by user id; absent -> getChat fails
	calls      []pwCall
	sent       []string
	sentChats  []int64
	fail       map[string]bool // Bot API method -> answer an error
	failGet    map[int64]bool  // user ids whose getChatMember fails
	failSend   bool
	sendDelay  time.Duration
	nextMsg    int
	photoCount int

	jmu     sync.Mutex
	jreqs   []jev.Request
	jevFunc func(jev.Request) (int, string) // status, action
}

func newPWWorld(t *testing.T) *pwWorld {
	t.Helper()
	w := &pwWorld{
		t: t, members: map[int64]map[int64]tg.ChatMember{}, bio: map[int64]string{},
		fail: map[string]bool{}, failGet: map[int64]bool{},
		jevFunc: func(jev.Request) (int, string) { return 200, "allow" },
	}
	w.srv = httptest.NewServer(http.HandlerFunc(w.serve))
	t.Cleanup(w.srv.Close)
	w.jevSrv = httptest.NewServer(http.HandlerFunc(w.serveJEV))
	t.Cleanup(w.jevSrv.Close)
	w.path = filepath.Join(t.TempDir(), "state.json")
	st, err := store.Open(w.path)
	if err != nil {
		t.Fatal(err)
	}
	w.st = st
	w.svc = w.newService(st)
	w.addGroup(pwG1, "supergroup", true)
	w.addGroup(pwG2, "supergroup", true)
	return w
}

func (w *pwWorld) newService(st *store.Store) *Service {
	svc, err := New(st, tg.New(w.srv.URL, "pw-token"), jev.New(w.jevSrv.URL, "pw-key", "m", 2*time.Second), Options{OwnerID: 1})
	if err != nil {
		w.t.Fatal(err)
	}
	return svc
}

func (w *pwWorld) botMember(restrict, del, invite bool) tg.ChatMember {
	return tg.ChatMember{
		Status: "administrator", User: tg.User{ID: pwBot, IsBot: true, Username: "pwbot"},
		CanManageChat: true, CanRestrictMembers: restrict, CanDeleteMessages: del, CanInviteUsers: invite,
	}
}

func (w *pwWorld) setMember(chat int64, m tg.ChatMember) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.members[chat] == nil {
		w.members[chat] = map[int64]tg.ChatMember{}
	}
	w.members[chat][m.User.ID] = m
}

// addGroup registers the chat in the store and seeds a bot with full rights, one
// ordinary member and one admin.
func (w *pwWorld) addGroup(chat int64, typ string, botRights bool) {
	w.t.Helper()
	w.setMember(chat, w.botMember(botRights, botRights, botRights))
	w.setMember(chat, tg.ChatMember{Status: "member", User: tg.User{ID: pwTarget, FirstName: "路人"}})
	w.setMember(chat, tg.ChatMember{Status: "administrator", User: tg.User{ID: pwAdmin, FirstName: "管"}, CanManageChat: true, CanDeleteMessages: true, CanRestrictMembers: true})
	if err := w.st.UpsertChat(model.Chat{ID: chat, Type: typ, Title: "测试群", BotStatus: "administrator"}); err != nil {
		w.t.Fatal(err)
	}
}

func (w *pwWorld) settings(chat int64, fn func(*model.Settings)) {
	w.t.Helper()
	if _, err := w.st.UpdateSettings(chat, func(s *model.Settings) error { fn(s); return nil }); err != nil {
		w.t.Fatal(err)
	}
}

func (w *pwWorld) serveJEV(rw http.ResponseWriter, r *http.Request) {
	var req jev.Request
	_ = json.NewDecoder(r.Body).Decode(&req)
	w.jmu.Lock()
	w.jreqs = append(w.jreqs, req)
	f := w.jevFunc
	w.jmu.Unlock()
	code, action := f(req)
	if code != 200 {
		rw.WriteHeader(code)
		return
	}
	_ = json.NewEncoder(rw).Encode(map[string]any{"ok": true, "action": action, "provider": "pw", "live_model": true})
}

func (w *pwWorld) jevCount() int {
	w.jmu.Lock()
	defer w.jmu.Unlock()
	return len(w.jreqs)
}

func (w *pwWorld) setJEV(f func(jev.Request) (int, string)) {
	w.jmu.Lock()
	w.jevFunc = f
	w.jmu.Unlock()
}

func jevSays(action string) func(jev.Request) (int, string) {
	return func(jev.Request) (int, string) { return 200, action }
}

func pwOK(rw http.ResponseWriter, result any) {
	_ = json.NewEncoder(rw).Encode(map[string]any{"ok": true, "result": result})
}

func pwErr(rw http.ResponseWriter, desc string) {
	_ = json.NewEncoder(rw).Encode(map[string]any{"ok": false, "error_code": 400, "description": desc})
}

func (w *pwWorld) serve(rw http.ResponseWriter, r *http.Request) {
	method := strings.TrimPrefix(r.URL.Path, "/botpw-token/")
	var b struct {
		ChatID       int64             `json:"chat_id"`
		UserID       int64             `json:"user_id"`
		Until        int64             `json:"until_date"`
		Perms        model.Permissions `json:"permissions"`
		Text         string            `json:"text"`
		OnlyIfBanned bool              `json:"only_if_banned"`
	}
	raw, _ := io.ReadAll(r.Body)
	if len(raw) > 0 {
		_ = json.Unmarshal(raw, &b)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if method == "getMe" {
		pwOK(rw, tg.User{ID: pwBot, IsBot: true, Username: "pwbot"})
		return
	}
	if method == "getUpdates" {
		pwOK(rw, []tg.Update{})
		return
	}
	if w.fail[method] {
		w.calls = append(w.calls, pwCall{Method: method + "!failed", Chat: b.ChatID, User: b.UserID})
		pwErr(rw, "forced failure")
		return
	}
	switch method {
	case "getUserProfilePhotos":
		w.calls = append(w.calls, pwCall{Method: method, User: b.UserID})
		pwOK(rw, map[string]int{"total_count": w.photoCount})
	case "getChat":
		if b.ChatID > 0 {
			bio, ok := w.bio[b.ChatID]
			if !ok {
				pwErr(rw, "chat not found")
				return
			}
			pwOK(rw, tg.Chat{ID: b.ChatID, Type: "private", Bio: bio})
			return
		}
		perms := model.FullPermissions()
		pwOK(rw, tg.Chat{ID: b.ChatID, Type: "supergroup", Permissions: &perms})
	case "getChatMember":
		if w.failGet[b.UserID] {
			pwErr(rw, "lookup failed")
			return
		}
		m, ok := w.members[b.ChatID][b.UserID]
		if !ok {
			pwErr(rw, "user not found")
			return
		}
		pwOK(rw, m)
	case "getChatAdministrators":
		pwOK(rw, []tg.ChatMember{})
	case "sendMessage":
		if w.sendDelay > 0 {
			time.Sleep(w.sendDelay)
		}
		if w.failSend {
			pwErr(rw, "forced send failure")
			return
		}
		w.nextMsg++
		w.sent = append(w.sent, b.Text)
		w.sentChats = append(w.sentChats, b.ChatID)
		pwOK(rw, tg.Message{MessageID: w.nextMsg, Text: b.Text, Chat: tg.Chat{ID: b.ChatID, Type: "supergroup"}})
	case "editMessageText", "answerCallbackQuery", "deleteMessage":
		w.calls = append(w.calls, pwCall{Method: method, Chat: b.ChatID})
		pwOK(rw, true)
	case "restrictChatMember":
		w.calls = append(w.calls, pwCall{Method: method, Chat: b.ChatID, User: b.UserID, Until: b.Until, Perms: b.Perms})
		all := model.FullPermissions()
		all.CanManageTopics, all.CanChangeInfo = true, true
		if b.Perms == all && b.Until == 0 {
			w.members[b.ChatID][b.UserID] = tg.ChatMember{Status: "member", User: tg.User{ID: b.UserID}}
			pwOK(rw, true)
			return
		}
		yes := true
		w.members[b.ChatID][b.UserID] = tg.ChatMember{
			Status: "restricted", User: tg.User{ID: b.UserID}, IsMember: &yes, UntilDate: b.Until,
			CanSendMessages: b.Perms.CanSendMessages, CanSendAudios: b.Perms.CanSendAudios,
			CanSendDocuments: b.Perms.CanSendDocuments, CanSendPhotos: b.Perms.CanSendPhotos,
			CanSendVideos: b.Perms.CanSendVideos, CanSendVideoNotes: b.Perms.CanSendVideoNotes,
			CanSendVoiceNotes: b.Perms.CanSendVoiceNotes, CanSendPolls: b.Perms.CanSendPolls,
			CanSendOtherMessages: b.Perms.CanSendOtherMessages, CanAddWebPagePreviews: b.Perms.CanAddWebPagePreviews,
		}
		pwOK(rw, true)
	case "banChatMember":
		w.calls = append(w.calls, pwCall{Method: method, Chat: b.ChatID, User: b.UserID})
		w.members[b.ChatID][b.UserID] = tg.ChatMember{Status: "kicked", User: tg.User{ID: b.UserID}}
		pwOK(rw, true)
	case "unbanChatMember":
		w.calls = append(w.calls, pwCall{Method: method, Chat: b.ChatID, User: b.UserID})
		if !b.OnlyIfBanned || w.members[b.ChatID][b.UserID].Status == "kicked" {
			w.members[b.ChatID][b.UserID] = tg.ChatMember{Status: "left", User: tg.User{ID: b.UserID}}
		}
		pwOK(rw, true)
	case "declineChatJoinRequest", "approveChatJoinRequest":
		w.calls = append(w.calls, pwCall{Method: method, Chat: b.ChatID, User: b.UserID})
		pwOK(rw, true)
	default:
		w.calls = append(w.calls, pwCall{Method: "unexpected:" + method})
		pwErr(rw, "unexpected "+method)
	}
}

func (w *pwWorld) count(method string) int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for _, c := range w.calls {
		if c.Method == method {
			n++
		}
	}
	return n
}

func (w *pwWorld) last(method string) (pwCall, bool) {
	w.mu.Lock()
	defer w.mu.Unlock()
	for i := len(w.calls) - 1; i >= 0; i-- {
		if w.calls[i].Method == method {
			return w.calls[i], true
		}
	}
	return pwCall{}, false
}

// writes counts every call that changes a member, a message or a request.
func (w *pwWorld) writes() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	n := 0
	for _, c := range w.calls {
		switch strings.TrimSuffix(c.Method, "!failed") {
		case "restrictChatMember", "banChatMember", "unbanChatMember", "declineChatJoinRequest", "approveChatJoinRequest", "deleteMessage":
			n++
		}
	}
	return n
}

func (w *pwWorld) said(sub string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, s := range w.sent {
		if strings.Contains(s, sub) {
			return true
		}
	}
	return false
}

func (w *pwWorld) logged(chat int64, outcome string) bool {
	for _, l := range w.st.Logs(chat, 100) {
		if l.Outcome == outcome {
			return true
		}
	}
	return false
}

func (w *pwWorld) logDetail(chat int64, outcome string) string {
	for _, l := range w.st.Logs(chat, 100) {
		if l.Outcome == outcome {
			return l.Detail
		}
	}
	return ""
}

// say posts a group message from the target; the group must have a detector on.
func (w *pwWorld) say(chat int64, text string) { w.sayAs(chat, pwTarget, text) }

func (w *pwWorld) sayAs(chat, user int64, text string) {
	w.svc.HandleUpdate(context.Background(), tg.Update{Message: &tg.Message{
		MessageID: 55, From: &tg.User{ID: user, FirstName: "路人"},
		Chat: tg.Chat{ID: chat, Type: "supergroup"}, Text: text,
	}})
}

func muteUntilNear(t *testing.T, c pwCall, minutes int) {
	t.Helper()
	want := time.Now().Add(time.Duration(minutes) * time.Minute).Unix()
	if c.Until < want-10 || c.Until > want+10 {
		t.Fatalf("mute until %d, want about %d (%d minutes)", c.Until, want, minutes)
	}
	if c.Perms != model.ClosedPermissions() {
		t.Fatalf("mute must close every permission: %+v", c.Perms)
	}
}
