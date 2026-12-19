package core

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/store"
	"qunguan/internal/tglogin"
)

const siteverifyURL = "https://challenges.cloudflare.com/turnstile/v0/siteverify"

var errTurnstileSecret = errors.New("Cloudflare 已拒绝密钥，请在平台后台更新 Secret")

// 只接受正式小组件的键，避免把测试凭据或粘贴到公钥栏的 Secret 暴露给成员。
var turnstileSiteKey = regexp.MustCompile(`^0x[A-Za-z0-9_-]{22}$`)
var turnstileSecret = regexp.MustCompile(`^0x[A-Za-z0-9_-]{30,126}$`)

type turnstileService struct {
	box      cipher.AEAD
	mu       sync.Mutex
	used     map[[32]byte]struct{}
	queue    []tokenReservation
	groups   map[int64]*turnstileQuota
	sessions map[string]*turnstileQuota
}

type tokenReservation struct {
	hash    [32]byte
	chat    int64
	id      string
	expires time.Time
}

type turnstileQuota struct {
	active int
	count  int
	next   time.Time
	// 仅群额度记录该群正在核验的提交，最多 8 条。
	pending map[string]time.Time
}

func newTurnstile(master string) turnstileService {
	key, err := base64.StdEncoding.DecodeString(master)
	if err != nil || len(key) != 32 {
		return turnstileService{}
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return turnstileService{}
	}
	box, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return turnstileService{}
	}
	return turnstileService{
		box: box, used: make(map[[32]byte]struct{}),
		groups: make(map[int64]*turnstileQuota), sessions: make(map[string]*turnstileQuota),
	}
}

func turnstileBinding(cfg model.TurnstileConfig) []byte {
	if cfg.LegacyChatID != 0 {
		return []byte(fmt.Sprintf("turnstile:v1:%d:%s", cfg.LegacyChatID, cfg.SiteKey))
	}
	return []byte("turnstile:platform:v1:" + cfg.SiteKey)
}

// 这里也会在存储锁内调用，只读取传入的配置快照。
func (s *Service) turnstileConfig(cfg model.TurnstileConfig) (model.TurnstileStatus, string) {
	status := model.TurnstileStatus{MasterReady: s.turnstile.box != nil, Revision: cfg.Revision}
	if endpoint, err := url.Parse(s.miniURL("/verify")); err == nil {
		status.Hostname = strings.ToLower(strings.TrimSuffix(endpoint.Hostname(), "."))
	}
	if turnstileSiteKey.MatchString(cfg.SiteKey) {
		status.SiteKey = cfg.SiteKey
	}
	switch {
	case status.Hostname == "":
		status.Problem = "请先配置小程序 HTTPS 域名。"
	case !status.MasterReady:
		status.Problem = "请先配置服务端加密主密钥。"
	case cfg.Rejected:
		status.Problem = errTurnstileSecret.Error()
	case status.SiteKey == "" || cfg.Sealed == "":
		status.Problem = "请填写小组件的 Site Key 和 Secret。"
	default:
		if data, err := base64.StdEncoding.DecodeString(cfg.Sealed); err == nil {
			plain, err := s.turnstile.box.Open(nil, nil, data, turnstileBinding(cfg))
			if err == nil && turnstileSecret.Match(plain) {
				status.SecretSet = true
				return status, string(plain)
			}
		}
		status.Problem = "无法读取已保存的 Secret，请核对加密主密钥或重新填写。"
	}
	return status, ""
}

func (s *Service) PlatformTurnstile() model.TurnstileStatus {
	status, _ := s.turnstileConfig(s.store.TurnstileConfig(0))
	return status
}

func (s *Service) PutPlatformTurnstile(siteKey, secret string, revision uint64) error {
	siteKey, secret = strings.TrimSpace(siteKey), strings.TrimSpace(secret)
	s.revivalMu.Lock()
	defer s.revivalMu.Unlock()
	current := s.PlatformTurnstile()
	if revision != current.Revision {
		return settingsConflict()
	}
	if !current.MasterReady || current.Hostname == "" {
		return bad(current.Problem)
	}
	if !turnstileSiteKey.MatchString(siteKey) {
		return bad("请填写正式小组件的 Site Key。")
	}
	if secret == "" && current.SecretSet && current.SiteKey == siteKey {
		return nil
	}
	if !turnstileSecret.MatchString(secret) {
		return bad("请填写与 Site Key 配对的正式 Secret。")
	}
	binding := turnstileBinding(model.TurnstileConfig{SiteKey: siteKey})
	sealed := s.turnstile.box.Seal(nil, nil, []byte(secret), binding)
	if err := s.store.PutTurnstileConfig(siteKey, base64.StdEncoding.EncodeToString(sealed), revision); err != nil {
		if errors.Is(err, store.ErrTurnstileChanged) {
			return settingsConflict()
		}
		return bad("人机验证配置保存失败，请检查数据文件写入权限。")
	}
	s.PlatformAudit("更新平台人机验证配置")
	return nil
}

