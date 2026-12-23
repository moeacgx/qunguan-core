package core

import (
	"context"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"qunguan/internal/jev"
	"qunguan/internal/model"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

const (
	actBot        int64 = 910000001
	actG1         int64 = -1003001
	actG2         int64 = -1003002
	actChannel    int64 = -1003003
	actAdmin      int64 = 41001
	actAdminB     int64 = 41002
	actNoRestrict int64 = 41003
	actTarget     int64 = 42001
	actOther      int64 = 42002
)

func TestIssue4MuteUnmuteKickStayInOneChat(t *testing.T) {
	ctx := context.Background()
	svc, st, fake := newActionSvc(t)
	seedActionChat(t, st, fake, actG1, "supergroup", "甲群")
	seedActionChat(t, st, fake, actG2, "supergroup", "乙群")
	narrow := model.Permissions{CanSendMessages: true, CanInviteUsers: true}
	if err := svc.SetMemberPerms(ctx, actAdmin, actG1, narrow); err != nil {
		t.Fatal(err)
	}
	fake.reset()

	if err := svc.Mute(ctx, actAdmin, actG1, actTarget, 15); err != nil {
		t.Fatal(err)
	}
	if len(fake.restricts) != 1 {
		t.Fatalf("restricts = %+v", fake.restricts)
	}
	got := fake.restricts[0]
	if got.chat != actG1 || got.user != actTarget {
		t.Fatalf("mute landed on chat %d user %d", got.chat, got.user)
	}
	if got.perms != model.ClosedPermissions() {
		t.Fatalf("mute perms = %+v", got.perms)
	}
	if !nearUntil(got.until, 15*time.Minute) {
		t.Fatalf("mute until %d", got.until)
	}
	if len(fake.bans) != 0 || len(fake.chatPerms) != 0 {
		t.Fatal("mute kicked or changed the whole group")
	}
	if st.Settings(actG1).MemberPerms != narrow || st.Settings(actG2).MemberPerms != model.FullPermissions() {
		t.Fatal("mute overwrote member permissions")
	}

	fake.reset()
	if err := svc.Unmute(ctx, actAdmin, actG1, actTarget); err != nil {
		t.Fatal(err)
	}
	if len(fake.restricts) != 1 || fake.restricts[0].chat != actG1 || fake.restricts[0].user != actTarget {
		t.Fatalf("unmute = %+v", fake.restricts)
	}
	if fake.restricts[0].perms != narrow || fake.restricts[0].until != 0 {
		t.Fatalf("unmute widened permissions: %+v until %d", fake.restricts[0].perms, fake.restricts[0].until)
	}
	if fake.restricts[0].perms == model.FullPermissions() {
		t.Fatal("unmute used full permissions")
	}

	fake.reset()
	if err := svc.Kick(ctx, actAdmin, actG1, actOther); err != nil {
		t.Fatal(err)
	}
	if len(fake.bans) != 1 || fake.bans[0] != (actPair{actG1, actOther}) {
		t.Fatalf("bans = %+v", fake.bans)
	}
	if len(fake.unbans) != 1 || fake.unbans[0] != (actPair{actG1, actOther}) {
		t.Fatalf("unbans = %+v", fake.unbans)
	}
	if len(fake.restricts) != 0 {
		t.Fatal("kick muted instead of removing")
	}
	if logsOutcome(st, actG2, "punished_mute") || logsOutcome(st, actG2, "punished_kick") {
		t.Fatal("group 2 received a punishment log")
	}
}

func TestIssue4UnmuteDoesNotWidenClosedGroup(t *testing.T) {
	ctx := context.Background()
	svc, st, fake := newActionSvc(t)
	seedActionChat(t, st, fake, actG1, "supergroup", "甲群")
	narrow := model.Permissions{CanSendMessages: true}
	if err := svc.SetMemberPerms(ctx, actAdmin, actG1, narrow); err != nil {
		t.Fatal(err)
	}
	if err := svc.SetGroupOpen(ctx, actAdmin, actG1, false); err != nil {
		t.Fatal(err)
	}
	fake.reset()
	err := svc.Unmute(ctx, actAdmin, actG1, actTarget)
	if err == nil || !strings.Contains(err.Error(), "群已关闭") {
		t.Fatalf("unmute while closed: %v", err)
	}
	if len(fake.restricts) != 0 || len(fake.bans) != 0 || len(fake.chatPerms) != 0 {
		t.Fatalf("closed unmute changed telegram: %+v %+v %+v", fake.restricts, fake.bans, fake.chatPerms)
	}
	if st.Settings(actG1).MemberPerms != narrow || !st.Settings(actG1).GroupClosed {
		t.Fatal("closed unmute overwrote the snapshot or opened the group")
	}
}

func TestIssue4PunishDeniedWithoutSideEffect(t *testing.T) {
	ctx := context.Background()
	tests := []struct {
		name string
		call func(*Service, *actTG) error
		want string
	}{
		{"missing chat", func(s *Service, _ *actTG) error {
			return s.Mute(ctx, actAdmin, -1003999, actTarget, 10)
		}, "聊天不存在"},
		{"member", func(s *Service, f *actTG) error {
			f.put(actG1, tg.ChatMember{Status: "member", User: tg.User{ID: actOther, FirstName: "路人"}})
			return s.Kick(ctx, actOther, actG1, actTarget)
		}, "管理权限"},
		{"admin without restrict", func(s *Service, f *actTG) error {
			f.put(actG1, tg.ChatMember{
				Status: "administrator", User: tg.User{ID: actNoRestrict, FirstName: "无禁言权"},
				CanManageChat: true, CanDeleteMessages: true,
			})
			return s.Mute(ctx, actNoRestrict, actG1, actTarget, 10)
		}, "你没有限制成员的权限"},
		{"bot cannot restrict", func(s *Service, f *actTG) error {
			f.put(actG1, actBotMember(false))
			return s.Unmute(ctx, actAdmin, actG1, actTarget)
		}, "机器人没有限制成员的权限"},
		{"bot left", func(s *Service, f *actTG) error {
			f.put(actG1, tg.ChatMember{Status: "left", User: tg.User{ID: actBot, IsBot: true, FirstName: "群管"}})
			return s.Kick(ctx, actAdmin, actG1, actTarget)
		}, "机器人已不在该聊天"},
		{"channel", func(s *Service, _ *actTG) error {
			return s.Mute(ctx, actAdmin, actChannel, actTarget, 10)
		}, "频道没有这项群功能"},
		{"cross chat", func(s *Service, f *actTG) error {
			f.put(actG2, tg.ChatMember{Status: "member", User: tg.User{ID: actAdmin, FirstName: "甲"}})
			return s.Mute(ctx, actAdmin, actG2, actTarget, 10)
		}, "管理权限"},
		{"self", func(s *Service, _ *actTG) error { return s.Mute(ctx, actAdmin, actG1, actAdmin, 10) }, "不能对自己执行"},
		{"bot target", func(s *Service, _ *actTG) error { return s.Kick(ctx, actAdmin, actG1, actBot) }, "不能对机器人执行"},
		{"other admin", func(s *Service, _ *actTG) error { return s.Mute(ctx, actAdmin, actG1, actAdminB, 10) }, "不能对管理员执行"},
		{"unknown member", func(s *Service, _ *actTG) error { return s.Unmute(ctx, actAdmin, actG1, 420099) }, "无法确认目标成员"},
		{"no target", func(s *Service, _ *actTG) error { return s.Kick(ctx, actAdmin, actG1, 0) }, "没有指定成员"},
		{"channel gate", func(s *Service, _ *actTG) error { return s.SetGroupOpen(ctx, actAdmin, actChannel, false) }, "频道没有这项群功能"},
		{"channel perms", func(s *Service, _ *actTG) error {
			return s.SetMemberPerms(ctx, actAdmin, actChannel, model.FullPermissions())
		}, "频道没有这项群功能"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, st, fake := newActionSvc(t)
			seedActionChat(t, st, fake, actG1, "supergroup", "甲群")
			seedActionChat(t, st, fake, actG2, "supergroup", "乙群")
			seedActionChat(t, st, fake, actChannel, "channel", "频道")
			fake.put(actG1, actAdminMember(actAdminB, "乙"))
			err := tt.call(svc, fake)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("got %v, want %q", err, tt.want)
			}
			if len(fake.restricts) != 0 || len(fake.bans) != 0 || len(fake.unbans) != 0 || len(fake.chatPerms) != 0 {
				t.Fatalf("denied action changed telegram: r=%+v b=%+v u=%+v p=%+v", fake.restricts, fake.bans, fake.unbans, fake.chatPerms)
			}
		})
	}
}

