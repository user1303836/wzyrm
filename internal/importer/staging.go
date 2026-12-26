package importer

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	_ "modernc.org/sqlite"
)

const stagingSchemaSQL = `
CREATE TABLE IF NOT EXISTS staged_messages (
	seq          INTEGER PRIMARY KEY AUTOINCREMENT,
	message_id   TEXT NOT NULL UNIQUE,
	channel_id   TEXT NOT NULL,
	thread_id    TEXT NOT NULL DEFAULT '',
	timestamp_ns INTEGER NOT NULL,
	payload_json TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_staged_messages_order
	ON staged_messages((CASE WHEN thread_id = '' THEN 0 ELSE 1 END), channel_id, timestamp_ns, message_id);

CREATE TABLE IF NOT EXISTS staged_attachments (
	att_ref    TEXT PRIMARY KEY,
	message_id TEXT NOT NULL,
	channel_id TEXT NOT NULL,
	att_json   TEXT NOT NULL,
	msg_json   TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS staged_meta (
	key   TEXT PRIMARY KEY,
	value TEXT NOT NULL
);
`

type StagingDB struct {
	mu   sync.Mutex
	path string
	sql  *sql.DB
}

func sanitizeImportFileID(id string) (string, error) {
	s := strings.TrimSpace(id)
	if s == "" || len(s) > 128 {
		return "", fmt.Errorf("%w: invalid id", ErrUnsafePath)
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || c == '_' || c == '-'
		if !ok {
			return "", fmt.Errorf("%w: invalid characters in id", ErrUnsafePath)
		}
	}
	return s, nil
}

func ImportTempDir(dataDir string) string {
	return filepath.Join(dataDir, "tmp", "imports")
}

func StagingDBPath(dataDir, batchID string) (string, error) {
	safe, err := sanitizeImportFileID(batchID)
	if err != nil {
		return "", err
	}
	return filepath.Join(ImportTempDir(dataDir), safe+".db"), nil
}

func stagingSQLiteURI(path string) string {
	return "file:" + (&url.URL{Path: path}).EscapedPath() +
		"?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)&_pragma=synchronous(NORMAL)"
}

func OpenStagingDB(dataDir, batchID string) (*StagingDB, error) {
	dbPath, err := StagingDBPath(dataDir, batchID)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Dir(dbPath), 0o700); err != nil {
		return nil, fmt.Errorf("mkdir staging dir: %w", err)
	}
	// Pre-create with 0600 permissions before sqlite opens it.
	if f, err := os.OpenFile(dbPath, os.O_CREATE|os.O_RDWR, 0o600); err == nil {
		_ = f.Chmod(0o600)
		_ = f.Close()
	} else {
		return nil, fmt.Errorf("create staging file: %w", err)
	}

	conn, err := sql.Open("sqlite", stagingSQLiteURI(dbPath))
	if err != nil {
		return nil, fmt.Errorf("open staging sqlite: %w", err)
	}
	conn.SetMaxOpenConns(1)
	conn.SetMaxIdleConns(1)

	if _, err := conn.Exec(stagingSchemaSQL); err != nil {
		_ = conn.Close()
		return nil, fmt.Errorf("init staging schema: %w", err)
	}
	return &StagingDB{path: dbPath, sql: conn}, nil
}

func (s *StagingDB) Path() string { return s.path }

func (s *StagingDB) Close() error {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sql == nil {
		return nil
	}
	err := s.sql.Close()
	s.sql = nil
	return err
}

