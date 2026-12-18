package core

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"qunguan/internal/jev"
	"qunguan/internal/model"
	"qunguan/internal/owner"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

// TestBootstrapToFirstTokenWithPolling verifies:
// 1. Bootstrap mode (no token)
// 2. First token commit via web
// 3. Polling automatically starts
func TestBootstrapToFirstTokenWithPolling(t *testing.T) {
	testFile := ".tmp/test_bootstrap_polling.json"
	os.MkdirAll(".tmp", 0755)
	os.Remove(testFile)
	defer os.Remove(testFile)

	var getUpdatesCount atomic.Int32

	// Mock Bot API
	botAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/botTEST_TOKEN:stub/getMe" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true,"result":{"id":1111111111,"is_bot":true,"first_name":"Test Bot","username":"test_bot"}}`)
			return
		}
		if r.URL.Path == "/botTEST_TOKEN:stub/getUpdates" {
			getUpdatesCount.Add(1)
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true,"result":[]}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer botAPI.Close()

	// Step 1: Bootstrap mode (no token)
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

	// Verify polling is NOT running
	if svc.IsPolling() {
		t.Fatal("polling should not be running in bootstrap mode")
	}

	// Step 2: Set up owner password
	err = svc.InitOwnerPassword("SecurePass123!", "127.0.0.1", true)
	if err != nil {
		t.Fatalf("failed to init password: %v", err)
	}

	// Step 3: Login
	_, err = svc.LoginOwnerPassword("SecurePass123!", "127.0.0.1")
	if err != nil {
		t.Fatalf("failed to login: %v", err)
	}

	// Step 4: Validate and commit token
	ctx := context.Background()
	err = svc.ValidateBotToken(ctx, "TEST_TOKEN:stub")
	if err != nil {
		t.Fatalf("failed to validate token: %v", err)
	}

	err = svc.CommitBotToken(ctx)
	if err != nil {
		t.Fatalf("failed to commit token: %v", err)
	}

	// Step 5: Verify polling started automatically
	if !svc.IsPolling() {
		t.Fatal("polling should be running after token commit")
	}

	// Step 6: Wait briefly and verify getUpdates was called
	time.Sleep(100 * time.Millisecond)
	count := getUpdatesCount.Load()
	if count == 0 {
		t.Fatal("getUpdates should have been called after polling started")
	}

	// Step 7: Stop polling
	svc.StopPolling()

	// Wait and verify no more calls (allow +1 for in-flight request)
	prevCount := getUpdatesCount.Load()
	time.Sleep(200 * time.Millisecond)
	newCount := getUpdatesCount.Load()
	if newCount > prevCount+1 {
		t.Fatalf("getUpdates should mostly stop after polling stopped, but got %d new calls", newCount-prevCount)
	}
}

