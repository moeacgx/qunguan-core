package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

const (
	g1      int64 = -1001001
	g2      int64 = -1001002
	channel int64 = -1002001
	botID   int64 = 900000001
	adminA  int64 = 2001
	adminB  int64 = 2002
	member  int64 = 3001
	ownerID int64 = 7000000001
)

var (
	app  = env("APP", "http://127.0.0.1:18110")
	sim  = env("SIM", "http://127.0.0.1:18111")
	jev  = env("JEV", "http://127.0.0.1:18112")
	data = os.Getenv("QG_DATA_FILE")
)

func main() {
	if data == "" {
		fatal("需要 QG_DATA_FILE")
	}
	waitReady()
	seed()
	announce()
	adminFlow()
	webShare()
	isolation()
	channelUI()
	staleButton()
	verifyAll()
	jevFlow()
	commands()
	gateAndPerms()
	revoke()
	bareLogin()
	fmt.Println("ALL PASS")
}

func waitReady() {
	deadline := time.Now().Add(20 * time.Second)
	var last error
	for time.Now().Before(deadline) {
		if err := ping(sim + "/sim/ready"); err != nil {
			last = err
			time.Sleep(200 * time.Millisecond)
			continue
		}
		if err := ping(jev + "/ready"); err != nil {
			last = err
			time.Sleep(200 * time.Millisecond)
			continue
		}
		if err := ping(app + "/api/auth/config"); err != nil {
			last = err
			time.Sleep(200 * time.Millisecond)
			continue
		}
		fmt.Println("PASS ready")
		return
	}
	fatal("服务没起来: %v", last)
}

func seed() {
	must(post(sim+"/sim/chat", map[string]any{"id": g1, "type": "supergroup", "title": "南港值班群"}))
	must(post(sim+"/sim/chat", map[string]any{"id": g2, "type": "supergroup", "title": "北岸通知群"}))
	must(post(sim+"/sim/chat", map[string]any{"id": channel, "type": "channel", "title": "港务广播"}))
	for _, id := range []int64{g1, g2, channel} {
		memberSet(id, botID, "群管", "administrator", true, true, true, true)
	}
	memberSet(g1, adminA, "甲", "administrator", false, true, true, true)
	memberSet(g2, adminB, "乙", "administrator", false, true, true, true)
	memberSet(channel, adminA, "甲", "administrator", false, true, true, true)
	memberSet(g1, member, "成员", "member", false, false, false, false)
	fmt.Println("PASS seed")
}

func memberSet(chat int64, user int64, name, status string, bot, restrict, del, manage bool) {
	must(post(sim+"/sim/member", map[string]any{
		"chat_id": chat, "status": status,
		"user":                 map[string]any{"id": user, "first_name": name, "is_bot": bot},
		"can_restrict_members": restrict, "can_delete_messages": del,
		"can_manage_chat": manage, "can_change_info": manage,
		"can_invite_users": manage, "can_pin_messages": manage,
	}))
}

func announce() {
	bot := tg.User{ID: botID, IsBot: true, FirstName: "群管"}
	for _, c := range []tg.Chat{
		{ID: g1, Type: "supergroup", Title: "南港值班群"},
		{ID: g2, Type: "supergroup", Title: "北岸通知群"},
		{ID: channel, Type: "channel", Title: "港务广播"},
	} {
		resetCalls()
		inject(tg.Update{MyChatMember: &tg.ChatMemberUpdated{
			Chat: c, From: tg.User{ID: adminA, FirstName: "甲"},
			OldChatMember: tg.ChatMember{Status: "left", User: bot},
			NewChatMember: tg.ChatMember{Status: "administrator", User: bot, CanRestrictMembers: true, CanDeleteMessages: true, CanManageChat: true, CanChangeInfo: true, CanInviteUsers: true, CanPinMessages: true},
		}})
		waitCall("getChatAdministrators", func(m map[string]any) bool { return num(m["chat_id"]) == c.ID }, 8*time.Second)
	}
	fmt.Println("PASS bot joined")
}

