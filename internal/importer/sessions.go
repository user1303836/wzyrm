package importer

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"sync"
	"time"
)

const DefaultSessionTTL = 30 * time.Minute

type SessionInfo struct {
	SessionID               string       `json:"session_id"`
	Provider                string       `json:"provider"`
	Mode                    string       `json:"mode"`
	Account                 *AccountInfo `json:"account,omitempty"`
	ApplicationID           string       `json:"application_id,omitempty"`
	InviteURL               string       `json:"invite_url,omitempty"`
	InviteURLPrivateThreads string       `json:"invite_url_private_threads,omitempty"`
	MessageContentEnabled   *bool        `json:"message_content_enabled,omitempty"`
	ExpiresAt               time.Time    `json:"expires_at"`
}

type SessionSnapshot struct {
	Info  SessionInfo
	Token string `json:"-"`
}

func (s SessionSnapshot) String() string {
	return fmt.Sprintf("SessionSnapshot{id=%s provider=%s mode=%s}", s.Info.SessionID, s.Info.Provider, s.Info.Mode)
}

func (s SessionSnapshot) GoString() string { return s.String() }

type ramSession struct {
	info     SessionInfo
	token    []byte
	lastUsed time.Time
	pinned   int
}

func (s *ramSession) wipe() {
	clear(s.token)
	s.token = nil
}

// SessionStore holds live provider tokens strictly in RAM with sliding TTL and active-job keepalive.
type SessionStore struct {
	mu       sync.Mutex
	ttl      time.Duration
	now      func() time.Time
	sessions map[string]*ramSession
}

func NewSessionStore(ttl time.Duration) *SessionStore {
	if ttl <= 0 {
		ttl = DefaultSessionTTL
	}
	return &SessionStore{
		ttl:      ttl,
		now:      time.Now,
		sessions: make(map[string]*ramSession),
	}
}

func (s *SessionStore) SetClock(fn func() time.Time) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if fn != nil {
		s.now = fn
	} else {
		s.now = time.Now
	}
}

func newRandomHexID(prefix string) string {
	var b [16]byte
	_, _ = rand.Read(b[:])
	return prefix + hex.EncodeToString(b[:])
}

func (s *SessionStore) Create(provider, mode, token string, probe ProbeResult) SessionInfo {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now().UTC()
	id := newRandomHexID("impsess_")
	tokCopy := make([]byte, len(token))
	copy(tokCopy, token)

	var acct *AccountInfo
	if probe.Account != nil {
		cp := *probe.Account
		acct = &cp
	}
	var mce *bool
	if probe.MessageContentEnabled != nil {
		v := *probe.MessageContentEnabled
		mce = &v
	}

	info := SessionInfo{
		SessionID:               id,
		Provider:                provider,
		Mode:                    mode,
		Account:                 acct,
		ApplicationID:           probe.ApplicationID,
		InviteURL:               probe.InviteURL,
		InviteURLPrivateThreads: probe.InviteURLPrivateThreads,
		MessageContentEnabled:   mce,
		ExpiresAt:               now.Add(s.ttl),
	}
	s.sessions[id] = &ramSession{
		info:     info,
		token:    tokCopy,
		lastUsed: now,
	}
	return info
}

func (s *SessionStore) Get(id string) (SessionSnapshot, bool) {
	if id == "" {
		return SessionSnapshot{}, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()

	sess, ok := s.sessions[id]
	if !ok {
		return SessionSnapshot{}, false
	}
	now := s.now().UTC()
	if sess.pinned <= 0 && !now.Before(sess.info.ExpiresAt) {
		sess.wipe()
		delete(s.sessions, id)
		return SessionSnapshot{}, false
	}
	sess.lastUsed = now
	sess.info.ExpiresAt = now.Add(s.ttl)
	return SessionSnapshot{
		Info:  sess.info,
		Token: string(sess.token),
	}, true
}

func (s *SessionStore) Has(id string) bool {
	if id == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[id]
	if !ok {
		return false
	}
	now := s.now().UTC()
	if sess.pinned <= 0 && !now.Before(sess.info.ExpiresAt) {
		sess.wipe()
		delete(s.sessions, id)
		return false
	}
	return true
}

func (s *SessionStore) Touch(id string) bool {
	if id == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[id]
	if !ok {
		return false
	}
	now := s.now().UTC()
	if sess.pinned <= 0 && !now.Before(sess.info.ExpiresAt) {
		sess.wipe()
		delete(s.sessions, id)
		return false
	}
	sess.lastUsed = now
	sess.info.ExpiresAt = now.Add(s.ttl)
	return true
}

func (s *SessionStore) Pin(id string) bool {
	if id == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[id]
	if !ok {
		return false
	}
	now := s.now().UTC()
	if sess.pinned <= 0 && !now.Before(sess.info.ExpiresAt) {
		sess.wipe()
		delete(s.sessions, id)
		return false
	}
	sess.pinned++
	sess.lastUsed = now
	sess.info.ExpiresAt = now.Add(s.ttl)
	return true
}

func (s *SessionStore) Unpin(id string) {
	if id == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[id]
	if !ok {
		return
	}
	if sess.pinned > 0 {
		sess.pinned--
	}
	now := s.now().UTC()
	sess.lastUsed = now
	sess.info.ExpiresAt = now.Add(s.ttl)
}

func (s *SessionStore) Delete(id string) {
	if id == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if sess, ok := s.sessions[id]; ok {
		sess.wipe()
		delete(s.sessions, id)
	}
}

func (s *SessionStore) DeleteIfUnpinned(id string) bool {
	if id == "" {
		return false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess, ok := s.sessions[id]
	if !ok || sess.pinned > 0 {
		return false
	}
	sess.wipe()
	delete(s.sessions, id)
	return true
}

func (s *SessionStore) Sweep() int {
	s.mu.Lock()
	defer s.mu.Unlock()

	now := s.now().UTC()
	removed := 0
	for id, sess := range s.sessions {
		if sess.pinned > 0 {
			sess.info.ExpiresAt = now.Add(s.ttl)
			continue
		}
		if !now.Before(sess.info.ExpiresAt) {
			sess.wipe()
			delete(s.sessions, id)
			removed++
		}
	}
	return removed
}

func (s *SessionStore) WipeAll() {
	s.mu.Lock()
	defer s.mu.Unlock()
	for id, sess := range s.sessions {
		sess.wipe()
		delete(s.sessions, id)
	}
}

func (s *SessionStore) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.sessions)
}

func (s *SessionStore) StartSweeper(ctx context.Context) {
	go func() {
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				s.WipeAll()
				return
			case <-ticker.C:
				s.Sweep()
			}
		}
	}()
}
