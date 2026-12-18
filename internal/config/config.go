package config

import (
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"

	"qunguan/internal/jev"
)

type Fixture struct {
	ID    int64
	Label string
}

type Config struct {
	TelegramAPIID   int
	TelegramAPIHash string
	Token           string
	APIBase         string
	JEVBase         string
	JEVKey          string
	JEVModel        string
	JEVTimeout      time.Duration
	HTTPAddr        string
	DataFile        string
	OwnerID         int64
	PublicBase      string
	MiniBase        string
	LocalFixture    bool
	SimSignURL      string
	SimSignSecret   string
	Fixtures        []Fixture

	TurnstileMasterKey string
}

func Load() (Config, error) {
	cfg := Config{
		Token:         os.Getenv("QG_BOT_TOKEN"),
		APIBase:       strings.TrimRight(os.Getenv("QG_BOT_API_BASE"), "/"),
		JEVBase:       strings.TrimRight(os.Getenv("QG_JEV_BASE"), "/"),
		JEVKey:        os.Getenv("QG_JEV_KEY"),
		JEVModel:      env("QG_JEV_MODEL", jev.DefaultModel),
		JEVTimeout:    jev.DefaultTimeoutMS * time.Millisecond,
		HTTPAddr:      env("QG_HTTP_ADDR", "127.0.0.1:18110"),
		DataFile:      env("QG_DATA_FILE", "data/state.json"),
		OwnerID:       0,
		PublicBase:    strings.TrimRight(os.Getenv("QG_PUBLIC_BASE"), "/"),
		MiniBase:      strings.TrimSpace(os.Getenv("QG_MINI_BASE")),
		LocalFixture:  os.Getenv("QG_LOCAL_FIXTURE") == "1",
		SimSignURL:    os.Getenv("QG_SIM_SIGN_URL"),
		SimSignSecret: os.Getenv("QG_SIM_SIGN_SECRET"),

		TurnstileMasterKey: strings.TrimSpace(os.Getenv("QG_TURNSTILE_MASTER_KEY")),
	}
	// 成员筛查只连接正式 Telegram，模拟模式不加载应用凭据。
	if !cfg.LocalFixture && os.Getenv("QG_ALLOW_REAL_API") == "1" && cfg.APIBase == "https://api.telegram.org" {
		id, err := strconv.ParseInt(strings.TrimSpace(os.Getenv("QG_TELEGRAM_API_ID")), 10, 32)
		if err == nil && id > 0 {
			cfg.TelegramAPIID = int(id)
			cfg.TelegramAPIHash = strings.TrimSpace(os.Getenv("QG_TELEGRAM_API_HASH"))
		}
	}
	if v := os.Getenv("QG_OWNER_ID"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return cfg, fmt.Errorf("QG_OWNER_ID: %w", err)
		}
		cfg.OwnerID = id
	}
	// Allow startup without token (will be set via web UI)
	if cfg.Token == "" {
		slog.Warn("QG_BOT_TOKEN 未设置，Bot 功能将在设置 Token 后可用")
	}
	if cfg.APIBase == "" {
		return cfg, fmt.Errorf("QG_BOT_API_BASE is required")
	}
	apiURL, err := url.Parse(cfg.APIBase)
	if err != nil || !apiURL.IsAbs() || apiURL.Hostname() == "" || apiURL.User != nil || apiURL.RawQuery != "" || apiURL.Fragment != "" || (apiURL.Path != "" && apiURL.Path != "/") {
		return cfg, fmt.Errorf("QG_BOT_API_BASE is invalid")
	}
	if os.Getenv("QG_ALLOW_REAL_API") == "1" {
		if cfg.APIBase != "https://api.telegram.org" {
			return cfg, fmt.Errorf("QG_ALLOW_REAL_API requires the official HTTPS Bot API base")
		}
	} else {
		localhost := apiURL.Hostname() == "127.0.0.1" || apiURL.Hostname() == "localhost" || apiURL.Hostname() == "::1"
		if strings.Contains(strings.ToLower(apiURL.Hostname()), "api.telegram.org") || (!localhost && apiURL.Scheme != "https") || (apiURL.Scheme != "http" && apiURL.Scheme != "https") {
			return cfg, fmt.Errorf("Bot API base must be a local simulator or HTTPS endpoint")
		}
	}
	if strings.Contains(cfg.HTTPAddr, ":18086") || strings.Contains(cfg.HTTPAddr, ":18087") {
		return cfg, fmt.Errorf("端口 %s 保留，不能使用", cfg.HTTPAddr)
	}
	for _, part := range strings.Split(os.Getenv("QG_LOCAL_FIXTURES"), ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		idPart, label, ok := strings.Cut(part, ":")
		id, err := strconv.ParseInt(strings.TrimSpace(idPart), 10, 64)
		if err != nil || !ok || strings.TrimSpace(label) == "" {
			return cfg, fmt.Errorf("QG_LOCAL_FIXTURES 项无效: %s", part)
		}
		cfg.Fixtures = append(cfg.Fixtures, Fixture{ID: id, Label: strings.TrimSpace(label)})
	}
	if cfg.LocalFixture && (cfg.SimSignURL == "" || cfg.SimSignSecret == "" || len(cfg.Fixtures) == 0) {
		return cfg, fmt.Errorf("本地夹具登录需要 QG_SIM_SIGN_URL、QG_SIM_SIGN_SECRET 和 QG_LOCAL_FIXTURES")
	}
	return cfg, nil
}

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}
