package xdl

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/model"
)

func TestArenaURLs(t *testing.T) {
	for _, test := range []struct{ raw, kind, id, user, canonical string }{
		{"https://are.na/block/42", ArenaBlock, "42", "", "https://www.are.na/block/42"},
		{"http://www.are.na/block/0042/full?token=ignored#x", ArenaBlock, "42", "", "https://www.are.na/block/42"},
		{"https://www.are.na/fergarram/hardware-aqkjt6et3gu", ArenaChannel, "hardware-aqkjt6et3gu", "fergarram", "https://www.are.na/fergarram/hardware-aqkjt6et3gu"},
		{"http://ARE.NA/user_3/blue-2/?a=b#top", ArenaChannel, "blue-2", "user_3", "https://www.are.na/user_3/blue-2"},
	} {
		got, ok := ParseMediaURL(test.raw)
		if !ok || got.Platform != "arena" || got.Kind != test.kind || got.User != test.user || got.ItemID != test.id ||
			got.OriginalURL != test.raw || got.CanonicalURL != test.canonical {
			t.Errorf("ParseMediaURL(%q) = %+v, %v", test.raw, got, ok)
		}
	}
	invalid := []string{"https://are.na", "https://are.na/username", "https://are.na/block/abc", "https://are.na/block/0",
		"https://are.na/block/1.2", "ftp://are.na/block/1", "https://api.are.na/v3/blocks/2", "https://m.are.na/user/slug",
		"https://are.na.example/user/slug", "https://are.na@evil.test/user/slug", "https://evil.test@are.na/user/slug",
		"https://are.na/a/..", "https://are.na/a/b/c", "https://are.na/a%2fb", "https://are.na/a//b"}
	for _, route := range strings.Fields("about explore search settings pricing blog developers log_in sign_up block blocks feed notifications tools channels oauth") {
		invalid = append(invalid, arenaBase+"/"+route, arenaBase+"/"+route+"/page")
	}
	for _, raw := range invalid {
		if got, ok := ParseMediaURL(raw); ok {
			t.Errorf("%s matched %+v", raw, got)
		}
	}
	if got := ExtractMediaURLs("https://www.are.na/block/42?foo=bar http://are.na/block/42 https://are.na/me/42"); len(got) != 2 {
		t.Fatalf("unexpected deduplication: %+v", got)
	}
}

func arenaTestWorker(t *testing.T, handler http.HandlerFunc) (*Worker, *events.Subscriber) {
	t.Helper()
	w, _, _, bus := newTestWorkerEnv(t)
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	w.arenaAPIBase = server.URL + "/v3"
	w.ytdlpPath = "/mock/yt-dlp"
	w.runYtdlp = func(context.Context, string, string, string) error {
		t.Error("Are.na must bypass yt-dlp")
		return nil
	}
	sub := bus.Subscribe(nil, 512)
	t.Cleanup(func() { bus.Unsubscribe(sub) })
	return w, sub
}

