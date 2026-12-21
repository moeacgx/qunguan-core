package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"qunguan/internal/jev"
	"qunguan/internal/model"
	"qunguan/internal/owner"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

// TestGlobalDefaults_ZeroGroups ensures owner can read and save global defaults without any groups
func TestGlobalDefaults_ZeroGroups(t *testing.T) {
	st, cleanup := testStore(t)
	defer cleanup()

	svc := testService(t, st, nil)

	// Owner should be able to read global defaults (returns empty if not set)
	defaults := svc.GetGlobalDefaults()
	if defaults == nil {
		t.Fatal("expected non-nil defaults")
	}
	if defaults.VerifyType != "math" {
		t.Errorf("expected default verify_type=math, got %s", defaults.VerifyType)
	}

	// Owner should be able to save new global defaults
	newDefaults := model.GlobalDefaults{
		WelcomeEnabled:      true,
		WelcomeText:         "测试欢迎语",
		VerifyEnabled:       true,
		VerifyType:          "qa",
		VerifyTimeoutSec:    120,
		VerifyFailAction:    "restrict",
		QAQuestion:          "1+1=?",
		QAAnswers:           []string{"2", "二"},
		KeywordEnabled:      true,
		Keywords:            []string{"spam", "ad"},
		AdEnabled:           true,
		NicknameEnabled:     true,
		BioEnabled:          false,
		MessageCheckEnabled: true,
	}
	if err := svc.PutGlobalDefaults(newDefaults); err != nil {
		t.Fatalf("failed to save global defaults: %v", err)
	}

	// Read back and verify
	saved := svc.GetGlobalDefaults()
	if !saved.WelcomeEnabled {
		t.Error("WelcomeEnabled not saved")
	}
	if saved.WelcomeText != "测试欢迎语" {
		t.Errorf("WelcomeText mismatch: got %s", saved.WelcomeText)
	}
	if saved.VerifyType != "qa" {
		t.Errorf("VerifyType mismatch: got %s", saved.VerifyType)
	}
	if len(saved.QAAnswers) != 2 {
		t.Errorf("QAAnswers length mismatch: got %d", len(saved.QAAnswers))
	}
	if len(saved.Keywords) != 2 {
		t.Errorf("Keywords length mismatch: got %d", len(saved.Keywords))
	}
}

// TestGlobalDefaults_RestartPersistence ensures global defaults survive restart
func TestGlobalDefaults_RestartPersistence(t *testing.T) {
	tempFile := t.TempDir() + "/state.json"
	st, err := store.Open(tempFile)
	if err != nil {
		t.Fatal(err)
	}

	svc := testService(t, st, nil)

	// Save global defaults
	newDefaults := model.GlobalDefaults{
		WelcomeEnabled: true,
		WelcomeText:    "重启测试",
		VerifyEnabled:  true,
		VerifyType:     "math",
		VerifyTimeoutSec: 90,
		VerifyFailAction: "kick",
		Keywords:         []string{"test"},
	}
	if err := svc.PutGlobalDefaults(newDefaults); err != nil {
		t.Fatalf("failed to save: %v", err)
	}

	// Simulate restart: close and reopen store
	st2, err := store.Open(tempFile)
	if err != nil {
		t.Fatal(err)
	}

	svc2 := testService(t, st2, nil)

	// Verify persistence
	saved := svc2.GetGlobalDefaults()
	if saved.WelcomeText != "重启测试" {
		t.Errorf("WelcomeText not persisted: got %s", saved.WelcomeText)
	}
	if saved.VerifyTimeoutSec != 90 {
		t.Errorf("VerifyTimeoutSec not persisted: got %d", saved.VerifyTimeoutSec)
	}
	if len(saved.Keywords) != 1 || saved.Keywords[0] != "test" {
		t.Errorf("Keywords not persisted: got %v", saved.Keywords)
	}
}

