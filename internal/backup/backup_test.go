package backup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	if _, err := m.Configure(ctx, Setup{BackupConfig: BackupConfig{Provider: folder, Destination: dest}, RecoveryKey: m.IssueKey(), KeySaved: true}); err != nil {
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

func activeKey(t *testing.T, m *Manager) string {
	t.Helper()
	secret, err := m.readSecret(m.GetConfig(t.Context()).KeyID)
	if err != nil {
		t.Fatal(err)
	}
	return secret.Key
}

func inspectActive(t *testing.T, m *Manager) InspectResult {
	t.Helper()
	result := m.InspectSource(t.Context(), Source{Active: true})
	if !result.Found {
		t.Fatal(result.Error)
	}
	return result
}

func legacyFixture(t *testing.T, m *Manager, dest string) *Manifest {
	t.Helper()
	ctx := t.Context()
	root := ResolveBackupRoot(dest)
	name := "wzyrm-20261215-100000.db"
	path := filepath.Join(root, "snapshots", name)
	if err := m.db.VacuumInto(ctx, path); err != nil {
		t.Fatal(err)
	}
	lib, err := m.db.LibraryID(ctx)
	if err != nil {
		t.Fatal(err)
	}
	snapshot, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.Sum256(snapshot)
	mf := &Manifest{LatestSnapshot: name, LibraryID: lib, DBSHA256: hex.EncodeToString(h[:]), Version: "0.3.2"}
	files, err := m.db.ListManagedBlobs(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		dst, err := backupBlobPath(filepath.Join(root, "blobs"), f.Hash)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(filepath.Dir(dst), 0700); err != nil {
			t.Fatal(err)
		}
		src, _ := m.store.Store.LocalPath(f.Hash)
		b, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(dst, b, 0600); err != nil {
			t.Fatal(err)
		}
		mf.BlobCount++
		mf.TotalBytes += f.SizeBytes
	}
	raw, err := json.Marshal(mf)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "manifest.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	return mf
}

func TestInvalidBackupDestinationDoesNotWriteIntoWorkingDirectory(t *testing.T) {
	t.Chdir(t.TempDir())
	m := backupHub(t)
	if _, err := m.Configure(t.Context(), Setup{BackupConfig: BackupConfig{Provider: folder, Destination: "."}, RecoveryKey: m.IssueKey(), KeySaved: true}); err != nil {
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
	resolved, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	if got := inspectActive(t, m); got.Path != resolved || len(got.Snapshots) != 1 {
		t.Errorf("wrong set of restore points: %s, %d", got.Path, len(got.Snapshots))
	}
}

func TestBackupIsolatesAnotherLibraryInSameDestination(t *testing.T) {
	m, dest, _ := backupFixture(t)
	ctx := t.Context()
	_, first, err := m.Run(ctx)
	if err != nil {
		t.Fatal(err)
	}
	other := backupHub(t)
	if _, err := other.SetConfig(ctx, BackupConfig{Destination: dest}); err == nil {
		t.Fatal("an older client took over the first library's backups")
	}
	if _, err := other.Configure(ctx, Setup{BackupConfig: BackupConfig{Provider: folder, Destination: dest}, RecoveryKey: other.IssueKey(), KeySaved: true}); err != nil {
		t.Fatal(err)
	}
	for range KeepSnapshots + 1 {
		if _, _, err := other.Run(ctx); err != nil {
			t.Fatal(err)
		}
	}
	if got := inspectActive(t, m); got.LibraryID != first.LibraryID || len(got.Snapshots) != 1 {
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
	got := m.InspectSource(ctx, Source{Path: dest, Legacy: true}).Snapshots
	if len(got) != KeepSnapshots || got[0].Filename != "wzyrm-20250107-000000.db" || got[len(got)-1].Filename != "wzyrm-20250101-000000.db" {
		t.Fatalf("failed backup changed restore points: %+v", got)
	}
}

func TestBackToBackBackupsPreserveBothSnapshots(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, _, _ := backupFixture(t)
		for range 2 {
			if _, _, err := m.Run(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		if got := inspectActive(t, m).Snapshots; len(got) != 2 {
			t.Fatalf("wanted two restore points, got %+v", got)
		}
	})
}

func TestLatestBackupSurvivesReusedTimestampAtRetentionLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m, _, _ := backupFixture(t)
		var names []string
		for range KeepSnapshots + 3 {
			_, mf, err := m.Run(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			names = append(names, mf.LatestSnapshot)
		}
		got := inspectActive(t, m).Snapshots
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
	mf := legacyFixture(t, m, dest)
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
	if _, err := target.Recover(ctx, RestoreRequest{Source: Source{Path: dest, Legacy: true}}); err == nil {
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
		legacyFixture(t, source, dest)
		target := backupHub(t)
		id, err := target.db.LibraryID(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			if _, err := target.Recover(ctx, RestoreRequest{Source: Source{Path: dest, Legacy: true}, ConfirmReplace: true}); err != nil {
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
	legacyFixture(t, source, dest)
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
		if _, err := target.Recover(ctx, RestoreRequest{Source: Source{Path: dest, Legacy: true}}); err == nil {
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
	legacyFixture(t, source, dest)
	target := backupHub(t)
	if _, _, err := target.store.OfflineCache.Put(ctx, strings.NewReader("original recording")); err != nil {
		t.Fatal(err)
	}
	if _, err := target.Recover(ctx, RestoreRequest{Source: Source{Path: dest, Legacy: true}}); err != nil {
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
	manifest := legacyFixture(t, source, dest)
	other := filepath.Join(ResolveBackupRoot(dest), "blobs", "aa", "aa", strings.Repeat("a", 64))
	if err := os.MkdirAll(filepath.Dir(other), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, []byte("unrelated broken file"), 0600); err != nil {
		t.Fatal(err)
	}
	res, err := backupHub(t).Recover(ctx, RestoreRequest{Source: Source{Path: dest, Legacy: true}, Snapshot: manifest.LatestSnapshot})
	if err != nil || res.RestoredBlobs != 1 {
		t.Fatalf("unrelated file affected restore: %+v, %v", res, err)
	}
}

func TestIncrementalBackupSnapshotRetentionAndRestoreToFreshHub(t *testing.T) {
	ctx := context.Background()
	srcDir := t.TempDir()
	backupDest := t.TempDir()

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
	key := mgr.IssueKey()
	if _, err := mgr.Configure(ctx, Setup{RecoveryKey: key, KeySaved: true, BackupConfig: BackupConfig{Provider: folder,
		Destination:   backupDest,
		Label:         "Backup Drive",
		Enabled:       true,
		IntervalHours: 12,
	}}); err != nil {
		t.Fatal(err)
	}

	for range KeepSnapshots {
		if _, _, err := mgr.Run(ctx); err != nil {
			t.Fatal(err)
		}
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

	if _, err := os.Stat(filepath.Join(backupDest, "wzyrm-backup", "manifest.json")); !os.IsNotExist(err) {
		t.Fatal("unexpected plaintext manifest")
	}
	insp := mgr.InspectSource(ctx, Source{Path: backupDest, RecoveryKey: key})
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

	req := RestoreRequest{Source: Source{Path: ResolveBackupRoot(backupDest), RecoveryKey: key}, Snapshot: mf.LatestSnapshot, LibraryID: origLibID}
	res, err := freshMgr.Recover(ctx, req)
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
	corruptSnap := filepath.Join(ResolveBackupRoot(backupDest), "encrypted", mf.LatestSnapshot)
	if err := os.WriteFile(corruptSnap, []byte("not-a-valid-encrypted-point"), 0600); err != nil {
		t.Fatal(err)
	}
	req.ConfirmReplace = true
	if _, err := freshMgr.Recover(ctx, req); err == nil {
		t.Fatal("restored a corrupt recovery point")
	}
	stillID, _ := freshDB.LibraryID(ctx)
	if stillID != origLibID {
		t.Fatalf("live DB damaged by failed restore: library_id=%q", stillID)
	}
}

func TestRestorePreMergeBackupPrunesOrphanMergedViewsAndAllowsRemerge(t *testing.T) {
	m, dest, _ := backupFixture(t)
	ctx := t.Context()
	key := activeKey(t, m)

	chA, _, err := m.db.CreateChannel(ctx, db.CreateChannelInput{Name: "bk-a"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	chB, _, err := m.db.CreateChannel(ctx, db.CreateChannelInput{Name: "bk-b"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	hA, szA, _ := m.store.Store.Put(ctx, strings.NewReader("bk-a-bytes"))
	hB, szB, _ := m.store.Store.Put(ctx, strings.NewReader("bk-b-bytes"))
	itA, _, err := m.db.CreateItem(ctx, db.CreateItemInput{
		ChannelID: chA.ID,
		Attachments: []db.CreateAttachmentInput{
			{Kind: "file", Filename: "a.txt", BlobHash: hA, SizeBytes: szA, StorageMode: "managed"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	itB, _, err := m.db.CreateItem(ctx, db.CreateItemInput{
		ChannelID: chB.ID,
		Attachments: []db.CreateAttachmentInput{
			{Kind: "file", Filename: "b.txt", BlobHash: hB, SizeBytes: szB, StorageMode: "managed"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	_ = m.store.EnsureViewSymlink("bk-a", "managed", hA, "", "a.txt", itA.CreatedAt)
	_ = m.store.EnsureViewSymlink("bk-b", "managed", hB, "", "b.txt", itB.CreatedAt)

	// Take pre-merge encrypted backup S1.
	if _, _, err := m.Run(ctx); err != nil {
		t.Fatalf("backup Run: %v", err)
	}
	insp := m.InspectSource(ctx, Source{Path: dest, RecoveryKey: key})
	if !insp.Found || len(insp.Snapshots) == 0 {
		t.Fatalf("inspect pre-merge backup failed: %+v", insp)
	}

	mergeViews := func(sourceSlugs []string, targetSlug string, files db.MergeViewFiles) (func() error, func() error, error) {
		atts, err := files()
		if err != nil {
			return nil, nil, err
		}
		vf := make([]storage.MergeViewFile, len(atts))
		for i, a := range atts {
			vf[i] = storage.MergeViewFile{
				ID: a.ID, OldChannelSlug: a.OldChannelSlug, StorageMode: a.StorageMode,
				BlobHash: a.BlobHash, LinkedPath: a.LinkedPath, Filename: a.Filename,
				CreatedAt: a.CreatedAt, AttachedAt: a.AttachedAt,
			}
		}
		return m.store.MergeChannelViews(sourceSlugs, targetSlug, vf)
	}

	// Merge bk-a + bk-b -> bk-merged (populates live symlinks in views/bk-merged/).
	if _, _, _, err := m.db.MergeChannels(ctx, db.MergeChannelsInput{
		SourceChannelIDs: []string{chA.ID, chB.ID},
		Name:             "bk-merged",
		MergeViews:       mergeViews,
	}, "me"); err != nil {
		t.Fatalf("initial merge: %v", err)
	}
	if _, err := os.Stat(filepath.Join(m.store.ViewsDir, "bk-merged")); m.store.ViewsEnabled() && err != nil {
		t.Fatalf("expected views/bk-merged after merge: %v", err)
	}

	// Place a regular user file in an unrelated views/ directory; restore must NEVER touch it.
	userDir := filepath.Join(m.store.ViewsDir, "user-keep")
	_ = os.MkdirAll(userDir, 0o755)
	_ = os.WriteFile(filepath.Join(userDir, "keep.txt"), []byte("keep-me"), 0o600)

	// Restore pre-merge backup S1 onto the same hub.
	if _, err := m.Recover(ctx, RestoreRequest{
		Source:         Source{Path: ResolveBackupRoot(dest), RecoveryKey: key},
		Snapshot:       insp.Snapshots[0].Filename,
		LibraryID:      insp.LibraryID,
		ConfirmReplace: true,
	}); err != nil {
		t.Fatalf("Recover pre-merge backup: %v", err)
	}

	// Orphan symlink-only views/bk-merged must be pruned, restored views rebuilt, and user-keep preserved.
	if _, err := os.Lstat(filepath.Join(m.store.ViewsDir, "bk-merged")); !os.IsNotExist(err) {
		t.Fatalf("orphan views/bk-merged survived pre-merge restore: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(userDir, "keep.txt")); err != nil || string(got) != "keep-me" {
		t.Fatalf("user-keep damaged during restore: %q, %v", got, err)
	}
	path := m.store.ViewSymlinkPath("bk-a", hA, "", "a.txt", itA.CreatedAt)
	if !m.store.ViewsEnabled() {
		path, _ = m.store.OriginalLocalPath(hA)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != "bk-a-bytes" {
		t.Fatalf("restored bk-a file missing: %q, %v", got, err)
	}

	// Re-merging bk-a + bk-b -> bk-merged MUST now succeed cleanly (no permanent ErrExist / 409!).
	if _, _, _, err := m.db.MergeChannels(ctx, db.MergeChannelsInput{
		SourceChannelIDs: []string{chA.ID, chB.ID},
		Name:             "bk-merged",
		MergeViews:       mergeViews,
	}, "me"); err != nil {
		t.Fatalf("re-merge after restoring pre-merge backup failed: %v", err)
	}
}
