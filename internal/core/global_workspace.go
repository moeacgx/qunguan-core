package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"
	"unicode/utf8"

	"qunguan/internal/jev"
	"qunguan/internal/model"
)

// SystemStatus is the non-secret system state shown on the dashboard and the
// settings page. The *_state fields use a fixed vocabulary:
// "unconfigured" (nothing set), "running" (active), "unknown" (configured but
// not confirmed active, e.g. identity known while polling is stopped).
type SystemStatus struct {
	BotID           int64  `json:"bot_id"`
	BotUsername     string `json:"bot_username"`
	BotConfigured   bool   `json:"bot_configured"`
	BotState        string `json:"bot_state"`
	PollingRunning  bool   `json:"polling_running"`
	PollingState    string `json:"polling_state"` // "running" | "stopped"
	ExpireRunning   bool   `json:"expire_running"`
	JEVConfigured   bool   `json:"jev_configured"`
	JEVState        string `json:"jev_state"`              // "unconfigured" | "running" | "unknown"
	JEVSource       string `json:"jev_source,omitempty"`   // "saved" | "env"
	JEVBaseURL      string `json:"jev_base_url,omitempty"` // URL only, never the key
	JEVModel        string `json:"jev_model,omitempty"`
	JEVDefaultModel string `json:"jev_default_model"`
	JEVTimeoutMS    int    `json:"jev_timeout_ms,omitempty"`
}

// judge returns the active JEV judge under the lock that guards hot swaps.
func (s *Service) judge() jev.Judge {
	s.jevMu.RLock()
	defer s.jevMu.RUnlock()
	return s.jev
}

// GetSystemStatus returns non-secret system state (owner only)
func (s *Service) GetSystemStatus() SystemStatus {
	botID, botUsername := s.tokenManager.GetBotInfo()
	polling := s.IsPolling()

	status := SystemStatus{
		BotID:          botID,
		BotUsername:    botUsername,
		BotConfigured:  botID != 0,
		PollingRunning: polling,
		PollingState:   "stopped",
		ExpireRunning:  s.IsExpireRunning(),
		BotState:       "unconfigured",
		JEVState:       "unconfigured",
	}
	if polling {
		status.PollingState = "running"
	}
	if botID != 0 {
		status.BotState = "unknown"
		if polling {
			status.BotState = "running"
		}
	}

	activeJudge := s.judge()
	defaultModel, defaultTimeout := judgeDefaults(activeJudge)
	status.JEVDefaultModel = defaultModel
	status.JEVTimeoutMS = defaultTimeout
	_, disabled := activeJudge.(jev.Disabled)
	jevCfg := s.store.JEVConfig()
	switch {
	case jevCfg != nil && jevCfg.Configured:
		status.JEVConfigured = true
		status.JEVSource = "saved"
		status.JEVBaseURL = jevCfg.BaseURL
		status.JEVModel = defaultModel
		status.JEVTimeoutMS = defaultTimeout
		if target, err := normalizeJEVTarget(jevCfg.BaseURL, jevCfg.Model, jevCfg.Timeout); err == nil {
			status.JEVModel = target.model
			status.JEVTimeoutMS = target.timeoutMS
		}
		// Saved but the active judge is still the disabled stub: cannot confirm it is live.
		status.JEVState = "running"
		if disabled {
			status.JEVState = "unknown"
		}
	case !disabled:
		// Judge supplied by environment at startup, nothing saved.
		status.JEVConfigured = true
		status.JEVModel = defaultModel
		status.JEVTimeoutMS = defaultTimeout
		status.JEVSource = "env"
		status.JEVState = "running"
	}
	return status
}

const (
	maxModerationRules  = 200
	maxRulePatternRunes = 128
)

func patternLimit(kind string) int {
	if kind == "prompt" {
		return 600
	}
	return maxRulePatternRunes
}

// NormalizeModerationRules validates rules server-side and returns a cleaned
// copy: patterns trimmed, empty mode defaults to "direct", missing IDs are
// generated, IDs must be unique. Used for both global defaults and per-group
// settings so the two paths cannot diverge.
func NormalizeModerationRules(in []model.ModerationRule) ([]model.ModerationRule, error) {
	return normalizeRuleChanges(in, nil)
}

