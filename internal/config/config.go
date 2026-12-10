package config

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

type GeneralConfig struct {
	Language    string
	Timezone    string
	HostLabel   string
	ListenAddr  string
	MetricMode  string // "remaining" | "used"
	MenuBarMode string // "mini" | "compact" | "bars" | "full"
}

type ClaudeProviderConfig struct {
	Enabled string // "true" | "false" | "auto"
	Dirs    []string
}

type CodexProviderConfig struct {
	Enabled   string
	CodexHome string
}

type CursorProviderConfig struct {
	Enabled string
}

type AntigravityProviderConfig struct {
	Enabled string
	BinPath string
}

type ProvidersConfig struct {
	Order       []string
	Claude      ClaudeProviderConfig
	Codex       CodexProviderConfig
	Cursor      CursorProviderConfig
	Antigravity AntigravityProviderConfig
}

type PricingConfig struct {
	AutoUpdateURL string
	OverrideFile  string
}

type EntitlementConfig struct {
	Policy        string
	LicenseKey    string
	UpgradeURL    string
	ActivationURL string
}

type RemoteSyncConfig struct {
	Mode     string // "local" | "peer-dir"
	PeersDir string
}

type ArchiveConfig struct {
	Enabled bool
	DestDir string
	Scope   string
}

type ExternalProviderConfig struct {
	ID          string
	Title       string
	MenuKey     string
	Command     []string
	IntervalSec int
}

type AppConfig struct {
	ConfigPath        string
	CacheDir          string
	General           GeneralConfig
	Providers         ProvidersConfig
	Pricing           PricingConfig
	Entitlement       EntitlementConfig
	RemoteSync        RemoteSyncConfig
	Archive           ArchiveConfig
	ExternalProviders []ExternalProviderConfig
}

type RuntimeState struct {
	FirstRunUnix int64  `json:"first_run_unix"`
	MetricMode   string `json:"metric_mode,omitempty"`
	MenuBarMode  string `json:"menubar_mode,omitempty"`
	LicenseKey   string `json:"license_key,omitempty"`
}

func ResolveHomeDir() string {
	if h := strings.TrimSpace(os.Getenv("HOME")); h != "" {
		return h
	}
	if h, err := os.UserHomeDir(); err == nil && strings.TrimSpace(h) != "" {
		return h
	}
	return os.TempDir()
}

func ExpandHome(p string) string {
	p = strings.TrimSpace(p)
	if p == "~" {
		return ResolveHomeDir()
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(ResolveHomeDir(), p[2:])
	}
	return p
}

func ResolveConfigDir() string {
	if v := strings.TrimSpace(os.Getenv("VIBEFUEL_CONFIG_DIR")); v != "" {
		return ExpandHome(v)
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_CONFIG_HOME")); xdg != "" {
		return filepath.Join(ExpandHome(xdg), "vibefuel")
	}
	return filepath.Join(ResolveHomeDir(), ".config", "vibefuel")
}

func ResolveCacheDir() string {
	if v := strings.TrimSpace(os.Getenv("VIBEFUEL_CACHE_DIR")); v != "" {
		return ExpandHome(v)
	}
	if xdg := strings.TrimSpace(os.Getenv("XDG_CACHE_HOME")); xdg != "" {
		return filepath.Join(ExpandHome(xdg), "vibefuel")
	}
	return filepath.Join(ResolveHomeDir(), ".cache", "vibefuel")
}

