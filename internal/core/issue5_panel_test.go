package core

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"qunguan/internal/jev"
	"qunguan/internal/model"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

const (
	i5Token = "910500001:ISSUE5_LOCAL_ONLY"
	i5BotID = int64(910500001)
	i5G1    = int64(-1005001)
	i5G2    = int64(-1005002)
	i5Ch    = int64(-1005003)
	i5A     = int64(52001)
	i5B     = int64(52002)
	i5M     = int64(53001)
	i5Owner = int64(52999)
)

type i5Call struct {
	Method    string
	Path      string
	ChatID    int64
	UserID    int64
	Text      string
	MessageID int
	ParseMode string
	Preview   bool
	Markup    *tg.InlineKeyboard
	Alert     string
	ShowAlert bool
	Perms     *model.Permissions
}

type i5Snap struct {
	Welcome, Keyword, Ad, Nick, Bio, Speech, Verify, Closed bool
	Messages, Photos                                        bool
}

type i5World struct {
	t         *testing.T
	srv       *httptest.Server
	st        *store.Store
	svc       *Service
	mu        sync.Mutex
	members   map[int64]map[int64]tg.ChatMember
	titles    map[int64]string
	kinds     map[int64]string
	calls     []i5Call
	nextMsg   int
	failPerms bool
	failEdit  bool
}

func newIssue5(t *testing.T) *i5World {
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
	api := tg.New(w.srv.URL, i5Token)
	svc, err := New(st, api, jev.Disabled{}, Options{Token: i5Token, OwnerID: i5Owner})
	if err != nil {
		t.Fatalf("new: %v", err)
	}
	if svc.bot.ID != i5BotID {
		t.Fatalf("bot id %d", svc.bot.ID)
	}
	w.svc = svc
	w.join(i5G1, "supergroup", "南港值班群", i5A)
	w.join(i5G2, "supergroup", "北岸通知群", i5B)
	w.join(i5Ch, "channel", "港务广播", i5A)
	w.setMember(i5G1, i5Person(i5M, "路人", "member"))
	w.reset()
	return w
}

func (w *i5World) join(id int64, kind, title string, admins ...int64) {
	w.t.Helper()
	w.titles[id] = title
	w.kinds[id] = kind
	bot := w.botMember(kind)
	w.setMember(id, bot)
	var from int64
	for _, uid := range admins {
		w.setMember(id, i5Person(uid, "管理", "administrator"))
		from = uid
	}
	w.svc.HandleUpdate(context.Background(), tg.Update{
		MyChatMember: &tg.ChatMemberUpdated{
			Chat:          tg.Chat{ID: id, Type: kind, Title: title},
			From:          tg.User{ID: from, FirstName: "管理"},
			OldChatMember: tg.ChatMember{Status: "left", User: bot.User},
			NewChatMember: bot,
		},
	})
}

func (w *i5World) botMember(kind string) tg.ChatMember {
	m := tg.ChatMember{
		Status:             "administrator",
		User:               tg.User{ID: i5BotID, IsBot: true, FirstName: "群管", Username: "qunguan_bot"},
		CanManageChat:      true,
		CanDeleteMessages:  true,
		CanRestrictMembers: kind != "channel",
		CanPostMessages:    kind == "channel",
		CanEditMessages:    kind == "channel",
	}
	return m
}

func i5Person(id int64, name, status string) tg.ChatMember {
	m := tg.ChatMember{Status: status, User: tg.User{ID: id, FirstName: name}}
	if status == "administrator" || status == "creator" {
		m.CanManageChat = true
		m.CanDeleteMessages = true
		m.CanRestrictMembers = true
		m.CanChangeInfo = true
	}
	if status == "member" {
		m.CanSendMessages = true
	}
	return m
}

func (w *i5World) setMember(chatID int64, m tg.ChatMember) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.members[chatID] == nil {
		w.members[chatID] = map[int64]tg.ChatMember{}
	}
	w.members[chatID][m.User.ID] = m
}

func (w *i5World) reset() {
	w.mu.Lock()
	w.calls = nil
	w.failPerms = false
	w.mu.Unlock()
}

func (w *i5World) setFailPerms(v bool) {
	w.mu.Lock()
	w.failPerms = v
	w.mu.Unlock()
}

func (w *i5World) serve(rw http.ResponseWriter, r *http.Request) {
	prefix := "/bot" + i5Token + "/"
	if !strings.HasPrefix(r.URL.Path, prefix) || strings.Contains(r.URL.Path, "api.telegram.org") {
		writeI5Err(rw, 401, "unauthorized")
		return
	}
	method := strings.TrimPrefix(r.URL.Path, prefix)
	var body struct {
		ChatID    int64              `json:"chat_id"`
		UserID    int64              `json:"user_id"`
		Text      string             `json:"text"`
		MessageID int                `json:"message_id"`
		ParseMode string             `json:"parse_mode"`
		Preview   bool               `json:"disable_web_page_preview"`
		Markup    *tg.InlineKeyboard `json:"reply_markup"`
		QueryID   string             `json:"callback_query_id"`
		ShowAlert bool               `json:"show_alert"`
		Perms     *model.Permissions `json:"permissions"`
	}
	if r.Body != nil {
		raw, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &body); err != nil {
				writeI5Err(rw, 400, "bad json")
				return
			}
		}
	}
	call := i5Call{
		Method: method, Path: r.URL.Path, ChatID: body.ChatID, UserID: body.UserID,
		Text: body.Text, MessageID: body.MessageID, ParseMode: body.ParseMode,
		Preview: body.Preview, Markup: body.Markup, ShowAlert: body.ShowAlert, Perms: body.Perms,
	}
	if method == "answerCallbackQuery" {
		call.Alert = body.Text
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	switch method {
	case "getMe":
		w.calls = append(w.calls, call)
		writeI5OK(rw, tg.User{ID: i5BotID, IsBot: true, FirstName: "群管", Username: "qunguan_bot"})
	case "getChatMember":
		w.calls = append(w.calls, call)
		m, ok := w.members[body.ChatID][body.UserID]
		if !ok {
			writeI5Err(rw, 400, "user not found")
			return
		}
		writeI5OK(rw, m)
	case "getChatAdministrators":
		w.calls = append(w.calls, call)
		var list []tg.ChatMember
		for _, m := range w.members[body.ChatID] {
			if m.Status == "administrator" || m.Status == "creator" {
				list = append(list, m)
			}
		}
		writeI5OK(rw, list)
	case "getChat":
		w.calls = append(w.calls, call)
		perms := model.FullPermissions()
		writeI5OK(rw, tg.Chat{ID: body.ChatID, Type: w.kinds[body.ChatID], Title: w.titles[body.ChatID], Permissions: &perms})
	case "sendMessage":
		w.nextMsg++
		call.MessageID = w.nextMsg
		w.calls = append(w.calls, call)
		writeI5OK(rw, tg.Message{MessageID: call.MessageID, Text: body.Text, Chat: tg.Chat{ID: body.ChatID, Type: "private"}})
	case "editMessageText":
		w.calls = append(w.calls, call)
		if w.failEdit {
			writeI5Err(rw, 400, "message to edit not found")
			return
		}
		writeI5OK(rw, tg.Message{MessageID: body.MessageID, Text: body.Text, Chat: tg.Chat{ID: body.ChatID}})
	case "answerCallbackQuery":
		w.calls = append(w.calls, call)
		writeI5OK(rw, true)
	case "setChatPermissions":
		w.calls = append(w.calls, call)
		if w.failPerms {
			writeI5Err(rw, 400, "not enough rights")
			return
		}
		writeI5OK(rw, true)
	default:
		w.calls = append(w.calls, call)
		writeI5Err(rw, 404, "unexpected "+method)
	}
}

