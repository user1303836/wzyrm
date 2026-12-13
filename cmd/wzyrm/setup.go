package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
	"github.com/user1303836/wzyrm/internal/tailscale"
	"github.com/user1303836/wzyrm/internal/tools"
)

type doctorCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"` // "ok" | "warn" | "fail"
	Detail string `json:"detail"`
	Hint   string `json:"hint,omitempty"`
}

type doctorReport struct {
	OK       bool          `json:"ok"`
	Passed   int           `json:"passed"`
	Warnings int           `json:"warnings"`
	Failed   int           `json:"failed"`
	Checks   []doctorCheck `json:"checks"`
}

func cmdDoctor(ctx context.Context, c *Client, args []string, jsonOut bool) error {
	fs := flag.NewFlagSet("doctor", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "Path to config.toml")
	dataDir := fs.String("data-dir", "", "Override data directory")
	jsonFlag := fs.Bool("json", jsonOut, "JSON output")
	if err := parseFlagsInterleaved(fs, args); err != nil {
		return err
	}

	report := runDoctor(ctx, c, *cfgPath, *dataDir)

	if *jsonFlag {
		if err := printJSON(report); err != nil {
			return err
		}
	} else {
		fmt.Println("wzyrm doctor")
		fmt.Println()
		for _, chk := range report.Checks {
			tag := "[PASS]"
			switch chk.Status {
			case "warn":
				tag = "[WARN]"
			case "fail":
				tag = "[FAIL]"
			}
			fmt.Printf("%s %-16s %s\n", tag, chk.Name, chk.Detail)
			if chk.Hint != "" {
				fmt.Printf("       %-16s %s\n", "", "Fix: "+chk.Hint)
			}
		}
		fmt.Printf("\nSummary: %d passed, %d warnings, %d failed\n", report.Passed, report.Warnings, report.Failed)
	}

	if report.Failed > 0 {
		return fmt.Errorf("%d check(s) failed", report.Failed)
	}
	return nil
}

func runDoctor(ctx context.Context, c *Client, cfgPath, dataDirOverride string) doctorReport {
	var checks []doctorCheck
	add := func(chk doctorCheck) {
		checks = append(checks, chk)
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		add(doctorCheck{
			Name:   "config",
			Status: "fail",
			Detail: fmt.Sprintf("Could not read config: %v", err),
			Hint:   "Check TOML syntax in your config.toml or re-create it with 'wzyrm setup'",
		})
		cfg = config.Default()
		cfg.Normalize()
	}
	if dataDirOverride != "" {
		cfg.SetDataDir(dataDirOverride)
	}

	// 1. Data directory & write permissions
	add(checkDataDir(cfg))

	// 2. Storage permissions & stats
	add(checkStorage(cfg))

	// 3. Hub reachability
	hubURL := tailscale.NormalizeServeTarget(cfg.Server.Listen)
	if c != nil && c.ExplicitURL && c.BaseURL != "" {
		hubURL = c.BaseURL
	}
	add(checkHubReachable(ctx, c, hubURL))

	// 4. FFmpeg / FFprobe
	add(checkFFmpeg(cfg))

	// 5. yt-dlp (optional multi-platform video/audio auto-downloader)
	add(checkYtdlp(ctx, cfg))

	// 6. Tailscale CLI & connection + 7. Tailscale Serve
	ts := tailscale.ProbeCLI(ctx, cfg.Tailscale.Mode, cfg.Server.Listen)
	add(checkTailscaleConnection(cfg, ts))
	add(checkTailscaleServe(cfg, ts))

	var rep doctorReport
	rep.Checks = checks
	for _, chk := range checks {
		switch chk.Status {
		case "ok":
			rep.Passed++
		case "warn":
			rep.Warnings++
		case "fail":
			rep.Failed++
		}
	}
	rep.OK = rep.Failed == 0
	return rep
}

