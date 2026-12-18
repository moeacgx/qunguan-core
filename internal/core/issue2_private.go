package core

import (
	"context"
	"fmt"
	"strings"

	"qunguan/internal/captcha"
	"qunguan/internal/model"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

const verifyStartPrefix = "vf_"

func (s *Service) handlePrivateVerify(ctx context.Context, m *tg.Message, command, args string) bool {
	if m.From.ID == 0 || m.From.ID != m.Chat.ID || m.SenderChat != nil {
		return false
	}
	if command != "" && command != "verify" && !(command == "start" && strings.HasPrefix(args, verifyStartPrefix)) {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	var id, answer string
	switch command {
	case "start":
		id = strings.TrimPrefix(args, verifyStartPrefix)
		v, err := s.activeVerify(m.From.ID, id)
		if err == nil {
			err = s.sendPrivateVerifyPrompt(ctx, v)
		}
		s.sendPrivateVerifyResult(ctx, m.Chat.ID, err)
		return true
	case "verify":
		id, answer, _ = strings.Cut(args, " ")
		if id == "" || strings.TrimSpace(answer) == "" {
			s.sendPrivateVerifyResult(ctx, m.Chat.ID, bad("请回复当前验证消息，或使用 /verify 会话编号 答案"))
			return true
		}
	default:
		reply := m.ReplyToMessage
		if reply == nil || reply.MessageID <= 0 || reply.From == nil || reply.From.ID != s.botIdentity().ID {
			return false
		}
		s.store.View(func(state *store.State) {
			for _, v := range state.Verify {
				if v.UserID == m.From.ID && v.PrivateMessageID == reply.MessageID {
					id = v.ID
					break
				}
			}
		})
		if id == "" {
			return false
		}
		answer = m.Text
	}
	v, err := s.activeVerify(m.From.ID, id)
	if err == nil {
		if !isVerifyText(v.Type) || v.PrivateMessageID == 0 {
			err = bad("请先打开群里的私聊验证链接")
		} else if strings.TrimSpace(answer) == "" {
			err = bad("请发送文字答案")
		} else {
			err = s.submitVerifyAnswer(ctx, v, answer)
		}
	}
	if err == nil {
		_, _ = s.tg.SendMessage(ctx, m.Chat.ID, "验证已通过，请返回原群。", nil)
	} else {
		s.sendPrivateVerifyResult(ctx, m.Chat.ID, err)
	}
	return true
}

func (s *Service) sendPrivateVerifyPrompt(ctx context.Context, v model.Verification) error {
	if v.Type != "image" && v.Type != "qa" {
		return bad("请使用群里的验证按钮")
	}
	chat, ok := s.store.Chat(v.ChatID)
	if !ok || chat.Removed || !chat.IsGroup() {
		return bad("原验证群不可用")
	}
	prompt := fmt.Sprintf("群：%s\n%s\n请回复这条消息，或发送 /verify %s 答案。", esc(chat.Title), esc(v.Prompt), v.ID)
	var msg tg.Message
	var err error
	if v.Type == "image" {
		var png []byte
		png, err = captcha.PNG(v.Answer)
		if err == nil {
			msg, err = s.tg.SendPhoto(ctx, v.UserID, png, prompt, nil)
		}
	} else {
		msg, err = s.tg.SendMessage(ctx, v.UserID, prompt, nil)
	}
	if err != nil || msg.MessageID <= 0 {
		return bad("发送验证题失败，请重试")
	}
	// 持久化私聊题目时同时保留外部处罚写入的失效标记。
	s.revivalMu.Lock()
	defer s.revivalMu.Unlock()
	latest, ok := s.store.Verify(v.ID)
	if !ok || latest.Status != "pending" || latest.RecoveryBlocked {
		s.scheduleCleanup(v.UserID, msg.MessageID, 0)
		return bad("验证已结束，请联系管理员。")
	}
	v = latest
	previous := v.PrivateMessageID
	v.PrivateMessageID = msg.MessageID
	if err := s.store.PutVerify(v); err != nil {
		v.PrivateMessageID = previous
		_ = s.store.PutVerify(v)
		_ = s.tg.DeleteMessage(ctx, v.UserID, msg.MessageID)
		return bad("保存验证题失败，请重试")
	}
	if previous > 0 {
		s.scheduleCleanup(v.UserID, previous, 0)
	}
	return nil
}

func (s *Service) sendPrivateVerifyResult(ctx context.Context, chatID int64, err error) {
	if err != nil {
		_, _ = s.tg.SendMessage(ctx, chatID, esc(err.Error()), nil)
	}
}
