package db

import (
	"context"
	"database/sql"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/user1303836/wzyrm/internal/model"
)

func TestMissingFigureIsRetryableAfterMergedBackup(t *testing.T) {
	d, ctx := openTestDB(t), t.Context()
	article := recallPost(t, d, CreateItemInput{Body: "https://example.org/paper"})
	other, err := d.GetChannel(ctx, "notes")
	if err != nil {
		t.Fatal(err)
	}
	missing, saved := strings.Repeat("1", 64), strings.Repeat("2", 64)
	if _, err := d.SetArchivedLink(ctx, model.LinkEmbed{
		ID: article.Links[0].ID, ArticleMarkdown: "![A](https://example.org/a.png)\n\n![B](https://example.org/b.png)",
		MediaHydrated: true, Media: []model.LinkMedia{
			{URL: "https://example.org/a.png", BlobHash: missing},
			{URL: "https://example.org/b.png", BlobHash: saved},
		},
	}); err != nil {
		t.Fatal(err)
	}
	merged, _, _, err := d.MergeChannels(ctx, MergeChannelsInput{
		SourceChannelIDs: []string{article.ChannelID, other.ID}, Name: "Library",
	}, "test")
	if err != nil {
		t.Fatal(err)
	}
	snapshot := filepath.Join(t.TempDir(), "snapshot.db")
	if err := d.VacuumInto(ctx, snapshot); err != nil {
		t.Fatal(err)
	}
	if err := PrepareBackup(ctx, snapshot, nil, []string{missing}); err != nil {
		t.Fatal(err)
	}
	restored := openTestDB(t)
	if _, err := restored.RestoreFromSnapshot(ctx, snapshot, ""); err != nil {
		t.Fatal(err)
	}
	if id, _, err := restored.ResolveChannel(ctx, article.ChannelID); err != nil || id != merged.TargetChannel.ID {
		t.Fatalf("restored redirect: %q, %v", id, err)
	}
	link, err := restored.GetLinkEmbed(ctx, article.Links[0].ID)
	if err != nil || link.MediaHydrated || len(link.Media) != 1 || link.Media[0].BlobHash != saved {
		t.Fatalf("expected a retryable link preserving its available figure: %+v, %v", link, err)
	}
	if original, err := d.GetLinkEmbed(ctx, link.ID); err != nil || !original.MediaHydrated || len(original.Media) != 2 {
		t.Fatalf("preparing the snapshot changed the live article: %+v, %v", original, err)
	}
}

