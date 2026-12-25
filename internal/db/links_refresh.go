package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

const (
	// ReservedFigureFragmentPrefix marks inline SVG / data-URI assets stored in
	// link_embed_media using the article URL as a safe external anchor.
	ReservedFigureFragmentPrefix = "#wzyrm-figure-"
	// ReservedCapsuleFragmentPrefix marks a visual capsule figure slot in article Markdown.
	ReservedCapsuleFragmentPrefix = "#wzyrm-capsule-"
	// ReservedCapsulesBundleFragmentPrefix marks the article's versioned visual capsule bundle JSON blob.
	ReservedCapsulesBundleFragmentPrefix = "#wzyrm-capsules-"
	// ReservedStyleBundleFragmentPrefix marks the article's shared sanitized stylesheet blob.
	ReservedStyleBundleFragmentPrefix = "#wzyrm-style-"
)

var (
	omissionLineRe        = regexp.MustCompile(`(?i)^(?:>[ \t]*)+` + `\[!OMITTED:(canvas|interactive_chart|embed|video|audio|svg_failed|image_failed|truncated)(?:[ \t]+id=([A-Za-z0-9_.-]+))?\](?:[ \t]*(.*))?$`)
	inlineTableOmissionRe = regexp.MustCompile(`(?i)\[!OMITTED:(canvas|interactive_chart|embed|video|audio|svg_failed|image_failed|truncated)(?:[ \t]+id=([A-Za-z0-9_.-]+))?(?:[ \t]+([^\]\n]+?))?\](?:[ \t]*\(?\[(?:View on source|Open original)\]\(((?:[^()\[\]\n]|\([^()\[\]\n]*\))+)\)\)?)?`)
	omissionLinkRe        = regexp.MustCompile(`\s*\(?\[(?:View on source|Open original)\]\((https?://[^)\s]+)\)\)?\s*$`)
	mdImageRefRe          = regexp.MustCompile(`!\[([^\[\]\n]*)\]\(((?:[^()\[\]\n]|\([^()\[\]\n]*\))+)\)`)
)

func reservedFragment(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return ""
	}
	return "#" + u.Fragment
}

// IsVisualBundleURL reports whether rawURL keys an article's visual capsule bundle JSON blob.
func IsVisualBundleURL(rawURL string) bool {
	return strings.HasPrefix(reservedFragment(rawURL), ReservedCapsulesBundleFragmentPrefix)
}

// IsVisualStyleURL reports whether rawURL keys an article's shared sanitized stylesheet blob.
func IsVisualStyleURL(rawURL string) bool {
	return strings.HasPrefix(reservedFragment(rawURL), ReservedStyleBundleFragmentPrefix)
}

// IsCapsuleSlotURL reports whether rawURL keys an inline visual capsule slot in Markdown.
func IsCapsuleSlotURL(rawURL string) bool {
	return strings.HasPrefix(reservedFragment(rawURL), ReservedCapsuleFragmentPrefix)
}

// IsReservedFigureURL reports whether rawURL uses an internal inline-asset
// fragment key (which must never be fetched over HTTP during lazy hydration).
func IsReservedFigureURL(rawURL string) bool {
	frag := reservedFragment(rawURL)
	return strings.HasPrefix(frag, ReservedFigureFragmentPrefix) ||
		strings.HasPrefix(frag, ReservedCapsuleFragmentPrefix) ||
		strings.HasPrefix(frag, ReservedCapsulesBundleFragmentPrefix) ||
		strings.HasPrefix(frag, ReservedStyleBundleFragmentPrefix) ||
		strings.HasPrefix(frag, "#wzyrm-svg-") ||
		strings.HasPrefix(frag, "#wzyrm-inline-img-")
}

func stripURLFragment(rawURL string) string {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil {
		return rawURL
	}
	u.Fragment = ""
	return u.String()
}

