package core

import (
	"context"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"unicode/utf8"

	"qunguan/internal/jev"
	"qunguan/internal/model"
	"qunguan/internal/tg"
)

type spamOption struct {
	key   string
	label string
}

var spamOptions = []spamOption{
	{"channel", "屏蔽频道转发"}, {"user", "屏蔽用户转发"},
	{"sender", "屏蔽频道马甲"}, {"external", "屏蔽外部引用"},
	{model.SpamFilterInlineBot, "屏蔽外部 Bot 引流"},
	{"edited", "屏蔽编辑消息"}, {"editmedia", "屏蔽改成媒体"},
	{"link", "屏蔽链接"}, {"mention", "屏蔽 @用户"},
	{"rich", "屏蔽富文本"}, {"emoji", "屏蔽自定义贴纸"},
	{"long", "屏蔽超长消息"}, {"name", "屏蔽超长昵称"},
	{"command", "清除命令消息"},
}

func validateSpam(value model.AntiSpam) (model.AntiSpam, error) {
	if !slices.Contains([]string{"warn", "delete", "mute", "kick", "ban"}, value.Action) || !slices.Contains([]string{"mute", "kick", "ban"}, value.Escalation) {
		return value, bad("请选择有效的反垃圾处置")
	}
	if value.Warnings < 1 || value.Warnings > 5 || value.Minutes < 1 || value.Minutes > model.MaxMuteMinutes {
		return value, bad("警告次数需为 1 到 5，禁言时长需为 1 到 40000 分钟")
	}
	if value.MessageLimit < 1 || value.MessageLimit > 4096 || value.NameLimit < 1 || value.NameLimit > 256 {
		return value, bad("消息长度需为 1 到 4096，昵称长度需为 1 到 256")
	}
	if value.DeleteSec < 0 || value.DeleteSec > 86400 {
		return value, bad("删除提醒时间需为 0 到 86400 秒")
	}
	if len(value.Allow) > 100 {
		return value, bad("白名单最多 100 个 ID")
	}
	for _, id := range value.Allow {
		if id == 0 || id <= -(1<<52) || id >= 1<<52 {
			return value, bad("白名单 ID 无效")
		}
	}
	allowed := map[string]bool{"ai": true}
	for _, option := range spamOptions {
		allowed[option.key] = true
	}
	for key, on := range value.Filters {
		if on && !allowed[key] {
			return value, bad("反垃圾规则无效")
		}
	}
	filters := map[string]bool{}
	if value.Filters["ai"] {
		filters["ai"] = true
	}
	for _, option := range spamOptions {
		on, ok := value.Filters[option.key]
		if option.key == model.SpamFilterInlineBot {
			if !ok {
				on = true
			}
			filters[option.key] = on
			continue
		}
		if on {
			filters[option.key] = true
		}
	}
	value.Filters = filters
	value.Allow = append([]int64{}, value.Allow...)
	return value, nil
}

func normalizedSpamFilters(in map[string]bool) map[string]bool {
	out := map[string]bool{}
	for key, on := range in {
		if on {
			out[key] = true
		}
	}
	if on, ok := in[model.SpamFilterInlineBot]; ok {
		out[model.SpamFilterInlineBot] = on
	} else {
		out[model.SpamFilterInlineBot] = true
	}
	return out
}

func sameSpam(a, b model.AntiSpam) bool {
	return maps.Equal(normalizedSpamFilters(a.Filters), normalizedSpamFilters(b.Filters)) && slices.Equal(a.Allow, b.Allow) &&
		a.MessageLimit == b.MessageLimit && a.NameLimit == b.NameLimit && a.Action == b.Action &&
		a.Warnings == b.Warnings && a.Escalation == b.Escalation &&
		a.Minutes == b.Minutes && a.DeleteSec == b.DeleteSec
}

func hasEnabledSpamFilter(filters map[string]bool) bool {
	for _, on := range filters {
		if on {
			return true
		}
	}
	return false
}

