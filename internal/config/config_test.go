package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseYAMLAndLoadConfig(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("VIBEFUEL_CACHE_DIR", filepath.Join(tmp, "cache"))
	cfgFile := filepath.Join(tmp, "config.yaml")

	sample := `
general:
  language: zh-CN
  timezone: UTC
  host_label: "macbook-studio"
  listen_addr: "127.0.0.1:19090"
  metric_mode: used
  menubar_mode: bars

providers:
  order: [codex, claude, cursor]
  claude:
    enabled: true
    dirs: ["~/.claude", "~/.claude-work"]
  codex:
    enabled: false
    codex_home: "~/.codex-custom"

entitlement:
  policy: freemium

external_providers:
  - id: openrouter
    title: "OpenRouter Pool"
    menu_key: "OR"
    command: ["/usr/local/bin/or-plugin", "--profile", "main"]
    interval_sec: 45
`
	if err := os.WriteFile(cfgFile, []byte(sample), 0o600); err != nil {
		t.Fatalf("write sample config: %v", err)
	}

	cfg, err := Load(cfgFile)
	if err != nil {
		t.Fatalf("Load failed: %v", err)
	}
	if cfg.General.Language != "zh-CN" || cfg.General.HostLabel != "macbook-studio" {
		t.Fatalf("unexpected general config: %+v", cfg.General)
	}
	if cfg.General.MenuBarMode != "bars" || cfg.General.MetricMode != "used" {
		t.Fatalf("unexpected display modes: %+v", cfg.General)
	}
	if len(cfg.Providers.Order) != 3 || cfg.Providers.Order[0] != "codex" {
		t.Fatalf("unexpected provider order: %+v", cfg.Providers.Order)
	}
	if IsEnabledSetting(cfg.Providers.Codex.Enabled) {
		t.Fatalf("expected codex disabled, got %q", cfg.Providers.Codex.Enabled)
	}
	if len(cfg.ExternalProviders) != 1 || cfg.ExternalProviders[0].ID != "openrouter" || cfg.ExternalProviders[0].IntervalSec != 45 {
		t.Fatalf("unexpected external providers: %+v", cfg.ExternalProviders)
	}
}
