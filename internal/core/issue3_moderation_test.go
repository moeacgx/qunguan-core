package core_test

import (
	"context"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"qunguan/internal/core"
	"qunguan/internal/jev"
	"qunguan/internal/model"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

// Issue 3 acceptance. Production breaks this test by:
//   - punishing a chat with another chat's keyword/ad policy
//   - punishing when the bio cannot be read
//   - punishing after timeout, HTTP failure, an unknown action, or a stub that claims to be a live model
//   - deleting or restricting the wrong chat or user
//   - waiting out a hung judge, or forgetting to record the synthetic call's elapsed time

const (
	modBot     int64 = 910000003
	modG1      int64 = -1003101
	modG2      int64 = -1003102
	modChannel int64 = -1003201
	modUser    int64 = 4101
)

func TestIssue3NormalTextIsNotPunished(t *testing.T) {
	env := newModEnv(t, 400*time.Millisecond)
	env.settings(modG1, model.Settings{
		ChatID: modG1, KeywordEnabled: true, Keywords: []string{"禁词甲"},
		AdEnabled: true, NicknameEnabled: true, BioEnabled: true, MessageCheckEnabled: true,
	})
	env.say(modG1, modUser, "成员", "早上好", 1101)
	env.mustNotPunish()
	env.mustLog(modG1, "keyword", "allowed", "local-jev-stub", "live_model=false", "elapsed_ms=")
	env.mustElapsedUnder(modG1, "keyword", 400)
}

func TestIssue3BannedWordHitsOnlyTheConfiguredGroup(t *testing.T) {
	env := newModEnv(t, 400*time.Millisecond)
	env.settings(modG1, model.Settings{ChatID: modG1, KeywordEnabled: true, Keywords: []string{"禁词甲"}})
	env.settings(modG2, model.Settings{ChatID: modG2, KeywordEnabled: true, Keywords: []string{"禁词乙"}})

	env.say(modG1, modUser, "成员", "这里有禁词甲", 1201)
	env.mustPunish("deleteMessage", modG1, 0, 1201)
	env.mustNotPunishChat(modG2)
	env.mustSeen(jev.Request{Kind: "keyword", Text: "这里有禁词甲", ChatID: modG1, UserID: modUser})

	env.reset()
	env.say(modG2, modUser, "成员", "这里有禁词甲", 1202)
	env.mustNotPunish()
	env.mustSeen(jev.Request{Kind: "keyword", Text: "这里有禁词甲", ChatID: modG2, UserID: modUser})

	env.reset()
	env.say(modG2, modUser, "成员", "这里有禁词乙", 1203)
	env.mustPunish("deleteMessage", modG2, 0, 1203)
	env.mustNotPunishChat(modG1)
}

func TestIssue3AdSpamHitsOnlyTheEnabledGroup(t *testing.T) {
	env := newModEnv(t, 400*time.Millisecond)
	env.stub.SetRules([]jev.Rule{{Kind: "ad", Contains: "垃圾广告AD", Action: "delete"}})
	env.settings(modG1, model.Settings{ChatID: modG1, AdEnabled: false, KeywordEnabled: false})
	env.settings(modG2, model.Settings{ChatID: modG2, AdEnabled: true})

	env.say(modG1, modUser, "成员", "请看垃圾广告AD", 1301)
	env.mustNotPunish()

	env.reset()
	env.say(modG2, modUser, "成员", "请看垃圾广告AD", 1302)
	env.mustPunish("deleteMessage", modG2, 0, 1302)
	env.mustNotPunishChat(modG1)
	env.mustLog(modG2, "ad", "verdict_delete", "local-jev-stub", "live_model=false", "elapsed_ms=")
}

func TestIssue3EmptyKeywordListDoesNotAskOrPunish(t *testing.T) {
	env := newModEnv(t, 400*time.Millisecond)
	env.stub.SetRules([]jev.Rule{{Kind: "keyword", Contains: "禁词甲", Action: "delete"}})
	env.settings(modG1, model.Settings{ChatID: modG1, KeywordEnabled: true, Keywords: nil})
	before := len(env.stub.Seen())
	env.say(modG1, modUser, "成员", "禁词甲出现了", 1401)
	env.mustNotPunish()
	if got := len(env.stub.Seen()); got != before {
		t.Fatalf("empty keyword list still called the judge: %d", got-before)
	}
	env.mustLog(modG1, "keyword", "skipped_missing")
}

func TestIssue3AdminSpeechIsNotPunished(t *testing.T) {
	env := newModEnv(t, 400*time.Millisecond)
	env.settings(modG1, model.Settings{ChatID: modG1, KeywordEnabled: true, Keywords: []string{"禁词甲"}, AdEnabled: true})
	env.stub.SetRules([]jev.Rule{{Kind: "ad", Contains: "垃圾广告AD", Action: "delete"}})
	env.tg.put(modG1, tg.ChatMember{Status: "administrator", User: tg.User{ID: modUser, FirstName: "管理"}, CanManageChat: true})
	env.say(modG1, modUser, "管理", "禁词甲 垃圾广告AD", 1501)
	env.mustNotPunish()
}

func TestIssue3SpeechMuteSuggestionTargetsTheSpeaker(t *testing.T) {
	env := newModEnv(t, 400*time.Millisecond)
	env.settings(modG1, model.Settings{ChatID: modG1, MessageCheckEnabled: true})
	env.settings(modG2, model.Settings{ChatID: modG2, MessageCheckEnabled: true})
	env.stub.SetRules([]jev.Rule{{Kind: "mute_decision", Contains: "请禁言", Action: "mute"}})
	env.say(modG1, modUser, "成员", "这句话请禁言", 1601)
	env.mustPunish("restrictChatMember", modG1, modUser, 0)
	env.mustMuted(modG1, modUser)
	env.mustPunish("deleteMessage", modG1, 0, 1601)
	env.mustNotPunishChat(modG2)
}

func TestIssue3MissingBioIsNotPunished(t *testing.T) {
	env := newModEnv(t, 400*time.Millisecond)
	env.settings(modG1, model.Settings{ChatID: modG1, BioEnabled: true, NicknameEnabled: false})
	env.stub.SetRules([]jev.Rule{{Kind: "bio", Contains: "广告简介", Action: "mute"}})

	env.join(modG1, 4201, "没有简介")
	env.mustNotPunish()
	env.mustLog(modG1, "bio", "skipped_missing")

	env.reset()
	env.tg.bioErr[4202] = true
	env.join(modG1, 4202, "接口失败")
	env.mustNotPunish()
	env.mustLog(modG1, "bio", "skipped_missing")
}

func TestIssue3BioAndNicknamePunishOnlyThatChat(t *testing.T) {
	env := newModEnv(t, 400*time.Millisecond)
	env.stub.SetRules([]jev.Rule{
		{Kind: "nickname", Contains: "坏名字", Action: "mute"},
		{Kind: "bio", Contains: "广告简介", Action: "mute"},
	})
	env.settings(modG1, model.Settings{ChatID: modG1, NicknameEnabled: true})
	env.settings(modG2, model.Settings{ChatID: modG2, NicknameEnabled: false, BioEnabled: false})

	env.member(modG1, 4301, "坏名字")
	env.join(modG1, 4301, "坏名字")
	env.mustMuted(modG1, 4301)
	env.mustNotPunishChat(modG2)

	env.reset()
	env.join(modG2, 4301, "坏名字")
	env.mustNotPunish()

	env.reset()
	env.settings(modG1, model.Settings{ChatID: modG1, NicknameEnabled: false, BioEnabled: true})
	env.tg.bios[4303] = "个人广告简介"
	env.member(modG1, 4303, "有简介")
	env.join(modG1, 4303, "有简介")
	env.mustMuted(modG1, 4303)
	env.mustNotPunishChat(modG2)
}

func TestIssue3TimeoutDoesNotPunishAndStaysBounded(t *testing.T) {
	env := newModEnv(t, 80*time.Millisecond)
	env.stub.SetMode("hang")
	env.settings(modG1, model.Settings{ChatID: modG1, KeywordEnabled: true, Keywords: []string{"禁词甲"}})
	start := time.Now()
	env.say(modG1, modUser, "成员", "禁词甲", 1701)
	waited := time.Since(start)
	if waited > time.Second {
		t.Fatalf("judge wait %s exceeded the limit", waited)
	}
	env.mustNotPunish()
	env.mustLog(modG1, "keyword", "skipped_unavailable", "elapsed_ms=")
	env.mustElapsedBetween(modG1, "keyword", 40, 700)
}

func TestIssue3UnknownResponseDoesNotPunish(t *testing.T) {
	env := newModEnv(t, 400*time.Millisecond)
	env.stub.SetMode("unknown")
	env.settings(modG1, model.Settings{ChatID: modG1, AdEnabled: true})
	env.stub.SetRules([]jev.Rule{{Kind: "ad", Contains: "垃圾广告AD", Action: "delete"}})
	env.say(modG1, modUser, "成员", "垃圾广告AD", 1801)
	env.mustNotPunish()
	env.mustLog(modG1, "ad", "skipped_unavailable", "local-jev-stub", "live_model=false", "elapsed_ms=")
}

func TestIssue3StubClaimingLiveModelDoesNotPunish(t *testing.T) {
	env := newModEnv(t, 400*time.Millisecond)
	env.stub.SetMode("pretend-live")
	env.settings(modG1, model.Settings{ChatID: modG1, KeywordEnabled: true, Keywords: []string{"禁词甲"}})
	env.say(modG1, modUser, "成员", "禁词甲", 1802)
	env.mustNotPunish()
	env.mustLog(modG1, "keyword", "skipped_unavailable", "local-jev-stub", "live_model=true")
}

func TestIssue3UpstreamFailureDoesNotPunish(t *testing.T) {
	env := newModEnv(t, 400*time.Millisecond)
	env.stub.SetMode("500")
	env.settings(modG1, model.Settings{ChatID: modG1, AdEnabled: true})
	env.say(modG1, modUser, "成员", "垃圾广告AD", 1803)
	env.mustNotPunish()
	env.mustLog(modG1, "ad", "skipped_unavailable", "local-jev-stub", "live_model=false", "elapsed_ms=")
}

func TestIssue3ChannelDoesNotConvertMuteIntoABan(t *testing.T) {
	env := newModEnv(t, 400*time.Millisecond)
	env.stub.SetRules([]jev.Rule{{Kind: "ad", Contains: "频道禁言货", Action: "mute"}})
	env.settings(modChannel, model.Settings{ChatID: modChannel, AdEnabled: true})
	env.svc.HandleUpdate(context.Background(), tg.Update{ChannelPost: &tg.Message{
		MessageID: 1901, Chat: tg.Chat{ID: modChannel, Type: "channel", Title: "频道"}, Text: "频道禁言货",
	}})
	env.mustNotPunish()
	env.mustLog(modChannel, "channel", "skipped_not_applicable")
}

func TestIssue3AutoMuteRefusesUnknownAdminAndBot(t *testing.T) {
	env := newModEnv(t, 400*time.Millisecond)
	env.settings(modG1, model.Settings{ChatID: modG1, MessageCheckEnabled: true})
	env.stub.SetRules([]jev.Rule{{Kind: "mute_decision", Contains: "请禁言", Action: "mute"}})

	env.tg.push(modUser,
		modReply{member: tg.ChatMember{Status: "member", User: tg.User{ID: modUser, FirstName: "成员"}}},
		modReply{err: errMod("missing")},
	)
	env.say(modG1, modUser, "成员", "这句话请禁言", 2001)
	env.mustNotPunish()
	env.mustLog(modG1, "mute", "skipped_unavailable", "无法确认目标成员")

	env.reset()
	env.tg.push(modUser,
		modReply{member: tg.ChatMember{Status: "member", User: tg.User{ID: modUser, FirstName: "成员"}}},
		modReply{member: tg.ChatMember{Status: "administrator", User: tg.User{ID: modUser, FirstName: "成员"}, CanManageChat: true}},
	)
	env.say(modG1, modUser, "成员", "这句话请禁言", 2002)
	env.mustNotPunish()
	env.mustLog(modG1, "mute", "skipped_unavailable", "不能对管理员执行")

	env.reset()
	env.tg.push(modBot, modReply{member: tg.ChatMember{Status: "member", User: tg.User{ID: modBot, IsBot: true, FirstName: "群管"}}})
	env.say(modG1, modBot, "群管", "这句话请禁言", 2003)
	env.mustNotPunish()
	env.mustLog(modG1, "mute", "skipped_unavailable", "不能对机器人执行")
	env.mustNotPunishChat(modG2)
}

func TestIssue3AutoMuteIsTimedAndDoesNotSwapOnFailure(t *testing.T) {
	env := newModEnv(t, 400*time.Millisecond)
	env.settings(modG1, model.Settings{ChatID: modG1, MessageCheckEnabled: true})
	env.stub.SetRules([]jev.Rule{{Kind: "mute_decision", Contains: "请禁言", Action: "mute"}})
	env.say(modG1, modUser, "成员", "这句话请禁言", 2101)
	env.mustMuted(modG1, modUser)
	env.mustUntilNear(modG1, modUser, 60*time.Minute)
	env.mustPunish("deleteMessage", modG1, 0, 2101)
	for _, c := range env.tg.punishCalls() {
		if c.Method == "banChatMember" {
			t.Fatal("timed mute also banned")
		}
	}

	env.reset()
	env.tg.put(modG1, tg.ChatMember{
		Status: "administrator", User: tg.User{ID: modBot, IsBot: true, FirstName: "群管"},
		CanManageChat: true, CanDeleteMessages: true,
	})
	env.say(modG1, modUser, "成员", "这句话请禁言", 2102)
	env.mustNotPunish()
	env.mustLog(modG1, "mute", "skipped_no_bot_permission")

	env.reset()
	env.tg.put(modG1, tg.ChatMember{
		Status: "administrator", User: tg.User{ID: modBot, IsBot: true, FirstName: "群管"},
		CanManageChat: true, CanDeleteMessages: true, CanRestrictMembers: true,
	})
	env.tg.failRestrict = true
	env.say(modG1, modUser, "成员", "这句话请禁言", 2103)
	for _, c := range env.tg.snapshot() {
		if c.Method == "banChatMember" || c.Method == "deleteMessage" || c.Method == "unbanChatMember" {
			t.Fatalf("failed mute used another punishment: %+v", c)
		}
	}
	env.mustLog(modG1, "mute", "skipped_api", "禁言接口失败，没有改用其他处罚")
	newest := env.st.Logs(modG1, 5)
	if len(newest) == 0 || newest[0].Outcome == "punished_mute" {
		t.Fatalf("failed mute was logged as punished: %+v", newest)
	}
}

func TestIssue3AutoKickRecordsUnbanFailure(t *testing.T) {
	env := newModEnv(t, 400*time.Millisecond)
	env.settings(modG1, model.Settings{ChatID: modG1, MessageCheckEnabled: true})
	env.stub.SetRules([]jev.Rule{{Kind: "mute_decision", Contains: "请踢出", Action: "kick"}})

	env.tg.failBan = true
	env.say(modG1, modUser, "成员", "请踢出", 2201)
	env.mustCall("banChatMember", modG1, modUser)
	for _, c := range env.tg.snapshot() {
		if c.Method == "unbanChatMember" || c.Method == "restrictChatMember" || c.Method == "deleteMessage" {
			t.Fatalf("failed ban continued: %+v", c)
		}
	}
	env.mustLog(modG1, "kick", "skipped_api", "踢出接口失败，没有改用其他处罚")

	env.reset()
	env.tg.failUnban = true
	env.say(modG1, modUser, "成员", "请踢出", 2202)
	env.mustCall("banChatMember", modG1, modUser)
	env.mustCall("unbanChatMember", modG1, modUser)
	deleted := false
	for _, c := range env.tg.snapshot() {
		if c.Method == "restrictChatMember" {
			t.Fatalf("unban failure swapped punishment: %+v", c)
		}
		if c.Method == "deleteMessage" && c.ChatID == modG1 && c.MsgID == 2202 {
			deleted = true
		}
	}
	if !deleted {
		t.Fatal("unban failure must still delete the punished member's message")
	}
	env.mustLog(modG1, "kick", "punished_kick", "解除封禁失败")
	env.mustNotPunishChat(modG2)
}

type modEnv struct {
	t     *testing.T
	svc   *core.Service
	st    *store.Store
	tg    *modTG
	stub  *jev.Stub
	judge *jev.Client
}

func newModEnv(t *testing.T, timeout time.Duration) *modEnv {
	t.Helper()
	dir := t.TempDir()
	st, err := store.Open(filepath.Join(dir, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	fake := newModTG()
	for _, id := range []int64{modG1, modG2, modChannel} {
		fake.put(id, tg.ChatMember{
			Status: "administrator", User: tg.User{ID: modBot, IsBot: true, FirstName: "群管"},
			CanManageChat: true, CanDeleteMessages: true, CanRestrictMembers: true,
		})
		fake.put(id, tg.ChatMember{Status: "member", User: tg.User{ID: modUser, FirstName: "成员"}})
	}
	stub := jev.NewStub()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: stub.Handler()}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = srv.Shutdown(ctx)
	})
	judge := jev.New("http://"+ln.Addr().String(), "local-test", "jev-guard", timeout)
	svc, err := core.New(st, fake, judge, core.Options{Token: "910000003:LOCAL", OwnerID: 7000000001})
	if err != nil {
		t.Fatal(err)
	}
	seed := func(id int64, typ, title string) {
		if err := st.UpsertChat(model.Chat{
			ID: id, Type: typ, Title: title, BotStatus: "administrator",
			BotPerms: model.AdminFlags{CanManageChat: true, CanDeleteMessages: true, CanRestrictMembers: true},
		}); err != nil {
			t.Fatal(err)
		}
	}
	seed(modG1, "supergroup", "甲群")
	seed(modG2, "supergroup", "乙群")
	seed(modChannel, "channel", "频道")
	return &modEnv{t: t, svc: svc, st: st, tg: fake, stub: stub, judge: judge}
}

