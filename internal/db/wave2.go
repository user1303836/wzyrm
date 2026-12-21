package db

import (
	"bytes"
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
)

func renameChannelReferences(ctx context.Context, tx *sql.Tx, oldSlug, newSlug string) error {
	rules, err := listRoutingRulesTx(ctx, tx)
	if err != nil {
		return err
	}
	for _, rule := range rules {
		match := renameChannelList(rule.MatchChannel, oldSlug, newSlug)
		action := rule.ActionChannelSlug
		if strings.EqualFold(action, oldSlug) {
			action = newSlug
		}
		if match != rule.MatchChannel || action != rule.ActionChannelSlug {
			if _, err := tx.ExecContext(ctx, `UPDATE routing_rules SET match_channel = ?, action_channel_slug = ? WHERE id = ?`, match, action, rule.ID); err != nil {
				return err
			}
		}
	}

	views, err := listSavedViews(ctx, tx)
	if err != nil {
		return err
	}
	for _, view := range views {
		query := renameSearchChannel(view.Query, oldSlug, newSlug)
		if query != view.Query {
			if _, err := tx.ExecContext(ctx, `UPDATE saved_views SET query = ? WHERE id = ?`, query, view.ID); err != nil {
				return err
			}
		}
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE user_prefs SET value_json = json_quote(?), updated_at = ?
		WHERE key = 'last_channel' AND value_json = json_quote(?)`, newSlug, time.Now().UTC().Format(time.RFC3339Nano), oldSlug); err != nil {
		return err
	}
	for _, prefix := range []string{"items:write:", "items:read:", "channels:read:"} {
		_, err = tx.ExecContext(ctx, `
		UPDATE api_tokens SET scopes_json = (
			SELECT json_group_array(CASE value WHEN ?1 THEN ?2 ELSE value END)
			FROM json_each(scopes_json)
		) WHERE EXISTS (SELECT 1 FROM json_each(scopes_json) WHERE value = ?1)`,
			prefix+oldSlug, prefix+newSlug)
		if err != nil {
			return err
		}
	}
	return nil
}

func (d *DB) ListSavedViews(ctx context.Context) ([]model.SavedView, error) {
	return listSavedViews(ctx, d.sql)
}

func listSavedViews(ctx context.Context, q sqlQueryer) ([]model.SavedView, error) {
	rows, err := q.QueryContext(ctx, `
		SELECT id, name, icon, query, COALESCE(view_state_json, 'null'), position, created_at
		FROM saved_views LEFT JOIN saved_view_states ON view_id = saved_views.id
		ORDER BY position ASC, created_at ASC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.SavedView, 0)
	for rows.Next() {
		var v model.SavedView
		var state []byte
		var createdAt string
		if err := rows.Scan(&v.ID, &v.Name, &v.Icon, &v.Query, &state, &v.Position, &createdAt); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(state, &v.ViewState); err != nil {
			return nil, fmt.Errorf("decode saved view %s: %w", v.ID, err)
		}
		v.CreatedAt = parseTime(createdAt)
		out = append(out, v)
	}
	return out, rows.Err()
}

