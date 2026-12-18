package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"qunguan/internal/core"
	"qunguan/internal/jev"
	"qunguan/internal/model"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

type gwHarness struct {
	h          http.Handler
	ownerTok   string
	adminTok   string
	jevCalls   atomic.Int32
	jevAuthSeq []string
}

func newGWHarness(t *testing.T) *gwHarness {
	t.Helper()
	st, err := store.Open(t.TempDir() + "/state.json")
	if err != nil {
		t.Fatal(err)
	}
	tgSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "result": map[string]any{"id": 123, "is_bot": true, "username": "testbot"}})
	}))
	t.Cleanup(tgSrv.Close)

	svc, err := core.NewNoToken(st, tg.New(tgSrv.URL, "test:token"), jev.Disabled{}, core.Options{OwnerID: 999, APIBase: tgSrv.URL})
	if err != nil {
		t.Fatal(err)
	}
	pass := "gw-test-pass-123"
	if err := svc.InitOwnerPassword(pass, "127.0.0.1", true); err != nil {
		t.Fatal(err)
	}
	sess, err := svc.LoginOwnerPassword(pass, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	admin := model.WebSession{Token: "gw-admin-session", UserID: 888, FirstName: "Admin", ExpiresAt: time.Now().Add(time.Hour)}
	if err := st.PutSession(admin); err != nil {
		t.Fatal(err)
	}
	return &gwHarness{h: New(svc, false, 999), ownerTok: sess.Token, adminTok: admin.Token}
}

func (g *gwHarness) do(method, path, token string, body any) *httptest.ResponseRecorder {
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
	w := httptest.NewRecorder()
	g.h.ServeHTTP(w, req)
	return w
}

func (g *gwHarness) fakeJEV(t *testing.T) *httptest.Server {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		g.jevCalls.Add(1)
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "action": "allow", "provider": "fake"})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestGWHTTP_JEVWritesAreOwnerOnlyAndSendNothing(t *testing.T) {
	g := newGWHarness(t)
	srv := g.fakeJEV(t)
	body := map[string]any{"base_url": srv.URL, "key": "sk-http-secret", "model": "jev-guard", "timeout_ms": 1500}

	for _, c := range []struct {
		name, method, path string
		token              string
		want               int
	}{
		{"admin jev-test", "POST", "/api/owner/jev-test", g.adminTok, 403},
		{"admin jev-put", "PUT", "/api/owner/jev-config", g.adminTok, 403},
		{"anon jev-test", "POST", "/api/owner/jev-test", "", 401},
		{"anon jev-put", "PUT", "/api/owner/jev-config", "", 401},
		{"anon status", "GET", "/api/owner/system-status", "", 401},
		{"anon defaults", "GET", "/api/owner/global-defaults", "", 401},
		{"admin defaults put", "PUT", "/api/owner/global-defaults", g.adminTok, 403},
	} {
		if w := g.do(c.method, c.path, c.token, body); w.Code != c.want {
			t.Errorf("%s: got %d want %d (%s)", c.name, w.Code, c.want, w.Body.String())
		}
	}
	if n := g.jevCalls.Load(); n != 0 {
		t.Fatalf("denied requests still reached the JEV endpoint %d time(s)", n)
	}
}

