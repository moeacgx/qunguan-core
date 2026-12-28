package model

import "time"

// 每个账号每天只保留是否进过群和最后一次进退群状态。
type DailyMembership struct {
	Joined  bool  `json:"joined,omitempty"`
	Present bool  `json:"present,omitempty"`
	At      int64 `json:"at"`
}

type StatisticsCounts struct {
	Passed    int  `json:"passed"`
	Failed    int  `json:"failed"`
	Timeout   int  `json:"timeout"`
	Voluntary int  `json:"voluntary"`
	Removed   int  `json:"removed"`
	Unknown   int  `json:"unknown"`
	Partial   bool `json:"partial,omitempty"`
}

// 旧记录的 Counts 为空，区别于已采集且各项均为零。
type DailyStatistics struct {
	MemberCount    *int                      `json:"member_count,omitempty"`
	MemberSampleAt time.Time                 `json:"member_sample_at,omitempty"`
	Messages       map[int64]int             `json:"messages"`
	Invites        map[int64]int             `json:"invites"`
	Joined         int                       `json:"joined"`
	Left           int                       `json:"left"`
	Counts         *StatisticsCounts         `json:"counts,omitempty"`
	Members        map[int64]DailyMembership `json:"members,omitempty"`
}

type ChatStatistics struct {
	LastPause int64                       `json:"last_pause,omitempty"`
	StartedAt time.Time                   `json:"started_at"`
	Days      map[string]*DailyStatistics `json:"days"`
	Seen      map[string]int64            `json:"seen"`
}

type StatisticsRank struct {
	UserID int64  `json:"user_id"`
	Name   string `json:"name"`
	Count  int    `json:"count"`
}

// 对外只返回汇总人数，留存率按各自周期的去重人数计算。
type StatisticsDetails struct {
	StatisticsCounts
	RetentionInterrupted bool `json:"retention_interrupted,omitempty"`
	UniqueJoined         int  `json:"unique_joined"`
	Retained             int  `json:"retained"`
}

type StatisticsDay struct {
	MemberCount    *int               `json:"member_count"`
	MemberSampleAt *time.Time         `json:"member_sample_at"`
	MemberChange   *int               `json:"member_change"`
	MemberPercent  *float64           `json:"member_percent"`
	Date           string             `json:"date"`
	Messages       int                `json:"messages"`
	Invites        int                `json:"invites"`
	Joined         int                `json:"joined"`
	Left           int                `json:"left"`
	Recorded       bool               `json:"recorded"`
	NetGrowth      int                `json:"net_growth"`
	Details        *StatisticsDetails `json:"details"`
}

type StatisticsReport struct {
	CurrentCount *int               `json:"current_count"`
	CurrentAt    *time.Time         `json:"current_at"`
	Enabled      bool               `json:"enabled"`
	Period       string             `json:"period"`
	Timezone     string             `json:"timezone"`
	StartedAt    time.Time          `json:"started_at"`
	Messages     int                `json:"messages"`
	Invites      int                `json:"invites"`
	Joined       int                `json:"joined"`
	Left         int                `json:"left"`
	NetGrowth    int                `json:"net_growth"`
	Details      *StatisticsDetails `json:"details"`
	Days         []StatisticsDay    `json:"days"`
	MessageRanks []StatisticsRank   `json:"message_ranks"`
	InviteRanks  []StatisticsRank   `json:"invite_ranks"`
}
