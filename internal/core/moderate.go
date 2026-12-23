package core

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"qunguan/internal/jev"
	"qunguan/internal/model"
	"qunguan/internal/ruleengine"
	"qunguan/internal/tg"
)

func (s *Service) modlog(chatID, userID int64, kind, outcome, detail string) {
	if err := s.store.AddLog(chatID, userID, kind, outcome, detail); err != nil {
		slog.Error("modlog", "err", err)
	}
	slog.Info("moderation", "chat", chatID, "user", userID, "kind", kind, "outcome", outcome, "detail", detail)
}

func judgmentDetail(res jev.Result) string {
	return fmt.Sprintf("provider=%s live_model=%t action=%s reason=%s elapsed_ms=%d",
		res.Provider, res.LiveModel, res.Action, res.Reason, res.Elapsed.Milliseconds())
}

// 进群检查只读原有的进群开关，实际执行了处罚才中止后续验证。
func (s *Service) judgeProfile(ctx context.Context, chat model.Chat, user tg.User) bool {
	st := s.store.Settings(chat.ID)
	punished := false
	if st.NicknameEnabled {
		name := trim(user.FirstName + " " + user.LastName)
		if name == "" {
			s.modlog(chat.ID, user.ID, "nickname", "skipped_missing", "没有可判断的昵称")
		} else {
			switch s.applyProfile(ctx, st, chat, user.ID, "nickname", name) {
			case "kick", "ban":
				return true
			case "mute":
				punished = true
			}
		}
	}
	if st.BioEnabled {
		bio, ok := s.obtainBio(ctx, user.ID)
		if !ok {
			s.modlog(chat.ID, user.ID, "bio", "skipped_missing", "简介不可得，不处罚")
		} else {
			switch s.applyProfile(ctx, st, chat, user.ID, "bio", bio) {
			case "kick", "ban":
				return true
			case "mute":
				punished = true
			}
		}
	}
	return punished
}

func (s *Service) obtainBio(ctx context.Context, userID int64) (string, bool) {
	ch, err := s.tg.GetChat(ctx, userID)
	if err != nil {
		return "", false
	}
	bio := trim(ch.Bio)
	if bio == "" {
		return "", false
	}
	return bio, true
}

// 资料审核只给出结论。入群申请和已入群成员分别决定后续操作。
func reviewPolicy(keywords []string, rules []model.ModerationRule) jev.Policy {
	p := jev.Policy{Keywords: slices.Clone(keywords)}
	for _, rule := range rules {
		if rule.Kind == "prompt" {
			p.Prompts = append(p.Prompts, jev.Prompt{ID: rule.ID, Instruction: rule.Pattern})
		} else {
			p.Keywords = append(p.Keywords, rule.Pattern)
		}
	}
	return p
}

// 只接受本次实际提交的提示词编号。命中多条时按规则列表顺序选取第一条。
func promptMatch(rules []model.ModerationRule, res jev.Result) *model.ModerationRule {
	if !res.OK || !res.LiveModel || !validRuleChoice(res.Action, "mute", "kick", "delete", "ban", "violation") {
		return nil
	}
	for i, r := range rules {
		if r.Kind == "prompt" && r.ID != "" && slices.Contains(res.Matched, r.ID) {
			return &rules[i]
		}
	}
	return nil
}

func ruleVerdict(st model.Settings, kind string, rule model.ModerationRule) verdict {
	if !rule.OwnAction {
		return verdictFor(st, kind, rule.Action)
	}
	v := verdict{action: rule.Action}
	if p, ok := configuredPenalty(st, kind); ok && p.action == "mute" && v.action == "mute" {
		v.minutes = p.minutes
	}
	return v
}

type profileResult struct {
	action string
	detail string
	rule   *model.ModerationRule
}

func judgmentError(err error) string {
	reason := "JEV 请求失败或响应无效，判断不确定"
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		reason = "JEV 请求超时，判断不确定"
	case strings.Contains(err.Error(), "未配置"):
		reason = "JEV 尚未配置，判断不确定"
	}
	var ce *jev.CallError
	if errors.As(err, &ce) {
		return fmt.Sprintf("%s provider=%s live_model=%t elapsed_ms=%d", reason, ce.Provider, ce.LiveModel, ce.Elapsed.Milliseconds())
	}
	return reason
}

