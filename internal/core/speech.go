package core

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

func validateSpeech(value model.SpeechChecks) (model.SpeechChecks, error) {
	if !validMessageMode(value.MessageMode) {
		return value, bad("消息检查方式无效")
	}
	if value.RequireChannel > 0 {
		return value, bad("订阅频道需填写负数频道 ID，0 表示关闭")
	}
	if value.ReminderDeleteSec < 0 || value.ReminderDeleteSec > 86400 {
		return value, bad("提醒删除时间需为 0 到 86400 秒，0 表示保留")
	}
	if len(value.NicknameWords) > 50 {
		return value, bad("昵称禁止词最多 50 项")
	}
	for _, word := range value.NicknameWords {
		if utf8.RuneCountInString(trim(word)) > 64 {
			return value, bad("单个昵称禁止词最多 64 字")
		}
	}
	value.NicknameWords = cleanList(value.NicknameWords, 50, 64)
	return value, nil
}

func sameSpeech(a, b model.SpeechChecks) bool {
	return a.SpeechContent == b.SpeechContent && a.RequireChannel == b.RequireChannel &&
		a.ReminderDeleteSec == b.ReminderDeleteSec && slices.Equal(a.NicknameWords, b.NicknameWords)
}

func speechFingerprint(value model.SpeechChecks) string {
	value.NicknameWords = cleanList(value.NicknameWords, 50, 64)
	return settingsFingerprint(value)
}

func (s *Service) extraSpeechMissing(ctx context.Context, m *tg.Message, checks model.SpeechChecks) []string {
	missing := []string{}
	for _, word := range checks.NicknameWords {
		if strings.Contains(strings.ToLower(m.From.Model().Display()), strings.ToLower(word)) {
			missing = append(missing, "符合昵称要求的姓名")
			break
		}
	}
	if checks.RequireChannel == 0 {
		return missing
	}
	lookupCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	bot, err := s.tg.GetChatMember(lookupCtx, checks.RequireChannel, s.botIdentity().ID)
	if err != nil || !bot.IsManager() {
		s.modlog(m.Chat.ID, m.From.ID, "message", "subscription_unknown", "无法确认订阅频道的机器人权限")
		return missing
	}
	member, err := s.tg.GetChatMember(lookupCtx, checks.RequireChannel, m.From.ID)
	if err != nil {
		s.modlog(m.Chat.ID, m.From.ID, "message", "subscription_unknown", "频道订阅查询失败，未按未订阅处罚")
	} else if member.Status == "left" || member.Status == "kicked" || (member.Status == "restricted" && member.IsMember != nil && !*member.IsMember) {
		missing = append(missing, fmt.Sprintf("频道订阅（%d）", checks.RequireChannel))
	} else if !memberPresent(member) {
		s.modlog(m.Chat.ID, m.From.ID, "message", "subscription_unknown", "频道成员状态不完整")
	}
	return missing
}

func (s *Service) sendModerationNotice(ctx context.Context, chatID int64, text string, deleteSec int) bool {
	msg, err := s.tg.SendMessage(ctx, chatID, text, nil)
	if err != nil {
		s.modlog(chatID, 0, "notice", "send_failed", "管理提示发送失败")
		return false
	}
	if deleteSec > 0 {
		task := model.MessageDeletion{ChatID: chatID, MessageID: msg.MessageID, DueAt: time.Now().Add(time.Duration(deleteSec) * time.Second)}
		if err := s.store.PutMessageDeletion(task); err != nil {
			s.modlog(chatID, 0, "notice", "schedule_failed", "提醒已发送，自动删除任务保存失败")
		}
	}
	return true
}

func (s *Service) deleteDueMessages(ctx context.Context) {
	s.deletionMu.Lock()
	defer s.deletionMu.Unlock()
	for _, task := range s.store.DueMessageDeletions(time.Now()) {
		if ctx.Err() != nil {
			return
		}
		requestCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		err := s.tg.DeleteMessage(requestCtx, task.ChatID, task.MessageID)
		cancel()
		if err == nil {
			_ = s.store.RemoveMessageDeletion(task)
			continue
		}
		task.Attempts++
		if task.Attempts >= 5 {
			s.modlog(task.ChatID, 0, "notice", "delete_failed", "提醒删除失败 5 次，已结束自动重试")
			_ = s.store.RemoveMessageDeletion(task)
			continue
		}
		task.DueAt = time.Now().Add(time.Duration(task.Attempts) * 30 * time.Second)
		_ = s.store.PutMessageDeletion(task)
	}
}

