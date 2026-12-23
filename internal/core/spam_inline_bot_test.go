package core

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"qunguan/internal/jev"
	"qunguan/internal/model"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

const (
	inlineBotHandle  = "@zhifurdasdasudasdkoubot"
	inlineBotPayload = "campaign_001 g17980459385063779345f"
	inlineBotSpam    = inlineBotHandle + " " + inlineBotPayload
)

type inlineBotTester struct {
	t      *testing.T
	w      *pwWorld
	nextID int
}

func newInlineBotTester(t *testing.T) *inlineBotTester {
	t.Helper()
	w := newPWWorld(t)
	w.svc.setBotIdentity(tg.User{ID: pwBot, IsBot: true, Username: "Nex321Bot"})
	return &inlineBotTester{t: t, w: w, nextID: 100}
}

func (x *inlineBotTester) message(m *tg.Message) int {
	x.t.Helper()
	x.nextID++
	m.MessageID = x.nextID
	if m.From == nil {
		m.From = &tg.User{ID: pwTarget, FirstName: "路人"}
	}
	if m.Chat.ID == 0 {
		m.Chat = tg.Chat{ID: pwG1, Type: "supergroup", Title: "测试群"}
	}
	x.w.svc.HandleUpdate(context.Background(), tg.Update{Message: m})
	return m.MessageID
}

func (x *inlineBotTester) edit(m *tg.Message) {
	x.t.Helper()
	if m.MessageID == 0 {
		x.nextID++
		m.MessageID = x.nextID
	}
	if m.From == nil {
		m.From = &tg.User{ID: pwTarget, FirstName: "路人"}
	}
	if m.Chat.ID == 0 {
		m.Chat = tg.Chat{ID: pwG1, Type: "supergroup", Title: "测试群"}
	}
	x.w.svc.HandleUpdate(context.Background(), tg.Update{EditedMessage: m})
}

