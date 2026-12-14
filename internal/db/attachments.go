package db

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

func (a CreateAttachmentInput) markUploadAttached(ctx context.Context, tx *sql.Tx) error {
	if a.UploadID == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE upload_sessions SET attached=1 WHERE id=? AND sha256=?`, a.UploadID, a.BlobHash)
	return err
}

type AttachmentRemoval struct {
	Event      *model.Event
	Orphan     bool
	OtherViews []ViewAttachmentInfo
}

func (d *DB) DeleteAttachment(ctx context.Context, att *model.Attachment, channelID, actorID string) (*AttachmentRemoval, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	id := att.ItemID
	result, err := tx.ExecContext(ctx, `DELETE FROM attachments WHERE id=? AND item_id=? AND EXISTS (
        SELECT 1 FROM items WHERE id=? AND channel_id=? AND deleted_at IS NULL)`, att.ID, id, id, channelID)
	if err != nil {
		return nil, err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return nil, ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM offline_pins WHERE target_kind='attachment' AND target_id=?`, att.ID); err != nil {
		return nil, err
	}

	removed := &AttachmentRemoval{}
	if att.BlobHash != "" && att.StorageMode != "linked" {
		err := tx.QueryRowContext(ctx, `SELECT NOT (
            EXISTS (SELECT 1 FROM attachments WHERE blob_hash=?1) OR
            EXISTS (SELECT 1 FROM link_embeds WHERE image_blob_hash=?1 OR favicon_hash=?1) OR
            EXISTS (SELECT 1 FROM upload_sessions WHERE sha256=?1 AND status='complete' AND attached=0)
        )`, att.BlobHash).Scan(&removed.Orphan)
		if err != nil {
			return nil, err
		}
		if removed.Orphan {
			if _, err := tx.ExecContext(ctx, `DELETE FROM upload_sessions WHERE sha256=? AND attached=1`, att.BlobHash); err != nil {
				return nil, err
			}
		}
	}
	if !removed.Orphan {
		rows, err := tx.QueryContext(ctx, `SELECT a.filename, a.created_at, i.created_at FROM attachments a JOIN items i ON a.item_id=i.id
            WHERE a.blob_hash=? AND a.linked_path=? AND i.channel_id=? AND i.deleted_at IS NULL`, att.BlobHash, att.LinkedPath, channelID)
		if err != nil {
			return nil, err
		}
		defer rows.Close()
		for rows.Next() {
			var name, created, post string
			if err := rows.Scan(&name, &created, &post); err != nil {
				return nil, err
			}
			for _, ts := range []string{created, post} {
				removed.OtherViews = append(removed.OtherViews, ViewAttachmentInfo{Filename: name, CreatedAt: parseTime(ts)})
			}
		}
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}

	item, err := d.getItemQ(ctx, tx, id)
	if err != nil {
		return nil, err
	}
	if len(item.Attachments) == 0 && strings.TrimSpace(item.Body) == "" && len(item.Refs) == 0 {
		removed.Event, err = d.softDeleteItemTx(ctx, tx, id, actorID)
		if err != nil {
			return nil, err
		}
	} else {
		removed.Event, err = d.attachmentUpdateTx(ctx, tx, item, actorID)
		if err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return removed, nil
}

func (d *DB) attachmentUpdateTx(ctx context.Context, tx *sql.Tx, item *model.Item, actorID string) (*model.Event, error) {
	seq, err := d.nextSeqTx(ctx, tx)
	if err != nil {
		return nil, err
	}
	item.Seq = seq
	item.UpdatedAt = time.Now().UTC()
	if _, err := tx.ExecContext(ctx, `UPDATE items SET seq=?, updated_at=? WHERE id=?`, seq, item.UpdatedAt.Format(time.RFC3339Nano), item.ID); err != nil {
		return nil, err
	}
	if err := d.reindexItemTx(ctx, tx, item.ID); err != nil {
		return nil, err
	}
	ev := &model.Event{Type: "item.updated", Seq: seq, ItemID: item.ID, ChannelID: item.ChannelID, ThreadID: item.ThreadID, ActorID: actorID, Timestamp: item.UpdatedAt, Payload: item}
	return ev, d.appendEventTx(ctx, tx, ev)
}

func (d *DB) ModifyAttachmentTags(ctx context.Context, attachmentID string, addTags, removeTags []string, source, actorID string, scopes ...string) (*model.Item, []model.Event, error) {
	items, events, err := d.BatchModifyAttachmentTags(ctx, []string{attachmentID}, addTags, removeTags, source, actorID, scopes...)
	if err != nil {
		return nil, nil, err
	}
	return &items[0], events, nil
}

func (d *DB) BatchModifyAttachmentTags(ctx context.Context, ids, addTags, removeTags []string, source, actorID string, scopes ...string) ([]model.Item, []model.Event, error) {
	if len(ids) == 0 || len(ids) > 500 {
		return nil, nil, ErrInvalidInput
	}
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	in, args, err := itemIDFilter(ids)
	if err != nil {
		return nil, nil, err
	}
	// Check every parent under the write lock so a concurrent move cannot change the required scope.
	rows, err := tx.QueryContext(ctx, `
		SELECT i.id, c.slug, COUNT(*) FROM attachments a
		JOIN items i ON i.id = a.item_id JOIN channels c ON c.id = i.channel_id
		WHERE i.deleted_at IS NULL AND a.id IN `+in+` GROUP BY i.id`, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	var parents []string
	var found int
	for rows.Next() {
		var id, slug string
		var count int
		if err := rows.Scan(&id, &slug, &count); err != nil {
			return nil, nil, err
		}
		if scopes != nil && !TokenHasScope(scopes, "items:write:"+slug) {
			return nil, nil, fmt.Errorf("%w: missing required scope: items:write:%s", ErrForbidden, slug)
		}
		parents = append(parents, id)
		found += count
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	if found != len(ids) {
		return nil, nil, ErrNotFound
	}

	if source == "" {
		source = "manual"
	}
	now := time.Now().UTC()
	for _, raw := range addTags {
		name := normalizeTag(raw)
		if name == "" {
			continue
		}
		tagID, err := d.tagIDTx(ctx, tx, name, now)
		if err != nil {
			return nil, nil, err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO attachment_tags (attachment_id, tag_id, source)
			SELECT id, ?, ? FROM attachments WHERE id IN `+in, append([]any{tagID, source}, args...)...); err != nil {
			return nil, nil, err
		}
	}
	for _, raw := range removeTags {
		name := normalizeTag(raw)
		if name == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `
			DELETE FROM attachment_tags WHERE tag_id = (SELECT id FROM tags WHERE name = ?)
			AND attachment_id IN `+in, append([]any{name}, args...)...); err != nil {
			return nil, nil, err
		}
	}

	in, args, err = itemIDFilter(parents)
	if err != nil {
		return nil, nil, err
	}
	items, err := d.queryAndHydrateItemsQ(ctx, tx, `SELECT `+itemSelectColumns+`
		FROM items i JOIN channels c ON c.id = i.channel_id WHERE i.id IN `+in+` ORDER BY i.id`, args, len(parents), true)
	if err != nil {
		return nil, nil, err
	}
	events := make([]model.Event, len(items))
	for i := range items {
		ev, err := d.attachmentUpdateTx(ctx, tx, &items[i], actorID)
		if err != nil {
			return nil, nil, err
		}
		events[i] = *ev
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return items, events, nil
}