func (s *Service) evaluateProfile(ctx context.Context, st model.Settings, chatID, userID int64, kind, text string, directOnly bool) profileResult {
	match := ruleengine.New(st.ModerationRules).Match(text, kind)
	if rule := match.Matched; rule != nil {
		if rule.Action == "delete" {
			return profileResult{action: "not_applicable", detail: "旧规则仅删除消息，资料不适用 · rule_id=" + rule.ID}
		}
		return profileResult{rule.Action, fmt.Sprintf("命中%s「%s」 rule_id=%s source=direct", ruleKindLabel(rule.Kind), rule.Pattern, rule.ID), rule}
	}
	if directOnly {
		return profileResult{action: "allow", detail: "仅直接规则 · 未命中"}
	}
	if !s.aiAvailable() {
		return profileResult{detail: "直接规则未命中"}
	}
	policy := reviewPolicy(st.Keywords, match.ReviewRules)
	res, err := s.judgeContent(ctx, jev.Request{
		Kind: kind, Text: text, ChatID: chatID, UserID: userID,
		Policy: policy,
	})
	if err != nil {
		return profileResult{detail: judgmentError(err)}
	}
	detail := "JEV · " + judgmentDetail(res)
	if rule := promptMatch(match.ReviewRules, res); rule != nil {
		return profileResult{rule.Action, detail + " · AI 提示词 rule_id=" + rule.ID, rule}
	}
	if len(policy.Prompts) > 0 && !validRuleChoice(res.Action, "allow", "none", "no_action") {
		return profileResult{detail: "JEV 没有返回有效的提示词编号，跳过处罚"}
	}
	switch res.Action {
	case "allow", "none", "no_action":
		return profileResult{action: "allow", detail: detail}
	case "delete", "mute", "kick":
		return profileResult{action: res.Action, detail: detail}
	default:
		return profileResult{detail: "JEV 未返回有效结论，判断不确定"}
	}
}

func (s *Service) applyProfile(ctx context.Context, st model.Settings, chat model.Chat, userID int64, kind, text string) string {
	v, detail := s.profileVerdict(ctx, st, chat.ID, userID, kind, text, st.ProfileReview)
	if v.action == "" {
		return ""
	}
	result := s.penalize(ctx, chat, userID, 0, v, detail)
	if result != "" {
		s.ruleNotice(ctx, chat.ID, userID, result)
	}
	return result
}

// 进群和发言共享单项判定，资料本身没有可删除的消息。
func (s *Service) profileVerdict(ctx context.Context, st model.Settings, chatID, userID int64, kind, text string, review model.ProfileReview) (verdict, string) {
	if text == "" {
		s.modlog(chatID, userID, kind, "skipped_missing", ruleScopeLabel(kind)+"不可得，跳过该项")
		return verdict{}, ""
	}
	result := s.evaluateProfile(ctx, st, chatID, userID, kind, text, review.DirectOnly(kind))
	switch result.action {
	case "not_applicable":
		s.modlog(chatID, userID, kind, "skipped_not_applicable", result.detail)
	case "":
		s.modlog(chatID, userID, kind, "skipped_unavailable", result.detail)
	case "allow":
		s.modlog(chatID, userID, kind, "allowed", result.detail)
	default:
		v := verdictFor(st, kind, result.action)
		if result.rule != nil {
			v = ruleVerdict(st, kind, *result.rule)
		}
		if v.action != "delete" {
			return v, ruleScopeLabel(kind) + " · " + result.detail
		}
		s.modlog(chatID, userID, kind, "skipped_not_applicable", "资料检查没有可删除的消息。"+result.detail)
	}
	return verdict{}, ""
}

// 资料条件独立判断，单次发言只执行一次本模块配置的处置。
func (s *Service) checkSpeaker(ctx context.Context, m *tg.Message, st model.Settings) bool {
	missing := s.extraSpeechMissing(ctx, m, st.SpeechChecks)
	if st.RequireAvatar {
		api, ok := s.tg.(tg.ProfilePhotoAPI)
		if !ok {
			s.modlog(m.Chat.ID, m.From.ID, "message", "skipped_unavailable", "客户端无法查询头像")
		} else if hasPhoto, err := api.HasProfilePhoto(ctx, m.From.ID); err != nil {
			s.modlog(m.Chat.ID, m.From.ID, "message", "skipped_unavailable", "头像查询失败，无法确认头像")
		} else if !hasPhoto {
			missing = append(missing, "头像")
		}
	}
	if st.RequireUsername && trim(m.From.Username) == "" {
		missing = append(missing, "Telegram 用户名")
	}
	if len(missing) == 0 {
		return false
	}
	detail := "发言要求未满足，请设置" + strings.Join(missing, "和") + "。"
	s.modlog(m.Chat.ID, m.From.ID, "message", "requirements_missing", detail)
	s.sendModerationNotice(ctx, m.Chat.ID, mention(*m.From)+" "+detail, st.SpeechChecks.ReminderDeleteSec)
	v, configured := configuredPenalty(st, model.PenaltyMessage)
	if !configured {
		return false
	}
	chat, ok := s.store.Chat(m.Chat.ID)
	if ok && !chat.Removed {
		s.penalize(ctx, chat, m.From.ID, m.MessageID, v, detail)
	}
	return true
}

