package db

import (
	"context"
	"path/filepath"
	"testing"
	"time"
)

func TestSearchAndListExtensionAndDateFilters(t *testing.T) {
	ctx := context.Background()
	database, err := Open(filepath.Join(t.TempDir(), "wzyrm.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer database.Close()

	ch, err := database.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}

	createWithTime := func(body, filename, kind string, ts time.Time) string {
		t.Helper()
		var atts []CreateAttachmentInput
		if filename != "" {
			atts = append(atts, CreateAttachmentInput{
				Kind:        kind,
				StorageMode: "managed",
				BlobHash:    "hash_" + filename,
				Filename:    filename,
				MimeType:    "application/octet-stream",
				SizeBytes:   123,
			})
		}
		item, _, err := database.CreateItem(ctx, CreateItemInput{
			ChannelID:   ch.ID,
			Body:        body,
			Attachments: atts,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := database.sql.ExecContext(ctx, `UPDATE items SET created_at = ? WHERE id = ?`, ts.UTC().Format(time.RFC3339Nano), item.ID); err != nil {
			t.Fatal(err)
		}
		return item.ID
	}

	oct10 := time.Date(2026, 10, 10, 14, 0, 0, 0, time.UTC)
	oct15 := time.Date(2026, 10, 15, 18, 30, 0, 500_000_000, time.UTC)
	oct16Midnight := time.Date(2026, 10, 16, 0, 0, 0, 0, time.UTC)
	nov02 := time.Date(2026, 11, 2, 9, 0, 0, 0, time.UTC)
	recent := time.Now().UTC().Add(-2 * time.Hour)

	idXrns := createWithTime("renoise sketch", "Jungle_172.XRNS", "file", oct10)
	idWav := createWithTime("amen loop", "amen_break.wav", "audio", oct15)
	idFakeXrns := createWithTime("notes about xrns", "xrns.txt", "document", oct16Midnight)
	idNov := createWithTime("ableton set", "live_set.als", "file", nov02)
	idRecent := createWithTime("recent synth note", "", "", recent)

	// 1. Extension search operator (case-insensitive, leading dot stripped, ignores "xrns.txt")
	res, err := database.Search(ctx, ParseSearchQuery("ext:.xrns"))
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 || res[0].ID != idXrns {
		t.Fatalf("Search(ext:.xrns) = %d items (%v), want only %s", len(res), res, idXrns)
	}

	resMulti, err := database.Search(ctx, ParseSearchQuery("ext:xrns,WAV"))
	if err != nil {
		t.Fatal(err)
	}
	if len(resMulti) != 2 {
		t.Fatalf("Search(ext:xrns,WAV) = %d items, want 2", len(resMulti))
	}

	// 2. Date exact day filter (must include oct15 and EXCLUDE exact midnight oct16Midnight!)
	resDay, err := database.Search(ctx, ParseSearchQuery("date:2026-10-15"))
	if err != nil {
		t.Fatal(err)
	}
	if len(resDay) != 1 || resDay[0].ID != idWav {
		t.Fatalf("Search(date:2026-10-15) = %d items, want only %s (must not bleed into %s)", len(resDay), idWav, idFakeXrns)
	}

	// 3. Month filter
	resMonth, err := database.Search(ctx, ParseSearchQuery("date:2026-10"))
	if err != nil {
		t.Fatal(err)
	}
	if len(resMonth) != 3 {
		t.Fatalf("Search(date:2026-10) = %d items, want 3", len(resMonth))
	}

	// 4. after: + before: range
	resRange, err := database.Search(ctx, ParseSearchQuery("after:2026-10-15 before:2026-11-01"))
	if err != nil {
		t.Fatal(err)
	}
	if len(resRange) != 2 {
		t.Fatalf("Search(after:2026-10-15 before:2026-11-01) = %d items, want 2", len(resRange))
	}

	// 5. Relative date filter (after:24h)
	resRel, err := database.Search(ctx, ParseSearchQuery("after:24h"))
	if err != nil {
		t.Fatal(err)
	}
	if len(resRel) != 1 || resRel[0].ID != idRecent {
		t.Fatalf("Search(after:24h) = %d items, want only %s", len(resRel), idRecent)
	}

	// 6. ListItems with Ext + After + Before
	afterT, _ := ParseFlexibleDate("2026-11-01", false)
	beforeT, _ := ParseFlexibleDate("2026-11-30", true)
	listed, err := database.ListItems(ctx, ListItemsFilter{
		ChannelID: ch.ID,
		Ext:       "als",
		After:     &afterT,
		Before:    &beforeT,
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(listed) != 1 || listed[0].ID != idNov {
		t.Fatalf("ListItems(ext=als, Nov 2026) = %d items, want only %s", len(listed), idNov)
	}
}

func TestMultipleExtensionAndDomainFilters(t *testing.T) {
	ctx := t.Context()
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	for _, files := range [][]string{{"file.abc", "file.pot"}, {"archive.TAR.GZ", "file.a_c", "file.p%t"}} {
		in := CreateItemInput{ChannelID: ch.ID, Body: "https://one.example/a https://two.example/b"}
		for _, file := range files {
			in.Attachments = append(in.Attachments, CreateAttachmentInput{Kind: "file", Filename: file})
		}
		if _, _, err := d.CreateItem(ctx, in); err != nil {
			t.Fatal(err)
		}
	}
	for _, exts := range []string{"missing,tar.gz", ".a_c,p%t", "gz,a_c,tar.gz"} {
		list, err := d.ListItems(ctx, ListItemsFilter{Ext: exts})
		if err != nil || len(list) != 1 || len(list[0].Attachments) != 3 {
			t.Fatalf("list %q: got %d items, %v", exts, len(list), err)
		}
		hits, err := d.Search(ctx, ParseSearchQuery("domain:missing,two.example ext:"+exts))
		if err != nil || len(hits) != 1 || hits[0].ID != list[0].ID {
			t.Fatalf("search %q: got %d items, %v", exts, len(hits), err)
		}
	}
}
