package api

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/user1303836/wzyrm/internal/autotag"
	"github.com/user1303836/wzyrm/internal/backup"
	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/discovery"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/importer"
	"github.com/user1303836/wzyrm/internal/importer/discord"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/plugins"
	"github.com/user1303836/wzyrm/internal/storage"
	"github.com/user1303836/wzyrm/internal/tailscale"
	"github.com/user1303836/wzyrm/internal/themes"
	"github.com/user1303836/wzyrm/internal/tools"
	"github.com/user1303836/wzyrm/internal/unfurl"
	"github.com/user1303836/wzyrm/internal/version"
	"github.com/user1303836/wzyrm/internal/webui"
	"github.com/user1303836/wzyrm/internal/xdl"
)

var Version = version.Normalized()

type ctxKey string

const authCtxKey ctxKey = "wzyrm_auth"

type AuthInfo struct {
	ActorID       string
	Scopes        []string
	IsToken       bool
	TokenID       string
	IsDevice      bool
	DeviceID      string
	DeviceName    string
	LocalOwner    bool
	FromCookie    bool
	refreshScopes func(context.Context) ([]string, error)
}

// IdentityResolver optionally resolves Tailscale WhoIs identity (e.g. from tsnet).
type IdentityResolver func(r *http.Request) (actorID string, ok bool)

// TailscaleStatusProbe returns live Tailscale connectivity and Serve status.
type TailscaleStatusProbe func(ctx context.Context) model.TailscaleStatus

type Server struct {
	cfgMu      sync.Mutex
	cfg        *config.Config
	db         *db.DB
	store      *storage.Manager
	migrator   *storage.Migrator
	backups    *backup.Manager
	imports    *importer.Manager
	bus        *events.Bus
	media      *media.Processor
	unfurl     *unfurl.Worker
	xdl        *xdl.Worker
	autotag    *autotag.Worker
	plugins      *plugins.Manager
	themes       *themes.Store
	themeWatchMu sync.Mutex
	themeWatcher *themes.Watcher
	tools        *tools.Manager
	ffmpeg        *tools.FFmpegInstaller
	deno          *tools.DenoInstaller
	ffmpegMu      sync.Mutex
	ffmpegJob     *ffmpegInstall
	mediaToolsMu  sync.Mutex
	mediaToolsJob *mediaToolsInstall
	extIconMu  sync.Mutex
	resolver   IdentityResolver
	mux        *http.ServeMux
	startedAt  time.Time

	tsMu       sync.Mutex
	tsProbe    TailscaleStatusProbe
	tsProbing  chan struct{}
	tsCacheTTL time.Duration
	tsCachedAt time.Time
	tsCached   model.TailscaleStatus

	remoteAccess      *tailscale.RemoteAccessManager
	tsEnableServeFn   func(ctx context.Context, listenAddr string) (string, error)
	tsDisableServeFn  func(ctx context.Context) (string, error)
	tsStartEmbeddedFn func(ctx context.Context) error
	tsStopEmbeddedFn  func() error
	pairMu              sync.Mutex // Order pairing transitions, code rate limits, transient metadata, and live events.
	pairingTransport    http.RoundTripper
	pairRateMu          sync.Mutex
	pairRate            map[string][]time.Time
	pairCodeRate        map[string][]time.Time
	pairMeta            map[string]pairingMetaEntry
	lan                 lanListener
	discovery           *discovery.Service
	discoveryScanFn     func(ctx context.Context, selfLibraryID string) []discovery.DiscoveredHub
	tailscaleDiscoverFn func(ctx context.Context, selfLibraryID string) []discovery.DiscoveredHub
	handoffMu         sync.Mutex
	handoffRunning    bool
	handoffState      HandoffState
	handoffLastEmit   time.Time
	uploadMu          sync.Mutex
	uploadLocks       map[string]*uploadLockEntry
	offlinePinMu      sync.Mutex
	visualDecode      chan struct{}
	streamMu          sync.Mutex
	streams           map[*eventStream]struct{}
	semanticCache     *semanticGridCache
}

type uploadLockEntry struct {
	mu   sync.Mutex
	refs int
}

func (s *Server) lockUpload(id string) func() {
	s.uploadMu.Lock()
	if s.uploadLocks == nil {
		s.uploadLocks = make(map[string]*uploadLockEntry)
	}
	e, ok := s.uploadLocks[id]
	if !ok {
		e = &uploadLockEntry{}
		s.uploadLocks[id] = e
	}
	e.refs++
	s.uploadMu.Unlock()

	e.mu.Lock()
	return func() {
		e.mu.Unlock()
		s.uploadMu.Lock()
		e.refs--
		if e.refs == 0 {
			delete(s.uploadLocks, id)
		}
		s.uploadMu.Unlock()
	}
}

func NewServer(
	cfg *config.Config,
	database *db.DB,
	store *storage.Manager,
	bus *events.Bus,
	mediaProc *media.Processor,
	unfurlWorker *unfurl.Worker,
	pluginMgr *plugins.Manager,
	resolver IdentityResolver,
) *Server {
	s := &Server{
		cfg:        cfg,
		db:         database,
		store:      store,
		backups:    backup.NewManager(cfg, database, store),
		bus:        bus,
		media:      mediaProc,
		unfurl:     unfurlWorker,
		plugins:    pluginMgr,
		themes:     themes.NewStore(cfg.ThemesDir()),
		tools:      tools.NewManager(cfg.DataDir, cfg.Media.YtdlpPath),
		ffmpeg:     tools.NewFFmpegInstaller(),
		deno:       tools.NewDenoInstaller(),
		resolver:   resolver,
		mux:        http.NewServeMux(),
		startedAt:  time.Now(),
		tsCacheTTL: 3 * time.Second,

		visualDecode:  make(chan struct{}, 1),
		semanticCache: newSemanticGridCache(semanticCacheMaxSize),
	}
	s.themeWatcher = themes.NewWatcher(s.themes, s.onThemesWatchedChange, themes.WatcherOptions{})
	impMgr := importer.NewManager(importer.ManagerConfig{
		DataDir: cfg.DataDir,
		DB:      database,
		Store:   store,
		Bus:     bus,
		Media:   mediaProc,
		Unfurl:  unfurlWorker,
	})
	impMgr.RegisterProvider(discord.NewProvider(nil))
	s.imports = impMgr
	s.initMigrator()
	s.registerRoutes()
	return s
}

