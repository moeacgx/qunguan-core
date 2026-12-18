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

var reminderKeys = []string{"speech", "rate", "spam", "rules", "welcome", "wrong", "result", "admin", "approval", "night", "revival"}
var systemKeys = []string{"join", "leave", "boost", "pin", "photo", "title"}
var cleanupNames = map[string]string{
	"speech": "发言检查", "rate": "发言限速", "spam": "反垃圾", "rules": "违禁词与 AI 处罚", "welcome": "进群欢迎", "wrong": "答错提示", "result": "验证结果", "admin": "管理回执", "approval": "审批结果", "night": "夜间通知", "revival": "复活结果",
	"join": "进群", "leave": "退群", "boost": "助推", "pin": "置顶", "photo": "修改头像", "title": "修改群名",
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
	if seconds := *reminderField(&st, key); seconds > 0 {
		duration = durationText(seconds)
	}
	return btn("♻️ "+cleanupNames[key]+" · "+duration, "clean:"+id+":"+key+":edit")
}

func renderCleanup(head, id, screen string, st model.Settings, back tg.InlineButton) (string, *tg.InlineKeyboard) {
	kb := keyboard(row(btn(mark(screen == "cleanup", "机器人提醒"), "nav:"+id+":cleanup"), btn(mark(screen == "system-cleanup", "群系统消息"), "nav:"+id+":system-cleanup")))
	if screen == "system-cleanup" {
		head += "\n\n自动删除已开启的群系统消息。"
		for _, key := range systemKeys {
			kb.InlineKeyboard = append(kb.InlineKeyboard, optionRow(id, cleanupNames[key], key, *systemField(&st.Cleanup, key)))
		}
	} else {
		head += "\n\n点选提醒设置删除时间。0 秒表示保留。验证题在验证结束后清理。"
		for _, key := range reminderKeys {
			kb.InlineKeyboard = append(kb.InlineKeyboard, row(cleanupButton(id, key, st)))
		}
	}
	kb.InlineKeyboard = append(kb.InlineKeyboard, row(back))
	return head, kb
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
		kb := keyboard(row(btn("保留", prefix+"0"), btn("10 秒", prefix+"10"), btn("30 秒", prefix+"30")), row(btn("1 分钟", prefix+"60"), btn("5 分钟", prefix+"300"), btn("10 分钟", prefix+"600")), row(btn("自定义秒数", prefix+"custom")), row(btn("🔙 返回", "nav:"+itoa(chatID)+":cleanup")))
		s.present(ctx, q.From.ID, privateID, mid, "<b>♻️ "+cleanupNames[key]+"</b>\n\n当前 · "+reminderText(*n), kb, chatID)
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
		return s.showScreen(ctx, q.From.ID, privateID, mid, chatID, "cleanup")
	}
	if val != "1" && val != "0" {
		return bad("请重新打开设置")
	}
	on := val == "1"
	screen := "verify"
	var patch SettingsPatch
	switch key {
	case "approval-toggle":
		patch.AdminApproval = &on
	case "revive":
		patch.RevivalEnabled = &on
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
	s.sendModerationNotice(ctx, id, text, *reminderField(&st, key))
}

func (s *Service) ruleNotice(ctx context.Context, id, user int64, action string) {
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
	s.scheduleCleanup(v.ChatID, v.MessageID, 0)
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
