package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dubhe/vibefuel/internal/config"
	"github.com/dubhe/vibefuel/internal/i18n"
	"github.com/dubhe/vibefuel/internal/model"
)

type AntigravityProvider struct {
	BinPath     string
	ExplicitBin bool

	mu         sync.Mutex
	cachedCard *model.PoolCard
	lastPollAt time.Time
}

func NewAntigravityProvider(binPath string) *AntigravityProvider {
	explicit := strings.TrimSpace(binPath) != ""
	resolved := config.ResolveExecutable(binPath, []string{"agy"}, []string{
		"/Applications/Antigravity.app/Contents/Resources/app/bin/agy",
	})
	return &AntigravityProvider{BinPath: resolved, ExplicitBin: explicit}
}

func (a *AntigravityProvider) ID() string { return "antigravity" }

func hasLocalAntigravityProfile() bool {
	home := config.ResolveHomeDir()
	matches, _ := filepath.Glob(filepath.Join(home, ".gemini", "antigravity*"))
	for _, m := range matches {
		if st, err := os.Stat(m); err == nil && st.IsDir() {
			return true
		}
	}
	return false
}

func (a *AntigravityProvider) Available(cacheDir string) bool {
	if cacheDir != "" {
		if st, err := os.Stat(filepath.Join(cacheDir, "agy-live-stdin.json")); err == nil && st.Size() > 0 {
			return true
		}
	}
	if strings.TrimSpace(a.BinPath) == "" {
		return false
	}
	if st, err := os.Stat(a.BinPath); err != nil || st.IsDir() {
		return false
	}
	if a.ExplicitBin {
		return true
	}
	return hasLocalAntigravityProfile()
}

type agyUsageEnvelope struct {
	Status  string `json:"status"`
	Command struct {
		Name string `json:"name"`
		Data struct {
			Groups []struct {
				Name        string `json:"name"`
				Description string `json:"description"`
				Buckets     []struct {
					ID                string  `json:"id"`
					Name              string  `json:"name"`
					Window            string  `json:"window"`
					RemainingFraction float64 `json:"remaining_fraction"`
					ResetTime         string  `json:"reset_time"`
				} `json:"buckets"`
			} `json:"groups"`
		} `json:"data"`
	} `json:"command"`
}

var agyUsageTextRe = regexp.MustCompile(`(?i)^\s*(Gemini Models|Claude and GPT models|Other Models)\s+(Weekly Limit Remaining|Five Hour Limit Remaining)\s+([0-9]+(?:\.[0-9]+)?)%\s*(.*)$`)

func (a *AntigravityProvider) Fetch(ctx context.Context, now time.Time, env RuntimeEnv) ([]model.PoolCard, error) {
	if !a.Available(env.CacheDir) {
		return nil, nil
	}

	// 1. Check fresh passive statusLine cache first (<2 min old)
	livePath := filepath.Join(env.CacheDir, "agy-live-stdin.json")
	if st, err := os.Stat(livePath); err == nil && st.Size() > 0 && now.Sub(st.ModTime()) <= 2*time.Minute {
		if raw, rerr := os.ReadFile(livePath); rerr == nil {
			if cards, perr := ParseAgyLiveStdin(raw, st.ModTime(), now, env); perr == nil && len(cards) > 0 {
				return cards, nil
			}
		}
	}

	// 2. Throttle CLI invocation to every 90s (in-memory + disk cache for fast CLI / --tmux calls)
	diskCachePath := filepath.Join(env.CacheDir, "agy-quota-cache.json")
	a.mu.Lock()
	if a.cachedCard != nil && !a.lastPollAt.IsZero() && now.Sub(a.lastPollAt) < 90*time.Second {
		cp := *a.cachedCard
		a.mu.Unlock()
		return splitAgyCards(cp, env), nil
	}
	a.mu.Unlock()

	if env.CacheDir != "" {
		if st, err := os.Stat(diskCachePath); err == nil && st.Size() > 0 && now.Sub(st.ModTime()) < 90*time.Second {
			if raw, rerr := os.ReadFile(diskCachePath); rerr == nil {
				var cached model.PoolCard
				if json.Unmarshal(raw, &cached) == nil && len(cached.Windows) > 0 {
					return splitAgyCards(cached, env), nil
				}
			}
		}
	}

	if strings.TrimSpace(a.BinPath) == "" {
		return nil, nil
	}

	card, err := a.execUsageCLI(ctx, now, env)
	if err != nil {
		a.mu.Lock()
		if a.cachedCard != nil {
			cp := *a.cachedCard
			a.mu.Unlock()
			return splitAgyCards(cp, env), nil
		}
		a.mu.Unlock()
		return nil, nil
	}

	a.mu.Lock()
	a.cachedCard = &card
	a.lastPollAt = now
	a.mu.Unlock()

	if env.CacheDir != "" {
		_ = os.MkdirAll(env.CacheDir, 0o700)
		if b, merr := json.Marshal(card); merr == nil {
			_ = os.WriteFile(diskCachePath+".tmp", b, 0o600)
			_ = os.Rename(diskCachePath+".tmp", diskCachePath)
		}
	}

	return splitAgyCards(card, env), nil
}

