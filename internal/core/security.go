package core

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/protocol"
	"github.com/go-webauthn/webauthn/webauthn"
	"qunguan/internal/model"
	"qunguan/internal/owner"
	"qunguan/internal/store"
)

type platformChallenge struct {
	action, session, origin, label string
	expires                        time.Time
	revision                       uint64
	secret                         []byte
	data                           *webauthn.SessionData
}
type factorAttempt struct {
	failures int
	expires  time.Time
}

type SecurityChange struct {
	Action string `json:"action"`
	Pass   string `json:"pass"`
	Code   string `json:"code"`
	ID     string `json:"id"`
	Label  string `json:"label"`
}

func (s *Service) PlatformSecurity(session string) map[string]any {
	sec := s.store.Security()
	keys := []map[string]any{}
	for _, key := range sec.Keys {
		keys = append(keys, map[string]any{"id": base64.RawURLEncoding.EncodeToString(key.Credential.ID), "label": key.Label, "created": key.Created})
	}
	var devices []map[string]any
	s.store.View(func(st *store.State) {
		for token, v := range st.Sessions {
			if v != nil && v.IsOwner && time.Now().Before(v.ExpiresAt) {
				devices = append(devices, map[string]any{"current": token == session, "created": v.CreatedAt, "expires": v.ExpiresAt, "method": v.Method})
			}
		}
	})
	return map[string]any{"totp": len(sec.Sealed) > 0, "keys": keys, "remaining": len(sec.Recovery), "devices": devices}
}
func (s *Service) PlatformMethods() (bool, bool) {
	sec := s.store.Security()
	return len(sec.Sealed) > 0, len(sec.Keys) > 0
}

