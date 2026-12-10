package archive

import (
	"bufio"
	"bytes"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

const maxSingleSessionBytes = 64 << 20 // 64 MiB safety ceiling per transcript file

var reSafeSegment = regexp.MustCompile(`[^a-zA-Z0-9._-]+`)

type SyncOptions struct {
	HomeDir    string
	HostLabel  string
	VaultDir   string
	ClaudeDirs []string
	CodexHome  string
}

type ToolStats struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
}

type SyncSummary struct {
	VaultDir         string               `json:"vault_dir"`
	Host             string               `json:"host"`
	SyncedAt         string               `json:"synced_at"`
	CopiedFiles      int                  `json:"copied_files"`
	ExportedCursor   int                  `json:"exported_cursor"`
	SkippedUnchanged int                  `json:"skipped_unchanged"`
	BytesWritten     int64                `json:"bytes_written"`
	ByTool           map[string]ToolStats `json:"by_tool"`
}

type HostVaultStatus struct {
	Host         string               `json:"host"`
	Files        int                  `json:"files"`
	Bytes        int64                `json:"bytes"`
	LastSyncAt   string               `json:"last_sync_at,omitempty"`
	NewestFileAt string               `json:"newest_file_at,omitempty"`
	ByTool       map[string]ToolStats `json:"by_tool"`
}

type VaultStatus struct {
	VaultDir    string            `json:"vault_dir"`
	GeneratedAt string            `json:"generated_at"`
	TotalHosts  int               `json:"total_hosts"`
	TotalFiles  int               `json:"total_files"`
	TotalBytes  int64             `json:"total_bytes"`
	Hosts       []HostVaultStatus `json:"hosts"`
}

type hostManifest struct {
	Host        string `json:"host"`
	LastSyncAt  string `json:"last_sync_at"`
	CopiedFiles int    `json:"copied_files"`
	BytesSynced int64  `json:"bytes_synced"`
}

func DefaultVaultDir(homeDir, configuredDest string) string {
	if d := strings.TrimSpace(configuredDest); d != "" {
		return expandHomeWith(homeDir, d)
	}
	if env := strings.TrimSpace(os.Getenv("VIBEFUEL_VAULT_DIR")); env != "" {
		return expandHomeWith(homeDir, env)
	}
	if strings.TrimSpace(homeDir) == "" {
		homeDir, _ = os.UserHomeDir()
	}
	return filepath.Join(homeDir, ".local", "share", "vibefuel", "session-vault")
}

func expandHomeWith(homeDir, p string) string {
	p = strings.TrimSpace(p)
	if p == "~" {
		return homeDir
	}
	if strings.HasPrefix(p, "~/") {
		return filepath.Join(homeDir, p[2:])
	}
	return p
}

func SanitizeSegment(raw string) string {
	s := strings.TrimSpace(raw)
	s = reSafeSegment.ReplaceAllString(s, "_")
	s = strings.Trim(s, "._-")
	if s == "" || s == "." || s == ".." {
		return "local-host"
	}
	if len(s) > 64 {
		s = s[:64]
	}
	return s
}

