package db

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"

	"github.com/user1303836/wzyrm/internal/model"
)

const maxRedirectHops = 16

type immediateTx struct {
	conn *sql.Conn
	done bool
}

func (d *DB) beginImmediateTx(ctx context.Context) (*immediateTx, error) {
	conn, err := d.sql.Conn(ctx)
	if err != nil {
		return nil, err
	}
	if _, err := conn.ExecContext(ctx, `BEGIN IMMEDIATE`); err != nil {
		conn.Close()
		return nil, err
	}
	return &immediateTx{conn: conn}, nil
}

func (t *immediateTx) ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error) {
	return t.conn.ExecContext(ctx, query, args...)
}

func (t *immediateTx) QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error) {
	return t.conn.QueryContext(ctx, query, args...)
}

func (t *immediateTx) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	return t.conn.QueryRowContext(ctx, query, args...)
}

func (t *immediateTx) Commit(ctx context.Context) error {
	if t.done {
		return sql.ErrTxDone
	}
	if err := ctx.Err(); err != nil {
		t.Rollback()
		return err
	}
	_, err := t.conn.ExecContext(ctx, `COMMIT`)
	if err != nil {
		t.Rollback()
		return err
	}
	t.done = true
	return t.conn.Close()
}

func (t *immediateTx) Rollback() error {
	if t.done {
		return nil
	}
	t.done = true
	_, rbErr := t.conn.ExecContext(context.Background(), `ROLLBACK`)
	closeErr := t.conn.Close()
	return errors.Join(rbErr, closeErr)
}

type MergeViewAttachment struct {
	ViewAttachmentInfo
	OldChannelSlug string
}

type MergeViewFiles func() ([]MergeViewAttachment, error)

type MergeChannelsInput struct {
	SourceChannelIDs []string
	Name             string
	Slug             string
	Icon             *string
	Tint             *string
	CategoryID       *string
	SetCategory      bool
	// Runs inside the BEGIN IMMEDIATE transaction under d.writeMu before COMMIT.
	MergeViews func(sourceSlugs []string, targetSlug string, files MergeViewFiles) (undo func() error, cleanup func() error, err error)
}

func MergeChannelIdentity(rawName, rawSlug string) (string, string, error) {
	for _, r := range rawName {
		if r < 0x20 || r == 0x7f {
			return "", "", fmt.Errorf("%w: channel name cannot contain control characters", ErrInvalidInput)
		}
	}
	name := strings.TrimSpace(rawName)
	name = strings.TrimSpace(strings.TrimLeft(name, "#"))
	if name == "" {
		return "", "", fmt.Errorf("%w: channel name is required", ErrInvalidInput)
	}
	if utf8.RuneCountInString(name) > 100 {
		return "", "", fmt.Errorf("%w: channel name must be 100 characters or fewer", ErrInvalidInput)
	}
	if name == "_" {
		return "", "", fmt.Errorf("%w: the name '_' is reserved for Scratchpad", ErrInvalidInput)
	}
	hasMeaningful := false
	for _, r := range name {
		if unicode.IsLetter(r) || unicode.IsDigit(r) || unicode.IsSymbol(r) {
			hasMeaningful = true
			break
		}
	}
	if !hasMeaningful {
		return "", "", fmt.Errorf("%w: channel name must include at least one letter, number, or symbol", ErrInvalidInput)
	}

	if strings.TrimSpace(rawSlug) != "" {
		slug, err := ValidateChannelSlug(rawSlug)
		if err != nil {
			return "", "", err
		}
		if slug == "_" {
			return "", "", fmt.Errorf("%w: the slug '_' is reserved for Scratchpad", ErrInvalidInput)
		}
		return name, slug, nil
	}

	slug := mergeSlugify(name)
	if slug == "_" {
		return "", "", fmt.Errorf("%w: the slug '_' is reserved for Scratchpad", ErrInvalidInput)
	}
	if !channelSlugRegex.MatchString(slug) {
		return "", "", fmt.Errorf("%w: invalid channel name %q", ErrInvalidInput, rawName)
	}
	return name, slug, nil
}

func mergeSlugify(name string) string {
	decomposed := norm.NFD.String(strings.ToLower(strings.TrimSpace(name)))
	var b strings.Builder
	prevDash := false
	for _, r := range decomposed {
		if unicode.Is(unicode.Mn, r) {
			continue
		}
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' {
			b.WriteRune(r)
			prevDash = false
		} else if r == '-' || r == ' ' || r == '/' {
			if !prevDash && b.Len() > 0 {
				b.WriteByte('-')
				prevDash = true
			}
		}
	}
	res := strings.Trim(b.String(), "-")
	if len(res) > 64 {
		res = strings.TrimRight(res[:64], "-")
	}
	if res == "" {
		sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(name))))
		return "ch-" + hex.EncodeToString(sum[:3])
	}
	return res
}

func isProtectedMergeChannel(ch model.Channel) bool {
	return ch.Kind == "scratchpad" || ch.Slug == "_"
}

func clearSlugRedirectTx(ctx context.Context, q sqlExecer, slug string) error {
	clean := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(slug), "#"))
	if clean == "" {
		return nil
	}
	_, err := q.ExecContext(ctx, `DELETE FROM channel_redirects WHERE source_kind = 'slug' AND source_key = ?`, clean)
	return err
}

func resolveChannelExactQ(ctx context.Context, q sqlQueryer, idOrSlug string) (id, slug string, err error) {
	raw := strings.TrimPrefix(strings.TrimSpace(idOrSlug), "#")
	if raw == "" {
		return "", "", ErrNotFound
	}
	err = q.QueryRowContext(ctx, `SELECT id, slug FROM channels WHERE id = ? OR slug = ?`, raw, strings.ToLower(raw)).Scan(&id, &slug)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	return id, slug, err
}

func resolveChannelQ(ctx context.Context, q sqlQueryer, idOrSlug string) (id, slug string, redirected bool, err error) {
	raw := strings.TrimPrefix(strings.TrimSpace(idOrSlug), "#")
	if raw == "" {
		return "", "", false, ErrNotFound
	}
	if id, slug, err = resolveChannelExactQ(ctx, q, raw); err == nil || !errors.Is(err, ErrNotFound) {
		return id, slug, false, err
	}

	var targetID string
	err = q.QueryRowContext(ctx, `
		SELECT target_channel_id
		FROM channel_redirects
		WHERE (source_kind = 'id' AND source_key = ?)
		   OR (source_kind = 'slug' AND source_key = ?)
		ORDER BY CASE source_kind WHEN 'id' THEN 0 ELSE 1 END
		LIMIT 1
	`, raw, strings.ToLower(raw)).Scan(&targetID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", false, ErrNotFound
	}
	if err != nil {
		return "", "", false, err
	}
	id, slug, err = followChannelRedirectIDQ(ctx, q, targetID)
	if err != nil {
		return "", "", false, err
	}
	return id, slug, true, nil
}

