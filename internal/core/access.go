package core

import (
	"context"
	"log/slog"
	"sort"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

type Access struct {
	Chat     model.Chat
	Member   tg.ChatMember
	Bot      tg.ChatMember
	ReadOnly bool
}

type ChatView struct {
	AvatarURL                  string         `json:"avatar_url,omitempty"`
	DefaultWelcomeText         string         `json:"default_welcome_text,omitempty"`
	CanCleanDeleted            bool           `json:"can_clean_deleted"`
	JEV                        JEVStatus      `json:"jev"`
	CanSetNewMemberRestriction bool           `json:"can_set_new_member_restriction"`
	CanScheduleNight           bool           `json:"can_schedule_night"`
	RevivalProblem             string         `json:"revival_problem,omitempty"`
	Chat                       model.Chat     `json:"chat"`
	Settings                   model.Settings `json:"settings"`
	ReadOnly                   bool           `json:"read_only"`
	CanManage                  bool           `json:"can_manage"`
	CanControlAccess           bool           `json:"can_control_access"`
	BotCanRestrict             bool           `json:"bot_can_restrict"`
	BotCanDelete               bool           `json:"bot_can_delete"`
	// BotCanInviteUsers is the live can_invite_users of the bot, needed to decide
	// join requests. It is false whenever the lookup did not return it.
	BotCanInviteUsers bool   `json:"bot_can_invite_users"`
	Role              string `json:"role"`
}

// 群管接口只认 Telegram 实时管理权限。平台概览使用单独的只读查询。
func (s *Service) Access(ctx context.Context, userID, chatID int64, need string) (Access, error) {
	chat, ok := s.store.Chat(chatID)
	if !ok || chat.Removed {
		return Access{}, missing("聊天不存在或已移除")
	}
	a := actionOf(ctx)
	if a != nil && a.user == userID && (need == "settings" || need == "view") {
		if cached, ok := a.access[chatID]; ok && cached.Chat.Type == chat.Type {
			cached.Chat = chat
			return s.authorize(cached, need)
		}
	}
	acc, err := s.liveMembership(ctx, userID, chat)
	if err != nil {
		return Access{}, err
	}
	if !acc.Member.IsManager() {
		return Access{}, denied("你已没有该聊天的管理权限")
	}
	if a != nil && a.user == userID && (need == "settings" || need == "view") {
		a.access[chatID] = acc
	}
	return s.authorize(acc, need)
}

// 管理列表和本人受限列表共用一次实时查询。只有管理员能获得群设置。
func (s *Service) liveMembership(ctx context.Context, userID int64, chat model.Chat) (Access, error) {
	chatID := chat.ID
	identity := s.botIdentity()
	botMember, botErr := s.tg.GetChatMember(ctx, chatID, identity.ID)
	if botErr != nil || identity.ID <= 0 || botMember.User.ID != identity.ID {
		slog.Warn("bot membership lookup failed", "chat", chatID, "err", botErr)
		return Access{}, denied("无法确认机器人权限，已拒绝")
	}
	chat.BotStatus = botMember.Status
	chat.BotPerms = botMember.Flags()
	chat.Removed = botMember.Status == "left" || botMember.Status == "kicked"
	_ = s.store.UpsertChat(chat)

	if chat.Removed {
		return Access{}, denied("机器人已不在该聊天")
	}

	member, memErr := s.tg.GetChatMember(ctx, chatID, userID)
	if memErr != nil || userID <= 0 || member.User.ID != userID {
		slog.Warn("actor membership lookup failed", "chat", chatID, "user", userID, "err", memErr)
		return Access{}, denied("无法确认你的权限，已拒绝")
	}
	prev, had := s.store.Admin(chatID, userID)
	_ = s.store.PutAdmin(model.Admin{
		ChatID: chatID, UserID: userID, Status: member.Status, Flags: member.Flags(),
	})
	if !member.IsManager() && had && prev.IsManager() {
		_ = s.store.AddAudit(chatID, userID, "admin_revoked", "实时校验已不是管理员")
	} else if member.IsManager() && (!had || !prev.IsManager()) {
		_ = s.store.AddAudit(chatID, userID, "admin_granted", "实时校验为管理员")
	}
	return Access{Chat: chat, Bot: botMember, Member: member}, nil
}

func (s *Service) authorize(acc Access, need string) (Access, error) {
	chat, member, botMember := acc.Chat, acc.Member, acc.Bot
	if need == "settings" && !controlAllowed(member, s.store.Settings(chat.ID).ControlAccess) {
		return acc, denied("当前控制权限不允许你配置机器人")
	}
	if !botMember.IsManager() && need != "view" {
		return acc, denied("机器人不是管理员，未执行")
	}
	if (need == "restrict" || need == "perms") && chat.IsChannel() {
		return acc, denied("频道没有这项群功能")
	}
	switch need {
	case "view", "settings":
		return acc, nil
	case "restrict", "perms":
		if !member.Flags().CanRestrictMembers {
			return acc, denied("你没有限制成员的权限")
		}
		if !botMember.Flags().CanRestrictMembers {
			return acc, denied("机器人没有限制成员的权限，未执行")
		}
	case "delete":
		if !member.Flags().CanDeleteMessages {
			return acc, denied("你没有删除消息的权限")
		}
		if !botMember.Flags().CanDeleteMessages {
			return acc, denied("机器人没有删除消息的权限，未执行")
		}
	default:
		return acc, denied("未知操作")
	}
	return acc, nil
}

func (s *Service) VisibleChats(ctx context.Context, userID int64) ([]ChatView, error) {
	return s.ChatDirectory(ctx, userID).Chats, nil
}

func (s *Service) ChatDirectory(ctx context.Context, userID int64) ChatDirectory {
	chats := s.store.Chats()
	sort.Slice(chats, func(i, j int) bool { return chats[i].ID < chats[j].ID })
	out := ChatDirectory{Chats: []ChatView{}, Restricted: []revivalChoice{}}
	records := s.recoveryRecords(userID)
	for _, c := range chats {
		if ctx.Err() != nil {
			out.Incomplete = true
			break
		}
		if c.Type == "private" || c.Removed {
			continue
		}
		acc, err := s.liveMembership(ctx, userID, c)
		if err != nil {
			previous, _ := s.store.Admin(c.ID, userID)
			if _, ok := records[c.ID]; ok || previous.Status == "kicked" || previous.Status == "restricted" {
				out.Incomplete = true
			}
			continue
		}
		if acc.Member.IsManager() {
			out.Chats = append(out.Chats, s.viewOf(acc))
		} else if item, restricted := s.restrictionFor(acc, records[c.ID]); restricted {
			out.Restricted = append(out.Restricted, item)
		}
	}
	return out
}

func (s *Service) ChatDetail(ctx context.Context, userID, chatID int64) (ChatView, error) {
	acc, err := s.Access(ctx, userID, chatID, "view")
	if err != nil {
		return ChatView{}, err
	}
	if acc.ReadOnly || !acc.Member.IsManager() {
		return ChatView{}, denied("你已没有该聊天的管理权限")
	}
	return s.viewOf(acc), nil
}

func (s *Service) viewOf(acc Access) ChatView {
	st := s.store.Settings(acc.Chat.ID)
	var revivalProblem string
	if s.store.Policy().PauseRevival {
		revivalProblem = "平台已暂停小游戏复活。"
	} else if s.revivalURL() == "" {
		revivalProblem = "小游戏复活缺少小程序 HTTPS 入口。"
	}
	role := acc.Member.Status
	if acc.ReadOnly {
		role = "owner_view"
	}
	available := s.aiAvailable()
	return ChatView{
		AvatarURL:                  "/api/chats/" + itoa(acc.Chat.ID) + "/avatar",
		DefaultWelcomeText:         model.DefaultWelcomeText,
		CanCleanDeleted:            acc.Chat.IsGroup() && !acc.ReadOnly && acc.Member.Flags().CanRestrictMembers && controlAllowed(acc.Member, st.ControlAccess) && acc.Bot.IsManager() && acc.Bot.Flags().CanRestrictMembers,
		JEV:                        JEVStatus{Configured: available},
		CanSetNewMemberRestriction: acc.Chat.Type == "supergroup" && !acc.ReadOnly && acc.Member.Flags().CanRestrictMembers && controlAllowed(acc.Member, st.ControlAccess) && acc.Bot.IsManager(),
		CanScheduleNight:           !acc.ReadOnly && acc.Member.Flags().CanRestrictMembers,
		RevivalProblem:             revivalProblem,
		Chat:                       acc.Chat,
		Settings:                   groupSettings(s.publicSettings(st), available),
		ReadOnly:                   acc.ReadOnly,
		CanManage:                  !acc.ReadOnly && controlAllowed(acc.Member, st.ControlAccess) && acc.Bot.IsManager(),
		CanControlAccess:           !acc.ReadOnly && acc.Member.Status == "creator" && acc.Bot.IsManager(),
		BotCanRestrict:             acc.Bot.Flags().CanRestrictMembers,
		BotCanDelete:               acc.Bot.Flags().CanDeleteMessages,
		BotCanInviteUsers:          acc.Bot.IsManager() && acc.Bot.Flags().CanInviteUsers,
		Role:                       role,
	}
}
