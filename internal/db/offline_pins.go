package db

import (
	"context"
	"database/sql"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

// Pins have polymorphic targets, so SQLite cannot cascade their foreign keys.
const pruneOfflinePins = `
	DELETE FROM offline_pins
	WHERE (target_kind = 'channel' AND NOT EXISTS (SELECT 1 FROM channels WHERE id = target_id))
	   OR (target_kind = 'item' AND NOT EXISTS (SELECT 1 FROM items WHERE id = target_id AND deleted_at IS NULL))
	   OR (target_kind = 'attachment' AND NOT EXISTS (
			SELECT 1 FROM attachments a JOIN items i ON i.id = a.item_id WHERE a.id = target_id AND a.deleted_at IS NULL AND i.deleted_at IS NULL
	   ))`

type ManagedBlobInfo struct {
	Hash      string
	SizeBytes int64
}

type ViewAttachmentInfo struct {
	ID          string
	AttachedAt  time.Time
	ChannelSlug string
	StorageMode string
	BlobHash    string
	LinkedPath  string
	Filename    string
	CreatedAt   time.Time
}

func (d *DB) ListManagedBlobs(ctx context.Context) ([]ManagedBlobInfo, error) {
	return listManagedBlobs(ctx, d.sql)
}

func ListSnapshotManagedBlobs(ctx context.Context, path string) ([]ManagedBlobInfo, error) {
	conn, err := sql.Open("sqlite", sqliteFileURI(path)+"?mode=ro")
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	return listManagedBlobs(ctx, conn)
}

func listManagedBlobs(ctx context.Context, q sqlQueryer) ([]ManagedBlobInfo, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT blob_hash, MAX(size_bytes) AS size_bytes
		FROM attachments
		WHERE storage_mode != 'linked' AND blob_hash != ''
		GROUP BY blob_hash
		ORDER BY blob_hash ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ManagedBlobInfo, 0)
	for rows.Next() {
		var b ManagedBlobInfo
		if err := rows.Scan(&b.Hash, &b.SizeBytes); err != nil {
			return nil, err
		}
		out = append(out, b)
	}
	return out, rows.Err()
}

func (d *DB) ListAllAttachmentsForViews(ctx context.Context) ([]ViewAttachmentInfo, error) {
	return d.listViews(ctx, "i.deleted_at IS NULL")
}

func listAttachmentsForViews(ctx context.Context, q sqlQueryer, channelID string) ([]ViewAttachmentInfo, error) {
	if channelID != "" {
		return listViewsQ(ctx, q, "i.deleted_at IS NULL AND i.channel_id = ?", channelID)
	}
	return listViewsQ(ctx, q, "i.deleted_at IS NULL")
}

func (d *DB) ListItemViews(ctx context.Context, ids []string) ([]ViewAttachmentInfo, error) {
	filter, args, err := itemIDFilter(ids)
	if err != nil {
		return nil, err
	}
	return d.listViews(ctx, "a.item_id IN "+filter, args...)
}

func (d *DB) ListLiveViewsForHashes(ctx context.Context, hashes []string) ([]ViewAttachmentInfo, error) {
	filter, args, err := itemIDFilter(hashes)
	if err != nil {
		return nil, err
	}
	return d.listViews(ctx, "a.blob_hash IN "+filter+" AND i.deleted_at IS NULL", args...)
}

func (d *DB) ListChannelViews(ctx context.Context, channel string) ([]ViewAttachmentInfo, error) {
	return d.listViews(ctx, "c.id = ? OR c.slug = ?", channel, channel)
}

const threadItemsFilter = `i.thread_id IN (
		WITH RECURSIVE nested(id) AS (
			SELECT ? UNION SELECT t.id FROM nested n JOIN items p ON p.thread_id=n.id
				JOIN threads t ON t.parent_item_id=p.id
		) SELECT id FROM nested)`

func (d *DB) ListThreadViews(ctx context.Context, thread string) ([]ViewAttachmentInfo, error) {
	return d.listViews(ctx, threadItemsFilter, thread)
}

func (d *DB) listViews(ctx context.Context, filter string, args ...any) ([]ViewAttachmentInfo, error) {
	return listViewsQ(ctx, d.sql, filter, args...)
}

