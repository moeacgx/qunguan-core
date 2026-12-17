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
		{"⏰ 定时消息", "💬 自动回复"},
		{"🤖 进群验证", "🎉 进群欢迎"},
		{"⚙️ 控制权限", "📨 入群申请审核"},
		{"📊 群组统计", "📈 人数统计"},
		{"🌙 夜间模式", "🔦 发言检查"},
		{"🔇 违禁词规则", "📨 反垃圾"},
		{"🚫 广告识别", "🔒 新成员限制"},
		{"🎁 抽奖"},
		{"🔃 切换群"},
	})
	assertMenuCallbacks(t, home.Markup, [][]string{
		{"nav:-1005001:schedule", "nav:-1005001:reply"},
		{"nav:-1005001:verify", "nav:-1005001:welcome"},
		{"nav:-1005001:control", "nav:-1005001:joinreq"},
		{"nav:-1005001:statistics", "nav:-1005001:members"},
		{"nav:-1005001:night", "nav:-1005001:speech"},
		{"nav:-1005001:rules:home:all:0", "nav:-1005001:spam"},
		{"nav:-1005001:ad", "nav:-1005001:new-member"},
		{"nav:-1005001:lottery"},
		{"list"},
	})
	assertBound(t, home.Markup, i5G1)

	world.say(i5A, "/start")
	list := world.panel(i5A)
	world.click(i5A, i5A, list.MessageID, "sel:-1005003")
	channel := world.panel(i5A)
	assertMenuRows(t, channel.Markup, [][]string{
		{"🔇 违禁词", "🚫 广告识别"},
		{"🔃 切换频道"},
	})
	assertMenuCallbacks(t, channel.Markup, [][]string{
		{"nav:-1005003:keyword", "nav:-1005003:ad"},
		{"list"},
	})
}

func TestPrivatePanelSubmenuActionsShowSelectedValues(t *testing.T) {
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
	assertMenuRows(t, verify.Markup, [][]string{
		{"昵称：", "✅ 关闭", "仅直接", "直接＋JEV"},
		{"个人简介：", "✅ 关闭", "仅直接", "直接＋JEV"},
		{"🔇 违禁词规则", "⚖️ 设置处罚"},
		{"答题验证：", "开启", "✅ 关闭"},
		{"模式：", "✅ 算术", "图片", "网格", "问答"},
		{"验证时长：", "✅ 1分钟", "5分钟", "10分钟"},
		{"超时处理：", "禁言10分钟", "✅ 踢出"},
		{"⚖️ 更多处理方式"}, {"🔙 返回"},
	})
	assertMenuButton(t, verify.Markup, "开启", "tg:-1005001:verify:1")
	assertMenuButton(t, verify.Markup, "✅ 1分钟", "to:-1005001:60")
	assertMenuButton(t, verify.Markup, "5分钟", "to:-1005001:300")
	assertMenuButton(t, verify.Markup, "10分钟", "to:-1005001:600")
	assertMenuButton(t, verify.Markup, "⚖️ 更多处理方式", "pa:-1005001:verify_failure:v:v")
	assertMenuButton(t, verify.Markup, "🔙 返回", "home:-1005001")
	welcome := show("welcome")
	assertMenuButton(t, welcome.Markup, "🔄 恢复默认内容", "tg:-1005001:welcome_reset")
	for _, screen := range []string{"welcome", "ad", "speech"} {
		page := show(screen)
		assertMenuButton(t, page.Markup, "开启", "tg:-1005001:"+screen+":1")
		assertMenuButton(t, page.Markup, "✅ 关闭", "tg:-1005001:"+screen+":0")
		assertMenuButton(t, page.Markup, "🔙 返回", "home:-1005001")
	}
	speech := show("speech")
	assertMenuButton(t, speech.Markup, "🔇 违禁词规则", "nav:-1005001:rules:speech:all:0")

	if _, err := world.st.UpdateSettings(i5G1, func(st *model.Settings) error {
		st.ModerationRules = []model.ModerationRule{{ID: "emoji-rule", Kind: "domain", Pattern: "example.com", Scope: "message", Mode: "direct", Action: "delete"}}
		return nil
	}); err != nil {
		t.Fatalf("seed moderation rule: %v", err)
	}
	rules := show("rules:speech:all:0")
	assertMenuButton(t, rules.Markup, "✅ example.com · 消息 · 删除消息", "mr:v:-1005001:emoji-rule")
	assertMenuButton(t, rules.Markup, "➕ 新增规则", "mr:add:-1005001:message")
	assertMenuButton(t, rules.Markup, "🔙 返回发言检查", "nav:-1005001:speech")

	world.click(i5A, i5A, rules.MessageID, "mr:v:-1005001:emoji-rule")
	detail := world.panel(i5A)
	assertMenuButton(t, detail.Markup, "✏️ 编辑规则", "mr:ed:-1005001:emoji-rule")
	assertMenuButton(t, detail.Markup, "🗑️ 删除", "mr:del:-1005001:emoji-rule")
	assertMenuButton(t, detail.Markup, "🔙 返回规则列表", "nav:-1005001:rules")
	world.click(i5A, i5A, detail.MessageID, "mr:ed:-1005001:emoji-rule")
	edit := world.panel(i5A)
	assertMenuButtonPrefix(t, edit.Markup, "✏️ 修改内容", "mr:pattern:-1005001:")
	assertMenuButtonPrefix(t, edit.Markup, "❌ 取消", "mr:cancel:-1005001:")

	verify = show("verify")
	world.click(i5A, i5A, verify.MessageID, "pa:-1005001:verify_failure:v:v")
	penalty := world.panel(i5A)
	assertMenuButton(t, penalty.Markup, "10分", "pa:-1005001:verify_failure:m10:n")
	assertMenuButton(t, penalty.Markup, "踢出（可重进）", "pa:-1005001:verify_failure:k:n")
	assertMenuButton(t, penalty.Markup, "封禁至解封", "pa:-1005001:verify_failure:b:n")
	assertMenuButton(t, penalty.Markup, "🔙 返回", "nav:-1005001:verify")

	joinreq := show("joinreq")
	snapshot := settingsFingerprint(model.JoinRequestScreening{})
	assertMenuButton(t, joinreq.Markup, "开启", "jr:-1005001:en:1:"+snapshot)
	assertMenuButton(t, joinreq.Markup, "仅直接", "jr:-1005001:nk:direct:"+snapshot)
	assertMenuButton(t, joinreq.Markup, "直接＋JEV", "jr:-1005001:bio:jev:"+snapshot)
	assertMenuButton(t, joinreq.Markup, "🔙 返回", "home:-1005001")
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
