package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/user1303836/wzyrm/internal/config"
)

func migrationStore(t *testing.T) *Manager {
	t.Helper()
	cfg := config.Default()
	cfg.SetDataDir(t.TempDir())
	mgr, err := NewManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return mgr
}

func pendingCleanup(mgr *Manager, source, target string) *Migrator {
	state, _ := json.Marshal(MigrationState{
		Phase: "completed", CanCleanup: true, SourceBlobDir: source, TargetBlobDir: target,
	})
	return NewMigrator(mgr, MigratorHooks{
		GetMeta: func(context.Context, string) (string, bool, error) {
			return string(state), true, nil
		},
	})
}

func TestMigrationRejectsNestedDestinationBeforeCopy(t *testing.T) {
	mgr := migrationStore(t)
	done := make(chan struct{})
	m := NewMigrator(mgr, MigratorHooks{OnProgress: func(st MigrationState) {
		if st.Phase == "completed" || st.Phase == "failed" {
			close(done)
		}
	}})
	if _, err := m.Start(filepath.Join(mgr.CurrentBlobDir(), "new"), ""); err == nil {
		<-done
		t.Fatal("migration allowed a destination inside its source")
	}
}

func TestMigrationWaitsForInFlightCapture(t *testing.T) {
	mgr := migrationStore(t)
	reader, writer := io.Pipe()
	defer writer.Close()
	saved := make(chan string, 1)
	go func() {
		defer reader.Close()
		hash, _, err := mgr.Store.Put(t.Context(), reader)
		if err != nil {
			t.Error(err)
		}
		saved <- hash
	}()
	if _, err := writer.Write([]byte("first part")); err != nil {
		t.Fatal(err)
	}
	catchingUp := make(chan struct{})
	done := make(chan MigrationState, 1)
	m := NewMigrator(mgr, MigratorHooks{OnProgress: func(st MigrationState) {
		switch st.Phase {
		case "catching_up":
			close(catchingUp)
		case "completed", "failed":
			done <- st
		}
	}})
	if _, err := m.Start(t.TempDir(), ""); err != nil {
		t.Fatal(err)
	}
	select {
	case <-catchingUp:
	case st := <-done:
		t.Fatal(st)
	}
	select {
	case st := <-done:
		t.Error("migration finished during pending capture")
		done <- st
	case <-time.After(100 * time.Millisecond):
	}
	writer.Close()
	hash := <-saved
	if st := <-done; st.Phase != "completed" || st.TotalFiles != 1 || st.TotalBytes != int64(len("first part")) || st.BytesDone != st.TotalBytes {
		t.Fatal(st)
	}
	if _, ok := mgr.Store.LocalPath(hash); !ok {
		t.Fatal("newly saved capture stranded on previous volume")
	}
}

type cleanupCheckpoint struct {
	context.Context
	check func()
}

func (c *cleanupCheckpoint) Err() error {
	if check := c.check; check != nil {
		c.check = nil
		check()
	}
	return c.Context.Err()
}

func TestMigrationCannotSwitchBackDuringCleanupVerification(t *testing.T) {
	mgr := migrationStore(t)
	hash, _, err := mgr.Store.Put(t.Context(), bytes.NewBufferString("take"))
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan MigrationState, 2)
	m := NewMigrator(mgr, MigratorHooks{OnProgress: func(st MigrationState) {
		if st.Phase == "completed" || st.Phase == "failed" {
			done <- st
		}
	}})
	if _, err := m.Start(t.TempDir(), ""); err != nil {
		t.Fatal(err)
	}
	if st := <-done; !st.CanCleanup {
		t.Fatalf("migration did not complete: %+v", st)
	}
	ctx := &cleanupCheckpoint{Context: t.Context(), check: func() {
		if _, err := m.Start("", ""); err == nil {
			t.Errorf("reverse migration started during cleanup: %s", (<-done).Phase)
		} else if !errors.Is(err, ErrMigrationInProgress) {
			t.Error(err)
		}
	}}
	if _, err := m.Cleanup(ctx); err != nil {
		t.Fatal(err)
	}
	if _, ok := mgr.Store.LocalPath(hash); !ok {
		t.Fatal("cleanup removed the active original after a concurrent switch")
	}
}

func TestMigrationCleanupProtectsActiveStorage(t *testing.T) {
	for _, layout := range []string{"nested", "alias", "reverted"} {
		t.Run(layout, func(t *testing.T) {
			mgr := migrationStore(t)
			source := mgr.CurrentBlobDir()
			hash, _, err := mgr.Store.Put(t.Context(), bytes.NewBufferString("only original"))
			if err != nil {
				t.Fatal(err)
			}
			target := filepath.Join(t.TempDir(), "blobs")
			switch layout {
			case "nested":
				target = filepath.Join(source, "external", "blobs")
			case "alias":
				if err := os.Symlink(source, target); err != nil {
					t.Skip(err)
				}
			}
			if layout != "alias" {
				dest := blobPathInDir(target, hash)
				if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
					t.Fatal(err)
				}
				if err := copyFileAtomic(blobPathInDir(source, hash), dest); err != nil {
					t.Fatal(err)
				}
			}
			if layout != "reverted" {
				if err := mgr.SwapDestination(target, "", ""); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := pendingCleanup(mgr, source, target).Cleanup(t.Context()); err == nil {
				t.Error("cleanup accepted an unsafe migration")
			}
			if _, ok := mgr.Store.LocalPath(hash); !ok {
				t.Fatal("cleanup deleted the active file")
			}
		})
	}
}

