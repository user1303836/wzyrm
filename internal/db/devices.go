package db

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

const (
	DeviceTokenPrefix = "wzyrm_dev_"
	DefaultPairingTTL = 5 * time.Minute
)

func sha256Hex(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func randomHex(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func generateVerifyCode() (string, error) {
	n, err := rand.Int(rand.Reader, big.NewInt(1_000_000))
	if err != nil {
		return "", err
	}
	v := n.Int64()
	return fmt.Sprintf("%03d %03d", v/1000, v%1000), nil
}

func normalizeDeviceKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "desktop", "mac", "macos", "windows", "linux":
		return "desktop"
	case "android":
		return "android"
	case "ios", "iphone", "ipad":
		return "ios"
	default:
		return "web"
	}
}

func trimRunes(s string, max int) string {
	s = strings.TrimSpace(s)
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}

func (d *DB) CreatePairingSession(ctx context.Context, ttl time.Duration) (string, *model.PairingSession, error) {
	if ttl <= 0 {
		ttl = DefaultPairingTTL
	}
	pairToken, err := randomHex(24)
	if err != nil {
		return "", nil, err
	}
	code, err := generateVerifyCode()
	if err != nil {
		return "", nil, err
	}

	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	now := time.Now().UTC()
	expiresAt := now.Add(ttl)
	sess := &model.PairingSession{
		ID:         d.NewID(),
		VerifyCode: code,
		Status:     "waiting",
		ExpiresAt:  expiresAt,
		CreatedAt:  now,
	}

	// Prune stale sessions older than 1 hour.
	cutoff := now.Add(-1 * time.Hour).Format(time.RFC3339Nano)
	_, _ = d.sql.ExecContext(ctx, `DELETE FROM pairing_sessions WHERE expires_at < ?`, cutoff)

	_, err = d.sql.ExecContext(ctx, `
		INSERT INTO pairing_sessions (id, token_hash, verify_code, status, expires_at, created_at)
		VALUES (?, ?, ?, 'waiting', ?, ?)
	`, sess.ID, sha256Hex(pairToken), sess.VerifyCode, expiresAt.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err != nil {
		return "", nil, err
	}
	return pairToken, sess, nil
}

// CreateNearbyPairingRequest creates a short-lived (default 3m) pairing session directly in 'requested'
// status for LAN-discovered clients. Access is never granted until the hub owner explicitly approves.
func (d *DB) CreateNearbyPairingRequest(ctx context.Context, deviceName, deviceKind, devicePlatform string, ttl time.Duration) (string, *model.PairingSession, error) {
	if ttl <= 0 {
		ttl = 3 * time.Minute
	}
	pairToken, err := randomHex(24)
	if err != nil {
		return "", nil, err
	}
	code, err := generateVerifyCode()
	if err != nil {
		return "", nil, err
	}
	name := trimRunes(deviceName, 80)
	if name == "" {
		name = "Nearby device"
	}
	kind := normalizeDeviceKind(deviceKind)
	platform := trimRunes(devicePlatform, 80)

	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	now := time.Now().UTC()
	expiresAt := now.Add(ttl)
	sess := &model.PairingSession{
		ID:             d.NewID(),
		VerifyCode:     code,
		Status:         "requested",
		DeviceName:     name,
		DeviceKind:     kind,
		DevicePlatform: platform,
		ExpiresAt:      expiresAt,
		CreatedAt:      now,
	}

	cutoff := now.Add(-1 * time.Hour).Format(time.RFC3339Nano)
	_, _ = d.sql.ExecContext(ctx, `DELETE FROM pairing_sessions WHERE expires_at < ?`, cutoff)

	_, err = d.sql.ExecContext(ctx, `
		INSERT INTO pairing_sessions (id, token_hash, verify_code, status, device_name, device_kind, device_platform, expires_at, created_at)
		VALUES (?, ?, ?, 'requested', ?, ?, ?, ?, ?)
	`, sess.ID, sha256Hex(pairToken), sess.VerifyCode, sess.DeviceName, sess.DeviceKind, sess.DevicePlatform, expiresAt.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano))
	if err != nil {
		return "", nil, err
	}
	return pairToken, sess, nil
}

