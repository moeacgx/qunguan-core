package core

import (
	"reflect"
	"strings"
	"testing"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

func TestPrivatePanelOutgoingMenusUseConsistentEmoji(t *testing.T) {
	world := newIssue5Bare(t)
	world.say(i5A, "/start")
	first := world.panel(i5A)
	if first.Method != "sendMessage" {
		t.Fatalf("first screen did not send a message: %s", first.Method)
	}
	assertMenuRows(t, first.Markup, [][]string{
		{"👥 添加到群组", "📢 添加到频道"},
		{"🔄 刷新列表"},
	})
	assertMenuCallbacks(t, first.Markup, [][]string{{"", ""}, {"list"}})
	assertAddLinks(t, first.Markup)

	world.join(i5G1, "supergroup", "南港值班群", i5A)
	world.join(i5Ch, "channel", "港务广播", i5A)
	groupList := world.panel(i5A)
	assertMenuRows(t, groupList.Markup, [][]string{
		{"📢 频道 港务广播", "👥 群 南港值班群"},
		{"👥 添加到群组", "📢 添加到频道"},
		{"🔄 刷新列表"},
	})
	assertMenuCallbacks(t, groupList.Markup, [][]string{
		{"sel:-1005003", "sel:-1005001"},
		{"", ""},
		{"list"},
	})

	world.click(i5A, i5A, groupList.MessageID, "sel:-1005001")
	home := world.panel(i5A)
	assertMenuRows(t, home.Markup, [][]string{
		{"🛡️ 入群验证", "👋 欢迎语"},
		{"🔑 关键词", "🚫 广告识别"},
		{"🪪 昵称检查", "📝 简介检查"},
		{"💬 发言检查", "🔒 开关群"},
		{"⚙️ 群权限", "📋 自定义规则"},
		{"⚖️ 违规处罚", "📨 入群申请审核"},
		{"👤 成员处理", "🔄 切换群组"},
		{"↩️ 返回"},
	})
	assertMenuCallbacks(t, home.Markup, [][]string{
		{"nav:-1005001:verify", "nav:-1005001:welcome"},
		{"nav:-1005001:keyword", "nav:-1005001:ad"},
		{"nav:-1005001:nick", "nav:-1005001:bio"},
		{"nav:-1005001:speech", "nav:-1005001:gate"},
		{"nav:-1005001:perms", "nav:-1005001:rules"},
		{"nav:-1005001:penalty", "nav:-1005001:joinreq"},
		{"nav:-1005001:member", "list"},
		{"list"},
	})
	assertBound(t, home.Markup, i5G1)

	world.say(i5A, "/start")
	list := world.panel(i5A)
	world.click(i5A, i5A, list.MessageID, "sel:-1005003")
	channel := world.panel(i5A)
	assertMenuRows(t, channel.Markup, [][]string{
		{"🔑 关键词", "🚫 广告识别"},
		{"🔄 切换", "↩️ 返回"},
	})
	assertMenuCallbacks(t, channel.Markup, [][]string{
		{"nav:-1005003:keyword", "nav:-1005003:ad"},
		{"list", "list"},
	})
}

func TestPrivatePanelSubmenuActionsUseEmojiWithoutChangingCallbacks(t *testing.T) {
	world := newIssue5(t)
	world.say(i5A, "/start")
	list := world.panel(i5A)
	world.click(i5A, i5A, list.MessageID, "sel:-1005001")
	home := world.panel(i5A)
	show := func(screen string) i5Call {
		t.Helper()
		world.reset()
		world.click(i5A, i5A, home.MessageID, "nav:-1005001:"+screen)
		return world.panel(i5A)
	}

	verify := show("verify")
	assertMenuButton(t, verify.Markup, "开启🛡️ 验证", "tg:-1005001:verify")
	assertMenuButton(t, verify.Markup, "⏱️ 超时 60 秒", "to:-1005001")
	assertMenuButton(t, verify.Markup, "⚠️ 失败踢出", "fa:-1005001")
	assertMenuButton(t, verify.Markup, "↩️ 返回", "home:-1005001")

	welcome := show("welcome")
	assertMenuButton(t, welcome.Markup, "开启👋 欢迎语", "tg:-1005001:welcome")
	assertMenuButton(t, welcome.Markup, "🔄 恢复默认文案", "tg:-1005001:welcome_default")
	assertMenuButton(t, welcome.Markup, "↩️ 返回", "home:-1005001")
	for _, item := range []struct{ screen, text, data string }{
		{"keyword", "开启🔑 关键词", "tg:-1005001:keyword"},
		{"ad", "开启🚫 广告识别", "tg:-1005001:ad"},
		{"nick", "开启🪪 昵称检查", "tg:-1005001:nick"},
		{"bio", "开启📝 简介检查", "tg:-1005001:bio"},
		{"speech", "开启💬 发言检查", "tg:-1005001:speech"},
	} {
		page := show(item.screen)
		assertMenuButton(t, page.Markup, item.text, item.data)
		assertMenuButton(t, page.Markup, "↩️ 返回", "home:-1005001")
	}

	gate := show("gate")
	assertMenuButton(t, gate.Markup, "🔒 关闭群发言", "cg:-1005001")
	assertMenuButton(t, gate.Markup, "🔓 恢复关闭前权限", "og:-1005001")
	assertMenuButton(t, gate.Markup, "↩️ 返回", "home:-1005001")

	perms := show("perms")
	assertMenuButton(t, perms.Markup, "● 发言", "pm:-1005001:sm")
	assertMenuButton(t, perms.Markup, "↩️ 返回", "home:-1005001")

	member := show("member")
	assertMenuButton(t, member.Markup, "↩️ 返回", "home:-1005001")

	if _, err := world.st.UpdateSettings(i5G1, func(st *model.Settings) error {
		st.ModerationRules = []model.ModerationRule{{ID: "emoji-rule", Kind: "domain", Pattern: "example.com", Scope: "message", Mode: "direct", Action: "delete"}}
		return nil
	}); err != nil {
		t.Fatalf("seed moderation rule: %v", err)
	}
	rules := show("rules")
	assertMenuButton(t, rules.Markup, "📋 1. 域名 example.com", "mr:v:-1005001:emoji-rule")
	assertMenuButton(t, rules.Markup, "➕ 新增规则", "mr:add:-1005001")
	assertMenuButton(t, rules.Markup, "↩️ 返回", "home:-1005001")

	world.click(i5A, i5A, rules.MessageID, "mr:v:-1005001:emoji-rule")
	detail := world.panel(i5A)
	assertMenuButton(t, detail.Markup, "✏️ 编辑", "mr:ed:-1005001:emoji-rule")
	assertMenuButton(t, detail.Markup, "🗑️ 删除", "mr:del:-1005001:emoji-rule")
	assertMenuButton(t, detail.Markup, "↩️ 返回规则列表", "nav:-1005001:rules")
	world.click(i5A, i5A, detail.MessageID, "mr:ed:-1005001:emoji-rule")
	edit := world.panel(i5A)
	assertMenuButtonPrefix(t, edit.Markup, "⏭️ 保持当前内容", "mr:keep:-1005001:")
	assertMenuButtonPrefix(t, edit.Markup, "❌ 取消", "mr:cancel:-1005001:")

	penalties := show("penalty")
	assertMenuButton(t, penalties.Markup, "🛡️ 验证失败", "pa:-1005001:verify_failure:v:v")
	assertMenuButton(t, penalties.Markup, "🔑 关键词", "pa:-1005001:keyword:v:v")
	assertMenuButton(t, penalties.Markup, "↩️ 返回", "home:-1005001")
	world.click(i5A, i5A, penalties.MessageID, "pa:-1005001:verify_failure:v:v")
	penalty := world.panel(i5A)
	assertMenuButton(t, penalty.Markup, "🔇 禁言 10 分钟", "pa:-1005001:verify_failure:m10:n")
	assertMenuButton(t, penalty.Markup, "👢 踢出可重进", "pa:-1005001:verify_failure:k:n")
	assertMenuButton(t, penalty.Markup, "🚫 封禁至解封", "pa:-1005001:verify_failure:b:n")
	assertMenuButton(t, penalty.Markup, "↩️ 返回", "nav:-1005001:penalty")

	joinreq := show("joinreq")
	assertMenuButton(t, joinreq.Markup, "开启📨 申请审核", "jr:-1005001:en:1:000")
	assertMenuButton(t, joinreq.Markup, "开启🪪 检查昵称", "jr:-1005001:nk:1:000")
	assertMenuButton(t, joinreq.Markup, "开启📝 检查简介", "jr:-1005001:bio:1:000")
	assertMenuButton(t, joinreq.Markup, "↩️ 返回", "home:-1005001")
}

func assertMenuButton(t *testing.T, keyboard *tg.InlineKeyboard, label, callback string) {
	t.Helper()
	for _, row := range keyboard.InlineKeyboard {
		for _, button := range row {
			if button.Text == label && button.CallbackData == callback {
				return
			}
		}
	}
	t.Fatalf("outgoing Telegram keyboard missing button %q with callback %q", label, callback)
}

func assertMenuButtonPrefix(t *testing.T, keyboard *tg.InlineKeyboard, label, callbackPrefix string) {
	t.Helper()
	for _, row := range keyboard.InlineKeyboard {
		for _, button := range row {
			if button.Text == label && strings.HasPrefix(button.CallbackData, callbackPrefix) {
				return
			}
		}
	}
	t.Fatalf("outgoing Telegram keyboard missing button %q with callback prefix %q", label, callbackPrefix)
}

func assertMenuRows(t *testing.T, keyboard *tg.InlineKeyboard, want [][]string) {
	t.Helper()
	if keyboard == nil {
		t.Fatal("outgoing Telegram message has no inline keyboard")
	}
	got := make([][]string, 0, len(keyboard.InlineKeyboard))
	for _, row := range keyboard.InlineKeyboard {
		labels := make([]string, 0, len(row))
		for _, button := range row {
			labels = append(labels, button.Text)
		}
		got = append(got, labels)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("outgoing button rows:\n got: %#v\nwant: %#v", got, want)
	}
}

func assertMenuCallbacks(t *testing.T, keyboard *tg.InlineKeyboard, want [][]string) {
	t.Helper()
	if keyboard == nil {
		t.Fatal("outgoing Telegram message has no inline keyboard")
	}
	got := make([][]string, 0, len(keyboard.InlineKeyboard))
	for _, row := range keyboard.InlineKeyboard {
		callbacks := make([]string, 0, len(row))
		for _, button := range row {
			callbacks = append(callbacks, button.CallbackData)
		}
		got = append(got, callbacks)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("outgoing callback_data:\n got: %#v\nwant: %#v", got, want)
	}
}