func adminFlow() {
	resetCalls()
	inject(textUpdate(adminA, adminA, "private", "甲", "/start", 1))
	body := waitCall("sendMessage", func(m map[string]any) bool {
		return num(m["chat_id"]) == adminA && strings.Contains(str(m["text"]), "群管助手")
	}, 8*time.Second)
	text := str(body["text"])
	if strings.Contains(text, "次元") {
		fatal("文案不应抄用次元猫")
	}
	if !strings.Contains(text, "不需要打开网页") {
		fatal("私聊引导应说明不必依赖网页: %s", text)
	}
	rows := keyboard(body)
	assertTwoCol(rows)
	joined := joinButtons(rows)
	for _, want := range []string{"南港值班群", "港务广播"} {
		if !strings.Contains(joined, want) {
			fatal("选择按钮缺少 %s: %s", want, joined)
		}
	}
	if strings.Contains(joined, "北岸") {
		fatal("甲不应看到乙的群")
	}
	if strings.Contains(joined, "抽奖") || strings.Contains(joined, "积分") || strings.Contains(joined, "克隆") {
		fatal("出现了禁用功能按钮")
	}
	resetCalls()
	inject(cb(adminA, "甲", "sel:-1001001", 10))
	home := waitCall("editMessageText", func(m map[string]any) bool {
		return strings.Contains(str(m["text"]), "南港值班群") && strings.Contains(str(m["text"]), "-1001001")
	}, 8*time.Second)
	hrows := keyboard(home)
	assertTwoCol(hrows)
	htext := joinButtons(hrows)
	for _, want := range []string{"定时消息", "自动回复", "抽奖", "进群验证", "进群欢迎", "控制权限", "入群申请审核", "群组统计", "人数统计", "夜间模式", "发言检查", "违禁词", "反垃圾", "昵称检查", "简介检查", "广告识别", "切换群"} {
		if !strings.Contains(htext, want) {
			fatal("群面板缺少 %s: %s", want, htext)
		}
	}
	resetCalls()
	inject(cb(adminA, "甲", "tg:-1001001:welcome", 11))
	wel := waitCall("editMessageText", func(m map[string]any) bool {
		return strings.Contains(str(m["text"]), "进群欢迎") && strings.Contains(str(m["text"]), "<b>状态：</b>开启")
	}, 8*time.Second)
	_ = wel
	fmt.Println("PASS private panel")
}

func webShare() {
	a := login(adminA)
	view := getJSON(a, fmt.Sprintf("%s/api/chats/%d", app, g1))
	st := view["settings"].(map[string]any)
	if st["welcome_enabled"] != true {
		fatal("网页没看到私聊打开的欢迎语")
	}
	code, _ := put(a, fmt.Sprintf("%s/api/chats/%d/settings", app, g1), map[string]any{
		"welcome_enabled": true,
		"welcome_text":    "港口值班，先看置顶。",
		"chat_id":         g2,
		"user_id":         ownerID,
	})
	if code != 200 {
		fatal("甲保存设置失败 %d", code)
	}
	again := getJSON(a, fmt.Sprintf("%s/api/chats/%d", app, g1))
	if again["settings"].(map[string]any)["welcome_text"] != "港口值班，先看置顶。" {
		fatal("刷新后欢迎语没保住")
	}
	b := login(adminB)
	g2view := getJSON(b, fmt.Sprintf("%s/api/chats/%d", app, g2))
	if strings.Contains(fmt.Sprint(g2view["settings"].(map[string]any)["welcome_text"]), "港口值班") {
		fatal("改群1时群2的欢迎语被改了")
	}
	resetCalls()
	inject(cb(adminA, "甲", "nav:-1001001:welcome", 12))
	waitCall("editMessageText", func(m map[string]any) bool {
		return strings.Contains(str(m["text"]), "港口值班，先看置顶。")
	}, 8*time.Second)
	code, _ = put(a, fmt.Sprintf("%s/api/chats/%d/settings", app, g2), map[string]any{"welcome_enabled": true})
	if code != 403 {
		fatal("甲改乙的群应是 403，得到 %d", code)
	}
	fmt.Println("PASS web shares state")
}

func isolation() {
	resetCalls()
	inject(cb(adminA, "甲", "sel:-1001002", 13))
	ans := waitCall("answerCallbackQuery", func(m map[string]any) bool {
		return str(m["text"]) != ""
	}, 8*time.Second)
	if showAlert, ok := ans["show_alert"].(bool); !ok || !showAlert {
		fatal("越权按钮应提示")
	}
	b := login(adminB)
	view := getJSON(b, fmt.Sprintf("%s/api/chats/%d", app, g2))
	if view["settings"].(map[string]any)["welcome_enabled"] == true {
		fatal("越权选择改动了群2")
	}
	resetCalls()
	inject(textUpdate(adminB, adminB, "private", "乙", "/start", 2))
	body := waitCall("sendMessage", func(m map[string]any) bool { return num(m["chat_id"]) == adminB }, 8*time.Second)
	got := joinButtons(keyboard(body))
	if !strings.Contains(got, "北岸通知群") || strings.Contains(got, "南港") || strings.Contains(got, "港务") {
		fatal("乙的列表不对: %s", got)
	}
	resetCalls()
	inject(textUpdate(member, member, "private", "成员", "/start", 3))
	empty := waitCall("sendMessage", func(m map[string]any) bool {
		return num(m["chat_id"]) == member && strings.Contains(str(m["text"]), "还没有可管理")
	}, 8*time.Second)
	if len(keyboard(empty)) != 0 {
		fatal("普通成员不应有管理按钮")
	}
	own := login(ownerID)
	list := getJSON(own, app+"/api/chats")
	raw, _ := json.Marshal(list)
	for _, id := range []string{"-1001001", "-1001002", "-1002001"} {
		if !strings.Contains(string(raw), id) {
			fatal("所有者没看到 %s: %s", id, raw)
		}
	}
	code, _ := put(own, fmt.Sprintf("%s/api/chats/%d/settings", app, g1), map[string]any{"ad_enabled": true})
	if code != 403 {
		fatal("所有者不应能改设置，得到 %d", code)
	}
	fmt.Println("PASS isolation and owner view")
}

