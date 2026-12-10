package ledger

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dubhe/vibefuel/internal/config"
	"github.com/dubhe/vibefuel/internal/i18n"
	"github.com/dubhe/vibefuel/internal/pricing"
	"github.com/dubhe/vibefuel/internal/provider"
)

type agyStepEntry struct {
	dt        time.Time
	model     string
	in        int64
	out       int64
	cache     int64
	turnStart bool
}

type agyCachedFile struct {
	mtimeNano int64
	size      int64
	title     string
	steps     []agyStepEntry
}

func (s *Scanner) scanCursorEvents(host string, loc *time.Location) []RawEvent {
	raw, err := os.ReadFile(provider.CursorCacheFile(s.cfg.CacheDir))
	if err != nil || len(raw) == 0 {
		return nil
	}
	var store provider.CursorEventsStore
	if json.Unmarshal(raw, &store) != nil || len(store.Events) == 0 {
		return nil
	}
	out := make([]RawEvent, 0, len(store.Events))
	for _, ev := range store.Events {
		uIn := max64(0, ev.InputTokens)
		cRead := max64(0, ev.CacheRead)
		cWrite := max64(0, ev.CacheWrite)
		outTok := max64(0, ev.OutputTokens)
		if uIn+cRead+cWrite+outTok <= 0 {
			continue
		}
		dt := time.UnixMilli(ev.TimestampMs).In(loc)
		mod := pricing.NormalizeModelName(ev.Model)
		if mod == "unknown" {
			mod = "cursor-composer"
		}
		sid := strings.TrimSpace(ev.ConversationID)
		title := fmt.Sprintf("Cursor · %s (%s)", mod, dt.Format("01-02"))
		if sid == "" {
			sid = fmt.Sprintf("day-%s-%s", dt.Format("2006-01-02"), mod)
		}
		out = append(out, RawEvent{
			Timestamp:    dt,
			Host:         host,
			Provider:     "cursor",
			Tool:         "Cursor IDE",
			Source:       "Cursor Subscription",
			SessionID:    "cursor:" + sid,
			SessionTitle: title,
			Model:        mod,
			UncachedIn:   uIn,
			CacheRead:    cRead,
			CacheWrite:   cWrite,
			Output:       outTok,
			Reqs:         1,
			ExplicitUSD:  ev.Cents / 100.0,
		})
	}
	return out
}

func (s *Scanner) scanAntigravityEvents(host string, loc *time.Location) []RawEvent {
	home := config.ResolveHomeDir()
	matches, _ := filepath.Glob(filepath.Join(home, ".gemini", "antigravity*", "brain", "*", ".system_generated", "logs", "transcript.jsonl"))
	if len(matches) == 0 {
		return nil
	}

	var out []RawEvent
	for _, fp := range matches {
		st, err := os.Stat(fp)
		if err != nil || st.Size() == 0 {
			continue
		}
		cached, ok := s.agyCache[fp]
		if !ok || cached.mtimeNano != st.ModTime().UnixNano() || cached.size != st.Size() {
			cached = parseAgyTranscript(fp, st.ModTime().UnixNano(), st.Size(), loc)
			s.agyCache[fp] = cached
		}
		if len(cached.steps) == 0 {
			continue
		}
		// Extract conversation UUID directory name: .../brain/<conv-id>/.system_generated/logs/transcript.jsonl
		convDir := filepath.Base(filepath.Dir(filepath.Dir(filepath.Dir(fp))))
		title := cached.title
		if title == "" {
			title = "Antigravity Session " + convDir[:minInt(8, len(convDir))]
		}
		for _, step := range cached.steps {
			mod := step.model
			if mod == "" {
				mod = "gemini-3-pro"
			}
			turns := 0
			if step.turnStart {
				turns = 1
			}
			out = append(out, RawEvent{
				Timestamp:    step.dt,
				Host:         host,
				Provider:     "antigravity",
				Tool:         "Antigravity",
				Source:       "Google AI / Antigravity",
				SessionID:    "agy:" + convDir,
				SessionTitle: title,
				Model:        pricing.NormalizeModelName(mod),
				UncachedIn:   step.in,
				CacheRead:    step.cache,
				Output:       step.out,
				Turns:        turns,
				Reqs:         1,
			})
		}
	}
	return out
}

