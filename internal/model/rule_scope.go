package model

import "strings"

// 保留旧版单项值。组合范围统一按消息、昵称、简介排序，便于比较保存前后的配置。
func RuleScopes() []string { return []string{"message", "nickname", "bio"} }

func (r ModerationRule) AppliesTo(scope string) bool {
	if scope != "message" && scope != "nickname" && scope != "bio" {
		return false
	}
	return r.Scope == "all" || strings.Contains(","+r.Scope+",", ","+scope+",")
}

func (r ModerationRule) WithScopeToggled(scope string) string {
	if scope == "all" {
		return "all"
	}
	var selected []string
	for _, name := range RuleScopes() {
		if r.AppliesTo(name) != (scope == name) {
			selected = append(selected, name)
		}
	}
	if len(selected) == 3 {
		return "all"
	}
	return strings.Join(selected, ",")
}
