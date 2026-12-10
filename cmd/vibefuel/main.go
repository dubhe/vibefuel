package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/dubhe/vibefuel/internal/archive"
	"github.com/dubhe/vibefuel/internal/config"
	"github.com/dubhe/vibefuel/internal/entitlement"
	"github.com/dubhe/vibefuel/internal/hub"
	"github.com/dubhe/vibefuel/internal/i18n"
	"github.com/dubhe/vibefuel/internal/ledger"
	"github.com/dubhe/vibefuel/internal/provider"
	"github.com/dubhe/vibefuel/internal/render"
	"github.com/dubhe/vibefuel/internal/version"
)

func main() {
	args := os.Args[1:]
	if len(args) > 0 && args[0] == "claude-statusline" {
		raw, _ := io.ReadAll(os.Stdin)
		line := provider.HandleClaudeStatusLineStdin(raw, config.ResolveCacheDir())
		if line != "" {
			fmt.Print(line)
		}
		return
	}

	var cfgPath string
	var asJSON, asTmux, asPlain, showUsed, showRem bool
	rootFlags := flag.NewFlagSet("vibefuel", flag.ContinueOnError)
	rootFlags.SetOutput(io.Discard)
	rootFlags.StringVar(&cfgPath, "config", "", "Path to config.yaml")
	rootFlags.BoolVar(&asJSON, "json", false, "Output JSON")
	rootFlags.BoolVar(&asTmux, "tmux", false, "Output compact tmux status line")
	rootFlags.BoolVar(&asPlain, "plain", false, "Output single-line summary")
	rootFlags.BoolVar(&showUsed, "used", false, "Display used percentage")
	rootFlags.BoolVar(&showRem, "remaining", false, "Display remaining fuel percentage")

	subcmd := "status"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		subcmd = args[0]
		args = args[1:]
	}

	switch subcmd {
	case "version", "-v", "--version":
		fmt.Printf("%s %s (commit=%s built=%s)\n", version.AppName, version.Tag(), version.Commit, version.BuildTime)
		return
	case "help", "-h", "--help":
		printUsage()
		return
	case "init":
		runInit(args)
		return
	case "setup-hooks":
		runSetupHooks(cfgPath)
		return
	case "serve":
		runServe(args)
		return
	case "usage", "ledger":
		runUsage(args)
		return
	case "export-peer":
		runExportPeer(args)
		return
	case "archive", "vault":
		runArchive(args)
		return
	case "license":
		runLicense(args)
		return
	case "status", "refresh":
		_ = rootFlags.Parse(args)
		cfg, err := config.Load(cfgPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "vibefuel: config error: %v\n", err)
			os.Exit(1)
		}
		if showUsed {
			cfg.General.MetricMode = "used"
		} else if showRem {
			cfg.General.MetricMode = "remaining"
		}
		col := hub.NewCollector(cfg)
		ctx, cancel := context.WithTimeout(context.Background(), 35*time.Second)
		defer cancel()
		snap := col.Collect(ctx, subcmd == "refresh")
		switch {
		case asJSON:
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(snap)
		case asTmux:
			fmt.Print(snap.TmuxLine)
		case asPlain:
			fmt.Println(snap.PlainLine)
		default:
			render.RenderSnapshotCLI(os.Stdout, snap)
		}
	default:
		fmt.Fprintf(os.Stderr, "vibefuel: unknown command %q (run 'vibefuel help')\n", subcmd)
		os.Exit(1)
	}
}

func runInit(args []string) {
	fs := flag.NewFlagSet("init", flag.ExitOnError)
	force := fs.Bool("force", false, "Overwrite existing config.yaml")
	_ = fs.Parse(args)

	cfgPath := filepath.Join(config.ResolveConfigDir(), "config.yaml")
	if !*force {
		if _, err := os.Stat(cfgPath); err == nil {
			fmt.Printf("Config already exists at %s (use --force to overwrite)\n", cfgPath)
			return
		}
	}
	if err := os.MkdirAll(filepath.Dir(cfgPath), 0o700); err != nil {
		fmt.Fprintf(os.Stderr, "vibefuel init: %v\n", err)
		os.Exit(1)
	}
	if err := os.WriteFile(cfgPath, []byte(config.DefaultConfigTemplate()), 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "vibefuel init: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Created default configuration at %s\n", cfgPath)
}

