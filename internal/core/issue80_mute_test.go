package core_test

import (
	"context"
	"testing"
	"time"

	"qunguan/internal/core"
	"qunguan/internal/jev"
	"qunguan/internal/model"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

type issue80Judge struct{ calls int }

func (j *issue80Judge) Judge(_ context.Context, req jev.Request) (jev.Result, error) {
	j.calls++
	return jev.Result{Action: "mute", Provider: jev.LocalProvider}, nil
}

func TestIssue80MuteLayering(t *testing.T) {
	for _, name := range []string{"restore_prior", "preserve_external_update", "keep_external_full_mute", "respect_live_group_permissions", "preserve_prior_deadline"} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			_, st, fake, path := newIssue2(t)
			judge := &issue80Judge{}
			svc, err := core.New(st, fake, judge, core.Options{})
			if err != nil {
				t.Fatal(err)
			}
			group := widePerms()
			seedIssue2(t, st, fake, v2G1, "supergroup", "A", group, "math")
			admin := tg.User{ID: v2Admin}
			user := tg.User{ID: 90080}
			fake.put(v2G1, tg.ChatMember{User: admin, Status: "administrator", CanRestrictMembers: true, CanManageChat: true})
			settings := st.Settings(v2G1)
			settings.VerifyEnabled = false
			settings.MessageCheckEnabled = true
			if err := st.PutSettings(settings); err != nil {
				t.Fatal(err)
			}
			prior := group
			prior.CanSendPhotos = false
			priorUntil := int64(0)
			if name == "preserve_prior_deadline" {
				priorUntil = time.Now().Add(5 * time.Hour).Unix()
			}
			member := tg.ChatMember{User: user}
			applyPerms(&member, prior, priorUntil)
			if name == "keep_external_full_mute" {
				applyPerms(&member, model.ClosedPermissions(), 0)
			}
			fake.put(v2G1, member)
			started := time.Now()
			if err := svc.Mute(ctx, admin.ID, v2G1, user.ID, 240); err != nil {
				t.Fatal(err)
			}
			if name == "keep_external_full_mute" {
				if len(fake.restricts) != 0 {
					t.Errorf("admin rewrote permanent external mute: %+v", fake.restricts)
				}
			} else {
				if len(fake.restricts) != 1 {
					t.Fatalf("admin restrict calls: %+v", fake.restricts)
				}
				call := fake.restricts[0]
				end := started.Add(4 * time.Hour).Unix()
				if priorUntil > end {
					end = priorUntil
				}
				if call.chat != v2G1 || call.user != user.ID || call.perms != model.ClosedPermissions() || call.until < end || call.until > end+2 {
					t.Errorf("unexpected admin mute: %+v, expected until %d", call, end)
				}
				member = fake.members[v2G1][user.ID]
				if member.CanSendMessages || member.CanSendPhotos || member.UntilDate != call.until {
					t.Errorf("effective admin mute: %+v", member)
				}
			}
			before := len(fake.restricts)
			svc.HandleUpdate(ctx, tg.Update{Message: &tg.Message{MessageID: 80, Chat: tg.Chat{ID: v2G1, Type: "supergroup"}, From: &user, Text: "issue80"}})
			if judge.calls != 1 {
				t.Fatalf("JEV calls = %d", judge.calls)
			}
			for _, call := range fake.restricts[before:] {
				if call.chat != v2G1 || call.user != user.ID || call.perms != model.ClosedPermissions() || (member.UntilDate == 0 && call.until != 0) || (call.until != 0 && call.until < member.UntilDate) {
					t.Errorf("JEV overwrote stronger restriction: %+v, original cutoff %d", call, member.UntilDate)
				}
			}
			current := fake.members[v2G1][user.ID]
			if current.CanSendMessages || current.CanSendPhotos || (member.UntilDate == 0 && current.UntilDate != 0) || (current.UntilDate != 0 && current.UntilDate < member.UntilDate) {
				t.Errorf("JEV changed effective stronger restriction: %+v", current)
			}
			if name == "preserve_external_update" {
				prior.CanSendVideos = false
				applyPerms(&member, prior, time.Now().Add(time.Hour).Unix())
				fake.put(v2G1, member)
			}
			if name == "respect_live_group_permissions" {
				group.CanSendVideos = false
				fake.setPerms(v2G1, "supergroup", &group)
				prior.CanSendVideos = false
			}
			// Reload persisted state so the original restrictions survive a process restart.
			st, err = store.Open(path)
			if err != nil {
				t.Fatal(err)
			}
			svc, err = core.New(st, fake, judge, core.Options{})
			if err != nil {
				t.Fatal(err)
			}
			before = len(fake.restricts)
			err = svc.Unmute(ctx, admin.ID, v2G1, user.ID)
			current = fake.members[v2G1][user.ID]
			if name == "preserve_external_update" || name == "keep_external_full_mute" {
				if err == nil || len(fake.restricts) != before || current != member {
					t.Errorf("external restriction overwritten: current=%+v err=%v", current, err)
				}
				return
			}
			if err != nil || len(fake.restricts) != before+1 {
				t.Fatalf("unmute err=%v calls=%+v", err, fake.restricts[before:])
			}
			if got := fake.restricts[before]; got != (v2Restrict{chat: v2G1, user: user.ID, perms: prior, until: priorUntil}) {
				t.Errorf("unmute request=%+v; want perms=%+v until=%d", got, prior, priorUntil)
			}
			if !current.CanSendMessages || current.CanSendPhotos || current.CanSendVideos != prior.CanSendVideos || current.UntilDate != priorUntil {
				t.Errorf("effective permissions after unmute: %+v", current)
			}
		})
	}
}
