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

// matchesDomain checks if domain appears in text with proper boundaries.
// Matches: http://evil.com, https://evil.com/path, evil.com/path
// Does not match: notevil.com, evil.com.fake.site
func matchesDomain(domain, text string) bool {
	domain = strings.ToLower(strings.TrimSpace(domain))
	text = strings.ToLower(text)

	// Extract all URLs from text
	words := strings.Fields(text)
	for _, word := range words {
		// Try parsing as URL
		if strings.Contains(word, "://") {
			parsed, err := url.Parse(word)
			if err == nil && parsed.Host != "" {
				host := parsed.Host
				// Remove port if present
				if idx := strings.Index(host, ":"); idx > 0 {
					host = host[:idx]
				}
				if host == domain || strings.HasSuffix(host, "."+domain) {
					return true
				}
			}
		}
		// Check bare domain with boundary
		if strings.Contains(word, domain) {
			// Find position of domain in word
			idx := strings.Index(word, domain)
			// Check left boundary
			if idx > 0 {
				left := word[idx-1]
				if left != '/' && left != '.' && left != '@' {
					continue
				}
			}
			// Check right boundary
			end := idx + len(domain)
			if end < len(word) {
				right := word[end]
				if right != '/' && right != '?' && right != '#' && right != ':' && right != ' ' {
					continue
				}
			}
			return true
		}
	}
	return false
}
