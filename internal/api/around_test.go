package api

import (
	"encoding/json"
	"net/http"
	"testing"

	"github.com/user1303836/wzyrm/internal/db"
)

func TestListItemsAroundAPI(t *testing.T) {
	srv, database := newTestServer(t)
	h := srv.Handler()
	ctx := t.Context()
	token := func(scope string) map[string]string {
		t.Helper()
		raw, _, err := database.CreateAPIToken(ctx, "timeline", []string{scope}, "test")
		if err != nil {
			t.Fatal(err)
		}
		return map[string]string{"Authorization": "Bearer " + raw}
	}
	read := token("channels:read")
	write := token("items:write:general")
	create := func(slug string, fixture bool) string {
		t.Helper()
		channel, err := database.GetChannel(ctx, slug)
		if err != nil {
			t.Fatal(err)
		}
		in := db.CreateItemInput{ChannelID: channel.ID, Body: "Studio session #reference", SourceDevice: "Laptop"}
		if fixture {
			in.Attachments = []db.CreateAttachmentInput{{Kind: "image", StorageMode: "linked", LinkedPath: t.TempDir() + "/unavailable.png", Filename: "unavailable.png", MimeType: "image/png"}}
		}
		item, _, err := database.CreateItem(ctx, in)
		if err != nil {
			t.Fatal(err)
		}
		return item.ID
	}
	create("notes", false)
	before := create("audio", false)
	anchor := create("general", true)
	removed := create("general", false)
	after := create("notes", false)
	create("audio", false)
	if _, err := database.SoftDeleteItem(ctx, removed, "me"); err != nil {
		t.Fatal(err)
	}
	path := func(id string) string { return "/api/v1/items/" + id + "/around" }
	get := func(url string, headers map[string]string, want int) db.ItemsAround {
		t.Helper()
		rec := doReq(h, http.MethodGet, url, nil, headers)
		if rec.Code != want {
			t.Fatalf("%s returned %d, want %d: %s", url, rec.Code, want, rec.Body.String())
		}
		var page db.ItemsAround
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
			t.Fatal(err)
		}
		return page
	}
	get(path("missing"), read, 404)
	get(path(removed), read, 404)
	get(path(anchor), write, 403)
	get(path("missing"), write, 403)

	page := get(path(anchor), read, 200)
	if page.WindowSec != 3600 || page.Anchor.ID != anchor || len(page.Items) != 5 || page.BeforeCount != 2 || page.AfterCount != 2 || page.HasEarlier || page.HasLater {
		t.Fatalf("unexpected default window: %+v", page)
	}
	if len(page.Anchor.Attachments) != 1 || !page.Anchor.Attachments[0].SourceOffline || !page.Items[2].Attachments[0].SourceOffline {
		t.Fatalf("missing offline state: %+v", page.Anchor)
	}
	page = get(path(anchor)+"?window_sec=900&limit=3", read, 200)
	if page.WindowSec != 900 || page.BeforeCount != 1 || page.AfterCount != 1 || !page.HasEarlier || !page.HasLater ||
		len(page.Items) != 3 || page.Items[0].ID != before || page.Items[1].ID != anchor || page.Items[2].ID != after ||
		page.Items[0].ChannelSlug != "audio" || page.Items[2].ChannelSlug != "notes" || page.Items[2].SourceDevice != "Laptop" {
		t.Fatalf("unexpected clipped window: %+v", page)
	}
	for query, want := range map[string]int64{"?window_sec=oops": 3600, "?window_sec=2": 60, "?window_sec=99999999999999999999999": 30 * 86400} {
		if got := get(path(anchor)+query, read, 200).WindowSec; got != want {
			t.Errorf("%s: window=%d want %d", query, got, want)
		}
	}
	if _, err := database.SoftDeleteItem(ctx, anchor, "me"); err != nil {
		t.Fatal(err)
	}
	get(path(anchor), read, 404)
}
