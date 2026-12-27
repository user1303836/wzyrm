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
	if !mgr.ViewsEnabled() {
		t.Skip("requires filesystem symlinks")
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
	mgr := &Manager{ViewsDir: t.TempDir(), EnableViewsMirror: true}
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
	expectedRel := filepath.Join("..", "..", "external-blobs", "de", "ad", offlineHash)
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

func TestMergeChannelViewsCrashRecoveryReconcile(t *testing.T) {
	ctx := t.Context()
	day := time.Date(2026, 6, 15, 12, 0, 0, 0, time.UTC)

	t.Run("rolled back brand-new target restores sources and removes orphan", func(t *testing.T) {
		mgr := newTestViewsManager(t)
		hA, _, _ := mgr.Store.Put(ctx, bytes.NewReader([]byte("alpha-file")))
		hB, _, _ := mgr.Store.Put(ctx, bytes.NewReader([]byte("beta-file")))
		_ = mgr.EnsureViewSymlink("crash-a", "managed", hA, "", "a.txt", day)
		_ = mgr.EnsureViewSymlink("crash-b", "managed", hB, "", "b.txt", day)

		files := []MergeViewFile{
			{ID: "a1", OldChannelSlug: "crash-a", StorageMode: "managed", BlobHash: hA, Filename: "a.txt", CreatedAt: day, AttachedAt: day},
			{ID: "b1", OldChannelSlug: "crash-b", StorageMode: "managed", BlobHash: hB, Filename: "b.txt", CreatedAt: day, AttachedAt: day},
		}
		// Simulate SIGKILL right after MergeChannelViews returns (before undo or cleanup runs).
		if _, _, err := mgr.MergeChannelViews([]string{"crash-a", "crash-b"}, "crash-c", files); err != nil {
			t.Fatal(err)
		}

		// SQLite rolled back -> crash-a and crash-b are still live; crash-c does not exist.
		mgr.ReconcileMergeViews([]string{"crash-a", "crash-b"})

		if _, err := os.Lstat(filepath.Join(mgr.ViewsDir, "crash-c")); !os.IsNotExist(err) {
			t.Fatalf("orphan uncommitted views/crash-c survived reconcile: %v", err)
		}
		if got, err := os.ReadFile(mgr.ViewSymlinkPath("crash-a", hA, "", "a.txt", day)); err != nil || string(got) != "alpha-file" {
			t.Fatalf("crash-a view not restored: %q, %v", got, err)
		}
		if got, err := os.ReadFile(mgr.ViewSymlinkPath("crash-b", hB, "", "b.txt", day)); err != nil || string(got) != "beta-file" {
			t.Fatalf("crash-b view not restored: %q, %v", got, err)
		}

		// Retrying the merge now succeeds cleanly (no permanent 409 / ErrExist).
		_, cleanup, err := mgr.MergeChannelViews([]string{"crash-a", "crash-b"}, "crash-c", files)
		if err != nil {
			t.Fatalf("retry MergeChannelViews after crash recovery failed: %v", err)
		}
		if err := cleanup(); err != nil {
			t.Fatal(err)
		}
	})

	t.Run("rolled back keep-source-name restores original source dir", func(t *testing.T) {
		mgr := newTestViewsManager(t)
		hA, _, _ := mgr.Store.Put(ctx, bytes.NewReader([]byte("alpha-only")))
		hB, _, _ := mgr.Store.Put(ctx, bytes.NewReader([]byte("beta-only")))
		_ = mgr.EnsureViewSymlink("crash-a", "managed", hA, "", "a.txt", day)
		_ = mgr.EnsureViewSymlink("crash-b", "managed", hB, "", "b.txt", day)

		files := []MergeViewFile{
			{ID: "a1", OldChannelSlug: "crash-a", StorageMode: "managed", BlobHash: hA, Filename: "a.txt", CreatedAt: day, AttachedAt: day},
			{ID: "b1", OldChannelSlug: "crash-b", StorageMode: "managed", BlobHash: hB, Filename: "b.txt", CreatedAt: day, AttachedAt: day},
		}
		if _, _, err := mgr.MergeChannelViews([]string{"crash-a", "crash-b"}, "crash-a", files); err != nil {
			t.Fatal(err)
		}

		mgr.ReconcileMergeViews([]string{"crash-a", "crash-b"})

		if _, err := os.Lstat(mgr.ViewSymlinkPath("crash-a", hB, "", "b.txt", day)); !os.IsNotExist(err) {
			t.Fatalf("uncommitted beta symlink leaked into crash-a after rollback: %v", err)
		}
		if got, err := os.ReadFile(mgr.ViewSymlinkPath("crash-a", hA, "", "a.txt", day)); err != nil || string(got) != "alpha-only" {
			t.Fatalf("crash-a view lost: %q, %v", got, err)
		}
		if got, err := os.ReadFile(mgr.ViewSymlinkPath("crash-b", hB, "", "b.txt", day)); err != nil || string(got) != "beta-only" {
			t.Fatalf("crash-b view lost: %q, %v", got, err)
		}
	})

	t.Run("committed crash keeps target and rescues user regular files", func(t *testing.T) {
		mgr := newTestViewsManager(t)
		hA, _, _ := mgr.Store.Put(ctx, bytes.NewReader([]byte("alpha-commit")))
		hB, _, _ := mgr.Store.Put(ctx, bytes.NewReader([]byte("beta-commit")))
		_ = mgr.EnsureViewSymlink("crash-a", "managed", hA, "", "a.txt", day)
		_ = mgr.EnsureViewSymlink("crash-b", "managed", hB, "", "b.txt", day)
		_ = os.WriteFile(filepath.Join(mgr.ViewsDir, "crash-a", "notes.txt"), []byte("precious"), 0o600)

		files := []MergeViewFile{
			{ID: "a1", OldChannelSlug: "crash-a", StorageMode: "managed", BlobHash: hA, Filename: "a.txt", CreatedAt: day, AttachedAt: day},
			{ID: "b1", OldChannelSlug: "crash-b", StorageMode: "managed", BlobHash: hB, Filename: "b.txt", CreatedAt: day, AttachedAt: day},
		}
		if _, _, err := mgr.MergeChannelViews([]string{"crash-a", "crash-b"}, "crash-c", files); err != nil {
			t.Fatal(err)
		}

		// SQLite committed -> crash-c is live, crash-a and crash-b are gone.
		mgr.ReconcileMergeViews([]string{"crash-c"})

		if got, err := os.ReadFile(mgr.ViewSymlinkPath("crash-c", hA, "", "a.txt", day)); err != nil || string(got) != "alpha-commit" {
			t.Fatalf("committed target view missing a.txt: %q, %v", got, err)
		}
		if got, err := os.ReadFile(filepath.Join(mgr.ViewsDir, "crash-c", "notes.txt")); err != nil || string(got) != "precious" {
			t.Fatalf("user file from .merge-old not rescued into target: %q, %v", got, err)
		}
	})

	t.Run("unjournaled manual crash artifacts recover cleanly without touching user dirs", func(t *testing.T) {
		mgr := newTestViewsManager(t)
		hA, _, _ := mgr.Store.Put(ctx, bytes.NewReader([]byte("manual-a")))
		hB, _, _ := mgr.Store.Put(ctx, bytes.NewReader([]byte("manual-b")))
		_ = mgr.EnsureViewSymlink("crash-a", "managed", hA, "", "a.txt", day)
		_ = mgr.EnsureViewSymlink("crash-b", "managed", hB, "", "b.txt", day)
		_ = mgr.EnsureViewSymlink("crash-c", "managed", hA, "", "a.txt", day)
		_ = os.Rename(filepath.Join(mgr.ViewsDir, "crash-a"), filepath.Join(mgr.ViewsDir, ".merge-old-deadbeef-crash-a"))
		_ = os.Rename(filepath.Join(mgr.ViewsDir, "crash-b"), filepath.Join(mgr.ViewsDir, ".merge-old-deadbeef-crash-b"))
		// Unrelated directory containing a regular user file MUST remain untouched.
		occupied := filepath.Join(mgr.ViewsDir, "occupied")
		_ = os.MkdirAll(occupied, 0o755)
		_ = os.WriteFile(filepath.Join(occupied, "keep.txt"), []byte("do-not-delete"), 0o600)

		mgr.ReconcileMergeViews([]string{"crash-a", "crash-b"})

		if _, err := os.Lstat(filepath.Join(mgr.ViewsDir, "crash-c")); !os.IsNotExist(err) {
			t.Fatalf("orphan symlink-only views/crash-c not swept: %v", err)
		}
		if got, err := os.ReadFile(mgr.ViewSymlinkPath("crash-a", hA, "", "a.txt", day)); err != nil || string(got) != "manual-a" {
			t.Fatalf("unjournaled crash-a not restored: %q, %v", got, err)
		}
		if got, err := os.ReadFile(filepath.Join(occupied, "keep.txt")); err != nil || string(got) != "do-not-delete" {
			t.Fatalf("unrelated user dir damaged: %q, %v", got, err)
		}
	})
}
