package core

import (
	"context"
	"net/http"
	"strings"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

var controlModes = []struct{ Value, Label string }{
	{"all", "所有管理员"},
	{"promote", "拥有添加管理员权限"},
	{"creator", "仅创建者"},
	{"restrict", "拥有封禁权限"},
}

func controlMode(mode string) string {
	if mode == "" {
		return "all"
	}
	return mode
}

func controlAllowed(member tg.ChatMember, mode string) bool {
	if member.Status == "creator" {
		return true
	}
	if !member.IsManager() {
		return false
	}
	switch controlMode(mode) {
	case "all":
		return member.Flags().CanSettings()
	case "promote":
		return member.CanPromoteMembers
	case "restrict":
		return member.CanRestrictMembers
	default:
		return false
	}
}

func settingsConflict() error {
	return &OpError{Status: http.StatusConflict, Code: "settings_conflict", Msg: "设置已在别处修改，请重新读取后保存"}
}

func (s *Service) renderControl(head, id string, st model.Settings) (string, *tg.InlineKeyboard) {
	var buttons []tg.InlineButton
	for _, mode := range controlModes {
		buttons = append(buttons, btn(markIcon(controlMode(st.ControlAccess) == mode.Value, "⚙️", mode.Label),
			"ca:"+id+":"+mode.Value+":"+controlMode(st.ControlAccess)))
	}
	buttons = append(buttons, btn("↩️ 返回", "home:"+id))
	return head + "\n\n⚙️ 控制权限\n决定哪些管理员可以配置机器人。\n只有群创建者可以修改本项。", two(buttons...)
}

func (s *Service) cbControl(ctx context.Context, q *tg.CallbackQuery, privateID int64, mid int, rest string) error {
	chatID, value, expected, err := toolCallback(s, q, privateID, mid, rest)
	if err != nil {
		return err
	}
	if _, err := s.PatchSettings(ctx, q.From.ID, chatID, SettingsPatch{ControlAccess: &value, ExpectedControlAccess: &expected}); err != nil {
		return err
	}
	return s.showScreen(ctx, q.From.ID, privateID, mid, chatID, "control")
}

func toolCallback(s *Service, q *tg.CallbackQuery, privateID int64, mid int, rest string) (int64, string, string, error) {
	parts := strings.Split(rest, ":")
	if len(parts) != 3 {
		return 0, "", "", bad("按钮无效")
	}
	chatID, err := parseChatID(parts[0])
	if err != nil {
		return 0, "", "", bad("聊天无效")
	}
	if err := s.policyTarget(q, privateID, mid, chatID); err != nil {
		return 0, "", "", err
	}
	return chatID, parts[1], parts[2], nil
}
