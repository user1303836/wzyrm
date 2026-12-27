package api

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"github.com/coder/websocket"
	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/model"
)

func checkEventsUpgrade(t *testing.T, ts *httptest.Server, host string, headers http.Header, want int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	conn, resp, err := websocket.Dial(ctx, ts.URL+"/api/v1/events", &websocket.DialOptions{
		Host: host, HTTPHeader: headers, HTTPClient: ts.Client(),
	})
	if conn != nil {
		defer conn.CloseNow()
	}
	if resp == nil {
		t.Fatalf("events handshake with Host %q: %v", host, err)
	}
	if resp.StatusCode != want || (err == nil) != (want == http.StatusSwitchingProtocols) {
		t.Errorf("events upgrade with Host %q and Origin %q = %d (%v), want %d", host, headers.Get("Origin"), resp.StatusCode, err, want)
	}
}

func TestMalformedRequestHosts(t *testing.T) {
	s, _ := newTestServer(t)
	h := s.Handler()
	var probes int
	s.SetTailscaleProbe(func(context.Context) model.TailscaleStatus {
		probes++
		return model.TailscaleStatus{}
	})
	for _, host := range []string{
		"", ".", ":80", " localhost", "localhost ", ".localhost", "localhost..", "localhost..:80",
		"-localhost", "local_host", "localhost-", strings.Repeat("a", 64) + ".localhost",
		"user@localhost", "user:pass@127.0.0.1:80", "localhost/path", "localhost:80/path",
		"localhost?x", "localhost#x", "localhost,other", "http://localhost", "local%68ost",
		"localhost:", "localhost:0", "localhost:+80", "localhost:-1", "localhost:http",
		"localhost:65536", "127.0.0.1:80:90", "::1", "::1:80", "[::1", "[::1]:",
		"[::1]:65536", "[::1]extra", "[localhost]", "[localhost]:80", "[127.0.0.1]:80", "[::1%lo0]",
	} {
		req := httptest.NewRequest("GET", "/api/v1/items", nil)
		req.RemoteAddr, req.Host = "127.0.0.1:5000", host
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("Host %q returned %d, want 401", host, rec.Code)
		}
	}
	if probes != 0 {
		t.Errorf("malformed hosts triggered %d Tailscale probes", probes)
	}
}

func TestConfiguredAndEmbeddedHosts(t *testing.T) {
	s, _ := newTestServer(t)
	s.cfg.Server.BaseURL = "https://Stash.Example.:8443/"
	s.cfg.Tailscale.Mode = "tsnet"
	s.cfg.Tailscale.Hostname = "Vault."
	s.resolver = func(*http.Request) (string, bool) { return "peer", true }
	s.SetTailscaleProbe(func(context.Context) model.TailscaleStatus {
		return model.TailscaleStatus{
			Connected: true, EmbeddedActive: true, DNSName: "Studio.Mesh.Example.",
			ServeActive: true, ServeURL: "http://Web.Mesh.Example.:8080",
		}
	})
	h := s.Handler()
	for _, host := range []string{"stash.example", "STASH.example.:8443", "vault", "Vault.:443", "studio", "STUDIO.mesh.example.:80", "web.mesh.example"} {
		rec := doReqRemote(h, "GET", "http://"+host+"/api/v1/items", "100.64.1.4:5000", nil, nil)
		if rec.Code != http.StatusOK {
			t.Errorf("tsnet Host %q returned %d, want 200", host, rec.Code)
		}
	}
	for _, host := range []string{"vault.other.ts.net", "studio.other.example", "web.mesh.example.other"} {
		req := httptest.NewRequest("GET", "/", nil)
		req.Host = host
		if s.isTrustedHost(req) || s.isTrustedOrigin("https://"+host, httptest.NewRequest("GET", "http://localhost/", nil)) {
			t.Errorf("unexpected trust for %q", host)
		}
	}
}

