package main

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"qunguan/internal/tg"
)

type synchronizedBuffer struct {
	mu sync.Mutex
	bytes.Buffer
}

func (b *synchronizedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Buffer.Write(p)
}

func (b *synchronizedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.Buffer.String()
}
func TestStartupLogDoesNotExposeRequestDetails(t *testing.T) {
	if os.Getenv("QG_TEST_STARTUP_CHILD") == "1" {
		main()
		return
	}

	const token = "123456789:synthetic-token-never-valid"
	const marker = "synthetic-response-marker"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprintf(w, `{"ok":false,"error_code":401,"description":"%s %s"}`, marker, token)
	}))
	defer server.Close()

	cmd := exec.Command(os.Args[0], "-test.run=^TestStartupLogDoesNotExposeRequestDetails$")
	cmd.Env = []string{
		"QG_TEST_STARTUP_CHILD=1",
		"QG_BOT_TOKEN=" + token,
		"QG_BOT_API_BASE=" + server.URL,
		"QG_HTTP_ADDR=127.0.0.1:18110",
		"QG_DATA_FILE=" + t.TempDir() + "/state.json",
		"PATH=" + os.Getenv("PATH"),
		"SYSTEMROOT=" + os.Getenv("SYSTEMROOT"),
		"TEMP=" + os.Getenv("TEMP"),
		"TMP=" + os.Getenv("TMP"),
	}
	output, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatal("startup unexpectedly succeeded")
	}
	got := string(output)
	for _, secret := range []string{token, server.URL, marker} {
		if strings.Contains(got, secret) {
			t.Fatalf("startup log disclosed request details: %s", got)
		}
	}
	for _, safe := range []string{"startup failed", "phase=bot_api", "category=bot_api", "status=401"} {
		if !strings.Contains(got, safe) {
			t.Fatalf("startup log missing %q: %s", safe, got)
		}
	}
}

func TestPollLogDoesNotExposeRequestDetails(t *testing.T) {
	const token = "123456789:synthetic-token-never-valid"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprintf(w, `{"ok":false,"error_code":401,"description":"rejected %s"}`, token)
	}))
	defer server.Close()

	old := slog.Default()
	output := &synchronizedBuffer{}
	slog.SetDefault(slog.New(slog.NewTextHandler(output, nil)))
	defer slog.SetDefault(old)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		defer close(done)
		poll(ctx, tg.New(server.URL, token), nil)
	}()
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) && !strings.Contains(output.String(), "getUpdates failed") {
		time.Sleep(time.Millisecond * 5)
	}
	cancel()
	<-done

	got := output.String()
	for _, secret := range []string{token, server.URL, "rejected"} {
		if strings.Contains(got, secret) {
			t.Fatalf("poll log disclosed request details: %s", got)
		}
	}
	if !strings.Contains(got, "getUpdates failed") || !strings.Contains(got, "category=bot_api") || !strings.Contains(got, "status=401") {
		t.Fatalf("poll log missing safe operation metadata: %s", got)
	}
}