func runSetupHooks(cfgPath string) {
	cfg, _ := config.Load(cfgPath)
	exe, _ := os.Executable()
	updated, err := provider.InstallClaudePassiveHooks(config.ResolveHomeDir(), cfg.Providers.Claude.Dirs, exe)
	if err != nil {
		fmt.Fprintf(os.Stderr, "vibefuel setup-hooks: %v\n", err)
		os.Exit(1)
	}
	if len(updated) == 0 {
		fmt.Println("Claude Code passive hooks already up-to-date (or no official ~/.claude directory found).")
		return
	}
	for _, p := range updated {
		fmt.Printf("Installed passive zero-ban statusLine hook -> %s\n", p)
	}
}

func runServe(args []string) {
	fs := flag.NewFlagSet("serve", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.yaml")
	listen := fs.String("listen", "", "Override listen address (default 127.0.0.1:18090)")
	_ = fs.Parse(args)

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "vibefuel serve: %v\n", err)
		os.Exit(1)
	}
	if strings.TrimSpace(*listen) != "" {
		cfg.General.ListenAddr = strings.TrimSpace(*listen)
	}
	col := hub.NewCollector(cfg)
	srv := hub.NewServer(col)

	fmt.Printf("⛽ %s %s listening on http://%s (Popover: http://%s/popover)\n",
		version.AppName, version.Tag(), cfg.General.ListenAddr, cfg.General.ListenAddr)
	httpSrv := &http.Server{
		Addr:              cfg.General.ListenAddr,
		Handler:           srv.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
	}
	if err := httpSrv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		fmt.Fprintf(os.Stderr, "vibefuel serve failed: %v\n", err)
		os.Exit(1)
	}
}

func runUsage(args []string) {
	winKey := "week"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		switch args[0] {
		case "today", "week", "month", "all":
			winKey = args[0]
			args = args[1:]
		}
	}
	fs := flag.NewFlagSet("usage", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.yaml")
	asJSON := fs.Bool("json", false, "Output JSON")
	hostFilter := fs.String("host", "", "Filter by host label")
	provFilter := fs.String("provider", "", "Filter by provider (claude|codex|cursor|antigravity)")
	query := fs.String("q", "", "Search session title or model")
	_ = fs.Parse(args)

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "vibefuel usage: %v\n", err)
		os.Exit(1)
	}
	col := hub.NewCollector(cfg)
	rep := col.Scanner().BuildReport(context.Background(), time.Now(), ledger.FilterOptions{
		HostFilter:     *hostFilter,
		ProviderFilter: *provFilter,
		SearchQuery:    *query,
		MaxSessions:    50,
	})
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		_ = enc.Encode(rep)
		return
	}
	render.RenderLedgerCLI(os.Stdout, rep, winKey)
}

func runExportPeer(args []string) {
	fs := flag.NewFlagSet("export-peer", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.yaml")
	outPath := fs.String("out", "", "Output JSON file path")
	_ = fs.Parse(args)

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "vibefuel export-peer: %v\n", err)
		os.Exit(1)
	}
	dest := strings.TrimSpace(*outPath)
	if dest == "" {
		dest = filepath.Join(cfg.RemoteSync.PeersDir, cfg.General.HostLabel+".json")
	}
	col := hub.NewCollector(cfg)
	if err := col.Scanner().ExportLocalPeerBundle(context.Background(), dest); err != nil {
		fmt.Fprintf(os.Stderr, "vibefuel export-peer: %v\n", err)
		os.Exit(1)
	}
	fmt.Printf("Exported local ledger bundle -> %s\n", dest)
}