func renderSpeech(head, id string, st model.Settings, back tg.InlineButton) (string, *tg.InlineKeyboard) {
	checks := st.SpeechChecks
	suffix := ":" + speechFingerprint(checks)
	prefix := "sc:" + id + ":"
	body := menuBody(head, "直接规则优先。选「直接＋JEV」时，无直接命中再交给模型。简介缺失时跳过。", st.MessageCheckEnabled)
	var active []string
	for _, item := range []struct {
		enabled bool
		label   string
	}{
		{messageMode(st) != checkOff, "消息"}, {st.RequireAvatar, "头像"}, {st.RequireUsername, "用户名"}, {checks.CheckNickname, "昵称"}, {checks.CheckBio, "个人简介"}, {checks.RequireChannel != 0, "频道订阅"},
	} {
		if item.enabled {
			active = append(active, item.label)
		}
	}
	if st.MessageCheckEnabled {
		if len(active) == 0 {
			active = append(active, "未选常规检查项")
		}
		body += "\n<b>生效项：</b>" + strings.Join(active, "、")
	} else {
		body += "\n本页已暂停，保留下方选择。"
	}
	if len(checks.NicknameWords) > 0 {
		body += fmt.Sprintf("\n原昵称禁用词 · %d 条，随发言检查生效", len(checks.NicknameWords))
	}
	body += "\n<b>发言处罚：</b>" + penaltyText(penaltyOf(st, model.PenaltyMessage))
	body += "\n<b>违规提醒：</b>" + reminderText(checks.ReminderDeleteSec)
	body += "\n<b>发言限速：</b>" + rateLimitSummary(st.RateLimit)
	if checks.RequireChannel != 0 {
		body += "\n<b>须订阅频道：</b>" + itoa(checks.RequireChannel)
	}
	return body, keyboard(statusRow(id, "speech", st.MessageCheckEnabled),
		modeRow(id, "消息", messageMode(st), prefix+"message:", suffix),
		modeRow(id, "昵称", profileMode(checks.CheckNickname, checks.NicknameDirectOnly), prefix+"nick:", suffix),
		modeRow(id, "个人简介", profileMode(checks.CheckBio, checks.BioDirectOnly), prefix+"bio:", suffix),
		toggleRow(id, "必须有头像", "avatar", st.RequireAvatar),
		toggleRow(id, "必须有用户名", "username", st.RequireUsername),
		row(btn(mark(checks.RequireChannel != 0, "📢 订阅频道"), prefix+"channel:input"+suffix), rulesButton(id, "speech")),
		row(btn("⏱ 发言限速", "nav:"+id+":rate-limit"), penaltiesButton(id, "speech")),
		row(btn("♻️ 提醒时长", prefix+"delete:input"+suffix)),
		row(back),
	)
}

func (s *Service) cbSpeechChecks(ctx context.Context, q *tg.CallbackQuery, privateID int64, mid int, rest string) error {
	p := strings.Split(rest, ":")
	if len(p) != 4 {
		return bad("发言检查按钮无效")
	}
	chatID, err := parseChatID(p[0])
	if err != nil {
		return bad("聊天无效")
	}
	if err := s.policyTarget(q, privateID, mid, chatID); err != nil {
		return err
	}
	expected := s.store.Settings(chatID).SpeechChecks
	if speechFingerprint(expected) != p[3] {
		return settingsConflict()
	}
	next := expected
	switch p[1] {
	case "message", "nick", "bio":
		if !validCheckMode(p[2]) {
			return bad("检查方式无效")
		}
		switch p[1] {
		case "message":
			next.MessageMode = p[2]
		case "nick":
			next.CheckNickname, next.NicknameDirectOnly = p[2] != checkOff, p[2] == checkDirect
		case "bio":
			next.CheckBio, next.BioDirectOnly = p[2] != checkOff, p[2] == checkDirect
		}
	case "channel", "words", "delete":
		if _, err := s.Access(ctx, q.From.ID, chatID, "settings"); err != nil {
			return err
		}
		raw, _ := json.Marshal(expected)
		return s.promptToolInput(ctx, q.From.ID, privateID, chatID, "speech-"+p[1], string(raw))
	default:
		return bad("发言检查按钮无效")
	}
	if _, err := s.PatchSettings(ctx, q.From.ID, chatID, SettingsPatch{SpeechChecks: &next, ExpectedSpeechChecks: &expected}); err != nil {
		return err
	}
	return s.showScreen(ctx, q.From.ID, privateID, mid, chatID, "speech")
}
