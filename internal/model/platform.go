package model

// 所有禁用字段在旧数据中默认为假，平台策略与每群保存的偏好分开。
type PlatformPolicy struct {
	PauseJoins   bool   `json:"pause_joins"`
	PauseAI      bool   `json:"pause_ai"`
	PauseRevival bool   `json:"pause_revival"`
	Revision     uint64 `json:"revision"`
}