func checkDataDir(cfg *config.Config) doctorCheck {
	st, err := os.Stat(cfg.DataDir)
	if err != nil {
		if os.IsNotExist(err) {
			if perr := checkWritableDirOrParent(cfg.DataDir); perr != nil {
				return doctorCheck{
					Name:   "data_dir",
					Status: "fail",
					Detail: fmt.Sprintf("%s does not exist and parent is not writable (%v)", cfg.DataDir, perr),
					Hint:   fmt.Sprintf("Create a writable folder or pass --data-dir to 'wzyrm setup'"),
				}
			}
			return doctorCheck{
				Name:   "data_dir",
				Status: "warn",
				Detail: fmt.Sprintf("%s (not created yet)", cfg.DataDir),
				Hint:   "Run 'wzyrm setup' or start 'wzyrmd' to initialize it",
			}
		}
		return doctorCheck{
			Name:   "data_dir",
			Status: "fail",
			Detail: fmt.Sprintf("%s (%v)", cfg.DataDir, err),
			Hint:   fmt.Sprintf("Check folder permissions on %s", cfg.DataDir),
		}
	}
	if !st.IsDir() {
		return doctorCheck{
			Name:   "data_dir",
			Status: "fail",
			Detail: fmt.Sprintf("%s exists but is not a directory", cfg.DataDir),
			Hint:   "Move or rename that file, or choose another data_dir in config.toml",
		}
	}
	if err := probeDirWritable(cfg.DataDir); err != nil {
		return doctorCheck{
			Name:   "data_dir",
			Status: "fail",
			Detail: fmt.Sprintf("%s is not writable (%v)", cfg.DataDir, err),
			Hint:   fmt.Sprintf("Run: chmod u+rwx %q", cfg.DataDir),
		}
	}
	detail := fmt.Sprintf("%s (writable", cfg.DataDir)
	if dbSt, err := os.Stat(cfg.DBPath()); err == nil {
		detail += fmt.Sprintf(", wzyrm.db %s", formatBytesHuman(dbSt.Size()))
	} else {
		detail += ", no database yet"
	}
	detail += ")"
	return doctorCheck{
		Name:   "data_dir",
		Status: "ok",
		Detail: detail,
	}
}

func checkStorage(cfg *config.Config) doctorCheck {
	backend := strings.ToLower(strings.TrimSpace(cfg.Storage.Backend))
	if backend == "" {
		backend = "local"
	}

	if backend == "s3" {
		if cfg.Storage.S3.Endpoint == "" || cfg.Storage.S3.Bucket == "" ||
			cfg.Storage.S3.AccessKeyID == "" || cfg.Storage.S3.SecretAccessKey == "" {
			return doctorCheck{
				Name:   "storage",
				Status: "fail",
				Detail: "S3 backend selected, but endpoint/bucket/credentials are incomplete",
				Hint:   "Set [storage.s3] in config.toml or WZYRM_S3_* environment variables",
			}
		}
	}

	blobDir := cfg.Storage.BlobDir
	if err := checkWritableDirOrParent(blobDir); err != nil {
		return doctorCheck{
			Name:   "storage",
			Status: "fail",
			Detail: fmt.Sprintf("%s blob folder %s is not writable (%v)", backend, blobDir, err),
			Hint:   fmt.Sprintf("Ensure %q exists and is writable by your user", blobDir),
		}
	}

	var blobs, bytes int64
	if st, err := os.Stat(blobDir); err == nil && st.IsDir() {
		ls := &storage.LocalStore{Root: blobDir}
		blobs, bytes, _ = ls.Stats()
	}

	cowLabel := "CoW off"
	if cfg.Storage.EnableCoWClone {
		cowLabel = "CoW on"
	}
	detail := fmt.Sprintf("%s (%s · %d blobs · %s · %s)", backend, blobDir, blobs, formatBytesHuman(bytes), cowLabel)
	return doctorCheck{
		Name:   "storage",
		Status: "ok",
		Detail: detail,
	}
}

func checkHubReachable(ctx context.Context, c *Client, hubURL string) doctorCheck {
	probeClient := NewClient(hubURL, c.Token, c.Device)
	probeClient.HTTP = &http.Client{Timeout: 2 * time.Second}

	hctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	var health struct {
		OK      bool   `json:"ok"`
		Version string `json:"version"`
	}
	if err := probeClient.doJSON(hctx, http.MethodGet, "/api/v1/health", nil, &health); err != nil || !health.OK {
		return doctorCheck{
			Name:   "hub",
			Status: "warn",
			Detail: fmt.Sprintf("Not reachable at %s", hubURL),
			Hint:   "Start the hub with 'wzyrmd' or open the wzyrm Desktop app",
		}
	}

	detail := fmt.Sprintf("Reachable at %s (v%s)", hubURL, health.Version)
	var st model.SystemStatus
	if err := probeClient.doJSON(hctx, http.MethodGet, "/api/v1/status", nil, &st); err == nil && st.Hub.Version != "" {
		detail = fmt.Sprintf("Reachable at %s (v%s · %d items · %d channels · %d pinned)",
			hubURL, st.Hub.Version, st.Hub.ItemCount, st.Hub.ChannelCount, st.Hub.PinnedCount)
	}
	return doctorCheck{
		Name:   "hub",
		Status: "ok",
		Detail: detail,
	}
}

