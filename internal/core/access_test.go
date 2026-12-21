package core_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"qunguan/internal/core"
	"qunguan/internal/jev"
	"qunguan/internal/model"
	"qunguan/internal/store"
	"qunguan/internal/tg"
	"qunguan/internal/tglogin"
	"qunguan/internal/web"
)

const (
	issueBot     int64 = 900000001
	issueG1      int64 = -1001001
	issueG2      int64 = -1001002
	issueChannel int64 = -1002001
	issueAdminA  int64 = 2001
	issueAdminB  int64 = 2002
	issueMember  int64 = 3001
	issueToken         = "900000001:LOCAL_SIMULATOR_TOKEN"
)

// TestIssue1AccessIsolation is the acceptance for issue 1:
// authorized listing, revoked buttons, cross-chat writes, and restart persistence.
func TestIssue1AccessIsolation(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	fake := newFakeTG()
	seedIssueChats(fake)
	svc := newIssueService(t, st, fake)

	joinBot(svc, issueG1, "supergroup", "南港值班群")
	joinBot(svc, issueG2, "supergroup", "北岸通知群")
	joinBot(svc, issueChannel, "channel", "港务广播")
	for _, id := range []int64{issueG1, issueG2, issueChannel} {
		if !auditHas(st, id, "bot_joined") {
			t.Fatalf("chat %d missing bot_joined", id)
		}
	}

	a := chatIDs(t, svc, ctx, issueAdminA)
	if !sameSet(a, []int64{issueG1, issueChannel}) {
		t.Fatalf("admin A list = %v", a)
	}
	b := chatIDs(t, svc, ctx, issueAdminB)
	if !sameSet(b, []int64{issueG2}) {
		t.Fatalf("admin B list = %v", b)
	}
	m := chatIDs(t, svc, ctx, issueMember)
	if len(m) != 0 {
		t.Fatalf("member list = %v", m)
	}

	textA := "甲群单独的欢迎"
	textB := "乙群单独的欢迎"
	if _, err := svc.PatchSettings(ctx, issueAdminA, issueG1, core.SettingsPatch{WelcomeText: &textA, WelcomeEnabled: boolPtr(true)}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PatchSettings(ctx, issueAdminB, issueG2, core.SettingsPatch{WelcomeText: &textB, WelcomeEnabled: boolPtr(true)}); err != nil {
		t.Fatal(err)
	}
	words := []string{"港务词"}
	if _, err := svc.PatchSettings(ctx, issueAdminA, issueChannel, core.SettingsPatch{KeywordEnabled: boolPtr(true), Keywords: &words}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.PatchSettings(ctx, issueAdminA, issueChannel, core.SettingsPatch{WelcomeEnabled: boolPtr(true)}); err == nil {
		t.Fatal("channel accepted a group-only setting")
	}
	if st.Settings(issueChannel).WelcomeEnabled {
		t.Fatal("channel welcome was stored")
	}
	if st.Settings(issueG1).WelcomeText != textA || st.Settings(issueG2).WelcomeText != textB {
		t.Fatal("group settings were not isolated")
	}
	if len(st.Settings(issueG1).Keywords) != 0 {
		t.Fatal("channel keywords leaked into group 1")
	}

	cross := "跨群写入"
	if _, err := svc.PatchSettings(ctx, issueAdminA, issueG2, core.SettingsPatch{WelcomeText: &cross}); err == nil {
		t.Fatal("admin A wrote group B")
	}
	if _, err := svc.PatchSettings(ctx, issueMember, issueG1, core.SettingsPatch{WelcomeText: &cross}); err == nil {
		t.Fatal("member wrote group A")
	}
	if st.Settings(issueG2).WelcomeText != textB || st.Settings(issueG1).WelcomeText != textA {
		t.Fatal("rejected write changed stored text")
	}

	svc.HandleUpdate(ctx, privateCallback(issueAdminA, "tg:"+itoa(issueG2)+":ad"))
	if st.Settings(issueG2).AdEnabled {
		t.Fatal("callback targeting another chat changed it")
	}

	svc.HandleUpdate(ctx, privateCallback(issueAdminA, "tg:"+itoa(issueG1)+":keyword"))
	if !st.Settings(issueG1).KeywordEnabled {
		t.Fatal("authorized button did not change its own chat")
	}
	if st.Settings(issueG2).KeywordEnabled || !st.Settings(issueChannel).KeywordEnabled {
		t.Fatal("own-chat button touched another chat")
	}

	assertHTTPCrossChat(t, svc, st, textA, textB)
	t.Run("web_revoked_admin", testRevokedAdminHTTP)

	fake.put(issueG1, tg.ChatMember{Status: "member", User: tg.User{ID: issueAdminA, FirstName: "甲"}})
	svc.HandleUpdate(ctx, tg.Update{ChatMember: &tg.ChatMemberUpdated{
		Chat:          tg.Chat{ID: issueG1, Type: "supergroup", Title: "南港值班群"},
		From:          tg.User{ID: issueAdminB, FirstName: "乙"},
		OldChatMember: tg.ChatMember{Status: "administrator", User: tg.User{ID: issueAdminA, FirstName: "甲"}, CanManageChat: true},
		NewChatMember: tg.ChatMember{Status: "member", User: tg.User{ID: issueAdminA, FirstName: "甲"}},
	}})
	if !auditHas(st, issueG1, "admin_revoked") {
		t.Fatal("revoke was not recorded")
	}
	before := st.Settings(issueG1)
	svc.HandleUpdate(ctx, privateCallback(issueAdminA, "tg:"+itoa(issueG1)+":keyword"))
	svc.HandleUpdate(ctx, privateCallback(issueMember, "tg:"+itoa(issueG1)+":welcome"))
	after := st.Settings(issueG1)
	if after.KeywordEnabled != before.KeywordEnabled || after.WelcomeEnabled != before.WelcomeEnabled || after.WelcomeText != textA {
		t.Fatal("old button or member callback changed config after revoke")
	}
	left := chatIDs(t, svc, ctx, issueAdminA)
	if !sameSet(left, []int64{issueChannel}) {
		t.Fatalf("revoked admin still listed group 1: %v", left)
	}

	fake.put(issueG1, botMember(false))
	svc.HandleUpdate(ctx, tg.Update{MyChatMember: &tg.ChatMemberUpdated{
		Chat:          tg.Chat{ID: issueG1, Type: "supergroup", Title: "南港值班群"},
		From:          tg.User{ID: issueAdminB, FirstName: "乙"},
		OldChatMember: botMember(true),
		NewChatMember: botMember(false),
	}})
	if !auditHas(st, issueG1, "bot_permissions") {
		t.Fatal("bot permission change was not recorded")
	}
	fake.put(issueG1, tg.ChatMember{Status: "left", User: tg.User{ID: issueBot, IsBot: true, FirstName: "群管"}})
	svc.HandleUpdate(ctx, tg.Update{MyChatMember: &tg.ChatMemberUpdated{
		Chat:          tg.Chat{ID: issueG1, Type: "supergroup", Title: "南港值班群"},
		From:          tg.User{ID: issueAdminB, FirstName: "乙"},
		OldChatMember: botMember(false),
		NewChatMember: tg.ChatMember{Status: "left", User: tg.User{ID: issueBot, IsBot: true, FirstName: "群管"}},
	}})
	if !auditHas(st, issueG1, "bot_removed") {
		t.Fatal("bot removal was not recorded")
	}
	chat, ok := st.Chat(issueG1)
	if !ok || !chat.Removed || chat.BotStatus != "left" {
		t.Fatalf("removed chat state: %+v ok=%v", chat, ok)
	}

	reopened, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Settings(issueG1).WelcomeText != textA {
		t.Fatal("group 1 config missing after restart")
	}
	if reopened.Settings(issueG2).WelcomeText != textB {
		t.Fatal("group 2 config missing after restart")
	}
	gotWords := reopened.Settings(issueChannel).Keywords
	if len(gotWords) != 1 || gotWords[0] != "港务词" || reopened.Settings(issueChannel).WelcomeEnabled {
		t.Fatalf("channel config after restart: %+v", reopened.Settings(issueChannel))
	}
	if !auditHas(reopened, issueG1, "bot_joined") || !auditHas(reopened, issueG1, "bot_removed") {
		t.Fatal("join/remove audit missing after restart")
	}
}

// testRevokedAdminHTTP makes the request without a chat listing or revoke update
// refreshing the server's cached admin record first.
func testRevokedAdminHTTP(t *testing.T) {
	for _, scenario := range []struct {
		name     string
		failUser int64
	}{
		{name: "revoked"},
		{name: "admin_lookup_error", failUser: issueAdminA},
		{name: "bot_lookup_error", failUser: issueBot},
	} {
		for _, method := range []string{http.MethodGet, http.MethodPut} {
			t.Run(scenario.name+"/"+method, func(t *testing.T) {
				st, err := store.Open(filepath.Join(t.TempDir(), "state.json"))
				if err != nil {
					t.Fatal(err)
				}
				fake := &memberLookupFake{fakeTG: newFakeTG()}
				fake.put(issueG1, botMember(true))
				fake.put(issueG1, adminMember(issueAdminA, "甲"))
				svc := newIssueService(t, st, fake)
				joinBot(svc, issueG1, "supergroup", "南港值班群")
				handler := web.New(svc, false, 7000000001)

				// Seed an already authenticated session; the target is authorization, not login.
				session := model.WebSession{Token: "test-web-session", UserID: issueAdminA, ExpiresAt: time.Now().Add(time.Hour)}
				if err := st.PutSession(session); err != nil {
					t.Fatal(err)
				}
				path := "/api/chats/" + itoa(issueG1)
				if method == http.MethodPut {
					path += "/settings"
				}
				request := func(body string) *httptest.ResponseRecorder {
					req := httptest.NewRequest(method, path, strings.NewReader(body))
					req.Header.Set("Content-Type", "application/json")
					req.AddCookie(&http.Cookie{Name: "qg_session", Value: session.Token})
					res := httptest.NewRecorder()
					handler.ServeHTTP(res, req)
					return res
				}
				res := request(`{"welcome_text":"撤权前的设置"}`)
				if res.Code != http.StatusOK {
					t.Fatalf("%s %s before revoke: got %d, want 200: %s", method, path, res.Code, res.Body)
				}
				if cached, ok := st.Admin(issueG1, issueAdminA); !ok || !cached.IsManager() {
					t.Fatal("precondition: stored admin record must still grant access")
				}
				before := st.Settings(issueG1)
				fake.put(issueG1, tg.ChatMember{Status: "member", User: tg.User{ID: issueAdminA, FirstName: "甲"}})
				fake.failUser = scenario.failUser
				fake.lookups = nil

				res = request(`{"welcome_text":"撤权后不得写入","welcome_enabled":true}`)
				if res.Code != http.StatusForbidden {
					t.Errorf("%s %s after revoke: got %d, want 403: %s", method, path, res.Code, res.Body)
				}
				lookupUser := issueAdminA
				if scenario.failUser == issueBot {
					lookupUser = issueBot // A failed bot lookup may deny before checking the actor.
				}
				if !slices.Contains(fake.lookups, [2]int64{issueG1, lookupUser}) {
					t.Errorf("missing live GetChatMember(%d, %d); calls: %v", issueG1, lookupUser, fake.lookups)
				}
				if after := st.Settings(issueG1); !reflect.DeepEqual(after, before) {
					t.Errorf("denied request changed settings: before=%+v after=%+v", before, after)
				}
			})
		}
	}
}

type memberLookupFake struct {
	*fakeTG
	failUser int64
	lookups  [][2]int64
}

func (f *memberLookupFake) GetChatMember(ctx context.Context, chatID, userID int64) (tg.ChatMember, error) {
	f.lookups = append(f.lookups, [2]int64{chatID, userID})
	if userID == f.failUser {
		return tg.ChatMember{}, errFake("Bot API unavailable")
	}
	return f.fakeTG.GetChatMember(ctx, chatID, userID)
}

func assertHTTPCrossChat(t *testing.T, svc *core.Service, st *store.Store, textA, textB string) {
	t.Helper()
	ts := httptest.NewServer(web.New(svc, false, 7000000001))
	t.Cleanup(ts.Close)
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar, Timeout: 5 * time.Second}
	loginIssue(t, client, ts.URL, issueAdminA)
	code := putJSON(t, client, ts.URL+"/api/chats/"+itoa(issueG1)+"/settings", map[string]any{
		"welcome_enabled": true,
		"welcome_text":    textA,
		"chat_id":         issueG2,
		"user_id":         issueAdminB,
	})
	if code != 200 {
		t.Fatalf("own chat save status %d", code)
	}
	if st.Settings(issueG2).WelcomeText != textB {
		t.Fatal("body chat_id redirected the write")
	}
	code = putJSON(t, client, ts.URL+"/api/chats/"+itoa(issueG2)+"/settings", map[string]any{
		"welcome_text": "从甲的会话改乙群",
	})
	if code != 403 {
		t.Fatalf("cross-chat HTTP status %d", code)
	}
	if st.Settings(issueG2).WelcomeText != textB {
		t.Fatal("cross-chat HTTP write landed")
	}
	jar2, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	memberClient := &http.Client{Jar: jar2, Timeout: 5 * time.Second}
	loginIssue(t, memberClient, ts.URL, issueMember)
	code = putJSON(t, memberClient, ts.URL+"/api/chats/"+itoa(issueG1)+"/settings", map[string]any{
		"welcome_text": "成员写入",
	})
	if code != 403 {
		t.Fatalf("member HTTP status %d", code)
	}
	bare, err := http.Post(ts.URL+"/api/auth/telegram", "application/json", strings.NewReader(`{"id":"7000000001","first_name":"自报"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer bare.Body.Close()
	if bare.StatusCode != 401 {
		t.Fatalf("bare login status %d", bare.StatusCode)
	}
}

func TestPublicAuthConfigDoesNotExposeOwnerID(t *testing.T) {
	st, err := store.Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	svc := newIssueService(t, st, newFakeTG())
	ts := httptest.NewServer(web.New(svc, false, 7000000001))
	defer ts.Close()

	res, err := http.Get(ts.URL + "/api/auth/config")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	var config map[string]any
	if err := json.NewDecoder(res.Body).Decode(&config); err != nil {
		t.Fatal(err)
	}
	if _, ok := config["owner_id"]; ok {
		t.Fatalf("public auth config exposed owner_id: %+v", config)
	}
}

func loginIssue(t *testing.T, client *http.Client, base string, id int64) {
	t.Helper()
	fields := tglogin.Sign(issueToken, map[string]string{
		"id":         itoa(id),
		"first_name": "测试",
		"username":   "u" + itoa(id),
		"auth_date":  strconv.FormatInt(time.Now().Unix(), 10),
	})
	body, _ := json.Marshal(fields)
	res, err := client.Post(base+"/api/auth/telegram", "application/json", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 {
		t.Fatalf("login %d: %s", res.StatusCode, raw)
	}
}

func putJSON(t *testing.T, client *http.Client, url string, v any) int {
	t.Helper()
	body, _ := json.Marshal(v)
	req, err := http.NewRequest(http.MethodPut, url, strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	_, _ = io.Copy(io.Discard, res.Body)
	return res.StatusCode
}

func newIssueService(t *testing.T, st *store.Store, fake tg.API) *core.Service {
	t.Helper()
	svc, err := core.New(st, fake, jev.Disabled{}, core.Options{
		Token: issueToken, OwnerID: 7000000001,
	})
	if err != nil {
		t.Fatal(err)
	}
	return svc
}

func seedIssueChats(f *fakeTG) {
	for _, chat := range []int64{issueG1, issueG2, issueChannel} {
		f.put(chat, botMember(true))
	}
	f.put(issueG1, adminMember(issueAdminA, "甲"))
	f.put(issueG1, tg.ChatMember{Status: "member", User: tg.User{ID: issueMember, FirstName: "成员"}})
	f.put(issueG2, adminMember(issueAdminB, "乙"))
	f.put(issueChannel, adminMember(issueAdminA, "甲"))
}

func joinBot(svc *core.Service, id int64, typ, title string) {
	svc.HandleUpdate(context.Background(), tg.Update{MyChatMember: &tg.ChatMemberUpdated{
		Chat:          tg.Chat{ID: id, Type: typ, Title: title},
		From:          tg.User{ID: issueAdminA, FirstName: "甲"},
		OldChatMember: tg.ChatMember{Status: "left", User: tg.User{ID: issueBot, IsBot: true, FirstName: "群管"}},
		NewChatMember: botMember(true),
	}})
}

func botMember(deleteOK bool) tg.ChatMember {
	return tg.ChatMember{
		Status: "administrator", User: tg.User{ID: issueBot, IsBot: true, FirstName: "群管"},
		CanManageChat: true, CanRestrictMembers: true, CanInviteUsers: true, CanPinMessages: true,
		CanChangeInfo: true, CanDeleteMessages: deleteOK,
	}
}

func adminMember(id int64, name string) tg.ChatMember {
	return tg.ChatMember{
		Status: "administrator", User: tg.User{ID: id, FirstName: name},
		CanManageChat: true, CanDeleteMessages: true, CanRestrictMembers: true,
		CanInviteUsers: true, CanPinMessages: true, CanChangeInfo: true,
	}
}

func privateCallback(user int64, data string) tg.Update {
	return tg.Update{CallbackQuery: &tg.CallbackQuery{
		ID: "cb-" + data, Data: data, From: tg.User{ID: user, FirstName: "用户"},
		Message: &tg.Message{MessageID: 7, Date: 1700000000, Chat: tg.Chat{ID: user, Type: "private"}, Text: "panel"},
	}}
}

func chatIDs(t *testing.T, svc *core.Service, ctx context.Context, user int64) []int64 {
	t.Helper()
	views, err := svc.VisibleChats(ctx, user)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]int64, 0, len(views))
	for _, v := range views {
		out = append(out, v.Chat.ID)
	}
	return out
}

func sameSet(got, want []int64) bool {
	if len(got) != len(want) {
		return false
	}
	seen := map[int64]int{}
	for _, id := range got {
		seen[id]++
	}
	for _, id := range want {
		seen[id]--
		if seen[id] < 0 {
			return false
		}
	}
	for _, n := range seen {
		if n != 0 {
			return false
		}
	}
	return true
}

func auditHas(st *store.Store, chat int64, kind string) bool {
	for _, a := range st.Audits(chat, 100) {
		if a.Kind == kind {
			return true
		}
	}
	return false
}

func boolPtr(v bool) *bool { return &v }

func itoa(v int64) string { return strconv.FormatInt(v, 10) }

type fakeTG struct {
	members map[int64]map[int64]tg.ChatMember
}

func newFakeTG() *fakeTG {
	return &fakeTG{members: map[int64]map[int64]tg.ChatMember{}}
}

func (f *fakeTG) put(chat int64, m tg.ChatMember) {
	if f.members[chat] == nil {
		f.members[chat] = map[int64]tg.ChatMember{}
	}
	f.members[chat][m.User.ID] = m
}

func (f *fakeTG) GetMe(context.Context) (tg.User, error) {
	return tg.User{ID: issueBot, IsBot: true, FirstName: "群管"}, nil
}

func (f *fakeTG) GetChat(context.Context, int64) (tg.Chat, error) {
	return tg.Chat{}, errFake("no chat")
}

func (f *fakeTG) GetChatMember(_ context.Context, chatID, userID int64) (tg.ChatMember, error) {
	chat, ok := f.members[chatID]
	if !ok {
		return tg.ChatMember{}, errFake("chat not found")
	}
	m, ok := chat[userID]
	if !ok {
		return tg.ChatMember{}, errFake("user not found")
	}
	return m, nil
}

func (f *fakeTG) GetChatAdministrators(_ context.Context, chatID int64) ([]tg.ChatMember, error) {
	var out []tg.ChatMember
	for _, m := range f.members[chatID] {
		if m.IsManager() {
			out = append(out, m)
		}
	}
	return out, nil
}

func (f *fakeTG) SendMessage(context.Context, int64, string, *tg.InlineKeyboard) (tg.Message, error) {
	return tg.Message{MessageID: 1}, nil
}

func (f *fakeTG) EditMessageText(context.Context, int64, int, string, *tg.InlineKeyboard) (tg.Message, error) {
	return tg.Message{MessageID: 1}, nil
}

func (f *fakeTG) AnswerCallbackQuery(context.Context, string, string, bool) error { return nil }

func (f *fakeTG) SendPhoto(context.Context, int64, []byte, string, *tg.InlineKeyboard) (tg.Message, error) {
	return tg.Message{MessageID: 1}, nil
}

func (f *fakeTG) RestrictChatMember(context.Context, int64, int64, model.Permissions, int64) error {
	return nil
}

func (f *fakeTG) LiftChatMemberRestrictions(context.Context, int64, int64) error { return nil }

func (f *fakeTG) BanChatMember(context.Context, int64, int64) error { return nil }

func (f *fakeTG) UnbanChatMember(context.Context, int64, int64) error { return nil }

func (f *fakeTG) DeleteMessage(context.Context, int64, int) error { return nil }

func (f *fakeTG) SetChatPermissions(context.Context, int64, model.Permissions) error {
	return nil
}

func (f *fakeTG) GetUpdates(context.Context, int64, int) ([]tg.Update, error) {
	return nil, nil
}

type errFake string

func (e errFake) Error() string { return string(e) }

var _ tg.API = (*fakeTG)(nil)
