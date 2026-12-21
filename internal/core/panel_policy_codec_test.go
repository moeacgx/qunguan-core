package core

import (
	"strings"
	"testing"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

func TestPolicyPenaltyCodeRoundTrip(t *testing.T) {
	cases := []*model.Penalty{
		nil, {Action: model.PenaltyKick}, {Action: model.PenaltyBan},
		{Action: model.PenaltyMute}, {Action: model.PenaltyMute, MuteMinutes: 60}, {Action: model.PenaltyMute, MuteMinutes: model.MaxMuteMinutes},
	}
	for _, c := range cases {
		code := penaltyCode(c)
		got, ok := parsePenaltyCode(code)
		if !ok || (c == nil) != (got == nil) || (c != nil && *c != *got) {
			t.Fatalf("round trip %+v -> %q -> %+v ok=%v", c, code, got, ok)
		}
	}
	for _, bad := range []string{"", "m", "m40001", "mx", "x", "k1", "v"} {
		if _, ok := parsePenaltyCode(bad); ok {
			t.Fatalf("%q was accepted", bad)
		}
	}
}

func TestPolicyScreensStayWithinCallbackLimit(t *testing.T) {
	id := "-1009999999999"
	st := model.DefaultSettings(-1009999999999)
	st.Penalties[model.PenaltyVerifyFailure] = model.Penalty{Action: model.PenaltyMute, MuteMinutes: model.MaxMuteMinutes}
	back := btn("返回", "home:"+id)
	list := two(penaltyButton(id, model.PenaltyVerifyFailure), back)
	_, page := renderPenaltyKind("H", id, model.PenaltyVerifyFailure, st)
	st.JoinRequestScreening = model.JoinRequestScreening{Enabled: true, CheckNickname: true, CheckBio: true}
	_, jr := renderJoinReqScreen("H", id, st, back, true)
	for _, kb := range []*tg.InlineKeyboard{list, page, jr} {
		for _, row := range kb.InlineKeyboard {
			for _, b := range row {
				if len(b.CallbackData) > 64 || b.URL != "" {
					t.Fatalf("button %q: %q", b.Text, b.CallbackData)
				}
			}
		}
	}
}

func TestPolicyUnsetShowsNoInventedPenalty(t *testing.T) {
	id := "-1005001"
	st := model.DefaultSettings(-1005001)
	for _, kind := range model.PenaltyKinds {
		text, _ := renderPenaltyKind("H", id, kind, st)
		if !strings.Contains(text, "未设置") || strings.Contains(text, "分钟") || penaltyPages[kind] == "" {
			t.Fatalf("未配置的处置显示错误：%s", text)
		}
	}
	_, page := renderPenaltyKind("H", id, model.PenaltyBio, st)
	for _, d := range i5Data(page) {
		if strings.HasSuffix(d, ":n:n") {
			t.Fatalf("unset kind offers a pointless clear button: %s", d)
		}
	}
	st.Penalties[model.PenaltyBio] = model.Penalty{Action: model.PenaltyBan}
	_, page = renderPenaltyKind("H", id, model.PenaltyBio, st)
	if got := strings.Join(i5Data(page), "|"); !strings.Contains(got, "pa:-1005001:bio:n:b") || !strings.Contains(got, "pa:-1005001:bio:m60:b") {
		t.Fatalf("expected values not carried: %s", got)
	}
}
