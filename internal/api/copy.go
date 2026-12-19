package api

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/media"
)

func (s *Server) handleCopyItems(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "channels:read"); !ok {
		return
	}
	if _, ok := requireScope(w, r, "attachments:read"); !ok {
		return
	}
	channelID, slug, err := s.db.ResolveChannel(r.Context(), r.PathValue("id"))
	if err != nil {
		mapDBError(w, err)
		return
	}
	auth, ok := requireScope(w, r, "items:write:"+slug)
	if !ok {
		return
	}
	var request struct {
		ThreadID *string        `json:"thread_id"`
		Entries  []db.CopyEntry `json:"entries"`
	}
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		writeError(w, http.StatusBadRequest, "invalid copy request")
		return
	}
	defer s.store.BeginIngest()()
	// Trash purges derivatives by attachment ID. Give each copy its own
	// directory entry, so purging either post leaves the other preview intact.
	var linked []string
	linkPreview := func(path, oldID, newID string) string {
		if path == "" {
			return ""
		}
		suffixes := append([]string{".jpg", media.SpriteFilenameSuffix}, media.LegacySpriteFilenameSuffixes...)
		for _, suffix := range suffixes {
			if path != filepath.Join(s.store.DerivedDir, oldID+suffix) {
				continue
			}
			dest := filepath.Join(s.store.DerivedDir, newID+suffix)
			if os.Link(path, dest) == nil {
				linked = append(linked, dest)
				return dest
			}
		}
		return ""
	}
	items, events, err := s.db.CopyItems(r.Context(), db.CopyItemsInput{
		ChannelID: channelID, ThreadID: request.ThreadID, Entries: request.Entries, ActorID: auth.ActorID,
		SourceDevice: auth.sourceName(r.Header.Get("X-Device-Name")), TokenID: auth.TokenID, Scopes: auth.Scopes, LinkPreview: linkPreview,
	})
	if err != nil {
		for _, path := range linked {
			_ = os.Remove(path)
		}
		mapDBError(w, err)
		return
	}
	s.markLinkedStatus(items)
	for i, item := range items {
		events[i].ClientID = r.Header.Get("X-Wzyrm-Client")
		s.bus.Publish(&events[i])
		for _, a := range item.Attachments {
			s.store.EnsureViewSymlink(item.ChannelSlug, a.StorageMode, a.BlobHash, a.LinkedPath, a.Filename, item.CreatedAt)
			if (a.Kind == "image" && a.ThumbPath == "") || (a.Kind == "video" && (a.SpritePath == "" || a.ThumbPath == "")) || (a.Kind == "audio" && len(a.Waveform) == 0) {
				s.media.Enqueue(a.ID)
			}
		}
		for _, link := range item.Links {
			if link.Status == "pending" {
				s.unfurl.Trigger()
				break
			}
		}
	}
	writeJSON(w, http.StatusCreated, items)
}
