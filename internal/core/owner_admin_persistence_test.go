package core

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"qunguan/internal/jev"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

// TestTokenCommitPersistenceFailure verifies consistency when persistence fails
func TestTokenCommitPersistenceFailure(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := tmpDir + "/test_persist_fail.json"


	// Mock Bot API - same bot, different tokens (simulating regenerated token)
	botAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Both tokens belong to the same bot
		if r.URL.Path == "/botTOKEN_A:stub/getMe" || r.URL.Path == "/botTOKEN_B:stub/getMe" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true,"result":{"id":1111111111,"is_bot":true,"first_name":"Test Bot","username":"test_bot"}}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer botAPI.Close()

	// Initialize with token A
	st, err := store.Open(testFile)
	if err != nil {
		t.Fatalf("failed to open store: %v", err)
	}

	tokenA := "TOKEN_A:stub"
	api := tg.New(botAPI.URL, tokenA)
	svc, err := New(st, api, jev.Disabled{}, Options{
		Token:   tokenA,
		OwnerID: 123456,
		APIBase: botAPI.URL,
	})
	if err != nil {
		t.Fatalf("failed to create service: %v", err)
	}

	// Verify initial state
	botID, _ := svc.GetCurrentBotInfo()
	if botID != 1111111111 {
		t.Fatalf("initial bot ID should be 1111111111, got %d", botID)
	}

	// Validate token B (same bot, regenerated token)
	ctx := context.Background()
	tokenB := "TOKEN_B:stub"
	err = svc.ValidateBotToken(ctx, tokenB)
	if err != nil {
		t.Fatalf("failed to validate token B: %v", err)
	}

	// Make data file read-only to simulate persistence failure
	err = os.Chmod(testFile, 0444)
	if err != nil {
		t.Fatalf("failed to make file read-only: %v", err)
	}
	defer os.Chmod(testFile, 0644)

	// Attempt to commit (may fail on persistence)
	_ = svc.CommitBotToken(ctx)

	// Restore permissions
	os.Chmod(testFile, 0644)

	// Verify consistency: in-memory and persisted state must match
	botID, botName := svc.GetCurrentBotInfo()

	st2, err := store.Open(testFile)
	if err != nil {
		t.Fatalf("failed to reopen store: %v", err)
	}
	persistedState := st2.BotTokenState()

	if persistedState != nil {
		if botID != persistedState.BotID {
			t.Fatalf("inconsistency: in-memory bot ID %d != persisted %d", botID, persistedState.BotID)
		}
		if botName != persistedState.BotUsername {
			t.Fatalf("inconsistency: in-memory bot name %s != persisted %s", botName, persistedState.BotUsername)
		}
	}

	// Cleanup

}

// TestTokenRotationSwitchesActiveBot verifies atomic bot identity switch
func TestTokenRotationSwitchesActiveBot(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := tmpDir + "/test_active_switch.json"


	// Mock Bot API - same bot, different tokens
	botAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/botOLD_TOKEN:stub/getMe" || r.URL.Path == "/botNEW_TOKEN:stub/getMe" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true,"result":{"id":1111111111,"is_bot":true,"first_name":"Test Bot","username":"test_bot"}}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer botAPI.Close()

	// Start with old token
	st, err := store.Open(testFile)
	if err != nil {
		t.Fatalf("failed to open store: %v", err)
	}

	oldToken := "OLD_TOKEN:stub"
	api := tg.New(botAPI.URL, oldToken)
	svc, err := New(st, api, jev.Disabled{}, Options{
		Token:   oldToken,
		OwnerID: 123456,
		APIBase: botAPI.URL,
	})
	if err != nil {
		t.Fatalf("failed to create service: %v", err)
	}

	// Verify old token active
	botID, _ := svc.GetCurrentBotInfo()
	if botID != 1111111111 {
		t.Fatalf("bot ID should be 1111111111, got %d", botID)
	}

	// Rotate to new token
	ctx := context.Background()
	newToken := "NEW_TOKEN:stub"
	err = svc.ValidateBotToken(ctx, newToken)
	if err != nil {
		t.Fatalf("failed to validate new token: %v", err)
	}

	err = svc.CommitBotToken(ctx)
	if err != nil {
		t.Fatalf("failed to commit new token: %v", err)
	}

	// Verify rotation succeeded
	botID, _ = svc.GetCurrentBotInfo()
	if botID != 1111111111 {
		t.Fatalf("bot ID should still be 1111111111 after rotation, got %d", botID)
	}

	// Cleanup

}

