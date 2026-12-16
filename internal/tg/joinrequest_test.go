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

// The poller must ask Telegram for chat_join_request, otherwise the update never
// arrives; and declineChatJoinRequest must carry chat_id and user_id.
func TestJoinRequest_WireContract(t *testing.T) {
	seen := map[string]map[string]any{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		seen[strings.TrimPrefix(r.URL.Path, "/botT/")] = body
		_, _ = w.Write([]byte(`{"ok":true,"result":[{"update_id":1,"chat_join_request":{"chat":{"id":-100,"type":"supergroup"},"from":{"id":5,"first_name":"a"},"user_chat_id":5,"date":9,"bio":"hi"}}]}`))
	}))
	defer srv.Close()
	c := New(srv.URL, "T")
	ups, err := c.GetUpdates(context.Background(), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	allowed, _ := seen["getUpdates"]["allowed_updates"].([]any)
	found := false
	for _, a := range allowed {
		if a == "chat_join_request" {
			found = true
		}
	}
	if !found {
		t.Fatalf("allowed_updates lacks chat_join_request: %v", allowed)
	}
	r := ups[0].ChatJoinRequest
	if r == nil || r.Chat.ID != -100 || r.From.ID != 5 || r.UserChatID != 5 || r.Date != 9 || r.Bio != "hi" {
		t.Fatalf("decoded: %+v", r)
	}
	if err := c.DeclineChatJoinRequest(context.Background(), -100, 5); err != nil {
		t.Fatal(err)
	}
	b := seen["declineChatJoinRequest"]
	if b["chat_id"] != float64(-100) || b["user_id"] != float64(5) {
		t.Fatalf("decline payload: %v", b)
	}
}
