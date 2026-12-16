package web

import (
	"strings"
	"testing"
	"time"
)

// whileBlocked runs act in the background and returns once act is stuck inside
// the blocked getChatMember call. The returned function releases the call and
// waits for act to finish.
func (w *reWorld) whileBlocked(h *reHook, act func()) (release func()) {
	w.t.Helper()
	done := make(chan struct{})
	go func() {
		defer close(done)
		act()
	}()
	select {
	case <-h.entered:
	case <-time.After(5 * time.Second):
		w.t.Fatal("the service never reached the blocked Telegram call")
	}
	return func() {
		close(h.release)
		select {
		case <-done:
		case <-time.After(5 * time.Second):
			w.t.Fatal("the service did not finish after the Telegram call was released")
		}
	}
}

func (w *reWorld) sentSince(n int, substr string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, m := range w.sent[n:] {
		if strings.Contains(m.Text, substr) {
			return true
		}
	}
	return false
}

func (w *reWorld) wizardGone(user int64) bool {
	p := w.panelState(user)
	return p.RuleSession == "" && p.RuleStep == "" && p.RuleDraft == nil && p.RuleOrig == nil &&
		p.RulePromptID == 0 && p.RuleExpiresAt.IsZero()
}

// The draft expires while the live permission check is still waiting on
// Telegram. When the check returns, the reply must not advance the wizard or
// renew its deadline.
func TestRuleE2E_PatternReplyCannotRenewADraftThatExpiredDuringAccess(t *testing.T) {
	w := newReWorld(t)
	prompt := w.startAdd(reX, w.rulesPage(reX, reG1))
	mark := w.sentCount()

	h := w.blockMember(reG1, reX, 0)
	release := w.whileBlocked(h, func() { w.say(reX, "迟到的回复", prompt.MessageID) })
	w.expire(reX)
	release()

	if !w.wizardGone(reX) {
		t.Fatalf("an expired draft was advanced or renewed: %+v", w.panelState(reX))
	}
	if !strings.Contains(w.panel(reX).Text, "过期") || w.sentSince(mark, "请选择规则类型") {
		t.Fatalf("expected only an expiry notice, got %q", w.panel(reX).Text)
	}
	w.noRules(reG1, "expired pattern reply")

	// Control: the same blocked call without an expiry does advance. This shows
	// the hook holds the call and that the check, not the hook, stopped it above.
	prompt = w.startAdd(reX, w.rulesPage(reX, reG1))
	h = w.blockMember(reG1, reX, 0)
	release = w.whileBlocked(h, func() { w.say(reX, "按时的回复", prompt.MessageID) })
	release()
	if p := w.panelState(reX); p.RuleStep != "kind" || w.draftPattern(reX) != "按时的回复" {
		t.Fatalf("control: a timely reply was not taken: %+v", p)
	}
}

// Another wizard starts while the old reply waits on Telegram. The late reply
// belongs to the old wizard and must not touch the new one.
func TestRuleE2E_LateReplyCannotEnterAWizardStartedMeanwhile(t *testing.T) {
	w := newReWorld(t)
	page := w.rulesPage(reX, reG1)
	prompt1 := w.startAdd(reX, page)
	mark := w.sentCount()

	h := w.blockMember(reG1, reX, 0)
	release := w.whileBlocked(h, func() { w.say(reX, "旧向导的迟到回复", prompt1.MessageID) })
	prompt2 := w.startAdd(reX, page) // a new wizard, new prompt
	release()

	p := w.panelState(reX)
	if p.RuleStep != "pattern" || w.draftPattern(reX) != "" || p.RulePromptID != prompt2.MessageID || p.RuleSession == "" {
		t.Fatalf("the late reply reached the new wizard: %+v", p)
	}
	if w.sentSince(mark, "请选择规则类型") {
		t.Fatal("the kind screen was shown for the late reply")
	}
	w.noRules(reG1, "late reply")
}

// A step button waits on the permission check, the draft expires meanwhile.
func TestRuleE2E_StepButtonCannotRenewADraftThatExpiredDuringAccess(t *testing.T) {
	w := newReWorld(t)
	prompt := w.startAdd(reX, w.rulesPage(reX, reG1))
	w.say(reX, "步骤中过期", prompt.MessageID)
	kind := w.panel(reX)
	mark := w.sentCount()

	ans := make(chan string, 1)
	h := w.blockMember(reG1, reX, 0)
	release := w.whileBlocked(h, func() { ans <- w.click(reX, kind.MessageID, w.btn(kind, "关键词")) })
	w.expire(reX)
	release()

	if a := <-ans; !strings.Contains(a, "过期") {
		t.Fatalf("answer %q", a)
	}
	if !w.wizardGone(reX) || w.sentSince(mark, "请选择应用范围") {
		t.Fatalf("an expired draft moved to the next step or was renewed: %+v", w.panelState(reX))
	}
}

// Submit: the live permission check for the write waits on Telegram, the draft
// expires, nothing may be written. A timely submit still works.
func TestRuleE2E_SubmitCannotWriteAfterTheDraftExpiredDuringAccess(t *testing.T) {
	w := newReWorld(t)
	confirm := w.toConfirm(reX, reG1, "差点提交")
	conf := w.btn(confirm, "确认提交")

	ans := make(chan string, 1)
	// The first getChatMember(X) belongs to the step's own check; the second is the write's.
	h := w.blockMember(reG1, reX, 1)
	release := w.whileBlocked(h, func() { ans <- w.click(reX, confirm.MessageID, conf) })
	w.expire(reX)
	release()
	if a := <-ans; !strings.Contains(a, "过期") {
		t.Fatalf("answer %q", a)
	}
	w.noRules(reG1, "submit after expiry")
	if !w.wizardGone(reX) {
		t.Fatalf("expired wizard left state behind: %+v", w.panelState(reX))
	}

	// Control: blocked the same way, not expired, the rule is written.
	confirm = w.toConfirm(reX, reG1, "按时提交")
	h = w.blockMember(reG1, reX, 1)
	release = w.whileBlocked(h, func() { ans <- w.click(reX, confirm.MessageID, w.btn(confirm, "确认提交")) })
	release()
	if a := <-ans; a != "" {
		t.Fatalf("timely submit refused: %s", a)
	}
	if got := w.webRules(reX, reG1); len(got) != 1 || got[0].Pattern != "按时提交" {
		t.Fatalf("control rules: %+v", got)
	}
}

func TestRuleE2E_DeleteCannotRunAfterTheConfirmExpiredDuringAccess(t *testing.T) {
	w := newReWorld(t)
	w.putRules(reX, reG1, seedRules())
	detail := w.openDetail(reX, w.rulesPage(reX, reG1), "旧甲")
	_ = w.click(reX, detail.MessageID, w.btn(detail, "删除"))
	ask := w.panel(reX)
	yes := w.btn(ask, "确认删除")

	ans := make(chan string, 1)
	h := w.blockMember(reG1, reX, 1)
	release := w.whileBlocked(h, func() { ans <- w.click(reX, ask.MessageID, yes) })
	w.expire(reX)
	release()
	if a := <-ans; !strings.Contains(a, "过期") {
		t.Fatalf("answer %q", a)
	}
	if got := w.webRules(reX, reG1); len(got) != 2 {
		t.Fatalf("a delete ran after the confirm expired: %s", patterns(got))
	}
	if !w.wizardGone(reX) {
		t.Fatalf("expired wizard left state behind: %+v", w.panelState(reX))
	}
}
