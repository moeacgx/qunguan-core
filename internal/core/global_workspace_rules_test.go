package core

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"qunguan/internal/jev"
	"qunguan/internal/model"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

func gwStoreAt(t *testing.T) (*store.Store, string) {
	t.Helper()
	path := t.TempDir() + "/state.json"
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return st, path
}

func gwReopen(t *testing.T, path string) *store.Store {
	t.Helper()
	st, err := store.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	return st
}

func gwRules() []model.ModerationRule {
	return []model.ModerationRule{
		{Kind: "keyword", Pattern: " 加群 ", Scope: "message", Mode: "direct", Action: "delete"},
		{ID: "fixed-1", Kind: "domain", Pattern: "bad.example", Scope: "bio", Mode: "review"},
		{Kind: "keyword", Pattern: "旧写法", Scope: "nickname", Action: "mute"}, // empty mode -> direct
	}
}

// fakeJEV is a loopback endpoint that records the Authorization header of every call.
type fakeJEV struct {
	srv   *httptest.Server
	mu    sync.Mutex
	auths []string
	fail  atomic.Bool
}

func newFakeJEV(t *testing.T) *fakeJEV {
	t.Helper()
	f := &fakeJEV{}
	f.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.auths = append(f.auths, r.Header.Get("Authorization"))
		f.mu.Unlock()
		if f.fail.Load() {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "action": "allow", "provider": "fake"})
	}))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeJEV) calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.auths...)
}

func TestGWRules_ZeroGroupSaveFirstJoinCopyOldGroupUnchanged(t *testing.T) {
	st, cleanup := testStore(t)
	defer cleanup()
	svc := testService(t, st, nil)

	// An old group exists before any global default is saved.
	old := model.Chat{ID: -100777000001, Type: "supergroup", Title: "老群"}
	if err := st.UpsertChat(old); err != nil {
		t.Fatal(err)
	}
	if n := len(st.Settings(old.ID).ModerationRules); n != 0 {
		t.Fatalf("old group should start without rules, got %d", n)
	}

	// Save with zero groups' worth of Token interplay: only defaults.
	gd := model.GlobalDefaults{
		VerifyType: "math", VerifyTimeoutSec: 60, VerifyFailAction: "kick",
		ModerationRules: gwRules(),
	}
	if err := svc.PutGlobalDefaults(gd); err != nil {
		t.Fatal(err)
	}
	saved := svc.GetGlobalDefaults()
	if len(saved.ModerationRules) != 3 {
		t.Fatalf("saved rules = %d", len(saved.ModerationRules))
	}
	if saved.ModerationRules[0].Pattern != "加群" {
		t.Errorf("pattern not trimmed: %q", saved.ModerationRules[0].Pattern)
	}
	if saved.ModerationRules[2].Mode != "direct" {
		t.Errorf("empty mode should default to direct, got %q", saved.ModerationRules[2].Mode)
	}
	for i, r := range saved.ModerationRules {
		if r.ID == "" {
			t.Errorf("rule %d has no id", i)
		}
	}

	// Old group is untouched by the save.
	if n := len(st.Settings(old.ID).ModerationRules); n != 0 {
		t.Fatalf("old group changed after global save: %d rules", n)
	}

	// New group joining for the first time gets a copy.
	fresh := model.Chat{ID: -100777000002, Type: "supergroup", Title: "新群"}
	if err := st.UpsertChat(fresh); err != nil {
		t.Fatal(err)
	}
	got := st.Settings(fresh.ID).ModerationRules
	if len(got) != 3 || got[1].ID != "fixed-1" {
		t.Fatalf("first join did not copy rules: %+v", got)
	}

	// Deep copy: editing the group does not touch the global defaults, and vice versa.
	gs := st.Settings(fresh.ID)
	gs.ModerationRules[0].Pattern = "群内改动"
	if err := st.PutSettings(gs); err != nil {
		t.Fatal(err)
	}
	if p := svc.GetGlobalDefaults().ModerationRules[0].Pattern; p != "加群" {
		t.Errorf("group edit leaked into global defaults: %q", p)
	}
	gd2 := *svc.GetGlobalDefaults()
	gd2.ModerationRules = gd2.ModerationRules[:1]
	if err := svc.PutGlobalDefaults(gd2); err != nil {
		t.Fatal(err)
	}
	if n := len(st.Settings(fresh.ID).ModerationRules); n != 3 {
		t.Errorf("later global change rewrote an existing group: %d rules", n)
	}
	if n := len(st.Settings(old.ID).ModerationRules); n != 0 {
		t.Errorf("old group changed by later global change: %d rules", n)
	}

	// Re-join does not overwrite.
	if err := st.UpsertChat(fresh); err != nil {
		t.Fatal(err)
	}
	if st.Settings(fresh.ID).ModerationRules[0].Pattern != "群内改动" {
		t.Error("rejoin overwrote the group's rules")
	}
}

