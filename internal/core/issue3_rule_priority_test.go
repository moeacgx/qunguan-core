package core_test

import (
	"context"
	"testing"
	"time"

	"qunguan/internal/jev"
	"qunguan/internal/model"
	"qunguan/internal/tg"
)

// Rule-priority engine integration tests

func TestRulePriorityDirectKeywordMatchesWithoutJEV(t *testing.T) {
	env := newModEnv(t, 400*time.Millisecond)
	env.settings(modG1, model.Settings{
		ChatID:              modG1,
		MessageCheckEnabled: true,
		ModerationRules: []model.ModerationRule{
			{ID: "kw1", Kind: "keyword", Pattern: "禁词甲", Scope: "message", Mode: "direct", Action: "delete"},
		},
	})

	// Should match and delete without calling JEV
	before := len(env.stub.Seen())
	env.say(modG1, modUser, "成员", "这里有禁词甲", 3001)
	after := len(env.stub.Seen())

	if after != before {
		t.Errorf("direct rule called JEV: %d calls", after-before)
	}
	env.mustPunish("deleteMessage", modG1, 0, 3001)
	env.mustLog(modG1, "rule_match", "verdict_delete", "rule_id=kw1", "source=direct")
}

func TestRulePriorityReviewModeCallsJEV(t *testing.T) {
	env := newModEnv(t, 400*time.Millisecond)
	env.stub.SetRules([]jev.Rule{{Kind: "mute_decision", Contains: "可疑", Action: "mute"}})
	env.settings(modG1, model.Settings{
		ChatID:              modG1,
		MessageCheckEnabled: true,
		ModerationRules: []model.ModerationRule{
			{ID: "sus1", Kind: "keyword", Pattern: "可疑", Scope: "message", Mode: "review", Action: ""},
		},
	})

	before := len(env.stub.Seen())
	env.say(modG1, modUser, "成员", "这是可疑内容", 3002)
	after := len(env.stub.Seen())

	if after == before {
		t.Fatal("review mode did not call JEV")
	}
	env.mustMuted(modG1, modUser)
	env.mustLog(modG1, "mute_decision", "verdict_mute", "source=semantic_review")
}

func TestRulePriorityLegacyKeywordsUseReviewMode(t *testing.T) {
	env := newModEnv(t, 400*time.Millisecond)
	env.stub.SetRules([]jev.Rule{{Kind: "keyword", Contains: "旧禁词", Action: "delete"}})
	env.settings(modG1, model.Settings{
		ChatID:         modG1,
		KeywordEnabled: true,
		Keywords:       []string{"旧禁词"},
	})

	// Legacy keywords should trigger review, not direct punishment
	before := len(env.stub.Seen())
	env.say(modG1, modUser, "成员", "旧禁词出现", 3003)
	after := len(env.stub.Seen())

	if after == before {
		t.Fatal("legacy keyword did not call JEV")
	}
	env.mustPunish("deleteMessage", modG1, 0, 3003)
	env.mustLog(modG1, "keyword", "verdict_delete", "source=semantic_review")
}

func TestRulePriorityDirectBeforeReview(t *testing.T) {
	env := newModEnv(t, 400*time.Millisecond)
	env.stub.SetRules([]jev.Rule{{Kind: "keyword", Contains: "双重", Action: "kick"}})
	env.settings(modG1, model.Settings{
		ChatID:              modG1,
		MessageCheckEnabled: true,
		ModerationRules: []model.ModerationRule{
			{ID: "dir1", Kind: "keyword", Pattern: "双重", Scope: "message", Mode: "direct", Action: "delete"},
			{ID: "rev1", Kind: "keyword", Pattern: "双重", Scope: "message", Mode: "review", Action: ""},
		},
	})

	// Direct rule should execute immediately, semantic review should not run
	before := len(env.stub.Seen())
	env.say(modG1, modUser, "成员", "双重匹配", 3004)
	after := len(env.stub.Seen())

	if after != before {
		t.Error("direct rule still called JEV despite immediate match")
	}
	env.mustPunish("deleteMessage", modG1, 0, 3004)
	env.mustLog(modG1, "rule_match", "verdict_delete", "rule_id=dir1")

	// Should not see kick action from review mode
	for _, c := range env.tg.punishCalls() {
		if c.Method == "banChatMember" {
			t.Error("review mode kick was executed despite direct match")
		}
	}
}

func TestRulePriorityFirstDirectRuleWins(t *testing.T) {
	env := newModEnv(t, 400*time.Millisecond)
	env.settings(modG1, model.Settings{
		ChatID:              modG1,
		MessageCheckEnabled: true,
		ModerationRules: []model.ModerationRule{
			{ID: "first", Kind: "keyword", Pattern: "违规", Scope: "message", Mode: "direct", Action: "delete"},
			{ID: "second", Kind: "keyword", Pattern: "违规", Scope: "message", Mode: "direct", Action: "kick"},
		},
	})

	env.say(modG1, modUser, "成员", "违规内容", 3005)
	env.mustPunish("deleteMessage", modG1, 0, 3005)
	env.mustLog(modG1, "rule_match", "verdict_delete", "rule_id=first")

	for _, c := range env.tg.punishCalls() {
		if c.Method == "banChatMember" {
			t.Error("second direct rule was executed")
		}
	}
}

