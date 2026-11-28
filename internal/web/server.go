package web

import (
	"embed"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net"
	"net/http"
	"strconv"
	"strings"

	"qunguan/internal/core"
	"qunguan/internal/model"
)

//go:embed all:dist
var dist embed.FS

type Server struct {
	svc   *core.Service
	local bool
	owner int64
}

func New(svc *core.Service, local bool, owner int64) http.Handler {
	s := &Server{svc: svc, local: local, owner: owner}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/auth/config", s.config)
	mux.HandleFunc("POST /api/auth/telegram", s.loginTelegram)
	mux.HandleFunc("POST /api/auth/logout", s.logout)
	if local {
		mux.HandleFunc("POST /api/auth/local-fixture", s.loginFixture)
	}
	mux.HandleFunc("GET /api/me", s.me)
	mux.HandleFunc("GET /api/chats", s.chats)
	mux.HandleFunc("GET /api/chats/{id}", s.chat)
	mux.HandleFunc("PUT /api/chats/{id}/settings", s.putSettings)
	mux.HandleFunc("POST /api/chats/{id}/mute", s.mute)
	mux.HandleFunc("POST /api/chats/{id}/unmute", s.unmute)
	mux.HandleFunc("POST /api/chats/{id}/kick", s.kick)
	mux.HandleFunc("POST /api/chats/{id}/open", s.open)
	mux.HandleFunc("POST /api/chats/{id}/close", s.close)
	mux.HandleFunc("PUT /api/chats/{id}/perms", s.perms)
	mux.HandleFunc("GET /api/chats/{id}/logs", s.logs)
	mux.HandleFunc("GET /api/chats/{id}/audits", s.audits)
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	mux.Handle("/", spa(sub))
	return mux
}

func spa(sub fs.FS) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			http.NotFound(w, r)
			return
		}
		name := strings.TrimPrefix(r.URL.Path, "/")
		if name == "" {
			name = "index.html"
		}
		if _, err := fs.Stat(sub, name); err != nil {
			name = "index.html"
		}
		http.ServeFileFS(w, r, sub, name)
	})
}

func (s *Server) config(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"local_fixture": s.local,
		"fixtures":      s.svc.LocalFixtures(),
		"owner_id":      s.owner,
	})
}

func (s *Server) loginTelegram(w http.ResponseWriter, r *http.Request) {
	fields := map[string]string{}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&fields); err != nil {
		writeErr(w, coreBad("登录数据无法解析"))
		return
	}
	delete(fields, "user_id")
	sess, err := s.svc.LoginTelegram(fields)
	if err != nil {
		writeErr(w, err)
		return
	}
	setSession(w, sess.Token)
	writeJSON(w, http.StatusOK, map[string]any{"id": sess.UserID, "first_name": sess.FirstName})
}

