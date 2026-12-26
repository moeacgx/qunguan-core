package core

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

type SettingsPatch struct {
	ExpectedAIAvailable             *bool
	ReminderSeconds                 map[string]int
	VerifyResultDisabled            *bool
	CleanupChange                   *cleanupChange
	AdminApproval                   *bool
	RevivalEnabled                  *bool
	RevivalMode                     *string
	RevivalGames                    *[]string
	ExpectedUpdatedAt               *time.Time
	NicknameDirectOnly              *bool
	BioDirectOnly                   *bool
	RateLimit                       *model.RateLimit
	ExpectedRateLimit               *model.RateLimit
	NewMemberRestriction            *model.NewMemberRestriction
	ExpectedNewMemberRestriction    *model.NewMemberRestriction
	AntiSpam                        *model.AntiSpam
	ExpectedAntiSpam                *model.AntiSpam
	AntiRepeat                      *model.AntiRepeat
	ExpectedAntiRepeat              *model.AntiRepeat
	SpeechChecks                    *model.SpeechChecks
	ExpectedSpeechChecks            *model.SpeechChecks
	NightMode                       *model.NightMode
	ExpectedNightMode               *model.NightMode
	MemberStatisticsEnabled         *bool
	ExpectedMemberStatisticsEnabled *bool
	StatisticsEnabled               *bool
	ExpectedStatisticsEnabled       *bool
	ControlAccess                   *string
	ExpectedControlAccess           *string
	WelcomeEnabled                  *bool
	WelcomeText                     *string
	WelcomeButtons                  *[]model.WelcomeButton
	WelcomeButtonLayout             *string
	VerifyEnabled                   *bool
	VerifyType                      *string
	VerifyEntrySec                  *int
	VerifyTimeoutSec                *int
	VerifyFailAction                *string
	QAQuestion                      *string
	QAAnswers                       *[]string
	KeywordEnabled                  *bool
	Keywords                        *[]string
	AdEnabled                       *bool
	NicknameEnabled                 *bool
	BioEnabled                      *bool
	RequireAvatar                   *bool
	RequireUsername                 *bool
	MessageCheckEnabled             *bool
	ModerationRules                 *[]model.ModerationRule
	// ExpectedModerationRules is the snapshot of the rules the caller read and
	// based ModerationRules on. It is required whenever ModerationRules is set.
	ExpectedModerationRules *[]model.ModerationRule
	// Policy carries the per-kind penalties and the join-request screening switch.
	// Each part is merged into what is stored, so only changed items are written.
	Policy PolicyPatch
}

// sameRules reports whether two rule lists are identical, order included.
// Rules are checked in order, so a different order is a different list.
func sameRules(a, b []model.ModerationRule) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

func (p SettingsPatch) groupOnly() bool {
	if len(p.ReminderSeconds) > 0 || p.CleanupChange != nil || p.VerifyResultDisabled != nil || p.AdminApproval != nil || p.RevivalEnabled != nil || p.RevivalMode != nil || p.RevivalGames != nil {
		return true
	}
	return p.NicknameDirectOnly != nil || p.BioDirectOnly != nil || p.RateLimit != nil ||
		p.NewMemberRestriction != nil || p.AntiSpam != nil || p.AntiRepeat != nil || p.SpeechChecks != nil || p.NightMode != nil ||
		p.MemberStatisticsEnabled != nil || p.StatisticsEnabled != nil || p.ControlAccess != nil ||
		p.ModerationRules != nil || p.WelcomeEnabled != nil || p.WelcomeText != nil || p.VerifyEnabled != nil ||
		p.WelcomeButtons != nil || p.WelcomeButtonLayout != nil ||
		p.VerifyType != nil || p.VerifyEntrySec != nil || p.VerifyTimeoutSec != nil || p.VerifyFailAction != nil ||
		p.QAQuestion != nil || p.QAAnswers != nil || p.NicknameEnabled != nil ||
		p.BioEnabled != nil || p.MessageCheckEnabled != nil || p.RequireAvatar != nil ||
		p.RequireUsername != nil || p.Policy.touchesPolicy()
}

