package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

const (
	pairingRateLimitMax        = 90
	pairingRateLimitWindow     = time.Minute
	pairingCodeRateLimitMax    = 5
	pairingCodeRateLimitWindow = 5 * time.Minute
	rateMapSweepThreshold      = 256
)

type pairingEventMeta struct {
	Transport     string
	TailscaleUser string
}

type pairingMetaEntry struct {
	meta      pairingEventMeta
	expiresAt time.Time
}

func pruneRateTimestamps(ts []time.Time, cutoff time.Time) []time.Time {
	kept := ts[:0]
	for _, t := range ts {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	return kept
}

func sweepExpiredRateKeys(m map[string][]time.Time, cutoff time.Time) {
	if len(m) <= rateMapSweepThreshold {
		return
	}
	for k, ts := range m {
		kept := pruneRateTimestamps(ts, cutoff)
		if len(kept) == 0 {
			delete(m, k)
		} else {
			m[k] = kept
		}
	}
}

func (s *Server) setPairingMetaLocked(sessionID string, meta pairingEventMeta, expiresAt time.Time) {
	if sessionID == "" || (meta.Transport == "" && meta.TailscaleUser == "") {
		return
	}
	now := time.Now()
	if s.pairMeta == nil {
		s.pairMeta = make(map[string]pairingMetaEntry)
	}
	for id, entry := range s.pairMeta {
		if now.After(entry.expiresAt) {
			delete(s.pairMeta, id)
		}
	}
	exp := now.Add(10 * time.Minute)
	if expiresAt.After(now) {
		exp = expiresAt.Add(time.Minute)
	}
	s.pairMeta[sessionID] = pairingMetaEntry{meta: meta, expiresAt: exp}
}

func (s *Server) pairingMeta(sessionID string) pairingEventMeta {
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	if s.pairMeta == nil {
		return pairingEventMeta{}
	}
	entry, ok := s.pairMeta[sessionID]
	if !ok {
		return pairingEventMeta{}
	}
	if time.Now().After(entry.expiresAt) {
		delete(s.pairMeta, sessionID)
		return pairingEventMeta{}
	}
	return entry.meta
}

func (s *Server) clearPairingMetaLocked(sessionID string) {
	if s.pairMeta != nil {
		delete(s.pairMeta, sessionID)
	}
}

func (s *Server) pairingClientKey(r *http.Request) string {
	local, _ := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
	loopback := isLoopbackAddr(r.RemoteAddr) && (local == nil || isLoopbackAddr(local.String()))
	if loopback && s.tailscaleServeHeadersTrusted(r.Context()) {
		if last := lastForwardedForIP(r); last != "" {
			return last
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if host == "" {
		return "unknown"
	}
	return host
}

func (s *Server) isPairingCodeRateLimitedLocked(clientKey string) bool {
	if s.pairCodeRate == nil {
		return false
	}
	cutoff := time.Now().Add(-pairingCodeRateLimitWindow)
	kept := pruneRateTimestamps(s.pairCodeRate[clientKey], cutoff)
	if len(kept) == 0 {
		delete(s.pairCodeRate, clientKey)
		return false
	}
	s.pairCodeRate[clientKey] = kept
	return len(kept) >= pairingCodeRateLimitMax
}

func (s *Server) recordFailedPairingCodeAttemptLocked(clientKey string) {
	now := time.Now()
	cutoff := now.Add(-pairingCodeRateLimitWindow)
	if s.pairCodeRate == nil {
		s.pairCodeRate = make(map[string][]time.Time)
	}
	sweepExpiredRateKeys(s.pairCodeRate, cutoff)
	kept := pruneRateTimestamps(s.pairCodeRate[clientKey], cutoff)
	s.pairCodeRate[clientKey] = append(kept, now)
}

func (s *Server) verifiedTailscaleURL(ctx context.Context) string {
	return tailscaleOrigin(s.probeTailscale(ctx, false))
}

func tailscaleOrigin(ts model.TailscaleStatus) string {
	if !ts.Connected || !ts.ServeActive || !ts.ServeVerified || (ts.Issue != "" && ts.Issue != "network") {
		return ""
	}
	dnsName := strings.TrimSuffix(strings.TrimSpace(ts.DNSName), ".")
	if dnsName == "" {
		return ""
	}
	base := strings.TrimRight(strings.TrimSpace(ts.ServeURL), "/")
	u, ok := pairingOrigin(base)
	if !ok || u.Scheme != "https" || net.ParseIP(u.Hostname()) != nil {
		return ""
	}
	if !strings.EqualFold(u.Hostname(), dnsName) {
		return ""
	}
	return base
}

func (s *Server) allowPairingPublicRequest(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	if host == "" {
		host = "unknown"
	}
	now := time.Now()
	cutoff := now.Add(-pairingRateLimitWindow)

	s.pairRateMu.Lock()
	defer s.pairRateMu.Unlock()
	if s.pairRate == nil {
		s.pairRate = make(map[string][]time.Time)
	}
	sweepExpiredRateKeys(s.pairRate, cutoff)
	kept := pruneRateTimestamps(s.pairRate[host], cutoff)
	if len(kept) >= pairingRateLimitMax {
		s.pairRate[host] = kept
		return false
	}
	s.pairRate[host] = append(kept, now)
	return true
}

func hubDisplayName() string {
	if h, err := os.Hostname(); err == nil {
		h = strings.TrimSuffix(strings.TrimSpace(h), ".local")
		if h != "" {
			return h
		}
	}
	return "wzyrm Hub"
}

func requireOwnerOrAdmin(w http.ResponseWriter, r *http.Request) (AuthInfo, bool) {
	a := authFromCtx(r.Context())
	if !db.TokenHasScope(a.Scopes, "*") {
		writeError(w, http.StatusForbidden, "owner access required")
		return a, false
	}
	return a, true
}

func (s *Server) handleCreatePairing(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireOwnerOrAdmin(w, r); !ok {
		return
	}
	var req map[string]json.RawMessage
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1024))
	if err := decoder.Decode(&req); err != io.EOF && (err != nil || req == nil || decoder.Decode(new(any)) != io.EOF) {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	var selected string
	if raw, ok := req["method"]; ok && (json.Unmarshal(raw, &selected) != nil || (selected != "lan" && selected != "tailscale")) {
		writeError(w, http.StatusBadRequest, "Choose lan or tailscale")
		return
	}
	base, method, problem := s.pairingEndpoint(r.Context(), selected)
	if problem != nil {
		writeJSON(w, http.StatusConflict, problem)
		return
	}
	pairToken, sess, err := s.db.CreatePairingSession(r.Context(), db.DefaultPairingTTL)
	if err != nil {
		mapDBError(w, err)
		return
	}
	pairURL := base + "/pair?p=" + url.QueryEscape(pairToken)
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":          sess.ID,
		"pair_token":  pairToken,
		"verify_code": sess.VerifyCode,
		"pair_url":    pairURL,
		"method":      method,
		"status":      sess.Status,
		"state":       sess.State(),
		"expires_at":  sess.ExpiresAt,
	})
}

