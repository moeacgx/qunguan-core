package web

import "testing"

func (w *reWorld) session(user int64) string {
	p, _ := w.st.Panel(user)
	return p.RuleSession
}

func (w *reWorld) mustRefuse(a, what string) {
	w.t.Helper()
	if a == "" {
		w.t.Fatalf("%s was accepted", what)
	}
}

// Cancel, leaving the page, switching group and starting another wizard all
// invalidate the buttons of the wizard that was open.
func TestRuleE2E_OldButtonsStopWorking(t *testing.T) {
	w := newReWorld(t)

	// Cancel.
	page := w.rulesPage(reZ, reG1)
	prompt := w.startAdd(reZ, page)
	w.say(reZ, "取消测试", prompt.MessageID)
	kind := w.panel(reZ)
	mk := w.btn(kind, "关键词")
	if a := w.click(reZ, kind.MessageID, w.btn(kind, "取消")); a != "" {
		t.Fatalf("cancel refused: %s", a)
	}
	w.mustRefuse(w.click(reZ, kind.MessageID, mk), "a kind button after cancel")
	if p, _ := w.st.Panel(reZ); p.RuleSession != "" || p.RuleDraft != nil {
		t.Fatalf("cancel left state: %+v", p)
	}

	// Leaving the page (back to the group list) kills the confirm button.
	confirm := w.toConfirm(reZ, reG1, "离开页面")
	conf := w.btn(confirm, "确认提交")
	if a := w.click(reZ, confirm.MessageID, "list"); a != "" {
		t.Fatalf("list refused: %s", a)
	}
	w.mustRefuse(w.click(reZ, confirm.MessageID, conf), "confirm after leaving the page")
	w.noRules(reG1, "after leaving the page")

	// Switching to another group.
	confirm = w.toConfirm(reZ, reG1, "切群前草稿")
	conf = w.btn(confirm, "确认提交")
	_ = w.click(reZ, confirm.MessageID, "list")
	_ = w.click(reZ, w.panel(reZ).MessageID, "sel:"+ids(reG2))
	w.mustRefuse(w.click(reZ, confirm.MessageID, conf), "old confirm after switching group")
	w.mustRefuse(w.click(reZ, w.panel(reZ).MessageID, conf), "old confirm on the new group's panel")
	w.noRules(reG1, "after switching group")
	w.noRules(reG2, "after switching group")

	// A wizard in G2 is not confirmable with G1's buttons, and G1 stays empty.
	confirm2 := w.toConfirm(reZ, reG2, "二群草稿")
	w.mustRefuse(w.click(reZ, confirm2.MessageID, conf), "G1 confirm on G2's wizard")
	if a := w.click(reZ, confirm2.MessageID, w.btn(confirm2, "确认提交")); a != "" {
		t.Fatalf("G2 confirm refused: %s", a)
	}
	if n := len(w.webRules(reZ, reG2)); n != 1 {
		t.Fatalf("G2 rules: %d", n)
	}
	w.noRules(reG1, "G2 commit")

	// Starting a second wizard replaces the first one's session.
	page = w.rulesPage(reX, reG1)
	prompt = w.startAdd(reX, page)
	w.say(reX, "第一份", prompt.MessageID)
	oldKind := w.btn(w.panel(reX), "域名")
	if a := w.click(reX, prompt.MessageID, "mr:add:"+ids(reG1)+":message"); a != "" {
		t.Fatalf("restart refused: %s", a)
	}
	w.mustRefuse(w.click(reX, prompt.MessageID, oldKind), "a button of the replaced wizard")

	// A confirm from another message, another chat, or twice does not work.
	confirm = w.toConfirm(reX, reG1, "只提交一次")
	conf = w.btn(confirm, "确认提交")
	w.mustRefuse(w.click(reX, confirm.MessageID+7, conf), "confirm from another message")
	w.mustRefuse(w.clickIn(reX, reZ, confirm.MessageID, conf), "confirm from another private chat")
	w.noRules(reG1, "wrong message / chat")
	if a := w.click(reX, confirm.MessageID, conf); a != "" {
		t.Fatalf("real confirm refused: %s", a)
	}
	w.mustRefuse(w.click(reX, confirm.MessageID, conf), "a second confirm")
	if got := w.webRules(reX, reG1); len(got) != 1 || got[0].Pattern != "只提交一次" {
		t.Fatalf("double click wrote %+v", got)
	}

	// Someone else's session token and another group's buttons are useless.
	confirm = w.toConfirm(reX, reG1, "别人伪造")
	sess := w.session(reX)
	g2Before := len(w.webRules(reZ, reG2))
	w.say(reY, "/start", 0)
	yMsg := w.panel(reY)
	w.mustRefuse(w.click(reY, yMsg.MessageID, "mr:confirm:"+ids(reG1)+":"+sess), "another admin using my session token")
	w.mustRefuse(w.click(reX, confirm.MessageID, "mr:add:"+ids(reG2)+":message"), "adding a rule to a group I do not manage")
	if n := len(w.webRules(reY, reG2)); n != g2Before {
		t.Fatalf("group B changed: %d -> %d", g2Before, n)
	}
	if got := w.webRules(reX, reG1); len(got) != 1 {
		t.Fatalf("group A changed by someone else: %+v", got)
	}
}