func (s *Service) PatchSettings(ctx context.Context, actor, chatID int64, p SettingsPatch) (model.Settings, error) {
	acc, err := s.Access(ctx, actor, chatID, "settings")
	if err != nil {
		return model.Settings{}, err
	}
	if err := s.checkPatchPermissions(ctx, acc, actor, s.store.Settings(chatID), p); err != nil {
		return model.Settings{}, err
	}
	if p.NightMode != nil {
		s.groupPermissionMu.Lock()
		defer s.groupPermissionMu.Unlock()
	}
	verifyChange := p.VerifyEnabled != nil || p.VerifyType != nil
	if verifyChange || p.RevivalEnabled != nil || p.RevivalMode != nil || p.RevivalGames != nil {
		s.revivalMu.Lock()
		defer s.revivalMu.Unlock()
	}
	// 在存储事务前读取，验证方式与平台密钥变更由同一把锁串行处理。
	turnstileReady := verifyChange && s.turnstileAvailable(chatID)
	available := s.aiAvailable()
	if p.ExpectedAIAvailable != nil && *p.ExpectedAIAvailable != available {
		return model.Settings{}, settingsConflict()
	}
	result, err := s.store.UpdateSettings(chatID, func(st *model.Settings) error {
		if !available {
			if err := p.keepInactiveAI(*st); err != nil {
				return err
			}
		}
		if err := checkMenuWrite(ctx, chatID, st); err != nil {
			return err
		}
		if !controlAllowed(acc.Member, st.ControlAccess) {
			return denied("当前控制权限不允许你配置机器人")
		}
		messageCheckEnabled := st.MessageCheckEnabled
		if p.MessageCheckEnabled != nil {
			messageCheckEnabled = *p.MessageCheckEnabled
		}
		rateLimit := st.RateLimit
		if p.RateLimit != nil {
			rateLimit = *p.RateLimit
		}
		if err := validateRateLimitBotPermissions(acc.Bot, messageCheckEnabled, rateLimit); err != nil {
			return err
		}
		wasTurnstile := st.VerifyType == "turnstile" && st.VerifyEnabled
		if err := applyPatch(st, p); err != nil {
			return err
		}
		if !verifyChange || wasTurnstile || st.VerifyType != "turnstile" || !st.VerifyEnabled && p.VerifyType == nil {
			return nil
		}
		return checkTurnstileMode(acc, turnstileReady)
	})
	if a := actionOf(ctx); a != nil && err == nil {
		a.saved = true
	}
	return groupSettings(s.publicSettings(result), available), err
}

func checkTurnstileMode(acc Access, ready bool) error {
	if acc.Chat.Type != "supergroup" {
		return bad("人机验证仅支持超级群。")
	}
	if !ready {
		return bad("人机验证暂不可用，请选择其他验证方式。")
	}
	if !acc.Bot.Flags().CanRestrictMembers {
		return denied("机器人需要限制成员权限才能启用人机验证。")
	}
	return nil
}

