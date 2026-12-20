package discovery

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	ServiceType   = "_wzyrm._tcp.local."
	MulticastAddr = "224.0.0.251:5353"

	typeA    uint16 = 1
	typePTR  uint16 = 12
	typeTXT  uint16 = 16
	typeAAAA uint16 = 28
	typeSRV  uint16 = 33
	typeANY  uint16 = 255

	classIN      uint16 = 1
	classINFlush uint16 = 0x8001
)

type HubAnnouncement struct {
	InstanceName string
	HostName     string
	IP           string
	Port         int
	LibraryID    string
	Role         string // "desktop" | "nas"
	PairEnabled  bool
}

type DiscoveredHub struct {
	Name         string `json:"name"`
	Host         string `json:"host"`
	IP           string `json:"ip"`
	Port         int    `json:"port"`
	URL          string `json:"url"`
	LibraryID    string `json:"library_id"`
	Role         string `json:"role"`
	PairEnabled  bool   `json:"pair_enabled"`
	Transport    string `json:"transport,omitempty"`
	TailscaleURL string `json:"tailscale_url,omitempty"`
}

type DNSQuestion struct {
	Name  string
	Type  uint16
	Class uint16
}

type DNSRecord struct {
	Name     string
	Type     uint16
	Class    uint16
	TTL      uint32
	RData    []byte
	PTR      string
	SRVPort  int
	SRVHost  string
	TXT      map[string]string
	IP       net.IP
}

func EncodeQuery(serviceName string) []byte {
	var buf bytes.Buffer
	var hdr [12]byte
	binary.BigEndian.PutUint16(hdr[4:6], 1) // QDCOUNT = 1
	buf.Write(hdr[:])
	writeDNSName(&buf, serviceName)
	var tail [4]byte
	binary.BigEndian.PutUint16(tail[0:2], typePTR)
	binary.BigEndian.PutUint16(tail[2:4], classIN)
	buf.Write(tail[:])
	return buf.Bytes()
}

func EncodeResponse(a HubAnnouncement, ttl uint32) []byte {
	instLabel := sanitizeDNSLabel(a.InstanceName)
	if instLabel == "" {
		instLabel = "wzyrm"
	}
	serviceInst := instLabel + "." + ServiceType

	host := strings.TrimSuffix(strings.TrimSpace(a.HostName), ".")
	if host == "" {
		host = sanitizeHostLabel(instLabel) + ".local"
	} else if !strings.HasSuffix(strings.ToLower(host), ".local") {
		host += ".local"
	}
	hostFQDN := host + "."

	pairVal := "0"
	if a.PairEnabled {
		pairVal = "1"
	}
	role := strings.TrimSpace(a.Role)
	if role == "" {
		role = "desktop"
	}
	// Strictly non-secret metadata only in mDNS TXT records.
	txtPairs := []string{
		"v=1",
		"id=" + strings.TrimSpace(a.LibraryID),
		"name=" + strings.TrimSpace(a.InstanceName),
		"role=" + role,
		"pair=" + pairVal,
	}

	ip4 := net.ParseIP(strings.TrimSpace(a.IP)).To4()
	anCount := uint16(3)
	if ip4 != nil {
		anCount = 4
	}

	var buf bytes.Buffer
	var hdr [12]byte
	binary.BigEndian.PutUint16(hdr[2:4], 0x8400) // QR=1, AA=1
	binary.BigEndian.PutUint16(hdr[6:8], anCount)
	buf.Write(hdr[:])

	// 1. PTR _wzyrm._tcp.local. -> <instance>._wzyrm._tcp.local.
	var ptrData bytes.Buffer
	writeDNSName(&ptrData, serviceInst)
	writeDNSRecord(&buf, ServiceType, typePTR, classIN, ttl, ptrData.Bytes())

	// 2. SRV <instance>._wzyrm._tcp.local. -> 0 0 <port> <host>.local.
	var srvData bytes.Buffer
	var srvHead [6]byte
	binary.BigEndian.PutUint16(srvHead[4:6], uint16(a.Port))
	srvData.Write(srvHead[:])
	writeDNSName(&srvData, hostFQDN)
	writeDNSRecord(&buf, serviceInst, typeSRV, classINFlush, ttl, srvData.Bytes())

	// 3. TXT <instance>._wzyrm._tcp.local.
	var txtData bytes.Buffer
	for _, entry := range txtPairs {
		b := []byte(entry)
		if len(b) > 255 {
			b = b[:255]
		}
		txtData.WriteByte(byte(len(b)))
		txtData.Write(b)
	}
	writeDNSRecord(&buf, serviceInst, typeTXT, classINFlush, ttl, txtData.Bytes())

	// 4. A <host>.local. -> IPv4
	if ip4 != nil {
		writeDNSRecord(&buf, hostFQDN, typeA, classINFlush, ttl, ip4)
	}
	return buf.Bytes()
}

