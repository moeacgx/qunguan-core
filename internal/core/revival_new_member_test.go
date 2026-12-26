package core

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/owner"
	"qunguan/internal/tg"
)

const pwInitToken = "pw-token"

func pwEnableRevival(w *pwWorld) {
	w.svc.miniBase = "https://mini.example.org"
	w.svc.tokenManager.RestoreState(owner.TokenState{Token: pwInitToken, BotID: pwBot, BotUsername: "pwbot"})
}

func pwClosedRestricted(user tg.User, until int64) tg.ChatMember {
	yes := true
	return tg.ChatMember{Status: "restricted", User: user, IsMember: &yes, UntilDate: until}
}

func pwJoinEvent(w *pwWorld, joinedAt int64, old, next tg.ChatMember) {
	w.svc.HandleUpdate(context.Background(), tg.Update{ChatMember: &tg.ChatMemberUpdated{
		Chat:          tg.Chat{ID: pwG1, Type: "supergroup"},
		From:          next.User,
		Date:          joinedAt,
		OldChatMember: old,
		NewChatMember: next,
	}})
}

func pwForceVerifyExpired(t *testing.T, w *pwWorld, id string) {
	t.Helper()
	cur, ok := w.st.Verify(id)
	if !ok {
		t.Fatalf("verification %s not found", id)
	}
	cur.ExpiresAt = time.Now().Add(-time.Second)
	if err := w.st.PutVerify(cur); err != nil {
		t.Fatal(err)
	}
}

func pwSaidAt(w *pwWorld, chat int64, sub string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	for i, c := range w.sentChats {
		if c == chat && strings.Contains(w.sent[i], sub) {
			return true
		}
	}
	return false
}

func pwMiniInitData(t *testing.T, userID int64) string {
	t.Helper()
	authDate := strconv.FormatInt(time.Now().Unix(), 10)
	user, err := json.Marshal(map[string]any{"id": userID, "first_name": "路人"})
	if err != nil {
		t.Fatal(err)
	}
	pairs := []string{"auth_date=" + authDate, "user=" + string(user)}
	sort.Strings(pairs)
	key := hmac.New(sha256.New, []byte("WebAppData"))
	key.Write([]byte(pwInitToken))
	sig := hmac.New(sha256.New, key.Sum(nil))
	sig.Write([]byte(strings.Join(pairs, "\n")))
	values := url.Values{}
	values.Set("auth_date", authDate)
	values.Set("user", string(user))
	values.Set("hash", hex.EncodeToString(sig.Sum(nil)))
	return values.Encode()
}

func pwFinishRevival(t *testing.T, w *pwWorld, id string) map[string]string {
	t.Helper()
	initData := pwMiniInitData(t, pwTarget)
	started, err := w.svc.Revival(context.Background(), RevivalInput{
		InitData: initData, Action: "start", ID: id, Protocol: arcadeProtocol,
	})
	if err != nil {
		t.Fatalf("revival start: %v", err)
	}
	payload, ok := started.(map[string]any)
	if !ok {
		t.Fatalf("revival start payload = %#v", started)
	}
	gameID, _ := payload["id"].(string)
	game := w.svc.games[gameID]
	if game == nil || game.kind != gameOrbit {
		t.Fatalf("revival game = %#v kind = %q", game, payload["kind"])
	}
	moves := make([][2]int, 0, game.goal)
	lastRing := 0
	frame := 0
	for i := 0; i < game.goal; i++ {
		frame = lastRing + game.steps[i].At
		moves = append(moves, [2]int{frame, 1})
		lastRing = frame
	}
	played := time.Duration(frame)*time.Second/arcadeFPS + arcadeCountdown
	game.started = time.Now().Add(-played)
	finished, err := w.svc.Revival(context.Background(), RevivalInput{
		InitData: initData, Action: "finish", ID: gameID, Version: game.version,
		Frame: frame, Moves: moves, Protocol: arcadeProtocol,
	})
	if err != nil {
		t.Fatalf("revival finish: %v", err)
	}
	result, ok := finished.(map[string]string)
	if !ok {
		t.Fatalf("revival finish payload = %#v", finished)
	}
	return result
}

