package web

import (
	"strings"
	"testing"

	"qunguan/internal/model"
)

func (w *reWorld) putRules(user, chat int64, rules []model.ModerationRule) {
	w.t.Helper()
	if rec := w.putSettings(user, chat, map[string]any{"moderation_rules": rules}); rec.Code != 200 {
		w.t.Fatalf("put rules: %d %s", rec.Code, rec.Body.String())
	}
}

func patterns(rules []model.ModerationRule) string {
	var p []string
	for _, r := range rules {
		p = append(p, r.Pattern)
	}
	return strings.Join(p, ",")
}

func seedRules() []model.ModerationRule {
	return []model.ModerationRule{
		{ID: "r_one", Kind: "keyword", Pattern: "旧甲", Scope: "message", Mode: "direct", Action: "delete"},
		{ID: "r_two", Kind: "keyword", Pattern: "旧乙", Scope: "message", Mode: "direct", Action: "mute"},
	}
}

// A Telegram wizard must not overwrite what the Web page saved while it was open.
func TestRuleE2E_ConcurrentWebWritesAreNotOverwritten(t *testing.T) {
	w := newReWorld(t)
	w.putRules(reX, reG1, seedRules())

	// (a) Add: the Web page adds a rule after the wizard started. Both survive.
	page := w.rulesPage(reX, reG1)
	prompt := w.startAdd(reX, page)
	confirm := w.fillAdd(reX, prompt, "私聊新增", "关键词", "消息内容", "删除消息")
	cur := w.webRules(reX, reG1)
	w.putRules(reX, reG1, append(cur, model.ModerationRule{ID: "w_added", Kind: "keyword", Pattern: "网页新增", Scope: "message", Mode: "direct", Action: "kick"}))
	if a := w.click(reX, confirm.MessageID, w.btn(confirm, "确认提交")); a != "" {
		t.Fatalf("add confirm refused: %s", a)
	}
	got := w.webRules(reX, reG1)
	if len(got) != 4 || !strings.Contains(patterns(got), "网页新增") || !strings.Contains(patterns(got), "私聊新增") {
		t.Fatalf("add overwrote a concurrent web write: %s", patterns(got))
	}

	// (b) Edit: the Web page changed the same rule. The edit is refused and the web value stays.
	page = w.panel(reX)
	detail := w.openDetail(reX, page, "旧甲")
	_ = w.click(reX, detail.MessageID, w.btn(detail, "编辑"))
	confirm = w.fillAdd(reX, w.panel(reX), "私聊改甲", "关键词", "消息内容", "删除消息")
	cur = w.webRules(reX, reG1)
	cur[0].Pattern = "网页改过"
	w.putRules(reX, reG1, cur)
	if a := w.click(reX, confirm.MessageID, w.btn(confirm, "确认提交")); !strings.Contains(a, "别处被修改") {
		t.Fatalf("edit of a rule changed on the web must be refused, answer %q", a)
	}
	got = w.webRules(reX, reG1)
	if got[0].ID != "r_one" || got[0].Pattern != "网页改过" {
		t.Fatalf("web value lost: %+v", got[0])
	}

	// (c) Delete: the Web page already removed the rule. Nothing else is touched.
	page = w.rulesPage(reX, reG1)
	detail = w.openDetail(reX, page, "旧乙")
	_ = w.click(reX, detail.MessageID, w.btn(detail, "删除"))
	ask := w.panel(reX)
	cur = w.webRules(reX, reG1)
	var kept []model.ModerationRule
	for _, r := range cur {
		if r.ID != "r_two" {
			kept = append(kept, r)
		}
	}
	w.putRules(reX, reG1, kept)
	if a := w.click(reX, ask.MessageID, w.btn(ask, "确认删除")); !strings.Contains(a, "已被删除") {
		t.Fatalf("delete of a rule already removed must be refused, answer %q", a)
	}
	if got = w.webRules(reX, reG1); len(got) != 3 {
		t.Fatalf("rules after refused delete: %s", patterns(got))
	}

	// (d) Delete: the Web page changed the rule after it was shown. It is kept.
	page = w.rulesPage(reX, reG1)
	detail = w.openDetail(reX, page, "网页改过")
	_ = w.click(reX, detail.MessageID, w.btn(detail, "删除"))
	ask = w.panel(reX)
	cur = w.webRules(reX, reG1)
	cur[0].Action = "kick"
	w.putRules(reX, reG1, cur)
	if a := w.click(reX, ask.MessageID, w.btn(ask, "确认删除")); !strings.Contains(a, "别处被修改") {
		t.Fatalf("delete of a rule changed on the web must be refused, answer %q", a)
	}
	if got = w.webRules(reX, reG1); len(got) != 3 || got[0].Action != "kick" {
		t.Fatalf("rule was deleted or reverted: %+v", got)
	}
}
