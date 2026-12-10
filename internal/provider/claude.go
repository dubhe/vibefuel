package provider

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/dubhe/vibefuel/internal/config"
	"github.com/dubhe/vibefuel/internal/i18n"
	"github.com/dubhe/vibefuel/internal/model"
)

type ClaudeProvider struct {
	ConfiguredDirs []string

	kcMu      sync.Mutex
	kcCached  []byte
	kcFetched time.Time
}

func NewClaudeProvider(dirs []string) *ClaudeProvider {
	return &ClaudeProvider{ConfiguredDirs: dirs}
}

func (p *ClaudeProvider) ID() string { return "claude" }

type claudeAccountJSON struct {
	OAuthAccount *struct {
		AccountUUID  string `json:"accountUuid"`
		EmailAddress string `json:"emailAddress"`
		DisplayName  string `json:"displayName"`
	} `json:"oauthAccount"`
}

type claudeCredentialsJSON struct {
	ClaudeAiOauth *struct {
		SubscriptionType string `json:"subscriptionType"`
		RateLimitTier    string `json:"rateLimitTier"`
		ExpiresAt        int64  `json:"expiresAt"`
	} `json:"claudeAiOauth"`
}

type claudeLiveWindow struct {
	UsedPct  *float64 `json:"used_pct"`
	ResetsAt string   `json:"resets_at"`
}

type claudeLiveQuotaPayload struct {
	UpdatedAt   string            `json:"updated_at"`
	Email       string            `json:"email"`
	AccountUUID string            `json:"account_uuid"`
	FiveHour    *claudeLiveWindow `json:"five_hour"`
	SevenDay    *claudeLiveWindow `json:"seven_day"`
}

func isClaudeDirThirdPartyProxy(dir string) bool {
	raw, err := os.ReadFile(filepath.Join(dir, "settings.json"))
	if err != nil || len(raw) == 0 {
		return false
	}
	var doc struct {
		Env map[string]string `json:"env"`
	}
	if json.Unmarshal(raw, &doc) != nil || len(doc.Env) == 0 {
		return false
	}
	baseURL := strings.ToLower(strings.TrimSpace(doc.Env["ANTHROPIC_BASE_URL"]))
	return baseURL != "" && !strings.Contains(baseURL, "anthropic.com")
}

func DiscoverOfficialClaudeDirs(homeDir string, configured []string) []string {
	if homeDir == "" {
		homeDir = config.ResolveHomeDir()
	}
	seen := map[string]bool{}
	var out []string

	addIfValid := func(dir string) {
		dir = config.ExpandHome(dir)
		if dir == "" || seen[dir] {
			return
		}
		seen[dir] = true
		if isClaudeDirThirdPartyProxy(dir) {
			return
		}
		if credsRaw, err := os.ReadFile(filepath.Join(dir, ".credentials.json")); err == nil && len(credsRaw) > 0 {
			var creds claudeCredentialsJSON
			if json.Unmarshal(credsRaw, &creds) == nil && creds.ClaudeAiOauth != nil {
				out = append(out, dir)
				return
			}
		}
		if runtime.GOOS == "darwin" && filepath.Base(dir) == ".claude" {
			if st, err := os.Stat(dir); err == nil && st.IsDir() {
				out = append(out, dir)
			}
		}
	}

	for _, d := range configured {
		addIfValid(d)
	}
	if len(configured) == 0 {
		addIfValid(filepath.Join(homeDir, ".claude"))
		if matches, err := filepath.Glob(filepath.Join(homeDir, ".claude-*")); err == nil {
			for _, m := range matches {
				if st, serr := os.Stat(m); serr == nil && st.IsDir() {
					addIfValid(m)
				}
			}
		}
	}
	return out
}

func DiscoverAllClaudeProjectRoots(homeDir string, configured []string) []string {
	if homeDir == "" {
		homeDir = config.ResolveHomeDir()
	}
	seen := map[string]bool{}
	var out []string
	pushDir := func(base string) {
		base = config.ExpandHome(base)
		proj := filepath.Join(base, "projects")
		if seen[proj] {
			return
		}
		if st, err := os.Stat(proj); err == nil && st.IsDir() {
			seen[proj] = true
			out = append(out, proj)
		}
	}
	for _, d := range configured {
		pushDir(d)
	}
	pushDir(filepath.Join(homeDir, ".claude"))
	if matches, err := filepath.Glob(filepath.Join(homeDir, ".claude-*")); err == nil {
		for _, m := range matches {
			pushDir(m)
		}
	}
	return out
}

