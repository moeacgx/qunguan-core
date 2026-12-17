package model

// NewMemberRestriction 在新成员入群后立即限制其发言。
// Minutes 为 0 时表示永久限制。
type NewMemberRestriction struct {
	Enabled bool `json:"enabled"`
	Minutes int  `json:"minutes"`
}
