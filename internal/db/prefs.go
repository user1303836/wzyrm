package db

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

// GetUserPrefs returns all persisted user preferences as a key->value map (always non-nil).
func (d *DB) GetUserPrefs(ctx context.Context) (map[string]any, error) {
	rows, err := d.sql.QueryContext(ctx, `SELECT key, value_json FROM user_prefs ORDER BY key ASC`)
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

// UpdateUserPrefs merges updates into user_prefs (setting a key to nil removes it)
// and records a "prefs.updated" event carrying the full merged preferences map.
func (d *DB) UpdateUserPrefs(ctx context.Context, updates map[string]any, actorID string) (map[string]any, *model.Event, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	now := time.Now().UTC()
	nowStr := now.Format(time.RFC3339Nano)

	for rawKey, val := range updates {
		key := strings.TrimSpace(rawKey)
		if key == "" {
			continue
		}
		if val == nil {
			if _, err := tx.ExecContext(ctx, `DELETE FROM user_prefs WHERE key = ?`, key); err != nil {
				return nil, nil, err
			}
			continue
		}
		b, err := json.Marshal(val)
		if err != nil {
			return nil, nil, fmt.Errorf("marshal pref %q: %w", key, err)
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO user_prefs (key, value_json, updated_at)
			VALUES (?, ?, ?)
			ON CONFLICT(key) DO UPDATE SET
				value_json = excluded.value_json,
				updated_at = excluded.updated_at
		`, key, string(b), nowStr); err != nil {
			return nil, nil, err
		}
	}

	// Read back full merged prefs within the same transaction for consistency.
	rows, err := tx.QueryContext(ctx, `SELECT key, value_json FROM user_prefs ORDER BY key ASC`)
	if err != nil {
		return nil, nil, err
	}
	merged := make(map[string]any)
	for rows.Next() {
		var key, valJSON string
		if err := rows.Scan(&key, &valJSON); err != nil {
			rows.Close()
			return nil, nil, err
		}
		var val any
		if err := json.Unmarshal([]byte(valJSON), &val); err != nil {
			val = valJSON
		}
		merged[key] = val
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, nil, err
	}
	rows.Close()

	ev := &model.Event{
		Type:      "prefs.updated",
		ActorID:   actorID,
		Timestamp: now,
		Payload:   merged,
	}
	if err := d.appendEventTx(ctx, tx, ev); err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	return merged, ev, nil
}

// HubCounts returns aggregate counts for live hub status reporting.
func (d *DB) HubCounts(ctx context.Context) (itemCount, channelCount, pinnedCount int64, err error) {
	err = d.sql.QueryRowContext(ctx, `
		SELECT
			(SELECT COUNT(*) FROM items WHERE deleted_at IS NULL),
			(SELECT COUNT(*) FROM channels),
			(SELECT COUNT(*) FROM items INDEXED BY idx_items_global_pinned WHERE deleted_at IS NULL AND pinned = 1)
	`).Scan(&itemCount, &channelCount, &pinnedCount)
	return itemCount, channelCount, pinnedCount, err
}

// StorageUsage counts distinct managed blobs and bytes from SQLite metadata without walking disk.
func (d *DB) StorageUsage(ctx context.Context) (totalBlobs, totalBytes int64, err error) {
	return d.BlobCountsFromDB(ctx)
}

// BlobCountsFromDB estimates distinct managed blobs and bytes from SQLite metadata
// (useful for remote S3 and external/NAS storage without walking the filesystem).
func (d *DB) BlobCountsFromDB(ctx context.Context) (totalBlobs, totalBytes int64, err error) {
	err = d.sql.QueryRowContext(ctx, `
		SELECT COUNT(*), COALESCE(SUM(size_bytes), 0)
		FROM (
			SELECT blob_hash, MAX(size_bytes) AS size_bytes
			FROM attachments
			WHERE storage_mode != 'linked' AND blob_hash != ''
			GROUP BY blob_hash
		)
	`).Scan(&totalBlobs, &totalBytes)
	return totalBlobs, totalBytes, err
}
