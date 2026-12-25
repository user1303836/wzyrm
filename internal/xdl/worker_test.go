package xdl

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/storage"
)

func TestExtractTweetURLs(t *testing.T) {
	body := `Check these out:
https://x.com/alice/status/1899999999999999999?s=20
https://twitter.com/alice/status/1899999999999999999
https://fxtwitter.com/bob/status/1788888888888888888/photo/1
https://vxtwitter.com/carol/status/1677777777777777777
https://fixupx.com/dave/status/1566666666666666666
https://mobile.twitter.com/i/web/status/1455555555555555555
https://example.com/alice/status/1234567890
https://x.com/home`

	refs := ExtractTweetURLs(body)
	if len(refs) != 5 {
		t.Fatalf("expected 5 unique tweet refs, got %d: %+v", len(refs), refs)
	}
	wantIDs := []string{
		"1899999999999999999",
		"1788888888888888888",
		"1677777777777777777",
		"1566666666666666666",
		"1455555555555555555",
	}
	for i, want := range wantIDs {
		if refs[i].TweetID != want {
			t.Errorf("refs[%d].TweetID = %q, want %q", i, refs[i].TweetID, want)
		}
	}
}

func newTestWorkerEnv(t *testing.T) (*Worker, *db.DB, *storage.Manager, *events.Bus) {
	t.Helper()
	tmp := t.TempDir()
	cfg := config.Default()
	cfg.DataDir = tmp
	cfg.Media.EnableProcessing = false
	cfg.Media.EnableUnfurl = false
	cfg.Media.AutoDownloadXMedia = true
	cfg.Normalize()

	database, err := db.Open(cfg.DBPath())
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	t.Cleanup(func() { database.Close() })

	storeMgr, err := storage.NewManager(cfg)
	if err != nil {
		t.Fatalf("storage.NewManager: %v", err)
	}
	bus := events.NewBus()
	mediaProc := media.NewProcessor(cfg, database, storeMgr, bus)

	w := NewWorker(cfg, database, storeMgr, bus, mediaProc)
	// Allow local httptest servers in offline unit tests
	w.client = &http.Client{}
	return w, database, storeMgr, bus
}

func TestWorkerYtdlpVideoAndDeduplication(t *testing.T) {
	ctx := context.Background()
	w, database, _, bus := newTestWorkerEnv(t)

	// Mock yt-dlp writing a video + ignored .part artifact into outDir
	w.ytdlpPath = "/mock/yt-dlp"
	var capturedOutDir string
	w.runYtdlp = func(ctx context.Context, ytdlpPath, tweetURL, outDir string) error {
		capturedOutDir = outDir
		if err := os.WriteFile(filepath.Join(outDir, "1899999999999999999_1.mp4"), []byte("fake-mp4-video-bytes"), 0o644); err != nil {
			return err
		}
		// Partial temp file should be ignored
		return os.WriteFile(filepath.Join(outDir, "1899999999999999999_1.mp4.part"), []byte("partial"), 0o644)
	}
	// Point fxtwitter API to 404 server so we test pure yt-dlp path cleanly offline
	fxSrv := httptest.NewServer(http.NotFoundHandler())
	defer fxSrv.Close()
	w.fxAPIBase = fxSrv.URL

	ch, err := database.GetChannel(ctx, "inspo")
	if err != nil {
		t.Fatalf("GetChannel: %v", err)
	}
	item, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "cool synth clip https://x.com/synthlab/status/1899999999999999999",
	})
	if err != nil {
		t.Fatalf("CreateItem: %v", err)
	}

	sub := bus.Subscribe(nil, 16)
	defer bus.Unsubscribe(sub)

	w.ProcessItem(ctx, item.ID)

	// Verify temp dir was cleaned up
	if capturedOutDir == "" {
		t.Fatalf("expected mock yt-dlp to be invoked")
	}
	if _, err := os.Stat(capturedOutDir); !os.IsNotExist(err) {
		t.Fatalf("expected temp dir %s to be cleaned up", capturedOutDir)
	}

	updated, err := database.GetItem(ctx, item.ID)
	if err != nil {
		t.Fatalf("GetItem: %v", err)
	}
	if len(updated.Attachments) != 1 {
		t.Fatalf("expected 1 video attachment, got %d", len(updated.Attachments))
	}
	if updated.Attachments[0].Kind != "video" || updated.Attachments[0].Filename != "1899999999999999999_1.mp4" {
		t.Fatalf("unexpected attachment: %+v", updated.Attachments[0])
	}

	// Verify xdl.started, attachment.added, and xdl.finished WS events were published
	seen := map[string]bool{}
