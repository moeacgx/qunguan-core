package core

import (
	"context"
	"fmt"
	"strings"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

type ChatDirectory struct {
	Chats      []ChatView      `json:"chats"`
	Restricted []revivalChoice `json:"restricted"`
	Incomplete bool            `json:"incomplete,omitempty"`
}

// 受限成员只读取本人当前的限制和可用操作。挑战编号仅发给有资格的本人。
type revivalChoice struct {
	ID           string   `json:"id,omitempty"`
	Title        string   `json:"title"`
	Kind         string   `json:"kind"`
	Reason       string   `json:"reason,omitempty"`
	VerifyReason string   `json:"verify_reason,omitempty"`
	Remaining    int      `json:"remaining"`
	Choices      []string `json:"choices,omitempty"`
}

func (s *Service) recoveryRecords(user int64) map[int64]model.Verification {
	records := make(map[int64]model.Verification)
	for _, v := range s.store.Recoveries(s.botIdentity().ID, user) {
		// 同群的新一轮应当已撤销前一轮。多条有效记录时，来源不明确。
		if _, duplicate := records[v.ChatID]; duplicate {
			records[v.ChatID] = model.Verification{}
			continue
		}
		records[v.ChatID] = v
	}
	return records
}

func (s *Service) restrictionFor(acc Access, v model.Verification) (revivalChoice, bool) {
	chat, member := acc.Chat, acc.Member
	item := revivalChoice{Title: chat.Title}
	if !chat.IsGroup() || member.UntilDate > 0 && member.UntilDate <= time.Now().Unix() {
		return item, false
	}
	switch {
	case member.Status == "kicked":
		item.Kind = "ban"
	case member.Status == "restricted" && restrictedMemberPresent(member):
		item.Kind = "mute"
		if member.CanSendMessages {
			item.Kind = "limited"
		}
	default:
		return item, false
	}
	if item.Title == "" {
		item.Title = "未命名群组"
	}
	st := s.store.Settings(chat.ID)
	challenge, pending := s.store.PendingVerify(chat.ID, member.User.ID)
	_, night := s.store.NightLock(chat.ID)
	// 仅在验证记录已确认来源并匹配当前限制时，才把这个原因展示给成员。
	if !pending {
		if v.Type != "" && (v.Status == "timeout" || v.Status == "failed") &&
			v.RecoveryBot == acc.Bot.User.ID && recoverySource(v) && s.matchesRecovery(v, member) {
			item.VerifyReason = verifyFailReason(v, v.Status)
		} else if latest, ok := s.store.LatestVerifyPenalty(acc.Bot.User.ID, chat.ID, member.User.ID); ok {
			matched := false
			switch {
			case member.Status == "kicked" && member.UntilDate == 0:
				matched = latest.RecoveryBanAt > 0 && latest.FailPenalty != nil && latest.FailPenalty.Action == model.PenaltyBan
			case member.Status == "restricted":
				matched = stillOurLock(latest, member)
				if !matched {
					if lock, hasLock := s.store.MuteLock(chat.ID, member.User.ID); hasLock && lock.VerificationID == latest.ID && ownsMute(lock, member) {
						matched = true
					}
				}
			}
			if matched {
				item.VerifyReason = verifyFailReason(latest, latest.Status)
			}
		}
	}
	switch {
	case pending && !challenge.RecoveryBlocked && stillOurLock(challenge, member):
		item.Reason = "入群验证进行中，请在机器人私聊里继续验证。"
	case chat.Type != "supergroup" || !st.RevivalEnabled:
		item.Reason = "本群未开启小游戏复活，请联系群管理员。"
	case s.store.Policy().PauseRevival:
		item.Reason = "平台已暂停小游戏复活。"
	case s.revivalURL() == "":
		item.Reason = "小游戏暂不可用，请联系群管理员。"
	case st.GroupClosed || night:
		item.Reason = "请在群恢复开放后再试。"
	case !acc.Bot.IsManager() || !acc.Bot.Flags().CanRestrictMembers:
		item.Reason = "机器人缺少解限权限，请联系群管理员。"
	case v.RecoveryKind == "ban" && v.RecoveryBanAt == 0 && member.Status == "kicked":
		item.Reason = "尚未确认封禁来源，请稍后刷新或联系群管理员。"
	case pending || v.RecoveryBot != acc.Bot.User.ID || !recoverySource(v) || !s.matchesRecovery(v, member):
		item.Reason = "该限制需由群管理员处理。"
	case v.RecoveryTries >= model.MaxRevivalTries:
		item.Reason = "本次挑战次数已用完，请联系群管理员。"
	default:
		item.ID = v.ID
		item.Kind = v.RecoveryKind
		item.Remaining = model.MaxRevivalTries - v.RecoveryTries
		if st.RevivalMode == "choice" {
			item.Choices = revivalPool(st)
		}
	}
	return item, true
}

func (s *Service) showRevival(ctx context.Context, user int64) {
	list := s.ChatDirectory(ctx, user)
	var text strings.Builder
	text.WriteString("🔒 <b>我的受限群聊</b>")
	if len(list.Restricted) == 0 && !list.Incomplete {
		text.WriteString("\n\n当前没有受限的群聊。")
	}
	var kb *tg.InlineKeyboard
	labels := map[string]string{"ban": "已封禁", "mute": "已禁言", "restrict": "已禁言", "limited": "部分权限受限"}
	for i, group := range list.Restricted {
		if i == 15 {
			fmt.Fprintf(&text, "\n\n另有 %d 个群，请在小程序查看。", len(list.Restricted)-i)
			break
		}
		title := strings.Join(strings.Fields(group.Title), " ")
		fmt.Fprintf(&text, "\n\n<b>%s</b> · %s\n", esc(clip(title, 38)), labels[group.Kind])
		if group.VerifyReason != "" {
			label := "限制原因"
			if group.Kind == "ban" {
				label = "封禁原因"
			}
			fmt.Fprintf(&text, "%s：%s\n", label, esc(group.VerifyReason))
		}
		if group.Reason != "" {
			text.WriteString(esc(group.Reason))
		} else {
			fmt.Fprintf(&text, "🎮 可复活 · 剩余 %d 次", group.Remaining)
			if address := s.revivalURL(); kb == nil && address != "" {
				kb = keyboard(row(revivalButton(address)))
			}
		}
	}
	if list.Incomplete {
		text.WriteString("\n\n部分群暂时无法核对，请稍后发送 /revive 刷新。")
	}
	if kb != nil {
		text.WriteString("\n\n每局 60 秒，开始挑战即计次。解封后请从原入口重新加入群聊。")
	} else if len(list.Restricted) > 15 && s.MiniAppURL() != "" {
		kb = keyboard(row(s.miniButton(0)))
	}
	_, _ = s.tg.SendMessage(ctx, user, text.String(), kb)
}