func checkFFmpeg(cfg *config.Config) doctorCheck {
	ffmpeg := media.FindBinary(cfg.Media.FFmpegPath, "ffmpeg")
	ffprobe := media.FindBinary(cfg.Media.FFprobePath, "ffprobe")
	if ffmpeg != "" && ffprobe != "" {
		return doctorCheck{
			Name:   "ffmpeg",
			Status: "ok",
			Detail: fmt.Sprintf("Available (%s)", ffmpeg),
		}
	}
	installHint := "Install ffmpeg for audio waveforms and video thumbnails"
	switch runtime.GOOS {
	case "darwin":
		installHint = "Optional — run 'brew install ffmpeg' for audio waveforms and video thumbnails"
	case "linux":
		installHint = "Optional — run 'sudo apt install ffmpeg' (or your distro's package manager) for audio waveforms and video thumbnails"
	case "windows":
		installHint = "Optional — run 'winget install Gyan.FFmpeg' for audio waveforms and video thumbnails"
	}
	return doctorCheck{
		Name:   "ffmpeg",
		Status: "warn",
		Detail: "Not found (images still work; audio waveforms and video posters need ffmpeg)",
		Hint:   installHint,
	}
}

func checkYtdlp(ctx context.Context, cfg *config.Config) doctorCheck {
	st := tools.NewManager(cfg.DataDir, cfg.Media.YtdlpPath).Status(ctx)
	if st.Installed {
		origin := "system"
		if st.Managed {
			origin = "managed"
		}
		ver := ""
		if st.Version != "" {
			ver = " " + st.Version
		}
		return doctorCheck{
			Name:   "ytdlp",
			Status: "ok",
			Detail: fmt.Sprintf("Available%s (%s · %s)", ver, origin, st.Path),
		}
	}
	return doctorCheck{
		Name:   "ytdlp",
		Status: "warn",
		Detail: "Not found (X/Bluesky/Pinterest/Reddit photo posts still auto-download; video/audio links use yt-dlp when installed)",
		Hint:   "Optional — click 'Install yt-dlp' in Settings, or run 'wzyrm setup --install-ytdlp'",
	}
}

func checkTailscaleConnection(cfg *config.Config, ts model.TailscaleStatus) doctorCheck {
	switch ts.Mode {
	case "none":
		return doctorCheck{
			Name:   "tailscale",
			Status: "ok",
			Detail: `Disabled (mode = "none", local / LAN only)`,
		}
	case "tsnet":
		return doctorCheck{
			Name:   "tailscale",
			Status: "ok",
			Detail: fmt.Sprintf("Embedded tsnet mode configured (hostname: %s)", cfg.Tailscale.Hostname),
		}
	}

	if !ts.Installed {
		return doctorCheck{
			Name:   "tailscale",
			Status: "warn",
			Detail: "Tailscale CLI not found (local access works fine)",
			Hint:   "Install Tailscale from https://tailscale.com/download to use wzyrm on your phone & other devices",
		}
	}
	if !ts.Connected {
		return doctorCheck{
			Name:   "tailscale",
			Status: "warn",
			Detail: "Tailscale is installed, but not connected",
			Hint:   "Open the Tailscale app and sign in, or run 'tailscale up'",
		}
	}
	detail := "Connected"
	if ts.DNSName != "" {
		detail = fmt.Sprintf("Connected as %s", ts.DNSName)
	}
	if ts.TailnetName != "" {
		detail += fmt.Sprintf(" (%s)", ts.TailnetName)
	}
	return doctorCheck{
		Name:   "tailscale",
		Status: "ok",
		Detail: detail,
	}
}

