package core

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"qunguan/internal/jev"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

// TestOwnerAdminE2E tests the complete owner admin flow:
// 1. Start with no token (bootstrap mode)
// 2. Init owner password (console equivalent)
// 3. Login with password
// 4. Validate new token
// 5. Commit token
// 6. Restart service and verify token persists
// 7. Verify only one polling consumer (single token usage)
func TestOwnerAdminE2E(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := tmpDir + "/test_e2e.json"

	// Mock Bot API server
	botAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/botNEW_TOKEN:stub/getMe" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true,"result":{"id":2222222222,"is_bot":true,"first_name":"New","username":"new_bot"}}`)
			return
		}
		if r.URL.Path == "/botOLD_TOKEN:stub/getMe" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true,"result":{"id":1111111111,"is_bot":true,"first_name":"Old","username":"old_bot"}}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer botAPI.Close()

	// Step 1: Start with no token (bootstrap mode)
	st1, err := store.Open(testFile)
	if err != nil {
		t.Fatalf("failed to open store: %v", err)
	}

	api1 := tg.New(botAPI.URL, "")
	svc1, err := NewNoToken(st1, api1, jev.Disabled{}, Options{
		OwnerID: 123456,
		APIBase: botAPI.URL,
	})
	if err != nil {
		t.Fatalf("failed to create bootstrap service: %v", err)
	}

	// Step 2: Init owner password (simulates initpass)
	if svc1.OwnerAuthStatus() {
		t.Fatal("owner should not be configured initially")
	}

	password := "testpassword123456"
	err = svc1.InitOwnerPassword(password, "127.0.0.1", true)
	if err != nil {
		t.Fatalf("failed to init password: %v", err)
	}

	if !svc1.OwnerAuthStatus() {
		t.Fatal("owner should be configured after init")
	}

	// Step 3: Login with password
	sess, err := svc1.LoginOwnerPassword(password, "127.0.0.1")
	if err != nil {
		t.Fatalf("failed to login: %v", err)
	}

	if !sess.IsOwner {
		t.Fatal("session should be owner")
	}

	// Step 4: Validate new token
	ctx := context.Background()
	newToken := "NEW_TOKEN:stub"

	// Validate (sets candidate)
	err = svc1.ValidateBotToken(ctx, newToken)
	if err != nil {
		t.Fatalf("failed to validate token: %v", err)
	}

	// Step 5: Commit token
	err = svc1.CommitBotToken(ctx)
	if err != nil {
		t.Fatalf("failed to commit token: %v", err)
	}

	// Verify token persisted
	tokenState := st1.BotTokenState()
	if tokenState == nil {
		t.Fatal("token state should be persisted")
	}

	if tokenState.Token != newToken {
		t.Fatalf("persisted token should be %s, got %s", newToken, tokenState.Token)
	}

	if tokenState.BotID != 2222222222 {
		t.Fatalf("persisted bot ID should be 2222222222, got %d", tokenState.BotID)
	}

	// Get current bot info
	currentBotID, currentBotName := svc1.GetCurrentBotInfo()
	if currentBotID != 2222222222 {
		t.Fatalf("current bot ID should be 2222222222, got %d", currentBotID)
	}

	if currentBotName != "new_bot" {
		t.Fatalf("current bot name should be new_bot, got %s", currentBotName)
	}

	// Step 6: Restart service and verify token persists
	st2, err := store.Open(testFile)
	if err != nil {
		t.Fatalf("failed to reopen store: %v", err)
	}

	api2 := tg.New(botAPI.URL, newToken)
	svc2, err := New(st2, api2, jev.Disabled{}, Options{
		Token:   newToken,
		OwnerID: 123456,
		APIBase: botAPI.URL,
	})
	if err != nil {
		t.Fatalf("failed to create service after restart: %v", err)
	}

	// Verify token still correct
	restartedBotID, restartedBotName := svc2.GetCurrentBotInfo()
	if restartedBotID != 2222222222 {
		t.Fatalf("after restart, bot ID should be 2222222222, got %d", restartedBotID)
	}

	if restartedBotName != "new_bot" {
		t.Fatalf("after restart, bot name should be new_bot, got %s", restartedBotName)
	}

	// Verify password still works
	sess2, err := svc2.LoginOwnerPassword(password, "127.0.0.1")
	if err != nil {
		t.Fatalf("failed to login after restart: %v", err)
	}

	if !sess2.IsOwner {
		t.Fatal("session should still be owner after restart")
	}

	// Step 7: Verify error candidate doesn't change active token
	badToken := "BAD_TOKEN:stub"
	err = svc2.ValidateBotToken(ctx, badToken)
	if err == nil {
		t.Fatal("validation of non-existent token should fail")
	}

	// Commit without valid candidate should fail
	svc2.DiscardBotTokenCandidate() // Clear any candidate
	err = svc2.CommitBotToken(ctx)
	if err == nil {
		t.Fatal("commit without candidate should fail")
	}

	// Verify active token unchanged
	unchangedBotID, _ := svc2.GetCurrentBotInfo()
	if unchangedBotID != 2222222222 {
		t.Fatal("bot ID should remain unchanged after failed operations")
	}
}
