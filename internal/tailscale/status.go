package tailscale

import (
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

const cliProbeTimeout = 2 * time.Second

// FindCLI locates the local `tailscale` executable, checking PATH and standard OS locations
// (important on macOS when launched from a GUI/Tauri app whose PATH omits Homebrew/usr/local).
func FindCLI() (string, bool) {
	if p, err := exec.LookPath("tailscale"); err == nil && p != "" {
		return p, true
	}

	var candidates []string
	switch runtime.GOOS {
	case "darwin":
		candidates = []string{
			"/usr/local/bin/tailscale",
			"/opt/homebrew/bin/tailscale",
			"/Applications/Tailscale.app/Contents/MacOS/Tailscale",
		}
	case "linux":
		candidates = []string{
			"/usr/bin/tailscale",
			"/usr/local/bin/tailscale",
		}
	case "windows":
		candidates = []string{
			`C:\Program Files\Tailscale\tailscale.exe`,
			`C:\Program Files (x86)\Tailscale\tailscale.exe`,
		}
	}

	for _, c := range candidates {
		if st, err := os.Stat(c); err == nil && !st.IsDir() {
			return c, true
		}
	}
	return "", false
}

// ProbeCLI runs `tailscale status --json` and `tailscale serve status --json` with short timeouts.
// It never fails if the CLI is missing, disconnected, or unreachable.
func ProbeCLI(ctx context.Context, mode, listenAddr string) model.TailscaleStatus {
	normMode := strings.ToLower(strings.TrimSpace(mode))
	if normMode == "" {
		normMode = "serve"
	}

	st := model.TailscaleStatus{
		Mode: normMode,
	}

	cliPath, ok := FindCLI()
	if !ok {
		return st
	}
	st.Installed = true

	// 1. Probe `tailscale status --json`
	sctx, cancel := context.WithTimeout(ctx, cliProbeTimeout)
	out, err := exec.CommandContext(sctx, cliPath, "status", "--json").Output()
	cancel()
	if err != nil || len(out) == 0 {
		return st
	}

	connected, dnsName, tailnetName, err := ParseStatusJSON(out)
	if err != nil {
		return st
	}
	st.Connected = connected
	st.DNSName = dnsName
	st.TailnetName = tailnetName

	if !st.Connected {
		return st
	}

	// 2. Probe `tailscale serve status --json`
	vctx, vcancel := context.WithTimeout(ctx, cliProbeTimeout)
	serveOut, err := exec.CommandContext(vctx, cliPath, "serve", "status", "--json").Output()
	vcancel()
	if err != nil || len(serveOut) == 0 {
		return st
	}

	routes, err := parseServeStatus(serveOut, listenAddr)
	if err == nil && routes.hub != "" {
		st.ServeActive = true
		st.ServeVerified = true
		st.ServeURL = routes.hub
		st.FunnelActive = routes.funnel
		st.ShareURL = &routes.shares
	}
	return st
}

// EnableServe configures `tailscale serve --bg http://<target>` for the given listen address.
func EnableServe(ctx context.Context, listenAddr string) (string, error) {
	cliPath, ok := FindCLI()
	if !ok {
		return "", fmt.Errorf("tailscale CLI not found")
	}
	target := NormalizeServeTarget(listenAddr)
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, cliPath, "serve", "--bg", target)
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// DisableServe turns off Tailscale Serve HTTPS proxying cleanly.
func DisableServe(ctx context.Context) (string, error) {
	cliPath, ok := FindCLI()
	if !ok {
		return "", fmt.Errorf("tailscale CLI not found")
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	out, err := exec.CommandContext(cctx, cliPath, "serve", "--https=443", "off").CombinedOutput()
	if err == nil {
		return strings.TrimSpace(string(out)), nil
	}
	rctx, rcancel := context.WithTimeout(ctx, 15*time.Second)
	defer rcancel()
	resetOut, resetErr := exec.CommandContext(rctx, cliPath, "serve", "reset").CombinedOutput()
	if resetErr == nil {
		return strings.TrimSpace(string(resetOut)), nil
	}
	combined := strings.TrimSpace(string(out))
	if r := strings.TrimSpace(string(resetOut)); r != "" {
		if combined != "" {
			combined += "\n"
		}
		combined += r
	}
	return combined, resetErr
}

var tailscaleConsentURLRe = regexp.MustCompile(`https://login\.tailscale\.com/[^\s"'<>)]+`)

// ParseConsentURL extracts a Tailscale admin/consent URL from CLI output when HTTPS/Serve requires tailnet approval.
func ParseConsentURL(output string) string {
	m := tailscaleConsentURLRe.FindString(output)
	if m == "" {
		return ""
	}
	return strings.TrimRight(m, ".,;!")
}

// NormalizeServeTarget turns a listen address like "127.0.0.1:7433" or ":7433"
// into an explicit loopback HTTP URL like "http://127.0.0.1:7433".
func NormalizeServeTarget(listenAddr string) string {
	addr := strings.TrimSpace(listenAddr)
	if addr == "" {
		return "http://127.0.0.1:7433"
	}
	if strings.HasPrefix(addr, "http://") || strings.HasPrefix(addr, "https://") {
		return strings.TrimRight(addr, "/")
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return "http://127.0.0.1:7433"
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return fmt.Sprintf("http://%s", net.JoinHostPort(host, port))
}

type cliStatusPayload struct {
	BackendState   string `json:"BackendState"`
	MagicDNSSuffix string `json:"MagicDNSSuffix"`
	Self           *struct {
		DNSName  string `json:"DNSName"`
		HostName string `json:"HostName"`
		Online   bool   `json:"Online"`
	} `json:"Self"`
	CurrentTailnet *struct {
		Name           string `json:"Name"`
		MagicDNSSuffix string `json:"MagicDNSSuffix"`
	} `json:"CurrentTailnet"`
}

// ParseStatusJSON parses output of `tailscale status --json`.
func ParseStatusJSON(raw []byte) (connected bool, dnsName, tailnetName string, err error) {
	var p cliStatusPayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return false, "", "", err
	}
	connected = strings.EqualFold(p.BackendState, "Running")
	if p.Self != nil {
		dnsName = strings.TrimSuffix(strings.TrimSpace(p.Self.DNSName), ".")
	}
	if p.CurrentTailnet != nil && strings.TrimSpace(p.CurrentTailnet.Name) != "" {
		tailnetName = strings.TrimSpace(p.CurrentTailnet.Name)
	} else if p.CurrentTailnet != nil && strings.TrimSpace(p.CurrentTailnet.MagicDNSSuffix) != "" {
		tailnetName = strings.TrimSpace(p.CurrentTailnet.MagicDNSSuffix)
	} else {
		tailnetName = strings.TrimSpace(p.MagicDNSSuffix)
	}
	return connected, dnsName, tailnetName, nil
}

type cliServeTCP struct {
	HTTPS bool `json:"HTTPS"`
	HTTP  bool `json:"HTTP"`
}

type cliServeHandler struct {
	Proxy string `json:"Proxy"`
}

type cliServeWeb struct {
	Handlers map[string]*cliServeHandler `json:"Handlers"`
}

type cliServePayload struct {
	AllowFunnel map[string]bool             `json:"AllowFunnel"`
	TCP         map[string]*cliServeTCP     `json:"TCP"`
	Web         map[string]*cliServeWeb     `json:"Web"`
	Foreground  map[string]*cliServePayload `json:"Foreground"`
}

// ParseServeStatusJSON parses output of `tailscale serve status --json` and detects whether
// any active HTTPS/HTTP serve handler proxies to listenAddr's port.
func ParseServeStatusJSON(raw []byte, listenAddr string) (serveActive bool, serveURL string, err error) {
	routes, err := parseServeStatus(raw, listenAddr)
	return routes.hub != "", routes.hub, err
}

type serveRoutes struct {
	hub, shares string
	funnel      bool
}

func parseServeStatus(raw []byte, listenAddr string) (serveRoutes, error) {
	var routes serveRoutes
	if strings.TrimSpace(string(raw)) == "" {
		return routes, nil
	}
	var p cliServePayload
	if err := json.Unmarshal(raw, &p); err != nil {
		return routes, err
	}

	configs := []*cliServePayload{&p}
	keys := make([]string, 0, len(p.Foreground))
	for k := range p.Foreground {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if fg := p.Foreground[k]; fg != nil {
			configs = append(configs, fg)
		}
	}
	allowed := make(map[string]bool)
	for _, cfg := range configs {
		for hp, on := range cfg.AllowFunnel {
			if on {
				allowed[hp] = true
			}
		}
	}
	best := -1
	for _, cfg := range configs {
		if routes.hub == "" {
			routes.hub, _ = findServeMatch(cfg, extractPort(listenAddr))
		}
		for hp, web := range cfg.Web {
			if web == nil || !servesShares(web, listenAddr) {
				continue
			}
			origin, https, _ := buildServeURL(hp, "/", cfg.TCP)
			public := https && allowed[hp]
			priority := 0
			if public {
				priority = 2
			} else if https {
				priority = 1
			}
			if priority > best || priority == best && origin < routes.shares {
				routes.shares, routes.funnel, best = origin, public, priority
			}
		}
	}
	return routes, nil
}

// A more specific /s handler overrides the root proxy on the same host and port.
func servesShares(web *cliServeWeb, listenAddr string) bool {
	target, err := url.Parse(NormalizeServeTarget(listenAddr))
	if err != nil {
		return false
	}
	for _, mount := range []string{"/s/", "/s", "/", ""} {
		handler, ok := web.Handlers[mount]
		if !ok {
			continue
		}
		if handler == nil {
			return false
		}
		raw := strings.TrimSpace(handler.Proxy)
		if raw == target.Port() {
			raw = "127.0.0.1:" + raw
		}
		if !strings.Contains(raw, "://") {
			raw = "http://" + raw
		}
		proxy, err := url.Parse(raw)
		if err != nil || proxy.Port() != target.Port() || proxy.Scheme != target.Scheme ||
			strings.TrimSuffix(proxy.Path, "/") != strings.TrimSuffix(mount, "/") {
			return false
		}
		host, listen := proxy.Hostname(), target.Hostname()
		return host == listen || host == "localhost" && net.ParseIP(listen).IsLoopback() ||
			listen == "localhost" && net.ParseIP(host).IsLoopback()
	}
	return false
}

func findServeMatch(p *cliServePayload, targetPort string) (string, bool) {
	if p == nil || len(p.Web) == 0 {
		return "", false
	}

	type candidate struct {
		url      string
		isHTTPS  bool
		isRoot   bool
		isStd443 bool
	}
	var matches []candidate

	webKeys := make([]string, 0, len(p.Web))
	for hp := range p.Web {
		webKeys = append(webKeys, hp)
	}
	sort.Strings(webKeys)

	for _, hp := range webKeys {
		webCfg := p.Web[hp]
		if webCfg == nil || len(webCfg.Handlers) == 0 {
			continue
		}
		mounts := make([]string, 0, len(webCfg.Handlers))
		for m := range webCfg.Handlers {
			mounts = append(mounts, m)
		}
		sort.Strings(mounts)

		for _, mount := range mounts {
			h := webCfg.Handlers[mount]
			if h == nil || !proxyMatchesPort(h.Proxy, targetPort) {
				continue
			}
			u, isHTTPS, port := buildServeURL(hp, mount, p.TCP)
			matches = append(matches, candidate{
				url:      u,
				isHTTPS:  isHTTPS,
				isRoot:   mount == "" || mount == "/",
				isStd443: port == "443",
			})
		}
	}

	if len(matches) == 0 {
		return "", false
	}
	sort.SliceStable(matches, func(i, j int) bool {
		if matches[i].isHTTPS != matches[j].isHTTPS {
			return matches[i].isHTTPS
		}
		if matches[i].isStd443 != matches[j].isStd443 {
			return matches[i].isStd443
		}
		if matches[i].isRoot != matches[j].isRoot {
			return matches[i].isRoot
		}
		return matches[i].url < matches[j].url
	})
	return matches[0].url, true
}

func extractPort(listenAddr string) string {
	addr := strings.TrimSpace(listenAddr)
	if addr == "" {
		return "7433"
	}
	if strings.HasPrefix(addr, "http://") || strings.HasPrefix(addr, "https://") {
		if u, err := url.Parse(addr); err == nil && u.Port() != "" {
			return u.Port()
		}
	}
	if _, port, err := net.SplitHostPort(addr); err == nil && port != "" {
		return port
	}
	return "7433"
}

func proxyMatchesPort(proxy, targetPort string) bool {
	p := strings.TrimRight(strings.TrimSpace(proxy), "/")
	if p == "" || targetPort == "" {
		return false
	}
	if p == targetPort {
		return true
	}
	if strings.HasPrefix(p, "http://") || strings.HasPrefix(p, "https://") {
		if u, err := url.Parse(p); err == nil {
			if u.Port() == targetPort {
				return true
			}
		}
	}
	if _, port, err := net.SplitHostPort(p); err == nil && port == targetPort {
		return true
	}
	return strings.HasSuffix(p, ":"+targetPort)
}

func buildServeURL(hostPort, mount string, tcp map[string]*cliServeTCP) (string, bool, string) {
	host, port, err := net.SplitHostPort(hostPort)
	if err != nil {
		host = hostPort
		port = "443"
	}
	host = strings.TrimSuffix(host, ".")

	isHTTPS := port == "443"
	if tcpCfg := tcp[port]; tcpCfg != nil {
		if tcpCfg.HTTPS {
			isHTTPS = true
		} else if tcpCfg.HTTP {
			isHTTPS = false
		}
	}

	scheme := "http"
	if isHTTPS {
		scheme = "https"
	}

	var base string
	if (scheme == "https" && port == "443") || (scheme == "http" && port == "80") {
		base = fmt.Sprintf("%s://%s", scheme, host)
	} else {
		base = fmt.Sprintf("%s://%s:%s", scheme, host, port)
	}

	cleanMount := strings.TrimSpace(mount)
	if cleanMount != "" && cleanMount != "/" {
		if !strings.HasPrefix(cleanMount, "/") {
			cleanMount = "/" + cleanMount
		}
		base += strings.TrimRight(cleanMount, "/")
	}
	return base, isHTTPS, port
}
