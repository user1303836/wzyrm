package db

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	FieldItemsBody                 = "items.body"
	FieldLinkEmbedsArticleText     = "link_embeds.article_text"
	FieldLinkEmbedsArticleMarkdown = "link_embeds.article_markdown"
	FieldAttachmentsExtractedText  = "attachments.extracted_text"

	FieldReadMaxFieldBytes   = 512 * 1024  // 524,288 B per field preflight cap
	FieldReadMaxBatchBytes   = 1024 * 1024 // 1,048,576 B cumulative scanned octets per batch
	FieldReadDefaultMaxBytes = 16 * 1024   // 16 KiB default decoded UTF-8 slice
	FieldReadMaxSliceBytes   = 64 * 1024   // 64 KiB max decoded UTF-8 slice
	FieldReadMaxRequests     = 32          // max requests per batch
)

const (
	FieldStatusOK                 = "ok"
	FieldStatusEmpty              = "empty"
	FieldStatusUnavailable        = "unavailable"
	FieldStatusTooLarge           = "field_too_large"
	FieldStatusBinaryOrInvalidUTF = "binary_or_invalid_utf8"
	FieldStatusChanged            = "changed"
)

var (
	ErrInvalidField        = errors.New("invalid_field")
	ErrInvalidUTF8Offset   = errors.New("invalid_utf8_offset")
	ErrExpectedSHA256Req   = errors.New("expected_field_sha256_required")
	ErrInvalidFieldRequest = errors.New("invalid_field_request")
)

func IsWhitelistedField(field string) bool {
	switch field {
	case FieldItemsBody, FieldLinkEmbedsArticleText, FieldLinkEmbedsArticleMarkdown, FieldAttachmentsExtractedText:
		return true
	default:
		return false
	}
}

type FieldReadAuth struct {
	TokenID  string
	DeviceID string
	Scopes   []string
	Now      time.Time
}

type FieldReadRequest struct {
	Field               string `json:"field"`
	ItemID              string `json:"item_id,omitempty"`
	ChildID             string `json:"child_id,omitempty"`
	LinkID              string `json:"link_id,omitempty"`
	AttachmentID        string `json:"attachment_id,omitempty"`
	Offset              int    `json:"offset"`
	MaxBytes            int    `json:"max_bytes,omitempty"`
	ExpectedFieldSHA256 string `json:"expected_field_sha256,omitempty"`
}

type FieldReadResult struct {
	Field         string `json:"field"`
	ItemID        string `json:"item_id,omitempty"`
	ChildID       string `json:"child_id,omitempty"`
	LinkID        string `json:"link_id,omitempty"`
	AttachmentID  string `json:"attachment_id,omitempty"`
	ItemSeq       int64  `json:"item_seq,omitempty"`
	Status        string `json:"status"`
	Reason        string `json:"reason,omitempty"`
	OctetLength   int64  `json:"octet_length,omitempty"`
	FieldSHA256   string `json:"field_sha256,omitempty"`
	Offset        int    `json:"offset"`
	NextOffset    int    `json:"next_offset"`
	ReturnedBytes int    `json:"returned_bytes"`
	HasMore       bool   `json:"has_more"`
	Partial       bool   `json:"partial"`
	Text          string `json:"text,omitempty"`
}

type FieldReadResponse struct {
	Partial       bool              `json:"partial"`
	ScannedOctets int64             `json:"scanned_octets"`
	Results       []FieldReadResult `json:"results"`
}

