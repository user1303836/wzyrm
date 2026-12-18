package api

import (
	"context"
	"errors"
	"log"
	"net"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/user1303836/wzyrm/internal/discovery"
)

type lanListener struct {
	mu      sync.Mutex
	enabled atomic.Bool
	bound   atomic.Pointer[net.TCPAddr]
	primary *net.TCPAddr
	server  *http.Server
	socket  net.Listener
	cancel  context.CancelFunc
}

// StartLAN keeps the desktop's loopback socket intact across Wi-Fi changes.
func (s *Server) StartLAN(ctx context.Context, primary net.Addr) {
	s.lan.mu.Lock()
	s.lan.primary, _ = primary.(*net.TCPAddr)
	s.lan.mu.Unlock()
	s.lan.enabled.Store(s.savedLANPreference(ctx))
	s.refreshLAN()
	go func() {
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				s.lan.mu.Lock()
				s.lan.primary = nil
				s.stopLANLocked()
				s.lan.mu.Unlock()
				return
			case <-ticker.C:
				if s.lan.enabled.Load() {
					s.refreshLAN()
				}
			}
		}
	}()
}

func (s *Server) LANAnnouncement() discovery.HubAnnouncement {
	addr := s.lan.bound.Load()
	if addr == nil {
		return discovery.HubAnnouncement{}
	}
	libID, _ := s.db.LibraryID(context.Background())
	host := discovery.DefaultHostName()
	return discovery.HubAnnouncement{
		InstanceName: host, HostName: host + ".local", IP: addr.IP.String(), Port: addr.Port,
		LibraryID: libID, Role: s.cfg.Server.Role, PairEnabled: true,
	}
}

func (s *Server) localLANURL() string {
	if addr := s.lan.bound.Load(); addr != nil {
		return "http://" + addr.String()
	}
	return ""
}

func (s *Server) refreshLAN() error {
	s.lan.mu.Lock()
	defer s.lan.mu.Unlock()
	return s.refreshLANLocked()
}

func (s *Server) refreshLANLocked() error {
	primary := s.lan.primary
	if !s.lan.enabled.Load() || primary == nil {
		s.stopLANLocked()
		return nil
	}
	ip := primary.IP.To4()
	if primary.IP.IsLoopback() || primary.IP.IsUnspecified() {
		ip = net.ParseIP(discovery.LocalLANIP()).To4()
	}
	if !ip.IsPrivate() {
		s.stopLANLocked()
		return nil
	}
	if current := s.lan.bound.Load(); current != nil && current.IP.Equal(ip) && current.Port == primary.Port {
		return nil
	}
	s.stopLANLocked()
	addr := &net.TCPAddr{IP: ip, Port: primary.Port}
	// An explicit wildcard or LAN bind already serves this address.
	if primary.IP.IsLoopback() {
		ln, err := net.ListenTCP("tcp4", addr)
		if err != nil {
			return err
		}
		ctx, cancel := context.WithCancel(context.Background())
		srv := &http.Server{
			Handler:           s.Handler(),
			ReadHeaderTimeout: 15 * time.Second,
			BaseContext:       func(net.Listener) context.Context { return ctx },
		}
		s.lan.server, s.lan.socket, s.lan.cancel = srv, ln, cancel
		go func() {
			if err := srv.Serve(ln); err != nil && !errors.Is(err, http.ErrServerClosed) && !errors.Is(err, net.ErrClosed) {
				log.Printf("local Wi-Fi: %v", err)
				s.lan.mu.Lock()
				if s.lan.server == srv {
					s.stopLANLocked()
				}
				s.lan.mu.Unlock()
			}
		}()
	}
	s.lan.bound.Store(addr)
	s.discovery.SetEnabled(true)
	return nil
}

func (s *Server) stopLANLocked() {
	s.discovery.SetEnabled(false)
	if s.lan.server != nil {
		_ = s.lan.socket.Close()
		s.lan.cancel() // Close hijacked WebSockets too.
		s.lan.server.SetKeepAlivesEnabled(false)
		// A paired client may be disabling Wi-Fi over this very connection.
		go func(srv *http.Server) {
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if err := srv.Shutdown(ctx); err != nil {
				_ = srv.Close()
			}
		}(s.lan.server)
		s.lan.server, s.lan.socket, s.lan.cancel = nil, nil, nil
	}
	s.lan.bound.Store(nil)
}
