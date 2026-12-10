package hub

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dubhe/vibefuel/internal/archive"
	"github.com/dubhe/vibefuel/internal/config"
	"github.com/dubhe/vibefuel/internal/entitlement"
	"github.com/dubhe/vibefuel/internal/i18n"
	"github.com/dubhe/vibefuel/internal/ledger"
	"github.com/dubhe/vibefuel/internal/model"
	"github.com/dubhe/vibefuel/internal/pricing"
	"github.com/dubhe/vibefuel/internal/provider"
	"github.com/dubhe/vibefuel/internal/version"
)

type Collector struct {
	mu              sync.RWMutex
	cfg             config.AppConfig
	scanner         *ledger.Scanner
	providers       []provider.Provider
	lastSnap        *model.Snapshot
	lastAutoArchive time.Time
}

func NewCollector(cfg config.AppConfig) *Collector {
	cat := pricing.LoadCatalog(cfg.Pricing.OverrideFile)
	sc := ledger.NewScanner(cfg, cat)
	c := &Collector{
		cfg:     cfg,
		scanner: sc,
	}
	c.rebuildProvidersLocked()
	return c
}

func (c *Collector) Scanner() *ledger.Scanner {
	return c.scanner
}

func (c *Collector) Config() config.AppConfig {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.cfg
}

func (c *Collector) UpdateDisplayPrefs(metricMode, menuBarMode, licenseKey string) config.AppConfig {
	c.mu.Lock()
	st := config.LoadOrInitRuntimeState(c.cfg.CacheDir)
	if metricMode == "used" || metricMode == "remaining" {
		c.cfg.General.MetricMode = metricMode
		st.MetricMode = metricMode
	}
	switch menuBarMode {
	case "mini", "compact", "bars", "full":
		c.cfg.General.MenuBarMode = menuBarMode
		st.MenuBarMode = menuBarMode
	}
	if strings.TrimSpace(licenseKey) != "" {
		c.cfg.Entitlement.LicenseKey = strings.TrimSpace(licenseKey)
		st.LicenseKey = c.cfg.Entitlement.LicenseKey
	}
	_ = config.SaveRuntimeState(c.cfg.CacheDir, st)
	c.scanner.UpdateConfig(c.cfg)
	cfg := c.cfg
	c.mu.Unlock()
	return cfg
}

func (c *Collector) ClearRuntimeLicenseKey() {
	c.mu.Lock()
	st := config.LoadOrInitRuntimeState(c.cfg.CacheDir)
	st.LicenseKey = ""
	c.cfg.Entitlement.LicenseKey = ""
	_ = config.SaveRuntimeState(c.cfg.CacheDir, st)
	c.scanner.UpdateConfig(c.cfg)
	c.lastSnap = nil
	c.mu.Unlock()
}

func (c *Collector) SyncArchiveNow(destOverride string) (archive.SyncSummary, error) {
	cfg := c.Config()
	dest := cfg.Archive.DestDir
	if strings.TrimSpace(destOverride) != "" {
		dest = destOverride
	}
	return archive.SyncLocalVault(archive.SyncOptions{
		HomeDir:    config.ResolveHomeDir(),
		HostLabel:  cfg.General.HostLabel,
		VaultDir:   dest,
		ClaudeDirs: cfg.Providers.Claude.Dirs,
		CodexHome:  cfg.Providers.Codex.CodexHome,
	})
}

func (c *Collector) InspectArchive() (archive.VaultStatus, error) {
	cfg := c.Config()
	vaultDir := archive.DefaultVaultDir(config.ResolveHomeDir(), cfg.Archive.DestDir)
	return archive.InspectVault(vaultDir)
}

func (c *Collector) rebuildProvidersLocked() {
	builtins := map[string]provider.Provider{}
	if config.IsEnabledSetting(c.cfg.Providers.Claude.Enabled) {
		builtins["claude"] = provider.NewClaudeProvider(c.cfg.Providers.Claude.Dirs)
	}
	if config.IsEnabledSetting(c.cfg.Providers.Codex.Enabled) {
		builtins["codex"] = provider.NewCodexProvider(c.cfg.Providers.Codex.CodexHome)
	}
	if config.IsEnabledSetting(c.cfg.Providers.Cursor.Enabled) {
		builtins["cursor"] = provider.NewCursorProvider()
	}
	if config.IsEnabledSetting(c.cfg.Providers.Antigravity.Enabled) {
		builtins["antigravity"] = provider.NewAntigravityProvider(c.cfg.Providers.Antigravity.BinPath)
	}

	seen := map[string]bool{}
	var ordered []provider.Provider
	for _, key := range c.cfg.Providers.Order {
		k := strings.ToLower(strings.TrimSpace(key))
		if k == "gemini" {
			k = "antigravity"
		}
		if p, ok := builtins[k]; ok && !seen[k] {
			seen[k] = true
			ordered = append(ordered, p)
		}
	}
	for _, k := range []string{"claude", "codex", "cursor", "antigravity"} {
		if p, ok := builtins[k]; ok && !seen[k] {
			seen[k] = true
			ordered = append(ordered, p)
		}
	}
	for _, ext := range c.cfg.ExternalProviders {
		ordered = append(ordered, provider.NewExternalPluginProvider(ext))
	}
	c.providers = ordered
}

