package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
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

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	database, err := db.Open(cfg.DBPath())
	if err != nil {
		log.Fatalf("open db: %v", err)
	}
	defer database.Close()

	storeMgr, err := storage.NewManager(cfg)
	if err != nil {
		log.Fatalf("init storage: %v", err)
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
				evs, err := database.SweepExpired(ctx)
				if err != nil {
					log.Printf("ttl sweep error: %v", err)
					continue
				}
				for _, ev := range evs {
					bus.Publish(ev)
				}
			}
		}
	}()

	ln, err := net.Listen("tcp", cfg.Server.Listen)
	if err != nil {
		log.Fatalf("listen %s: %v", cfg.Server.Listen, err)
	}
	defer ln.Close()

	remoteMgr := tailscale.NewRemoteAccessManager(cfg)
	defer func() { _ = remoteMgr.StopTSNet() }()

	apiSrv := api.NewServer(cfg, database, storeMgr, bus, mediaProc, unfurlWorker, pluginMgr, remoteMgr.Resolver())
	apiSrv.SetRemoteAccessManager(remoteMgr)
	apiSrv.SetTailscaleProbe(remoteMgr.Status)
	apiSrv.SetToolsManager(toolsMgr)
	apiSrv.SetXDownloader(xdlWorker)
	apiSrv.SetAutoTagger(autoTagger)
	apiSrv.StartStorageMonitor(ctx)
	apiSrv.StartBackupScheduler(ctx)

	lanDiscEnabled := cfg.LANDiscoveryDefault()
	if raw, ok, err := database.GetMeta(ctx, "discovery.lan_enabled"); err == nil && ok {
		lanDiscEnabled = raw == "true"
	} else if database.GetPrefBool(ctx, "lan_discovery_enabled") {
		lanDiscEnabled = true
	}
	_, listenPortStr, _ := net.SplitHostPort(cfg.Server.Listen)
	listenPort := 7433
	if listenPortStr != "" {
		_, _ = fmt.Sscanf(listenPortStr, "%d", &listenPort)
	}
	discSvc := discovery.NewService(lanDiscEnabled, func() discovery.HubAnnouncement {
		libID, _ := database.LibraryID(context.Background())
		host := discovery.DefaultHostName()
		return discovery.HubAnnouncement{
			InstanceName: host,
			HostName:     host + ".local",
			IP:           discovery.LocalLANIP(),
			Port:         listenPort,
			LibraryID:    libID,
			Role:         cfg.Server.Role,
			PairEnabled:  true,
		}
	})
	apiSrv.SetDiscoveryService(discSvc)
	discSvc.Start(ctx)

	handler := apiSrv.Handler()
	remoteMgr.SetHandler(handler)

	if strings.EqualFold(cfg.Tailscale.Mode, "tsnet") || database.GetPrefBool(ctx, "tailscale.embedded_enabled") {
		if err := remoteMgr.StartTSNet(ctx); err != nil {
			log.Printf("tsnet: startup warning (local listener unaffected): %v", err)
		}
	}

	httpSrv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 15 * time.Second,
	}

	publicHint := fmt.Sprintf("http://%s", cfg.Server.Listen)
	if strings.EqualFold(cfg.Tailscale.Mode, "tsnet") || remoteMgr.IsEmbeddedActive() {
		publicHint += fmt.Sprintf(" + embedded tsnet (%s)", cfg.Tailscale.Hostname)
	} else if !strings.EqualFold(cfg.Tailscale.Mode, "none") {
		publicHint += fmt.Sprintf(" (pair with: tailscale serve --bg http://%s)", cfg.Server.Listen)
	}
	log.Printf("wzyrmd v%s listening on %s", version.Normalized(), publicHint)
	log.Printf("data_dir=%s storage=%s views_mirror=%v ffmpeg=%v ytdlp=%v auto_x_media=%v",
		cfg.DataDir, storeMgr.Store.BackendName(), storeMgr.EnableViewsMirror, mediaProc.HasFFmpeg(), xdlWorker.HasYtdlp(), xdlWorker.IsEnabled(ctx))

	errCh := make(chan error, 1)
	go func() {
		if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case <-ctx.Done():
		log.Println("wzyrmd shutting down...")
		shutCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = httpSrv.Shutdown(shutCtx)
		_ = remoteMgr.StopTSNet()
	case err := <-errCh:
		if err != nil {
			log.Fatalf("http serve error: %v", err)
		}
	}
}
