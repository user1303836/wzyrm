package api

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/unfurl"
)

func readableChannels(w http.ResponseWriter, r *http.Request) ([]string, bool) {
	a := authFromCtx(r.Context())
	if a.IsToken {
		a.reloadTokenScopes(r.Context())
	}
	if channels, ok := db.ReadableChannelsFromScopes(a.Scopes); ok {
		return channels, true
	}
	writeError(w, http.StatusForbidden, "missing required scope: items:read or channels:read")
	return nil, false
}

func (s *Server) handleLookupLink(w http.ResponseWriter, r *http.Request) {
	channels, ok := readableChannels(w, r)
	if !ok {
		return
	}
	matches, err := s.db.LookupLink(r.Context(), r.URL.Query().Get("url"), channels)
	if err != nil {
		mapDBError(w, err)
		return
	}
	readable := false
	for _, m := range matches {
		if m.ReadableCopy {
			readable = true
			break
		}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, map[string]any{"saved": len(matches) > 0, "readable_copy": readable, "matches": matches})
}

func (s *Server) handleCacheLinkMedia(w http.ResponseWriter, r *http.Request) {
	linkID := strings.TrimSpace(r.PathValue("id"))
	if linkID == "" {
		writeError(w, http.StatusBadRequest, "link id required")
		return
	}
	link, err := s.db.GetLinkEmbed(r.Context(), linkID)
	if err != nil {
		mapDBError(w, err)
		return
	}
	item, err := s.db.GetItem(r.Context(), link.ItemID)
	if err != nil {
		mapDBError(w, err)
		return
	}
	if _, ok := requireScope(w, r, "items:write:"+item.ChannelSlug); !ok {
		return
	}
	if !link.MediaHydrated && s.unfurl != nil && s.unfurl.Enabled() {
		updated, err := s.unfurl.HydrateLinkMedia(r.Context(), link.ID)
		if err != nil {
			mapDBError(w, err)
			return
		}
		link = updated
		if refreshed, err := s.db.GetItem(r.Context(), link.ItemID); err == nil && refreshed != nil {
			item = refreshed
		}
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, map[string]any{"link": link, "item": item})
}

func (s *Server) handleRefreshLink(w http.ResponseWriter, r *http.Request) {
	linkID := strings.TrimSpace(r.PathValue("id"))
	if linkID == "" {
		writeError(w, http.StatusBadRequest, "link id required")
		return
	}
	link, err := s.db.GetLinkEmbed(r.Context(), linkID)
	if err != nil {
		mapDBError(w, err)
		return
	}
	item, err := s.db.GetItem(r.Context(), link.ItemID)
	if err != nil {
		mapDBError(w, err)
		return
	}
	auth, ok := requireScope(w, r, "items:write:"+item.ChannelSlug)
	if !ok {
		return
	}
	if s.unfurl == nil || !s.unfurl.Enabled() {
		writeError(w, http.StatusServiceUnavailable, unfurl.ErrUnfurlDisabled.Error())
		return
	}
	var opts unfurl.RefreshOptions
	if r.Body != nil {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 4096))
		if err != nil {
			writeError(w, http.StatusBadRequest, "invalid refresh options")
			return
		}
		if len(bytes.TrimSpace(raw)) > 0 {
			var req struct {
				PreferBrowser bool `json:"prefer_browser"`
			}
			if err := json.Unmarshal(raw, &req); err != nil {
				writeError(w, http.StatusBadRequest, "invalid refresh options")
				return
			}
			opts.PreferBrowser = req.PreferBrowser
		}
	}
	updated, err := s.unfurl.RefreshLinkWithOptions(r.Context(), link.ID, auth.ActorID, opts)
	if err != nil {
		switch {
		case errors.Is(err, unfurl.ErrUnfurlDisabled):
			writeError(w, http.StatusServiceUnavailable, err.Error())
		case errors.Is(err, unfurl.ErrRefreshCaptureIncomplete), errors.Is(err, unfurl.ErrRefreshPersistFailed):
			writeError(w, http.StatusServiceUnavailable, err.Error())
		case errors.Is(err, unfurl.ErrRefreshFetchFailed):
			writeError(w, http.StatusBadGateway, err.Error())
		case errors.Is(err, unfurl.ErrRefreshEmptyArticle):
			writeError(w, http.StatusUnprocessableEntity, err.Error())
		default:
			mapDBError(w, err)
		}
		return
	}
	if refreshed, err := s.db.GetItem(r.Context(), updated.ItemID); err == nil && refreshed != nil {
		item = refreshed
	}
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, map[string]any{"link": updated, "item": item})
}
