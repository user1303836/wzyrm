package api

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/media"
)

func (s *Server) handleListTrash(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "channels:read"); !ok {
		return
	}
	auth, ok := requireAnyItemWriteScope(w, r)
	if !ok {
		return
	}
	countOnly := r.URL.Query().Get("count_only") == "true"
	entries, total, err := s.db.ListTrash(r.Context(), auth.Scopes, countOnly)
	if err != nil {
		mapDBError(w, err)
		return
	}
	data := map[string]any{"items": entries, "total_count": total}
	if !countOnly {
		data["version"] = db.TrashVersion(entries)
	}
	writeJSON(w, http.StatusOK, data)
}

func (s *Server) handleRestore(kind string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		auth, ok := requireAnyItemWriteScope(w, r)
		if !ok {
			return
		}
		query := r.URL.Query()
		if query.Has("version") && query.Get("version") == "" {
			writeError(w, http.StatusBadRequest, "Missing Trash version")
			return
		}
		item, ev, err := s.db.RestoreVersion(r.Context(), kind, r.PathValue("id"), auth.ActorID, query.Get("version"), auth.Scopes...)
		if err != nil {
			mapDBError(w, err)
			return
		}
		ev.ClientID = r.Header.Get("X-Wzyrm-Client")
		ev.Restored = true
		s.publishItemChanges(r.Context(), "", ev)
		for _, att := range item.Attachments {
			if (kind == "item" || att.ID == r.PathValue("id")) && att.ThumbPath == "" && s.media != nil {
				s.media.Enqueue(att.ID)
			}
		}
		writeJSON(w, http.StatusOK, item)
	}
}

func (s *Server) handlePurgeTrash(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireAnyItemWriteScope(w, r)
	if !ok {
		return
	}
	kind := r.PathValue("kind")
	if r.Method == http.MethodDelete && kind != "item" && kind != "attachment" {
		writeError(w, http.StatusBadRequest, "expected item or attachment")
		return
	}
	query := r.URL.Query()
	if query.Has("version") && query.Get("version") == "" {
		writeError(w, http.StatusBadRequest, "Missing Trash version")
		return
	}
	defer s.store.BeginRemoval()()
	result, err := s.db.PurgeTrashVersion(r.Context(), kind, r.PathValue("id"), query.Get("version"), auth.Scopes...)
	if err != nil {
		mapDBError(w, err)
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 30*time.Second)
	defer cancel()
	pending := false
	for _, id := range result.AttachmentIDs {
		if filepath.Base(id) != id {
			continue
		}
		suffixes := append([]string{".jpg", media.SpriteFilenameSuffix}, media.LegacySpriteFilenameSuffixes...)
		for _, suffix := range suffixes {
			if err := os.Remove(filepath.Join(s.store.DerivedDir, id+suffix)); err != nil && !os.IsNotExist(err) {
				pending = true
			}
		}
	}
	for _, hash := range result.Orphans {
		if s.media != nil && s.media.RemoveDisplayPreview(hash) != nil {
			pending = true
		}
		if err := s.store.Store.Delete(ctx, hash); err != nil && !os.IsNotExist(err) {
			pending = true
		}
	}
	if result.Count > 0 {
		if ev, err := s.db.AppendEvent(ctx, "trash.updated", auth.ActorID, nil); err == nil {
			s.bus.Publish(ev)
		}
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "purged": result.Count, "cleanup_pending": pending})
}
