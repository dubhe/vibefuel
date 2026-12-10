package ledger

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dubhe/vibefuel/internal/config"
	"github.com/dubhe/vibefuel/internal/entitlement"
	"github.com/dubhe/vibefuel/internal/i18n"
	"github.com/dubhe/vibefuel/internal/model"
	"github.com/dubhe/vibefuel/internal/pricing"
)

type FilterOptions struct {
	HostFilter     string
	ProviderFilter string
	SearchQuery    string
	MaxSessions    int
}

type Scanner struct {
	mu          sync.Mutex
	cfg         config.AppConfig
	pricingCat  *pricing.Catalog
	claudeCache map[string]claudeCachedFile
	codexCache  map[string]codexCachedFile
	agyCache    map[string]agyCachedFile
}

func NewScanner(cfg config.AppConfig, cat *pricing.Catalog) *Scanner {
	if cat == nil {
		cat = pricing.LoadCatalog(cfg.Pricing.OverrideFile)
	}
	return &Scanner{
		cfg:         cfg,
		pricingCat:  cat,
		claudeCache: make(map[string]claudeCachedFile),
		codexCache:  make(map[string]codexCachedFile),
		agyCache:    make(map[string]agyCachedFile),
	}
}

func (s *Scanner) UpdateConfig(cfg config.AppConfig) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg = cfg
	s.pricingCat = pricing.LoadCatalog(cfg.Pricing.OverrideFile)
}

func (s *Scanner) CollectLocalEvents(ctx context.Context, loc *time.Location) []RawEvent {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.collectAllLocked(ctx, loc, false, false)
}

func (s *Scanner) ExportLocalPeerBundle(ctx context.Context, outPath string) error {
	loc := i18n.ResolveTimezone(s.cfg.General.Timezone)
	evs := s.CollectLocalEvents(ctx, loc)
	bundle := PeerExportBundle{
		Host:      s.cfg.General.HostLabel,
		UpdatedAt: time.Now().UTC(),
		Events:    evs,
	}
	b, err := json.Marshal(bundle)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o700); err != nil {
		return err
	}
	tmp := outPath + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, outPath)
}

func (s *Scanner) collectAllLocked(ctx context.Context, loc *time.Location, includeExternal bool, includePeers bool) []RawEvent {
	host := s.cfg.General.HostLabel
	if host == "" {
		host = "local"
	}
	var all []RawEvent
	if config.IsEnabledSetting(s.cfg.Providers.Claude.Enabled) {
		all = append(all, s.scanClaudeEvents(host, loc)...)
	}
	if config.IsEnabledSetting(s.cfg.Providers.Codex.Enabled) {
		all = append(all, s.scanCodexEvents(host, loc)...)
	}
	if config.IsEnabledSetting(s.cfg.Providers.Cursor.Enabled) {
		all = append(all, s.scanCursorEvents(host, loc)...)
	}
	if config.IsEnabledSetting(s.cfg.Providers.Antigravity.Enabled) {
		all = append(all, s.scanAntigravityEvents(host, loc)...)
	}
	if includeExternal {
		all = append(all, s.scanExternalAndPeerEvents(ctx, host, loc, includePeers)...)
	}
	return all
}

