package core

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

func (s *Service) clearToolInput(userID int64) {
	_ = s.store.UpdatePanel(userID, func(p *model.Panel) error {
		p.ToolKind, p.ToolExpected, p.ToolPromptID, p.ToolChat = "", "", 0, 0
		p.ToolExpiresAt = time.Time{}
		return nil
	})
}

func (s *Service) promptToolInput(ctx context.Context, userID, privateID, chatID int64, kind, expected string) error {
	prompt := map[string]string{
		"spam-allow":         "发送完整白名单，用户或频道 ID 用空格隔开，发送「清空」移除全部 ID。",
		"spam-name":          "发送昵称长度上限，1 到 256 字。",
		"spam-length":        "发送消息长度上限，1 到 4096 字。",
		"spam-minutes":       "发送禁言时长，1 到 40000 分钟。",
		"spam-delete":        "发送提醒保留秒数，范围 0 到 86400，0 表示保留。",
		"night-time":         "发送时段，例如 0-6 或 23:00-07:30。",
		"night-zone":         "发送 IANA 时区，例如 Asia/Shanghai 或 Europe/Berlin。",
		"speech-channel":     "发送你与机器人共同管理的频道 ID，填 0 取消订阅要求。",
		"speech-delete":      "发送提醒保留秒数，范围 0 到 86400，0 表示保留。",
		"speech-words":       "发送完整昵称禁止词表，每行一个词，最多 50 项。发送「清空」移除词表。",
		"new-member-minutes": "请输入新成员入群禁言时长（0 到 40000 分钟）。输入 0 表示永久禁言。",
	}[kind]
	if prompt == "" {
		return bad("未知输入类型")
	}
	var keyboard *tg.InlineKeyboard
	if kind == "new-member-minutes" {
		var value model.NewMemberRestriction
		if json.Unmarshal([]byte(expected), &value) != nil {
			return bad("设置已过期")
		}
		prefix := "nmr:" + itoa(chatID) + ":"
		suffix := ":" + settingsFingerprint(value)
		keyboard = two(btn("🔒 永久", prefix+"forever"+suffix), btn("❌ 取消", prefix+"cancel"+suffix))
	} else {
		prompt = "请回复这条消息，" + prompt
	}
	msg, err := s.tg.SendMessage(ctx, privateID, prompt+"\n发送 /start 取消。", keyboard)
	if err != nil {
		return bad("输入提示发送失败")
	}
	return s.store.UpdatePanel(userID, func(p *model.Panel) error {
		if kind == "new-member-minutes" {
			if p.SelectedChat != chatID || msg.MessageID <= 0 {
				return bad("请重新选择群组")
			}
			p.MessageID = msg.MessageID
		}
		p.ToolKind, p.ToolChat, p.ToolPromptID, p.ToolExpected = kind, chatID, msg.MessageID, expected
		p.ToolExpiresAt = time.Now().Add(10 * time.Minute)
		return nil
	})
}

func (s *Service) handleToolInput(ctx context.Context, m *tg.Message) bool {
	p, ok := s.store.Panel(m.From.ID)
	if m.Chat.ID != m.From.ID || trim(m.Text) == "" || strings.HasPrefix(trim(m.Text), "/") || !ok || p.ToolKind == "" {
		return false
	}
	if m.ReplyToMessage == nil && p.ToolKind != "new-member-minutes" {
		return false
	}
	if m.ReplyToMessage != nil && m.ReplyToMessage.MessageID != p.ToolPromptID {
		return false
	}
	if !time.Now().Before(p.ToolExpiresAt) || p.SelectedChat != p.ToolChat || (p.ToolKind == "new-member-minutes" && p.MessageID != p.ToolPromptID) {
		s.clearToolInput(m.From.ID)
		_, _ = s.tg.SendMessage(ctx, m.Chat.ID, "输入已过期，请重新打开设置。", nil)
		return true
	}
	screen, patch, err := toolPatch(p, strings.TrimSpace(m.Text))
	if err == nil {
		_, err = s.PatchSettings(ctx, m.From.ID, p.ToolChat, patch)
	}
	if err != nil {
		_, _ = s.tg.SendMessage(ctx, m.Chat.ID, esc(err.Error()), nil)
		return true
	}
	s.clearToolInput(m.From.ID)
	mid := 0
	if screen == "new-member" {
		mid = p.ToolPromptID
	}
	_ = s.showScreen(ctx, m.From.ID, m.Chat.ID, mid, p.ToolChat, screen)
	return true
}

func toolPatch(p model.Panel, input string) (string, SettingsPatch, error) {
	if strings.HasPrefix(p.ToolKind, "spam-") {
		return spamInput(p, input)
	}
	if p.ToolKind == "new-member-minutes" {
		return newMemberRestrictionInput(p, input)
	}
	var patch SettingsPatch
	if strings.HasPrefix(p.ToolKind, "speech-") {
		var prev model.SpeechChecks
		if json.Unmarshal([]byte(p.ToolExpected), &prev) != nil {
			return "", patch, bad("设置已过期")
		}
		next := prev
		var err error
		switch p.ToolKind {
		case "speech-channel":
			next.RequireChannel, err = strconv.ParseInt(input, 10, 64)
		case "speech-delete":
			next.ReminderDeleteSec, err = strconv.Atoi(input)
		case "speech-words":
			next.NicknameWords = strings.Split(input, "\n")
			if input == "清空" {
				next.NicknameWords = nil
			}
		default:
			return "", patch, bad("输入类型无效")
		}
		if err != nil {
			return "", patch, bad("请发送有效的整数")
		}
		return "speech", SettingsPatch{SpeechChecks: &next, ExpectedSpeechChecks: &prev}, nil
	}
	var expected model.NightMode
	if json.Unmarshal([]byte(p.ToolExpected), &expected) != nil {
		return "", patch, bad("设置已过期")
	}
	next := expected
	switch p.ToolKind {
	case "night-time":
		period := strings.NewReplacer("—", "-", "–", "-").Replace(input)
		start, end, found := strings.Cut(period, "-")
		if !found {
			return "", patch, bad("请发送有效时段，例如 23:00-07:30")
		}
		next.Start, next.End = trim(start), trim(end)
	case "night-zone":
		next.Timezone = input
	default:
		return "", patch, bad("输入类型无效")
	}
	return "night", SettingsPatch{NightMode: &next, ExpectedNightMode: &expected}, nil
}
