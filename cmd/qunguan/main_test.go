package main

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"qunguan/internal/core"
	"qunguan/internal/jev"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

type synchronizedBuffer struct {
	mu sync.Mutex
	bytes.Buffer
}

func (b *synchronizedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Buffer.Write(p)
}

func (b *synchronizedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Buffer.String()
}
func TestStartupLogDoesNotExposeRequestDetails(t *testing.T) {
	if os.Getenv("QG_TEST_STARTUP_CHILD") == "1" {
		main()
		return
	}

	const token = "123456789:synthetic-token-never-valid"
	const marker = "synthetic-response-marker"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprintf(w, `{"ok":false,"error_code":401,"description":"%s %s"}`, marker, token)
	}))
	defer server.Close()

	cmd := exec.Command(os.Args[0], "-test.run=^TestStartupLogDoesNotExposeRequestDetails$")
	cmd.Env = []string{
		"QG_TEST_STARTUP_CHILD=1",
		"QG_BOT_TOKEN=" + token,
		"QG_BOT_API_BASE=" + server.URL,
		"QG_HTTP_ADDR=127.0.0.1:18110",
		"QG_DATA_FILE=" + t.TempDir() + "/state.json",
		"PATH=" + os.Getenv("PATH"),
		"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"),
		"TEMP=" + os.Getenv("TEMP"),
		"TMP=" + os.Getenv("TMP"),
	}
	output, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatal("startup unexpectedly succeeded")
	}
	got := string(output)
	for _, secret := range []string{token, server.URL, marker} {
		if strings.Contains(got, secret) {
			t.Fatalf("startup log disclosed request details: %s", got)
		}
	}
	for _, safe := range []string{"startup failed", "phase=bot_api", "category=bot_api", "status=401"} {
		if !strings.Contains(got, safe) {
			t.Fatalf("startup log missing %q: %s", safe, got)
		}
	}
}

func TestPollLogDoesNotExposeRequestDetails(t *testing.T) {
	const validToken = "987654321:valid-token"
	const badToken = "123456789:synthetic-token-never-valid"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Valid token for getMe
		if strings.Contains(r.URL.Path, validToken+"/getMe") {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true,"result":{"id":1111111111,"is_bot":true,"first_name":"Test","username":"test_bot"}}`)
			return
		}
		// getUpdates fails with token exposure in error
		if strings.Contains(r.URL.Path, "/getUpdates") {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = fmt.Fprintf(w, `{"ok":false,"error_code":401,"description":"rejected %s"}`, badToken)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	old := slog.Default()
	output := &synchronizedBuffer{}
	slog.SetDefault(slog.New(slog.NewTextHandler(output, nil)))
	defer slog.SetDefault(old)

	testFile := t.TempDir() + "/test.json"
	st, err := store.Open(testFile)
	if err != nil {
		t.Fatalf("failed to open store: %v", err)
	}

	// Create service with valid token
	api := tg.New(server.URL, validToken)
	svc, err := core.New(st, api, jev.Disabled{}, core.Options{
		Token:   validToken,
		OwnerID: 123456,
		APIBase: server.URL,
	})
	if err != nil {
		t.Fatalf("failed to create service: %v", err)
	}

	// Start polling (which will fail with 401)
	ctx := context.Background()
	svc.StartPolling(ctx)
	defer svc.StopPolling()

	// Wait for polling error to occur
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && !strings.Contains(output.String(), "getUpdates failed") {
		time.Sleep(50 * time.Millisecond)
	}

	got := output.String()
	for _, secret := range []string{validToken, badToken, server.URL, "rejected"} {
		if strings.Contains(got, secret) {
			t.Fatalf("log disclosed request details: %s", got)
		}
	}
	if !strings.Contains(got, "getUpdates failed") || !strings.Contains(got, "category=") {
		t.Fatalf("log missing safe operation metadata: %s", got)
	}
}

func TestTokenValidationLogDoesNotExposeRequestDetails(t *testing.T) {
	const token = "123456789:synthetic-token-never-valid"
	const validToken = "987654321:valid-token"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, validToken) {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true,"result":{"id":1111111111,"is_bot":true,"first_name":"Test","username":"test_bot"}}`)
			return
		}
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprintf(w, `{"ok":false,"error_code":401,"description":"rejected %s"}`, token)
	}))
	defer server.Close()

	old := slog.Default()
	output := &synchronizedBuffer{}
	slog.SetDefault(slog.New(slog.NewTextHandler(output, nil)))
	defer slog.SetDefault(old)

	testFile := t.TempDir() + "/test.json"
	st, err := store.Open(testFile)
	if err != nil {
		t.Fatalf("failed to open store: %v", err)
	}

	api := tg.New(server.URL, validToken)
	svc, err := core.New(st, api, jev.Disabled{}, core.Options{
		Token:   validToken,
		OwnerID: 123456,
		APIBase: server.URL,
	})
	if err != nil {
		t.Fatalf("failed to create service: %v", err)
	}

	// Try to validate invalid token via web endpoint
	ctx := context.Background()
	err = svc.ValidateBotToken(ctx, token)
	if err == nil {
		t.Fatal("validation should fail with invalid token")
	}

	got := output.String()
	for _, secret := range []string{token, validToken, server.URL, "rejected"} {
		if strings.Contains(got, secret) {
			t.Fatalf("validation log disclosed request details: %s", got)
		}
	}
}

func TestPollingContinuesAfterHTTPRequest(t *testing.T) {
	const token = "123456789:valid-test-token"
	var pollCount int
	var mu sync.Mutex

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bot"+token+"/getMe" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true,"result":{"id":1111111111,"is_bot":true,"first_name":"Test","username":"test_bot"}}`)
			return
		}
		if r.URL.Path == "/bot"+token+"/getUpdates" {
			mu.Lock()
			pollCount++
			mu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true,"result":[]}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	testFile := t.TempDir() + "/test.json"
	st, err := store.Open(testFile)
	if err != nil {
		t.Fatalf("failed to open store: %v", err)
	}

	api := tg.New(server.URL, token)
	svc, err := core.New(st, api, jev.Disabled{}, core.Options{
		Token:   token,
		OwnerID: 123456,
		APIBase: server.URL,
	})
	if err != nil {
		t.Fatalf("failed to create service: %v", err)
	}

	ctx := context.Background()
	svc.StartPolling(ctx)
	defer svc.StopPolling()

	// Wait for some polls
	time.Sleep(200 * time.Millisecond)

	mu.Lock()
	count1 := pollCount
	mu.Unlock()

	if count1 == 0 {
		t.Fatal("polling should have started")
	}

	// Polling should continue independently
	// (Service manages its own polling lifecycle, not tied to HTTP request contexts)
	time.Sleep(200 * time.Millisecond)

	mu.Lock()
	count2 := pollCount
	mu.Unlock()

	if count2 <= count1 {
		t.Fatal("polling should continue independently")
	}
}