// 资料命中不删除发言。若消息本身也违规，沿用消息的删除和处罚路径。
func (s *Service) moderateMessage(ctx context.Context, st model.Settings, m *tg.Message, userID int64, text string) bool {
	stored, ok := s.store.Chat(m.Chat.ID)
	if !ok || stored.Removed {
		return false
	}
	var best verdict
	var detail string
	if text != "" {
		best, detail = s.messageVerdict(ctx, st, stored, userID, text)
	}
	messageID := m.MessageID
	if stored.IsGroup() && st.MessageCheckEnabled && m.From != nil {
		if best.action == "" {
			messageID = 0
		}
		check := func(kind, text string) {
			v, reason := s.profileVerdict(ctx, st, stored.ID, userID, kind, text, st.SpeechChecks.ProfileReview)
			if v.stricter(best) {
				best, detail = v, reason
			}
		}
		if st.SpeechChecks.CheckNickname {
			check("nickname", trim(m.From.FirstName+" "+m.From.LastName))
		}
		if st.SpeechChecks.CheckBio {
			bio, _ := s.obtainBio(ctx, userID)
			check("bio", bio)
		}
	}
	if best.action == "" {
		return true
	}
	if stored.IsChannel() && best.action != "delete" {
		s.modlog(stored.ID, userID, "channel", "skipped_not_applicable", "频道不执行禁言或踢出。"+detail)
		return false
	}
	s.executeVerdict(ctx, stored, userID, messageID, best, detail)
	return false
}

func (s *Service) messageVerdict(ctx context.Context, st model.Settings, chat model.Chat, userID int64, text string) (verdict, string) {
	var result ruleengine.MatchResult
	if st.MessageCheckEnabled && messageMode(st) != checkOff || chat.IsChannel() {
		result = ruleengine.New(st.ModerationRules).Match(text, "message")
	}
	if result.Matched != nil {
		v := ruleVerdict(st, model.PenaltyMessage, *result.Matched)
		action := v.action
		detail := fmt.Sprintf("命中%s「%s」 rule_id=%s source=direct", ruleKindLabel(result.Matched.Kind), result.Matched.Pattern, result.RuleID)
		if action == "allow" {
			s.modlog(chat.ID, userID, "rule_match", "allowed", detail)
			return verdict{}, ""
		}
		s.modlog(chat.ID, userID, "rule_match", "verdict_"+action, detail)

		return v, detail
	}

	if !s.aiAvailable() {
		return verdict{}, ""
	}
	// 同一条消息的复核规则与发言检查共用一次模型请求。
	type job struct {
		kind   string
		policy jev.Policy
	}
	var jobs []job
	if st.KeywordEnabled {
		if len(st.Keywords) == 0 {
			s.modlog(chat.ID, userID, "keyword", "skipped_missing", "没有关键词表，不处罚")
		} else {
			jobs = append(jobs, job{kind: "keyword", policy: jev.Policy{Keywords: st.Keywords}})
		}
	}
	if st.AdEnabled {
		jobs = append(jobs, job{kind: "ad"})
	}
	if st.MessageCheckEnabled && chat.IsGroup() && messageMode(st) == checkJEV || chat.IsChannel() && result.NeedsReview {
		policy := reviewPolicy(nil, result.ReviewRules)
		jobs = append(jobs, job{kind: "mute_decision", policy: policy})
	}

	var best verdict
	bestDetail := ""
	for _, j := range jobs {
		res, err := s.judgeContent(ctx, jev.Request{
			Kind: j.kind, Text: text, ChatID: chat.ID, UserID: userID, Policy: j.policy,
		})
		if err != nil {
			s.modlog(chat.ID, userID, j.kind, "skipped_unavailable", judgmentError(err))
			continue
		}
		detail := judgmentDetail(res)
		if len(j.policy.Prompts) > 0 && !validRuleChoice(res.Action, "allow", "none", "no_action") {
			rule := promptMatch(result.ReviewRules, res)
			if rule == nil {
				s.modlog(chat.ID, userID, j.kind, "skipped_unavailable", "JEV 没有返回有效的提示词编号，跳过处罚")
				continue
			}
			detail += " source=prompt rule_id=" + rule.ID
			v := ruleVerdict(st, j.kind, *rule)
			s.modlog(chat.ID, userID, j.kind, "verdict_"+v.action, detail)
			if v.stricter(best) {
				best, bestDetail = v, detail
			}
			continue
		}
		switch res.Action {
		case "allow", "none", "no_action":
			s.modlog(chat.ID, userID, j.kind, "allowed", detail)
		case "delete", "mute", "kick":
			s.modlog(chat.ID, userID, j.kind, "verdict_"+res.Action, detail+" source=semantic_review")
			if v := verdictFor(st, j.kind, res.Action); v.stricter(best) {
				best = v
				bestDetail = detail + " source=semantic_review"
			}
		default:
			s.modlog(chat.ID, userID, j.kind, "skipped_unavailable", detail)
		}
	}

	return best, bestDetail
}

