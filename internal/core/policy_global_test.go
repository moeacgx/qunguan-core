package core

import (
	"reflect"
	"testing"

	"qunguan/internal/model"
)

func gdBase() model.GlobalDefaults {
	return model.GlobalDefaults{VerifyType: "math", VerifyTimeoutSec: 60, VerifyFailAction: "kick", WelcomeText: "欢迎"}
}

func nilPen() map[string]*model.Penalty { return map[string]*model.Penalty{} }

func TestPolicyGlobal_TemplateCopiedOnceNeverBackfilled(t *testing.T) {
	w := newPWWorld(t)
	// G1 and G2 already exist and have their own settings. Give G1 an explicit penalty.
	w.settings(pwG1, func(s *model.Settings) { s.Penalties["ad"] = model.Penalty{Action: "kick"} })
	oldG1, oldG2 := w.st.Settings(pwG1), w.st.Settings(pwG2)

	if got := w.svc.GetGlobalDefaults(); got.Penalties == nil || len(got.Penalties) != 0 || got.JoinRequestScreening != (model.JoinRequestScreening{}) {
		t.Fatalf("nothing saved must read penalties={} and screening off: %+v", got)
	}

	one := model.Penalty{Action: "mute", MuteMinutes: 45}
	err := w.svc.PutGlobalDefaultsChecked(gdBase(), nil, PolicyPatch{
		Penalties:            map[string]*model.Penalty{"keyword": &one, "bio": {Action: "ban"}},
		ExpectedPenalties:    map[string]*model.Penalty{"keyword": nil, "bio": nil},
		JoinRequestScreening: &JoinRequestScreeningPatch{Enabled: ptr(true), CheckNickname: ptr(true)},
		// a template is not tied to a group, so no bot right is needed here
		ExpectedJoinRequestScreening: &model.JoinRequestScreening{},
	})
	if err != nil {
		t.Fatal(err)
	}
	// Existing groups are untouched by the template.
	if !reflect.DeepEqual(w.st.Settings(pwG1).Penalties, oldG1.Penalties) || !reflect.DeepEqual(w.st.Settings(pwG2).Penalties, oldG2.Penalties) {
		t.Fatal("template was back-filled into existing groups")
	}
	if w.st.Settings(pwG2).JoinRequestScreening.Enabled {
		t.Fatal("template screening was back-filled into an existing group")
	}

	// A group seen for the first time receives a copy.
	const g3 = int64(-1007003)
	if err := w.st.UpsertChat(model.Chat{ID: g3, Type: "supergroup", Title: "新群"}); err != nil {
		t.Fatal(err)
	}
	got := w.st.Settings(g3)
	if got.Penalties["keyword"] != one || got.Penalties["bio"].Action != "ban" || len(got.Penalties) != 2 {
		t.Fatalf("new group did not get the template penalties: %+v", got.Penalties)
	}
	if got.JoinRequestScreening != (model.JoinRequestScreening{Enabled: true, CheckNickname: true}) {
		t.Fatalf("new supergroup did not get the template screening: %+v", got.JoinRequestScreening)
	}
	// The copy is independent: changing the template later does not move it ...
	two := model.Penalty{Action: "kick"}
	if err := w.svc.PutGlobalDefaultsChecked(gdBase(), nil, PolicyPatch{
		Penalties: map[string]*model.Penalty{"keyword": &two}, ExpectedPenalties: map[string]*model.Penalty{"keyword": &one},
	}); err != nil {
		t.Fatal(err)
	}
	if w.st.Settings(g3).Penalties["keyword"] != one {
		t.Fatal("a later template change moved an existing group")
	}
	// ... and re-entering (bot removed and added again) does not overwrite it either.
	w.settings(g3, func(s *model.Settings) { s.Penalties["keyword"] = model.Penalty{Action: "ban"} })
	if err := w.st.UpsertChat(model.Chat{ID: g3, Type: "supergroup", Title: "新群", Removed: true}); err != nil {
		t.Fatal(err)
	}
	if err := w.st.UpsertChat(model.Chat{ID: g3, Type: "supergroup", Title: "新群"}); err != nil {
		t.Fatal(err)
	}
	if w.st.Settings(g3).Penalties["keyword"].Action != "ban" {
		t.Fatal("re-entry overwrote the group's own penalty")
	}
	// Channels and basic groups: no penalties from the template for channels, no screening for basic groups.
	const ch, basic = int64(-1007004), int64(-1007005)
	_ = w.st.UpsertChat(model.Chat{ID: ch, Type: "channel", Title: "频"})
	_ = w.st.UpsertChat(model.Chat{ID: basic, Type: "group", Title: "普"})
	if len(w.st.Settings(ch).Penalties) != 0 || w.st.Settings(ch).JoinRequestScreening.Enabled {
		t.Fatal("channel received group-only defaults")
	}
	if w.st.Settings(basic).JoinRequestScreening.Enabled {
		t.Fatal("basic group got join request screening")
	}
}

func ptr[T any](v T) *T { return &v }

func TestPolicyGlobal_TemplateBaselinesAndValidation(t *testing.T) {
	w := newPWWorld(t)
	p := model.Penalty{Action: "mute", MuteMinutes: 10}
	// Missing baseline -> refused with the same codes as a group.
	err := w.svc.PutGlobalDefaultsChecked(gdBase(), nil, PolicyPatch{Penalties: map[string]*model.Penalty{"ad": &p}})
	if oe, ok := err.(*OpError); !ok || oe.Status != 428 || oe.Code != CodePenaltiesBaselineRequired {
		t.Fatalf("no baseline: %v", err)
	}
	if err := w.svc.PutGlobalDefaultsChecked(gdBase(), nil, PolicyPatch{
		Penalties: map[string]*model.Penalty{"ad": &p}, ExpectedPenalties: map[string]*model.Penalty{"ad": nil},
	}); err != nil {
		t.Fatal(err)
	}
	// Stale baseline -> 409, template unchanged.
	q := model.Penalty{Action: "ban"}
	err = w.svc.PutGlobalDefaultsChecked(gdBase(), nil, PolicyPatch{Penalties: map[string]*model.Penalty{"ad": &q}, ExpectedPenalties: map[string]*model.Penalty{"ad": nil}})
	if oe, ok := err.(*OpError); !ok || oe.Status != 409 || oe.Code != CodePenaltiesConflict {
		t.Fatalf("stale: %v", err)
	}
	if w.svc.GetGlobalDefaults().Penalties["ad"] != p {
		t.Fatal("conflict changed the template")
	}
	// A save without any policy keeps what is stored (other fields can be saved alone).
	d := gdBase()
	d.WelcomeText = "只改欢迎语"
	if err := w.svc.PutGlobalDefaultsChecked(d, nil, PolicyPatch{}); err != nil {
		t.Fatal(err)
	}
	if got := w.svc.GetGlobalDefaults(); got.Penalties["ad"] != p || got.WelcomeText != "只改欢迎语" {
		t.Fatalf("policy dropped by an unrelated save: %+v", got)
	}
	// Invalid screening in a template is refused as well.
	err = w.svc.PutGlobalDefaultsChecked(gdBase(), nil, PolicyPatch{
		JoinRequestScreening: &JoinRequestScreeningPatch{Enabled: ptr(true)}, ExpectedJoinRequestScreening: &model.JoinRequestScreening{},
	})
	if oe, ok := err.(*OpError); !ok || oe.Status != 400 {
		t.Fatalf("enabled with no check: %v", err)
	}
}