// SyncLocalVault incrementally consolidates local AI coding transcripts across
// Claude Code, OpenAI Codex, Google Antigravity, and Cursor (CLI + IDE SQLite -> JSONL)
// into <vaultDir>/<host>/<tool>/... without ever deleting previously archived sessions.
func SyncLocalVault(opts SyncOptions) (SyncSummary, error) {
	home := strings.TrimSpace(opts.HomeDir)
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	if home == "" {
		return SyncSummary{}, errors.New("cannot resolve home directory for session archive")
	}
	vaultDir := DefaultVaultDir(home, opts.VaultDir)
	host := SanitizeSegment(opts.HostLabel)
	hostRoot := filepath.Join(vaultDir, host)
	if err := os.MkdirAll(hostRoot, 0o700); err != nil {
		return SyncSummary{}, fmt.Errorf("create vault directory: %w", err)
	}

	nowStr := time.Now().UTC().Format(time.RFC3339)
	sum := SyncSummary{
		VaultDir: vaultDir,
		Host:     host,
		SyncedAt: nowStr,
		ByTool:   map[string]ToolStats{},
	}

	// 1. Claude Code (~/.claude and ~/.claude-* -> projects/**/*.jsonl)
	claudeRoots := discoverClaudeRoots(home, opts.ClaudeDirs)
	for _, cr := range claudeRoots {
		tag := SanitizeSegment(strings.TrimPrefix(filepath.Base(cr), "."))
		projDir := filepath.Join(cr, "projects")
		syncTreeIncremental(projDir, filepath.Join(hostRoot, "claude", tag), []string{".jsonl"}, &sum, "claude")
	}

	// 2. OpenAI Codex (~/.codex/sessions/**/*.{jsonl,jsonl.zst})
	codexHome := strings.TrimSpace(opts.CodexHome)
	if codexHome == "" {
		codexHome = filepath.Join(home, ".codex")
	} else {
		codexHome = expandHomeWith(home, codexHome)
	}
	syncTreeIncremental(filepath.Join(codexHome, "sessions"), filepath.Join(hostRoot, "codex", "sessions"), []string{".jsonl", ".jsonl.zst"}, &sum, "codex")

	// 3. Google Antigravity / Gemini (~/.gemini/antigravity*/brain/**/*.{jsonl,json,md})
	geminiRoot := filepath.Join(home, ".gemini")
	if ents, err := os.ReadDir(geminiRoot); err == nil {
		for _, ent := range ents {
			if !ent.IsDir() || !strings.HasPrefix(ent.Name(), "antigravity") {
				continue
			}
			tag := SanitizeSegment(ent.Name())
			brainDir := filepath.Join(geminiRoot, ent.Name(), "brain")
			syncTreeIncremental(brainDir, filepath.Join(hostRoot, "antigravity", tag), []string{".jsonl", ".json", ".md"}, &sum, "antigravity")
		}
	}

	// 4. Cursor CLI (store.db) & Cursor IDE (state.vscdb) -> clean per-session .jsonl
	exportCursorCLIToVault(home, filepath.Join(hostRoot, "cursor", "cli"), &sum)
	exportCursorIDEToVault(home, filepath.Join(hostRoot, "cursor", "ide"), &sum)

	// Persist host sync manifest
	mf := hostManifest{
		Host:        host,
		LastSyncAt:  nowStr,
		CopiedFiles: sum.CopiedFiles + sum.ExportedCursor,
		BytesSynced: sum.BytesWritten,
	}
	if b, err := json.MarshalIndent(mf, "", "  "); err == nil {
		_ = os.WriteFile(filepath.Join(hostRoot, ".manifest.json"), b, 0o600)
	}

	return sum, nil
}

func discoverClaudeRoots(home string, explicit []string) []string {
	if len(explicit) > 0 {
		var out []string
		for _, d := range explicit {
			p := expandHomeWith(home, d)
			if st, err := os.Stat(p); err == nil && st.IsDir() {
				out = append(out, p)
			}
		}
		return out
	}
	var out []string
	seen := map[string]bool{}
	def := filepath.Join(home, ".claude")
	if st, err := os.Stat(def); err == nil && st.IsDir() {
		seen[def] = true
		out = append(out, def)
	}
	if ents, err := os.ReadDir(home); err == nil {
		for _, ent := range ents {
			if !ent.IsDir() || !strings.HasPrefix(ent.Name(), ".claude-") {
				continue
			}
			p := filepath.Join(home, ent.Name())
			if !seen[p] {
				seen[p] = true
				out = append(out, p)
			}
		}
	}
	return out
}