func followChannelRedirectIDQ(ctx context.Context, q sqlQueryer, startTargetID string) (string, string, error) {
	cur := startTargetID
	visited := make(map[string]bool, 4)
	for hop := 0; hop < maxRedirectHops; hop++ {
		if cur == "" || visited[cur] {
			return "", "", ErrNotFound
		}
		visited[cur] = true
		var id, slug string
		err := q.QueryRowContext(ctx, `SELECT id, slug FROM channels WHERE id = ?`, cur).Scan(&id, &slug)
		if err == nil {
			return id, slug, nil
		}
		if !errors.Is(err, sql.ErrNoRows) {
			return "", "", err
		}
		var next string
		err = q.QueryRowContext(ctx, `SELECT target_channel_id FROM channel_redirects WHERE source_kind = 'id' AND source_key = ?`, cur).Scan(&next)
		if errors.Is(err, sql.ErrNoRows) {
			return "", "", ErrNotFound
		}
		if err != nil {
			return "", "", err
		}
		cur = next
	}
	return "", "", ErrNotFound
}

func resolveChannelByIDQ(ctx context.Context, q sqlQueryer, channelID string) (id, slug string, defaultTTL sql.NullInt64, redirected bool, err error) {
	channelID = strings.TrimSpace(channelID)
	if channelID == "" {
		return "", "", sql.NullInt64{}, false, ErrNotFound
	}
	err = q.QueryRowContext(ctx, `SELECT id, slug, default_ttl_sec FROM channels WHERE id = ?`, channelID).Scan(&id, &slug, &defaultTTL)
	if err == nil {
		return id, slug, defaultTTL, false, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", "", sql.NullInt64{}, false, err
	}
	var targetID string
	err = q.QueryRowContext(ctx, `SELECT target_channel_id FROM channel_redirects WHERE source_kind = 'id' AND source_key = ?`, channelID).Scan(&targetID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", sql.NullInt64{}, false, ErrNotFound
	}
	if err != nil {
		return "", "", sql.NullInt64{}, false, err
	}
	finalID, _, err := followChannelRedirectIDQ(ctx, q, targetID)
	if err != nil {
		return "", "", sql.NullInt64{}, false, err
	}
	err = q.QueryRowContext(ctx, `SELECT id, slug, default_ttl_sec FROM channels WHERE id = ?`, finalID).Scan(&id, &slug, &defaultTTL)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", sql.NullInt64{}, false, ErrNotFound
	}
	return id, slug, defaultTTL, true, err
}

type tokenIDContextKey struct{}

// WithTokenID attaches an authenticated API token ID to ctx so DB write
// transactions reload fresh token scopes under the SQLite write lock.
func WithTokenID(ctx context.Context, tokenID string) context.Context {
	if tokenID == "" {
		return ctx
	}
	return context.WithValue(ctx, tokenIDContextKey{}, tokenID)
}

func tokenIDFromContext(ctx context.Context) string {
	if ctx == nil {
		return ""
	}
	id, _ := ctx.Value(tokenIDContextKey{}).(string)
	return id
}

// ResolveChannelExact resolves only live channels by ID or slug without following
// merge redirects. Security/scope mapping MUST use this so a stale per-channel scope
// cannot follow a redirect into a merged channel containing ungranted items.
func (d *DB) ResolveChannelExact(ctx context.Context, idOrSlug string) (id, slug string, err error) {
	return resolveChannelExactQ(ctx, d.sql, idOrSlug)
}

// ChannelLineageIDs resolves idOrSlug to its live target channel ID plus every
// historical/intermediate channel ID redirected into that target. Used by filtered
// WebSocket replay so reconnecting with a pre-merge ID replays pre-merge, intermediate,
// and post-merge events in strict sequence order.
func (d *DB) ChannelLineageIDs(ctx context.Context, idOrSlug string) ([]string, error) {
	ref := strings.TrimSpace(idOrSlug)
	targetID, _, err := d.ResolveChannel(ctx, ref)
	if err != nil {
		if ref != "" {
			return []string{ref}, err
		}
		return nil, err
	}
	ids := []string{targetID}
	seen := map[string]bool{targetID: true}
	rows, qErr := d.sql.QueryContext(ctx, `SELECT source_key FROM channel_redirects WHERE source_kind = 'id' AND target_channel_id = ?`, targetID)
	if qErr == nil {
		defer rows.Close()
		for rows.Next() {
			var srcID string
			if rows.Scan(&srcID) == nil && srcID != "" && !seen[srcID] {
				seen[srcID] = true
				ids = append(ids, srcID)
			}
		}
	}
	return ids, nil
}

// TokenScopes reloads the current live scopes for an active API token from SQLite.
func (d *DB) TokenScopes(ctx context.Context, tokenID string) ([]string, error) {
	return tokenScopesForTx(ctx, d.sql, tokenID, nil)
}

func tokenScopesForTx(ctx context.Context, q sqlQueryer, tokenID string, fallback []string) ([]string, error) {
	if tokenID == "" {
		tokenID = tokenIDFromContext(ctx)
	}
	if tokenID == "" {
		return fallback, nil
	}
	var scopesJSON string
	var revokedAt sql.NullString
	err := q.QueryRowContext(ctx, `SELECT scopes_json, revoked_at FROM api_tokens WHERE id = ?`, tokenID).Scan(&scopesJSON, &revokedAt)
	if errors.Is(err, sql.ErrNoRows) || revokedAt.Valid {
		return nil, ErrForbidden
	}
	if err != nil {
		return nil, err
	}
	var scopes []string
	if err := json.Unmarshal([]byte(scopesJSON), &scopes); err != nil {
		return nil, err
	}
	return scopes, nil
}