func (s *Server) loginFixture(w http.ResponseWriter, r *http.Request) {
	if !loopback(r) {
		writeErr(w, coreDenied("本地夹具登录只接受本机"))
		return
	}
	var body struct {
		ID     int64 `json:"id"`
		UserID int64 `json:"user_id"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, coreBad("无法解析"))
		return
	}
	id := body.ID
	if id == 0 {
		id = body.UserID
	}
	sess, err := s.svc.LoginFixture(r.Context(), id)
	if err != nil {
		writeErr(w, err)
		return
	}
	setSession(w, sess.Token)
	writeJSON(w, http.StatusOK, map[string]any{"id": sess.UserID, "first_name": sess.FirstName})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	if c, err := r.Cookie("qg_session"); err == nil {
		s.svc.Logout(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: "qg_session", Value: "", Path: "/", MaxAge: -1, HttpOnly: true})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	u, err := s.user(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id": u.ID, "first_name": u.FirstName, "username": u.Username, "owner": u.ID == s.owner,
	})
}

func (s *Server) chats(w http.ResponseWriter, r *http.Request) {
	u, err := s.user(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	list, err := s.svc.VisibleChats(r.Context(), u.ID)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"chats": list})
}

func (s *Server) chat(w http.ResponseWriter, r *http.Request) {
	u, id, err := s.userChat(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	view, err := s.svc.ChatDetail(r.Context(), u.ID, id)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, view)
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	u, id, err := s.userChat(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	var body struct {
		WelcomeEnabled      *bool     `json:"welcome_enabled"`
		WelcomeText         *string   `json:"welcome_text"`
		VerifyEnabled       *bool     `json:"verify_enabled"`
		VerifyType          *string   `json:"verify_type"`
		VerifyTimeoutSec    *int      `json:"verify_timeout_sec"`
		VerifyFailAction    *string   `json:"verify_fail_action"`
		QAQuestion          *string   `json:"qa_question"`
		QAAnswers           *[]string `json:"qa_answers"`
		KeywordEnabled      *bool     `json:"keyword_enabled"`
		Keywords            *[]string `json:"keywords"`
		AdEnabled           *bool     `json:"ad_enabled"`
		NicknameEnabled     *bool     `json:"nickname_enabled"`
		BioEnabled          *bool     `json:"bio_enabled"`
		MessageCheckEnabled *bool     `json:"message_check_enabled"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, coreBad("设置无法解析"))
		return
	}
	st, err := s.svc.PatchSettings(r.Context(), u.ID, id, core.SettingsPatch{
		WelcomeEnabled: body.WelcomeEnabled, WelcomeText: body.WelcomeText,
		VerifyEnabled: body.VerifyEnabled, VerifyType: body.VerifyType,
		VerifyTimeoutSec: body.VerifyTimeoutSec, VerifyFailAction: body.VerifyFailAction,
		QAQuestion: body.QAQuestion, QAAnswers: body.QAAnswers,
		KeywordEnabled: body.KeywordEnabled, Keywords: body.Keywords,
		AdEnabled: body.AdEnabled, NicknameEnabled: body.NicknameEnabled,
		BioEnabled: body.BioEnabled, MessageCheckEnabled: body.MessageCheckEnabled,
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) mute(w http.ResponseWriter, r *http.Request) { s.punish(w, r, "mute") }
func (s *Server) unmute(w http.ResponseWriter, r *http.Request) { s.punish(w, r, "unmute") }
func (s *Server) kick(w http.ResponseWriter, r *http.Request) { s.punish(w, r, "kick") }

func (s *Server) punish(w http.ResponseWriter, r *http.Request, kind string) {
	u, id, err := s.userChat(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	var body struct {
		Target  int64 `json:"target_id"`
		Minutes int   `json:"minutes"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, coreBad("无法解析"))
		return
	}
	switch kind {
	case "mute":
		err = s.svc.Mute(r.Context(), u.ID, id, body.Target, body.Minutes)
	case "unmute":
		err = s.svc.Unmute(r.Context(), u.ID, id, body.Target)
	case "kick":
		err = s.svc.Kick(r.Context(), u.ID, id, body.Target)
	}
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) open(w http.ResponseWriter, r *http.Request)  { s.gate(w, r, true) }
func (s *Server) close(w http.ResponseWriter, r *http.Request) { s.gate(w, r, false) }

func (s *Server) gate(w http.ResponseWriter, r *http.Request, open bool) {
	u, id, err := s.userChat(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	if err := s.svc.SetGroupOpen(r.Context(), u.ID, id, open); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) perms(w http.ResponseWriter, r *http.Request) {
	u, id, err := s.userChat(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	var perms model.Permissions
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&perms); err != nil {
		writeErr(w, coreBad("权限无法解析"))
		return
	}
	if err := s.svc.SetMemberPerms(r.Context(), u.ID, id, perms); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) logs(w http.ResponseWriter, r *http.Request) {
	u, id, err := s.userChat(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	logs, err := s.svc.Logs(r.Context(), u.ID, id)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": logs})
}

func (s *Server) audits(w http.ResponseWriter, r *http.Request) {
	u, id, err := s.userChat(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	rows, err := s.svc.Audits(r.Context(), u.ID, id)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"audits": rows})
}

func (s *Server) user(r *http.Request) (model.User, error) {
	c, err := r.Cookie("qg_session")
	if err != nil {
		return model.User{}, coreUnauth("未登录")
	}
	return s.svc.SessionUser(c.Value)
}

func (s *Server) userChat(r *http.Request) (model.User, int64, error) {
	u, err := s.user(r)
	if err != nil {
		return model.User{}, 0, err
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		return model.User{}, 0, coreBad("聊天 ID 无效")
	}
	return u, id, nil
}

func setSession(w http.ResponseWriter, token string) {
	http.SetCookie(w, &http.Cookie{
		Name: "qg_session", Value: token, Path: "/", HttpOnly: true,
		SameSite: http.SameSiteLaxMode, MaxAge: 7 * 24 * 3600,
	})
}

func loopback(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	var op *core.OpError
	if errors.As(err, &op) {
		writeJSON(w, op.Status, map[string]any{"error": op.Msg})
		return
	}
	writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
}

func coreBad(msg string) error    { return &core.OpError{Status: http.StatusBadRequest, Msg: msg} }
func coreDenied(msg string) error { return &core.OpError{Status: http.StatusForbidden, Msg: msg} }
func coreUnauth(msg string) error { return &core.OpError{Status: http.StatusUnauthorized, Msg: msg} }
