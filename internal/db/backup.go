package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
)

func privateSnapshot(ctx context.Context, conn *sql.DB, path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	if err = f.Close(); err == nil {
		_, err = conn.ExecContext(ctx, "VACUUM INTO ?", path)
	}
	if err != nil {
		_ = os.Remove(path)
	}
	return err
}

// The live pool has one connection. A separate WAL reader keeps captures and search available.
func SnapshotForBackup(ctx context.Context, source, path string) error {
	reader, err := sql.Open("sqlite", sqliteFileURI(source)+"?mode=ro&_pragma=busy_timeout(5000)")
	if err != nil {
		return err
	}
	defer reader.Close()
	return privateSnapshot(ctx, reader, path)
}

func (d *DB) DatabaseBytes(ctx context.Context) (int64, error) {
	var n int64
	err := d.sql.QueryRowContext(ctx, "SELECT page_count * page_size FROM pragma_page_count, pragma_page_size").Scan(&n)
	return n, err
}

type LinkedOriginal struct {
	ID, Path  string
	SizeBytes int64
}

type BackupContents struct {
	Seq        int64
	Items      int64
	Managed    []ManagedBlobInfo
	Linked     []LinkedOriginal
	LinkImages []string
}

func (d *DB) MissingPreviews(ctx context.Context, after string) ([]string, error) {
	rows, err := d.sql.QueryContext(ctx, `SELECT a.id FROM attachments a JOIN items i ON a.item_id=i.id
		WHERE a.id>? AND a.kind IN ('image','video') AND a.thumb_path='' AND a.storage_mode!='linked'
			AND i.deleted_at IS NULL AND a.deleted_at IS NULL ORDER BY a.id LIMIT 128`, after)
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

func (d *DB) BackupContents(ctx context.Context) (BackupContents, error) {
	return backupContents(ctx, d.sql)
}

func SnapshotContents(ctx context.Context, path string) (BackupContents, error) {
	conn, err := sql.Open("sqlite", sqliteFileURI(path)+"?mode=ro&immutable=1")
	if err != nil {
		return BackupContents{}, err
	}
	defer conn.Close()
	return backupContents(ctx, conn)
}

func backupContents(ctx context.Context, conn *sql.DB) (BackupContents, error) {
	var c BackupContents
	var err error
	if err = conn.QueryRowContext(ctx, "SELECT (SELECT value FROM meta WHERE key='seq'), COUNT(*) FROM items WHERE deleted_at IS NULL").Scan(&c.Seq, &c.Items); err != nil {
		return c, err
	}
	var invalid bool
	if err = conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM attachments WHERE storage_mode != 'linked' AND (blob_hash='' OR size_bytes<0))`).Scan(&invalid); err != nil {
		return c, err
	}
	if invalid {
		return c, errors.New("managed original has no content identity")
	}
	if c.Managed, err = listManagedBlobs(ctx, conn); err != nil {
		return c, err
	}
	var hasEmbedMedia bool
	if err = conn.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='link_embed_media')`).Scan(&hasEmbedMedia); err != nil {
		return c, err
	}
	linkImageQuery := `SELECT image_blob_hash FROM link_embeds WHERE image_blob_hash != ''
		UNION SELECT favicon_hash FROM link_embeds WHERE favicon_hash != ''`
	if hasEmbedMedia {
		linkImageQuery += ` UNION SELECT blob_hash FROM link_embed_media WHERE blob_hash != ''`
	}
	linkImageQuery += ` EXCEPT SELECT blob_hash FROM attachments WHERE storage_mode != 'linked'`
	images, err := conn.QueryContext(ctx, linkImageQuery)
	if err != nil {
		return c, err
	}
	for images.Next() {
		var hash string
		if err := images.Scan(&hash); err != nil {
			images.Close()
			return c, err
		}
		c.LinkImages = append(c.LinkImages, hash)
	}
	images.Close()
	if err := images.Err(); err != nil {
		return c, err
	}
	rows, err := conn.QueryContext(ctx, "SELECT id, linked_path, size_bytes FROM attachments WHERE storage_mode = 'linked' ORDER BY id")
	if err != nil {
		return c, err
	}
	defer rows.Close()
	for rows.Next() {
		var f LinkedOriginal
		if err := rows.Scan(&f.ID, &f.Path, &f.SizeBytes); err != nil {
			return c, err
		}
		c.Linked = append(c.Linked, f)
	}
	return c, rows.Err()
}

func hubOnlyTable(name string) bool {
	switch name {
	case "api_tokens", "devices", "pairing_sessions", "upload_sessions", "shares", "watched_files", "events", "channel_local_folders":
		return true
	}
	return false
}

func editSnapshot(ctx context.Context, path string, edit func(*sql.Tx) error) error {
	conn, err := sql.Open("sqlite", sqliteFileURI(path)+"?mode=rw&_pragma=journal_mode(DELETE)&_pragma=secure_delete(ON)")
	if err != nil {
		return err
	}
	defer conn.Close()
	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := edit(tx); err != nil {
		return err
	}
	return tx.Commit()
}

