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
	"time"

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
	mux.HandleFunc("POST /api/auth/mini", s.miniLogin)
	mux.HandleFunc("POST /api/auth/passkey/start", s.beginPasskey)
	mux.HandleFunc("POST /api/auth/passkey/finish/{id}", s.finishPasskey)
	mux.HandleFunc("GET /api/owner/overview", s.platform)
	mux.HandleFunc("PUT /api/owner/policy", s.platform)
	mux.HandleFunc("GET /api/owner/security", s.security)
	mux.HandleFunc("POST /api/owner/security", s.security)
	mux.HandleFunc("POST /api/owner/register/{id}", s.registerKey)
	mux.HandleFunc("POST /api/revive", s.revive)
	mux.HandleFunc("POST /api/verify/turnstile", s.turnstile)
	mux.HandleFunc("GET /api/auth/config", s.config)
	mux.HandleFunc("GET /api/auth/owner-status", s.ownerStatus)
	mux.HandleFunc("POST /api/auth/initial-setup", s.initialSetup)
	mux.HandleFunc("POST /api/auth/owner-login", s.ownerLogin)
	mux.HandleFunc("POST /api/auth/telegram", s.loginTelegram)
	mux.HandleFunc("POST /api/auth/logout", s.logout)
	if local {
		mux.HandleFunc("POST /api/auth/local-fixture", s.loginFixture)
	}
	mux.HandleFunc("GET /api/me", s.me)
	mux.HandleFunc("POST /api/owner/token-validate", s.validateToken)
	mux.HandleFunc("POST /api/owner/token-commit", s.commitToken)
	mux.HandleFunc("GET /api/owner/system-status", s.systemStatus)
	mux.HandleFunc("GET /api/owner/global-defaults", s.getGlobalDefaults)
	mux.HandleFunc("PUT /api/owner/global-defaults", s.putGlobalDefaults)
	mux.HandleFunc("GET /api/owner/jev-config", s.getJEVConfig)
	mux.HandleFunc("POST /api/owner/jev-test", s.testJEVConnectivity)
	mux.HandleFunc("PUT /api/owner/jev-config", s.putJEVConfig)
	mux.HandleFunc("GET /api/owner/model-configs", s.getModelConfigs)
	mux.HandleFunc("PUT /api/owner/model-configs", s.putModelConfigs)
	mux.HandleFunc("GET /api/owner/turnstile-config", s.platformTurnstile)
	mux.HandleFunc("PUT /api/owner/turnstile-config", s.platformTurnstile)
	mux.HandleFunc("GET /api/chats", s.chats)
	mux.HandleFunc("GET /api/chats/{id}/avatar", s.chatAvatar)
	mux.HandleFunc("GET /api/chats/{id}", s.chat)
	mux.HandleFunc("PUT /api/chats/{id}/settings", s.putSettings)
	mux.HandleFunc("POST /api/chats/{id}/mute", s.mute)
	mux.HandleFunc("POST /api/chats/{id}/unmute", s.unmute)
	mux.HandleFunc("POST /api/chats/{id}/kick", s.kick)
	mux.HandleFunc("POST /api/chats/{id}/ban", s.ban)
	mux.HandleFunc("POST /api/chats/{id}/open", s.open)
	mux.HandleFunc("POST /api/chats/{id}/close", s.close)
	mux.HandleFunc("PUT /api/chats/{id}/perms", s.perms)
	mux.HandleFunc("GET /api/chats/{id}/logs", s.logs)
	mux.HandleFunc("GET /api/chats/{id}/audits", s.audits)
	mux.HandleFunc("GET /api/chats/{id}/statistics", s.statistics)
	mux.HandleFunc("GET /api/chats/{id}/member-statistics", s.memberStatistics)
	mux.HandleFunc("POST /api/chats/{id}/clone", s.cloneSettings)
	mux.HandleFunc("POST /api/chats/{id}/deleted-members/scan", s.scanDeletedMembers)
	mux.HandleFunc("POST /api/chats/{id}/deleted-members/remove", s.removeDeletedMember)
	sub, err := fs.Sub(dist, "dist")
	if err != nil {
		panic(err)
	}
	mux.Handle("/", spa(sub))
	return s.protect(mux)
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
	totp, keys := s.svc.PlatformMethods()
	_, bot := s.svc.GetCurrentBotInfo()
	writeJSON(w, http.StatusOK, map[string]any{
		"totp": totp, "passkeys": keys, "bot_username": bot,
		"mini_configured":        s.svc.MiniAppURL() != "",
		"local_fixture":          s.local,
		"fixtures":               s.svc.LocalFixtures(),
		"owner_configured":       s.svc.OwnerAuthStatus(),
		"needs_first_time_setup": s.svc.NeedsFirstTimeSetup(),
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
	setLoginCookie(w, r, "qg_session", sess.Token)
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
	setLoginCookie(w, r, "qg_session", sess.Token)
	writeJSON(w, http.StatusOK, map[string]any{"id": sess.UserID, "first_name": sess.FirstName})
}

func (s *Server) logout(w http.ResponseWriter, r *http.Request) {
	name := sessionName(r)
	if c, err := r.Cookie(name); err == nil {
		s.svc.Logout(c.Value)
	}
	http.SetCookie(w, &http.Cookie{Name: name, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, Secure: secureRequest(r), SameSite: http.SameSiteLaxMode})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) ownerStatus(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"configured":             s.svc.OwnerAuthStatus(),
		"needs_first_time_setup": s.svc.NeedsFirstTimeSetup(),
	})
}

