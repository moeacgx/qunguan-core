package core

import (
	"context"
	"encoding/json"
	"strings"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

type rateLimitToolBaseline struct {
	RateLimit model.RateLimit `json:"rate_limit"`
	UpdatedAt time.Time       `json:"updated_at"`
}

func rateLimitToken(value model.RateLimit) string {
	return settingsFingerprint(value)[:16]
}

func rateLimitActionLabel(action string, minutes int) string {
	switch action {
	case "delete":
		return "仅删除"
	case "mute":
		return "删除＋禁言 " + itoa(int64(minutes)) + " 分钟"
	case "ban":
		return "删除＋封禁"
	case "kick":
		return "删除＋踢出，可重进"
	default:
		return "处置无效"
	}
}

func rateLimitSummary(value model.RateLimit) string {
	state := "关闭"
	if value.Enabled {
		state = "开启"
	}
	return state + " · 每人 " + rateWindowText(value.WindowSeconds) + " " + itoa(int64(value.MaxMessages)) + " 条 · " + rateLimitActionLabel(value.Action, value.MuteMinutes)
}

func renderRateLimit(head, id string, value model.RateLimit, bot tg.ChatMember) (string, *tg.InlineKeyboard) {
	hash := rateLimitToken(value)
	prefix := "rl:" + id + ":"
	expected := ":" + hash
	text := menuBody(head, "超限只处理当前消息，不再执行反垃圾、资料或 JEV 检查。按群和普通成员分别统计滚动时段。", value.Enabled)
	text += "\n<b>当前设置：</b>" + esc(rateLimitSummary(value))
	text += "\n<b>限速提醒：</b>" + onOff(value.Notify) + " · " + reminderText(value.ReminderDeleteSec)
	if value.Enabled && !bot.Flags().CanDeleteMessages {
		text += "\n⚠️ 机器人缺少删除消息权限，不能启用限速。"
	}
	if value.Enabled && value.Action != "delete" && !bot.Flags().CanRestrictMembers {
		text += "\n⚠️ 机器人缺少限制成员权限，当前附加处罚不能执行。"
	}
	if value.Enabled {
		text += "\n发言检查总开关关闭时，限速暂停。"
	}
	field := func(label, key, current string) tg.InlineButton {
		return btn(label+" · "+current, prefix+key+":input"+expected)
	}
	choice := func(label, action string) tg.InlineButton {
		return btn(mark(value.Action == action, label), prefix+"action:"+action+expected)
	}
	rows := [][]tg.InlineButton{
		switchRow(id, "状态", value.Enabled, prefix+"enabled:1"+expected, prefix+"enabled:0"+expected),
		row(field("每人时段", "window", rateWindowText(value.WindowSeconds)), field("最多消息", "count", itoa(int64(value.MaxMessages)))),
		row(choice("仅删除", "delete"), choice("删除＋禁言", "mute")),
		row(choice("删除＋封禁", "ban"), choice("删除＋踢出，可重进", "kick")),
	}
	if value.Action == "mute" {
		rows = append(rows, row(field("禁言时长", "mute", itoa(int64(value.MuteMinutes))+" 分钟")))
	}
	rows = append(rows,
		switchRow(id, "超限提醒", value.Notify, prefix+"notify:1"+expected, prefix+"notify:0"+expected),
		row(field("提醒删除时间", "reminder", reminderText(value.ReminderDeleteSec))),
		row(btn("🔙 返回发言检查", "nav:"+id+":speech")),
	)
	return text, keyboard(rows...)
}

func (s *Service) cbRateLimit(ctx context.Context, q *tg.CallbackQuery, privateID int64, mid int, rest string) error {
	parts := strings.Split(rest, ":")
	if len(parts) != 4 {
		return bad("限速设置按钮无效")
	}
	chatID, err := parseChatID(parts[0])
	if err != nil {
		return bad("聊天无效")
	}
	if err := s.policyTarget(q, privateID, mid, chatID); err != nil {
		return err
	}
	settings := s.store.Settings(chatID)
	previous := settings.RateLimit
	if parts[3] != rateLimitToken(previous) {
		return settingsConflict()
	}
	next := previous
	var inputKind string
	switch parts[1] {
	case "enabled", "notify":
		if parts[2] != "0" && parts[2] != "1" {
			return bad("按钮无效")
		}
		on := parts[2] == "1"
		if parts[1] == "enabled" {
			if on {
				current := s.store.Settings(chatID).RateLimit
				current.Enabled = true
				if err := validateRateLimit(current); err != nil {
					return err
				}
				next = current
			} else {
				next.Enabled = false
			}
		} else {
			next.Notify = on
		}
	case "action":
		if parts[2] != "delete" && parts[2] != "mute" && parts[2] != "ban" && parts[2] != "kick" {
			return bad("限速处置方式无效")
		}
		next.Action = parts[2]
	case "window", "count", "mute", "reminder":
		if parts[2] != "input" {
			return bad("按钮无效")
		}
		raw, _ := json.Marshal(rateLimitToolBaseline{RateLimit: previous, UpdatedAt: settings.UpdatedAt})
		inputKind = "rate-limit-" + parts[1]
		return s.promptToolInput(ctx, q.From.ID, privateID, chatID, inputKind, string(raw))
	default:
		return bad("按钮已失效")
	}
	if _, err := s.PatchSettings(ctx, q.From.ID, chatID, SettingsPatch{RateLimit: &next, ExpectedRateLimit: &previous}); err != nil {
		return err
	}
	return s.showScreen(ctx, q.From.ID, privateID, mid, chatID, "rate-limit")
}
