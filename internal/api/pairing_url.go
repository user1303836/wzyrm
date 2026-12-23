package api

import (
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptrace"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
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
		if base := s.localLANURL(); base != "" && s.pairingHealth(ctx, base, model.TailscaleStatus{}) == "" && base == s.localLANURL() {
			return base, "lan", nil
		}
		return "", "", &pairingProblem{"lan", "lan_unavailable", "Connect this computer to your home Wi-Fi and allow local network access, then try again.", "retry"}
	}

	ts := s.probeTailscale(ctx, true)
	if base := tailscaleOrigin(ts); base != "" {
		issue := s.pairingHealth(ctx, base, ts)
		if issue == "" {
			return base, "tailscale", nil
		}
		ts.Issue = issue
	}
	// Older clients omit the method. Never infer a destination from request headers.
	if method == "" {
		base := strings.TrimRight(strings.TrimSpace(s.cfg.Server.BaseURL), "/")
		if _, ok := pairingOrigin(base); ok && s.pairingHealth(ctx, base, model.TailscaleStatus{}) == "" {
			return base, "configured", nil
		}
		if s.lan.enabled.Load() {
			return s.pairingEndpoint(ctx, "lan")
		}
	}
	return "", "", tailscaleProblem(ts)
}

func tailscaleProblem(ts model.TailscaleStatus) *pairingProblem {
	switch ts.Issue {
	case "https_disabled":
		return &pairingProblem{"tailscale", "tailscale_https_disabled", "Turn on MagicDNS and HTTPS Certificates in Tailscale’s DNS settings, then try again.", "enable_https"}
	case "starting":
		return &pairingProblem{"tailscale", "tailscale_starting", "Tailscale is still connecting. If this takes a while, check your internet connection and any other VPN.", "wait"}
	case "cert_pending":
		return &pairingProblem{"tailscale", "tailscale_cert_pending", "Waiting for a secure connection. Tailscale may still be getting the first certificate.", "wait"}
	case "cert_failed":
		return &pairingProblem{"tailscale", "tailscale_unavailable", "Couldn’t verify the secure connection to this library. Check the Tailscale device name and certificate, then try again.", "retry"}
	case "network":
		return &pairingProblem{"tailscale", "tailscale_network", "Tailscale is having trouble connecting. Check your internet connection and whether another VPN is blocking Tailscale.", "retry"}
	case "probe_failed":
		return &pairingProblem{"tailscale", "tailscale_network", "This computer couldn’t reach the library’s Tailscale address. Check Tailscale and any other VPN, then try again.", "retry"}
	case "listener_failed":
		return &pairingProblem{"tailscale", "tailscale_unavailable", "Couldn’t start private access. Restart wzyrm on the computer with your library, then try again.", "retry"}
	}
	if !ts.Connected {
		return &pairingProblem{"tailscale", "tailscale_disconnected", "Sign in to Tailscale on this computer and your other device.", "connect_tailscale"}
	}
	if !ts.EmbeddedActive && (!ts.ServeActive || ts.Mode == "serve" && strings.HasPrefix(ts.ServeURL, "http://")) {
		return &pairingProblem{"tailscale", "tailscale_serve_disabled", "Turn on private access to reach this library through Tailscale.", "enable_serve"}
	}
	return &pairingProblem{"tailscale", "tailscale_unavailable", "Couldn’t confirm this address opens your library. Check that Tailscale points to this copy of wzyrm, then try again.", "retry"}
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

func (s *Server) pairingHealth(ctx context.Context, base string, ts model.TailscaleStatus) string {
	id, err := s.db.LibraryID(ctx)
	if err != nil || id == "" {
		return "unavailable"
	}
	var handshaking atomic.Bool
	if ts.Connected {
		ctx = httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
			TLSHandshakeStart: func() { handshaking.Store(true) },
			TLSHandshakeDone: func(_ tls.ConnectionState, err error) {
				if err == nil {
					handshaking.Store(false)
				}
			},
		})
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/v1/health", nil)
	if err != nil {
		return "unavailable"
	}
	client := &http.Client{
		Timeout:       4 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport:     s.pairingTransport,
	}
	if client.Transport == nil {
		tr := s.remoteAccess.PairingTransport(ts)
		if tr == nil {
			return "unavailable"
		}
		client.Transport = tr
	}
	defer client.CloseIdleConnections()
	resp, err := client.Do(req)
	if err != nil {
		if handshaking.Load() {
			if errors.Is(err, context.DeadlineExceeded) {
				return "cert_pending"
			}
			return "cert_failed"
		}
		if ts.Issue == "network" {
			return "network"
		}
		return "probe_failed"
	}
	defer resp.Body.Close()
	var health struct {
		OK        bool   `json:"ok"`
		LibraryID string `json:"library_id"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&health) != nil ||
		!health.OK || health.LibraryID != id {
		return "unavailable"
	}
	return ""
}