// TestGlobalDefaults_FirstJoinCopies ensures first-time joining group gets global defaults
func TestGlobalDefaults_FirstJoinCopies(t *testing.T) {
	st, cleanup := testStore(t)
	defer cleanup()

	svc := testService(t, st, nil)

	// Set global defaults
	globalDefaults := model.GlobalDefaults{
		WelcomeEnabled:   true,
		WelcomeText:      "全局欢迎",
		VerifyEnabled:    true,
		VerifyType:       "qa",
		VerifyTimeoutSec: 100,
		VerifyFailAction: "restrict",
		QAQuestion:       "测试问题",
		QAAnswers:        []string{"答案1", "答案2"},
		Keywords:         []string{"全局词1", "全局词2"},
		KeywordEnabled:   true,
		AdEnabled:        true,
	}
	if err := svc.PutGlobalDefaults(globalDefaults); err != nil {
		t.Fatal(err)
	}

	// First time joining a group
	testChat := model.Chat{
		ID:    -100111222333,
		Type:  "supergroup",
		Title: "测试群组",
	}
	if err := st.UpsertChat(testChat); err != nil {
		t.Fatal(err)
	}

	// Verify settings got deep copy of global defaults
	settings := st.Settings(testChat.ID)
	if !settings.WelcomeEnabled {
		t.Error("WelcomeEnabled not copied")
	}
	if settings.WelcomeText != "全局欢迎" {
		t.Errorf("WelcomeText not copied: got %s", settings.WelcomeText)
	}
	if settings.VerifyType != "qa" {
		t.Errorf("VerifyType not copied: got %s", settings.VerifyType)
	}
	if settings.VerifyTimeoutSec != 100 {
		t.Errorf("VerifyTimeoutSec not copied: got %d", settings.VerifyTimeoutSec)
	}
	if len(settings.QAAnswers) != 2 {
		t.Errorf("QAAnswers not copied: got %d items", len(settings.QAAnswers))
	}
	if len(settings.Keywords) != 2 {
		t.Errorf("Keywords not copied: got %d items", len(settings.Keywords))
	}
	if !settings.KeywordEnabled {
		t.Error("KeywordEnabled not copied")
	}
	if !settings.AdEnabled {
		t.Error("AdEnabled not copied")
	}

	// Modify chat settings - should not affect global defaults
	settings.WelcomeText = "单群修改"
	settings.Keywords = []string{"单群词"}
	if err := st.PutSettings(settings); err != nil {
		t.Fatal(err)
	}

	// Global defaults should remain unchanged
	gd := svc.GetGlobalDefaults()
	if gd.WelcomeText != "全局欢迎" {
		t.Error("global defaults were affected by chat settings change")
	}
	if len(gd.Keywords) != 2 {
		t.Error("global keywords were affected")
	}
}

// TestGlobalDefaults_RejoinDoesNotOverwrite ensures rejoining group doesn't overwrite existing settings
func TestGlobalDefaults_RejoinDoesNotOverwrite(t *testing.T) {
	st, cleanup := testStore(t)
	defer cleanup()

	svc := testService(t, st, nil)

	// Set global defaults
	globalDefaults := model.GlobalDefaults{
		WelcomeText:      "全局欢迎",
		VerifyEnabled:    true,
		VerifyType:       "math",
		VerifyTimeoutSec: 60,
		VerifyFailAction: "kick",
	}
	if err := svc.PutGlobalDefaults(globalDefaults); err != nil {
		t.Fatal(err)
	}

	// First join
	testChat := model.Chat{
		ID:    -100444555666,
		Type:  "supergroup",
		Title: "测试群组2",
	}
	if err := st.UpsertChat(testChat); err != nil {
		t.Fatal(err)
	}

	// Customize settings
	settings := st.Settings(testChat.ID)
	settings.WelcomeText = "群主自定义欢迎"
	settings.VerifyEnabled = false
	if err := st.PutSettings(settings); err != nil {
		t.Fatal(err)
	}

	// Simulate bot leaving and rejoining (UpsertChat again)
	if err := st.UpsertChat(testChat); err != nil {
		t.Fatal(err)
	}

	// Verify settings were NOT overwritten
	settings2 := st.Settings(testChat.ID)
	if settings2.WelcomeText != "群主自定义欢迎" {
		t.Errorf("settings were overwritten on rejoin: got %s", settings2.WelcomeText)
	}
	if settings2.VerifyEnabled {
		t.Error("VerifyEnabled was overwritten on rejoin")
	}
}