func scanPairingSession(row interface{ Scan(...any) error }) (*model.PairingSession, string, error) {
	var s model.PairingSession
	var tokenHash, expiresAt, createdAt string
	err := row.Scan(
		&s.ID, &tokenHash, &s.VerifyCode, &s.Status,
		&s.DeviceName, &s.DeviceKind, &s.DevicePlatform,
		&s.IssuedDeviceID, &expiresAt, &createdAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, "", ErrNotFound
	}
	if err != nil {
		return nil, "", err
	}
	s.ExpiresAt = parseTime(expiresAt)
	s.CreatedAt = parseTime(createdAt)
	return &s, tokenHash, nil
}

func (d *DB) RequestPairing(ctx context.Context, pairToken, deviceName, deviceKind, devicePlatform string) (*model.PairingSession, error) {
	pairToken = strings.TrimSpace(pairToken)
	if pairToken == "" {
		return nil, ErrInvalidInput
	}
	tokenHash := sha256Hex(pairToken)

	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	row := d.sql.QueryRowContext(ctx, `
		SELECT id, token_hash, verify_code, status, device_name, device_kind, device_platform, issued_device_id, expires_at, created_at
		FROM pairing_sessions WHERE token_hash = ?
	`, tokenHash)
	sess, _, err := scanPairingSession(row)
	if err != nil {
		return nil, err
	}

	now := time.Now().UTC()
	if now.After(sess.ExpiresAt) {
		if sess.Status == "waiting" || sess.Status == "requested" || sess.Status == "approved" {
			_, _ = d.sql.ExecContext(ctx, `UPDATE pairing_sessions SET status = 'expired' WHERE id = ?`, sess.ID)
		}
		return nil, ErrPairingExpired
	}

	switch sess.Status {
	case "waiting", "requested":
		name := trimRunes(deviceName, 80)
		if name == "" {
			name = "New device"
		}
		kind := normalizeDeviceKind(deviceKind)
		platform := trimRunes(devicePlatform, 80)
		if _, err := d.sql.ExecContext(ctx, `
			UPDATE pairing_sessions
			SET status = 'requested', device_name = ?, device_kind = ?, device_platform = ?
			WHERE id = ?
		`, name, kind, platform, sess.ID); err != nil {
			return nil, err
		}
		sess.Status = "requested"
		sess.DeviceName = name
		sess.DeviceKind = kind
		sess.DevicePlatform = platform
		return sess, nil
	case "expired":
		return nil, ErrPairingExpired
	default:
		return nil, ErrConflict
	}
}

func (d *DB) GetPairingSession(ctx context.Context, id string) (*model.PairingSession, error) {
	row := d.sql.QueryRowContext(ctx, `
		SELECT id, token_hash, verify_code, status, device_name, device_kind, device_platform, issued_device_id, expires_at, created_at
		FROM pairing_sessions WHERE id = ?
	`, strings.TrimSpace(id))
	sess, _, err := scanPairingSession(row)
	if err != nil {
		return nil, err
	}
	d.applyPairingExpiry(ctx, sess)
	return sess, nil
}

func (d *DB) GetPairingSessionByToken(ctx context.Context, id, pairToken string) (*model.PairingSession, error) {
	pairToken = strings.TrimSpace(pairToken)
	if pairToken == "" {
		return nil, ErrNotFound
	}
	row := d.sql.QueryRowContext(ctx, `
		SELECT id, token_hash, verify_code, status, device_name, device_kind, device_platform, issued_device_id, expires_at, created_at
		FROM pairing_sessions WHERE id = ?
	`, strings.TrimSpace(id))
	sess, storedHash, err := scanPairingSession(row)
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare([]byte(storedHash), []byte(sha256Hex(pairToken))) != 1 {
		return nil, ErrNotFound
	}
	d.applyPairingExpiry(ctx, sess)
	return sess, nil
}

