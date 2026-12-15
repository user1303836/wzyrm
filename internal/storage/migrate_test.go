package storage

import (
	"bytes"
	"context"
	"encoding/json"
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