// TestSystemStatus_OwnerOnly ensures system status is returned correctly
func TestSystemStatus_OwnerOnly(t *testing.T) {
	st, cleanup := testStore(t)
	defer cleanup()

	mockAPI := &mockTGAPI{bot: tg.User{ID: 123456, Username: "testbot", IsBot: true}}

	// Save bot token state first
	tokenState := &owner.TokenState{
		Token:         "test-token",
		BotID:         123456,
		BotUsername:   "testbot",
		LastRotatedAt: time.Now(),
	}
	if err := st.PutBotTokenState(tokenState); err != nil {
		t.Fatal(err)
	}

	svc := testService(t, st, mockAPI)

	// Get system status
	status := svc.GetSystemStatus()
	if status.BotID != 123456 {
		t.Errorf("expected bot_id 123456, got %d", status.BotID)
	}
	if status.BotUsername != "testbot" {
		t.Errorf("expected bot_username testbot, got %s", status.BotUsername)
	}
	if !status.BotConfigured {
		t.Error("bot should be configured")
	}
	if status.PollingRunning {
		t.Error("polling should not be running in test")
	}
	if status.JEVConfigured {
		t.Error("JEV should not be configured initially")
	}
}

// TestJEVConfig_ReadWriteCycle ensures JEV config can be read and written
func TestJEVConfig_ReadWriteCycle(t *testing.T) {
	st, cleanup := testStore(t)
	defer cleanup()

	svc := testService(t, st, nil)

	// Read initial (should return defaults)
	cfg := svc.GetJEVConfig()
	if cfg == nil {
		t.Fatal("expected non-nil JEV config")
	}
	if cfg.Model != "jev-guard" {
		t.Errorf("expected default model jev-guard, got %s", cfg.Model)
	}
	if cfg.Configured {
		t.Error("JEV should not be configured initially")
	}

	// Write config (without actual connectivity test)
	ctx := context.Background()
	err := svc.putJEVConfigInternal(ctx, "https://jev.example.com", "test-key-123", "jev-custom", 2000, false)
	if err != nil {
		t.Fatalf("failed to save JEV config: %v", err)
	}

	// Read back
	saved := svc.GetJEVConfig()
	if saved.BaseURL != "https://jev.example.com" {
		t.Errorf("BaseURL mismatch: got %s", saved.BaseURL)
	}
	if saved.Key != "***已配置***" {
		t.Errorf("Key should be redacted: got %s", saved.Key)
	}
	if saved.Model != "jev-custom" {
		t.Errorf("Model mismatch: got %s", saved.Model)
	}
	if saved.Timeout != 2000 {
		t.Errorf("Timeout mismatch: got %d", saved.Timeout)
	}
	if !saved.Configured {
		t.Error("JEV should be marked as configured")
	}

	// Verify system status reflects JEV config
	status := svc.GetSystemStatus()
	if !status.JEVConfigured {
		t.Error("system status should show JEV configured")
	}
	if status.JEVBaseURL != "https://jev.example.com" {
		t.Errorf("system status JEV base URL mismatch: got %s", status.JEVBaseURL)
	}
}

// TestJEVConfig_KeyRedaction ensures key is never sent back to client
func TestJEVConfig_KeyRedaction(t *testing.T) {
	st, cleanup := testStore(t)
	defer cleanup()

	svc := testService(t, st, nil)

	ctx := context.Background()
	secretKey := "super-secret-key-9876543210"

	// Save with real key
	err := svc.putJEVConfigInternal(ctx, "https://jev.example.com", secretKey, "jev-guard", 1500, false)
	if err != nil {
		t.Fatal(err)
	}

	// Read back via service (should be redacted)
	cfg := svc.GetJEVConfig()
	if cfg.Key == secretKey {
		t.Error("key was not redacted!")
	}
	if cfg.Key != "***已配置***" {
		t.Errorf("expected redacted key, got %s", cfg.Key)
	}

	// Verify key is actually stored (by reading from store directly)
	storedCfg := st.JEVConfig()
	if storedCfg.Key != secretKey {
		t.Errorf("key not stored correctly: got %s", storedCfg.Key)
	}

	// Update with placeholder key (should preserve existing)
	err = svc.putJEVConfigInternal(ctx, "https://jev.example.com", "***已配置***", "jev-guard", 1500, false)
	if err != nil {
		t.Fatal(err)
	}

	// Verify key was preserved
	storedCfg2 := st.JEVConfig()
	if storedCfg2.Key != secretKey {
		t.Errorf("key was not preserved on update: got %s", storedCfg2.Key)
	}
}

