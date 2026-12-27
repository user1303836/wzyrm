package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/user1303836/wzyrm/internal/model"
	"modernc.org/sqlite"
)

func init() {
	// SQLite's built-in lower and LIKE only fold ASCII and do not normalize Unicode.
	sqlite.MustRegisterDeterministicScalarFunction("wzyrm_lower", 1, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		text, ok := args[0].(string)
		if !ok {
			return nil, nil
		}
		return strings.ToLower(normalizeSearchText(text)), nil
	})
}

// ParseSearchQuery leaves unrecognized qualifiers and quoted phrases in the text.
func ParseSearchQuery(raw string) model.SearchQuery {
	q := model.SearchQuery{Limit: 60}
	tokens := tokenizeSearch(raw)
	var freeTerms []string

	for _, tok := range tokens {
		if strings.HasPrefix(tok, "#") && len(tok) > 1 {
			q.Tags = append(q.Tags, strings.ToLower(strings.TrimPrefix(tok, "#")))
			continue
		}
		if colon := strings.IndexByte(tok, ':'); colon > 0 && colon < len(tok)-1 && !strings.HasPrefix(tok, "\"") {
			key := strings.ToLower(tok[:colon])
			rawValue := tok[colon+1:]
			val := strings.TrimSpace(strings.Trim(rawValue, "\"'"))
			if val == "" || strings.Count(rawValue, "\"")%2 != 0 {
				freeTerms = append(freeTerms, tok)
				continue
			}

			switch key {
			case "used", "action":
				value := strings.ToLower(val)
				action := ValidUsageAction(value)
				if action || key == "used" && (value == "true" || usageWindow.MatchString(value)) {
					if q.Usage == nil {
						q.Usage = &model.UsageFilter{}
					}
					if action {
						q.Usage.Action = value
					} else if value != "true" {
						q.Usage.After, _ = ParseFlexibleDate(value, false)
					}
					continue
				}
			case "url":
				if pageKey(val) != "" {
					q.URL = val
					continue
				}
			case "type", "has", "in", "channel", "tag", "domain", "site", "ext", "extension":
				if parseSearchList(&q, key, val) {
					continue
				}
			case "from":
				q.From = strings.ToLower(val)
				continue
			case "device":
				q.Device = strings.ToLower(strings.TrimSpace(val))
				continue
			case "color", "colour":
				color := strings.ToLower(val)
				if _, ok := parseColor(color); ok {
					q.Color = color
					continue
				}
			case "orient", "orientation", "aspect":
				switch orient := strings.ToLower(val); orient {
				case "portrait", "landscape", "square":
					q.Orientation = orient
					continue
				}
			case "is":
				if strings.EqualFold(val, "screenshot") {
					q.Screenshot = true
					continue
				}
			case "duration":
				if parseDuration(&q, val) {
					continue
				}
			case "pinned":
				switch v := strings.ToLower(val); v {
				case "true", "1", "yes", "false", "0", "no":
					b := v == "true" || v == "1" || v == "yes"
					q.PinnedOnly = &b
					continue
				}
			case "after":
				if t, ok := ParseFlexibleDate(val, false); ok {
					q.After = &t
					continue
				}
			case "before":
				if t, ok := ParseFlexibleDate(val, true); ok {
					q.Before = &t
					continue
				}
			case "date":
				if start, end, ok := ParseDateRange(val); ok {
					q.After = &start
					q.Before = &end
					continue
				}
			}
		}
		freeTerms = append(freeTerms, tok)
	}

	q.Text = strings.TrimSpace(strings.Join(freeTerms, " "))
	return q
}

func parseSearchList(q *model.SearchQuery, key, value string) bool {
	parts := strings.Split(value, ",")
	var dest *[]string
	for i, part := range parts {
		v := strings.ToLower(strings.TrimSpace(part))
		switch key {
		case "type", "has":
			dest, v = &q.Types, normalizeTypeAlias(v)
			switch v {
			case "image", "video", "audio", "document", "file", "media", "link", "note", "tab_dump":
			default:
				return false
			}
		case "in", "channel":
			dest, v = &q.ChannelSlugs, strings.TrimPrefix(v, "#")
		case "tag":
			dest, v = &q.Tags, strings.TrimPrefix(v, "#")
		case "domain", "site":
			dest, v = &q.Domains, strings.TrimPrefix(v, "www.")
		case "ext", "extension":
			dest, v = &q.Extensions, normalizeExtension(v)
		default:
			return false
		}
		if v == "" {
			return false
		}
		parts[i] = v
	}
	*dest = append(*dest, parts...)
	return true
}

