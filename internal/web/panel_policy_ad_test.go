package web

import (
	"strings"
	"testing"

	"qunguan/internal/model"
)

// Group A: the ad detector mutes for 30 minutes, set from the private panel buttons.
// The same identity reads it back over HTTP; group B and the other kinds stay unset.
func TestPolicyPanelAdMute30MinutesReadbackAndIsolation(t *testing.T) {
	w := newReWorld(t)
	page := w.openPolicyPage(reX, reG1, "违规处罚")
	if a := w.press(reX, page, "广告识别"); a != "" {
		t.Fatalf("open ad kind: %s", a)
	}
	kind := w.panel(reX)
	if !strings.Contains(kind.Text, "南港值班群") || !strings.Contains(kind.Text, "ID：-1006001") || !strings.Contains(kind.Text, "当前：未设置") {
		t.Fatalf("ad kind page: %s", kind.Text)
	}
	if a := w.press(reX, kind, "禁言 30 分钟"); a != "" {
		t.Fatalf("set ad mute 30: %s", a)
	}
	if after := w.panel(reX); !strings.Contains(after.Text, "当前：禁言 30 分钟") {
		t.Fatalf("redraw: %s", after.Text)
	}

	got := w.policyOf(reX, reG1)
	want := model.Penalty{Action: model.PenaltyMute, MuteMinutes: 30}
	if len(got.Penalties) != 1 || got.Penalties[model.PenaltyAd] != want {
		t.Fatalf("web read: %+v", got.Penalties)
	}
	if _, ok := got.Penalties[model.PenaltyKeyword]; ok {
		t.Fatalf("ad button wrote another kind: %+v", got.Penalties)
	}
	if other := w.policyOf(reY, reG2); len(other.Penalties) != 0 || len(w.st.Settings(reG2).Penalties) != 0 {
		t.Fatalf("group B changed: %+v", other.Penalties)
	}
}