func TestIssue4APIFailureDoesNotSwapPunishment(t *testing.T) {
	ctx := context.Background()
	svc, st, fake := newActionSvc(t)
	seedActionChat(t, st, fake, actG1, "supergroup", "甲群")
	fake.failRestrict = true
	err := svc.Mute(ctx, actAdmin, actG1, actTarget, 10)
	if err == nil || !strings.Contains(err.Error(), "禁言接口失败") {
		t.Fatalf("mute api: %v", err)
	}
	if len(fake.bans) != 0 {
		t.Fatal("failed mute fell back to kick")
	}
	if logsOutcome(st, actG1, "punished_mute") {
		t.Fatal("failed mute was logged as punished")
	}

	fake.failBan = true
	err = svc.Kick(ctx, actAdmin, actG1, actTarget)
	if err == nil || !strings.Contains(err.Error(), "踢出接口失败") {
		t.Fatalf("kick api: %v", err)
	}
	if len(fake.unbans) != 0 {
		t.Fatal("failed ban still unbanned")
	}

	fake.reset()
	fake.failBan = false
	fake.failUnban = true
	err = svc.Kick(ctx, actAdmin, actG1, actOther)
	if err == nil || !strings.Contains(err.Error(), "解除封禁失败") {
		t.Fatalf("unban api: %v", err)
	}
	if len(fake.bans) != 1 || fake.bans[0].user != actOther {
		t.Fatalf("bans = %+v", fake.bans)
	}
}