func channelUI() {
	resetCalls()
	inject(cb(adminA, "甲", "sel:-1002001", 14))
	body := waitCall("editMessageText", func(m map[string]any) bool {
		return strings.Contains(str(m["text"]), "港务广播")
	}, 8*time.Second)
	got := joinButtons(keyboard(body))
	assertTwoCol(keyboard(body))
	if !strings.Contains(got, "违禁词") || !strings.Contains(got, "广告识别") {
		fatal("频道面板缺违禁词/广告: %s", got)
	}
	for _, banned := range []string{"进群验证", "进群欢迎", "入群验证", "欢迎语", "昵称", "简介", "发言检查", "开关群", "群权限", "成员处理"} {
		if strings.Contains(got, banned) {
			fatal("频道面板出现群功能 %s", banned)
		}
	}
	resetCalls()
	inject(cb(adminA, "甲", "nav:-1002001:verify", 15))
	ans := waitCall("answerCallbackQuery", func(m map[string]any) bool {
		return strings.Contains(str(m["text"]), "频道")
	}, 8*time.Second)
	_ = ans
	a := login(adminA)
	code, _ := put(a, fmt.Sprintf("%s/api/chats/%d/settings", app, channel), map[string]any{"verify_enabled": true})
	if code != 403 {
		fatal("频道打开验证应拒绝，得到 %d", code)
	}
	code, _ = put(a, fmt.Sprintf("%s/api/chats/%d/settings", app, channel), map[string]any{"keyword_enabled": false, "ad_enabled": false, "keywords": []string{}})
	if code != 200 {
		fatal("频道关键词设置失败 %d", code)
	}
	fmt.Println("PASS channel differs from group")
}

func staleButton() {
	resetCalls()
	inject(cb(adminA, "甲", "tg:-1001001:keyword", 16))
	waitCall("editMessageText", func(m map[string]any) bool {
		return strings.Contains(str(m["text"]), "违禁词") && strings.Contains(str(m["text"]), "<b>状态：</b>开启") && strings.Contains(fmt.Sprint(m["reply_markup"]), "home:-1001001")
	}, 8*time.Second)
	a := login(adminA)
	ch := getJSON(a, fmt.Sprintf("%s/api/chats/%d", app, channel))
	if ch["settings"].(map[string]any)["keyword_enabled"] == true {
		fatal("操作群1的旧按钮改动了频道")
	}
	fmt.Println("PASS stale button hits only its chat")
}