var usageWindow = regexp.MustCompile(`^[1-9][0-9]{0,2}d$`)
var durationPattern = regexp.MustCompile(`^(>=?|<=?|=)?([0-9]+(?:\.[0-9]+)?)(ms|s|secs?|seconds?|m|mins?|minutes?|h|hours?)?$`)

func parseDuration(q *model.SearchQuery, raw string) bool {
	parts := durationPattern.FindStringSubmatch(strings.ToLower(raw))
	if parts == nil {
		return false
	}
	unit := parts[3]
	switch {
	case unit == "ms":
	case strings.HasPrefix(unit, "m"):
		unit = "m"
	case strings.HasPrefix(unit, "h"):
		unit = "h"
	default:
		unit = "s"
	}
	t, err := time.ParseDuration(parts[2] + unit)
	if err != nil {
		return false
	}
	ms := t.Milliseconds()
	switch parts[1] {
	case ">", ">=":
		if parts[1] == ">" {
			ms++
		}
		q.MinDurationMs = &ms
	case "<", "<=":
		if parts[1] == "<" {
			ms--
		}
		q.MaxDurationMs = &ms
	default:
		q.MinDurationMs, q.MaxDurationMs = &ms, &ms
	}
	return true
}

func (d *DB) Search(ctx context.Context, q model.SearchQuery) ([]model.Item, error) {
	return d.searchWithMatches(ctx, q, nil)
}

func (d *DB) SearchPage(ctx context.Context, q model.SearchQuery) ([]model.Item, int, error) {
	var count int
	items, err := d.searchWithMatches(ctx, q, &count)
	return items, count, err
}

func (d *DB) searchWithMatches(ctx context.Context, q model.SearchQuery, total *int) ([]model.Item, error) {
	items, err := d.search(ctx, q, total)
	if err == nil && q.Text != "" {
		err = d.attributeMatches(ctx, items, q.Text)
	}
	if err == nil && len(q.Tags) > 0 {
		for i := range items {
			matchAttachmentTag(&items[i], q.Tags)
		}
	}
	if err == nil && q.URL != "" {
		page := pageKey(q.URL)
		for i := range items {
			items[i].MatchContext = pageMatch(items[i], q.URL, page)
		}
	}
	return items, err
}

type searchSQL struct {
	from, order, plainText string
	args                   []any
	files, visual, ranked  bool
}

