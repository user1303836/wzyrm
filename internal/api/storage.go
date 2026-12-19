package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
)

func (s *Server) initMigrator() {
	s.migrator = storage.NewMigrator(s.store, storage.MigratorHooks{
		GetMeta: func(ctx context.Context, key string) (string, bool, error) {
			return s.db.GetMeta(ctx, key)
		},
		SetMeta: func(ctx context.Context, key, val string) error {
			return s.db.SetMeta(ctx, key, val)
		},
		ListBlobs: func(ctx context.Context) ([]storage.BlobEntry, error) {
			return s.listManagedBlobEntries(ctx)
		},
		SaveConfig: func(blobDir, volumeID, volumeLabel string) error {
			s.cfgMu.Lock()
			s.cfg.Storage.BlobDir = blobDir
			s.cfg.Storage.VolumeID = volumeID
			s.cfg.Storage.VolumeLabel = volumeLabel
			err := s.cfg.Save()
			s.cfgMu.Unlock()
			return err
		},
		RebuildViews: func(ctx context.Context) {
			s.rebuildAllViewSymlinks(ctx)
		},
		WriteRecoverySnapshot: func(ctx context.Context, snapshotDir string) error {
			name := fmt.Sprintf("wzyrm-%s.db", time.Now().UTC().Format("20060102-150405"))
			return s.db.VacuumInto(ctx, filepath.Join(snapshotDir, name))
		},
		OnProgress: func(st storage.MigrationState) {
			if s.bus != nil {
				s.bus.Publish(&model.Event{
					Type:      "storage.migration",
					ActorID:   "system:storage",
					Timestamp: time.Now().UTC(),
					Payload:   st,
				})
			}
		},
		OnStorageUpdated: func() {
			if s.bus != nil {
				s.bus.Publish(&model.Event{
					Type:      "storage.updated",
					ActorID:   "system:storage",
					Timestamp: time.Now().UTC(),
					Payload:   s.buildStorageStatus(context.Background(), true),
				})
			}
		},
	})
}

func (s *Server) listManagedBlobEntries(ctx context.Context) ([]storage.BlobEntry, error) {
	contents, err := s.db.BackupContents(ctx)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool, len(contents.Managed)+len(contents.LinkImages))
	out := make([]storage.BlobEntry, 0, len(contents.Managed)+len(contents.LinkImages))
	for _, b := range contents.Managed {
		seen[b.Hash] = true
		out = append(out, storage.BlobEntry{Hash: b.Hash, SizeBytes: b.SizeBytes})
	}
	for _, h := range contents.LinkImages {
		if seen[h] {
			continue
		}
		if sz, err := s.store.StatOriginal(ctx, h); err == nil && sz >= 0 {
			seen[h] = true
			out = append(out, storage.BlobEntry{Hash: h, SizeBytes: sz})
		}
	}
	return out, nil
}

func (s *Server) renameChannelViews(from, to string, files db.ChannelViewFiles) (func() error, error) {
	if !s.store.EnableViewsMirror {
		return nil, nil
	}
	undo, err := s.store.RenameChannelViews(from, to)
	if err != nil || undo != nil {
		return undo, err
	}
	// Restore a missing mirror under the old name so rollback still works.
	atts, err := files()
	if err != nil || len(atts) == 0 {
		return nil, err
	}
	for _, a := range atts {
		if err := s.store.EnsureViewSymlink(from, a.StorageMode, a.BlobHash, a.LinkedPath, a.Filename, a.CreatedAt); err != nil {
			return nil, err
		}
	}
	return s.store.RenameChannelViews(from, to)
}

func (s *Server) reconnectStorage(ctx context.Context) storage.ReconnectResult {
	res := s.store.Reconnect(ctx)
	if !s.store.EnableViewsMirror || len(res.FlushedHashes) == 0 {
		return res
	}
	// The spool files are gone even if the client disconnected during the flush.
	defer s.store.BeginRemoval()()
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	if atts, err := s.db.ListLiveViewsForHashes(ctx, res.FlushedHashes); err == nil {
		s.refreshViewSymlinks(atts)
	}
	return res
}

func (s *Server) rebuildAllViewSymlinks(ctx context.Context) {
	if !s.store.EnableViewsMirror {
		return
	}
	defer s.store.BeginIngest()()
	atts, err := s.db.ListAllAttachmentsForViews(ctx)
	if err != nil {
		return
	}
	s.refreshViewSymlinks(atts)
}