// 新成员禁言 + 验证失败封禁 + 小游戏复活：验证超时后应获得复活资格并能解封。
func TestRevivalNewMemberBanWithNewMemberMute(t *testing.T) {
	w := newPWWorld(t)
	pwEnableRevival(w)
	const mutedMinutes = 3
	w.settings(pwG1, func(s *model.Settings) {
		s.NewMemberRestriction = &model.NewMemberRestriction{Enabled: true, Minutes: mutedMinutes}
		s.VerifyEnabled = true
		s.VerifyType = "arcade"
		s.VerifyEntrySec = 60
		s.VerifyTimeoutSec = 60
		s.Penalties[model.PenaltyVerifyFailure] = model.Penalty{Action: model.PenaltyBan}
		s.RevivalEnabled = true
		s.RevivalMode = "fixed"
		s.RevivalGames = []string{gameOrbit}
	})
	user := tg.User{ID: pwTarget, FirstName: "路人"}
	joinedAt := time.Now().Unix()
	w.setMember(pwG1, tg.ChatMember{Status: "member", User: user})
	pwJoinEvent(w, joinedAt, tg.ChatMember{Status: "left", User: user}, tg.ChatMember{Status: "member", User: user})

	v, ok := w.st.PendingVerify(pwG1, pwTarget)
	if !ok {
		t.Fatalf("verification not started: sent=%v", w.sent)
	}
	if !v.PriorRestricted || !v.NewMemberMuted {
		t.Fatalf("verification prior state = restricted:%v newMemberMuted:%v", v.PriorRestricted, v.NewMemberMuted)
	}
	if v.PriorUntil != joinedAt+int64(mutedMinutes)*60 {
		t.Fatalf("prior until = %d, want %d", v.PriorUntil, joinedAt+int64(mutedMinutes)*60)
	}
	if !w.said("🎮 验证失败后，私聊发送 /revive 查看受限群聊和复活资格。") {
		t.Fatalf("verification entry missing /revive hint: %v", w.sent)
	}

	pwForceVerifyExpired(t, w, v.ID)
	w.svc.Expire(context.Background())
	if w.count("banChatMember") != 1 {
		t.Fatalf("banChatMember calls = %d", w.count("banChatMember"))
	}
	if !pwSaidAt(w, pwTarget, "🎮 限制生效后 24 小时内最多挑战 3 次") {
		t.Fatalf("private revival offer missing: chats=%v sent=%v", w.sentChats, w.sent)
	}
	offered, _ := w.st.Verify(v.ID)
	if offered.RecoveryKind != "ban" || offered.RecoveryBot != pwBot || offered.Status != "timeout" {
		t.Fatalf("recovery not recorded: %+v", offered)
	}

	banDate := time.Now().Unix()
	w.svc.HandleUpdate(context.Background(), tg.Update{ChatMember: &tg.ChatMemberUpdated{
		Chat:          tg.Chat{ID: pwG1, Type: "supergroup"},
		From:          tg.User{ID: pwBot, IsBot: true},
		Date:          banDate,
		OldChatMember: pwClosedRestricted(user, 0),
		NewChatMember: tg.ChatMember{Status: "kicked", User: user},
	}})
	confirmed, _ := w.st.Verify(v.ID)
	if confirmed.RecoveryBanAt != banDate {
		t.Fatalf("ban event not confirmed: %+v", confirmed)
	}

	list := w.svc.ChatDirectory(context.Background(), pwTarget)
	if len(list.Restricted) != 1 {
		t.Fatalf("restricted groups = %+v", list.Restricted)
	}
	item := list.Restricted[0]
	if item.ID == "" || item.Remaining != 3 || item.Reason != "" {
		t.Fatalf("restricted item = %+v", item)
	}
	if !strings.Contains(item.VerifyReason, "入群验证超时未完成") {
		t.Fatalf("verify reason = %q, want timeout reason", item.VerifyReason)
	}
	if strings.Contains(item.Reason, "该限制需由群管理员处理") {
		t.Fatalf("restricted item still blocked as admin-only: %+v", item)
	}

	result := pwFinishRevival(t, w, item.ID)
	if !strings.Contains(result["result"], "已解除本次验证封禁") {
		t.Fatalf("revival result = %+v", result)
	}
	if w.count("unbanChatMember") != 1 {
		t.Fatalf("unbanChatMember calls = %d, want 1", w.count("unbanChatMember"))
	}
}

