package core

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"qunguan/internal/jev"
	"qunguan/internal/model"
	"qunguan/internal/tg"
)

const pwApplicant = int64(7301)

// joinRequestUpdate decodes a chat_join_request exactly as Telegram sends it.
func joinRequestUpdate(t *testing.T, chat int64, typ, first, bio string, date int64) tg.Update {
	t.Helper()
	bioField := ""
	if bio != "" {
		bioField = fmt.Sprintf(`,"bio":%q`, bio)
	}
	raw := fmt.Sprintf(`{"update_id":501,"chat_join_request":{"chat":{"id":%d,"type":%q,"title":"测试群"},`+
		`"from":{"id":%d,"is_bot":false,"first_name":%q},"user_chat_id":%d,"date":%d%s}}`,
		chat, typ, pwApplicant, first, pwApplicant, date, bioField)
	var u tg.Update
	if err := json.Unmarshal([]byte(raw), &u); err != nil {
		t.Fatal(err)
	}
	if u.ChatJoinRequest == nil {
		t.Fatal("chat_join_request not decoded")
	}
	return u
}

func (w *pwWorld) screening(chat int64, on, nick, bio bool) {
	w.settings(chat, func(s *model.Settings) {
		s.JoinRequestScreening = model.JoinRequestScreening{Enabled: on, CheckNickname: nick, CheckBio: bio}
	})
}

func (w *pwWorld) request(u tg.Update) { w.svc.HandleUpdate(context.Background(), u) }

func TestJoinRequest_OffByDefaultTouchesNothing(t *testing.T) {
	w := newPWWorld(t)
	w.setJEV(jevSays("kick"))
	w.request(joinRequestUpdate(t, pwG1, "supergroup", "引流号", "加我", 1700000000))
	if len(w.calls) != 0 || w.jevCount() != 0 {
		t.Fatalf("screening is off: calls=%+v jev=%d", w.calls, w.jevCount())
	}
}

func TestJoinRequest_ExplicitViolationDeclinesOnlyThisRequest(t *testing.T) {
	w := newPWWorld(t)
	w.screening(pwG1, true, true, false)
	w.settings(pwG1, func(s *model.Settings) {
		s.Penalties["nickname"] = model.Penalty{Action: "ban"} // a penalty must not be applied to an applicant
	})
	w.setJEV(jevSays("kick"))
	u := joinRequestUpdate(t, pwG1, "supergroup", "引流号", "", 1700000000)
	w.request(u)
	c, ok := w.last("declineChatJoinRequest")
	if !ok || c.Chat != pwG1 || c.User != pwApplicant {
		t.Fatalf("decline call: %+v ok=%v", c, ok)
	}
	for _, m := range []string{"banChatMember", "unbanChatMember", "restrictChatMember", "approveChatJoinRequest"} {
		if w.count(m) != 0 {
			t.Fatalf("%s must not be called for a declined request", m)
		}
	}
	if !w.logged(pwG1, "declined") {
		t.Fatal("decline not logged")
	}
	// The same update delivered again does nothing more.
	w.request(u)
	w.request(u)
	if n := w.count("declineChatJoinRequest"); n != 1 {
		t.Fatalf("repeated update declined %d times", n)
	}
	if w.jevCount() != 1 {
		t.Fatalf("repeated update judged %d times", w.jevCount())
	}
	// A new request by the same person (new date) is judged again.
	w.request(joinRequestUpdate(t, pwG1, "supergroup", "引流号", "", 1700000999))
	if n := w.count("declineChatJoinRequest"); n != 2 {
		t.Fatalf("a new request must be judged: %d", n)
	}
}

func TestJoinRequest_NoEvidenceKeepsManualApproval(t *testing.T) {
	cases := map[string]func(jev.Request) (int, string){
		"model allows":    jevSays("allow"),
		"model delete":    jevSays("delete"),
		"unknown action":  jevSays("explode"),
		"model http 500":  func(jev.Request) (int, string) { return 500, "" },
		"model no action": jevSays("no_action"),
	}
	for name, f := range cases {
		t.Run(name, func(t *testing.T) {
			w := newPWWorld(t)
			w.screening(pwG1, true, true, true)
			w.bio[pwApplicant] = "普通简介"
			w.setJEV(f)
			w.request(joinRequestUpdate(t, pwG1, "supergroup", "正常人", "", 1700000000))
			if n := w.writes(); n != 0 {
				t.Fatalf("wrote %d times without evidence", n)
			}
			if !w.logged(pwG1, "kept_manual") {
				t.Fatal("must record that the request stays with the admins")
			}
		})
	}
	t.Run("JEV not configured", func(t *testing.T) {
		w := newPWWorld(t)
		w.screening(pwG1, true, true, false)
		w.svc.jev = jev.Disabled{}
		w.request(joinRequestUpdate(t, pwG1, "supergroup", "引流号", "", 1700000000))
		if w.writes() != 0 {
			t.Fatal("an unconfigured JEV declined someone")
		}
	})
}

