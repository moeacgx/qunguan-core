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

type ModerationRule struct {
	OwnAction bool   `json:"own_action,omitempty"` // 旧规则沿用模块处罚，新规则独立指定动作。
	Disabled  bool   `json:"disabled,omitempty"`   // 旧数据省略时规则生效
	ID        string `json:"id"`
	Kind      string `json:"kind"`    // 关键词、域名或 AI 提示词
	Pattern   string `json:"pattern"` // text pattern or domain name
	Scope     string `json:"scope"`   // 单项、以逗号组合的范围，或 all
	Mode      string `json:"mode"`    // "direct" or "review"
	Action    string `json:"action"`  // 提示词命中按本条动作执行，旧模型复核规则留空
}

// Penalty kinds: the detector whose verdict a Penalty answers. verify_failure
// covers both a verification timeout and exhausted wrong answers.
const (
	PenaltyVerifyFailure = "verify_failure"
	PenaltyKeyword       = "keyword"
	PenaltyAd            = "ad"
	PenaltyNickname      = "nickname"
	PenaltyBio           = "bio"
	PenaltyMessage       = "message"
)

// PenaltyKinds lists every valid key of a penalties map.
var PenaltyKinds = []string{PenaltyVerifyFailure, PenaltyKeyword, PenaltyAd, PenaltyNickname, PenaltyBio, PenaltyMessage}

// Penalty actions. "kick" removes the member but allows re-entry; "ban" does not.
const (
	PenaltyMute = "mute"
	PenaltyKick = "kick"
	PenaltyBan  = "ban"
)

// MaxMuteMinutes is the longest mute a Penalty may ask for.
const MaxMuteMinutes = 40000

// Penalty is what the bot does when one detector flags a member. A key missing
// from a penalties map means "not set": the earlier behaviour stays in force.
// For "mute", MuteMinutes is the number of minutes and 0 means permanent.
// Kick and ban also store 0 because they have no mute duration.
type Penalty struct {
	Action      string `json:"action"`
	MuteMinutes int    `json:"mute_minutes"`
}

// IsZero reports the empty value, which a write treats as "clear this key".
func (p Penalty) IsZero() bool { return p.Action == "" && p.MuteMinutes == 0 }

// ValidPenaltyKind reports whether k is a known penalties key.
func ValidPenaltyKind(k string) bool {
	for _, v := range PenaltyKinds {
		if v == k {
			return true
		}
	}
	return false
}