// 真正的管理员原有限制仍然不能通过验证复活绕过。
func TestRevivalNewMemberExternalPriorRestrictionBlocks(t *testing.T) {
	prepare := func(w *pwWorld, newMemberEnabled bool, minutes int) {
		w.settings(pwG1, func(s *model.Settings) {
			s.NewMemberRestriction = &model.NewMemberRestriction{Enabled: newMemberEnabled, Minutes: minutes}
			s.VerifyEnabled = true
			s.VerifyType = "math"
			s.VerifyTimeoutSec = 60
			s.Penalties[model.PenaltyVerifyFailure] = model.Penalty{Action: model.PenaltyBan}
			s.RevivalEnabled = true
			s.RevivalMode = "fixed"
			s.RevivalGames = []string{gameOrbit}
		})
	}

	t.Run("admin restriction before verification", func(t *testing.T) {
		w := newPWWorld(t)
		pwEnableRevival(w)
		prepare(w, false, 0)
		user := tg.User{ID: pwTarget, FirstName: "路人"}
		restricted := pwClosedRestricted(user, time.Now().Add(time.Hour).Unix())
		w.setMember(pwG1, restricted)
		pwJoinEvent(w, time.Now().Unix(), tg.ChatMember{Status: "left", User: user}, restricted)
		v, ok := w.st.PendingVerify(pwG1, pwTarget)
		if !ok || !v.PriorRestricted || v.NewMemberMuted {
			t.Fatalf("verification prior state = %+v ok=%v", v, ok)
		}
		if w.said("/revive") {
			t.Fatalf("entry advertised revival despite admin prior restriction: %v", w.sent)
		}
		pwForceVerifyExpired(t, w, v.ID)
		w.svc.Expire(context.Background())
		if pwSaidAt(w, pwTarget, "最多挑战 3 次") {
			t.Fatalf("external prior restriction received revival offer: chats=%v sent=%v", w.sentChats, w.sent)
		}
		list := w.svc.ChatDirectory(context.Background(), pwTarget)
		if len(list.Restricted) != 1 || !strings.Contains(list.Restricted[0].Reason, "该限制需由群管理员处理") {
			t.Fatalf("restricted groups = %+v", list.Restricted)
		}
	})

	t.Run("new member mute over shorter admin restriction", func(t *testing.T) {
		w := newPWWorld(t)
		pwEnableRevival(w)
		prepare(w, true, 3)
		user := tg.User{ID: pwTarget, FirstName: "路人"}
		restricted := pwClosedRestricted(user, time.Now().Add(time.Minute).Unix())
		w.setMember(pwG1, restricted)
		pwJoinEvent(w, time.Now().Unix(), tg.ChatMember{Status: "left", User: user}, restricted)
		v, ok := w.st.PendingVerify(pwG1, pwTarget)
		lock, hasLock := w.st.MuteLock(pwG1, pwTarget)
		if !ok || !v.PriorRestricted || v.NewMemberMuted || !hasLock || !lock.NewMember || !lock.PriorRestricted {
			t.Fatalf("verification prior state = %+v lock=%+v ok=%v hasLock=%v", v, lock, ok, hasLock)
		}
		if w.said("/revive") {
			t.Fatalf("entry advertised revival despite admin prior restriction: %v", w.sent)
		}
		pwForceVerifyExpired(t, w, v.ID)
		w.svc.Expire(context.Background())
		if pwSaidAt(w, pwTarget, "最多挑战 3 次") {
			t.Fatalf("external prior restriction received revival offer: chats=%v sent=%v", w.sentChats, w.sent)
		}
		list := w.svc.ChatDirectory(context.Background(), pwTarget)
		if len(list.Restricted) != 1 || !strings.Contains(list.Restricted[0].Reason, "该限制需由群管理员处理") {
			t.Fatalf("restricted groups = %+v", list.Restricted)
		}
	})
}

