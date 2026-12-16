package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/config"
)

func TestS3StoreRejectsShortAndInvalidHashesWithoutPanic(t *testing.T) {
	tmp := t.TempDir()
	local, err := NewLocalStore(filepath.Join(tmp, "blobs"), filepath.Join(tmp, "tmp"))
	if err != nil {
		t.Fatalf("new local: %v", err)
	}
	s3, err := NewS3Store(config.S3Config{
		Endpoint:        "http://127.0.0.1:1",
		Bucket:          "wzyrm",
		AccessKeyID:     "key",
		SecretAccessKey: "secret",
		ForcePathStyle:  true,
	}, local)
	if err != nil {
		t.Fatalf("new s3: %v", err)
	}

	ctx := context.Background()
	badHashes := []string{"", "a", "ab", "../../etc/passwd", strings.Repeat("z", 64)}
	for _, h := range badHashes {
		if _, _, err := s3.Open(ctx, h); !errors.Is(err, ErrBlobNotFound) {
			t.Errorf("Open(%q) err = %v, want ErrBlobNotFound", h, err)
		}
		if _, err := s3.Stat(ctx, h); !errors.Is(err, ErrBlobNotFound) {
			t.Errorf("Stat(%q) err = %v, want ErrBlobNotFound", h, err)
		}
		if err := s3.Delete(ctx, h); !errors.Is(err, ErrBlobNotFound) {
			t.Errorf("Delete(%q) err = %v, want ErrBlobNotFound", h, err)
		}
		if _, err := s3.objectURL(h); !errors.Is(err, ErrBlobNotFound) {
			t.Errorf("objectURL(%q) err = %v, want ErrBlobNotFound", h, err)
		}
	}
}

func TestViewSurvivesOfflinePinEviction(t *testing.T) {
	mgr := migrationStore(t)
	ctx := t.Context()
	hash, _, err := mgr.Store.Put(ctx, strings.NewReader("original"))
	if err != nil {
		t.Fatal(err)
	}
	if n, err := mgr.HydrateOfflineBlobs(ctx, []string{hash}); err != nil || n != 1 {
		t.Fatal(n, err)
	}
	now := time.Now()
	if err := mgr.EnsureViewSymlink("mix", "managed", hash, "", "take.wav", now); err != nil {
		t.Fatal(err)
	}
	if n := mgr.PruneOfflineCache(nil); n != 1 {
		t.Fatal(n)
	}
	view := mgr.ViewSymlinkPath("mix", hash, "", "take.wav", now)
	if data, err := os.ReadFile(view); err != nil || string(data) != "original" {
		t.Fatalf("evicting the pin broke the mirror: %q %v", data, err)
	}
}