func (c *Collector) Collect(ctx context.Context, force bool) model.Snapshot {
	c.mu.RLock()
	if !force && c.lastSnap != nil && time.Since(c.lastSnap.GeneratedAt) < 12*time.Second {
		cp := *c.lastSnap
		c.mu.RUnlock()
		return cp
	}
	cfg := c.cfg
	provs := append([]provider.Provider{}, c.providers...)
	c.mu.RUnlock()

	now := time.Now()
	loc := i18n.ResolveTimezone(cfg.General.Timezone)
	lang := i18n.ResolveLang(cfg.General.Language)
	env := provider.RuntimeEnv{
		CacheDir: cfg.CacheDir,
		Lang:     lang,
		Loc:      loc,
	}

	results := make([][]model.PoolCard, len(provs))
	var wg sync.WaitGroup
	for idx, p := range provs {
		wg.Add(1)
		go func(i int, pr provider.Provider) {
			defer wg.Done()
			cards, err := pr.Fetch(ctx, now, env)
			if err == nil && len(cards) > 0 {
				results[i] = cards
			}
		}(idx, p)
	}
	wg.Wait()

	var pools []model.PoolCard
	order := 1
	for _, group := range results {
		for _, card := range group {
			card.Order = order
			order++
			pools = append(pools, card)
		}
	}

	rtState := config.LoadOrInitRuntimeState(cfg.CacheDir)
	entGate := entitlement.NewGate(entitlement.Config{
		Policy:        cfg.Entitlement.Policy,
		LicenseKey:    cfg.Entitlement.LicenseKey,
		ConfigDir:     filepath.Dir(cfg.ConfigPath),
		FirstRunUnix:  rtState.FirstRunUnix,
		UpgradeURL:    cfg.Entitlement.UpgradeURL,
		ActivationURL: cfg.Entitlement.ActivationURL,
	})
	entStatus := entGate.Evaluate(now, lang)
	allowPace := entGate.IsFeatureAllowed(entitlement.FeaturePaceAlerts, now)
	allowArchive := entGate.IsFeatureAllowed(entitlement.FeatureSessionArchive, now)

	pulse := c.scanner.BuildUsagePulse(ctx, now)
	recs := buildRecommendations(pools, pulse, lang, allowPace)
	tmuxLine, plainLine := buildStatusLines(pools, cfg.General.MetricMode)

	if cfg.Archive.Enabled && allowArchive {
		c.mu.Lock()
		shouldSync := time.Since(c.lastAutoArchive) > 10*time.Minute
		if shouldSync {
			c.lastAutoArchive = now
		}
		c.mu.Unlock()
		if shouldSync {
			_, _ = archive.SyncLocalVault(archive.SyncOptions{
				HomeDir:    config.ResolveHomeDir(),
				HostLabel:  cfg.General.HostLabel,
				VaultDir:   cfg.Archive.DestDir,
				ClaudeDirs: cfg.Providers.Claude.Dirs,
				CodexHome:  cfg.Providers.Codex.CodexHome,
			})
		}
	}

	vaultDir := archive.DefaultVaultDir(config.ResolveHomeDir(), cfg.Archive.DestDir)
	var archSum *model.ArchiveSummary
	if vs, err := archive.InspectVault(vaultDir); err == nil {
		lastSync := ""
		for _, h := range vs.Hosts {
			if h.LastSyncAt > lastSync {
				lastSync = h.LastSyncAt
			}
		}
		archSum = &model.ArchiveSummary{
			VaultDir:   vs.VaultDir,
			TotalHosts: vs.TotalHosts,
			TotalFiles: vs.TotalFiles,
			TotalBytes: vs.TotalBytes,
			LastSyncAt: lastSync,
		}
	}

	snap := model.Snapshot{
		AppName:         version.AppName,
		Version:         version.Tag(),
		Language:        string(lang),
		HostLabel:       cfg.General.HostLabel,
		MetricMode:      cfg.General.MetricMode,
		MenuBarMode:     cfg.General.MenuBarMode,
		GeneratedAt:     now.UTC(),
		GeneratedLocal:  now.In(loc).Format("2006-01-02 15:04:05"),
		Pools:           pools,
		Recommendations: recs,
		TmuxLine:        tmuxLine,
		PlainLine:       plainLine,
		UsagePulse:      pulse,
		Archive:         archSum,
		Entitlement:     entStatus,
	}

	c.mu.Lock()
	c.lastSnap = &snap
	c.mu.Unlock()
	return snap
}

