package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

func checkItemWrite(scopes []string, slug string) error {
	if scopes != nil && !TokenHasScope(scopes, "items:write:"+slug) {
		return fmt.Errorf("%w: missing required scope: items:write:%s", ErrForbidden, slug)
	}
	return nil
}

func checkChannelWriteTx(ctx context.Context, tx *sql.Tx, scopes []string, channelID string) error {
	var err error
	scopes, err = tokenScopesForTx(ctx, tx, "", scopes)
	if err != nil {
		return err
	}
	if scopes == nil || TokenHasScope(scopes, "items:write:*") {
		return nil
	}
	var slug string
	err = tx.QueryRowContext(ctx, "SELECT slug FROM channels WHERE id=?", channelID).Scan(&slug)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	return checkItemWrite(scopes, slug)
}

func (d *DB) BlobVisible(ctx context.Context, hash string) (bool, error) {
	var q sqlQueryer = d.sql
	var allowed *string
	if tokenID := tokenIDFromContext(ctx); tokenID != "" {
		// A merge must not change the token grants between authorization and the reference check.
		tx, err := d.sql.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
		if err != nil {
			return false, err
		}
		defer tx.Rollback()
		q = tx
		scopes, err := tokenScopesForTx(ctx, tx, tokenID, nil)
		if err != nil {
			return false, err
		}
		allowed, err = blobChannelFilter(scopes)
		if err != nil {
			return false, err
		}
	}
	var visible bool
	err := q.QueryRowContext(ctx, `WITH refs AS (
		SELECT item_id FROM attachments WHERE storage_mode!='linked' AND blob_hash=?1 AND deleted_at IS NULL
		UNION ALL
		SELECT item_id FROM link_embeds WHERE image_blob_hash=?1 OR favicon_hash=?1
		UNION ALL
		SELECT l.item_id FROM link_embed_media m JOIN link_embeds l ON l.id=m.link_id WHERE m.blob_hash=?1
	) SELECT EXISTS(
		SELECT 1 FROM refs JOIN items i ON i.id=refs.item_id WHERE i.deleted_at IS NULL
		AND (?2 IS NULL OR i.channel_id IN (SELECT id FROM channels WHERE slug IN (SELECT value FROM json_each(?2))))
	)`, hash, allowed).Scan(&visible)
	return visible, err
}

type TrashEntry struct {
	Kind          string    `json:"kind"`
	ID            string    `json:"id"`
	ItemID        string    `json:"item_id"`
	ChannelID     string    `json:"channel_id"`
	ChannelSlug   string    `json:"channel_slug"`
	Body          string    `json:"body,omitempty"`
	Filename      string    `json:"filename,omitempty"`
	FileCount     int       `json:"file_count,omitempty"`
	ParentDeleted bool      `json:"parent_deleted,omitempty"`
	DeletedAt     time.Time `json:"deleted_at"`
}

const trashTargets = `
	SELECT 'item' AS kind, id, id AS item_id, channel_id, deleted_at FROM items WHERE deleted_at IS NOT NULL
	UNION ALL
	SELECT 'attachment', a.id, a.item_id, i.channel_id, a.deleted_at
	FROM attachments a JOIN items i ON i.id=a.item_id WHERE a.deleted_at IS NOT NULL`

const trashOrder = " ORDER BY t.deleted_at DESC, t.id DESC, t.kind"

func addTrashVersion(h hash.Hash, kind, id string, deleted time.Time) {
	fmt.Fprintf(h, "%q %q %s\n", kind, id, formatSortableTime(deleted))
}

// TrashVersion names the ordered deletion set returned by ListTrash.
func TrashVersion(entries []TrashEntry) string {
	h := sha256.New()
	for _, entry := range entries {
		addTrashVersion(h, entry.Kind, entry.ID, entry.DeletedAt)
	}
	return fmt.Sprintf("%x", h.Sum(nil))
}

