package api

import (
	"errors"
	"encoding/json"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

type pendingClaimSecret struct {
	secret    string
	expiresAt time.Time
}

const (
	pairingRateLimitMax    = 90
	pairingRateLimitWindow = time.Minute
)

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
	ts := s.pairRate[host]
	kept := ts[:0]
	for _, t := range ts {
		if t.After(cutoff) {
			kept = append(kept, t)
		}
	}
	if len(kept) >= pairingRateLimitMax {
		s.pairRate[host] = kept
		return false
	}
	s.pairRate[host] = append(kept, now)
	return true
}

func (s *Server) storePendingClaimSecret(pairingID, secret string, expiresAt time.Time) {
	now := time.Now().UTC()
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	if s.pairSecrets == nil {
		s.pairSecrets = make(map[string]pendingClaimSecret)
	}
	for k, v := range s.pairSecrets {
		if now.After(v.expiresAt) {
			delete(s.pairSecrets, k)
		}
	}
	s.pairSecrets[pairingID] = pendingClaimSecret{secret: secret, expiresAt: expiresAt}
}

func (s *Server) takePendingClaimSecret(pairingID string) (string, bool) {
	now := time.Now().UTC()
	s.pairMu.Lock()
	defer s.pairMu.Unlock()
	entry, ok := s.pairSecrets[pairingID]
	delete(s.pairSecrets, pairingID)
	if !ok || entry.secret == "" || now.After(entry.expiresAt) {
		return "", false
	}
	return entry.secret, true
}

func (s *Server) deletePendingClaimSecret(pairingID string) {
	s.pairMu.Lock()
	delete(s.pairSecrets, pairingID)
	s.pairMu.Unlock()
}

func (s *Server) pairingBaseURL(r *http.Request) string {
	ts := s.probeTailscale(r.Context(), false)
	if ts.ServeActive && ts.ServeURL != "" {
		return strings.TrimRight(ts.ServeURL, "/")
	}
	if base := strings.TrimRight(strings.TrimSpace(s.cfg.Server.BaseURL), "/"); base != "" {
		return base
	}
	scheme := "http"
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		scheme = "https"
	}
	host := strings.TrimSpace(r.Host)
	if isLoopbackAddr(r.RemoteAddr) && s.cfg.Tailscale.TrustServeHeaders {
		if fwd := strings.TrimSpace(r.Header.Get("X-Forwarded-Host")); fwd != "" {
			host = fwd
		}
	}
	if host == "" {
		host = s.cfg.Server.Listen
		if strings.HasPrefix(host, ":") {
			host = "127.0.0.1" + host
		}
	}
	return scheme + "://" + host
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
	pairToken, sess, err := s.db.CreatePairingSession(r.Context(), db.DefaultPairingTTL)
	if err != nil {
		mapDBError(w, err)
		return
	}
	pairURL := s.pairingBaseURL(r) + "/pair?p=" + url.QueryEscape(pairToken)
	writeJSON(w, http.StatusCreated, map[string]any{
		"id":          sess.ID,
		"pair_token":  pairToken,
		"verify_code": sess.VerifyCode,
		"pair_url":    pairURL,
		"expires_at":  sess.ExpiresAt,
	})
}

func (s *Server) handleRequestPairing(w http.ResponseWriter, r *http.Request) {
	if !s.allowPairingPublicRequest(r) {
		writeError(w, http.StatusTooManyRequests, "too many pairing requests")
		return
	}
	var req struct {
		PairToken      string `json:"pair_token"`
		DeviceName     string `json:"device_name"`
		DeviceKind     string `json:"device_kind"`
		DevicePlatform string `json:"device_platform"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	sess, err := s.db.RequestPairing(r.Context(), req.PairToken, req.DeviceName, req.DeviceKind, req.DevicePlatform)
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
		"verify_code": sess.VerifyCode,
		"status":      sess.Status,
		"library_id":  libID,
		"hub_name":    hubDisplayName(),
		"expires_at":  sess.ExpiresAt,
	})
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
	writeJSON(w, http.StatusOK, sess)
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
	writeJSON(w, http.StatusOK, map[string]any{
		"id":          sess.ID,
		"status":      sess.Status,
		"verify_code": sess.VerifyCode,
		"device_name": sess.DeviceName,
		"device_kind": sess.DeviceKind,
		"expires_at":  sess.ExpiresAt,
	})
}

func (s *Server) handleApprovePairing(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireOwnerOrAdmin(w, r)
	if !ok {
		return
	}
	sess, dev, secret, err := s.db.ApprovePairingSession(r.Context(), r.PathValue("id"))
	if err != nil {
		mapDBError(w, err)
		return
	}
	s.storePendingClaimSecret(sess.ID, secret, sess.ExpiresAt)
	if s.bus != nil {
		s.bus.Publish(&model.Event{
			Type:      "device.paired",
			ActorID:   auth.ActorID,
			Timestamp: time.Now().UTC(),
			Payload: map[string]any{
				"pairing_id": sess.ID,
				"device":     dev,
			},
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":          sess.ID,
		"status":      sess.Status,
		"verify_code": sess.VerifyCode,
		"device":      dev,
	})
}

func (s *Server) handleDenyPairing(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireOwnerOrAdmin(w, r); !ok {
		return
	}
	sess, err := s.db.DenyPairingSession(r.Context(), r.PathValue("id"))
	if err != nil {
		mapDBError(w, err)
		return
	}
	s.deletePendingClaimSecret(sess.ID)
	writeJSON(w, http.StatusOK, map[string]any{
		"id":     sess.ID,
		"status": sess.Status,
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
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	sess, dev, err := s.db.ClaimPairingSession(r.Context(), req.ID, req.PairToken)
	if err != nil {
		if errors.Is(err, db.ErrPairingExpired) {
			s.deletePendingClaimSecret(req.ID)
		}
		mapDBError(w, err)
		return
	}
	secret, ok := s.takePendingClaimSecret(sess.ID)
	if !ok {
		writeError(w, http.StatusGone, "pairing_expired")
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
	writeJSON(w, http.StatusOK, map[string]any{
		"device":        dev,
		"session_token": secret,
		"library_id":    libID,
	})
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
		"require_device_pairing": s.db.RequireDevicePairing(r.Context()),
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