func buildRecommendations(pools []model.PoolCard, pulse *model.UsagePulse, lang i18n.Lang, allowPace bool) []string {
	var recs []string
	for _, p := range pools {
		if p.Status == "exhausted" {
			recs = append(recs, i18n.T(
				lang,
				fmt.Sprintf("⛔ %s is out of fuel — switch tasks to another pool until reset.", p.Title),
				fmt.Sprintf("⛔ %s 当前油量已见底，建议切到其他订阅池避免任务中断。", p.Title),
			))
			continue
		}
		if allowPace {
			if lw, over, warn := model.PoolOverPaceWarning(p); warn && lw != nil {
				recs = append(recs, i18n.T(
					lang,
					fmt.Sprintf("⚠️ %s is burning %.0f%% faster than the billing clock (%.0f%% used vs %.0f%% time elapsed).", p.Title, over, lw.UsedPct, *lw.ElapsedPct),
					fmt.Sprintf("⚠️ %s 消耗速度超前时间进度 %.0f%%（已用 %.0f%% / 时间仅过 %.0f%%），注意控速防 429。", p.Title, over, lw.UsedPct, *lw.ElapsedPct),
				))
			}
			if lw, surplus, ok := model.PoolBurnSurplus(p); ok && lw != nil {
				recs = append(recs, i18n.T(
					lang,
					fmt.Sprintf("🔥 %s has %.0f%% surplus weekly fuel (resets in %s) — great candidate for heavy coding tasks.", p.Title, surplus, lw.ResetInHuman),
					fmt.Sprintf("🔥 %s 周额度富余 %.0f%%（距重置 %s），适合优先安排重度任务把订阅用回本。", p.Title, surplus, lw.ResetInHuman),
				))
			}
		}
	}
	if pulse != nil && pulse.LowCacheAlertCnt > 0 {
		recs = append(recs, i18n.T(
			lang,
			fmt.Sprintf("💸 %d session(s) have <55%% prompt-cache hit rate (~$%.2f extra burn). Check Token Ledger -> Low Cache.", pulse.LowCacheAlertCnt, pulse.PotentialSavedUSD),
			fmt.Sprintf("💸 检测到 %d 个低缓存命中率异常会话（约多烧 $%.2f 等效额度），打开「Token 账本」可一键排查止损。", pulse.LowCacheAlertCnt, pulse.PotentialSavedUSD),
		))
	}
	if len(pools) == 0 {
		recs = append(recs, i18n.T(
			lang,
			"No active AI tools detected yet. Sign in to Claude Code, Codex, Cursor, or Antigravity, or run `vibefuel setup-hooks`.",
			"暂未检测到已登录的 AI 编程工具。登录 Claude Code、Codex、Cursor 或 Antigravity 后将自动点亮油表（可执行 `vibefuel setup-hooks`）。",
		))
	}
	return recs
}

func buildStatusLines(pools []model.PoolCard, metricMode string) (tmuxLine, plainLine string) {
	if len(pools) == 0 {
		return "VibeFuel: idle", "VibeFuel: no active pools"
	}
	var parts []string
	isUsed := strings.EqualFold(metricMode, "used")
	for _, p := range pools {
		if p.MenuKey == "3P" {
			continue
		}
		if p.Status == "pending" {
			parts = append(parts, fmt.Sprintf("%s --", p.MenuKey))
			continue
		}
		val := p.PrimaryPct
		if isUsed {
			val = i18n.ClampPct(100.0 - p.PrimaryPct)
		}
		parts = append(parts, fmt.Sprintf("%s %.0f%%", p.MenuKey, val))
	}
	joined := strings.Join(parts, " · ")
	return joined, joined
}