// 旧资料规则曾允许选择删除。只允许原样保留或停用，修改内容时必须改选有效动作。
func normalizeRuleChanges(in, previous []model.ModerationRule) ([]model.ModerationRule, error) {
	if len(in) > maxModerationRules {
		return nil, bad("审核规则过多")
	}
	out := make([]model.ModerationRule, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, r := range in {
		r.Pattern = strings.TrimSpace(r.Pattern)
		if r.Pattern == "" {
			return nil, bad("规则内容不能为空")
		}
		if utf8.RuneCountInString(r.Pattern) > patternLimit(r.Kind) {
			return nil, bad("规则内容太长")
		}
		switch r.Kind {
		case "keyword", "domain":
		case "prompt":
			if !validRuleChoice(r.Action, "mute", "kick", "ban", "delete") || r.Action == "delete" && r.Scope != "message" {
				return nil, bad("请为 AI 提示词选择有效处罚")
			}
			r.Mode = "review"
			r.OwnAction = true
		default:
			return nil, bad("请选择关键词、域名或 AI 提示词")
		}
		switch r.Scope {
		case "message", "nickname", "bio", "message,nickname", "message,bio", "nickname,bio", "all":
		default:
			return nil, bad("请至少选择一个有效的应用范围")
		}
		if r.Mode == "" {
			r.Mode = "direct"
		}
		switch r.Mode {
		case "direct":
			switch r.Action {
			case "allow", "mute", "kick", "ban":
			case "delete":
				if r.Scope != "message" {
					i, found := findRule(previous, r.ID)
					if !found || r.ID == "" {
						return nil, bad("删除消息仅适用于消息规则")
					}
					old := previous[i]
					if r.Disabled {
						old.Disabled = true
					}
					if old != r {
						return nil, bad("请为资料规则重新选择处理方式")
					}
				}
			default:
				return nil, bad("请选择放行、删除、禁言、踢出或封禁")
			}
		case "review":
			if r.Action != "" && r.Kind != "prompt" {
				return nil, bad("审核规则不能指定处理动作")
			}
		default:
			return nil, bad("规则模式只能是直接处理或审核")
		}
		if r.ID == "" {
			r.ID = newRuleID()
		}
		if !validRuleID(r.ID) {
			return nil, bad("规则 ID 只能含字母、数字、下划线和短横线，最长 32 位")
		}
		if seen[r.ID] {
			return nil, bad("规则 ID 重复")
		}
		seen[r.ID] = true
		out = append(out, r)
	}
	return out, nil
}

// validRuleID keeps IDs usable inside Telegram callback data (64 bytes, ':' is a
// separator) and free of markup.
func validRuleID(id string) bool {
	if id == "" || len(id) > 32 {
		return false
	}
	for _, c := range id {
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '_', c == '-':
		default:
			return false
		}
	}
	return true
}

func newRuleID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("r%d", time.Now().UnixNano())
	}
	return "r" + hex.EncodeToString(b)
}

// GetGlobalDefaults returns global default rules (owner only)
func (s *Service) GetGlobalDefaults() *model.GlobalDefaults {
	gd := s.store.GlobalDefaults()
	if gd == nil {
		// Return empty defaults if not set
		return &model.GlobalDefaults{
			RateLimit:        model.DefaultRateLimit(),
			VerifyType:       "math",
			VerifyEntrySec:   60,
			VerifyTimeoutSec: 60,
			VerifyFailAction: "kick",
			WelcomeText:      model.DefaultWelcomeText,
			QAAnswers:        []string{},
			Keywords:         []string{},
			ModerationRules:  []model.ModerationRule{},
			Penalties:        map[string]model.Penalty{},
		}
	}
	if gd.VerifyEntrySec <= 0 {
		gd.VerifyEntrySec = 60
	}
	return gd
}

// PutGlobalDefaults replaces the global defaults without a rules baseline. It is
// for local setup and tests; the web handler uses PutGlobalDefaultsChecked.
func (s *Service) PutGlobalDefaults(defaults model.GlobalDefaults) error {
	return s.putGlobalDefaults(defaults, nil, false, PolicyPatch{})
}

