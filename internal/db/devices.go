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
	DeviceTokenPrefix      = "wzyrm_dev_"
	DefaultPairingTTL      = 5 * time.Minute
	MaxPairingCodeAttempts = 5
)

// NormalizeVerifyCode extracts a 6-digit pairing verification code (e.g. "482 910" -> "482910").
func NormalizeVerifyCode(raw string) (string, bool) {
	var b strings.Builder
	b.Grow(6)
	for _, r := range raw {
		switch {
		case r >= '0' && r <= '9':
			b.WriteRune(r)
		case r == ' ' || r == '-' || r == '\t' || r == '\n' || r == '\r':
			continue
		default:
			return "", false
		}
	}
	if b.Len() != 6 {
		return "", false
	}
	return b.String(), true
}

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
	case "approved":
		return sess, nil
	case "expired":
		return nil, ErrPairingExpired
	default:
		return nil, ErrConflict
	}
}

// RequestPairingByCode binds a device to an actively waiting pairing session matching verifyCode.
// It replaces the session's token_hash with a fresh claim token so only this requester can poll/claim,
// never grants access without explicit owner approval, and invalidates waiting sessions after
// MaxPairingCodeAttempts failed guesses.
func (d *DB) RequestPairingByCode(ctx context.Context, verifyCode, deviceName, deviceKind, devicePlatform string) (string, *model.PairingSession, error) {
	targetDigits, ok := NormalizeVerifyCode(verifyCode)
	if !ok {
		return "", nil, ErrInvalidInput
	}

	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return "", nil, err
	}
	defer tx.Rollback()

	rows, err := tx.QueryContext(ctx, `
		SELECT id, token_hash, verify_code, status, device_name, device_kind, device_platform, issued_device_id, expires_at, created_at, failed_code_attempts
		FROM pairing_sessions
		WHERE status = 'waiting'
		ORDER BY created_at DESC
	`)
	if err != nil {
		return "", nil, err
	}

	type candidate struct {
		sess     *model.PairingSession
		attempts int
	}
	var active []candidate
	var expiredIDs []string
	now := time.Now().UTC()

	for rows.Next() {
		var s model.PairingSession
		var tokenHash, expiresAt, createdAt string
		var attempts int
		if err := rows.Scan(
			&s.ID, &tokenHash, &s.VerifyCode, &s.Status,
			&s.DeviceName, &s.DeviceKind, &s.DevicePlatform,
			&s.IssuedDeviceID, &expiresAt, &createdAt, &attempts,
		); err != nil {
			rows.Close()
			return "", nil, err
		}
		s.ExpiresAt = parseTime(expiresAt)
		s.CreatedAt = parseTime(createdAt)
		if !now.Before(s.ExpiresAt) || attempts >= MaxPairingCodeAttempts {
			expiredIDs = append(expiredIDs, s.ID)
			continue
		}
		active = append(active, candidate{sess: &s, attempts: attempts})
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return "", nil, err
	}
	rows.Close()

	for _, id := range expiredIDs {
		if _, err := tx.ExecContext(ctx, `UPDATE pairing_sessions SET status = 'expired' WHERE id = ? AND status = 'waiting'`, id); err != nil {
			return "", nil, err
		}
	}

	var matched *model.PairingSession
	for _, c := range active {
		storedDigits, valid := NormalizeVerifyCode(c.sess.VerifyCode)
		if !valid {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(storedDigits), []byte(targetDigits)) == 1 && matched == nil {
			matched = c.sess
		}
	}

	if matched == nil {
		for _, c := range active {
			nextAttempts := c.attempts + 1
			if nextAttempts >= MaxPairingCodeAttempts {
				if _, err := tx.ExecContext(ctx, `
					UPDATE pairing_sessions SET failed_code_attempts = ?, status = 'expired'
					WHERE id = ? AND status = 'waiting'
				`, nextAttempts, c.sess.ID); err != nil {
					return "", nil, err
				}
			} else {
				if _, err := tx.ExecContext(ctx, `
					UPDATE pairing_sessions SET failed_code_attempts = ?
					WHERE id = ? AND status = 'waiting'
				`, nextAttempts, c.sess.ID); err != nil {
					return "", nil, err
				}
			}
		}
		if err := tx.Commit(); err != nil {
			return "", nil, err
		}
		return "", nil, ErrNotFound
	}

	claimToken, err := randomHex(24)
	if err != nil {
		return "", nil, err
	}
	name := trimRunes(deviceName, 80)
	if name == "" {
		name = "New device"
	}
	kind := normalizeDeviceKind(deviceKind)
	platform := trimRunes(devicePlatform, 80)

	res, err := tx.ExecContext(ctx, `
		UPDATE pairing_sessions
		SET status = 'requested', token_hash = ?, device_name = ?, device_kind = ?, device_platform = ?
		WHERE id = ? AND status = 'waiting'
	`, sha256Hex(claimToken), name, kind, platform, matched.ID)
	if err != nil {
		return "", nil, err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return "", nil, ErrConflict
	}
	if err := tx.Commit(); err != nil {
		return "", nil, err
	}
	matched.Status = "requested"
	matched.DeviceName = name
	matched.DeviceKind = kind
	matched.DevicePlatform = platform
	return claimToken, matched, nil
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

func pairingExpired(sess *model.PairingSession, now time.Time) bool {
	switch sess.Status {
	case "expired":
		return true
	case "waiting", "requested", "approved":
		return !now.Before(sess.ExpiresAt)
	default:
		return false
	}
}