// 两端克隆与单群保存沿用相同的权限校验。
func (s *Service) checkPatchPermissions(ctx context.Context, acc Access, actor int64, settingsBeforeWrite model.Settings, p SettingsPatch) error {
	if acc.Chat.IsChannel() && p.groupOnly() {
		return denied("频道没有这项群功能")
	}
	if p.AntiRepeat != nil && p.AntiRepeat.Enabled {
		if !acc.Bot.Flags().CanDeleteMessages {
			return denied("机器人需要删除消息权限才能阻止复读")
		}
		for _, rule := range []model.RepeatRule{p.AntiRepeat.Self, p.AntiRepeat.Cross} {
			if !rule.Enabled || rule.Action == "delete" || rule.Action == "warn" {
				continue
			}
			if !acc.Bot.Flags().CanRestrictMembers || !acc.Member.Flags().CanRestrictMembers {
				return denied("所选复读处罚需要你和机器人都有限制成员权限")
			}
			if acc.Chat.Type != "supergroup" && (rule.Action == "mute" || rule.Action == "permanent") {
				return bad("只有超级群支持禁言，请选择其他复读处罚")
			}
		}
	}
	if acc.Chat.Type != "supergroup" && p.VerifyType != nil && *p.VerifyType == "turnstile" {
		return bad("人机验证仅支持超级群。")
	}
	if p.RevivalEnabled != nil || p.RevivalMode != nil || p.RevivalGames != nil {
		if acc.Chat.Type != "supergroup" || !acc.Member.Flags().CanRestrictMembers {
			return denied("管理复活需要超级群的限制成员权限")
		}
		if p.RevivalEnabled != nil && *p.RevivalEnabled && !acc.Bot.Flags().CanRestrictMembers {
			return denied("机器人需要限制成员权限")
		}
	}
	if p.ControlAccess != nil && acc.Member.Status != "creator" {
		return denied("只有群创建者可以修改控制权限")
	}
	if p.NewMemberRestriction != nil {
		if acc.Chat.Type != "supergroup" {
			return denied("新成员限制仅适用于超级群")
		}
		if !acc.Member.Flags().CanRestrictMembers {
			return denied("设置新成员限制需要限制成员权限")
		}
		if p.NewMemberRestriction.Enabled && !acc.Bot.Flags().CanRestrictMembers {
			return denied("机器人需要限制成员权限才能启用新成员限制")
		}
	}
	messageCheckEnabled := settingsBeforeWrite.MessageCheckEnabled
	if p.MessageCheckEnabled != nil {
		messageCheckEnabled = *p.MessageCheckEnabled
	}
	rateLimit := settingsBeforeWrite.RateLimit
	if p.RateLimit != nil {
		rateLimit = *p.RateLimit
	}
	if err := validateRateLimitBotPermissions(acc.Bot, messageCheckEnabled, rateLimit); err != nil {
		return err
	}
	if p.NightMode != nil && !acc.Member.Flags().CanRestrictMembers {
		return denied("设置夜间模式需要限制成员权限")
	}
	if p.NightMode != nil && p.NightMode.Enabled && !acc.Bot.Flags().CanRestrictMembers {
		return denied("机器人需要限制成员权限才能启用夜间模式")
	}
	if p.SpeechChecks != nil && p.SpeechChecks.RequireChannel != 0 && (p.ExpectedSpeechChecks == nil || p.SpeechChecks.RequireChannel != p.ExpectedSpeechChecks.RequireChannel) {
		if p.SpeechChecks.RequireChannel >= 0 {
			return bad("频道 ID 必须为负数")
		}
		if _, err := s.Access(ctx, actor, p.SpeechChecks.RequireChannel, "settings"); err != nil {
			return denied("请使用你和机器人共同管理的频道")
		}
		lookupCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		channel, lookupErr := s.tg.GetChat(lookupCtx, p.SpeechChecks.RequireChannel)
		if lookupErr != nil || channel.Type != "channel" || channel.ID != p.SpeechChecks.RequireChannel {
			return bad("无法确认订阅目标为频道")
		}
		bot, lookupErr := s.tg.GetChatMember(lookupCtx, channel.ID, s.botIdentity().ID)
		if lookupErr != nil || !bot.IsManager() {
			return bad("机器人需要是订阅频道的管理员")
		}
	}
	if p.Policy.enablesScreening() {
		// Telegram only lets a bot decide join requests with can_invite_users. This is
		// the live permission read by Access just now, not anything the page sent.
		if acc.Chat.Type != "supergroup" {
			return bad("只有超级群支持入群申请审核")
		}
		if !acc.Bot.Flags().CanInviteUsers {
			return missingInviteUsers()
		}
	}
	return nil
}

func validateRateLimitBotPermissions(bot tg.ChatMember, messageCheckEnabled bool, rateLimit model.RateLimit) error {
	if !messageCheckEnabled || !rateLimit.Enabled {
		return nil
	}
	if !bot.Flags().CanDeleteMessages {
		return denied("机器人需要删除消息权限才能启用发言限速")
	}
	if rateLimit.Action != "delete" && !bot.Flags().CanRestrictMembers {
		return denied("所选限速处置需要机器人限制成员权限")
	}
	return nil
}