func (d *DB) ListTrash(ctx context.Context, scopes []string, countOnly bool) ([]TrashEntry, int, error) {
	source := " FROM (" + trashTargets + ") t JOIN channels c ON c.id=t.channel_id"
	var args []any
	if scopes != nil && !TokenHasScope(scopes, "items:write:*") {
		data, err := json.Marshal(scopes)
		if err != nil {
			return nil, 0, err
		}
		source += " AND 'items:write:' || c.slug IN (SELECT value FROM json_each(?))"
		args = append(args, string(data))
	}
	entries := []TrashEntry{}
	if countOnly {
		var n int
		err := d.sql.QueryRowContext(ctx, "SELECT COUNT(*)"+source, args...).Scan(&n)
		return entries, n, err
	}
	rows, err := d.sql.QueryContext(ctx, `
		SELECT t.kind, t.id, t.item_id, c.id, c.slug, t.deleted_at,
			CASE WHEN t.kind='item' THEN substr(i.body,1,320) ELSE '' END,
			COALESCE(a.filename, files.filename, ''), COALESCE(files.n, 0),
			t.kind='attachment' AND i.deleted_at IS NOT NULL`+source+`
		JOIN items i ON i.id=t.item_id
		LEFT JOIN attachments a ON t.kind='attachment' AND a.id=t.id
		LEFT JOIN (
			SELECT f.item_id, MIN(f.filename) AS filename, COUNT(*) AS n
			FROM items p JOIN attachments f ON f.item_id=p.id
			WHERE p.deleted_at IS NOT NULL AND f.deleted_at IS NULL GROUP BY f.item_id
		) files ON t.kind='item' AND files.item_id=t.item_id`+trashOrder, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	for rows.Next() {
		var row TrashEntry
		var deleted string
		if err := rows.Scan(&row.Kind, &row.ID, &row.ItemID, &row.ChannelID, &row.ChannelSlug,
			&deleted, &row.Body, &row.Filename, &row.FileCount, &row.ParentDeleted); err != nil {
			return nil, 0, err
		}
		row.DeletedAt = parseTime(deleted)
		entries = append(entries, row)
	}
	return entries, len(entries), rows.Err()
}

func (d *DB) Restore(ctx context.Context, kind, id, actorID string, scopes ...string) (*model.Item, *model.Event, error) {
	return d.RestoreVersion(ctx, kind, id, actorID, "", scopes...)
}

func (d *DB) RestoreVersion(ctx context.Context, kind, id, actorID, expected string, scopes ...string) (*model.Item, *model.Event, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	var itemID, slug, deleted string
	var parentDeleted bool
	err = tx.QueryRowContext(ctx, `SELECT t.item_id, c.slug, i.deleted_at IS NOT NULL, t.deleted_at
		FROM (`+trashTargets+`) t JOIN channels c ON c.id=t.channel_id JOIN items i ON i.id=t.item_id
		WHERE t.kind=? AND t.id=?`, kind, id).Scan(&itemID, &slug, &parentDeleted, &deleted)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	scopes, err = tokenScopesForTx(ctx, tx, "", scopes)
	if err != nil {
		return nil, nil, err
	}
	if err := checkItemWrite(scopes, slug); err != nil {
		return nil, nil, err
	}
	if expected != "" && parseTime(deleted).Format(time.RFC3339Nano) != expected {
		return nil, nil, fmt.Errorf("%w: This deletion changed. Check Recently Deleted.", ErrConflict)
	}
	eventType := "item.updated"
	if kind == "item" {
		eventType = "item.created"
		// An expired save must survive the next sweep. A moved thread may no longer belong to this channel.
		_, err = tx.ExecContext(ctx, `UPDATE items SET deleted_at=NULL,
			expires_at=CASE WHEN julianday(expires_at) <= julianday('now') THEN NULL ELSE expires_at END,
			thread_id=(SELECT id FROM threads WHERE id=items.thread_id AND channel_id=items.channel_id)
			WHERE id=?`, id)
	} else {
		if parentDeleted {
			return nil, nil, fmt.Errorf("%w: restore the post first", ErrConflict)
		}
		_, err = tx.ExecContext(ctx, `UPDATE attachments SET deleted_at=NULL WHERE id=?`, id)
	}
	if err != nil {
		return nil, nil, err
	}
	item, err := d.getItemQ(ctx, tx, itemID)
	if err != nil {
		return nil, nil, err
	}
	ev, err := d.recordItemChangeTx(ctx, tx, item, actorID, eventType, time.Now().UTC())
	if err != nil {
		return nil, nil, err
	}
	return item, ev, tx.Commit()
}

type PurgeResult struct {
	AttachmentIDs []string
	Orphans       []string
	Count         int
}

// The caller holds the storage removal lock until orphaned blobs have been deleted.
func (d *DB) PurgeTrash(ctx context.Context, kind, id string, scopes ...string) (PurgeResult, error) {
	return d.PurgeTrashVersion(ctx, kind, id, "", scopes...)
}

// A guarded purge compares the confirmed deletion(s) under the same lock as removal.
func (d *DB) PurgeTrashVersion(ctx context.Context, kind, id, expected string, scopes ...string) (PurgeResult, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	var result PurgeResult
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return result, err
	}
	defer tx.Rollback()

	scopes, err = tokenScopesForTx(ctx, tx, "", scopes)
	if err != nil {
		return result, err
	}
	q := "SELECT t.kind, t.id, c.slug, t.deleted_at FROM (" + trashTargets + ") t JOIN channels c ON c.id=t.channel_id"
	var args []any
	if kind != "" || id != "" {
		q += " WHERE t.kind=? AND t.id=?"
		args = append(args, kind, id)
	} else if expected != "" {
		q += trashOrder
	}
	rows, err := tx.QueryContext(ctx, q, args...)
	if err != nil {
		return result, err
	}
	defer rows.Close()
	items, files := []string{}, []string{}
	h := sha256.New()
	var version string
	for rows.Next() {
		var k, target, slug, deleted string
		if err := rows.Scan(&k, &target, &slug, &deleted); err != nil {
			return result, err
		}
		if err := checkItemWrite(scopes, slug); err != nil {
			return result, err
		}
		if expected != "" {
			if kind == "" {
				addTrashVersion(h, k, target, parseTime(deleted))
			} else {
				version = parseTime(deleted).Format(time.RFC3339Nano)
			}
		}
		if k == "item" {
			items = append(items, target)
		} else {
			files = append(files, target)
		}
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	if expected != "" {
		if kind == "" {
			version = fmt.Sprintf("%x", h.Sum(nil))
		}
		if version != expected {
			return result, fmt.Errorf("%w: Trash changed. Review it before deleting again.", ErrConflict)
		}
	}
	result.Count = len(items) + len(files)
	if result.Count == 0 {
		if kind != "" {
			return result, ErrNotFound
		}
		return result, nil
	}
	posts, _ := json.Marshal(items)
	attachments, _ := json.Marshal(files)
	const firstIDs = "(SELECT value FROM json_each(?1))"
	const secondIDs = "(SELECT value FROM json_each(?2))"
	rows, err = tx.QueryContext(ctx, `
		SELECT id, CASE WHEN storage_mode!='linked' THEN blob_hash ELSE '' END FROM attachments
		WHERE item_id IN `+firstIDs+` OR id IN `+secondIDs+`
		UNION ALL SELECT '', image_blob_hash FROM link_embeds WHERE item_id IN `+firstIDs+`
		UNION ALL SELECT '', favicon_hash FROM link_embeds WHERE item_id IN `+firstIDs+`
		UNION ALL SELECT '', m.blob_hash FROM link_embed_media m JOIN link_embeds l ON l.id=m.link_id WHERE l.item_id IN `+firstIDs, string(posts), string(attachments))
	if err != nil {
		return result, err
	}
	defer rows.Close()
	candidates := []string{}
	for rows.Next() {
		var file, hash string
		if err := rows.Scan(&file, &hash); err != nil {
			return result, err
		}
		if file != "" {
			result.AttachmentIDs = append(result.AttachmentIDs, file)
		}
		if hash != "" {
			candidates = append(candidates, hash)
		}
	}
	if err := rows.Err(); err != nil {
		return result, err
	}

	// A thread cascades to replies. Detach it before purging only its parent.
	for _, stmt := range []string{
		"UPDATE threads SET parent_item_id=NULL WHERE parent_item_id IN " + firstIDs,
		"DELETE FROM watched_files WHERE item_id IN " + firstIDs,
		"DELETE FROM events WHERE item_id IN " + firstIDs + " AND type!='item.deleted'",
		"DELETE FROM link_embed_media WHERE link_id IN (SELECT id FROM link_embeds WHERE item_id IN " + firstIDs + ")",
		"DELETE FROM link_embeds WHERE item_id IN " + firstIDs,
		"DELETE FROM items WHERE id IN " + firstIDs,
	} {
		if _, err := tx.ExecContext(ctx, stmt, string(posts)); err != nil {
			return result, err
		}
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM attachments WHERE id IN "+firstIDs, string(attachments)); err != nil {
		return result, err
	}
	data, _ := json.Marshal(candidates)
	rows, err = tx.QueryContext(ctx, `
		SELECT DISTINCT h.value FROM json_each(?) h
		WHERE NOT EXISTS (SELECT 1 FROM attachments WHERE storage_mode!='linked' AND blob_hash=h.value)
		AND NOT EXISTS (SELECT 1 FROM link_embeds WHERE image_blob_hash=h.value OR favicon_hash=h.value)
		AND NOT EXISTS (SELECT 1 FROM link_embed_media WHERE blob_hash=h.value)
		AND NOT EXISTS (SELECT 1 FROM upload_sessions WHERE sha256=h.value AND status='complete' AND attached=0)`, string(data))
	if err != nil {
		return result, err
	}
	defer rows.Close()
	for rows.Next() {
		var hash string
		if err := rows.Scan(&hash); err != nil {
			return result, err
		}
		result.Orphans = append(result.Orphans, hash)
	}
	if err := rows.Err(); err != nil {
		return result, err
	}
	orphans, _ := json.Marshal(result.Orphans)
	if _, err := tx.ExecContext(ctx, "DELETE FROM upload_sessions WHERE attached=1 AND status='complete' AND sha256 IN "+firstIDs, string(orphans)); err != nil {
		return result, err
	}
	return result, tx.Commit()
}
