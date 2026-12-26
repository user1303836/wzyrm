package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/oklog/ulid/v2"
)

func TestImportSchemaMigrationV8ToV9(t *testing.T) {
	ctx := t.Context()
	dbPath := filepath.Join(t.TempDir(), "v8.db")

	raw, err := sql.Open("sqlite", sqliteFileURI(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	v8Schema := `
		CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
		INSERT INTO meta VALUES ('schema_version', '8'), ('seq', '2');
		CREATE TABLE categories (id TEXT PRIMARY KEY, name TEXT NOT NULL, icon TEXT NOT NULL DEFAULT '', tint TEXT NOT NULL DEFAULT '', position INTEGER NOT NULL DEFAULT 0, collapsed INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL);
		CREATE TABLE channels (id TEXT PRIMARY KEY, slug TEXT NOT NULL UNIQUE, name TEXT NOT NULL, icon TEXT NOT NULL DEFAULT '', tint TEXT NOT NULL DEFAULT '', category_id TEXT, position INTEGER NOT NULL DEFAULT 0, kind TEXT NOT NULL DEFAULT 'stream', default_view TEXT NOT NULL DEFAULT 'stream', default_ttl_sec INTEGER, settings_json TEXT NOT NULL DEFAULT '{}', created_at TEXT NOT NULL);
		CREATE TABLE threads (id TEXT PRIMARY KEY, channel_id TEXT NOT NULL, parent_item_id TEXT, title TEXT NOT NULL, icon TEXT NOT NULL DEFAULT '', archived INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL, last_activity_at TEXT NOT NULL);
		CREATE TABLE items (id TEXT PRIMARY KEY, seq INTEGER NOT NULL, channel_id TEXT NOT NULL, thread_id TEXT, author_kind TEXT NOT NULL DEFAULT 'user', author_name TEXT NOT NULL DEFAULT 'me', actor_id TEXT NOT NULL DEFAULT '', source_device TEXT NOT NULL DEFAULT '', body TEXT NOT NULL DEFAULT '', pinned INTEGER NOT NULL DEFAULT 0, pinned_at TEXT, pinned_by TEXT NOT NULL DEFAULT '', expires_at TEXT, metadata_json TEXT NOT NULL DEFAULT '{}', created_at TEXT NOT NULL, updated_at TEXT NOT NULL, deleted_at TEXT);
		CREATE TABLE attachments (id TEXT PRIMARY KEY, item_id TEXT NOT NULL, kind TEXT NOT NULL, storage_mode TEXT NOT NULL DEFAULT 'managed', storage_backend TEXT NOT NULL DEFAULT 'local', blob_hash TEXT NOT NULL DEFAULT '', linked_path TEXT NOT NULL DEFAULT '', filename TEXT NOT NULL, mime_type TEXT NOT NULL DEFAULT 'application/octet-stream', size_bytes INTEGER NOT NULL DEFAULT 0, width INTEGER, height INTEGER, duration_ms INTEGER, sample_rate INTEGER, bit_depth INTEGER, audio_channels INTEGER, thumb_path TEXT NOT NULL DEFAULT '', sprite_path TEXT NOT NULL DEFAULT '', sprite_frames INTEGER, waveform_json TEXT NOT NULL DEFAULT '', extracted_text TEXT NOT NULL DEFAULT '', transcript_cues_json TEXT NOT NULL DEFAULT '', metadata_json TEXT NOT NULL DEFAULT '{}', created_at TEXT NOT NULL, deleted_at TEXT);
		CREATE TABLE link_embeds (id TEXT PRIMARY KEY, item_id TEXT NOT NULL, url TEXT NOT NULL, canonical_url TEXT NOT NULL DEFAULT '', domain TEXT NOT NULL DEFAULT '', title TEXT NOT NULL DEFAULT '', description TEXT NOT NULL DEFAULT '', image_blob_hash TEXT NOT NULL DEFAULT '', favicon_hash TEXT NOT NULL DEFAULT '', article_markdown TEXT NOT NULL DEFAULT '', article_text TEXT NOT NULL DEFAULT '', archive_version INTEGER NOT NULL DEFAULT 0, capture_mode TEXT NOT NULL DEFAULT '', media_hydrated INTEGER NOT NULL DEFAULT 0, status TEXT NOT NULL DEFAULT 'pending', created_at TEXT NOT NULL);
		CREATE TABLE upload_sessions (id TEXT PRIMARY KEY, filename TEXT NOT NULL, mime_type TEXT NOT NULL DEFAULT 'application/octet-stream', total_size INTEGER NOT NULL DEFAULT 0, received_bytes INTEGER NOT NULL DEFAULT 0, temp_path TEXT NOT NULL, sha256 TEXT NOT NULL DEFAULT '', attached INTEGER NOT NULL DEFAULT 0, status TEXT NOT NULL DEFAULT 'open', created_at TEXT NOT NULL);
		CREATE TABLE shares (id TEXT PRIMARY KEY, token TEXT NOT NULL UNIQUE, item_ids_json TEXT NOT NULL, attachment_ids_json TEXT NOT NULL DEFAULT '[]', include_post INTEGER NOT NULL DEFAULT 0, include_body INTEGER NOT NULL DEFAULT 0, snapshot_json TEXT NOT NULL DEFAULT '', is_live INTEGER NOT NULL DEFAULT 0, title TEXT NOT NULL DEFAULT '', created_by TEXT NOT NULL DEFAULT '', expires_at TEXT NOT NULL, revoked_at TEXT, created_at TEXT NOT NULL);
		CREATE TABLE pairing_sessions (id TEXT PRIMARY KEY, token_hash TEXT NOT NULL UNIQUE, verify_code TEXT NOT NULL, status TEXT NOT NULL DEFAULT 'waiting', device_name TEXT NOT NULL DEFAULT '', device_kind TEXT NOT NULL DEFAULT '', device_platform TEXT NOT NULL DEFAULT '', issued_device_id TEXT NOT NULL DEFAULT '', failed_code_attempts INTEGER NOT NULL DEFAULT 0, expires_at TEXT NOT NULL, created_at TEXT NOT NULL);
		INSERT INTO channels (id, slug, name, created_at) VALUES ('ch1', 'general', 'general', '2026-01-01T00:00:00Z');
		INSERT INTO items (id, seq, channel_id, body, created_at, updated_at) VALUES ('it1', 1, 'ch1', 'existing v8 note', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z');
	`
	if _, err := raw.Exec(v8Schema); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	raw.Close()

	for range 2 {
		d, err := Open(dbPath)
		if err != nil {
			t.Fatalf("Open migrated v8->v9 DB: %v", err)
		}
		if ver, _, err := d.GetMeta(ctx, "schema_version"); err != nil || ver != "9" {
			t.Fatalf("expected schema_version 9, got %q (err=%v)", ver, err)
		}
		for _, obj := range []struct {
			kind, name string
		}{
			{"table", "import_batches"},
			{"table", "import_records"},
			{"index", "idx_import_batches_status"},
			{"index", "idx_import_records_batch"},
			{"index", "idx_import_records_wzyrm"},
		} {
			var exists bool
			if err := d.sql.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type=? AND name=?)`, obj.kind, obj.name).Scan(&exists); err != nil || !exists {
				t.Fatalf("expected %s %s to exist after v8->v9 migration (err=%v)", obj.kind, obj.name, err)
			}
		}
		it, err := d.GetItem(ctx, "it1")
		if err != nil || it.Body != "existing v8 note" {
			t.Fatalf("existing v8 item damaged: %+v, err=%v", it, err)
		}
		if err := d.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestNewIDAtOrderingAndClamping(t *testing.T) {
	d := openTestDB(t)

	// Historical ordering across years.
	times := []time.Time{
		time.Date(2016, 5, 1, 10, 0, 0, 0, time.UTC),
		time.Date(2019, 11, 15, 23, 59, 59, 500_000_000, time.UTC),
		time.Date(2023, 3, 20, 8, 30, 0, 123_000_000, time.UTC),
		time.Date(2025, 12, 31, 23, 59, 59, 0, time.UTC),
	}
	ids := make([]string, len(times))
	for i, ts := range times {
		ids[i] = d.NewIDAt(ts, 42)
		parsed, err := ulid.ParseStrict(ids[i])
		if err != nil {
			t.Fatalf("invalid ULID %q: %v", ids[i], err)
		}
		if got := ulid.Time(parsed.Time()).UTC(); !got.Equal(ts.Truncate(time.Millisecond)) {
			t.Fatalf("expected ULID time %v, got %v", ts.Truncate(time.Millisecond), got)
		}
	}
	for i := 1; i < len(ids); i++ {
		if !(ids[i-1] < ids[i]) {
			t.Fatalf("expected %s < %s for chronological timestamps", ids[i-1], ids[i])
		}
	}

	// Deterministic intra-ms tie-breaking across all 22-bit boundaries.
	sameMS := time.Date(2022, 7, 4, 12, 0, 0, 500_000_000, time.UTC)
	ties := []uint32{0, 1, 2, 63, 64, 65, 16383, 16384, 16385, 0x3ffffe, 0x3fffff}
	for iter := 0; iter < 5; iter++ {
		prev := ""
		for _, tie := range ties {
			cur := d.NewIDAt(sameMS, tie)
			if prev != "" && !(prev < cur) {
				t.Fatalf("iter %d: expected intra-ms order %s < %s at tie=%#x", iter, prev, cur, tie)
			}
			prev = cur
		}
	}

	// High bits above 22 are masked off.
	maskedOne := d.NewIDAt(sameMS, 0xffc00001)
	two := d.NewIDAt(sameMS, 2)
	if !(maskedOne < two) {
		t.Fatalf("expected masked tieBits (1) %s < (2) %s", maskedOne, two)
	}

	// Clamp negative & zero timestamps to Unix epoch (0 ms).
	for _, early := range []time.Time{{}, time.Date(1960, 1, 1, 0, 0, 0, 0, time.UTC)} {
		u, err := ulid.ParseStrict(d.NewIDAt(early, 7))
		if err != nil {
			t.Fatal(err)
		}
		if u.Time() != 0 {
			t.Fatalf("expected clamped epoch time 0 for %v, got %d", early, u.Time())
		}
	}

	// Clamp future timestamps to <= now.
	futureID := d.NewIDAt(time.Now().UTC().Add(48*time.Hour), 9)
	after := time.Now().UTC().Add(time.Second)
	parsedFuture, err := ulid.ParseStrict(futureID)
	if err != nil {
		t.Fatal(err)
	}
	if ulid.Time(parsedFuture.Time()).After(after) {
		t.Fatalf("expected future timestamp clamped to now, got %v > %v", ulid.Time(parsedFuture.Time()), after)
	}

	// Historical NewIDAt must not disturb NewID() monotonic generation.
	beforeNow := d.NewID()
	_ = d.NewIDAt(time.Date(2018, 1, 1, 0, 0, 0, 0, time.UTC), 1)
	afterNow := d.NewID()
	if !(beforeNow < afterNow) {
		t.Fatalf("expected monotonic NewID %s < %s after historical NewIDAt", beforeNow, afterNow)
	}
}

func TestImportBatchCRUDAndInterruptedPause(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)

	if _, err := d.CreateImportBatch(ctx, CreateImportBatchInput{Provider: "", Mode: "api_bot"}); err == nil {
		t.Fatal("expected error for empty provider")
	}
	if _, err := d.CreateImportBatch(ctx, CreateImportBatchInput{Provider: "discord", Mode: "api_bot", Status: "bogus"}); err == nil {
		t.Fatal("expected error for invalid status")
	}

	b1, err := d.CreateImportBatch(ctx, CreateImportBatchInput{
		Provider: "discord",
		Mode:     "api_bot",
		Label:    "Studio Server",
	})
	if err != nil {
		t.Fatal(err)
	}
	if b1.Status != "draft" || b1.ScopeJSON != "{}" || b1.WarningsJSON != "[]" {
		t.Fatalf("unexpected defaults: %+v", b1)
	}

	running := "running"
	b1, err = d.UpdateImportBatch(ctx, b1.ID, UpdateImportBatchInput{
		Status:         &running,
		CheckpointJSON: strPtr(`{"cursor":"123"}`),
	})
	if err != nil {
		t.Fatal(err)
	}
	if b1.Status != "running" || b1.CheckpointJSON != `{"cursor":"123"}` {
		t.Fatalf("unexpected updated batch: %+v", b1)
	}

	if err := d.DeleteImportBatch(ctx, b1.ID); err == nil {
		t.Fatal("expected DeleteImportBatch to refuse running batch")
	}

	b2, err := d.CreateImportBatch(ctx, CreateImportBatchInput{
		Provider: "discord",
		Mode:     "archive_json",
		Status:   "completed",
		Label:    "DCE Export",
	})
	if err != nil {
		t.Fatal(err)
	}
	if b2.CompletedAt == nil {
		t.Fatal("expected completed_at set for completed batch")
	}

	pausedCount, err := d.MarkInterruptedImportBatchesPaused(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if pausedCount != 1 {
		t.Fatalf("expected 1 interrupted batch paused, got %d", pausedCount)
	}

	got1, err := d.GetImportBatch(ctx, b1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got1.Status != "paused" || got1.ErrorMessage != "Paused after hub restart — resume to continue" {
		t.Fatalf("unexpected paused batch: %+v", got1)
	}
	got2, err := d.GetImportBatch(ctx, b2.ID)
	if err != nil || got2.Status != "completed" {
		t.Fatalf("completed batch should remain completed: %+v, err=%v", got2, err)
	}

	list, err := d.ListImportBatches(ctx, 10)
	if err != nil || len(list) != 2 {
		t.Fatalf("expected 2 batches, got %d (err=%v)", len(list), err)
	}
	if list[0].ID != b2.ID {
		t.Fatalf("expected newest batch first, got %s then %s", list[0].ID, list[1].ID)
	}

	if err := d.DeleteImportBatch(ctx, b1.ID); err != nil {
		t.Fatalf("expected paused batch deletion to succeed: %v", err)
	}
	if _, err := d.GetImportBatch(ctx, b1.ID); err != ErrNotFound {
		t.Fatalf("expected ErrNotFound after delete, got %v", err)
	}
}

func TestEnsureImportedContainersAndSlugCollisions(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)

	batch, err := d.CreateImportBatch(ctx, CreateImportBatchInput{
		Provider: "discord",
		Mode:     "api_bot",
		Label:    "Containers",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Category create + idempotent reuse + recovery after deletion.
	cat1, created, err := d.EnsureImportedCategory(ctx, EnsureCategoryInput{
		BatchID: batch.ID, Provider: "discord", ExternalKey: "cat-1", Name: "Studio",
	})
	if err != nil || !created || cat1.Name != "Studio" {
		t.Fatalf("EnsureImportedCategory create: cat=%+v created=%v err=%v", cat1, created, err)
	}
	cat1Again, created, err := d.EnsureImportedCategory(ctx, EnsureCategoryInput{
		BatchID: batch.ID, Provider: "discord", ExternalKey: "cat-1", Name: "Studio Renamed",
	})
	if err != nil || created || cat1Again.ID != cat1.ID {
		t.Fatalf("EnsureImportedCategory idempotent: cat=%+v created=%v err=%v", cat1Again, created, err)
	}
	catReused, created, err := d.EnsureImportedCategory(ctx, EnsureCategoryInput{
		BatchID: batch.ID, Provider: "discord", ExternalKey: "cat-2", Name: "studio", ReuseByName: true,
	})
	if err != nil || created || catReused.ID != cat1.ID {
		t.Fatalf("EnsureImportedCategory reuse by name: cat=%+v created=%v err=%v", catReused, created, err)
	}

	// Channel slug collisions against default "general" and reserved scratchpad "_".
	chGen2, created, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{
		BatchID: batch.ID, Provider: "discord", ExternalKey: "ch-gen-new", Name: "General", CategoryID: &cat1.ID,
	})
	if err != nil || !created || chGen2.Slug != "general-2" {
		t.Fatalf("expected collision-safe general-2, got %+v created=%v err=%v", chGen2, created, err)
	}
	chGen3, created, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{
		BatchID: batch.ID, Provider: "discord", ExternalKey: "ch-gen-new-2", Name: "General",
	})
	if err != nil || !created || chGen3.Slug != "general-3" {
		t.Fatalf("expected general-3, got %+v created=%v err=%v", chGen3, created, err)
	}

	// ReuseBySlug reuses existing general with created_new=0.
	defaultGeneral, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	chReused, created, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{
		BatchID: batch.ID, Provider: "discord", ExternalKey: "ch-gen-reuse", Name: "general", ReuseBySlug: true,
	})
	if err != nil || created || chReused.ID != defaultGeneral.ID || chReused.Slug != "general" {
		t.Fatalf("expected ReuseBySlug -> general, got %+v created=%v err=%v", chReused, created, err)
	}

	// "_" must NEVER collide with or reuse scratchpad "_".
	chScratchAttempt, created, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{
		BatchID: batch.ID, Provider: "discord", ExternalKey: "ch-underscore", Name: "_", PreferredSlug: "_", ReuseBySlug: true,
	})
	if err != nil || !created || chScratchAttempt.Slug == "_" {
		t.Fatalf("channel must never collide with scratchpad '_': %+v created=%v err=%v", chScratchAttempt, created, err)
	}

	// Long >64-char name collision stays <= 64 chars and matches channelSlugRegex.
	longName := strings.Repeat("a", 70)
	chLong1, _, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{
		BatchID: batch.ID, Provider: "discord", ExternalKey: "ch-long-1", Name: longName,
	})
	if err != nil || len(chLong1.Slug) > 64 || !channelSlugRegex.MatchString(chLong1.Slug) {
		t.Fatalf("invalid long slug 1: %+v err=%v", chLong1, err)
	}
	chLong2, _, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{
		BatchID: batch.ID, Provider: "discord", ExternalKey: "ch-long-2", Name: longName,
	})
	if err != nil || len(chLong2.Slug) > 64 || !channelSlugRegex.MatchString(chLong2.Slug) || chLong2.Slug == chLong1.Slug {
		t.Fatalf("invalid long slug 2: %+v err=%v", chLong2, err)
	}

	// Thread with valid starter vs filtered-out starter.
	starter, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: chGen2.ID, Body: "Starter post"})
	if err != nil {
		t.Fatal(err)
	}
	thInline, created, err := d.EnsureImportedThread(ctx, EnsureThreadInput{
		BatchID: batch.ID, Provider: "discord", ExternalKey: "th-inline",
		ChannelID: chGen2.ID, ParentItemID: &starter.ID, Title: "Shader Discussion",
		CreatedAt: time.Date(2023, 2, 1, 10, 0, 0, 0, time.UTC),
	})
	if err != nil || !created || thInline.ParentItemID == nil || *thInline.ParentItemID != starter.ID {
		t.Fatalf("expected inline thread, got %+v created=%v err=%v", thInline, created, err)
	}
	thInlineAgain, created, err := d.EnsureImportedThread(ctx, EnsureThreadInput{
		BatchID: batch.ID, Provider: "discord", ExternalKey: "th-inline",
		ChannelID: chGen2.ID, ParentItemID: &starter.ID, Title: "Shader Discussion",
	})
	if err != nil || created || thInlineAgain.ID != thInline.ID {
		t.Fatalf("expected idempotent thread lookup, got %+v created=%v err=%v", thInlineAgain, created, err)
	}

	missingStarter := "nonexistent-item-id"
	thStandalone, created, err := d.EnsureImportedThread(ctx, EnsureThreadInput{
		BatchID: batch.ID, Provider: "discord", ExternalKey: "th-forum",
		ChannelID: chGen2.ID, ParentItemID: &missingStarter, Title: "Forum Topic", Archived: true,
	})
	if err != nil || !created || thStandalone.ParentItemID != nil || !thStandalone.Archived {
		t.Fatalf("expected standalone archived thread fallback, got %+v created=%v err=%v", thStandalone, created, err)
	}
}

func TestCommitImportChunkDedupSearchAndInvariants(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)

	// Create a TTL channel and a routing rule to prove CommitImportChunk bypasses both.
	ttlSec := int64(60)
	chTTL, _, err := d.CreateChannel(ctx, CreateChannelInput{Name: "ephemeral-dest", DefaultTTLSec: &ttlSec}, "owner")
	if err != nil {
		t.Fatal(err)
	}
	enabled := true
	if _, _, err := d.CreateRoutingRule(ctx, CreateRoutingRuleInput{
		Name:              "Route shaders",
		Enabled:           &enabled,
		MatchDomain:       "shadertoy.com",
		ActionChannelSlug: "misc",
		ActionAddTags:     []string{"routed"},
	}, "owner"); err != nil {
		t.Fatal(err)
	}

	batch, err := d.CreateImportBatch(ctx, CreateImportBatchInput{
		Provider: "discord",
		Mode:     "api_bot",
		Status:   "running",
		Label:    "Inspo Import",
	})
	if err != nil {
		t.Fatal(err)
	}

	th, _, err := d.EnsureImportedThread(ctx, EnsureThreadInput{
		BatchID: batch.ID, Provider: "discord", ExternalKey: "th-1",
		ChannelID: chTTL.ID, Title: "Thread 1",
		CreatedAt: time.Date(2021, 1, 1, 0, 0, 0, 0, time.UTC),
	})
	if err != nil {
		t.Fatal(err)
	}

	ts1 := time.Date(2021, 6, 15, 14, 30, 0, 250_000_000, time.UTC)
	ts2 := ts1 // same ms, higher tieBits
	hash1 := strings.Repeat("a", 64)

	chunkRes, err := d.CommitImportChunk(ctx, batch.ID, "discord", []ImportItemInput{
		{
			ExternalKey:       "msg-1001",
			ChannelID:         chTTL.ID,
			AuthorKind:        "user",
			AuthorName:        "", // include_author_names=false MUST stay empty
			Body:              "Water caustics #unextracted https://shadertoy.com/view/caustics",
			Pinned:            true,
			Metadata:          map[string]any{"import": map[string]any{"provider": "discord", "message_id": "1001"}},
			Tags:              []string{"discord-import"},
			OriginalTimestamp: ts1,
			TieBits:           10,
			PreserveTimestamp: true,
			Attachments: []ImportAttachmentInput{
				{
					Kind:          "image",
					BlobHash:      hash1,
					Filename:      "caustics_preview.png",
					MimeType:      "image/png",
					SizeBytes:     4096,
					ExtractedText: "iridescent underwater refraction",
				},
			},
			Links: []ImportLinkInput{
				{
					URL:         "https://shadertoy.com/view/caustics",
					Title:       "Water Caustics GLSL",
					Description: "Realtime caustic refraction",
				},
			},
		},
		{
			ExternalKey:       "msg-1002",
			ChannelID:         chTTL.ID,
			ThreadID:          &th.ID,
			AuthorKind:        "webhook",
			AuthorName:        "ReleaseBot",
			Body:              "Reply inside thread",
			OriginalTimestamp: ts2,
			TieBits:           99,
			PreserveTimestamp: true,
		},
		{
			// Duplicate within the same chunk -> skipped!
			ExternalKey:       "msg-1001",
			ChannelID:         chTTL.ID,
			Body:              "Duplicate",
			OriginalTimestamp: ts1,
			PreserveTimestamp: true,
		},
	}, `{"cursor":"msg-1002"}`, `{"imported":2}`, `["1 expired sticker"]`)
	if err != nil {
		t.Fatalf("CommitImportChunk: %v", err)
	}
	if chunkRes.ImportedCount != 2 || chunkRes.SkippedCount != 1 || len(chunkRes.ImportedIDs) != 2 {
		t.Fatalf("unexpected commit counts: %+v", chunkRes)
	}
	id1 := chunkRes.ExternalToItemID["msg-1001"]
	id2 := chunkRes.ExternalToItemID["msg-1002"]
	if id1 == "" || id2 == "" || !(id1 < id2) {
		t.Fatalf("expected deterministic ULID order id1=%s < id2=%s", id1, id2)
	}

	// Verify atomic batch checkpoint/stats/warnings update.
	gotBatch, err := d.GetImportBatch(ctx, batch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if gotBatch.CheckpointJSON != `{"cursor":"msg-1002"}` || gotBatch.StatsJSON != `{"imported":2}` || gotBatch.WarningsJSON != `["1 expired sticker"]` {
		t.Fatalf("batch metadata not updated atomically: %+v", gotBatch)
	}

	// Verify item 1 invariants.
	item1, err := d.GetItem(ctx, id1)
	if err != nil {
		t.Fatal(err)
	}
	if item1.ChannelID != chTTL.ID {
		t.Fatalf("routing rule should be bypassed, got channel %s", item1.ChannelID)
	}
	if item1.ExpiresAt != nil {
		t.Fatalf("channel TTL should be bypassed, got expires_at=%v", item1.ExpiresAt)
	}
	if item1.SourceDevice != "" {
		t.Fatalf("expected empty source_device, got %q", item1.SourceDevice)
	}
	if item1.AuthorName != "" {
		t.Fatalf("expected empty author_name when omitted, got %q", item1.AuthorName)
	}
	if item1.ActorID != "import:discord" || !item1.Pinned || item1.PinnedBy != "import:discord" {
		t.Fatalf("unexpected actor/pin fields: %+v", item1)
	}
	if len(item1.Tags) != 1 || item1.Tags[0].Name != "discord-import" {
		t.Fatalf("expected only explicit batch tag (no inline #unextracted or routed), got %+v", item1.Tags)
	}
	if len(item1.Links) != 1 || item1.Links[0].Status != "ready" || item1.Links[0].Domain != "shadertoy.com" {
		t.Fatalf("expected link_embed with status='ready' and derived domain, got %+v", item1.Links)
	}
	var pendingLinks int
	if err := d.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM link_embeds WHERE status != 'ready'`).Scan(&pendingLinks); err != nil || pendingLinks != 0 {
		t.Fatalf("expected zero non-ready links, got %d (err=%v)", pendingLinks, err)
	}

	// Verify source_device="" keeps imported items out of "From other devices" (recent lens).
	recentItems, err := d.ListItems(ctx, ListItemsFilter{Lens: "recent", DeviceName: "macbook"})
	if err != nil {
		t.Fatal(err)
	}
	if len(recentItems) != 0 {
		t.Fatalf("imported items leaked into 'From other devices': %+v", recentItems)
	}

	// Verify thread last_activity_at advanced to ts2.
	updatedThread, err := d.GetThread(ctx, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !updatedThread.LastActivityAt.Equal(ts2) {
		t.Fatalf("expected thread last_activity_at=%v, got %v", ts2, updatedThread.LastActivityAt)
	}

	// Verify FTS5 (body + attachment alt extracted_text), domain:, has:link, url:, and file_index.
	for _, query := range []string{
		"has:link domain:shadertoy.com",
		"caustics",
		"iridescent",
		"url:https://shadertoy.com/view/caustics",
	} {
		hits, err := d.Search(ctx, ParseSearchQuery(query))
		if err != nil {
			t.Fatalf("search %q failed: %v", query, err)
		}
		if len(hits) != 1 || hits[0].ID != id1 {
			t.Fatalf("search %q expected [%s], got %+v", query, id1, hits)
		}
	}
	var indexedFiles int
	if err := d.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM file_index WHERE item_id = ?`, id1).Scan(&indexedFiles); err != nil || indexedFiles != 1 {
		t.Fatalf("expected 1 file_index row for item1, got %d (err=%v)", indexedFiles, err)
	}

	// Dedup check via LookupImportedItemIDs + retry skip.
	found, err := d.LookupImportedItemIDs(ctx, "discord", []string{"msg-1001", "msg-1002", "msg-9999"})
	if err != nil {
		t.Fatal(err)
	}
	if found["msg-1001"] != id1 || found["msg-1002"] != id2 || found["msg-9999"] != "" {
		t.Fatalf("unexpected LookupImportedItemIDs: %+v", found)
	}

	// Soft-deleting item1 into Trash still keeps it in items -> still deduplicated.
	if _, err := d.SoftDeleteItem(ctx, id1, "owner"); err != nil {
		t.Fatal(err)
	}
	foundAfterTrash, err := d.LookupImportedItemIDs(ctx, "discord", []string{"msg-1001"})
	if err != nil || foundAfterTrash["msg-1001"] != id1 {
		t.Fatalf("soft-deleted item should still dedup until permanently purged: %+v err=%v", foundAfterTrash, err)
	}

	// Permanently purging item1 allows clean re-import and replaces stale import_records row!
	if _, err := d.PurgeTrash(ctx, "item", id1); err != nil {
		t.Fatal(err)
	}
	foundAfterPurge, err := d.LookupImportedItemIDs(ctx, "discord", []string{"msg-1001", "msg-1002"})
	if err != nil {
		t.Fatal(err)
	}
	if _, exists := foundAfterPurge["msg-1001"]; exists || foundAfterPurge["msg-1002"] != id2 {
		t.Fatalf("expected purged msg-1001 absent from LookupImportedItemIDs: %+v", foundAfterPurge)
	}

	reimportRes, err := d.CommitImportChunk(ctx, batch.ID, "discord", []ImportItemInput{
		{
			ExternalKey:       "msg-1001",
			ChannelID:         chTTL.ID,
			Body:              "Re-imported after purge",
			OriginalTimestamp: ts1,
			TieBits:           10,
			PreserveTimestamp: true,
		},
		{
			ExternalKey:       "msg-1002",
			ChannelID:         chTTL.ID,
			Body:              "Still live -> skipped",
			OriginalTimestamp: ts2,
			PreserveTimestamp: true,
		},
	}, "", "", "")
	if err != nil {
		t.Fatalf("re-import after purge failed: %v", err)
	}
	if reimportRes.ImportedCount != 1 || reimportRes.SkippedCount != 1 {
		t.Fatalf("expected 1 re-imported and 1 skipped, got %+v", reimportRes)
	}
	if reimportRes.ExternalToItemID["msg-1001"] == "" || reimportRes.ExternalToItemID["msg-1001"] == id1 {
		t.Fatalf("expected fresh item ID on re-import, got %s (old %s)", reimportRes.ExternalToItemID["msg-1001"], id1)
	}
}

func TestLinkImportedReplies(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	batch, err := d.CreateImportBatch(ctx, CreateImportBatchInput{
		Provider: "discord", Mode: "archive_json", Label: "Replies",
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := time.Date(2024, 3, 1, 12, 0, 0, 0, time.UTC)
	res, err := d.CommitImportChunk(ctx, batch.ID, "discord", []ImportItemInput{
		{ExternalKey: "p1", ChannelID: ch.ID, Body: "Parent", OriginalTimestamp: ts, PreserveTimestamp: true},
		{ExternalKey: "r1", ChannelID: ch.ID, Body: "Reply 1", OriginalTimestamp: ts.Add(time.Second), PreserveTimestamp: true},
		{ExternalKey: "r2", ChannelID: ch.ID, Body: "Reply 2", OriginalTimestamp: ts.Add(2 * time.Second), PreserveTimestamp: true},
		{ExternalKey: "r3", ChannelID: ch.ID, Body: "Orphan reply", OriginalTimestamp: ts.Add(3 * time.Second), PreserveTimestamp: true},
	}, "", "", "")
	if err != nil {
		t.Fatal(err)
	}

	pairs := []ReplyLinkPair{
		{SourceItemID: res.ExternalToItemID["r1"], TargetExternalKey: "p1"},
		{SourceExternalKey: "r2", TargetExternalKey: "p1"},
		{SourceExternalKey: "r3", TargetExternalKey: "filtered-out-parent"},
		{SourceExternalKey: "p1", TargetExternalKey: "p1"}, // self-reply ignored
	}
	if err := d.LinkImportedReplies(ctx, batch.ID, "discord", pairs); err != nil {
		t.Fatalf("LinkImportedReplies: %v", err)
	}
	// Idempotent repeat.
	if err := d.LinkImportedReplies(ctx, batch.ID, "discord", pairs); err != nil {
		t.Fatalf("LinkImportedReplies repeat: %v", err)
	}

	for _, extKey := range []string{"r1", "r2"} {
		it, err := d.GetItem(ctx, res.ExternalToItemID[extKey])
		if err != nil {
			t.Fatal(err)
		}
		if len(it.Refs) != 1 || it.Refs[0].Relation != "reply" || it.Refs[0].TargetItemID != res.ExternalToItemID["p1"] || it.Refs[0].Position != 0 {
			t.Fatalf("expected reply ref to parent for %s, got %+v", extKey, it.Refs)
		}
	}
	orphan, err := d.GetItem(ctx, res.ExternalToItemID["r3"])
	if err != nil || len(orphan.Refs) != 0 {
		t.Fatalf("expected 0 refs for filtered-out parent, got %+v err=%v", orphan.Refs, err)
	}
}

func TestRollbackImportBatchSafetyAndOrphanGC(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)

	defaultGeneral, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}

	batch, err := d.CreateImportBatch(ctx, CreateImportBatchInput{
		Provider: "discord", Mode: "api_bot", Status: "running", Label: "Big Rollback",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Refuses rollback while running.
	if _, err := d.RollbackImportBatch(ctx, batch.ID); err == nil {
		t.Fatal("expected rollback refusal while status=running")
	}

	catEmpty, _, err := d.EnsureImportedCategory(ctx, EnsureCategoryInput{
		BatchID: batch.ID, Provider: "discord", ExternalKey: "cat-empty", Name: "Empty Cat",
	})
	if err != nil {
		t.Fatal(err)
	}
	chEmpty, _, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{
		BatchID: batch.ID, Provider: "discord", ExternalKey: "ch-empty", Name: "empty-import", CategoryID: &catEmpty.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	thEmpty, _, err := d.EnsureImportedThread(ctx, EnsureThreadInput{
		BatchID: batch.ID, Provider: "discord", ExternalKey: "th-empty", ChannelID: chEmpty.ID, Title: "Empty Thread",
	})
	if err != nil {
		t.Fatal(err)
	}

	catKeep, _, err := d.EnsureImportedCategory(ctx, EnsureCategoryInput{
		BatchID: batch.ID, Provider: "discord", ExternalKey: "cat-keep", Name: "Kept Cat",
	})
	if err != nil {
		t.Fatal(err)
	}
	chKeep, _, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{
		BatchID: batch.ID, Provider: "discord", ExternalKey: "ch-keep", Name: "kept-import", CategoryID: &catKeep.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	// Reuse existing #general (created_new = 0).
	if _, created, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{
		BatchID: batch.ID, Provider: "discord", ExternalKey: "ch-gen", Name: "general", ReuseBySlug: true,
	}); err != nil || created {
		t.Fatalf("expected reuse of general, created=%v err=%v", created, err)
	}

	hashOrphan := strings.Repeat("1", 64)
	hashSharedInBatch := strings.Repeat("2", 64)
	hashKeptByNativeAtt := strings.Repeat("3", 64)
	hashKeptByLinkImg := strings.Repeat("4", 64)
	hashKeptByUpload := strings.Repeat("5", 64)

	// Commit 505 items into chEmpty (>500 so rollback spans multiple transactions!)
	// plus 3 into chKeep and 2 into #general = 510 total items.
	baseTS := time.Date(2023, 1, 1, 0, 0, 0, 0, time.UTC)
	bulkItems := make([]ImportItemInput, 0, 510)
	for i := 0; i < 505; i++ {
		item := ImportItemInput{
			ExternalKey:       fmt.Sprintf("bulk-%04d", i),
			ChannelID:         chEmpty.ID,
			Body:              fmt.Sprintf("Bulk msg %d https://bulk.example/%d", i, i),
			OriginalTimestamp: baseTS.Add(time.Duration(i) * time.Second),
			PreserveTimestamp: true,
			Links:             []ImportLinkInput{{URL: fmt.Sprintf("https://bulk.example/%d", i)}},
		}
		if i == 0 {
			item.ThreadID = &thEmpty.ID
			item.Attachments = []ImportAttachmentInput{{
				Kind: "image", BlobHash: hashSharedInBatch, Filename: "shared1.png", SizeBytes: 100,
				ThumbPath: "/derived/thumb1.jpg", SpritePath: "/derived/sprite1.jpg",
			}}
		}
		if i == 504 {
			item.Attachments = []ImportAttachmentInput{{
				Kind: "image", BlobHash: hashSharedInBatch, Filename: "shared2.png", SizeBytes: 100,
			}}
		}
		if i == 1 {
			item.Attachments = []ImportAttachmentInput{
				{Kind: "file", BlobHash: hashOrphan, Filename: "orphan.bin", SizeBytes: 50},
				{Kind: "file", BlobHash: hashKeptByNativeAtt, Filename: "kept_att.bin", SizeBytes: 50},
				{Kind: "file", BlobHash: hashKeptByLinkImg, Filename: "kept_link.bin", SizeBytes: 50},
				{Kind: "file", BlobHash: hashKeptByUpload, Filename: "kept_upload.bin", SizeBytes: 50},
			}
		}
		bulkItems = append(bulkItems, item)
	}
	for i := 0; i < 3; i++ {
		bulkItems = append(bulkItems, ImportItemInput{
			ExternalKey:       fmt.Sprintf("keep-%d", i),
			ChannelID:         chKeep.ID,
			Body:              fmt.Sprintf("Imported into chKeep %d", i),
			OriginalTimestamp: baseTS.Add(time.Duration(600+i) * time.Second),
			PreserveTimestamp: true,
		})
	}
	for i := 0; i < 2; i++ {
		bulkItems = append(bulkItems, ImportItemInput{
			ExternalKey:       fmt.Sprintf("gen-%d", i),
			ChannelID:         defaultGeneral.ID,
			Body:              fmt.Sprintf("Imported into general %d", i),
			OriginalTimestamp: baseTS.Add(time.Duration(700+i) * time.Second),
			PreserveTimestamp: true,
		})
	}

	commitRes, err := d.CommitImportChunk(ctx, batch.ID, "discord", bulkItems, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	if commitRes.ImportedCount != 510 {
		t.Fatalf("expected 510 imported, got %d", commitRes.ImportedCount)
	}

	// Create an inline thread attached to imported starter "keep-0", then add a non-imported user reply inside it!
	starterID := commitRes.ExternalToItemID["keep-0"]
	thKeep, _, err := d.EnsureImportedThread(ctx, EnsureThreadInput{
		BatchID: batch.ID, Provider: "discord", ExternalKey: "th-keep",
		ChannelID: chKeep.ID, ParentItemID: &starterID, Title: "Thread With User Reply",
	})
	if err != nil {
		t.Fatal(err)
	}
	userReply, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: chKeep.ID,
		ThreadID:  &thKeep.ID,
		Body:      "My native reply must survive rollback!",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Add a native top-level post in chKeep referencing hashKeptByNativeAtt.
	nativePost, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: chKeep.ID,
		Body:      "My native post in chKeep",
		Attachments: []CreateAttachmentInput{
			{Kind: "file", BlobHash: hashKeptByNativeAtt, Filename: "native.bin", SizeBytes: 50},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	// Add a native link embed referencing hashKeptByLinkImg.
	nativeLinkPost, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: defaultGeneral.ID,
		Body:      "https://kept.example/article",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.sql.ExecContext(ctx, `UPDATE link_embeds SET image_blob_hash = ? WHERE item_id = ?`, hashKeptByLinkImg, nativeLinkPost.ID); err != nil {
		t.Fatal(err)
	}

	// Add an unattached completed upload session referencing hashKeptByUpload.
	up, err := d.CreateUploadSession(ctx, "pending.bin", "application/octet-stream", 50, "/tmp/pending.bin")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.CompleteUploadSession(ctx, up.ID, hashKeptByUpload, 50); err != nil {
		t.Fatal(err)
	}

	// Pin a batch item offline to verify rollback cleans offline_pins.
	pinnedBatchItemID := commitRes.ExternalToItemID["bulk-0001"]
	if _, err := d.AddOfflinePin(ctx, "item", pinnedBatchItemID); err != nil {
		t.Fatal(err)
	}

	completed := "completed"
	if _, err := d.UpdateImportBatch(ctx, batch.ID, UpdateImportBatchInput{Status: &completed}); err != nil {
		t.Fatal(err)
	}
	seqBeforeRollback, err := d.LatestSeq(ctx)
	if err != nil {
		t.Fatal(err)
	}

	rb, err := d.RollbackImportBatch(ctx, batch.ID)
	if err != nil {
		t.Fatalf("RollbackImportBatch: %v", err)
	}

	if rb.DeletedItems != 510 {
		t.Fatalf("expected 510 deleted items, got %d", rb.DeletedItems)
	}
	if !slices.Equal(rb.RemovedThreadIDs, []string{thEmpty.ID}) {
		t.Fatalf("expected only thEmpty removed, got %+v", rb.RemovedThreadIDs)
	}
	if !slices.Equal(rb.RemovedChannelIDs, []string{chEmpty.ID}) {
		t.Fatalf("expected only chEmpty removed, got %+v", rb.RemovedChannelIDs)
	}
	if !slices.Equal(rb.RemovedCategoryIDs, []string{catEmpty.ID}) {
		t.Fatalf("expected only catEmpty removed, got %+v", rb.RemovedCategoryIDs)
	}
	if len(rb.PreservedChannels) != 1 || rb.PreservedChannels[0].ID != chKeep.ID || rb.PreservedChannels[0].Slug != chKeep.Slug {
		t.Fatalf("expected chKeep in PreservedChannels, got %+v", rb.PreservedChannels)
	}

	// Non-batch items & thread MUST survive intact!
	if got, err := d.GetItem(ctx, nativePost.ID); err != nil || got.Body != "My native post in chKeep" {
		t.Fatalf("native post lost during rollback: %+v err=%v", got, err)
	}
	if got, err := d.GetItem(ctx, userReply.ID); err != nil || got.Body != "My native reply must survive rollback!" {
		t.Fatalf("native thread reply cascaded during starter rollback: %+v err=%v", got, err)
	}
	if gotTh, err := d.GetThread(ctx, thKeep.ID); err != nil || gotTh.ParentItemID != nil {
		t.Fatalf("expected thKeep preserved with detached parent_item_id=NULL, got %+v err=%v", gotTh, err)
	}
	if _, err := d.GetChannel(ctx, defaultGeneral.ID); err != nil {
		t.Fatalf("reused #general should never be deleted: %v", err)
	}

	// Verify orphan blob GC set is exact.
	if !slices.Contains(rb.OrphanBlobHashes, hashOrphan) || !slices.Contains(rb.OrphanBlobHashes, hashSharedInBatch) {
		t.Fatalf("expected orphan and cross-chunk shared hashes in OrphanBlobHashes, got %+v", rb.OrphanBlobHashes)
	}
	for _, kept := range []string{hashKeptByNativeAtt, hashKeptByLinkImg, hashKeptByUpload} {
		if slices.Contains(rb.OrphanBlobHashes, kept) {
			t.Fatalf("referenced hash %s must NOT be marked orphan: %+v", kept, rb.OrphanBlobHashes)
		}
	}
	if !slices.Contains(rb.DerivedPaths, "/derived/thumb1.jpg") || !slices.Contains(rb.DerivedPaths, "/derived/sprite1.jpg") {
		t.Fatalf("expected thumb/sprite in DerivedPaths, got %+v", rb.DerivedPaths)
	}
	if len(rb.DeletedAttachments) == 0 {
		t.Fatal("expected DeletedAttachments populated")
	}

	// Verify derived tables & offline_pins cleaned up.
	var ftsLeft, fileLeft, urlLeft, pinLeft int
	_ = d.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM items_fts WHERE item_id = ?`, pinnedBatchItemID).Scan(&ftsLeft)
	_ = d.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM file_index WHERE item_id = ?`, pinnedBatchItemID).Scan(&fileLeft)
	_ = d.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM item_urls WHERE item_id = ?`, pinnedBatchItemID).Scan(&urlLeft)
	_ = d.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM offline_pins WHERE target_kind = 'item' AND target_id = ?`, pinnedBatchItemID).Scan(&pinLeft)
	if ftsLeft+fileLeft+urlLeft+pinLeft != 0 {
		t.Fatalf("expected 0 leftover index/pin rows, got fts=%d file=%d url=%d pin=%d", ftsLeft, fileLeft, urlLeft, pinLeft)
	}

	// Verify compact item.deleted tombstones visible via ListItemsSince (/api/v1/sync).
	var syncedDeleted []string
	cursor := seqBeforeRollback
	for {
		_, delPage, nextCursor, err := d.ListItemsSince(ctx, cursor, 500)
		if err != nil {
			t.Fatal(err)
		}
		syncedDeleted = append(syncedDeleted, delPage...)
		if nextCursor == cursor {
			break
		}
		cursor = nextCursor
	}
	if len(syncedDeleted) != 510 {
		t.Fatalf("expected 510 item.deleted tombstones in sync stream, got %d", len(syncedDeleted))
	}

	// Verify batch status = rolled_back, import_records cleared, and re-import allowed.
	rolledBatch, err := d.GetImportBatch(ctx, batch.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rolledBatch.Status != "rolled_back" || rolledBatch.RolledBackAt == nil {
		t.Fatalf("expected rolled_back batch status + timestamp, got %+v", rolledBatch)
	}
	var recLeft int
	if err := d.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM import_records WHERE batch_id = ?`, batch.ID).Scan(&recLeft); err != nil || recLeft != 0 {
		t.Fatalf("expected 0 import_records remaining after rollback, got %d (err=%v)", recLeft, err)
	}

	batch2, err := d.CreateImportBatch(ctx, CreateImportBatchInput{
		Provider: "discord", Mode: "api_bot", Label: "Re-import after rollback",
	})
	if err != nil {
		t.Fatal(err)
	}
	reRes, err := d.CommitImportChunk(ctx, batch2.ID, "discord", []ImportItemInput{
		{ExternalKey: "bulk-0000", ChannelID: defaultGeneral.ID, Body: "Back again!", OriginalTimestamp: baseTS, PreserveTimestamp: true},
	}, "", "", "")
	if err != nil || reRes.ImportedCount != 1 {
		t.Fatalf("expected clean re-import after rollback, got %+v err=%v", reRes, err)
	}
}

