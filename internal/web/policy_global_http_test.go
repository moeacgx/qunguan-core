package web

import (
	"reflect"
	"testing"

	"qunguan/internal/model"
)

func TestPolicyHTTP_GlobalTemplateReadMergeAndBaselines(t *testing.T) {
	g := newGWHarness(t)
	put := func(tok string, extra map[string]any) int {
		b := defaultsBody(nil, nil)
		for k, v := range extra {
			b[k] = v
		}
		rec := g.do("PUT", "/api/owner/global-defaults", tok, b)
		return rec.Code
	}

	// Nothing saved: penalties read as {} and screening as all false.
	d := g.defaults(t)
	if d.Penalties == nil || len(d.Penalties) != 0 || d.JoinRequestScreening != (model.JoinRequestScreening{}) {
		t.Fatalf("empty template: %+v", d)
	}

	// No baseline -> 428 with a code.
	rec := g.do("PUT", "/api/owner/global-defaults", g.ownerTok, mergeMaps(defaultsBody(nil, nil), map[string]any{"penalties": map[string]any{"ad": pen("kick", 0)}}))
	if rec.Code != 428 || errCode(t, rec.Body.Bytes()) != "penalties_baseline_required" {
		t.Fatalf("no baseline: %d %s", rec.Code, rec.Body.String())
	}
	// Two keys, one request; each carries its own baseline.
	if c := put(g.ownerTok, map[string]any{
		"penalties": map[string]any{"ad": pen("kick", 0), "message": pen("mute", 15)}, "expected_penalties": map[string]any{"ad": nil, "message": nil},
		"join_request_screening":          map[string]any{"enabled": true, "check_bio": true},
		"expected_join_request_screening": map[string]any{"enabled": false, "check_nickname": false, "check_bio": false},
	}); c != 200 {
		t.Fatalf("save: %d", c)
	}
	d = g.defaults(t)
	if !reflect.DeepEqual(d.Penalties, map[string]model.Penalty{"ad": {Action: "kick"}, "message": {Action: "mute", MuteMinutes: 15}}) ||
		d.JoinRequestScreening != (model.JoinRequestScreening{Enabled: true, CheckBio: true}) {
		t.Fatalf("saved template: %+v", d)
	}
	// A page holding the old (missing) baseline for ad is a 409 and writes nothing, not even its other fields.
	rec = g.do("PUT", "/api/owner/global-defaults", g.ownerTok, mergeMaps(defaultsBody(nil, nil), map[string]any{
		"welcome_text": "不应写入", "penalties": map[string]any{"ad": pen("ban", 0)}, "expected_penalties": map[string]any{"ad": nil},
	}))
	if rec.Code != 409 || errCode(t, rec.Body.Bytes()) != "penalties_conflict" {
		t.Fatalf("stale: %d %s", rec.Code, rec.Body.String())
	}
	if now := g.defaults(t); !reflect.DeepEqual(now, d) {
		t.Fatalf("conflict changed the template:\n%+v\n%+v", now, d)
	}
	// An unrelated save keeps penalties and screening; null clears a single key.
	if c := put(g.ownerTok, map[string]any{"welcome_text": "只改欢迎语"}); c != 200 {
		t.Fatalf("unrelated save: %d", c)
	}
	d = g.defaults(t)
	if len(d.Penalties) != 2 || !d.JoinRequestScreening.Enabled || d.WelcomeText != "只改欢迎语" {
		t.Fatalf("unrelated save dropped policy: %+v", d)
	}
	if c := put(g.ownerTok, map[string]any{"penalties": map[string]any{"ad": nil}, "expected_penalties": map[string]any{"ad": pen("kick", 0)}}); c != 200 {
		t.Fatalf("clear: %d", c)
	}
	if got := g.defaults(t).Penalties; !reflect.DeepEqual(got, map[string]model.Penalty{"message": {Action: "mute", MuteMinutes: 15}}) {
		t.Fatalf("clear: %+v", got)
	}
	// Invalid values and non-owners are refused.
	if c := put(g.ownerTok, map[string]any{"penalties": map[string]any{"ad": pen("mute", 0)}, "expected_penalties": map[string]any{"ad": nil}}); c != 400 {
		t.Fatalf("mute without minutes: %d", c)
	}
	if c := put(g.adminTok, map[string]any{"penalties": map[string]any{"ad": pen("kick", 0)}, "expected_penalties": map[string]any{"ad": nil}}); c != 403 {
		t.Fatalf("admin: %d", c)
	}
}

func mergeMaps(a, b map[string]any) map[string]any {
	for k, v := range b {
		a[k] = v
	}
	return a
}