// 验证失败禁言 + 已到期的新成员禁言：复活通关后正常解除禁言恢复发言。
func TestRevivalNewMemberExpiredMutePenaltyRevives(t *testing.T) {
	w := newPWWorld(t)
	pwEnableRevival(w)
	w.settings(pwG1, func(s *model.Settings) {
		s.NewMemberRestriction = &model.NewMemberRestriction{Enabled: true, Minutes: 5}
		s.VerifyEnabled = true
		s.VerifyType = "math"
		s.VerifyTimeoutSec = 60
		s.Penalties[model.PenaltyVerifyFailure] = model.Penalty{Action: model.PenaltyMute, MuteMinutes: 15}
		s.RevivalEnabled = true
		s.RevivalMode = "fixed"
		s.RevivalGames = []string{gameOrbit}
	})
	user := tg.User{ID: pwTarget, FirstName: "路人"}
	joinedAt := time.Now().Unix()
	w.setMember(pwG1, tg.ChatMember{Status: "member", User: user})
	pwJoinEvent(w, joinedAt, tg.ChatMember{Status: "left", User: user}, tg.ChatMember{Status: "member", User: user})
	v, ok := w.st.PendingVerify(pwG1, pwTarget)
	if !ok || !v.NewMemberMuted {
		t.Fatalf("verification = %+v ok=%v", v, ok)
	}

	expiredUntil := time.Now().Add(-time.Minute).Unix()
	cur, _ := w.st.Verify(v.ID)
	cur.PriorUntil = expiredUntil
	cur.ExpiresAt = time.Now().Add(-time.Second)
	if err := w.st.PutVerify(cur); err != nil {
		t.Fatal(err)
	}
	lock, _ := w.st.MuteLock(pwG1, pwTarget)
	lock.AppliedUntil = expiredUntil
	if err := w.st.SetMuteLock(pwG1, pwTarget, lock); err != nil {
		t.Fatal(err)
	}

	w.svc.Expire(context.Background())
	got, _ := w.st.Verify(v.ID)
	if got.Status != "timeout" || got.RecoveryKind != "mute" || got.RecoveryBot != pwBot {
		t.Fatalf("mute recovery not recorded: %+v", got)
	}
	muteLock, ok := w.st.MuteLock(pwG1, pwTarget)
	if !ok || muteLock.VerificationID != v.ID || muteLock.NewMember || muteLock.PriorRestricted {
		t.Fatalf("verification mute lock = %+v ok=%v", muteLock, ok)
	}

	result := pwFinishRevival(t, w, v.ID)
	if result["result"] != "已解除本次验证禁言。" {
		t.Fatalf("revival result = %+v", result)
	}
	member, err := w.svc.tg.GetChatMember(context.Background(), pwG1, pwTarget)
	if err != nil || member.Status != "member" {
		t.Fatalf("member not restored after revive: %+v err=%v", member, err)
	}
	if _, ok := w.st.MuteLock(pwG1, pwTarget); ok {
		t.Fatal("mute lock remained after expired new member mute revive")
	}
}