func TestViewsMirrorScratchpadUnicodeAndLinkedDedup(t *testing.T) {
	cfg := config.Default()
	cfg.SetDataDir(t.TempDir())
	cfg.Storage.EnableViewsMirror = true

	mgr, err := NewManager(cfg)
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}

	hash, _, err := mgr.Store.Put(context.Background(), strings.NewReader("png-bytes"))
	if err != nil {
		t.Fatalf("put blob: %v", err)
	}
	ts := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)

	// #_ channel must mirror into views/_/ (not views/file/) and keep .png/.wav extensions on non-ASCII filenames.
	mgr.EnsureViewSymlink("_", "managed", hash, "", "日本語.png", ts)
	mgr.EnsureViewSymlink("_", "managed", hash, "", "🔥.wav", ts)

	entries, err := os.ReadDir(filepath.Join(mgr.ViewsDir, "_"))
	if err != nil {
		t.Fatalf("expected views/_/ dir: %v", err)
	}
	if _, err := os.Stat(filepath.Join(mgr.ViewsDir, "file")); !os.IsNotExist(err) {
		t.Fatalf("scratchpad #_ must not mirror into views/file/")
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	joined := strings.Join(names, ",")
	if !strings.Contains(joined, ".png") || !strings.Contains(joined, ".wav") {
		t.Fatalf("expected preserved .png and .wav extensions in views/_/, got %v", names)
	}

	// Two linked files with identical basenames must create two distinct symlinks.
	dir1 := filepath.Join(t.TempDir(), "dir1")
	dir2 := filepath.Join(t.TempDir(), "dir2")
	_ = os.MkdirAll(dir1, 0o755)
	_ = os.MkdirAll(dir2, 0o755)
	f1 := filepath.Join(dir1, "mix.wav")
	f2 := filepath.Join(dir2, "mix.wav")
	_ = os.WriteFile(f1, []byte("one"), 0o644)
	_ = os.WriteFile(f2, []byte("two"), 0o644)

	mgr.EnsureViewSymlink("audio", "linked", "", f1, "mix.wav", ts)
	mgr.EnsureViewSymlink("audio", "linked", "", f2, "mix.wav", ts)

	audioEntries, err := os.ReadDir(filepath.Join(mgr.ViewsDir, "audio"))
	if err != nil {
		t.Fatalf("read views/audio: %v", err)
	}
	if len(audioEntries) != 2 {
		t.Fatalf("expected 2 distinct symlinks for identical linked basenames, got %d (%v)", len(audioEntries), audioEntries)
	}
}

func TestLinkedFileReplacedByDirectoryIsOffline(t *testing.T) {
	cfg := config.Default()
	cfg.SetDataDir(t.TempDir())
	mgr, err := NewManager(cfg)
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}

	p := filepath.Join(t.TempDir(), "asset.wav")
	if err := os.WriteFile(p, []byte("abc"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !mgr.CheckLinkedOnline(p) {
		t.Fatalf("expected linked file online")
	}

	_ = os.Remove(p)
	if err := os.Mkdir(p, 0o755); err != nil {
		t.Fatal(err)
	}
	if mgr.CheckLinkedOnline(p) {
		t.Fatalf("expected directory at linked path to report offline")
	}
	if _, _, err := mgr.OpenAttachment(context.Background(), "linked", "", p); !errors.Is(err, ErrSourceOffline) {
		t.Fatalf("expected ErrSourceOffline for directory at linked path, got %v", err)
	}
}

func TestRenameChannelViewsCaseAndUnsafePaths(t *testing.T) {
	dir := t.TempDir()
	m := &Manager{ViewsDir: dir, EnableViewsMirror: true}
	if err := os.Mkdir(filepath.Join(dir, "Notes"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RenameChannelViews("Notes", "notes"); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "notes" {
		t.Fatalf("case-only rename: %v, %v", entries, err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "outside")); err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{"outside", "empty"}, {"notes", "outside"}, {"empty", "outside"}, {"notes", "../bad"}, {"../bad", "notes"}} {
		if _, err := m.RenameChannelViews(pair[0], pair[1]); err == nil {
			t.Errorf("accepted unsafe rename %v", pair)
		}
	}
	m.EnableViewsMirror = false
	if undo, err := m.RenameChannelViews("notes", "other"); err != nil || undo != nil {
		t.Fatalf("disabled mirror attempted rename: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, "notes")); err != nil {
		t.Fatal(err)
	}
}

func TestViewsMirrorPreservesRegularFiles(t *testing.T) {
	cfg := config.Default()
	cfg.SetDataDir(t.TempDir())
	cfg.Storage.EnableViewsMirror = true
	mgr, err := NewManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	hash, _, err := mgr.Store.Put(t.Context(), strings.NewReader("original"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	path := mgr.ViewSymlinkPath("general", hash, "", "draft.txt", now)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("my local changes"), 0600); err != nil {
		t.Fatal(err)
	}
	_ = mgr.EnsureViewSymlink("general", "managed", hash, "", "draft.txt", now)
	if content, err := os.ReadFile(path); err != nil || string(content) != "my local changes" {
		t.Fatalf("mirror rebuild overwrote local changes: %q %v", content, err)
	}
}