func (s *Service) executeVerdict(ctx context.Context, chat model.Chat, userID int64, messageID int, v verdict, detail string) {
	action := v.action
	identity := s.botIdentity()
	bot, err := s.tg.GetChatMember(ctx, chat.ID, identity.ID)
	if err != nil {
		s.modlog(chat.ID, userID, action, "skipped_unavailable", "无法确认机器人权限，不处罚。"+detail)
		return
	}
	switch action {
	case "delete":
		if !bot.Flags().CanDeleteMessages {
			s.modlog(chat.ID, userID, action, "skipped_no_bot_permission", detail)
			return
		}
		if err := s.tg.DeleteMessage(ctx, chat.ID, messageID); err != nil {
			s.modlog(chat.ID, userID, action, "skipped_api", err.Error())
			return
		}
		s.modlog(chat.ID, userID, action, "punished_delete", detail)
		if chat.IsGroup() && !strings.HasPrefix(detail, "反垃圾：") {
			s.ruleNotice(ctx, chat.ID, userID, "delete")
		}
	case "mute", "kick", "ban":
		result := s.penalize(ctx, chat, userID, messageID, v, detail)
		if result != "" && !strings.HasPrefix(detail, "反垃圾：") {
			s.ruleNotice(ctx, chat.ID, userID, result)
		}
	}
}

// penalize applies a mute, kick or ban with the same target, permission, and
// recovery rules as an admin action. It does not invent an admin identity:
// the bot's own live membership is the only permission checked. It returns the
// action that was actually carried out ("" when nothing was done), so a refused
// or failed call is never reported as a punishment.
func (s *Service) penalize(ctx context.Context, chat model.Chat, userID int64, messageID int, v verdict, detail string) string {
	action := v.action
	if chat.IsChannel() || !chat.IsGroup() {
		s.modlog(chat.ID, userID, action, "skipped_not_applicable", detail)
		return ""
	}
	if err := s.guardAutoTarget(ctx, chat, userID); err != nil {
		s.modlog(chat.ID, userID, action, "skipped_unavailable", err.Error())
		return ""
	}
	identity := s.botIdentity()
	bot, err := s.tg.GetChatMember(ctx, chat.ID, identity.ID)
	if err != nil {
		s.modlog(chat.ID, userID, action, "skipped_unavailable", "无法确认机器人权限，不处罚。"+detail)
		return ""
	}
	result := s.penalizeWithBotResult(ctx, chat, userID, messageID, v, detail, bot)
	if result.action == "ban" {
		st := s.store.Settings(chat.ID)
		s.notifyBanWith(ctx, chat.ID, userID, publicBanReason(detail), st.Cleanup.Rules, "")
	}
	return result.action
}

type ratePenaltyResult struct {
	action  string
	message string
	partial bool
}

