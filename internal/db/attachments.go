package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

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
	result, err := tx.ExecContext(ctx, `UPDATE upload_sessions SET attached=1,
		status=CASE WHEN ?='linked' THEN status ELSE 'complete' END
		WHERE id=? AND sha256=? AND status IN ('complete','staged')`, a.StorageMode, a.UploadID, a.BlobHash)
	if err != nil {
		return err
	}
	if n, err := result.RowsAffected(); err != nil || n != 1 {
		return fmt.Errorf("%w: Upload unavailable. Upload the file again.", ErrConflict)
	}
	return nil
}

// A matching capture retry consumes its fresh uploads without inserting any attachments.
// The caller holds the storage removal lock through deletion of the returned orphans.
func (d *DB) ConsumeReplayedUploads(ctx context.Context, in CreateItemInput, ids []string) ([]string, error) {
	var orphans []string
	err := d.withWriteLock(ctx, func(tx *sql.Tx) error {
		if err := in.rememberUploadRequest(ctx, tx); err != nil {
			return err
		}
		filter, args, err := itemIDFilter(ids)
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `UPDATE upload_sessions SET attached=1
			WHERE status='complete' AND attached=0 AND id IN `+filter+` RETURNING sha256`, args...)
		if err != nil {
			return err
		}
		defer rows.Close()
		candidates := make(map[string]struct{})
		for rows.Next() {
			var hash string
			if err := rows.Scan(&hash); err != nil {
				return err
			}
			candidates[hash] = struct{}{}
		}
		if err := rows.Err(); err != nil {
			return err
		}
		orphans, err = collectOrphanBlobsTx(ctx, tx, candidates)
		return err
	})
	return orphans, err
}

func (d *DB) writableAttachmentTx(ctx context.Context, tx *sql.Tx, id string, scopes []string) (*model.Item, int, error) {
	var parent string
	err := tx.QueryRowContext(ctx, `SELECT item_id FROM attachments WHERE id=? AND deleted_at IS NULL`, id).Scan(&parent)
	if err == sql.ErrNoRows {
		return nil, 0, ErrNotFound
	}
	if err != nil {
		return nil, 0, err
	}
	item, err := d.getItemQ(ctx, tx, parent)
	if err != nil {
		return nil, 0, err
	}
	scopes, err = tokenScopesForTx(ctx, tx, "", scopes)
	if err != nil {
		return nil, 0, err
	}
	if err := checkItemWrite(scopes, item.ChannelSlug); err != nil {
		return nil, 0, err
	}
	for i, att := range item.Attachments {
		if att.ID == id {
			return item, i, nil
		}
	}
	return nil, 0, ErrNotFound
}

func attachmentView(item *model.Item, att model.Attachment) ViewAttachmentInfo {
	return ViewAttachmentInfo{ID: att.ID, ChannelSlug: item.ChannelSlug, StorageMode: att.StorageMode, BlobHash: att.BlobHash,
		LinkedPath: att.LinkedPath, Filename: att.Filename, CreatedAt: item.CreatedAt, AttachedAt: att.CreatedAt}
}

type RenameAttachmentView func(old ViewAttachmentInfo, name string, peers []ViewAttachmentInfo) (undo func() error, err error)

// A media probe can finish after a rename. Only the name-derived fields follow
// the current suffix. Keep the original MIME type and all probed properties.
func syncFileTypeTx(ctx context.Context, tx *sql.Tx, file *model.Attachment) error {
	if file.Metadata["friendly_type"] == nil && file.Metadata["extension"] == nil {
		return nil
	}
	ext := model.FileExtension(file.Filename)
	if prev, _ := file.Metadata["extension"].(string); prev == ext {
		return nil
	}
	label := model.FriendlyFileType(ext, file.MimeType)
	if _, err := tx.ExecContext(ctx, `UPDATE attachments SET metadata_json = json_patch(metadata_json,
		json_object('extension', NULLIF(?, ''), 'friendly_type', ?)) WHERE id=?`, ext, label, file.ID); err != nil {
		return err
	}
	file.Metadata = maps.Clone(file.Metadata)
	file.Metadata["friendly_type"] = label
	if ext == "" {
		delete(file.Metadata, "extension")
	} else {
		file.Metadata["extension"] = ext
	}
	return nil
}