// applyPatch validates p and applies it to st. It runs inside the store lock, so
// fields the patch does not mention keep whatever a concurrent writer saved.
func applyPatch(st *model.Settings, p SettingsPatch) error {
	if p.CleanupChange != nil {
		if err := p.CleanupChange.apply(st); err != nil {
			return err
		}
	}
	if p.AdminApproval != nil {
		st.AdminApproval = *p.AdminApproval
	}
	if p.RevivalEnabled != nil {
		st.RevivalEnabled = *p.RevivalEnabled
	}
	if p.ExpectedUpdatedAt != nil && !st.UpdatedAt.Equal(*p.ExpectedUpdatedAt) {
		return settingsConflict()
	}
	// 小程序一次保存本页改动，沿用私聊的字段与时长限制。
	if (len(p.ReminderSeconds) > 0 || p.VerifyResultDisabled != nil) && p.ExpectedUpdatedAt == nil {
		return settingsConflict()
	}
	if p.VerifyResultDisabled != nil {
		st.VerifyResultDisabled = *p.VerifyResultDisabled
	}
	for key, seconds := range p.ReminderSeconds {
		if !validRuleChoice(key, "wrong", "result", "approval", "revival", "welcome") {
			return bad("不支持的消息类型")
		}
		change := cleanupChange{key: key, from: *reminderField(st, key), to: seconds}
		if err := change.apply(st); err != nil {
			return err
		}
	}
	if p.RevivalMode != nil || p.RevivalGames != nil {
		if p.RevivalMode == nil || p.RevivalGames == nil || p.ExpectedUpdatedAt == nil {
			return bad("请重新读取本群的游戏设置。")
		}
		if err := setRevivalGames(st, *p.RevivalMode, *p.RevivalGames); err != nil {
			return err
		}
	}
	if p.NewMemberRestriction != nil {
		if p.ExpectedNewMemberRestriction == nil || st.NewMemberRestriction == nil || *p.ExpectedNewMemberRestriction != *st.NewMemberRestriction {
			return settingsConflict()
		}
		if p.NewMemberRestriction.Minutes < 0 || p.NewMemberRestriction.Minutes > model.MaxMuteMinutes {
			return bad("新成员禁言时长需为 0 到 40000 分钟")
		}
		next := *p.NewMemberRestriction
		st.NewMemberRestriction = &next
	}
	if p.RateLimit != nil {
		if p.ExpectedRateLimit == nil || *p.ExpectedRateLimit != st.RateLimit {
			return settingsConflict()
		}
		if err := validateRateLimit(*p.RateLimit); err != nil {
			return err
		}
		st.RateLimit = *p.RateLimit
	}
	if p.AntiRepeat != nil {
		if p.ExpectedAntiRepeat == nil || *p.ExpectedAntiRepeat != st.AntiRepeat {
			return settingsConflict()
		}
		if err := validateAntiRepeat(*p.AntiRepeat); err != nil {
			return err
		}
		st.AntiRepeat = *p.AntiRepeat
	}
	if p.AntiSpam != nil {
		if p.ExpectedAntiSpam == nil || !sameSpam(*p.ExpectedAntiSpam, st.AntiSpam) {
			return settingsConflict()
		}
		cfg, err := validateSpam(*p.AntiSpam)
		if err != nil {
			return err
		}
		st.AntiSpam = cfg
	}
	if p.SpeechChecks != nil {
		if p.ExpectedSpeechChecks == nil || !sameSpeech(*p.ExpectedSpeechChecks, st.SpeechChecks) {
			return settingsConflict()
		}
		value, err := validateSpeech(*p.SpeechChecks)
		if err != nil {
			return err
		}
		st.SpeechChecks = value
	}
	if p.NightMode != nil {
		if p.ExpectedNightMode == nil || normalizeNight(*p.ExpectedNightMode) != normalizeNight(st.NightMode) {
			return settingsConflict()
		}
		n, err := validateNight(*p.NightMode)
		if err != nil {
			return err
		}
		st.NightMode = n
	}
	if p.MemberStatisticsEnabled != nil {
		if p.ExpectedMemberStatisticsEnabled == nil || *p.ExpectedMemberStatisticsEnabled != st.MemberStatisticsEnabled {
			return settingsConflict()
		}
		st.MemberStatisticsEnabled = *p.MemberStatisticsEnabled
	}
	if p.StatisticsEnabled != nil {
		if p.ExpectedStatisticsEnabled == nil || *p.ExpectedStatisticsEnabled != st.StatisticsEnabled {
			return settingsConflict()
		}
		st.StatisticsEnabled = *p.StatisticsEnabled
	}
	if p.ControlAccess != nil {
		if p.ExpectedControlAccess == nil || controlMode(*p.ExpectedControlAccess) != controlMode(st.ControlAccess) {
			return settingsConflict()
		}
		switch *p.ControlAccess {
		case "all", "promote", "creator", "restrict":
			st.ControlAccess = *p.ControlAccess
		default:
			return bad("控制权限模式无效")
		}
	}
	// A whole-list rules write is only valid against the rules it was based on.
	// This runs first and inside the store lock: on a mismatch nothing in the
	// request, rules or other fields, is written.
	if err := applyPolicy(st, p.Policy); err != nil {
		return err
	}
	if p.ModerationRules != nil {
		if p.ExpectedModerationRules == nil {
			return baselineRequired()
		}
		if !sameRules(st.ModerationRules, *p.ExpectedModerationRules) {
			return rulesConflict()
		}
	}
	if p.WelcomeEnabled != nil {
		st.WelcomeEnabled = *p.WelcomeEnabled
	}
	if p.WelcomeText != nil {
		if utf8.RuneCountInString(*p.WelcomeText) > 1000 {
			return bad("欢迎语太长")
		}
		st.WelcomeText = *p.WelcomeText
	}
	if p.WelcomeButtons != nil {
		fallbackLayout := st.WelcomeButtonLayout
		if p.WelcomeButtonLayout != nil && validWelcomeButtonLayout(*p.WelcomeButtonLayout) {
			fallbackLayout = *p.WelcomeButtonLayout
		}
		buttons, err := normalizeWelcomeButtons(*p.WelcomeButtons, fallbackLayout)
		if err != nil {
			return err
		}
		st.WelcomeButtons = buttons
	}
	if p.WelcomeButtonLayout != nil {
		if !validWelcomeButtonLayout(*p.WelcomeButtonLayout) {
			return bad("按钮布局只能是单列或双列")
		}
		st.WelcomeButtonLayout = *p.WelcomeButtonLayout
	}
	if p.VerifyEnabled != nil {
		st.VerifyEnabled = *p.VerifyEnabled
	}
	if p.VerifyType != nil {
		switch *p.VerifyType {
		case "image", "grid", "math", "qa", "turnstile", "arcade":
			st.VerifyType = *p.VerifyType
		default:
			return bad("不支持的验证类型")
		}
	}
	if p.VerifyTimeoutSec != nil {
		if *p.VerifyTimeoutSec < 1 || *p.VerifyTimeoutSec > 900 {
			return bad("验证超时需在 1 到 900 秒")
		}
		st.VerifyTimeoutSec = *p.VerifyTimeoutSec
	}
	if p.VerifyEntrySec != nil {
		if *p.VerifyEntrySec < 1 || *p.VerifyEntrySec > 900 {
			return bad("入口点击时限需在 1 到 900 秒")
		}
		st.VerifyEntrySec = *p.VerifyEntrySec
	}
	if p.VerifyFailAction != nil {
		if *p.VerifyFailAction != "kick" && *p.VerifyFailAction != "restrict" {
			return bad("失败处理只能是踢出或保持限制")
		}
		st.VerifyFailAction = *p.VerifyFailAction
	}
	if p.QAQuestion != nil {
		if utf8.RuneCountInString(*p.QAQuestion) > 200 {
			return bad("问题太长")
		}
		st.QAQuestion = strings.TrimSpace(*p.QAQuestion)
	}
	if p.QAAnswers != nil {
		st.QAAnswers = cleanList(*p.QAAnswers, 20, 64)
	}
	if p.KeywordEnabled != nil {
		st.KeywordEnabled = *p.KeywordEnabled
	}
	if p.Keywords != nil {
		st.Keywords = cleanList(*p.Keywords, 50, 64)
	}
	if p.AdEnabled != nil {
		st.AdEnabled = *p.AdEnabled
	}
	if p.NicknameEnabled != nil {
		st.NicknameEnabled = *p.NicknameEnabled
	}
	if p.BioEnabled != nil {
		st.BioEnabled = *p.BioEnabled
	}
	if p.RequireAvatar != nil {
		st.RequireAvatar = *p.RequireAvatar
	}
	if p.RequireUsername != nil {
		st.RequireUsername = *p.RequireUsername
	}
	if p.NicknameDirectOnly != nil {
		st.NicknameDirectOnly = *p.NicknameDirectOnly
	}
	if p.BioDirectOnly != nil {
		st.BioDirectOnly = *p.BioDirectOnly
	}
	if p.MessageCheckEnabled != nil {
		st.MessageCheckEnabled = *p.MessageCheckEnabled
	}
	if p.ModerationRules != nil {
		rules, err := normalizeRuleChanges(*p.ModerationRules, st.ModerationRules)
		if err != nil {
			return err
		}
		st.ModerationRules = rules
	}
	return nil
}

