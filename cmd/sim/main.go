package main

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/tg"
	"qunguan/internal/tglogin"
)

type call struct {
	Method string          `json:"method"`
	Body   json.RawMessage `json:"body"`
	At     time.Time       `json:"at"`
}

type chatState struct {
	Info    tg.Chat
	Members map[int64]tg.ChatMember
	Perms   model.Permissions
}

type sim struct {
	token   string
	secret  string
	bot     tg.User
	mu      sync.Mutex
	chats   map[int64]*chatState
	bios    map[int64]string
	ups     []tg.Update
	nextUp  int64
	nextMsg int
	calls   []call
	notify  chan struct{}
}

func main() {
	addr := env("SIM_ADDR", "127.0.0.1:18111")
	token := env("SIM_BOT_TOKEN", "900000001:LOCAL_SIMULATOR_TOKEN")
	s := &sim{
		token: token, secret: env("SIM_SIGN_SECRET", "local-sign-secret"),
		bot:     tg.User{ID: 900000001, IsBot: true, FirstName: "群管", Username: "qunguan_sim_bot"},
		chats:   map[int64]*chatState{},
		bios:    map[int64]string{},
		nextUp:  1,
		nextMsg: 1,
		notify:  make(chan struct{}, 1),
	}
	log.Printf("bot api simulator on %s (not Telegram)", addr)
	if err := http.ListenAndServe(addr, s); err != nil {
		log.Fatal(err)
	}
}

func (s *sim) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	switch {
	case r.URL.Path == "/sim/ready":
		write(w, map[string]any{"ok": true, "simulator": true})
	case r.URL.Path == "/sim/chat" && r.Method == http.MethodPost:
		s.setChat(w, r)
	case r.URL.Path == "/sim/member" && r.Method == http.MethodPost:
		s.setMember(w, r)
	case r.URL.Path == "/sim/bio" && r.Method == http.MethodPost:
		s.setBio(w, r)
	case r.URL.Path == "/sim/calls" && r.Method == http.MethodGet:
		s.mu.Lock()
		out := append([]call(nil), s.calls...)
		s.mu.Unlock()
		write(w, map[string]any{"calls": out})
	case r.URL.Path == "/sim/calls/reset" && r.Method == http.MethodPost:
		s.mu.Lock()
		s.calls = nil
		s.mu.Unlock()
		write(w, map[string]any{"ok": true})
	case r.URL.Path == "/inject" && r.Method == http.MethodPost:
		s.inject(w, r)
	case r.URL.Path == "/sign-login" && r.Method == http.MethodPost:
		s.sign(w, r)
	case strings.HasPrefix(r.URL.Path, "/bot"):
		s.botAPI(w, r)
	default:
		http.NotFound(w, r)
	}
}

func (s *sim) botAPI(w http.ResponseWriter, r *http.Request) {
	path := strings.TrimPrefix(r.URL.Path, "/bot")
	idx := strings.LastIndex(path, "/")
	if idx <= 0 {
		http.NotFound(w, r)
		return
	}
	token, method := path[:idx], path[idx+1:]
	if token != s.token {
		writeErr(w, 401, "unauthorized")
		return
	}
	if method == "sendPhoto" {
		s.sendPhoto(w, r)
		return
	}
	raw, _ := io.ReadAll(io.LimitReader(r.Body, 4<<20))
	if method != "getUpdates" {
		s.record(method, raw)
	}
	var payload map[string]any
	_ = json.Unmarshal(raw, &payload)
	switch method {
	case "getMe":
		writeOK(w, s.bot)
	case "getUpdates":
		s.getUpdates(w, payload)
	case "getChat":
		s.getChat(w, payload)
	case "getChatMember":
		s.getMember(w, payload)
	case "getChatAdministrators":
		s.getAdmins(w, payload)
	case "sendMessage":
		s.sendMessage(w, payload, "text")
	case "editMessageText":
		writeOK(w, tg.Message{MessageID: intNum(payload["message_id"]), Chat: tg.Chat{ID: int64Num(payload["chat_id"])}, Text: str(payload["text"])})
	case "answerCallbackQuery", "setMyCommands", "deleteMyCommands":
		writeOK(w, true)
	case "restrictChatMember":
		s.restrict(payload)
		writeOK(w, true)
	case "banChatMember":
		s.setStatus(int64Num(payload["chat_id"]), int64Num(payload["user_id"]), "kicked")
		writeOK(w, true)
	case "unbanChatMember":
		s.setStatus(int64Num(payload["chat_id"]), int64Num(payload["user_id"]), "left")
		writeOK(w, true)
	case "deleteMessage":
		writeOK(w, true)
	case "setChatPermissions":
		s.setPerms(payload)
		writeOK(w, true)
	default:
		writeErr(w, 404, "method not simulated: "+method)
	}
}

