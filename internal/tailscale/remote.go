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
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tsnet"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/model"
)

// RemoteAccessManager runs optional embedded tsnet as a secondary listener alongside
// the primary loopback HTTP listener so 127.0.0.1:7433 never blocks or stops.
type RemoteAccessManager struct {
	cfg *config.Config

	mu             sync.Mutex
	handler        http.Handler
	active         bool
	listenerReady  bool
	listenerFailed bool
	scheme         string
	tsSrv          *tsnet.Server
	lc             *local.Client
	ln             net.Listener
	httpSrv        *http.Server
	cancel         context.CancelFunc
	done           chan struct{}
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

// PairingTransport dials the node's own IP without consulting host DNS.
// The request URL still supplies Host, SNI and the certificate identity.
func (m *RemoteAccessManager) PairingTransport(st model.TailscaleStatus) *http.Transport {
	dial := new(net.Dialer).DialContext
	if st.EmbeddedActive {
		if m == nil {
			return nil
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.tsSrv == nil || !m.listenerReady || m.scheme != "https" {
			return nil
		}
		dial = m.tsSrv.Dial
	}
	return &http.Transport{
		DisableKeepAlives: true,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			if st.SelfIP != "" {
				_, port, err := net.SplitHostPort(addr)
				if err != nil {
					return nil, err
				}
				addr = net.JoinHostPort(st.SelfIP, port)
			}
			return dial(ctx, network, addr)
		},
	}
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
	m.listenerFailed = false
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
		st, err := lc.StatusWithoutPeers(stCtx)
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

	defer func() {
		m.mu.Lock()
		defer m.mu.Unlock()
		if m.tsSrv == s {
			m.listenerReady = false
			m.listenerFailed = true
		}
	}()

	ln, scheme, err := bindTSNet(ctx, s, lc)
	if err != nil {
		if ctx.Err() == nil {
			log.Printf("tsnet: listen failed: %v", err)
		}
		return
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
	m.listenerFailed = false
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
	ready, failed, scheme := m.listenerReady, m.listenerFailed, m.scheme
	m.mu.Unlock()

	if active && lc != nil {
		tctx, cancel := context.WithTimeout(ctx, cliProbeTimeout)
		defer cancel()
		node, err := lc.StatusWithoutPeers(tctx)
		if err != nil {
			node = nil
		}
		return embeddedStatus(node, ready, failed, scheme)
	}
	return ProbeCLI(ctx, m.cfg.Tailscale.Mode, m.cfg.Server.Listen)
}

func embeddedStatus(node *ipnstate.Status, ready, failed bool, scheme string) model.TailscaleStatus {
	st := model.TailscaleStatus{Mode: "tsnet", Installed: true, EmbeddedActive: true}
	if node == nil {
		st.Issue = "network"
		return st
	}
	applyNodeStatus(&st, node, node.CurrentTailnet != nil)
	switch {
	case !st.Connected:
		if st.Issue == "" && st.AuthURL == "" && node.BackendState != "Stopped" {
			st.Issue = "starting"
		}
	case failed:
		st.Issue = "listener_failed"
	case scheme == "http" && ready && st.DNSName != "":
		st.ServeActive, st.ServeVerified = true, true
		st.ServeURL = "http://" + st.DNSName
		st.Issue = "https_disabled"
	case st.Issue == "https_disabled" || st.Issue == "cert_failed":
		return st
	case !ready || scheme != "https" || node.CurrentTailnet == nil || st.DNSName == "":
		if st.Issue == "" {
			st.Issue = "starting"
		}
	default:
		st.ServeActive, st.ServeVerified = true, true
		st.ServeURL = "https://" + st.DNSName
	}
	return st
}
