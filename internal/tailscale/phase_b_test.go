package tailscale

import (
	"context"
	"sync"
	"testing"

	"github.com/user1303836/wzyrm/internal/config"
)

func TestParseConsentURL(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{
			in:   "Serve is not enabled on your tailnet.\nTo enable, visit:\n\n         https://login.tailscale.com/f/serve?node=n1234567890.\n",
			want: "https://login.tailscale.com/f/serve?node=n1234567890",
		},
		{
			in:   "HTTPS is not enabled; visit https://login.tailscale.com/admin/dns to enable MagicDNS + HTTPS.",
			want: "https://login.tailscale.com/admin/dns",
		},
		{
			in:   "Available within your tailnet:\nhttps://mac-mini.tail123.ts.net/\n|-- proxy http://127.0.0.1:7433",
			want: "",
		},
		{
			in:   "",
			want: "",
		},
	}
	for _, tc := range cases {
		if got := ParseConsentURL(tc.in); got != tc.want {
			t.Errorf("ParseConsentURL(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestRemoteAccessManagerInactiveSafetyAndConcurrency(t *testing.T) {
	cfg := config.Default()
	cfg.SetDataDir(t.TempDir())
	mgr := NewRemoteAccessManager(cfg)

	if mgr.IsEmbeddedActive() {
		t.Fatal("expected IsEmbeddedActive == false before StartTSNet")
	}
	if err := mgr.StopTSNet(); err != nil {
		t.Fatalf("StopTSNet when inactive should be no-op, got %v", err)
	}
	if actor, ok := mgr.Resolver()(nil); ok || actor != "" {
		t.Fatalf("Resolver when inactive = (%q, %v), want ('', false)", actor, ok)
	}

	var wg sync.WaitGroup
	for i := 0; i < 4; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_ = mgr.IsEmbeddedActive()
			_ = mgr.StopTSNet()
		}()
	}
	wg.Wait()
	_ = context.Background()
}
