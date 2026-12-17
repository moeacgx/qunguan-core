package model

type NightMode struct {
	Enabled  bool   `json:"enabled"`
	Mode     string `json:"mode"`
	Start    string `json:"start"`
	End      string `json:"end"`
	Timezone string `json:"timezone"`
	Notify   bool   `json:"notify"`
}

func DefaultNightMode() NightMode {
	return NightMode{Mode: "mute", Start: "00:00", End: "06:00", Timezone: "Asia/Shanghai", Notify: true}
}

type NightLock struct {
	BeforeApply Permissions `json:"before_apply"`
	Prior       Permissions `json:"prior"`
	Applied     Permissions `json:"applied"`
	Signature   string      `json:"signature"`
	Pending     bool        `json:"pending"`
	Suspended   bool        `json:"suspended"`
	Notify      bool        `json:"notify"`
	Window      string      `json:"window"`
}
