package api

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httptrace"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/user1303836/wzyrm/internal/discovery"
	"github.com/user1303836/wzyrm/internal/model"
)

type pairingRoundTrip func(*http.Request) (*http.Response, error)

func (f pairingRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func serveHealth(t *testing.T, h http.Handler, origin string) http.RoundTripper {
	t.Helper()
	return pairingRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != origin+"/api/v1/health" || r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" {
			t.Fatalf("unexpected pairing probe: %s", r.URL)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec.Result(), nil
	})
}

func TestPairingMethodReadiness(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	const base = "https://studio.example.ts.net"
	ready := model.TailscaleStatus{Connected: true, ServeActive: true, ServeURL: base, DNSName: "studio.example.ts.net"}
	probe := ready
	s.SetTailscaleProbe(func(context.Context) model.TailscaleStatus { return probe })
	s.pairingTransport = serveHealth(t, h, base)
	s.cfg.Server.BaseURL = "http://127.0.0.1:7433"
	create := func(body string, status int, code string) {
		t.Helper()
		rec := doReq(h, "POST", "/api/v1/pairing", strings.NewReader(body), map[string]string{"X-Forwarded-Host": "localhost", "Tailscale-User-Login": "owner"})
		if rec.Code != status {
			t.Fatalf("create %s = %d, want %d", body, rec.Code, status)
		}
		var result map[string]any
		if err := json.Unmarshal(rec.Body.Bytes(), &result); err != nil {
			t.Fatal(err)
		}
		if status == 201 {
			if result["method"] != "tailscale" || result["state"] != "waiting" || result["pair_url"] != base+"/pair?p="+result["pair_token"].(string) {
				t.Fatal("unexpected Tailscale pairing URL or state")
			}
			return
		}
		if result["id"] != nil || result["pair_token"] != nil || result["pair_url"] != nil {
			t.Fatal("issued pairing credentials on failure")
		}
		if code != "" && (result["error"] != code || result["action"] == nil || result["message"] == nil) {
			t.Fatalf("expected %q with recovery action, got %v", code, result)
		}
	}
	create(`{"method":"lan"}`, 409, "lan_disabled")
	create(`{"method":"tailscale"}`, 201, "")
	create(`{}`, 201, "")
	create(`null`, 400, "")
	create(`{"method":null}`, 400, "")
	create(`{"method":""}`, 400, "")
	create(`{"method":"wifi"}`, 400, "")
	create(`{"method":"lan"}{}`, 400, "")
	create(`{`, 400, "")
	probe.Connected = false
	create(`{"method":"tailscale"}`, 409, "tailscale_disconnected")
	create("", 409, "tailscale_disconnected")
	probe = ready
	probe.ServeActive = false
	create(`{"method":"tailscale"}`, 409, "tailscale_serve_disabled")
	for _, bad := range []string{"http://studio.example.ts.net", "https://127.0.0.1", "https://[::1]", "https://localhost", "https://other.example.ts.net", base + "/other", base + "?foo", "https://user@studio.example.ts.net"} {
		probe = ready
		probe.ServeURL = bad
		create(`{"method":"tailscale"}`, 409, "tailscale_unavailable")
	}
	probe = ready
	other, _ := newTestServer(t)
	s.pairingTransport = serveHealth(t, other.Handler(), base)
	create(`{"method":"tailscale"}`, 409, "tailscale_unavailable")
	s.pairingTransport = serveHealth(t, http.RedirectHandler("https://wrong.example", 302), base)
	create(`{"method":"tailscale"}`, 409, "tailscale_unavailable")
	s.pairingTransport = serveHealth(t, http.NotFoundHandler(), base)
	create(`{"method":"tailscale"}`, 409, "tailscale_unavailable")
}

