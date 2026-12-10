package pricing

import (
	"math"
	"os"
	"strings"

	"github.com/dubhe/vibefuel/internal/config"
)

// ModelRate holds API-equivalent USD rates per 1,000,000 tokens.
type ModelRate struct {
	InputPerM      float64 `json:"input_per_m"`
	CacheReadPerM  float64 `json:"cache_read_per_m"`
	CacheWritePerM float64 `json:"cache_write_per_m"`
	OutputPerM     float64 `json:"output_per_m"`
}

type Catalog struct {
	models      map[string]ModelRate
	defaultRate ModelRate
}

// BuiltinCatalog returns public, officially documented model rates only.
// Users can override or add private/custom models via ~/.config/vibefuel/pricing.override.yaml.
func BuiltinCatalog() *Catalog {
	c := &Catalog{
		defaultRate: ModelRate{
			InputPerM:      3.00,
			CacheReadPerM:  0.30,
			CacheWritePerM: 3.75,
			OutputPerM:     15.00,
		},
		models: map[string]ModelRate{
			// Anthropic Claude public models
			"claude-opus-4-6":   {InputPerM: 5.00, CacheReadPerM: 0.50, CacheWritePerM: 6.25, OutputPerM: 25.00},
			"claude-opus-4-5":   {InputPerM: 5.00, CacheReadPerM: 0.50, CacheWritePerM: 6.25, OutputPerM: 25.00},
			"claude-opus-4-1":   {InputPerM: 15.00, CacheReadPerM: 1.50, CacheWritePerM: 18.75, OutputPerM: 75.00},
			"claude-opus-4":     {InputPerM: 15.00, CacheReadPerM: 1.50, CacheWritePerM: 18.75, OutputPerM: 75.00},
			"claude-sonnet-4-6": {InputPerM: 3.00, CacheReadPerM: 0.30, CacheWritePerM: 3.75, OutputPerM: 15.00},
			"claude-sonnet-4-5": {InputPerM: 3.00, CacheReadPerM: 0.30, CacheWritePerM: 3.75, OutputPerM: 15.00},
			"claude-sonnet-4":   {InputPerM: 3.00, CacheReadPerM: 0.30, CacheWritePerM: 3.75, OutputPerM: 15.00},
			"claude-3-7-sonnet": {InputPerM: 3.00, CacheReadPerM: 0.30, CacheWritePerM: 3.75, OutputPerM: 15.00},
			"claude-3-5-sonnet": {InputPerM: 3.00, CacheReadPerM: 0.30, CacheWritePerM: 3.75, OutputPerM: 15.00},
			"claude-haiku-4-5":  {InputPerM: 1.00, CacheReadPerM: 0.10, CacheWritePerM: 1.25, OutputPerM: 5.00},
			"claude-3-5-haiku":  {InputPerM: 0.80, CacheReadPerM: 0.08, CacheWritePerM: 1.00, OutputPerM: 4.00},

			// OpenAI / Codex public models
			"gpt-5":         {InputPerM: 1.25, CacheReadPerM: 0.125, CacheWritePerM: 1.25, OutputPerM: 10.00},
			"gpt-5-codex":   {InputPerM: 1.25, CacheReadPerM: 0.125, CacheWritePerM: 1.25, OutputPerM: 10.00},
			"gpt-5-mini":    {InputPerM: 0.25, CacheReadPerM: 0.025, CacheWritePerM: 0.25, OutputPerM: 2.00},
			"gpt-4.1":       {InputPerM: 2.00, CacheReadPerM: 0.50, CacheWritePerM: 2.00, OutputPerM: 8.00},
			"gpt-4.1-mini":  {InputPerM: 0.40, CacheReadPerM: 0.10, CacheWritePerM: 0.40, OutputPerM: 1.60},
			"gpt-4o":        {InputPerM: 2.50, CacheReadPerM: 1.25, CacheWritePerM: 2.50, OutputPerM: 10.00},
			"o3":            {InputPerM: 2.00, CacheReadPerM: 0.50, CacheWritePerM: 2.00, OutputPerM: 8.00},
			"o4-mini":       {InputPerM: 1.10, CacheReadPerM: 0.275, CacheWritePerM: 1.10, OutputPerM: 4.40},
			"codex-mini":    {InputPerM: 1.50, CacheReadPerM: 0.375, CacheWritePerM: 1.50, OutputPerM: 6.00},

			// Google Gemini public models
			"gemini-3-pro":        {InputPerM: 2.00, CacheReadPerM: 0.20, CacheWritePerM: 2.00, OutputPerM: 12.00},
			"gemini-3-flash":      {InputPerM: 0.30, CacheReadPerM: 0.03, CacheWritePerM: 0.30, OutputPerM: 2.50},
			"gemini-2.5-pro":      {InputPerM: 1.25, CacheReadPerM: 0.125, CacheWritePerM: 1.25, OutputPerM: 10.00},
			"gemini-2.5-flash":    {InputPerM: 0.15, CacheReadPerM: 0.0375, CacheWritePerM: 0.15, OutputPerM: 0.60},

			// Cursor builtin
			"cursor-composer": {InputPerM: 2.00, CacheReadPerM: 0.25, CacheWritePerM: 2.00, OutputPerM: 8.00},
		},
	}
	return c
}