func DecodePacket(pkt []byte) ([]DNSQuestion, []DNSRecord, error) {
	if len(pkt) < 12 {
		return nil, nil, errors.New("dns packet too short")
	}
	qdCount := int(binary.BigEndian.Uint16(pkt[4:6]))
	anCount := int(binary.BigEndian.Uint16(pkt[6:8]))
	nsCount := int(binary.BigEndian.Uint16(pkt[8:10]))
	arCount := int(binary.BigEndian.Uint16(pkt[10:12]))

	off := 12
	questions := make([]DNSQuestion, 0, qdCount)
	for i := 0; i < qdCount; i++ {
		name, next, err := readDNSName(pkt, off)
		if err != nil || next+4 > len(pkt) {
			return nil, nil, errors.New("truncated dns question")
		}
		q := DNSQuestion{
			Name:  name,
			Type:  binary.BigEndian.Uint16(pkt[next : next+2]),
			Class: binary.BigEndian.Uint16(pkt[next+2 : next+4]),
		}
		questions = append(questions, q)
		off = next + 4
	}

	totalRR := anCount + nsCount + arCount
	records := make([]DNSRecord, 0, totalRR)
	for i := 0; i < totalRR; i++ {
		if off >= len(pkt) {
			break
		}
		name, next, err := readDNSName(pkt, off)
		if err != nil || next+10 > len(pkt) {
			return questions, records, errors.New("truncated dns record header")
		}
		rrType := binary.BigEndian.Uint16(pkt[next : next+2])
		rrClass := binary.BigEndian.Uint16(pkt[next+2 : next+4])
		ttl := binary.BigEndian.Uint32(pkt[next+4 : next+8])
		rdLen := int(binary.BigEndian.Uint16(pkt[next+8 : next+10]))
		rdStart := next + 10
		if rdStart+rdLen > len(pkt) {
			return questions, records, errors.New("truncated dns rdata")
		}
		rdata := pkt[rdStart : rdStart+rdLen]
		rec := DNSRecord{
			Name:  name,
			Type:  rrType,
			Class: rrClass & 0x7fff,
			TTL:   ttl,
			RData: rdata,
		}
		switch rrType {
		case typePTR:
			if target, _, err := readDNSName(pkt, rdStart); err == nil {
				rec.PTR = target
			}
		case typeSRV:
			if rdLen >= 6 {
				rec.SRVPort = int(binary.BigEndian.Uint16(rdata[4:6]))
				if target, _, err := readDNSName(pkt, rdStart+6); err == nil {
					rec.SRVHost = target
				}
			}
		case typeTXT:
			rec.TXT = decodeTXTRecord(rdata)
		case typeA:
			if rdLen == 4 {
				ip := make(net.IP, 4)
				copy(ip, rdata)
				rec.IP = ip
			}
		case typeAAAA:
			if rdLen == 16 {
				ip := make(net.IP, 16)
				copy(ip, rdata)
				rec.IP = ip
			}
		}
		records = append(records, rec)
		off = rdStart + rdLen
	}
	return questions, records, nil
}

