package db

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestDatabaseAndSnapshotPathsPreserveLiteralCharacters(t *testing.T) {
	ctx := t.Context()
	base := t.TempDir()
	var ids []string
	for _, folder := range []string{"Studio #1", "Studio #2", "Live%20show"} {
		file := filepath.Join(base, folder, "wzyrm.db")
		d, err := Open(file)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { d.Close() })
		if _, err := os.Stat(file); err != nil {
			t.Errorf("database not at requested location: %v", err)
		}
		id, err := d.LibraryID(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, other := range ids {
			if id == other {
				t.Errorf("different library folders shared database %s", id)
			}
		}
		ids = append(ids, id)
		snap := filepath.Join(base, "sessions", folder, "snapshot.db")
		if err := d.VacuumInto(ctx, snap); err != nil {
			t.Fatal(err)
		}
		if got, err := CheckSnapshotIntegrity(ctx, snap); err != nil || got != id {
			t.Errorf("wrong snapshot for %q: %s, %v", folder, got, err)
		}
		if _, err := ListSnapshotManagedBlobs(ctx, snap); err != nil {
			t.Errorf("cannot read snapshot files: %v", err)
		}
	}
}

func TestDBLifecycleAndSearch(t *testing.T) {
	ctx := context.Background()
	d, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer d.Close()

	// 1. Verify default seeded channels
	channels, err := d.ListChannels(ctx)
	if err != nil {
		t.Fatalf("ListChannels: %v", err)
	}
	if len(channels) < 5 {
		t.Fatalf("expected seeded channels, got %d", len(channels))
	}

	scratch, err := d.GetChannel(ctx, "_")
	if err != nil {
		t.Fatalf("GetChannel(_): %v", err)
	}
	if scratch.Kind != "scratchpad" || scratch.DefaultTTLSec == nil {
		t.Fatalf("expected scratchpad with TTL, got %+v", scratch)
	}

	devInspo, err := d.GetChannel(ctx, "dev-inspo")
	if err != nil {
		t.Fatalf("GetChannel(dev-inspo): %v", err)
	}

	// 2. Create standalone thread + reply thread
	cronThread, _, err := d.CreateThread(ctx, devInspo.ID, nil, "Cron: DSP", "🎛️", "user@ts")
	if err != nil {
		t.Fatalf("CreateThread standalone: %v", err)
	}

	// 3. Create items with inline tags, URLs, and attachments
	item1, ev1, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID:    devInspo.ID,
		ActorID:      "user@ts",
		SourceDevice: "s25",
		Body:         "Check out https://stripe.press/book/nomad-letters #tacos #investing color #ff00aa",
		Attachments: []CreateAttachmentInput{
			{
				Kind:      "image",
				BlobHash:  "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa",
				Filename:  "taco_stand.png",
				MimeType:  "image/png",
				SizeBytes: 12345,
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateItem 1: %v", err)
	}
	if ev1.Seq <= 0 {
		t.Fatalf("expected positive event seq, got %d", ev1.Seq)
	}
	// Verify hex color #ff00aa was NOT parsed as a tag, while #tacos and #investing were
	tagNames := map[string]bool{}
	for _, tg := range item1.Tags {
		tagNames[tg.Name] = true
	}
	if !tagNames["tacos"] || !tagNames["investing"] || tagNames["ff00aa"] {
		t.Fatalf("unexpected parsed tags: %+v", item1.Tags)
	}
	if len(item1.Links) != 1 || item1.Links[0].Domain != "stripe.press" {
		t.Fatalf("expected 1 link embed for stripe.press, got %+v", item1.Links)
	}

	// Create reply thread off item1
	replyThread, _, err := d.CreateThread(ctx, devInspo.ID, &item1.ID, "Discussion", "", "user@ts")
	if err != nil {
		t.Fatalf("CreateThread reply: %v", err)
	}
	if _, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID:  devInspo.ID,
		ThreadID:   &replyThread.ID,
		AuthorKind: "agent",
		AuthorName: "hermes",
		Body:       "Indexed this book for later.",
	}); err != nil {
		t.Fatalf("CreateItem reply: %v", err)
	}

	// Verify item1 hydrates ReplyCount == 1
	hydrated1, err := d.GetItem(ctx, item1.ID)
	if err != nil {
		t.Fatalf("GetItem: %v", err)
	}
	if hydrated1.ReplyCount != 1 || hydrated1.ReplyThreadID == nil || *hydrated1.ReplyThreadID != replyThread.ID {
		t.Fatalf("expected reply thread hydration, got count=%d id=%v", hydrated1.ReplyCount, hydrated1.ReplyThreadID)
	}

	// 4. Cross-channel item reference ("agent collection card")
	refItem, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID:  devInspo.ID,
		ThreadID:   &cronThread.ID,
		AuthorKind: "agent",
		AuthorName: "hermes",
		Body:       "Collected everything about tacos:",
		RefItemIDs: []string{item1.ID},
	})
	if err != nil {
		t.Fatalf("CreateItem with refs: %v", err)
	}
	if len(refItem.Refs) != 1 || refItem.Refs[0].Target == nil || refItem.Refs[0].Target.ID != item1.ID {
		t.Fatalf("expected hydrated item ref target, got %+v", refItem.Refs)
	}

	// 5. Structured FTS5 search
	sq := ParseSearchQuery(`tacos type:image in:#dev-inspo domain:stripe.press from:s25`)
	results, err := d.Search(ctx, sq)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) != 1 || results[0].ID != item1.ID {
		t.Fatalf("expected item1 from structured search, got %d results", len(results))
	}

	// 6. TTL expiration respects pinned items
	past := time.Now().UTC().Add(-1 * time.Hour)
	expUnpinned, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: scratch.ID,
		Body:      "ephemeral drop",
		ExpiresAt: &past,
	})
	if err != nil {
		t.Fatalf("CreateItem expired unpinned: %v", err)
	}
	expPinned, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: scratch.ID,
		Body:      "pinned keeper",
		Pinned:    true,
		ExpiresAt: &past,
	})
	if err != nil {
		t.Fatalf("CreateItem expired pinned: %v", err)
	}

	swept, err := d.SweepExpired(ctx)
	if err != nil {
		t.Fatalf("SweepExpired: %v", err)
	}
	if len(swept) != 1 || swept[0].ItemID != expUnpinned.ID {
		t.Fatalf("expected only unpinned item swept, got %+v", swept)
	}
	if _, err := d.GetItem(ctx, expPinned.ID); err != nil {
		t.Fatalf("pinned item should still exist: %v", err)
	}

	// 7. Scoped API tokens
	rawTok, tok, err := d.CreateAPIToken(ctx, "hermes", []string{"channels:read", "items:write:hermes"}, "agent:hermes")
	if err != nil {
		t.Fatalf("CreateAPIToken: %v", err)
	}
	authed, err := d.AuthenticateToken(ctx, rawTok)
	if err != nil || authed.ID != tok.ID {
		t.Fatalf("AuthenticateToken failed: %v", err)
	}
	if !TokenHasScope(authed.Scopes, "items:write:hermes") || TokenHasScope(authed.Scopes, "items:write:other") {
		t.Fatalf("unexpected scope matching for %+v", authed.Scopes)
	}
}