func arenaPost(t *testing.T, w *Worker, body string) *model.Item {
	t.Helper()
	ch, err := w.db.GetChannel(t.Context(), "inspo")
	if err != nil {
		t.Fatal(err)
	}
	item, _, err := w.db.CreateItem(t.Context(), db.CreateItemInput{
		ChannelID: ch.ID, Body: body, Metadata: map[string]any{"keep": "this"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return item
}

func arenaProcess(t *testing.T, w *Worker, item *model.Item) *model.Item {
	t.Helper()
	w.ProcessItem(t.Context(), item.ID)
	fresh, err := w.db.GetItem(t.Context(), item.ID)
	if err != nil {
		t.Fatal(err)
	}
	return fresh
}

func arenaFinished(t *testing.T, sub *events.Subscriber, status string) string {
	t.Helper()
	for {
		select {
		case ev := <-sub.C:
			if ev.Type == "xdl.finished" {
				p := ev.Payload.(map[string]any)
				if p["platform"] != "arena" || p["platform_label"] != "Are.na" || p["status"] != status {
					t.Fatalf("expected %s, got %+v", status, p)
				}
				msg, _ := p["error"].(string)
				return msg
			}
		default:
			t.Fatal("no xdl.finished event")
		}
	}
}

func arenaResponse(rw http.ResponseWriter, r *http.Request, body string) {
	rw.Header().Set("Content-Type", "application/json")
	io.WriteString(rw, strings.ReplaceAll(body, "$cdn", "http://"+r.Host))
}

func arenaSearch(t *testing.T, w *Worker, q, id string) {
	t.Helper()
	hits, err := w.db.Search(t.Context(), db.ParseSearchQuery(q))
	if err != nil || !slices.ContainsFunc(hits, func(it model.Item) bool { return it.ID == id }) {
		t.Errorf("search %q missing %s, got %d hits, err=%v", q, id, len(hits), err)
	}
}

func TestArenaSingleBlocks(t *testing.T) {
	const source = "https://original.test/fluxometer"
	var imageData bytes.Buffer
	if err := png.Encode(&imageData, image.NewRGBA(image.Rect(0, 0, 17, 11))); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct{ name, fields, filename, kind, mime string }{
		{"Image", `"image":{"src":"$cdn/full","small":{"src":"$cdn/small"},"filename":"../An Original.png","alt_text":"brushed steel","content_type":"image/png"}`, "An Original.png", "image", "image/png"},
		{"Image", `"image":{"src":"$cdn/full","content_type":"image/jpeg"}`, "Studio.jpg", "image", "image/jpeg"},
		{"Attachment", `"attachment":{"url":"$cdn/full","filename":"Reel 45.mp4","content_type":"video/mp4"},"image":{"src":"$cdn/preview"}`, "Reel 45.mp4", "video", "video/mp4"},
		{"Attachment", `"attachment":{"url":"$cdn/full","filename":"Specs.pdf","content_type":"application/pdf"},"image":{"src":"$cdn/preview"}`, "Specs.pdf", "document", "application/pdf"},
		{"Attachment", `"attachment":{"url":"$cdn/full","filename":"Kick.wav","content_type":"audio/wav"}`, "Kick.wav", "audio", "audio/wav"},
		{"Text", `"content":{"markdown":"    Studies\n\nA **nocturne**.\n","plain":"Studies\n\nA nocturne."}`, "", "", ""},
		{"Link", `"image":{"src":"$cdn/full","filename":"preview.png","content_type":"image/png"}`, "preview.png", "image", "image/png"},
		{"Embed", `"image":{"src":"$cdn/full","filename":"embed.png","content_type":"image/png"}`, "embed.png", "image", "image/png"},
		{"Link", `"image":null`, "", "", ""},
	} {
		t.Run(test.name+" "+test.filename, func(t *testing.T) {
			var downloads atomic.Int32
			w, sub := arenaTestWorker(t, func(rw http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/v3/blocks/7":
					if r.Header.Get("Authorization") != "Bearer private-read" {
						t.Error("missing API token")
					}
					arenaResponse(rw, r, fmt.Sprintf(`{"id":7,"type":%q,"title":"Studio","description":{"plain":"A prototype"},"source":{"url":%q},%s}`, test.name, source, test.fields))
				case "/full":
					downloads.Add(1)
					if r.Header.Get("Authorization") != "" {
						t.Error("API token sent to CDN")
					}
					rw.Header().Set("Content-Type", "application/octet-stream")
					rw.Write(imageData.Bytes())
				default:
					t.Errorf("unexpected request %s", r.URL)
					http.NotFound(rw, r)
				}
			})
			w.cfg.Media.ArenaToken = "private-read"
			if test.filename == "An Original.png" {
				w.cfg.Media.EnableProcessing = true
				w.media = media.NewProcessor(w.cfg, w.db, w.store, w.bus)
				w.media.Start(t.Context())
			}
			item := arenaPost(t, w, "Caption https://are.na/block/7/view?ref=1")
			l := item.Links[0]
			if _, err := w.db.UpdateLinkEmbedWithArticle(t.Context(), l.ID, "", "", "OG", "", "", "", "wrong", "wrong", "ready"); err != nil {
				t.Fatal(err)
			}
			got := arenaProcess(t, w, item)
			arenaFinished(t, sub, "ok")
			if len(got.Links) != 1 || got.Body != item.Body || got.Links[0].Title != "Studio" ||
				got.Links[0].CanonicalURL != source || !strings.Contains(got.Links[0].Description, "A prototype") || got.Links[0].Status != "ready" {
				t.Fatalf("bad embed: %+v", got)
			}
			l.Title, l.Status = "late unfurl", "failed"
			if ev, err := w.db.FinishUnfurl(t.Context(), l); err != nil || ev != nil {
				t.Fatalf("late unfurl replaced archive: %+v %v", ev, err)
			}
			arenaSearch(t, w, "fluxometer", item.ID)
			if test.name == "Text" {
				if got.Links[0].ArticleMarkdown != "    Studies\n\nA **nocturne**.\n" || got.Links[0].ArticleText != "Studies\n\nA nocturne." {
					t.Fatalf("text was not preserved: %+v", got.Links[0])
				}
				arenaSearch(t, w, "nocturne", item.ID)
			} else if got.Links[0].ArticleText != "" {
				t.Errorf("left stale page copy: %+v", got.Links[0])
			}
			if test.filename == "" {
				if len(got.Attachments) != 0 {
					t.Fatal("unexpected media")
				}
				return
			}
			if len(got.Attachments) != 1 {
				t.Fatalf("expected one attachment, got %+v", got.Attachments)
			}
			att := got.Attachments[0]
			if att.Filename != test.filename || att.MimeType != test.mime || att.Kind != test.kind || att.SizeBytes != int64(imageData.Len()) {
				t.Fatalf("bad attachment: %+v", att)
			}
			if test.filename == "An Original.png" {
				if !strings.Contains(got.Links[0].Description, "brushed steel") {
					t.Fatalf("missing alt text: %+v", got.Links[0])
				}
				for deadline := time.Now().Add(4 * time.Second); time.Now().Before(deadline) && att.ThumbURL == ""; {
					time.Sleep(10 * time.Millisecond)
					fresh, err := w.db.GetAttachment(t.Context(), att.ID)
					if err != nil {
						t.Fatal(err)
					}
					att = *fresh
				}
				if att.ThumbURL == "" || att.Width == nil || *att.Width != 17 || att.Height == nil || *att.Height != 11 || len(att.Metadata) == 0 {
					t.Fatalf("processor did not enrich image: %+v", att)
				}
			}
			got = arenaProcess(t, w, item)
			arenaFinished(t, sub, "ok")
			if len(got.Attachments) != 1 || got.Attachments[0].ID != att.ID || downloads.Load() != 1 {
				t.Errorf("retry duplicated attachment: %+v", got.Attachments)
			}
		})
	}
}

func collectionMeta(t *testing.T, item *model.Item) arenaCollection {
	t.Helper()
	data, err := json.Marshal(item.Metadata["arena_collection"])
	var c arenaCollection
	if err != nil || json.Unmarshal(data, &c) != nil || c.ThreadID == "" || item.ReplyThreadID == nil || *item.ReplyThreadID != c.ThreadID {
		t.Fatalf("invalid arena_collection: %+v", item)
	}
	return c
}

func TestArenaChannelImportAndRetry(t *testing.T) {
	const channel = "/v3/channels/hardware"
	var metaHits, pageHits, downloads atomic.Int32
	w, sub := arenaTestWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Error("guest unexpectedly authenticated")
		}
		switch r.URL.Path {
		case channel:
			metaHits.Add(1)
			arenaResponse(rw, r, `{"type":"Channel","id":90,"slug":"hardware","title":"Hardware","owner":{"username":"fergarram"},"counts":{"blocks":5,"channels":1,"contents":6}}`)
		case channel + "/contents":
			pageHits.Add(1)
			if r.URL.Query().Get("per") != "100" {
				t.Error("expected per=100")
			}
			switch r.URL.Query().Get("page") {
			case "1":
				arenaResponse(rw, r, `{"meta":{"next_page":2,"total_count":6,"has_more_pages":true},"data":[
					{"type":"Image","id":10,"title":"Opal knob","image":{"src":"$cdn/knob","filename":"titanium.png","width":42,"height":10,"content_type":"image/png"}},
					{"type":"Attachment","id":11,"title":"Reel","attachment":{"url":"$cdn/reel","filename":"Transport.mp4","content_type":"video/mp4"},"image":{"src":"$cdn/wrong"}},
					{"type":"Text","id":12,"title":"Journal","content":{"plain":"Resonator notes","markdown":"**Resonator** notes\nhttps://example.test/inline"}}
				]}`)
			case "2":
				arenaResponse(rw, r, `{"meta":{"next_page":null,"total_count":6,"has_more_pages":false},"data":[
					{"type":"Text","id":12,"title":"Duplicate"},
					{"type":"Link","id":13,"title":"Amp chassis","source":{"url":"https://amp.test/solenoid"},"image":{"src":"$cdn/knob","filename":"chassis.png","content_type":"image/png"}},
					{"type":"Channel","id":10,"slug":"motors","owner":{"slug":"engineer"},"title":"Motors"},
					{"type":"Embed","id":14,"source":{"url":"https://movie.example/trailer"},"image":{"src":"$cdn/poster","filename":"poster.png","content_type":"image/png"}}
				]}`)
			default:
				t.Errorf("unexpected page %s", r.URL)
			}
		case "/knob", "/reel", "/poster":
			downloads.Add(1)
			io.WriteString(rw, "media"+r.URL.Path)
		default:
			t.Errorf("unexpected recursive request %s", r.URL)
			http.NotFound(rw, r)
		}
	})
	item := arenaPost(t, w, "Notes https://www.are.na/fergarram/hardware")
	got := arenaProcess(t, w, item)
	if got.Metadata["keep"] != "this" || got.Body != item.Body || len(got.Attachments) != 0 || got.ReplyCount != 6 ||
		got.Links[0].Title != "Hardware" || got.Links[0].Status != "ready" {
		t.Fatalf("expected one collapsed collection, got %+v", got)
	}
	c := collectionMeta(t, got)
	if c.Status != "done" || c.Truncated || c.Title != "Hardware" || c.Slug != "hardware" || c.Owner != "fergarram" ||
		c.TotalBlocks != 6 || c.ArchivedBlocks != 6 || c.DownloadedFiles != 4 || c.FailedFiles != 0 || len(c.PreviewIDs) != 4 {
		t.Fatalf("bad collection: %+v", c)
	}
	var progress []int
	for len(sub.C) > 0 {
		ev := <-sub.C
		if ev.Type == "item.updated" && ev.ItemID == item.ID {
			parent := ev.Payload.(*model.Item)
			if parent.Metadata["arena_collection"] != nil {
				progress = append(progress, collectionMeta(t, parent).ArchivedBlocks)
			}
		}
	}
	if len(progress) < 3 || progress[0] != 0 || progress[len(progress)-1] != 6 || !slices.IsSorted(progress) {
		t.Fatalf("missing progress: %v", progress)
	}
	ctx := t.Context()
	thread, err := w.db.GetThread(ctx, c.ThreadID)
	if err != nil || thread.ItemCount != 6 || thread.ParentItemID == nil || *thread.ParentItemID != item.ID || thread.Title != "Hardware" {
		t.Fatalf("bad thread: %+v %v", thread, err)
	}
	children, err := w.db.ListAllThreadItems(ctx, c.ThreadID)
	if err != nil || len(children) != 6 {
		t.Fatalf("got %d children, %v", len(children), err)
	}
	var ids []string
	for i, want := range []string{"Image", "Attachment", "Text", "Link", "Channel", "Embed"} {
		child := children[i]
		ids = append(ids, child.ID)
		if child.Metadata["arena_block_type"] != want || child.Metadata["arena_block_id"] == nil ||
			child.Metadata["arena_parent_id"] != item.ID || child.Metadata["arena_source_url"] == "" ||
			child.ThreadID == nil || *child.ThreadID != c.ThreadID || len(child.Links) != 1 || child.Links[0].Status != "ready" {
			t.Fatalf("bad child %d: %+v", i, child)
		}
	}
	for n, i := range []int{0, 1, 3, 5} {
		if len(children[i].Attachments) != 1 || children[i].Attachments[0].ID != c.PreviewIDs[n] {
			t.Fatalf("bad preview %d: %+v", n, children[i])
		}
	}
	if children[4].Links[0].URL != "https://www.are.na/engineer/motors" || len(children[4].Attachments) > 0 ||
		children[2].Links[0].ArticleText != "Resonator notes" || !strings.Contains(children[2].Body, "**Resonator**") ||
		children[3].Metadata["arena_source_url"] != "https://amp.test/solenoid" || children[1].Attachments[0].Filename != "Transport.mp4" {
		t.Fatalf("unexpected child data: %+v", children)
	}
	for _, f := range []db.ListItemsFilter{{ChannelID: item.ChannelID, TopLevel: true}, {Lens: "everything"}} {
		if feed, err := w.db.ListItems(ctx, f); err != nil || len(feed) != 1 || feed[0].ID != item.ID {
			t.Fatalf("children leaked into feed: %d %v", len(feed), err)
		}
	}
	arenaSearch(t, w, "titanium.png", children[0].ID)
	arenaSearch(t, w, "opal", children[0].ID)
	arenaSearch(t, w, "resonator", children[2].ID)
	arenaSearch(t, w, "https://amp.test/solenoid", children[3].ID)
	arenaSearch(t, w, "domain:amp.test", children[3].ID)
	arenaSearch(t, w, "motors", children[4].ID)
	if pending, err := w.db.ListPendingLinks(ctx, 30); err != nil || len(pending) != 0 {
		t.Fatalf("imported body URLs queued for generic unfurl: %+v %v", pending, err)
	}
	retry := arenaProcess(t, w, item)
	if c2 := collectionMeta(t, retry); c2.ThreadID != c.ThreadID || c2.Status != "done" || c2.DownloadedFiles != 4 || !slices.Equal(c2.PreviewIDs, c.PreviewIDs) {
		t.Fatalf("retry changed collection: %+v", c2)
	}
	if metaHits.Load() != 2 || pageHits.Load() != 4 || downloads.Load() != 4 {
		t.Fatalf("expected two pages per run, no duplicate downloads. hits=%d/%d/%d", metaHits.Load(), pageHits.Load(), downloads.Load())
	}
	again, err := w.db.ListAllThreadItems(ctx, c.ThreadID)
	if err != nil || len(again) != len(ids) {
		t.Fatalf("retry children: %d %v", len(again), err)
	}
	for i, id := range ids {
		if again[i].ID != id {
			t.Fatalf("changed child %d", i)
		}
	}
	if n, _, err := w.store.LocalStats(true); err != nil || n != 3 {
		t.Fatalf("expected 3 distinct blobs for 4 files, got %d: %v", n, err)
	}
	dest, _ := w.db.GetChannel(ctx, "general")
	if _, _, err := w.db.UpdateItem(ctx, ids[0], db.UpdateItemInput{ChannelID: &dest.ID, ClearThread: true}, "me"); err != nil {
		t.Fatal(err)
	}
	if _, err := w.db.SoftDeleteItem(ctx, ids[2], "me"); err != nil {
		t.Fatal(err)
	}
	if after := arenaProcess(t, w, item); after.ReplyCount != 4 || downloads.Load() != 4 || slices.Contains(collectionMeta(t, after).PreviewIDs, c.PreviewIDs[0]) {
		t.Fatalf("retry resurrected moved or deleted blocks: %+v", after)
	}
}

