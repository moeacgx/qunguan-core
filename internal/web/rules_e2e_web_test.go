package web

import (
	"encoding/json"
	"strings"
	"testing"

	"qunguan/internal/model"
)

func decodeSettings(t *testing.T, body []byte) model.Settings {
	t.Helper()
	var st model.Settings
	if err := json.Unmarshal(body, &st); err != nil {
		t.Fatalf("decode %s: %v", body, err)
	}
	return st
}

// PUT settings accepts, validates and returns moderation_rules; Telegram sees them.
func TestRuleE2E_WebPutRulesVisibleInPrivateAndReadBack(t *testing.T) {
	w := newReWorld(t)
	body := map[string]any{"keyword_enabled": true, "moderation_rules": []any{
		map[string]any{"id": "rule_1700000000000", "kind": "keyword", "pattern": "加群领奖", "scope": "message", "mode": "direct", "action": "delete"},
		map[string]any{"kind": "domain", "pattern": "bad.example", "scope": "bio", "mode": "review"},
	}}
	rec := w.putSettings(reX, reG1, body)
	if rec.Code != 200 {
		t.Fatalf("put: %d %s", rec.Code, rec.Body.String())
	}
	echoed := decodeSettings(t, rec.Body.Bytes())
	if len(echoed.ModerationRules) != 2 || echoed.ModerationRules[0].ID != "rule_1700000000000" || echoed.ModerationRules[1].ID == "" {
		t.Fatalf("PUT response must return the stored rules with IDs: %+v", echoed.ModerationRules)
	}
	read := w.webRules(reX, reG1)
	if len(read) != 2 || read[0] != echoed.ModerationRules[0] || read[1] != echoed.ModerationRules[1] {
		t.Fatalf("GET %+v differs from PUT response %+v", read, echoed.ModerationRules)
	}
	if n := len(w.webRules(reY, reG2)); n != 0 {
		t.Fatalf("group B got rules from a write to A: %d", n)
	}

	// The private chat shows what the Web page wrote, and can open one by ID.
	page := w.rulesPage(reX, reG1)
	if !strings.Contains(page.Text, "加群领奖") || !strings.Contains(page.Text, "bad.example") {
		t.Fatalf("private page does not show web rules: %s", page.Text)
	}
	detail := w.openDetail(reX, page, "加群领奖")
	if !strings.Contains(detail.Text, "加群领奖") || !strings.Contains(detail.Text, "删除消息") {
		t.Fatalf("detail: %s", detail.Text)
	}
	// A review rule is shown, can be deleted, but is not edited in the chat.
	page = w.rulesPage(reX, reG1)
	review := w.openDetail(reX, page, "bad.example")
	if _, ok := dataOf(review.Markup, "编辑"); ok {
		t.Fatalf("review rule must not offer an edit button here: %+v", review.Markup)
	}
	if _, ok := dataOf(review.Markup, "删除"); !ok {
		t.Fatalf("review rule must still be deletable: %+v", review.Markup)
	}

	// Omitted or null keeps the rules; other fields still save.
	if rec := w.putSettings(reX, reG1, map[string]any{"ad_enabled": true}); rec.Code != 200 {
		t.Fatalf("put without rules: %d %s", rec.Code, rec.Body.String())
	}
	if rec := w.putSettings(reX, reG1, map[string]any{"moderation_rules": nil}); rec.Code != 200 {
		t.Fatalf("put null rules: %d %s", rec.Code, rec.Body.String())
	}
	if n := len(w.webRules(reX, reG1)); n != 2 {
		t.Fatalf("omitted/null moderation_rules changed the rules: %d", n)
	}

	// Invalid input is refused with 400 and nothing changes.
	bad := []map[string]any{
		{"kind": "regex", "pattern": "x", "scope": "message", "mode": "direct", "action": "delete"},
		{"kind": "keyword", "pattern": "   ", "scope": "message", "mode": "direct", "action": "delete"},
		{"kind": "keyword", "pattern": "x", "scope": "message", "mode": "direct", "action": ""},
		{"kind": "keyword", "pattern": "x", "scope": "message", "mode": "review", "action": "kick"},
		{"id": "a:b", "kind": "keyword", "pattern": "x", "scope": "message", "mode": "direct", "action": "delete"},
		{"id": strings.Repeat("a", 33), "kind": "keyword", "pattern": "x", "scope": "message", "mode": "direct", "action": "delete"},
		{"id": "same", "kind": "keyword", "pattern": "x", "scope": "message", "mode": "direct", "action": "delete"},
	}
	for i, r := range bad {
		list := []any{r}
		if i == len(bad)-1 {
			list = append(list, r)
		}
		if rec := w.putSettings(reX, reG1, map[string]any{"moderation_rules": list}); rec.Code != 400 {
			t.Errorf("invalid rule %d accepted: %d %s", i, rec.Code, rec.Body.String())
		}
	}
	if n := len(w.webRules(reX, reG1)); n != 2 {
		t.Fatalf("a refused save changed the rules: %d", n)
	}

	// Only a manager of that group may write; another group's admin gets 403.
	if rec := w.putSettings(reY, reG1, map[string]any{"moderation_rules": []any{rule("keyword", "偷改", "message", "kick")}}); rec.Code != 403 {
		t.Fatalf("foreign admin write: %d %s", rec.Code, rec.Body.String())
	}
	if n := len(w.webRules(reX, reG1)); n != 2 {
		t.Fatalf("foreign admin changed rules: %d", n)
	}

	// An empty list clears.
	if rec := w.putSettings(reX, reG1, map[string]any{"moderation_rules": []any{}}); rec.Code != 200 {
		t.Fatalf("clear: %d %s", rec.Code, rec.Body.String())
	}
	if n := len(w.webRules(reX, reG1)); n != 0 {
		t.Fatalf("empty list did not clear: %d", n)
	}
}
