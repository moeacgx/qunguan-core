package config

import (
	"strings"
	"testing"
)

func setBaseEnv(t *testing.T, apiBase, allowReal string) {
	t.Helper()
	for _, key := range []string{
		"QG_BOT_TOKEN", "QG_BOT_API_BASE", "QG_ALLOW_REAL_API", "QG_JEV_BASE", "QG_JEV_KEY",
		"QG_OWNER_ID", "QG_PUBLIC_BASE", "QG_LOCAL_FIXTURE", "QG_SIM_SIGN_URL",
		"QG_SIM_SIGN_SECRET", "QG_LOCAL_FIXTURES",
	} {
		t.Setenv(key, "")
	}
	t.Setenv("QG_BOT_TOKEN", "123456789:synthetic-token-never-valid")
	t.Setenv("QG_BOT_API_BASE", apiBase)
	t.Setenv("QG_ALLOW_REAL_API", allowReal)
}

func TestLoadRequiresExactOfficialHTTPSForRealBotAPI(t *testing.T) {
	cases := []struct {
		name    string
		apiBase string
		allow   string
	}{
		{name: "missing base", apiBase: "", allow: "1"},
		{name: "http scheme", apiBase: "http://api.telegram.org", allow: "1"},
		{name: "spoof host", apiBase: "https://api.telegram.org.attacker.invalid", allow: "1"},
		{name: "flag missing", apiBase: "https://api.telegram.org", allow: ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			setBaseEnv(t, tc.apiBase, tc.allow)
			_, err := Load()
			if err == nil {
				t.Fatal("Load accepted an unsafe real Bot API configuration")
			}
			if strings.Contains(err.Error(), "123456789:") || strings.Contains(err.Error(), "attacker.invalid") {
				t.Fatalf("configuration error disclosed sensitive input: %v", err)
			}
		})
	}
}

func TestLoadAcceptsExactOfficialHTTPSWhenExplicitlyEnabled(t *testing.T) {
	setBaseEnv(t, "https://api.telegram.org", "1")
	cfg, err := Load()
	if err != nil {
		t.Fatalf("Load rejected official Bot API configuration: %v", err)
	}
	if cfg.APIBase != "https://api.telegram.org" {
		t.Fatalf("APIBase = %q", cfg.APIBase)
	}
}

func TestLoadAcceptsLocalSimulatorWithoutRealAPIFlag(t *testing.T) {
	setBaseEnv(t, "http://127.0.0.1:18111", "")
	if _, err := Load(); err != nil {
		t.Fatalf("Load rejected local simulator: %v", err)
	}
}