func TestMigrationRechecksChangedFilesAtCutover(t *testing.T) {
	for _, mode := range []string{"replacement", "rewrite", "symlink"} {
		t.Run(mode, func(t *testing.T) {
			mgr := migrationStore(t)
			if mode == "symlink" && !mgr.ViewsEnabled() {
				t.Skip("requires filesystem symlinks")
			}
			hash, _, err := mgr.Store.Put(t.Context(), bytes.NewBufferString("take"))
			if err != nil {
				t.Fatal(err)
			}
			source := mgr.CurrentBlobDir()
			done := make(chan MigrationState, 1)
			m := NewMigrator(mgr, MigratorHooks{OnProgress: func(st MigrationState) {
				switch st.Phase {
				case "catching_up":
					dest := blobPathInDir(st.TargetBlobDir, hash)
					switch mode {
					case "replacement":
						info, err := os.Stat(dest)
						if err != nil {
							t.Error(err)
							return
						}
						if err := os.WriteFile(dest+".new", []byte("lost"), 0600); err != nil {
							t.Error(err)
						} else if err := os.Chtimes(dest+".new", info.ModTime(), info.ModTime()); err != nil {
							t.Error(err)
						} else if err := os.Rename(dest+".new", dest); err != nil {
							t.Error(err)
						}
					case "rewrite":
						if err := os.WriteFile(dest, []byte("lost"), 0600); err != nil {
							t.Error(err)
						} else if err := os.Chtimes(dest, time.Unix(1, 0), time.Unix(1, 0)); err != nil {
							t.Error(err)
						}
					case "symlink":
						if err := os.Remove(dest); err != nil {
							t.Error(err)
						} else if err := os.Symlink(blobPathInDir(source, hash), dest); err != nil {
							t.Error(err)
						}
					}
				case "completed", "failed":
					done <- st
				}
			}})
			if _, err := m.Start(t.TempDir(), ""); err != nil {
				t.Fatal(err)
			}
			st := <-done
			if st.Phase == "failed" && mgr.CurrentBlobDir() != source {
				t.Fatal("switched despite failed verification")
			}
			path, ok := mgr.Store.LocalPath(hash)
			info, err := os.Lstat(path)
			if err != nil || !ok || !info.Mode().IsRegular() {
				t.Fatalf("active file depends on previous storage: %v, %v", info, err)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != "take" {
				t.Fatalf("activated damaged file %q, %v", data, err)
			}
		})
	}
}

func TestMigrationCleanupRejectsLinksToOldStorage(t *testing.T) {
	for _, depth := range []int{0, 1, 2} {
		mgr := migrationStore(t)
		hash, _, err := mgr.Store.Put(t.Context(), bytes.NewBufferString("original"))
		if err != nil {
			t.Fatal(err)
		}
		source, target := mgr.CurrentBlobDir(), t.TempDir()
		src, dest := blobPathInDir(source, hash), blobPathInDir(target, hash)
		for range depth {
			src, dest = filepath.Dir(src), filepath.Dir(dest)
		}
		if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(src, dest); err != nil {
			t.Skip(err)
		}
		if err := mgr.SwapDestination(target, "", ""); err != nil {
			t.Fatal(err)
		}
		if _, err := pendingCleanup(mgr, source, target).Cleanup(t.Context()); err == nil {
			t.Errorf("cleanup followed a symlink at depth %d", depth)
		}
		if _, ok := mgr.Store.LocalPath(hash); !ok {
			t.Errorf("cleanup destroyed the only copy at depth %d", depth)
		}
	}
}

func TestMigrationCleanupVerifiesEveryDestinationBeforeRemovingOriginals(t *testing.T) {
	mgr := migrationStore(t)
	source := mgr.CurrentBlobDir()
	target := filepath.Join(t.TempDir(), "blobs")
	var hashes []string
	for i := range 128 {
		hash, _, err := mgr.Store.Put(t.Context(), bytes.NewReader([]byte{byte(i)}))
		if err != nil {
			t.Fatal(err)
		}
		hashes = append(hashes, hash)
		dest := blobPathInDir(target, hash)
		if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
			t.Fatal(err)
		}
		if err := copyFileAtomic(blobPathInDir(source, hash), dest); err != nil {
			t.Fatal(err)
		}
	}
	slices.Sort(hashes)
	if err := os.WriteFile(blobPathInDir(target, hashes[1]), []byte{255}, 0600); err != nil {
		t.Fatal(err)
	}
	if err := mgr.SwapDestination(target, "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := pendingCleanup(mgr, source, target).Cleanup(t.Context()); err == nil {
		t.Error("accepted a same-size corrupt destination")
	}
	if n, _ := scanBlobDirStats(source); n != int64(len(hashes)) {
		t.Fatalf("only %d originals remain", n)
	}
}
