package api

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type pairingProblem struct {
	Method  string `json:"method"`
	Error   string `json:"error"`
	Message string `json:"message"`
	Action  string `json:"action"`
}

func (s *Server) pairingEndpoint(ctx context.Context, method string) (string, string, *pairingProblem) {
	if method == "lan" {
		if !s.lan.enabled.Load() {
			return "", "", &pairingProblem{"lan", "lan_disabled", "Turn on Local Wi-Fi on the computer with your library.", "enable_lan"}
		}
		if err := s.refreshLAN(); err != nil {
			return "", "", &pairingProblem{"lan", "lan_unavailable", "Couldn’t open Local Wi-Fi. Allow local network access and close any other copy of wzyrm, then try again.", "retry"}
		}
		if base := s.localLANURL(); base != "" && s.pairingHealthy(ctx, base, false) && base == s.localLANURL() {
			return base, "lan", nil
		}
		return "", "", &pairingProblem{"lan", "lan_unavailable", "Connect this computer to your home Wi-Fi and allow local network access, then try again.", "retry"}
	}

	ts := s.probeTailscale(ctx, true)
	if ts.Connected && ts.ServeActive && ts.ServeVerified {
		base := strings.TrimRight(strings.TrimSpace(ts.ServeURL), "/")
		u, ok := pairingOrigin(base)
		if ok && u.Scheme == "https" && net.ParseIP(u.Hostname()) == nil &&
			strings.EqualFold(u.Hostname(), strings.TrimSuffix(ts.DNSName, ".")) && s.pairingHealthy(ctx, base, ts.EmbeddedActive) {
			return base, "tailscale", nil
		}
	}
	// Older clients omit the method. Never infer a destination from request headers.
	if method == "" {
		base := strings.TrimRight(strings.TrimSpace(s.cfg.Server.BaseURL), "/")
		if _, ok := pairingOrigin(base); ok && s.pairingHealthy(ctx, base, false) {
			return base, "configured", nil
		}
		if s.lan.enabled.Load() {
			return s.pairingEndpoint(ctx, "lan")
		}
	}
	if !ts.Connected {
		return "", "", &pairingProblem{"tailscale", "tailscale_disconnected", "Sign in to Tailscale on this computer and your other device.", "connect_tailscale"}
	}
	if !ts.ServeActive && !ts.EmbeddedActive {
		return "", "", &pairingProblem{"tailscale", "tailscale_serve_disabled", "Turn on private access to reach this library through Tailscale.", "enable_serve"}
	}
	return "", "", &pairingProblem{"tailscale", "tailscale_unavailable", "We couldn’t reach this library over Tailscale. Check that private HTTPS is on, then try again.", "retry"}
}

func pairingOrigin(base string) (*url.URL, bool) {
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || u.User != nil || u.Path != "" || u.RawQuery != "" || u.Fragment != "" ||
		u.ForceQuery || (u.Scheme != "http" && u.Scheme != "https") {
		return nil, false
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	ip := net.ParseIP(host)
	return u, host != "localhost" && !strings.HasSuffix(host, ".localhost") && !ip.IsLoopback() && !ip.IsUnspecified()
}

func (s *Server) pairingHealthy(ctx context.Context, base string, embedded bool) bool {
	id, err := s.db.LibraryID(ctx)
	if err != nil || id == "" {
		return false
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v1/health", nil)
	if err != nil {
		return false
	}
	client := &http.Client{
		Timeout:       4 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport:     &http.Transport{DisableKeepAlives: true},
	}
	if s.pairingTransport != nil {
		client.Transport = s.pairingTransport
	} else if embedded {
		client.Transport = s.remoteAccess.EmbeddedTransport()
		if client.Transport == nil {
			return false
		}
	}
	defer client.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var health struct {
		OK        bool   `json:"ok"`
		LibraryID string `json:"library_id"`
	}
	return resp.StatusCode == http.StatusOK && json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&health) == nil &&
		health.OK && health.LibraryID == id
}