func (x *inlineBotTester) writes() (int, int) {
	x.w.mu.Lock()
	notices := len(x.w.sent)
	x.w.mu.Unlock()
	return x.w.count("deleteMessage") + x.w.count("restrictChatMember") + x.w.count("banChatMember"), notices
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

func mentionEntity(raw, handle string) tg.MessageEntity {
	start := utf16Len(raw[:strings.Index(raw, handle)])
	return tg.MessageEntity{Type: "mention", Offset: start, Length: utf16Len(handle)}
}

func setInlineBotFilter(t *testing.T, w *pwWorld, chatID int64, enabled bool) {
	t.Helper()
	st := w.st.Settings(chatID)
	next := st.AntiSpam
	next.Filters = maps.Clone(next.Filters)
	next.Filters[model.SpamFilterInlineBot] = enabled
	if _, err := w.svc.PatchSettings(context.Background(), pwAdmin, chatID, SettingsPatch{
		AntiSpam: &next, ExpectedAntiSpam: &st.AntiSpam,
	}); err != nil {
		t.Fatalf("patch inline_bot=%v: %v", enabled, err)
	}
}

func TestSpamInlineBotDefaultsAndOptOut(t *testing.T) {
	t.Run("new group defaults on", func(t *testing.T) {
		w := newPWWorld(t)
		if !model.DefaultAntiSpam().Filters[model.SpamFilterInlineBot] {
			t.Fatal("DefaultAntiSpam 未默认开启 inline_bot")
		}
		st := w.st.Settings(pwG1)
		if on, ok := st.AntiSpam.Filters[model.SpamFilterInlineBot]; !ok || !on {
			t.Fatalf("新群 inline_bot 未默认开启: %v", st.AntiSpam.Filters)
		}
	})

	t.Run("legacy state without key defaults on and still blocks", func(t *testing.T) {
		w := newPWWorld(t)
		old := model.DefaultSettings(pwG1)
		old.AntiSpam.Filters = map[string]bool{"link": true}
		path := filepath.Join(t.TempDir(), "state.json")
		raw, err := json.Marshal(map[string]any{
			"chats": map[int64]*model.Chat{pwG1: {
				ID: pwG1, Type: "supergroup", Title: "旧群", BotStatus: "administrator",
				BotPerms: model.AdminFlags{CanManageChat: true, CanDeleteMessages: true, CanRestrictMembers: true},
			}},
			"settings": map[int64]*model.Settings{pwG1: &old},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, raw, 0o644); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(raw), `"inline_bot"`) {
			t.Fatal("旧状态夹具不应包含 inline_bot 键")
		}
		st, err := store.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		got := st.Settings(pwG1)
		if on, ok := got.AntiSpam.Filters[model.SpamFilterInlineBot]; !ok || !on {
			t.Fatalf("旧群读出时 inline_bot 未补为开启: %v", got.AntiSpam.Filters)
		}
		if !got.AntiSpam.Filters["link"] {
			t.Fatal("旧群原有过滤项丢失")
		}
		svc, err := New(st, tg.New(w.srv.URL, "pw-token"), jev.Disabled{}, Options{OwnerID: 1})
		if err != nil {
			t.Fatal(err)
		}
		svc.HandleUpdate(context.Background(), tg.Update{Message: &tg.Message{
			MessageID: 901, From: &tg.User{ID: pwTarget, FirstName: "路人"},
			Chat: tg.Chat{ID: pwG1, Type: "supergroup"}, Text: inlineBotSpam,
		}})
		if n := w.count("deleteMessage"); n != 1 {
			t.Fatalf("旧群默认开启后未拦截: deleteMessage=%d", n)
		}
	})

	t.Run("admin patch disable persists and disables detection", func(t *testing.T) {
		x := newInlineBotTester(t)
		setInlineBotFilter(t, x.w, pwG1, false)
		st := x.w.st.Settings(pwG1)
		if on, ok := st.AntiSpam.Filters[model.SpamFilterInlineBot]; !ok || on {
			t.Fatalf("关闭后仍为开启: %v", st.AntiSpam.Filters)
		}
		reopened, err := store.Open(x.w.path)
		if err != nil {
			t.Fatal(err)
		}
		if on, ok := reopened.Settings(pwG1).AntiSpam.Filters[model.SpamFilterInlineBot]; !ok || on {
			t.Fatalf("重读后 inline_bot 状态丢失: %v", reopened.Settings(pwG1).AntiSpam.Filters)
		}
		writes, notices := x.writes()
		x.message(&tg.Message{
			Text:   inlineBotSpam,
			ViaBot: &tg.User{ID: 999, IsBot: true, Username: "spam_bot"},
			ReplyMarkup: &tg.InlineKeyboard{InlineKeyboard: [][]tg.InlineButton{{{
				Text: "领取", URL: "https://spam.example",
			}}}},
		})
		if afterWrites, afterNotices := x.writes(); afterWrites != writes || afterNotices != notices {
			t.Fatalf("关闭 inline_bot 后仍拦截: writes %d->%d notices %d->%d", writes, afterWrites, notices, afterNotices)
		}
	})

	t.Run("bot panel toggle disables and persists", func(t *testing.T) {
		w := newIssue5(t)
		w.say(i5A, "/start")
		list := w.panel(i5A)
		w.click(i5A, i5A, list.MessageID, "sel:"+itoa(i5G1))
		home := w.panel(i5A)
		w.click(i5A, i5A, home.MessageID, "nav:"+itoa(i5G1)+":spam")
		spam := w.panel(i5A)
		var toggle string
		for _, row := range spam.Markup.InlineKeyboard {
			for _, b := range row {
				if strings.HasPrefix(b.CallbackData, "sp:"+itoa(i5G1)+":filter-inline_bot:") {
					toggle = b.CallbackData
				}
			}
		}
		if toggle == "" {
			t.Fatal("Bot 面板缺少 inline_bot 开关")
		}
		w.click(i5A, i5A, spam.MessageID, toggle)
		st := w.st.Settings(i5G1)
		if on, ok := st.AntiSpam.Filters[model.SpamFilterInlineBot]; !ok || on {
			t.Fatalf("面板关闭后状态不正确: %v", st.AntiSpam.Filters)
		}
		if got := w.st.Settings(i5G1).AntiSpam.Filters[model.SpamFilterInlineBot]; got {
			t.Fatal("面板关闭后重读又变回开启")
		}
	})
}

func TestSpamInlineBotViaBotAndButtons(t *testing.T) {
	t.Run("external via_bot with short text blocked", func(t *testing.T) {
		x := newInlineBotTester(t)
		x.message(&tg.Message{
			Text:   "1",
			ViaBot: &tg.User{ID: 999, IsBot: true, Username: "spam_bot"},
		})
		if n := x.w.count("deleteMessage"); n != 1 {
			t.Fatalf("外部 via_bot 文本消息未拦截: deleteMessage=%d", n)
		}
	})

	t.Run("external via_bot with empty text blocked", func(t *testing.T) {
		x := newInlineBotTester(t)
		x.message(&tg.Message{
			ViaBot: &tg.User{ID: 999, IsBot: true, Username: "spam_bot"},
		})
		if n := x.w.count("deleteMessage"); n != 1 {
			t.Fatalf("外部 via_bot 空正文消息未拦截: deleteMessage=%d", n)
		}
	})

	t.Run("self via_bot allowed", func(t *testing.T) {
		x := newInlineBotTester(t)
		x.message(&tg.Message{
			Text:   "1",
			ViaBot: &tg.User{ID: pwBot, IsBot: true, Username: "Nex321Bot"},
		})
		if writes, notices := x.writes(); writes != 0 || notices != 0 {
			t.Fatalf("本机器人 via_bot 被误伤: writes=%d notices=%d", writes, notices)
		}
	})

	t.Run("inline button menu blocked", func(t *testing.T) {
		x := newInlineBotTester(t)
		x.message(&tg.Message{
			Text: "点击领取",
			ReplyMarkup: &tg.InlineKeyboard{InlineKeyboard: [][]tg.InlineButton{{{
				Text: "领取", URL: "https://spam.example",
			}}}},
		})
		if n := x.w.count("deleteMessage"); n != 1 {
			t.Fatalf("外部引流按钮菜单未拦截: deleteMessage=%d", n)
		}
	})

	t.Run("automatic forward button message allowed", func(t *testing.T) {
		x := newInlineBotTester(t)
		x.message(&tg.Message{
			Text:             "频道自动转发",
			AutomaticForward: true,
			ReplyMarkup: &tg.InlineKeyboard{InlineKeyboard: [][]tg.InlineButton{{{
				Text: "查看", URL: "https://example.com",
			}}}},
		})
		if writes, notices := x.writes(); writes != 0 || notices != 0 {
			t.Fatalf("关联频道自动转发被误伤: writes=%d notices=%d", writes, notices)
		}
	})
}

func TestSpamInlineBotMentionTriggers(t *testing.T) {
	t.Run("mention with and without entities", func(t *testing.T) {
		for _, withEntity := range []bool{true, false} {
			x := newInlineBotTester(t)
			m := &tg.Message{Text: inlineBotSpam}
			if withEntity {
				m.Entities = []tg.MessageEntity{mentionEntity(inlineBotSpam, inlineBotHandle)}
			}
			x.message(m)
			if n := x.w.count("deleteMessage"); n != 1 {
				t.Fatalf("实体=%v 的 @外部bot 乱码未拦截: deleteMessage=%d", withEntity, n)
			}
		}
	})

	t.Run("prefix with emoji uses utf16 offset", func(t *testing.T) {
		raw := "🔥 大家好 " + inlineBotHandle + " g17980459385063779345f"
		entity := mentionEntity(raw, inlineBotHandle)
		spans := botMentionSpans(raw, []tg.MessageEntity{entity})
		if len(spans) != 1 || spans[0].name != inlineBotHandle || raw[spans[0].start:spans[0].end] != inlineBotHandle {
			t.Fatalf("UTF-16 偏移映射错误: %+v", spans)
		}
		x := newInlineBotTester(t)
		x.message(&tg.Message{Text: raw, Entities: []tg.MessageEntity{entity}})
		if n := x.w.count("deleteMessage"); n != 1 {
			t.Fatalf("emoji 前缀 + @外部bot 参数未拦截: deleteMessage=%d", n)
		}
	})

	t.Run("normal mentions allowed", func(t *testing.T) {
		x := newInlineBotTester(t)
		for _, text := range []string{
			"大家可以用 @BotFather 创建机器人",
			"@helperbot 你好，怎么用",
			"@my_music_bot hello world",
			"@helperbot congratulations",
			"@helperbot please check documentation",
			"@helperbot how to change configuration",
			"@helperbot self-service",
			"@helperbot t.me/example123",
			"@helperbot github.com/org/repo123",
			"@helperbot 123pan.com",
			"@helperbot 12306.cn",
			"https://example.com/@helperbot/campaign_001",
			"@SomeToolBot https://github.com/org/repo123",
			"@Nex321Bot campaign_001 g17980459385063779345f",
		} {
			beforeWrites, beforeNotices := x.writes()
			m := &tg.Message{Text: text}
			if strings.HasPrefix(text, "https://") {
				m.Entities = []tg.MessageEntity{{Type: "url", Offset: 0, Length: utf16Len(text)}}
			}
			x.message(m)
			if writes, notices := x.writes(); writes != beforeWrites || notices != beforeNotices {
				t.Fatalf("正常提及被误伤 %q: writes %d->%d notices %d->%d", text, beforeWrites, writes, beforeNotices, notices)
			}
		}
	})

	t.Run("edited message blocked", func(t *testing.T) {
		x := newInlineBotTester(t)
		id := x.message(&tg.Message{Text: "大家好"})
		x.edit(&tg.Message{MessageID: id, Text: inlineBotSpam})
		if n := x.w.count("deleteMessage"); n != 1 {
			t.Fatalf("编辑为 @外部bot 乱码未拦截: deleteMessage=%d", n)
		}
	})

	t.Run("admin and allow list exempt", func(t *testing.T) {
		x := newInlineBotTester(t)
		x.message(&tg.Message{
			From:   &tg.User{ID: pwAdmin, FirstName: "管"},
			Text:   inlineBotSpam,
			ViaBot: &tg.User{ID: 999, IsBot: true, Username: "spam_bot"},
		})
		if writes, notices := x.writes(); writes != 0 || notices != 0 {
			t.Fatalf("管理员未豁免: writes=%d notices=%d", writes, notices)
		}
		x.w.settings(pwG1, func(s *model.Settings) {
			s.AntiSpam.Allow = []int64{pwTarget}
		})
		x.message(&tg.Message{
			Text:   inlineBotSpam,
			ViaBot: &tg.User{ID: 999, IsBot: true, Username: "spam_bot"},
		})
		if writes, notices := x.writes(); writes != 0 || notices != 0 {
			t.Fatalf("白名单成员未豁免: writes=%d notices=%d", writes, notices)
		}
	})
}
