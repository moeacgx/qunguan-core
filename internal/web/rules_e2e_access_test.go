package web

import (
	"strings"
	"testing"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

func (w *reWorld) toConfirm(user, chat int64, pattern string) reMsg {
	w.t.Helper()
	page := w.rulesPage(user, chat)
	prompt := w.startAdd(user, page)
	return w.fillAdd(user, prompt, pattern, "关键词", "消息内容", "删除消息")
}

func (w *reWorld) noRules(chat int64, why string) {
	w.t.Helper()
	if got := w.webRules(reZ, chat); len(got) != 0 {
		w.t.Fatalf("%s: rules were written: %+v", why, got)
	}
}

// Permission is checked again when the rule is submitted.
func TestRuleE2E_RevokedAdminCannotCommit(t *testing.T) {
	w := newReWorld(t)

	// Demoted to a plain member after the draft was filled in.
	confirm := w.toConfirm(reX, reG1, "撤权前草稿")
	w.setMember(reG1, tg.ChatMember{Status: "member", User: tg.User{ID: reX, FirstName: "管"}, CanSendMessages: true})
	if a := w.click(reX, confirm.MessageID, w.btn(confirm, "确认提交")); a == "" {
		t.Fatal("a demoted admin's confirm was accepted")
	}
	w.noRules(reG1, "demoted admin")

	// Still an administrator, but without the right to change settings.
	w.setMember(reG1, adminMember(reX))
	confirm = w.toConfirm(reX, reG1, "无设置权限")
	w.setMember(reG1, tg.ChatMember{Status: "administrator", User: tg.User{ID: reX, FirstName: "管"}})
	if a := w.click(reX, confirm.MessageID, w.btn(confirm, "确认提交")); !strings.Contains(a, "权限") {
		t.Fatalf("confirm without settings right: answer %q", a)
	}
	w.noRules(reG1, "admin without settings right")

	// A demoted admin cannot start anything from an old page either.
	w.setMember(reG1, adminMember(reX))
	page := w.rulesPage(reX, reG1)
	w.setMember(reG1, tg.ChatMember{Status: "member", User: tg.User{ID: reX, FirstName: "管"}})
	if a := w.click(reX, page.MessageID, w.btn(page, "新增")); a == "" {
		t.Fatal("a demoted admin could start adding a rule")
	}
	if p, _ := w.st.Panel(reX); p.RuleSession != "" {
		t.Fatalf("wizard state created for a demoted admin: %+v", p)
	}
}

func (w *reWorld) expire(user int64) {
	w.t.Helper()
	if err := w.st.UpdatePanel(user, func(p *model.Panel) error {
		p.RuleExpiresAt = time.Now().Add(-time.Second)
		return nil
	}); err != nil {
		w.t.Fatal(err)
	}
}

func TestRuleE2E_ExpiredDraftCannotChangeAnything(t *testing.T) {
	w := newReWorld(t)

	// Expired at the confirm step.
	confirm := w.toConfirm(reX, reG1, "过期草稿")
	w.expire(reX)
	if a := w.click(reX, confirm.MessageID, w.btn(confirm, "确认提交")); !strings.Contains(a, "过期") {
		t.Fatalf("expired confirm answer %q", a)
	}
	w.noRules(reG1, "expired confirm")
	if p, _ := w.st.Panel(reX); p.RuleSession != "" || p.RuleDraft != nil {
		t.Fatalf("expired wizard state kept: %+v", p)
	}

	// Expired while waiting for the pattern: the reply is not taken.
	page := w.rulesPage(reX, reG1)
	prompt := w.startAdd(reX, page)
	w.expire(reX)
	w.say(reX, "太晚了", prompt.MessageID)
	if p := w.panel(reX); !strings.Contains(p.Text, "过期") {
		t.Fatalf("expected an expiry notice, got %q", p.Text)
	}
	if p, _ := w.st.Panel(reX); p.RuleSession != "" || p.RuleDraft != nil {
		t.Fatalf("expired pattern state kept: %+v", p)
	}
	w.noRules(reG1, "expired pattern")
}

func TestRuleE2E_RevokedBeforePatternReplyStopsTheWizard(t *testing.T) {
	w := newReWorld(t)
	page := w.rulesPage(reX, reG1)
	prompt := w.startAdd(reX, page)
	w.setMember(reG1, tg.ChatMember{Status: "member", User: tg.User{ID: reX, FirstName: "管"}})
	w.say(reX, "撤权后回复", prompt.MessageID)
	if p := w.panel(reX); !strings.Contains(p.Text, "权限") {
		t.Fatalf("expected a permission refusal, got %q", p.Text)
	}
	if p, _ := w.st.Panel(reX); p.RuleSession != "" || p.RuleDraft != nil {
		t.Fatalf("wizard kept after revoke: %+v", p)
	}
	w.noRules(reG1, "revoked before reply")
}
