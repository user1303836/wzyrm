package api

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
	"github.com/user1303836/wzyrm/internal/version"
)

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	libID, _ := s.db.LibraryID(r.Context())
	resp := map[string]any{
		"ok":          true,
		"service":     "wzyrm",
		"version":     version.Normalized(),
		"library_id":  libID,
		"server_role": s.cfg.Server.Role,
		"hub_name":    hubDisplayName(),
	}
	if reloc := s.db.RelocatedTo(r.Context()); reloc != "" {
		resp["relocated_to"] = reloc
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) buildStorageStatus(ctx context.Context, refresh bool) model.StorageStatus {
	backend := s.store.Store.BackendName()
	vol := s.store.VolumeStatus(true)

	var totalBlobs, totalBytes int64
	if s.store.IsExternal() || backend == "s3" {
		totalBlobs, totalBytes, _ = s.db.StorageUsage(ctx)
	} else {
		totalBlobs, totalBytes, _ = s.store.LocalStats(refresh)
	}

	return model.StorageStatus{
		Backend:       backend,
		BlobDir:       s.store.CurrentBlobDir(),
		VolumeID:      vol.VolumeID,
		VolumeLabel:   vol.VolumeLabel,
		Available:     vol.Available,
		OfflineReason: vol.OfflineReason,
		SpooledCount:  vol.SpooledCount,
		SpooledBytes:  vol.SpooledBytes,
		FreeBytes:     vol.FreeBytes,
		TotalBlobs:    totalBlobs,
		TotalBytes:    totalBytes,
		ViewsMirror:   s.store.ViewsEnabled(),
		CoWEnabled:    s.store.EnableCoWClone,
	}
}

func (s *Server) notifyStorageIfSpooled(ctx context.Context, actorID string) {
	if s == nil || s.store == nil || s.bus == nil || !s.store.IsExternal() {
		return
	}
	st := s.buildStorageStatus(ctx, false)
	if !st.Available || st.SpooledCount > 0 {
		s.bus.Publish(&model.Event{
			Type:      "storage.updated",
			ActorID:   actorID,
			Timestamp: time.Now().UTC(),
			Payload:   st,
		})
	}
}

func (s *Server) buildSystemStatus(ctx context.Context, refresh bool) model.SystemStatus {
	ts := s.probeTailscale(ctx, refresh)
	storageStatus := s.buildStorageStatus(ctx, refresh)
	libID, _ := s.db.LibraryID(ctx)

	itemCount, channelCount, pinnedCount, _ := s.db.HubCounts(ctx)
	uptime := int64(time.Since(s.startedAt).Seconds())
	if uptime < 0 {
		uptime = 0
	}
	ms := s.mediaSettings(ctx)
	yt := s.ytdlpStatus(ctx)
	paths, installing := s.ffmpegStatus()
	jsRT, jsInstalling := s.jsRuntimeStatus(ctx)
	mediaBundleInstalling := s.isMediaToolsInstalling()
	at := s.autoTagSettings(ctx)

	return model.SystemStatus{
		Tailscale: ts,
		Storage:   storageStatus,
		Hub: model.HubStatus{
			Version:                 version.Normalized(),
			HostName:                hubDisplayName(),
			LibraryID:               libID,
			HubNetworkStatus:        s.hubNetworkStatus(),
			RelocatedTo:             s.db.RelocatedTo(ctx),
			DataDir:                 s.cfg.DataDir,
			UptimeSec:               uptime,
			FFmpegEnabled:           paths.Available(),
			FFmpegManaged:           paths.Managed,
			FFmpegInstalling:        installing,
			FFmpegPath:              paths.FFmpeg,
			FFprobePath:             paths.FFprobe,
			YtdlpEnabled:            yt.Installed,
			YtdlpManaged:            yt.Managed,
			YtdlpVersion:            yt.Version,
			YtdlpInstalling:         yt.Installing,
			YtdlpPath:               yt.Path,
			JSRuntimeEnabled:        jsRT.Available(),
			JSRuntimeName:           jsRT.Name,
			JSRuntimeManaged:        jsRT.Managed,
			JSRuntimePath:           jsRT.Path,
			MediaToolsReady:         yt.Installed && paths.Available() && jsRT.Available(),
			MediaToolsInstalling:    mediaBundleInstalling || yt.Installing || installing || jsInstalling,
			AutoDownloadMedia:       ms.AutoDownloadMedia,
			AutoDownloadDirectFiles: ms.AutoDownloadDirectFiles,
			AutoDownloadXMedia:      ms.AutoDownloadXMedia,
			MediaPlatforms:          ms.Platforms,
			SupportedPlatforms:      ms.Supported,
			MaxDownloadMB:           ms.MaxDownloadMB,
			AutoTagEnabled:          at.Enabled,
			AutoTagMax:              at.MaxTags,
			AutoTagVocabularyOnly:   at.VocabularyOnly,
			AutoTagProvider:         at.Provider,
			ItemCount:               itemCount,
			ChannelCount:            channelCount,
			PinnedCount:             pinnedCount,
		},
	}
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "channels:read"); !ok {
		return
	}
	refresh := r.URL.Query().Get("refresh") == "1" || r.URL.Query().Get("refresh") == "true"
	if r.URL.Query().Get("view") == "sharing" {
		writeJSON(w, http.StatusOK, map[string]any{"hub": s.hubNetworkStatus(), "tailscale": s.probeTailscale(r.Context(), refresh)})
		return
	}
	writeJSON(w, http.StatusOK, s.buildSystemStatus(r.Context(), refresh))
}

func (s *Server) handleStorageReconnect(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireAnyScope(w, r, "channels:write", "prefs:write", "items:write")
	if !ok {
		return
	}
	res := s.reconnectStorage(r.Context())
	st := s.buildStorageStatus(r.Context(), true)
	if s.bus != nil {
		s.bus.Publish(&model.Event{
			Type:      "storage.updated",
			ActorID:   auth.ActorID,
			Timestamp: time.Now().UTC(),
			Payload:   st,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"available":      res.Available,
		"volume_id":      res.VolumeID,
		"volume_label":   res.VolumeLabel,
		"offline_reason": res.OfflineReason,
		"flushed_count":  res.FlushedCount,
		"flushed_bytes":  res.FlushedBytes,
		"spooled_count":  res.SpooledCount,
		"spooled_bytes":  res.SpooledBytes,
		"storage":        st,
	})
}

// StartStorageMonitor periodically reconciles external storage availability and flushes spooled blobs.
func (s *Server) StartStorageMonitor(ctx context.Context) {
	if s == nil || s.store == nil {
		return
	}
	go func() {
		prev := s.store.VolumeStatus(false)
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				if !s.store.IsExternal() {
					continue
				}
				res := s.reconnectStorage(ctx)
				cur := s.store.VolumeStatus(false)
				if res.FlushedCount > 0 || cur.Available != prev.Available || cur.SpooledCount != prev.SpooledCount || cur.OfflineReason != prev.OfflineReason {
					if s.bus != nil {
						s.bus.Publish(&model.Event{
							Type:      "storage.updated",
							ActorID:   "system:storage",
							Timestamp: time.Now().UTC(),
							Payload:   s.buildStorageStatus(ctx, false),
						})
					}
					prev = cur
				}
			}
		}
	}()
}

func (s *Server) handleGetPrefs(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "channels:read"); !ok {
		return
	}
	prefs, err := s.db.GetUserPrefs(r.Context())
	if err != nil {
		mapDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, prefs)
}