func TestIssue4OpenRestoresSnapshotAndRepeatDoesNotOverwrite(t *testing.T) {
	ctx := context.Background()
	svc, st, fake := newActionSvc(t)
	seedActionChat(t, st, fake, actG1, "supergroup", "甲群")
	narrow := model.Permissions{CanSendMessages: true, CanSendPhotos: true}
	if err := svc.SetMemberPerms(ctx, actAdmin, actG1, narrow); err != nil {
		t.Fatal(err)
	}
	fake.reset()

	if err := svc.SetGroupOpen(ctx, actAdmin, actG1, false); err != nil {
		t.Fatal(err)
	}
	if st.Settings(actG1).MemberPerms != narrow || !st.Settings(actG1).GroupClosed {
		t.Fatalf("close stored %+v closed=%v", st.Settings(actG1).MemberPerms, st.Settings(actG1).GroupClosed)
	}
	if len(fake.chatPerms) != 1 || fake.chatPerms[0].perms != model.ClosedPermissions() || fake.chatPerms[0].chat != actG1 {
		t.Fatalf("close applied %+v", fake.chatPerms)
	}

	fake.reset()
	err := svc.SetGroupOpen(ctx, actAdmin, actG1, false)
	if err == nil || !strings.Contains(err.Error(), "群已经关闭") {
		t.Fatalf("second close: %v", err)
	}
	if len(fake.chatPerms) != 0 {
		t.Fatal("second close called telegram")
	}
	if st.Settings(actG1).MemberPerms != narrow {
		t.Fatal("second close overwrote the snapshot with the closed mask")
	}

	edited := model.Permissions{CanSendMessages: true, CanInviteUsers: true}
	fake.reset()
	if err := svc.SetMemberPerms(ctx, actAdmin, actG1, edited); err != nil {
		t.Fatal(err)
	}
	if len(fake.chatPerms) != 0 {
		t.Fatal("permission edit while closed was applied immediately")
	}
	if st.Settings(actG1).MemberPerms != edited || !st.Settings(actG1).GroupClosed {
		t.Fatal("closed permission edit did not stay staged")
	}

	if err := svc.SetGroupOpen(ctx, actAdmin, actG1, true); err != nil {
		t.Fatal(err)
	}
	if st.Settings(actG1).GroupClosed || st.Settings(actG1).MemberPerms != edited {
		t.Fatalf("open state %+v", st.Settings(actG1))
	}
	if len(fake.chatPerms) != 1 || fake.chatPerms[0].perms != edited {
		t.Fatalf("open applied %+v, want staged snapshot", fake.chatPerms)
	}

	fake.reset()
	err = svc.SetGroupOpen(ctx, actAdmin, actG1, true)
	if err == nil || !strings.Contains(err.Error(), "群已经是开启状态") {
		t.Fatalf("second open: %v", err)
	}
	if len(fake.chatPerms) != 0 || st.Settings(actG1).MemberPerms != edited {
		t.Fatal("second open overwrote permissions")
	}
}

