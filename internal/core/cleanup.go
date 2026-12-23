package core

import (
	"context"
	"qunguan/internal/model"
	"qunguan/internal/tg"
	"strconv"
	"strings"
	"time"
)

type cleanupChange struct {
	key      string
	from, to int
}

var systemKeys = []string{"join", "leave", "boost", "pin", "photo", "title"}
var cleanupNames = map[string]string{
	"speech": "违规提醒", "rate": "限速提醒", "spam": "警告提醒", "rules": "处罚提醒", "welcome": "欢迎消息", "wrong": "答错提示", "result": "验证结果", "admin": "管理回执", "approval": "审批结果", "night": "夜间通知", "revival": "复活结果",
	"join": "进群", "leave": "退群", "boost": "助推", "pin": "置顶", "photo": "修改头像", "title": "修改群名",
}

// 预设时长、自定义秒数和返回按钮均回到这条提醒所属的功能。
var reminderScreens = map[string]string{
	"speech": "speech", "rate": "rate-limit", "spam": "spam", "rules": "rules",
	"welcome": "welcome", "wrong": "quiz", "result": "quiz", "revival": "revival",
	"admin": "control", "approval": "joinreq", "night": "night",
}

func reminderField(st *model.Settings, key string) *int {
	c := &st.Cleanup
	switch key {
	case "rate":
		return &st.RateLimit.ReminderDeleteSec
	case "speech":
		return &st.SpeechChecks.ReminderDeleteSec
	case "spam":
		return &st.AntiSpam.DeleteSec
	case "rules":
		return &c.Rules
	case "welcome":
		return &c.Welcome
	case "wrong":
		return &c.Wrong
	case "result":
		return &c.Result
	case "admin":
		return &c.Admin
	case "approval":
		return &c.Approval
	case "night":
		return &c.Night
	case "revival":
		return &c.Revival
	}
	return nil
}

func systemField(c *model.Cleanup, key string) *bool {
	switch key {
	case "join":
		return &c.Join
	case "leave":
		return &c.Leave
	case "boost":
		return &c.Boost
	case "pin":
		return &c.Pin
	case "photo":
		return &c.Photo
	case "title":
		return &c.Title
	}
	return nil
}

func (c cleanupChange) apply(st *model.Settings) error {
	if flag := systemField(&st.Cleanup, c.key); flag != nil {
		if c.to != 0 && c.to != 1 {
			return bad("无效开关")
		}
		*flag = c.to == 1
		return nil
	}
	v := reminderField(st, c.key)
	if v == nil || c.to < 0 || c.to > 86400 {
		return bad("请输入 0 至 86400 秒")
	}
	if *v != c.from {
		return bad("时长已变更，请重新打开设置")
	}
	*v = c.to
	return nil
}

func optionRow(id, label, key string, enabled bool) []tg.InlineButton {
	prefix := "clean:" + id + ":" + key + ":"
	return switchRow(id, label, enabled, prefix+"1", prefix+"0")
}

func cleanupButton(id, key string, st model.Settings) tg.InlineButton {
	duration := "保留"
	if key == "result" && st.VerifyResultDisabled {
		duration = "关闭"
	} else if seconds := *reminderField(&st, key); seconds > 0 {
		duration = durationText(seconds)
	}
	return btn("♻️ "+cleanupNames[key]+" · "+duration, "clean:"+id+":"+key+":edit")
}

func renderSystemCleanup(head, id string, st model.Settings) (string, *tg.InlineKeyboard) {
	var buttons []tg.InlineButton
	for _, key := range systemKeys {
		on := *systemField(&st.Cleanup, key)
		buttons = append(buttons, btn(checkboxLabel(on, cleanupNames[key]), "clean:"+id+":"+key+":"+boolBit(!on)))
	}
	buttons = append(buttons, btn("🔙 返回反垃圾", "nav:"+id+":spam"))
	return head + "\n\n自动删除勾选的群系统消息。", two(buttons...)
}