func TestArenaBoundsAndPartialRetry(t *testing.T) {
	var bad, first, other atomic.Int32
	w, sub := arenaTestWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v3/channels/huge":
			arenaResponse(rw, r, `{"title":"Big","counts":{"contents":1500}}`)
		case "/v3/channels/huge/contents":
			if r.URL.Query().Get("page") != "1" {
				t.Errorf("fetched page past cap: %s", r.URL)
			}
			arenaResponse(rw, r, `{"meta":{"next_page":2,"total_count":1500},"data":[
				{"type":"Image","id":1,"image":{"src":"$cdn/one","filename":"1.png"}},
				{"type":"Image","id":2,"image":{"src":"$cdn/two","filename":"2.png"}},
				{"type":"Attachment","id":3,"attachment":{"url":"$cdn/three","filename":"3.pdf"}},
				{"type":"Image","id":4,"image":{"src":"$cdn/forbidden"}}
			]}`)
		case "/one":
			first.Add(1)
			io.WriteString(rw, "ok")
		case "/two":
			if bad.Add(1) == 1 {
				rw.(http.Flusher).Flush()
				io.WriteString(rw, strings.Repeat("a", 1024))
			} else {
				io.WriteString(rw, "two")
			}
		case "/three":
			if other.Add(1) == 1 {
				rw.Header().Set("Content-Length", "99999")
				rw.WriteHeader(200)
			} else {
				io.WriteString(rw, "three")
			}
		default:
			t.Errorf("unexpected request %s", r.URL)
			http.NotFound(rw, r)
		}
	})
	w.arenaMaxBlocks, w.maxDownloadBytes = 3, 100
	item := arenaPost(t, w, "https://are.na/test/huge")
	c := collectionMeta(t, arenaProcess(t, w, item))
	if !c.Truncated || c.Status != "partial" || c.ArchivedBlocks != 3 || c.DownloadedFiles != 1 || c.FailedFiles != 2 || c.TotalBlocks != 1500 {
		t.Fatalf("bad partial collection: %+v", c)
	}
	arenaFinished(t, sub, "ok")
	if files, err := os.ReadDir(w.store.TempDir); err != nil || len(files) != 0 {
		t.Errorf("temporary files: %v %v", files, err)
	}
	if n, _, _ := w.store.LocalStats(true); n != 1 {
		t.Fatalf("oversized partial blob saved: %d", n)
	}
	got := arenaProcess(t, w, item)
	c = collectionMeta(t, got)
	if got.ReplyCount != 3 || !c.Truncated || c.DownloadedFiles != 3 || len(c.PreviewIDs) != 2 || c.FailedFiles != 0 || c.Status != "partial" || first.Load() != 1 || bad.Load() != 2 || other.Load() != 2 {
		t.Fatalf("retry did not complete only missing files: %+v", c)
	}
}