func (s *Scanner) BuildReport(ctx context.Context, now time.Time, opts FilterOptions) model.LedgerReport {
	s.mu.Lock()
	cfg := s.cfg
	cat := s.pricingCat
	loc := i18n.ResolveTimezone(cfg.General.Timezone)
	lang := i18n.ResolveLang(cfg.General.Language)
	s.mu.Unlock()
	rtState := config.LoadOrInitRuntimeState(cfg.CacheDir)
	entGate := entitlement.NewGate(entitlement.Config{
		Policy:        cfg.Entitlement.Policy,
		LicenseKey:    cfg.Entitlement.LicenseKey,
		ConfigDir:     filepath.Dir(cfg.ConfigPath),
		FirstRunUnix:  rtState.FirstRunUnix,
		UpgradeURL:    cfg.Entitlement.UpgradeURL,
		ActivationURL: cfg.Entitlement.ActivationURL,
	})
	allowMultiHost := entGate.IsFeatureAllowed(entitlement.FeatureMultiHostSync, now)
	allowCacheDiag := entGate.IsFeatureAllowed(entitlement.FeatureCacheDiagnostics, now)

	s.mu.Lock()
	allEvents := s.collectAllLocked(ctx, loc, true, allowMultiHost)
	s.mu.Unlock()

	if opts.MaxSessions <= 0 {
		opts.MaxSessions = 100
	}
	entStatus := entGate.Evaluate(now, lang)

	hostAcc := make(map[string]*totalsAcc)
	var filtered []RawEvent
	hf := strings.ToLower(strings.TrimSpace(opts.HostFilter))
	pf := strings.ToLower(strings.TrimSpace(opts.ProviderFilter))
	sq := strings.ToLower(strings.TrimSpace(opts.SearchQuery))

	for _, ev := range allEvents {
		usd := ev.ExplicitUSD
		if usd <= 0 {
			usd = cat.EstimateUSD(ev.Model, ev.UncachedIn, ev.Output, ev.CacheRead, ev.CacheWrite)
		}
		ev.ExplicitUSD = usd
		addEventToMap(hostAcc, ev.Host, ev)

		if hf != "" && hf != "all" && strings.ToLower(ev.Host) != hf {
			continue
		}
		if pf != "" && pf != "all" && strings.ToLower(ev.Provider) != pf {
			continue
		}
		if sq != "" {
			hay := strings.ToLower(ev.SessionTitle + " " + ev.Model + " " + ev.Tool + " " + ev.SessionID)
			if !strings.Contains(hay, sq) {
				continue
			}
		}
		filtered = append(filtered, ev)
	}

	nowLocal := now.In(loc)
	todayStart := time.Date(nowLocal.Year(), nowLocal.Month(), nowLocal.Day(), 0, 0, 0, 0, loc)
	weekStart := todayStart.AddDate(0, 0, -6)
	monthStart := time.Date(nowLocal.Year(), nowLocal.Month(), 1, 0, 0, 0, 0, loc)

	var evToday, evWeek, evMonth []RawEvent
	dailyAcc := make(map[string]*totalsAcc, 16)
	dailyCutoff := todayStart.AddDate(0, 0, -13)

	for _, ev := range filtered {
		t := ev.Timestamp.In(loc)
		if !t.Before(todayStart) {
			evToday = append(evToday, ev)
		}
		if !t.Before(weekStart) {
			evWeek = append(evWeek, ev)
		}
		if !t.Before(monthStart) {
			evMonth = append(evMonth, ev)
		}
		if !t.Before(dailyCutoff) {
			dayKey := t.Format("2006-01-02")
			addEventToMap(dailyAcc, dayKey, ev)
		}
	}

	windows := map[string]model.LedgerWindowView{
		"today": buildWindowView("today", i18n.T(lang, "Today", "今日"), evToday, cat, loc, lang, opts.MaxSessions, allowCacheDiag),
		"week":  buildWindowView("week", i18n.T(lang, "Last 7 Days", "近 7 天"), evWeek, cat, loc, lang, opts.MaxSessions, allowCacheDiag),
		"month": buildWindowView("month", i18n.T(lang, "This Month", "本月"), evMonth, cat, loc, lang, opts.MaxSessions, allowCacheDiag),
		"all":   buildWindowView("all", i18n.T(lang, "All Time", "全量"), filtered, cat, loc, lang, opts.MaxSessions, allowCacheDiag),
	}

	var daily []model.LedgerPeriodBucket
	for d := 13; d >= 0; d-- {
		day := todayStart.AddDate(0, 0, -d).Format("2006-01-02")
		var tot model.LedgerTotals
		if acc, ok := dailyAcc[day]; ok {
			tot = acc.finalize()
		}
		daily = append(daily, model.LedgerPeriodBucket{
			Period: day,
			Totals: tot,
		})
	}

	return model.LedgerReport{
		GeneratedAt:    now.UTC(),
		GeneratedLocal: nowLocal.Format("2006-01-02 15:04:05"),
		Language:       string(lang),
		HostFilter:     opts.HostFilter,
		ProviderFilter: opts.ProviderFilter,
		SearchQuery:    opts.SearchQuery,
		AvailableHosts: accMapToSortedRows(hostAcc),
		TotalEvents:    len(filtered),
		Windows:        windows,
		Daily:          daily,
		Entitlement:    entStatus,
	}
}