drain:
	for {
		select {
		case ev := <-sub.C:
			if ev.ItemID == item.ID {
				seen[ev.Type] = true
			}
		default:
			break drain
		}
	}
	for _, typ := range []string{"xdl.started", "attachment.added", "xdl.finished"} {
		if !seen[typ] {
			t.Fatalf("expected %s event on bus, saw %+v", typ, seen)
		}
	}

	// Running ProcessItem a second time must NOT duplicate the same blob hash
	w.ProcessItem(ctx, item.ID)
	afterDup, _ := database.GetItem(ctx, item.ID)
	if len(afterDup.Attachments) != 1 {
		t.Fatalf("expected dedup to keep 1 attachment, got %d", len(afterDup.Attachments))
	}
}

func TestWorkerFxTwitterPhotoFallbackAndLinkEnrich(t *testing.T) {
	ctx := context.Background()
	w, database, _, _ := newTestWorkerEnv(t)

	w.ytdlpPath = "/mock/yt-dlp"
	w.runYtdlp = func(ctx context.Context, ytdlpPath, tweetURL, outDir string) error {
		t.Error("photo-only tweets should bypass yt-dlp")
		return errors.New("ERROR: No video could be found in this tweet")
	}

	// Local mock fxtwitter API + media CDN server
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/designbot/status/1900000000000000001":
			rw.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(rw).Encode(map[string]any{
				"code":    200,
				"message": "OK",
				"tweet": map[string]any{
					"id":   "1900000000000000001",
					"text": "Four UI layout studies",
					"author": map[string]any{
						"name":        "Design Bot",
						"screen_name": "designbot",
					},
					"media": map[string]any{
						"all": []map[string]any{
							{"type": "photo", "url": srv.URL + "/img/1.jpg", "width": 1200, "height": 900},
							{"type": "photo", "url": srv.URL + "/img/2.png", "width": 1000, "height": 800},
							{"type": "photo", "url": srv.URL + "/img/3.webp", "width": 800, "height": 800},
							{"type": "photo", "url": srv.URL + "/img/4.jpg", "width": 1600, "height": 900},
						},
					},
				},
			})
		case "/img/1.jpg":
			rw.Header().Set("Content-Type", "image/jpeg")
			_, _ = rw.Write([]byte("fake-jpeg-photo-1"))
		case "/img/2.png":
			rw.Header().Set("Content-Type", "image/png")
			_, _ = rw.Write([]byte("fake-png-photo-2"))
		case "/img/3.webp":
			rw.Header().Set("Content-Type", "image/webp")
			_, _ = rw.Write([]byte("fake-webp-photo-3"))
		case "/img/4.jpg":
			rw.Header().Set("Content-Type", "image/jpeg")
			_, _ = rw.Write([]byte("fake-jpeg-photo-4"))
		default:
			http.NotFound(rw, r)
		}
	}))
	defer srv.Close()
	w.fxAPIBase = srv.URL

	ch, _ := database.GetChannel(ctx, "inspo")
	item, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "https://x.com/designbot/status/1900000000000000001",
	})
	if err != nil {
		t.Fatalf("CreateItem: %v", err)
	}

	w.ProcessItem(ctx, item.ID)

	updated, err := database.GetItem(ctx, item.ID)
	if err != nil {
		t.Fatalf("GetItem: %v", err)
	}
	if len(updated.Attachments) != 4 {
		t.Fatalf("expected 4 image attachments from fxtwitter fallback, got %d", len(updated.Attachments))
	}
	for i, att := range updated.Attachments {
		if att.Kind != "image" {
			t.Errorf("attachment %d kind=%q, want image", i, att.Kind)
		}
	}
	if len(updated.Links) != 1 || updated.Links[0].Title != "Design Bot (@designbot)" || updated.Links[0].Description != "Four UI layout studies" {
		t.Fatalf("expected enriched link embed, got %+v", updated.Links)
	}

	// Re-running does not duplicate any of the 4 photos
	w.ProcessItem(ctx, item.ID)
	afterDup, _ := database.GetItem(ctx, item.ID)
	if len(afterDup.Attachments) != 4 {
		t.Fatalf("expected 4 attachments after dedup rerun, got %d", len(afterDup.Attachments))
	}
}

