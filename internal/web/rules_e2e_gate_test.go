package web

import (
	"strings"
	"testing"
)

func (w *reWorld) wizardStep(user int64) (step, pattern string) {
	p, _ := w.st.Panel(user)
	if p.RuleDraft != nil {
		pattern = p.RuleDraft.Pattern
	}
	return p.RuleStep, pattern
}

// An unfinished draft can never be submitted, and only a reply to the wizard's
// own prompt is taken as the rule text.
func TestRuleE2E_NoEmptyDraftAndReplyGate(t *testing.T) {
	w := newReWorld(t)
	page := w.rulesPage(reX, reG1)
	prompt := w.startAdd(reX, page)
	g1, sess := ids(reG1), w.session(reX)

	// Forged buttons at the pattern step: nothing may skip ahead or save.
	for _, data := range []string{
		"mr:confirm:" + g1 + ":" + sess, "mr:mk:" + g1 + ":" + sess + ":keyword",
		"mr:ms:" + g1 + ":" + sess + ":message", "mr:ma:" + g1 + ":" + sess + ":delete",
		"mr:dy:" + g1 + ":" + sess, "mr:keep:" + g1 + ":" + sess, "mr:confirm:" + g1 + ":",
		"mr:confirm:" + g1, "mr:confirm", "mr:zz:" + g1 + ":" + sess,
	} {
		w.mustRefuse(w.click(reX, prompt.MessageID, data), "forged "+data)
	}
	w.noRules(reG1, "forged buttons at the pattern step")
	if step, _ := w.wizardStep(reX); step != "pattern" {
		t.Fatalf("a refused button moved the wizard to %q", step)
	}

	// Text that is not a reply to the prompt, or a reply to another message.
	w.say(reX, "随便说说", 0)
	if p := w.panel(reX); !strings.Contains(p.Text, "/start") {
		t.Fatalf("plain text answer: %q", p.Text)
	}
	w.say(reX, "回复错了消息", prompt.MessageID+5)
	if step, pat := w.wizardStep(reX); step != "pattern" || pat != "" {
		t.Fatalf("a reply to another message was taken: %q %q", step, pat)
	}
	w.say(reY, "别人替我回复", prompt.MessageID)
	if step, pat := w.wizardStep(reX); step != "pattern" || pat != "" {
		t.Fatalf("another user's reply was taken: %q %q", step, pat)
	}

	// Empty or oversized text keeps the wizard where it was.
	w.say(reX, "   ", prompt.MessageID)
	w.say(reX, strings.Repeat("长", 129), prompt.MessageID)
	if step, pat := w.wizardStep(reX); step != "pattern" || pat != "" {
		t.Fatalf("empty/oversized text moved the wizard: %q %q", step, pat)
	}

	// A command is a command, not a rule; /start also ends the wizard.
	w.say(reX, "/start", prompt.MessageID)
	if step, _ := w.wizardStep(reX); step != "" {
		t.Fatalf("/start left the wizard open at %q", step)
	}
	w.mustRefuse(w.click(reX, prompt.MessageID, "mr:keep:"+g1+":"+sess), "a button of a wizard closed by /start")

	// A valid reply, then forged values and steps.
	prompt = w.startAdd(reX, w.rulesPage(reX, reG1))
	w.say(reX, "合法内容", prompt.MessageID)
	sess = w.session(reX)
	kind := w.panel(reX)
	mid := kind.MessageID
	for _, data := range []string{
		"mr:mk:" + g1 + ":" + sess + ":regex", "mr:mk:" + g1 + ":" + sess + ":",
		"mr:ms:" + g1 + ":" + sess + ":all", "mr:ma:" + g1 + ":" + sess + ":ban",
		"mr:confirm:" + g1 + ":" + sess,
	} {
		w.mustRefuse(w.click(reX, mid, data), "forged "+data)
	}
	if step, _ := w.wizardStep(reX); step != "editor" {
		t.Fatalf("forged buttons moved the wizard to %q", step)
	}
	w.mustRefuse(w.click(reX, mid, "mr:mk:"+g1+":"+sess+":keyword:extra"), "extra fields")
	w.noRules(reG1, "reply gate")
}

// Every button the rule pages show has a handler, and fits Telegram's 64 bytes.
func TestRuleE2E_EveryRuleButtonWorksAndFits(t *testing.T) {
	w := newReWorld(t)
	var rules []map[string]any
	for i := 0; i < 35; i++ {
		id := "r" + strings.Repeat("x", 31)
		if i > 0 {
			id = "rule_" + strings.Repeat("9", 5) + string(rune('a'+i%26)) + string(rune('A'+i/26))
		}
		rules = append(rules, map[string]any{"id": id, "kind": "keyword", "pattern": strings.Repeat("词", 20) + id, "scope": "message", "mode": "direct", "action": "delete"})
	}
	if rec := w.putSettings(reX, reG1, map[string]any{"moderation_rules": rules}); rec.Code != 200 {
		t.Fatalf("seed: %d %s", rec.Code, rec.Body.String())
	}
	page := w.rulesPage(reX, reG1)
	list := allData(page)
	if len(list) > 33 {
		t.Fatalf("rules page has %d buttons; keep it within the list limit", len(list))
	}
	if _, ok := dataOf(page.Markup, "下一页"); !ok || !strings.Contains(page.Text, "第 1/4 页") {
		t.Fatalf("规则缺少分页入口：%s", page.Text)
	}
	mid := page.MessageID
	for _, d := range list {
		// 新增时会生成独立回复面板，每个入口都从当前列表操作。
		mid = w.rulesPage(reX, reG1).MessageID
		if len(d) > 64 {
			t.Fatalf("callback data %q is %d bytes", d, len(d))
		}
		if a := w.click(reX, mid, d); a != "" {
			t.Fatalf("rules page button %q: %s", d, a)
		}
		if strings.HasPrefix(d, "mr:v:") {
			detail := w.panel(reX)
			for _, dd := range allData(detail) {
				if len(dd) > 64 {
					t.Fatalf("detail callback data %q is %d bytes", dd, len(dd))
				}
				if a := w.click(reX, mid, dd); a != "" {
					t.Fatalf("detail button %q: %s", dd, a)
				}
				_ = w.click(reX, mid, d) // back to the detail page for the next button
			}
		}
	}

	// Wizard screens: every button fits and none is dead.
	prompt := w.startAdd(reX, w.rulesPage(reX, reG1))
	check := func(m reMsg) {
		t.Helper()
		for _, d := range allData(m) {
			if len(d) > 64 {
				t.Fatalf("wizard callback data %q is %d bytes", d, len(d))
			}
		}
	}
	check(prompt)
	w.say(reX, "按钮检查", prompt.MessageID)
	for _, label := range []string{"域名", "个人简介", "禁言", "下一步"} {
		p := w.panel(reX)
		check(p)
		if a := w.click(reX, p.MessageID, w.btn(p, label)); a != "" {
			t.Fatalf("wizard %s: %s", label, a)
		}
	}
	check(w.panel(reX))
}
