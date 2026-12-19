package core

import (
	"context"
	"testing"

	"qunguan/internal/jev"
	"qunguan/internal/model"
	"qunguan/internal/tg"
)

// A detector that is switched on and judges a violation uses the group's explicit
// penalty for that detector, whichever way the model or a profile rule phrased it
// (delete included). Without a configured penalty nothing changes.

func (w *pwWorld) joinWithName(chat int64, first string) {
	w.svc.HandleUpdate(context.Background(), tg.Update{ChatMember: &tg.ChatMemberUpdated{
		Chat: tg.Chat{ID: chat, Type: "supergroup"}, From: tg.User{ID: pwTarget},
		OldChatMember: tg.ChatMember{Status: "left", User: tg.User{ID: pwTarget}},
		NewChatMember: tg.ChatMember{Status: "member", User: tg.User{ID: pwTarget, FirstName: first}},
	}})
}

func TestOverride_ModelDeleteUsesTheModulePenalty(t *testing.T) {
	cases := []struct {
		name  string
		pen   model.Penalty
		check func(t *testing.T, w *pwWorld)
	}{
		{"mute with its length", model.Penalty{Action: "mute", MuteMinutes: 5}, func(t *testing.T, w *pwWorld) {
			if w.count("restrictChatMember") != 1 {
				t.Fatalf("want exactly one mute, got %d", w.count("restrictChatMember"))
			}
			c, _ := w.last("restrictChatMember")
			muteUntilNear(t, c, 5)
			if w.count("banChatMember") != 0 {
				t.Fatal("extra ban")
			}
		}},
		{"kick", model.Penalty{Action: "kick"}, func(t *testing.T, w *pwWorld) {
			if w.count("banChatMember") != 1 || w.count("unbanChatMember") != 1 || w.count("restrictChatMember") != 0 {
				t.Fatalf("kick: ban=%d unban=%d restrict=%d", w.count("banChatMember"), w.count("unbanChatMember"), w.count("restrictChatMember"))
			}
		}},
		{"ban", model.Penalty{Action: "ban"}, func(t *testing.T, w *pwWorld) {
			if w.count("banChatMember") != 1 || w.count("unbanChatMember") != 0 {
				t.Fatalf("ban: ban=%d unban=%d", w.count("banChatMember"), w.count("unbanChatMember"))
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			w := newPWWorld(t)
			w.settings(pwG1, func(s *model.Settings) { adOn(s); s.Penalties["ad"] = tc.pen })
			w.setJEV(jevSays("delete"))
			w.say(pwG1, "买")
			tc.check(t, w)
			if w.count("deleteMessage") > 1 {
				t.Fatalf("the offending message deleted %d times", w.count("deleteMessage"))
			}
		})
	}
}

func TestOverride_EveryMessageModuleUsesItsOwnPenaltyForDelete(t *testing.T) {
	for _, m := range []struct {
		module string
		turnOn func(*model.Settings)
	}{
		{"ad", func(s *model.Settings) { s.AdEnabled = true }},
		{"keyword", func(s *model.Settings) { s.KeywordEnabled, s.Keywords = true, []string{"x"} }},
		{"message", func(s *model.Settings) { s.MessageCheckEnabled = true }},
	} {
		t.Run(m.module, func(t *testing.T) {
			w := newPWWorld(t)
			w.settings(pwG1, func(s *model.Settings) {
				m.turnOn(s)
				s.Penalties[m.module] = model.Penalty{Action: "mute", MuteMinutes: 11}
				for _, other := range []string{"ad", "keyword", "message"} {
					if other != m.module {
						s.Penalties[other] = model.Penalty{Action: "ban"} // must not answer this module
					}
				}
			})
			w.setJEV(jevSays("delete"))
			w.say(pwG1, "x")
			c, ok := w.last("restrictChatMember")
			if !ok || w.count("banChatMember") != 0 {
				t.Fatalf("restrict=%v ban=%d", ok, w.count("banChatMember"))
			}
			muteUntilNear(t, c, 11)
		})
	}
}

func TestOverride_NoPenaltyAndOtherGroupKeepTheOldBehaviour(t *testing.T) {
	w := newPWWorld(t)
	w.settings(pwG1, func(s *model.Settings) { adOn(s); s.Penalties["ad"] = model.Penalty{Action: "ban"} })
	w.settings(pwG2, func(s *model.Settings) { adOn(s) })
	w.setJEV(jevSays("delete"))
	w.say(pwG2, "买")
	if w.count("banChatMember")+w.count("restrictChatMember") != 0 || w.count("deleteMessage") != 1 {
		t.Fatalf("group 2 has nothing set and must only delete: calls=%+v", w.calls)
	}
	w.say(pwG1, "买")
	if w.count("banChatMember") != 1 {
		t.Fatal("group 1 must ban")
	}
	// A penalty for another module does not apply to this one.
	w3 := newPWWorld(t)
	w3.settings(pwG1, func(s *model.Settings) { adOn(s); s.Penalties["bio"] = model.Penalty{Action: "ban"} })
	w3.setJEV(jevSays("delete"))
	w3.say(pwG1, "买")
	if w3.count("banChatMember") != 0 || w3.count("deleteMessage") != 1 {
		t.Fatal("a bio penalty answered an ad verdict")
	}
}

func TestOverride_NotAViolationStaysUnpunishedEvenWithPenalties(t *testing.T) {
	for name, f := range map[string]func(jev.Request) (int, string){
		"allow": jevSays("allow"), "no_action": jevSays("no_action"), "none": jevSays("none"),
		"unknown": jevSays("explode"), "http 500": func(jev.Request) (int, string) { return 500, "" },
	} {
		t.Run(name, func(t *testing.T) {
			w := newPWWorld(t)
			w.settings(pwG1, func(s *model.Settings) {
				adOn(s)
				s.NicknameEnabled, s.BioEnabled = true, true
				for _, k := range model.PenaltyKinds {
					s.Penalties[k] = model.Penalty{Action: "ban"}
				}
			})
			w.bio[pwTarget] = "普通简介"
			w.setJEV(f)
			w.say(pwG1, "买")
			w.joinWithName(pwG1, "正常人")
			if n := w.writes(); n != 0 {
				t.Fatalf("%s: %d writes, calls=%+v", name, n, w.calls)
			}
		})
	}
}

func TestOverride_ProtectionsStillApplyToConvertedDelete(t *testing.T) {
	t.Run("bot cannot restrict", func(t *testing.T) {
		w := newPWWorld(t)
		w.settings(pwG1, func(s *model.Settings) { adOn(s); s.Penalties["ad"] = model.Penalty{Action: "ban"} })
		w.setMember(pwG1, w.botMember(false, true, false))
		w.setJEV(jevSays("delete"))
		w.say(pwG1, "买")
		if w.count("banChatMember") != 0 || w.count("restrictChatMember") != 0 {
			t.Fatal("punished without the restrict right")
		}
	})
	t.Run("target is an administrator", func(t *testing.T) {
		w := newPWWorld(t)
		w.settings(pwG1, func(s *model.Settings) { adOn(s); s.Penalties["ad"] = model.Penalty{Action: "ban"} })
		w.setMember(pwG1, tg.ChatMember{Status: "administrator", User: tg.User{ID: pwTarget}})
		w.setJEV(jevSays("delete"))
		w.say(pwG1, "买")
		if w.count("banChatMember") != 0 {
			t.Fatal("banned an administrator")
		}
	})
}

func TestOverride_ProfileJEVDeleteUsesPenaltyOrIsSkipped(t *testing.T) {
	t.Run("nickname with penalty", func(t *testing.T) {
		w := newPWWorld(t)
		w.settings(pwG1, func(s *model.Settings) {
			s.NicknameEnabled = true
			s.Penalties["nickname"] = model.Penalty{Action: "mute", MuteMinutes: 8}
		})
		w.setJEV(jevSays("delete"))
		w.joinWithName(pwG1, "引流号")
		c, ok := w.last("restrictChatMember")
		if !ok || w.count("restrictChatMember") != 1 || w.count("banChatMember") != 0 {
			t.Fatalf("calls=%+v", w.calls)
		}
		muteUntilNear(t, c, 8)
	})
	t.Run("nickname without penalty is still skipped", func(t *testing.T) {
		w := newPWWorld(t)
		w.settings(pwG1, func(s *model.Settings) { s.NicknameEnabled = true })
		w.setJEV(jevSays("delete"))
		w.joinWithName(pwG1, "引流号")
		if w.writes() != 0 || !w.logged(pwG1, "skipped_not_applicable") {
			t.Fatalf("calls=%+v", w.calls)
		}
	})
	t.Run("bio with penalty", func(t *testing.T) {
		w := newPWWorld(t)
		w.settings(pwG1, func(s *model.Settings) {
			s.BioEnabled = true
			s.Penalties["bio"] = model.Penalty{Action: "ban"}
		})
		w.bio[pwTarget] = "加我引流"
		w.setJEV(func(r jev.Request) (int, string) {
			if r.Kind == "bio" {
				return 200, "delete"
			}
			return 200, "allow"
		})
		w.joinWithName(pwG1, "路人")
		if w.count("banChatMember") != 1 || w.count("unbanChatMember") != 0 {
			t.Fatalf("calls=%+v", w.calls)
		}
	})
	t.Run("missing bio is not a violation", func(t *testing.T) {
		w := newPWWorld(t) // getChat on the user fails: no bio
		w.settings(pwG1, func(s *model.Settings) {
			s.BioEnabled = true
			s.Penalties["bio"] = model.Penalty{Action: "ban"}
		})
		w.setJEV(jevSays("delete"))
		w.joinWithName(pwG1, "路人")
		if w.writes() != 0 || w.jevCount() != 0 {
			t.Fatalf("writes=%d jev=%d", w.writes(), w.jevCount())
		}
	})
}

func profileRule(id, scope, pattern, action string) model.ModerationRule {
	return model.ModerationRule{ID: id, Kind: "keyword", Pattern: pattern, Scope: scope, Mode: "direct", Action: action}
}

func TestOverride_ProfileHardRuleUsesModulePenaltyWithoutAskingJEV(t *testing.T) {
	for _, ruleAction := range []string{"mute", "kick", "delete"} {
		t.Run("nickname rule "+ruleAction, func(t *testing.T) {
			w := newPWWorld(t)
			w.settings(pwG1, func(s *model.Settings) {
				s.NicknameEnabled = true
				s.ModerationRules = []model.ModerationRule{profileRule("n1", "nickname", "引流", ruleAction)}
				s.Penalties["nickname"] = model.Penalty{Action: "mute", MuteMinutes: 12}
				s.Penalties["bio"] = model.Penalty{Action: "ban"}
			})
			w.setJEV(jevSays("allow"))
			w.joinWithName(pwG1, "引流号")
			if w.jevCount() != 0 {
				t.Fatal("a hard rule hit must not ask the model")
			}
			if ruleAction == "delete" {
				if w.count("restrictChatMember")+w.count("banChatMember") != 0 {
					t.Fatal("旧资料删除规则不适用于成员处罚")
				}
				return
			}
			c, ok := w.last("restrictChatMember")
			if !ok || w.count("restrictChatMember") != 1 || w.count("banChatMember") != 0 {
				t.Fatalf("calls=%+v", w.calls)
			}
			muteUntilNear(t, c, 12)
		})
	}
	t.Run("bio rule", func(t *testing.T) {
		w := newPWWorld(t)
		w.settings(pwG1, func(s *model.Settings) {
			s.BioEnabled = true
			s.ModerationRules = []model.ModerationRule{profileRule("b1", "bio", "加微信", "mute")}
			s.Penalties["bio"] = model.Penalty{Action: "kick"}
		})
		w.bio[pwTarget] = "想赚钱加微信"
		w.joinWithName(pwG1, "路人")
		if w.jevCount() != 0 || w.count("banChatMember") != 1 || w.count("unbanChatMember") != 1 || w.count("restrictChatMember") != 0 {
			t.Fatalf("jev=%d calls=%+v", w.jevCount(), w.calls)
		}
	})
	t.Run("no penalty keeps the rule's own action", func(t *testing.T) {
		w := newPWWorld(t)
		w.settings(pwG1, func(s *model.Settings) {
			s.NicknameEnabled = true
			s.ModerationRules = []model.ModerationRule{profileRule("n1", "nickname", "引流", "kick")}
		})
		w.joinWithName(pwG1, "引流号")
		if w.jevCount() != 0 || w.count("banChatMember") != 1 || w.count("unbanChatMember") != 1 {
			t.Fatalf("jev=%d calls=%+v", w.jevCount(), w.calls)
		}
	})
	t.Run("other group without a penalty keeps the rule's action", func(t *testing.T) {
		w := newPWWorld(t)
		for _, g := range []int64{pwG1, pwG2} {
			w.settings(g, func(s *model.Settings) {
				s.NicknameEnabled = true
				s.ModerationRules = []model.ModerationRule{profileRule("n1", "nickname", "引流", "mute")}
			})
		}
		w.settings(pwG1, func(s *model.Settings) { s.Penalties["nickname"] = model.Penalty{Action: "ban"} })
		w.joinWithName(pwG2, "引流号")
		c, ok := w.last("restrictChatMember")
		if !ok || w.count("banChatMember") != 0 {
			t.Fatalf("group 2: %+v", w.calls)
		}
		muteUntilNear(t, c, 60)
	})
	t.Run("a module that is switched off is not punished", func(t *testing.T) {
		w := newPWWorld(t)
		w.settings(pwG1, func(s *model.Settings) {
			s.ModerationRules = []model.ModerationRule{profileRule("n1", "nickname", "引流", "mute")}
			s.Penalties["nickname"] = model.Penalty{Action: "ban"}
		})
		w.joinWithName(pwG1, "引流号")
		if w.writes() != 0 {
			t.Fatalf("nickname check is off: %+v", w.calls)
		}
	})
	t.Run("an administrator is never punished", func(t *testing.T) {
		w := newPWWorld(t)
		w.settings(pwG1, func(s *model.Settings) {
			s.NicknameEnabled = true
			s.ModerationRules = []model.ModerationRule{profileRule("n1", "nickname", "引流", "mute")}
			s.Penalties["nickname"] = model.Penalty{Action: "ban"}
		})
		w.setMember(pwG1, tg.ChatMember{Status: "administrator", User: tg.User{ID: pwTarget, FirstName: "引流号"}})
		w.joinWithName(pwG1, "引流号")
		if w.writes() != 0 {
			t.Fatalf("%+v", w.calls)
		}
	})
}

func TestMessageRulesUseMessagePenalty(t *testing.T) {
	for _, mode := range []string{"direct", "review"} {
		t.Run(mode, func(t *testing.T) {
			w := newPWWorld(t)
			w.settings(pwG1, func(s *model.Settings) {
				s.MessageCheckEnabled = true
				r := profileRule("m1", "message", "买", "kick")
				if mode == "review" {
					r.Mode, r.Action = mode, ""
				}
				s.ModerationRules = []model.ModerationRule{r}
				s.Penalties["keyword"] = model.Penalty{Action: "ban"}
				s.Penalties["message"] = model.Penalty{Action: "mute", MuteMinutes: 37}
			})
			w.setJEV(jevSays("kick"))
			w.say(pwG1, "买")
			c, ok := w.last("restrictChatMember")
			if !ok || w.count("banChatMember") != 0 || (mode == "direct" && w.jevCount() != 0) {
				t.Fatalf("发言处罚不符，模型调用 %d 次，操作 %+v", w.jevCount(), w.calls)
			}
			muteUntilNear(t, c, 37)
		})
	}
}

func TestOverride_JoinRequestStillOnlyDeclines(t *testing.T) {
	w := newPWWorld(t)
	w.screening(pwG1, true, true, true)
	w.settings(pwG1, func(s *model.Settings) {
		s.Penalties["nickname"] = model.Penalty{Action: "ban"}
		s.Penalties["bio"] = model.Penalty{Action: "ban"}
		s.ModerationRules = []model.ModerationRule{profileRule("n1", "nickname", "引流", "mute")}
	})
	w.setJEV(jevSays("delete"))
	// A direct rule is explicit evidence: decline, nothing else.
	w.request(joinRequestUpdate(t, pwG1, "supergroup", "引流号", "", 1700000000))
	if w.count("declineChatJoinRequest") != 1 || w.count("banChatMember")+w.count("restrictChatMember") != 0 {
		t.Fatalf("calls=%+v", w.calls)
	}
	// A model "delete" about an applicant is not evidence: left for the admins.
	w2 := newPWWorld(t)
	w2.screening(pwG1, true, true, false)
	w2.settings(pwG1, func(s *model.Settings) { s.Penalties["nickname"] = model.Penalty{Action: "ban"} })
	w2.setJEV(jevSays("delete"))
	w2.request(joinRequestUpdate(t, pwG1, "supergroup", "路人", "", 1700000000))
	if w2.writes() != 0 || !w2.logged(pwG1, "kept_manual") {
		t.Fatalf("calls=%+v", w2.calls)
	}
}

func TestRuleAllowAndDisabledFallback(t *testing.T) {
	for _, kind := range []string{"nickname", "bio", "message"} {
		t.Run(kind, func(t *testing.T) {
			w := newPWWorld(t)
			w.settings(pwG1, func(st *model.Settings) {
				st.NicknameEnabled, st.BioEnabled, st.MessageCheckEnabled = kind == "nickname", kind == "bio", kind == "message"
				st.Penalties[kind] = model.Penalty{Action: "ban"}
				st.JEVModel = "group-one"
				st.ModerationRules = []model.ModerationRule{profileRule("allow", kind, "正常", "allow")}
			})
			w.bio[pwTarget] = "正常"
			check := func() {
				if kind == "message" {
					w.say(pwG1, "正常")
				} else {
					w.svc.judgeProfile(context.Background(), model.Chat{ID: pwG1, Type: "supergroup"}, tg.User{ID: pwTarget, FirstName: "正常"})
				}
			}
			check()
			if w.jevCount() != 0 || w.writes() != 0 || !w.logged(pwG1, "allowed") {
				t.Fatal("放行规则应终止当前检查")
			}
			w.settings(pwG1, func(st *model.Settings) { st.ModerationRules[0].Disabled = true })
			check()
			if w.jevCount() != 1 || w.jreqs[0].Model != "m" || w.writes() != 0 {
				t.Fatal("停用规则后应由平台模型判断一次，忽略历史群模型设置")
			}
		})
	}
}
