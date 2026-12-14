package unfurl

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
)

func newTestUnfurlEnv(t *testing.T) (*Worker, *db.DB, *events.Bus) {
	t.Helper()
	cfg := config.Default()
	cfg.SetDataDir(t.TempDir())
	database, err := db.Open(cfg.DBPath())
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	storeMgr, err := storage.NewManager(cfg)
	if err != nil {
		t.Fatalf("storage manager: %v", err)
	}
	bus := events.NewBus()
	w := NewWorker(true, database, storeMgr, bus)
	return w, database, bus
}

func TestFxTwitterFullTextNoteTweetQuoteAndFallback(t *testing.T) {
	ctx := context.Background()
	w, database, bus := newTestUnfurlEnv(t)
	sub := bus.Subscribe(nil, 32)
	defer bus.Unsubscribe(sub)

	longPrompt := strings.Repeat("Create a procedural Three.js ocean shader with foam crests and dynamic sun reflections.\n", 8) +
		"Final unique marker: GLSL_PROMPT_END_991."

	fxSrv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/alice/status/1900000000000000101":
			_ = json.NewEncoder(rw).Encode(map[string]any{
				"code": 200,
				"tweet": map[string]any{
					"id":   "1900000000000000101",
					"text": "Short truncated text",
					"raw_text": map[string]any{
						"text": longPrompt,
					},
					"author": map[string]any{
						"name":        "Alice Shader",
						"screen_name": "alice",
					},
					"quote": map[string]any{
						"id":   "1900000000000000050",
						"text": "Original inspiration thread on Gerstner waves.",
						"author": map[string]any{
							"name":        "Bob Waves",
							"screen_name": "bob",
						},
					},
				},
			})
		case "/broken/status/1900000000000000500":
			http.Error(rw, "upstream failed", http.StatusInternalServerError)
		default:
			http.NotFound(rw, r)
		}
	}))
	defer fxSrv.Close()

	fallbackHTMLSrv := httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		rw.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = rw.Write([]byte(`<!doctype html><html><head><meta property="og:title" content="Fallback OG Title"><meta property="og:description" content="Fallback OG Description"></head><body><p>Fallback page</p></body></html>`))
	}))
	defer fallbackHTMLSrv.Close()

	w.SetFxAPIBase(fxSrv.URL)
	w.SetHTTPClient(fxSrv.Client())

	ch, err := database.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}

	// 1. Long Note Tweet + Quote Tweet via fxtwitter
	item, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "https://x.com/alice/status/1900000000000000101",
	})
	if err != nil {
		t.Fatal(err)
	}
	w.processLink(ctx, item.Links[0])

	updated, err := database.GetItem(ctx, item.ID)
	if err != nil {
		t.Fatal(err)
	}
	le := updated.Links[0]
	if le.Title != "Alice Shader (@alice)" || le.Domain != "x.com" || le.Status != "ready" {
		t.Fatalf("unexpected fxtwitter embed metadata: %+v", le)
	}
	if len([]rune(le.Description)) > 240 {
		t.Fatalf("expected concise preview <= 240 runes, got %d", len([]rune(le.Description)))
	}
	if !strings.Contains(le.ArticleText, "GLSL_PROMPT_END_991") {
		t.Fatalf("expected full untruncated Note Tweet text in article_text, got len=%d: %q", len(le.ArticleText), le.ArticleText)
	}
	if !strings.Contains(le.ArticleText, "Quoted Bob Waves (@bob):") || !strings.Contains(le.ArticleText, "Gerstner waves") {
		t.Fatalf("expected quote tweet text in article_text, got: %q", le.ArticleText)
	}
	if !strings.Contains(le.ArticleMarkdown, "> **Bob Waves (@bob)**") {
		t.Fatalf("expected blockquote in article_markdown, got: %q", le.ArticleMarkdown)
	}

	// FTS5 search must find text deep in the Note Tweet!
	hits, err := database.Search(ctx, db.ParseSearchQuery("GLSL_PROMPT_END_991"))
	if err != nil || len(hits) != 1 || hits[0].ID != item.ID {
		t.Fatalf("expected FTS5 search hit for Note Tweet text, got %d err=%v", len(hits), err)
	}

	// Both link.ready and item.updated must be broadcast on WS bus.
	seen := map[string]bool{}
	deadline := time.After(50 * time.Millisecond)
drain:
	for {
		select {
		case ev := <-sub.C:
			if ev.ItemID == item.ID {
				seen[ev.Type] = true
			}
		case <-deadline:
			break drain
		}
	}
	if !seen["link.ready"] || !seen["item.updated"] {
		t.Fatalf("expected both link.ready and item.updated on bus, saw %+v", seen)
	}

	// 2. HTTP 500 from fxtwitter falls back cleanly to HTML OG unfurl.
	if ok := w.processXStatusLink(ctx, model.LinkEmbed{ID: "nonexistent"}, "broken", "1900000000000000500", "https://x.com/broken/status/1900000000000000500"); ok {
		t.Fatalf("expected processXStatusLink to return false on HTTP 500")
	}
	fbItem, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      fallbackHTMLSrv.URL + "/post",
	})
	if err != nil {
		t.Fatal(err)
	}
	w.processLink(ctx, fbItem.Links[0])
	fbUpdated, _ := database.GetItem(ctx, fbItem.ID)
	if fbUpdated.Links[0].Title != "Fallback OG Title" || fbUpdated.Links[0].Description != "Fallback OG Description" {
		t.Fatalf("unexpected fallback OG result: %+v", fbUpdated.Links[0])
	}
}
