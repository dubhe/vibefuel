package provider

import (
	"context"
	"regexp"
	"strings"
	"time"

	"github.com/dubhe/vibefuel/internal/i18n"
	"github.com/dubhe/vibefuel/internal/model"
)

type RuntimeEnv struct {
	CacheDir string
	Lang     i18n.Lang
	Loc      *time.Location
}

type Provider interface {
	ID() string
	Fetch(ctx context.Context, now time.Time, env RuntimeEnv) ([]model.PoolCard, error)
}

var nonSlugRe = regexp.MustCompile(`[^a-z0-9._-]+`)

func NormalizeEmail(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

func SafeSlug(raw string) string {
	s := nonSlugRe.ReplaceAllString(strings.ToLower(strings.TrimSpace(raw)), "_")
	s = strings.Trim(s, "_")
	if s == "" {
		return "default"
	}
	return s
}

// MaskEmail keeps the account recognizable locally while safe for screen recordings / sharing.
func MaskEmail(raw string) string {
	e := strings.TrimSpace(raw)
	at := strings.IndexByte(e, '@')
	if at <= 0 {
		return e
	}
	local := e[:at]
	domain := e[at:]
	if len(local) <= 2 {
		return local[:1] + "***" + domain
	}
	return local[:2] + "***" + domain
}

func ExtractJSONObject(raw []byte) []byte {
	start := -1
	end := -1
	for i, b := range raw {
		if b == '{' {
			start = i
			break
		}
	}
	for i := len(raw) - 1; i >= 0; i-- {
		if raw[i] == '}' {
			end = i
			break
		}
	}
	if start >= 0 && end >= start {
		return raw[start : end+1]
	}
	return raw
}
