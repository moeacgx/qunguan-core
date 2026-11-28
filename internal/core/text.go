package core

import (
	"html"
	"strconv"
	"strings"
	"unicode"

	"qunguan/internal/model"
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

func botPermText(f model.AdminFlags) string {
	var p []string
	if f.CanRestrictMembers {
		p = append(p, "可限制成员")
	}
	if f.CanDeleteMessages {
		p = append(p, "可删除消息")
	}
	if f.CanInviteUsers {
		p = append(p, "可邀请")
	}
	if f.CanPinMessages {
		p = append(p, "可置顶")
	}
	if f.CanChangeInfo {
		p = append(p, "可改资料")
	}
	if f.CanManageChat {
		p = append(p, "可管理聊天")
	}
	if len(p) == 0 {
		return "无管理权限"
	}
	return strings.Join(p, "、")
}