func TestGWRules_ChannelGetsNoGroupDefaults(t *testing.T) {
	st, cleanup := testStore(t)
	defer cleanup()
	svc := testService(t, st, nil)
	if err := svc.PutGlobalDefaults(model.GlobalDefaults{
		VerifyType: "math", VerifyTimeoutSec: 60, VerifyFailAction: "kick",
		KeywordEnabled: true, ModerationRules: gwRules(),
	}); err != nil {
		t.Fatal(err)
	}
	ch := model.Chat{ID: -100777000009, Type: "channel", Title: "频道"}
	if err := st.UpsertChat(ch); err != nil {
		t.Fatal(err)
	}
	s := st.Settings(ch.ID)
	if len(s.ModerationRules) != 0 || s.KeywordEnabled {
		t.Errorf("channel received group-only defaults: %+v", s)
	}
}

func TestGWRules_RestartKeepsRules(t *testing.T) {
	st, path := gwStoreAt(t)
	svc := testService(t, st, nil)
	if err := svc.PutGlobalDefaults(model.GlobalDefaults{
		VerifyType: "math", VerifyTimeoutSec: 60, VerifyFailAction: "kick",
		ModerationRules: gwRules(),
	}); err != nil {
		t.Fatal(err)
	}
	st2 := gwReopen(t, path)
	svc2 := testService(t, st2, nil)
	if n := len(svc2.GetGlobalDefaults().ModerationRules); n != 3 {
		t.Fatalf("rules lost across restart: %d", n)
	}
}

func TestGWRules_ServerSideValidation(t *testing.T) {
	st, cleanup := testStore(t)
	defer cleanup()
	svc := testService(t, st, nil)
	base := model.GlobalDefaults{VerifyType: "math", VerifyTimeoutSec: 60, VerifyFailAction: "kick"}

	bad := map[string]model.ModerationRule{
		"empty pattern":    {Kind: "keyword", Pattern: "  ", Scope: "message", Mode: "direct", Action: "delete"},
		"bad kind":         {Kind: "regex", Pattern: "x", Scope: "message", Mode: "direct", Action: "delete"},
		"bad scope":        {Kind: "keyword", Pattern: "x", Scope: "channel", Mode: "direct", Action: "delete"},
		"bad mode":         {Kind: "keyword", Pattern: "x", Scope: "message", Mode: "auto", Action: "delete"},
		"direct no action": {Kind: "keyword", Pattern: "x", Scope: "message", Mode: "direct"},
		"direct bad act":   {Kind: "keyword", Pattern: "x", Scope: "message", Mode: "direct", Action: "ban"},
		"review w/ action": {Kind: "keyword", Pattern: "x", Scope: "message", Mode: "review", Action: "kick"},
		"too long":         {Kind: "keyword", Pattern: strings.Repeat("长", 129), Scope: "message", Mode: "direct", Action: "delete"},
	}
	for name, r := range bad {
		gd := base
		gd.ModerationRules = []model.ModerationRule{r}
		if err := svc.PutGlobalDefaults(gd); err == nil {
			t.Errorf("%s: expected rejection", name)
		}
	}

	dup := base
	dup.ModerationRules = []model.ModerationRule{
		{ID: "a", Kind: "keyword", Pattern: "x", Scope: "message", Mode: "review"},
		{ID: "a", Kind: "keyword", Pattern: "y", Scope: "message", Mode: "review"},
	}
	if err := svc.PutGlobalDefaults(dup); err == nil {
		t.Error("duplicate ids accepted")
	}

	many := base
	for i := 0; i < maxModerationRules+1; i++ {
		many.ModerationRules = append(many.ModerationRules,
			model.ModerationRule{Kind: "keyword", Pattern: "x", Scope: "message", Mode: "review"})
	}
	if err := svc.PutGlobalDefaults(many); err == nil {
		t.Error("too many rules accepted")
	}

	// Rejected saves leave nothing behind.
	if gd := st.GlobalDefaults(); gd != nil {
		t.Errorf("rejected save persisted something: %+v", gd)
	}
}

func TestGWJEV_TestNeverSendsSavedKeyToReplacedAddress(t *testing.T) {
	st, cleanup := testStore(t)
	defer cleanup()
	svc := testService(t, st, nil)
	saved := newFakeJEV(t)
	replaced := newFakeJEV(t)

	if err := svc.PutJEVConfig(context.Background(), saved.srv.URL, "sk-saved-secret", "jev-guard", 1500); err != nil {
		t.Fatal(err)
	}
	if got := saved.calls(); len(got) != 1 || got[0] != "Bearer sk-saved-secret" {
		t.Fatalf("saved endpoint calls = %v", got)
	}

	// Placeholder against a different address must be refused before any request.
	err := svc.TestJEVConnectivity(context.Background(), replaced.srv.URL, jevKeyPlaceholder, "jev-guard", 1500)
	if err == nil {
		t.Fatal("placeholder key accepted for a replaced address")
	}
	if n := len(replaced.calls()); n != 0 {
		t.Fatalf("replaced address received %d request(s): %v", n, replaced.calls())
	}

	// Placeholder against the same address resolves to the saved key.
	if err := svc.TestJEVConnectivity(context.Background(), saved.srv.URL, jevKeyPlaceholder, "jev-guard", 1500); err != nil {
		t.Fatal(err)
	}
	if got := saved.calls(); got[len(got)-1] != "Bearer sk-saved-secret" {
		t.Errorf("same-address test used wrong key: %v", got)
	}

	// An explicitly typed new key goes to the new address, and only that key.
	if err := svc.TestJEVConnectivity(context.Background(), replaced.srv.URL, "sk-new", "jev-guard", 1500); err != nil {
		t.Fatal(err)
	}
	if got := replaced.calls(); len(got) != 1 || got[0] != "Bearer sk-new" {
		t.Errorf("replaced address calls = %v", got)
	}

	// Testing never writes config.
	if cfg := st.JEVConfig(); cfg.BaseURL != saved.srv.URL || cfg.Key != "sk-saved-secret" {
		t.Errorf("test changed saved config: %+v", cfg)
	}
}