func checkTailscaleServe(cfg *config.Config, ts model.TailscaleStatus) doctorCheck {
	switch ts.Mode {
	case "none":
		return doctorCheck{
			Name:   "tailscale_serve",
			Status: "ok",
			Detail: `Skipped (mode = "none")`,
		}
	case "tsnet":
		return doctorCheck{
			Name:   "tailscale_serve",
			Status: "ok",
			Detail: "Handled directly by embedded tsnet listener",
		}
	}

	target := tailscale.NormalizeServeTarget(cfg.Server.Listen)
	if ts.ServeActive {
		return doctorCheck{
			Name:   "tailscale_serve",
			Status: "ok",
			Detail: fmt.Sprintf("Active at %s -> %s", ts.ServeURL, target),
		}
	}
	if !ts.Installed || !ts.Connected {
		return doctorCheck{
			Name:   "tailscale_serve",
			Status: "warn",
			Detail: "Not active (waiting for Tailscale connection)",
			Hint:   "Sign in to Tailscale first, then run 'wzyrm setup --enable-serve'",
		}
	}
	return doctorCheck{
		Name:   "tailscale_serve",
		Status: "warn",
		Detail: fmt.Sprintf("Not configured for %s yet", target),
		Hint:   fmt.Sprintf("Run 'wzyrm setup --enable-serve' (or 'tailscale serve --bg %s')", target),
	}
}

// --- wzyrm setup ---

type setupResult struct {
	ConfigPath      string                `json:"config_path"`
	ConfigCreated   bool                  `json:"config_created"`
	DataDir         string                `json:"data_dir"`
	LocalURL        string                `json:"local_url"`
	HubRunning      bool                  `json:"hub_running"`
	Tailscale       model.TailscaleStatus `json:"tailscale"`
	ServeConfigured bool                  `json:"serve_configured"`
	ServeError      string                `json:"serve_error,omitempty"`
	YtdlpInstalled  bool                  `json:"ytdlp_installed,omitempty"`
	YtdlpVersion    string                `json:"ytdlp_version,omitempty"`
	YtdlpPath       string                `json:"ytdlp_path,omitempty"`
	YtdlpError      string                `json:"ytdlp_error,omitempty"`
}

