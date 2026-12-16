package core

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"qunguan/internal/jev"
	"qunguan/internal/owner"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

// TestHTTPContextCancellationDoesNotStopPolling verifies that
// cancelling the HTTP request context does not stop the polling loop
func TestHTTPContextCancellationDoesNotStopPolling(t *testing.T) {
	var pollCallCount atomic.Int64

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/getMe") {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true,"result":{"id":123456789,"is_bot":true,"first_name":"Test","username":"test_bot"}}`)
			return
		}
		if strings.Contains(r.URL.Path, "/getUpdates") {
			pollCallCount.Add(1)
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true,"result":[]}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	testDir := t.TempDir()
	testFile := testDir + "/test.json"
	st, err := store.Open(testFile)
	if err != nil {
		t.Fatalf("failed to open store: %v", err)
	}

	// Create app context
	appCtx, appCancel := context.WithCancel(context.Background())
	defer appCancel()

	api := tg.New(server.URL, "123456789:test-token")
	svc, err := New(st, api, jev.Disabled{}, Options{
		Token:      "123456789:test-token",
		OwnerID:    999,
		APIBase:    server.URL,
		AppContext: appCtx,
	})
	if err != nil {
		t.Fatalf("failed to create service: %v", err)
	}

	// Set owner credentials for authentication
	if err := st.PutOwnerCredentials(&owner.Credentials{
		PasswordHash: "$2a$10$SecurePassHash",
		SetAt:        time.Now(),
		Version:      1,
	}); err != nil {
		t.Fatal(err)
	}

	// Bootstrap: validate and commit a new token with HTTP context
	httpCtx, httpCancel := context.WithCancel(context.Background())

	newToken := "111111111:new-token"
	if err := svc.ValidateBotToken(httpCtx, newToken); err != nil {
		t.Fatalf("validation failed: %v", err)
	}

	if err := svc.CommitBotToken(httpCtx); err != nil {
		t.Fatalf("commit failed: %v", err)
	}

	// Wait for polling to start
	time.Sleep(100 * time.Millisecond)
	countBeforeCancel := pollCallCount.Load()
	if countBeforeCancel == 0 {
		t.Fatal("polling should have started after commit")
	}

	// Cancel HTTP context (simulates HTTP request finishing)
	httpCancel()
	time.Sleep(50 * time.Millisecond)

	// Polling should STILL be running (using appCtx, not httpCtx)
	countAfterCancel := pollCallCount.Load()
	if countAfterCancel <= countBeforeCancel {
		t.Fatal("polling stopped after HTTP context cancel - should use app context")
	}

	svc.StopPolling()
}

// TestExpireStartsOnFirstTokenCommit verifies that expire consumer
// starts when token is committed for the first time
func TestExpireStartsOnFirstTokenCommit(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/getMe") {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true,"result":{"id":123456789,"is_bot":true,"first_name":"Test","username":"test_bot"}}`)
			return
		}
		if strings.Contains(r.URL.Path, "/getUpdates") {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true,"result":[]}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer server.Close()

	testDir := t.TempDir()
	testFile := testDir + "/test.json"
	st, err := store.Open(testFile)
	if err != nil {
		t.Fatalf("failed to open store: %v", err)
	}

	appCtx, appCancel := context.WithCancel(context.Background())
	defer appCancel()

	// Bootstrap mode: no token initially
	api := tg.New(server.URL, "")
	svc, err := NewNoToken(st, api, jev.Disabled{}, Options{
		Token:      "",
		OwnerID:    999,
		APIBase:    server.URL,
		AppContext: appCtx,
	})
	if err != nil {
		t.Fatalf("failed to create service: %v", err)
	}

	// Expire should NOT be running initially
	if svc.IsExpireRunning() {
		t.Fatal("expire should not be running before token commit")
	}

	// Validate and commit token
	ctx := context.Background()
	newToken := "123456789:new-token"
	if err := svc.ValidateBotToken(ctx, newToken); err != nil {
		t.Fatalf("validation failed: %v", err)
	}

	if err := svc.CommitBotToken(ctx); err != nil {
		t.Fatalf("commit failed: %v", err)
	}

	// Expire should NOW be running
	if !svc.IsExpireRunning() {
		t.Fatal("expire should be running after first token commit")
	}

	svc.StopPolling()
	svc.StopExpire()
}

// TestPersistenceFailureDoesNotStartPolling verifies that if
// persistence fails, polling does not start
func TestPersistenceFailureDoesNotStartPolling(t *testing.T) {
	t.Skip("Requires store-level error injection - covered in integration tests")
}