func TestPinMetadataOrderingAndChannelCounts(t *testing.T) {
	ctx := context.Background()
	d, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer d.Close()

	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatalf("GetChannel(general): %v", err)
	}
	if ch.PinnedCount != 0 {
		t.Fatalf("expected initial pinned_count=0, got %d", ch.PinnedCount)
	}

	// Create item pinned on creation
	initialPinned, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: ch.ID,
		ActorID:   "alice@ts",
		Body:      "first pinned on creation",
		Pinned:    true,
	})
	if err != nil {
		t.Fatalf("CreateItem pinned: %v", err)
	}
	if !initialPinned.Pinned || initialPinned.PinnedAt == nil || initialPinned.PinnedBy != "alice@ts" {
		t.Fatalf("expected pinned_at & pinned_by='alice@ts', got pinned=%v at=%v by=%q",
			initialPinned.Pinned, initialPinned.PinnedAt, initialPinned.PinnedBy)
	}

	// Create two unpinned items A then B
	itemA, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: ch.ID,
		ActorID:   "bob@ts",
		Body:      "item A",
	})
	if err != nil {
		t.Fatalf("CreateItem A: %v", err)
	}
	if itemA.Pinned || itemA.PinnedAt != nil || itemA.PinnedBy != "" {
		t.Fatalf("expected unpinned item A without pin metadata, got %+v", itemA)
	}

	itemB, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: ch.ID,
		ActorID:   "bob@ts",
		Body:      "item B",
	})
	if err != nil {
		t.Fatalf("CreateItem B: %v", err)
	}

	// Pin B first, then wait briefly and pin A so A has newer pinned_at despite smaller ULID
	time.Sleep(5 * time.Millisecond)
	pinTrue := true
	pinnedB, _, err := d.UpdateItem(ctx, itemB.ID, UpdateItemInput{Pinned: &pinTrue}, "bob@ts")
	if err != nil {
		t.Fatalf("pin B: %v", err)
	}
	if !pinnedB.Pinned || pinnedB.PinnedAt == nil || pinnedB.PinnedBy != "bob@ts" {
		t.Fatalf("expected pin metadata on B, got %+v", pinnedB)
	}

	time.Sleep(5 * time.Millisecond)
	pinnedA, _, err := d.UpdateItem(ctx, itemA.ID, UpdateItemInput{Pinned: &pinTrue}, "carol@ts")
	if err != nil {
		t.Fatalf("pin A: %v", err)
	}
	if !pinnedA.Pinned || pinnedA.PinnedAt == nil || pinnedA.PinnedBy != "carol@ts" {
		t.Fatalf("expected pin metadata on A, got %+v", pinnedA)
	}

	if hits, err := d.Search(ctx, ParseSearchQuery("item pinned:true")); err != nil || len(hits) != 2 {
		t.Fatalf("search after pin: %v, %v", hits, err)
	}

	// Verify lens=pinned orders by pinned_at DESC, id DESC: A, B, initialPinned
	pinnedList, err := d.ListItems(ctx, ListItemsFilter{
		ChannelID: ch.ID,
		Lens:      "pinned",
	})
	if err != nil {
		t.Fatalf("ListItems pinned: %v", err)
	}
	if len(pinnedList) != 3 {
		t.Fatalf("expected 3 pinned items, got %d", len(pinnedList))
	}
	if pinnedList[0].ID != itemA.ID || pinnedList[1].ID != itemB.ID || pinnedList[2].ID != initialPinned.ID {
		t.Fatalf("expected pinned order [A, B, initial], got [%s, %s, %s]",
			pinnedList[0].ID, pinnedList[1].ID, pinnedList[2].ID)
	}

	// Editing an already-pinned item with Pinned: true preserves original pinned_at & pinned_by
	editedBody := "item A updated"
	stillPinnedA, _, err := d.UpdateItem(ctx, itemA.ID, UpdateItemInput{Body: &editedBody, Pinned: &pinTrue}, "other@ts")
	if err != nil {
		t.Fatalf("edit pinned A: %v", err)
	}
	if stillPinnedA.PinnedBy != "carol@ts" || !stillPinnedA.PinnedAt.Equal(*pinnedA.PinnedAt) {
		t.Fatalf("expected original pin metadata preserved, got by=%q at=%v (want by=carol@ts at=%v)",
			stillPinnedA.PinnedBy, stillPinnedA.PinnedAt, pinnedA.PinnedAt)
	}

	if hits, err := d.Search(ctx, ParseSearchQuery("updated pinned:true")); err != nil || len(hits) != 1 || hits[0].ID != itemA.ID {
		t.Fatalf("search after body edit: %v, %v", hits, err)
	}

	// Verify channel pinned_count in both GetChannel and ListChannels
	gotCh, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatalf("GetChannel: %v", err)
	}
	if gotCh.PinnedCount != 3 {
		t.Fatalf("GetChannel pinned_count=%d, want 3", gotCh.PinnedCount)
	}
	allChs, err := d.ListChannels(ctx)
	if err != nil {
		t.Fatalf("ListChannels: %v", err)
	}
	foundGeneral := false
	for _, c := range allChs {
		if c.ID == ch.ID {
			foundGeneral = true
			if c.PinnedCount != 3 {
				t.Fatalf("ListChannels general pinned_count=%d, want 3", c.PinnedCount)
			}
		}
	}
	if !foundGeneral {
		t.Fatalf("general channel missing from ListChannels")
	}

	// Unpin A -> clears pinned_at & pinned_by and decrements pinned_count
	pinFalse := false
	unpinnedA, _, err := d.UpdateItem(ctx, itemA.ID, UpdateItemInput{Pinned: &pinFalse}, "carol@ts")
	if err != nil {
		t.Fatalf("unpin A: %v", err)
	}
	if unpinnedA.Pinned || unpinnedA.PinnedAt != nil || unpinnedA.PinnedBy != "" {
		t.Fatalf("expected cleared pin metadata after unpin, got pinned=%v at=%v by=%q",
			unpinnedA.Pinned, unpinnedA.PinnedAt, unpinnedA.PinnedBy)
	}
	gotCh, _ = d.GetChannel(ctx, "general")
	if gotCh.PinnedCount != 2 {
		t.Fatalf("expected pinned_count=2 after unpin, got %d", gotCh.PinnedCount)
	}

	// Soft-deleting pinned item B decrements pinned_count
	if _, err := d.SoftDeleteItem(ctx, itemB.ID, "bob@ts"); err != nil {
		t.Fatalf("SoftDeleteItem B: %v", err)
	}
	gotCh, _ = d.GetChannel(ctx, "general")
	if gotCh.PinnedCount != 1 {
		t.Fatalf("expected pinned_count=1 after deleting B, got %d", gotCh.PinnedCount)
	}

	itemsCnt, chCnt, pinCnt, err := d.HubCounts(ctx)
	if err != nil {
		t.Fatalf("HubCounts: %v", err)
	}
	if itemsCnt != 2 || pinCnt != 1 || chCnt < 5 {
		t.Fatalf("unexpected HubCounts items=%d channels=%d pinned=%d", itemsCnt, chCnt, pinCnt)
	}
}

