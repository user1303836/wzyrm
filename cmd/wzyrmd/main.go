package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/user1303836/wzyrm/internal/api"
	"github.com/user1303836/wzyrm/internal/autotag"
	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/discovery"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/importer"
	"github.com/user1303836/wzyrm/internal/importer/discord"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/plugins"
	"github.com/user1303836/wzyrm/internal/storage"
	"github.com/user1303836/wzyrm/internal/tailscale"
	"github.com/user1303836/wzyrm/internal/tools"
	"github.com/user1303836/wzyrm/internal/unfurl"
	"github.com/user1303836/wzyrm/internal/version"
	"github.com/user1303836/wzyrm/internal/watch"
	"github.com/user1303836/wzyrm/internal/xdl"
)

func main() {
	var (
		showVersion    = flag.Bool("version", false, "Print version and exit")
		desktopProbe   = flag.Bool("desktop-probe", false, "Print version, role and database path for desktop startup, then exit")
		configPath     = flag.String("config", "", "Path to config.toml")
		dataDir        = flag.String("data-dir", "", "Override data directory")
		listenAddr     = flag.String("listen", "", "Override HTTP listen address (e.g. 127.0.0.1:7433)")
		tsMode         = flag.String("ts-mode", "", "Tailscale mode: serve | tsnet | none")
		tsHostname     = flag.String("ts-hostname", "", "Embedded tsnet hostname")
		tsControlURL   = flag.String("ts-control-url", "", "Headscale control URL for tsnet mode")
		storageBackend = flag.String("storage-backend", "", "Storage backend: local | s3")
		noViews        = flag.Bool("no-views", false, "Disable views/ symlink mirror")
	)
	flag.Parse()

	if *showVersion {
		fmt.Println(version.String("wzyrmd"))
		return
	}

	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	if *dataDir != "" {
		cfg.SetDataDir(*dataDir)
	}
	if *listenAddr != "" {
		cfg.Server.Listen = *listenAddr
	}
	if *tsMode != "" {
		cfg.Tailscale.Mode = *tsMode
	}
	if *tsHostname != "" {
		cfg.Tailscale.Hostname = *tsHostname
	}
	if *tsControlURL != "" {
		cfg.Tailscale.ControlURL = *tsControlURL
	}
	if *storageBackend != "" {
		cfg.Storage.Backend = *storageBackend
	}
	if *noViews {
		cfg.Storage.EnableViewsMirror = false
	}
	cfg.Normalize()
	if *desktopProbe {
		if err := json.NewEncoder(os.Stdout).Encode(map[string]string{
			"version": version.Normalized(), "server_role": cfg.Server.Role, "db_path": cfg.DBPath(),
		}); err != nil {
			log.Fatal(err)
		}
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if os.Getenv("WZYRM_DESKTOP_PIPE") == "1" {
		_ = os.Unsetenv("WZYRM_DESKTOP_PIPE")
		// The desktop owns the only writer. EOF also covers crashes and updater exits.
		go func() {
			_, _ = io.Copy(io.Discard, os.Stdin)
			stop()
		}()
	}

	// A second desktop launch must not migrate a database served by another listener.
	ln, err := net.Listen("tcp", cfg.Server.Listen)
	if err != nil {
		log.Fatalf("listen %s: %v", cfg.Server.Listen, err)
	}
	defer ln.Close()

	database, err := db.Open(cfg.DBPath())
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer database.Close()

	storeMgr, err := storage.NewManager(cfg)
	if err != nil {
		log.Fatalf("init storage: %v", err)
	}
	if chs, err := database.ListChannels(ctx); err == nil {
		liveSlugs := make([]string, len(chs))
		for i, ch := range chs {
			liveSlugs[i] = ch.Slug
		}
		storeMgr.ReconcileMergeViews(liveSlugs)
	} else {
		storeMgr.CleanupStaleMergeViews()
	}

	bus := events.NewBus()
	mediaProc := media.NewProcessor(cfg, database, storeMgr, bus)
	mediaProc.Start(ctx)

	unfurlWorker := unfurl.NewWorker(cfg.Media.EnableUnfurl, database, storeMgr, bus)
	unfurlWorker.Start(ctx)

	toolsMgr := tools.NewManager(cfg.DataDir, cfg.Media.YtdlpPath)

	xdlWorker := xdl.NewWorker(cfg, database, storeMgr, bus, mediaProc)
	xdlWorker.SetToolsManager(toolsMgr)
	xdlWorker.Start(ctx)

	folderWatcher := watch.NewWatcher(cfg.Watch, database, storeMgr, bus, mediaProc)
	folderWatcher.Start(ctx)

	autoTagger := autotag.NewWorker(database, bus, autotag.NewPipeline(autotag.NewLocalTagger()))
	autoTagger.Start(ctx)

	pluginMgr := plugins.NewManager(cfg.PluginsDir(), bus)
	if err := pluginMgr.Load(); err != nil {
		log.Printf("plugins: load warning: %v", err)
	}
	pluginMgr.Start(ctx)

	remoteMgr := tailscale.NewRemoteAccessManager(cfg)
	defer func() { _ = remoteMgr.StopTSNet() }()

	apiSrv := api.NewServer(cfg, database, storeMgr, bus, mediaProc, unfurlWorker, pluginMgr, remoteMgr.Resolver())
	impMgr := importer.NewManager(importer.ManagerConfig{
		DataDir: cfg.DataDir,
		DB:      database,
		Store:   storeMgr,
		Bus:     bus,
		Media:   mediaProc,
		Unfurl:  unfurlWorker,
		XDL:     xdlWorker,
	})
	impMgr.RegisterProvider(discordProviderFromEnv())
	if err := impMgr.Startup(ctx); err != nil {
		log.Printf("importer: startup warning: %v", err)
	}
	apiSrv.SetImporter(impMgr)
	apiSrv.SetRemoteAccessManager(remoteMgr)
	apiSrv.SetTailscaleProbe(remoteMgr.Status)
	apiSrv.SetToolsManager(toolsMgr)
	apiSrv.SetXDownloader(xdlWorker)
	if autoInstallToolsAllowed() {
		xdlWorker.SetEnsureTools(func(ensureCtx context.Context) error {
			_, err := apiSrv.EnsureMediaTools(ensureCtx, api.EnsureMediaToolsOptions{
				Actor: "system:xdl",
			})
			return err
		})
	}
	apiSrv.SetAutoTagger(autoTagger)
	apiSrv.StartStorageMonitor(ctx)
	apiSrv.StartBackupScheduler(ctx)
	apiSrv.StartThemeWatcher(ctx)

	// Background TTL sweep for scratchpad / ephemeral items
	go func() {
		interval := time.Duration(cfg.TTL.SweepIntervalSeconds) * time.Second
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if err := apiSrv.SweepExpired(ctx); err != nil {
					log.Printf("ttl sweep error: %v", err)
				}
			}
		}
	}()

	discSvc := discovery.NewService(false, apiSrv.LANAnnouncement)
	apiSrv.SetDiscoveryService(discSvc)

	handler := apiSrv.Handler()
	remoteMgr.SetHandler(handler)

	httpSrv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 15 * time.Second,
	}

	// Start serving loopback HTTP before optional LAN/Tailscale startup so
	// /api/v1/health responds immediately and never blocks on external probes.
	errCh := make(chan error, 1)
	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	discSvc.Start(ctx)
	apiSrv.StartLAN(ctx, ln.Addr())

	if shouldAutoInstallMediaTools(ctx, cfg, database) {
		go startBackgroundMediaToolsProvision(ctx, apiSrv)
	}

	if strings.EqualFold(cfg.Tailscale.Mode, "tsnet") || database.GetPrefBool(ctx, "tailscale.embedded_enabled") {
		if err := remoteMgr.StartTSNet(ctx); err != nil {
			log.Printf("tsnet: startup warning (local listener unaffected): %v", err)
		}
	}

	listenAddrStr := cfg.Server.Listen
	if strings.HasSuffix(listenAddrStr, ":0") {
		listenAddrStr = ln.Addr().String()
	}
	publicHint := fmt.Sprintf("http://%s", listenAddrStr)
	if strings.EqualFold(cfg.Tailscale.Mode, "tsnet") || remoteMgr.IsEmbeddedActive() {
		publicHint += fmt.Sprintf(" + embedded tsnet (%s)", cfg.Tailscale.Hostname)
	} else if !strings.EqualFold(cfg.Tailscale.Mode, "none") {
		publicHint += fmt.Sprintf(" (pair with: tailscale serve --bg http://%s)", listenAddrStr)
	}
	log.Printf("wzyrmd v%s listening on %s", version.Normalized(), publicHint)
	log.Printf("data_dir=%s storage=%s views_mirror=%v ffmpeg=%v ytdlp=%v auto_x_media=%v",
		cfg.DataDir, storeMgr.Store.BackendName(), storeMgr.EnableViewsMirror, mediaProc.HasFFmpeg(), xdlWorker.HasYtdlp(), xdlWorker.IsEnabled(ctx))

	select {
	case <-ctx.Done():
		log.Println("wzyrmd shutting down...")
		shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		impMgr.Shutdown(shutCtx)
		_ = httpSrv.Shutdown(shutCtx)
		_ = remoteMgr.StopTSNet()
	case err := <-errCh:
		if err != nil {
			log.Fatalf("http serve error: %v", err)
		}
	}
}

