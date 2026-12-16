package api

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

func eventReader(t *testing.T, s *Server, query string) func() model.Event {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	t.Cleanup(cancel)
	ts := httptest.NewServer(s.Handler())
	t.Cleanup(ts.Close)
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/api/v1/events?"+query, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.CloseNow() })
	return func() model.Event {
		t.Helper()
		var ev model.Event
		if err := wsjson.Read(ctx, conn, &ev); err != nil {
			t.Fatal(err)
		}
		return ev
	}
}

func TestEventReplayPagesThroughLiveBoundary(t *testing.T) {
	s, d := newTestServer(t)
	var backlog []*model.Event
	for range 502 {
		ev, err := d.AppendEvent(t.Context(), "prefs.updated", "test", nil)
		if err != nil {
			t.Fatal(err)
		}
		backlog = append(backlog, ev)
	}
	read := eventReader(t, s, "since_seq=0")
	for i, want := range backlog {
		got := read()
		if !got.Replayed || got.Seq != want.Seq {
			t.Fatalf("wanted replay %d, got %s seq %d", want.Seq, got.Type, got.Seq)
		}
		if i == 0 {
			s.bus.Publish(backlog[len(backlog)-1])
			s.bus.Publish(&model.Event{Type: "live"})
		}
	}
	if got := read(); got.Type != "live" {
		t.Fatalf("duplicate event after replay: %+v", got)
	}
}

func TestEventReplayMatchesChannelSubscription(t *testing.T) {
	s, d := newTestServer(t)
	_, unrelated, err := d.CreateChannel(t.Context(), db.CreateChannelInput{Name: "Elsewhere"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	global, err := d.AppendEvent(t.Context(), "prefs.updated", "test", nil)
	if err != nil {
		t.Fatal(err)
	}
	post := selectionFixture(t, s.Handler(), "in general")
	for _, channels := range []string{"general", "general,notes"} {
		t.Run(channels, func(t *testing.T) {
			read := eventReader(t, s, "since_seq=0&channels="+channels)
			if got := read(); got.Seq != global.Seq {
				t.Fatalf("expected a global event before the post, got %s in %q", got.Type, got.ChannelID)
			}
			if got := read(); got.ItemID != post.ID {
				t.Fatalf("missing subscribed post: %+v", got)
			}
			s.bus.Publish(unrelated)
			s.bus.Publish(&model.Event{Type: "live"})
			if got := read(); got.Type != "live" {
				t.Fatalf("unexpected event in filtered stream: %+v", got)
			}
		})
	}
}

func TestEventStreamCatchesOutOfOrderPublication(t *testing.T) {
	s, d := newTestServer(t)
	appendEvent := func() *model.Event {
		t.Helper()
		ev, err := d.AppendEvent(t.Context(), "prefs.updated", "test", nil)
		if err != nil {
			t.Fatal(err)
		}
		return ev
	}
	initial := appendEvent()
	read := eventReader(t, s, "since_seq=0")
	if got := read(); got.Seq != initial.Seq {
		t.Fatal(got)
	}
	first, second := appendEvent(), appendEvent()
	s.bus.Publish(second)
	s.bus.Publish(first)
	s.bus.Publish(&model.Event{Type: "live"})
	for _, expected := range []*model.Event{first, second} {
		if got := read(); got.Seq != expected.Seq {
			t.Fatalf("expected seq %d, received %d", expected.Seq, got.Seq)
		}
	}
	if got := read(); got.Type != "live" {
		t.Fatalf("duplicate delayed event: %+v", got)
	}
	s.bus.Publish(&model.Event{Type: "library.restored"})
	s.bus.Publish(&model.Event{Type: "item.created", Seq: 1})
	s.bus.Publish(&model.Event{Type: "live"})
	if read().Type != "library.restored" || read().Type != "item.created" {
		t.Fatal("old sequence suppressed the first save in the restored library")
	}
}

func TestLiveOnlyEventsStartAtHandshake(t *testing.T) {
	s, d := newTestServer(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	appendEvent := func() *model.Event {
		t.Helper()
		ev, err := d.AppendEvent(ctx, "prefs.updated", "test", nil)
		if err != nil {
			t.Fatal(err)
		}
		return ev
	}
	appendEvent()
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/api/v1/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	if err := wsjson.Write(ctx, conn, model.Event{Type: "agent.status"}); err != nil {
		t.Fatal(err)
	}
	read := func() model.Event {
		t.Helper()
		var ev model.Event
		if err := wsjson.Read(ctx, conn, &ev); err != nil {
			t.Fatal(err)
		}
		return ev
	}
	if got := read(); got.Type != "agent.status" {
		t.Fatalf("unrequested history: %+v", got)
	}
	first, second := appendEvent(), appendEvent()
	s.bus.Publish(second)
	s.bus.Publish(first)
	s.bus.Publish(&model.Event{Type: "live"})
	if got := read(); got.Seq != first.Seq {
		t.Fatalf("lost the first live save, got seq %d, want %d", got.Seq, first.Seq)
	}
	if read().Seq != second.Seq || read().Type != "live" {
		t.Fatal("unexpected duplicate or missing save")
	}
}