func TestLegacyDBMigrationPreservesData(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "legacy_v1.db")

	// Manually create a v1 database WITHOUT pinned_at, pinned_by, or user_prefs
	rawConn, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatalf("sql.Open: %v", err)
	}
	_, err = rawConn.Exec(`
		PRAGMA foreign_keys = ON;
		CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
		INSERT INTO meta (key, value) VALUES ('seq', '5'), ('schema_version', '1');
		CREATE TABLE categories (id TEXT PRIMARY KEY, name TEXT NOT NULL, position INTEGER NOT NULL DEFAULT 0, collapsed INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL);
		CREATE TABLE channels (id TEXT PRIMARY KEY, slug TEXT NOT NULL UNIQUE, name TEXT NOT NULL, icon TEXT NOT NULL DEFAULT '', category_id TEXT, position INTEGER NOT NULL DEFAULT 0, kind TEXT NOT NULL DEFAULT 'stream', default_view TEXT NOT NULL DEFAULT 'stream', default_ttl_sec INTEGER, settings_json TEXT NOT NULL DEFAULT '{}', created_at TEXT NOT NULL);
		CREATE TABLE threads (id TEXT PRIMARY KEY, channel_id TEXT NOT NULL, parent_item_id TEXT, title TEXT NOT NULL, icon TEXT NOT NULL DEFAULT '', archived INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL, last_activity_at TEXT NOT NULL);
		CREATE TABLE items (id TEXT PRIMARY KEY, seq INTEGER NOT NULL UNIQUE, channel_id TEXT NOT NULL, thread_id TEXT, author_kind TEXT NOT NULL DEFAULT 'user', author_name TEXT NOT NULL DEFAULT 'me', actor_id TEXT NOT NULL DEFAULT '', source_device TEXT NOT NULL DEFAULT '', body TEXT NOT NULL DEFAULT '', pinned INTEGER NOT NULL DEFAULT 0, expires_at TEXT, metadata_json TEXT NOT NULL DEFAULT '{}', created_at TEXT NOT NULL, updated_at TEXT NOT NULL, deleted_at TEXT);
		CREATE TABLE attachments (id TEXT PRIMARY KEY, item_id TEXT NOT NULL, kind TEXT NOT NULL, storage_mode TEXT NOT NULL DEFAULT 'managed', storage_backend TEXT NOT NULL DEFAULT 'local', blob_hash TEXT NOT NULL DEFAULT '', linked_path TEXT NOT NULL DEFAULT '', filename TEXT NOT NULL, mime_type TEXT NOT NULL DEFAULT 'application/octet-stream', size_bytes INTEGER NOT NULL DEFAULT 0, width INTEGER, height INTEGER, duration_ms INTEGER, sample_rate INTEGER, thumb_path TEXT NOT NULL DEFAULT '', waveform_json TEXT NOT NULL DEFAULT '', extracted_text TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL);
		CREATE TABLE link_embeds (id TEXT PRIMARY KEY, item_id TEXT NOT NULL, url TEXT NOT NULL, canonical_url TEXT NOT NULL DEFAULT '', domain TEXT NOT NULL DEFAULT '', title TEXT NOT NULL DEFAULT '', description TEXT NOT NULL DEFAULT '', image_blob_hash TEXT NOT NULL DEFAULT '', favicon_hash TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT 'pending', created_at TEXT NOT NULL);
		INSERT INTO channels (id, slug, name, created_at) VALUES ('ch1', 'general', 'general', '2026-01-01T00:00:00Z');
		INSERT INTO items (id, seq, channel_id, body, pinned, created_at, updated_at)
			VALUES ('it1', 1, 'ch1', 'legacy pinned note', 1, '2026-01-02T00:00:00Z', '2026-01-02T01:00:00Z'),
			       ('it2', 2, 'ch1', 'legacy normal note', 0, '2026-01-03T00:00:00Z', '2026-01-03T00:00:00Z');
		UPDATE items SET metadata_json = '' WHERE id = 'it2';
	`)
	if err != nil {
		rawConn.Close()
		t.Fatalf("seed legacy v1 db: %v", err)
	}
	rawConn.Close()

	// Open with db.Open -> must migrate cleanly without losing data
	d, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open migrated db: %v", err)
	}

	it1, err := d.GetItem(ctx, "it1")
	if err != nil {
		t.Fatalf("GetItem(it1): %v", err)
	}
	if it1.Body != "legacy pinned note" || !it1.Pinned || it1.PinnedAt == nil {
		t.Fatalf("expected backfilled pinned_at on legacy pinned item, got %+v", it1)
	}
	it2, err := d.GetItem(ctx, "it2")
	if err != nil {
		t.Fatalf("GetItem(it2): %v", err)
	}
	if it2.Pinned || it2.PinnedAt != nil {
		t.Fatalf("expected legacy unpinned item to have nil pinned_at, got %+v", it2)
	}

	ch, err := d.GetChannel(ctx, "general")
	if err != nil || ch.PinnedCount != 1 {
		t.Fatalf("expected migrated channel pinned_count=1, got ch=%+v err=%v", ch, err)
	}

	if dumps, err := d.Search(ctx, ParseSearchQuery("type:tab_dump")); err != nil || len(dumps) != 0 {
		t.Fatalf("legacy empty metadata should not match tab dumps: %v, %v", dumps, err)
	}

	// Verify user_prefs works on migrated DB
	prefs, _, err := d.UpdateUserPrefs(ctx, map[string]any{"theme": "light"}, "owner")
	if err != nil || prefs["theme"] != "light" {
		t.Fatalf("UpdateUserPrefs on migrated db failed: prefs=%+v err=%v", prefs, err)
	}
	d.Close()

	// Re-open again to verify idempotency
	d2, err := Open(dbPath)
	if err != nil {
		t.Fatalf("re-open migrated db: %v", err)
	}
	defer d2.Close()
	prefs2, err := d2.GetUserPrefs(ctx)
	if err != nil || prefs2["theme"] != "light" {
		t.Fatalf("expected persisted theme=light after reopen, got %+v err=%v", prefs2, err)
	}
}