func TestPrepareBackupNormalizesRunningBatchAndRestorePreservesDedup(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)

	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}

	runningBatch, err := d.CreateImportBatch(ctx, CreateImportBatchInput{
		Provider: "discord", Mode: "api_bot", Status: "running", Label: "In-Flight Import",
	})
	if err != nil {
		t.Fatal(err)
	}
	doneBatch, err := d.CreateImportBatch(ctx, CreateImportBatchInput{
		Provider: "discord", Mode: "archive_json", Status: "completed", Label: "Finished Import",
	})
	if err != nil {
		t.Fatal(err)
	}

	commitRes, err := d.CommitImportChunk(ctx, doneBatch.ID, "discord", []ImportItemInput{
		{
			ExternalKey:       "ext-survive-backup",
			ChannelID:         ch.ID,
			Body:              "Persisted across backup/restore",
			OriginalTimestamp: time.Date(2024, 5, 1, 9, 0, 0, 0, time.UTC),
			PreserveTimestamp: true,
		},
	}, "", "", "")
	if err != nil {
		t.Fatal(err)
	}

	snapPath := filepath.Join(t.TempDir(), "backup.db")
	if err := d.VacuumInto(ctx, snapPath); err != nil {
		t.Fatal(err)
	}
	if err := PrepareBackup(ctx, snapPath, nil, nil); err != nil {
		t.Fatalf("PrepareBackup: %v", err)
	}

	// Live DB must still show runningBatch as running.
	liveRunning, err := d.GetImportBatch(ctx, runningBatch.ID)
	if err != nil || liveRunning.Status != "running" {
		t.Fatalf("PrepareBackup mutated live DB: %+v err=%v", liveRunning, err)
	}

	// Restore into a fresh DB -> running batch normalized to paused, completed & dedup preserved!
	restored := openTestDB(t)
	if _, err := restored.RestoreFromSnapshot(ctx, snapPath, ""); err != nil {
		t.Fatalf("RestoreFromSnapshot: %v", err)
	}
	gotRunning, err := restored.GetImportBatch(ctx, runningBatch.ID)
	if err != nil || gotRunning.Status != "paused" {
		t.Fatalf("expected running batch normalized to paused in restored backup, got %+v err=%v", gotRunning, err)
	}
	gotDone, err := restored.GetImportBatch(ctx, doneBatch.ID)
	if err != nil || gotDone.Status != "completed" {
		t.Fatalf("expected completed batch preserved, got %+v err=%v", gotDone, err)
	}
	dedup, err := restored.LookupImportedItemIDs(ctx, "discord", []string{"ext-survive-backup"})
	if err != nil || dedup["ext-survive-backup"] != commitRes.ExternalToItemID["ext-survive-backup"] {
		t.Fatalf("expected import_records dedup history preserved across backup/restore, got %+v err=%v", dedup, err)
	}

	// Legacy pre-v9 snapshot without import_batches must still succeed in PrepareBackup.
	legacySnap := filepath.Join(t.TempDir(), "legacy.db")
	if err := d.VacuumInto(ctx, legacySnap); err != nil {
		t.Fatal(err)
	}
	raw, err := sql.Open("sqlite", sqliteFileURI(legacySnap))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.ExecContext(context.Background(), `DROP TABLE import_records; DROP TABLE import_batches;`); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	raw.Close()
	if err := PrepareBackup(ctx, legacySnap, nil, nil); err != nil {
		t.Fatalf("PrepareBackup on pre-v9 snapshot failed: %v", err)
	}
}