func (d *DB) applyPairingExpiry(ctx context.Context, sess *model.PairingSession) {
	if sess == nil {
		return
	}
	if time.Now().UTC().After(sess.ExpiresAt) && (sess.Status == "waiting" || sess.Status == "requested" || sess.Status == "approved") {
		sess.Status = "expired"
		d.writeMu.Lock()
		_, _ = d.sql.ExecContext(ctx, `UPDATE pairing_sessions SET status = 'expired' WHERE id = ? AND status IN ('waiting','requested','approved')`, sess.ID)
		d.writeMu.Unlock()
	}
}

func (d *DB) ApprovePairingSession(ctx context.Context, id string) (*model.PairingSession, *model.Device, string, error) {
	rawHex, err := randomHex(32)
	if err != nil {
		return nil, nil, "", err
	}
	secret := DeviceTokenPrefix + rawHex
	sessionHash := sha256Hex(secret)

	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, "", err
	}
	defer tx.Rollback()

	row := tx.QueryRowContext(ctx, `
		SELECT id, token_hash, verify_code, status, device_name, device_kind, device_platform, issued_device_id, expires_at, created_at
		FROM pairing_sessions WHERE id = ?
	`, strings.TrimSpace(id))
	sess, _, err := scanPairingSession(row)
	if err != nil {
		return nil, nil, "", err
	}

	now := time.Now().UTC()
	if now.After(sess.ExpiresAt) {
		_, _ = tx.ExecContext(ctx, `UPDATE pairing_sessions SET status = 'expired' WHERE id = ?`, sess.ID)
		_ = tx.Commit()
		return nil, nil, "", ErrPairingExpired
	}
	if sess.Status != "requested" {
		return nil, nil, "", ErrConflict
	}

	devName := trimRunes(sess.DeviceName, 80)
	if devName == "" {
		devName = "Paired device"
	}
	dev := &model.Device{
		ID:        d.NewID(),
		Name:      devName,
		Kind:      normalizeDeviceKind(sess.DeviceKind),
		Platform:  trimRunes(sess.DevicePlatform, 80),
		CreatedAt: now,
	}
	nowStr := now.Format(time.RFC3339Nano)

	if _, err := tx.ExecContext(ctx, `
		INSERT INTO devices (id, name, kind, platform, session_hash, created_at)
		VALUES (?, ?, ?, ?, ?, ?)
	`, dev.ID, dev.Name, dev.Kind, dev.Platform, sessionHash, nowStr); err != nil {
		return nil, nil, "", err
	}

	if _, err := tx.ExecContext(ctx, `
		UPDATE pairing_sessions SET status = 'approved', issued_device_id = ? WHERE id = ?
	`, dev.ID, sess.ID); err != nil {
		return nil, nil, "", err
	}

	// Auto-enable require_device_pairing on first paired device unless user already explicitly set it.
	_, _ = tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO user_prefs (key, value_json, updated_at)
		VALUES ('require_device_pairing', 'true', ?)
	`, nowStr)

	if err := tx.Commit(); err != nil {
		return nil, nil, "", err
	}

	sess.Status = "approved"
	sess.IssuedDeviceID = dev.ID
	return sess, dev, secret, nil
}

func (d *DB) DenyPairingSession(ctx context.Context, id string) (*model.PairingSession, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	row := d.sql.QueryRowContext(ctx, `
		SELECT id, token_hash, verify_code, status, device_name, device_kind, device_platform, issued_device_id, expires_at, created_at
		FROM pairing_sessions WHERE id = ?
	`, strings.TrimSpace(id))
	sess, _, err := scanPairingSession(row)
	if err != nil {
		return nil, err
	}
	if sess.Status != "waiting" && sess.Status != "requested" {
		return nil, ErrConflict
	}
	if _, err := d.sql.ExecContext(ctx, `UPDATE pairing_sessions SET status = 'denied' WHERE id = ?`, sess.ID); err != nil {
		return nil, err
	}
	sess.Status = "denied"
	return sess, nil
}

func (d *DB) ClaimPairingSession(ctx context.Context, id, pairToken string) (*model.PairingSession, *model.Device, error) {
	pairToken = strings.TrimSpace(pairToken)
	if pairToken == "" {
		return nil, nil, ErrNotFound
	}

	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	row := tx.QueryRowContext(ctx, `
		SELECT id, token_hash, verify_code, status, device_name, device_kind, device_platform, issued_device_id, expires_at, created_at
		FROM pairing_sessions WHERE id = ?
	`, strings.TrimSpace(id))
	sess, storedHash, err := scanPairingSession(row)
	if err != nil {
		return nil, nil, err
	}
	if subtle.ConstantTimeCompare([]byte(storedHash), []byte(sha256Hex(pairToken))) != 1 {
		return nil, nil, ErrNotFound
	}

	now := time.Now().UTC()
	if now.After(sess.ExpiresAt) {
		_, _ = tx.ExecContext(ctx, `UPDATE pairing_sessions SET status = 'expired' WHERE id = ?`, sess.ID)
		_ = tx.Commit()
		return nil, nil, ErrPairingExpired
	}
	if sess.Status != "approved" || sess.IssuedDeviceID == "" {
		return nil, nil, ErrConflict
	}

	res, err := tx.ExecContext(ctx, `UPDATE pairing_sessions SET status = 'claimed' WHERE id = ? AND status = 'approved'`, sess.ID)
	if err != nil {
		return nil, nil, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return nil, nil, ErrConflict
	}

	var dev model.Device
	var createdAt string
	var lastSeen, revokedAt sql.NullString
	err = tx.QueryRowContext(ctx, `
		SELECT id, name, kind, platform, created_at, last_seen_at, revoked_at
		FROM devices WHERE id = ? AND revoked_at IS NULL
	`, sess.IssuedDeviceID).Scan(&dev.ID, &dev.Name, &dev.Kind, &dev.Platform, &createdAt, &lastSeen, &revokedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil, ErrNotFound
	}
	if err != nil {
		return nil, nil, err
	}
	nowStr := now.Format(time.RFC3339Nano)
	_, _ = tx.ExecContext(ctx, `UPDATE devices SET last_seen_at = ? WHERE id = ?`, nowStr, dev.ID)
	dev.CreatedAt = parseTime(createdAt)
	dev.LastSeenAt = &now

	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	sess.Status = "claimed"
	return sess, &dev, nil
}

func (d *DB) AuthenticateDeviceSession(ctx context.Context, secret string) (*model.Device, error) {
	secret = strings.TrimSpace(secret)
	if !strings.HasPrefix(secret, DeviceTokenPrefix) {
		return nil, ErrNotFound
	}
	hashHex := sha256Hex(secret)

	var dev model.Device
	var createdAt string
	var lastSeen, revokedAt sql.NullString
	err := d.sql.QueryRowContext(ctx, `
		SELECT id, name, kind, platform, created_at, last_seen_at, revoked_at
		FROM devices WHERE session_hash = ?
	`, hashHex).Scan(&dev.ID, &dev.Name, &dev.Kind, &dev.Platform, &createdAt, &lastSeen, &revokedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if revokedAt.Valid {
		return nil, ErrNotFound
	}
	dev.CreatedAt = parseTime(createdAt)
	dev.LastSeenAt = parseNullTime(lastSeen)

	now := time.Now().UTC()
	if dev.LastSeenAt == nil || now.Sub(*dev.LastSeenAt) >= 60*time.Second {
		d.writeMu.Lock()
		_, _ = d.sql.ExecContext(ctx, `UPDATE devices SET last_seen_at = ? WHERE id = ? AND revoked_at IS NULL`, now.Format(time.RFC3339Nano), dev.ID)
		d.writeMu.Unlock()
		dev.LastSeenAt = &now
	}
	return &dev, nil
}

func (d *DB) ListDevices(ctx context.Context) ([]model.Device, error) {
	rows, err := d.sql.QueryContext(ctx, `
		SELECT id, name, kind, platform, created_at, last_seen_at, revoked_at
		FROM devices
		ORDER BY (revoked_at IS NOT NULL) ASC, COALESCE(last_seen_at, created_at) DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.Device, 0)
	for rows.Next() {
		var dev model.Device
		var createdAt string
		var lastSeen, revokedAt sql.NullString
		if err := rows.Scan(&dev.ID, &dev.Name, &dev.Kind, &dev.Platform, &createdAt, &lastSeen, &revokedAt); err != nil {
			return nil, err
		}
		dev.CreatedAt = parseTime(createdAt)
		dev.LastSeenAt = parseNullTime(lastSeen)
		dev.RevokedAt = parseNullTime(revokedAt)
		out = append(out, dev)
	}
	return out, rows.Err()
}

