package db

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

func (d *DB) CreateAPIToken(ctx context.Context, name string, scopes []string, actorID string) (string, *model.APIToken, error) {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()

	rawBytes := make([]byte, 24)
	if _, err := rand.Read(rawBytes); err != nil {
		return "", nil, err
	}
	plaintext := "wzyrm_" + hex.EncodeToString(rawBytes)
	prefix := plaintext[:14]
	sum := sha256.Sum256([]byte(plaintext))
	hashHex := hex.EncodeToString(sum[:])

	if len(scopes) == 0 {
		scopes = []string{"*"}
	}
	if actorID == "" {
		actorID = "token:" + strings.ToLower(strings.TrimSpace(name))
	}
	scopesJSON, _ := json.Marshal(scopes)
	now := time.Now().UTC()

	tok := &model.APIToken{
		ID:        d.NewID(),
		Name:      strings.TrimSpace(name),
		Prefix:    prefix,
		Scopes:    scopes,
		ActorID:   actorID,
		CreatedAt: now,
	}

	_, err := d.sql.ExecContext(ctx, `
		INSERT INTO api_tokens (id, name, prefix, token_hash, scopes_json, actor_id, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
	`, tok.ID, tok.Name, tok.Prefix, hashHex, string(scopesJSON), tok.ActorID, now.Format(time.RFC3339Nano))
	if err != nil {
		return "", nil, err
	}
	return plaintext, tok, nil
}

func (d *DB) AuthenticateToken(ctx context.Context, plaintext string) (*model.APIToken, error) {
	sum := sha256.Sum256([]byte(plaintext))
	hashHex := hex.EncodeToString(sum[:])

	var tok model.APIToken
	var scopesJSON, createdAt string
	var lastUsed, revokedAt sql.NullString

	err := d.sql.QueryRowContext(ctx, `
		SELECT id, name, prefix, scopes_json, actor_id, created_at, last_used_at, revoked_at
		FROM api_tokens WHERE token_hash = ?
	`, hashHex).Scan(&tok.ID, &tok.Name, &tok.Prefix, &scopesJSON, &tok.ActorID, &createdAt, &lastUsed, &revokedAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if revokedAt.Valid {
		return nil, ErrNotFound
	}
	_ = json.Unmarshal([]byte(scopesJSON), &tok.Scopes)
	tok.CreatedAt = parseTime(createdAt)
	tok.LastUsedAt = parseNullTime(lastUsed)

	// Touch last_used_at asynchronously/non-fatally
	now := time.Now().UTC()
	d.writeMu.Lock()
	_, _ = d.sql.ExecContext(ctx, `UPDATE api_tokens SET last_used_at = ? WHERE id = ?`, now.Format(time.RFC3339Nano), tok.ID)
	d.writeMu.Unlock()
	return &tok, nil
}

func (d *DB) ListAPITokens(ctx context.Context) ([]model.APIToken, error) {
	rows, err := d.sql.QueryContext(ctx, `
		SELECT id, name, prefix, scopes_json, actor_id, created_at, last_used_at, revoked_at
		FROM api_tokens ORDER BY created_at DESC
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]model.APIToken, 0)
	for rows.Next() {
		var tok model.APIToken
		var scopesJSON, createdAt string
		var lastUsed, revokedAt sql.NullString
		if err := rows.Scan(&tok.ID, &tok.Name, &tok.Prefix, &scopesJSON, &tok.ActorID, &createdAt, &lastUsed, &revokedAt); err != nil {
			return nil, err
		}
		_ = json.Unmarshal([]byte(scopesJSON), &tok.Scopes)
		tok.CreatedAt = parseTime(createdAt)
		tok.LastUsedAt = parseNullTime(lastUsed)
		tok.RevokedAt = parseNullTime(revokedAt)
		out = append(out, tok)
	}
	return out, rows.Err()
}

func (d *DB) RevokeAPIToken(ctx context.Context, id string) error {
	d.writeMu.Lock()
	defer d.writeMu.Unlock()
	res, err := d.sql.ExecContext(ctx, `UPDATE api_tokens SET revoked_at = ? WHERE id = ? AND revoked_at IS NULL`,
		time.Now().UTC().Format(time.RFC3339Nano), id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// A nil list grants all channels. A narrower item grant can accompany the
// legacy channels:read permission used to populate the clipper's channel menu.
func ReadableChannelsFromScopes(scopes []string) ([]string, bool) {
	if TokenHasScope(scopes, "items:read:*") {
		return nil, true
	}
	var channels []string
	for _, scope := range scopes {
		for _, prefix := range []string{"items:read:", "channels:read:"} {
			if slug, ok := strings.CutPrefix(scope, prefix); ok && slug != "" && slug != "*" {
				channels = append(channels, slug)
			}
		}
	}
	if len(channels) != 0 || TokenHasScope(scopes, "channels:read:*") {
		return channels, true
	}
	return nil, false
}

// A nil filter means every channel is readable. Match current slugs literally,
// since redirects for retired channels must never widen access.
func blobChannelFilter(scopes []string) (*string, error) {
	channels, ok := ReadableChannelsFromScopes(scopes)
	if !ok || !TokenHasScope(scopes, "attachments:read") {
		return nil, ErrForbidden
	}
	if channels == nil {
		return nil, nil
	}
	data, err := json.Marshal(channels)
	if err != nil {
		return nil, err
	}
	filter := string(data)
	return &filter, nil
}

func TokenHasScope(scopes []string, required string) bool {
	for _, s := range scopes {
		if s == "*" || s == required {
			return true
		}
		// Prefix wildcard like "items:write:*" matches "items:write:hermes"
		if strings.HasSuffix(s, ":*") {
			prefix := strings.TrimSuffix(s, "*")
			if strings.HasPrefix(required, prefix) {
				return true
			}
		}
		// Base scope like "items:write" matches "items:write:hermes"
		if strings.HasPrefix(required, s+":") {
			return true
		}
	}
	return false
}
