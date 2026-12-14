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
		if _, err := tx.ExecContext(ctx, `DELETE FROM offline_pins WHERE target_kind='item' AND target_id=?`, id); err != nil {
			return nil, err
		}
		removed.Event, err = d.softDeleteItemTx(ctx, tx, id, actorID)
		if err != nil {
			return nil, err
		}
	} else {
		seq, err := d.nextSeqTx(ctx, tx)
		if err != nil {
			return nil, err
		}
		item.Seq = seq
		item.UpdatedAt = time.Now().UTC()
		if _, err := tx.ExecContext(ctx, `UPDATE items SET seq=?, updated_at=? WHERE id=?`, seq, item.UpdatedAt.Format(time.RFC3339Nano), id); err != nil {
			return nil, err
		}
		if err := d.reindexItemTx(ctx, tx, id); err != nil {
			return nil, err
		}
		removed.Event = &model.Event{Type: "item.updated", Seq: seq, ItemID: id, ChannelID: channelID, ThreadID: item.ThreadID, ActorID: actorID, Timestamp: item.UpdatedAt, Payload: item}
		if err := d.appendEventTx(ctx, tx, removed.Event); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return removed, nil
}