func spamMatch(m *tg.Message, edited bool, st model.AntiSpam, text string, self model.User) string {
	if reason := spamInlineBotReason(m, st, text, self); reason != "" {
		return reason
	}
	f := st.Filters
	switch {
	case edited && f["edited"]:
		return "编辑消息"
	case edited && f["editmedia"] && m.HasMedia():
		return "编辑后的媒体"
	case f["external"] && m.ExternalReply != nil:
		return "外部引用"
	case f["long"] && utf8.RuneCountInString(text) > st.MessageLimit:
		return "超长消息"
	case f["name"] && utf8.RuneCountInString(m.From.Model().Display()) > st.NameLimit:
		return "超长昵称"
	case f["rich"] && m.RichMessage != nil:
		return "富文本"
	case f["emoji"] && m.Sticker != nil && m.Sticker.Type == "custom_emoji":
		return "自定义贴纸"
	}
	if origin := m.ForwardOrigin; origin != nil {
		switch origin.Type {
		case "channel":
			if f["channel"] {
				return "频道转发"
			}
		case "user", "hidden_user":
			if f["user"] {
				return "用户转发"
			}
		}
	}
	for _, entities := range [][]tg.MessageEntity{m.Entities, m.CaptionEntities} {
		for _, e := range entities {
			switch e.Type {
			case "url", "text_link":
				if f["link"] {
					return "链接"
				}
			case "mention", "text_mention":
				if f["mention"] {
					return "提及用户"
				}
			case "custom_emoji":
				if f["emoji"] {
					return "自定义表情"
				}
			case "bold", "italic", "underline", "strikethrough", "spoiler", "code", "pre", "blockquote", "expandable_blockquote":
				if f["rich"] {
					return "富文本"
				}
			}
		}
	}
	return ""
}

func hasInlineButtons(m *tg.Message) bool {
	if m == nil || m.ReplyMarkup == nil {
		return false
	}
	for _, row := range m.ReplyMarkup.InlineKeyboard {
		if len(row) > 0 {
			return true
		}
	}
	return false
}

var botHandlePattern = regexp.MustCompile(`@[A-Za-z][A-Za-z0-9_]{3,}`)

func isSelfBot(u *tg.User, self model.User) bool {
	if u == nil {
		return false
	}
	if self.ID > 0 && u.ID == self.ID {
		return true
	}
	if self.ID == 0 && self.Username != "" && strings.EqualFold(u.Username, self.Username) {
		return true
	}
	return false
}

func isExternalBotUsername(username string, self model.User) bool {
	name := strings.TrimPrefix(strings.TrimSpace(username), "@")
	if len(name) < 5 || !strings.HasSuffix(strings.ToLower(name), "bot") {
		return false
	}
	if self.Username != "" && strings.EqualFold(name, self.Username) {
		return false
	}
	return true
}

func isASCIIString(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] > 0x7f {
			return false
		}
	}
	return true
}

func hasLetterAndDigit(s string) bool {
	letters, digits := false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z':
			letters = true
		case c >= '0' && c <= '9':
			digits = true
		}
	}
	return letters && digits
}

func isDomainLike(tok string) bool {
	if !strings.Contains(tok, ".") {
		return false
	}
	parts := strings.Split(tok, ".")
	if len(parts) < 2 {
		return false
	}
	tld := parts[len(parts)-1]
	if len(tld) < 2 || len(tld) > 10 {
		return false
	}
	for i := 0; i < len(tld); i++ {
		c := tld[i]
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')) {
			return false
		}
	}
	for _, label := range parts[:len(parts)-1] {
		if label == "" {
			return false
		}
		for i := 0; i < len(label); i++ {
			c := label[i]
			if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '-') {
				return false
			}
		}
	}
	return true
}

func isURLLikeToken(tok string) bool {
	tok = strings.Trim(tok, `,;()[]{}<>"'`)
	lower := strings.ToLower(tok)
	return strings.Contains(lower, "://") || strings.HasPrefix(lower, "www.") || strings.Contains(lower, "/") || isDomainLike(lower)
}

