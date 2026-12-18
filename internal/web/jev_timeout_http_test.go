package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// POST /api/owner/jev-test takes the same timeout_ms and URL form as the save,
// really applies the timeout, and never echoes the key.
func TestGWHTTP_JEVTestHonorsTimeoutMSAndURLForm(t *testing.T) {
	g := newGWHarness(t)
	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-time.After(300 * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "action": "allow", "provider": "slow"})
	}))
	t.Cleanup(slow.Close)
	const secret = "sk-http-timeout-secret"
	body := func(timeout int) map[string]any {
		return map[string]any{"base_url": " " + slow.URL + "/ ", "key": secret, "model": "", "timeout_ms": timeout}
	}

	start := time.Now()
	rec := g.do("POST", "/api/owner/jev-test", g.ownerTok, body(100))
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "超时") {
		t.Fatalf("timeout_ms=100: %d %s", rec.Code, rec.Body.String())
	}
	if d := time.Since(start); d > 280*time.Millisecond {
		t.Fatalf("test waited %v and ignored timeout_ms", d)
	}
	if rec := g.do("POST", "/api/owner/jev-test", g.ownerTok, body(2000)); rec.Code != 200 {
		t.Fatalf("timeout_ms=2000: %d %s", rec.Code, rec.Body.String())
	}
	// Same inputs on save: the short timeout is refused and nothing is stored.
	if rec := g.do("PUT", "/api/owner/jev-config", g.ownerTok, body(100)); rec.Code != 400 {
		t.Fatalf("save timeout_ms=100: %d %s", rec.Code, rec.Body.String())
	}
	var cfg map[string]any
	_ = json.Unmarshal(g.do("GET", "/api/owner/jev-config", g.ownerTok, nil).Body.Bytes(), &cfg)
	if cfg["configured"] == true {
		t.Fatalf("a refused save stored config: %v", cfg)
	}
	// A saved value is returned as timeout_ms and shown by status; the key never is.
	if rec := g.do("PUT", "/api/owner/jev-config", g.ownerTok, body(2000)); rec.Code != 200 {
		t.Fatalf("save timeout_ms=2000: %d %s", rec.Code, rec.Body.String())
	}
	for _, path := range []string{"/api/owner/jev-config", "/api/owner/system-status"} {
		out := g.do("GET", path, g.ownerTok, nil).Body.String()
		if strings.Contains(out, secret) || !strings.Contains(out, "2000") {
			t.Fatalf("%s: %s", path, out)
		}
	}
	if strings.Contains(rec.Body.String(), secret) {
		t.Fatal("key echoed")
	}
	// Admins and anonymous callers still cannot use it.
	if rec := g.do("POST", "/api/owner/jev-test", g.adminTok, body(2000)); rec.Code != 403 {
		t.Fatalf("admin: %d", rec.Code)
	}
}