func TestTailscaleHostProbeCache(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &Server{cfg: config.Default()}
		s.SetTailscaleCacheTTL(3 * time.Second)
		var calls atomic.Int32
		s.SetTailscaleProbe(func(ctx context.Context) model.TailscaleStatus {
			if ctx.Err() != nil {
				t.Error("request cancellation reached the shared probe")
			}
			n := calls.Add(1)
			time.Sleep(10 * time.Millisecond)
			if n == 1 {
				return model.TailscaleStatus{Issue: "network"}
			}
			return model.TailscaleStatus{Connected: true, DNSName: "Studio.Tail99.ts.net."}
		})
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		check := func(host string, want bool) {
			req := httptest.NewRequestWithContext(ctx, "GET", "/", nil)
			req.Host = host
			if got := s.isTrustedHost(req); got != want {
				t.Errorf("trusted Host %q = %v, want %v", host, got, want)
			}
		}
		var wg sync.WaitGroup
		for range 16 {
			wg.Go(func() { check("unknown.example", false) })
		}
		wg.Wait()
		check("another.example", false)
		if n := calls.Load(); n != 1 {
			t.Fatalf("cold burst and cached failure ran %d probes, want 1", n)
		}
		time.Sleep(3 * time.Second)
		check("studio", true)
		check("studio.tail99.ts.net.", true)
		check("unknown.example", false)
		if n := calls.Load(); n != 2 {
			t.Fatalf("expiry and cache hits ran %d probes, want 2", n)
		}
		s.SetTailscaleProbe(func(context.Context) model.TailscaleStatus {
			return model.TailscaleStatus{Connected: true, DNSName: "renamed.tail99.ts.net"}
		})
		check("studio.tail99.ts.net", false)
		check("studio", false)
		check("renamed", true)
	})
}

func TestTailscaleHostRefreshSupersedesPendingLookup(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := &Server{cfg: config.Default(), tsCacheTTL: time.Minute}
		release := make(chan struct{})
		var calls atomic.Int32
		s.SetTailscaleProbe(func(context.Context) model.TailscaleStatus {
			if calls.Add(1) == 1 {
				<-release
				return model.TailscaleStatus{Connected: true, DNSName: "old.tail99.ts.net"}
			}
			return model.TailscaleStatus{Connected: true, DNSName: "new.tail99.ts.net"}
		})
		old := httptest.NewRequest("GET", "http://old.tail99.ts.net/", nil)
		var trusted bool
		go func() { trusted = s.isTrustedHost(old) }()
		synctest.Wait()
		s.probeTailscale(t.Context(), true)
		close(release)
		synctest.Wait()
		if trusted || s.isTrustedHost(old) || !s.isTrustedHost(httptest.NewRequest("GET", "http://new/", nil)) {
			t.Fatal("stale probe overrode the refreshed MagicDNS name")
		}
	})
}