// PutGlobalDefaultsChecked is the web write (owner only). When defaults carry a
// rules list (even an empty one) the caller must pass the rules it read as
// expected; the write is refused with 409 when the stored rules differ, and
// nothing is written. Without a rules list the stored rules are kept, so other
// default fields can be saved on their own.
//
// policy carries the penalties / join-request screening changes. They merge into
// the stored template key by key with their own snapshots, so the Penalties and
// JoinRequestScreening fields of defaults are ignored on this path. A template
// is not tied to any group, so no bot permission applies here.
func (s *Service) PutGlobalDefaultsChecked(defaults model.GlobalDefaults, expected *[]model.ModerationRule, policy PolicyPatch) error {
	return s.putGlobalDefaults(defaults, expected, true, policy)
}

func (s *Service) putGlobalDefaults(defaults model.GlobalDefaults, expected *[]model.ModerationRule, checked bool, policy PolicyPatch) error {
	if defaults.ReminderSeconds < 0 || defaults.ReminderSeconds > 86400 {
		return bad("提醒保留时间为 0 到 86400 秒")
	}
	if checked && defaults.ModerationRules != nil && expected == nil {
		return baselineRequired()
	}
	// Validate using same rules as PatchSettings
	if defaults.VerifyType != "" {
		switch defaults.VerifyType {
		case "image", "grid", "math", "qa", "arcade":
			// Valid
		default:
			return bad("不支持的验证类型")
		}
	}
	if defaults.VerifyFailAction != "" && defaults.VerifyFailAction != "kick" && defaults.VerifyFailAction != "restrict" {
		return bad("失败处理只能是踢出或保持限制")
	}
	if defaults.VerifyTimeoutSec < 1 || defaults.VerifyTimeoutSec > 900 {
		return bad("验证超时需在 1 到 900 秒")
	}
	if defaults.VerifyEntrySec == 0 {
		defaults.VerifyEntrySec = 60
	}
	if defaults.VerifyEntrySec < 1 || defaults.VerifyEntrySec > 900 {
		return bad("入口点击时限需在 1 到 900 秒")
	}

	// Validate QA if type is qa
	if defaults.VerifyType == "qa" {
		if strings.TrimSpace(defaults.QAQuestion) == "" {
			return bad("问答验证需要问题")
		}
		if len(defaults.QAAnswers) == 0 {
			return bad("问答验证需要至少一个答案")
		}
	}

	// Validate welcome text length
	if utf8.RuneCountInString(defaults.WelcomeText) > 1000 {
		return bad("欢迎语太长")
	}

	// Validate QA question length
	if utf8.RuneCountInString(defaults.QAQuestion) > 200 {
		return bad("问题太长")
	}

	if !validMessageMode(defaults.SpeechChecks.MessageMode) {
		return bad("消息检查方式无效")
	}
	if defaults.RateLimit.WindowSeconds == 0 {
		defaults.RateLimit = model.DefaultRateLimit()
	}
	if err := validateRateLimit(defaults.RateLimit); err != nil {
		return err
	}
	keepRules := checked && defaults.ModerationRules == nil
	if !keepRules {
		var previous []model.ModerationRule
		if checked && expected != nil {
			previous = *expected
		}
		rules, err := normalizeRuleChanges(defaults.ModerationRules, previous)
		if err != nil {
			return err
		}
		defaults.ModerationRules = rules
	}

	if !checked {
		// Local setup path: the values are stored as given, after validation.
		pens := make(map[string]model.Penalty, len(defaults.Penalties))
		for k, v := range defaults.Penalties {
			if !model.ValidPenaltyKind(k) {
				return bad("未知的处罚类型 " + k)
			}
			clean, err := ValidatePenalty(v)
			if err != nil {
				return err
			}
			pens[k] = clean
		}
		defaults.Penalties = pens
		if err := ValidateJoinRequestScreening(defaults.JoinRequestScreening); err != nil {
			return err
		}
	}

	// Store: the baseline check and the write share one store lock.
	err := s.store.UpdateGlobalDefaults(func(cur model.GlobalDefaults) (model.GlobalDefaults, error) {
		if checked && defaults.Revision != cur.Revision {
			return cur, settingsConflict()
		}
		defaults.Revision = cur.Revision + 1
		if checked {
			// Same rule as a group: merge only what was sent, compare the snapshots of
			// the changed items, refuse the whole write on any mismatch.
			st := model.Settings{Penalties: cur.Penalties, JoinRequestScreening: cur.JoinRequestScreening}
			if err := applyPolicy(&st, policy); err != nil {
				return cur, err
			}
			defaults.Penalties = st.Penalties
			defaults.JoinRequestScreening = st.JoinRequestScreening
		}
		if keepRules {
			defaults.ModerationRules = cur.ModerationRules
		} else if checked && !sameRules(cur.ModerationRules, *expected) {
			return cur, rulesConflict()
		}
		return defaults, nil
	})
	if err != nil {
		var op *OpError
		if errors.As(err, &op) {
			return err
		}
		slog.Error("failed to save global defaults", "err", err)
		return unauth("全局默认规则保存失败")
	}

	slog.Info("global defaults updated")
	return nil
}