func (s *Scanner) BuildUsagePulse(ctx context.Context, now time.Time) *model.UsagePulse {
	rep := s.BuildReport(ctx, now, FilterOptions{MaxSessions: 40})
	todayWin := rep.Windows["today"]
	weekWin := rep.Windows["week"]
	monthWin := rep.Windows["month"]

	var saved float64
	for _, lc := range weekWin.LowCacheSessions {
		saved += lc.WastedUSD
	}
	return &model.UsagePulse{
		UpdatedLocal:      rep.GeneratedLocal,
		Today:             todayWin.Totals,
		ThisWeek:          weekWin.Totals,
		ThisMonth:         monthWin.Totals,
		LowCacheAlertCnt:  len(weekWin.LowCacheSessions),
		PotentialSavedUSD: math.Round(saved*100) / 100,
	}
}

type totalsAcc struct {
	turns      int
	reqs       int
	uncachedIn int64
	cacheRead  int64
	cacheWrite int64
	output     int64
	durMs      int64
	usd        float64
}

func (a *totalsAcc) add(ev RawEvent) {
	a.turns += ev.Turns
	a.reqs += ev.Reqs
	a.uncachedIn += ev.UncachedIn
	a.cacheRead += ev.CacheRead
	a.cacheWrite += ev.CacheWrite
	a.output += ev.Output
	a.durMs += ev.DurationMs
	a.usd += ev.ExplicitUSD
}

func (a *totalsAcc) finalize() model.LedgerTotals {
	total := a.uncachedIn + a.cacheRead + a.cacheWrite + a.output
	promptIn := a.uncachedIn + a.cacheRead
	hitPct := 0.0
	unreported := false
	if promptIn > 0 {
		hitPct = math.Round((float64(a.cacheRead)/float64(promptIn))*1000) / 10
	} else if total > 0 {
		unreported = true
	}
	return model.LedgerTotals{
		Turns:           a.turns,
		Reqs:            a.reqs,
		UncachedIn:      a.uncachedIn,
		CacheRead:       a.cacheRead,
		CacheWrite:      a.cacheWrite,
		Output:          a.output,
		Total:           total,
		CacheHitPct:     hitPct,
		CacheUnreported: unreported,
		ModelDurationMs: a.durMs,
		APIEqUSD:        math.Round(a.usd*100) / 100,
	}
}

func addEventToMap(m map[string]*totalsAcc, key string, ev RawEvent) {
	if key == "" {
		key = "unknown"
	}
	acc, ok := m[key]
	if !ok {
		acc = &totalsAcc{}
		m[key] = acc
	}
	acc.add(ev)
}

func accMapToSortedRows(m map[string]*totalsAcc) []model.LedgerBreakdownRow {
	rows := make([]model.LedgerBreakdownRow, 0, len(m))
	for k, acc := range m {
		rows = append(rows, model.LedgerBreakdownRow{
			Key:    k,
			Totals: acc.finalize(),
		})
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Totals.APIEqUSD != rows[j].Totals.APIEqUSD {
			return rows[i].Totals.APIEqUSD > rows[j].Totals.APIEqUSD
		}
		return rows[i].Totals.Total > rows[j].Totals.Total
	})
	return rows
}

