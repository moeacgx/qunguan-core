package web

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"reflect"
	"sync"
	"testing"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

// Real HTTP handler over the real Service and store; Telegram is the local fake.

func (w *reWorld) getView(user, chat int64) map[string]any {
	w.t.Helper()
	rec := w.do("GET", chatPath(chat), w.tok[user], nil)
	if rec.Code != 200 {
		w.t.Fatalf("GET chat: %d %s", rec.Code, rec.Body.String())
	}
	var v map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		w.t.Fatal(err)
	}
	return v
}

func (w *reWorld) putPolicy(user, chat int64, body map[string]any) *httptest.ResponseRecorder {
	return w.do("PUT", chatPath(chat)+"/settings", w.tok[user], body)
}

func (w *reWorld) botRights(chat int64, invite bool) {
	m := w.botMember()
	m.CanInviteUsers = invite
	w.setMember(chat, m)
}

func pen(action string, minutes int) map[string]any {
	return map[string]any{"action": action, "mute_minutes": minutes}
}

func settingsOf(t *testing.T, rec *httptest.ResponseRecorder) model.Settings {
	t.Helper()
	var s model.Settings
	if err := json.Unmarshal(rec.Body.Bytes(), &s); err != nil {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	return s
}

func TestPolicyHTTP_DefaultsReadAsEmptyAndCapabilityIsLive(t *testing.T) {
	w := newReWorld(t)
	v := w.getView(reX, reG1)
	st := v["settings"].(map[string]any)
	if p, ok := st["penalties"].(map[string]any); !ok || len(p) != 0 {
		t.Fatalf("a group with nothing set must read penalties={}: %#v", st["penalties"])
	}
	if jr, ok := st["join_request_screening"].(map[string]any); !ok || jr["enabled"] != false || jr["check_nickname"] != false || jr["check_bio"] != false {
		t.Fatalf("screening must read all false: %#v", st["join_request_screening"])
	}
	if v["bot_can_invite_users"] != false {
		t.Fatalf("bot without can_invite_users: %v", v["bot_can_invite_users"])
	}
	w.botRights(reG1, true)
	if w.getView(reX, reG1)["bot_can_invite_users"] != true {
		t.Fatal("capability is not read live")
	}
	// Reading never writes: the stored settings are still the defaults.
	if !reflect.DeepEqual(w.st.Settings(reG1).Penalties, map[string]model.Penalty{}) {
		t.Fatal("reading changed the stored penalties")
	}
}

func TestPolicyHTTP_PenaltiesMergePerKeyAndValidate(t *testing.T) {
	w := newReWorld(t)
	rec := w.putPolicy(reX, reG1, map[string]any{
		"penalties": map[string]any{"keyword": pen("mute", 30)}, "expected_penalties": map[string]any{"keyword": nil},
	})
	if rec.Code != 200 {
		t.Fatalf("first key: %d %s", rec.Code, rec.Body.String())
	}
	if got := settingsOf(t, rec).Penalties; !reflect.DeepEqual(got, map[string]model.Penalty{"keyword": {Action: "mute", MuteMinutes: 30}}) {
		t.Fatalf("PUT must return the saved Settings: %+v", got)
	}
	// A second key merges; the first stays untouched.
	rec = w.putPolicy(reX, reG1, map[string]any{
		"penalties": map[string]any{"ad": pen("ban", 0)}, "expected_penalties": map[string]any{"ad": nil},
	})
	if rec.Code != 200 {
		t.Fatalf("second key: %d %s", rec.Code, rec.Body.String())
	}
	want := map[string]model.Penalty{"keyword": {Action: "mute", MuteMinutes: 30}, "ad": {Action: "ban"}}
	if got := w.st.Settings(reG1).Penalties; !reflect.DeepEqual(got, want) {
		t.Fatalf("merge: %+v", got)
	}
	// Key present with the right old value changes it; null clears it.
	rec = w.putPolicy(reX, reG1, map[string]any{
		"penalties":          map[string]any{"keyword": pen("kick", 0), "ad": nil},
		"expected_penalties": map[string]any{"keyword": pen("mute", 30), "ad": pen("ban", 0)},
	})
	if rec.Code != 200 {
		t.Fatalf("change+clear: %d %s", rec.Code, rec.Body.String())
	}
	if got := w.st.Settings(reG1).Penalties; !reflect.DeepEqual(got, map[string]model.Penalty{"keyword": {Action: "kick"}}) {
		t.Fatalf("change+clear: %+v", got)
	}

	// Validation: every refusal is a 400 and writes nothing.
	before := w.st.Settings(reG1)
	bad := []map[string]any{
		{"message": pen("mute", 0)},     // mute needs minutes
		{"message": pen("mute", -5)},    //
		{"message": pen("mute", 40001)}, // over the limit
		{"message": pen("kick", 10)},    // only mute has a length
		{"message": pen("ban", 1)},
		{"message": pen("delete", 0)},                      // delete is a message rule, not a penalty
		{"message": pen("", 0)},                            //
		{"nonsense": pen("kick", 0)},                       // unknown kind
		{"message": pen("kick", 0), "bio": pen("mute", 0)}, // one bad key refuses the whole request
	}
	for i, p := range bad {
		exp := map[string]any{}
		for k := range p {
			exp[k] = nil
		}
		rec := w.putPolicy(reX, reG1, map[string]any{"penalties": p, "expected_penalties": exp, "welcome_text": "不应写入"})
		if rec.Code != 400 {
			t.Fatalf("case %d %v: %d %s", i, p, rec.Code, rec.Body.String())
		}
	}
	if after := w.st.Settings(reG1); !reflect.DeepEqual(after.Penalties, before.Penalties) || after.WelcomeText != before.WelcomeText {
		t.Fatal("a refused request changed settings")
	}
	// The boundaries themselves are valid.
	for _, n := range []int{1, 40000} {
		rec := w.putPolicy(reX, reG1, map[string]any{"penalties": map[string]any{"message": pen("mute", n)}, "expected_penalties": map[string]any{"message": w.expectOf(reG1, "message")}})
		if rec.Code != 200 {
			t.Fatalf("mute %d: %d %s", n, rec.Code, rec.Body.String())
		}
	}
}

// expectOf is what a page that has just read the group holds for one key.
func (w *reWorld) expectOf(chat int64, kind string) any {
	if p, ok := w.st.Settings(chat).Penalties[kind]; ok {
		return pen(p.Action, p.MuteMinutes)
	}
	return nil
}

func TestPolicyHTTP_BaselineIsRequiredAndCheckedInsideTheLock(t *testing.T) {
	w := newReWorld(t)
	// No baseline -> 428 with a code, nothing written.
	rec := w.putPolicy(reX, reG1, map[string]any{"penalties": map[string]any{"keyword": pen("kick", 0)}})
	if rec.Code != 428 || errCode(t, rec.Body.Bytes()) != "penalties_baseline_required" {
		t.Fatalf("no baseline: %d %s", rec.Code, rec.Body.String())
	}
	// A baseline that lacks one of the changed keys is also 428.
	rec = w.putPolicy(reX, reG1, map[string]any{
		"penalties": map[string]any{"keyword": pen("kick", 0), "ad": pen("kick", 0)}, "expected_penalties": map[string]any{"keyword": nil},
	})
	if rec.Code != 428 {
		t.Fatalf("partial baseline: %d", rec.Code)
	}
	if len(w.st.Settings(reG1).Penalties) != 0 {
		t.Fatal("a refused write changed penalties")
	}

	// Two pages read the key as missing; the first saves, the second is a 409 and writes nothing.
	one := map[string]any{"penalties": map[string]any{"bio": pen("kick", 0)}, "expected_penalties": map[string]any{"bio": nil}}
	two := map[string]any{"penalties": map[string]any{"bio": pen("ban", 0)}, "expected_penalties": map[string]any{"bio": nil}, "welcome_text": "第二页"}
	if rec := w.putPolicy(reX, reG1, one); rec.Code != 200 {
		t.Fatalf("page 1: %d %s", rec.Code, rec.Body.String())
	}
	rec = w.putPolicy(reX, reG1, two)
	if rec.Code != 409 || errCode(t, rec.Body.Bytes()) != "penalties_conflict" {
		t.Fatalf("page 2: %d %s", rec.Code, rec.Body.String())
	}
	got := w.st.Settings(reG1)
	if got.Penalties["bio"].Action != "kick" || got.WelcomeText == "第二页" {
		t.Fatalf("a conflicting request wrote something: %+v", got)
	}
	// The same save works once the page re-reads.
	two["expected_penalties"] = map[string]any{"bio": pen("kick", 0)}
	if rec := w.putPolicy(reX, reG1, two); rec.Code != 200 {
		t.Fatalf("after re-read: %d %s", rec.Code, rec.Body.String())
	}
	if w.st.Settings(reG1).Penalties["bio"].Action != "ban" {
		t.Fatal("re-read save not applied")
	}
}

func TestPolicyHTTP_DifferentKeysWriteInParallelSameKeyRaces(t *testing.T) {
	w := newReWorld(t)
	kinds := []string{"verify_failure", "keyword", "ad", "nickname", "bio", "message"}
	var wg sync.WaitGroup
	codes := make([]int, len(kinds))
	for i, k := range kinds {
		wg.Add(1)
		go func() {
			defer wg.Done()
			rec := w.putPolicy(reX, reG1, map[string]any{
				"penalties": map[string]any{k: pen("mute", 10+i)}, "expected_penalties": map[string]any{k: nil},
			})
			codes[i] = rec.Code
		}()
	}
	wg.Wait()
	got := w.st.Settings(reG1).Penalties
	for i, k := range kinds {
		if codes[i] != 200 || got[k] != (model.Penalty{Action: "mute", MuteMinutes: 10 + i}) {
			t.Fatalf("key %s: code %d, stored %+v (a parallel write of another key was lost)", k, codes[i], got[k])
		}
	}

	// Many writers of the same key from the same baseline: exactly one wins.
	var wins, conflicts int
	var mu sync.Mutex
	var wg2 sync.WaitGroup
	base := pen("mute", 10)
	for i := 0; i < 8; i++ {
		wg2.Add(1)
		go func() {
			defer wg2.Done()
			rec := w.putPolicy(reX, reG1, map[string]any{
				"penalties": map[string]any{"verify_failure": pen("mute", 100+i)}, "expected_penalties": map[string]any{"verify_failure": base},
			})
			mu.Lock()
			defer mu.Unlock()
			switch rec.Code {
			case 200:
				wins++
			case 409:
				conflicts++
			default:
				t.Errorf("unexpected %d", rec.Code)
			}
		}()
	}
	wg2.Wait()
	if wins != 1 || conflicts != 7 {
		t.Fatalf("same baseline: wins=%d conflicts=%d", wins, conflicts)
	}
}

func TestPolicyHTTP_PermissionIsCheckedBeforeBaselineAndGroupsAreIsolated(t *testing.T) {
	w := newReWorld(t)
	// Y manages only G2: on G1 the answer is 403 even though the baseline is missing.
	rec := w.putPolicy(reY, reG1, map[string]any{"penalties": map[string]any{"ad": pen("kick", 0)}})
	if rec.Code != 403 {
		t.Fatalf("foreign admin: %d %s", rec.Code, rec.Body.String())
	}
	rec = w.do("PUT", chatPath(reG1)+"/settings", "", map[string]any{"penalties": map[string]any{"ad": pen("kick", 0)}})
	if rec.Code != 401 && rec.Code != 403 {
		t.Fatalf("no session: %d", rec.Code)
	}
	// Z manages both; a write to G1 leaves G2 alone.
	if rec := w.putPolicy(reZ, reG1, map[string]any{"penalties": map[string]any{"ad": pen("ban", 0)}, "expected_penalties": map[string]any{"ad": nil}}); rec.Code != 200 {
		t.Fatalf("admin of both: %d %s", rec.Code, rec.Body.String())
	}
	if len(w.st.Settings(reG2).Penalties) != 0 {
		t.Fatal("group 2 changed by a group 1 write")
	}
	if len(w.st.Settings(reG1).Penalties) != 1 {
		t.Fatal("group 1 not written")
	}
}

func TestPolicyHTTP_ChannelHasNoPenaltiesOrScreening(t *testing.T) {
	w := newReWorld(t)
	const ch = int64(-1006009)
	bot := w.botMember()
	bot.CanInviteUsers = true
	w.setMember(ch, bot)
	w.setMember(ch, adminMember(reX))
	w.svc.HandleUpdate(context.Background(), tg.Update{MyChatMember: &tg.ChatMemberUpdated{
		Chat: tg.Chat{ID: ch, Type: "channel", Title: "频道"}, From: tg.User{ID: reX},
		OldChatMember: tg.ChatMember{Status: "left", User: bot.User}, NewChatMember: bot,
	}})
	if rec := w.putPolicy(reX, ch, map[string]any{"penalties": map[string]any{"ad": pen("ban", 0)}, "expected_penalties": map[string]any{"ad": nil}}); rec.Code != 403 {
		t.Fatalf("channel penalties: %d %s", rec.Code, rec.Body.String())
	}
	if rec := w.putPolicy(reX, ch, map[string]any{"join_request_screening": map[string]any{"enabled": true, "check_bio": true}, "expected_join_request_screening": map[string]any{"enabled": false, "check_nickname": false, "check_bio": false}}); rec.Code != 403 {
		t.Fatalf("channel screening: %d %s", rec.Code, rec.Body.String())
	}
}

func TestPolicyHTTP_JoinRequestScreeningMergeAndGuards(t *testing.T) {
	w := newReWorld(t)
	off := map[string]any{"enabled": false, "check_nickname": false, "check_bio": false}

	// Enabling needs the live invite right; the page's own claim does not count.
	enable := map[string]any{"join_request_screening": map[string]any{"enabled": true, "check_nickname": true}, "expected_join_request_screening": off}
	rec := w.putPolicy(reX, reG1, enable)
	if rec.Code != 409 || errCode(t, rec.Body.Bytes()) != "bot_missing_invite_users" {
		t.Fatalf("bot without can_invite_users: %d %s", rec.Code, rec.Body.String())
	}
	if w.st.Settings(reG1).JoinRequestScreening.Enabled {
		t.Fatal("enabled without the permission")
	}
	// Missing baseline -> 428 (before the permission is even looked at is not required, but it must not write).
	w.botRights(reG1, true)
	rec = w.putPolicy(reX, reG1, map[string]any{"join_request_screening": map[string]any{"enabled": true, "check_nickname": true}})
	if rec.Code != 428 || errCode(t, rec.Body.Bytes()) != "join_request_baseline_required" {
		t.Fatalf("no baseline: %d %s", rec.Code, rec.Body.String())
	}
	// Enabling with nothing to check is refused; the final value is validated.
	rec = w.putPolicy(reX, reG1, map[string]any{"join_request_screening": map[string]any{"enabled": true}, "expected_join_request_screening": off})
	if rec.Code != 400 {
		t.Fatalf("enabled with no check: %d %s", rec.Code, rec.Body.String())
	}
	// Now it works.
	rec = w.putPolicy(reX, reG1, enable)
	if rec.Code != 200 {
		t.Fatalf("enable: %d %s", rec.Code, rec.Body.String())
	}
	if got := settingsOf(t, rec).JoinRequestScreening; got != (model.JoinRequestScreening{Enabled: true, CheckNickname: true}) {
		t.Fatalf("saved: %+v", got)
	}
	// A stale page (still holding the all-false baseline) is a 409 and writes nothing.
	rec = w.putPolicy(reX, reG1, map[string]any{"join_request_screening": map[string]any{"check_bio": true}, "expected_join_request_screening": off, "welcome_text": "不应写入"})
	if rec.Code != 409 || errCode(t, rec.Body.Bytes()) != "join_request_conflict" {
		t.Fatalf("stale: %d %s", rec.Code, rec.Body.String())
	}
	if w.st.Settings(reG1).WelcomeText == "不应写入" {
		t.Fatal("conflict still wrote other fields")
	}
	cur := map[string]any{"enabled": true, "check_nickname": true, "check_bio": false}
	// Only the submitted field changes.
	if rec := w.putPolicy(reX, reG1, map[string]any{"join_request_screening": map[string]any{"check_bio": true}, "expected_join_request_screening": cur}); rec.Code != 200 {
		t.Fatalf("check_bio: %d %s", rec.Code, rec.Body.String())
	}
	if got := w.st.Settings(reG1).JoinRequestScreening; got != (model.JoinRequestScreening{Enabled: true, CheckNickname: true, CheckBio: true}) {
		t.Fatalf("merge: %+v", got)
	}
	// Dropping the last check while enabled is refused (final value is invalid).
	both := map[string]any{"enabled": true, "check_nickname": true, "check_bio": true}
	rec = w.putPolicy(reX, reG1, map[string]any{"join_request_screening": map[string]any{"check_nickname": false, "check_bio": false}, "expected_join_request_screening": both})
	if rec.Code != 400 {
		t.Fatalf("no checks left: %d %s", rec.Code, rec.Body.String())
	}
	// Turning it off must work even after the bot lost the invite right.
	w.botRights(reG1, false)
	rec = w.putPolicy(reX, reG1, map[string]any{"join_request_screening": map[string]any{"enabled": false}, "expected_join_request_screening": both})
	if rec.Code != 200 || w.st.Settings(reG1).JoinRequestScreening.Enabled {
		t.Fatalf("disable a stale config: %d %s", rec.Code, rec.Body.String())
	}
	// Group 2 never moved.
	if w.st.Settings(reG2).JoinRequestScreening != (model.JoinRequestScreening{}) {
		t.Fatal("group 2 screening changed")
	}
}

func TestPolicyHTTP_BasicGroupCannotScreenJoinRequests(t *testing.T) {
	w := newReWorld(t)
	const basic = int64(-1006011)
	bot := w.botMember()
	bot.CanInviteUsers = true
	w.setMember(basic, bot)
	w.setMember(basic, adminMember(reX))
	w.svc.HandleUpdate(context.Background(), tg.Update{MyChatMember: &tg.ChatMemberUpdated{
		Chat: tg.Chat{ID: basic, Type: "group", Title: "普通群"}, From: tg.User{ID: reX},
		OldChatMember: tg.ChatMember{Status: "left", User: bot.User}, NewChatMember: bot,
	}})
	off := map[string]any{"enabled": false, "check_nickname": false, "check_bio": false}
	rec := w.putPolicy(reX, basic, map[string]any{"join_request_screening": map[string]any{"enabled": true, "check_bio": true}, "expected_join_request_screening": off})
	if rec.Code != 400 {
		t.Fatalf("basic group: %d %s", rec.Code, rec.Body.String())
	}
	// Penalties are fine in a basic group.
	if rec := w.putPolicy(reX, basic, map[string]any{"penalties": map[string]any{"ad": pen("ban", 0)}, "expected_penalties": map[string]any{"ad": nil}}); rec.Code != 200 {
		t.Fatalf("basic group penalties: %d %s", rec.Code, rec.Body.String())
	}
}

func TestPolicyHTTP_PolicyWritesDoNotDisturbOtherSettingsAndRules(t *testing.T) {
	w := newReWorld(t)
	w.putRules(reX, reG1, seedRules())
	rules := w.st.Settings(reG1).ModerationRules
	rec := w.putPolicy(reX, reG1, map[string]any{"penalties": map[string]any{"ad": pen("kick", 0)}, "expected_penalties": map[string]any{"ad": nil}})
	if rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if !reflect.DeepEqual(w.st.Settings(reG1).ModerationRules, rules) {
		t.Fatal("a penalty write touched the rules")
	}
	// A rules write does not touch penalties either.
	if rec := w.putSettings(reX, reG1, map[string]any{"moderation_rules": []any{}}); rec.Code != 200 {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if w.st.Settings(reG1).Penalties["ad"].Action != "kick" {
		t.Fatal("a rules write dropped penalties")
	}
}