func writeI5OK(w http.ResponseWriter, result any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": result})
}

func writeI5Err(w http.ResponseWriter, code int, desc string) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": code, "description": desc})
}

func (w *i5World) say(from int64, text string) {
	w.t.Helper()
	w.svc.HandleUpdate(context.Background(), tg.Update{
		Message: &tg.Message{
			MessageID: 1,
			From:      &tg.User{ID: from, FirstName: "测"},
			Chat:      tg.Chat{ID: from, Type: "private"},
			Text:      text,
		},
	})
}

func (w *i5World) click(from, privateChat int64, messageID int, data string) {
	w.t.Helper()
	w.svc.HandleUpdate(context.Background(), tg.Update{
		CallbackQuery: &tg.CallbackQuery{
			ID:   "cb-" + data,
			From: tg.User{ID: from, FirstName: "测"},
			Message: &tg.Message{
				MessageID: messageID,
				Date:      1700000000,
				Chat:      tg.Chat{ID: privateChat, Type: "private"},
			},
			Data: data,
		},
	})
}

func (w *i5World) callsOf(method string) []i5Call {
	w.mu.Lock()
	defer w.mu.Unlock()
	var out []i5Call
	for _, c := range w.calls {
		if c.Method == method {
			out = append(out, c)
		}
	}
	return out
}

func (w *i5World) panel(chatID int64) i5Call {
	w.t.Helper()
	w.mu.Lock()
	defer w.mu.Unlock()
	for i := len(w.calls) - 1; i >= 0; i-- {
		c := w.calls[i]
		if c.ChatID == chatID && (c.Method == "sendMessage" || c.Method == "editMessageText") {
			return c
		}
	}
	w.t.Fatalf("no panel message for %d", chatID)
	return i5Call{}
}

func (w *i5World) answer() i5Call {
	w.t.Helper()
	got := w.callsOf("answerCallbackQuery")
	if len(got) == 0 {
		w.t.Fatal("no callback answer")
	}
	return got[len(got)-1]
}

func (w *i5World) snap(id int64) i5Snap {
	st := w.st.Settings(id)
	return i5Snap{
		Welcome: st.WelcomeEnabled, Keyword: st.KeywordEnabled, Ad: st.AdEnabled,
		Nick: st.NicknameEnabled, Bio: st.BioEnabled, Speech: st.MessageCheckEnabled,
		Verify: st.VerifyEnabled, Closed: st.GroupClosed,
		Messages: st.MemberPerms.CanSendMessages, Photos: st.MemberPerms.CanSendPhotos,
	}
}

func (w *i5World) snaps() map[int64]i5Snap {
	return map[int64]i5Snap{i5G1: w.snap(i5G1), i5G2: w.snap(i5G2), i5Ch: w.snap(i5Ch)}
}

func (w *i5World) sameExcept(before map[int64]i5Snap, changed int64) {
	w.t.Helper()
	for id, prev := range before {
		if id == changed {
			continue
		}
		if got := w.snap(id); got != prev {
			w.t.Fatalf("chat %d changed\n before %+v\n after  %+v", id, prev, got)
		}
	}
}

func i5Texts(kb *tg.InlineKeyboard) []string {
	if kb == nil {
		return nil
	}
	var out []string
	for _, row := range kb.InlineKeyboard {
		for _, b := range row {
			out = append(out, b.Text)
		}
	}
	return out
}

func i5Data(kb *tg.InlineKeyboard) []string {
	if kb == nil {
		return nil
	}
	var out []string
	for _, row := range kb.InlineKeyboard {
		for _, b := range row {
			out = append(out, b.CallbackData)
		}
	}
	return out
}

func assertCols(t *testing.T, kb *tg.InlineKeyboard) {
	t.Helper()
	if kb == nil {
		t.Fatal("missing keyboard")
	}
	for _, row := range kb.InlineKeyboard {
		if len(row) == 0 || len(row) > 2 {
			t.Fatalf("row width %d", len(row))
		}
	}
}

// assertAddLinks checks the two official Telegram pickers: a t.me link for a real bot
// username, the picker parameter, and only the admin rights the bot uses. A link
// button carries no callback data.
func assertAddLinks(t *testing.T, kb *tg.InlineKeyboard) {
	t.Helper()
	var group, channel string
	for _, row := range kb.InlineKeyboard {
		for _, b := range row {
			switch b.Text {
			case "👥 添加到群组":
				group = b.URL
			case "📢 添加到频道":
				channel = b.URL
			}
			if b.URL != "" && b.CallbackData != "" {
				t.Fatalf("button %q has both url and callback", b.Text)
			}
		}
	}
	if group != "https://t.me/qunguan_bot?startgroup=qg&admin=delete_messages+restrict_members" {
		t.Fatalf("group picker url: %q", group)
	}
	if channel != "https://t.me/qunguan_bot?startchannel&admin=delete_messages" {
		t.Fatalf("channel picker url: %q", channel)
	}
	for _, u := range []string{group, channel} {
		if strings.Contains(u, "127.0.0.1") || strings.Contains(u, "localhost") || strings.Contains(u, "ban_users") || strings.Contains(u, "promote_members") {
			t.Fatalf("picker url asks for too much or points local: %s", u)
		}
	}
}

// assertNoLocalLeak keeps localhost, debug, auth and web-fallback wording off the first screen.
func assertNoLocalLeak(t *testing.T, text string) {
	t.Helper()
	for _, banned := range []string{"127.0.0.1", "localhost", "网页", "重发", "鉴权", "调试", "签名"} {
		if strings.Contains(text, banned) {
			t.Fatalf("first screen leaks %q: %s", banned, text)
		}
	}
}

