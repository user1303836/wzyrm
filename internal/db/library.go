package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

type FileQuery struct {
	Audio          bool
	ReadChannels   []string
	Scope          string
	Channel        string
	Kind           string
	Filename       string
	Extension      *string
	After, Before  *time.Time
	Text, Key      string
	MinBPM, MaxBPM *float64
	Estimates      map[string]MusicInfo
	Sort           string
	Limit, Offset  int
}

type FileMatch struct {
	AttachmentID string `json:"attachment_id"`
	MusicInfo
}

type FilePage struct {
	Rows       []FileMatch    `json:"rows"`
	Items      []model.Item   `json:"items"`
	TotalCount int            `json:"total_count"`
	HasMore    bool           `json:"has_more"`
	TotalFiles int            `json:"total_files"`
	Extensions map[string]int `json:"extensions,omitempty"`
	Channels   map[string]int `json:"channels,omitempty"`
	Keys       map[string]int `json:"keys,omitempty"`
}

type fileSelection struct {
	hint, join, bpm, key string
	where                []string
	args                 []any
	empty                bool
}

func (s *fileSelection) and(condition string, args ...any) {
	s.where = append(s.where, condition)
	s.args = append(s.args, args...)
}

func (s *fileSelection) sql() string {
	from := " FROM file_index f" + s.hint + s.join
	if len(s.where) == 0 {
		return from
	}
	return from + " WHERE " + strings.Join(s.where, " AND ")
}

func (s *fileSelection) orderBy(q FileQuery) (order, hint string, err error) {
	if q.Sort == "" || q.Sort == "date_desc" {
		return "f.saved_at DESC, f.id", "", nil
	}
	if q.Sort == "date_asc" {
		return "f.saved_at, f.id", "", nil
	}
	column, direction, _ := strings.Cut(q.Sort, "_")
	if direction == "asc" || direction == "desc" {
		switch column {
		case "name", "type", "size":
			field := map[string]string{"name": "name_key", "type": "type_key", "size": "size_bytes"}[column]
			return "f." + field + " " + direction + ", f.id " + direction, " INDEXED BY idx_files_" + column, nil
		case "channel":
			return `(SELECT CASE WHEN slug='_' THEN 'Scratchpad' ELSE '#'||slug END FROM channels WHERE id=f.channel_id) COLLATE NOCASE ` + direction + ", f.id " + direction, "", nil
		case "bpm", "key":
			if !q.Audio {
				break
			}
			if column == "bpm" {
				return s.bpm + " " + direction + " NULLS LAST, f.id " + direction, " INDEXED BY idx_audio_bpm", nil
			}
			return s.key + " " + direction + " NULLS LAST, f.channel_id " + direction + ", f.id " + direction, " INDEXED BY idx_audio_facets", nil
		}
	}
	return "", "", fmt.Errorf("%w: invalid file order", ErrInvalidInput)
}

func (d *DB) scopeFiles(ctx context.Context, tx *sql.Tx, s *fileSelection, raw string, channels []string) error {
	q := ParseSearchQuery(raw)
	if q.Usage != nil {
		q.Usage.PerAsset = true
		q.Usage.ReadChannels = channels
		if len(q.ChannelSlugs) > 0 {
			q.ChannelSlugs = resolveChannelSlugsQ(ctx, tx, q.ChannelSlugs)
		}
	} else {
		if len(q.ChannelSlugs) > 0 {
			q.ChannelSlugs = resolveChannelSlugsQ(ctx, tx, q.ChannelSlugs)
			in, args, err := itemIDFilter(q.ChannelSlugs)
			if err != nil {
				return err
			}
			s.and("f.channel_id IN (SELECT id FROM channels WHERE slug IN "+in+")", args...)
			q.ChannelSlugs = nil
		}
		if kinds := attachmentKinds(q.Types); len(kinds) > 0 {
			in, args, err := itemIDFilter(kinds)
			if err != nil {
				return err
			}
			s.and("f.kind IN "+in, args...)
			q.Types = nil
		}
	}
	plan := buildSearchSQL(q, true)
	if plan.from == "" {
		return nil
	}
	if q.Usage == nil && q.Color == "" && !q.Screenshot {
		s.and("f.id IN (SELECT a.id"+plan.from+")", plan.args...)
		return nil
	}
	// Saved visual and usage filters also have predicates outside SQLite.
	var ids []string
	if q.Usage != nil {
		items, err := d.searchFiles(ctx, tx, q, plan, UsageLimit, nil)
		if err != nil {
			return err
		}
		for _, item := range items {
			ids = append(ids, item.MatchedAttachmentIDs...)
		}
	} else {
		plan.order = ""
		hits, err := searchFileHits(ctx, tx, q, plan, 0, nil, true)
		if err != nil {
			return err
		}
		for _, hit := range hits {
			ids = append(ids, hit.AttachmentID)
		}
	}
	in, args, err := itemIDFilter(ids)
	if err != nil {
		return err
	}
	s.and("f.id IN "+in, args...)
	return nil
}