func hasAllowedSuffix(name string, exts []string) bool {
	low := strings.ToLower(name)
	for _, ext := range exts {
		if strings.HasSuffix(low, ext) {
			return true
		}
	}
	return false
}

func syncTreeIncremental(srcRoot, dstRoot string, exts []string, sum *SyncSummary, tool string) {
	st, err := os.Stat(srcRoot)
	if err != nil || !st.IsDir() {
		return
	}
	_ = filepath.WalkDir(srcRoot, func(p string, d os.DirEntry, werr error) error {
		if werr != nil {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return nil
		}
		if d.IsDir() {
			base := d.Name()
			if base == ".git" || base == "node_modules" || base == "cache" || base == "Cache" {
				return filepath.SkipDir
			}
			return nil
		}
		if !hasAllowedSuffix(d.Name(), exts) {
			return nil
		}
		fi, ierr := d.Info()
		if ierr != nil || fi.Size() <= 0 || fi.Size() > maxSingleSessionBytes {
			return nil
		}
		rel, rerr := filepath.Rel(srcRoot, p)
		if rerr != nil || strings.HasPrefix(rel, "..") {
			return nil
		}
		dst := filepath.Join(dstRoot, rel)
		if dfi, derr := os.Stat(dst); derr == nil && !dfi.IsDir() {
			// Skip if destination already has >= size and mtime is up-to-date
			if dfi.Size() == fi.Size() && !fi.ModTime().After(dfi.ModTime().Add(time.Second)) {
				sum.SkippedUnchanged++
				addToolStat(sum.ByTool, tool, 1, dfi.Size())
				return nil
			}
		}
		written, cerr := copyFileAtomic(p, dst, fi.ModTime())
		if cerr == nil {
			sum.CopiedFiles++
			sum.BytesWritten += written
			addToolStat(sum.ByTool, tool, 1, written)
		}
		return nil
	})
}

func addToolStat(m map[string]ToolStats, tool string, files int, bytes int64) {
	cur := m[tool]
	cur.Files += files
	cur.Bytes += bytes
	m[tool] = cur
}

func copyFileAtomic(src, dst string, mtime time.Time) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return 0, err
	}
	in, err := os.Open(src)
	if err != nil {
		return 0, err
	}
	defer in.Close()

	tmp := fmt.Sprintf("%s.tmp.%d", dst, os.Getpid())
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	n, cerr := io.Copy(out, io.LimitReader(in, maxSingleSessionBytes))
	closeErr := out.Close()
	if cerr != nil {
		_ = os.Remove(tmp)
		return 0, cerr
	}
	if closeErr != nil {
		_ = os.Remove(tmp)
		return 0, closeErr
	}
	if !mtime.IsZero() {
		_ = os.Chtimes(tmp, mtime, mtime)
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return 0, err
	}
	return n, nil
}

func writeJSONLAtomic(dst string, srcMtime time.Time, writeFn func(w *bufio.Writer) error) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return 0, err
	}
	tmp := fmt.Sprintf("%s.tmp.%d", dst, os.Getpid())
	f, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return 0, err
	}
	bw := bufio.NewWriterSize(f, 64*1024)
	if err := writeFn(bw); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return 0, err
	}
	if err := bw.Flush(); err != nil {
		_ = f.Close()
		_ = os.Remove(tmp)
		return 0, err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmp)
		return 0, err
	}
	if !srcMtime.IsZero() {
		_ = os.Chtimes(tmp, srcMtime, srcMtime)
	}
	fi, _ := os.Stat(tmp)
	var sz int64
	if fi != nil {
		sz = fi.Size()
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return 0, err
	}
	return sz, nil
}