func TestCommitImportChunkRejectsUnsafeLinkSchemes(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	batch, err := d.CreateImportBatch(ctx, CreateImportBatchInput{
		Provider: "discord", Mode: "archive_json", Label: "Unsafe Links",
	})
	if err != nil {
		t.Fatal(err)
	}
	res, err := d.CommitImportChunk(ctx, batch.ID, "discord", []ImportItemInput{
		{
			ExternalKey: "unsafe-links-1",
			ChannelID:   ch.ID,
			Body:        "Links test",
			Links: []ImportLinkInput{
				{URL: "javascript:alert(1)", Title: "XSS"},
				{URL: "data:text/html,<script>alert(1)</script>", Title: "Data"},
				{URL: "file:///etc/passwd", Title: "File"},
				{URL: "ftp://example.org/file.zip", Title: "FTP"},
				{URL: "https://example.org/safe", CanonicalURL: "javascript:evil()", Title: "Safe"},
			},
			OriginalTimestamp: time.Date(2024, 6, 1, 12, 0, 0, 0, time.UTC),
			PreserveTimestamp: true,
		},
	}, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	it, err := d.GetItem(ctx, res.ExternalToItemID["unsafe-links-1"])
	if err != nil {
		t.Fatal(err)
	}
	if len(it.Links) != 1 || it.Links[0].URL != "https://example.org/safe" || it.Links[0].CanonicalURL != "" {
		t.Fatalf("expected only safe https link with stripped unsafe canonical URL, got %+v", it.Links)
	}
}

func TestCommitImportChunkThreadLastActivityRFC3339FormatMismatch(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	batch, err := d.CreateImportBatch(ctx, CreateImportBatchInput{
		Provider: "discord", Mode: "api_bot", Label: "Thread Activity",
	})
	if err != nil {
		t.Fatal(err)
	}
	th, _, err := d.CreateThread(ctx, ch.ID, nil, "Existing Thread", "", "owner")
	if err != nil {
		t.Fatal(err)
	}
	// Whole-second RFC3339 string ("...00Z") sorts after "...00.500000000Z" in ASCII ('Z' > '.').
	if _, err := d.sql.ExecContext(ctx, `UPDATE threads SET created_at = ?, last_activity_at = ? WHERE id = ?`,
		"2026-04-01T10:00:00Z", "2026-04-01T10:00:00Z", th.ID); err != nil {
		t.Fatal(err)
	}

	newer := time.Date(2026, 4, 1, 10, 0, 0, 500_000_000, time.UTC)
	older := time.Date(2026, 4, 1, 9, 59, 59, 999_000_000, time.UTC)
	if _, err := d.CommitImportChunk(ctx, batch.ID, "discord", []ImportItemInput{
		{ExternalKey: "t-msg-1", ChannelID: ch.ID, ThreadID: &th.ID, Body: "Half second later", OriginalTimestamp: newer, PreserveTimestamp: true},
		{ExternalKey: "t-msg-2", ChannelID: ch.ID, ThreadID: &th.ID, Body: "Earlier message", OriginalTimestamp: older, PreserveTimestamp: true},
	}, "", "", ""); err != nil {
		t.Fatal(err)
	}

	got, err := d.GetThread(ctx, th.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !got.LastActivityAt.Equal(newer) {
		t.Fatalf("expected thread last_activity_at to advance to %v despite RFC3339 Z-vs-dot format, got %v", newer, got.LastActivityAt)
	}
}

func TestLinkImportedThreadParents(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	chMain, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	chOther, err := d.GetChannel(ctx, "notes")
	if err != nil {
		t.Fatal(err)
	}

	batch1, err := d.CreateImportBatch(ctx, CreateImportBatchInput{
		Provider: "discord", Mode: "api_bot", Label: "Thread Backfill 1",
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := time.Date(2024, 8, 1, 12, 0, 0, 0, time.UTC)

	// 1. Thread created BEFORE its starter message is committed (simulates 19-digit thread ID sorting before 18-digit channel ID).
	thNormal, _, err := d.EnsureImportedThread(ctx, EnsureThreadInput{
		BatchID: batch1.ID, Provider: "discord", ExternalKey: "1200000000000000001",
		ChannelID: chMain.ID, Title: "Delayed Starter Thread", CreatedAt: ts,
	})
	if err != nil || thNormal.ParentItemID != nil {
		t.Fatalf("expected initial ParentItemID nil, got %+v err=%v", thNormal, err)
	}

	// 2. Thread for skip_duplicates=false (starter key is batchID:threadKey).
	thBatchScoped, _, err := d.EnsureImportedThread(ctx, EnsureThreadInput{
		BatchID: batch1.ID, Provider: "discord", ExternalKey: "1200000000000000002",
		ChannelID: chMain.ID, Title: "Batch Scoped Starter Thread", CreatedAt: ts,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 3. Forum post thread whose opening message lives INSIDE the thread (thread_id == thForum.ID) with matching external_key.
	thForum, _, err := d.EnsureImportedThread(ctx, EnsureThreadInput{
		BatchID: batch1.ID, Provider: "discord", ExternalKey: "1200000000000000003",
		ChannelID: chMain.ID, Title: "Forum Post", CreatedAt: ts,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 4. Thread whose starter item was committed into a DIFFERENT channel (must NOT link across channels).
	thWrongChan, _, err := d.EnsureImportedThread(ctx, EnsureThreadInput{
		BatchID: batch1.ID, Provider: "discord", ExternalKey: "1200000000000000004",
		ChannelID: chMain.ID, Title: "Cross-Channel Thread", CreatedAt: ts,
	})
	if err != nil {
		t.Fatal(err)
	}

	// 5. Thread whose starter won't arrive until batch 2.
	thCrossBatch, _, err := d.EnsureImportedThread(ctx, EnsureThreadInput{
		BatchID: batch1.ID, Provider: "discord", ExternalKey: "1200000000000000005",
		ChannelID: chMain.ID, Title: "Cross-Batch Thread", CreatedAt: ts,
	})
	if err != nil {
		t.Fatal(err)
	}

	commit1, err := d.CommitImportChunk(ctx, batch1.ID, "discord", []ImportItemInput{
		{ExternalKey: "1200000000000000001", ChannelID: chMain.ID, Body: "Starter 1", OriginalTimestamp: ts, PreserveTimestamp: true},
		{ExternalKey: batch1.ID + ":1200000000000000002", ChannelID: chMain.ID, Body: "Starter 2", OriginalTimestamp: ts, PreserveTimestamp: true},
		{ExternalKey: "1200000000000000003", ChannelID: chMain.ID, ThreadID: &thForum.ID, Body: "Forum opening post", OriginalTimestamp: ts, PreserveTimestamp: true},
		{ExternalKey: "1200000000000000004", ChannelID: chOther.ID, Body: "Starter in wrong channel", OriginalTimestamp: ts, PreserveTimestamp: true},
	}, "", "", "")
	if err != nil {
		t.Fatal(err)
	}

	linked, err := d.LinkImportedThreadParents(ctx, batch1.ID, "discord")
	if err != nil {
		t.Fatalf("LinkImportedThreadParents batch1: %v", err)
	}
	if linked != 2 {
		t.Fatalf("expected 2 threads linked in batch1, got %d", linked)
	}

	gotNormal, err := d.GetThread(ctx, thNormal.ID)
	if err != nil || gotNormal.ParentItemID == nil || *gotNormal.ParentItemID != commit1.ExternalToItemID["1200000000000000001"] {
		t.Fatalf("expected thNormal linked to Starter 1, got %+v err=%v", gotNormal, err)
	}
	gotScoped, err := d.GetThread(ctx, thBatchScoped.ID)
	if err != nil || gotScoped.ParentItemID == nil || *gotScoped.ParentItemID != commit1.ExternalToItemID[batch1.ID+":1200000000000000002"] {
		t.Fatalf("expected thBatchScoped linked to batch-scoped Starter 2, got %+v err=%v", gotScoped, err)
	}
	gotForum, err := d.GetThread(ctx, thForum.ID)
	if err != nil || gotForum.ParentItemID != nil {
		t.Fatalf("forum post must stay standalone (no self-cycle), got %+v err=%v", gotForum, err)
	}
	gotWrongChan, err := d.GetThread(ctx, thWrongChan.ID)
	if err != nil || gotWrongChan.ParentItemID != nil {
		t.Fatalf("cross-channel starter must not link, got %+v err=%v", gotWrongChan, err)
	}

	// Idempotent second call links 0.
	if again, err := d.LinkImportedThreadParents(ctx, batch1.ID, "discord"); err != nil || again != 0 {
		t.Fatalf("expected 0 linked on repeat, got %d err=%v", again, err)
	}

	// Batch 2 imports the starter for thCrossBatch -> backfills batch 1's standalone thread!
	batch2, err := d.CreateImportBatch(ctx, CreateImportBatchInput{
		Provider: "discord", Mode: "api_bot", Label: "Thread Backfill 2",
	})
	if err != nil {
		t.Fatal(err)
	}
	commit2, err := d.CommitImportChunk(ctx, batch2.ID, "discord", []ImportItemInput{
		{ExternalKey: "1200000000000000005", ChannelID: chMain.ID, Body: "Starter 5 in batch 2", OriginalTimestamp: ts, PreserveTimestamp: true},
	}, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	linked2, err := d.LinkImportedThreadParents(ctx, batch2.ID, "discord")
	if err != nil || linked2 != 1 {
		t.Fatalf("expected cross-batch starter backfill linked=1, got %d err=%v", linked2, err)
	}
	gotCross, err := d.GetThread(ctx, thCrossBatch.ID)
	if err != nil || gotCross.ParentItemID == nil || *gotCross.ParentItemID != commit2.ExternalToItemID["1200000000000000005"] {
		t.Fatalf("expected thCrossBatch linked to Starter 5, got %+v err=%v", gotCross, err)
	}
}

func TestRollbackPreservedThreadRecomputesActivityAndPartialFailureOrphans(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}

	// Part 1: Preserved thread recomputes last_activity_at after rolled-back imported items disappear.
	th, _, err := d.CreateThread(ctx, ch.ID, nil, "Native Thread", "", "owner")
	if err != nil {
		t.Fatal(err)
	}
	nativeReply, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: ch.ID,
		ThreadID:  &th.ID,
		Body:      "Earlier native reply",
	})
	if err != nil {
		t.Fatal(err)
	}
	nativeTime := time.Date(2024, 1, 1, 10, 0, 0, 0, time.UTC)
	if _, err := d.sql.ExecContext(ctx, `UPDATE items SET created_at = ? WHERE id = ?`, formatSortableTime(nativeTime), nativeReply.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := d.sql.ExecContext(ctx, `UPDATE threads SET created_at = ?, last_activity_at = ? WHERE id = ?`,
		formatSortableTime(nativeTime), formatSortableTime(nativeTime), th.ID); err != nil {
		t.Fatal(err)
	}

	bThread, err := d.CreateImportBatch(ctx, CreateImportBatchInput{
		Provider: "discord", Mode: "api_bot", Status: "completed", Label: "Thread Activity Rollback",
	})
	if err != nil {
		t.Fatal(err)
	}
	importedTime := time.Date(2025, 6, 1, 12, 0, 0, 0, time.UTC)
	if _, err := d.CommitImportChunk(ctx, bThread.ID, "discord", []ImportItemInput{
		{ExternalKey: "th-imp-1", ChannelID: ch.ID, ThreadID: &th.ID, Body: "Later imported reply", OriginalTimestamp: importedTime, PreserveTimestamp: true},
	}, "", "", ""); err != nil {
		t.Fatal(err)
	}
	beforeRB, err := d.GetThread(ctx, th.ID)
	if err != nil || !beforeRB.LastActivityAt.Equal(importedTime) {
		t.Fatalf("expected thread activity %v before rollback, got %+v err=%v", importedTime, beforeRB, err)
	}
	if _, err := d.RollbackImportBatch(ctx, bThread.ID); err != nil {
		t.Fatal(err)
	}
	afterRB, err := d.GetThread(ctx, th.ID)
	if err != nil || !afterRB.LastActivityAt.Equal(nativeTime) {
		t.Fatalf("expected preserved thread last_activity_at recomputed back to %v, got %+v err=%v", nativeTime, afterRB, err)
	}

	// Part 2: Partial rollback failure on chunk 2 MUST still return orphan blobs & derived paths from committed chunk 1,
	// and MUST NOT wipe d.ftsRows for uncommitted chunk 2 items.
	bPartial, err := d.CreateImportBatch(ctx, CreateImportBatchInput{
		Provider: "discord", Mode: "api_bot", Status: "completed", Label: "Partial Rollback Failure",
	})
	if err != nil {
		t.Fatal(err)
	}
	hashChunk1 := strings.Repeat("c", 64)
	hashChunk2 := strings.Repeat("d", 64)
	baseTS := time.Date(2022, 1, 1, 0, 0, 0, 0, time.UTC)
	items := make([]ImportItemInput, 0, 505)
	for i := 0; i < 505; i++ {
		item := ImportItemInput{
			ExternalKey:       fmt.Sprintf("part-%04d", i),
			ChannelID:         ch.ID,
			Body:              fmt.Sprintf("Partial item %d", i),
			OriginalTimestamp: baseTS.Add(time.Duration(i) * time.Second),
			PreserveTimestamp: true,
		}
		if i == 0 {
			item.Attachments = []ImportAttachmentInput{{
				Kind: "image", BlobHash: hashChunk1, Filename: "c1.png", SizeBytes: 100,
				ThumbPath: "/derived/chunk1.jpg",
			}}
		}
		if i == 504 {
			item.Attachments = []ImportAttachmentInput{{
				Kind: "image", BlobHash: hashChunk2, Filename: "c2.png", SizeBytes: 100,
				ThumbPath: "/derived/chunk2.jpg",
			}}
		}
		items = append(items, item)
	}
	res, err := d.CommitImportChunk(ctx, bPartial.ID, "discord", items, "", "", "")
	if err != nil {
		t.Fatal(err)
	}
	chunk2ItemID := res.ExternalToItemID["part-0504"]
	if chunk2ItemID == "" {
		t.Fatal("missing chunk 2 item ID")
	}

	// Inject a failure on deleting chunk 2's item so chunk 1 commits and chunk 2 fails & rolls back.
	if _, err := d.sql.ExecContext(ctx, fmt.Sprintf(`
		CREATE TEMP TRIGGER fail_chunk2_delete BEFORE DELETE ON items
		WHEN OLD.id = '%s'
		BEGIN
			SELECT RAISE(ABORT, 'simulated chunk 2 failure');
		END`, chunk2ItemID)); err != nil {
		t.Fatal(err)
	}

	partialRB, rbErr := d.RollbackImportBatch(ctx, bPartial.ID)
	if rbErr == nil || !strings.Contains(rbErr.Error(), "simulated chunk 2 failure") {
		t.Fatalf("expected simulated chunk 2 failure error, got %v", rbErr)
	}
	if partialRB.DeletedItems != 500 {
		t.Fatalf("expected 500 committed deletions from chunk 1, got %d", partialRB.DeletedItems)
	}
	if !slices.Contains(partialRB.OrphanBlobHashes, hashChunk1) {
		t.Fatalf("expected chunk 1 orphan hash returned on partial failure, got %+v", partialRB.OrphanBlobHashes)
	}
	if slices.Contains(partialRB.OrphanBlobHashes, hashChunk2) {
		t.Fatalf("chunk 2 rolled back so hashChunk2 must NOT be reported orphan yet: %+v", partialRB.OrphanBlobHashes)
	}
	if !slices.Contains(partialRB.DerivedPaths, "/derived/chunk1.jpg") || slices.Contains(partialRB.DerivedPaths, "/derived/chunk2.jpg") {
		t.Fatalf("expected only chunk 1 derived path on partial failure, got %+v", partialRB.DerivedPaths)
	}
	if len(partialRB.DeletedViews) != 1 || partialRB.DeletedViews[0].BlobHash != hashChunk1 || partialRB.DeletedViews[0].Filename != "c1.png" || partialRB.DeletedViews[0].ChannelSlug != ch.Slug {
		t.Fatalf("expected only committed chunk 1 view metadata on partial failure, got %+v", partialRB.DeletedViews)
	}
	d.writeMu.Lock()
	_, chunk2StillCached := d.ftsRows[chunk2ItemID]
	d.writeMu.Unlock()
	if !chunk2StillCached {
		t.Fatal("uncommitted chunk 2 item was evicted from d.ftsRows despite tx rollback")
	}

	// Drop the trigger and retry rollback -> cleanly finishes remaining 5 items and returns hashChunk2!
	if _, err := d.sql.ExecContext(ctx, `DROP TRIGGER fail_chunk2_delete`); err != nil {
		t.Fatal(err)
	}
	retryRB, err := d.RollbackImportBatch(ctx, bPartial.ID)
	if err != nil {
		t.Fatalf("retry RollbackImportBatch: %v", err)
	}
	if retryRB.DeletedItems != 5 {
		t.Fatalf("expected remaining 5 items deleted on retry, got %d", retryRB.DeletedItems)
	}
	if !slices.Contains(retryRB.OrphanBlobHashes, hashChunk2) {
		t.Fatalf("expected hashChunk2 orphaned on retry, got %+v", retryRB.OrphanBlobHashes)
	}
	if len(retryRB.DeletedViews) != 1 || retryRB.DeletedViews[0].BlobHash != hashChunk2 || retryRB.DeletedViews[0].Filename != "c2.png" {
		t.Fatalf("expected chunk 2 view metadata on retry rollback, got %+v", retryRB.DeletedViews)
	}
}

func TestEnsureImportedChannelDuplicateNamesAndNonASCIISlugs(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)

	// Pre-create user channels named "channel" and "imported" to prove non-ASCII/punctuation
	// fallbacks NEVER merge into them under ReuseBySlug=true.
	existingChannel, _, err := d.CreateChannel(ctx, CreateChannelInput{Name: "channel"}, "owner")
	if err != nil {
		t.Fatal(err)
	}
	existingImported, _, err := d.CreateChannel(ctx, CreateChannelInput{Name: "imported"}, "owner")
	if err != nil {
		t.Fatal(err)
	}

	batch, err := d.CreateImportBatch(ctx, CreateImportBatchInput{
		Provider: "discord", Mode: "api_bot", Label: "Mirror Dups & Non-ASCII",
	})
	if err != nil {
		t.Fatal(err)
	}

	catA, _, err := d.EnsureImportedCategory(ctx, EnsureCategoryInput{
		BatchID: batch.ID, Provider: "discord", ExternalKey: "cat-a", Name: "Cat A",
	})
	if err != nil {
		t.Fatal(err)
	}
	catB, _, err := d.EnsureImportedCategory(ctx, EnsureCategoryInput{
		BatchID: batch.ID, Provider: "discord", ExternalKey: "cat-b", Name: "Cat B",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Duplicate ASCII names across two categories in the same batch (Mirror mode: ReuseBySlug=true):
	// First #general reuses existing default #general; second #general MUST NOT merge into it!
	defaultGeneral, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	chGenA, createdA, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{
		BatchID: batch.ID, Provider: "discord", ExternalKey: "111", Name: "general",
		CategoryID: &catA.ID, ReuseBySlug: true,
	})
	if err != nil || createdA || chGenA.ID != defaultGeneral.ID || chGenA.Slug != "general" {
		t.Fatalf("expected Cat A #general to reuse existing general, got %+v created=%v err=%v", chGenA, createdA, err)
	}
	chGenB, createdB, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{
		BatchID: batch.ID, Provider: "discord", ExternalKey: "222", Name: "general",
		CategoryID: &catB.ID, ReuseBySlug: true,
	})
	if err != nil || !createdB || chGenB.ID == chGenA.ID || chGenB.Slug != "general-2" || chGenB.CategoryID == nil || *chGenB.CategoryID != catB.ID {
		t.Fatalf("expected Cat B #general to create distinct general-2 under Cat B, got %+v created=%v err=%v", chGenB, createdB, err)
	}

	// Duplicate brand-new ASCII names across two categories in the same batch:
	// Cat A #releases creates #releases; Cat B #releases MUST create #releases-2!
	chRelA, createdRelA, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{
		BatchID: batch.ID, Provider: "discord", ExternalKey: "333", Name: "releases",
		CategoryID: &catA.ID, ReuseBySlug: true,
	})
	if err != nil || !createdRelA || chRelA.Slug != "releases" {
		t.Fatalf("expected Cat A #releases created, got %+v created=%v err=%v", chRelA, createdRelA, err)
	}
	chRelB, createdRelB, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{
		BatchID: batch.ID, Provider: "discord", ExternalKey: "444", Name: "releases",
		CategoryID: &catB.ID, ReuseBySlug: true,
	})
	if err != nil || !createdRelB || chRelB.ID == chRelA.ID || chRelB.Slug != "releases-2" {
		t.Fatalf("expected Cat B #releases to create distinct releases-2, got %+v created=%v err=%v", chRelB, createdRelB, err)
	}

	// Emoji-prefixed ASCII name keeps its real ASCII slug ("🎨-inspo" -> "inspo").
	defaultInspo, err := d.GetChannel(ctx, "inspo")
	if err != nil {
		t.Fatal(err)
	}
	chEmojiASCII, createdEmojiASCII, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{
		BatchID: batch.ID, Provider: "discord", ExternalKey: "555", Name: "🎨-inspo", ReuseBySlug: true,
	})
	if err != nil || createdEmojiASCII || chEmojiASCII.ID != defaultInspo.ID {
		t.Fatalf("expected 🎨-inspo to resolve to inspo, got %+v created=%v err=%v", chEmojiASCII, createdEmojiASCII, err)
	}

	// Pure CJK, emoji-only, and punctuation-only channel names MUST create distinct non-'_' channels
	// and NEVER collapse into each other or pre-existing #channel / #imported!
	nonASCII := []struct {
		key, name string
	}{
		{"cjk-1", "音楽"},
		{"cjk-2", "写真"},
		{"emoji-only", "🎨"},
		{"dashes", "---"},
		{"underscores", "___"},
		{"single-underscore", "_"},
	}
	seenIDs := map[string]bool{
		existingChannel.ID:  true,
		existingImported.ID: true,
	}
	seenSlugs := map[string]bool{"_": true, "channel": true, "imported": true}
	for _, tc := range nonASCII {
		ch, created, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{
			BatchID: batch.ID, Provider: "discord", ExternalKey: tc.key, Name: tc.name,
			PreferredSlug: tc.name, ReuseBySlug: true,
		})
		if err != nil {
			t.Fatalf("%s (%q): unexpected err: %v", tc.key, tc.name, err)
		}
		if !created {
			t.Fatalf("%s (%q): expected created_new=true, reused %+v", tc.key, tc.name, ch)
		}
		if seenIDs[ch.ID] {
			t.Fatalf("%s (%q): collided with existing channel ID %s", tc.key, tc.name, ch.ID)
		}
		if seenSlugs[ch.Slug] || ch.Slug == "_" || !channelSlugRegex.MatchString(ch.Slug) {
			t.Fatalf("%s (%q): invalid or colliding slug %q", tc.key, tc.name, ch.Slug)
		}
		seenIDs[ch.ID] = true
		seenSlugs[ch.Slug] = true
	}

	// Re-importing the same external keys in a subsequent batch still maps idempotently to the same channels.
	batch2, err := d.CreateImportBatch(ctx, CreateImportBatchInput{
		Provider: "discord", Mode: "api_bot", Label: "Second Batch Idempotent",
	})
	if err != nil {
		t.Fatal(err)
	}
	chGenBAgain, createdAgain, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{
		BatchID: batch2.ID, Provider: "discord", ExternalKey: "222", Name: "general", ReuseBySlug: true,
	})
	if err != nil || createdAgain || chGenBAgain.ID != chGenB.ID {
		t.Fatalf("expected idempotent cross-batch lookup for 222 -> %s, got %+v created=%v err=%v", chGenB.ID, chGenBAgain, createdAgain, err)
	}
}

func TestChannelMergeAndImportRollback(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)

	// Subtest A: Merge two batch-created channels into a brand-new user channel, then rollback batch.
	bA, err := d.CreateImportBatch(ctx, CreateImportBatchInput{
		Provider: "discord", Mode: "api_bot", Status: "completed", Label: "Merge A",
	})
	if err != nil {
		t.Fatal(err)
	}
	ch1, _, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{
		BatchID: bA.ID, Provider: "discord", ExternalKey: "m-ch-1", Name: "merge-inspo",
	})
	if err != nil {
		t.Fatal(err)
	}
	ch2, _, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{
		BatchID: bA.ID, Provider: "discord", ExternalKey: "m-ch-2", Name: "merge-refs",
	})
	if err != nil {
		t.Fatal(err)
	}
	th1, _, err := d.EnsureImportedThread(ctx, EnsureThreadInput{
		BatchID: bA.ID, Provider: "discord", ExternalKey: "m-th-1", ChannelID: ch1.ID, Title: "Merged Thread",
	})
	if err != nil {
		t.Fatal(err)
	}
	ts := time.Date(2024, 4, 1, 12, 0, 0, 0, time.UTC)
	if _, err := d.CommitImportChunk(ctx, bA.ID, "discord", []ImportItemInput{
		{ExternalKey: "m-1", ChannelID: ch1.ID, ThreadID: &th1.ID, Body: "From merge-inspo", OriginalTimestamp: ts, PreserveTimestamp: true},
		{ExternalKey: "m-2", ChannelID: ch2.ID, Body: "From merge-refs", OriginalTimestamp: ts.Add(time.Second), PreserveTimestamp: true},
	}, "", "", ""); err != nil {
		t.Fatal(err)
	}

	mergedA, _, _, err := d.MergeChannels(ctx, MergeChannelsInput{
		SourceChannelIDs: []string{ch1.ID, ch2.ID},
		Name:             "merged-stash",
	}, "owner")
	if err != nil {
		t.Fatalf("MergeChannels A: %v", err)
	}

	rbA, err := d.RollbackImportBatch(ctx, bA.ID)
	if err != nil {
		t.Fatalf("RollbackImportBatch after merge A: %v", err)
	}
	if rbA.DeletedItems != 2 {
		t.Fatalf("expected 2 merged imported items deleted, got %d", rbA.DeletedItems)
	}
	if !slices.Contains(rbA.RemovedThreadIDs, th1.ID) {
		t.Fatalf("expected reparented empty batch thread removed, got %+v", rbA.RemovedThreadIDs)
	}
	// Brand-new user-merged target channel remains intact with 0 items and zero FTS corruption.
	if gotTarget, err := d.GetChannel(ctx, mergedA.TargetChannel.ID); err != nil || gotTarget.ItemCount != 0 {
		t.Fatalf("expected merged-stash empty & intact, got %+v err=%v", gotTarget, err)
	}

	// Subtest B: Merge a batch-created channel and a native channel (with a native post) reusing the batch channel's name/ID.
	bB, err := d.CreateImportBatch(ctx, CreateImportBatchInput{
		Provider: "discord", Mode: "api_bot", Status: "completed", Label: "Merge B",
	})
	if err != nil {
		t.Fatal(err)
	}
	chImp, _, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{
		BatchID: bB.ID, Provider: "discord", ExternalKey: "mb-ch-imp", Name: "imported-hub",
	})
	if err != nil {
		t.Fatal(err)
	}
	chNative, _, err := d.CreateChannel(ctx, CreateChannelInput{Name: "native-stash"}, "owner")
	if err != nil {
		t.Fatal(err)
	}
	nativeItem, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: chNative.ID, Body: "Native item survives merge+rollback"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.CommitImportChunk(ctx, bB.ID, "discord", []ImportItemInput{
		{ExternalKey: "mb-1", ChannelID: chImp.ID, Body: "Imported item removed by rollback", OriginalTimestamp: ts, PreserveTimestamp: true},
	}, "", "", ""); err != nil {
		t.Fatal(err)
	}

	mergedB, _, _, err := d.MergeChannels(ctx, MergeChannelsInput{
		SourceChannelIDs: []string{chImp.ID, chNative.ID},
		Name:             chImp.Name, // reuses chImp.ID as merge target
	}, "owner")
	if err != nil {
		t.Fatalf("MergeChannels B: %v", err)
	}
	if mergedB.TargetChannel.ID != chImp.ID {
		t.Fatalf("expected merge target to reuse chImp.ID=%s, got %s", chImp.ID, mergedB.TargetChannel.ID)
	}

	rbB, err := d.RollbackImportBatch(ctx, bB.ID)
	if err != nil {
		t.Fatalf("RollbackImportBatch after merge B: %v", err)
	}
	if rbB.DeletedItems != 1 {
		t.Fatalf("expected 1 imported item deleted, got %d", rbB.DeletedItems)
	}
	if slices.Contains(rbB.RemovedChannelIDs, chImp.ID) {
		t.Fatalf("chImp received a merged native item and must NOT be removed: %+v", rbB)
	}
	if len(rbB.PreservedChannels) != 1 || rbB.PreservedChannels[0].ID != chImp.ID {
		t.Fatalf("expected chImp in PreservedChannels, got %+v", rbB.PreservedChannels)
	}
	if gotNative, err := d.GetItem(ctx, nativeItem.ID); err != nil || gotNative.ChannelID != chImp.ID {
		t.Fatalf("native item lost or corrupted after merge+rollback: %+v err=%v", gotNative, err)
	}
}