func TestLinkEmbedMediaMigrationVisibilityCopyGCAndBackup(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "legacy.db")

	// 1. Seed a legacy pre-change database without media_hydrated or link_embed_media.
	raw, err := sql.Open("sqlite", sqliteFileURI(dbPath))
	if err != nil {
		t.Fatal(err)
	}
	legacySchema := `
		CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT NOT NULL);
		INSERT INTO meta VALUES ('schema_version', '8'), ('seq', '1');
		CREATE TABLE categories (id TEXT PRIMARY KEY, name TEXT NOT NULL, position INTEGER NOT NULL DEFAULT 0, collapsed INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL);
		CREATE TABLE channels (id TEXT PRIMARY KEY, slug TEXT NOT NULL UNIQUE, name TEXT NOT NULL, icon TEXT NOT NULL DEFAULT '', category_id TEXT, position INTEGER NOT NULL DEFAULT 0, kind TEXT NOT NULL DEFAULT 'stream', default_view TEXT NOT NULL DEFAULT 'stream', default_ttl_sec INTEGER, settings_json TEXT NOT NULL DEFAULT '{}', created_at TEXT NOT NULL);
		CREATE TABLE threads (id TEXT PRIMARY KEY, channel_id TEXT NOT NULL, parent_item_id TEXT, title TEXT NOT NULL, icon TEXT NOT NULL DEFAULT '', archived INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL, last_activity_at TEXT NOT NULL);
		CREATE TABLE items (id TEXT PRIMARY KEY, seq INTEGER NOT NULL, channel_id TEXT NOT NULL, thread_id TEXT, author_kind TEXT NOT NULL DEFAULT 'user', author_name TEXT NOT NULL DEFAULT '', actor_id TEXT NOT NULL DEFAULT '', source_device TEXT NOT NULL DEFAULT '', body TEXT NOT NULL DEFAULT '', pinned INTEGER NOT NULL DEFAULT 0, pinned_at TEXT, pinned_by TEXT NOT NULL DEFAULT '', expires_at TEXT, metadata_json TEXT NOT NULL DEFAULT '{}', created_at TEXT NOT NULL, updated_at TEXT NOT NULL, deleted_at TEXT);
		CREATE TABLE attachments (id TEXT PRIMARY KEY, item_id TEXT NOT NULL, kind TEXT NOT NULL, storage_mode TEXT NOT NULL DEFAULT 'managed', storage_backend TEXT NOT NULL DEFAULT 'local', blob_hash TEXT NOT NULL DEFAULT '', linked_path TEXT NOT NULL DEFAULT '', filename TEXT NOT NULL, mime_type TEXT NOT NULL DEFAULT '', size_bytes INTEGER NOT NULL DEFAULT 0, width INTEGER, height INTEGER, duration_ms INTEGER, sample_rate INTEGER, thumb_path TEXT NOT NULL DEFAULT '', waveform_json TEXT NOT NULL DEFAULT '', extracted_text TEXT NOT NULL DEFAULT '', created_at TEXT NOT NULL);
		CREATE TABLE link_embeds (id TEXT PRIMARY KEY, item_id TEXT NOT NULL, url TEXT NOT NULL, canonical_url TEXT NOT NULL DEFAULT '', domain TEXT NOT NULL DEFAULT '', title TEXT NOT NULL DEFAULT '', description TEXT NOT NULL DEFAULT '', image_blob_hash TEXT NOT NULL DEFAULT '', favicon_hash TEXT NOT NULL DEFAULT '', article_markdown TEXT NOT NULL DEFAULT '', article_text TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT 'pending', created_at TEXT NOT NULL);
		CREATE TABLE upload_sessions (id TEXT PRIMARY KEY, filename TEXT NOT NULL, mime_type TEXT NOT NULL DEFAULT 'application/octet-stream', total_size INTEGER NOT NULL DEFAULT 0, received_bytes INTEGER NOT NULL DEFAULT 0, temp_path TEXT NOT NULL, sha256 TEXT NOT NULL DEFAULT '', status TEXT NOT NULL DEFAULT 'open', created_at TEXT NOT NULL);
		CREATE TABLE shares (id TEXT PRIMARY KEY, token TEXT NOT NULL UNIQUE, item_ids_json TEXT NOT NULL, title TEXT NOT NULL DEFAULT '', created_by TEXT NOT NULL DEFAULT '', expires_at TEXT NOT NULL, revoked_at TEXT, created_at TEXT NOT NULL);
		INSERT INTO channels (id, slug, name, created_at) VALUES ('ch1', 'general', 'general', '2026-01-01T00:00:00Z');
		INSERT INTO items (id, seq, channel_id, body, created_at, updated_at) VALUES ('item1', 1, 'ch1', 'https://paradigm.xyz/writing/liquid-software', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z');
		INSERT INTO link_embeds (id, item_id, url, domain, title, article_markdown, article_text, status, created_at)
		VALUES ('lnk1', 'item1', 'https://paradigm.xyz/writing/liquid-software', 'paradigm.xyz', 'Liquid Software', '![Fig 1](https://cdn.example/1.png)', 'Body', 'ready', '2026-01-01T00:00:00Z');
	`
	if _, err := raw.Exec(legacySchema); err != nil {
		raw.Close()
		t.Fatal(err)
	}
	raw.Close()

	// SnapshotContents must also work on pre-migration legacy snapshots without link_embed_media!
	if _, err := SnapshotContents(ctx, dbPath); err != nil {
		t.Fatalf("SnapshotContents on legacy DB failed: %v", err)
	}

	// Open with migrations -> must add media_hydrated=0 and link_embed_media table cleanly.
	d, err := Open(dbPath)
	if err != nil {
		t.Fatalf("Open migrated DB: %v", err)
	}
	defer d.Close()

	legacyItem, err := d.GetItem(ctx, "item1")
	if err != nil || len(legacyItem.Links) != 1 || legacyItem.Links[0].MediaHydrated {
		t.Fatalf("unexpected migrated legacy item: %+v err=%v", legacyItem, err)
	}

	// 2. Save inline media and verify visibility, backup contents, and non-pollution of attachments.
	h1 := strings.Repeat("1", 64)
	h2 := strings.Repeat("2", 64)
	updatedLink, ev, err := d.SaveLinkEmbedMedia(ctx, "lnk1", []model.LinkMedia{
		{URL: "https://cdn.example/1.png", BlobHash: h1, MimeType: "image/png", Width: 800, Height: 400, SizeBytes: 12345, Transparent: true},
		{URL: "https://cdn.example/2.svg", BlobHash: h2, MimeType: "image/svg+xml", Width: 400, Height: 200, SizeBytes: 2048, Transparent: true},
	})
	if err != nil || ev == nil || !updatedLink.MediaHydrated || len(updatedLink.Media) != 2 {
		t.Fatalf("SaveLinkEmbedMedia failed: %+v err=%v", updatedLink, err)
	}

	if vis, err := d.BlobVisible(ctx, h1); err != nil || !vis {
		t.Fatalf("BlobVisible(%s) = %v, %v; want true", h1, vis, err)
	}
	if managed, err := d.ListManagedBlobs(ctx); err != nil || len(managed) != 0 {
		t.Fatalf("inline article media polluted attachments/managed blobs: %+v err=%v", managed, err)
	}
	bc, err := d.BackupContents(ctx)
	if err != nil || !slices.Contains(bc.LinkImages, h1) || !slices.Contains(bc.LinkImages, h2) {
		t.Fatalf("BackupContents missing inline article image hashes: %+v err=%v", bc.LinkImages, err)
	}

	// 3. Copy item -> must copy link_embed_media so shared blobs stay protected across GC!
	copied, _, err := d.CopyItems(ctx, CopyItemsInput{
		ChannelID: "ch1",
		Entries:   []CopyEntry{{ItemID: "item1"}},
	})
	if err != nil || len(copied) != 1 || len(copied[0].Links) != 1 || len(copied[0].Links[0].Media) != 2 || !copied[0].Links[0].MediaHydrated {
		t.Fatalf("CopyItems did not copy link_embed_media: %+v err=%v", copied, err)
	}

	// Soft-delete + purge original item1 -> blobs MUST NOT be orphaned because copied[0] still references them!
	if _, err := d.SoftDeleteItem(ctx, "item1", "user"); err != nil {
		t.Fatal(err)
	}
	res1, err := d.PurgeTrash(ctx, "item", "item1")
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(res1.Orphans, h1) || slices.Contains(res1.Orphans, h2) {
		t.Fatalf("GC prematurely orphaned still-referenced article media: %+v", res1.Orphans)
	}
	if vis, err := d.BlobVisible(ctx, h1); err != nil || !vis {
		t.Fatalf("expected blob to stay visible via copy")
	}

	// Soft-delete + purge copied[0] -> NOW both blobs MUST be returned as orphans!
	if _, err := d.SoftDeleteItem(ctx, copied[0].ID, "user"); err != nil {
		t.Fatal(err)
	}
	if vis, err := d.BlobVisible(ctx, h1); err != nil || vis {
		t.Fatalf("expected soft-deleted article media blob to be hidden, got %v err=%v", vis, err)
	}
	res2, err := d.PurgeTrash(ctx, "item", copied[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(res2.Orphans, h1) || !slices.Contains(res2.Orphans, h2) {
		t.Fatalf("expected purged unreferenced article media in orphans, got %+v", res2.Orphans)
	}
}

func TestVisualBundleProjectionCopyGCBackupAndOmissions(t *testing.T) {
	ctx := t.Context()
	d := openTestDB(t)
	ch, err := d.GetChannel(ctx, "general")
	if err != nil {
		t.Fatal(err)
	}
	item, _, err := d.CreateItem(ctx, CreateItemInput{
		ChannelID: ch.ID,
		Body:      "https://hatchery.build/blog/part2",
	})
	if err != nil {
		t.Fatal(err)
	}
	linkID := item.Links[0].ID

	styleHash := strings.Repeat("a", 64)
	bundleHash := strings.Repeat("b", 64)
	imgHash := strings.Repeat("c", 64)
	styleKey := "https://hatchery.build/blog/part2#wzyrm-style-" + styleHash
	bundleKey := "https://hatchery.build/blog/part2#wzyrm-capsules-" + bundleHash
	capSlot := "https://hatchery.build/blog/part2#wzyrm-capsule-cap-1"
	imgKey := "https://hatchery.build/assets/fig.png"

	if !IsReservedFigureURL(styleKey) || !IsReservedFigureURL(bundleKey) || !IsReservedFigureURL(capSlot) {
		t.Fatalf("expected reserved figure checks true for style/bundle/capsule keys")
	}
	if !IsVisualStyleURL(styleKey) || !IsVisualBundleURL(bundleKey) || !IsCapsuleSlotURL(capSlot) {
		t.Fatalf("unexpected helper classification for visual bundle keys")
	}

	if _, err := d.SetArchivedLink(ctx, model.LinkEmbed{
		ID:              linkID,
		CanonicalURL:    "https://hatchery.build/blog/part2",
		Domain:          "hatchery.build",
		Title:           "Part 2",
		ArticleMarkdown: "Intro.\n\n![Architecture](" + capSlot + ")\n\n![Photo](" + imgKey + ")",
		ArticleText:     "Intro.",
		ArchiveVersion:  2,
		CaptureMode:     "static",
		MediaHydrated:   true,
		Media: []model.LinkMedia{
			{URL: styleKey, BlobHash: styleHash, MimeType: "text/css", SizeBytes: 4096},
			{URL: bundleKey, BlobHash: bundleHash, MimeType: "application/vnd.wzyrm.capsules+json", SizeBytes: 8192},
			{URL: imgKey, BlobHash: imgHash, MimeType: "image/png", Width: 600, Height: 300, SizeBytes: 2048},
		},
	}); err != nil {
		t.Fatal(err)
	}

	got, err := d.GetLinkEmbed(ctx, linkID)
	if err != nil {
		t.Fatal(err)
	}
	if got.ArchiveVersion != 2 || got.CaptureMode != "static" {
		t.Fatalf("unexpected archive metadata: version=%d mode=%q", got.ArchiveVersion, got.CaptureMode)
	}
	if got.VisualStyleURL != "/api/v1/blobs/"+styleHash || got.VisualBundleURL != "/api/v1/blobs/"+bundleHash {
		t.Fatalf("visual bundle URLs not projected: style=%q bundle=%q", got.VisualStyleURL, got.VisualBundleURL)
	}
	// CRITICAL: style & bundle support blobs MUST be filtered OUT of link.Media!
	if len(got.Media) != 1 || got.Media[0].URL != imgKey {
		t.Fatalf("expected link.Media to contain only image rows, got %+v", got.Media)
	}
	if len(got.Omissions) != 0 {
		t.Fatalf("expected 0 omissions when visual bundle present, got %+v", got.Omissions)
	}

	// Visibility + BackupContents MUST still include style & bundle blobs!
	for _, h := range []string{styleHash, bundleHash, imgHash} {
		if vis, err := d.BlobVisible(ctx, h); err != nil || !vis {
			t.Fatalf("BlobVisible(%s) = %v, %v; want true", h, vis, err)
		}
	}
	bc, err := d.BackupContents(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{styleHash, bundleHash, imgHash} {
		if !slices.Contains(bc.LinkImages, h) {
			t.Fatalf("BackupContents missing visual blob %s: %+v", h, bc.LinkImages)
		}
	}

	// CopyItems preserves archive_version, capture_mode, projected URLs, and protects shared blobs across GC.
	copied, _, err := d.CopyItems(ctx, CopyItemsInput{
		ChannelID: ch.ID,
		Entries:   []CopyEntry{{ItemID: item.ID}},
	})
	if err != nil || len(copied) != 1 || len(copied[0].Links) != 1 {
		t.Fatalf("CopyItems failed: %+v err=%v", copied, err)
	}
	cpLink := copied[0].Links[0]
	if cpLink.ArchiveVersion != 2 || cpLink.CaptureMode != "static" ||
		cpLink.VisualStyleURL != "/api/v1/blobs/"+styleHash ||
		cpLink.VisualBundleURL != "/api/v1/blobs/"+bundleHash ||
		len(cpLink.Media) != 1 {
		t.Fatalf("copied link lost visual bundle metadata: %+v", cpLink)
	}

	// Backup snapshot with missing bundleHash -> restored link reports honest omission on cap-1.
	snap := filepath.Join(t.TempDir(), "snap.db")
	if err := d.VacuumInto(ctx, snap); err != nil {
		t.Fatal(err)
	}
	if err := PrepareBackup(ctx, snap, nil, []string{bundleHash}); err != nil {
		t.Fatal(err)
	}
	restored := openTestDB(t)
	if _, err := restored.RestoreFromSnapshot(ctx, snap, ""); err != nil {
		t.Fatal(err)
	}
	rLink, err := restored.GetLinkEmbed(ctx, linkID)
	if err != nil {
		t.Fatal(err)
	}
	if rLink.VisualBundleURL != "" || rLink.VisualStyleURL != "/api/v1/blobs/"+styleHash {
		t.Fatalf("expected missing bundle stripped and style kept: %+v", rLink)
	}
	if len(rLink.Omissions) != 1 || rLink.Omissions[0].Kind != "svg_failed" || rLink.Omissions[0].Reason != "archived_asset_missing" {
		t.Fatalf("expected honest archived_asset_missing omission for lost capsule bundle, got %+v", rLink.Omissions)
	}

	// Purge original -> blobs stay alive due to copied item. Purge copy -> all 3 blobs orphaned.
	if _, err := d.SoftDeleteItem(ctx, item.ID, "user"); err != nil {
		t.Fatal(err)
	}
	p1, err := d.PurgeTrash(ctx, "item", item.ID)
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(p1.Orphans, styleHash) || slices.Contains(p1.Orphans, bundleHash) {
		t.Fatalf("prematurely orphaned shared visual blobs: %+v", p1.Orphans)
	}
	if _, err := d.SoftDeleteItem(ctx, copied[0].ID, "user"); err != nil {
		t.Fatal(err)
	}
	p2, err := d.PurgeTrash(ctx, "item", copied[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, h := range []string{styleHash, bundleHash, imgHash} {
		if !slices.Contains(p2.Orphans, h) {
			t.Fatalf("expected purged visual blob %s in orphans, got %+v", h, p2.Orphans)
		}
	}
}