func isSpamBotParamToken(tok string) bool {
	tok = strings.Trim(tok, `,;()[]{}<>"'`)
	if tok == "" || isURLLikeToken(tok) {
		return false
	}
	letters, digits := 0, 0
	hasStrongSep, hasDash, hexOnly := false, false, true
	for i := 0; i < len(tok); i++ {
		c := tok[i]
		if c < 0x21 || c > 0x7e {
			return false
		}
		switch {
		case c >= 'A' && c <= 'Z', c >= 'a' && c <= 'z':
			letters++
		case c >= '0' && c <= '9':
			digits++
		}
		if c == '_' || c == '=' {
			hasStrongSep = true
		} else if c == '-' {
			hasDash = true
		}
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			hexOnly = false
		}
	}
	if len(tok) >= 8 && letters > 0 && digits > 0 {
		return true
	}
	if hasStrongSep && len(tok) >= 5 && (digits > 0 || len(tok) >= 8) {
		return true
	}
	if hasDash && len(tok) >= 5 && digits > 0 {
		return true
	}
	if len(tok) >= 6 && digits > 0 && hexOnly {
		return true
	}
	return false
}

type botMentionSpan struct {
	start, end int
	name       string
}

// Telegram 的 entity 偏移按 UTF-16 代码单元计数，这里换算成字节边界再切片。
func utf16ByteBoundary(raw string, target int) (int, bool) {
	if target < 0 {
		return 0, false
	}
	unit := 0
	for i, r := range raw {
		if unit == target {
			return i, true
		}
		width := 1
		if r >= 0x10000 {
			width = 2
		}
		if unit+width > target {
			return 0, false
		}
		unit += width
	}
	if unit == target {
		return len(raw), true
	}
	return 0, false
}

func isHandleWordByte(c byte) bool {
	return c >= '0' && c <= '9' || c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c == '_' || c == '.' || c == '/' || c == ':'
}

func urlEntityRanges(raw string, entities []tg.MessageEntity) [][2]int {
	var ranges [][2]int
	for _, e := range entities {
		if e.Type != "url" && e.Type != "text_link" {
			continue
		}
		start, ok := utf16ByteBoundary(raw, e.Offset)
		if !ok {
			continue
		}
		end, ok := utf16ByteBoundary(raw, e.Offset+e.Length)
		if !ok {
			continue
		}
		ranges = append(ranges, [2]int{start, end})
	}
	return ranges
}

func overlapsAnyRange(start, end int, ranges [][2]int) bool {
	for _, r := range ranges {
		if start < r[1] && end > r[0] {
			return true
		}
	}
	return false
}

func nonURLTokens(raw string, offset int, urlRanges [][2]int) []string {
	var tokens []string
	i := offset
	for i < len(raw) {
		for i < len(raw) && (raw[i] == ' ' || raw[i] == '\t' || raw[i] == '\n' || raw[i] == '\r') {
			i++
		}
		if i >= len(raw) {
			break
		}
		start := i
		for i < len(raw) && raw[i] != ' ' && raw[i] != '\t' && raw[i] != '\n' && raw[i] != '\r' {
			i++
		}
		if overlapsAnyRange(start, i, urlRanges) {
			continue
		}
		tokens = append(tokens, raw[start:i])
	}
	return tokens
}

func botMentionSpans(raw string, entities []tg.MessageEntity) []botMentionSpan {
	var spans []botMentionSpan
	urlRanges := urlEntityRanges(raw, entities)
	seen := map[int]bool{}
	add := func(start, end int) {
		if start < 0 || end > len(raw) || start >= end || seen[start] {
			return
		}
		name := raw[start:end]
		if !strings.HasPrefix(name, "@") || len(name) < 2 {
			return
		}
		seen[start] = true
		spans = append(spans, botMentionSpan{start: start, end: end, name: name})
	}
	for _, e := range entities {
		if e.Type != "mention" {
			continue
		}
		start, ok := utf16ByteBoundary(raw, e.Offset)
		if !ok {
			continue
		}
		end, ok := utf16ByteBoundary(raw, e.Offset+e.Length)
		if !ok {
			continue
		}
		add(start, end)
	}
	for _, loc := range botHandlePattern.FindAllStringIndex(raw, -1) {
		if loc[0] > 0 && isHandleWordByte(raw[loc[0]-1]) {
			continue
		}
		if overlapsAnyRange(loc[0], loc[1], urlRanges) {
			continue
		}
		add(loc[0], loc[1])
	}
	slices.SortFunc(spans, func(a, b botMentionSpan) int { return a.start - b.start })
	return spans
}

