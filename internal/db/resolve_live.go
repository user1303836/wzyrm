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

type LiveStatus string

const (
	LiveStatusOK          LiveStatus = "ok"
	LiveStatusUnavailable LiveStatus = "unavailable"
)

type LiveScope struct {
	LocalOwner        bool
	IsToken           bool
	TokenID           string
	IsDevice          bool
	DeviceID          string
	DeviceSessionHash string
	Scopes            []string
	ExpectedLibraryID string
}

type LiveRef struct {
	ItemID          string
	AttachmentID    string
	ExpectedChannel string
	ExpectedSeq     int64
	ExpectedHash    string
	ExpectedSize    *int64
	RequireManaged  bool
}

type LiveSlot struct {
	Ordinal      int        `json:"ordinal"`
	Status       LiveStatus `json:"status"`
	ItemID       string     `json:"item_id,omitempty"`
	ItemSeq      int64      `json:"item_seq,omitempty"`
	ChannelID    string     `json:"channel_id,omitempty"`
	ChannelSlug  string     `json:"channel_slug,omitempty"`
	AttachmentID string     `json:"attachment_id,omitempty"`
	Filename     string     `json:"filename,omitempty"`
	StorageMode  string     `json:"storage_mode,omitempty"`
	BlobHash     string     `json:"blob_hash,omitempty"`
	SizeBytes    int64      `json:"size_bytes,omitempty"`
	MimeType     string     `json:"mime_type,omitempty"`
	Kind         string     `json:"kind,omitempty"`
}

func canReadAttachmentInChannel(scopes []string, slug string) bool {
	if TokenHasScope(scopes, "items:read:*") || TokenHasScope(scopes, "attachments:read") {
		return true
	}
	return slug != "" && TokenHasScope(scopes, "items:read:"+slug)
}

func resolveLiveAuthTx(ctx context.Context, tx *sql.Tx, scope LiveScope) ([]string, []string, error) {
	if scope.ExpectedLibraryID != "" {
		var libID string
		if err := tx.QueryRowContext(ctx, `SELECT value FROM meta WHERE key = 'library_id'`).Scan(&libID); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return nil, nil, ErrForbidden
			}
			return nil, nil, err
		}
		if strings.TrimSpace(libID) != scope.ExpectedLibraryID {
			return nil, nil, ErrForbidden
		}
	}

	var scopes []string
	switch {
	case scope.IsToken:
		if scope.TokenID == "" {
			return nil, nil, ErrForbidden
		}
		var err error
		scopes, err = tokenScopesForTx(ctx, tx, scope.TokenID, nil)
		if err != nil {
			return nil, nil, err
		}
	case scope.IsDevice:
		if scope.DeviceID == "" && scope.DeviceSessionHash == "" {
			return nil, nil, ErrForbidden
		}
		var devID string
		var revokedAt sql.NullString
		var err error
		if scope.DeviceSessionHash != "" {
			err = tx.QueryRowContext(ctx, `SELECT id, revoked_at FROM devices WHERE session_hash = ?`, scope.DeviceSessionHash).Scan(&devID, &revokedAt)
		} else {
			err = tx.QueryRowContext(ctx, `SELECT id, revoked_at FROM devices WHERE id = ?`, scope.DeviceID).Scan(&devID, &revokedAt)
		}
		if errors.Is(err, sql.ErrNoRows) || revokedAt.Valid {
			return nil, nil, ErrForbidden
		}
		if err != nil {
			return nil, nil, err
		}
		if scope.DeviceID != "" && devID != scope.DeviceID {
			return nil, nil, ErrForbidden
		}
		scopes = []string{"*"}
	case scope.LocalOwner:
		scopes = []string{"*"}
	case len(scope.Scopes) > 0:
		scopes = scope.Scopes
	default:
		return nil, nil, ErrForbidden
	}

	channels, ok := ReadableChannelsFromScopes(scopes)
	if !ok {
		return nil, nil, ErrForbidden
	}
	return scopes, channels, nil
}