func (e *modEnv) settings(chat int64, st model.Settings) {
	e.t.Helper()
	base := model.DefaultSettings(chat)
	base.KeywordEnabled = st.KeywordEnabled
	base.Keywords = append([]string(nil), st.Keywords...)
	base.AdEnabled = st.AdEnabled
	base.NicknameEnabled = st.NicknameEnabled
	base.BioEnabled = st.BioEnabled
	base.MessageCheckEnabled = st.MessageCheckEnabled
	base.ModerationRules = append([]model.ModerationRule(nil), st.ModerationRules...)
	if err := e.st.PutSettings(base); err != nil {
		e.t.Fatal(err)
	}
}

func (e *modEnv) say(chat, user int64, name, text string, msgID int) {
	e.t.Helper()
	e.svc.HandleUpdate(context.Background(), tg.Update{Message: &tg.Message{
		MessageID: msgID,
		From:      &tg.User{ID: user, FirstName: name},
		Chat:      tg.Chat{ID: chat, Type: "supergroup", Title: "群"},
		Text:      text,
	}})
}

func (e *modEnv) member(chat, user int64, name string) {
	e.tg.put(chat, tg.ChatMember{Status: "member", User: tg.User{ID: user, FirstName: name}})
}

func (e *modEnv) join(chat, user int64, name string) {
	e.t.Helper()
	e.svc.HandleUpdate(context.Background(), tg.Update{ChatMember: &tg.ChatMemberUpdated{
		Chat:          tg.Chat{ID: chat, Type: "supergroup", Title: "群"},
		From:          tg.User{ID: user, FirstName: name},
		OldChatMember: tg.ChatMember{Status: "left", User: tg.User{ID: user, FirstName: name}},
		NewChatMember: tg.ChatMember{Status: "member", User: tg.User{ID: user, FirstName: name}},
	}})
}