// TestJEVConfig_RestartPersistence ensures JEV config survives restart
func TestJEVConfig_RestartPersistence(t *testing.T) {
	tempFile := t.TempDir() + "/state.json"
	st, err := store.Open(tempFile)
	if err != nil {
		t.Fatal(err)
	}

	svc := testService(t, st, nil)

	// Save JEV config
	ctx := context.Background()
	err = svc.putJEVConfigInternal(ctx, "https://jev-test.example.com", "persist-key", "jev-model", 3000, false)
	if err != nil {
		t.Fatal(err)
	}

	// Simulate restart
	st2, err := store.Open(tempFile)
	if err != nil {
		t.Fatal(err)
	}

	svc2 := testService(t, st2, nil)

	// Verify persistence
	cfg := svc2.GetJEVConfig()
	if cfg.BaseURL != "https://jev-test.example.com" {
		t.Errorf("BaseURL not persisted: got %s", cfg.BaseURL)
	}
	if !cfg.Configured {
		t.Error("configured status not persisted")
	}

	// Verify key was actually stored (via store)
	storedCfg := st2.JEVConfig()
	if storedCfg.Key != "persist-key" {
		t.Errorf("key not persisted: got %s", storedCfg.Key)
	}
}

// TestRegularAdminNoGlobalAccess ensures regular admin cannot access global workspace
// (This is enforced at web layer, but we document the expectation here)
func TestRegularAdminNoGlobalAccess(t *testing.T) {
	// This test documents that:
	// 1. GetGlobalDefaults, PutGlobalDefaults require owner session (enforced in web layer)
	// 2. GetJEVConfig, PutJEVConfig require owner session (enforced in web layer)
	// 3. Regular chat admin can only manage their own chat settings

	// The actual enforcement is in internal/web/server.go via sess.IsOwner check
	// Core service doesn't enforce auth - that's web layer's job

	st, cleanup := testStore(t)
	defer cleanup()

	svc := testService(t, st, nil)

	// Core service methods work (no auth check at this level)
	defaults := svc.GetGlobalDefaults()
	if defaults == nil {
		t.Fatal("core service should return defaults")
	}

	// But web layer must enforce sess.IsOwner before calling these methods
	// See internal/web/server.go handlers for enforcement
}

// TestJEVConfig_URLChangeRequiresNewKey ensures changing URL requires explicit new key
func TestJEVConfig_URLChangeRequiresNewKey(t *testing.T) {
	st, cleanup := testStore(t)
	defer cleanup()

	svc := testService(t, st, nil)
	ctx := context.Background()

	// Save initial config
	err := svc.putJEVConfigInternal(ctx, "http://localhost:8080", "old-key", "jev-guard", 1500, false)
	if err != nil {
		t.Fatal(err)
	}

	// Try to change URL while using placeholder - should fail
	err = svc.putJEVConfigInternal(ctx, "http://localhost:8081", "***已配置***", "jev-guard", 1500, false)
	if err == nil {
		t.Fatal("expected error when changing URL with placeholder key")
	}
	if !strings.Contains(err.Error(), "更改地址时必须提供新密钥") {
		t.Errorf("unexpected error message: %v", err)
	}

	// Verify old config is preserved
	cfg := st.JEVConfig()
	if cfg.BaseURL != "http://localhost:8080" {
		t.Errorf("URL should not have changed: got %s", cfg.BaseURL)
	}
	if cfg.Key != "old-key" {
		t.Errorf("Key should not have changed: got %s", cfg.Key)
	}
}

// TestGlobalDefaults_ValidationRules ensures validation matches PatchSettings
func TestGlobalDefaults_ValidationRules(t *testing.T) {
	st, cleanup := testStore(t)
	defer cleanup()

	svc := testService(t, st, nil)

	// Test: invalid verify type
	err := svc.PutGlobalDefaults(model.GlobalDefaults{
		VerifyType:       "invalid",
		VerifyTimeoutSec: 60,
		VerifyFailAction: "kick",
	})
	if err == nil {
		t.Error("should reject invalid verify type")
	}

	// Test: QA without question
	err = svc.PutGlobalDefaults(model.GlobalDefaults{
		VerifyType:       "qa",
		VerifyTimeoutSec: 60,
		VerifyFailAction: "kick",
		QAQuestion:       "",
		QAAnswers:        []string{},
	})
	if err == nil {
		t.Error("should require question for QA")
	}

	// Test: valid image type
	err = svc.PutGlobalDefaults(model.GlobalDefaults{
		VerifyType:       "image",
		VerifyTimeoutSec: 60,
		VerifyFailAction: "kick",
	})
	if err != nil {
		t.Errorf("image type should be valid: %v", err)
	}
}
// Helper functions

