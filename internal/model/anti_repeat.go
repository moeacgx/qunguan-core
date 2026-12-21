package model

type RepeatRule struct {
	Enabled         bool   `json:"enabled"`
	IntervalMinutes int    `json:"interval_minutes"`
	Action          string `json:"action"`
	MuteMinutes     int    `json:"mute_minutes"`
}

type AntiRepeat struct {
	Enabled    bool       `json:"enabled"`
	Self       RepeatRule `json:"self"`
	Cross      RepeatRule `json:"cross"`
	Mode       string     `json:"mode"`
	MinLength  int        `json:"min_length"`
	Similarity int        `json:"similarity"`
	Media      bool       `json:"media"`
	Notify     bool       `json:"notify"`
}

func DefaultAntiRepeat() AntiRepeat {
	rule := RepeatRule{Enabled: true, IntervalMinutes: 180, Action: "mute", MuteMinutes: 30}
	return AntiRepeat{Self: rule, Cross: rule, Mode: "smart", MinLength: 10, Similarity: 85, Media: true, Notify: true}
}