func (s *Server) handleUpdatePrefs(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireAnyScope(w, r, "prefs:write", "themes:write", "channels:write")
	if !ok {
		return
	}
	var updates map[string]any
	if err := json.NewDecoder(r.Body).Decode(&updates); err != nil || updates == nil {
		writeError(w, http.StatusBadRequest, "expected JSON object")
		return
	}
	_, touchesTheme := updates["theme"]
	if touchesTheme {
		if _, ok := requireAnyScope(w, r, "themes:write", "prefs:write"); !ok {
			return
		}
	}
	if !touchesTheme || len(updates) > 1 {
		if _, ok := requireAnyScope(w, r, "prefs:write", "channels:write"); !ok {
			return
		}
	}
	merged, ev, err := s.db.UpdateUserPrefs(r.Context(), updates, auth.ActorID)
	if err != nil {
		mapDBError(w, err)
		return
	}
	s.bus.Publish(ev)
	writeJSON(w, http.StatusOK, merged)
}

func (s *Server) handleBootstrap(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireScope(w, r, "channels:read")
	if !ok {
		return
	}
	ctx := r.Context()
	latestSeq, err := s.db.LatestSeq(ctx)
	if err != nil {
		mapDBError(w, err)
		return
	}
	categories, err := s.db.ListCategories(ctx)
	if err != nil {
		mapDBError(w, err)
		return
	}
	channels, err := s.db.ListChannels(ctx)
	if err != nil {
		mapDBError(w, err)
		return
	}
	redirects, err := s.db.ListChannelRedirects(ctx)
	if err != nil {
		mapDBError(w, err)
		return
	}
	tags, err := s.db.ListTags(ctx)
	if err != nil {
		mapDBError(w, err)
		return
	}
	views, err := s.db.ListSavedViews(ctx)
	if err != nil {
		mapDBError(w, err)
		return
	}
	rules, err := s.db.ListRoutingRules(ctx)
	if err != nil {
		mapDBError(w, err)
		return
	}
	customThemes, themesErr := s.themes.List()
	prefs, err := s.db.GetUserPrefs(ctx)
	if err != nil {
		mapDBError(w, err)
		return
	}
	status := s.buildSystemStatus(ctx, false)

	resp := map[string]any{
		"device_id":         auth.DeviceID,
		"device_name":       auth.DeviceName,
		"latest_seq":        latestSeq,
		"categories":        categories,
		"channels":          channels,
		"channel_redirects": redirects,
		"tags":              tags,
		"views":             views,
		"rules":             rules,
		"prefs":             prefs,
		"status":            status,
		"plugin_actions":    s.plugins.ListActions(),
		"server_info": model.ServerInfo{
			Version:                 version.Normalized(),
			LibraryID:               status.Hub.LibraryID,
			StorageBackend:          s.store.Store.BackendName(),
			TailscaleMode:           s.cfg.Tailscale.Mode,
			FFmpegEnabled:           status.Hub.FFmpegEnabled,
			YtdlpEnabled:            status.Hub.YtdlpEnabled,
			AutoDownloadMedia:       status.Hub.AutoDownloadMedia,
			AutoDownloadDirectFiles: status.Hub.AutoDownloadDirectFiles,
			AutoDownloadXMedia:      status.Hub.AutoDownloadXMedia,
			ActorID:                 auth.ActorID,
		},
	}
	if themesErr != nil {
		resp["custom_themes_error"] = true
	} else {
		if customThemes == nil {
			customThemes = []model.CustomTheme{}
		}
		resp["custom_themes"] = customThemes
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleSync(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "channels:read"); !ok {
		return
	}
	sinceSeq, _ := strconv.ParseInt(r.URL.Query().Get("since_seq"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, deletedIDs, latestSeq, err := s.db.ListItemsSince(r.Context(), sinceSeq, limit)
	if err != nil {
		mapDBError(w, err)
		return
	}
	s.markLinkedStatus(items)
	writeJSON(w, http.StatusOK, map[string]any{
		"items":       items,
		"deleted_ids": deletedIDs,
		"latest_seq":  latestSeq,
	})
}

// --- Categories ---

func (s *Server) handleListCategories(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "channels:read"); !ok {
		return
	}
	cats, err := s.db.ListCategories(r.Context())
	if err != nil {
		mapDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, cats)
}

func (s *Server) publishCategoriesUpdated(ctx context.Context, actorID, clientID string) {
	if s.bus == nil {
		return
	}
	ev := &model.Event{
		Type:      "categories.updated",
		ActorID:   actorID,
		ClientID:  clientID,
		Timestamp: time.Now().UTC(),
	}
	if cats, err := s.db.ListCategories(ctx); err == nil {
		ev.Payload = cats
	}
	s.bus.Publish(ev)
}

func (s *Server) handleCreateCategory(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireScope(w, r, "channels:write")
	if !ok {
		return
	}
	var body struct {
		Name     string  `json:"name"`
		Position int     `json:"position"`
		Icon     *string `json:"icon"`
		Tint     *string `json:"tint"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil || strings.TrimSpace(body.Name) == "" {
		writeError(w, http.StatusBadRequest, "invalid category name")
		return
	}
	var icon, tint string
	if body.Icon != nil {
		icon = *body.Icon
	}
	if body.Tint != nil {
		tint = *body.Tint
	}
	cat, err := s.db.CreateCategoryWithInput(r.Context(), db.CreateCategoryInput{
		Name:     body.Name,
		Icon:     icon,
		Tint:     tint,
		Position: body.Position,
	})
	if err != nil {
		mapDBError(w, err)
		return
	}
	s.publishCategoriesUpdated(r.Context(), auth.ActorID, r.Header.Get("X-Wzyrm-Client"))
	writeJSON(w, http.StatusCreated, cat)
}

func (s *Server) handleUpdateCategory(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireScope(w, r, "channels:write")
	if !ok {
		return
	}
	id := r.PathValue("id")
	var body struct {
		Name      *string `json:"name"`
		Icon      *string `json:"icon"`
		Tint      *string `json:"tint"`
		Position  *int    `json:"position"`
		Collapsed *bool   `json:"collapsed"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if body.Name != nil && strings.TrimSpace(*body.Name) == "" {
		writeError(w, http.StatusBadRequest, "invalid category name")
		return
	}
	cat, changed, err := s.db.UpdateCategory(r.Context(), id, db.UpdateCategoryInput{
		Name:      body.Name,
		Icon:      body.Icon,
		Tint:      body.Tint,
		Position:  body.Position,
		Collapsed: body.Collapsed,
	})
	if err != nil {
		mapDBError(w, err)
		return
	}
	if changed {
		s.publishCategoriesUpdated(r.Context(), auth.ActorID, r.Header.Get("X-Wzyrm-Client"))
	}
	writeJSON(w, http.StatusOK, cat)
}

func (s *Server) handleDeleteCategory(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireScope(w, r, "channels:write")
	if !ok {
		return
	}
	if err := s.db.DeleteCategory(r.Context(), r.PathValue("id")); err != nil {
		mapDBError(w, err)
		return
	}
	s.publishCategoriesUpdated(r.Context(), auth.ActorID, r.Header.Get("X-Wzyrm-Client"))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- Channels ---

func (s *Server) handleListChannels(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "channels:read"); !ok {
		return
	}
	chs, err := s.db.ListChannels(r.Context())
	if err != nil {
		mapDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, chs)
}

func (s *Server) handleGetChannel(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "channels:read"); !ok {
		return
	}
	ch, err := s.db.GetChannel(r.Context(), r.PathValue("id"))
	if err != nil {
		mapDBError(w, err)
		return
	}
	threads, _ := s.db.ListThreads(r.Context(), ch.ID, false)
	ch.Threads = threads
	writeJSON(w, http.StatusOK, ch)
}

func (s *Server) handleCreateChannel(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireScope(w, r, "channels:write")
	if !ok {
		return
	}
	var body struct {
		Name          string  `json:"name"`
		Slug          string  `json:"slug"`
		Icon          *string `json:"icon"`
		Tint          *string `json:"tint"`
		CategoryID    *string `json:"category_id"`
		Kind          string  `json:"kind"`
		DefaultView   string  `json:"default_view"`
		DefaultTTLSec *int64  `json:"default_ttl_sec"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	var icon, tint string
	if body.Icon != nil {
		icon = *body.Icon
	}
	if body.Tint != nil {
		tint = *body.Tint
	}
	ch, ev, err := s.db.CreateChannel(r.Context(), db.CreateChannelInput{
		Name:          body.Name,
		Slug:          body.Slug,
		Icon:          icon,
		Tint:          tint,
		CategoryID:    body.CategoryID,
		Kind:          body.Kind,
		DefaultView:   body.DefaultView,
		DefaultTTLSec: body.DefaultTTLSec,
	}, auth.ActorID)
	if err != nil {
		mapDBError(w, err)
		return
	}
	if ev != nil {
		ev.ClientID = r.Header.Get("X-Wzyrm-Client")
		s.bus.Publish(ev)
	}
	writeJSON(w, http.StatusCreated, ch)
}

func (s *Server) handleReorderChannels(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireScope(w, r, "channels:write")
	if !ok {
		return
	}
	var move db.ChannelMove
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&move) != nil || decoder.Decode(new(any)) != io.EOF {
		writeError(w, http.StatusBadRequest, "invalid channel move")
		return
	}
	ev, err := s.db.ReorderChannels(r.Context(), move, auth.ActorID)
	if err != nil {
		mapDBError(w, err)
		return
	}
	ev.ClientID = r.Header.Get("X-Wzyrm-Client")
	s.bus.Publish(ev)
	writeJSON(w, http.StatusOK, ev)
}

func (s *Server) handleUpdateChannel(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireScope(w, r, "channels:write")
	if !ok {
		return
	}
	var body struct {
		Name          *string `json:"name"`
		Slug          *string `json:"slug"`
		Icon          *string `json:"icon"`
		Tint          *string `json:"tint"`
		CategoryID    *string `json:"category_id"`
		ClearCategory bool    `json:"clear_category"`
		Position      *int    `json:"position"`
		DefaultView   *string `json:"default_view"`
		DefaultTTLSec *int64  `json:"default_ttl_sec"`
		ClearTTL      bool    `json:"clear_ttl"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if s.store.ViewsEnabled() && (body.Name != nil || body.Slug != nil) {
		// Exclude concurrent attachment writes until the directory and SQLite agree.
		defer s.store.BeginRemoval()()
	}
	ch, ev, err := s.db.UpdateChannel(r.Context(), r.PathValue("id"), db.UpdateChannelInput{
		Name:          body.Name,
		Slug:          body.Slug,
		Icon:          body.Icon,
		Tint:          body.Tint,
		CategoryID:    body.CategoryID,
		ClearCategory: body.ClearCategory,
		Position:      body.Position,
		DefaultView:   body.DefaultView,
		DefaultTTLSec: body.DefaultTTLSec,
		ClearTTL:      body.ClearTTL,
		RenameViews:   s.renameChannelViews,
	}, auth.ActorID)
	if errors.Is(err, os.ErrExist) {
		writeError(w, http.StatusConflict, "A folder or file already exists at the new channel location in views.")
		return
	}
	if err != nil {
		mapDBError(w, err)
		return
	}
	if ev != nil {
		ev.ClientID = r.Header.Get("X-Wzyrm-Client")
		s.bus.Publish(ev)
	}
	writeJSON(w, http.StatusOK, ch)
}

func (s *Server) handleDeleteChannel(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireScope(w, r, "channels:write")
	if !ok {
		return
	}
	var views []db.ViewAttachmentInfo
	if s.store.ViewsEnabled() {
		views, _ = s.db.ListChannelViews(r.Context(), r.PathValue("id"))
	}
	ev, err := s.db.DeleteChannel(r.Context(), r.PathValue("id"), auth.ActorID)
	if err != nil {
		mapDBError(w, err)
		return
	}
	s.reconcileViews(r.Context(), views)
	if ev != nil {
		ev.ClientID = r.Header.Get("X-Wzyrm-Client")
		s.bus.Publish(ev)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- Threads ---

func (s *Server) handleListThreads(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "channels:read"); !ok {
		return
	}
	channelID, _, err := s.db.ResolveChannel(r.Context(), r.PathValue("id"))
	if err != nil {
		mapDBError(w, err)
		return
	}
	includeArchived := r.URL.Query().Get("archived") == "true"
	threads, err := s.db.ListThreads(r.Context(), channelID, includeArchived)
	if err != nil {
		mapDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, threads)
}

func (s *Server) handleCreateThread(w http.ResponseWriter, r *http.Request) {
	channelID, slug, err := s.db.ResolveChannel(r.Context(), r.PathValue("id"))
	if err != nil {
		mapDBError(w, err)
		return
	}
	auth, ok := requireScope(w, r, "items:write:"+slug)
	if !ok {
		return
	}
	var body struct {
		Title        string  `json:"title"`
		Icon         string  `json:"icon"`
		ParentItemID *string `json:"parent_item_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	th, ev, err := s.db.CreateThread(r.Context(), channelID, body.ParentItemID, body.Title, body.Icon, auth.ActorID)
	if err != nil {
		mapDBError(w, err)
		return
	}
	s.bus.Publish(ev)
	writeJSON(w, http.StatusCreated, th)
}

func (s *Server) handleDeleteThread(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireScope(w, r, "channels:write")
	if !ok {
		return
	}
	var views []db.ViewAttachmentInfo
	if s.store.ViewsEnabled() {
		views, _ = s.db.ListThreadViews(r.Context(), r.PathValue("id"))
	}
	ev, err := s.db.DeleteThread(r.Context(), r.PathValue("id"), auth.ActorID)
	if err != nil {
		mapDBError(w, err)
		return
	}
	s.reconcileViews(r.Context(), views)
	if ev != nil {
		ev.ClientID = r.Header.Get("X-Wzyrm-Client")
		s.bus.Publish(ev)
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- Items ---

func applyListItemQueryParams(q url.Values, f *db.ListItemsFilter) {
	if tid := q.Get("thread_id"); tid != "" {
		f.ThreadID = &tid
	}
	f.Ext = strings.TrimSpace(q.Get("ext"))
	f.Tag = strings.TrimSpace(q.Get("tag"))
	f.BeforeID = strings.TrimSpace(q.Get("before_id"))
	f.AfterID = strings.TrimSpace(q.Get("after_id"))
	f.AroundID = strings.TrimSpace(q.Get("around"))
	if f.Type == "" {
		f.Type = strings.ToLower(strings.TrimSpace(q.Get("kind")))
	}

	if rawDate := strings.TrimSpace(q.Get("date")); rawDate != "" {
		if start, end, ok := db.ParseDateRange(rawDate); ok {
			f.After = &start
			f.Before = &end
		}
	}
	if rawAfter := strings.TrimSpace(q.Get("after")); rawAfter != "" {
		if t, ok := db.ParseFlexibleDate(rawAfter, false); ok {
			f.After = &t
		} else if f.AfterID == "" {
			f.AfterID = rawAfter
		}
	}
	if rawBefore := strings.TrimSpace(q.Get("before")); rawBefore != "" {
		if t, ok := db.ParseFlexibleDate(rawBefore, true); ok {
			f.Before = &t
		} else if f.BeforeID == "" {
			f.BeforeID = rawBefore
		}
	}
}

func (s *Server) writeItemsPage(w http.ResponseWriter, r *http.Request, filter db.ListItemsFilter) {
	page, err := s.db.ListItemsPage(r.Context(), filter)
	if err != nil {
		mapDBError(w, err)
		return
	}
	s.markLinkedStatus(page.Items)
	q := r.URL.Query()
	if q.Get("include_paths") == "true" {
		for i := range page.Items {
			item := &page.Items[i]
			for j := range item.Attachments {
				file := &item.Attachments[j]
				file.LocalPath, _ = s.attachmentPath(r.Context(), file, item)
			}
		}
	}
	if isCompactQuery(r) {
		compactItems := projectCompactItems(page.Items, "")
		w.Header().Set("X-Total-Count", strconv.Itoa(page.TotalCount))
		w.Header().Set("X-Has-Older", strconv.FormatBool(page.HasOlder))
		w.Header().Set("X-Has-Newer", strconv.FormatBool(page.HasNewer))
		resp := map[string]any{
			"mode":           "live_walk",
			"compact":        true,
			"items":          compactItems,
			"returned_count": len(compactItems),
			"total_count":    page.TotalCount,
			"has_older":      page.HasOlder,
			"has_newer":      page.HasNewer,
			"truncated":      page.HasOlder,
			"overflow":       page.HasOlder,
		}
		if page.HasOlder {
			resp["overflow_reason"] = "result_limit"
			if len(compactItems) > 0 {
				resp["next_before_id"] = compactItems[len(compactItems)-1].ID
			}
		}
		writeJSON(w, http.StatusOK, resp)
		return
	}
	if q.Get("page") == "1" || q.Get("paged") == "true" || q.Has("kind") || filter.AroundID != "" || filter.AfterID != "" {
		writeJSON(w, http.StatusOK, page)
		return
	}
	// Existing CLI and extension clients consume bare arrays.
	w.Header().Set("X-Total-Count", strconv.Itoa(page.TotalCount))
	w.Header().Set("X-Has-Older", strconv.FormatBool(page.HasOlder))
	w.Header().Set("X-Has-Newer", strconv.FormatBool(page.HasNewer))
	writeJSON(w, http.StatusOK, page.Items)
}

func (s *Server) handleListGlobalItems(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireScope(w, r, "channels:read")
	if !ok {
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	name := q.Get("device")
	if name == "" {
		name = r.Header.Get("X-Device-Name")
	}
	filter := db.ListItemsFilter{
		DeviceName: auth.sourceName(name),
		DeviceID:   auth.DeviceID,
		Lens:       strings.ToLower(strings.TrimSpace(q.Get("lens"))),
		Type:       strings.ToLower(strings.TrimSpace(q.Get("type"))),
		Limit:      limit,
	}
	applyListItemQueryParams(q, &filter)
	if channel := q.Get("channel"); channel != "" {
		id, _, err := s.db.ResolveChannel(r.Context(), channel)
		if err != nil {
			mapDBError(w, err)
			return
		}
		filter.ChannelID = id
		filter.TopLevel = filter.ThreadID == nil && q.Get("include_threads") != "true"
	}
	s.writeItemsPage(w, r, filter)
}

func (s *Server) handleListChannelItems(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "channels:read"); !ok {
		return
	}
	channelID, _, err := s.db.ResolveChannel(r.Context(), r.PathValue("id"))
	if err != nil {
		mapDBError(w, err)
		return
	}
	q := r.URL.Query()
	limit, _ := strconv.Atoi(q.Get("limit"))
	lens := strings.ToLower(strings.TrimSpace(q.Get("lens")))
	typeFilter := strings.ToLower(strings.TrimSpace(q.Get("type")))
	topLevel := q.Get("thread_id") == "" && q.Get("include_threads") != "true"
	if lens == "pinned" && q.Get("include_threads") != "false" {
		topLevel = false
	}
	filter := db.ListItemsFilter{
		ChannelID:   channelID,
		ArenaSlug:   q.Get("arena_slug"),
		RepliesOnly: q.Get("replies_only") == "true",
		TopLevel:    topLevel,
		Lens:        lens,
		Type:        typeFilter,
		Limit:       limit,
	}
	applyListItemQueryParams(q, &filter)
	s.writeItemsPage(w, r, filter)
}

func (s *Server) handleGetItem(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "channels:read"); !ok {
		return
	}
	item, err := s.db.GetItem(r.Context(), r.PathValue("id"))
	if err != nil {
		mapDBError(w, err)
		return
	}
	s.markLinkedStatus([]model.Item{*item})
	if isCompactQuery(r) {
		writeJSON(w, http.StatusOK, projectCompactItem(*item, nil))
		return
	}
	writeJSON(w, http.StatusOK, item)
}

func (s *Server) handleListItemsAround(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "channels:read"); !ok {
		return
	}
	q := r.URL.Query()
	windowSec, _ := strconv.ParseInt(q.Get("window_sec"), 10, 64)
	limit, _ := strconv.Atoi(q.Get("limit"))
	page, err := s.db.ListItemsAround(r.Context(), r.PathValue("id"), windowSec, limit)
	if err != nil {
		mapDBError(w, err)
		return
	}
	s.markLinkedStatus(page.Items)
	writeJSON(w, http.StatusOK, page)
}

func (s *Server) handleItemText(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "channels:read"); !ok {
		return
	}
	item, err := s.db.GetItem(r.Context(), r.PathValue("id"))
	if err != nil {
		mapDBError(w, err)
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", fmt.Sprintf(`attachment; filename="note-%s.txt"`, item.ID))
	w.Header().Set("X-Content-Type-Options", "nosniff")
	if item.Body != "" {
		_, _ = io.WriteString(w, item.Body)
		return
	}
	for _, link := range item.Links {
		fmt.Fprintln(w, link.URL)
	}
	if item.Metadata["kind"] == "shelf_collection" {
		entries, _ := item.Metadata["shelf_entries"].([]any)
		for _, entry := range entries {
			target, _ := entry.(map[string]any)
			for _, ref := range item.Refs {
				if ref.Target == nil || ref.Target.ID != target["item_id"] {
					continue
				}
				file, _ := target["attachment_id"].(string)
				if file == "" {
					fmt.Fprintf(w, "#%s %s\n", ref.Target.ChannelSlug, ref.Target.Body)
				}
				for _, att := range ref.Target.Attachments {
					if file == "" || file == att.ID {
						fmt.Fprintln(w, att.Filename)
					}
				}
			}
		}
		return
	}
	for _, ref := range item.Refs {
		if ref.Target == nil || ref.Relation == "derived" {
			continue
		}
		fmt.Fprintf(w, "#%s %s\n", ref.Target.ChannelSlug, ref.Target.Body)
		for _, att := range ref.Target.Attachments {
			fmt.Fprintln(w, att.Filename)
		}
	}
}

func (s *Server) handleCreateItem(w http.ResponseWriter, r *http.Request) {
	var req struct {
		CaptureID    string         `json:"capture_id"`
		ChannelSlug  string         `json:"channel_slug"`
		Body         string         `json:"body"`
		ThreadID     *string        `json:"thread_id"`
		AuthorKind   string         `json:"author_kind"`
		AuthorName   string         `json:"author_name"`
		SourceDevice string         `json:"source_device"`
		Pinned       bool           `json:"pinned"`
		TTLSeconds   *int64         `json:"ttl_seconds"`
		Metadata     map[string]any `json:"metadata"`
		Tags         []string       `json:"tags"`
		UploadIDs    []string       `json:"upload_ids"`
		LocalPaths   []string       `json:"local_paths"`  // ingest local hub files (uses APFS/Linux CoW)
		LinkedPaths  []string       `json:"linked_paths"` // reference huge external/NAS files without copying
		RefItemIDs   []string       `json:"ref_item_ids"`
		RefRelation  string         `json:"ref_relation"`
	}

	channel := r.PathValue("id")
	multipart := channel != "" && strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data")
	if !multipart {
		if _, ok := requireAnyItemWriteScope(w, r); !ok {
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeError(w, http.StatusBadRequest, "invalid JSON: "+err.Error())
			return
		}
		if channel == "" {
			channel = strings.TrimSpace(req.ChannelSlug)
		}
		if channel == "" {
			writeError(w, http.StatusBadRequest, "channel_slug is required")
			return
		}
	}
	channelID, slug, err := s.db.ResolveChannel(r.Context(), channel)
	if err != nil {
		mapDBError(w, err)
		return
	}
	auth, ok := requireScope(w, r, "items:write:"+slug)
	if !ok {
		return
	}

	var in db.CreateItemInput
	in.ChannelID = channelID
	in.TokenID = auth.TokenID
	in.Scopes = auth.Scopes
	in.CaptureID = req.CaptureID
	in.ActorID = auth.ActorID
	in.SourceDevice = r.Header.Get("X-Device-Name")

	if multipart {
		maxMem := s.cfg.Server.MaxDirectUploadMB << 20
		if maxMem > 32<<20 {
			maxMem = 32 << 20
		}
		if err := r.ParseMultipartForm(maxMem); err != nil {
			log.Printf("parse upload: %v", err)
			writeError(w, http.StatusBadRequest, "invalid multipart form")
			return
		}
		in.Body = r.FormValue("body")
		in.CaptureID = r.PostFormValue("capture_id")
		if raw := r.PostFormValue("metadata"); raw != "" {
			if err := json.Unmarshal([]byte(raw), &in.Metadata); err != nil {
				writeError(w, http.StatusBadRequest, "metadata must be a JSON object")
				return
			}
		}
		if tid := strings.TrimSpace(r.FormValue("thread_id")); tid != "" {
			in.ThreadID = &tid
		}
		if dev := strings.TrimSpace(r.FormValue("source_device")); dev != "" {
			in.SourceDevice = dev
		}
		if ak := strings.TrimSpace(r.FormValue("author_kind")); ak != "" {
			in.AuthorKind = ak
		}
		if an := strings.TrimSpace(r.FormValue("author_name")); an != "" {
			in.AuthorName = an
		}
		if rawTags := strings.TrimSpace(r.FormValue("tags")); rawTags != "" {
			for _, t := range strings.Split(rawTags, ",") {
				if tt := strings.TrimSpace(t); tt != "" {
					in.Tags = append(in.Tags, tt)
				}
			}
		}
		if in.CaptureID != "" && len(in.CaptureID) <= 128 {
			if exists, err := s.db.HasCaptureReceipt(r.Context(), in.ActorID, in.CaptureID); err == nil && exists {
				// Avoid writing blobs back to disk for retries of an already-consumed (or purged) capture.
				if r.MultipartForm != nil {
					for _, fhs := range r.MultipartForm.File {
						for _, fh := range fhs {
							f, err := fh.Open()
							if err != nil {
								writeError(w, http.StatusBadRequest, "could not read "+fh.Filename)
								return
							}
							h := sha256.New()
							size, copyErr := io.Copy(h, f)
							f.Close()
							if copyErr != nil {
								writeError(w, http.StatusInternalServerError, "read upload failed: "+copyErr.Error())
								return
							}
							kind, normMime := storage.ClassifyAttachment(fh.Filename, fh.Header.Get("Content-Type"))
							in.Attachments = append(in.Attachments, db.CreateAttachmentInput{
								Kind:           kind,
								StorageMode:    "managed",
								StorageBackend: s.store.Store.BackendName(),
								BlobHash:       hex.EncodeToString(h.Sum(nil)),
								Filename:       fh.Filename,
								MimeType:       normMime,
								SizeBytes:      size,
							})
						}
					}
				}
				if strings.TrimSpace(in.Body) == "" && len(in.Attachments) == 0 {
					writeError(w, http.StatusBadRequest, "item must have body, attachments, or refs")
					return
				}
				previous, err := s.db.PrepareCapture(r.Context(), &in)
				if err != nil {
					mapDBError(w, err)
					return
				}
				if previous != nil {
					writeJSON(w, http.StatusOK, previous)
					return
				}
				in.Attachments = nil
			}
		}
		defer s.store.BeginIngest()()
		if r.MultipartForm != nil {
			for _, fhs := range r.MultipartForm.File {
				for _, fh := range fhs {
					f, err := fh.Open()
					if err != nil {
						writeError(w, http.StatusBadRequest, "could not read "+fh.Filename)
						return
					}
					hash, size, putErr := s.store.Store.Put(r.Context(), f)
					f.Close()
					if putErr != nil {
						writeStorageError(w, putErr)
						return
					}
					kind, normMime := storage.ClassifyAttachment(fh.Filename, fh.Header.Get("Content-Type"))
					in.Attachments = append(in.Attachments, db.CreateAttachmentInput{
						Kind:           kind,
						StorageMode:    "managed",
						StorageBackend: s.store.Store.BackendName(),
						BlobHash:       hash,
						Filename:       fh.Filename,
						MimeType:       normMime,
						SizeBytes:      size,
					})
				}
			}
		}
	} else {
		in.Body = req.Body
		in.ThreadID = req.ThreadID
		in.AuthorKind = req.AuthorKind
		in.AuthorName = req.AuthorName
		if req.SourceDevice != "" {
			in.SourceDevice = req.SourceDevice
		}
		in.Pinned = req.Pinned
		if req.TTLSeconds != nil && *req.TTLSeconds > 0 {
			exp := time.Now().UTC().Add(time.Duration(*req.TTLSeconds) * time.Second)
			in.ExpiresAt = &exp
		}
		in.Metadata = req.Metadata
		in.Tags = req.Tags
		in.RefItemIDs = req.RefItemIDs
		in.RefRelation = req.RefRelation

		if len(req.UploadIDs)+len(req.LocalPaths)+len(req.LinkedPaths) > 0 {
			defer s.store.BeginIngest()()
		}
		uploads, err := s.db.CompletedUploads(r.Context(), req.UploadIDs)
		if err != nil {
			mapDBError(w, err)
			return
		}
		for _, sess := range uploads {
			kind, normMime := storage.ClassifyAttachment(sess.Filename, sess.MimeType)
			in.Attachments = append(in.Attachments, db.CreateAttachmentInput{
				Kind:           kind,
				StorageMode:    "managed",
				StorageBackend: s.store.Store.BackendName(),
				UploadID:       sess.ID,
				BlobHash:       sess.SHA256,
				Filename:       sess.Filename,
				MimeType:       normMime,
				SizeBytes:      sess.ReceivedBytes,
			})
		}

		if len(req.LocalPaths) > 0 || len(req.LinkedPaths) > 0 {
			if _, ok := requireScope(w, r, "storage:local"); !ok {
				return
			}
		}

		// Local hub file ingest (CoW clone when on same volume)
		for _, lp := range req.LocalPaths {
			absPath, err := filepath.Abs(lp)
			if err != nil {
				writeError(w, http.StatusBadRequest, "invalid local_path")
				return
			}
			hash, size, mode, err := s.store.Store.PutFromFile(r.Context(), absPath, s.store.EnableCoWClone)
			if err != nil {
				log.Printf("ingest local file: %v", err)
				writeError(w, http.StatusBadRequest, "The hub couldn't import the file. Check that it is readable and there is enough free space.")
				return
			}
			fn := filepath.Base(absPath)
			kind, normMime := storage.ClassifyAttachment(fn, "")
			in.Attachments = append(in.Attachments, db.CreateAttachmentInput{
				Kind:           kind,
				StorageMode:    mode,
				StorageBackend: s.store.Store.BackendName(),
				BlobHash:       hash,
				Filename:       fn,
				MimeType:       normMime,
				SizeBytes:      size,
			})
		}

		// Linked external/NAS paths (zero-copy reference)
		for _, lp := range req.LinkedPaths {
			absPath, err := filepath.Abs(lp)
			if err != nil {
				writeError(w, http.StatusBadRequest, "invalid linked_path")
				return
			}
			st, err := os.Stat(absPath)
			if err != nil || st.IsDir() {
				if err != nil {
					log.Printf("open linked file: %v", err)
				}
				writeError(w, http.StatusBadRequest, "Choose an existing file the hub can read.")
				return
			}
			fn := filepath.Base(absPath)
			kind, normMime := storage.ClassifyAttachment(fn, "")
			in.Attachments = append(in.Attachments, db.CreateAttachmentInput{
				Kind:           kind,
				StorageMode:    "linked",
				StorageBackend: "local",
				LinkedPath:     absPath,
				Filename:       fn,
				MimeType:       normMime,
				SizeBytes:      st.Size(),
			})
		}
	}

	in.SourceDevice = auth.sourceName(in.SourceDevice)
	if strings.TrimSpace(in.Body) == "" && len(in.Attachments) == 0 && len(in.RefItemIDs) == 0 {
		writeError(w, http.StatusBadRequest, "item must have body, attachments, or refs")
		return
	}

	item, status := s.createItem(w, r, auth, in)
	if item == nil {
		return
	}
	if status == http.StatusCreated {
		for _, att := range item.Attachments {
			s.media.Enqueue(att.ID)
		}
	}
	writeJSON(w, status, item)
}

func (s *Server) createItem(w http.ResponseWriter, r *http.Request, auth AuthInfo, in db.CreateItemInput) (*model.Item, int) {
	item, ev, err := s.db.CreateItem(r.Context(), in)
	if err != nil {
		mapDBError(w, err)
		return nil, 0
	}
	if ev == nil {
		return item, http.StatusOK
	}

	for _, att := range item.Attachments {
		s.store.EnsureViewSymlink(item.ChannelSlug, att.StorageMode, att.BlobHash, att.LinkedPath, att.Filename, item.CreatedAt)
	}
	if len(item.Links) > 0 {
		s.unfurl.Trigger()
	}
	if s.xdl != nil && item.Metadata["derived_kind"] != "article_quote" && len(item.Links) > 0 {
		s.xdl.Enqueue(item.ID)
	}

	ev.ClientID = r.Header.Get("X-Wzyrm-Client")
	s.bus.Publish(ev)
	if item.Metadata["send_to_clipboard"] == true {
		s.publishClipboard(r, auth, item, item.SourceDevice, nil)
	}
	if len(item.Attachments) > 0 {
		s.notifyStorageIfSpooled(r.Context(), auth.ActorID)
	}
	return item, http.StatusCreated
}

func (s *Server) handleUpdateItem(w http.ResponseWriter, r *http.Request) {
	itemID := r.PathValue("id")
	existing, err := s.db.GetItem(r.Context(), itemID)
	if err != nil {
		mapDBError(w, err)
		return
	}
	auth, ok := requireScope(w, r, "items:write:"+existing.ChannelSlug)
	if !ok {
		return
	}

	var req struct {
		Body           *string        `json:"body"`
		ExpectedBody   *string        `json:"expected_body"`
		Pinned         *bool          `json:"pinned"`
		ChannelID      *string        `json:"channel_id"`
		ChannelSlug    *string        `json:"channel_slug"`
		ThreadID       *string        `json:"thread_id"`
		ClearThread    bool           `json:"clear_thread"`
		ClearExpiry    bool           `json:"clear_expiry"`
		ExpiresAt      *time.Time     `json:"expires_at"`
		RemoveRuleTags []string       `json:"remove_rule_tags"`
		Metadata       map[string]any `json:"metadata"`
		MetadataPatch  map[string]any `json:"metadata_patch"`
		AddRefIDs      []string       `json:"add_ref_ids"`
		RefRelation    string         `json:"ref_relation"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	if req.Metadata != nil && req.MetadataPatch != nil {
		writeError(w, http.StatusBadRequest, "provide metadata or metadata_patch, not both")
		return
	}
	targetChannelID := req.ChannelID
	if targetChannelID == nil && req.ChannelSlug != nil && strings.TrimSpace(*req.ChannelSlug) != "" {
		ch, err := s.db.GetChannel(r.Context(), *req.ChannelSlug)
		if err != nil {
			mapDBError(w, err)
			return
		}
		targetChannelID = &ch.ID
	}
	if targetChannelID != nil && *targetChannelID != existing.ChannelID {
		targetCh, err := s.db.GetChannel(r.Context(), *targetChannelID)
		if err != nil {
			mapDBError(w, err)
			return
		}
		if _, ok := requireScope(w, r, "items:write:"+targetCh.Slug); !ok {
			return
		}
		targetChannelID = &targetCh.ID
	}

	var expectedSeq int64
	if raw := r.PathValue("seq"); raw != "" {
		expectedSeq, err = strconv.ParseInt(raw, 10, 64)
		if err != nil || expectedSeq <= 0 {
			writeError(w, http.StatusBadRequest, "invalid item revision")
			return
		}
	}
	updated, events, err := s.db.UpdateItem(r.Context(), itemID, db.UpdateItemInput{
		ExpectedSeq:    expectedSeq,
		Body:           req.Body,
		ExpectedBody:   req.ExpectedBody,
		Pinned:         req.Pinned,
		ChannelID:      targetChannelID,
		ThreadID:       req.ThreadID,
		ClearThread:    req.ClearThread,
		TokenID:        auth.TokenID,
		Scopes:         auth.Scopes,
		ClearExpiry:    req.ClearExpiry,
		ExpiresAt:      req.ExpiresAt,
		RemoveRuleTags: req.RemoveRuleTags,
		Metadata:       req.Metadata,
		MetadataPatch:  req.MetadataPatch,
		AddRefIDs:      req.AddRefIDs,
		RefRelation:    req.RefRelation,
	}, auth.ActorID)
	if err != nil {
		mapDBError(w, err)
		return
	}
	s.publishItemChanges(r.Context(), existing.ChannelSlug, events...)
	if req.Body != nil && len(updated.Links) > 0 {
		s.unfurl.Trigger()
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleDeleteItem(w http.ResponseWriter, r *http.Request) {
	itemID := r.PathValue("id")
	existing, err := s.db.GetItem(r.Context(), itemID)
	if err != nil {
		mapDBError(w, err)
		return
	}
	auth, ok := requireScope(w, r, "items:write:"+existing.ChannelSlug)
	if !ok {
		return
	}
	ev, err := s.db.SoftDeleteItem(r.Context(), itemID, auth.ActorID, auth.Scopes...)
	if err != nil {
		mapDBError(w, err)
		return
	}
	s.publishItemChanges(r.Context(), "", ev)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "deleted_at": ev.Timestamp})
}

type modifyTagsRequest struct {
	Add    []string `json:"add"`
	Remove []string `json:"remove"`
	Source string   `json:"source"`
}

func (s *Server) handleModifyAttachmentTags(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireAnyItemWriteScope(w, r)
	if !ok {
		return
	}
	var req modifyTagsRequest
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	updated, events, err := s.db.ModifyAttachmentTags(r.Context(), r.PathValue("id"), req.Add, req.Remove, req.Source, auth.ActorID, auth.Scopes...)
	if err != nil {
		mapDBError(w, err)
		return
	}
	for i := range events {
		s.bus.Publish(&events[i])
	}
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleModifyItemTags(w http.ResponseWriter, r *http.Request) {
	itemID := r.PathValue("id")
	existing, err := s.db.GetItem(r.Context(), itemID)
	if err != nil {
		mapDBError(w, err)
		return
	}
	auth, ok := requireScope(w, r, "items:write:"+existing.ChannelSlug)
	if !ok {
		return
	}
	var req modifyTagsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	updated, ev, err := s.db.ModifyItemTags(r.Context(), itemID, req.Add, req.Remove, req.Source, auth.ActorID, auth.Scopes...)
	if err != nil {
		mapDBError(w, err)
		return
	}
	s.bus.Publish(ev)
	writeJSON(w, http.StatusOK, updated)
}

func (s *Server) handleAddAttachment(w http.ResponseWriter, r *http.Request) {
	itemID := r.PathValue("id")
	existing, err := s.db.GetItem(r.Context(), itemID)
	if err != nil {
		mapDBError(w, err)
		return
	}
	auth, ok := requireScope(w, r, "items:write:"+existing.ChannelSlug)
	if !ok {
		return
	}

	var attIn db.CreateAttachmentInput
	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "multipart/form-data") {
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			writeError(w, http.StatusBadRequest, "invalid multipart form")
			return
		}
		f, fh, err := r.FormFile("file")
		if err != nil {
			writeError(w, http.StatusBadRequest, "missing file field")
			return
		}
		defer f.Close()
		defer s.store.BeginIngest()()
		hash, size, err := s.store.Store.Put(r.Context(), f)
		if err != nil {
			writeStorageError(w, err)
			return
		}
		kind, normMime := storage.ClassifyAttachment(fh.Filename, fh.Header.Get("Content-Type"))
		attIn = db.CreateAttachmentInput{
			Kind:           kind,
			StorageMode:    "managed",
			StorageBackend: s.store.Store.BackendName(),
			BlobHash:       hash,
			Filename:       fh.Filename,
			MimeType:       normMime,
			SizeBytes:      size,
		}
	} else {
		var req struct {
			UploadID string `json:"upload_id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.UploadID == "" {
			writeError(w, http.StatusBadRequest, "upload_id or multipart file required")
			return
		}
		defer s.store.BeginIngest()()
		sess, err := s.db.GetUploadSession(r.Context(), req.UploadID)
		if err != nil || sess.Status != "complete" {
			writeError(w, http.StatusBadRequest, "upload session not found or incomplete")
			return
		}
		kind, normMime := storage.ClassifyAttachment(sess.Filename, sess.MimeType)
		attIn = db.CreateAttachmentInput{
			Kind:           kind,
			StorageMode:    "managed",
			StorageBackend: s.store.Store.BackendName(),
			UploadID:       sess.ID,
			BlobHash:       sess.SHA256,
			Filename:       sess.Filename,
			MimeType:       normMime,
			SizeBytes:      sess.ReceivedBytes,
		}
	}

	att, ev, err := s.db.AddAttachmentToItem(r.Context(), itemID, attIn, auth.ActorID, auth.Scopes...)
	if err != nil {
		mapDBError(w, err)
		return
	}
	// The channel may have been renamed while the upload was in progress.
	if _, slug, err := s.db.ResolveChannel(r.Context(), ev.ChannelID); err == nil {
		s.store.EnsureViewSymlink(slug, att.StorageMode, att.BlobHash, att.LinkedPath, att.Filename, att.CreatedAt)
	}
	s.media.Enqueue(att.ID)
	s.bus.Publish(ev)
	writeJSON(w, http.StatusCreated, att)
}

// --- Search & Tags ---

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "search:read"); !ok {
		return
	}
	q := r.URL.Query()
	raw := q.Get("q")
	sq := db.ParseSearchQuery(raw)
	if sq.Usage != nil {
		channels, ok := usageChannels(w, r)
		if !ok {
			return
		}
		sq.Usage.ReadChannels = channels
	}
	sq.NewestFirst = q.Get("sort") == "newest"
	sq.OldestFirst = q.Get("sort") == "oldest"
	if l, err := strconv.Atoi(q.Get("limit")); err == nil && l > 0 {
		sq.Limit = l
	}
	if o, err := strconv.Atoi(q.Get("offset")); err == nil && o >= 0 {
		sq.Offset = o
	}
	if id := r.PathValue("id"); id != "" {
		att, err := s.db.GetAttachment(r.Context(), id)
		if err != nil {
			mapDBError(w, err)
			return
		}
		if att.Kind != "image" {
			writeError(w, http.StatusBadRequest, "Choose an image to find similar files.")
			return
		}
		sig := s.media.ImageSignature(r.Context(), att)
		if sig.DHash == "" && sig.BlobHash == "" {
			writeError(w, http.StatusUnprocessableEntity, "This image is unavailable.")
			return
		}
		sq.SimilarTo, sq.ExcludeAttachmentID = &sig, id
	} else if r.Method == http.MethodPost {
		sq.SimilarTo = s.uploadSignature(w, r)
		if sq.SimilarTo == nil {
			return
		}
	}
	indexing := false
	if sq.SimilarTo != nil || sq.Color != "" || sq.Orientation != "" || sq.Screenshot {
		indexing = s.media.BackfillVisuals(r.Context())
	}
	items, total, err := s.db.SearchPage(r.Context(), sq)
	if err != nil {
		mapDBError(w, err)
		return
	}
	s.markLinkedStatus(items)
	more := sq.Offset < total-len(items)
	if isCompactQuery(r) {
		compactItems := projectCompactItems(items, sq.Text)
		mode := "ranked_top_k"
		if sq.NewestFirst || sq.OldestFirst || sq.Text == "" {
			mode = "live_walk"
		}
		response := map[string]any{
			"query":          raw,
			"compact":        true,
			"mode":           mode,
			"results":        compactItems,
			"returned_count": len(compactItems),
			"total_count":    total,
			"has_older":      more,
			"has_more":       more,
			"has_newer":      sq.Offset > 0,
			"truncated":      more,
			"overflow":       more,
		}
		if more {
			response["overflow_reason"] = "result_limit"
		}
		if r.Method == http.MethodPost {
			response["signature"] = sq.SimilarTo
		}
		if indexing {
			response["indexing"] = true
		}
		writeJSON(w, http.StatusOK, response)
		return
	}
	response := map[string]any{
		"query": raw, "results": items, "total_count": total,
		"has_older": more, "has_more": more, "has_newer": sq.Offset > 0,
	}
	if r.Method == http.MethodPost {
		response["signature"] = sq.SimilarTo
	}
	if indexing {
		response["indexing"] = true
	}
	writeJSON(w, http.StatusOK, response)
}

func (s *Server) uploadSignature(w http.ResponseWriter, r *http.Request) *model.ImageSignature {
	ct := r.Header.Get("Content-Type")
	if strings.HasPrefix(ct, "application/json") {
		// Refining a dropped image search doesn't require uploading the file again.
		var sig model.ImageSignature
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&sig); err == nil &&
			(len(sig.DHash) == 16 || sig.DHash == "") && len(sig.BlobHash) == 64 && len(sig.Colors) <= 5 {
			if _, err := hex.DecodeString(sig.DHash + sig.BlobHash); err == nil {
				return &sig
			}
		}
		writeError(w, http.StatusBadRequest, "Invalid image signature.")
		return nil
	}
	const maxUpload = 32 << 20
	r.Body = http.MaxBytesReader(w, r.Body, maxUpload+(1<<20))
	var source io.Reader = r.Body
	if strings.HasPrefix(ct, "multipart/form-data") {
		reader, err := r.MultipartReader()
		if err != nil {
			writeError(w, http.StatusBadRequest, "Invalid image upload.")
			return nil
		}
		for {
			part, err := reader.NextPart()
			if err != nil {
				writeError(w, http.StatusBadRequest, "Choose an image to search.")
				return nil
			}
			if part.FileName() != "" || part.FormName() == "image" || strings.HasPrefix(part.Header.Get("Content-Type"), "image/") {
				source = part
				break
			}
		}
	}
	f, err := os.CreateTemp(s.store.TempDir, "search-image-*")
	if err != nil {
		writeError(w, http.StatusInternalServerError, "Could not prepare image search.")
		return nil
	}
	defer os.Remove(f.Name())
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(io.MultiWriter(f, h), io.LimitReader(source, maxUpload+1))
	if n > maxUpload {
		writeError(w, http.StatusRequestEntityTooLarge, "Choose an image up to 32 MB.")
		return nil
	}
	if err != nil {
		writeError(w, http.StatusBadRequest, "Could not read this image.")
		return nil
	}
	hash := hex.EncodeToString(h.Sum(nil))
	stored, err := s.db.StoredImageSignature(r.Context(), hash)
	if err != nil {
		mapDBError(w, err)
		return nil
	}
	if stored != nil && stored.DHash != "" {
		return stored
	}
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		writeError(w, http.StatusInternalServerError, "Could not read this image.")
		return nil
	}
	select {
	case s.visualDecode <- struct{}{}:
		defer func() { <-s.visualDecode }()
	case <-r.Context().Done():
		return nil
	}
	sig, err := media.DecodeSignature(f)
	if err != nil {
		if stored != nil {
			return stored
		}
		writeError(w, http.StatusUnprocessableEntity, "Choose a PNG, JPEG, GIF or WebP image up to 40 megapixels.")
		return nil
	}
	sig.BlobHash = hash
	return &sig
}

func (s *Server) handleListTags(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "channels:read"); !ok {
		return
	}
	tags, err := s.db.ListTags(r.Context())
	if err != nil {
		mapDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, tags)
}

// --- Tokens ---

func (s *Server) handleListTokens(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "tokens:admin"); !ok {
		return
	}
	toks, err := s.db.ListAPITokens(r.Context())
	if err != nil {
		mapDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toks)
}

func (s *Server) handleCreateToken(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "tokens:admin"); !ok {
		return
	}
	var req struct {
		Name    string   `json:"name"`
		Scopes  []string `json:"scopes"`
		ActorID string   `json:"actor_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || strings.TrimSpace(req.Name) == "" {
		writeError(w, http.StatusBadRequest, "token name required")
		return
	}
	raw, tok, err := s.db.CreateAPIToken(r.Context(), req.Name, req.Scopes, req.ActorID)
	if err != nil {
		mapDBError(w, err)
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"token": raw,
		"meta":  tok,
	})
}

func (s *Server) handleRevokeToken(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "tokens:admin"); !ok {
		return
	}
	if err := s.db.RevokeAPIToken(r.Context(), r.PathValue("id")); err != nil {
		mapDBError(w, err)
		return
	}
	s.revokeEventStreams("", r.PathValue("id"))
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// --- Plugins ---

func (s *Server) handleListPluginActions(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "channels:read"); !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.plugins.ListActions())
}

func (s *Server) handleInvokePluginAction(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireScope(w, r, "plugins:invoke")
	if !ok {
		return
	}
	var payload map[string]any
	if r.Body != nil {
		b, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
		if len(b) > 0 {
			_ = json.Unmarshal(b, &payload)
		}
	}
	if payload == nil {
		payload = map[string]any{}
	}
	payload["actor_id"] = auth.ActorID
	out, err := s.plugins.InvokeAction(r.Context(), r.PathValue("plugin"), r.PathValue("action"), payload)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": err.Error(), "output": out})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "output": out})
}

// --- Android PWA Web Share Target ---

func (s *Server) handleShareTarget(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeError(w, http.StatusBadRequest, "invalid share payload")
		return
	}

	var channelID, slug string
	var err error
	if target := strings.TrimSpace(r.FormValue("channel")); target != "" {
		channelID, slug, err = s.db.ResolveChannel(r.Context(), target)
	} else {
		channelID, slug, err = s.db.ResolveDefaultChannel(r.Context())
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusConflict, "Choose a channel or create a permanent channel before sharing.")
			return
		}
	}
	if err != nil {
		mapDBError(w, err)
		return
	}

	auth, ok := requireScope(w, r, "items:write:"+slug)
	if !ok {
		return
	}

	var parts []string
	if title := strings.TrimSpace(r.FormValue("title")); title != "" {
		parts = append(parts, title)
	}
	if text := strings.TrimSpace(r.FormValue("text")); text != "" {
		parts = append(parts, text)
	}
	if u := strings.TrimSpace(r.FormValue("url")); u != "" {
		if !strings.Contains(strings.Join(parts, " "), u) {
			parts = append(parts, u)
		}
	}

	in := db.CreateItemInput{
		ChannelID:    channelID,
		ActorID:      auth.ActorID,
		TokenID:      auth.TokenID,
		Scopes:       auth.Scopes,
		SourceDevice: auth.sourceName("mobile-share"),
		Body:         strings.Join(parts, "\n"),
	}

	if r.MultipartForm != nil {
		defer s.store.BeginIngest()()
		for _, fhs := range r.MultipartForm.File {
			for _, fh := range fhs {
				f, err := fh.Open()
				if err != nil {
					writeError(w, http.StatusBadRequest, "could not read "+fh.Filename)
					return
				}
				hash, size, putErr := s.store.Store.Put(r.Context(), f)
				f.Close()
				if putErr != nil {
					writeError(w, http.StatusInternalServerError, "could not save "+fh.Filename)
					return
				}
				kind, normMime := storage.ClassifyAttachment(fh.Filename, fh.Header.Get("Content-Type"))
				in.Attachments = append(in.Attachments, db.CreateAttachmentInput{
					Kind:           kind,
					StorageMode:    "managed",
					StorageBackend: s.store.Store.BackendName(),
					BlobHash:       hash,
					Filename:       fh.Filename,
					MimeType:       normMime,
					SizeBytes:      size,
				})
			}
		}
	}

	if strings.TrimSpace(in.Body) == "" && len(in.Attachments) == 0 {
		writeError(w, http.StatusBadRequest, "nothing to share")
		return
	}
	item, ev, err := s.db.CreateItem(r.Context(), in)
	if err != nil {
		mapDBError(w, err)
		return
	}
	for _, att := range item.Attachments {
		s.store.EnsureViewSymlink(item.ChannelSlug, att.StorageMode, att.BlobHash, att.LinkedPath, att.Filename, item.CreatedAt)
		s.media.Enqueue(att.ID)
	}
	if len(item.Links) > 0 {
		s.unfurl.Trigger()
	}
	if s.xdl != nil && len(item.Links) > 0 {
		s.xdl.Enqueue(item.ID)
	}
	s.bus.Publish(ev)
	http.Redirect(w, r, "/#channel/"+item.ChannelSlug, http.StatusSeeOther)
}

func (s *Server) markLinkedStatus(items []model.Item) {
	for i := range items {
		for j := range items[i].Attachments {
			if items[i].Attachments[j].StorageMode == "linked" {
				items[i].Attachments[j].SourceOffline = !s.store.CheckLinkedOnline(items[i].Attachments[j].LinkedPath)
			}
		}
	}
}