func (s *sim) record(method string, raw []byte) {
	if len(raw) == 0 {
		raw = []byte("null")
	}
	s.mu.Lock()
	s.calls = append(s.calls, call{Method: method, Body: json.RawMessage(raw), At: time.Now().UTC()})
	s.mu.Unlock()
}

func (s *sim) sendPhoto(w http.ResponseWriter, r *http.Request) {
	_ = r.ParseMultipartForm(8 << 20)
	chatID, _ := strconv.ParseInt(r.FormValue("chat_id"), 10, 64)
	body, _ := json.Marshal(map[string]any{
		"chat_id": chatID, "caption": r.FormValue("caption"), "reply_markup": r.FormValue("reply_markup"),
		"photo_bytes": len(r.FormValue("photo")) + fileSize(r),
	})
	s.record("sendPhoto", body)
	s.mu.Lock()
	id := s.nextMsg
	s.nextMsg++
	s.mu.Unlock()
	writeOK(w, tg.Message{MessageID: id, Chat: tg.Chat{ID: chatID}, Caption: r.FormValue("caption")})
}

func fileSize(r *http.Request) int {
	f, _, err := r.FormFile("photo")
	if err != nil {
		return 0
	}
	defer f.Close()
	b, _ := io.ReadAll(f)
	return len(b)
}

func (s *sim) sendMessage(w http.ResponseWriter, payload map[string]any, _ string) {
	s.mu.Lock()
	id := s.nextMsg
	s.nextMsg++
	s.mu.Unlock()
	writeOK(w, tg.Message{MessageID: id, Chat: tg.Chat{ID: int64Num(payload["chat_id"])}, Text: str(payload["text"])})
}

func (s *sim) getUpdates(w http.ResponseWriter, payload map[string]any) {
	offset := int64Num(payload["offset"])
	timeout := int(int64Num(payload["timeout"]))
	deadline := time.Now().Add(time.Duration(timeout) * time.Second)
	for {
		s.mu.Lock()
		var out []tg.Update
		for _, u := range s.ups {
			if offset == 0 || u.UpdateID >= offset {
				out = append(out, u)
			}
		}
		s.mu.Unlock()
		if len(out) > 0 || timeout == 0 || time.Now().After(deadline) {
			writeOK(w, out)
			return
		}
		wait := time.Until(deadline)
		select {
		case <-s.notify:
		case <-time.After(wait):
		}
	}
}

func (s *sim) inject(w http.ResponseWriter, r *http.Request) {
	var u tg.Update
	if err := json.NewDecoder(r.Body).Decode(&u); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	s.mu.Lock()
	if u.UpdateID == 0 {
		u.UpdateID = s.nextUp
		s.nextUp++
	} else if u.UpdateID >= s.nextUp {
		s.nextUp = u.UpdateID + 1
	}
	s.ups = append(s.ups, u)
	s.mu.Unlock()
	s.poke()
	write(w, map[string]any{"ok": true, "update_id": u.UpdateID})
}

func (s *sim) poke() {
	select {
	case s.notify <- struct{}{}:
	default:
	}
}

func (s *sim) setChat(w http.ResponseWriter, r *http.Request) {
	var ch tg.Chat
	if err := json.NewDecoder(r.Body).Decode(&ch); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	s.mu.Lock()
	cur := s.ensure(ch.ID)
	cur.Info = ch
	if cur.Perms == (model.Permissions{}) {
		cur.Perms = model.FullPermissions()
	}
	s.mu.Unlock()
	write(w, map[string]any{"ok": true})
}

func (s *sim) setMember(w http.ResponseWriter, r *http.Request) {
	var m tg.ChatMember
	var wrap struct {
		ChatID int64 `json:"chat_id"`
		tg.ChatMember
	}
	if err := json.NewDecoder(r.Body).Decode(&wrap); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	m = wrap.ChatMember
	if m.User.ID == 0 {
		m.User.ID = int64Num(nil)
	}
	s.mu.Lock()
	cur := s.ensure(wrap.ChatID)
	cur.Members[m.User.ID] = m
	s.mu.Unlock()
	write(w, map[string]any{"ok": true})
}