func verifyAll() {
	a := login(adminA)
	setVerify(a, "image", 60, "kick", "", nil)
	resetCalls()
	image := privateChallenge(3101, "图验")
	photo := waitCall("sendPhoto", func(m map[string]any) bool { return num(m["chat_id"]) == 3101 }, 8*time.Second)
	if num(photo["photo_bytes"]) < 50 {
		fatal("图片验证没有发出图片")
	}
	ans := image.Answer
	if ans == "" || strings.Contains(str(photo["caption"]), ans) {
		fatal("验证码不应出现在说明里")
	}
	resetCalls()
	inject(textUpdate(3102, 3102, "private", "旁人", "/verify "+image.ID+" "+ans, 410))
	time.Sleep(400 * time.Millisecond)
	if callHas("sendMessage", "验证通过") {
		fatal("别人发出正确答案不应通过验证")
	}
	inject(textUpdate(3101, 3101, "private", "图验", "/verify "+image.ID+" NOPE", 411))
	waitCall("sendMessage", func(m map[string]any) bool { return strings.Contains(str(m["text"]), "答案不对") }, 8*time.Second)
	if callHas("banChatMember", "") {
		fatal("答错一次不应踢出")
	}
	resetCalls()
	inject(textUpdate(3101, 3101, "private", "图验", "/verify "+image.ID+" "+ans, 412))
	waitCall("sendMessage", func(m map[string]any) bool { return strings.Contains(str(m["text"]), "验证通过") }, 8*time.Second)
	lift := waitCall("restrictChatMember", func(m map[string]any) bool {
		return num(m["user_id"]) == 3101 && permBool(m, "can_send_messages")
	}, 8*time.Second)
	_ = lift
	fmt.Println("PASS image verify")

	setVerify(a, "grid", 60, "kick", "", nil)
	resetCalls()
	grid := privateChallenge(3103, "格验")
	msg := waitCall("sendMessage", func(m map[string]any) bool {
		return strings.Contains(str(m["text"]), "请点选")
	}, 8*time.Second)
	word := regexp.MustCompile(`请点选「(.+?)」`).FindStringSubmatch(str(msg["text"]))
	if len(word) != 2 {
		fatal("网格提示无法解析: %s", str(msg["text"]))
	}
	var data string
	for _, row := range keyboard(msg) {
		for _, b := range row {
			if b.Text == word[1] {
				data = b.Data
			}
		}
	}
	if data == "" {
		fatal("没有与提示匹配的格子")
	}
	resetCalls()
	inject(cb(adminA, "甲", data, 20))
	waitCall("answerCallbackQuery", func(m map[string]any) bool {
		return strings.Contains(str(m["text"]), "不是给你的")
	}, 8*time.Second)
	if callHas("sendMessage", "验证通过") {
		fatal("管理员不能替成员通过验证")
	}
	resetCalls()
	inject(cb(3103, "格验", data, grid.PrivateMessageID))
	waitCall("sendMessage", func(m map[string]any) bool { return strings.Contains(str(m["text"]), "验证通过") }, 8*time.Second)
	fmt.Println("PASS grid verify")

	setVerify(a, "math", 60, "kick", "", nil)
	resetCalls()
	quiz := privateChallenge(3104, "算验")
	math := waitCall("sendMessage", func(m map[string]any) bool { return strings.Contains(str(m["text"]), "= ?") }, 8*time.Second)
	parts := regexp.MustCompile(`(\d+)\s*([+\-])\s*(\d+)`).FindStringSubmatch(str(math["text"]))
	if len(parts) != 4 {
		fatal("算术题无法解析: %s", str(math["text"]))
	}
	x, _ := strconv.Atoi(parts[1])
	y, _ := strconv.Atoi(parts[3])
	expect := x + y
	if parts[2] == "-" {
		expect = x - y
	}
	found := false
	for _, row := range keyboard(math) {
		assertTwoCol([][]button{row})
		for _, b := range row {
			if b.Text == strconv.Itoa(expect) {
				found = true
			}
		}
	}
	if !found {
		fatal("算术按钮没有正确答案 %d", expect)
	}
	resetCalls()
	inject(textUpdate(3104, 3104, "private", "算验", "/verify "+quiz.ID+" "+strconv.Itoa(expect), 420))
	waitCall("sendMessage", func(m map[string]any) bool { return strings.Contains(str(m["text"]), "验证通过") }, 8*time.Second)
	fmt.Println("PASS math verify")

	setVerify(a, "qa", 60, "kick", "本群值班台的标记是什么", []string{"灯塔"})
	resetCalls()
	qa := privateChallenge(3105, "问答")
	waitCall("sendMessage", func(m map[string]any) bool { return strings.Contains(str(m["text"]), "值班台") }, 8*time.Second)
	resetCalls()
	inject(textUpdate(3105, 3105, "private", "问答", "/verify "+qa.ID+" 不知道", 430))
	waitCall("sendMessage", func(m map[string]any) bool { return strings.Contains(str(m["text"]), "答案不对") }, 8*time.Second)
	inject(textUpdate(3105, 3105, "private", "问答", "/verify "+qa.ID+" 灯塔", 431))
	waitCall("sendMessage", func(m map[string]any) bool { return strings.Contains(str(m["text"]), "验证通过") }, 8*time.Second)
	fmt.Println("PASS qa verify")

	setVerify(a, "qa", 60, "kick", "", nil)
	resetCalls()
	joinMember(3106, "缺题")
	time.Sleep(800 * time.Millisecond)
	if callUser("restrictChatMember", 3106) {
		fatal("问答没配置却限制了成员")
	}
	logs := logsOf(a, g1)
	if !strings.Contains(logs, "manual_review") {
		fatal("缺资料应留下跳过记录: %s", logs)
	}
	fmt.Println("PASS incomplete qa does not punish")

	setVerify(a, "math", 1, "kick", "", nil)
	resetCalls()
	joinMember(3107, "超时")
	waitCall("sendMessage", func(m map[string]any) bool { return strings.Contains(joinButtons(keyboard(m)), "去私聊验证") }, 8*time.Second)
	waitCall("banChatMember", func(m map[string]any) bool { return num(m["user_id"]) == 3107 }, 8*time.Second)
	fmt.Println("PASS verify timeout kicks")
	setVerifyOff(a)
}

