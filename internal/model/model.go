package model

import "time"

type User struct {
	ID        int64  `json:"id"`
	FirstName string `json:"first_name"`
	LastName  string `json:"last_name"`
	Username  string `json:"username"`
	IsBot     bool   `json:"is_bot"`
}

func (u User) Display() string {
	name := u.FirstName
	if u.LastName != "" {
		if name != "" {
			name += " "
		}
		name += u.LastName
	}
	if name == "" {
		name = u.Username
	}
	if name == "" {
		name = "用户"
	}
	return name
}

type AdminFlags struct {
	CanManageChat      bool `json:"can_manage_chat"`
	CanDeleteMessages  bool `json:"can_delete_messages"`
	CanRestrictMembers bool `json:"can_restrict_members"`
	CanInviteUsers     bool `json:"can_invite_users"`
	CanPinMessages     bool `json:"can_pin_messages"`
	CanChangeInfo      bool `json:"can_change_info"`
	CanPromoteMembers  bool `json:"can_promote_members"`
	CanPostMessages    bool `json:"can_post_messages"`
	CanEditMessages    bool `json:"can_edit_messages"`
}

func (f AdminFlags) CanSettings() bool {
	return f.CanManageChat || f.CanChangeInfo || f.CanRestrictMembers || f.CanDeleteMessages
}

type Permissions struct {
	CanSendMessages       bool `json:"can_send_messages"`
	CanSendAudios         bool `json:"can_send_audios"`
	CanSendDocuments      bool `json:"can_send_documents"`
	CanSendPhotos         bool `json:"can_send_photos"`
	CanSendVideos         bool `json:"can_send_videos"`
	CanSendVideoNotes     bool `json:"can_send_video_notes"`
	CanSendVoiceNotes     bool `json:"can_send_voice_notes"`
	CanSendPolls          bool `json:"can_send_polls"`
	CanSendOtherMessages  bool `json:"can_send_other_messages"`
	CanAddWebPagePreviews bool `json:"can_add_web_page_previews"`
	CanInviteUsers        bool `json:"can_invite_users"`
	CanPinMessages        bool `json:"can_pin_messages"`
	CanChangeInfo         bool `json:"can_change_info"`
	CanManageTopics       bool `json:"can_manage_topics"`
}

func FullPermissions() Permissions {
	return Permissions{
		CanSendMessages: true, CanSendAudios: true, CanSendDocuments: true,
		CanSendPhotos: true, CanSendVideos: true, CanSendVideoNotes: true,
		CanSendVoiceNotes: true, CanSendPolls: true, CanSendOtherMessages: true,
		CanAddWebPagePreviews: true, CanInviteUsers: true, CanPinMessages: true,
		CanChangeInfo: false,
	}
}

func ClosedPermissions() Permissions {
	return Permissions{}
}

type Chat struct {
	ID        int64      `json:"id"`
	Type      string     `json:"type"`
	Title     string     `json:"title"`
	Username  string     `json:"username"`
	BotStatus string     `json:"bot_status"`
	BotPerms  AdminFlags `json:"bot_perms"`
	Removed   bool       `json:"removed"`
	UpdatedAt time.Time  `json:"updated_at"`
}

func (c Chat) IsChannel() bool { return c.Type == "channel" }

func (c Chat) IsGroup() bool { return c.Type == "group" || c.Type == "supergroup" }

func (c Chat) TypeLabel() string {
	if c.IsChannel() {
		return "频道"
	}
	if c.Type == "supergroup" {
		return "超级群"
	}
	if c.Type == "group" {
		return "群组"
	}
	return c.Type
}

type Admin struct {
	ChatID    int64      `json:"chat_id"`
	UserID    int64      `json:"user_id"`
	Status    string     `json:"status"`
	Flags     AdminFlags `json:"flags"`
	UpdatedAt time.Time  `json:"updated_at"`
}

func (a Admin) IsManager() bool {
	return a.Status == "administrator" || a.Status == "creator"
}