func TestCollectFxMediaIncludesQuotedArticlesAndDeduplicates(t *testing.T) {
	var tweet fxTweet
	err := json.Unmarshal([]byte(`{
		"media": {
			"all": [{"type":"photo","url":"https://cdn.test/photo.jpg"}],
			"photos": [{"url":"https://cdn.test/photo.jpg"}]
		},
		"quote": {
			"media": {"videos":[{"type":"gif","url":"https://cdn.test/loop.mp4"}]},
			"article": {
				"cover_media":{"media_info":{"original_img_url":"https://cdn.test/photo.jpg"}},
				"media_entities":[
					{"media_info":{"original_img_url":"https://cdn.test/inline.png","original_img_width":640,"original_img_height":480}},
					{"media_info":{"video_info":{"variants":[
						{"content_type":"application/x-mpegURL","url":"https://cdn.test/playlist.m3u8"},
						{"content_type":"video/mp4","bitrate":1500,"url":"https://cdn.test/high.mp4"},
						{"content_type":"video/mp4","bitrate":500,"url":"https://cdn.test/low.mp4"}
					]}}}
				]
			}
		}
	}`), &tweet)
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		typ         string
		url         string
		width       int
		height      int
		fromQuote   bool
		fromArticle bool
		candidates  []string
		hasHLS      bool
	}{
		{typ: "photo", url: "https://cdn.test/photo.jpg"},
		{typ: "gif", url: "https://cdn.test/loop.mp4", fromQuote: true, candidates: []string{"https://cdn.test/loop.mp4"}},
		{typ: "photo", url: "https://cdn.test/inline.png", width: 640, height: 480, fromQuote: true, fromArticle: true},
		{typ: "video", url: "https://cdn.test/high.mp4", fromQuote: true, fromArticle: true, candidates: []string{"https://cdn.test/high.mp4", "https://cdn.test/low.mp4"}, hasHLS: true},
	}
	got := collectFxMedia(&tweet)
	if len(got) != len(want) {
		t.Fatalf("collectFxMedia() len = %d (%+v), want %d", len(got), got, len(want))
	}
	for i, w := range want {
		g := got[i]
		if g.Type != w.typ || g.URL != w.url || g.Width != w.width || g.Height != w.height ||
			g.fromQuote != w.fromQuote || g.fromArticle != w.fromArticle || g.hasHLS != w.hasHLS ||
			!slices.Equal(g.candidateURLs, w.candidates) {
			t.Fatalf("collectFxMedia()[%d] = %+v, want %+v", i, g, w)
		}
	}
}

