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

// 私聊编辑器共用草稿存储，旧消息和切群前的输入不能覆盖当前面板。
func (s *Service) presentToolDraft(ctx context.Context, user, chatID int64, mid int, kind, text string, kb *tg.InlineKeyboard, draft any) error {
	raw, err := json.Marshal(draft)
	if err != nil {
		return err
	}
	prior, ok := s.store.Panel(user)
	if !ok || prior.SelectedChat != chatID || (mid != 0 && mid != prior.MessageID) {
		return bad("面板已更新，请重新打开")
	}
	page := s.prepareMenu(ctx, user, chatID, kb)
	if mid == 0 {
		msg, sendErr := s.tg.SendMessage(ctx, user, text, kb)
		if sendErr != nil || msg.MessageID <= 0 {
			return bad("发送输入提示失败，请重试")
		}
		mid = msg.MessageID
	} else {
		if _, editErr := s.tg.EditMessageText(ctx, user, mid, text, kb); editErr != nil && !tg.IsMessageNotModified(editErr) {
			return bad("面板已过期，请重新打开")
		}
	}
	err = s.store.UpdatePanel(user, func(p *model.Panel) error {
		if p.SelectedChat != chatID || p.MessageID != prior.MessageID || p.PrivateChatID != user || p.ToolExpected != prior.ToolExpected {
			return bad("面板已更新，请重新打开")
		}
		p.MessageID = mid
		p.ToolKind, p.ToolExpected, p.ToolChat, p.ToolPromptID = kind, string(raw), chatID, mid
		p.ToolExpiresAt = time.Now().Add(10 * time.Minute)
		return nil
	})
	if err == nil {
		s.publishMenu(user, mid, page)
	}
	return err
}

func (s *Service) clearToolInput(userID int64) {
	_ = s.store.UpdatePanel(userID, func(p *model.Panel) error {
		p.ToolKind, p.ToolExpected, p.ToolPromptID, p.ToolChat = "", "", 0, 0
		p.ToolExpiresAt = time.Time{}
		return nil
	})
}