// TestRestartWithPersistedToken verifies:
// 1. Token persisted to storage
// 2. Restart without QG_TOKEN env
// 3. Token restored from storage
// 4. Polling starts automatically
func TestRestartWithPersistedToken(t *testing.T) {
	testFile := ".tmp/test_restart_persisted.json"
	os.MkdirAll(".tmp", 0755)
	os.Remove(testFile)
	defer os.Remove(testFile)

	var getUpdatesCount atomic.Int32

	// Mock Bot API
	botAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/botPERSISTED_TOKEN:stub/getMe" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true,"result":{"id":2222222222,"is_bot":true,"first_name":"Persisted Bot","username":"persisted_bot"}}`)
			return
		}
		if r.URL.Path == "/botPERSISTED_TOKEN:stub/getUpdates" {
			getUpdatesCount.Add(1)
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true,"result":[]}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer botAPI.Close()

	// Session 1: Set up and persist token
	{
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

		// Initialize and commit token
		err = svc.InitOwnerPassword("SecurePass123!", "127.0.0.1", true)
		if err != nil {
			t.Fatalf("failed to init password: %v", err)
		}

		ctx := context.Background()
		err = svc.ValidateBotToken(ctx, "PERSISTED_TOKEN:stub")
		if err != nil {
			t.Fatalf("failed to validate token: %v", err)
		}

		err = svc.CommitBotToken(ctx)
		if err != nil {
			t.Fatalf("failed to commit token: %v", err)
		}

		// Verify persisted
		persistedState := st.BotTokenState()
		if persistedState == nil {
			t.Fatal("token state should be persisted")
		}
		if persistedState.Token != "PERSISTED_TOKEN:stub" {
			t.Fatalf("persisted token mismatch: got %s", persistedState.Token)
		}

		svc.StopPolling()
	}

	// Session 2: Restart without QG_TOKEN env, restore from storage
	{
		st, err := store.Open(testFile)
		if err != nil {
			t.Fatalf("failed to reopen store: %v", err)
		}

		// Simulate main.go logic: check storage first
		tokenState := st.BotTokenState()
		if tokenState == nil {
			t.Fatal("token state should exist in storage")
		}

		// Create service with restored token
		api := tg.New(botAPI.URL, tokenState.Token)
		svc, err := New(st, api, jev.Disabled{}, Options{
			Token:   tokenState.Token,
			OwnerID: 123456,
			APIBase: botAPI.URL,
		})
		if err != nil {
			t.Fatalf("failed to create service with restored token: %v", err)
		}

		// Verify bot info restored
		botID, botName := svc.GetCurrentBotInfo()
		if botID != 2222222222 {
			t.Fatalf("bot ID should be 2222222222, got %d", botID)
		}
		if botName != "persisted_bot" {
			t.Fatalf("bot name should be persisted_bot, got %s", botName)
		}

		// Start polling (simulating main.go)
		ctx := context.Background()
		svc.StartPolling(ctx)

		// Verify polling is active
		if !svc.IsPolling() {
			t.Fatal("polling should be active after restart")
		}

		// Wait and verify getUpdates called
		time.Sleep(100 * time.Millisecond)
		count := getUpdatesCount.Load()
		if count == 0 {
			t.Fatal("getUpdates should be called after restart")
		}

		svc.StopPolling()
	}
}

// TestPollingConcurrency verifies polling under concurrent load
func TestPollingConcurrency(t *testing.T) {
	testFile := ".tmp/test_polling_concurrency.json"
	os.MkdirAll(".tmp", 0755)
	os.Remove(testFile)
	defer os.Remove(testFile)

	var getUpdatesCount atomic.Int32
	var maxConcurrent atomic.Int32
	var currentConcurrent atomic.Int32

	// Mock Bot API with artificial delay
	botAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/botCONCURRENT_TOKEN:stub/getMe" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true,"result":{"id":4444444444,"is_bot":true,"first_name":"Concurrent Bot","username":"concurrent_bot"}}`)
			return
		}
		if r.URL.Path == "/botCONCURRENT_TOKEN:stub/getUpdates" {
			// Track concurrency
			current := currentConcurrent.Add(1)
			defer currentConcurrent.Add(-1)

			// Update max
			for {
				max := maxConcurrent.Load()
				if current <= max || maxConcurrent.CompareAndSwap(max, current) {
					break
				}
			}

			getUpdatesCount.Add(1)

			// Simulate network delay
			time.Sleep(50 * time.Millisecond)

			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true,"result":[]}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer botAPI.Close()

	st, err := store.Open(testFile)
	if err != nil {
		t.Fatalf("failed to open store: %v", err)
	}

	api := tg.New(botAPI.URL, "CONCURRENT_TOKEN:stub")
	svc, err := New(st, api, jev.Disabled{}, Options{
		Token:   "CONCURRENT_TOKEN:stub",
		OwnerID: 123456,
		APIBase: botAPI.URL,
	})
	if err != nil {
		t.Fatalf("failed to create service: %v", err)
	}

	ctx := context.Background()
	svc.StartPolling(ctx)
	defer svc.StopPolling()

	// Let polling run for a bit
	time.Sleep(300 * time.Millisecond)

	// Verify polling happened
	count := getUpdatesCount.Load()
	if count == 0 {
		t.Fatal("getUpdates should have been called")
	}

	// Verify only one polling loop (maxConcurrent should be 1)
	max := maxConcurrent.Load()
	if max != 1 {
		t.Fatalf("max concurrent getUpdates should be 1, got %d", max)
	}

	t.Logf("getUpdates called %d times with max concurrency %d", count, max)
}