type Settings struct {
	ChatID              int64       `json:"chat_id"`
	WelcomeEnabled      bool        `json:"welcome_enabled"`
	WelcomeText         string      `json:"welcome_text"`
	VerifyEnabled       bool        `json:"verify_enabled"`
	VerifyType          string      `json:"verify_type"`
	VerifyTimeoutSec    int         `json:"verify_timeout_sec"`
	VerifyFailAction    string      `json:"verify_fail_action"`
	QAQuestion          string      `json:"qa_question"`
	QAAnswers           []string    `json:"qa_answers"`
	KeywordEnabled      bool        `json:"keyword_enabled"`
	Keywords            []string    `json:"keywords"`
	AdEnabled           bool        `json:"ad_enabled"`
	NicknameEnabled     bool        `json:"nickname_enabled"`
	BioEnabled          bool        `json:"bio_enabled"`
	MessageCheckEnabled bool        `json:"message_check_enabled"`
	GroupClosed         bool        `json:"group_closed"`
	MemberPerms         Permissions `json:"member_perms"`
	UpdatedAt           time.Time   `json:"updated_at"`
}

func DefaultSettings(chatID int64) Settings {
	return Settings{
		ChatID:           chatID,
		VerifyType:       "math",
		VerifyTimeoutSec: 60,
		VerifyFailAction: "kick",
		WelcomeText:      "欢迎加入。请先看群规；若开启了入群验证，通过之前不能发言。",
		QAAnswers:        []string{},
		Keywords:         []string{},
		MemberPerms:      FullPermissions(),
	}
}

type MuteLock struct {
	AppliedUntil    int64       `json:"applied_until"`
	PriorPerms      Permissions `json:"prior_perms"`
	PriorRestricted bool        `json:"prior_restricted"`
	PriorUntil      int64       `json:"prior_until"`
}

type Verification struct {
	ID               string      `json:"id"`
	ChatID           int64       `json:"chat_id"`
	UserID           int64       `json:"user_id"`
	Type             string      `json:"type"`
	Answer           string      `json:"answer"`
	Prompt           string      `json:"prompt"`
	Attempts         int         `json:"attempts"`
	MaxAttempts      int         `json:"max_attempts"`
	ExpiresAt        time.Time   `json:"expires_at"`
	Status           string      `json:"status"`
	MessageID        int         `json:"message_id"`
	FailAction       string      `json:"fail_action"`
	PriorPerms       Permissions `json:"prior_perms"`
	PriorUntil       int64       `json:"prior_until"`
	PriorKnown       bool        `json:"prior_known"`
	PriorRestricted  bool        `json:"prior_restricted"`
	AppliedUntil     int64       `json:"applied_until"`
	PrivateMessageID int         `json:"private_message_id,omitempty"`
}

type WebSession struct {
	Token     string    `json:"token"`
	UserID    int64     `json:"user_id"`
	FirstName string    `json:"first_name"`
	Username  string    `json:"username"`
	ExpiresAt time.Time `json:"expires_at"`
}

type Audit struct {
	ID     int64     `json:"id"`
	ChatID int64     `json:"chat_id"`
	UserID int64     `json:"user_id"`
	Kind   string    `json:"kind"`
	Detail string    `json:"detail"`
	At     time.Time `json:"at"`
}

type ModLog struct {
	ID      int64     `json:"id"`
	ChatID  int64     `json:"chat_id"`
	UserID  int64     `json:"user_id"`
	Kind    string    `json:"kind"`
	Outcome string    `json:"outcome"`
	Detail  string    `json:"detail"`
	At      time.Time `json:"at"`
}

type Panel struct {
	PrivateChatID int64 `json:"private_chat_id"`
	MessageID     int   `json:"message_id"`
	SelectedChat  int64 `json:"selected_chat"`
}

func IsGroupType(t string) bool { return t == "group" || t == "supergroup" }
