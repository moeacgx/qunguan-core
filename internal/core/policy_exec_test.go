package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"qunguan/internal/jev"
	"qunguan/internal/model"
	"qunguan/internal/tg"
)

func adOn(s *model.Settings) { s.AdEnabled = true }

func TestPolicyExec_ConfiguredPenaltiesReplaceModelVerdict(t *testing.T) {
	cases := []struct {
		name    string
		penalty *model.Penalty
		check   func(t *testing.T, w *pwWorld)
	}{
		{"mute with configured minutes", &model.Penalty{Action: "mute", MuteMinutes: 5}, func(t *testing.T, w *pwWorld) {
			c, ok := w.last("restrictChatMember")
			if !ok {
				t.Fatal("no mute call")
			}
			muteUntilNear(t, c, 5)
			if w.count("banChatMember") != 0 {
				t.Fatal("a mute must not ban")
			}
		}},
		{"kick lets the member return", &model.Penalty{Action: "kick"}, func(t *testing.T, w *pwWorld) {
			if w.count("banChatMember") != 1 || w.count("unbanChatMember") != 1 {
				t.Fatalf("kick = ban then unban, got ban=%d unban=%d", w.count("banChatMember"), w.count("unbanChatMember"))
			}
			if w.count("restrictChatMember") != 0 {
				t.Fatal("a kick must not restrict")
			}
		}},
		{"ban keeps the member out", &model.Penalty{Action: "ban"}, func(t *testing.T, w *pwWorld) {
			if w.count("banChatMember") != 1 {
				t.Fatal("no ban call")
			}
			if w.count("unbanChatMember") != 0 {
				t.Fatal("a ban must never be followed by an unban")
			}
			if !w.logged(pwG1, "punished_ban") {
				t.Fatal("ban not logged as punished_ban")
			}
		}},
		{"nothing configured keeps the old 60 minute mute", nil, func(t *testing.T, w *pwWorld) {
			c, ok := w.last("restrictChatMember")
			if !ok {
				t.Fatal("no mute call")
			}
			muteUntilNear(t, c, 60)
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := newPWWorld(t)
			w.settings(pwG1, func(s *model.Settings) {
				adOn(s)
				if tc.penalty != nil {
					s.Penalties["ad"] = *tc.penalty
				}
			})
			w.setJEV(jevSays("mute")) // the model asks for a mute; the group decides what that means
			w.say(pwG1, "买我的东西")
			tc.check(t, w)
		})
	}
}

func TestPolicyExec_EachKindUsesItsOwnPenalty(t *testing.T) {
	w := newPWWorld(t)
	w.settings(pwG1, func(s *model.Settings) {
		s.AdEnabled, s.KeywordEnabled, s.Keywords = true, true, []string{"x"}
		s.MessageCheckEnabled = true
		s.Penalties["keyword"] = model.Penalty{Action: "mute", MuteMinutes: 7}
		s.Penalties["ad"] = model.Penalty{Action: "mute", MuteMinutes: 9}
		s.Penalties["message"] = model.Penalty{Action: "ban"}
	})
	// Only the keyword detector flags; ad and message are fine.
	w.setJEV(func(r jev.Request) (int, string) {
		if r.Kind == "keyword" {
			return 200, "mute"
		}
		return 200, "allow"
	})
	w.say(pwG1, "x")
	c, ok := w.last("restrictChatMember")
	if !ok {
		t.Fatal("keyword verdict was not punished")
	}
	muteUntilNear(t, c, 7)
	if w.count("banChatMember") != 0 {
		t.Fatal("the message penalty (ban) answered a keyword verdict")
	}
}

func TestPolicyExec_StricterVerdictWinsAcrossDetectors(t *testing.T) {
	w := newPWWorld(t)
	w.settings(pwG1, func(s *model.Settings) {
		s.AdEnabled, s.MessageCheckEnabled = true, true
		s.Penalties["ad"] = model.Penalty{Action: "mute", MuteMinutes: 30}
		s.Penalties["message"] = model.Penalty{Action: "mute", MuteMinutes: 90}
	})
	w.setJEV(jevSays("mute"))
	w.say(pwG1, "hello")
	c, _ := w.last("restrictChatMember")
	muteUntilNear(t, c, 90)
	if w.count("restrictChatMember") != 1 {
		t.Fatalf("one message must cause one punishment, got %d", w.count("restrictChatMember"))
	}
}

func TestPolicyExec_PenaltiesAreIsolatedPerGroup(t *testing.T) {
	w := newPWWorld(t)
	w.settings(pwG1, func(s *model.Settings) { adOn(s); s.Penalties["ad"] = model.Penalty{Action: "ban"} })
	w.settings(pwG2, func(s *model.Settings) { adOn(s) })
	w.setJEV(jevSays("mute"))
	w.say(pwG2, "买")
	if w.count("banChatMember") != 0 {
		t.Fatal("group 1's ban penalty leaked into group 2")
	}
	c, ok := w.last("restrictChatMember")
	if !ok || c.Chat != pwG2 {
		t.Fatalf("group 2 should keep the old mute: %+v", c)
	}
	muteUntilNear(t, c, 60)
	w.say(pwG1, "买")
	if w.count("banChatMember") != 1 {
		t.Fatal("group 1 should ban")
	}
}

