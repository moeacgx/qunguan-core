package jev

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestUnavailableDoesNotReturnAction(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "down", http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	c := New(srv.URL, "k", "jev-guard", 500*time.Millisecond)
	_, err := c.Judge(context.Background(), Request{Kind: "ad", Text: "hello"})
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestTimeout(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(300 * time.Millisecond)
		w.Write([]byte(`{"ok":true,"action":"delete"}`))
	}))
	defer srv.Close()
	c := New(srv.URL, "k", "jev-guard", 50*time.Millisecond)
	_, err := c.Judge(context.Background(), Request{Kind: "ad", Text: "hello"})
	if err == nil {
		t.Fatal("expected timeout")
	}
}

func TestEmptyText(t *testing.T) {
	c := New("http://127.0.0.1:1", "k", "m", time.Second)
	_, err := c.Judge(context.Background(), Request{Kind: "keyword", Text: "  "})
	if err == nil {
		t.Fatal("missing text must error")
	}
}

func TestStubUsesRequestKeywordPolicy(t *testing.T) {
	s := NewStub()
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	c := New(srv.URL, "k", "jev-guard", time.Second)
	clock := time.Unix(60, 0)
	c.now = func() time.Time { return clock }
	c.http.Transport = testTransport(func(r *http.Request) (*http.Response, error) {
		resp, err := http.DefaultTransport.RoundTrip(r)
		clock = clock.Add(17 * time.Millisecond)
		return resp, err
	})
	hit, err := c.Judge(context.Background(), Request{
		Kind: "keyword", Text: "有禁词甲", ChatID: 1, UserID: 7,
		Policy: Policy{Keywords: []string{"禁词甲"}},
	})
	if err != nil || hit.Action != "delete" || hit.Provider != LocalProvider || hit.LiveModel {
		t.Fatalf("hit err=%v res=%+v", err, hit)
	}
	if hit.Elapsed != 17*time.Millisecond {
		t.Fatalf("measured elapsed = %s, want 17ms", hit.Elapsed)
	}
	miss, err := c.Judge(context.Background(), Request{
		Kind: "keyword", Text: "有禁词甲", ChatID: 2, UserID: 7,
		Policy: Policy{Keywords: []string{"禁词乙"}},
	})
	if err != nil || miss.Action != "allow" || miss.LiveModel {
		t.Fatalf("miss err=%v res=%+v", err, miss)
	}
	seen := s.Seen()
	if len(seen) != 2 || seen[0].ChatID != 1 || seen[1].ChatID != 2 {
		t.Fatalf("seen %+v", seen)
	}
}

type testTransport func(*http.Request) (*http.Response, error)

func (f testTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestElapsedIsMeasuredNotClaimed(t *testing.T) {
	c := New("http://127.0.0.1", "k", "jev-guard", time.Second)
	clock := time.Unix(60, 0)
	c.now = func() time.Time { return clock }
	c.http.Transport = testTransport(func(*http.Request) (*http.Response, error) {
		clock = clock.Add(40 * time.Millisecond)
		return &http.Response{StatusCode: http.StatusOK,
			Body: io.NopCloser(strings.NewReader(`{"ok":true,"action":"allow","provider":"live-vendor","live_model":true,"elapsed_ms":1}`)),
		}, nil
	})
	res, err := c.Judge(context.Background(), Request{Kind: "ad", Text: "hello"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Provider != "live-vendor" || !res.LiveModel {
		t.Fatalf("live response was rewritten: %+v", res)
	}
	if res.Elapsed != 40*time.Millisecond {
		t.Fatalf("elapsed %s looks forged from the body", res.Elapsed)
	}
}

func TestStubPretendLiveIsRejected(t *testing.T) {
	s := NewStub()
	s.SetMode("pretend-live")
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	c := New(srv.URL, "k", "jev-guard", time.Second)
	_, err := c.Judge(context.Background(), Request{
		Kind: "keyword", Text: "禁词甲", Policy: Policy{Keywords: []string{"禁词甲"}},
	})
	var ce *CallError
	if !errors.As(err, &ce) || ce.Provider != LocalProvider || !ce.LiveModel {
		t.Fatalf("err=%v", err)
	}
	if !strings.Contains(err.Error(), "elapsed_ms=") {
		t.Fatal(err)
	}
}

func TestStubTimeoutStaysBounded(t *testing.T) {
	s := NewStub()
	s.SetMode("hang")
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()
	c := New(srv.URL, "k", "jev-guard", 60*time.Millisecond)
	start := time.Now()
	_, err := c.Judge(context.Background(), Request{Kind: "ad", Text: "hello"})
	waited := time.Since(start)
	if waited > time.Second {
		t.Fatalf("waited %s", waited)
	}
	var ce *CallError
	if !errors.As(err, &ce) {
		t.Fatal(err)
	}
	if ce.Elapsed < 30*time.Millisecond || ce.Elapsed > 700*time.Millisecond {
		t.Fatalf("elapsed %s", ce.Elapsed)
	}
}