func (s *Server) StartThemeWatcher(ctx context.Context) {
	s.StartThemeWatcherWithOptions(ctx, themes.WatcherOptions{})
}

func (s *Server) StartThemeWatcherWithOptions(ctx context.Context, opts themes.WatcherOptions) {
	if s == nil || s.themes == nil {
		return
	}
	s.themeWatchMu.Lock()
	if opts.PollInterval > 0 || opts.Debounce > 0 || s.themeWatcher == nil {
		s.themeWatcher = themes.NewWatcher(s.themes, s.onThemesWatchedChange, opts)
	}
	w := s.themeWatcher
	s.themeWatchMu.Unlock()
	w.Start(ctx)
}

func (s *Server) WaitThemeWatcher() {
	if s == nil {
		return
	}
	s.themeWatchMu.Lock()
	w := s.themeWatcher
	s.themeWatchMu.Unlock()
	if w != nil {
		w.Wait()
	}
}

func (s *Server) recordThemesPublished(list []model.CustomTheme) {
	if s == nil {
		return
	}
	s.themeWatchMu.Lock()
	w := s.themeWatcher
	s.themeWatchMu.Unlock()
	if w != nil {
		w.RecordPublished(list)
	}
}

func (s *Server) onThemesWatchedChange(ctx context.Context, list []model.CustomTheme) {
	if s == nil || s.db == nil || s.bus == nil {
		return
	}
	if s.db.RelocatedTo(ctx) != "" {
		return
	}
	if ev, err := s.db.AppendEvent(ctx, "themes.updated", "system:themes-watcher", list); err == nil {
		s.bus.Publish(ev)
	}
}

// SetTailscaleProbe sets a custom status probe (e.g. from tsnet transport or tests).
func (s *Server) SetTailscaleProbe(fn TailscaleStatusProbe) {
	s.tsMu.Lock()
	defer s.tsMu.Unlock()
	s.tsProbe = fn
	s.tsCachedAt = time.Time{}
	s.tsProbing = nil
}

// SetTailscaleCacheTTL overrides the short Tailscale status probe cache TTL.
func (s *Server) SetTailscaleCacheTTL(ttl time.Duration) {
	s.tsMu.Lock()
	defer s.tsMu.Unlock()
	s.tsCacheTTL = ttl
	s.tsCachedAt = time.Time{}
	s.tsProbing = nil
}

func (s *Server) SetXDownloader(w *xdl.Worker) {
	s.xdl = w
	if s.imports != nil {
		s.imports.SetXDownloader(w)
	}
}

func (s *Server) SetImporter(m *importer.Manager) {
	if m != nil {
		if s.imports != nil && s.imports != m {
			s.imports.Shutdown(context.Background())
		}
		s.imports = m
	}
}

func (s *Server) Importer() *importer.Manager {
	return s.imports
}

func (s *Server) SetToolsManager(m *tools.Manager) {
	if m != nil {
		s.tools = m
	}
}

func (s *Server) SetAutoTagger(w *autotag.Worker) {
	s.autotag = w
}

func (s *Server) autoTagSettings(ctx context.Context) autotag.Settings {
	if s.autotag != nil {
		return s.autotag.Settings(ctx)
	}
	return autotag.EffectiveSettings(ctx, s.db, nil)
}

func (s *Server) ytdlpStatus(ctx context.Context) tools.ToolStatus {
	if s.tools != nil {
		return s.tools.Status(ctx)
	}
	return tools.NewManager(s.cfg.DataDir, s.cfg.Media.YtdlpPath).Status(ctx)
}

func (s *Server) mediaSettings(ctx context.Context) xdl.MediaSettings {
	if s.xdl != nil {
		return s.xdl.Settings(ctx)
	}
	return xdl.EffectiveSettings(ctx, s.db, s.cfg)
}

func (s *Server) cachedTailscaleLocked() (model.TailscaleStatus, bool) {
	if s.tsCachedAt.IsZero() || time.Since(s.tsCachedAt) >= s.tsCacheTTL {
		return model.TailscaleStatus{}, false
	}
	return s.tsCached, true
}

func (s *Server) probeTailscale(ctx context.Context, refresh bool) model.TailscaleStatus {
	s.tsMu.Lock()
	// Share cold misses, including failures, without holding tsMu during CLI calls.
	for !refresh && s.tsCacheTTL > 0 {
		if cached, ok := s.cachedTailscaleLocked(); ok {
			s.tsMu.Unlock()
			return cached
		}
		if s.tsProbing == nil {
			break
		}
		done := s.tsProbing
		s.tsMu.Unlock()
		select {
		case <-done:
			s.tsMu.Lock()
		case <-ctx.Done():
			return model.TailscaleStatus{}
		}
	}
	probe := s.tsProbe
	done := make(chan struct{})
	s.tsProbing = done
	s.tsMu.Unlock()

	var st model.TailscaleStatus
	if probe != nil {
		st = probe(ctx)
	} else {
		st = tailscale.ProbeCLI(ctx, s.cfg.Tailscale.Mode, s.cfg.Server.Listen)
	}
	if !st.ServeActive || strings.TrimSpace(st.ServeURL) == "" {
		st.ServeActive = false
		st.ServeVerified = false
		st.ServeURL = ""
	} else {
		st.ServeVerified = true
	}

	s.tsMu.Lock()
	// A forced refresh or probe change supersedes any older result.
	if s.tsProbing == done {
		s.tsProbing = nil
		if ctx.Err() == nil {
			s.tsCached = st
			s.tsCachedAt = time.Now()
		}
	} else if !refresh && s.tsCacheTTL > 0 {
		st, _ = s.cachedTailscaleLocked()
	}
	close(done)
	s.tsMu.Unlock()
	return st
}