func TestPairingHTTPSHealth(t *testing.T) {
	s, _ := newTestServer(t)
	probe := model.TailscaleStatus{
		Connected: true, ServeActive: true, DNSName: "example.com", ServeURL: "https://example.com",
	}
	s.SetTailscaleProbe(func(context.Context) model.TailscaleStatus { return probe })
	h := s.Handler()
	tls := httptest.NewTLSServer(h)
	defer tls.Close()
	// Route a system Serve probe to the fixture's IP, preserving the DNS
	// identity (example.com) and the nonstandard HTTPS port.
	ip, port, err := net.SplitHostPort(tls.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	probe.SelfIP = ip
	probe.ServeURL += ":" + port
	tr := s.remoteAccess.PairingTransport(probe)
	tr.TLSClientConfig = tls.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	s.pairingTransport = tr
	create := func() *httptest.ResponseRecorder {
		return doReq(h, "POST", "/api/v1/pairing", strings.NewReader(`{"method":"tailscale"}`), nil)
	}
	if rec := create(); rec.Code != 201 || !strings.Contains(rec.Body.String(), probe.ServeURL+"/pair?p=") {
		t.Fatalf("HTTPS check did not reach this library: %d", rec.Code)
	}
	probe.DNSName = "invalid.example.net"
	probe.ServeURL = "https://" + probe.DNSName + ":" + port
	if rec := create(); rec.Code != 409 || !strings.Contains(rec.Body.String(), "tailscale_unavailable") {
		t.Fatal("certificate hostname mismatch must block pairing")
	}
}

func TestCopiedPairingIDMustMatchBeforeRequest(t *testing.T) {
	s, database := newTestServer(t)
	token, sess, err := database.CreatePairingSession(t.Context(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	for _, id := range []string{"other", sess.ID} {
		body, _ := json.Marshal(map[string]string{"id": id, "pair_token": token})
		rec := doReqRemote(h, "POST", "/api/v1/pairing/request", "192.168.2.5:4000", body, nil)
		got, err := database.GetPairingSession(t.Context(), sess.ID)
		if err != nil || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("missing session or cache policy", err)
		}
		if id == sess.ID {
			if rec.Code != 200 || got.Status != "requested" || got.State() != "waiting" {
				t.Fatal("matching link did not prompt for approval")
			}
		} else if rec.Code != 404 || got.Status != "waiting" {
			t.Fatal("mismatched ID affected pairing")
		}
	}
}

func TestNetworkBindsNeverTrustAnonymousPeers(t *testing.T) {
	s, database := newTestServer(t)
	s.cfg.Tailscale.Mode = "none"
	s.resolver = func(*http.Request) (string, bool) { return "trusted", true }
	_, _, err := database.UpdateUserPrefs(t.Context(), map[string]any{"require_device_pairing": false}, "local-owner")
	if err != nil {
		t.Fatal(err)
	}
	h := s.Handler()
	token := createTokenForTest(t, h, "limited", []string{"channels:read"})
	for _, listen := range []string{"0.0.0.0:7433", ":7433", "[::]:7433", "192.168.0.2:7433", "127.0.0.1:7433"} {
		s.cfg.Server.Listen = listen
		s.lan.enabled.Store(isLoopbackAddr(listen))
		for _, peer := range []string{"192.168.0.35:5555", "100.64.0.7:1111", "[fd00::f]:4000", "203.0.113.1:80", "127.0.0.1:9031"} {
			headers := map[string]string{"Tailscale-User-Login": "spoofed", "X-Forwarded-For": "127.0.0.1"}
			for _, path := range []string{"items", "status", "channels", "bootstrap", "events", "devices", "uploads", "tokens"} {
				rec := doReqRemote(h, "GET", "/api/v1/"+path, peer, nil, headers)
				if rec.Code != 401 || !strings.Contains(rec.Body.String(), "pairing_required") {
					t.Fatalf("listen %s peer %s path %s: %d %s", listen, peer, path, rec.Code, rec.Body)
				}
			}
			for _, path := range []string{"/share-target", "/api/v1/items", "/api/v1/pairing", "/api/v1/discovery/config"} {
				if rec := doReqRemote(h, "POST", path, peer, []byte("{}"), headers); rec.Code != 401 {
					t.Fatalf("unpaired write to %s: %d", path, rec.Code)
				}
			}
		}
		if rec := doReq(h, "GET", "/api/v1/channels", nil, nil); rec.Code != 200 {
			t.Fatal("lost local owner")
		}
		req := httptest.NewRequest("GET", "/api/v1/status", nil)
		req.RemoteAddr = "127.0.0.1:5001"
		req.Host = "127.0.0.1:7433"
		lanAddr := &net.TCPAddr{IP: net.IPv4(192, 168, 0, 2), Port: 7433}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey, lanAddr)))
		if rec.Code != 401 {
			t.Fatal("non-loopback socket received local owner access")
		}
		header := map[string]string{"Authorization": "Bearer " + token}
		if rec := doReqRemote(h, "GET", "/api/v1/channels", "192.168.0.35:5555", nil, header); rec.Code != 200 {
			t.Fatal("read token rejected")
		}
		if rec := doReqRemote(h, "POST", "/api/v1/items", "192.168.0.35:5555", nil, header); rec.Code != 403 {
			t.Fatal("read token allowed to write")
		}
	}
}

func TestLANListenerToggleAndRestore(t *testing.T) {
	ip := discovery.LocalLANIP()
	if !net.ParseIP(ip).IsPrivate() {
		t.Skip("no private IPv4 interface")
	}
	s, database := newTestServer(t)
	s.cfg.Tailscale.Mode = "none"
	s.SetTailscaleProbe(func(context.Context) model.TailscaleStatus {
		return model.TailscaleStatus{Connected: true, ServeActive: true, ServeURL: "https://studio.example.ts.net"}
	})
	h := s.Handler()
	loop := httptest.NewServer(h)
	defer loop.Close()
	s.cfg.Server.Listen = loop.Listener.Addr().String()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	s.SetDiscoveryService(discovery.NewService(false, s.LANAnnouncement))
	s.StartLAN(ctx, loop.Listener.Addr())
	if s.localLANURL() != "" || s.discovery.Enabled() {
		t.Fatal("a new desktop was already advertising")
	}
	setEnabled := func(h http.Handler, enabled bool) {
		t.Helper()
		body, _ := json.Marshal(map[string]bool{"enabled": enabled})
		rec := doReqRemote(h, "POST", "/api/v1/discovery/config", "127.0.0.1:4111", body, nil)
		if rec.Code != 200 {
			t.Fatal(rec.Code, rec.Body)
		}
	}
	_, port, _ := net.SplitHostPort(s.cfg.Server.Listen)
	base := "http://" + net.JoinHostPort(ip, port)
	blocked, err := net.Listen("tcp4", net.JoinHostPort(ip, port))
	if err != nil {
		t.Fatal(err)
	}
	defer blocked.Close()
	setEnabled(h, true)
	if s.localLANURL() != "" || s.discovery.Enabled() {
		t.Fatal("advertised an occupied address")
	}
	rec := doReq(h, "POST", "/api/v1/pairing", strings.NewReader(`{"method":"lan"}`), nil)
	if rec.Code != 409 || !strings.Contains(rec.Body.String(), "lan_unavailable") || strings.Contains(rec.Body.String(), "pair_token") {
		t.Fatal("issued a code while the LAN listener was unavailable")
	}
	_ = blocked.Close()
	s.refreshLAN()
	if s.localLANURL() != base || !s.discovery.Enabled() || s.LANAnnouncement().IP != ip {
		t.Fatalf("listener and mDNS announcement disagree, got %s", s.localLANURL())
	}
	rec = doReq(h, "GET", "/api/v1/discovery/config", nil, nil)
	if rec.Code != 200 || !strings.Contains(rec.Body.String(), base) || !strings.Contains(rec.Body.String(), `"lan_discovery_enabled":true`) {
		t.Fatal("persisted Wi-Fi status did not reflect the bound socket")
	}
	client := &http.Client{Transport: &http.Transport{}, Timeout: 3 * time.Second}
	defer client.CloseIdleConnections()
	check := func(base, path string, want int) {
		t.Helper()
		resp, err := client.Get(base + "/api/v1/" + path)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != want || (want == 401 && !strings.Contains(string(body), "pairing_required")) {
			t.Fatalf("%s = %d, want %d", path, resp.StatusCode, want)
		}
	}
	for _, path := range []string{"items", "status", "channels"} {
		check(base, path, 401)
		check(loop.URL, path, 200)
	}
	var prev string
	for range 2 {
		rec := doReq(h, "POST", "/api/v1/pairing", strings.NewReader(`{"method":"lan"}`), nil)
		var created struct {
			PairURL string `json:"pair_url"`
			Method  string `json:"method"`
		}
		if rec.Code != 201 || json.Unmarshal(rec.Body.Bytes(), &created) != nil || created.Method != "lan" {
			t.Fatalf("LAN pairing failed (%d)", rec.Code)
		}
		u, err := url.Parse(created.PairURL)
		if err != nil || u.Scheme+"://"+u.Host != base || u.Path != "/pair" || u.Query().Get("p") == "" || created.PairURL == prev {
			t.Fatal("wrong or stale LAN pairing link")
		}
		prev = created.PairURL
	}
	cancel()
	for deadline := time.Now().Add(2 * time.Second); s.localLANURL() != "" && time.Now().Before(deadline); {
		time.Sleep(5 * time.Millisecond)
	}
	restored := NewServer(s.cfg, database, s.store, s.bus, s.media, s.unfurl, s.plugins, nil)
	restored.StartLAN(t.Context(), loop.Listener.Addr())
	if restored.localLANURL() != base {
		t.Fatal("LAN preference was not restored")
	}
	check(base, "items", 401)
	admin := createTokenForTest(t, restored.Handler(), "hub", []string{"*"})
	headers := http.Header{"Authorization": {"Bearer " + admin}}
	ctx, stop := context.WithTimeout(t.Context(), 4*time.Second)
	defer stop()
	socket, _, err := websocket.Dial(ctx, "ws://"+net.JoinHostPort(ip, port)+"/api/v1/events", &websocket.DialOptions{HTTPClient: client, HTTPHeader: headers})
	if err != nil {
		t.Fatal(err)
	}
	defer socket.CloseNow()
	req, err := http.NewRequestWithContext(ctx, "POST", base+"/api/v1/discovery/config", strings.NewReader(`{"enabled":false}`))
	if err != nil {
		t.Fatal(err)
	}
	req.Header = headers
	response, err := client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	var disabled struct {
		OK bool `json:"ok"`
	}
	if response.StatusCode != 200 || json.NewDecoder(response.Body).Decode(&disabled) != nil || !disabled.OK {
		t.Fatal("disabling Wi-Fi interrupted the response")
	}
	for {
		if _, _, err := socket.Read(ctx); err != nil {
			if ctx.Err() != nil {
				t.Fatal("Wi-Fi WebSocket was still open after disabling")
			}
			break
		}
	}
	if restored.localLANURL() != "" || restored.savedLANPreference(t.Context()) {
		t.Fatal("LAN stayed enabled after disabling")
	}
	check(loop.URL, "channels", 200)
	if resp, err := client.Get(base + "/api/v1/health"); err == nil {
		resp.Body.Close()
		t.Fatal("Wi-Fi listener stayed reachable")
	}
}