func (s *sim) setBio(w http.ResponseWriter, r *http.Request) {
	var body struct {
		UserID int64  `json:"user_id"`
		Bio    string `json:"bio"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	s.mu.Lock()
	if body.Bio == "" {
		delete(s.bios, body.UserID)
	} else {
		s.bios[body.UserID] = body.Bio
	}
	s.mu.Unlock()
	write(w, map[string]any{"ok": true})
}

func (s *sim) sign(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Secret    string `json:"secret"`
		ID        int64  `json:"id"`
		FirstName string `json:"first_name"`
		Username  string `json:"username"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if body.Secret != s.secret || body.ID == 0 {
		writeErr(w, 401, "bad sign request")
		return
	}
	fields := tglogin.Sign(s.token, map[string]string{
		"id":         strconv.FormatInt(body.ID, 10),
		"first_name": body.FirstName,
		"username":   body.Username,
		"auth_date":  strconv.FormatInt(time.Now().Unix(), 10),
	})
	write(w, fields)
}

func (s *sim) ensure(id int64) *chatState {
	cur, ok := s.chats[id]
	if !ok {
		cur = &chatState{Info: tg.Chat{ID: id, Type: "supergroup"}, Members: map[int64]tg.ChatMember{}, Perms: model.FullPermissions()}
		s.chats[id] = cur
	}
	if cur.Members == nil {
		cur.Members = map[int64]tg.ChatMember{}
	}
	return cur
}

func (s *sim) getChat(w http.ResponseWriter, payload map[string]any) {
	id := int64Num(payload["chat_id"])
	s.mu.Lock()
	defer s.mu.Unlock()
	if bio, ok := s.bios[id]; ok {
		writeOK(w, tg.Chat{ID: id, Type: "private", Bio: bio})
		return
	}
	ch, ok := s.chats[id]
	if !ok {
		writeErr(w, 400, "chat not found")
		return
	}
	info := ch.Info
	perms := ch.Perms
	info.Permissions = &perms
	writeOK(w, info)
}

func (s *sim) getMember(w http.ResponseWriter, payload map[string]any) {
	chatID := int64Num(payload["chat_id"])
	userID := int64Num(payload["user_id"])
	s.mu.Lock()
	defer s.mu.Unlock()
	if userID == s.bot.ID {
		ch, ok := s.chats[chatID]
		if !ok {
			writeErr(w, 400, "chat not found")
			return
		}
		if m, ok := ch.Members[userID]; ok {
			writeOK(w, m)
			return
		}
	}
	ch, ok := s.chats[chatID]
	if !ok {
		writeErr(w, 400, "chat not found")
		return
	}
	m, ok := ch.Members[userID]
	if !ok {
		writeErr(w, 400, "user not found")
		return
	}
	writeOK(w, m)
}

func (s *sim) getAdmins(w http.ResponseWriter, payload map[string]any) {
	chatID := int64Num(payload["chat_id"])
	s.mu.Lock()
	defer s.mu.Unlock()
	ch, ok := s.chats[chatID]
	if !ok {
		writeErr(w, 400, "chat not found")
		return
	}
	var out []tg.ChatMember
	for _, m := range ch.Members {
		if m.Status == "administrator" || m.Status == "creator" {
			out = append(out, m)
		}
	}
	writeOK(w, out)
}

func (s *sim) restrict(payload map[string]any) {
	chatID := int64Num(payload["chat_id"])
	userID := int64Num(payload["user_id"])
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := s.ensure(chatID)
	m := ch.Members[userID]
	present := true
	m = tg.ChatMember{User: m.User, Status: "restricted", IsMember: &present, UntilDate: int64Num(payload["until_date"])}
	permissions, _ := json.Marshal(payload["permissions"])
	_ = json.Unmarshal(permissions, &m)
	if m.User.ID == 0 {
		m.User.ID = userID
	}
	ch.Members[userID] = m
}

func (s *sim) setStatus(chatID, userID int64, status string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := s.ensure(chatID)
	m := ch.Members[userID]
	m.Status = status
	if m.User.ID == 0 {
		m.User.ID = userID
	}
	ch.Members[userID] = m
}

func (s *sim) setPerms(payload map[string]any) {
	chatID := int64Num(payload["chat_id"])
	raw, _ := json.Marshal(payload["permissions"])
	var perms model.Permissions
	_ = json.Unmarshal(raw, &perms)
	s.mu.Lock()
	defer s.mu.Unlock()
	ch := s.ensure(chatID)
	ch.Perms = perms
}

func writeOK(w http.ResponseWriter, result any) {
	write(w, map[string]any{"ok": true, "result": result})
}

func writeErr(w http.ResponseWriter, code int, desc string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	_ = json.NewEncoder(w).Encode(map[string]any{"ok": false, "error_code": code, "description": desc})
}

func write(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func int64Num(v any) int64 {
	switch n := v.(type) {
	case float64:
		return int64(n)
	case json.Number:
		i, _ := n.Int64()
		return i
	case string:
		i, _ := strconv.ParseInt(n, 10, 64)
		return i
	default:
		return 0
	}
}

func intNum(v any) int { return int(int64Num(v)) }

func str(v any) string {
	s, _ := v.(string)
	return s
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
