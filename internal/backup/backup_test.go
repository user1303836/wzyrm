package backup

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/user1303836/wzyrm/internal/config"
	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/storage"
)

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
