package web

import (
	"strconv"
	"strings"
	"testing"

	"qunguan/internal/model"
)

func ids(chat int64) string { return strconv.FormatInt(chat, 10) }

// A group's admin adds, edits and deletes a rule in Telegram; the same identity
// reads each result back over HTTP, and the other group never changes.
func TestRuleE2E_PrivateAddEditDeleteReadBackViaWeb(t *testing.T) {
	w := newReWorld(t)
	page := w.rulesPage(reX, reG1)
	if !strings.Contains(page.Text, "自定义规则") {
		t.Fatalf("rules page: %s", page.Text)
	}

	// Add: nothing is stored before the explicit confirm.
	prompt := w.startAdd(reX, page)
	confirm := w.fillAdd(reX, prompt, "引流链接", "关键词", "消息内容", "删除消息")
	if !strings.Contains(confirm.Text, "确认提交规则") {
		t.Fatalf("confirm screen: %s", confirm.Text)
	}
	if got := w.webRules(reX, reG1); len(got) != 0 {
		t.Fatalf("stored before confirm: %+v", got)
	}
	if a := w.click(reX, confirm.MessageID, w.btn(confirm, "确认提交")); a != "" {
		t.Fatalf("confirm refused: %s", a)
	}
	got := w.webRules(reX, reG1)
	if len(got) != 1 || got[0].Pattern != "引流链接" || got[0].Kind != "keyword" ||
		got[0].Scope != "message" || got[0].Action != "delete" || got[0].Mode != "direct" || got[0].ID == "" {
		t.Fatalf("after add, web reads %+v", got)
	}
	id := got[0].ID
	if n := len(w.webRules(reY, reG2)); n != 0 {
		t.Fatalf("group B changed by an add in group A: %d rules", n)
	}

	// Edit by stable ID: same ID, new fields.
	page = w.panel(reX)
	detail := w.openDetail(reX, page, "引流链接")
	if a := w.click(reX, detail.MessageID, w.btn(detail, "编辑")); a != "" {
		t.Fatalf("edit refused: %s", a)
	}
	prompt = w.panel(reX)
	if !strings.Contains(prompt.Text, "引流链接") {
		t.Fatalf("edit prompt should show the current pattern: %s", prompt.Text)
	}
	confirm = w.fillAdd(reX, prompt, "新域名.example", "域名", "用户昵称", "禁言")
	if a := w.click(reX, confirm.MessageID, w.btn(confirm, "确认提交")); a != "" {
		t.Fatalf("edit confirm refused: %s", a)
	}
	got = w.webRules(reX, reG1)
	if len(got) != 1 || got[0].ID != id || got[0].Pattern != "新域名.example" || got[0].Kind != "domain" ||
		got[0].Scope != "nickname" || got[0].Action != "mute" || got[0].Mode != "direct" {
		t.Fatalf("after edit, web reads %+v (want ID %s kept)", got, id)
	}

	// Delete asks again; cancelling keeps the rule.
	page = w.panel(reX)
	detail = w.openDetail(reX, page, "新域名")
	if a := w.click(reX, detail.MessageID, w.btn(detail, "删除")); a != "" {
		t.Fatalf("delete start refused: %s", a)
	}
	ask := w.panel(reX)
	if !strings.Contains(ask.Text, "确认删除") {
		t.Fatalf("delete must ask for a second confirmation: %s", ask.Text)
	}
	if n := len(w.webRules(reX, reG1)); n != 1 {
		t.Fatalf("rule removed before the second confirmation: %d", n)
	}
	if a := w.click(reX, ask.MessageID, w.btn(ask, "取消")); a != "" {
		t.Fatalf("cancel refused: %s", a)
	}
	if n := len(w.webRules(reX, reG1)); n != 1 {
		t.Fatalf("cancel removed the rule: %d", n)
	}
	page = w.panel(reX)
	detail = w.openDetail(reX, page, "新域名")
	_ = w.click(reX, detail.MessageID, w.btn(detail, "删除"))
	ask = w.panel(reX)
	if a := w.click(reX, ask.MessageID, w.btn(ask, "确认删除")); a != "" {
		t.Fatalf("delete confirm refused: %s", a)
	}
	if got := w.webRules(reX, reG1); len(got) != 0 {
		t.Fatalf("after delete, web reads %+v", got)
	}
	if n := len(w.webRules(reY, reG2)); n != 0 {
		t.Fatalf("group B changed: %d", n)
	}
}

func (w *reWorld) openDetail(user int64, page reMsg, contains string) reMsg {
	w.t.Helper()
	if a := w.click(user, page.MessageID, w.btn(page, contains)); a != "" {
		w.t.Fatalf("open detail refused: %s", a)
	}
	return w.panel(user)
}

var _ = model.ModerationRule{}
