package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

// 规则按钮使用群号、稳定规则 ID 或一次性草稿会话，总长度限制为 64 字节。
const (
	ruleDraftTTL  = 30 * time.Minute
	ruleListLimit = 10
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
		return "网址"
	case "prompt":
		return "AI 提示词"
	}
	return k
}

func ruleScopeLabel(sc string) string {
	if strings.Contains(sc, ",") {
		parts := strings.Split(sc, ",")
		for i, part := range parts {
			parts[i] = ruleScopeLabel(part)
		}
		return strings.Join(parts, "＋")
	}
	switch sc {
	case "all":
		return "全部"
	case "":
		return "请选择"
	case "message":
		return "消息"
	case "nickname":
		return "昵称"
	case "bio":
		return "个人简介"
	}
	return sc
}

func ruleActionLabel(r model.ModerationRule) string {
	if r.Mode == "review" && r.Kind != "prompt" {
		return "AI 复核"
	}
	switch r.Action {
	case "allow":
		return "明确放行"
	case "delete":
		if r.Scope != "message" {
			return "旧动作，请重新选择"
		}
		return "删除消息"
	case "mute":
		return "禁言"
	case "kick":
		return "踢出"
	case "ban":
		return "封禁"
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

func rulesButton(id, origin string) tg.InlineButton {
	return btn(panelScreens["rules"], "nav:"+id+":rules:"+origin+":all:0")
}

// 只记录每位管理员自己的导航位置，绝不从筛选条件推断已有规则的作用域。
func (s *Service) ruleMenu(uid, chatID int64, screen, args string, st model.Settings) (string, *tg.InlineKeyboard, error) {
	var view model.RuleListView
	err := s.store.UpdatePanel(uid, func(p *model.Panel) error {
		if p.SelectedChat != chatID || p.PrivateChatID != uid {
			return bad("请重新选择群组")
		}
		if screen == "penalties" {
			if args != "" {
				if !validRuleChoice(args, "speech", "profile", "legacy") {
					return bad("处罚按钮无效")
				}
				p.PenaltyOrigin = args
			}
			if p.PenaltyOrigin == "" {
				p.PenaltyOrigin = "legacy"
			}
			return nil
		}
		view = p.RuleList
		if args != "" {
			f := strings.Split(args, ":")
			if len(f) != 3 || !validRuleChoice(f[0], "home", "speech", "joinreq", "profile") || !validRuleChoice(f[1], "all", "message", "nickname", "bio") {
				return bad("规则按钮无效")
			}
			page, err := strconv.Atoi(f[2])
			if err != nil || page < 0 || page >= maxModerationRules/ruleListLimit {
				return bad("规则页码无效")
			}
			view = model.RuleListView{Origin: f[0], Scope: f[1], Page: page}
		}
		if view.Origin == "" {
			view = model.RuleListView{Origin: "home", Scope: "all"}
		}
		p.RuleList = view
		return nil
	})
	if err != nil {
		return "", nil, err
	}
	var text string
	var kb *tg.InlineKeyboard
	if screen == "penalties" {
		text, kb = renderGroupPenalties("<b>"+panelScreens[screen]+"</b>", itoa(chatID), st, s.aiAvailable())
	} else {
		text, kb = renderRulesScreen(itoa(chatID), st, view, s.aiAvailable())
	}
	return text, kb, nil
}

var ruleScopes = model.RuleScopes()

func renderRulesScreen(id string, st model.Settings, view model.RuleListView, available bool) (string, *tg.InlineKeyboard) {
	rules := st.ModerationRules
	if !available {
		rules = rulesByReview(rules, false)
	}
	enabled := 0
	for _, r := range rules {
		if !r.Disabled {
			enabled++
		}
	}
	last := (len(rules) - 1) / ruleListLimit
	page := min(view.Page, last)
	link := func(scope string, page int) string {
		return fmt.Sprintf("nav:%s:rules:%s:%s:%d", id, view.Origin, scope, page)
	}
	actions := row(btn("➕ 关键词", "mr:add:"+id+":keyword"), btn("🔗 网址", "mr:add:"+id+":domain"))
	if available {
		actions = append(actions, btn("🤖 AI 提示词", "mr:add:"+id+":prompt"))
	}
	kb := keyboard(actions)
	body := "<b>" + panelScreens["rules"] + "</b>\n\n选择类型新增规则，每条可单独设置检查范围和处罚。"
	if len(rules) > 0 {
		body += fmt.Sprintf("\n\n已启用 %d / %d 条", enabled, len(rules))
	}
	if last > 0 {
		body += fmt.Sprintf(" · 第 %d/%d 页", page+1, last+1)
	}
	var items []tg.InlineButton
	for _, r := range rules[page*ruleListLimit : min(len(rules), (page+1)*ruleListLimit)] {
		status := "✅"
		if r.Disabled {
			status = "⏸️"
		}
		pattern := strings.Join(strings.Fields(r.Pattern), " ")
		label := status + " " + clip(pattern, 12)
		items = append(items, btn(label, "mr:v:"+id+":"+r.ID))
	}
	if entries := two(items...); entries != nil {
		kb.InlineKeyboard = append(kb.InlineKeyboard, entries.InlineKeyboard...)
	}
	var pages []tg.InlineButton
	if page > 0 {
		pages = append(pages, btn("上一页", link(view.Scope, page-1)))
	}
	if page < last {
		pages = append(pages, btn("下一页", link(view.Scope, page+1)))
	}
	if len(pages) > 0 {
		kb.InlineKeyboard = append(kb.InlineKeyboard, pages)
	}
	back := btn("🏠 返回首页", "home:"+id)
	if view.Origin != "home" {
		_, label, _ := strings.Cut(panelScreens[view.Origin], " ")
		back = btn("🔙 返回"+label, "nav:"+id+":"+view.Origin)
	}
	kb.InlineKeyboard = append(kb.InlineKeyboard,
		row(btn(panelScreens["legacy"], "nav:"+id+":legacy"), cleanupButton(id, "rules", st)),
		row(back))
	return body, kb
}

func (s *Service) chatTitle(chatID int64) string {
	if c, ok := s.store.Chat(chatID); ok && c.Title != "" {
		return c.Title
	}
	return itoa(chatID)
}

func ruleEffect(st model.Settings, r model.ModerationRule) string {
	if r.Scope == "" {
		return "请至少选择一个应用范围。"
	}
	if r.Disabled {
		return "已停用，所有流程都会跳过这条规则。"
	}
	if r.Scope != "message" && r.Action == "delete" {
		return "旧动作不适用于资料，请编辑后重新选择。"
	}
	if r.Scope == "all" || strings.Contains(r.Scope, ",") {
		var lines []string
		for _, scope := range ruleScopes {
			if !r.AppliesTo(scope) {
				continue
			}
			one := r
			one.Scope = scope
			lines = append(lines, ruleScopeLabel(scope)+" · "+ruleEffect(st, one))
		}
		return strings.Join(lines, "\n")
	}
	review := r.Mode == "review"
	var locations []string
	var appliesToRequest bool
	if r.Scope == "message" {
		if st.MessageCheckEnabled && messageMode(st) != checkOff && (!review || messageMode(st) == checkJEV) {
			locations = append(locations, "发言")
		}
	} else {
		j := st.JoinRequestScreening
		speech, apply, join := st.SpeechChecks.CheckNickname, j.CheckNickname, st.NicknameEnabled
		if r.Scope == "bio" {
			speech, apply, join = st.SpeechChecks.CheckBio, j.CheckBio, st.BioEnabled
		}
		if st.MessageCheckEnabled && speech && (!review || !st.SpeechChecks.DirectOnly(r.Scope)) {
			locations = append(locations, "发言")
		}
		appliesToRequest = j.Enabled && apply && (!review || !j.DirectOnly(r.Scope))
		if appliesToRequest {
			locations = append(locations, "申请审核")
		}
		if join && (!review || !st.ProfileReview.DirectOnly(r.Scope)) {
			locations = append(locations, "进群")
		}
	}
	if len(locations) == 0 {
		if review {
			return "请在对应检查项开启「直接＋AI」。"
		}
		return "对应检查均已关闭，开启后才生效。"
	}
	text := "生效位置 · " + strings.Join(locations, "、")
	if r.Action == "allow" {
		return text + "\n命中后放行本项。"
	}
	if r.Mode == "review" {
		text += "\n由 AI 复核，无法判断时跳过该项。"
	}
	if appliesToRequest {
		text += "\n申请审核仅拒绝本次明确违规的申请。"
	}
	if p := penaltyOf(st, r.Scope); !r.OwnAction && p != nil && (len(locations) > 1 || !appliesToRequest) {
		text += "\n群内违规按已设处罚处理 · " + penaltyText(p)
	}
	return text
}

func ruleSummary(st model.Settings, r model.ModerationRule) string {
	action := ruleActionLabel(r)
	if action == "" {
		action = "请选择处理方式"
	}
	return "<b>内容：</b>" + esc(r.Pattern) + " · " + ruleKindLabel(r.Kind) + "\n<b>应用于：</b>" + ruleScopeLabel(r.Scope) + "\n<b>处理：</b>" + action + "\n\n" + ruleEffect(st, r)
}

func hasReviewDraft(p model.Panel) bool {
	return p.RuleDraft != nil && reviewRule(*p.RuleDraft) || p.RuleOrig != nil && reviewRule(*p.RuleOrig)
}

func (s *Service) ruleWizardView(p model.Panel) (string, *tg.InlineKeyboard) {
	id := itoa(p.RuleChat)
	key := func(op string) string { return "mr:" + op + ":" + id + ":" + p.RuleSession }
	cancel := btn("❌ 取消", key("cancel"))
	head := "<b>🔇 违禁词规则</b> · " + esc(clip(s.chatTitle(p.RuleChat), 16)) + "\n\n"
	st := s.store.Settings(p.RuleChat)
	available := s.aiAvailable()
	if !available && hasReviewDraft(p) {
		return head + "此项当前不可用。", oneEach(btn("🔙 返回规则列表", "nav:"+id+":rules"))
	}
	if p.RuleStep == "delete" && p.RuleOrig != nil {
		return head + "确认删除这条规则？删除后不能恢复。\n" + ruleSummary(st, *p.RuleOrig), two(btn("🗑️ 确认删除", key("dy")), cancel)
	}
	d := p.RuleDraft
	if d == nil {
		return head + "编辑已结束。", oneEach(btn("🔙 返回", "nav:"+id+":rules"))
	}
	switch p.RuleStep {
	case "pattern":
		message := "请发送" + ruleKindLabel(d.Kind) + "（1 至 " + strconv.Itoa(patternLimit(d.Kind)) + " 字）。"
		switch d.Kind {
		case "domain":
			message = "发送网址或域名，例如 <code>example.com</code>。\n只检查域名和它的子域名，忽略网页路径。"
		case "prompt":
			message += "\n例如，拦截诱导私聊的投资广告，放过反诈提醒。"
		}
		if d.Pattern != "" {
			return head + "当前内容 · " + esc(d.Pattern) + "\n" + message, two(btn("保持当前内容", key("keep")), cancel)
		}
		return head + message, oneEach(cancel)
	case "confirm":
		return head + "<b>确认规则</b>\n" + ruleSummary(st, *d), two(btn("✅ 确认保存", key("confirm")), btn("继续修改", key("back")), cancel)
	case "editor":
		title := "新增规则"
		if p.RuleOp == "edit" {
			title = "编辑规则"
		}
		scopes := row(btn(mark(d.Scope == "all", "全部"), key("ms")+":all"))
		for _, scope := range ruleScopes {
			scopes = append(scopes, btn(mark(d.AppliesTo(scope), ruleScopeLabel(scope)), key("ms")+":"+scope))
		}
		action := func(value, label string) tg.InlineButton {
			selected := d.Action == value || value == "review" && d.Mode == "review"
			return btn(mark(selected, label), key("ma")+":"+value)
		}
		penalties := row(action("mute", "禁言"), action("kick", "踢出"), action("ban", "封禁"))
		if d.Scope == "message" {
			penalties = append(penalties, action("delete", "删除消息"))
		}
		kinds := row(btn(mark(d.Kind == "keyword", "关键词"), key("mk")+":keyword"), btn(mark(d.Kind == "domain", "网址"), key("mk")+":domain"))
		if available {
			kinds = append(kinds, btn(mark(d.Kind == "prompt", "AI 提示词"), key("mk")+":prompt"))
		}
		kb := keyboard(row(btn("✏️ 修改内容", key("pattern"))), kinds, scopes)
		if d.Kind != "prompt" {
			choices := row(action("allow", "明确放行"))
			if available {
				choices = append(choices, action("review", "AI 复核"))
			}
			kb.InlineKeyboard = append(kb.InlineKeyboard, choices)
		}
		kb.InlineKeyboard = append(kb.InlineKeyboard, penalties, row(btn("下一步 · 核对规则", key("next")), cancel))
		return head + "<b>" + title + "</b>\n" + ruleSummary(st, *d), kb
	}
	return head + "编辑已过期，请重新打开。", oneEach(btn("🔙 返回", "nav:"+id+":rules"))
}

func (s *Service) cbModerateRule(ctx context.Context, q *tg.CallbackQuery, privateID int64, mid int, rest string) error {
	f := strings.Split(rest, ":")
	want := 3
	if validRuleChoice(f[0], "mk", "ms", "ma") {
		want = 4
	}
	if len(f) != want || f[2] == "" {
		return bad("规则按钮无效")
	}
	chatID, err := parseChatID(f[1])
	if err != nil {
		return bad("聊天无效")
	}
	arg, val := f[2], ""
	if len(f) > 3 {
		val = f[3]
	}
	uid := q.From.ID
	if err := s.policyTarget(q, privateID, mid, chatID); err != nil {
		return err
	}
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
	case "keep", "pattern", "mk", "ms", "ma", "next", "back", "confirm", "dy", "cancel":
		return s.ruleStep(ctx, uid, privateID, mid, chatID, f[0], arg, val)
	default:
		return bad("按钮已失效")
	}
}

func (s *Service) showRuleDetail(ctx context.Context, uid, privateID int64, mid int, chatID int64, ruleID string) error {
	if _, err := s.manageView(ctx, uid, chatID); err != nil {
		return err
	}
	st := s.store.Settings(chatID)
	rules := groupSettings(st, s.aiAvailable()).ModerationRules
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
	kb := keyboard(
		row(btn("✏️ 编辑规则", "mr:ed:"+id+":"+r.ID), btn(label, "mr:"+switchAction+":"+id+":"+r.ID)),
		row(btn("🗑️ 删除", "mr:del:"+id+":"+r.ID), btn("🔙 返回规则列表", "nav:"+id+":rules")),
	)
	if a := actionOf(ctx); a != nil {
		a.renderVersion = &st.UpdatedAt
	}
	text := "<b>📋 规则详情</b> · " + esc(clip(s.chatTitle(chatID), 16)) + "\n\n" + ruleSummary(st, r)
	s.present(ctx, uid, privateID, mid, text, kb, chatID)
	return nil
}

func (s *Service) setRuleEnabled(ctx context.Context, q *tg.CallbackQuery, privateID int64, mid int, chatID int64, ruleID string, enabled bool) error {
	current := groupSettings(s.store.Settings(chatID), s.aiAvailable()).ModerationRules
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
	available := s.aiAvailable()
	rules := groupSettings(s.store.Settings(chatID), available).ModerationRules
	var draft, orig *model.ModerationRule
	switch op {
	case "add":
		if len(rules) >= maxModerationRules {
			return bad("规则数量已达上限")
		}
		if !validRuleChoice(ruleID, "keyword", "domain", "prompt") || ruleID == "prompt" && !available {
			return bad("请重新打开规则列表")
		}
		draft = &model.ModerationRule{Scope: "message", Kind: ruleID, Mode: "direct", OwnAction: true}
		if ruleID == "prompt" {
			draft.Mode = "review"
		}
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
	if op == "edit" {
		step = "editor"
	}
	if op == "delete" {
		step = "delete"
	}
	sess := newRuleSession()
	var cur model.Panel
	if err := s.store.UpdatePanel(uid, func(p *model.Panel) error {
		if p.SelectedChat != chatID || p.PrivateChatID != privateID || p.MessageID != mid {
			return bad("面板已过期，请重新打开")
		}
		resetRuleState(p)
		p.RuleOp, p.RuleChat, p.RuleSession, p.RuleID, p.RuleStep = op, chatID, sess, ruleID, step
		p.RuleExpiresAt = time.Now().Add(ruleDraftTTL)
		p.RuleDraft, p.RuleOrig = draft, orig
		cur = *p
		return nil
	}); err != nil {
		return err
	}
	return s.presentRule(ctx, uid, privateID, mid, cur)
}

func (s *Service) presentRule(ctx context.Context, uid, privateID int64, mid int, cur model.Panel) error {
	chatID, sess := cur.RuleChat, cur.RuleSession
	text, kb := s.ruleWizardView(cur)
	if cur.RuleStep != "pattern" {
		s.present(ctx, uid, privateID, mid, text, kb, chatID)
		return nil
	}
	// The step that waits for text gets a brand-new prompt message for every
	// wizard. Telegram replies only carry a message ID, so a reply can only be
	// matched to this wizard if no other wizard ever used the same message.
	page := s.prepareMenu(ctx, uid, chatID, kb)
	msg, err := s.tg.SendMessage(ctx, privateID, text, kb)
	if err != nil {
		s.endRuleIf(uid, sess)
		return bad("无法发送提示消息，请重试")
	}
	s.publishMenu(uid, msg.MessageID, page)
	return s.store.UpdatePanel(uid, func(p *model.Panel) error {
		if p.RuleSession != sess || p.SelectedChat != chatID || p.MessageID != mid || p.RuleStep != "pattern" || !time.Now().Before(p.RuleExpiresAt) {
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
	if _, err := s.manageView(ctx, uid, chatID); err != nil {
		return err
	}
	if !s.aiAvailable() && action != "cancel" {
		panel, _ := s.store.Panel(uid)
		if hasReviewDraft(panel) || action == "mk" && val == "prompt" || action == "ma" && val == "review" {
			return bad("此项当前不可用，请重新打开规则列表。")
		}
	}
	if action == "confirm" || action == "dy" {
		return s.commitWizard(ctx, uid, privateID, mid, chatID, action, sess)
	}
	var (
		cur     model.Panel
		expired bool
	)
	err := s.store.UpdatePanel(uid, func(p *model.Panel) error {
		if p.RuleSession == "" || p.RuleSession != sess || p.RuleChat != chatID || p.SelectedChat != chatID || p.MessageID != mid || p.PrivateChatID != privateID {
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
		if d == nil {
			return bad("规则草稿失效，请重新打开")
		}
		switch action {
		case "keep":
			if p.RuleStep != "pattern" || d.Pattern == "" || p.RulePromptID != mid {
				return bad("按钮已失效")
			}
			p.RuleStep = "editor"
			p.RulePromptID = 0
		case "back":
			if p.RuleStep != "confirm" {
				return bad("按钮已失效")
			}
			p.RuleStep = "editor"
			// 再次确认时使用新会话，旧确认按钮不能提交修改后的草稿。
			p.RuleSession = newRuleSession()
		default:
			if p.RuleStep != "editor" || d.Pattern == "" {
				return bad("按钮已失效，请重新开始")
			}
			switch action {
			case "pattern":
				p.RuleStep = "pattern"
				p.RulePromptID = 0
				p.RuleSession = newRuleSession()
			case "mk":
				if !validRuleChoice(val, "keyword", "domain", "prompt") {
					return bad("不支持的规则类型")
				}
				if d.Kind != val {
					if val == "domain" {
						d.Pattern = ruleDomain(d.Pattern)
						if d.Pattern == "" {
							p.RuleStep = "pattern"
							p.RulePromptID = 0
							p.RuleSession = newRuleSession()
						}
					}
					d.Kind = val
					d.Mode, d.Action, d.OwnAction = "direct", "", true
					if val == "prompt" {
						d.Mode = "review"
					}
				}
			case "ms":
				if val != "all" && !validRuleChoice(val, ruleScopes...) {
					return bad("不支持的应用范围")
				}
				d.Scope = d.WithScopeToggled(val)
				if d.Scope != "message" && d.Action == "delete" {
					d.Action = ""
				}
			case "ma":
				if d.Kind == "prompt" && (val == "allow" || val == "review") || !validRuleChoice(val, "delete", "mute", "kick", "ban", "allow", "review") || val == "delete" && d.Scope != "message" {
					return bad("不支持的处理动作")
				}
				d.Mode, d.Action, d.OwnAction = "direct", val, true
				if d.Kind == "prompt" {
					d.Mode = "review"
				}
				if val == "review" {
					d.Mode, d.Action, d.OwnAction = "review", "", false
				}
			case "next":
				if d.Scope == "" {
					return bad("请至少选一个应用范围")
				}
				if d.Action == "" && (d.Mode != "review" || d.Kind == "prompt") || d.Action == "delete" && d.Scope != "message" {
					return bad("请先为当前范围选择处理方式")
				}
				p.RuleStep = "confirm"
			default:
				return bad("按钮已失效")
			}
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
		if cur.RuleOrig != nil {
			return s.showRuleDetail(ctx, uid, privateID, mid, chatID, cur.RuleID)
		}
		return s.showScreen(ctx, uid, privateID, mid, chatID, "rules")
	}
	return s.presentRule(ctx, uid, privateID, mid, cur)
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
	available := s.aiAvailable()
	saved, err := s.store.UpdatePanelAndSettings(uid, chatID,
		func(p *model.Panel) error {
			if p.RuleSession == "" || p.RuleSession != sess || p.RuleChat != chatID || p.SelectedChat != chatID || p.MessageID != mid || p.PrivateChatID != privateID {
				return bad("按钮已失效，请重新开始")
			}
			if !time.Now().Before(p.RuleExpiresAt) {
				return errRuleExpired
			}
			d := p.RuleDraft
			if !available && hasReviewDraft(*p) {
				return bad("此项当前不可用，请重新打开规则列表。")
			}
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
			if err := checkMenuWrite(ctx, chatID, st); err != nil {
				return err
			}
			if !controlAllowed(acc.Member, st.ControlAccess) {
				return denied("当前控制权限不允许你配置机器人")
			}
			next, err := applyRuleChange(append([]model.ModerationRule(nil), st.ModerationRules...), op, rid, final, orig)
			if err != nil {
				return err
			}
			rules, err := normalizeRuleChanges(next, st.ModerationRules)
			if err != nil {
				return err
			}
			st.ModerationRules = rules
			return nil
		})
	if a := actionOf(ctx); a != nil && err == nil {
		a.saved = true
	}
	if errors.Is(err, errRuleExpired) {
		s.endRuleIf(uid, sess)
		return err
	}
	if err != nil {
		return err
	}
	screen := "rules"
	if op != "delete" {
		index := len(saved.ModerationRules) - 1
		if op == "edit" {
			index, _ = findRule(saved.ModerationRules, rid)
		}
		panel, _ := s.store.Panel(uid)
		origin := panel.RuleList.Origin
		if origin == "" {
			origin = "home"
		}
		screen = fmt.Sprintf("rules:%s:all:%d", origin, index/ruleListLimit)
	}
	return s.showScreen(ctx, uid, privateID, mid, chatID, screen)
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

// 只在录入时提取网站主机名，核对页会显示实际保存的匹配内容。
func ruleDomain(input string) string {
	if !strings.Contains(input, "://") {
		input = "https://" + strings.TrimPrefix(input, "//")
	}
	u, err := url.Parse(input)
	if err != nil || u.User != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if !strings.Contains(host, ".") || len(host) > 253 {
		return ""
	}
	for _, label := range strings.Split(host, ".") {
		if label == "" || len(label) > 63 || strings.ContainsAny(label, "*:") || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return ""
		}
	}
	return host
}

// 接受当前草稿提示之后的私聊文字。显式回复必须指向本次提示，旧消息不能串到新草稿。
func (s *Service) handlePrivateRule(ctx context.Context, m *tg.Message) bool {
	reply := m.ReplyToMessage
	if reply != nil && (reply.MessageID <= 0 || reply.From == nil || reply.From.ID != s.botIdentity().ID) {
		return false
	}
	if _, _, isCmd := parseCommand(m.Text); isCmd {
		return false
	}
	uid := m.From.ID
	panel, found := s.store.Panel(uid)
	if !found || panel.RuleSession == "" || panel.RuleStep != "pattern" || panel.RulePromptID == 0 ||
		panel.MessageID != panel.RulePromptID || panel.SelectedChat != panel.RuleChat || m.Chat.ID != uid || panel.PrivateChatID != uid ||
		(reply != nil && (reply.MessageID != panel.RulePromptID || reply.Chat.ID != 0 && reply.Chat.ID != m.Chat.ID)) || (reply == nil && m.MessageID <= panel.RulePromptID) {
		return false
	}
	text := strings.TrimSpace(m.Text)
	if text == "" {
		_, _ = s.tg.SendMessage(ctx, m.Chat.ID, "请回复文字，输入规则内容。", nil)
		return true
	}
	if panel.RuleDraft != nil && panel.RuleDraft.Kind == "domain" {
		text = ruleDomain(text)
		if text == "" {
			_, _ = s.tg.SendMessage(ctx, m.Chat.ID, "请发送一个有效网址或域名，例如 <code>example.com</code>。", nil)
			return true
		}
	}
	if panel.RuleDraft == nil || utf8.RuneCountInString(text) > patternLimit(panel.RuleDraft.Kind) {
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
			p.RuleChat != chatID || p.SelectedChat != chatID || p.MessageID != panel.MessageID || p.RulePromptID != panel.RulePromptID ||
			p.PrivateChatID != uid {
			return bad("规则编辑已结束，请重新开始")
		}
		if !time.Now().Before(p.RuleExpiresAt) {
			resetRuleState(p)
			expired = true
			return nil
		}
		p.RuleDraft.Pattern = text
		p.RuleStep = "editor"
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
	view, kb := s.ruleWizardView(cur)
	s.present(ctx, uid, m.Chat.ID, cur.MessageID, view, kb, chatID)
	return true
}