func (d *DB) ListChannelRedirects(ctx context.Context) (*model.ChannelRedirects, error) {
	rows, err := d.sql.QueryContext(ctx, `SELECT source_kind, source_key, target_channel_id FROM channel_redirects`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	type rawEntry struct {
		kind, key, target string
	}
	var entries []rawEntry
	for rows.Next() {
		var e rawEntry
		if err := rows.Scan(&e.kind, &e.key, &e.target); err != nil {
			return nil, err
		}
		entries = append(entries, e)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	out := &model.ChannelRedirects{
		ByID:   make(map[string]string),
		BySlug: make(map[string]string),
	}
	for _, e := range entries {
		finalID, _, err := followChannelRedirectIDQ(ctx, d.sql, e.target)
		if err != nil {
			continue
		}
		switch e.kind {
		case "id":
			if e.key != finalID {
				out.ByID[e.key] = finalID
			}
		case "slug":
			out.BySlug[e.key] = finalID
		}
	}
	return out, nil
}

func (d *DB) getChannelExactQ(ctx context.Context, q sqlQueryer, idOrSlug string) (*model.Channel, error) {
	idOrSlug = strings.TrimPrefix(strings.TrimSpace(idOrSlug), "#")
	if idOrSlug == "" {
		return nil, ErrNotFound
	}
	var ch model.Channel
	var catID sql.NullString
	var ttl sql.NullInt64
	var settingsJSON, createdAt string
	err := q.QueryRowContext(ctx, `
		SELECT c.id, c.slug, c.name, c.icon, c.tint, c.category_id, c.position, c.kind, c.default_view,
		       c.default_ttl_sec, c.settings_json, c.created_at,
		       (SELECT COUNT(*) FROM items i WHERE i.channel_id = c.id AND i.deleted_at IS NULL) AS item_count,
		       (SELECT COUNT(*) FROM items i WHERE i.channel_id = c.id AND i.deleted_at IS NULL AND i.pinned = 1) AS pinned_count
		FROM channels c
		WHERE c.id = ? OR c.slug = ?
	`, idOrSlug, strings.ToLower(idOrSlug)).Scan(&ch.ID, &ch.Slug, &ch.Name, &ch.Icon, &ch.Tint, &catID, &ch.Position, &ch.Kind,
		&ch.DefaultView, &ttl, &settingsJSON, &createdAt, &ch.ItemCount, &ch.PinnedCount)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if catID.Valid {
		v := catID.String
		ch.CategoryID = &v
	}
	if ttl.Valid {
		v := ttl.Int64
		ch.DefaultTTLSec = &v
	}
	_ = json.Unmarshal([]byte(settingsJSON), &ch.Settings)
	ch.CreatedAt = parseTime(createdAt)
	return &ch, nil
}

// getChannelWithListStatsQ matches ListChannels semantics (top-level item_count + non-archived standalone threads).
func (d *DB) getChannelWithListStatsQ(ctx context.Context, q sqlQueryer, id string) (*model.Channel, error) {
	var ch model.Channel
	var catID sql.NullString
	var ttl sql.NullInt64
	var settingsJSON, createdAt string
	err := q.QueryRowContext(ctx, `
		SELECT c.id, c.slug, c.name, c.icon, c.tint, c.category_id, c.position, c.kind, c.default_view,
		       c.default_ttl_sec, c.settings_json, c.created_at,
		       (SELECT COUNT(*) FROM items i WHERE i.channel_id = c.id AND i.deleted_at IS NULL AND i.thread_id IS NULL) AS item_count,
		       (SELECT COUNT(*) FROM items i WHERE i.channel_id = c.id AND i.deleted_at IS NULL AND i.pinned = 1) AS pinned_count
		FROM channels c
		WHERE c.id = ?
	`, id).Scan(&ch.ID, &ch.Slug, &ch.Name, &ch.Icon, &ch.Tint, &catID, &ch.Position, &ch.Kind,
		&ch.DefaultView, &ttl, &settingsJSON, &createdAt, &ch.ItemCount, &ch.PinnedCount)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if catID.Valid {
		v := catID.String
		ch.CategoryID = &v
	}
	if ttl.Valid {
		v := ttl.Int64
		ch.DefaultTTLSec = &v
	}
	_ = json.Unmarshal([]byte(settingsJSON), &ch.Settings)
	ch.CreatedAt = parseTime(createdAt)

	trows, err := q.QueryContext(ctx, `
		SELECT t.id, t.channel_id, t.parent_item_id, t.title, t.icon, t.archived, t.created_at, t.last_activity_at,
		       (SELECT COUNT(*) FROM items i WHERE i.thread_id = t.id AND i.deleted_at IS NULL) AS item_count
		FROM threads t
		WHERE t.channel_id = ? AND t.archived = 0 AND t.parent_item_id IS NULL
		ORDER BY t.created_at ASC
	`, ch.ID)
	if err != nil {
		return nil, err
	}
	defer trows.Close()
	for trows.Next() {
		var th model.Thread
		var parentID sql.NullString
		var archived int
		var tCreated, tLastAct string
		if err := trows.Scan(&th.ID, &th.ChannelID, &parentID, &th.Title, &th.Icon, &archived, &tCreated, &tLastAct, &th.ItemCount); err != nil {
			return nil, err
		}
		if parentID.Valid {
			v := parentID.String
			th.ParentItemID = &v
		}
		th.Archived = archived != 0
		th.CreatedAt = parseTime(tCreated)
		th.LastActivityAt = parseTime(tLastAct)
		ch.Threads = append(ch.Threads, th)
	}
	return &ch, trows.Err()
}

func (d *DB) resolveMergeSourcesQ(ctx context.Context, q sqlQueryer, rawIDs []string) ([]model.Channel, error) {
	if len(rawIDs) < 2 {
		return nil, fmt.Errorf("%w: select at least 2 channels to merge", ErrInvalidInput)
	}
	seen := make(map[string]bool, len(rawIDs))
	sources := make([]model.Channel, 0, len(rawIDs))
	for _, raw := range rawIDs {
		if strings.TrimSpace(raw) == "" {
			return nil, fmt.Errorf("%w: channel ID cannot be empty", ErrInvalidInput)
		}
		ch, err := d.getChannelExactQ(ctx, q, raw)
		if err != nil {
			if errors.Is(err, ErrNotFound) {
				return nil, fmt.Errorf("%w: channel %q no longer exists", ErrNotFound, raw)
			}
			return nil, err
		}
		if seen[ch.ID] {
			return nil, fmt.Errorf("%w: duplicate source channel #%s in merge request", ErrInvalidInput, ch.Slug)
		}
		if isProtectedMergeChannel(*ch) {
			return nil, fmt.Errorf("%w: Scratchpad cannot be merged with other channels", ErrInvalidInput)
		}
		seen[ch.ID] = true
		sources = append(sources, *ch)
	}
	return sources, nil
}

func computeMergeTTL(sources []model.Channel) (targetTTL *int64, hasEphemeral bool, ephemeralSourceIDs []string) {
	hasPermanent := false
	var maxTTL int64
	for _, s := range sources {
		if s.DefaultTTLSec != nil && *s.DefaultTTLSec > 0 {
			hasEphemeral = true
			ephemeralSourceIDs = append(ephemeralSourceIDs, s.ID)
			if *s.DefaultTTLSec > maxTTL {
				maxTTL = *s.DefaultTTLSec
			}
		} else {
			hasPermanent = true
		}
	}
	if hasPermanent || !hasEphemeral {
		return nil, hasEphemeral, ephemeralSourceIDs
	}
	return &maxTTL, true, ephemeralSourceIDs
}

func (d *DB) computeMergeStatsQ(ctx context.Context, q sqlQueryer, sources []model.Channel, targetSlug string, targetID string, targetTTL *int64, ephemeralSourceIDs []string) ([]model.MergeSourceSummary, model.MergeCounts, error) {
	summaries := make([]model.MergeSourceSummary, len(sources))
	var counts model.MergeCounts

	sourceIDs := make([]string, len(sources))
	sourceSlugs := make([]string, len(sources))
	for i, s := range sources {
		sourceIDs[i] = s.ID
		sourceSlugs[i] = s.Slug
		sum := model.MergeSourceSummary{
			ID:            s.ID,
			Slug:          s.Slug,
			Name:          s.Name,
			Icon:          s.Icon,
			Tint:          s.Tint,
			DefaultTTLSec: s.DefaultTTLSec,
		}
		if err := q.QueryRowContext(ctx, `
			SELECT
				(SELECT COUNT(*) FROM items WHERE channel_id = ?1 AND deleted_at IS NULL AND thread_id IS NULL),
				(SELECT COUNT(*) FROM items WHERE channel_id = ?1 AND deleted_at IS NULL AND thread_id IS NOT NULL),
				(SELECT COUNT(*) FROM threads WHERE channel_id = ?1 AND archived = 0),
				(SELECT COUNT(*) FROM threads WHERE channel_id = ?1 AND archived != 0),
				(SELECT COUNT(*) FROM items WHERE channel_id = ?1 AND deleted_at IS NULL AND pinned = 1),
				(SELECT COUNT(*) FROM items WHERE channel_id = ?1 AND deleted_at IS NOT NULL),
				(SELECT COUNT(*) FROM attachments a JOIN items i ON i.id = a.item_id WHERE i.channel_id = ?1 AND a.deleted_at IS NOT NULL),
				(SELECT COUNT(*) FROM attachments a JOIN items i ON i.id = a.item_id WHERE i.channel_id = ?1 AND i.deleted_at IS NULL AND a.deleted_at IS NULL)
		`, s.ID).Scan(
			&sum.TopLevelItems, &sum.ReplyItems, &sum.Threads, &sum.ArchivedThreads,
			&sum.PinnedItems, &sum.DeletedItems, &sum.DeletedAttachments, &sum.Attachments,
		); err != nil {
			return nil, counts, err
		}
		summaries[i] = sum
		counts.TopLevelItems += sum.TopLevelItems
		counts.ReplyItems += sum.ReplyItems
		counts.Threads += sum.Threads
		counts.ArchivedThreads += sum.ArchivedThreads
		counts.PinnedItems += sum.PinnedItems
		counts.DeletedItems += sum.DeletedItems
		counts.DeletedAttachments += sum.DeletedAttachments
		counts.Attachments += sum.Attachments
	}
	counts.TotalLiveItems = counts.TopLevelItems + counts.ReplyItems

	srcJSON, _ := json.Marshal(sourceIDs)
	const srcSet = `(SELECT value FROM json_each(?1))`
	if err := q.QueryRowContext(ctx, `
		SELECT
			COALESCE(SUM(CASE WHEN si.channel_id NOT IN `+srcSet+` AND ti.channel_id IN `+srcSet+` THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN si.channel_id IN `+srcSet+` AND ti.channel_id NOT IN `+srcSet+` THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN si.channel_id IN `+srcSet+` AND ti.channel_id IN `+srcSet+` THEN 1 ELSE 0 END), 0)
		FROM item_refs r
		JOIN items si ON si.id = r.source_item_id AND si.deleted_at IS NULL
		JOIN items ti ON ti.id = r.target_item_id AND ti.deleted_at IS NULL
		WHERE si.channel_id IN `+srcSet+` OR ti.channel_id IN `+srcSet,
		string(srcJSON),
	).Scan(&counts.IncomingRefs, &counts.OutgoingRefs, &counts.InternalRefs); err != nil {
		return nil, counts, err
	}

	if targetTTL == nil && len(ephemeralSourceIDs) > 0 {
		ephJSON, _ := json.Marshal(ephemeralSourceIDs)
		if err := q.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM items
			WHERE channel_id IN (SELECT value FROM json_each(?))
			  AND deleted_at IS NULL AND expires_at IS NOT NULL
		`, string(ephJSON)).Scan(&counts.EphemeralItemsMadePermanent); err != nil {
			return nil, counts, err
		}
	}

	removedIDs := make([]string, 0, len(sources))
	for _, id := range sourceIDs {
		if id != targetID {
			removedIDs = append(removedIDs, id)
		}
	}
	if len(removedIDs) > 0 {
		remJSON, _ := json.Marshal(removedIDs)
		if err := q.QueryRowContext(ctx, `
			SELECT COUNT(*) FROM offline_pins
			WHERE target_kind = 'channel' AND target_id IN (SELECT value FROM json_each(?))
		`, string(remJSON)).Scan(&counts.OfflinePinsMigrated); err != nil {
			return nil, counts, err
		}
	}

	if targetSlug != "" {
		views, err := listSavedViews(ctx, q)
		if err != nil {
			return nil, counts, err
		}
		for _, v := range views {
			if mergeSearchChannel(v.Query, sourceSlugs, targetSlug) != v.Query {
				counts.SavedViewsUpdated++
			}
		}
		rules, err := listRoutingRulesQ(ctx, q)
		if err != nil {
			return nil, counts, err
		}
		for _, r := range rules {
			m := mergeChannelList(r.MatchChannel, sourceSlugs, targetSlug)
			a := r.ActionChannelSlug
			if slices.ContainsFunc(sourceSlugs, func(s string) bool { return strings.EqualFold(s, a) }) {
				a = targetSlug
			}
			if m != r.MatchChannel || a != r.ActionChannelSlug {
				counts.RoutingRulesUpdated++
			}
		}
	}

	return summaries, counts, nil
}

func normalizeMergeDisplayName(name string) string {
	return strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(name), "#"))
}

// resolveMergeTargetMatchQ determines whether a merge reuses one of the selected
// source channels (matching by slug first, then by exact case-insensitive display
// name when no explicit slug was provided) and rejects collisions with any unselected
// channel by either slug or normalized display name.
func resolveMergeTargetMatchQ(
	ctx context.Context,
	q sqlQueryer,
	sources []model.Channel,
	targetName, targetSlug string,
	hasExplicitSlug bool,
) (reused *model.Channel, resolvedSlug string, conflictID, conflictSlug, conflictMsg string, err error) {
	resolvedSlug = targetSlug

	// 1. Exact slug match among selected sources.
	for i := range sources {
		if sources[i].Slug == targetSlug {
			ch := sources[i]
			reused = &ch
			break
		}
	}

	// 2. Fallback: exact case-insensitive display-name match among selected sources
	// (e.g. legacy accented/CJK channels whose stored slug differs from mergeSlugify).
	if reused == nil && !hasExplicitSlug && targetName != "" {
		var matches []model.Channel
		for _, src := range sources {
			if strings.EqualFold(normalizeMergeDisplayName(src.Name), targetName) {
				matches = append(matches, src)
			}
		}
		if len(matches) == 1 {
			ch := matches[0]
			reused = &ch
			resolvedSlug = ch.Slug
		}
	}

	sourceIDs := make(map[string]bool, len(sources))
	for _, src := range sources {
		sourceIDs[src.ID] = true
	}

	rows, qErr := q.QueryContext(ctx, `SELECT id, slug, name FROM channels`)
	if qErr != nil {
		return nil, "", "", "", "", qErr
	}
	defer rows.Close()

	checkNameConflict := reused == nil || !strings.EqualFold(normalizeMergeDisplayName(reused.Name), targetName)
	for rows.Next() {
		var id, slug, name string
		if sErr := rows.Scan(&id, &slug, &name); sErr != nil {
			return nil, "", "", "", "", sErr
		}
		if sourceIDs[id] {
			continue
		}
		if slug == resolvedSlug {
			return nil, resolvedSlug, id, slug, fmt.Sprintf("Channel #%s already exists. Include it in the merge or choose a different name.", slug), nil
		}
		if checkNameConflict && targetName != "" && strings.EqualFold(normalizeMergeDisplayName(name), targetName) {
			return nil, resolvedSlug, id, slug, fmt.Sprintf("Channel %q (#%s) already exists. Include it in the merge or choose a different name.", strings.TrimSpace(name), slug), nil
		}
	}
	if rErr := rows.Err(); rErr != nil {
		return nil, "", "", "", "", rErr
	}

	return reused, resolvedSlug, "", "", "", nil
}

func (d *DB) PreviewMergeChannels(ctx context.Context, in MergeChannelsInput) (*model.MergeChannelsPreview, error) {
	if in.Icon != nil {
		if _, err := ValidateSymbolIcon(*in.Icon); err != nil {
			return nil, err
		}
	}
	if in.Tint != nil {
		if _, err := ValidateRowTint(*in.Tint); err != nil {
			return nil, err
		}
	}
	tx, err := d.sql.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	sources, err := d.resolveMergeSourcesQ(ctx, tx, in.SourceChannelIDs)
	if err != nil {
		return nil, err
	}
	targetTTL, hasEphemeral, ephemeralIDs := computeMergeTTL(sources)

	preview := &model.MergeChannelsPreview{
		TargetDefaultTTLSec: targetTTL,
		HasEphemeralSources: hasEphemeral,
	}

	var reusedID string
	if strings.TrimSpace(in.Name) != "" || strings.TrimSpace(in.Slug) != "" {
		rawName := in.Name
		if strings.TrimSpace(rawName) == "" {
			rawName = strings.TrimPrefix(strings.TrimSpace(in.Slug), "#")
		}
		name, slug, idErr := MergeChannelIdentity(rawName, in.Slug)
		if idErr != nil {
			preview.NameValid = false
			preview.NameError = strings.TrimPrefix(idErr.Error(), ErrInvalidInput.Error()+": ")
		} else {
			reused, resolvedSlug, conflictID, conflictSlug, conflictMsg, matchErr := resolveMergeTargetMatchQ(
				ctx, tx, sources, name, slug, strings.TrimSpace(in.Slug) != "",
			)
			if matchErr != nil {
				return nil, matchErr
			}
			preview.TargetName = name
			preview.TargetSlug = resolvedSlug
			if conflictID != "" {
				preview.NameValid = false
				preview.ConflictChannelID = conflictID
				preview.ConflictChannelSlug = conflictSlug
				preview.NameError = conflictMsg
			} else {
				if reused != nil {
					reusedID = reused.ID
					preview.ReusingChannelID = &reusedID
				}
				preview.NameValid = true
			}
		}
	}

	summaries, counts, err := d.computeMergeStatsQ(ctx, tx, sources, preview.TargetSlug, reusedID, targetTTL, ephemeralIDs)
	if err != nil {
		return nil, err
	}
	preview.Sources = summaries
	preview.Counts = counts
	return preview, nil
}

func (d *DB) MergeChannels(ctx context.Context, in MergeChannelsInput, actorID string) (*model.MergeChannelsResult, []*model.Event, []string, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	if d.RelocatedTo(ctx) != "" {
		return nil, nil, nil, fmt.Errorf("%w: library relocated", ErrConflict)
	}

	rawName := in.Name
	if strings.TrimSpace(rawName) == "" && strings.TrimSpace(in.Slug) != "" {
		rawName = strings.TrimPrefix(strings.TrimSpace(in.Slug), "#")
	}
	targetName, targetSlug, err := MergeChannelIdentity(rawName, in.Slug)
	if err != nil {
		return nil, nil, nil, err
	}
	var overrideIcon *string
	if in.Icon != nil {
		validated, err := ValidateSymbolIcon(*in.Icon)
		if err != nil {
			return nil, nil, nil, err
		}
		overrideIcon = &validated
	}
	var overrideTint *string
	if in.Tint != nil {
		validated, err := ValidateRowTint(*in.Tint)
		if err != nil {
			return nil, nil, nil, err
		}
		overrideTint = &validated
	}

	tx, err := d.beginImmediateTx(ctx)
	if err != nil {
		return nil, nil, nil, err
	}
	defer tx.Rollback()

	sources, err := d.resolveMergeSourcesQ(ctx, tx, in.SourceChannelIDs)
	if err != nil {
		return nil, nil, nil, err
	}

	reusedTarget, resolvedSlug, conflictID, _, conflictMsg, err := resolveMergeTargetMatchQ(
		ctx, tx, sources, targetName, targetSlug, strings.TrimSpace(in.Slug) != "",
	)
	if err != nil {
		return nil, nil, nil, err
	}
	targetSlug = resolvedSlug
	if conflictID != "" {
		return nil, nil, nil, fmt.Errorf("%w: %s", ErrConflict, conflictMsg)
	}

	if in.SetCategory && in.CategoryID != nil && *in.CategoryID != "" {
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM categories WHERE id = ?)`, *in.CategoryID).Scan(&exists); err != nil {
			return nil, nil, nil, err
		}
		if !exists {
			return nil, nil, nil, fmt.Errorf("%w: category not found", ErrNotFound)
		}
	}

	targetTTL, _, ephemeralIDs := computeMergeTTL(sources)
	reusedID := ""
	if reusedTarget != nil {
		reusedID = reusedTarget.ID
	}

	_, counts, err := d.computeMergeStatsQ(ctx, tx, sources, targetSlug, reusedID, targetTTL, ephemeralIDs)
	if err != nil {
		return nil, nil, nil, err
	}

	// Capture attachment -> old channel slug mapping before reparenting so views/ merge can preserve AttachedAt symlinks.
	oldSlugByAtt := make(map[string]string)
	if in.MergeViews != nil {
		srcIDs := make([]string, len(sources))
		for i, s := range sources {
			srcIDs[i] = s.ID
		}
		filter, args, err := itemIDFilter(srcIDs)
		if err != nil {
			return nil, nil, nil, err
		}
		beforeViews, err := listViewsQ(ctx, tx, "i.deleted_at IS NULL AND i.channel_id IN "+filter, args...)
		if err != nil {
			return nil, nil, nil, err
		}
		for _, v := range beforeViews {
			oldSlugByAtt[v.ID] = v.ChannelSlug
		}
	}

	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)

	// Reclaim any prior slug redirect for the target slug while preserving old UUID tombstones.
	if err := clearSlugRedirectTx(ctx, tx, targetSlug); err != nil {
		return nil, nil, nil, err
	}

	var targetID string
	if reusedTarget != nil {
		targetID = reusedTarget.ID
		icon := reusedTarget.Icon
		if overrideIcon != nil {
			icon = *overrideIcon
		}
		tint := reusedTarget.Tint
		if _, err := ValidateRowTint(tint); err != nil {
			tint = ""
		}
		if overrideTint != nil {
			tint = *overrideTint
		}
		catID := reusedTarget.CategoryID
		if in.SetCategory {
			catID = in.CategoryID
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE channels
			SET name = ?, icon = ?, tint = ?, category_id = ?, default_ttl_sec = ?
			WHERE id = ?
		`, targetName, icon, tint, catID, targetTTL, targetID); err != nil {
			return nil, nil, nil, err
		}
	} else {
		targetID = d.NewID()
		minPos := sources[0].Position
		icon := ""
		tint := ""
		for _, s := range sources {
			if s.Position < minPos {
				minPos = s.Position
			}
			if icon == "" && s.Icon != "" {
				icon = s.Icon
			}
			if tint == "" && s.Tint != "" {
				if validTint, err := ValidateRowTint(s.Tint); err == nil {
					tint = validTint
				}
			}
		}
		if overrideIcon != nil {
			icon = *overrideIcon
		}
		if overrideTint != nil {
			tint = *overrideTint
		}
		catID := sources[0].CategoryID
		if in.SetCategory {
			catID = in.CategoryID
		}
		defView := sources[0].DefaultView
		if defView == "" {
			defView = "stream"
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO channels (id, slug, name, icon, tint, category_id, position, kind, default_view, default_ttl_sec, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, 'stream', ?, ?, ?)
		`, targetID, targetSlug, targetName, icon, tint, catID, minPos, defView, targetTTL, nowStr); err != nil {
			if strings.Contains(err.Error(), "UNIQUE") {
				return nil, nil, nil, fmt.Errorf("%w: channel #%s already exists. Include it in the merge or choose a different name", ErrConflict, targetSlug)
			}
			return nil, nil, nil, err
		}
	}

	mergedRefs := make([]model.MergedChannelRef, len(sources))
	sourceIDs := make([]string, len(sources))
	sourceSlugs := make([]string, len(sources))
	removedIDs := make([]string, 0, len(sources))
	removedSlugs := make([]string, 0, len(sources))
	removedSources := make([]model.Channel, 0, len(sources))

	for i, s := range sources {
		mergedRefs[i] = model.MergedChannelRef{ID: s.ID, Slug: s.Slug, Name: s.Name}
		sourceIDs[i] = s.ID
		sourceSlugs[i] = s.Slug
		if s.ID != targetID {
			removedIDs = append(removedIDs, s.ID)
			removedSlugs = append(removedSlugs, s.Slug)
			removedSources = append(removedSources, s)
		}
	}

	remJSON, _ := json.Marshal(removedIDs)
	const remSet = `(SELECT value FROM json_each(?))`

	// 1. Reparent ALL threads (standalone, reply, archived, Arena, Tab Dump).
	if _, err := tx.ExecContext(ctx, `UPDATE threads SET channel_id = ? WHERE channel_id IN `+remSet, targetID, string(remJSON)); err != nil {
		return nil, nil, nil, err
	}

	// 2. If merging ephemeral source(s) into a permanent target, clear inherited expiry BEFORE reparenting
	// so both kept-ephemeral and moved-ephemeral items survive permanently.
	if targetTTL == nil && len(ephemeralIDs) > 0 {
		ephJSON, _ := json.Marshal(ephemeralIDs)
		if _, err := tx.ExecContext(ctx, `
			UPDATE items SET expires_at = NULL
			WHERE channel_id IN (SELECT value FROM json_each(?)) AND deleted_at IS NULL AND expires_at IS NOT NULL
		`, string(ephJSON)); err != nil {
			return nil, nil, nil, err
		}
	}

	// 3. Reparent ALL live items from removed channels and bump their seq so /api/v1/sync sees the new channel_id.
	var metaSeq, maxItemSeq int64
	if err := tx.QueryRowContext(ctx, `SELECT CAST(value AS INTEGER) FROM meta WHERE key = 'seq'`).Scan(&metaSeq); err != nil {
		return nil, nil, nil, err
	}
	if err := tx.QueryRowContext(ctx, `SELECT COALESCE(MAX(seq), 0) FROM items`).Scan(&maxItemSeq); err != nil {
		return nil, nil, nil, err
	}
	baseSeq := max(metaSeq, maxItemSeq)

	res, err := tx.ExecContext(ctx, `
		UPDATE items
		SET channel_id = ?1, seq = ?2 + moved.rn
		FROM (
			SELECT id, ROW_NUMBER() OVER (ORDER BY seq ASC, id ASC) AS rn
			FROM items
			WHERE channel_id IN (SELECT value FROM json_each(?3)) AND deleted_at IS NULL
		) AS moved
		WHERE items.id = moved.id
	`, targetID, baseSeq, string(remJSON))
	if err != nil {
		return nil, nil, nil, err
	}
	movedLive, err := res.RowsAffected()
	if err != nil {
		return nil, nil, nil, err
	}
	if movedLive > 0 || baseSeq > metaSeq {
		if _, err := tx.ExecContext(ctx, `UPDATE meta SET value = ? WHERE key = 'seq'`, fmt.Sprintf("%d", baseSeq+movedLive)); err != nil {
			return nil, nil, nil, err
		}
	}

	// 4. Reparent ALL soft-deleted items so Recently Deleted restores cleanly into the merged target.
	if _, err := tx.ExecContext(ctx, `
		UPDATE items SET channel_id = ?
		WHERE channel_id IN `+remSet+` AND deleted_at IS NOT NULL
	`, targetID, string(remJSON)); err != nil {
		return nil, nil, nil, err
	}

	// 5. Reparent denormalized file_index rows.
	if _, err := tx.ExecContext(ctx, `UPDATE file_index SET channel_id = ? WHERE channel_id IN `+remSet, targetID, string(remJSON)); err != nil {
		return nil, nil, nil, err
	}

	// 6. Migrate polymorphic channel offline_pins.
	if _, err := tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO offline_pins (target_kind, target_id, created_at)
		SELECT 'channel', ?1, MIN(created_at)
		FROM offline_pins
		WHERE target_kind = 'channel' AND target_id IN (SELECT value FROM json_each(?2))
		HAVING COUNT(*) > 0
	`, targetID, string(remJSON)); err != nil {
		return nil, nil, nil, err
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM offline_pins
		WHERE target_kind = 'channel' AND target_id IN `+remSet, string(remJSON)); err != nil {
		return nil, nil, nil, err
	}

	// 7. Flatten transitive redirects pointing at removed channels, then write tombstones for removed sources.
	if _, err := tx.ExecContext(ctx, `
		UPDATE channel_redirects SET target_channel_id = ?
		WHERE target_channel_id IN `+remSet, targetID, string(remJSON)); err != nil {
		return nil, nil, nil, err
	}
	for _, src := range removedSources {
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO channel_redirects (source_kind, source_key, target_channel_id, created_at)
			VALUES ('id', ?, ?, ?)
			ON CONFLICT(source_kind, source_key) DO UPDATE SET
				target_channel_id = excluded.target_channel_id,
				created_at = excluded.created_at
		`, src.ID, targetID, nowStr); err != nil {
			return nil, nil, nil, err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO channel_redirects (source_kind, source_key, target_channel_id, created_at)
			VALUES ('slug', ?, ?, ?)
			ON CONFLICT(source_kind, source_key) DO UPDATE SET
				target_channel_id = excluded.target_channel_id,
				created_at = excluded.created_at
		`, src.Slug, targetID, nowStr); err != nil {
			return nil, nil, nil, err
		}
	}
	// Defensive guard: never leave self-redirects.
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM channel_redirects
		WHERE (source_kind = 'id' AND source_key = ?)
		   OR (source_kind = 'slug' AND source_key = ?)
	`, targetID, targetSlug); err != nil {
		return nil, nil, nil, err
	}

	// 8. Rewrite channel references across routing_rules, saved_views, user_prefs, and api_tokens.
	viewsChanged, rulesChanged, prefsChanged, downgradedTokens, err := mergeChannelReferencesTx(ctx, tx, sourceSlugs, targetSlug, nowStr)
	if err != nil {
		return nil, nil, nil, err
	}

	// 9. Delete obsolete source channels (zero items/threads remain, so zero cascades occur).
	if _, err := tx.ExecContext(ctx, `DELETE FROM channels WHERE id IN `+remSet, string(remJSON)); err != nil {
		return nil, nil, nil, err
	}

	targetCh, err := d.getChannelWithListStatsQ(ctx, tx, targetID)
	if err != nil {
		return nil, nil, nil, err
	}

	payload := model.ChannelMergedPayload{
		TargetChannel:       *targetCh,
		MergedChannels:      mergedRefs,
		SourceIDs:           sourceIDs,
		SourceSlugs:         sourceSlugs,
		RemovedChannelIDs:   removedIDs,
		RemovedChannelSlugs: removedSlugs,
		ReusedTargetID:      reusedTarget != nil,
		Counts:              counts,
	}

	// Emit global channel.merged event (ChannelID="" so channel-filtered WS subscribers receive it).
	mergeEv := &model.Event{
		Type:      "channel.merged",
		ChannelID: "",
		ActorID:   actorID,
		Timestamp: now,
		Payload:   payload,
	}
	if err := d.appendEventTx(ctx, tx, mergeEv); err != nil {
		return nil, nil, nil, err
	}
	events := []*model.Event{mergeEv}

	if viewsChanged {
		allViews, err := listSavedViews(ctx, tx)
		if err != nil {
			return nil, nil, nil, err
		}
		ev := &model.Event{Type: "views.updated", ActorID: actorID, Timestamp: now, Payload: allViews}
		if err := d.appendEventTx(ctx, tx, ev); err != nil {
			return nil, nil, nil, err
		}
		events = append(events, ev)
	}
	if rulesChanged {
		allRules, err := listRoutingRulesQ(ctx, tx)
		if err != nil {
			return nil, nil, nil, err
		}
		ev := &model.Event{Type: "rules.updated", ActorID: actorID, Timestamp: now, Payload: allRules}
		if err := d.appendEventTx(ctx, tx, ev); err != nil {
			return nil, nil, nil, err
		}
		events = append(events, ev)
	}
	if prefsChanged {
		allPrefs, err := getUserPrefsQ(ctx, tx)
		if err != nil {
			return nil, nil, nil, err
		}
		ev := &model.Event{Type: "prefs.updated", ActorID: actorID, Timestamp: now, Payload: allPrefs}
		if err := d.appendEventTx(ctx, tx, ev); err != nil {
			return nil, nil, nil, err
		}
		events = append(events, ev)
	}

	// 10. Stage and swap filesystem views/ mirror BEFORE committing SQLite so failures roll back atomically.
	var undoViews, cleanupViews func() error
	if in.MergeViews != nil {
		undoViews, cleanupViews, err = in.MergeViews(sourceSlugs, targetSlug, func() ([]MergeViewAttachment, error) {
			atts, err := listAttachmentsForViews(ctx, tx, targetID)
			if err != nil {
				return nil, err
			}
			out := make([]MergeViewAttachment, len(atts))
			for i, a := range atts {
				oldSlug := oldSlugByAtt[a.ID]
				if oldSlug == "" {
					oldSlug = a.ChannelSlug
				}
				out[i] = MergeViewAttachment{ViewAttachmentInfo: a, OldChannelSlug: oldSlug}
			}
			return out, nil
		})
		if err != nil {
			return nil, nil, nil, err
		}
	}

	if err := tx.Commit(ctx); err != nil {
		if undoViews != nil {
			err = errors.Join(err, undoViews())
		}
		return nil, nil, nil, err
	}
	if cleanupViews != nil {
		_ = cleanupViews()
	}

	result := &model.MergeChannelsResult{
		ChannelMergedPayload: payload,
		Seq:                  mergeEv.Seq,
	}
	return result, events, downgradedTokens, nil
}

func getUserPrefsQ(ctx context.Context, q sqlQueryer) (map[string]any, error) {
	rows, err := q.QueryContext(ctx, `SELECT key, value_json FROM user_prefs ORDER BY key ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	prefs := make(map[string]any)
	for rows.Next() {
		var key, valJSON string
		if err := rows.Scan(&key, &valJSON); err != nil {
			return nil, err
		}
		var val any
		if err := json.Unmarshal([]byte(valJSON), &val); err != nil {
			val = valJSON
		}
		prefs[key] = val
	}
	return prefs, rows.Err()
}