func TestArenaAccessAndRateLimits(t *testing.T) {
	for _, code := range []int{401, 403, 429} {
		t.Run(strconv.Itoa(code), func(t *testing.T) {
			var requests atomic.Int32
			w, sub := arenaTestWorker(t, func(rw http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				rw.Header().Set("Retry-After", "0")
				rw.WriteHeader(code)
			})
			item := arenaProcess(t, w, arenaPost(t, w, "https://are.na/test/private"))
			msg := arenaFinished(t, sub, "failed")
			if code == 429 {
				if requests.Load() != 2 || !strings.Contains(msg, "rate limit") {
					t.Fatalf("unbounded retries: %d %q", requests.Load(), msg)
				}
			} else if !strings.Contains(msg, "Private Are.na channel") || !strings.Contains(msg, "token") || requests.Load() != 1 {
				t.Fatalf("unexpected access error: %q", msg)
			}
			if item.ReplyThreadID != nil || len(item.Attachments) != 0 {
				t.Fatal("failed request created content")
			}
		})
	}
	var requests atomic.Int32
	w, sub := arenaTestWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			rw.Header().Set("Retry-After", "1")
			rw.WriteHeader(429)
			return
		}
		arenaResponse(rw, r, `{"type":"Text","id":5,"content":"Plain words"}`)
	})
	start := time.Now()
	item := arenaProcess(t, w, arenaPost(t, w, "https://are.na/block/5"))
	arenaFinished(t, sub, "ok")
	if time.Since(start) < time.Second || requests.Load() != 2 || item.Links[0].ArticleMarkdown != "Plain words" {
		t.Fatalf("Retry-After not respected: %d requests in %s", requests.Load(), time.Since(start))
	}
}

