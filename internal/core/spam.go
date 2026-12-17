package core

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"unicode/utf8"

	"qunguan/internal/jev"
	"qunguan/internal/model"
	"qunguan/internal/tg"
)

type spamOption struct {
	key   string
	label string
}

var spamRows = [][]spamOption{
	{{"ai", "AI屏蔽垃圾消息"}},
	{{"sender", "屏蔽频道马甲"}},
	{{"channel", "屏蔽频道转发"}, {"user", "屏蔽用户转发"}},
	{{"external", "屏蔽外部引用"}, {"editmedia", "屏蔽编辑消息为媒体"}},
	{{"edited", "屏蔽编辑消息"}, {"rich", "屏蔽富文本"}},
	{{"link", "屏蔽链接"}, {"mention", "屏蔽@用户"}},
	{{"command", "清除命令消息"}, {"emoji", "屏蔽自定义贴纸"}},
	{{"long", "屏蔽超长消息"}},
	{{"name", "屏蔽超长昵称"}},
}

func validateSpam(value model.AntiSpam) (model.AntiSpam, error) {
	if !slices.Contains([]string{"warn", "delete", "mute", "kick", "ban"}, value.Action) || !slices.Contains([]string{"mute", "kick", "ban"}, value.Escalation) {
		return value, bad("请选择有效的反垃圾处置")
	}
	if value.Warnings < 1 || value.Warnings > 5 || value.Minutes < 1 || value.Minutes > model.MaxMuteMinutes {
		return value, bad("警告次数需为 1 到 5，禁言时长需为 1 到 40000 分钟")
	}
	if value.MessageLimit < 1 || value.MessageLimit > 4096 || value.NameLimit < 1 || value.NameLimit > 256 {
		return value, bad("消息长度需为 1 到 4096，昵称长度需为 1 到 256")
	}
	if value.DeleteSec < 0 || value.DeleteSec > 86400 {
		return value, bad("删除提醒时间需为 0 到 86400 秒")
	}
	if len(value.Allow) > 100 {
		return value, bad("白名单最多 100 个 ID")
	}
	for _, id := range value.Allow {
		if id == 0 || id <= -(1<<52) || id >= 1<<52 {
			return value, bad("白名单 ID 无效")
		}
	}
	filters := map[string]bool{}
	for _, options := range spamRows {
		for _, option := range options {
			if value.Filters[option.key] {
				filters[option.key] = true
			}
		}
	}
	for key, on := range value.Filters {
		if on && !filters[key] {
			return value, bad("反垃圾规则无效")
		}
	}
	value.Filters = filters
	value.Allow = append([]int64{}, value.Allow...)
	return value, nil
}

func sameSpam(a, b model.AntiSpam) bool {
	return maps.Equal(a.Filters, b.Filters) && slices.Equal(a.Allow, b.Allow) &&
		a.MessageLimit == b.MessageLimit && a.NameLimit == b.NameLimit && a.Action == b.Action &&
		a.Warnings == b.Warnings && a.Escalation == b.Escalation &&
		a.Minutes == b.Minutes && a.DeleteSec == b.DeleteSec
}

func spamMatch(m *tg.Message, edited bool, st model.AntiSpam, text string) string {
	f := st.Filters
	switch {
	case edited && f["edited"]:
		return "编辑消息"
	case edited && f["editmedia"] && m.HasMedia():
		return "编辑后的媒体"
	case f["external"] && m.ExternalReply != nil:
		return "外部引用"
	case f["long"] && utf8.RuneCountInString(text) > st.MessageLimit:
		return "超长消息"
	case f["name"] && utf8.RuneCountInString(m.From.Model().Display()) > st.NameLimit:
		return "超长昵称"
	case f["rich"] && m.RichMessage != nil:
		return "富文本"
	case f["emoji"] && m.Sticker != nil && m.Sticker.Type == "custom_emoji":
		return "自定义贴纸"
	}
	if origin := m.ForwardOrigin; origin != nil {
		switch origin.Type {
		case "channel":
			if f["channel"] {
				return "频道转发"
			}
		case "user", "hidden_user":
			if f["user"] {
				return "用户转发"
			}
		}
	}
	for _, entities := range [][]tg.MessageEntity{m.Entities, m.CaptionEntities} {
		for _, e := range entities {
			switch e.Type {
			case "url", "text_link":
				if f["link"] {
					return "链接"
				}
			case "mention", "text_mention":
				if f["mention"] {
					return "提及用户"
				}
			case "custom_emoji":
				if f["emoji"] {
					return "自定义表情"
				}
			case "bold", "italic", "underline", "strikethrough", "spoiler", "code", "pre", "blockquote", "expandable_blockquote":
				if f["rich"] {
					return "富文本"
				}
			}
		}
	}
	return ""
}

// 匿名管理员、关联频道自动转发和白名单单独识别。频道身份无法可靠映射到个人。
func (s *Service) checkSpam(ctx context.Context, m *tg.Message, edited bool, st model.Settings, text string, skipAI bool) bool {
	return s.checkSpamWithMember(ctx, m, edited, st, text, skipAI, nil)
}