func (s *Server) Handler() http.Handler {
	return s.corsAndAuth(s.mux)
}

func (s *Server) registerRoutes() {
	// Health, Status, Storage, Backups, Offline Pins, Prefs & Bootstrap
	s.mux.HandleFunc("GET /api/v1/health", s.handleHealth)
	s.mux.HandleFunc("GET /api/v1/status", s.handleStatus)
	s.mux.HandleFunc("POST /api/v1/storage/reconnect", s.handleStorageReconnect)
	s.mux.HandleFunc("GET /api/v1/storage/volumes", s.handleListStorageVolumes)
	s.mux.HandleFunc("POST /api/v1/storage/inspect", s.handleInspectStorage)
	s.mux.HandleFunc("GET /api/v1/storage/migration", s.handleGetStorageMigration)
	s.mux.HandleFunc("POST /api/v1/storage/migration/start", s.handleStartStorageMigration)
	s.mux.HandleFunc("POST /api/v1/storage/migration/cancel", s.handleCancelStorageMigration)
	s.mux.HandleFunc("POST /api/v1/storage/migration/cleanup", s.handleCleanupStorageMigration)
	s.mux.HandleFunc("GET /api/v1/offline-pins", s.handleListOfflinePins)
	s.mux.HandleFunc("POST /api/v1/offline-pins", s.handleCreateOfflinePin)
	s.mux.HandleFunc("DELETE /api/v1/offline-pins/{kind}/{id}", s.handleDeleteOfflinePin)
	s.registerBackups()
	s.registerImports()
	s.mux.HandleFunc("GET /api/v1/prefs", s.handleGetPrefs)
	s.mux.HandleFunc("PUT /api/v1/prefs", s.handleUpdatePrefs)
	s.mux.HandleFunc("GET /api/v1/bootstrap", s.handleBootstrap)
	s.mux.HandleFunc("GET /api/v1/sync", s.handleSync)

	// Device Pairing & Revocable Device Sessions
	s.mux.HandleFunc("POST /api/v1/pairing", s.handleCreatePairing)
	s.mux.HandleFunc("POST /api/v1/pairing/request", s.handleRequestPairing)
	s.mux.HandleFunc("POST /api/v1/pairing/request-by-code", s.handleRequestPairingByCode)
	s.mux.HandleFunc("POST /api/v1/pairing/nearby-request", s.handleNearbyPairingRequest)
	s.mux.HandleFunc("POST /api/v1/pairing/tailscale-request", s.handleTailscalePairingRequest)
	s.mux.HandleFunc("GET /api/v1/pairing/poll", s.handlePollPairing)
	s.mux.HandleFunc("POST /api/v1/pairing/claim", s.handleClaimPairing)
	s.mux.HandleFunc("GET /api/v1/pairing/{id}", s.handleGetPairing)
	s.mux.HandleFunc("POST /api/v1/pairing/{id}/approve", s.handleApprovePairing)
	s.mux.HandleFunc("POST /api/v1/pairing/{id}/deny", s.handleDenyPairing)
	s.mux.HandleFunc("GET /api/v1/devices", s.handleListDevices)
	s.mux.HandleFunc("PATCH /api/v1/devices/{id}", s.handleRenameDevice)
	s.mux.HandleFunc("DELETE /api/v1/devices/{id}", s.handleRevokeDevice)

	// LAN mDNS Discovery
	s.mux.HandleFunc("GET /api/v1/discovery/nearby", s.handleDiscoverNearby)
	s.mux.HandleFunc("GET /api/v1/discovery/config", s.handleDiscoveryConfig)
	s.mux.HandleFunc("POST /api/v1/discovery/config", s.handleDiscoveryConfig)

	// In-Place Library Relocation Handoff (Target + Source)
	s.mux.HandleFunc("POST /api/v1/handoff/check-blobs", s.handleHandoffCheckBlobs)
	s.mux.HandleFunc("PUT /api/v1/handoff/blobs/{hash}", s.handleHandoffPutBlob)
	s.mux.HandleFunc("POST /api/v1/handoff/commit", s.handleHandoffCommit)
	s.mux.HandleFunc("POST /api/v1/handoff/inspect", s.handleHandoffInspect)
	s.mux.HandleFunc("GET /api/v1/handoff/status", s.handleHandoffStatus)
	s.mux.HandleFunc("POST /api/v1/handoff/start", s.handleHandoffStart)
	s.mux.HandleFunc("POST /api/v1/handoff/unretire", s.handleHandoffUnretire)

	// In-App Tailscale Serve & Embedded tsnet Control
	s.mux.HandleFunc("POST /api/v1/tailscale/enable-serve", s.handleTailscaleEnableServe)
	s.mux.HandleFunc("POST /api/v1/tailscale/disable-serve", s.handleTailscaleDisableServe)
	s.mux.HandleFunc("POST /api/v1/tailscale/tsnet/start", s.handleTailscaleStartTSNet)
	s.mux.HandleFunc("POST /api/v1/tailscale/tsnet/stop", s.handleTailscaleStopTSNet)

	// Real-time WebSocket & event replay
	s.mux.HandleFunc("GET /api/v1/events", s.handleEventsWS)
	s.mux.HandleFunc("GET /api/v1/events/log", s.handleEventsLog)

	// Categories
	s.mux.HandleFunc("GET /api/v1/categories", s.handleListCategories)
	s.mux.HandleFunc("POST /api/v1/categories", s.handleCreateCategory)
	s.mux.HandleFunc("PATCH /api/v1/categories/{id}", s.handleUpdateCategory)
	s.mux.HandleFunc("DELETE /api/v1/categories/{id}", s.handleDeleteCategory)

	// Channels
	s.mux.HandleFunc("GET /api/v1/channels", s.handleListChannels)
	s.mux.HandleFunc("POST /api/v1/channels", s.handleCreateChannel)
	s.mux.HandleFunc("POST /api/v1/channels/reorder", s.handleReorderChannels)
	s.mux.HandleFunc("POST /api/v1/channels/merge/preview", s.handlePreviewMergeChannels)
	s.mux.HandleFunc("POST /api/v1/channels/merge", s.handleMergeChannels)
	s.mux.HandleFunc("GET /api/v1/channels/{id}", s.handleGetChannel)
	s.mux.HandleFunc("PATCH /api/v1/channels/{id}", s.handleUpdateChannel)
	s.mux.HandleFunc("DELETE /api/v1/channels/{id}", s.handleDeleteChannel)
	s.mux.HandleFunc("GET /api/v1/channels/{id}/local-folder", s.handleChannelFolder)
	s.mux.HandleFunc("PUT /api/v1/channels/{id}/local-folder", s.handleChannelFolder)
	s.mux.HandleFunc("DELETE /api/v1/channels/{id}/local-folder", s.handleChannelFolder)
	s.mux.HandleFunc("POST /api/v1/channels/{id}/local-folder/import", s.handleImportChannelFolder)

	// Threads (standalone + reply threads)
	s.mux.HandleFunc("GET /api/v1/channels/{id}/threads", s.handleListThreads)
	s.mux.HandleFunc("POST /api/v1/channels/{id}/threads", s.handleCreateThread)
	s.mux.HandleFunc("DELETE /api/v1/threads/{id}", s.handleDeleteThread)

	// Items
	s.mux.HandleFunc("GET /api/v1/links/lookup", s.handleLookupLink)
	s.mux.HandleFunc("POST /api/v1/links/{id}/cache-media", s.handleCacheLinkMedia)
	s.mux.HandleFunc("POST /api/v1/links/{id}/refresh", s.handleRefreshLink)
	s.mux.HandleFunc("POST /api/v1/export/bundle", s.handleExportBundle)
	s.mux.HandleFunc("POST /api/v1/take/lookup", s.handleTakeLookup)
	s.mux.HandleFunc("POST /api/v1/take/verify", s.handleTakeVerify)
	s.mux.HandleFunc("GET /api/v1/items", s.handleListGlobalItems)
	s.mux.HandleFunc("POST /api/v1/items", s.handleCreateItem)
	s.mux.HandleFunc("POST /api/v1/items/batch", s.handleBatchItems)
	s.mux.HandleFunc("GET /api/v1/channels/{id}/items", s.handleListChannelItems)
	s.mux.HandleFunc("POST /api/v1/channels/{id}/items", s.handleCreateItem)
	s.mux.HandleFunc("POST /api/v1/channels/{id}/items/copy", s.handleCopyItems)
	s.mux.HandleFunc("POST /api/v1/channels/{id}/tab-dumps", s.handleCreateTabDump)
	s.mux.HandleFunc("GET /api/v1/tab-dumps/{itemId}", s.handleGetTabDump)
	s.mux.HandleFunc("POST /api/v1/tab-dumps/{itemId}/auto-extract", s.handleAutoExtractTabDump)
	s.mux.HandleFunc("GET /api/v1/items/{id}", s.handleGetItem)
	s.mux.HandleFunc("GET /api/v1/items/{id}/text", s.handleItemText)
	s.mux.HandleFunc("POST /api/v1/fields/read", s.handleReadFields)
	s.mux.HandleFunc("GET /api/v1/items/{id}/around", s.handleListItemsAround)
	s.mux.HandleFunc("PATCH /api/v1/items/{id}", s.handleUpdateItem)
	s.mux.HandleFunc("PATCH /api/v1/items/{id}/at/{seq}", s.handleUpdateItem)
	s.mux.HandleFunc("DELETE /api/v1/items/{id}", s.handleDeleteItem)
	s.mux.HandleFunc("POST /api/v1/items/{id}/tags", s.handleModifyItemTags)
	s.mux.HandleFunc("POST /api/v1/attachments/{id}/tags", s.handleModifyAttachmentTags)
	s.mux.HandleFunc("POST /api/v1/items/{id}/attachments", s.handleAddAttachment)
	s.mux.HandleFunc("POST /api/v1/items/{id}/clipboard", s.handleSendClipboard)
	s.mux.HandleFunc("POST /api/v1/items/{id}/retry-media", s.handleRetryItemMedia)
	s.mux.HandleFunc("POST /api/v1/items/{id}/download-media", s.handleRetryItemMedia)

	s.mux.HandleFunc("POST /api/v1/items/{id}/restore", s.handleRestore("item"))
	s.mux.HandleFunc("POST /api/v1/attachments/{id}/restore", s.handleRestore("attachment"))
	s.mux.HandleFunc("GET /api/v1/trash", s.handleListTrash)
	s.mux.HandleFunc("DELETE /api/v1/trash/{kind}/{id}", s.handlePurgeTrash)
	s.mux.HandleFunc("POST /api/v1/trash/empty", s.handlePurgeTrash)

	s.mux.HandleFunc("POST /api/v1/tools/media/install", s.handleInstallMediaTools)
	s.mux.HandleFunc("POST /api/v1/tools/ytdlp/install", s.handleInstallYtdlp)
	s.mux.HandleFunc("POST /api/v1/tools/ffmpeg/install", s.handleInstallFFmpeg)

	// Chunked resumable uploads
	s.mux.HandleFunc("POST /api/v1/uploads", s.handleCreateUpload)
	s.mux.HandleFunc("GET /api/v1/uploads/{id}", s.handleGetUpload)
	s.mux.HandleFunc("PATCH /api/v1/uploads/{id}", s.handleUploadChunk)
	s.mux.HandleFunc("POST /api/v1/uploads/{id}/complete", s.handleCompleteUpload)

	// Attachments & Blobs (HTTP Range streaming + derived thumbnails/sprites + audio slice + metadata + OCR text)
	s.mux.HandleFunc("PATCH /api/v1/attachments/{id}", s.handleRenameAttachment)
	s.mux.HandleFunc("DELETE /api/v1/attachments/{id}", s.handleDeleteAttachment)
	s.mux.HandleFunc("DELETE /api/v1/attachments/{id}/at/{seq}", s.handleDeleteAttachment)
	s.mux.HandleFunc("GET /api/v1/attachments/{id}/content", s.handleServeAttachmentContent)
	s.mux.HandleFunc("GET /api/v1/attachments/{id}/thumb", s.handleServeAttachmentThumb)
	s.mux.HandleFunc("GET /api/v1/attachments/{id}/preview", s.handleServeAttachmentPreview)
	s.mux.HandleFunc("GET /api/v1/attachments/{id}/sprite", s.handleServeAttachmentSprite)
	s.mux.HandleFunc("GET /api/v1/attachments/{id}/slice", s.handleSliceAttachment)
	s.mux.HandleFunc("GET /api/v1/attachments/{id}/video-slice", s.handleSliceAttachment)
	s.mux.HandleFunc("POST /api/v1/attachments/{id}/clips", s.handleSaveVideoClip)
	s.mux.HandleFunc("GET /api/v1/attachments/{id}/location", s.handleAttachmentLocation)
	s.mux.HandleFunc("GET /api/v1/attachments/{id}/metadata", s.handleAttachmentMetadata)
	s.mux.HandleFunc("PATCH /api/v1/attachments/{id}/text", s.handleUpdateAttachmentText)
	s.mux.HandleFunc("GET /api/v1/blobs/{hash}", s.handleServeBlob)

	// Shared OS file-extension icon cache
	s.mux.HandleFunc("GET /api/v1/ext-icons/{ext}", s.handleGetExtIcon)
	s.mux.HandleFunc("PUT /api/v1/ext-icons/{ext}", s.handlePutExtIcon)

	// Saved views & auto-routing rules
	s.mux.HandleFunc("GET /api/v1/views", s.handleListViews)
	s.mux.HandleFunc("POST /api/v1/views", s.handleCreateView)
	s.mux.HandleFunc("PATCH /api/v1/views/{id}", s.handleUpdateView)
	s.mux.HandleFunc("DELETE /api/v1/views/{id}", s.handleDeleteView)
	s.mux.HandleFunc("DELETE /api/v1/views/{id}/if-current", s.handleDeleteCurrentView)

	s.mux.HandleFunc("GET /api/v1/rules", s.handleListRules)
	s.mux.HandleFunc("POST /api/v1/rules", s.handleCreateRule)
	s.mux.HandleFunc("PATCH /api/v1/rules/{id}", s.handleUpdateRule)
	s.mux.HandleFunc("DELETE /api/v1/rules/{id}", s.handleDeleteRule)

	// Custom user themes
	s.mux.HandleFunc("GET /api/v1/themes", s.handleListThemes)
	s.mux.HandleFunc("GET /api/v1/themes/{file}", s.handleGetThemeCSS)
	s.mux.HandleFunc("POST /api/v1/themes", s.handleSaveTheme)
	s.mux.HandleFunc("POST /api/v1/themes/validate", s.handleValidateTheme)
	s.mux.HandleFunc("DELETE /api/v1/themes/{id}", s.handleDeleteTheme)

	// Expiring read-only shares (authenticated management + public /s/* read-only routes)
	s.mux.HandleFunc("GET /api/v1/shares", s.handleListShares)
	s.mux.HandleFunc("POST /api/v1/shares", s.handleCreateShare)
	s.mux.HandleFunc("DELETE /api/v1/shares/{id}", s.handleRevokeShare)
	s.mux.HandleFunc("GET /s/{token}", s.handlePublicSharePage)
	s.mux.HandleFunc("GET /s/{token}/a/{attID}", s.handlePublicShareAttachment)

	// Search, Semantic Grid & Tags
	s.mux.HandleFunc("GET /api/v1/semantic-grid", s.handleSemanticGrid)
	s.mux.HandleFunc("GET /api/v1/files", s.handleFiles)
	s.mux.HandleFunc("GET /api/v1/audio", s.handleAudio)
	s.mux.HandleFunc("POST /api/v1/audio", s.handleAudio)
	s.mux.HandleFunc("GET /api/v1/search", s.handleSearch)
	s.mux.HandleFunc("GET /api/v1/usage", s.handleListUsage)
	s.mux.HandleFunc("POST /api/v1/usage", s.handleRecordUsage)
	s.mux.HandleFunc("GET /api/v1/attachments/{id}/similar", s.handleSearch)
	s.mux.HandleFunc("POST /api/v1/search/similar", s.handleSearch)
	s.mux.HandleFunc("GET /api/v1/tags", s.handleListTags)

	// Tokens
	s.mux.HandleFunc("GET /api/v1/tokens", s.handleListTokens)
	s.mux.HandleFunc("POST /api/v1/tokens", s.handleCreateToken)
	s.mux.HandleFunc("DELETE /api/v1/tokens/{id}", s.handleRevokeToken)

	// Plugins
	s.mux.HandleFunc("GET /api/v1/plugins/actions", s.handleListPluginActions)
	s.mux.HandleFunc("POST /api/v1/plugins/actions/{plugin}/{action}", s.handleInvokePluginAction)

	// Android PWA Web Share Target
	s.mux.HandleFunc("POST /share-target", s.handleShareTarget)

	// Return JSON 404 for unknown /api/* paths instead of falling through to SPA index.html
	s.mux.HandleFunc("/api/", func(w http.ResponseWriter, r *http.Request) {
		writeError(w, http.StatusNotFound, "not found")
	})

	// Embedded Web/PWA UI
	s.mux.Handle("/", webui.Handler())
}

