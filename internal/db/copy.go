package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

type CopyEntry struct {
	ItemID       string `json:"item_id"`
	AttachmentID string `json:"attachment_id,omitempty"`
}

type CopyItemsInput struct {
	ChannelID    string
	ThreadID     *string
	Entries      []CopyEntry
	ActorID      string
	SourceDevice string
	Scopes       []string
	LinkPreview  func(path, oldID, newID string) string
}

// CopyItems creates one independently editable post per entry, in request order.
// Only the database supplies blob hashes, linked paths and attachment metadata.
func (d *DB) CopyItems(ctx context.Context, in CopyItemsInput) ([]model.Item, []model.Event, error) {
	if len(in.Entries) == 0 || len(in.Entries) > 500 {
		return nil, nil, fmt.Errorf("%w: choose between 1 and 500 entries", ErrInvalidInput)
	}
	seen := make(map[CopyEntry]bool, len(in.Entries))
	for _, e := range in.Entries {
		if e.ItemID == "" || seen[e] {
			return nil, nil, fmt.Errorf("%w: missing or repeated copy entry", ErrInvalidInput)
		}
		seen[e] = true
	}
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	if d.RelocatedTo(ctx) != "" {
		return nil, nil, fmt.Errorf("%w: library relocated", ErrConflict)
	}
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	var slug string
	var ttl sql.NullInt64
	err = tx.QueryRowContext(ctx, "SELECT slug, default_ttl_sec FROM channels WHERE id=?", in.ChannelID).Scan(&slug, &ttl)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	if err := checkItemWrite(in.Scopes, slug); err != nil {
		return nil, nil, err
	}
	now := time.Now().UTC()
	stamp := formatSortableTime(now)
	var expires any
	if ttl.Valid && ttl.Int64 > 0 {
		expires = formatSortableTime(now.Add(time.Duration(ttl.Int64) * time.Second))
	}
	if in.ThreadID != nil {
		res, err := tx.ExecContext(ctx, `UPDATE threads SET last_activity_at=?
			WHERE id=? AND channel_id=? AND archived=0 AND (parent_item_id IS NULL OR
			EXISTS (SELECT 1 FROM items WHERE id=threads.parent_item_id AND deleted_at IS NULL))`, stamp, *in.ThreadID, in.ChannelID)
		if err != nil {
			return nil, nil, err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return nil, nil, fmt.Errorf("%w: choose a thread in this channel", ErrInvalidInput)
		}
	}

	ids := make([]string, len(in.Entries))
	var seq int64
	if err := tx.QueryRowContext(ctx, `UPDATE meta SET value=value+?1 WHERE key='seq' RETURNING value-?1`, len(ids)).Scan(&seq); err != nil {
		return nil, nil, err
	}
	for i, entry := range in.Entries {
		seq++
		id := d.NewID()
		ids[i] = id
		res, err := tx.ExecContext(ctx, `INSERT INTO items
			(id,seq,channel_id,thread_id,actor_id,source_device,body,expires_at,metadata_json,created_at,updated_at)
			SELECT ?,?,?,?,?,?,body,?,metadata_json,?,? FROM items WHERE id=? AND deleted_at IS NULL`,
			id, seq, in.ChannelID, in.ThreadID, in.ActorID, in.SourceDevice, expires, stamp, stamp, entry.ItemID)
		if err != nil {
			return nil, nil, err
		}
		if n, _ := res.RowsAffected(); n != 1 {
			return nil, nil, ErrNotFound
		}
		if err := d.copyContentsTx(ctx, tx, entry, id, stamp, in.LinkPreview); err != nil {
			return nil, nil, err
		}
		if err := d.indexItemTx(ctx, tx, id, false); err != nil {
			return nil, nil, err
		}
	}

	data, _ := json.Marshal(ids)
	if err := indexFiles(ctx, tx, "a.item_id IN (SELECT value FROM json_each(?))", string(data)); err != nil {
		return nil, nil, err
	}
	items, err := d.hydratePage(ctx, tx, string(data), len(ids), true)
	if err != nil {
		return nil, nil, err
	}
	events := make([]model.Event, len(items))
	for i := range items {
		events[i] = model.Event{Seq: items[i].Seq, Type: "item.created", ChannelID: in.ChannelID, ThreadID: in.ThreadID,
			ItemID: items[i].ID, ActorID: in.ActorID, Timestamp: now, Payload: &items[i]}
		if err := d.appendEventTx(ctx, tx, &events[i]); err != nil {
			return nil, nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return items, events, nil
}

func (d *DB) copyContentsTx(ctx context.Context, tx *sql.Tx, source CopyEntry, id, stamp string, link func(string, string, string) string) error {
	for _, query := range []string{
		`INSERT INTO item_tags(item_id,tag_id,source) SELECT ?,tag_id,source FROM item_tags WHERE item_id=?`,
		`INSERT INTO item_refs(source_item_id,target_item_id,relation,position) VALUES(?,?,'copy',-1)`,
		`INSERT INTO item_refs(source_item_id,target_item_id,relation,position)
			SELECT ?,target_item_id,relation,position FROM item_refs WHERE source_item_id=? AND relation!='copy'`,
	} {
		if _, err := tx.ExecContext(ctx, query, id, source.ItemID); err != nil {
			return err
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT id FROM link_embeds WHERE item_id=? ORDER BY created_at,rowid`, source.ItemID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var old string
		if err := rows.Scan(&old); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO link_embeds
			(id,item_id,url,canonical_url,domain,title,description,image_blob_hash,favicon_hash,article_markdown,article_text,status,created_at)
			SELECT ?,?,url,canonical_url,domain,title,description,image_blob_hash,favicon_hash,article_markdown,article_text,status,?
			FROM link_embeds WHERE id=?`, d.NewID(), id, stamp, old)
		if err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	files, err := tx.QueryContext(ctx, `SELECT id,thumb_path,sprite_path FROM attachments
		WHERE item_id=?1 AND deleted_at IS NULL AND (?2='' OR id=?2) ORDER BY created_at,rowid`, source.ItemID, source.AttachmentID)
	if err != nil {
		return err
	}
	defer files.Close()
	fileIDs := make(map[string]string)
	for files.Next() {
		var old, thumb, sprite string
		if err := files.Scan(&old, &thumb, &sprite); err != nil {
			return err
		}
		newID := d.NewID()
		fileIDs[old] = newID
		if link != nil {
			thumb, sprite = link(thumb, old, newID), link(sprite, old, newID)
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO attachments
			(id,item_id,kind,storage_mode,storage_backend,blob_hash,linked_path,filename,mime_type,size_bytes,
			width,height,duration_ms,sample_rate,bit_depth,audio_channels,thumb_path,sprite_path,sprite_frames,
			waveform_json,extracted_text,transcript_cues_json,metadata_json,created_at)
			SELECT ?,?,kind,storage_mode,storage_backend,blob_hash,linked_path,filename,mime_type,size_bytes,
			width,height,duration_ms,sample_rate,bit_depth,audio_channels,?,?,sprite_frames,
			waveform_json,extracted_text,transcript_cues_json,metadata_json,? FROM attachments WHERE id=?`,
			newID, id, thumb, sprite, stamp, old)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO attachment_tags(attachment_id,tag_id,source)
			SELECT ?,tag_id,source FROM attachment_tags WHERE attachment_id=?`, newID, old); err != nil {
			return err
		}
	}
	if err := files.Err(); err != nil {
		return err
	}
	if len(fileIDs) == 0 && source.AttachmentID != "" {
		return fmt.Errorf("%w: the selected file is no longer on this post", ErrInvalidInput)
	}
	// Region names belong to attachment IDs. Exclude unpicked siblings.
	mapping, _ := json.Marshal(fileIDs)
	_, err = tx.ExecContext(ctx, `UPDATE items SET metadata_json=json_set(metadata_json,'$.audio_regions',
		json((SELECT json_group_object(m.value,json(r.value)) FROM json_each(items.metadata_json,'$.audio_regions') r
		 JOIN json_each(?) m ON m.key=r.key WHERE r.type='object')))
		WHERE id=? AND json_type(metadata_json,'$.audio_regions')='object'`, string(mapping), id)
	return err
}
