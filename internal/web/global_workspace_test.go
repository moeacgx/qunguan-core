package web

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"qunguan/internal/core"
	"qunguan/internal/jev"
	"qunguan/internal/model"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

// TestGlobalWorkspace_OwnerOnly ensures non-owner cannot access global workspace endpoints
func TestGlobalWorkspace_OwnerOnly(t *testing.T) {
	tempDir := t.TempDir()
	st, err := store.Open(tempDir + "/test.json")
	if err != nil {
		t.Fatal(err)
	}

	// Mock TG API
	mockAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		resp := map[string]interface{}{
			"ok": true,
			"result": map[string]interface{}{
				"id":       int64(123),
				"is_bot":   true,
				"username": "testbot",
			},
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(resp)
	}))
	defer mockAPI.Close()

	api := tg.New(mockAPI.URL, "test:token")
	svc, err := core.NewNoToken(st, api, jev.Disabled{}, core.Options{
		OwnerID: 999,
		APIBase: mockAPI.URL,
	})
	if err != nil {
		t.Fatal(err)
	}

	// Init owner password
	pass := "test-pass-123"
	if err := svc.InitOwnerPassword(pass, "127.0.0.1", true); err != nil {
		if err.Error() != "owner password already configured" {
			t.Fatal(err)
		}
	}

	// Owner login
	ownerSess, err := svc.LoginOwnerPassword(pass, "127.0.0.1")
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("Owner session token: %s, IsOwner: %v", ownerSess.Token, ownerSess.IsOwner)

	// Create regular admin session (simulate logged in via Telegram)
	adminSess := model.WebSession{
		Token:     "admin-token-123",
		UserID:    888,
		FirstName: "Admin",
		Username:  "adminuser",
		ExpiresAt: time.Now().Add(24 * time.Hour),
		IsOwner:   false,
	}
	if err := st.PutSession(adminSess); err != nil {
		t.Fatal(err)
	}
	t.Logf("Admin session token: %s, IsOwner: %v", adminSess.Token, adminSess.IsOwner)

	server := New(svc, false, 999)

	tests := []struct {
		name     string
		endpoint string
		method   string
		body     interface{}
		token    string
		wantCode int
		wantErr  string
	}{
		// Owner should succeed
		{
			name:     "owner_system_status",
			endpoint: "/api/owner/system-status",
			method:   "GET",
			token:    ownerSess.Token,
			wantCode: 200,
		},
		{
			name:     "owner_get_global_defaults",
			endpoint: "/api/owner/global-defaults",
			method:   "GET",
			token:    ownerSess.Token,
			wantCode: 200,
		},
		{
			name:     "owner_put_global_defaults",
			endpoint: "/api/owner/global-defaults",
			method:   "PUT",
			body: map[string]interface{}{
				"verify_type":        "math",
				"verify_timeout_sec": 60,
				"verify_fail_action": "kick",
			},
			token:    ownerSess.Token,
			wantCode: 200,
		},
		{
			name:     "owner_get_jev",
			endpoint: "/api/owner/jev-config",
			method:   "GET",
			token:    ownerSess.Token,
			wantCode: 200,
		},
		// Regular admin should fail with 403
		{
			name:     "admin_system_status",
			endpoint: "/api/owner/system-status",
			method:   "GET",
			token:    adminSess.Token,
			wantCode: 403,
			wantErr:  "仅所有者可查看系统状态",
		},
		{
			name:     "admin_get_global_defaults",
			endpoint: "/api/owner/global-defaults",
			method:   "GET",
			token:    adminSess.Token,
			wantCode: 403,
			wantErr:  "仅所有者可读取全局默认规则",
		},
		{
			name:     "admin_put_global_defaults",
			endpoint: "/api/owner/global-defaults",
			method:   "PUT",
			body: map[string]interface{}{
				"verify_type": "math",
			},
			token:    adminSess.Token,
			wantCode: 403,
			wantErr:  "仅所有者可修改全局默认规则",
		},
		{
			name:     "admin_get_jev",
			endpoint: "/api/owner/jev-config",
			method:   "GET",
			token:    adminSess.Token,
			wantCode: 403,
			wantErr:  "仅所有者可读取 JEV 配置",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var req *http.Request
			if tt.body != nil {
				bodyBytes, _ := json.Marshal(tt.body)
				req = httptest.NewRequest(tt.method, tt.endpoint, bytes.NewReader(bodyBytes))
				req.Header.Set("Content-Type", "application/json")
			} else {
				req = httptest.NewRequest(tt.method, tt.endpoint, nil)
			}
			req.AddCookie(&http.Cookie{Name: "qg_session", Value: tt.token})

			w := httptest.NewRecorder()
			server.ServeHTTP(w, req)

			if w.Code != tt.wantCode {
				t.Errorf("expected status %d, got %d. Body: %s", tt.wantCode, w.Code, w.Body.String())
			}

			if tt.wantErr != "" {
				var resp map[string]interface{}
				if err := json.Unmarshal(w.Body.Bytes(), &resp); err != nil {
					t.Fatalf("failed to parse error response: %v", err)
				}
				if errMsg, ok := resp["error"].(string); !ok || errMsg != tt.wantErr {
					t.Errorf("expected error %q, got %q", tt.wantErr, errMsg)
				}
			}
		})
	}
}
