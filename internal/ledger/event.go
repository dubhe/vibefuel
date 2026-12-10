package ledger

import (
	"bufio"
	"io"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

type RawEvent struct {
	Timestamp       time.Time `json:"ts"`
	Host            string    `json:"host"`
	Provider        string    `json:"provider"` // "claude" | "codex" | "cursor" | "antigravity" | "plugin:<id>"
	Tool            string    `json:"tool"`
	Source          string    `json:"source"`
	SessionID       string    `json:"session_id"`
	ParentSessionID string    `json:"parent_id,omitempty"`
	SessionTitle    string    `json:"title,omitempty"`
	IsSubagent      bool      `json:"is_subagent,omitempty"`
	Model           string    `json:"model"`
	UncachedIn      int64     `json:"uncached_in"`
	CacheRead       int64     `json:"cache_read"`
	CacheWrite      int64     `json:"cache_write"`
	Output          int64     `json:"output"`
	Turns           int       `json:"turns"`
	Reqs            int       `json:"reqs"`
	DurationMs      int64     `json:"dur_ms,omitempty"`
	ExplicitUSD     float64   `json:"explicit_usd,omitempty"`
	CacheUnreported bool      `json:"cache_unreported,omitempty"`
}

// PeerExportBundle is written to `<peers_dir>/<hostname>.json` for multi-Mac / SSH DevBox sync.
type PeerExportBundle struct {
	Host      string     `json:"host"`
	UpdatedAt time.Time  `json:"updated_at"`
	Events    []RawEvent `json:"events"`
}

var (
	xmlTagStripRe = regexp.MustCompile(`<[^>]+>`)
	wsCollapseRe  = regexp.MustCompile(`\s+`)
	uuidExtractRe = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
)

func newLargeScanner(r io.Reader) *bufio.Scanner {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64*1024), 8*1024*1024)
	return sc
}

func walkFilesWithSuffix(root string, suffixes ...string) []string {
	if strings.TrimSpace(root) == "" {
		return nil
	}
	var out []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		for _, sfx := range suffixes {
			if strings.HasSuffix(p, sfx) {
				out = append(out, p)
				break
			}
		}
		return nil
	})
	return out
}

func CleanPromptTitle(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if idx := strings.Index(s, "<USER_REQUEST>"); idx >= 0 {
		s = s[idx+len("<USER_REQUEST>"):]
		if end := strings.Index(s, "</USER_REQUEST>"); end >= 0 {
			s = s[:end]
		}
	}
	s = xmlTagStripRe.ReplaceAllString(s, " ")
	s = wsCollapseRe.ReplaceAllString(s, " ")
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > 72 {
		runes := []rune(s)
		s = string(runes[:72]) + "…"
	}
	return s
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