// 验证失败禁言 + 未到期的长时/永久新成员禁言：复活通关不能绕过剩余新成员禁言。
func TestRevivalNewMemberActiveMutePenaltyKeepsRemainingRestriction(t *testing.T) {
	w := newPWWorld(t)
	pwEnableRevival(w)
	w.settings(pwG1, func(s *model.Settings) {
		s.NewMemberRestriction = &model.NewMemberRestriction{Enabled: true, Minutes: 60}
		s.VerifyEnabled = true
		s.VerifyType = "math"
		s.VerifyTimeoutSec = 60
		s.Penalties[model.PenaltyVerifyFailure] = model.Penalty{Action: model.PenaltyMute, MuteMinutes: 0}
		s.RevivalEnabled = true
		s.RevivalMode = "fixed"
		s.RevivalGames = []string{gameOrbit}
	})
	user := tg.User{ID: pwTarget, FirstName: "路人"}
	joinedAt := time.Now().Unix()
	w.setMember(pwG1, tg.ChatMember{Status: "member", User: user})
	pwJoinEvent(w, joinedAt, tg.ChatMember{Status: "left", User: user}, tg.ChatMember{Status: "member", User: user})
	v, ok := w.st.PendingVerify(pwG1, pwTarget)
	if !ok || !v.NewMemberMuted || v.PriorUntil != joinedAt+3600 {
		t.Fatalf("verification = %+v ok=%v", v, ok)
	}
	pwForceVerifyExpired(t, w, v.ID)
	w.svc.Expire(context.Background())
	got, _ := w.st.Verify(v.ID)
	if got.RecoveryKind != "mute" || got.RecoveryBot != pwBot || got.RecoveryUntil != 0 {
		t.Fatalf("permanent mute recovery not recorded: %+v", got)
	}
	lock, ok := w.st.MuteLock(pwG1, pwTarget)
	if !ok || lock.VerificationID != v.ID || lock.NewMember || lock.PriorRestricted || !lock.Permanent || lock.AppliedUntil != 0 {
		t.Fatalf("verification mute lock = %+v ok=%v", lock, ok)
	}

	const wantText = "已解除本次验证禁言，新成员禁言将在剩余时间结束后自动解除。"
	result := pwFinishRevival(t, w, v.ID)
	if result["result"] != wantText {
		t.Fatalf("revival result = %q, want %q", result["result"], wantText)
	}
	member, err := w.svc.tg.GetChatMember(context.Background(), pwG1, pwTarget)
	if err != nil || member.Status != "restricted" || member.UntilDate != v.PriorUntil || permsOfMember(member) != model.ClosedPermissions() {
		t.Fatalf("remaining new member mute not restored: %+v err=%v want until %d", member, err, v.PriorUntil)
	}
	restored, ok := w.st.MuteLock(pwG1, pwTarget)
	if !ok || !restored.NewMember || restored.AppliedUntil != v.PriorUntil || restored.Permanent {
		t.Fatalf("restored new member lock = %+v ok=%v", restored, ok)
	}

	t.Run("permanent new member mute", func(t *testing.T) {
		w := newPWWorld(t)
		pwEnableRevival(w)
		w.settings(pwG1, func(s *model.Settings) {
			s.RevivalEnabled = true
			s.RevivalMode = "fixed"
			s.RevivalGames = []string{gameOrbit}
		})
		user := tg.User{ID: pwTarget, FirstName: "路人"}
		w.setMember(pwG1, pwClosedRestricted(user, 0))
		now := time.Now()
		record := model.Verification{
			ID: "revive-perm-new-member", ChatID: pwG1, UserID: pwTarget, Type: "math", Status: "timeout",
			VerifyBot: pwBot, RecoveryBot: pwBot, RecoveryKind: "mute", RecoveryExpires: now.Add(time.Hour).Unix(),
			FailPenalty:     &model.Penalty{Action: model.PenaltyMute, MuteMinutes: 0},
			PriorKnown:      true,
			PriorRestricted: true,
			PriorPerms:      model.ClosedPermissions(),
			NewMemberMuted:  true,
			AppliedUntil:    0, AppliedPermanent: true,
			ExpiresAt: now.Add(-time.Minute),
		}
		if err := w.st.PutVerify(record); err != nil {
			t.Fatal(err)
		}
		if err := w.st.SetMuteLock(pwG1, pwTarget, model.MuteLock{AppliedUntil: 0, Permanent: true, VerificationID: record.ID}); err != nil {
			t.Fatal(err)
		}
		const wantPermText = "已解除本次验证禁言，新成员禁言仍然有效，需由群管理员手动解除。"
		result := pwFinishRevival(t, w, record.ID)
		if result["result"] != wantPermText {
			t.Fatalf("revival result = %q, want %q", result["result"], wantPermText)
		}
		member, err := w.svc.tg.GetChatMember(context.Background(), pwG1, pwTarget)
		if err != nil || member.Status != "restricted" || member.UntilDate != 0 || permsOfMember(member) != model.ClosedPermissions() {
			t.Fatalf("permanent new member mute not restored: %+v err=%v", member, err)
		}
		restored, ok := w.st.MuteLock(pwG1, pwTarget)
		if !ok || !restored.NewMember || !restored.Permanent || restored.AppliedUntil != 0 {
			t.Fatalf("restored permanent new member lock = %+v ok=%v", restored, ok)
		}
	})
}