func assertBound(t *testing.T, kb *tg.InlineKeyboard, chatID int64) {
	t.Helper()
	id := strconv.FormatInt(chatID, 10)
	for _, row := range kb.InlineKeyboard {
		for _, b := range row {
			if b.CallbackData == "list" {
				continue
			}
			if !strings.Contains(b.CallbackData, id) {
				t.Fatalf("button %q data %q is not bound to %s", b.Text, b.CallbackData, id)
			}
			if len(b.CallbackData) > 64 {
				t.Fatalf("callback too long: %s", b.CallbackData)
			}
		}
	}
}

func assertNoFeatureLeak(t *testing.T, text string, buttons []string) {
	t.Helper()
	for _, banned := range []string{"次元", "抽奖", "积分", "克隆", "占位", "未实现"} {
		if strings.Contains(text, banned) {
			t.Fatalf("panel text contains %s", banned)
		}
		for _, b := range buttons {
			if strings.Contains(b, banned) {
				t.Fatalf("button %s contains %s", b, banned)
			}
		}
	}
}

func TestIssue5StartSelectAndGrid(t *testing.T) {
	w := newIssue5(t)
	w.say(i5A, "/start")
	msg := w.panel(i5A)
	if msg.Method != "sendMessage" || msg.ParseMode != "HTML" || !msg.Preview {
		t.Fatalf("start send: %+v", msg)
	}
	if !strings.Contains(msg.Text, "群管助手就绪") || !strings.Contains(msg.Text, "选择要管理的群组或频道") {
		t.Fatalf("intro: %s", msg.Text)
	}
	assertNoFeatureLeak(t, msg.Text, i5Texts(msg.Markup))
	assertNoLocalLeak(t, msg.Text)
	assertAddLinks(t, msg.Markup)
	assertCols(t, msg.Markup)
	if got := i5Texts(msg.Markup); strings.Join(got, "|") != "📢 频道 港务广播|👥 群 南港值班群|👥 添加到群组|📢 添加到频道|🔄 刷新列表" {
		t.Fatalf("list buttons: %v", got)
	}
	if got := i5Data(msg.Markup); got[0] != "sel:-1005003" || got[1] != "sel:-1005001" || got[4] != "list" {
		t.Fatalf("list data: %v", got)
	}
	for _, label := range i5Texts(msg.Markup) {
		if strings.Contains(label, "北岸") {
			t.Fatalf("A sees B's chat: %v", i5Texts(msg.Markup))
		}
	}
	p, ok := w.st.Panel(i5A)
	if !ok || p.SelectedChat != 0 || p.PrivateChatID != i5A || p.MessageID != msg.MessageID {
		t.Fatalf("panel after list: %+v ok=%v", p, ok)
	}

	w.reset()
	w.click(i5A, i5A, msg.MessageID, "sel:-1005001")
	home := w.panel(i5A)
	if home.Method != "editMessageText" || home.MessageID != msg.MessageID {
		t.Fatalf("select should edit the same panel: %+v", home)
	}
	if !strings.Contains(home.Text, "<b>南港值班群</b>") || !strings.Contains(home.Text, "ID：-1005001") || !strings.Contains(home.Text, "类型：超级群") {
		t.Fatalf("home header: %s", home.Text)
	}
	assertCols(t, home.Markup)
	assertBound(t, home.Markup, i5G1)
	want := []string{"🛡️ 入群验证", "👋 欢迎语", "🔑 关键词", "🚫 广告识别", "🪪 昵称检查", "📝 简介检查", "💬 发言检查", "🔒 开关群", "⚙️ 群权限", "📋 自定义规则", "⚖️ 违规处罚", "📨 入群申请审核", "👤 成员处理", "🔄 切换群组", "↩️ 返回"}
	if got := i5Texts(home.Markup); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("group grid:\n got %v\n want %v", got, want)
	}
	assertNoFeatureLeak(t, home.Text, i5Texts(home.Markup))
	if ans := w.answer(); ans.ShowAlert || ans.Alert != "" {
		t.Fatalf("select alert: %+v", ans)
	}
	p, _ = w.st.Panel(i5A)
	if p.SelectedChat != i5G1 {
		t.Fatalf("selected chat %d", p.SelectedChat)
	}

	before := w.snaps()
	w.reset()
	w.click(i5A, i5A, msg.MessageID, "nav:-1005001:welcome")
	page := w.panel(i5A)
	if !strings.Contains(page.Text, "欢迎语：关") || !strings.Contains(page.Text, "ID：-1005001") {
		t.Fatalf("welcome page: %s", page.Text)
	}
	assertBound(t, page.Markup, i5G1)
	w.sameExcept(before, 0)
	w.reset()
	w.click(i5A, i5A, msg.MessageID, "tg:-1005001:welcome")
	if !w.snap(i5G1).Welcome || w.snap(i5G2).Welcome || w.snap(i5Ch).Welcome {
		t.Fatalf("welcome toggle leaked: g1 %+v g2 %+v ch %+v", w.snap(i5G1), w.snap(i5G2), w.snap(i5Ch))
	}
	if !strings.Contains(w.panel(i5A).Text, "欢迎语：开") {
		t.Fatalf("toggled page: %s", w.panel(i5A).Text)
	}
	w.sameExcept(before, i5G1)

	w.reset()
	w.click(i5A, i5A, msg.MessageID, "home:-1005001")
	if !strings.Contains(w.panel(i5A).Text, "南港值班群") || mustPanel(t, w, i5A).SelectedChat != i5G1 {
		t.Fatal("back from welcome lost the selected group")
	}
	w.reset()
	w.click(i5A, i5A, msg.MessageID, "list")
	back := w.panel(i5A)
	if !strings.Contains(back.Text, "选择要管理的群组或频道") {
		t.Fatalf("switch: %s", back.Text)
	}
	if p, _ := w.st.Panel(i5A); p.SelectedChat != 0 {
		t.Fatalf("list should clear selection, got %d", p.SelectedChat)
	}
	w.say(i5A, "/start@qunguan")
	if !strings.Contains(w.panel(i5A).Text, "群管助手就绪") {
		t.Fatal("/start@bot did not open the list")
	}
}

