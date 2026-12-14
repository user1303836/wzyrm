package db

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestLibraryIDPersistenceAndOverride(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "wzyrm.db")

	d1, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	id1, err := d1.LibraryID(ctx)
	if err != nil || id1 == "" {
		t.Fatalf("expected non-empty library_id, got %q err=%v", id1, err)
	}
	if err := d1.Close(); err != nil {
		t.Fatal(err)
	}

	// Reopening the same DB must preserve the exact same library_id.
	d2, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer d2.Close()

	id2, err := d2.LibraryID(ctx)
	if err != nil || id2 != id1 {
		t.Fatalf("library_id changed across reopen: got %q, want %q (err=%v)", id2, id1, err)
	}

	if err := d2.SetLibraryID(ctx, "   "); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("expected ErrInvalidInput for blank library_id, got %v", err)
	}
	const restoredID = "01JRESTOREDLIBRARYID000001"
	if err := d2.SetLibraryID(ctx, restoredID); err != nil {
		t.Fatalf("SetLibraryID: %v", err)
	}
	got, err := d2.LibraryID(ctx)
	if err != nil || got != restoredID {
		t.Fatalf("LibraryID after SetLibraryID = %q, want %q (err=%v)", got, restoredID, err)
	}

	// Verify restored ID persists across another close/reopen.
	_ = d2.Close()
	d3, err := Open(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer d3.Close()
	if got3, err := d3.LibraryID(ctx); err != nil || got3 != restoredID {
		t.Fatalf("LibraryID after second reopen = %q, want %q (err=%v)", got3, restoredID, err)
	}
}

func TestStorageUsageDistinctManagedBlobs(t *testing.T) {
	ctx := context.Background()
	d, err := Open(filepath.Join(t.TempDir(), "wzyrm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}

	hashA := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	hashB := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	_, _, err = d.CreateItem(ctx, CreateItemInput{
		ChannelID: ch.ID,
		Attachments: []CreateAttachmentInput{
			{Kind: "file", StorageMode: "managed", BlobHash: hashA, Filename: "a1.bin", SizeBytes: 1000},
			{Kind: "file", StorageMode: "managed", BlobHash: hashA, Filename: "a2.bin", SizeBytes: 1000}, // deduped hash
			{Kind: "file", StorageMode: "cow_clone", BlobHash: hashB, Filename: "b.bin", SizeBytes: 2500},
			{Kind: "file", StorageMode: "linked", LinkedPath: "/tmp/external.wav", Filename: "ext.wav", SizeBytes: 99999},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	blobs, bytes, err := d.StorageUsage(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if blobs != 2 || bytes != 3500 {
		t.Fatalf("StorageUsage = (%d, %d), want (2, 3500)", blobs, bytes)
	}
}
