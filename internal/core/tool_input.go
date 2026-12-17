package core

import (
	"context"
	"encoding/json"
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
	prompt := "请回复这条消息，发送时段，例如 0-6 或 23:00-07:30。"
	if kind == "night-zone" {
		prompt = "请回复这条消息，发送 IANA 时区，例如 Asia/Shanghai 或 Europe/Berlin。"
	}
	msg, err := s.tg.SendMessage(ctx, privateID, prompt+"\n发送 /start 取消。", nil)
	if err != nil {
		return bad("输入提示发送失败")
	}
	return s.store.UpdatePanel(userID, func(p *model.Panel) error {
		p.ToolKind, p.ToolChat, p.ToolPromptID, p.ToolExpected = kind, chatID, msg.MessageID, expected
		p.ToolExpiresAt = time.Now().Add(10 * time.Minute)
		return nil
	})
}

func (s *Service) handleToolInput(ctx context.Context, m *tg.Message) bool {
	p, ok := s.store.Panel(m.From.ID)
	if !ok || p.ToolKind == "" || m.ReplyToMessage == nil || m.ReplyToMessage.MessageID != p.ToolPromptID {
		return false
	}
	if !time.Now().Before(p.ToolExpiresAt) || p.SelectedChat != p.ToolChat {
		s.clearToolInput(m.From.ID)
		_, _ = s.tg.SendMessage(ctx, m.Chat.ID, "输入已过期，请重新打开设置。", nil)
		return true
	}
	var expected model.NightMode
	if err := json.Unmarshal([]byte(p.ToolExpected), &expected); err != nil {
		s.clearToolInput(m.From.ID)
		return true
	}
	next := expected
	var err error
	if p.ToolKind == "night-time" {
		period := strings.ReplaceAll(strings.TrimSpace(m.Text), "—", "-")
		period = strings.ReplaceAll(period, "–", "-")
		start, end, found := strings.Cut(period, "-")
		if !found {
			err = bad("请发送有效时段，例如 23:00-07:30")
		} else {
			next.Start, next.End = strings.TrimSpace(start), strings.TrimSpace(end)
		}
	} else if p.ToolKind == "night-zone" {
		next.Timezone = strings.TrimSpace(m.Text)
	} else {
		err = bad("输入类型无效")
	}
	if err == nil {
		_, err = s.PatchSettings(ctx, m.From.ID, p.ToolChat, SettingsPatch{NightMode: &next, ExpectedNightMode: &expected})
	}
	if err != nil {
		_, _ = s.tg.SendMessage(ctx, m.Chat.ID, esc(err.Error()), nil)
		return true
	}
	s.clearToolInput(m.From.ID)
	_ = s.showScreen(ctx, m.From.ID, m.Chat.ID, 0, p.ToolChat, "night")
	return true
}