func saveViewState(ctx context.Context, tx *sql.Tx, id string, state *model.SavedViewState) error {
	if state == nil {
		return nil
	}
	if !slices.Contains([]string{"", "stream", "grid", "list", "semantic"}, state.ViewMode) ||
		!slices.Contains([]string{"", "all", "image", "video", "audio", "link", "file", "tab_dump", "note"}, state.TypeFilter) ||
		!slices.Contains([]string{"", "newest", "oldest", "relevance"}, state.Sort) ||
		!slices.Contains([]string{"", "compact", "standard", "large"}, state.GridDensity) ||
		!slices.Contains([]string{"", "square", "justified"}, state.ContactLayout) ||
		!slices.Contains([]string{"", "tight", "comfortable"}, state.ContactSpacing) ||
		(state.TileSize != nil && (*state.TileSize < 110 || *state.TileSize > 340)) {
		return fmt.Errorf("%w: invalid saved view options", ErrInvalidInput)
	}
	if sort := state.FilesSort; sort != nil && (!slices.Contains([]string{"name", "kind", "size", "channel", "saved"}, sort.Key) ||
		!slices.Contains([]string{"asc", "desc"}, sort.Dir)) {
		return fmt.Errorf("%w: invalid saved file sort", ErrInvalidInput)
	}
	if f := state.DateFilter; f != nil {
		validDay := func(day string) bool {
			_, err := time.Parse(time.DateOnly, day)
			return err == nil && !strings.HasPrefix(day, "0000")
		}
		valid := false
		switch f.Mode {
		case "range":
			valid = validDay(f.From) && validDay(f.To) && f.From <= f.To &&
				slices.Contains([]string{"", "7d", "30d", "month"}, f.Preset)
		case "exact":
			valid = validDay(f.From) && f.To == "" && (f.Preset == "" || f.Preset == "today")
		case "after":
			valid = validDay(f.From) && f.To == "" && f.Preset == ""
		case "before":
			valid = validDay(f.To) && f.From == "" && f.Preset == ""
		}
		if !valid {
			return fmt.Errorf("%w: invalid saved date filter", ErrInvalidInput)
		}
	}
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO saved_view_states (view_id, view_state_json)
		SELECT id, ? FROM saved_views WHERE id = ?
		ON CONFLICT(view_id) DO UPDATE SET view_state_json = excluded.view_state_json
	`, string(data), id)
	return err
}

type CreateSavedViewInput struct {
	Name      string
	Icon      string
	Query     string
	ViewState *model.SavedViewState
	Position  *int
}

func (d *DB) CreateSavedView(ctx context.Context, in CreateSavedViewInput, actorID string) (*model.SavedView, *model.Event, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	name := strings.TrimSpace(in.Name)
	query := strings.TrimSpace(in.Query)
	if name == "" || query == "" {
		return nil, nil, fmt.Errorf("name and query required")
	}

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	pos := 0
	if in.Position != nil {
		pos = *in.Position
	} else {
		var maxPos sql.NullInt64
		_ = tx.QueryRowContext(ctx, `SELECT MAX(position) FROM saved_views`).Scan(&maxPos)
		if maxPos.Valid {
			pos = int(maxPos.Int64) + 1
		}
	}

	now := time.Now().UTC()
	v := &model.SavedView{
		ID:        d.NewID(),
		Name:      name,
		Icon:      strings.TrimSpace(in.Icon),
		Query:     query,
		ViewState: in.ViewState,
		Position:  pos,
		CreatedAt: now,
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT INTO saved_views (id, name, icon, query, position, created_at)
		VALUES (?, ?, ?, ?, ?, ?)
	`, v.ID, v.Name, v.Icon, v.Query, v.Position, now.Format(time.RFC3339Nano)); err != nil {
		return nil, nil, err
	}
	if err := saveViewState(ctx, tx, v.ID, in.ViewState); err != nil {
		return nil, nil, err
	}

	allViews, err := listSavedViews(ctx, tx)
	if err != nil {
		return nil, nil, err
	}
	ev := &model.Event{
		Type:      "views.updated",
		ActorID:   actorID,
		Timestamp: now,
		Payload:   allViews,
	}
	if err := d.appendEventTx(ctx, tx, ev); err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return v, ev, nil
}

type UpdateSavedViewInput struct {
	Name      *string
	Icon      *string
	Query     *string
	ViewState *model.SavedViewState
	Position  *int
}