func (a *AntigravityProvider) execUsageCLI(ctx context.Context, now time.Time, env RuntimeEnv) (model.PoolCard, error) {
	uCtx, uCancel := context.WithTimeout(ctx, 10*time.Second)
	out, err := exec.CommandContext(uCtx, a.BinPath, "usage", "--json").Output()
	timedOut := uCtx.Err() != nil
	uCancel()
	if len(out) > 0 {
		if card, perr := ParseAgyUsageJSON(out, now, env); perr == nil {
			return card, nil
		}
		if card, terr := ParseAgyUsageText(out, now, env); terr == nil {
			return card, nil
		}
	}
	if timedOut {
		return model.PoolCard{}, fmt.Errorf("agy usage timed out")
	}

	fCtx, fCancel := context.WithTimeout(ctx, 15*time.Second)
	defer fCancel()
	fout, ferr := exec.CommandContext(fCtx, a.BinPath, "-p", "/usage", "--output-format", "json").Output()
	if len(fout) == 0 {
		if err != nil {
			return model.PoolCard{}, err
		}
		return model.PoolCard{}, ferr
	}
	if card, perr := ParseAgyUsageJSON(fout, now, env); perr == nil {
		return card, nil
	}
	return ParseAgyUsageText(fout, now, env)
}

func ParseAgyUsageText(raw []byte, now time.Time, env RuntimeEnv) (model.PoolCard, error) {
	type bucket struct {
		ID                string  `json:"id"`
		Name              string  `json:"name"`
		Window            string  `json:"window"`
		RemainingFraction float64 `json:"remaining_fraction"`
		ResetTime         string  `json:"reset_time"`
	}
	var gemBuckets, otherBuckets []bucket
	for _, line := range strings.Split(string(raw), "\n") {
		m := agyUsageTextRe.FindStringSubmatch(strings.TrimSpace(line))
		if len(m) != 5 {
			continue
		}
		pct, err := strconv.ParseFloat(m[3], 64)
		if err != nil {
			continue
		}
		remFrac := i18n.ClampPct(pct) / 100.0
		isGem := strings.Contains(strings.ToLower(m[1]), "gemini")
		winKind := "5h"
		if strings.Contains(strings.ToLower(m[2]), "weekly") {
			winKind = "weekly"
		}
		resetISO := parseAgyResetSpec(m[4], env.Loc)
		prefix := "3p"
		if isGem {
			prefix = "gemini"
		}
		b := bucket{
			ID:                prefix + "-" + winKind,
			Name:              m[2],
			Window:            winKind,
			RemainingFraction: remFrac,
			ResetTime:         resetISO,
		}
		if isGem {
			gemBuckets = append(gemBuckets, b)
		} else {
			otherBuckets = append(otherBuckets, b)
		}
	}
	if len(gemBuckets) == 0 && len(otherBuckets) == 0 {
		return model.PoolCard{}, fmt.Errorf("no recognizable Antigravity usage lines")
	}
	type group struct {
		Name    string   `json:"name"`
		Buckets []bucket `json:"buckets"`
	}
	var wrapper struct {
		Command struct {
			Data struct {
				Groups []group `json:"groups"`
			} `json:"data"`
		} `json:"command"`
	}
	if len(gemBuckets) > 0 {
		wrapper.Command.Data.Groups = append(wrapper.Command.Data.Groups, group{Name: "Gemini Models", Buckets: gemBuckets})
	}
	if len(otherBuckets) > 0 {
		wrapper.Command.Data.Groups = append(wrapper.Command.Data.Groups, group{Name: "Other Models", Buckets: otherBuckets})
	}
	synth, err := json.Marshal(wrapper)
	if err != nil {
		return model.PoolCard{}, err
	}
	return ParseAgyUsageJSON(synth, now, env)
}

