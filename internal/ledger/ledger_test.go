package ledger

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dubhe/vibefuel/internal/config"
	"github.com/dubhe/vibefuel/internal/pricing"
)

func TestLedgerMultiSourceAndLowCacheAnomaly(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	t.Setenv("VIBEFUEL_CACHE_DIR", filepath.Join(tmp, "cache"))

	// 1. Create a Claude Code session with low cache hit (<55% across 4 steps) to trigger Cache-Drain Alert
	claudeProj := filepath.Join(tmp, ".claude", "projects", "my-saas")
	if err := os.MkdirAll(claudeProj, 0o700); err != nil {
		t.Fatal(err)
	}
	claudeLog := `{"type":"user","timestamp":"2026-12-08T10:00:00Z","sessionId":"s-lowcache","message":{"content":"Build landing page"}}
{"type":"assistant","timestamp":"2026-12-08T10:00:05Z","sessionId":"s-lowcache","message":{"id":"m1","model":"claude-opus-4-6","usage":{"input_tokens":30000,"cache_read_input_tokens":5000,"cache_creation_input_tokens":2000,"output_tokens":1200}}}
{"type":"assistant","timestamp":"2026-12-08T10:01:05Z","sessionId":"s-lowcache","message":{"id":"m2","model":"claude-opus-4-6","usage":{"input_tokens":35000,"cache_read_input_tokens":4000,"cache_creation_input_tokens":1000,"output_tokens":900}}}
{"type":"assistant","timestamp":"2026-12-08T10:02:05Z","sessionId":"s-lowcache","message":{"id":"m3","model":"claude-opus-4-6","usage":{"input_tokens":40000,"cache_read_input_tokens":6000,"cache_creation_input_tokens":1000,"output_tokens":1100}}}
`
	if err := os.WriteFile(filepath.Join(claudeProj, "s-lowcache.jsonl"), []byte(claudeLog), 0o600); err != nil {
		t.Fatal(err)
	}

	// 2. Create a Codex session with forked cumulative delta check
	codexSess := filepath.Join(tmp, ".codex", "sessions", "2026", "12")
	_ = os.MkdirAll(codexSess, 0o700)
	codexLog := `{"timestamp":"2026-12-08T10:10:00Z","type":"session_meta","payload":{"id":"cdx-1","cwd":"/Users/alice/app"}}
{"timestamp":"2026-12-08T10:10:01Z","type":"turn_context","payload":{"model":"gpt-5-codex"}}
{"timestamp":"2026-12-08T10:10:02Z","type":"event_msg","payload":{"type":"user_message","message":"Fix auth middleware"}}
{"timestamp":"2026-12-08T10:10:10Z","type":"event_msg","payload":{"type":"token_count","info":{"total_token_usage":{"input_tokens":20000,"cached_input_tokens":18000,"output_tokens":500,"total_tokens":20500},"last_token_usage":{"input_tokens":20000,"cached_input_tokens":18000,"output_tokens":500,"total_tokens":20500}}}}
`
	_ = os.WriteFile(filepath.Join(codexSess, "rollout-1.jsonl"), []byte(codexLog), 0o600)

	cfg := config.Default()
	cfg.General.Timezone = "UTC"
	cfg.General.Language = "en"
	cfg.General.HostLabel = "macbook-pro"

	sc := NewScanner(cfg, pricing.BuiltinCatalog())
	now := time.Date(2026, 12, 8, 14, 0, 0, 0, time.UTC)
	rep := sc.BuildReport(context.Background(), now, FilterOptions{})

	today := rep.Windows["today"]
	if today.SessionCount != 2 {
		t.Fatalf("expected 2 sessions today, got %d", today.SessionCount)
	}
	if len(today.LowCacheSessions) != 1 || today.LowCacheSessions[0].WastedUSD <= 0 {
		t.Fatalf("expected 1 low-cache anomaly with positive WastedUSD, got %+v", today.LowCacheSessions)
	}
	// Verify Codex uncached input = 20000 - 18000 = 2000 (not 20000!)
	var foundCodex bool
	for _, s := range today.Sessions {
		if s.Provider == "codex" {
			foundCodex = true
			if s.Totals.UncachedIn != 2000 || s.Totals.CacheRead != 18000 {
				t.Fatalf("codex cached_input_tokens delta wrong: %+v", s.Totals)
			}
		}
	}
	if !foundCodex {
		t.Fatalf("codex session missing from report")
	}
}