func inlineBotTextReason(raw string, entities []tg.MessageEntity, self model.User) string {
	if raw == "" {
		return ""
	}
	urlRanges := urlEntityRanges(raw, entities)
	for _, span := range botMentionSpans(raw, entities) {
		if !isExternalBotUsername(span.name, self) {
			continue
		}
		if span.end >= len(raw) {
			continue
		}
		next := raw[span.end]
		if next != ' ' && next != '\t' && next != '\n' && next != '\r' {
			continue
		}
		after := strings.TrimSpace(raw[span.end:])
		if after == "" {
			continue
		}
		tokens := nonURLTokens(raw, span.end, urlRanges)
		if len(tokens) == 0 {
			continue
		}
		if strings.TrimSpace(raw[:span.start]) == "" && isASCIIString(after) {
			for _, tok := range tokens {
				if isSpamBotParamToken(tok) {
					return "@外部 Bot 乱码引流"
				}
			}
		}
		first := tokens[0]
		if !isURLLikeToken(first) && isASCIIString(first) && len(first) >= 10 && hasLetterAndDigit(first) {
			return "@外部 Bot 乱码引流"
		}
		if len(tokens) >= 2 && isSpamBotParamToken(first) && isSpamBotParamToken(tokens[1]) {
			return "@外部 Bot 乱码引流"
		}
	}
	return ""
}

func spamInlineBotReason(m *tg.Message, cfg model.AntiSpam, text string, self model.User) string {
	if m == nil || !cfg.Filters[model.SpamFilterInlineBot] {
		return ""
	}
	if m.ViaBot != nil {
		if !isSelfBot(m.ViaBot, self) {
			return "外部 Bot 消息"
		}
	} else if hasInlineButtons(m) {
		return "外部引流菜单"
	}
	if reason := inlineBotTextReason(m.Text, m.Entities, self); reason != "" {
		return reason
	}
	if reason := inlineBotTextReason(m.Caption, m.CaptionEntities, self); reason != "" {
		return reason
	}
	if m.Text == "" && m.Caption == "" && text != "" {
		return inlineBotTextReason(text, nil, self)
	}
	return ""
}

// 匿名管理员、关联频道自动转发和白名单单独识别。频道身份无法可靠映射到个人。
func (s *Service) checkSpam(ctx context.Context, m *tg.Message, edited bool, st model.Settings, text string, skipAI bool) bool {
	return s.checkSpamWithMember(ctx, m, edited, st, text, skipAI, nil)
}

