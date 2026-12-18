package core

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"
)

// 用实际的 Bot 回调开始，在小程序共用的服务选择群组，再回到私聊确认。
func TestCloneAcrossClients(t *testing.T) {
	w := newIssue5(t)
	w.setMember(i5G2, i5Person(i5A, "管理员", "administrator"))
	const third int64 = -1005004
	w.join(third, "supergroup", "三群", i5A)
	src := w.st.Settings(i5G1)
	src.WelcomeText = "仅来源群的欢迎语"
	src.VerifyTimeoutSec = 300
	src.Keywords = []string{"甲", "乙"}
	src.AntiSpam.Allow = []int64{11}
	src.AntiSpam.Filters = map[string]bool{"link": true}
	src.SpeechChecks.RequireChannel = -1001234
	src.SpeechChecks.NicknameWords = []string{"丙"}
	if err := w.st.PutSettings(src); err != nil {
		t.Fatal(err)
	}
	saved := w.st.Settings(i5G1)
	dst := w.st.Settings(i5G2)
	dst.Keywords = []string{"乙", "丁"}
	dst.AntiSpam.Allow = []int64{22}
	dst.SpeechChecks.RequireChannel = -1007777
	dst.WelcomeText = "二群自己的欢迎语"
	if err := w.st.PutSettings(dst); err != nil {
		t.Fatal(err)
	}
	w.say(i5A, "/start")
	w.click(i5A, i5A, w.panel(i5A).MessageID, "sel:"+itoa(i5G1))
	w.click(i5A, i5A, w.panel(i5A).MessageID, "cl:"+itoa(i5G1)+":open")
	if !strings.Contains(w.panel(i5A).Text, "选配置") {
		t.Fatal("私聊入口不可用")
	}
	var view CloneView
	step := func(action, key string, target int64) {
		t.Helper()
		next, err := w.svc.CloneSettings(context.Background(), i5A, i5G1, CloneCommand{Action: action, Key: key, Target: target, Revision: view.Revision})
		if err != nil {
			t.Fatal(action, err)
		}
		view = next
	}
	step("open", "", 0)
	step("clear", "", 0)
	for _, key := range []string{"duration", "greeting", "words", "names", "filters"} {
		step("field", key, 0)
	}
	step("targets", "", 0)
	if len(view.Targets) != 2 || view.targetByID(i5Ch) != nil || view.targetByID(i5G1) != nil {
		t.Fatal("候选群包含来源群或频道")
	}
	step("all", "", 0)
	step("preview", "", 0)
	step("change", "greeting", i5G2)
	before := w.st.Settings(i5G2)
	if before.VerifyTimeoutSec != 60 {
		t.Fatal("预览阶段写入了设置")
	}
	other := w.st.Settings(third)
	other.WelcomeText = "刚更新"
	if err := w.st.PutSettings(other); err != nil {
		t.Fatal(err)
	}
	stale := view.Revision
	w.click(i5A, i5A, w.panel(i5A).MessageID, "cl:"+itoa(i5G1)+":open")
	var apply string
	for _, row := range w.panel(i5A).Markup.InlineKeyboard {
		for _, b := range row {
			if strings.Contains(b.CallbackData, ":apply:") {
				apply = b.CallbackData
			}
		}
	}
	if apply == "" {
		t.Fatal("Bot 未同步小程序的预览")
	}
	w.click(i5A, i5A, w.panel(i5A).MessageID, apply)
	step("open", "", 0)
	if view.Stage != "result" || view.targetByID(third).Reason == "" || view.targetByID(i5G2).Applied != 4 {
		t.Fatalf("未得到逐群结果 %+v", view.Targets)
	}
	after := w.st.Settings(i5G2)
	if after.VerifyTimeoutSec != 300 || after.WelcomeText != before.WelcomeText || !slices.Equal(after.Keywords, []string{"乙", "丁", "甲"}) || after.SpeechChecks.RequireChannel != before.SpeechChecks.RequireChannel || !slices.Equal(after.AntiSpam.Allow, before.AntiSpam.Allow) || !after.AntiSpam.Filters["link"] || !slices.Equal(after.SpeechChecks.NicknameWords, []string{"丙"}) {
		t.Fatal("选择性复制结果不符")
	}
	if w.st.Settings(third).WelcomeText != "刚更新" || !reflect.DeepEqual(saved, w.st.Settings(i5G1)) {
		t.Fatal("误写来源群或覆盖了并发修改")
	}
	if _, err := w.svc.CloneSettings(context.Background(), i5A, i5G1, CloneCommand{Action: "apply", Revision: stale}); err == nil {
		t.Fatal("旧预览可重复执行")
	}
}

func TestCloneRevokedAndIsolated(t *testing.T) {
	w := newIssue5(t)
	w.setMember(i5G2, i5Person(i5A, "管理员", "administrator"))
	base := w.st.Settings(i5G1)
	base.VerifyTimeoutSec = 600
	if err := w.st.PutSettings(base); err != nil {
		t.Fatal(err)
	}
	var v CloneView
	for _, cmd := range []CloneCommand{{Action: "open"}, {Action: "targets"}, {Action: "target", Target: i5G2}, {Action: "preview"}} {
		cmd.Revision = v.Revision
		next, err := w.svc.CloneSettings(context.Background(), i5A, i5G1, cmd)
		if err != nil {
			t.Fatal(err)
		}
		v = next
	}
	if _, err := w.svc.CloneSettings(context.Background(), i5B, i5G1, CloneCommand{Action: "apply", Revision: v.Revision}); err == nil {
		t.Fatal("他人提交了预览")
	}
	w.setMember(i5G2, i5Person(i5A, "成员", "member"))
	done, err := w.svc.CloneSettings(context.Background(), i5A, i5G1, CloneCommand{Action: "apply", Revision: v.Revision})
	if err != nil || done.targetByID(i5G2).Reason == "" || w.st.Settings(i5G2).VerifyTimeoutSec == 600 {
		t.Fatal("未拦截预览后失权的写入")
	}
}