func TestDiscoverNearbyMergesLANAndTailscaleHubs(t *testing.T) {
	s, database := newTestServer(t)
	selfID, _ := database.LibraryID(t.Context())
	s.discoveryScanFn = func(ctx context.Context, self string) []discovery.DiscoveredHub {
		return []discovery.DiscoveredHub{
			{
				Name:        "Mac mini",
				Host:        "mac-mini.local",
				IP:          "192.168.1.40",
				Port:        7433,
				URL:         "http://192.168.1.40:7433",
				LibraryID:   "lib-both",
				Role:        "desktop",
				PairEnabled: true,
				Transport:   "lan",
			},
			{
				Name:        "Studio NAS",
				Host:        "studio-nas.local",
				IP:          "192.168.1.50",
				Port:        7433,
				URL:         "http://192.168.1.50:7433",
				LibraryID:   "lib-lan-only",
				Role:        "nas",
				PairEnabled: true,
				Transport:   "lan",
			},
			{
				Name:      "Self Hub",
				URL:       "http://192.168.1.99:7433",
				LibraryID: selfID,
				Transport: "lan",
			},
		}
	}
	s.tailscaleDiscoverFn = func(ctx context.Context, self string) []discovery.DiscoveredHub {
		return []discovery.DiscoveredHub{
			{
				Name:         "Jeremy's Mac mini",
				Host:         "jeremys-mac-mini.tail6fb64f.ts.net",
				IP:           "100.64.0.10",
				Port:         443,
				URL:          "https://jeremys-mac-mini.tail6fb64f.ts.net",
				LibraryID:    "lib-both",
				Role:         "desktop",
				PairEnabled:  true,
				Transport:    "tailscale",
				TailscaleURL: "https://jeremys-mac-mini.tail6fb64f.ts.net",
			},
			{
				Name:         "Self Tailscale",
				Host:         "self.tail6fb64f.ts.net",
				URL:          "https://self.tail6fb64f.ts.net",
				LibraryID:    selfID,
				Transport:    "tailscale",
				TailscaleURL: "https://self.tail6fb64f.ts.net",
			},
		}
	}

	rec := doReq(s.Handler(), http.MethodGet, "/api/v1/discovery/nearby", nil, nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /discovery/nearby = %d %s", rec.Code, rec.Body.String())
	}
	var resp struct {
		Hubs []discovery.DiscoveredHub `json:"hubs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Hubs) != 2 {
		t.Fatalf("expected 2 deduplicated hubs (self excluded, dual-transport merged), got %d: %+v", len(resp.Hubs), resp.Hubs)
	}
	byID := map[string]discovery.DiscoveredHub{}
	for _, h := range resp.Hubs {
		byID[h.LibraryID] = h
	}
	both := byID["lib-both"]
	if both.Transport != "tailscale" || both.URL != "https://jeremys-mac-mini.tail6fb64f.ts.net" || both.TailscaleURL != "https://jeremys-mac-mini.tail6fb64f.ts.net" {
		t.Fatalf("dual-transport hub should prefer Tailscale, got %+v", both)
	}
	lanOnly := byID["lib-lan-only"]
	if lanOnly.Transport != "lan" || lanOnly.URL != "http://192.168.1.50:7433" {
		t.Fatalf("LAN-only hub unexpected: %+v", lanOnly)
	}
}

func TestTailscalePairingRequestAuthBoundaries(t *testing.T) {
	s, _ := newTestServer(t)
	tsStatus := model.TailscaleStatus{
		Mode:        "serve",
		Installed:   true,
		Connected:   true,
		DNSName:     "mini.tail6fb64f.ts.net",
		ServeActive: true,
		ServeURL:    "https://mini.tail6fb64f.ts.net",
	}
	s.SetTailscaleProbe(func(context.Context) model.TailscaleStatus { return tsStatus })
	s.SetTailscaleCacheTTL(0)
	h := s.Handler()
	sub := s.bus.Subscribe(nil, 32)
	defer s.bus.Unsubscribe(sub)

	payload := []byte(`{"device_name":"Work MacBook","device_kind":"desktop","device_platform":"macOS"}`)

	// 1. Spoofed Tailscale-User-Login from non-loopback IPs MUST ALWAYS return 403!
	for _, untrusted := range []string{"203.0.113.5:50001", "192.168.1.45:50002", "100.64.0.8:50003"} {
		for _, ep := range []string{"/api/v1/pairing/nearby-request", "/api/v1/pairing/tailscale-request"} {
			rec := doReqRemote(h, http.MethodPost, ep, untrusted, payload, map[string]string{
				"Content-Type":         "application/json",
				"Tailscale-User-Login": "attacker@example.com",
				"X-Forwarded-For":      "100.64.0.8",
			})
			if rec.Code != http.StatusForbidden {
				t.Fatalf("spoofed header from %s on %s = %d, want 403", untrusted, ep, rec.Code)
			}
		}
	}

	// 2. Spoofed Tailscale-User-Login from loopback with public X-Forwarded-For MUST return 403!
	if rec := doReqRemote(h, http.MethodPost, "/api/v1/pairing/nearby-request", "127.0.0.1:50004", payload, map[string]string{
		"Content-Type":         "application/json",
		"Tailscale-User-Login": "attacker@example.com",
		"X-Forwarded-For":      "203.0.113.99",
	}); rec.Code != http.StatusForbidden {
		t.Fatalf("public X-Forwarded-For with Tailscale-User-Login = %d, want 403", rec.Code)
	}

	// 3. Genuine loopback Tailscale Serve request succeeds even with LAN discovery OFF!
	serveRec := doReqRemote(h, http.MethodPost, "/api/v1/pairing/nearby-request", "127.0.0.1:50005", payload, map[string]string{
		"Content-Type":         "application/json",
		"Tailscale-User-Login": "jeremy@example.com",
		"X-Forwarded-For":      "100.64.0.12",
		"X-Forwarded-Proto":    "https",
	})
	if serveRec.Code != http.StatusOK {
		t.Fatalf("genuine tailscale serve nearby-request = %d %s, want 200", serveRec.Code, serveRec.Body.String())
	}
	select {
	case ev := <-sub.C:
		p := ev.Payload.(map[string]any)
		if ev.Type != "pairing.requested" || p["transport"] != "tailscale" || p["tailscale_user"] != "jeremy@example.com" {
			t.Fatalf("unexpected WS event: %+v", ev)
		}
	case <-time.After(200 * time.Millisecond):
		t.Fatal("missing pairing.requested WS event")
	}

	// 4. Genuine direct Tailscale CGNAT & ULA peers succeed when Tailscale is enabled.
	for _, peer := range []string{"100.64.0.20:51001", "[fd7a:115c:a1e0::42]:51002"} {
		rec := doReqRemote(h, http.MethodPost, "/api/v1/pairing/tailscale-request", peer, payload, map[string]string{
			"Content-Type": "application/json",
		})
		if rec.Code != http.StatusOK {
			t.Fatalf("tailscale peer %s = %d %s, want 200", peer, rec.Code, rec.Body.String())
		}
	}

	// 5. Genuine tsnet WhoIs resolver succeeds when embedded tsnet is active.
	tsStatus = model.TailscaleStatus{
		Mode:           "tsnet",
		Installed:      true,
		Connected:      true,
		EmbeddedActive: true,
		ServeActive:    true,
		ServeURL:       "https://wzyrm.tail6fb64f.ts.net",
	}
	s.resolver = func(r *http.Request) (string, bool) { return "tsnet-user@example.com", true }
	tsnetRec := doReqRemote(h, http.MethodPost, "/api/v1/pairing/tailscale-request", "100.64.0.77:51003", payload, map[string]string{
		"Content-Type": "application/json",
	})
	if tsnetRec.Code != http.StatusOK {
		t.Fatalf("tsnet resolver request = %d %s, want 200", tsnetRec.Code, tsnetRec.Body.String())
	}

	// 6. Tailscale disabled MUST reject ALL Tailscale routes with 403!
	tsStatus = model.TailscaleStatus{Mode: "serve", Installed: true, Connected: false, ServeActive: false}
	for _, tc := range []struct {
		remote  string
		headers map[string]string
	}{
		{"127.0.0.1:52001", map[string]string{"Content-Type": "application/json", "Tailscale-User-Login": "jeremy@example.com"}},
		{"100.64.0.20:52002", map[string]string{"Content-Type": "application/json"}},
		{"[fd7a:115c:a1e0::42]:52003", map[string]string{"Content-Type": "application/json"}},
	} {
		rec := doReqRemote(h, http.MethodPost, "/api/v1/pairing/nearby-request", tc.remote, payload, tc.headers)
		if rec.Code != http.StatusForbidden {
			t.Fatalf("Tailscale disabled remote=%s = %d, want 403", tc.remote, rec.Code)
		}
	}

	// 7. /tailscale-request rejects LAN-only peer even when LAN discovery is ON!
	s.lan.enabled.Store(true)
	if rec := doReqRemote(h, http.MethodPost, "/api/v1/pairing/tailscale-request", "192.168.1.50:52004", payload, map[string]string{
		"Content-Type": "application/json",
	}); rec.Code != http.StatusForbidden {
		t.Fatalf("LAN peer on /tailscale-request = %d, want 403", rec.Code)
	}
}

func TestLANToTailscaleURLUpgradeOnlyPostApproval(t *testing.T) {
	s, _ := newTestServer(t)
	s.lan.enabled.Store(true)
	const tsURL = "https://mini.tail6fb64f.ts.net"
	s.SetTailscaleProbe(func(context.Context) model.TailscaleStatus {
		return model.TailscaleStatus{
			Mode:        "serve",
			Installed:   true,
			Connected:   true,
			DNSName:     "mini.tail6fb64f.ts.net",
			ServeActive: true,
			ServeURL:    tsURL,
		}
	})
	h := s.Handler()

	// Health must NEVER leak tailscale_url.
	healthRec := doReqRemote(h, http.MethodGet, "/api/v1/health", "192.168.1.60:40001", nil, nil)
	if strings.Contains(healthRec.Body.String(), "tailscale_url") || strings.Contains(healthRec.Body.String(), tsURL) {
		t.Fatalf("/health leaked tailscale_url: %s", healthRec.Body.String())
	}

	// LAN nearby-request must NOT leak tailscale_url before approval.
	reqRec := doReqRemote(h, http.MethodPost, "/api/v1/pairing/nearby-request", "192.168.1.60:40002",
		[]byte(`{"device_name":"Laptop","device_kind":"desktop","device_platform":"macOS"}`),
		map[string]string{"Content-Type": "application/json"},
	)
	if reqRec.Code != http.StatusOK {
		t.Fatalf("nearby-request = %d %s", reqRec.Code, reqRec.Body.String())
	}
	if strings.Contains(reqRec.Body.String(), "tailscale_url") || strings.Contains(reqRec.Body.String(), tsURL) {
		t.Fatalf("nearby-request leaked tailscale_url pre-approval: %s", reqRec.Body.String())
	}
	var started struct {
		ID        string `json:"id"`
		PairToken string `json:"pair_token"`
	}
	_ = json.Unmarshal(reqRec.Body.Bytes(), &started)

	// Poll BEFORE approval must NOT include tailscale_url.
	pollBefore := doReqRemote(h, http.MethodGet, "/api/v1/pairing/poll?id="+started.ID+"&pair_token="+started.PairToken, "192.168.1.60:40003", nil, nil)
	if pollBefore.Code != http.StatusOK || strings.Contains(pollBefore.Body.String(), "tailscale_url") {
		t.Fatalf("poll before approval leaked tailscale_url: %d %s", pollBefore.Code, pollBefore.Body.String())
	}

	// Owner approves -> poll & claim now include verified tailscale_url!
	if appRec := doReq(h, http.MethodPost, "/api/v1/pairing/"+started.ID+"/approve", nil, nil); appRec.Code != http.StatusOK {
		t.Fatalf("approve = %d %s", appRec.Code, appRec.Body.String())
	}
	pollAfter := doReqRemote(h, http.MethodGet, "/api/v1/pairing/poll?id="+started.ID+"&pair_token="+started.PairToken, "192.168.1.60:40004", nil, nil)
	var pollResp struct {
		Status       string `json:"status"`
		TailscaleURL string `json:"tailscale_url"`
	}
	_ = json.Unmarshal(pollAfter.Body.Bytes(), &pollResp)
	if pollResp.Status != "approved" || pollResp.TailscaleURL != tsURL {
		t.Fatalf("poll after approval missing tailscale_url: %+v", pollResp)
	}

	claimBody, _ := json.Marshal(map[string]string{"id": started.ID, "pair_token": started.PairToken})
	claimRec := doReqRemote(h, http.MethodPost, "/api/v1/pairing/claim", "192.168.1.60:40005", claimBody, map[string]string{"Content-Type": "application/json"})
	var claimResp struct {
		SessionToken string `json:"session_token"`
		TailscaleURL string `json:"tailscale_url"`
	}
	_ = json.Unmarshal(claimRec.Body.Bytes(), &claimResp)
	if claimRec.Code != http.StatusOK || claimResp.SessionToken == "" || claimResp.TailscaleURL != tsURL {
		t.Fatalf("claim missing tailscale_url: %d %+v", claimRec.Code, claimResp)
	}
}

func TestSixDigitCodePairingHTTPAndRateLimits(t *testing.T) {
	s, database := newTestServer(t)
	h := s.Handler()
	sub := s.bus.Subscribe(nil, 32)
	defer s.bus.Unsubscribe(sub)

	// 1. Happy path with explicit approval required + no hijack + code alone never claims.
	origToken, sess, err := database.CreatePairingSession(t.Context(), 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	codeBody, _ := json.Marshal(map[string]string{
		"verify_code":     sess.VerifyCode,
		"device_name":     "Second Mac",
		"device_kind":     "desktop",
		"device_platform": "macOS",
	})
	rec := doReqRemote(h, http.MethodPost, "/api/v1/pairing/request-by-code", "198.51.100.10:41001", codeBody, map[string]string{"Content-Type": "application/json"})
	if rec.Code != http.StatusOK {
		t.Fatalf("request-by-code = %d %s", rec.Code, rec.Body.String())
	}
	var started struct {
		ID         string `json:"id"`
		PairToken  string `json:"pair_token"`
		VerifyCode string `json:"verify_code"`
		Status     string `json:"status"`
	}
	_ = json.Unmarshal(rec.Body.Bytes(), &started)
	if started.ID != sess.ID || started.PairToken == "" || started.PairToken == origToken || started.Status != "requested" {
		t.Fatalf("unexpected request-by-code resp: %+v", started)
	}

	// Second caller cannot hijack already-requested session with same code.
	if hijack := doReqRemote(h, http.MethodPost, "/api/v1/pairing/request-by-code", "198.51.100.11:41002", codeBody, map[string]string{"Content-Type": "application/json"}); hijack.Code != http.StatusNotFound {
		t.Fatalf("hijack request-by-code = %d, want 404", hijack.Code)
	}
	// Claim before approval fails with 409.
	claimBody, _ := json.Marshal(map[string]string{"id": started.ID, "pair_token": started.PairToken})
	if preClaim := doReqRemote(h, http.MethodPost, "/api/v1/pairing/claim", "198.51.100.10:41003", claimBody, map[string]string{"Content-Type": "application/json"}); preClaim.Code != http.StatusConflict {
		t.Fatalf("claim before approval = %d, want 409", preClaim.Code)
	}
	// Approve -> claim succeeds and authenticates!
	if app := doReq(h, http.MethodPost, "/api/v1/pairing/"+started.ID+"/approve", nil, nil); app.Code != http.StatusOK {
		t.Fatalf("approve = %d", app.Code)
	}
	// verify_code alone cannot claim.
	codeAsToken, _ := json.Marshal(map[string]string{"id": started.ID, "pair_token": strings.ReplaceAll(sess.VerifyCode, " ", "")})
	if badClaim := doReqRemote(h, http.MethodPost, "/api/v1/pairing/claim", "198.51.100.10:41004", codeAsToken, map[string]string{"Content-Type": "application/json"}); badClaim.Code != http.StatusNotFound {
		t.Fatalf("claim with verify_code as token = %d, want 404", badClaim.Code)
	}
	claimRec := doReqRemote(h, http.MethodPost, "/api/v1/pairing/claim", "198.51.100.10:41005", claimBody, map[string]string{"Content-Type": "application/json"})
	if claimRec.Code != http.StatusOK {
		t.Fatalf("claim after approval = %d %s", claimRec.Code, claimRec.Body.String())
	}

	// 2. Session invalidation after 5 failed attempts across 5 different IPs.
	_, sess2, err := database.CreatePairingSession(t.Context(), 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	badCode := "000 000"
	if sess2.VerifyCode == badCode {
		badCode = "999 999"
	}
	badBody, _ := json.Marshal(map[string]string{"verify_code": badCode, "device_name": "Brute"})
	for i := 0; i < 5; i++ {
		ip := "198.51.100." + string(rune('2'+i)) + "0:42000"
		if r := doReqRemote(h, http.MethodPost, "/api/v1/pairing/request-by-code", ip, badBody, map[string]string{"Content-Type": "application/json"}); r.Code != http.StatusNotFound {
			t.Fatalf("attempt %d = %d, want 404", i+1, r.Code)
		}
	}
	realBody2, _ := json.Marshal(map[string]string{"verify_code": sess2.VerifyCode, "device_name": "Real"})
	if r := doReqRemote(h, http.MethodPost, "/api/v1/pairing/request-by-code", "198.51.100.99:42006", realBody2, map[string]string{"Content-Type": "application/json"}); r.Code != http.StatusNotFound {
		t.Fatalf("real code after 5 misses should fail (session invalidated), got %d", r.Code)
	}

	// 3. Per-IP rate limit (5 failed attempts -> 429 on 6th attempt even for a brand-new valid session).
	_, sess3, err := database.CreatePairingSession(t.Context(), 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	const attackerIP = "203.0.113.55:43000"
	for i := 0; i < 5; i++ {
		if r := doReqRemote(h, http.MethodPost, "/api/v1/pairing/request-by-code", attackerIP, badBody, map[string]string{"Content-Type": "application/json"}); r.Code != http.StatusNotFound {
			t.Fatalf("attacker attempt %d = %d, want 404", i+1, r.Code)
		}
	}
	_, sess4, err := database.CreatePairingSession(t.Context(), 5*time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	realBody4, _ := json.Marshal(map[string]string{"verify_code": sess4.VerifyCode, "device_name": "Attacker"})
	if r := doReqRemote(h, http.MethodPost, "/api/v1/pairing/request-by-code", attackerIP, realBody4, map[string]string{"Content-Type": "application/json"}); r.Code != http.StatusTooManyRequests {
		t.Fatalf("6th attempt from rate-limited IP = %d, want 429", r.Code)
	}

	// 4. Verify POST /api/v1/pairing/request also supports verify_code fallback cleanly from a fresh IP.
	if r := doReqRemote(h, http.MethodPost, "/api/v1/pairing/request", "198.51.100.77:44000", realBody4, map[string]string{"Content-Type": "application/json"}); r.Code != http.StatusOK {
		t.Fatalf("POST /pairing/request with verify_code = %d %s, want 200", r.Code, r.Body.String())
	}
	_ = sess3
}

func TestTailscaleSecurityAuditRegressions(t *testing.T) {
	t.Run("multi-header X-Forwarded-For bypass rejected on tailscale-request and code rate limit", func(t *testing.T) {
		s, database := newTestServer(t)
		s.cfg.Tailscale.Mode = "serve"
		s.SetTailscaleProbe(func(context.Context) model.TailscaleStatus {
			return model.TailscaleStatus{
				Mode:          "serve",
				Installed:     true,
				Connected:     true,
				DNSName:       "mini.tail6fb64f.ts.net",
				ServeActive:   true,
				ServeVerified: true,
				ServeURL:      "https://mini.tail6fb64f.ts.net",
			}
		})
		s.SetTailscaleCacheTTL(0)
		h := s.Handler()
		payload := []byte(`{"device_name":"Spoofer","device_kind":"desktop","device_platform":"macOS"}`)

		// Spoofed first X-Forwarded-For header + real non-Tailscale second header added by proxy.
		for _, ep := range []string{"/api/v1/pairing/tailscale-request", "/api/v1/pairing/nearby-request"} {
			req := httptest.NewRequest(http.MethodPost, ep, strings.NewReader(string(payload)))
			req.RemoteAddr = "127.0.0.1:53001"
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Tailscale-User-Login", "attacker@example.com")
			req.Header.Set("X-Forwarded-Proto", "https")
			req.Header.Add("X-Forwarded-For", "100.64.0.8")
			req.Header.Add("X-Forwarded-For", "203.0.113.9")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("multi-header XFF on %s = %d, want 403", ep, rec.Code)
			}
		}

		// Rotating spoofed first X-Forwarded-For header cannot bypass 429 code rate limit when proxy appends real peer in second header.
		_, sess, err := database.CreatePairingSession(t.Context(), 5*time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		badCode := "000000"
		if strings.ReplaceAll(sess.VerifyCode, " ", "") == badCode {
			badCode = "999999"
		}
		for i := 0; i < 6; i++ {
			body, _ := json.Marshal(map[string]string{"verify_code": badCode, "device_name": "Attacker"})
			req := httptest.NewRequest(http.MethodPost, "/api/v1/pairing/request-by-code", strings.NewReader(string(body)))
			req.RemoteAddr = "127.0.0.1:53010"
			req.Header.Set("Content-Type", "application/json")
			req.Header.Add("X-Forwarded-For", "100.64.9."+strconv.Itoa(i+1))
			req.Header.Add("X-Forwarded-For", "100.64.0.77")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			want := http.StatusNotFound
			if i == 5 {
				want = http.StatusTooManyRequests
			}
			if rec.Code != want {
				t.Fatalf("multi-header XFF attempt %d = %d, want %d", i+1, rec.Code, want)
			}
		}
	})

	t.Run("mode=none and embedded tsnet-only never trust loopback Serve headers", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			mode   string
			status model.TailscaleStatus
		}{
			{
				name: "mode none",
				mode: "none",
				status: model.TailscaleStatus{
					Mode:          "serve",
					Installed:     true,
					Connected:     true,
					DNSName:       "mini.tail6fb64f.ts.net",
					ServeActive:   true,
					ServeVerified: true,
					ServeURL:      "https://mini.tail6fb64f.ts.net",
				},
			},
			{
				name: "embedded tsnet only",
				mode: "auto",
				status: model.TailscaleStatus{
					Mode:           "tsnet",
					Installed:      true,
					Connected:      true,
					DNSName:        "wzyrm.tail6fb64f.ts.net",
					EmbeddedActive: true,
					ServeActive:    true,
					ServeVerified:  true,
					ServeURL:       "https://wzyrm.tail6fb64f.ts.net",
				},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				s, database := newTestServer(t)
				s.cfg.Tailscale.Mode = tc.mode
				s.SetTailscaleProbe(func(context.Context) model.TailscaleStatus { return tc.status })
				s.SetTailscaleCacheTTL(0)
				h := s.Handler()

				// Loopback Serve headers must be rejected with 403 on tailscale-request.
				rec := doReqRemote(h, http.MethodPost, "/api/v1/pairing/tailscale-request", "127.0.0.1:53100",
					[]byte(`{"device_name":"Spoof","device_kind":"desktop","device_platform":"macOS"}`),
					map[string]string{
						"Content-Type":         "application/json",
						"Tailscale-User-Login": "jeremy@example.com",
						"X-Forwarded-For":      "100.64.0.15",
						"X-Forwarded-Proto":    "https",
					},
				)
				if rec.Code != http.StatusForbidden {
					t.Fatalf("%s loopback Serve headers = %d, want 403", tc.name, rec.Code)
				}

				// Loopback caller rotating X-Forwarded-For must STILL hit 429 on 6th attempt.
				_, sess, err := database.CreatePairingSession(t.Context(), 5*time.Minute)
				if err != nil {
					t.Fatal(err)
				}
				badCode := "111111"
				if strings.ReplaceAll(sess.VerifyCode, " ", "") == badCode {
					badCode = "222222"
				}
				for i := 0; i < 6; i++ {
					body, _ := json.Marshal(map[string]string{"verify_code": badCode, "device_name": "Spoof"})
					r := doReqRemote(h, http.MethodPost, "/api/v1/pairing/request-by-code", "127.0.0.1:53110", body, map[string]string{
						"Content-Type":    "application/json",
						"X-Forwarded-For": "100.64.5." + strconv.Itoa(i+1),
					})
					want := http.StatusNotFound
					if i == 5 {
						want = http.StatusTooManyRequests
					}
					if r.Code != want {
						t.Fatalf("%s attempt %d = %d, want %d", tc.name, i+1, r.Code, want)
					}
				}
			})
		}
	})

	t.Run("direct Tailscale CGNAT rejected on non-Tailscale local interface", func(t *testing.T) {
		s, _ := newTestServer(t)
		s.cfg.Tailscale.Mode = "serve"
		s.SetTailscaleProbe(func(context.Context) model.TailscaleStatus {
			return model.TailscaleStatus{
				Mode:        "serve",
				Installed:   true,
				Connected:   true,
				DNSName:     "mini.tail6fb64f.ts.net",
				ServeActive: true,
				ServeURL:    "https://mini.tail6fb64f.ts.net",
			}
		})
		h := s.Handler()
		payload := `{"device_name":"CGNAT Peer","device_kind":"desktop","device_platform":"macOS"}`

		// Non-Tailscale local socket (LAN IP) -> MUST return 403!
		lanLocal := &net.TCPAddr{IP: net.IPv4(192, 168, 1, 5), Port: 7433}
		for _, ep := range []string{"/api/v1/pairing/tailscale-request", "/api/v1/pairing/nearby-request"} {
			req := httptest.NewRequest(http.MethodPost, ep, strings.NewReader(payload))
			req.RemoteAddr = "100.64.1.9:51234"
			req.Header.Set("Content-Type", "application/json")
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey, lanLocal)))
			if rec.Code != http.StatusForbidden {
				t.Fatalf("CGNAT peer hitting LAN socket on %s = %d, want 403", ep, rec.Code)
			}
		}

		// Tailscale local socket -> accepted!
		tsLocal := &net.TCPAddr{IP: net.IPv4(100, 64, 0, 1), Port: 7433}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/pairing/tailscale-request", strings.NewReader(payload))
		req.RemoteAddr = "100.64.1.9:51235"
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req.WithContext(context.WithValue(req.Context(), http.LocalAddrContextKey, tsLocal)))
		if rec.Code != http.StatusOK {
			t.Fatalf("CGNAT peer hitting Tailscale socket = %d %s, want 200", rec.Code, rec.Body.String())
		}
	})

	t.Run("verifiedTailscaleURL requires non-empty matching DNSName", func(t *testing.T) {
		s, _ := newTestServer(t)
		s.SetTailscaleProbe(func(context.Context) model.TailscaleStatus {
			return model.TailscaleStatus{
				Mode:          "serve",
				Installed:     true,
				Connected:     true,
				DNSName:       "",
				ServeActive:   true,
				ServeVerified: true,
				ServeURL:      "https://mini.tail6fb64f.ts.net",
			}
		})
		if got := s.verifiedTailscaleURL(t.Context()); got != "" {
			t.Fatalf("verifiedTailscaleURL with empty DNSName = %q, want empty", got)
		}
	})

	t.Run("concurrent burst of wrong 6-digit codes respects strict 5-attempt cap under -race", func(t *testing.T) {
		s, database := newTestServer(t)
		h := s.Handler()
		_, sess, err := database.CreatePairingSession(t.Context(), 5*time.Minute)
		if err != nil {
			t.Fatal(err)
		}
		badCode := "123456"
		if strings.ReplaceAll(sess.VerifyCode, " ", "") == badCode {
			badCode = "654321"
		}
		body, _ := json.Marshal(map[string]string{"verify_code": badCode, "device_name": "Burst"})

		const burst = 10
		codes := make([]int, burst)
		start := make(chan struct{})
		var wg sync.WaitGroup
		wg.Add(burst)
		for i := 0; i < burst; i++ {
			go func(idx int) {
				defer wg.Done()
				<-start
				rec := doReqRemote(h, http.MethodPost, "/api/v1/pairing/request-by-code", "203.0.113.88:55000", body, map[string]string{
					"Content-Type": "application/json",
				})
				codes[idx] = rec.Code
			}(i)
		}
		close(start)
		wg.Wait()

		var notFound, tooMany int
		for _, c := range codes {
			switch c {
			case http.StatusNotFound:
				notFound++
			case http.StatusTooManyRequests:
				tooMany++
			default:
				t.Fatalf("unexpected burst status %d (all=%v)", c, codes)
			}
		}
		if notFound != pairingCodeRateLimitMax || tooMany != burst-pairingCodeRateLimitMax {
			t.Fatalf("burst results: 404=%d 429=%d, want 404=%d 429=%d", notFound, tooMany, pairingCodeRateLimitMax, burst-pairingCodeRateLimitMax)
		}

		// Verify expired entries are deleted from rate maps instead of lingering.
		s.pairMu.Lock()
		s.pairCodeRate["stale-ip"] = []time.Time{time.Now().Add(-10 * time.Minute)}
		limited := s.isPairingCodeRateLimitedLocked("stale-ip")
		_, stillPresent := s.pairCodeRate["stale-ip"]
		s.pairMu.Unlock()
		if limited || stillPresent {
			t.Fatalf("stale rate key not pruned: limited=%v stillPresent=%v", limited, stillPresent)
		}
	})

	t.Run("owner GET /pairing/{id} preserves transport metadata while public poll omits it", func(t *testing.T) {
		s, _ := newTestServer(t)
		s.cfg.Tailscale.Mode = "serve"
		s.SetTailscaleProbe(func(context.Context) model.TailscaleStatus {
			return model.TailscaleStatus{
				Mode:        "serve",
				Installed:   true,
				Connected:   true,
				DNSName:     "mini.tail6fb64f.ts.net",
				ServeActive: true,
				ServeURL:    "https://mini.tail6fb64f.ts.net",
			}
		})
		h := s.Handler()
		reqRec := doReqRemote(h, http.MethodPost, "/api/v1/pairing/tailscale-request", "127.0.0.1:53200",
			[]byte(`{"device_name":"Studio Air","device_kind":"desktop","device_platform":"macOS"}`),
			map[string]string{
				"Content-Type":         "application/json",
				"Tailscale-User-Login": "jeremy@example.com",
				"X-Forwarded-For":      "100.64.0.22",
				"X-Forwarded-Proto":    "https",
			},
		)
		if reqRec.Code != http.StatusOK {
			t.Fatalf("tailscale-request = %d %s", reqRec.Code, reqRec.Body.String())
		}
		var started struct {
			ID        string `json:"id"`
			PairToken string `json:"pair_token"`
		}
		_ = json.Unmarshal(reqRec.Body.Bytes(), &started)

		ownerRec := doReq(h, http.MethodGet, "/api/v1/pairing/"+started.ID, nil, nil)
		if ownerRec.Code != http.StatusOK {
			t.Fatalf("GET /pairing/%s = %d", started.ID, ownerRec.Code)
		}
		var ownerResp struct {
			Transport     string `json:"transport"`
			TailscaleUser string `json:"tailscale_user"`
		}
		_ = json.Unmarshal(ownerRec.Body.Bytes(), &ownerResp)
		if ownerResp.Transport != "tailscale" || ownerResp.TailscaleUser != "jeremy@example.com" {
			t.Fatalf("owner GET /pairing/{id} missing metadata: %+v", ownerResp)
		}

		pollRec := doReqRemote(h, http.MethodGet, "/api/v1/pairing/poll?id="+started.ID+"&pair_token="+started.PairToken, "100.64.0.22:53201", nil, nil)
		if strings.Contains(pollRec.Body.String(), "tailscale_user") || strings.Contains(pollRec.Body.String(), "transport") {
			t.Fatalf("public /poll leaked internal pairing metadata: %s", pollRec.Body.String())
		}
	})
}

func TestAnywhereRecovery(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	const host = "wzyrm.example.ts.net"
	const base = "https://" + host
	st := model.TailscaleStatus{Connected: true, EmbeddedActive: true, DNSName: host, ServeActive: true, ServeURL: base}
	s.SetTailscaleProbe(func(context.Context) model.TailscaleStatus { return st })
	attempt := func(code, action string) {
		t.Helper()
		rec := doReq(h, "POST", "/api/v1/pairing", strings.NewReader(`{"method":"tailscale"}`), map[string]string{"Origin": "tauri://localhost"})
		if code == "" {
			if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), base+"/pair?p=") {
				t.Fatalf("expected an Anywhere link, status %d", rec.Code)
			}
			return
		}
		var p pairingProblem
		if rec.Code != 409 || json.Unmarshal(rec.Body.Bytes(), &p) != nil || p.Error != code || p.Action != action ||
			p.Method != "tailscale" || p.Message == "" || strings.Contains(rec.Body.String(), "pair_token") {
			t.Fatalf("want %s/%s, got %d %+v", code, action, rec.Code, p)
		}
	}
	s.pairingTransport = pairingRoundTrip(func(*http.Request) (*http.Response, error) {
		t.Fatal("must not dial until HTTPS is available")
		return nil, nil
	})
	for _, embedded := range []bool{true, false} {
		st.EmbeddedActive = embedded
		st.Issue = "https_disabled"
		attempt("tailscale_https_disabled", "enable_https")
		if got := s.verifiedTailscaleURL(t.Context()); got != "" {
			t.Fatalf("offered a disabled HTTPS address for LAN upgrade: %s", got)
		}
		st.Issue = "starting"
		attempt("tailscale_starting", "wait")
		st.Issue = "listener_failed"
		attempt("tailscale_unavailable", "retry")
	}
	st.EmbeddedActive = true
	st.Issue = ""
	s.pairingTransport = nil
	attempt("tailscale_unavailable", "retry") // No tsnet listener. Never fall back to the host.
	s.pairingTransport = pairingRoundTrip(func(*http.Request) (*http.Response, error) {
		return nil, &net.DNSError{Err: "blocked", Name: host}
	})
	attempt("tailscale_network", "retry")
	s.pairingTransport = pairingRoundTrip(func(req *http.Request) (*http.Response, error) {
		httptrace.ContextClientTrace(req.Context()).TLSHandshakeStart()
		return nil, context.DeadlineExceeded
	})
	attempt("tailscale_cert_pending", "wait")
	s.pairingTransport = serveHealth(t, h, base)
	attempt("", "")
	st.Issue = "network" // Relay warning with a working direct path.
	attempt("", "")
}