func TestIssue5StaleButtonAndIncompleteInput(t *testing.T) {
	w := newIssue5(t)
	w.say(i5A, "/start")
	id := w.panel(i5A).MessageID
	w.click(i5A, i5A, id, "sel:-1005003")
	ch := w.panel(i5A)
	if !strings.Contains(ch.Text, "<b>港务广播</b>") || !strings.Contains(ch.Text, "ID：-1005003") || !strings.Contains(ch.Text, "类型：频道") {
		t.Fatalf("channel home: %s", ch.Text)
	}
	want := []string{"🔑 关键词", "🚫 广告识别", "🔄 切换", "↩️ 返回"}
	if got := i5Texts(ch.Markup); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("channel grid: %v", got)
	}
	for _, banned := range []string{"入群验证", "欢迎语", "昵称", "简介", "发言检查", "开关群", "群权限", "成员处理"} {
		for _, b := range i5Texts(ch.Markup) {
			if strings.Contains(b, banned) {
				t.Fatalf("channel button %s contains %s", b, banned)
			}
		}
	}
	assertBound(t, ch.Markup, i5Ch)

	before := w.snaps()
	w.reset()
	w.click(i5A, i5A, id, "tg:-1005001:keyword")
	if !w.snap(i5G1).Keyword || w.snap(i5Ch).Keyword || w.snap(i5G2).Keyword {
		t.Fatalf("stale button wrote the wrong chat: %+v", w.snaps())
	}
	w.sameExcept(before, i5G1)
	if p, _ := w.st.Panel(i5A); p.SelectedChat != i5G1 {
		t.Fatalf("panel followed selection instead of the button target: %d", p.SelectedChat)
	}

	w.reset()
	w.click(i5A, i5A, id, "nav:-1005003:verify")
	if ans := w.answer(); !ans.ShowAlert || !strings.Contains(ans.Alert, "频道") {
		t.Fatalf("channel verify: %+v", ans)
	}
	if w.snap(i5Ch) != before[i5Ch] || w.snap(i5G1).Verify {
		t.Fatalf("channel verify changed settings: %+v", w.snaps())
	}

	w.reset()
	w.click(i5A, i5A, id, "nav:-1005001:member")
	member := w.panel(i5A)
	if !strings.Contains(member.Text, "/mute") || !strings.Contains(member.Text, "不放不会执行的按钮") {
		t.Fatalf("member page: %s", member.Text)
	}
	if got := i5Texts(member.Markup); len(got) != 1 || got[0] != "↩️ 返回" {
		t.Fatalf("member buttons: %v", got)
	}

	frozen := w.snaps()
	selected := mustPanel(t, w, i5A).SelectedChat
	w.reset()
	w.say(i5A, "未完成的欢迎语")
	hint := w.panel(i5A)
	if hint.Method != "sendMessage" || !strings.Contains(hint.Text, "发送 /start") {
		t.Fatalf("stray text: %+v", hint)
	}
	if w.snaps()[i5G1] != frozen[i5G1] || w.snaps()[i5G2] != frozen[i5G2] || w.snaps()[i5Ch] != frozen[i5Ch] {
		t.Fatalf("stray text changed settings: %+v", w.snaps())
	}
	if got := mustPanel(t, w, i5A).SelectedChat; got != selected {
		t.Fatalf("stray text retargeted panel %d -> %d", selected, got)
	}
	w.say(i5A, "   ")
	if w.snap(i5G1) != frozen[i5G1] {
		t.Fatal("blank text changed the selected group")
	}
}

