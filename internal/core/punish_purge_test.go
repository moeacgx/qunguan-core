package core

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

const pwAdmin2 = int64(7202)

type batchCall struct {
	chatID int64
	ids    []int
}

// batchDeleteTG 包装真实客户端，记录单条与批量删除调用。
type batchDeleteTG struct {
	tg.API
	mu            sync.Mutex
	batches       []batchCall
	failedBatches []batchCall
	singles       []int
	failBatch     bool
}

func (b *batchDeleteTG) DeleteMessage(ctx context.Context, chatID int64, messageID int) error {
	b.mu.Lock()
	b.singles = append(b.singles, messageID)
	b.mu.Unlock()
	return b.API.DeleteMessage(ctx, chatID, messageID)
}

func (b *batchDeleteTG) DeleteMessages(_ context.Context, chatID int64, messageIDs []int) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	call := batchCall{chatID: chatID, ids: append([]int(nil), messageIDs...)}
	if b.failBatch {
		b.failedBatches = append(b.failedBatches, call)
		return errors.New("forced batch delete failure")
	}
	b.batches = append(b.batches, call)
	return nil
}

func (b *batchDeleteTG) snapshot() (batches, failed []batchCall, singles []int) {
	b.mu.Lock()
	defer b.mu.Unlock()
	clone := func(src []batchCall) []batchCall {
		out := make([]batchCall, len(src))
		for i, c := range src {
			out[i] = batchCall{chatID: c.chatID, ids: append([]int(nil), c.ids...)}
		}
		return out
	}
	return clone(b.batches), clone(b.failedBatches), append([]int(nil), b.singles...)
}

type punishHarness struct {
	t         *testing.T
	w         *pwWorld
	bt        *batchDeleteTG
	nextMsgID int
}

func newPunishHarness(t *testing.T) *punishHarness {
	t.Helper()
	w := newPWWorld(t)
	bt := &batchDeleteTG{API: w.svc.tg}
	w.svc.tg = bt
	return &punishHarness{t: t, w: w, bt: bt, nextMsgID: 100}
}

func (h *punishHarness) send(chat, user int64, text string, entities ...tg.MessageEntity) int {
	h.nextMsgID++
	h.w.svc.HandleUpdate(context.Background(), tg.Update{Message: &tg.Message{
		MessageID: h.nextMsgID,
		From:      &tg.User{ID: user, FirstName: "成员"},
		Chat:      tg.Chat{ID: chat, Type: "supergroup"},
		Text:      text,
		Entities:  entities,
	}})
	return h.nextMsgID
}

func (h *punishHarness) command(text string, replyTo *tg.Message) int {
	h.nextMsgID++
	h.w.svc.HandleUpdate(context.Background(), tg.Update{Message: &tg.Message{
		MessageID:      h.nextMsgID,
		From:           &tg.User{ID: pwAdmin, FirstName: "管"},
		Chat:           tg.Chat{ID: pwG1, Type: "supergroup"},
		Text:           text,
		ReplyToMessage: replyTo,
	}})
	return h.nextMsgID
}

func wantBatchCalls(t *testing.T, batches []batchCall, chatID int64, want []int) {
	t.Helper()
	if len(batches) != 1 {
		t.Fatalf("batch calls = %+v, want one with %v", batches, want)
	}
	if batches[0].chatID != chatID || !slices.Equal(batches[0].ids, want) {
		t.Fatalf("batch call = %+v, want chat %d ids %v", batches[0], chatID, want)
	}
}

func TestPunishPurgeBanReplyDeletesAllMemberMessages(t *testing.T) {
	h := newPunishHarness(t)
	m1 := h.send(pwG1, pwTarget, "第一条")
	m2 := h.send(pwG1, pwTarget, "第二条")
	m3 := h.send(pwG1, pwTarget, "第三条")
	cmd := h.command("/ban", &tg.Message{MessageID: m2, From: &tg.User{ID: pwTarget, FirstName: "路人"}})

	if h.w.count("banChatMember") != 1 {
		t.Fatalf("banChatMember calls = %d", h.w.count("banChatMember"))
	}
	batches, failed, singles := h.bt.snapshot()
	if len(failed) != 0 {
		t.Fatalf("failed batches = %+v", failed)
	}
	wantBatchCalls(t, batches, pwG1, []int{m1, m2, m3})
	if !slices.Equal(singles, []int{cmd}) {
		t.Fatalf("single deletes = %v, want command %d", singles, cmd)
	}
}

