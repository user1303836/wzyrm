package api

import (
	"context"
	"net/http"
	"strings"

	"github.com/user1303836/wzyrm/internal/tailscale"
)

func (s *Server) SetRemoteAccessManager(m *tailscale.RemoteAccessManager) {
	s.remoteAccess = m
}

func requireHostOwner(w http.ResponseWriter, r *http.Request) (AuthInfo, bool) {
	a, ok := requireOwnerOrAdmin(w, r)
	if !ok {
		return a, false
	}
	if a.IsDevice && !isLoopbackAddr(r.RemoteAddr) {
		writeError(w, http.StatusForbidden, "host owner access required")
		return a, false
	}
	return a, true
}

func (s *Server) callEnableServe(ctx context.Context) (string, error) {
	if s.tsEnableServeFn != nil {
		return s.tsEnableServeFn(ctx, s.cfg.Server.Listen)
	}
	return tailscale.EnableServe(ctx, s.cfg.Server.Listen)
}

func (s *Server) callDisableServe(ctx context.Context) (string, error) {
	if s.tsDisableServeFn != nil {
		return s.tsDisableServeFn(ctx)
	}
	return tailscale.DisableServe(ctx)
}

func (s *Server) callStartTSNet(ctx context.Context) error {
	if s.tsStartEmbeddedFn != nil {
		return s.tsStartEmbeddedFn(ctx)
	}
	if s.remoteAccess == nil {
		s.remoteAccess = tailscale.NewRemoteAccessManager(s.cfg)
		s.remoteAccess.SetHandler(s.Handler())
		s.SetTailscaleProbe(s.remoteAccess.Status)
	}
	return s.remoteAccess.StartTSNet(ctx)
}

func (s *Server) callStopTSNet() error {
	if s.tsStopEmbeddedFn != nil {
		return s.tsStopEmbeddedFn()
	}
	if s.remoteAccess == nil {
		return nil
	}
	return s.remoteAccess.StopTSNet()
}

func (s *Server) handleTailscaleEnableServe(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireHostOwner(w, r); !ok {
		return
	}
	out, err := s.callEnableServe(r.Context())
	consentURL := tailscale.ParseConsentURL(out)
	if consentURL == "" && err != nil {
		consentURL = tailscale.ParseConsentURL(err.Error())
	}
	st := s.probeTailscale(r.Context(), true)

	resp := map[string]any{
		"ok":     err == nil && st.ServeActive,
		"status": st,
	}
	if consentURL != "" {
		resp["consent_url"] = consentURL
	}
	if strings.TrimSpace(out) != "" {
		resp["output"] = strings.TrimSpace(out)
	}
	if err != nil {
		resp["error"] = err.Error()
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleTailscaleDisableServe(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireHostOwner(w, r); !ok {
		return
	}
	out, err := s.callDisableServe(r.Context())
	st := s.probeTailscale(r.Context(), true)

	resp := map[string]any{
		"ok":     err == nil,
		"status": st,
	}
	if strings.TrimSpace(out) != "" {
		resp["output"] = strings.TrimSpace(out)
	}
	if err != nil {
		resp["error"] = err.Error()
	}
	writeJSON(w, http.StatusOK, resp)
}

func (s *Server) handleTailscaleStartTSNet(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireHostOwner(w, r)
	if !ok {
		return
	}
	if err := s.callStartTSNet(r.Context()); err != nil {
		st := s.probeTailscale(r.Context(), true)
		writeJSON(w, http.StatusOK, map[string]any{
			"ok":     false,
			"error":  err.Error(),
			"status": st,
		})
		return
	}
	if _, ev, err := s.db.UpdateUserPrefs(r.Context(), map[string]any{
		"tailscale.embedded_enabled": true,
	}, auth.ActorID); err == nil && ev != nil && s.bus != nil {
		s.bus.Publish(ev)
	}
	st := s.probeTailscale(r.Context(), true)
	writeJSON(w, http.StatusOK, map[string]any{
		"ok":     true,
		"status": st,
	})
}

func (s *Server) handleTailscaleStopTSNet(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireHostOwner(w, r)
	if !ok {
		return
	}
	err := s.callStopTSNet()
	if _, ev, perr := s.db.UpdateUserPrefs(r.Context(), map[string]any{
		"tailscale.embedded_enabled": false,
	}, auth.ActorID); perr == nil && ev != nil && s.bus != nil {
		s.bus.Publish(ev)
	}
	st := s.probeTailscale(r.Context(), true)
	resp := map[string]any{
		"ok":     err == nil,
		"status": st,
	}
	if err != nil {
		resp["error"] = err.Error()
	}
	writeJSON(w, http.StatusOK, resp)
}
