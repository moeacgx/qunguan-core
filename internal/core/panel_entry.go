package core

import (
	"context"
	"sort"
	"strings"

	"qunguan/internal/tg"
)

// startGroupPayload is the start parameter of the add-to-group deep link. Telegram
// posts a /start command carrying it into the group when the bot is added that way.
// The channel picker takes no payload.
const startGroupPayload = "qg"

// botUsername returns the bot's public username only when it is usable in a t.me
// link: a real bot identity and a name Telegram accepts (5-32 letters, digits or
// underscores, starting with a letter and ending in bot). Otherwise it is empty and
// the add buttons are left out instead of pointing at a dead link.
func (s *Service) botUsername() string {
	identity := s.botIdentity()
	if identity.ID == 0 {
		return ""
	}
	name := strings.TrimPrefix(strings.TrimSpace(identity.Username), "@")
	if len(name) < 5 || len(name) > 32 || !strings.HasSuffix(strings.ToLower(name), "bot") {
		return ""
	}
	for i := 0; i < len(name); i++ {
		c := name[i]
		letter := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z')
		digit := (c >= '0' && c <= '9') || c == '_'
		if !letter && !(i > 0 && digit) {
			return ""
		}
	}
	return name
}

// addTargetRow holds the two official Telegram pickers for adding a new target.
func (s *Service) addTargetRow() []tg.InlineButton {
	name := s.botUsername()
	if name == "" {
		return nil
	}
	base := "https://t.me/" + name
	return []tg.InlineButton{
		{Text: "➕ 添加群组", URL: base + "?startgroup=" + startGroupPayload + "&admin=delete_messages+restrict_members"},
		{Text: "📢 添加频道", URL: base + "?startchannel&admin=delete_messages"},
	}
}

// 已接入时使用 Telegram 原生小程序按钮，待接入时保留状态和原菜单的返回路径。
func (s *Service) miniButton(chatID int64) tg.InlineButton {
	address := s.MiniAppURL()
	if address == "" {
		return btn("📱 群管小程序 · 待接入", "mini:"+itoa(chatID))
	}
	if chatID != 0 {
		address += "?chat=" + itoa(chatID)
	}
	return tg.InlineButton{Text: "📱 打开群管小程序", WebApp: &tg.WebAppInfo{URL: address}}
}

func (s *Service) showMiniEntry(ctx context.Context, userID int64, messageID int, chatID int64) {
	text := "<b>📱 群管小程序</b>"
	var rows [][]tg.InlineButton
	entry := s.miniButton(chatID)
	if entry.WebApp == nil {
		text += "\n\n平台还需配置公网 HTTPS 地址。现在可以用机器人菜单管理群组和频道。"
	} else {
		rows = append(rows, row(entry))
	}
	back := btn("👥 已管理群组", "groups")
	if chatID != 0 {
		back = btn("🔙 返回管理面板", "home:"+itoa(chatID))
	}
	rows = append(rows, row(back))
	s.present(ctx, userID, userID, messageID, text, keyboard(rows...), chatID)
}

func (s *Service) homeKeyboard() *tg.InlineKeyboard {
	rows := [][]tg.InlineButton{row(s.miniButton(0))}
	if address := s.miniURL("/revive"); address != "" {
		rows = append(rows, row(tg.InlineButton{Text: "🔒 我的受限群聊 · 复活", WebApp: &tg.WebAppInfo{URL: address}}))
	}
	rows = append(rows, row(btn("👥 已管理群组", "groups")))
	if add := s.addTargetRow(); add != nil && !s.store.Policy().PauseJoins {
		rows = append(rows, add)
	}
	rows = append(rows, []tg.InlineButton{btn("🔄 刷新首页", "home")})
	return &tg.InlineKeyboard{InlineKeyboard: rows}
}

func (s *Service) listKeyboard(chats []tg.InlineButton) *tg.InlineKeyboard {
	rows := [][]tg.InlineButton{row(s.miniButton(0))}
	if address := s.miniURL("/revive"); address != "" {
		rows = append(rows, row(tg.InlineButton{Text: "🔒 我的受限群聊 · 复活", WebApp: &tg.WebAppInfo{URL: address}}))
	}
	if kb := two(chats...); kb != nil {
		rows = append(rows, kb.InlineKeyboard...)
	}
	if add := s.addTargetRow(); add != nil && !s.store.Policy().PauseJoins {
		rows = append(rows, add)
	}
	rows = append(rows, []tg.InlineButton{btn("🔄 刷新群组列表", "groups")})
	rows = append(rows, []tg.InlineButton{btn("🔙 返回首页", "home")})
	return &tg.InlineKeyboard{InlineKeyboard: rows}
}

// cachedVisible resolves the list from stored chats and stored admin records only:
// no Telegram call and no write. It is for event-driven redraws, where the event
// itself has just updated those records. It is a display hint, never an authority:
// every button still goes through the live Access check when it is pressed.
func (s *Service) cachedVisible(userID int64) []ChatView {
	chats := s.store.Chats()
	sort.Slice(chats, func(i, j int) bool { return chats[i].ID < chats[j].ID })
	out := []ChatView{}
	for _, c := range chats {
		if c.Type == "private" || c.Removed {
			continue
		}
		a, ok := s.store.Admin(c.ID, userID)
		manager := ok && a.IsManager()
		if !manager {
			continue
		}
		out = append(out, ChatView{Chat: c, ReadOnly: !manager})
	}
	return out
}

// refreshListFor redraws the chat list in place, but only when that list is what the
// user's private panel currently shows. A panel on a chat page or inside a rule
// wizard is left alone. It edits the existing message only: if that message is gone
// a send would push an unsolicited message, so it stays silent instead. It rewrites
// no stored state, since the panel's message and selection are unchanged.
func (s *Service) refreshListFor(ctx context.Context, userID int64) {
	if userID <= 0 || userID == s.botIdentity().ID {
		return
	}
	lock := &s.menuLocks[uint64(userID)%uint64(len(s.menuLocks))]
	lock.Lock()
	defer lock.Unlock()
	p, ok := s.store.Panel(userID)
	if !ok || p.MessageID <= 0 || p.PrivateChatID != userID || p.SelectedChat != 0 || p.RuleStep != "" {
		return
	}
	if raw, ok := s.pages.Load(userID); ok {
		if page, ok := raw.(*menuPage); ok {
			openedGroups := false
			for _, data := range page.buttons {
				if strings.HasPrefix(data, "sel:") {
					openedGroups = true
					break
				}
			}
			if !openedGroups {
				return
			}
		}
	}
	text, kb := s.renderList(userID, s.cachedVisible(userID))
	page := s.prepareMenu(context.WithValue(ctx, menuKey{}, &menuAction{}), userID, 0, kb)
	if _, err := s.tg.EditMessageText(ctx, p.PrivateChatID, p.MessageID, text, kb); err == nil {
		s.publishMenu(userID, p.MessageID, page)
	}
}

// 只刷新和该会话有关的管理人员的列表。
func (s *Service) refreshListsForChat(ctx context.Context, chatID int64) {
	var ids []int64
	for _, a := range s.store.AdminsByChat(chatID) {
		if a.IsManager() {
			ids = append(ids, a.UserID)
		}
	}
	seen := map[int64]bool{}
	for _, id := range ids {
		if id <= 0 || seen[id] {
			continue
		}
		seen[id] = true
		s.refreshListFor(ctx, id)
	}
}
