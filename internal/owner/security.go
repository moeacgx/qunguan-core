package owner

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/go-webauthn/webauthn/webauthn"
	"github.com/skip2/go-qrcode"
	"golang.org/x/crypto/scrypt"
)

type Passkey struct {
	Label      string              `json:"label"`
	Created    time.Time           `json:"created"`
	Credential webauthn.Credential `json:"credential"`
}

type Security struct {
	Handle      []byte    `json:"handle,omitempty"`
	Keys        []Passkey `json:"keys,omitempty"`
	Sealed      []byte    `json:"sealed,omitempty"`
	Salt        []byte    `json:"salt,omitempty"`
	LastCounter int64     `json:"last_counter,omitempty"`
	Recovery    [][]byte  `json:"recovery,omitempty"`
	Revision    uint64    `json:"revision"`
}

func (s Security) WebAuthnID() []byte          { return s.Handle }
func (s Security) WebAuthnName() string        { return "platform-owner" }
func (s Security) WebAuthnDisplayName() string { return "NEX 平台所有者" }
func (s Security) WebAuthnCredentials() []webauthn.Credential {
	result := make([]webauthn.Credential, len(s.Keys))
	for i, k := range s.Keys {
		result[i] = k.Credential
	}
	return result
}

func RandomBytes(n int) []byte {
	b := make([]byte, n)
	rand.Read(b)
	return b
}

// TOTP 密钥使用独立随机盐和所有者登录密码派生的密钥封装。
func (s Security) secretBox(pass string) (cipher.AEAD, error) {
	key, err := scrypt.Key([]byte(pass), s.Salt, 32768, 8, 1, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCMWithRandomNonce(block)
}
func (s *Security) Enroll(pass string, secret []byte, counter int64) error {
	s.Salt = RandomBytes(16)
	box, err := s.secretBox(pass)
	if err != nil {
		return err
	}
	s.Sealed = box.Seal(nil, nil, secret, []byte("nex-totp-v1"))
	s.LastCounter = counter
	return nil
}
func SetupCode(secret []byte, site string) (string, string, error) {
	key := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(secret)
	query := url.Values{"secret": {key}, "issuer": {"NEX"}, "digits": {"6"}, "period": {"30"}}
	uri := "otpauth://totp/NEX:" + url.PathEscape("owner@"+site) + "?" + query.Encode()
	image, err := qrcode.Encode(uri, qrcode.Medium, 256)
	if err != nil {
		return "", "", err
	}
	return key, "data:image/png;base64," + base64.StdEncoding.EncodeToString(image), nil
}

// RFC 6238。允许一个周期的时钟偏差，已经使用的时间步不能再次通过。
func Counter(secret []byte, code string, last int64, now time.Time) (int64, bool) {
	if len(code) != 6 || len(secret) != 20 {
		return 0, false
	}
	step := now.Unix() / 30
	for i := step - 1; i <= step+1; i++ {
		if i <= last {
			continue
		}
		var data [8]byte
		binary.BigEndian.PutUint64(data[:], uint64(i))
		mac := hmac.New(sha1.New, secret)
		mac.Write(data[:])
		sum := mac.Sum(nil)
		pos := sum[len(sum)-1] & 15
		n := (binary.BigEndian.Uint32(sum[pos:]) & 0x7fffffff) % 1000000
		if subtle.ConstantTimeCompare([]byte(fmt.Sprintf("%06d", n)), []byte(code)) == 1 {
			return i, true
		}
	}
	return 0, false
}
func (s *Security) ResetCodes() []string {
	codes := make([]string, 8)
	s.Recovery = nil
	for i := range codes {
		raw := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(RandomBytes(10))
		codes[i] = raw[:4] + "-" + raw[4:8] + "-" + raw[8:12] + "-" + raw[12:]
		hash := sha256.Sum256([]byte(raw))
		s.Recovery = append(s.Recovery, hash[:])
	}
	return codes
}
func (s *Security) CheckFactor(pass, code string, now time.Time) (string, error) {
	if len(s.Sealed) == 0 {
		return "password", nil
	}
	code = strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(code), "-", ""))
	if len(code) == 16 {
		hash := sha256.Sum256([]byte(code))
		for i, saved := range s.Recovery {
			if hmac.Equal(hash[:], saved) {
				s.Recovery = append(s.Recovery[:i:i], s.Recovery[i+1:]...)
				return "recovery", nil
			}
		}
	}
	if len(code) == 6 {
		box, err := s.secretBox(pass)
		if err != nil {
			return "", err
		}
		if len(s.Sealed) >= box.Overhead() {
			key, err := box.Open(nil, nil, s.Sealed, []byte("nex-totp-v1"))
			if err == nil {
				if step, valid := Counter(key, code, s.LastCounter, now); valid {
					s.LastCounter = step
					return "totp", nil
				}
			}
		}
	}
	return "", errors.New("动态码或恢复码无效，请使用新码")
}