// TestMultipleStartStopCycles verifies start/stop is idempotent
func TestMultipleStartStopCycles(t *testing.T) {
	testFile := ".tmp/test_start_stop_cycles.json"
	os.MkdirAll(".tmp", 0755)
	os.Remove(testFile)
	defer os.Remove(testFile)

	var getUpdatesCount atomic.Int32

	botAPI := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/botCYCLE_TOKEN:stub/getMe" {
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true,"result":{"id":5555555555,"is_bot":true,"first_name":"Cycle Bot","username":"cycle_bot"}}`)
			return
		}
		if r.URL.Path == "/botCYCLE_TOKEN:stub/getUpdates" {
			getUpdatesCount.Add(1)
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"ok":true,"result":[]}`)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	defer botAPI.Close()

	st, err := store.Open(testFile)
	if err != nil {
		t.Fatalf("failed to open store: %v", err)
	}

	api := tg.New(botAPI.URL, "CYCLE_TOKEN:stub")
	svc, err := New(st, api, jev.Disabled{}, Options{
		Token:   "CYCLE_TOKEN:stub",
		OwnerID: 123456,
		APIBase: botAPI.URL,
	})
	if err != nil {
		t.Fatalf("failed to create service: %v", err)
	}

	ctx := context.Background()

	// Cycle 1
	svc.StartPolling(ctx)
	time.Sleep(100 * time.Millisecond)
	count1 := getUpdatesCount.Load()
	svc.StopPolling()
	time.Sleep(200 * time.Millisecond)
	countAfterStop1 := getUpdatesCount.Load()

	// Verify polling stopped (allow +1 for in-flight)
	if countAfterStop1 > count1+1 {
		t.Fatalf("polling should have stopped, but got %d new calls", countAfterStop1-count1)
	}

	// Cycle 2
	svc.StartPolling(ctx)
	time.Sleep(50 * time.Millisecond)
	count2 := getUpdatesCount.Load()
	svc.StopPolling()

	// Verify polling restarted
	if count2 <= count1 {
		t.Fatal("polling should have restarted and made more calls")
	}

	// Multiple stop calls should be safe
	svc.StopPolling()
	svc.StopPolling()

	// Multiple start calls should be safe (restarts polling)
	svc.StartPolling(ctx)
	svc.StartPolling(ctx) // Should stop previous and start new
	time.Sleep(50 * time.Millisecond)
	svc.StopPolling()
}

const (
	rotationOldToken = "OLD_ROT_TOKEN:stub"
	rotationNewToken = "NEW_ROT_TOKEN:stub"
)

type rotationPollCall struct {
	ctx     context.Context
	offset  int64
	err     error
	release chan struct{}
}

type rotationPollAPI struct {
	*tg.Client
	testCtx     context.Context
	calls       chan rotationPollCall
	memberIDs   chan int64
	memberGate  chan struct{}
	memberUntil atomic.Int64
	active      atomic.Int32
	overlap     atomic.Bool
}

func (api *rotationPollAPI) GetChatMember(ctx context.Context, chatID, userID int64) (tg.ChatMember, error) {
	select {
	case api.memberIDs <- userID:
	case <-ctx.Done():
		return tg.ChatMember{}, ctx.Err()
	}
	if userID == 6666666666 && api.memberGate != nil {
		select {
		case <-api.memberGate:
		case <-ctx.Done():
			return tg.ChatMember{}, ctx.Err()
		}
	}
	member := tg.ChatMember{User: tg.User{ID: userID}, Status: "administrator", CanRestrictMembers: true, CanDeleteMessages: true, CanInviteUsers: true}
	if userID == 990 {
		isMember := true
		member.Status = "restricted"
		member.IsMember = &isMember
		member.UntilDate = api.memberUntil.Load()
	}
	return member, nil
}