func (s *StagingDB) Reset(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sql == nil {
		return errors.New("staging db closed")
	}
	tx, err := s.sql.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for _, stmt := range []string{
		`DELETE FROM staged_messages`,
		`DELETE FROM staged_attachments`,
		`DELETE FROM staged_meta`,
	} {
		if _, err := tx.ExecContext(ctx, stmt); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *StagingDB) AppendMessages(ctx context.Context, msgs []NormalizedMessage) (int, error) {
	if len(msgs) == 0 {
		return 0, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sql == nil {
		return 0, errors.New("staging db closed")
	}

	tx, err := s.sql.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()

	msgStmt, err := tx.PrepareContext(ctx, `
		INSERT INTO staged_messages (message_id, channel_id, thread_id, timestamp_ns, payload_json)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(message_id) DO NOTHING`)
	if err != nil {
		return 0, err
	}
	defer msgStmt.Close()

	attStmt, err := tx.PrepareContext(ctx, `
		INSERT INTO staged_attachments (att_ref, message_id, channel_id, att_json, msg_json)
		VALUES (?, ?, ?, ?, ?)
		ON CONFLICT(att_ref) DO UPDATE SET
			att_json = excluded.att_json,
			msg_json = excluded.msg_json`)
	if err != nil {
		return 0, err
	}
	defer attStmt.Close()

	inserted := 0
	for i := range msgs {
		if msgs[i].ID == "" {
			continue
		}
		normalizeMessageAttachmentRefs(&msgs[i])
		m := msgs[i]
		payload, err := json.Marshal(m)
		if err != nil {
			return inserted, err
		}
		res, err := msgStmt.ExecContext(ctx, m.ID, m.ChannelID, m.ThreadID, m.Timestamp.UTC().UnixNano(), string(payload))
		if err != nil {
			return inserted, err
		}
		if n, _ := res.RowsAffected(); n > 0 {
			inserted++
		}
		for _, att := range m.Attachments {
			if att.Ref == "" {
				continue
			}
			attJSON, err := json.Marshal(att)
			if err != nil {
				return inserted, err
			}
			if _, err := attStmt.ExecContext(ctx, att.Ref, m.ID, m.ChannelID, string(attJSON), string(payload)); err != nil {
				return inserted, err
			}
		}
	}
	return inserted, tx.Commit()
}

func normalizeMessageAttachmentRefs(msg *NormalizedMessage) {
	if msg == nil || len(msg.Attachments) == 0 {
		return
	}
	seenRef := make(map[string]struct{}, len(msg.Attachments))
	for j := range msg.Attachments {
		ref := strings.TrimSpace(msg.Attachments[j].Ref)
		if ref == "" {
			attID := strings.TrimSpace(msg.Attachments[j].ID)
			if attID == "" {
				attID = strconv.Itoa(j)
			}
			ref = msg.ID + ":" + attID
		}
		if _, dup := seenRef[ref]; dup {
			base := ref
			for suffix := j; ; suffix++ {
				cand := base + "-" + strconv.Itoa(suffix)
				if _, exists := seenRef[cand]; !exists {
					ref = cand
					break
				}
			}
		}
		seenRef[ref] = struct{}{}
		msg.Attachments[j].Ref = ref
	}
}

func (s *StagingDB) LookupAttachment(ctx context.Context, attRef string) (NormalizedMessage, NormalizedAttachment, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sql == nil {
		return NormalizedMessage{}, NormalizedAttachment{}, false, errors.New("staging db closed")
	}
	var attJSON, msgJSON string
	err := s.sql.QueryRowContext(ctx, `SELECT att_json, msg_json FROM staged_attachments WHERE att_ref = ?`, attRef).Scan(&attJSON, &msgJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return NormalizedMessage{}, NormalizedAttachment{}, false, nil
	}
	if err != nil {
		return NormalizedMessage{}, NormalizedAttachment{}, false, err
	}
	var att NormalizedAttachment
	var msg NormalizedMessage
	if err := json.Unmarshal([]byte(attJSON), &att); err != nil {
		return NormalizedMessage{}, NormalizedAttachment{}, false, err
	}
	if err := json.Unmarshal([]byte(msgJSON), &msg); err != nil {
		return NormalizedMessage{}, NormalizedAttachment{}, false, err
	}
	return msg, att, true, nil
}

func (s *StagingDB) UpdateAttachmentURL(ctx context.Context, attRef, newURL string, expiresAt *time.Time) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sql == nil {
		return nil
	}
	var attJSON string
	err := s.sql.QueryRowContext(ctx, `SELECT att_json FROM staged_attachments WHERE att_ref = ?`, attRef).Scan(&attJSON)
	if err != nil {
		return err
	}
	var att NormalizedAttachment
	if err := json.Unmarshal([]byte(attJSON), &att); err != nil {
		return err
	}
	att.URL = newURL
	att.ExpiresAt = expiresAt
	att.MediaStatus = MediaStatusCDNLive
	updated, err := json.Marshal(att)
	if err != nil {
		return err
	}
	_, err = s.sql.ExecContext(ctx, `UPDATE staged_attachments SET att_json = ? WHERE att_ref = ?`, string(updated), attRef)
	return err
}

func (s *StagingDB) ListOrderedChunk(ctx context.Context, afterIsThread bool, afterChannel string, afterTS int64, afterMsgID string, limit int) ([]NormalizedMessage, error) {
	if limit <= 0 {
		limit = 50
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sql == nil {
		return nil, errors.New("staging db closed")
	}
	var rows *sql.Rows
	var err error
	if afterChannel == "" && afterMsgID == "" {
		rows, err = s.sql.QueryContext(ctx, `
			SELECT payload_json
			FROM staged_messages
			ORDER BY (CASE WHEN thread_id = '' THEN 0 ELSE 1 END) ASC, channel_id ASC, timestamp_ns ASC, message_id ASC
			LIMIT ?`, limit)
	} else {
		afterFlag := 0
		if afterIsThread {
			afterFlag = 1
		}
		rows, err = s.sql.QueryContext(ctx, `
			SELECT payload_json
			FROM staged_messages
			WHERE ((CASE WHEN thread_id = '' THEN 0 ELSE 1 END) > ?)
			   OR ((CASE WHEN thread_id = '' THEN 0 ELSE 1 END) = ? AND channel_id > ?)
			   OR ((CASE WHEN thread_id = '' THEN 0 ELSE 1 END) = ? AND channel_id = ? AND timestamp_ns > ?)
			   OR ((CASE WHEN thread_id = '' THEN 0 ELSE 1 END) = ? AND channel_id = ? AND timestamp_ns = ? AND message_id > ?)
			ORDER BY (CASE WHEN thread_id = '' THEN 0 ELSE 1 END) ASC, channel_id ASC, timestamp_ns ASC, message_id ASC
			LIMIT ?`,
			afterFlag,
			afterFlag, afterChannel,
			afterFlag, afterChannel, afterTS,
			afterFlag, afterChannel, afterTS, afterMsgID,
			limit)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]NormalizedMessage, 0, limit)
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var m NormalizedMessage
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *StagingDB) ListByIDsOrdered(ctx context.Context, ids []string) ([]NormalizedMessage, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sql == nil {
		return nil, errors.New("staging db closed")
	}
	idsJSON, err := json.Marshal(ids)
	if err != nil {
		return nil, err
	}
	rows, err := s.sql.QueryContext(ctx, `
		SELECT payload_json
		FROM staged_messages
		WHERE message_id IN (SELECT value FROM json_each(?))
		ORDER BY (CASE WHEN thread_id = '' THEN 0 ELSE 1 END) ASC, channel_id ASC, timestamp_ns ASC, message_id ASC`, string(idsJSON))
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]NormalizedMessage, 0, len(ids))
	for rows.Next() {
		var raw string
		if err := rows.Scan(&raw); err != nil {
			return nil, err
		}
		var m NormalizedMessage
		if err := json.Unmarshal([]byte(raw), &m); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func (s *StagingDB) CountMessages(ctx context.Context) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sql == nil {
		return 0, errors.New("staging db closed")
	}
	var n int
	err := s.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM staged_messages`).Scan(&n)
	return n, err
}

func (s *StagingDB) SetMeta(ctx context.Context, key, val string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sql == nil {
		return errors.New("staging db closed")
	}
	_, err := s.sql.ExecContext(ctx, `
		INSERT INTO staged_meta (key, value) VALUES (?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, val)
	return err
}

