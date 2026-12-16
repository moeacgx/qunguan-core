package owner

import (
	"testing"
	"time"
)

func TestAuthInit(t *testing.T) {
	auth := New(nil)
	if auth.IsConfigured() {
		t.Fatal("should not be configured initially")
	}

	// Test weak password
	_, err := auth.InitPassword("weak")
	if err != ErrWeakPassword {
		t.Fatalf("expected weak password error, got %v", err)
	}

	// Test strong password
	creds, err := auth.InitPassword("strongpassword123456")
	if err != nil {
		t.Fatalf("failed to init strong password: %v", err)
	}
	if creds.PasswordHash == "" {
		t.Fatal("password hash should not be empty")
	}

	// Test duplicate init
	_, err = auth.InitPassword("anotherpassword12345")
	if err != ErrAlreadyConfigured {
		t.Fatalf("expected already configured error, got %v", err)
	}
}

func TestAuthVerify(t *testing.T) {
	auth := New(nil)
	password := "testpassword123456"

	// Init password
	_, err := auth.InitPassword(password)
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}

	// Test correct password
	err = auth.VerifyPassword(password, "127.0.0.1")
	if err != nil {
		t.Fatalf("verify failed for correct password: %v", err)
	}

	// Test wrong password
	err = auth.VerifyPassword("wrong", "127.0.0.1")
	if err != ErrPasswordMismatch {
		t.Fatalf("expected mismatch error, got %v", err)
	}
}

func TestRateLimit(t *testing.T) {
	auth := New(nil)
	password := "testpassword123456"
	_, err := auth.InitPassword(password)
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}

	// Make 5 failed attempts
	ip := "192.168.1.1"
	for i := 0; i < 5; i++ {
		_ = auth.VerifyPassword("wrong", ip)
	}

	// 6th attempt should be rate limited
	err = auth.VerifyPassword("wrong", ip)
	if err != ErrRateLimited {
		t.Fatalf("expected rate limit error, got %v", err)
	}

	// Different IP should work (not rate limited)
	err = auth.VerifyPassword("wrong", "192.168.1.2")
	if err == ErrRateLimited {
		t.Fatal("different IP should not be rate limited")
	}
	if err != ErrPasswordMismatch {
		t.Fatalf("expected password mismatch for different IP, got %v", err)
	}
}

func TestCleanupAttempts(t *testing.T) {
	auth := New(nil)
	password := "testpassword123456"
	_, err := auth.InitPassword(password)
	if err != nil {
		t.Fatalf("init failed: %v", err)
	}

	// Make some failed attempts
	ip := "192.168.1.1"
	for i := 0; i < 3; i++ {
		_ = auth.VerifyPassword("wrong", ip)
	}

	// Manipulate time by adding attempt with old timestamp
	auth.mu.Lock()
	if attempt, exists := auth.attempts[ip]; exists {
		attempt.FirstTime = time.Now().Add(-20 * time.Minute)
	}
	auth.mu.Unlock()

	// Cleanup should remove old entries
	auth.CleanupAttempts()

	// Should be able to try again without rate limit
	err = auth.VerifyPassword("wrong", ip)
	if err == ErrRateLimited {
		t.Fatal("old attempts should be cleaned up")
	}
}
