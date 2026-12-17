package model

import "time"

type SpeechChecks struct {
	RequireLastName   bool     `json:"require_last_name"`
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
