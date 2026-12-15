package db

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"strings"

	"github.com/user1303836/wzyrm/internal/model"
	"golang.org/x/net/idna"
)

func pageKey(raw string) string {
	if raw == "" || strings.ContainsAny(raw, " \t\r\n") {
		return ""
	}
	if !strings.Contains(raw, "://") && strings.Contains(raw, ".") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
		return ""
	}
	host := strings.ToLower(u.Hostname())
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	} else {
		if ascii, err := idna.Lookup.ToASCII(host); err == nil {
			host = ascii
		}
		host = strings.TrimPrefix(host, "www.")
	}
	if port := u.Port(); port != "" && !(u.Scheme == "http" && port == "80" || u.Scheme == "https" && port == "443") {
		host += ":" + port
	}
	page := host + strings.TrimRight(u.EscapedPath(), "/")
	params, err := url.ParseQuery(strings.ReplaceAll(u.RawQuery, ";", "%3B"))
	if err != nil {
		return ""
	}
	for name := range params {
		key := strings.ToLower(name)
		if strings.HasPrefix(key, "utm_") || key == "fbclid" || key == "gclid" || key == "ref" || key == "s" || key == "t" {
			params.Del(name)
		}
	}
	if len(params) > 0 {
		page += "?" + params.Encode()
	}
	return page
}

func indexURLs(ctx context.Context, tx *sql.Tx, id, body string, urls ...string) error {
	seen := make(map[string]bool)
	for _, raw := range append(urls, ExtractURLs(body)...) {
		page := pageKey(raw)
		if page == "" || seen[page] {
			continue
		}
		seen[page] = true
		if _, err := tx.ExecContext(ctx, "INSERT OR IGNORE INTO item_urls (page, item_id) VALUES (?, ?)", page, id); err != nil {
			return err
		}
	}
	return nil
}

func (d *DB) migrateURLs(ctx context.Context) error {
	var version int
	if err := d.sql.QueryRowContext(ctx, "SELECT value FROM meta WHERE key='schema_version'").Scan(&version); err != nil || version >= 6 {
		return err
	}
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `
		SELECT id, body, '', '' FROM items WHERE deleted_at IS NULL AND body LIKE '%http%://%'
		UNION ALL SELECT l.item_id, '', l.url, l.canonical_url FROM link_embeds l
			JOIN items i ON i.id=l.item_id WHERE i.deleted_at IS NULL`)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id, body, raw, canonical string
		if err := rows.Scan(&id, &body, &raw, &canonical); err != nil {
			return err
		}
		if err := indexURLs(ctx, tx, id, body, raw, canonical); err != nil {
			return err
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE meta SET value='6' WHERE key='schema_version'"); err != nil {
		return err
	}
	return tx.Commit()
}

func pageMatch(item model.Item, raw, page string) *model.MatchContext {
	match := &model.MatchContext{Source: "link", Label: "Same page", Highlights: []model.Highlight{}}
	for _, link := range item.Links {
		if link.URL == raw || link.CanonicalURL == raw {
			match.LinkID, match.Label = link.ID, "Exact URL match"
			break
		}
		if match.LinkID == "" && (pageKey(link.URL) == page || pageKey(link.CanonicalURL) == page) {
			match.LinkID = link.ID
		}
	}
	note := urlRegex.ReplaceAllStringFunc(item.Body, func(token string) string {
		candidate := strings.TrimRight(token, urlPunctuation)
		if pageKey(candidate) != page {
			return token
		}
		if candidate == raw {
			match.Label = "Exact URL match"
		}
		if match.LinkID == "" && (match.URL == "" || candidate == raw) {
			match.URL = candidate
		}
		return ""
	})
	note = strings.TrimSpace(note)
	if note == "" {
		note = page
	}
	match.Snippet = fmt.Sprintf("%.112s", note)
	if len(match.Snippet) < len(note) {
		match.Snippet += "…"
	}
	return match
}