func (e *modEnv) reset() {
	e.tg.reset()
	e.stub.ResetSeen()
}

func (e *modEnv) mustNotPunish() {
	e.t.Helper()
	if calls := e.tg.punishCalls(); len(calls) != 0 {
		e.t.Fatalf("punished: %+v", calls)
	}
}

func (e *modEnv) mustNotPunishChat(chat int64) {
	e.t.Helper()
	for _, c := range e.tg.punishCalls() {
		if c.ChatID == chat {
			e.t.Fatalf("punished chat %d: %+v", chat, c)
		}
	}
}

func (e *modEnv) mustPunish(method string, chat, user int64, msg int) {
	e.t.Helper()
	for _, c := range e.tg.punishCalls() {
		if c.Method != method || c.ChatID != chat {
			continue
		}
		if method == "deleteMessage" && c.MsgID == msg {
			return
		}
		if method != "deleteMessage" && c.UserID == user {
			return
		}
	}
	e.t.Fatalf("missing %s chat=%d user=%d msg=%d in %+v", method, chat, user, msg, e.tg.punishCalls())
}

func (e *modEnv) mustCall(method string, chat, user int64) {
	e.t.Helper()
	for _, c := range e.tg.snapshot() {
		if c.Method == method && c.ChatID == chat && c.UserID == user {
			return
		}
	}
	e.t.Fatalf("missing %s chat=%d user=%d in %+v", method, chat, user, e.tg.snapshot())
}