func jevFlow() {
	a := login(adminA)
	must(post(jev+"/admin/mode", map[string]any{"mode": "ok"}))
	must(post(jev+"/admin/rules", map[string]any{"rules": []map[string]string{
		{"kind": "ad", "contains": "ADTOKEN", "action": "delete"},
		{"kind": "keyword", "contains": "禁词甲", "action": "delete"},
		{"kind": "nickname", "contains": "坏名字", "action": "mute"},
		{"kind": "bio", "contains": "广告简介", "action": "mute"},
		{"kind": "mute_decision", "contains": "骂人", "action": "mute"},
		{"kind": "ad", "contains": "CHANNELMUTE", "action": "mute"},
	}}))
	code, _ := put(a, fmt.Sprintf("%s/api/chats/%d/settings", app, g1), map[string]any{
		"ad_enabled": true, "keyword_enabled": false, "nickname_enabled": false, "bio_enabled": false, "message_check_enabled": false,
	})
	if code != 200 {
		fatal("打开广告识别失败 %d", code)
	}
	resetCalls()
	inject(groupText(member, "成员", "普通问好", 500))
	time.Sleep(700 * time.Millisecond)
	if callHas("deleteMessage", "") || callUser("restrictChatMember", member) {
		fatal("普通消息被误罚")
	}
	resetCalls()
	inject(groupText(member, "成员", "请看 ADTOKEN", 501))
	waitCall("deleteMessage", func(m map[string]any) bool { return num(m["message_id"]) == 501 }, 8*time.Second)
	if callUser("restrictChatMember", member) || callUser("banChatMember", member) {
		fatal("删除判定不应升级成禁言或踢出")
	}
	must(post(jev+"/admin/mode", map[string]any{"mode": "500"}))
	resetCalls()
	inject(groupText(member, "成员", "再看 ADTOKEN", 502))
	time.Sleep(1200 * time.Millisecond)
	if callMsg("deleteMessage", 502) || callUser("restrictChatMember", member) || callUser("banChatMember", member) {
		fatal("模型 500 时仍处罚了")
	}
	logs := logsOf(a, g1)
	if !strings.Contains(logs, "skipped_unavailable") || !strings.Contains(logs, "local-jev-stub") {
		fatal("失败记录应标明接口不可用且来源是 stub: %s", logs)
	}
	must(post(jev+"/admin/mode", map[string]any{"mode": "ok"}))
	_, _ = put(a, fmt.Sprintf("%s/api/chats/%d/settings", app, g1), map[string]any{
		"keyword_enabled": true, "keywords": []string{}, "ad_enabled": false,
	})
	resetCalls()
	inject(groupText(member, "成员", "禁词甲出现了", 503))
	time.Sleep(800 * time.Millisecond)
	if callMsg("deleteMessage", 503) {
		fatal("空词表不应本地处罚")
	}
	_, _ = put(a, fmt.Sprintf("%s/api/chats/%d/settings", app, g1), map[string]any{
		"keyword_enabled": true, "keywords": []string{"禁词甲"}, "ad_enabled": false,
	})
	resetCalls()
	inject(groupText(member, "成员", "这里有禁词甲", 504))
	waitCall("deleteMessage", func(m map[string]any) bool { return num(m["message_id"]) == 504 }, 8*time.Second)
	resetCalls()
	inject(groupText(adminA, "甲", "管理员说 ADTOKEN 禁词甲", 505))
	time.Sleep(700 * time.Millisecond)
	if callMsg("deleteMessage", 505) {
		fatal("管理员发言不应被罚")
	}
	_, _ = put(a, fmt.Sprintf("%s/api/chats/%d/settings", app, g1), map[string]any{
		"keyword_enabled": false, "nickname_enabled": true, "bio_enabled": false, "ad_enabled": false,
	})
	resetCalls()
	joinMember(3201, "坏名字")
	waitCall("restrictChatMember", func(m map[string]any) bool { return num(m["user_id"]) == 3201 }, 8*time.Second)
	_, _ = put(a, fmt.Sprintf("%s/api/chats/%d/settings", app, g1), map[string]any{
		"nickname_enabled": false, "bio_enabled": true,
	})
	resetCalls()
	joinMember(3202, "无简介")
	time.Sleep(900 * time.Millisecond)
	if callUser("restrictChatMember", 3202) || callUser("banChatMember", 3202) {
		fatal("没有简介却处罚了")
	}
	if !strings.Contains(logsOf(a, g1), "skipped_missing") {
		fatal("简介缺失应跳过")
	}
	must(post(sim+"/sim/bio", map[string]any{"user_id": 3203, "bio": "个人广告简介"}))
	resetCalls()
	joinMember(3203, "有简介")
	waitCall("restrictChatMember", func(m map[string]any) bool { return num(m["user_id"]) == 3203 }, 8*time.Second)
	must(post(jev+"/admin/mode", map[string]any{"mode": "500"}))
	_, _ = put(a, fmt.Sprintf("%s/api/chats/%d/settings", app, g1), map[string]any{
		"nickname_enabled": true, "bio_enabled": false,
	})
	resetCalls()
	joinMember(3204, "坏名字乙")
	time.Sleep(1200 * time.Millisecond)
	if callUser("restrictChatMember", 3204) || callUser("banChatMember", 3204) {
		fatal("昵称判断失败时误罚")
	}
	must(post(jev+"/admin/mode", map[string]any{"mode": "ok"}))
	_, _ = put(a, fmt.Sprintf("%s/api/chats/%d/settings", app, channel), map[string]any{"ad_enabled": true, "keyword_enabled": false})
	resetCalls()
	inject(tg.Update{ChannelPost: &tg.Message{
		MessageID: 600, Chat: tg.Chat{ID: channel, Type: "channel", Title: "港务广播"}, Text: "频道 ADTOKEN",
	}})
	waitCall("deleteMessage", func(m map[string]any) bool {
		return num(m["chat_id"]) == channel && num(m["message_id"]) == 600
	}, 8*time.Second)
	resetCalls()
	inject(tg.Update{ChannelPost: &tg.Message{
		MessageID: 601, Chat: tg.Chat{ID: channel, Type: "channel", Title: "港务广播"}, Text: "频道 CHANNELMUTE",
	}})
	time.Sleep(900 * time.Millisecond)
	if callUser("banChatMember", 0) || callHas("restrictChatMember", "") || callMsg("deleteMessage", 601) {
		fatal("频道不应把禁言判定变成封禁或删帖以外的处罚，且禁言不应被改判成删除")
	}
	fmt.Println("PASS jev fail-open and verdicts")
}