// 验证失败 restrict + 未到期新成员禁言：保留剩余新成员禁言并正常提示，而不是误报仍有其他限制。
func TestRevivalNewMemberRestrictKeepsRemainingRestriction(t *testing.T) {
	w := newPWWorld(t)
	pwEnableRevival(w)
	w.settings(pwG1, func(s *model.Settings) {
		s.NewMemberRestriction = &model.NewMemberRestriction{Enabled: true, Minutes: 3}
		s.VerifyEnabled = true
		s.VerifyType = "math"
		s.VerifyTimeoutSec = 60
		s.VerifyFailAction = "restrict"
		s.RevivalEnabled = true
		s.RevivalMode = "fixed"
		s.RevivalGames = []string{gameOrbit}
	})
	user := tg.User{ID: pwTarget, FirstName: "路人"}
	joinedAt := time.Now().Unix()
	w.setMember(pwG1, tg.ChatMember{Status: "member", User: user})
	pwJoinEvent(w, joinedAt, tg.ChatMember{Status: "left", User: user}, tg.ChatMember{Status: "member", User: user})
	v, ok := w.st.PendingVerify(pwG1, pwTarget)
	if !ok || !v.NewMemberMuted || v.FailPenalty != nil || v.FailAction != "restrict" {
		t.Fatalf("verification = %+v ok=%v", v, ok)
	}
	pwForceVerifyExpired(t, w, v.ID)
	w.svc.Expire(context.Background())
	got, _ := w.st.Verify(v.ID)
	if got.RecoveryKind != "restrict" || got.RecoveryBot != pwBot {
		t.Fatalf("restrict recovery not recorded: %+v", got)
	}
	if !pwSaidAt(w, pwTarget, "最多挑战 3 次") {
		t.Fatalf("private revival offer missing: chats=%v sent=%v", w.sentChats, w.sent)
	}

	const wantText = "已解除本次验证限制，新成员禁言将在剩余时间结束后自动解除。"
	result := pwFinishRevival(t, w, v.ID)
	if result["result"] != wantText {
		t.Fatalf("revival result = %q, want %q", result["result"], wantText)
	}
	member, err := w.svc.tg.GetChatMember(context.Background(), pwG1, pwTarget)
	if err != nil || member.Status != "restricted" || member.UntilDate != v.PriorUntil || permsOfMember(member) != model.ClosedPermissions() {
		t.Fatalf("remaining new member mute not kept: %+v err=%v want until %d", member, err, v.PriorUntil)
	}
}