func runArchive(args []string) {
	action := "sync"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action = strings.ToLower(strings.TrimSpace(args[0]))
		args = args[1:]
	}
	fs := flag.NewFlagSet("archive", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.yaml")
	destDir := fs.String("dest", "", "Override session vault directory (e.g. iCloud/Obsidian/NAS folder)")
	asJSON := fs.Bool("json", false, "Output JSON")
	_ = fs.Parse(args)

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "vibefuel archive: %v\n", err)
		os.Exit(1)
	}
	vaultDir := archive.DefaultVaultDir(config.ResolveHomeDir(), cfg.Archive.DestDir)
	if strings.TrimSpace(*destDir) != "" {
		vaultDir = config.ExpandHome(*destDir)
	}

	switch action {
	case "sync", "run":
		sum, err := archive.SyncLocalVault(archive.SyncOptions{
			HomeDir:    config.ResolveHomeDir(),
			HostLabel:  cfg.General.HostLabel,
			VaultDir:   vaultDir,
			ClaudeDirs: cfg.Providers.Claude.Dirs,
			CodexHome:  cfg.Providers.Codex.CodexHome,
		})
		if err != nil {
			fmt.Fprintf(os.Stderr, "vibefuel archive sync failed: %v\n", err)
			os.Exit(1)
		}
		if *asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(sum)
			return
		}
		fmt.Printf("📦 VibeFuel Unified Session Vault (%s)\n", sum.VaultDir)
		fmt.Printf("   Host: %s | Copied: %d | Cursor SQLite Unpacked: %d | Unchanged: %d | Written: %.2f MB\n",
			sum.Host, sum.CopiedFiles, sum.ExportedCursor, sum.SkippedUnchanged, float64(sum.BytesWritten)/(1024*1024))
		var tools []string
		for k := range sum.ByTool {
			tools = append(tools, k)
		}
		sort.Strings(tools)
		for _, k := range tools {
			st := sum.ByTool[k]
			fmt.Printf("   • %-12s %4d session file(s)  (%.2f MB)\n", k+":", st.Files, float64(st.Bytes)/(1024*1024))
		}

	case "status", "list":
		vs, err := archive.InspectVault(vaultDir)
		if err != nil {
			fmt.Fprintf(os.Stderr, "vibefuel archive status failed: %v\n", err)
			os.Exit(1)
		}
		if *asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(vs)
			return
		}
		fmt.Printf("📦 VibeFuel Session Vault: %s\n", vs.VaultDir)
		fmt.Printf("   Total Hosts: %d | Archived Session Files: %d | Total Size: %.2f MB\n",
			vs.TotalHosts, vs.TotalFiles, float64(vs.TotalBytes)/(1024*1024))
		for _, h := range vs.Hosts {
			fmt.Printf("   [%s] %d files (%.2f MB) · last sync %s\n",
				h.Host, h.Files, float64(h.Bytes)/(1024*1024), h.LastSyncAt)
		}
	default:
		fmt.Fprintf(os.Stderr, "vibefuel archive: unknown subcommand %q (use 'sync' or 'status')\n", action)
		os.Exit(1)
	}
}