func ClaudeLiveCachePath(cacheDir, email string) string {
	norm := NormalizeEmail(email)
	if norm == "" {
		return filepath.Join(cacheDir, "claude-live-quota.json")
	}
	return filepath.Join(cacheDir, "claude-live-"+SafeSlug(norm)+".json")
}

func (p *ClaudeProvider) readDarwinKeychainCreds() []byte {
	if runtime.GOOS != "darwin" {
		return nil
	}
	p.kcMu.Lock()
	if !p.kcFetched.IsZero() && time.Since(p.kcFetched) < 5*time.Minute {
		cached := p.kcCached
		p.kcMu.Unlock()
		return cached
	}
	p.kcMu.Unlock()

	out, err := exec.Command("security", "find-generic-password", "-s", "Claude Code-credentials", "-w").Output()
	var trimmed []byte
	if err == nil {
		trimmed = []byte(strings.TrimSpace(string(out)))
	}
	p.kcMu.Lock()
	p.kcCached = trimmed
	p.kcFetched = time.Now()
	p.kcMu.Unlock()
	return trimmed
}

func (p *ClaudeProvider) Fetch(_ context.Context, now time.Time, env RuntimeEnv) ([]model.PoolCard, error) {
	dirs := DiscoverOfficialClaudeDirs(config.ResolveHomeDir(), p.ConfiguredDirs)
	var cards []model.PoolCard
	seenEmails := map[string]bool{}

	for idx, dir := range dirs {
		card, ok := p.fetchSingleDir(dir, idx, now, env)
		if !ok || card == nil {
			continue
		}
		if card.AccountLabel != "" && seenEmails[card.AccountLabel] {
			continue
		}
		if card.AccountLabel != "" {
			seenEmails[card.AccountLabel] = true
		}
		cards = append(cards, *card)
	}
	return cards, nil
}