func TestWorkerRespectsUserPrefAndMaxSize(t *testing.T) {
	ctx := context.Background()
	w, database, _, _ := newTestWorkerEnv(t)

	called := false
	w.ytdlpPath = "/mock/yt-dlp"
	w.runYtdlp = func(ctx context.Context, ytdlpPath, tweetURL, outDir string) error {
		called = true
		return nil
	}

	// 1. Disable via user_prefs -> ProcessItem must skip completely
	if _, _, err := database.UpdateUserPrefs(ctx, map[string]any{
		PrefKeyAutoDownloadXMedia: false,
	}, "owner"); err != nil {
		t.Fatalf("UpdateUserPrefs: %v", err)
	}

	ch, _ := database.GetChannel(ctx, "general")
	item, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "https://x.com/someone/status/1900000000000000009",
	})
	if err != nil {
		t.Fatalf("CreateItem: %v", err)
	}

	w.ProcessItem(ctx, item.ID)
	if called {
		t.Fatalf("expected worker to skip yt-dlp when user_prefs auto_download_x_media=false")
	}
	got, _ := database.GetItem(ctx, item.ID)
	if len(got.Attachments) != 0 {
		t.Fatalf("expected 0 attachments when disabled, got %d", len(got.Attachments))
	}

	// 2. Re-enable and verify maxDownloadBytes guard rejects oversized downloads cleanly
	if _, _, err := database.UpdateUserPrefs(ctx, map[string]any{
		PrefKeyAutoDownloadXMedia: true,
	}, "owner"); err != nil {
		t.Fatalf("UpdateUserPrefs re-enable: %v", err)
	}
	w.ytdlpPath = ""
	w.maxDownloadBytes = 10 // tiny limit
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/someone/status/1900000000000000009":
			_ = json.NewEncoder(rw).Encode(map[string]any{
				"code": 200,
				"tweet": map[string]any{
					"id": "1900000000000000009",
					"media": map[string]any{
						"photos": []map[string]any{
							{"type": "photo", "url": srv.URL + "/huge.jpg"},
						},
					},
				},
			})
		case "/huge.jpg":
			rw.Header().Set("Content-Type", "image/jpeg")
			_, _ = rw.Write([]byte("this-payload-exceeds-10-bytes-easily"))
		}
	}))
	defer srv.Close()
	w.fxAPIBase = srv.URL

	w.ProcessItem(ctx, item.ID)
	gotAfterGuard, _ := database.GetItem(ctx, item.ID)
	if len(gotAfterGuard.Attachments) != 0 {
		t.Fatalf("expected oversized media to be rejected, got %d attachments", len(gotAfterGuard.Attachments))
	}
}

func TestExtractMediaURLsAllPlatforms(t *testing.T) {
	body := `
https://x.com/alice/status/1899999999999999999
https://www.youtube.com/watch?v=dQw4w9WgXcQ
https://youtu.be/dQw4w9WgXcQ
https://www.instagram.com/reel/C8xYz12345/
https://www.tiktok.com/@synth/video/7399999999999999999
https://soundcloud.com/aphextwin/xtal
https://boards.bandcamp.com/track/roygbiv
https://www.pinterest.com/pin/1234567890123/
https://www.reddit.com/r/synthesizers/comments/1abcde/cool_patch/
https://bsky.app/profile/alice.bsky.social/post/3kxy12345
https://vimeo.com/987654321
https://clips.twitch.tv/FunClipSlug
https://example.com/plain-article`

	links := ExtractMediaURLs(body)
	want := []string{"x", "youtube", "instagram", "tiktok", "soundcloud", "bandcamp", "pinterest", "reddit", "bluesky", "vimeo", "twitch"}
	if len(links) != len(want) {
		t.Fatalf("expected %d deduplicated platform links, got %d: %+v", len(want), len(links), links)
	}
	for i, p := range want {
		if links[i].Platform != p {
			t.Errorf("links[%d].Platform = %q, want %q", i, links[i].Platform, p)
		}
	}
}

