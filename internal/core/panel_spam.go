package core

import (
	"context"
	"encoding/json"
	"maps"
	"strconv"
	"strings"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

func renderSpam(head, id string, cfg model.AntiSpam, penalty bool) (string, *tg.InlineKeyboard) {
	prefix := "sp:" + id + ":"
	hash := ":" + settingsFingerprint(cfg)
	button := func(label, key string) tg.InlineButton { return btn(label, prefix+key+hash) }
	summary := "\n\n<b>处罚：</b>" + spamSummary(cfg)
	if penalty {
		action := func(key string) tg.InlineButton {
			return button(mark(cfg.Action == key, spamActionLabel(key)), "act-"+key)
		}
		kb := keyboard(row(action("warn"), action("mute"), action("kick")), row(action("ban"), action("delete")))
		if cfg.Action == "warn" {
			counts := row()
			for i := 1; i <= 5; i++ {
				n := strconv.Itoa(i)
				counts = append(counts, button(mark(i == cfg.Warnings, n+"次"), "warn-"+n))
			}
			after := func(key string) tg.InlineButton {
				return button(mark(cfg.Escalation == key, spamActionLabel(key)), "after-"+key)
			}
			kb.InlineKeyboard = append(kb.InlineKeyboard, row(btn("警告次数", "label:"+id)), counts,
				row(btn("警告达到 "+strconv.Itoa(cfg.Warnings)+" 次后", "label:"+id)), row(after("mute"), after("kick"), after("ban")))
		}
		kb.InlineKeyboard = append(kb.InlineKeyboard, row(button("⏱️ 禁言时长 · "+strconv.Itoa(cfg.Minutes)+" 分钟", "minutes")), row(btn("🔙 返回", "nav:"+id+":spam")))
		return head + summary, kb
	}
	body := head + "\n\n勾选要拦截的消息类型。" + summary + "\n<b>违规提醒：</b>" + reminderText(cfg.DeleteSec)
	if cfg.Filters["sender"] && cfg.Filters["command"] {
		body += "\n频道身份发言和命令消息仅删除。"
	} else if cfg.Filters["sender"] {
		body += "\n频道身份发言仅删除。"
	} else if cfg.Filters["command"] {
		body += "\n命令消息仅删除。"
	}
	var filters []tg.InlineButton
	for _, item := range spamOptions {
		label := "▫️ " + item.label
		if cfg.Filters[item.key] {
			label = mark(true, item.label)
		}
		filters = append(filters, button(label, "filter-"+item.key))
	}
	kb := two(filters...)
	kb.InlineKeyboard = append(kb.InlineKeyboard,
		row(button("消息上限 · "+strconv.Itoa(cfg.MessageLimit)+" 字", "length"), button("昵称上限 · "+strconv.Itoa(cfg.NameLimit)+" 字", "name")),
		row(button("⚖️ 处罚", "penalty"), button("☀️ 白名单 · "+strconv.Itoa(len(cfg.Allow)), "allow")),
		row(button("♻️ 设置提醒时长", "delete")), row(btn("🔙 返回", "home:"+id)))
	return body, kb
}

func (s *Service) cbSpam(ctx context.Context, q *tg.CallbackQuery, privateID int64, mid int, rest string) error {
	chatID, key, hash, err := toolCallback(s, q, privateID, mid, rest)
	if err != nil {
		return err
	}
	acc, err := s.Access(ctx, q.From.ID, chatID, "settings")
	if err != nil {
		return err
	}
	if !acc.Chat.IsGroup() {
		return bad("反垃圾仅适用于群组")
	}
	prev := s.store.Settings(chatID).AntiSpam
	if settingsFingerprint(prev) != hash {
		return settingsConflict()
	}
	next := prev
	field, value, _ := strings.Cut(key, "-")
	screen := "spam-penalty"
	switch field {
	case "penalty":
		return s.showScreen(ctx, q.From.ID, privateID, mid, chatID, screen)
	case "filter":
		next.Filters = maps.Clone(prev.Filters)
		if next.Filters == nil {
			next.Filters = make(map[string]bool)
		}
		next.Filters[value] = !next.Filters[value]
		screen = "spam"
	case "act":
		next.Action = value
	case "warn":
		next.Warnings, _ = strconv.Atoi(value)
	case "after":
		next.Escalation = value
	case "minutes", "allow", "length", "name", "delete":
		raw, _ := json.Marshal(prev)
		return s.promptToolInput(ctx, q.From.ID, privateID, chatID, "spam-"+field, string(raw))
	default:
		return bad("反垃圾按钮无效")
	}
	if _, err := s.PatchSettings(ctx, q.From.ID, chatID, SettingsPatch{AntiSpam: &next, ExpectedAntiSpam: &prev}); err != nil {
		return err
	}
	return s.showScreen(ctx, q.From.ID, privateID, mid, chatID, screen)
}

func spamInput(p model.Panel, input string) (string, SettingsPatch, error) {
	var prev model.AntiSpam
	if json.Unmarshal([]byte(p.ToolExpected), &prev) != nil {
		return "", SettingsPatch{}, bad("设置已过期")
	}
	next := prev
	screen := "spam"
	var err error
	switch p.ToolKind {
	case "spam-allow":
		next.Allow = []int64{}
		if input != "清空" {
			for _, raw := range strings.Fields(strings.NewReplacer(",", " ", "，", " ").Replace(input)) {
				id, parseErr := strconv.ParseInt(raw, 10, 64)
				if parseErr != nil {
					return "", SettingsPatch{}, bad("白名单请输入数字 ID")
				}
				next.Allow = append(next.Allow, id)
			}
			if len(next.Allow) == 0 {
				return "", SettingsPatch{}, bad("请输入白名单 ID 或清空")
			}
		}
	case "spam-length":
		next.MessageLimit, err = strconv.Atoi(input)
	case "spam-name":
		next.NameLimit, err = strconv.Atoi(input)
	case "spam-minutes":
		next.Minutes, err = strconv.Atoi(input)
		screen = "spam-penalty"
	case "spam-delete":
		next.DeleteSec, err = strconv.Atoi(input)
	default:
		return "", SettingsPatch{}, bad("输入类型无效")
	}
	if err != nil {
		return "", SettingsPatch{}, bad("请发送有效整数")
	}
	return screen, SettingsPatch{AntiSpam: &next, ExpectedAntiSpam: &prev}, nil
}
