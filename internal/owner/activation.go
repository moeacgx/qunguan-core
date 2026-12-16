package owner

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"sync"
	"time"
)

var (
	ErrNoActivation      = errors.New("no activation code configured")
	ErrActivationExpired = errors.New("activation code expired")
	ErrActivationUsed    = errors.New("activation code already used")
	ErrActivationInvalid = errors.New("activation code invalid")
)

// ActivationState represents the one-time activation credential state
type ActivationState struct {
	Code      string    `json:"code"`
	CreatedAt time.Time `json:"created_at"`
	ExpiresAt time.Time `json:"expires_at"`
	Used      bool      `json:"used"`
	UsedAt    time.Time `json:"used_at,omitempty"`
}

// ActivationManager handles one-time activation codes for first-time setup
type ActivationManager struct {
	mu    sync.Mutex
	state *ActivationState
}

func NewActivationManager(state *ActivationState) *ActivationManager {
	return &ActivationManager{state: state}
}

// GenerateActivationCode creates a new high-entropy activation code
// Returns the code and state for persistence
func GenerateActivationCode(validDuration time.Duration) (*ActivationState, error) {
	// Generate 32 bytes of entropy (256 bits)
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	code := base64.RawURLEncoding.EncodeToString(b)

	now := time.Now().UTC()
	state := &ActivationState{
		Code:      code,
		CreatedAt: now,
		ExpiresAt: now.Add(validDuration),
		Used:      false,
	}
	return state, nil
}

// VerifyAndConsume validates the activation code and marks it as used atomically
// Returns error if code is invalid, expired, already used, or not configured
func (m *ActivationManager) VerifyAndConsume(inputCode string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.state == nil || m.state.Code == "" {
		return ErrNoActivation
	}

	// Check if already used
	if m.state.Used {
		return ErrActivationUsed
	}

	// Check expiration
	if time.Now().After(m.state.ExpiresAt) {
		return ErrActivationExpired
	}

	// Constant-time comparison to prevent timing attacks
	if subtle.ConstantTimeCompare([]byte(inputCode), []byte(m.state.Code)) != 1 {
		return ErrActivationInvalid
	}

	// Mark as used atomically
	m.state.Used = true
	m.state.UsedAt = time.Now().UTC()
	return nil
}

// IsActivationNeeded returns true if owner password is not set and activation is available
func (m *ActivationManager) IsActivationNeeded() bool {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.state == nil {
		return false
	}

	// If activation exists, not used, and not expired
	return !m.state.Used && time.Now().Before(m.state.ExpiresAt)
}

// IsActivationUsed returns true if the activation code has been consumed
func (m *ActivationManager) IsActivationUsed() bool {
	m.mu.Lock()
	defer m.mu.Unlock()

	return m.state != nil && m.state.Used
}

// GetState returns a copy of the current state for persistence
func (m *ActivationManager) GetState() *ActivationState {
	m.mu.Lock()
	defer m.mu.Unlock()

	if m.state == nil {
		return nil
	}

	// Return a copy
	stateCopy := *m.state
	return &stateCopy
}
