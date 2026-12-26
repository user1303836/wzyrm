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

	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()

	// Optional channel filter (accepts IDs or slugs; includes full merge redirect lineage
	// so since_seq replay across chained merges never drops pre-merge or intermediate events).
	var filterIDs []string
	if rawChs := strings.TrimSpace(r.URL.Query().Get("channels")); rawChs != "" {
		seen := make(map[string]bool)
		addFilterID := func(id string) {
			if id != "" && !seen[id] {
				seen[id] = true
				filterIDs = append(filterIDs, id)
			}
		}
		for _, tok := range strings.Split(rawChs, ",") {
			tok = strings.TrimSpace(tok)
			if tok == "" {
				continue
			}
			if ids, err := s.db.ChannelLineageIDs(ctx, tok); err == nil {
				for _, id := range ids {
					addFilterID(id)
				}
			} else {
				addFilterID(tok)
			}
		}
	}

	sub := s.bus.Subscribe(filterIDs, 128)
	defer s.bus.Unsubscribe(sub)

	if len(filterIDs) > 0 {
		filterIDs = append(filterIDs, "") // The live bus also delivers global events.
	}
	// Capture the live boundary before the client can publish its first save.
	latest, err := s.db.LatestSeq(ctx)
	if err != nil {
		mapDBError(w, err)
		return
	}
	cursor, err := strconv.ParseInt(r.URL.Query().Get("since_seq"), 10, 64)
	if err != nil || cursor < 0 {
		cursor = latest
	}

	conn, err := websocket.Accept(w, r, &websocket.AcceptOptions{
		OriginPatterns: s.wsOriginPatterns(r),
	})
	if err != nil {
		return
	}
	defer conn.CloseNow()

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
		// Revocation or scope downgrade may have finished between HTTP auth and registration.
		if freshAuth, failure := s.authenticate(r); failure != nil || !db.TokenHasScope(freshAuth.Scopes, "channels:read") {
			return
		}
	}

	hasFilterID := func(id string) bool {
		for _, existing := range filterIDs {
			if existing == id {
				return true
			}
		}
		return false
	}

	expandMergedChannel := func(ev model.Event) bool {
		if ev.Type != "channel.merged" || len(filterIDs) == 0 {
			return false
		}
		var targetID string
		var sourceIDs []string
		switch p := ev.Payload.(type) {
		case model.ChannelMergedPayload:
			targetID = p.TargetChannel.ID
			sourceIDs = p.SourceIDs
		case *model.ChannelMergedPayload:
			if p != nil {
				targetID = p.TargetChannel.ID
				sourceIDs = p.SourceIDs
			}
		case map[string]any:
			if tc, ok := p["target_channel"].(map[string]any); ok {
				targetID, _ = tc["id"].(string)
			}
			if raw, ok := p["source_ids"].([]any); ok {
				for _, item := range raw {
					if id, ok := item.(string); ok {
						sourceIDs = append(sourceIDs, id)
					}
				}
			}
		}
		if targetID == "" {
			return false
		}
		for _, sid := range sourceIDs {
			if hasFilterID(sid) || s.bus.HasChannel(sub, sid) {
				expanded := false
				if !s.bus.HasChannel(sub, targetID) {
					s.bus.AddChannel(sub, targetID)
				}
				if !hasFilterID(targetID) {
					filterIDs = append(filterIDs, targetID)
					expanded = true
				}
				return expanded
			}
		}
		return false
	}

	send := func(ev model.Event) (bool, error) {
		switch ev.Type {
		case "backup.updated", "import.progress", "import.batch_committed", "import.rolled_back":
			if !db.TokenHasScope(auth.Scopes, "*") {
				return false, nil
			}
		}
		expanded := expandMergedChannel(ev)
		wctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		return expanded, wsjson.Write(wctx, conn, ev)
	}
	replay := func(through int64) error {
		const page = 500
		for cursor < through {
			missed, err := s.db.ListEventRange(ctx, cursor, through, filterIDs, page)
			if err != nil {
				return err
			}
			restarted := false
			for _, ev := range missed {
				ev.Replayed = true
				expanded, err := send(ev)
				if err != nil {
					return err
				}
				cursor = ev.Seq
				if expanded {
					restarted = true
					break
				}
			}
			if restarted {
				continue
			}
			if len(missed) < page {
				break
			}
		}
		cursor = through
		return nil
	}
	if replay(latest) != nil {
		return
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
		case <-sub.Missed:
			through, err := s.db.LatestSeq(ctx)
			if err != nil || cursor < 0 || (through > cursor && replay(through) != nil) {
				return
			}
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
			if ev.Type == "library.restored" {
				cursor = -1
			}
			if ev.Seq > 0 {
				if ev.Seq <= cursor {
					continue
				}
				// Concurrent requests can publish in a different order than they commit.
				if cursor >= 0 && ev.Seq > cursor+1 && replay(ev.Seq-1) != nil {
					return
				}
				cursor = ev.Seq
			}
			if _, err := send(ev); err != nil {
				return
			}
		}
	}
}
