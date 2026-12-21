package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

// AttachmentForServing fetches only the fields used to stream original bytes and renditions.
// Metadata, extracted text, waveforms and tag hydration belong to GetAttachment.
func (d *DB) AttachmentForServing(ctx context.Context, id string) (*model.Attachment, error) {
	a := model.Attachment{ID: id}
	var created string
	err := d.sql.QueryRowContext(ctx, `
		SELECT a.kind, a.storage_mode, a.blob_hash, a.linked_path, a.filename, a.mime_type,
		       a.thumb_path, a.sprite_path, a.duration_ms, a.sprite_frames, a.created_at
		FROM attachments a JOIN items i ON i.id = a.item_id
		WHERE a.id = ? AND a.deleted_at IS NULL AND i.deleted_at IS NULL
	`, id).Scan(&a.Kind, &a.StorageMode, &a.BlobHash, &a.LinkedPath, &a.Filename, &a.MimeType,
		&a.ThumbPath, &a.SpritePath, &a.DurationMs, &a.SpriteFrames, &created)
	if err == sql.ErrNoRows {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	a.CreatedAt = parseTime(created)
	a.SetMediaURLs()
	return &a, nil
}

func (a CreateAttachmentInput) markUploadAttached(ctx context.Context, tx *sql.Tx) error {
	if a.UploadID == "" {
		return nil
	}
	_, err := tx.ExecContext(ctx, `UPDATE upload_sessions SET attached=1 WHERE id=? AND sha256=?`, a.UploadID, a.BlobHash)
	return err
}

func (d *DB) DeleteAttachment(ctx context.Context, id, actorID string, scopes ...string) (*model.Event, ViewAttachmentInfo, error) {
	return d.DeleteAttachmentAt(ctx, id, actorID, 0, scopes...)
}

func (d *DB) DeleteAttachmentAt(ctx context.Context, id, actorID string, expectedSeq int64, scopes ...string) (*model.Event, ViewAttachmentInfo, error) {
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
	scopes, err = tokenScopesForTx(ctx, tx, "", scopes)
	if err != nil {
		return nil, view, err
	}
	if err := checkItemWrite(scopes, item.ChannelSlug); err != nil {
		return nil, view, err
	}
	if expectedSeq != 0 && expectedSeq != item.Seq {
		return nil, view, ErrConflict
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
		deleted := time.Now().UTC()
		if _, err := tx.ExecContext(ctx, `UPDATE attachments SET deleted_at=? WHERE id=?`, formatSortableTime(deleted), id); err != nil {
			return nil, view, err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM offline_pins WHERE target_kind='attachment' AND target_id=?`, id); err != nil {
			return nil, view, err
		}
		ev, err = d.recordItemChangeTx(ctx, tx, item, actorID, "item.updated", deleted)
	}
	if err != nil {
		return nil, view, err
	}
	return ev, view, tx.Commit()
}

func (d *DB) recordItemChangeTx(ctx context.Context, tx *sql.Tx, item *model.Item, actorID, eventType string, at time.Time) (*model.Event, error) {
	seq, err := d.nextSeqTx(ctx, tx)
	if err != nil {
		return nil, err
	}
	item.Seq = seq
	item.UpdatedAt = at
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

	scopes, err = tokenScopesForTx(ctx, tx, "", scopes)
	if err != nil {
		return nil, nil, err
	}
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
		ev, err := d.recordItemChangeTx(ctx, tx, &items[i], actorID, "item.updated", time.Now().UTC())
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

// MediaPreviewBatch reads only preview fields and releases SQLite before any file checks.
func (d *DB) MediaPreviewBatch(ctx context.Context, before string) ([]model.Attachment, error) {
	var args []any
	cursor := ""
	if before != "" {
		cursor = " AND a.id < ?"
		args = append(args, before)
	}
	rows, err := d.sql.QueryContext(ctx, `
		SELECT a.id, a.kind, a.thumb_path, a.sprite_path, a.sprite_frames,
		       a.width, a.height, a.duration_ms, a.audio_channels, a.sample_rate, a.bit_depth,
		       a.waveform_json, a.metadata_json
		FROM attachments a JOIN items i ON i.id = a.item_id
		WHERE a.kind IN ('audio', 'video') AND i.deleted_at IS NULL AND a.deleted_at IS NULL`+
		cursor+` ORDER BY a.id DESC LIMIT 64`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var batch []model.Attachment
	for rows.Next() {
		var a model.Attachment
		var waveform, metadata string
		if err := rows.Scan(&a.ID, &a.Kind, &a.ThumbPath, &a.SpritePath, &a.SpriteFrames,
			&a.Width, &a.Height, &a.DurationMs, &a.AudioChannels, &a.SampleRate, &a.BitDepth,
			&waveform, &metadata); err != nil {
			return nil, err
		}
		if waveform != "" {
			_ = json.Unmarshal([]byte(waveform), &a.Waveform)
		}
		if metadata != "" {
			_ = json.Unmarshal([]byte(metadata), &a.Metadata)
		}
		batch = append(batch, a)
	}
	return batch, rows.Err()
}