func TestPunishPurgeMuteReplyDeletesRecordedAndRepliedMessages(t *testing.T) {
	h := newPunishHarness(t)
	m1 := h.send(pwG1, pwTarget, "第一条")
	m2 := h.send(pwG1, pwTarget, "第二条")
	m3 := h.send(pwG1, pwTarget, "第三条")
	replied := 9001 // 成员更早的消息，不在近期记录中
	cmd := h.command("/mute 10", &tg.Message{MessageID: replied, From: &tg.User{ID: pwTarget, FirstName: "路人"}})

	if h.w.count("restrictChatMember") != 1 {
		t.Fatalf("restrictChatMember calls = %d", h.w.count("restrictChatMember"))
	}
	batches, failed, singles := h.bt.snapshot()
	if len(failed) != 0 {
		t.Fatalf("failed batches = %+v", failed)
	}
	wantBatchCalls(t, batches, pwG1, []int{m1, m2, m3, replied})
	if !slices.Equal(singles, []int{cmd}) {
		t.Fatalf("single deletes = %v, want command %d", singles, cmd)
	}

	// 回复消息使用超过 1000 分钟的时长（如 1440 分钟）时，不应把时长误判为目标 userID。
	m4 := h.send(pwG1, pwTarget, "第四条")
	cmd2 := h.command("/mute 1440", &tg.Message{MessageID: m4, From: &tg.User{ID: pwTarget, FirstName: "路人"}})
	if h.w.count("restrictChatMember") != 2 {
		t.Fatalf("reply /mute 1440 restrictChatMember calls = %d, want 2 (sent=%v)", h.w.count("restrictChatMember"), h.w.sent)
	}
	if !h.w.said("已限制发言 1440 分钟") {
		t.Fatalf("reply /mute 1440 notice missing: %v", h.w.sent)
	}
	_, _, singles2 := h.bt.snapshot()
	if !slices.Contains(singles2, m4) || !slices.Contains(singles2, cmd2) {
		t.Fatalf("reply /mute 1440 deletes = %v, want %d and %d", singles2, m4, cmd2)
	}
}

func TestPunishPurgeKickByIDDeletesMemberMessages(t *testing.T) {
	h := newPunishHarness(t)
	m1 := h.send(pwG1, pwTarget, "第一条")
	m2 := h.send(pwG1, pwTarget, "第二条")
	m3 := h.send(pwG1, pwTarget, "第三条")
	cmd := h.command("/kick "+itoa(pwTarget), nil)

	if h.w.count("banChatMember") != 1 || h.w.count("unbanChatMember") != 1 {
		t.Fatalf("kick calls ban=%d unban=%d", h.w.count("banChatMember"), h.w.count("unbanChatMember"))
	}
	batches, failed, singles := h.bt.snapshot()
	if len(failed) != 0 {
		t.Fatalf("failed batches = %+v", failed)
	}
	wantBatchCalls(t, batches, pwG1, []int{m1, m2, m3})
	if !slices.Equal(singles, []int{cmd}) {
		t.Fatalf("single deletes = %v, want command %d", singles, cmd)
	}
}

