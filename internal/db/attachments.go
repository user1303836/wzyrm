package db

import (
	"context"
	"database/sql"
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

func (d *DB) DeleteAttachment(ctx context.Context, id, actorID string, scopes ...string) (*model.Event, ViewAttachmentInfo, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	var view ViewAttachmentInfo
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, view, err
	}
	defer tx.Rollback()

	var parent string
	err = tx.QueryRowContext(ctx, `SELECT item_id FROM attachments WHERE id=? AND deleted_at IS NULL`, id).Scan(&parent)
	if err == sql.ErrNoRows {
		return nil, view, ErrNotFound
	}
	if err != nil {
		return nil, view, err
	}
	item, err := d.getItemQ(ctx, tx, parent)
	if err != nil {
		return nil, view, err
	}
	if err := checkItemWrite(scopes, item.ChannelSlug); err != nil {
		return nil, view, err
	}
	for i, att := range item.Attachments {
		if att.ID == id {
			view = ViewAttachmentInfo{ID: id, ChannelSlug: item.ChannelSlug, StorageMode: att.StorageMode, BlobHash: att.BlobHash, LinkedPath: att.LinkedPath, Filename: att.Filename, CreatedAt: item.CreatedAt, AttachedAt: att.CreatedAt}
			item.Attachments = append(item.Attachments[:i], item.Attachments[i+1:]...)
			break
		}
	}

	var ev *model.Event
	// Keep the last file with an otherwise empty post so one restore brings back both.
	if len(item.Attachments) == 0 && strings.TrimSpace(item.Body) == "" && len(item.Refs) == 0 && len(item.Links) == 0 && item.ReplyThreadID == nil {
		ev, err = d.softDeleteItemTx(ctx, tx, parent, actorID)
	} else {
		if _, err := tx.ExecContext(ctx, `UPDATE attachments SET deleted_at=? WHERE id=?`, formatSortableTime(time.Now()), id); err != nil {
			return nil, view, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM offline_pins WHERE target_kind='attachment' AND target_id=?`, id); err != nil {
			return nil, view, err
		}
		ev, err = d.recordItemChangeTx(ctx, tx, item, actorID, "item.updated")
	}
	if err != nil {
		return nil, view, err
	}
	return ev, view, tx.Commit()
}

func (d *DB) recordItemChangeTx(ctx context.Context, tx *sql.Tx, item *model.Item, actorID, eventType string) (*model.Event, error) {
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
	ev := &model.Event{Type: eventType, Seq: seq, ItemID: item.ID, ChannelID: item.ChannelID, ThreadID: item.ThreadID, ActorID: actorID, Timestamp: item.UpdatedAt, Payload: item}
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
		WHERE i.deleted_at IS NULL AND a.deleted_at IS NULL AND a.id IN `+in+` GROUP BY i.id`, args...)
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
		if err := checkItemWrite(scopes, slug); err != nil {
			return nil, nil, err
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
		ev, err := d.recordItemChangeTx(ctx, tx, &items[i], actorID, "item.updated")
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
