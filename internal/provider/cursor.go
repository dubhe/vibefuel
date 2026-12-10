package provider

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/dubhe/vibefuel/internal/config"
	"github.com/dubhe/vibefuel/internal/i18n"
	"github.com/dubhe/vibefuel/internal/model"
)

const defaultCursorAPIBase = "https://api2.cursor.sh"

type CursorUsageEvent struct {
	ID             string  `json:"id"`
	TimestampMs    int64   `json:"ts_ms"`
	ConversationID string  `json:"conv_id,omitempty"`
	Model          string  `json:"model"`
	InputTokens    int64   `json:"in"`
	OutputTokens   int64   `json:"out"`
	CacheRead      int64   `json:"cache_read"`
	CacheWrite     int64   `json:"cache_write"`
	Cents          float64 `json:"cents,omitempty"`
}

type CursorEventsStore struct {
	UpdatedAt string             `json:"updated_at"`
	UserID    string             `json:"user_id,omitempty"`
	MaxTsMs   int64              `json:"max_ts_ms"`
	Events    []CursorUsageEvent `json:"events"`
}

type CursorProvider struct {
	APIBase string

	mu          sync.Mutex
	cachedUser  string
	userAt      time.Time
	lastSync    time.Time
	sqliteTok   string
	sqliteTokAt time.Time
}

func NewCursorProvider() *CursorProvider {
	return &CursorProvider{APIBase: defaultCursorAPIBase}
}

func (c *CursorProvider) ID() string { return "cursor" }

func CursorCacheFile(cacheDir string) string {
	return filepath.Join(cacheDir, "cursor-events.json")
}

func (c *CursorProvider) readDesktopSQLiteToken(home string) string {
	if !c.sqliteTokAt.IsZero() && time.Since(c.sqliteTokAt) < 5*time.Minute {
		return c.sqliteTok
	}
	sqliteBin := config.ResolveExecutable("", []string{"sqlite3"}, nil)
	if sqliteBin == "" {
		c.sqliteTokAt = time.Now()
		return ""
	}
	candidates := []string{
		filepath.Join(home, "Library", "Application Support", "Cursor", "User", "globalStorage", "state.vscdb"),
		filepath.Join(home, ".config", "Cursor", "User", "globalStorage", "state.vscdb"),
	}
	var found string
	for _, dbPath := range candidates {
		st, err := os.Stat(dbPath)
		if err != nil || st.IsDir() || st.Size() == 0 {
			continue
		}
		out, qerr := exec.Command(sqliteBin, "-readonly", dbPath, "SELECT value FROM ItemTable WHERE key='cursorAuth/accessToken' LIMIT 1;").Output()
		if qerr == nil {
			tok := strings.Trim(strings.TrimSpace(string(out)), `"`)
			if tok != "" && !jwtExpired(tok) {
				found = tok
				break
			}
		}
	}
	c.sqliteTok = found
	c.sqliteTokAt = time.Now()
	return found
}

func (c *CursorProvider) readAccessToken() string {
	home := config.ResolveHomeDir()
	for _, p := range []string{
		filepath.Join(home, ".cursor", "auth.json"),
		filepath.Join(home, ".config", "cursor", "auth.json"),
	} {
		if raw, err := os.ReadFile(p); err == nil && len(raw) > 0 {
			var doc struct {
				AccessToken string `json:"accessToken"`
			}
			if json.Unmarshal(raw, &doc) == nil && strings.TrimSpace(doc.AccessToken) != "" {
				tok := strings.TrimSpace(doc.AccessToken)
				if !jwtExpired(tok) {
					return tok
				}
			}
		}
	}
	return c.readDesktopSQLiteToken(home)
}

