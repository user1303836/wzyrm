package api

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/user1303836/wzyrm/internal/discovery"
	"github.com/user1303836/wzyrm/internal/tailscale"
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

func lastHeaderToken(h http.Header, name string) string {
	vals := h.Values(name)
	if len(vals) == 0 {
		return ""
	}
	parts := strings.Split(strings.Join(vals, ","), ",")
	for i := len(parts) - 1; i >= 0; i-- {
		if tok := strings.TrimSpace(parts[i]); tok != "" {
			return tok
		}
	}
	return ""
}

func lastForwardedForIP(r *http.Request) string {
	return lastHeaderToken(r.Header, "X-Forwarded-For")
}

func isTailscaleForwardedFor(r *http.Request) bool {
	last := lastForwardedForIP(r)
	if last == "" {
		return false
	}
	return tailscale.IsTailscaleRemoteAddr(last)
}

func (s *Server) tailscaleServeHeadersTrusted(ctx context.Context) bool {
	if !s.cfg.Tailscale.TrustServeHeaders {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(s.cfg.Tailscale.Mode), "none") {
		return false
	}
	if s.remoteAccess != nil && s.remoteAccess.IsEmbeddedActive() {
		return false
	}
	ts := s.probeTailscale(ctx, false)
	return ts.Connected && ts.ServeActive && !ts.EmbeddedActive
}

func (s *Server) discoverTailscaleHubs(ctx context.Context, selfLibraryID string) []discovery.DiscoveredHub {
	if s.tailscaleDiscoverFn != nil {
		return s.tailscaleDiscoverFn(ctx, selfLibraryID)
	}
	dctx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()

	peers := tailscale.DiscoverPeerHubs(dctx, selfLibraryID, nil)
	if len(peers) == 0 && s.remoteAccess.IsEmbeddedActive() {
		peers = s.remoteAccess.DiscoverEmbeddedPeerHubs(dctx, selfLibraryID)
	}
	out := make([]discovery.DiscoveredHub, 0, len(peers))
	for _, p := range peers {
		out = append(out, discovery.DiscoveredHub{
			Name:         p.Name,
			Host:         p.Host,
			IP:           p.IP,
			Port:         p.Port,
			URL:          p.URL,
			LibraryID:    p.LibraryID,
			Role:         p.Role,
			PairEnabled:  p.PairEnabled,
			Transport:    "tailscale",
			TailscaleURL: p.URL,
		})
	}
	return out
}

// MergeDiscoveredHubs merges LAN mDNS hubs and Tailscale peer hubs, excluding selfLibraryID and
// deduplicating by library_id (preferring encrypted Tailscale HTTPS when reachable over both).
func MergeDiscoveredHubs(lanHubs, tsHubs []discovery.DiscoveredHub, selfLibraryID string) []discovery.DiscoveredHub {
	byKey := make(map[string]discovery.DiscoveredHub, len(lanHubs)+len(tsHubs))
	keyFor := func(h discovery.DiscoveredHub) string {
		if id := strings.TrimSpace(h.LibraryID); id != "" {
			return "id:" + id
		}
		return "url:" + strings.ToLower(strings.TrimRight(strings.TrimSpace(h.URL), "/"))
	}

	for _, h := range lanHubs {
		if strings.TrimSpace(h.URL) == "" {
			continue
		}
		if selfLibraryID != "" && h.LibraryID == selfLibraryID {
			continue
		}
		if h.Transport == "" {
			h.Transport = "lan"
		}
		key := keyFor(h)
		if _, exists := byKey[key]; !exists {
			byKey[key] = h
		}
	}

	for _, h := range tsHubs {
		if strings.TrimSpace(h.URL) == "" {
			continue
		}
		if selfLibraryID != "" && h.LibraryID == selfLibraryID {
			continue
		}
		h.Transport = "tailscale"
		if h.TailscaleURL == "" {
			h.TailscaleURL = h.URL
		}
		key := keyFor(h)
		if existing, exists := byKey[key]; exists {
			if h.Name == "" {
				h.Name = existing.Name
			}
			if h.Role == "" {
				h.Role = existing.Role
			}
			h.PairEnabled = h.PairEnabled || existing.PairEnabled
		}
		byKey[key] = h
	}

	out := make([]discovery.DiscoveredHub, 0, len(byKey))
	for _, h := range byKey {
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool {
		ni, nj := strings.ToLower(out[i].Name), strings.ToLower(out[j].Name)
		if ni != nj {
			return ni < nj
		}
		if (out[i].Transport == "tailscale") != (out[j].Transport == "tailscale") {
			return out[i].Transport == "tailscale"
		}
		return out[i].URL < out[j].URL
	})
	return out
}

