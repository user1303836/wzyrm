package watch

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/storage"
)

func TestWatcherCoWAndLinkedDeduplication(t *testing.T) {
	ctx := context.Background()
	tmp := t.TempDir()
	cowDir := filepath.Join(tmp, "screenshots")
	linkedDir := filepath.Join(tmp, "stems")
	_ = os.MkdirAll(cowDir, 0o755)
	_ = os.MkdirAll(linkedDir, 0o755)

	cfg := config.Default()
	cfg.SetDataDir(filepath.Join(tmp, "data"))
	cfg.Media.EnableProcessing = false
	cfg.Watch = []config.WatchConfig{
		{Path: cowDir, Channel: "inspo", Tags: []string{"screenshot"}, Mode: "cow", IntervalSeconds: 1},
		{Path: linkedDir, Channel: "audio", Tags: []string{"stem"}, Mode: "linked", IntervalSeconds: 1},
	}
	cfg.Normalize()

	database, err := db.Open(cfg.DBPath())
	if err != nil {
		t.Fatalf("db.Open: %v", err)
	}
	defer database.Close()

	storeMgr, err := storage.NewManager(cfg)
	if err != nil {
		t.Fatalf("storage.NewManager: %v", err)
	}
	bus := events.NewBus()
	mediaProc := media.NewProcessor(cfg, database, storeMgr, bus)

	w := NewWatcher(cfg.Watch, database, storeMgr, bus, mediaProc)
	w.minFileAge = 0

	// Drop real files plus ignored temp/dot/empty files
	shotPath := filepath.Join(cowDir, "shot1.png")
	_ = os.WriteFile(shotPath, []byte("fake-png-content"), 0o644)
	_ = os.WriteFile(filepath.Join(cowDir, ".DS_Store"), []byte("junk"), 0o644)
	_ = os.WriteFile(filepath.Join(cowDir, "pending.crdownload"), []byte("partial"), 0o644)
	_ = os.WriteFile(filepath.Join(cowDir, "empty.png"), nil, 0o644)

	stemPath := filepath.Join(linkedDir, "bass.wav")
	_ = os.WriteFile(stemPath, []byte("fake-wav-stem"), 0o644)

	w.ScanOnce(ctx)

	inspoCh, _ := database.GetChannel(ctx, "inspo")
	inspoItems, _ := database.ListItems(ctx, db.ListItemsFilter{ChannelID: inspoCh.ID})
	if len(inspoItems) != 1 || len(inspoItems[0].Attachments) != 1 || inspoItems[0].Attachments[0].Filename != "shot1.png" {
		t.Fatalf("expected 1 CoW item in #inspo, got %+v", inspoItems)
	}

	audioCh, _ := database.GetChannel(ctx, "audio")
	audioItems, _ := database.ListItems(ctx, db.ListItemsFilter{ChannelID: audioCh.ID})
	if len(audioItems) != 1 || len(audioItems[0].Attachments) != 1 || audioItems[0].Attachments[0].StorageMode != "linked" {
		t.Fatalf("expected 1 linked item in #audio, got %+v", audioItems)
	}

	// Re-scanning (and touching shot1.png with identical content) must not duplicate
	future := time.Now().Add(2 * time.Second)
	_ = os.Chtimes(shotPath, future, future)
	w.ScanOnce(ctx)

	inspoItems2, _ := database.ListItems(ctx, db.ListItemsFilter{ChannelID: inspoCh.ID})
	audioItems2, _ := database.ListItems(ctx, db.ListItemsFilter{ChannelID: audioCh.ID})
	if len(inspoItems2) != 1 || len(audioItems2) != 1 {
		t.Fatalf("expected zero duplicates on rescan, got inspo=%d audio=%d", len(inspoItems2), len(audioItems2))
	}

	if err := database.SetRelocatedTo(ctx, "https://nas.example.test"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := database.CreateItem(ctx, db.CreateItemInput{ChannelID: inspoCh.ID, Body: "in flight"}); err == nil {
		t.Error("retired source accepted an in-flight save")
	}
	if err := os.WriteFile(filepath.Join(cowDir, "new.png"), []byte("late screenshot"), 0600); err != nil {
		t.Fatal(err)
	}
	w.ScanOnce(ctx)
	if items, err := database.ListItems(ctx, db.ListItemsFilter{ChannelID: inspoCh.ID}); err != nil || len(items) != 1 {
		t.Fatalf("retired source accepted a capture: %d items, %v", len(items), err)
	}
	if err := database.SetRelocatedTo(ctx, ""); err != nil {
		t.Fatal(err)
	}
	w.ScanOnce(ctx)
	if items, err := database.ListItems(ctx, db.ListItemsFilter{ChannelID: inspoCh.ID}); err != nil || len(items) != 2 {
		t.Fatalf("reactivated watcher missed the file: %d items, %v", len(items), err)
	}
}
