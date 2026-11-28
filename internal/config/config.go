package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"time"

)

type Fixture struct {
	ID    int64
	Label string
}

type Config struct {
	Token         string
	APIBase       string
	JEVBase       string
	JEVKey        string
	JEVModel      string
	JEVTimeout    time.Duration
	HTTPAddr      string
	DataFile      string
	OwnerID       int64
	PublicBase    string
	LocalFixture  bool
	SimSignURL    string
	SimSignSecret string
	Fixtures      []Fixture
}

func Load() (Config, error) {
	cfg := Config{
		Token:         os.Getenv("QG_BOT_TOKEN"),
		APIBase:       strings.TrimRight(os.Getenv("QG_BOT_API_BASE"), "/"),
		JEVBase:       strings.TrimRight(os.Getenv("QG_JEV_BASE"), "/"),
		JEVKey:        os.Getenv("QG_JEV_KEY"),
		JEVModel:      env("QG_JEV_MODEL", "jev-guard"),
		JEVTimeout:    1500 * time.Millisecond,
		HTTPAddr:      env("QG_HTTP_ADDR", "127.0.0.1:18110"),
		DataFile:      env("QG_DATA_FILE", "data/state.json"),
		OwnerID:       0,
		PublicBase:    strings.TrimRight(os.Getenv("QG_PUBLIC_BASE"), "/"),
		LocalFixture:  os.Getenv("QG_LOCAL_FIXTURE") == "1",
		SimSignURL:    os.Getenv("QG_SIM_SIGN_URL"),
		SimSignSecret: os.Getenv("QG_SIM_SIGN_SECRET"),
	}
	if v := os.Getenv("QG_OWNER_ID"); v != "" {
		id, err := strconv.ParseInt(v, 10, 64)
		if err != nil {
			return cfg, fmt.Errorf("QG_OWNER_ID: %w", err)
		}
		cfg.OwnerID = id
	}
	if cfg.Token == "" {
		return cfg, fmt.Errorf("缺少 QG_BOT_TOKEN")
	}
	if cfg.APIBase == "" || strings.Contains(cfg.APIBase, "api.telegram.org") {
		if os.Getenv("QG_ALLOW_REAL_API") != "1" {
			return cfg, fmt.Errorf("拒绝连接真实 Bot API；本地请把 QG_BOT_API_BASE 指到模拟器。确需独占测试 bot 时才设置 QG_ALLOW_REAL_API=1")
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
