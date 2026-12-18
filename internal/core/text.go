package core

import (
	"html"
	"strconv"
	"strings"
	"unicode"

	"qunguan/internal/tg"
)

func itoa(v int64) string { return strconv.FormatInt(v, 10) }

func esc(s string) string { return html.EscapeString(s) }

func trim(s string) string { return strings.TrimSpace(s) }

func mention(u tg.User) string {
	return `<a href="tg://user?id=` + itoa(u.ID) + `">` + esc(u.Model().Display()) + `</a>`
}

func sameAnswer(got, want string) bool {
	return fold(got) == fold(want)
}

func fold(s string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, strings.TrimSpace(s))
}

func onOff(v bool) string {
	if v {
		return "开"
	}
	return "关"
}