func (s *Server) handleDiscoverNearby(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "channels:read"); !ok {
		return
	}
	selfID, _ := s.db.LibraryID(r.Context())

	var (
		lanHubs []discovery.DiscoveredHub
		tsHubs  []discovery.DiscoveredHub
		wg      sync.WaitGroup
	)
	wg.Add(2)
	go func() {
		defer wg.Done()
		if s.discoveryScanFn != nil {
			lanHubs = s.discoveryScanFn(r.Context(), selfID)
		} else if s.discovery != nil {
			lanHubs = s.discovery.Scan(r.Context(), 1200*time.Millisecond, selfID)
		}
	}()
	go func() {
		defer wg.Done()
		tsHubs = s.discoverTailscaleHubs(r.Context(), selfID)
	}()
	wg.Wait()

	hubs := MergeDiscoveredHubs(lanHubs, tsHubs, selfID)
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

func (s *Server) classifyTailscalePairingRequest(r *http.Request) (string, bool) {
	modeNone := strings.EqualFold(strings.TrimSpace(s.cfg.Tailscale.Mode), "none")
	embeddedActive := s.remoteAccess != nil && s.remoteAccess.IsEmbeddedActive()
	if modeNone && !embeddedActive {
		return "", false
	}
	ts := s.probeTailscale(r.Context(), false)
	if !ts.Connected || (!ts.ServeActive && !ts.EmbeddedActive) {
		return "", false
	}

	local, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	loopback := isLoopbackAddr(r.RemoteAddr) && (local == nil || isLoopbackAddr(local.String()))

	// 1. Embedded tsnet listener verified via WhoIs (never trusts spoofable forwarded headers).
	if !loopback && !forwardedRequest(r) && s.resolver != nil {
		if actor, ok := s.resolver(r); ok {
			return strings.TrimSpace(actor), true
		}
	}

	// 2. System Tailscale Serve reverse proxy arriving on loopback.
	// Never trust Serve headers when Tailscale mode is none, embedded tsnet is active, or remote is non-loopback.
	if loopback && !modeNone && !embeddedActive && s.cfg.Tailscale.TrustServeHeaders && ts.ServeActive && !ts.EmbeddedActive {
		login := lastHeaderToken(r.Header, "Tailscale-User-Login")
		name := lastHeaderToken(r.Header, "Tailscale-User-Name")
		hasXFF := len(r.Header.Values("X-Forwarded-For")) > 0
		if login != "" || name != "" {
			if !hasXFF || isTailscaleForwardedFor(r) {
				if login != "" {
					return login, true
				}
				return name, true
			}
		} else if hasXFF && isTailscaleForwardedFor(r) && strings.EqualFold(lastHeaderToken(r.Header, "X-Forwarded-Proto"), "https") {
			return "", true
		}
	}

	// 3. Direct Tailscale CGNAT/ULA peer IP arriving on a Tailscale local interface.
	if !loopback && !forwardedRequest(r) &&
		tailscale.IsTailscaleRemoteAddr(r.RemoteAddr) &&
		(local == nil || tailscale.IsTailscaleRemoteAddr(local.String())) {
		return "", true
	}

	return "", false
}

func (s *Server) handleDirectPairingRequest(w http.ResponseWriter, r *http.Request, allowLAN bool) {
	if !s.allowPairingPublicRequest(r) {
		writeError(w, http.StatusTooManyRequests, "too many pairing requests")
		return
	}

	transport := ""
	tailscaleUser := ""
	if user, ok := s.classifyTailscalePairingRequest(r); ok {
		transport = "tailscale"
		tailscaleUser = user
	} else if allowLAN && s.lan.enabled.Load() && isPrivateLANAddr(r.RemoteAddr) && !forwardedRequest(r) {
		transport = "lan"
	} else {
		code := "direct_pairing_unavailable"
		if !allowLAN {
			code = "tailscale_pairing_unavailable"
		}
		writeError(w, http.StatusForbidden, code)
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

	s.pairMu.Lock()
	pairToken, sess, err := s.db.CreateNearbyPairingRequest(r.Context(), req.DeviceName, req.DeviceKind, req.DevicePlatform, 3*time.Minute)
	if err == nil {
		meta := pairingEventMeta{
			Transport:     transport,
			TailscaleUser: tailscaleUser,
		}
		s.setPairingMetaLocked(sess.ID, meta, sess.ExpiresAt)
		s.publishPairingEvent("pairing.requested", "pairing:"+sess.ID, sess, nil, meta)
	}
	s.pairMu.Unlock()
	if err != nil {
		mapDBError(w, err)
		return
	}
	s.writePairingRequest(w, r, sess, pairToken)
}

func (s *Server) handleNearbyPairingRequest(w http.ResponseWriter, r *http.Request) {
	s.handleDirectPairingRequest(w, r, true)
}

func (s *Server) handleTailscalePairingRequest(w http.ResponseWriter, r *http.Request) {
	s.handleDirectPairingRequest(w, r, false)
}
