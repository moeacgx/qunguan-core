package core

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"qunguan/internal/jev"
)

// slowJEV answers after a configurable delay, so a test can tell which timeout
// was really applied.
type slowJEV struct {
	srv   *httptest.Server
	delay atomic.Int64 // milliseconds
	hits  atomic.Int32
}

func newSlowJEV(t *testing.T, delay time.Duration) *slowJEV {
	t.Helper()
	s := &slowJEV{}
	s.delay.Store(delay.Milliseconds())
	s.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.hits.Add(1)
		select {
		case <-time.After(time.Duration(s.delay.Load()) * time.Millisecond):
		case <-r.Context().Done():
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"ok": true, "action": "allow", "provider": "slow"})
	}))
	t.Cleanup(s.srv.Close)
	return s
}

func TestJEVTest_UsesTimeoutMSLikeSave(t *testing.T) {
	st, cleanup := testStore(t)
	defer cleanup()
	svc := testService(t, st, nil)
	slow := newSlowJEV(t, 300*time.Millisecond)
	ctx := context.Background()

	start := time.Now()
	err := svc.TestJEVConnectivity(ctx, slow.srv.URL, "sk-t", "jev-guard", 100)
	if err == nil || !strings.Contains(err.Error(), "超时") {
		t.Fatalf("timeout_ms=100 against a 300ms endpoint: %v", err)
	}
	if d := time.Since(start); d > 280*time.Millisecond {
		t.Fatalf("test waited %v; it ignored timeout_ms", d)
	}
	if err := svc.TestJEVConnectivity(ctx, slow.srv.URL, "sk-t", "jev-guard", 2000); err != nil {
		t.Fatalf("timeout_ms=2000 should wait long enough: %v", err)
	}

	// Saving with the same value behaves the same, and a failed save stores nothing.
	if err := svc.PutJEVConfig(ctx, slow.srv.URL, "sk-t", "jev-guard", 100); err == nil || !strings.Contains(err.Error(), "超时") {
		t.Fatalf("save with timeout_ms=100: %v", err)
	}
	if cfg := st.JEVConfig(); cfg != nil {
		t.Fatalf("failed save stored %+v", cfg)
	}
	if err := svc.PutJEVConfig(ctx, slow.srv.URL, "sk-t", "jev-guard", 2000); err != nil {
		t.Fatal(err)
	}
	if cfg := st.JEVConfig(); cfg == nil || cfg.Timeout != 2000 {
		t.Fatalf("saved timeout = %+v", cfg)
	}
}

func TestJEVTarget_SameNormalizationForTestAndSave(t *testing.T) {
	for _, c := range []struct{ in, want int }{{0, 1500}, {-3, 1500}, {1, 1}, {10000, 10000}, {10001, 1500}, {99999, 1500}} {
		got, err := normalizeJEVTarget("http://127.0.0.1:1", "", c.in)
		if err != nil || got.timeoutMS != c.want || got.model != "jev-guard" {
			t.Errorf("timeout %d -> %+v, %v (want %d)", c.in, got, err, c.want)
		}
	}
	for in, want := range map[string]string{
		"  http://127.0.0.1:9/  ":    "http://127.0.0.1:9",
		"https://jev.example.com///": "https://jev.example.com",
	} {
		if got, err := normalizeJEVTarget(in, " m ", 5); err != nil || got.baseURL != want || got.model != "m" {
			t.Errorf("%q -> %+v, %v", in, got, err)
		}
	}
	for _, in := range []string{"", "   ", "ftp://127.0.0.1", "http://u:p@127.0.0.1", "http://jev.example.com", "no-scheme"} {
		if _, err := normalizeJEVTarget(in, "", 0); err == nil {
			t.Errorf("%q accepted", in)
		}
	}
}

func TestJEVTest_AcceptsSavedURLFormAndKeepsKeyBoundary(t *testing.T) {
	st, cleanup := testStore(t)
	defer cleanup()
	svc := testService(t, st, nil)
	f := newFakeJEV(t)
	ctx := context.Background()

	// Whitespace and a trailing slash are cleaned the same way for test and save.
	typed := "  " + f.srv.URL + "/ "
	if err := svc.TestJEVConnectivity(ctx, typed, "sk-a", "", 1500); err != nil {
		t.Fatal(err)
	}
	if err := svc.PutJEVConfig(ctx, typed, "sk-a", "", 1500); err != nil {
		t.Fatal(err)
	}
	if cfg := st.JEVConfig(); cfg.BaseURL != f.srv.URL || cfg.Model != "jev-guard" {
		t.Fatalf("saved %+v", cfg)
	}
	// The placeholder works for the same address however it is typed, and only then.
	if err := svc.TestJEVConnectivity(ctx, f.srv.URL+"/", jevKeyPlaceholder, "jev-guard", 1500); err != nil {
		t.Fatalf("placeholder with the saved address: %v", err)
	}
	if got := f.calls(); got[len(got)-1] != "Bearer sk-a" {
		t.Fatalf("saved key not used: %v", got)
	}
	other := newFakeJEV(t)
	before := len(other.calls())
	if err := svc.TestJEVConnectivity(ctx, other.srv.URL, jevKeyPlaceholder, "jev-guard", 1500); err == nil {
		t.Fatal("placeholder accepted for another address")
	}
	if len(other.calls()) != before {
		t.Fatal("another address received a request")
	}

	// Errors never carry the key or the address.
	f.fail.Store(true)
	err := svc.TestJEVConnectivity(ctx, f.srv.URL, "sk-leak-me", "jev-guard", 1500)
	if err == nil || strings.Contains(err.Error(), "sk-leak-me") || strings.Contains(err.Error(), f.srv.URL) {
		t.Fatalf("error leaks: %v", err)
	}
}

func TestJEVSave_LiveJudgeUsesSavedTimeout(t *testing.T) {
	st, cleanup := testStore(t)
	defer cleanup()
	svc := testService(t, st, nil)
	slow := newSlowJEV(t, 300*time.Millisecond)
	ctx := context.Background()

	if err := svc.putJEVConfigInternal(ctx, slow.srv.URL, "sk-live", "jev-guard", 100, false); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	_, err := svc.judge().Judge(ctx, jev.Request{Kind: "ad", Text: "hello"})
	if err == nil || time.Since(start) > 280*time.Millisecond {
		t.Fatalf("live judge ignored the saved 100ms timeout: err=%v after %v", err, time.Since(start))
	}
	if err := svc.putJEVConfigInternal(ctx, slow.srv.URL, "sk-live", "jev-guard", 2000, false); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.judge().Judge(ctx, jev.Request{Kind: "ad", Text: "hello"}); err != nil {
		t.Fatalf("live judge with the saved 2000ms timeout: %v", err)
	}
}

func TestJEVTest_OutOfRangeTimeoutFallsBackToDefault(t *testing.T) {
	st, cleanup := testStore(t)
	defer cleanup()
	svc := testService(t, st, nil)
	slow := newSlowJEV(t, 1700*time.Millisecond) // longer than the 1500ms default
	err := svc.TestJEVConnectivity(context.Background(), slow.srv.URL, "sk", "jev-guard", 99999)
	if err == nil || !strings.Contains(err.Error(), "超时") {
		t.Fatalf("an out-of-range timeout must fall back to 1500ms like save does: %v", err)
	}
}