func TestPolicyExec_NothingHappensWithoutPermissionOrJEV(t *testing.T) {
	t.Run("bot cannot restrict", func(t *testing.T) {
		w := newPWWorld(t)
		w.settings(pwG1, func(s *model.Settings) { adOn(s); s.Penalties["ad"] = model.Penalty{Action: "ban"} })
		w.setMember(pwG1, w.botMember(false, true, false))
		w.setJEV(jevSays("mute"))
		w.say(pwG1, "买")
		if n := w.writes(); n != 0 {
			t.Fatalf("a bot without restrict rights wrote %d times", n)
		}
		if !w.logged(pwG1, "skipped_no_bot_permission") {
			t.Fatal("missing permission not logged")
		}
	})
	t.Run("bot lookup fails", func(t *testing.T) {
		w := newPWWorld(t)
		w.settings(pwG1, func(s *model.Settings) { adOn(s); s.Penalties["ad"] = model.Penalty{Action: "ban"} })
		w.failGet[pwBot] = true
		w.setJEV(jevSays("mute"))
		w.say(pwG1, "买")
		if n := w.writes(); n != 0 {
			t.Fatalf("unknown bot rights still wrote %d times", n)
		}
	})
	t.Run("JEV fails", func(t *testing.T) {
		for name, f := range map[string]func(jev.Request) (int, string){
			"http 500":       func(jev.Request) (int, string) { return 500, "" },
			"unknown action": jevSays("explode"),
			"allow":          jevSays("allow"),
		} {
			w := newPWWorld(t)
			w.settings(pwG1, func(s *model.Settings) { adOn(s); s.Penalties["ad"] = model.Penalty{Action: "ban"} })
			w.setJEV(f)
			w.say(pwG1, "买")
			if n := w.writes(); n != 0 {
				t.Fatalf("%s: wrote %d times", name, n)
			}
		}
	})
	t.Run("JEV delete without a configured penalty stays a plain delete", func(t *testing.T) {
		w := newPWWorld(t)
		w.settings(pwG1, func(s *model.Settings) { adOn(s) })
		w.setJEV(jevSays("delete"))
		w.say(pwG1, "买")
		if w.count("banChatMember") != 0 || w.count("deleteMessage") != 1 {
			t.Fatalf("delete verdict: ban=%d delete=%d", w.count("banChatMember"), w.count("deleteMessage"))
		}
	})
}

func TestPolicyExec_MuteKeepsAnEarlierStricterRestriction(t *testing.T) {
	w := newPWWorld(t)
	w.settings(pwG1, func(s *model.Settings) { adOn(s); s.Penalties["ad"] = model.Penalty{Action: "mute", MuteMinutes: 5} })
	w.setJEV(jevSays("mute"))
	longer := time.Now().Add(2000 * time.Minute).Unix()
	yes := true
	w.setMember(pwG1, tg.ChatMember{Status: "restricted", User: tg.User{ID: pwTarget}, IsMember: &yes, UntilDate: longer})
	w.say(pwG1, "买")
	if w.count("restrictChatMember") != 0 {
		t.Fatal("a shorter mute replaced a longer existing one")
	}
	// A shorter existing mute is extended to the new length, never cut.
	short := time.Now().Add(1 * time.Minute).Unix()
	w.setMember(pwG1, tg.ChatMember{Status: "restricted", User: tg.User{ID: pwTarget}, IsMember: &yes, UntilDate: short})
	w.say(pwG1, "买")
	c, ok := w.last("restrictChatMember")
	if !ok || c.Until < time.Now().Add(4*time.Minute).Unix() {
		t.Fatalf("shorter existing mute was not extended: %+v", c)
	}
}

func TestPolicyExec_KickReportsAFailedUnbanHonestly(t *testing.T) {
	w := newPWWorld(t)
	w.settings(pwG1, func(s *model.Settings) { adOn(s); s.Penalties["ad"] = model.Penalty{Action: "kick"} })
	w.fail["unbanChatMember"] = true
	w.setJEV(jevSays("mute"))
	w.say(pwG1, "买")
	if w.count("banChatMember") != 1 {
		t.Fatal("no ban")
	}
	if d := w.logDetail(pwG1, "punished_kick"); d == "" || !strings.Contains(d, "解除封禁失败") {
		t.Fatalf("failed unban must be in the log, got %q", d)
	}
}

func TestPolicyExec_ProfilePenaltiesApplyAtJoin(t *testing.T) {
	join := func(w *pwWorld, chat int64) {
		w.svc.HandleUpdate(context.Background(), tg.Update{ChatMember: &tg.ChatMemberUpdated{
			Chat: tg.Chat{ID: chat, Type: "supergroup"}, From: tg.User{ID: pwTarget},
			OldChatMember: tg.ChatMember{Status: "left", User: tg.User{ID: pwTarget}},
			NewChatMember: tg.ChatMember{Status: "member", User: tg.User{ID: pwTarget, FirstName: "引流号"}},
		}})
	}
	w := newPWWorld(t)
	w.settings(pwG1, func(s *model.Settings) {
		s.NicknameEnabled = true
		s.Penalties["nickname"] = model.Penalty{Action: "ban"}
		s.Penalties["bio"] = model.Penalty{Action: "kick"} // must not answer a nickname verdict
	})
	w.setJEV(jevSays("mute"))
	join(w, pwG1)
	if w.count("banChatMember") != 1 || w.count("unbanChatMember") != 0 {
		t.Fatalf("nickname ban: ban=%d unban=%d", w.count("banChatMember"), w.count("unbanChatMember"))
	}
}
