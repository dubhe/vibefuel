# ⛽ VibeFuel

**The Local-Only Fuel Gauge, `<55%` Cache-Drain Ledger & Unified Session Vault for Your AI Subscriptions.**

English | [简体中文](./README.zh-CN.md) | [🌐 Live Interactive Demo & Pro License](https://vibefuel.pages.dev/)

Stop hitting unexpected `429` walls mid-build, stop letting $100–$350/month in AI subscriptions expire unused, and never lose local transcripts to 30-day log purges again. **VibeFuel** sits quietly in your macOS menu bar (and terminal / `tmux`), tracking live `5h` / `7d` / monthly fuel levels across **Claude Code**, **OpenAI Codex**, **Cursor**, and **Google Antigravity (Gemini)** in one ~6.6 MB native binary.

---

## Why VibeFuel?

- **One Fuel Gauge for Every AI Tool**: Automatically lights up whichever subscriptions you actually use (`Claude Code`, `Codex`, `Cursor`, `Antigravity / Gemini`, multi-account `~/.claude-*`, plus custom external plugins) and hides the rest.
- **Pace-vs-Time Cursor (`│`)**: Every fuel bar renders a live vertical tick showing *how much of your billing cycle has elapsed*. Instantly tell whether you are over-burning toward a `429` or sitting on **🔥 Weekly Surplus Fuel** before reset day.
- **💸 Cache-Drain Money Saver (`<55%` Hit)**: Flags multi-turn sessions whose prompt-cache hit rate drops below `55%`—catching bloated system prompts or dynamic MCP definitions burning 5× your quota and computing exact wasted API-equivalent USD.
- **📦 Unified Session Vault & Cursor SQLite Unpacker**: Claude Code purges old transcripts after 30 days by default, and Cursor traps chats inside opaque SQLite blobs (`state.vscdb` / `store.db`). VibeFuel incrementally consolidates all Claude, Codex, Cursor, and Antigravity sessions into clean, searchable per-session `.jsonl` files (local folder, iCloud Drive, Obsidian vault, or NAS).
- **Native macOS Menu Bar + Zero Dependencies**: Built with pure AppKit (`Cocoa` + `WKWebView`, 4 notch-safe styles) and a static Go 1.23 binary with **zero third-party Go dependencies**. Zero Electron memory bloat.

---

## 🔒 Privacy & Zero-Ban Security Guarantee

1. **100% Local Read-Only (`127.0.0.1`)**: Never uploads your prompts, transcripts, filenames, API keys, or OAuth tokens anywhere.
2. **Zero Anti-Abuse / Zero Ban Risk**: For Claude Code, VibeFuel uses Anthropic's official passive `statusLine` hook instead of firing background fake API probes. For Codex, it reads local `~/.codex/sessions` files with zero network requests.
3. **Zero Third-Party Supply-Chain Dependencies**: `go.mod` uses **100% Go 1.23 standard library**—auditable in minutes. Offline Pro activation uses `crypto/ed25519` (`<0.1ms` verification) with a one-way truncated device hash (`vfdev_*`).

---

## Quick Start

### Option A: macOS Menu Bar App + Daemon (1 Command, Zero Gatekeeper Block)

Requires macOS 12+ and Xcode Command Line Tools (`xcode-select --install`). If Go is not installed on your Mac, the installer automatically fetches the prebuilt binary and compiles the 200-line native AppKit bar locally:

```bash
curl -fsSL https://raw.githubusercontent.com/dubhe/vibefuel/main/macos/install-mac.sh | bash
```

Or build everything from local MIT source:

```bash
git clone https://github.com/dubhe/vibefuel.git
cd vibefuel
./macos/install-mac.sh
```

### Option B: Cross-Platform CLI, Session Vault & Local Web Console (macOS / Linux)

```bash
make build
./bin/vibefuel init             # Create ~/.config/vibefuel/config.yaml
./bin/vibefuel setup-hooks      # Install passive zero-ban Claude Code statusLine hook
./bin/vibefuel                  # Live colorful fuel gauge + pace recommendations
./bin/vibefuel usage week       # 7-day token ledger & <55% cache-drain inspector
./bin/vibefuel archive sync     # Consolidate Claude/Codex/Cursor(SQLite)/Gemini -> clean .jsonl
./bin/vibefuel archive status   # Inspect archived session counts & size per tool
./bin/vibefuel serve            # Open http://127.0.0.1:18090 in any browser
```

#### `tmux` Status Bar & Pro License CLI

```tmux
# ~/.tmux.conf
set -g status-interval 10
set -g status-right "#(~/.local/bin/vibefuel --tmux) | %H:%M"
```

```bash
vibefuel license status                # Show anonymized vfdev_* ID & current tier
vibefuel license activate <LICENSE>    # Exchange key for offline Ed25519 lease
vibefuel license deactivate            # Release this Mac's slot anytime when switching machines
```

---

## Open-Core Edition Matrix

| Capability | **Core (MIT Free)** | **Pro · Solo ($19 Early Bird)** | **Pro · Multi-Host ($39)** |
| :--- | :---: | :---: | :---: |
| `vibefuel` CLI, `--json`, `--tmux`, & Local Web View | ✅ | ✅ | ✅ |
| Multi-Provider Fuel Bars (Claude / Codex / Cursor / Antigravity) | ✅ | ✅ | ✅ |
| Custom `pricing.override.yaml` & 20-Line JSON Plugin Protocol | ✅ | ✅ | ✅ |
| Native macOS Menu Bar App (4 Notch-Safe Styles + Notarized `.dmg` in v1.0) | Source Build | ✅ (3 Macs) | ✅ (6 Macs) |
| **💸 Cache-Drain Anomaly Inspector (`<55%` Cache Hit Alerts)** | 14d Trial / Beta | ✅ | ✅ |
| **🔥 Smart Pace-vs-Time Overburn & Weekly Surplus Alerts** | 14d Trial / Beta | ✅ | ✅ |
| **📦 Unified Session Vault & Cursor SQLite → `.jsonl` Unpacker** | 14d Trial / Beta | ✅ (Local / iCloud) | ✅ (Cross-Host / NAS) |
| **🌐 Multi-Mac & Remote Linux SSH Unified Ledger (`peers/*.json`)** | 14d Trial / Beta | — | ✅ (+ Unlimited SSH) |

---

## Configuration & External Plugin Protocol

All settings live in `~/.config/vibefuel/config.yaml` (override via `--config` or `VIBEFUEL_CONFIG`).

Want to monitor **OpenRouter**, **DeepSeek**, **Windsurf**, or a private team gateway? Add a 20-line script in any language speaking VibeFuel's Stdin/Stdout JSON protocol (see [`examples/plugins/openrouter-demo.sh`](./examples/plugins/openrouter-demo.sh)):

```yaml
external_providers:
  - id: openrouter
    title: "OpenRouter Credits"
    menu_key: "OR"
    command: ["~/.config/vibefuel/plugins/openrouter-demo.sh"]
    interval_sec: 60
```

---

## License

Core engine and CLI are licensed under the [MIT License](./LICENSE).
