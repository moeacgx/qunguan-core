package owner

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
)

// TestCandidateIsolation verifies candidate bot info is from validation, not cache
func TestCandidateIsolation(t *testing.T) {
	firstBotID := int64(123456789)
	firstUsername := "first_bot"
	renamedUsername := "renamed_bot"

	callCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		username := firstUsername
		if callCount > 1 {
			username = renamedUsername
		}
		resp := getMeResponse{
			OK: true,
			Result: struct {
				ID        int64  `json:"id"`
				IsBot     bool   `json:"is_bot"`
				FirstName string `json:"first_name"`
				Username  string `json:"username"`
			}{
				ID:       firstBotID,
				IsBot:    true,
				Username: username,
			},
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	tm := NewTokenManager("", server.URL)
	ctx := context.Background()

	// First validation
	err := tm.ValidateAndSetCandidate(ctx, "TOKEN_1:stub")
	if err != nil {
		t.Fatalf("first validation failed: %v", err)
	}

	cid1, cname1, ok1 := tm.GetCandidateBotInfo()
	if !ok1 || cid1 != firstBotID || cname1 != firstUsername {
		t.Fatalf("candidate should be %d/%s, got %d/%s", firstBotID, firstUsername, cid1, cname1)
	}

	// Commit it
	if err := tm.CommitCandidate(); err != nil {
		t.Fatalf("commit failed: %v", err)
	}

	expID, expName := tm.GetBotInfo()
	if expID != firstBotID || expName != firstUsername {
		t.Fatalf("committed info should be %d/%s, got %d/%s", firstBotID, firstUsername, expID, expName)
	}

	// Bot renames in reality, validate again with same ID but new name
	err = tm.ValidateAndSetCandidate(ctx, "TOKEN_2:stub")
	if err != nil {
		t.Fatalf("second validation after rename failed: %v", err)
	}

	cid2, cname2, ok2 := tm.GetCandidateBotInfo()
	if !ok2 || cid2 != firstBotID || cname2 != renamedUsername {
		t.Fatalf("candidate should show new name %s, got %s", renamedUsername, cname2)
	}

	// Committed info unchanged until commit
	expID, expName = tm.GetBotInfo()
	if expName != firstUsername {
		t.Fatalf("committed name should stay %s until commit, got %s", firstUsername, expName)
	}
}

// TestCandidateDiscardedBeforeCommit verifies discard clears candidate info
func TestCandidateDiscardedBeforeCommit(t *testing.T) {
	botID := int64(111222333)
	username := "test_bot"

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := getMeResponse{
			OK: true,
			Result: struct {
				ID        int64  `json:"id"`
				IsBot     bool   `json:"is_bot"`
				FirstName string `json:"first_name"`
				Username  string `json:"username"`
			}{
				ID:       botID,
				IsBot:    true,
				Username: username,
			},
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	tm := NewTokenManager("", server.URL)
	ctx := context.Background()

	err := tm.ValidateAndSetCandidate(ctx, "TOKEN_A:stub")
	if err != nil {
		t.Fatalf("validation failed: %v", err)
	}

	cid, cname, ok := tm.GetCandidateBotInfo()
	if !ok || cid != botID || cname != username {
		t.Fatalf("candidate should be %d/%s, got %d/%s", botID, username, cid, cname)
	}

	// Discard without committing
	tm.DiscardCandidate()

	_, _, ok = tm.GetCandidateBotInfo()
	if ok {
		t.Fatal("candidate should be cleared after discard")
	}

	// Committed info should stay unset (never committed)
	expID, _ := tm.GetBotInfo()
	if expID != 0 {
		t.Fatalf("expected bot should stay 0, got %d", expID)
	}
}

// TestFirstBindingPollutionPrevented verifies candidate not polluting expected on first validation
func TestFirstBindingPollutionPrevented(t *testing.T) {
	botA_ID := int64(100)
	botA_Name := "bot_a"
	botB_ID := int64(200)
	botB_Name := "bot_b"

	callCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		id := botA_ID
		name := botA_Name
		if callCount == 2 {
			id = botB_ID
			name = botB_Name
		}
		resp := getMeResponse{
			OK: true,
			Result: struct {
				ID        int64  `json:"id"`
				IsBot     bool   `json:"is_bot"`
				FirstName string `json:"first_name"`
				Username  string `json:"username"`
			}{
				ID:       id,
				IsBot:    true,
				Username: name,
			},
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	tm := NewTokenManager("", server.URL)
	ctx := context.Background()

	// Validate bot A, but don't commit
	err := tm.ValidateAndSetCandidate(ctx, "TOKEN_A:stub")
	if err != nil {
		t.Fatalf("first validation failed: %v", err)
	}

	cid1, cname1, ok1 := tm.GetCandidateBotInfo()
	if !ok1 || cid1 != botA_ID || cname1 != botA_Name {
		t.Fatalf("candidate should be bot A %d/%s, got %d/%s", botA_ID, botA_Name, cid1, cname1)
	}

	// Discard it (user cancels)
	tm.DiscardCandidate()

	// No commit happened, expected should stay 0
	expID, _ := tm.GetBotInfo()
	if expID != 0 {
		t.Fatalf("expected bot should stay 0 after discarded first validation, got %d", expID)
	}

	// Now validate a different bot B
	err = tm.ValidateAndSetCandidate(ctx, "TOKEN_B:stub")
	if err != nil {
		t.Fatalf("second validation failed: %v", err)
	}

	cid2, cname2, ok2 := tm.GetCandidateBotInfo()
	if !ok2 || cid2 != botB_ID || cname2 != botB_Name {
		t.Fatalf("candidate should be bot B %d/%s, got %d/%s", botB_ID, botB_Name, cid2, cname2)
	}

	// Should not reject (expectedBotID still 0, no binding yet)
	// Commit it
	if err := tm.CommitCandidate(); err != nil {
		t.Fatalf("commit bot B failed: %v", err)
	}

	expID, expName := tm.GetBotInfo()
	if expID != botB_ID || expName != botB_Name {
		t.Fatalf("expected bot should now be B %d/%s, got %d/%s", botB_ID, botB_Name, expID, expName)
	}
}

// TestDifferentBotIDRejected verifies identity mismatch is rejected after first commit
func TestDifferentBotIDRejected(t *testing.T) {
	botA_ID := int64(100)
	botB_ID := int64(200)

	callCount := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		id := botA_ID
		if callCount == 2 {
			id = botB_ID
		}
		resp := getMeResponse{
			OK: true,
			Result: struct {
				ID        int64  `json:"id"`
				IsBot     bool   `json:"is_bot"`
				FirstName string `json:"first_name"`
				Username  string `json:"username"`
			}{
				ID:    id,
				IsBot: true,
			},
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}))
	defer server.Close()

	tm := NewTokenManager("", server.URL)
	ctx := context.Background()

	// Validate and commit bot A
	if err := tm.ValidateAndSetCandidate(ctx, "TOKEN_A:stub"); err != nil {
		t.Fatalf("validation A failed: %v", err)
	}
	if err := tm.CommitCandidate(); err != nil {
		t.Fatalf("commit A failed: %v", err)
	}

	expID, _ := tm.GetBotInfo()
	if expID != botA_ID {
		t.Fatalf("expected bot should be A %d, got %d", botA_ID, expID)
	}

	// Try to validate a different bot B
	err := tm.ValidateAndSetCandidate(ctx, "TOKEN_B:stub")
	if err == nil {
		t.Fatal("validation should reject different bot ID after binding")
	}
	// Error should wrap ErrUnexpectedBotIdentity
	if !errors.Is(err, ErrUnexpectedBotIdentity) {
		t.Fatalf("expected ErrUnexpectedBotIdentity, got %v", err)
	}

	// Candidate should not be set
	_, _, ok := tm.GetCandidateBotInfo()
	if ok {
		t.Fatal("candidate should not be set after rejected validation")
	}

	// Expected bot stays unchanged
	expID, _ = tm.GetBotInfo()
	if expID != botA_ID {
		t.Fatalf("expected bot should stay A %d, got %d", botA_ID, expID)
	}
}
