package tailscale

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	MaxPeerProbes        = 32
	peerProbeTimeout     = 900 * time.Millisecond
	peerProbeConcurrency = 8
)

type PeerInfo struct {
	HostName     string
	DNSName      string
	TailscaleIPs []string
	Online       bool
	Active       bool
	OS           string
}

type PeerHub struct {
	Name        string
	Host        string
	IP          string
	Port        int
	URL         string
	LibraryID   string
	Role        string
	PairEnabled bool
}

// IsTailscaleIP reports whether ip falls within Tailscale's CGNAT (100.64.0.0/10)
// or Tailscale ULA IPv6 (fd7a:115c:a1e0::/48) ranges.
func IsTailscaleIP(ip net.IP) bool {
	if ip == nil {
		return false
	}
	if ip4 := ip.To4(); ip4 != nil {
		return ip4[0] == 100 && ip4[1] >= 64 && ip4[1] <= 127
	}
	ip16 := ip.To16()
	return len(ip16) == net.IPv6len &&
		ip16[0] == 0xfd && ip16[1] == 0x7a &&
		ip16[2] == 0x11 && ip16[3] == 0x5c &&
		ip16[4] == 0xa1 && ip16[5] == 0xe0
}

// IsTailscaleRemoteAddr reports whether a network address string is a Tailscale IP.
func IsTailscaleRemoteAddr(remoteAddr string) bool {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		host = remoteAddr
	}
	ip := net.ParseIP(strings.Trim(strings.TrimSpace(host), "[]"))
	return IsTailscaleIP(ip)
}

type cliPeerEntry struct {
	HostName     string   `json:"HostName"`
	DNSName      string   `json:"DNSName"`
	TailscaleIPs []string `json:"TailscaleIPs"`
	Online       bool     `json:"Online"`
	Active       bool     `json:"Active"`
	OS           string   `json:"OS"`
}

type cliStatusWithPeers struct {
	BackendState string `json:"BackendState"`
	Self         *struct {
		DNSName      string   `json:"DNSName"`
		HostName     string   `json:"HostName"`
		TailscaleIPs []string `json:"TailscaleIPs"`
		Online       bool     `json:"Online"`
	} `json:"Self"`
	Peer map[string]*cliPeerEntry `json:"Peer"`
}

func isValidPeerDNSName(host string) bool {
	if host == "" || len(host) > 253 || net.ParseIP(host) != nil {
		return false
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return false
	}
	if strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") || strings.Contains(host, "..") || !strings.Contains(host, ".") {
		return false
	}
	for _, label := range strings.Split(host, ".") {
		if len(label) == 0 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
			return false
		}
		for _, r := range label {
			if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
				continue
			}
			return false
		}
	}
	return true
}

func sortAndCapPeers(peers []PeerInfo) []PeerInfo {
	sort.Slice(peers, func(i, j int) bool {
		if peers[i].Active != peers[j].Active {
			return peers[i].Active
		}
		return peers[i].DNSName < peers[j].DNSName
	})
	if len(peers) > MaxPeerProbes {
		peers = peers[:MaxPeerProbes]
	}
	return peers
}

func normalizePeerDNS(raw string) string {
	return strings.ToLower(strings.TrimSuffix(strings.TrimSpace(raw), "."))
}

// ParsePeersJSON extracts online Tailscale peers with valid MagicDNS names from `tailscale status --json`.
func ParsePeersJSON(raw []byte) (connected bool, selfDNS string, peers []PeerInfo, err error) {
	var p cliStatusWithPeers
	if err := json.Unmarshal(raw, &p); err != nil {
		return false, "", nil, err
	}
	connected = strings.EqualFold(p.BackendState, "Running")
	if !connected {
		return false, "", nil, nil
	}
	if p.Self != nil {
		selfDNS = normalizePeerDNS(p.Self.DNSName)
	}
	seen := make(map[string]struct{}, len(p.Peer))
	for _, entry := range p.Peer {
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
		peers = append(peers, PeerInfo{
			HostName:     strings.TrimSpace(entry.HostName),
			DNSName:      dns,
			TailscaleIPs: entry.TailscaleIPs,
			Online:       entry.Online,
			Active:       entry.Active,
			OS:           strings.TrimSpace(entry.OS),
		})
	}
	peers = sortAndCapPeers(peers)
	return true, selfDNS, peers, nil
}

