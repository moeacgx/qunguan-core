package core

import (
	"context"
	"strings"
	"testing"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

func TestGroupCommandsCleanSourceAndReply(t *testing.T) {
	w := newPWWorld(t)
	w.sayAs(pwG1, pwAdmin, "/mute "+itoa(pwTarget)+" 5")
	if !w.said("已限制发言 5 分钟") {
		t.Fatalf("mute reply missing: %v", w.sent)
	}
	if got := w.count("deleteMessage"); got != 1 {
		t.Fatalf("command message deletes = %d, want 1", got)
	}

	now := time.Now()
	var scheduled bool
	for _, task := range w.st.DueMessageDeletions(now.Add(32 * time.Second)) {
		delay := task.DueAt.Sub(now)
		if task.ChatID == pwG1 && delay >= 29*time.Second && delay <= 31*time.Second {
			scheduled = true
		}
	}
	if !scheduled {
		t.Fatal("command reply was not scheduled for auto deletion")
	}
}

func TestGroupStartHintCleansUpAndPanelIsIgnored(t *testing.T) {
	w := newPWWorld(t)
	w.sayAs(pwG1, pwAdmin, "/start")
	if !w.said("请在私聊里发送 /start，群里只处理 /mute、/unmute、/kick 和回复 /ban。") {
		t.Fatalf("group start hint missing: %v", w.sent)
	}
	if got := w.count("deleteMessage"); got != 1 {
		t.Fatalf("group start command deletes = %d, want 1", got)
	}

	before := len(w.sent)
	w.sayAs(pwG1, pwAdmin, "/panel")
	if len(w.sent) != before {
		t.Fatalf("group /panel should be ignored: %v", w.sent[before:])
	}
	if got := w.count("deleteMessage"); got != 1 {
		t.Fatalf("ignored /panel was deleted: %d", got)
	}
}

func TestGroupCommandsAddressedToOtherBotAreNotExecutedOrDeleted(t *testing.T) {
	commands := []string{
		"/mute@OtherBot " + itoa(pwTarget) + " 5",
		"/kick@OtherBot " + itoa(pwTarget),
		"/unmute@OtherBot " + itoa(pwTarget),
		"/start@OtherBot",
	}
	for _, text := range commands {
		t.Run(strings.Fields(text)[0], func(t *testing.T) {
			w := newPWWorld(t)
			w.sayAs(pwG1, pwAdmin, text)
			if w.count("restrictChatMember") != 0 || w.count("banChatMember") != 0 || w.count("deleteMessage") != 0 {
				t.Fatalf("command addressed to other bot ran or was deleted: restrict=%d ban=%d delete=%d",
					w.count("restrictChatMember"), w.count("banChatMember"), w.count("deleteMessage"))
			}
			if w.said("已限制发言") || w.said("已踢出") || w.said("已解除限制") || w.said("请在私聊里发送 /start") {
				t.Fatalf("command addressed to other bot replied: %v", w.sent)
			}
		})
	}

	w := newPWWorld(t)
	w.svc.HandleUpdate(context.Background(), tg.Update{Message: &tg.Message{
		MessageID: 77, From: &tg.User{ID: pwAdmin, FirstName: "管"},
		Chat:    tg.Chat{ID: pwG1, Type: "supergroup"},
		Caption: "/mute@OtherBot " + itoa(pwTarget) + " 5",
		Photo:   []tg.MediaFile{{UniqueID: "photo"}},
	}})
	if w.count("restrictChatMember") != 0 || w.count("deleteMessage") != 0 {
		t.Fatalf("caption command addressed to other bot ran or was deleted: restrict=%d delete=%d",
			w.count("restrictChatMember"), w.count("deleteMessage"))
	}
}

func TestOrdinaryMemberGroupCommandsEnterRateLimit(t *testing.T) {
	for _, text := range []string{"/mute 违禁词", "/kick 123", "/start 违禁词"} {
		t.Run(text, func(t *testing.T) {
			w := newPWWorld(t)
			w.settings(pwG1, func(s *model.Settings) {
				s.MessageCheckEnabled = true
				s.RateLimit = model.RateLimit{Enabled: true, WindowSeconds: 60, MaxMessages: 1, Action: "delete"}
			})
			st := w.st.Settings(pwG1)
			w.svc.consumeRateLimit(time.Now(), pwG1, pwTarget, 10, st.RateLimit)
			w.sayAs(pwG1, pwTarget, text)
			if w.count("deleteMessage") != 1 {
				t.Fatalf("ordinary member command did not enter rate limit: deletes=%d sent=%v", w.count("deleteMessage"), w.sent)
			}
			if w.count("restrictChatMember") != 0 || w.count("banChatMember") != 0 ||
				w.said("已限制发言") || w.said("已踢出") || w.said("请在私聊里发送 /start") || w.said("管理权限") {
				t.Fatalf("ordinary member command triggered admin action or reply: sent=%v", w.sent)
			}
		})
	}
}

func TestGroupMuteAcceptsPlainAndSuffixedMinutes(t *testing.T) {
	for _, text := range []string{"/mute 30", "/mute 30m", "/mute 30M"} {
		t.Run(text, func(t *testing.T) {
			w := newPWWorld(t)
			w.svc.HandleUpdate(context.Background(), tg.Update{Message: &tg.Message{
				MessageID: 88, From: &tg.User{ID: pwAdmin, FirstName: "管"},
				Chat:           tg.Chat{ID: pwG1, Type: "supergroup"},
				Text:           text,
				ReplyToMessage: &tg.Message{MessageID: 87, From: &tg.User{ID: pwTarget, FirstName: "路人"}},
			}})
			call, ok := w.last("restrictChatMember")
			if !ok || call.User != pwTarget {
				t.Fatalf("mute call = %+v ok=%v", call, ok)
			}
			muteUntilNear(t, call, 30)
			if !w.said("已限制发言 30 分钟") {
				t.Fatalf("mute reply missing: %v", w.sent)
			}
		})
	}

	w := newPWWorld(t)
	w.sayAs(pwG1, pwAdmin, "/mute "+itoa(pwTarget)+" 30m")
	call, ok := w.last("restrictChatMember")
	if !ok || call.User != pwTarget {
		t.Fatalf("explicit target mute call = %+v ok=%v", call, ok)
	}
	muteUntilNear(t, call, 30)
}

func TestGroupMuteWithoutDurationDefaultsToPermanent(t *testing.T) {
	for _, cmd := range []string{"/mute", "/mute@Nex321Bot"} {
		t.Run(cmd, func(t *testing.T) {
			w := newPWWorld(t)
			w.svc.setBotIdentity(tg.User{ID: pwBot, IsBot: true, Username: "Nex321Bot"})
			w.svc.HandleUpdate(context.Background(), tg.Update{Message: &tg.Message{
				MessageID:      92,
				From:           &tg.User{ID: pwAdmin, FirstName: "管"},
				Chat:           tg.Chat{ID: pwG1, Type: "supergroup"},
				Text:           cmd,
				ReplyToMessage: &tg.Message{MessageID: 91, From: &tg.User{ID: pwTarget, FirstName: "路人"}},
			}})
			call, ok := w.last("restrictChatMember")
			if !ok || call.User != pwTarget || call.Until != 0 {
				t.Fatalf("permanent mute call = %+v ok=%v, want until=0", call, ok)
			}
			if !w.said("已永久限制发言") {
				t.Fatalf("permanent mute reply missing: %v", w.sent)
			}
		})
	}

	w := newPWWorld(t)
	w.sayAs(pwG1, pwAdmin, "/mute "+itoa(pwTarget))
	call, ok := w.last("restrictChatMember")
	if !ok || call.User != pwTarget || call.Until != 0 {
		t.Fatalf("explicit id permanent mute call = %+v ok=%v, want until=0", call, ok)
	}
	if !w.said("已永久限制发言") {
		t.Fatalf("explicit id permanent mute reply missing: %v", w.sent)
	}
}

func TestGroupCommandDeleteFailureSchedulesRetry(t *testing.T) {
	w := newPWWorld(t)
	w.fail["deleteMessage"] = true
	w.sayAs(pwG1, pwAdmin, "/mute "+itoa(pwTarget)+" 5")
	if w.count("deleteMessage!failed") != 1 {
		t.Fatalf("delete failure calls = %d", w.count("deleteMessage!failed"))
	}
	found := false
	for _, task := range w.st.DueMessageDeletions(time.Now().Add(time.Second)) {
		if task.ChatID == pwG1 && task.MessageID == 55 {
			found = true
		}
	}
	if !found {
		t.Fatal("failed command delete was not scheduled for cleanup retry")
	}
}
