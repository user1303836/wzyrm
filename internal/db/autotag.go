package db

import (
	"context"
	"strings"
)

type TaggedDoc struct {
	ItemID string
	Text   string
	Tags   []string
}

func (d *DB) ListUserVocabulary(ctx context.Context) ([]string, error) {
	rows, err := d.sql.QueryContext(ctx, `
		SELECT DISTINCT t.name
		FROM tags t
		JOIN (`+tagAssignments+`) it ON it.tag_id = t.id
		JOIN items i ON i.id = it.item_id AND i.deleted_at IS NULL
		WHERE it.source != 'auto'
		ORDER BY t.name ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err == nil && name != "" {
			out = append(out, name)
		}
	}
	return out, rows.Err()
}

func (d *DB) ListTaggedCorpus(ctx context.Context, excludeItemID string, limit int) ([]TaggedDoc, error) {
	if limit <= 0 || limit > 3000 {
		limit = 1500
	}
	// FTS5 cannot index item_id. Materialize only the keys once, then fetch text by rowid.
	rows, err := d.sql.QueryContext(ctx, `
		WITH docs AS MATERIALIZED (SELECT item_id, rowid AS docid FROM items_fts)
		SELECT i.id,
		       COALESCE(f.body, i.body),
		       COALESCE(f.filenames, ''),
		       COALESCE(f.extracted_text, ''),
		       COALESCE(f.link_text, ''),
		       GROUP_CONCAT(DISTINCT t.name)
		FROM items i
		JOIN item_tags it ON it.item_id = i.id AND it.source != 'auto'
		JOIN tags t ON t.id = it.tag_id
		LEFT JOIN docs ON docs.item_id = i.id
		LEFT JOIN items_fts f ON f.rowid = docs.docid
		WHERE i.deleted_at IS NULL AND i.id != ?
		GROUP BY i.id
		ORDER BY i.id DESC
		LIMIT ?
	`, excludeItemID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []TaggedDoc
	for rows.Next() {
		var itemID, body, filenames, extracted, linkText, tagCSV string
		if err := rows.Scan(&itemID, &body, &filenames, &extracted, &linkText, &tagCSV); err != nil {
			return nil, err
		}
		var tags []string
		for _, t := range strings.Split(tagCSV, ",") {
			if clean := strings.TrimSpace(t); clean != "" {
				tags = append(tags, clean)
			}
		}
		if len(tags) == 0 {
			continue
		}
		text := strings.TrimSpace(strings.Join([]string{body, filenames, extracted, linkText}, " "))
		if text == "" {
			continue
		}
		out = append(out, TaggedDoc{
			ItemID: itemID,
			Text:   text,
			Tags:   tags,
		})
	}
	return out, rows.Err()
}

func (d *DB) GetItemArticleTexts(ctx context.Context, itemID string) ([]string, error) {
	rows, err := d.sql.QueryContext(ctx, `
		SELECT article_text FROM link_embeds WHERE item_id = ? AND article_text != ''
	`, itemID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var out []string
	for rows.Next() {
		var txt string
		if err := rows.Scan(&txt); err == nil && txt != "" {
			out = append(out, txt)
		}
	}
	return out, rows.Err()
}
