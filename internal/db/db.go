package db

import (
	"context"
	"crypto/rand"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/oklog/ulid/v2"
	"golang.org/x/text/unicode/norm"
	_ "modernc.org/sqlite"

	"github.com/user1303836/wzyrm/internal/model"
)

//go:embed schema.sql
var schemaSQL string

var (
	ErrNotFound       = errors.New("not found")
	ErrForbidden      = errors.New("forbidden")
	ErrConflict       = errors.New("conflict")
	ErrInvalidInput   = errors.New("invalid input")
	ErrPairingExpired = errors.New("pairing session expired")
	ErrCaptureDeleted = errors.New("capture was already saved and deleted")
)

type DB struct {
	sql     *sql.DB
	writeMu sync.Mutex
	entropy *ulid.MonotonicEntropy

	libMu       sync.RWMutex
	libID       string
	relocatedTo string

	// Under writeMu. Keep row IDs for follow-up tagging, unfurl and media writes.
	ftsRows map[string]int64
	ftsKeys [512]string
	ftsNext int
}

func sqliteFileURI(path string) string {
	return "file:" + (&url.URL{Path: path}).EscapedPath()
}

func Open(path string) (*DB, error) {
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return nil, fmt.Errorf("mkdir db dir: %w", err)
		}
	}

	dsn := path
	if path != ":memory:" {
		dsn = sqliteFileURI(path) + "?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)&_pragma=foreign_keys(ON)"
	}

	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}

	// Single writer pool prevents SQLITE_BUSY under concurrent Go goroutines
	// while still allowing WAL reads if needed; for pure-Go sqlite keeping max conns small is super fast.
	conn.SetMaxOpenConns(1)
	conn.SetMaxIdleConns(1)

	if _, err := conn.Exec(`PRAGMA foreign_keys = ON; PRAGMA busy_timeout = 5000;`); err != nil {
		conn.Close()
		return nil, fmt.Errorf("init pragmas: %w", err)
	}

	if _, err := conn.Exec(schemaSQL); err != nil {
		conn.Close()
		return nil, fmt.Errorf("apply schema: %w", err)
	}

	d := &DB{
		sql:     conn,
		entropy: ulid.Monotonic(rand.Reader, 0),
		ftsRows: make(map[string]int64),
	}

	if err := d.migrate(context.Background()); err != nil {
		conn.Close()
		return nil, fmt.Errorf("migrate db: %w", err)
	}

	if err := d.seedDefaults(context.Background()); err != nil {
		conn.Close()
		return nil, fmt.Errorf("seed defaults: %w", err)
	}

	return d, nil
}

func (d *DB) tableColumns(ctx context.Context, table string) (map[string]bool, error) {
	rows, err := d.sql.QueryContext(ctx, `PRAGMA table_info(`+table+`)`)
	if err != nil {
		return nil, fmt.Errorf("pragma table_info(%s): %w", table, err)
	}
	defer rows.Close()
	cols := make(map[string]bool)
	for rows.Next() {
		var (
			cid        int
			name       string
			colType    string
			notNull    int
			defaultVal sql.NullString
			pk         int
		)
		if err := rows.Scan(&cid, &name, &colType, &notNull, &defaultVal, &pk); err != nil {
			return nil, err
		}
		cols[strings.ToLower(name)] = true
	}
	return cols, rows.Err()
}

func (d *DB) ensureColumn(ctx context.Context, table string, cols map[string]bool, col, alterDDL string) error {
	if cols[col] {
		return nil
	}
	if _, err := d.sql.ExecContext(ctx, alterDDL); err != nil {
		return fmt.Errorf("add %s.%s: %w", table, col, err)
	}
	return nil
}