func TestGWJEV_FailedSaveKeepsOldConfigAndLiveClient(t *testing.T) {
	st, cleanup := testStore(t)
	defer cleanup()
	svc := testService(t, st, nil)
	good := newFakeJEV(t)
	broken := newFakeJEV(t)
	broken.fail.Store(true)

	if err := svc.PutJEVConfig(context.Background(), good.srv.URL, "sk-good", "jev-guard", 1500); err != nil {
		t.Fatal(err)
	}
	before := svc.judge()

	err := svc.PutJEVConfig(context.Background(), broken.srv.URL, "sk-bad", "jev-guard", 1500)
	if err == nil {
		t.Fatal("save succeeded against a failing endpoint")
	}
	if strings.Contains(err.Error(), "sk-bad") || strings.Contains(err.Error(), broken.srv.URL) {
		t.Errorf("error leaks secret or address: %v", err)
	}
	cfg := st.JEVConfig()
	if cfg.BaseURL != good.srv.URL || cfg.Key != "sk-good" {
		t.Errorf("failed save overwrote config: %+v", cfg)
	}
	if svc.judge() != before {
		t.Error("failed save replaced the live client")
	}
}

func TestGWJEV_ReadNeverEchoesKey(t *testing.T) {
	st, cleanup := testStore(t)
	defer cleanup()
	svc := testService(t, st, nil)
	f := newFakeJEV(t)
	if err := svc.PutJEVConfig(context.Background(), f.srv.URL, "sk-visible-never", "jev-guard", 1500); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(svc.GetJEVConfig())
	if strings.Contains(string(raw), "sk-visible-never") {
		t.Fatalf("GetJEVConfig leaked key: %s", raw)
	}
	raw, _ = json.Marshal(svc.GetSystemStatus())
	if strings.Contains(string(raw), "sk-visible-never") {
		t.Fatalf("GetSystemStatus leaked key: %s", raw)
	}
}

func TestGWJEV_RestartLoadsSavedConfig(t *testing.T) {
	st, path := gwStoreAt(t)
	f := newFakeJEV(t)
	svc := testService(t, st, nil)
	if err := svc.PutJEVConfig(context.Background(), f.srv.URL, "sk-persist", "jev-guard", 1500); err != nil {
		t.Fatal(err)
	}

	st2 := gwReopen(t, path)
	svc2 := newWithBot(st2, &mockTGAPI{}, jev.Disabled{}, tg.User{ID: 1, Username: "b", IsBot: true}, Options{})
	if _, off := svc2.judge().(jev.Disabled); off {
		t.Fatal("restart ignored the saved JEV config")
	}
	st3 := svc2.GetSystemStatus()
	if st3.JEVState != "running" || st3.JEVSource != "saved" {
		t.Errorf("status after restart = %+v", st3)
	}
	if _, err := svc2.judge().Judge(context.Background(), jev.Request{Kind: "x", Text: "hi"}); err != nil {
		t.Fatal(err)
	}
	if got := f.calls(); got[len(got)-1] != "Bearer sk-persist" {
		t.Errorf("restarted client used wrong key: %v", got)
	}
}

func TestGWStatus_StateVocabulary(t *testing.T) {
	st, cleanup := testStore(t)
	defer cleanup()

	// No bot identity, no JEV.
	svc := newWithBot(st, &mockTGAPI{}, jev.Disabled{}, tg.User{}, Options{})
	s := svc.GetSystemStatus()
	if s.BotState != "unconfigured" || s.JEVState != "unconfigured" || s.PollingState != "stopped" {
		t.Errorf("fresh status = %+v", s)
	}

	// Identity known but polling stopped -> unknown, not running.
	svc2 := testService(t, st, &mockTGAPI{bot: tg.User{ID: 77, Username: "bot77", IsBot: true}})
	if s := svc2.GetSystemStatus(); s.BotState != "unknown" {
		t.Errorf("identity without polling should be unknown, got %q", s.BotState)
	}

	// Env judge, nothing saved.
	svc3 := newWithBot(st, &mockTGAPI{}, jev.New("http://127.0.0.1:1", "k", "m", 0), tg.User{}, Options{})
	if s := svc3.GetSystemStatus(); s.JEVState != "running" || s.JEVSource != "env" {
		t.Errorf("env judge status = %+v", s)
	}
}
