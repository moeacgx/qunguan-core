package core

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

func newMemberDuration(minutes int) string {
	if minutes == 0 {
		return "永久"
	}
	return fmt.Sprintf("%d 分钟", minutes)
}

func renderNewMemberRestriction(head, id string, value model.NewMemberRestriction) (string, *tg.InlineKeyboard) {
	prefix := "nmr:" + id + ":"
	suffix := ":" + settingsFingerprint(value)
	status := "关闭 ❌"
	if value.Enabled {
		status = "开启 ✅"
	}
	text := head + "\n\n设置新成员进群后禁言多久。"
	text += "\n\n<b>状态：</b>" + status
	text += "\n<b>禁言时长：</b>" + newMemberDuration(value.Minutes)
	return text, keyboard(
		row(rowLabel(id, "状态"),
			btn(checkboxLabel(value.Enabled, "开启"), prefix+"on"+suffix),
			btn(checkboxLabel(!value.Enabled, "关闭"), prefix+"off"+suffix),
		),
		row(btn("⚙️ 设置禁言时长", prefix+"edit"+suffix)),
		row(btn("🔙 返回成员管理", "nav:"+id+":members")),
	)
}

func (s *Service) cbNewMemberRestriction(ctx context.Context, q *tg.CallbackQuery, privateID int64, mid int, rest string) error {
	id, action, hash, err := toolCallback(s, q, privateID, mid, rest)
	if err != nil {
		return err
	}
	panel, ok := s.store.Panel(q.From.ID)
	if !ok {
		return bad("面板已过期")
	}
	if action == "cancel" || action == "forever" {
		if panel.ToolKind != "new-member-minutes" || panel.ToolChat != id || panel.ToolPromptID != mid || !time.Now().Before(panel.ToolExpiresAt) {
			return bad("输入已过期，请重新设置")
		}
		if action == "cancel" {
			s.clearToolInput(q.From.ID)
			return s.showScreen(ctx, q.From.ID, privateID, mid, id, "new-member")
		}
	}
	acc, err := s.Access(ctx, q.From.ID, id, "settings")
	if err != nil {
		return err
	}
	if acc.Chat.Type != "supergroup" || !acc.Member.Flags().CanRestrictMembers {
		return denied("请使用有权限制成员的超级群管理员账号")
	}
	current := *s.store.Settings(id).NewMemberRestriction
	if settingsFingerprint(current) != hash {
		return settingsConflict()
	}
	next := current
	switch action {
	case "edit":
		raw, _ := json.Marshal(current)
		return s.promptToolInput(ctx, q.From.ID, privateID, id, "new-member-minutes", string(raw))
	case "on", "off":
		next.Enabled = action == "on"
	case "forever":
		next.Minutes = 0
	default:
		return bad("新成员限制按钮无效")
	}
	if _, err := s.PatchSettings(ctx, q.From.ID, id, SettingsPatch{NewMemberRestriction: &next, ExpectedNewMemberRestriction: &current}); err != nil {
		return err
	}
	s.clearToolInput(q.From.ID)
	return s.showScreen(ctx, q.From.ID, privateID, mid, id, "new-member")
}

func newMemberRestrictionInput(panel model.Panel, input string) (string, SettingsPatch, error) {
	var current model.NewMemberRestriction
	if err := json.Unmarshal([]byte(panel.ToolExpected), &current); err != nil {
		return "", SettingsPatch{}, bad("设置已过期")
	}
	minutes, err := strconv.Atoi(strings.TrimSpace(input))
	if err != nil || minutes < 0 || minutes > model.MaxMuteMinutes {
		return "", SettingsPatch{}, bad("请输入 0 到 40000 的整数分钟数")
	}
	next := current
	next.Minutes = minutes
	return "new-member", SettingsPatch{
		NewMemberRestriction: &next, ExpectedNewMemberRestriction: &current,
	}, nil
}