func (s *Server) corsAndAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cleanPath := path.Clean(r.URL.Path)
		isAPI := strings.HasPrefix(cleanPath, "/api/") || cleanPath == "/share-target"
		if cleanPath == "/api/v1/take/lookup" || cleanPath == "/api/v1/take/verify" {
			w.Header().Set("Cache-Control", "private, no-store")
		}

		origin := r.Header.Get("Origin")
		if isAPI || origin != "" {
			w.Header().Add("Vary", "Origin")
		}
		if origin != "" {
			if s.isTrustedOrigin(origin, r) {
				w.Header().Set("Access-Control-Allow-Origin", origin)
				w.Header().Set("Access-Control-Allow-Credentials", "true")
				w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Range, If-None-Match, X-Upload-Offset, X-Device-Name, X-Wzyrm-Client, X-Wzyrm-Icon-Source")
				w.Header().Set("Access-Control-Expose-Headers", "ETag")
				w.Header().Set("Access-Control-Allow-Methods", "GET, HEAD, POST, PATCH, PUT, DELETE, OPTIONS")
			} else if isAPI && (r.Method != http.MethodGet && r.Method != http.MethodHead) {
				writeError(w, http.StatusForbidden, "origin not allowed")
				return
			}
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		if !isAPI {
			if cleanPath == "/pair" {
				w.Header().Set("Referrer-Policy", "no-referrer")
			}
			next.ServeHTTP(w, r)
			return
		}
		if cleanPath == "/api/v1/pairing" || strings.HasPrefix(cleanPath, "/api/v1/pairing/") {
			w.Header().Set("Cache-Control", "no-store")
		}
		if isPublicAPIPath(r.Method, cleanPath) {
			next.ServeHTTP(w, r)
			return
		}

		auth, failure := s.authenticate(r)
		if failure != nil {
			if w.Header().Get("Cache-Control") == "" {
				w.Header().Set("Cache-Control", "no-store")
			}
			writeError(w, failure.status, failure.code)
			return
		}
		if relocatedTo := s.db.RelocatedTo(r.Context()); relocatedTo != "" && isRelocationBlockedWrite(r.Method, cleanPath) {
			libID, _ := s.db.LibraryID(r.Context())
			writeJSON(w, http.StatusConflict, map[string]any{
				"error":        "library_relocated",
				"relocated_to": relocatedTo,
				"library_id":   libID,
			})
			return
		}
		ctx := context.WithValue(r.Context(), authCtxKey, auth)
		if auth.IsToken && auth.TokenID != "" {
			ctx = db.WithTokenID(ctx, auth.TokenID)
		}
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func isRelocationBlockedWrite(method, cleanPath string) bool {
	if method == http.MethodGet || method == http.MethodHead || method == http.MethodOptions {
		return false
	}
	for _, allowed := range []string{
		"/api/v1/handoff/",
		"/api/v1/devices",
		"/api/v1/prefs",
		"/api/v1/themes/validate",
		"/api/v1/storage/reconnect",
		"/api/v1/discovery/",
		"/api/v1/tailscale/",
		"/api/v1/pairing",
	} {
		if cleanPath == allowed || strings.HasPrefix(cleanPath, allowed) {
			return false
		}
	}
	return true
}

func isPublicAPIPath(method, cleanPath string) bool {
	if cleanPath == "/api/v1/health" {
		return true
	}
	switch cleanPath {
	case "/api/v1/pairing/request", "/api/v1/pairing/request-by-code", "/api/v1/pairing/nearby-request", "/api/v1/pairing/tailscale-request", "/api/v1/pairing/claim":
		return method == http.MethodPost
	case "/api/v1/pairing/poll", "/api/v1/backups/oauth/gdrive/callback",
		"/api/v1/backups/oauth/dropbox/callback", "/api/v1/backups/oauth/onedrive/callback":
		return method == http.MethodGet
	}
	return false
}

// An empty host signals a malformed authority. Port zero means no explicit port.
func splitAuthority(raw string) (string, uint16) {
	host := raw
	var port uint16
	if strings.HasPrefix(raw, "[") && strings.HasSuffix(raw, "]") {
		host = raw[1 : len(raw)-1]
	} else if strings.Contains(raw, ":") {
		h, p, err := net.SplitHostPort(raw)
		if err != nil {
			return "", 0
		}
		n, err := strconv.ParseUint(p, 10, 16)
		if err != nil || n == 0 {
			return "", 0
		}
		host, port = h, uint16(n)
	}
	if strings.HasPrefix(raw, "[") {
		ip, err := netip.ParseAddr(host)
		if err != nil || !ip.Is6() || ip.Zone() != "" {
			return "", 0
		}
		return ip.String(), port
	}
	return dnsHostname(host), port
}

func dnsHostname(name string) string {
	name = strings.TrimSuffix(name, ".")
	if name == "" || len(name) > 253 {
		return ""
	}
	for label := range strings.SplitSeq(name, ".") {
		if label == "" || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return ""
		}
		for _, c := range label {
			if c == '-' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' {
				continue
			}
			return ""
		}
	}
	return strings.ToLower(name)
}

