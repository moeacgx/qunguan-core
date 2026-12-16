package core

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"time"

	"qunguan/internal/model"
	"qunguan/internal/tglogin"
)

func (s *Service) LoginTelegram(fields map[string]string) (model.WebSession, error) {
	if err := tglogin.Check(s.botToken(), fields, time.Now()); err != nil {
		return model.WebSession{}, unauth(err.Error())
	}
	id, err := tglogin.UserID(fields)
	if err != nil {
		return model.WebSession{}, unauth(err.Error())
	}
	user := model.User{ID: id, FirstName: fields["first_name"], Username: fields["username"]}
	s.store.PutUser(user)
	token, err := randomHex(32)
	if err != nil {
		return model.WebSession{}, err
	}
	sess := model.WebSession{
		Token: token, UserID: id, FirstName: user.FirstName, Username: user.Username,
		ExpiresAt: time.Now().Add(7 * 24 * time.Hour).UTC(),
	}
	if err := s.store.PutSession(sess); err != nil {
		return model.WebSession{}, err
	}
	return sess, nil
}

// botToken is held by the Telegram client. Login checks need the same token.
// The service stores it explicitly so a fake API in tests can still verify hashes.
func (s *Service) botToken() string { return s.token }

func (s *Service) SessionUser(token string) (model.User, error) {
	if token == "" {
		return model.User{}, unauth("未登录")
	}
	sess, ok := s.store.Session(token)
	if !ok || time.Now().After(sess.ExpiresAt) {
		return model.User{}, unauth("登录已失效")
	}
	u, ok := s.store.User(sess.UserID)
	if !ok {
		u = model.User{ID: sess.UserID, FirstName: sess.FirstName, Username: sess.Username}
	}
	return u, nil
}

func (s *Service) Logout(token string) {
	_ = s.store.DeleteSession(token)
}

func (s *Service) GetSession(token string) (model.WebSession, bool) {
	return s.store.Session(token)
}


func (s *Service) LocalFixtures() []map[string]any {
	if !s.localFixture {
		return nil
	}
	var out []map[string]any
	for _, f := range s.fixtures {
		out = append(out, map[string]any{"id": f.ID, "label": f.Label})
	}
	return out
}

// LoginFixture asks the local simulator to sign a configured fixture, then runs the normal signature check.
// It is not registered unless local fixture mode is on, and it refuses ids that were not configured.
func (s *Service) LoginFixture(ctx context.Context, id int64) (model.WebSession, error) {
	if !s.localFixture {
		return model.WebSession{}, missing("本地夹具登录未开启")
	}
	var label, username string
	found := false
	for _, f := range s.fixtures {
		if f.ID == id {
			label = f.Label
			username = fmt.Sprintf("fixture_%d", f.ID)
			found = true
			break
		}
	}
	if !found {
		return model.WebSession{}, bad("只能登录已配置的本地夹具")
	}
	body, _ := json.Marshal(map[string]any{
		"secret": s.simSignSecret, "id": id, "first_name": label, "username": username,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.simSignURL, bytes.NewReader(body))
	if err != nil {
		return model.WebSession{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.http.Do(req)
	if err != nil {
		return model.WebSession{}, unauth("本地签名服务不可用")
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return model.WebSession{}, unauth("本地签名被拒绝")
	}
	var fields map[string]string
	if err := json.Unmarshal(raw, &fields); err != nil {
		return model.WebSession{}, unauth("本地签名无法解析")
	}
	if fields["id"] != strconv.FormatInt(id, 10) {
		return model.WebSession{}, unauth("签名用户与夹具不一致")
	}
	return s.LoginTelegram(fields)
}

func randomHex(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