func ParseHubsFromRecords(records []DNSRecord, fallbackIP string) []DiscoveredHub {
	ptrs := make(map[string]bool)
	srvs := make(map[string]DNSRecord)
	txts := make(map[string]map[string]string)
	ips := make(map[string]string)

	for _, r := range records {
		if r.TTL == 0 {
			continue
		}
		lname := strings.ToLower(r.Name)
		switch r.Type {
		case typePTR:
			if lname == ServiceType && r.PTR != "" {
				ptrs[strings.ToLower(r.PTR)] = true
			}
		case typeSRV:
			if strings.HasSuffix(lname, "."+ServiceType) {
				ptrs[lname] = true
				srvs[lname] = r
			}
		case typeTXT:
			if strings.HasSuffix(lname, "."+ServiceType) {
				txts[lname] = r.TXT
			}
		case typeA:
			if r.IP != nil {
				ips[lname] = r.IP.String()
			}
		case typeAAAA:
			if r.IP != nil && ips[lname] == "" {
				ips[lname] = r.IP.String()
			}
		}
	}

	var out []DiscoveredHub
	for inst := range ptrs {
		srv, ok := srvs[inst]
		if !ok || srv.SRVPort <= 0 {
			continue
		}
		txt := txts[inst]
		host := strings.TrimSuffix(srv.SRVHost, ".")
		ip := ips[strings.ToLower(srv.SRVHost)]
		if ip == "" {
			ip = fallbackIP
		}
		connectHost := ip
		if connectHost == "" {
			connectHost = host
		}
		if connectHost == "" {
			continue
		}
		name := strings.TrimSpace(txt["name"])
		if name == "" {
			name = strings.TrimSuffix(inst, "."+ServiceType)
		}
		role := strings.TrimSpace(txt["role"])
		if role == "" {
			role = "desktop"
		}
		hubURL := fmt.Sprintf("http://%s", net.JoinHostPort(connectHost, fmt.Sprintf("%d", srv.SRVPort)))
		out = append(out, DiscoveredHub{
			Name:        name,
			Host:        host,
			IP:          ip,
			Port:        srv.SRVPort,
			URL:         hubURL,
			LibraryID:   strings.TrimSpace(txt["id"]),
			Role:        role,
			PairEnabled: txt["pair"] != "0",
			Transport:   "lan",
		})
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].URL < out[j].URL
	})
	return out
}

func writeDNSName(buf *bytes.Buffer, name string) {
	name = strings.TrimSuffix(strings.TrimSpace(name), ".")
	if name != "" {
		for _, label := range strings.Split(name, ".") {
			b := []byte(label)
			if len(b) > 63 {
				b = b[:63]
			}
			buf.WriteByte(byte(len(b)))
			buf.Write(b)
		}
	}
	buf.WriteByte(0)
}

func writeDNSRecord(buf *bytes.Buffer, name string, rrType, rrClass uint16, ttl uint32, rdata []byte) {
	writeDNSName(buf, name)
	var hdr [10]byte
	binary.BigEndian.PutUint16(hdr[0:2], rrType)
	binary.BigEndian.PutUint16(hdr[2:4], rrClass)
	binary.BigEndian.PutUint32(hdr[4:8], ttl)
	binary.BigEndian.PutUint16(hdr[8:10], uint16(len(rdata)))
	buf.Write(hdr[:])
	buf.Write(rdata)
}

func readDNSName(pkt []byte, start int) (string, int, error) {
	var labels []string
	off := start
	endOff := -1
	jumped := false
	terminated := false

	for hops := 0; hops < 32; hops++ {
		if off >= len(pkt) {
			return "", 0, errors.New("dns name out of bounds")
		}
		b := pkt[off]
		if b == 0 {
			if !jumped {
				endOff = off + 1
			}
			terminated = true
			break
		}
		if b&0xC0 == 0xC0 {
			if off+1 >= len(pkt) {
				return "", 0, errors.New("truncated dns pointer")
			}
			ptr := int(binary.BigEndian.Uint16(pkt[off:off+2]) & 0x3FFF)
			if ptr >= len(pkt) {
				return "", 0, errors.New("invalid dns pointer")
			}
			if !jumped {
				endOff = off + 2
				jumped = true
			}
			off = ptr
			continue
		}
		ln := int(b)
		if off+1+ln > len(pkt) {
			return "", 0, errors.New("truncated dns label")
		}
		labels = append(labels, string(pkt[off+1:off+1+ln]))
		off += 1 + ln
	}
	if !terminated || endOff < 0 {
		return "", 0, errors.New("dns name compression loop")
	}
	if len(labels) == 0 {
		return ".", endOff, nil
	}
	return strings.Join(labels, ".") + ".", endOff, nil
}

func decodeTXTRecord(rdata []byte) map[string]string {
	out := make(map[string]string)
	for off := 0; off < len(rdata); {
		ln := int(rdata[off])
		off++
		if ln == 0 || off+ln > len(rdata) {
			break
		}
		entry := string(rdata[off : off+ln])
		off += ln
		if k, v, ok := strings.Cut(entry, "="); ok {
			out[strings.ToLower(strings.TrimSpace(k))] = v
		}
	}
	return out
}

func sanitizeDNSLabel(s string) string {
	s = strings.TrimSpace(s)
	s = strings.ReplaceAll(s, ".", "-")
	if len(s) > 60 {
		s = s[:60]
	}
	return s
}

func sanitizeHostLabel(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' {
			b.WriteRune(r)
		} else if r == ' ' || r == '_' {
			b.WriteByte('-')
		}
	}
	res := strings.Trim(b.String(), "-")
	if res == "" {
		return "wzyrm"
	}
	return res
}

