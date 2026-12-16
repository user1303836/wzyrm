package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"

	"golang.org/x/text/collate"
	"golang.org/x/text/language"
)

func (d *DB) migrateFileIndex(ctx context.Context) error {
	var version int
	if err := d.sql.QueryRowContext(ctx, "SELECT value FROM meta WHERE key='schema_version'").Scan(&version); err != nil || version >= 7 {
		return err
	}
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM file_index"); err != nil {
		return err
	}
	if err := indexFiles(ctx, tx, "1"); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE meta SET value='7' WHERE key='schema_version'"); err != nil {
		return err
	}
	return tx.Commit()
}

func fileExtension(filename string) string {
	base := strings.TrimSpace(filename)
	base = base[strings.LastIndexAny(base, `/\`)+1:]
	if dot := strings.LastIndexByte(base, '.'); dot > 0 {
		return strings.ToLower(base[dot+1:])
	}
	return ""
}

// Only index live files. The item index lifecycle also covers trash, tag changes and snapshot restore.
func indexFiles(ctx context.Context, tx *sql.Tx, condition string, args ...any) error {
	rows, err := tx.QueryContext(ctx, `
		SELECT a.id, a.item_id, i.channel_id, a.kind, a.filename, a.size_bytes, a.created_at,
			i.created_at, a.metadata_json, COALESCE(a.duration_ms,0),
			CASE WHEN a.kind='audio' THEN i.body ELSE '' END,
			CASE WHEN a.kind='audio' THEN i.metadata_json ELSE '' END,
			CASE WHEN a.kind='audio' THEN a.extracted_text ELSE '' END,
			CASE WHEN a.kind='audio' THEN (SELECT json_group_array(name ORDER BY name) FROM tags t
				JOIN attachment_tags ft ON t.id=ft.tag_id WHERE ft.attachment_id=a.id) ELSE '' END,
			CASE WHEN a.kind='audio' THEN (SELECT json_group_array(name ORDER BY name) FROM tags t
				JOIN item_tags it ON t.id=it.tag_id WHERE it.item_id=i.id) ELSE '' END
		FROM attachments a JOIN items i ON i.id=a.item_id
		WHERE a.deleted_at IS NULL AND i.deleted_at IS NULL AND `+condition, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	stmt, err := tx.PrepareContext(ctx, `INSERT OR REPLACE INTO file_index
		(id,item_id,channel_id,kind,extension,filename,name_key,type_key,size_bytes,saved_at,posted_at,bpm,music_key,audio_text)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,NULLIF(?,0),NULLIF(?,''),NULLIF(?,''))`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	natural := collate.New(language.Und, collate.Loose, collate.Numeric)
	var buf collate.Buffer
	var id, item, channel, kind, name, saved, posted, metadata, body, itemMeta, extracted, fileTags, postTags string
	var size, duration int64
	for rows.Next() {
		if err := rows.Scan(&id, &item, &channel, &kind, &name, &size, &saved, &posted, &metadata, &duration,
			&body, &itemMeta, &extracted, &fileTags, &postTags); err != nil {
			return err
		}
		ext := fileExtension(name)
		var meta map[string]any
		if (kind == "audio" || ext == "") && metadata != "{}" {
			_ = json.Unmarshal([]byte(metadata), &meta)
		}
		typeKey := ext
		if typeKey == "" {
			label, _ := meta["friendly_type"].(string)
			typeKey = strings.ToLower(label)
			if typeKey == "" {
				typeKey = "file"
			}
		}
		var music MusicInfo
		var text string
		if kind == "audio" {
			var tags []string
			if fileTags != "[]" {
				_ = json.Unmarshal([]byte(fileTags), &tags)
			}
			if postTags != "[]" {
				var inherited []string
				_ = json.Unmarshal([]byte(postTags), &inherited)
				tags = append(tags, inherited...)
			}
			music = audioInfo(name, meta, tags)
			terms := []string{name, body, extracted, music.Key}
			if music.BPM != 0 {
				terms = append(terms, strconv.FormatFloat(music.BPM, 'f', -1, 64))
			}
			terms = append(terms, tags...)
			terms = append(terms, regionNames(itemMeta, id, duration)...)
			for _, value := range meta {
				switch v := value.(type) {
				case string:
					terms = append(terms, v)
				case float64:
					terms = append(terms, strconv.FormatFloat(v, 'f', -1, 64))
				}
			}
			text = strings.ToLower(strings.Join(terms, " "))
		}
		postedAt := formatSortableTime(parseTime(posted))
		savedAt := postedAt
		if saved != "" && saved != posted {
			savedAt = formatSortableTime(parseTime(saved))
		}
		buf.Reset()
		if _, err := stmt.ExecContext(ctx, id, item, channel, kind, ext, strings.ToLower(name), natural.KeyFromString(&buf, name),
			typeKey, size, savedAt, postedAt, music.BPM, music.Key, text); err != nil {
			return err
		}
	}
	return rows.Err()
}
