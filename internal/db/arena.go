package db

import (
	"context"
	"database/sql"

	"github.com/user1303836/wzyrm/internal/model"
)

// Moving or deleting a collection follows only its imported blocks, never
// extracted items or ordinary replies sharing the backing thread.
func (d *DB) changeArenaContentsTx(ctx context.Context, tx *sql.Tx, parentID, from, to, actorID string) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT t.id, COALESCE(i.id, '')
		FROM threads t JOIN items p ON p.id = t.parent_item_id
		LEFT JOIN items i ON i.thread_id = t.id AND i.deleted_at IS NULL
			AND i.channel_id = ? AND i.actor_id = 'system:arena'
			AND json_extract(i.metadata_json, '$.arena_parent_id') = p.id
		WHERE t.parent_item_id = ? AND p.actor_id <> 'system:arena'
			AND (i.id IS NOT NULL OR CASE WHEN json_valid(p.metadata_json)
				THEN json_extract(p.metadata_json, '$.arena_collection.thread_id') END = t.id)
	`, from, parentID)
	if err != nil {
		return err
	}
	defer rows.Close()
	var threadID string
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&threadID, &id); err != nil {
			return err
		}
		if id != "" {
			ids = append(ids, id)
		}
	}
	if err := rows.Err(); err != nil || threadID == "" {
		return err
	}
	if to != "" {
		if _, err := tx.ExecContext(ctx, "UPDATE threads SET channel_id = ? WHERE id = ?", to, threadID); err != nil {
			return err
		}
	}
	for _, id := range ids {
		if to == "" {
			_, err = d.softDeleteItemTx(ctx, tx, id, actorID)
		} else {
			_, _, err = d.updateItemTx(ctx, tx, id, UpdateItemInput{ChannelID: &to}, actorID)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

type ArenaImport struct {
	ItemID       string
	BlockID      int64
	BlockType    string
	InCollection bool
	AttachmentID string
	Kind         string
}

// Keep moved and deleted blocks in the import history so Retry respects extraction.
func (d *DB) ArenaImports(ctx context.Context, parentID, slug, threadID string) ([]ArenaImport, error) {
	rows, err := d.sql.QueryContext(ctx, `
		SELECT i.id, json_extract(i.metadata_json, '$.arena_block_id'),
		       json_extract(i.metadata_json, '$.arena_block_type'),
		       i.deleted_at IS NULL AND i.thread_id IS ?, COALESCE(a.id, ''), COALESCE(a.kind, '')
		FROM items i
		LEFT JOIN attachments a ON a.item_id = i.id AND a.deleted_at IS NULL
		WHERE i.actor_id = 'system:arena'
		  AND json_extract(i.metadata_json, '$.arena_parent_id') = ?
		  AND json_extract(i.metadata_json, '$.arena_channel_slug') = ?
		ORDER BY i.id
	`, threadID, parentID, slug)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var blocks []ArenaImport
	for rows.Next() {
		var b ArenaImport
		if err := rows.Scan(&b.ItemID, &b.BlockID, &b.BlockType, &b.InCollection, &b.AttachmentID, &b.Kind); err != nil {
			return nil, err
		}
		blocks = append(blocks, b)
	}
	return blocks, rows.Err()
}

// Counts in the archive record describe the import. Project the current contents
// separately so extraction, file removal and async thumbnails show up on the card.
func hydrateArenaCollections(ctx context.Context, q sqlQueryer, items []model.Item) error {
	type summary struct {
		record                   map[string]any
		blocks, files            int
		previews, videos, thumbs []string
		lastItem                 string
	}
	type key struct{ thread, slug string }
	collections := map[key]*summary{}
	var threads []string
	for _, item := range items {
		if item.ReplyThreadID == nil {
			continue
		}
		add := func(value any) {
			record, _ := value.(map[string]any)
			slug, _ := record["slug"].(string)
			if slug != "" {
				id := *item.ReplyThreadID
				threads = append(threads, id)
				collections[key{id, slug}] = &summary{record: record, previews: []string{}, videos: []string{}, thumbs: []string{}}
			}
		}
		add(item.Metadata["arena_collection"])
		others, _ := item.Metadata["arena_collections"].(map[string]any)
		for _, other := range others {
			add(other)
		}
	}
	if len(threads) == 0 {
		return nil
	}
	in, args, err := itemIDFilter(threads)
	if err != nil {
		return err
	}
	rows, err := q.QueryContext(ctx, `
		SELECT i.thread_id, json_extract(i.metadata_json, '$.arena_channel_slug'), i.id,
			COALESCE(a.id, ''), COALESCE(a.kind, ''), COALESCE(a.thumb_path, '') <> ''
		FROM items i LEFT JOIN attachments a ON a.item_id = i.id AND a.deleted_at IS NULL
		WHERE i.thread_id IN `+in+` AND i.deleted_at IS NULL AND i.actor_id = 'system:arena'
		ORDER BY i.id
	`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var k key
		var itemID, id, kind string
		var ready bool
		if err := rows.Scan(&k.thread, &k.slug, &itemID, &id, &kind, &ready); err != nil {
			return err
		}
		c := collections[k]
		if c == nil {
			continue
		}
		if itemID != c.lastItem {
			c.blocks++
			c.lastItem = itemID
		}
		if id != "" {
			c.files++
		}
		if (kind == "image" || kind == "video") && len(c.previews) < 4 {
			c.previews = append(c.previews, id)
			if kind == "video" {
				c.videos = append(c.videos, id)
			}
			if ready {
				c.thumbs = append(c.thumbs, id)
			}
		}
	}
	for _, c := range collections {
		c.record["remaining_blocks"] = c.blocks
		c.record["remaining_files"] = c.files
		c.record["preview_attachment_ids"] = c.previews
		c.record["preview_video_ids"] = c.videos
		c.record["preview_thumb_ids"] = c.thumbs
	}
	return rows.Err()
}