func TestSoftDeleteTrashReImportAndRollback(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}

	batch, err := d.CreateImportBatch(ctx, CreateImportBatchInput{
		Provider: "discord", Mode: "archive_json", Status: "completed", Label: "Trash Interaction",
	})
	if err != nil {
		t.Fatal(err)
	}
	baseTS := time.Date(2024, 9, 1, 10, 0, 0, 0, time.UTC)
	items := make([]ImportItemInput, 20)
	for i := 0; i < 20; i++ {
		items[i] = ImportItemInput{
			ExternalKey:       fmt.Sprintf("tr-%02d", i),
			ChannelID:         ch.ID,
			Body:              fmt.Sprintf("Trash test msg %d", i),
			OriginalTimestamp: baseTS.Add(time.Duration(i) * time.Second),
			PreserveTimestamp: true,
		}
	}
	res1, err := d.CommitImportChunk(ctx, batch.ID, "discord", items, "", "", "")
	if err != nil || res1.ImportedCount != 20 {
		t.Fatalf("initial commit: %+v err=%v", res1, err)
	}

	// Soft-delete 5 items into Recently Deleted.
	for i := 0; i < 5; i++ {
		id := res1.ExternalToItemID[fmt.Sprintf("tr-%02d", i)]
		if _, err := d.SoftDeleteItem(ctx, id, "owner"); err != nil {
			t.Fatal(err)
		}
	}

	// Re-running import MUST NOT duplicate the 5 trashed items or the 15 live items.
	resDup, err := d.CommitImportChunk(ctx, batch.ID, "discord", items, "", "", "")
	if err != nil || resDup.ImportedCount != 0 || resDup.SkippedCount != 20 {
		t.Fatalf("expected 0 imported / 20 skipped with 5 trashed, got %+v err=%v", resDup, err)
	}

	// Permanently purge 1 of the 5 trashed items -> re-import imports ONLY that 1 purged item!
	purgedID := res1.ExternalToItemID["tr-00"]
	if _, err := d.PurgeTrash(ctx, "item", purgedID); err != nil {
		t.Fatal(err)
	}
	resReimport1, err := d.CommitImportChunk(ctx, batch.ID, "discord", items, "", "", "")
	if err != nil || resReimport1.ImportedCount != 1 || resReimport1.SkippedCount != 19 {
		t.Fatalf("expected only the 1 purged item re-imported, got %+v err=%v", resReimport1, err)
	}

	// Now 4 batch items remain in Trash (tr-01..tr-04) and 16 are live (new tr-00 + tr-05..tr-19).
	// Rollback MUST delete ALL 20 items (live + trashed), leave Trash empty, and emit 16 tombstones for the 16 live items!
	seqBeforeRB, err := d.LatestSeq(ctx)
	if err != nil {
		t.Fatal(err)
	}
	rb, err := d.RollbackImportBatch(ctx, batch.ID)
	if err != nil {
		t.Fatalf("RollbackImportBatch with trashed items: %v", err)
	}
	if rb.DeletedItems != 20 {
		t.Fatalf("expected all 20 items (16 live + 4 trashed) deleted by rollback, got %d", rb.DeletedItems)
	}
	trashEntries, trashCount, err := d.ListTrash(ctx, nil, false)
	if err != nil || trashCount != 0 || len(trashEntries) != 0 {
		t.Fatalf("expected 0 items left in Trash after rollback, got %d (%+v) err=%v", trashCount, trashEntries, err)
	}
	var remainingRecs, remainingItems int
	_ = d.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM import_records WHERE batch_id = ?`, batch.ID).Scan(&remainingRecs)
	_ = d.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM items`).Scan(&remainingItems)
	if remainingRecs != 0 || remainingItems != 0 {
		t.Fatalf("expected 0 import_records and 0 items left, got recs=%d items=%d", remainingRecs, remainingItems)
	}
	_, syncedDel, _, err := d.ListItemsSince(ctx, seqBeforeRB, 100)
	if err != nil || len(syncedDel) != 16 {
		t.Fatalf("expected 16 new item.deleted tombstones for live items (4 trashed already had tombstones), got %d err=%v", len(syncedDel), err)
	}
}