func cmdSetup(ctx context.Context, c *Client, args []string, jsonOut bool) error {
	fs := flag.NewFlagSet("setup", flag.ContinueOnError)
	cfgFlag := fs.String("config", "", "Path to config.toml (default: ~/.wzyrm/config.toml)")
	dataDirFlag := fs.String("data-dir", "", "Data directory (default: ~/.wzyrm)")
	listenFlag := fs.String("listen", "", "Hub listen address (default: 127.0.0.1:7433)")
	enableServe := fs.Bool("enable-serve", false, "Configure 'tailscale serve --bg' for private HTTPS access on phone/PC")
	installYtdlp := fs.Bool("install-ytdlp", false, "Download and SHA-256 verify managed yt-dlp into <data_dir>/bin/")
	nonInteractive := fs.Bool("yes", false, "Skip interactive prompts")
	jsonFlag := fs.Bool("json", jsonOut, "JSON output")
	if err := parseFlagsInterleaved(fs, args); err != nil {
		return err
	}

	// Determine data dir and config path cleanly.
	rawDataDir := "~/.wzyrm"
	if envDir := os.Getenv("WZYRM_DATA_DIR"); envDir != "" {
		rawDataDir = envDir
	}
	if *dataDirFlag != "" {
		rawDataDir = *dataDirFlag
	}
	expandedDataDir := config.ExpandHome(rawDataDir)

	targetCfgPath := *cfgFlag
	if targetCfgPath == "" {
		if *dataDirFlag != "" {
			targetCfgPath = filepath.Join(expandedDataDir, "config.toml")
		} else if envCfg := os.Getenv("WZYRM_CONFIG"); envCfg != "" {
			targetCfgPath = envCfg
		} else {
			targetCfgPath = filepath.Join(expandedDataDir, "config.toml")
		}
	}
	targetCfgPath = config.ExpandHome(targetCfgPath)

	listenAddr := "127.0.0.1:7433"
	if envListen := os.Getenv("WZYRM_LISTEN"); envListen != "" {
		listenAddr = envListen
	}
	if *listenFlag != "" {
		listenAddr = *listenFlag
	}

	if err := os.MkdirAll(expandedDataDir, 0o755); err != nil {
		return fmt.Errorf("create data directory %s: %w", expandedDataDir, err)
	}

	res := setupResult{
		ConfigPath: targetCfgPath,
		DataDir:    expandedDataDir,
	}

	// 1. Write default config.toml if absent (never overwrite user's existing config).
	if _, err := os.Stat(targetCfgPath); os.IsNotExist(err) {
		if err := os.MkdirAll(filepath.Dir(targetCfgPath), 0o755); err != nil {
			return fmt.Errorf("create config directory: %w", err)
		}
		if err := os.WriteFile(targetCfgPath, []byte(renderDefaultConfig(rawDataDir, listenAddr)), 0o644); err != nil {
			return fmt.Errorf("write default config %s: %w", targetCfgPath, err)
		}
		res.ConfigCreated = true
	}

	cfg, err := config.Load(targetCfgPath)
	if err != nil {
		return fmt.Errorf("load config %s: %w", targetCfgPath, err)
	}
	if *dataDirFlag != "" {
		cfg.SetDataDir(*dataDirFlag)
	}
	if *listenFlag != "" {
		cfg.Server.Listen = *listenFlag
	}
	cfg.Normalize()

	res.DataDir = cfg.DataDir
	res.LocalURL = tailscale.NormalizeServeTarget(cfg.Server.Listen)

	// 2. Check if local hub is currently running.
	probeClient := NewClient(res.LocalURL, c.Token, c.Device)
	probeClient.HTTP = &http.Client{Timeout: 1500 * time.Millisecond}
	var health struct {
		OK bool `json:"ok"`
	}
	if err := probeClient.doJSON(ctx, http.MethodGet, "/api/v1/health", nil, &health); err == nil && health.OK {
		res.HubRunning = true
	}

	// 3. Check Tailscale status and optionally enable `tailscale serve`.
	ts := tailscale.ProbeCLI(ctx, cfg.Tailscale.Mode, cfg.Server.Listen)
	shouldEnableServe := *enableServe

	if !shouldEnableServe && !*jsonFlag && !*nonInteractive && !isStdinPiped() &&
		ts.Mode == "serve" && ts.Installed && ts.Connected && !ts.ServeActive {
		fmt.Printf("Tailscale is connected (%s).\n", ts.DNSName)
		fmt.Printf("Enable private HTTPS access for your phone & other devices via Tailscale Serve? [Y/n] ")
		reader := bufio.NewReader(os.Stdin)
		line, _ := reader.ReadString('\n')
		ans := strings.ToLower(strings.TrimSpace(line))
		if ans == "" || ans == "y" || ans == "yes" {
			shouldEnableServe = true
		}
		fmt.Println()
	}

	if shouldEnableServe {
		if !ts.Installed {
			res.ServeError = "Tailscale CLI not found — install Tailscale from https://tailscale.com/download first"
		} else if !ts.Connected {
			res.ServeError = "Tailscale is not signed in — open the Tailscale app (or run 'tailscale up') first"
		} else if !ts.ServeActive {
			out, err := tailscale.EnableServe(ctx, cfg.Server.Listen)
			if err != nil {
				msg := err.Error()
				if out != "" {
					msg = out
				}
				res.ServeError = msg
			} else {
				res.ServeConfigured = true
				ts = tailscale.ProbeCLI(ctx, cfg.Tailscale.Mode, cfg.Server.Listen)
				if !ts.ServeActive && ts.DNSName != "" {
					ts.ServeActive = true
					ts.ServeURL = "https://" + ts.DNSName
				}
			}
		} else {
			res.ServeConfigured = true
		}
	}
	res.Tailscale = ts

	if *installYtdlp {
		if !*jsonFlag {
			fmt.Println("Installing SHA-256 verified yt-dlp...")
		}
		tm := tools.NewManager(cfg.DataDir, cfg.Media.YtdlpPath)
		ytSt, ytErr := tm.InstallOrUpdate(ctx)
		if ytErr != nil {
			res.YtdlpError = ytErr.Error()
		} else {
			res.YtdlpInstalled = ytSt.Installed
			res.YtdlpVersion = ytSt.Version
			res.YtdlpPath = ytSt.Path
		}
	}

	if *jsonFlag {
		return printJSON(res)
	}

	printSetupSummary(res)

	if *enableServe && res.ServeError != "" {
		return fmt.Errorf("enable tailscale serve: %s", res.ServeError)
	}
	if *installYtdlp && res.YtdlpError != "" {
		return fmt.Errorf("install yt-dlp: %s", res.YtdlpError)
	}
	return nil
}

