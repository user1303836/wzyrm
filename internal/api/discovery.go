package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/discovery"
	"github.com/user1303836/wzyrm/internal/model"
)

func (s *Server) SetDiscoveryService(svc *discovery.Service) {
	s.discovery = svc
}

func (s *Server) isLANDiscoveryEnabled(ctx context.Context) bool {
	if raw, ok, err := s.db.GetMeta(ctx, "discovery.lan_enabled"); err == nil && ok {
		return raw == "true"
	}
	prefs, err := s.db.GetUserPrefs(ctx)
	if err == nil {
		if b, ok := prefs["lan_discovery_enabled"].(bool); ok {
			return b
		}
	}
	if s.discovery != nil {
		return s.discovery.Enabled()
	}
	return s.cfg.LANDiscoveryDefault()
}

func (s *Server) localLANURL() string {
	ip := discovery.LocalLANIP()
	if ip == "" {
		return ""
	}
	_, port, err := net.SplitHostPort(s.cfg.Server.Listen)
	if err != nil || port == "" {
		port = "7433"
	}
	return fmt.Sprintf("http://%s", net.JoinHostPort(ip, port))
}

func (s *Server) listenPort() int {
	_, portStr, err := net.SplitHostPort(s.cfg.Server.Listen)
	if err != nil {
		return 7433
	}
	if p, err := strconv.Atoi(portStr); err == nil && p > 0 {
		return p
	}
	return 7433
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
	if isTailscaleAddr(remoteAddr) {
		return false
	}
	return ip.IsPrivate() || ip.IsLinkLocalUnicast()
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

	resp := map[string]any{
		"hubs":                  hubs,
		"lan_discovery_enabled": s.isLANDiscoveryEnabled(r.Context()),
	}
	if lanURL := s.localLANURL(); lanURL != "" {
		resp["local_lan_url"] = lanURL
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleDiscoveryConfig(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireOwnerOrAdmin(w, r)
	if !ok {
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	val := "false"
	if req.Enabled {
		val = "true"
	}
	if err := s.db.SetMeta(r.Context(), "discovery.lan_enabled", val); err != nil {
		mapDBError(w, err)
		return
	}
	if _, ev, err := s.db.UpdateUserPrefs(r.Context(), map[string]any{
		"lan_discovery_enabled": req.Enabled,
	}, auth.ActorID); err == nil && ev != nil && s.bus != nil {
		s.bus.Publish(ev)
	}
	if s.discovery != nil {
		s.discovery.SetEnabled(req.Enabled)
	}
	resp := map[string]any{
		"ok":                    true,
		"lan_discovery_enabled": req.Enabled,
	}
	if lanURL := s.localLANURL(); lanURL != "" {
		resp["local_lan_url"] = lanURL
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleNearbyPairingRequest(w http.ResponseWriter, r *http.Request) {
	if !s.allowPairingPublicRequest(r) {
		writeError(w, http.StatusTooManyRequests, "too many pairing requests")
		return
	}
	if !s.isLANDiscoveryEnabled(r.Context()) && !isPrivateLANAddr(r.RemoteAddr) {
		writeError(w, http.StatusForbidden, "lan_discovery_disabled")
		return
	}
	var req struct {
		DeviceName     string `json:"device_name"`
		DeviceKind     string `json:"device_kind"`
		DevicePlatform string `json:"device_platform"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	pairToken, sess, err := s.db.CreateNearbyPairingRequest(r.Context(), req.DeviceName, req.DeviceKind, req.DevicePlatform, 3*time.Minute)
	if err != nil {
		mapDBError(w, err)
		return
	}
	libID, _ := s.db.LibraryID(r.Context())
	if s.bus != nil {
		s.bus.Publish(&model.Event{
			Type:      "pairing.requested",
			ActorID:   "pairing:" + sess.ID,
			Timestamp: time.Now().UTC(),
			Payload: map[string]any{
				"id":              sess.ID,
				"verify_code":     sess.VerifyCode,
				"device_name":     sess.DeviceName,
				"device_kind":     sess.DeviceKind,
				"device_platform": sess.DevicePlatform,
				"expires_at":      sess.ExpiresAt,
			},
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":          sess.ID,
		"pair_token":  pairToken,
		"verify_code": sess.VerifyCode,
		"status":      sess.Status,
		"library_id":  libID,
		"hub_name":    hubDisplayName(),
		"expires_at":  sess.ExpiresAt,
	})
}