func buildSearchSQL(q model.SearchQuery, requireFile bool) searchSQL {
	var joins []string
	var where []string
	var args []any

	where = append(where, "i.deleted_at IS NULL")

	if use := q.Usage; use != nil {
		since := time.Now().Add(-usageAge)
		if use.After.After(since) {
			since = use.After
		}
		joins = append(joins, usageJoin)
		args = append(args, formatSortableTime(since), use.Action, use.Action)
		where = append(where, "(u.attachment_id IS NULL OR a.id IS NOT NULL)")
	}

	ftsExpr := buildFTSQuery(q.Text)
	if ftsExpr != "" {
		joins = append(joins, "JOIN items_fts fts ON fts.item_id = i.id")
		where = append(where, "items_fts MATCH ?")
		args = append(args, ftsExpr)
	}
	baseConditions := len(where)

	if q.URL != "" {
		where = append(where, "i.id IN (SELECT item_id FROM item_urls WHERE page = ?)")
		args = append(args, pageKey(q.URL))
	}

	filterChannels := func(slugs []string) {
		if len(slugs) == 0 {
			where = append(where, "1 = 0")
			return
		}
		ph := make([]string, len(slugs))
		for i, s := range slugs {
			ph[i] = "?"
			args = append(args, s)
		}
		where = append(where, "c.slug IN ("+strings.Join(ph, ",")+")")
	}
	if len(q.ChannelSlugs) > 0 {
		filterChannels(q.ChannelSlugs)
	}
	if q.AllowedChannelSlugs != nil {
		filterChannels(q.AllowedChannelSlugs)
	}
	if q.Usage != nil && q.Usage.ReadChannels != nil {
		filterChannels(q.Usage.ReadChannels)
	}

	orderBy := "i.id DESC"
	visual := q.SimilarTo != nil || q.Color != "" || q.Orientation != "" || q.Screenshot || q.MinDurationMs != nil || q.MaxDurationMs != nil
	fileSearch := requireFile || q.Usage != nil || visual || len(q.Tags) > 1 ||
		len(q.Tags) > 0 && (len(q.Extensions) > 0 || len(q.Types) > 0) ||
		len(q.Extensions) > 0 && len(q.Types) > 0
	if fileSearch && q.Usage == nil {
		files := "JOIN attachments a"
		if !requireFile && !visual && len(q.Extensions) == 0 {
			// A post with no files can still match all tags, including type:note.
			files = "LEFT JOIN attachments a"
		} else if !requireFile && q.SimilarTo == nil && ftsExpr == "" && len(q.Tags) == 0 && len(q.ChannelSlugs) == 0 && q.AllowedChannelSlugs == nil {
			// Walk newest items first so the first page doesn't require sorting every image.
			files += " INDEXED BY idx_attachments_item"
			orderBy = "a.item_id DESC"
		}
		joins = append(joins, files+" ON a.item_id = i.id AND a.deleted_at IS NULL")
	}
	if fileSearch {
		where = append(where, fileConditions(q, &args)...)
	}
	if len(q.Types) > 0 {
		var typeConds []string
		for _, t := range q.Types {
			switch t {
			case "image", "video", "audio", "document", "file":
				if fileSearch {
					typeConds = append(typeConds, "a.kind = ?")
				} else {
					typeConds = append(typeConds, `EXISTS (SELECT 1 FROM attachments a WHERE a.item_id = i.id AND a.deleted_at IS NULL AND a.kind = ?)`)
				}
				args = append(args, t)
			case "media":
				if fileSearch {
					typeConds = append(typeConds, "a.kind IN ('image','video')")
				} else {
					typeConds = append(typeConds, `EXISTS (SELECT 1 FROM attachments a WHERE a.item_id = i.id AND a.deleted_at IS NULL AND a.kind IN ('image','video'))`)
				}
			case "link":
				typeConds = append(typeConds, `EXISTS (SELECT 1 FROM link_embeds l WHERE l.item_id = i.id)`)
			case "note":
				typeConds = append(typeConds, `(i.body != '' AND NOT EXISTS (SELECT 1 FROM attachments a WHERE a.item_id = i.id AND a.deleted_at IS NULL))`)
			case "tab_dump":
				typeConds = append(typeConds, tabDumpCondition)
			}
		}
		if len(typeConds) > 0 {
			where = append(where, "("+strings.Join(typeConds, " OR ")+")")
		}
	}

	if len(q.Tags) > 0 {
		where = append(where, taggedItemFilter)
		args = append(args, strings.ToLower(normalizeSearchText(q.Tags[0])))
	}
	if fileSearch {
		// Every tag must hold on this same file before ranking and pagination.
		for _, tag := range q.Tags {
			where = append(where, `EXISTS (
				SELECT 1 FROM tags t WHERE wzyrm_lower(t.name) = ? AND t.id IN (
					SELECT tag_id FROM item_tags WHERE item_id = i.id
					UNION ALL
					SELECT tag_id FROM attachment_tags WHERE attachment_id = a.id
				)
			)`)
			args = append(args, strings.ToLower(normalizeSearchText(tag)))
		}
	}

	if len(q.Domains) > 0 {
		var dConds []string
		for _, dom := range q.Domains {
			dConds = append(dConds, `wzyrm_lower(l.domain) LIKE ? ESCAPE '\'`)
			args = append(args, "%"+escapeLike(strings.ToLower(normalizeSearchText(dom)))+"%")
		}
		where = append(where, `EXISTS (SELECT 1 FROM link_embeds l WHERE l.item_id = i.id AND (`+strings.Join(dConds, " OR ")+`))`)
	}

	if len(q.Extensions) > 0 && !fileSearch {
		where = append(where, extensionFilter(q.Extensions, &args))
	}

	if q.Device != "" {
		device := strings.ToLower(normalizeSearchText(q.Device))
		condition := `wzyrm_lower(i.source_device) LIKE ? ESCAPE '\'`
		args = append(args, "%"+escapeLike(device)+"%")
		if device == "phone" {
			condition += ` OR i.source_device LIKE '%android%' OR i.source_device LIKE '%pixel%'
				OR i.source_device LIKE '%galaxy%' OR i.source_device GLOB '[sS][0-9][0-9]*'
				OR i.actor_id IN (SELECT 'device:' || id FROM devices WHERE kind IN ('android','ios'))`
		}
		where = append(where, "("+condition+")")
	}

	if q.From != "" {
		from := strings.ToLower(normalizeSearchText(q.From))
		where = append(where, `(wzyrm_lower(i.source_device) = ? OR wzyrm_lower(i.author_name) = ? OR LOWER(i.author_kind) = ?)`)
		args = append(args, from, from, from)
	}

	if q.PinnedOnly != nil {
		if *q.PinnedOnly {
			where = append(where, "i.pinned = 1")
		} else {
			where = append(where, "i.pinned = 0")
		}
	}

	if q.After != nil {
		where = append(where, "julianday(i.created_at) >= julianday(?)")
		args = append(args, q.After.UTC().Format(time.RFC3339Nano))
	}
	if q.Before != nil {
		where = append(where, "julianday(i.created_at) <= julianday(?)")
		args = append(args, q.Before.UTC().Format(time.RFC3339Nano))
	}
	if requireFile && len(where) == 1 {
		// The library index already excludes deleted posts and files.
		return searchSQL{}
	}

	var plainText string
	var ranked bool
	if q.Usage != nil {
		orderBy = usageOrder(q)
	} else if q.OldestFirst {
		orderBy = oldestItems
	} else if q.NewestFirst {
		orderBy = newestItems
	} else if ftsExpr != "" {
		ranked = !fileSearch
		if ranked && len(where) == baseConditions {
			plainText = ftsExpr
		}
		orderBy = "bm25(items_fts), i.id DESC"
	}

	from := `
		FROM items i
		JOIN channels c ON c.id = i.channel_id
		` + strings.Join(joins, " ") + `
		WHERE ` + strings.Join(where, " AND ")
	return searchSQL{from: from, order: orderBy, args: args, files: fileSearch, visual: visual, plainText: plainText, ranked: ranked}
}

