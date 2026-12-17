package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

// Private-chat maintenance of a group's moderation rules.
//
// Callback data (all under 64 bytes, ':' separated):
//
//	mr:v:<chat>:<ruleID>            show one rule
//	mr:add:<chat>:<scope>                   start adding a rule
//	mr:ed:<chat>:<ruleID>           start editing a rule
//	mr:del:<chat>:<ruleID>          start deleting a rule (asks again)
//	mr:keep|cancel|confirm|dy:<chat>:<session>
//	mr:mk|ma:<chat>:<session>:<value>
//
// Rules are addressed by their stable ID, never by list position. Every wizard
// button carries the session token stored in the user's panel. Starting another
// wizard, cancelling, leaving the page (any non-"mr:" button, /start) or
// finishing clears the token, so older buttons are refused.
const (
	ruleDraftTTL  = 30 * time.Minute
	ruleListLimit = 30
)

func newRuleSession() string {
	b := make([]byte, 4)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%08x", time.Now().UnixNano()&0xffffffff)
	}
	return hex.EncodeToString(b)
}

func resetRuleState(p *model.Panel) {
	p.RuleOp = ""
	p.RuleChat = 0
	p.RuleSession = ""
	p.RulePromptID = 0
	p.RuleID = ""
	p.RuleStep = ""
	p.RuleExpiresAt = time.Time{}
	p.RuleDraft = nil
	p.RuleOrig = nil
}

func hasRuleState(p model.Panel) bool {
	return p.RuleOp != "" || p.RuleSession != "" || p.RuleStep != "" || p.RuleDraft != nil || p.RuleOrig != nil
}

// clearRuleState ends any open rule wizard of the user. It writes only when
// there is something to clear.
func (s *Service) clearRuleState(userID int64) {
	p, ok := s.store.Panel(userID)
	if !ok || !hasRuleState(p) {
		return
	}
	_ = s.store.UpdatePanel(userID, func(p *model.Panel) error {
		resetRuleState(p)
		return nil
	})
}

func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return string([]rune(s)[:n]) + "…"
}

func ruleKindLabel(k string) string {
	switch k {
	case "keyword":
		return "关键词"
	case "domain":
		return "域名"
	}
	return k
}

func ruleScopeLabel(sc string) string {
	switch sc {
	case "message":
		return "消息内容"
	case "nickname":
		return "用户昵称"
	case "bio":
		return "个人简介"
	}
	return sc
}

func ruleActionLabel(r model.ModerationRule) string {
	if r.Mode == "review" {
		return "交给模型审核"
	}
	switch r.Action {
	case "allow":
		return "明确放行"
	case "delete":
		return "删除消息"
	case "mute":
		return "禁言"
	case "kick":
		return "踢出"
	}
	return r.Action
}

func findRule(rules []model.ModerationRule, id string) (int, bool) {
	for i, r := range rules {
		if r.ID == id {
			return i, true
		}
	}
	return -1, false
}

func oneEach(items ...tg.InlineButton) *tg.InlineKeyboard {
	rows := make([][]tg.InlineButton, 0, len(items))
	for _, b := range items {
		rows = append(rows, []tg.InlineButton{b})
	}
	return &tg.InlineKeyboard{InlineKeyboard: rows}
}

// 每个功能只展示自己的规则，修改仍按稳定 ID 在整组规则上合并。
func (s *Service) renderRulesScreen(head, id string, st model.Settings, scope string) (string, *tg.InlineKeyboard) {
	back := btn("↩️ 返回", "nav:"+id+":"+penaltyPages[scope])
	var rules []model.ModerationRule
	for _, r := range st.ModerationRules {
		if r.Scope == scope {
			rules = append(rules, r)
		}
	}
	var b strings.Builder
	b.WriteString(head)
	b.WriteString(fmt.Sprintf("\n\n%s规则（%d）", ruleScopeLabel(scope), len(rules)))
	var items []tg.InlineButton
	for i, r := range rules {
		if i >= ruleListLimit {
			b.WriteString(fmt.Sprintf("\n仅显示前 %d 条，其余请在管理页处理。", ruleListLimit))
			break
		}
		n := fmt.Sprintf("%d", i+1)
		if r.Disabled {
			n = "已停用 " + n
		}
		b.WriteString("\n" + n + ". " + ruleKindLabel(r.Kind) + " · " + ruleScopeLabel(r.Scope) + " · " + ruleActionLabel(r) + "：" + esc(clip(r.Pattern, 40)))
		items = append(items, btn("📋 "+n+". "+ruleKindLabel(r.Kind)+" "+clip(r.Pattern, 12), "mr:v:"+id+":"+r.ID))
	}
	items = append(items, btn("➕ 新增规则", "mr:add:"+id+":"+scope), back)
	return b.String(), oneEach(items...)
}

