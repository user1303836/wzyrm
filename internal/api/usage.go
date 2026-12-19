package api

import (
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

// Explicit item grants narrow history even when channels:read is present for bootstrap.
func usageChannels(w http.ResponseWriter, r *http.Request) ([]string, bool) {
	a := authFromCtx(r.Context())
	if a.IsToken {
		a.reloadTokenScopes(r.Context())
	}
	scopes := a.Scopes
	if db.TokenHasScope(scopes, "items:read:*") {
		return nil, true
	}
	var channels []string
	for _, scope := range scopes {
		if slug, ok := strings.CutPrefix(scope, "items:read:"); ok && slug != "" {
			channels = append(channels, slug)
		}
	}
	if len(channels) != 0 || db.TokenHasScope(scopes, "channels:read") {
		return channels, true
	}
	writeError(w, http.StatusForbidden, "Reading usage requires channel read access.")
	return nil, false
}

func (s *Server) handleRecordUsage(w http.ResponseWriter, r *http.Request) {
	channels, ok := usageChannels(w, r)
	if !ok {
		return
	}
	var req struct {
		ItemID    string `json:"item_id"`
		LibraryID string `json:"library_id"`
		model.AssetUsage
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "Invalid usage event.")
		return
	}
	if req.LibraryID != "" {
		if id, _ := s.db.LibraryID(r.Context()); id != req.LibraryID {
			writeError(w, http.StatusConflict, "Different library.")
			return
		}
	}
	req.SourceDevice = authFromCtx(r.Context()).sourceName(req.SourceDevice)
	if err := s.db.RecordUsage(r.Context(), req.ItemID, req.AssetUsage, channels...); err != nil {
		mapDBError(w, err)
		return
	}
	// Each window reloads through its own read grants. Keep asset details off the event stream.
	s.bus.Publish(&model.Event{Type: "usage.updated", Timestamp: time.Now().UTC()})
	writeJSON(w, http.StatusCreated, map[string]bool{"ok": true})
}

func (s *Server) handleListUsage(w http.ResponseWriter, r *http.Request) {
	channels, ok := usageChannels(w, r)
	if !ok {
		return
	}
	params := r.URL.Query()
	q := db.ParseSearchQuery(params.Get("q"))
	if q.Usage == nil {
		q.Usage = &model.UsageFilter{}
	}
	q.Usage.ReadChannels = channels
	q.Limit = 50
	if raw := params.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			writeError(w, http.StatusBadRequest, "Invalid result limit.")
			return
		}
		q.Limit = min(n, db.UsageLimit)
	}
	if action := params.Get("action"); action != "" {
		if !db.ValidUsageAction(action) {
			writeError(w, http.StatusBadRequest, "Invalid usage action.")
			return
		}
		q.Usage.Action = action
	}
	if rawCh := strings.TrimPrefix(strings.TrimSpace(params.Get("channel")), "#"); rawCh != "" {
		if _, canonical, err := s.db.ResolveChannel(r.Context(), rawCh); err == nil && canonical != "" {
			q.ChannelSlugs = []string{strings.ToLower(canonical)}
		} else {
			q.ChannelSlugs = []string{strings.ToLower(rawCh)}
		}
	}
	items, err := s.db.ListUsage(r.Context(), q)
	if err != nil {
		mapDBError(w, err)
		return
	}
	s.markLinkedStatus(items)
	writeJSON(w, http.StatusOK, items)
}