func discordProviderFromEnv() *discord.Provider {
	apiBase := strings.TrimSpace(os.Getenv("WZYRM_DISCORD_API_BASE"))
	rawHosts := strings.TrimSpace(os.Getenv("WZYRM_DISCORD_CDN_ALLOW_HOSTS"))
	if apiBase == "" && rawHosts == "" {
		return discord.NewProvider(nil)
	}
	var allowHosts []string
	for _, h := range strings.Split(rawHosts, ",") {
		if trimmed := strings.TrimSpace(h); trimmed != "" {
			allowHosts = append(allowHosts, trimmed)
		}
	}
	cfg := discord.ClientConfig{
		APIBaseURL:        apiBase,
		AllowTestCDNHosts: allowHosts,
	}
	if apiBase != "" {
		apiHosts := append([]string(nil), allowHosts...)
		if u, err := url.Parse(apiBase); err == nil && u.Hostname() != "" {
			if u.Port() != "" {
				apiHosts = append(apiHosts, u.Host)
			} else {
				apiHosts = append(apiHosts, u.Hostname())
			}
		}
		cfg.HTTPClient = discord.NewSSRFHTTPClient(false, apiHosts)
	}
	return discord.NewProvider(discord.NewClient(cfg))
}

var runningUnderGoTest = false

