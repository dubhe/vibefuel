package ledger

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/dubhe/vibefuel/internal/i18n"
	"github.com/dubhe/vibefuel/internal/pricing"
	"github.com/dubhe/vibefuel/internal/provider"
)

type claudeMsgEntry struct {
	id         string
	sid        string
	subID      string
	title      string
	dt         time.Time
	model      string
	uncachedIn int64
	cacheRead  int64
	cacheWrite int64
	output     int64
	turnStart  bool
	isSubagent bool
	durationMs int64
}

type claudeCachedFile struct {
	mtimeNano  int64
	size       int64
	isSubagent bool
	title      string
	msgs       []claudeMsgEntry
}

func (s *Scanner) scanClaudeEvents(host string, loc *time.Location) []RawEvent {
	roots := provider.DiscoverAllClaudeProjectRoots("", s.cfg.Providers.Claude.Dirs)
	if len(roots) == 0 {
		return nil
	}
	var allFiles []string
	for _, r := range roots {
		allFiles = append(allFiles, walkFilesWithSuffix(r, ".jsonl", ".jsonl.zst")...)
	}
	if len(allFiles) == 0 {
		return nil
	}

	dedup := make(map[string]claudeMsgEntry, len(allFiles)*8)
	mainTitles := make(map[string]string, 128)

	for _, fp := range allFiles {
		st, err := os.Stat(fp)
		if err != nil {
			continue
		}
		cached, ok := s.claudeCache[fp]
		if !ok || cached.mtimeNano != st.ModTime().UnixNano() || cached.size != st.Size() {
			cached = parseClaudeTranscript(fp, st.ModTime().UnixNano(), st.Size(), loc)
			s.claudeCache[fp] = cached
		}
		for _, m := range cached.msgs {
			if m.sid != "" && cached.title != "" && !cached.isSubagent && mainTitles[m.sid] == "" {
				mainTitles[m.sid] = cached.title
			}
			if prev, exists := dedup[m.id]; exists && prev.turnStart {
				m.turnStart = true
			}
			dedup[m.id] = m
		}
	}

	out := make([]RawEvent, 0, len(dedup))
	for mid, m := range dedup {
		title := m.title
		if !m.isSubagent && m.sid != "" && mainTitles[m.sid] != "" {
			title = mainTitles[m.sid]
		}
		sid := m.sid
		if sid == "" {
			sid = mid
		}
		var parentID string
		tool := "Claude Code"
		if m.isSubagent {
			tool = "Claude Code · Subagent"
			if m.subID != "" {
				parentID = "claude:" + sid
				sid = sid + ":" + m.subID
			}
		}
		turns := 0
		if m.turnStart {
			turns = 1
		}
		out = append(out, RawEvent{
			Timestamp:       m.dt,
			Host:            host,
			Provider:        "claude",
			Tool:            tool,
			Source:          "Claude Subscription",
			SessionID:       "claude:" + sid,
			ParentSessionID: parentID,
			SessionTitle:    title,
			IsSubagent:      m.isSubagent,
			Model:           pricing.NormalizeModelName(m.model),
			UncachedIn:      m.uncachedIn,
			CacheRead:       m.cacheRead,
			CacheWrite:      m.cacheWrite,
			Output:          m.output,
			Turns:           turns,
			Reqs:            1,
			DurationMs:      m.durationMs,
		})
	}
	return out
}