func LoadCatalog(overridePath string) *Catalog {
	cat := BuiltinCatalog()
	if strings.TrimSpace(overridePath) == "" {
		return cat
	}
	raw, err := os.ReadFile(config.ExpandHome(overridePath))
	if err != nil || len(raw) == 0 {
		return cat
	}
	doc, err := config.ParseYAMLOrJSON(raw)
	if err != nil {
		return cat
	}
	modelsMap, ok := doc["models"].(map[string]any)
	if !ok {
		modelsMap = doc
	}
	for k, v := range modelsMap {
		rm, ok := v.(map[string]any)
		if !ok {
			continue
		}
		norm := NormalizeModelName(k)
		rate := cat.RateFor(norm)
		if f, ok := toFloat(rm["input_per_m"]); ok {
			rate.InputPerM = f
		}
		if f, ok := toFloat(rm["cache_read_per_m"]); ok {
			rate.CacheReadPerM = f
		}
		if f, ok := toFloat(rm["cache_write_per_m"]); ok {
			rate.CacheWritePerM = f
		}
		if f, ok := toFloat(rm["output_per_m"]); ok {
			rate.OutputPerM = f
		}
		cat.models[norm] = rate
	}
	return cat
}

func NormalizeModelName(raw string) string {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" || s == "<synthetic>" {
		return "unknown"
	}
	if idx := strings.LastIndexByte(s, '/'); idx >= 0 && idx+1 < len(s) {
		s = s[idx+1:]
	}
	s = strings.ReplaceAll(s, " ", "-")
	s = strings.ReplaceAll(s, "_", "-")

	// Strip trailing date stamps like -20250514 or -20261001
	if len(s) > 10 && s[len(s)-9] == '-' {
		tail := s[len(s)-8:]
		allDigits := true
		for i := 0; i < len(tail); i++ {
			if tail[i] < '0' || tail[i] > '9' {
				allDigits = false
				break
			}
		}
		if allDigits {
			s = s[:len(s)-9]
		}
	}

	switch {
	case strings.Contains(s, "claude") && strings.Contains(s, "opus"):
		if strings.Contains(s, "4-6") || strings.Contains(s, "4.6") {
			return "claude-opus-4-6"
		}
		if strings.Contains(s, "4-5") || strings.Contains(s, "4.5") {
			return "claude-opus-4-5"
		}
		if strings.Contains(s, "4-1") || strings.Contains(s, "4.1") {
			return "claude-opus-4-1"
		}
		return "claude-opus-4-6"
	case strings.Contains(s, "claude") && strings.Contains(s, "sonnet"):
		if strings.Contains(s, "4-6") || strings.Contains(s, "4.6") {
			return "claude-sonnet-4-6"
		}
		if strings.Contains(s, "4-5") || strings.Contains(s, "4.5") {
			return "claude-sonnet-4-5"
		}
		if strings.Contains(s, "3-7") || strings.Contains(s, "3.7") {
			return "claude-3-7-sonnet"
		}
		if strings.Contains(s, "3-5") || strings.Contains(s, "3.5") {
			return "claude-3-5-sonnet"
		}
		return "claude-sonnet-4-6"
	case strings.Contains(s, "claude") && strings.Contains(s, "haiku"):
		if strings.Contains(s, "4-5") || strings.Contains(s, "4.5") {
			return "claude-haiku-4-5"
		}
		return "claude-3-5-haiku"
	case strings.HasPrefix(s, "gpt-5") && strings.Contains(s, "mini"):
		return "gpt-5-mini"
	case strings.HasPrefix(s, "gpt-5") && strings.Contains(s, "codex"):
		return "gpt-5-codex"
	case strings.HasPrefix(s, "gpt-5"):
		return "gpt-5"
	case strings.HasPrefix(s, "gpt-4.1-mini") || strings.HasPrefix(s, "gpt-4-1-mini"):
		return "gpt-4.1-mini"
	case strings.HasPrefix(s, "gpt-4.1") || strings.HasPrefix(s, "gpt-4-1"):
		return "gpt-4.1"
	case strings.HasPrefix(s, "o3"):
		return "o3"
	case strings.HasPrefix(s, "o4-mini"):
		return "o4-mini"
	case strings.Contains(s, "gemini") && strings.Contains(s, "flash"):
		if strings.Contains(s, "2.5") || strings.Contains(s, "2-5") {
			return "gemini-2.5-flash"
		}
		return "gemini-3-flash"
	case strings.Contains(s, "gemini"):
		if strings.Contains(s, "2.5") || strings.Contains(s, "2-5") {
			return "gemini-2.5-pro"
		}
		return "gemini-3-pro"
	case strings.Contains(s, "composer"):
		return "cursor-composer"
	}
	return s
}