func hubURLHostname(raw string) string {
	if raw == "" {
		return ""
	}
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return ""
	}
	host, _ := splitAuthority(u.Host)
	return host
}

func (s *Server) isTrustedOrigin(origin string, r *http.Request) bool {
	u, err := url.Parse(origin)
	if err != nil || u.User != nil || u.ForceQuery || u.RawQuery != "" || strings.Contains(origin, "#") {
		return false
	}
	if u.Path != "" && u.Path != "/" {
		return false
	}
	hostname, port := splitAuthority(u.Host)
	if hostname == "" {
		return false
	}
	switch u.Scheme {
	case "tauri":
		return hostname == "localhost"
	case "chrome-extension", "moz-extension", "safari-web-extension":
		return true
	case "http", "https":
		if hostname == "localhost" || hostname == "127.0.0.1" || hostname == "::1" || hostname == "tauri.localhost" {
			return true
		}
		sameOriginHost := func(raw string) bool {
			h, p := splitAuthority(raw)
			return h == hostname && effectivePort(u.Scheme, p) == effectivePort(u.Scheme, port)
		}
		if sameOriginHost(r.Host) {
			return true
		}
		if isLoopbackRequest(r) && s.cfg.Tailscale.TrustServeHeaders {
			if hosts := r.Header.Values("X-Forwarded-Host"); len(hosts) == 1 && sameOriginHost(strings.TrimSpace(hosts[0])) {
				return true
			}
		}
		s.tsMu.Lock()
		ts, _ := s.cachedTailscaleLocked()
		s.tsMu.Unlock()
		return s.isTrustedTailscaleHost(hostname, ts)
	default:
		return false
	}
}