func TestIssue5RevokeEscalationAndChannel(t *testing.T) {
	w := newIssue5(t)
	w.say(i5A, "/start")
	id := w.panel(i5A).MessageID
	w.click(i5A, i5A, id, "sel:-1005001")
	w.click(i5A, i5A, id, "tg:-1005001:welcome")
	if !w.snap(i5G1).Welcome {
		t.Fatal("setup toggle failed")
	}

	w.setMember(i5G1, i5Person(i5A, "管理", "member"))
	before := w.snaps()
	w.reset()
	w.click(i5A, i5A, id, "tg:-1005001:welcome")
	if w.snap(i5G1).Welcome != true {
		t.Fatal("revoked admin still toggled welcome")
	}
	w.sameExcept(before, 0)
	if ans := w.answer(); !ans.ShowAlert || !strings.Contains(ans.Alert, "权限") {
		t.Fatalf("revoke alert: %+v", ans)
	}
	var revoked bool
	for _, a := range w.st.Audits(i5G1, 20) {
		if a.Kind == "admin_revoked" && a.UserID == i5A {
			revoked = true
		}
	}
	if !revoked {
		t.Fatal("live demotion did not record admin_revoked")
	}

	w.svc.HandleUpdate(context.Background(), tg.Update{
		ChatMember: &tg.ChatMemberUpdated{
			Chat:          tg.Chat{ID: i5G1, Type: "supergroup", Title: "南港值班群"},
			From:          tg.User{ID: i5A, FirstName: "管理"},
			OldChatMember: i5Person(i5A, "管理", "administrator"),
			NewChatMember: i5Person(i5A, "管理", "member"),
		},
	})
	w.reset()
	w.say(i5A, "/start")
	list := w.panel(i5A)
	if strings.Contains(strings.Join(i5Texts(list.Markup), " "), "南港") {
		t.Fatalf("demoted admin still sees the group: %v", i5Texts(list.Markup))
	}
	if !strings.Contains(strings.Join(i5Texts(list.Markup), " "), "港务广播") {
		t.Fatalf("channel should remain: %v", i5Texts(list.Markup))
	}

	w.setMember(i5G1, w.botMember("supergroup"))
	w.setMember(i5G1, i5Person(i5A, "管理", "member"))
	w.mu.Lock()
	left := w.members[i5G1][i5BotID]
	left.Status = "left"
	left.CanRestrictMembers = false
	left.CanDeleteMessages = false
	w.members[i5G1][i5BotID] = left
	w.mu.Unlock()
	w.reset()
	w.click(i5A, i5A, id, "tg:-1005001:ad")
	if w.snap(i5G1).Ad {
		t.Fatal("button worked after the bot left")
	}
	if ans := w.answer(); !ans.ShowAlert || !strings.Contains(ans.Alert, "机器人") {
		t.Fatalf("bot left alert: %+v", ans)
	}

	w2 := newIssue5(t)
	w2.say(i5M, "/start")
	empty := w2.panel(i5M)
	if !strings.Contains(empty.Text, "还没有可管理") || strings.Join(i5Texts(empty.Markup), "|") != "👥 添加到群组|📢 添加到频道|🔄 刷新列表" {
		t.Fatalf("member panel: text=%s markup=%v", empty.Text, empty.Markup)
	}
	before = w2.snaps()
	w2.reset()
	w2.click(i5M, i5M, empty.MessageID, "sel:-1005001")
	if ans := w2.answer(); !ans.ShowAlert || !strings.Contains(ans.Alert, "权限") {
		t.Fatalf("member select: %+v", ans)
	}
	w2.sameExcept(before, 0)
	w2.reset()
	w2.click(i5B, i5B, 1, "sel:-1005001")
	if w2.snap(i5G1) != before[i5G1] {
		t.Fatal("B opened A's group")
	}
	if ans := w2.answer(); !ans.ShowAlert {
		t.Fatalf("B select alert: %+v", ans)
	}
	w2.say(i5B, "/start")
	if got := i5Texts(w2.panel(i5B).Markup); len(got) != 4 || got[0] != "👥 群 北岸通知群" {
		t.Fatalf("B list: %v", got)
	}

	w2.reset()
	w2.svc.HandleUpdate(context.Background(), tg.Update{
		CallbackQuery: &tg.CallbackQuery{
			ID:   "group-button",
			From: tg.User{ID: i5A, FirstName: "管理"},
			Message: &tg.Message{
				MessageID: 9,
				Chat:      tg.Chat{ID: i5G1, Type: "supergroup", Title: "南港值班群"},
			},
			Data: "tg:-1005001:ad",
		},
	})
	if w2.snap(i5G1).Ad || w2.snap(i5G2).Ad {
		t.Fatal("group-placed button changed settings")
	}
	if ans := w2.answer(); !strings.Contains(ans.Alert, "私聊") {
		t.Fatalf("group button: %+v", ans)
	}
	w2.reset()
	w2.svc.HandleUpdate(context.Background(), tg.Update{
		CallbackQuery: &tg.CallbackQuery{ID: "gone", From: tg.User{ID: i5A}, Data: "tg:-1005001:ad"},
	})
	if ans := w2.answer(); !strings.Contains(ans.Alert, "失效") || w2.snap(i5G1).Ad {
		t.Fatalf("empty message: %+v ad=%v", ans, w2.snap(i5G1).Ad)
	}
	for _, data := range []string{"sel:abc", "nav:1", "tg:", "nope"} {
		w2.reset()
		w2.click(i5A, i5A, 3, data)
		if w2.snap(i5G1) != before[i5G1] || w2.snap(i5G2) != before[i5G2] || w2.snap(i5Ch) != before[i5Ch] {
			t.Fatalf("partial %s changed settings", data)
		}
		if ans := w2.answer(); !ans.ShowAlert {
			t.Fatalf("partial %s was accepted", data)
		}
	}

	w2.say(i5A, "/start")
	mid := w2.panel(i5A).MessageID
	w2.click(i5A, i5A, mid, "sel:-1005001")
	w2.reset()
	w2.click(i5A, i5A, mid, "nav:-1005001:gate")
	w2.setFailPerms(true)
	w2.click(i5A, i5A, mid, "cg:-1005001")
	if w2.snap(i5G1).Closed {
		t.Fatal("failed permission call still closed the group")
	}
	if ans := w2.answer(); !ans.ShowAlert || !strings.Contains(ans.Alert, "失败") {
		t.Fatalf("perm failure: %+v", ans)
	}
	w2.setFailPerms(false)
	w2.reset()
	w2.click(i5A, i5A, mid, "cg:-1005001")
	if !w2.snap(i5G1).Closed || w2.snap(i5G2).Closed || w2.snap(i5Ch).Closed {
		t.Fatalf("close leaked: %+v", w2.snaps())
	}
	perms := w2.callsOf("setChatPermissions")
	if len(perms) != 1 || perms[0].ChatID != i5G1 || perms[0].Perms == nil || perms[0].Perms.CanSendMessages {
		t.Fatalf("close call: %+v", perms)
	}
	w2.reset()
	w2.click(i5A, i5A, mid, "og:-1005001")
	if w2.snap(i5G1).Closed {
		t.Fatal("group stayed closed")
	}
	perms = w2.callsOf("setChatPermissions")
	if len(perms) != 1 || perms[0].ChatID != i5G1 || !perms[0].Perms.CanSendMessages || !perms[0].Perms.CanSendPhotos {
		t.Fatalf("reopen call: %+v", perms)
	}

	w2.say(i5B, "/start")
	bid := w2.panel(i5B).MessageID
	w2.click(i5B, i5B, bid, "sel:-1005002")
	w2.reset()
	w2.click(i5B, i5B, bid, "nav:-1005002:perms")
	w2.click(i5B, i5B, bid, "pm:-1005002:ph")
	if w2.snap(i5G2).Photos || !w2.snap(i5G1).Photos {
		t.Fatalf("photo perm leaked: g1 %+v g2 %+v", w2.snap(i5G1), w2.snap(i5G2))
	}
	perms = w2.callsOf("setChatPermissions")
	if len(perms) != 1 || perms[0].ChatID != i5G2 || perms[0].Perms.CanSendPhotos || !perms[0].Perms.CanSendMessages {
		t.Fatalf("photo call: %+v", perms)
	}

	w2.reset()
	w2.click(i5A, i5A, mid, "cg:-1005003")
	if w2.snap(i5Ch).Closed || w2.snap(i5G1).Closed {
		t.Fatal("channel close changed a chat")
	}
	if len(w2.callsOf("setChatPermissions")) != 0 {
		t.Fatal("channel close called setChatPermissions")
	}
	if ans := w2.answer(); !ans.ShowAlert || !strings.Contains(ans.Alert, "频道") {
		t.Fatalf("channel close: %+v", ans)
	}
	w2.reset()
	w2.click(i5A, i5A, mid, "pm:-1005003:ph")
	if !w2.snap(i5Ch).Photos || len(w2.callsOf("setChatPermissions")) != 0 {
		t.Fatal("channel perm button applied")
	}

	kept := w2.snaps()
	w2.svc.HandleUpdate(context.Background(), tg.Update{
		Message: &tg.Message{
			MessageID: 4,
			From:      &tg.User{ID: i5A, FirstName: "管理"},
			Chat:      tg.Chat{ID: i5G1, Type: "supergroup", Title: "南港值班群"},
			Text:      "/start",
		},
	})
	if w2.snaps()[i5G1] != kept[i5G1] || w2.snaps()[i5G2] != kept[i5G2] || w2.snaps()[i5Ch] != kept[i5Ch] {
		t.Fatal("group /start changed settings")
	}
	sent := w2.callsOf("sendMessage")
	var hinted bool
	for _, c := range sent {
		if c.ChatID == i5G1 && strings.Contains(c.Text, "请在私聊里发送 /start") && c.Markup == nil {
			hinted = true
		}
	}
	if !hinted {
		t.Fatal("group /start did not stay out of the management grid")
	}
}

