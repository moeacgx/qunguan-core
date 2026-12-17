package web

import (
	"context"
	"testing"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

func (w *reWorld) panelState(user int64) model.Panel {
	p, _ := w.st.Panel(user)
	return p
}

func (w *reWorld) draftPattern(user int64) string {
	p := w.panelState(user)
	if p.RuleDraft == nil {
		return ""
	}
	return p.RuleDraft.Pattern
}

// sayRaw sends a private text with a reply whose sender and chat the test chooses.
func (w *reWorld) sayRaw(from int64, text string, reply *tg.Message) {
	w.t.Helper()
	w.svc.HandleUpdate(context.Background(), tg.Update{Message: &tg.Message{
		MessageID: 9100, From: &tg.User{ID: from, FirstName: "管"},
		Chat: tg.Chat{ID: from, Type: "private"}, Text: text, ReplyToMessage: reply,
	}})
}

// A reply is bound to the exact prompt message of the open wizard. Every wizard
// sends its own prompt, so a reply to an older wizard's prompt can never land in
// a newer wizard that runs in the same chat and on the same reusable page.
func TestRuleE2E_ReplyIsBoundToTheCurrentPromptMessage(t *testing.T) {
	w := newReWorld(t)
	page := w.rulesPage(reX, reG1)

	// Two wizards started from the same page message get two different prompts.
	prompt1 := w.startAdd(reX, page)
	prompt2 := w.startAdd(reX, page)
	if prompt1.MessageID == prompt2.MessageID || prompt2.MessageID == page.MessageID {
		t.Fatalf("prompts must be separate messages: page %d, prompt1 %d, prompt2 %d", page.MessageID, prompt1.MessageID, prompt2.MessageID)
	}
	if p := w.panelState(reX); p.RulePromptID != prompt2.MessageID || p.MessageID != prompt2.MessageID {
		t.Fatalf("panel must track the current prompt %d: %+v", prompt2.MessageID, p)
	}

	// The old prompt's reply is refused and changes nothing.
	before := w.panelState(reX)
	w.say(reX, "旧向导的回复", prompt1.MessageID)
	after := w.panelState(reX)
	if after.RuleStep != "pattern" || w.draftPattern(reX) != "" || after.RuleSession != before.RuleSession ||
		after.RulePromptID != before.RulePromptID || !after.RuleExpiresAt.Equal(before.RuleExpiresAt) {
		t.Fatalf("an old prompt's reply changed the wizard:\n before %+v\n after  %+v", before, after)
	}
	// The page message is not a prompt either.
	w.say(reX, "回复面板消息", page.MessageID)
	if w.draftPattern(reX) != "" {
		t.Fatal("a reply to the page message was taken as the rule text")
	}

	// The current prompt's reply works, once.
	w.say(reX, "当前向导的回复", prompt2.MessageID)
	if p := w.panelState(reX); p.RuleStep != "editor" || w.draftPattern(reX) != "当前向导的回复" || p.RulePromptID != 0 {
		t.Fatalf("current prompt reply not taken: %+v", p)
	}
	w.say(reX, "第二次回复同一条提示", prompt2.MessageID)
	if w.draftPattern(reX) != "当前向导的回复" {
		t.Fatalf("a second reply to the same prompt overwrote the draft: %q", w.draftPattern(reX))
	}
	w.noRules(reG1, "reply binding")
}

// Cancel, leaving the page and switching group all end the old prompt for good.
func TestRuleE2E_OldPromptDiesOnCancelLeaveAndSwitch(t *testing.T) {
	w := newReWorld(t)

	// Cancel, then start again: the old prompt message is not the new prompt.
	page := w.rulesPage(reZ, reG1)
	old := w.startAdd(reZ, page)
	if a := w.click(reZ, old.MessageID, w.btn(old, "取消")); a != "" {
		t.Fatalf("cancel: %s", a)
	}
	listPage := w.panel(reZ)
	w.say(reZ, "取消后回复旧提示", old.MessageID)
	if p := w.panelState(reZ); p.RuleSession != "" || p.RuleDraft != nil {
		t.Fatalf("a reply after cancel revived the wizard: %+v", p)
	}
	fresh := w.startAdd(reZ, listPage)
	if fresh.MessageID == old.MessageID {
		t.Fatalf("the new wizard reused the old prompt message %d", old.MessageID)
	}
	w.say(reZ, "取消后旧提示再回复", old.MessageID)
	if w.draftPattern(reZ) != "" || w.panelState(reZ).RuleStep != "pattern" {
		t.Fatalf("the old prompt fed the new wizard: %+v", w.panelState(reZ))
	}

	// Leaving the page.
	old = fresh
	_ = w.click(reZ, old.MessageID, "list")
	w.say(reZ, "离开后回复", old.MessageID)
	if p := w.panelState(reZ); p.RuleSession != "" || p.RuleDraft != nil {
		t.Fatalf("a reply after leaving the page revived the wizard: %+v", p)
	}

	// Switching group: a wizard of G2 does not take a reply meant for G1's prompt.
	g1Prompt := w.startAdd(reZ, w.rulesPage(reZ, reG1))
	g2Prompt := w.startAdd(reZ, w.rulesPage(reZ, reG2))
	w.say(reZ, "给一群的回复", g1Prompt.MessageID)
	if p := w.panelState(reZ); p.RuleChat != reG2 || w.draftPattern(reZ) != "" || p.RulePromptID != g2Prompt.MessageID {
		t.Fatalf("G1's prompt reply reached G2's wizard: %+v", p)
	}
	w.say(reZ, "给二群的回复", g2Prompt.MessageID)
	if p := w.panelState(reZ); p.RuleChat != reG2 || w.draftPattern(reZ) != "给二群的回复" {
		t.Fatalf("G2's own prompt reply not taken: %+v", p)
	}
	w.noRules(reG1, "prompt isolation")
	w.noRules(reG2, "prompt isolation")
}

// Only a reply to our own message, in the user's own private chat, counts.
func TestRuleE2E_ReplyMustBeToTheBotInThePrivateChat(t *testing.T) {
	w := newReWorld(t)
	prompt := w.startAdd(reX, w.rulesPage(reX, reG1))
	bot := &tg.User{ID: reBotID, IsBot: true}

	for name, reply := range map[string]*tg.Message{
		"reply to another user's message": {MessageID: prompt.MessageID, From: &tg.User{ID: reY}},
		"reply without a sender":          {MessageID: prompt.MessageID},
		"reply from another chat":         {MessageID: prompt.MessageID, From: bot, Chat: tg.Chat{ID: reY, Type: "private"}},
		"reply to message zero":           {MessageID: 0, From: bot},
	} {
		w.sayRaw(reX, "不该被接受", reply)
		if w.draftPattern(reX) != "" || w.panelState(reX).RuleStep != "pattern" {
			t.Fatalf("%s was taken: %+v", name, w.panelState(reX))
		}
	}
	// Another user cannot answer X's prompt by its message ID.
	w.sayRaw(reY, "别人的回复", &tg.Message{MessageID: prompt.MessageID, From: bot})
	if w.draftPattern(reX) != "" {
		t.Fatal("another user's reply reached X's wizard")
	}
	w.sayRaw(reX, "正确的回复", &tg.Message{MessageID: prompt.MessageID, From: bot, Chat: tg.Chat{ID: reX, Type: "private"}})
	if w.draftPattern(reX) != "正确的回复" {
		t.Fatalf("a correct reply was refused: %+v", w.panelState(reX))
	}
}
