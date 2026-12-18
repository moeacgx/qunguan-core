package ruleengine_test

import (
	"testing"

	"qunguan/internal/model"
	"qunguan/internal/ruleengine"
)

func TestEngineKeywordMatch(t *testing.T) {
	rules := []model.ModerationRule{
		{ID: "kw1", Kind: "keyword", Pattern: "禁词甲", Scope: "message", Mode: "direct", Action: "delete"},
	}
	e := ruleengine.New(rules)

	tests := []struct {
		text  string
		match bool
	}{
		{"这里有禁词甲", true},
		{"禁词甲在开头", true},
		{"结尾禁词甲", true},
		{"正常文本", false},
		{"禁词乙", false},
	}

	for _, tt := range tests {
		result := e.Match(tt.text, "message")
		if tt.match && result.Matched == nil {
			t.Errorf("Match(%q) = nil, want match", tt.text)
		}
		if !tt.match && result.Matched != nil {
			t.Errorf("Match(%q) = %+v, want nil", tt.text, result.Matched)
		}
	}
}

func TestEngineDomainBoundaryMatch(t *testing.T) {
	rules := []model.ModerationRule{
		{ID: "dom1", Kind: "domain", Pattern: "evil.com", Scope: "message", Mode: "direct", Action: "delete"},
	}
	e := ruleengine.New(rules)

	tests := []struct {
		text  string
		match bool
	}{
		{"访问 http://evil.com", true},
		{"链接 https://evil.com/path?q=1", true},
		{"evil.com/page", true},
		{"https://shop.evil.com:443/sale", true},
		{"https://example.org/evil.com", false},
		{"https://example.org/?next=evil.com", false},
		{"notevil.com", false},
		{"evil.com.fake.site", false},
		{"thisisnotevil.com", false},
		{"正常文本", false},
	}

	for _, tt := range tests {
		result := e.Match(tt.text, "message")
		if tt.match && result.Matched == nil {
			t.Errorf("Match(%q) = nil, want match for evil.com", tt.text)
		}
		if !tt.match && result.Matched != nil {
			t.Errorf("Match(%q) = matched, want nil for evil.com", tt.text)
		}
	}
}

func TestEngineFirstDirectRuleWins(t *testing.T) {
	rules := []model.ModerationRule{
		{ID: "rule1", Kind: "keyword", Pattern: "违规", Scope: "message", Mode: "direct", Action: "delete"},
		{ID: "rule2", Kind: "keyword", Pattern: "违规", Scope: "message", Mode: "direct", Action: "kick"},
		{ID: "rule3", Kind: "keyword", Pattern: "违规", Scope: "message", Mode: "review", Action: ""},
	}
	e := ruleengine.New(rules)

	result := e.Match("这是违规内容", "message")
	if result.Matched == nil {
		t.Fatal("expected match")
	}
	if result.Matched.ID != "rule1" {
		t.Errorf("matched rule ID = %s, want rule1", result.Matched.ID)
	}
	if result.Matched.Action != "delete" {
		t.Errorf("action = %s, want delete", result.Matched.Action)
	}
	if !result.NeedsReview {
		t.Error("NeedsReview = false, want true because rule3 also matched")
	}
}

func TestEngineScopeIsolation(t *testing.T) {
	rules := []model.ModerationRule{
		{ID: "msg1", Kind: "keyword", Pattern: "消息禁词", Scope: "message", Mode: "direct", Action: "delete"},
		{ID: "nick1", Kind: "keyword", Pattern: "昵称禁词", Scope: "nickname", Mode: "direct", Action: "mute"},
		{ID: "bio1", Kind: "keyword", Pattern: "简介禁词", Scope: "bio", Mode: "direct", Action: "kick"},
	}
	e := ruleengine.New(rules)

	tests := []struct {
		text  string
		scope string
		id    string
	}{
		{"这有消息禁词", "message", "msg1"},
		{"这有昵称禁词", "nickname", "nick1"},
		{"这有简介禁词", "bio", "bio1"},
		{"这有消息禁词", "nickname", ""},
		{"这有昵称禁词", "bio", ""},
		{"这有简介禁词", "message", ""},
	}

	for _, tt := range tests {
		result := e.Match(tt.text, tt.scope)
		if tt.id == "" {
			if result.Matched != nil {
				t.Errorf("Match(%q, %s) = %s, want no match", tt.text, tt.scope, result.Matched.ID)
			}
		} else {
			if result.Matched == nil || result.Matched.ID != tt.id {
				gotID := ""
				if result.Matched != nil {
					gotID = result.Matched.ID
				}
				t.Errorf("Match(%q, %s) = %s, want %s", tt.text, tt.scope, gotID, tt.id)
			}
		}
	}
}

func TestEngineReviewModeSignal(t *testing.T) {
	rules := []model.ModerationRule{
		{ID: "rev1", Kind: "keyword", Pattern: "可疑", Scope: "message", Mode: "review", Action: ""},
	}
	e := ruleengine.New(rules)

	result := e.Match("这是可疑内容", "message")
	if result.Matched != nil {
		t.Errorf("review mode should not set Matched, got %+v", result.Matched)
	}
	if !result.NeedsReview {
		t.Error("NeedsReview = false, want true")
	}

	result = e.Match("正常内容", "message")
	if result.NeedsReview {
		t.Error("NeedsReview = true, want false for non-matching text")
	}
}

func TestEngineNoMatchReturnsZeroValue(t *testing.T) {
	rules := []model.ModerationRule{
		{ID: "kw1", Kind: "keyword", Pattern: "违规", Scope: "message", Mode: "direct", Action: "delete"},
	}
	e := ruleengine.New(rules)

	result := e.Match("正常消息", "message")
	if result.Matched != nil {
		t.Errorf("Matched = %+v, want nil", result.Matched)
	}
	if result.NeedsReview {
		t.Error("NeedsReview = true, want false")
	}
	if result.RuleID != "" {
		t.Errorf("RuleID = %s, want empty", result.RuleID)
	}
}