func resolveChannelSlugsQ(ctx context.Context, q sqlQueryer, slugs []string) []string {
	if len(slugs) == 0 {
		return slugs
	}
	out := make([]string, 0, len(slugs))
	seen := make(map[string]bool, len(slugs))
	for _, s := range slugs {
		resolved := s
		if _, canonical, redirected, err := resolveChannelQ(ctx, q, s); err == nil && redirected {
			resolved = canonical
		}
		low := strings.ToLower(resolved)
		if !seen[low] {
			seen[low] = true
			out = append(out, resolved)
		}
	}
	return out
}

func (d *DB) search(ctx context.Context, q model.SearchQuery, total *int) ([]model.Item, error) {
	limit := q.Limit
	if limit <= 0 || (limit > 200 && (q.Usage == nil || !q.Usage.PerAsset || limit > UsageLimit)) {
		limit = 60
	}
	tx, err := d.sql.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if len(q.ChannelSlugs) > 0 {
		q.ChannelSlugs = resolveChannelSlugsQ(ctx, tx, q.ChannelSlugs)
	}
	plan := buildSearchSQL(q, false)
	if plan.files {
		items, err := d.searchFiles(ctx, tx, q, plan, limit, total)
		if q.Usage == nil && !plan.visual && len(q.Extensions) == 0 && len(q.Types) == 0 {
			for i := range items {
				if firstFileTag(items[i].Tags, q.Tags) == "" {
					items[i].MatchedAttachmentIDs = nil
				}
			}
		}
		return items, err
	}
	var items []model.Item
	var complete bool
	if plan.ranked && (total != nil || plan.plainText != "" && q.Offset == 0) {
		items, complete, err = d.textPage(ctx, tx, plan, limit, q.Offset, total)
		if err != nil {
			return nil, err
		}
	}
	if !complete {
		if total != nil {
			if err := tx.QueryRowContext(ctx, "SELECT COUNT(*)"+plan.from, plan.args...).Scan(total); err != nil {
				return nil, err
			}
		}
		args := append(plan.args, limit, q.Offset)
		sqlQuery := "SELECT " + itemSelectColumns + plan.from + " ORDER BY " + plan.order + " LIMIT ? OFFSET ?"
		items, err = d.queryAndHydrateItemsQ(ctx, tx, sqlQuery, args, limit, true)
	}
	if err == nil && len(q.Tags) == 1 {
		matchSingleTag(items, q.Tags[0])
	}
	return items, err
}

