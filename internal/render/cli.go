package render

import (
	"fmt"
	"io"
	"math"
	"strings"

	"github.com/dubhe/vibefuel/internal/i18n"
	"github.com/dubhe/vibefuel/internal/model"
)

const (
	ansiReset   = "\x1b[0m"
	ansiBold    = "\x1b[1m"
	ansiDim     = "\x1b[2m"
	ansiGreen   = "\x1b[32m"
	ansiYellow  = "\x1b[33m"
	ansiRed     = "\x1b[31m"
	ansiCyan    = "\x1b[36m"
	ansiMagenta = "\x1b[35m"
)

func RenderSnapshotCLI(w io.Writer, snap model.Snapshot) {
	lang := i18n.Lang(snap.Language)
	isRem := !strings.EqualFold(snap.MetricMode, "used")
	modeWord := i18n.T(lang, "FUEL LEFT", "剩余油量")
	if !isRem {
		modeWord = i18n.T(lang, "USED", "已用比例")
	}

	fmt.Fprintf(w, "\n%s⛽ %s %s%s  %s[%s · %s · %s]%s  %s%s%s\n",
		ansiBold+ansiCyan, snap.AppName, snap.Version, ansiReset,
		ansiDim, snap.HostLabel, modeWord, snap.GeneratedLocal, ansiReset,
		ansiMagenta, snap.Entitlement.BadgeText, ansiReset,
	)
	fmt.Fprintln(w, strings.Repeat("─", 74))

	if len(snap.Pools) == 0 {
		fmt.Fprintf(w, "  %s%s%s\n\n", ansiYellow, i18n.T(lang,
			"No active AI subscriptions detected on this machine yet.",
			"当前设备尚未检测到已登录的 AI 订阅渠道。",
		), ansiReset)
	}

	for _, p := range snap.Pools {
		col := healthColor(p.Health)
		fmt.Fprintf(w, "\n%s● %s%s  %s(%s)%s\n", col+ansiBold, p.Title, ansiReset, ansiDim, p.StatusText, ansiReset)
		if len(p.Windows) == 0 {
			fmt.Fprintf(w, "   %s%s%s\n", ansiDim, p.Subtitle, ansiReset)
			continue
		}
		for _, win := range p.Windows {
			pct := win.RemainingPct
			if !isRem {
				pct = win.UsedPct
			}
			var tick *float64
			if win.ElapsedPct != nil {
				ev := *win.ElapsedPct
				if isRem {
					ev = math.Max(0, 100.0-ev)
				}
				tick = &ev
			}
			bar := drawFuelBar(pct, tick, 24, win.Health)
			resetInfo := ""
			if win.ResetInHuman != "" {
				resetInfo = fmt.Sprintf("  %s⟳ %s (%s)%s", ansiDim, win.ResetInHuman, win.ResetAtLocal, ansiReset)
			}
			fmt.Fprintf(w, "   %-30s %s %s%5.1f%%%s%s\n",
				truncateStr(win.Label, 30), bar, healthColor(win.Health)+ansiBold, pct, ansiReset, resetInfo)
		}
	}

	if snap.UsagePulse != nil {
		td := snap.UsagePulse.Today
		wk := snap.UsagePulse.ThisWeek
		fmt.Fprintf(w, "\n%s\n", strings.Repeat("─", 74))
		fmt.Fprintf(w, "%s📊 %s:%s %s tok ($%.2f · Cache %.1f%%)   %s%s:%s %s tok ($%.2f)\n",
			ansiBold, i18n.T(lang, "Today", "今日消耗"), ansiReset,
			formatTokensShort(td.Total), td.APIEqUSD, td.CacheHitPct,
			ansiBold, i18n.T(lang, "7d", "近7天"), ansiReset,
			formatTokensShort(wk.Total), wk.APIEqUSD,
		)
	}

	if len(snap.Recommendations) > 0 {
		fmt.Fprintln(w)
		for _, r := range snap.Recommendations {
			fmt.Fprintf(w, "  %s\n", r)
		}
	}
	fmt.Fprintln(w)
}