func TestArenaConcurrentRetry(t *testing.T) {
	var requests atomic.Int32
	started, release := make(chan struct{}), make(chan struct{})
	w, _ := arenaTestWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			close(started)
			<-release
		}
		arenaResponse(rw, r, `{"type":"Text","id":6,"content":"One copy"}`)
	})
	item := arenaPost(t, w, "https://are.na/block/6")
	var group sync.WaitGroup
	group.Go(func() { w.ProcessItem(t.Context(), item.ID) })
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("worker never requested the block")
	}
	w.ProcessItem(t.Context(), item.ID)
	close(release)
	group.Wait()
	if requests.Load() != 1 {
		t.Fatal("concurrent retry not coalesced")
	}
}

func TestArenaSettings(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(path, []byte("[media]\narena_token='config-secret'\n[media.media_platforms]\narena=false\n"), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("WZYRM_DATA_DIR", dir)
	t.Setenv("WZYRM_ARENA_TOKEN", "")
	cfg, err := config.Load(path)
	if err != nil || cfg.Media.ArenaToken != "config-secret" || EffectiveSettings(t.Context(), nil, cfg).Platforms["arena"] {
		t.Fatalf("token or per-platform config not applied: %v", err)
	}
	t.Setenv("WZYRM_ARENA_TOKEN", " env-secret ")
	cfg, err = config.Load(path)
	if err != nil || cfg.Media.ArenaToken != "env-secret" {
		t.Fatalf("environment did not override token: %v", err)
	}
	if raw, err := json.Marshal(cfg.Media); err != nil || bytes.Contains(raw, []byte("secret")) {
		t.Fatalf("media configuration exposed the token: %v", err)
	}
	w, sub := arenaTestWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		t.Error("disabled Are.na made a request")
	})
	if !EffectiveSettings(t.Context(), w.db, w.cfg).Platforms["arena"] {
		t.Fatal("Are.na should be on by default")
	}
	item := arenaPost(t, w, "https://are.na/user/disabled")
	for _, prefs := range []map[string]any{
		{PrefKeyAutoDownloadMedia: false},
		{PrefKeyAutoDownloadMedia: true, PrefKeyMediaPlatforms: map[string]any{"arena": false}},
	} {
		if _, _, err := w.db.UpdateUserPrefs(t.Context(), prefs, "me"); err != nil {
			t.Fatal(err)
		}
		if got := arenaProcess(t, w, item); got.ReplyThreadID != nil || len(sub.C) != 0 {
			t.Fatal("disabled media changed the item")
		}
	}
}