func (s *Service) chatTitle(chatID int64) string {
	if c, ok := s.store.Chat(chatID); ok && c.Title != "" {
		return c.Title
	}
	return itoa(chatID)
}

// managerAccess requires a live, non read-only manager of the chat.
func (s *Service) managerAccess(ctx context.Context, uid, chatID int64) error {
	acc, err := s.Access(ctx, uid, chatID, "view")
	if err != nil {
		return err
	}
	if acc.ReadOnly || !acc.Member.IsManager() {
		return denied("你已没有该聊天的管理权限")
	}
	return nil
}

func ruleDetailText(title string, r model.ModerationRule) string {
	mode := "直接处理"
	if r.Mode == "review" {
		mode = "审核（交给模型判断）"
	}
	return "<b>" + esc(title) + "</b>\n\n规则详情\n内容：" + esc(r.Pattern) +
		"\n类型：" + ruleKindLabel(r.Kind) + "\n范围：" + ruleScopeLabel(r.Scope) +
		"\n启用：" + onOff(!r.Disabled) + "\n方式：" + mode + "\n动作：" + ruleActionLabel(r)
}

// ruleWizardView renders the screen for the panel's current wizard step.
func ruleWizardView(title string, p model.Panel) (string, *tg.InlineKeyboard) {
	id := itoa(p.RuleChat)
	pre := "mr:%s:" + id + ":" + p.RuleSession
	cancel := btn("❌ 取消", fmt.Sprintf(pre, "cancel"))
	head := "<b>" + esc(title) + "</b>\n\n"
	d := p.RuleDraft
	if d == nil {
		d = &model.ModerationRule{}
	}
	switch p.RuleStep {
	case "pattern":
		if p.RuleOp == "edit" && p.RuleOrig != nil {
			return head + "编辑规则。当前内容：" + esc(p.RuleOrig.Pattern) + "\n请回复这条消息，输入新的词或域名。",
				oneEach(btn("⏭️ 保持当前内容", fmt.Sprintf(pre, "keep")), cancel)
		}
		return head + "新增规则。请回复这条消息，输入规则的词或域名。", oneEach(cancel)
	case "kind":
		return head + "请选择规则类型：", oneEach(
			btn("🔤 关键词", fmt.Sprintf(pre, "mk")+":keyword"),
			btn("🌐 域名", fmt.Sprintf(pre, "mk")+":domain"),
			cancel)
	case "action":
		choices := []tg.InlineButton{
			btn("✅ 明确放行", fmt.Sprintf(pre, "ma")+":allow"),
			btn("🔍 JEV 复核", fmt.Sprintf(pre, "ma")+":review"),
			btn("🔇 禁言", fmt.Sprintf(pre, "ma")+":mute"),
			btn("🚫 踢出", fmt.Sprintf(pre, "ma")+":kick"),
		}
		if d.Scope == "message" {
			choices = append(choices, btn("🗑️ 删除消息", fmt.Sprintf(pre, "ma")+":delete"))
		}
		return head + ruleScopeLabel(d.Scope) + "规则。请选择处理动作。已配置模块处置时，违规按该模块的选择执行。", oneEach(append(choices, cancel)...)
	case "confirm":
		title := "确认提交规则"
		if p.RuleOp == "edit" {
			title = "确认提交规则（修改）"
		}
		return head + title + "\n类型：" + ruleKindLabel(d.Kind) + "\n模式：" + esc(d.Pattern) +
				"\n范围：" + ruleScopeLabel(d.Scope) + "\n动作：" + ruleActionLabel(*d),
			oneEach(btn("✅ 确认提交", fmt.Sprintf(pre, "confirm")), cancel)
	case "delete":
		r := model.ModerationRule{}
		if p.RuleOrig != nil {
			r = *p.RuleOrig
		}
		return head + "确认删除这条规则？删除后不能恢复。\n内容：" + esc(r.Pattern) +
				"\n类型：" + ruleKindLabel(r.Kind) + "\n范围：" + ruleScopeLabel(r.Scope) + "\n动作：" + ruleActionLabel(r),
			oneEach(btn("🗑️ 确认删除", fmt.Sprintf(pre, "dy")), cancel)
	}
	return head + "编辑已结束。", oneEach(btn("↩️ 返回", "home:"+id))
}

