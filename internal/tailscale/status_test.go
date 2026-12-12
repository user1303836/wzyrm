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
