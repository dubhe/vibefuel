package i18n

import (
	"fmt"
	"math"
	"os"
	"strings"
	"time"
)

type Lang string

const (
	LangEN Lang = "en"
	LangZH Lang = "zh-CN"
)

// ResolveLang resolves "auto", "en", or "zh-CN" using environment locale fallbacks.
// Defaults to English for global open-source distribution.
func ResolveLang(configured string) Lang {
	v := strings.ToLower(strings.TrimSpace(configured))
	switch {
	case strings.HasPrefix(v, "zh"):
		return LangZH
	case v == "en" || strings.HasPrefix(v, "en-") || strings.HasPrefix(v, "en_"):
		return LangEN
	}
	for _, envKey := range []string{"VIBEFUEL_LANG", "LC_ALL", "LC_MESSAGES", "LANG"} {
		ev := strings.ToLower(strings.TrimSpace(os.Getenv(envKey)))
		if ev == "" {
			continue
		}
		if strings.HasPrefix(ev, "zh") {
			return LangZH
		}
		if strings.HasPrefix(ev, "en") {
			return LangEN
		}
	}
	return LangEN
}

// ResolveTimezone resolves "local" or an IANA timezone name (e.g. "America/Los_Angeles").
func ResolveTimezone(configured string) *time.Location {
	tz := strings.TrimSpace(configured)
	if tz == "" || strings.EqualFold(tz, "local") || strings.EqualFold(tz, "auto") {
		if time.Local != nil {
			return time.Local
		}
		return time.UTC
	}
	if loc, err := time.LoadLocation(tz); err == nil {
		return loc
	}
	if time.Local != nil {
		return time.Local
	}
	return time.UTC
}

func T(lang Lang, en, zh string) string {
	if lang == LangZH {
		return zh
	}
	return en
}

func ClampPct(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	if v < 0 {
		return 0
	}
	if v > 100 {
		return 100
	}
	return math.Round(v*10) / 10
}

func ParseAnyTime(raw string) *time.Time {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.HasPrefix(raw, "9999-") || strings.HasPrefix(raw, "0001-") {
		return nil
	}
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05",
		"2006-01-02T15:04:05",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, raw); err == nil {
			if t.IsZero() || t.Unix() <= 0 {
				return nil
			}
			return &t
		}
	}
	return nil
}

func FormatReset(t *time.Time, now time.Time, loc *time.Location, lang Lang) (resetIn string, localStr string) {
	if t == nil || t.IsZero() || t.Unix() <= 0 {
		return "", ""
	}
	if loc == nil {
		loc = time.Local
	}
	lt := t.In(loc)
	localStr = lt.Format("01-02 15:04")
	diff := t.Sub(now)
	if diff <= 0 {
		return T(lang, "resetting", "即将重置"), localStr
	}
	totalMins := int(diff.Minutes())
	days := totalMins / (60 * 24)
	hours := (totalMins % (60 * 24)) / 60
	mins := totalMins % 60
	switch {
	case days > 0:
		if hours > 0 {
			return fmt.Sprintf("%dd%dh", days, hours), localStr
		}
		return fmt.Sprintf("%dd", days), localStr
	case hours > 0:
		if mins > 0 {
			return fmt.Sprintf("%dh%dm", hours, mins), localStr
		}
		return fmt.Sprintf("%dh", hours), localStr
	case mins > 0:
		return fmt.Sprintf("%dm", mins), localStr
	default:
		return "<1m", localStr
	}
}

// CalcWindowElapsedPct returns elapsed billing cycle percentage (0..100) for pace-vs-time comparison.
func CalcWindowElapsedPct(winID, label string, resetsAt *time.Time, now time.Time, loc *time.Location) *float64 {
	if resetsAt == nil || resetsAt.IsZero() || resetsAt.Unix() <= 0 {
		return nil
	}
	if loc == nil {
		loc = time.Local
	}
	rem := resetsAt.Sub(now)
	if rem <= 0 {
		full := 100.0
		return &full
	}

	key := strings.ToLower(winID + " " + label)
	var totalDur time.Duration
	switch {
	case strings.Contains(key, "5h"):
		totalDur = 5 * time.Hour
	case strings.Contains(key, "7d") || strings.Contains(key, "week") || strings.Contains(key, "周"):
		totalDur = 7 * 24 * time.Hour
	default:
		rtLocal := resetsAt.In(loc)
		cycleStart := rtLocal.AddDate(0, -1, 0)
		totalDur = rtLocal.Sub(cycleStart)
	}
	if totalDur <= 0 {
		return nil
	}
	elapsed := totalDur - rem
	if elapsed < 0 {
		elapsed = 0
	}
	pct := ClampPct((float64(elapsed) / float64(totalDur)) * 100.0)
	return &pct
}
