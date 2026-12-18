package web

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"qunguan/internal/core"
	"qunguan/internal/jev"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

// TestTokenValidationE2E verifies web token validation returns candidate info, not cached
func TestTokenValidationE2E(t *testing.T) {
	botID := int64(999888777)
	firstUsername := "original_name"
	renamedUsername := "renamed_name"
	diffBotID := int64(111222333)

	callCount := 0
	mockAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callCount++
		id := botID
		username := firstUsername
		if strings.Contains(r.URL.Path, "TOKEN_RENAME") {
			username = renamedUsername
		}
		if strings.Contains(r.URL.Path, "TOKEN_DIFF") {
			id = diffBotID
		}
		resp := map[string]any{
			"ok": true,
			"result": map[string]any{
				"id":       id,
				"is_bot":   true,
				"username": username,
			},
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}))
	defer mockAPI.Close()

	tmpDir := t.TempDir()
	st, err := store.Open(tmpDir + "/test_web_token_e2e.json")
	if err != nil {
		t.Fatalf("failed to open store: %v", err)
	}

	api := tg.New(mockAPI.URL, "dummy:token")
	svc, err := core.NewNoToken(st, api, jev.Disabled{}, core.Options{
		OwnerID: 123456,
		APIBase: mockAPI.URL,
	})
	if err != nil {
		t.Fatalf("failed to create service: %v", err)
	}

	// Init owner password
	password := "test_password_12345"
	if err := svc.InitOwnerPassword(password, "127.0.0.1", true); err != nil {
		if err.Error() != "owner password already configured" {
			t.Fatalf("failed to init password: %v", err)
		}
	}

	// Owner login
	sess, err := svc.LoginOwnerPassword(password, "127.0.0.1")
	if err != nil {
		t.Fatalf("failed to login: %v", err)
	}

	server := New(svc, false, 123456)
	ts := httptest.NewServer(server)
	defer ts.Close()

	client := &http.Client{}

	// Helper to make requests with session cookie
	makeRequest := func(method, path, body string) (*http.Response, error) {
		req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
		req.AddCookie(&http.Cookie{Name: "qg_session", Value: sess.Token})
		req.Header.Set("Content-Type", "application/json")
		return client.Do(req)
	}

	// First validation with TOKEN_FIRST
	resp, err := makeRequest("POST", "/api/owner/token-validate", `{"token":"TOKEN_FIRST:stub"}`)
	if err != nil {
		t.Fatalf("first validation request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		t.Fatalf("first validation should succeed, got %d", resp.StatusCode)
	}

	var result1 map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&result1); err != nil {
		t.Fatalf("failed to decode first response: %v", err)
	}

	if result1["bot_id"].(float64) != float64(botID) || result1["bot_username"].(string) != firstUsername {
		t.Fatalf("expected %d/%s, got %v/%v", botID, firstUsername, result1["bot_id"], result1["bot_username"])
	}

	// Cancel without commit
	svc.DiscardBotTokenCandidate()

	// Validate again with renamed username (same bot ID)
	resp2, err := makeRequest("POST", "/api/owner/token-validate", `{"token":"TOKEN_RENAME:stub"}`)
	if err != nil {
		t.Fatalf("second validation request failed: %v", err)
	}
	defer resp2.Body.Close()

	if resp2.StatusCode != http.StatusOK {
		t.Fatalf("second validation should succeed, got %d", resp2.StatusCode)
	}

	var result2 map[string]any
	if err := json.NewDecoder(resp2.Body).Decode(&result2); err != nil {
		t.Fatalf("failed to decode second response: %v", err)
	}

	// Should show new username, not cached
	if result2["bot_username"].(string) != renamedUsername {
		t.Fatalf("expected renamed username %s, got %s", renamedUsername, result2["bot_username"])
	}

	// Commit it
	commitResp, err := makeRequest("POST", "/api/owner/token-commit", "{}")
	if err != nil {
		t.Fatalf("commit request failed: %v", err)
	}
	defer commitResp.Body.Close()

	if commitResp.StatusCode != http.StatusOK {
		t.Fatalf("commit should succeed, got %d", commitResp.StatusCode)
	}

	// Now try validating a different bot (should be rejected)
	resp3, err := makeRequest("POST", "/api/owner/token-validate", `{"token":"TOKEN_DIFF:stub"}`)
	if err != nil {
		t.Fatalf("third validation request failed: %v", err)
	}
	defer resp3.Body.Close()

	if resp3.StatusCode == http.StatusOK {
		t.Fatal("validation with different bot ID should be rejected")
	}

	var errResult map[string]any
	if err := json.NewDecoder(resp3.Body).Decode(&errResult); err != nil {
		t.Fatalf("failed to decode error response: %v", err)
	}

	if errMsg := errResult["error"].(string); !strings.Contains(errMsg, "mismatch") && !strings.Contains(errMsg, "不一致") {
		t.Fatalf("expected identity mismatch error, got: %s", errMsg)
	}
}

// TestTokenCommitWithoutValidationFails verifies commit without candidate is rejected
func TestTokenCommitWithoutValidationFails(t *testing.T) {
	tmpDir := t.TempDir()
	st, err := store.Open(tmpDir + "/test_web_no_candidate.json")
	if err != nil {
		t.Fatalf("failed to open store: %v", err)
	}

	api := tg.New("http://127.0.0.1", "dummy:token")
	svc, err := core.NewNoToken(st, api, jev.Disabled{}, core.Options{
		OwnerID: 123456,
		APIBase: "http://127.0.0.1",
	})
	if err != nil {
		t.Fatalf("failed to create service: %v", err)
	}

	password := "test_password_xyz"
	if err := svc.InitOwnerPassword(password, "127.0.0.1", true); err != nil {
		if err.Error() != "owner password already configured" {
			t.Fatalf("failed to init password: %v", err)
		}
	}

	sess, err := svc.LoginOwnerPassword(password, "127.0.0.1")
	if err != nil {
		t.Fatalf("failed to login: %v", err)
	}

	server := New(svc, false, 123456)
	ts := httptest.NewServer(server)
	defer ts.Close()

	req, _ := http.NewRequest("POST", ts.URL+"/api/owner/token-commit", strings.NewReader("{}"))
	req.AddCookie(&http.Cookie{Name: "qg_session", Value: sess.Token})
	req.Header.Set("Content-Type", "application/json")

	client := &http.Client{}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("commit request failed: %v", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusOK {
		t.Fatal("commit without validation should fail")
	}

	var errResult map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&errResult); err != nil {
		t.Fatalf("failed to decode error: %v", err)
	}

	if errResult["error"] == nil {
		t.Fatal("expected error message")
	}
}