const maxWelcomeButtons = 8

func validWelcomeButtonLayout(layout string) bool {
	return layout == model.WelcomeButtonLayoutSingle || layout == model.WelcomeButtonLayoutDouble
}

func validWelcomeButtonURL(raw string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && parsed.Scheme == "https" && parsed.Host != "" && parsed.User == nil
}

func normalizeWelcomeButtons(in []model.WelcomeButton, fallbackLayout string) ([]model.WelcomeButton, error) {
	if len(in) > maxWelcomeButtons {
		return nil, bad("欢迎消息最多添加 8 个按钮")
	}
	out := make([]model.WelcomeButton, 0, len(in))
	for _, button := range in {
		button.Text = strings.TrimSpace(button.Text)
		button.URL = strings.TrimSpace(button.URL)
		button.Layout = welcomeButtonLayout(button.Layout, fallbackLayout)
		if button.Text == "" || utf8.RuneCountInString(button.Text) > 64 {
			return nil, bad("按钮文字不能为空且最多 64 个字符")
		}
		if len(button.URL) > 2048 || !validWelcomeButtonURL(button.URL) {
			return nil, bad("按钮链接必须是有效的 HTTPS 地址")
		}
		out = append(out, button)
	}
	return out, nil
}

func cleanList(in []string, maxItems, maxRunes int) []string {
	var out []string
	seen := map[string]bool{}
	for _, item := range in {
		item = strings.TrimSpace(item)
		if item == "" || seen[strings.ToLower(item)] {
			continue
		}
		if utf8.RuneCountInString(item) > maxRunes {
			rs := []rune(item)
			item = string(rs[:maxRunes])
		}
		seen[strings.ToLower(item)] = true
		out = append(out, item)
		if len(out) >= maxItems {
			break
		}
	}
	if out == nil {
		out = []string{}
	}
	return out
}