func (d *DB) textPage(ctx context.Context, tx *sql.Tx, plan searchSQL, limit, offset int, total *int) ([]model.Item, bool, error) {
	var err error
	var ids string
	var count int
	if total != nil {
		// Count and rank the same live IDs in one FTS pass, hydrating only the page.
		const start = `WITH matches AS MATERIALIZED (
			SELECT fts.item_id, bm25(items_fts) AS score`
		const end = `)
			SELECT (SELECT count(*) FROM matches), json_group_array(item_id), count(*) FROM (
				SELECT item_id FROM matches ORDER BY score, item_id DESC LIMIT ? OFFSET ?
			)`
		if plan.plainText != "" {
			err = tx.QueryRowContext(ctx, start+` FROM items_fts fts
				JOIN items i INDEXED BY idx_items_active_date ON i.id=fts.item_id
				WHERE i.deleted_at IS NULL AND items_fts MATCH ?`+end, plan.plainText, limit, offset).Scan(total, &ids, &count)
		} else {
			err = tx.QueryRowContext(ctx, start+plan.from+end, append(plan.args, limit, offset)...).Scan(total, &ids, &count)
		}
	} else {
		err = tx.QueryRowContext(ctx, `
			SELECT json_group_array(item_id), count(*) FROM (
				SELECT item_id FROM items_fts WHERE items_fts MATCH ?
				ORDER BY bm25(items_fts), item_id DESC LIMIT ?
			)`, plan.plainText, limit).Scan(&ids, &count)
	}
	if err != nil {
		return nil, false, err
	}
	if count == 0 {
		return []model.Item{}, true, nil
	}

	hits, err := d.hydratePage(ctx, tx, ids, count, true)
	// A stale FTS row can displace a live result. Fall back to filtering before LIMIT.
	return hits, len(hits) == count, err
}

func tokenizeSearch(raw string) []string {
	var out []string
	var cur strings.Builder
	inQuote := false
	for _, r := range raw {
		switch {
		case r == '"':
			inQuote = !inQuote
			cur.WriteRune(r)
		case unicode.IsSpace(r) && !inQuote:
			if cur.Len() > 0 {
				out = append(out, cur.String())
				cur.Reset()
			}
		default:
			cur.WriteRune(r)
		}
	}
	if cur.Len() > 0 {
		out = append(out, cur.String())
	}
	return out
}

func splitCSV(s string) []string {
	parts := strings.Split(s, ",")
	var out []string
	for _, p := range parts {
		if t := strings.TrimSpace(p); t != "" {
			out = append(out, t)
		}
	}
	return out
}

func renameChannelList(raw, oldSlug, newSlug string) string {
	parts := strings.Split(raw, ",")
	for i, part := range parts {
		slug := strings.TrimPrefix(strings.TrimSpace(part), "#")
		if strings.EqualFold(slug, oldSlug) {
			parts[i] = strings.Replace(part, slug, newSlug, 1)
		}
	}
	return strings.Join(parts, ",")
}

// Only rewrite parsed channel qualifiers. Preserve quoted phrases, tags and spacing.
func renameSearchChannel(raw, oldSlug, newSlug string) string {
	var out strings.Builder
	for _, tok := range tokenizeSearch(raw) {
		space, rest, _ := strings.Cut(raw, tok)
		out.WriteString(space)
		raw = rest
		key, val, ok := strings.Cut(tok, ":")
		if ok && (strings.EqualFold(key, "in") || strings.EqualFold(key, "channel")) {
			list := strings.Trim(val, "\"'")
			tok = key + ":" + strings.Replace(val, list, renameChannelList(list, oldSlug, newSlug), 1)
		}
		out.WriteString(tok)
	}
	out.WriteString(raw)
	return out.String()
}

func normalizeTypeAlias(s string) string {
	switch strings.ToLower(s) {
	case "img", "images", "pic", "photo", "photos":
		return "image"
	case "vid", "videos":
		return "video"
	case "sound", "music", "wav", "mp3":
		return "audio"
	case "links", "url", "urls":
		return "link"
	case "doc", "docs", "pdf":
		return "document"
	case "files":
		return "file"
	case "notes", "text":
		return "note"
	case "tab_dump", "tabdump", "tab-dump", "dump", "dumps", "tab_dumps":
		return "tab_dump"
	default:
		return strings.ToLower(s)
	}
}

func extensionFilter(extensions []string, args *[]any) string {
	return `EXISTS (SELECT 1 FROM attachments a WHERE a.item_id = i.id AND a.deleted_at IS NULL AND ` + extensionCondition(extensions, args) + `)`
}

