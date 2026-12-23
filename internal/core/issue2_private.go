package core

import (
	"context"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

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
		if v.PrivateMessageID == 0 {
			err = bad("请先打开群里的私聊验证链接")
		} else if !isVerifyText(v.Type) {
			err = bad("请点选私聊验证消息里的按钮。")
		} else if strings.TrimSpace(answer) == "" {
			err = bad("请发送文字答案")
		} else {
			err = s.submitVerifyAnswer(ctx, v, answer)
		}
	}
	if err == nil {
		_, _ = s.tg.SendMessage(ctx, m.Chat.ID, "验证已通过，请返回原群。", nil)
	} else if err != errVerifyFailedNotified {
		s.sendPrivateVerifyResult(ctx, m.Chat.ID, err)
	}
	return true
}

func (s *Service) sendPrivateVerifyPrompt(ctx context.Context, v model.Verification) error {
	chat, ok := s.store.Chat(v.ChatID)
	if !ok || chat.Removed || !chat.IsGroup() {
		return bad("原验证群不可用")
	}
	startedAt := time.Now()
	answerDeadline := v.ExpiresAt
	if v.PrivateMessageID == 0 {
		answerDeadline = startedAt.Add(time.Duration(privateVerifyTimeoutSec(v)) * time.Second)
	}
	remaining := max(1, int(time.Until(answerDeadline).Seconds()))
	header := fmt.Sprintf("👥 <b>%s</b>\n⏳ 完成验证剩余 <b>%d 秒</b>\n\n", esc(chat.Title), remaining)
	prompt := header + esc(v.Prompt)
	var msg tg.Message
	var err error
	switch v.Type {
	case "image":
		png, renderErr := captcha.PNG(v.Answer)
		if renderErr != nil {
			return bad("图片生成失败，请重试")
		}
		msg, err = s.tg.SendPhoto(ctx, v.UserID, png, prompt, nil)
	case "qa":
		msg, err = s.tg.SendMessage(ctx, v.UserID, prompt+"\n请回复这条消息作答。", nil)
	case "math", "grid":
		if len(v.VerifyOptions) == 0 {
			return bad("请使用原验证消息中的按钮。")
		}
		width := 2
		if v.Type == "grid" {
			width = 3
		}
		kb := &tg.InlineKeyboard{}
		for i, option := range v.VerifyOptions {
			answer := option
			if v.Type == "grid" {
				answer = strconv.Itoa(i)
			}
			if i%width == 0 {
				kb.InlineKeyboard = append(kb.InlineKeyboard, nil)
			}
			index := i / width
			kb.InlineKeyboard[index] = append(kb.InlineKeyboard[index], btn(option, "vf:"+v.ID+":"+answer))
		}
		msg, err = s.tg.SendMessage(ctx, v.UserID, prompt, kb)
	case "arcade":
		address := s.verifyURL()
		if address == "" {
			return bad("验证小程序暂未配置 HTTPS 入口")
		}
		prompt = header + "🎮 <b>小游戏验证</b>\n点下方按钮开始，完成 5 个目标即可通过。\n倒计时内可以重试，通关后请返回群聊。"
		msg, err = s.tg.SendMessage(ctx, v.UserID, prompt, keyboard(row(tg.InlineButton{
			Text: "🎮 打开验证小程序", WebApp: &tg.WebAppInfo{URL: address + "?id=" + url.QueryEscape(v.ID)},
		})))
	case "turnstile":
		if chat.Type != "supergroup" {
			return bad("人机验证仅支持超级群，请联系管理员。")
		}
		address := s.miniURL("/verify")
		if !s.turnstileAvailable(v.ChatID) {
			return bad("人机验证暂不可用，请稍后重试。")
		}
		prompt = header + "🛡️ <b>人机验证</b>\n点下方按钮，在小程序里完成验证后返回群聊。"
		msg, err = s.tg.SendMessage(ctx, v.UserID, prompt, keyboard(row(tg.InlineButton{
			Text: "🛡️ 打开人机验证", WebApp: &tg.WebAppInfo{URL: address + "?id=" + url.QueryEscape(v.ID)},
		})))
	default:
		return bad("验证方式已变更，请联系管理员。")
	}
	if err != nil || msg.MessageID <= 0 {
		return bad("发送验证题失败，请重试")
	}
	// 只更新仍然有效的原记录，避免等待其他成员的处罚请求。
	if err := s.store.SavePrivatePrompt(v, msg.MessageID, startedAt, answerDeadline); err != nil {
		s.scheduleCleanup(v.UserID, msg.MessageID, 0)
		return bad("验证已变化或暂时无法保存，请使用最新入口。")
	}
	return nil
}

func (s *Service) sendPrivateVerifyResult(ctx context.Context, chatID int64, err error) {
	if err != nil {
		_, _ = s.tg.SendMessage(ctx, chatID, esc(err.Error()), nil)
	}
}
