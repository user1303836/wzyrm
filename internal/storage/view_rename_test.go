package storage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRenameViewSymlinkOfflineLaterAttachmentAndUndo(t *testing.T) {
	m := newTestViewsManager(t)
	at := time.Date(2026, 1, 2, 12, 0, 0, 0, time.UTC)
	a := ViewAttachmentInfo{ID: "take-one", ChannelSlug: "audio", StorageMode: "managed", Filename: "take.wav",
		BlobHash: strings.Repeat("ab", 32), CreatedAt: at.AddDate(0, 0, -1), AttachedAt: at}
	old := m.viewPath(a, at)
	target := filepath.Join("..", "..", "offline", "ab", "ab", a.BlobHash)
	if err := os.MkdirAll(filepath.Dir(old), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, old); err != nil {
		t.Fatal(err)
	}
	assertOnlyLink := func(path string) {
		t.Helper()
		if got, err := os.Readlink(path); err != nil || got != target {
			t.Fatalf("%s = %q: %v", path, got, err)
		}
		if all, err := os.ReadDir(filepath.Dir(path)); err != nil || len(all) != 1 {
			t.Fatalf("unexpected entries: %+v %v", all, err)
		}
	}
	undo, err := m.RenameViewSymlink(a, "bounce.wav", nil)
	if err != nil || undo == nil {
		t.Fatalf("rename: %v", err)
	}
	assertOnlyLink(m.ViewSymlinkPath("audio", a.BlobHash, "", "bounce.wav", at))
	if err := undo(); err != nil {
		t.Fatal(err)
	}
	assertOnlyLink(old)
	if undo, err := m.RenameViewSymlink(a, "take.WAV", nil); err != nil || undo != nil {
		t.Fatalf("equivalent mirror name: %v", err)
	}
	assertOnlyLink(old)
}

func TestRenameViewSymlinkRestoresMissingMirror(t *testing.T) {
	m := newTestViewsManager(t)
	hash, _, err := m.Store.Put(t.Context(), strings.NewReader("recording"))
	if err != nil {
		t.Fatal(err)
	}
	at := time.Now()
	a := ViewAttachmentInfo{ID: "file", ChannelSlug: "notes", StorageMode: "managed", Filename: "old.txt", BlobHash: hash, CreatedAt: at, AttachedAt: at}
	dest := m.ViewSymlinkPath("notes", hash, "", "new.txt", at)
	undo, err := m.RenameViewSymlink(a, "new.txt", nil)
	if err != nil || undo == nil {
		t.Fatalf("rebuild: %v", err)
	}
	if got, err := os.ReadFile(dest); err != nil || string(got) != "recording" {
		t.Fatalf("missing mirror: %q %v", got, err)
	}
	if err := undo(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(dest); !os.IsNotExist(err) {
		t.Fatal("unexpected mirror after undo", err)
	}
	m.EnableViewsMirror = false
	if undo, err := m.RenameViewSymlink(a, "new.txt", nil); err != nil || undo != nil {
		t.Fatal("disabled mirror changed", err)
	}
}

func TestRenameViewFindsFallbackAfterBlockerRemoved(t *testing.T) {
	m := newTestViewsManager(t)
	at := time.Now()
	dir := filepath.Join(m.ViewsDir, "audio")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	a := ViewAttachmentInfo{ID: "attachment-one", ChannelSlug: "audio", StorageMode: "linked", Filename: "old.wav",
		LinkedPath: filepath.Join(t.TempDir(), "unmounted", "original.wav"), CreatedAt: at, AttachedAt: at}
	old := m.viewPath(a, at)
	if err := os.Symlink(a.LinkedPath, old); err != nil {
		t.Fatal(err)
	}
	occupied := m.ViewSymlinkPath("audio", "", a.LinkedPath, "new.wav", at)
	if err := os.WriteFile(occupied, []byte("keep this"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RenameViewSymlink(a, "new.wav", nil); err != nil {
		t.Fatal(err)
	}
	a.Filename = "new.wav"
	fallback := m.FindViewSymlink(a)
	if fallback == "" || fallback == occupied {
		t.Fatalf("expected a distinct collision path, got %q", fallback)
	}
	if data, err := os.ReadFile(occupied); err != nil || string(data) != "keep this" {
		t.Fatalf("blocker changed: %q %v", data, err)
	}
	if err := os.Remove(occupied); err != nil {
		t.Fatal(err)
	}
	if got := m.FindViewSymlink(a); got != fallback {
		t.Fatalf("lost collision link %q, got %q", fallback, got)
	}
	if _, err := m.RenameViewSymlink(a, "final.wav", nil); err != nil {
		t.Fatal(err)
	}
	a.Filename = "final.wav"
	if target, err := os.Readlink(m.FindViewSymlink(a)); err != nil || target != a.LinkedPath {
		t.Fatalf("lost original absolute target: %q %v", target, err)
	}
	if all, err := os.ReadDir(dir); err != nil || len(all) != 1 {
		t.Fatalf("stale links: %+v %v", all, err)
	}
}

func TestRenameViewCaseChangeAndRedirectedDirectory(t *testing.T) {
	m := newTestViewsManager(t)
	at := time.Now()
	a := ViewAttachmentInfo{ID: "file", ChannelSlug: "drafts", StorageMode: "linked", Filename: "draft.txt",
		LinkedPath: filepath.Join(t.TempDir(), "source.txt"), CreatedAt: at, AttachedAt: at}
	if err := m.EnsureViewSymlink(a.ChannelSlug, a.StorageMode, "", a.LinkedPath, a.Filename, at); err != nil {
		t.Fatal(err)
	}
	undo, err := m.RenameViewSymlink(a, "Draft.txt", nil)
	if err != nil || undo == nil {
		t.Fatalf("case change: %v", err)
	}
	chDir := filepath.Dir(m.viewPath(a, at))
	assertName := func(name string) {
		t.Helper()
		files, err := os.ReadDir(chDir)
		if err != nil || len(files) != 1 || !strings.Contains(files[0].Name(), "_"+name+"_") {
			t.Fatalf("expected %s: %v %v", name, files, err)
		}
	}
	assertName("Draft")
	if err := undo(); err != nil {
		t.Fatal(err)
	}
	assertName("draft")
	a.ChannelSlug = "alias"
	if err := os.Symlink(chDir, filepath.Dir(m.viewPath(a, at))); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RenameViewSymlink(a, "other.txt", nil); err == nil {
		t.Fatal("followed a redirected channel directory")
	}
	assertName("draft")
}