func (s *Service) promptToolInput(ctx context.Context, userID, privateID, chatID int64, kind, expected string) error {
	prompt := map[string]string{
		"repeat-min":          "输入最短有效字数（1–4096）。",
		"repeat-threshold":    "输入相似度百分比（70–99），例如 85。",
		"repeat-self-window":  "输入同账号重发间隔（1–1440 分钟）。",
		"repeat-cross-window": "输入跨账号重发间隔（1–1440 分钟）。",
		"repeat-self-mute":    "输入同账号复读的禁言时长（1–40000 分钟）。",
		"repeat-cross-mute":   "输入跨账号复读的禁言时长（1–40000 分钟）。",
		"spam-allow":          "发送完整白名单，用空格分隔用户或频道 ID。发送「清空」可移除全部 ID。",
		"spam-name":           "输入昵称字数上限（1–256）。",
		"spam-length":         "输入消息字数上限（1–4096）。",
		"spam-minutes":        "输入禁言时长（1–40000 分钟）。",
		"spam-delete":         "输入提醒保留时长（0–86400 秒），0 表示一直保留。",
		"night-time":          "输入每天的限制时段，例如 <code>23:00-07:30</code> 或 <code>0-6</code>。",
		"night-zone":          "输入时区，例如 <code>Asia/Shanghai</code> 或 <code>Europe/Berlin</code>。",
		"speech-channel":      "输入你和机器人共同管理的频道 ID。输入 0 取消订阅要求。",
		"speech-delete":       "输入提醒保留时长（0–86400 秒），0 表示一直保留。",
		"speech-words":        "每行输入一个昵称禁用词，最多 50 个。发送「清空」移除全部禁用词。",
		"rate-limit-window":   "输入限速时段，例如 <code>10 秒</code>、<code>3 分钟</code> 或 <code>1 小时</code>。只输入数字时按秒计算。",
		"rate-limit-count":    "输入每位成员在时段内允许发送的正整数消息条数。",
		"rate-limit-mute":     "输入超限后的禁言时长（1–40000 分钟）。",
		"rate-limit-reminder": "输入提醒保留时长（0–86400 秒），0 表示一直保留。",
		"new-member-minutes":  "输入新成员禁言时长（0–40000 分钟）。\n输入 0 表示永久禁言。",
		"welcome-button":      "输入按钮文字和 HTTPS 链接，格式：按钮文字 | https://example.com。",
	}[kind]
	if strings.HasPrefix(kind, "cleanup-") {
		label := cleanupNames[strings.TrimPrefix(kind, "cleanup-")]
		seconds, _ := strconv.Atoi(expected)
		prompt = "♻️ " + label + " · " + reminderText(seconds) + "。输入 0 至 86400 秒，0 表示一直保留。"
	}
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
		prompt = "<b>请回复这条消息</b>\n\n" + prompt
		if kind == "welcome-button" {
			keyboard = oneEach(btn("❌ 取消", "wc:"+itoa(chatID)+":button-cancel"))
		}
		if key, ok := strings.CutPrefix(kind, "cleanup-"); ok {
			keyboard = oneEach(btn("❌ 取消", "nav:"+itoa(chatID)+":"+reminderScreens[key]))
		}
		if kind == "spam-allow" || kind == "spam-delete" {
			var cfg model.AntiSpam
			if json.Unmarshal([]byte(expected), &cfg) != nil {
				return bad("设置已过期")
			}
			if kind == "spam-delete" {
				prompt = "<b>♻️ 删除提醒</b>\n\n当前设置：" + reminderText(cfg.DeleteSec) + "\n\n" + prompt
			} else if len(cfg.Allow) > 0 {
				var ids []string
				for _, id := range cfg.Allow {
					ids = append(ids, itoa(id))
				}
				prompt += "\n\n<b>当前白名单</b>\n<code>" + strings.Join(ids, " ") + "</code>"
			}
		}
	}
	page := s.prepareMenu(ctx, userID, chatID, keyboard)
	msg, err := s.tg.SendMessage(ctx, privateID, prompt+"\n发送 /start 取消。", keyboard)
	if err != nil {
		return bad("输入提示发送失败")
	}
	s.publishMenu(userID, msg.MessageID, page)
	return s.store.UpdatePanel(userID, func(p *model.Panel) error {
		if keyboard != nil {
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
	if p.ToolKind == welcomeTool {
		if err := s.welcomeInput(ctx, m, p); err != nil {
			s.menuNotice(ctx, m.Chat.ID, err.Error())
		}
		return true
	}
	if p.ToolKind == "welcome-button" {
		if err := s.welcomeButtonInput(ctx, m, p); err != nil {
			s.menuNotice(ctx, m.Chat.ID, err.Error())
		}
		return true
	}
	if m.ReplyToMessage == nil && p.ToolKind != "new-member-minutes" && (!strings.HasPrefix(p.ToolKind, "cleanup-") || m.MessageID <= p.ToolPromptID) {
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
	if strings.HasPrefix(p.ToolKind, "repeat-") {
		return repeatInput(p, input)
	}
	if strings.HasPrefix(p.ToolKind, "cleanup-") {
		n, err := strconv.Atoi(input)
		prev, prevErr := strconv.Atoi(p.ToolExpected)
		if err != nil || prevErr != nil || n < 0 || n > 86400 {
			return "", SettingsPatch{}, bad("请输入 0 至 86400 的整数秒")
		}
		change := cleanupChange{key: strings.TrimPrefix(p.ToolKind, "cleanup-"), from: prev, to: n}
		return reminderScreens[change.key], SettingsPatch{CleanupChange: &change}, nil
	}
	if strings.HasPrefix(p.ToolKind, "spam-") {
		return spamInput(p, input)
	}
	if p.ToolKind == "new-member-minutes" {
		return newMemberRestrictionInput(p, input)
	}
	if strings.HasPrefix(p.ToolKind, "rate-limit-") {
		return rateLimitInput(p, input)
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
		screen := "speech"
		if p.ToolKind == "speech-words" {
			screen = "legacy"
		}
		return screen, SettingsPatch{SpeechChecks: &next, ExpectedSpeechChecks: &prev}, nil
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

func rateLimitInput(p model.Panel, input string) (string, SettingsPatch, error) {
	var baseline rateLimitToolBaseline
	if json.Unmarshal([]byte(p.ToolExpected), &baseline) != nil {
		return "", SettingsPatch{}, bad("设置已过期")
	}
	previous := baseline.RateLimit
	next := previous
	switch p.ToolKind {
	case "rate-limit-window":
		seconds, err := parseRateLimitWindow(input)
		if err != nil {
			return "", SettingsPatch{}, err
		}
		next.WindowSeconds = seconds
	case "rate-limit-count":
		count, err := strconv.Atoi(input)
		if err != nil || count < 1 {
			return "", SettingsPatch{}, bad("限速条数需为正整数")
		}
		next.MaxMessages = count
	case "rate-limit-mute":
		minutes, err := strconv.Atoi(input)
		if err != nil || minutes < 1 || minutes > model.MaxMuteMinutes {
			return "", SettingsPatch{}, bad("禁言时长需为 1 到 40000 分钟")
		}
		next.MuteMinutes = minutes
	case "rate-limit-reminder":
		seconds, err := strconv.Atoi(input)
		if err != nil || seconds < 0 || seconds > 86400 {
			return "", SettingsPatch{}, bad("提醒保留时间需为 0 到 86400 秒")
		}
		next.ReminderDeleteSec = seconds
	default:
		return "", SettingsPatch{}, bad("输入类型无效")
	}
	return "rate-limit", SettingsPatch{ExpectedUpdatedAt: &baseline.UpdatedAt, RateLimit: &next, ExpectedRateLimit: &previous}, nil
}

func parseRateLimitWindow(input string) (int64, error) {
	value := strings.Join(strings.Fields(input), "")
	multiplier := int64(1)
	for _, unit := range []struct {
		labels []string
		value  int64
	}{{[]string{"小时", "小時", "时", "時", "小时"}, 3600}, {[]string{"分钟", "分鐘", "分"}, 60}, {[]string{"秒"}, 1}} {
		matched := false
		for _, label := range unit.labels {
			if strings.HasSuffix(value, label) {
				value = strings.TrimSuffix(value, label)
				multiplier = unit.value
				matched = true
				break
			}
		}
		if matched {
			break
		}
	}
	amount, err := strconv.ParseInt(value, 10, 64)
	if err != nil || amount < 1 || amount > model.MaxRateLimitWindowSeconds/multiplier {
		return 0, bad("限速时段需为正整数秒、分钟或小时")
	}
	return amount * multiplier, nil
}
