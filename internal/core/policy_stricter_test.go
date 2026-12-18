package core

import (
	"testing"

	"qunguan/internal/model"
)

// A mute verdict with minutes 0 means "the built-in default" (60), not zero minutes.
// Comparing two mutes must compare the minutes the execution path would really use.

func muteV(n int) verdict { return verdict{action: "mute", minutes: n} }

func TestStricter_MuteComparesEffectiveMinutes(t *testing.T) {
	cases := []struct {
		name string
		a, b verdict
		want bool
	}{
		{"default (0) beats 5", muteV(0), muteV(5), true},
		{"5 does not beat default (0)", muteV(5), muteV(0), false},
		{"default (0) does not beat 90", muteV(0), muteV(90), false},
		{"90 beats default (0)", muteV(90), muteV(0), true},
		{"default (0) is not stricter than explicit 60", muteV(0), muteV(60), false},
		{"explicit 60 is not stricter than default (0)", muteV(60), muteV(0), false},
		{"90 beats 5", muteV(90), muteV(5), true},
		{"5 does not beat 90", muteV(5), muteV(90), false},
		{"equal minutes are not stricter", muteV(30), muteV(30), false},
		{"over the cap equals the cap", muteV(50000), muteV(40000), false},
		{"negative minutes count as the default", muteV(-3), muteV(5), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.a.stricter(tc.b); got != tc.want {
				t.Fatalf("%+v.stricter(%+v) = %v, want %v", tc.a, tc.b, got, tc.want)
			}
		})
	}
}

func TestStricter_ActionPriorityIsUnchanged(t *testing.T) {
	ladder := []verdict{{}, {action: "delete"}, muteV(0), {action: "kick"}, {action: "ban"}}
	for i := range ladder {
		for j := range ladder {
			got := ladder[i].stricter(ladder[j])
			if want := i > j; got != want {
				t.Fatalf("%+v.stricter(%+v) = %v, want %v", ladder[i], ladder[j], got, want)
			}
		}
	}
	// A long mute never outranks a kick or a ban.
	if muteV(40000).stricter(verdict{action: "kick"}) || muteV(40000).stricter(verdict{action: "ban"}) {
		t.Fatal("a long mute outranked a kick or ban")
	}
}

// Wire level: one message trips two modules at once. The fake Telegram must see
// exactly one restrictChatMember, and its until_date must match the longer of the
// two real durations, in whichever order the modules are judged (ad, then message).
func TestStricter_WireSameMessageOneMuteWithTheRealLongerDuration(t *testing.T) {
	penalty := func(n int) *model.Penalty {
		if n == 0 {
			return nil // no explicit penalty: the model's literal mute, i.e. the 60 minute default
		}
		return &model.Penalty{Action: "mute", MuteMinutes: n}
	}
	cases := []struct {
		name    string
		ad, msg int // 0 = not configured
		want    int
	}{
		{"ad default, message 5 -> 60", 0, 5, 60},
		{"ad 5, message default -> 60", 5, 0, 60},
		{"ad default, message 90 -> 90", 0, 90, 90},
		{"ad 90, message default -> 90", 90, 0, 90},
		{"ad default, message 60 -> 60", 0, 60, 60},
		{"ad 60, message default -> 60", 60, 0, 60},
		{"ad 5, message 90 -> 90", 5, 90, 90},
		{"ad 90, message 5 -> 90", 90, 5, 90},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := newPWWorld(t)
			w.settings(pwG1, func(s *model.Settings) {
				s.AdEnabled, s.MessageCheckEnabled = true, true
				if p := penalty(tc.ad); p != nil {
					s.Penalties["ad"] = *p
				}
				if p := penalty(tc.msg); p != nil {
					s.Penalties["message"] = *p
				}
			})
			w.setJEV(jevSays("mute"))
			w.say(pwG1, "买")
			if n := w.count("restrictChatMember"); n != 1 {
				t.Fatalf("one message must cause exactly one mute, got %d; calls=%+v", n, w.calls)
			}
			if w.count("banChatMember") != 0 {
				t.Fatal("unexpected ban")
			}
			c, _ := w.last("restrictChatMember")
			muteUntilNear(t, c, tc.want)
		})
	}
}