// GetJEVConfig returns JEV configuration with key redacted (owner only)
func (s *Service) GetJEVConfig() *model.JEVConfig {
	jevCfg := s.store.JEVConfig()
	if jevCfg == nil {
		return &model.JEVConfig{
			Model:   jev.DefaultModel,
			Timeout: jev.DefaultTimeoutMS,
		}
	}

	// Redact key
	cfg := *jevCfg
	if cfg.Key != "" {
		cfg.Key = jevKeyPlaceholder
	}
	return &cfg
}

// jevTarget is a cleaned JEV endpoint. The connectivity test and the save path
// both build it with normalizeJEVTarget, so the two cannot disagree on URL
// cleanup, the default model or the timeout.
type jevTarget struct {
	baseURL   string
	host      string
	model     string
	timeoutMS int
}

func normalizeJEVTarget(baseURL, modelStr string, timeout int) (jevTarget, error) {
	baseURL = strings.TrimRight(strings.TrimSpace(baseURL), "/")
	modelStr = strings.TrimSpace(modelStr)
	if modelStr == "" {
		modelStr = jev.DefaultModel
	}
	if timeout <= 0 || timeout > jev.MaxTimeoutMS {
		timeout = jev.DefaultTimeoutMS
	}

	parsedURL, err := url.Parse(baseURL)
	if err != nil || !parsedURL.IsAbs() {
		return jevTarget{}, bad("无效的 JEV 基础 URL")
	}
	// Reject URLs with credentials embedded
	if parsedURL.User != nil {
		return jevTarget{}, bad("URL 不得包含凭据")
	}
	// Reject non-local insecure URLs in production
	scheme := strings.ToLower(parsedURL.Scheme)
	host := strings.ToLower(parsedURL.Hostname())
	isLocal := host == "localhost" || host == "127.0.0.1" || strings.HasPrefix(host, "192.168.") || strings.HasPrefix(host, "10.") || strings.HasPrefix(host, "172.16.")
	if scheme == "http" && !isLocal {
		return jevTarget{}, bad("生产环境必须使用 HTTPS")
	}
	if scheme != "http" && scheme != "https" {
		return jevTarget{}, bad("仅支持 HTTP 或 HTTPS")
	}
	return jevTarget{baseURL: baseURL, host: host, model: modelStr, timeoutMS: timeout}, nil
}

// TestJEVConnectivity tests a JEV endpoint without saving it (owner only). It
// accepts the same fields as the save call and uses the same timeout.
func (s *Service) TestJEVConnectivity(ctx context.Context, baseURL, key, modelStr string, timeout int) error {
	t, err := normalizeJEVTarget(baseURL, modelStr, timeout)
	if err != nil {
		return err
	}
	// A placeholder key means "use the saved key", but only for the saved URL.
	// For any other address the caller must supply a key, so the stored secret
	// is never sent to a replaced endpoint.
	key, err = s.resolveJEVKey(t.baseURL, key)
	if err != nil {
		return err
	}
	if key == "" {
		return bad("密钥不能为空")
	}
	return s.testJEV(ctx, t, key)
}