// ParseArticleOmissions derives structured omission records from link.ArticleMarkdown
// (ignoring fenced code blocks and escaped source lookalikes) and reconciles any
// uncached remote images (when MediaHydrated is true) or missing reserved figure
// blobs (when Status == "ready") without double-counting.
func ParseArticleOmissions(link model.LinkEmbed) []model.ArticleOmission {
	if link.ArticleMarkdown == "" {
		return nil
	}

	normalized := strings.ReplaceAll(strings.ReplaceAll(link.ArticleMarkdown, "\r\n", "\n"), "\r", "\n")
	lines := strings.Split(normalized, "\n")
	var fenced []bool
	if strings.Contains(normalized, "```") || strings.Contains(normalized, "~~~") {
		fenced = FencedLineMask(lines)
	}

	defaultSource := strings.TrimSpace(link.CanonicalURL)
	if defaultSource == "" {
		defaultSource = strings.TrimSpace(link.URL)
	}

	var omissions []model.ArticleOmission
	usedIDs := make(map[string]bool)
	reportedURLs := make(map[string]bool)
	nextSynthetic := 1
	allocID := func(prefix string) string {
		for {
			cand := fmt.Sprintf("%s-%d", prefix, nextSynthetic)
			nextSynthetic++
			if !usedIDs[cand] {
				usedIDs[cand] = true
				return cand
			}
		}
	}

	for idx, line := range lines {
		if fenced != nil && fenced[idx] {
			continue
		}
		trimmed := strings.TrimSpace(line)
		if m := omissionLineRe.FindStringSubmatch(trimmed); m != nil {
			kind := strings.ToLower(m[1])
			id := strings.TrimSpace(m[2])
			if id == "" || usedIDs[id] {
				id = allocID("om")
			} else {
				usedIDs[id] = true
			}
			rest := strings.TrimSpace(m[3])
			sourceURL := defaultSource
			if lm := omissionLinkRe.FindStringSubmatchIndex(rest); lm != nil {
				sourceURL = rest[lm[2]:lm[3]]
				rest = strings.TrimSpace(rest[:lm[0]])
				rest = strings.TrimRight(rest, " —–-·|")
				rest = strings.TrimSpace(rest)
			}
			if kind == "image_failed" && sourceURL != "" {
				reportedURLs[sourceURL] = true
			}
			omissions = append(omissions, model.ArticleOmission{
				ID:        id,
				Kind:      kind,
				Label:     rest,
				SourceURL: sourceURL,
			})
			continue
		}

		// Parse compact inline omissions inside GFM table rows (outside inline code spans and escaped lookalikes).
		tableRow := strings.TrimLeft(trimmed, "> \t")
		if strings.HasPrefix(tableRow, "|") && strings.Contains(strings.ToUpper(tableRow), "[!OMITTED:") {
			cleaned := stripInlineCodeSpansDB(tableRow)
			for _, loc := range inlineTableOmissionRe.FindAllStringSubmatchIndex(cleaned, -1) {
				if loc[0] > 0 && cleaned[loc[0]-1] == '\\' {
					continue
				}
				kind := strings.ToLower(cleaned[loc[2]:loc[3]])
				id := ""
				if loc[4] >= 0 && loc[5] >= 0 {
					id = strings.TrimSpace(cleaned[loc[4]:loc[5]])
				}
				if id == "" || usedIDs[id] {
					id = allocID("om")
				} else {
					usedIDs[id] = true
				}
				label := ""
				if loc[6] >= 0 && loc[7] >= 0 {
					label = strings.TrimSpace(strings.ReplaceAll(cleaned[loc[6]:loc[7]], `\|`, "|"))
				}
				sourceURL := defaultSource
				if loc[8] >= 0 && loc[9] >= 0 {
					if cand := strings.TrimSpace(cleaned[loc[8]:loc[9]]); cand != "" {
						sourceURL = cand
					}
				} else if lm := omissionLinkRe.FindStringSubmatchIndex(label); lm != nil {
					sourceURL = label[lm[2]:lm[3]]
					label = strings.TrimSpace(label[:lm[0]])
					label = strings.TrimRight(label, " —–-·|")
					label = strings.TrimSpace(label)
				}
				if kind == "image_failed" && sourceURL != "" {
					reportedURLs[sourceURL] = true
				}
				omissions = append(omissions, model.ArticleOmission{
					ID:        id,
					Kind:      kind,
					Label:     label,
					SourceURL: sourceURL,
				})
			}
		}
	}

	// Reconcile Markdown image slots against cached link_embed_media without double-counting.
	if link.MediaHydrated || link.Status == "ready" {
		cached := make(map[string]bool, len(link.Media))
		for _, m := range link.Media {
			if m.URL != "" && (m.BlobHash != "" || m.BlobURL != "") {
				cached[m.URL] = true
			}
		}
		seenMissing := make(map[string]bool)
		for idx, line := range lines {
			if fenced != nil && fenced[idx] {
				continue
			}
			cleaned := stripInlineCodeSpansDB(line)
			for _, m := range mdImageRefRe.FindAllStringSubmatch(cleaned, -1) {
				alt := strings.TrimSpace(m[1])
				rawURL := strings.TrimSpace(m[2])
				if rawURL == "" || cached[rawURL] || reportedURLs[rawURL] || seenMissing[rawURL] {
					continue
				}
				u, err := url.Parse(rawURL)
				if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
					continue
				}
				if IsReservedFigureURL(rawURL) {
					if link.Status != "ready" {
						continue
					}
					if IsVisualBundleURL(rawURL) || IsVisualStyleURL(rawURL) {
						continue
					}
					if IsCapsuleSlotURL(rawURL) && strings.TrimSpace(link.VisualBundleURL) != "" {
						continue
					}
					seenMissing[rawURL] = true
					src := stripURLFragment(rawURL)
					if strings.HasSuffix(strings.ToLower(u.Hostname()), ".invalid") {
						src = defaultSource
					}
					omissions = append(omissions, model.ArticleOmission{
						ID:        allocID("om-svg"),
						Kind:      "svg_failed",
						Label:     alt,
						SourceURL: src,
						Reason:    "archived_asset_missing",
					})
					continue
				}
				if !link.MediaHydrated {
					continue
				}
				seenMissing[rawURL] = true
				omissions = append(omissions, model.ArticleOmission{
					ID:        allocID("om-img"),
					Kind:      "image_failed",
					Label:     alt,
					SourceURL: rawURL,
					Reason:    "remote_image_unavailable",
				})
			}
		}
	}

	if len(omissions) == 0 {
		return nil
	}
	return omissions
}