func buildWindowView(id, label string, events []RawEvent, cat *pricing.Catalog, loc *time.Location, lang i18n.Lang, maxSessions int, allowCacheDiag bool) model.LedgerWindowView {
	var totalAcc totalsAcc
	byHost := make(map[string]*totalsAcc)
	byProvider := make(map[string]*totalsAcc)
	byTool := make(map[string]*totalsAcc)
	byModel := make(map[string]*totalsAcc)

	type sessAgg struct {
		id       string
		parentID string
		isSub    bool
		host     string
		provider string
		tool     string
		source   string
		title    string
		models   map[string]bool
		firstTs  time.Time
		lastTs   time.Time
		acc      totalsAcc
	}
	sessionsMap := make(map[string]*sessAgg)

	for _, ev := range events {
		totalAcc.add(ev)
		addEventToMap(byHost, ev.Host, ev)
		addEventToMap(byProvider, ev.Provider, ev)
		addEventToMap(byTool, ev.Tool, ev)
		addEventToMap(byModel, ev.Model, ev)

		key := ev.Host + "|" + ev.SessionID
		sa, ok := sessionsMap[key]
		if !ok {
			sa = &sessAgg{
				id:       ev.SessionID,
				parentID: ev.ParentSessionID,
				isSub:    ev.IsSubagent,
				host:     ev.Host,
				provider: ev.Provider,
				tool:     ev.Tool,
				source:   ev.Source,
				title:    ev.SessionTitle,
				models:   make(map[string]bool),
				firstTs:  ev.Timestamp,
				lastTs:   ev.Timestamp,
			}
			sessionsMap[key] = sa
		}
		if sa.title == "" && ev.SessionTitle != "" {
			sa.title = ev.SessionTitle
		}
		if ev.Model != "" {
			sa.models[ev.Model] = true
		}
		if ev.Timestamp.Before(sa.firstTs) {
			sa.firstTs = ev.Timestamp
		}
		if ev.Timestamp.After(sa.lastTs) {
			sa.lastTs = ev.Timestamp
		}
		sa.acc.add(ev)
	}

	sessions := make([]model.LedgerSessionRow, 0, len(sessionsMap))
	var anomalies []model.LowCacheAnomaly

	for _, sa := range sessionsMap {
		tot := sa.acc.finalize()
		var mods []string
		for m := range sa.models {
			mods = append(mods, m)
		}
		sort.Strings(mods)
		primaryModel := "claude-sonnet-4-6"
		if len(mods) > 0 {
			primaryModel = mods[0]
		}
		title := sa.title
		if title == "" {
			title = sa.id
		}

		promptTok := tot.UncachedIn + tot.CacheRead
		lowCache := allowCacheDiag && tot.Reqs >= 3 && promptTok >= 15_000 && !tot.CacheUnreported && tot.CacheHitPct < 55.0
		if lowCache {
			wasted := cat.EstimateCacheWasteUSD(primaryModel, tot.UncachedIn, tot.CacheRead)
			anomalies = append(anomalies, model.LowCacheAnomaly{
				SessionID:   sa.id,
				Title:       title,
				Tool:        sa.tool,
				Model:       primaryModel,
				Reqs:        tot.Reqs,
				CacheHitPct: tot.CacheHitPct,
				TotalTokens: tot.Total,
				WastedUSD:   wasted,
				Hint: i18n.T(
					lang,
					"Cache hit <55% over multi-turn dialogue. Run /compact or start a fresh thread to stop 5x quota drain.",
					"多轮会话缓存命中率低于 55%，建议执行 /compact 或开启新对话，立省约 5 倍额度消耗。",
				),
			})
		}

		sessions = append(sessions, model.LedgerSessionRow{
			ID:            sa.id,
			ParentID:      sa.parentID,
			IsSubagent:    sa.isSub,
			Host:          sa.host,
			Provider:      sa.provider,
			Tool:          sa.tool,
			Source:        sa.source,
			Title:         title,
			Models:        mods,
			StartedAt:     sa.firstTs.In(loc).Format("01-02 15:04"),
			UpdatedAt:     sa.lastTs.In(loc).Format("01-02 15:04"),
			UpdatedUnix:   sa.lastTs.Unix(),
			LowCacheAlert: lowCache,
			Totals:        tot,
		})
	}

	sort.Slice(sessions, func(i, j int) bool {
		if sessions[i].Totals.APIEqUSD != sessions[j].Totals.APIEqUSD {
			return sessions[i].Totals.APIEqUSD > sessions[j].Totals.APIEqUSD
		}
		return sessions[i].UpdatedUnix > sessions[j].UpdatedUnix
	})
	sort.Slice(anomalies, func(i, j int) bool {
		if anomalies[i].WastedUSD != anomalies[j].WastedUSD {
			return anomalies[i].WastedUSD > anomalies[j].WastedUSD
		}
		return anomalies[i].TotalTokens > anomalies[j].TotalTokens
	})

	totalSessCount := len(sessions)
	if len(sessions) > maxSessions {
		sessions = sessions[:maxSessions]
	}
	if len(anomalies) > 12 {
		anomalies = anomalies[:12]
	}

	return model.LedgerWindowView{
		ID:               id,
		Label:            label,
		Totals:           totalAcc.finalize(),
		ByHost:           accMapToSortedRows(byHost),
		ByProvider:       accMapToSortedRows(byProvider),
		ByTool:           accMapToSortedRows(byTool),
		ByModel:          accMapToSortedRows(byModel),
		SessionCount:     totalSessCount,
		Sessions:         sessions,
		LowCacheSessions: anomalies,
	}
}