func (s *Service) Mute(ctx context.Context, actor, chatID, target int64, minutes int) error {
	return s.muteWithMessage(ctx, actor, chatID, target, minutes, 0)
}

func (s *Service) muteWithMessage(ctx context.Context, actor, chatID, target int64, minutes int, extraMsgID int) error {
	acc, err := s.Access(ctx, actor, chatID, "restrict")
	if err != nil {
		return err
	}
	s.revivalMu.Lock()
	if err := s.checkPunishTarget(ctx, acc, actor, target); err != nil {
		s.revivalMu.Unlock()
		return err
	}
	if err := s.invalidateRecovery(chatID, target); err != nil {
		s.revivalMu.Unlock()
		return err
	}
	var until int64
	detail := fmt.Sprintf("操作者 %d，永久", actor)
	if minutes > 0 {
		minutes = clampMuteMinutes(minutes)
		until = time.Now().Add(time.Duration(minutes) * time.Minute).Unix()
		detail = fmt.Sprintf("操作者 %d，%d 分钟", actor, minutes)
	}
	if err := s.applyMute(ctx, chatID, target, until); err != nil {
		s.revivalMu.Unlock()
		return err
	}
	s.revivalMu.Unlock()
	s.purgeMemberMessages(ctx, chatID, target, acc.Bot.Flags().CanDeleteMessages, extraMsgID)
	s.modlog(chatID, target, "mute", "punished_mute", detail)
	return nil
}