// ClonePenalties returns an independent copy; a nil map becomes an empty one.
func ClonePenalties(in map[string]Penalty) map[string]Penalty {
	out := make(map[string]Penalty, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// JoinRequestScreening is the per-group switch for judging chat_join_request
// updates. It is off by default; an undecided request always stays with the
// human admins.
type JoinRequestScreening struct {
	ProfileReview
	Enabled       bool `json:"enabled"`
	CheckNickname bool `json:"check_nickname"`
	CheckBio      bool `json:"check_bio"`
}

// 平台配置单独持久化。旧群的密文只能用原群 ID 解密。
type TurnstileConfig struct {
	SiteKey      string `json:"site_key"`
	Sealed       string `json:"sealed"`
	Rejected     bool   `json:"rejected,omitempty"`
	Revision     uint64 `json:"revision"`
	LegacyChatID int64  `json:"-"`
}

type TurnstileStatus struct {
	SiteKey     string `json:"site_key"`
	Revision    uint64 `json:"revision"`
	Hostname    string `json:"hostname"`
	MasterReady bool   `json:"master_ready"`
	SecretSet   bool   `json:"secret_set"`
	Problem     string `json:"problem,omitempty"`
}

type Settings struct {
	TemplateRevision uint64   `json:"template_revision,omitempty"`
	Cleanup          Cleanup  `json:"cleanup"`
	AdminApproval    bool     `json:"admin_approval,omitempty"`
	RevivalEnabled   bool     `json:"revival_enabled,omitempty"`
	RevivalMode      string   `json:"revival_mode,omitempty"`
	RevivalGames     []string `json:"revival_games,omitempty"`
	ProfileReview
	NewMemberRestriction    *NewMemberRestriction `json:"new_member_restriction"`
	AntiSpam                AntiSpam              `json:"anti_spam"`
	AntiRepeat              AntiRepeat            `json:"anti_repeat"`
	RateLimit               RateLimit             `json:"rate_limit"`
	SpeechChecks            SpeechChecks          `json:"speech_checks"`
	NightMode               NightMode             `json:"night_mode"`
	MemberStatisticsEnabled bool                  `json:"member_statistics_enabled"`
	StatisticsEnabled       bool                  `json:"statistics_enabled"`
	ControlAccess           string                `json:"control_access"`
	JEVModel                string                `json:"jev_model,omitempty"`
	ChatID                  int64                 `json:"chat_id"`
	WelcomeEnabled          bool                  `json:"welcome_enabled"`
	WelcomeText             string                `json:"welcome_text"`
	WelcomeButtons          []WelcomeButton       `json:"welcome_buttons,omitempty"`
	WelcomeButtonLayout     string                `json:"welcome_button_layout,omitempty"`
	// Whitelist 是本群免入群验证的白名单用户 ID，成员绑定，不随克隆复制。
	Whitelist            []int64  `json:"whitelist,omitempty"`
	VerifyEnabled        bool     `json:"verify_enabled"`
	VerifyResultDisabled bool     `json:"verify_result_disabled,omitempty"`
	VerifyType           string   `json:"verify_type"`
	VerifyEntrySec       int      `json:"verify_entry_sec,omitempty"`
	TurnstileSiteKey     string   `json:"turnstile_site_key,omitempty"`
	TurnstileSealed      string   `json:"-"`
	TurnstileRejected    bool     `json:"turnstile_rejected,omitempty"`
	TurnstileAvailable   bool     `json:"turnstile_available,omitempty"`
	VerifyTimeoutSec     int      `json:"verify_timeout_sec"`
	VerifyFailAction     string   `json:"verify_fail_action"`
	QAQuestion           string   `json:"qa_question"`
	QAAnswers            []string `json:"qa_answers"`
	KeywordEnabled       bool     `json:"keyword_enabled"`
	Keywords             []string `json:"keywords"`
	AdEnabled            bool     `json:"ad_enabled"`
	// 这两个旧字段只控制进群时的资料检查，与答题开关独立。
	NicknameEnabled     bool             `json:"nickname_enabled"`
	BioEnabled          bool             `json:"bio_enabled"`
	RequireAvatar       bool             `json:"require_avatar"`
	RequireUsername     bool             `json:"require_username"`
	MessageCheckEnabled bool             `json:"message_check_enabled"`
	ModerationRules     []ModerationRule `json:"moderation_rules"`
	// Penalties holds only the explicitly set kinds. Old state files have none.
	Penalties            map[string]Penalty   `json:"penalties"`
	JoinRequestScreening JoinRequestScreening `json:"join_request_screening"`
	GroupClosed          bool                 `json:"group_closed"`
	MemberPerms          Permissions          `json:"member_perms"`
	UpdatedAt            time.Time            `json:"updated_at"`
}

// WelcomeButton 是欢迎消息下方的 HTTPS 行内按钮。
type WelcomeButton struct {
	Text   string `json:"text"`
	URL    string `json:"url"`
	Layout string `json:"layout,omitempty"`
}

const (
	WelcomeButtonLayoutSingle = "single"
	WelcomeButtonLayoutDouble = "double"
)

const DefaultWelcomeText = "欢迎加入。请先看群规；若开启了入群验证，通过之前不能发言。"

func DefaultSettings(chatID int64) Settings {
	return Settings{
		Cleanup:              Cleanup{Welcome: 30, Result: 30},
		WelcomeButtonLayout:  WelcomeButtonLayoutDouble,
		AntiSpam:             DefaultAntiSpam(),
		AntiRepeat:           DefaultAntiRepeat(),
		RateLimit:            DefaultRateLimit(),
		NightMode:            DefaultNightMode(),
		NewMemberRestriction: &NewMemberRestriction{Minutes: 1},
		ChatID:               chatID,
		VerifyType:           "math",
		VerifyEntrySec:       60,
		VerifyTimeoutSec:     60,
		VerifyFailAction:     "kick",
		WelcomeText:          DefaultWelcomeText,
		QAAnswers:            []string{},
		Keywords:             []string{},
		ModerationRules:      []ModerationRule{},
		Penalties:            map[string]Penalty{},
		MemberPerms:          FullPermissions(),
	}
}

type MuteLock struct {
	VerificationID  string      `json:"verification_id,omitempty"`
	NewMember       bool        `json:"new_member,omitempty"`
	AppliedUntil    int64       `json:"applied_until"`
	Permanent       bool        `json:"permanent,omitempty"`
	PriorPerms      Permissions `json:"prior_perms"`
	PriorRestricted bool        `json:"prior_restricted"`
	PriorUntil      int64       `json:"prior_until"`
}

const MaxRevivalTries = 3

type Verification struct {
	VerifyGames   []string                `json:"verify_games,omitempty"`
	PrivateOnly   bool                    `json:"private_only,omitempty"`
	VerifyOptions []string                `json:"verify_options,omitempty"`
	VerifyBot     int64                   `json:"verify_bot,omitempty"`
	RecoveryGames [MaxRevivalTries]string `json:"recovery_games,omitzero"`

	RecheckAt       time.Time `json:"recheck_at,omitzero"`
	RestoreFailedAt time.Time `json:"restore_failed_at,omitzero"`
	RestoreNoticeID int       `json:"restore_notice_id,omitempty"`
	TimeoutSec      int       `json:"timeout_sec,omitempty"`
	RecoveryBlocked bool      `json:"recovery_blocked,omitempty"`
	RecoveryKind    string    `json:"recovery_kind,omitempty"`
	RecoveryBanAt   int64     `json:"recovery_ban_at,omitempty"`
	RecoveryUntil   int64     `json:"recovery_until,omitempty"`
	RecoveryExpires int64     `json:"recovery_expires,omitempty"`
	RecoveryTries   int       `json:"recovery_tries,omitempty"`
	RecoveryLast    int64     `json:"recovery_last,omitempty"`
	RecoveryBot     int64     `json:"recovery_bot,omitempty"`
	NewMemberMuted  bool      `json:"new_member_muted,omitempty"`
	ID              string    `json:"id"`
	ChatID          int64     `json:"chat_id"`
	UserID          int64     `json:"user_id"`
	Type            string    `json:"type"`
	Answer          string    `json:"answer"`
	Prompt          string    `json:"prompt"`
	Attempts        int       `json:"attempts"`
	MaxAttempts     int       `json:"max_attempts"`
	ExpiresAt       time.Time `json:"expires_at"`
	Status          string    `json:"status"`
	MessageID       int       `json:"message_id"`
	FailAction      string    `json:"fail_action"`
	// FailPenalty is the explicit verify_failure penalty captured when this
	// verification started. Nil (every verification saved by an older build) means
	// FailAction alone decides, so a session in flight keeps the rule it began with.
	FailPenalty      *Penalty    `json:"fail_penalty,omitempty"`
	PriorPerms       Permissions `json:"prior_perms"`
	PriorUntil       int64       `json:"prior_until"`
	PriorKnown       bool        `json:"prior_known"`
	PriorRestricted  bool        `json:"prior_restricted"`
	AppliedUntil     int64       `json:"applied_until"`
	AppliedPermanent bool        `json:"applied_permanent,omitempty"`
	PrivateMessageID int         `json:"private_message_id,omitempty"`
	// PrivateNotice 保存成员尚未启动私聊时未能送达的验证结果，下次私聊时补发。
	PrivateNotice string `json:"private_notice,omitempty"`
}

type WebSession struct {
	AuthBot   int64     `json:"auth_bot,omitempty"`
	Method    string    `json:"method,omitempty"`
	CreatedAt time.Time `json:"created_at,omitempty"`
	Token     string    `json:"token"`
	UserID    int64     `json:"user_id"`
	FirstName string    `json:"first_name"`
	Username  string    `json:"username"`
	ExpiresAt time.Time `json:"expires_at"`
	IsOwner   bool      `json:"is_owner"` // True for password-authenticated owner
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

// 列表定位独立于规则草稿，取消或保存后仍可回到原入口。
type RuleListView struct {
	Origin string `json:"origin,omitempty"`
	Scope  string `json:"scope,omitempty"`
	Page   int    `json:"page,omitempty"`
}

type Panel struct {
	RuleList      RuleListView `json:"rule_list,omitzero"`
	PenaltyOrigin string       `json:"penalty_origin,omitempty"`
	ToolKind      string       `json:"tool_kind,omitempty"`
	ToolChat      int64        `json:"tool_chat,omitempty"`
	ToolPromptID  int          `json:"tool_prompt_id,omitempty"`
	ToolExpected  string       `json:"tool_expected,omitempty"`
	ToolExpiresAt time.Time    `json:"tool_expires_at,omitempty"`
	PrivateChatID int64        `json:"private_chat_id"`
	MessageID     int          `json:"message_id"`
	SelectedChat  int64        `json:"selected_chat"`

	// Rule editing state. The panel is keyed by the private-chat user, so the
	// actor is always that user. RuleSession changes on every start/cancel/leave,
	// so buttons of an older wizard no longer match.
	RuleOp      string `json:"rule_op,omitempty"`      // "add" | "edit" | "delete"
	RuleChat    int64  `json:"rule_chat,omitempty"`    // group the wizard belongs to
	RuleSession string `json:"rule_session,omitempty"` // random token carried by wizard buttons
	// RulePromptID is the one message whose reply is taken as the rule text. It is
	// a fresh message for every wizard, set only while the pattern step waits, and
	// cleared as soon as the text is taken or the wizard ends.
	RulePromptID  int             `json:"rule_prompt_id,omitempty"`
	RuleID        string          `json:"rule_id,omitempty"`    // stable rule ID for edit/delete
	RuleStep      string          `json:"rule_step,omitempty"`  // 输入内容、编辑、确认保存或确认删除
	RuleExpiresAt time.Time       `json:"rule_expires_at"`      // inactivity deadline for the draft
	RuleDraft     *ModerationRule `json:"rule_draft,omitempty"` // in-progress rule
	RuleOrig      *ModerationRule `json:"rule_orig,omitempty"`  // rule as it was when edit/delete started
}

// GlobalDefaults holds default rules for new groups joining for the first time
type GlobalDefaults struct {
	Revision        uint64 `json:"revision"`
	AdminApproval   bool   `json:"admin_approval"`
	RevivalEnabled  bool   `json:"revival_enabled"`
	ReminderSeconds int    `json:"reminder_seconds"`
	SpamFilter      bool   `json:"spam_filter"`
	ProfileReview
	SpeechChecks        SpeechContent    `json:"speech_checks"`
	WelcomeEnabled      bool             `json:"welcome_enabled"`
	WelcomeText         string           `json:"welcome_text"`
	VerifyEnabled       bool             `json:"verify_enabled"`
	VerifyType          string           `json:"verify_type"`
	VerifyEntrySec      int              `json:"verify_entry_sec,omitempty"`
	VerifyTimeoutSec    int              `json:"verify_timeout_sec"`
	VerifyFailAction    string           `json:"verify_fail_action"`
	QAQuestion          string           `json:"qa_question"`
	QAAnswers           []string         `json:"qa_answers"`
	KeywordEnabled      bool             `json:"keyword_enabled"`
	Keywords            []string         `json:"keywords"`
	AdEnabled           bool             `json:"ad_enabled"`
	RateLimit           RateLimit        `json:"rate_limit"`
	NicknameEnabled     bool             `json:"nickname_enabled"`
	BioEnabled          bool             `json:"bio_enabled"`
	RequireAvatar       bool             `json:"require_avatar"`
	RequireUsername     bool             `json:"require_username"`
	MessageCheckEnabled bool             `json:"message_check_enabled"`
	ModerationRules     []ModerationRule `json:"moderation_rules"`
	// Penalties and JoinRequestScreening are copied into a group the first time
	// it is seen, like the other defaults, and never back-filled afterwards.
	Penalties            map[string]Penalty   `json:"penalties"`
	JoinRequestScreening JoinRequestScreening `json:"join_request_screening"`
}

// JEVConfig holds JEV endpoint configuration
type JEVConfig struct {
	BaseURL    string `json:"base_url"`
	Key        string `json:"key"` // Stored, never sent back to client
	Model      string `json:"model"`
	Timeout    int    `json:"timeout_ms"`
	Configured bool   `json:"configured"` // True when BaseURL and Key are set
}

func IsGroupType(t string) bool { return t == "group" || t == "supergroup" }