func TestRollbackDeletedViewsSharedBlobAndMergedChannel(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)

	sharedHash := strings.Repeat("e", 64)
	ts := time.Date(2025, 4, 1, 12, 0, 0, 0, time.UTC)

	// Batch Keep holds shared.png in #keep-shared (NOT rolled back).
	bKeep, err := d.CreateImportBatch(ctx, CreateImportBatchInput{
		Provider: "discord", Mode: "archive_json", Status: "completed", Label: "Keep Shared",
	})
	if err != nil {
		t.Fatal(err)
	}
	chKeep, _, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{
		BatchID: bKeep.ID, Provider: "discord", ExternalKey: "keep-ch", Name: "keep-shared",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.CommitImportChunk(ctx, bKeep.ID, "discord", []ImportItemInput{
		{
			ExternalKey: "keep-shared-1", ChannelID: chKeep.ID, Body: "Kept shared blob",
			OriginalTimestamp: ts, PreserveTimestamp: true,
			Attachments: []ImportAttachmentInput{{
				Kind: "image", StorageMode: "managed", BlobHash: sharedHash, Filename: "shared.png", SizeBytes: 2048,
			}},
		},
	}, "", "", ""); err != nil {
		t.Fatal(err)
	}

	// Batch 2 imports identical shared.png into #discord-solo, then merges #discord-solo + #user-notes -> #combined-solo.
	b2, err := d.CreateImportBatch(ctx, CreateImportBatchInput{
		Provider: "discord", Mode: "archive_json", Status: "completed", Label: "Rollback Shared",
	})
	if err != nil {
		t.Fatal(err)
	}
	chSolo, _, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{
		BatchID: b2.ID, Provider: "discord", ExternalKey: "solo-ch", Name: "discord-solo",
	})
	if err != nil {
		t.Fatal(err)
	}
	chUser, _, err := d.CreateChannel(ctx, CreateChannelInput{Name: "user-notes"}, "owner")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.CommitImportChunk(ctx, b2.ID, "discord", []ImportItemInput{
		{
			ExternalKey: "solo-shared-1", ChannelID: chSolo.ID, Body: "Shared blob to roll back",
			OriginalTimestamp: ts, PreserveTimestamp: true,
			Attachments: []ImportAttachmentInput{{
				Kind: "image", StorageMode: "managed", BlobHash: sharedHash, Filename: "shared.png", SizeBytes: 2048,
			}},
		},
	}, "", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, _, _, err := d.MergeChannels(ctx, MergeChannelsInput{
		SourceChannelIDs: []string{chSolo.ID, chUser.ID},
		Name:             "combined-solo",
	}, "owner"); err != nil {
		t.Fatal(err)
	}

	rb, err := d.RollbackImportBatch(ctx, b2.ID)
	if err != nil {
		t.Fatalf("RollbackImportBatch: %v", err)
	}
	if slices.Contains(rb.OrphanBlobHashes, sharedHash) {
		t.Fatalf("sharedHash is still referenced by bKeep and must not be an orphan: %+v", rb.OrphanBlobHashes)
	}
	if len(rb.DeletedViews) != 1 {
		t.Fatalf("expected 1 DeletedViews entry for rolled-back shared attachment, got %+v", rb.DeletedViews)
	}
	v := rb.DeletedViews[0]
	if v.ChannelSlug != "combined-solo" || v.BlobHash != sharedHash || v.Filename != "shared.png" || v.StorageMode != "managed" || !v.CreatedAt.Equal(ts) || !v.AttachedAt.Equal(ts) || v.ID == "" {
		t.Fatalf("unexpected DeletedViews entry: %+v", v)
	}
	// ListLiveViewsForHashes must report ONLY the surviving #keep-shared view!
	live, err := d.ListLiveViewsForHashes(ctx, []string{sharedHash})
	if err != nil || len(live) != 1 || live[0].ChannelSlug != "keep-shared" {
		t.Fatalf("expected only keep-shared surviving view, got %+v err=%v", live, err)
	}
}

