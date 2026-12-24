package api

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/model"
)

func workspaceHeaders(t *testing.T, database *db.DB, scopes ...string) map[string]string {
	t.Helper()
	token, _, err := database.CreateAPIToken(t.Context(), "workspace", scopes, "browser")
	if err != nil {
		t.Fatal(err)
	}
	return map[string]string{"Authorization": "Bearer " + token, "Content-Type": "application/json"}
}

func TestLookupLink(t *testing.T) {
	srv, d := newTestServer(t)
	h := srv.Handler()
	ctx := t.Context()
	save := func(slug, body string, archive *model.LinkEmbed) *model.Item {
		t.Helper()
		ch, err := d.GetChannel(ctx, slug)
		if err != nil {
			t.Fatal(err)
		}
		item, _, err := d.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Body: body, Tags: []string{"field"}, ArchivedLink: archive})
		if err != nil {
			t.Fatal(err)
		}
		return item
	}
	const page = "https://example.org/Watch?v=abc&lang=en"
	original := save("general", "http://www.EXAMPLE.org:80/Watch/?lang=en&v=abc&utm_medium=social&UTM_source=news&gclid=x&fbclid=y&igshid=z&t=32&s=88#clip\n\nRevisit contrast", nil)
	canonical := save("notes", "Reading notes", &model.LinkEmbed{URL: "https://short.test/3", CanonicalURL: page, Title: "Lens"})
	body := save("general", "Also see <HTTPS://example.org/Watch?v=abc&lang=en#part>", &model.LinkEmbed{URL: "https://other.test/2", Title: "Unrelated"})
	deleted := save("notes", page, nil)
	if _, err := d.SoftDeleteItem(ctx, deleted.ID, "me"); err != nil {
		t.Fatal(err)
	}
	save("general", "https://example.org/Watch?v=def&lang=en", nil)
	save("general", "https://example.org/watch?lang=en&v=abc", nil)
	lookup := func(raw string, status int, scopes ...string) []db.LinkMatch {
		t.Helper()
		rec := doReq(h, "GET", "/api/v1/links/lookup?url="+url.QueryEscape(raw), nil, workspaceHeaders(t, d, scopes...))
		if rec.Code != status {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		if status != 200 {
			return nil
		}
		var data struct {
			Saved   bool
			Matches []db.LinkMatch
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &data); err != nil || data.Matches == nil || data.Saved != (len(data.Matches) != 0) {
			t.Fatalf("bad response: %s", rec.Body)
		}
		return data.Matches
	}
	all := lookup(page+"&utm_campaign=q#heading", 200, "items:read")
	if len(all) != 3 || all[0].ItemID != body.ID || all[1].ItemID != canonical.ID || all[2].ItemID != original.ID ||
		all[0].Title != "" || all[1].Title != "Lens" || all[1].ChannelName == "" || all[1].ChannelSlug != "notes" ||
		all[2].CreatedAt == "" || strings.Join(all[2].Tags, ",") != "field" || all[2].Body != original.Body {
		t.Fatalf("unexpected matches: %+v", all)
	}
	if got := lookup("http://www.short.test/3/", 200, "channels:read:notes"); len(got) != 1 || got[0].URL != "https://short.test/3" {
		t.Fatal(got)
	}
	if got := lookup(page, 200, "channels:read", "items:read:general"); len(got) != 2 || got[0].ItemID != body.ID || got[1].ItemID != original.ID {
		t.Fatal(got)
	}
	for _, raw := range []string{"https://example.org/Watch", "https://example.org/Watch?lang=en&v=xyz", "https://short.test/3"} {
		if got := lookup(raw, 200, "items:read:general"); len(got) != 0 {
			t.Fatal(got)
		}
	}
	lookup(page, 403, "items:write:notes")
	lookup("file:///bad", 400, "channels:read")
	lookup("https://user:secret@example.org/Watch", 400, "items:read")
	lookup("https://example.org/"+strings.Repeat("a", 16384), 400, "items:read")
	lookup("", 400, "items:read:*")
	var newest *model.Item
	for range 12 {
		newest = save("notes", page, nil)
	}
	if got := lookup(page, 200, "channels:read"); len(got) != 10 || got[0].ItemID != newest.ID {
		t.Fatal(got)
	}
	if got := lookup(page, 200, "items:read:general"); len(got) != 2 {
		t.Fatal(got)
	}
}

func TestLookupLinkDistinguishesReadableCopyFromBareLink(t *testing.T) {
	srv, d := newTestServer(t)
	h := srv.Handler()
	ctx := t.Context()
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	const bareURL = "https://example.org/bare-only"
	if _, _, err := d.CreateItem(ctx, db.CreateItemInput{
		ChannelID:    ch.ID,
		Body:         bareURL,
		ArchivedLink: &model.LinkEmbed{URL: bareURL, Title: "Paywalled page"},
	}); err != nil {
		t.Fatal(err)
	}
	const archivedURL = "https://example.org/full-article"
	if _, _, err := d.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      archivedURL,
		ArchivedLink: &model.LinkEmbed{
			URL:         archivedURL,
			Title:       "Archived guide",
			ArticleText: "Full readable text saved locally.",
		},
	}); err != nil {
		t.Fatal(err)
	}

	check := func(raw string, wantSaved, wantReadable bool) {
		t.Helper()
		rec := doReq(h, "GET", "/api/v1/links/lookup?url="+url.QueryEscape(raw), nil, workspaceHeaders(t, d, "items:read"))
		if rec.Code != 200 {
			t.Fatalf("%s: %d %s", raw, rec.Code, rec.Body)
		}
		var data struct {
			Saved        bool           `json:"saved"`
			ReadableCopy bool           `json:"readable_copy"`
			Matches      []db.LinkMatch `json:"matches"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &data); err != nil {
			t.Fatal(err)
		}
		if data.Saved != wantSaved || data.ReadableCopy != wantReadable || len(data.Matches) != 1 || data.Matches[0].ReadableCopy != wantReadable {
			t.Fatalf("%s: got %+v, want saved=%v readable=%v", raw, data, wantSaved, wantReadable)
		}
	}
	check(bareURL, true, false)
	check(archivedURL, true, true)
}