func TestIssue4PermissionSyncFailureRollsBack(t *testing.T) {
	ctx := context.Background()
	svc, st, fake := newActionSvc(t)
	seedActionChat(t, st, fake, actG1, "supergroup", "甲群")
	narrow := model.Permissions{CanSendMessages: true}
	if err := svc.SetMemberPerms(ctx, actAdmin, actG1, narrow); err != nil {
		t.Fatal(err)
	}
	fake.failPerms = 1
	wider := model.Permissions{CanSendMessages: true, CanSendPhotos: true, CanPinMessages: true}
	err := svc.SetMemberPerms(ctx, actAdmin, actG1, wider)
	if err == nil || !strings.Contains(err.Error(), "同步群权限失败") {
		t.Fatalf("sync: %v", err)
	}
	if st.Settings(actG1).MemberPerms != narrow {
		t.Fatalf("failed sync kept %+v", st.Settings(actG1).MemberPerms)
	}

	fake.failPerms = 1
	err = svc.SetGroupOpen(ctx, actAdmin, actG1, false)
	if err == nil || !strings.Contains(err.Error(), "已保持原状态") {
		t.Fatalf("close sync: %v", err)
	}
	if st.Settings(actG1).GroupClosed || st.Settings(actG1).MemberPerms != narrow {
		t.Fatalf("failed close stored %+v closed=%v", st.Settings(actG1).MemberPerms, st.Settings(actG1).GroupClosed)
	}

	if err := svc.SetGroupOpen(ctx, actAdmin, actG1, false); err != nil {
		t.Fatal(err)
	}
	fake.failPerms = 1
	err = svc.SetGroupOpen(ctx, actAdmin, actG1, true)
	if err == nil || !strings.Contains(err.Error(), "已保持原状态") {
		t.Fatalf("open sync: %v", err)
	}
	if !st.Settings(actG1).GroupClosed || st.Settings(actG1).MemberPerms != narrow {
		t.Fatal("failed open dropped the snapshot or marked the group open")
	}
	if err := svc.SetGroupOpen(ctx, actAdmin, actG1, true); err != nil {
		t.Fatal(err)
	}
	if st.Settings(actG1).GroupClosed {
		t.Fatal("retry open did not clear the gate")
	}
	last := fake.chatPerms[len(fake.chatPerms)-1]
	if last.perms != narrow || last.chat != actG1 {
		t.Fatalf("retry open applied %+v", last)
	}
}