func exportCursorCLIToVault(home, dstRoot string, sum *SyncSummary) {
	sqliteBin, err := exec.LookPath("sqlite3")
	if err != nil || sqliteBin == "" {
		return
	}
	chatsRoot := filepath.Join(home, ".cursor", "chats")
	wsDirs, err := os.ReadDir(chatsRoot)
	if err != nil {
		return
	}
	for _, ws := range wsDirs {
		if !ws.IsDir() || ws.Type()&os.ModeSymlink != 0 {
			continue
		}
		wsHash := SanitizeSegment(ws.Name())
		agentDirs, err := os.ReadDir(filepath.Join(chatsRoot, ws.Name()))
		if err != nil {
			continue
		}
		for _, ag := range agentDirs {
			if !ag.IsDir() || ag.Type()&os.ModeSymlink != 0 {
				continue
			}
			dbPath := filepath.Join(chatsRoot, ws.Name(), ag.Name(), "store.db")
			fi, serr := os.Stat(dbPath)
			if serr != nil || fi.IsDir() || fi.Size() <= 0 {
				continue
			}
			mt := fi.ModTime()
			if wfi, werr := os.Stat(dbPath + "-wal"); werr == nil && wfi.ModTime().After(mt) {
				mt = wfi.ModTime()
			}
			agentID := SanitizeSegment(ag.Name())
			dst := filepath.Join(dstRoot, wsHash, agentID+".jsonl")
			if dfi, derr := os.Stat(dst); derr == nil && dfi.Size() > 0 && !mt.After(dfi.ModTime().Add(time.Second)) {
				sum.SkippedUnchanged++
				addToolStat(sum.ByTool, "cursor", 1, dfi.Size())
				continue
			}

			metaOut, _ := exec.Command(sqliteBin, "-readonly", "-json", dbPath, "SELECT key, value FROM meta LIMIT 4").Output()
			var metaRows []struct {
				Key   string `json:"key"`
				Value string `json:"value"`
			}
			_ = json.Unmarshal(metaOut, &metaRows)
			var decodedMeta json.RawMessage
			for _, r := range metaRows {
				if rawHex, herr := hex.DecodeString(strings.TrimSpace(r.Value)); herr == nil && json.Valid(rawHex) {
					decodedMeta = json.RawMessage(rawHex)
					break
				}
			}

			blobsOut, berr := exec.Command(sqliteBin, "-readonly", "-json", dbPath,
				"SELECT id, CAST(data AS TEXT) AS txt FROM blobs WHERE substr(data, 1, 1) = X'7B' ORDER BY rowid ASC").Output()
			if berr != nil && len(blobsOut) == 0 {
				continue
			}
			var blobRows []struct {
				ID  string `json:"id"`
				Txt string `json:"txt"`
			}
			if len(bytes.TrimSpace(blobsOut)) > 0 {
				_ = json.Unmarshal(blobsOut, &blobRows)
			}
			if len(blobRows) == 0 && len(decodedMeta) == 0 {
				continue
			}

			written, werr := writeJSONLAtomic(dst, mt, func(bw *bufio.Writer) error {
				hdr := struct {
					Type          string          `json:"type"`
					AgentID       string          `json:"agent_id"`
					WorkspaceHash string          `json:"workspace_hash"`
					Meta          json.RawMessage `json:"meta,omitempty"`
				}{
					Type:          "session_meta",
					AgentID:       agentID,
					WorkspaceHash: wsHash,
					Meta:          decodedMeta,
				}
				hb, merr := json.Marshal(hdr)
				if merr != nil {
					return merr
				}
				if _, err := bw.Write(hb); err != nil {
					return err
				}
				if err := bw.WriteByte('\n'); err != nil {
					return err
				}
				for _, br := range blobRows {
					raw := []byte(br.Txt)
					if !json.Valid(raw) {
						continue
					}
					var cb bytes.Buffer
					if json.Compact(&cb, raw) != nil {
						continue
					}
					rec := struct {
						Type string          `json:"type"`
						ID   string          `json:"id"`
						Data json.RawMessage `json:"data"`
					}{
						Type: "message_blob",
						ID:   br.ID,
						Data: json.RawMessage(cb.Bytes()),
					}
					rb, merr := json.Marshal(rec)
					if merr != nil {
						continue
					}
					if _, err := bw.Write(rb); err != nil {
						return err
					}
					if err := bw.WriteByte('\n'); err != nil {
						return err
					}
				}
				return nil
			})
			if werr == nil {
				sum.ExportedCursor++
				sum.BytesWritten += written
				addToolStat(sum.ByTool, "cursor", 1, written)
			}
		}
	}
}

