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

func renderSpam(head, id string, st model.Settings, penalty, available bool) (string, *tg.InlineKeyboard) {
	cfg := st.AntiSpam
	prefix := "sp:" + id + ":"
	hash := ":" + settingsFingerprint(cfg)
	button := func(label, key string) tg.InlineButton { return btn(label, prefix+key+hash) }
	body := head + "\n\n<b>惩罚：</b>" + spamSummary(cfg)
	if penalty {
		return spamPenaltyMenu(body, id, cfg, button)
	}
	ad := available && st.AdEnabled
	ai := available && cfg.Filters["ai"]
	adHash := spamAdFingerprint(st)
	adMode := func(label, value string, selected bool) tg.InlineButton {
		return btn(mark(selected, label), prefix+"ads-"+value+":"+adHash)
	}
	kb := keyboard()
	kb.InlineKeyboard = append(kb.InlineKeyboard, row(btn(mark(st.AntiRepeat.Enabled, panelScreens["repeat"]), "nav:"+id+":repeat")))
	if available {
		kb.InlineKeyboard = append(kb.InlineKeyboard,
			row(rowLabel(id, "AI 广告"), adMode("关闭", "off", !ad && !ai), adMode("跟随反垃圾", "spam", ai), adMode("单独处罚", "custom", ad && !ai)))
	}
	if ad {
		body += "\n<b>广告处罚：</b>" + shortPenalty(penaltyOf(st, model.PenaltyAd))
		if ai {
			body += "（白名单内单独判断，其他成员跟随反垃圾）"
		}
	}
	var filters []tg.InlineButton
	for _, option := range spamOptions {
		filters = append(filters, button(checkboxLabel(cfg.Filters[option.key], option.label), "filter-"+option.key))
	}
	filters = append(filters, btn("🧹 群系统消息", "nav:"+id+":system-cleanup"))
	kb.InlineKeyboard = append(kb.InlineKeyboard, two(filters...).InlineKeyboard...)
	actions := row(button("🚷 反垃圾处罚", "penalty"), button("☀️ 白名单", "allow"))
	reminders := row(cleanupButton(id, "spam", st))
	if ad {
		reminders = append(reminders, btn("⚖️ 广告处罚", "pa:"+id+":"+model.PenaltyAd+":v:v"))
	}
	kb.InlineKeyboard = append(kb.InlineKeyboard,
		actions, reminders,
		row(btn("🏠 返回首页", "home:"+id)),
	)
	return body, kb
}

func spamAdFingerprint(st model.Settings) string {
	return settingsFingerprint([]bool{st.AdEnabled, st.AntiSpam.Filters["ai"]})
}

func spamPenaltyMenu(body, id string, cfg model.AntiSpam, button func(string, string) tg.InlineButton) (string, *tg.InlineKeyboard) {
	action := func(key string) tg.InlineButton {
		return button(checkboxLabel(cfg.Action == key, spamActionLabel(key)), "act-"+key)
	}
	kb := keyboard(
		row(action("warn"), action("mute"), action("kick")),
		row(action("ban"), action("delete")),
	)
	if cfg.Action == "warn" {
		counts := row()
		for i := 1; i <= 5; i++ {
			n := strconv.Itoa(i)
			counts = append(counts, button(checkboxLabel(i == cfg.Warnings, n), "warn-"+n))
		}
		after := func(key string) tg.InlineButton {
			return button(checkboxLabel(cfg.Escalation == key, spamActionLabel(key)), "after-"+key)
		}
		kb.InlineKeyboard = append(kb.InlineKeyboard,
			row(btn("警告次数", "label:"+id)), counts,
			row(btn("警告 "+strconv.Itoa(cfg.Warnings)+" 次后 ⬇️", "label:"+id)),
			row(after("mute"), after("kick"), after("ban")),
		)
	}
	if cfg.Filters["sender"] || cfg.Filters["command"] {
		body += "\n频道马甲和命令消息命中对应规则时，仅删除消息。"
	}
	if cfg.Filters["emoji"] {
		body += "\n自定义贴纸规则也会拦截自定义表情。"
	}
	kb.InlineKeyboard = append(kb.InlineKeyboard,
		row(button("🔇 设置禁言时长 · "+strconv.Itoa(cfg.Minutes)+" 分钟", "minutes")),
		row(button("消息上限 · "+strconv.Itoa(cfg.MessageLimit)+" 字", "length"), button("昵称上限 · "+strconv.Itoa(cfg.NameLimit)+" 字", "name")),
		row(btn("🔙 返回", "nav:"+id+":spam")),
	)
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
	st := s.store.Settings(chatID)
	prev := st.AntiSpam
	field, value, _ := strings.Cut(key, "-")
	if field == "ads" {
		if !s.aiAvailable() || hash != spamAdFingerprint(st) || !validRuleChoice(value, "off", "spam", "custom") {
			return settingsConflict()
		}
		// 合并显示旧版两个开关。管理员明确选模式时才一次性更新，两套处罚配置独立保留。
		ad := value == "custom"
		next := prev
		next.Filters = maps.Clone(prev.Filters)
		if next.Filters == nil {
			next.Filters = make(map[string]bool)
		}
		next.Filters["ai"] = value == "spam"
		_, err = s.PatchSettings(ctx, q.From.ID, chatID, SettingsPatch{
			ExpectedUpdatedAt: &st.UpdatedAt, AdEnabled: &ad, AntiSpam: &next, ExpectedAntiSpam: &prev,
		})
		if err != nil {
			return err
		}
		return s.showScreen(ctx, q.From.ID, privateID, mid, chatID, "spam")
	}
	if settingsFingerprint(prev) != hash {
		return settingsConflict()
	}
	next := prev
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
		screen = "spam-penalty"
	case "spam-name":
		next.NameLimit, err = strconv.Atoi(input)
		screen = "spam-penalty"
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
