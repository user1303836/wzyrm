package storage

import (
	"bytes"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/config"
)

func TestViewsProbe(t *testing.T) {
	for _, cause := range []error{syscall.Errno(1314), syscall.Errno(1464), os.ErrPermission, syscall.EPERM, syscall.ENOTSUP, syscall.EOPNOTSUPP, errors.ErrUnsupported} {
		t.Run(cause.Error(), func(t *testing.T) {
			cfg := config.Default()
			cfg.SetDataDir(t.TempDir())
			calls := 0
			m, err := NewManagerWithViewSymlink(cfg, func(target, path string) error {
				calls++
				return &os.LinkError{Op: "symlink", Old: target, New: path, Err: cause}
			})
			if err != nil {
				t.Fatal(err)
			}
			if m.ViewsEnabled() || !cfg.Storage.EnableViewsMirror {
				t.Fatal("expected the mirror disabled for this run only")
			}
			if err := m.EnsureViewSymlink("notes", "linked", "", "source", "take.wav", time.Now()); err != nil {
				t.Fatal(err)
			}
			if entries, err := os.ReadDir(m.ViewsDir); err != nil || len(entries) != 0 || calls != 1 {
				t.Fatalf("calls=%d entries=%v err=%v", calls, entries, err)
			}
		})
	}
	t.Run("explicitly disabled", func(t *testing.T) {
		cfg := config.Default()
		cfg.SetDataDir(t.TempDir())
		cfg.Storage.EnableViewsMirror = false
		m, err := NewManagerWithViewSymlink(cfg, func(string, string) error {
			t.Fatal("unexpected symlink probe")
			return nil
		})
		if err != nil || m.ViewsEnabled() {
			t.Fatal(err)
		}
		if _, err := os.Lstat(m.ViewsDir); !os.IsNotExist(err) {
			t.Fatalf("unexpected views directory: %v", err)
		}
	})
}

