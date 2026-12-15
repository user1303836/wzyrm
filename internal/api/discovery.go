package api

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/discovery"
)

func (s *Server) SetDiscoveryService(svc *discovery.Service) {
	s.discovery = svc
}

func (s *Server) savedLANPreference(ctx context.Context) bool {
	if raw, ok, err := s.db.GetMeta(ctx, "discovery.lan_enabled"); err == nil && ok {
		return raw == "true"
	}
	prefs, err := s.db.GetUserPrefs(ctx)
	if err == nil {
		if b, ok := prefs["lan_discovery_enabled"].(bool); ok {
			return b
		}
	}
	return s.cfg.LANDiscoveryDefault()
}

func isPrivateLANAddr(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(strings.Trim(host, "[]"))
	if ip == nil {
		return false
	}
	if ip.IsLoopback() {
		return true
	}
	return ip.To4().IsPrivate()
}

func (s *Server) handleDiscoverNearby(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "channels:read"); !ok {
		return
	}
	selfID, _ := s.db.LibraryID(r.Context())

	var hubs []discovery.DiscoveredHub
	if s.discoveryScanFn != nil {
		hubs = s.discoveryScanFn(r.Context(), selfID)
	} else {
		hubs = s.discovery.Scan(r.Context(), 1200*time.Millisecond, selfID)
	}
	if hubs == nil {
		hubs = []discovery.DiscoveredHub{}
	}

	resp := s.discoveryConfig()
	resp["hubs"] = hubs
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) discoveryConfig() map[string]any {
	resp := map[string]any{"lan_discovery_enabled": s.lan.enabled.Load()}
	if lanURL := s.localLANURL(); lanURL != "" {
		resp["local_lan_url"] = lanURL
	}
	return resp
}

func (s *Server) handleDiscoveryConfig(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireOwnerOrAdmin(w, r)
	if !ok {
		return
	}
	if r.Method == http.MethodGet || r.Method == http.MethodHead {
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, s.discoveryConfig())
		return
	}
	var req struct {
		Enabled *bool `json:"enabled"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024)).Decode(&req); err != nil || req.Enabled == nil {
		writeError(w, http.StatusBadRequest, "enabled must be true or false")
		return
	}
	enabled := *req.Enabled
	s.lan.mu.Lock()
	if err := s.db.SetMeta(r.Context(), "discovery.lan_enabled", strconv.FormatBool(enabled)); err != nil {
		s.lan.mu.Unlock()
		mapDBError(w, err)
		return
	}
	if _, ev, err := s.db.UpdateUserPrefs(r.Context(), map[string]any{
		"lan_discovery_enabled": enabled,
	}, auth.ActorID); err == nil && ev != nil && s.bus != nil {
		s.bus.Publish(ev)
	}
	s.lan.enabled.Store(enabled)
	s.refreshLANLocked()
	resp := s.discoveryConfig()
	s.lan.mu.Unlock()
	resp["ok"] = true
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleNearbyPairingRequest(w http.ResponseWriter, r *http.Request) {
	if !s.allowPairingPublicRequest(r) {
		writeError(w, http.StatusTooManyRequests, "too many pairing requests")
		return
	}
	if !s.lan.enabled.Load() || !isPrivateLANAddr(r.RemoteAddr) || forwardedRequest(r) {
		writeError(w, http.StatusForbidden, "lan_discovery_disabled")
		return
	}
	var req struct {
		DeviceName     string `json:"device_name"`
		DeviceKind     string `json:"device_kind"`
		DevicePlatform string `json:"device_platform"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	pairToken, sess, err := s.db.CreateNearbyPairingRequest(r.Context(), req.DeviceName, req.DeviceKind, req.DevicePlatform, 3*time.Minute)
	if err != nil {
		mapDBError(w, err)
		return
	}
	s.publishPairingEvent("pairing.requested", "pairing:"+sess.ID, sess, nil)
	s.writePairingRequest(w, r, sess, pairToken)
}