func (s *Service) Unmute(ctx context.Context, actor, chatID, target int64) error {
	acc, err := s.Access(ctx, actor, chatID, "restrict")
	if err != nil {
		return err
	}
	s.revivalMu.Lock()
	defer s.revivalMu.Unlock()
	if err := s.checkPunishTarget(ctx, acc, actor, target); err != nil {
		return err
	}
	st := s.store.Settings(chatID)
	if st.GroupClosed {
		return bad("群已关闭，不能解除单人限制，以免放宽全员关闭")
	}
	if err := s.releaseMute(ctx, chatID, target, st.MemberPerms, ""); err != nil {
		return err
	}
	if err := s.invalidateRecovery(chatID, target); err != nil {
		return err
	}
	s.modlog(chatID, target, "unmute", "allowed", fmt.Sprintf("操作者 %d", actor))
	return nil
}

func clampMuteMinutes(minutes int) int {
	if minutes <= 0 {
		return 60
	}
	if minutes > 40000 {
		return 40000
	}
	return minutes
}

func (s *Service) Kick(ctx context.Context, actor, chatID, target int64) error {
	return s.removeMemberWithMessage(ctx, actor, chatID, target, true, 0)
}

func (s *Service) Ban(ctx context.Context, actor, chatID, target int64) error {
	return s.removeMemberWithMessage(ctx, actor, chatID, target, false, 0)
}

func (s *Service) kickWithMessage(ctx context.Context, actor, chatID, target int64, extraMsgID int) error {
	return s.removeMemberWithMessage(ctx, actor, chatID, target, true, extraMsgID)
}

func (s *Service) banWithMessage(ctx context.Context, actor, chatID, target int64, extraMsgID int) error {
	return s.removeMemberWithMessage(ctx, actor, chatID, target, false, extraMsgID)
}

func (s *Service) removeMemberWithMessage(ctx context.Context, actor, chatID, target int64, allowRejoin bool, extraMsgID int) error {
	acc, err := s.Access(ctx, actor, chatID, "restrict")
	if err != nil {
		return err
	}
	s.revivalMu.Lock()
	if err := s.checkPunishTarget(ctx, acc, actor, target); err != nil {
		s.revivalMu.Unlock()
		return err
	}
	banned, err := s.removeMemberLocked(ctx, actor, chatID, target, allowRejoin)
	s.revivalMu.Unlock()
	if banned {
		s.purgeMemberMessages(ctx, chatID, target, acc.Bot.Flags().CanDeleteMessages, extraMsgID)
	}
	return err
}

// 调用者已复核目标身份和操作权限，并持有 revivalMu。
func (s *Service) removeCheckedMember(ctx context.Context, actor, chatID, target int64, allowRejoin bool) error {
	banned, err := s.removeMemberLocked(ctx, actor, chatID, target, allowRejoin)
	if banned {
		s.takeMemberMessageIDs(chatID, target)
	}
	return err
}

// 返回是否已成功执行 BanChatMember；调用方可在释放 revivalMu 后清理消息。
func (s *Service) removeMemberLocked(ctx context.Context, actor, chatID, target int64, allowRejoin bool) (bool, error) {
	if err := s.invalidateRecovery(chatID, target); err != nil {
		return false, err
	}
	if err := s.tg.BanChatMember(ctx, chatID, target); err != nil {
		if allowRejoin {
			return false, bad("踢出接口失败，没有改用其他处罚")
		}
		return false, bad("封禁失败，请检查机器人权限")
	}
	if !allowRejoin {
		s.modlog(chatID, target, "ban", "punished_ban", fmt.Sprintf("操作者 %d", actor))
		return true, nil
	}
	if err := s.tg.UnbanChatMember(ctx, chatID, target); err != nil {
		s.modlog(chatID, target, "kick", "punished_kick", "已封禁但解除封禁失败，对方暂时不能重新加入")
		return true, bad("已踢出，但解除封禁失败")
	}
	s.modlog(chatID, target, "kick", "punished_kick", fmt.Sprintf("操作者 %d", actor))
	return true, nil
}

func (s *Service) checkPunishTarget(ctx context.Context, acc Access, actor, target int64) error {
	if acc.Chat.IsChannel() {
		return denied("频道没有这项群功能")
	}
	if target == 0 {
		return bad("没有指定成员")
	}
	if target == actor {
		return bad("不能对自己执行")
	}
	if target == s.botIdentity().ID {
		return bad("不能对机器人执行")
	}
	tm, err := s.tg.GetChatMember(ctx, acc.Chat.ID, target)
	if err != nil {
		return denied("无法确认目标成员，未执行")
	}
	if tm.IsManager() {
		return denied("不能对管理员执行")
	}
	return nil
}