func (s *Server) replaceAllViewSymlinks(ctx context.Context) {
	if !s.store.EnableViewsMirror {
		return
	}
	defer s.store.BeginRemoval()()
	if chs, err := s.db.ListChannels(ctx); err == nil {
		liveSlugs := make([]string, len(chs))
		for i, ch := range chs {
			liveSlugs[i] = ch.Slug
		}
		s.store.PruneOrphanViewDirs(liveSlugs)
	}
	atts, err := s.db.ListAllAttachmentsForViews(ctx)
	if err != nil {
		return
	}
	s.refreshViewSymlinks(atts)
}

func (s *Server) refreshViewSymlinks(atts []db.ViewAttachmentInfo) {
	for _, a := range atts {
		at := a.CreatedAt
		if !a.AttachedAt.Equal(at) {
			// Later additions use the date they were attached, even across a drive move.
			added := s.store.ViewSymlinkPath(a.ChannelSlug, a.BlobHash, a.LinkedPath, a.Filename, a.AttachedAt)
			if _, err := os.Readlink(added); err == nil {
				at = a.AttachedAt
			}
		}
		s.store.EnsureViewSymlink(a.ChannelSlug, a.StorageMode, a.BlobHash, a.LinkedPath, a.Filename, at)
	}
}

func (s *Server) reconcileViews(ctx context.Context, before []db.ViewAttachmentInfo) {
	if !s.store.EnableViewsMirror || len(before) == 0 {
		return
	}
	defer s.store.BeginRemoval()()
	paths := make(map[string]bool)
	changed := make(map[string]bool)
	hashes := make([]string, 0, len(before))
	// Initial attachments and later additions can have different mirror dates.
	path := func(a db.ViewAttachmentInfo, at time.Time) string {
		return s.store.ViewSymlinkPath(a.ChannelSlug, a.BlobHash, a.LinkedPath, a.Filename, at)
	}
	for _, a := range before {
		hashes = append(hashes, a.BlobHash)
		changed[a.ID] = true
		paths[path(a, a.CreatedAt)] = true
		paths[path(a, a.AttachedAt)] = true
	}
	live, err := s.db.ListLiveViewsForHashes(ctx, hashes)
	if err != nil {
		return
	}
	for _, a := range live {
		delete(paths, path(a, a.CreatedAt))
		delete(paths, path(a, a.AttachedAt))
		if changed[a.ID] {
			s.store.EnsureViewSymlink(a.ChannelSlug, a.StorageMode, a.BlobHash, a.LinkedPath, a.Filename, a.CreatedAt)
		}
	}
	for name := range paths {
		if _, err := os.Readlink(name); err == nil {
			_ = os.Remove(name)
		}
	}
}

func (s *Server) publishItemChanges(ctx context.Context, previousSlug string, events ...*model.Event) {
	var ids []string
	for _, ev := range events {
		s.bus.Publish(ev)
		if item, ok := ev.Payload.(*model.Item); ev.Type == "item.deleted" ||
			(ok && item.ChannelSlug != previousSlug && len(item.Attachments) > 0) {
			ids = append(ids, ev.ItemID)
		}
	}
	if !s.store.EnableViewsMirror || len(ids) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 15*time.Second)
	defer cancel()
	views, err := s.db.ListItemViews(ctx, ids)
	if err != nil {
		return
	}
	if previousSlug != "" {
		for i := range views {
			views[i].ChannelSlug = previousSlug
		}
	}
	s.reconcileViews(ctx, views)
}

func (s *Server) SweepExpired(ctx context.Context) error {
	events, err := s.db.SweepExpired(ctx)
	if err != nil {
		return err
	}
	s.publishItemChanges(ctx, "", events...)
	return nil
}

func (s *Server) handleListStorageVolumes(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireOwnerOrAdmin(w, r); !ok {
		return
	}
	vols := storage.DiscoverVolumes(s.cfg.DataDir, s.store.CurrentBlobDir())
	writeJSON(w, http.StatusOK, map[string]any{
		"volumes": vols,
	})
}

