package web

import (
	"encoding/json"
	"reflect"
	"strings"
	"sync"
	"testing"

	"qunguan/internal/model"
)

func (w *reWorld) welcome(chat int64) string {
	w.t.Helper()
	rec := w.do("GET", chatPath(chat), w.tok[reZ], nil)
	var view struct {
		Settings struct {
			WelcomeText string `json:"welcome_text"`
		} `json:"settings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		w.t.Fatal(err)
	}
	return view.Settings.WelcomeText
}

func errCode(t *testing.T, body []byte) string {
	t.Helper()
	var e struct {
		Code string `json:"code"`
	}
	_ = json.Unmarshal(body, &e)
	return e.Code
}

// A page that still holds the rules it read before the Telegram chat changed
// them cannot save; the latest rules (and every other field of that request)
// stay as they are. After re-reading, the same save works.
func TestRuleE2E_StaleWebSnapshotRejectedThenFreshSaveWorks(t *testing.T) {
	w := newReWorld(t)
	w.putRules(reX, reG1, seedRules())
	welcomeBefore := w.welcome(reG1)

	// The web page reads and keeps this as its baseline.
	snapshot := w.webRules(reX, reG1)

	// Meanwhile the admin edits r_one in the private chat.
	page := w.rulesPage(reX, reG1)
	detail := w.openDetail(reX, page, "旧甲")
	_ = w.click(reX, detail.MessageID, w.btn(detail, "编辑"))
	confirm := w.fillAdd(reX, w.panel(reX), "私聊改的", "关键词", "消息内容", "删除消息")
	if a := w.click(reX, confirm.MessageID, w.btn(confirm, "确认提交")); a != "" {
		t.Fatalf("private edit refused: %s", a)
	}
	latest := w.webRules(reX, reG1)
	if latest[0].Pattern != "私聊改的" {
		t.Fatalf("private edit not stored: %+v", latest)
	}

	// The old page now saves its edit of r_two plus an unrelated field.
	edited := append([]model.ModerationRule(nil), snapshot...)
	edited[1].Pattern = "网页改乙"
	rec := w.putSettingsRaw(reX, reG1, map[string]any{
		"moderation_rules": edited, "expected_moderation_rules": snapshot,
		"welcome_text": "网页同时改的欢迎语",
	})
	if rec.Code != 409 || errCode(t, rec.Body.Bytes()) != "rules_conflict" {
		t.Fatalf("stale save: %d %s", rec.Code, rec.Body.String())
	}
	if got := w.webRules(reX, reG1); !reflect.DeepEqual(got, latest) {
		t.Fatalf("a refused save changed the rules:\n got %+v\nwant %+v", got, latest)
	}
	if got := w.welcome(reG1); got != welcomeBefore {
		t.Fatalf("a refused save still wrote another field: %q", got)
	}

	// After re-reading, the same edit is accepted and keeps the private-chat change.
	fresh := w.webRules(reX, reG1)
	edited = append([]model.ModerationRule(nil), fresh...)
	edited[1].Pattern = "网页改乙"
	rec = w.putSettingsRaw(reX, reG1, map[string]any{
		"moderation_rules": edited, "expected_moderation_rules": fresh,
		"welcome_text": "网页同时改的欢迎语",
	})
	if rec.Code != 200 {
		t.Fatalf("fresh save: %d %s", rec.Code, rec.Body.String())
	}
	saved := decodeSettings(t, rec.Body.Bytes())
	got := w.webRules(reX, reG1)
	if !reflect.DeepEqual(got, saved.ModerationRules) || got[0].Pattern != "私聊改的" || got[1].Pattern != "网页改乙" {
		t.Fatalf("after the fresh save: %+v", got)
	}
	if w.welcome(reG1) != "网页同时改的欢迎语" {
		t.Fatalf("the other field was not saved with the fresh request")
	}

	// The response is the page's next baseline; the previous one is stale again.
	if rec := w.putSettingsRaw(reX, reG1, map[string]any{"moderation_rules": got[:1], "expected_moderation_rules": saved.ModerationRules}); rec.Code != 200 {
		t.Fatalf("save from the response baseline: %d %s", rec.Code, rec.Body.String())
	}
	if rec := w.putSettingsRaw(reX, reG1, map[string]any{"moderation_rules": got, "expected_moderation_rules": fresh}); rec.Code != 409 {
		t.Fatalf("an old baseline was accepted twice: %d", rec.Code)
	}
	if n := len(w.webRules(reX, reG1)); n != 1 {
		t.Fatalf("rules: %d", n)
	}
}

func TestRuleE2E_RulesWriteNeedsBaselineButOtherSettingsDoNot(t *testing.T) {
	w := newReWorld(t)
	list := []any{rule("keyword", "x", "message", "delete")}

	// No baseline, null baseline, and a malformed one are not valid preconditions.
	for name, body := range map[string]map[string]any{
		"missing": {"moderation_rules": list},
		"null":    {"moderation_rules": list, "expected_moderation_rules": nil},
	} {
		rec := w.putSettingsRaw(reX, reG1, body)
		if rec.Code != 428 || errCode(t, rec.Body.Bytes()) != "rules_baseline_required" {
			t.Errorf("%s baseline: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	if rec := w.putSettingsRaw(reX, reG1, map[string]any{"moderation_rules": list, "expected_moderation_rules": "bad"}); rec.Code != 400 {
		t.Errorf("malformed baseline: %d %s", rec.Code, rec.Body.String())
	}
	// A clearing write ([]) needs one too.
	if rec := w.putSettingsRaw(reX, reG1, map[string]any{"moderation_rules": []any{}}); rec.Code != 428 {
		t.Errorf("clear without baseline: %d", rec.Code)
	}
	w.noRules(reG1, "writes without a baseline")

	// An empty baseline [] is valid when there are no rules; a wrong one is not.
	if rec := w.putSettingsRaw(reX, reG1, map[string]any{"moderation_rules": list, "expected_moderation_rules": []any{rule("keyword", "y", "message", "kick")}}); rec.Code != 409 {
		t.Fatalf("wrong baseline for an empty group: %d", rec.Code)
	}
	if rec := w.putSettingsRaw(reX, reG1, map[string]any{"moderation_rules": list, "expected_moderation_rules": []any{}}); rec.Code != 200 {
		t.Fatalf("[] baseline: %d %s", rec.Code, rec.Body.String())
	}

	// Settings that do not touch rules need no baseline and leave the rules alone.
	rec := w.putSettingsRaw(reX, reG1, map[string]any{"welcome_text": "只改欢迎语", "ad_enabled": true})
	if rec.Code != 200 || w.welcome(reG1) != "只改欢迎语" || len(w.webRules(reX, reG1)) != 1 {
		t.Fatalf("unrelated save: %d %s", rec.Code, rec.Body.String())
	}
	if rec := w.putSettingsRaw(reX, reG1, map[string]any{"moderation_rules": nil, "welcome_text": "仍可保存"}); rec.Code != 200 {
		t.Fatalf("null rules with another field: %d %s", rec.Code, rec.Body.String())
	}

	// Order and any single field count: the baseline is an exact snapshot.
	w.putRules(reX, reG1, seedRules())
	cur := w.webRules(reX, reG1)
	swapped := []model.ModerationRule{cur[1], cur[0]}
	changed := append([]model.ModerationRule(nil), cur...)
	changed[0].Action = "kick"
	for name, base := range map[string][]model.ModerationRule{"reordered": swapped, "one field": changed, "fewer": cur[:1]} {
		rec := w.putSettingsRaw(reX, reG1, map[string]any{"moderation_rules": []model.ModerationRule{}, "expected_moderation_rules": base})
		if rec.Code != 409 {
			t.Errorf("%s baseline accepted: %d", name, rec.Code)
		}
	}
	if got := w.webRules(reX, reG1); !reflect.DeepEqual(got, cur) {
		t.Fatalf("rejected saves changed the rules: %+v", got)
	}
}

// Many pages saving from the same baseline at once, over several rounds: in each
// round exactly one wins and the rest get 409.
func TestRuleE2E_ConcurrentWebSavesFromSameBaselineOnlyOneWins(t *testing.T) {
	w := newReWorld(t)
	w.putRules(reX, reG1, seedRules())
	const n, rounds = 24, 6
	for round := 0; round < rounds; round++ {
		base := w.webRules(reX, reG1)
		codes := make([]int, n)
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i := 0; i < n; i++ {
			wg.Add(1)
			go func(i int) {
				defer wg.Done()
				mine := []map[string]any{rule("keyword", "并发"+strings.Repeat("x", round)+strings.Repeat("y", i), "message", "delete")}
				<-start
				rec := w.putSettingsRaw(reX, reG1, map[string]any{"moderation_rules": mine, "expected_moderation_rules": base})
				codes[i] = rec.Code
			}(i)
		}
		close(start)
		wg.Wait()
		ok, conflict := 0, 0
		for _, c := range codes {
			switch c {
			case 200:
				ok++
			case 409:
				conflict++
			}
		}
		if ok != 1 || conflict != n-1 {
			t.Fatalf("round %d codes %v: want exactly one 200 and %d 409", round, codes, n-1)
		}
		if got := w.webRules(reX, reG1); len(got) != 1 || !strings.HasPrefix(got[0].Pattern, "并发") {
			t.Fatalf("round %d final rules: %+v", round, got)
		}
	}
}

// Permission is checked before the baseline, so a stranger learns nothing about conflicts.
func TestRuleE2E_ForeignAdminGets403NotConflict(t *testing.T) {
	w := newReWorld(t)
	rec := w.putSettingsRaw(reY, reG1, map[string]any{"moderation_rules": []any{}, "expected_moderation_rules": []any{rule("keyword", "猜", "message", "kick")}})
	if rec.Code != 403 {
		t.Fatalf("foreign admin: %d %s", rec.Code, rec.Body.String())
	}
}
