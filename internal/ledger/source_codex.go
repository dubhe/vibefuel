package ledger

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/dubhe/vibefuel/internal/config"
	"github.com/dubhe/vibefuel/internal/i18n"
	"github.com/dubhe/vibefuel/internal/pricing"
	"github.com/dubhe/vibefuel/internal/provider"
)

type codexStepEntry struct {
	dt         time.Time
	model      string
	uncachedIn int64
	cacheRead  int64
	cacheWrite int64
	output     int64
	turnStart  bool
}

type codexCachedFile struct {
	mtimeNano int64
	size      int64
	sid       string
	parentSid string
	title     string
	cwd       string
	steps     []codexStepEntry
}

func (s *Scanner) scanCodexEvents(host string, loc *time.Location) []RawEvent {
	codexHome := config.ExpandHome(s.cfg.Providers.Codex.CodexHome)
	if codexHome == "" {
		if env := strings.TrimSpace(os.Getenv("CODEX_HOME")); env != "" {
			codexHome = config.ExpandHome(env)
		} else {
			codexHome = filepath.Join(config.ResolveHomeDir(), ".codex")
		}
	}
	files := append(
		walkFilesWithSuffix(filepath.Join(codexHome, "sessions"), ".jsonl", ".jsonl.zst"),
		walkFilesWithSuffix(filepath.Join(codexHome, "archived_sessions"), ".jsonl", ".jsonl.zst")...,
	)
	if len(files) == 0 {
		return nil
	}

	type job struct {
		path      string
		mtimeNano int64
		size      int64
	}
	var uncached []job
	for _, fp := range files {
		st, err := os.Stat(fp)
		if err != nil {
			continue
		}
		if c, ok := s.codexCache[fp]; !ok || c.mtimeNano != st.ModTime().UnixNano() || c.size != st.Size() {
			uncached = append(uncached, job{path: fp, mtimeNano: st.ModTime().UnixNano(), size: st.Size()})
		}
	}

	if len(uncached) > 0 {
		parsed := make([]codexCachedFile, len(uncached))
		workers := 6
		if len(uncached) < workers {
			workers = len(uncached)
		}
		ch := make(chan int, len(uncached))
		for i := range uncached {
			ch <- i
		}
		close(ch)
		var wg sync.WaitGroup
		for w := 0; w < workers; w++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range ch {
					jb := uncached[i]
					parsed[i] = parseCodexRollout(jb.path, jb.mtimeNano, jb.size, loc)
				}
			}()
		}
		wg.Wait()
		for i, jb := range uncached {
			s.codexCache[jb.path] = parsed[i]
		}
	}

	seenSids := make(map[string]bool, len(files))
	var out []RawEvent
	for _, fp := range files {
		cached, ok := s.codexCache[fp]
		if !ok || len(cached.steps) == 0 {
			continue
		}
		sid := strings.ToLower(strings.TrimSpace(cached.sid))
		if sid != "" {
			if seenSids[sid] {
				continue
			}
			seenSids[sid] = true
		} else {
			sid = filepath.Base(fp)
		}
		isSub := cached.parentSid != ""
		var parentID string
		if isSub {
			parentID = "codex:" + strings.ToLower(cached.parentSid)
		}
		title := cached.title
		if title == "" && cached.cwd != "" {
			title = filepath.Base(cached.cwd)
		}
		tool := "Codex CLI"
		if isSub {
			tool = "Codex CLI · Subagent"
		}
		for _, step := range cached.steps {
			mod := step.model
			if mod == "" {
				mod = "gpt-5-codex"
			}
			turns := 0
			if step.turnStart {
				turns = 1
			}
			out = append(out, RawEvent{
				Timestamp:       step.dt,
				Host:            host,
				Provider:        "codex",
				Tool:            tool,
				Source:          "ChatGPT / Codex Subscription",
				SessionID:       "codex:" + sid,
				ParentSessionID: parentID,
				SessionTitle:    title,
				IsSubagent:      isSub,
				Model:           pricing.NormalizeModelName(mod),
				UncachedIn:      step.uncachedIn,
				CacheRead:       step.cacheRead,
				CacheWrite:      step.cacheWrite,
				Output:          step.output,
				Turns:           turns,
				Reqs:            1,
			})
		}
	}
	return out
}