func autoInstallToolsAllowed() bool {
	return autoInstallToolsAllowedWith(os.Getenv("WZYRM_AUTO_INSTALL_TOOLS"), runningUnderGoTest)
}

func autoInstallToolsAllowedWith(envVal string, inTest bool) bool {
	v := strings.TrimSpace(strings.ToLower(envVal))
	switch v {
	case "0", "false", "no", "off":
		return false
	case "1", "true", "yes", "on":
		return true
	}
	return !inTest
}

func shouldAutoInstallMediaTools(ctx context.Context, cfg *config.Config, database *db.DB) bool {
	if !autoInstallToolsAllowed() || cfg == nil || !cfg.Media.AutoDownloadMedia {
		return false
	}
	return xdl.EffectiveSettings(ctx, database, cfg).AutoDownloadMedia
}

func startBackgroundMediaToolsProvision(ctx context.Context, apiSrv *api.Server) {
	if apiSrv == nil || ctx.Err() != nil {
		return
	}
	if apiSrv.MediaToolsReady(ctx) {
		return
	}
	res, err := apiSrv.EnsureMediaTools(ctx, api.EnsureMediaToolsOptions{
		Actor: "system:startup",
	})
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("media-tools: background setup skipped/incomplete (will retry on demand): %v", err)
		}
		return
	}
	log.Printf("media-tools: ready (ytdlp=%v ffmpeg=%v js=%s)",
		res.Ytdlp.Installed, res.FFmpeg.Available(), res.JSRuntime.Name)
}