func listRoutingRulesQ(ctx context.Context, q sqlQueryer) ([]model.RoutingRule, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, name, enabled, priority, match_channel, match_domain, match_kind, match_ext,
		       match_contains, action_channel_slug, action_add_tags_json, created_at
		FROM routing_rules
		ORDER BY priority ASC, created_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRoutingRules(rows)
}

func mergeChannelReferencesTx(ctx context.Context, tx sqlExecer, sourceSlugs []string, targetSlug, nowStr string) (viewsChanged, rulesChanged, prefsChanged bool, downgradedTokens []string, err error) {
	rules, err := listRoutingRulesQ(ctx, tx)
	if err != nil {
		return false, false, false, nil, err
	}
	for _, rule := range rules {
		match := mergeChannelList(rule.MatchChannel, sourceSlugs, targetSlug)
		action := rule.ActionChannelSlug
		if slices.ContainsFunc(sourceSlugs, func(s string) bool { return strings.EqualFold(s, action) }) {
			action = targetSlug
		}
		if match != rule.MatchChannel || action != rule.ActionChannelSlug {
			if _, err := tx.ExecContext(ctx, `UPDATE routing_rules SET match_channel = ?, action_channel_slug = ? WHERE id = ?`, match, action, rule.ID); err != nil {
				return false, false, false, nil, err
			}
			rulesChanged = true
		}
	}

	views, err := listSavedViews(ctx, tx)
	if err != nil {
		return false, false, false, nil, err
	}
	for _, view := range views {
		query := mergeSearchChannel(view.Query, sourceSlugs, targetSlug)
		if query != view.Query {
			if _, err := tx.ExecContext(ctx, `UPDATE saved_views SET query = ? WHERE id = ?`, query, view.ID); err != nil {
				return false, false, false, nil, err
			}
			viewsChanged = true
		}
	}

	for _, oldSlug := range sourceSlugs {
		if oldSlug == targetSlug {
			continue
		}
		res, err := tx.ExecContext(ctx, `
			UPDATE user_prefs SET value_json = json_quote(?), updated_at = ?
			WHERE key = 'last_channel' AND value_json = json_quote(?)
		`, targetSlug, nowStr, oldSlug)
		if err != nil {
			return false, false, false, nil, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			prefsChanged = true
		}
	}

	// Zero-privilege-escalation rewrite of scoped API tokens.
	trows, err := tx.QueryContext(ctx, `SELECT id, scopes_json FROM api_tokens`)
	if err != nil {
		return false, false, false, nil, err
	}
	type tokRow struct {
		id     string
		scopes []string
	}
	var tokens []tokRow
	for trows.Next() {
		var id, raw string
		if err := trows.Scan(&id, &raw); err != nil {
			trows.Close()
			return false, false, false, nil, err
		}
		var scopes []string
		if err := json.Unmarshal([]byte(raw), &scopes); err != nil {
			continue
		}
		tokens = append(tokens, tokRow{id: id, scopes: scopes})
	}
	trows.Close()
	if err := trows.Err(); err != nil {
		return false, false, false, nil, err
	}

	for _, tok := range tokens {
		updated, changed, downgraded := rewriteTokenScopesForMerge(tok.scopes, sourceSlugs, targetSlug)
		if !changed {
			continue
		}
		if downgraded {
			downgradedTokens = append(downgradedTokens, tok.id)
		}
		encoded, err := json.Marshal(updated)
		if err != nil {
			return false, false, false, nil, err
		}
		if _, err := tx.ExecContext(ctx, `UPDATE api_tokens SET scopes_json = ? WHERE id = ?`, string(encoded), tok.id); err != nil {
			return false, false, false, nil, err
		}
	}

	return viewsChanged, rulesChanged, prefsChanged, downgradedTokens, nil
}