func (d *DB) applyPairingExpiry(ctx context.Context, sess *model.PairingSession) {
	if sess == nil {
		return
	}
	if sess.Status != "expired" && pairingExpired(sess, time.Now()) {
		sess.Status = "expired"
		d.writeMu.Lock()
		_, _ = d.sql.ExecContext(ctx, `UPDATE pairing_sessions SET status = 'expired' WHERE id = ? AND status IN ('waiting','requested','approved')`, sess.ID)
		d.writeMu.Unlock()
	}
}

func (d *DB) ApprovePairingSession(ctx context.Context, id string) (*model.PairingSession, *model.Device, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	sess, _, err := scanPairingSession(tx.QueryRowContext(ctx, `
		SELECT id, token_hash, verify_code, status, device_name, device_kind, device_platform, issued_device_id, expires_at, created_at
		FROM pairing_sessions WHERE id = ?
	`, strings.TrimSpace(id)))
	if err != nil {
		return nil, nil, err
	}
	now := time.Now().UTC()
	if pairingExpired(sess, now) {
		return nil, nil, ErrPairingExpired
	}
	if sess.Status != "requested" {
		return nil, nil, ErrConflict
	}

	// Reserve the ID for older clients that expect a device in the approval response.
	dev := &model.Device{
		ID: d.NewID(), Name: sess.DeviceName, Kind: sess.DeviceKind, Platform: sess.DevicePlatform, CreatedAt: now,
	}
	if _, err := tx.ExecContext(ctx, `
		UPDATE pairing_sessions SET status = 'approved', issued_device_id = ? WHERE id = ?
	`, dev.ID, sess.ID); err != nil {
		return nil, nil, err
	}
	if _, err := tx.ExecContext(ctx, `
		INSERT OR IGNORE INTO user_prefs (key, value_json, updated_at)
		VALUES ('require_device_pairing', 'true', ?)
	`, now.Format(time.RFC3339Nano)); err != nil {
		return nil, nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, err
	}
	sess.Status = "approved"
	sess.IssuedDeviceID = dev.ID
	return sess, dev, nil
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
	if pairingExpired(sess, time.Now()) {
		return nil, ErrPairingExpired
	}
	if sess.Status != "waiting" && sess.Status != "requested" && sess.Status != "approved" {
		return nil, ErrConflict
	}
	if _, err := d.sql.ExecContext(ctx, `UPDATE pairing_sessions SET status = 'denied' WHERE id = ?`, sess.ID); err != nil {
		return nil, err
	}
	sess.Status = "denied"
	return sess, nil
}

func (d *DB) ClaimPairingSession(ctx context.Context, id, pairToken string) (*model.PairingSession, *model.Device, string, error) {
	pairToken = strings.TrimSpace(pairToken)
	if pairToken == "" {
		return nil, nil, "", ErrNotFound
	}

	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	tx, err := d.sql.BeginTx(ctx, nil)
	if err != nil {
		return nil, nil, "", err
	}
	defer tx.Rollback()

	sess, storedHash, err := scanPairingSession(tx.QueryRowContext(ctx, `
		SELECT id, token_hash, verify_code, status, device_name, device_kind, device_platform, issued_device_id, expires_at, created_at
		FROM pairing_sessions WHERE id = ?
	`, strings.TrimSpace(id)))
	if err != nil {
		return nil, nil, "", err
	}
	if subtle.ConstantTimeCompare([]byte(storedHash), []byte(sha256Hex(pairToken))) != 1 {
		return nil, nil, "", ErrNotFound
	}

	now := time.Now().UTC()
	if !now.Before(sess.ExpiresAt) {
		return nil, nil, "", ErrPairingExpired
	}
	if sess.Status != "approved" || sess.IssuedDeviceID == "" {
		return nil, nil, "", ErrConflict
	}
	raw, err := randomHex(32)
	if err != nil {
		return nil, nil, "", err
	}
	secret := DeviceTokenPrefix + raw
	dev := &model.Device{
		ID: sess.IssuedDeviceID, Name: sess.DeviceName, Kind: sess.DeviceKind, Platform: sess.DevicePlatform,
		CreatedAt: now, LastSeenAt: &now,
	}
	nowStr := now.Format(time.RFC3339Nano)
	// Older hubs inserted an unused device at approval. Never reactivate a revoked or used session.
	res, err := tx.ExecContext(ctx, `
		INSERT INTO devices (id, name, kind, platform, session_hash, created_at, last_seen_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(id) DO UPDATE SET session_hash = excluded.session_hash, last_seen_at = excluded.last_seen_at
		WHERE revoked_at IS NULL AND last_seen_at IS NULL
	`, dev.ID, dev.Name, dev.Kind, dev.Platform, sha256Hex(secret), nowStr, nowStr)
	if err != nil {
		return nil, nil, "", err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return nil, nil, "", ErrConflict
	}
	res, err = tx.ExecContext(ctx, `UPDATE pairing_sessions SET status = 'claimed' WHERE id = ? AND status = 'approved'`, sess.ID)
	if err != nil {
		return nil, nil, "", err
	}
	if n, _ := res.RowsAffected(); n != 1 {
		return nil, nil, "", ErrConflict
	}
	if err := tx.Commit(); err != nil {
		return nil, nil, "", err
	}
	sess.Status = "claimed"
	return sess, dev, secret, nil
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
