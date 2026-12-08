package tailscale

import (
	"context"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strings"

	"tailscale.com/tsnet"

	"github.com/user1303836/wzyrm/internal/api"
	"github.com/user1303836/wzyrm/internal/config"
)

type Transport struct {
	Listener   net.Listener
	Resolver   api.IdentityResolver
	PublicHint string
	CloseFn    func() error
}

// Listen creates the network listener according to cfg.Tailscale.Mode ("serve", "tsnet", or "none").
func Listen(ctx context.Context, cfg *config.Config) (*Transport, error) {
	mode := strings.ToLower(strings.TrimSpace(cfg.Tailscale.Mode))
	switch mode {
	case "tsnet":
		return listenTSNet(ctx, cfg)
	case "serve", "":
		ln, err := net.Listen("tcp", cfg.Server.Listen)
		if err != nil {
			return nil, fmt.Errorf("listen %s: %w", cfg.Server.Listen, err)
		}
		hint := fmt.Sprintf("http://%s (pair with: tailscale serve --bg http://%s)", cfg.Server.Listen, cfg.Server.Listen)
		return &Transport{
			Listener:   ln,
			PublicHint: hint,
			CloseFn:    ln.Close,
		}, nil
	case "none":
		ln, err := net.Listen("tcp", cfg.Server.Listen)
		if err != nil {
			return nil, fmt.Errorf("listen %s: %w", cfg.Server.Listen, err)
		}
		return &Transport{
			Listener:   ln,
			PublicHint: fmt.Sprintf("http://%s (plain LAN / reverse proxy mode)", cfg.Server.Listen),
			CloseFn:    ln.Close,
		}, nil
	default:
		return nil, fmt.Errorf("unknown tailscale mode %q (expected serve, tsnet, or none)", mode)
	}
}

func listenTSNet(ctx context.Context, cfg *config.Config) (*Transport, error) {
	if err := os.MkdirAll(cfg.Tailscale.StateDir, 0o700); err != nil {
		return nil, fmt.Errorf("mkdir tsnet state dir: %w", err)
	}

	s := &tsnet.Server{
		Hostname:   cfg.Tailscale.Hostname,
		Dir:        cfg.Tailscale.StateDir,
		ControlURL: cfg.Tailscale.ControlURL, // empty = Tailscale SaaS; set URL for self-hosted Headscale
		AuthKey:    cfg.Tailscale.AuthKey,
	}

	lc, err := s.LocalClient()
	if err != nil {
		_ = s.Close()
		return nil, fmt.Errorf("tsnet local client: %w", err)
	}

	// Prefer HTTPS (:443) when MagicDNS HTTPS certs are enabled; fall back to HTTP (:80) cleanly
	var ln net.Listener
	scheme := "https"
	ln, err = s.ListenTLS("tcp", ":443")
	if err != nil {
		log.Printf("tsnet: TLS :443 unavailable (%v), falling back to HTTP :80", err)
		scheme = "http"
		ln, err = s.Listen("tcp", ":80")
		if err != nil {
			_ = s.Close()
			return nil, fmt.Errorf("tsnet listen: %w", err)
		}
	}

	resolver := func(r *http.Request) (string, bool) {
		who, err := lc.WhoIs(r.Context(), r.RemoteAddr)
		if err != nil || who == nil {
			return "", false
		}
		if who.UserProfile != nil && who.UserProfile.LoginName != "" {
			return who.UserProfile.LoginName, true
		}
		if who.Node != nil && who.Node.ComputedName != "" {
			return who.Node.ComputedName, true
		}
		return "tailnet-peer", true
	}

	hint := fmt.Sprintf("%s://%s (embedded tsnet", scheme, cfg.Tailscale.Hostname)
	if cfg.Tailscale.ControlURL != "" {
		hint += ", headscale=" + cfg.Tailscale.ControlURL
	}
	hint += ")"

	return &Transport{
		Listener:   ln,
		Resolver:   resolver,
		PublicHint: hint,
		CloseFn: func() error {
			_ = ln.Close()
			return s.Close()
		},
	}, nil
}
