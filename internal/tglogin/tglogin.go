// Package tglogin checks Telegram Login Widget payloads.
// https://core.telegram.org/widgets/login#checking-authorization
package tglogin

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
)

const MaxAge = 24 * time.Hour

func dataCheckString(fields map[string]string) string {
	keys := make([]string, 0, len(fields))
	for k := range fields {
		if k == "hash" || fields[k] == "" && k != "username" {
			if k == "hash" {
				continue
			}
		}
		if k == "hash" {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+fields[k])
	}
	return strings.Join(parts, "\n")
}

func sign(token, check string) string {
	secret := sha256.Sum256([]byte(token))
	mac := hmac.New(sha256.New, secret[:])
	mac.Write([]byte(check))
	return hex.EncodeToString(mac.Sum(nil))
}

// Sign fills hash for fields. Empty values are omitted except those present.
func Sign(token string, fields map[string]string) map[string]string {
	out := map[string]string{}
	for k, v := range fields {
		if k == "hash" {
			continue
		}
		out[k] = v
	}
	out["hash"] = sign(token, dataCheckString(out))
	return out
}

func Check(token string, fields map[string]string, now time.Time) error {
	if token == "" {
		return errors.New("未配置 bot token，拒绝登录")
	}
	hash := strings.TrimSpace(fields["hash"])
	if hash == "" {
		return errors.New("缺少登录签名")
	}
	id := strings.TrimSpace(fields["id"])
	if id == "" {
		return errors.New("缺少用户")
	}
	if _, err := strconv.ParseInt(id, 10, 64); err != nil {
		return errors.New("用户 ID 无效")
	}
	authDate, err := strconv.ParseInt(strings.TrimSpace(fields["auth_date"]), 10, 64)
	if err != nil || authDate <= 0 {
		return errors.New("登录时间无效")
	}
	age := now.Sub(time.Unix(authDate, 0))
	if age > MaxAge || age < -2*time.Minute {
		return errors.New("登录已过期")
	}
	expect := sign(token, dataCheckString(fields))
	got, err := hex.DecodeString(hash)
	want, err2 := hex.DecodeString(expect)
	if err != nil || err2 != nil || !hmac.Equal(got, want) {
		return errors.New("登录签名不正确")
	}
	return nil
}

func UserID(fields map[string]string) (int64, error) {
	id, err := strconv.ParseInt(strings.TrimSpace(fields["id"]), 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("用户 ID 无效")
	}
	return id, nil
}
