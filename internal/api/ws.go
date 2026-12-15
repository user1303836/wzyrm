package api

import (
	"context"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

func (s *Server) handleEventsLog(w http.ResponseWriter, r *http.Request) {
	if _, ok := requireScope(w, r, "channels:read"); !ok {
		return
	}
	sinceSeq, _ := strconv.ParseInt(r.URL.Query().Get("since_seq"), 10, 64)
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	channelID := r.URL.Query().Get("channel_id")
	if channelID != "" {
		if id, _, err := s.db.ResolveChannel(r.Context(), channelID); err == nil {
			channelID = id
		}
	}
	evs, err := s.db.ListEventsSince(r.Context(), sinceSeq, channelID, limit)
	if err != nil {
		mapDBError(w, err)
		return
	}
	writeJSON(w, http.StatusOK, evs)
}

type eventStream struct {
	deviceID string
	tokenID  string
	cancel   context.CancelFunc
}

func (s *Server) revokeEventStreams(deviceID, tokenID string) {
	s.streamMu.Lock()
	defer s.streamMu.Unlock()
	for stream := range s.streams {
		if stream.deviceID == deviceID && stream.tokenID == tokenID {
			stream.cancel()
		}
	}
}

func (s *Server) handleEventsWS(w http.ResponseWriter, r *http.Request) {
	auth, ok := requireScope(w, r, "channels:read")
	if !ok {
		return
	}

	if origin := r.Header.Get("Origin"); origin != "" && !s.isTrustedOrigin(origin, r) {
		writeError(w, http.StatusForbidden, "origin not allowed")
		return
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		OriginPatterns: s.wsOriginPatterns(r),
	})
	if err != nil {
		return
	}
	defer conn.CloseNow()

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	if auth.IsDevice || auth.IsToken {
		stream := &eventStream{deviceID: auth.DeviceID, tokenID: auth.TokenID, cancel: cancel}
		s.streamMu.Lock()
		if s.streams == nil {
			s.streams = make(map[*eventStream]struct{})
		}
		s.streams[stream] = struct{}{}
		s.streamMu.Unlock()
		defer func() {
			s.streamMu.Lock()
			delete(s.streams, stream)
			s.streamMu.Unlock()
		}()
		// Revocation may have finished between HTTP authentication and registration.
		if _, _, ok := s.authenticate(r); !ok {
			return
		}
	}

	// Optional channel filter (accepts IDs or slugs)
	var filterIDs []string
	if rawChs := strings.TrimSpace(r.URL.Query().Get("channels")); rawChs != "" {
		for _, tok := range strings.Split(rawChs, ",") {
			tok = strings.TrimSpace(tok)
			if tok == "" {
				continue
			}
			if id, _, err := s.db.ResolveChannel(ctx, tok); err == nil {
				filterIDs = append(filterIDs, id)
			} else {
				filterIDs = append(filterIDs, tok)
			}
		}
	}

	sub := s.bus.Subscribe(filterIDs, 128)
	defer s.bus.Unsubscribe(sub)

	// Replay missed events if client provides since_seq
	var lastSentSeq int64
	if rawSince := r.URL.Query().Get("since_seq"); rawSince != "" {
		if sinceSeq, err := strconv.ParseInt(rawSince, 10, 64); err == nil && sinceSeq >= 0 {
			chFilter := ""
			if len(filterIDs) == 1 {
				chFilter = filterIDs[0]
			}
			missed, err := s.db.ListEventsSince(ctx, sinceSeq, chFilter, 500)
			if err == nil {
				for _, ev := range missed {
					ev.Replayed = true
					if err := wsjson.Write(ctx, conn, ev); err != nil {
						return
					}
					if ev.Seq > lastSentSeq {
						lastSentSeq = ev.Seq
					}
				}
			}
		}
	}

	// Reader goroutine: listens for pings/close AND ephemeral agent.status frames (for Hermes / external agents)
	go func() {
		defer cancel()
		for {
			_, data, err := conn.Read(ctx)
			if err != nil {
				return
			}
			var incoming struct {
				Type      string  `json:"type"`
				ChannelID string  `json:"channel_id"`
				ThreadID  *string `json:"thread_id"`
				Agent     string  `json:"agent"`
				Status    string  `json:"status"` // "working" | "idle" | "blocked"
				Detail    string  `json:"detail"`
			}
			if err := json.Unmarshal(data, &incoming); err != nil {
				continue
			}
			if incoming.Type == "agent.status" && ctx.Err() == nil {
				s.bus.Publish(&model.Event{
					Seq:       0, // ephemeral transient frame
					Type:      "agent.status",
					ChannelID: incoming.ChannelID,
					ThreadID:  incoming.ThreadID,
					ActorID:   auth.ActorID,
					Timestamp: time.Now().UTC(),
					Payload: map[string]string{
						"agent":  incoming.Agent,
						"status": incoming.Status,
						"detail": incoming.Detail,
					},
				})
			}
		}
	}()

	heartbeat := time.NewTicker(30 * time.Second)
	defer heartbeat.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-heartbeat.C:
			pctx, pcancel := context.WithTimeout(ctx, 5*time.Second)
			err := conn.Ping(pctx)
			pcancel()
			if err != nil {
				return
			}
		case ev, open := <-sub.C:
			if !open || ctx.Err() != nil {
				return
			}
			if ev.Type == "backup.updated" && !db.TokenHasScope(auth.Scopes, "*") {
				continue
			}
			if ev.Seq > 0 && ev.Seq <= lastSentSeq {
				continue
			}
			if ev.Seq > lastSentSeq {
				lastSentSeq = ev.Seq
			}
			wctx, wcancel := context.WithTimeout(ctx, 10*time.Second)
			err := wsjson.Write(wctx, conn, ev)
			wcancel()
			if err != nil {
				return
			}
		}
	}
}