func TestParseSubtitleTextWebVTTAndSRT(t *testing.T) {
	vtt := `WEBVTT
Kind: captions
Language: en

00:00:01.000 --> 00:00:03.000
welcome to<00:00:01.500><c> modular</c> synthesis

00:00:03.000 --> 00:00:05.000
welcome to modular synthesis
today we patch a resonant filter

00:00:05.000 --> 00:00:07.000
today we patch a resonant filter &amp; delay`

	got := ParseSubtitleText(vtt)
	if !strings.Contains(got, "welcome to modular synthesis") || !strings.Contains(got, "resonant filter & delay") {
		t.Fatalf("unexpected parsed VTT transcript: %q", got)
	}
	if strings.Contains(got, "WEBVTT") || strings.Contains(got, "-->") || strings.Contains(got, "<c>") {
		t.Fatalf("expected cue metadata stripped, got %q", got)
	}
	text, cues := ParseSubtitles(vtt)
	if text != got || len(cues) != 3 || cues[0].StartMs != 1000 || cues[1].StartMs != 3000 || cues[2].Text != "& delay" {
		t.Fatalf("rolling VTT cues: %+v", cues)
	}
}

func TestSubtitleCueTimestamps(t *testing.T) {
	raw := "\ufeffWEBVTT\r\n\r\nNOTE ignore this\r\nand this\r\n\r\nid01\r\n00:00.000 --> 00:04.123 align:start\r\nOne\r\n123\r\n\r\n14:32.125 --> 14:33.500\r\n<b>Two</b> &amp; three"
	text, cues := ParseSubtitles(raw)
	if text != "One 123 Two & three" || len(cues) != 2 || cues[0].StartMs != 0 || cues[0].Text != "One 123" || cues[1].StartMs != 872125 || cues[1].Text != "Two & three" {
		t.Fatalf("unexpected VTT: %s %+v", text, cues)
	}
	text, cues = ParseSubtitles("1\n01:02:03,456 --> 01:02:08,999\nFirst line\nSecond line\n\n2\n01:02:09,123 --> 01:02:10,200\nDone")
	if text != "First line Second line Done" || len(cues) != 2 || cues[0].StartMs != 3723456 || cues[1].StartMs != 3729123 {
		t.Fatalf("unexpected SRT: %s %+v", text, cues)
	}
	text, cues = ParseSubtitles("plain caption text")
	if text != "plain caption text" || len(cues) != 0 {
		t.Fatal("plain captions must stay untimed")
	}
}

func TestWorkerYouTubeCaptionsIndexedInFTS(t *testing.T) {
	ctx := context.Background()
	w, database, _, _ := newTestWorkerEnv(t)

	w.ytdlpPath = "/mock/yt-dlp"
	w.runYtdlp = func(ctx context.Context, ytdlpPath, mediaURL, outDir string) error {
		if err := os.WriteFile(filepath.Join(outDir, "abc123_1.mp4"), []byte("fake-youtube-video"), 0o644); err != nil {
			return err
		}
		vtt := "WEBVTT\n\n00:00:01.000 --> 00:00:04.000\nSecret spoken phrase polyrhythmQuadrature in this tutorial\n"
		return os.WriteFile(filepath.Join(outDir, "abc123_1.en.vtt"), []byte(vtt), 0o644)
	}

	ch, _ := database.GetChannel(ctx, "dev-inspo")
	item, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "great talk https://www.youtube.com/watch?v=abc123XYZ",
	})
	if err != nil {
		t.Fatalf("CreateItem: %v", err)
	}

	w.ProcessItem(ctx, item.ID)

	updated, _ := database.GetItem(ctx, item.ID)
	if len(updated.Attachments) != 1 || !strings.Contains(updated.Attachments[0].ExtractedText, "polyrhythmQuadrature") {
		t.Fatalf("expected YouTube caption transcript attached, got %+v", updated.Attachments)
	}

	hits, err := database.Search(ctx, db.ParseSearchQuery("polyrhythmQuadrature"))
	if err != nil || len(hits) != 1 || hits[0].ID != item.ID {
		t.Fatalf("expected FTS5 search to find YouTube caption text, got hits=%d err=%v", len(hits), err)
	}
	if m := hits[0].MatchContext; m == nil || m.TimestampMs == nil || *m.TimestampMs != 1000 || m.Label != "YouTube · 0:01" || m.AttachmentID != updated.Attachments[0].ID {
		t.Fatalf("missing timed match from download: %+v", m)
	}
}

