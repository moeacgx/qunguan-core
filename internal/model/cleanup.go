package model

import "encoding/json"

// 发言与反垃圾沿用原有的提醒时长，其他提醒分别保存。零秒表示保留。
type Cleanup struct {
	Rules    int  `json:"rules,omitempty"`
	Welcome  int  `json:"welcome"`
	Wrong    int  `json:"wrong,omitempty"`
	Result   int  `json:"result"`
	Admin    int  `json:"admin,omitempty"`
	Approval int  `json:"approval,omitempty"`
	Night    int  `json:"night,omitempty"`
	Revival  int  `json:"revival,omitempty"`
	Join     bool `json:"join,omitempty"`
	Leave    bool `json:"leave,omitempty"`
	Boost    bool `json:"boost,omitempty"`
	Pin      bool `json:"pin,omitempty"`
	Photo    bool `json:"photo,omitempty"`
	Title    bool `json:"title,omitempty"`
}

func defaultCleanup() Cleanup {
	return Cleanup{Welcome: 30, Result: 30}
}

// 旧存档可能缺少整个 cleanup 或仅缺少某一项。显式写入的 0 表示一直保留。
func (s *Settings) UnmarshalJSON(data []byte) error {
	type stored Settings
	next := stored(*s)
	next.Cleanup = defaultCleanup()
	if err := json.Unmarshal(data, &next); err != nil {
		return err
	}
	*s = Settings(next)
	return nil
}
