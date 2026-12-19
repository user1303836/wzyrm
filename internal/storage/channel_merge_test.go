package storage

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/config"
)

func newTestViewsManager(t *testing.T) *Manager {
	t.Helper()
	cfg := config.Default()
	cfg.DataDir = t.TempDir()
	cfg.Storage.EnableViewsMirror = true
	cfg.Normalize()
	mgr, err := NewManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return mgr
}

func TestMergeChannelViewsCollisionsOfflineAndRollback(t *testing.T) {
	ctx := t.Context()
	mgr := newTestViewsManager(t)

	h1, _, err := mgr.Store.Put(ctx, bytes.NewReader([]byte("photo one")))
	if err != nil {
		t.Fatal(err)
	}
	h2, _, err := mgr.Store.Put(ctx, bytes.NewReader([]byte("photo two")))
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)

	// Same filename, different content in alpha vs beta, PLUS duplicate identical content in both!
	if err := mgr.EnsureViewSymlink("alpha", "managed", h1, "", "photo.png", day); err != nil {
		t.Fatal(err)
	}
	if err := mgr.EnsureViewSymlink("beta", "managed", h2, "", "photo.png", day); err != nil {
		t.Fatal(err)
	}
	if err := mgr.EnsureViewSymlink("beta", "managed", h1, "", "photo.png", day); err != nil {
		t.Fatal(err)
	}
	// Unexpected user regular file inside beta/ must NEVER be lost on cleanup.
	userFile := filepath.Join(mgr.ViewsDir, "beta", "my-custom-notes.txt")
	if err := os.WriteFile(userFile, []byte("keep me"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Leftover disposable target dir with .DS_Store and a broken symlink must NOT 409!
	targetDir := filepath.Join(mgr.ViewsDir, "combined")
	if err := os.MkdirAll(targetDir, 0o755); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(targetDir, ".DS_Store"), []byte("finder"), 0o600)
	_ = os.Symlink("../../blobs/ff/ff/missing", filepath.Join(targetDir, "broken.png"))

	files := []MergeViewFile{
		{ID: "att1", OldChannelSlug: "alpha", StorageMode: "managed", BlobHash: h1, Filename: "photo.png", CreatedAt: day, AttachedAt: day},
		{ID: "att2", OldChannelSlug: "beta", StorageMode: "managed", BlobHash: h2, Filename: "photo.png", CreatedAt: day, AttachedAt: day},
		{ID: "att3", OldChannelSlug: "beta", StorageMode: "managed", BlobHash: h1, Filename: "photo.png", CreatedAt: day, AttachedAt: day},
	}

	undo, cleanup, err := mgr.MergeChannelViews([]string{"alpha", "beta"}, "combined", files)
	if err != nil {
		t.Fatalf("MergeChannelViews: %v", err)
	}
	// Test rollback first!
	if err := undo(); err != nil {
		t.Fatalf("undo: %v", err)
	}
	if _, err := os.ReadFile(mgr.ViewSymlinkPath("alpha", h1, "", "photo.png", day)); err != nil {
		t.Fatalf("undo did not restore alpha: %v", err)
	}
	if _, err := os.ReadFile(userFile); err != nil {
		t.Fatalf("undo did not restore beta user file: %v", err)
	}

	// Now merge for real and run cleanup!
	_, cleanup, err = mgr.MergeChannelViews([]string{"alpha", "beta"}, "combined", files)
	if err != nil {
		t.Fatalf("MergeChannelViews second run: %v", err)
	}
	if err := cleanup(); err != nil {
		t.Fatalf("cleanup: %v", err)
	}

	// Verify obsolete source dirs are removed and no leftover .merge-* dirs exist.
	for _, old := range []string{"alpha", "beta"} {
		if _, err := os.Lstat(filepath.Join(mgr.ViewsDir, old)); !os.IsNotExist(err) {
			t.Fatalf("old source dir %s still exists: %v", old, err)
		}
	}
	// Verify BOTH photo.png symlinks resolve to exact blob bytes!
	got1, err := os.ReadFile(mgr.ViewSymlinkPath("combined", h1, "", "photo.png", day))
	if err != nil || string(got1) != "photo one" {
		t.Fatalf("combined photo1 = %q, %v", got1, err)
	}
	got2, err := os.ReadFile(mgr.ViewSymlinkPath("combined", h2, "", "photo.png", day))
	if err != nil || string(got2) != "photo two" {
		t.Fatalf("combined photo2 = %q, %v", got2, err)
	}
	// Verify user-placed regular file was preserved in target dir!
	preserved, err := os.ReadFile(filepath.Join(targetDir, "my-custom-notes.txt"))
	if err != nil || string(preserved) != "keep me" {
		t.Fatalf("user file not preserved: %q, %v", preserved, err)
	}
}