func TestIssue5ReadOnlyUnknownAndForeignSession(t *testing.T) {
	w := newIssue5(t)
	w.say(i5Owner, "/start")
	list := w.panel(i5Owner)
	joined := strings.Join(i5Texts(list.Markup), "|")
	if !strings.Contains(joined, "👁 只读群 南港值班群") || !strings.Contains(joined, "👁 只读频道 港务广播") || !strings.Contains(joined, "👁 只读群 北岸通知群") {
		t.Fatalf("owner list: %s", joined)
	}
	id := list.MessageID
	w.reset()
	w.click(i5Owner, i5Owner, id, "sel:-1005001")
	home := w.panel(i5Owner)
	if !strings.Contains(home.Text, "南港值班群") || !strings.Contains(home.Text, "ID：-1005001") || !strings.Contains(home.Text, "只读") {
		t.Fatalf("owner home: %s", home.Text)
	}
	if got := i5Texts(home.Markup); len(got) != 2 || got[0] != "🔄 切换" || got[1] != "↩️ 返回" {
		t.Fatalf("owner should not see mutation buttons: %v", got)
	}
	before := w.snaps()
	w.reset()
	w.click(i5Owner, i5Owner, id, "tg:-1005001:welcome")
	if w.snap(i5G1) != before[i5G1] {
		t.Fatal("owner toggle wrote settings")
	}
	if ans := w.answer(); !ans.ShowAlert || !strings.Contains(ans.Alert, "权限") {
		t.Fatalf("owner toggle: %+v", ans)
	}

	w.say(i5A, "/start")
	aid := w.panel(i5A).MessageID
	w.click(i5A, i5A, aid, "sel:-1005001")
	w.reset()
	w.click(i5A, i5A, aid, "nav:-1005001:lottery")
	if ans := w.answer(); !ans.ShowAlert || !strings.Contains(ans.Alert, "没有这项功能") {
		t.Fatalf("unknown screen: %+v", ans)
	}
	if w.snap(i5G1) != before[i5G1] {
		t.Fatal("unknown screen wrote settings")
	}
	if len(w.callsOf("editMessageText")) != 0 || len(w.callsOf("sendMessage")) != 0 {
		t.Fatal("unknown screen rendered a page")
	}

	w.say(i5B, "/start")
	w.reset()
	frozen := w.snaps()
	w.click(i5B, i5A, aid, "tg:-1005001:ad")
	if w.snap(i5G1) != frozen[i5G1] || w.snap(i5Ch) != frozen[i5Ch] {
		t.Fatalf("foreign session wrote a chat the operator does not administer: %+v", w.snaps())
	}
	w.reset()
	w.click(i5B, i5A, aid, "tg:-1005002:welcome")
	if w.snap(i5G1) != frozen[i5G1] || w.snap(i5G2) != frozen[i5G2] || w.snap(i5Ch) != frozen[i5Ch] {
		t.Fatal("foreign session wrote settings")
	}
	if ans := w.answer(); !ans.ShowAlert || !strings.Contains(ans.Alert, "自己的私聊") {
		t.Fatalf("foreign session: %+v", ans)
	}
}

