package provider

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dubhe/vibefuel/internal/config"
	"github.com/dubhe/vibefuel/internal/i18n"
)

func TestClaudePassiveHookAndFetch(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("HOME", tmp)
	cacheDir := filepath.Join(tmp, "cache")
	claudeDir := filepath.Join(tmp, ".claude")
	if err := os.MkdirAll(claudeDir, 0o700); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(claudeDir, ".credentials.json"), []byte(`{"claudeAiOauth":{"subscriptionType":"max"}}`), 0o600)
	_ = os.WriteFile(filepath.Join(tmp, ".claude.json"), []byte(`{"oauthAccount":{"emailAddress":"maker@example.com"}}`), 0o600)

	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	reset5h := now.Add(3 * time.Hour).Format(time.RFC3339)
	reset7d := now.Add(4 * 24 * time.Hour).Format(time.RFC3339)
	stdinJSON := `{"model":{"display_name":"Claude Opus 4.6"},"context_window":{"used_percentage":42},"rate_limits":{"five_hour":{"used_percentage":25,"resets_at":"` + reset5h + `"},"seven_day":{"used_percentage":40,"resets_at":"` + reset7d + `"}}}`

	statusLine := HandleClaudeStatusLineStdin([]byte(stdinJSON), cacheDir)
	if statusLine == "" {
		t.Fatalf("expected non-empty statusLine summary")
	}

	cp := NewClaudeProvider(nil)
	cards, err := cp.Fetch(context.Background(), now, RuntimeEnv{CacheDir: cacheDir, Lang: i18n.LangEN, Loc: time.UTC})
	if err != nil || len(cards) != 1 {
		t.Fatalf("expected 1 claude card, got %d (err=%v)", len(cards), err)
	}
	if cards[0].PrimaryPct != 60 || len(cards[0].Windows) != 2 {
		t.Fatalf("unexpected claude card state: %+v", cards[0])
	}
}

func TestCodexAndAntigravityAndExternalPlugin(t *testing.T) {
	tmp := t.TempDir()
	now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
	env := RuntimeEnv{CacheDir: filepath.Join(tmp, "cache"), Lang: i18n.LangEN, Loc: time.UTC}

	// 1. Codex session rate_limits
	codexHome := filepath.Join(tmp, ".codex")
	sessDir := filepath.Join(codexHome, "sessions", "2026", "12")
	_ = os.MkdirAll(sessDir, 0o700)
	_ = os.WriteFile(filepath.Join(codexHome, "auth.json"), []byte(`{"OPENAI_API_KEY":"demo"}`), 0o600)
	r5 := now.Add(2 * time.Hour).Unix()
	r7 := now.Add(5 * 24 * time.Hour).Unix()
	rolloutLine := `{"timestamp":"2026-12-08T11:55:00Z","type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":18.5,"window_minutes":300,"resets_at":` +
		formatInt(r5) + `},"secondary":{"used_percent":32.0,"window_minutes":10080,"resets_at":` + formatInt(r7) + `}}}}` + "\n"
	_ = os.WriteFile(filepath.Join(sessDir, "rollout-1.jsonl"), []byte(rolloutLine), 0o600)

	cx := NewCodexProvider(codexHome)
	cxCards, err := cx.Fetch(context.Background(), now, env)
	if err != nil || len(cxCards) != 1 || len(cxCards[0].Windows) != 2 {
		t.Fatalf("unexpected codex cards: %+v (err=%v)", cxCards, err)
	}

	// 2. Antigravity text parser + split partner pool
	agyTxt := `
Gemini Models          Five Hour Limit Remaining  82%  2026-12-08T15:00:00Z
Gemini Models          Weekly Limit Remaining     64%  2026-12-12T00:00:00Z
Claude and GPT models  Weekly Limit Remaining     70%  2026-12-12T00:00:00Z
`
	agyCard, err := ParseAgyUsageText([]byte(agyTxt), now, env)
	if err != nil {
		t.Fatalf("ParseAgyUsageText failed: %v", err)
	}
	split := splitAgyCards(agyCard, env)
	if len(split) != 2 {
		t.Fatalf("expected Gemini + Partner 2 cards, got %d", len(split))
	}

	// 3. External plugin protocol
	pluginScript := filepath.Join(tmp, "demo-plugin.sh")
	scriptBody := `#!/usr/bin/env bash
if [[ "$2" == "quota" ]]; then
  echo '[{"id":"openrouter","title":"OpenRouter","windows":[{"id":"or-month","label":"Monthly Credits","used_pct":35,"primary":true}]}]'
else
  echo '{"ts":1765190000,"session_id":"or-1","title":"Refactor UI","model":"claude-sonnet-4-6","input_tokens":2000,"cache_read":18000,"output_tokens":800}'
fi
`
	if err := os.WriteFile(pluginScript, []byte(scriptBody), 0o755); err != nil {
		t.Fatal(err)
	}
	epCfg := config.ExternalProviderConfig{
		ID:          "openrouter",
		MenuKey:     "OR",
		Command:     []string{pluginScript},
		IntervalSec: 30,
	}
	ep := NewExternalPluginProvider(epCfg)
	epCards, err := ep.Fetch(context.Background(), now, env)
	if err != nil || len(epCards) != 1 || epCards[0].PrimaryPct != 65 {
		t.Fatalf("unexpected external plugin cards: %+v (err=%v)", epCards, err)
	}
	evs, err := FetchExternalPluginEvents(context.Background(), epCfg, 0)
	if err != nil || len(evs) != 1 || evs[0].CacheRead != 18000 {
		t.Fatalf("unexpected external plugin events: %+v (err=%v)", evs, err)
	}
}

func formatInt(v int64) string {
	return time.Unix(v, 0).UTC().Format("2006")[:0] + strconvInt(v)
}

func strconvInt(v int64) string {
	if v == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}
