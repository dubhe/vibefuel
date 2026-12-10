package hub

import (
	"fmt"
	"math"
	"strings"

	"github.com/dubhe/vibefuel/internal/model"
	"github.com/dubhe/vibefuel/internal/version"
)

type MenuWindowMetric struct {
	Used       float64  `json:"used"`
	DisplayPct float64  `json:"display_pct"`
	GaugePct   float64  `json:"gauge_pct"`
	Elapsed    *float64 `json:"elapsed,omitempty"`
	GaugeTick  *float64 `json:"gauge_tick,omitempty"`
	State      string   `json:"state"` // "normal" | "burn" | "crit" | "exhausted"
	Reset      string   `json:"reset,omitempty"`
}

type MenuBarItem struct {
	Key        string            `json:"key"`
	Badge      string            `json:"badge,omitempty"`
	Bottleneck MenuWindowMetric  `json:"bottleneck"`
	Win5h      *MenuWindowMetric `json:"win_5h,omitempty"`
	Win7d      *MenuWindowMetric `json:"win_7d,omitempty"`
	Extra      string            `json:"extra,omitempty"`
}

type MenuBarResponse struct {
	Mode            string        `json:"mode"`
	MetricMode      string        `json:"metric_mode"`
	Language        string        `json:"language"`
	VersionTag      string        `json:"version_tag"`
	UpdateAvailable bool          `json:"update_available"`
	Loading         bool          `json:"loading"`
	Items           []MenuBarItem `json:"items"`
	MaxUsedPct      float64       `json:"max_used_pct"`
	SummaryPct      float64       `json:"summary_pct"`
	MaxState        string        `json:"max_state"`
	HasBurn         bool          `json:"has_burn"`
	Tooltip         string        `json:"tooltip"`
}

func BuildMenuBarPayload(snap model.Snapshot) MenuBarResponse {
	mode := snap.MenuBarMode
	switch mode {
	case "mini", "compact", "bars", "full":
	default:
		mode = "compact"
	}
	metricMode := "remaining"
	if strings.EqualFold(snap.MetricMode, "used") {
		metricMode = "used"
	}

	var items []MenuBarItem
	var maxUsed float64
	maxState := "normal"
	hasBurn := false
	var tipLines []string

	for _, p := range snap.Pools {
		if p.MenuKey == "3P" || p.Status == "pending" || len(p.Windows) == 0 {
			continue
		}
		_, _, canBurn := model.PoolBurnSurplus(p)
		w5 := findWindowBySuffix(p.Windows, "5h")
		w7 := findWindowBySuffix(p.Windows, "7d")

		it := MenuBarItem{Key: p.MenuKey}
		if w5 != nil && w7 != nil {
			m5 := metricFromWindow(*w5, false, metricMode)
			m7 := metricFromWindow(*w7, canBurn, metricMode)
			it.Win5h = &m5
			it.Win7d = &m7
			it.Bottleneck = pickBottleneckMetric(m5, m7)
		} else {
			primaryWin := p.Windows[0]
			for _, w := range p.Windows {
				if w.Primary {
					primaryWin = w
					break
				}
			}
			m := metricFromWindow(primaryWin, canBurn, metricMode)
			it.Bottleneck = m
		}

		for _, m := range []*MenuWindowMetric{&it.Bottleneck, it.Win5h, it.Win7d} {
			if m == nil {
				continue
			}
			if m.Used > maxUsed {
				maxUsed = m.Used
			}
			if m.State == "burn" {
				hasBurn = true
			}
			if m.State == "crit" || m.State == "exhausted" {
				maxState = "crit"
			}
		}
		items = append(items, it)
		tipLines = append(tipLines, fmt.Sprintf("%s: %s", p.Title, p.StatusText))
	}

	summaryPct := maxUsed
	if metricMode == "remaining" {
		summaryPct = math.Max(0, 100.0-maxUsed)
	}

	return MenuBarResponse{
		Mode:       mode,
		MetricMode: metricMode,
		Language:   snap.Language,
		VersionTag: version.Tag(),
		Loading:    false,
		Items:      items,
		MaxUsedPct: maxUsed,
		SummaryPct: summaryPct,
		MaxState:   maxState,
		HasBurn:    hasBurn,
		Tooltip:    strings.Join(tipLines, "\n"),
	}
}

func findWindowBySuffix(wins []model.WindowBar, kw string) *model.WindowBar {
	for i := range wins {
		if strings.HasSuffix(strings.ToLower(wins[i].ID), "-"+kw) {
			return &wins[i]
		}
	}
	return nil
}

func metricFromWindow(w model.WindowBar, allowBurn bool, metricMode string) MenuWindowMetric {
	u := math.Round(model.WinUsedPct(w)*10) / 10
	disp := u
	if metricMode == "remaining" {
		disp = math.Round(math.Max(0, 100.0-u)*10) / 10
	}
	var elCopy, tickCopy *float64
	if w.ElapsedPct != nil {
		e := math.Max(0, math.Min(100, *w.ElapsedPct))
		elCopy = &e
		tv := e
		if metricMode == "remaining" {
			tv = math.Max(0, 100.0-e)
		}
		tickCopy = &tv
	}
	state := "normal"
	switch {
	case u >= 99.95:
		state = "exhausted"
	case u >= 85.0 || w.Health == model.HealthCrit:
		state = "crit"
	case allowBurn && elCopy != nil && u < 80.0 && (*elCopy-u) >= 25.0:
		state = "burn"
	}
	return MenuWindowMetric{
		Used:       u,
		DisplayPct: disp,
		GaugePct:   disp,
		Elapsed:    elCopy,
		GaugeTick:  tickCopy,
		State:      state,
		Reset:      w.ResetInHuman,
	}
}

func pickBottleneckMetric(m5, m7 MenuWindowMetric) MenuWindowMetric {
	if m7.State == "exhausted" {
		return m7
	}
	if m5.State == "exhausted" {
		return m5
	}
	if m7.State == "crit" || m5.State == "crit" {
		if m7.Used >= m5.Used {
			return m7
		}
		return m5
	}
	if m7.State == "burn" {
		return m7
	}
	if m7.Used >= m5.Used {
		return m7
	}
	return m5
}
