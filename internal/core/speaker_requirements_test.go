package core

import (
	"context"
	"strings"
	"testing"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

func TestSpeakerRequirements(t *testing.T) {
	for _, tc := range []struct {
		name             string
		avatar, username bool
		photos           int
		handle, missing  string
	}{
		{"全部关闭", false, false, 0, "", ""},
		{"仅头像且满足", true, false, 1, "", ""},
		{"仅用户名且满足", false, true, 0, "user", ""},
		{"仅头像且缺失", true, false, 0, "user", "头像"},
		{"仅用户名且缺失", false, true, 1, "", "Telegram 用户名"},
		{"都缺失", true, true, 0, "", "头像和Telegram 用户名"},
		{"仅缺头像", true, true, 0, "user", "头像"},
		{"仅缺用户名", true, true, 1, "", "Telegram 用户名"},
		{"均满足", true, true, 1, "user", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := newPWWorld(t)
			w.photoCount = tc.photos
			w.settings(pwG1, func(st *model.Settings) {
				st.MessageCheckEnabled = true
				st.RequireAvatar, st.RequireUsername = tc.avatar, tc.username
				st.Penalties[model.PenaltyMessage] = model.Penalty{Action: "mute", MuteMinutes: 37}
			})
			w.svc.HandleUpdate(context.Background(), tg.Update{Message: &tg.Message{
				MessageID: 12, Text: "你好", Chat: tg.Chat{ID: pwG1, Type: "supergroup"},
				From: &tg.User{ID: pwTarget, FirstName: "成员", Username: tc.handle},
			}})
			if (w.count("getUserProfilePhotos") == 1) != tc.avatar {
				t.Fatal("头像查询次数不符")
			}
			if tc.missing == "" {
				if w.writes() != 0 || w.said("未满足") {
					t.Fatal("资料符合要求时不应处罚或提示")
				}
				return
			}
			if !w.said("请设置"+tc.missing+"。") || w.count("restrictChatMember") != 1 || w.jevCount() != 0 {
				t.Fatalf("缺失项或处罚次数不符：%v，%v", w.sent, w.calls)
			}
			c, _ := w.last("restrictChatMember")
			muteUntilNear(t, c, 37)
		})
	}
}

func TestSpeakerAvatarFailureIsUnknown(t *testing.T) {
	w := newPWWorld(t)
	w.fail["getUserProfilePhotos"] = true
	w.settings(pwG1, func(st *model.Settings) {
		st.MessageCheckEnabled, st.RequireAvatar = true, true
		st.Penalties[model.PenaltyMessage] = model.Penalty{Action: "ban"}
	})
	w.say(pwG1, "普通发言")
	if w.writes() != 0 || !strings.Contains(w.logDetail(pwG1, "skipped_unavailable"), "头像查询失败") {
		t.Fatal("查询失败时不应判为缺头像")
	}
	w.settings(pwG1, func(st *model.Settings) { st.RequireUsername = true })
	w.say(pwG1, "普通发言")
	if !w.said("请设置Telegram 用户名。") || w.count("banChatMember") != 1 || w.count("unbanChatMember") != 0 {
		t.Fatal("用户名检查应独立生效")
	}
}