func TestIssue4GroupCommandsAndFailures(t *testing.T) {
	ctx := context.Background()
	svc, st, fake := newActionSvc(t)
	seedActionChat(t, st, fake, actG1, "supergroup", "甲群")
	seedActionChat(t, st, fake, actChannel, "channel", "频道")
	narrow := model.Permissions{CanSendMessages: true, CanSendAudios: true}
	if err := svc.SetMemberPerms(ctx, actAdmin, actG1, narrow); err != nil {
		t.Fatal(err)
	}
	fake.reset()

	svc.HandleUpdate(ctx, groupCmd(actG1, actAdmin, "/mute "+itoaAct(actTarget)+" 50000", nil))
	if !hasMsg(fake, actG1, "已限制发言 40000 分钟") {
		t.Fatalf("clamp reply = %+v", fake.messages)
	}
	if len(fake.restricts) != 1 || fake.restricts[0].user != actTarget || !nearUntil(fake.restricts[0].until, 40000*time.Minute) {
		t.Fatalf("clamp restrict %+v", fake.restricts)
	}

	fake.reset()
	reply := &tg.Message{From: &tg.User{ID: actOther, FirstName: "乙成员"}}
	svc.HandleUpdate(ctx, groupCmd(actG1, actAdmin, "/MUTE@qunguanbot 9", reply))
	if !hasMsg(fake, actG1, "已限制发言 9 分钟") {
		t.Fatalf("reply mute = %+v", fake.messages)
	}
	if len(fake.restricts) != 1 || fake.restricts[0].user != actOther {
		t.Fatalf("reply target %+v", fake.restricts)
	}

	fake.reset()
	svc.HandleUpdate(ctx, groupCmd(actG1, actAdmin, "/unmute "+itoaAct(actTarget), nil))
	if !hasMsg(fake, actG1, "已解除限制") {
		t.Fatalf("unmute reply = %+v", fake.messages)
	}
	if len(fake.restricts) != 1 || fake.restricts[0].perms != narrow {
		t.Fatalf("command unmute %+v", fake.restricts)
	}

	fake.reset()
	svc.HandleUpdate(ctx, groupCmd(actG1, actAdmin, "/kick "+itoaAct(actTarget), nil))
	if !hasMsg(fake, actG1, "已踢出，对方可以重新加入") {
		t.Fatalf("kick reply = %+v", fake.messages)
	}
	if len(fake.bans) != 1 || fake.bans[0].user != actTarget || len(fake.unbans) != 1 {
		t.Fatalf("command kick bans=%+v unbans=%+v", fake.bans, fake.unbans)
	}

	fake.reset()
	svc.HandleUpdate(ctx, groupCmd(actG1, actAdmin, "/mute", nil))
	if !hasMsg(fake, actG1, "没有指定成员") || hasMsg(fake, actG1, "已限制发言") {
		t.Fatalf("missing target = %+v", fake.messages)
	}
	if len(fake.restricts) != 0 {
		t.Fatal("missing target still restricted someone")
	}

	fake.reset()
	svc.HandleUpdate(ctx, groupCmd(actG1, actOther, "/kick "+itoaAct(actTarget), nil))
	if hasMsg(fake, actG1, "管理权限") || hasMsg(fake, actG1, "已踢出") {
		t.Fatalf("ordinary member command should fall through without admin reply: %+v", fake.messages)
	}
	if len(fake.bans) != 0 {
		t.Fatal("member command kicked")
	}

	fake.reset()
	fake.put(actG1, actBotMember(false))
	svc.HandleUpdate(ctx, groupCmd(actG1, actAdmin, "/mute "+itoaAct(actTarget), nil))
	if !hasMsg(fake, actG1, "机器人没有限制成员的权限") {
		t.Fatalf("bot perm reply = %+v", fake.messages)
	}
	if len(fake.restricts) != 0 {
		t.Fatal("bot without permission still muted")
	}
	fake.put(actG1, actBotMember(true))

	fake.reset()
	fake.failRestrict = true
	svc.HandleUpdate(ctx, groupCmd(actG1, actAdmin, "/mute "+itoaAct(actTarget)+" 3", nil))
	if !hasMsg(fake, actG1, "禁言接口失败") || hasMsg(fake, actG1, "已限制发言") {
		t.Fatalf("api failure reply = %+v", fake.messages)
	}
	fake.failRestrict = false

	fake.reset()
	fake.failUnban = true
	svc.HandleUpdate(ctx, groupCmd(actG1, actAdmin, "/kick "+itoaAct(actOther), nil))
	if !hasMsg(fake, actG1, "解除封禁失败") || hasMsg(fake, actG1, "可以重新加入") {
		t.Fatalf("unban failure reply = %+v", fake.messages)
	}

	fake.reset()
	svc.HandleUpdate(ctx, tg.Update{ChannelPost: &tg.Message{
		MessageID: 3,
		Chat:      tg.Chat{ID: actChannel, Type: "channel", Title: "频道"},
		Text:      "/mute " + itoaAct(actTarget) + " 5",
	}})
	if len(fake.restricts) != 0 || len(fake.bans) != 0 || len(fake.messages) != 0 {
		t.Fatal("channel post ran a group admin command")
	}
}