func TestPunishPurgeReplyToOtherMemberDoesNotDeleteIt(t *testing.T) {
	const memberA = int64(7102)
	h := newPunishHarness(t)
	h.w.setMember(pwG1, tg.ChatMember{Status: "member", User: tg.User{ID: memberA, FirstName: "甲"}})
	aMsg := h.send(pwG1, memberA, "甲的消息")
	b1 := h.send(pwG1, pwTarget, "乙的第一条")
	b2 := h.send(pwG1, pwTarget, "乙的第二条")
	cmd := h.command("/mute "+itoa(pwTarget)+" 10", &tg.Message{MessageID: aMsg, From: &tg.User{ID: memberA, FirstName: "甲"}})

	call, ok := h.w.last("restrictChatMember")
	if !ok || call.User != pwTarget {
		t.Fatalf("mute target = %+v ok=%v", call, ok)
	}
	batches, failed, singles := h.bt.snapshot()
	if len(failed) != 0 {
		t.Fatalf("failed batches = %+v", failed)
	}
	wantBatchCalls(t, batches, pwG1, []int{b1, b2})
	if !slices.Equal(singles, []int{cmd}) {
		t.Fatalf("single deletes = %v, want command %d", singles, cmd)
	}
	if slices.Contains(batches[0].ids, aMsg) {
		t.Fatalf("replied message from A was deleted: %+v", batches[0])
	}
	// 回复 A 的消息但指定踢出 B（即使 B 的 ID 小于 100000），也不应误踢 A 或删 A 的消息。
	h2 := newPunishHarness(t)
	h2.w.setMember(pwG1, tg.ChatMember{Status: "member", User: tg.User{ID: memberA, FirstName: "无辜者"}})
	aMsg2 := h2.send(pwG1, memberA, "无辜消息")
	bMsg1 := h2.send(pwG1, pwTarget, "B1")
	bMsg2 := h2.send(pwG1, pwTarget, "B2")
	kickCmd := h2.command("/kick "+itoa(pwTarget), &tg.Message{MessageID: aMsg2, From: &tg.User{ID: memberA, FirstName: "无辜者"}})
	if h2.w.count("banChatMember") != 1 || h2.w.count("unbanChatMember") != 1 {
		t.Fatalf("kick calls: ban=%d unban=%d", h2.w.count("banChatMember"), h2.w.count("unbanChatMember"))
	}
	for _, c := range h2.w.calls {
		if (c.Method == "banChatMember" || c.Method == "unbanChatMember") && c.User != pwTarget {
			t.Fatalf("reply /kick <B> targeted wrong user: %+v", c)
		}
	}
	batches2, _, singles2 := h2.bt.snapshot()
	wantBatchCalls(t, batches2, pwG1, []int{bMsg1, bMsg2})
	if !slices.Equal(singles2, []int{kickCmd}) {
		t.Fatalf("reply /kick <B> singles = %v, want [%d]", singles2, kickCmd)
	}

	// 回复 A 的消息但指定封禁 B，应封禁 B 并删 B 的消息，不误封 A 也不删 A 的消息。
	h3 := newPunishHarness(t)
	h3.w.setMember(pwG1, tg.ChatMember{Status: "member", User: tg.User{ID: memberA, FirstName: "无辜者"}})
	aMsg3 := h3.send(pwG1, memberA, "无辜消息")
	bMsg3 := h3.send(pwG1, pwTarget, "B1")
	bMsg4 := h3.send(pwG1, pwTarget, "B2")
	banCmd := h3.command("/ban "+itoa(pwTarget), &tg.Message{MessageID: aMsg3, From: &tg.User{ID: memberA, FirstName: "无辜者"}})
	if h3.w.count("banChatMember") != 1 {
		t.Fatalf("reply /ban <B> banChatMember = %d", h3.w.count("banChatMember"))
	}
	for _, c := range h3.w.calls {
		if c.Method == "banChatMember" && c.User != pwTarget {
			t.Fatalf("reply /ban <B> targeted wrong user: %+v", c)
		}
	}
	batches3, _, singles3 := h3.bt.snapshot()
	wantBatchCalls(t, batches3, pwG1, []int{bMsg3, bMsg4})
	if !slices.Equal(singles3, []int{banCmd}) {
		t.Fatalf("reply /ban <B> singles = %v, want [%d]", singles3, banCmd)
	}

	// 管理员任职期间发过的消息不会被记入 memberMsgs。
	h4 := newPunishHarness(t)
	h4.w.setMember(pwG1, tg.ChatMember{Status: "administrator", User: tg.User{ID: pwAdmin2, FirstName: "管2"}})
	h4.send(pwG1, pwAdmin2, "管理员消息")
	if ids := h4.w.svc.takeMemberMessageIDs(pwG1, pwAdmin2); len(ids) != 0 {
		t.Fatalf("admin message should not be tracked: %v", ids)
	}
}