func (c *CursorProvider) Fetch(ctx context.Context, now time.Time, env RuntimeEnv) ([]model.PoolCard, error) {
	c.mu.Lock()
	tok := c.readAccessToken()
	c.mu.Unlock()
	if tok == "" {
		return nil, nil
	}

	// Opportunistically sync usage events in background/inline (rate-limited to once per 4m)
	_ = c.SyncEvents(ctx, env.CacheDir, false)

	rctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	client := &http.Client{Timeout: 8 * time.Second}

	reqUsage, err := http.NewRequestWithContext(rctx, http.MethodPost, c.APIBase+"/aiserver.v1.DashboardService/GetCurrentPeriodUsage", bytes.NewReader([]byte("{}")))
	if err != nil {
		return nil, nil
	}
	setCursorHeaders(reqUsage, tok)
	resp, err := client.Do(reqUsage)
	if err != nil {
		return nil, nil
	}
	var usageDoc struct {
		BillingCycleEnd any `json:"billingCycleEnd"`
		PlanUsage       *struct {
			Limit           float64  `json:"limit"`
			AutoPercentUsed *float64 `json:"autoPercentUsed"`
			APIPercentUsed  *float64 `json:"apiPercentUsed"`
		} `json:"planUsage"`
	}
	decErr := json.NewDecoder(resp.Body).Decode(&usageDoc)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || decErr != nil || usageDoc.PlanUsage == nil {
		return nil, nil
	}

	planName := "Pro"
	if reqPlan, perr := http.NewRequestWithContext(rctx, http.MethodPost, c.APIBase+"/aiserver.v1.DashboardService/GetPlanInfo", bytes.NewReader([]byte("{}"))); perr == nil {
		setCursorHeaders(reqPlan, tok)
		if presp, derr := client.Do(reqPlan); derr == nil {
			var pdoc struct {
				PlanInfo struct {
					PlanName string `json:"planName"`
				} `json:"planInfo"`
			}
			if presp.StatusCode == http.StatusOK && json.NewDecoder(presp.Body).Decode(&pdoc) == nil && strings.TrimSpace(pdoc.PlanInfo.PlanName) != "" {
				planName = strings.TrimSpace(pdoc.PlanInfo.PlanName)
			}
			presp.Body.Close()
		}
	}

	var rt *time.Time
	if endMs := parseAnyInt64(usageDoc.BillingCycleEnd); endMs > 0 {
		t := time.UnixMilli(endMs).UTC()
		rt = &t
	}
	inStr, localStr := i18n.FormatReset(rt, now, env.Loc, env.Lang)

	apiUsed := 0.0
	if usageDoc.PlanUsage.APIPercentUsed != nil {
		apiUsed = i18n.ClampPct(*usageDoc.PlanUsage.APIPercentUsed)
	}
	apiRem := i18n.ClampPct(100.0 - apiUsed)

	autoUsed := 0.0
	if usageDoc.PlanUsage.AutoPercentUsed != nil {
		autoUsed = i18n.ClampPct(*usageDoc.PlanUsage.AutoPercentUsed)
	}
	autoRem := i18n.ClampPct(100.0 - autoUsed)

	lblAuto := i18n.T(env.Lang, "Cursor Auto / Composer Pool", "Cursor 原生模型池 (Auto)")
	lblAPI := i18n.T(env.Lang, "Frontier Models (Claude / GPT)", "前沿模型池 (Claude / GPT)")

	card := model.PoolCard{
		ID:           "cursor-sub",
		Provider:     "cursor",
		MenuKey:      "Cur",
		ShortLabel:   "Cur",
		Title:        fmt.Sprintf("Cursor (%s)", planName),
		PlanType:     planName,
		Subtitle:     i18n.T(env.Lang, "Official Desktop Session · Dual-Pool Billing Gauge", "官方桌面登录态直连 · 双池月度水位"),
		ModelTarget:  "Composer / Claude / GPT",
		Status:       "ok",
		PrimaryPct:   apiRem,
		Health:       model.ClassifyHealth(apiRem),
		UpdatedAt:    &now,
		UpdatedHuman: now.In(env.Loc).Format("15:04:05"),
		Windows: []model.WindowBar{
			{
				ID:           "cursor-auto",
				Label:        lblAuto,
				UsedPct:      autoUsed,
				RemainingPct: autoRem,
				ElapsedPct:   i18n.CalcWindowElapsedPct("cursor-auto", "monthly", rt, now, env.Loc),
				ResetsAt:     rt,
				ResetInHuman: inStr,
				ResetAtLocal: localStr,
				AmountText:   fmt.Sprintf("%s %.0f%%", i18n.T(env.Lang, "Left", "剩余"), autoRem),
				Primary:      false,
				Health:       model.ClassifyHealth(autoRem),
			},
			{
				ID:           "cursor-frontier",
				Label:        lblAPI,
				UsedPct:      apiUsed,
				RemainingPct: apiRem,
				ElapsedPct:   i18n.CalcWindowElapsedPct("cursor-frontier", "monthly", rt, now, env.Loc),
				ResetsAt:     rt,
				ResetInHuman: inStr,
				ResetAtLocal: localStr,
				AmountText:   fmt.Sprintf("%s %.0f%%", i18n.T(env.Lang, "Left", "剩余"), apiRem),
				Primary:      true,
				Health:       model.ClassifyHealth(apiRem),
			},
		},
	}
	if apiRem <= 0.1 {
		card.Status = "exhausted"
		card.StatusText = i18n.T(env.Lang, "Frontier pool exhausted", "前沿模型池已用尽")
		card.ShortSummary = "0%"
	} else {
		card.StatusText = fmt.Sprintf("%s %.0f%%", i18n.T(env.Lang, "Frontier left", "前沿池余"), apiRem)
		card.ShortSummary = fmt.Sprintf("%.0f%%", apiRem)
	}
	return []model.PoolCard{card}, nil
}