func commands() {
	memberSet(g1, 3099, "路人", "member", false, false, false, false)
	resetCalls()
	inject(tg.Update{Message: &tg.Message{
		MessageID: 700,
		From:      &tg.User{ID: adminA, FirstName: "甲"},
		Chat:      tg.Chat{ID: g1, Type: "supergroup", Title: "南港值班群"},
		Text:      "/mute 15",
		ReplyToMessage: &tg.Message{
			MessageID: 699, From: &tg.User{ID: 3099, FirstName: "路人"},
			Chat: tg.Chat{ID: g1, Type: "supergroup"}, Text: "在",
		},
	}})
	waitCall("restrictChatMember", func(m map[string]any) bool { return num(m["user_id"]) == 3099 }, 8*time.Second)
	resetCalls()
	inject(groupText(member, "成员", "/kick 3099", 701))
	time.Sleep(700 * time.Millisecond)
	if callHas("banChatMember", "") || callHas("restrictChatMember", "") {
		fatal("普通成员的管理命令发出了处罚")
	}
	waitCall("sendMessage", func(m map[string]any) bool {
		return strings.Contains(str(m["text"]), "没有") || strings.Contains(str(m["text"]), "拒绝") || strings.Contains(str(m["text"]), "权限")
	}, 8*time.Second)
	resetCalls()
	inject(tg.Update{Message: &tg.Message{
		MessageID: 702, From: &tg.User{ID: adminA, FirstName: "甲"},
		Chat: tg.Chat{ID: g1, Type: "supergroup", Title: "南港值班群"}, Text: "/kick",
		ReplyToMessage: &tg.Message{MessageID: 698, From: &tg.User{ID: 3099, FirstName: "路人"}, Chat: tg.Chat{ID: g1, Type: "supergroup"}},
	}})
	waitCall("banChatMember", func(m map[string]any) bool { return num(m["user_id"]) == 3099 }, 8*time.Second)
	waitCall("unbanChatMember", func(m map[string]any) bool { return num(m["user_id"]) == 3099 }, 8*time.Second)
	fmt.Println("PASS mute and kick commands")
}

func gateAndPerms() {
	resetCalls()
	inject(cb(adminA, "甲", "cg:-1001001", 30))
	closed := waitCall("setChatPermissions", func(m map[string]any) bool {
		return num(m["chat_id"]) == g1 && !permBool(m, "can_send_messages")
	}, 8*time.Second)
	_ = closed
	resetCalls()
	inject(cb(adminA, "甲", "og:-1001001", 31))
	waitCall("setChatPermissions", func(m map[string]any) bool {
		return num(m["chat_id"]) == g1 && permBool(m, "can_send_messages")
	}, 8*time.Second)
	resetCalls()
	inject(cb(adminB, "乙", "sel:-1001002", 32))
	waitCall("editMessageText", func(m map[string]any) bool { return strings.Contains(str(m["text"]), "北岸通知群") }, 8*time.Second)
	resetCalls()
	inject(cb(adminB, "乙", "pm:-1001002:ph", 33))
	waitCall("setChatPermissions", func(m map[string]any) bool {
		return num(m["chat_id"]) == g2 && !permBool(m, "can_send_photos") && permBool(m, "can_send_messages")
	}, 8*time.Second)
	if callChat("setChatPermissions", g1) {
		fatal("改群2权限时碰到了群1")
	}
	fmt.Println("PASS close/open and permissions")
}

func revoke() {
	memberSet(g1, adminA, "甲", "member", false, false, false, false)
	resetCalls()
	inject(tg.Update{ChatMember: &tg.ChatMemberUpdated{
		Chat:          tg.Chat{ID: g1, Type: "supergroup", Title: "南港值班群"},
		From:          tg.User{ID: adminB, FirstName: "乙"},
		OldChatMember: tg.ChatMember{Status: "administrator", User: tg.User{ID: adminA, FirstName: "甲"}, CanRestrictMembers: true, CanDeleteMessages: true, CanManageChat: true},
		NewChatMember: tg.ChatMember{Status: "member", User: tg.User{ID: adminA, FirstName: "甲"}},
	}})
	own := login(ownerID)
	deadline := time.Now().Add(8 * time.Second)
	for {
		raw := auditsOf(own, g1)
		if strings.Contains(raw, "admin_revoked") {
			break
		}
		if time.Now().After(deadline) {
			fatal("没有记录撤权: %s", raw)
		}
		time.Sleep(200 * time.Millisecond)
	}
	before := getJSON(login(adminB), fmt.Sprintf("%s/api/chats/%d", app, g2))
	resetCalls()
	inject(cb(adminA, "甲", "tg:-1001001:welcome", 40))
	waitCall("answerCallbackQuery", func(m map[string]any) bool { return str(m["text"]) != "" }, 8*time.Second)
	a := login(adminA)
	code, body := put(a, fmt.Sprintf("%s/api/chats/%d/settings", app, g1), map[string]any{"welcome_text": "撤权后不该写上"})
	if code != 403 {
		fatal("撤权后网页仍可写: %d %s", code, body)
	}
	view := getJSON(own, fmt.Sprintf("%s/api/chats/%d", app, g1))
	if strings.Contains(fmt.Sprint(view["settings"].(map[string]any)["welcome_text"]), "撤权后") {
		fatal("被拒绝的写入落库了")
	}
	after := getJSON(login(adminB), fmt.Sprintf("%s/api/chats/%d", app, g2))
	if fmt.Sprint(before["settings"]) != fmt.Sprint(after["settings"]) {
		fatal("撤权操作影响了另一个群")
	}
	fmt.Println("PASS revoked admin cannot operate")
}

