package model

// 发言与反垃圾沿用原有的提醒时长，其他提醒分别保存。零秒表示保留。
type Cleanup struct {
	Rules    int  `json:"rules,omitempty"`
	Welcome  int  `json:"welcome,omitempty"`
	Wrong    int  `json:"wrong,omitempty"`
	Result   int  `json:"result,omitempty"`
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
