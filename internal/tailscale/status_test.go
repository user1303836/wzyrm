package tailscale

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestParseStatusJSON(t *testing.T) {
	raw := []byte(`{
		"BackendState": "Running",
		"MagicDNSSuffix": "tail6fb64f.ts.net",
		"Self": {
			"DNSName": "mac-mini.tail6fb64f.ts.net.",
			"HostName": "mac-mini",
			"Online": true
		},
		"CurrentTailnet": {
			"Name": "user@example.com",
			"MagicDNSSuffix": "tail6fb64f.ts.net"
		}
	}`)
	connected, dns, tailnet, err := ParseStatusJSON(raw)
	if err != nil {
		t.Fatalf("ParseStatusJSON: %v", err)
	}
	if !connected || dns != "mac-mini.tail6fb64f.ts.net" || tailnet != "user@example.com" {
		t.Fatalf("unexpected status: connected=%v dns=%q tailnet=%q", connected, dns, tailnet)
	}

	stopped := []byte(`{"BackendState":"Stopped","MagicDNSSuffix":"tail.ts.net"}`)
	connected, dns, tailnet, err = ParseStatusJSON(stopped)
	if err != nil {
		t.Fatalf("ParseStatusJSON stopped: %v", err)
	}
	if connected || dns != "" || tailnet != "tail.ts.net" {
		t.Fatalf("unexpected stopped status: connected=%v dns=%q tailnet=%q", connected, dns, tailnet)
	}
}

func TestParseServeStatusJSON(t *testing.T) {
	// Empty config
	if active, u, err := ParseServeStatusJSON([]byte(`{}`), "127.0.0.1:7433"); err != nil || active || u != "" {
		t.Fatalf("empty serve config: active=%v url=%q err=%v", active, u, err)
	}

	// Active background HTTPS serve on :443
	activeJSON := []byte(`{
		"TCP": {"443": {"HTTPS": true}},
		"Web": {
			"mac-mini.tail6fb64f.ts.net:443": {
				"Handlers": {
					"/": {"Proxy": "http://127.0.0.1:7433"}
				}
			}
		}
	}`)
	active, u, err := ParseServeStatusJSON(activeJSON, "127.0.0.1:7433")
	if err != nil || !active || u != "https://mac-mini.tail6fb64f.ts.net" {
		t.Fatalf("expected active https serve URL, got active=%v url=%q err=%v", active, u, err)
	}

	// Different target port should not match
	active, u, err = ParseServeStatusJSON(activeJSON, "127.0.0.1:9999")
	if err != nil || active || u != "" {
		t.Fatalf("expected mismatch on port 9999, got active=%v url=%q err=%v", active, u, err)
	}

	// Foreground custom HTTPS port
	fgJSON := []byte(`{
		"Foreground": {
			"sess1": {
				"TCP": {"8443": {"HTTPS": true}},
				"Web": {
					"mac-mini.tail6fb64f.ts.net:8443": {
						"Handlers": {
							"/": {"Proxy": "http://localhost:7433/"}
						}
					}
				}
			}
		}
	}`)
	active, u, err = ParseServeStatusJSON(fgJSON, ":7433")
	if err != nil || !active || u != "https://mac-mini.tail6fb64f.ts.net:8443" {
		t.Fatalf("expected foreground https:8443 match, got active=%v url=%q err=%v", active, u, err)
	}
}

func TestServeRequiresHubOriginAndKeepsShareOnlyRoutes(t *testing.T) {
	for _, tc := range []struct {
		name, cfg, hub, shares string
	}{
		{"shares only", `{"Web":{"studio.ts.net:443":{"Handlers":{"/s/":{"Proxy":"http://127.0.0.1:7433/s/"}}}}}`, "", "https://studio.ts.net"},
		{"other machine same port", `{"Web":{"studio.ts.net:443":{"Handlers":{"/":{"Proxy":"http://192.168.1.2:7433"}}}}}`, "", ""},
		{"wrong protocol", `{"Web":{"studio.ts.net:443":{"Handlers":{"/":{"Proxy":"https://localhost:7433"}}}}}`, "", ""},
		{"root elsewhere", `{"Web":{"studio.ts.net:443":{"Handlers":{"/":{"Proxy":"http://localhost:7433/other"}}}}}`, "", ""},
		{"share mount with no prefix", `{"Web":{"studio.ts.net:443":{"Handlers":{"/s/":{"Proxy":"7433"}}}}}`, "", ""},
		{"prefer actual hub", `{"Web":{"studio.ts.net:443":{"Handlers":{"/":{"Proxy":"http://127.0.0.2:7433"}}},"studio.ts.net:8443":{"Handlers":{"/":{"Proxy":"http://localhost:7433"}}}},"TCP":{"8443":{"HTTPS":true}}}`, "https://studio.ts.net:8443", "https://studio.ts.net:8443"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseServeStatus([]byte(tc.cfg), "127.0.0.1:7433")
			if err != nil || got.hub != tc.hub || got.shares != tc.shares {
				t.Fatalf("got %+v, %v", got, err)
			}
		})
	}
}