func mergeChannelList(raw string, sourceSlugs []string, targetSlug string) string {
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	seen := make(map[string]bool, len(parts))
	changed := false

	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		slug := strings.TrimPrefix(trimmed, "#")
		if slug == "" {
			out = append(out, part)
			continue
		}
		matched := slices.ContainsFunc(sourceSlugs, func(s string) bool { return strings.EqualFold(s, slug) })
		nextPart := part
		key := strings.ToLower(slug)
		if matched {
			key = strings.ToLower(targetSlug)
			if slug != targetSlug {
				nextPart = strings.Replace(part, slug, targetSlug, 1)
				changed = true
			}
		}
		if matched && seen[key] {
			changed = true
			continue
		}
		seen[key] = true
		out = append(out, nextPart)
	}
	if !changed {
		return raw
	}
	return strings.Join(out, ",")
}

func mergeSearchChannel(raw string, sourceSlugs []string, targetSlug string) string {
	var out strings.Builder
	rest := raw
	seenTargetToken := false
	for _, tok := range tokenizeSearch(raw) {
		space, after, _ := strings.Cut(rest, tok)
		rest = after
		key, val, ok := strings.Cut(tok, ":")
		if ok && (strings.EqualFold(key, "in") || strings.EqualFold(key, "channel")) {
			list := strings.Trim(val, "\"'")
			rewritten := mergeChannelList(list, sourceSlugs, targetSlug)
			if rewritten != list {
				tok = key + ":" + strings.Replace(val, list, rewritten, 1)
			}
			// Drop redundant standalone qualifiers when separate tokens (e.g. `in:#a in:#b`) collapse to the same target.
			cleanParts := splitCSV(rewritten)
			if len(cleanParts) == 1 && strings.EqualFold(strings.TrimPrefix(cleanParts[0], "#"), targetSlug) {
				if seenTargetToken {
					continue
				}
				seenTargetToken = true
			}
		}
		out.WriteString(space)
		out.WriteString(tok)
	}
	out.WriteString(rest)
	return out.String()
}