func TestImportDeletedCategoryAndMidRunDeletedChannelOrThread(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)

	batch, err := d.CreateImportBatch(ctx, CreateImportBatchInput{
		Provider: "discord", Mode: "api_bot", Status: "running", Label: "Deleted Targets",
	})
	if err != nil {
		t.Fatal(err)
	}

	// Repro A: Target category deleted before EnsureImportedChannel -> clears CategoryID cleanly (no FK 787).
	cat, err := d.CreateCategory(ctx, "Vanishing Category", 0)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteCategory(ctx, cat.ID); err != nil {
		t.Fatal(err)
	}
	chCreated, created, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{
		BatchID: batch.ID, Provider: "discord", ExternalKey: "ch-no-cat",
		Name: "survives-cat-delete", CategoryID: &cat.ID,
	})
	if err != nil || !created || chCreated.CategoryID != nil {
		t.Fatalf("expected channel created with nil CategoryID after deleted category, got %+v created=%v err=%v", chCreated, created, err)
	}

	// Repro B1: Target channel deleted mid-run -> CommitImportChunk returns wrapped ErrNotFound (not raw FK 787).
	chTarget, _, err := d.CreateChannel(ctx, CreateChannelInput{Name: "midrun-gone"}, "owner")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.DeleteChannel(ctx, chTarget.ID, "owner"); err != nil {
		t.Fatal(err)
	}
	ts := time.Date(2025, 5, 1, 10, 0, 0, 0, time.UTC)
	_, err = d.CommitImportChunk(ctx, batch.ID, "discord", []ImportItemInput{
		{ExternalKey: "gone-ch-1", ChannelID: chTarget.ID, Body: "Into deleted channel", OriginalTimestamp: ts, PreserveTimestamp: true},
	}, "", "", "")
	if !errors.Is(err, ErrNotFound) || strings.Contains(err.Error(), "FOREIGN KEY") {
		t.Fatalf("expected wrapped ErrNotFound for deleted channel, got: %v", err)
	}

	// Repro B2: Target thread deleted mid-run -> CommitImportChunk returns wrapped ErrNotFound (not raw FK 787).
	thTarget, _, err := d.CreateThread(ctx, chCreated.ID, nil, "Vanishing Thread", "", "owner")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.DeleteThread(ctx, thTarget.ID, "owner"); err != nil {
		t.Fatal(err)
	}
	_, err = d.CommitImportChunk(ctx, batch.ID, "discord", []ImportItemInput{
		{ExternalKey: "gone-th-1", ChannelID: chCreated.ID, ThreadID: &thTarget.ID, Body: "Into deleted thread", OriginalTimestamp: ts, PreserveTimestamp: true},
	}, "", "", "")
	if !errors.Is(err, ErrNotFound) || strings.Contains(err.Error(), "FOREIGN KEY") {
		t.Fatalf("expected wrapped ErrNotFound for deleted thread, got: %v", err)
	}

	// Repro B3: Same-chunk thread channel mismatch MUST NOT reuse verifiedThreads across channels.
	chOther, _, err := d.CreateChannel(ctx, CreateChannelInput{Name: "other-thread-dest"}, "owner")
	if err != nil {
		t.Fatal(err)
	}
	thLive, _, err := d.CreateThread(ctx, chCreated.ID, nil, "Live Thread", "", "owner")
	if err != nil {
		t.Fatal(err)
	}
	_, err = d.CommitImportChunk(ctx, batch.ID, "discord", []ImportItemInput{
		{ExternalKey: "ok-th-1", ChannelID: chCreated.ID, ThreadID: &thLive.ID, Body: "Valid channel+thread", OriginalTimestamp: ts, PreserveTimestamp: true},
		{ExternalKey: "bad-th-2", ChannelID: chOther.ID, ThreadID: &thLive.ID, Body: "Mismatched channel+thread", OriginalTimestamp: ts.Add(time.Second), PreserveTimestamp: true},
	}, "", "", "")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected wrapped ErrNotFound for same-chunk mismatched (channel, thread), got: %v", err)
	}
}

