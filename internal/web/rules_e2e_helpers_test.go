package web

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"qunguan/internal/core"
	"qunguan/internal/jev"
	"qunguan/internal/model"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

// Local fixtures only: a fake Telegram Bot API (httptest) and the real HTTP
// handler over the same Service and store. No real token or network is used.
const (
	reToken = "910600001:RULES_E2E_LOCAL_ONLY"
	reBotID = int64(910600001)
	reG1    = int64(-1006001)
	reG2    = int64(-1006002)
	reX     = int64(61001) // admin of G1 only
	reY     = int64(61002) // admin of G2 only
	reZ     = int64(61003) // admin of both
	reOwner = int64(61999)
)

type reMsg struct {
	Method    string
	ChatID    int64
	MessageID int
	Text      string
	Markup    *tg.InlineKeyboard
}

type reWorld struct {
	t       *testing.T
	srv     *httptest.Server
	st      *store.Store
	svc     *core.Service
	h       http.Handler
	mu      sync.Mutex
	members map[int64]map[int64]tg.ChatMember
	titles  map[int64]string
	nextMsg int
	sent    []reMsg
	answers []string
	tok     map[int64]string
	hook    *reHook
}

func newReWorld(t *testing.T) *reWorld {
	t.Helper()
	w := &reWorld{
		t: t, members: map[int64]map[int64]tg.ChatMember{}, titles: map[int64]string{},
		tok: map[int64]string{},
	}
	w.srv = httptest.NewServer(http.HandlerFunc(w.serve))
	t.Cleanup(w.srv.Close)
	st, err := store.Open(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatal(err)
	}
	w.st = st
	svc, err := core.New(st, tg.New(w.srv.URL, reToken), jev.Disabled{}, core.Options{Token: reToken, OwnerID: reOwner})
	if err != nil {
		t.Fatal(err)
	}
	w.svc = svc
	w.h = New(svc, false, reOwner)
	w.join(reG1, "南港值班群", reX, reZ)
	w.join(reG2, "北岸通知群", reY, reZ)
	for _, u := range []int64{reX, reY, reZ} {
		token := "re-session-" + strconv.FormatInt(u, 10)
		w.tok[u] = token
		if err := st.PutSession(model.WebSession{Token: token, UserID: u, FirstName: "管", ExpiresAt: time.Now().Add(time.Hour)}); err != nil {
			t.Fatal(err)
		}
	}
	return w
}

func (w *reWorld) botMember() tg.ChatMember {
	return tg.ChatMember{
		Status: "administrator", User: tg.User{ID: reBotID, IsBot: true, FirstName: "群管", Username: "qunguan"},
		CanManageChat: true, CanDeleteMessages: true, CanRestrictMembers: true,
	}
}

func adminMember(id int64) tg.ChatMember {
	return tg.ChatMember{
		Status: "administrator", User: tg.User{ID: id, FirstName: "管"},
		CanManageChat: true, CanDeleteMessages: true, CanRestrictMembers: true, CanChangeInfo: true,
	}
}

func (w *reWorld) setMember(chat int64, m tg.ChatMember) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.members[chat] == nil {
		w.members[chat] = map[int64]tg.ChatMember{}
	}
	w.members[chat][m.User.ID] = m
}

func (w *reWorld) join(chat int64, title string, admins ...int64) {
	w.t.Helper()
	w.titles[chat] = title
	bot := w.botMember()
	w.setMember(chat, bot)
	var from int64
	for _, id := range admins {
		w.setMember(chat, adminMember(id))
		from = id
	}
	w.svc.HandleUpdate(context.Background(), tg.Update{MyChatMember: &tg.ChatMemberUpdated{
		Chat: tg.Chat{ID: chat, Type: "supergroup", Title: title}, From: tg.User{ID: from, FirstName: "管"},
		OldChatMember: tg.ChatMember{Status: "left", User: bot.User}, NewChatMember: bot,
	}})
}

func reOK(rw http.ResponseWriter, result any) {
	rw.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(rw).Encode(map[string]any{"ok": true, "result": result})
}

func reErr(rw http.ResponseWriter, code int, desc string) {
	rw.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(rw).Encode(map[string]any{"ok": false, "error_code": code, "description": desc})
}