func (d *DB) UpdateSavedView(ctx context.Context, id string, in UpdateSavedViewInput, actorID string) (*model.SavedView, *model.Event, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	var sets []string
	var args []any
	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		if n == "" {
			return nil, nil, fmt.Errorf("name cannot be empty")
		}
		sets = append(sets, "name = ?")
		args = append(args, n)
	}
	if in.Icon != nil {
		sets = append(sets, "icon = ?")
		args = append(args, strings.TrimSpace(*in.Icon))
	}
	if in.Query != nil {
		q := strings.TrimSpace(*in.Query)
		if q == "" {
			return nil, nil, fmt.Errorf("query cannot be empty")
		}
		sets = append(sets, "query = ?")
		args = append(args, q)
	}
	if in.Position != nil {
		sets = append(sets, "position = ?")
		args = append(args, *in.Position)
	}
	if len(sets) > 0 {
		args = append(args, id)
		res, err := tx.ExecContext(ctx, `UPDATE saved_views SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...)
		if err != nil {
			return nil, nil, err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return nil, nil, ErrNotFound
		}
	}
	if err := saveViewState(ctx, tx, id, in.ViewState); err != nil {
		return nil, nil, err
	}

	allViews, err := listSavedViews(ctx, tx)
	if err != nil {
		return nil, nil, err
	}
	index := slices.IndexFunc(allViews, func(v model.SavedView) bool { return v.ID == id })
	if index == -1 {
		return nil, nil, ErrNotFound
	}
	updated := allViews[index]
	ev := &model.Event{
		Type:      "views.updated",
		ActorID:   actorID,
		Timestamp: time.Now().UTC(),
		Payload:   allViews,
	}
	if err := d.appendEventTx(ctx, tx, ev); err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return &updated, ev, nil
}

func (d *DB) DeleteSavedView(ctx context.Context, id, actorID string) (*model.Event, error) {
	return d.DeleteSavedViewIfCurrent(ctx, id, actorID, nil)
}

func (d *DB) DeleteSavedViewIfCurrent(ctx context.Context, id, actorID string, expected *model.SavedView) (*model.Event, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if expected != nil {
		views, err := listSavedViews(ctx, tx)
		if err != nil {
			return nil, err
		}
		idx := slices.IndexFunc(views, func(v model.SavedView) bool { return v.ID == id })
		if idx == -1 {
			return nil, ErrNotFound
		}
		current := views[idx]
		if current.Name != expected.Name || current.Query != expected.Query || current.Icon != expected.Icon ||
			current.Position != expected.Position || !reflect.DeepEqual(current.ViewState, expected.ViewState) {
			return nil, fmt.Errorf("%w: saved view changed", ErrConflict)
		}
	}

	res, err := tx.ExecContext(ctx, `DELETE FROM saved_views WHERE id = ?`, id)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return nil, ErrNotFound
	}

	allViews, err := listSavedViews(ctx, tx)
	if err != nil {
		return nil, err
	}
	ev := &model.Event{
		Type:      "views.updated",
		ActorID:   actorID,
		Timestamp: time.Now().UTC(),
		Payload:   allViews,
	}
	if err := d.appendEventTx(ctx, tx, ev); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return ev, nil
}

func (d *DB) ListRoutingRules(ctx context.Context) ([]model.RoutingRule, error) {
	rows, err := d.sql.QueryContext(ctx, `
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

func scanRoutingRules(rows *sql.Rows) ([]model.RoutingRule, error) {
	out := make([]model.RoutingRule, 0)
	for rows.Next() {
		var r model.RoutingRule
		var enabled int
		var tagsJSON, createdAt string
		if err := rows.Scan(&r.ID, &r.Name, &enabled, &r.Priority, &r.MatchChannel, &r.MatchDomain,
			&r.MatchKind, &r.MatchExt, &r.MatchContains, &r.ActionChannelSlug, &tagsJSON, &createdAt); err != nil {
			return nil, err
		}
		r.Enabled = enabled != 0
		r.ActionAddTags = make([]string, 0)
		_ = json.Unmarshal([]byte(tagsJSON), &r.ActionAddTags)
		r.CreatedAt = parseTime(createdAt)
		out = append(out, r)
	}
	return out, rows.Err()
}

type CreateRoutingRuleInput struct {
	Name              string
	Enabled           *bool
	Priority          int
	MatchChannel      string
	MatchDomain       string
	MatchKind         string
	MatchExt          string
	MatchContains     string
	ActionChannelSlug string
	ActionAddTags     []string
}

func hasRuleCondition(r model.RoutingRule) bool {
	return r.MatchChannel != "" || r.MatchDomain != "" || r.MatchKind != "" || r.MatchExt != "" || r.MatchContains != ""
}

func validateRoutingRule(r model.RoutingRule) error {
	if !r.Enabled {
		return nil
	}
	if !hasRuleCondition(r) {
		return fmt.Errorf("%w: choose at least one condition", ErrInvalidInput)
	}
	if r.ActionChannelSlug == "" && len(r.ActionAddTags) == 0 {
		return fmt.Errorf("%w: choose a destination or add a tag", ErrInvalidInput)
	}
	return nil
}

func (d *DB) CreateRoutingRule(ctx context.Context, in CreateRoutingRuleInput, actorID string) (*model.RoutingRule, *model.Event, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	name := strings.TrimSpace(in.Name)
	if name == "" {
		return nil, nil, fmt.Errorf("rule name required")
	}

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	enabled := true
	if in.Enabled != nil {
		enabled = *in.Enabled
	}
	enabledInt := 0
	if enabled {
		enabledInt = 1
	}

	tags := normalizeRuleTags(in.ActionAddTags)
	tagsBytes, _ := json.Marshal(tags)
	now := time.Now().UTC()

	r := &model.RoutingRule{
		ID:                d.NewID(),
		Name:              name,
		Enabled:           enabled,
		Priority:          in.Priority,
		MatchChannel:      strings.TrimPrefix(strings.TrimSpace(in.MatchChannel), "#"),
		MatchDomain:       strings.TrimSpace(in.MatchDomain),
		MatchKind:         strings.TrimSpace(in.MatchKind),
		MatchExt:          strings.TrimSpace(in.MatchExt),
		MatchContains:     strings.TrimSpace(in.MatchContains),
		ActionChannelSlug: strings.TrimPrefix(strings.TrimSpace(in.ActionChannelSlug), "#"),
		ActionAddTags:     tags,
		CreatedAt:         now,
	}
	if err := validateRoutingRule(*r); err != nil {
		return nil, nil, err
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO routing_rules (id, name, enabled, priority, match_channel, match_domain, match_kind,
		                           match_ext, match_contains, action_channel_slug, action_add_tags_json, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, r.ID, r.Name, enabledInt, r.Priority, r.MatchChannel, r.MatchDomain, r.MatchKind,
		r.MatchExt, r.MatchContains, r.ActionChannelSlug, string(tagsBytes), now.Format(time.RFC3339Nano)); err != nil {
		return nil, nil, err
	}

	allRules, err := listRoutingRulesTx(ctx, tx)
	if err != nil {
		return nil, nil, err
	}
	ev := &model.Event{
		Type:      "rules.updated",
		ActorID:   actorID,
		Timestamp: now,
		Payload:   allRules,
	}
	if err := d.appendEventTx(ctx, tx, ev); err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return r, ev, nil
}

type UpdateRoutingRuleInput struct {
	Name              *string
	Enabled           *bool
	Priority          *int
	MatchChannel      *string
	MatchDomain       *string
	MatchKind         *string
	MatchExt          *string
	MatchContains     *string
	ActionChannelSlug *string
	ActionAddTags     []string
	SetActionAddTags  bool
}

func (d *DB) UpdateRoutingRule(ctx context.Context, id string, in UpdateRoutingRuleInput, actorID string) (*model.RoutingRule, *model.Event, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	var sets []string
	var args []any
	if in.Name != nil {
		n := strings.TrimSpace(*in.Name)
		if n == "" {
			return nil, nil, fmt.Errorf("rule name cannot be empty")
		}
		sets = append(sets, "name = ?")
		args = append(args, n)
	}
	if in.Enabled != nil {
		v := 0
		if *in.Enabled {
			v = 1
		}
		sets = append(sets, "enabled = ?")
		args = append(args, v)
	}
	if in.Priority != nil {
		sets = append(sets, "priority = ?")
		args = append(args, *in.Priority)
	}
	if in.MatchChannel != nil {
		sets = append(sets, "match_channel = ?")
		args = append(args, strings.TrimPrefix(strings.TrimSpace(*in.MatchChannel), "#"))
	}
	if in.MatchDomain != nil {
		sets = append(sets, "match_domain = ?")
		args = append(args, strings.TrimSpace(*in.MatchDomain))
	}
	if in.MatchKind != nil {
		sets = append(sets, "match_kind = ?")
		args = append(args, strings.TrimSpace(*in.MatchKind))
	}
	if in.MatchExt != nil {
		sets = append(sets, "match_ext = ?")
		args = append(args, strings.TrimSpace(*in.MatchExt))
	}
	if in.MatchContains != nil {
		sets = append(sets, "match_contains = ?")
		args = append(args, strings.TrimSpace(*in.MatchContains))
	}
	if in.ActionChannelSlug != nil {
		sets = append(sets, "action_channel_slug = ?")
		args = append(args, strings.TrimPrefix(strings.TrimSpace(*in.ActionChannelSlug), "#"))
	}
	if in.SetActionAddTags {
		tags := normalizeRuleTags(in.ActionAddTags)
		b, _ := json.Marshal(tags)
		sets = append(sets, "action_add_tags_json = ?")
		args = append(args, string(b))
	}
	if len(sets) > 0 {
		args = append(args, id)
		res, err := tx.ExecContext(ctx, `UPDATE routing_rules SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...)
		if err != nil {
			return nil, nil, err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return nil, nil, ErrNotFound
		}
	}

	var updated model.RoutingRule
	var enabled int
	var tagsJSON, createdAt string
	err = tx.QueryRowContext(ctx, `
		SELECT id, name, enabled, priority, match_channel, match_domain, match_kind, match_ext,
		       match_contains, action_channel_slug, action_add_tags_json, created_at
		FROM routing_rules WHERE id = ?
	`, id).Scan(&updated.ID, &updated.Name, &enabled, &updated.Priority, &updated.MatchChannel, &updated.MatchDomain,
		&updated.MatchKind, &updated.MatchExt, &updated.MatchContains, &updated.ActionChannelSlug, &tagsJSON, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	updated.Enabled = enabled != 0
	updated.ActionAddTags = make([]string, 0)
	_ = json.Unmarshal([]byte(tagsJSON), &updated.ActionAddTags)
	updated.CreatedAt = parseTime(createdAt)
	if err := validateRoutingRule(updated); err != nil {
		return nil, nil, err
	}

	allRules, err := listRoutingRulesTx(ctx, tx)
	if err != nil {
		return nil, nil, err
	}
	ev := &model.Event{
		Type:      "rules.updated",
		ActorID:   actorID,
		Timestamp: time.Now().UTC(),
		Payload:   allRules,
	}
	if err := d.appendEventTx(ctx, tx, ev); err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return &updated, ev, nil
}

func (d *DB) DeleteRoutingRule(ctx context.Context, id, actorID string) (*model.Event, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	res, err := tx.ExecContext(ctx, `DELETE FROM routing_rules WHERE id = ?`, id)
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return nil, ErrNotFound
	}

	allRules, err := listRoutingRulesTx(ctx, tx)
	if err != nil {
		return nil, err
	}
	ev := &model.Event{
		Type:      "rules.updated",
		ActorID:   actorID,
		Timestamp: time.Now().UTC(),
		Payload:   allRules,
	}
	if err := d.appendEventTx(ctx, tx, ev); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return ev, nil
}

func listRoutingRulesTx(ctx context.Context, tx *sql.Tx) ([]model.RoutingRule, error) {
	rows, err := tx.QueryContext(ctx, `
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

func normalizeRuleTags(raw []string) []string {
	seen := make(map[string]struct{}, len(raw))
	out := make([]string, 0, len(raw))
	for _, t := range raw {
		clean := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(t), "#"))
		if clean == "" {
			continue
		}
		if _, dup := seen[clean]; dup {
			continue
		}
		seen[clean] = struct{}{}
		out = append(out, clean)
	}
	return out
}

func (d *DB) evaluateRoutingRulesTx(ctx context.Context, tx *sql.Tx, srcChannelSlug string, in CreateItemInput, extractedURLs []string) (targetChannelSlug string, addTags []string, ruleName string) {
	rows, err := tx.QueryContext(ctx, `
		SELECT id, name, enabled, priority, match_channel, match_domain, match_kind, match_ext,
		       match_contains, action_channel_slug, action_add_tags_json, created_at
		FROM routing_rules
		WHERE enabled = 1
		ORDER BY priority ASC, created_at ASC
	`)
	if err != nil {
		return "", nil, ""
	}
	rules, err := scanRoutingRules(rows)
	rows.Close()
	if err != nil || len(rules) == 0 {
		return "", nil, ""
	}

	domains := make([]string, 0, len(extractedURLs))
	for _, raw := range extractedURLs {
		if u, err := url.Parse(raw); err == nil {
			h := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
			if h != "" {
				domains = append(domains, h)
			}
		}
	}

	kinds := make(map[string]bool)
	exts := make(map[string]bool)
	lowerFilenames := make([]string, 0, len(in.Attachments))
	for _, att := range in.Attachments {
		if att.Kind != "" {
			kinds[strings.ToLower(att.Kind)] = true
		}
		if ext := strings.TrimPrefix(strings.ToLower(filepath.Ext(att.Filename)), "."); ext != "" {
			exts[ext] = true
		}
		if att.Filename != "" {
			lowerFilenames = append(lowerFilenames, strings.ToLower(att.Filename))
		}
	}
	if len(domains) > 0 {
		kinds["link"] = true
	}
	if strings.TrimSpace(in.Body) != "" && len(in.Attachments) == 0 {
		kinds["note"] = true
	}

	lowerBody := strings.ToLower(in.Body)
	lowerSrcSlug := strings.ToLower(srcChannelSlug)
	seenTags := make(map[string]struct{})

	for _, rule := range rules {
		if !ruleMatches(rule, lowerSrcSlug, domains, kinds, exts, lowerBody, lowerFilenames) {
			continue
		}
		if ruleName == "" {
			ruleName = rule.Name
		}
		if targetChannelSlug == "" && rule.ActionChannelSlug != "" {
			ruleName = rule.Name
			targetChannelSlug = rule.ActionChannelSlug
		}
		for _, t := range rule.ActionAddTags {
			if _, ok := seenTags[t]; !ok {
				seenTags[t] = struct{}{}
				addTags = append(addTags, t)
			}
		}
	}
	return targetChannelSlug, addTags, ruleName
}

func ruleMatches(r model.RoutingRule, srcSlug string, domains []string, kinds, exts map[string]bool, lowerBody string, lowerFilenames []string) bool {
	if !hasRuleCondition(r) {
		return false
	}

	if r.MatchChannel != "" {
		matched := false
		for _, p := range splitCSV(r.MatchChannel) {
			if strings.EqualFold(strings.TrimPrefix(p, "#"), srcSlug) {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}

	if r.MatchDomain != "" {
		matched := false
		for _, want := range splitCSV(r.MatchDomain) {
			w := strings.TrimPrefix(strings.ToLower(want), "www.")
			for _, d := range domains {
				if d == w || strings.HasSuffix(d, "."+w) {
					matched = true
					break
				}
			}
			if matched {
				break
			}
		}
		if !matched {
			return false
		}
	}

	if r.MatchKind != "" {
		matched := false
		for _, want := range splitCSV(r.MatchKind) {
			if kinds[normalizeTypeAlias(want)] {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}

	if r.MatchExt != "" {
		matched := false
		for _, want := range splitCSV(r.MatchExt) {
			w := strings.TrimPrefix(strings.ToLower(want), ".")
			if exts[w] {
				matched = true
				break
			}
		}
		if !matched {
			return false
		}
	}

	if r.MatchContains != "" {
		needle := strings.ToLower(r.MatchContains)
		matched := strings.Contains(lowerBody, needle)
		if !matched {
			for _, fn := range lowerFilenames {
				if strings.Contains(fn, needle) {
					matched = true
					break
				}
			}
		}
		if !matched {
			return false
		}
	}

	return true
}

type ShareSelection struct {
	ItemIDs       []string           `json:"item_ids"`
	AttachmentIDs []string           `json:"attachment_ids"`
	IncludePost   bool               `json:"include_post"`
	IncludeBody   bool               `json:"include_body"`
	Live          bool               `json:"live"`
	Preview       []model.SharedItem `json:"preview"`
	ExpiresAt     *time.Time         `json:"expires_at"`
}

func (d *DB) CreateShare(ctx context.Context, itemIDs []string, title, createdBy string, ttl time.Duration) (*model.Share, error) {
	return d.CreateSelectionShare(ctx, ShareSelection{ItemIDs: itemIDs}, title, createdBy, ttl)
}

func (d *DB) CreateSelectionShare(ctx context.Context, in ShareSelection, title, createdBy string, ttl time.Duration) (*model.Share, error) {
	sh, err := d.resolveSelection(ctx, in)
	if err != nil {
		return nil, err
	}
	var snapshot []byte
	if !sh.Live {
		for _, item := range sh.Snapshot {
			for i := range item.Attachments {
				a := &item.Attachments[i]
				if a.LinkedPath != "" {
					a.LinkedHash, err = storage.HashLinkedFile(ctx, a.LinkedPath, a.SizeBytes)
					if err != nil {
						return nil, err
					}
					a.LinkedPath = ""
				}
			}
		}
		snapshot, err = json.Marshal(sh.Snapshot)
		if err != nil {
			return nil, err
		}
	}
	if ttl <= 0 {
		ttl = 24 * time.Hour
	}
	tokBytes := make([]byte, 24)
	if _, err := rand.Read(tokBytes); err != nil {
		return nil, err
	}
	sh.Token = base64.RawURLEncoding.EncodeToString(tokBytes)
	sh.URL = "/s/" + sh.Token
	sh.Title = strings.TrimSpace(title)
	sh.CreatedBy = createdBy
	sh.CreatedAt = time.Now().UTC()
	sh.ExpiresAt = sh.CreatedAt.Add(ttl)
	if in.ExpiresAt != nil {
		duration := in.ExpiresAt.Sub(sh.CreatedAt)
		if duration < time.Minute || duration > 30*24*time.Hour {
			return nil, fmt.Errorf("%w: share expiry must be between one minute and 30 days", ErrInvalidInput)
		}
		sh.ExpiresAt = in.ExpiresAt.UTC()
	}
	idsJSON, _ := json.Marshal(sh.ItemIDs)
	filesJSON, _ := json.Marshal(sh.AttachmentIDs)

	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	sh.ID = d.NewID()
	_, err = d.sql.ExecContext(ctx, `
		INSERT INTO shares (id, token, item_ids_json, attachment_ids_json, include_post, include_body, snapshot_json, is_live, title, created_by, expires_at, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`, sh.ID, sh.Token, string(idsJSON), string(filesJSON), sh.IncludePost, sh.IncludeBody, string(snapshot), sh.Live,
		sh.Title, sh.CreatedBy, sh.ExpiresAt.Format(time.RFC3339Nano), sh.CreatedAt.Format(time.RFC3339Nano))
	if err != nil {
		return nil, err
	}
	return sh, nil
}

func (d *DB) resolveSelection(ctx context.Context, in ShareSelection) (*model.Share, error) {
	tx, err := d.sql.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	sh := &model.Share{ItemIDs: []string{}, AttachmentIDs: []string{}, IncludePost: in.IncludePost, IncludeBody: in.IncludeBody, Live: in.Live}
	seen := make(map[string]bool)
	for _, raw := range in.AttachmentIDs {
		id := strings.TrimSpace(raw)
		if id == "" {
			return nil, ErrInvalidInput
		}
		if !seen[id] {
			sh.AttachmentIDs = append(sh.AttachmentIDs, id)
			seen[id] = true
		}
	}

	parents := make(map[string]bool)
	filesJSON, _ := json.Marshal(sh.AttachmentIDs)
	rows, err := tx.QueryContext(ctx, `SELECT a.item_id FROM json_each(?) f JOIN attachments a ON a.id=f.value
		JOIN items i ON i.id=a.item_id WHERE a.deleted_at IS NULL AND i.deleted_at IS NULL ORDER BY f.key`, string(filesJSON))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	found := 0
	for rows.Next() {
		var parent string
		if err := rows.Scan(&parent); err != nil {
			return nil, err
		}
		found++
		parents[parent] = true
		if in.IncludePost {
			in.ItemIDs = append(in.ItemIDs, parent)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if found != len(sh.AttachmentIDs) {
		return nil, ErrNotFound
	}

	// Only whole-post grants go in item_ids_json. Losing a file must never widen a grant.
	clear(seen)
	for _, raw := range in.ItemIDs {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] || (parents[id] && !in.IncludePost) {
			continue
		}
		seen[id] = true
		sh.ItemIDs = append(sh.ItemIDs, id)
	}
	if len(sh.AttachmentIDs)+len(sh.ItemIDs) == 0 {
		return nil, ErrInvalidInput
	}
	items, err := d.currentShareItems(ctx, tx, sh)
	if err != nil {
		return nil, err
	}
	expected := len(sh.ItemIDs)
	if !sh.IncludePost {
		expected += len(parents)
	}
	if len(items) != expected {
		return nil, ErrNotFound
	}
	if in.Preview != nil {
		// Compare the displayed projection, never persist client-supplied content.
		approved, err := json.Marshal(in.Preview)
		current, currentErr := json.Marshal(items)
		if err != nil || currentErr != nil || !bytes.Equal(approved, current) {
			return nil, fmt.Errorf("%w: the selection changed. Review it again before sharing", ErrConflict)
		}
	}
	if !sh.Live {
		sh.Snapshot = items
	}
	return sh, nil
}

func (d *DB) SharedItems(ctx context.Context, sh *model.Share) ([]model.SharedItem, error) {
	if !sh.Live {
		return d.visibleSnapshot(ctx, sh)
	}
	tx, err := d.sql.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return d.currentShareItems(ctx, tx, sh)
}

func (d *DB) currentShareItems(ctx context.Context, tx *sql.Tx, sh *model.Share) ([]model.SharedItem, error) {
	var items []model.SharedItem
	if len(sh.ItemIDs) > 0 {
		ids, _ := json.Marshal(sh.ItemIDs)
		posts, err := d.queryAndHydrateItemsQ(ctx, tx, `SELECT `+itemSelectColumns+`
			FROM json_each(?) g JOIN items i ON i.id=g.value JOIN channels c ON c.id=i.channel_id
			WHERE i.deleted_at IS NULL ORDER BY g.key`, []any{string(ids)}, len(sh.ItemIDs), false)
		if err != nil {
			return nil, err
		}
		for _, post := range posts {
			item := model.SharedItem{ID: post.ID, Body: post.Body, CreatedAt: post.CreatedAt}
			for _, a := range post.Attachments {
				item.Attachments = append(item.Attachments, model.SharedAttachment{
					ID: a.ID, Kind: a.Kind, Filename: a.Filename, MimeType: a.MimeType, SizeBytes: a.SizeBytes,
					BlobHash: a.BlobHash, LinkedPath: a.LinkedPath, CreatedAt: a.CreatedAt,
				})
			}
			for _, l := range post.Links {
				if IsDumpableTabURL(l.URL) {
					item.Links = append(item.Links, model.SharedLink{URL: l.URL, Domain: l.Domain, Title: l.Title, Description: l.Description})
				}
			}
			items = append(items, item)
		}
	}
	if sh.IncludePost || len(sh.AttachmentIDs) == 0 {
		return items, nil
	}
	ids, _ := json.Marshal(sh.AttachmentIDs)
	rows, err := tx.QueryContext(ctx, `
		SELECT i.id, CASE WHEN ? THEN i.body ELSE '' END, a.created_at, a.id, a.kind, a.filename, a.size_bytes, a.mime_type, a.blob_hash, a.linked_path
		FROM json_each(?) g JOIN attachments a ON a.id=g.value JOIN items i ON i.id=a.item_id
		WHERE i.deleted_at IS NULL AND a.deleted_at IS NULL ORDER BY g.key`, sh.IncludeBody, string(ids))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	byPost := make(map[string]int)
	for rows.Next() {
		var id, body, created string
		var a model.SharedAttachment
		if err := rows.Scan(&id, &body, &created, &a.ID, &a.Kind, &a.Filename, &a.SizeBytes, &a.MimeType, &a.BlobHash, &a.LinkedPath); err != nil {
			return nil, err
		}
		a.CreatedAt = parseTime(created)
		index, ok := byPost[id]
		if !ok {
			index = len(items)
			byPost[id] = index
			items = append(items, model.SharedItem{ID: id, Body: body, CreatedAt: a.CreatedAt})
		}
		items[index].Attachments = append(items[index].Attachments, a)
	}
	return items, rows.Err()
}

func (d *DB) visibleSnapshot(ctx context.Context, sh *model.Share) ([]model.SharedItem, error) {
	ids := make([]string, len(sh.Snapshot))
	for i, item := range sh.Snapshot {
		ids[i] = item.ID
	}
	data, _ := json.Marshal(ids)
	rows, err := d.sql.QueryContext(ctx, `
		SELECT i.id, COALESCE(a.id,''), COALESCE(a.blob_hash,'')
		FROM json_each(?) g JOIN items i ON i.id=g.value
		LEFT JOIN attachments a ON a.item_id=i.id AND a.deleted_at IS NULL
		WHERE i.deleted_at IS NULL`, string(data))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	active := make(map[string]map[string]string)
	for rows.Next() {
		var item, file, hash string
		if err := rows.Scan(&item, &file, &hash); err != nil {
			return nil, err
		}
		if active[item] == nil {
			active[item] = make(map[string]string)
		}
		active[item][file] = hash
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	var visible []model.SharedItem
	for _, item := range sh.Snapshot {
		files := active[item.ID]
		if files == nil {
			continue
		}
		item.Attachments = slices.DeleteFunc(slices.Clone(item.Attachments), func(a model.SharedAttachment) bool {
			hash, exists := files[a.ID]
			return !exists || a.BlobHash != hash
		})
		// A note included with exact files disappears with its last approved file.
		if len(item.Attachments) > 0 || slices.Contains(sh.ItemIDs, item.ID) {
			visible = append(visible, item)
		}
	}
	return visible, nil
}

func (d *DB) SharedAttachment(ctx context.Context, sh *model.Share, id string) (*model.Attachment, error) {
	if sh.Live {
		a, err := d.GetAttachment(ctx, id)
		if err != nil {
			return nil, err
		}
		if slices.Contains(sh.AttachmentIDs, id) || slices.Contains(sh.ItemIDs, a.ItemID) {
			return a, nil
		}
		return nil, ErrNotFound
	}
	for _, item := range sh.Snapshot {
		for _, file := range item.Attachments {
			if file.ID != id {
				continue
			}
			a := &model.Attachment{
				ID: id, ItemID: item.ID, Kind: file.Kind, Filename: file.Filename, MimeType: file.MimeType,
				SizeBytes: file.SizeBytes, CreatedAt: file.CreatedAt, BlobHash: file.BlobHash,
			}
			err := d.sql.QueryRowContext(ctx, `
				SELECT a.storage_mode, a.linked_path FROM attachments a JOIN items i ON i.id=a.item_id
				WHERE a.id=? AND a.item_id=? AND a.blob_hash=? AND a.deleted_at IS NULL AND i.deleted_at IS NULL
			`, id, item.ID, file.BlobHash).Scan(&a.StorageMode, &a.LinkedPath)
			if errors.Is(err, sql.ErrNoRows) {
				return nil, ErrNotFound
			}
			if err != nil {
				return nil, err
			}
			if (file.LinkedHash != "") != (a.StorageMode == "linked") {
				return nil, ErrNotFound
			}
			if a.StorageMode == "linked" {
				a.BlobHash = file.LinkedHash
			}
			return a, nil
		}
	}
	return nil, ErrNotFound
}

// Empty snapshots predate v8 and retain their original live grants.
const shareColumns = `id, token, item_ids_json, attachment_ids_json, include_post, include_body,
	title, created_by, expires_at, revoked_at, created_at, (is_live OR snapshot_json='')`

func (d *DB) ListShares(ctx context.Context) ([]model.Share, error) {
	rows, err := d.sql.QueryContext(ctx, `SELECT `+shareColumns+`, '' FROM shares ORDER BY created_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.Share, 0)
	for rows.Next() {
		sh, err := scanShare(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *sh)
	}
	return out, rows.Err()
}

func (d *DB) GetShareByToken(ctx context.Context, token string) (*model.Share, error) {
	return scanShare(d.sql.QueryRowContext(ctx, `SELECT `+shareColumns+`, snapshot_json FROM shares WHERE token = ?`, token))
}

func scanShare(row interface{ Scan(...any) error }) (*model.Share, error) {
	var sh model.Share
	var idsJSON, filesJSON, expStr, createdStr, snapshot string
	var revokedStr sql.NullString
	err := row.Scan(&sh.ID, &sh.Token, &idsJSON, &filesJSON, &sh.IncludePost, &sh.IncludeBody, &sh.Title, &sh.CreatedBy, &expStr, &revokedStr, &createdStr, &sh.Live, &snapshot)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	sh.URL = "/s/" + sh.Token
	if err := json.Unmarshal([]byte(idsJSON), &sh.ItemIDs); err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(filesJSON), &sh.AttachmentIDs); err != nil {
		return nil, err
	}
	if !sh.Live && snapshot != "" {
		if err := json.Unmarshal([]byte(snapshot), &sh.Snapshot); err != nil {
			return nil, err
		}
	}
	sh.ExpiresAt = parseTime(expStr)
	sh.RevokedAt = parseNullTime(revokedStr)
	sh.CreatedAt = parseTime(createdStr)
	return &sh, nil
}

func (d *DB) RevokeShare(ctx context.Context, id string) error {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	res, err := d.sql.ExecContext(ctx, `
		UPDATE shares SET revoked_at = ?, snapshot_json = CASE WHEN snapshot_json='' THEN '' ELSE '[]' END
		WHERE id = ? AND revoked_at IS NULL
	`, time.Now().UTC().Format(time.RFC3339Nano), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

func (d *DB) GetWatchedFile(ctx context.Context, absPath string) (mtimeNs, sizeBytes int64, blobHash string, found bool, err error) {
	err = d.sql.QueryRowContext(ctx, `
		SELECT mtime_ns, size_bytes, blob_hash FROM watched_files WHERE path = ?
	`, absPath).Scan(&mtimeNs, &sizeBytes, &blobHash)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, 0, "", false, nil
	}
	if err != nil {
		return 0, 0, "", false, err
	}
	return mtimeNs, sizeBytes, blobHash, true, nil
}

func (d *DB) RecordWatchedFile(ctx context.Context, absPath string, mtimeNs, sizeBytes int64, blobHash, itemID string) error {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	_, err := d.sql.ExecContext(ctx, `
		INSERT INTO watched_files (path, mtime_ns, size_bytes, blob_hash, item_id, ingested_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(path) DO UPDATE SET
			mtime_ns = excluded.mtime_ns,
			size_bytes = excluded.size_bytes,
			blob_hash = excluded.blob_hash,
			item_id = excluded.item_id,
			ingested_at = excluded.ingested_at
	`, absPath, mtimeNs, sizeBytes, blobHash, itemID, time.Now().UTC().Format(time.RFC3339Nano))
	return err
}