func TestNormalizeServeTarget(t *testing.T) {
	cases := map[string]string{
		"":                    "http://127.0.0.1:7433",
		"127.0.0.1:7433":      "http://127.0.0.1:7433",
		":7433":               "http://127.0.0.1:7433",
		"0.0.0.0:8080":        "http://127.0.0.1:8080",
		"http://localhost:80": "http://localhost:80",
	}
	for in, want := range cases {
		if got := NormalizeServeTarget(in); got != want {
			t.Errorf("NormalizeServeTarget(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestShareFunnelScope(t *testing.T) {
	for _, tc := range []struct {
		name, config, want string
		public             bool
	}{
		{"private", `{"Web":{"studio.ts.net:443":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:7433"}}}}}`, "https://studio.ts.net", false},
		{"prefer HTTPS", `{"Web":{"studio.ts.net:80":{"Handlers":{"/":{"Proxy":"7433"}}},"studio.ts.net:443":{"Handlers":{"/":{"Proxy":"7433"}}}}}`, "https://studio.ts.net", false},
		{"other port", `{"Web":{"studio.ts.net:443":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:7433"}}}},"AllowFunnel":{"studio.ts.net:8443":true}}`, "https://studio.ts.net", false},
		{"other host", `{"Web":{"studio.ts.net:443":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:7433"}}}},"AllowFunnel":{"other.ts.net:443":true}}`, "https://studio.ts.net", false},
		{"other proxy", `{"Web":{"studio.ts.net:443":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:7433"},"/s/":{"Proxy":"http://127.0.0.1:8888/s"}}}},"AllowFunnel":{"studio.ts.net:443":true}}`, "", false},
		{"other service", `{"Web":{"studio.ts.net:443":{"Handlers":{"/other":{"Proxy":"http://127.0.0.1:7433"}}}},"AllowFunnel":{"studio.ts.net:443":true}}`, "", false},
		{"different machine", `{"Web":{"studio.ts.net:443":{"Handlers":{"/":{"Proxy":"http://192.168.0.5:7433"}}}},"AllowFunnel":{"studio.ts.net:443":true}}`, "", false},
		{"other loopback service", `{"Web":{"studio.ts.net:443":{"Handlers":{"/":{"Proxy":"http://127.0.0.2:7433"}}}},"AllowFunnel":{"studio.ts.net:443":true}}`, "", false},
		{"port shorthand", `{"Web":{"studio.ts.net:443":{"Handlers":{"/":{"Proxy":"7433"}}}}}`, "https://studio.ts.net", false},
		{"disabled", `{"Web":{"studio.ts.net:443":{"Handlers":{"/":{"Proxy":"http://127.0.0.1:7433"}}}},"AllowFunnel":{"studio.ts.net:443":false}}`, "https://studio.ts.net", false},
		{"root", `{"Web":{"studio.ts.net:443":{"Handlers":{"/":{"Proxy":"http://localhost:7433"}}}},"AllowFunnel":{"studio.ts.net:443":true}}`, "https://studio.ts.net", true},
		{"only shares", `{"Web":{"studio.ts.net:443":{"Handlers":{"/s":{"Proxy":"http://127.0.0.1:7433/s"}}}},"AllowFunnel":{"studio.ts.net:443":true}}`, "https://studio.ts.net", true},
		{"foreground", `{"Web":{"studio.ts.net:443":{"Handlers":{"/":{"Proxy":"http://localhost:7433"}}}},"Foreground":{"session":{"TCP":{"8443":{"HTTPS":true}},"Web":{"studio.ts.net:8443":{"Handlers":{"/s/":{"Proxy":"http://127.0.0.1:7433/s/"}}}},"AllowFunnel":{"studio.ts.net:8443":true}}}}`, "https://studio.ts.net:8443", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			routes, err := parseServeStatus([]byte(tc.config), "127.0.0.1:7433")
			if err != nil || routes.shares != tc.want || routes.funnel != tc.public {
				t.Fatalf("got %+v, %v, want shares at %q, public %v", routes, err, tc.want, tc.public)
			}
		})
	}
}

func TestIsTailscaleIPAndRemoteAddr(t *testing.T) {
	cases := []struct {
		addr string
		want bool
	}{
		{"100.64.0.1:443", true},
		{"100.127.255.254:51234", true},
		{"100.63.255.255:443", false},
		{"100.128.0.1:443", false},
		{"[fd7a:115c:a1e0::1]:54321", true},
		{"[fd7a:115c:a1e1::1]:54321", false},
		{"192.168.1.50:7433", false},
		{"127.0.0.1:7433", false},
		{"203.0.113.9:80", false},
		{"not-an-ip", false},
	}
	for _, tc := range cases {
		if got := IsTailscaleRemoteAddr(tc.addr); got != tc.want {
			t.Errorf("IsTailscaleRemoteAddr(%q) = %v, want %v", tc.addr, got, tc.want)
		}
	}
	if IsTailscaleIP(nil) {
		t.Fatal("nil IP must not match Tailscale")
	}
}

func TestParsePeersJSONAndBounds(t *testing.T) {
	var peerJSON []string
	peerJSON = append(peerJSON,
		`"self": {"HostName":"self-mac","DNSName":"self-mac.tail1.ts.net.","TailscaleIPs":["100.64.0.1"],"Online":true,"Active":true}`,
		`"off": {"HostName":"offline-pc","DNSName":"offline-pc.tail1.ts.net.","TailscaleIPs":["100.64.0.2"],"Online":false,"Active":false}`,
		`"badip": {"HostName":"rawip","DNSName":"100.64.0.9","TailscaleIPs":["100.64.0.9"],"Online":true,"Active":true}`,
		`"nodot": {"HostName":"nodot","DNSName":"localhost","TailscaleIPs":["100.64.0.10"],"Online":true,"Active":true}`,
	)
	for i := 0; i < 40; i++ {
		active := i == 39
		peerJSON = append(peerJSON, fmt.Sprintf(
			`"p%d": {"HostName":"node-%02d","DNSName":"node-%02d.tail1.ts.net.","TailscaleIPs":["100.64.1.%d"],"Online":true,"Active":%v}`,
			i, i, i, i+1, active,
		))
	}
	raw := fmt.Sprintf(`{"BackendState":"Running","Self":{"DNSName":"self-mac.tail1.ts.net."},"Peer":{%s}}`, strings.Join(peerJSON, ","))
	connected, selfDNS, peers, err := ParsePeersJSON([]byte(raw))
	if err != nil || !connected || selfDNS != "self-mac.tail1.ts.net" {
		t.Fatalf("ParsePeersJSON = connected=%v self=%q err=%v", connected, selfDNS, err)
	}
	if len(peers) != MaxPeerProbes {
		t.Fatalf("expected cap %d, got %d", MaxPeerProbes, len(peers))
	}
	if peers[0].DNSName != "node-39.tail1.ts.net" || !peers[0].Active {
		t.Fatalf("expected active peer prioritized first, got %+v", peers[0])
	}
	for _, p := range peers {
		if p.DNSName == "self-mac.tail1.ts.net" || p.DNSName == "offline-pc.tail1.ts.net" {
			t.Fatalf("unexpected peer leaked: %+v", p)
		}
	}

	// Disconnected tailnet returns no peers
	if conn, _, ps, err := ParsePeersJSON([]byte(`{"BackendState":"Stopped","Peer":{"a":{"DNSName":"a.ts.net.","Online":true}}}`)); err != nil || conn || len(ps) != 0 {
		t.Fatalf("disconnected tailnet = conn=%v peers=%v err=%v", conn, ps, err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestProbePeersForHubs(t *testing.T) {
	client := &http.Client{
		Timeout: 500 * time.Millisecond,
		Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path != "/api/v1/health" || r.URL.Scheme != "https" {
				t.Errorf("unexpected probe URL: %s", r.URL.String())
			}
			body := ""
			status := http.StatusOK
			switch r.URL.Hostname() {
			case "mini.tail1.ts.net":
				body = `{"ok":true,"service":"wzyrm","version":"0.4.13","library_id":"lib-mini","server_role":"desktop","hub_name":"Jeremy's Mac mini"}`
			case "nas.tail1.ts.net":
				body = `{"ok":true,"version":"0.4.12","library_id":"lib-nas","server_role":"nas"}`
			case "self.tail1.ts.net":
				body = `{"ok":true,"service":"wzyrm","version":"0.4.13","library_id":"lib-self","server_role":"desktop"}`
			case "grafana.tail1.ts.net":
				body = `{"ok":true,"service":"grafana","version":"11.0","library_id":"xyz"}`
			case "generic.tail1.ts.net":
				body = `{"ok":true}`
			default:
				status = http.StatusNotFound
				body = `not found`
			}
			return &http.Response{
				StatusCode: status,
				Header:     make(http.Header),
				Body:       io.NopCloser(strings.NewReader(body)),
			}, nil
		}),
	}

	peers := []PeerInfo{
		{HostName: "mini", DNSName: "mini.tail1.ts.net", TailscaleIPs: []string{"100.64.0.10"}, Online: true},
		{HostName: "nas", DNSName: "nas.tail1.ts.net", TailscaleIPs: []string{"100.64.0.11"}, Online: true},
		{HostName: "self", DNSName: "self.tail1.ts.net", TailscaleIPs: []string{"100.64.0.12"}, Online: true},
		{HostName: "grafana", DNSName: "grafana.tail1.ts.net", TailscaleIPs: []string{"100.64.0.13"}, Online: true},
		{HostName: "generic", DNSName: "generic.tail1.ts.net", TailscaleIPs: []string{"100.64.0.14"}, Online: true},
		{HostName: "offline", DNSName: "offline.tail1.ts.net", TailscaleIPs: []string{"100.64.0.15"}, Online: false},
	}

	hubs := ProbePeersForHubs(context.Background(), peers, "lib-self", client)
	if len(hubs) != 2 {
		t.Fatalf("expected 2 valid wzyrm hubs, got %d: %+v", len(hubs), hubs)
	}
	if hubs[0].Name != "Jeremy's Mac mini" || hubs[0].URL != "https://mini.tail1.ts.net" || hubs[0].LibraryID != "lib-mini" {
		t.Fatalf("unexpected hub[0]: %+v", hubs[0])
	}
	if hubs[1].Name != "nas" || hubs[1].Role != "nas" || hubs[1].URL != "https://nas.tail1.ts.net" {
		t.Fatalf("unexpected hub[1]: %+v", hubs[1])
	}
}

func TestPeerDNSValidationAndDeterministicSortCap(t *testing.T) {
	tooLongLabel := strings.Repeat("a", 64) + ".tail1.ts.net"
	for _, bad := range []string{
		"",
		"localhost",
		"foo.localhost",
		"a.b.localhost",
		"-bad.tail1.ts.net",
		"bad-.tail1.ts.net",
		"ok.-bad.ts.net",
		"ok.bad-.ts.net",
		"bad_label.tail1.ts.net",
		"100.64.0.1",
		"::1",
		"singlelabel",
		".leading.ts.net",
		"double..dot.ts.net",
		tooLongLabel,
	} {
		if isValidPeerDNSName(bad) {
			t.Errorf("isValidPeerDNSName(%q) = true, want false", bad)
		}
	}
	maxLabel := strings.Repeat("a", 63) + ".tail1.ts.net"
	for _, good := range []string{
		"jeremys-mac-mini.tail6fb64f.ts.net",
		"a1.b2.ts.net",
		maxLabel,
	} {
		if !isValidPeerDNSName(good) {
			t.Errorf("isValidPeerDNSName(%q) = false, want true", good)
		}
	}

	var unsorted []PeerInfo
	for i := 39; i >= 0; i-- {
		unsorted = append(unsorted, PeerInfo{
			DNSName: fmt.Sprintf("node-%02d.tail1.ts.net", i),
			Online:  true,
			Active:  i == 35 || i == 20,
		})
	}
	sorted := sortAndCapPeers(unsorted)
	if len(sorted) != MaxPeerProbes {
		t.Fatalf("sortAndCapPeers len = %d, want %d", len(sorted), MaxPeerProbes)
	}
	if sorted[0].DNSName != "node-20.tail1.ts.net" || sorted[1].DNSName != "node-35.tail1.ts.net" || sorted[2].DNSName != "node-00.tail1.ts.net" {
		t.Fatalf("unexpected sort order: first3=%+v", sorted[:3])
	}
}