func (s *Service) turnstileAvailable(chatID int64) bool {
	status, _ := s.turnstileConfig(s.store.TurnstileConfig(chatID))
	return status.SecretSet
}

// 群管理只需要知道人机验证能否使用，旧群的配置也不能回传。
func (s *Service) publicSettings(st model.Settings) model.Settings {
	st.TurnstileAvailable = s.turnstileAvailable(st.ChatID)
	st.TurnstileSiteKey = ""
	st.TurnstileSealed = ""
	st.TurnstileRejected = false
	return st
}

type TurnstileInput struct {
	InitData string `json:"init_data"`
	Action   string `json:"action"`
	ID       string `json:"id"`
	Token    string `json:"token"`
}

// 各群独立限额，摘要全局去重。按到期顺序回收，跨进程单次消费由 Siteverify 保证。
func (t *turnstileService) reserve(v model.Verification, token string) (func(), error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	now := time.Now()
	if !now.Before(v.ExpiresAt) {
		return nil, bad("验证已超时。")
	}
	for len(t.queue) > 0 && !t.queue[0].expires.After(now) {
		old := t.queue[0]
		t.queue = t.queue[1:]
		delete(t.used, old.hash)
		group, session := t.groups[old.chat], t.sessions[old.id]
		group.count--
		session.count--
		if group.count == 0 && group.active == 0 {
			delete(t.groups, old.chat)
		}
		if session.count == 0 && session.active == 0 {
			delete(t.sessions, old.id)
		}
	}
	hash := sha256.Sum256([]byte(token))
	if _, exists := t.used[hash]; exists {
		return nil, bad("令牌已提交，请重新验证。")
	}
	group, session := t.groups[v.ChatID], t.sessions[v.ID]
	if group == nil {
		group = &turnstileQuota{pending: make(map[string]time.Time)}
	}
	if session == nil {
		session = &turnstileQuota{}
	}
	if session.active > 0 || now.Before(session.next) || session.count >= 20 {
		return nil, bad("本次验证提交过于频繁，请稍后重试。")
	}
	if group.active >= 8 || group.count >= 512 {
		return nil, bad("本群验证繁忙，请稍后重试。")
	}
	t.used[hash] = struct{}{}
	t.queue = append(t.queue, tokenReservation{hash, v.ChatID, v.ID, now.Add(5 * time.Minute)})
	group.count++
	group.active++
	group.pending[v.ID] = now
	session.count++
	session.active++
	session.next = now.Add(3 * time.Second)
	t.groups[v.ChatID], t.sessions[v.ID] = group, session
	return func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		delete(group.pending, v.ID)
		group.active--
		session.active--
	}, nil
}

