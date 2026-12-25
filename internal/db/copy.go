package db

import (
	"context"
	"database/sql"
	"encoding/json"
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
	TokenID      string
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

	targetChannelID, slug, ttl, _, err := resolveChannelByIDQ(ctx, tx, in.ChannelID)
	if err != nil {
		return nil, nil, err
	}
	in.ChannelID = targetChannelID
	scopes, err := tokenScopesForTx(ctx, tx, in.TokenID, in.Scopes)
	if err != nil {
		return nil, nil, err
	}
	if err := checkItemWrite(scopes, slug); err != nil {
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

	type postCopy struct {
		CopyEntry
		ID string `json:"id"`
	}
	ids := make([]string, len(in.Entries))
	posts := make([]postCopy, len(ids))
	for i, entry := range in.Entries {
		ids[i] = d.NewID()
		posts[i] = postCopy{entry, ids[i]}
	}
	batch, _ := json.Marshal(posts)
	if scopes != nil {
		if !TokenHasScope(scopes, "channels:read") {
			return nil, nil, ErrForbidden
		}
		allowed, err := blobChannelFilter(scopes)
		if err != nil {
			return nil, nil, err
		}
		if allowed != nil {
			var denied bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(
				SELECT 1 FROM json_each(?) p WHERE NOT EXISTS (
					SELECT 1 FROM items i JOIN channels c ON c.id=i.channel_id
					WHERE i.id=p.value->>'item_id' AND i.deleted_at IS NULL
					AND c.slug IN (SELECT value FROM json_each(?))
				)
			)`, string(batch), *allowed).Scan(&denied); err != nil {
				return nil, nil, err
			}
			if denied {
				return nil, nil, ErrForbidden
			}
		}
	}
	var seq int64
	if err := tx.QueryRowContext(ctx, `UPDATE meta SET value=value+?1 WHERE key='seq' RETURNING value-?1`, len(ids)).Scan(&seq); err != nil {
		return nil, nil, err
	}
	res, err := tx.ExecContext(ctx, `INSERT INTO items
		(id,seq,channel_id,thread_id,actor_id,source_device,body,expires_at,metadata_json,created_at,updated_at)
		SELECT p.value->>'id',?+p.key+1,?,?,?,?,i.body,?,i.metadata_json,?,?
		FROM json_each(?) p JOIN items i ON i.id=p.value->>'item_id' WHERE i.deleted_at IS NULL`,
		seq, in.ChannelID, in.ThreadID, in.ActorID, in.SourceDevice, expires, stamp, stamp, string(batch))
	if err != nil {
		return nil, nil, err
	}
	if n, _ := res.RowsAffected(); n != int64(len(ids)) {
		return nil, nil, ErrNotFound
	}
	if err := d.copyContentsTx(ctx, tx, string(batch), stamp, in); err != nil {
		return nil, nil, err
	}
	for _, id := range ids {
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

func (d *DB) copyContentsTx(ctx context.Context, tx *sql.Tx, batch, stamp string, in CopyItemsInput) error {
	for _, query := range []string{
		`INSERT INTO item_tags(item_id,tag_id,source)
			SELECT p.value->>'id',t.tag_id,t.source FROM json_each(?) p JOIN item_tags t ON t.item_id=p.value->>'item_id'`,
		`INSERT INTO item_refs(source_item_id,target_item_id,relation,position)
			SELECT value->>'id',value->>'item_id','copy',-1 FROM json_each(?)`,
		`INSERT INTO item_refs(source_item_id,target_item_id,relation,position)
			SELECT p.value->>'id',r.target_item_id,r.relation,r.position
			FROM json_each(?) p JOIN item_refs r ON r.source_item_id=p.value->>'item_id' WHERE r.relation!='copy'`,
	} {
		if _, err := tx.ExecContext(ctx, query, batch); err != nil {
			return err
		}
	}
	rows, err := tx.QueryContext(ctx, `SELECT p.value->>'id',l.id FROM json_each(?) p
		JOIN link_embeds l ON l.item_id=p.value->>'item_id' ORDER BY p.key,l.created_at,l.rowid`, batch)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, old string
		if err := rows.Scan(&id, &old); err != nil {
			return err
		}
		newLinkID := d.NewID()
		_, err := tx.ExecContext(ctx, `INSERT INTO link_embeds
			(id,item_id,url,canonical_url,domain,title,description,image_blob_hash,favicon_hash,article_markdown,article_text,archive_version,capture_mode,media_hydrated,status,created_at)
			SELECT ?,?,url,canonical_url,domain,title,description,image_blob_hash,favicon_hash,article_markdown,article_text,archive_version,capture_mode,media_hydrated,status,?
			FROM link_embeds WHERE id=?`, newLinkID, id, stamp, old)
		if err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO link_embed_media
			(link_id,url,blob_hash,mime_type,width,height,size_bytes,transparent,created_at)
			SELECT ?,url,blob_hash,mime_type,width,height,size_bytes,transparent,?
			FROM link_embed_media WHERE link_id=?`, newLinkID, stamp, old); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}

	files, err := tx.QueryContext(ctx, `SELECT p.key,p.value->>'id',a.id,a.thumb_path,a.sprite_path
		FROM json_each(?) p JOIN attachments a ON a.item_id=p.value->>'item_id'
		WHERE a.deleted_at IS NULL AND (p.value->>'attachment_id' IS NULL OR a.id=p.value->>'attachment_id')
		ORDER BY p.key,a.created_at,a.rowid`, batch)
	if err != nil {
		return err
	}
	defer files.Close()
	type fileCopy struct {
		ID     string `json:"id"`
		Source string `json:"source"`
		Item   string `json:"item"`
		Thumb  string `json:"thumb"`
		Sprite string `json:"sprite"`
	}
	matched := make([]bool, len(in.Entries))
	copies := make([]fileCopy, 0, len(matched))
	for files.Next() {
		var i int
		var f fileCopy
		var thumb, sprite string
		if err := files.Scan(&i, &f.Item, &f.Source, &thumb, &sprite); err != nil {
			return err
		}
		matched[i] = true
		f.ID = d.NewID()
		if link := in.LinkPreview; link != nil {
			f.Thumb, f.Sprite = link(thumb, f.Source, f.ID), link(sprite, f.Source, f.ID)
		}
		copies = append(copies, f)
	}
	if err := files.Err(); err != nil {
		return err
	}
	for i, entry := range in.Entries {
		if !matched[i] && entry.AttachmentID != "" {
			return fmt.Errorf("%w: the selected file is no longer on this post", ErrInvalidInput)
		}
	}
	mapping, _ := json.Marshal(copies)
	_, err = tx.ExecContext(ctx, `INSERT INTO attachments
		(id,item_id,kind,storage_mode,storage_backend,blob_hash,linked_path,filename,mime_type,size_bytes,
		width,height,duration_ms,sample_rate,bit_depth,audio_channels,thumb_path,sprite_path,sprite_frames,
		waveform_json,extracted_text,transcript_cues_json,metadata_json,created_at)
		SELECT f.value->>'id',f.value->>'item',kind,storage_mode,storage_backend,blob_hash,linked_path,filename,mime_type,size_bytes,
		width,height,duration_ms,sample_rate,bit_depth,audio_channels,f.value->>'thumb',f.value->>'sprite',sprite_frames,
		waveform_json,extracted_text,transcript_cues_json,metadata_json,?
		FROM json_each(?) f JOIN attachments a ON a.id=f.value->>'source' ORDER BY f.key`, stamp, string(mapping))
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO attachment_tags(attachment_id,tag_id,source)
		SELECT f.value->>'id',t.tag_id,t.source FROM json_each(?) f JOIN attachment_tags t ON t.attachment_id=f.value->>'source'`, string(mapping)); err != nil {
		return err
	}
	// Region names belong to attachment IDs. Exclude unpicked siblings.
	_, err = tx.ExecContext(ctx, `UPDATE items SET metadata_json=json_set(metadata_json,'$.audio_regions',
		json((SELECT json_group_object(f.value->>'id',json(r.value)) FROM json_each(items.metadata_json,'$.audio_regions') r
		 JOIN json_each(?) f ON f.value->>'source'=r.key WHERE f.value->>'item'=items.id AND r.type='object')))
		WHERE id IN (SELECT value->>'id' FROM json_each(?)) AND json_type(metadata_json,'$.audio_regions')='object'`, string(mapping), batch)
	return err
}