func (s *Server) handleRequestPairing(w http.ResponseWriter, r *http.Request) {
	if !s.allowPairingPublicRequest(r) {
		writeError(w, http.StatusTooManyRequests, "too many pairing requests")
		return
	}
	var req struct {
		ID             string `json:"id"`
		PairToken      string `json:"pair_token"`
		VerifyCode     string `json:"verify_code"`
		DeviceName     string `json:"device_name"`
		DeviceKind     string `json:"device_kind"`
		DevicePlatform string `json:"device_platform"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	if strings.TrimSpace(req.PairToken) == "" && strings.TrimSpace(req.VerifyCode) != "" {
		s.completePairingByCode(w, r, req.VerifyCode, req.DeviceName, req.DeviceKind, req.DevicePlatform)
		return
	}
	if req.ID != "" {
		if _, err := s.db.GetPairingSessionByToken(r.Context(), req.ID, req.PairToken); err != nil {
			mapDBError(w, err)
			return
		}
	}
	meta := pairingEventMeta{Transport: "link"}
	if user, ok := s.classifyTailscalePairingRequest(r); ok {
		meta.Transport = "tailscale"
		meta.TailscaleUser = user
	}
	s.pairMu.Lock()
	sess, err := s.db.RequestPairing(r.Context(), req.PairToken, req.DeviceName, req.DeviceKind, req.DevicePlatform)
	if err == nil && sess.Status == "requested" {
		s.setPairingMetaLocked(sess.ID, meta, sess.ExpiresAt)
		s.publishPairingEvent("pairing.requested", "pairing:"+sess.ID, sess, nil, meta)
	}
	s.pairMu.Unlock()
	if err != nil {
		mapDBError(w, err)
		return
	}
	s.writePairingRequest(w, r, sess, "")
}

func (s *Server) handleRequestPairingByCode(w http.ResponseWriter, r *http.Request) {
	if !s.allowPairingPublicRequest(r) {
		writeError(w, http.StatusTooManyRequests, "too many pairing requests")
		return
	}
	var req struct {
		VerifyCode     string `json:"verify_code"`
		DeviceName     string `json:"device_name"`
		DeviceKind     string `json:"device_kind"`
		DevicePlatform string `json:"device_platform"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	s.completePairingByCode(w, r, req.VerifyCode, req.DeviceName, req.DeviceKind, req.DevicePlatform)
}

func (s *Server) completePairingByCode(w http.ResponseWriter, r *http.Request, verifyCode, deviceName, deviceKind, devicePlatform string) {
	clientKey := s.pairingClientKey(r)
	meta := pairingEventMeta{Transport: "code"}
	if user, ok := s.classifyTailscalePairingRequest(r); ok {
		meta.Transport = "tailscale"
		meta.TailscaleUser = user
	}

	s.pairMu.Lock()
	if s.isPairingCodeRateLimitedLocked(clientKey) {
		s.pairMu.Unlock()
		writeError(w, http.StatusTooManyRequests, "too_many_code_attempts")
		return
	}
	claimToken, sess, err := s.db.RequestPairingByCode(r.Context(), verifyCode, deviceName, deviceKind, devicePlatform)
	if err != nil {
		s.recordFailedPairingCodeAttemptLocked(clientKey)
		s.pairMu.Unlock()
		if errors.Is(err, db.ErrInvalidInput) {
			writeError(w, http.StatusBadRequest, "invalid_pairing_code")
			return
		}
		if errors.Is(err, db.ErrNotFound) {
			writeError(w, http.StatusNotFound, "invalid_pairing_code")
			return
		}
		mapDBError(w, err)
		return
	}
	if sess.Status == "requested" {
		s.setPairingMetaLocked(sess.ID, meta, sess.ExpiresAt)
		s.publishPairingEvent("pairing.requested", "pairing:"+sess.ID, sess, nil, meta)
	}
	s.pairMu.Unlock()
	s.writePairingRequest(w, r, sess, claimToken)
}

func (s *Server) publishPairingEvent(kind, actor string, sess *model.PairingSession, device *model.Device, meta ...pairingEventMeta) {
	if s.bus == nil {
		return
	}
	payload := map[string]any{
		"id": sess.ID, "pairing_id": sess.ID, "state": sess.State(), "status": sess.Status,
		"expires_at": sess.ExpiresAt,
	}
	if sess.Status == "requested" {
		payload["verify_code"] = sess.VerifyCode
		payload["device_name"] = sess.DeviceName
		payload["device_kind"] = sess.DeviceKind
		payload["device_platform"] = sess.DevicePlatform
		if len(meta) > 0 {
			if meta[0].Transport != "" {
				payload["transport"] = meta[0].Transport
			}
			if meta[0].TailscaleUser != "" {
				payload["tailscale_user"] = meta[0].TailscaleUser
			}
		}
	}
	if device != nil {
		payload["device"] = device
	}
	s.bus.Publish(&model.Event{Type: kind, ActorID: actor, Timestamp: time.Now().UTC(), Payload: payload})
}

func (s *Server) writePairingRequest(w http.ResponseWriter, r *http.Request, sess *model.PairingSession, token string) {
	libID, _ := s.db.LibraryID(r.Context())
	resp := map[string]any{
		"id":          sess.ID,
		"verify_code": sess.VerifyCode,
		"status":      sess.Status,
		"state":       sess.State(),
		"library_id":  libID,
		"hub_name":    hubDisplayName(),
		"expires_at":  sess.ExpiresAt,
	}
	if token != "" {
		resp["pair_token"] = token
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleGetPairing(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireOwnerOrAdmin(w, r); !ok {
		return
	}
	sess, err := s.db.GetPairingSession(r.Context(), r.PathValue("id"))
	if err != nil {
		mapDBError(w, err)
		return
	}
	meta := s.pairingMeta(sess.ID)
	writeJSON(w, http.StatusOK, struct {
		*model.PairingSession
		State         string `json:"state"`
		Transport     string `json:"transport,omitempty"`
		TailscaleUser string `json:"tailscale_user,omitempty"`
	}{sess, sess.State(), meta.Transport, meta.TailscaleUser})
}

func (s *Server) handlePollPairing(w http.ResponseWriter, r *http.Request) {
	if !s.allowPairingPublicRequest(r) {
		writeError(w, http.StatusTooManyRequests, "too many pairing polls")
		return
	}
	id := strings.TrimSpace(r.URL.Query().Get("id"))
	pairToken := strings.TrimSpace(r.URL.Query().Get("pair_token"))
	if id == "" || pairToken == "" {
		writeError(w, http.StatusBadRequest, "id and pair_token required")
		return
	}
	sess, err := s.db.GetPairingSessionByToken(r.Context(), id, pairToken)
	if err != nil {
		mapDBError(w, err)
		return
	}
	resp := map[string]any{
		"id":          sess.ID,
		"status":      sess.Status,
		"state":       sess.State(),
		"verify_code": sess.VerifyCode,
		"device_name": sess.DeviceName,
		"device_kind": sess.DeviceKind,
		"expires_at":  sess.ExpiresAt,
	}
	if sess.Status == "approved" {
		if tsURL := s.verifiedTailscaleURL(r.Context()); tsURL != "" {
			resp["tailscale_url"] = tsURL
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleApprovePairing(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireOwnerOrAdmin(w, r)
	if !ok {
		return
	}
	s.pairMu.Lock()
	sess, dev, err := s.db.ApprovePairingSession(r.Context(), r.PathValue("id"))
	if err == nil {
		s.publishPairingEvent("pairing.approved", auth.ActorID, sess, dev)
	}
	s.pairMu.Unlock()
	if err != nil {
		mapDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":          sess.ID,
		"status":      sess.Status,
		"state":       sess.State(),
		"verify_code": sess.VerifyCode,
		"device":      dev,
	})
}

func (s *Server) handleDenyPairing(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireOwnerOrAdmin(w, r)
	if !ok {
		return
	}
	s.pairMu.Lock()
	sess, err := s.db.DenyPairingSession(r.Context(), r.PathValue("id"))
	if err == nil {
		s.clearPairingMetaLocked(sess.ID)
		s.publishPairingEvent("pairing.denied", auth.ActorID, sess, nil)
	}
	s.pairMu.Unlock()
	if err != nil {
		mapDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id": sess.ID, "status": sess.Status, "state": sess.State(),
	})
}

func (s *Server) handleClaimPairing(w http.ResponseWriter, r *http.Request) {
	if !s.allowPairingPublicRequest(r) {
		writeError(w, http.StatusTooManyRequests, "too many claim requests")
		return
	}
	var req struct {
		ID        string `json:"id"`
		PairToken string `json:"pair_token"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	s.pairMu.Lock()
	sess, dev, secret, err := s.db.ClaimPairingSession(r.Context(), req.ID, req.PairToken)
	if err == nil {
		s.clearPairingMetaLocked(sess.ID)
		s.publishPairingEvent("device.paired", "device:"+dev.ID, sess, dev)
	}
	s.pairMu.Unlock()
	if err != nil {
		mapDBError(w, err)
		return
	}

	isHTTPS := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
	http.SetCookie(w, &http.Cookie{
		Name:     "wzyrm_session",
		Value:    secret,
		Path:     "/",
		MaxAge:   365 * 24 * 60 * 60,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
		Secure:   isHTTPS,
	})
	libID, _ := s.db.LibraryID(r.Context())
	resp := map[string]any{
		"device":        dev,
		"status":        sess.Status,
		"state":         sess.State(),
		"session_token": secret,
		"library_id":    libID,
	}
	if tsURL := s.verifiedTailscaleURL(r.Context()); tsURL != "" {
		resp["tailscale_url"] = tsURL
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleListDevices(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "channels:read"); !ok {
		return
	}
	devices, err := s.db.ListDevices(r.Context())
	if err != nil {
		mapDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"devices":                devices,
		"require_device_pairing": s.requireDevicePairing(r.Context()),
	})
}

func (s *Server) handleRenameDevice(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireOwnerOrAdmin(w, r); !ok {
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	dev, err := s.db.RenameDevice(r.Context(), r.PathValue("id"), req.Name)
	if err != nil {
		mapDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, dev)
}

func (s *Server) handleRevokeDevice(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireOwnerOrAdmin(w, r)
	if !ok {
		return
	}
	dev, err := s.db.RevokeDevice(r.Context(), r.PathValue("id"))
	if err != nil {
		mapDBError(w, err)
		return
	}
	s.revokeEventStreams(dev.ID, "")
	// If the caller's own cookie belonged to this revoked device, clear it so a local hub browser isn't stuck sending a dead cookie.
	if auth.FromCookie && auth.DeviceID == dev.ID {
		isHTTPS := r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https")
		http.SetCookie(w, &http.Cookie{
			Name:     "wzyrm_session",
			Value:    "",
			Path:     "/",
			MaxAge:   -1,
			HttpOnly: true,
			SameSite: http.SameSiteLaxMode,
			Secure:   isHTTPS,
		})
	}
	if s.bus != nil {
		s.bus.Publish(&model.Event{
			Type:      "device.revoked",
			ActorID:   auth.ActorID,
			Timestamp: time.Now().UTC(),
			Payload: map[string]any{
				"id":     dev.ID,
				"device": dev,
			},
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"device": dev,
	})
}