func parseAgyResetSpec(raw string, fallbackLoc *time.Location) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if t := i18n.ParseAnyTime(s); t != nil {
		return t.UTC().Format(time.RFC3339)
	}
	if fallbackLoc == nil {
		fallbackLoc = time.Local
	}
	if idx := strings.LastIndexByte(s, ' '); idx > 0 {
		tzToken := strings.TrimSpace(s[idx+1:])
		base := strings.TrimSpace(s[:idx])
		loc := fallbackLoc
		if loaded, err := time.LoadLocation(tzToken); err == nil {
			loc = loaded
		}
		for _, layout := range []string{"2006-01-02 15:04:05", "2006-01-02 15:04"} {
			if t, perr := time.ParseInLocation(layout, base, loc); perr == nil {
				return t.UTC().Format(time.RFC3339)
			}
		}
	}
	return ""
}

func ParseAgyUsageJSON(raw []byte, now time.Time, env RuntimeEnv) (model.PoolCard, error) {
	payload := ExtractJSONObject(raw)
	var doc agyUsageEnvelope
	if err := json.Unmarshal(payload, &doc); err != nil {
		return model.PoolCard{}, err
	}

	card := model.PoolCard{
		ID:           "google-antigravity",
		Provider:     "antigravity",
		MenuKey:      "Agy",
		ShortLabel:   "Agy",
		Title:        "Google AI / Antigravity",
		Subtitle:     i18n.T(env.Lang, "Antigravity CLI · Gemini & Partner Model Pools", "Antigravity 本地 CLI · Gemini 与三方模型双池"),
		ModelTarget:  "Gemini Pro / Flash",
		Status:       "ok",
		UpdatedAt:    &now,
		UpdatedHuman: now.In(env.Loc).Format("15:04:05"),
	}

	var fiveH, weekly, threeP5H, threeP7D *model.WindowBar
	for _, g := range doc.Command.Data.Groups {
		isGemini := strings.Contains(strings.ToLower(g.Name), "gemini")
		for _, b := range g.Buckets {
			rem := i18n.ClampPct(b.RemainingFraction * 100.0)
			used := i18n.ClampPct(100.0 - rem)
			rt := i18n.ParseAnyTime(b.ResetTime)
			if used <= 0.05 && rt != nil && !rt.After(now) {
				rt = nil
			}
			inStr, localStr := i18n.FormatReset(rt, now, env.Loc, env.Lang)

			if isGemini {
				switch strings.ToLower(b.Window) {
				case "5h":
					lbl := i18n.T(env.Lang, "Gemini 5h Window", "Gemini 5h 窗口")
					bar := model.WindowBar{
						ID:           "agy-gemini-5h",
						Label:        lbl,
						UsedPct:      used,
						RemainingPct: rem,
						ElapsedPct:   i18n.CalcWindowElapsedPct("agy-gemini-5h", "5h", rt, now, env.Loc),
						ResetsAt:     rt,
						ResetInHuman: inStr,
						ResetAtLocal: localStr,
						AmountText:   fmt.Sprintf("%s %.0f%%", i18n.T(env.Lang, "Left", "剩余"), rem),
						Primary:      true,
						Health:       model.ClassifyHealth(rem),
					}
					fiveH = &bar
				case "weekly":
					lbl := i18n.T(env.Lang, "Gemini 7d Weekly", "Gemini 7d 周窗口")
					bar := model.WindowBar{
						ID:           "agy-gemini-7d",
						Label:        lbl,
						UsedPct:      used,
						RemainingPct: rem,
						ElapsedPct:   i18n.CalcWindowElapsedPct("agy-gemini-7d", "7d", rt, now, env.Loc),
						ResetsAt:     rt,
						ResetInHuman: inStr,
						ResetAtLocal: localStr,
						AmountText:   fmt.Sprintf("%s %.0f%%", i18n.T(env.Lang, "Left", "剩余"), rem),
						Primary:      true,
						Health:       model.ClassifyHealth(rem),
					}
					weekly = &bar
				}
			} else {
				switch strings.ToLower(b.Window) {
				case "5h":
					lbl := i18n.T(env.Lang, "Partner Models (Claude/GPT) 5h", "三方模型池 (Claude/GPT) 5h")
					bar := model.WindowBar{
						ID:           "agy-3p-5h",
						Label:        lbl,
						UsedPct:      used,
						RemainingPct: rem,
						ElapsedPct:   i18n.CalcWindowElapsedPct("agy-3p-5h", "5h", rt, now, env.Loc),
						ResetsAt:     rt,
						ResetInHuman: inStr,
						ResetAtLocal: localStr,
						AmountText:   fmt.Sprintf("%s %.0f%%", i18n.T(env.Lang, "Left", "剩余"), rem),
						Primary:      false,
						Health:       model.ClassifyHealth(rem),
					}
					threeP5H = &bar
				case "weekly":
					lbl := i18n.T(env.Lang, "Partner Models (Claude/GPT) 7d", "三方模型池 (Claude/GPT) 7d")
					bar := model.WindowBar{
						ID:           "agy-3p-7d",
						Label:        lbl,
						UsedPct:      used,
						RemainingPct: rem,
						ElapsedPct:   i18n.CalcWindowElapsedPct("agy-3p-7d", "7d", rt, now, env.Loc),
						ResetsAt:     rt,
						ResetInHuman: inStr,
						ResetAtLocal: localStr,
						AmountText:   fmt.Sprintf("%s %.0f%%", i18n.T(env.Lang, "Left", "剩余"), rem),
						Primary:      false,
						Health:       model.ClassifyHealth(rem),
					}
					threeP7D = &bar
				}
			}
		}
	}

	minRem := 100.0
	for _, b := range []*model.WindowBar{fiveH, weekly} {
		if b != nil {
			card.Windows = append(card.Windows, *b)
			if b.RemainingPct < minRem {
				minRem = b.RemainingPct
			}
		}
	}
	for _, b := range []*model.WindowBar{threeP5H, threeP7D} {
		if b != nil {
			card.Windows = append(card.Windows, *b)
		}
	}
	if len(card.Windows) == 0 {
		return model.PoolCard{}, fmt.Errorf("empty Antigravity quota buckets")
	}
	card.PrimaryPct = minRem
	card.Health = model.ClassifyHealth(minRem)
	if fiveH != nil && weekly != nil {
		card.StatusText = fmt.Sprintf("5h %.0f%% · 7d %.0f%%", fiveH.RemainingPct, weekly.RemainingPct)
		card.ShortSummary = fmt.Sprintf("%.0f/%.0f%%", fiveH.RemainingPct, weekly.RemainingPct)
	} else {
		card.StatusText = fmt.Sprintf("%s %.0f%%", i18n.T(env.Lang, "Fuel left", "余量"), minRem)
		card.ShortSummary = fmt.Sprintf("%.0f%%", minRem)
	}
	return card, nil
}

