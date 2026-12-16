package tailscale

import "testing"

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
