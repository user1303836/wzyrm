package tailscale

import (
	"context"
	"errors"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"tailscale.com/client/local"
	"tailscale.com/tsnet"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/model"
)

// RemoteAccessManager runs optional embedded tsnet as a secondary listener alongside
// the primary loopback HTTP listener so 127.0.0.1:7433 never blocks or stops.
type RemoteAccessManager struct {
	cfg *config.Config

	mu            sync.Mutex
	handler       http.Handler
	active        bool
	listenerReady bool
	scheme        string
	tsSrv         *tsnet.Server
	lc            *local.Client
	ln            net.Listener
	httpSrv       *http.Server
	cancel        context.CancelFunc
	done          chan struct{}
}

func NewRemoteAccessManager(cfg *config.Config) *RemoteAccessManager {
	return &RemoteAccessManager{cfg: cfg}
}

func (m *RemoteAccessManager) SetHandler(h http.Handler) {
	m.mu.Lock()
	m.handler = h
	m.mu.Unlock()
}

func (m *RemoteAccessManager) IsEmbeddedActive() bool {
	if m == nil {
		return false
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.active
}

// EmbeddedTransport resolves the hub inside tsnet even without a system Tailscale installation.
func (m *RemoteAccessManager) EmbeddedTransport() http.RoundTripper {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.tsSrv == nil || !m.listenerReady {
		return nil
	}
	return m.tsSrv.HTTPClient().Transport
}

// DiscoverEmbeddedPeerHubs discovers online wzyrm hubs via the embedded tsnet client when active.
func (m *RemoteAccessManager) DiscoverEmbeddedPeerHubs(ctx context.Context, selfLibraryID string) []PeerHub {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	active := m.active
	lc := m.lc
	tsSrv := m.tsSrv
	ready := m.listenerReady
	m.mu.Unlock()
	if !active || lc == nil || tsSrv == nil || !ready {
		return nil
	}
	tctx, cancel := context.WithTimeout(ctx, cliProbeTimeout)
	st, err := lc.Status(tctx)
	cancel()
	if err != nil || st == nil || !strings.EqualFold(st.BackendState, "Running") {
		return nil
	}
	var selfDNS string
	if st.Self != nil {
		selfDNS = normalizePeerDNS(st.Self.DNSName)
	}
	seen := make(map[string]struct{}, len(st.Peer))
	var peers []PeerInfo
	for _, entry := range st.Peer {
		if entry == nil || !entry.Online {
			continue
		}
		dns := normalizePeerDNS(entry.DNSName)
		if !isValidPeerDNSName(dns) || dns == selfDNS {
			continue
		}
		if _, dup := seen[dns]; dup {
			continue
		}
		seen[dns] = struct{}{}
		ips := make([]string, 0, len(entry.TailscaleIPs))
		for _, ip := range entry.TailscaleIPs {
			ips = append(ips, ip.String())
		}
		peers = append(peers, PeerInfo{
			HostName:     strings.TrimSpace(entry.HostName),
			DNSName:      dns,
			TailscaleIPs: ips,
			Online:       entry.Online,
			Active:       entry.Active,
			OS:           strings.TrimSpace(entry.OS),
		})
	}
	if len(peers) == 0 {
		return nil
	}
	peers = sortAndCapPeers(peers)
	client := &http.Client{
		Timeout:       peerProbeTimeout,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		Transport:     tsSrv.HTTPClient().Transport,
	}
	return ProbePeersForHubs(ctx, peers, selfLibraryID, client)
}

func (m *RemoteAccessManager) Resolver() func(r *http.Request) (string, bool) {
	return func(r *http.Request) (string, bool) {
		if m == nil {
			return "", false
		}
		m.mu.Lock()
		lc := m.lc
		m.mu.Unlock()
		if lc == nil {
			return "", false
		}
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
}

func (m *RemoteAccessManager) StartTSNet(ctx context.Context) error {
	m.mu.Lock()
	if m.active {
		m.mu.Unlock()
		return nil
	}
	if err := os.MkdirAll(m.cfg.Tailscale.StateDir, 0o700); err != nil {
		m.mu.Unlock()
		return fmt.Errorf("mkdir tsnet state dir: %w", err)
	}
	hostname := strings.TrimSpace(m.cfg.Tailscale.Hostname)
	if hostname == "" {
		hostname = "wzyrm"
	}
	s := &tsnet.Server{
		Hostname:   hostname,
		Dir:        m.cfg.Tailscale.StateDir,
		ControlURL: m.cfg.Tailscale.ControlURL,
		AuthKey:    m.cfg.Tailscale.AuthKey,
	}
	if err := s.Start(); err != nil {
		m.mu.Unlock()
		return fmt.Errorf("start tsnet: %w", err)
	}
	lc, err := s.LocalClient()
	if err != nil {
		_ = s.Close()
		m.mu.Unlock()
		return fmt.Errorf("tsnet local client: %w", err)
	}

	runCtx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	m.active = true
	m.listenerReady = false
	m.scheme = ""
	m.tsSrv = s
	m.lc = lc
	m.cancel = cancel
	m.done = done
	m.mu.Unlock()

	go m.serveLoop(runCtx, s, lc, done)

	// Wait briefly so initial NeedsLogin AuthURL or Running state is ready for immediate UI display.
	waitCtx, wcancel := context.WithTimeout(ctx, 2500*time.Millisecond)
	defer wcancel()
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	for {
		stCtx, scancel := context.WithTimeout(waitCtx, 500*time.Millisecond)
		st, err := lc.Status(stCtx)
		scancel()
		if err == nil && st != nil {
			if strings.TrimSpace(st.AuthURL) != "" || strings.EqualFold(st.BackendState, "Running") {
				break
			}
		}
		select {
		case <-waitCtx.Done():
			return nil
		case <-ticker.C:
		}
	}
	return nil
}

func (m *RemoteAccessManager) serveLoop(ctx context.Context, s *tsnet.Server, lc *local.Client, done chan struct{}) {
	defer close(done)

	// Wait until tsnet reaches Running before binding :443/:80 so StartTSNet never hangs in NeedsLogin.
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	for {
		stCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		st, err := lc.Status(stCtx)
		cancel()
		if err == nil && st != nil && strings.EqualFold(st.BackendState, "Running") {
			break
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}

	scheme := "https"
	ln, err := s.ListenTLS("tcp", ":443")
	if err != nil {
		log.Printf("tsnet: TLS :443 unavailable (%v), falling back to HTTP :80", err)
		scheme = "http"
		ln, err = s.Listen("tcp", ":80")
		if err != nil {
			log.Printf("tsnet: listen failed: %v", err)
			return
		}
	}

	m.mu.Lock()
	if ctx.Err() != nil || m.tsSrv != s {
		m.mu.Unlock()
		_ = ln.Close()
		return
	}
	handler := m.handler
	if handler == nil {
		handler = http.NotFoundHandler()
	}
	httpSrv := &http.Server{
		Handler:           handler,
		ReadHeaderTimeout: 15 * time.Second,
	}
	m.ln = ln
	m.httpSrv = httpSrv
	m.scheme = scheme
	m.listenerReady = true
	m.mu.Unlock()

	if err := httpSrv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) && ctx.Err() == nil {
		log.Printf("tsnet: http serve stopped: %v", err)
	}
}

func (m *RemoteAccessManager) StopTSNet() error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	if !m.active {
		m.mu.Unlock()
		return nil
	}
	cancel := m.cancel
	httpSrv := m.httpSrv
	ln := m.ln
	tsSrv := m.tsSrv
	done := m.done

	m.active = false
	m.listenerReady = false
	m.scheme = ""
	m.tsSrv = nil
	m.lc = nil
	m.ln = nil
	m.httpSrv = nil
	m.cancel = nil
	m.done = nil
	m.mu.Unlock()

	if cancel != nil {
		cancel()
	}
	if httpSrv != nil {
		shutCtx, scancel := context.WithTimeout(context.Background(), 2*time.Second)
		_ = httpSrv.Shutdown(shutCtx)
		scancel()
	}
	if ln != nil {
		_ = ln.Close()
	}
	var closeErr error
	if tsSrv != nil {
		closeErr = tsSrv.Close()
	}
	if done != nil {
		select {
		case <-done:
		case <-time.After(3 * time.Second):
		}
	}
	return closeErr
}

func (m *RemoteAccessManager) Status(ctx context.Context) model.TailscaleStatus {
	if m == nil {
		return model.TailscaleStatus{}
	}
	m.mu.Lock()
	active := m.active
	lc := m.lc
	ready := m.listenerReady
	scheme := m.scheme
	m.mu.Unlock()

	if active && lc != nil {
		st := model.TailscaleStatus{
			Mode:           "tsnet",
			Installed:      true,
			EmbeddedActive: true,
		}
		tctx, cancel := context.WithTimeout(ctx, cliProbeTimeout)
		tsSt, err := lc.Status(tctx)
		cancel()
		if err != nil || tsSt == nil {
			return st
		}
		st.Connected = strings.EqualFold(tsSt.BackendState, "Running")
		if tsSt.Self != nil {
			st.DNSName = strings.TrimSuffix(strings.TrimSpace(tsSt.Self.DNSName), ".")
		}
		if tsSt.CurrentTailnet != nil && strings.TrimSpace(tsSt.CurrentTailnet.Name) != "" {
			st.TailnetName = strings.TrimSpace(tsSt.CurrentTailnet.Name)
		} else if tsSt.CurrentTailnet != nil && strings.TrimSpace(tsSt.CurrentTailnet.MagicDNSSuffix) != "" {
			st.TailnetName = strings.TrimSpace(tsSt.CurrentTailnet.MagicDNSSuffix)
		} else {
			st.TailnetName = strings.TrimSpace(tsSt.MagicDNSSuffix)
		}
		if !st.Connected {
			st.AuthURL = strings.TrimSpace(tsSt.AuthURL)
		}
		if st.Connected && ready {
			host := st.DNSName
			if host == "" {
				host = strings.TrimSpace(m.cfg.Tailscale.Hostname)
			}
			if host != "" && scheme != "" {
				st.ServeActive = true
				st.ServeVerified = true
				st.ServeURL = fmt.Sprintf("%s://%s", scheme, host)
			}
		}
		return st
	}

	return ProbeCLI(ctx, m.cfg.Tailscale.Mode, m.cfg.Server.Listen)
}