func newActionSvc(t *testing.T) (*Service, *store.Store, *actTG) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	fake := newActTG()
	svc := newWithBot(st, fake, jev.Disabled{}, tg.User{ID: actBot, IsBot: true, FirstName: "群管", Username: "qunguanbot"}, Options{OwnerID: 7000000001})
	return svc, st, fake
}

func seedActionChat(t *testing.T, st *store.Store, fake *actTG, id int64, typ, title string) {
	t.Helper()
	if err := st.UpsertChat(model.Chat{ID: id, Type: typ, Title: title, BotStatus: "administrator"}); err != nil {
		t.Fatal(err)
	}
	fake.put(id, actBotMember(true))
	fake.put(id, actAdminMember(actAdmin, "甲"))
	fake.put(id, tg.ChatMember{Status: "member", User: tg.User{ID: actTarget, FirstName: "目标"}})
	fake.put(id, tg.ChatMember{Status: "member", User: tg.User{ID: actOther, FirstName: "其他"}})
}

func actBotMember(restrict bool) tg.ChatMember {
	return tg.ChatMember{
		Status: "administrator", User: tg.User{ID: actBot, IsBot: true, FirstName: "群管"},
		CanManageChat: true, CanRestrictMembers: restrict, CanDeleteMessages: true,
		CanInviteUsers: true, CanPinMessages: true,
	}
}

func actAdminMember(id int64, name string) tg.ChatMember {
	return tg.ChatMember{
		Status: "administrator", User: tg.User{ID: id, FirstName: name},
		CanManageChat: true, CanDeleteMessages: true, CanRestrictMembers: true,
		CanInviteUsers: true, CanPinMessages: true,
	}
}

func groupCmd(chat, from int64, text string, reply *tg.Message) tg.Update {
	return tg.Update{Message: &tg.Message{
		MessageID: 11,
		From:      &tg.User{ID: from, FirstName: "发令人"},
		Chat:      tg.Chat{ID: chat, Type: "supergroup", Title: "群"},
		Text:      text, ReplyToMessage: reply,
	}}
}

func itoaAct(v int64) string { return strconv.FormatInt(v, 10) }

func nearUntil(until int64, d time.Duration) bool {
	want := time.Now().Add(d).Unix()
	delta := until - want
	if delta < 0 {
		delta = -delta
	}
	return delta <= 5
}

func hasMsg(f *actTG, chat int64, part string) bool {
	for _, m := range f.messages {
		if m.chat == chat && strings.Contains(m.text, part) {
			return true
		}
	}
	return false
}

func logsOutcome(st *store.Store, chat int64, outcome string) bool {
	for _, l := range st.Logs(chat, 40) {
		if l.Outcome == outcome {
			return true
		}
	}
	return false
}

type actPair struct{ chat, user int64 }

type actRestrict struct {
	chat, user int64
	perms      model.Permissions
	until      int64
}

type actPerm struct {
	chat  int64
	perms model.Permissions
}

type actMsg struct {
	chat int64
	text string
}

type actTG struct {
	members      map[int64]map[int64]tg.ChatMember
	restricts    []actRestrict
	bans         []actPair
	unbans       []actPair
	chatPerms    []actPerm
	messages     []actMsg
	failRestrict bool
	failBan      bool
	failUnban    bool
	failPerms    int
}

func newActTG() *actTG { return &actTG{members: map[int64]map[int64]tg.ChatMember{}} }

func (f *actTG) reset() {
	f.restricts = nil
	f.bans = nil
	f.unbans = nil
	f.chatPerms = nil
	f.messages = nil
}