func (s *Server) initialSetup(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ActivationCode  string `json:"activation_code"`
		Password        string `json:"password"`
		ConfirmPassword string `json:"confirm_password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, coreBad("无法解析"))
		return
	}

	sourceIP := getClientIP(r)
	isLoopback := loopback(r)

	if err := s.svc.InitialSetup(body.ActivationCode, body.Password, body.ConfirmPassword, sourceIP, isLoopback); err != nil {
		writeErr(w, err)
		return
	}

	// Log in after successful setup
	sess, err := s.svc.LoginOwnerPassword(body.Password, sourceIP)
	if err != nil {
		// Setup succeeded but login failed - still return success
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "设置成功，请重新登录"})
		return
	}

	setLoginCookie(w, r, "qg_session", sess.Token)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":         true,
		"id":         sess.UserID,
		"first_name": sess.FirstName,
		"owner":      true,
	})
}

func (s *Server) ownerLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Code     string `json:"code"`
		Password string `json:"password"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, coreBad("无法解析"))
		return
	}
	sourceIP := getClientIP(r)
	sess, err := s.svc.LoginPlatform(body.Password, body.Code, sourceIP)
	if err != nil {
		writeErr(w, err)
		return
	}
	setLoginCookie(w, r, "qg_session", sess.Token)
	writeJSON(w, http.StatusOK, map[string]any{"id": sess.UserID, "first_name": sess.FirstName, "owner": true})
}

func (s *Server) validateToken(w http.ResponseWriter, r *http.Request) {
	sess, err := s.ownerSession(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	if !sess.IsOwner {
		writeErr(w, coreDenied("仅所有者可更换 Token"))
		return
	}
	var body struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, coreBad("无法解析"))
		return
	}
	if err := s.svc.ValidateBotToken(r.Context(), body.Token); err != nil {
		writeErr(w, err)
		return
	}
	botID, botUsername, ok := s.svc.GetCandidateBotInfo()
	if !ok {
		writeErr(w, coreBad("候选 Token 状态异常"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"message":      "Token 验证成功，可以提交",
		"bot_id":       botID,
		"bot_username": botUsername,
	})
}

func (s *Server) commitToken(w http.ResponseWriter, r *http.Request) {
	sess, err := s.ownerSession(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	if !sess.IsOwner {
		writeErr(w, coreDenied("仅所有者可更换 Token"))
		return
	}
	if err := s.svc.CommitBotToken(r.Context()); err != nil {
		writeErr(w, err)
		return
	}
	s.svc.PlatformAudit("启用机器人令牌")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "Token 已生效"})
}