// rewriteTokenScopesForMerge preserves channel-scoped permissions ONLY when the token
// already had that permission on EVERY merged source channel; otherwise strips partial
// source scopes so merging never escalates access to items from an ungranted channel.
func rewriteTokenScopesForMerge(scopes []string, sourceSlugs []string, targetSlug string) (updated []string, changed bool, downgraded bool) {
	prefixes := []string{"items:write:", "items:read:", "channels:read:"}

	sourceSet := make(map[string]bool, len(sourceSlugs))
	for _, s := range sourceSlugs {
		sourceSet[strings.ToLower(s)] = true
	}

	hasWildcardFor := func(prefix string) bool {
		base := strings.TrimSuffix(prefix, ":")
		for _, sc := range scopes {
			if sc == "*" || sc == prefix+"*" || sc == base {
				return true
			}
		}
		return false
	}

	hasWildcardItemsRead := hasWildcardFor("items:read:")
	hasWildcardPrefix := map[string]bool{
		"items:write:":   hasWildcardFor("items:write:"),
		"items:read:":    hasWildcardItemsRead,
		"channels:read:": hasWildcardItemsRead,
	}

	grantTarget := make(map[string]bool, len(prefixes))
	for _, prefix := range prefixes {
		if hasWildcardPrefix[prefix] {
			continue
		}
		hasAll := len(sourceSlugs) > 0
		for _, src := range sourceSlugs {
			found := false
			for _, sc := range scopes {
				if slug, ok := strings.CutPrefix(sc, prefix); ok && strings.EqualFold(slug, src) {
					found = true
					break
				}
			}
			if !found {
				hasAll = false
				break
			}
		}
		if hasAll {
			grantTarget[prefix] = true
		}
	}

	hadNarrowItemsRead := false
	hadNarrowChannelsRead := false
	for _, sc := range scopes {
		if slug, ok := strings.CutPrefix(sc, "items:read:"); ok && slug != "" && slug != "*" {
			hadNarrowItemsRead = true
		}
		if slug, ok := strings.CutPrefix(sc, "channels:read:"); ok && slug != "" && slug != "*" {
			hadNarrowChannelsRead = true
		}
	}

	out := make([]string, 0, len(scopes))
	emitted := make(map[string]bool, len(scopes))
	for _, sc := range scopes {
		matchedPrefix := ""
		for _, prefix := range prefixes {
			if slug, ok := strings.CutPrefix(sc, prefix); ok && sourceSet[strings.ToLower(slug)] {
				matchedPrefix = prefix
				break
			}
		}
		if matchedPrefix != "" {
			if grantTarget[matchedPrefix] {
				targetScope := matchedPrefix + targetSlug
				if !emitted[targetScope] {
					emitted[targetScope] = true
					out = append(out, targetScope)
				}
			} else if !hasWildcardPrefix[matchedPrefix] {
				downgraded = true
			}
			continue
		}
		if !emitted[sc] {
			emitted[sc] = true
			out = append(out, sc)
		}
	}

	// Prevent privilege escalation: readableChannels() and usageChannels() treat bare
	// "channels:read" / "channels:read:*" as an unrestricted wildcard when no narrower
	// per-channel read grants remain. If stripping merged sources leaves zero narrow
	// read scopes on a restricted reader token, strip bare channels:read too.
	if !hasWildcardItemsRead {
		hasRemainingItemsRead := false
		hasRemainingChannelsRead := false
		for _, sc := range out {
			if slug, ok := strings.CutPrefix(sc, "items:read:"); ok && slug != "" && slug != "*" {
				hasRemainingItemsRead = true
			}
			if slug, ok := strings.CutPrefix(sc, "channels:read:"); ok && slug != "" && slug != "*" {
				hasRemainingChannelsRead = true
			}
		}
		if (hadNarrowItemsRead && !hasRemainingItemsRead) ||
			(hadNarrowChannelsRead && !hasRemainingChannelsRead && !hasRemainingItemsRead) {
			filtered := make([]string, 0, len(out))
			for _, sc := range out {
				if sc == "channels:read" || sc == "channels:read:*" {
					downgraded = true
					continue
				}
				filtered = append(filtered, sc)
			}
			out = filtered
		}
	}

	if slices.Equal(scopes, out) {
		return scopes, false, false
	}
	return out, true, downgraded
}