func validateFieldReadRequest(req *FieldReadRequest) error {
	req.Field = strings.TrimSpace(req.Field)
	req.ItemID = strings.TrimSpace(req.ItemID)
	req.ChildID = strings.TrimSpace(req.ChildID)
	req.LinkID = strings.TrimSpace(req.LinkID)
	req.AttachmentID = strings.TrimSpace(req.AttachmentID)
	req.ExpectedFieldSHA256 = strings.TrimSpace(req.ExpectedFieldSHA256)

	if !IsWhitelistedField(req.Field) {
		return fmt.Errorf("%w: unsupported field %q", ErrInvalidField, req.Field)
	}
	if req.Offset < 0 {
		return fmt.Errorf("%w: offset must be >= 0", ErrInvalidFieldRequest)
	}
	if req.MaxBytes < 0 || (req.MaxBytes > 0 && req.MaxBytes < utf8.UTFMax) {
		return fmt.Errorf("%w: max_bytes must be 0 or >= %d", ErrInvalidFieldRequest, utf8.UTFMax)
	}
	if req.Offset > 0 && req.ExpectedFieldSHA256 == "" {
		return fmt.Errorf("%w: expected_field_sha256 is required when offset > 0", ErrExpectedSHA256Req)
	}

	switch req.Field {
	case FieldItemsBody:
		if req.ItemID == "" {
			return fmt.Errorf("%w: item_id is required for %s", ErrInvalidFieldRequest, req.Field)
		}
		if req.ChildID != "" || req.LinkID != "" || req.AttachmentID != "" {
			return fmt.Errorf("%w: child/link/attachment id not allowed for %s", ErrInvalidFieldRequest, req.Field)
		}
	case FieldLinkEmbedsArticleText, FieldLinkEmbedsArticleMarkdown:
		if req.AttachmentID != "" {
			return fmt.Errorf("%w: attachment_id not allowed for %s", ErrInvalidFieldRequest, req.Field)
		}
		if req.LinkID != "" && req.ChildID != "" && req.LinkID != req.ChildID {
			return fmt.Errorf("%w: conflicting link_id and child_id", ErrInvalidFieldRequest)
		}
		if req.LinkID == "" {
			req.LinkID = req.ChildID
		}
		if req.LinkID == "" {
			return fmt.Errorf("%w: link_id or child_id is required for %s", ErrInvalidFieldRequest, req.Field)
		}
		req.ChildID = req.LinkID
	case FieldAttachmentsExtractedText:
		if req.LinkID != "" {
			return fmt.Errorf("%w: link_id not allowed for %s", ErrInvalidFieldRequest, req.Field)
		}
		if req.AttachmentID != "" && req.ChildID != "" && req.AttachmentID != req.ChildID {
			return fmt.Errorf("%w: conflicting attachment_id and child_id", ErrInvalidFieldRequest)
		}
		if req.AttachmentID == "" {
			req.AttachmentID = req.ChildID
		}
		if req.AttachmentID == "" {
			return fmt.Errorf("%w: attachment_id or child_id is required for %s", ErrInvalidFieldRequest, req.Field)
		}
		req.ChildID = req.AttachmentID
	}
	return nil
}

type fieldMeta struct {
	itemID    string
	childID   string
	itemSeq   int64
	slug      string
	pinned    bool
	expiresAt *time.Time
	octetLen  int64
}

// ReadFields executes a whitelisted, octet_length-guarded read over strictly 4 text columns.
// Detail authorization is checked live inside the read-only tx independent of search:read.
func (d *DB) ReadFields(ctx context.Context, auth FieldReadAuth, reqs []FieldReadRequest) (*FieldReadResponse, error) {
	if len(reqs) == 0 {
		return nil, fmt.Errorf("%w: at least one field request is required", ErrInvalidFieldRequest)
	}
	if len(reqs) > FieldReadMaxRequests {
		return nil, fmt.Errorf("%w: at most %d requests per batch", ErrInvalidFieldRequest, FieldReadMaxRequests)
	}
	normalized := make([]FieldReadRequest, len(reqs))
	copy(normalized, reqs)
	for i := range normalized {
		if err := validateFieldReadRequest(&normalized[i]); err != nil {
			return nil, err
		}
	}

	now := auth.Now.UTC()
	if now.IsZero() {
		now = time.Now().UTC()
	}

	tx, err := d.sql.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	// Verify live paired device session and token scopes inside the tx (never calling d.sql).
	if auth.DeviceID != "" {
		var revokedAt sql.NullString
		err := tx.QueryRowContext(ctx, `SELECT revoked_at FROM devices WHERE id = ?`, auth.DeviceID).Scan(&revokedAt)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && revokedAt.Valid) {
			return nil, ErrForbidden
		}
		if err != nil {
			return nil, err
		}
	}

	scopes, err := tokenScopesForTx(ctx, tx, auth.TokenID, auth.Scopes)
	if err != nil {
		return nil, err
	}
	allowedChannels, canRead := ReadableChannelsFromScopes(scopes)
	if !canRead {
		return nil, ErrForbidden
	}

	resp := &FieldReadResponse{
		Results: make([]FieldReadResult, 0, len(normalized)),
	}

	var scannedOctets int64
	for _, req := range normalized {
		res, loadedBytes, err := readOneFieldTx(ctx, tx, req, allowedChannels, now, scannedOctets)
		if err != nil {
			return nil, err
		}
		scannedOctets += loadedBytes
		if res.Partial {
			resp.Partial = true
		}
		resp.Results = append(resp.Results, res)
	}
	resp.ScannedOctets = scannedOctets
	return resp, nil
}