func (e *modEnv) mustUntilNear(chat, user int64, d time.Duration) {
	e.t.Helper()
	want := time.Now().Add(d).Unix()
	for _, c := range e.tg.snapshot() {
		if c.Method == "restrictChatMember" && c.ChatID == chat && c.UserID == user {
			if c.Until == 0 {
				e.t.Fatal("mute has no expiry")
			}
			delta := c.Until - want
			if delta < -30 || delta > 30 {
				e.t.Fatalf("until %d is not within 30s of %s", c.Until, d)
			}
			return
		}
	}
	e.t.Fatalf("user %d was not muted in %d", user, chat)
}

func (e *modEnv) mustMuted(chat, user int64) {
	e.t.Helper()
	for _, c := range e.tg.snapshot() {
		if c.Method == "restrictChatMember" && c.ChatID == chat && c.UserID == user {
			if c.CanSend {
				e.t.Fatalf("restrict still allows sending: %+v", c)
			}
			return
		}
	}
	e.t.Fatalf("user %d was not muted in %d: %+v", user, chat, e.tg.snapshot())
}

func (e *modEnv) mustSeen(want jev.Request) {
	e.t.Helper()
	for _, got := range e.stub.Seen() {
		if got.Kind == want.Kind && got.Text == want.Text && got.ChatID == want.ChatID && got.UserID == want.UserID {
			return
		}
	}
	e.t.Fatalf("judge was not asked %+v; seen %+v", want, e.stub.Seen())
}

