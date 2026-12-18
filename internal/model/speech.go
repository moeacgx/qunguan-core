package model

import "time"

// 已启用的旧资料开关默认继续使用 JEV，只有显式选择「仅直接」才跳过复核。
type ProfileReview struct {
	NicknameDirectOnly bool `json:"nickname_direct_only"`
	BioDirectOnly      bool `json:"bio_direct_only"`
}

func (p ProfileReview) DirectOnly(kind string) bool {
	return kind == "nickname" && p.NicknameDirectOnly || kind == "bio" && p.BioDirectOnly
}

// 发言总开关控制本页所有检查。旧群的正文沿用直接规则加 JEV，新增的资料项默认关闭。
type SpeechContent struct {
	ProfileReview
	MessageMode   string `json:"message_mode"`
	CheckNickname bool   `json:"check_nickname"`
	CheckBio      bool   `json:"check_bio"`
}

type SpeechChecks struct {
	SpeechContent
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