func (p *ClaudeProvider) fetchSingleDir(cfgDir string, idx int, now time.Time, env RuntimeEnv) (*model.PoolCard, bool) {
	if isClaudeDirThirdPartyProxy(cfgDir) {
		return nil, false
	}
	credsRaw, err := os.ReadFile(filepath.Join(cfgDir, ".credentials.json"))
	if (err != nil || len(credsRaw) == 0) && runtime.GOOS == "darwin" && filepath.Base(cfgDir) == ".claude" {
		credsRaw = p.readDarwinKeychainCreds()
	}
	if len(credsRaw) == 0 {
		return nil, false
	}
	var creds claudeCredentialsJSON
	if json.Unmarshal(credsRaw, &creds) != nil || creds.ClaudeAiOauth == nil {
		return nil, false
	}

	subType := strings.ToLower(strings.TrimSpace(creds.ClaudeAiOauth.SubscriptionType))
	if subType == "" {
		subType = "pro"
	}
	planTitle := strings.ToUpper(subType[:1]) + subType[1:]

	home := config.ResolveHomeDir()
	var email, displayName string
	profilePaths := []string{filepath.Join(cfgDir, ".claude.json")}
	if filepath.Base(cfgDir) == ".claude" {
		profilePaths = append(profilePaths, filepath.Join(home, ".claude.json"))
	}
	for _, pp := range profilePaths {
		if raw, rerr := os.ReadFile(pp); rerr == nil && len(raw) > 0 {
			var doc claudeAccountJSON
			if json.Unmarshal(raw, &doc) == nil && doc.OAuthAccount != nil {
				email = strings.TrimSpace(doc.OAuthAccount.EmailAddress)
				displayName = strings.TrimSpace(doc.OAuthAccount.DisplayName)
				if email != "" {
					break
				}
			}
		}
	}

	normEmail := NormalizeEmail(email)
	masked := MaskEmail(normEmail)
	if masked == "" {
		masked = displayName
	}
	cardID := "claude-code"
	if idx > 0 && normEmail != "" {
		cardID = "claude-" + SafeSlug(normEmail)
	}
	title := fmt.Sprintf("Claude Code (%s)", planTitle)
	if masked != "" {
		title = fmt.Sprintf("Claude Code (%s) · %s", planTitle, masked)
	}

	card := model.PoolCard{
		ID:           cardID,
		Provider:     "claude",
		MenuKey:      "CC",
		ShortLabel:   "CC",
		AccountLabel: masked,
		Title:        title,
		PlanType:     planTitle,
		Subtitle:     i18n.T(env.Lang, "100% Passive Hook · Zero Anti-Abuse Risk", "100% 被动状态钩子采集 · 零封号风险"),
		ModelTarget:  "Claude Opus / Sonnet",
		Status:       "pending",
		Health:       model.HealthPending,
		PrimaryPct:   100,
		ShortSummary: "--",
		StatusText:   i18n.T(env.Lang, "Ready · Syncs on next Claude reply", "已就绪 · 下次对话后自动同步"),
		UpdatedAt:    &now,
		UpdatedHuman: now.In(env.Loc).Format("15:04:05"),
	}

	candidates := []string{filepath.Join(env.CacheDir, "claude-live-quota.json")}
	if normEmail != "" {
		candidates = append([]string{ClaudeLiveCachePath(env.CacheDir, normEmail)}, candidates...)
	}

	for _, lp := range candidates {
		raw, rerr := os.ReadFile(lp)
		if rerr != nil || len(raw) == 0 {
			continue
		}
		var live claudeLiveQuotaPayload
		if json.Unmarshal(raw, &live) != nil {
			continue
		}
		liveEmail := NormalizeEmail(live.Email)
		if liveEmail != "" && normEmail != "" && liveEmail != normEmail {
			continue
		}
		if ts := i18n.ParseAnyTime(live.UpdatedAt); ts != nil {
			card.UpdatedAt = ts
			card.UpdatedHuman = ts.In(env.Loc).Format("15:04:05")
		}
		if live.FiveHour != nil && live.FiveHour.UsedPct != nil {
			used := i18n.ClampPct(*live.FiveHour.UsedPct)
			rt := i18n.ParseAnyTime(live.FiveHour.ResetsAt)
			if rt != nil && !rt.After(now) {
				used = 0
				rt = nil
			}
			rem := i18n.ClampPct(100.0 - used)
			inStr, localStr := i18n.FormatReset(rt, now, env.Loc, env.Lang)
			lbl := i18n.T(env.Lang, "5h Rolling Window", "5h 滚动窗口")
			card.Windows = append(card.Windows, model.WindowBar{
				ID:           card.ID + "-5h",
				Label:        lbl,
				UsedPct:      used,
				RemainingPct: rem,
				ElapsedPct:   i18n.CalcWindowElapsedPct("claude-5h", lbl, rt, now, env.Loc),
				ResetsAt:     rt,
				ResetInHuman: inStr,
				ResetAtLocal: localStr,
				AmountText:   fmt.Sprintf("%s %.0f%%", i18n.T(env.Lang, "Left", "剩余"), rem),
				Primary:      true,
				Health:       model.ClassifyHealth(rem),
			})
		}
		if live.SevenDay != nil && live.SevenDay.UsedPct != nil {
			used := i18n.ClampPct(*live.SevenDay.UsedPct)
			rt := i18n.ParseAnyTime(live.SevenDay.ResetsAt)
			if rt != nil && !rt.After(now) {
				used = 0
				rt = nil
			}
			rem := i18n.ClampPct(100.0 - used)
			inStr, localStr := i18n.FormatReset(rt, now, env.Loc, env.Lang)
			lbl := i18n.T(env.Lang, "7d Weekly Window", "7d 周度窗口")
			card.Windows = append(card.Windows, model.WindowBar{
				ID:           card.ID + "-7d",
				Label:        lbl,
				UsedPct:      used,
				RemainingPct: rem,
				ElapsedPct:   i18n.CalcWindowElapsedPct("claude-7d", lbl, rt, now, env.Loc),
				ResetsAt:     rt,
				ResetInHuman: inStr,
				ResetAtLocal: localStr,
				AmountText:   fmt.Sprintf("%s %.0f%%", i18n.T(env.Lang, "Left", "剩余"), rem),
				Primary:      true,
				Health:       model.ClassifyHealth(rem),
			})
		}
		if len(card.Windows) > 0 {
			break
		}
	}

	if len(card.Windows) > 0 {
		minRem := 100.0
		for _, w := range card.Windows {
			if w.RemainingPct < minRem {
				minRem = w.RemainingPct
			}
		}
		card.PrimaryPct = minRem
		card.Health = model.ClassifyHealth(minRem)
		if minRem <= 0.05 {
			card.Status = "exhausted"
			card.StatusText = i18n.T(env.Lang, "Exhausted · Waiting for reset", "额度耗尽 · 等待窗口重置")
			card.ShortSummary = "0%"
		} else {
			card.Status = "ok"
			card.StatusText = fmt.Sprintf("%s %.0f%%", i18n.T(env.Lang, "Fuel left", "余量"), minRem)
			card.ShortSummary = fmt.Sprintf("%.0f%%", minRem)
		}
	}
	return &card, true
}