func (s *Service) cbModerateRule(ctx context.Context, q *tg.CallbackQuery, privateID int64, mid int, rest string) error {
	f := strings.Split(rest, ":")
	if len(f) < 2 || len(f) > 4 {
		return bad("规则按钮无效")
	}
	chatID, err := parseChatID(f[1])
	if err != nil {
		return bad("聊天无效")
	}
	arg, val := "", ""
	if len(f) > 2 {
		arg = f[2]
	}
	if len(f) > 3 {
		val = f[3]
	}
	uid := q.From.ID
	switch f[0] {
	case "v":
		return s.showRuleDetail(ctx, uid, privateID, mid, chatID, arg)
	case "add":
		return s.startRule(ctx, uid, privateID, mid, chatID, "add", arg)
	case "on", "off":
		return s.setRuleEnabled(ctx, q, privateID, mid, chatID, arg, f[0] == "on")
	case "ed":
		return s.startRule(ctx, uid, privateID, mid, chatID, "edit", arg)
	case "del":
		return s.startRule(ctx, uid, privateID, mid, chatID, "delete", arg)
	case "keep", "mk", "ma", "confirm", "dy", "cancel":
		return s.ruleStep(ctx, uid, privateID, mid, chatID, f[0], arg, val)
	default:
		return bad("按钮已失效")
	}
}

func (s *Service) showRuleDetail(ctx context.Context, uid, privateID int64, mid int, chatID int64, ruleID string) error {
	if err := s.managerAccess(ctx, uid, chatID); err != nil {
		return err
	}
	rules := s.store.Settings(chatID).ModerationRules
	i, ok := findRule(rules, ruleID)
	if !ok {
		return bad("规则不存在或已被删除")
	}
	r := rules[i]
	id := itoa(chatID)
	switchAction, label := "off", "⏸ 停用"
	if r.Disabled {
		switchAction, label = "on", "▶️ 启用"
	}
	items := []tg.InlineButton{
		btn("✏️ 编辑", "mr:ed:"+id+":"+r.ID),
		btn(label, "mr:"+switchAction+":"+id+":"+r.ID),
	}
	items = append(items, btn("🗑️ 删除", "mr:del:"+id+":"+r.ID), btn("↩️ 返回规则列表", "nav:"+id+":rules-"+r.Scope))
	s.present(ctx, uid, privateID, mid, ruleDetailText(s.chatTitle(chatID), r), oneEach(items...), chatID)
	return nil
}

func (s *Service) setRuleEnabled(ctx context.Context, q *tg.CallbackQuery, privateID int64, mid int, chatID int64, ruleID string, enabled bool) error {
	if err := s.policyTarget(q, privateID, mid, chatID); err != nil {
		return err
	}
	current := s.store.Settings(chatID).ModerationRules
	i, ok := findRule(current, ruleID)
	if !ok {
		return bad("规则已删除，请重新打开")
	}
	next := append([]model.ModerationRule(nil), current...)
	next[i].Disabled = !enabled
	_, err := s.PatchSettings(ctx, q.From.ID, chatID, SettingsPatch{ModerationRules: &next, ExpectedModerationRules: &current})
	if err != nil {
		return err
	}
	return s.showRuleDetail(ctx, q.From.ID, privateID, mid, chatID, ruleID)
}