func TestWorkerBlueskyFallbackAndPlatformToggles(t *testing.T) {
	ctx := context.Background()
	w, database, _, _ := newTestWorkerEnv(t)
	w.ytdlpPath = ""

	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/xrpc/app.bsky.feed.getPostThread":
			rw.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(rw).Encode(map[string]any{
				"thread": map[string]any{
					"post": map[string]any{
						"embed": map[string]any{
							"images": []map[string]any{
								{"fullsize": srv.URL + "/bsky1.jpg", "aspectRatio": map[string]int{"width": 1000, "height": 750}},
								{"fullsize": srv.URL + "/bsky2.png", "aspectRatio": map[string]int{"width": 800, "height": 800}},
							},
						},
					},
				},
			})
		case "/bsky1.jpg":
			rw.Header().Set("Content-Type", "image/jpeg")
			_, _ = rw.Write([]byte("bsky-img-1"))
		case "/bsky2.png":
			rw.Header().Set("Content-Type", "image/png")
			_, _ = rw.Write([]byte("bsky-img-2"))
		default:
			http.NotFound(rw, r)
		}
	}))
	defer srv.Close()
	w.bskyAPIBase = srv.URL

	ch, _ := database.GetChannel(ctx, "inspo")
	it1, _, _ := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "https://bsky.app/profile/artist.bsky.social/post/3kxy999",
	})
	w.ProcessItem(ctx, it1.ID)

	got1, _ := database.GetItem(ctx, it1.ID)
	if len(got1.Attachments) != 2 {
		t.Fatalf("expected 2 Bluesky photo attachments, got %d", len(got1.Attachments))
	}

	// Disable bluesky specifically via user_prefs.media_platforms
	_, _, err := database.UpdateUserPrefs(ctx, map[string]any{
		PrefKeyMediaPlatforms: map[string]any{"bluesky": false},
	}, "owner")
	if err != nil {
		t.Fatalf("UpdateUserPrefs: %v", err)
	}
	it2, _, _ := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "https://bsky.app/profile/artist.bsky.social/post/3kxy888",
	})
	w.ProcessItem(ctx, it2.ID)
	got2, _ := database.GetItem(ctx, it2.ID)
	if len(got2.Attachments) != 0 {
		t.Fatalf("expected 0 attachments when bluesky platform disabled, got %d", len(got2.Attachments))
	}
}