// 限速已在同一处置中核验过目标与机器人身份，复用机器人权限结果，避免重复查询。
func (s *Service) penalizeWithBotResult(ctx context.Context, chat model.Chat, userID int64, messageID int, v verdict, detail string, bot tg.ChatMember) ratePenaltyResult {
	action := v.action
	if chat.IsChannel() || !chat.IsGroup() {
		s.modlog(chat.ID, userID, action, "skipped_not_applicable", detail)
		return ratePenaltyResult{message: "群内限速处罚不适用"}
	}
	if !bot.Flags().CanRestrictMembers {
		s.modlog(chat.ID, userID, action, "skipped_no_bot_permission", detail)
		return ratePenaltyResult{message: "机器人缺少限制成员权限，附加处罚未执行"}
	}
	// 普通审核和限速都通过此处写入处罚，与复活解限互斥。
	s.revivalMu.Lock()
	defer s.revivalMu.Unlock()
	if err := s.invalidateRecovery(chat.ID, userID); err != nil {
		s.modlog(chat.ID, userID, action, "save_failed", "无法记录处罚来源")
		return ratePenaltyResult{message: "处罚来源保存失败"}
	}
	switch action {
	case "mute", "permanent":
		// 永久禁言必须显式指定，普通审核的零分钟仍沿用默认时长。
		var until int64
		duration := "永久"
		if action == "mute" {
			minutes := clampMuteMinutes(v.minutes)
			until = time.Now().Add(time.Duration(minutes) * time.Minute).Unix()
			duration = fmt.Sprintf("%d 分钟", minutes)
		}
		action = "mute"
		if err := s.applyMute(ctx, chat.ID, userID, until); err != nil {
			s.modlog(chat.ID, userID, action, "skipped_api", "禁言接口失败，没有改用其他处罚")
			return ratePenaltyResult{message: "禁言失败"}
		}
		if bot.Flags().CanDeleteMessages && messageID != 0 {
			_ = s.tg.DeleteMessage(ctx, chat.ID, messageID)
		}
		s.modlog(chat.ID, userID, action, "punished_mute", duration+"。"+detail)
		return ratePenaltyResult{action: "mute", message: "已禁言 " + duration}
	case "kick":
		if err := s.tg.BanChatMember(ctx, chat.ID, userID); err != nil {
			s.modlog(chat.ID, userID, action, "skipped_api", "踢出接口失败，没有改用其他处罚")
			return ratePenaltyResult{message: "踢出失败"}
		}
		if err := s.tg.UnbanChatMember(ctx, chat.ID, userID); err != nil {
			s.modlog(chat.ID, userID, action, "punished_kick", "已封禁但解除封禁失败，对方暂时不能重新加入。"+detail)
			return ratePenaltyResult{action: "kick", message: "已封禁，但解除封禁失败，暂时不能重新加入", partial: true}
		}
		if bot.Flags().CanDeleteMessages && messageID != 0 {
			_ = s.tg.DeleteMessage(ctx, chat.ID, messageID)
		}
		s.modlog(chat.ID, userID, action, "punished_kick", detail)
		return ratePenaltyResult{action: "kick", message: "已踢出，可重新加入"}
	case "ban":
		// No unban: the member cannot come back until an admin lifts the ban.
		if err := s.tg.BanChatMember(ctx, chat.ID, userID); err != nil {
			s.modlog(chat.ID, userID, action, "skipped_api", "封禁接口失败，没有改用其他处罚")
			return ratePenaltyResult{message: "封禁失败"}
		}
		if bot.Flags().CanDeleteMessages && messageID != 0 {
			_ = s.tg.DeleteMessage(ctx, chat.ID, messageID)
		}
		s.modlog(chat.ID, userID, action, "punished_ban", detail)
		return ratePenaltyResult{action: "ban", message: "已封禁"}
	default:
		return ratePenaltyResult{message: "限速处置无效"}
	}
}

func (s *Service) guardAutoTarget(ctx context.Context, chat model.Chat, target int64) error {
	if target == 0 {
		return bad("没有指定成员")
	}
	if target == s.botIdentity().ID {
		return bad("不能对机器人执行")
	}
	tm, err := s.tg.GetChatMember(ctx, chat.ID, target)
	if err != nil {
		return denied("无法确认目标成员，未执行")
	}
	if tm.IsManager() {
		return denied("不能对管理员执行")
	}
	return nil
}

func containsIgnoreCase(text, substr string) bool {
	tl := len(text)
	sl := len(substr)
	if sl > tl {
		return false
	}
	for i := 0; i <= tl-sl; i++ {
		match := true
		for j := 0; j < sl; j++ {
			tc := text[i+j]
			sc := substr[j]
			if tc >= 'A' && tc <= 'Z' {
				tc = tc + 32
			}
			if sc >= 'A' && sc <= 'Z' {
				sc = sc + 32
			}
			if tc != sc {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}
