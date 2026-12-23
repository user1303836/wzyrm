package tailscale

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"tailscale.com/ipn"
	"tailscale.com/ipn/ipnlocal"
	"tailscale.com/ipn/ipnstate"
	"tailscale.com/tailcfg"
	"tailscale.com/tsnet"
	"tailscale.com/tstest/integration/testcontrol"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/model"
)

func TestEmbeddedHTTPSReadiness(t *testing.T) {
	const host = "wzyrm.example.ts.net"
	node := &ipnstate.Status{
		BackendState:   "Running",
		CurrentTailnet: &ipnstate.TailnetStatus{MagicDNSEnabled: true},
		Self:           &ipnstate.PeerStatus{DNSName: host + "."},
		TailscaleIPs:   []netip.Addr{netip.MustParseAddr("100.64.1.2")},
	}
	check := func(ready, failed bool, scheme, issue, origin string) {
		t.Helper()
		st := embeddedStatus(node, ready, failed, scheme)
		if !st.EmbeddedActive || st.Issue != issue || st.ServeURL != origin || st.ServeActive != (origin != "") ||
			st.ServeVerified != (origin != "") || st.SelfIP != "100.64.1.2" {
			t.Fatalf("status = %+v, want issue %q and origin %q", st, issue, origin)
		}
	}
	check(true, false, "https", "https_disabled", "")
	check(true, false, "http", "https_disabled", "http://"+host)
	node.CertDomains = []string{"another.example.ts.net"}
	check(true, false, "https", "cert_failed", "")
	node.CertDomains = []string{strings.ToUpper(host) + "."}
	node.CurrentTailnet.MagicDNSEnabled = false
	check(true, false, "https", "https_disabled", "")
	node.CurrentTailnet.MagicDNSEnabled = true
	check(false, false, "", "starting", "")
	check(false, true, "", "listener_failed", "")
	check(true, false, "https", "", "https://"+host)
	node.Health = []string{"Tailscale could not connect to any relay server."}
	check(true, false, "https", "network", "https://"+host)
	node.BackendState = "Starting"
	check(false, false, "", "network", "")
	node.Health = nil
	check(false, false, "", "starting", "")
	node.BackendState, node.AuthURL = "NeedsLogin", "https://login.tailscale.com/a/example"
	if got := embeddedStatus(node, false, false, ""); got.AuthURL != node.AuthURL || got.Issue != "" {
		t.Fatalf("sign-in status = %+v", got)
	}
}

func TestSystemHTTPSReadiness(t *testing.T) {
	for _, tc := range []struct{ fields, issue string }{
		{`"CurrentTailnet":{"MagicDNSEnabled":false}`, "https_disabled"},
		{`"CurrentTailnet":{"MagicDNSEnabled":true}`, "https_disabled"},
		{`"CertDomains":[]`, "https_disabled"},
		{`"CertDomains":null`, "https_disabled"},
		{`"CertDomains":["other.ts.net"]`, "cert_failed"},
		{`"CertDomains":["studio.ts.net"]`, ""},
		{`"CurrentTailnet":{"Name":"legacy"}`, ""},
		{`"Health":["Unable to connect to the Tailscale coordination server"]`, "network"},
		{`"Health":["There is an update available"]`, ""},
	} {
		var st model.TailscaleStatus
		raw := []byte(`{"BackendState":"Running","Self":{"DNSName":"studio.ts.net.","TailscaleIPs":["100.64.5.6"]},` + tc.fields + `}`)
		if err := parseNodeStatus(raw, &st); err != nil || !st.Connected || st.SelfIP != "100.64.5.6" || st.Issue != tc.issue {
			t.Errorf("status for %s = %+v, %v", tc.fields, st, err)
		}
		data, _ := json.Marshal(st)
		if strings.Contains(string(data), st.SelfIP) {
			t.Error("internal dial address exposed in API")
		}
	}
}

// Exercise the real tsnet listener and dialer against a local control server.
// No system Tailscale, public DNS, external certificate authority or proxy is needed.
func TestEmbeddedSelfHTTPS(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:1")
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	control := &testcontrol.Server{
		DERPMap:        &tailcfg.DERPMap{OmitDefaultRegions: true},
		DNSConfig:      &tailcfg.DNSConfig{Proxied: false},
		MagicDNSDomain: "com",
		Logf:           t.Logf,
	}
	control.HTTPTestServer = httptest.NewServer(control)
	defer control.HTTPTestServer.Close()
	cfg := config.Default()
	cfg.SetDataDir(t.TempDir())
	t.Setenv("TS_CONTROL_URL", control.HTTPTestServer.URL)
	cfg.Tailscale.Hostname, cfg.Tailscale.ControlURL, cfg.Tailscale.AuthKey = "example", "", "test-key"
	mgr := NewRemoteAccessManager(cfg)
	mgr.SetHandler(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil || r.Host != "example.com" || r.TLS.ServerName != r.Host {
			t.Errorf("unexpected self probe host %q, TLS %+v", r.Host, r.TLS)
		}
		io.WriteString(w, "library")
	}))
	startCtx, stop := context.WithTimeout(ctx, 200*time.Millisecond)
	defer stop()
	if err := mgr.StartTSNet(startCtx); err != nil {
		t.Fatal(err)
	}
	defer mgr.StopTSNet()
	fixture := httptest.NewTLSServer(nil)
	defer fixture.Close()
	cert := fixture.TLS.Certificates[0]
	key, err := x509.MarshalPKCS8PrivateKey(cert.PrivateKey)
	if err != nil {
		t.Fatal(err)
	}
	hooks := tsnet.TestHooks.LocalBackend(mgr.tsSrv).ForTest()
	hooks.ConfigureCerts(func(name string) (*ipnlocal.TLSCertKeyPair, error) {
		if name != "example.com" {
			return nil, fmt.Errorf("unexpected DNS name %q", name)
		}
		return &ipnlocal.TLSCertKeyPair{
			CertPEM: pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert.Certificate[0]}),
			KeyPEM:  pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}),
		}, nil
	})
	var st model.TailscaleStatus
	enabled := false
	for ctx.Err() == nil {
		st = mgr.Status(ctx)
		// There is deliberately no external relay in this single-node test.
		if st.SelfIP != "" && !st.Connected {
			hooks.SetState(ipn.Running)
		}
		if !enabled && st.Issue == "https_disabled" {
			if st.ServeActive || st.ServeURL != "" {
				t.Fatal("advertised a disabled HTTPS listener")
			}
			control.SetDNSConfig(&tailcfg.DNSConfig{Proxied: true})
			enabled = true
		}
		if st.ServeActive {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	tr := mgr.PairingTransport(st)
	if tr == nil || !enabled || !st.ServeVerified || st.ServeURL != "https://example.com" || st.SelfIP == "" {
		t.Fatalf("listener not ready: %+v", st)
	}
	tr.TLSClientConfig = fixture.Client().Transport.(*http.Transport).TLSClientConfig.Clone()
	req, _ := http.NewRequestWithContext(ctx, "GET", st.ServeURL, nil)
	res, err := (&http.Client{Transport: tr}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	if data, err := io.ReadAll(res.Body); err != nil || string(data) != "library" {
		t.Fatalf("HTTPS body %q, %v", data, err)
	}
}
