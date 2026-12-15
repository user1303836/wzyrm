package api

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

func TestUsageAPIRespectsReadScopesBeforeLimitAndSearch(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	headers := func(name string, scopes ...string) map[string]string {
		return map[string]string{"Authorization": "Bearer " + createTokenForTest(t, h, name, scopes)}
	}
	reader := headers("reader", "channels:read")
	general := headers("general", "items:read:general", "search:read")
	writer := headers("writer", "items:write:general")
	post := selectionFixture(t, h, "Studio notes", "wrong.png", "mix.wav")
	ch, err := d.GetChannel(t.Context(), "notes")
	if err != nil {
		t.Fatal(err)
	}
	private, _, err := d.CreateItem(t.Context(), db.CreateItemInput{ChannelID: ch.ID, Body: "Private"})
	if err != nil {
		t.Fatal(err)
	}
	file := post.Attachments[1]
	now := time.Now().UTC()
	record := func(auth map[string]string, id, att, action string, days, want int) {
		t.Helper()
		body, _ := json.Marshal(map[string]any{
			"item_id": id, "attachment_id": att, "action": action,
			"source_device": "Laptop", "used_at": now.AddDate(0, 0, -days),
		})
		rec := doReq(h, http.MethodPost, "/api/v1/usage", bytes.NewReader(body), auth)
		if rec.Code != want {
			t.Fatalf("record %s: %d %s, want %d", action, rec.Code, rec.Body, want)
		}
	}
	record(general, post.ID, file.ID, "drag", 3, 201)
	record(reader, post.ID, file.ID, "copy", 12, 201)
	record(reader, private.ID, "", "download", 1, 201)
	record(general, private.ID, "", "share", 1, 403)
	record(writer, post.ID, file.ID, "copy", 0, 403)
	record(general, post.ID, file.ID, "delete", 1, 400)
	record(reader, private.ID, file.ID, "drag", 0, 404)

	list := func(auth map[string]string, query string, want int) []model.Item {
		t.Helper()
		rec := doReq(h, http.MethodGet, "/api/v1/usage"+query, nil, auth)
		var items []model.Item
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &items) != nil || len(items) != want {
			t.Fatalf("%s: %d %s, want %d results", query, rec.Code, rec.Body, want)
		}
		return items
	}
	got := list(general, "?limit=1", 1)[0]
	if got.ID != post.ID || got.LastUsed == nil || got.LastUsed.Action != "drag" || got.LastUsed.SourceDevice != "Laptop" ||
		got.LastUsed.AttachmentID != file.ID || !got.LastUsed.UsedAt.Equal(now.AddDate(0, 0, -3)) || len(got.Attachments) != 2 {
		t.Fatalf("missing hydrated history: %+v", got)
	}
	list(reader, "", 2)
	list(headers("scoped reader", "channels:read", "items:read:general"), "", 1)
	list(reader, "?action=copy&channel=general", 1)
	list(general, "?channel=notes", 0)
	list(general, "?q=type%3Aimage", 0)
	if rec := doReq(h, "GET", "/api/v1/usage", nil, writer); rec.Code != 403 {
		t.Fatal(rec.Code, rec.Body)
	}
	for query, count := range map[string]int{"used:true": 1, "used:7d": 1, "used:drag": 1, "used:true in:#notes": 0, "action:download": 0} {
		rec := doReq(h, "GET", "/api/v1/search?page=1&q="+url.QueryEscape(query), nil, general)
		var page struct {
			Results []model.Item
			Total   int `json:"total_count"`
		}
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &page) != nil || len(page.Results) != count || page.Total != count ||
			(count == 1 && (page.Results[0].ID != post.ID || page.Results[0].LastUsed == nil || page.Results[0].LastUsed.AttachmentID != file.ID)) {
			t.Errorf("%s: %d %s", query, rec.Code, rec.Body)
		}
	}
	if _, _, err := d.DeleteAttachment(t.Context(), file.ID, "test"); err != nil {
		t.Fatal(err)
	}
	list(general, "", 0)
	record(general, post.ID, file.ID, "copy", 0, 404)
	if _, err := d.SoftDeleteItem(t.Context(), private.ID, "test"); err != nil {
		t.Fatal(err)
	}
	list(reader, "", 0)
	record(reader, private.ID, "", "open_with", 0, 404)
}

func TestURLSearchAPIAndUsageDefaults(t *testing.T) {
	s, d := newTestServer(t)
	h := s.Handler()
	ch, err := d.GetChannel(t.Context(), "general")
	if err != nil {
		t.Fatal(err)
	}
	post, _, err := d.CreateItem(t.Context(), db.CreateItemInput{
		ChannelID: ch.ID, Body: "Remember the filter envelope",
		ArchivedLink: &model.LinkEmbed{URL: "https://short.example/video", CanonicalURL: "https://www.youtube.com/watch?v=AbC&utm_medium=share"},
	})
	if err != nil {
		t.Fatal(err)
	}
	before := time.Now()
	sub := s.bus.Subscribe(nil, 5)
	defer s.bus.Unsubscribe(sub)
	for _, tc := range []struct {
		fields string
		status int
	}{
		{",", 400},
		{`,"library_id":"wrong-hub"`, 409},
		{`,"used_at":"yesterday"`, 400},
		{"", 201},
	} {
		body := `{"item_id":"` + post.ID + `","action":"copy"` + tc.fields + "}"
		rec := doReq(h, http.MethodPost, "/api/v1/usage", bytes.NewBufferString(body), nil)
		if rec.Code != tc.status {
			t.Fatalf("POST %s: %d %s", body, rec.Code, rec.Body)
		}
	}
	if len(sub.C) != 1 {
		t.Fatalf("expected one usage refresh, got %d", len(sub.C))
	}
	if event := <-sub.C; event.Type != "usage.updated" || event.Seq != 0 || event.ItemID != "" || event.ChannelID != "" || event.Payload != nil {
		t.Errorf("usage refresh exposed event data: %+v", event)
	}
	for video, count := range map[string]int{"AbC": 1, "abc": 0, "AbC2": 0} {
		q := "used:7d url:http://youtube.com/watch/?utm_source=hn&v=" + video + "&t=20"
		rec := doReq(h, http.MethodGet, "/api/v1/search?q="+url.QueryEscape(q), nil, nil)
		var page struct{ Results []model.Item }
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &page) != nil || len(page.Results) != count {
			t.Fatalf("GET %q: %d %s", q, rec.Code, rec.Body)
		}
		if count == 1 {
			got := page.Results[0]
			if got.ID != post.ID || got.MatchContext == nil || got.MatchContext.LinkID != post.Links[0].ID ||
				got.LastUsed == nil || got.LastUsed.UsedAt.Before(before) || got.LastUsed.UsedAt.After(time.Now()) {
				t.Errorf("missing page or last use: %+v", got)
			}
		}
	}
}
