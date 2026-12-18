// Package ruleengine implements priority-based moderation rule matching.
package ruleengine

import (
	"net/url"
	"strings"

	"qunguan/internal/model"
)

// MatchResult holds the first matching rule and whether semantic review is needed.
type MatchResult struct {
	Matched     *model.ModerationRule  // First matching direct rule, nil if none
	NeedsReview bool                   // True if any review-mode rule matched
	ReviewRules []model.ModerationRule // All matching review-mode rules
	RuleID      string                 // ID of matched rule for logging
	RuleSource  string                 // "direct" or "review"
}

// Engine evaluates moderation rules against text.
type Engine struct {
	rules []model.ModerationRule
}

// New creates an Engine from a list of rules.
func New(rules []model.ModerationRule) *Engine {
	return &Engine{rules: rules}
}

// Match evaluates text against rules for a given scope.
// Returns the first matching direct rule or signals need for review.
// Rules are evaluated in order; only the first direct match applies.
func (e *Engine) Match(text, scope string) MatchResult {
	var firstDirect *model.ModerationRule
	needsReview := false
	var reviewRules []model.ModerationRule

	for i := range e.rules {
		r := &e.rules[i]
		if r.Disabled || !r.AppliesTo(scope) {
			continue
		}
		if r.Kind == "prompt" {
			if strings.TrimSpace(text) != "" && r.Mode == "review" {
				reviewRules = append(reviewRules, *r)
				needsReview = true
			}
			continue
		}
		if !matches(r.Kind, r.Pattern, text) {
			continue
		}
		if r.Mode == "direct" && firstDirect == nil {
			firstDirect = r
			// Continue scanning to check if any review rules also match
		}
		if r.Mode == "review" {
			needsReview = true
			reviewRules = append(reviewRules, *r)
		}
	}

	result := MatchResult{NeedsReview: needsReview, ReviewRules: reviewRules}
	if firstDirect != nil {
		result.Matched = firstDirect
		result.RuleID = firstDirect.ID
		result.RuleSource = "direct"
	}
	return result
}

// matches checks if pattern matches text according to kind.
func matches(kind, pattern, text string) bool {
	switch kind {
	case "keyword":
		return strings.Contains(strings.ToLower(text), strings.ToLower(pattern))
	case "domain":
		return matchesDomain(pattern, text)
	default:
		return false
	}
}

// 网址只匹配主机名及其子域名，避免把其他网站的路径或查询参数当成域名。
func matchesDomain(domain, text string) bool {
	domain = strings.ToLower(strings.TrimSpace(domain))
	if domain == "" {
		return false
	}
	for _, word := range strings.Fields(text) {
		if !strings.Contains(strings.ToLower(word), domain) {
			continue
		}
		word = strings.Trim(word, "（）()[]【】<>《》“”\"'，。！？,;!")
		if !strings.Contains(word, "://") {
			word = "https://" + strings.TrimPrefix(word, "//")
		}
		parsed, err := url.Parse(word)
		if err != nil {
			continue
		}
		host := strings.TrimSuffix(strings.ToLower(parsed.Hostname()), ".")
		if host == domain || strings.HasSuffix(host, "."+domain) {
			return true
		}
	}
	return false
}