func TestViewsPrivilegeLossWarnsOnce(t *testing.T) {
	var logs bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&logs)
	defer log.SetOutput(previous)

	m := &Manager{EnableViewsMirror: true, ViewsDir: t.TempDir(), symlink: func(string, string) error {
		return os.ErrPermission
	}}
	var wg sync.WaitGroup
	for range 16 {
		wg.Go(func() {
			if err := m.EnsureViewSymlink("notes", "linked", "", "source", "take.wav", time.Now()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if m.ViewsEnabled() || strings.Count(logs.String(), "--no-views") != 1 {
		t.Fatalf("expected one warning, got %q", &logs)
	}
}

func TestViewsRecoveryAfterDeniedProbe(t *testing.T) {
	cfg := config.Default()
	cfg.SetDataDir(t.TempDir())
	views := cfg.ViewsDir()
	backup := filepath.Join(views, ".merge-old-deadbeef-notes")
	for _, dir := range []string{backup, filepath.Join(views, ".merge-stage-interrupted")} {
		if err := os.MkdirAll(dir, 0755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(backup, "draft.txt"), []byte("saved"), 0600); err != nil {
		t.Fatal(err)
	}
	m, err := NewManagerWithViewSymlink(cfg, func(string, string) error { return os.ErrPermission })
	if err != nil || m.ViewsEnabled() {
		t.Fatalf("expected a disabled mirror: %v", err)
	}
	m.ReconcileMergeViews([]string{"notes"})
	if got, err := os.ReadFile(filepath.Join(views, "notes", "draft.txt")); err != nil || string(got) != "saved" {
		t.Fatalf("missing recovered source: %q %v", got, err)
	}

	// A new manager checks the current account even after a previous denial.
	probe := filepath.Join(views, "check")
	realErr := os.Symlink("target", probe)
	if realErr == nil {
		if err := os.Remove(probe); err != nil {
			t.Fatal(err)
		}
	} else if !symlinkUnavailable(realErr) {
		t.Fatal(realErr)
	}
	restarted, err := NewManager(cfg)
	if err != nil || restarted.ViewsEnabled() != (realErr == nil) {
		t.Fatalf("mirror disagrees with host: probe=%v manager=%v", realErr, err)
	}
	if entries, err := os.ReadDir(views); err != nil || len(entries) != 1 || entries[0].Name() != "notes" {
		t.Fatalf("unexpected leftovers: %v %v", entries, err)
	}
}

func TestRenameViewMissingPrivilege(t *testing.T) {
	cfg := config.Default()
	cfg.SetDataDir(t.TempDir())
	m, err := NewManagerWithViewSymlink(cfg, func(target, path string) error {
		return os.WriteFile(path, nil, 0600)
	})
	if err != nil {
		t.Fatal(err)
	}
	if !m.ViewsEnabled() {
		t.Fatal("mirror disabled despite successful probe")
	}
	hash, _, err := m.Store.Put(t.Context(), strings.NewReader("recording"))
	if err != nil {
		t.Fatal(err)
	}
	m.symlink = func(target, path string) error {
		return &os.LinkError{Op: "symlink", Old: target, New: path, Err: syscall.Errno(1314)}
	}
	at := time.Now()
	a := ViewAttachmentInfo{ID: "file", ChannelSlug: "notes", StorageMode: "managed", Filename: "old.wav", BlobHash: hash, CreatedAt: at, AttachedAt: at}
	if undo, err := m.RenameViewSymlink(a, "new.wav", nil); err != nil || undo != nil || m.ViewsEnabled() {
		t.Fatalf("rename should skip the unavailable link: %v", err)
	}
	path, ok := m.OriginalLocalPath(hash)
	if data, err := os.ReadFile(path); !ok || err != nil || string(data) != "recording" {
		t.Fatalf("original changed: %q %v", data, err)
	}
}

func TestRefreshViewPreservesOldLinkOnPrivilegeLoss(t *testing.T) {
	m := newTestViewsManager(t)
	hash, _, err := m.Store.Put(t.Context(), strings.NewReader("take"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	path := m.ViewSymlinkPath("audio", hash, "", "clip.wav", now)
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("old-target", path); err != nil {
		t.Fatal(err)
	}
	m.symlink = func(string, string) error { return os.ErrPermission }
	if err := m.EnsureViewSymlink("audio", "managed", hash, "", "clip.wav", now); err != nil || m.ViewsEnabled() {
		t.Fatalf("expected a skipped refresh: %v", err)
	}
	if target, err := os.Readlink(path); err != nil || target != "old-target" {
		t.Fatalf("lost the old link: %q %v", target, err)
	}
}

func TestMergeViewsLosingPrivilegeDiscardsPartialStage(t *testing.T) {
	m := &Manager{EnableViewsMirror: true, ViewsDir: t.TempDir()}
	dir := filepath.Join(m.ViewsDir, "alpha")
	if err := os.Mkdir(dir, 0755); err != nil {
		t.Fatal(err)
	}
	userFile := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(userFile, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	calls := 0
	m.symlink = func(target, path string) error {
		calls++
		if calls == 1 {
			// Stand in for the first staged entry even on hosts without symlinks.
			return os.WriteFile(path, nil, 0600)
		}
		return &os.LinkError{Op: "symlink", Old: target, New: path, Err: os.ErrPermission}
	}
	undo, cleanup, err := m.MergeChannelViews([]string{"alpha", "beta"}, "alpha", []MergeViewFile{
		{ID: "a", StorageMode: "linked", LinkedPath: filepath.Join(dir, "a.txt"), Filename: "take.txt"},
		{ID: "b", StorageMode: "linked", LinkedPath: filepath.Join(dir, "b.txt"), Filename: "take.txt"},
	})
	if err != nil || undo != nil || cleanup != nil || calls != 2 || m.ViewsEnabled() {
		t.Fatalf("expected skipped swap after two links, calls=%d err=%v", calls, err)
	}
	if got, err := os.ReadFile(userFile); err != nil || string(got) != "keep" {
		t.Fatalf("source file changed: %q %v", got, err)
	}
	if entries, err := os.ReadDir(m.ViewsDir); err != nil || len(entries) != 1 || entries[0].Name() != "alpha" {
		t.Fatalf("unexpected entries after skipped swap: %v %v", entries, err)
	}
}
