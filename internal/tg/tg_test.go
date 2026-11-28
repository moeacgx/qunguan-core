package tg

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const syntheticToken = "123456789:synthetic-token-never-valid"

func TestGetMeTransportErrorDoesNotExposeTokenOrURL(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	base := "http://" + listener.Addr().String()
	if err := listener.Close(); err != nil {
		t.Fatal(err)
	}

	_, err = New(base, syntheticToken).GetMe(context.Background())
	if err == nil {
		t.Fatal("GetMe unexpectedly succeeded")
	}
	if strings.Contains(err.Error(), syntheticToken) || strings.Contains(err.Error(), base) {
		t.Fatalf("transport error disclosed request details: %v", err)
	}
	if !strings.Contains(err.Error(), "telegram getMe") {
		t.Fatalf("operation name missing from safe error: %v", err)
	}
}

func TestGetMeAPIErrorDoesNotExposeResponseBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprintf(w, `{"ok":false,"error_code":401,"description":"bad token %s"}`, syntheticToken)
	}))
	defer server.Close()

	_, err := New(server.URL, syntheticToken).GetMe(context.Background())
	if err == nil {
		t.Fatal("GetMe unexpectedly succeeded")
	}
	if strings.Contains(err.Error(), syntheticToken) || strings.Contains(err.Error(), "bad token") || strings.Contains(err.Error(), server.URL) {
		t.Fatalf("API error disclosed response or URL: %v", err)
	}
	if got := err.Error(); got != "telegram getMe bot_api (status 401)" {
		t.Fatalf("safe API error = %q", got)
	}
}

func TestSendPhotoAPIErrorDoesNotExposeResponseBody(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprintf(w, `{"ok":false,"error_code":401,"description":"bad token %s"}`, syntheticToken)
	}))
	defer server.Close()

	_, err := New(server.URL, syntheticToken).SendPhoto(context.Background(), 1, []byte("synthetic image"), "caption", nil)
	if err == nil {
		t.Fatal("SendPhoto unexpectedly succeeded")
	}
	if strings.Contains(err.Error(), syntheticToken) || strings.Contains(err.Error(), "bad token") || strings.Contains(err.Error(), server.URL) {
		t.Fatalf("sendPhoto error disclosed response or URL: %v", err)
	}
	if got := err.Error(); got != "telegram sendPhoto bot_api (status 401)" {
		t.Fatalf("safe sendPhoto error = %q", got)
	}
}

func TestGetMeMalformedBaseDoesNotExposeRequestURL(t *testing.T) {
	_, err := New("://invalid.example", syntheticToken).GetMe(context.Background())
	if err == nil {
		t.Fatal("GetMe unexpectedly succeeded")
	}
	if strings.Contains(err.Error(), syntheticToken) || strings.Contains(err.Error(), "invalid.example") {
		t.Fatalf("request construction error disclosed URL: %v", err)
	}
	if got := err.Error(); got != "telegram getMe request_build" {
		t.Fatalf("safe request error = %q", got)
	}
}