func TestUserPrefsCRUDAndEvents(t *testing.T) {
	ctx := context.Background()
	d, err := Open(":memory:")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer d.Close()

	initial, err := d.GetUserPrefs(ctx)
	if err != nil {
		t.Fatalf("GetUserPrefs: %v", err)
	}
	if initial == nil || len(initial) != 0 {
		t.Fatalf("expected empty non-nil prefs map, got %#v", initial)
	}

	merged, ev, err := d.UpdateUserPrefs(ctx, map[string]any{
		"theme":               "light",
		"onboarding_complete": true,
		"hotkeys":             map[string]any{"quick_find": "Mod+K"},
	}, "owner@ts")
	if err != nil {
		t.Fatalf("UpdateUserPrefs 1: %v", err)
	}
	if ev == nil || ev.Type != "prefs.updated" || ev.Seq <= 0 {
		t.Fatalf("expected prefs.updated event with positive seq, got %+v", ev)
	}
	if merged["theme"] != "light" || merged["onboarding_complete"] != true {
		t.Fatalf("unexpected merged prefs: %#v", merged)
	}

	// Partial merge preserves untouched keys and nil deletes a key
	merged2, _, err := d.UpdateUserPrefs(ctx, map[string]any{
		"theme":               "dark",
		"onboarding_complete": nil,
	}, "owner@ts")
	if err != nil {
		t.Fatalf("UpdateUserPrefs 2: %v", err)
	}
	if merged2["theme"] != "dark" {
		t.Fatalf("expected theme=dark, got %#v", merged2)
	}
	if _, exists := merged2["onboarding_complete"]; exists {
		t.Fatalf("expected onboarding_complete deleted on nil update, got %#v", merged2)
	}
	if _, hasHotkeys := merged2["hotkeys"]; !hasHotkeys {
		t.Fatalf("expected hotkeys preserved during partial merge, got %#v", merged2)
	}

	// Verify event persisted in events table
	evs, err := d.ListEventsSince(ctx, 0, "", 20)
	if err != nil {
		t.Fatalf("ListEventsSince: %v", err)
	}
	foundPrefsEvent := false
	for _, e := range evs {
		if e.Type == "prefs.updated" {
			foundPrefsEvent = true
			break
		}
	}
	if !foundPrefsEvent {
		t.Fatalf("expected prefs.updated in events log, got %+v", evs)
	}
}

