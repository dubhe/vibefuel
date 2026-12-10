package provider

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/dubhe/vibefuel/internal/config"
	"github.com/dubhe/vibefuel/internal/i18n"
	"github.com/dubhe/vibefuel/internal/model"
)

type CodexProvider struct {
	CodexHome string
}

func NewCodexProvider(codexHome string) *CodexProvider {
	codexHome = config.ExpandHome(codexHome)
	if codexHome == "" {
		if env := strings.TrimSpace(os.Getenv("CODEX_HOME")); env != "" {
			codexHome = config.ExpandHome(env)
		} else {
			codexHome = filepath.Join(config.ResolveHomeDir(), ".codex")
		}
	}
	return &CodexProvider{CodexHome: codexHome}
}

func (c *CodexProvider) ID() string { return "codex" }

type codexRateWindow struct {
	UsedPercent   *float64 `json:"used_percent"`
	WindowMinutes int      `json:"window_minutes"`
	ResetsAt      int64    `json:"resets_at"`
}

type codexRateLimits struct {
	LimitID   string           `json:"limit_id"`
	Primary   *codexRateWindow `json:"primary"`
	Secondary *codexRateWindow `json:"secondary"`
}

type codexRolloutEvent struct {
	Timestamp string `json:"timestamp"`
	Type      string `json:"type"`
	Payload   struct {
		Type       string           `json:"type"`
		RateLimits *codexRateLimits `json:"rate_limits"`
		Info       *struct {
			RateLimits *codexRateLimits `json:"rate_limits"`
		} `json:"info"`
	} `json:"payload"`
}