func TestProxyHostPairingAndCredentials(t *testing.T) {
	s, database := newTestServer(t)
	h := s.Handler()
	ts := httptest.NewServer(h)
	defer ts.Close()
	const host = "proxy.example:8443"
	const origin = "https://" + host
	for _, path := range []string{"/pair", "/api/v1/health"} {
		if got := doReq(h, "GET", origin+path, nil, nil); got.Code != 200 {
			t.Fatalf("public %s returned %d", path, got.Code)
		}
	}
	pair, sess, err := database.CreatePairingSession(t.Context(), time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	body, _ := json.Marshal(map[string]string{"id": sess.ID, "pair_token": pair})
	post := func(path string, want int) *httptest.ResponseRecorder {
		t.Helper()
		rec := doReq(h, "POST", origin+path, bytes.NewReader(body), map[string]string{"Origin": origin})
		if rec.Code != want {
			t.Fatalf("proxy POST %s = %d, want %d", path, rec.Code, want)
		}
		return rec
	}
	post("/api/v1/pairing", 401)
	post("/api/v1/pairing/request", 200)
	poll := origin + "/api/v1/pairing/poll?id=" + sess.ID + "&pair_token=" + pair
	if rec := doReq(h, "GET", poll, nil, nil); rec.Code != 200 {
		t.Fatalf("proxy pairing poll returned %d", rec.Code)
	}
	approve := "/api/v1/pairing/" + sess.ID + "/approve"
	post(approve, 401)
	if rec := doReq(h, "POST", approve, nil, nil); rec.Code != 200 {
		t.Fatalf("local approval returned %d", rec.Code)
	}
	claim := post("/api/v1/pairing/claim", 200)
	cookies := claim.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "wzyrm_session" {
		t.Fatal("pairing did not issue a session cookie")
	}
	token := createTokenForTest(t, h, "proxy", []string{"channels:read"})
	s.SetTailscaleProbe(func(context.Context) model.TailscaleStatus {
		t.Error("explicit credentials should not require Tailscale")
		return model.TailscaleStatus{}
	})
	for key, value := range map[string]string{
		"Cookie":        "wzyrm_session=" + cookies[0].Value,
		"Authorization": "Bearer " + token,
	} {
		headers := map[string]string{key: value, "Origin": origin, "X-Forwarded-Host": host}
		if rec := doReq(h, "GET", origin+"/api/v1/channels", nil, headers); rec.Code != 200 {
			t.Errorf("proxy GET with %s returned %d", key, rec.Code)
		}
		want := http.StatusCreated
		if key == "Authorization" {
			want = http.StatusForbidden
		}
		rec := doReq(h, "POST", "/api/v1/items", strings.NewReader(`{"channel_slug":"general","body":"paired"}`), headers)
		if rec.Code != want {
			t.Errorf("proxy POST with %s returned %d, want %d", key, rec.Code, want)
		}
		wsHeaders := http.Header{key: {value}, "Origin": {origin}, "X-Forwarded-Host": {host}}
		checkEventsUpgrade(t, ts, host, wsHeaders, 101)
		checkEventsUpgrade(t, ts, "localhost", wsHeaders, 101)
		wsHeaders.Set("Origin", "https://unrelated.example")
		checkEventsUpgrade(t, ts, host, wsHeaders, 403)
	}
}

func TestForwardedHostNeverGrantsImplicitAccess(t *testing.T) {
	s, _ := newTestServer(t)
	s.SetTailscaleProbe(func(context.Context) model.TailscaleStatus {
		return model.TailscaleStatus{Connected: true, DNSName: "studio.tail99.ts.net"}
	})
	h := s.Handler()
	for _, host := range []string{"unknown.example", "localhost, studio", "*.example", "studio:99999"} {
		headers := map[string]string{"X-Forwarded-Host": host, "Tailscale-User-Login": "peer"}
		rec := doReq(h, "GET", "/api/v1/items", nil, headers)
		if rec.Code != 401 || !strings.Contains(rec.Body.String(), "pairing_required") {
			t.Errorf("forwarded host %q returned %d, want pairing_required", host, rec.Code)
		}
	}
	headers := map[string]string{"X-Forwarded-Host": "studio.tail99.ts.net", "Tailscale-User-Login": "peer", "Origin": "https://studio.tail99.ts.net"}
	if rec := doReq(h, "GET", "/api/v1/items", nil, headers); rec.Code != 200 {
		t.Errorf("trusted Serve proxy returned %d", rec.Code)
	}
}

func TestForwardedHostOrigin(t *testing.T) {
	s, _ := newTestServer(t)
	req := httptest.NewRequest("GET", "http://localhost/api/v1/events", nil)
	req.RemoteAddr = "127.0.0.1:5000"
	req.Header.Set("X-Forwarded-Host", "Proxy.Example.:443")
	const origin = "https://proxy.example"
	if !s.isTrustedOrigin(origin, req) || s.isTrustedOrigin("http://proxy.example", req) ||
		s.isTrustedOrigin("https://proxy.example:8443", req) {
		t.Fatal("forwarded origin did not match the effective HTTPS port")
	}
	req.RemoteAddr = "100.64.0.15:5000"
	if s.isTrustedOrigin(origin, req) {
		t.Fatal("a remote peer supplied its own trusted origin")
	}
	req.RemoteAddr = "127.0.0.1:5000"
	s.cfg.Tailscale.TrustServeHeaders = false
	if s.isTrustedOrigin(origin, req) {
		t.Fatal("forwarded origin matched with Serve headers disabled")
	}
	s.cfg.Tailscale.TrustServeHeaders = true
	req.Header.Add("X-Forwarded-Host", "localhost")
	if s.isTrustedOrigin(origin, req) || s.isTrustedHost(req) {
		t.Fatal("accepted multiple forwarded hosts")
	}
}