func TestTaggedCorpusIndexedTextAndMissingDocument(t *testing.T) {
	d := openTestDB(t)
	ctx := t.Context()
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]string, 0, 3)
	for _, body := range []string{"sketch", "fallback", "skip"} {
		it, _, err := d.CreateItem(ctx, CreateItemInput{
			ChannelID: ch.ID, Body: body, Tags: []string{"reference"},
			Attachments: []CreateAttachmentInput{{Kind: "file", Filename: body + ".txt", ExtractedText: "details"}},
		})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, it.ID)
	}
	if _, err := d.sql.Exec("DELETE FROM items_fts WHERE item_id = ?", ids[1]); err != nil {
		t.Fatal(err)
	}
	if _, _, err := d.ModifyItemTags(ctx, ids[0], []string{"generated"}, nil, "auto", "worker"); err != nil {
		t.Fatal(err)
	}
	docs, err := d.ListTaggedCorpus(ctx, ids[2], 2)
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) != 2 || docs[0].ItemID != ids[1] || docs[0].Text != "fallback" ||
		docs[1].ItemID != ids[0] || docs[1].Text != "sketch sketch.txt details" ||
		len(docs[1].Tags) != 1 || docs[1].Tags[0] != "reference" {
		t.Fatalf("unexpected corpus: %+v", docs)
	}
}