// startRule opens a wizard for add, edit or delete after a live permission check.
func (s *Service) startRule(ctx context.Context, uid, privateID int64, mid int, chatID int64, op, ruleID string) error {
	acc, err := s.Access(ctx, uid, chatID, "settings")
	if err != nil {
		return err
	}
	if acc.Chat.IsChannel() {
		return denied("频道没有这项群功能")
	}
	rules := s.store.Settings(chatID).ModerationRules
	var draft, orig *model.ModerationRule
	switch op {
	case "add":
		if len(rules) >= maxModerationRules {
			return bad("规则数量已达上限")
		}
		if !validRuleChoice(ruleID, "nickname", "bio", "message") {
			return bad("请从对应功能打开规则列表")
		}
		draft = &model.ModerationRule{Scope: ruleID}
		ruleID = ""
	default:
		i, ok := findRule(rules, ruleID)
		if !ok {
			return bad("规则不存在或已被删除")
		}
		o := rules[i]
		orig = &o
		if op == "edit" {
			d := rules[i]
			draft = &d
		}
	}
	step := "pattern"
	if op == "delete" {
		step = "delete"
	}
	sess := newRuleSession()
	var cur model.Panel
	if err := s.store.UpdatePanel(uid, func(p *model.Panel) error {
		resetRuleState(p)
		p.MessageID = mid
		p.SelectedChat = chatID
		p.RuleOp, p.RuleChat, p.RuleSession, p.RuleID, p.RuleStep = op, chatID, sess, ruleID, step
		p.RuleExpiresAt = time.Now().Add(ruleDraftTTL)
		p.RuleDraft, p.RuleOrig = draft, orig
		cur = *p
		return nil
	}); err != nil {
		return err
	}
	text, kb := ruleWizardView(s.chatTitle(chatID), cur)
	if step == "delete" {
		// No text is expected here, so the confirm page replaces the page in place.
		s.present(ctx, uid, privateID, mid, text, kb, chatID)
		return nil
	}
	// The step that waits for text gets a brand-new prompt message for every
	// wizard. Telegram replies only carry a message ID, so a reply can only be
	// matched to this wizard if no other wizard ever used the same message.
	msg, err := s.tg.SendMessage(ctx, privateID, text, kb)
	if err != nil {
		s.endRuleIf(uid, sess)
		return bad("无法发送提示消息，请重试")
	}
	return s.store.UpdatePanel(uid, func(p *model.Panel) error {
		if p.RuleSession != sess || p.RuleStep != "pattern" || !time.Now().Before(p.RuleExpiresAt) {
			return bad("按钮已失效，请重新开始")
		}
		p.MessageID, p.RulePromptID, p.SelectedChat = msg.MessageID, msg.MessageID, chatID
		return nil
	})
}

// endRuleIf ends the wizard only when it is still the one with this session.
func (s *Service) endRuleIf(uid int64, sess string) {
	_ = s.store.UpdatePanel(uid, func(p *model.Panel) error {
		if p.RuleSession == sess {
			resetRuleState(p)
		}
		return nil
	})
}

func validRuleChoice(v string, allowed ...string) bool {
	for _, a := range allowed {
		if v == a {
			return true
		}
	}
	return false
}

