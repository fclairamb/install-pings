package config

import (
	"strings"
	"testing"
)

const testSecret = "0123456789abcdef0123456789abcdef"

func env(values map[string]string) func(string) string {
	return func(key string) string { return values[key] }
}

func TestLoadDefaults(t *testing.T) {
	cfg, err := Load(env(map[string]string{
		"PINGS_PROJECTS":  "solidping, dbbat",
		"PINGS_IP_SECRET": testSecret,
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.Listen != ":8080" || cfg.DBPath != "./install-pings.db" {
		t.Errorf("defaults: listen %q, db %q", cfg.Listen, cfg.DBPath)
	}

	if len(cfg.Projects) != 2 || cfg.Projects[0] != "solidping" || cfg.Projects[1] != "dbbat" {
		t.Errorf("projects: %v", cfg.Projects)
	}

	if cfg.TrustedProxies != nil || cfg.AdminToken != "" {
		t.Errorf("optional values should be empty: %+v", cfg)
	}
}

func TestLoadAll(t *testing.T) {
	cfg, err := Load(env(map[string]string{
		"PINGS_LISTEN":          "127.0.0.1:9000",
		"PINGS_DB_PATH":         "/data/pings.db",
		"PINGS_PROJECTS":        "solidping",
		"PINGS_IP_SECRET":       testSecret,
		"PINGS_TRUSTED_PROXIES": "10.0.0.0/8, fd00::/8",
		"PINGS_ADMIN_TOKEN":     "admin-" + testSecret,
	}))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.Listen != "127.0.0.1:9000" || cfg.DBPath != "/data/pings.db" || cfg.AdminToken != "admin-"+testSecret {
		t.Errorf("unexpected config: %+v", cfg)
	}

	if len(cfg.TrustedProxies) != 2 || cfg.TrustedProxies[0].String() != "10.0.0.0/8" {
		t.Errorf("trusted proxies: %v", cfg.TrustedProxies)
	}
}

func TestLoadErrorsNameTheVariable(t *testing.T) {
	valid := map[string]string{
		"PINGS_PROJECTS":  "solidping",
		"PINGS_IP_SECRET": testSecret,
	}

	tests := []struct {
		name     string
		key      string
		value    string
		variable string
	}{
		{"missing projects", "PINGS_PROJECTS", "", "PINGS_PROJECTS"},
		{"invalid project name", "PINGS_PROJECTS", "solidping,Bad_Name", "PINGS_PROJECTS"},
		{"empty project name", "PINGS_PROJECTS", "solidping,", "PINGS_PROJECTS"},
		{"project name too long", "PINGS_PROJECTS", strings.Repeat("a", 33), "PINGS_PROJECTS"},
		{"missing ip secret", "PINGS_IP_SECRET", "", "PINGS_IP_SECRET"},
		{"short ip secret", "PINGS_IP_SECRET", "too-short", "PINGS_IP_SECRET"},
		{"invalid cidr", "PINGS_TRUSTED_PROXIES", "10.0.0.0/8,not-a-cidr", "PINGS_TRUSTED_PROXIES"},
		{"bare ip is not a cidr", "PINGS_TRUSTED_PROXIES", "10.0.0.1", "PINGS_TRUSTED_PROXIES"},
		{"short admin token", "PINGS_ADMIN_TOKEN", "0123456789abcdef0123456789abcde", "PINGS_ADMIN_TOKEN"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			values := map[string]string{tt.key: tt.value}

			for k, v := range valid {
				if _, ok := values[k]; !ok {
					values[k] = v
				}
			}

			_, err := Load(env(values))
			if err == nil {
				t.Fatal("expected an error")
			}

			if !strings.Contains(err.Error(), tt.variable) {
				t.Errorf("error %q does not name %s", err, tt.variable)
			}
		})
	}
}