func bareLogin() {
	code, body := put(&http.Client{}, app+"/api/auth/telegram", map[string]any{"id": "7000000001", "first_name": "自报"})
	if code != 401 {
		fatal("无签名登录应拒绝，得到 %d %s", code, body)
	}
	fmt.Println("PASS bare identity rejected")
}

func setVerify(c *http.Client, kind string, timeout int, fail, question string, answers []string) {
	if answers == nil {
		answers = []string{}
	}
	code, body := put(c, fmt.Sprintf("%s/api/chats/%d/settings", app, g1), map[string]any{
		"verify_enabled": true, "verify_type": kind, "verify_timeout_sec": timeout,
		"verify_fail_action": fail, "qa_question": question, "qa_answers": answers,
		"welcome_enabled": false,
	})
	if code != 200 {
		fatal("设置验证失败 %d %s", code, body)
	}
}

func setVerifyOff(c *http.Client) {
	code, body := put(c, fmt.Sprintf("%s/api/chats/%d/settings", app, g1), map[string]any{
		"verify_enabled": false, "nickname_enabled": false, "bio_enabled": false,
		"ad_enabled": false, "keyword_enabled": false, "message_check_enabled": false,
	})
	if code != 200 {
		fatal("关闭验证失败 %d %s", code, body)
	}
}

func joinMember(id int64, name string) {
	memberSet(g1, id, name, "member", false, false, false, false)
	inject(tg.Update{ChatMember: &tg.ChatMemberUpdated{
		Chat:          tg.Chat{ID: g1, Type: "supergroup", Title: "南港值班群"},
		From:          tg.User{ID: id, FirstName: name},
		OldChatMember: tg.ChatMember{Status: "left", User: tg.User{ID: id, FirstName: name}},
		NewChatMember: tg.ChatMember{Status: "member", User: tg.User{ID: id, FirstName: name}},
	}})
}

func textUpdate(user int64, chat int64, typ, name, text string, id int) tg.Update {
	return tg.Update{Message: &tg.Message{
		MessageID: id, Text: text,
		From: &tg.User{ID: user, FirstName: name},
		Chat: tg.Chat{ID: chat, Type: typ, Title: name},
	}}
}

func groupText(user int64, name, text string, id int) tg.Update {
	return tg.Update{Message: &tg.Message{
		MessageID: id, Text: text,
		From: &tg.User{ID: user, FirstName: name},
		Chat: tg.Chat{ID: g1, Type: "supergroup", Title: "南港值班群"},
	}}
}

func cb(user int64, name, data string, id int) tg.Update {
	return tg.Update{CallbackQuery: &tg.CallbackQuery{
		ID: fmt.Sprintf("cb-%d", id), Data: data, From: tg.User{ID: user, FirstName: name},
		Message: &tg.Message{MessageID: id, Chat: tg.Chat{ID: user, Type: "private"}, Text: "panel"},
	}}
}

type button struct {
	Text string `json:"text"`
	Data string `json:"callback_data"`
	URL  string `json:"url"`
}

func keyboard(body map[string]any) [][]button {
	raw, _ := json.Marshal(body["reply_markup"])
	var mk struct {
		Rows [][]button `json:"inline_keyboard"`
	}
	_ = json.Unmarshal(raw, &mk)
	return mk.Rows
}

func assertTwoCol(rows [][]button) {
	for _, row := range rows {
		if len(row) > 2 {
			fatal("管理键盘超过两列: %+v", rows)
		}
	}
}

func joinButtons(rows [][]button) string {
	var b strings.Builder
	for _, row := range rows {
		for _, btn := range row {
			b.WriteString(btn.Text)
			b.WriteByte('\n')
		}
	}
	return b.String()
}