func exportCursorIDEToVault(home, dstRoot string, sum *SyncSummary) {
	sqliteBin, err := exec.LookPath("sqlite3")
	if err != nil || sqliteBin == "" {
		return
	}
	dbCandidates := []string{
		filepath.Join(home, "Library", "Application Support", "Cursor", "User", "globalStorage", "state.vscdb"),
		filepath.Join(home, ".config", "Cursor", "User", "globalStorage", "state.vscdb"),
	}
	for _, dbPath := range dbCandidates {
		fi, serr := os.Stat(dbPath)
		if serr != nil || fi.IsDir() || fi.Size() <= 0 {
			continue
		}
		mt := fi.ModTime()
		if wfi, werr := os.Stat(dbPath + "-wal"); werr == nil && wfi.ModTime().After(mt) {
			mt = wfi.ModTime()
		}
		markerPath := filepath.Join(dstRoot, ".state_vscdb_marker")
		if mfi, merr := os.Stat(markerPath); merr == nil && !mt.After(mfi.ModTime().Add(time.Second)) {
			sum.SkippedUnchanged++
			continue
		}

		tblOut, terr := exec.Command(sqliteBin, "-readonly", dbPath,
			"SELECT name FROM sqlite_master WHERE type='table' AND name='cursorDiskKV'").Output()
		if terr != nil || !strings.Contains(string(tblOut), "cursorDiskKV") {
			continue
		}
		compOut, cerr := exec.Command(sqliteBin, "-readonly", "-json", dbPath,
			"SELECT key, value FROM cursorDiskKV WHERE key LIKE 'composerData:%'").Output()
		if cerr != nil || len(bytes.TrimSpace(compOut)) == 0 {
			continue
		}
		var compRows []struct {
			Key   string `json:"key"`
			Value string `json:"value"`
		}
		if json.Unmarshal(compOut, &compRows) != nil {
			continue
		}
		bubOut, _ := exec.Command(sqliteBin, "-readonly", "-json", dbPath,
			"SELECT key, value FROM cursorDiskKV WHERE key LIKE 'bubbleId:%'").Output()
		var bubRows []struct {
			Key   string `json:"key"`
			Value string `json:"value"`
		}
		if len(bytes.TrimSpace(bubOut)) > 0 {
			_ = json.Unmarshal(bubOut, &bubRows)
		}
		type kvPair struct {
			Key   string
			Value string
		}
		bubblesByComp := map[string][]kvPair{}
		for _, b := range bubRows {
			parts := strings.SplitN(b.Key, ":", 3)
			if len(parts) >= 2 && parts[1] != "" {
				bubblesByComp[parts[1]] = append(bubblesByComp[parts[1]], kvPair{Key: b.Key, Value: b.Value})
			}
		}

		for _, cr := range compRows {
			compID := strings.TrimPrefix(cr.Key, "composerData:")
			safeID := SanitizeSegment(compID)
			if safeID == "" || !json.Valid([]byte(cr.Value)) {
				continue
			}
			dst := filepath.Join(dstRoot, safeID+".jsonl")
			bubs := bubblesByComp[compID]
			sort.Slice(bubs, func(i, j int) bool { return bubs[i].Key < bubs[j].Key })

			written, werr := writeJSONLAtomic(dst, mt, func(bw *bufio.Writer) error {
				var cComp bytes.Buffer
				if json.Compact(&cComp, []byte(cr.Value)) != nil {
					return nil
				}
				rec := struct {
					Type       string          `json:"type"`
					ComposerID string          `json:"composer_id"`
					Data       json.RawMessage `json:"data"`
				}{
					Type:       "composer",
					ComposerID: compID,
					Data:       json.RawMessage(cComp.Bytes()),
				}
				b, merr := json.Marshal(rec)
				if merr != nil {
					return merr
				}
				if _, err := bw.Write(b); err != nil {
					return err
				}
				if err := bw.WriteByte('\n'); err != nil {
					return err
				}
				for _, bb := range bubs {
					if !json.Valid([]byte(bb.Value)) {
						continue
					}
					var cb bytes.Buffer
					if json.Compact(&cb, []byte(bb.Value)) != nil {
						continue
					}
					brec := struct {
						Type string          `json:"type"`
						Key  string          `json:"key"`
						Data json.RawMessage `json:"data"`
					}{
						Type: "bubble",
						Key:  bb.Key,
						Data: json.RawMessage(cb.Bytes()),
					}
					bo, merr := json.Marshal(brec)
					if merr != nil {
						continue
					}
					if _, err := bw.Write(bo); err != nil {
						return err
					}
					if err := bw.WriteByte('\n'); err != nil {
						return err
					}
				}
				return nil
			})
			if werr == nil {
				sum.ExportedCursor++
				sum.BytesWritten += written
				addToolStat(sum.ByTool, "cursor", 1, written)
			}
		}
		_ = os.MkdirAll(dstRoot, 0o700)
		_ = os.WriteFile(markerPath, []byte(mt.UTC().Format(time.RFC3339)+"\n"), 0o600)
		_ = os.Chtimes(markerPath, mt, mt)
	}
}