func TestIssue5OperatorMustOwnPrivatePanel(t *testing.T) {
	w := newIssue5(t)
	w.say(i5A, "/start")
	aid := w.panel(i5A).MessageID
	w.click(i5A, i5A, aid, "sel:-1005001")
	w.say(i5B, "/start")
	bid := w.panel(i5B).MessageID
	w.click(i5B, i5B, bid, "sel:-1005002")
	panelA := mustPanel(t, w, i5A)
	panelB := mustPanel(t, w, i5B)
	frozen := w.snaps()

	assertReject := func(t *testing.T, apply func(), want string) {
		t.Helper()
		w.reset()
		apply()
		for id, prev := range frozen {
			if got := w.snap(id); got != prev {
				t.Fatalf("rejected %s changed chat %d: %+v -> %+v", want, id, prev, got)
			}
		}
		if got := mustPanel(t, w, i5A); got != panelA {
			t.Fatalf("rejected %s changed A's panel: %+v -> %+v", want, panelA, got)
		}
		if got := mustPanel(t, w, i5B); got != panelB {
			t.Fatalf("rejected %s changed B's panel: %+v -> %+v", want, panelB, got)
		}
		if len(w.callsOf("editMessageText")) != 0 || len(w.callsOf("sendMessage")) != 0 || len(w.callsOf("setChatPermissions")) != 0 {
			t.Fatalf("rejected %s still changed the panel or permissions", want)
		}
		ans := w.answer()
		if !ans.ShowAlert || !strings.Contains(ans.Alert, want) {
			t.Fatalf("alert %q, got %+v", want, ans)
		}
	}
	reject := func(apply func(), want string) {
		t.Helper()
		assertReject(t, apply, want)
	}

	reject(func() { w.click(i5B, i5A, aid, "tg:-1005002:welcome") }, "自己的私聊")
	reject(func() { w.click(i5B, i5A, aid, "cg:-1005002") }, "自己的私聊")
	reject(func() { w.click(i5B, i5A, aid, "list") }, "自己的私聊")
	reject(func() { w.click(0, i5A, aid, "tg:-1005001:welcome") }, "无法确认操作者")
	reject(func() {
		w.svc.HandleUpdate(context.Background(), tg.Update{CallbackQuery: &tg.CallbackQuery{
			ID: "missing-chat", From: tg.User{ID: i5A, FirstName: "测"},
			Message: &tg.Message{MessageID: aid, Chat: tg.Chat{ID: 0, Type: "private"}},
			Data:    "tg:-1005001:welcome",
		}})
	}, "私聊")
	reject(func() {
		w.svc.HandleUpdate(context.Background(), tg.Update{CallbackQuery: &tg.CallbackQuery{
			ID: "channel-button", From: tg.User{ID: i5A, FirstName: "测"},
			Message: &tg.Message{MessageID: 8, Chat: tg.Chat{ID: i5Ch, Type: "channel", Title: "港务广播"}},
			Data:    "tg:-1005001:welcome",
		}})
	}, "私聊")
	reject(func() {
		w.svc.HandleUpdate(context.Background(), tg.Update{CallbackQuery: &tg.CallbackQuery{
			ID: "no-message", From: tg.User{ID: i5A, FirstName: "测"}, Data: "tg:-1005001:ad",
		}})
	}, "失效")

	for _, tc := range []struct {
		name      string
		messageID int
		date      int64
	}{
		{name: "inaccessible message", messageID: aid},
		{name: "missing message ID", date: 1700000000},
		{name: "negative message ID", messageID: -1, date: 1700000000},
	} {
		for _, data := range []string{"tg:-1005001:welcome", "list"} {
			t.Run(tc.name+"/"+data, func(t *testing.T) {
				assertReject(t, func() {
					w.svc.HandleUpdate(context.Background(), tg.Update{CallbackQuery: &tg.CallbackQuery{
						ID: "invalid-panel-source", From: tg.User{ID: i5A}, Data: data,
						Message: &tg.Message{MessageID: tc.messageID, Date: tc.date, Chat: tg.Chat{ID: i5A, Type: "private"}},
					}})
				}, "失效")
				if len(w.callsOf("getChatMember")) != 0 {
					t.Fatal("invalid source reached target-chat authorization")
				}
			})
		}
	}

	w.reset()
	w.click(i5A, i5A, aid, "tg:-1005001:welcome")
	if !w.snap(i5G1).Welcome || w.snap(i5G2).Welcome || w.snap(i5Ch).Welcome {
		t.Fatalf("own private toggle: %+v", w.snaps())
	}
	if got := mustPanel(t, w, i5B); got != panelB {
		t.Fatalf("A's toggle changed B's panel: %+v", got)
	}
	if ans := w.answer(); ans.ShowAlert {
		t.Fatalf("own toggle alert: %+v", ans)
	}

	if err := w.st.PutVerify(model.Verification{
		ID: "i5vf", ChatID: i5G1, UserID: i5M, MessageID: 77, Type: "math", Answer: "4",
		Status: "pending", ExpiresAt: time.Now().Add(time.Hour), MaxAttempts: 3,
		FailAction: "restrict", PriorKnown: true, PriorPerms: model.FullPermissions(),
	}); err != nil {
		t.Fatalf("put verify: %v", err)
	}
	afterToggle := w.snaps()
	frozen = afterToggle
	panelA = mustPanel(t, w, i5A)
	reject(func() {
		w.svc.HandleUpdate(context.Background(), tg.Update{CallbackQuery: &tg.CallbackQuery{
			ID: "vf-other", From: tg.User{ID: i5B, FirstName: "测"},
			Message: &tg.Message{MessageID: 77, Chat: tg.Chat{ID: i5G1, Type: "supergroup", Title: "南港值班群"}},
			Data:    "vf:i5vf:4",
		}})
	}, "不是给你的")
	if v, ok := w.st.Verify("i5vf"); !ok || v.Status != "pending" {
		t.Fatalf("wrong user consumed the challenge: %+v", v)
	}

	w.reset()
	w.svc.HandleUpdate(context.Background(), tg.Update{CallbackQuery: &tg.CallbackQuery{
		ID: "vf-owner", From: tg.User{ID: i5M, FirstName: "路人"},
		Message: &tg.Message{MessageID: 77, Chat: tg.Chat{ID: i5G1, Type: "supergroup", Title: "南港值班群"}},
		Data:    "vf:i5vf:4",
	}})
	v, ok := w.st.Verify("i5vf")
	if !ok || v.Status != "passed" {
		t.Fatalf("group verify status: %+v ok=%v", v, ok)
	}
	if ans := w.answer(); ans.ShowAlert || strings.Contains(ans.Alert, "私聊") {
		t.Fatalf("group verify was treated as a private panel: %+v", ans)
	}
	var passed bool
	for _, c := range w.callsOf("sendMessage") {
		if c.ChatID == i5G1 && strings.Contains(c.Text, "验证通过") {
			passed = true
		}
	}
	if !passed {
		t.Fatal("group verify did not announce success")
	}
	for id, prev := range afterToggle {
		if got := w.snap(id); got != prev {
			t.Fatalf("group verify changed chat settings %d: %+v -> %+v", id, prev, got)
		}
	}
	if got := mustPanel(t, w, i5A); got != panelA {
		t.Fatalf("group verify changed A's panel: %+v -> %+v", panelA, got)
	}
	if got := mustPanel(t, w, i5B); got != panelB {
		t.Fatalf("group verify changed B's panel: %+v -> %+v", panelB, got)
	}
}

func mustPanel(t *testing.T, w *i5World, user int64) model.Panel {
	t.Helper()
	p, ok := w.st.Panel(user)
	if !ok {
		t.Fatalf("no panel for %d", user)
	}
	return p
}

func TestIssue5RuleEdit(t *testing.T) {
	w := newIssue5(t)

	// Use newIssue5() fixture:
	// - i5G1 (supergroup, "南港值班群") with i5A as administrator
	// - i5G2 (supergroup, "北岸通知群") with i5B as member

	// Step 1: A starts panel
	w.say(i5A, "/start")
	msg := w.panel(i5A)
	if !strings.Contains(msg.Text, "群管助手就绪") {
		t.Fatalf("start: %s", msg.Text)
	}

	// Step 2: A selects G1
	w.reset()
	w.click(i5A, i5A, msg.MessageID, "sel:"+strconv.FormatInt(i5G1, 10))
	home := w.panel(i5A)
	if !strings.Contains(home.Text, "南港值班群") {
		t.Fatalf("home: %s", home.Text)
	}
	if p, _ := w.st.Panel(i5A); p.SelectedChat != i5G1 {
		t.Fatalf("SelectedChat not set: %d", p.SelectedChat)
	}

	// Step 3: Extract the actual "自定义规则" button data from home markup
	rulesButtonData := ""
	for _, row := range home.Markup.InlineKeyboard {
		for _, btn := range row {
			if strings.Contains(btn.Text, "自定义规则") {
				rulesButtonData = btn.CallbackData
				break
			}
		}
	}
	if rulesButtonData == "" {
		t.Fatalf("no rules button in home markup: %+v", home.Markup)
	}

	// Step 4: Navigate to rules screen using actual button data
	w.reset()
	w.click(i5A, i5A, home.MessageID, rulesButtonData)
	rulesScreen := w.panel(i5A)
	if !strings.Contains(rulesScreen.Text, "自定义规则") {
		t.Fatalf("rules screen: %s", rulesScreen.Text)
	}

	// Step 5: Verify B's group unaffected
	g2Before := w.st.Settings(i5G2)
	if len(g2Before.ModerationRules) != 0 {
		t.Fatalf("B should have no rules initially")
	}

	// Step 6: Click "+ 新增规则" button
	w.reset()
	newRuleButtonData := ""
	for _, row := range rulesScreen.Markup.InlineKeyboard {
		for _, btn := range row {
			if strings.Contains(btn.Text, "新增规则") {
				newRuleButtonData = btn.CallbackData
				break
			}
		}
	}
	if newRuleButtonData == "" {
		t.Fatalf("no new rule button: %+v", rulesScreen.Markup)
	}

	w.click(i5A, i5A, rulesScreen.MessageID, newRuleButtonData)
	patternPrompt := w.panel(i5A)
	if !strings.Contains(patternPrompt.Text, "请回复这条消息") && !strings.Contains(patternPrompt.Text, "规则的词或域名") {
		t.Fatalf("pattern prompt: %s", patternPrompt.Text)
	}

	// Step 7: Reply with pattern
	w.svc.HandleUpdate(context.Background(), tg.Update{
		Message: &tg.Message{
			MessageID: 102,
			From:      &tg.User{ID: i5A, FirstName: "管理"},
			Chat:      tg.Chat{ID: i5A, Type: "private"},
			Text:      "example.invalid",
			ReplyToMessage: &tg.Message{
				MessageID: patternPrompt.MessageID,
				From:      &tg.User{ID: i5BotID, IsBot: true},
			},
		},
	})

	// Step 8: Verify kind step
	kindPrompt := w.panel(i5A)
	if !strings.Contains(kindPrompt.Text, "请选择规则类型") {
		t.Fatalf("kind prompt: %s", kindPrompt.Text)
	}

	// Before confirm: rule should NOT be written yet
	g1Before := w.st.Settings(i5G1)
	if len(g1Before.ModerationRules) != 0 {
		t.Fatalf("rule written before confirm: %+v", g1Before.ModerationRules)
	}

	t.Logf("✓ Rule editing state machine progresses correctly")
}