// resolveLive evaluates ordered occurrence references strictly on tx (never calling d.sql).
func resolveLive(ctx context.Context, tx *sql.Tx, scope LiveScope, evalNow time.Time, refs []LiveRef) ([]LiveSlot, error) {
	scopes, channels, err := resolveLiveAuthTx(ctx, tx, scope)
	if err != nil {
		return nil, err
	}
	if evalNow.IsZero() {
		evalNow = time.Now().UTC()
	} else {
		evalNow = evalNow.UTC()
	}

	slots := make([]LiveSlot, len(refs))
	for i, ref := range refs {
		slots[i] = LiveSlot{Ordinal: i, Status: LiveStatusUnavailable}
		if ref.ItemID == "" {
			continue
		}

		var (
			itemSeq     int64
			channelID   string
			channelSlug string
			pinned      int
			expiresAt   sql.NullString
			att         LiveSlot
		)
		if ref.AttachmentID == "" {
			err = tx.QueryRowContext(ctx, `
				SELECT i.seq, i.channel_id, c.slug, i.pinned, i.expires_at
				FROM items i
				JOIN channels c ON c.id = i.channel_id
				WHERE i.id = ? AND i.deleted_at IS NULL
			`, ref.ItemID).Scan(&itemSeq, &channelID, &channelSlug, &pinned, &expiresAt)
		} else {
			err = tx.QueryRowContext(ctx, `
				SELECT i.seq, i.channel_id, c.slug, i.pinned, i.expires_at,
				       a.id, a.filename, a.storage_mode, a.blob_hash, a.size_bytes, a.mime_type, a.kind
				FROM attachments a
				JOIN items i ON i.id = a.item_id
				JOIN channels c ON c.id = i.channel_id
				WHERE a.id = ? AND a.item_id = ? AND a.deleted_at IS NULL AND i.deleted_at IS NULL
			`, ref.AttachmentID, ref.ItemID).Scan(
				&itemSeq, &channelID, &channelSlug, &pinned, &expiresAt,
				&att.AttachmentID, &att.Filename, &att.StorageMode, &att.BlobHash, &att.SizeBytes, &att.MimeType, &att.Kind,
			)
		}
		if errors.Is(err, sql.ErrNoRows) {
			continue
		}
		if err != nil {
			return nil, err
		}

		if channels != nil && !slices.Contains(channels, channelSlug) {
			continue
		}
		if isItemExpiredAt(expiresAt, pinned != 0, evalNow) {
			continue
		}
		if ref.ExpectedChannel != "" && channelSlug != ref.ExpectedChannel {
			continue
		}
		if ref.ExpectedSeq > 0 && itemSeq != ref.ExpectedSeq {
			continue
		}
		if ref.AttachmentID != "" {
			if !canReadAttachmentInChannel(scopes, channelSlug) {
				continue
			}
			if ref.RequireManaged && att.StorageMode == "linked" {
				continue
			}
			if ref.ExpectedHash != "" && !strings.EqualFold(att.BlobHash, ref.ExpectedHash) {
				continue
			}
			if ref.ExpectedSize != nil && att.SizeBytes != *ref.ExpectedSize {
				continue
			}
		}

		slots[i] = LiveSlot{
			Ordinal:      i,
			Status:       LiveStatusOK,
			ItemID:       ref.ItemID,
			ItemSeq:      itemSeq,
			ChannelID:    channelID,
			ChannelSlug:  channelSlug,
			AttachmentID: att.AttachmentID,
			Filename:     att.Filename,
			StorageMode:  att.StorageMode,
			BlobHash:     att.BlobHash,
			SizeBytes:    att.SizeBytes,
			MimeType:     att.MimeType,
			Kind:         att.Kind,
		}
	}
	return slots, nil
}

func ResolveLiveTx(ctx context.Context, tx *sql.Tx, scope LiveScope, evalNow time.Time, refs []LiveRef) ([]LiveSlot, error) {
	return resolveLive(ctx, tx, scope, evalNow, refs)
}

func (d *DB) ResolveLive(ctx context.Context, scope LiveScope, evalNow time.Time, refs []LiveRef) ([]LiveSlot, error) {
	tx, err := d.sql.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return resolveLive(ctx, tx, scope, evalNow, refs)
}

// ResolveWorkspaceItems validates all ordered export occurrences and hydrates distinct items on one read-only tx.
func (d *DB) ResolveWorkspaceItems(ctx context.Context, scope LiveScope, evalNow time.Time, refs []LiveRef) ([]model.Item, []LiveSlot, error) {
	if len(refs) == 0 {
		return nil, nil, ErrInvalidInput
	}
	tx, err := d.sql.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, nil, err
	}
	defer tx.Rollback()

	scopes, channels, err := resolveLiveAuthTx(ctx, tx, scope)
	if err != nil {
		return nil, nil, err
	}
	slots, err := resolveLive(ctx, tx, scope, evalNow, refs)
	if err != nil {
		return nil, nil, err
	}
	hasExplicitAttachment := false
	var ids []string
	seenID := make(map[string]bool, len(refs))
	for i, slot := range slots {
		if refs[i].AttachmentID != "" {
			hasExplicitAttachment = true
		}
		if slot.Status != LiveStatusOK {
			if channels != nil || (hasExplicitAttachment && !canReadAttachmentInChannel(scopes, "")) {
				return nil, nil, ErrForbidden
			}
			return nil, nil, ErrNotFound
		}
		if !seenID[slot.ItemID] {
			seenID[slot.ItemID] = true
			ids = append(ids, slot.ItemID)
		}
	}

	filter, args, err := itemIDFilter(ids)
	if err != nil {
		return nil, nil, err
	}
	query := `SELECT ` + itemSelectColumns + ` FROM items i JOIN channels c ON i.channel_id=c.id
		WHERE i.deleted_at IS NULL AND i.id IN ` + filter
	items, err := d.queryAndHydrateItemsQ(ctx, tx, query, args, len(ids), false)
	if err != nil {
		return nil, nil, err
	}
	byID := make(map[string]model.Item, len(items))
	for _, it := range items {
		byID[it.ID] = it
	}
	for i, ref := range refs {
		item, ok := byID[ref.ItemID]
		if !ok {
			if channels != nil {
				return nil, nil, ErrForbidden
			}
			return nil, nil, ErrNotFound
		}
		if ref.AttachmentID == "" && len(item.Attachments) > 0 && !canReadAttachmentInChannel(scopes, item.ChannelSlug) {
			return nil, nil, ErrForbidden
		}
		if ref.AttachmentID == "" && ref.RequireManaged {
			for _, a := range item.Attachments {
				if a.StorageMode == "linked" {
					return nil, nil, ErrNotFound
				}
			}
		}
		_ = i
	}
	return items, slots, nil
}