func ParseAgyLiveStdin(raw []byte, updatedAt time.Time, now time.Time, env RuntimeEnv) ([]model.PoolCard, error) {
	var payload struct {
		Product string `json:"product"`
		Quota   map[string]struct {
			RemainingFraction *float64 `json:"remaining_fraction"`
			ResetTime         string   `json:"reset_time"`
		} `json:"quota"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return nil, err
	}
	if len(payload.Quota) == 0 {
		return nil, fmt.Errorf("empty live quota")
	}
	type bucket struct {
		ID                string  `json:"id"`
		Window            string  `json:"window"`
		RemainingFraction float64 `json:"remaining_fraction"`
		ResetTime         string  `json:"reset_time"`
	}
	type group struct {
		Name    string   `json:"name"`
		Buckets []bucket `json:"buckets"`
	}
	var wrapper struct {
		Command struct {
			Data struct {
				Groups []group `json:"groups"`
			} `json:"data"`
		} `json:"command"`
	}
	var gemB, otherB []bucket
	if b, ok := payload.Quota["gemini-5h"]; ok && b.RemainingFraction != nil {
		gemB = append(gemB, bucket{ID: "gemini-5h", Window: "5h", RemainingFraction: *b.RemainingFraction, ResetTime: b.ResetTime})
	}
	if b, ok := payload.Quota["gemini-weekly"]; ok && b.RemainingFraction != nil {
		gemB = append(gemB, bucket{ID: "gemini-weekly", Window: "weekly", RemainingFraction: *b.RemainingFraction, ResetTime: b.ResetTime})
	}
	if b, ok := payload.Quota["3p-5h"]; ok && b.RemainingFraction != nil {
		otherB = append(otherB, bucket{ID: "3p-5h", Window: "5h", RemainingFraction: *b.RemainingFraction, ResetTime: b.ResetTime})
	}
	if b, ok := payload.Quota["3p-weekly"]; ok && b.RemainingFraction != nil {
		otherB = append(otherB, bucket{ID: "3p-weekly", Window: "weekly", RemainingFraction: *b.RemainingFraction, ResetTime: b.ResetTime})
	}
	if len(gemB) > 0 {
		wrapper.Command.Data.Groups = append(wrapper.Command.Data.Groups, group{Name: "Gemini Models", Buckets: gemB})
	}
	if len(otherB) > 0 {
		wrapper.Command.Data.Groups = append(wrapper.Command.Data.Groups, group{Name: "Other Models", Buckets: otherB})
	}
	synth, err := json.Marshal(wrapper)
	if err != nil {
		return nil, err
	}
	card, err := ParseAgyUsageJSON(synth, now, env)
	if err != nil {
		return nil, err
	}
	card.UpdatedAt = &updatedAt
	card.UpdatedHuman = updatedAt.In(env.Loc).Format("15:04:05")
	return splitAgyCards(card, env), nil
}

// splitAgyCards keeps Gemini primary windows on the main Antigravity card and, when partner 3P
// windows exist, emits a separate companion card so users see both tanks clearly.
func splitAgyCards(card model.PoolCard, env RuntimeEnv) []model.PoolCard {
	var gemWins, partnerWins []model.WindowBar
	for _, w := range card.Windows {
		if strings.HasPrefix(w.ID, "agy-3p-") {
			cp := w
			cp.Primary = true
			partnerWins = append(partnerWins, cp)
		} else {
			gemWins = append(gemWins, w)
		}
	}
	if len(partnerWins) == 0 || len(gemWins) == 0 {
		return []model.PoolCard{card}
	}
	mainCard := card
	mainCard.Windows = gemWins

	min3P := 100.0
	for _, w := range partnerWins {
		if w.RemainingPct < min3P {
			min3P = w.RemainingPct
		}
	}
	partnerCard := model.PoolCard{
		ID:           "antigravity-partner",
		Provider:     "antigravity",
		MenuKey:      "3P",
		ShortLabel:   "3P",
		Title:        i18n.T(env.Lang, "Antigravity · Partner Pool (Claude/GPT)", "Antigravity · 三方附赠池 (Claude/GPT)"),
		Subtitle:     i18n.T(env.Lang, "Bundled Third-Party Model Quota", "订阅附赠的三方模型独立配额池"),
		ModelTarget:  "Claude / GPT via Antigravity",
		Status:       "ok",
		PrimaryPct:   min3P,
		Health:       model.ClassifyHealth(min3P),
		ShortSummary: fmt.Sprintf("%.0f%%", min3P),
		StatusText:   fmt.Sprintf("%s %.0f%%", i18n.T(env.Lang, "Fuel left", "余量"), min3P),
		Windows:      partnerWins,
		UpdatedAt:    card.UpdatedAt,
		UpdatedHuman: card.UpdatedHuman,
	}
	return []model.PoolCard{mainCard, partnerCard}
}
