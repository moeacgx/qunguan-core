package web

import (
	"encoding/json"
	"strings"
	"testing"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

// Private-panel penalties and join-request screening, driven button by button against a
// fake Bot API, then read back through the real HTTP handler as the same identity.

type webPolicyView struct {
	Penalties map[string]model.Penalty
	Join      model.JoinRequestScreening
}

func (w *reWorld) policyOf(user, chat int64) webPolicyView {
	w.t.Helper()
	rec := w.do("GET", chatPath(chat), w.tok[user], nil)
	if rec.Code != 200 {
		w.t.Fatalf("GET chat %d as %d: %d %s", chat, user, rec.Code, rec.Body.String())
	}
	var view struct {
		Settings struct {
			Penalties map[string]model.Penalty   `json:"penalties"`
			Join      model.JoinRequestScreening `json:"join_request_screening"`
		} `json:"settings"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &view); err != nil {
		w.t.Fatal(err)
	}
	return webPolicyView{Penalties: view.Settings.Penalties, Join: view.Settings.Join}
}

// openPolicyPage walks /start -> choose group -> the named home button.
func (w *reWorld) openPolicyPage(user, chat int64, entry string) reMsg {
	w.t.Helper()
	w.say(user, "/start", 0)
	p := w.panel(user)
	if a := w.click(user, p.MessageID, "sel:"+itoa64(chat)); a != "" {
		w.t.Fatalf("select group refused: %s", a)
	}
	p = w.panel(user)
	if a := w.click(user, p.MessageID, w.btn(p, entry)); a != "" {
		w.t.Fatalf("open %s refused: %s", entry, a)
	}
	return w.panel(user)
}

func itoa64(v int64) string {
	b, _ := json.Marshal(v)
	return string(b)
}

func (w *reWorld) press(user int64, page reMsg, label string) string {
	w.t.Helper()
	return w.click(user, page.MessageID, w.btn(page, label))
}

func TestPolicyPanelButtonToWebReadbackAndBack(t *testing.T) {
	w := newReWorld(t)
	page := w.openPolicyPage(reX, reG1, "关键词")
	if !strings.Contains(page.Text, "南港值班群") || !strings.Contains(page.Text, "ID：-1006001") || !strings.Contains(page.Text, "关键词：") {
		t.Fatalf("penalty list: %s", page.Text)
	}
	if a := w.press(reX, page, "违规处置"); a != "" {
		t.Fatalf("open kind: %s", a)
	}
	kind := w.panel(reX)
	if !strings.Contains(kind.Text, "当前：未设置") {
		t.Fatalf("kind page: %s", kind.Text)
	}
	if a := w.press(reX, kind, "禁言 60 分钟"); a != "" {
		t.Fatalf("set mute: %s", a)
	}
	after := w.panel(reX)
	if !strings.Contains(after.Text, "当前：禁言 60 分钟") {
		t.Fatalf("redraw after set: %s", after.Text)
	}

	// Same identity reads it through Web; the other group did not move.
	got := w.policyOf(reX, reG1)
	if len(got.Penalties) != 1 || got.Penalties[model.PenaltyKeyword] != (model.Penalty{Action: model.PenaltyMute, MuteMinutes: 60}) {
		t.Fatalf("web read after button: %+v", got.Penalties)
	}
	if other := w.policyOf(reY, reG2); len(other.Penalties) != 0 || len(w.st.Settings(reG2).Penalties) != 0 {
		t.Fatalf("group B changed: %+v", other.Penalties)
	}

	// Reverse: Web changes it first; the old page's button must not overwrite it.
	rec := w.putSettingsRaw(reX, reG1, map[string]any{
		"penalties":          map[string]any{"keyword": map[string]any{"action": "ban", "mute_minutes": 0}},
		"expected_penalties": map[string]any{"keyword": map[string]any{"action": "mute", "mute_minutes": 60}},
	})
	if rec.Code != 200 {
		t.Fatalf("web write: %d %s", rec.Code, rec.Body.String())
	}
	if a := w.press(reX, after, "踢出可重进"); !strings.Contains(a, "已在别处被修改") {
		t.Fatalf("stale button was not refused as a conflict: %q", a)
	}
	if got := w.policyOf(reX, reG1).Penalties[model.PenaltyKeyword]; got.Action != model.PenaltyBan {
		t.Fatalf("conflict overwrote the web value: %+v", got)
	}
	fresh := w.panel(reX)
	if !strings.Contains(fresh.Text, "当前：封禁至解封") {
		t.Fatalf("redraw after conflict shows stale value: %s", fresh.Text)
	}

	// A button from the redrawn page works; then clearing returns to not set.
	if a := w.press(reX, fresh, "踢出可重进"); a != "" {
		t.Fatalf("set kick: %s", a)
	}
	if got := w.policyOf(reX, reG1).Penalties[model.PenaltyKeyword]; got.Action != model.PenaltyKick || got.MuteMinutes != 0 {
		t.Fatalf("web read after kick: %+v", got)
	}
	if a := w.press(reX, w.panel(reX), "恢复未设置"); a != "" {
		t.Fatalf("clear: %s", a)
	}
	if got := w.policyOf(reX, reG1); len(got.Penalties) != 0 {
		t.Fatalf("clear left %+v", got.Penalties)
	}
}

func TestPolicyPanelStaleForeignAndRevokedButtonsWriteNothing(t *testing.T) {
	w := newReWorld(t)
	page := w.openPolicyPage(reX, reG1, "广告识别")
	w.press(reX, page, "违规处置")
	kind := w.panel(reX)
	data := w.btn(kind, "踢出可重进")

	if a := w.click(reX, kind.MessageID+50, data); !strings.Contains(a, "过期") {
		t.Fatalf("other message: %q", a)
	}
	w.say(reY, "/start", 0)
	if a := w.click(reY, w.panel(reY).MessageID, data); a == "" {
		t.Fatal("another admin's page accepted this group's button")
	}
	if a := w.click(reY, kind.MessageID, data); a == "" {
		t.Fatal("a foreign message id was accepted")
	}
	if got := w.policyOf(reX, reG1); len(got.Penalties) != 0 {
		t.Fatalf("refused buttons wrote: %+v", got.Penalties)
	}

	w.setMember(reG1, tg.ChatMember{Status: "member", User: tg.User{ID: reX, FirstName: "管"}, CanSendMessages: true})
	if a := w.click(reX, kind.MessageID, data); !strings.Contains(a, "权限") {
		t.Fatalf("revoked admin: %q", a)
	}
	w.setMember(reG1, adminMember(reX))
	if got := w.policyOf(reX, reG1); len(got.Penalties) != 0 {
		t.Fatalf("revoked admin wrote: %+v", got.Penalties)
	}
}

func TestPolicyPanelJoinRequestScreening(t *testing.T) {
	w := newReWorld(t)
	page := w.openPolicyPage(reX, reG1, "入群申请审核")
	if !strings.Contains(page.Text, "南港值班群") || !strings.Contains(page.Text, "入群申请审核：关") {
		t.Fatalf("screening page: %s", page.Text)
	}
	if a := w.press(reX, page, "直接＋JEV"); a != "" {
		t.Fatalf("nickname: %s", a)
	}

	// The bot has no invite right: switching on is refused and nothing is written.
	if a := w.press(reX, w.panel(reX), "申请审核"); !strings.Contains(a, "邀请") {
		t.Fatalf("enable without invite right: %q", a)
	}
	if got := w.policyOf(reX, reG1).Join; got.Enabled || !got.CheckNickname {
		t.Fatalf("after refused enable: %+v", got)
	}

	bot := w.botMember()
	bot.CanInviteUsers = true
	w.setMember(reG1, bot)
	if a := w.press(reX, w.panel(reX), "申请审核"); a != "" {
		t.Fatalf("enable: %s", a)
	}
	want := model.JoinRequestScreening{Enabled: true, CheckNickname: true}
	if got := w.policyOf(reX, reG1).Join; got != want {
		t.Fatalf("web read after enable: %+v", got)
	}
	if other := w.policyOf(reY, reG2).Join; other != (model.JoinRequestScreening{}) {
		t.Fatalf("group B changed: %+v", other)
	}

	// Reverse: Web turns the bio check on; the older page must not undo it.
	old := w.panel(reX)
	rec := w.putSettingsRaw(reX, reG1, map[string]any{
		"join_request_screening":          map[string]any{"check_bio": true},
		"expected_join_request_screening": map[string]any{"enabled": true, "check_nickname": true, "check_bio": false},
	})
	if rec.Code != 200 {
		t.Fatalf("web write: %d %s", rec.Code, rec.Body.String())
	}
	if a := w.press(reX, old, "直接＋JEV"); !strings.Contains(a, "已在别处被修改") {
		t.Fatalf("stale screening button: %q", a)
	}
	if got := w.policyOf(reX, reG1).Join; got != (model.JoinRequestScreening{Enabled: true, CheckNickname: true, CheckBio: true}) {
		t.Fatalf("conflict overwrote the web value: %+v", got)
	}
	if !strings.Contains(w.panel(reX).Text, "个人简介 · 生效") {
		t.Fatalf("redraw after conflict: %s", w.panel(reX).Text)
	}
}

func TestSpeakerRequirementsAcrossPanelAndWeb(t *testing.T) {
	w := newReWorld(t)
	page := w.openPolicyPage(reX, reG1, "发言检查")
	if a := w.press(reX, page, "头像要求"); a != "" {
		t.Fatal(a)
	}
	rec := w.putSettingsRaw(reX, reG1, map[string]any{"require_username": true})
	if rec.Code != 200 {
		t.Fatalf("保存用户名要求失败：%s", rec.Body.String())
	}
	got := decodeSettings(t, rec.Body.Bytes())
	if !got.RequireAvatar || !got.RequireUsername {
		t.Fatalf("两端修改应共存：%+v", got)
	}
	page = w.openPolicyPage(reX, reG1, "发言检查")
	if !strings.Contains(page.Text, "必须设置头像：开") || !strings.Contains(page.Text, "必须设置用户名：开") {
		t.Fatalf("私聊回读异常：%s", page.Text)
	}
	if other := w.st.Settings(reG2); other.RequireAvatar || other.RequireUsername {
		t.Fatal("另一群的发言条件发生变化")
	}
}
