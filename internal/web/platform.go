package web

import (
	"encoding/json"
	"net"
	"net/http"
	"strings"

	"qunguan/internal/core"
	"qunguan/internal/model"
)

func miniRequest(r *http.Request) bool {
	if r.Header.Get("X-QG-Client") == "mini" {
		return true
	}
	return strings.HasSuffix(r.URL.Path, "/avatar") && r.URL.Query().Get("client") == "mini"
}
func sessionName(r *http.Request) string {
	if miniRequest(r) {
		return "qg_mini"
	}
	return "qg_session"
}
func secureRequest(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
	}
	local := host == "localhost" || host == "127.0.0.1" || host == "::1"
	return r.TLS != nil || !local || !loopback(r)
}

// 管理端和小程序各用自己的会话。带凭证的修改操作必须来自本站。
func (s *Server) protect(next http.Handler) http.Handler {
	protect := http.NewCrossOriginProtection()
	return protect.Handler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			w.Header().Set("Cache-Control", "no-store")
			if r.Method != "GET" && r.Method != "HEAD" && r.Header.Get("Origin") != "" && !strings.HasPrefix(strings.ToLower(r.Header.Get("Content-Type")), "application/json") {
				writeErr(w, coreBad("请使用 JSON 请求"))
				return
			}
		}
		page := strings.TrimSuffix(r.URL.Path, "/")
		if !strings.HasSuffix(page, "/manage") && !strings.HasSuffix(page, "/revive") && !strings.HasSuffix(page, "/verify") && !strings.HasSuffix(page, "/verify-game") {
			w.Header().Set("X-Frame-Options", "DENY")
		}
		next.ServeHTTP(w, r)
	}))
}
func (s *Server) miniLogin(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Data string `json:"init_data"`
	}
	if !miniRequest(r) || json.NewDecoder(http.MaxBytesReader(w, r.Body, 24576)).Decode(&body) != nil {
		writeErr(w, coreBad("请从 Telegram 打开"))
		return
	}
	sess, err := s.svc.LoginMiniApp(body.Data)
	if err != nil {
		writeErr(w, err)
		return
	}
	setLoginCookie(w, r, "qg_mini", sess.Token)
	writeJSON(w, 200, map[string]any{"id": sess.UserID, "first_name": sess.FirstName, "owner": false})
}
func (s *Server) platform(w http.ResponseWriter, r *http.Request) {
	sess, err := s.ownerSession(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	if !sess.IsOwner {
		writeErr(w, coreDenied("仅平台所有者可访问"))
		return
	}
	if r.Method == "PUT" {
		var p struct {
			PauseJoins   *bool   `json:"pause_joins"`
			PauseAI      *bool   `json:"pause_ai"`
			PauseRevival *bool   `json:"pause_revival"`
			Revision     *uint64 `json:"revision"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&p) != nil || p.PauseJoins == nil || p.PauseAI == nil || p.PauseRevival == nil || p.Revision == nil {
			writeErr(w, coreBad("请重新读取全局设置"))
			return
		}
		err = s.svc.SavePolicy(model.PlatformPolicy{PauseJoins: *p.PauseJoins, PauseAI: *p.PauseAI, PauseRevival: *p.PauseRevival, Revision: *p.Revision})
		if err != nil {
			writeErr(w, err)
			return
		}
	}
	writeJSON(w, 200, s.svc.PlatformOverview())
}

func (s *Server) platformTurnstile(w http.ResponseWriter, r *http.Request) {
	sess, err := s.ownerSession(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	if !sess.IsOwner {
		writeErr(w, coreDenied("仅平台所有者可管理人机验证"))
		return
	}
	if r.Method == http.MethodPut {
		var input struct {
			SiteKey  string  `json:"site_key"`
			Secret   string  `json:"secret"`
			Revision *uint64 `json:"revision"`
		}
		if json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&input) != nil || input.Revision == nil {
			writeErr(w, coreBad("请重新读取人机验证设置。"))
			return
		}
		if err := s.svc.PutPlatformTurnstile(input.SiteKey, input.Secret, *input.Revision); err != nil {
			writeErr(w, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, s.svc.PlatformTurnstile())
}

func (s *Server) security(w http.ResponseWriter, r *http.Request) {
	sess, err := s.ownerSession(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	if !sess.IsOwner {
		writeErr(w, coreDenied("仅平台所有者可管理登录方式"))
		return
	}
	if r.Method == "GET" {
		writeJSON(w, 200, s.svc.PlatformSecurity(sess.Token))
		return
	}
	var body core.SecurityChange
	if json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192)).Decode(&body) != nil {
		writeErr(w, coreBad("无效的安全设置"))
		return
	}
	result, err := s.svc.ChangeSecurity(sess, body, r.Header.Get("Origin"), getClientIP(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, result)
}
func (s *Server) registerKey(w http.ResponseWriter, r *http.Request) {
	sess, err := s.ownerSession(r)
	if err != nil {
		writeErr(w, err)
		return
	}
	if !sess.IsOwner {
		writeErr(w, coreDenied("仅平台所有者可添加通行密钥"))
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 131072)
	if err = s.svc.FinishPasskeyRegistration(sess, r.PathValue("id"), r.Header.Get("Origin"), r); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, map[string]bool{"ok": true})
}
func (s *Server) beginPasskey(w http.ResponseWriter, r *http.Request) {
	result, err := s.svc.StartPasskeyLogin(r.Header.Get("Origin"))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, 200, result)
}
func (s *Server) finishPasskey(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 131072)
	sess, err := s.svc.FinishPasskeyLogin(r.PathValue("id"), r.Header.Get("Origin"), r)
	if err != nil {
		writeErr(w, err)
		return
	}
	setLoginCookie(w, r, "qg_session", sess.Token)
	writeJSON(w, 200, map[string]any{"owner": true, "first_name": sess.FirstName, "id": sess.UserID})
}