func attachmentKinds(types []string) []string {
	var kinds []string
	for _, kind := range types {
		switch kind {
		case "media":
			kinds = append(kinds, "image", "video")
		case "image", "video", "audio", "document", "file":
			kinds = append(kinds, kind)
		default:
			return nil
		}
	}
	return kinds
}

func (d *DB) selectFiles(ctx context.Context, tx *sql.Tx, q FileQuery) (fileSelection, error) {
	s := fileSelection{bpm: "f.bpm", key: "f.music_key"}
	// Substring matches need the text itself. Scanning the date index forces a table lookup per candidate.
	if q.Filename != "" || q.Text != "" {
		s.hint = " NOT INDEXED"
	}
	if q.Audio {
		s.and("f.kind='audio'")
		if (q.MinBPM != nil || q.MaxBPM != nil) && len(q.Estimates) == 0 {
			s.hint = " INDEXED BY idx_audio_bpm"
		}
		if len(q.Estimates) > 0 {
			raw, err := json.Marshal(q.Estimates)
			if err != nil {
				return s, err
			}
			// Index session-only estimates once. ListFiles rolls the temporary table back with the read.
			if _, err := tx.ExecContext(ctx, `
				CREATE TEMP TABLE audio_estimates(id TEXT PRIMARY KEY, tempo REAL, note TEXT) WITHOUT ROWID;
				INSERT INTO audio_estimates SELECT key, json_extract(value,'$.bpm'), json_extract(value,'$.key') FROM json_each(?)`, string(raw)); err != nil {
				return s, err
			}
			s.join = " LEFT JOIN temp.audio_estimates e ON e.id=f.id"
			s.bpm = "coalesce(f.bpm,e.tempo)"
			s.key = "coalesce(f.music_key,e.note)"
		}
	}
	if q.ReadChannels != nil {
		in, args, err := itemIDFilter(q.ReadChannels)
		if err != nil {
			return s, err
		}
		s.and("f.channel_id IN (SELECT id FROM channels WHERE slug IN "+in+")", args...)
	}
	if q.Scope != "" {
		if err := d.scopeFiles(ctx, tx, &s, q.Scope, q.ReadChannels); err != nil {
			return s, err
		}
	}
	if q.After != nil {
		s.and("f.posted_at >= ?", formatSortableTime(*q.After))
	}
	if q.Before != nil {
		s.and("f.posted_at <= ?", formatSortableTime(*q.Before))
	}
	if q.Filename != "" {
		s.and("instr(f.filename,?) > 0", strings.ToLower(normalizeSearchText(q.Filename)))
	}
	switch q.Kind {
	case "", "all":
	case "file":
		s.empty = q.Audio
		s.and("f.kind IN ('file','document')")
	case "other":
		s.empty = q.Audio
		s.and("f.kind = 'file'")
	case "image", "video", "audio", "document":
		s.empty = q.Audio && q.Kind != "audio"
		s.and("f.kind = ?", q.Kind)
	case "link":
		s.and("f.item_id IN (SELECT item_id FROM link_embeds)")
	case "tab_dump":
		s.and("f.item_id IN (SELECT i.id FROM items i WHERE i.deleted_at IS NULL AND " + tabDumpCondition + ")")
	case "note":
		s.empty = true
	default:
		return s, fmt.Errorf("%w: invalid file kind", ErrInvalidInput)
	}
	if !q.Audio {
		if q.Channel != "" {
			s.and("f.channel_id IN (SELECT id FROM channels WHERE slug=? OR id=?)", q.Channel, q.Channel)
		}
		return s, nil
	}
	if q.MinBPM != nil {
		s.and(s.bpm+" >= ?", *q.MinBPM)
	}
	if q.MaxBPM != nil {
		s.and(s.bpm+" <= ?", *q.MaxBPM)
	}
	for _, word := range strings.Fields(strings.ToLower(normalizeSearchText(q.Text))) {
		text := "f.audio_text"
		if len(q.Estimates) > 0 {
			text = "CASE WHEN e.id IS NULL THEN f.audio_text ELSE f.audio_text || ' ' || coalesce(" + s.bpm + ",'') || ' ' || lower(coalesce(" + s.key + ",'')) END"
		}
		s.and(`(instr(`+text+`,?) > 0 OR f.channel_id IN (
			SELECT id FROM channels WHERE instr('#'||slug||' '||wzyrm_lower(name),?) > 0))`, word, word)
	}
	return s, nil
}