func (d *DB) RenameDevice(ctx context.Context, id, name string) (*model.Device, error) {
	name = trimRunes(name, 80)
	if name == "" {
		return nil, ErrInvalidInput
	}
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	res, err := d.sql.ExecContext(ctx, `UPDATE devices SET name = ? WHERE id = ? AND revoked_at IS NULL`, name, strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	var dev model.Device
	var createdAt string
	var lastSeen, revokedAt sql.NullString
	err = d.sql.QueryRowContext(ctx, `
		SELECT id, name, kind, platform, created_at, last_seen_at, revoked_at
		FROM devices WHERE id = ?
	`, strings.TrimSpace(id)).Scan(&dev.ID, &dev.Name, &dev.Kind, &dev.Platform, &createdAt, &lastSeen, &revokedAt)
	if err != nil {
		return nil, err
	}
	dev.CreatedAt = parseTime(createdAt)
	dev.LastSeenAt = parseNullTime(lastSeen)
	dev.RevokedAt = parseNullTime(revokedAt)
	return &dev, nil
}

func (d *DB) RevokeDevice(ctx context.Context, id string) (*model.Device, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	now := time.Now().UTC()
	res, err := d.sql.ExecContext(ctx, `
		UPDATE devices SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL
	`, now.Format(time.RFC3339Nano), strings.TrimSpace(id))
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	var dev model.Device
	var createdAt string
	var lastSeen, revokedAt sql.NullString
	err = d.sql.QueryRowContext(ctx, `
		SELECT id, name, kind, platform, created_at, last_seen_at, revoked_at
		FROM devices WHERE id = ?
	`, strings.TrimSpace(id)).Scan(&dev.ID, &dev.Name, &dev.Kind, &dev.Platform, &createdAt, &lastSeen, &revokedAt)
	if err != nil {
		return nil, err
	}
	dev.CreatedAt = parseTime(createdAt)
	dev.LastSeenAt = parseNullTime(lastSeen)
	dev.RevokedAt = parseNullTime(revokedAt)
	return &dev, nil
}

func (d *DB) GetPrefBool(ctx context.Context, key string) bool {
	var raw string
	err := d.sql.QueryRowContext(ctx, `SELECT value_json FROM user_prefs WHERE key = ?`, key).Scan(&raw)
	if err != nil {
		return false
	}
	var b bool
	if err := json.Unmarshal([]byte(raw), &b); err == nil {
		return b
	}
	return false
}

func (d *DB) RequireDevicePairing(ctx context.Context) bool {
	return d.GetPrefBool(ctx, "require_device_pairing")
}
