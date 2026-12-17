package model

import "time"

type LotteryOptions struct {
	PinPost     bool   `json:"pin_post"`
	PinResult   bool   `json:"pin_result"`
	Clean       bool   `json:"clean"`
	ShowChannel bool   `json:"show_channel"`
	Push        bool   `json:"push"`
	ChannelID   int64  `json:"channel_id,omitempty"`
	ChannelName string `json:"channel_name,omitempty"`
}

const (
	DrawPublishing = "publishing"
	DrawOpen       = "open"
	DrawFinished   = "finished"
	DrawCanceled   = "canceled"
)

type Lottery struct {
	PostPinned       bool           `json:"post_pinned,omitempty"`
	PinUpdated       bool           `json:"pin_updated,omitempty"`
	ID               string         `json:"id"`
	Creator          int64          `json:"creator"`
	Limit            int            `json:"limit,omitempty"`
	Deadline         time.Time      `json:"deadline"`
	Keyword          string         `json:"keyword"`
	Prize            string         `json:"prize"`
	Slots            int            `json:"slots"`
	Options          LotteryOptions `json:"options"`
	Status           string         `json:"status"`
	MessageID        int            `json:"message_id"`
	ChannelMessageID int            `json:"channel_message_id,omitempty"`
	Participants     map[int64]bool `json:"participants,omitempty"`
	Winners          []int64        `json:"winners,omitempty"`
	Count            int            `json:"count"`
	RetryAt          time.Time      `json:"retry_at"`
	Attempts         int            `json:"attempts,omitempty"`
	Note             string         `json:"note,omitempty"`
}

type GroupMessage struct {
	ID        string    `json:"id"`
	Revision  int       `json:"revision"`
	Enabled   bool      `json:"enabled"`
	Text      string    `json:"text"`
	Mode      string    `json:"mode"`
	Keyword   string    `json:"keyword,omitempty"`
	Next      time.Time `json:"next"`
	LastError bool      `json:"last_error,omitempty"`
}

type GroupActivities struct {
	Options   LotteryOptions `json:"options"`
	Draws     []Lottery      `json:"draws,omitempty"`
	Replies   []GroupMessage `json:"replies,omitempty"`
	Schedules []GroupMessage `json:"schedules,omitempty"`
	Replied   []int          `json:"replied,omitempty"`
}

func (d Lottery) Due(now time.Time) bool {
	if d.Status == DrawOpen {
		return d.Limit == 0 && !d.Deadline.After(now)
	}
	return !d.RetryAt.IsZero() && !d.RetryAt.After(now)
}
