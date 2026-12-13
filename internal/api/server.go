package api

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"path"
	"strings"
	"sync"
	"time"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/plugins"
	"github.com/user1303836/wzyrm/internal/storage"
	"github.com/user1303836/wzyrm/internal/tailscale"
	"github.com/user1303836/wzyrm/internal/themes"
	"github.com/user1303836/wzyrm/internal/tools"
	"github.com/user1303836/wzyrm/internal/unfurl"
	"github.com/user1303836/wzyrm/internal/webui"
	"github.com/user1303836/wzyrm/internal/xdl"
)

const Version = "0.1.0"

type ctxKey string

const authCtxKey ctxKey = "wzyrm_auth"

type AuthInfo struct {
	ActorID string
	Scopes  []string
	IsToken bool
	TokenID string
}

// IdentityResolver optionally resolves Tailscale WhoIs identity (e.g. from tsnet).
type IdentityResolver func(r *http.Request) (actorID string, ok bool)

// TailscaleStatusProbe returns live Tailscale connectivity and Serve status.
type TailscaleStatusProbe func(ctx context.Context) model.TailscaleStatus

type Server struct {
	cfg        *config.Config
	db         *db.DB
	store      *storage.Manager
	bus        *events.Bus
	media      *media.Processor
	unfurl     *unfurl.Worker
	xdl        *xdl.Worker
	plugins    *plugins.Manager
	themes     *themes.Store
	tools      *tools.Manager
	resolver   IdentityResolver
	mux        *http.ServeMux
	startedAt  time.Time
	tsMu       sync.Mutex
	tsProbe    TailscaleStatusProbe
	tsCacheTTL time.Duration
	tsCachedAt time.Time
	tsCached   model.TailscaleStatus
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
		bus:        bus,
		media:      mediaProc,
		unfurl:     unfurlWorker,
		plugins:    pluginMgr,
		themes:     themes.NewStore(cfg.ThemesDir()),
		tools:      tools.NewManager(cfg.DataDir, cfg.Media.YtdlpPath),
		resolver:   resolver,
		mux:        http.NewServeMux(),
		startedAt:  time.Now(),
		tsCacheTTL: 3 * time.Second,
	}
	s.registerRoutes()
	return s
}

// SetTailscaleProbe sets a custom status probe (e.g. from tsnet transport or tests).
func (s *Server) SetTailscaleProbe(fn TailscaleStatusProbe) {
	s.tsMu.Lock()
	defer s.tsMu.Unlock()
	s.tsProbe = fn
	s.tsCachedAt = time.Time{}
}

// SetTailscaleCacheTTL overrides the short Tailscale status probe cache TTL.
func (s *Server) SetTailscaleCacheTTL(ttl time.Duration) {
	s.tsMu.Lock()
	defer s.tsMu.Unlock()
	s.tsCacheTTL = ttl
	s.tsCachedAt = time.Time{}
}

func (s *Server) SetXDownloader(w *xdl.Worker) {
	s.xdl = w
}