func TestBatchHydrationKeepsOptionalFieldsSeparate(t *testing.T) {
	d := openTestDB(t)
	ctx := t.Context()
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	width, rate, duration := 320, 48000, int64(3210)
	first, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: ch.ID, Body: "https://example.org/one",
		Attachments: []CreateAttachmentInput{{
			Kind: "video", Filename: "clip.mp4", Width: &width, SampleRate: &rate, DurationMs: &duration,
			ThumbPath: "one.jpg", SpritePath: "one-sprite.jpg", Waveform: []float32{0.5},
		}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := d.sql.Exec("UPDATE link_embeds SET image_blob_hash='abc', favicon_hash='def' WHERE item_id=?", first.ID); err != nil {
		t.Fatal(err)
	}
	second, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: ch.ID, Body: "https://example.org/two",
		Attachments: []CreateAttachmentInput{{Kind: "file", Filename: "notes.txt"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, _, err = d.CreateItem(ctx, CreateItemInput{
		ChannelID: ch.ID, RefItemIDs: []string{first.ID, second.ID},
	})
	if err != nil {
		t.Fatal(err)
	}
	items, err := d.ListItems(ctx, ListItemsFilter{ChannelID: ch.ID})
	if err != nil || len(items) != 3 || len(items[0].Refs) != 2 {
		t.Fatalf("unexpected list: %+v, %v", items, err)
	}
	one, two := items[0].Refs[0].Target, items[0].Refs[1].Target
	if one == nil || two == nil || one.ID != first.ID || two.ID != second.ID || len(one.Attachments) != 1 || len(two.Attachments) != 1 || len(one.Links) != 1 || len(two.Links) != 1 {
		t.Fatalf("unexpected references: %+v", items[0].Refs)
	}
	a, b := one.Attachments[0], two.Attachments[0]
	if a.Width == nil || *a.Width != width || a.SampleRate == nil || *a.SampleRate != rate ||
		a.DurationMs == nil || *a.DurationMs != duration || a.ThumbURL == "" || a.SpriteURL == "" || len(a.Waveform) != 1 || one.Links[0].ImageURL == "" {
		t.Fatalf("missing media metadata: %+v", one)
	}
	if b.Width != nil || b.SampleRate != nil || b.DurationMs != nil || b.ThumbURL != "" || b.SpriteURL != "" ||
		b.Waveform != nil || two.Links[0].ImageURL != "" || two.Links[0].FaviconURL != "" {
		t.Fatalf("media metadata carried over: %+v", two)
	}
}

func TestListTagsCountsOnlyLiveItems(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx := t.Context()
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	for i, body := range []string{"#music #keys", "#music #audio", "#keys #deleted"} {
		item, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: body})
		if err != nil {
			t.Fatal(err)
		}
		if i == 2 {
			if _, err := d.SoftDeleteItem(ctx, item.ID, "user"); err != nil {
				t.Fatal(err)
			}
		}
	}
	tags, err := d.ListTags(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tags) != 3 || tags[0].Name != "music" || tags[0].Count != 2 ||
		tags[1].Name != "audio" || tags[1].Count != 1 || tags[2].Name != "keys" || tags[2].Count != 1 {
		t.Fatalf("unexpected live tag counts: %+v", tags)
	}
	for _, tc := range []struct {
		query  string
		offset int
		want   string
	}{
		{"tag:Music", 0, "#music #audio"},
		{"tag:music", 1, "#music #keys"},
		{"tag:keys,music", 0, "#music #keys"},
		{"keys tag:music", 0, "#music #keys"},
		{"in:general #music #audio", 0, "#music #audio"},
		{"tag:keys,deleted", 0, ""},
		{"tag:nonexistent", 0, ""},
	} {
		q := ParseSearchQuery(tc.query)
		q.Limit, q.Offset = 1, tc.offset
		hits, err := d.Search(ctx, q)
		if err != nil || (tc.want == "" && len(hits) != 0) ||
			(tc.want != "" && (len(hits) != 1 || hits[0].Body != tc.want)) {
			t.Fatalf("%q offset %d: got %+v, %v", tc.query, tc.offset, hits, err)
		}
	}
}

func TestResolveChannel(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	ctx := t.Context()
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{ch.ID, ch.Slug, "  #general "} {
		id, slug, err := d.ResolveChannel(ctx, ref)
		if err != nil || id != ch.ID || slug != ch.Slug {
			t.Fatalf("resolve %q: got %q, %q, %v", ref, id, slug, err)
		}
	}
	if _, _, err := d.ResolveChannel(ctx, "#missing"); err != ErrNotFound {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestFirstTextPageRankingAndStaleRows(t *testing.T) {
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
	var ids []string
	for _, body := range []string{"wave field", "wave field", "waves and wind", "wave wave wave"} {
		it, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: body})
		if err != nil {
			t.Fatal(err)
		}
		ids = append(ids, it.ID)
	}
	live := len(ids)
	check := func(offset, limit int, expected ...string) {
		t.Helper()
		q := ParseSearchQuery("wave")
		q.Offset, q.Limit = offset, limit
		hits, err := d.Search(ctx, q)
		if err != nil || len(hits) != len(expected) {
			t.Fatalf("offset %d, limit %d: got %d hits, want %d, err %v", offset, limit, len(hits), len(expected), err)
		}
		page, total, err := d.SearchPage(ctx, q)
		if err != nil || len(page) != len(expected) || total != live {
			t.Fatalf("offset %d, limit %d: got %d of %d, want %d of %d, err %v", offset, limit, len(page), total, len(expected), live, err)
		}
		for i, id := range expected {
			if hits[i].ID != id || page[i].ID != id {
				t.Fatalf("hit %d: got %s and %s, want %s", i, hits[i].ID, page[i].ID, id)
			}
		}
	}
	check(0, 3, ids[3], ids[1], ids[0])
	check(1, 2, ids[1], ids[0])
	check(0, 60, ids[3], ids[1], ids[0], ids[2])
	if _, err := d.sql.Exec("UPDATE items SET deleted_at = created_at WHERE id = ?", ids[3]); err != nil {
		t.Fatal(err)
	}
	if _, err := d.sql.Exec("INSERT INTO items_fts(item_id, body) VALUES('missing', 'wave wave wave wave')"); err != nil {
		t.Fatal(err)
	}
	live--
	check(0, 2, ids[1], ids[0])
	check(1, 2, ids[0], ids[2])
	check(3, 2)
}

func TestRecentFTSRowReuseAndEviction(t *testing.T) {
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
	create := func(body string) string {
		t.Helper()
		item, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: body})
		if err != nil {
			t.Fatal(err)
		}
		return item.ID
	}
	first := create("before")
	create("middle")
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := d.reindexItemTx(ctx, tx, first); err != nil {
		t.Fatal(err)
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	last := create("unrelated")
	if d.ftsRows[first] == 0 || d.ftsRows[first] != d.ftsRows[last] {
		t.Fatal("expected reuse of the rolled-back row ID")
	}
	body := "after"
	if _, _, err := d.UpdateItem(ctx, first, UpdateItemInput{Body: &body}, "me"); err != nil {
		t.Fatal(err)
	}
	for query, want := range map[string]string{"before": "", "after": first, "unrelated": last} {
		hits, err := d.Search(ctx, ParseSearchQuery(query))
		if err != nil || (want == "" && len(hits) > 0) || (want != "" && (len(hits) != 1 || hits[0].ID != want)) {
			t.Fatalf("search %q: %+v, %v", query, hits, err)
		}
	}

	tx, err = d.sql.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	for range len(d.ftsKeys) {
		if err := d.writeItemFTSTx(ctx, tx, d.NewID(), "other", "", "", "", ""); err != nil {
			t.Fatal(err)
		}
	}
	if err := tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if len(d.ftsRows) != len(d.ftsKeys) || d.ftsRows[first] != 0 {
		t.Fatal("recent FTS row IDs should be bounded")
	}
	if _, err := d.SoftDeleteItem(ctx, first, "me"); err != nil {
		t.Fatal(err)
	}
	var n int
	if err := d.sql.QueryRow("SELECT count(*) FROM items_fts WHERE item_id = ?", first).Scan(&n); err != nil || n != 0 {
		t.Fatalf("deleted document remains after eviction: %d, %v", n, err)
	}
}