// LocalLANIP only offers an active private IPv4 interface, never a public or tailnet address.
func LocalLANIP() string {
	interfaces, err := net.Interfaces()
	if err != nil {
		return ""
	}
	for _, iface := range interfaces {
		if iface.Flags&net.FlagUp == 0 || iface.Flags&(net.FlagLoopback|net.FlagPointToPoint) != 0 {
			continue
		}
		name := strings.ToLower(iface.Name)
		if strings.HasPrefix(name, "docker") || strings.HasPrefix(name, "veth") ||
			strings.HasPrefix(name, "vmnet") || strings.HasPrefix(name, "tailscale") ||
			strings.HasPrefix(name, "br-") || strings.HasPrefix(name, "virbr") {
			continue
		}
		addrs, _ := iface.Addrs()
		for _, addr := range addrs {
			if ip, ok := addr.(*net.IPNet); ok && ip.IP.To4().IsPrivate() {
				return ip.IP.String()
			}
		}
	}
	return ""
}

type cachedHub struct {
	hub       DiscoveredHub
	expiresAt time.Time
}

// Service runs the optional pure-Go mDNS responder & passive peer cache on 224.0.0.251:5353.
type Service struct {
	mu           sync.RWMutex
	startMu      sync.Mutex
	enabled      bool
	announcement func() HubAnnouncement
	peers        map[string]cachedHub
	ctx          context.Context
	conn         *net.UDPConn
	mcastAddr    *net.UDPAddr
}

func NewService(enabled bool, announcement func() HubAnnouncement) *Service {
	return &Service{
		enabled:      enabled,
		announcement: announcement,
		peers:        make(map[string]cachedHub),
	}
}

func (s *Service) Enabled() bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.enabled
}

func (s *Service) HasListener() bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.conn != nil
}

func (s *Service) SetEnabled(enabled bool) {
	if s == nil {
		return
	}
	s.mu.Lock()
	prev := s.enabled
	s.enabled = enabled
	conn := s.conn
	mcast := s.mcastAddr
	annFn := s.announcement
	s.mu.Unlock()

	if enabled && conn == nil {
		// Lazily bind multicast only when LAN discovery is actually enabled;
		// ensureListener broadcasts the initial announcement once bound.
		s.ensureListener()
		return
	}
	if conn != nil && mcast != nil && annFn != nil {
		if enabled && !prev {
			_, _ = conn.WriteToUDP(EncodeResponse(annFn(), 120), mcast)
		} else if !enabled && prev {
			_, _ = conn.WriteToUDP(EncodeResponse(annFn(), 0), mcast)
		}
	}
}

func (s *Service) Start(ctx context.Context) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.ctx = ctx
	shouldListen := s.enabled
	s.mu.Unlock()

	// Do not bind a non-loopback multicast UDP socket on loopback-only desktop startup;
	// binding 224.0.0.251:5353 eagerly triggers Windows Defender Firewall prompts.
	if shouldListen {
		s.ensureListener()
	}
}

func (s *Service) ensureListener() {
	if s == nil {
		return
	}
	s.mu.RLock()
	if s.conn != nil || s.ctx == nil || s.ctx.Err() != nil {
		s.mu.RUnlock()
		return
	}
	s.mu.RUnlock()

	s.startMu.Lock()
	defer s.startMu.Unlock()

	s.mu.RLock()
	ctx := s.ctx
	alreadyOpen := s.conn != nil
	s.mu.RUnlock()
	if alreadyOpen || ctx == nil || ctx.Err() != nil {
		return
	}

	addr, err := net.ResolveUDPAddr("udp4", MulticastAddr)
	if err != nil {
		return
	}
	conn, err := net.ListenMulticastUDP("udp4", nil, addr)
	if err != nil {
		log.Printf("discovery: mDNS multicast unavailable (%v); continuing without LAN mDNS", err)
		return
	}
	_ = conn.SetReadBuffer(65536)

	s.mu.Lock()
	if ctx.Err() != nil {
		s.mu.Unlock()
		_ = conn.Close()
		return
	}
	s.conn = conn
	s.mcastAddr = addr
	enabled := s.enabled
	annFn := s.announcement
	s.mu.Unlock()

	if enabled && annFn != nil {
		_, _ = conn.WriteToUDP(EncodeResponse(annFn(), 120), addr)
	}

	go func() {
		<-ctx.Done()
		s.mu.Lock()
		wasEnabled := s.enabled
		fn := s.announcement
		if s.conn == conn {
			s.conn = nil
			s.mcastAddr = nil
		}
		s.mu.Unlock()
		if wasEnabled && fn != nil {
			_, _ = conn.WriteToUDP(EncodeResponse(fn(), 0), addr)
		}
		_ = conn.Close()
	}()

	go func() {
		buf := make([]byte, 4096)
		for {
			n, src, err := conn.ReadFromUDP(buf)
			if err != nil {
				return
			}
			questions, records, derr := DecodePacket(buf[:n])
			if derr != nil {
				continue
			}
			fallbackIP := ""
			if src != nil && src.IP != nil {
				fallbackIP = src.IP.String()
			}
			s.observe(records, fallbackIP)

			wantReply := false
			for _, q := range questions {
				if strings.EqualFold(q.Name, ServiceType) && (q.Type == typePTR || q.Type == typeANY) {
					wantReply = true
					break
				}
			}
			if wantReply && s.Enabled() && annFn != nil {
				_, _ = conn.WriteToUDP(EncodeResponse(annFn(), 120), addr)
			}
		}
	}()
}

