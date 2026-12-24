package tg

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBanChatMemberRevokesMessages(t *testing.T) {
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/banChatMember") {
			t.Errorf("unexpected path %s", r.URL.Path)
		}
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	defer srv.Close()

	if err := New(srv.URL, "T").BanChatMember(context.Background(), -100, 5); err != nil {
		t.Fatal(err)
	}
	if body["chat_id"] != float64(-100) || body["user_id"] != float64(5) {
		t.Fatalf("ban payload: %v", body)
	}
	if body["revoke_messages"] != true {
		t.Fatalf("banChatMember must revoke messages: %v", body)
	}
}

func TestDeleteMessagesWireContract(t *testing.T) {
	var method string
	var body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method = strings.TrimPrefix(r.URL.Path, "/botT/")
		raw, _ := io.ReadAll(r.Body)
		_ = json.Unmarshal(raw, &body)
		_, _ = w.Write([]byte(`{"ok":true,"result":true}`))
	}))
	defer srv.Close()

	if err := New(srv.URL, "T").DeleteMessages(context.Background(), -100, []int{11, 12, 13}); err != nil {
		t.Fatal(err)
	}
	if method != "deleteMessages" {
		t.Fatalf("method = %q", method)
	}
	if body["chat_id"] != float64(-100) {
		t.Fatalf("chat_id = %v", body["chat_id"])
	}
	ids, ok := body["message_ids"].([]any)
	if !ok || len(ids) != 3 || ids[0] != float64(11) || ids[1] != float64(12) || ids[2] != float64(13) {
		t.Fatalf("message_ids = %v", body["message_ids"])
	}
}
