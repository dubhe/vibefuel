package model

import (
	"strings"
	"time"
)

type HealthLevel string

const (
	HealthGood    HealthLevel = "good"    // >= 40% remaining
	HealthWarn    HealthLevel = "warn"    // 15% ~ 40% remaining
	HealthCrit    HealthLevel = "crit"    // < 15% remaining
	HealthPending HealthLevel = "pending" // awaiting first passive sync / login
	HealthInfo    HealthLevel = "info"    // informational / secondary pool
)

type WindowBar struct {
	ID           string      `json:"id"`
	Label        string      `json:"label"`
	UsedPct      float64     `json:"used_pct"`
	RemainingPct float64     `json:"remaining_pct"`
	ElapsedPct   *float64    `json:"elapsed_pct,omitempty"`
	ResetsAt     *time.Time  `json:"resets_at,omitempty"`
	ResetInHuman string      `json:"reset_in_human,omitempty"`
	ResetAtLocal string      `json:"reset_at_local,omitempty"`
	AmountText   string      `json:"amount_text,omitempty"`
	SubText      string      `json:"sub_text,omitempty"`
	Primary      bool        `json:"primary"`
	Health       HealthLevel `json:"health"`
}

type PoolCard struct {
	ID           string      `json:"id"`
	Provider     string      `json:"provider"`                // "claude" | "codex" | "cursor" | "antigravity" | "plugin:<id>"
	MenuKey      string      `json:"menu_key"`                // "CC" | "Cdx" | "Cur" | "Agy" | custom short key
	ShortLabel   string      `json:"short_label,omitempty"`   // multi-account tag
	AccountLabel string      `json:"account_label,omitempty"` // masked or local account label
	Title        string      `json:"title"`
	PlanType     string      `json:"plan_type,omitempty"`
	Subtitle     string      `json:"subtitle,omitempty"`
	ModelTarget  string      `json:"model_target,omitempty"`
	Order        int         `json:"order"`
	Status       string      `json:"status"` // "ok" | "pending" | "exhausted" | "rate_limited" | "error"
	StatusText   string      `json:"status_text,omitempty"`
	Health       HealthLevel `json:"health"`
	PrimaryPct   float64     `json:"primary_pct"`
	ShortSummary string      `json:"short_summary"`
	Windows      []WindowBar `json:"windows"`
	Badges       []string    `json:"badges,omitempty"`
	Notes        []string    `json:"notes,omitempty"`
	Error        string      `json:"error,omitempty"`
	UpdatedAt    *time.Time  `json:"updated_at,omitempty"`
	UpdatedHuman string      `json:"updated_human,omitempty"`
	NeedsSetup   bool        `json:"needs_setup,omitempty"`
}

type LedgerTotals struct {
	Turns           int     `json:"turns"`
	Reqs            int     `json:"reqs"`
	UncachedIn      int64   `json:"uncached_in"`
	CacheRead       int64   `json:"cache_read"`
	CacheWrite      int64   `json:"cache_write"`
	Output          int64   `json:"output"`
	Total           int64   `json:"total"`
	CacheHitPct     float64 `json:"cache_hit_pct"`
	CacheUnreported bool    `json:"cache_unreported"`
	ModelDurationMs int64   `json:"model_dur_ms"`
	APIEqUSD        float64 `json:"api_eq_usd"`
}

type LedgerBreakdownRow struct {
	Key    string       `json:"key"`
	Totals LedgerTotals `json:"totals"`
}

type LedgerPeriodBucket struct {
	Period string       `json:"period"`
	Totals LedgerTotals `json:"totals"`
}