func (c *CodexProvider) readPlanLabel() (plan string, hasAuth bool) {
	raw, err := os.ReadFile(filepath.Join(c.CodexHome, "auth.json"))
	if err != nil || len(raw) == 0 {
		return "", false
	}
	var doc struct {
		Tokens struct {
			IDToken     string `json:"id_token"`
			AccessToken string `json:"access_token"`
		} `json:"tokens"`
		APIKey string `json:"OPENAI_API_KEY"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return "Plus/Pro", true
	}
	tok := strings.TrimSpace(doc.Tokens.IDToken)
	if tok == "" {
		tok = strings.TrimSpace(doc.Tokens.AccessToken)
	}
	if tok == "" && strings.TrimSpace(doc.APIKey) == "" {
		return "", false
	}
	parts := strings.Split(tok, ".")
	if len(parts) == 3 {
		if payload, derr := base64.RawURLEncoding.DecodeString(parts[1]); derr == nil {
			var claims map[string]any
			if json.Unmarshal(payload, &claims) == nil {
				if authObj, ok := claims["https://api.openai.com/auth"].(map[string]any); ok {
					if pt, ok := authObj["chatgpt_plan_type"].(string); ok && strings.TrimSpace(pt) != "" {
						p := strings.TrimSpace(pt)
						return strings.ToUpper(p[:1]) + p[1:], true
					}
				}
			}
		}
	}
	return "Pro", true
}

type codexSessionFile struct {
	path  string
	mtime time.Time
}

func (c *CodexProvider) recentSessionFiles(limit int) []codexSessionFile {
	sessRoot := filepath.Join(c.CodexHome, "sessions")
	var files []codexSessionFile
	_ = filepath.WalkDir(sessRoot, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		if !strings.HasSuffix(p, ".jsonl") && !strings.HasSuffix(p, ".jsonl.zst") {
			return nil
		}
		if st, serr := d.Info(); serr == nil && st.Size() > 0 {
			files = append(files, codexSessionFile{path: p, mtime: st.ModTime()})
		}
		return nil
	})
	sort.Slice(files, func(i, j int) bool {
		return files[i].mtime.After(files[j].mtime)
	})
	if len(files) > limit {
		files = files[:limit]
	}
	return files
}

func OpenMaybeZstReader(path string) (io.ReadCloser, error) {
	if !strings.HasSuffix(path, ".zst") {
		return os.Open(path)
	}
	zstdBin := config.ResolveExecutable("", []string{"zstd"}, nil)
	if zstdBin == "" {
		return nil, fmt.Errorf("zstd not found")
	}
	out, err := exec.Command(zstdBin, "-dc", path).Output()
	if err != nil {
		return nil, err
	}
	return io.NopCloser(bytes.NewReader(out)), nil
}

func extractLatestCodexLimits(path string) (*codexRateLimits, *time.Time) {
	rc, err := OpenMaybeZstReader(path)
	if err != nil {
		return nil, nil
	}
	defer rc.Close()

	sc := bufio.NewScanner(rc)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	var latest *codexRateLimits
	var latestAt *time.Time
	for sc.Scan() {
		line := sc.Bytes()
		if !bytes.Contains(line, []byte(`"rate_limits"`)) {
			continue
		}
		var ev codexRolloutEvent
		if json.Unmarshal(line, &ev) != nil {
			continue
		}
		rl := ev.Payload.RateLimits
		if rl == nil && ev.Payload.Info != nil {
			rl = ev.Payload.Info.RateLimits
		}
		if rl == nil || (rl.Primary == nil && rl.Secondary == nil) {
			continue
		}
		if rl.Primary != nil && rl.Primary.UsedPercent == nil {
			continue
		}
		latest = rl
		if ts := i18n.ParseAnyTime(ev.Timestamp); ts != nil {
			latestAt = ts
		}
	}
	return latest, latestAt
}

func codexWindowFromNative(idx int, w *codexRateWindow, now time.Time, env RuntimeEnv) (model.WindowBar, bool) {
	if w == nil || w.UsedPercent == nil {
		return model.WindowBar{}, false
	}
	used := i18n.ClampPct(*w.UsedPercent)
	var rt *time.Time
	if w.ResetsAt > 0 {
		t := time.Unix(w.ResetsAt, 0).UTC()
		if !t.After(now) {
			used = 0
		} else {
			rt = &t
		}
	}
	rem := i18n.ClampPct(100.0 - used)
	inStr, localStr := i18n.FormatReset(rt, now, env.Loc, env.Lang)

	winID := fmt.Sprintf("codex-win-%d", idx)
	label := i18n.T(env.Lang, "7d Weekly Window", "7d 周度窗口")
	switch {
	case w.WindowMinutes > 0 && w.WindowMinutes <= 360:
		winID = "codex-5h"
		label = i18n.T(env.Lang, "5h Burst Window", "5h 突发窗口")
	case w.WindowMinutes >= 1440:
		winID = "codex-7d"
		label = i18n.T(env.Lang, "7d Weekly Window", "7d 周度窗口")
	}

	return model.WindowBar{
		ID:           winID,
		Label:        label,
		UsedPct:      used,
		RemainingPct: rem,
		ElapsedPct:   i18n.CalcWindowElapsedPct(winID, label, rt, now, env.Loc),
		ResetsAt:     rt,
		ResetInHuman: inStr,
		ResetAtLocal: localStr,
		AmountText:   fmt.Sprintf("%s %.0f%%", i18n.T(env.Lang, "Left", "剩余"), rem),
		Primary:      true,
		Health:       model.ClassifyHealth(rem),
	}, true
}

func (c *CodexProvider) Fetch(_ context.Context, now time.Time, env RuntimeEnv) ([]model.PoolCard, error) {
	plan, hasAuth := c.readPlanLabel()
	candidates := c.recentSessionFiles(8)
	if !hasAuth && len(candidates) == 0 {
		return nil, nil
	}
	if plan == "" {
		plan = "Pro"
	}

	var foundRL *codexRateLimits
	var foundAt *time.Time
	for _, f := range candidates {
		rl, ts := extractLatestCodexLimits(f.path)
		if rl != nil {
			foundRL = rl
			if ts != nil {
				foundAt = ts
			} else {
				mt := f.mtime
				foundAt = &mt
			}
			break
		}
	}
	if foundRL == nil {
		return nil, nil
	}

	card := model.PoolCard{
		ID:          "openai-codex",
		Provider:    "codex",
		MenuKey:     "Cdx",
		ShortLabel:  "Cdx",
		Title:       fmt.Sprintf("ChatGPT / Codex (%s)", plan),
		PlanType:    plan,
		Subtitle:    i18n.T(env.Lang, "100% Local Session Read · Zero Network Calls", "100% 本地会话文件只读 · 零网络请求"),
		ModelTarget: "GPT-5 / Codex / o3",
		Status:      "ok",
	}
	if foundAt != nil {
		card.UpdatedAt = foundAt
		card.UpdatedHuman = foundAt.In(env.Loc).Format("15:04:05")
	}

	var bars []model.WindowBar
	if b, ok := codexWindowFromNative(0, foundRL.Primary, now, env); ok {
		bars = append(bars, b)
	}
	if b, ok := codexWindowFromNative(1, foundRL.Secondary, now, env); ok {
		bars = append(bars, b)
	}
	if len(bars) == 0 {
		return nil, nil
	}
	sort.SliceStable(bars, func(i, j int) bool {
		return strings.HasSuffix(bars[i].ID, "-5h") && !strings.HasSuffix(bars[j].ID, "-5h")
	})

	minRem := 100.0
	for _, b := range bars {
		if b.RemainingPct < minRem {
			minRem = b.RemainingPct
		}
	}
	card.Windows = bars
	card.PrimaryPct = minRem
	card.Health = model.ClassifyHealth(minRem)
	if minRem <= 0.05 {
		card.Status = "exhausted"
		card.StatusText = i18n.T(env.Lang, "Weekly pool exhausted", "周额度已耗尽 · 等待重置")
		card.ShortSummary = "0%"
	} else {
		card.StatusText = fmt.Sprintf("%s %.0f%%", i18n.T(env.Lang, "Fuel left", "余量"), minRem)
		card.ShortSummary = fmt.Sprintf("%.0f%%", minRem)
	}
	return []model.PoolCard{card}, nil
}