// 同群在截止前发出的请求可能确认密钥已失效。等待其落盘，后来的提交不能一直推迟超时。
func (t *turnstileService) awaitingResult(v model.Verification) bool {
	if v.Type != "turnstile" {
		return false
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if group := t.groups[v.ChatID]; group != nil {
		for _, submitted := range group.pending {
			if submitted.Before(v.ExpiresAt) {
				return true
			}
		}
	}
	return false
}

func siteverify(ctx context.Context, secret, token, host, binding string) error {
	unavailable := bad("暂时无法确认 Cloudflare 验证结果，请重新验证。")
	form := url.Values{"secret": {secret}, "response": {token}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, siteverifyURL, strings.NewReader(form.Encode()))
	if err != nil {
		return unavailable
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := http.Client{Timeout: 6 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return unavailable
	}
	defer resp.Body.Close()
	var result struct {
		Success  bool     `json:"success"`
		Errors   []string `json:"error-codes"`
		Hostname string   `json:"hostname"`
		Action   string   `json:"action"`
		Data     string   `json:"cdata"`
		Time     string   `json:"challenge_ts"`
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 16385))
	if err != nil || len(data) > 16384 || json.Unmarshal(data, &result) != nil {
		return unavailable
	}
	for _, code := range result.Errors {
		if code == "invalid-input-secret" || code == "missing-input-secret" {
			return errTurnstileSecret
		}
	}
	if resp.StatusCode != http.StatusOK {
		return unavailable
	}
	issued, parseErr := time.Parse(time.RFC3339Nano, result.Time)
	age := time.Since(issued)
	if !result.Success || len(result.Errors) != 0 || !strings.EqualFold(result.Hostname, host) || result.Action != "join" || result.Data != binding || parseErr != nil || age < -30*time.Second || age > 5*time.Minute {
		return bad("验证未通过或已失效，请重新验证。")
	}
	return nil
}

func (s *Service) turnstileSession(user int64, id string) (model.Verification, error) {
	v, err := s.activeVerify(user, id)
	if err != nil {
		return v, err
	}
	chat, ok := s.store.Chat(v.ChatID)
	// 验证方式由入群记录固定。切换群模式只影响下一位成员，换密钥时用新配置重新出题。
	if !ok || chat.Removed || chat.Type != "supergroup" || s.store.Settings(v.ChatID).ChatID != v.ChatID || v.Type != "turnstile" || !v.PrivateOnly || v.PrivateMessageID <= 0 || v.VerifyBot <= 0 || v.VerifyBot != s.botIdentity().ID {
		return v, denied("请通过本次私聊验证按钮进入。")
	}
	return v, nil
}

func (s *Service) Turnstile(ctx context.Context, in TurnstileInput) (any, error) {
	token := s.tokenManager.GetCurrentToken()
	uid, ok := tglogin.MiniAppUser(token, in.InitData, time.Now())
	if !ok {
		return nil, unauth("请从机器人私聊重新打开验证。")
	}
	v, err := s.turnstileSession(uid, in.ID)
	if err != nil {
		return nil, err
	}
	cfg := s.store.TurnstileConfig(v.ChatID)
	status, secret := s.turnstileConfig(cfg)
	if status.Problem != "" {
		return nil, bad("人机验证暂不可用，请稍后重试。")
	}
	binding := fmt.Sprintf("%s_%d", v.ID, v.PrivateMessageID)
	if in.Action == "open" {
		return map[string]any{"site_key": status.SiteKey, "binding": binding, "seconds": max(1, int(time.Until(v.ExpiresAt).Seconds()))}, nil
	}
	if in.Action != "submit" || len(in.Token) == 0 || len(in.Token) > 2048 || strings.TrimSpace(in.Token) != in.Token {
		return nil, bad("请获取新的验证令牌后再提交。")
	}
	release, err := s.turnstile.reserve(v, in.Token)
	if err != nil {
		return nil, err
	}
	defer release()
	err = siteverify(ctx, secret, in.Token, status.Hostname, binding)
	if errors.Is(err, errTurnstileSecret) {
		s.revivalMu.Lock()
		changed, saveErr := s.store.RejectTurnstileSecret(cfg)
		s.revivalMu.Unlock()
		if saveErr != nil {
			s.modlog(v.ChatID, 0, "verify", "save_failed", "Turnstile 暂停状态保存失败，请核对数据文件权限。")
		}
		if changed {
			s.modlog(v.ChatID, 0, "verify", "paused", "人机验证暂不可用，已暂停计时。")
			s.notice(ctx, v.ChatID, "result", "人机验证暂不可用，已暂停计时。恢复后会重新发送验证入口。")
		} else if !s.store.TurnstileConfig(v.ChatID).Rejected {
			return nil, bad("验证配置已更新，请使用群内最新入口。")
		}
		return nil, bad("人机验证已暂停，请等待新的验证入口。")
	}
	if err != nil {
		return nil, err
	}
	// 查询期间可能发生独立处罚、重新发题或密钥轮换，提交前按原记录和配置版本复核。
	if _, valid := s.checkVerifyLock(ctx, v); !valid {
		return nil, denied("暂时无法确认原验证限制，请查看群内提示。")
	}
	s.tokenMu.Lock()
	defer s.tokenMu.Unlock()
	s.revivalMu.Lock()
	defer s.revivalMu.Unlock()
	if token != s.tokenManager.GetCurrentToken() || cfg != s.store.TurnstileConfig(v.ChatID) || !s.verificationStillCurrent(v) {
		return nil, denied("本次验证已失效，请重新打开私聊验证。")
	}
	if err := s.passVerifyLocked(ctx, v); err != nil {
		return nil, err
	}
	return map[string]string{"result": "验证已通过，请返回原群。"}, nil
}