// 验证失败 mute + 新成员禁言剩余不足 40 秒：不先解禁再禁言，直接一步替换为安全期限的新成员禁言。
func TestRevivalNewMemberShortRemainingMuteDoesNotLiftEarly(t *testing.T) {
	w := newPWWorld(t)
	pwEnableRevival(w)
	w.settings(pwG1, func(s *model.Settings) {
		s.RevivalEnabled = true
		s.RevivalMode = "fixed"
		s.RevivalGames = []string{gameOrbit}
	})
	user := tg.User{ID: pwTarget, FirstName: "路人"}
	w.setMember(pwG1, pwClosedRestricted(user, 0))
	now := time.Now()
	shortUntil := now.Add(20 * time.Second).Unix()
	record := model.Verification{
		ID: "revive-short-mute", ChatID: pwG1, UserID: pwTarget, Type: "math", Status: "timeout",
		VerifyBot: pwBot, RecoveryBot: pwBot, RecoveryKind: "mute", RecoveryExpires: now.Add(time.Hour).Unix(),
		FailPenalty:     &model.Penalty{Action: model.PenaltyMute, MuteMinutes: 0},
		PriorKnown:      true,
		PriorRestricted: true,
		PriorPerms:      model.ClosedPermissions(),
		PriorUntil:      shortUntil,
		NewMemberMuted:  true,
		AppliedUntil:    0, AppliedPermanent: true,
		ExpiresAt: now.Add(-time.Minute),
	}
	if err := w.st.PutVerify(record); err != nil {
		t.Fatal(err)
	}
	if err := w.st.SetMuteLock(pwG1, pwTarget, model.MuteLock{AppliedUntil: 0, Permanent: true, VerificationID: record.ID}); err != nil {
		t.Fatal(err)
	}
	beforeRestrict := w.count("restrictChatMember")
	result := pwFinishRevival(t, w, record.ID)
	if result["result"] != "已解除本次验证禁言，新成员禁言将在剩余时间结束后自动解除。" {
		t.Fatalf("revival result = %q", result["result"])
	}
	if got := w.count("restrictChatMember") - beforeRestrict; got != 1 {
		t.Fatalf("expected single direct restrictChatMember without lifting first, got %d", got)
	}
	member, err := w.svc.tg.GetChatMember(context.Background(), pwG1, pwTarget)
	if err != nil || member.Status != "restricted" || member.UntilDate < now.Unix()+35 || permsOfMember(member) != model.ClosedPermissions() {
		t.Fatalf("member after short remaining mute revival = %+v err=%v", member, err)
	}
}

// 验证失败 restrict + 新成员禁言剩余不足 50 秒（含跨 40 秒临界点）：钳位至安全短期并直接替换永久验证锁，不卡死且不重复触发验证通过通知。
func TestRevivalNewMemberShortRemainingRestrictDefersRestore(t *testing.T) {
	w := newPWWorld(t)
	pwEnableRevival(w)
	w.settings(pwG1, func(s *model.Settings) {
		s.RevivalEnabled = true
		s.RevivalMode = "fixed"
		s.RevivalGames = []string{gameOrbit}
	})
	user := tg.User{ID: pwTarget, FirstName: "路人"}
	w.setMember(pwG1, pwClosedRestricted(user, 0))
	now := time.Now()
	shortUntil := now.Add(20 * time.Second).Unix()
	record := model.Verification{
		ID: "revive-short-restrict", ChatID: pwG1, UserID: pwTarget, Type: "math", Status: "timeout",
		VerifyBot: pwBot, RecoveryBot: pwBot, RecoveryKind: "restrict", RecoveryExpires: now.Add(time.Hour).Unix(),
		FailAction:       "restrict",
		PriorKnown:       true,
		PriorRestricted:  true,
		PriorPerms:       model.ClosedPermissions(),
		PriorUntil:       shortUntil,
		NewMemberMuted:   true,
		AppliedUntil:     0,
		AppliedPermanent: true,
		ExpiresAt:        now.Add(-time.Minute),
	}
	if err := w.st.PutVerify(record); err != nil {
		t.Fatal(err)
	}
	result := pwFinishRevival(t, w, record.ID)
	if result["result"] != "已解除本次验证限制，新成员禁言将在剩余时间结束后自动解除。" {
		t.Fatalf("revival result = %q", result["result"])
	}
	saved, ok := w.st.Verify(record.ID)
	if !ok || !saved.RecoveryBlocked || saved.Status != "timeout" {
		t.Fatalf("short restrict restore state = %+v ok=%v", saved, ok)
	}
	member, err := w.svc.tg.GetChatMember(context.Background(), pwG1, pwTarget)
	if err != nil || member.Status != "restricted" || member.UntilDate < now.Unix()+35 || permsOfMember(member) != model.ClosedPermissions() {
		t.Fatalf("member after short restrict revival = %+v err=%v", member, err)
	}
	lock, ok := w.st.MuteLock(pwG1, pwTarget)
	if !ok || !lock.NewMember || lock.AppliedUntil != member.UntilDate {
		t.Fatalf("short restrict mute lock mismatch: lock=%+v ok=%v memberUntil=%d", lock, ok, member.UntilDate)
	}
}