func testStore(t *testing.T) (*store.Store, func()) {
	t.Helper()
	tempFile := t.TempDir() + "/test.json"
	st, err := store.Open(tempFile)
	if err != nil {
		t.Fatal(err)
	}
	return st, func() {}
}

type mockTGAPI struct {
	bot tg.User
}

func (m *mockTGAPI) GetMe(ctx context.Context) (tg.User, error) {
	return m.bot, nil
}

func (m *mockTGAPI) GetChat(ctx context.Context, id int64) (tg.Chat, error) {
	return tg.Chat{}, nil
}

func (m *mockTGAPI) GetChatAdministrators(ctx context.Context, id int64) ([]tg.ChatMember, error) {
	return nil, nil
}

func (m *mockTGAPI) GetChatMember(ctx context.Context, chatID, userID int64) (tg.ChatMember, error) {
	return tg.ChatMember{}, nil
}

func (m *mockTGAPI) SendMessage(ctx context.Context, chatID int64, text string, kb *tg.InlineKeyboard) (tg.Message, error) {
	return tg.Message{MessageID: 1}, nil
}

func (m *mockTGAPI) EditMessageText(ctx context.Context, chatID int64, messageID int, text string, kb *tg.InlineKeyboard) (tg.Message, error) {
	return tg.Message{}, nil
}

func (m *mockTGAPI) AnswerCallbackQuery(ctx context.Context, id, text string, alert bool) error {
	return nil
}

func (m *mockTGAPI) SendPhoto(ctx context.Context, chatID int64, png []byte, caption string, kb *tg.InlineKeyboard) (tg.Message, error) {
	return tg.Message{}, nil
}

func (m *mockTGAPI) RestrictChatMember(ctx context.Context, chatID, userID int64, perms model.Permissions, until int64) error {
	return nil
}

func (m *mockTGAPI) LiftChatMemberRestrictions(context.Context, int64, int64) error { return nil }

func (m *mockTGAPI) BanChatMember(ctx context.Context, chatID, userID int64) error {
	return nil
}

func (m *mockTGAPI) UnbanChatMember(ctx context.Context, chatID, userID int64) error {
	return nil
}

func (m *mockTGAPI) DeleteMessage(ctx context.Context, chatID int64, messageID int) error {
	return nil
}

func (m *mockTGAPI) SetChatPermissions(ctx context.Context, chatID int64, perms model.Permissions) error {
	return nil
}

func (m *mockTGAPI) GetUpdates(ctx context.Context, offset int64, timeoutSec int) ([]tg.Update, error) {
	return nil, nil
}

func testService(t *testing.T, st *store.Store, api tg.API) *Service {
	t.Helper()

	if api == nil {
		api = &mockTGAPI{bot: tg.User{ID: 123, Username: "testbot", IsBot: true}}
	}

	appCtx := context.Background()

	// Initialize token manager - check if store has token state first
	tokenManager := owner.NewTokenManager("test-token", "https://api.telegram.org")

	var botID int64
	var botUsername string

	if tokenState := st.BotTokenState(); tokenState != nil {
		// Restore from store
		tokenManager.RestoreState(*tokenState)
		botID = tokenState.BotID
		botUsername = tokenState.BotUsername
	} else {
		// Use defaults from API
		botID = 123
		botUsername = "testbot"
		if mockAPI, ok := api.(*mockTGAPI); ok {
			botID = mockAPI.bot.ID
			botUsername = mockAPI.bot.Username
		}

		// Initialize token state for future use
		state := owner.TokenState{
			Token:         "test-token",
			BotID:         botID,
			BotUsername:   botUsername,
			LastRotatedAt: time.Now(),
		}
		tokenManager.RestoreState(state)
	}

	svc := &Service{
		store:        st,
		tg:           api,
		jev:          jev.Disabled{},
		owner:        999999,
		bot:          tg.User{ID: botID, Username: botUsername, IsBot: true},
		tokenManager: tokenManager,
		ownerAuth:    owner.New(nil),
		appCtx:       appCtx,
	}

	return svc
}