func TestJoinRequest_BotRightsAreCheckedLive(t *testing.T) {
	t.Run("no can_invite_users", func(t *testing.T) {
		w := newPWWorld(t)
		w.screening(pwG1, true, true, false)
		w.setMember(pwG1, w.botMember(true, true, false))
		w.setJEV(jevSays("kick"))
		w.request(joinRequestUpdate(t, pwG1, "supergroup", "引流号", "", 1700000000))
		if w.writes() != 0 || w.jevCount() != 0 {
			t.Fatalf("without can_invite_users nothing may happen: writes=%d jev=%d", w.writes(), w.jevCount())
		}
		if !w.logged(pwG1, "skipped_no_bot_permission") {
			t.Fatal("not logged")
		}
	})
	t.Run("bot not an administrator", func(t *testing.T) {
		w := newPWWorld(t)
		w.screening(pwG1, true, true, false)
		m := w.botMember(true, true, true)
		m.Status = "member"
		w.setMember(pwG1, m)
		w.setJEV(jevSays("kick"))
		w.request(joinRequestUpdate(t, pwG1, "supergroup", "引流号", "", 1700000000))
		if w.writes() != 0 {
			t.Fatal("a non-admin bot acted")
		}
	})
	t.Run("lookup fails", func(t *testing.T) {
		w := newPWWorld(t)
		w.screening(pwG1, true, true, false)
		w.failGet[pwBot] = true
		w.setJEV(jevSays("kick"))
		w.request(joinRequestUpdate(t, pwG1, "supergroup", "引流号", "", 1700000000))
		if w.writes() != 0 {
			t.Fatal("unknown rights still acted")
		}
	})
	t.Run("decline call fails", func(t *testing.T) {
		w := newPWWorld(t)
		w.screening(pwG1, true, true, false)
		w.fail["declineChatJoinRequest"] = true
		w.setJEV(jevSays("kick"))
		w.request(joinRequestUpdate(t, pwG1, "supergroup", "引流号", "", 1700000000))
		if w.logged(pwG1, "declined") || !w.logged(pwG1, "skipped_api") {
			t.Fatal("a failed decline must be logged as skipped, not declined")
		}
	})
}

func TestJoinRequest_BioEvidence(t *testing.T) {
	bioRule := model.ModerationRule{ID: "b1", Kind: "keyword", Pattern: "加微信", Scope: "bio", Mode: "direct", Action: "kick"}
	t.Run("bio from the request and a direct rule, no model needed", func(t *testing.T) {
		w := newPWWorld(t)
		w.screening(pwG1, true, false, true)
		w.settings(pwG1, func(s *model.Settings) { s.ModerationRules = []model.ModerationRule{bioRule} })
		w.setJEV(jevSays("allow"))
		w.request(joinRequestUpdate(t, pwG1, "supergroup", "路人", "想赚钱加微信", 1700000000))
		if w.count("declineChatJoinRequest") != 1 {
			t.Fatal("direct bio rule did not decline")
		}
		if w.jevCount() != 0 {
			t.Fatal("a direct rule is evidence by itself; the model must not be asked")
		}
		if d := w.logDetail(pwG1, "declined"); !strings.Contains(d, "rule_id=b1") {
			t.Fatalf("evidence missing from the log: %q", d)
		}
	})
	t.Run("bio fetched from the private chat", func(t *testing.T) {
		w := newPWWorld(t)
		w.screening(pwG1, true, false, true)
		w.bio[pwApplicant] = "引流"
		w.setJEV(func(r jev.Request) (int, string) {
			if r.Kind == "bio" && r.Text == "引流" {
				return 200, "mute"
			}
			return 200, "allow"
		})
		w.request(joinRequestUpdate(t, pwG1, "supergroup", "路人", "", 1700000000))
		if w.count("declineChatJoinRequest") != 1 {
			t.Fatal("bio verdict did not decline")
		}
	})
	t.Run("missing bio is not evidence", func(t *testing.T) {
		w := newPWWorld(t) // no bio anywhere: getChat on the user fails
		w.screening(pwG1, true, false, true)
		w.setJEV(jevSays("kick"))
		w.request(joinRequestUpdate(t, pwG1, "supergroup", "路人", "", 1700000000))
		if w.writes() != 0 || w.jevCount() != 0 {
			t.Fatalf("no bio, no decision: writes=%d jev=%d", w.writes(), w.jevCount())
		}
	})
	t.Run("a bio that was not asked for is not judged", func(t *testing.T) {
		w := newPWWorld(t)
		w.screening(pwG1, true, true, false) // nickname only
		w.settings(pwG1, func(s *model.Settings) { s.ModerationRules = []model.ModerationRule{bioRule} })
		w.setJEV(jevSays("allow"))
		w.request(joinRequestUpdate(t, pwG1, "supergroup", "路人", "加微信", 1700000000))
		if w.writes() != 0 {
			t.Fatal("bio was judged although check_bio is off")
		}
	})
	t.Run("资料删除规则不适用，保留人工审核", func(t *testing.T) {
		w := newPWWorld(t)
		w.screening(pwG1, true, true, false)
		w.settings(pwG1, func(s *model.Settings) {
			s.ModerationRules = []model.ModerationRule{{ID: "d1", Kind: "keyword", Pattern: "路人", Scope: "nickname", Mode: "direct", Action: "delete"}}
		})
		w.setJEV(jevSays("allow"))
		w.request(joinRequestUpdate(t, pwG1, "supergroup", "路人", "", 1700000000))
		if w.writes() != 0 {
			t.Fatal("a delete rule must not decline an applicant")
		}
		if w.jevCount() != 0 {
			t.Fatal("明确规则不应再触发模型请求")
		}
	})
}