func (d *DB) migrate(ctx context.Context) error {
	catCols, err := d.tableColumns(ctx, "categories")
	if err != nil {
		return err
	}
	if err := d.ensureColumn(ctx, "categories", catCols, "icon", `ALTER TABLE categories ADD COLUMN icon TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	if err := d.ensureColumn(ctx, "categories", catCols, "tint", `ALTER TABLE categories ADD COLUMN tint TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}

	chanCols, err := d.tableColumns(ctx, "channels")
	if err != nil {
		return err
	}
	if err := d.ensureColumn(ctx, "channels", chanCols, "icon", `ALTER TABLE channels ADD COLUMN icon TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	if err := d.ensureColumn(ctx, "channels", chanCols, "tint", `ALTER TABLE channels ADD COLUMN tint TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}

	itemCols, err := d.tableColumns(ctx, "items")
	if err != nil {
		return err
	}
	if err := d.ensureColumn(ctx, "items", itemCols, "pinned_at", `ALTER TABLE items ADD COLUMN pinned_at TEXT`); err != nil {
		return err
	}
	if err := d.ensureColumn(ctx, "items", itemCols, "pinned_by", `ALTER TABLE items ADD COLUMN pinned_by TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}

	if _, err := d.sql.ExecContext(ctx, `
		UPDATE items
		SET pinned_at = updated_at
		WHERE pinned = 1 AND (pinned_at IS NULL OR pinned_at = '')
	`); err != nil {
		return fmt.Errorf("backfill items.pinned_at: %w", err)
	}

	if _, err := d.sql.ExecContext(ctx, `
		CREATE INDEX IF NOT EXISTS idx_items_pinned
		ON items(channel_id, pinned, pinned_at DESC, id DESC)
		WHERE deleted_at IS NULL;
		CREATE INDEX IF NOT EXISTS idx_items_global_pinned
		ON items(pinned_at DESC, id DESC) WHERE pinned = 1 AND deleted_at IS NULL
	`); err != nil {
		return fmt.Errorf("create pinned indexes: %w", err)
	}

	if _, err := d.sql.ExecContext(ctx, `
		CREATE INDEX IF NOT EXISTS idx_items_timeline
		ON items(`+timelineTime+`, id) WHERE deleted_at IS NULL;
		CREATE INDEX IF NOT EXISTS idx_items_channel_timeline
		ON items(channel_id, thread_id, `+timelineTime+`, id) WHERE deleted_at IS NULL`); err != nil {
		return fmt.Errorf("create timeline index: %w", err)
	}

	attCols, err := d.tableColumns(ctx, "attachments")
	if err != nil {
		return err
	}
	for _, spec := range [][2]string{
		{"deleted_at", `ALTER TABLE attachments ADD COLUMN deleted_at TEXT`},
		{"sprite_path", `ALTER TABLE attachments ADD COLUMN sprite_path TEXT NOT NULL DEFAULT ''`},
		{"sprite_frames", `ALTER TABLE attachments ADD COLUMN sprite_frames INTEGER`},
		{"bit_depth", `ALTER TABLE attachments ADD COLUMN bit_depth INTEGER`},
		{"audio_channels", `ALTER TABLE attachments ADD COLUMN audio_channels INTEGER`},
		{"metadata_json", `ALTER TABLE attachments ADD COLUMN metadata_json TEXT NOT NULL DEFAULT '{}'`},
		{"transcript_cues_json", `ALTER TABLE attachments ADD COLUMN transcript_cues_json TEXT NOT NULL DEFAULT ''`},
	} {
		if err := d.ensureColumn(ctx, "attachments", attCols, spec[0], spec[1]); err != nil {
			return err
		}
	}

	if _, err := d.sql.ExecContext(ctx, `CREATE INDEX IF NOT EXISTS idx_attachments_visual
		ON attachments(`+imageHashExpr+`, id) WHERE kind = 'image'`); err != nil {
		return err
	}

	linkCols, err := d.tableColumns(ctx, "link_embeds")
	if err != nil {
		return err
	}
	for _, spec := range [][2]string{
		{"article_markdown", `ALTER TABLE link_embeds ADD COLUMN article_markdown TEXT NOT NULL DEFAULT ''`},
		{"article_text", `ALTER TABLE link_embeds ADD COLUMN article_text TEXT NOT NULL DEFAULT ''`},
		{"media_hydrated", `ALTER TABLE link_embeds ADD COLUMN media_hydrated INTEGER NOT NULL DEFAULT 0`},
		{"archive_version", `ALTER TABLE link_embeds ADD COLUMN archive_version INTEGER NOT NULL DEFAULT 0`},
		{"capture_mode", `ALTER TABLE link_embeds ADD COLUMN capture_mode TEXT NOT NULL DEFAULT ''`},
	} {
		if err := d.ensureColumn(ctx, "link_embeds", linkCols, spec[0], spec[1]); err != nil {
			return err
		}
	}

	extraDDL := []string{
		`CREATE TABLE IF NOT EXISTS attachment_tags (
			attachment_id TEXT NOT NULL REFERENCES attachments(id) ON DELETE CASCADE,
			tag_id TEXT NOT NULL REFERENCES tags(id) ON DELETE CASCADE,
			source TEXT NOT NULL DEFAULT 'manual',
			PRIMARY KEY (attachment_id, tag_id)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_attachment_tags_tag ON attachment_tags(tag_id, attachment_id)`,
		`CREATE TABLE IF NOT EXISTS meta (key TEXT PRIMARY KEY, value TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS user_prefs (key TEXT PRIMARY KEY, value_json TEXT NOT NULL, updated_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS saved_views (id TEXT PRIMARY KEY, name TEXT NOT NULL, icon TEXT NOT NULL DEFAULT '', query TEXT NOT NULL, position INTEGER NOT NULL DEFAULT 0, created_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS routing_rules (id TEXT PRIMARY KEY, name TEXT NOT NULL, enabled INTEGER NOT NULL DEFAULT 1, priority INTEGER NOT NULL DEFAULT 0, match_channel TEXT NOT NULL DEFAULT '', match_domain TEXT NOT NULL DEFAULT '', match_kind TEXT NOT NULL DEFAULT '', match_ext TEXT NOT NULL DEFAULT '', match_contains TEXT NOT NULL DEFAULT '', action_channel_slug TEXT NOT NULL DEFAULT '', action_add_tags_json TEXT NOT NULL DEFAULT '[]', created_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS shares (id TEXT PRIMARY KEY, token TEXT NOT NULL UNIQUE, item_ids_json TEXT NOT NULL, title TEXT NOT NULL DEFAULT '', created_by TEXT NOT NULL DEFAULT '', expires_at TEXT NOT NULL, revoked_at TEXT, created_at TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS idx_shares_token ON shares(token)`,
		`CREATE TABLE IF NOT EXISTS watched_files (path TEXT PRIMARY KEY, mtime_ns INTEGER NOT NULL, size_bytes INTEGER NOT NULL, blob_hash TEXT NOT NULL DEFAULT '', item_id TEXT NOT NULL, ingested_at TEXT NOT NULL)`,
		`CREATE TABLE IF NOT EXISTS devices (id TEXT PRIMARY KEY, name TEXT NOT NULL, kind TEXT NOT NULL DEFAULT 'web', platform TEXT NOT NULL DEFAULT '', session_hash TEXT NOT NULL UNIQUE, created_at TEXT NOT NULL, last_seen_at TEXT, revoked_at TEXT)`,
		`CREATE INDEX IF NOT EXISTS idx_devices_session_hash ON devices(session_hash)`,
		`CREATE TABLE IF NOT EXISTS pairing_sessions (id TEXT PRIMARY KEY, token_hash TEXT NOT NULL UNIQUE, verify_code TEXT NOT NULL, status TEXT NOT NULL DEFAULT 'waiting', device_name TEXT NOT NULL DEFAULT '', device_kind TEXT NOT NULL DEFAULT '', device_platform TEXT NOT NULL DEFAULT '', issued_device_id TEXT NOT NULL DEFAULT '', failed_code_attempts INTEGER NOT NULL DEFAULT 0, expires_at TEXT NOT NULL, created_at TEXT NOT NULL)`,
		`CREATE INDEX IF NOT EXISTS idx_pairing_token_hash ON pairing_sessions(token_hash)`,
		`CREATE TABLE IF NOT EXISTS offline_pins (target_kind TEXT NOT NULL, target_id TEXT NOT NULL, created_at TEXT NOT NULL, PRIMARY KEY (target_kind, target_id))`,
		`CREATE TABLE IF NOT EXISTS link_embed_media (
			link_id TEXT NOT NULL REFERENCES link_embeds(id) ON DELETE CASCADE,
			url TEXT NOT NULL,
			blob_hash TEXT NOT NULL,
			mime_type TEXT NOT NULL DEFAULT '',
			width INTEGER NOT NULL DEFAULT 0,
			height INTEGER NOT NULL DEFAULT 0,
			size_bytes INTEGER NOT NULL DEFAULT 0,
			transparent INTEGER NOT NULL DEFAULT 0,
			created_at TEXT NOT NULL,
			PRIMARY KEY (link_id, url)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_link_embed_media_blob ON link_embed_media(blob_hash)`,
		`CREATE TABLE IF NOT EXISTS channel_redirects (source_kind TEXT NOT NULL CHECK (source_kind IN ('id', 'slug')), source_key TEXT NOT NULL, target_channel_id TEXT NOT NULL REFERENCES channels(id) ON DELETE CASCADE, created_at TEXT NOT NULL, PRIMARY KEY (source_kind, source_key))`,
		`CREATE INDEX IF NOT EXISTS idx_channel_redirects_target ON channel_redirects(target_channel_id)`,
		`CREATE TABLE IF NOT EXISTS import_batches (
			id TEXT PRIMARY KEY,
			provider TEXT NOT NULL,
			mode TEXT NOT NULL,
			status TEXT NOT NULL,
			label TEXT NOT NULL,
			source_summary_json TEXT NOT NULL DEFAULT '{}',
			scope_json TEXT NOT NULL DEFAULT '{}',
			mapping_json TEXT NOT NULL DEFAULT '{}',
			filter_json TEXT NOT NULL DEFAULT '{}',
			options_json TEXT NOT NULL DEFAULT '{}',
			selection_json TEXT NOT NULL DEFAULT '{}',
			checkpoint_json TEXT NOT NULL DEFAULT '{}',
			stats_json TEXT NOT NULL DEFAULT '{}',
			warnings_json TEXT NOT NULL DEFAULT '[]',
			error_message TEXT NOT NULL DEFAULT '',
			created_at TEXT NOT NULL,
			updated_at TEXT NOT NULL,
			completed_at TEXT,
			rolled_back_at TEXT
		)`,
		`CREATE INDEX IF NOT EXISTS idx_import_batches_status ON import_batches(status, updated_at DESC)`,
		`CREATE TABLE IF NOT EXISTS import_records (
			batch_id TEXT NOT NULL REFERENCES import_batches(id) ON DELETE CASCADE,
			provider TEXT NOT NULL,
			entity_kind TEXT NOT NULL,
			external_key TEXT NOT NULL,
			wzyrm_id TEXT NOT NULL,
			created_new INTEGER NOT NULL DEFAULT 1,
			created_at TEXT NOT NULL,
			PRIMARY KEY (provider, entity_kind, external_key)
		)`,
		`CREATE INDEX IF NOT EXISTS idx_import_records_batch ON import_records(batch_id, entity_kind)`,
		`CREATE INDEX IF NOT EXISTS idx_import_records_wzyrm ON import_records(entity_kind, wzyrm_id)`,
	}
	for _, ddl := range extraDDL {
		if _, err := d.sql.ExecContext(ctx, ddl); err != nil {
			return fmt.Errorf("migrate ddl: %w", err)
		}
	}

	uploadCols, err := d.tableColumns(ctx, "upload_sessions")
	if err != nil {
		return err
	}
	if err := d.ensureColumn(ctx, "upload_sessions", uploadCols, "attached", `ALTER TABLE upload_sessions ADD COLUMN attached INTEGER NOT NULL DEFAULT 0`); err != nil {
		return err
	}
	if !uploadCols["attached"] {
		if _, err := d.sql.ExecContext(ctx, `UPDATE upload_sessions SET attached = 1 WHERE status='complete' AND EXISTS (SELECT 1 FROM attachments WHERE blob_hash=upload_sessions.sha256 AND created_at >= upload_sessions.created_at)`); err != nil {
			return err
		}
	}

	shareCols, err := d.tableColumns(ctx, "shares")
	if err != nil {
		return err
	}
	if err := d.ensureColumn(ctx, "shares", shareCols, "attachment_ids_json", `ALTER TABLE shares ADD COLUMN attachment_ids_json TEXT NOT NULL DEFAULT '[]'`); err != nil {
		return err
	}
	if err := d.ensureColumn(ctx, "shares", shareCols, "include_post", `ALTER TABLE shares ADD COLUMN include_post INTEGER NOT NULL DEFAULT 0`); err != nil {
		return err
	}

	if err := d.ensureColumn(ctx, "shares", shareCols, "include_body", `ALTER TABLE shares ADD COLUMN include_body INTEGER NOT NULL DEFAULT 0`); err != nil {
		return err
	}
	if err := d.ensureColumn(ctx, "shares", shareCols, "snapshot_json", `ALTER TABLE shares ADD COLUMN snapshot_json TEXT NOT NULL DEFAULT ''`); err != nil {
		return err
	}
	if err := d.ensureColumn(ctx, "shares", shareCols, "is_live", `ALTER TABLE shares ADD COLUMN is_live INTEGER NOT NULL DEFAULT 0`); err != nil {
		return err
	}
	pairingCols, err := d.tableColumns(ctx, "pairing_sessions")
	if err != nil {
		return err
	}
	if err := d.ensureColumn(ctx, "pairing_sessions", pairingCols, "failed_code_attempts", `ALTER TABLE pairing_sessions ADD COLUMN failed_code_attempts INTEGER NOT NULL DEFAULT 0`); err != nil {
		return err
	}
	if _, err := d.sql.ExecContext(ctx, `
		CREATE INDEX IF NOT EXISTS idx_attachments_trash ON attachments(deleted_at DESC) WHERE deleted_at IS NOT NULL;
		CREATE INDEX IF NOT EXISTS idx_items_trash ON items(deleted_at DESC) WHERE deleted_at IS NOT NULL;
		CREATE INDEX IF NOT EXISTS idx_attachments_live_kind ON attachments(kind, item_id) WHERE deleted_at IS NULL;
	`); err != nil {
		return err
	}

	if err := d.ensureLibraryID(ctx); err != nil {
		return err
	}
	if _, err := d.sql.ExecContext(ctx, pruneOfflinePins); err != nil {
		return fmt.Errorf("clean up orphaned offline pins: %w", err)
	}

	if err := d.migrateCaptureReceipts(ctx); err != nil {
		return err
	}
	if err := d.migrateURLs(ctx); err != nil {
		return err
	}
	if err := d.migrateFileIndex(ctx); err != nil {
		return err
	}
	if err := d.migrateSearchNFC(ctx); err != nil {
		return err
	}
	if err := d.normalizeLegacyExpiresAt(ctx); err != nil {
		return err
	}
	if _, err := d.sql.ExecContext(ctx, `UPDATE meta SET value='8' WHERE key='schema_version' AND value='7'`); err != nil {
		return err
	}
	_, err = d.sql.ExecContext(ctx, `UPDATE meta SET value='9' WHERE key='schema_version' AND value='8'`)
	return err
}

func (d *DB) normalizeLegacyExpiresAt(ctx context.Context) error {
	rows, err := d.sql.QueryContext(ctx, `SELECT id, expires_at FROM items WHERE expires_at IS NOT NULL AND expires_at != ''`)
	if err != nil {
		return fmt.Errorf("scan expires_at: %w", err)
	}
	type fix struct {
		id, norm string
	}
	var fixes []fix
	for rows.Next() {
		var id, raw string
		if err := rows.Scan(&id, &raw); err != nil {
			rows.Close()
			return err
		}
		if t, ok := parseTimeStrict(raw); ok {
			if norm := formatSortableTime(t); norm != raw {
				fixes = append(fixes, fix{id: id, norm: norm})
			}
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, f := range fixes {
		if _, err := d.sql.ExecContext(ctx, `UPDATE items SET expires_at = ? WHERE id = ?`, f.norm, f.id); err != nil {
			return fmt.Errorf("normalize expires_at %s: %w", f.id, err)
		}
	}
	return nil
}

func (d *DB) migrateCaptureReceipts(ctx context.Context) error {
	needsRebuild := false

	colRows, err := d.sql.QueryContext(ctx, `PRAGMA table_info(capture_receipts)`)
	if err != nil {
		return fmt.Errorf("pragma table_info(capture_receipts): %w", err)
	}
	foundItemID := false
	for colRows.Next() {
		var (
			cid        int
			name       string
			colType    string
			notNull    int
			defaultVal sql.NullString
			pk         int
		)
		if err := colRows.Scan(&cid, &name, &colType, &notNull, &defaultVal, &pk); err != nil {
			colRows.Close()
			return err
		}
		if strings.EqualFold(name, "item_id") {
			foundItemID = true
			if notNull != 0 {
				needsRebuild = true
			}
		}
	}
	colRows.Close()
	if err := colRows.Err(); err != nil {
		return err
	}
	if !foundItemID {
		return nil
	}

	fkRows, err := d.sql.QueryContext(ctx, `PRAGMA foreign_key_list(capture_receipts)`)
	if err != nil {
		return fmt.Errorf("pragma foreign_key_list(capture_receipts): %w", err)
	}
	hasSetNullFK := false
	for fkRows.Next() {
		var (
			id       int
			seq      int
			table    string
			from     string
			to       string
			onUpdate string
			onDelete string
			match    string
		)
		if err := fkRows.Scan(&id, &seq, &table, &from, &to, &onUpdate, &onDelete, &match); err != nil {
			fkRows.Close()
			return err
		}
		if strings.EqualFold(from, "item_id") {
			if strings.EqualFold(table, "items") && strings.EqualFold(onDelete, "SET NULL") {
				hasSetNullFK = true
			} else {
				needsRebuild = true
			}
		}
	}
	fkRows.Close()
	if err := fkRows.Err(); err != nil {
		return err
	}
	if !hasSetNullFK {
		needsRebuild = true
	}
	if !needsRebuild {
		return nil
	}

	conn, err := d.sql.Conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return fmt.Errorf("disable foreign_keys for capture_receipts migration: %w", err)
	}
	defer func() { _, _ = conn.ExecContext(context.Background(), `PRAGMA foreign_keys = ON`) }()

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	for _, stmt := range []string{
		`DROP TABLE IF EXISTS capture_receipts_new`,
		`CREATE TABLE capture_receipts_new (
			actor_id TEXT NOT NULL,
			capture_id TEXT NOT NULL,
			item_id TEXT UNIQUE REFERENCES items(id) ON DELETE SET NULL,
			digest BLOB NOT NULL,
			PRIMARY KEY (actor_id, capture_id)
		)`,
		`INSERT INTO capture_receipts_new (actor_id, capture_id, item_id, digest)
		 SELECT actor_id, capture_id,
		        CASE WHEN item_id IS NOT NULL AND EXISTS (SELECT 1 FROM items WHERE id = capture_receipts.item_id) THEN item_id ELSE NULL END,
		        digest
		 FROM capture_receipts`,
		`DROP TABLE capture_receipts`,
		`ALTER TABLE capture_receipts_new RENAME TO capture_receipts`,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return fmt.Errorf("migrate capture_receipts: %w", err)
		}
	}

	if err := tx.Commit(); err != nil {
		return err
	}
	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = ON`); err != nil {
		return fmt.Errorf("re-enable foreign_keys after capture_receipts migration: %w", err)
	}
	var fkTable, fkParent string
	var fkRow sql.NullInt64
	var fkID int
	err = conn.QueryRowContext(ctx, `PRAGMA foreign_key_check(capture_receipts)`).Scan(&fkTable, &fkRow, &fkParent, &fkID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("foreign_key_check(capture_receipts): %w", err)
	}
	if err == nil {
		return fmt.Errorf("foreign_key_check failed on migrated capture_receipts (parent=%s)", fkParent)
	}
	return nil
}

func (d *DB) ensureLibraryID(ctx context.Context) error {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	var id string
	err := d.sql.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'library_id'`).Scan(&id)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("read library_id: %w", err)
	}
	id = strings.TrimSpace(id)
	if id == "" {
		id = d.NewID()
		if _, err := d.sql.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES ('library_id', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, id); err != nil {
			return fmt.Errorf("persist library_id: %w", err)
		}
	}
	var reloc string
	_ = d.sql.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'library.relocated_to'`).Scan(&reloc)
	d.libMu.Lock()
	d.libID = id
	d.relocatedTo = strings.TrimSpace(reloc)
	d.libMu.Unlock()
	return nil
}

func (d *DB) RelocatedTo(ctx context.Context) string {
	d.libMu.RLock()
	val := d.relocatedTo
	d.libMu.RUnlock()
	return val
}

func (d *DB) SetRelocatedTo(ctx context.Context, targetURL string) error {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	return d.setRelocatedTo(ctx, targetURL)
}

func (d *DB) RetireHandoff(ctx context.Context, targetURL, libraryID string, seq int64) error {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	current, err := d.LatestSeq(ctx)
	if err != nil {
		return err
	}
	if id, err := d.LibraryID(ctx); err != nil || id != libraryID || current != seq {
		return fmt.Errorf("the source library changed during the move. Review both hubs before retrying")
	}
	return d.setRelocatedTo(ctx, targetURL)
}

func (d *DB) setRelocatedTo(ctx context.Context, targetURL string) error {
	targetURL = strings.TrimRight(strings.TrimSpace(targetURL), "/")
	if targetURL == "" {
		if _, err := d.sql.ExecContext(ctx, `DELETE FROM meta WHERE key = 'library.relocated_to'`); err != nil {
			return err
		}
	} else {
		if _, err := d.sql.ExecContext(ctx, `
			INSERT INTO meta (key, value) VALUES ('library.relocated_to', ?)
			ON CONFLICT(key) DO UPDATE SET value = excluded.value
		`, targetURL); err != nil {
			return err
		}
	}
	d.libMu.Lock()
	d.relocatedTo = targetURL
	d.libMu.Unlock()
	return nil
}

func (d *DB) LibraryID(ctx context.Context) (string, error) {
	d.libMu.RLock()
	cached := d.libID
	d.libMu.RUnlock()
	if cached != "" {
		return cached, nil
	}
	var id string
	err := d.sql.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'library_id'`).Scan(&id)
	if err != nil {
		return "", err
	}
	id = strings.TrimSpace(id)
	if id != "" {
		d.libMu.Lock()
		d.libID = id
		d.libMu.Unlock()
	}
	return id, nil
}

func (d *DB) SetLibraryID(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return ErrInvalidInput
	}
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	if _, err := d.sql.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES ('library_id', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, id); err != nil {
		return fmt.Errorf("set library_id: %w", err)
	}
	d.libMu.Lock()
	d.libID = id
	d.libMu.Unlock()
	return nil
}

func (d *DB) GetMeta(ctx context.Context, key string) (string, bool, error) {
	var val string
	err := d.sql.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return val, true, nil
}

func (d *DB) SetMeta(ctx context.Context, key, val string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return ErrInvalidInput
	}
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	_, err := d.sql.ExecContext(ctx, `
		INSERT INTO meta (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value
	`, key, val)
	return err
}

// VacuumInto writes a consistent online SQLite snapshot to dstPath (removing any existing file at dstPath first).
func (d *DB) VacuumInto(ctx context.Context, dstPath string) error {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return err
	}
	_ = os.Remove(dstPath)

	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	_, err := d.sql.ExecContext(ctx, `VACUUM INTO ?`, dstPath)
	return err
}

var restoreTables = []string{
	"meta",
	"categories",
	"channels",
	"channel_local_folders",
	"channel_redirects",
	"threads",
	"items",
	"capture_receipts",
	"capture_upload_receipts",
	"attachments",
	"asset_usage",
	"link_embeds",
	"link_embed_media",
	"tags",
	"item_tags",
	"attachment_tags",
	"item_refs",
	"api_tokens",
	"upload_sessions",
	"user_prefs",
	"saved_views",
	"saved_view_states",
	"routing_rules",
	"shares",
	"watched_files",
	"devices",
	"pairing_sessions",
	"offline_pins",
	"import_batches",
	"import_records",
	"events",
}

// CheckSnapshotIntegrity verifies that snapPath is a valid, uncorrupted wzyrm SQLite database
// and returns its library_id (if present).
func CheckSnapshotIntegrity(ctx context.Context, snapPath string) (string, error) {
	dsn := sqliteFileURI(snapPath) + "?mode=ro&immutable=1"
	conn, err := sql.Open("sqlite", dsn)
	if err != nil {
		return "", fmt.Errorf("open snapshot: %w", err)
	}
	defer conn.Close()

	var integrity string
	if err := conn.QueryRowContext(ctx, `PRAGMA integrity_check`).Scan(&integrity); err != nil {
		return "", fmt.Errorf("integrity check failed: %w", err)
	}
	if !strings.EqualFold(strings.TrimSpace(integrity), "ok") {
		return "", fmt.Errorf("snapshot integrity check failed: %s", integrity)
	}

	var tblCount int
	if err := conn.QueryRowContext(ctx, `SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name IN ('items','channels','meta')`).Scan(&tblCount); err != nil || tblCount < 3 {
		return "", fmt.Errorf("snapshot is not a valid wzyrm database")
	}

	var libID string
	_ = conn.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'library_id'`).Scan(&libID)
	return strings.TrimSpace(libID), nil
}

// ImportHandoff transfers device access along with the live hub. Recovery never imports access.
func (d *DB) ImportHandoff(ctx context.Context, snapPath, safetyPath string) (string, error) {
	return d.replaceLibrary(ctx, snapPath, safetyPath, nil)
}

// RestoreFromSnapshot is for trusted internal snapshots. User-initiated restores use RecoverLibrary.
func (d *DB) RestoreFromSnapshot(ctx context.Context, snapPath, safetyPath string) (string, error) {
	id, err := CheckSnapshotIntegrity(ctx, snapPath)
	if err != nil {
		return "", err
	}
	target, err := d.RecoveryTarget(ctx)
	if err != nil {
		return "", err
	}
	return d.replaceLibrary(ctx, snapPath, safetyPath, &RecoveryPolicy{SourceLibraryID: id, Backend: "local", ConfirmReplace: true, Target: target})
}

func (d *DB) RecoverLibrary(ctx context.Context, snapPath, safetyPath string, policy RecoveryPolicy) (string, error) {
	if safetyPath == "" {
		return "", ErrInvalidInput
	}
	return d.replaceLibrary(ctx, snapPath, safetyPath, &policy)
}

func (d *DB) replaceLibrary(ctx context.Context, snapPath, safetyPath string, recovery *RecoveryPolicy) (string, error) {
	if _, err := CheckSnapshotIntegrity(ctx, snapPath); err != nil {
		return "", err
	}

	// Keep the confirmation check, safety copy and transaction under one writer lock.
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	if recovery != nil {
		if err := d.checkRecovery(ctx, *recovery); err != nil {
			return "", err
		}
	}
	if safetyPath != "" {
		if err := privateSnapshot(ctx, d.sql, safetyPath); err != nil {
			return "", fmt.Errorf("create pre-restore safety backup: %w", err)
		}
	}

	conn, err := d.sql.Conn(ctx)
	if err != nil {
		return "", err
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, `PRAGMA foreign_keys = OFF`); err != nil {
		return "", err
	}
	defer func() { _, _ = conn.ExecContext(context.Background(), `PRAGMA foreign_keys = ON`) }()

	if _, err := conn.ExecContext(ctx, `ATTACH DATABASE ? AS restore_src`, sqliteFileURI(snapPath)+"?mode=ro&immutable=1"); err != nil {
		return "", fmt.Errorf("attach snapshot: %w", err)
	}
	defer func() { _, _ = conn.ExecContext(context.Background(), `DETACH DATABASE restore_src`) }()

	srcTables := make(map[string]bool)
	trows, err := conn.QueryContext(ctx, `SELECT name FROM restore_src.sqlite_master WHERE type='table'`)
	if err != nil {
		return "", err
	}
	for trows.Next() {
		var name string
		if err := trows.Scan(&name); err != nil {
			trows.Close()
			return "", err
		}
		srcTables[name] = true
	}
	trows.Close()
	if err := trows.Err(); err != nil {
		return "", err
	}

	tableColList := func(schema, table string) ([]string, map[string]bool, error) {
		rows, err := conn.QueryContext(ctx, `PRAGMA `+schema+`.table_info(`+table+`)`)
		if err != nil {
			return nil, nil, err
		}
		defer rows.Close()
		var list []string
		set := make(map[string]bool)
		for rows.Next() {
			var cid, notNull, pk int
			var name, colType string
			var dflt sql.NullString
			if err := rows.Scan(&cid, &name, &colType, &notNull, &dflt, &pk); err != nil {
				return nil, nil, err
			}
			list = append(list, name)
			set[name] = true
		}
		return list, set, rows.Err()
	}

	tx, err := conn.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()

	for _, tbl := range restoreTables {
		filter := ""
		if recovery != nil {
			switch tbl {
			case "api_tokens", "devices":
				continue
			case "user_prefs":
				filter = " WHERE key != 'require_device_pairing'"
			}
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM main.`+tbl+filter); err != nil {
			return "", fmt.Errorf("clear %s: %w", tbl, err)
		}
		if tbl == "channel_local_folders" || recovery != nil && hubOnlyTable(tbl) {
			continue
		}
		if !srcTables[tbl] {
			continue
		}
		dstCols, _, err := tableColList("main", tbl)
		if err != nil {
			return "", err
		}
		_, srcColSet, err := tableColList("restore_src", tbl)
		if err != nil {
			return "", err
		}
		var common []string
		for _, c := range dstCols {
			if srcColSet[c] {
				common = append(common, c)
			}
		}
		if len(common) == 0 {
			continue
		}
		colSQL := strings.Join(common, ", ")
		if _, err := tx.ExecContext(ctx, `INSERT INTO main.`+tbl+` (`+colSQL+`) SELECT `+colSQL+` FROM restore_src.`+tbl+filter); err != nil {
			return "", fmt.Errorf("copy %s: %w", tbl, err)
		}
	}

	if _, err := tx.ExecContext(ctx, "DELETE FROM main.meta WHERE key LIKE 'backup.%'"); err != nil {
		return "", err
	}
	// Clear derived search indexes before FK validation so replaced rows never leave stale references.
	if _, err := tx.ExecContext(ctx, `DELETE FROM file_index`); err != nil {
		return "", fmt.Errorf("clear file index: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM item_urls`); err != nil {
		return "", fmt.Errorf("clear page index: %w", err)
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM items_fts`); err != nil {
		return "", fmt.Errorf("clear fts: %w", err)
	}
	if recovery != nil {
		if err := finishRecovery(ctx, tx, *recovery); err != nil {
			return "", err
		}
	}
	if _, err := tx.ExecContext(ctx, pruneOfflinePins); err != nil {
		return "", fmt.Errorf("clean up restored offline pins: %w", err)
	}
	d.ftsRows = make(map[string]int64)
	d.ftsKeys = [512]string{}
	d.ftsNext = 0

	var itemIDs []string
	irows, err := tx.QueryContext(ctx, `SELECT id FROM main.items WHERE deleted_at IS NULL`)
	if err != nil {
		return "", err
	}
	for irows.Next() {
		var id string
		if err := irows.Scan(&id); err != nil {
			irows.Close()
			return "", err
		}
		itemIDs = append(itemIDs, id)
	}
	irows.Close()
	if err := irows.Err(); err != nil {
		return "", err
	}

	for _, id := range itemIDs {
		if err := d.insertItemFTSTx(ctx, tx, id); err != nil {
			return "", fmt.Errorf("reindex restored item %s: %w", id, err)
		}
	}
	if _, err := tx.ExecContext(ctx, `INSERT INTO main.meta (key, value) VALUES ('search_nfc_version', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, searchNFCVersion); err != nil {
		return "", fmt.Errorf("set restored search_nfc_version: %w", err)
	}

	var libID string
	_ = tx.QueryRowContext(ctx, `SELECT value FROM main.meta WHERE key = 'library_id'`).Scan(&libID)
	libID = strings.TrimSpace(libID)
	if libID == "" {
		libID = d.NewID()
		_, _ = tx.ExecContext(ctx, `INSERT INTO main.meta (key, value) VALUES ('library_id', ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, libID)
	}

	var restoredReloc string
	_ = tx.QueryRowContext(ctx, `SELECT value FROM main.meta WHERE key = 'library.relocated_to'`).Scan(&restoredReloc)

	if err := tx.Commit(); err != nil {
		return "", err
	}

	d.libMu.Lock()
	d.libID = libID
	d.relocatedTo = strings.TrimSpace(restoredReloc)
	d.libMu.Unlock()
	return libID, nil
}

func (d *DB) Close() error {
	return d.sql.Close()
}

func (d *DB) NewID() string {
	return ulid.MustNew(ulid.Timestamp(time.Now().UTC()), d.entropy).String()
}

func clampImportTime(ts, now time.Time) time.Time {
	ts = ts.UTC()
	epoch := time.Unix(0, 0).UTC()
	if ts.IsZero() || ts.Before(epoch) {
		return epoch
	}
	if ts.After(now) {
		return now
	}
	return ts
}

// NewIDAt generates a ULID at ts without mutating the shared monotonic entropy
// stream, embedding tieBits&0x3fffff in the top entropy bits for intra-ms order.
func (d *DB) NewIDAt(ts time.Time, tieBits uint32) string {
	clamped := clampImportTime(ts, time.Now().UTC())
	var u ulid.ULID
	_ = u.SetTime(ulid.Timestamp(clamped))
	_, _ = rand.Read(u[6:])
	tie := tieBits & 0x3fffff
	u[6] = byte(tie >> 14)
	u[7] = byte(tie >> 6)
	u[8] = byte((tie&0x3f)<<2) | (u[8] & 0x03)
	return u.String()
}

func (d *DB) withWriteLock(ctx context.Context, fn func(tx *sql.Tx) error) error {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if err := fn(tx); err != nil {
		return err
	}
	return tx.Commit()
}

type sqlExecer interface {
	sqlQueryer
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

func (d *DB) nextSeqTx(ctx context.Context, tx sqlExecer) (int64, error) {
	var cur int64
	if err := tx.QueryRowContext(ctx, `SELECT CAST(value AS INTEGER) FROM meta WHERE key = 'seq'`).Scan(&cur); err != nil {
		return 0, err
	}
	next := cur + 1
	if _, err := tx.ExecContext(ctx, `UPDATE meta SET value = ? WHERE key = 'seq'`, fmt.Sprintf("%d", next)); err != nil {
		return 0, err
	}
	return next, nil
}

func (d *DB) LatestSeq(ctx context.Context) (int64, error) {
	var cur int64
	err := d.sql.QueryRowContext(ctx, `SELECT CAST(value AS INTEGER) FROM meta WHERE key = 'seq'`).Scan(&cur)
	return cur, err
}

func (d *DB) AppendEvent(ctx context.Context, evType, actorID string, payload any) (*model.Event, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	ev := &model.Event{
		Type:      evType,
		ActorID:   actorID,
		Timestamp: time.Now().UTC(),
		Payload:   payload,
	}
	if err := d.appendEventTx(ctx, tx, ev); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return ev, nil
}

func (d *DB) appendEventTx(ctx context.Context, tx sqlExecer, ev *model.Event) error {
	if ev.Seq == 0 {
		seq, err := d.nextSeqTx(ctx, tx)
		if err != nil {
			return err
		}
		ev.Seq = seq
	}
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now().UTC()
	}
	payloadBytes, err := json.Marshal(ev.Payload)
	if err != nil {
		payloadBytes = []byte("{}")
	}
	_, err = tx.ExecContext(ctx,
		`INSERT INTO events (seq, type, channel_id, thread_id, item_id, actor_id, payload_json, created_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		ev.Seq, ev.Type, ev.ChannelID, ev.ThreadID, ev.ItemID, ev.ActorID, string(payloadBytes), ev.Timestamp.Format(time.RFC3339Nano),
	)
	return err
}

func (d *DB) seedDefaults(ctx context.Context) error {
	var count int
	if err := d.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM channels`).Scan(&count); err != nil {
		return err
	}
	if count > 0 {
		return nil
	}

	now := time.Now().UTC().Format(time.RFC3339Nano)
	ttl14d := int64(14 * 24 * 3600)

	defaults := []struct {
		slug        string
		name        string
		icon        string
		kind        string
		defaultView string
		ttl         *int64
	}{
		{"_", "_", "⚡", "scratchpad", "stream", &ttl14d},
		{"general", "general", "📬", "stream", "stream", nil},
		{"audio", "audio", "🎛️", "stream", "stream", nil},
		{"dev-inspo", "dev-inspo", "💻", "stream", "stream", nil},
		{"inspo", "inspo", "✨", "stream", "grid", nil},
		{"notes", "notes", "📝", "stream", "stream", nil},
		{"misc", "misc", "📦", "stream", "stream", nil},
	}

	for i, ch := range defaults {
		id := d.NewID()
		_, err := d.sql.ExecContext(ctx,
			`INSERT INTO channels (id, slug, name, icon, position, kind, default_view, default_ttl_sec, created_at)
			 VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			id, ch.slug, ch.name, ch.icon, i, ch.kind, ch.defaultView, ch.ttl, now,
		)
		if err != nil {
			return err
		}
	}
	return nil
}

func (d *DB) deleteItemFTSTx(ctx context.Context, tx *sql.Tx, itemID string) error {
	if _, err := tx.ExecContext(ctx, `DELETE FROM file_index WHERE item_id = ?`, itemID); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM item_urls WHERE item_id = ?`, itemID); err != nil {
		return err
	}
	// A rollback or another writer may have reused the row ID. Always verify the item ID.
	if rowID, ok := d.ftsRows[itemID]; ok {
		res, err := tx.ExecContext(ctx, `DELETE FROM items_fts WHERE rowid = ? AND item_id = ?`, rowID, itemID)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err == nil && n == 1 {
			return nil
		}
	}
	_, err := tx.ExecContext(ctx, `DELETE FROM items_fts WHERE item_id = ?`, itemID)
	return err
}

func (d *DB) reindexItemTx(ctx context.Context, tx *sql.Tx, itemID string) error {
	if err := d.deleteItemFTSTx(ctx, tx, itemID); err != nil {
		return err
	}

	return d.insertItemFTSTx(ctx, tx, itemID)
}

func (d *DB) insertItemFTSTx(ctx context.Context, tx *sql.Tx, itemID string) error {
	return d.indexItemTx(ctx, tx, itemID, true)
}

func (d *DB) indexItemTx(ctx context.Context, tx *sql.Tx, itemID string, updateFileIndex bool) error {
	var body, sourceName string
	var deletedAt sql.NullString
	err := tx.QueryRowContext(ctx, `SELECT body, deleted_at, CASE
	    WHEN json_valid(metadata_json) AND json_extract(metadata_json, '$.derived_kind') IN ('audio_loop','video_clip','image_crop','video_frame')
	        THEN COALESCE(json_extract(metadata_json, '$.source_filename'), '')
	    WHEN json_valid(metadata_json) AND json_extract(metadata_json, '$.derived_kind') = 'tab_collection' THEN 'Tab Dump'
	    ELSE '' END FROM items WHERE id = ?`, itemID).Scan(&body, &deletedAt, &sourceName)
	if errors.Is(err, sql.ErrNoRows) || deletedAt.Valid {
		return nil
	}
	if err != nil {
		return err
	}

	var filenames, extracted []string
	hasFiles := false
	if sourceName != "" {
		filenames = append(filenames, sourceName)
	}
	rows, err := tx.QueryContext(ctx, `SELECT filename, extracted_text FROM attachments WHERE item_id = ? AND deleted_at IS NULL`, itemID)
	if err != nil {
		return err
	}
	for rows.Next() {
		hasFiles = true
		var fn, ext string
		if err := rows.Scan(&fn, &ext); err == nil {
			if fn != "" {
				filenames = append(filenames, fn)
			}
			if ext != "" {
				extracted = append(extracted, ext)
			}
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if hasFiles && updateFileIndex {
		if err := indexFiles(ctx, tx, "a.item_id = ?", itemID); err != nil {
			return err
		}
	}

	var linkParts, urls []string
	lrows, err := tx.QueryContext(ctx, `SELECT url, canonical_url, domain, title, description, article_text FROM link_embeds WHERE item_id = ?`, itemID)
	if err != nil {
		return err
	}
	for lrows.Next() {
		var u, canonical, dom, title, desc, articleText string
		if err := lrows.Scan(&u, &canonical, &dom, &title, &desc, &articleText); err == nil {
			urls = append(urls, u, canonical)
			linkParts = append(linkParts, u, dom, title, desc, articleText)
			if canonical != "" && canonical != u {
				linkParts = append(linkParts, canonical)
			}
		}
	}
	lrows.Close()

	var tagNames string
	err = tx.QueryRowContext(ctx, `
		SELECT COALESCE(group_concat(name, ' ' ORDER BY name), '') FROM tags WHERE id IN (
			SELECT tag_id FROM item_tags WHERE item_id = ?1
			UNION ALL
			SELECT at.tag_id FROM attachments a JOIN attachment_tags at ON at.attachment_id = a.id
			WHERE a.item_id = ?1 AND a.deleted_at IS NULL
		)`, itemID).Scan(&tagNames)
	if err != nil {
		return err
	}

	return d.writeItemFTSTx(ctx, tx, itemID, body, strings.Join(filenames, " "),
		strings.Join(extracted, " "), strings.Join(linkParts, " "), tagNames, urls...)
}

const searchNFCVersion = "1"

func normalizeSearchText(s string) string {
	if s == "" || norm.NFC.IsNormalString(s) {
		return s
	}
	return norm.NFC.String(s)
}

func (d *DB) migrateSearchNFC(ctx context.Context) error {
	var version string
	err := d.sql.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'search_nfc_version'`).Scan(&version)
	if err == nil && version == searchNFCVersion {
		return nil
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("read search_nfc_version: %w", err)
	}

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	type ftsRow struct {
		rowID     int64
		itemID    string
		body      string
		filenames string
		extracted string
		links     string
		tags      string
	}
	var dirtyFTS []ftsRow
	rows, err := tx.QueryContext(ctx, `
		SELECT rowid, COALESCE(item_id, ''), COALESCE(body, ''), COALESCE(filenames, ''),
		       COALESCE(extracted_text, ''), COALESCE(link_text, ''), COALESCE(tags, '')
		FROM items_fts
	`)
	if err != nil {
		return fmt.Errorf("scan items_fts for NFC migration: %w", err)
	}
	for rows.Next() {
		var r ftsRow
		if err := rows.Scan(&r.rowID, &r.itemID, &r.body, &r.filenames, &r.extracted, &r.links, &r.tags); err != nil {
			rows.Close()
			return err
		}
		if !norm.NFC.IsNormalString(r.body) ||
			!norm.NFC.IsNormalString(r.filenames) ||
			!norm.NFC.IsNormalString(r.extracted) ||
			!norm.NFC.IsNormalString(r.links) ||
			!norm.NFC.IsNormalString(r.tags) {
			dirtyFTS = append(dirtyFTS, r)
		}
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return err
	}
	rows.Close()

	for _, r := range dirtyFTS {
		if _, err := tx.ExecContext(ctx, `DELETE FROM items_fts WHERE rowid = ? AND item_id = ?`, r.rowID, r.itemID); err != nil {
			return fmt.Errorf("delete non-NFC fts row %s: %w", r.itemID, err)
		}
		if _, err := tx.ExecContext(ctx,
			`INSERT INTO items_fts (item_id, body, filenames, extracted_text, link_text, tags) VALUES (?, ?, ?, ?, ?, ?)`,
			r.itemID,
			normalizeSearchText(r.body),
			normalizeSearchText(r.filenames),
			normalizeSearchText(r.extracted),
			normalizeSearchText(r.links),
			normalizeSearchText(r.tags),
		); err != nil {
			return fmt.Errorf("reinsert NFC fts row %s: %w", r.itemID, err)
		}
	}

	type fileRow struct {
		id        string
		extension string
		filename  string
		audioText string
	}
	var dirtyFiles []fileRow
	frows, err := tx.QueryContext(ctx, `SELECT id, COALESCE(extension, ''), COALESCE(filename, ''), COALESCE(audio_text, '') FROM file_index`)
	if err != nil {
		return fmt.Errorf("scan file_index for NFC migration: %w", err)
	}
	for frows.Next() {
		var r fileRow
		if err := frows.Scan(&r.id, &r.extension, &r.filename, &r.audioText); err != nil {
			frows.Close()
			return err
		}
		normExt := strings.ToLower(normalizeSearchText(r.extension))
		normName := strings.ToLower(normalizeSearchText(r.filename))
		normAudio := strings.ToLower(normalizeSearchText(r.audioText))
		if normExt != r.extension || normName != r.filename || normAudio != r.audioText {
			dirtyFiles = append(dirtyFiles, fileRow{id: r.id, extension: normExt, filename: normName, audioText: normAudio})
		}
	}
	if err := frows.Err(); err != nil {
		frows.Close()
		return err
	}
	frows.Close()

	for _, r := range dirtyFiles {
		if _, err := tx.ExecContext(ctx,
			`UPDATE file_index SET extension = ?, filename = ?, audio_text = NULLIF(?, '') WHERE id = ?`,
			r.extension, r.filename, r.audioText, r.id,
		); err != nil {
			return fmt.Errorf("normalize file_index row %s: %w", r.id, err)
		}
	}

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO meta (key, value) VALUES ('search_nfc_version', ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value
	`, searchNFCVersion); err != nil {
		return fmt.Errorf("set search_nfc_version: %w", err)
	}
	return tx.Commit()
}

func (d *DB) writeItemFTSTx(ctx context.Context, tx *sql.Tx, itemID, body, filenames, extracted, links, tags string, urls ...string) error {
	if err := indexURLs(ctx, tx, itemID, body, urls...); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO items_fts (item_id, body, filenames, extracted_text, link_text, tags) VALUES (?, ?, ?, ?, ?, ?)`,
		itemID,
		normalizeSearchText(body),
		normalizeSearchText(filenames),
		normalizeSearchText(extracted),
		normalizeSearchText(links),
		normalizeSearchText(tags),
	)
	if err != nil {
		return err
	}
	if rowID, err := res.LastInsertId(); err == nil {
		if _, known := d.ftsRows[itemID]; !known {
			delete(d.ftsRows, d.ftsKeys[d.ftsNext])
			d.ftsKeys[d.ftsNext] = itemID
			d.ftsNext = (d.ftsNext + 1) % len(d.ftsKeys)
		}
		d.ftsRows[itemID] = rowID
	}
	return nil
}

// sortableTimeLayout is fixed-width UTC RFC3339Nano so SQLite string ordering matches chronological order exactly.
const sortableTimeLayout = "2006-01-02T15:04:05.000000000Z"

func formatSortableTime(t time.Time) string {
	return t.UTC().Format(sortableTimeLayout)
}

func parseTime(s string) time.Time {
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t
	}
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

func parseTimeStrict(s string) (time.Time, bool) {
	if s == "" || strings.TrimSpace(s) != s {
		return time.Time{}, false
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return time.Time{}, false
	}
	return t.UTC(), true
}

func isItemExpiredAt(expiresAt sql.NullString, pinned bool, evalNow time.Time) bool {
	if pinned || !expiresAt.Valid || expiresAt.String == "" {
		return false
	}
	exp, ok := parseTimeStrict(expiresAt.String)
	if !ok {
		return true
	}
	return !exp.After(evalNow.UTC())
}

func formatTimePtr(t *time.Time) any {
	if t == nil {
		return nil
	}
	return formatSortableTime(*t)
}

func parseNullTime(ns sql.NullString) *time.Time {
	if !ns.Valid || ns.String == "" {
		return nil
	}
	t := parseTime(ns.String)
	return &t
}

var channelSlugRegex = regexp.MustCompile(`^[a-z0-9_][a-z0-9_-]{0,63}$`)

const maxSymbolIconBytes = 64

// ValidateSymbolIcon trims surrounding whitespace and validates an optional
// category or channel symbol icon ID. Empty string clears back to default.
func ValidateSymbolIcon(raw string) (string, error) {
	if !utf8.ValidString(raw) || strings.IndexFunc(raw, unicode.IsControl) >= 0 {
		return "", fmt.Errorf("%w: icon cannot contain control characters", ErrInvalidInput)
	}
	icon := strings.TrimSpace(raw)
	if len(icon) > maxSymbolIconBytes {
		return "", fmt.Errorf("%w: icon must be at most %d bytes", ErrInvalidInput, maxSymbolIconBytes)
	}
	return icon, nil
}

// ValidateRowTint validates an optional sidebar row-wash tint hue.
// Empty string clears back to the monochrome default.
func ValidateRowTint(raw string) (string, error) {
	switch raw {
	case "", "amber", "coral", "sage", "teal", "sky", "violet", "rose":
		return raw, nil
	default:
		return "", fmt.Errorf("%w: invalid tint %q", ErrInvalidInput, raw)
	}
}

func ValidateChannelSlug(raw string) (string, error) {
	s := strings.ToLower(strings.TrimPrefix(strings.TrimSpace(raw), "#"))
	if !channelSlugRegex.MatchString(s) {
		return "", fmt.Errorf("%w: invalid channel slug %q", ErrInvalidInput, raw)
	}
	return s, nil
}

func slugify(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	if s == "_" {
		return "_"
	}
	var b strings.Builder
	prevDash := false
	for _, r := range s {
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
		return "channel"
	}
	return res
}