func TestGWHTTP_OwnerJEVSaveRedactsAndStatusReportsRunning(t *testing.T) {
	g := newGWHarness(t)
	srv := g.fakeJEV(t)

	// Before: unconfigured.
	var before map[string]any
	w := g.do("GET", "/api/owner/system-status", g.ownerTok, nil)
	if w.Code != 200 {
		t.Fatalf("status: %d %s", w.Code, w.Body.String())
	}
	_ = json.Unmarshal(w.Body.Bytes(), &before)
	if before["jev_state"] != "unconfigured" || before["bot_state"] != "unconfigured" || before["polling_state"] != "stopped" {
		t.Errorf("initial status = %v", before)
	}

	put := map[string]any{"base_url": srv.URL, "key": "sk-http-secret", "model": "jev-guard", "timeout_ms": 1500}
	if w := g.do("PUT", "/api/owner/jev-config", g.ownerTok, put); w.Code != 200 {
		t.Fatalf("put: %d %s", w.Code, w.Body.String())
	}
	for _, path := range []string{"/api/owner/jev-config", "/api/owner/system-status"} {
		w := g.do("GET", path, g.ownerTok, nil)
		if strings.Contains(w.Body.String(), "sk-http-secret") {
			t.Errorf("%s leaked the key: %s", path, w.Body.String())
		}
	}
	var after map[string]any
	_ = json.Unmarshal(g.do("GET", "/api/owner/system-status", g.ownerTok, nil).Body.Bytes(), &after)
	if after["jev_state"] != "running" || after["jev_source"] != "saved" || after["jev_base_url"] != srv.URL {
		t.Errorf("status after save = %v", after)
	}

	// Saving with the placeholder for the SAME url keeps the key; for another url it is refused.
	same := map[string]any{"base_url": srv.URL, "key": "***已配置***", "model": "jev-guard"}
	if w := g.do("PUT", "/api/owner/jev-config", g.ownerTok, same); w.Code != 200 {
		t.Errorf("same-url placeholder save: %d %s", w.Code, w.Body.String())
	}
	other := g.fakeJEV(t)
	calls := g.jevCalls.Load()
	moved := map[string]any{"base_url": other.URL, "key": "***已配置***", "model": "jev-guard"}
	if w := g.do("PUT", "/api/owner/jev-config", g.ownerTok, moved); w.Code != 400 {
		t.Errorf("moved-url placeholder save: %d %s", w.Code, w.Body.String())
	}
	if w := g.do("POST", "/api/owner/jev-test", g.ownerTok, moved); w.Code != 400 {
		t.Errorf("moved-url placeholder test: %d %s", w.Code, w.Body.String())
	}
	if g.jevCalls.Load() != calls {
		t.Error("placeholder against a replaced address still sent a request")
	}
}

func TestGWHTTP_GlobalDefaultsRulesRoundTrip(t *testing.T) {
	g := newGWHarness(t)
	put := map[string]any{
		"verify_type": "math", "verify_timeout_sec": 60, "verify_fail_action": "kick",
		"moderation_rules": []map[string]any{
			{"kind": "keyword", "pattern": "加群", "scope": "message", "mode": "direct", "action": "delete"},
		},
	}
	put["expected_moderation_rules"] = []any{} // nothing was saved when the page read it
	if w := g.do("PUT", "/api/owner/global-defaults", g.ownerTok, put); w.Code != 200 {
		t.Fatalf("put: %d %s", w.Code, w.Body.String())
	}
	var got struct {
		Rules []model.ModerationRule `json:"moderation_rules"`
	}
	_ = json.Unmarshal(g.do("GET", "/api/owner/global-defaults", g.ownerTok, nil).Body.Bytes(), &got)
	if len(got.Rules) != 1 || got.Rules[0].ID == "" || got.Rules[0].Action != "delete" {
		t.Fatalf("round trip = %+v", got.Rules)
	}

	put["expected_moderation_rules"] = got.Rules // the page re-read after the first save
	put["moderation_rules"] = []map[string]any{{"kind": "regex", "pattern": "x", "scope": "message", "mode": "review"}}
	if w := g.do("PUT", "/api/owner/global-defaults", g.ownerTok, put); w.Code != 400 {
		t.Errorf("invalid rule accepted: %d %s", w.Code, w.Body.String())
	}
	var still struct {
		Rules []model.ModerationRule `json:"moderation_rules"`
	}
	_ = json.Unmarshal(g.do("GET", "/api/owner/global-defaults", g.ownerTok, nil).Body.Bytes(), &still)
	if len(still.Rules) != 1 {
		t.Errorf("rejected save changed stored rules: %+v", still.Rules)
	}
}