func (f *actTG) put(chat int64, m tg.ChatMember) {
	if f.members[chat] == nil {
		f.members[chat] = map[int64]tg.ChatMember{}
	}
	f.members[chat][m.User.ID] = m
}

func (f *actTG) GetMe(context.Context) (tg.User, error) {
	return tg.User{ID: actBot, IsBot: true, FirstName: "群管", Username: "qunguanbot"}, nil
}

func (f *actTG) GetChat(_ context.Context, chatID int64) (tg.Chat, error) {
	if f.members[chatID] == nil {
		return tg.Chat{}, errAct("no chat")
	}
	p := model.FullPermissions()
	return tg.Chat{ID: chatID, Permissions: &p}, nil
}

func (f *actTG) GetChatMember(_ context.Context, chatID, userID int64) (tg.ChatMember, error) {
	chat, ok := f.members[chatID]
	if !ok {
		return tg.ChatMember{}, errAct("chat not found")
	}
	m, ok := chat[userID]
	if !ok {
		return tg.ChatMember{}, errAct("user not found")
	}
	return m, nil
}

func (f *actTG) GetChatAdministrators(_ context.Context, chatID int64) ([]tg.ChatMember, error) {
	var out []tg.ChatMember
	for _, m := range f.members[chatID] {
		if m.IsManager() {
			out = append(out, m)
		}
	}
	return out, nil
}

func (f *actTG) SendMessage(_ context.Context, chatID int64, text string, _ *tg.InlineKeyboard) (tg.Message, error) {
	f.messages = append(f.messages, actMsg{chat: chatID, text: text})
	return tg.Message{MessageID: len(f.messages)}, nil
}

func (f *actTG) EditMessageText(context.Context, int64, int, string, *tg.InlineKeyboard) (tg.Message, error) {
	return tg.Message{MessageID: 1}, nil
}

func (f *actTG) AnswerCallbackQuery(context.Context, string, string, bool) error { return nil }

func (f *actTG) SendPhoto(context.Context, int64, []byte, string, *tg.InlineKeyboard) (tg.Message, error) {
	return tg.Message{MessageID: 1}, nil
}

func (f *actTG) RestrictChatMember(_ context.Context, chatID, userID int64, perms model.Permissions, until int64) error {
	f.restricts = append(f.restricts, actRestrict{chat: chatID, user: userID, perms: perms, until: until})
	if f.failRestrict {
		return errAct("restrict failed")
	}
	m := f.members[chatID][userID]
	m.Status, m.UntilDate = "restricted", until
	present := true
	m.IsMember = &present
	m.CanSendMessages = perms.CanSendMessages
	m.CanInviteUsers = perms.CanInviteUsers
	f.put(chatID, m)
	return nil
}

func (f *actTG) LiftChatMemberRestrictions(_ context.Context, chatID, userID int64) error {
	if f.failRestrict {
		return errAct("解除限制失败")
	}
	f.put(chatID, tg.ChatMember{Status: "member", User: f.members[chatID][userID].User})
	return nil
}

func (f *actTG) BanChatMember(_ context.Context, chatID, userID int64) error {
	f.bans = append(f.bans, actPair{chatID, userID})
	if f.failBan {
		return errAct("ban failed")
	}
	return nil
}

func (f *actTG) UnbanChatMember(_ context.Context, chatID, userID int64) error {
	f.unbans = append(f.unbans, actPair{chatID, userID})
	if f.failUnban {
		return errAct("unban failed")
	}
	return nil
}

func (f *actTG) DeleteMessage(context.Context, int64, int) error { return nil }

func (f *actTG) SetChatPermissions(_ context.Context, chatID int64, perms model.Permissions) error {
	f.chatPerms = append(f.chatPerms, actPerm{chat: chatID, perms: perms})
	if f.failPerms > 0 {
		f.failPerms--
		return errAct("set perms failed")
	}
	return nil
}

func (f *actTG) GetUpdates(context.Context, int64, int) ([]tg.Update, error) { return nil, nil }

type errAct string

func (e errAct) Error() string { return string(e) }

var _ tg.API = (*actTG)(nil)