func TestRulePriorityDomainBoundaryMatching(t *testing.T) {
	env := newModEnv(t, 400*time.Millisecond)
	env.settings(modG1, model.Settings{
		ChatID:              modG1,
		MessageCheckEnabled: true,
		ModerationRules: []model.ModerationRule{
			{ID: "dom1", Kind: "domain", Pattern: "evil.com", Scope: "message", Mode: "direct", Action: "delete"},
		},
	})

	env.say(modG1, modUser, "成员", "访问 http://evil.com/page", 3006)
	env.mustPunish("deleteMessage", modG1, 0, 3006)

	env.reset()
	env.say(modG1, modUser, "成员", "notevil.com 是正常域名", 3007)
	env.mustNotPunish()
}

func TestRulePriorityScopeIsolation(t *testing.T) {
	env := newModEnv(t, 400*time.Millisecond)
	env.settings(modG1, model.Settings{
		ChatID:              modG1,
		NicknameEnabled:     true,
		MessageCheckEnabled: true,
		ModerationRules: []model.ModerationRule{
			{ID: "nick1", Kind: "keyword", Pattern: "坏昵称", Scope: "nickname", Mode: "direct", Action: "mute"},
			{ID: "msg1", Kind: "keyword", Pattern: "坏消息", Scope: "message", Mode: "direct", Action: "delete"},
		},
	})

	// Message with nickname pattern should not trigger nickname rule
	env.say(modG1, modUser, "成员", "坏昵称出现在消息", 3008)
	env.mustNotPunish()

	// Nickname with message pattern should not trigger message rule
	env.reset()
	env.member(modG1, 4401, "坏消息")
	env.join(modG1, 4401, "坏消息")
	env.mustNotPunish()

	// Correct scope matches
	env.reset()
	env.say(modG1, modUser, "成员", "坏消息出现", 3009)
	env.mustPunish("deleteMessage", modG1, 0, 3009)

	env.reset()
	env.member(modG1, 4402, "坏昵称")
	env.join(modG1, 4402, "坏昵称")
	env.mustMuted(modG1, 4402)
}

func TestRulePriorityProfileDeleteSkipped(t *testing.T) {
	env := newModEnv(t, 400*time.Millisecond)
	env.settings(modG1, model.Settings{
		ChatID:          modG1,
		NicknameEnabled: true,
		ModerationRules: []model.ModerationRule{
			{ID: "nick_del", Kind: "keyword", Pattern: "删除昵称", Scope: "nickname", Mode: "direct", Action: "delete"},
		},
	})

	env.member(modG1, 4403, "删除昵称")
	env.join(modG1, 4403, "删除昵称")

	// Should skip because delete is not applicable to profiles
	env.mustNotPunish()
	env.mustLog(modG1, "nickname", "skipped_not_applicable", "rule_id=nick_del")
}

func TestRulePriorityJEVTimeoutDoesNotPunish(t *testing.T) {
	env := newModEnv(t, 80*time.Millisecond)
	env.stub.SetMode("hang")
	env.settings(modG1, model.Settings{
		ChatID:              modG1,
		MessageCheckEnabled: true,
		ModerationRules: []model.ModerationRule{
			{ID: "rev1", Kind: "keyword", Pattern: "超时", Scope: "message", Mode: "review", Action: ""},
		},
	})

	start := time.Now()
	env.say(modG1, modUser, "成员", "超时内容", 3010)
	waited := time.Since(start)

	if waited > time.Second {
		t.Fatalf("JEV wait %s exceeded limit", waited)
	}
	env.mustNotPunish()
	env.mustLog(modG1, "mute_decision", "skipped_unavailable")
}

func TestRulePriorityNoRulesNoJEVCalls(t *testing.T) {
	env := newModEnv(t, 400*time.Millisecond)
	env.settings(modG1, model.Settings{
		ChatID:          modG1,
		ModerationRules: []model.ModerationRule{},
	})

	before := len(env.stub.Seen())
	env.say(modG1, modUser, "成员", "正常消息", 3011)
	after := len(env.stub.Seen())

	if after != before {
		t.Errorf("no rules still called JEV: %d calls", after-before)
	}
	env.mustNotPunish()
}

func TestRulePriorityChannelRestrictions(t *testing.T) {
	env := newModEnv(t, 400*time.Millisecond)
	env.settings(modChannel, model.Settings{
		ChatID:              modChannel,
		MessageCheckEnabled: true,
		ModerationRules: []model.ModerationRule{
			{ID: "ch1", Kind: "keyword", Pattern: "频道禁言", Scope: "message", Mode: "direct", Action: "mute"},
			{ID: "ch2", Kind: "keyword", Pattern: "频道删除", Scope: "message", Mode: "direct", Action: "delete"},
		},
	})

	// Mute/kick on channel should be skipped
	env.svc.HandleUpdate(context.Background(), tg.Update{ChannelPost: &tg.Message{
		MessageID: 3012, Chat: tg.Chat{ID: modChannel, Type: "channel", Title: "频道"}, Text: "频道禁言",
	}})
	env.mustNotPunish()
	env.mustLog(modChannel, "channel", "skipped_not_applicable")

	// Delete on channel should work
	env.reset()
	env.svc.HandleUpdate(context.Background(), tg.Update{ChannelPost: &tg.Message{
		MessageID: 3013, Chat: tg.Chat{ID: modChannel, Type: "channel", Title: "频道"}, Text: "频道删除",
	}})
	env.mustPunish("deleteMessage", modChannel, 0, 3013)
}
