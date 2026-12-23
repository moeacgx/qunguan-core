package model

import "time"

const SpamFilterInlineBot = "inline_bot"

// 各项只在所属群内生效，默认开启外部 Bot 引流拦截，其余项默认关闭。
type AntiSpam struct {
	Filters      map[string]bool `json:"filters"`
	Allow        []int64         `json:"allow"`
	MessageLimit int             `json:"message_limit"`
	NameLimit    int             `json:"name_limit"`
	Action       string          `json:"action"`
	Warnings     int             `json:"warnings"`
	Escalation   string          `json:"escalation"`
	Minutes      int             `json:"minutes"`
	DeleteSec    int             `json:"delete_sec"`
}

func DefaultAntiSpam() AntiSpam {
	return AntiSpam{Filters: map[string]bool{SpamFilterInlineBot: true}, Allow: []int64{}, MessageLimit: 1000, NameLimit: 40, Action: "warn", Warnings: 3, Escalation: "mute", Minutes: 60, DeleteSec: 600}
}

// 同一群的同一条消息只处理一次，避免编辑和重放重复累计警告。
type SpamHistory struct {
	Seen     map[int]time.Time `json:"seen"`
	Warnings map[int64]int     `json:"warnings"`
	Pruned   time.Time         `json:"pruned"`
}