func parseAgyTranscript(fp string, mtimeNano, size int64, loc *time.Location) agyCachedFile {
	res := agyCachedFile{mtimeNano: mtimeNano, size: size}
	f, err := os.Open(fp)
	if err != nil {
		return res
	}
	defer f.Close()

	type agyLine struct {
		Type      string `json:"type"`
		CreatedAt string `json:"created_at"`
		Content   string `json:"content"`
		Model     string `json:"model"`
		In        int64  `json:"input_tokens"`
		Out       int64  `json:"output_tokens"`
		Cache     int64  `json:"cache_read_tokens"`
	}

	var curModel string
	pendingTurn := true
	sc := newLargeScanner(f)
	for sc.Scan() {
		b := sc.Bytes()
		if len(b) == 0 || b[0] != '{' {
			continue
		}
		if !bytes.Contains(b, []byte(`"PLANNER_RESPONSE"`)) &&
			!bytes.Contains(b, []byte(`"CHECKPOINT"`)) &&
			!bytes.Contains(b, []byte(`"USER_INPUT"`)) {
			continue
		}
		var o agyLine
		if json.Unmarshal(b, &o) != nil {
			continue
		}
		switch o.Type {
		case "USER_INPUT":
			if !strings.Contains(o.Content, "<USER_SETTINGS_CHANGE>") || strings.Contains(o.Content, "<USER_REQUEST>") {
				pendingTurn = true
			}
			if res.title == "" && o.Content != "" && !strings.HasPrefix(strings.TrimSpace(o.Content), "<USER_SETTINGS_CHANGE>") {
				res.title = CleanPromptTitle(o.Content)
			}
		case "PLANNER_RESPONSE", "CHECKPOINT":
			if strings.TrimSpace(o.Model) != "" {
				curModel = strings.TrimSpace(o.Model)
			}
			if o.In+o.Out+o.Cache <= 0 {
				continue
			}
			ts := i18n.ParseAnyTime(o.CreatedAt)
			if ts == nil {
				continue
			}
			isTurn := pendingTurn
			pendingTurn = false
			res.steps = append(res.steps, agyStepEntry{
				dt:        ts.In(loc),
				model:     curModel,
				in:        max64(0, o.In),
				out:       max64(0, o.Out),
				cache:     max64(0, o.Cache),
				turnStart: isTurn,
			})
		}
	}
	return res
}

func (s *Scanner) scanExternalAndPeerEvents(ctx context.Context, localHost string, loc *time.Location, allowPeers bool) []RawEvent {
	var out []RawEvent

	// 1. External plugins (--action events --since 0)
	for _, ext := range s.cfg.ExternalProviders {
		evs, err := provider.FetchExternalPluginEvents(ctx, ext, 0)
		if err != nil {
			continue
		}
		for _, ev := range evs {
			if ev.TimestampUnix <= 0 {
				continue
			}
			dt := time.Unix(ev.TimestampUnix, 0).In(loc)
			tool := ev.Tool
			if tool == "" {
				tool = ext.Title
			}
			if tool == "" {
				tool = ext.ID
			}
			src := ev.Source
			if src == "" {
				src = tool
			}
			sid := ev.SessionID
			if sid == "" {
				sid = fmt.Sprintf("%s-%d", ext.ID, ev.TimestampUnix)
			}
			out = append(out, RawEvent{
				Timestamp:    dt,
				Host:         localHost,
				Provider:     "plugin:" + ext.ID,
				Tool:         tool,
				Source:       src,
				SessionID:    "plugin:" + ext.ID + ":" + sid,
				SessionTitle: CleanPromptTitle(ev.Title),
				Model:        pricing.NormalizeModelName(ev.Model),
				UncachedIn:   max64(0, ev.InputTokens),
				CacheRead:    max64(0, ev.CacheRead),
				CacheWrite:   max64(0, ev.CacheWrite),
				Output:       max64(0, ev.OutputTokens),
				Reqs:         1,
				ExplicitUSD:  ev.CostUSD,
			})
		}
	}

	// 2. Peer machines (<peers_dir>/*.json) when multi-host sync is configured and entitled
	if allowPeers && s.cfg.RemoteSync.PeersDir != "" {
		entries, err := os.ReadDir(s.cfg.RemoteSync.PeersDir)
		if err == nil {
			for _, ent := range entries {
				if ent.IsDir() || !strings.HasSuffix(ent.Name(), ".json") {
					continue
				}
				raw, rerr := os.ReadFile(filepath.Join(s.cfg.RemoteSync.PeersDir, ent.Name()))
				if rerr != nil || len(raw) == 0 {
					continue
				}
				var bundle PeerExportBundle
				if json.Unmarshal(raw, &bundle) != nil || len(bundle.Events) == 0 {
					continue
				}
				if strings.EqualFold(bundle.Host, localHost) {
					continue
				}
				for _, pev := range bundle.Events {
					if pev.Host == "" {
						pev.Host = bundle.Host
					}
					pev.Timestamp = pev.Timestamp.In(loc)
					out = append(out, pev)
				}
			}
		}
	}
	return out
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
