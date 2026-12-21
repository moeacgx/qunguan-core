package core_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"qunguan/internal/captcha"
	"qunguan/internal/core"
	"qunguan/internal/model"
	"qunguan/internal/store"
	"qunguan/internal/tg"
)

// Runs the actual Bot API client over loopback, including photo multipart and update decoding.
func issue2Wire(t *testing.T) (*core.Service, *store.Store, *v2TG) {
	t.Helper()
	st, err := store.Open(filepath.Join(t.TempDir(), "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	f := &v2TG{botID: v2Bot, chats: map[int64]tg.Chat{}, members: map[int64]map[int64]tg.ChatMember{}}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p struct {
			Chat, User  int64
			Mid         int
			Until       int64
			Perms       model.Permissions
			Text        string
			KB          *tg.InlineKeyboard
			Independent bool
		}
		var out any = true
		var err error
		ctx := r.Context()
		method := strings.TrimPrefix(r.URL.Path, "/botissue2-test/")
		if method == "sendPhoto" {
			file, _, openErr := r.FormFile("photo")
			if openErr != nil {
				t.Error(openErr)
				w.WriteHeader(400)
				return
			}
			b, readErr := io.ReadAll(file)
			_ = file.Close()
			defer r.MultipartForm.RemoveAll()
			if readErr != nil {
				t.Error(readErr)
				w.WriteHeader(400)
				return
			}
			p.Chat, _ = strconv.ParseInt(r.FormValue("chat_id"), 10, 64)
			out, err = f.SendPhoto(ctx, p.Chat, b, r.FormValue("caption"), nil)
		} else {
			data := map[string]json.RawMessage{}
			if err := json.NewDecoder(r.Body).Decode(&data); err != nil && err != io.EOF {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
			for k, ptr := range map[string]any{"chat_id": &p.Chat, "user_id": &p.User, "message_id": &p.Mid, "until_date": &p.Until, "permissions": &p.Perms, "text": &p.Text, "reply_markup": &p.KB, "use_independent_chat_permissions": &p.Independent} {
				if data[k] != nil {
					if err := json.Unmarshal(data[k], ptr); err != nil {
						t.Error(err)
					}
				}
			}
			switch method {
			case "getMe":
				out = tg.User{ID: v2Bot, IsBot: true, Username: "issue2_stub_bot"}
			case "getChat":
				out, err = f.GetChat(ctx, p.Chat)
			case "getChatMember":
				var m tg.ChatMember
				m, err = f.GetChatMember(ctx, p.Chat, p.User)
				if m.Status == "restricted" {
					b, _ := json.Marshal(m)
					var raw map[string]any
					_ = json.Unmarshal(b, &raw)
					raw["is_member"] = true
					out = raw
				} else {
					out = m
				}
			case "getChatAdministrators":
				out, err = f.GetChatAdministrators(ctx, p.Chat)
			case "sendMessage":
				out, err = f.SendMessage(ctx, p.Chat, p.Text, p.KB)
			case "editMessageText":
				out, err = f.EditMessageText(ctx, p.Chat, p.Mid, p.Text, p.KB)
			case "answerCallbackQuery":
				err = f.AnswerCallbackQuery(ctx, "", p.Text, false)
			case "restrictChatMember":
				if !p.Independent {
					t.Error("must use independent permissions")
				}
				var permissions map[string]bool
				if err := json.Unmarshal(data["permissions"], &permissions); err != nil {
					t.Error(err)
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				if data["until_date"] == nil && clearsMemberException(permissions) {
					err = f.LiftChatMemberRestrictions(ctx, p.Chat, p.User)
					break
				}
				// Telegram coerces long or near-expired deadlines to forever.
				if p.Until != 0 && (p.Until-time.Now().Unix() > 366*86400 || p.Until-time.Now().Unix() < 30) {
					p.Until = 0
				}
				err = f.RestrictChatMember(ctx, p.Chat, p.User, p.Perms, p.Until)
			case "banChatMember":
				err = f.BanChatMember(ctx, p.Chat, p.User)
			case "unbanChatMember":
				err = f.UnbanChatMember(ctx, p.Chat, p.User)
			case "deleteMessage":
			default:
				t.Errorf("unexpected Bot API method %s", method)
				w.WriteHeader(400)
				return
			}
		}
		result := map[string]any{"ok": err == nil, "result": out}
		if err != nil {
			result["description"] = err.Error()
		}
		_ = json.NewEncoder(w).Encode(result)
	}))
	t.Cleanup(srv.Close)
	svc, err := core.New(st, tg.New(srv.URL, "issue2-test"), nil, core.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return svc, st, f
}

func clearsMemberException(permissions map[string]bool) bool {
	for _, name := range []string{
		"can_send_messages", "can_send_audios", "can_send_documents", "can_send_photos",
		"can_send_videos", "can_send_video_notes", "can_send_voice_notes", "can_send_polls",
		"can_send_other_messages", "can_add_web_page_previews", "can_react_to_messages", "can_edit_tag",
		"can_change_info", "can_invite_users", "can_pin_messages", "can_manage_topics",
	} {
		if !permissions[name] {
			return false
		}
	}
	return true
}

func issue2Dispatch(t *testing.T, svc *core.Service, update tg.Update) {
	t.Helper()
	b, err := json.Marshal(update)
	if err != nil {
		t.Fatal(err)
	}
	var decoded tg.Update
	if err = json.Unmarshal(b, &decoded); err != nil {
		t.Fatal(err)
	}
	svc.HandleUpdate(context.Background(), decoded)
}

func issue2Private(t *testing.T, svc *core.Service, user int64, text string, reply int) {
	t.Helper()
	chat := tg.Chat{ID: user, Type: "private"}
	m := tg.Message{From: &tg.User{ID: user}, Chat: chat, Text: text}
	if reply > 0 {
		m.ReplyToMessage = &tg.Message{MessageID: reply, From: &tg.User{ID: v2Bot, IsBot: true}, Chat: chat}
	}
	issue2Dispatch(t, svc, tg.Update{Message: &m})
}

func TestIssue2WirePrivateWhileMuted(t *testing.T) {
	for _, kind := range []string{"image", "qa"} {
		t.Run(kind, func(t *testing.T) {
			svc, st, f := issue2Wire(t)
			seedIssue2(t, st, f, v2G1, "supergroup", "甲群", widePerms(), kind)
			prior := model.Permissions{CanSendMessages: true, CanInviteUsers: true}
			joinIssue2Group(t, svc, f, v2G1, v2Joiner(), "restricted", prior, v2Until)
			m, _ := f.GetChatMember(context.Background(), v2G1, v2User)
			if m.CanSendMessages {
				t.Fatal("test requires a muted member")
			}
			prompt := f.last(v2G1)
			if len(prompt.buttons()) == 0 {
				t.Fatal("no group prompt")
			}
			link := regexp.MustCompile(`^https://t\.me/issue2_stub_bot\?start=(vf_[0-9a-f]+)$`).FindStringSubmatch(prompt.buttons()[0].URL)
			if len(link) != 2 {
				t.Fatalf("missing private deep link in %q", prompt.text)
			}
			issue2Private(t, svc, v2Other, "/start "+link[1], 0)
			if strings.Contains(f.last(v2Other).text, "港务口令是什么") || len(f.last(v2Other).photo) > 0 {
				t.Fatal("proxy opened prompt")
			}
			issue2Private(t, svc, v2User, "/start "+link[1], 0)
			pm := f.last(v2User)
			answer := "harbor"
			if kind == "image" {
				var err error
				answer, err = captcha.Decode(pm.photo)
				if err != nil {
					t.Fatal(err)
				}
			} else if !strings.Contains(pm.text, "港务口令是什么") {
				t.Fatalf("private prompt %q", pm.text)
			}
			issue2Private(t, svc, v2User, answer, pm.id+100)
			if v, ok := st.PendingVerify(v2G1, v2User); !ok || v.Attempts != 0 {
				t.Fatal("different message accepted")
			}
			issue2Private(t, svc, v2User, "wrong", pm.id)
			if v, ok := st.PendingVerify(v2G1, v2User); !ok || v.Attempts != 1 {
				t.Fatalf("wrong answer %+v", v)
			}
			issue2Private(t, svc, v2User, answer, pm.id)
			issue2Private(t, svc, v2User, answer, pm.id)
			assertRestored(t, f, prior, v2Until)
			if f.count(v2G1, v2Welcome) != 1 {
				t.Fatalf("welcome messages %v", f.texts(v2G1))
			}
			f.put(v2G1, v2AdminMember())
			issue2Private(t, svc, v2Admin, "/start", 0)
			if f.last(v2Admin).kb == nil {
				t.Fatalf("normal start did not show panel: %q", f.last(v2Admin).text)
			}
		})
	}
}

func issue2ClickAt(t *testing.T, svc *core.Service, actor, chat int64, mid int, data string) {
	t.Helper()
	kind := "supergroup"
	if chat > 0 {
		kind = "private"
	}
	issue2Dispatch(t, svc, tg.Update{CallbackQuery: &tg.CallbackQuery{ID: "wire-cb", From: tg.User{ID: actor}, Data: data, Message: &tg.Message{MessageID: mid, Chat: tg.Chat{ID: chat, Type: kind}}}})
}

func TestIssue2WireCallbackBindingAndExpiry(t *testing.T) {
	for _, kind := range []string{"grid", "math"} {
		for _, expired := range []bool{false, true} {
			t.Run(kind+"/expired="+strconv.FormatBool(expired), func(t *testing.T) {
				svc, st, f := issue2Wire(t)
				prior := model.Permissions{CanSendMessages: true}
				seedIssue2(t, st, f, v2G1, "supergroup", "甲群", widePerms(), kind)
				joinIssue2(t, svc, f, v2G1, v2Joiner(), "restricted", prior, v2Until)
				msg, ok := f.challenge(v2G1)
				if !ok {
					t.Fatal("missing challenge")
				}
				target := between(msg.text, "「", "」")
				if kind == "math" {
					target = mathAnswer(t, f, v2G1)
				}
				var right, wrong string
				for _, b := range msg.buttons() {
					if b.Text == target {
						right = b.CallbackData
					} else {
						wrong = b.CallbackData
					}
				}
				if right == "" || wrong == "" {
					t.Fatal("missing answer buttons")
				}
				issue2ClickAt(t, svc, v2User, v2G2, msg.id, right)
				issue2ClickAt(t, svc, v2User, v2User, msg.id+1, right)
				issue2ClickAt(t, svc, v2User, v2G1, msg.id, right)
				issue2ClickAt(t, svc, v2Other, v2Other, msg.id, right)
				if v, ok := st.PendingVerify(v2G1, v2User); !ok || v.Attempts != 0 {
					t.Fatalf("unbound callback changed verification %+v", v)
				}
				issue2ClickAt(t, svc, v2User, v2User, msg.id, wrong)
				if v, ok := st.PendingVerify(v2G1, v2User); !ok || v.Attempts != 1 {
					t.Fatalf("wrong button %+v", v)
				}
				if expired {
					expirePending(t, st, v2G1, v2User)
				}
				issue2ClickAt(t, svc, v2User, v2User, msg.id, right)
				issue2ClickAt(t, svc, v2User, v2User, msg.id, right)
				if expired {
					if len(f.bans) != 0 || len(f.restricts) != 1 || f.count(v2G1, v2Welcome) != 0 {
						t.Fatal("expired callbacks had side effects")
					}
					svc.Expire(context.Background())
					if len(f.bans) != 1 {
						t.Fatal("expiry sweep should apply timeout once")
					}
				} else {
					assertRestored(t, f, prior, v2Until)
					if len(f.restricts) != 2 || f.count(v2G1, v2Welcome) != 1 {
						t.Fatal("duplicate successful callback produced side effects")
					}
				}
			})
		}
	}
}

func TestIssue2WireOldMembershipCannotAnswer(t *testing.T) {
	svc, st, f := issue2Wire(t)
	seedIssue2(t, st, f, v2G1, "supergroup", "甲群", widePerms(), "qa")
	user := v2Joiner()
	joinIssue2(t, svc, f, v2G1, user, "member", model.Permissions{}, 0)
	old, ok := st.PendingVerify(v2G1, user.ID)
	if !ok {
		t.Fatal("missing old challenge")
	}
	issue2Private(t, svc, v2User, "/start vf_"+old.ID, 0)
	prompt := f.last(v2User)
	left := tg.ChatMember{User: user, Status: "left"}
	f.put(v2G1, left)
	issue2Dispatch(t, svc, tg.Update{ChatMember: &tg.ChatMemberUpdated{
		Chat: tg.Chat{ID: v2G1, Type: "supergroup"}, NewChatMember: left,
	}})
	joinIssue2(t, svc, f, v2G1, user, "member", model.Permissions{}, 0)
	v, ok := st.PendingVerify(v2G1, user.ID)
	if !ok || v.ID == old.ID {
		t.Fatal("rejoin should get a new challenge")
	}
	issue2Private(t, svc, v2User, "harbor", prompt.id)
	if v, ok = st.PendingVerify(v2G1, user.ID); !ok || v.Attempts != 0 || f.count(v2G1, v2Welcome) != 0 {
		t.Fatal("old prompt touched the new membership")
	}
}

func TestIssue2WireExpiredPrivateHasNoSideEffects(t *testing.T) {
	for _, kind := range []string{"image", "qa"} {
		t.Run(kind, func(t *testing.T) {
			svc, st, f := issue2Wire(t)
			seedIssue2(t, st, f, v2G1, "supergroup", "甲群", widePerms(), kind)
			joinIssue2(t, svc, f, v2G1, v2Joiner(), "member", model.Permissions{}, 0)
			v, ok := st.PendingVerify(v2G1, v2User)
			if !ok {
				t.Fatal("missing challenge")
			}
			issue2Private(t, svc, v2User, "/start vf_"+v.ID, 0)
			prompt := f.last(v2User)
			expirePending(t, st, v2G1, v2User)
			issue2Private(t, svc, v2User, strings.Split(v.Answer, "\n")[0], prompt.id)
			if v, ok = st.PendingVerify(v2G1, v2User); !ok || v.Attempts != 0 || len(f.bans) != 0 || len(f.restricts) != 1 || f.count(v2G1, v2Welcome) != 0 {
				t.Fatal("expired private answer had side effects")
			}
			svc.Expire(context.Background())
			if len(f.bans) != 1 {
				t.Fatal("expiry sweep should apply timeout once")
			}
		})
	}
}

func TestIssue2WireNearExpiryDoesNotBecomePermanent(t *testing.T) {
	svc, st, f := issue2Wire(t)
	seedIssue2(t, st, f, v2G1, "supergroup", "甲群", widePerms(), "math")
	prior := model.Permissions{CanSendMessages: true}
	joinIssue2(t, svc, f, v2G1, v2Joiner(), "restricted", prior, v2Until)
	v, ok := st.PendingVerify(v2G1, v2User)
	if !ok {
		t.Fatal("missing challenge")
	}
	v.PriorUntil = time.Now().Add(15 * time.Second).Unix()
	if err := st.PutVerify(v); err != nil {
		t.Fatal(err)
	}
	msg, _ := f.challenge(v2G1)
	answer := mathAnswer(t, f, v2G1)
	for _, b := range msg.buttons() {
		if b.Text == answer {
			issue2ClickAt(t, svc, v2User, v2User, msg.id, b.CallbackData)
		}
	}
	if len(f.restricts) != 1 || f.count(v2G1, v2Welcome) != 0 {
		t.Fatal("restored before the original restriction expired")
	}
	v, _ = st.Verify(v.ID)
	v.PriorUntil = time.Now().Add(-time.Second).Unix()
	if err := st.PutVerify(v); err != nil {
		t.Fatal(err)
	}
	svc.Expire(context.Background())
	svc.Expire(context.Background())
	if len(f.restricts) != 1 || f.lifts != 1 || f.members[v2G1][v2User].Status != "member" || f.count(v2G1, v2Welcome) != 1 {
		t.Fatal("deferred restore was not completed exactly once")
	}
}

func TestIssue2WireAmbiguousRestrictFailureRollsBack(t *testing.T) {
	svc, st, f := issue2Wire(t)
	p := widePerms()
	p.CanManageTopics = true
	seedIssue2(t, st, f, v2G1, "supergroup", "甲群", p, "math")
	prior := model.Permissions{CanSendMessages: true, CanManageTopics: true}
	f.failRestrictAfterApply = true
	joinIssue2(t, svc, f, v2G1, v2Joiner(), "restricted", prior, v2Until)
	assertRestored(t, f, prior, v2Until)
	if _, ok := st.PendingVerify(v2G1, v2User); ok || f.count(v2G1, v2Welcome) != 0 {
		t.Fatal("ambiguous restrict failure left a challenge or welcomed")
	}
}

func TestIssue2WirePreserveNewAdminRestriction(t *testing.T) {
	svc, st, f := issue2Wire(t)
	seedIssue2(t, st, f, v2G1, "supergroup", "甲群", widePerms(), "math")
	joinIssue2(t, svc, f, v2G1, v2Joiner(), "member", model.Permissions{}, 0)
	msg, ok := f.challenge(v2G1)
	if !ok {
		t.Fatal("missing challenge")
	}
	admin := tg.ChatMember{User: v2Joiner()}
	applyPerms(&admin, model.Permissions{CanSendMessages: true}, v2AdminUntil)
	f.put(v2G1, admin)
	answer := mathAnswer(t, f, v2G1)
	for _, b := range msg.buttons() {
		if b.Text == answer {
			issue2ClickAt(t, svc, v2User, v2User, msg.id, b.CallbackData)
		}
	}
	if len(f.restricts) != 1 || f.lifts != 0 {
		t.Fatalf("rewrote a new admin restriction: %+v", f.restricts)
	}
}