func TestPunishPurgeFailedPunishKeepsTargetMessages(t *testing.T) {
	h := newPunishHarness(t)
	h.w.setMember(pwG1, tg.ChatMember{
		Status: "administrator", User: tg.User{ID: pwAdmin2, FirstName: "管2"},
		CanManageChat: true, CanDeleteMessages: true, CanRestrictMembers: true,
	})
	t1 := h.send(pwG1, pwAdmin2, "管理员第一条")
	t2 := h.send(pwG1, pwAdmin2, "管理员第二条")
	muteCmd := h.command("/mute "+itoa(pwAdmin2)+" 10", nil)
	banCmd := h.command("/ban", &tg.Message{MessageID: t2, From: &tg.User{ID: pwAdmin2, FirstName: "管2"}})

	if h.w.count("restrictChatMember") != 0 || h.w.count("banChatMember") != 0 {
		t.Fatalf("punished an admin: restrict=%d ban=%d", h.w.count("restrictChatMember"), h.w.count("banChatMember"))
	}
	batches, failed, singles := h.bt.snapshot()
	if len(batches) != 0 || len(failed) != 0 {
		t.Fatalf("deleted messages despite failed punishment: batches=%+v failed=%+v", batches, failed)
	}
	if !slices.Equal(singles, []int{muteCmd, banCmd}) {
		t.Fatalf("single deletes = %v, want only commands %d %d (target messages %d %d)", singles, muteCmd, banCmd, t1, t2)
	}
}

func TestPunishPurgeUnmuteDoesNotDeleteMessages(t *testing.T) {
	h := newPunishHarness(t)
	m1 := h.send(pwG1, pwTarget, "第一条")
	m2 := h.send(pwG1, pwTarget, "第二条")
	cmd := h.command("/unmute", &tg.Message{MessageID: m2, From: &tg.User{ID: pwTarget, FirstName: "路人"}})

	batches, failed, singles := h.bt.snapshot()
	if len(batches) != 0 || len(failed) != 0 {
		t.Fatalf("unmute deleted messages: batches=%+v failed=%+v", batches, failed)
	}
	if !slices.Equal(singles, []int{cmd}) {
		t.Fatalf("single deletes = %v, want only command %d (member messages %d %d)", singles, cmd, m1, m2)
	}
	if !h.w.said("已解除限制") {
		t.Fatalf("unmute reply missing: %v", h.w.sent)
	}
}

func TestPunishPurgeAutoSpamEscalationDeletesRecordedMessages(t *testing.T) {
	for _, escalation := range []string{"mute", "ban"} {
		t.Run(escalation, func(t *testing.T) {
			h := newPunishHarness(t)
			h.w.settings(pwG1, func(s *model.Settings) {
				s.AntiSpam.Filters["link"] = true
				s.AntiSpam.Action = "warn"
				s.AntiSpam.Warnings = 3
				s.AntiSpam.Escalation = escalation
				s.AntiSpam.Minutes = 5
			})
			n1 := h.send(pwG1, pwTarget, "正常第一条")
			n2 := h.send(pwG1, pwTarget, "正常第二条")
			offend := func() int {
				return h.send(pwG1, pwTarget, "广告", tg.MessageEntity{Type: "url", Offset: 0, Length: 2})
			}

			o1 := offend()
			_, _, singles := h.bt.snapshot()
			if !slices.Equal(singles, []int{o1}) {
				t.Fatalf("first warning deleted %v, want only current message %d", singles, o1)
			}
			o2 := offend()
			batches, _, singles := h.bt.snapshot()
			if len(batches) != 0 || !slices.Equal(singles, []int{o1, o2}) {
				t.Fatalf("second warning batches=%+v singles=%v, want only current messages", batches, singles)
			}
			o3 := offend()

			batches, failed, singles := h.bt.snapshot()
			if len(failed) != 0 {
				t.Fatalf("failed batches = %+v", failed)
			}
			wantBatchCalls(t, batches, pwG1, []int{n1, n2, o1, o2, o3})
			if !slices.Equal(singles, []int{o1, o2}) {
				t.Fatalf("single deletes = %v, want only warning messages %d %d", singles, o1, o2)
			}
			if escalation == "mute" && h.w.count("restrictChatMember") != 1 {
				t.Fatalf("restrictChatMember calls = %d", h.w.count("restrictChatMember"))
			}
			if escalation == "ban" && h.w.count("banChatMember") != 1 {
				t.Fatalf("banChatMember calls = %d", h.w.count("banChatMember"))
			}
		})
	}
}

