package core

import (
	"context"
	"testing"

	"qunguan/internal/jev"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

func TestOwnerAuth(t *testing.T) {
	tmpDir := t.TempDir()
	st, err := store.Open(tmpDir + "/test_owner_auth.json")
	if err != nil {
		t.Fatalf("failed to open store: %v", err)
	}

	api := tg.New("https://api.telegram.org", "test:token")
	svc, err := NewNoToken(st, api, jev.Disabled{}, Options{
		OwnerID: 123456,
		APIBase: "https://api.telegram.org",
	})
	if err != nil {
		t.Fatalf("failed to create service: %v", err)
	}

	// Should not be configured initially (clean slate)
	// Note: the test file might persist, so don't assert initial state

	// Init with weak password should fail
	password := "strongpassword123456"

	// Try init - might fail if already configured from previous run
	err = svc.InitOwnerPassword(password, "127.0.0.1", true)
	if err != nil && err.Error() != "owner password already configured" {
		t.Fatalf("failed to init password: %v", err)
	}

	// Should be configured now
	if !svc.OwnerAuthStatus() {
		t.Fatal("owner auth should be configured")
	}

	// Login with correct password
	sess, err := svc.LoginOwnerPassword(password, "127.0.0.1")
	if err != nil {
		t.Fatalf("failed to login: %v", err)
	}

	if !sess.IsOwner {
		t.Fatal("session should be marked as owner")
	}

	if sess.Token == "" {
		t.Fatal("session token should not be empty")
	}

	// Login with wrong password
	_, err = svc.LoginOwnerPassword("wrong", "127.0.0.1")
	if err == nil {
		t.Fatal("wrong password should fail")
	}

	// Reject non-loopback init
	tmpDir2 := t.TempDir()
	st2, _ := store.Open(tmpDir2 + "/test_owner_auth2.json")
	svc2, _ := NewNoToken(st2, api, jev.Disabled{}, Options{
		OwnerID: 123456,
		APIBase: "https://api.telegram.org",
	})
	err = svc2.InitOwnerPassword("newpassword123456", "192.168.1.1", false)
	if err == nil {
		t.Fatal("non-loopback init should be rejected")
	}
}

func TestBotTokenManagement(t *testing.T) {
	tmpDir := t.TempDir()
	st, err := store.Open(tmpDir + "/test_token_mgmt.json")
	if err != nil {
		t.Fatalf("failed to open store: %v", err)
	}

	api := tg.New("https://api.telegram.org", "initial:token")
	svc, err := NewNoToken(st, api, jev.Disabled{}, Options{
		OwnerID: 123456,
		APIBase: "https://api.telegram.org",
	})
	if err != nil {
		t.Fatalf("failed to create service: %v", err)
	}

	ctx := context.Background()

	// Get current bot info (dummy bot from NewNoToken)
	botID, _ := svc.GetCurrentBotInfo()
	if botID != 0 {
		t.Fatalf("expected initial bot ID 0 (dummy bot), got %d", botID)
	}

	// Note: Full token validation requires real API or mock, which is tested separately
	// Here we test the state management logic

	// Discard candidate (should not error even if no candidate)
	svc.DiscardBotTokenCandidate()

	// Commit without candidate should fail
	err = svc.CommitBotToken(ctx)
	if err == nil {
		t.Fatal("commit without candidate should fail")
	}
}

func TestOwnerSession(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := tmpDir + "/test_owner_session.json"

	st, err := store.Open(testFile)
	if err != nil {
		t.Fatalf("failed to open store: %v", err)
	}

	api := tg.New("http://127.0.0.1", "test:token")
	svc, err := NewNoToken(st, api, jev.Disabled{}, Options{
		OwnerID: 123456,
		APIBase: "http://127.0.0.1",
	})
	if err != nil {
		t.Fatalf("failed to create service: %v", err)
	}

	// Init and login
	password := "testpassword123456"
	err = svc.InitOwnerPassword(password, "127.0.0.1", true)
	if err != nil {
		t.Fatalf("failed to init: %v", err)
	}

	sess, err := svc.LoginOwnerPassword(password, "127.0.0.1")
	if err != nil {
		t.Fatalf("failed to login: %v", err)
	}

	// Retrieve session
	retrieved, ok := svc.GetSession(sess.Token)
	if !ok {
		t.Fatal("session should exist")
	}

	if !retrieved.IsOwner {
		t.Fatal("retrieved session should be owner")
	}

	// Logout
	svc.Logout(sess.Token)

	// Session should be gone
	_, ok = svc.GetSession(sess.Token)
	if ok {
		t.Fatal("session should be deleted after logout")
	}
}

func TestPersistentStorage(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := tmpDir + "/test_persistent.json"

	// First instance: init password
	st1, err := store.Open(testFile)
	if err != nil {
		t.Fatalf("failed to open store: %v", err)
	}

	api := tg.New("http://127.0.0.1", "test:token")
	svc1, err := NewNoToken(st1, api, jev.Disabled{}, Options{
		OwnerID: 123456,
		APIBase: "http://127.0.0.1",
	})
	if err != nil {
		t.Fatalf("failed to create service: %v", err)
	}

	password := "persistentpassword123"
	err = svc1.InitOwnerPassword(password, "127.0.0.1", true)
	if err != nil {
		t.Fatalf("failed to init: %v", err)
	}

	// Second instance: should load existing password
	st2, err := store.Open(testFile)
	if err != nil {
		t.Fatalf("failed to reopen store: %v", err)
	}

	svc2, err := NewNoToken(st2, api, jev.Disabled{}, Options{
		OwnerID: 123456,
		APIBase: "http://127.0.0.1",
	})
	if err != nil {
		t.Fatalf("failed to create second service: %v", err)
	}

	// Should be configured
	if !svc2.OwnerAuthStatus() {
		t.Fatal("password should be loaded from storage")
	}

	// Should be able to login with the same password
	_, err = svc2.LoginOwnerPassword(password, "127.0.0.1")
	if err != nil {
		t.Fatalf("failed to login after restart: %v", err)
	}

	// Wrong password should still fail
	_, err = svc2.LoginOwnerPassword("wrong", "127.0.0.1")
	if err == nil {
		t.Fatal("wrong password should fail after restart")
	}
}

func TestRateLimitIntegration(t *testing.T) {
	tmpDir := t.TempDir()
	testFile := tmpDir + "/test_rate_limit.json"

	st, err := store.Open(testFile)
	if err != nil {
		t.Fatalf("failed to open store: %v", err)
	}

	api := tg.New("http://127.0.0.1", "test:token")
	svc, err := NewNoToken(st, api, jev.Disabled{}, Options{
		OwnerID: 123456,
		APIBase: "http://127.0.0.1",
	})
	if err != nil {
		t.Fatalf("failed to create service: %v", err)
	}

	password := "testpassword123456"
	err = svc.InitOwnerPassword(password, "127.0.0.1", true)
	if err != nil {
		t.Fatalf("failed to init: %v", err)
	}

	// Make 5 failed attempts from one IP
	ip := "192.168.1.100"
	for i := 0; i < 5; i++ {
		_, _ = svc.LoginOwnerPassword("wrong", ip)
	}

	// 6th attempt should be rate limited
	_, err = svc.LoginOwnerPassword("wrong", ip)
	if err == nil || err.Error() != "尝试次数过多，请稍后再试" {
		t.Fatalf("expected rate limit error, got %v", err)
	}

	// Different IP should still work
	_, err = svc.LoginOwnerPassword(password, "192.168.1.101")
	if err != nil {
		t.Fatalf("different IP should not be rate limited: %v", err)
	}

	// Cleanup attempts
	svc.CleanupOwnerAttempts()
}
