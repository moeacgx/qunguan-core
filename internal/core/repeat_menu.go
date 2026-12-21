package core

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

var repeatActions = []struct{ key, label string }{
	{"delete", "仅删除"}, {"warn", "删除＋警告"}, {"mute", "删除＋临时禁言"},
	{"permanent", "删除＋永久禁言"}, {"kick", "删除＋踢出"}, {"ban", "删除＋封禁"},
}

func repeatSummary(rule model.RepeatRule) string {
	if !rule.Enabled {
		return "关闭"
	}
	label := rateLimitActionLabel(rule.Action, rule.MuteMinutes)
	if rule.Action == "warn" {
		label = "删除＋警告"
	}
	if rule.Action == "permanent" {
		label = "删除＋永久禁言"
	}
	return rateWindowText(int64(rule.IntervalMinutes)*60) + " · " + label
}

func renderRepeat(head, id, screen string, cfg model.AntiRepeat) (string, *tg.InlineKeyboard) {
	hash := settingsFingerprint(cfg)
	button := func(text, key string) tg.InlineButton { return btn(text, "rp:"+id+":"+key+":"+hash) }
	if screen == "repeat" {
		body := menuBody(head, "只处理本群重复发布的内容，其他消息可正常发送。", cfg.Enabled)
		body += "\n\n👤 同账号　" + repeatSummary(cfg.Self) + "\n👥 跨账号　" + repeatSummary(cfg.Cross)
		body += "\n\n智能匹配忽略空白、大小写和装饰，保留价格和联系方式。相似匹配从 20 个有效字起检测少量改字。"
		body += "\n管理员和反垃圾白名单豁免。提醒 30 秒后删除，选择警告时仍会发送警告。"
		kb := keyboard(
			row(button(checkboxLabel(cfg.Enabled, "阻止复读机"), "enabled")),
			row(btn("👤 同账号重发", "nav:"+id+":repeat-self"), btn("👥 跨账号重发", "nav:"+id+":repeat-cross")),
			row(button(mark(cfg.Mode == "exact", "精确"), "mode-exact"), button(mark(cfg.Mode == "smart", "智能"), "mode-smart"), button(mark(cfg.Mode == "similar", "相似"), "mode-similar")),
			row(button("最短有效字数 · "+strconv.Itoa(cfg.MinLength), "min")),
		)
		if cfg.Mode == "similar" {
			kb.InlineKeyboard = append(kb.InlineKeyboard, row(button("相似度 · "+strconv.Itoa(cfg.Similarity)+"%", "threshold")))
		}
		kb.InlineKeyboard = append(kb.InlineKeyboard,
			row(button(checkboxLabel(cfg.Media, "纯媒体检测"), "media"), button(checkboxLabel(cfg.Notify, "群内提醒"), "notify")),
			row(btn("🔙 返回反垃圾", "nav:"+id+":spam")))
		return body, kb
	}
	rule := cfg.Self
	if screen == "repeat-cross" {
		rule = cfg.Cross
	}
	prefix := strings.TrimPrefix(screen, "repeat-") + "-"
	body := head + "\n\n" + repeatSummary(rule) + "\n从最近一次放行计时，违规重发不会重新计时。"
	if !cfg.Enabled {
		body += "\n阻止复读机总开关已关闭。"
	}
	kb := keyboard(row(button(checkboxLabel(rule.Enabled, "启用检测"), prefix+"enabled")))
	for _, times := range [][]int{{30, 60, 180}, {360, 720, 1440}} {
		var buttons []tg.InlineButton
		for _, minutes := range times {
			label := rateWindowText(int64(minutes) * 60)
			buttons = append(buttons, button(mark(rule.IntervalMinutes == minutes, label), prefix+"time-"+strconv.Itoa(minutes)))
		}
		kb.InlineKeyboard = append(kb.InlineKeyboard, buttons)
	}
	kb.InlineKeyboard = append(kb.InlineKeyboard, row(button("自定义重发间隔 · "+strconv.Itoa(rule.IntervalMinutes)+" 分钟", prefix+"window")))
	var actions []tg.InlineButton
	for _, option := range repeatActions {
		actions = append(actions, button(mark(rule.Action == option.key, option.label), prefix+"act-"+option.key))
	}
	kb.InlineKeyboard = append(kb.InlineKeyboard, two(actions...).InlineKeyboard...)
	if rule.Action == "mute" {
		kb.InlineKeyboard = append(kb.InlineKeyboard, row(button("禁言时长 · "+strconv.Itoa(rule.MuteMinutes)+" 分钟", prefix+"mute")))
	}
	kb.InlineKeyboard = append(kb.InlineKeyboard, row(btn("🔙 返回阻止复读机", "nav:"+id+":repeat")))
	return body, kb
}