// 兼容升级前遗留记录：若待验证记录仍带 NewMemberMuted=true 但 MuteLock 记录了管理员原有限制，不发放复活资格。
func TestRevivalLegacyNewMemberRecordWithPriorRestrictionStillBlocked(t *testing.T) {
	w := newPWWorld(t)
	pwEnableRevival(w)
	w.settings(pwG1, func(s *model.Settings) {
		s.RevivalEnabled = true
	})
	now := time.Now()
	v := model.Verification{
		ID: "legacy-new-member-prior", ChatID: pwG1, UserID: pwTarget, Type: "math", Status: "timeout",
		VerifyBot: pwBot, FailPenalty: &model.Penalty{Action: model.PenaltyBan},
		PriorKnown: true, PriorRestricted: true, PriorPerms: model.ClosedPermissions(), PriorUntil: now.Add(time.Hour).Unix(),
		NewMemberMuted: true, AppliedPermanent: true, ExpiresAt: now.Add(-time.Minute),
	}
	if err := w.st.PutVerify(v); err != nil {
		t.Fatal(err)
	}
	if err := w.st.SetMuteLock(pwG1, pwTarget, model.MuteLock{
		AppliedUntil: v.PriorUntil, NewMember: true, PriorRestricted: true, PriorPerms: model.ClosedPermissions(),
	}); err != nil {
		t.Fatal(err)
	}
	w.svc.offerRecovery(context.Background(), v, "ban", 0, "验证未通过，已移出群并封禁。")
	saved, _ := w.st.Verify(v.ID)
	if saved.RecoveryBot != 0 || saved.RecoveryKind != "" {
		t.Fatalf("legacy prior-restricted record should not get recovery: %+v", saved)
	}

	// 旧记录失败转为 mute 后，MuteLock 的 NewMember 会置为 false，但 VerificationID 和 PriorRestricted 仍保留。
	vMute := model.Verification{
		ID: "legacy-new-member-prior-mute", ChatID: pwG1, UserID: pwTarget, Type: "math", Status: "timeout",
		VerifyBot: pwBot, FailPenalty: &model.Penalty{Action: model.PenaltyMute, MuteMinutes: 0},
		PriorKnown: true, PriorRestricted: true, PriorPerms: model.ClosedPermissions(), PriorUntil: now.Add(time.Hour).Unix(),
		NewMemberMuted: true, AppliedPermanent: true, ExpiresAt: now.Add(-time.Minute),
	}
	if err := w.st.PutVerify(vMute); err != nil {
		t.Fatal(err)
	}
	if err := w.st.SetMuteLock(pwG1, pwTarget, model.MuteLock{
		AppliedUntil: 0, Permanent: true, VerificationID: vMute.ID, PriorRestricted: true, PriorPerms: model.ClosedPermissions(),
	}); err != nil {
		t.Fatal(err)
	}
	w.svc.offerRecovery(context.Background(), vMute, "mute", 0, "验证未通过，已永久禁言。")
	savedMute, _ := w.st.Verify(vMute.ID)
	if savedMute.RecoveryBot != 0 || savedMute.RecoveryKind != "" {
		t.Fatalf("legacy mute prior-restricted record should not get recovery: %+v", savedMute)
	}
}
