package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func writeTemp(t *testing.T, content string) string {
	t.Helper()
	dir := t.TempDir()
	p := filepath.Join(dir, "config.yaml")
	if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
		t.Fatalf("write temp config: %v", err)
	}
	return p
}

func TestLoadFullYAML(t *testing.T) {
	p := writeTemp(t, `
http_addr: ":9999"
db_path: "/tmp/x.db"
admin_token: "tok123"
encrypt_seed: "deadbeef"
gateway_prefix: "/api"
log_level: "debug"
tz: "UTC"
proxy: "socks5://127.0.0.1:7891"
trusted_proxies:
  - "10.0.0.1"
  - "127.0.0.1/8"
session_ttl_hours: 42
shutdown_grace: 15
`)
	cfg, err := Load(p)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.HTTPAddr != ":9999" || cfg.DBPath != "/tmp/x.db" || cfg.AdminToken != "tok123" ||
		cfg.EncryptSeed != "deadbeef" || cfg.GatewayPrefix != "/api" || cfg.LogLevel != "debug" ||
		cfg.TZ != "UTC" || cfg.Proxy != "socks5://127.0.0.1:7891" {
		t.Errorf("yaml values not respected: %+v", cfg)
	}
	if len(cfg.TrustedProxies) != 2 || cfg.TrustedProxies[0] != "10.0.0.1" || cfg.TrustedProxies[1] != "127.0.0.1/8" {
		t.Errorf("TrustedProxies = %v", cfg.TrustedProxies)
	}
	if cfg.SessionTTLHours != 42 || cfg.ShutdownGrace != 15 {
		t.Errorf("ints = %d/%d, want 42/15", cfg.SessionTTLHours, cfg.ShutdownGrace)
	}
}

func TestLoadDefaultsWhenOmitted(t *testing.T) {
	cfg, err := Load(writeTemp(t, "{}\n"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.HTTPAddr != ":8080" {
		t.Errorf("HTTPAddr = %q, want :8080", cfg.HTTPAddr)
	}
	if cfg.DBPath != "./data/llmgate.db" {
		t.Errorf("DBPath = %q, want default", cfg.DBPath)
	}
	if cfg.GatewayPrefix != "/" {
		t.Errorf("GatewayPrefix = %q, want /", cfg.GatewayPrefix)
	}
	if cfg.LogLevel != "release" || cfg.TZ != "Asia/Shanghai" {
		t.Errorf("LogLevel/TZ = %q/%q", cfg.LogLevel, cfg.TZ)
	}
	if cfg.AdminToken != "" || cfg.EncryptSeed != "" || cfg.Proxy != "" {
		t.Errorf("secrets/proxy should be empty")
	}
	if len(cfg.TrustedProxies) != 0 {
		t.Errorf("TrustedProxies default should be empty, got %v", cfg.TrustedProxies)
	}
	if cfg.SessionTTLHours != 720 {
		t.Errorf("SessionTTLHours default = %d, want 720", cfg.SessionTTLHours)
	}
	if cfg.ShutdownGrace != 280 {
		t.Errorf("ShutdownGrace default = %d, want 280", cfg.ShutdownGrace)
	}
}

func TestLoadMissingFileNamesPath(t *testing.T) {
	p := filepath.Join(t.TempDir(), "nope.yaml")
	_, err := Load(p)
	if err == nil {
		t.Fatal("missing file should error")
	}
	if !strings.Contains(err.Error(), p) {
		t.Fatalf("error should name path %q, got: %v", p, err)
	}
}

func TestLoadUnknownKeyRejected(t *testing.T) {
	_, err := Load(writeTemp(t, "http_addr: \":1234\"\nunknown_key: 1\n"))
	if err == nil {
		t.Fatal("unknown key should error")
	}
	if !strings.Contains(err.Error(), "unknown_key") {
		t.Fatalf("error should mention unknown_key, got: %v", err)
	}
}

func TestLoadIgnoresEnv(t *testing.T) {
	// 配置只来自 YAML：旧环境变量不得影响加载结果（回归用例）。
	t.Setenv("LGM_HTTP_ADDR", ":7777")
	t.Setenv("LGM_DB_PATH", "/env/db")
	t.Setenv("LGM_ADMIN_TOKEN", "envtok")
	t.Setenv("LGM_TZ", "Europe/Berlin")
	cfg, err := Load(writeTemp(t, "http_addr: \":2222\"\n"))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.HTTPAddr != ":2222" {
		t.Errorf("env leaked into http_addr: %q", cfg.HTTPAddr)
	}
	if cfg.DBPath != DefaultDBPath || cfg.AdminToken != "" || cfg.TZ != DefaultTZ {
		t.Errorf("env leaked into config: %+v", cfg)
	}
}

func TestLoadPrefixValidation(t *testing.T) {
	if _, err := Load(writeTemp(t, "gateway_prefix: \"api\"\n")); err == nil {
		t.Fatal("prefix without leading slash should error")
	}
	cfg, err := Load(writeTemp(t, "gateway_prefix: \"\"\n"))
	if err != nil || cfg.GatewayPrefix != "/" {
		t.Fatalf("empty prefix should default to /, got %q err=%v", cfg.GatewayPrefix, err)
	}
}

func TestLoadTrustedProxiesTrimmed(t *testing.T) {
	cfg, err := Load(writeTemp(t, `
trusted_proxies:
  - "10.0.0.1"
  - " 127.0.0.1/8 "
  - ""
`))
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	want := []string{"10.0.0.1", "127.0.0.1/8"}
	if len(cfg.TrustedProxies) != len(want) {
		t.Fatalf("TrustedProxies = %v, want %v", cfg.TrustedProxies, want)
	}
	for i := range want {
		if cfg.TrustedProxies[i] != want[i] {
			t.Fatalf("TrustedProxies[%d] = %q, want %q", i, cfg.TrustedProxies[i], want[i])
		}
	}
}