func (s *Server) systemStatus(w http.ResponseWriter, r *http.Request) {
	sess, err := s.ownerSession(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	if !sess.IsOwner {
		writeErr(w, coreDenied("仅所有者可查看系统状态"))
		return
	}
	status := s.svc.GetSystemStatus()
	writeJSON(w, http.StatusOK, status)
}

func (s *Server) getGlobalDefaults(w http.ResponseWriter, r *http.Request) {
	sess, err := s.ownerSession(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	if !sess.IsOwner {
		writeErr(w, coreDenied("仅所有者可读取全局默认规则"))
		return
	}
	defaults := s.svc.GetGlobalDefaults()
	writeJSON(w, http.StatusOK, defaults)
}

func (s *Server) putGlobalDefaults(w http.ResponseWriter, r *http.Request) {
	sess, err := s.ownerSession(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	if !sess.IsOwner {
		writeErr(w, coreDenied("仅所有者可修改全局默认规则"))
		return
	}
	var body struct {
		model.GlobalDefaults
		// The rules exactly as the page read them ([] when there were none).
		ExpectedModerationRules *[]model.ModerationRule `json:"expected_moderation_rules"`
		// Per-key merge: a key present with null clears it, absent keys are kept.
		// These shadow the embedded fields of the same JSON name.
		Penalties                    map[string]*model.Penalty       `json:"penalties"`
		ExpectedPenalties            map[string]*model.Penalty       `json:"expected_penalties"`
		JoinRequestScreening         *core.JoinRequestScreeningPatch `json:"join_request_screening"`
		ExpectedJoinRequestScreening *model.JoinRequestScreening     `json:"expected_join_request_screening"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, coreBad("无法解析"))
		return
	}
	policy := core.PolicyPatch{
		Penalties: body.Penalties, ExpectedPenalties: body.ExpectedPenalties,
		JoinRequestScreening: body.JoinRequestScreening, ExpectedJoinRequestScreening: body.ExpectedJoinRequestScreening,
	}
	if err := s.svc.PutGlobalDefaultsChecked(body.GlobalDefaults, body.ExpectedModerationRules, policy); err != nil {
		writeErr(w, err)
		return
	}
	s.svc.PlatformAudit("保存新群默认模板")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) getJEVConfig(w http.ResponseWriter, r *http.Request) {
	sess, err := s.ownerSession(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	if !sess.IsOwner {
		writeErr(w, coreDenied("仅所有者可读取 JEV 配置"))
		return
	}
	cfg := s.svc.GetJEVConfig()
	writeJSON(w, http.StatusOK, cfg)
}

func (s *Server) testJEVConnectivity(w http.ResponseWriter, r *http.Request) {
	sess, err := s.ownerSession(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	if !sess.IsOwner {
		writeErr(w, coreDenied("仅所有者可测试 JEV 连通性"))
		return
	}
	var body struct {
		BaseURL string `json:"base_url"`
		Key     string `json:"key"`
		Model   string `json:"model"`
		Timeout int    `json:"timeout_ms"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, coreBad("无法解析"))
		return
	}
	if err := s.svc.TestJEVConnectivity(r.Context(), body.BaseURL, body.Key, body.Model, body.Timeout); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "JEV 连通性测试成功"})
}

func (s *Server) putJEVConfig(w http.ResponseWriter, r *http.Request) {
	sess, err := s.ownerSession(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	if !sess.IsOwner {
		writeErr(w, coreDenied("仅所有者可修改 JEV 配置"))
		return
	}
	var body struct {
		BaseURL string `json:"base_url"`
		Key     string `json:"key"`
		Model   string `json:"model"`
		Timeout int    `json:"timeout_ms"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, coreBad("无法解析"))
		return
	}
	if err := s.svc.PutJEVConfig(r.Context(), body.BaseURL, body.Key, body.Model, body.Timeout); err != nil {
		writeErr(w, err)
		return
	}
	s.svc.PlatformAudit("更新 JEV 审核服务")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) getModelConfigs(w http.ResponseWriter, r *http.Request) {
	sess, err := s.ownerSession(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	if !sess.IsOwner {
		writeErr(w, coreDenied("仅所有者可读取模型配置"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"configs": s.svc.GetModelConfigs()})
}

func (s *Server) putModelConfigs(w http.ResponseWriter, r *http.Request) {
	sess, err := s.ownerSession(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	if !sess.IsOwner {
		writeErr(w, coreDenied("仅所有者可修改模型配置"))
		return
	}
	var body struct {
		Configs map[string]model.ModelConfig `json:"configs"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, coreBad("无法解析模型配置"))
		return
	}
	if err := s.svc.PutModelConfigs(body.Configs); err != nil {
		writeErr(w, err)
		return
	}
	s.svc.PlatformAudit("更新模型能力配置")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "configs": s.svc.GetModelConfigs()})
}