func removeMissingLinkImages(ctx context.Context, tx *sql.Tx, unavailable []string) error {
	if len(unavailable) == 0 {
		return nil
	}
	missing, err := json.Marshal(unavailable)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE link_embeds SET image_blob_hash='' WHERE image_blob_hash IN (SELECT value FROM json_each(?));
			UPDATE link_embeds SET favicon_hash='' WHERE favicon_hash IN (SELECT value FROM json_each(?))`, string(missing), string(missing)); err != nil {
		return err
	}
	var hasEmbedMedia bool
	if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='link_embed_media')`).Scan(&hasEmbedMedia); err != nil {
		return err
	}
	if hasEmbedMedia {
		if _, err := tx.ExecContext(ctx, `UPDATE link_embeds SET media_hydrated=0
				WHERE id IN (SELECT link_id FROM link_embed_media WHERE blob_hash IN (SELECT value FROM json_each(?)))`, string(missing)); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM link_embed_media WHERE blob_hash IN (SELECT value FROM json_each(?))`, string(missing)); err != nil {
			return err
		}
	}
	return nil
}

// PrepareHandoff preserves hub credentials and edits only the outgoing private snapshot.
func PrepareHandoff(ctx context.Context, path string, unavailable []string) error {
	return editSnapshot(ctx, path, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, "DELETE FROM channel_local_folders"); err != nil {
			return err
		}
		return removeMissingLinkImages(ctx, tx, unavailable)
	})
}

// PrepareBackup modifies only a private VACUUM INTO snapshot.
func PrepareBackup(ctx context.Context, path string, linked map[string]ManagedBlobInfo, unavailable []string) error {
	return editSnapshot(ctx, path, func(tx *sql.Tx) error {
		for _, table := range restoreTables {
			if hubOnlyTable(table) {
				if _, err := tx.ExecContext(ctx, "DELETE FROM "+table); err != nil {
					return err
				}
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM meta WHERE key NOT IN ('seq','schema_version','library_id')`); err != nil {
			return err
		}
		var hasImportBatches bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM sqlite_master WHERE type='table' AND name='import_batches')`).Scan(&hasImportBatches); err != nil {
			return err
		}
		if hasImportBatches {
			if _, err := tx.ExecContext(ctx, `
				UPDATE import_batches
				SET status = 'paused',
				    error_message = CASE WHEN error_message = '' THEN 'Paused in backup — resume to continue' ELSE error_message END,
				    updated_at = ?
				WHERE status = 'running'`, formatSortableTime(time.Now().UTC())); err != nil {
				return err
			}
		}
		if err := removeMissingLinkImages(ctx, tx, unavailable); err != nil {
			return err
		}
		for id, blob := range linked {
			res, err := tx.ExecContext(ctx, `UPDATE attachments SET storage_mode='managed', linked_path='', blob_hash=?, size_bytes=?
			WHERE id=? AND storage_mode='linked'`, blob.Hash, blob.SizeBytes, id)
			if err != nil {
				return err
			}
			if n, err := res.RowsAffected(); err != nil || n != 1 {
				return errors.New("linked original missing in snapshot")
			}
		}
		return nil
	})
}

type RecoveryTarget struct {
	LibraryID string `json:"library_id"`
	Seq       int64  `json:"seq"`
	Items     int64  `json:"item_count"`
	Populated bool   `json:"populated"`
}

func (d *DB) RecoveryTarget(ctx context.Context) (RecoveryTarget, error) {
	var t RecoveryTarget
	err := d.sql.QueryRowContext(ctx, `SELECT
		(SELECT value FROM meta WHERE key='library_id'),
		(SELECT value FROM meta WHERE key='seq'),
		(SELECT COUNT(*) FROM items),
		EXISTS(SELECT 1 FROM saved_views) OR EXISTS(SELECT 1 FROM categories) OR EXISTS(SELECT 1 FROM threads)
			OR EXISTS(SELECT 1 FROM routing_rules) OR EXISTS(SELECT 1 FROM tags)
			OR EXISTS(SELECT 1 FROM channel_local_folders) OR (SELECT COUNT(*) FROM channels) != 7
			OR EXISTS(SELECT 1 FROM channels WHERE name != slug OR slug NOT IN ('_', 'general','audio','dev-inspo','inspo','notes','misc'))`).Scan(&t.LibraryID, &t.Seq, &t.Items, &t.Populated)
	t.Populated = t.Populated || t.Items > 0
	return t, err
}

type RecoveryPolicy struct {
	SourceLibraryID string
	Backend         string
	Legacy          bool
	ConfirmReplace  bool
	Target          RecoveryTarget
}

var (
	ErrConfirmRestore = errors.New("confirm replacement of the existing library before restoring")
	ErrLibraryChanged = errors.New("the library changed, review the recovery point again before replacing it")
)

func (d *DB) checkRecovery(ctx context.Context, policy RecoveryPolicy) error {
	current, err := d.RecoveryTarget(ctx)
	if err != nil {
		return err
	}
	if current.Populated && !policy.ConfirmReplace {
		return ErrConfirmRestore
	}
	if current != policy.Target {
		return ErrLibraryChanged
	}
	return nil
}

func finishRecovery(ctx context.Context, tx *sql.Tx, policy RecoveryPolicy) error {
	var id string
	if err := tx.QueryRowContext(ctx, "SELECT value FROM main.meta WHERE key='library_id'").Scan(&id); err != nil || id != policy.SourceLibraryID || strings.TrimSpace(id) == "" {
		return errors.New("snapshot library identity mismatch")
	}
	// Never let paths from another computer expose a file on this hub.
	if _, err := tx.ExecContext(ctx, `DELETE FROM main.meta WHERE key NOT IN ('seq','schema_version','library_id');
		UPDATE main.attachments SET linked_path='', thumb_path='', sprite_path='', sprite_frames=NULL, storage_backend=?`, policy.Backend); err != nil {
		return err
	}
	if policy.Legacy {
		if _, err := tx.ExecContext(ctx, `UPDATE main.link_embeds SET image_blob_hash='', favicon_hash='', media_hydrated=0, archive_version=0, capture_mode='';
			DELETE FROM main.link_embed_media`); err != nil {
			return err
		}
	}
	var table, parent string
	var row sql.NullInt64
	var fk int
	err := tx.QueryRowContext(ctx, "PRAGMA main.foreign_key_check").Scan(&table, &row, &parent, &fk)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return fmt.Errorf("broken reference in restored %s", table)
}
