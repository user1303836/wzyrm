package api

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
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
	tr := tls.Client().Transport.(*http.Transport).Clone()
	tr.DialContext = func(ctx context.Context, network, addr string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, network, tls.Listener.Addr().String())
	}
	s.pairingTransport = tr
	create := func() *httptest.ResponseRecorder {
		return doReq(h, "POST", "/api/v1/pairing", strings.NewReader(`{"method":"tailscale"}`), nil)
	}
	if rec := create(); rec.Code != 201 || !strings.Contains(rec.Body.String(), probe.ServeURL+"/pair?p=") {
		t.Fatalf("HTTPS check did not reach this library: %d", rec.Code)
	}
	probe.DNSName = "invalid.example.net"
	probe.ServeURL = "https://" + probe.DNSName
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
