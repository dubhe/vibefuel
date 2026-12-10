package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dubhe/vibefuel/internal/config"
	"github.com/dubhe/vibefuel/internal/i18n"
	"github.com/dubhe/vibefuel/internal/model"
)

// PluginLedgerEvent is the JSONL line contract emitted by `<plugin> --action events --since <unix>`.
type PluginLedgerEvent struct {
	TimestampUnix int64   `json:"ts"`
	SessionID     string  `json:"session_id"`
	Title         string  `json:"title,omitempty"`
	Model         string  `json:"model"`
	Tool          string  `json:"tool,omitempty"`
	Source        string  `json:"source,omitempty"`
	InputTokens   int64   `json:"input_tokens"`
	CacheRead     int64   `json:"cache_read"`
	CacheWrite    int64   `json:"cache_write"`
	OutputTokens  int64   `json:"output_tokens"`
	CostUSD       float64 `json:"cost_usd,omitempty"`
}

type ExternalPluginProvider struct {
	Cfg config.ExternalProviderConfig

	mu         sync.Mutex
	cached     []model.PoolCard
	lastPollAt time.Time
}

func NewExternalPluginProvider(cfg config.ExternalProviderConfig) *ExternalPluginProvider {
	return &ExternalPluginProvider{Cfg: cfg}
}

func (e *ExternalPluginProvider) ID() string {
	return "plugin:" + e.Cfg.ID
}

func (e *ExternalPluginProvider) Fetch(ctx context.Context, now time.Time, env RuntimeEnv) ([]model.PoolCard, error) {
	if len(e.Cfg.Command) == 0 {
		return nil, nil
	}
	interval := time.Duration(e.Cfg.IntervalSec) * time.Second
	if interval < 5*time.Second {
		interval = 30 * time.Second
	}

	e.mu.Lock()
	if len(e.cached) > 0 && !e.lastPollAt.IsZero() && now.Sub(e.lastPollAt) < interval {
		cp := make([]model.PoolCard, len(e.cached))
		copy(cp, e.cached)
		e.mu.Unlock()
		return cp, nil
	}
	e.mu.Unlock()

	pCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	args := append([]string{}, e.Cfg.Command[1:]...)
	args = append(args, "--action", "quota")
	cmd := exec.CommandContext(pCtx, e.Cfg.Command[0], args...)
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("plugin %s quota failed: %w", e.Cfg.ID, err)
	}

	cards, err := parsePluginQuotaOutput(out, e.Cfg, now, env)
	if err != nil {
		return nil, err
	}

	e.mu.Lock()
	e.cached = cards
	e.lastPollAt = now
	e.mu.Unlock()
	return cards, nil
}

func parsePluginQuotaOutput(raw []byte, cfg config.ExternalProviderConfig, now time.Time, env RuntimeEnv) ([]model.PoolCard, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil, nil
	}
	var cards []model.PoolCard
	if trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &cards); err != nil {
			return nil, err
		}
	} else {
		var single model.PoolCard
		if err := json.Unmarshal(trimmed, &single); err != nil {
			return nil, err
		}
		cards = []model.PoolCard{single}
	}

	menuKey := strings.TrimSpace(cfg.MenuKey)
	if menuKey == "" {
		up := strings.ToUpper(cfg.ID)
		if len(up) > 3 {
			up = up[:3]
		}
		menuKey = up
	}

	for i := range cards {
		c := &cards[i]
		if c.ID == "" {
			c.ID = fmt.Sprintf("plugin-%s-%d", SafeSlug(cfg.ID), i)
		}
		c.Provider = "plugin:" + cfg.ID
		if c.MenuKey == "" {
			c.MenuKey = menuKey
		}
		if c.Title == "" {
			if cfg.Title != "" {
				c.Title = cfg.Title
			} else {
				c.Title = cfg.ID
			}
		}
		if c.Status == "" {
			c.Status = "ok"
		}
		minRem := 100.0
		for wi := range c.Windows {
			w := &c.Windows[wi]
			w.UsedPct = i18n.ClampPct(w.UsedPct)
			if w.RemainingPct <= 0 && w.UsedPct < 100 {
				w.RemainingPct = i18n.ClampPct(100.0 - w.UsedPct)
			} else {
				w.RemainingPct = i18n.ClampPct(w.RemainingPct)
			}
			w.Health = model.ClassifyHealth(w.RemainingPct)
			if w.ResetsAt != nil {
				inStr, localStr := i18n.FormatReset(w.ResetsAt, now, env.Loc, env.Lang)
				w.ResetInHuman = inStr
				w.ResetAtLocal = localStr
				if w.ElapsedPct == nil {
					w.ElapsedPct = i18n.CalcWindowElapsedPct(w.ID, w.Label, w.ResetsAt, now, env.Loc)
				}
			}
			if w.RemainingPct < minRem {
				minRem = w.RemainingPct
			}
		}
		if len(c.Windows) > 0 {
			c.PrimaryPct = minRem
			c.Health = model.ClassifyHealth(minRem)
			if c.ShortSummary == "" {
				c.ShortSummary = fmt.Sprintf("%.0f%%", minRem)
			}
		}
		if c.UpdatedAt == nil {
			c.UpdatedAt = &now
		}
		c.UpdatedHuman = c.UpdatedAt.In(env.Loc).Format("15:04:05")
	}
	return cards, nil
}

func FetchExternalPluginEvents(ctx context.Context, cfg config.ExternalProviderConfig, sinceUnix int64) ([]PluginLedgerEvent, error) {
	if len(cfg.Command) == 0 {
		return nil, nil
	}
	pCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()

	args := append([]string{}, cfg.Command[1:]...)
	args = append(args, "--action", "events", "--since", strconv.FormatInt(sinceUnix, 10))
	cmd := exec.CommandContext(pCtx, cfg.Command[0], args...)
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}

	var events []PluginLedgerEvent
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 64*1024), 2*1024*1024)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 || line[0] != '{' {
			continue
		}
		var ev PluginLedgerEvent
		if json.Unmarshal(line, &ev) == nil && (ev.InputTokens+ev.CacheRead+ev.CacheWrite+ev.OutputTokens > 0 || ev.CostUSD > 0) {
			events = append(events, ev)
		}
	}
	return events, nil
}