func (e *modEnv) mustLog(chat int64, kind, outcome string, parts ...string) {
	e.t.Helper()
	for _, l := range e.st.Logs(chat, 40) {
		if l.Kind != kind || l.Outcome != outcome {
			continue
		}
		ok := true
		for _, p := range parts {
			if !strings.Contains(l.Detail, p) {
				ok = false
				break
			}
		}
		if ok {
			return
		}
	}
	e.t.Fatalf("missing log %s/%s %v in %+v", kind, outcome, parts, e.st.Logs(chat, 40))
}

func (e *modEnv) mustElapsedUnder(chat int64, kind string, maxMS int) {
	e.t.Helper()
	e.mustElapsedBetween(chat, kind, 0, maxMS)
}

func (e *modEnv) mustElapsedBetween(chat int64, kind string, minMS, maxMS int) {
	e.t.Helper()
	for _, l := range e.st.Logs(chat, 40) {
		if l.Kind != kind || !strings.Contains(l.Detail, "elapsed_ms=") {
			continue
		}
		ms := elapsedMS(l.Detail)
		if ms < minMS || ms > maxMS {
			e.t.Fatalf("elapsed_ms=%d want %d..%d in %s", ms, minMS, maxMS, l.Detail)
		}
		return
	}
	e.t.Fatalf("no elapsed_ms on %s logs %+v", kind, e.st.Logs(chat, 40))
}