func (w *reWorld) serve(rw http.ResponseWriter, r *http.Request) {
	prefix := "/bot" + reToken + "/"
	if !strings.HasPrefix(r.URL.Path, prefix) {
		reErr(rw, 401, "unauthorized")
		return
	}
	method := strings.TrimPrefix(r.URL.Path, prefix)
	var body struct {
		ChatID    int64              `json:"chat_id"`
		UserID    int64              `json:"user_id"`
		Text      string             `json:"text"`
		MessageID int                `json:"message_id"`
		Markup    *tg.InlineKeyboard `json:"reply_markup"`
	}
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &body); err != nil {
			reErr(rw, 400, "bad json")
			return
		}
	}
	if method == "getChatMember" {
		// Held here, before the world lock, so the test can act while the
		// service is waiting on this "Telegram" call.
		if h := w.takeHook(body.ChatID, body.UserID); h != nil {
			close(h.entered)
			<-h.release
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	switch method {
	case "getMe":
		reOK(rw, tg.User{ID: reBotID, IsBot: true, FirstName: "群管", Username: "qunguan"})
	case "getChatMember":
		m, ok := w.members[body.ChatID][body.UserID]
		if !ok {
			reErr(rw, 400, "user not found")
			return
		}
		reOK(rw, m)
	case "getChat":
		perms := model.FullPermissions()
		reOK(rw, tg.Chat{ID: body.ChatID, Type: "supergroup", Title: w.titles[body.ChatID], Permissions: &perms})
	case "sendMessage":
		w.nextMsg++
		w.sent = append(w.sent, reMsg{"sendMessage", body.ChatID, w.nextMsg, body.Text, body.Markup})
		reOK(rw, tg.Message{MessageID: w.nextMsg, Text: body.Text, Chat: tg.Chat{ID: body.ChatID, Type: "private"}})
	case "editMessageText":
		w.sent = append(w.sent, reMsg{"editMessageText", body.ChatID, body.MessageID, body.Text, body.Markup})
		reOK(rw, tg.Message{MessageID: body.MessageID, Text: body.Text, Chat: tg.Chat{ID: body.ChatID}})
	case "answerCallbackQuery":
		w.answers = append(w.answers, body.Text)
		reOK(rw, true)
	default:
		reErr(rw, 404, "unexpected "+method)
	}
}

// reHook blocks one getChatMember call of the fake Bot API until released.
type reHook struct {
	chat, user int64
	skip       int // matching calls to let through before the one that blocks
	entered    chan struct{}
	release    chan struct{}
}

var reHookMu sync.Mutex

func (w *reWorld) takeHook(chat, user int64) *reHook {
	reHookMu.Lock()
	defer reHookMu.Unlock()
	h := w.hook
	if h == nil || h.chat != chat || h.user != user {
		return nil
	}
	if h.skip > 0 {
		h.skip--
		return nil
	}
	w.hook = nil
	return h
}

// blockMember arms a hook: the (skip+1)-th getChatMember(chat, user) blocks.
func (w *reWorld) blockMember(chat, user int64, skip int) *reHook {
	h := &reHook{chat: chat, user: user, skip: skip, entered: make(chan struct{}), release: make(chan struct{})}
	reHookMu.Lock()
	w.hook = h
	reHookMu.Unlock()
	return h
}

func (w *reWorld) say(from int64, text string, replyTo int) {
	w.t.Helper()
	m := &tg.Message{MessageID: 9000, From: &tg.User{ID: from, FirstName: "管"}, Chat: tg.Chat{ID: from, Type: "private"}, Text: text}
	if replyTo > 0 {
		m.ReplyToMessage = &tg.Message{MessageID: replyTo, From: &tg.User{ID: reBotID, IsBot: true}}
	}
	w.svc.HandleUpdate(context.Background(), tg.Update{Message: m})
}

// click sends a callback from `from` on message mid of their private chat and
// returns the alert text the bot answered with ("" when it succeeded quietly).
func (w *reWorld) click(from int64, mid int, data string) string {
	w.t.Helper()
	return w.clickIn(from, from, mid, data)
}

func (w *reWorld) clickIn(from, chat int64, mid int, data string) string {
	w.t.Helper()
	w.mu.Lock()
	before := len(w.answers)
	w.mu.Unlock()
	w.svc.HandleUpdate(context.Background(), tg.Update{CallbackQuery: &tg.CallbackQuery{
		ID: "cb", From: tg.User{ID: from, FirstName: "管"}, Data: data,
		Message: &tg.Message{MessageID: mid, Date: 1700000000, Chat: tg.Chat{ID: chat, Type: "private"}},
	}})
	w.mu.Lock()
	defer w.mu.Unlock()
	if len(w.answers) != before+1 {
		w.t.Fatalf("click %q: expected one answer, got %d", data, len(w.answers)-before)
	}
	return w.answers[len(w.answers)-1]
}

func (w *reWorld) panel(user int64) reMsg {
	w.t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	for i := len(w.sent) - 1; i >= 0; i-- {
		if w.sent[i].ChatID == user {
			return w.sent[i]
		}
	}
	w.t.Fatalf("no message for %d", user)
	return reMsg{}
}

func (w *reWorld) sentCount() int {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.sent)
}

func dataOf(m *tg.InlineKeyboard, contains string) (string, bool) {
	if m == nil {
		return "", false
	}
	for _, row := range m.InlineKeyboard {
		for _, b := range row {
			if strings.Contains(b.Text, contains) {
				return b.CallbackData, true
			}
		}
	}
	return "", false
}

