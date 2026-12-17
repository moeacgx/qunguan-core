package model

import "time"

// 统计仅保存计数，不保存成员的发言正文。
type DailyStatistics struct {
	MemberCount    *int          `json:"member_count,omitempty"`
	MemberSampleAt time.Time     `json:"member_sample_at,omitempty"`
	Messages       map[int64]int `json:"messages"`
	Invites        map[int64]int `json:"invites"`
	Joined         int           `json:"joined"`
	Left           int           `json:"left"`
}

type ChatStatistics struct {
	StartedAt time.Time                   `json:"started_at"`
	Days      map[string]*DailyStatistics `json:"days"`
	Seen      map[string]int64            `json:"seen"`
}

type StatisticsRank struct {
	UserID int64  `json:"user_id"`
	Name   string `json:"name"`
	Count  int    `json:"count"`
}

type StatisticsDay struct {
	Date     string `json:"date"`
	Messages int    `json:"messages"`
	Invites  int    `json:"invites"`
	Joined   int    `json:"joined"`
	Left     int    `json:"left"`
	Recorded bool   `json:"recorded"`
}

type StatisticsReport struct {
	Enabled      bool             `json:"enabled"`
	Period       string           `json:"period"`
	Timezone     string           `json:"timezone"`
	StartedAt    time.Time        `json:"started_at"`
	Messages     int              `json:"messages"`
	Invites      int              `json:"invites"`
	Joined       int              `json:"joined"`
	Left         int              `json:"left"`
	Days         []StatisticsDay  `json:"days"`
	MessageRanks []StatisticsRank `json:"message_ranks"`
	InviteRanks  []StatisticsRank `json:"invite_ranks"`
}
