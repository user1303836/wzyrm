package api

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

func TestChannelReorderBroadcastAndReplay(t *testing.T) {
	s, d := newTestServer(t)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	created, first, err := d.CreateChannel(ctx, db.CreateChannelInput{Name: "Sketches"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	general, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(s.Handler())
	defer ts.Close()
	conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(ts.URL, "http")+"/api/v1/events?since_seq=0", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.CloseNow()
	var ready model.Event
	if err := wsjson.Read(ctx, conn, &ready); err != nil || ready.Seq != first.Seq {
		t.Fatalf("waiting for subscription: %+v %v", ready, err)
	}
	body := `{"channel_id":"` + created.ID + `","category_id":null,"before_id":"` + general.ID + `"}`
	rec := doReq(s.Handler(), "POST", "/api/v1/channels/reorder", strings.NewReader(body), map[string]string{"X-Wzyrm-Client": "tablet"})
	if rec.Code != 200 {
		t.Fatalf("reorder: %d %s", rec.Code, rec.Body)
	}
	var live model.Event
	if err := wsjson.Read(ctx, conn, &live); err != nil {
		t.Fatal(err)
	}
	events, err := d.ListEventsSince(ctx, first.Seq, "", 10)
	if err != nil || len(events) != 1 || events[0].Seq != live.Seq || live.ClientID != "tablet" || live.Replayed {
		t.Fatalf("events: %+v, live %+v, %v", events, live, err)
	}
	for _, ev := range append(events, live) {
		raw, _ := json.Marshal(ev.Payload)
		var move db.ChannelMove
		if ev.Type != "channels.reordered" || ev.ChannelID != created.ID || json.Unmarshal(raw, &move) != nil ||
			move.ChannelID != created.ID || move.CategoryID != nil || move.BeforeID != general.ID {
			t.Fatalf("unexpected reorder event: %+v", ev)
		}
	}
	channels, err := d.ListChannels(ctx)
	if err != nil || channels[1].ID != created.ID || channels[2].ID != general.ID {
		t.Fatalf("saved order: %+v, %v", channels, err)
	}
}

func TestChannelReorderRejectsInvalidMoves(t *testing.T) {
	s, d := newTestServer(t)
	ctx := t.Context()
	channels, err := d.ListChannels(ctx)
	if err != nil {
		t.Fatal(err)
	}
	group, err := d.CreateCategory(ctx, "Empty", 0)
	if err != nil {
		t.Fatal(err)
	}
	readOnly, _, err := d.CreateAPIToken(ctx, "watch", []string{"channels:read"}, "test")
	if err != nil {
		t.Fatal(err)
	}
	scratch, id, next := channels[0].ID, channels[1].ID, channels[2].ID
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{}`, 400},
		{`{"channel_id":"` + id + `","before_id":"` + id + `"}`, 400},
		{`{"channel_id":"missing"}`, 404},
		{`{"channel_id":"` + id + `","category_id":"missing"}`, 404},
		{`{"channel_id":"` + scratch + `","category_id":"` + group.ID + `"}`, 404},
		{`{"channel_id":"` + id + `","before_id":"` + scratch + `"}`, 409},
		{`{"channel_id":"` + id + `","category_id":"` + group.ID + `","before_id":"` + next + `"}`, 409},
		{`{"channel_id":"` + id + `"}`, 403},
	} {
		var headers map[string]string
		if tc.status == 403 {
			headers = map[string]string{"Authorization": "Bearer " + readOnly}
		}
		rec := doReq(s.Handler(), "POST", "/api/v1/channels/reorder", strings.NewReader(tc.body), headers)
		if rec.Code != tc.status {
			t.Errorf("%s: got %d %s, want %d", tc.body, rec.Code, rec.Body, tc.status)
		}
	}
	if events, err := d.ListEventsSince(ctx, 0, "", 10); err != nil || len(events) != 0 {
		t.Fatalf("invalid move published events: %+v, %v", events, err)
	}
}
