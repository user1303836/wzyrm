package xdl

import (
	"net"
	"testing"
)

func TestXDLIsBlockedIPHardening(t *testing.T) {
	blocked := []string{
		"0.0.0.0",
		"0.12.34.56",
		"127.0.0.1",
		"169.254.169.254",
		"100.64.0.1",
		"224.0.0.1",
		"255.255.255.255",
		"ff02::1",
		"::ffff:0.0.0.1",
		"64:ff9b::a9fe:a9fe",
	}
	for _, s := range blocked {
		if !isBlockedIP(net.ParseIP(s)) {
			t.Errorf("expected %s to be blocked", s)
		}
	}
	if isBlockedIP(net.ParseIP("1.1.1.1")) {
		t.Errorf("expected 1.1.1.1 to be allowed")
	}
}