func privateChallenge(user int64, name string) model.Verification {
	joinMember(user, name)
	entry := waitCall("sendMessage", func(m map[string]any) bool {
		rows := keyboard(m)
		return num(m["chat_id"]) == g1 && len(rows) > 0 && len(rows[0]) > 0 && rows[0][0].Text == "🤖 去私聊验证"
	}, 8*time.Second)
	_, payload, ok := strings.Cut(keyboard(entry)[0][0].URL, "?start=")
	if !ok || !strings.HasPrefix(payload, "vf_") {
		fatal("缺少私聊验证链接")
	}
	inject(textUpdate(user, user, "private", name, "/start "+payload, 1))
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		raw, err := os.ReadFile(data)
		if err == nil {
			var st struct {
				Verify map[string]model.Verification `json:"verify"`
			}
			if json.Unmarshal(raw, &st) == nil {
				v := st.Verify[strings.TrimPrefix(payload, "vf_")]
				if v.UserID == user && v.ChatID == g1 && v.Status == "pending" && v.PrivateMessageID > 0 {
					return v
				}
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	fatal("没有读到用户 %d 的私聊验证记录", user)
	return model.Verification{}
}

func logsOf(c *http.Client, chat int64) string {
	res, err := c.Get(fmt.Sprintf("%s/api/chats/%d/logs", app, chat))
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return string(b)
}

func auditsOf(c *http.Client, chat int64) string {
	res, err := c.Get(fmt.Sprintf("%s/api/chats/%d/audits", app, chat))
	if err != nil {
		return ""
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return string(b)
}

func login(id int64) *http.Client {
	jar, _ := cookiejar.New(nil)
	c := &http.Client{Jar: jar, Timeout: 10 * time.Second}
	code, body := put(c, app+"/api/auth/local-fixture", map[string]any{"id": id})
	if code != 200 {
		fatal("夹具登录 %d 失败 %d %s", id, code, body)
	}
	return c
}

type recorded struct {
	Method string          `json:"method"`
	Body   json.RawMessage `json:"body"`
}

func calls() []recorded {
	res, err := http.Get(sim + "/sim/calls")
	if err != nil {
		fatal("读取调用失败: %v", err)
	}
	defer res.Body.Close()
	var wrap struct {
		Calls []recorded `json:"calls"`
	}
	if err := json.NewDecoder(res.Body).Decode(&wrap); err != nil {
		fatal("调用记录无法解析: %v", err)
	}
	return wrap.Calls
}

func resetCalls() { must(post(sim+"/sim/calls/reset", map[string]any{})) }

func waitCall(method string, pred func(map[string]any) bool, d time.Duration) map[string]any {
	deadline := time.Now().Add(d)
	for time.Now().Before(deadline) {
		for _, c := range calls() {
			if c.Method != method {
				continue
			}
			var m map[string]any
			if json.Unmarshal(c.Body, &m) != nil {
				continue
			}
			if pred(m) {
				return m
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	fatal("超时，没有等到 %s\n%s", method, dump())
	return nil
}

func callHas(method, text string) bool {
	for _, c := range calls() {
		if c.Method == method && (text == "" || strings.Contains(string(c.Body), text)) {
			return true
		}
	}
	return false
}

func callUser(method string, user int64) bool {
	for _, c := range calls() {
		if c.Method != method {
			continue
		}
		var m map[string]any
		_ = json.Unmarshal(c.Body, &m)
		if user == 0 || num(m["user_id"]) == user {
			return true
		}
	}
	return false
}

func callMsg(method string, id int) bool {
	for _, c := range calls() {
		if c.Method != method {
			continue
		}
		var m map[string]any
		_ = json.Unmarshal(c.Body, &m)
		if int(num(m["message_id"])) == id {
			return true
		}
	}
	return false
}

func callChat(method string, chat int64) bool {
	for _, c := range calls() {
		if c.Method != method {
			continue
		}
		var m map[string]any
		_ = json.Unmarshal(c.Body, &m)
		if num(m["chat_id"]) == chat {
			return true
		}
	}
	return false
}

func permBool(m map[string]any, key string) bool {
	p, _ := m["permissions"].(map[string]any)
	v, _ := p[key].(bool)
	return v
}

func inject(u tg.Update) { must(post(sim+"/inject", u)) }

func ping(url string) error {
	c := &http.Client{Timeout: 2 * time.Second}
	res, err := c.Get(url)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		return fmt.Errorf("%s -> %d", url, res.StatusCode)
	}
	return nil
}

func post(url string, v any) error {
	b, _ := json.Marshal(v)
	res, err := http.Post(url, "application/json", bytes.NewReader(b))
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if res.StatusCode >= 300 {
		raw, _ := io.ReadAll(res.Body)
		return fmt.Errorf("%s -> %d %s", url, res.StatusCode, raw)
	}
	return nil
}

func put(c *http.Client, url string, v any) (int, string) {
	b, _ := json.Marshal(v)
	req, err := http.NewRequest(http.MethodPut, url, bytes.NewReader(b))
	if err != nil {
		return 0, err.Error()
	}
	if !strings.Contains(url, "/auth/") {
		req.Header.Set("Content-Type", "application/json")
	} else {
		req.Method = http.MethodPost
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := c.Do(req)
	if err != nil {
		return 0, err.Error()
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	return res.StatusCode, string(raw)
}

func getJSON(c *http.Client, url string) map[string]any {
	res, err := c.Get(url)
	if err != nil {
		fatal("GET %s: %v", url, err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 {
		fatal("GET %s -> %d %s", url, res.StatusCode, raw)
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil {
		fatal("无法解析 %s", raw)
	}
	return m
}

func num(v any) int64 {
	switch n := v.(type) {
	case float64:
		return int64(n)
	case json.Number:
		i, _ := n.Int64()
		return i
	default:
		return 0
	}
}

func str(v any) string {
	s, _ := v.(string)
	return s
}

func dump() string {
	b, _ := json.MarshalIndent(calls(), "", "  ")
	if len(b) > 4000 {
		return string(b[len(b)-4000:])
	}
	return string(b)
}

func must(err error) {
	if err != nil {
		fatal("%v", err)
	}
}

func fatal(format string, args ...any) {
	fmt.Printf("FAIL "+format+"\n", args...)
	os.Exit(1)
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
