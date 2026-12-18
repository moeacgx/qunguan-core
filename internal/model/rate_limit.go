package model

const MaxRateLimitWindowSeconds int64 = 9223372036

type RateLimit struct {
	Enabled           bool   `json:"enabled"`
	WindowSeconds     int64  `json:"window_seconds"`
	MaxMessages       int    `json:"max_messages"`
	Action            string `json:"action"`
	MuteMinutes       int    `json:"mute_minutes"`
	Notify            bool   `json:"notify"`
	ReminderDeleteSec int    `json:"reminder_delete_sec"`
}

func DefaultRateLimit() RateLimit {
	return RateLimit{
		WindowSeconds:     10,
		MaxMessages:       3,
		Action:            "delete",
		MuteMinutes:       10,
		Notify:            true,
		ReminderDeleteSec: 5,
	}
}