func extensionCondition(extensions []string, args *[]any) string {
	conditions := make([]string, len(extensions))
	for i, ext := range extensions {
		conditions[i] = `wzyrm_lower(a.filename) LIKE ? ESCAPE '\'`
		*args = append(*args, "%."+escapeLike(strings.ToLower(normalizeSearchText(ext))))
	}
	return `(` + strings.Join(conditions, " OR ") + `)`
}

func normalizeExtension(raw string) string {
	return strings.TrimPrefix(strings.ToLower(strings.TrimSpace(raw)), ".")
}

var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

func escapeLike(s string) string {
	return likeEscaper.Replace(s)
}

func ParseFlexibleDate(val string, endOfPeriod bool) (time.Time, bool) {
	val = strings.TrimSpace(val)
	if val == "" {
		return time.Time{}, false
	}
	lower := strings.ToLower(val)
	now := time.Now()
	switch lower {
	case "today":
		y, m, d := now.Date()
		start := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
		if endOfPeriod {
			return start.AddDate(0, 0, 1).Add(-time.Millisecond).UTC(), true
		}
		return start.UTC(), true
	case "yesterday":
		y, m, d := now.AddDate(0, 0, -1).Date()
		start := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
		if endOfPeriod {
			return start.AddDate(0, 0, 1).Add(-time.Millisecond).UTC(), true
		}
		return start.UTC(), true
	}

	if len(lower) >= 2 {
		unit := lower[len(lower)-1]
		if n, err := strconv.Atoi(lower[:len(lower)-1]); err == nil && n > 0 {
			var step time.Duration
			switch unit {
			case 'h':
				step = time.Hour
			case 'd':
				step = 24 * time.Hour
			case 'w':
				step = 7 * 24 * time.Hour
			}
			if step != 0 && time.Duration(n) <= math.MaxInt64/step {
				return now.Add(-time.Duration(n) * step).UTC(), true
			}
		}
	}

	layouts := []struct {
		layout string
		add    func(time.Time) time.Time
	}{
		{time.RFC3339Nano, func(t time.Time) time.Time { return t }},
		{time.RFC3339, func(t time.Time) time.Time { return t }},
		{"2006-01-02", func(t time.Time) time.Time { return t.Add(24*time.Hour - time.Millisecond) }},
		{"2006-01", func(t time.Time) time.Time { return t.AddDate(0, 1, 0).Add(-time.Millisecond) }},
		{"2006", func(t time.Time) time.Time { return t.AddDate(1, 0, 0).Add(-time.Millisecond) }},
	}
	for _, l := range layouts {
		if t, err := time.Parse(l.layout, val); err == nil {
			if endOfPeriod {
				t = l.add(t)
			}
			return t.UTC(), true
		}
	}
	return time.Time{}, false
}

func ParseDateRange(val string) (start, end time.Time, ok bool) {
	val = strings.TrimSpace(val)
	if val == "" {
		return time.Time{}, time.Time{}, false
	}
	lower := strings.ToLower(val)
	if len(lower) >= 2 && (lower[len(lower)-1] == 'h' || lower[len(lower)-1] == 'd' || lower[len(lower)-1] == 'w') {
		if s, ok := ParseFlexibleDate(lower, false); ok {
			return s, time.Now().UTC(), true
		}
	}
	s, ok1 := ParseFlexibleDate(val, false)
	e, ok2 := ParseFlexibleDate(val, true)
	if !ok1 || !ok2 {
		return time.Time{}, time.Time{}, false
	}
	return s, e, true
}

// buildFTSQuery safely converts user input into an FTS5 prefix-capable query without syntax errors.
func buildFTSQuery(text string) string {
	text = normalizeSearchText(strings.ReplaceAll(text, "\x00", " "))
	tokens := tokenizeSearch(text)
	var parts []string
	for _, tok := range tokens {
		tok = strings.TrimSpace(tok)
		if tok == "" {
			continue
		}
		if strings.HasPrefix(tok, "\"") && strings.HasSuffix(tok, "\"") && len(tok) >= 2 {
			rawInner := tok[1 : len(tok)-1]
			if strings.TrimSpace(strings.ReplaceAll(rawInner, "\"", "")) == "" {
				continue
			}
			inner := strings.ReplaceAll(rawInner, "\"", "\"\"")
			parts = append(parts, `"`+inner+`"`)
			continue
		}
		clean := strings.ReplaceAll(tok, "\"", "")
		clean = strings.TrimSpace(strings.Trim(clean, "*^+-()"))
		if clean == "" {
			continue
		}
		parts = append(parts, `"`+clean+`"*`)
	}
	return strings.Join(parts, " ")
}