func runLicense(args []string) {
	action := "status"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		action = strings.ToLower(strings.TrimSpace(args[0]))
		args = args[1:]
	}

	// Allow positional key before or after flags for `vibefuel license activate <KEY>`
	var positionalKey string
	var flagArgs []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		if (a == "--config" || a == "-config" || a == "--endpoint" || a == "-endpoint") && i+1 < len(args) {
			flagArgs = append(flagArgs, a, args[i+1])
			i++
			continue
		}
		if strings.HasPrefix(a, "-") {
			flagArgs = append(flagArgs, a)
			continue
		}
		if positionalKey == "" {
			positionalKey = a
		}
	}

	fs := flag.NewFlagSet("license", flag.ExitOnError)
	cfgPath := fs.String("config", "", "Path to config.yaml")
	endpoint := fs.String("endpoint", "", "Override license activation gateway URL")
	asJSON := fs.Bool("json", false, "Output JSON")
	_ = fs.Parse(flagArgs)

	cfg, err := config.Load(*cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "vibefuel license: %v\n", err)
		os.Exit(1)
	}
	cfgDir := filepath.Dir(cfg.ConfigPath)
	ep := strings.TrimSpace(*endpoint)
	if ep == "" {
		ep = cfg.Entitlement.ActivationURL
	}

	switch action {
	case "status":
		rt := config.LoadOrInitRuntimeState(cfg.CacheDir)
		gate := entitlement.NewGate(entitlement.Config{
			Policy:        cfg.Entitlement.Policy,
			LicenseKey:    cfg.Entitlement.LicenseKey,
			ConfigDir:     cfgDir,
			FirstRunUnix:  rt.FirstRunUnix,
			UpgradeURL:    cfg.Entitlement.UpgradeURL,
			ActivationURL: ep,
		})
		st := gate.Evaluate(time.Now(), i18n.ResolveLang(cfg.General.Language))
		if *asJSON {
			enc := json.NewEncoder(os.Stdout)
			enc.SetIndent("", "  ")
			_ = enc.Encode(st)
			return
		}
		fmt.Printf("🔑 VibeFuel Entitlement: %s (tier=%s, policy=%s)\n", st.BadgeText, st.Tier, st.Policy)
		fmt.Printf("   Anonymized Device ID: %s\n", st.DeviceID)
		if st.LicenseMasked != "" {
			fmt.Printf("   Active License:       %s (up to %d Macs)\n", st.LicenseMasked, st.MaxDevices)
		} else {
			fmt.Printf("   Trial Days Remaining: %d day(s) · Upgrade: %s\n", st.TrialDaysLeft, st.UpgradeURL)
		}

	case "activate":
		if positionalKey == "" {
			fmt.Fprintln(os.Stderr, "Usage: vibefuel license activate <YOUR-CREEM-LICENSE-KEY>")
			os.Exit(1)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		stored, lease, err := entitlement.ActivateLicense(ctx, cfgDir, ep, positionalKey, entitlement.LocalDeviceID(), cfg.General.HostLabel)
		if err != nil {
			fmt.Fprintf(os.Stderr, "vibefuel license activate failed: %v\n", err)
			os.Exit(1)
		}
		rt := config.LoadOrInitRuntimeState(cfg.CacheDir)
		rt.LicenseKey = stored.LeaseToken
		_ = config.SaveRuntimeState(cfg.CacheDir, rt)

		fmt.Printf("✅ Activated VibeFuel %s on device %s (up to %d Macs)!\n", lease.Tier, stored.DeviceID, stored.MaxDevices)
		fmt.Printf("   Offline Ed25519 lease saved -> %s\n", entitlement.LicenseFilePath(cfgDir))

	case "deactivate":
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		if err := entitlement.DeactivateLicense(ctx, cfgDir, ep); err != nil {
			fmt.Fprintf(os.Stderr, "vibefuel license deactivate failed: %v\n", err)
			os.Exit(1)
		}
		rt := config.LoadOrInitRuntimeState(cfg.CacheDir)
		rt.LicenseKey = ""
		_ = config.SaveRuntimeState(cfg.CacheDir, rt)
		fmt.Println("✅ Deactivated license on this device and freed your Creem activation slot.")

	default:
		fmt.Fprintf(os.Stderr, "vibefuel license: unknown subcommand %q (use 'status', 'activate', or 'deactivate')\n", action)
		os.Exit(1)
	}
}

func printUsage() {
	fmt.Printf(`%s %s — The Fuel Gauge, Cache-Drain Ledger & Session Vault for AI Subscriptions

Usage:
  vibefuel [status] [--json | --tmux | --plain | --used | --remaining]
  vibefuel refresh                       Force live quota & ledger refresh
  vibefuel usage [today|week|month|all]  Inspect token ledger & <55%% cache-drain leaks
  vibefuel archive [sync|status]         Consolidate Claude/Codex/Cursor/Gemini session files
  vibefuel license status                Show device ID & Pro entitlement tier
  vibefuel license activate <KEY>        Activate Creem Pro license (offline Ed25519 lease)
  vibefuel license deactivate            Release this Mac's activation slot
  vibefuel serve [--listen ADDR]         Start local Web & MenuBar API daemon
  vibefuel setup-hooks                   Install passive zero-ban Claude Code statusLine hook
  vibefuel init                          Write default ~/.config/vibefuel/config.yaml
  vibefuel export-peer [--out FILE]      Export local ledger bundle for multi-host sync
  vibefuel version                       Print version info
`, version.AppName, version.Tag())
}