// DiscoverPeerHubs queries local `tailscale status --json` and probes online peers in parallel for wzyrm hubs.
func DiscoverPeerHubs(ctx context.Context, selfLibraryID string, client *http.Client) []PeerHub {
	cliPath, ok := FindCLI()
	if !ok {
		return nil
	}
	sctx, cancel := context.WithTimeout(ctx, cliProbeTimeout)
	out, err := exec.CommandContext(sctx, cliPath, "status", "--json").Output()
	cancel()
	if err != nil || len(out) == 0 {
		return nil
	}
	connected, _, peers, err := ParsePeersJSON(out)
	if err != nil || !connected || len(peers) == 0 {
		return nil
	}
	return ProbePeersForHubs(ctx, peers, selfLibraryID, client)
}

func firstPeerIP(ips []string) string {
	for _, raw := range ips {
		ip := net.ParseIP(strings.TrimSpace(raw))
		if ip != nil && ip.To4() != nil {
			return ip.String()
		}
	}
	for _, raw := range ips {
		if ip := net.ParseIP(strings.TrimSpace(raw)); ip != nil {
			return ip.String()
		}
	}
	return ""
}

// ProbePeersForHubs checks `https://<dnsName>/api/v1/health` concurrently across bounded Tailscale peers.
func ProbePeersForHubs(ctx context.Context, peers []PeerInfo, selfLibraryID string, client *http.Client) []PeerHub {
	if len(peers) == 0 {
		return nil
	}
	if len(peers) > MaxPeerProbes {
		peers = peers[:MaxPeerProbes]
	}
	if client == nil {
		client = &http.Client{
			Timeout:       peerProbeTimeout,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
			Transport:     &http.Transport{DisableKeepAlives: true},
		}
		defer client.CloseIdleConnections()
	}

	sem := make(chan struct{}, peerProbeConcurrency)
	var (
		mu   sync.Mutex
		wg   sync.WaitGroup
		hubs []PeerHub
	)

	for _, peer := range peers {
		dns := normalizePeerDNS(peer.DNSName)
		if !peer.Online || !isValidPeerDNSName(dns) {
			continue
		}
		wg.Add(1)
		go func(p PeerInfo, host string) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-ctx.Done():
				return
			}
			hub, ok := probeSinglePeer(ctx, client, p, host, selfLibraryID)
			if !ok {
				return
			}
			mu.Lock()
			hubs = append(hubs, hub)
			mu.Unlock()
		}(peer, dns)
	}
	wg.Wait()

	sort.Slice(hubs, func(i, j int) bool {
		if hubs[i].Name != hubs[j].Name {
			return hubs[i].Name < hubs[j].Name
		}
		return hubs[i].URL < hubs[j].URL
	})
	return hubs
}

func probeSinglePeer(ctx context.Context, client *http.Client, peer PeerInfo, host, selfLibraryID string) (PeerHub, bool) {
	pctx, cancel := context.WithTimeout(ctx, peerProbeTimeout)
	defer cancel()

	baseURL := "https://" + host
	req, err := http.NewRequestWithContext(pctx, http.MethodGet, baseURL+"/api/v1/health", nil)
	if err != nil {
		return PeerHub{}, false
	}
	resp, err := client.Do(req)
	if err != nil {
		return PeerHub{}, false
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return PeerHub{}, false
	}
	var health struct {
		OK         bool   `json:"ok"`
		Service    string `json:"service"`
		Version    string `json:"version"`
		LibraryID  string `json:"library_id"`
		ServerRole string `json:"server_role"`
		HubName    string `json:"hub_name"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&health); err != nil {
		return PeerHub{}, false
	}
	if !health.OK {
		return PeerHub{}, false
	}
	if health.Service != "" && health.Service != "wzyrm" {
		return PeerHub{}, false
	}
	libID := strings.TrimSpace(health.LibraryID)
	if libID == "" || strings.TrimSpace(health.Version) == "" {
		return PeerHub{}, false
	}
	if selfLibraryID != "" && libID == selfLibraryID {
		return PeerHub{}, false
	}

	name := strings.TrimSpace(health.HubName)
	if name == "" {
		name = strings.TrimSpace(peer.HostName)
	}
	if name == "" {
		if label, _, ok := strings.Cut(host, "."); ok && label != "" {
			name = label
		} else {
			name = host
		}
	}
	role := strings.TrimSpace(health.ServerRole)
	if role == "" {
		role = "desktop"
	}

	return PeerHub{
		Name:        name,
		Host:        host,
		IP:          firstPeerIP(peer.TailscaleIPs),
		Port:        443,
		URL:         baseURL,
		LibraryID:   libID,
		Role:        role,
		PairEnabled: true,
	}, true
}
