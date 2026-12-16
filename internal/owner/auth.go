package owner

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"golang.org/x/crypto/bcrypt"
	"sync"
	"time"
)

var (
	ErrNoPassword        = errors.New("owner password not set")
	ErrWeakPassword      = errors.New("password too weak")
	ErrPasswordMismatch  = errors.New("password incorrect")
	ErrRateLimited       = errors.New("too many login attempts")
	ErrAlreadyConfigured = errors.New("owner password already configured")
)

// MinPasswordStrength requires at least 12 characters
const MinPasswordStrength = 12

type Credentials struct {
	PasswordHash string    `json:"password_hash"`
	SetAt        time.Time `json:"set_at"`
	Version      int       `json:"version"`
}

type LoginAttempt struct {
	Count     int
	FirstTime time.Time
	LastTime  time.Time
}

// Auth manages owner authentication with rate limiting
type Auth struct {
	mu       sync.Mutex
	creds    *Credentials
	attempts map[string]*LoginAttempt // key: source IP
}

func New(creds *Credentials) *Auth {
	return &Auth{
		creds:    creds,
		attempts: make(map[string]*LoginAttempt),
	}
}

func (a *Auth) IsConfigured() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.creds != nil && a.creds.PasswordHash != ""
}

// InitPassword sets the initial password. Only allowed when no password exists.
// Requires a strong password (>= 12 chars).
func (a *Auth) InitPassword(password string) (*Credentials, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.creds != nil && a.creds.PasswordHash != "" {
		return nil, ErrAlreadyConfigured
	}

	if len(password) < MinPasswordStrength {
		return nil, ErrWeakPassword
	}

	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, fmt.Errorf("hash generation failed: %w", err)
	}

	creds := &Credentials{
		PasswordHash: string(hash),
		SetAt:        time.Now().UTC(),
		Version:      1,
	}
	a.creds = creds
	return creds, nil
}

// VerifyPassword checks the password against the stored hash with rate limiting
// sourceIP is used for rate limiting (per-IP basis)
func (a *Auth) VerifyPassword(password, sourceIP string) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	// Check if configured
	if a.creds == nil || a.creds.PasswordHash == "" {
		return ErrNoPassword
	}

	// Rate limiting: max 5 attempts per 15 minutes per IP
	if err := a.checkRateLimit(sourceIP); err != nil {
		return err
	}

	// Verify password
	err := bcrypt.CompareHashAndPassword([]byte(a.creds.PasswordHash), []byte(password))
	if err != nil {
		a.recordAttempt(sourceIP, false)
		return ErrPasswordMismatch
	}

	a.recordAttempt(sourceIP, true)
	return nil
}

func (a *Auth) checkRateLimit(sourceIP string) error {
	now := time.Now()
	attempt, exists := a.attempts[sourceIP]

	if !exists {
		return nil
	}

	// Reset if more than 15 minutes have passed since first attempt
	if now.Sub(attempt.FirstTime) > 15*time.Minute {
		delete(a.attempts, sourceIP)
		return nil
	}

	// Check if too many attempts
	if attempt.Count >= 5 {
		return ErrRateLimited
	}

	return nil
}

func (a *Auth) recordAttempt(sourceIP string, success bool) {
	now := time.Now()
	attempt, exists := a.attempts[sourceIP]

	if !exists {
		a.attempts[sourceIP] = &LoginAttempt{
			Count:     1,
			FirstTime: now,
			LastTime:  now,
		}
		return
	}

	// Reset if more than 15 minutes have passed
	if now.Sub(attempt.FirstTime) > 15*time.Minute {
		a.attempts[sourceIP] = &LoginAttempt{
			Count:     1,
			FirstTime: now,
			LastTime:  now,
		}
		return
	}

	// If successful, reset the counter
	if success {
		delete(a.attempts, sourceIP)
		return
	}

	// Record failed attempt
	attempt.Count++
	attempt.LastTime = now
}

// CleanupAttempts removes old rate limit entries (call periodically)
func (a *Auth) CleanupAttempts() {
	a.mu.Lock()
	defer a.mu.Unlock()

	now := time.Now()
	for ip, attempt := range a.attempts {
		if now.Sub(attempt.FirstTime) > 15*time.Minute {
			delete(a.attempts, ip)
		}
	}
}

// GenerateSessionToken creates a cryptographically secure session token
func GenerateSessionToken() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.URLEncoding.EncodeToString(b), nil
}

// SecureCompare performs constant-time comparison to prevent timing attacks
func SecureCompare(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}