func (c *CursorProvider) SyncEvents(ctx context.Context, cacheDir string, force bool) error {
	c.mu.Lock()
	defer c.mu.Unlock()

	if !force && !c.lastSync.IsZero() && time.Since(c.lastSync) < 4*time.Minute {
		return nil
	}
	tok := c.readAccessToken()
	if tok == "" {
		return nil
	}
	cacheFile := CursorCacheFile(cacheDir)
	var store CursorEventsStore
	if raw, err := os.ReadFile(cacheFile); err == nil && len(raw) > 0 {
		_ = json.Unmarshal(raw, &store)
	}

	syncCtx, cancel := context.WithTimeout(ctx, 18*time.Second)
	defer cancel()

	nowMs := time.Now().UnixMilli()
	cutoffMs := nowMs - 45*24*3600*1000
	sinceMs := cutoffMs
	maxPages := 15
	if store.MaxTsMs > cutoffMs {
		sinceMs = store.MaxTsMs - 15*60*1000
		maxPages = 4
	}

	userID := c.resolveUserID(syncCtx, tok)
	if userID == "" {
		userID = store.UserID
	}

	byID := make(map[string]CursorUsageEvent, len(store.Events)+128)
	maxTs := store.MaxTsMs
	for _, ev := range store.Events {
		byID[ev.ID] = ev
	}

	client := &http.Client{Timeout: 10 * time.Second}
	const pageSize = 250

	for page := 1; page <= maxPages; page++ {
		if syncCtx.Err() != nil {
			break
		}
		payload := map[string]any{
			"startDate": strconv.FormatInt(sinceMs, 10),
			"endDate":   strconv.FormatInt(nowMs+60000, 10),
			"page":      page,
			"pageSize":  pageSize,
		}
		b, _ := json.Marshal(payload)
		req, err := http.NewRequestWithContext(syncCtx, http.MethodPost, c.APIBase+"/aiserver.v1.DashboardService/GetFilteredUsageEvents", bytes.NewReader(b))
		if err != nil {
			break
		}
		setCursorHeaders(req, tok)
		resp, err := client.Do(req)
		if err != nil {
			if page == 1 {
				return err
			}
			break
		}
		var pageDoc struct {
			TotalCount int `json:"totalUsageEventsCount"`
			Events     []struct {
				UsageEventID   string  `json:"usageEventId"`
				Timestamp      any     `json:"timestamp"`
				Model          string  `json:"model"`
				ConversationID string  `json:"conversationId"`
				OwningUser     any     `json:"owningUser"`
				ChargedCents   float64 `json:"chargedCents"`
				TokenUsage     *struct {
					InputTokens      int64   `json:"inputTokens"`
					OutputTokens     int64   `json:"outputTokens"`
					CacheReadTokens  int64   `json:"cacheReadTokens"`
					CacheWriteTokens int64   `json:"cacheWriteTokens"`
					TotalCents       float64 `json:"totalCents"`
				} `json:"tokenUsage"`
			} `json:"usageEventsDisplay"`
		}
		decErr := json.NewDecoder(resp.Body).Decode(&pageDoc)
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || decErr != nil {
			break
		}
		for _, rawEv := range pageDoc.Events {
			if rawEv.TokenUsage == nil {
				continue
			}
			if userID != "" && rawEv.OwningUser != nil {
				if owner := formatAnyID(rawEv.OwningUser); owner != "" && owner != userID {
					continue
				}
			}
			tsMs := parseAnyInt64(rawEv.Timestamp)
			if tsMs <= 0 || tsMs < cutoffMs {
				continue
			}
			u := rawEv.TokenUsage
			if u.InputTokens+u.OutputTokens+u.CacheReadTokens+u.CacheWriteTokens <= 0 {
				continue
			}
			id := strings.TrimSpace(rawEv.UsageEventID)
			if id == "" {
				id = fmt.Sprintf("%s:%d:%s", rawEv.ConversationID, tsMs, rawEv.Model)
			}
			cents := u.TotalCents
			if cents <= 0 {
				cents = rawEv.ChargedCents
			}
			if tsMs > maxTs {
				maxTs = tsMs
			}
			byID[id] = CursorUsageEvent{
				ID:             id,
				TimestampMs:    tsMs,
				ConversationID: rawEv.ConversationID,
				Model:          strings.TrimSpace(rawEv.Model),
				InputTokens:    u.InputTokens,
				OutputTokens:   u.OutputTokens,
				CacheRead:      u.CacheReadTokens,
				CacheWrite:     u.CacheWriteTokens,
				Cents:          cents,
			}
		}
		if len(pageDoc.Events) < pageSize || (pageDoc.TotalCount > 0 && page*pageSize >= pageDoc.TotalCount) {
			break
		}
	}

	merged := make([]CursorUsageEvent, 0, len(byID))
	for _, ev := range byID {
		merged = append(merged, ev)
	}
	sort.Slice(merged, func(i, j int) bool {
		return merged[i].TimestampMs < merged[j].TimestampMs
	})
	outStore := CursorEventsStore{
		UpdatedAt: time.Now().UTC().Format(time.RFC3339),
		UserID:    userID,
		MaxTsMs:   maxTs,
		Events:    merged,
	}
	if outBytes, err := json.Marshal(outStore); err == nil {
		_ = os.MkdirAll(filepath.Dir(cacheFile), 0o700)
		tmp := cacheFile + ".tmp"
		if os.WriteFile(tmp, outBytes, 0o600) == nil {
			_ = os.Rename(tmp, cacheFile)
		}
	}
	c.lastSync = time.Now()
	return nil
}

