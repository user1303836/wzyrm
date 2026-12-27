package db

import (
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"testing"
)

func TestCaptureReceiptSurvivesPurgeAndEmptyTrash(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)

	general, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	notes, err := d.GetChannel(ctx, "notes")
	if err != nil {
		t.Fatal(err)
	}

	// 1. Initial capture creates item A.
	inA := CreateItemInput{
		ChannelID: general.ID,
		ActorID:   "device:phone",
		CaptureID: "retry-single-purge",
		Body:      "one save sensitive secret",
	}
	itemA, evA, err := d.CreateItem(ctx, inA)
	if err != nil || evA == nil {
		t.Fatalf("create A: item=%+v ev=%v err=%v", itemA, evA, err)
	}

	// Immediate repeat returns A idempotently without advancing seq.
	seqBefore := itemA.Seq
	dupA, evDup, err := d.CreateItem(ctx, inA)
	if err != nil || evDup != nil || dupA == nil || dupA.ID != itemA.ID || dupA.Seq != seqBefore {
		t.Fatalf("live idempotent retry: item=%+v ev=%v err=%v", dupA, evDup, err)
	}

	// Soft-delete A -> retry returns ErrCaptureDeleted (no new post, no seq advance).
	if _, err := d.SoftDeleteItem(ctx, itemA.ID, "me"); err != nil {
		t.Fatal(err)
	}
	seqAfterSoftDel, err := d.LatestSeq(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got, ev, err := d.CreateItem(ctx, inA); !errors.Is(err, ErrCaptureDeleted) || got != nil || ev != nil {
		t.Fatalf("soft-deleted retry: got=%+v ev=%v err=%v, want ErrCaptureDeleted", got, ev, err)
	}
	if cur, _ := d.LatestSeq(ctx); cur != seqAfterSoftDel {
		t.Fatalf("soft-deleted retry advanced seq from %d to %d", seqAfterSoftDel, cur)
	}
	// Different body with same capture_id while soft-deleted returns ErrConflict (never ErrCaptureDeleted).
	diffA := inA
	diffA.Body = "completely different content"
	if _, _, err := d.CreateItem(ctx, diffA); !errors.Is(err, ErrConflict) {
		t.Fatalf("soft-deleted different body: got %v, want ErrConflict", err)
	}

	// Restore A from Trash -> receipt still points to A, so retry returns 200-equivalent live A again.
	if _, _, err := d.Restore(ctx, "item", itemA.ID, "me"); err != nil {
		t.Fatal(err)
	}
	restoredRetry, evRestoredRetry, err := d.CreateItem(ctx, inA)
	if err != nil || evRestoredRetry != nil || restoredRetry == nil || restoredRetry.ID != itemA.ID {
		t.Fatalf("retry after restore: item=%+v ev=%v err=%v", restoredRetry, evRestoredRetry, err)
	}

	// Soft-delete A again and permanently purge single item.
	if _, err := d.SoftDeleteItem(ctx, itemA.ID, "me"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.PurgeTrash(ctx, "item", itemA.ID); err != nil {
		t.Fatal(err)
	}
	seqAfterPurge, err := d.LatestSeq(ctx)
	if err != nil {
		t.Fatal(err)
	}

	// Verify item content is completely gone while minimal receipt survives with NULL item_id.
	if _, err := d.GetItem(ctx, itemA.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected purged item to be gone, got %v", err)
	}
	var receiptItemID sql.NullString
	var receiptDigest []byte
	if err := d.sql.QueryRowContext(ctx, `SELECT item_id, digest FROM capture_receipts WHERE actor_id=? AND capture_id=?`,
		inA.ActorID, inA.CaptureID).Scan(&receiptItemID, &receiptDigest); err != nil {
		t.Fatalf("expected capture receipt to survive purge: %v", err)
	}
	if receiptItemID.Valid || len(receiptDigest) != 32 {
		t.Fatalf("unexpected surviving receipt: item_id=%+v digest_len=%d", receiptItemID, len(receiptDigest))
	}
	var itemRows int
	if err := d.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM items WHERE id=?`, itemA.ID).Scan(&itemRows); err != nil || itemRows != 0 {
		t.Fatalf("purged item row still exists: count=%d err=%v", itemRows, err)
	}

	// Retry after single-item purge -> ErrCaptureDeleted, no new item, no seq advance.
	if got, ev, err := d.CreateItem(ctx, inA); !errors.Is(err, ErrCaptureDeleted) || got != nil || ev != nil {
		t.Fatalf("post-purge retry: got=%+v ev=%v err=%v, want ErrCaptureDeleted", got, ev, err)
	}
	if cur, _ := d.LatestSeq(ctx); cur != seqAfterPurge {
		t.Fatalf("post-purge retry advanced seq from %d to %d", seqAfterPurge, cur)
	}
	// Reusing purged capture_id with different body OR unrelated channel -> ErrConflict.
	if _, _, err := d.CreateItem(ctx, diffA); !errors.Is(err, ErrConflict) {
		t.Fatalf("post-purge different body: got %v, want ErrConflict", err)
	}
	otherChannel := inA
	otherChannel.ChannelID = notes.ID
	if _, _, err := d.CreateItem(ctx, otherChannel); !errors.Is(err, ErrConflict) {
		t.Fatalf("post-purge unrelated channel: got %v, want ErrConflict", err)
	}

	// 2. Empty Trash with multiple purged items (verifies UNIQUE allows multiple NULL item_ids).
	inB := CreateItemInput{ChannelID: general.ID, ActorID: "device:phone", CaptureID: "retry-empty-1", Body: "trash one"}
	inC := CreateItemInput{ChannelID: notes.ID, ActorID: "device:phone", CaptureID: "retry-empty-2", Body: "trash two"}
	itemB, _, err := d.CreateItem(ctx, inB)
	if err != nil {
		t.Fatal(err)
	}
	itemC, _, err := d.CreateItem(ctx, inC)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.SoftDeleteItem(ctx, itemB.ID, "me"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.SoftDeleteItem(ctx, itemC.ID, "me"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.PurgeTrash(ctx, "", ""); err != nil {
		t.Fatalf("empty trash: %v", err)
	}
	seqAfterEmpty, _ := d.LatestSeq(ctx)
	for _, in := range []CreateItemInput{inA, inB, inC} {
		if got, ev, err := d.CreateItem(ctx, in); !errors.Is(err, ErrCaptureDeleted) || got != nil || ev != nil {
			t.Fatalf("retry %s after empty trash: got=%+v ev=%v err=%v", in.CaptureID, got, ev, err)
		}
	}
	if cur, _ := d.LatestSeq(ctx); cur != seqAfterEmpty {
		t.Fatalf("retries after empty trash advanced seq from %d to %d", seqAfterEmpty, cur)
	}

	// 3. Controls: fresh capture_id AND different actor with same capture_id both succeed normally.
	fresh, evFresh, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: general.ID,
		ActorID:   "device:phone",
		CaptureID: "fresh-control",
		Body:      "one save sensitive secret",
	})
	if err != nil || evFresh == nil || fresh == nil {
		t.Fatalf("fresh capture_id failed: item=%+v ev=%v err=%v", fresh, evFresh, err)
	}
	otherActor := inA
	otherActor.ActorID = "device:laptop"
	otherItem, evOther, err := d.CreateItem(ctx, otherActor)
	if err != nil || evOther == nil || otherItem == nil {
		t.Fatalf("different actor same capture_id failed: item=%+v ev=%v err=%v", otherItem, evOther, err)
	}
}

func TestCaptureReceiptSurvivesReopenCascadeMergeAndRestore(t *testing.T) {
	ctx := t.Context()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "wzyrm.db")

	d, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	general, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	chA, _, err := d.CreateChannel(ctx, CreateChannelInput{Name: "merge-src-a"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	chB, _, err := d.CreateChannel(ctx, CreateChannelInput{Name: "merge-src-b"}, "me")
	if err != nil {
		t.Fatal(err)
	}
	chOther, _, err := d.CreateChannel(ctx, CreateChannelInput{Name: "unrelated-ch"}, "me")
	if err != nil {
		t.Fatal(err)
	}

	// Post + purge in general, post in thread then delete thread, post in chA then merge + purge.
	inPurged := CreateItemInput{ChannelID: general.ID, ActorID: "me", CaptureID: "reopen-purged", Body: "gone forever"}
	purgedItem, _, err := d.CreateItem(ctx, inPurged)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.SoftDeleteItem(ctx, purgedItem.ID, "me"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.PurgeTrash(ctx, "item", purgedItem.ID); err != nil {
		t.Fatal(err)
	}

	th, _, err := d.CreateThread(ctx, general.ID, nil, "temp-thread", "", "me")
	if err != nil {
		t.Fatal(err)
	}
	inThread := CreateItemInput{ChannelID: general.ID, ThreadID: &th.ID, ActorID: "me", CaptureID: "thread-cascaded", Body: "thread note"}
	if _, _, err := d.CreateItem(ctx, inThread); err != nil {
		t.Fatal(err)
	}
	if _, err := d.DeleteThread(ctx, th.ID, "me"); err != nil {
		t.Fatal(err)
	}

	inMerged := CreateItemInput{ChannelID: chA.ID, ActorID: "me", CaptureID: "merged-purged", Body: "before merge"}
	mergedItem, _, err := d.CreateItem(ctx, inMerged)
	if err != nil {
		t.Fatal(err)
	}
	mergeRes, _, _, err := d.MergeChannels(ctx, MergeChannelsInput{
		SourceChannelIDs: []string{chA.ID, chB.ID},
		Name:             "merged-dest",
	}, "me")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.SoftDeleteItem(ctx, mergedItem.ID, "me"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.PurgeTrash(ctx, "item", mergedItem.ID); err != nil {
		t.Fatal(err)
	}

	// Snapshot before closing to verify backup/restore preserves purged receipts and passes FK check.
	snapPath := filepath.Join(dir, "snapshot.db")
	if err := d.VacuumInto(ctx, snapPath); err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopen DB from disk and verify every purged/cascaded receipt still rejects resurrection.
	d, err = Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	if _, _, err := d.CreateItem(ctx, inPurged); !errors.Is(err, ErrCaptureDeleted) {
		t.Fatalf("after reopen, purged retry got %v, want ErrCaptureDeleted", err)
	}
	if _, _, err := d.CreateItem(ctx, inThread); !errors.Is(err, ErrCaptureDeleted) {
		t.Fatalf("after reopen, deleted-thread retry got %v, want ErrCaptureDeleted", err)
	}
	retryMergedDest := inMerged
	retryMergedDest.ChannelID = mergeRes.TargetChannel.ID
	if _, _, err := d.CreateItem(ctx, retryMergedDest); !errors.Is(err, ErrCaptureDeleted) {
		t.Fatalf("after merge+purge+reopen, retry to target channel got %v, want ErrCaptureDeleted", err)
	}
	retryUnrelated := inMerged
	retryUnrelated.ChannelID = chOther.ID
	if _, _, err := d.CreateItem(ctx, retryUnrelated); !errors.Is(err, ErrConflict) {
		t.Fatalf("after merge+purge+reopen, retry to unrelated channel got %v, want ErrConflict", err)
	}

	// Restore snapshot into a brand-new DB and verify purged receipts survive recovery cleanly.
	restored, err := Open(filepath.Join(dir, "restored.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer restored.Close()
	if _, err := restored.RestoreFromSnapshot(ctx, snapPath, filepath.Join(dir, "safety.db")); err != nil {
		t.Fatalf("RestoreFromSnapshot with NULL capture_receipts failed: %v", err)
	}
	if _, _, err := restored.CreateItem(ctx, inPurged); !errors.Is(err, ErrCaptureDeleted) {
		t.Fatalf("after snapshot restore, purged retry got %v, want ErrCaptureDeleted", err)
	}
}

func TestCaptureReceiptsMigrationFromCascadeSchema(t *testing.T) {
	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), "legacy-cascade.db")

	// Start with a normal DB, then downgrade capture_receipts to the exact pre-fix ON DELETE CASCADE DDL.
	d, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	general, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	liveItem, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: general.ID,
		ActorID:   "me",
		CaptureID: "legacy-live-cap",
		Body:      "created before migration",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}

	raw, err := sql.Open("sqlite", sqliteFileURI(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	downgradeSQL := `
		PRAGMA foreign_keys = OFF;
		CREATE TABLE capture_receipts_old (
			actor_id TEXT NOT NULL,
			capture_id TEXT NOT NULL,
			item_id TEXT NOT NULL UNIQUE REFERENCES items(id) ON DELETE CASCADE,
			digest BLOB NOT NULL,
			PRIMARY KEY (actor_id, capture_id)
		);
		INSERT INTO capture_receipts_old (actor_id, capture_id, item_id, digest)
			SELECT actor_id, capture_id, item_id, digest FROM capture_receipts;
		INSERT INTO capture_receipts_old (actor_id, capture_id, item_id, digest)
			VALUES ('me', 'dangling-legacy-cap', 'missing-item-id', zeroblob(32));
		DROP TABLE capture_receipts;
		ALTER TABLE capture_receipts_old RENAME TO capture_receipts;
	`
	if _, err := raw.Exec(downgradeSQL); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	raw.Close()

	// Reopen twice to verify migration + idempotency.
	for attempt := range 2 {
		d, err = Open(dbPath)
		if err != nil {
			t.Fatalf("Open migrated DB (attempt %d): %v", attempt, err)
		}

		// Verify schema now has nullable item_id and ON DELETE SET NULL.
		var notNull int
		if err := d.sql.QueryRowContext(ctx, `SELECT "notnull" FROM pragma_table_info('capture_receipts') WHERE name='item_id'`).Scan(&notNull); err != nil || notNull != 0 {
			t.Fatalf("expected nullable item_id after migration, got notnull=%d err=%v", notNull, err)
		}
		var onDelete string
		if err := d.sql.QueryRowContext(ctx, `SELECT on_delete FROM pragma_foreign_key_list('capture_receipts') WHERE "from"='item_id'`).Scan(&onDelete); err != nil || !strings.EqualFold(onDelete, "SET NULL") {
			t.Fatalf("expected ON DELETE SET NULL after migration, got %q err=%v", onDelete, err)
		}

		// Dangling row should have been normalized to NULL without breaking foreign_key_check.
		var danglingItem sql.NullString
		if err := d.sql.QueryRowContext(ctx, `SELECT item_id FROM capture_receipts WHERE actor_id='me' AND capture_id='dangling-legacy-cap'`).Scan(&danglingItem); err != nil || danglingItem.Valid {
			t.Fatalf("expected dangling item_id normalized to NULL, got %+v err=%v", danglingItem, err)
		}

		if attempt == 0 {
			// Existing live receipt still returns item idempotently.
			dup, ev, err := d.CreateItem(ctx, CreateItemInput{
				ChannelID: general.ID,
				ActorID:   "me",
				CaptureID: "legacy-live-cap",
				Body:      "created before migration",
			})
			if err != nil || ev != nil || dup == nil || dup.ID != liveItem.ID {
				t.Fatalf("migrated live receipt failed: dup=%+v ev=%v err=%v", dup, ev, err)
			}

			// Now soft-delete and permanently purge the pre-migration item.
			if _, err := d.SoftDeleteItem(ctx, liveItem.ID, "me"); err != nil {
				t.Fatal(err)
			}
			if _, err := d.PurgeTrash(ctx, "item", liveItem.ID); err != nil {
				t.Fatal(err)
			}
		}

		// After purge (and after second reopen), retry must return ErrCaptureDeleted, never resurrect.
		if got, ev, err := d.CreateItem(ctx, CreateItemInput{
			ChannelID: general.ID,
			ActorID:   "me",
			CaptureID: "legacy-live-cap",
			Body:      "created before migration",
		}); !errors.Is(err, ErrCaptureDeleted) || got != nil || ev != nil {
			t.Fatalf("attempt %d post-purge retry got item=%+v ev=%v err=%v, want ErrCaptureDeleted", attempt, got, ev, err)
		}

		if err := d.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
