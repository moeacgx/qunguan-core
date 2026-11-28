package jev

import (
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// Rule is an operator-supplied stand-in rule. It is not a built-in word list.
type Rule struct {
	Kind     string `json:"kind"`
	Contains string `json:"contains"`
	Action   string `json:"action"`
}

// Stub is the local judgment stand-in. It is not an online model.
// Keyword hits come only from the request's per-chat policy. Other kinds use
// rules posted by the test or operator. Responses say provider=local-jev-stub
// and live_model=false, except mode pretend-live, which the client rejects.
type Stub struct {
	mu    sync.Mutex
	rules []Rule
	mode  string
	seen  []Request
}

func NewStub() *Stub {
	return &Stub{mode: "ok"}
}

func (s *Stub) SetRules(rules []Rule) {
	cp := make([]Rule, len(rules))
	copy(cp, rules)
	s.mu.Lock()
	s.rules = cp
	s.mu.Unlock()
}

func (s *Stub) SetMode(mode string) {
	s.mu.Lock()
	s.mode = mode
	s.mu.Unlock()
}

func (s *Stub) Seen() []Request {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]Request, len(s.seen))
	for i, req := range s.seen {
		out[i] = cloneRequest(req)
	}
	return out
}

func (s *Stub) ResetSeen() {
	s.mu.Lock()
	s.seen = nil
	s.mu.Unlock()
}

func (s *Stub) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /ready", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, map[string]any{"ok": true, "provider": LocalProvider, "live_model": false})
	})
	mux.HandleFunc("POST /admin/rules", s.adminRules)
	mux.HandleFunc("POST /admin/mode", s.adminMode)
	mux.HandleFunc("POST /v1/judge", s.serveJudge)
	return mux
}

func (s *Stub) adminRules(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Rules []Rule `json:"rules"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.SetRules(body.Rules)
	writeJSON(w, map[string]any{"ok": true, "provider": LocalProvider, "live_model": false})
}

func (s *Stub) adminMode(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Mode string `json:"mode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.SetMode(body.Mode)
	writeJSON(w, map[string]any{"ok": true, "provider": LocalProvider, "live_model": false})
}

func (s *Stub) serveJudge(w http.ResponseWriter, r *http.Request) {
	var req Request
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	s.seen = append(s.seen, cloneRequest(req))
	mode := s.mode
	rules := append([]Rule(nil), s.rules...)
	s.mu.Unlock()

	switch mode {
	case "500":
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"ok": false, "provider": LocalProvider, "live_model": false, "reason": "stub failure",
		})
		return
	case "hang":
		timer := time.NewTimer(5 * time.Second)
		defer timer.Stop()
		select {
		case <-r.Context().Done():
		case <-timer.C:
			http.Error(w, "stub timeout", http.StatusGatewayTimeout)
		}
		return
	case "unknown":
		writeJSON(w, Result{
			OK: true, Action: "confuse", Reason: "stub unknown",
			Provider: LocalProvider, LiveModel: false,
		})
		return
	case "pretend-live":
		writeJSON(w, Result{
			OK: true, Action: "delete", Reason: "stub pretends to be live",
			Provider: LocalProvider, LiveModel: true,
		})
		return
	}

	action, reason, matched := decide(req, rules)
	writeJSON(w, Result{
		OK: true, Action: action, Reason: reason, Matched: matched,
		Provider: LocalProvider, LiveModel: false,
	})
}

func decide(req Request, rules []Rule) (string, string, []string) {
	if req.Kind == "keyword" {
		if word, ok := policyKeyword(req); ok {
			return "delete", "policy keyword", []string{word}
		}
	}
	for _, rule := range rules {
		if rule.Kind != req.Kind || strings.TrimSpace(rule.Contains) == "" {
			continue
		}
		if !strings.Contains(req.Text, rule.Contains) {
			continue
		}
		if req.Kind == "keyword" && !keywordInPolicy(req.Policy, rule.Contains) {
			continue
		}
		action := rule.Action
		if action == "" {
			action = "allow"
		}
		return action, "stub rule", []string{rule.Contains}
	}
	return "allow", "stub default allow", nil
}

func policyKeyword(req Request) (string, bool) {
	for _, kw := range req.Policy.Keywords {
		kw = strings.TrimSpace(kw)
		if kw != "" && strings.Contains(req.Text, kw) {
			return kw, true
		}
	}
	return "", false
}

// keywordInPolicy stops a stub rule for one chat's word from firing when the
// request carried a different chat's list. An empty list still honors a direct
// rule so the stand-in can be configured without a policy.
func keywordInPolicy(p Policy, token string) bool {
	if len(p.Keywords) == 0 {
		return true
	}
	token = strings.TrimSpace(token)
	for _, kw := range p.Keywords {
		kw = strings.TrimSpace(kw)
		if kw == "" {
			continue
		}
		if kw == token || strings.Contains(kw, token) || strings.Contains(token, kw) {
			return true
		}
	}
	return false
}

func cloneRequest(req Request) Request {
	req.Policy.Keywords = append([]string(nil), req.Policy.Keywords...)
	return req
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}
