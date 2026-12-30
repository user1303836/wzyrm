package db

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
)

// --- Categories ---

func (d *DB) ListCategories(ctx context.Context) ([]model.Category, error) {
	rows, err := d.sql.QueryContext(ctx,
		`SELECT id, name, icon, tint, position, collapsed, created_at FROM categories ORDER BY position ASC, created_at ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.Category, 0)
	for rows.Next() {
		var c model.Category
		var collapsed int
		var createdAt string
		if err := rows.Scan(&c.ID, &c.Name, &c.Icon, &c.Tint, &c.Position, &collapsed, &createdAt); err != nil {
			return nil, err
		}
		c.Collapsed = collapsed != 0
		c.CreatedAt = parseTime(createdAt)
		out = append(out, c)
	}
	return out, rows.Err()
}

func (d *DB) getCategoryQ(ctx context.Context, q sqlQueryer, id string) (*model.Category, error) {
	var c model.Category
	var collapsed int
	var createdAt string
	err := q.QueryRowContext(ctx,
		`SELECT id, name, icon, tint, position, collapsed, created_at FROM categories WHERE id = ?`, id,
	).Scan(&c.ID, &c.Name, &c.Icon, &c.Tint, &c.Position, &collapsed, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	c.Collapsed = collapsed != 0
	c.CreatedAt = parseTime(createdAt)
	return &c, nil
}

type CreateCategoryInput struct {
	Name     string
	Icon     string
	Tint     string
	Position int
}

func (d *DB) CreateCategory(ctx context.Context, name string, position int) (*model.Category, error) {
	return d.CreateCategoryWithInput(ctx, CreateCategoryInput{Name: name, Position: position})
}

func (d *DB) CreateCategoryWithInput(ctx context.Context, in CreateCategoryInput) (*model.Category, error) {
	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, fmt.Errorf("%w: invalid category name", ErrInvalidInput)
	}
	icon, err := ValidateSymbolIcon(in.Icon)
	if err != nil {
		return nil, err
	}
	tint, err := ValidateRowTint(in.Tint)
	if err != nil {
		return nil, err
	}

	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	now := time.Now().UTC()
	c := &model.Category{
		ID:        d.NewID(),
		Name:      name,
		Icon:      icon,
		Tint:      tint,
		Position:  in.Position,
		CreatedAt: now,
	}
	_, err = d.sql.ExecContext(ctx,
		`INSERT INTO categories (id, name, icon, tint, position, collapsed, created_at) VALUES (?, ?, ?, ?, ?, 0, ?)`,
		c.ID, c.Name, c.Icon, c.Tint, c.Position, now.Format(time.RFC3339Nano),
	)
	if err != nil {
		return nil, err
	}
	return c, nil
}

type UpdateCategoryInput struct {
	Name      *string
	Icon      *string
	Tint      *string
	Position  *int
	Collapsed *bool
}

func (d *DB) UpdateCategory(ctx context.Context, id string, in UpdateCategoryInput) (*model.Category, bool, error) {
	var sets []string
	var args []any
	if in.Name != nil {
		name := strings.TrimSpace(*in.Name)
		if name == "" {
			return nil, false, fmt.Errorf("%w: invalid category name", ErrInvalidInput)
		}
		sets = append(sets, "name = ?")
		args = append(args, name)
	}
	if in.Icon != nil {
		icon, err := ValidateSymbolIcon(*in.Icon)
		if err != nil {
			return nil, false, err
		}
		sets = append(sets, "icon = ?")
		args = append(args, icon)
	}
	if in.Tint != nil {
		tint, err := ValidateRowTint(*in.Tint)
		if err != nil {
			return nil, false, err
		}
		sets = append(sets, "tint = ?")
		args = append(args, tint)
	}
	if in.Position != nil {
		sets = append(sets, "position = ?")
		args = append(args, *in.Position)
	}
	if in.Collapsed != nil {
		v := 0
		if *in.Collapsed {
			v = 1
		}
		sets = append(sets, "collapsed = ?")
		args = append(args, v)
	}

	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	if len(sets) == 0 {
		existing, err := d.getCategoryQ(ctx, d.sql, id)
		if err != nil {
			return nil, false, err
		}
		return existing, false, nil
	}
	args = append(args, id)
	res, err := d.sql.ExecContext(ctx, `UPDATE categories SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...)
	if err != nil {
		return nil, false, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return nil, false, ErrNotFound
	}
	updated, err := d.getCategoryQ(ctx, d.sql, id)
	if err != nil {
		return nil, false, err
	}
	return updated, true, nil
}

