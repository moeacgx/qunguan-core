package web

import (
	"encoding/json"
	"reflect"
	"testing"

	"qunguan/internal/model"
)

func (g *gwHarness) defaults(t *testing.T) model.GlobalDefaults {
	t.Helper()
	rec := g.do("GET", "/api/owner/global-defaults", g.ownerTok, nil)
	var d model.GlobalDefaults
	if err := json.Unmarshal(rec.Body.Bytes(), &d); err != nil {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	return d
}

func defaultsBody(rules any, expected any) map[string]any {
	b := map[string]any{"verify_type": "math", "verify_timeout_sec": 60, "verify_fail_action": "kick", "welcome_text": "欢迎"}
	if rules != nil {
		b["moderation_rules"] = rules
	}
	if expected != nil {
		b["expected_moderation_rules"] = expected
	}
	return b
}

// The owner's global defaults are a whole-list web write too: two owner pages
// must not silently overwrite each other.
func TestGWHTTP_GlobalDefaultsRulesNeedFreshBaseline(t *testing.T) {
	g := newGWHarness(t)
	one := []map[string]any{{"kind": "keyword", "pattern": "甲", "scope": "message", "mode": "direct", "action": "delete"}}
	two := []map[string]any{{"kind": "keyword", "pattern": "乙", "scope": "message", "mode": "direct", "action": "kick"}}

	// Both owner pages read the defaults while nothing is saved.
	tab1 := g.defaults(t).ModerationRules
	tab2 := g.defaults(t).ModerationRules
	if tab1 == nil || len(tab1) != 0 {
		t.Fatalf("empty defaults must read as []: %#v", tab1)
	}

	// Without a baseline a rules write is refused.
	rec := g.do("PUT", "/api/owner/global-defaults", g.ownerTok, defaultsBody(one, nil))
	if rec.Code != 428 || errCode(t, rec.Body.Bytes()) != "rules_baseline_required" {
		t.Fatalf("no baseline: %d %s", rec.Code, rec.Body.String())
	}
	if rec := g.do("PUT", "/api/owner/global-defaults", g.ownerTok, defaultsBody([]any{}, nil)); rec.Code != 428 {
		t.Fatalf("clearing without a baseline: %d", rec.Code)
	}

	// Page 1 saves with its baseline; page 2's older baseline is refused and nothing changes.
	if rec := g.do("PUT", "/api/owner/global-defaults", g.ownerTok, defaultsBody(one, tab1)); rec.Code != 200 {
		t.Fatalf("tab1 save: %d %s", rec.Code, rec.Body.String())
	}
	saved := g.defaults(t)
	body := defaultsBody(two, tab2)
	body["welcome_text"] = "第二页的欢迎语"
	rec = g.do("PUT", "/api/owner/global-defaults", g.ownerTok, body)
	if rec.Code != 409 || errCode(t, rec.Body.Bytes()) != "rules_conflict" {
		t.Fatalf("tab2 stale save: %d %s", rec.Code, rec.Body.String())
	}
	if now := g.defaults(t); !reflect.DeepEqual(now, saved) {
		t.Fatalf("a refused save changed the defaults:\n got %+v\nwant %+v", now, saved)
	}

	// Re-reading makes it work, and the other fields travel with it.
	body["expected_moderation_rules"] = saved.ModerationRules
	if rec := g.do("PUT", "/api/owner/global-defaults", g.ownerTok, body); rec.Code != 200 {
		t.Fatalf("tab2 after re-read: %d %s", rec.Code, rec.Body.String())
	}
	now := g.defaults(t)
	if len(now.ModerationRules) != 1 || now.ModerationRules[0].Pattern != "乙" || now.WelcomeText != "第二页的欢迎语" {
		t.Fatalf("after re-read save: %+v", now)
	}

	// Other defaults can be saved on their own: no rules field keeps the rules.
	alone := defaultsBody(nil, nil)
	alone["welcome_text"] = "只改欢迎语"
	if rec := g.do("PUT", "/api/owner/global-defaults", g.ownerTok, alone); rec.Code != 200 {
		t.Fatalf("save without rules: %d %s", rec.Code, rec.Body.String())
	}
	kept := g.defaults(t)
	if kept.WelcomeText != "只改欢迎语" || !reflect.DeepEqual(kept.ModerationRules, now.ModerationRules) {
		t.Fatalf("rules not kept: %+v", kept)
	}

	// Only the owner may write, and that is decided before the baseline.
	if rec := g.do("PUT", "/api/owner/global-defaults", g.adminTok, defaultsBody(one, nil)); rec.Code != 403 {
		t.Fatalf("admin: %d", rec.Code)
	}
}