func (c *Catalog) RateFor(model string) ModelRate {
	norm := NormalizeModelName(model)
	if r, ok := c.models[norm]; ok {
		return r
	}
	for prefix, r := range c.models {
		if strings.HasPrefix(norm, prefix) {
			return r
		}
	}
	return c.defaultRate
}

func (c *Catalog) EstimateUSD(model string, uncachedIn, output, cacheRead, cacheWrite int64) float64 {
	r := c.RateFor(model)
	usd := (float64(uncachedIn)*r.InputPerM +
		float64(cacheRead)*r.CacheReadPerM +
		float64(cacheWrite)*r.CacheWritePerM +
		float64(output)*r.OutputPerM) / 1_000_000.0
	if usd < 0 || math.IsNaN(usd) || math.IsInf(usd, 0) {
		return 0
	}
	return math.Round(usd*10000) / 10000
}

// EstimateCacheWasteUSD estimates how much extra API-equivalent cost was burned due to
// prompt cache miss rate below a healthy 85% baseline on multi-step agent sessions.
func (c *Catalog) EstimateCacheWasteUSD(model string, uncachedIn, cacheRead int64) float64 {
	totalPrompt := uncachedIn + cacheRead
	if totalPrompt <= 10_000 {
		return 0
	}
	actualHit := float64(cacheRead) / float64(totalPrompt)
	const healthyHit = 0.85
	if actualHit >= healthyHit {
		return 0
	}
	excessUncached := float64(totalPrompt) * (healthyHit - actualHit)
	r := c.RateFor(model)
	diffPerM := r.InputPerM - r.CacheReadPerM
	if diffPerM <= 0 {
		return 0
	}
	waste := (excessUncached * diffPerM) / 1_000_000.0
	return math.Round(waste*100) / 100
}

func toFloat(v any) (float64, bool) {
	switch tv := v.(type) {
	case float64:
		return tv, true
	case int64:
		return float64(tv), true
	case int:
		return float64(tv), true
	default:
		return 0, false
	}
}