func elapsedMS(detail string) int {
	const key = "elapsed_ms="
	i := strings.LastIndex(detail, key)
	if i < 0 {
		return -1
	}
	n := 0
	for _, r := range detail[i+len(key):] {
		if r < '0' || r > '9' {
			break
		}
		n = n*10 + int(r-'0')
	}
	return n
}

type modCall struct {
	Method  string
	ChatID  int64
	UserID  int64
	MsgID   int
	CanSend bool
	Until   int64
}

type modReply struct {
	member tg.ChatMember
	err    error
}

type modTG struct {
	members      map[int64]map[int64]tg.ChatMember
	bios         map[int64]string
	bioErr       map[int64]bool
	calls        []modCall
	queue        map[int64][]modReply
	failRestrict bool
	failBan      bool
	failUnban    bool
}

func newModTG() *modTG {
	return &modTG{
		members: map[int64]map[int64]tg.ChatMember{},
		bios:    map[int64]string{},
		bioErr:  map[int64]bool{},
	}
}

func (f *modTG) put(chat int64, m tg.ChatMember) {
	if f.members[chat] == nil {
		f.members[chat] = map[int64]tg.ChatMember{}
	}
	f.members[chat][m.User.ID] = m
}

func (f *modTG) push(user int64, replies ...modReply) {
	if f.queue == nil {
		f.queue = map[int64][]modReply{}
	}
	f.queue[user] = append(f.queue[user], replies...)
}