type LedgerSessionRow struct {
	ID            string       `json:"id"`
	ParentID      string       `json:"parent_id,omitempty"`
	IsSubagent    bool         `json:"is_subagent,omitempty"`
	Host          string       `json:"host"`
	Provider      string       `json:"provider"`
	Tool          string       `json:"tool"`
	Source        string       `json:"source"`
	Title         string       `json:"title,omitempty"`
	Models        []string     `json:"models,omitempty"`
	StartedAt     string       `json:"started_at"`
	UpdatedAt     string       `json:"updated_at"`
	UpdatedUnix   int64        `json:"updated_unix"`
	LowCacheAlert bool         `json:"low_cache_alert"`
	Totals        LedgerTotals `json:"totals"`
}

type LowCacheAnomaly struct {
	SessionID   string  `json:"session_id"`
	Title       string  `json:"title"`
	Tool        string  `json:"tool"`
	Model       string  `json:"model"`
	Reqs        int     `json:"reqs"`
	CacheHitPct float64 `json:"cache_hit_pct"`
	TotalTokens int64   `json:"total_tokens"`
	WastedUSD   float64 `json:"wasted_usd"`
	Hint        string  `json:"hint"`
}

type LedgerWindowView struct {
	ID               string               `json:"id"`
	Label            string               `json:"label"`
	Totals           LedgerTotals         `json:"totals"`
	ByHost           []LedgerBreakdownRow `json:"by_host,omitempty"`
	ByProvider       []LedgerBreakdownRow `json:"by_provider"`
	ByTool           []LedgerBreakdownRow `json:"by_tool"`
	ByModel          []LedgerBreakdownRow `json:"by_model"`
	SessionCount     int                  `json:"session_count"`
	Sessions         []LedgerSessionRow   `json:"sessions,omitempty"`
	LowCacheSessions []LowCacheAnomaly    `json:"low_cache_sessions,omitempty"`
}

type UsagePulse struct {
	UpdatedLocal      string       `json:"updated_local"`
	Today             LedgerTotals `json:"today"`
	ThisWeek          LedgerTotals `json:"this_week"`
	ThisMonth         LedgerTotals `json:"this_month"`
	LowCacheAlertCnt  int          `json:"low_cache_alert_count"`
	PotentialSavedUSD float64      `json:"potential_saved_usd"`
}

type EntitlementFeature struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Allowed     bool   `json:"allowed"`
	ProTier     bool   `json:"pro_tier"`
	BetaPreview bool   `json:"beta_preview"`
}

type EntitlementStatus struct {
	Policy        string               `json:"policy"` // "open_beta" | "freemium" | "desktop_trial"
	Tier          string               `json:"tier"`   // "beta_pro" | "free" | "trial" | "pro_solo" | "pro_multihost"
	BadgeText     string               `json:"badge_text"`
	DeviceID      string               `json:"device_id,omitempty"`
	MaxDevices    int                  `json:"max_devices,omitempty"`
	TrialDaysLeft int                  `json:"trial_days_left"`
	LicenseMasked string               `json:"license_masked,omitempty"`
	UpgradeURL    string               `json:"upgrade_url,omitempty"`
	Features      []EntitlementFeature `json:"features"`
}

type ArchiveSummary struct {
	VaultDir   string `json:"vault_dir"`
	TotalHosts int    `json:"total_hosts"`
	TotalFiles int    `json:"total_files"`
	TotalBytes int64  `json:"total_bytes"`
	LastSyncAt string `json:"last_sync_at,omitempty"`
}

type Snapshot struct {
	AppName         string            `json:"app_name"`
	Version         string            `json:"version"`
	Language        string            `json:"language"`
	HostLabel       string            `json:"host_label"`
	MetricMode      string            `json:"metric_mode"` // "used" | "remaining"
	MenuBarMode     string            `json:"menubar_mode"`
	GeneratedAt     time.Time         `json:"generated_at"`
	GeneratedLocal  string            `json:"generated_local"`
	Pools           []PoolCard        `json:"pools"`
	Recommendations []string          `json:"recommendations"`
	TmuxLine        string            `json:"tmux_line"`
	PlainLine       string            `json:"plain_line"`
	UsagePulse      *UsagePulse       `json:"usage_pulse,omitempty"`
	Archive         *ArchiveSummary   `json:"archive,omitempty"`
	Entitlement     EntitlementStatus `json:"entitlement"`
}