func (s *fileSelection) fileFacets(ctx context.Context, tx *sql.Tx, q FileQuery, page *FilePage) error {
	rows, err := tx.QueryContext(ctx, "SELECT f.extension,count(*)"+s.sql()+" GROUP BY f.extension", s.args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	page.Extensions = map[string]int{}
	var ext string
	var count int
	for rows.Next() {
		if err := rows.Scan(&ext, &count); err != nil {
			return err
		}
		page.Extensions[ext] = count
		page.TotalFiles += count
	}
	page.TotalCount = page.TotalFiles
	if q.Extension != nil {
		ext := strings.ToLower(normalizeSearchText(normalizeExtension(*q.Extension)))
		s.and("f.extension = ?", ext)
		page.TotalCount = page.Extensions[ext]
	}
	return rows.Err()
}

func (s *fileSelection) audioFacets(ctx context.Context, tx *sql.Tx, q FileQuery, page *FilePage) error {
	facets := *s
	if facets.hint == "" {
		facets.hint = " INDEXED BY idx_audio_facets"
	}
	rows, err := tx.QueryContext(ctx, `SELECT c.id,c.slug,coalesce(x.note,''),x.n FROM (
		SELECT f.channel_id,`+s.key+` AS note,count(*) AS n`+facets.sql()+` GROUP BY 1,2
	) x JOIN channels c ON c.id=x.channel_id`, s.args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	page.Channels = map[string]int{}
	page.Keys = map[string]int{}
	var id, slug, key string
	var count int
	for rows.Next() {
		if err := rows.Scan(&id, &slug, &key, &count); err != nil {
			return err
		}
		page.TotalFiles += count
		channelMatches := q.Channel == "" || q.Channel == slug || q.Channel == id
		keyMatches := q.Key == "" || key == q.Key
		if keyMatches {
			page.Channels[slug] += count
		}
		if channelMatches && key != "" {
			page.Keys[key] += count
		}
		if keyMatches && channelMatches {
			page.TotalCount += count
		}
	}
	if q.Channel != "" {
		s.and("f.channel_id IN (SELECT id FROM channels WHERE slug=? OR id=?)", q.Channel, q.Channel)
	}
	if q.Key != "" {
		s.and(s.key+" = ?", q.Key)
	}
	return rows.Err()
}

func (d *DB) ListFiles(ctx context.Context, q FileQuery) (FilePage, error) {
	page := FilePage{Rows: []FileMatch{}, Items: []model.Item{}}
	if q.Limit <= 0 || q.Limit > 200 {
		q.Limit = 100
	}
	if q.Offset < 0 {
		return page, ErrInvalidInput
	}
	tx, err := d.sql.BeginTx(ctx, &sql.TxOptions{ReadOnly: len(q.Estimates) == 0})
	if err != nil {
		return page, err
	}
	defer tx.Rollback()
	if q.Channel != "" {
		if id, _, redirected, err := resolveChannelQ(ctx, tx, q.Channel); err == nil && redirected {
			q.Channel = id
		}
	}
	s, err := d.selectFiles(ctx, tx, q)
	if err != nil {
		return page, err
	}
	order, hint, err := s.orderBy(q)
	if err != nil || s.empty {
		return page, err
	}
	if q.Audio {
		err = s.audioFacets(ctx, tx, q, &page)
	} else {
		err = s.fileFacets(ctx, tx, q, &page)
	}
	if err != nil || q.Offset >= page.TotalCount {
		return page, err
	}
	// For a full page, walk the sort index and stop early instead of sorting all matches.
	if page.TotalCount > q.Offset+q.Limit {
		s.hint = hint
	}
	rows, err := tx.QueryContext(ctx, `SELECT f.id,f.item_id,coalesce(`+s.bpm+`,0),coalesce(`+s.key+`,'')`+
		s.sql()+" ORDER BY "+order+" LIMIT ? OFFSET ?", append(s.args, q.Limit, q.Offset)...)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	size := min(q.Limit, page.TotalCount-q.Offset)
	page.Rows = make([]FileMatch, 0, size)
	seen := make(map[string]bool, size)
	ids := make([]string, 0, size)
	var hit FileMatch
	var itemID string
	for rows.Next() {
		if err := rows.Scan(&hit.AttachmentID, &itemID, &hit.BPM, &hit.Key); err != nil {
			return page, err
		}
		page.Rows = append(page.Rows, hit)
		if !seen[itemID] {
			seen[itemID] = true
			ids = append(ids, itemID)
		}
	}
	if err := rows.Err(); err != nil {
		return page, err
	}
	page.HasMore = len(page.Rows) < page.TotalCount-q.Offset
	data, _ := json.Marshal(ids)
	page.Items, err = d.hydratePage(ctx, tx, string(data), len(ids), q.ReadChannels == nil)
	return page, err
}
