package core

import (
	"reflect"
	"strings"
	"testing"

	"qunguan/internal/jev"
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
		{"📱 群管小程序 · 待接入"},
		{"👥 添加到群组", "📢 添加到频道"},
		{"🔄 刷新列表"},
	})
	assertMenuCallbacks(t, first.Markup, [][]string{{"mini:0"}, {"", ""}, {"list"}})
	assertAddLinks(t, first.Markup)

	world.join(i5G1, "supergroup", "南港值班群", i5A)
	world.join(i5Ch, "channel", "港务广播", i5A)
	// 入群事件会异步刷新为短回调，重新打开列表后检查可读的导航目标。
	world.say(i5A, "/start")
	groupList := world.panel(i5A)
	assertMenuRows(t, groupList.Markup, [][]string{
		{"📱 群管小程序 · 待接入"},
		{"📢 频道 港务广播", "👥 群 南港值班群"},
		{"👥 添加到群组", "📢 添加到频道"},
		{"🔄 刷新列表"},
	})
	assertMenuCallbacks(t, groupList.Markup, [][]string{
		{"mini:0"},
		{"sel:-1005003", "sel:-1005001"},
		{"", ""},
		{"list"},
	})

	world.click(i5A, i5A, groupList.MessageID, "sel:-1005001")
	home := world.panel(i5A)
	assertMenuRows(t, home.Markup, [][]string{
		{"⏰ 定时消息", "💬 自动回复"},
		{"🤖 进群验证", "🎉 进群欢迎"},
		{"📊 群组统计", "👥 成员管理"},
		{"⚙️ 控制权限", "🌙 夜间模式"},
		{"🔦 发言检查", "📨 反垃圾"},
		{"🔇 违禁词规则", "🎁 抽奖"},
		{"📋 克隆配置", "🔃 切换群"},
		{"📱 群管小程序 · 待接入"},
	})
	assertMenuCallbacks(t, home.Markup, [][]string{
		{"nav:-1005001:schedule", "nav:-1005001:reply"},
		{"nav:-1005001:verify", "nav:-1005001:welcome"},
		{"nav:-1005001:statistics", "nav:-1005001:members"},
		{"nav:-1005001:control", "nav:-1005001:night"},
		{"nav:-1005001:speech", "nav:-1005001:spam"},
		{"nav:-1005001:rules:home:all:0", "nav:-1005001:lottery"},
		{"cl:-1005001:open", "list"},
		{"mini:-1005001"},
	})
	assertBound(t, home.Markup, i5G1)

	world.say(i5A, "/start")
	list := world.panel(i5A)
	world.click(i5A, i5A, list.MessageID, "sel:-1005003")
	channel := world.panel(i5A)
	assertMenuRows(t, channel.Markup, [][]string{
		{"🔃 切换频道", "📱 群管小程序 · 待接入"},
	})
	assertMenuCallbacks(t, channel.Markup, [][]string{
		{"list", "mini:-1005003"},
	})
}

func TestPrivatePanelSubmenuActionsShowSelectedValues(t *testing.T) {
	world := newIssue5(t)
	// 此用例核对已配置模型时的复核入口，使用现有本地夹具。
	world.svc.jev = jev.New(world.srv.URL, "", "demo", 0)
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

	members := show("members")
	assertMenuButton(t, members.Markup, "📈 人数统计", "nav:-1005001:member-stats")
	assertMenuButton(t, members.Markup, "🔒 新成员限制", "nav:-1005001:new-member")
	stats := show("member-stats")
	assertMenuButton(t, stats.Markup, "🔙 返回", "nav:-1005001:members")
	verify := show("verify")
	assertMenuRows(t, verify.Markup, [][]string{
		{"📨 申请审核 · 关", "👤 资料检查 · 关"},
		{"🧩 答题验证 · 关", "⏱ 超时处理"},
		{"🎮 小游戏复活 · 关"}, {"🔙 返回"},
	})
	assertMenuButton(t, verify.Markup, "⏱ 超时处理", "pa:-1005001:verify_failure:v:v")
	assertMenuButton(t, verify.Markup, "📨 申请审核 · 关", "nav:-1005001:joinreq")
	assertMenuButton(t, verify.Markup, "🔙 返回", "home:-1005001")
	profile := show("profile")
	assertMenuRows(t, profile.Markup, [][]string{
		{"昵称：", "✅ 关闭", "仅直接", "直接＋AI"},
		{"简介：", "✅ 关闭", "仅直接", "直接＋AI"},
		{"🔇 违禁词规则", "⚖️ 设置处罚"},
		{"🔙 返回进群验证"},
	})
	quiz := show("quiz")
	assertMenuRows(t, quiz.Markup, [][]string{
		{"答题验证：", "开启", "✅ 关闭"},
		{"✅ 算术", "图片", "网格", "问答", "小游戏", "人机"},
		{"验证时长：", "✅ 1分钟", "5分钟", "10分钟"},
		{"管理员放行：", "开启", "✅ 关闭"},
		{"♻️ 答错提示 · 保留", "♻️ 验证结果 · 30 秒"},
		{"🔙 返回进群验证"},
	})
	assertMenuButton(t, quiz.Markup, "开启", "tg:-1005001:verify:1")
	assertMenuButton(t, quiz.Markup, "✅ 1分钟", "to:-1005001:60")
	assertMenuButton(t, quiz.Markup, "5分钟", "to:-1005001:300")
	assertMenuButton(t, quiz.Markup, "10分钟", "to:-1005001:600")
	revival := show("revival")
	assertMenuRows(t, revival.Markup, [][]string{
		{"小游戏复活：", "开启", "✅ 关闭"},
		{"♻️ 复活结果 · 保留"}, {"🔙 返回进群验证"},
	})
	welcome := show("welcome")
	assertMenuButton(t, welcome.Markup, "♻️ 欢迎消息 · 30 秒", "clean:-1005001:welcome:edit")
	assertMenuButton(t, welcome.Markup, "🔄 恢复默认", "tg:-1005001:welcome_reset")
	spam := show("spam")
	assertMenuButtonPrefix(t, spam.Markup, "跟随反垃圾", "sp:-1005001:ads-spam:")
	assertMenuButtonPrefix(t, spam.Markup, "单独处罚", "sp:-1005001:ads-custom:")
	assertMenuButton(t, spam.Markup, "🧹 群系统消息", "nav:-1005001:system-cleanup")
	for _, screen := range []string{"welcome", "speech"} {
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
	assertMenuButton(t, rules.Markup, "✅ example.com", "mr:v:-1005001:emoji-rule")
	assertMenuButton(t, rules.Markup, "➕ 关键词", "mr:add:-1005001:keyword")
	assertMenuButton(t, rules.Markup, "🔗 网址", "mr:add:-1005001:domain")
	assertMenuButton(t, rules.Markup, "🤖 AI 提示词", "mr:add:-1005001:prompt")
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
	assertMenuButton(t, joinreq.Markup, "直接＋AI", "jr:-1005001:bio:jev:"+snapshot)
	assertMenuButton(t, joinreq.Markup, "🔙 返回进群验证", "nav:-1005001:verify")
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