func TestJoinRequest_OnlyEnabledGroupsAndSupportedChats(t *testing.T) {
	w := newPWWorld(t)
	w.screening(pwG1, true, true, false)
	w.setJEV(jevSays("kick"))
	// Group 2 has it off: a request there is ignored although group 1 is on.
	w.request(joinRequestUpdate(t, pwG2, "supergroup", "引流号", "", 1700000000))
	if w.writes() != 0 {
		t.Fatal("screening of group 1 leaked into group 2")
	}
	w.request(joinRequestUpdate(t, pwG1, "supergroup", "引流号", "", 1700000000))
	c, _ := w.last("declineChatJoinRequest")
	if c.Chat != pwG1 {
		t.Fatalf("declined in the wrong chat: %+v", c)
	}
	// Channels and basic groups are not supported, even if the switch were set.
	const ch = int64(-1007009)
	w.addGroup(ch, "channel", true)
	w.screening(ch, true, true, false)
	w.request(joinRequestUpdate(t, ch, "channel", "引流号", "", 1700000001))
	const basic = int64(-1007010)
	w.addGroup(basic, "group", true)
	w.screening(basic, true, true, false)
	w.request(joinRequestUpdate(t, basic, "group", "引流号", "", 1700000002))
	if n := w.count("declineChatJoinRequest"); n != 1 {
		t.Fatalf("only the supergroup request may be declined, got %d", n)
	}
	// A chat the bot does not know is ignored.
	w.request(joinRequestUpdate(t, -1009999, "supergroup", "引流号", "", 1700000003))
	if n := w.count("declineChatJoinRequest"); n != 1 {
		t.Fatalf("unknown chat declined: %d", n)
	}
}

func TestJoinRequest_BotApplicantsAreIgnored(t *testing.T) {
	w := newPWWorld(t)
	w.screening(pwG1, true, true, false)
	w.setJEV(jevSays("kick"))
	raw := `{"update_id":9,"chat_join_request":{"chat":{"id":-1007001,"type":"supergroup"},"from":{"id":7302,"is_bot":true,"first_name":"b"},"user_chat_id":7302,"date":1}}`
	var u tg.Update
	if err := json.Unmarshal([]byte(raw), &u); err != nil {
		t.Fatal(err)
	}
	w.request(u)
	if w.writes() != 0 || w.jevCount() != 0 {
		t.Fatal("bot applicant was handled")
	}
}

func TestJoinRequestShowsBothResultsAndMissingFields(t *testing.T) {
	w := newPWWorld(t)
	w.screening(pwG1, true, true, true)
	w.screening(pwG2, true, true, true)
	w.settings(pwG1, func(s *model.Settings) {
		s.ModerationRules = []model.ModerationRule{profileRule("n1", "nickname", "引流", "kick")}
	})
	w.setJEV(jevSays("allow"))
	w.request(joinRequestUpdate(t, pwG1, "supergroup", "引流", "正常简介", 1700000000))
	detail := w.logDetail(pwG1, "declined")
	if w.jevCount() != 1 || !strings.Contains(detail, "昵称：违规") || !strings.Contains(detail, "简介：放行 · JEV") {
		t.Fatalf("缺少独立审核依据：%s", detail)
	}
	w.svc.jev = jev.Disabled{}
	w.request(joinRequestUpdate(t, pwG2, "supergroup", "引流", "", 1700000001))
	detail = w.logDetail(pwG2, "kept_manual")
	if !strings.Contains(detail, "昵称：不确定") || !strings.Contains(detail, "简介：资料缺失") || w.count("declineChatJoinRequest") != 1 {
		t.Fatalf("错误或缺失资料的结果不正确：%s", detail)
	}
}
