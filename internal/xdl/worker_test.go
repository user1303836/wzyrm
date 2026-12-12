package xdl

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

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

	// Verify attachment.added WS event was published
	select {
	case ev := <-sub.C:
		if ev.Type != "attachment.added" || ev.ItemID != item.ID {
			t.Fatalf("unexpected event: %+v", ev)
		}
	default:
		t.Fatalf("expected attachment.added event on bus")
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

	// Simulate yt-dlp returning "no video found" for a photo-only tweet
	w.ytdlpPath = "/mock/yt-dlp"
	w.runYtdlp = func(ctx context.Context, ytdlpPath, tweetURL, outDir string) error {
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