func parseClaudeTranscript(fp string, mtimeNano, size int64, loc *time.Location) claudeCachedFile {
	isSub := strings.Contains(filepath.ToSlash(fp), "/subagents/")
	res := claudeCachedFile{mtimeNano: mtimeNano, size: size, isSubagent: isSub}
	var subID, subDesc string
	if isSub {
		base := filepath.Base(fp)
		base = strings.TrimSuffix(base, ".zst")
		base = strings.TrimSuffix(base, ".jsonl")
		subID = base
		if strings.HasSuffix(fp, ".jsonl") {
			if mb, err := os.ReadFile(strings.TrimSuffix(fp, ".jsonl") + ".meta.json"); err == nil && len(mb) > 0 {
				var meta struct {
					Description string `json:"description"`
				}
				if json.Unmarshal(mb, &meta) == nil {
					subDesc = strings.TrimSpace(meta.Description)
				}
			}
		}
	}

	rc, err := provider.OpenMaybeZstReader(fp)
	if err != nil {
		return res
	}
	defer rc.Close()

	type claudeLine struct {
		Type        string `json:"type"`
		CustomTitle string `json:"customTitle"`
		Timestamp   string `json:"timestamp"`
		SessionID   string `json:"sessionId"`
		Message     struct {
			ID      string          `json:"id"`
			Model   string          `json:"model"`
			Content json.RawMessage `json:"content"`
			Usage   struct {
				InputTokens              int64 `json:"input_tokens"`
				CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
				CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
				OutputTokens             int64 `json:"output_tokens"`
			} `json:"usage"`
		} `json:"message"`
	}

	localDedup := make(map[string]claudeMsgEntry)
	var order []string
	var customTitle, userTitle string
	var lastTrigger time.Time
	pendingTurn := true
	lineIdx := 0

	sc := newLargeScanner(rc)
	for sc.Scan() {
		lineIdx++
		b := sc.Bytes()
		if len(b) == 0 || b[0] != '{' {
			continue
		}
		if bytes.Contains(b, []byte(`"custom-title"`)) {
			var ct claudeLine
			if json.Unmarshal(b, &ct) == nil && ct.Type == "custom-title" {
				if t := CleanPromptTitle(ct.CustomTitle); t != "" {
					customTitle = t
				}
			}
		}
		if bytes.Contains(b, []byte(`"user"`)) {
			isHuman := !bytes.Contains(b, []byte(`"tool_result"`)) &&
				!bytes.Contains(b, []byte(`"isMeta":true`)) &&
				!bytes.Contains(b, []byte(`<local-command-`))
			var ul claudeLine
			if json.Unmarshal(b, &ul) == nil && ul.Type == "user" {
				if isHuman {
					pendingTurn = true
				}
				if ts := i18n.ParseAnyTime(ul.Timestamp); ts != nil {
					lastTrigger = ts.In(loc)
				}
				if userTitle == "" && len(ul.Message.Content) > 0 {
					if ul.Message.Content[0] == '"' {
						var s string
						if json.Unmarshal(ul.Message.Content, &s) == nil {
							userTitle = CleanPromptTitle(s)
						}
					} else if ul.Message.Content[0] == '[' {
						var blocks []struct {
							Type string `json:"type"`
							Text string `json:"text"`
						}
						if json.Unmarshal(ul.Message.Content, &blocks) == nil {
							for _, blk := range blocks {
								if blk.Type == "text" {
									if t := CleanPromptTitle(blk.Text); t != "" {
										userTitle = t
										break
									}
								}
							}
						}
					}
				}
			}
		}
		if !bytes.Contains(b, []byte(`"usage"`)) {
			continue
		}
		var al claudeLine
		if json.Unmarshal(b, &al) != nil || al.Type != "assistant" {
			continue
		}
		mod := strings.TrimSpace(al.Message.Model)
		if mod == "" || mod == "<synthetic>" {
			continue
		}
		u := al.Message.Usage
		if u.InputTokens+u.CacheReadInputTokens+u.CacheCreationInputTokens+u.OutputTokens <= 0 {
			continue
		}
		ts := i18n.ParseAnyTime(al.Timestamp)
		if ts == nil {
			continue
		}
		dt := ts.In(loc)
		mid := al.Message.ID
		if mid == "" {
			mid = fmt.Sprintf("%s:%d", fp, lineIdx)
		}
		prev, seen := localDedup[mid]
		turnStart := prev.turnStart
		if !seen {
			order = append(order, mid)
			turnStart = pendingTurn
			pendingTurn = false
		}
		var durMs int64
		if !lastTrigger.IsZero() && dt.After(lastTrigger) && dt.Sub(lastTrigger) <= 30*time.Minute {
			durMs = dt.Sub(lastTrigger).Milliseconds()
		}
		localDedup[mid] = claudeMsgEntry{
			id:         mid,
			sid:        al.SessionID,
			subID:      subID,
			dt:         dt,
			model:      mod,
			uncachedIn: max64(0, u.InputTokens),
			cacheRead:  max64(0, u.CacheReadInputTokens),
			cacheWrite: max64(0, u.CacheCreationInputTokens),
			output:     max64(0, u.OutputTokens),
			turnStart:  turnStart,
			isSubagent: isSub,
			durationMs: durMs,
		}
	}

	switch {
	case subDesc != "":
		res.title = "[" + subDesc + "]"
	case customTitle != "":
		res.title = customTitle
	default:
		res.title = userTitle
	}
	res.msgs = make([]claudeMsgEntry, 0, len(order))
	for _, id := range order {
		m := localDedup[id]
		m.title = res.title
		res.msgs = append(res.msgs, m)
	}
	return res
}