func parseCodexRollout(fp string, mtimeNano, size int64, loc *time.Location) codexCachedFile {
	res := codexCachedFile{mtimeNano: mtimeNano, size: size}
	rc, err := provider.OpenMaybeZstReader(fp)
	if err != nil {
		return res
	}
	defer rc.Close()

	type codexEnvelope struct {
		Timestamp string          `json:"timestamp"`
		Type      string          `json:"type"`
		Payload   json.RawMessage `json:"payload"`
	}

	var curMod string
	var prevIn, prevCache, prevCW, prevOut, prevTot int64
	pendingTurn := true

	sc := newLargeScanner(rc)
	for sc.Scan() {
		b := sc.Bytes()
		if len(b) == 0 || b[0] != '{' {
			continue
		}
		if res.title == "" && bytes.Contains(b, []byte(`"response_item"`)) && bytes.Contains(b, []byte(`"user"`)) {
			var rm struct {
				Type    string `json:"type"`
				Payload struct {
					Type    string `json:"type"`
					Role    string `json:"role"`
					Content []struct {
						Text string `json:"text"`
					} `json:"content"`
				} `json:"payload"`
			}
			if json.Unmarshal(b, &rm) == nil && rm.Type == "response_item" && rm.Payload.Role == "user" {
				for _, cb := range rm.Payload.Content {
					if t := CleanPromptTitle(cb.Text); t != "" {
						res.title = t
						break
					}
				}
			}
			continue
		}
		if !bytes.Contains(b, []byte(`"session_meta"`)) &&
			!bytes.Contains(b, []byte(`"turn_context"`)) &&
			!bytes.Contains(b, []byte(`"task_started"`)) &&
			!bytes.Contains(b, []byte(`"user_message"`)) &&
			!bytes.Contains(b, []byte(`"token_count"`)) {
			continue
		}
		var env codexEnvelope
		if json.Unmarshal(b, &env) != nil {
			continue
		}
		switch env.Type {
		case "session_meta":
			var pm struct {
				ID           string `json:"id"`
				SessionID    string `json:"session_id"`
				ForkedFromID string `json:"forked_from_id"`
				Cwd          string `json:"cwd"`
			}
			if json.Unmarshal(env.Payload, &pm) == nil {
				if res.sid == "" {
					if pm.ID != "" {
						res.sid = pm.ID
					} else if pm.SessionID != "" {
						res.sid = pm.SessionID
					}
				} else if res.parentSid == "" && pm.ID != "" && !strings.EqualFold(pm.ID, res.sid) {
					res.parentSid = pm.ID
				}
				if res.parentSid == "" && pm.ForkedFromID != "" && !strings.EqualFold(pm.ForkedFromID, res.sid) {
					res.parentSid = pm.ForkedFromID
				}
				if res.cwd == "" && pm.Cwd != "" {
					res.cwd = pm.Cwd
				}
			}
		case "turn_context":
			var tc struct {
				Model string `json:"model"`
			}
			if json.Unmarshal(env.Payload, &tc) == nil && tc.Model != "" {
				curMod = tc.Model
			}
		case "event_msg":
			if bytes.Contains(env.Payload, []byte(`"task_started"`)) {
				pendingTurn = true
				continue
			}
			if bytes.Contains(env.Payload, []byte(`"user_message"`)) {
				pendingTurn = true
				if res.title == "" {
					var um struct {
						Message string `json:"message"`
					}
					if json.Unmarshal(env.Payload, &um) == nil {
						res.title = CleanPromptTitle(um.Message)
					}
				}
				continue
			}
			var ev struct {
				Type string `json:"type"`
				Info struct {
					Total struct {
						InputTokens      int64 `json:"input_tokens"`
						CachedTokens     int64 `json:"cached_input_tokens"`
						CacheWriteTokens int64 `json:"cache_write_input_tokens"`
						OutputTokens     int64 `json:"output_tokens"`
						TotalTokens      int64 `json:"total_tokens"`
					} `json:"total_token_usage"`
					Last struct {
						InputTokens      int64 `json:"input_tokens"`
						CachedTokens     int64 `json:"cached_input_tokens"`
						CacheWriteTokens int64 `json:"cache_write_input_tokens"`
						OutputTokens     int64 `json:"output_tokens"`
						TotalTokens      int64 `json:"total_tokens"`
					} `json:"last_token_usage"`
				} `json:"info"`
			}
			if json.Unmarshal(env.Payload, &ev) != nil || ev.Type != "token_count" {
				continue
			}
			t := ev.Info.Total
			if t.TotalTokens < prevTot && t.TotalTokens > 0 {
				prevIn, prevCache, prevCW, prevOut, prevTot = 0, 0, 0, 0, 0
			}
			if t.TotalTokens <= prevTot {
				continue
			}
			var dInAll, dCa, dCW, dOut int64
			if prevTot == 0 && ev.Info.Last.TotalTokens > 0 && t.TotalTokens > ev.Info.Last.TotalTokens {
				l := ev.Info.Last
				dInAll = max64(0, l.InputTokens)
				dCa = max64(0, l.CachedTokens)
				dCW = max64(0, l.CacheWriteTokens)
				dOut = max64(0, l.OutputTokens)
			} else {
				dInAll = max64(0, t.InputTokens-prevIn)
				dCa = max64(0, t.CachedTokens-prevCache)
				dCW = max64(0, t.CacheWriteTokens-prevCW)
				dOut = max64(0, t.OutputTokens-prevOut)
			}
			dUncached := max64(0, dInAll-dCa)
			prevIn, prevCache, prevCW, prevOut, prevTot = t.InputTokens, t.CachedTokens, t.CacheWriteTokens, t.OutputTokens, t.TotalTokens

			if dUncached+dCa+dCW+dOut <= 0 {
				continue
			}
			ts := i18n.ParseAnyTime(env.Timestamp)
			if ts == nil {
				continue
			}
			isTurn := pendingTurn
			pendingTurn = false
			res.steps = append(res.steps, codexStepEntry{
				dt:         ts.In(loc),
				model:      curMod,
				uncachedIn: dUncached,
				cacheRead:  dCa,
				cacheWrite: dCW,
				output:     dOut,
				turnStart:  isTurn,
			})
		}
	}
	if res.sid == "" {
		if uids := uuidExtractRe.FindAllString(strings.ToLower(filepath.Base(fp)), -1); len(uids) > 0 {
			res.sid = uids[len(uids)-1]
		}
	}
	return res
}