func TestArenaSafeClientAndRedirects(t *testing.T) {
	var hits atomic.Int32
	w, sub := arenaTestWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		if hits.Add(1) > 1 || r.Header.Get("Authorization") != "Bearer api-only" {
			t.Error("unexpected API or redirect request")
		}
		http.Redirect(rw, r, "/cdn", http.StatusFound)
	})
	w.cfg.Media.ArenaToken = "api-only"
	arenaProcess(t, w, arenaPost(t, w, "https://are.na/block/9"))
	arenaFinished(t, sub, "failed")
	if hits.Load() != 1 {
		t.Fatalf("API redirect followed, %d requests", hits.Load())
	}
	production := NewWorker(w.cfg, w.db, w.store, w.bus, w.media)
	for _, raw := range []string{w.arenaAPIBase + "/cdn", "file:///thumbnail", "https://login@invalid.example/media"} {
		if resp, err := production.arenaGet(t.Context(), raw, false); err == nil {
			resp.Body.Close()
			t.Errorf("unsafe CDN URL accepted: %s", raw)
		}
	}
	if hits.Load() != 1 {
		t.Fatal("production client dialed loopback")
	}
}

func TestArenaPartialPageRecovery(t *testing.T) {
	var retries atomic.Int32
	w, sub := arenaTestWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == "/v3/channels/studies":
			arenaResponse(rw, r, `{"slug":"studies","counts":{"blocks":2}}`)
		case r.URL.Query().Get("page") == "1" || retries.Add(1) == 1:
			arenaResponse(rw, r, `{"meta":{"has_more_pages":true},"data":[{"type":"Text","id":31,"content":"First"}]}`)
		case r.URL.Query().Get("page") == "2":
			arenaResponse(rw, r, `{"meta":{"total_pages":2},"data":[{"type":"Text","id":32,"content":"Second"}]}`)
		default:
			t.Errorf("repeated page did not stop: %s", r.URL)
		}
	})
	got := arenaProcess(t, w, arenaPost(t, w, "https://are.na/me/studies"))
	c := collectionMeta(t, got)
	if c.Status != "partial" || !c.Retryable || c.ArchivedBlocks != 1 || c.Message == "" {
		t.Fatalf("repeated page did not preserve progress: %+v", c)
	}
	arenaFinished(t, sub, "failed")
	again := arenaProcess(t, w, got)
	if c2 := collectionMeta(t, again); c2.ThreadID != c.ThreadID || c2.Status != "done" || again.ReplyCount != 2 || c2.Message != "" {
		t.Fatalf("could not resume page: %+v", c2)
	}
	arenaFinished(t, sub, "ok")
}

func TestArenaCDNLimitAndConcurrency(t *testing.T) {
	var active, peak, retried atomic.Int32
	ready := make(chan struct{})
	w, _ := arenaTestWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v3/channels/photos":
			arenaResponse(rw, r, `{"title":"Photos","counts":{"blocks":12}}`)
		case "/v3/channels/photos/contents":
			var data []string
			for i := 1; i <= 12; i++ {
				data = append(data, fmt.Sprintf(`{"type":"Image","id":%d,"image":{"src":"$cdn/%d","filename":"photo.jpg"}}`, i, i))
			}
			arenaResponse(rw, r, `{"data":[`+strings.Join(data, ",")+`]}`)
		default:
			n := active.Add(1)
			defer active.Add(-1)
			for prev := peak.Load(); n > prev && !peak.CompareAndSwap(prev, n); prev = peak.Load() {
			}
			if n == 4 {
				select {
				case <-ready:
				default:
					close(ready)
				}
			}
			select {
			case <-ready:
			case <-time.After(5 * time.Second):
				t.Error("no concurrent CDN downloads")
			}
			if r.URL.Path == "/1" && retried.Add(1) == 1 {
				rw.Header().Set("Retry-After", "0")
				rw.WriteHeader(http.StatusTooManyRequests)
				return
			}
			io.WriteString(rw, r.URL.Path)
		}
	})
	got := arenaProcess(t, w, arenaPost(t, w, "https://are.na/me/photos"))
	if c := collectionMeta(t, got); c.DownloadedFiles != 12 || c.Status != "done" || peak.Load() != 4 || retried.Load() != 2 {
		t.Fatalf("CDN limits or retry: files=%d peak=%d attempts=%d", c.DownloadedFiles, peak.Load(), retried.Load())
	}
}