func (c *CursorProvider) resolveUserID(ctx context.Context, tok string) string {
	if c.cachedUser != "" && time.Since(c.userAt) < time.Hour {
		return c.cachedUser
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.APIBase+"/aiserver.v1.DashboardService/GetMe", bytes.NewReader([]byte("{}")))
	if err != nil {
		return c.cachedUser
	}
	setCursorHeaders(req, tok)
	client := &http.Client{Timeout: 8 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return c.cachedUser
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return c.cachedUser
	}
	var body struct {
		UserID any `json:"userId"`
	}
	if json.NewDecoder(resp.Body).Decode(&body) == nil && body.UserID != nil {
		if uid := formatAnyID(body.UserID); uid != "" {
			c.cachedUser = uid
			c.userAt = time.Now()
		}
	}
	return c.cachedUser
}

func setCursorHeaders(req *http.Request, tok string) {
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Connect-Protocol-Version", "1")
	req.Header.Set("Authorization", "Bearer "+tok)
	req.Header.Set("x-cursor-client-type", "cli")
	req.Header.Set("x-ghost-mode", "true")
}

func jwtExpired(tok string) bool {
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		return false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}
	var claims struct {
		Exp int64 `json:"exp"`
	}
	if json.Unmarshal(payload, &claims) != nil || claims.Exp <= 0 {
		return false
	}
	return time.Now().Unix() >= claims.Exp
}

func formatAnyID(v any) string {
	switch tv := v.(type) {
	case nil:
		return ""
	case string:
		return strings.TrimSpace(tv)
	case float64:
		return strconv.FormatInt(int64(tv), 10)
	case int64:
		return strconv.FormatInt(tv, 10)
	case int:
		return strconv.Itoa(tv)
	default:
		return ""
	}
}

func parseAnyInt64(v any) int64 {
	switch tv := v.(type) {
	case float64:
		return int64(tv)
	case int64:
		return tv
	case string:
		n, _ := strconv.ParseInt(strings.TrimSpace(tv), 10, 64)
		return n
	default:
		return 0
	}
}