func (s *Service) checkSpamWithMember(ctx context.Context, m *tg.Message, edited bool, st model.Settings, text string, skipAI bool, knownMember *tg.ChatMember) bool {
	cfg := st.AntiSpam
	if len(cfg.Filters) == 0 || m.MessageID <= 0 || m.AutomaticForward {
		return false
	}
	chat, ok := s.store.Chat(m.Chat.ID)
	if !ok || !chat.IsGroup() || chat.Removed {
		return false
	}
	if m.SenderChat != nil {
		if cfg.Filters["sender"] && m.SenderChat.Type == "channel" && m.SenderChat.ID != m.Chat.ID && !slices.Contains(cfg.Allow, m.SenderChat.ID) {
			s.executeVerdict(ctx, chat, 0, m.MessageID, verdict{action: "delete"}, "反垃圾：频道身份发言")
			return true
		}
		return false
	}
	if m.From == nil || m.From.IsBot || m.From.ID <= 0 || slices.Contains(cfg.Allow, m.From.ID) {
		return false
	}
	reason := spamMatch(m, edited, cfg, text)
	if reason == "" && (skipAI || !cfg.Filters["ai"]) {
		return false
	}
	var member tg.ChatMember
	if knownMember != nil {
		member = *knownMember
	} else {
		var err error
		member, err = s.tg.GetChatMember(ctx, chat.ID, m.From.ID)
		if err != nil {
			return false
		}
	}
	if member.IsManager() || !memberPresent(member) {
		return false
	}
	if reason == "" && text != "" {
		result, err := s.judgeContent(ctx, jev.Request{Kind: "ad", Text: text, ChatID: chat.ID, UserID: m.From.ID, Model: st.JEVModel})
		if err != nil {
			s.modlog(chat.ID, m.From.ID, "spam", "skipped_unavailable", judgmentError(err))
			return false
		}
		switch result.Action {
		case "delete", "mute", "kick":
			reason = "模型判定垃圾广告"
		}
	}
	if reason == "" {
		return false
	}
	current := s.store.Settings(chat.ID).AntiSpam
	if !sameSpam(current, cfg) {
		return false
	}
	threshold := 0
	if cfg.Action == "warn" {
		threshold = cfg.Warnings
	}
	count, fresh, err := s.store.RecordSpam(chat.ID, m.From.ID, m.MessageID, threshold)
	if err != nil {
		s.modlog(chat.ID, m.From.ID, "spam", "save_failed", "警告状态保存失败")
		return true
	}
	if !fresh {
		return true
	}
	detail := "反垃圾：" + reason
	action := cfg.Action
	if action == "warn" {
		message := fmt.Sprintf("%s %s，警告 %d/%d。", mention(*m.From), detail, count, threshold)
		s.sendModerationNotice(ctx, chat.ID, message, cfg.DeleteSec)
		s.modlog(chat.ID, m.From.ID, "spam", "warned", fmt.Sprintf("%s，警告 %d/%d", detail, count, threshold))
		action = "delete"
		if count >= threshold {
			action = cfg.Escalation
		}
	}
	s.executeVerdict(ctx, chat, m.From.ID, m.MessageID, verdict{action: action, minutes: cfg.Minutes}, detail)
	return true
}

func (s *Service) cleanCommand(ctx context.Context, m *tg.Message, st model.Settings) {
	s.cleanCommandWithMember(ctx, m, st, nil)
}

func (s *Service) cleanCommandWithMember(ctx context.Context, m *tg.Message, st model.Settings, knownMember *tg.ChatMember) {
	if !st.AntiSpam.Filters["command"] || m.SenderChat != nil || m.From == nil || m.MessageID <= 0 || slices.Contains(st.AntiSpam.Allow, m.From.ID) {
		return
	}
	chat, ok := s.store.Chat(m.Chat.ID)
	if !ok || chat.Removed {
		return
	}
	member := tg.ChatMember{}
	if knownMember != nil {
		member = *knownMember
	} else {
		var err error
		member, err = s.tg.GetChatMember(ctx, chat.ID, m.From.ID)
		if err != nil {
			return
		}
	}
	if !member.IsManager() && memberPresent(member) {
		s.executeVerdict(ctx, chat, m.From.ID, m.MessageID, verdict{action: "delete"}, "反垃圾：清除命令")
	}
}

func spamActionLabel(a string) string {
	return map[string]string{"warn": "警告", "mute": "禁言", "kick": "踢出", "ban": "踢出并封禁", "delete": "仅删除"}[a]
}

func spamSummary(cfg model.AntiSpam) string {
	label := spamActionLabel(cfg.Action)
	if cfg.Action == "warn" {
		label = fmt.Sprintf("警告 %d 次后%s", cfg.Warnings, spamActionLabel(cfg.Escalation))
	}
	if cfg.Action == "mute" || cfg.Action == "warn" && cfg.Escalation == "mute" {
		label += fmt.Sprintf(" %d 分钟", cfg.Minutes)
	}
	return label
}
