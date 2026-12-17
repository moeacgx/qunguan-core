package model

import "time"

// 发言时的内容检查单独保存，旧群缺少这两个字段时默认关闭。
type ProfileChecks struct {
	CheckNickname bool `json:"check_nickname"`
	CheckBio      bool `json:"check_bio"`
}

type SpeechChecks struct {
	ProfileChecks
	RequireChannel    int64    `json:"require_channel"`
	NicknameWords     []string `json:"nickname_words"`
	ReminderDeleteSec int      `json:"reminder_delete_sec"`
}

type MessageDeletion struct {
	ChatID    int64     `json:"chat_id"`
	MessageID int       `json:"message_id"`
	DueAt     time.Time `json:"due_at"`
	Attempts  int       `json:"attempts"`
}