// HandleClaudeStatusLineStdin passively persists Claude Code's official statusLine JSON stdin
// into VibeFuel's local cache directory with zero network requests.
func HandleClaudeStatusLineStdin(raw []byte, cacheDir string) string {
	if cacheDir == "" {
		cacheDir = config.ResolveCacheDir()
	}
	var doc struct {
		Model struct {
			DisplayName string `json:"display_name"`
			ID          string `json:"id"`
		} `json:"model"`
		ContextWindow struct {
			UsedPercentage *float64 `json:"used_percentage"`
		} `json:"context_window"`
		RateLimits *struct {
			FiveHour *struct {
				UsedPercentage *float64 `json:"used_percentage"`
				UsedPct        *float64 `json:"used_pct"`
				ResetsAt       any      `json:"resets_at"`
			} `json:"five_hour"`
			SevenDay *struct {
				UsedPercentage *float64 `json:"used_percentage"`
				UsedPct        *float64 `json:"used_pct"`
				ResetsAt       any      `json:"resets_at"`
			} `json:"seven_day"`
		} `json:"rate_limits"`
	}
	if json.Unmarshal(raw, &doc) != nil {
		return ""
	}

	normReset := func(v any) string {
		switch tv := v.(type) {
		case string:
			return strings.TrimSpace(tv)
		case float64:
			if tv > 1e12 {
				return time.UnixMilli(int64(tv)).UTC().Format(time.RFC3339)
			}
			if tv > 1e9 {
				return time.Unix(int64(tv), 0).UTC().Format(time.RFC3339)
			}
		}
		return ""
	}

	if doc.RateLimits != nil && (doc.RateLimits.FiveHour != nil || doc.RateLimits.SevenDay != nil) {
		payload := claudeLiveQuotaPayload{
			UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		}
		if cfgDir := strings.TrimSpace(os.Getenv("CLAUDE_CONFIG_DIR")); cfgDir != "" {
			if b, err := os.ReadFile(filepath.Join(cfgDir, ".claude.json")); err == nil {
				var cj claudeAccountJSON
				if json.Unmarshal(b, &cj) == nil && cj.OAuthAccount != nil {
					payload.Email = strings.TrimSpace(cj.OAuthAccount.EmailAddress)
					payload.AccountUUID = strings.TrimSpace(cj.OAuthAccount.AccountUUID)
				}
			}
		}
		if payload.Email == "" {
			if b, err := os.ReadFile(filepath.Join(config.ResolveHomeDir(), ".claude.json")); err == nil {
				var cj claudeAccountJSON
				if json.Unmarshal(b, &cj) == nil && cj.OAuthAccount != nil {
					payload.Email = strings.TrimSpace(cj.OAuthAccount.EmailAddress)
				}
			}
		}
		if fh := doc.RateLimits.FiveHour; fh != nil {
			pct := fh.UsedPercentage
			if pct == nil {
				pct = fh.UsedPct
			}
			if pct != nil {
				payload.FiveHour = &claudeLiveWindow{UsedPct: pct, ResetsAt: normReset(fh.ResetsAt)}
			}
		}
		if sd := doc.RateLimits.SevenDay; sd != nil {
			pct := sd.UsedPercentage
			if pct == nil {
				pct = sd.UsedPct
			}
			if pct != nil {
				payload.SevenDay = &claudeLiveWindow{UsedPct: pct, ResetsAt: normReset(sd.ResetsAt)}
			}
		}
		if payload.FiveHour != nil || payload.SevenDay != nil {
			_ = os.MkdirAll(cacheDir, 0o700)
			if out, err := json.Marshal(payload); err == nil {
				defPath := filepath.Join(cacheDir, "claude-live-quota.json")
				_ = os.WriteFile(defPath+".tmp", out, 0o600)
				_ = os.Rename(defPath+".tmp", defPath)
				if payload.Email != "" {
					emPath := ClaudeLiveCachePath(cacheDir, payload.Email)
					_ = os.WriteFile(emPath+".tmp", out, 0o600)
					_ = os.Rename(emPath+".tmp", emPath)
				}
			}
		}
	}

	var parts []string
	mName := strings.TrimSpace(doc.Model.DisplayName)
	if mName == "" {
		mName = strings.TrimSpace(doc.Model.ID)
	}
	if mName != "" {
		parts = append(parts, mName)
	}
	if doc.ContextWindow.UsedPercentage != nil {
		parts = append(parts, fmt.Sprintf("Ctx %.0f%%", *doc.ContextWindow.UsedPercentage))
	}
	if doc.RateLimits != nil {
		var u5, u7 *float64
		if doc.RateLimits.FiveHour != nil {
			u5 = doc.RateLimits.FiveHour.UsedPercentage
			if u5 == nil {
				u5 = doc.RateLimits.FiveHour.UsedPct
			}
		}
		if doc.RateLimits.SevenDay != nil {
			u7 = doc.RateLimits.SevenDay.UsedPercentage
			if u7 == nil {
				u7 = doc.RateLimits.SevenDay.UsedPct
			}
		}
		if u5 != nil && u7 != nil {
			parts = append(parts, fmt.Sprintf("Fuel %.0f%%/%.0f%%", 100-*u5, 100-*u7))
		}
	}
	return strings.Join(parts, " · ")
}

