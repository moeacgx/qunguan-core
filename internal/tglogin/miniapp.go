package tglogin

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"
)

// 小程序签名与网页登录签名的派生方式不同。只使用签名覆盖的身份和时间。
func MiniAppUser(token, raw string, now time.Time) (int64, bool) {
	if token == "" || raw == "" || len(raw) > 16384 {
		return 0, false
	}
	fields, err := url.ParseQuery(raw)
	if err != nil {
		return 0, false
	}
	var pairs []string
	for name, values := range fields {
		if len(values) != 1 || strings.ContainsAny(name, "\r\n=") || strings.ContainsAny(values[0], "\r\n") {
			return 0, false
		}
		if name != "hash" {
			pairs = append(pairs, name+"="+values[0])
		}
	}
	sort.Strings(pairs)
	expected, err := hex.DecodeString(fields.Get("hash"))
	if err != nil || len(expected) != sha256.Size {
		return 0, false
	}
	key := hmac.New(sha256.New, []byte("WebAppData"))
	key.Write([]byte(token))
	sig := hmac.New(sha256.New, key.Sum(nil))
	sig.Write([]byte(strings.Join(pairs, "\n")))
	if !hmac.Equal(sig.Sum(nil), expected) {
		return 0, false
	}
	stamp, err := strconv.ParseInt(fields.Get("auth_date"), 10, 64)
	if err != nil || stamp < now.Unix()-600 || stamp > now.Unix()+30 {
		return 0, false
	}
	var actor struct {
		ID  int64 `json:"id"`
		Bot bool  `json:"is_bot"`
	}
	if json.Unmarshal([]byte(fields.Get("user")), &actor) != nil || actor.Bot || actor.ID <= 0 {
		return 0, false
	}
	return actor.ID, true
}