// ruleStep handles every button that carries a wizard session token. The check
// and the state change happen inside one panel update, so a double click cannot
// run a step or a commit twice.
func (s *Service) ruleStep(ctx context.Context, uid, privateID int64, mid int, chatID int64, action, sess, val string) error {
	if sess == "" {
		return bad("按钮已失效")
	}
	if err := s.managerAccess(ctx, uid, chatID); err != nil {
		return err
	}
	if action == "confirm" || action == "dy" {
		return s.commitWizard(ctx, uid, privateID, mid, chatID, action, sess)
	}
	var (
		cur     model.Panel
		expired bool
	)
	err := s.store.UpdatePanel(uid, func(p *model.Panel) error {
		if p.RuleSession == "" || p.RuleSession != sess || p.RuleChat != chatID || p.MessageID != mid || p.PrivateChatID != privateID {
			return bad("按钮已失效，请重新开始")
		}
		if action == "cancel" {
			cur = *p
			resetRuleState(p)
			return nil
		}
		if !time.Now().Before(p.RuleExpiresAt) {
			resetRuleState(p)
			expired = true
			return nil
		}
		d := p.RuleDraft
		fresh := time.Now().Add(ruleDraftTTL)
		switch action {
		case "keep":
			if p.RuleStep != "pattern" || p.RuleOp != "edit" || d == nil || strings.TrimSpace(d.Pattern) == "" {
				return bad("按钮已失效，请重新开始")
			}
			p.RuleStep = "kind"
		case "mk":
			if p.RuleStep != "kind" || d == nil || strings.TrimSpace(d.Pattern) == "" {
				return bad("按钮已失效，请重新开始")
			}
			if !validRuleChoice(val, "keyword", "domain") {
				return bad("不支持的规则类型")
			}
			d.Kind = val
			p.RuleStep = "action"
		case "ma":
			if p.RuleStep != "action" || d == nil || d.Scope == "" {
				return bad("按钮已失效，请重新开始")
			}
			if (val == "delete" && d.Scope != "message") || !validRuleChoice(val, "delete", "mute", "kick", "allow", "review") {
				return bad("不支持的处理动作")
			}
			d.Mode, d.Action = "direct", val
			if val == "review" {
				d.Mode, d.Action = "review", ""
			}
			p.RuleStep = "confirm"
		default:
			return bad("按钮已失效")
		}
		p.RuleExpiresAt = fresh
		cur = *p
		return nil
	})
	if err != nil {
		return err
	}
	if expired {
		return bad("规则编辑已过期，请重新开始")
	}
	if action == "cancel" {
		rule := cur.RuleDraft
		if rule == nil {
			rule = cur.RuleOrig
		}
		if rule == nil {
			return bad("规则已失效，请重新打开")
		}
		return s.showScreen(ctx, uid, privateID, mid, chatID, "rules-"+rule.Scope)
	}
	text, kb := ruleWizardView(s.chatTitle(chatID), cur)
	s.present(ctx, uid, privateID, mid, text, kb, chatID)
	return nil
}

var errRuleExpired = bad("规则编辑已过期，请重新开始")

// commitWizard submits or deletes. The live permission check can wait on
// Telegram, so everything that decides whether the wizard may still write is
// checked again afterwards, in the same store lock as the write itself: nonce,
// chat, message, step, deadline and the draft. An expired or replaced wizard
// writes nothing.
func (s *Service) commitWizard(ctx context.Context, uid, privateID int64, mid int, chatID int64, action, sess string) error {
	acc, err := s.Access(ctx, uid, chatID, "settings")
	if err != nil {
		return err
	}
	var (
		final   model.ModerationRule
		op, rid string
		orig    *model.ModerationRule
	)
	_, err = s.store.UpdatePanelAndSettings(uid, chatID,
		func(p *model.Panel) error {
			if p.RuleSession == "" || p.RuleSession != sess || p.RuleChat != chatID || p.MessageID != mid || p.PrivateChatID != privateID {
				return bad("按钮已失效，请重新开始")
			}
			if !time.Now().Before(p.RuleExpiresAt) {
				return errRuleExpired
			}
			d := p.RuleDraft
			switch action {
			case "confirm":
				if p.RuleStep != "confirm" || d == nil || strings.TrimSpace(d.Pattern) == "" || d.Kind == "" || d.Scope == "" || (d.Action == "" && d.Mode != "review") {
					return bad("规则还没填完整，请重新开始")
				}
				final = *d
			case "dy":
				if p.RuleStep != "delete" || p.RuleOp != "delete" || p.RuleOrig == nil {
					return bad("按钮已失效，请重新开始")
				}
			default:
				return bad("按钮已失效")
			}
			op, rid, orig = p.RuleOp, p.RuleID, p.RuleOrig
			resetRuleState(p)
			return nil
		},
		func(st *model.Settings) error {
			if !controlAllowed(acc.Member, st.ControlAccess) {
				return denied("当前控制权限不允许你配置机器人")
			}
			next, err := applyRuleChange(append([]model.ModerationRule(nil), st.ModerationRules...), op, rid, final, orig)
			if err != nil {
				return err
			}
			rules, err := NormalizeModerationRules(next)
			if err != nil {
				return err
			}
			st.ModerationRules = rules
			return nil
		})
	if errors.Is(err, errRuleExpired) {
		s.endRuleIf(uid, sess)
		return err
	}
	if err != nil {
		return err
	}
	scope := final.Scope
	if orig != nil {
		scope = orig.Scope
	}
	return s.showScreen(ctx, uid, privateID, mid, chatID, "rules-"+scope)
}