func TestArenaGuestBudgetAndLongRetry(t *testing.T) {
	var limit arenaRateLimit
	for range 30 {
		if err := limit.wait(t.Context(), true); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Millisecond)
	defer cancel()
	if err := limit.wait(ctx, true); err != context.DeadlineExceeded {
		t.Fatalf("31st guest request was not held: %v", err)
	}
	if err := limit.wait(t.Context(), false); err != nil {
		t.Fatalf("guest budget blocked authenticated requests: %v", err)
	}
	limit.retryAfter(http.Header{"Retry-After": {time.Now().Add(time.Hour).UTC().Format(http.TimeFormat)}})
	if err := limit.wait(t.Context(), false); err != errArenaRateLimit {
		t.Fatalf("expected bounded wait after a long Retry-After, got %v", err)
	}
}

func TestArenaCollectionLifecycle(t *testing.T) {
	w, _ := arenaTestWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v3/channels/equipment":
			arenaResponse(rw, r, `{"title":"Equipment","counts":{"blocks":2}}`)
		case "/v3/channels/equipment/contents":
			arenaResponse(rw, r, `{"data":[{"type":"Text","id":1,"content":"Extracted sample"},{"type":"Text","id":2,"content":"Unextracted example"}]}`)
		default:
			http.NotFound(rw, r)
		}
	})
	ctx := t.Context()
	parent := arenaProcess(t, w, arenaPost(t, w, "https://are.na/me/equipment"))
	c := collectionMeta(t, parent)
	blocks, err := w.db.ListAllThreadItems(ctx, c.ThreadID)
	if err != nil || len(blocks) != 2 {
		t.Fatalf("blocks: %d %v", len(blocks), err)
	}
	if _, _, err := w.db.UpdateItem(ctx, blocks[0].ID, db.UpdateItemInput{ClearThread: true}, "me"); err != nil {
		t.Fatal(err)
	}
	newCh, err := w.db.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	moved, _, err := w.db.UpdateItem(ctx, parent.ID, db.UpdateItemInput{ChannelID: &newCh.ID}, "me")
	if err != nil || moved.ReplyCount != 1 || moved.Metadata["arena_collection"].(map[string]any)["remaining_blocks"] != 1 {
		t.Fatalf("move: %v %+v", err, moved)
	}
	thread, err := w.db.GetThread(ctx, c.ThreadID)
	if err != nil || thread.ChannelID != newCh.ID {
		t.Fatalf("thread: %+v %v", thread, err)
	}
	items, err := w.db.ListItems(ctx, db.ListItemsFilter{ChannelID: newCh.ID, ThreadID: &thread.ID})
	if err != nil || len(items) != 1 || items[0].ID != blocks[1].ID {
		t.Fatalf("wrong destination: %v %+v", err, items)
	}
	reply, _, err := w.db.CreateItem(ctx, db.CreateItemInput{Body: "My reply", ThreadID: &thread.ID, ChannelID: newCh.ID})
	if err != nil {
		t.Fatal(err)
	}
	replies, err := w.db.ListItems(ctx, db.ListItemsFilter{ChannelID: newCh.ID, ThreadID: &thread.ID, RepliesOnly: true})
	if err != nil || len(replies) != 1 || replies[0].ID != reply.ID {
		t.Fatalf("unexpected reply drawer contents: %+v %v", replies, err)
	}
	if _, err := w.db.SoftDeleteItem(ctx, parent.ID, "me"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{blocks[0].ID, reply.ID} {
		if _, err := w.db.GetItem(ctx, id); err != nil {
			t.Errorf("parent deletion affected %s: %v", id, err)
		}
	}
	if hits, err := w.db.Search(ctx, db.ParseSearchQuery("Unextracted")); err != nil || len(hits) != 0 {
		t.Errorf("deleted collection surfaced %d hits: %v", len(hits), err)
	}
	if _, _, err := w.db.CreateItem(ctx, db.CreateItemInput{
		Body: "Late child", ThreadID: &thread.ID, ChannelID: newCh.ID, ActorID: "system:arena",
		Metadata: blocks[1].Metadata, ArchivedLink: &blocks[1].Links[0],
	}); err != db.ErrNotFound {
		t.Errorf("archiving did not stop on deletion: %v", err)
	}
}

