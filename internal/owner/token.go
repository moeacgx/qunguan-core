package owner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

var (
	ErrTokenValidationFailed = errors.New("token validation failed")
	ErrUnexpectedBotIdentity = errors.New("bot identity mismatch")
	ErrNoTokenProvided       = errors.New("no token provided")
)

// TokenManager handles atomic Bot Token rotation with validation
type TokenManager struct {
	mu                 sync.RWMutex
	currentToken       string
	candidateToken     string
	candidateBotID     int64  // Bot info from candidate validation
	candidateBotName   string // Bot username from candidate validation
	apiBase            string
	expectedBotID      int64 // Set after first successful commit
	expectedBotName    string
	httpClient         *http.Client
}

func NewTokenManager(initialToken, apiBase string) *TokenManager {
	return &TokenManager{
		currentToken: initialToken,
		apiBase:      strings.TrimRight(apiBase, "/"),
		httpClient: &http.Client{
			Timeout: 10 * time.Second,
		},
	}
}

// GetCurrentToken returns the active token (read-only)
func (tm *TokenManager) GetCurrentToken() string {
	tm.mu.RLock()
	defer tm.mu.RUnlock()
	return tm.currentToken
}

// ValidateAndSetCandidate validates a new token via official Bot API
// and stores it as a candidate without committing yet
func (tm *TokenManager) ValidateAndSetCandidate(ctx context.Context, newToken string) error {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	if newToken == "" {
		return ErrNoTokenProvided
	}

	// Validate via official HTTPS Bot API getMe
	botInfo, err := tm.getMeFromAPI(ctx, newToken)
	if err != nil {
		// Return error as-is (already sanitized by getMeFromAPI)
		return err
	}

	// Check bot identity if we have an expected bot (after first commit)
	if tm.expectedBotID != 0 {
		if botInfo.ID != tm.expectedBotID {
			return fmt.Errorf("%w: expected bot ID %d, got %d", ErrUnexpectedBotIdentity, tm.expectedBotID, botInfo.ID)
		}
	}

	// Store as candidate with this validation's bot info
	tm.candidateToken = newToken
	tm.candidateBotID = botInfo.ID
	tm.candidateBotName = botInfo.Username

	return nil
}

// CommitCandidate atomically switches to the validated candidate token
func (tm *TokenManager) CommitCandidate() error {
	tm.mu.Lock()
	defer tm.mu.Unlock()

	if tm.candidateToken == "" {
		return errors.New("no candidate token to commit")
	}

	tm.currentToken = tm.candidateToken
	tm.expectedBotID = tm.candidateBotID
	tm.expectedBotName = tm.candidateBotName
	tm.candidateToken = ""
	tm.candidateBotID = 0
	tm.candidateBotName = ""
	return nil
}

// GetCandidateState returns the state that would result from committing candidate
// This allows the caller to persist state before committing in-memory
func (tm *TokenManager) GetCandidateState() (TokenState, error) {
	tm.mu.RLock()
	defer tm.mu.RUnlock()

	if tm.candidateToken == "" {
		return TokenState{}, errors.New("no candidate token to commit")
	}

	return TokenState{
		Token:         tm.candidateToken,
		BotID:         tm.candidateBotID,
		BotUsername:   tm.candidateBotName,
		LastRotatedAt: time.Now().UTC(),
	}, nil
}

// DiscardCandidate removes the candidate without committing
func (tm *TokenManager) DiscardCandidate() {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	tm.candidateToken = ""
	tm.candidateBotID = 0
	tm.candidateBotName = ""
}

// GetBotInfo returns current bot identity info
func (tm *TokenManager) GetBotInfo() (int64, string) {
	tm.mu.RLock()
	defer tm.mu.RUnlock()
	return tm.expectedBotID, tm.expectedBotName
}

// GetCandidateBotInfo returns candidate bot info if validation succeeded
func (tm *TokenManager) GetCandidateBotInfo() (int64, string, bool) {
	tm.mu.RLock()
	defer tm.mu.RUnlock()
	if tm.candidateToken == "" {
		return 0, "", false
	}
	return tm.candidateBotID, tm.candidateBotName, true
}

type getMeResponse struct {
	OK     bool `json:"ok"`
	Result struct {
		ID        int64  `json:"id"`
		IsBot     bool   `json:"is_bot"`
		FirstName string `json:"first_name"`
		Username  string `json:"username"`
	} `json:"result"`
	Description string `json:"description"`
}

// getMeFromAPI calls the official Telegram Bot API getMe endpoint
func (tm *TokenManager) getMeFromAPI(ctx context.Context, token string) (*struct {
	ID       int64
	Username string
}, error) {
	// Construct the official Bot API URL
	url := fmt.Sprintf("%s/bot%s/getMe", tm.apiBase, token)

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, &ValidationError{Category: "request_build"}
	}

	resp, err := tm.httpClient.Do(req)
	if err != nil {
		return nil, &ValidationError{Category: "transport"}
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, &ValidationError{Category: "response_read", Status: resp.StatusCode}
	}

	var result getMeResponse
	if err := json.Unmarshal(body, &result); err != nil {
		return nil, &ValidationError{Category: "response_decode", Status: resp.StatusCode}
	}

	if !result.OK {
		return nil, &ValidationError{Category: "bot_api", Status: resp.StatusCode, Description: "unauthorized"}
	}

	if !result.Result.IsBot {
		return nil, &ValidationError{Category: "bot_api", Description: "not a bot"}
	}

	return &struct {
		ID       int64
		Username string
	}{
		ID:       result.Result.ID,
		Username: result.Result.Username,
	}, nil
}

// ValidationError represents a sanitized token validation error
type ValidationError struct {
	Category    string
	Status      int
	Description string
}

func (e *ValidationError) Error() string {
	if e.Description != "" {
		return fmt.Sprintf("validation failed: category=%s description=%s", e.Category, e.Description)
	}
	if e.Status != 0 {
		return fmt.Sprintf("validation failed: category=%s status=%d", e.Category, e.Status)
	}
	return fmt.Sprintf("validation failed: category=%s", e.Category)
}

// SerializeState returns the persistent state for storage
func (tm *TokenManager) SerializeState() TokenState {
	tm.mu.RLock()
	defer tm.mu.RUnlock()
	return TokenState{
		Token:         tm.currentToken,
		BotID:         tm.expectedBotID,
		BotUsername:   tm.expectedBotName,
		LastRotatedAt: time.Now().UTC(),
	}
}

// RestoreState loads persistent state
func (tm *TokenManager) RestoreState(state TokenState) {
	tm.mu.Lock()
	defer tm.mu.Unlock()
	tm.currentToken = state.Token
	tm.expectedBotID = state.BotID
	tm.expectedBotName = state.BotUsername
}

type TokenState struct {
	Token         string    `json:"token"`
	BotID         int64     `json:"bot_id"`
	BotUsername   string    `json:"bot_username"`
	LastRotatedAt time.Time `json:"last_rotated_at"`
}

// RedactToken returns a safe version of the token for logging
func RedactToken(token string) string {
	if len(token) <= 8 {
		return "[REDACTED]"
	}
	return token[:4] + "..." + token[len(token)-4:]
}