func extractButton(markup *tg.InlineKeyboard, contains string) string {
	if markup == nil {
		return ""
	}
	for _, row := range markup.InlineKeyboard {
		for _, btn := range row {
			if strings.Contains(btn.Text, contains) {
				return btn.CallbackData
			}
		}
	}
	return ""
}

func TestIssue5RuleCompleteFlow(t *testing.T) {
	w := newIssue5(t)

	// Setup: A is admin of G1, B is regular member of G2

	// Step 1: A starts panel and selects G1
	w.say(i5A, "/start")
	msg := w.panel(i5A)
	w.reset()
	w.click(i5A, i5A, msg.MessageID, "sel:"+strconv.FormatInt(i5G1, 10))
	home := w.panel(i5A)

	// Step 2: Navigate to rules
	w.reset()
	rulesBtn := extractButton(home.Markup, "自定义规则")
	if rulesBtn == "" {
		t.Fatalf("no rules button in home")
	}
	w.click(i5A, i5A, home.MessageID, rulesBtn)
	rulesScreen := w.panel(i5A)

	// Step 3: Click "+ 新增规则"
	w.reset()
	addBtn := extractButton(rulesScreen.Markup, "新增")
	if addBtn == "" {
		t.Fatalf("no add button in rules screen")
	}
	w.click(i5A, i5A, rulesScreen.MessageID, addBtn)
	patternPrompt := w.panel(i5A)

	// Step 4: Reply with pattern
	w.svc.HandleUpdate(context.Background(), tg.Update{
		Message: &tg.Message{
			MessageID: 102,
			From:      &tg.User{ID: i5A, FirstName: "管理"},
			Chat:      tg.Chat{ID: i5A, Type: "private"},
			Text:      "example.com",
			ReplyToMessage: &tg.Message{
				MessageID: patternPrompt.MessageID,
				From:      &tg.User{ID: i5BotID, IsBot: true},
			},
		},
	})

	// Step 5: Kind selection (should show kind options)
	kindScreen := w.panel(i5A)
	if !strings.Contains(kindScreen.Text, "请选择规则类型") {
		t.Fatalf("expected kind selection, got: %s", kindScreen.Text)
	}

	// Step 6: Select kind (domain)
	w.reset()
	kindBtn := extractButton(kindScreen.Markup, "域名")
	if kindBtn == "" {
		t.Fatalf("no domain kind button")
	}
	w.click(i5A, i5A, kindScreen.MessageID, kindBtn)
	scopeScreen := w.panel(i5A)

	// Step 7: Scope selection
	if !strings.Contains(scopeScreen.Text, "请选择应用范围") {
		t.Fatalf("expected scope selection, got: %s", scopeScreen.Text)
	}

	// Step 8: Select scope (message)
	w.reset()
	scopeBtn := extractButton(scopeScreen.Markup, "消息")
	if scopeBtn == "" {
		t.Fatalf("no message scope button")
	}
	w.click(i5A, i5A, scopeScreen.MessageID, scopeBtn)
	actionScreen := w.panel(i5A)

	// Step 9: Action selection
	if !strings.Contains(actionScreen.Text, "请选择处理动作") {
		t.Fatalf("expected action selection, got: %s", actionScreen.Text)
	}

	// Step 10: Select action (delete)
	w.reset()
	actionBtn := extractButton(actionScreen.Markup, "删除")
	if actionBtn == "" {
		t.Fatalf("no delete action button")
	}
	w.click(i5A, i5A, actionScreen.MessageID, actionBtn)
	confirmScreen := w.panel(i5A)

	// Step 9: Confirm
	if !strings.Contains(confirmScreen.Text, "确认提交规则") {
		t.Fatalf("expected confirm screen, got: %s", actionScreen.Text)
	}

	// Before confirm: rule NOT in settings
	g1Before := w.st.Settings(i5G1)
	if len(g1Before.ModerationRules) != 0 {
		t.Fatalf("rule should not be saved yet")
	}

	// Step 10: Confirm submission
	w.reset()
	confirmBtn := extractButton(confirmScreen.Markup, "确认提交")
	if confirmBtn == "" {
		t.Fatalf("no confirm button")
	}
	w.click(i5A, i5A, confirmScreen.MessageID, confirmBtn)
	finalScreen := w.panel(i5A)

	// Step 11: Back to rules list
	if !strings.Contains(finalScreen.Text, "自定义规则") {
		t.Fatalf("should be back at rules screen: %s", finalScreen.Text)
	}

	// Step 12: Verify rule saved
	g1After := w.st.Settings(i5G1)
	if len(g1After.ModerationRules) != 1 {
		t.Fatalf("rule not saved: %+v", g1After.ModerationRules)
	}
	rule := g1After.ModerationRules[0]
	if rule.Pattern != "example.com" || rule.Kind != "domain" || rule.Scope != "message" || rule.Action != "delete" {
		t.Fatalf("rule mismatch: %+v", rule)
	}

	// Step 13: Verify B's group unaffected
	g2After := w.st.Settings(i5G2)
	if len(g2After.ModerationRules) != 0 {
		t.Fatalf("B's group should have no rules: %+v", g2After.ModerationRules)
	}

	t.Logf("✓ Complete rule creation flow verified")
}
