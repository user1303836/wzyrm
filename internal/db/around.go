package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

type ItemsAround struct {
	Anchor      model.Item   `json:"anchor"`
	Items       []model.Item `json:"items"`
	WindowSec   int64        `json:"window_sec"`
	BeforeCount int          `json:"before_count"`
	AfterCount  int          `json:"after_count"`
	HasEarlier  bool         `json:"has_earlier"`
	HasLater    bool         `json:"has_later"`
}

// Match formatSortableTime for both whole-second and fractional UTC saves.
// julianday rounds sub-millisecond writes, and RFC3339Nano sorts "Z" after ".".
func timelineSQL(column string) string {
	return `substr(` + column + `, 1, 19) || '.' || substr(substr(rtrim(` + column + `, 'Z'), 21) || '000000000', 1, 9) || 'Z'`
}

var (
	timelineTime = timelineSQL("created_at")
	itemTime     = timelineSQL("i.created_at")
	newestItems  = itemTime + " DESC, i.id DESC"
	oldestItems  = itemTime + " ASC, i.id ASC"
)

func nearbyIDs(ctx context.Context, tx *sql.Tx, anchorID string, center, edge time.Time, limit int) ([]string, error) {
	lo, hi := formatSortableTime(center), formatSortableTime(edge)
	op, order := ">", "ASC"
	if edge.Before(center) {
		lo, hi = hi, lo
		op, order = "<", "DESC"
	}
	rows, err := tx.QueryContext(ctx, `
		SELECT id FROM items
		WHERE deleted_at IS NULL AND `+timelineTime+` BETWEEN ? AND ?
		  AND (`+timelineTime+`, id) `+op+` (?, ?)
		ORDER BY `+timelineTime+` `+order+`, id `+order+` LIMIT ?
	`, lo, hi, formatSortableTime(center), anchorID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var ids []string
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		ids = append(ids, id)
	}
	return ids, rows.Err()
}

// ListItemsAround includes the anchor in the limit. Flags describe omitted
// neighbors within the requested interval, including ties broken by item ID.
func (d *DB) ListItemsAround(ctx context.Context, anchorItemID string, windowSec int64, limit int) (*ItemsAround, error) {
	if windowSec == 0 {
		windowSec = 3600
	}
	windowSec = min(max(windowSec, 60), 30*24*3600)
	if limit <= 0 {
		limit = 80
	}
	limit = min(limit, 200)

	tx, err := d.sql.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var created string
	err = tx.QueryRowContext(ctx, `SELECT created_at FROM items WHERE id = ? AND deleted_at IS NULL`, anchorItemID).Scan(&created)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	center := parseTime(created)
	window := time.Duration(windowSec) * time.Second
	earlier, err := nearbyIDs(ctx, tx, anchorItemID, center, center.Add(-window), limit)
	if err != nil {
		return nil, err
	}
	later, err := nearbyIDs(ctx, tx, anchorItemID, center, center.Add(window), limit)
	if err != nil {
		return nil, err
	}

	// Lend unused slots to the busy side before hydrating any attachment data.
	before := min(len(earlier), limit/2)
	after := min(len(later), limit-1-before)
	before = min(len(earlier), limit-1-after)
	ids := earlier[:before]
	slices.Reverse(ids)
	ids = append(ids, anchorItemID)
	ids = append(ids, later[:after]...)
	ordered, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	items, err := d.hydratePage(ctx, tx, string(ordered), len(ids), true)
	if err != nil {
		return nil, err
	}
	if len(items) != len(ids) || items[before].ID != anchorItemID {
		return nil, ErrNotFound
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &ItemsAround{
		Anchor: items[before], Items: items, WindowSec: windowSec,
		BeforeCount: before, AfterCount: after,
		HasEarlier: len(earlier) > before, HasLater: len(later) > after,
	}, nil
}
