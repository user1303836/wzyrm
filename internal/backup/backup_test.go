package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/storage"
)

func backupHub(t *testing.T) *Manager {
	t.Helper()
	cfg := config.Default()
	cfg.SetDataDir(t.TempDir())
	database, err := db.Open(cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { database.Close() })
	files, err := storage.NewManager(cfg)
	if err != nil {
		t.Fatal(err)
	}
	return NewManager(cfg, database, files)
}

func backupFixture(t *testing.T) (*Manager, string, string) {
	t.Helper()
	m := backupHub(t)
	ctx := t.Context()
	dest := t.TempDir()
	if _, err := m.SetConfig(ctx, BackupConfig{Destination: dest}); err != nil {
		t.Fatal(err)
	}
	ch, err := m.db.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	hash, size, err := m.store.Store.Put(ctx, strings.NewReader("original recording"))
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = m.db.CreateItem(ctx, db.CreateItemInput{ChannelID: ch.ID, Attachments: []db.CreateAttachmentInput{
		{Kind: "file", Filename: "take.wav", BlobHash: hash, SizeBytes: size, StorageMode: "managed"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	return m, dest, hash
}

func TestInvalidBackupDestinationDoesNotWriteIntoWorkingDirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	m := backupHub(t)
	if _, err := m.SetConfig(t.Context(), BackupConfig{Destination: "."}); err != nil {
		return
	}
	if _, _, err := m.Run(t.Context()); err == nil {
		t.Fatal("unresolved backup destination wrote into the working directory")
	}
}

func TestBackupDoesNotOverwriteUnrelatedManifestOrPruneOtherDatabases(t *testing.T) {
	m, dest, _ := backupFixture(t)
	foreign := filepath.Join(dest, "manifest.json")
	const original = `{"name":"photo catalog"}`
	if err := os.WriteFile(foreign, []byte(original), 0o600); err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(dest, "wzyrm-backup")
	for _, parent := range []string{dest, root} {
		dir := filepath.Join(parent, "snapshots")
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		for i := range KeepSnapshots {
			if err := os.WriteFile(filepath.Join(dir, fmt.Sprintf("catalog-%d.db", i)), []byte("photos"), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	if _, _, err := m.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got, err := os.ReadFile(foreign); err != nil || string(got) != original {
		t.Error("overwrote the folder's original manifest")
	}
	for _, parent := range []string{dest, root} {
		got, _ := filepath.Glob(filepath.Join(parent, "snapshots", "catalog-*.db"))
		if len(got) != KeepSnapshots {
			t.Error("pruned unrelated databases in", parent)
		}
	}
	if got := m.Inspect(t.Context(), dest); got.Path != root || len(got.Snapshots) != 1 {
		t.Errorf("wrong set of restore points: %s, %d", got.Path, len(got.Snapshots))
	}
}

func TestBackupRejectsAnotherLibraryInSameDestination(t *testing.T) {
	m, dest, _ := backupFixture(t)
	ctx := t.Context()
	_, first, err := m.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	other := backupHub(t)
	if _, err := other.SetConfig(ctx, BackupConfig{Destination: dest}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := other.Run(ctx); err == nil {
		t.Fatal("another library took over the first library's backups")
	}
	if got := m.Inspect(ctx, dest); got.LibraryID != first.LibraryID || len(got.Snapshots) != 1 {
		t.Fatalf("original snapshot changed: %+v", got)
	}
}

func TestFailedBackupPreservesRetainedSnapshots(t *testing.T) {
	m, dest, hash := backupFixture(t)
	ctx := t.Context()
	snaps := filepath.Join(ResolveBackupRoot(dest), "snapshots")
	for i := 1; i <= KeepSnapshots; i++ {
		if err := m.db.VacuumInto(ctx, filepath.Join(snaps, fmt.Sprintf("wzyrm-202501%02d-000000.db", i))); err != nil {
			t.Fatal(err)
		}
	}
	if err := m.store.Store.Delete(ctx, hash); err != nil {
		t.Fatal(err)
	}
	if _, _, err := m.Run(ctx); err == nil {
		t.Fatal("backup succeeded without its original")
	}
	got := m.Inspect(ctx, dest).Snapshots
	if len(got) != KeepSnapshots || got[0].Filename != "wzyrm-20250107-000000.db" || got[len(got)-1].Filename != "wzyrm-20250101-000000.db" {
		t.Fatalf("failed backup changed restore points: %+v", got)
	}
}

func TestBackToBackBackupsPreserveBothSnapshots(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, dest, _ := backupFixture(t)
		for range 2 {
			if _, _, err := m.Run(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		if got := m.Inspect(t.Context(), dest).Snapshots; len(got) != 2 {
			t.Fatalf("wanted two restore points, got %+v", got)
		}
	})
}

func TestLatestBackupSurvivesReusedTimestampAtRetentionLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, dest, _ := backupFixture(t)
		var names []string
		for range KeepSnapshots + 3 {
			_, mf, err := m.Run(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			names = append(names, mf.LatestSnapshot)
		}
		got := m.Inspect(t.Context(), dest).Snapshots
		if len(got) != KeepSnapshots {
			t.Fatal("incorrect retention count", len(got))
		}
		for i, entry := range got {
			if want := names[len(names)-1-i]; entry.Filename != want {
				t.Fatalf("restore point %d: got %s, want %s", i, entry.Filename, want)
			}
		}
	})
}

func TestRestoreRejectsChangedButValidLatestDatabase(t *testing.T) {
	m, dest, _ := backupFixture(t)
	ctx := t.Context()
	_, mf, err := m.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(ResolveBackupRoot(dest), "snapshots", mf.LatestSnapshot)
	snapshot, err := db.Open(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := snapshot.SetMeta(ctx, "unexpected", "altered"); err != nil {
		t.Fatal(err)
	}
	snapshot.Close()
	if _, err := db.CheckSnapshotIntegrity(ctx, p); err != nil {
		t.Fatal(err)
	}
	target := backupHub(t)
	before, _ := target.db.LibraryID(ctx)
	if _, err := target.Restore(ctx, dest, "", true); err == nil {
		t.Fatal("replaced live database with a valid snapshot that disagreed with its checksum")
	}
	if after, _ := target.db.LibraryID(ctx); after != before {
		t.Fatal("library changed")
	}
}

func TestBackToBackRestoresPreserveOriginalSafetyCopy(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		source, dest, _ := backupFixture(t)
		ctx := t.Context()
		if _, _, err := source.Run(ctx); err != nil {
			t.Fatal(err)
		}
		target := backupHub(t)
		id, err := target.db.LibraryID(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if _, err := target.Restore(ctx, dest, "", true); err != nil {
				t.Fatal(err)
			}
		}
		copies, err := filepath.Glob(filepath.Join(target.cfg.DataDir, "wzyrm.db.pre-restore-*"))
		if err != nil || len(copies) != 2 {
			t.Fatalf("lost safety copy: %v, %v", copies, err)
		}
		if got, err := db.CheckSnapshotIntegrity(ctx, copies[0]); err != nil || got != id {
			t.Fatalf("original library not recoverable: %s, %v", got, err)
		}
	})
}

func TestRestoreRequiresEveryOriginalBeforeReplacingLibrary(t *testing.T) {
	source, dest, hash := backupFixture(t)
	ctx := t.Context()
	if _, _, err := source.Run(ctx); err != nil {
		t.Fatal(err)
	}
	original := filepath.Join(ResolveBackupRoot(dest), "blobs", hash[:2], hash[2:4], hash)
	if err := os.Remove(original); err != nil {
		t.Fatal(err)
	}
	for _, cached := range []bool{false, true} {
		target := backupHub(t)
		id, err := target.db.LibraryID(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if cached {
			p, err := target.store.Local.BlobPath(hash)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(filepath.Dir(p), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte("damaged recording!"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := target.Restore(ctx, dest, "", true); err == nil {
			t.Errorf("reported success with missing original (damaged cache %v)", cached)
		}
		if got, err := target.db.LibraryID(ctx); err != nil || got != id {
			t.Errorf("replaced current library with incomplete backup: %s, %v", got, err)
		}
	}
}

func TestRestoreDoesNotCountAnEvictableOfflinePinAsAnOriginal(t *testing.T) {
	source, dest, hash := backupFixture(t)
	ctx := t.Context()
	if _, _, err := source.Run(ctx); err != nil {
		t.Fatal(err)
	}
	target := backupHub(t)
	if _, _, err := target.store.OfflineCache.Put(ctx, strings.NewReader("original recording")); err != nil {
		t.Fatal(err)
	}
	if _, err := target.Restore(ctx, dest, "", true); err != nil {
		t.Fatal(err)
	}
	target.store.PruneOfflineCache(nil)
	if _, ok := target.store.Store.LocalPath(hash); !ok {
		t.Fatal("removing an offline pin removed the only restored file")
	}
}

func TestRestoreOnlyCopiesFilesInChosenSnapshot(t *testing.T) {
	source, dest, _ := backupFixture(t)
	ctx := t.Context()
	_, manifest, err := source.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(ResolveBackupRoot(dest), "blobs", "aa", "aa", strings.Repeat("a", 64))
	if err := os.MkdirAll(filepath.Dir(other), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte("unrelated broken file"), 0600); err != nil {
		t.Fatal(err)
	}
	res, err := backupHub(t).Restore(ctx, dest, manifest.LatestSnapshot, true)
	if err != nil || res.RestoredBlobs != 1 {
		t.Fatalf("unrelated file affected restore: %+v, %v", res, err)
	}
}

func TestIncrementalBackupSnapshotRetentionAndRestoreToFreshHub(t *testing.T) {
	ctx := context.Background()
	srcDir := t.TempDir()
	backupDest := filepath.Join(t.TempDir(), "BackupDrive")

	srcCfg := config.Default()
	srcCfg.SetDataDir(srcDir)
	srcDB, err := db.Open(srcCfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer srcDB.Close()

	srcStore, err := storage.NewManager(srcCfg)
	if err != nil {
		t.Fatal(err)
	}

	origLibID, err := srcDB.LibraryID(ctx)
	if err != nil || origLibID == "" {
		t.Fatalf("origLibID = %q err=%v", origLibID, err)
	}

	ch, err := srcDB.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	payload := []byte("important studio synth patch bytes")
	blobHash, blobSize, err := srcStore.Store.Put(ctx, bytes.NewReader(payload))
	if err != nil {
		t.Fatal(err)
	}
	item, _, err := srcDB.CreateItem(ctx, db.CreateItemInput{
		ChannelID: ch.ID,
		Body:      "UNIQUE_BACKUP_RESTORE_TOKEN_991 patch notes",
		Attachments: []db.CreateAttachmentInput{
			{
				Kind:        "file",
				StorageMode: "managed",
				BlobHash:    blobHash,
				Filename:    "patch.xrns",
				MimeType:    "application/octet-stream",
				SizeBytes:   blobSize,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	mgr := NewManager(srcCfg, srcDB, srcStore)
	if _, err := mgr.SetConfig(ctx, BackupConfig{
		Destination:   backupDest,
		Label:         "Backup Drive",
		Enabled:       true,
		IntervalHours: 12,
	}); err != nil {
		t.Fatal(err)
	}

	// Pre-seed 8 older dummy snapshots so retention (KeepSnapshots = 7) is exercised.
	snapsDir := filepath.Join(backupDest, "wzyrm-backup", "snapshots")
	if err := os.MkdirAll(snapsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 8; i++ {
		name := filepath.Join(snapsDir, "wzyrm-2025010"+string(rune('0'+i))+"-000000.db")
		_ = os.WriteFile(name, []byte("old"), 0o644)
	}

	st, mf, err := mgr.Run(ctx)
	if err != nil {
		t.Fatalf("backup Run: %v", err)
	}
	if st.LastStatus != "ok" || st.ProtectedBlobs != 1 || st.ProtectedBytes != blobSize || st.SnapshotsCount != KeepSnapshots {
		t.Fatalf("unexpected backup status: %+v", st)
	}
	if mf.LibraryID != origLibID || mf.DBSHA256 == "" || mf.BlobCount != 1 {
		t.Fatalf("unexpected manifest: %+v", mf)
	}

	// Verify manifest.json written on disk.
	rawMF, err := os.ReadFile(filepath.Join(backupDest, "wzyrm-backup", "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var parsedMF Manifest
	if err := json.Unmarshal(rawMF, &parsedMF); err != nil || parsedMF.LibraryID != origLibID {
		t.Fatalf("invalid manifest.json: %s", string(rawMF))
	}

	// Inspect works with both parent dir and wzyrm-backup dir.
	insp := mgr.Inspect(ctx, backupDest)
	if !insp.Found || insp.LibraryID != origLibID || insp.BlobCount != 1 || len(insp.Snapshots) != KeepSnapshots {
		t.Fatalf("unexpected inspect: %+v", insp)
	}

	// Restore onto a completely fresh isolated hub!
	freshDir := t.TempDir()
	freshCfg := config.Default()
	freshCfg.SetDataDir(freshDir)
	freshDB, err := db.Open(freshCfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer freshDB.Close()

	freshStore, err := storage.NewManager(freshCfg)
	if err != nil {
		t.Fatal(err)
	}
	freshMgr := NewManager(freshCfg, freshDB, freshStore)

	res, err := freshMgr.Restore(ctx, backupDest, mf.LatestSnapshot, true)
	if err != nil {
		t.Fatalf("Restore: %v", err)
	}
	if !res.OK || res.LibraryID != origLibID || res.RestoredBlobs != 1 {
		t.Fatalf("unexpected restore result: %+v", res)
	}

	// Verify pre-restore safety backup was created in freshDir.
	entries, _ := os.ReadDir(freshDir)
	foundSafety := false
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "wzyrm.db.pre-restore-") {
			foundSafety = true
		}
	}
	if !foundSafety {
		t.Fatal("expected wzyrm.db.pre-restore-* safety snapshot")
	}

	// Verify library_id, item, FTS5 search, and blob bytes all restored cleanly!
	restoredLibID, _ := freshDB.LibraryID(ctx)
	if restoredLibID != origLibID {
		t.Fatalf("restored library_id = %q, want %q", restoredLibID, origLibID)
	}
	restoredItem, err := freshDB.GetItem(ctx, item.ID)
	if err != nil || restoredItem.Body != item.Body {
		t.Fatalf("restored item = %+v err=%v", restoredItem, err)
	}
	hits, err := freshDB.Search(ctx, db.ParseSearchQuery("UNIQUE_BACKUP_RESTORE_TOKEN_991"))
	if err != nil || len(hits) != 1 || hits[0].ID != item.ID {
		t.Fatalf("FTS5 search after restore = %d items err=%v", len(hits), err)
	}
	rsc, _, err := freshStore.Store.Open(ctx, blobHash)
	if err != nil {
		t.Fatalf("open restored blob: %v", err)
	}
	gotBytes, _ := io.ReadAll(rsc)
	rsc.Close()
	if !bytes.Equal(gotBytes, payload) {
		t.Fatalf("restored blob bytes mismatch")
	}

	// Corrupted snapshot must be rejected BEFORE modifying live DB!
	corruptSnap := filepath.Join(snapsDir, "wzyrm-corrupt.db")
	_ = os.WriteFile(corruptSnap, []byte("not-a-valid-sqlite-file"), 0o644)
	if _, err := freshMgr.Restore(ctx, backupDest, "wzyrm-corrupt.db", false); err == nil {
		t.Fatal("expected corrupt snapshot restore to fail")
	}
	stillID, _ := freshDB.LibraryID(ctx)
	if stillID != origLibID {
		t.Fatalf("live DB damaged by failed restore: library_id=%q", stillID)
	}
}
