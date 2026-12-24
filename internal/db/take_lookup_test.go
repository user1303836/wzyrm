package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func openTakeTestDB(t *testing.T) *DB {
	t.Helper()
	d, err := Open(filepath.Join(t.TempDir(), "take.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { d.Close() })
	return d
}

func testSHA256(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func makeTestWAV(tag string) []byte {
	// Minimal canonical 44-byte RIFF/WAVE header + payload so we can test 24-byte RIFF edits.
	buf := make([]byte, 64)
	copy(buf[0:4], "RIFF")
	copy(buf[8:12], "WAVE")
	copy(buf[12:16], "fmt ")
	copy(buf[36:40], "data")
	copy(buf[40:], tag)
	return buf
}

func TestTakeLookupSinglePostRIFFEditAndSplitSave(t *testing.T) {
	d := openTakeTestDB(t)
	ctx := t.Context()

	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}

	seedBytes := makeTestWAV("seed-take-01")
	seedHash := testSHA256(seedBytes)
	// Simulate a 24-byte RIFF header edit: exact SHA-256 changes -> 0 hits.
	editedBytes := append([]byte(nil), seedBytes...)
	for i := 0; i < 24; i++ {
		editedBytes[i] ^= 0x5a
	}
	editedHash := testSHA256(editedBytes)

	comp1Hash := testSHA256([]byte("comp-kick"))
	comp2Hash := testSHA256([]byte("comp-snare"))
	comp3Hash := testSHA256([]byte("comp-hat"))
	dur1 := int64(2450)
	dur2 := int64(1800)

	longBody := "   Late night\n\n  bounce session   " + strings.Repeat("word ", 40)
	item, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: ch.ID,
		Body:      longBody,
		Attachments: []CreateAttachmentInput{
			{Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "lead.wav", MimeType: "audio/wav", SizeBytes: int64(len(seedBytes)), DurationMs: &dur1},
			{Kind: "audio", StorageMode: "managed", BlobHash: comp1Hash, Filename: "kick.wav", MimeType: "audio/wav", SizeBytes: 1024, DurationMs: &dur2},
			{Kind: "audio", StorageMode: "cow_clone", BlobHash: comp2Hash, Filename: "snare.wav", MimeType: "audio/wav", SizeBytes: 2048},
			{Kind: "file", StorageMode: "managed", BlobHash: comp3Hash, Filename: "notes.txt", MimeType: "text/plain", SizeBytes: 512},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// 1. 1 post / 3 companions.
	res, err := d.TakeLookup(ctx, TakeLookupInput{
		SHA256: seedHash,
		Scope:  LiveScope{LocalOwner: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != TakeStatusOK || res.ScopedChannelID != "" || len(res.Posts) != 1 {
		t.Fatalf("unexpected lookup result: %+v", res)
	}
	if !res.Capabilities.CanReadContent || !res.Capabilities.CanJumpChannel {
		t.Fatalf("expected full owner capabilities, got %+v", res.Capabilities)
	}
	p := res.Posts[0]
	if p.ItemID != item.ID || p.ItemSeq != item.Seq || p.ChannelID != ch.ID || p.ChannelSlug != "general" || p.ChannelName != ch.Name || p.CompanionOverflow {
		t.Fatalf("unexpected post metadata: %+v", p)
	}
	if p.CreatedAt == "" || len([]rune(p.Snippet)) > TakeSnippetMaxRunes || !strings.HasSuffix(p.Snippet, "…") || strings.Contains(p.Snippet, "\n") {
		t.Fatalf("unexpected snippet/created_at: snippet=%q created_at=%q", p.Snippet, p.CreatedAt)
	}
	if len(p.Matched) != 1 || p.Matched[0].ID != item.Attachments[0].ID || p.Matched[0].SortOrder != 0 || p.Matched[0].DurationMs == nil || *p.Matched[0].DurationMs != dur1 {
		t.Fatalf("unexpected matched: %+v", p.Matched)
	}
	if len(p.Companions) != 3 {
		t.Fatalf("len(companions) = %d, want 3", len(p.Companions))
	}
	wantNames := []string{"kick.wav", "snare.wav", "notes.txt"}
	for i, want := range wantNames {
		c := p.Companions[i]
		if c.Filename != want || c.SortOrder != i+1 || c.ChannelID != ch.ID || c.ItemID != item.ID {
			t.Fatalf("companion[%d] = %+v, want filename=%q sort_order=%d", i, c, want, i+1)
		}
	}
	if p.Companions[0].DurationMs == nil || *p.Companions[0].DurationMs != dur2 || p.Companions[1].DurationMs != nil {
		t.Fatalf("unexpected companion durations: %+v", p.Companions)
	}

	// 2. 24-byte RIFF edit -> 0 hits (not_found, non-nil empty posts).
	miss, err := d.TakeLookup(ctx, TakeLookupInput{
		SHA256: editedHash,
		Scope:  LiveScope{LocalOwner: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if miss.Status != TakeStatusNotFound || miss.Posts == nil || len(miss.Posts) != 0 {
		t.Fatalf("expected not_found on 24-byte RIFF edit, got %+v", miss)
	}

	// 3. Split save (1 post / 0 companions, plus duplicate alias of seed on same post -> no_companions).
	soloHash := testSHA256(makeTestWAV("split-solo"))
	soloItem, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: ch.ID,
		Body:      "",
		Attachments: []CreateAttachmentInput{
			{Kind: "audio", StorageMode: "managed", BlobHash: soloHash, Filename: "solo.wav", MimeType: "audio/wav", SizeBytes: 64},
			{Kind: "audio", StorageMode: "managed", BlobHash: soloHash, Filename: "solo_alias.wav", MimeType: "audio/wav", SizeBytes: 64},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	soloRes, err := d.TakeLookup(ctx, TakeLookupInput{
		SHA256: soloHash,
		Scope:  LiveScope{LocalOwner: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if soloRes.Status != TakeStatusNoCompanions || len(soloRes.Posts) != 1 {
		t.Fatalf("expected no_companions, got %+v", soloRes)
	}
	if soloRes.Posts[0].ItemID != soloItem.ID || soloRes.Posts[0].Snippet != "" || len(soloRes.Posts[0].Matched) != 2 || soloRes.Posts[0].Companions == nil || len(soloRes.Posts[0].Companions) != 0 {
		t.Fatalf("unexpected solo post: %+v", soloRes.Posts[0])
	}
	if soloRes.Posts[0].Matched[0].Filename != "solo.wav" || soloRes.Posts[0].Matched[1].Filename != "solo_alias.wav" {
		t.Fatalf("aliases/order not preserved: %+v", soloRes.Posts[0].Matched)
	}
}

func TestTakeLookupEightPostsPreserves24OccurrencesAndStopsAtNine(t *testing.T) {
	d := openTakeTestDB(t)
	ctx := t.Context()

	gen, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	notes, err := d.GetChannel(ctx, "notes")
	if err != nil {
		t.Fatal(err)
	}

	seedHash := testSHA256(makeTestWAV("multi-post-seed"))
	sharedCompA := testSHA256([]byte("shared-comp-a"))
	sharedCompB := testSHA256([]byte("shared-comp-b"))
	sharedCompC := testSHA256([]byte("shared-comp-c"))

	createdIDs := make([]string, 0, 9)
	for i := 0; i < 8; i++ {
		chID := gen.ID
		if i < 2 {
			chID = notes.ID
		}
		it, _, err := d.CreateItem(ctx, CreateItemInput{
			ChannelID: chID,
			Body:      fmt.Sprintf("take post %d", i),
			Attachments: []CreateAttachmentInput{
				{Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "seed.wav", MimeType: "audio/wav", SizeBytes: 64},
				{Kind: "audio", StorageMode: "managed", BlobHash: sharedCompA, Filename: "stem-a.wav", MimeType: "audio/wav", SizeBytes: 100},
				{Kind: "audio", StorageMode: "managed", BlobHash: sharedCompB, Filename: "stem-b.wav", MimeType: "audio/wav", SizeBytes: 200},
				{Kind: "audio", StorageMode: "managed", BlobHash: sharedCompC, Filename: "stem-c.wav", MimeType: "audio/wav", SizeBytes: 300},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		ts := fmt.Sprintf("2026-06-01T12:00:0%dZ", i)
		if i == 6 {
			ts = "2026-06-01T12:00:06.2Z"
		} else if i == 7 {
			ts = "2026-06-01T12:00:06.25Z"
		}
		if _, err := d.sql.ExecContext(ctx, `UPDATE items SET created_at = ? WHERE id = ?`, ts, it.ID); err != nil {
			t.Fatal(err)
		}
		createdIDs = append(createdIDs, it.ID)
	}

	res8, err := d.TakeLookup(ctx, TakeLookupInput{
		SHA256: seedHash,
		Scope:  LiveScope{LocalOwner: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res8.Status != TakeStatusOK || len(res8.Posts) != 8 {
		t.Fatalf("8 posts lookup = status:%s len:%d, want ok/8", res8.Status, len(res8.Posts))
	}
	if res8.Posts[0].ItemID != createdIDs[7] || res8.Posts[1].ItemID != createdIDs[6] || res8.Posts[7].ItemID != createdIDs[0] {
		t.Fatalf("posts not ordered created_at DESC: got [%s, %s, ..., %s], want [%s, %s, ..., %s]",
			res8.Posts[0].ItemID, res8.Posts[1].ItemID, res8.Posts[7].ItemID,
			createdIDs[7], createdIDs[6], createdIDs[0])
	}
	totalCompanions := 0
	for _, p := range res8.Posts {
		totalCompanions += len(p.Companions)
	}
	if totalCompanions != 24 {
		t.Fatalf("total companion occurrences = %d, want 24 (never deduplicate across posts)", totalCompanions)
	}

	// Add 9th matching post -> hard stop too_many_posts with zero partial post list.
	_, _, err = d.CreateItem(ctx, CreateItemInput{
		ChannelID: gen.ID,
		Body:      "ninth post",
		Attachments: []CreateAttachmentInput{
			{Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "seed.wav", MimeType: "audio/wav", SizeBytes: 64},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	res9, err := d.TakeLookup(ctx, TakeLookupInput{
		SHA256: seedHash,
		Scope:  LiveScope{LocalOwner: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res9.Status != TakeStatusTooManyPosts || res9.Posts == nil || len(res9.Posts) != 0 {
		t.Fatalf("9th post expected too_many_posts with empty posts, got %+v", res9)
	}

	// Narrowing to channel "notes" (by slug, #slug, or ID) finds only the 2 posts in notes -> ok.
	for _, chRef := range []string{"notes", "#notes", notes.ID} {
		scoped, err := d.TakeLookup(ctx, TakeLookupInput{
			SHA256:    seedHash,
			ChannelID: chRef,
			Scope:     LiveScope{LocalOwner: true},
		})
		if err != nil {
			t.Fatalf("scoped %q err: %v", chRef, err)
		}
		if scoped.Status != TakeStatusOK || scoped.ScopedChannelID != notes.ID || len(scoped.Posts) != 2 {
			t.Fatalf("scoped %q = %+v, want ok with 2 posts in %s", chRef, scoped, notes.ID)
		}
	}
}

func TestTakeLookupCompanionCap16Allowed17ReturnsBoundedStubs(t *testing.T) {
	d := openTakeTestDB(t)
	ctx := t.Context()

	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	seedHash := testSHA256(makeTestWAV("comp-cap-seed"))
	atts := make([]CreateAttachmentInput, 0, 22)
	atts = append(atts, CreateAttachmentInput{
		Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "seed.wav", MimeType: "audio/wav", SizeBytes: 64,
	})
	for i := 0; i < 16; i++ {
		atts = append(atts, CreateAttachmentInput{
			Kind: "audio", StorageMode: "managed", BlobHash: testSHA256([]byte(fmt.Sprintf("c-%d", i))),
			Filename: fmt.Sprintf("comp-%02d.wav", i), MimeType: "audio/wav", SizeBytes: 128,
		})
	}
	// Linked, virtual boolean/string/derived_kind, and malformed-hash rows must be excluded BEFORE counting.
	atts = append(atts,
		CreateAttachmentInput{Kind: "audio", StorageMode: "linked", LinkedPath: "/tmp/linked-1.wav", BlobHash: testSHA256([]byte("l1")), Filename: "linked-1.wav", SizeBytes: 128},
		CreateAttachmentInput{Kind: "audio", StorageMode: "linked", LinkedPath: "/tmp/linked-2.wav", Filename: "linked-2.wav", SizeBytes: 128},
		CreateAttachmentInput{Kind: "audio", StorageMode: "managed", BlobHash: testSHA256([]byte("virt-1")), Filename: "slice.wav", SizeBytes: 128, Metadata: map[string]any{"derived_kind": "audio_loop", "start_ms": 0, "end_ms": 500}},
		CreateAttachmentInput{Kind: "audio", StorageMode: "managed", BlobHash: testSHA256([]byte("virt-str1")), Filename: "vstr.wav", SizeBytes: 128, Metadata: map[string]any{"virtual": "1"}},
		CreateAttachmentInput{Kind: "audio", StorageMode: "managed", BlobHash: "not-a-64-hex-hash", Filename: "badhash.wav", SizeBytes: 128},
	)

	it, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID:   ch.ID,
		Body:        "sixteen companions",
		Attachments: atts,
	})
	if err != nil {
		t.Fatal(err)
	}
	nowStr := formatSortableTime(time.Now().UTC())
	if _, err := d.sql.ExecContext(ctx, `
		INSERT INTO attachments (id, item_id, kind, storage_mode, blob_hash, filename, mime_type, size_bytes, created_at)
		VALUES ('region-fake-1', ?, 'audio', 'managed', ?, 'region.wav', 'audio/wav', 128, ?)
	`, it.ID, testSHA256([]byte("reg")), nowStr); err != nil {
		t.Fatal(err)
	}
	if _, err := d.sql.ExecContext(ctx, `
		INSERT INTO attachments (id, item_id, kind, storage_mode, blob_hash, filename, mime_type, size_bytes, created_at, deleted_at)
		VALUES ('att-deleted-1', ?, 'audio', 'managed', ?, 'gone.wav', 'audio/wav', 128, ?, ?)
	`, it.ID, testSHA256([]byte("del")), nowStr, nowStr); err != nil {
		t.Fatal(err)
	}

	res16, err := d.TakeLookup(ctx, TakeLookupInput{
		SHA256: seedHash,
		Scope:  LiveScope{LocalOwner: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res16.Status != TakeStatusOK || len(res16.Posts) != 1 || len(res16.Posts[0].Companions) != 16 || res16.Posts[0].CompanionOverflow {
		t.Fatalf("16 eligible companions (+ linked/virtual/deleted/malformed) got %+v", res16)
	}

	// Add a second matching post with only 2 companions, AND add a 17th companion to the first post ->
	// too_many_companions returns bounded stubs for BOTH posts with companions: [] and companion_overflow: true on overflowing post only (#18).
	smallPost, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: ch.ID,
		Body:      "small post",
		Attachments: []CreateAttachmentInput{
			{Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "seed.wav", MimeType: "audio/wav", SizeBytes: 64},
			{Kind: "audio", StorageMode: "managed", BlobHash: testSHA256([]byte("s-1")), Filename: "s1.wav", MimeType: "audio/wav", SizeBytes: 128},
			{Kind: "audio", StorageMode: "managed", BlobHash: testSHA256([]byte("s-2")), Filename: "s2.wav", MimeType: "audio/wav", SizeBytes: 128},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.sql.ExecContext(ctx, `
		INSERT INTO attachments (id, item_id, kind, storage_mode, blob_hash, filename, mime_type, size_bytes, created_at)
		VALUES (?, ?, 'audio', 'managed', ?, 'comp-16.wav', 'audio/wav', 128, ?)
	`, d.NewID(), it.ID, testSHA256([]byte("c-16")), nowStr); err != nil {
		t.Fatal(err)
	}

	res17, err := d.TakeLookup(ctx, TakeLookupInput{
		SHA256: seedHash,
		Scope:  LiveScope{LocalOwner: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	if res17.Status != TakeStatusTooManyCompanions || len(res17.Posts) != 2 {
		t.Fatalf("17th companion expected too_many_companions with 2 matched post stubs, got %+v", res17)
	}
	byID := map[string]TakePost{}
	for _, p := range res17.Posts {
		if p.Companions == nil || len(p.Companions) != 0 {
			t.Fatalf("expected empty companions on overflow stub %s, got %+v", p.ItemID, p.Companions)
		}
		if len(p.Matched) != 1 {
			t.Fatalf("expected matched populated on overflow stub %s, got %+v", p.ItemID, p.Matched)
		}
		byID[p.ItemID] = p
	}
	if !byID[it.ID].CompanionOverflow || byID[smallPost.ID].CompanionOverflow {
		t.Fatalf("expected companion_overflow=true on heavy post and false on small post, got heavy=%v small=%v",
			byID[it.ID].CompanionOverflow, byID[smallPost.ID].CompanionOverflow)
	}
}

func TestTakeLookupFiltersScopeAndEligibilityBeforeCounting(t *testing.T) {
	d := openTakeTestDB(t)
	ctx := t.Context()

	gen, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	notes, err := d.GetChannel(ctx, "notes")
	if err != nil {
		t.Fatal(err)
	}

	seedHash := testSHA256(makeTestWAV("scope-before-limit-seed"))
	compHash := testSHA256([]byte("scope-comp"))
	evalNow := time.Date(2026, 6, 1, 12, 0, 0, 250_000_000, time.UTC)

	readable, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: gen.ID,
		Body:      "readable post",
		Attachments: []CreateAttachmentInput{
			{Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "seed.wav", MimeType: "audio/wav", SizeBytes: 64},
			{Kind: "audio", StorageMode: "managed", BlobHash: compHash, Filename: "comp.wav", MimeType: "audio/wav", SizeBytes: 128},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	for i := 0; i < 10; i++ {
		if _, _, err := d.CreateItem(ctx, CreateItemInput{
			ChannelID: notes.ID,
			Body:      fmt.Sprintf("secret notes %d", i),
			Attachments: []CreateAttachmentInput{
				{Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "seed.wav", SizeBytes: 64},
			},
		}); err != nil {
			t.Fatal(err)
		}
	}

	for i := 0; i < 2; i++ {
		delIt, _, err := d.CreateItem(ctx, CreateItemInput{
			ChannelID: gen.ID,
			Body:      "deleted item",
			Attachments: []CreateAttachmentInput{
				{Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "seed.wav", SizeBytes: 64},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.SoftDeleteItem(ctx, delIt.ID, "me"); err != nil {
			t.Fatal(err)
		}
	}

	for i := 0; i < 2; i++ {
		it, _, err := d.CreateItem(ctx, CreateItemInput{
			ChannelID: gen.ID,
			Body:      "deleted seed att",
			Attachments: []CreateAttachmentInput{
				{Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "seed.wav", SizeBytes: 64},
				{Kind: "audio", StorageMode: "managed", BlobHash: compHash, Filename: "comp.wav", SizeBytes: 128},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, _, err := d.DeleteAttachment(ctx, it.Attachments[0].ID, "me"); err != nil {
			t.Fatal(err)
		}
	}

	for _, rawExp := range []string{"2026-06-01T12:00:00.2Z", "2026-06-01T12:00:00.250000000Z"} {
		it, _, err := d.CreateItem(ctx, CreateItemInput{
			ChannelID: gen.ID,
			Body:      "expired",
			Attachments: []CreateAttachmentInput{
				{Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "seed.wav", SizeBytes: 64},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.sql.ExecContext(ctx, `UPDATE items SET expires_at = ? WHERE id = ?`, rawExp, it.ID); err != nil {
			t.Fatal(err)
		}
	}

	for i := 0; i < 2; i++ {
		if _, _, err := d.CreateItem(ctx, CreateItemInput{
			ChannelID: gen.ID,
			Body:      "linked seed",
			Attachments: []CreateAttachmentInput{
				{Kind: "audio", StorageMode: "linked", LinkedPath: fmt.Sprintf("/tmp/ext-%d.wav", i), BlobHash: seedHash, Filename: "seed.wav", SizeBytes: 64},
			},
		}); err != nil {
			t.Fatal(err)
		}
	}

	if _, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: gen.ID,
		Body:      "virtual meta",
		Attachments: []CreateAttachmentInput{
			{Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "slice.wav", SizeBytes: 64, Metadata: map[string]any{"virtual": true}},
		},
	}); err != nil {
		t.Fatal(err)
	}
	regHost, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: gen.ID, Body: "region id host"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.sql.ExecContext(ctx, `
		INSERT INTO attachments (id, item_id, kind, storage_mode, blob_hash, filename, mime_type, size_bytes, created_at)
		VALUES ('region-slice-post', ?, 'audio', 'managed', ?, 'slice.wav', 'audio/wav', 64, ?)
	`, regHost.ID, seedHash, formatSortableTime(evalNow)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID:   gen.ID,
		Body:        "",
		RefItemIDs:  []string{readable.ID},
		RefRelation: "derived",
		Metadata: map[string]any{
			"derived_kind":         "audio_loop",
			"source_item_id":       readable.ID,
			"source_attachment_id": readable.Attachments[0].ID,
			"start_ms":             100,
			"end_ms":               500,
		},
	}); err != nil {
		t.Fatal(err)
	}

	_, tokGen, err := d.CreateAPIToken(ctx, "gen-only", []string{"items:read:general"}, "agent:gen")
	if err != nil {
		t.Fatal(err)
	}

	res, err := d.TakeLookup(ctx, TakeLookupInput{
		SHA256: seedHash,
		Scope:  LiveScope{IsToken: true, TokenID: tokGen.ID},
		Now:    evalNow,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != TakeStatusOK || len(res.Posts) != 1 || res.Posts[0].ItemID != readable.ID || len(res.Posts[0].Companions) != 1 {
		t.Fatalf("expected 1 readable post after pre-limit filtering, got %+v", res)
	}

	resScoped, err := d.TakeLookup(ctx, TakeLookupInput{
		SHA256:    seedHash,
		ChannelID: "general",
		Scope:     LiveScope{LocalOwner: true},
		Now:       evalNow,
	})
	if err != nil {
		t.Fatal(err)
	}
	if resScoped.Status != TakeStatusOK || resScoped.ScopedChannelID != gen.ID || len(resScoped.Posts) != 1 || resScoped.Posts[0].ItemID != readable.ID {
		t.Fatalf("expected 1 scoped post in general, got %+v", resScoped)
	}
}

func TestTakeLookupSubsecondExpiryAndPinnedExemption(t *testing.T) {
	d := openTakeTestDB(t)
	ctx := t.Context()

	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	seedHash := testSHA256(makeTestWAV("expiry-seed"))
	compHash := testSHA256([]byte("expiry-comp"))

	mk := func(label, rawExpiry string, pinned bool) string {
		t.Helper()
		it, _, err := d.CreateItem(ctx, CreateItemInput{
			ChannelID: ch.ID,
			Body:      label,
			Pinned:    pinned,
			Attachments: []CreateAttachmentInput{
				{Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "seed.wav", SizeBytes: 64},
				{Kind: "audio", StorageMode: "managed", BlobHash: compHash, Filename: "comp.wav", SizeBytes: 64},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		pinVal := 0
		if pinned {
			pinVal = 1
		}
		if _, err := d.sql.ExecContext(ctx, `UPDATE items SET expires_at = ?, pinned = ? WHERE id = ?`, rawExpiry, pinVal, it.ID); err != nil {
			t.Fatal(err)
		}
		return it.ID
	}

	_ = mk("legacy-expired-200ms", "2026-06-01T12:00:00.2Z", false)
	_ = mk("exact-boundary-250ms", "2026-06-01T12:00:00.250000000Z", false)
	_ = mk("whole-sec-expired", "2026-06-01T12:00:00Z", false)
	_ = mk("corrupt-unpinned", "not-a-timestamp", false)
	_ = mk("malformed-calendar", "2099-14-44T29:94:00Z", false)
	_ = mk("offset-expired-exact", "2026-06-01T14:00:00.250000000+02:00", false)
	_ = mk("offset-expired-1ns-before", "2026-06-01T14:00:00.249999999+02:00", false)
	liveAfter := mk("live-250ms+1ns", "2026-06-01T12:00:00.250000001Z", false)
	liveOffsetAfter := mk("live-offset+1ns", "2026-06-01T14:00:00.250000001+02:00", false)
	pinnedPast := mk("pinned-past", "2026-06-01T12:00:00.2Z", true)
	pinnedCorrupt := mk("pinned-corrupt", "not-a-timestamp", true)

	evalNow := time.Date(2026, 6, 1, 12, 0, 0, 250_000_000, time.UTC)
	res, err := d.TakeLookup(ctx, TakeLookupInput{
		SHA256: seedHash,
		Scope:  LiveScope{LocalOwner: true},
		Now:    evalNow,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != TakeStatusOK || len(res.Posts) != 4 {
		t.Fatalf("expected 4 live/pinned posts, got status=%s len=%d (%+v)", res.Status, len(res.Posts), res.Posts)
	}
	got := map[string]bool{}
	for _, p := range res.Posts {
		got[p.ItemID] = true
	}
	for _, want := range []string{liveAfter, liveOffsetAfter, pinnedPast, pinnedCorrupt} {
		if !got[want] {
			t.Fatalf("missing expected live/pinned post %s in %+v", want, got)
		}
	}
}

// Round 1 #06 regression: many newer rows with expired timezone-offset or malformed calendar
// timestamps (> takePostPageSize) MUST NOT hide older live matches, AND requests waiting for
// the sole DB connection across an expiry boundary must sample evalNow AFTER acquiring the tx.
func TestTakeRound1ExpiryOffsetMalformedPagingAndLateTxSampling(t *testing.T) {
	d := openTakeTestDB(t)
	ctx := t.Context()

	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}

	seedHash := testSHA256(makeTestWAV("round1-06-paging"))
	compHash := testSHA256([]byte("round1-06-comp"))
	evalNow := time.Date(2026, 6, 1, 12, 0, 0, 250_000_000, time.UTC)

	// Older live post created at 10:00:00Z.
	olderLive, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: ch.ID,
		Body:      "older live match",
		Attachments: []CreateAttachmentInput{
			{Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "seed.wav", SizeBytes: 64},
			{Kind: "audio", StorageMode: "managed", BlobHash: compHash, Filename: "comp.wav", SizeBytes: 128},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.sql.ExecContext(ctx, `UPDATE items SET created_at = '2026-06-01T10:00:00.000000000Z' WHERE id = ?`, olderLive.ID); err != nil {
		t.Fatal(err)
	}

	// Put 40 newer rows (spanning >1 keyset page of 32) that pass SQL pre-filtering but fail Go exact validation:
	// exact offset expiry (+02:00), 1ns-before offset expiry, and malformed calendar dates (2099-14-44T29:94:00Z).
	expiredForms := []string{
		"2026-06-01T14:00:00.250000000+02:00",
		"2026-06-01T14:00:00.249999999+02:00",
		"2099-14-44T29:94:00Z",
	}
	for i := 0; i < 40; i++ {
		it, _, err := d.CreateItem(ctx, CreateItemInput{
			ChannelID: ch.ID,
			Body:      fmt.Sprintf("expired-decoy-%d", i),
			Attachments: []CreateAttachmentInput{
				{Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "seed.wav", SizeBytes: 64},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		created := fmt.Sprintf("2026-06-01T11:00:%02d.000000000Z", i)
		if _, err := d.sql.ExecContext(ctx, `UPDATE items SET created_at = ?, expires_at = ? WHERE id = ?`,
			created, expiredForms[i%len(expiredForms)], it.ID); err != nil {
			t.Fatal(err)
		}
	}

	res, err := d.TakeLookup(ctx, TakeLookupInput{
		SHA256: seedHash,
		Scope:  LiveScope{LocalOwner: true},
		Now:    evalNow,
	})
	if err != nil {
		t.Fatal(err)
	}
	if res.Status != TakeStatusOK || len(res.Posts) != 1 || res.Posts[0].ItemID != olderLive.ID {
		t.Fatalf("40 newer expired/malformed rows hid older live match: got %+v", res)
	}

	// Late-tx sampling: hold the single SQLite connection across an expiry 120 ms away.
	waitSeed := testSHA256(makeTestWAV("round1-06-wait"))
	expSoon := time.Now().UTC().Add(120 * time.Millisecond)
	soonItem, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: ch.ID,
		Body:      "expiring during wait",
		ExpiresAt: &expSoon,
		Attachments: []CreateAttachmentInput{
			{Kind: "audio", StorageMode: "managed", BlobHash: waitSeed, Filename: "seed.wav", SizeBytes: 64},
			{Kind: "audio", StorageMode: "managed", BlobHash: compHash, Filename: "comp.wav", SizeBytes: 128},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	blockerTx, err := d.sql.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	var dummy int
	if err := blockerTx.QueryRowContext(ctx, `SELECT 1`).Scan(&dummy); err != nil {
		blockerTx.Rollback()
		t.Fatal(err)
	}

	lookupCh := make(chan *TakeLookupResult, 1)
	lookupErrCh := make(chan error, 1)
	verifyErrCh := make(chan error, 1)
	go func() {
		r, err := d.TakeLookup(ctx, TakeLookupInput{
			SHA256: waitSeed,
			Scope:  LiveScope{LocalOwner: true},
		})
		if err != nil {
			lookupErrCh <- err
			return
		}
		lookupCh <- r
	}()
	go func() {
		_, err := d.TakeVerify(ctx, TakeVerifyInput{
			SeedSHA256: waitSeed,
			Scope:      LiveScope{LocalOwner: true},
			Targets:    []TakeVerifyTarget{{ItemID: soonItem.ID, AttachmentID: soonItem.Attachments[1].ID}},
		})
		verifyErrCh <- err
	}()

	time.Sleep(240 * time.Millisecond)
	_ = blockerTx.Rollback()

	select {
	case err := <-lookupErrCh:
		t.Fatalf("waiting lookup error: %v", err)
	case r := <-lookupCh:
		if r.Status != TakeStatusNotFound || len(r.Posts) != 0 {
			t.Fatalf("waiting lookup returned expired item after acquiring tx: %+v", r)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("waiting lookup timed out")
	}
	select {
	case err := <-verifyErrCh:
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("waiting verify err = %v, want ErrNotFound", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("waiting verify timed out")
	}
}

// Round 1 #07 regression: unified managed-original rules across virtual JSON encodings,
// malformed stored hashes, and self-target rejection.
func TestTakeRound1UnifiedEligibilityVirtualEncodingsMalformedHashAndSelfTarget(t *testing.T) {
	d := openTakeTestDB(t)
	ctx := t.Context()

	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}

	virtualMetas := []struct {
		name string
		meta map[string]any
	}{
		{"bool_true", map[string]any{"virtual": true}},
		{"num_1", map[string]any{"virtual": 1}},
		{"float_1", map[string]any{"virtual": 1.0}},
		{"str_1", map[string]any{"virtual": "1"}},
		{"str_true", map[string]any{"virtual": "true"}},
		{"str_TRUE_spaces", map[string]any{"virtual": " TRUE "}},
		{"str_1_tab_newline", map[string]any{"virtual": "\t1\n"}},
		{"str_true_crlf", map[string]any{"virtual": "\r\ntrue\t"}},
		{"derived_audio_loop", map[string]any{"derived_kind": "audio_loop"}},
		{"derived_audio_loop_ws", map[string]any{"derived_kind": "\tAUDIO_LOOP\n"}},
		{"derived_video_clip", map[string]any{"derived_kind": "video_clip"}},
		{"kind_virtual_slice", map[string]any{"kind": "virtual_slice"}},
		{"slice_start_ms", map[string]any{"slice_start_ms": 100}},
		{"start_and_end_ms", map[string]any{"start_ms": 0, "end_ms": 500}},
	}

	compHash := testSHA256([]byte("legit-comp"))
	for _, tc := range virtualMetas {
		t.Run("seed_"+tc.name, func(t *testing.T) {
			seedHash := testSHA256([]byte("vseed-" + tc.name))
			it, _, err := d.CreateItem(ctx, CreateItemInput{
				ChannelID: ch.ID,
				Attachments: []CreateAttachmentInput{
					{Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "vseed.wav", SizeBytes: 64, Metadata: tc.meta},
					{Kind: "audio", StorageMode: "managed", BlobHash: compHash, Filename: "comp.wav", SizeBytes: 128},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			// Must NOT match as a seed in lookup.
			res, err := d.TakeLookup(ctx, TakeLookupInput{SHA256: seedHash, Scope: LiveScope{LocalOwner: true}})
			if err != nil {
				t.Fatal(err)
			}
			if res.Status != TakeStatusNotFound || len(res.Posts) != 0 {
				t.Fatalf("virtual seed %s matched lookup: %+v", tc.name, res)
			}
			// Must NOT satisfy seed presence in verify.
			if _, err := d.TakeVerify(ctx, TakeVerifyInput{
				SeedSHA256: seedHash,
				Scope:      LiveScope{LocalOwner: true},
				Targets:    []TakeVerifyTarget{{ItemID: it.ID, AttachmentID: it.Attachments[1].ID}},
			}); !errors.Is(err, ErrTakeSeedRemoved) {
				t.Fatalf("virtual seed %s verify err = %v, want ErrTakeSeedRemoved", tc.name, err)
			}
		})

		t.Run("companion_"+tc.name, func(t *testing.T) {
			seedHash := testSHA256([]byte("vcomp-seed-" + tc.name))
			it, _, err := d.CreateItem(ctx, CreateItemInput{
				ChannelID: ch.ID,
				Attachments: []CreateAttachmentInput{
					{Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "seed.wav", SizeBytes: 64},
					{Kind: "audio", StorageMode: "managed", BlobHash: compHash, Filename: "vcomp.wav", SizeBytes: 128, Metadata: tc.meta},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			// Virtual companion must NOT appear as a companion -> no_companions.
			res, err := d.TakeLookup(ctx, TakeLookupInput{SHA256: seedHash, Scope: LiveScope{LocalOwner: true}})
			if err != nil {
				t.Fatal(err)
			}
			if res.Status != TakeStatusNoCompanions || len(res.Posts) != 1 || len(res.Posts[0].Companions) != 0 {
				t.Fatalf("virtual companion %s appeared in lookup: %+v", tc.name, res)
			}
			// Virtual companion must fail verification.
			if _, err := d.TakeVerify(ctx, TakeVerifyInput{
				SeedSHA256: seedHash,
				Scope:      LiveScope{LocalOwner: true},
				Targets:    []TakeVerifyTarget{{ItemID: it.ID, AttachmentID: it.Attachments[1].ID}},
			}); !errors.Is(err, ErrTakeVirtualTarget) {
				t.Fatalf("virtual companion %s verify err = %v, want ErrTakeVirtualTarget", tc.name, err)
			}
		})
	}

	// Malformed stored blob_hash (non-64-hex and uppercase 64-hex) must be excluded from lookup AND rejected by verify even with empty ExpectedHash.
	realSeed := testSHA256([]byte("malformed-test-seed"))
	upperHash := strings.ToUpper(testSHA256([]byte("upper-comp")))
	malItem, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: ch.ID,
		Attachments: []CreateAttachmentInput{
			{Kind: "audio", StorageMode: "managed", BlobHash: realSeed, Filename: "seed.wav", SizeBytes: 64},
			{Kind: "audio", StorageMode: "managed", BlobHash: "short-bad-hash", Filename: "short.wav", SizeBytes: 128},
			{Kind: "audio", StorageMode: "managed", BlobHash: upperHash, Filename: "upper.wav", SizeBytes: 128},
			{Kind: "audio", StorageMode: "managed", BlobHash: compHash, Filename: "good.wav", SizeBytes: 128},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	malRes, err := d.TakeLookup(ctx, TakeLookupInput{SHA256: realSeed, Scope: LiveScope{LocalOwner: true}})
	if err != nil {
		t.Fatal(err)
	}
	if malRes.Status != TakeStatusOK || len(malRes.Posts) != 1 || len(malRes.Posts[0].Companions) != 1 || malRes.Posts[0].Companions[0].Filename != "good.wav" {
		t.Fatalf("malformed stored hashes leaked into lookup: %+v", malRes)
	}
	for _, idx := range []int{1, 2} {
		if _, err := d.TakeVerify(ctx, TakeVerifyInput{
			SeedSHA256: realSeed,
			Scope:      LiveScope{LocalOwner: true},
			Targets:    []TakeVerifyTarget{{ItemID: malItem.ID, AttachmentID: malItem.Attachments[idx].ID}},
		}); !errors.Is(err, ErrTakeVirtualTarget) {
			t.Fatalf("malformed stored hash att[%d] verify err = %v, want ErrTakeVirtualTarget", idx, err)
		}
	}

	// Self-target (seed verifying itself) must be rejected with ErrTakeSelfTarget; duplicate legitimate companion passes.
	if _, err := d.TakeVerify(ctx, TakeVerifyInput{
		SeedSHA256: realSeed,
		Scope:      LiveScope{LocalOwner: true},
		Targets:    []TakeVerifyTarget{{ItemID: malItem.ID, AttachmentID: malItem.Attachments[0].ID}},
	}); !errors.Is(err, ErrTakeSelfTarget) {
		t.Fatalf("self-target verify err = %v, want ErrTakeSelfTarget", err)
	}
	dupRes, err := d.TakeVerify(ctx, TakeVerifyInput{
		SeedSHA256: realSeed,
		Scope:      LiveScope{LocalOwner: true},
		Targets: []TakeVerifyTarget{
			{ItemID: malItem.ID, AttachmentID: malItem.Attachments[3].ID, ExpectedHash: compHash},
			{ItemID: malItem.ID, AttachmentID: malItem.Attachments[3].ID, ExpectedHash: compHash},
		},
	})
	if err != nil || !dupRes.OK || dupRes.VerifiedCount != 2 {
		t.Fatalf("ordered duplicate legitimate companion verify failed: res=%+v err=%v", dupRes, err)
	}
}

// Round 1 #20 regression: explicit channel resolution precedence (#slug -> slug only; bare -> exact id first, then slug).
func TestTakeLookupRound1ExplicitChannelResolutionPrecedence(t *testing.T) {
	d := openTakeTestDB(t)
	ctx := t.Context()

	nowStr := formatSortableTime(time.Now().UTC())
	// Channel 1 has uppercase ID "ABC" and slug "ch1".
	// Channel 2 has ID "DEF" and slug "abc" (lowercase of Channel 1's ID).
	if _, err := d.sql.ExecContext(ctx, `
		INSERT INTO channels (id, slug, name, position, kind, default_view, created_at)
		VALUES ('ABC', 'ch1', 'Alpha', 10, 'stream', 'stream', ?),
		       ('DEF', 'abc', 'Beta', 11, 'stream', 'stream', ?)
	`, nowStr, nowStr); err != nil {
		t.Fatal(err)
	}

	seedHash := testSHA256(makeTestWAV("ch-prec-seed"))
	compHash := testSHA256([]byte("ch-prec-comp"))
	it1, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: "ABC",
		Body:      "in channel ABC/ch1",
		Attachments: []CreateAttachmentInput{
			{Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "s.wav", SizeBytes: 64},
			{Kind: "audio", StorageMode: "managed", BlobHash: compHash, Filename: "c1.wav", SizeBytes: 64},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	it2, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: "DEF",
		Body:      "in channel DEF/abc",
		Attachments: []CreateAttachmentInput{
			{Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "s.wav", SizeBytes: 64},
			{Kind: "audio", StorageMode: "managed", BlobHash: compHash, Filename: "c2.wav", SizeBytes: 64},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		ref      string
		wantChID string
		wantItem string
	}{
		{"ABC", "ABC", it1.ID},  // bare exact ID wins over slug "abc"
		{"abc", "DEF", it2.ID},  // bare no ID "abc" -> falls back to slug "abc"
		{"#ABC", "DEF", it2.ID}, // #-prefixed resolves slug ONLY ("abc")
		{"#abc", "DEF", it2.ID}, // #-prefixed slug "abc"
		{"#ch1", "ABC", it1.ID}, // #-prefixed slug "ch1"
	}
	for _, tc := range cases {
		res, err := d.TakeLookup(ctx, TakeLookupInput{
			SHA256:    seedHash,
			ChannelID: tc.ref,
			Scope:     LiveScope{LocalOwner: true},
		})
		if err != nil {
			t.Fatalf("ref %q err: %v", tc.ref, err)
		}
		if res.ScopedChannelID != tc.wantChID || len(res.Posts) != 1 || res.Posts[0].ItemID != tc.wantItem {
			t.Fatalf("ref %q -> scoped=%q posts=%+v, want ch=%q item=%q", tc.ref, res.ScopedChannelID, res.Posts, tc.wantChID, tc.wantItem)
		}
	}

	// "#DEF" looks up slug "def" ONLY (never ID "DEF") -> ErrNotFound.
	if _, err := d.TakeLookup(ctx, TakeLookupInput{
		SHA256:    seedHash,
		ChannelID: "#DEF",
		Scope:     LiveScope{LocalOwner: true},
	}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("#DEF err = %v, want ErrNotFound", err)
	}
}

func TestTakeAuthRevocationChannelLeaksIndexAndOpenTxNoDeadlock(t *testing.T) {
	d := openTakeTestDB(t)
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()

	gen, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	notes, err := d.GetChannel(ctx, "notes")
	if err != nil {
		t.Fatal(err)
	}

	seedHash := testSHA256(makeTestWAV("auth-seed"))
	compHash := testSHA256([]byte("auth-comp"))
	it, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: gen.ID,
		Body:      "gen item",
		Attachments: []CreateAttachmentInput{
			{Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "seed.wav", SizeBytes: 64},
			{Kind: "audio", StorageMode: "managed", BlobHash: compHash, Filename: "comp.wav", SizeBytes: 128},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	_, tokGen, err := d.CreateAPIToken(ctx, "gen-tok", []string{"items:read:general"}, "agent:gen")
	if err != nil {
		t.Fatal(err)
	}
	_, tokGenAtt, err := d.CreateAPIToken(ctx, "gen-att", []string{"items:read:general", "attachments:read"}, "agent:genatt")
	if err != nil {
		t.Fatal(err)
	}
	_, tokChanOnly, err := d.CreateAPIToken(ctx, "chan-only", []string{"channels:read"}, "agent:chan")
	if err != nil {
		t.Fatal(err)
	}
	_, tokChanAtt, err := d.CreateAPIToken(ctx, "chan-att", []string{"channels:read:general", "attachments:read"}, "agent:chanatt")
	if err != nil {
		t.Fatal(err)
	}

	devSecret := DeviceTokenPrefix + "takeopenTxdeadlocksecret"
	devHash := sha256Hex(devSecret)
	devID := d.NewID()
	if _, err := d.sql.ExecContext(ctx, `
		INSERT INTO devices (id, name, kind, platform, session_hash, created_at)
		VALUES (?, 'Studio Mac', 'desktop', 'darwin', ?, ?)
	`, devID, devHash, formatSortableTime(time.Now().UTC())); err != nil {
		t.Fatal(err)
	}

	// Verify EXPLAIN QUERY PLAN uses idx_attachments_hash.
	var planLines []string
	planRows, err := d.sql.QueryContext(ctx, `
		EXPLAIN QUERY PLAN
		SELECT i.id FROM attachments a INDEXED BY idx_attachments_hash
		JOIN items i ON i.id = a.item_id
		JOIN channels c ON c.id = i.channel_id
		WHERE a.blob_hash = ? AND `+takeEligibleAttachmentSQL+` AND i.deleted_at IS NULL
		GROUP BY i.id ORDER BY `+normalizeUTC9SQL("i.created_at")+` DESC, i.id DESC LIMIT 32
	`, seedHash)
	if err != nil {
		t.Fatal(err)
	}
	for planRows.Next() {
		var id, parent, notused int
		var detail string
		if err := planRows.Scan(&id, &parent, &notused, &detail); err != nil {
			planRows.Close()
			t.Fatal(err)
		}
		planLines = append(planLines, detail)
	}
	planRows.Close()
	if !strings.Contains(strings.Join(planLines, "\n"), "idx_attachments_hash") {
		t.Fatalf("query plan did not use idx_attachments_hash: %v", planLines)
	}

	// Run on an ALREADY-OPEN read-only tx on SetMaxOpenConns(1): calling d.sql would deadlock until timeout.
	tx, err := d.sql.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		t.Fatal(err)
	}
	size128 := int64(128)
	verifyTargets := []TakeVerifyTarget{{
		ItemID:          it.ID,
		AttachmentID:    it.Attachments[1].ID,
		ExpectedChannel: gen.ID,
		ExpectedHash:    compHash,
		ExpectedSize:    &size128,
	}}

	// items:read:general (without attachments:read): lookup succeeds with can_read_content=false, verify fails closed (#15).
	if r, err := takeLookupTx(ctx, tx, TakeLookupInput{SHA256: seedHash, Scope: LiveScope{IsToken: true, TokenID: tokGen.ID}}); err != nil || r.Status != TakeStatusOK || r.Capabilities.CanReadContent || r.Capabilities.CanJumpChannel {
		tx.Rollback()
		t.Fatalf("items:read:general lookup failed: r=%+v err=%v", r, err)
	}
	if _, err := takeVerifyTx(ctx, tx, TakeVerifyInput{SeedSHA256: seedHash, Targets: verifyTargets, Scope: LiveScope{IsToken: true, TokenID: tokGen.ID}}); !errors.Is(err, ErrForbidden) {
		tx.Rollback()
		t.Fatalf("items:read:general verify err = %v, want ErrForbidden (#15)", err)
	}

	// Callers with attachments:read / wildcard succeed on both lookup and verify without deadlocking.
	for _, sc := range []LiveScope{
		{IsToken: true, TokenID: tokGenAtt.ID},
		{IsToken: true, TokenID: tokChanAtt.ID},
		{IsDevice: true, DeviceID: devID, DeviceSessionHash: devHash},
	} {
		if r, err := takeLookupTx(ctx, tx, TakeLookupInput{SHA256: seedHash, Scope: sc}); err != nil || r.Status != TakeStatusOK || !r.Capabilities.CanReadContent {
			tx.Rollback()
			t.Fatalf("takeLookupTx(%+v) failed: r=%+v err=%v", sc, r, err)
		}
		if v, err := takeVerifyTx(ctx, tx, TakeVerifyInput{SeedSHA256: seedHash, Targets: verifyTargets, Scope: sc}); err != nil || !v.OK || v.VerifiedCount != 1 {
			tx.Rollback()
			t.Fatalf("takeVerifyTx(%+v) failed: v=%+v err=%v", sc, v, err)
		}
	}
	if _, err := takeLookupTx(ctx, tx, TakeLookupInput{SHA256: seedHash, Scope: LiveScope{IsToken: true, TokenID: tokChanOnly.ID}}); !errors.Is(err, ErrForbidden) {
		tx.Rollback()
		t.Fatalf("channels:read only lookup err = %v, want ErrForbidden", err)
	}
	for _, chRef := range []string{"notes", notes.ID, "definitely-missing-channel"} {
		if _, err := takeLookupTx(ctx, tx, TakeLookupInput{
			SHA256:    seedHash,
			ChannelID: chRef,
			Scope:     LiveScope{IsToken: true, TokenID: tokGenAtt.ID},
		}); !errors.Is(err, ErrForbidden) {
			tx.Rollback()
			t.Fatalf("restricted token channel %q err = %v, want ErrForbidden", chRef, err)
		}
	}
	if _, err := takeLookupTx(ctx, tx, TakeLookupInput{
		SHA256:    seedHash,
		ChannelID: "definitely-missing-channel",
		Scope:     LiveScope{LocalOwner: true},
	}); !errors.Is(err, ErrNotFound) {
		tx.Rollback()
		t.Fatalf("owner missing channel err = %v, want ErrNotFound", err)
	}
	if _, err := takeLookupTx(ctx, tx, TakeLookupInput{
		SHA256: seedHash,
		Scope:  LiveScope{LocalOwner: true, ExpectedLibraryID: "wrong-library-id"},
	}); !errors.Is(err, ErrForbidden) {
		tx.Rollback()
		t.Fatalf("wrong library id err = %v, want ErrForbidden", err)
	}
	tx.Rollback()

	// Revoke token and device -> both TakeLookup and TakeVerify reject live on tx.
	if err := d.RevokeAPIToken(ctx, tokGenAtt.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.RevokeDevice(ctx, devID); err != nil {
		t.Fatal(err)
	}
	for _, sc := range []LiveScope{
		{IsToken: true, TokenID: tokGenAtt.ID},
		{IsDevice: true, DeviceID: devID},
	} {
		if _, err := d.TakeLookup(ctx, TakeLookupInput{SHA256: seedHash, Scope: sc}); !errors.Is(err, ErrForbidden) {
			t.Fatalf("revoked lookup(%+v) err = %v, want ErrForbidden", sc, err)
		}
		if _, err := d.TakeVerify(ctx, TakeVerifyInput{SeedSHA256: seedHash, Targets: verifyTargets, Scope: sc}); !errors.Is(err, ErrForbidden) {
			t.Fatalf("revoked verify(%+v) err = %v, want ErrForbidden", sc, err)
		}
	}
}

func TestTakeVerifyInvariants(t *testing.T) {
	d := openTakeTestDB(t)
	ctx := t.Context()

	gen, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	notes, err := d.GetChannel(ctx, "notes")
	if err != nil {
		t.Fatal(err)
	}

	seedHash := testSHA256(makeTestWAV("verify-seed"))
	compHash := testSHA256([]byte("verify-comp"))
	emptyHash := testSHA256(nil)

	it, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: gen.ID,
		Body:      "verify post",
		Attachments: []CreateAttachmentInput{
			{Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "seed.wav", SizeBytes: 64},
			{Kind: "audio", StorageMode: "managed", BlobHash: compHash, Filename: "comp.wav", SizeBytes: 256},
			{Kind: "file", StorageMode: "managed", BlobHash: emptyHash, Filename: "empty.txt", SizeBytes: 0},
			{Kind: "audio", StorageMode: "linked", LinkedPath: "/tmp/l.wav", BlobHash: compHash, Filename: "linked.wav", SizeBytes: 256},
			{Kind: "audio", StorageMode: "managed", BlobHash: compHash, Filename: "virt.wav", SizeBytes: 256, Metadata: map[string]any{"derived_kind": "audio_loop", "start_ms": 0, "end_ms": 200}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	secret, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: notes.ID,
		Body:      "secret post",
		Attachments: []CreateAttachmentInput{
			{Kind: "audio", StorageMode: "managed", BlobHash: compHash, Filename: "secret-comp.wav", SizeBytes: 256},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	_, tokGenAtt, err := d.CreateAPIToken(ctx, "gen-only-att", []string{"items:read:general", "attachments:read"}, "agent:gen")
	if err != nil {
		t.Fatal(err)
	}

	size256 := int64(256)
	size0 := int64(0)
	sizeWrong := int64(999)

	// 1. Valid verification with expected_channel as ID, slug, duplicate occurrence, and 0-byte file.
	vRes, err := d.TakeVerify(ctx, TakeVerifyInput{
		SeedSHA256: seedHash,
		Scope:      LiveScope{LocalOwner: true},
		Targets: []TakeVerifyTarget{
			{ItemID: it.ID, AttachmentID: it.Attachments[1].ID, ExpectedChannel: gen.ID, ExpectedHash: compHash, ExpectedSize: &size256},
			{ItemID: it.ID, AttachmentID: it.Attachments[1].ID, ExpectedChannel: "general", ExpectedHash: compHash, ExpectedSize: &size256},
			{ItemID: it.ID, AttachmentID: it.Attachments[2].ID, ExpectedChannel: gen.ID, ExpectedHash: emptyHash, ExpectedSize: &size0},
		},
	})
	if err != nil || !vRes.OK || vRes.VerifiedCount != 3 {
		t.Fatalf("valid verify failed: res=%+v err=%v", vRes, err)
	}

	// 2. Wrong hash, wrong size, wrong channel, linked target, virtual target, self-target, unauthorized target -> all fail closed.
	if _, err := d.TakeVerify(ctx, TakeVerifyInput{
		SeedSHA256: seedHash,
		Scope:      LiveScope{LocalOwner: true},
		Targets:    []TakeVerifyTarget{{ItemID: it.ID, AttachmentID: it.Attachments[1].ID, ExpectedHash: testSHA256([]byte("other"))}},
	}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("wrong hash err = %v, want ErrNotFound", err)
	}
	if _, err := d.TakeVerify(ctx, TakeVerifyInput{
		SeedSHA256: seedHash,
		Scope:      LiveScope{LocalOwner: true},
		Targets:    []TakeVerifyTarget{{ItemID: it.ID, AttachmentID: it.Attachments[1].ID, ExpectedSize: &sizeWrong}},
	}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("wrong size err = %v, want ErrNotFound", err)
	}
	if _, err := d.TakeVerify(ctx, TakeVerifyInput{
		SeedSHA256: seedHash,
		Scope:      LiveScope{LocalOwner: true},
		Targets:    []TakeVerifyTarget{{ItemID: it.ID, AttachmentID: it.Attachments[1].ID, ExpectedChannel: notes.ID}},
	}); !errors.Is(err, ErrTakeTargetChanged) {
		t.Fatalf("wrong channel err = %v, want ErrTakeTargetChanged", err)
	}
	if _, err := d.TakeVerify(ctx, TakeVerifyInput{
		SeedSHA256: seedHash,
		Scope:      LiveScope{LocalOwner: true},
		Targets:    []TakeVerifyTarget{{ItemID: it.ID, AttachmentID: it.Attachments[3].ID}},
	}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("linked target err = %v, want ErrNotFound", err)
	}
	if _, err := d.TakeVerify(ctx, TakeVerifyInput{
		SeedSHA256: seedHash,
		Scope:      LiveScope{LocalOwner: true},
		Targets:    []TakeVerifyTarget{{ItemID: it.ID, AttachmentID: it.Attachments[4].ID}},
	}); !errors.Is(err, ErrTakeVirtualTarget) {
		t.Fatalf("virtual target err = %v, want ErrTakeVirtualTarget", err)
	}
	if _, err := d.TakeVerify(ctx, TakeVerifyInput{
		SeedSHA256: seedHash,
		Scope:      LiveScope{LocalOwner: true},
		Targets:    []TakeVerifyTarget{{ItemID: it.ID, AttachmentID: it.Attachments[0].ID}},
	}); !errors.Is(err, ErrTakeSelfTarget) {
		t.Fatalf("self target err = %v, want ErrTakeSelfTarget", err)
	}
	if _, err := d.TakeVerify(ctx, TakeVerifyInput{
		SeedSHA256: seedHash,
		Scope:      LiveScope{IsToken: true, TokenID: tokGenAtt.ID},
		Targets:    []TakeVerifyTarget{{ItemID: secret.ID, AttachmentID: secret.Attachments[0].ID}},
	}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("unauthorized post without seed err = %v, want ErrForbidden (zero leakage)", err)
	}

	// 3. Expired unpinned fails closed, pinned with past expiry passes.
	evalNow := time.Date(2026, 6, 1, 12, 0, 0, 250_000_000, time.UTC)
	if _, err := d.sql.ExecContext(ctx, `UPDATE items SET expires_at = '2026-06-01T12:00:00.2Z', pinned = 0 WHERE id = ?`, it.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.TakeVerify(ctx, TakeVerifyInput{
		SeedSHA256: seedHash,
		Scope:      LiveScope{LocalOwner: true},
		Now:        evalNow,
		Targets:    []TakeVerifyTarget{{ItemID: it.ID, AttachmentID: it.Attachments[1].ID}},
	}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expired unpinned verify err = %v, want ErrNotFound", err)
	}
	if _, err := d.sql.ExecContext(ctx, `UPDATE items SET pinned = 1 WHERE id = ?`, it.ID); err != nil {
		t.Fatal(err)
	}
	if v, err := d.TakeVerify(ctx, TakeVerifyInput{
		SeedSHA256: seedHash,
		Scope:      LiveScope{LocalOwner: true},
		Now:        evalNow,
		Targets:    []TakeVerifyTarget{{ItemID: it.ID, AttachmentID: it.Attachments[1].ID}},
	}); err != nil || !v.OK {
		t.Fatalf("pinned expired verify failed: v=%+v err=%v", v, err)
	}

	// 4. Delete seed attachment from post -> ErrTakeSeedRemoved.
	if _, _, err := d.DeleteAttachment(ctx, it.Attachments[0].ID, "me"); err != nil {
		t.Fatal(err)
	}
	if _, err := d.TakeVerify(ctx, TakeVerifyInput{
		SeedSHA256: seedHash,
		Scope:      LiveScope{LocalOwner: true},
		Now:        evalNow,
		Targets:    []TakeVerifyTarget{{ItemID: it.ID, AttachmentID: it.Attachments[1].ID}},
	}); !errors.Is(err, ErrTakeSeedRemoved) {
		t.Fatalf("seed removed err = %v, want ErrTakeSeedRemoved", err)
	}
}

// Round 2 F10 regression: cap matched examples to 16 while preserving accurate matched_count,
// valid companion ordering, verification, and overflow stubs for 64 and 65 identical seed copies.
func TestTakeRound2F10BoundedMatchedAndMatchedCount(t *testing.T) {
	d := openTakeTestDB(t)
	ctx := t.Context()

	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}

	for _, seedCopies := range []int{64, 65} {
		t.Run(fmt.Sprintf("%d_seed_copies_plus_1_companion", seedCopies), func(t *testing.T) {
			seedHash := testSHA256(makeTestWAV(fmt.Sprintf("f10-seed-%d", seedCopies)))
			compHash := testSHA256([]byte(fmt.Sprintf("f10-comp-%d", seedCopies)))
			atts := make([]CreateAttachmentInput, 0, seedCopies+1)
			for i := 0; i < seedCopies; i++ {
				atts = append(atts, CreateAttachmentInput{
					Kind: "audio", StorageMode: "managed", BlobHash: seedHash,
					Filename: fmt.Sprintf("seed-%02d.wav", i), MimeType: "audio/wav", SizeBytes: 64,
				})
			}
			atts = append(atts, CreateAttachmentInput{
				Kind: "audio", StorageMode: "managed", BlobHash: compHash,
				Filename: "companion.wav", MimeType: "audio/wav", SizeBytes: 256,
			})

			it, _, err := d.CreateItem(ctx, CreateItemInput{
				ChannelID:   ch.ID,
				Body:        fmt.Sprintf("many seeds %d", seedCopies),
				Attachments: atts,
			})
			if err != nil {
				t.Fatal(err)
			}

			res, err := d.TakeLookup(ctx, TakeLookupInput{
				SHA256: seedHash,
				Scope:  LiveScope{LocalOwner: true},
			})
			if err != nil {
				t.Fatal(err)
			}
			if res.Status != TakeStatusOK || len(res.Posts) != 1 {
				t.Fatalf("lookup status=%s posts=%d, want ok/1", res.Status, len(res.Posts))
			}
			p := res.Posts[0]
			if len(p.Matched) != TakeMaxMatchedPerPost || p.MatchedCount != seedCopies {
				t.Fatalf("len(matched)=%d matched_count=%d, want %d/%d", len(p.Matched), p.MatchedCount, TakeMaxMatchedPerPost, seedCopies)
			}
			if p.Matched[0].Filename != "seed-00.wav" || p.Matched[0].SortOrder != 0 ||
				p.Matched[15].Filename != "seed-15.wav" || p.Matched[15].SortOrder != 15 {
				t.Fatalf("matched examples not ordered sort_order ASC: first=%+v last=%+v", p.Matched[0], p.Matched[15])
			}
			if len(p.Companions) != 1 || p.Companions[0].Filename != "companion.wav" || p.Companions[0].SortOrder != seedCopies {
				t.Fatalf("unexpected companion: %+v", p.Companions)
			}

			size256 := int64(256)
			vRes, err := d.TakeVerify(ctx, TakeVerifyInput{
				SeedSHA256: seedHash,
				Scope:      LiveScope{LocalOwner: true},
				Targets: []TakeVerifyTarget{{
					ItemID:          it.ID,
					AttachmentID:    p.Companions[0].ID,
					ExpectedChannel: ch.ID,
					ExpectedHash:    compHash,
					ExpectedSize:    &size256,
				}},
			})
			if err != nil || !vRes.OK || vRes.VerifiedCount != 1 {
				t.Fatalf("verify on companion after %d seeds failed: res=%+v err=%v", seedCopies, vRes, err)
			}
		})
	}

	// Overflow stub with 65 seed copies + 17 companions keeps matched capped at 16 and matched_count=65.
	ovSeed := testSHA256(makeTestWAV("f10-overflow-seed"))
	atts := make([]CreateAttachmentInput, 0, 65+17)
	for i := 0; i < 65; i++ {
		atts = append(atts, CreateAttachmentInput{
			Kind: "audio", StorageMode: "managed", BlobHash: ovSeed,
			Filename: fmt.Sprintf("ov-seed-%02d.wav", i), MimeType: "audio/wav", SizeBytes: 64,
		})
	}
	for i := 0; i < 17; i++ {
		atts = append(atts, CreateAttachmentInput{
			Kind: "audio", StorageMode: "managed", BlobHash: testSHA256([]byte(fmt.Sprintf("ov-c-%d", i))),
			Filename: fmt.Sprintf("ov-comp-%02d.wav", i), MimeType: "audio/wav", SizeBytes: 128,
		})
	}
	if _, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: "overflow 65+17", Attachments: atts}); err != nil {
		t.Fatal(err)
	}
	ovRes, err := d.TakeLookup(ctx, TakeLookupInput{SHA256: ovSeed, Scope: LiveScope{LocalOwner: true}})
	if err != nil {
		t.Fatal(err)
	}
	if ovRes.Status != TakeStatusTooManyCompanions || len(ovRes.Posts) != 1 ||
		len(ovRes.Posts[0].Matched) != TakeMaxMatchedPerPost || ovRes.Posts[0].MatchedCount != 65 ||
		!ovRes.Posts[0].CompanionOverflow || len(ovRes.Posts[0].Companions) != 0 {
		t.Fatalf("overflow 65+17 got %+v", ovRes)
	}
}

// Round 2 F15 regression: exact lookup <-> verify parity on uncommon persisted expires_at
// encodings (>9 fractional digits, comma decimals) and duplicate-key persisted metadata JSON.
func TestTakeRound2F15UncommonTimestampsAndDuplicateDBMetadataKeys(t *testing.T) {
	d := openTakeTestDB(t)
	ctx := t.Context()

	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	evalNow := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	compHash := testSHA256([]byte("f15-comp"))

	tsCases := []struct {
		name      string
		expiresAt string
		wantLive  bool
	}{
		{"gt9_frac_live", "2026-06-01T14:00:01.1234567890Z", true},
		{"gt9_frac_expired", "2026-06-01T11:59:59.1234567890Z", false},
		{"comma_decimal_live", "2026-06-01T12:00:01,123Z", true},
		{"comma_decimal_expired", "2026-06-01T11:59:59,123Z", false},
	}
	for _, tc := range tsCases {
		t.Run("expires_"+tc.name, func(t *testing.T) {
			seedHash := testSHA256([]byte("f15-ts-" + tc.name))
			it, _, err := d.CreateItem(ctx, CreateItemInput{
				ChannelID: ch.ID,
				Body:      tc.name,
				Attachments: []CreateAttachmentInput{
					{Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "seed.wav", SizeBytes: 64},
					{Kind: "audio", StorageMode: "managed", BlobHash: compHash, Filename: "comp.wav", SizeBytes: 128},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := d.sql.ExecContext(ctx, `UPDATE items SET expires_at = ? WHERE id = ?`, tc.expiresAt, it.ID); err != nil {
				t.Fatal(err)
			}

			lRes, err := d.TakeLookup(ctx, TakeLookupInput{
				SHA256: seedHash,
				Scope:  LiveScope{LocalOwner: true},
				Now:    evalNow,
			})
			if err != nil {
				t.Fatal(err)
			}
			vRes, vErr := d.TakeVerify(ctx, TakeVerifyInput{
				SeedSHA256: seedHash,
				Scope:      LiveScope{LocalOwner: true},
				Now:        evalNow,
				Targets:    []TakeVerifyTarget{{ItemID: it.ID, AttachmentID: it.Attachments[1].ID}},
			})
			if tc.wantLive {
				if lRes.Status != TakeStatusOK || len(lRes.Posts) != 1 || lRes.Posts[0].ItemID != it.ID {
					t.Fatalf("live %s lookup = %+v, want ok/1", tc.name, lRes)
				}
				if vErr != nil || !vRes.OK {
					t.Fatalf("live %s verify = %+v err=%v, want ok", tc.name, vRes, vErr)
				}
			} else {
				if lRes.Status != TakeStatusNotFound || len(lRes.Posts) != 0 {
					t.Fatalf("expired %s lookup = %+v, want not_found", tc.name, lRes)
				}
				if !errors.Is(vErr, ErrNotFound) {
					t.Fatalf("expired %s verify err = %v, want ErrNotFound", tc.name, vErr)
				}
			}
		})
	}

	// Duplicate JSON keys persisted directly in attachments.metadata_json must fail closed
	// identically across lookup (seed & companion), post counting, and verify.
	dupMetas := []struct {
		name string
		raw  string
	}{
		{"virtual_false_then_true", `{"virtual":false,"virtual":true}`},
		{"virtual_true_then_false", `{"virtual":true,"virtual":false}`},
		{"virtual_zero_then_str1", `{"virtual":0,"virtual":"1"}`},
		{"start_ms_null_then_num", `{"start_ms":null,"start_ms":0,"end_ms":500}`},
	}
	for _, tc := range dupMetas {
		t.Run("dup_seed_"+tc.name, func(t *testing.T) {
			seedHash := testSHA256([]byte("f15-dup-seed-" + tc.name))
			it, _, err := d.CreateItem(ctx, CreateItemInput{
				ChannelID: ch.ID,
				Body:      tc.name,
				Attachments: []CreateAttachmentInput{
					{Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "seed.wav", SizeBytes: 64},
					{Kind: "audio", StorageMode: "managed", BlobHash: compHash, Filename: "comp.wav", SizeBytes: 128},
				},
			})
			if err != nil {
				t.Fatal(err)
			}
			if _, err := d.sql.ExecContext(ctx, `UPDATE attachments SET metadata_json = ? WHERE id = ?`, tc.raw, it.Attachments[0].ID); err != nil {
				t.Fatal(err)
			}
			lRes, err := d.TakeLookup(ctx, TakeLookupInput{SHA256: seedHash, Scope: LiveScope{LocalOwner: true}})
			if err != nil {
				t.Fatal(err)
			}
			if lRes.Status != TakeStatusNotFound || len(lRes.Posts) != 0 {
				t.Fatalf("dup-key virtual seed %s leaked into lookup (never emit 0 matched): %+v", tc.name, lRes)
			}
			if _, err := d.TakeVerify(ctx, TakeVerifyInput{
				SeedSHA256: seedHash,
				Scope:      LiveScope{LocalOwner: true},
				Targets:    []TakeVerifyTarget{{ItemID: it.ID, AttachmentID: it.Attachments[1].ID}},
			}); !errors.Is(err, ErrTakeSeedRemoved) {
				t.Fatalf("dup-key virtual seed %s verify err = %v, want ErrTakeSeedRemoved", tc.name, err)
			}
		})

		t.Run("dup_companion_"+tc.name, func(t *testing.T) {
			seedHash := testSHA256([]byte("f15-dup-comp-" + tc.name))
			atts := make([]CreateAttachmentInput, 0, 18)
			atts = append(atts, CreateAttachmentInput{Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "seed.wav", SizeBytes: 64})
			for i := 0; i < 16; i++ {
				atts = append(atts, CreateAttachmentInput{Kind: "audio", StorageMode: "managed", BlobHash: testSHA256([]byte(fmt.Sprintf("%s-%d", tc.name, i))), Filename: fmt.Sprintf("c-%02d.wav", i), SizeBytes: 64})
			}
			atts = append(atts, CreateAttachmentInput{Kind: "audio", StorageMode: "managed", BlobHash: compHash, Filename: "dup-virt.wav", SizeBytes: 128})
			it, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: tc.name, Attachments: atts})
			if err != nil {
				t.Fatal(err)
			}
			dupAttID := it.Attachments[17].ID
			if _, err := d.sql.ExecContext(ctx, `UPDATE attachments SET metadata_json = ? WHERE id = ?`, tc.raw, dupAttID); err != nil {
				t.Fatal(err)
			}
			// Must stay at 16 valid companions (excluded before overflow) and fail verify.
			lRes, err := d.TakeLookup(ctx, TakeLookupInput{SHA256: seedHash, Scope: LiveScope{LocalOwner: true}})
			if err != nil {
				t.Fatal(err)
			}
			if lRes.Status != TakeStatusOK || len(lRes.Posts) != 1 || len(lRes.Posts[0].Companions) != 16 {
				t.Fatalf("dup-key virtual companion %s affected lookup/cap: %+v", tc.name, lRes)
			}
			if _, err := d.TakeVerify(ctx, TakeVerifyInput{
				SeedSHA256: seedHash,
				Scope:      LiveScope{LocalOwner: true},
				Targets:    []TakeVerifyTarget{{ItemID: it.ID, AttachmentID: dupAttID}},
			}); !errors.Is(err, ErrTakeVirtualTarget) {
				t.Fatalf("dup-key virtual companion %s verify err = %v, want ErrTakeVirtualTarget", tc.name, err)
			}
		})
	}

	// Case-sensitive GLOB parity on region-* prefix: uppercase REGION-1 is NOT a virtual region- ID,
	// so TakeLookup and TakeVerify must both accept it identically.
	t.Run("case_sensitive_region_prefix_parity", func(t *testing.T) {
		seedHash := testSHA256([]byte("f15-upper-region-seed"))
		upperCompHash := testSHA256([]byte("f15-upper-region-comp"))
		host, _, err := d.CreateItem(ctx, CreateItemInput{
			ChannelID: ch.ID,
			Body:      "uppercase region id",
			Attachments: []CreateAttachmentInput{
				{Kind: "audio", StorageMode: "managed", BlobHash: seedHash, Filename: "seed.wav", SizeBytes: 64},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := d.sql.ExecContext(ctx, `
			INSERT INTO attachments (id, item_id, kind, storage_mode, blob_hash, filename, mime_type, size_bytes, created_at)
			VALUES ('REGION-1', ?, 'audio', 'managed', ?, 'upper.wav', 'audio/wav', 128, ?)
		`, host.ID, upperCompHash, formatSortableTime(evalNow)); err != nil {
			t.Fatal(err)
		}
		lRes, err := d.TakeLookup(ctx, TakeLookupInput{SHA256: seedHash, Scope: LiveScope{LocalOwner: true}})
		if err != nil {
			t.Fatal(err)
		}
		if lRes.Status != TakeStatusOK || len(lRes.Posts) != 1 || len(lRes.Posts[0].Companions) != 1 || lRes.Posts[0].Companions[0].ID != "REGION-1" {
			t.Fatalf("uppercase REGION-1 lookup = %+v, want ok with REGION-1", lRes)
		}
		vRes, err := d.TakeVerify(ctx, TakeVerifyInput{
			SeedSHA256: seedHash,
			Scope:      LiveScope{LocalOwner: true},
			Targets:    []TakeVerifyTarget{{ItemID: host.ID, AttachmentID: "REGION-1"}},
		})
		if err != nil || !vRes.OK || vRes.VerifiedCount != 1 {
			t.Fatalf("uppercase REGION-1 verify = %+v err=%v, want ok", vRes, err)
		}
	})
}
