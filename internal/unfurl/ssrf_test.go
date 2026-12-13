package unfurl

import (
	"net"
	"testing"
)

func TestIsBlockedIPHardening(t *testing.T) {
	blocked := []string{
		"0.0.0.0",
		"0.1.2.3",
		"127.0.0.1",
		"10.0.0.1",
		"169.254.169.254",
		"100.64.0.1",
		"224.0.0.1",
		"255.255.255.255",
		"::1",
		"ff02::1",
		"::ffff:0.0.0.1",
		"::ffff:100.64.1.2",
		"::ffff:255.255.255.255",
	}
	for _, s := range blocked {
		ip := net.ParseIP(s)
		if !isBlockedIP(ip) {
			t.Errorf("expected %s to be blocked", s)
		}
	}
	allowed := []string{"93.184.216.34", "1.1.1.1", "2606:2800:220:1:248:1893:25c8:1946"}
	for _, s := range allowed {
		ip := net.ParseIP(s)
		if isBlockedIP(ip) {
			t.Errorf("expected public IP %s to be allowed", s)
		}
	}
}