func InspectVault(vaultDir string) (VaultStatus, error) {
	out := VaultStatus{
		VaultDir:    vaultDir,
		GeneratedAt: time.Now().UTC().Format(time.RFC3339),
		Hosts:       []HostVaultStatus{},
	}
	ents, err := os.ReadDir(vaultDir)
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return out, err
	}
	for _, ent := range ents {
		if !ent.IsDir() || strings.HasPrefix(ent.Name(), ".") {
			continue
		}
		hostDir := filepath.Join(vaultDir, ent.Name())
		hs := HostVaultStatus{
			Host:   ent.Name(),
			ByTool: map[string]ToolStats{},
		}
		if raw, merr := os.ReadFile(filepath.Join(hostDir, ".manifest.json")); merr == nil {
			var mf hostManifest
			if json.Unmarshal(raw, &mf) == nil {
				hs.LastSyncAt = mf.LastSyncAt
			}
		}
		var newest time.Time
		_ = filepath.WalkDir(hostDir, func(p string, d os.DirEntry, werr error) error {
			if werr != nil || d.IsDir() || strings.HasPrefix(d.Name(), ".") || strings.Contains(d.Name(), ".tmp.") {
				return nil
			}
			fi, ierr := d.Info()
			if ierr != nil {
				return nil
			}
			rel, rerr := filepath.Rel(hostDir, p)
			if rerr != nil {
				return nil
			}
			tool := strings.Split(filepath.ToSlash(rel), "/")[0]
			hs.Files++
			hs.Bytes += fi.Size()
			addToolStat(hs.ByTool, tool, 1, fi.Size())
			if fi.ModTime().After(newest) {
				newest = fi.ModTime()
			}
			return nil
		})
		if !newest.IsZero() {
			hs.NewestFileAt = newest.UTC().Format(time.RFC3339)
		}
		if hs.Files > 0 || hs.LastSyncAt != "" {
			out.Hosts = append(out.Hosts, hs)
			out.TotalHosts++
			out.TotalFiles += hs.Files
			out.TotalBytes += hs.Bytes
		}
	}
	sort.Slice(out.Hosts, func(i, j int) bool { return out.Hosts[i].Host < out.Hosts[j].Host })
	return out, nil
}