func (s *StagingDB) GetMeta(ctx context.Context, key string) (string, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sql == nil {
		return "", false, errors.New("staging db closed")
	}
	var val string
	err := s.sql.QueryRowContext(ctx, `SELECT value FROM staged_meta WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, err
	}
	return val, true, nil
}

func RemoveStagingDB(dataDir, batchID string) error {
	dbPath, err := StagingDBPath(dataDir, batchID)
	if err != nil {
		return err
	}
	var firstErr error
	for _, p := range []string{dbPath, dbPath + "-wal", dbPath + "-shm"} {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func StagingDBExists(dataDir, batchID string) bool {
	dbPath, err := StagingDBPath(dataDir, batchID)
	if err != nil {
		return false
	}
	st, err := os.Stat(dbPath)
	return err == nil && st.Mode().IsRegular()
}

func CleanupStaleImportTemp(dataDir string, maxAge time.Duration, keepBatchIDs, keepArchiveIDs map[string]bool) error {
	if maxAge <= 0 {
		maxAge = 7 * 24 * time.Hour
	}
	root := ImportTempDir(dataDir)
	cutoff := time.Now().Add(-maxAge)

	entries, err := os.ReadDir(root)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, e := range entries {
		name := e.Name()
		full := filepath.Join(root, name)
		if e.IsDir() && name == "archives" {
			aEntries, err := os.ReadDir(full)
			if err != nil {
				continue
			}
			for _, ae := range aEntries {
				aid := ae.Name()
				if keepArchiveIDs[aid] {
					continue
				}
				info, err := ae.Info()
				if err != nil || !info.ModTime().Before(cutoff) {
					continue
				}
				_ = os.RemoveAll(filepath.Join(full, aid))
			}
			continue
		}
		if e.IsDir() {
			continue
		}
		if strings.HasSuffix(name, ".db") || strings.HasSuffix(name, ".db-wal") || strings.HasSuffix(name, ".db-shm") {
			base := strings.TrimSuffix(strings.TrimSuffix(strings.TrimSuffix(name, "-wal"), "-shm"), ".db")
			if keepBatchIDs[base] {
				continue
			}
			info, err := e.Info()
			if err != nil || !info.ModTime().Before(cutoff) {
				continue
			}
			_ = os.Remove(full)
		}
	}
	return nil
}