func effectivePort(scheme string, port uint16) uint16 {
	if port != 0 {
		return port
	}
	if scheme == "https" {
		return 443
	}
	return 80
}

func (s *Server) isTrustedTailscaleHost(host string, ts model.TailscaleStatus) bool {
	if host == "" {
		return false
	}
	if ts.EmbeddedActive || strings.EqualFold(strings.TrimSpace(s.cfg.Tailscale.Mode), "tsnet") {
		if host == dnsHostname(strings.TrimSpace(s.cfg.Tailscale.Hostname)) {
			return true
		}
	}
	if !ts.Connected {
		return false
	}
	dns := dnsHostname(strings.TrimSpace(ts.DNSName))
	short, _, _ := strings.Cut(dns, ".")
	return host == dns || host == short || ts.ServeActive && host == hubURLHostname(ts.ServeURL)
}

// A forwarded name can further restrict implicit access, never replace Host.
func (s *Server) isTrustedHost(r *http.Request) bool {
	if !s.trustedAuthority(r.Context(), r.Host) {
		return false
	}
	hosts := r.Header.Values("X-Forwarded-Host")
	return len(hosts) == 0 || len(hosts) == 1 && s.trustedAuthority(r.Context(), strings.TrimSpace(hosts[0]))
}

func (s *Server) trustedAuthority(ctx context.Context, raw string) bool {
	host, _ := splitAuthority(raw)
	if host == "" {
		return false
	}
	if _, err := netip.ParseAddr(host); err == nil || host == "localhost" {
		return true
	}
	if host == hubURLHostname(s.cfg.Server.BaseURL) {
		return true
	}

	s.tsMu.Lock()
	ts, fresh := s.cachedTailscaleLocked()
	s.tsMu.Unlock()
	if s.isTrustedTailscaleHost(host, ts) {
		return true
	}
	if fresh {
		return false
	}
	// An aborted request must not cancel the shared status probe.
	ts = s.probeTailscale(context.WithoutCancel(ctx), false)
	return s.isTrustedTailscaleHost(host, ts)
}