func TestOverlappingBatchRollbackCommutativeContainerCleanup(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	baseTS := time.Date(2025, 3, 1, 12, 0, 0, 0, time.UTC)

	// Subtest A: 3 overlapping batches (B1 -> B2 -> B3) sharing one created_new=1 category, channel, and thread.
	// Rolling back B1 then B2 then B3 MUST transfer ownership cleanly and delete all 3 containers on B3 rollback.
	b1, err := d.CreateImportBatch(ctx, CreateImportBatchInput{Provider: "discord", Mode: "api_bot", Status: "completed", Label: "Overlap B1"})
	if err != nil {
		t.Fatal(err)
	}
	b2, err := d.CreateImportBatch(ctx, CreateImportBatchInput{Provider: "discord", Mode: "api_bot", Status: "completed", Label: "Overlap B2"})
	if err != nil {
		t.Fatal(err)
	}
	b3, err := d.CreateImportBatch(ctx, CreateImportBatchInput{Provider: "discord", Mode: "api_bot", Status: "completed", Label: "Overlap B3"})
	if err != nil {
		t.Fatal(err)
	}

	cat, _, err := d.EnsureImportedCategory(ctx, EnsureCategoryInput{
		BatchID: b1.ID, Provider: "discord", ExternalKey: "ov-cat", Name: "Overlap Cat",
	})
	if err != nil {
		t.Fatal(err)
	}
	ch, _, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{
		BatchID: b1.ID, Provider: "discord", ExternalKey: "ov-ch", Name: "overlap-inspo", CategoryID: &cat.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	th, _, err := d.EnsureImportedThread(ctx, EnsureThreadInput{
		BatchID: b1.ID, Provider: "discord", ExternalKey: "ov-th", ChannelID: ch.ID, Title: "Overlap Thread",
	})
	if err != nil {
		t.Fatal(err)
	}

	// B1 imports msgs 1..10 (msgs 1..5 in th, 6..10 top-level).
	var b1Items []ImportItemInput
	for i := 1; i <= 10; i++ {
		var tid *string
		if i <= 5 {
			tid = &th.ID
		}
		b1Items = append(b1Items, ImportItemInput{
			ExternalKey: fmt.Sprintf("ov-%03d", i), ChannelID: ch.ID, ThreadID: tid,
			Body: fmt.Sprintf("msg %d", i), OriginalTimestamp: baseTS.Add(time.Duration(i) * time.Second), PreserveTimestamp: true,
		})
	}
	if _, err := d.CommitImportChunk(ctx, b1.ID, "discord", b1Items, "", "", ""); err != nil {
		t.Fatal(err)
	}

	// B2 overlaps msgs 6..15 (6..10 dupes, 11..15 committed under B2, with 11..12 inside th).
	// Also calls EnsureImported* which idempotently reuses existing B1 containers.
	if _, created, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{BatchID: b2.ID, Provider: "discord", ExternalKey: "ov-ch", Name: "overlap-inspo", ReuseBySlug: true}); err != nil || created {
		t.Fatalf("expected B2 reuse of ch, created=%v err=%v", created, err)
	}
	var b2Items []ImportItemInput
	for i := 6; i <= 15; i++ {
		var tid *string
		if i >= 11 && i <= 12 {
			tid = &th.ID
		}
		b2Items = append(b2Items, ImportItemInput{
			ExternalKey: fmt.Sprintf("ov-%03d", i), ChannelID: ch.ID, ThreadID: tid,
			Body: fmt.Sprintf("msg %d", i), OriginalTimestamp: baseTS.Add(time.Duration(i) * time.Second), PreserveTimestamp: true,
		})
	}
	if res2, err := d.CommitImportChunk(ctx, b2.ID, "discord", b2Items, "", "", ""); err != nil || res2.ImportedCount != 5 || res2.SkippedCount != 5 {
		t.Fatalf("B2 commit: %+v err=%v", res2, err)
	}

	// B3 adds msgs 16..18 (16 inside th, 17..18 top-level).
	b3Items := []ImportItemInput{
		{ExternalKey: "ov-016", ChannelID: ch.ID, ThreadID: &th.ID, Body: "msg 16", OriginalTimestamp: baseTS.Add(16 * time.Second), PreserveTimestamp: true},
		{ExternalKey: "ov-017", ChannelID: ch.ID, Body: "msg 17", OriginalTimestamp: baseTS.Add(17 * time.Second), PreserveTimestamp: true},
		{ExternalKey: "ov-018", ChannelID: ch.ID, Body: "msg 18", OriginalTimestamp: baseTS.Add(18 * time.Second), PreserveTimestamp: true},
	}
	if res3, err := d.CommitImportChunk(ctx, b3.ID, "discord", b3Items, "", "", ""); err != nil || res3.ImportedCount != 3 {
		t.Fatalf("B3 commit: %+v err=%v", res3, err)
	}

	// Rollback B1: deletes 10 items; preserves th, ch, cat because B2+B3 own items inside them.
	rb1, err := d.RollbackImportBatch(ctx, b1.ID)
	if err != nil {
		t.Fatalf("Rollback B1: %v", err)
	}
	if rb1.DeletedItems != 10 || len(rb1.RemovedThreadIDs) != 0 || len(rb1.RemovedChannelIDs) != 0 || len(rb1.RemovedCategoryIDs) != 0 {
		t.Fatalf("unexpected B1 rollback: %+v", rb1)
	}
	if len(rb1.PreservedChannels) != 1 || rb1.PreservedChannels[0].ID != ch.ID {
		t.Fatalf("expected ch preserved on B1 rollback, got %+v", rb1.PreservedChannels)
	}

	// Rollback B2: deletes 5 items; preserves th, ch, cat because B3 still owns items inside them.
	rb2, err := d.RollbackImportBatch(ctx, b2.ID)
	if err != nil {
		t.Fatalf("Rollback B2: %v", err)
	}
	if rb2.DeletedItems != 5 || len(rb2.RemovedThreadIDs) != 0 || len(rb2.RemovedChannelIDs) != 0 || len(rb2.RemovedCategoryIDs) != 0 {
		t.Fatalf("unexpected B2 rollback: %+v", rb2)
	}

	// Rollback B3: deletes final 3 items AND cleans up now-empty th, ch, cat!
	rb3, err := d.RollbackImportBatch(ctx, b3.ID)
	if err != nil {
		t.Fatalf("Rollback B3: %v", err)
	}
	if rb3.DeletedItems != 3 {
		t.Fatalf("expected 3 items deleted in B3 rollback, got %d", rb3.DeletedItems)
	}
	if !slices.Equal(rb3.RemovedThreadIDs, []string{th.ID}) || !slices.Equal(rb3.RemovedChannelIDs, []string{ch.ID}) || !slices.Equal(rb3.RemovedCategoryIDs, []string{cat.ID}) {
		t.Fatalf("expected th, ch, cat cleanly removed on final overlapping batch rollback, got %+v", rb3)
	}
	if _, err := d.GetChannel(ctx, ch.ID); err != ErrNotFound {
		t.Fatalf("expected overlap-inspo channel deleted, got err=%v", err)
	}

	// Subtest B: Overlapping batches PLUS a manual user post -> rolling back B1 then B2 MUST preserve channel & category forever!
	u1, err := d.CreateImportBatch(ctx, CreateImportBatchInput{Provider: "discord", Mode: "api_bot", Status: "completed", Label: "UserTouched B1"})
	if err != nil {
		t.Fatal(err)
	}
	u2, err := d.CreateImportBatch(ctx, CreateImportBatchInput{Provider: "discord", Mode: "api_bot", Status: "completed", Label: "UserTouched B2"})
	if err != nil {
		t.Fatal(err)
	}
	uCat, _, err := d.EnsureImportedCategory(ctx, EnsureCategoryInput{BatchID: u1.ID, Provider: "discord", ExternalKey: "u-cat", Name: "User Touched Cat"})
	if err != nil {
		t.Fatal(err)
	}
	uCh, _, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{BatchID: u1.ID, Provider: "discord", ExternalKey: "u-ch", Name: "user-touched-ch", CategoryID: &uCat.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.CommitImportChunk(ctx, u1.ID, "discord", []ImportItemInput{
		{ExternalKey: "ut-1", ChannelID: uCh.ID, Body: "u1 msg", OriginalTimestamp: baseTS, PreserveTimestamp: true},
	}, "", "", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := d.CommitImportChunk(ctx, u2.ID, "discord", []ImportItemInput{
		{ExternalKey: "ut-2", ChannelID: uCh.ID, Body: "u2 msg", OriginalTimestamp: baseTS.Add(time.Second), PreserveTimestamp: true},
	}, "", "", ""); err != nil {
		t.Fatal(err)
	}
	manualPost, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: uCh.ID, Body: "User manual post"})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := d.RollbackImportBatch(ctx, u1.ID); err != nil {
		t.Fatal(err)
	}
	rbU2, err := d.RollbackImportBatch(ctx, u2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rbU2.RemovedChannelIDs) != 0 || len(rbU2.RemovedCategoryIDs) != 0 {
		t.Fatalf("user-touched channel/category must never be deleted: %+v", rbU2)
	}
	if got, err := d.GetItem(ctx, manualPost.ID); err != nil || got.Body != "User manual post" {
		t.Fatalf("manual post must survive overlapping batch rollbacks: %+v err=%v", got, err)
	}
	if _, err := d.GetChannel(ctx, uCh.ID); err != nil {
		t.Fatalf("user-touched channel must survive: %v", err)
	}
}