func readOneFieldTx(ctx context.Context, tx *sql.Tx, req FieldReadRequest, allowedChannels []string, now time.Time, scannedOctets int64) (FieldReadResult, int64, error) {
	base := FieldReadResult{
		Field:        req.Field,
		ItemID:       req.ItemID,
		ChildID:      req.ChildID,
		LinkID:       req.LinkID,
		AttachmentID: req.AttachmentID,
		Offset:       req.Offset,
		NextOffset:   req.Offset,
	}

	meta, found, err := preflightFieldTx(ctx, tx, req)
	if err != nil {
		return FieldReadResult{}, 0, err
	}
	if !found || !channelReadable(meta.slug, allowedChannels) || isExpiredFieldItem(meta.pinned, meta.expiresAt, now) {
		base.Status = FieldStatusUnavailable
		return base, 0, nil
	}

	base.ItemID = meta.itemID
	base.ChildID = meta.childID
	if req.Field == FieldLinkEmbedsArticleText || req.Field == FieldLinkEmbedsArticleMarkdown {
		base.LinkID = meta.childID
	} else if req.Field == FieldAttachmentsExtractedText {
		base.AttachmentID = meta.childID
	}
	base.ItemSeq = meta.itemSeq
	base.OctetLength = meta.octetLen

	// Pre-load octet_length guards: never load columns exceeding 512 KiB per field or 1 MiB per batch.
	if meta.octetLen > FieldReadMaxFieldBytes {
		base.Status = FieldStatusTooLarge
		base.Reason = "field_cap_exceeded"
		return base, 0, nil
	}
	if scannedOctets+meta.octetLen > FieldReadMaxBatchBytes {
		base.Status = FieldStatusTooLarge
		base.Reason = "batch_cap_exceeded"
		return base, 0, nil
	}

	raw, err := loadFieldBytesTx(ctx, tx, req, meta)
	if err != nil {
		return FieldReadResult{}, 0, err
	}
	loaded := int64(len(raw))
	base.OctetLength = loaded

	if !utf8.Valid(raw) || bytes.IndexByte(raw, 0) >= 0 {
		base.Status = FieldStatusBinaryOrInvalidUTF
		return base, loaded, nil
	}

	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:])
	base.FieldSHA256 = digest

	if req.ExpectedFieldSHA256 != "" && !strings.EqualFold(req.ExpectedFieldSHA256, digest) {
		base.Status = FieldStatusChanged
		return base, loaded, nil
	}

	if req.Offset > len(raw) {
		return FieldReadResult{}, loaded, fmt.Errorf("%w: offset %d exceeds octet_length %d", ErrInvalidUTF8Offset, req.Offset, len(raw))
	}
	if req.Offset < len(raw) && !utf8.RuneStart(raw[req.Offset]) {
		return FieldReadResult{}, loaded, fmt.Errorf("%w: offset %d lands on UTF-8 continuation byte", ErrInvalidUTF8Offset, req.Offset)
	}

	if len(raw) == 0 {
		base.Status = FieldStatusEmpty
		base.Offset = 0
		base.NextOffset = 0
		base.ReturnedBytes = 0
		base.HasMore = false
		base.Partial = false
		return base, loaded, nil
	}

	maxBytes := req.MaxBytes
	if maxBytes == 0 {
		maxBytes = FieldReadDefaultMaxBytes
	}
	if maxBytes > FieldReadMaxSliceBytes {
		maxBytes = FieldReadMaxSliceBytes
	}

	end := min(len(raw), req.Offset+maxBytes)
	for end > req.Offset && end < len(raw) && !utf8.RuneStart(raw[end]) {
		end--
	}

	slice := raw[req.Offset:end]
	base.Status = FieldStatusOK
	base.Offset = req.Offset
	base.NextOffset = end
	base.ReturnedBytes = len(slice)
	base.HasMore = end < len(raw)
	base.Partial = req.Offset > 0 || base.HasMore
	base.Text = string(slice)
	return base, loaded, nil
}

func channelReadable(slug string, allowed []string) bool {
	if allowed == nil {
		return true
	}
	return slices.Contains(allowed, slug)
}

func isExpiredFieldItem(pinned bool, expiresAt *time.Time, now time.Time) bool {
	return !pinned && expiresAt != nil && !expiresAt.After(now)
}