func TestExistingShareAndUploadMigrate(t *testing.T) {
	path := filepath.Join(t.TempDir(), "before.db")
	d, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	upload, err := d.CreateUploadSession(ctx, "kept.txt", "text/plain", 12, "")
	if err != nil {
		t.Fatal(err)
	}
	if err := d.CompleteUploadSession(ctx, upload.ID, "existing", 12); err != nil {
		t.Fatal(err)
	}
	post, _, err := d.CreateItem(ctx, CreateItemInput{ChannelID: ch.ID, Body: "legacy", Attachments: []CreateAttachmentInput{{Filename: "kept.txt", BlobHash: "existing", Kind: "file", StorageMode: "managed", StorageBackend: "local"}}})
	if err != nil {
		t.Fatal(err)
	}
	sh, err := d.CreateShare(ctx, []string{post.ID}, "Before", "author", time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	for _, column := range []string{"shares DROP COLUMN attachment_ids_json", "shares DROP COLUMN include_post", "upload_sessions DROP COLUMN attached"} {
		if _, err := d.sql.Exec("ALTER TABLE " + column); err != nil {
			t.Fatal(err)
		}
	}
	if err := d.Close(); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		d, err = Open(path)
		if err != nil {
			t.Fatal(err)
		}
		got, err := d.GetShareByToken(ctx, sh.Token)
		if err != nil || len(got.ItemIDs) != 1 || got.ItemIDs[0] != post.ID || len(got.AttachmentIDs) != 0 || got.IncludePost {
			t.Fatal(got, err)
		}
		var attached bool
		if err := d.sql.QueryRow("SELECT attached FROM upload_sessions WHERE id=?", upload.ID).Scan(&attached); err != nil || !attached {
			t.Fatal("completed session was not migrated", err)
		}
		if err := d.Close(); err != nil {
			t.Fatal(err)
		}
	}
}