func (s *Service) checkSpamWithMember(ctx context.Context, m *tg.Message, edited bool, st model.Settings, text string, skipAI bool, knownMember *tg.ChatMember) bool {
	cfg := st.AntiSpam
	if !hasEnabledSpamFilter(cfg.Filters) || m.MessageID <= 0 || m.AutomaticForward {
		return false
	}
	chat, ok := s.store.Chat(m.Chat.ID)
	if !ok || !chat.IsGroup() || chat.Removed {
		return false
	}
	if m.SenderChat != nil {
		if m.SenderChat.Type == "channel" && m.SenderChat.ID != m.Chat.ID && !slices.Contains(cfg.Allow, m.SenderChat.ID) {
			if cfg.Filters["sender"] {
				s.executeVerdict(ctx, chat, 0, m.MessageID, verdict{action: "delete"}, "反垃圾：频道身份发言")
				return true
			}
			if reason := spamInlineBotReason(m, cfg, text, s.botIdentity().Model()); reason != "" {
				s.executeVerdict(ctx, chat, 0, m.MessageID, verdict{action: "delete"}, "反垃圾："+reason)
				return true
			}
		}
		return false
	}
	if m.From == nil || m.From.IsBot || m.From.ID <= 0 || slices.Contains(cfg.Allow, m.From.ID) {
		return false
	}
	reason := spamMatch(m, edited, cfg, text, s.botIdentity().Model())
	if reason == "" && (skipAI || !cfg.Filters["ai"] || !s.aiAvailable()) {
		return false
	}
	var member tg.ChatMember
	if knownMember != nil {
		member = *knownMember
	} else {
		var err error
		member, err = s.tg.GetChatMember(ctx, chat.ID, m.From.ID)
		if err != nil {
			return false
		}
	}
	if member.IsManager() || !memberPresent(member) {
		return false
	}
	if reason == "" && text != "" {
		result, err := s.judgeContent(ctx, jev.Request{Kind: "ad", Text: text, ChatID: chat.ID, UserID: m.From.ID})
		if err != nil {
			s.modlog(chat.ID, m.From.ID, "spam", "skipped_unavailable", judgmentError(err))
			return false
		}
		switch result.Action {
		case "delete", "mute", "kick":
			reason = "模型判定垃圾广告"
		}
	}
	if reason == "" {
		return false
	}
	current := s.store.Settings(chat.ID).AntiSpam
	if !sameSpam(current, cfg) {
		return false
	}
	threshold := 0
	if cfg.Action == "warn" {
		threshold = cfg.Warnings
	}
	count, fresh, err := s.store.RecordSpam(chat.ID, m.From.ID, m.MessageID, threshold)
	if err != nil {
		s.modlog(chat.ID, m.From.ID, "spam", "save_failed", "警告状态保存失败")
		return true
	}
	if !fresh {
		return true
	}
	detail := "反垃圾：" + reason
	action := cfg.Action
	if action == "warn" {
		message := fmt.Sprintf("%s %s，警告 %d/%d。", mention(*m.From), detail, count, threshold)
		s.sendModerationNotice(ctx, chat.ID, message, cfg.DeleteSec)
		s.modlog(chat.ID, m.From.ID, "spam", "warned", fmt.Sprintf("%s，警告 %d/%d", detail, count, threshold))
		action = "delete"
		if count >= threshold {
			action = cfg.Escalation
		}
	}
	s.executeVerdict(ctx, chat, m.From.ID, m.MessageID, verdict{action: action, minutes: cfg.Minutes}, detail)
	return true
}

func (s *Service) cleanCommand(ctx context.Context, m *tg.Message, st model.Settings) {
	s.cleanCommandWithMember(ctx, m, st, nil)
}

func (s *Service) cleanCommandWithMember(ctx context.Context, m *tg.Message, st model.Settings, knownMember *tg.ChatMember) {
	if !st.AntiSpam.Filters["command"] || m.SenderChat != nil || m.From == nil || m.MessageID <= 0 || slices.Contains(st.AntiSpam.Allow, m.From.ID) {
		return
	}
	chat, ok := s.store.Chat(m.Chat.ID)
	if !ok || chat.Removed {
		return
	}
	member := tg.ChatMember{}
	if knownMember != nil {
		member = *knownMember
	} else {
		var err error
		member, err = s.tg.GetChatMember(ctx, chat.ID, m.From.ID)
		if err != nil {
			return
		}
	}
	if !member.IsManager() && memberPresent(member) {
		s.executeVerdict(ctx, chat, m.From.ID, m.MessageID, verdict{action: "delete"}, "反垃圾：清除命令")
	}
}

func spamActionLabel(a string) string {
	return map[string]string{"warn": "警告", "mute": "禁言", "kick": "踢出", "ban": "踢出并封禁", "delete": "仅删除"}[a]
}

func spamSummary(cfg model.AntiSpam) string {
	label := spamActionLabel(cfg.Action)
	if cfg.Action == "warn" {
		label = fmt.Sprintf("警告 %d 次后%s", cfg.Warnings, spamActionLabel(cfg.Escalation))
	}
	if cfg.Action == "mute" || cfg.Action == "warn" && cfg.Escalation == "mute" {
		label += fmt.Sprintf(" %d 分钟", cfg.Minutes)
	}
	return label
}