// applyRuleChange applies one wizard change to the rules as they are now. An
// edit or delete is refused when the rule was changed or removed (for example
// from the Web page) after the wizard showed it.
func applyRuleChange(rules []model.ModerationRule, op, ruleID string, final model.ModerationRule, orig *model.ModerationRule) ([]model.ModerationRule, error) {
	switch op {
	case "add":
		if len(rules) >= maxModerationRules {
			return nil, bad("规则数量已达上限")
		}
		r := final
		r.ID = ""
		return append(rules, r), nil
	case "edit", "delete":
		i, ok := findRule(rules, ruleID)
		if !ok {
			return nil, bad("这条规则已被删除，未保存")
		}
		if orig == nil || rules[i] != *orig {
			return nil, bad("这条规则已在别处被修改，未保存。请重新打开后再操作")
		}
		if op == "delete" {
			return append(rules[:i:i], rules[i+1:]...), nil
		}
		r := final
		r.ID = rules[i].ID
		rules[i] = r
		return rules, nil
	}
	return nil, bad("未知规则操作")
}

// handlePrivateRule takes the reply that carries a rule's text. It only reacts
// to a reply to the wizard's own panel message, in the "pattern" step, inside
// the draft's lifetime. Anything else falls through to the normal private flow.
func (s *Service) handlePrivateRule(ctx context.Context, m *tg.Message) bool {
	reply := m.ReplyToMessage
	if reply == nil || reply.MessageID <= 0 || reply.From == nil || reply.From.ID != s.botIdentity().ID {
		return false
	}
	if _, _, isCmd := parseCommand(m.Text); isCmd {
		return false
	}
	uid := m.From.ID
	panel, found := s.store.Panel(uid)
	// The reply must answer the prompt of the wizard that is open now: a
	// message of ours, in this user's own private chat, that is the prompt this
	// wizard sent. Replies to anything older never match.
	if !found || panel.RuleSession == "" || panel.RuleStep != "pattern" || panel.RulePromptID == 0 ||
		reply.MessageID != panel.RulePromptID || m.Chat.ID != uid || panel.PrivateChatID != uid ||
		(reply.Chat.ID != 0 && reply.Chat.ID != m.Chat.ID) {
		return false
	}
	text := strings.TrimSpace(m.Text)
	if text == "" {
		_, _ = s.tg.SendMessage(ctx, m.Chat.ID, "请回复文字，输入规则的词或域名。", nil)
		return true
	}
	if utf8.RuneCountInString(text) > maxRulePatternRunes {
		_, _ = s.tg.SendMessage(ctx, m.Chat.ID, "规则内容太长，请缩短后再回复。", nil)
		return true
	}
	chatID := panel.RuleChat
	// This live check can wait on Telegram. Nothing read before it is trusted
	// afterwards: the write below checks the wizard again inside the store lock.
	if _, err := s.Access(ctx, uid, chatID, "settings"); err != nil {
		s.endRuleIf(uid, panel.RuleSession)
		_, _ = s.tg.SendMessage(ctx, m.Chat.ID, esc(err.Error()), nil)
		return true
	}
	var (
		cur     model.Panel
		expired bool
	)
	err := s.store.UpdatePanel(uid, func(p *model.Panel) error {
		if p.RuleSession != panel.RuleSession || p.RuleStep != "pattern" || p.RuleDraft == nil ||
			p.RuleChat != chatID || p.MessageID != panel.MessageID || p.RulePromptID != reply.MessageID ||
			p.PrivateChatID != uid {
			return bad("规则编辑已结束，请重新开始")
		}
		if !time.Now().Before(p.RuleExpiresAt) {
			resetRuleState(p)
			expired = true
			return nil
		}
		p.RuleDraft.Pattern = text
		p.RuleStep = "kind"
		p.RulePromptID = 0
		p.RuleExpiresAt = time.Now().Add(ruleDraftTTL)
		cur = *p
		return nil
	})
	if err != nil {
		_, _ = s.tg.SendMessage(ctx, m.Chat.ID, esc(err.Error()), nil)
		return true
	}
	if expired {
		_, _ = s.tg.SendMessage(ctx, m.Chat.ID, "规则编辑已过期，请从面板重新开始。", nil)
		return true
	}
	view, kb := ruleWizardView(s.chatTitle(chatID), cur)
	s.present(ctx, uid, m.Chat.ID, cur.MessageID, view, kb, chatID)
	return true
}