func (s *Server) me(w http.ResponseWriter, r *http.Request) {
	if !miniRequest(r) {
		if sess, err := s.ownerSession(r); err == nil && sess.IsOwner {
			writeJSON(w, 200, map[string]any{"id": sess.UserID, "first_name": "平台所有者", "owner": true})
			return
		}
	}
	u, err := s.user(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]any{"id": u.ID, "first_name": u.FirstName, "username": u.Username, "owner": false})
}

func (s *Server) chats(w http.ResponseWriter, r *http.Request) {
	u, err := s.user(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	list := s.svc.ChatDirectory(r.Context(), u.ID)
	if miniRequest(r) {
		writeJSON(w, http.StatusOK, list)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"chats": list.Chats})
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

func (s *Server) chatAvatar(w http.ResponseWriter, r *http.Request) {
	u, id, err := s.userChat(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	avatar, err := s.svc.ChatAvatar(r.Context(), u.ID, id)
	if err != nil {
		if op := new(core.OpError); errors.As(err, &op) && op.Status == http.StatusNotFound {
			http.NotFound(w, r)
			return
		}
		writeErr(w, err)
		return
	}
	if len(avatar) == 0 {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Cache-Control", "private, max-age=300")
	w.Header().Set("Content-Type", http.DetectContentType(avatar))
	_, _ = w.Write(avatar)
}

func (s *Server) putSettings(w http.ResponseWriter, r *http.Request) {
	u, id, err := s.userChat(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	var body struct {
		ExpectedAIAvailable  *bool               `json:"expected_ai_available"`
		ReminderSeconds      map[string]int      `json:"reminder_seconds"`
		VerifyResultDisabled *bool               `json:"verify_result_disabled"`
		AdminApproval        *bool               `json:"admin_approval"`
		RevivalEnabled       *bool               `json:"revival_enabled"`
		RevivalMode          *string             `json:"revival_mode"`
		RevivalGames         *[]string           `json:"revival_games"`
		ExpectedUpdatedAt    *time.Time          `json:"expected_updated_at"`
		NicknameDirectOnly   *bool               `json:"nickname_direct_only"`
		BioDirectOnly        *bool               `json:"bio_direct_only"`
		RateLimit            *model.RateLimit    `json:"rate_limit"`
		ExpectedRateLimit    *model.RateLimit    `json:"expected_rate_limit"`
		WelcomeEnabled       *bool               `json:"welcome_enabled"`
		SpeechChecks         *model.SpeechChecks `json:"speech_checks"`
		ExpectedSpeechChecks *model.SpeechChecks `json:"expected_speech_checks"`
		AntiSpam             *model.AntiSpam     `json:"anti_spam"`
		ExpectedAntiSpam     *model.AntiSpam     `json:"expected_anti_spam"`
		AntiRepeat           *model.AntiRepeat   `json:"anti_repeat"`
		ExpectedAntiRepeat   *model.AntiRepeat   `json:"expected_anti_repeat"`
		NewMemberRestriction *struct {
			Enabled *bool `json:"enabled"`
			Minutes *int  `json:"minutes"`
		} `json:"new_member_restriction"`
		ExpectedNewMemberRestriction    *model.NewMemberRestriction `json:"expected_new_member_restriction"`
		NightMode                       *model.NightMode            `json:"night_mode"`
		ExpectedNightMode               *model.NightMode            `json:"expected_night_mode"`
		MemberStatisticsEnabled         *bool                       `json:"member_statistics_enabled"`
		ExpectedMemberStatisticsEnabled *bool                       `json:"expected_member_statistics_enabled"`
		StatisticsEnabled               *bool                       `json:"statistics_enabled"`
		ExpectedStatisticsEnabled       *bool                       `json:"expected_statistics_enabled"`
		ControlAccess                   *string                     `json:"control_access"`
		ExpectedControlAccess           *string                     `json:"expected_control_access"`
		WelcomeText                     *string                     `json:"welcome_text"`
		WelcomeButtons                  *[]model.WelcomeButton      `json:"welcome_buttons"`
		WelcomeButtonLayout             *string                     `json:"welcome_button_layout"`
		VerifyEnabled                   *bool                       `json:"verify_enabled"`
		VerifyType                      *string                     `json:"verify_type"`
		VerifyEntrySec                  *int                        `json:"verify_entry_sec"`
		TurnstileSiteKey                json.RawMessage             `json:"turnstile_site_key"`
		TurnstileSecret                 json.RawMessage             `json:"turnstile_secret"`
		VerifyTimeoutSec                *int                        `json:"verify_timeout_sec"`
		VerifyFailAction                *string                     `json:"verify_fail_action"`
		QAQuestion                      *string                     `json:"qa_question"`
		QAAnswers                       *[]string                   `json:"qa_answers"`
		KeywordEnabled                  *bool                       `json:"keyword_enabled"`
		Keywords                        *[]string                   `json:"keywords"`
		AdEnabled                       *bool                       `json:"ad_enabled"`
		NicknameEnabled                 *bool                       `json:"nickname_enabled"`
		BioEnabled                      *bool                       `json:"bio_enabled"`
		RequireAvatar                   *bool                       `json:"require_avatar"`
		RequireUsername                 *bool                       `json:"require_username"`
		MessageCheckEnabled             *bool                       `json:"message_check_enabled"`
		// nil keeps the saved rules, an empty list clears them, otherwise the
		// list replaces them after server-side validation.
		ModerationRules *[]model.ModerationRule `json:"moderation_rules"`
		// The rules exactly as the page read them ([] when there were none).
		// Required with moderation_rules; a mismatch is a 409 and writes nothing.
		ExpectedModerationRules *[]model.ModerationRule `json:"expected_moderation_rules"`
		// Per-key merge: a key present with null clears it, absent keys are kept.
		// Each changed key needs its previous value in expected_penalties (null when
		// the key was missing).
		Penalties            map[string]*model.Penalty       `json:"penalties"`
		ExpectedPenalties    map[string]*model.Penalty       `json:"expected_penalties"`
		JoinRequestScreening *core.JoinRequestScreeningPatch `json:"join_request_screening"`
		// The full value read, required whenever join_request_screening changes.
		ExpectedJoinRequestScreening *model.JoinRequestScreening `json:"expected_join_request_screening"`
	}
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&body); err != nil {
		writeErr(w, coreBad("设置无法解析"))
		return
	}
	if body.TurnstileSiteKey != nil || body.TurnstileSecret != nil {
		writeErr(w, coreDenied("人机验证由平台统一管理，请重新打开小程序。"))
		return
	}
	var restriction *model.NewMemberRestriction
	if value := body.NewMemberRestriction; value != nil {
		if value.Enabled == nil || value.Minutes == nil {
			writeErr(w, coreBad("请明确设置启用状态和禁言时长，0 表示永久"))
			return
		}
		restriction = &model.NewMemberRestriction{Enabled: *value.Enabled, Minutes: *value.Minutes}
	}
	st, err := s.svc.PatchSettings(r.Context(), u.ID, id, core.SettingsPatch{
		ExpectedAIAvailable:  body.ExpectedAIAvailable,
		ReminderSeconds:      body.ReminderSeconds,
		VerifyResultDisabled: body.VerifyResultDisabled,
		AdminApproval:        body.AdminApproval, RevivalEnabled: body.RevivalEnabled,
		RevivalMode: body.RevivalMode, RevivalGames: body.RevivalGames,
		ExpectedUpdatedAt:  body.ExpectedUpdatedAt,
		NicknameDirectOnly: body.NicknameDirectOnly, BioDirectOnly: body.BioDirectOnly,
		RateLimit: body.RateLimit, ExpectedRateLimit: body.ExpectedRateLimit,
		AntiSpam: body.AntiSpam, ExpectedAntiSpam: body.ExpectedAntiSpam,
		AntiRepeat: body.AntiRepeat, ExpectedAntiRepeat: body.ExpectedAntiRepeat,
		NewMemberRestriction: restriction, ExpectedNewMemberRestriction: body.ExpectedNewMemberRestriction,
		SpeechChecks: body.SpeechChecks, ExpectedSpeechChecks: body.ExpectedSpeechChecks,
		NightMode: body.NightMode, ExpectedNightMode: body.ExpectedNightMode,
		MemberStatisticsEnabled: body.MemberStatisticsEnabled, ExpectedMemberStatisticsEnabled: body.ExpectedMemberStatisticsEnabled,
		StatisticsEnabled: body.StatisticsEnabled, ExpectedStatisticsEnabled: body.ExpectedStatisticsEnabled,
		ControlAccess: body.ControlAccess, ExpectedControlAccess: body.ExpectedControlAccess,
		WelcomeEnabled: body.WelcomeEnabled, WelcomeText: body.WelcomeText,
		WelcomeButtons: body.WelcomeButtons, WelcomeButtonLayout: body.WelcomeButtonLayout,
		VerifyEnabled: body.VerifyEnabled, VerifyType: body.VerifyType,
		VerifyEntrySec:   body.VerifyEntrySec,
		VerifyTimeoutSec: body.VerifyTimeoutSec, VerifyFailAction: body.VerifyFailAction,
		QAQuestion: body.QAQuestion, QAAnswers: body.QAAnswers,
		KeywordEnabled: body.KeywordEnabled, Keywords: body.Keywords,
		AdEnabled: body.AdEnabled, NicknameEnabled: body.NicknameEnabled,
		RequireAvatar: body.RequireAvatar, RequireUsername: body.RequireUsername,
		BioEnabled: body.BioEnabled, MessageCheckEnabled: body.MessageCheckEnabled,
		ModerationRules: body.ModerationRules, ExpectedModerationRules: body.ExpectedModerationRules,
		Policy: core.PolicyPatch{
			Penalties: body.Penalties, ExpectedPenalties: body.ExpectedPenalties,
			JoinRequestScreening: body.JoinRequestScreening, ExpectedJoinRequestScreening: body.ExpectedJoinRequestScreening,
		},
	})
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) mute(w http.ResponseWriter, r *http.Request)   { s.punish(w, r, "mute") }
func (s *Server) unmute(w http.ResponseWriter, r *http.Request) { s.punish(w, r, "unmute") }
func (s *Server) ban(w http.ResponseWriter, r *http.Request)    { s.punish(w, r, "ban") }
func (s *Server) kick(w http.ResponseWriter, r *http.Request)   { s.punish(w, r, "kick") }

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
	case "ban":
		err = s.svc.Ban(r.Context(), u.ID, id, body.Target)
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
	c, err := r.Cookie(sessionName(r))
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

func setLoginCookie(w http.ResponseWriter, r *http.Request, name, token string) {
	mode := http.SameSiteLaxMode
	if name == "qg_mini" && secureRequest(r) {
		mode = http.SameSiteNoneMode
	}
	http.SetCookie(w, &http.Cookie{Name: name, Value: token, Path: "/", HttpOnly: true, Secure: secureRequest(r), SameSite: mode, MaxAge: 7 * 24 * 3600})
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
		out := map[string]any{"error": op.Msg}
		if op.Code != "" {
			out["code"] = op.Code
		}
		writeJSON(w, op.Status, out)
		return
	}
	writeJSON(w, http.StatusInternalServerError, map[string]any{"error": err.Error()})
}

func coreBad(msg string) error    { return &core.OpError{Status: http.StatusBadRequest, Msg: msg} }
func coreDenied(msg string) error { return &core.OpError{Status: http.StatusForbidden, Msg: msg} }
func coreUnauth(msg string) error { return &core.OpError{Status: http.StatusUnauthorized, Msg: msg} }

func (s *Server) ownerSession(r *http.Request) (model.WebSession, error) {
	if miniRequest(r) {
		return model.WebSession{}, coreDenied("平台管理需要所有者登录")
	}
	c, err := r.Cookie("qg_session")
	if err != nil {
		return model.WebSession{}, coreUnauth("未登录")
	}
	sess, ok := s.svc.GetSession(c.Value)
	if !ok || !time.Now().Before(sess.ExpiresAt) {
		return model.WebSession{}, coreUnauth("登录已失效")
	}
	return sess, nil
}

func getClientIP(r *http.Request) string {
	// Security: Never trust forwarded headers for rate limiting.
	// Use only the actual TCP connection source (RemoteAddr).
	// A reverse proxy can spoof X-Forwarded-For, defeating rate limits.
	// If behind a trusted reverse proxy, verify its configuration
	// and ensure it validates client IPs before forwarding.
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func (s *Server) turnstile(w http.ResponseWriter, r *http.Request) {
	var input core.TurnstileInput
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 24576)).Decode(&input) != nil {
		writeErr(w, coreBad("无效的验证请求"))
		return
	}
	result, err := s.svc.Turnstile(r.Context(), input)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}

func (s *Server) revive(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	var input core.RevivalInput
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 24576)).Decode(&input); err != nil {
		writeErr(w, coreBad("无效的挑战请求"))
		return
	}
	result, err := s.svc.Revival(r.Context(), input)
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, result)
}