func listViewsQ(ctx context.Context, q sqlQueryer, filter string, args ...any) ([]ViewAttachmentInfo, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT a.id, c.slug, a.storage_mode, a.blob_hash, a.linked_path, a.filename, i.created_at, a.created_at
		FROM attachments a
		JOIN items i ON i.id = a.item_id
		JOIN channels c ON c.id = i.channel_id
		WHERE a.deleted_at IS NULL AND (`+filter+`)`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ViewAttachmentInfo, 0)
	for rows.Next() {
		var v ViewAttachmentInfo
		var createdAt, attachedAt string
		if err := rows.Scan(&v.ID, &v.ChannelSlug, &v.StorageMode, &v.BlobHash, &v.LinkedPath, &v.Filename, &createdAt, &attachedAt); err != nil {
			return nil, err
		}
		v.CreatedAt = parseTime(createdAt)
		v.AttachedAt = parseTime(attachedAt)
		out = append(out, v)
	}
	return out, rows.Err()
}

func normalizeOfflinePinKind(kind string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "attachment", "item", "channel":
		return strings.ToLower(strings.TrimSpace(kind)), true
	default:
		return "", false
	}
}

func (d *DB) AddOfflinePin(ctx context.Context, targetKind, targetID string) (*model.OfflinePin, error) {
	kind, ok := normalizeOfflinePinKind(targetKind)
	if !ok {
		return nil, ErrInvalidInput
	}
	id := strings.TrimSpace(targetID)
	if id == "" {
		return nil, ErrInvalidInput
	}

	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	// Verify target exists and canonicalize channel slug -> channel ID.
	switch kind {
	case "attachment":
		if _, err := d.GetAttachment(ctx, id); err != nil {
			return nil, err
		}
	case "item":
		if _, err := d.GetItem(ctx, id); err != nil {
			return nil, err
		}
	case "channel":
		ch, err := d.GetChannel(ctx, id)
		if err != nil {
			return nil, err
		}
		id = ch.ID
	}

	now := time.Now().UTC()
	if _, err := d.sql.ExecContext(ctx, `
		INSERT INTO offline_pins (target_kind, target_id, created_at)
		VALUES (?, ?, ?)
		ON CONFLICT(target_kind, target_id) DO NOTHING
	`, kind, id, now.Format(time.RFC3339Nano)); err != nil {
		return nil, err
	}
	return &model.OfflinePin{
		TargetKind: kind,
		TargetID:   id,
		CreatedAt:  now,
	}, nil
}

func (d *DB) RemoveOfflinePin(ctx context.Context, targetKind, targetID string) error {
	kind, ok := normalizeOfflinePinKind(targetKind)
	if !ok {
		return ErrInvalidInput
	}
	id := strings.TrimSpace(targetID)
	if id == "" {
		return ErrInvalidInput
	}
	if kind == "channel" {
		if ch, err := d.GetChannel(ctx, id); err == nil {
			id = ch.ID
		}
	}
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	_, err := d.sql.ExecContext(ctx, `DELETE FROM offline_pins WHERE target_kind = ? AND target_id = ?`, kind, id)
	return err
}

func (d *DB) ListOfflinePins(ctx context.Context) ([]model.OfflinePin, error) {
	rows, err := d.sql.QueryContext(ctx, `
		SELECT target_kind, target_id, created_at
		FROM offline_pins
		ORDER BY created_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.OfflinePin, 0)
	for rows.Next() {
		var p model.OfflinePin
		var createdAt string
		if err := rows.Scan(&p.TargetKind, &p.TargetID, &createdAt); err != nil {
			return nil, err
		}
		p.CreatedAt = parseTime(createdAt)
		out = append(out, p)
	}
	return out, rows.Err()
}

func (d *DB) ListBlobHashesForTarget(ctx context.Context, targetKind, targetID string) ([]string, error) {
	kind, ok := normalizeOfflinePinKind(targetKind)
	if !ok {
		return nil, ErrInvalidInput
	}
	id := strings.TrimSpace(targetID)
	var query string
	switch kind {
	case "attachment":
		query = `SELECT DISTINCT a.blob_hash FROM attachments a JOIN items i ON i.id = a.item_id WHERE a.id = ? AND a.deleted_at IS NULL AND i.deleted_at IS NULL AND a.storage_mode != 'linked' AND a.blob_hash != ''`
	case "item":
		query = `SELECT DISTINCT a.blob_hash FROM attachments a JOIN items i ON i.id = a.item_id WHERE a.item_id = ? AND a.deleted_at IS NULL AND i.deleted_at IS NULL AND a.storage_mode != 'linked' AND a.blob_hash != ''`
	case "channel":
		if ch, err := d.GetChannel(ctx, id); err == nil {
			id = ch.ID
		}
		query = `SELECT DISTINCT a.blob_hash FROM attachments a JOIN items i ON i.id = a.item_id WHERE i.channel_id = ? AND a.deleted_at IS NULL AND i.deleted_at IS NULL AND a.storage_mode != 'linked' AND a.blob_hash != ''`
	}
	rows, err := d.sql.QueryContext(ctx, query, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var hashes []string
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err == nil && h != "" {
			hashes = append(hashes, h)
		}
	}
	return hashes, rows.Err()
}

func (d *DB) ListOfflinePinnedBlobHashes(ctx context.Context) (map[string]bool, error) {
	rows, err := d.sql.QueryContext(ctx, `
		SELECT DISTINCT a.blob_hash
		FROM attachments a
		JOIN items i ON i.id = a.item_id
		WHERE i.deleted_at IS NULL AND a.deleted_at IS NULL
		  AND a.storage_mode != 'linked'
		  AND a.blob_hash != ''
		  AND (
			EXISTS (SELECT 1 FROM offline_pins p WHERE p.target_kind = 'attachment' AND p.target_id = a.id)
			OR EXISTS (SELECT 1 FROM offline_pins p WHERE p.target_kind = 'item' AND p.target_id = i.id)
			OR EXISTS (SELECT 1 FROM offline_pins p WHERE p.target_kind = 'channel' AND p.target_id = i.channel_id)
		  )
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	keep := make(map[string]bool)
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err == nil && h != "" {
			keep[h] = true
		}
	}
	return keep, rows.Err()
}
