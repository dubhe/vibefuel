package archive

import (
	"os"
	"path/filepath"
	"testing"
)

func TestSyncLocalVaultIncrementalAndRetention(t *testing.T) {
	home := t.TempDir()
	vault := filepath.Join(t.TempDir(), "vault")

	// 1. Seed Claude Code, Codex, and Antigravity session files
	claudeSess := filepath.Join(home, ".claude", "projects", "demo-app", "sess-001.jsonl")
	if err := os.MkdirAll(filepath.Dir(claudeSess), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(claudeSess, []byte(`{"type":"user","text":"hello claude"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	codexSess := filepath.Join(home, ".codex", "sessions", "2026", "12", "rollout-1.jsonl")
	if err := os.MkdirAll(filepath.Dir(codexSess), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(codexSess, []byte(`{"type":"event","tokens":1200}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	agySess := filepath.Join(home, ".gemini", "antigravity", "brain", "conv-1", "transcript.jsonl")
	if err := os.MkdirAll(filepath.Dir(agySess), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(agySess, []byte(`{"step":1,"summary":"ok"}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	// First sync should copy all 3 files
	sum1, err := SyncLocalVault(SyncOptions{
		HomeDir:   home,
		HostLabel: "MacBook Pro (M4)",
		VaultDir:  vault,
	})
	if err != nil {
		t.Fatalf("SyncLocalVault 1 failed: %v", err)
	}
	if sum1.CopiedFiles != 3 {
		t.Fatalf("expected 3 copied files on initial sync, got %d", sum1.CopiedFiles)
	}

	// Second sync without modifications should skip all 3 files
	sum2, err := SyncLocalVault(SyncOptions{
		HomeDir:   home,
		HostLabel: "MacBook Pro (M4)",
		VaultDir:  vault,
	})
	if err != nil {
		t.Fatalf("SyncLocalVault 2 failed: %v", err)
	}
	if sum2.CopiedFiles != 0 || sum2.SkippedUnchanged != 3 {
		t.Fatalf("expected 0 copied / 3 skipped on second sync, got copied=%d skipped=%d", sum2.CopiedFiles, sum2.SkippedUnchanged)
	}

	// Simulate Claude Code 30-day automatic purge deleting source transcript
	if err := os.Remove(claudeSess); err != nil {
		t.Fatal(err)
	}
	if _, err := SyncLocalVault(SyncOptions{
		HomeDir:   home,
		HostLabel: "MacBook Pro (M4)",
		VaultDir:  vault,
	}); err != nil {
		t.Fatalf("SyncLocalVault 3 failed: %v", err)
	}

	// Verify archived transcript is still preserved in the vault!
	status, err := InspectVault(vault)
	if err != nil {
		t.Fatalf("InspectVault failed: %v", err)
	}
	if status.TotalHosts != 1 || status.TotalFiles != 3 {
		t.Fatalf("expected archived session to survive 30-day source purge (3 files), got hosts=%d files=%d", status.TotalHosts, status.TotalFiles)
	}
}