func TestEnsureImportedThreadCrossChannelIsolationAndParentBackfill(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	chA, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	chB, err := d.GetChannel(ctx, "notes")
	if err != nil {
		t.Fatal(err)
	}
	b1, err := d.CreateImportBatch(ctx, CreateImportBatchInput{Provider: "discord", Mode: "api_bot", Label: "Thread Ch A"})
	if err != nil {
		t.Fatal(err)
	}
	b2, err := d.CreateImportBatch(ctx, CreateImportBatchInput{Provider: "discord", Mode: "api_bot", Label: "Thread Ch B"})
	if err != nil {
		t.Fatal(err)
	}
	ts := time.Date(2025, 2, 1, 12, 0, 0, 0, time.UTC)

	tA, createdA, err := d.EnsureImportedThread(ctx, EnsureThreadInput{
		BatchID: b1.ID, Provider: "discord", ExternalKey: "9001", ChannelID: chA.ID, Title: "Topic 9001", CreatedAt: ts,
	})
	if err != nil || !createdA || tA.ChannelID != chA.ID {
		t.Fatalf("expected thread in chA, got %+v created=%v err=%v", tA, createdA, err)
	}

	// Importing the same Discord thread into chB MUST create a distinct thread in chB (never cross-link to chA!).
	tB, createdB, err := d.EnsureImportedThread(ctx, EnsureThreadInput{
		BatchID: b2.ID, Provider: "discord", ExternalKey: "9001", ChannelID: chB.ID, Title: "Topic 9001", CreatedAt: ts,
	})
	if err != nil || !createdB || tB.ID == tA.ID || tB.ChannelID != chB.ID {
		t.Fatalf("expected distinct thread in chB, got %+v created=%v err=%v", tB, createdB, err)
	}

	// Repeated call in chB MUST idempotently return tB.
	tBAgain, createdAgain, err := d.EnsureImportedThread(ctx, EnsureThreadInput{
		BatchID: b2.ID, Provider: "discord", ExternalKey: "9001", ChannelID: chB.ID, Title: "Topic 9001", CreatedAt: ts,
	})
	if err != nil || createdAgain || tBAgain.ID != tB.ID {
		t.Fatalf("expected idempotent chB thread lookup, got %+v created=%v err=%v", tBAgain, createdAgain, err)
	}

	// Commit starter + reply in chB under b2 (skip_duplicates=false style key b2.ID+":9001") and backfill parent.
	resB, err := d.CommitImportChunk(ctx, b2.ID, "discord", []ImportItemInput{
		{ExternalKey: b2.ID + ":9001", ChannelID: chB.ID, Body: "Starter in chB", OriginalTimestamp: ts, PreserveTimestamp: true},
		{ExternalKey: b2.ID + ":9002", ChannelID: chB.ID, ThreadID: &tB.ID, Body: "Reply in chB", OriginalTimestamp: ts.Add(time.Second), PreserveTimestamp: true},
	}, "", "", "")
	if err != nil {
		t.Fatal(err)
	}

	linked, err := d.LinkImportedThreadParents(ctx, b2.ID, "discord")
	if err != nil || linked != 1 {
		t.Fatalf("expected LinkImportedThreadParents to link channel-scoped tB (linked=1), got %d err=%v", linked, err)
	}
	gotB, err := d.GetThread(ctx, tB.ID)
	if err != nil || gotB.ParentItemID == nil || *gotB.ParentItemID != resB.ExternalToItemID[b2.ID+":9001"] {
		t.Fatalf("expected tB linked to chB starter, got %+v err=%v", gotB, err)
	}
	gotA, err := d.GetThread(ctx, tA.ID)
	if err != nil || gotA.ParentItemID != nil {
		t.Fatalf("expected tA untouched in chA, got %+v err=%v", gotA, err)
	}

	// Rolling back b1 (deleting plain "9001") MUST NOT break idempotent lookup of channel-scoped chB:9001!
	if _, err := d.RollbackImportBatch(ctx, b1.ID); err != nil {
		t.Fatal(err)
	}
	tBAfterB1RB, createdAfterRB, err := d.EnsureImportedThread(ctx, EnsureThreadInput{
		BatchID: b2.ID, Provider: "discord", ExternalKey: "9001", ChannelID: chB.ID, Title: "Topic 9001", CreatedAt: ts,
	})
	if err != nil || createdAfterRB || tBAfterB1RB.ID != tB.ID {
		t.Fatalf("expected idempotent chB:9001 lookup after b1 rollback, got %+v created=%v err=%v", tBAfterB1RB, createdAfterRB, err)
	}
}

func TestEnsureImportedChannelCreateNewAcrossBatches(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)

	b1, err := d.CreateImportBatch(ctx, CreateImportBatchInput{Provider: "discord", Mode: "api_bot", Status: "completed", Label: "CreateNew B1"})
	if err != nil {
		t.Fatal(err)
	}
	b2, err := d.CreateImportBatch(ctx, CreateImportBatchInput{Provider: "discord", Mode: "api_bot", Status: "completed", Label: "CreateNew B2"})
	if err != nil {
		t.Fatal(err)
	}

	ch1, created1, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{
		BatchID: b1.ID, Provider: "discord", ExternalKey: "ch-99", Name: "inspo-fresh", ReuseBySlug: false,
	})
	if err != nil || !created1 || ch1.Slug != "inspo-fresh" {
		t.Fatalf("expected B1 to create inspo-fresh, got %+v created=%v err=%v", ch1, created1, err)
	}
	// Same batch resume/chunk stays idempotent.
	ch1Again, created1Again, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{
		BatchID: b1.ID, Provider: "discord", ExternalKey: "ch-99", Name: "inspo-fresh", ReuseBySlug: false,
	})
	if err != nil || created1Again || ch1Again.ID != ch1.ID {
		t.Fatalf("expected B1 same-batch idempotency, got %+v created=%v err=%v", ch1Again, created1Again, err)
	}

	// Batch 2 requesting ReuseBySlug=false (CreateNew) MUST create a fresh channel inspo-fresh-2!
	ch2, created2, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{
		BatchID: b2.ID, Provider: "discord", ExternalKey: "ch-99", Name: "inspo-fresh", ReuseBySlug: false,
	})
	if err != nil || !created2 || ch2.ID == ch1.ID || ch2.Slug != "inspo-fresh-2" {
		t.Fatalf("expected B2 CreateNew to create distinct inspo-fresh-2, got %+v created=%v err=%v", ch2, created2, err)
	}
	// Same batch resume/chunk for B2 stays idempotent on ch2.
	ch2Again, created2Again, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{
		BatchID: b2.ID, Provider: "discord", ExternalKey: "ch-99", Name: "inspo-fresh", ReuseBySlug: false,
	})
	if err != nil || created2Again || ch2Again.ID != ch2.ID {
		t.Fatalf("expected B2 same-batch idempotency, got %+v created=%v err=%v", ch2Again, created2Again, err)
	}

	// If B1 rolls back (deleting plain "ch-99") while B2 is paused, B2 resuming MUST still find its batch-scoped ch2!
	if _, err := d.RollbackImportBatch(ctx, b1.ID); err != nil {
		t.Fatal(err)
	}
	ch2AfterB1RB, createdAfterB1RB, err := d.EnsureImportedChannel(ctx, EnsureChannelInput{
		BatchID: b2.ID, Provider: "discord", ExternalKey: "ch-99", Name: "inspo-fresh", ReuseBySlug: false,
	})
	if err != nil || createdAfterB1RB || ch2AfterB1RB.ID != ch2.ID {
		t.Fatalf("expected B2 resume to stay idempotent on ch2 after B1 rollback, got %+v created=%v err=%v", ch2AfterB1RB, createdAfterB1RB, err)
	}

	// Rolling back B2 removes ch2 cleanly.
	rb2, err := d.RollbackImportBatch(ctx, b2.ID)
	if err != nil || !slices.Equal(rb2.RemovedChannelIDs, []string{ch2.ID}) {
		t.Fatalf("expected B2 rollback to remove only ch2, got %+v err=%v", rb2, err)
	}
}

func TestDeleteImportBatchProtectsImportedRecords(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	batch, err := d.CreateImportBatch(ctx, CreateImportBatchInput{
		Provider: "discord", Mode: "archive_json", Status: "completed", Label: "Protected Batch",
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.CommitImportChunk(ctx, batch.ID, "discord", []ImportItemInput{
		{ExternalKey: "prot-1", ChannelID: ch.ID, Body: "Imported item", OriginalTimestamp: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC), PreserveTimestamp: true},
	}, "", "", ""); err != nil {
		t.Fatal(err)
	}

	// Deleting a batch that still owns import_records MUST fail with ErrConflict!
	if err := d.DeleteImportBatch(ctx, batch.ID); !errors.Is(err, ErrConflict) {
		t.Fatalf("expected ErrConflict deleting batch with import_records, got %v", err)
	}
	// Dedup record must still be intact.
	found, err := d.LookupImportedItemIDs(ctx, "discord", []string{"prot-1"})
	if err != nil || found["prot-1"] == "" {
		t.Fatalf("expected dedup record preserved, got %+v err=%v", found, err)
	}

	// Once rolled back (import_records cleared), DeleteImportBatch succeeds cleanly.
	if _, err := d.RollbackImportBatch(ctx, batch.ID); err != nil {
		t.Fatal(err)
	}
	if err := d.DeleteImportBatch(ctx, batch.ID); err != nil {
		t.Fatalf("expected DeleteImportBatch to succeed after rollback, got %v", err)
	}
}
