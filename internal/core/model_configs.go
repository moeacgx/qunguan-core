package core

import (
	"net/url"
	"regexp"
	"strings"

	"qunguan/internal/model"
)

const modelConfigKeyPlaceholder = "***已配置***"

var modelConfigIDPattern = regexp.MustCompile("^[a-z][a-z0-9_-]{1,31}$")

// ModelConfigView 是给后台展示的模型配置，不包含密钥本身。
type ModelConfigView struct {
	Enabled    bool   `json:"enabled"`
	BaseURL    string `json:"base_url,omitempty"`
	Model      string `json:"model,omitempty"`
	TimeoutMS  int    `json:"timeout_ms"`
	Configured bool   `json:"configured"`
	KeySet     bool   `json:"key_set"`
}

// GetModelConfigs 返回 JEV 之外的模型配置。JEV 仍从专用接口读取，避免改变
// 已经在线运行的审核客户端和密钥迁移逻辑。
func (s *Service) GetModelConfigs() map[string]ModelConfigView {
	saved := s.store.ModelConfigs()
	out := make(map[string]ModelConfigView, len(saved)+3)
	for _, id := range []string{model.ModelCapabilityText, model.ModelCapabilityVision, model.ModelCapabilityNSFW} {
		out[id] = publicModelConfig(saved[id])
	}
	for id, cfg := range saved {
		if _, exists := out[id]; !exists && id != model.ModelCapabilityJEV {
			out[id] = publicModelConfig(cfg)
		}
	}
	return out
}

// PutModelConfigs 校验并保存 JEV 之外的模型配置。未接入运行时的能力仍可
// 先保存，启用后在后台明确显示为“已保存，待接入”。
func (s *Service) PutModelConfigs(in map[string]model.ModelConfig) error {
	if in == nil {
		return bad("模型配置不能为空")
	}
	saved := s.store.ModelConfigs()
	next := make(map[string]model.ModelConfig, len(in)+len(saved))
	for id, cfg := range saved {
		if id != model.ModelCapabilityJEV {
			next[id] = cfg
		}
	}
	for id, cfg := range in {
		if id == model.ModelCapabilityJEV || !modelConfigIDPattern.MatchString(id) {
			return bad("模型能力标识无效")
		}
		cfg.BaseURL = strings.TrimRight(strings.TrimSpace(cfg.BaseURL), "/")
		cfg.Model = strings.TrimSpace(cfg.Model)
		if cfg.TimeoutMS <= 0 {
			cfg.TimeoutMS = 5000
		}
		if cfg.TimeoutMS > 30000 {
			return bad("模型超时不能超过 30000 毫秒")
		}
		if cfg.Key == modelConfigKeyPlaceholder {
			old := saved[id]
			if old.Key == "" || old.BaseURL != cfg.BaseURL {
				return bad("更换模型地址时必须重新填写 API 密钥")
			}
			cfg.Key = old.Key
		}
		if cfg.BaseURL != "" {
			if err := validateModelURL(cfg.BaseURL); err != nil {
				return err
			}
		}
		if cfg.Enabled {
			if cfg.BaseURL == "" || cfg.Model == "" || cfg.Key == "" {
				return bad("启用模型前请填写地址、模型和 API 密钥")
			}
		}
		next[id] = cfg
	}
	if err := s.store.PutModelConfigs(next); err != nil {
		return unauth("模型配置保存失败")
	}
	return nil
}

func publicModelConfig(cfg model.ModelConfig) ModelConfigView {
	return ModelConfigView{
		Enabled:    cfg.Enabled,
		BaseURL:    cfg.BaseURL,
		Model:      cfg.Model,
		TimeoutMS:  normalizedModelTimeout(cfg.TimeoutMS),
		Configured: cfg.BaseURL != "" && cfg.Model != "" && cfg.Key != "",
		KeySet:     cfg.Key != "",
	}
}

func normalizedModelTimeout(timeout int) int {
	if timeout <= 0 {
		return 5000
	}
	return timeout
}

func validateModelURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil || !parsed.IsAbs() || parsed.User != nil {
		return bad("模型地址必须是有效的 HTTP 或 HTTPS 地址，且不能包含凭据")
	}
	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "http" && scheme != "https" {
		return bad("模型地址仅支持 HTTP 或 HTTPS")
	}
	host := strings.ToLower(parsed.Hostname())
	isLocal := host == "localhost" || host == "127.0.0.1" || strings.HasPrefix(host, "192.168.") || strings.HasPrefix(host, "10.") || strings.HasPrefix(host, "172.16.")
	if scheme == "http" && !isLocal {
		return bad("公网模型地址必须使用 HTTPS")
	}
	return nil
}