func (s *Service) authorizePlatform(sec *owner.Security, pass, code, ip string) (string, error) {
	if len(pass) > 72 || pass == "" {
		return "", unauth("请输入正确的所有者密码")
	}
	if err := s.ownerAuth.VerifyPassword(pass, ip); err != nil {
		if err == owner.ErrRateLimited {
			return "", unauth("尝试次数过多，请稍后重试")
		}
		return "", unauth("所有者密码验证失败")
	}
	now := time.Now()
	if s.factorAttempts == nil {
		s.factorAttempts = map[string]factorAttempt{}
	}
	for k, v := range s.factorAttempts {
		if !now.Before(v.expires) {
			delete(s.factorAttempts, k)
		}
	}
	a := s.factorAttempts[ip]
	if a.failures >= 5 {
		return "", unauth("动态码尝试过多，请 15 分钟后重试")
	}
	method, err := sec.CheckFactor(pass, code, now)
	if err != nil {
		if a.failures == 0 {
			a.expires = now.Add(15 * time.Minute)
		}
		a.failures++
		s.factorAttempts[ip] = a
		return "", unauth("请输入新的动态码或有效恢复码")
	}
	delete(s.factorAttempts, ip)
	return method, nil
}
func (s *Service) LoginPlatform(pass, code, ip string) (model.WebSession, error) {
	s.securityMu.Lock()
	defer s.securityMu.Unlock()
	sec := s.store.Security()
	method, err := s.authorizePlatform(&sec, pass, code, ip)
	if err != nil {
		return model.WebSession{}, err
	}
	return s.issuePlatform(sec, method)
}
func (s *Service) issuePlatform(sec owner.Security, method string) (model.WebSession, error) {
	token, err := randomHex(32)
	if err != nil {
		return model.WebSession{}, bad("无法创建会话")
	}
	now := time.Now().UTC()
	sess := model.WebSession{Token: token, UserID: s.owner, IsOwner: true, FirstName: "平台所有者", Username: "owner", Method: method, CreatedAt: now, ExpiresAt: now.Add(24 * time.Hour)}
	if err = s.store.CommitSecurity(sec, &sess, "", false); err != nil {
		return model.WebSession{}, bad(err.Error())
	}
	s.PlatformAudit("登录平台后台")
	return sess, nil
}
func (s *Service) reserveChallenge(c platformChallenge) (string, error) {
	now := time.Now()
	if s.challenges == nil {
		s.challenges = map[string]platformChallenge{}
	}
	for id, current := range s.challenges {
		if !now.Before(current.expires) || c.session != "" && c.session == current.session {
			delete(s.challenges, id)
		}
	}
	if len(s.challenges) >= 512 {
		return "", bad("登录请求较多，请稍后重试")
	}
	c.expires = now.Add(3 * time.Minute)
	id := rand.Text()
	s.challenges[id] = c
	return id, nil
}
func (s *Service) takeChallenge(id, action, session, origin string, revision uint64) (platformChallenge, error) {
	c, ok := s.challenges[id]
	if !ok || c.action != action || c.session != session || c.origin != origin || c.revision != revision || !time.Now().Before(c.expires) {
		return c, bad("验证请求已失效，请重新开始")
	}
	delete(s.challenges, id)
	return c, nil
}
func (s *Service) passkeyClient(origin string) (*webauthn.WebAuthn, error) {
	u, err := url.Parse(origin)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" {
		return nil, bad("请使用已配置的后台地址")
	}
	public, _ := url.Parse(s.PublicBase())
	local := u.Scheme == "http" && u.Hostname() == "localhost" && public != nil &&
		public.Scheme == "http" && (public.Hostname() == "127.0.0.1" || public.Hostname() == "localhost") && u.Port() == public.Port()
	if !local && (public == nil || public.Scheme != "https" || origin != "https://"+public.Host) {
		return nil, bad("请在配置的 HTTPS 域名或本机 localhost 使用通行密钥")
	}
	return webauthn.New(&webauthn.Config{RPID: u.Hostname(), RPDisplayName: "NEX 平台后台", RPOrigins: []string{origin}, AuthenticatorSelection: protocol.AuthenticatorSelection{UserVerification: protocol.VerificationRequired}})
}
func (s *Service) StartPasskeyLogin(origin string) (any, error) {
	s.securityMu.Lock()
	defer s.securityMu.Unlock()
	client, err := s.passkeyClient(origin)
	if err != nil {
		return nil, err
	}
	sec := s.store.Security()
	if len(sec.Keys) == 0 {
		return nil, bad("请先以密码登录并添加通行密钥")
	}
	opts, data, err := client.BeginDiscoverableLogin(webauthn.WithUserVerification(protocol.VerificationRequired))
	if err != nil {
		return nil, bad("设备登录初始化失败")
	}
	id, err := s.reserveChallenge(platformChallenge{action: "login", origin: origin, revision: sec.Revision, data: data})
	return map[string]any{"id": id, "options": opts}, err
}
func (s *Service) FinishPasskeyLogin(id, origin string, r *http.Request) (model.WebSession, error) {
	s.securityMu.Lock()
	defer s.securityMu.Unlock()
	sec := s.store.Security()
	empty := model.WebSession{}
	c, err := s.takeChallenge(id, "login", "", origin, sec.Revision)
	if err != nil {
		return empty, err
	}
	client, err := s.passkeyClient(origin)
	if err != nil {
		return empty, err
	}
	resolve := func(raw, handle []byte) (webauthn.User, error) {
		if len(handle) == 0 || !bytes.Equal(handle, sec.Handle) {
			return nil, denied("无法识别此设备")
		}
		return sec, nil
	}
	key, err := client.FinishDiscoverableLogin(resolve, *c.data, r)
	if err != nil || key == nil || key.Authenticator.CloneWarning {
		return empty, unauth("通行密钥校验失败，请改用其他方式")
	}
	for i, saved := range sec.Keys {
		if bytes.Equal(saved.Credential.ID, key.ID) {
			sec.Keys[i].Credential = *key
			return s.issuePlatform(sec, "passkey")
		}
	}
	return empty, unauth("通行密钥已移除")
}
func (s *Service) ChangeSecurity(sess model.WebSession, op SecurityChange, origin, ip string) (any, error) {
	s.securityMu.Lock()
	defer s.securityMu.Unlock()
	sec := s.store.Security()
	if op.Action == "totp-confirm" {
		c, err := s.takeChallenge(op.ID, "totp", sess.Token, origin, sec.Revision)
		if err != nil {
			return nil, err
		}
		step, ok := owner.Counter(c.secret, op.Code, 0, time.Now())
		if !ok {
			return nil, bad("验证码无效，请重新绑定")
		}
		if err = s.ownerAuth.VerifyPassword(op.Pass, ip); err != nil {
			return nil, unauth("请重新验证所有者密码")
		}
		if err = sec.Enroll(op.Pass, c.secret, step); err != nil {
			return nil, bad("验证器密钥保存失败")
		}
		codes := sec.ResetCodes()
		if err = s.saveProtection(sec, sess.Token, "开启身份验证器"); err != nil {
			return nil, err
		}
		return map[string]any{"codes": codes}, nil
	}
	if _, err := s.authorizePlatform(&sec, op.Pass, op.Code, ip); err != nil {
		return nil, err
	}
	response := map[string]any{"ok": true}
	var event string
	switch op.Action {
	case "totp-begin":
		if len(sec.Sealed) > 0 {
			return nil, bad("已绑定身份验证器")
		}
		secret := owner.RandomBytes(20)
		site, _ := url.Parse(origin)
		if site == nil {
			return nil, bad("无法确认当前地址")
		}
		key, png, err := owner.SetupCode(secret, site.Hostname())
		if err != nil {
			return nil, bad("无法生成绑定二维码")
		}
		id, err := s.reserveChallenge(platformChallenge{action: "totp", session: sess.Token, origin: origin, revision: sec.Revision, secret: secret})
		return map[string]any{"id": id, "image": png, "secret": key}, err
	case "totp-off":
		sec.Sealed = nil
		sec.Salt = nil
		sec.Recovery = nil
		sec.LastCounter = 0
		event = "关闭身份验证器并作废恢复码"
	case "codes":
		if len(sec.Sealed) == 0 {
			return nil, bad("请先绑定身份验证器")
		}
		response["codes"] = sec.ResetCodes()
		event = "重新生成恢复码"
	case "key-remove":
		for i, key := range sec.Keys {
			if base64.RawURLEncoding.EncodeToString(key.Credential.ID) == op.ID {
				sec.Keys = append(sec.Keys[:i:i], sec.Keys[i+1:]...)
				event = "移除通行密钥"
				break
			}
		}
		if event == "" {
			return nil, bad("找不到该通行密钥")
		}
	case "key-begin":
		label := strings.TrimSpace(op.Label)
		if label == "" || len([]rune(label)) > 40 || len(sec.Keys) >= 12 {
			return nil, bad("请输入设备名称，最多保留 12 把通行密钥")
		}
		client, err := s.passkeyClient(origin)
		if err != nil {
			return nil, err
		}
		if len(sec.Handle) == 0 {
			sec.Handle = owner.RandomBytes(32)
		}
		var excluded []protocol.CredentialDescriptor
		for _, key := range sec.Keys {
			excluded = append(excluded, key.Credential.Descriptor())
		}
		options, data, err := client.BeginRegistration(sec, webauthn.WithResidentKeyRequirement(protocol.ResidentKeyRequirementRequired), webauthn.WithExclusions(excluded))
		if err != nil {
			return nil, bad("设备注册初始化失败")
		}
		if err = s.store.CommitSecurity(sec, nil, sess.Token, false); err != nil {
			return nil, bad(err.Error())
		}
		id, err := s.reserveChallenge(platformChallenge{action: "register", origin: origin, session: sess.Token, revision: sec.Revision, data: data, label: label})
		return map[string]any{"id": id, "options": options}, err
	case "logout-others":
		event = "注销其他后台设备"
	default:
		return nil, bad("无效的安全操作")
	}
	return response, s.saveProtection(sec, sess.Token, event)
}
func (s *Service) FinishPasskeyRegistration(sess model.WebSession, id, origin string, r *http.Request) error {
	s.securityMu.Lock()
	defer s.securityMu.Unlock()
	sec := s.store.Security()
	c, err := s.takeChallenge(id, "register", sess.Token, origin, sec.Revision)
	if err != nil {
		return err
	}
	client, err := s.passkeyClient(origin)
	if err != nil {
		return err
	}
	cred, err := client.FinishRegistration(sec, *c.data, r)
	if err != nil || cred == nil {
		return bad("设备验证失败，请重试")
	}
	for _, k := range sec.Keys {
		if bytes.Equal(k.Credential.ID, cred.ID) {
			return bad("此通行密钥已存在")
		}
	}
	sec.Keys = append(sec.Keys, owner.Passkey{Label: c.label, Created: time.Now().UTC(), Credential: *cred})
	return s.saveProtection(sec, sess.Token, "添加通行密钥")
}
func (s *Service) saveProtection(sec owner.Security, session, event string) error {
	if err := s.store.CommitSecurity(sec, nil, session, true); err != nil {
		return bad(err.Error())
	}
	s.PlatformAudit(event)
	return nil
}