func (s *Service) cbRepeat(ctx context.Context, q *tg.CallbackQuery, privateID int64, mid int, rest string) error {
	chatID, key, hash, err := toolCallback(s, q, privateID, mid, rest)
	if err != nil {
		return err
	}
	acc, err := s.Access(ctx, q.From.ID, chatID, "settings")
	if err != nil {
		return err
	}
	if !acc.Chat.IsGroup() {
		return bad("阻止复读机仅适用于群组")
	}
	prev := s.store.Settings(chatID).AntiRepeat
	if hash != settingsFingerprint(prev) {
		return settingsConflict()
	}
	next := prev
	screen := "repeat"
	if validRuleChoice(key, "min", "threshold", "self-window", "cross-window", "self-mute", "cross-mute") {
		raw, _ := json.Marshal(prev)
		return s.promptToolInput(ctx, q.From.ID, privateID, chatID, "repeat-"+key, string(raw))
	}
	field, value, _ := strings.Cut(key, "-")
	switch field {
	case "enabled":
		next.Enabled = !next.Enabled
	case "notify":
		next.Notify = !next.Notify
	case "media":
		next.Media = !next.Media
	case "mode":
		next.Mode = value
	case "self", "cross":
		screen = "repeat-" + field
		rule := &next.Self
		if field == "cross" {
			rule = &next.Cross
		}
		command, arg, _ := strings.Cut(value, "-")
		switch command {
		case "enabled":
			rule.Enabled = !rule.Enabled
		case "time":
			rule.IntervalMinutes, _ = strconv.Atoi(arg)
		case "act":
			rule.Action = arg
		default:
			return bad("复读设置按钮无效")
		}
	default:
		return bad("复读设置按钮无效")
	}
	patch := SettingsPatch{AntiRepeat: &next, ExpectedAntiRepeat: &prev}
	if _, err = s.PatchSettings(ctx, q.From.ID, chatID, patch); err != nil {
		return err
	}
	return s.showScreen(ctx, q.From.ID, privateID, mid, chatID, screen)
}

func repeatInput(p model.Panel, input string) (string, SettingsPatch, error) {
	var prev model.AntiRepeat
	if json.Unmarshal([]byte(p.ToolExpected), &prev) != nil {
		return "", SettingsPatch{}, bad("复读设置已过期")
	}
	n, err := strconv.Atoi(input)
	if err != nil {
		return "", SettingsPatch{}, bad("请发送整数")
	}
	next := prev
	screen := "repeat"
	switch p.ToolKind {
	case "repeat-min":
		next.MinLength = n
	case "repeat-threshold":
		next.Similarity = n
	case "repeat-self-window":
		screen = "repeat-self"
		next.Self.IntervalMinutes = n
	case "repeat-cross-window":
		screen = "repeat-cross"
		next.Cross.IntervalMinutes = n
	case "repeat-self-mute":
		screen = "repeat-self"
		next.Self.MuteMinutes = n
	case "repeat-cross-mute":
		screen = "repeat-cross"
		next.Cross.MuteMinutes = n
	default:
		return "", SettingsPatch{}, bad("复读设置输入无效")
	}
	return screen, SettingsPatch{AntiRepeat: &next, ExpectedAntiRepeat: &prev}, nil
}