func TestPunishPurgeAutoDeleteOnlyRemovesCurrentMessage(t *testing.T) {
	h := newPunishHarness(t)
	h.w.settings(pwG1, func(s *model.Settings) {
		s.AntiSpam.Filters["link"] = true
		s.AntiSpam.Action = "delete"
	})
	normal1 := h.send(pwG1, pwTarget, "正常第一条")
	normal2 := h.send(pwG1, pwTarget, "正常第二条")
	o1 := h.send(pwG1, pwTarget, "广告", tg.MessageEntity{Type: "url", Offset: 0, Length: 2})
	o2 := h.send(pwG1, pwTarget, "广告", tg.MessageEntity{Type: "url", Offset: 0, Length: 2})

	batches, failed, singles := h.bt.snapshot()
	if len(batches) != 0 || len(failed) != 0 {
		t.Fatalf("delete-only used batch: batches=%+v failed=%+v", batches, failed)
	}
	if !slices.Equal(singles, []int{o1, o2}) {
		t.Fatalf("single deletes = %v, want only offending %d %d (normal %d %d)", singles, o1, o2, normal1, normal2)
	}
}

func TestPunishPurgeBatchDeleteCapsAndChunks(t *testing.T) {
	h := newPunishHarness(t)
	var all []int
	for i := 0; i < memberMessageCap+5; i++ {
		all = append(all, h.send(pwG1, pwTarget, "消息"))
	}
	extra := 9001
	h.w.svc.purgeMemberMessages(context.Background(), pwG1, pwTarget, true, extra)

	batches, failed, singles := h.bt.snapshot()
	if len(failed) != 0 || len(singles) != 0 {
		t.Fatalf("failed=%+v singles=%v", failed, singles)
	}
	want := append(append([]int(nil), all[5:]...), extra)
	if len(batches) != 2 {
		t.Fatalf("batch chunks = %d, want 2: %+v", len(batches), batches)
	}
	if batches[0].chatID != pwG1 || batches[1].chatID != pwG1 {
		t.Fatalf("batch chats = %+v", batches)
	}
	if len(batches[0].ids) != memberMessageCap || !slices.Equal(batches[0].ids, want[:memberMessageCap]) {
		t.Fatalf("first chunk = %v, want %v", batches[0].ids, want[:memberMessageCap])
	}
	if !slices.Equal(batches[1].ids, want[memberMessageCap:]) {
		t.Fatalf("second chunk = %v, want %v", batches[1].ids, want[memberMessageCap:])
	}
}

func TestPunishPurgeBatchDeleteFailureFallsBackToSingles(t *testing.T) {
	h := newPunishHarness(t)
	h.bt.failBatch = true
	m1 := h.send(pwG1, pwTarget, "第一条")
	m2 := h.send(pwG1, pwTarget, "第二条")
	m3 := h.send(pwG1, pwTarget, "第三条")
	h.w.svc.purgeMemberMessages(context.Background(), pwG1, pwTarget, true)

	batches, failed, singles := h.bt.snapshot()
	if len(batches) != 0 || len(failed) != 1 || !slices.Equal(failed[0].ids, []int{m1, m2, m3}) {
		t.Fatalf("batches=%+v failed=%+v", batches, failed)
	}
	if !slices.Equal(singles, []int{m1, m2, m3}) {
		t.Fatalf("fallback singles = %v, want %d %d %d", singles, m1, m2, m3)
	}
	if h.w.count("deleteMessage") != 3 {
		t.Fatalf("deleteMessage calls = %d, want 3", h.w.count("deleteMessage"))
	}
}

func TestPunishPurgeSingleMessageUsesSingleDelete(t *testing.T) {
	h := newPunishHarness(t)
	m := h.send(pwG1, pwTarget, "唯一一条")
	h.w.svc.purgeMemberMessages(context.Background(), pwG1, pwTarget, true)

	batches, failed, singles := h.bt.snapshot()
	if len(batches) != 0 || len(failed) != 0 {
		t.Fatalf("single message used batch: batches=%+v failed=%+v", batches, failed)
	}
	if !slices.Equal(singles, []int{m}) {
		t.Fatalf("single deletes = %v, want %d", singles, m)
	}
}