func (s *Service) testJEV(ctx context.Context, t jevTarget, key string) error {
	// Temporary client with the saved timeout; it never touches the live judge.
	testClient := jev.New(t.baseURL, key, t.model, time.Duration(t.timeoutMS)*time.Millisecond)
	testReq := jev.Request{
		Kind:   "verify-new-member",
		Text:   "测试连通性",
		ChatID: -100123456789,
		UserID: 123456789,
		Model:  t.model,
	}
	if _, err := testClient.Judge(ctx, testReq); err != nil {
		// Sanitize error - don't expose URL or secrets
		msg := strings.ToLower(err.Error())
		switch {
		case strings.Contains(msg, "deadline exceeded") || strings.Contains(msg, "timeout"):
			return bad("JEV 端点超时，请检查地址和网络")
		case strings.Contains(msg, "connection refused"):
			return bad("JEV 端点连接被拒绝，请检查服务是否运行")
		case strings.Contains(msg, "no such host"):
			return bad("JEV 端点地址无法解析")
		case strings.Contains(msg, "unauthorized") || strings.Contains(msg, "403") || strings.Contains(msg, "401"):
			return bad("JEV 密钥验证失败")
		}
		return bad("JEV 连通性测试失败")
	}
	slog.Info("JEV connectivity test succeeded", "host", t.host, "model", t.model, "timeout_ms", t.timeoutMS)
	return nil
}

// PutJEVConfig saves JEV configuration (owner only)
func (s *Service) PutJEVConfig(ctx context.Context, baseURL, key, modelStr string, timeout int) error {
	return s.putJEVConfigInternal(ctx, baseURL, key, modelStr, timeout, true)
}

// putJEVConfigInternal is the internal implementation with optional connectivity test
func (s *Service) putJEVConfigInternal(ctx context.Context, baseURL, key, modelStr string, timeout int, testConnectivity bool) error {
	t, err := normalizeJEVTarget(baseURL, modelStr, timeout)
	if err != nil {
		return err
	}
	// Placeholder means keep the existing key, but NOT if the URL changed.
	key, err = s.resolveJEVKey(t.baseURL, key)
	if err != nil {
		return err
	}
	if key == "" {
		return bad("密钥不能为空")
	}
	// Test connectivity before saving (don't save if connection fails)
	if testConnectivity {
		if err := s.testJEV(ctx, t, key); err != nil {
			// Keep old config and running client - return error
			slog.Warn("JEV connectivity test failed, keeping old config", "err", err)
			return err
		}
	}

	cfg := &model.JEVConfig{
		BaseURL:    t.baseURL,
		Key:        key,
		Model:      t.model,
		Timeout:    t.timeoutMS,
		Configured: true,
	}
	// 持久化与热切换保持相同顺序。耗时的连通测试在锁外完成。
	s.jevMu.Lock()
	defer s.jevMu.Unlock()
	if err := s.store.PutJEVConfig(cfg); err != nil {
		slog.Error("failed to save JEV config", "err", err)
		// Keep old config and running client
		return unauth("JEV 配置保存失败")
	}

	s.jevRevision++
	s.jev = jev.New(t.baseURL, key, t.model, time.Duration(t.timeoutMS)*time.Millisecond)

	slog.Info("JEV client reinitialized", "host", t.host, "model", t.model, "timeout_ms", t.timeoutMS)
	return nil
}

const jevKeyPlaceholder = "***已配置***"

// resolveJEVKey turns the redacted placeholder back into the saved key, only
// when baseURL equals the saved URL. Any other URL needs an explicit new key.
func (s *Service) resolveJEVKey(baseURL, key string) (string, error) {
	if key != jevKeyPlaceholder {
		return key, nil
	}
	if cfg := s.store.JEVConfig(); cfg != nil && cfg.Configured && cfg.BaseURL == baseURL {
		return cfg.Key, nil
	}
	return "", bad("更改地址时必须提供新密钥")
}
