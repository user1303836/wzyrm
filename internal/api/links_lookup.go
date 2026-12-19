package api

import (
	"net/http"
	"strings"

	"github.com/user1303836/wzyrm/internal/db"
)

// A nil list grants all channels. A narrower item grant can accompany the
// legacy channels:read permission used to populate the clipper's channel menu.
func readableChannelsFromScopes(scopes []string) ([]string, bool) {
	if db.TokenHasScope(scopes, "items:read:*") {
		return nil, true
	}
	var channels []string
	for _, scope := range scopes {
		for _, prefix := range []string{"items:read:", "channels:read:"} {
			if slug, ok := strings.CutPrefix(scope, prefix); ok && slug != "" && slug != "*" {
				channels = append(channels, slug)
			}
		}
	}
	if len(channels) != 0 || db.TokenHasScope(scopes, "channels:read:*") {
		return channels, true
	}
	return nil, false
}

func readableChannels(w http.ResponseWriter, r *http.Request) ([]string, bool) {
	a := authFromCtx(r.Context())
	if a.IsToken {
		a.reloadTokenScopes(r.Context())
	}
	if channels, ok := readableChannelsFromScopes(a.Scopes); ok {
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
	w.Header().Set("Cache-Control", "private, no-store")
	writeJSON(w, http.StatusOK, map[string]any{"saved": len(matches) > 0, "matches": matches})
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