func TestSoundCloudLongMixArgsAndAttachment(t *testing.T) {
	ctx := context.Background()
	w, database, _, _ := newTestWorkerEnv(t)

	mixURL := "https://soundcloud.com/ilian-tape/itps104-seba"
	ml, ok := ParseMediaURL(mixURL)
	if !ok || ml.Platform != "soundcloud" || ml.CanonicalURL != mixURL {
		t.Fatalf("ParseMediaURL(%q) = %+v, ok=%v", mixURL, ml, ok)
	}

	// Private SoundCloud share token preserved
	privURL := "https://soundcloud.com/ilian-tape/unreleased/s-AbCd1234?si=tracking"
	pml, ok := ParseMediaURL(privURL)
	if !ok || pml.Platform != "soundcloud" || pml.CanonicalURL != "https://soundcloud.com/ilian-tape/unreleased/s-AbCd1234" {
		t.Fatalf("private SoundCloud token lost: %+v", pml)
	}

	if w.ytdlpTimeout < 5*time.Minute {
		t.Fatalf("expected >=5m yt-dlp timeout for long mixes, got %v", w.ytdlpTimeout)
	}

	args := w.buildYtdlpArgs(ml, "/tmp/out", 500*1024*1024)
	if !slices.Contains(args, "--no-playlist") || !slices.Contains(args, "--max-filesize") || !slices.Contains(args, "500M") {
		t.Fatalf("missing safety flags in yt-dlp args: %v", args)
	}
	if slices.Contains(args, "--no-call-home") {
		t.Fatalf("deprecated --no-call-home should not be passed: %v", args)
	}
	if !slices.Contains(args, "bestaudio[ext=mp3]/bestaudio[ext=m4a]/bestaudio[ext=flac]/bestaudio/best") {
		t.Fatalf("expected MP3/M4A/FLAC-first audio format priority in args: %v", args)
	}
	if w.media.FFmpegPath() != "" && !slices.Contains(args, "--ffmpeg-location") {
		t.Fatalf("expected --ffmpeg-location when ffmpeg is available: %v", args)
	}
	if args[len(args)-1] != mixURL {
		t.Fatalf("expected mix URL last in args, got %q", args[len(args)-1])
	}

	// Simulate yt-dlp downloading the SoundCloud mix as MP3 and attaching it cleanly
	w.ytdlpPath = "/mock/yt-dlp"
	w.runYtdlp = func(ctx context.Context, ytdlpPath, mediaURL, outDir string) error {
		if mediaURL != mixURL {
			t.Errorf("unexpected mediaURL %q", mediaURL)
		}
		return os.WriteFile(filepath.Join(outDir, "itps104-seba_1.mp3"), []byte("fake-mp3-mix-stream"), 0o644)
	}

	ch, _ := database.GetChannel(ctx, "audio")
	item, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "weekend listening " + mixURL,
	})
	if err != nil {
		t.Fatalf("CreateItem: %v", err)
	}

	w.ProcessItem(ctx, item.ID)

	got, _ := database.GetItem(ctx, item.ID)
	if len(got.Attachments) != 1 || got.Attachments[0].Kind != "audio" || got.Attachments[0].MimeType != "audio/mpeg" {
		t.Fatalf("expected 1 audio/mpeg attachment from SoundCloud, got %+v", got.Attachments)
	}
}

func TestDynamicYtdlpBinaryReDetection(t *testing.T) {
	w, _, _, _ := newTestWorkerEnv(t)
	w.ytdlpPath = ""

	fakeBin := filepath.Join(t.TempDir(), "yt-dlp")
	if err := os.WriteFile(fakeBin, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write fake yt-dlp: %v", err)
	}
	w.cfg.Media.YtdlpPath = fakeBin
	if !w.HasYtdlp() || w.resolveYtdlpPath() != fakeBin {
		t.Fatalf("expected dynamic re-detection of yt-dlp at %q", fakeBin)
	}
}

func TestWorkerEmitsMissingToolEventForSoundCloud(t *testing.T) {
	ctx := context.Background()
	w, database, _, bus := newTestWorkerEnv(t)
	w.ytdlpPath = ""
	w.tools = nil
	w.cfg.Media.YtdlpPath = ""

	// Skip only if host actually has system yt-dlp installed
	if w.resolveYtdlpPath() != "" {
		t.Skip("system yt-dlp present on host")
	}

	sub := bus.Subscribe(nil, 8)
	defer bus.Unsubscribe(sub)

	ch, _ := database.GetChannel(ctx, "audio")
	item, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "https://soundcloud.com/ilian-tape/itps104-seba",
	})
	if err != nil {
		t.Fatalf("CreateItem: %v", err)
	}

	w.ProcessItem(ctx, item.ID)

	select {
	case ev := <-sub.C:
		if ev.Type != "xdl.missing_tool" || ev.ItemID != item.ID || ev.ChannelID != ch.ID {
			t.Fatalf("unexpected missing_tool event: %+v", ev)
		}
		payload, _ := ev.Payload.(map[string]string)
		if payload["tool"] != "yt-dlp" || payload["platform"] != "soundcloud" || payload["platform_label"] != "SoundCloud" || payload["item_id"] != item.ID {
			t.Fatalf("unexpected missing_tool payload: %+v", ev.Payload)
		}
	default:
		t.Fatalf("expected xdl.missing_tool event when yt-dlp missing for SoundCloud")
	}
}