func (s *Service) cbCleanup(ctx context.Context, q *tg.CallbackQuery, privateID int64, mid int, rest string) error {
	chatID, parts, err := splitChatRest(rest)
	if err != nil {
		return err
	}
	if err = s.policyTarget(q, privateID, mid, chatID); err != nil {
		return err
	}
	key, val, ok := strings.Cut(parts, ":")
	if !ok {
		return bad("无效设置")
	}
	st := s.store.Settings(chatID)
	if val == "edit" {
		n := reminderField(&st, key)
		if n == nil {
			return bad("提醒类型无效")
		}
		if _, err = s.manageView(ctx, q.From.ID, chatID); err != nil {
			return err
		}
		prefix := "clean:" + itoa(chatID) + ":" + key + ":"
		choice := func(seconds int) tg.InlineButton {
			label := "保留"
			if seconds > 0 {
				label = durationText(seconds)
			}
			return btn(mark(*n == seconds, label), prefix+strconv.Itoa(seconds))
		}
		back := btn("🔙 返回", "nav:"+itoa(chatID)+":"+reminderScreens[key])
		kb := keyboard(
			row(choice(0), choice(10), choice(30)),
			row(choice(60), choice(300), choice(600)),
			row(btn("自定义秒数", prefix+"custom"), back),
		)
		setting := reminderText(*n)
		if key == "result" {
			toggle := optionRow(itoa(chatID), "群内通知", "result-toggle", !st.VerifyResultDisabled)
			if st.VerifyResultDisabled {
				setting = "关闭"
				kb = keyboard(toggle, row(back))
			} else {
				kb.InlineKeyboard = append([][]tg.InlineButton{toggle}, kb.InlineKeyboard...)
			}
			setting += "\n关闭后，进群欢迎仍按本群设置发送。"
		}
		s.present(ctx, q.From.ID, privateID, mid, "<b>♻️ "+cleanupNames[key]+"</b>\n\n当前设置 · "+setting, kb, chatID)
		return nil
	}
	if n := reminderField(&st, key); n != nil {
		if val == "custom" {
			if _, err = s.manageView(ctx, q.From.ID, chatID); err != nil {
				return err
			}
			return s.promptToolInput(ctx, q.From.ID, privateID, chatID, "cleanup-"+key, strconv.Itoa(*n))
		}
		secs, err := strconv.Atoi(val)
		if err != nil {
			return bad("无效时长")
		}
		patch := SettingsPatch{CleanupChange: &cleanupChange{key: key, from: *n, to: secs}}
		if _, err = s.PatchSettings(ctx, q.From.ID, chatID, patch); err != nil {
			return err
		}
		return s.showScreen(ctx, q.From.ID, privateID, mid, chatID, reminderScreens[key])
	}
	if val != "1" && val != "0" {
		return bad("请重新打开设置")
	}
	on := val == "1"
	var screen string
	var patch SettingsPatch
	switch key {
	case "result-toggle":
		disabled := !on
		patch.VerifyResultDisabled = &disabled
		patch.ExpectedUpdatedAt = &st.UpdatedAt
		screen = "quiz"
	case "approval-toggle":
		patch.AdminApproval = &on
		screen = "quiz"
	case "revive":
		patch.RevivalEnabled = &on
		screen = "revival"
	default:
		if systemField(&st.Cleanup, key) == nil {
			return bad("消息类型无效")
		}
		screen = "system-cleanup"
		value, _ := strconv.Atoi(val)
		patch.CleanupChange = &cleanupChange{key: key, to: value}
	}
	if _, err = s.PatchSettings(ctx, q.From.ID, chatID, patch); err != nil {
		return err
	}
	return s.showScreen(ctx, q.From.ID, privateID, mid, chatID, screen)
}

func (s *Service) notice(ctx context.Context, id int64, key, text string) {
	st := s.store.Settings(id)
	if key == "result" && st.VerifyResultDisabled {
		return
	}
	s.sendModerationNotice(ctx, id, text, *reminderField(&st, key))
}

func (s *Service) ruleNotice(ctx context.Context, id, user int64, action string) {
	// 封禁会另发带原因和白名单指令的通知，避免一条处罚出现两条群消息。
	if action == "ban" {
		return
	}
	label := map[string]string{"delete": "已删除违规消息", "ban": "已封禁", "mute": "已禁言", "kick": "已移出"}[action]
	if label == "" || user <= 0 {
		return
	}
	u, ok := s.store.User(user)
	if ok {
		label = mention(tg.User{ID: user, FirstName: u.FirstName, LastName: u.LastName}) + " " + label
	}
	s.notice(ctx, id, "rules", label)
}

func (s *Service) scheduleCleanup(id int64, mid, seconds int) {
	if mid <= 0 {
		return
	}
	task := model.MessageDeletion{ChatID: id, MessageID: mid, DueAt: time.Now().Add(time.Duration(seconds) * time.Second)}
	if err := s.store.PutMessageDeletion(task); err != nil {
		s.modlog(id, 0, "notice", "schedule_failed", "无法保存消息清理任务")
	}
}

func (s *Service) clearVerificationPrompt(v model.Verification) {
	if !v.PrivateOnly || v.PrivateMessageID == 0 {
		s.scheduleCleanup(v.ChatID, v.MessageID, 0)
	}
	if v.PrivateMessageID > 0 {
		s.scheduleCleanup(v.UserID, v.PrivateMessageID, 0)
	}
}

func (s *Service) cleanSystem(m *tg.Message, c model.Cleanup) bool {
	var remove bool
	switch {
	case len(m.NewChatMembers) > 0:
		remove = c.Join
	case m.LeftChatMember != nil:
		remove = c.Leave
	case m.BoostAdded != nil:
		remove = c.Boost
	case m.PinnedMessage != nil:
		remove = c.Pin
	case len(m.NewChatPhoto) > 0 || m.DeleteChatPhoto:
		remove = c.Photo
	case m.NewChatTitle != "":
		remove = c.Title
	default:
		return false
	}
	if remove {
		s.scheduleCleanup(m.Chat.ID, m.MessageID, 0)
	}
	return true
}