func RenderLedgerCLI(w io.Writer, rep model.LedgerReport, windowKey string) {
	lang := i18n.Lang(rep.Language)
	win, ok := rep.Windows[windowKey]
	if !ok {
		win = rep.Windows["week"]
	}

	fmt.Fprintf(w, "\n%s📒 VibeFuel Token Ledger — %s%s  %s(%s)%s\n",
		ansiBold+ansiCyan, win.Label, ansiReset, ansiDim, rep.GeneratedLocal, ansiReset)
	fmt.Fprintln(w, strings.Repeat("─", 78))
	fmt.Fprintf(w, "  %sReqs:%s %d   %sTotal:%s %s   %sCache Hit:%s %.1f%%   %sAPI-Eq Value:%s $%.2f\n",
		ansiBold, ansiReset, win.Totals.Reqs,
		ansiBold, ansiReset, formatTokensShort(win.Totals.Total),
		ansiBold, ansiReset, win.Totals.CacheHitPct,
		ansiBold, ansiReset, win.Totals.APIEqUSD,
	)

	if len(win.ByModel) > 0 {
		fmt.Fprintf(w, "\n%s[%s]%s\n", ansiBold, i18n.T(lang, "Top Models", "按模型排行"), ansiReset)
		for idx, row := range win.ByModel {
			if idx >= 8 {
				break
			}
			fmt.Fprintf(w, "  %-24s  %8s tok  Cache %5.1f%%  $%7.2f\n",
				truncateStr(row.Key, 24), formatTokensShort(row.Totals.Total), row.Totals.CacheHitPct, row.Totals.APIEqUSD)
		}
	}

	if len(win.LowCacheSessions) > 0 {
		fmt.Fprintf(w, "\n%s⚠️  %s [%s]%s\n",
			ansiBold+ansiYellow,
			i18n.T(lang, "Cache-Drain Sessions (<55% Cache Hit)", "低缓存烧钱异常会话 (<55% 命中)"),
			rep.Entitlement.BadgeText,
			ansiReset,
		)
		for _, a := range win.LowCacheSessions {
			fmt.Fprintf(w, "  • %-36s  %-14s  Hit %4.1f%%  %s-$%.2f wasted%s\n",
				truncateStr(a.Title, 36), truncateStr(a.Tool, 14), a.CacheHitPct, ansiRed, a.WastedUSD, ansiReset)
		}
	}

	if len(win.Sessions) > 0 {
		fmt.Fprintf(w, "\n%s[%s]%s\n", ansiBold, i18n.T(lang, "Recent High-Burn Sessions", "高消耗会话明细"), ansiReset)
		for idx, s := range win.Sessions {
			if idx >= 12 {
				break
			}
			flag := " "
			if s.LowCacheAlert {
				flag = "⚠"
			}
			fmt.Fprintf(w, " %s %-11s  %-16s  %-30s  %7s  %5.1f%%  $%6.2f\n",
				flag, s.UpdatedAt, truncateStr(s.Tool, 16), truncateStr(s.Title, 30),
				formatTokensShort(s.Totals.Total), s.Totals.CacheHitPct, s.Totals.APIEqUSD)
		}
	}
	fmt.Fprintln(w)
}

func drawFuelBar(pct float64, tickPct *float64, width int, health model.HealthLevel) string {
	clamped := math.Max(0, math.Min(100, pct))
	filled := int(math.Round((clamped / 100.0) * float64(width)))
	tickIdx := -1
	if tickPct != nil && *tickPct > 1.0 && *tickPct < 99.0 {
		tickIdx = int(math.Round((*tickPct / 100.0) * float64(width-1)))
	}
	col := healthColor(health)
	var b strings.Builder
	b.WriteString(ansiDim + "[" + ansiReset)
	for i := 0; i < width; i++ {
		if i == tickIdx {
			b.WriteString(ansiBold + "│" + ansiReset)
		} else if i < filled {
			b.WriteString(col + "█" + ansiReset)
		} else {
			b.WriteString(ansiDim + "░" + ansiReset)
		}
	}
	b.WriteString(ansiDim + "]" + ansiReset)
	return b.String()
}

func healthColor(h model.HealthLevel) string {
	switch h {
	case model.HealthCrit:
		return ansiRed
	case model.HealthWarn:
		return ansiYellow
	case model.HealthPending:
		return ansiDim
	default:
		return ansiGreen
	}
}

func formatTokensShort(n int64) string {
	switch {
	case n >= 1_000_000_000:
		return fmt.Sprintf("%.2fB", float64(n)/1e9)
	case n >= 1_000_000:
		return fmt.Sprintf("%.2fM", float64(n)/1e6)
	case n >= 1_000:
		return fmt.Sprintf("%.1fK", float64(n)/1e3)
	default:
		return fmt.Sprintf("%d", n)
	}
}

func truncateStr(s string, maxRunes int) string {
	r := []rune(s)
	if len(r) <= maxRunes {
		return s
	}
	if maxRunes <= 1 {
		return string(r[:maxRunes])
	}
	return string(r[:maxRunes-1]) + "…"
}