// TestMultipleRotationsPreserveConsistency verifies multiple rotations work correctly
func TestMultipleRotationsPreserveConsistency(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := tmpDir + "/test_multi_rotation.json"


	// Mock Bot API - same bot, 3 different tokens
	botAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/botTOKEN_1:stub/getMe",
			r.URL.Path == "/botTOKEN_2:stub/getMe",
			r.URL.Path == "/botTOKEN_3:stub/getMe":
			fmt.Fprint(w, `{"ok":true,"result":{"id":1111111111,"is_bot":true,"first_name":"Test Bot","username":"test_bot"}}`)
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer botAPI.Close()

	st, err := store.Open(testFile)
	if err != nil {
		t.Fatalf("failed to open store: %v", err)
	}

	// Start with token 1
	api := tg.New(botAPI.URL, "TOKEN_1:stub")
	svc, err := New(st, api, jev.Disabled{}, Options{
		Token:   "TOKEN_1:stub",
		OwnerID: 123456,
		APIBase: botAPI.URL,
	})
	if err != nil {
		t.Fatalf("failed to create service: %v", err)
	}

	ctx := context.Background()

	// Verify token 1
	botID, _ := svc.GetCurrentBotInfo()
	if botID != 1111111111 {
		t.Fatalf("expected bot ID 1111111111, got %d", botID)
	}

	// Rotate to token 2
	err = svc.ValidateBotToken(ctx, "TOKEN_2:stub")
	if err != nil {
		t.Fatalf("failed to validate token 2: %v", err)
	}
	err = svc.CommitBotToken(ctx)
	if err != nil {
		t.Fatalf("failed to commit token 2: %v", err)
	}

	// Rotate to token 3
	err = svc.ValidateBotToken(ctx, "TOKEN_3:stub")
	if err != nil {
		t.Fatalf("failed to validate token 3: %v", err)
	}
	err = svc.CommitBotToken(ctx)
	if err != nil {
		t.Fatalf("failed to commit token 3: %v", err)
	}

	botID, _ = svc.GetCurrentBotInfo()
	if botID != 1111111111 {
		t.Fatalf("expected bot ID 1111111111 after rotations, got %d", botID)
	}

	// Verify persistence
	st2, err := store.Open(testFile)
	if err != nil {
		t.Fatalf("failed to reopen store: %v", err)
	}
	persistedState := st2.BotTokenState()
	if persistedState == nil {
		t.Fatal("persisted state should exist")
	}
	if persistedState.Token != "TOKEN_3:stub" {
		t.Fatalf("persisted token should be TOKEN_3:stub, got %s", persistedState.Token)
	}

	// Cleanup

}

// TestNoLeakInLogs verifies that sensitive credentials don't appear in error messages
func TestNoLeakInLogs(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := tmpDir + "/test_no_leak.json"


	// Mock Bot API that always fails
	botAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		fmt.Fprint(w, `{"ok":false,"error_code":401,"description":"Unauthorized"}`)
	}))
	defer botAPI.Close()

	st, err := store.Open(testFile)
	if err != nil {
		t.Fatalf("failed to open store: %v", err)
	}

	api := tg.New(botAPI.URL, "")
	svc, err := NewNoToken(st, api, jev.Disabled{}, Options{
		OwnerID: 123456,
		APIBase: botAPI.URL,
	})
	if err != nil {
		t.Fatalf("failed to create service: %v", err)
	}

	ctx := context.Background()
	sensitiveToken := "1234567890:ABCdef_SecretToken_xyz"

	err = svc.ValidateBotToken(ctx, sensitiveToken)
	if err == nil {
		t.Fatal("validation should fail with unauthorized API")
	}

	// Verify error message doesn't contain sensitive parts
	errorMsg := err.Error()
	tokenParts := []string{
		"ABCdef_SecretToken_xyz",
		"SecretToken",
	}
	for _, part := range tokenParts {
		if len(part) > 5 && contains(errorMsg, part) {
			t.Fatalf("error message contains sensitive token part '%s': %s", part, errorMsg)
		}
	}

	// Cleanup

}

func contains(s, substr string) bool {
	if len(substr) == 0 || len(s) < len(substr) {
		return false
	}
	for i := 0; i <= len(s)-len(substr); i++ {
		if s[i:i+len(substr)] == substr {
			return true
		}
	}
	return false
}