func (s *Service) observe(records []DNSRecord, source string) {
	for _, r := range records {
		if r.TTL != 0 || r.Type != typeTXT || !strings.HasSuffix(strings.ToLower(r.Name), "."+ServiceType) {
			continue
		}
		// A delayed goodbye from an old Wi-Fi address must not hide its replacement.
		id := r.TXT["id"]
		s.mu.Lock()
		if cached, ok := s.peers[id]; ok && cached.hub.IP == source {
			delete(s.peers, id)
		}
		s.mu.Unlock()
	}
	if hubs := ParseHubsFromRecords(records, source); len(hubs) > 0 {
		s.cachePeers(hubs)
	}
}

func (s *Service) cachePeers(hubs []DiscoveredHub) {
	now := time.Now()
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, h := range hubs {
		key := h.LibraryID
		if key == "" {
			key = h.URL
		}
		s.peers[key] = cachedHub{hub: h, expiresAt: now.Add(2 * time.Minute)}
	}
}

// Scan broadcasts an mDNS PTR query for _wzyrm._tcp.local. and collects responding peers within timeout.
func (s *Service) Scan(ctx context.Context, timeout time.Duration, selfLibraryID string) []DiscoveredHub {
	if s != nil {
		s.ensureListener()
	}
	if timeout <= 0 {
		timeout = 1200 * time.Millisecond
	}
	found := make(map[string]DiscoveredHub)
	addHub := func(h DiscoveredHub) {
		if selfLibraryID != "" && h.LibraryID == selfLibraryID {
			return
		}
		key := h.LibraryID
		if key == "" {
			key = h.URL
		}
		if _, ok := found[key]; !ok {
			found[key] = h
		}
	}

	mcast, err := net.ResolveUDPAddr("udp4", MulticastAddr)
	if err == nil {
		if sock, uerr := net.ListenUDP("udp4", &net.UDPAddr{IP: net.IPv4zero, Port: 0}); uerr == nil {
			defer sock.Close()
			q := EncodeQuery(ServiceType)
			_, _ = sock.WriteToUDP(q, mcast)

			deadline := time.Now().Add(timeout)
			if dl, ok := ctx.Deadline(); ok && dl.Before(deadline) {
				deadline = dl
			}
			_ = sock.SetReadDeadline(deadline)
			buf := make([]byte, 4096)
			for time.Now().Before(deadline) && ctx.Err() == nil {
				n, src, rerr := sock.ReadFromUDP(buf)
				if rerr != nil {
					break
				}
				_, recs, derr := DecodePacket(buf[:n])
				if derr != nil {
					continue
				}
				fb := ""
				if src != nil && src.IP != nil {
					fb = src.IP.String()
				}
				for _, h := range ParseHubsFromRecords(recs, fb) {
					addHub(h)
				}
			}
		}
	}

	// Multicast replies reach the responder socket during the scan.
	if s != nil {
		now := time.Now()
		s.mu.RLock()
		for _, p := range s.peers {
			if now.Before(p.expiresAt) {
				addHub(p.hub)
			}
		}
		s.mu.RUnlock()
	}

	out := make([]DiscoveredHub, 0, len(found))
	for _, h := range found {
		out = append(out, h)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Name != out[j].Name {
			return out[i].Name < out[j].Name
		}
		return out[i].URL < out[j].URL
	})
	return out
}

func DefaultHostName() string {
	if h, err := os.Hostname(); err == nil {
		h = strings.TrimSuffix(strings.TrimSpace(h), ".local")
		if h != "" {
			return h
		}
	}
	return "wzyrm"
}
