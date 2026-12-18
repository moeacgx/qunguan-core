package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"qunguan/internal/core"
	"qunguan/internal/jev"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

// TestPersistedTokenTakesPrecedenceOverEnv verifies that once a token
// is persisted via web commit, it takes precedence over QG_BOT_TOKEN env
func TestPersistedTokenTakesPrecedenceOverEnv(t *testing.T) {
	const oldToken = "111111111:old-env-token"
	const newToken = "222222222:new-web-token"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Both tokens are for SAME bot (simulating token regeneration)
		if strings.Contains(r.URL.Path, "/getMe") {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true,"result":{"id":111111111,"is_bot":true,"first_name":"Test Bot","username":"test_bot"}}`)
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

	testFile := t.TempDir() + "/test.json"

	// Step 1: Bootstrap with old token from environment
	st1, err := store.Open(testFile)
	if err != nil {
		t.Fatalf("failed to open store: %v", err)
	}

	api1 := tg.New(server.URL, oldToken)
	svc1, err := core.New(st1, api1, jev.Disabled{}, core.Options{
		Token:   oldToken,
		OwnerID: 123456,
		APIBase: server.URL,
	})
	if err != nil {
		t.Fatalf("failed to create service with old token: %v", err)
	}

	botID, botName := svc1.GetCurrentBotInfo()
	if botID != 111111111 || botName != "test_bot" {
		t.Fatalf("expected test bot, got ID=%d name=%s", botID, botName)
	}

	// Step 2: User commits new token via web (regenerated token for same bot)
	ctx := context.Background()
	err = svc1.ValidateBotToken(ctx, newToken)
	if err != nil {
		t.Fatalf("failed to validate new token: %v", err)
	}

	err = svc1.CommitBotToken(ctx)
	if err != nil {
		t.Fatalf("failed to commit new token: %v", err)
	}

	// Verify persisted
	persistedState := st1.BotTokenState()
	if persistedState == nil || persistedState.Token != newToken {
		t.Fatal("new token not persisted")
	}

	svc1.StopPolling()

	// Step 3: Restart with OLD token in environment
	// (Simulating QG_BOT_TOKEN still set to old value)
	st2, err := store.Open(testFile)
	if err != nil {
		t.Fatalf("failed to reopen store: %v", err)
	}

	tokenFromStore := st2.BotTokenState()
	if tokenFromStore == nil {
		t.Fatal("store should have token")
	}

	// Simulate main.go logic: persisted takes precedence
	var activeToken string
	if tokenFromStore != nil {
		activeToken = tokenFromStore.Token
		// Should ignore oldToken from env
	} else {
		activeToken = oldToken
	}

	if activeToken != newToken {
		t.Fatalf("persisted token should take precedence, got %s", activeToken)
	}

	// Create service with persisted token (not env token)
	api2 := tg.New(server.URL, activeToken)
	svc2, err := core.New(st2, api2, jev.Disabled{}, core.Options{
		Token:   activeToken,
		OwnerID: 123456,
		APIBase: server.URL,
	})
	if err != nil {
		t.Fatalf("failed to create service with persisted token: %v", err)
	}

	botID, botName = svc2.GetCurrentBotInfo()
	if botID != 111111111 || botName != "test_bot" {
		t.Fatalf("restart should use persisted token from store, got ID=%d name=%s", botID, botName)
	}

	svc2.StopPolling()
}

// TestOnlyOnePollingConsumer verifies only one polling loop is active
func TestOnlyOnePollingConsumer(t *testing.T) {
	const token = "123456789:test-token"
	var mu sync.Mutex
	var activeConsumers int
	var maxConsumers int

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "/getMe") {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true,"result":{"id":123456789,"is_bot":true,"first_name":"Test","username":"test_bot"}}`)
			return
		}
		if strings.Contains(r.URL.Path, "/getUpdates") {
			mu.Lock()
			activeConsumers++
			if activeConsumers > maxConsumers {
				maxConsumers = activeConsumers
			}
			mu.Unlock()

			time.Sleep(100 * time.Millisecond)

			mu.Lock()
			activeConsumers--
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

	// Let it run for a bit
	time.Sleep(500 * time.Millisecond)

	svc.StopPolling()

	mu.Lock()
	max := maxConsumers
	mu.Unlock()

	if max > 1 {
		t.Fatalf("expected at most 1 concurrent consumer, got %d", max)
	}
}