func preflightFieldTx(ctx context.Context, tx *sql.Tx, req FieldReadRequest) (fieldMeta, bool, error) {
	var (
		meta      fieldMeta
		pinnedInt int
		expires   sql.NullString
		err       error
	)

	switch req.Field {
	case FieldItemsBody:
		err = tx.QueryRowContext(ctx, `
			SELECT i.id, i.seq, c.slug, i.pinned, i.expires_at, COALESCE(octet_length(i.body), 0)
			FROM items i
			JOIN channels c ON c.id = i.channel_id
			WHERE i.id = ? AND i.deleted_at IS NULL
		`, req.ItemID).Scan(&meta.itemID, &meta.itemSeq, &meta.slug, &pinnedInt, &expires, &meta.octetLen)
	case FieldLinkEmbedsArticleText:
		err = tx.QueryRowContext(ctx, `
			SELECT l.id, i.id, i.seq, c.slug, i.pinned, i.expires_at, COALESCE(octet_length(l.article_text), 0)
			FROM link_embeds l
			JOIN items i ON i.id = l.item_id
			JOIN channels c ON c.id = i.channel_id
			WHERE l.id = ? AND (? = '' OR l.item_id = ?) AND i.deleted_at IS NULL
		`, req.LinkID, req.ItemID, req.ItemID).Scan(&meta.childID, &meta.itemID, &meta.itemSeq, &meta.slug, &pinnedInt, &expires, &meta.octetLen)
	case FieldLinkEmbedsArticleMarkdown:
		err = tx.QueryRowContext(ctx, `
			SELECT l.id, i.id, i.seq, c.slug, i.pinned, i.expires_at, COALESCE(octet_length(l.article_markdown), 0)
			FROM link_embeds l
			JOIN items i ON i.id = l.item_id
			JOIN channels c ON c.id = i.channel_id
			WHERE l.id = ? AND (? = '' OR l.item_id = ?) AND i.deleted_at IS NULL
		`, req.LinkID, req.ItemID, req.ItemID).Scan(&meta.childID, &meta.itemID, &meta.itemSeq, &meta.slug, &pinnedInt, &expires, &meta.octetLen)
	case FieldAttachmentsExtractedText:
		err = tx.QueryRowContext(ctx, `
			SELECT a.id, i.id, i.seq, c.slug, i.pinned, i.expires_at, COALESCE(octet_length(a.extracted_text), 0)
			FROM attachments a
			JOIN items i ON i.id = a.item_id
			JOIN channels c ON c.id = i.channel_id
			WHERE a.id = ? AND (? = '' OR a.item_id = ?) AND a.deleted_at IS NULL AND i.deleted_at IS NULL
		`, req.AttachmentID, req.ItemID, req.ItemID).Scan(&meta.childID, &meta.itemID, &meta.itemSeq, &meta.slug, &pinnedInt, &expires, &meta.octetLen)
	default:
		return fieldMeta{}, false, ErrInvalidField
	}

	if errors.Is(err, sql.ErrNoRows) {
		return fieldMeta{}, false, nil
	}
	if err != nil {
		return fieldMeta{}, false, err
	}
	meta.pinned = pinnedInt != 0
	meta.expiresAt = parseNullTime(expires)
	return meta, true, nil
}

// loadFieldBytesTx loads the admitted (<=512 KiB) column as raw bytes via CAST(... AS BLOB)
// so embedded U+0000 NUL bytes and raw non-UTF-8 bytes survive intact for strict validation.
func loadFieldBytesTx(ctx context.Context, tx *sql.Tx, req FieldReadRequest, meta fieldMeta) ([]byte, error) {
	var raw []byte
	var err error
	switch req.Field {
	case FieldItemsBody:
		err = tx.QueryRowContext(ctx, `SELECT CAST(body AS BLOB) FROM items WHERE id = ? AND deleted_at IS NULL`, meta.itemID).Scan(&raw)
	case FieldLinkEmbedsArticleText:
		err = tx.QueryRowContext(ctx, `SELECT CAST(article_text AS BLOB) FROM link_embeds WHERE id = ?`, meta.childID).Scan(&raw)
	case FieldLinkEmbedsArticleMarkdown:
		err = tx.QueryRowContext(ctx, `SELECT CAST(article_markdown AS BLOB) FROM link_embeds WHERE id = ?`, meta.childID).Scan(&raw)
	case FieldAttachmentsExtractedText:
		err = tx.QueryRowContext(ctx, `SELECT CAST(extracted_text AS BLOB) FROM attachments WHERE id = ? AND deleted_at IS NULL`, meta.childID).Scan(&raw)
	default:
		return nil, ErrInvalidField
	}
	return raw, err
}