func (s *Server) SetToolsManager(m *tools.Manager) {
	if m != nil {
		s.tools = m
	}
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

func (s *Server) probeTailscale(ctx context.Context, refresh bool) model.TailscaleStatus {
	s.tsMu.Lock()
	probe := s.tsProbe
	ttl := s.tsCacheTTL
	if !refresh && ttl > 0 && !s.tsCachedAt.IsZero() && time.Since(s.tsCachedAt) < ttl {
		cached := s.tsCached
		s.tsMu.Unlock()
		return cached
	}
	s.tsMu.Unlock()

	var st model.TailscaleStatus
	if probe != nil {
		st = probe(ctx)
	} else {
		st = tailscale.ProbeCLI(ctx, s.cfg.Tailscale.Mode, s.cfg.Server.Listen)
	}

	s.tsMu.Lock()
	s.tsCached = st
	s.tsCachedAt = time.Now()
	s.tsMu.Unlock()
	return st
}

func (s *Server) Handler() http.Handler {
	return s.corsAndAuth(s.mux)
}

func (s *Server) registerRoutes() {
	// Health, Status, Prefs & Bootstrap
	s.mux.HandleFunc("GET /api/v1/health", s.handleHealth)
	s.mux.HandleFunc("GET /api/v1/status", s.handleStatus)
	s.mux.HandleFunc("GET /api/v1/prefs", s.handleGetPrefs)
	s.mux.HandleFunc("PUT /api/v1/prefs", s.handleUpdatePrefs)
	s.mux.HandleFunc("GET /api/v1/bootstrap", s.handleBootstrap)
	s.mux.HandleFunc("GET /api/v1/sync", s.handleSync)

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
	s.mux.HandleFunc("GET /api/v1/channels/{id}", s.handleGetChannel)
	s.mux.HandleFunc("PATCH /api/v1/channels/{id}", s.handleUpdateChannel)
	s.mux.HandleFunc("DELETE /api/v1/channels/{id}", s.handleDeleteChannel)

	// Threads (standalone + reply threads)
	s.mux.HandleFunc("GET /api/v1/channels/{id}/threads", s.handleListThreads)
	s.mux.HandleFunc("POST /api/v1/channels/{id}/threads", s.handleCreateThread)
	s.mux.HandleFunc("DELETE /api/v1/threads/{id}", s.handleDeleteThread)

	// Items
	s.mux.HandleFunc("GET /api/v1/items", s.handleListGlobalItems)
	s.mux.HandleFunc("GET /api/v1/channels/{id}/items", s.handleListChannelItems)
	s.mux.HandleFunc("POST /api/v1/channels/{id}/items", s.handleCreateItem)
	s.mux.HandleFunc("GET /api/v1/items/{id}", s.handleGetItem)
	s.mux.HandleFunc("PATCH /api/v1/items/{id}", s.handleUpdateItem)
	s.mux.HandleFunc("DELETE /api/v1/items/{id}", s.handleDeleteItem)
	s.mux.HandleFunc("POST /api/v1/items/{id}/tags", s.handleModifyItemTags)
	s.mux.HandleFunc("POST /api/v1/items/{id}/attachments", s.handleAddAttachment)
	s.mux.HandleFunc("POST /api/v1/items/{id}/retry-media", s.handleRetryItemMedia)

	// Managed tools (yt-dlp SHA-256 verified install/update)
	s.mux.HandleFunc("POST /api/v1/tools/ytdlp/install", s.handleInstallYtdlp)

	// Chunked resumable uploads
	s.mux.HandleFunc("POST /api/v1/uploads", s.handleCreateUpload)
	s.mux.HandleFunc("GET /api/v1/uploads/{id}", s.handleGetUpload)
	s.mux.HandleFunc("PATCH /api/v1/uploads/{id}", s.handleUploadChunk)
	s.mux.HandleFunc("POST /api/v1/uploads/{id}/complete", s.handleCompleteUpload)

	// Attachments & Blobs (HTTP Range streaming + derived thumbnails/sprites + audio slice + OCR text)
	s.mux.HandleFunc("GET /api/v1/attachments/{id}/content", s.handleServeAttachmentContent)
	s.mux.HandleFunc("GET /api/v1/attachments/{id}/thumb", s.handleServeAttachmentThumb)
	s.mux.HandleFunc("GET /api/v1/attachments/{id}/sprite", s.handleServeAttachmentSprite)
	s.mux.HandleFunc("GET /api/v1/attachments/{id}/slice", s.handleSliceAudioAttachment)
	s.mux.HandleFunc("PATCH /api/v1/attachments/{id}/text", s.handleUpdateAttachmentText)
	s.mux.HandleFunc("GET /api/v1/blobs/{hash}", s.handleServeBlob)

	// Saved views & auto-routing rules
	s.mux.HandleFunc("GET /api/v1/views", s.handleListViews)
	s.mux.HandleFunc("POST /api/v1/views", s.handleCreateView)
	s.mux.HandleFunc("PATCH /api/v1/views/{id}", s.handleUpdateView)
	s.mux.HandleFunc("DELETE /api/v1/views/{id}", s.handleDeleteView)

	s.mux.HandleFunc("GET /api/v1/rules", s.handleListRules)
	s.mux.HandleFunc("POST /api/v1/rules", s.handleCreateRule)
	s.mux.HandleFunc("PATCH /api/v1/rules/{id}", s.handleUpdateRule)
	s.mux.HandleFunc("DELETE /api/v1/rules/{id}", s.handleDeleteRule)

	// Custom user themes
	s.mux.HandleFunc("GET /api/v1/themes", s.handleListThemes)
	s.mux.HandleFunc("GET /api/v1/themes/{file}", s.handleGetThemeCSS)
	s.mux.HandleFunc("POST /api/v1/themes", s.handleSaveTheme)
	s.mux.HandleFunc("DELETE /api/v1/themes/{id}", s.handleDeleteTheme)

	// Expiring read-only shares (authenticated management + public /s/* read-only routes)
	s.mux.HandleFunc("GET /api/v1/shares", s.handleListShares)
	s.mux.HandleFunc("POST /api/v1/shares", s.handleCreateShare)
	s.mux.HandleFunc("DELETE /api/v1/shares/{id}", s.handleRevokeShare)
	s.mux.HandleFunc("GET /s/{token}", s.handlePublicSharePage)
	s.mux.HandleFunc("GET /s/{token}/a/{attID}", s.handlePublicShareAttachment)

	// Search & Tags
	s.mux.HandleFunc("GET /api/v1/search", s.handleSearch)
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

	// Embedded Web/PWA UI
	s.mux.Handle("/", webui.Handler())
}

func (s *Server) corsAndAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Allow Tauri desktop webview (tauri://localhost / http://tauri.localhost) and local dev servers
		if origin := r.Header.Get("Origin"); origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Set("Access-Control-Allow-Credentials", "true")
			w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, X-Upload-Offset, X-Device-Name")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, PATCH, PUT, DELETE, OPTIONS")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}

		cleanPath := path.Clean(r.URL.Path)
		if !strings.HasPrefix(cleanPath, "/api/") && cleanPath != "/share-target" {
			next.ServeHTTP(w, r)
			return
		}
		if cleanPath == "/api/v1/health" {
			next.ServeHTTP(w, r)
			return
		}

		auth, ok := s.authenticate(r)
		if !ok {
			writeError(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		ctx := context.WithValue(r.Context(), authCtxKey, auth)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func (s *Server) authenticate(r *http.Request) (AuthInfo, bool) {
	// 1. Explicit Bearer token or ?token= (for WS/media tags)
	var rawTok string
	if ah := r.Header.Get("Authorization"); strings.HasPrefix(ah, "Bearer ") {
		rawTok = strings.TrimSpace(strings.TrimPrefix(ah, "Bearer "))
	} else if qtok := r.URL.Query().Get("token"); qtok != "" {
		rawTok = qtok
	}
	if rawTok != "" {
		tok, err := s.db.AuthenticateToken(r.Context(), rawTok)
		if err != nil {
			return AuthInfo{}, false
		}
		return AuthInfo{
			ActorID: tok.ActorID,
			Scopes:  tok.Scopes,
			IsToken: true,
			TokenID: tok.ID,
		}, true
	}

	// 2. Embedded tsnet WhoIs resolver
	if s.resolver != nil {
		if actor, ok := s.resolver(r); ok {
			return AuthInfo{ActorID: actor, Scopes: []string{"*"}}, true
		}
	}

	// 3. Trusted Tailscale Serve headers on loopback
	isLoopback := isLoopbackAddr(r.RemoteAddr)
	if isLoopback && s.cfg.Tailscale.TrustServeHeaders {
		if tsUser := strings.TrimSpace(r.Header.Get("Tailscale-User-Login")); tsUser != "" {
			return AuthInfo{ActorID: tsUser, Scopes: []string{"*"}}, true
		}
	}

	// 4. Loopback or plain-LAN single-user default
	if isLoopback || s.cfg.Tailscale.Mode == "none" {
		return AuthInfo{ActorID: "local-owner", Scopes: []string{"*"}}, true
	}

	// In tailscale serve mode, non-loopback connections without a token are allowed only if
	// user explicitly bound to a tailnet interface; default owner scope if reachable on tailnet.
	if isTailscaleAddr(r.RemoteAddr) {
		return AuthInfo{ActorID: "tailnet-owner", Scopes: []string{"*"}}, true
	}

	return AuthInfo{}, false
}

func authFromCtx(ctx context.Context) AuthInfo {
	if a, ok := ctx.Value(authCtxKey).(AuthInfo); ok {
		return a
	}
	return AuthInfo{ActorID: "local-owner", Scopes: []string{"*"}}
}

func requireScope(w http.ResponseWriter, r *http.Request, scope string) (AuthInfo, bool) {
	a := authFromCtx(r.Context())
	if !db.TokenHasScope(a.Scopes, scope) {
		writeError(w, http.StatusForbidden, "missing required scope: "+scope)
		return a, false
	}
	return a, true
}

func requireAnyScope(w http.ResponseWriter, r *http.Request, scopes ...string) (AuthInfo, bool) {
	a := authFromCtx(r.Context())
	for _, sc := range scopes {
		if db.TokenHasScope(a.Scopes, sc) {
			return a, true
		}
	}
	writeError(w, http.StatusForbidden, "missing required scope: "+strings.Join(scopes, " or "))
	return a, false
}

func isLoopbackAddr(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && ip.IsLoopback()
}

var tsNet = func() *net.IPNet {
	_, n, _ := net.ParseCIDR("100.64.0.0/10")
	return n
}()

func isTailscaleAddr(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	return ip != nil && tsNet != nil && tsNet.Contains(ip)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func mapDBError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, db.ErrNotFound):
		writeError(w, http.StatusNotFound, "not found")
	case errors.Is(err, db.ErrConflict):
		writeError(w, http.StatusConflict, "already exists")
	default:
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}