func (d *DB) DeleteCategory(ctx context.Context, id string) error {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	res, err := d.sql.ExecContext(ctx, `DELETE FROM categories WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// --- Channels ---

func (d *DB) ListChannels(ctx context.Context) ([]model.Channel, error) {
	rows, err := d.sql.QueryContext(ctx, `
		SELECT c.id, c.slug, c.name, c.icon, c.tint, c.category_id, c.position, c.kind, c.default_view,
		       c.default_ttl_sec, c.settings_json, c.created_at,
		       (SELECT COUNT(*) FROM items i WHERE i.channel_id = c.id AND i.deleted_at IS NULL AND i.thread_id IS NULL) AS item_count,
		       (SELECT COUNT(*) FROM items i WHERE i.channel_id = c.id AND i.deleted_at IS NULL AND i.pinned = 1) AS pinned_count
		FROM channels c
		ORDER BY c.position ASC, c.created_at ASC, c.id ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	channels := make([]model.Channel, 0)
	byID := make(map[string]int)
	for rows.Next() {
		var ch model.Channel
		var catID sql.NullString
		var ttl sql.NullInt64
		var settingsJSON, createdAt string
		if err := rows.Scan(&ch.ID, &ch.Slug, &ch.Name, &ch.Icon, &ch.Tint, &catID, &ch.Position, &ch.Kind,
			&ch.DefaultView, &ttl, &settingsJSON, &createdAt, &ch.ItemCount, &ch.PinnedCount); err != nil {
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
		byID[ch.ID] = len(channels)
		channels = append(channels, ch)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	// Hydrate standalone (non-archived) sub-threads per channel
	trows, err := d.sql.QueryContext(ctx, `
		SELECT t.id, t.channel_id, t.parent_item_id, t.title, t.icon, t.archived, t.created_at, t.last_activity_at,
		       (SELECT COUNT(*) FROM items i WHERE i.thread_id = t.id AND i.deleted_at IS NULL) AS item_count
		FROM threads t
		WHERE t.archived = 0 AND t.parent_item_id IS NULL
		ORDER BY t.created_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer trows.Close()
	for trows.Next() {
		var th model.Thread
		var parentID sql.NullString
		var archived int
		var createdAt, lastAct string
		if err := trows.Scan(&th.ID, &th.ChannelID, &parentID, &th.Title, &th.Icon, &archived, &createdAt, &lastAct, &th.ItemCount); err != nil {
			return nil, err
		}
		if parentID.Valid {
			v := parentID.String
			th.ParentItemID = &v
		}
		th.Archived = archived != 0
		th.CreatedAt = parseTime(createdAt)
		th.LastActivityAt = parseTime(lastAct)
		if idx, ok := byID[th.ChannelID]; ok {
			channels[idx].Threads = append(channels[idx].Threads, th)
		}
	}

	return channels, trows.Err()
}

type sqlQueryer interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

// ResolveChannel looks up routing and scope identifiers without computing feed counts.
// Follows persistent merge redirects when the requested channel was merged into another.
func (d *DB) ResolveChannel(ctx context.Context, idOrSlug string) (id, slug string, err error) {
	id, slug, _, err = resolveChannelQ(ctx, d.sql, idOrSlug)
	return id, slug, err
}

// ResolveDefaultChannel uses the same permanent destinations and order as the composer.
func (d *DB) ResolveDefaultChannel(ctx context.Context) (id, slug string, err error) {
	err = d.sql.QueryRowContext(ctx, `
		SELECT id, slug FROM channels
		WHERE kind <> 'scratchpad' AND slug <> '_' AND COALESCE(default_ttl_sec, 0) = 0
		ORDER BY (slug = 'general') DESC, position, created_at, id
		LIMIT 1
	`).Scan(&id, &slug)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return
}

func (d *DB) GetChannel(ctx context.Context, idOrSlug string) (*model.Channel, error) {
	return d.getChannelQ(ctx, d.sql, idOrSlug)
}

func (d *DB) getChannelQ(ctx context.Context, q sqlQueryer, idOrSlug string) (*model.Channel, error) {
	id, _, _, err := resolveChannelQ(ctx, q, idOrSlug)
	if err != nil {
		return nil, err
	}
	return d.getChannelExactQ(ctx, q, id)
}

type CreateChannelInput struct {
	Name          string
	Slug          string
	Icon          string
	Tint          string
	CategoryID    *string
	Kind          string
	DefaultView   string
	DefaultTTLSec *int64
}

func channelIdentity(name, slug string) (string, string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", "", fmt.Errorf("%w: channel name required", ErrInvalidInput)
	}
	if strings.TrimSpace(slug) == "" {
		return name, slugify(name), nil
	}
	slug, err := ValidateChannelSlug(slug)
	return name, slug, err
}

func (d *DB) CreateChannel(ctx context.Context, in CreateChannelInput, actorID string) (*model.Channel, *model.Event, error) {
	name, slug, err := channelIdentity(in.Name, in.Slug)
	if err != nil {
		return nil, nil, err
	}
	icon, err := ValidateSymbolIcon(in.Icon)
	if err != nil {
		return nil, nil, err
	}
	tint, err := ValidateRowTint(in.Tint)
	if err != nil {
		return nil, nil, err
	}
	kind := in.Kind
	if kind == "" {
		kind = "stream"
	}
	defView := in.DefaultView
	if defView == "" {
		defView = "stream"
	}

	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	var maxPos sql.NullInt64
	_ = tx.QueryRowContext(ctx, `SELECT MAX(position) FROM channels`).Scan(&maxPos)
	pos := int(maxPos.Int64) + 1

	now := time.Now().UTC()
	ch := &model.Channel{
		ID:            d.NewID(),
		Slug:          slug,
		Name:          name,
		Icon:          icon,
		Tint:          tint,
		CategoryID:    in.CategoryID,
		Position:      pos,
		Kind:          kind,
		DefaultView:   defView,
		DefaultTTLSec: in.DefaultTTLSec,
		CreatedAt:     now,
	}

	_, err = tx.ExecContext(ctx,
		`INSERT INTO channels (id, slug, name, icon, tint, category_id, position, kind, default_view, default_ttl_sec, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		ch.ID, ch.Slug, ch.Name, ch.Icon, ch.Tint, ch.CategoryID, ch.Position, ch.Kind, ch.DefaultView, ch.DefaultTTLSec, now.Format(time.RFC3339Nano),
	)
	if err != nil {
		if strings.Contains(err.Error(), "UNIQUE") {
			return nil, nil, ErrConflict
		}
		return nil, nil, err
	}
	// Clear any old slug redirect now that a brand-new channel explicitly claims this slug (UUID tombstones persist).
	if err := clearSlugRedirectTx(ctx, tx, ch.Slug); err != nil {
		return nil, nil, err
	}

	ev := &model.Event{
		Type:      "channel.created",
		ChannelID: ch.ID,
		ActorID:   actorID,
		Timestamp: now,
		Payload:   ch,
	}
	if err := d.appendEventTx(ctx, tx, ev); err != nil {
		return nil, nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return ch, ev, nil
}

type ChannelMove struct {
	ChannelID  string  `json:"channel_id"`
	CategoryID *string `json:"category_id"`
	BeforeID   string  `json:"before_id,omitempty"`
}

// ReorderChannels applies a single relative move to the latest order, including
// channels hidden on the requesting device. No anchor means append to the group.
func (d *DB) ReorderChannels(ctx context.Context, move ChannelMove, actorID string) (*model.Event, error) {
	if move.ChannelID == "" || move.BeforeID == move.ChannelID {
		return nil, fmt.Errorf("%w: invalid channel move", ErrInvalidInput)
	}
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var target sql.NullString
	if move.CategoryID != nil {
		if err := tx.QueryRowContext(ctx, "SELECT id FROM categories WHERE id = ?", *move.CategoryID).Scan(&target); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, ErrNotFound
			}
			return nil, err
		}
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT id, category_id, position FROM channels
		WHERE kind <> 'scratchpad' AND slug <> '_' ORDER BY position, created_at, id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	type entry struct {
		id       string
		category sql.NullString
		position int
	}
	var order []entry
	var moved entry
	at := -1
	for rows.Next() {
		var ch entry
		if err := rows.Scan(&ch.id, &ch.category, &ch.position); err != nil {
			return nil, err
		}
		if ch.id == move.ChannelID {
			moved = ch
			continue
		}
		if ch.category == target {
			if move.BeforeID == ch.id {
				at = len(order)
			} else if move.BeforeID == "" {
				at = len(order) + 1
			}
		}
		order = append(order, ch)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if moved.id == "" {
		return nil, ErrNotFound
	}
	if at < 0 {
		if move.BeforeID != "" {
			return nil, fmt.Errorf("%w: target channel is no longer in this group", ErrConflict)
		}
		at = len(order)
	}
	order = slices.Insert(order, at, moved)
	for i, ch := range order {
		category := ch.category
		if i == at {
			category = target
		}
		if ch.position == i+1 && ch.category == category {
			continue
		}
		if _, err := tx.ExecContext(ctx, "UPDATE channels SET position = ?, category_id = ? WHERE id = ?", i+1, category, ch.id); err != nil {
			return nil, err
		}
	}
	ev := &model.Event{
		Type: "channels.reordered", ChannelID: move.ChannelID,
		ActorID: actorID, Timestamp: time.Now().UTC(), Payload: move,
	}
	if err := d.appendEventTx(ctx, tx, ev); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return ev, nil
}

type ChannelViewFiles func() ([]ViewAttachmentInfo, error)

type UpdateChannelInput struct {
	LocalFolder   *storage.ChannelFolder
	Name          *string
	Slug          *string
	Icon          *string
	Tint          *string
	CategoryID    *string
	ClearCategory bool
	Position      *int
	DefaultView   *string
	DefaultTTLSec *int64
	ClearTTL      bool
	// Runs before commit under the writer lock. Only load files for a missing mirror.
	RenameViews func(oldSlug, newSlug string, files ChannelViewFiles) (undo func() error, err error)
}

func (d *DB) UpdateChannel(ctx context.Context, idOrSlug string, in UpdateChannelInput, actorID string) (*model.Channel, *model.Event, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	ch, err := d.getChannelExactQ(ctx, tx, idOrSlug)
	if err != nil {
		return nil, nil, err
	}

	var sets []string
	var args []any
	slug := ch.Slug
	if in.Name != nil || in.Slug != nil {
		var name, requestedSlug string
		if in.Slug != nil {
			requestedSlug = *in.Slug
		}
		if in.Name != nil {
			name = *in.Name
		} else {
			name = strings.TrimPrefix(strings.TrimSpace(requestedSlug), "#")
		}
		name, slug, err = channelIdentity(name, requestedSlug)
		if err != nil {
			return nil, nil, err
		}
		if (ch.Slug == "_" || ch.Kind == "scratchpad") && (name != ch.Name || slug != ch.Slug) {
			return nil, nil, fmt.Errorf("%w: the scratchpad cannot be renamed", ErrInvalidInput)
		}
		sets = append(sets, "name = ?", "slug = ?")
		args = append(args, name, slug)
	}
	if in.Icon != nil {
		icon, err := ValidateSymbolIcon(*in.Icon)
		if err != nil {
			return nil, nil, err
		}
		sets = append(sets, "icon = ?")
		args = append(args, icon)
	}
	if in.Tint != nil {
		tint, err := ValidateRowTint(*in.Tint)
		if err != nil {
			return nil, nil, err
		}
		sets = append(sets, "tint = ?")
		args = append(args, tint)
	}
	if in.ClearCategory {
		sets = append(sets, "category_id = NULL")
	} else if in.CategoryID != nil {
		sets = append(sets, "category_id = ?")
		args = append(args, *in.CategoryID)
	}
	if in.Position != nil {
		sets = append(sets, "position = ?")
		args = append(args, *in.Position)
	}
	if in.DefaultView != nil {
		sets = append(sets, "default_view = ?")
		args = append(args, *in.DefaultView)
	}
	if in.ClearTTL {
		sets = append(sets, "default_ttl_sec = NULL")
	} else if in.DefaultTTLSec != nil {
		sets = append(sets, "default_ttl_sec = ?")
		args = append(args, *in.DefaultTTLSec)
	}
	if in.LocalFolder != nil {
		if ch.Slug == "_" || ch.Kind == "scratchpad" {
			return nil, nil, fmt.Errorf("%w: Scratchpad cannot use a local folder.", ErrInvalidInput)
		}
		if err := setChannelFolder(ctx, tx, ch.ID, *in.LocalFolder); err != nil {
			return nil, nil, err
		}
	}
	if len(sets) != 0 {
		args = append(args, ch.ID)
		if _, err := tx.ExecContext(ctx, `UPDATE channels SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...); err != nil {
			if strings.Contains(err.Error(), "UNIQUE constraint failed: channels.slug") {
				return nil, nil, fmt.Errorf("%w: channel #%s already exists", ErrConflict, slug)
			}
			return nil, nil, err
		}
	} else if in.LocalFolder == nil {
		return ch, nil, nil
	}

	updated, err := d.getChannelExactQ(ctx, tx, ch.ID)
	if err != nil {
		return nil, nil, err
	}
	if updated.Slug != ch.Slug {
		updated.OldSlug = ch.Slug
		if err := clearSlugRedirectTx(ctx, tx, updated.Slug); err != nil {
			return nil, nil, err
		}
		if err := renameChannelReferences(ctx, tx, ch.Slug, updated.Slug); err != nil {
			return nil, nil, err
		}
	}
	ev := &model.Event{
		Type:      "channel.updated",
		ChannelID: ch.ID,
		ActorID:   actorID,
		Timestamp: time.Now().UTC(),
		Payload:   updated,
	}
	if err := d.appendEventTx(ctx, tx, ev); err != nil {
		return nil, nil, err
	}
	var undo func() error
	if updated.Slug != ch.Slug && in.RenameViews != nil {
		undo, err = in.RenameViews(ch.Slug, updated.Slug, func() ([]ViewAttachmentInfo, error) {
			return listAttachmentsForViews(ctx, tx, ch.ID)
		})
		if err != nil {
			return nil, nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		if undo != nil {
			err = errors.Join(err, undo())
		}
		return nil, nil, err
	}
	return updated, ev, nil
}

// SQLite cascades through the full conversation. Indexes, watch records and
// offline clients also need each affected item ID before those rows disappear.
func recordCascadeTx(ctx context.Context, tx *sql.Tx, filter, id, actorID string) error {
	res, err := tx.ExecContext(ctx, `
		INSERT INTO events (seq, type, channel_id, thread_id, item_id, actor_id, payload_json, created_at)
		SELECT (SELECT value FROM meta WHERE key='seq') + ROW_NUMBER() OVER (ORDER BY i.seq, i.id),
			'item.deleted', i.channel_id, i.thread_id, i.id, ?, json_object('item_id', i.id, 'channel_id', i.channel_id), ?
		FROM items i WHERE i.deleted_at IS NULL AND `+filter, actorID, time.Now().UTC().Format(time.RFC3339Nano), id)
	if err != nil {
		return err
	}
	count, err := res.RowsAffected()
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE meta SET value = value + ? WHERE key='seq'", count); err != nil {
		return err
	}
	for _, table := range []string{"items_fts", "watched_files"} {
		if _, err := tx.ExecContext(ctx, "DELETE FROM "+table+" WHERE item_id IN (SELECT i.id FROM items i WHERE "+filter+")", id); err != nil {
			return err
		}
	}
	return nil
}

func (d *DB) DeleteChannel(ctx context.Context, idOrSlug string, actorID string) (*model.Event, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	ch, err := d.getChannelExactQ(ctx, tx, idOrSlug)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE api_tokens SET scopes_json = (
			SELECT json_group_array(value) FROM json_each(scopes_json)
			WHERE value NOT IN (?1, ?2, ?3)
		) WHERE EXISTS (SELECT 1 FROM json_each(scopes_json) WHERE value IN (?1, ?2, ?3))`,
		"items:write:"+ch.Slug, "items:read:"+ch.Slug, "channels:read:"+ch.Slug); err != nil {
		return nil, err
	}

	if err := recordCascadeTx(ctx, tx, "i.channel_id = ?", ch.ID, actorID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM channels WHERE id = ?`, ch.ID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, pruneOfflinePins); err != nil {
		return nil, err
	}

	ev := &model.Event{
		Type:      "channel.deleted",
		ChannelID: ch.ID,
		ActorID:   actorID,
		Timestamp: time.Now().UTC(),
		Payload:   map[string]string{"id": ch.ID, "slug": ch.Slug},
	}
	if err := d.appendEventTx(ctx, tx, ev); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return ev, nil
}

// --- Threads ---

func (d *DB) ListThreads(ctx context.Context, channelID string, includeArchived bool) ([]model.Thread, error) {
	q := `
		SELECT t.id, t.channel_id, t.parent_item_id, t.title, t.icon, t.archived, t.created_at, t.last_activity_at,
		       (SELECT COUNT(*) FROM items i WHERE i.thread_id = t.id AND i.deleted_at IS NULL) AS item_count
		FROM threads t
		WHERE t.channel_id = ?`
	if !includeArchived {
		q += ` AND t.archived = 0`
	}
	q += ` ORDER BY t.last_activity_at DESC`

	rows, err := d.sql.QueryContext(ctx, q, channelID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.Thread, 0)
	for rows.Next() {
		var th model.Thread
		var parentID sql.NullString
		var archived int
		var createdAt, lastAct string
		if err := rows.Scan(&th.ID, &th.ChannelID, &parentID, &th.Title, &th.Icon, &archived, &createdAt, &lastAct, &th.ItemCount); err != nil {
			return nil, err
		}
		if parentID.Valid {
			v := parentID.String
			th.ParentItemID = &v
		}
		th.Archived = archived != 0
		th.CreatedAt = parseTime(createdAt)
		th.LastActivityAt = parseTime(lastAct)
		out = append(out, th)
	}
	return out, rows.Err()
}

func (d *DB) GetThread(ctx context.Context, id string) (*model.Thread, error) {
	var th model.Thread
	var parentID sql.NullString
	var archived int
	var createdAt, lastAct string
	err := d.sql.QueryRowContext(ctx, `
		SELECT t.id, t.channel_id, t.parent_item_id, t.title, t.icon, t.archived, t.created_at, t.last_activity_at,
		       (SELECT COUNT(*) FROM items i WHERE i.thread_id = t.id AND i.deleted_at IS NULL) AS item_count
		FROM threads t WHERE t.id = ?
	`, id).Scan(&th.ID, &th.ChannelID, &parentID, &th.Title, &th.Icon, &archived, &createdAt, &lastAct, &th.ItemCount)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if parentID.Valid {
		v := parentID.String
		th.ParentItemID = &v
	}
	th.Archived = archived != 0
	th.CreatedAt = parseTime(createdAt)
	th.LastActivityAt = parseTime(lastAct)
	return &th, nil
}

func (d *DB) CreateThread(ctx context.Context, channelID string, parentItemID *string, title, icon, actorID string) (*model.Thread, *model.Event, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	resolvedID, resolvedSlug, _, _, err := resolveChannelByIDQ(ctx, tx, channelID)
	if err != nil {
		return nil, nil, err
	}
	channelID = resolvedID
	if tokID := tokenIDFromContext(ctx); tokID != "" {
		scopes, err := tokenScopesForTx(ctx, tx, tokID, nil)
		if err != nil {
			return nil, nil, err
		}
		if err := checkItemWrite(scopes, resolvedSlug); err != nil {
			return nil, nil, err
		}
	}

	// If parentItemID is provided and a reply thread already exists for it, return existing
	if parentItemID != nil && *parentItemID != "" {
		var sameChannel bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM items WHERE id = ? AND channel_id = ? AND deleted_at IS NULL)`, *parentItemID, channelID).Scan(&sameChannel); err != nil {
			return nil, nil, err
		}
		if !sameChannel {
			return nil, nil, fmt.Errorf("%w: reply parent must belong to this channel", ErrInvalidInput)
		}
		var existingID string
		err := tx.QueryRowContext(ctx, `SELECT id FROM threads WHERE parent_item_id = ?`, *parentItemID).Scan(&existingID)
		if err == nil {
			tx.Rollback()
			th, err := d.GetThread(ctx, existingID)
			return th, nil, err
		}
	}

	now := time.Now().UTC()
	th := &model.Thread{
		ID:             d.NewID(),
		ChannelID:      channelID,
		ParentItemID:   parentItemID,
		Title:          strings.TrimSpace(title),
		Icon:           icon,
		CreatedAt:      now,
		LastActivityAt: now,
	}
	if th.Title == "" {
		th.Title = "Thread"
	}

	_, err = tx.ExecContext(ctx,
		`INSERT INTO threads (id, channel_id, parent_item_id, title, icon, archived, created_at, last_activity_at)
		 VALUES (?, ?, ?, ?, ?, 0, ?, ?)`,
		th.ID, th.ChannelID, th.ParentItemID, th.Title, th.Icon, now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano),
	)
	if err != nil {
		return nil, nil, err
	}

	ev := &model.Event{
		Type:      "thread.created",
		ChannelID: th.ChannelID,
		ThreadID:  &th.ID,
		ActorID:   actorID,
		Timestamp: now,
		Payload:   th,
	}
	if err := d.appendEventTx(ctx, tx, ev); err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return th, ev, nil
}

func (d *DB) DeleteThread(ctx context.Context, id string, actorID string) (*model.Event, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	th, err := d.GetThread(ctx, id)
	if err != nil {
		return nil, err
	}

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if err := recordCascadeTx(ctx, tx, threadItemsFilter, th.ID, actorID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM threads WHERE id = ?`, th.ID); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, pruneOfflinePins); err != nil {
		return nil, err
	}
	ev := &model.Event{
		Type:      "thread.deleted",
		ChannelID: th.ChannelID,
		ThreadID:  &th.ID,
		ActorID:   actorID,
		Timestamp: time.Now().UTC(),
		Payload:   map[string]string{"id": th.ID, "channel_id": th.ChannelID},
	}
	if err := d.appendEventTx(ctx, tx, ev); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return ev, nil
}

// --- Items ---

type CreateAttachmentInput struct {
	UploadFolder   *storage.ChannelFolder
	StagedFile     *storage.StagedFolderFile
	UploadID       string
	Kind           string
	StorageMode    string
	StorageBackend string
	BlobHash       string
	LinkedPath     string
	Filename       string
	MimeType       string
	SizeBytes      int64
	Width          *int
	Height         *int
	DurationMs     *int64
	SampleRate     *int
	BitDepth       *int
	AudioChannels  *int
	ThumbPath      string
	SpritePath     string
	SpriteFrames   *int
	Waveform       []float32
	ExtractedText  string
	TranscriptCues []model.TranscriptCue
	Metadata       map[string]any
}

func (att CreateAttachmentInput) metadataJSON() string {
	if len(att.Metadata) == 0 {
		return "{}"
	}
	b, err := json.Marshal(att.Metadata)
	if err != nil {
		return "{}"
	}
	return string(b)
}

func encodeCues(cues []model.TranscriptCue) string {
	if len(cues) == 0 {
		return ""
	}
	b, _ := json.Marshal(cues)
	return string(b)
}

type CreateItemInput struct {
	FolderImport bool
	CaptureID    string
	TokenID      string
	Scopes       []string
	ChannelID    string
	ThreadID     *string
	AuthorKind   string
	AuthorName   string
	ActorID      string
	SourceDevice string
	Body         string
	Pinned       bool
	ExpiresAt    *time.Time
	Metadata     map[string]any
	Tags         []string
	Attachments  []CreateAttachmentInput
	ArchivedLink *model.LinkEmbed
	RefItemIDs   []string
	RefRelation  string

	UploadRequestDigest []byte
	preparedDigest      []byte
}

// A retry can have different upload session IDs for the same ordered file contents.
func (in CreateItemInput) captureDigest() ([]byte, error) {
	files := make([][3]string, len(in.Attachments))
	for i, a := range in.Attachments {
		files[i] = [3]string{a.Filename, a.BlobHash, a.LinkedPath}
	}
	raw, err := json.Marshal([]any{in.ChannelID, in.ThreadID, in.Body, files, in.Pinned, in.Metadata, in.Tags, in.RefItemIDs, in.RefRelation})
	if err != nil {
		return nil, err
	}
	digest := sha256.Sum256(raw)
	return digest[:], nil
}

// PrepareCapture lets a renderer check for a retry before doing expensive work.
// The receipt describes the request, independent of the encoded bytes or clamped times.
func (d *DB) PrepareCapture(ctx context.Context, in *CreateItemInput) (*model.Item, error) {
	if in.CaptureID == "" {
		return nil, nil
	}
	digest, err := in.captureDigest()
	if err != nil {
		return nil, err
	}
	in.preparedDigest = digest
	return d.lookupCapture(ctx, d.sql, *in, digest)
}

// HasCaptureReceipt reports whether a receipt already exists for (actorID, captureID),
// including receipts whose saved item was subsequently deleted or permanently purged.
func (d *DB) HasCaptureReceipt(ctx context.Context, actorID, captureID string) (bool, error) {
	if captureID == "" {
		return false, nil
	}
	var exists bool
	err := d.sql.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM capture_receipts WHERE actor_id=? AND capture_id=?)`,
		actorID, captureID).Scan(&exists)
	return exists, err
}

func (in CreateItemInput) rememberUploadRequest(ctx context.Context, tx *sql.Tx) error {
	if len(in.UploadRequestDigest) == 0 {
		return nil
	}
	_, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO capture_upload_receipts(actor_id,capture_id,request_digest)
		VALUES(?,?,?)`, in.ActorID, in.CaptureID, in.UploadRequestDigest)
	return err
}

// RetryConsumedUploads recognizes an exact request after purge removed its upload
// sessions. Only the receipt is reusable, never the missing files.
func (d *DB) RetryConsumedUploads(ctx context.Context, in CreateItemInput) (*model.Item, error) {
	var saved []byte
	var matched bool
	err := d.sql.QueryRowContext(ctx, `SELECT c.digest, EXISTS (
		SELECT 1 FROM capture_upload_receipts u
		WHERE u.actor_id=c.actor_id AND u.capture_id=c.capture_id AND u.request_digest=?
	) FROM capture_receipts c WHERE c.actor_id=? AND c.capture_id=?`,
		in.UploadRequestDigest, in.ActorID, in.CaptureID).Scan(&saved, &matched)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !matched {
		return nil, fmt.Errorf("%w: capture already saved with different content", ErrConflict)
	}
	return d.lookupCapture(ctx, d.sql, in, saved)
}

func (d *DB) captureDigestMatches(ctx context.Context, q sqlQueryer, in CreateItemInput, digest, saved []byte, liveChannelID string) bool {
	if bytes.Equal(digest, saved) {
		return true
	}
	// A retry can arrive after the item's channel merged (using either the old or new channel ID),
	// but only when the incoming target channel resolves to the saved item's channel (or was merged into it).
	resolvedInID, _, _, _, rErr := resolveChannelByIDQ(ctx, q, in.ChannelID)
	if rErr != nil {
		return false
	}
	if liveChannelID != "" && resolvedInID != liveChannelID {
		return false
	}
	checkWithChannel := func(chID string) bool {
		alt := in
		alt.ChannelID = chID
		altDigest, dErr := alt.captureDigest()
		return dErr == nil && bytes.Equal(altDigest, saved)
	}
	if resolvedInID != in.ChannelID && checkWithChannel(resolvedInID) {
		return true
	}
	rows, qErr := q.QueryContext(ctx, `SELECT source_key FROM channel_redirects WHERE source_kind = 'id' AND target_channel_id = ?`, resolvedInID)
	if qErr != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var srcID string
		if rows.Scan(&srcID) == nil && checkWithChannel(srcID) {
			return true
		}
	}
	return false
}

func (d *DB) lookupCapture(ctx context.Context, q sqlQueryer, in CreateItemInput, digest []byte) (*model.Item, error) {
	var previous sql.NullString
	var saved []byte
	err := q.QueryRowContext(ctx, `SELECT item_id, digest FROM capture_receipts WHERE actor_id=? AND capture_id=?`,
		in.ActorID, in.CaptureID).Scan(&previous, &saved)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if !previous.Valid || previous.String == "" {
		if !d.captureDigestMatches(ctx, q, in, digest, saved, "") {
			return nil, fmt.Errorf("%w: capture already saved with different content", ErrConflict)
		}
		return nil, ErrCaptureDeleted
	}
	it, err := d.getItemQ(ctx, q, previous.String)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			if !d.captureDigestMatches(ctx, q, in, digest, saved, "") {
				return nil, fmt.Errorf("%w: capture already saved with different content", ErrConflict)
			}
			return nil, ErrCaptureDeleted
		}
		return nil, err
	}
	if !d.captureDigestMatches(ctx, q, in, digest, saved, it.ChannelID) {
		return nil, fmt.Errorf("%w: capture already saved with different content", ErrConflict)
	}
	scopes, err := tokenScopesForTx(ctx, q, in.TokenID, in.Scopes)
	if err != nil {
		return nil, err
	}
	if err := checkItemWrite(scopes, it.ChannelSlug); err != nil {
		return nil, err
	}
	return it, nil
}

func (d *DB) CreateItem(ctx context.Context, in CreateItemInput) (*model.Item, *model.Event, error) {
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

	targetChannelID := in.ChannelID
	if in.ArchivedLink != nil && in.ThreadID != nil {
		// A move or deletion can arrive between two pages of a channel import.
		err = tx.QueryRowContext(ctx, `
			SELECT i.channel_id FROM items i JOIN threads t ON t.parent_item_id = i.id
			WHERE t.id = ? AND i.id = ? AND i.deleted_at IS NULL
		`, *in.ThreadID, in.Metadata["arena_parent_id"]).Scan(&targetChannelID)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, nil, ErrNotFound
		}
		if err != nil {
			return nil, nil, err
		}
	}
	targetChannelID, chSlug, defaultTTL, _, err := resolveChannelByIDQ(ctx, tx, targetChannelID)
	if err != nil {
		return nil, nil, err
	}
	scopes, err := tokenScopesForTx(ctx, tx, in.TokenID, in.Scopes)
	if err != nil {
		return nil, nil, err
	}
	in.Scopes = scopes

	if err := checkItemWrite(scopes, chSlug); err != nil {
		return nil, nil, err
	}
	digest := in.preparedDigest
	if in.CaptureID != "" {
		if len(in.CaptureID) > 128 {
			return nil, nil, ErrInvalidInput
		}
		if digest == nil {
			digest, err = in.captureDigest()
			if err != nil {
				return nil, nil, err
			}
		}
		if it, err := d.lookupCapture(ctx, tx, in, digest); err != nil || it != nil {
			return it, nil, err
		}
	}
	if in.ThreadID != nil {
		if err := validateItemThread(ctx, tx, targetChannelID, *in.ThreadID, ""); err != nil {
			return nil, nil, err
		}
	}
	extractedURLs := ExtractURLs(in.Body)
	if in.ArchivedLink != nil || (in.RefRelation == "derived" && in.Metadata["derived_kind"] == "article_quote") {
		extractedURLs = nil
	}
	originalSlug, originalTTL := chSlug, defaultTTL
	var ruleTags []string
	var ruleName string
	if in.FolderImport {
		if targetChannelID != in.ChannelID || len(in.Attachments) != 1 || in.Attachments[0].LinkedPath == "" {
			return nil, nil, ErrInvalidInput
		}
		if scopes != nil && !TokenHasScope(scopes, "*") {
			return nil, nil, ErrForbidden
		}
		if exists, err := hasLinkedPath(ctx, tx, targetChannelID, in.Attachments[0].LinkedPath); err != nil {
			return nil, nil, err
		} else if exists {
			return nil, nil, ErrAlreadyLinked
		}
	} else {
		var routedSlug string
		routedSlug, ruleTags, ruleName = d.evaluateRoutingRulesTx(ctx, tx, chSlug, in, extractedURLs)
		if target := routedChannelID(ctx, tx, targetChannelID, chSlug, routedSlug, in.ThreadID); target != targetChannelID {
			targetChannelID, chSlug, defaultTTL, _, err = resolveChannelByIDQ(ctx, tx, target)
			if err != nil {
				return nil, nil, err
			}
			if err := checkItemWrite(scopes, chSlug); err != nil {
				return nil, nil, err
			}
		}
	}

	now := time.Now().UTC()
	seq, err := d.nextSeqTx(ctx, tx)
	if err != nil {
		return nil, nil, err
	}

	authorKind := in.AuthorKind
	if authorKind == "" {
		authorKind = "user"
	}
	authorName := in.AuthorName
	if authorName == "" {
		authorName = "me"
	}

	expiresAt := in.ExpiresAt
	if expiresAt == nil && !in.Pinned && defaultTTL.Valid && defaultTTL.Int64 > 0 {
		t := now.Add(time.Duration(defaultTTL.Int64) * time.Second)
		expiresAt = &t
	}

	metaBytes := []byte("{}")
	if len(in.Metadata) > 0 {
		if b, err := json.Marshal(in.Metadata); err == nil {
			metaBytes = b
		}
	}

	pinnedInt := 0
	var pinnedAt any
	pinnedBy := ""
	if in.Pinned {
		pinnedInt = 1
		pinnedAt = formatSortableTime(now)
		pinnedBy = in.ActorID
	}

	itemID := d.NewID()
	_, err = tx.ExecContext(ctx, `
		INSERT INTO items (id, seq, channel_id, thread_id, author_kind, author_name, actor_id, source_device,
		                   body, pinned, pinned_at, pinned_by, expires_at, metadata_json, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, itemID, seq, targetChannelID, in.ThreadID, authorKind, authorName, in.ActorID, in.SourceDevice,
		in.Body, pinnedInt, pinnedAt, pinnedBy, formatTimePtr(expiresAt), string(metaBytes),
		now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err != nil {
		return nil, nil, err
	}

	if in.CaptureID != "" {
		if _, err := tx.ExecContext(ctx, `INSERT INTO capture_receipts(actor_id,capture_id,item_id,digest) VALUES(?,?,?,?)`,
			in.ActorID, in.CaptureID, itemID, digest); err != nil {
			return nil, nil, err
		}
		if err := in.rememberUploadRequest(ctx, tx); err != nil {
			return nil, nil, err
		}
	}

	if in.ThreadID != nil && *in.ThreadID != "" {
		_, _ = tx.ExecContext(ctx, `UPDATE threads SET last_activity_at = ? WHERE id = ?`, now.Format(time.RFC3339Nano), *in.ThreadID)
	}

	// Insert attachments
	for _, att := range in.Attachments {
		if err := att.finishUpload(ctx, tx, targetChannelID); err != nil {
			return nil, nil, err
		}
		attID := d.NewID()
		mode := att.StorageMode
		if mode == "" {
			mode = "managed"
		}
		backend := att.StorageBackend
		if backend == "" {
			backend = "local"
		}
		mimeType := att.MimeType
		if mimeType == "" {
			mimeType = "application/octet-stream"
		}
		wfJSON := ""
		if len(att.Waveform) > 0 {
			if b, err := json.Marshal(att.Waveform); err == nil {
				wfJSON = string(b)
			}
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO attachments (id, item_id, kind, storage_mode, storage_backend, blob_hash, linked_path,
			                         filename, mime_type, size_bytes, width, height, duration_ms, sample_rate,
			                         bit_depth, audio_channels, thumb_path, sprite_path, sprite_frames,
			                         waveform_json, extracted_text, transcript_cues_json, metadata_json, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, attID, itemID, att.Kind, mode, backend, att.BlobHash, att.LinkedPath,
			att.Filename, mimeType, att.SizeBytes, att.Width, att.Height, att.DurationMs, att.SampleRate,
			att.BitDepth, att.AudioChannels, att.ThumbPath, att.SpritePath, att.SpriteFrames,
			wfJSON, att.ExtractedText, encodeCues(att.TranscriptCues), att.metadataJSON(), now.Format(time.RFC3339Nano))
		if err != nil {
			return nil, nil, err
		}
	}

	if l := in.ArchivedLink; l != nil {
		_, err := tx.ExecContext(ctx, `
			INSERT INTO link_embeds (id, item_id, url, canonical_url, domain, title, description, article_markdown, article_text, status, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 'ready', ?)
		`, d.NewID(), itemID, l.URL, l.CanonicalURL, l.Domain, l.Title, l.Description, l.ArticleMarkdown, l.ArticleText, now.Format(time.RFC3339Nano))
		if err != nil {
			return nil, nil, err
		}
	}
	for _, rawURL := range extractedURLs {
		if err := d.insertBodyLinkTx(ctx, tx, itemID, rawURL, now); err != nil {
			return nil, nil, err
		}
	}

	tagSet := make(map[string]string)
	for _, t := range ParseInlineTags(in.Body) {
		tagSet[t] = "inline"
	}
	for _, t := range ruleTags {
		cleaned := normalizeTag(t)
		if cleaned != "" && tagSet[cleaned] == "" {
			tagSet[cleaned] = "rule"
		}
	}
	for _, t := range in.Tags {
		cleaned := normalizeTag(t)
		if cleaned != "" {
			tagSet[cleaned] = "manual"
		}
	}
	addedTags := []string{}
	for name, source := range tagSet {
		if source == "rule" {
			addedTags = append(addedTags, name)
		}
		if err := d.attachTagTx(ctx, tx, itemID, name, source, now); err != nil {
			return nil, nil, err
		}
	}

	if len(in.RefItemIDs) > 0 || in.Metadata["kind"] == "shelf_collection" {
		refs, _ := json.Marshal(in.RefItemIDs)
		if in.Metadata["kind"] == "shelf_collection" {
			if len(in.RefItemIDs) == 0 {
				return nil, nil, fmt.Errorf("%w: empty shelf", ErrInvalidInput)
			}
			if err := validateShelfTargets(ctx, tx, string(refs), metaBytes); err != nil {
				return nil, nil, err
			}
		}
		rel := in.RefRelation
		if rel == "" {
			rel = "embed"
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT OR IGNORE INTO item_refs (source_item_id, target_item_id, relation, position)
			SELECT ?1, trim(value), ?2, key FROM json_each(?3) WHERE trim(value) NOT IN ('', ?1)
		`, itemID, rel, string(refs)); err != nil {
			return nil, nil, err
		}
	}

	if err := d.insertItemFTSTx(ctx, tx, itemID); err != nil {
		return nil, nil, err
	}

	item, err := d.getItemQ(ctx, tx, itemID)
	if err != nil {
		return nil, nil, err
	}

	ev := &model.Event{
		Seq:       seq,
		Type:      "item.created",
		ChannelID: targetChannelID,
		ThreadID:  in.ThreadID,
		ItemID:    itemID,
		ActorID:   in.ActorID,
		Timestamp: now,
		Payload:   item,
	}
	if err := d.appendEventTx(ctx, tx, ev); err != nil {
		return nil, nil, err
	}

	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	if len(addedTags) > 0 || originalSlug != chSlug {
		slices.Sort(addedTags)
		originalExpiry := in.ExpiresAt
		if originalExpiry == nil && !in.Pinned && originalTTL.Valid && originalTTL.Int64 > 0 {
			t := now.Add(time.Duration(originalTTL.Int64) * time.Second)
			originalExpiry = &t
		}
		result := *item
		result.RoutingApplied = &model.RoutingApplied{RuleName: ruleName, OriginalChannelSlug: originalSlug, OriginalChannelID: in.ChannelID, OriginalExpiresAt: originalExpiry, AddedTags: addedTags}
		return &result, ev, nil
	}
	return item, ev, nil
}

func validateShelfTargets(ctx context.Context, tx *sql.Tx, ids string, metadata []byte) error {
	var shelf struct {
		Entries []struct {
			ItemID string `json:"item_id"`
			FileID string `json:"attachment_id"`
		} `json:"shelf_entries"`
	}
	if err := json.Unmarshal(metadata, &shelf); err != nil || (shelf.Entries != nil && len(shelf.Entries) == 0) {
		return fmt.Errorf("%w: empty or invalid shelf", ErrInvalidInput)
	}
	var missingPost, missingFile bool
	err := tx.QueryRowContext(ctx, `
		WITH refs AS (SELECT value AS id FROM json_each(?1)),
		entries AS (SELECT json_extract(value,'$.item_id') AS item_id, json_extract(value,'$.attachment_id') AS file_id
			FROM json_each(?2,'$.shelf_entries'))
		SELECT EXISTS(SELECT 1 FROM refs LEFT JOIN items i ON i.id=refs.id AND i.deleted_at IS NULL WHERE i.id IS NULL),
			EXISTS(SELECT 1 FROM entries e LEFT JOIN refs ON refs.id=e.item_id
				LEFT JOIN attachments a ON a.id=e.file_id AND a.item_id=e.item_id AND a.deleted_at IS NULL
				WHERE refs.id IS NULL OR (e.file_id!='' AND a.id IS NULL))
	`, ids, string(metadata)).Scan(&missingPost, &missingFile)
	if err != nil {
		return err
	}
	if missingPost || missingFile {
		return fmt.Errorf("%w: a shelf item or file is no longer available", ErrInvalidInput)
	}
	return nil
}

func (d *DB) insertBodyLinkTx(ctx context.Context, tx *sql.Tx, id, rawURL string, now time.Time) error {
	domain := ""
	if u, err := url.Parse(rawURL); err == nil {
		domain = strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO link_embeds (id, item_id, url, domain, status, created_at)
		VALUES (?, ?, ?, ?, 'pending', ?)
	`, d.NewID(), id, rawURL, domain, now.Format(time.RFC3339Nano))
	return err
}

func (d *DB) editBodyTx(ctx context.Context, tx *sql.Tx, id, body string, expected *string, now time.Time) error {
	var previous string
	var quote bool
	if err := tx.QueryRowContext(ctx, `SELECT body, COALESCE(json_extract(metadata_json, '$.derived_kind') = 'article_quote', 0)
		FROM items WHERE id = ?`, id).Scan(&previous, &quote); err != nil {
		return err
	}
	if expected != nil && previous != *expected {
		return fmt.Errorf("%w: note changed since editing started", ErrConflict)
	}
	// Apply only the delta so dismissed tags and retained Reader archives stay intact.
	oldTags, tags := ParseInlineTags(previous), ParseInlineTags(body)
	for _, tag := range oldTags {
		if !slices.Contains(tags, tag) {
			if _, err := tx.ExecContext(ctx, `DELETE FROM item_tags WHERE item_id = ? AND source = 'inline'
				AND tag_id = (SELECT id FROM tags WHERE name = ?)`, id, tag); err != nil {
				return err
			}
		}
	}
	for _, tag := range tags {
		if !slices.Contains(oldTags, tag) {
			if err := d.attachTagTx(ctx, tx, id, tag, "inline", now); err != nil {
				return err
			}
		}
	}
	if quote {
		return nil
	}
	oldLinks, links := ExtractURLs(previous), ExtractURLs(body)
	for _, link := range oldLinks {
		if !slices.Contains(links, link) {
			if _, err := tx.ExecContext(ctx, "DELETE FROM link_embeds WHERE item_id = ? AND url = ?", id, link); err != nil {
				return err
			}
		}
	}
	for _, link := range links {
		if !slices.Contains(oldLinks, link) {
			if err := d.insertBodyLinkTx(ctx, tx, id, link, now); err != nil {
				return err
			}
		}
	}
	return nil
}

func normalizeTag(raw string) string {
	return strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "#"))
}

func (d *DB) tagIDTx(ctx context.Context, tx *sql.Tx, tagName string, now time.Time) (string, error) {
	var tagID string
	err := tx.QueryRowContext(ctx, `SELECT id FROM tags WHERE name = ? COLLATE NOCASE`, tagName).Scan(&tagID)
	if errors.Is(err, sql.ErrNoRows) {
		tagID = d.NewID()
		_, err = tx.ExecContext(ctx, `INSERT INTO tags (id, name, created_at) VALUES (?, ?, ?)`,
			tagID, tagName, now.Format(time.RFC3339Nano))
	}
	return tagID, err
}

func (d *DB) attachTagTx(ctx context.Context, tx *sql.Tx, itemID, tagName, source string, now time.Time) error {
	tagID, err := d.tagIDTx(ctx, tx, tagName, now)
	if err != nil {
		return err
	}
	// A file may have been tagged while the auto-tagger was computing suggestions.
	_, err = tx.ExecContext(ctx, `INSERT OR IGNORE INTO item_tags (item_id, tag_id, source)
		SELECT ?1, ?2, ?3 WHERE ?3 != 'auto' OR NOT EXISTS (
			SELECT 1 FROM attachments a JOIN attachment_tags at ON at.attachment_id = a.id
			WHERE a.item_id = ?1 AND a.deleted_at IS NULL AND at.tag_id = ?2
		)`, itemID, tagID, source)
	return err
}

const itemSelectColumns = `
		i.id, i.seq, i.channel_id, c.slug, i.thread_id, i.author_kind, i.author_name,
		i.actor_id, i.source_device, i.body, i.pinned, i.pinned_at, i.pinned_by, i.expires_at,
		i.metadata_json, i.created_at, i.updated_at, i.deleted_at`

func (d *DB) GetItem(ctx context.Context, id string) (*model.Item, error) {
	return d.getItemQ(ctx, d.sql, id)
}

func (d *DB) ItemLocation(ctx context.Context, id string) (channelID string, threadID *string, err error) {
	err = d.sql.QueryRowContext(ctx, `SELECT channel_id, thread_id FROM items WHERE id=? AND deleted_at IS NULL`, id).Scan(&channelID, &threadID)
	if errors.Is(err, sql.ErrNoRows) {
		err = ErrNotFound
	}
	return
}

func (d *DB) getItemQ(ctx context.Context, q sqlQueryer, id string) (*model.Item, error) {
	items, err := d.queryAndHydrateItemsQ(ctx, q, `
		SELECT `+itemSelectColumns+`
		FROM items i
		JOIN channels c ON c.id = i.channel_id
		WHERE i.id = ? AND i.deleted_at IS NULL
	`, []any{id}, 1, true)
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, ErrNotFound
	}
	return &items[0], nil
}

// WorkspaceItems resolves all targets in one snapshot, without expanding references
// to posts outside the requested set. IDs must be distinct.
func (d *DB) WorkspaceItems(ctx context.Context, ids, channels []string) ([]model.Item, error) {
	filter, args, err := itemIDFilter(ids)
	if err != nil {
		return nil, err
	}
	query := `SELECT ` + itemSelectColumns + ` FROM items i JOIN channels c ON i.channel_id=c.id
		WHERE i.deleted_at IS NULL AND i.id IN ` + filter
	if channels != nil {
		allowed, values, err := itemIDFilter(channels)
		if err != nil {
			return nil, err
		}
		query += " AND c.slug IN " + allowed
		args = append(args, values...)
	}
	tx, err := d.sql.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	items, err := d.queryAndHydrateItemsQ(ctx, tx, query, args, len(ids), false)
	if err != nil {
		return nil, err
	}
	if len(items) != len(ids) {
		if channels != nil {
			return nil, ErrForbidden
		}
		return nil, ErrNotFound
	}
	return items, nil
}

type ListItemsFilter struct {
	ChannelID   string
	ThreadID    *string
	ArenaSlug   string
	RepliesOnly bool
	TopLevel    bool   // when ChannelID != "" and ThreadID == nil, only return thread_id IS NULL
	DeviceName  string // current device for the recent lens
	DeviceID    string
	Lens        string // "", "recent", "everything", "media", "image", "video", "audio", "link", "file", "pinned", "tab_dump"
	Type        string // optional type filter ("image", "video", "audio", "link", "file", "text", "tab_dump", ...)
	Tag         string
	Ext         string // optional attachment extension filter (e.g. "xrns", "wav")
	After       *time.Time
	Before      *time.Time
	BeforeID    string
	AfterID     string
	AroundID    string
	Limit       int
}

const tabDumpCondition = `CASE WHEN json_valid(i.metadata_json) THEN json_extract(i.metadata_json, '$.kind') END = 'tab_dump'`

func appendItemTypeFilter(kind string, where *[]string) {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "", "everything", "all":
	case "media":
		*where = append(*where, `EXISTS (SELECT 1 FROM attachments a WHERE a.item_id = i.id AND a.deleted_at IS NULL AND a.kind IN ('image','video'))`)
	case "image":
		*where = append(*where, `EXISTS (SELECT 1 FROM attachments a WHERE a.item_id = i.id AND a.deleted_at IS NULL AND a.kind = 'image')`)
	case "video":
		*where = append(*where, `EXISTS (SELECT 1 FROM attachments a WHERE a.item_id = i.id AND a.deleted_at IS NULL AND a.kind = 'video')`)
	case "audio":
		*where = append(*where, `EXISTS (SELECT 1 FROM attachments a WHERE a.item_id = i.id AND a.deleted_at IS NULL AND a.kind = 'audio')`)
	case "files":
		*where = append(*where, `EXISTS (SELECT 1 FROM attachments a WHERE a.item_id = i.id AND a.deleted_at IS NULL)`)
	case "file", "document":
		*where = append(*where, `EXISTS (SELECT 1 FROM attachments a WHERE a.item_id = i.id AND a.deleted_at IS NULL AND a.kind IN ('document','file'))`)
	case "link":
		*where = append(*where, `EXISTS (SELECT 1 FROM link_embeds l WHERE l.item_id = i.id)`)
	case "text", "note":
		*where = append(*where, `(i.body != '' AND NOT EXISTS (SELECT 1 FROM attachments a WHERE a.item_id = i.id AND a.deleted_at IS NULL))`)
	case "pinned":
		*where = append(*where, `i.pinned = 1`)
	case "tab_dump", "tabdump", "tab-dump", "dump", "dumps", "tab_dumps":
		*where = append(*where, tabDumpCondition)
	}
}

func itemListConditions(f ListItemsFilter) (string, []any) {
	var where []string
	var args []any
	where = append(where, "i.deleted_at IS NULL")

	inThread := f.ThreadID != nil && *f.ThreadID != ""
	if f.ChannelID == "" && !inThread && (f.Lens == "" || f.Lens == "everything" || f.Lens == "recent") && f.Type == "" {
		where = append(where, "(i.thread_id IS NULL OR i.actor_id <> 'system:arena')")
	}
	if f.ChannelID != "" {
		where = append(where, "i.channel_id = ?")
		args = append(args, f.ChannelID)
	}
	if inThread {
		where = append(where, "i.thread_id = ?")
		args = append(args, *f.ThreadID)
		if f.RepliesOnly {
			where = append(where, "i.actor_id <> 'system:arena'")
		} else if f.ArenaSlug != "" {
			where = append(where, "i.actor_id = 'system:arena' AND json_extract(i.metadata_json, '$.arena_channel_slug') = ?")
			args = append(args, f.ArenaSlug)
		}
	} else if f.ChannelID != "" && f.TopLevel {
		where = append(where, "i.thread_id IS NULL")
	}

	if f.Lens == "recent" {
		where = append(where, "trim(i.source_device) <> ''", "lower(trim(i.source_device)) <> lower(?)")
		args = append(args, f.DeviceName)
		if f.DeviceID != "" {
			where = append(where, "i.actor_id <> ?")
			args = append(args, "device:"+f.DeviceID)
		}
	}
	if f.Lens == "files" && (f.Type == "document" || f.Type == "other") {
		kind := f.Type
		if kind == "other" {
			kind = "file"
		}
		where = append(where, `EXISTS (SELECT 1 FROM attachments a WHERE a.item_id = i.id AND a.deleted_at IS NULL AND a.kind = ?)`)
		args = append(args, kind)
	} else {
		appendItemTypeFilter(f.Lens, &where)
		if f.Type != "" && !strings.EqualFold(f.Type, f.Lens) {
			appendItemTypeFilter(f.Type, &where)
		}
	}
	if f.Tag != "" {
		where = append(where, taggedItemFilter)
		args = append(args, normalizeSearchText(normalizeTag(f.Tag)))
	}

	if f.Ext != "" {
		parts := splitCSV(f.Ext)
		extensions := parts[:0]
		for _, part := range parts {
			if ext := normalizeExtension(part); ext != "" {
				extensions = append(extensions, ext)
			}
		}
		if len(extensions) > 0 {
			where = append(where, extensionFilter(extensions, &args))
		}
	}

	if f.After != nil {
		where = append(where, "julianday(i.created_at) >= julianday(?)")
		args = append(args, f.After.UTC().Format(time.RFC3339Nano))
	}
	if f.Before != nil {
		where = append(where, "julianday(i.created_at) <= julianday(?)")
		args = append(args, f.Before.UTC().Format(time.RFC3339Nano))
	}

	return strings.Join(where, " AND "), args
}

// Global lens counts can start at the matching files or links. Keep ordered
// page reads on items so they can stop as soon as they fill the page.
func itemCountFrom(f ListItemsFilter, from string) string {
	if f.ChannelID != "" || f.Tag != "" || f.Ext != "" || f.After != nil || f.Before != nil {
		return from
	}
	kind := f.Lens
	if kind == "" || kind == "everything" || kind == "media" && (f.Type == "image" || f.Type == "video") {
		kind = f.Type
	} else if f.Type != "" && f.Type != kind {
		return from
	}

	const files = "SELECT DISTINCT item_id FROM attachments WHERE deleted_at IS NULL AND kind="
	const images, videos = files + "'image'", files + "'video'"
	var ids string
	switch kind {
	case "media":
		ids = images + " UNION " + videos
	case "image":
		ids = images
	case "video":
		ids = videos
	case "audio":
		ids = files + "'audio'"
	case "link":
		ids = "SELECT DISTINCT item_id FROM link_embeds"
	case "pinned":
		return " FROM items i INDEXED BY idx_items_global_pinned WHERE i.deleted_at IS NULL AND i.pinned=1"
	default:
		return from
	}
	return " FROM (" + ids + ") a JOIN items i INDEXED BY idx_items_active_date ON i.id=a.item_id WHERE i.deleted_at IS NULL"
}

type ItemsPage struct {
	Items        []model.Item `json:"items"`
	TotalCount   int          `json:"total_count"`
	ArchiveCount int          `json:"archive_count"`
	HasOlder     bool         `json:"has_older"`
	HasNewer     bool         `json:"has_newer"`
}

func (d *DB) ListItems(ctx context.Context, f ListItemsFilter) ([]model.Item, error) {
	page, err := d.listItems(ctx, f, false)
	return page.Items, err
}

func (d *DB) ListItemsPage(ctx context.Context, f ListItemsFilter) (ItemsPage, error) {
	return d.listItems(ctx, f, true)
}

func (d *DB) listItems(ctx context.Context, f ListItemsFilter, totals bool) (ItemsPage, error) {
	var page ItemsPage
	limit := f.Limit
	if limit <= 0 || limit > 200 {
		limit = 60
	}
	if f.BeforeID != "" && f.AfterID != "" || f.AroundID != "" && (f.BeforeID != "" || f.AfterID != "") {
		return page, fmt.Errorf("%w: choose one cursor", ErrInvalidInput)
	}
	tx, err := d.sql.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return page, err
	}
	defer tx.Rollback()

	where, args := itemListConditions(f)
	from := " FROM items i WHERE " + where
	stamp, desc, asc := itemTime, newestItems, oldestItems
	if f.Lens == "pinned" {
		stamp = "i.pinned_at"
		desc, asc = "i.pinned_at DESC, i.id DESC", "i.pinned_at ASC, i.id ASC"
	}
	order, cursor, op := desc, f.BeforeID, "<"
	if f.AfterID != "" || f.AroundID != "" {
		order, cursor, op = asc, f.AfterID, ">"
		if f.AroundID != "" {
			cursor = f.AroundID
		}
	}
	var at sql.NullString
	if cursor != "" {
		// A moved or soft-deleted row still locates its original position.
		err = tx.QueryRowContext(ctx, "SELECT "+stamp+" FROM items i WHERE i.id=?", cursor).Scan(&at)
		if errors.Is(err, sql.ErrNoRows) || err == nil && !at.Valid {
			return page, ErrNotFound
		}
		if err != nil {
			return page, err
		}
	}
	// SQLite needs the explicit time bound to seek into an expression index.
	// The tuple then resolves exact ties, including the anchor only on the <= side.
	seek := func(op string) string {
		return stamp + op[:1] + "=? AND (" + stamp + ",i.id)" + op + "(?,?)"
	}
	var available int
	if totals || f.AroundID != "" {
		// Count the entire filtered archive and the cursor's side on the same snapshot as hydration.
		countFrom := itemCountFrom(f, from)
		if cursor == "" {
			err = tx.QueryRowContext(ctx, "SELECT COUNT(*)"+countFrom, args...).Scan(&page.TotalCount)
			available = page.TotalCount
		} else {
			var matched bool
			if f.ChannelID != "" && f.Lens != "pinned" {
				// Read normalized timestamps from the index instead of parsing the whole channel.
				countFrom = " FROM items i INDEXED BY idx_items_channel_timeline WHERE " + where
			}
			err = tx.QueryRowContext(ctx, "SELECT COUNT(*), COUNT(*) FILTER (WHERE ("+stamp+",i.id)"+op+"(?,?)), COUNT(*) FILTER (WHERE i.id=?)"+countFrom,
				append([]any{at.String, cursor, cursor}, args...)...).Scan(&page.TotalCount, &available, &matched)
			if err == nil && !matched && (f.AroundID != "" || f.Lens == "pinned") {
				return page, ErrNotFound
			}
		}
		if err != nil {
			return page, err
		}
		page.ArchiveCount = page.TotalCount
		if f.Type != "" || f.Tag != "" || f.Ext != "" || f.After != nil || f.Before != nil {
			base := f
			base.Type, base.Tag, base.Ext = "", "", ""
			base.After, base.Before = nil, nil
			all, params := itemListConditions(base)
			if err = tx.QueryRowContext(ctx, "SELECT COUNT(*)"+itemCountFrom(base, " FROM items i WHERE "+all), params...).Scan(&page.ArchiveCount); err != nil {
				return page, err
			}
		}
	}
	selectItems := "SELECT " + itemSelectColumns + " FROM items i JOIN channels c ON c.id=i.channel_id WHERE "
	query := selectItems + where
	if f.AroundID != "" {
		// Seek outwards from the anchor, filling the other side if one edge is close.
		newer := min(available, max(limit/2, limit-(page.TotalCount-available)))
		older := limit - newer
		query = selectItems + "i.id IN (SELECT id FROM (SELECT i.id" + from + " AND " + seek(">") + " ORDER BY " + asc + " LIMIT ?) " +
			"UNION ALL SELECT id FROM (SELECT i.id" + from + " AND " + seek("<=") + " ORDER BY " + desc + " LIMIT ?)) ORDER BY " + desc
		params := append(slices.Clone(args), at.String, at.String, cursor, newer)
		args = append(append(params, args...), at.String, at.String, cursor, older)
		page.HasOlder = page.TotalCount-available > older
		page.HasNewer = available > newer
	} else {
		if cursor != "" {
			query += " AND " + seek(op)
			args = append(args, at.String, at.String, cursor)
		}
		query += " ORDER BY " + order + " LIMIT ?"
		args = append(args, limit)
		page.HasOlder = available > limit
		page.HasNewer = page.TotalCount > available
		if f.AfterID != "" {
			page.HasOlder, page.HasNewer = page.HasNewer, page.HasOlder
		}
	}
	rows, err := tx.QueryContext(ctx, query, args...)
	if err != nil {
		return page, err
	}
	if f.AroundID != "" {
		available = page.TotalCount
	}
	items := make([]model.Item, 0, min(available, limit))
	page.Items, err = d.scanAndHydrateItems(ctx, tx, rows, items, limit, true)
	if err != nil {
		return page, err
	}
	if f.AfterID != "" {
		slices.Reverse(page.Items)
	}
	if f.Tag != "" {
		matchSingleTag(page.Items, normalizeTag(f.Tag))
	}
	return page, nil
}

func (d *DB) queryAndHydrateItems(ctx context.Context, query string, args []any, capacity int) ([]model.Item, error) {
	// Keep filter matches and their hydrated tags on the same snapshot during live edits.
	tx, err := d.sql.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return d.queryAndHydrateItemsQ(ctx, tx, query, args, capacity, true)
}

func (d *DB) queryAndHydrateItemsQ(ctx context.Context, q sqlQueryer, query string, args []any, capacity int, hydrateRefs bool) ([]model.Item, error) {
	rows, err := q.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}

	return d.scanAndHydrateItems(ctx, q, rows, []model.Item{}, capacity, hydrateRefs)
}

func (d *DB) hydratePage(ctx context.Context, tx *sql.Tx, ids string, count int, hydrateRefs bool) ([]model.Item, error) {
	rows, err := tx.QueryContext(ctx, `SELECT `+itemSelectColumns+`
		FROM json_each(?) hit JOIN items i ON i.id=hit.value
		JOIN channels c ON c.id=i.channel_id
		WHERE i.deleted_at IS NULL ORDER BY hit.key`, ids)
	if err != nil {
		return nil, err
	}
	return d.scanAndHydrateItems(ctx, tx, rows, make([]model.Item, 0, count), count, hydrateRefs)
}

func (d *DB) scanAndHydrateItems(ctx context.Context, q sqlQueryer, rows *sql.Rows, items []model.Item, capacity int, hydrateRefs bool) ([]model.Item, error) {
	var threadID, pinnedAt, expiresAt, deletedAt sql.NullString
	var pinned int
	var metaJSON, createdAt, updatedAt string
	for rows.Next() {
		// Reserve a page only after small or sparse result sets have had a chance to end.
		if len(items) == 16 && capacity > cap(items) {
			items = slices.Grow(items, min(capacity, 128)-len(items))
		}
		items = append(items, model.Item{})
		it := &items[len(items)-1]
		if err := rows.Scan(
			&it.ID, &it.Seq, &it.ChannelID, &it.ChannelSlug, &threadID,
			&it.AuthorKind, &it.AuthorName, &it.ActorID, &it.SourceDevice,
			&it.Body, &pinned, &pinnedAt, &it.PinnedBy, &expiresAt, &metaJSON, &createdAt, &updatedAt, &deletedAt,
		); err != nil {
			rows.Close()
			return nil, err
		}
		if threadID.Valid {
			v := threadID.String
			it.ThreadID = &v
		}
		it.Pinned = pinned != 0
		it.PinnedAt = parseNullTime(pinnedAt)
		it.ExpiresAt = parseNullTime(expiresAt)
		it.DeletedAt = parseNullTime(deletedAt)
		if metaJSON == "{}" {
			it.Metadata = make(map[string]any)
		} else {
			_ = json.Unmarshal([]byte(metaJSON), &it.Metadata)
		}
		it.CreatedAt = parseTime(createdAt)
		it.UpdatedAt = parseTime(updatedAt)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	rows.Close()
	if len(items) == 0 {
		return items, nil
	}

	if err := d.hydrateItemsQ(ctx, q, items, hydrateRefs); err != nil {
		return nil, err
	}
	return items, nil
}

// Reuse one bound value across hydration queries instead of rebinding every ID per table.
func itemIDFilter(ids []string) (string, []any, error) {
	if len(ids) == 1 {
		return "(?)", []any{ids[0]}, nil
	}
	data, err := json.Marshal(ids)
	return "(SELECT value FROM json_each(?))", []any{string(data)}, err
}

func (d *DB) hydrateItemsQ(ctx context.Context, q sqlQueryer, items []model.Item, hydrateRefs bool) error {
	ids := make([]string, len(items))
	idxByID := make(map[string]int, len(items))
	for i := range items {
		ids[i] = items[i].ID
		idxByID[items[i].ID] = i
	}
	inClause, idArgs, err := itemIDFilter(ids)
	if err != nil {
		return err
	}

	arows, err := q.QueryContext(ctx, `
		SELECT id, item_id, kind, storage_mode, storage_backend, blob_hash, linked_path,
		       filename, mime_type, size_bytes, width, height, duration_ms, sample_rate,
		       bit_depth, audio_channels, thumb_path, sprite_path, sprite_frames,
		       waveform_json, extracted_text, metadata_json, created_at
		FROM attachments
		WHERE deleted_at IS NULL AND item_id IN `+inClause+`
		ORDER BY created_at ASC
	`, idArgs...)
	if err != nil {
		return err
	}
	var a model.Attachment
	var w, h, sr, bd, ac, sf, dur sql.NullInt64
	var wfJSON, metaJSON, createdAt string
	var fileCount int
	for arows.Next() {
		a = model.Attachment{}
		if err := arows.Scan(&a.ID, &a.ItemID, &a.Kind, &a.StorageMode, &a.StorageBackend, &a.BlobHash,
			&a.LinkedPath, &a.Filename, &a.MimeType, &a.SizeBytes, &w, &h, &dur, &sr,
			&bd, &ac, &a.ThumbPath, &a.SpritePath, &sf, &wfJSON, &a.ExtractedText, &metaJSON, &createdAt); err != nil {
			arows.Close()
			return err
		}
		if w.Valid {
			v := int(w.Int64)
			a.Width = &v
		}
		if h.Valid {
			v := int(h.Int64)
			a.Height = &v
		}
		if dur.Valid {
			v := dur.Int64
			a.DurationMs = &v
		}
		if sr.Valid {
			v := int(sr.Int64)
			a.SampleRate = &v
		}
		if bd.Valid {
			v := int(bd.Int64)
			a.BitDepth = &v
		}
		if ac.Valid {
			v := int(ac.Int64)
			a.AudioChannels = &v
		}
		if sf.Valid {
			v := int(sf.Int64)
			a.SpriteFrames = &v
		}
		if wfJSON != "" {
			if wfJSON[0] == '[' {
				a.Waveform = make([]float32, 0, 1+strings.Count(wfJSON, ","))
			}
			if err := json.Unmarshal([]byte(wfJSON), &a.Waveform); err != nil && len(a.Waveform) == 0 {
				a.Waveform = nil
			}
		}
		if metaJSON != "" && metaJSON != "{}" {
			_ = json.Unmarshal([]byte(metaJSON), &a.Metadata)
		}
		a.SetMediaURLs()
		a.CreatedAt = parseTime(createdAt)
		if idx, ok := idxByID[a.ItemID]; ok {
			items[idx].Attachments = append(items[idx].Attachments, a)
			fileCount++
		}
	}
	if err := arows.Err(); err != nil {
		return err
	}
	files := make(map[string]*model.Attachment, fileCount)
	// itemIDFilter has already copied the bindings, so the ID buffer can be reused.
	fileIDs := slices.Grow(ids[:0], fileCount)
	for i := range items {
		orderSourceFiles(items[i].Attachments)
		for j := range items[i].Attachments {
			file := &items[i].Attachments[j]
			files[file.ID] = file
			fileIDs = append(fileIDs, file.ID)
		}
	}
	if err := hydrateAttachmentTags(ctx, q, files, fileIDs); err != nil {
		return err
	}

	lrows, err := q.QueryContext(ctx, `
		SELECT id, item_id, url, canonical_url, domain, title, description, image_blob_hash, favicon_hash, article_markdown, article_text, archive_version, capture_mode, media_hydrated, status, created_at
		FROM link_embeds
		WHERE item_id IN `+inClause+`
		ORDER BY created_at ASC
	`, idArgs...)
	if err != nil {
		return err
	}
	var l model.LinkEmbed
	var linkCount int
	for lrows.Next() {
		l = model.LinkEmbed{}
		var hydrated int
		if err := lrows.Scan(&l.ID, &l.ItemID, &l.URL, &l.CanonicalURL, &l.Domain,
			&l.Title, &l.Description, &l.ImageBlobHash, &l.FaviconHash, &l.ArticleMarkdown, &l.ArticleText, &l.ArchiveVersion, &l.CaptureMode, &hydrated, &l.Status, &createdAt); err != nil {
			lrows.Close()
			return err
		}
		l.MediaHydrated = hydrated != 0
		if l.ImageBlobHash != "" {
			l.ImageURL = "/api/v1/blobs/" + l.ImageBlobHash
		}
		if l.FaviconHash != "" {
			l.FaviconURL = "/api/v1/blobs/" + l.FaviconHash
		}
		l.CreatedAt = parseTime(createdAt)
		if idx, ok := idxByID[l.ItemID]; ok {
			items[idx].Links = append(items[idx].Links, l)
			linkCount++
		}
	}
	lrows.Close()
	if err := lrows.Err(); err != nil {
		return err
	}
	if linkCount > 0 {
		linksByID := make(map[string]*model.LinkEmbed, linkCount)
		linkIDs := make([]string, 0, linkCount)
		for i := range items {
			for j := range items[i].Links {
				lk := &items[i].Links[j]
				linksByID[lk.ID] = lk
				linkIDs = append(linkIDs, lk.ID)
			}
		}
		if err := hydrateLinkMedia(ctx, q, linksByID, linkIDs); err != nil {
			return err
		}
	}

	// 3. Tags
	trows, err := q.QueryContext(ctx, `
		SELECT it.item_id, t.id, t.name, it.source
		FROM item_tags it
		JOIN tags t ON t.id = it.tag_id
		WHERE it.item_id IN `+inClause+`
		ORDER BY t.name ASC
	`, idArgs...)
	if err != nil {
		return err
	}
	var itemID string
	var t model.Tag
	for trows.Next() {
		if err := trows.Scan(&itemID, &t.ID, &t.Name, &t.Source); err != nil {
			trows.Close()
			return err
		}
		if idx, ok := idxByID[itemID]; ok {
			items[idx].Tags = append(items[idx].Tags, t)
		}
	}
	if err := trows.Err(); err != nil {
		return err
	}

	// 4. Reply thread metadata
	rrows, err := q.QueryContext(ctx, `
		SELECT t.parent_item_id, t.id,
		       (SELECT COUNT(*) FROM items ri WHERE ri.thread_id = t.id AND ri.deleted_at IS NULL) AS cnt
		FROM threads t
		WHERE t.parent_item_id IN `+inClause, idArgs...)
	if err != nil {
		return err
	}
	var parentID, threadID string
	var cnt int
	for rrows.Next() {
		if err := rrows.Scan(&parentID, &threadID, &cnt); err != nil {
			rrows.Close()
			return err
		}
		if idx, ok := idxByID[parentID]; ok {
			tid := threadID
			items[idx].ReplyThreadID = &tid
			items[idx].ReplyCount = cnt
		}
	}
	if err := rrows.Err(); err != nil {
		return err
	}

	if err := hydrateArenaCollections(ctx, q, items); err != nil {
		return err
	}

	// 5. Cross-channel Item References (1-level deep hydration)
	if hydrateRefs {
		refRows, err := q.QueryContext(ctx, `
			SELECT source_item_id, target_item_id, relation, position
			FROM item_refs
			WHERE source_item_id IN `+inClause+`
			ORDER BY position ASC
		`, idArgs...)
		if err != nil {
			return err
		}
		targetSet := make(map[string]struct{})
		var rawRefs []model.ItemRef
		for refRows.Next() {
			var r model.ItemRef
			if err := refRows.Scan(&r.SourceItemID, &r.TargetItemID, &r.Relation, &r.Position); err != nil {
				refRows.Close()
				return err
			}
			// Copies already own their contents. Expanding every sibling of a
			// source post here would turn a selection of N files into N² files.
			if r.Relation == "copy" {
				idx := idxByID[r.SourceItemID]
				items[idx].Refs = append(items[idx].Refs, r)
				continue
			}
			rawRefs = append(rawRefs, r)
			targetSet[r.TargetItemID] = struct{}{}
		}
		if err := refRows.Err(); err != nil {
			return err
		}

		if len(rawRefs) > 0 {
			targetIDs := make([]string, 0, len(targetSet))
			for tid := range targetSet {
				targetIDs = append(targetIDs, tid)
			}
			clause, args, err := itemIDFilter(targetIDs)
			if err != nil {
				return err
			}
			targets, err := d.queryAndHydrateItemsQ(ctx, q, `
				SELECT `+itemSelectColumns+`
				FROM items i
				JOIN channels c ON c.id = i.channel_id
				WHERE i.id IN `+clause+` AND i.deleted_at IS NULL
			`, args, len(targetIDs), false)
			if err != nil {
				return err
			}
			targetMap := make(map[string]*model.Item, len(targets))
			for i := range targets {
				targetMap[targets[i].ID] = &targets[i]
			}
			for _, r := range rawRefs {
				r.Target = targetMap[r.TargetItemID]
				if idx, ok := idxByID[r.SourceItemID]; ok {
					items[idx].Refs = append(items[idx].Refs, r)
				}
			}
		}
	}

	return nil
}

type UpdateItemInput struct {
	ExpectedSeq    int64
	TokenID        string
	Scopes         []string
	ClearExpiry    bool
	ExpiresAt      *time.Time
	RemoveRuleTags []string
	Body           *string
	ExpectedBody   *string
	Pinned         *bool
	ChannelID      *string
	ThreadID       *string
	ClearThread    bool
	Metadata       map[string]any
	MetadataPatch  map[string]any
	AddRefIDs      []string
	RefRelation    string
}

func validateItemThread(ctx context.Context, tx *sql.Tx, channelID, threadID, itemID string) error {
	var valid bool
	err := tx.QueryRowContext(ctx, `
		WITH RECURSIVE ancestors(id) AS (
			SELECT parent_item_id FROM threads WHERE id = ?
			UNION
			SELECT t.parent_item_id FROM ancestors a JOIN items i ON i.id = a.id JOIN threads t ON t.id = i.thread_id
		)
		SELECT EXISTS(SELECT 1 FROM threads WHERE id = ? AND channel_id = ?)
			AND NOT EXISTS(SELECT 1 FROM ancestors WHERE id = ?)
	`, threadID, threadID, channelID, itemID).Scan(&valid)
	if err != nil {
		return err
	}
	if !valid {
		return fmt.Errorf("%w: choose a thread in the same channel outside this item's replies", ErrInvalidInput)
	}
	return nil
}

func (d *DB) UpdateItem(ctx context.Context, id string, in UpdateItemInput, actorID string) (*model.Item, []*model.Event, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	item, events, err := d.updateItemTx(ctx, tx, id, in, actorID)
	if err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return item, events, nil
}

func checkItemSeqTx(ctx context.Context, tx *sql.Tx, id string, expected int64) error {
	var seq int64
	err := tx.QueryRowContext(ctx, `SELECT seq FROM items WHERE id = ? AND deleted_at IS NULL`, id).Scan(&seq)
	if errors.Is(err, sql.ErrNoRows) || (err == nil && seq != expected) {
		return fmt.Errorf("%w: the item changed since this action", ErrConflict)
	}
	return err
}

func (d *DB) updateItemTx(ctx context.Context, tx *sql.Tx, id string, in UpdateItemInput, actorID string) (*model.Item, []*model.Event, error) {
	var curChannelID, curSlug string
	var curThreadID, curPinnedAt sql.NullString
	var curPinned int
	err := tx.QueryRowContext(ctx, `SELECT i.channel_id, c.slug, i.thread_id, i.pinned, i.pinned_at FROM items i JOIN channels c ON c.id=i.channel_id WHERE i.id=? AND i.deleted_at IS NULL`, id).Scan(&curChannelID, &curSlug, &curThreadID, &curPinned, &curPinnedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}

	scopes, err := tokenScopesForTx(ctx, tx, in.TokenID, in.Scopes)
	if err != nil {
		return nil, nil, err
	}
	in.Scopes = scopes
	if err := checkItemWrite(scopes, curSlug); err != nil {
		return nil, nil, err
	}
	if in.ExpectedSeq != 0 {
		if err := checkItemSeqTx(ctx, tx, id, in.ExpectedSeq); err != nil {
			return nil, nil, err
		}
	}
	if in.ExpiresAt != nil && (in.ClearExpiry || (in.Pinned != nil && *in.Pinned) || (curPinned != 0 && in.Pinned == nil)) {
		return nil, nil, fmt.Errorf("%w: conflicting expiry settings", ErrInvalidInput)
	}

	now := time.Now().UTC()
	seq, err := d.nextSeqTx(ctx, tx)
	if err != nil {
		return nil, nil, err
	}

	var sets []string
	var args []any
	sets = append(sets, "seq = ?", "updated_at = ?")
	args = append(args, seq, now.Format(time.RFC3339Nano))

	if in.ExpectedBody != nil && in.Body == nil {
		return nil, nil, fmt.Errorf("%w: expected_body requires body", ErrInvalidInput)
	}
	if in.Body != nil {
		if err := d.editBodyTx(ctx, tx, id, *in.Body, in.ExpectedBody, now); err != nil {
			return nil, nil, err
		}
		sets = append(sets, "body = ?")
		args = append(args, *in.Body)
	}
	if in.Pinned != nil {
		if *in.Pinned {
			sets = append(sets, "pinned = 1", "expires_at = NULL")
			if curPinned == 0 || !curPinnedAt.Valid || curPinnedAt.String == "" {
				sets = append(sets, "pinned_at = ?", "pinned_by = ?")
				args = append(args, formatSortableTime(now), actorID)
			}
		} else {
			sets = append(sets, "pinned = 0", "pinned_at = NULL", "pinned_by = ''")
		}
	}
	sourceChannel := curChannelID
	var destChannelID string
	if in.ChannelID != nil && *in.ChannelID != "" {
		resolvedID, _, _, _, rErr := resolveChannelByIDQ(ctx, tx, *in.ChannelID)
		if rErr != nil {
			return nil, nil, rErr
		}
		destChannelID = resolvedID
	}
	moving := destChannelID != "" && destChannelID != curChannelID
	if in.ClearExpiry {
		sets = append(sets, "expires_at = NULL")
	} else if in.ExpiresAt != nil {
		sets = append(sets, "expires_at = ?")
		args = append(args, formatTimePtr(in.ExpiresAt))
	}
	if moving {
		if err := checkChannelWriteTx(ctx, tx, scopes, destChannelID); err != nil {
			return nil, nil, err
		}
		if (in.Pinned == nil || !*in.Pinned) && !in.ClearExpiry && in.ExpiresAt == nil {
			// A scratchpad deadline must not follow a save into a permanent channel.
			sets = append(sets, `expires_at = CASE WHEN
				EXISTS (SELECT 1 FROM channels WHERE id = items.channel_id AND (kind = 'scratchpad' OR default_ttl_sec > 0))
				AND NOT EXISTS (SELECT 1 FROM channels WHERE id = ? AND default_ttl_sec > 0)
				THEN NULL ELSE expires_at END`)
			args = append(args, destChannelID)
		}
		curChannelID = destChannelID
		sets = append(sets, "channel_id = ?")
		args = append(args, curChannelID)
	}
	if in.ClearThread || (moving && in.ThreadID == nil) {
		sets = append(sets, "thread_id = NULL")
		curThreadID = sql.NullString{}
	} else if in.ThreadID != nil {
		if err := validateItemThread(ctx, tx, curChannelID, *in.ThreadID, id); err != nil {
			return nil, nil, err
		}
		sets = append(sets, "thread_id = ?")
		args = append(args, *in.ThreadID)
		curThreadID = sql.NullString{String: *in.ThreadID, Valid: true}
	}
	if in.Metadata != nil {
		if b, err := json.Marshal(in.Metadata); err == nil {
			sets = append(sets, "metadata_json = ?")
			args = append(args, string(b))
		}
	} else if in.MetadataPatch != nil {
		b, err := json.Marshal(in.MetadataPatch)
		if err != nil {
			return nil, nil, err
		}
		sets = append(sets, "metadata_json = json_patch(metadata_json, ?)")
		args = append(args, string(b))
	}

	args = append(args, id)
	if _, err := tx.ExecContext(ctx, `UPDATE items SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...); err != nil {
		return nil, nil, err
	}

	if len(in.AddRefIDs) > 0 {
		rel := in.RefRelation
		if rel == "" {
			rel = "embed"
		}
		var maxPos sql.NullInt64
		_ = tx.QueryRowContext(ctx, `SELECT MAX(position) FROM item_refs WHERE source_item_id = ?`, id).Scan(&maxPos)
		pos := int(maxPos.Int64) + 1
		for _, tid := range in.AddRefIDs {
			if tid == "" || tid == id {
				continue
			}
			_, _ = tx.ExecContext(ctx, `INSERT OR IGNORE INTO item_refs (source_item_id, target_item_id, relation, position) VALUES (?, ?, ?, ?)`,
				id, tid, rel, pos)
			pos++
		}
	}

	if len(in.RemoveRuleTags) > 0 {
		names, _ := json.Marshal(in.RemoveRuleTags)
		if _, err := tx.ExecContext(ctx, `DELETE FROM item_tags WHERE item_id=? AND source='rule'
			AND tag_id IN (SELECT id FROM tags WHERE name IN (SELECT value FROM json_each(?)))`, id, string(names)); err != nil {
			return nil, nil, err
		}
	}
	if in.Body != nil || len(in.RemoveRuleTags) > 0 {
		if err := d.reindexItemTx(ctx, tx, id); err != nil {
			return nil, nil, err
		}
	} else if moving || in.Metadata != nil || in.MetadataPatch != nil {
		if err := indexFiles(ctx, tx, "a.item_id = ?", id); err != nil {
			return nil, nil, err
		}
	}

	updated, err := d.getItemQ(ctx, tx, id)
	if err != nil {
		return nil, nil, err
	}

	var tidPtr *string
	if curThreadID.Valid {
		v := curThreadID.String
		tidPtr = &v
	}
	ev := &model.Event{
		Seq:       seq,
		Type:      "item.updated",
		ChannelID: curChannelID,
		ThreadID:  tidPtr,
		ItemID:    id,
		ActorID:   actorID,
		Timestamp: now,
		Payload:   updated,
	}
	if err := d.appendEventTx(ctx, tx, ev); err != nil {
		return nil, nil, err
	}
	events := []*model.Event{ev}
	if moving && updated.ReplyThreadID != nil {
		// Keep the entire discussion reachable, including nested replies, in the same transaction.
		thread := *updated.ReplyThreadID
		result, err := tx.ExecContext(ctx, `UPDATE threads SET channel_id = ? WHERE id = ? AND channel_id = ?`, curChannelID, thread, sourceChannel)
		if err != nil {
			return nil, nil, err
		}
		if n, err := result.RowsAffected(); err != nil || n != 1 {
			return nil, nil, ErrConflict
		}
		rows, err := tx.QueryContext(ctx, `SELECT id, channel_id FROM items WHERE thread_id = ? AND deleted_at IS NULL ORDER BY id`, thread)
		if err != nil {
			return nil, nil, err
		}
		var ids []string
		for rows.Next() {
			var child, channel string
			if err := rows.Scan(&child, &channel); err != nil {
				rows.Close()
				return nil, nil, err
			}
			if channel != sourceChannel {
				rows.Close()
				return nil, nil, ErrConflict
			}
			ids = append(ids, child)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, nil, err
		}
		for _, child := range ids {
			_, changes, err := d.updateItemTx(ctx, tx, child, UpdateItemInput{ChannelID: &curChannelID, ThreadID: &thread, Scopes: in.Scopes}, actorID)
			if err != nil {
				return nil, nil, err
			}
			events = append(events, changes...)
		}
	}
	return updated, events, nil
}

func (d *DB) SoftDeleteItem(ctx context.Context, id string, actorID string, scopes ...string) (*model.Event, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	ev, err := d.softDeleteItemTx(ctx, tx, id, actorID, scopes...)
	if err != nil {
		return nil, err
	}
	return ev, tx.Commit()
}

func (d *DB) SoftDeleteItemsIfCurrent(ctx context.Context, ids []string, expected map[string]int64, actorID string, scopes ...string) ([]*model.Event, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	events := make([]*model.Event, 0, len(ids))
	for _, id := range ids {
		if err := checkItemSeqTx(ctx, tx, id, expected[id]); err != nil {
			return nil, err
		}
		ev, err := d.softDeleteItemTx(ctx, tx, id, actorID, scopes...)
		if err != nil {
			return nil, err
		}
		events = append(events, ev)
	}
	return events, tx.Commit()
}

func (d *DB) softDeleteItemTx(ctx context.Context, tx *sql.Tx, id, actorID string, scopes ...string) (*model.Event, error) {
	var err error
	var chID string
	var threadID sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT channel_id, thread_id FROM items WHERE id = ? AND deleted_at IS NULL`, id).Scan(&chID, &threadID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if err := checkChannelWriteTx(ctx, tx, scopes, chID); err != nil {
		return nil, err
	}
	if err := d.changeArenaContentsTx(ctx, tx, id, chID, "", actorID); err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	seq, err := d.nextSeqTx(ctx, tx)
	if err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx, `UPDATE items SET deleted_at = ?, updated_at = ?, seq = ? WHERE id = ?`,
		formatSortableTime(now), now.Format(time.RFC3339Nano), seq, id); err != nil {
		return nil, err
	}
	if err := d.deleteItemFTSTx(ctx, tx, id); err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM offline_pins
		WHERE (target_kind = 'item' AND target_id = ?)
		   OR (target_kind = 'attachment' AND target_id IN (SELECT id FROM attachments WHERE item_id = ?))`, id, id); err != nil {
		return nil, err
	}

	var tidPtr *string
	if threadID.Valid {
		v := threadID.String
		tidPtr = &v
	}
	ev := &model.Event{
		Seq:       seq,
		Type:      "item.deleted",
		ChannelID: chID,
		ThreadID:  tidPtr,
		ItemID:    id,
		ActorID:   actorID,
		Timestamp: now,
		Payload:   map[string]string{"item_id": id, "channel_id": chID},
	}
	if err := d.appendEventTx(ctx, tx, ev); err != nil {
		return nil, err
	}
	return ev, nil
}

// SweepExpired discards expired share snapshots and soft-deletes expired, unpinned items.
func (d *DB) SweepExpired(ctx context.Context) ([]*model.Event, error) {
	// A move or pin must not invalidate the selection between the scan and deletion.
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	if _, err := tx.ExecContext(ctx, `
		UPDATE shares SET snapshot_json='[]'
		WHERE unixepoch(expires_at) < unixepoch(?) AND snapshot_json NOT IN ('', '[]')
	`, now); err != nil {
		return nil, err
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT id FROM items
		WHERE expires_at IS NOT NULL AND expires_at <= ? AND pinned = 0 AND deleted_at IS NULL
		LIMIT 200
	`, now)
	if err != nil {
		return nil, err
	}
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		ids = append(ids, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}

	var events []*model.Event
	for _, id := range ids {
		ev, err := d.softDeleteItemTx(ctx, tx, id, "system:ttl")
		if err != nil {
			return nil, err
		}
		events = append(events, ev)
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return events, nil
}

// --- Attachments & Link Embeds ---

func (d *DB) AddAttachmentToItem(ctx context.Context, itemID string, att CreateAttachmentInput, actorID string, scopes ...string) (*model.Attachment, *model.Event, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	var chID string
	var threadID sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT channel_id, thread_id FROM items WHERE id = ? AND deleted_at IS NULL`, itemID).Scan(&chID, &threadID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}

	if err := checkChannelWriteTx(ctx, tx, scopes, chID); err != nil {
		return nil, nil, err
	}
	if err := att.finishUpload(ctx, tx, chID); err != nil {
		return nil, nil, err
	}
	now := time.Now().UTC()
	attID := d.NewID()
	mode := att.StorageMode
	if mode == "" {
		mode = "managed"
	}
	backend := att.StorageBackend
	if backend == "" {
		backend = "local"
	}
	mimeType := att.MimeType
	if mimeType == "" {
		mimeType = "application/octet-stream"
	}
	wfJSON := ""
	if len(att.Waveform) > 0 {
		if b, err := json.Marshal(att.Waveform); err == nil {
			wfJSON = string(b)
		}
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO attachments (id, item_id, kind, storage_mode, storage_backend, blob_hash, linked_path,
		                         filename, mime_type, size_bytes, width, height, duration_ms, sample_rate,
		                         bit_depth, audio_channels, thumb_path, sprite_path, sprite_frames,
		                         waveform_json, extracted_text, transcript_cues_json, metadata_json, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, attID, itemID, att.Kind, mode, backend, att.BlobHash, att.LinkedPath,
		att.Filename, mimeType, att.SizeBytes, att.Width, att.Height, att.DurationMs, att.SampleRate,
		att.BitDepth, att.AudioChannels, att.ThumbPath, att.SpritePath, att.SpriteFrames,
		wfJSON, att.ExtractedText, encodeCues(att.TranscriptCues), att.metadataJSON(), now.Format(time.RFC3339Nano))
	if err != nil {
		return nil, nil, err
	}

	seq, err := d.nextSeqTx(ctx, tx)
	if err != nil {
		return nil, nil, err
	}
	_, _ = tx.ExecContext(ctx, `UPDATE items SET seq = ?, updated_at = ? WHERE id = ?`, seq, now.Format(time.RFC3339Nano), itemID)

	if err := d.reindexItemTx(ctx, tx, itemID); err != nil {
		return nil, nil, err
	}

	resAtt := &model.Attachment{
		ID:             attID,
		ItemID:         itemID,
		Kind:           att.Kind,
		StorageMode:    mode,
		StorageBackend: backend,
		BlobHash:       att.BlobHash,
		LinkedPath:     att.LinkedPath,
		Filename:       att.Filename,
		MimeType:       mimeType,
		SizeBytes:      att.SizeBytes,
		Width:          att.Width,
		Height:         att.Height,
		DurationMs:     att.DurationMs,
		SampleRate:     att.SampleRate,
		BitDepth:       att.BitDepth,
		AudioChannels:  att.AudioChannels,
		ThumbPath:      att.ThumbPath,
		SpritePath:     att.SpritePath,
		SpriteFrames:   att.SpriteFrames,
		Waveform:       att.Waveform,
		ExtractedText:  att.ExtractedText,
		Metadata:       att.Metadata,
		CreatedAt:      now,
	}
	resAtt.SetMediaURLs()

	var tidPtr *string
	if threadID.Valid {
		v := threadID.String
		tidPtr = &v
	}
	ev := &model.Event{
		Seq:       seq,
		Type:      "attachment.added",
		ChannelID: chID,
		ThreadID:  tidPtr,
		ItemID:    itemID,
		ActorID:   actorID,
		Timestamp: now,
		Payload:   resAtt,
	}
	if err := d.appendEventTx(ctx, tx, ev); err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return resAtt, ev, nil
}

func (d *DB) GetAttachment(ctx context.Context, id string) (*model.Attachment, error) {
	var a model.Attachment
	var w, h, sr, bd, ac, sf, dur sql.NullInt64
	var wfJSON, metaJSON, createdAt string
	err := d.sql.QueryRowContext(ctx, `
		SELECT a.id, a.item_id, a.kind, a.storage_mode, a.storage_backend, a.blob_hash, a.linked_path,
		       a.filename, a.mime_type, a.size_bytes, a.width, a.height, a.duration_ms, a.sample_rate,
		       a.bit_depth, a.audio_channels, a.thumb_path, a.sprite_path, a.sprite_frames,
		       a.waveform_json, a.extracted_text, a.metadata_json, a.created_at
		FROM attachments a
		JOIN items i ON i.id = a.item_id
		WHERE a.id = ? AND a.deleted_at IS NULL AND i.deleted_at IS NULL
	`, id).Scan(&a.ID, &a.ItemID, &a.Kind, &a.StorageMode, &a.StorageBackend, &a.BlobHash,
		&a.LinkedPath, &a.Filename, &a.MimeType, &a.SizeBytes, &w, &h, &dur, &sr,
		&bd, &ac, &a.ThumbPath, &a.SpritePath, &sf, &wfJSON, &a.ExtractedText, &metaJSON, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if w.Valid {
		v := int(w.Int64)
		a.Width = &v
	}
	if h.Valid {
		v := int(h.Int64)
		a.Height = &v
	}
	if dur.Valid {
		v := dur.Int64
		a.DurationMs = &v
	}
	if sr.Valid {
		v := int(sr.Int64)
		a.SampleRate = &v
	}
	if bd.Valid {
		v := int(bd.Int64)
		a.BitDepth = &v
	}
	if ac.Valid {
		v := int(ac.Int64)
		a.AudioChannels = &v
	}
	if sf.Valid {
		v := int(sf.Int64)
		a.SpriteFrames = &v
	}
	if wfJSON != "" {
		_ = json.Unmarshal([]byte(wfJSON), &a.Waveform)
	}
	if metaJSON != "" && metaJSON != "{}" {
		_ = json.Unmarshal([]byte(metaJSON), &a.Metadata)
	}
	a.SetMediaURLs()
	a.CreatedAt = parseTime(createdAt)
	if err := hydrateAttachmentTags(ctx, d.sql, map[string]*model.Attachment{id: &a}, []string{id}); err != nil {
		return nil, err
	}
	return &a, nil
}

// Files filled in by a retry may have been created after later album
// entries. Keep uploads and files from other links in their existing slots.
func orderSourceFiles(files []model.Attachment) {
	if len(files) < 2 {
		return
	}
	groups := make(map[string][]int)
	for i, f := range files {
		if id, _ := f.Metadata["source_link_id"].(string); id != "" {
			groups[id] = append(groups[id], i)
		}
	}
	for _, indexes := range groups {
		position := func(i int) float64 { p, _ := files[indexes[i]].Metadata["source_position"].(float64); return p }
		for i := 1; i < len(indexes); i++ {
			for j := i; j > 0 && position(j) < position(j-1); j-- {
				a, b := indexes[j], indexes[j-1]
				files[a], files[b] = files[b], files[a]
			}
		}
	}
}

func hydrateAttachmentTags(ctx context.Context, q sqlQueryer, files map[string]*model.Attachment, ids []string) error {
	if len(files) == 0 {
		return nil
	}
	in, args, err := itemIDFilter(ids)
	if err != nil {
		return err
	}
	rows, err := q.QueryContext(ctx, `
		SELECT at.attachment_id, t.id, t.name, at.source
		FROM attachment_tags at JOIN tags t ON t.id = at.tag_id
		WHERE at.attachment_id IN `+in+` ORDER BY t.name`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id string
		var tag model.Tag
		if err := rows.Scan(&id, &tag.ID, &tag.Name, &tag.Source); err != nil {
			return err
		}
		files[id].Tags = append(files[id].Tags, tag)
	}
	return rows.Err()
}

type MediaMetaUpdate struct {
	Kind          string
	MimeType      string
	Width         *int
	Height        *int
	DurationMs    *int64
	SampleRate    *int
	BitDepth      *int
	AudioChannels *int
	ThumbPath     string
	SpritePath    string
	SpriteFrames  *int
	Waveform      []float32
	Metadata      map[string]any
}

func (d *DB) UpdateAttachmentMedia(ctx context.Context, attID string, width, height *int, durationMs *int64, sampleRate *int, thumbPath string, waveform []float32) (*model.Event, error) {
	return d.UpdateAttachmentMediaDetails(ctx, attID, MediaMetaUpdate{
		Width:      width,
		Height:     height,
		DurationMs: durationMs,
		SampleRate: sampleRate,
		ThumbPath:  thumbPath,
		Waveform:   waveform,
	})
}

func (d *DB) UpdateAttachmentMediaDetails(ctx context.Context, attID string, u MediaMetaUpdate) (*model.Event, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var itemID, chID string
	var threadID sql.NullString
	err = tx.QueryRowContext(ctx, `
		SELECT a.item_id, i.channel_id, i.thread_id
		FROM attachments a JOIN items i ON i.id = a.item_id
		WHERE a.id = ? AND a.deleted_at IS NULL AND i.deleted_at IS NULL
	`, attID).Scan(&itemID, &chID, &threadID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	wfJSON := ""
	if len(u.Waveform) > 0 {
		if b, err := json.Marshal(u.Waveform); err == nil {
			wfJSON = string(b)
		}
	}
	metaJSON := ""
	if len(u.Metadata) > 0 {
		if b, err := json.Marshal(u.Metadata); err == nil {
			metaJSON = string(b)
		}
	}

	file := model.Attachment{ID: attID, Metadata: u.Metadata}
	err = tx.QueryRowContext(ctx, `
		UPDATE attachments
		SET kind = COALESCE(NULLIF(?, ''), kind),
		    mime_type = COALESCE(NULLIF(?, ''), mime_type),
		    width = COALESCE(?, width),
		    height = COALESCE(?, height),
		    duration_ms = COALESCE(?, duration_ms),
		    sample_rate = COALESCE(?, sample_rate),
		    bit_depth = COALESCE(?, bit_depth),
		    audio_channels = COALESCE(?, audio_channels),
		    thumb_path = CASE WHEN ? != '' THEN ? ELSE thumb_path END,
		    sprite_path = CASE WHEN ? != '' THEN ? ELSE sprite_path END,
		    sprite_frames = COALESCE(?, sprite_frames),
		    waveform_json = CASE WHEN ? != '' THEN ? ELSE waveform_json END,
		    metadata_json = CASE
		        WHEN ? = '' THEN metadata_json
		        WHEN json_valid(metadata_json) AND (kind = 'image' OR json_type(metadata_json,'$.source_platform') IS NOT NULL) THEN json_patch(metadata_json, ?)
		        ELSE ? END
		WHERE id = ? RETURNING filename, mime_type
	`, u.Kind, u.MimeType, u.Width, u.Height, u.DurationMs, u.SampleRate, u.BitDepth, u.AudioChannels,
		u.ThumbPath, u.ThumbPath, u.SpritePath, u.SpritePath, u.SpriteFrames, wfJSON, wfJSON, metaJSON, metaJSON, metaJSON, attID).
		Scan(&file.Filename, &file.MimeType)
	if err != nil {
		return nil, err
	}
	if err := syncFileTypeTx(ctx, tx, &file); err != nil {
		return nil, err
	}
	if err := indexFiles(ctx, tx, "a.id = ?", attID); err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	seq, err := d.nextSeqTx(ctx, tx)
	if err != nil {
		return nil, err
	}
	_, _ = tx.ExecContext(ctx, `UPDATE items SET seq = ?, updated_at = ? WHERE id = ?`, seq, now.Format(time.RFC3339Nano), itemID)

	var tidPtr *string
	if threadID.Valid {
		v := threadID.String
		tidPtr = &v
	}
	ev := &model.Event{
		Seq:       seq,
		Type:      "attachment.ready",
		ChannelID: chID,
		ThreadID:  tidPtr,
		ItemID:    itemID,
		ActorID:   "system:media",
		Timestamp: now,
		Payload:   map[string]any{"attachment_id": attID, "item_id": itemID},
	}
	if err := d.appendEventTx(ctx, tx, ev); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return ev, nil
}

// SaveAttachmentMetadata persists lazily extracted structured metadata and any newly probed dimensions/audio fields.
func (d *DB) SaveAttachmentMetadata(ctx context.Context, attID string, u MediaMetaUpdate) error {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	metaJSON := "{}"
	if len(u.Metadata) > 0 {
		if b, err := json.Marshal(u.Metadata); err == nil {
			metaJSON = string(b)
		}
	}
	file := model.Attachment{ID: attID, Metadata: u.Metadata}
	err = tx.QueryRowContext(ctx, `
		UPDATE attachments
		SET width = COALESCE(?, width),
		    height = COALESCE(?, height),
		    duration_ms = COALESCE(?, duration_ms),
		    sample_rate = COALESCE(?, sample_rate),
		    bit_depth = COALESCE(?, bit_depth),
		    audio_channels = COALESCE(?, audio_channels),
		    metadata_json = CASE WHEN json_valid(metadata_json) AND (kind = 'image' OR json_type(metadata_json,'$.source_platform') IS NOT NULL)
		        THEN json_patch(metadata_json, ?) ELSE ? END
		WHERE id = ? AND deleted_at IS NULL RETURNING filename, mime_type
	`, u.Width, u.Height, u.DurationMs, u.SampleRate, u.BitDepth, u.AudioChannels, metaJSON, metaJSON, attID).
		Scan(&file.Filename, &file.MimeType)
	if err == sql.ErrNoRows {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if err := syncFileTypeTx(ctx, tx, &file); err != nil {
		return err
	}
	if err := indexFiles(ctx, tx, "a.id = ?", attID); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *DB) UpdateAttachmentExtractedText(ctx context.Context, attID, text, actorID string) (*model.Event, error) {
	return d.UpdateAttachmentTranscript(ctx, attID, text, nil, actorID)
}

func (d *DB) UpdateAttachmentTranscript(ctx context.Context, attID, text string, cues []model.TranscriptCue, actorID string) (*model.Event, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var itemID, chID string
	err = tx.QueryRowContext(ctx, `SELECT a.item_id, i.channel_id FROM attachments a JOIN items i ON i.id = a.item_id WHERE a.id = ? AND a.deleted_at IS NULL AND i.deleted_at IS NULL`, attID).Scan(&itemID, &chID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	if _, err := tx.ExecContext(ctx, `UPDATE attachments SET extracted_text = ?, transcript_cues_json = ? WHERE id = ?`, text, encodeCues(cues), attID); err != nil {
		return nil, err
	}
	if err := d.reindexItemTx(ctx, tx, itemID); err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	seq, err := d.nextSeqTx(ctx, tx)
	if err != nil {
		return nil, err
	}
	ev := &model.Event{
		Seq:       seq,
		Type:      "attachment.indexed",
		ChannelID: chID,
		ItemID:    itemID,
		ActorID:   actorID,
		Timestamp: now,
		Payload:   map[string]string{"attachment_id": attID, "item_id": itemID},
	}
	if err := d.appendEventTx(ctx, tx, ev); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return ev, nil
}

type LinkMatch struct {
	ItemID       string   `json:"item_id"`
	ChannelSlug  string   `json:"channel_slug"`
	ChannelName  string   `json:"channel_name"`
	CreatedAt    string   `json:"created_at"`
	Body         string   `json:"body"`
	Tags         []string `json:"tags"`
	Title        string   `json:"title"`
	URL          string   `json:"url"`
	ReadableCopy bool     `json:"readable_copy"`
}

type urlPurpose uint8

const (
	savedPage urlPurpose = iota
	browserTab
)

func webURLKey(raw string, purpose urlPurpose) (host, key string) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return "", ""
	}
	host = strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	if host == "" {
		return "", ""
	}
	port := u.Port()
	if u.Scheme == "http" && port == "80" || u.Scheme == "https" && port == "443" {
		port = ""
	}
	query := u.Query()
	for name := range query {
		k := strings.ToLower(name)
		if strings.HasPrefix(k, "utm_") || k == "fbclid" || k == "gclid" || k == "igshid" || (purpose == savedPage && (k == "s" || k == "t")) {
			query.Del(name)
		}
	}
	key = host + ":" + port + strings.TrimRight(u.EscapedPath(), "/") + "?" + query.Encode()
	// A browser session can contain distinct application routes on the same page.
	if purpose == browserTab && (strings.Contains(u.EscapedFragment(), "/") || strings.HasPrefix(u.Fragment, "!") || host == "mail.google.com") {
		key += "#" + u.EscapedFragment()
	}
	return host, key
}

// LookupLink narrows by host in the existing FTS index, then compares complete
// URLs. A host match in prose or in an archived article alone is insufficient.
func (d *DB) LookupLink(ctx context.Context, raw string, channels []string) ([]LinkMatch, error) {
	host, key := webURLKey(raw, savedPage)
	if key == "" || len(raw) > 16384 {
		return nil, fmt.Errorf("%w: expected an HTTP or HTTPS URL", ErrInvalidInput)
	}
	query := `SELECT i.id, c.slug, c.name, i.created_at, i.body,
		(SELECT json_group_array(json_array(url,canonical_url,title,CASE WHEN trim(article_text)<>'' OR trim(article_markdown)<>'' THEN '1' ELSE '' END)) FROM link_embeds WHERE item_id=i.id),
		(SELECT json_group_array(t.name ORDER BY t.name) FROM item_tags it JOIN tags t ON t.id=it.tag_id WHERE it.item_id=i.id)
		FROM items_fts f JOIN items i ON i.id=f.item_id JOIN channels c ON c.id=i.channel_id
		WHERE i.deleted_at IS NULL AND items_fts MATCH ?`
	args := []any{`{body link_text} : "` + strings.ReplaceAll(normalizeSearchText(host), `"`, `""`) + `"`}
	if channels != nil {
		filter, values, err := itemIDFilter(channels)
		if err != nil {
			return nil, err
		}
		query += " AND c.slug IN " + filter
		args = append(args, values...)
	}
	rows, err := d.sql.QueryContext(ctx, query+" ORDER BY i.created_at DESC, i.id DESC", args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	matches := []LinkMatch{}
	for len(matches) < 10 && rows.Next() {
		var m LinkMatch
		var linksJSON, tagsJSON string
		if err := rows.Scan(&m.ItemID, &m.ChannelSlug, &m.ChannelName, &m.CreatedAt, &m.Body, &linksJSON, &tagsJSON); err != nil {
			return nil, err
		}
		var links [][4]string
		if err := json.Unmarshal([]byte(linksJSON), &links); err != nil {
			return nil, err
		}
		for _, link := range links {
			_, original := webURLKey(link[0], savedPage)
			_, canonical := webURLKey(link[1], savedPage)
			if key == original || key == canonical {
				if m.URL == "" {
					m.URL, m.Title = link[0], link[2]
				}
				if link[3] == "1" {
					m.ReadableCopy = true
				}
			}
		}
		if m.URL == "" {
			for _, bodyURL := range ExtractURLs(m.Body) {
				if _, candidate := webURLKey(bodyURL, savedPage); candidate == key {
					m.URL = bodyURL
					break
				}
			}
		}
		if m.URL != "" {
			if err := json.Unmarshal([]byte(tagsJSON), &m.Tags); err != nil {
				return nil, err
			}
			matches = append(matches, m)
		}
	}
	return matches, rows.Err()
}

func (d *DB) ListPendingLinks(ctx context.Context, limit int) ([]model.LinkEmbed, error) {
	if limit <= 0 {
		limit = 20
	}
	rows, err := d.sql.QueryContext(ctx, `
		SELECT id, item_id, url, domain, status, created_at
		FROM link_embeds WHERE status = 'pending' ORDER BY created_at ASC LIMIT ?
	`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []model.LinkEmbed
	for rows.Next() {
		var l model.LinkEmbed
		var createdAt string
		if err := rows.Scan(&l.ID, &l.ItemID, &l.URL, &l.Domain, &l.Status, &createdAt); err != nil {
			return nil, err
		}
		l.CreatedAt = parseTime(createdAt)
		out = append(out, l)
	}
	return out, rows.Err()
}

func (d *DB) UpdateLinkEmbed(ctx context.Context, id, canonicalURL, domain, title, desc, imgHash, favHash, status string) (*model.Event, error) {
	return d.UpdateLinkEmbedWithArticle(ctx, id, canonicalURL, domain, title, desc, imgHash, favHash, "", "", status)
}

func (d *DB) UpdateLinkEmbedWithArticle(ctx context.Context, id, canonicalURL, domain, title, desc, imgHash, favHash, articleMarkdown, articleText, status string) (*model.Event, error) {
	return d.MergeLinkEmbed(ctx, model.LinkEmbed{ID: id, CanonicalURL: canonicalURL, Domain: domain, Title: title,
		Description: desc, ImageBlobHash: imgHash, FaviconHash: favHash, ArticleMarkdown: articleMarkdown, ArticleText: articleText, Status: status})
}

func (d *DB) MergeLinkEmbed(ctx context.Context, link model.LinkEmbed) (*model.Event, error) {
	return d.updateLink(ctx, link, mergeLink)
}

type linkUpdateMode int

const (
	mergeLink linkUpdateMode = iota
	finishUnfurl
	replaceLink
)

// FinishUnfurl discards stale page metadata if a platform worker already archived the link.
func (d *DB) FinishUnfurl(ctx context.Context, link model.LinkEmbed) (*model.Event, error) {
	return d.updateLink(ctx, link, finishUnfurl)
}

func (d *DB) SetArchivedLink(ctx context.Context, link model.LinkEmbed) (*model.Event, error) {
	link.Status = "ready"
	return d.updateLink(ctx, link, replaceLink)
}

func (d *DB) updateLink(ctx context.Context, l model.LinkEmbed, mode linkUpdateMode) (*model.Event, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var itemID, chID, currentStatus string
	var threadID sql.NullString
	err = tx.QueryRowContext(ctx, `
		SELECT l.item_id, i.channel_id, i.thread_id, l.status
		FROM link_embeds l JOIN items i ON i.id = l.item_id
		WHERE l.id = ?
	`, l.ID).Scan(&itemID, &chID, &threadID, &currentStatus)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}

	if mode == finishUnfurl && currentStatus != "pending" {
		return nil, nil
	}
	actorID := "system:unfurl"
	hydratedInt := 0
	if l.MediaHydrated {
		hydratedInt = 1
	}
	if mode == replaceLink {
		actorID = "system:xdl"
		_, err = tx.ExecContext(ctx, `
			UPDATE link_embeds SET canonical_url = ?, domain = ?, title = ?, description = ?,
				image_blob_hash = ?, favicon_hash = ?, article_markdown = ?, article_text = ?,
				archive_version = ?, capture_mode = ?, media_hydrated = ?, status = ?
			WHERE id = ?
		`, l.CanonicalURL, l.Domain, l.Title, l.Description, l.ImageBlobHash, l.FaviconHash, l.ArticleMarkdown, l.ArticleText, l.ArchiveVersion, l.CaptureMode, hydratedInt, l.Status, l.ID)
	} else {
		_, err = tx.ExecContext(ctx, `
		UPDATE link_embeds
		SET canonical_url = CASE WHEN ? != '' THEN ? ELSE canonical_url END,
		    domain = COALESCE(NULLIF(?, ''), domain),
		    title = CASE WHEN ? != '' THEN ? ELSE title END,
		    description = CASE WHEN ? != '' THEN ? ELSE description END,
		    image_blob_hash = CASE WHEN ? != '' THEN ? ELSE image_blob_hash END,
		    favicon_hash = CASE WHEN ? != '' THEN ? ELSE favicon_hash END,
		    article_markdown = CASE WHEN ? != '' THEN ? ELSE article_markdown END,
		    article_text = CASE WHEN ? != '' THEN ? ELSE article_text END,
		    archive_version = CASE WHEN ? > 0 THEN ? ELSE archive_version END,
		    capture_mode = CASE WHEN ? != '' THEN ? ELSE capture_mode END,
		    media_hydrated = CASE WHEN ? != 0 THEN 1 ELSE media_hydrated END,
		    status = ?
		WHERE id = ?
	`, l.CanonicalURL, l.CanonicalURL, l.Domain, l.Title, l.Title, l.Description, l.Description, l.ImageBlobHash, l.ImageBlobHash,
			l.FaviconHash, l.FaviconHash, l.ArticleMarkdown, l.ArticleMarkdown, l.ArticleText, l.ArticleText,
			l.ArchiveVersion, l.ArchiveVersion, l.CaptureMode, l.CaptureMode, hydratedInt, l.Status, l.ID)
	}
	if err != nil {
		return nil, err
	}
	if mode == replaceLink {
		if _, err := tx.ExecContext(ctx, `DELETE FROM link_embed_media WHERE link_id = ?`, l.ID); err != nil {
			return nil, err
		}
	}
	if len(l.Media) > 0 {
		if err := upsertLinkMediaTx(ctx, tx, l.ID, l.Media, time.Now().UTC()); err != nil {
			return nil, err
		}
	}

	if err := d.reindexItemTx(ctx, tx, itemID); err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	seq, err := d.nextSeqTx(ctx, tx)
	if err != nil {
		return nil, err
	}
	_, _ = tx.ExecContext(ctx, `UPDATE items SET seq = ?, updated_at = ? WHERE id = ?`, seq, now.Format(time.RFC3339Nano), itemID)

	var tidPtr *string
	if threadID.Valid {
		v := threadID.String
		tidPtr = &v
	}
	ev := &model.Event{
		Seq:       seq,
		Type:      "link.ready",
		ChannelID: chID,
		ThreadID:  tidPtr,
		ItemID:    itemID,
		ActorID:   actorID,
		Timestamp: now,
		Payload:   map[string]string{"link_id": l.ID, "item_id": itemID, "status": l.Status},
	}
	if err := d.appendEventTx(ctx, tx, ev); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return ev, nil
}

func hydrateLinkMedia(ctx context.Context, q sqlQueryer, linksByID map[string]*model.LinkEmbed, linkIDs []string) error {
	if len(linkIDs) == 0 {
		return nil
	}
	inClause, args, err := itemIDFilter(linkIDs)
	if err != nil {
		return err
	}
	rows, err := q.QueryContext(ctx, `
		SELECT link_id, url, blob_hash, mime_type, width, height, size_bytes, transparent
		FROM link_embed_media
		WHERE link_id IN `+inClause+`
		ORDER BY created_at ASC, url ASC
	`, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var linkID string
		var m model.LinkMedia
		var transparent int
		if err := rows.Scan(&linkID, &m.URL, &m.BlobHash, &m.MimeType, &m.Width, &m.Height, &m.SizeBytes, &transparent); err != nil {
			return err
		}
		if m.BlobHash == "" {
			continue
		}
		m.BlobURL = "/api/v1/blobs/" + m.BlobHash
		m.Transparent = transparent != 0
		if lk, ok := linksByID[linkID]; ok {
			switch {
			case IsVisualBundleURL(m.URL):
				lk.VisualBundleURL = m.BlobURL
			case IsVisualStyleURL(m.URL):
				lk.VisualStyleURL = m.BlobURL
			default:
				lk.Media = append(lk.Media, m)
			}
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, lk := range linksByID {
		lk.Omissions = ParseArticleOmissions(*lk)
	}
	return nil
}

func upsertLinkMediaTx(ctx context.Context, tx *sql.Tx, linkID string, media []model.LinkMedia, now time.Time) error {
	stamp := formatSortableTime(now)
	for _, m := range media {
		if m.URL == "" || m.BlobHash == "" {
			continue
		}
		tr := 0
		if m.Transparent {
			tr = 1
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO link_embed_media (link_id, url, blob_hash, mime_type, width, height, size_bytes, transparent, created_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT(link_id, url) DO UPDATE SET
				blob_hash = excluded.blob_hash,
				mime_type = excluded.mime_type,
				width = excluded.width,
				height = excluded.height,
				size_bytes = excluded.size_bytes,
				transparent = excluded.transparent
		`, linkID, m.URL, m.BlobHash, m.MimeType, m.Width, m.Height, m.SizeBytes, tr, stamp); err != nil {
			return err
		}
	}
	return nil
}

func (d *DB) GetLinkEmbed(ctx context.Context, id string) (*model.LinkEmbed, error) {
	return d.getLinkEmbedQ(ctx, d.sql, id)
}

func (d *DB) getLinkEmbedQ(ctx context.Context, q sqlQueryer, id string) (*model.LinkEmbed, error) {
	var l model.LinkEmbed
	var hydrated int
	var createdAt string
	err := q.QueryRowContext(ctx, `
		SELECT l.id, l.item_id, l.url, l.canonical_url, l.domain, l.title, l.description,
			l.image_blob_hash, l.favicon_hash, l.article_markdown, l.article_text, l.archive_version, l.capture_mode, l.media_hydrated, l.status, l.created_at
		FROM link_embeds l
		JOIN items i ON i.id = l.item_id
		WHERE l.id = ? AND i.deleted_at IS NULL
	`, id).Scan(&l.ID, &l.ItemID, &l.URL, &l.CanonicalURL, &l.Domain,
		&l.Title, &l.Description, &l.ImageBlobHash, &l.FaviconHash, &l.ArticleMarkdown, &l.ArticleText, &l.ArchiveVersion, &l.CaptureMode, &hydrated, &l.Status, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	l.MediaHydrated = hydrated != 0
	if l.ImageBlobHash != "" {
		l.ImageURL = "/api/v1/blobs/" + l.ImageBlobHash
	}
	if l.FaviconHash != "" {
		l.FaviconURL = "/api/v1/blobs/" + l.FaviconHash
	}
	l.CreatedAt = parseTime(createdAt)
	if err := hydrateLinkMedia(ctx, q, map[string]*model.LinkEmbed{l.ID: &l}, []string{l.ID}); err != nil {
		return nil, err
	}
	return &l, nil
}

func (d *DB) SaveLinkEmbedMedia(ctx context.Context, linkID string, media []model.LinkMedia) (*model.LinkEmbed, *model.Event, error) {
	return d.saveLinkEmbedMedia(ctx, linkID, nil, media)
}

// HydrateArticleMedia discards a late download if the archived article changed in flight.
func (d *DB) HydrateArticleMedia(ctx context.Context, linkID, markdown string, media []model.LinkMedia) (*model.LinkEmbed, *model.Event, error) {
	return d.saveLinkEmbedMedia(ctx, linkID, &markdown, media)
}

func (d *DB) saveLinkEmbedMedia(ctx context.Context, linkID string, markdown *string, media []model.LinkMedia) (*model.LinkEmbed, *model.Event, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	var itemID, chID, status string
	var threadID sql.NullString
	var current bool
	err = tx.QueryRowContext(ctx, `
		SELECT l.item_id, i.channel_id, i.thread_id, l.status,
			?1 IS NULL OR (l.article_markdown = ?1 AND l.media_hydrated = 0)
		FROM link_embeds l JOIN items i ON i.id = l.item_id
		WHERE l.id = ?2 AND i.deleted_at IS NULL
	`, markdown, linkID).Scan(&itemID, &chID, &threadID, &status, &current)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}

	if !current {
		latest, err := d.getLinkEmbedQ(ctx, tx, linkID)
		return latest, nil, err
	}
	now := time.Now().UTC()
	if err := upsertLinkMediaTx(ctx, tx, linkID, media, now); err != nil {
		return nil, nil, err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE link_embeds SET media_hydrated = 1 WHERE id = ?`, linkID); err != nil {
		return nil, nil, err
	}

	seq, err := d.nextSeqTx(ctx, tx)
	if err != nil {
		return nil, nil, err
	}
	_, _ = tx.ExecContext(ctx, `UPDATE items SET seq = ?, updated_at = ? WHERE id = ?`, seq, now.Format(time.RFC3339Nano), itemID)

	var tidPtr *string
	if threadID.Valid {
		v := threadID.String
		tidPtr = &v
	}
	ev := &model.Event{
		Seq:       seq,
		Type:      "link.ready",
		ChannelID: chID,
		ThreadID:  tidPtr,
		ItemID:    itemID,
		ActorID:   "system:unfurl",
		Timestamp: now,
		Payload:   map[string]string{"link_id": linkID, "item_id": itemID, "status": status},
	}
	if err := d.appendEventTx(ctx, tx, ev); err != nil {
		return nil, nil, err
	}
	updated, err := d.getLinkEmbedQ(ctx, tx, linkID)
	if err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return updated, ev, nil
}

// --- Tags ---

const tagAssignments = `
	SELECT item_id, tag_id, source FROM item_tags
	UNION ALL
	SELECT a.item_id, at.tag_id, at.source FROM attachment_tags at JOIN attachments a ON a.id = at.attachment_id AND a.deleted_at IS NULL`

const taggedItemFilter = `i.id IN (
	SELECT item_id FROM (` + tagAssignments + `) WHERE tag_id IN (SELECT id FROM tags WHERE wzyrm_lower(name) = ?)
)`

func hasTag(tags []model.Tag, name string) bool {
	normName := normalizeSearchText(name)
	return slices.ContainsFunc(tags, func(t model.Tag) bool {
		return strings.EqualFold(normalizeSearchText(t.Name), normName)
	})
}

func matchSingleTag(items []model.Item, name string) {
	for i := range items {
		item := &items[i]
		if hasTag(item.Tags, name) {
			continue
		}
		for _, file := range item.Attachments {
			if hasTag(file.Tags, name) {
				item.MatchedAttachmentIDs = append(item.MatchedAttachmentIDs, file.ID)
			}
		}
	}
}

func (d *DB) ListTags(ctx context.Context) ([]model.Tag, error) {
	// The item index already has one row per (tag, post). Only file tags need
	// deduplication, and a tag on the parent takes precedence over its files.
	rows, err := d.sql.QueryContext(ctx, `
		SELECT t.id, t.name, SUM(counts.cnt) AS total
		FROM (
			SELECT it.tag_id, COUNT(*) AS cnt
			FROM item_tags it INDEXED BY idx_item_tags_tag_item
			CROSS JOIN items i INDEXED BY idx_items_active_date
			WHERE i.id = it.item_id AND i.deleted_at IS NULL
			GROUP BY it.tag_id
			UNION ALL
			SELECT at.tag_id, COUNT(DISTINCT a.item_id)
			FROM attachment_tags at NOT INDEXED
			CROSS JOIN attachments a ON a.id = at.attachment_id AND a.deleted_at IS NULL
			LEFT JOIN item_tags it ON it.item_id = a.item_id AND it.tag_id = at.tag_id
			CROSS JOIN items i INDEXED BY idx_items_active_date
			WHERE i.id = a.item_id AND i.deleted_at IS NULL AND it.item_id IS NULL
			GROUP BY at.tag_id
		) counts
		JOIN tags t ON t.id = counts.tag_id
		GROUP BY t.id
		ORDER BY total DESC, t.name ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.Tag, 0)
	for rows.Next() {
		var t model.Tag
		if err := rows.Scan(&t.ID, &t.Name, &t.Count); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (d *DB) ModifyItemTags(ctx context.Context, itemID string, addTags, removeTags []string, source, actorID string, scopes ...string) (*model.Item, *model.Event, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	var chID, metaJSON string
	var threadID sql.NullString
	err = tx.QueryRowContext(ctx, `SELECT channel_id, thread_id, metadata_json FROM items WHERE id = ? AND deleted_at IS NULL`, itemID).Scan(&chID, &threadID, &metaJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}

	if err := checkChannelWriteTx(ctx, tx, scopes, chID); err != nil {
		return nil, nil, err
	}
	now := time.Now().UTC()
	if source == "" {
		source = "manual"
	}
	var addedNames, removedNames []string
	for _, raw := range addTags {
		name := normalizeTag(raw)
		if name == "" {
			continue
		}
		if err := d.attachTagTx(ctx, tx, itemID, name, source, now); err != nil {
			return nil, nil, err
		}
		addedNames = append(addedNames, name)
	}
	for _, raw := range removeTags {
		name := normalizeTag(raw)
		if name == "" {
			continue
		}
		_, _ = tx.ExecContext(ctx, `
			DELETE FROM item_tags WHERE item_id = ? AND tag_id IN (SELECT id FROM tags WHERE name = ? COLLATE NOCASE)
		`, itemID, name)
		removedNames = append(removedNames, name)
	}

	// Persist dismissed tags in item metadata so later enrichments (unfurl/OCR) never re-add removed auto-tags.
	if source != "auto" && (len(removedNames) > 0 || len(addedNames) > 0) {
		meta := make(map[string]any)
		if strings.TrimSpace(metaJSON) != "" {
			_ = json.Unmarshal([]byte(metaJSON), &meta)
		}
		dismissed := make(map[string]bool)
		if rawList, ok := meta["dismissed_auto_tags"].([]any); ok {
			for _, el := range rawList {
				if s, ok := el.(string); ok && s != "" {
					dismissed[strings.ToLower(s)] = true
				}
			}
		}
		changed := false
		for _, n := range removedNames {
			if !dismissed[n] {
				dismissed[n] = true
				changed = true
			}
		}
		for _, n := range addedNames {
			if dismissed[n] {
				delete(dismissed, n)
				changed = true
			}
		}
		if changed {
			if len(dismissed) == 0 {
				delete(meta, "dismissed_auto_tags")
			} else {
				list := make([]string, 0, len(dismissed))
				for k := range dismissed {
					list = append(list, k)
				}
				meta["dismissed_auto_tags"] = list
			}
			if b, err := json.Marshal(meta); err == nil {
				_, _ = tx.ExecContext(ctx, `UPDATE items SET metadata_json = ? WHERE id = ?`, string(b), itemID)
			}
		}
	}

	if err := d.reindexItemTx(ctx, tx, itemID); err != nil {
		return nil, nil, err
	}

	seq, err := d.nextSeqTx(ctx, tx)
	if err != nil {
		return nil, nil, err
	}
	_, _ = tx.ExecContext(ctx, `UPDATE items SET seq = ?, updated_at = ? WHERE id = ?`, seq, now.Format(time.RFC3339Nano), itemID)

	updated, err := d.getItemQ(ctx, tx, itemID)
	if err != nil {
		return nil, nil, err
	}

	var tidPtr *string
	if threadID.Valid {
		v := threadID.String
		tidPtr = &v
	}
	ev := &model.Event{
		Seq:       seq,
		Type:      "item.tagged",
		ChannelID: chID,
		ThreadID:  tidPtr,
		ItemID:    itemID,
		ActorID:   actorID,
		Timestamp: now,
		Payload:   updated,
	}
	if err := d.appendEventTx(ctx, tx, ev); err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return updated, ev, nil
}

// --- Upload Sessions ---

func (d *DB) CreateUploadSession(ctx context.Context, filename, mimeType string, totalSize int64, tempPath string) (*model.UploadSession, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	now := time.Now().UTC()
	u := &model.UploadSession{
		ID:        d.NewID(),
		Filename:  filename,
		MimeType:  mimeType,
		TotalSize: totalSize,
		TempPath:  tempPath,
		Status:    "open",
		CreatedAt: now,
	}
	_, err := d.sql.ExecContext(ctx, `
		INSERT INTO upload_sessions (id, filename, mime_type, total_size, received_bytes, temp_path, status, created_at)
		VALUES (?, ?, ?, ?, 0, ?, 'open', ?)
	`, u.ID, u.Filename, u.MimeType, u.TotalSize, u.TempPath, now.Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	return u, nil
}

func (d *DB) CompletedUploads(ctx context.Context, ids []string) ([]model.UploadSession, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	data, _ := json.Marshal(ids)
	rows, err := d.sql.QueryContext(ctx, `
		SELECT u.id, u.filename, u.mime_type, u.sha256, u.received_bytes,
		       CASE WHEN u.status='staged' THEN u.temp_path ELSE '' END
		FROM json_each(?) j JOIN upload_sessions u ON u.id=j.value AND u.status IN ('complete','staged')
		ORDER BY j.key`, string(data))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]model.UploadSession, 0, len(ids))
	for rows.Next() {
		var u model.UploadSession
		if err := rows.Scan(&u.ID, &u.Filename, &u.MimeType, &u.SHA256, &u.ReceivedBytes, &u.TempPath); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if len(out) != len(ids) {
		return nil, fmt.Errorf("%w: upload session not found or incomplete", ErrInvalidInput)
	}
	return out, nil
}

func (d *DB) GetUploadSession(ctx context.Context, id string) (*model.UploadSession, error) {
	var u model.UploadSession
	var createdAt string
	err := d.sql.QueryRowContext(ctx, `
		SELECT id, filename, mime_type, total_size, received_bytes, temp_path, sha256, status, created_at
		FROM upload_sessions WHERE id = ?
	`, id).Scan(&u.ID, &u.Filename, &u.MimeType, &u.TotalSize, &u.ReceivedBytes, &u.TempPath, &u.SHA256, &u.Status, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	u.CreatedAt = parseTime(createdAt)
	// Both states are complete to clients. Only staged sessions still need placement.
	switch u.Status {
	case "staged":
		u.Status = "complete"
	case "complete":
		u.TempPath = ""
	}
	return &u, nil
}

func (d *DB) UpdateUploadProgress(ctx context.Context, id string, receivedBytes int64) error {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	_, err := d.sql.ExecContext(ctx, `UPDATE upload_sessions SET received_bytes = ? WHERE id = ?`, receivedBytes, id)
	return err
}

func (d *DB) CompleteUploadSession(ctx context.Context, id, sha256Hex string, receivedBytes int64) error {
	return d.finishUploadSession(ctx, id, sha256Hex, receivedBytes, "complete")
}

func (d *DB) StageUploadSession(ctx context.Context, id, sha256Hex string, receivedBytes int64) error {
	return d.finishUploadSession(ctx, id, sha256Hex, receivedBytes, "staged")
}

func (d *DB) finishUploadSession(ctx context.Context, id, sha256Hex string, receivedBytes int64, status string) error {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	_, err := d.sql.ExecContext(ctx, `UPDATE upload_sessions SET status = ?, sha256 = ?, received_bytes = ? WHERE id = ?`,
		status, sha256Hex, receivedBytes, id)
	return err
}

// --- Events & Sync ---

func (d *DB) ListEventsSince(ctx context.Context, sinceSeq int64, channelID string, limit int) ([]model.Event, error) {
	var channels []string
	if channelID != "" {
		channels = []string{channelID}
	}
	return d.ListEventRange(ctx, sinceSeq, 0, channels, limit)
}

// ListEventRange returns the next ordered page in (after, through]. Zero leaves the upper end open.
func (d *DB) ListEventRange(ctx context.Context, after, through int64, channels []string, limit int) ([]model.Event, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	q := `SELECT seq, type, channel_id, thread_id, item_id, actor_id, payload_json, created_at
	      FROM events WHERE seq > ?`
	args := []any{after}
	if through > 0 {
		q += " AND seq <= ?"
		args = append(args, through)
	}
	if len(channels) > 0 {
		filter, values, err := itemIDFilter(channels)
		if err != nil {
			return nil, err
		}
		q += " AND channel_id IN " + filter
		args = append(args, values...)
	}
	rows, err := d.sql.QueryContext(ctx, q+" ORDER BY seq ASC LIMIT ?", append(args, limit)...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.Event, 0)
	for rows.Next() {
		var ev model.Event
		var tid sql.NullString
		var payloadJSON, createdAt string
		if err := rows.Scan(&ev.Seq, &ev.Type, &ev.ChannelID, &tid, &ev.ItemID, &ev.ActorID, &payloadJSON, &createdAt); err != nil {
			return nil, err
		}
		if tid.Valid {
			v := tid.String
			ev.ThreadID = &v
		}
		var payload any
		if err := json.Unmarshal([]byte(payloadJSON), &payload); err == nil {
			ev.Payload = payload
		}
		ev.Timestamp = parseTime(createdAt)
		out = append(out, ev)
	}
	return out, rows.Err()
}

// ListItemsSince returns one page of changes and the last sequence safe to acknowledge.
func (d *DB) ListItemsSince(ctx context.Context, sinceSeq int64, limit int) ([]model.Item, []string, int64, error) {
	if limit <= 0 || limit > 500 {
		limit = 250
	}
	tx, err := d.sql.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, nil, 0, err
	}
	defer tx.Rollback()

	// Purge keeps deletion events after removing the item. A restored item
	// supersedes all its older deletions.
	rows, err := tx.QueryContext(ctx, `
		SELECT seq, CASE WHEN deleted_at IS NULL THEN '' ELSE id END FROM items WHERE seq > ?1
		UNION ALL
		SELECT MAX(e.seq), e.item_id FROM events e
		WHERE e.seq > ?1 AND e.type = 'item.deleted'
		  AND NOT EXISTS (SELECT 1 FROM items WHERE id=e.item_id)
		GROUP BY e.item_id
		ORDER BY 1 LIMIT ?2`, sinceSeq, limit+1)
	if err != nil {
		return nil, nil, 0, err
	}
	defer rows.Close()
	deletedIDs := make([]string, 0)
	var cursor int64
	var count int
	for rows.Next() {
		count++
		if count > limit {
			break
		}
		var id string
		if err := rows.Scan(&cursor, &id); err != nil {
			return nil, nil, 0, err
		}
		if id != "" {
			deletedIDs = append(deletedIDs, id)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, 0, err
	}
	if count <= limit {
		if err := tx.QueryRowContext(ctx, "SELECT value FROM meta WHERE key='seq'").Scan(&cursor); err != nil {
			return nil, nil, 0, err
		}
	}
	items, err := d.queryAndHydrateItemsQ(ctx, tx, `
		SELECT `+itemSelectColumns+`
		FROM items i JOIN channels c ON c.id = i.channel_id
		WHERE i.seq > ? AND i.seq <= ? AND i.deleted_at IS NULL
		ORDER BY i.seq`, []any{sinceSeq, cursor}, limit, true)
	return items, deletedIDs, cursor, err
}