// InstallClaudePassiveHooks installs or losslessly chains VibeFuel's passive statusLine hook
// across all official Claude Code config directories.
func InstallClaudePassiveHooks(homeDir string, configured []string, binPath string) ([]string, error) {
	if homeDir == "" {
		homeDir = config.ResolveHomeDir()
	}
	if strings.TrimSpace(binPath) == "" {
		if exe, err := os.Executable(); err == nil && exe != "" {
			binPath = exe
		} else {
			binPath = filepath.Join(homeDir, ".local", "bin", "vibefuel")
		}
	}
	dirs := DiscoverOfficialClaudeDirs(homeDir, configured)
	var updated []string
	for _, dir := range dirs {
		settingsPath := filepath.Join(dir, "settings.json")
		doc := map[string]any{}
		if raw, err := os.ReadFile(settingsPath); err == nil && len(raw) > 0 {
			if json.Unmarshal(raw, &doc) != nil {
				continue
			}
		}
		slMap, _ := doc["statusLine"].(map[string]any)
		existingCmd := ""
		if slMap != nil {
			existingCmd, _ = slMap["command"].(string)
		}
		if strings.Contains(existingCmd, "vibefuel") && strings.Contains(existingCmd, "claude-statusline") {
			continue
		}
		newCmd := fmt.Sprintf("'%s' claude-statusline", strings.ReplaceAll(binPath, "'", ""))
		if strings.TrimSpace(existingCmd) != "" {
			newCmd = fmt.Sprintf("bash -c 'input=$(cat); printf \"%%s\" \"$input\" | \"%s\" claude-statusline >/dev/null 2>&1 || true; printf \"%%s\" \"$input\" | %s'",
				strings.ReplaceAll(binPath, `"`, ""), existingCmd)
		}
		doc["statusLine"] = map[string]any{
			"type":    "command",
			"command": newCmd,
		}
		if b, err := json.MarshalIndent(doc, "", "  "); err == nil {
			_ = os.MkdirAll(dir, 0o700)
			if os.WriteFile(settingsPath, append(b, '\n'), 0o600) == nil {
				updated = append(updated, settingsPath)
			}
		}
	}
	return updated, nil
}