func (f *modTG) reset() {
	f.calls = nil
	f.queue = nil
	f.failRestrict = false
	f.failBan = false
	f.failUnban = false
}

func (f *modTG) snapshot() []modCall { return append([]modCall(nil), f.calls...) }

func (f *modTG) punishCalls() []modCall {
	var out []modCall
	for _, c := range f.calls {
		switch c.Method {
		case "deleteMessage", "restrictChatMember", "banChatMember":
			out = append(out, c)
		}
	}
	return out
}

func (f *modTG) rec(c modCall) { f.calls = append(f.calls, c) }

func (f *modTG) GetMe(context.Context) (tg.User, error) {
	return tg.User{ID: modBot, IsBot: true, FirstName: "群管"}, nil
}

func (f *modTG) GetChat(_ context.Context, id int64) (tg.Chat, error) {
	if f.bioErr[id] {
		return tg.Chat{}, errMod("bio unavailable")
	}
	return tg.Chat{ID: id, Bio: f.bios[id]}, nil
}

func (f *modTG) GetChatMember(_ context.Context, chatID, userID int64) (tg.ChatMember, error) {
	if q := f.queue[userID]; len(q) > 0 {
		step := q[0]
		f.queue[userID] = q[1:]
		return step.member, step.err
	}
	chat, ok := f.members[chatID]
	if !ok {
		return tg.ChatMember{}, errMod("chat not found")
	}
	m, ok := chat[userID]
	if !ok {
		return tg.ChatMember{}, errMod("user not found")
	}
	return m, nil
}

func (f *modTG) GetChatAdministrators(context.Context, int64) ([]tg.ChatMember, error) {
	return nil, nil
}

func (f *modTG) SendMessage(context.Context, int64, string, *tg.InlineKeyboard) (tg.Message, error) {
	return tg.Message{MessageID: 1}, nil
}

func (f *modTG) EditMessageText(context.Context, int64, int, string, *tg.InlineKeyboard) (tg.Message, error) {
	return tg.Message{MessageID: 1}, nil
}

func (f *modTG) AnswerCallbackQuery(context.Context, string, string, bool) error { return nil }

func (f *modTG) SendPhoto(context.Context, int64, []byte, string, *tg.InlineKeyboard) (tg.Message, error) {
	return tg.Message{MessageID: 1}, nil
}

func (f *modTG) RestrictChatMember(_ context.Context, chatID, userID int64, perms model.Permissions, until int64) error {
	f.rec(modCall{Method: "restrictChatMember", ChatID: chatID, UserID: userID, CanSend: perms.CanSendMessages, Until: until})
	if f.failRestrict {
		return errMod("restrict failed")
	}
	return nil
}

func (f *modTG) LiftChatMemberRestrictions(_ context.Context, chatID, userID int64) error {
	f.rec(modCall{Method: "liftChatMemberRestrictions", ChatID: chatID, UserID: userID})
	return nil
}

func (f *modTG) BanChatMember(_ context.Context, chatID, userID int64) error {
	f.rec(modCall{Method: "banChatMember", ChatID: chatID, UserID: userID})
	if f.failBan {
		return errMod("ban failed")
	}
	return nil
}

func (f *modTG) UnbanChatMember(_ context.Context, chatID, userID int64) error {
	f.rec(modCall{Method: "unbanChatMember", ChatID: chatID, UserID: userID})
	if f.failUnban {
		return errMod("unban failed")
	}
	return nil
}

func (f *modTG) DeleteMessage(_ context.Context, chatID int64, messageID int) error {
	f.rec(modCall{Method: "deleteMessage", ChatID: chatID, MsgID: messageID})
	return nil
}

func (f *modTG) SetChatPermissions(context.Context, int64, model.Permissions) error { return nil }

func (f *modTG) GetUpdates(context.Context, int64, int) ([]tg.Update, error) { return nil, nil }

type errMod string

func (e errMod) Error() string { return string(e) }

var _ tg.API = (*modTG)(nil)