func (s *Server) wsOriginPatterns(r *http.Request) ([]string, bool) {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return nil, true
	}
	if !s.isTrustedOrigin(origin, r) {
		return nil, false
	}
	// coder/websocket uses path.Match. Quote the IPv6 bracket in the validated origin.
	return []string{strings.ReplaceAll(strings.TrimSuffix(origin, "/"), "[", "\\[")}, true
}

type authFailure struct {
	status int
	code   string
}

func credentialFailure(err error, rejected string) *authFailure {
	if errors.Is(err, db.ErrNotFound) {
		return &authFailure{http.StatusUnauthorized, rejected}
	}
	return &authFailure{http.StatusServiceUnavailable, "auth_unavailable"}
}

func (s *Server) authenticate(r *http.Request) (AuthInfo, *authFailure) {
	// Explicit credentials take precedence. Never fall back to another identity on failure.
	var rawTok string
	if ah := r.Header.Get("Authorization"); strings.HasPrefix(ah, "Bearer ") {
		rawTok = strings.TrimSpace(strings.TrimPrefix(ah, "Bearer "))
	} else if qtok := r.URL.Query().Get("token"); qtok != "" {
		rawTok = qtok
	}
	fromCookie := false
	if rawTok == "" {
		if c, err := r.Cookie("wzyrm_session"); err == nil {
			rawTok = strings.TrimSpace(c.Value)
			fromCookie = rawTok != ""
		}
	}
	if fromCookie || strings.HasPrefix(rawTok, db.DeviceTokenPrefix) {
		dev, err := s.db.AuthenticateDeviceSession(r.Context(), rawTok)
		if err != nil {
			return AuthInfo{}, credentialFailure(err, "invalid_device_session")
		}
		return AuthInfo{
			ActorID:    "device:" + dev.ID,
			Scopes:     []string{"*"},
			IsDevice:   true,
			DeviceID:   dev.ID,
			DeviceName: dev.Name,
			FromCookie: fromCookie,
		}, nil
	}
	if rawTok != "" {
		tok, err := s.db.AuthenticateToken(r.Context(), rawTok)
		if err != nil {
			return AuthInfo{}, credentialFailure(err, "unauthorized")
		}
		tokID := tok.ID
		return AuthInfo{
			ActorID: tok.ActorID,
			Scopes:  tok.Scopes,
			IsToken: true,
			TokenID: tokID,
			refreshScopes: func(ctx context.Context) ([]string, error) {
				return s.db.TokenScopes(ctx, tokID)
			},
		}, nil
	}

	// Everything below trusts the connection or proxy headers, which a rebound page controls.
	if !s.isTrustedHost(r) {
		return AuthInfo{}, &authFailure{http.StatusUnauthorized, "pairing_required"}
	}

	loopback := isLoopbackRequest(r)
	if loopback && !forwardedRequest(r) {
		return AuthInfo{ActorID: "local-owner", LocalOwner: true, Scopes: []string{"*"}}, nil
	}

	if !s.requireDevicePairing(r.Context()) {
		if loopback && s.cfg.Tailscale.TrustServeHeaders {
			if login := strings.TrimSpace(r.Header.Get("Tailscale-User-Login")); login != "" {
				return AuthInfo{ActorID: login, Scopes: []string{"*"}}, nil
			}
		}
		if !loopback && s.resolver != nil {
			if actor, ok := s.resolver(r); ok {
				return AuthInfo{ActorID: actor, Scopes: []string{"*"}}, nil
			}
		}
	}
	return AuthInfo{}, &authFailure{http.StatusUnauthorized, "pairing_required"}
}

