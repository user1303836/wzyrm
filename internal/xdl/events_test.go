package xdl

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
)

func TestXdlProgressWSEventsStartedAndFinished(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	cfg := config.Default()
	cfg.SetDataDir(tmp)
	cfg.Media.AutoDownloadMedia = true
	cfg.Media.AutoDownloadXMedia = true
	cfg.Media.EnableProcessing = false

	database, err := db.Open(cfg.DBPath())
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	defer database.Close()

	storeMgr, err := storage.NewManager(cfg)
	if err != nil {
		t.Fatalf("storage manager: %v", err)
	}
	bus := events.NewBus()
	sub := bus.Subscribe(nil, 64)
	defer bus.Unsubscribe(sub)

	w := NewWorker(cfg, database, storeMgr, bus, nil)
	w.ytdlpPath = "/fake/yt-dlp"

	ch, err := database.GetChannel(ctx, "audio")
	if err != nil {
		t.Fatalf("get audio channel: %v", err)
	}

	collectEvents := func() []model.Event {
		var out []model.Event
		for {
			select {
			case ev := <-sub.C:
				out = append(out, ev)
			case <-time.After(30 * time.Millisecond):
				return out
			}
		}
	}

	// 1. Success -> xdl.started then xdl.finished(status="ok")
	itemOK, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "https://soundcloud.com/artist/demo-mix",
	})
	if err != nil {
		t.Fatal(err)
	}
	w.runYtdlp = func(ctx context.Context, bin, mediaURL, outDir string) error {
		return os.WriteFile(filepath.Join(outDir, "demo-mix.mp3"), []byte("ID3fakeaudio"), 0o644)
	}
	w.ProcessItem(ctx, itemOK.ID)

	evs := collectEvents()
	var started, finished *model.Event
	for i := range evs {
		if evs[i].Type == "xdl.started" {
			started = &evs[i]
		}
		if evs[i].Type == "xdl.finished" {
			finished = &evs[i]
		}
	}
	if started == nil || finished == nil {
		t.Fatalf("expected xdl.started and xdl.finished events, got %+v", evs)
	}
	sp, _ := started.Payload.(map[string]any)
	fp, _ := finished.Payload.(map[string]any)
	if started.Seq != 0 || finished.Seq != 0 {
		t.Fatalf("expected ephemeral seq=0, got started=%d finished=%d", started.Seq, finished.Seq)
	}
	if sp["item_id"] != itemOK.ID || sp["platform"] != "soundcloud" || sp["platform_label"] != "SoundCloud" {
		t.Fatalf("unexpected xdl.started payload: %+v", sp)
	}
	if fp["item_id"] != itemOK.ID || fp["status"] != "ok" {
		t.Fatalf("unexpected xdl.finished ok payload: %+v", fp)
	}

	// 2. Failure -> xdl.started then xdl.finished(status="failed", error!=empty)
	itemFail, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "https://soundcloud.com/artist/broken-track",
	})
	if err != nil {
		t.Fatal(err)
	}
	w.runYtdlp = func(ctx context.Context, bin, mediaURL, outDir string) error {
		return errors.New("HTTP Error 403: Forbidden")
	}
	w.ProcessItem(ctx, itemFail.ID)

	evs = collectEvents()
	finished = nil
	for i := range evs {
		if evs[i].Type == "xdl.finished" {
			finished = &evs[i]
		}
	}
	if finished == nil {
		t.Fatalf("expected xdl.finished on failure")
	}
	fp, _ = finished.Payload.(map[string]any)
	if fp["status"] != "failed" || fp["error"] == "" {
		t.Fatalf("expected status=failed with error, got %+v", fp)
	}

	// 3. Skipped (0 new files) -> xdl.started then xdl.finished(status="skipped")
	itemSkip, _, err := database.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "https://soundcloud.com/artist/empty-track",
	})
	if err != nil {
		t.Fatal(err)
	}
	w.runYtdlp = func(ctx context.Context, bin, mediaURL, outDir string) error {
		return nil
	}
	w.ProcessItem(ctx, itemSkip.ID)

	evs = collectEvents()
	finished = nil
	for i := range evs {
		if evs[i].Type == "xdl.finished" {
			finished = &evs[i]
		}
	}
	if finished == nil {
		t.Fatalf("expected xdl.finished on skipped")
	}
	fp, _ = finished.Payload.(map[string]any)
	if fp["status"] != "skipped" {
		t.Fatalf("expected status=skipped, got %+v", fp)
	}
}