func (api *rotationPollAPI) GetUpdates(ctx context.Context, offset int64, timeout int) ([]tg.Update, error) {
	if api.active.Add(1) > 1 {
		api.overlap.Store(true)
	}
	defer api.active.Add(-1)
	updates, err := api.Client.GetUpdates(ctx, offset, timeout)
	call := rotationPollCall{ctx: ctx, offset: offset, err: err, release: make(chan struct{})}
	select {
	case api.calls <- call:
	case <-api.testCtx.Done():
		return nil, api.testCtx.Err()
	}
	// 暂停已解码的响应，模拟取消发生在网络读取完成之后、业务处理之前。
	select {
	case <-call.release:
		return updates, err
	case <-api.testCtx.Done():
		return nil, api.testCtx.Err()
	}
}

type rotationFixture struct {
	svc                *Service
	api                *rotationPollAPI
	path               string
	oldCalls, newCalls atomic.Int32
}

func newRotationFixture(t *testing.T) *rotationFixture {
	t.Helper()
	fixture := &rotationFixture{path: filepath.Join(t.TempDir(), "state.json")}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/bot" + rotationOldToken + "/getMe":
			fmt.Fprint(w, `{"ok":true,"result":{"id":6666666666,"is_bot":true,"username":"old_bot"}}`)
		case "/bot" + rotationNewToken + "/getMe":
			fmt.Fprint(w, `{"ok":true,"result":{"id":6666666666,"is_bot":true,"username":"new_bot"}}`)
		case "/bot" + rotationOldToken + "/getUpdates", "/bot" + rotationNewToken + "/getUpdates":
			var request struct {
				Offset int64 `json:"offset"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Errorf("解码假 Telegram 请求：%v", err)
				w.WriteHeader(http.StatusBadRequest)
				return
			}
			var updateID, userID int64
			if r.URL.Path == "/bot"+rotationOldToken+"/getUpdates" {
				fixture.oldCalls.Add(1)
				switch request.Offset {
				case 0:
					updateID, userID = 10, 701
				case 11:
					updateID, userID = 11, 702
				}
			} else {
				fixture.newCalls.Add(1)
				if request.Offset <= 12 {
					updateID, userID = 12, 703
				}
			}
			if updateID == 0 {
				fmt.Fprint(w, `{"ok":true,"result":[]}`)
				return
			}
			fmt.Fprintf(w, `{"ok":true,"result":[{"update_id":%d,"message":{"chat":{"id":-1,"type":"supergroup"},"from":{"id":%d}}}]}`, updateID, userID)
		default:
			t.Error("假 Telegram 收到未预期的接口调用")
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(server.Close)
	st, err := store.Open(fixture.path)
	if err != nil {
		t.Fatal(err)
	}
	if err := st.PutBotTokenState(&owner.TokenState{Token: rotationOldToken, BotID: 6666666666, BotUsername: "old_bot"}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	fixture.api = &rotationPollAPI{Client: tg.New(server.URL, rotationOldToken), testCtx: ctx, calls: make(chan rotationPollCall), memberIDs: make(chan int64, 16), memberGate: make(chan struct{})}
	fixture.svc, err = New(st, fixture.api, jev.Disabled{}, Options{
		Token: rotationOldToken, OwnerID: 123456, APIBase: server.URL, AppContext: ctx,
	})
	if err != nil {
		cancel()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cancel()
		fixture.svc.StopPolling()
		fixture.svc.StopExpire()
	})
	fixture.svc.StartPolling(ctx)
	return fixture
}

func (f *rotationFixture) nextPoll(t *testing.T, offset int64) rotationPollCall {
	t.Helper()
	select {
	case call := <-f.api.calls:
		if call.err != nil || call.offset != offset {
			t.Fatalf("轮询 offset=%d，期望 %d，错误=%v", call.offset, offset, call.err)
		}
		return call
	case <-f.api.testCtx.Done():
		t.Fatal("未收到预期的轮询请求")
		return rotationPollCall{}
	}
}

func (f *rotationFixture) stopPolling(t *testing.T, call rotationPollCall) {
	t.Helper()
	stopped := make(chan struct{})
	go func() {
		f.svc.StopPolling()
		close(stopped)
	}()
	select {
	case <-call.ctx.Done():
	case <-f.api.testCtx.Done():
		t.Fatal("停止轮询时没有取消进行中的请求")
	}
	close(call.release)
	select {
	case <-stopped:
	case <-f.api.testCtx.Done():
		t.Fatal("释放响应后轮询未退出")
	}
	if f.api.active.Load() != 0 || f.svc.IsPolling() {
		t.Fatal("停止后仍有轮询运行")
	}
}

func TestTokenRotationStopsAndRestartsPolling(t *testing.T) {
	f := newRotationFixture(t)
	oldDone := f.svc.pollDone
	close(f.nextPoll(t, 0).release)
	old := f.nextPoll(t, 11)
	if _, ok := f.svc.store.User(701); !ok {
		t.Fatal("切换前应正常处理旧令牌返回的更新")
	}
	if err := f.svc.ValidateBotToken(f.api.testCtx, rotationNewToken); err != nil {
		t.Fatal(err)
	}
	committed := make(chan error, 1)
	go func() { committed <- f.svc.CommitBotToken(f.api.testCtx) }()
	select {
	case <-old.ctx.Done():
		if me, err := f.api.GetMe(f.api.testCtx); err != nil || me.Username != "old_bot" {
			t.Fatalf("等待旧轮询退出期间不应更换客户端令牌：%v", err)
		}
		select {
		case <-committed:
			t.Fatal("旧响应未释放，提交不应完成")
		default:
		}
	case err := <-committed:
		close(old.release)
		f.nextPoll(t, 12)
		_, staleWritten := f.svc.store.User(702)
		t.Fatalf("提交未等待旧轮询退出，旧响应误写=%t，提交错误=%v", staleWritten, err)
	case <-f.api.testCtx.Done():
		t.Fatal("提交未取消旧轮询")
	}
	close(old.release)
	select {
	case err := <-committed:
		if err != nil {
			t.Fatal(err)
		}
	case <-f.api.testCtx.Done():
		t.Fatal("旧响应释放后提交未完成")
	}
	select {
	case <-oldDone:
	default:
		t.Fatal("提交完成时旧轮询尚未退出")
	}
	newCall := f.nextPoll(t, 11)
	if newCall.ctx == old.ctx {
		t.Fatal("新轮询复用了旧上下文")
	}
	close(newCall.release)
	next := f.nextPoll(t, 13)
	if next.ctx != newCall.ctx {
		t.Fatal("新令牌请求不属于同一个轮询任务")
	}
	f.stopPolling(t, next)
	if oldCount, newCount := f.oldCalls.Load(), f.newCalls.Load(); oldCount != 2 || newCount != 2 || f.api.overlap.Load() {
		t.Fatalf("轮询请求边界异常：旧=%d，新=%d，重叠=%t", oldCount, newCount, f.api.overlap.Load())
	}
	if _, ok := f.svc.store.User(702); ok {
		t.Fatal("已取消的旧轮询误写了用户数据")
	}
	if _, ok := f.svc.store.User(703); !ok {
		t.Fatal("新轮询没有写入用户数据")
	}
	if state := f.svc.store.BotTokenState(); state == nil || state.Token != rotationNewToken || state.BotUsername != "new_bot" {
		t.Fatal("切换成功后未保存新配置")
	}
}

func TestTokenRotationPersistenceFailureKeepsOldPolling(t *testing.T) {
	f := newRotationFixture(t)
	old := f.nextPoll(t, 0)
	if err := f.svc.ValidateBotToken(f.api.testCtx, rotationNewToken); err != nil {
		t.Fatal(err)
	}
	// 用目录占据写入目标，避免依赖各平台的只读标志和特权用户行为。
	if err := os.Mkdir(f.path+".tmp", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.CommitBotToken(f.api.testCtx); err == nil {
		t.Fatal("临时写入路径被占用时应提交失败")
	}
	if old.ctx.Err() != nil || !f.svc.IsPolling() {
		t.Fatal("提交失败不应取消旧轮询")
	}
	if err := os.Rename(f.path+".tmp", f.path+".blocked"); err != nil {
		t.Fatal(err)
	}
	close(old.release)
	next := f.nextPoll(t, 11)
	if next.ctx != old.ctx {
		t.Fatal("提交失败不应重启旧轮询")
	}
	f.stopPolling(t, next)
	if f.oldCalls.Load() != 2 || f.newCalls.Load() != 0 {
		t.Fatal("提交失败后仍应通过旧令牌轮询")
	}
	if token := f.svc.tokenManager.GetCurrentToken(); token != rotationOldToken {
		t.Error("内存里的当前令牌被替换")
	}
	if state := f.svc.store.BotTokenState(); state == nil || state.Token != rotationOldToken || state.BotUsername != "old_bot" {
		t.Error("内存存储没有保留旧配置")
	}
	// 旧轮询的用户写入会再次落盘；验证失败候选没有随正常写入泄漏到磁盘。
	reopened, err := store.Open(f.path)
	if err != nil {
		t.Fatal(err)
	}
	if state := reopened.BotTokenState(); state == nil || state.Token != rotationOldToken || state.BotUsername != "old_bot" {
		t.Error("重新打开存储后没有保留旧配置")
	}
}

func TestTokenRotationDoesNotHoldIdentityLockAcrossPermissionQuery(t *testing.T) {
	for _, name := range []string{"access", "expire"} {
		t.Run(name, func(t *testing.T) {
			f := newRotationFixture(t)
			oldPoll := f.nextPoll(t, 0)
			if err := f.svc.store.UpsertChat(model.Chat{ID: -100, Type: "supergroup", Title: "test"}); err != nil {
				t.Fatal(err)
			}
			until := time.Now().Add(10 * time.Hour).Unix()
			f.api.memberUntil.Store(until)
			if name == "expire" {
				if err := f.svc.store.PutVerify(model.Verification{
					ID: "rotation-expiry", ChatID: -100, UserID: 990, ExpiresAt: time.Now().Add(-time.Second),
					Status: "pending", FailAction: "kick", AppliedUntil: until,
				}); err != nil {
					t.Fatal(err)
				}
			}

			actionDone := make(chan struct{})
			go func() {
				_, _ = f.svc.Access(f.api.testCtx, 8000, -100, "view")
				close(actionDone)
			}()
			if name == "expire" {
				f.svc.Expire(f.api.testCtx)
				if v := mustVerify(t, f.svc.store, "rotation-expiry"); v.Status != "timeout" {
					t.Fatalf("到期会话没有被处理：%s", v.Status)
				}
			}
			for {
				select {
				case userID := <-f.api.memberIDs:
					if userID == 6666666666 {
						goto permissionBlocked
					}
				case <-actionDone:
					t.Fatal("权限查询在到达同步点前结束")
				case <-f.api.testCtx.Done():
					var seen []int64
					for {
						select {
						case userID := <-f.api.memberIDs:
							seen = append(seen, userID)
						default:
							t.Fatalf("权限查询未到达受控同步点，已观察请求用户=%v，验证记录=%+v", seen, mustVerify(t, f.svc.store, "rotation-expiry"))
						}
					}
				}
			}

		permissionBlocked:
			if err := f.svc.ValidateBotToken(f.api.testCtx, rotationNewToken); err != nil {
				t.Fatal(err)
			}
			committed := make(chan error, 1)
			go func() { committed <- f.svc.CommitBotToken(f.api.testCtx) }()
			select {
			case <-oldPoll.ctx.Done():
			case <-f.api.testCtx.Done():
				t.Fatal("轮询未在提交期间取消")
			}
			close(oldPoll.release)
			select {
			case err := <-committed:
				if err != nil {
					t.Fatal(err)
				}
			case <-f.api.testCtx.Done():
				t.Fatal("权限查询在途时令牌提交发生互锁")
			}
			close(f.api.memberGate)
			select {
			case <-actionDone:
			case <-f.api.testCtx.Done():
				t.Fatal("放行权限查询后操作未完成")
			}
			newPoll := f.nextPoll(t, 0)
			if newPoll.ctx == oldPoll.ctx {
				t.Fatal("令牌切换后没有启动唯一的新轮询")
			}
			f.stopPolling(t, newPoll)
		})
	}
}

func mustVerify(t *testing.T, st *store.Store, id string) model.Verification {
	t.Helper()
	v, ok := st.Verify(id)
	if !ok {
		t.Fatal("找不到预置验证记录")
	}
	return v
}