func (s *Service) SetGroupOpen(ctx context.Context, actor, chatID int64, open bool) error {
	acc, err := s.Access(ctx, actor, chatID, "perms")
	if err != nil {
		return err
	}
	if !acc.Chat.IsGroup() {
		return denied("频道不能开关群")
	}
	s.groupPermissionMu.Lock()
	defer s.groupPermissionMu.Unlock()
	if _, active := s.store.NightLock(chatID); active {
		return bad("请先停用夜间模式并等待本轮结束")
	}
	st := s.store.Settings(chatID)
	if open && !st.GroupClosed {
		return bad("群已经是开启状态")
	}
	if !open && st.GroupClosed {
		return bad("群已经关闭")
	}
	if _, err := s.store.UpdateSettings(chatID, func(current *model.Settings) error { current.GroupClosed = !open; return nil }); err != nil {
		return err
	}
	perms := st.MemberPerms
	outcome := "group_open"
	if !open {
		perms = model.ClosedPermissions()
		outcome = "group_closed"
	}
	if err := s.tg.SetChatPermissions(ctx, chatID, perms); err != nil {
		_, _ = s.store.UpdateSettings(chatID, func(current *model.Settings) error { current.GroupClosed = open; return nil })
		return bad("修改群权限失败，已保持原状态")
	}
	s.modlog(chatID, actor, "gate", outcome, "")
	return nil
}

func (s *Service) SetMemberPerms(ctx context.Context, actor, chatID int64, perms model.Permissions) error {
	acc, err := s.Access(ctx, actor, chatID, "perms")
	if err != nil {
		return err
	}
	if !acc.Chat.IsGroup() {
		return denied("频道不能设置群权限")
	}
	s.groupPermissionMu.Lock()
	defer s.groupPermissionMu.Unlock()
	if _, active := s.store.NightLock(chatID); active {
		return bad("请先停用夜间模式并等待本轮结束")
	}
	st := s.store.Settings(chatID)
	prev := st.MemberPerms
	if _, err := s.store.UpdateSettings(chatID, func(current *model.Settings) error { current.MemberPerms = perms; return nil }); err != nil {
		return err
	}
	if st.GroupClosed {
		s.modlog(chatID, actor, "perms", "saved", "群处于关闭，恢复开启时再生效")
		return nil
	}
	if err := s.tg.SetChatPermissions(ctx, chatID, perms); err != nil {
		_, _ = s.store.UpdateSettings(chatID, func(current *model.Settings) error { current.MemberPerms = prev; return nil })
		return bad("同步群权限失败")
	}
	s.modlog(chatID, actor, "perms", "applied", "")
	return nil
}

func (s *Service) Logs(ctx context.Context, actor, chatID int64) ([]model.ModLog, error) {
	if _, err := s.ChatDetail(ctx, actor, chatID); err != nil {
		return nil, err
	}
	return s.groupLogs(chatID), nil
}

// 群主查看历史记录时保留每项处理结果，隐藏已停用的模型诊断。原始日志保留在存储中。
func (s *Service) groupLogs(chatID int64) []model.ModLog {
	logs := s.store.Logs(chatID, 40)
	if s.aiAvailable() {
		return logs
	}
	for i := range logs {
		lines := strings.Split(logs[i].Detail, "\n")
		for n, line := range lines {
			if strings.Contains(line, "source=direct") {
				continue
			}
			for _, marker := range []string{"JEV ", "provider=", "模型判定垃圾广告"} {
				if prefix, _, found := strings.Cut(line, marker); found {
					lines[n] = prefix + "历史审核记录"
					break
				}
			}
		}
		logs[i].Detail = strings.Join(lines, "\n")
	}
	return logs
}

func (s *Service) Audits(ctx context.Context, actor, chatID int64) ([]model.Audit, error) {
	if _, err := s.ChatDetail(ctx, actor, chatID); err != nil {
		return nil, err
	}
	return s.store.Audits(chatID, 40), nil
}
