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
	var buttons []tg.InlineButton
	add := func(label, key string) { buttons = append(buttons, btn(label, prefix+key+hash)) }
	if penalty {
		for _, a := range []string{"warn", "delete", "mute", "kick", "ban"} {
			add(markIcon(a == cfg.Action, "▫️", spamActionLabel(a)), "act-"+a)
		}
		if cfg.Action == "warn" {
			for i := 1; i <= 5; i++ {
				n := strconv.Itoa(i)
				add(markIcon(i == cfg.Warnings, "▫️", "警告 "+n+" 次"), "warn-"+n)
			}
			for _, a := range []string{"mute", "kick", "ban"} {
				add(markIcon(a == cfg.Escalation, "▫️", "随后"+spamActionLabel(a)), "after-"+a)
			}
		}
		add("⏱️ 设置禁言时长", "minutes")
		buttons = append(buttons, btn("↩️ 返回", "nav:"+id+":spam"))
	} else {
		for _, item := range spamOptions {
			add(markIcon(cfg.Filters[item.key], "▫️", item.label), "filter-"+item.key)
		}
		add("💬 消息字数", "length")
		add("👤 昵称字数", "name")
		add("⚖️ 惩罚", "penalty")
		add("☀️ 白名单", "allow")
		add("♻️ 删除提醒", "delete")
		buttons = append(buttons, btn("↩️ 返回", "home:"+id))
	}
	return head + "\n\n📨 反垃圾\n" + spamSummary(cfg) + "\n频道马甲和清除命令仅删除消息。", two(buttons...)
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