func (s *Server) requireDevicePairing(ctx context.Context) bool {
	host, _, _ := net.SplitHostPort(s.cfg.Server.Listen)
	// An explicit network bind is protected even when discovery is off.
	return s.lan.enabled.Load() || s.lan.bound.Load() != nil ||
		(!isLoopbackAddr(s.cfg.Server.Listen) && !strings.EqualFold(host, "localhost")) || s.db.RequireDevicePairing(ctx)
}

func hasAnyHeaderValue(h http.Header, name string) bool {
	for _, v := range h.Values(name) {
		if strings.TrimSpace(v) != "" {
			return true
		}
	}
	return false
}

func forwardedRequest(r *http.Request) bool {
	return hasAnyHeaderValue(r.Header, "Forwarded") || hasAnyHeaderValue(r.Header, "X-Forwarded-For") ||
		hasAnyHeaderValue(r.Header, "X-Forwarded-Host") || hasAnyHeaderValue(r.Header, "X-Forwarded-Proto") ||
		hasAnyHeaderValue(r.Header, "Tailscale-User-Login") || hasAnyHeaderValue(r.Header, "Tailscale-User-Name")
}

func authFromCtx(ctx context.Context) AuthInfo {
	if a, ok := ctx.Value(authCtxKey).(AuthInfo); ok {
		return a
	}
	return AuthInfo{}
}

func (a *AuthInfo) reloadTokenScopes(ctx context.Context) bool {
	if !a.IsToken || a.refreshScopes == nil {
		return false
	}
	fresh, err := a.refreshScopes(ctx)
	if err != nil {
		a.Scopes = nil
		return true
	}
	a.Scopes = fresh
	return true
}

func requireScope(w http.ResponseWriter, r *http.Request, scope string) (AuthInfo, bool) {
	a := authFromCtx(r.Context())
	if !db.TokenHasScope(a.Scopes, scope) {
		if a.reloadTokenScopes(r.Context()) && db.TokenHasScope(a.Scopes, scope) {
			return a, true
		}
		writeError(w, http.StatusForbidden, "missing required scope: "+scope)
		return a, false
	}
	return a, true
}

func requireAnyScope(w http.ResponseWriter, r *http.Request, scopes ...string) (AuthInfo, bool) {
	a := authFromCtx(r.Context())
	hasAny := func(have []string) bool {
		for _, sc := range scopes {
			if db.TokenHasScope(have, sc) {
				return true
			}
		}
		return false
	}
	if hasAny(a.Scopes) {
		return a, true
	}
	if a.reloadTokenScopes(r.Context()) && hasAny(a.Scopes) {
		return a, true
	}
	writeError(w, http.StatusForbidden, "missing required scope: "+strings.Join(scopes, " or "))
	return a, false
}

func requireAnyItemWriteScope(w http.ResponseWriter, r *http.Request) (AuthInfo, bool) {
	a := authFromCtx(r.Context())
	hasWrite := func(have []string) bool {
		if db.TokenHasScope(have, "items:write") {
			return true
		}
		for _, sc := range have {
			if strings.HasPrefix(sc, "items:write:") && len(sc) > len("items:write:") {
				return true
			}
		}
		return false
	}
	if hasWrite(a.Scopes) {
		return a, true
	}
	if a.reloadTokenScopes(r.Context()) && hasWrite(a.Scopes) {
		return a, true
	}
	writeError(w, http.StatusForbidden, "missing required scope: items:write")
	return a, false
}

func isLoopbackRequest(r *http.Request) bool {
	local, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	return isLoopbackAddr(r.RemoteAddr) && (local == nil || isLoopbackAddr(local.String()))
}

func isLoopbackAddr(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func writeStorageError(w http.ResponseWriter, err error) {
	log.Printf("hub storage: %v", err)
	writeError(w, http.StatusInternalServerError, "The hub couldn't update its files. Check free space and folder permissions, then try again.")
}

func mapDBError(w http.ResponseWriter, err error) {
	var pathErr *os.PathError
	var linkErr *os.LinkError
	switch {
	case errors.Is(err, storage.ErrFolderUnavailable):
		writeError(w, http.StatusServiceUnavailable, storage.ErrFolderUnavailable.Error())
	case errors.As(err, &pathErr), errors.As(err, &linkErr):
		writeStorageError(w, err)
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, db.ErrForbidden):
		writeError(w, http.StatusForbidden, err.Error())
	case err == db.ErrConflict:
		writeError(w, http.StatusConflict, "already exists")
	case errors.Is(err, db.ErrConflict):
		writeError(w, http.StatusConflict, err.Error())
	case errors.Is(err, db.ErrInvalidInput):
		writeError(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, db.ErrPairingExpired):
		writeError(w, http.StatusGone, "pairing_expired")
	case errors.Is(err, db.ErrCaptureDeleted):
		writeJSON(w, http.StatusGone, map[string]string{
			"code":  "capture_deleted",
			"error": err.Error(),
		})
	case strings.Contains(err.Error(), "FOREIGN KEY constraint failed"):
		writeError(w, http.StatusBadRequest, "referenced resource does not exist")
	default:
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}