func (w *reWorld) btn(m reMsg, contains string) string {
	w.t.Helper()
	d, ok := dataOf(m.Markup, contains)
	if !ok {
		w.t.Fatalf("no button %q in %q / %+v", contains, m.Text, m.Markup)
	}
	return d
}

func allData(m reMsg) []string {
	var out []string
	if m.Markup != nil {
		for _, row := range m.Markup.InlineKeyboard {
			for _, b := range row {
				out = append(out, b.CallbackData)
			}
		}
	}
	return out
}

func (w *reWorld) do(method, path, token string, body any) *httptest.ResponseRecorder {
	var rd *bytes.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		rd = bytes.NewReader(b)
	} else {
		rd = bytes.NewReader(nil)
	}
	req := httptest.NewRequest(method, path, rd)
	req.Header.Set("Content-Type", "application/json")
	if token != "" {
		req.AddCookie(&http.Cookie{Name: "qg_session", Value: token})
	}
	rec := httptest.NewRecorder()
	w.h.ServeHTTP(rec, req)
	return rec
}

func chatPath(chat int64) string { return "/api/chats/" + strconv.FormatInt(chat, 10) }

// webRules reads a group's rules through GET /api/chats/{id} as `user`.
func (w *reWorld) webRules(user, chat int64) []model.ModerationRule {
	w.t.Helper()
	rec := w.do("GET", chatPath(chat), w.tok[user], nil)
	if rec.Code != 200 {
		w.t.Fatalf("GET chat %d as %d: %d %s", chat, user, rec.Code, rec.Body.String())
	}
	var view struct {
		Settings struct {
			Rules []model.ModerationRule `json:"moderation_rules"`
		} `json:"settings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		w.t.Fatal(err)
	}
	return view.Settings.Rules
}

// storedRules is what a page that has just read the group would hold as its baseline.
func (w *reWorld) storedRules(chat int64) []model.ModerationRule {
	rules := w.st.Settings(chat).ModerationRules
	if rules == nil {
		rules = []model.ModerationRule{}
	}
	return rules
}

// putSettings is a page that has just read the group: a rules write gets the
// current rules as its baseline unless the test sets expected_moderation_rules.
func (w *reWorld) putSettings(user, chat int64, body map[string]any) *httptest.ResponseRecorder {
	if _, writes := body["moderation_rules"]; writes {
		if _, has := body["expected_moderation_rules"]; !has {
			cp := map[string]any{}
			for k, v := range body {
				cp[k] = v
			}
			cp["expected_moderation_rules"] = w.storedRules(chat)
			body = cp
		}
	}
	return w.do("PUT", chatPath(chat)+"/settings", w.tok[user], body)
}

// putSettingsRaw sends the body exactly as given.
func (w *reWorld) putSettingsRaw(user, chat int64, body map[string]any) *httptest.ResponseRecorder {
	return w.do("PUT", chatPath(chat)+"/settings", w.tok[user], body)
}

func rule(kind, pattern, scope, action string) map[string]any {
	return map[string]any{"kind": kind, "pattern": pattern, "scope": scope, "mode": "direct", "action": action}
}

// rulesPage walks /start -> choose group -> 自定义规则 as a real private chat.
func (w *reWorld) rulesPage(user, chat int64) reMsg {
	w.t.Helper()
	w.say(user, "/start", 0)
	p := w.panel(user)
	if a := w.click(user, p.MessageID, "sel:"+strconv.FormatInt(chat, 10)); a != "" {
		w.t.Fatalf("select group refused: %s", a)
	}
	p = w.panel(user)
	if a := w.click(user, p.MessageID, w.btn(p, "自定义规则")); a != "" {
		w.t.Fatalf("open rules refused: %s", a)
	}
	return w.panel(user)
}

// startAdd presses 新增规则 on the rules page and returns the pattern prompt.
func (w *reWorld) startAdd(user int64, page reMsg) reMsg {
	w.t.Helper()
	if a := w.click(user, page.MessageID, w.btn(page, "新增")); a != "" {
		w.t.Fatalf("add refused: %s", a)
	}
	return w.panel(user)
}

// fillAdd replies the pattern and picks kind, scope and action by their labels.
// It returns the confirmation screen without confirming.
func (w *reWorld) fillAdd(user int64, prompt reMsg, pattern, kind, scope, action string) reMsg {
	w.t.Helper()
	w.say(user, pattern, prompt.MessageID)
	for _, label := range []string{kind, scope, action} {
		p := w.panel(user)
		if a := w.click(user, p.MessageID, w.btn(p, label)); a != "" {
			w.t.Fatalf("choose %s refused: %s", label, a)
		}
	}
	return w.panel(user)
}