func (d *DB) RenameAttachment(ctx context.Context, id, filename, actorID string, renameView RenameAttachmentView, scopes ...string) (*model.Item, *model.Event, error) {
	name := strings.TrimSpace(filename)
	switch {
	case strings.Trim(name, ".") == "":
		return nil, nil, fmt.Errorf("%w: Enter a file name with at least one character other than a period.", ErrInvalidInput)
	case strings.ContainsAny(name, `/\`):
		return nil, nil, fmt.Errorf("%w: File names cannot contain slashes or backslashes.", ErrInvalidInput)
	case !utf8.ValidString(filename) || strings.IndexFunc(filename, unicode.IsControl) >= 0:
		return nil, nil, fmt.Errorf("%w: File names cannot contain control characters.", ErrInvalidInput)
	case len(name) > 240:
		return nil, nil, fmt.Errorf("%w: File names can be up to 240 bytes.", ErrInvalidInput)
	}

	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	item, idx, err := d.writableAttachmentTx(ctx, tx, id, scopes)
	if err != nil {
		return nil, nil, err
	}
	before := attachmentView(item, item.Attachments[idx])
	if before.Filename == name {
		return item, nil, nil
	}
	if _, err := tx.ExecContext(ctx, "UPDATE attachments SET filename=? WHERE id=?", name, id); err != nil {
		return nil, nil, err
	}
	file := &item.Attachments[idx]
	file.Filename = name
	if err := syncFileTypeTx(ctx, tx, file); err != nil {
		return nil, nil, err
	}
	ev, err := d.recordItemChangeTx(ctx, tx, item, actorID, "item.updated", time.Now().UTC())
	if err != nil {
		return nil, nil, err
	}
	var undo func() error
	if renameView != nil {
		// Multiple saves of the same bytes or linked source can share a mirror entry.
		peers, err := listViewsQ(ctx, tx, `a.blob_hash=? AND a.linked_path=? AND i.channel_id=?
			AND i.deleted_at IS NULL AND a.id!=?`, before.BlobHash, before.LinkedPath, item.ChannelID, id)
		if err != nil {
			return nil, nil, err
		}
		undo, err = renameView(before, name, peers)
		if err != nil {
			return nil, nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		if undo != nil {
			err = errors.Join(err, undo())
		}
		return nil, nil, err
	}
	return item, ev, nil
}

func (d *DB) DeleteAttachment(ctx context.Context, id, actorID string, scopes ...string) (*model.Event, ViewAttachmentInfo, error) {
	return d.DeleteAttachmentAt(ctx, id, actorID, 0, scopes...)
}

func (d *DB) DeleteAttachmentAt(ctx context.Context, id, actorID string, expectedSeq int64, scopes ...string) (*model.Event, ViewAttachmentInfo, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, ViewAttachmentInfo{}, err
	}
	defer tx.Rollback()
	item, i, err := d.writableAttachmentTx(ctx, tx, id, scopes)
	if err != nil {
		return nil, ViewAttachmentInfo{}, err
	}
	if expectedSeq != 0 && expectedSeq != item.Seq {
		return nil, ViewAttachmentInfo{}, ErrConflict
	}
	view := attachmentView(item, item.Attachments[i])
	item.Attachments = append(item.Attachments[:i], item.Attachments[i+1:]...)

	var ev *model.Event
	// Keep the last file with an otherwise empty post so one restore brings back both.
	if len(item.Attachments) == 0 && strings.TrimSpace(item.Body) == "" && len(item.Refs) == 0 && len(item.Links) == 0 && item.ReplyThreadID == nil {
		ev, err = d.softDeleteItemTx(ctx, tx, item.ID, actorID)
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
