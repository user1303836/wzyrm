package discovery

import (
	"context"
	"strings"
	"testing"
	"time"
)

func TestMDNSWireEncodeDecodeAndTXTRecords(t *testing.T) {
	q := EncodeQuery(ServiceType)
	questions, records, err := DecodePacket(q)
	if err != nil {
		t.Fatalf("DecodePacket(query): %v", err)
	}
	if len(questions) != 1 || !strings.EqualFold(questions[0].Name, ServiceType) || questions[0].Type != typePTR || len(records) != 0 {
		t.Fatalf("unexpected decoded query: q=%+v r=%+v", questions, records)
	}

	ann := HubAnnouncement{
		InstanceName: "Home NAS",
		HostName:     "home-nas.local",
		IP:           "192.168.1.42",
		Port:         7433,
		LibraryID:    "01JTESTLIBRARYID0000000001",
		Role:         "nas",
		PairEnabled:  true,
	}
	pkt := EncodeResponse(ann, 120)
	_, recs, err := DecodePacket(pkt)
	if err != nil {
		t.Fatalf("DecodePacket(response): %v", err)
	}
	if len(recs) != 4 {
		t.Fatalf("expected 4 records (PTR/SRV/TXT/A), got %d", len(recs))
	}

	// Verify TXT records contain strictly non-secret fields.
	var txtMap map[string]string
	for _, r := range recs {
		if r.Type == typeTXT {
			txtMap = r.TXT
		}
	}
	if txtMap["v"] != "1" || txtMap["id"] != ann.LibraryID || txtMap["name"] != "Home NAS" || txtMap["role"] != "nas" || txtMap["pair"] != "1" {
		t.Fatalf("unexpected TXT map: %+v", txtMap)
	}

	hubs := ParseHubsFromRecords(recs, "")
	if len(hubs) != 1 {
		t.Fatalf("expected 1 discovered hub, got %d (%+v)", len(hubs), hubs)
	}
	h := hubs[0]
	if h.Name != "Home NAS" || h.IP != "192.168.1.42" || h.Port != 7433 || h.URL != "http://192.168.1.42:7433" || h.LibraryID != ann.LibraryID || h.Role != "nas" || !h.PairEnabled {
		t.Fatalf("unexpected DiscoveredHub: %+v", h)
	}

	// Goodbye packet (TTL=0) must produce 0 hubs.
	goodbye := EncodeResponse(ann, 0)
	_, gRecs, err := DecodePacket(goodbye)
	if err != nil {
		t.Fatalf("DecodePacket(goodbye): %v", err)
	}
	if got := ParseHubsFromRecords(gRecs, ""); len(got) != 0 {
		t.Fatalf("expected 0 hubs from TTL=0 goodbye packet, got %+v", got)
	}
}

func TestMDNSMalformedPacketsNeverPanic(t *testing.T) {
	// Self-referencing compression pointer loop at offset 12 -> 0xC0 0x0C.
	loopPkt := []byte{
		0, 0, 0, 0, 0, 1, 0, 0, 0, 0, 0, 0,
		0xC0, 0x0C, 0, 12, 0, 1,
	}
	if _, _, err := DecodePacket(loopPkt); err == nil {
		t.Fatal("expected error for DNS pointer compression loop")
	}
	if _, _, err := DecodePacket([]byte{1, 2, 3}); err == nil {
		t.Fatal("expected error for short packet")
	}
}

func TestServicePeerCacheFiltersSelf(t *testing.T) {
	svc := NewService(false, nil)
	svc.cachePeers([]DiscoveredHub{
		{Name: "Self Hub", URL: "http://192.168.1.10:7433", LibraryID: "self-id", Role: "desktop"},
		{Name: "Studio NAS", URL: "http://192.168.1.20:7433", LibraryID: "nas-id", Role: "nas", PairEnabled: true},
	})
	// Short scan timeout; passive cache still surfaces peers and filters self.
	hubs := svc.Scan(context.Background(), 20*time.Millisecond, "self-id")
	foundNAS := false
	for _, h := range hubs {
		if h.LibraryID == "self-id" {
			t.Fatalf("self hub should be filtered out: %+v", h)
		}
		if h.LibraryID == "nas-id" {
			foundNAS = true
		}
	}
	if !foundNAS {
		t.Fatalf("expected cached Studio NAS peer, got %+v", hubs)
	}
}

func TestLANStopWithdrawsOnlyTheAdvertisedAddress(t *testing.T) {
	service := NewService(false, nil)
	announce := func(ip string, ttl uint32) {
		t.Helper()
		pkt := EncodeResponse(HubAnnouncement{
			HostName: "studio.local", InstanceName: "Studio", LibraryID: "library",
			IP: ip, Port: 7433, Role: "desktop", PairEnabled: true,
		}, ttl)
		_, records, err := DecodePacket(pkt)
		if err != nil {
			t.Fatal(err)
		}
		service.observe(records, ip)
	}
	announce("192.168.1.2", 120)
	announce("192.168.1.3", 120)
	announce("192.168.1.2", 0)
	if service.peers["library"].hub.IP != "192.168.1.3" {
		t.Fatal("old Wi-Fi address displaced the current hub")
	}
	announce("192.168.1.3", 0)
	if len(service.peers) != 0 {
		t.Fatal("disabled Wi-Fi hub stayed in the nearby list")
	}
}

func TestStartDefersMulticastBindUntilEnabled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	service := NewService(false, nil)
	service.Start(ctx)
	if service.HasListener() {
		t.Fatal("expected disabled mDNS service to defer multicast UDP bind on loopback-only startup")
	}
}