func printSetupSummary(res setupResult) {
	fmt.Println("wzyrm setup")
	fmt.Println()

	if res.ConfigCreated {
		fmt.Printf("  Config:     Created %s\n", res.ConfigPath)
	} else {
		fmt.Printf("  Config:     Using existing %s\n", res.ConfigPath)
	}
	fmt.Printf("  Data dir:   %s\n", res.DataDir)
	if res.HubRunning {
		fmt.Printf("  Hub status: Running at %s\n", res.LocalURL)
	} else {
		fmt.Printf("  Hub status: Not running yet (start with 'wzyrmd' or open the wzyrm Desktop app)\n")
	}

	switch {
	case !res.Tailscale.Installed:
		fmt.Println("  Tailscale:  Not installed (local access works now; install Tailscale anytime for phone & multi-device sync)")
	case !res.Tailscale.Connected:
		fmt.Println("  Tailscale:  Installed, not signed in (open the Tailscale app or run 'tailscale up')")
	case res.Tailscale.ServeActive:
		fmt.Printf("  Tailscale:  Private HTTPS active at %s\n", res.Tailscale.ServeURL)
	default:
		fmt.Printf("  Tailscale:  Connected as %s (HTTPS sharing not enabled yet)\n", res.Tailscale.DNSName)
	}

	if res.ServeError != "" {
		fmt.Printf("\n  Note: Could not configure Tailscale Serve automatically:\n  %s\n", res.ServeError)
		fmt.Printf("  Try running manually: tailscale serve --bg %s\n", res.LocalURL)
	}
	if res.YtdlpInstalled {
		fmt.Printf("  yt-dlp:     Installed %s (%s)\n", res.YtdlpVersion, res.YtdlpPath)
	} else if res.YtdlpError != "" {
		fmt.Printf("\n  Note: Could not install yt-dlp: %s\n", res.YtdlpError)
	}

	fmt.Println()
	fmt.Println("Where to open wzyrm:")
	fmt.Printf("  Mac / Windows (this computer):  %s  (or open the wzyrm Desktop app)\n", res.LocalURL)

	switch {
	case res.Tailscale.ServeActive && res.Tailscale.ServeURL != "":
		fmt.Printf("  Other computers (Mac/Win):      %s\n", res.Tailscale.ServeURL)
		fmt.Printf("  Phone (Android / iOS):          %s\n", res.Tailscale.ServeURL)
		fmt.Println("    Tip: On Android Chrome, tap menu -> Add to Home screen to share photos, links & files straight into wzyrm.")
	case res.Tailscale.Connected && res.Tailscale.DNSName != "":
		fmt.Printf("  Phone & other devices:          Run 'wzyrm setup --enable-serve' to unlock https://%s\n", res.Tailscale.DNSName)
	default:
		fmt.Println("  Phone & other devices:          Install Tailscale (https://tailscale.com/download), then run 'wzyrm setup --enable-serve'")
	}

	if !res.HubRunning {
		fmt.Println()
		fmt.Println("Next step: start the hub with 'wzyrmd' (or launch the wzyrm Desktop app), then verify with 'wzyrm doctor'.")
	}
}

func renderDefaultConfig(dataDir, listenAddr string) string {
	return fmt.Sprintf(`# wzyrm configuration
# Created by 'wzyrm setup'. Safe to edit anytime.

data_dir = %q

[server]
listen = %q
max_direct_upload_mb = 64

[tailscale]
# "serve" uses your machine's Tailscale app (tailscale serve --bg http://%s)
# "none" keeps wzyrm strictly local/LAN; "tsnet" embeds a standalone Tailscale node
mode = "serve"
trust_serve_headers = true
hostname = "wzyrm"

[storage]
backend = "local"
enable_views_mirror = true
enable_cow_clone = true

[media]
enable_processing = true
enable_unfurl = true
auto_download_media = true
auto_download_x_media = true
max_download_mb = 500

[ttl]
sweep_interval_seconds = 300
`, dataDir, listenAddr, listenAddr)
}

func checkWritableDirOrParent(dir string) error {
	if st, err := os.Stat(dir); err == nil {
		if !st.IsDir() {
			return fmt.Errorf("not a directory")
		}
		return probeDirWritable(dir)
	}
	cur := filepath.Dir(dir)
	for {
		if st, err := os.Stat(cur); err == nil {
			if !st.IsDir() {
				return fmt.Errorf("parent %s is not a directory", cur)
			}
			return probeDirWritable(cur)
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return fmt.Errorf("no existing parent directory")
		}
		cur = parent
	}
}

func probeDirWritable(dir string) error {
	f, err := os.CreateTemp(dir, ".wzyrm-doctor-*")
	if err != nil {
		return err
	}
	name := f.Name()
	_ = f.Close()
	_ = os.Remove(name)
	return nil
}

func formatBytesHuman(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}
	div, exp := int64(unit), 0
	for v := n / unit; v >= unit; v /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(n)/float64(div), "KMGTPE"[exp])
}