func stripInlineCodeSpansDB(line string) string {
	if !strings.ContainsRune(line, '`') {
		return line
	}
	var out strings.Builder
	out.Grow(len(line))
	for i := 0; i < len(line); {
		if line[i] != '`' {
			out.WriteByte(line[i])
			i++
			continue
		}
		j := i
		for j < len(line) && line[j] == '`' {
			j++
		}
		runLen := j - i
		closeIdx := -1
		for k := j; k < len(line); {
			if line[k] != '`' {
				k++
				continue
			}
			end := k
			for end < len(line) && line[end] == '`' {
				end++
			}
			if end-k == runLen {
				closeIdx = k
				break
			}
			k = end
		}
		if closeIdx < 0 {
			out.WriteString(line[i:j])
			i = j
			continue
		}
		i = closeIdx + runLen
	}
	return out.String()
}

// RefreshLinkInput carries the validated replacement archive for an existing link.
type RefreshLinkInput struct {
	LinkID       string
	ExpectedItem string
	ExpectedURL  string
	ActorID      string
	Link         model.LinkEmbed
}

// RefreshLinkEmbed atomically replaces an existing link's archived article
// markdown, plain text, link_embed_media rows, and FTS5 index while preserving
// link/item IDs and any non-empty metadata omitted by the fresh fetch.
// Returns ErrNotFound if the link or item is missing/deleted, or ErrConflict if
// the stored item/URL changed in flight.
func (d *DB) RefreshLinkEmbed(ctx context.Context, in RefreshLinkInput) (*model.LinkEmbed, *model.Event, error) {
	if strings.TrimSpace(in.LinkID) == "" {
		return nil, nil, ErrInvalidInput
	}
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	var itemID, storedURL, chID string
	var threadID sql.NullString
	err = tx.QueryRowContext(ctx, `
		SELECT l.item_id, l.url, i.channel_id, i.thread_id
		FROM link_embeds l JOIN items i ON i.id = l.item_id
		WHERE l.id = ? AND i.deleted_at IS NULL
	`, in.LinkID).Scan(&itemID, &storedURL, &chID, &threadID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	if (in.ExpectedItem != "" && itemID != in.ExpectedItem) ||
		(in.ExpectedURL != "" && storedURL != in.ExpectedURL) {
		return nil, nil, ErrConflict
	}

	l := in.Link
	if _, err := tx.ExecContext(ctx, `
		UPDATE link_embeds
		SET canonical_url = CASE WHEN ? != '' THEN ? ELSE canonical_url END,
		    domain = COALESCE(NULLIF(?, ''), domain),
		    title = CASE WHEN ? != '' THEN ? ELSE title END,
		    description = CASE WHEN ? != '' THEN ? ELSE description END,
		    image_blob_hash = CASE WHEN ? != '' THEN ? ELSE image_blob_hash END,
		    favicon_hash = CASE WHEN ? != '' THEN ? ELSE favicon_hash END,
		    article_markdown = ?,
		    article_text = ?,
		    archive_version = ?,
		    capture_mode = ?,
		    media_hydrated = 1,
		    status = 'ready'
		WHERE id = ?
	`, l.CanonicalURL, l.CanonicalURL, l.Domain, l.Title, l.Title, l.Description, l.Description,
		l.ImageBlobHash, l.ImageBlobHash, l.FaviconHash, l.FaviconHash,
		l.ArticleMarkdown, l.ArticleText, l.ArchiveVersion, l.CaptureMode, in.LinkID); err != nil {
		return nil, nil, err
	}

	if _, err := tx.ExecContext(ctx, `DELETE FROM link_embed_media WHERE link_id = ?`, in.LinkID); err != nil {
		return nil, nil, err
	}
	now := time.Now().UTC()
	if len(l.Media) > 0 {
		if err := upsertLinkMediaTx(ctx, tx, in.LinkID, l.Media, now); err != nil {
			return nil, nil, err
		}
	}

	if err := d.reindexItemTx(ctx, tx, itemID); err != nil {
		return nil, nil, err
	}

	seq, err := d.nextSeqTx(ctx, tx)
	if err != nil {
		return nil, nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE items SET seq = ?, updated_at = ? WHERE id = ?`, seq, now.Format(time.RFC3339Nano), itemID); err != nil {
		return nil, nil, err
	}

	var tidPtr *string
	if threadID.Valid {
		v := threadID.String
		tidPtr = &v
	}
	actorID := strings.TrimSpace(in.ActorID)
	if actorID == "" {
		actorID = "system:unfurl"
	}
	ev := &model.Event{
		Seq:       seq,
		Type:      "link.ready",
		ChannelID: chID,
		ThreadID:  tidPtr,
		ItemID:    itemID,
		ActorID:   actorID,
		Timestamp: now,
		Payload:   map[string]string{"link_id": in.LinkID, "item_id": itemID, "status": "ready"},
	}
	if err := d.appendEventTx(ctx, tx, ev); err != nil {
		return nil, nil, err
	}
	updated, err := d.getLinkEmbedQ(ctx, tx, in.LinkID)
	if err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return updated, ev, nil
}