func ResolveExecutable(explicit string, names []string, extraCandidates []string) string {
	explicit = ExpandHome(explicit)
	if explicit != "" {
		if st, err := os.Stat(explicit); err == nil && !st.IsDir() {
			return explicit
		}
		if p, err := exec.LookPath(explicit); err == nil {
			return p
		}
		return ""
	}
	home := ResolveHomeDir()
	var dirs []string
	if home != "" {
		dirs = append(dirs,
			filepath.Join(home, ".local", "bin"),
			filepath.Join(home, "bin"),
		)
	}
	dirs = append(dirs, "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin")

	for _, cand := range extraCandidates {
		cand = ExpandHome(cand)
		if cand == "" {
			continue
		}
		if st, err := os.Stat(cand); err == nil && !st.IsDir() {
			return cand
		}
	}
	for _, name := range names {
		for _, d := range dirs {
			p := filepath.Join(d, name)
			if st, err := os.Stat(p); err == nil && !st.IsDir() {
				return p
			}
		}
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	return ""
}

func Default() AppConfig {
	cfgDir := ResolveConfigDir()
	cacheDir := ResolveCacheDir()
	host, _ := os.Hostname()
	host = strings.TrimSpace(host)
	if host == "" {
		host = "local-mac"
	}
	return AppConfig{
		ConfigPath: filepath.Join(cfgDir, "config.yaml"),
		CacheDir:   cacheDir,
		General: GeneralConfig{
			Language:    "auto",
			Timezone:    "local",
			HostLabel:   host,
			ListenAddr:  "127.0.0.1:18090",
			MetricMode:  "remaining",
			MenuBarMode: "compact",
		},
		Providers: ProvidersConfig{
			Order:       []string{"claude", "codex", "cursor", "antigravity"},
			Claude:      ClaudeProviderConfig{Enabled: "auto"},
			Codex:       CodexProviderConfig{Enabled: "auto"},
			Cursor:      CursorProviderConfig{Enabled: "auto"},
			Antigravity: AntigravityProviderConfig{Enabled: "auto"},
		},
		Pricing: PricingConfig{
			OverrideFile: filepath.Join(cfgDir, "pricing.override.yaml"),
		},
		Entitlement: EntitlementConfig{
			Policy:        "open_beta",
			UpgradeURL:    "https://vibefuel.pages.dev/#pricing",
			ActivationURL: "https://vibefuel.pages.dev",
		},
		RemoteSync: RemoteSyncConfig{
			Mode:     "local",
			PeersDir: filepath.Join(cacheDir, "peers"),
		},
		Archive: ArchiveConfig{
			Enabled: false,
			Scope:   "all",
		},
	}
}

func IsEnabledSetting(v string) bool {
	s := strings.ToLower(strings.TrimSpace(v))
	return s == "" || s == "true" || s == "auto" || s == "yes" || s == "1"
}

func Load(customPath string) (AppConfig, error) {
	cfg := Default()
	if strings.TrimSpace(customPath) != "" {
		cfg.ConfigPath = ExpandHome(customPath)
	} else if envPath := strings.TrimSpace(os.Getenv("VIBEFUEL_CONFIG")); envPath != "" {
		cfg.ConfigPath = ExpandHome(envPath)
	}

	raw, err := os.ReadFile(cfg.ConfigPath)
	if err != nil {
		if os.IsNotExist(err) {
			applyRuntimeState(&cfg)
			return cfg, nil
		}
		return cfg, err
	}
	doc, err := ParseYAMLOrJSON(raw)
	if err != nil {
		return cfg, err
	}

	if gen, ok := asMap(doc["general"]); ok {
		setStr(&cfg.General.Language, gen["language"])
		setStr(&cfg.General.Timezone, gen["timezone"])
		if hl := asString(gen["host_label"]); hl != "" {
			cfg.General.HostLabel = hl
		}
		setStr(&cfg.General.ListenAddr, gen["listen_addr"])
		setStr(&cfg.General.MetricMode, gen["metric_mode"])
		setStr(&cfg.General.MenuBarMode, gen["menubar_mode"])
	}

	if prov, ok := asMap(doc["providers"]); ok {
		if ord := asStringSlice(prov["order"]); len(ord) > 0 {
			cfg.Providers.Order = ord
		}
		if cl, ok := asMap(prov["claude"]); ok {
			setEnabled(&cfg.Providers.Claude.Enabled, cl["enabled"])
			if dirs := asStringSlice(cl["dirs"]); len(dirs) > 0 {
				expanded := make([]string, 0, len(dirs))
				for _, d := range dirs {
					expanded = append(expanded, ExpandHome(d))
				}
				cfg.Providers.Claude.Dirs = expanded
			}
		}
		if cx, ok := asMap(prov["codex"]); ok {
			setEnabled(&cfg.Providers.Codex.Enabled, cx["enabled"])
			if ch := asString(cx["codex_home"]); ch != "" {
				cfg.Providers.Codex.CodexHome = ExpandHome(ch)
			}
		}
		if cu, ok := asMap(prov["cursor"]); ok {
			setEnabled(&cfg.Providers.Cursor.Enabled, cu["enabled"])
		}
		for _, agyKey := range []string{"antigravity", "gemini"} {
			if ag, ok := asMap(prov[agyKey]); ok {
				setEnabled(&cfg.Providers.Antigravity.Enabled, ag["enabled"])
				if bp := asString(ag["bin_path"]); bp != "" {
					cfg.Providers.Antigravity.BinPath = ExpandHome(bp)
				}
			}
		}
	}

	if pr, ok := asMap(doc["pricing"]); ok {
		setStr(&cfg.Pricing.AutoUpdateURL, pr["auto_update_url"])
		if of := asString(pr["override_file"]); of != "" {
			cfg.Pricing.OverrideFile = ExpandHome(of)
		}
	}

	if ent, ok := asMap(doc["entitlement"]); ok {
		setStr(&cfg.Entitlement.Policy, ent["policy"])
		setStr(&cfg.Entitlement.LicenseKey, ent["license_key"])
		setStr(&cfg.Entitlement.UpgradeURL, ent["upgrade_url"])
		setStr(&cfg.Entitlement.ActivationURL, ent["activation_url"])
	}

	if rs, ok := asMap(doc["remote_sync"]); ok {
		setStr(&cfg.RemoteSync.Mode, rs["mode"])
		if pd := asString(rs["peers_dir"]); pd != "" {
			cfg.RemoteSync.PeersDir = ExpandHome(pd)
		}
	}

	if ar, ok := asMap(doc["archive"]); ok {
		if b, ok := ar["enabled"].(bool); ok {
			cfg.Archive.Enabled = b
		}
		if dd := asString(ar["dest_dir"]); dd != "" {
			cfg.Archive.DestDir = ExpandHome(dd)
		}
		setStr(&cfg.Archive.Scope, ar["scope"])
	}

	if extList, ok := doc["external_providers"].([]any); ok {
		for _, rawItem := range extList {
			em, ok := asMap(rawItem)
			if !ok {
				continue
			}
			id := asString(em["id"])
			cmd := asStringSlice(em["command"])
			if id == "" || len(cmd) == 0 {
				continue
			}
			cmd[0] = ExpandHome(cmd[0])
			iv := asInt(em["interval_sec"], 60)
			if iv < 5 {
				iv = 5
			}
			cfg.ExternalProviders = append(cfg.ExternalProviders, ExternalProviderConfig{
				ID:          id,
				Title:       asString(em["title"]),
				MenuKey:     asString(em["menu_key"]),
				Command:     cmd,
				IntervalSec: iv,
			})
		}
	}

	applyRuntimeState(&cfg)
	return cfg, nil
}

func LoadOrInitRuntimeState(cacheDir string) RuntimeState {
	p := filepath.Join(cacheDir, "runtime-state.json")
	var st RuntimeState
	if raw, err := os.ReadFile(p); err == nil && len(raw) > 0 {
		_ = json.Unmarshal(raw, &st)
	}
	if st.FirstRunUnix <= 0 {
		st.FirstRunUnix = time.Now().Unix()
		_ = SaveRuntimeState(cacheDir, st)
	}
	return st
}

func SaveRuntimeState(cacheDir string, st RuntimeState) error {
	if err := os.MkdirAll(cacheDir, 0o700); err != nil {
		return err
	}
	p := filepath.Join(cacheDir, "runtime-state.json")
	b, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func applyRuntimeState(cfg *AppConfig) {
	st := LoadOrInitRuntimeState(cfg.CacheDir)
	if st.MetricMode == "used" || st.MetricMode == "remaining" {
		cfg.General.MetricMode = st.MetricMode
	}
	switch st.MenuBarMode {
	case "mini", "compact", "bars", "full":
		cfg.General.MenuBarMode = st.MenuBarMode
	}
	if st.LicenseKey != "" && cfg.Entitlement.LicenseKey == "" {
		cfg.Entitlement.LicenseKey = st.LicenseKey
	}
}

func DefaultConfigTemplate() string {
	return `# VibeFuel Configuration (~/.config/vibefuel/config.yaml)
general:
  language: auto            # auto | en | zh-CN
  timezone: local           # local | IANA timezone (e.g. America/Los_Angeles)
  host_label: ""            # empty = os.Hostname()
  listen_addr: "127.0.0.1:18090"
  metric_mode: remaining    # remaining | used
  menubar_mode: compact     # mini | compact | bars | full

providers:
  order: [claude, codex, cursor, antigravity]
  claude:
    enabled: auto
    dirs: []                # empty = auto-discover ~/.claude and ~/.claude-*
  codex:
    enabled: auto
    codex_home: ""          # empty = ~/.codex
  cursor:
    enabled: auto
  antigravity:
    enabled: auto
    bin_path: ""            # empty = auto-discover agy CLI

pricing:
  override_file: "~/.config/vibefuel/pricing.override.yaml"

entitlement:
  policy: open_beta         # open_beta | freemium | desktop_trial
  license_key: ""

remote_sync:
  mode: local               # local | peer-dir
  peers_dir: ""

archive:
  enabled: false
  dest_dir: ""              # empty = ~/.local/share/vibefuel/session-vault (or set iCloud/Obsidian/NAS path)

external_providers: []
#  - id: openrouter
#    title: "OpenRouter Credits"
#    menu_key: "OR"
#    command: ["~/.config/vibefuel/plugins/openrouter-plugin"]
#    interval_sec: 60
`
}

func asMap(v any) (map[string]any, bool) {
	m, ok := v.(map[string]any)
	return m, ok
}

func asString(v any) string {
	switch tv := v.(type) {
	case string:
		return strings.TrimSpace(tv)
	case bool:
		if tv {
			return "true"
		}
		return "false"
	default:
		return ""
	}
}

func asInt(v any, def int) int {
	switch tv := v.(type) {
	case int64:
		return int(tv)
	case float64:
		return int(tv)
	case int:
		return tv
	default:
		return def
	}
}

func asStringSlice(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, it := range arr {
		if s := asString(it); s != "" {
			out = append(out, s)
		}
	}
	return out
}

func setStr(dst *string, v any) {
	if s := asString(v); s != "" {
		*dst = s
	}
}

func setEnabled(dst *string, v any) {
	switch tv := v.(type) {
	case bool:
		if tv {
			*dst = "true"
		} else {
			*dst = "false"
		}
	case string:
		if s := strings.TrimSpace(tv); s != "" {
			*dst = strings.ToLower(s)
		}
	}
}
