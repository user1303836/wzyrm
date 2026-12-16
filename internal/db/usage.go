package db

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

const (
	UsageLimit = 500
	usageAge   = 90 * 24 * time.Hour
)

func ValidUsageAction(action string) bool {
	switch action {
	case "drag", "copy", "download", "share", "open_with":
		return true
	}
	return false
}

func (d *DB) RecordUsage(ctx context.Context, itemID string, use model.AssetUsage, readChannels ...string) error {
	now := time.Now().UTC()
	use.SourceDevice = strings.TrimSpace(use.SourceDevice)
	if itemID == "" || !ValidUsageAction(use.Action) || len(use.SourceDevice) > 256 || use.UsedAt.After(now.Add(5*time.Minute)) {
		return ErrInvalidInput
	}
	if use.UsedAt.IsZero() {
		use.UsedAt = now
	}

	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var slug string
	err = tx.QueryRowContext(ctx, `
		SELECT c.slug FROM items i JOIN channels c ON c.id=i.channel_id
		WHERE i.id=? AND i.deleted_at IS NULL AND (?='' OR EXISTS (
			SELECT 1 FROM attachments a WHERE a.item_id=i.id AND a.id=? AND a.deleted_at IS NULL
		))`, itemID, use.AttachmentID, use.AttachmentID).Scan(&slug)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if readChannels != nil && !slices.Contains(readChannels, slug) {
		return ErrForbidden
	}

	// A retry after a lost response must not evict a different use from the ledger.
	_, err = tx.ExecContext(ctx, `
		INSERT INTO asset_usage (id, item_id, attachment_id, action, source_device, used_at)
		SELECT ?1, ?2, NULLIF(?3, ''), ?4, ?5, ?6 WHERE NOT EXISTS (
			SELECT 1 FROM asset_usage WHERE item_id=?2 AND attachment_id IS NULLIF(?3, '')
				AND action=?4 AND source_device=?5 AND used_at=?6
		)`, d.NewID(), itemID, use.AttachmentID, use.Action, use.SourceDevice, formatSortableTime(use.UsedAt))
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `
		DELETE FROM asset_usage WHERE used_at < ? OR id IN (
			SELECT id FROM asset_usage ORDER BY used_at DESC, id DESC LIMIT -1 OFFSET ?
		)`, formatSortableTime(now.Add(-usageAge)), UsageLimit); err != nil {
		return err
	}
	return tx.Commit()
}

func (d *DB) ListUsage(ctx context.Context, q model.SearchQuery) ([]model.Item, error) {
	filter := model.UsageFilter{}
	if q.Usage != nil {
		filter = *q.Usage
	}
	filter.PerAsset = true
	q.Usage = &filter
	return d.Search(ctx, q)
}

// SQLite takes the other columns from the row with the single MAX.
// The fixed-width UTC timestamp and unique ID give the same ordering as usageOrder.
const usageJoin = `JOIN (
	SELECT *, MAX(used_at || id) FROM asset_usage
	WHERE used_at >= ? AND (? = '' OR action = ?)
	GROUP BY item_id, attachment_id
) u ON u.item_id=i.id
LEFT JOIN attachments a ON a.id=u.attachment_id AND a.item_id=i.id AND a.deleted_at IS NULL`

func usageOrder(q model.SearchQuery) string {
	const newest = "u.used_at DESC, u.id DESC"
	switch {
	case q.Usage.PerAsset:
		return newest
	case q.OldestFirst:
		return "i.id ASC, " + newest
	case q.NewestFirst:
		return "i.id DESC, " + newest
	default:
		return newest
	}
}

// FTS indexes the whole post. Each word must occur on the post or this file,
// even when a different sibling also has a matching usage event.
func usageMatchesText(item model.Item, terms []searchTerm) bool {
	if len(item.Attachments) == 0 || len(item.Attachments) == 1 && len(item.MatchedAttachmentIDs) == 1 {
		return true
	}
	for _, term := range terms {
		matchItem(&item, []searchTerm{term}, nil)
		if item.MatchContext == nil {
			return false
		}
	}
	return true
}
