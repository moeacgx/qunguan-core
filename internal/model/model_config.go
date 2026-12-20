package model

// 模型能力标识。JEV 仍由现有的专用配置和运行时客户端管理，其他能力使用可扩展配置表。
const (
	ModelCapabilityJEV    = "jev"
	ModelCapabilityText   = "text"
	ModelCapabilityVision = "vision"
	ModelCapabilityNSFW   = "nsfw"
)

// ModelCapabilityIDs 是后台需要展示的模型能力顺序。
var ModelCapabilityIDs = []string{
	ModelCapabilityJEV,
	ModelCapabilityText,
	ModelCapabilityVision,
	ModelCapabilityNSFW,
}

// ModelConfig 保存一个可替换模型端点的服务端配置。
// Key 只在本地状态文件中保存，Web 接口不会返回它。
type ModelConfig struct {
	Enabled   bool   `json:"enabled"`
	BaseURL   string `json:"base_url"`
	Key       string `json:"key"`
	Model     string `json:"model"`
	TimeoutMS int    `json:"timeout_ms"`
}
