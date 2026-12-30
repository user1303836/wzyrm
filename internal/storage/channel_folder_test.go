package storage

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"
)

func testChannelFolder(t *testing.T) *os.Root {
	t.Helper()
	m := migrationStore(t)
	folder, err := m.BindChannelFolder(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, err := m.OpenChannelFolder(folder)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return root
}

func TestChannelFolderPortableNames(t *testing.T) {
	root := testChannelFolder(t)
	for name, want := range map[string]string{
		"../../folder/note.txt": "note.txt", `..\tmp\CON.txt`: "_CON.txt", "a:b\x00c\n.wav": "a_b_c_.wav",
		"../..": "attachment", ".wzyrm-tmp-private": "_.wzyrm-tmp-private", "LPT1.Trk": "_LPT1.Trk",
		"PRN .xml": "_PRN .xml", "Nul": "_Nul", "COM¹.log": "_COM¹.log", "     music.wav.  ": "music.wav",
		"piano 123 Café.wav": "piano 123 Café.wav",
	} {
		staged, err := StageFolderFile(t.Context(), root, strings.NewReader("data"))
		if err != nil {
			t.Fatal(err)
		}
		path, err := staged.Publish(t.Context(), name, nil)
		staged.Finish(err == nil)
		if err != nil || path != filepath.Join(root.Name(), want) {
			t.Errorf("publish %q: %q (%v), want %q", name, path, err, want)
		}
	}
	long := SafeFilename(strings.Repeat("写", 128) + ".png")
	if len(long) > 200 || !utf8.ValidString(long) || !strings.HasSuffix(long, ".png") {
		t.Fatal(long)
	}
}

func TestChannelFolderConcurrentPublishAndRollback(t *testing.T) {
	root := testChannelFolder(t)
	if err := root.Symlink("not-there", "clip.wav"); err != nil {
		t.Fatal(err)
	}
	if err := root.Mkdir("clip (2).wav", 0700); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			staged, err := StageFolderFile(t.Context(), root, strings.NewReader("audio"))
			if err != nil {
				t.Error(err)
				return
			}
			_, err = staged.Publish(t.Context(), "clip.wav", nil)
			staged.Finish(err == nil)
			if err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if files, err := os.ReadDir(root.Name()); err != nil || len(files) != 10 {
		t.Fatal(files, err)
	}
	if target, err := root.Readlink("clip.wav"); err != nil || target != "not-there" {
		t.Fatal("overwrote symlink", target, err)
	}
	f, err := StageFolderFile(t.Context(), root, strings.NewReader("pending"))
	if err != nil {
		t.Fatal(err)
	}
	path, err := f.Publish(t.Context(), "new.wav", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(path, path+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("replacement"), 0600); err != nil {
		t.Fatal(err)
	}
	f.Finish(false)
	if data, err := os.ReadFile(path); err != nil || string(data) != "replacement" {
		t.Fatal("rollback removed a replacement", err)
	}
}

func TestChannelFolderInterruptedStageAndScan(t *testing.T) {
	root := testChannelFolder(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := StageFolderFile(ctx, root, strings.NewReader("partial")); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	rd, wr := io.Pipe()
	go func() { _, _ = wr.Write([]byte("partial")); _ = wr.CloseWithError(io.ErrUnexpectedEOF) }()
	defer rd.Close()
	if _, err := StageFolderFile(t.Context(), root, rd); !errors.Is(err, ErrFolderUnavailable) {
		t.Fatal(err)
	}
	f, err := StageFolderFile(t.Context(), root, strings.NewReader("pending"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.Publish(t.Context(), "rollback.txt", nil); err != nil {
		t.Fatal(err)
	}
	f.Finish(false)
	if files, err := os.ReadDir(root.Name()); err != nil || len(files) != 0 {
		t.Fatal(files, err)
	}
	target := filepath.Join(t.TempDir(), "outside")
	if err := os.WriteFile(target, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := root.Symlink(target, "escape"); err != nil {
		t.Fatal(err)
	}
	if _, _, err := HashFolderFile(t.Context(), root, "escape"); err == nil {
		t.Fatal("followed symlink")
	}
	if _, _, err := HashFolderFile(ctx, root, "escape"); !errors.Is(err, context.Canceled) {
		t.Fatal("ignored cancellation", err)
	}
}

func TestChannelFolderLinkedFileAliases(t *testing.T) {
	m := migrationStore(t)
	base := t.TempDir()
	dir := filepath.Join(base, "mapped")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(base, alias); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(alias, "mapped", "file.txt")
	if err := os.WriteFile(path, []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	if !m.CheckLinkedOriginal(path, "fingerprint") {
		t.Fatal("legitimate ancestor alias marked offline")
	}
	if err := os.Rename(dir, dir+"-moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dir+"-moved", dir); err != nil {
		t.Fatal(err)
	}
	if m.CheckLinkedOriginal(path, "fingerprint") {
		t.Fatal("followed substituted folder")
	}
	if !m.CheckLinkedOnline(path) {
		t.Fatal("legacy explicit links must keep working")
	}
}