func TestArenaMultipleChannelsInOnePost(t *testing.T) {
	w, _ := arenaTestWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v3/channels/blue", "/v3/channels/green":
			arenaResponse(rw, r, `{"type":"Channel","title":"Paint","counts":{"contents":2}}`)
		case "/v3/channels/blue/contents", "/v3/channels/green/contents":
			arenaResponse(rw, r, `{"data":[{"type":"Text","id":7,"content":"Swatch"}]}`)
		default:
			http.NotFound(rw, r)
		}
	})
	parent := arenaPost(t, w, "https://are.na/me/blue https://are.na/me/green")
	for range 2 {
		got := arenaProcess(t, w, parent)
		c := collectionMeta(t, got)
		if got.ReplyCount != 2 || c.Slug != "blue" || c.Status != "partial" || !c.Retryable || c.ArchivedBlocks != 1 || c.Truncated {
			t.Fatalf("incorrect coverage: %+v", c)
		}
		additional, _ := got.Metadata["arena_collections"].(map[string]any)
		if len(additional) != 1 || additional["green"] == nil {
			t.Fatalf("second collection not saved: %+v", additional)
		}
		for _, slug := range []string{"blue", "green"} {
			blocks, err := w.db.ListItems(t.Context(), db.ListItemsFilter{ChannelID: got.ChannelID, ThreadID: &c.ThreadID, ArenaSlug: slug})
			if err != nil || len(blocks) != 1 || blocks[0].Metadata["arena_channel_slug"] != slug {
				t.Fatalf("wrong blocks for %s: %+v %v", slug, blocks, err)
			}
		}
	}
}

func TestArenaDefaultChannelCap(t *testing.T) {
	var pages atomic.Int32
	w, _ := arenaTestWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v3/channels/library" {
			arenaResponse(rw, r, `{"title":"Library","counts":{"blocks":1200}}`)
			return
		}
		page := pages.Add(1)
		if page > 2 || r.URL.Query().Get("page") != fmt.Sprint(page) || r.URL.Query().Get("per") != "100" {
			t.Errorf("unexpected content request %s", r.URL)
			rw.WriteHeader(http.StatusBadRequest)
			return
		}
		var entries []string
		for i := int32(1); i <= 100; i++ {
			id := (page-1)*100 + i
			entries = append(entries, fmt.Sprintf(`{"type":"Text","id":%d,"content":"Sample%d"}`, id, id))
		}
		arenaResponse(rw, r, `{"meta":{"has_more_pages":true,"total_pages":12},"data":[`+strings.Join(entries, ",")+`]}`)
	})
	parent := arenaProcess(t, w, arenaPost(t, w, "https://are.na/reader/library"))
	c := collectionMeta(t, parent)
	if !c.Truncated || c.TotalBlocks != 1200 || c.ArchivedBlocks != 200 || c.Retryable || pages.Load() != 2 || c.Status != "partial" {
		t.Fatalf("archive should stop after 200 blocks: %+v (%d pages)", c, pages.Load())
	}
	items, err := w.db.ListItems(t.Context(), db.ListItemsFilter{ChannelID: parent.ChannelID, ThreadID: &c.ThreadID, ArenaSlug: c.Slug, Limit: 200})
	if err != nil || len(items) != 200 || items[0].Body != "Sample200" || items[199].Body != "Sample1" {
		t.Fatalf("unexpected collection order/size: %d %v", len(items), err)
	}
	arenaSearch(t, w, "Sample200", items[0].ID)
}

func TestArenaDownloadSpace(t *testing.T) {
	var space arenaSpace
	const free, maxBytes = 96 << 20, 500 << 20
	_, release, err := space.reserve(free, 30<<20, maxBytes)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := space.reserve(free, 11<<20, maxBytes); err != errArenaSpace {
		t.Fatal("overlapping downloads could consume all available storage")
	}
	limit, finish, err := space.reserve(free, -1, maxBytes)
	if err != nil || limit != 10<<20 {
		t.Fatalf("unbounded chunked response, limit=%d err=%v", limit, err)
	}
	release()
	finish()
	if _, _, err := space.reserve(0, 1, maxBytes); err != errArenaSpace {
		t.Fatal("no free space")
	}
	if space.reserved != 0 {
		t.Fatalf("leaked reservation: %d", space.reserved)
	}
}

func TestArenaRejectsHTMLImageResponse(t *testing.T) {
	w, sub := arenaTestWorker(t, func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v3/blocks/1" {
			arenaResponse(rw, r, `{"type":"Image","id":1,"image":{"src":"$cdn/login","filename":"poster.jpg","content_type":"image/jpeg"}}`)
			return
		}
		rw.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(rw, "<html>Sign in</html>")
	})
	item := arenaProcess(t, w, arenaPost(t, w, "https://are.na/block/1"))
	if msg := arenaFinished(t, sub, "failed"); len(item.Attachments) != 0 || !strings.Contains(msg, "web page") {
		t.Fatalf("invalid image archived: %s, %d files", msg, len(item.Attachments))
	}
}
