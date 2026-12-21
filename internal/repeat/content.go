package repeat

import (
	"crypto/sha256"
	"encoding/binary"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"qunguan/internal/model"
	"qunguan/internal/tg"
)

type fingerprint struct {
	digest  [32]byte
	anchors [32]byte
	length  int
	pairs   []byte
}

// 价格、小数、联系方式和链接单独校验，避免把不同的报价或商家判成同一个。
var protected = regexp.MustCompile(`(?:https?://|t\.me/)[a-z0-9_./?=%&+:#~-]+|@[a-z0-9_]+|[\p{Sc}]|[0-9]+(?:\.[0-9]+)?`)

func mediaID(m *tg.Message) string {
	switch {
	case len(m.Photo) > 0:
		return m.Photo[len(m.Photo)-1].UniqueID
	case m.Video != nil:
		return m.Video.UniqueID
	case m.Document != nil:
		return m.Document.UniqueID
	}
	return ""
}

func identify(m *tg.Message, cfg model.AntiRepeat) (fingerprint, bool) {
	text, entities := m.Text, m.Entities
	if strings.TrimSpace(text) == "" {
		text, entities = m.Caption, m.CaptionEntities
	}
	clean := strings.Map(func(r rune) rune {
		if unicode.Is(unicode.Cf, r) || r == 0xfe0e || r == 0xfe0f {
			return -1
		}
		return unicode.ToLower(r)
	}, norm.NFKC.String(text))
	var letters []rune
	for _, r := range clean {
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			letters = append(letters, r)
		}
	}
	if len(letters) == 0 && cfg.Media {
		if id := mediaID(m); id != "" {
			return fingerprint{digest: sha256.Sum256([]byte("media:" + id))}, true
		}
	}
	if len(letters) < cfg.MinLength {
		return fingerprint{}, false
	}
	var links []string
	for _, e := range entities {
		if e.Type == "text_link" {
			links = append(links, e.URL)
		}
	}
	if cfg.Mode == "exact" {
		return fingerprint{digest: sha256.Sum256([]byte("exact:" + text + "\x00" + strings.Join(links, "\x00")))}, true
	}
	anchors := protected.FindAllString(clean, -1)
	anchors = append(anchors, links...)
	key := strings.Join(anchors, "\x00")
	f := fingerprint{digest: sha256.Sum256([]byte("smart:" + string(letters) + "\x00" + key))}
	if cfg.Mode == "similar" && len(letters) >= 20 {
		f.anchors = sha256.Sum256([]byte(key))
		f.length = len(letters)
		f.pairs = pairSample(letters)
	}
	return f, true
}

// 对相邻两字的散列取最小的 96 个不同值，限制长消息索引大小。原文不落盘。
const sampleSize = 96

func pairSample(text []rune) []byte {
	pairs := make([]uint32, 0, len(text)-1)
	for i := 1; i < len(text); i++ {
		sum := sha256.Sum256([]byte(string(text[i-1 : i+1])))
		pairs = append(pairs, binary.BigEndian.Uint32(sum[:4]))
	}
	slices.Sort(pairs)
	pairs = slices.Compact(pairs)
	data := make([]byte, 0, 4*min(sampleSize, len(pairs)))
	for _, pair := range pairs[:min(sampleSize, len(pairs))] {
		data = binary.BigEndian.AppendUint32(data, pair)
	}
	return data
}

// 在两份样本合并后的最小值范围内计算 Dice 系数。特征太少时只接受完整指纹命中。
func similar(a, b []byte, threshold int) bool {
	var common, total int
	for total < sampleSize && (len(a) >= 4 || len(b) >= 4) {
		switch {
		case len(b) < 4 || len(a) >= 4 && binary.BigEndian.Uint32(a) < binary.BigEndian.Uint32(b):
			a = a[4:]
		case len(a) < 4 || binary.BigEndian.Uint32(a) > binary.BigEndian.Uint32(b):
			b = b[4:]
		default:
			a, b = a[4:], b[4:]
			common++
		}
		total++
	}
	return common >= 8 && 200*common >= threshold*(total+common)
}