func (s *Server) handleInspectStorage(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireOwnerOrAdmin(w, r); !ok {
		return
	}
	var req struct {
		Path string `json:"path"`
		Mode string `json:"mode"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	blobs, err := s.listManagedBlobEntries(r.Context())
	if err != nil {
		mapDBError(w, err)
		return
	}
	res := storage.InspectDestination(s.cfg.DataDir, s.store.CurrentBlobDir(), req.Path, req.Mode, blobs)
	writeJSON(w, http.StatusOK, res)
}

func (s *Server) handleGetStorageMigration(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireOwnerOrAdmin(w, r); !ok {
		return
	}
	writeJSON(w, http.StatusOK, s.migrator.State(r.Context()))
}

func (s *Server) handleStartStorageMigration(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireOwnerOrAdmin(w, r); !ok {
		return
	}
	var req struct {
		TargetPath  string `json:"target_path"`
		VolumeLabel string `json:"volume_label"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	st, err := s.migrator.Start(req.TargetPath, req.VolumeLabel)
	if err != nil {
		if errors.Is(err, storage.ErrMigrationInProgress) {
			writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "state": st})
			return
		}
		writeError(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusAccepted, st)
}

func (s *Server) handleCancelStorageMigration(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireOwnerOrAdmin(w, r); !ok {
		return
	}
	st := s.migrator.Cancel()
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) handleCleanupStorageMigration(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireOwnerOrAdmin(w, r); !ok {
		return
	}
	res, err := s.migrator.Cleanup(r.Context())
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, res)
}

// --- Keep Available Offline Pins ---

func (s *Server) handleListOfflinePins(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "channels:read"); !ok {
		return
	}
	pins, err := s.db.ListOfflinePins(r.Context())
	if err != nil {
		mapDBError(w, err)
		return
	}
	blobs, bytes := s.store.OfflineCacheStats(false)
	writeJSON(w, http.StatusOK, map[string]any{
		"pins":         pins,
		"cached_blobs": blobs,
		"cached_bytes": bytes,
	})
}

func (s *Server) handleCreateOfflinePin(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireAnyScope(w, r, "items:write", "channels:write", "prefs:write")
	if !ok {
		return
	}
	var req struct {
		TargetKind string `json:"target_kind"`
		TargetID   string `json:"target_id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	s.offlinePinMu.Lock()
	defer s.offlinePinMu.Unlock()
	hashes, err := s.db.ListBlobHashesForTarget(r.Context(), req.TargetKind, req.TargetID)
	if err != nil {
		mapDBError(w, err)
		return
	}
	if _, herr := s.store.HydrateOfflineBlobs(r.Context(), hashes); herr != nil {
		if errors.Is(herr, storage.ErrVolumeOffline) {
			writeError(w, http.StatusServiceUnavailable, "storage volume is currently offline; reconnect to download offline copy")
		} else {
			writeError(w, http.StatusInternalServerError, "could not verify the offline copy. Check the original and available space")
		}
		return
	}
	pin, err := s.db.AddOfflinePin(r.Context(), req.TargetKind, req.TargetID)
	if err != nil {
		mapDBError(w, err)
		return
	}
	blobs, bytes := s.store.OfflineCacheStats(true)
	if s.bus != nil {
		s.bus.Publish(&model.Event{
			Type:      "storage.updated",
			ActorID:   auth.ActorID,
			Timestamp: time.Now().UTC(),
			Payload:   s.buildStorageStatus(r.Context(), false),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"pin":          pin,
		"cached_blobs": blobs,
		"cached_bytes": bytes,
	})
}

func (s *Server) handleDeleteOfflinePin(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireAnyScope(w, r, "items:write", "channels:write", "prefs:write")
	if !ok {
		return
	}
	kind := strings.TrimSpace(r.PathValue("kind"))
	id := strings.TrimSpace(r.PathValue("id"))
	s.offlinePinMu.Lock()
	defer s.offlinePinMu.Unlock()
	if err := s.db.RemoveOfflinePin(r.Context(), kind, id); err != nil {
		mapDBError(w, err)
		return
	}
	if keep, err := s.db.ListOfflinePinnedBlobHashes(r.Context()); err == nil {
		s.store.PruneOfflineCache(keep)
	}
	blobs, bytes := s.store.OfflineCacheStats(true)
	if s.bus != nil {
		s.bus.Publish(&model.Event{
			Type:      "storage.updated",
			ActorID:   auth.ActorID,
			Timestamp: time.Now().UTC(),
			Payload:   s.buildStorageStatus(r.Context(), false),
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":           true,
		"cached_blobs": blobs,
		"cached_bytes": bytes,
	})
}