type LedgerReport struct {
	GeneratedAt    time.Time                   `json:"generated_at"`
	GeneratedLocal string                      `json:"generated_local"`
	Language       string                      `json:"language"`
	HostFilter     string                      `json:"host_filter,omitempty"`
	ProviderFilter string                      `json:"provider_filter,omitempty"`
	SearchQuery    string                      `json:"search_query,omitempty"`
	AvailableHosts []LedgerBreakdownRow        `json:"available_hosts,omitempty"`
	TotalEvents    int                         `json:"total_events"`
	Windows        map[string]LedgerWindowView `json:"windows"`
	Daily          []LedgerPeriodBucket        `json:"daily"`
	Entitlement    EntitlementStatus           `json:"entitlement"`
}

func ClassifyHealth(remainingPct float64) HealthLevel {
	switch {
	case remainingPct < 15:
		return HealthCrit
	case remainingPct < 40:
		return HealthWarn
	default:
		return HealthGood
	}
}

func WinUsedPct(w WindowBar) float64 {
	if w.UsedPct > 0 {
		if w.UsedPct > 100 {
			return 100
		}
		return w.UsedPct
	}
	u := 100.0 - w.RemainingPct
	if u < 0 {
		return 0
	}
	if u > 100 {
		return 100
	}
	return u
}

func isShortBurstWindow(w WindowBar) bool {
	id := strings.ToLower(w.ID)
	if id == "5h" || strings.HasSuffix(id, "-5h") {
		return true
	}
	return strings.Contains(strings.ToLower(w.Label), "5h")
}

func FindLongCycleWindow(wins []WindowBar) *WindowBar {
	for i := range wins {
		id := strings.ToLower(wins[i].ID)
		if id == "7d" || strings.HasSuffix(id, "-7d") {
			return &wins[i]
		}
	}
	for i := range wins {
		if wins[i].Primary && !isShortBurstWindow(wins[i]) {
			return &wins[i]
		}
	}
	for i := range wins {
		if !isShortBurstWindow(wins[i]) {
			return &wins[i]
		}
	}
	return nil
}

// PoolBurnSurplus returns true when a weekly/long-cycle window has >=25% surplus fuel relative to elapsed time
// and no primary burst window is near congestion (>=85% used).
func PoolBurnSurplus(p PoolCard) (*WindowBar, float64, bool) {
	if p.Status != "ok" || p.Provider == "cursor" {
		return nil, 0, false
	}
	for i := range p.Windows {
		if p.Windows[i].Primary && WinUsedPct(p.Windows[i]) >= 85.0 {
			return nil, 0, false
		}
	}
	lw := FindLongCycleWindow(p.Windows)
	if lw == nil || lw.ElapsedPct == nil {
		return nil, 0, false
	}
	used := WinUsedPct(*lw)
	if used >= 80.0 {
		return lw, *lw.ElapsedPct - used, false
	}
	surplus := *lw.ElapsedPct - used
	if surplus < 25.0 {
		return lw, surplus, false
	}
	return lw, surplus, true
}

// PoolOverPaceWarning returns true when usage in a long-cycle window exceeds elapsed time by >=20%.
func PoolOverPaceWarning(p PoolCard) (*WindowBar, float64, bool) {
	if p.Status != "ok" {
		return nil, 0, false
	}
	lw := FindLongCycleWindow(p.Windows)
	if lw == nil || lw.ElapsedPct == nil {
		return nil, 0, false
	}
	used := WinUsedPct(*lw)
	over := used - *lw.ElapsedPct
	if used >= 35.0 && over >= 20.0 {
		return lw, over, true
	}
	return lw, over, false
}