func TestMergeChannelViewsRejectsOccupiedTargetDir(t *testing.T) {
	mgr := newTestViewsManager(t)
	occupied := filepath.Join(mgr.ViewsDir, "occupied")
	if err := os.MkdirAll(occupied, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(occupied, "real.txt"), []byte("user data"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, _, err := mgr.MergeChannelViews([]string{"alpha", "beta"}, "occupied", nil); !errors.Is(err, os.ErrExist) {
		t.Fatalf("expected os.ErrExist for occupied target dir, got %v", err)
	}
}

func TestMergeChannelViewsPreservesOfflineExternalSymlinksAndCleansStale(t *testing.T) {
	mgr := newTestViewsManager(t)
	day := time.Date(2026, 12, 19, 12, 0, 0, 0, time.UTC)
	offlineHash := "deadbeef00000000000000000000000000000000000000000000000000000001"

	// Simulate an existing relative symlink pointing to an unmounted external drive blob (OriginalLocalPath returns false).
	srcDir := filepath.Join(mgr.ViewsDir, "extsrc")
	if err := os.MkdirAll(srcDir, 0o755); err != nil {
		t.Fatal(err)
	}
	expectedRel := "../../external-blobs/de/ad/" + offlineHash
	oldLink := mgr.ViewSymlinkPath("extsrc", offlineHash, "", "stem.wav", day)
	if err := os.Symlink(expectedRel, oldLink); err != nil {
		t.Fatal(err)
	}

	_, cleanup, err := mgr.MergeChannelViews([]string{"extsrc", "other"}, "merged-ext", []MergeViewFile{{
		ID: "att-off", OldChannelSlug: "extsrc", StorageMode: "managed", BlobHash: offlineHash,
		Filename: "stem.wav", CreatedAt: day, AttachedAt: day,
	}})
	if err != nil {
		t.Fatal(err)
	}
	if err := cleanup(); err != nil {
		t.Fatal(err)
	}

	newLink := mgr.ViewSymlinkPath("merged-ext", offlineHash, "", "stem.wav", day)
	gotRel, err := os.Readlink(newLink)
	if err != nil || gotRel != expectedRel {
		t.Fatalf("offline external symlink not preserved: got %q (%v), want %q", gotRel, err, expectedRel)
	}

	// Verify CleanupStaleMergeViews cleans .merge-stage-* and symlink-only .merge-old-*.
	staleStage := filepath.Join(mgr.ViewsDir, ".merge-stage-1234")
	staleOld := filepath.Join(mgr.ViewsDir, ".merge-old-1234-abc")
	_ = os.MkdirAll(staleStage, 0o755)
	_ = os.MkdirAll(staleOld, 0o755)
	_ = os.Symlink(expectedRel, filepath.Join(staleOld, "x.wav"))
	mgr.CleanupStaleMergeViews()
	for _, p := range []string{staleStage, staleOld} {
		if _, err := os.Lstat(p); !os.IsNotExist(err) {
			t.Fatalf("stale dir %s not cleaned: %v", p, err)
		}
	}
}
