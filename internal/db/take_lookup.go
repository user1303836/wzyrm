package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"
)

const (
	TakeMaxPosts             = 8
	TakeMaxMatchedPerPost    = 16
	TakeMaxCompanionsPerPost = 16
	TakeMaxVerifyTargets     = 64
	TakeSnippetMaxRunes      = 140
	takePostPageSize         = 32
)

type TakeStatus string

const (
	TakeStatusOK                TakeStatus = "ok"
	TakeStatusNotFound          TakeStatus = "not_found"
	TakeStatusNoCompanions      TakeStatus = "no_companions"
	TakeStatusTooManyPosts      TakeStatus = "too_many_posts"
	TakeStatusTooManyCompanions TakeStatus = "too_many_companions"
)

var (
	ErrTakeSeedRemoved   = errors.New("seed attachment is no longer on this post")
	ErrTakeTargetChanged = errors.New("target attachment changed")
	ErrTakeVirtualTarget = errors.New("virtual slice region is not a managed original")
	ErrTakeSelfTarget    = errors.New("seed original cannot be verified as its own companion")
)

type TakeCapabilities struct {
	CanReadContent bool `json:"can_read_content"`
	CanJumpChannel bool `json:"can_jump_channel"`
}

type TakeLookupInput struct {
	SHA256    string
	ChannelID string
	Scope     LiveScope
	Now       time.Time
}

type TakeAttachment struct {
	ID               string `json:"id"`
	ItemID           string `json:"item_id"`
	ChannelID        string `json:"channel_id"`
	Filename         string `json:"filename"`
	MimeType         string `json:"mime_type"`
	Size             int64  `json:"size"`
	SHA256           string `json:"sha256"`
	DurationMs       *int64 `json:"duration_ms"`
	SortOrder        int    `json:"sort_order"`
	AuditionEligible bool   `json:"audition_eligible"`
}

type TakePost struct {
	ItemID            string           `json:"item_id"`
	ItemSeq           int64            `json:"item_seq"`
	ChannelID         string           `json:"channel_id"`
	ChannelSlug       string           `json:"channel_slug"`
	ChannelName       string           `json:"channel_name"`
	CreatedAt         string           `json:"created_at"`
	Snippet           string           `json:"snippet"`
	Matched           []TakeAttachment `json:"matched"`
	MatchedCount      int              `json:"matched_count"`
	Companions        []TakeAttachment `json:"companions"`
	CompanionOverflow bool             `json:"companion_overflow"`
}

type TakeLookupResult struct {
	Status          TakeStatus       `json:"status"`
	ScopedChannelID string           `json:"scoped_channel_id"`
	Capabilities    TakeCapabilities `json:"capabilities"`
	Posts           []TakePost       `json:"posts"`
}

type TakeVerifyTarget struct {
	ItemID          string `json:"item_id"`
	AttachmentID    string `json:"attachment_id"`
	ExpectedChannel string `json:"expected_channel,omitempty"`
	ExpectedHash    string `json:"expected_hash,omitempty"`
	ExpectedSize    *int64 `json:"expected_size,omitempty"`
}

type TakeVerifyInput struct {
	SeedSHA256 string
	Targets    []TakeVerifyTarget
	Scope      LiveScope
	Now        time.Time
}

type TakeVerifyResult struct {
	OK            bool `json:"ok"`
	VerifiedCount int  `json:"verified_count"`
}

// IsValidSHA256Hex strictly validates a 64-character lowercase hexadecimal SHA-256 digest.
func IsValidSHA256Hex(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < 64; i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func normalizeUTC9SQL(col string) string {
	return `CASE WHEN length(` + col + `) = 20` +
		` THEN substr(` + col + `, 1, 19) || '.000000000Z'` +
		` ELSE substr(` + col + `, 1, 19) || '.' || substr(substr(` + col + `, 21, MAX(length(` + col + `)-21, 0)) || '000000000', 1, 9) || 'Z' END`
}

// takeEligibleAttachmentSQL mirrors isEligibleManagedOriginal in SQLite for fast indexed filtering.
// Because SQLite json_extract inspects only the first duplicate JSON key, Go's token-scanning
// isEligibleManagedOriginal ALSO runs on candidate rows with non-empty metadata_json before
// counting posts or companions and during verify.
const takeEligibleAttachmentSQL = `a.deleted_at IS NULL
	AND a.storage_mode IN ('managed', 'cow_clone')
	AND length(a.blob_hash) = 64
	AND NOT (a.blob_hash GLOB '*[^0-9a-f]*')
	AND NOT (a.id GLOB 'region-*')
	AND NOT (
		COALESCE(json_valid(a.metadata_json), 0) = 1 AND (
			COALESCE(json_extract(a.metadata_json, '$.virtual'), 0) = 1
			OR lower(trim(CAST(COALESCE(json_extract(a.metadata_json, '$.virtual'), '') AS TEXT), ' ' || char(9) || char(10) || char(11) || char(12) || char(13))) IN ('1', 'true')
			OR lower(trim(CAST(COALESCE(json_extract(a.metadata_json, '$.derived_kind'), '') AS TEXT), ' ' || char(9) || char(10) || char(11) || char(12) || char(13))) IN ('audio_loop', 'video_clip', 'region', 'slice')
			OR lower(trim(CAST(COALESCE(json_extract(a.metadata_json, '$.kind'), '') AS TEXT), ' ' || char(9) || char(10) || char(11) || char(12) || char(13))) IN ('region', 'slice', 'virtual_slice', 'audio_loop')
			OR json_extract(a.metadata_json, '$.slice_start_ms') IS NOT NULL
			OR json_extract(a.metadata_json, '$.slice_end_ms') IS NOT NULL
			OR (json_extract(a.metadata_json, '$.start_ms') IS NOT NULL AND json_extract(a.metadata_json, '$.end_ms') IS NOT NULL)
		)
	)`

const takeCanonicalUTCZExpr = `(
	i.expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]T[0-9][0-9]:[0-9][0-9]:[0-9][0-9]Z'
	OR (
		i.expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]T[0-9][0-9]:[0-9][0-9]:[0-9][0-9].[0-9]*Z'
		AND length(substr(i.expires_at, 21, MAX(length(i.expires_at)-21, 0))) <= 9
		AND NOT (substr(i.expires_at, 21, MAX(length(i.expires_at)-21, 0)) GLOB '*[^0-9]*')
	)
)`

// takeLiveItemExpirySQL fast-path rejects expired canonical UTC Z timestamps and non-ISO garbage
// while letting all other RFC3339Nano candidate encodings (offsets like +02:00, >9 fractional
// digits like .1234567890Z, comma decimals like ,123Z) flow through to Go's exact isItemExpiredAt
// inside ordered paging so TakeLookup and TakeVerify agree 100% on every persisted expires_at string.
var takeLiveItemExpirySQL = `(
	i.pinned != 0
	OR i.expires_at IS NULL
	OR i.expires_at = ''
	OR (` + takeCanonicalUTCZExpr + ` AND (` + normalizeUTC9SQL("i.expires_at") + `) > ?)
	OR (
		i.expires_at GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]T[0-9][0-9]:[0-9][0-9]:[0-9][0-9]*'
		AND NOT ` + takeCanonicalUTCZExpr + `
	)
)`

func normalizeTakeMarkerString(s string) string {
	return strings.ToLower(strings.Trim(s, " \t\n\v\f\r"))
}

// isVirtualSliceAttachment token-scans ALL top-level keys of metadataJSON (not json.Unmarshal
// last-wins or SQLite first-wins) and fails closed if ANY occurrence of a virtual/slice marker
// indicates a virtual slice region (e.g. {"virtual":false,"virtual":true} AND {"virtual":true,"virtual":false}).
func isVirtualSliceAttachment(id, metadataJSON string) bool {
	if strings.HasPrefix(id, "region-") {
		return true
	}
	if metadataJSON == "" || metadataJSON == "{}" {
		return false
	}
	if !json.Valid([]byte(metadataJSON)) {
		return false
	}

	dec := json.NewDecoder(strings.NewReader(metadataJSON))
	tok, err := dec.Token()
	if err != nil {
		return false
	}
	delim, ok := tok.(json.Delim)
	if !ok || delim != '{' {
		return false
	}

	var hasStartMs, hasEndMs bool
	for dec.More() {
		keyTok, err := dec.Token()
		if err != nil {
			return false
		}
		key, ok := keyTok.(string)
		if !ok {
			return false
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return false
		}
		switch key {
		case "virtual":
			var v any
			if err := json.Unmarshal(raw, &v); err == nil {
				switch tv := v.(type) {
				case bool:
					if tv {
						return true
					}
				case float64:
					if tv == 1 {
						return true
					}
				case string:
					norm := normalizeTakeMarkerString(tv)
					if norm == "true" || norm == "1" {
						return true
					}
				}
			}
		case "derived_kind":
			var s string
			if err := json.Unmarshal(raw, &s); err == nil {
				switch normalizeTakeMarkerString(s) {
				case "audio_loop", "video_clip", "region", "slice":
					return true
				}
			}
		case "kind":
			var s string
			if err := json.Unmarshal(raw, &s); err == nil {
				switch normalizeTakeMarkerString(s) {
				case "region", "slice", "virtual_slice", "audio_loop":
					return true
				}
			}
		case "slice_start_ms", "slice_end_ms":
			if !isJSONNull(raw) {
				return true
			}
		case "start_ms":
			if !isJSONNull(raw) {
				hasStartMs = true
			}
		case "end_ms":
			if !isJSONNull(raw) {
				hasEndMs = true
			}
		}
		if hasStartMs && hasEndMs {
			return true
		}
	}
	_, err = dec.Token()
	if err != nil && !errors.Is(err, io.EOF) {
		return false
	}
	return false
}

func isJSONNull(raw json.RawMessage) bool {
	return strings.TrimSpace(string(raw)) == "null"
}

// isEligibleManagedOriginal is the single canonical managed-original eligibility rule
// shared across lookup, companion counting, and verification.
func isEligibleManagedOriginal(id, storageMode, blobHash, metadataJSON string) bool {
	if storageMode != "managed" && storageMode != "cow_clone" {
		return false
	}
	if !IsValidSHA256Hex(blobHash) {
		return false
	}
	return !isVirtualSliceAttachment(id, metadataJSON)
}

func takeCapabilitiesFromScopes(scopes []string) TakeCapabilities {
	return TakeCapabilities{
		CanReadContent: TokenHasScope(scopes, "attachments:read"),
		CanJumpChannel: TokenHasScope(scopes, "channels:read"),
	}
}

func readableAttachmentChannels(scopes, allowedChannels []string) (slugs []string, all bool, ok bool) {
	if allowedChannels == nil {
		if TokenHasScope(scopes, "items:read:*") || TokenHasScope(scopes, "attachments:read") {
			return nil, true, true
		}
		return nil, false, false
	}
	seen := make(map[string]bool, len(allowedChannels))
	filtered := make([]string, 0, len(allowedChannels))
	for _, slug := range allowedChannels {
		if slug == "" || seen[slug] {
			continue
		}
		if canReadAttachmentInChannel(scopes, slug) {
			seen[slug] = true
			filtered = append(filtered, slug)
		}
	}
	if len(filtered) == 0 {
		return nil, false, false
	}
	return filtered, false, true
}

// resolveTakeChannelTx implements unambiguous channel reference precedence:
//   - "#"-prefixed inputs resolve channel slug ONLY (live slug, then slug redirect).
//   - Bare inputs resolve exact case-sensitive id first (live id, then id redirect),
//     falling back to lowercased slug (live slug, then slug redirect) ONLY if no id matches.
func resolveTakeChannelTx(ctx context.Context, q sqlQueryer, rawInput string) (id, slug string, err error) {
	trimmed := strings.TrimSpace(rawInput)
	if trimmed == "" {
		return "", "", ErrNotFound
	}
	if strings.HasPrefix(trimmed, "#") {
		slugKey := strings.ToLower(strings.TrimPrefix(trimmed, "#"))
		if slugKey == "" {
			return "", "", ErrNotFound
		}
		return resolveTakeChannelBySlugTx(ctx, q, slugKey)
	}

	// Bare value: exact id first (live then redirect).
	err = q.QueryRowContext(ctx, `SELECT id, slug FROM channels WHERE id = ?`, trimmed).Scan(&id, &slug)
	if err == nil {
		return id, slug, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", "", err
	}
	var targetID string
	err = q.QueryRowContext(ctx, `SELECT target_channel_id FROM channel_redirects WHERE source_kind = 'id' AND source_key = ?`, trimmed).Scan(&targetID)
	if err == nil {
		return followChannelRedirectIDQ(ctx, q, targetID)
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", "", err
	}

	// Fallback to slug only when no id matched.
	return resolveTakeChannelBySlugTx(ctx, q, strings.ToLower(trimmed))
}

func resolveTakeChannelBySlugTx(ctx context.Context, q sqlQueryer, slugKey string) (id, slug string, err error) {
	err = q.QueryRowContext(ctx, `SELECT id, slug FROM channels WHERE slug = ?`, slugKey).Scan(&id, &slug)
	if err == nil {
		return id, slug, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return "", "", err
	}
	var targetID string
	err = q.QueryRowContext(ctx, `SELECT target_channel_id FROM channel_redirects WHERE source_kind = 'slug' AND source_key = ?`, slugKey).Scan(&targetID)
	if errors.Is(err, sql.ErrNoRows) {
		return "", "", ErrNotFound
	}
	if err != nil {
		return "", "", err
	}
	return followChannelRedirectIDQ(ctx, q, targetID)
}

func makeTakeSnippet(body string) string {
	clean := strings.Join(strings.Fields(body), " ")
	if clean == "" {
		return ""
	}
	runes := []rune(clean)
	if len(runes) <= TakeSnippetMaxRunes {
		return clean
	}
	return strings.TrimSpace(string(runes[:TakeSnippetMaxRunes-1])) + "…"
}

func formatTakeCreatedAt(raw string) string {
	if t, ok := parseTimeStrict(raw); ok {
		return t.UTC().Format(time.RFC3339Nano)
	}
	if t := parseTime(raw); !t.IsZero() {
		return t.UTC().Format(time.RFC3339Nano)
	}
	return raw
}

func postHasEligibleSeedTx(ctx context.Context, tx *sql.Tx, itemID, seedSHA256 string) (bool, error) {
	rows, err := tx.QueryContext(ctx, `
		SELECT a.id, a.storage_mode, a.blob_hash, a.metadata_json
		FROM attachments a
		WHERE a.item_id = ?
		  AND a.blob_hash = ?
		  AND a.deleted_at IS NULL
	`, itemID, seedSHA256)
	if err != nil {
		return false, err
	}
	defer rows.Close()
	for rows.Next() {
		var id, storageMode, blobHash, metaJSON string
		if err := rows.Scan(&id, &storageMode, &blobHash, &metaJSON); err != nil {
			return false, err
		}
		if isEligibleManagedOriginal(id, storageMode, blobHash, metaJSON) {
			return true, nil
		}
	}
	return false, rows.Err()
}

// TakeLookup finds live readable managed non-virtual posts containing an exact SHA-256 match
// and partitions each post's attachments into matched and companion files inside one read-only tx.
func (d *DB) TakeLookup(ctx context.Context, in TakeLookupInput) (*TakeLookupResult, error) {
	if !IsValidSHA256Hex(in.SHA256) {
		return nil, fmt.Errorf("%w: sha256 must be 64 lowercase hex characters", ErrInvalidInput)
	}
	tx, err := d.sql.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return takeLookupTx(ctx, tx, in)
}

func takeLookupTx(ctx context.Context, tx *sql.Tx, in TakeLookupInput) (*TakeLookupResult, error) {
	if !IsValidSHA256Hex(in.SHA256) {
		return nil, fmt.Errorf("%w: sha256 must be 64 lowercase hex characters", ErrInvalidInput)
	}
	scopes, allowedChannels, err := resolveLiveAuthTx(ctx, tx, in.Scope)
	if err != nil {
		return nil, err
	}
	readableSlugs, allChannels, canRead := readableAttachmentChannels(scopes, allowedChannels)
	if !canRead {
		return nil, ErrForbidden
	}
	caps := takeCapabilitiesFromScopes(scopes)

	// Sample evalNow AFTER acquiring the SQLite connection and opening the read snapshot.
	evalNow := in.Now.UTC()
	if evalNow.IsZero() {
		evalNow = time.Now().UTC()
	}

	scopedChannelID := ""
	if in.ChannelID != "" {
		chID, chSlug, err := resolveTakeChannelTx(ctx, tx, in.ChannelID)
		if errors.Is(err, ErrNotFound) {
			if !allChannels {
				// Never leak channel existence to channel-restricted callers.
				return nil, ErrForbidden
			}
			return nil, ErrNotFound
		}
		if err != nil {
			return nil, err
		}
		if !allChannels && !slices.Contains(readableSlugs, chSlug) {
			return nil, ErrForbidden
		}
		scopedChannelID = chID
	}

	evalNowNorm9 := formatSortableTime(evalNow)
	normCreatedExpr := normalizeUTC9SQL("i.created_at")

	var (
		whereExtra string
		baseArgs   = []any{in.SHA256}
	)
	if scopedChannelID != "" {
		whereExtra = ` AND i.channel_id = ?`
		baseArgs = append(baseArgs, scopedChannelID)
	} else if !allChannels {
		slugFilter, slugArgs, err := itemIDFilter(readableSlugs)
		if err != nil {
			return nil, err
		}
		whereExtra = ` AND c.slug IN ` + slugFilter
		baseArgs = append(baseArgs, slugArgs...)
	}

	// Page in ordered batches over INDEXED BY idx_attachments_hash until collecting up to 9
	// genuinely live, scoped, Go-confirmed eligible posts so expired/malformed timestamps or
	// duplicate-key virtual metadata can never consume the cutoff or emit 0-matched posts.
	type postCandidate struct {
		post         TakePost
		pinned       bool
		expiresAt    sql.NullString
		hasPlainSeed bool
	}

	posts := make([]TakePost, 0, TakeMaxPosts+1)
	var (
		hasCursor  bool
		cursorTime string
		cursorID   string
	)
	for len(posts) <= TakeMaxPosts {
		args := make([]any, 0, len(baseArgs)+5)
		args = append(args, baseArgs...)
		cursorSQL := ""
		if hasCursor {
			cursorSQL = ` AND (` + normCreatedExpr + ` < ? OR (` + normCreatedExpr + ` = ? AND i.id < ?))`
			args = append(args, cursorTime, cursorTime, cursorID)
		}
		args = append(args, evalNowNorm9, takePostPageSize)

		postQuery := `
			SELECT i.id, i.seq, i.channel_id, c.slug, c.name, i.created_at, i.body, i.pinned, i.expires_at,
			       ` + normCreatedExpr + ` AS norm_created,
			       MAX(CASE WHEN a.metadata_json = '{}' OR a.metadata_json = '' THEN 1 ELSE 0 END) AS has_plain_seed
			FROM attachments a INDEXED BY idx_attachments_hash
			JOIN items i ON i.id = a.item_id
			JOIN channels c ON c.id = i.channel_id
			WHERE a.blob_hash = ?
			  AND ` + takeEligibleAttachmentSQL + `
			  AND i.deleted_at IS NULL` + whereExtra + cursorSQL + `
			  AND ` + takeLiveItemExpirySQL + `
			GROUP BY i.id
			ORDER BY norm_created DESC, i.id DESC
			LIMIT ?`

		rows, err := tx.QueryContext(ctx, postQuery, args...)
		if err != nil {
			return nil, err
		}
		page := make([]postCandidate, 0, takePostPageSize)
		for rows.Next() {
			var (
				p            TakePost
				rawTime      string
				body         string
				pinned       int
				expiresAt    sql.NullString
				normCreated  string
				hasPlainSeed int
			)
			if err := rows.Scan(&p.ItemID, &p.ItemSeq, &p.ChannelID, &p.ChannelSlug, &p.ChannelName, &rawTime, &body, &pinned, &expiresAt, &normCreated, &hasPlainSeed); err != nil {
				rows.Close()
				return nil, err
			}
			cursorTime = normCreated
			cursorID = p.ItemID
			hasCursor = true

			p.CreatedAt = formatTakeCreatedAt(rawTime)
			p.Snippet = makeTakeSnippet(body)
			p.Matched = []TakeAttachment{}
			p.Companions = []TakeAttachment{}
			page = append(page, postCandidate{
				post:         p,
				pinned:       pinned != 0,
				expiresAt:    expiresAt,
				hasPlainSeed: hasPlainSeed != 0,
			})
		}
		if err := rows.Err(); err != nil {
			rows.Close()
			return nil, err
		}
		rows.Close()

		for _, cand := range page {
			if isItemExpiredAt(cand.expiresAt, cand.pinned, evalNow) {
				continue
			}
			if !cand.hasPlainSeed {
				okSeed, err := postHasEligibleSeedTx(ctx, tx, cand.post.ItemID, in.SHA256)
				if err != nil {
					return nil, err
				}
				if !okSeed {
					continue
				}
			}
			posts = append(posts, cand.post)
			if len(posts) > TakeMaxPosts {
				break
			}
		}

		if len(posts) > TakeMaxPosts || len(page) < takePostPageSize {
			break
		}
	}

	if len(posts) == 0 {
		return &TakeLookupResult{
			Status:          TakeStatusNotFound,
			ScopedChannelID: scopedChannelID,
			Capabilities:    caps,
			Posts:           []TakePost{},
		}, nil
	}
	if len(posts) > TakeMaxPosts {
		return &TakeLookupResult{
			Status:          TakeStatusTooManyPosts,
			ScopedChannelID: scopedChannelID,
			Capabilities:    caps,
			Posts:           []TakePost{},
		}, nil
	}

	itemIDs := make([]string, len(posts))
	postIdx := make(map[string]int, len(posts))
	for i := range posts {
		itemIDs[i] = posts[i].ItemID
		postIdx[posts[i].ItemID] = i
	}
	inClause, idArgs, err := itemIDFilter(itemIDs)
	if err != nil {
		return nil, err
	}

	attQuery := `
		SELECT a.id, a.item_id, a.storage_mode, a.filename, a.mime_type, a.size_bytes, a.blob_hash, a.duration_ms, a.metadata_json
		FROM attachments a
		WHERE a.item_id IN ` + inClause + `
		  AND ` + takeEligibleAttachmentSQL + `
		ORDER BY ` + normalizeUTC9SQL("a.created_at") + ` ASC, a.id ASC`

	attRows, err := tx.QueryContext(ctx, attQuery, idArgs...)
	if err != nil {
		return nil, err
	}
	ordinals := make([]int, len(posts))
	companionCounts := make([]int, len(posts))
	totalCompanions := 0
	anyOverflow := false
	for attRows.Next() {
		var (
			att         TakeAttachment
			storageMode string
			dur         sql.NullInt64
			metaJSON    string
		)
		if err := attRows.Scan(&att.ID, &att.ItemID, &storageMode, &att.Filename, &att.MimeType, &att.Size, &att.SHA256, &dur, &metaJSON); err != nil {
			attRows.Close()
			return nil, err
		}
		if !isEligibleManagedOriginal(att.ID, storageMode, att.SHA256, metaJSON) {
			continue
		}
		idx, ok := postIdx[att.ItemID]
		if !ok {
			continue
		}
		att.ChannelID = posts[idx].ChannelID
		if dur.Valid {
			v := dur.Int64
			att.DurationMs = &v
		}
		att.SortOrder = ordinals[idx]
		ordinals[idx]++

		if att.SHA256 == in.SHA256 {
			posts[idx].MatchedCount++
			if len(posts[idx].Matched) < TakeMaxMatchedPerPost {
				posts[idx].Matched = append(posts[idx].Matched, att)
			}
		} else {
			companionCounts[idx]++
			totalCompanions++
			if companionCounts[idx] > TakeMaxCompanionsPerPost {
				posts[idx].CompanionOverflow = true
				anyOverflow = true
			} else if !anyOverflow {
				posts[idx].Companions = append(posts[idx].Companions, att)
			}
		}
	}
	if err := attRows.Err(); err != nil {
		attRows.Close()
		return nil, err
	}
	attRows.Close()

	if anyOverflow {
		// Return bounded matched post stub(s) with companions cleared so UI can still Jump cleanly.
		for i := range posts {
			posts[i].Companions = []TakeAttachment{}
		}
		return &TakeLookupResult{
			Status:          TakeStatusTooManyCompanions,
			ScopedChannelID: scopedChannelID,
			Capabilities:    caps,
			Posts:           posts,
		}, nil
	}
	if totalCompanions == 0 {
		return &TakeLookupResult{
			Status:          TakeStatusNoCompanions,
			ScopedChannelID: scopedChannelID,
			Capabilities:    caps,
			Posts:           posts,
		}, nil
	}
	return &TakeLookupResult{
		Status:          TakeStatusOK,
		ScopedChannelID: scopedChannelID,
		Capabilities:    caps,
		Posts:           posts,
	}, nil
}

// TakeVerify validates every requested companion target and confirms the seed original
// is still live, managed, and non-virtual on each target's post inside one read-only tx.
func (d *DB) TakeVerify(ctx context.Context, in TakeVerifyInput) (*TakeVerifyResult, error) {
	if err := validateTakeVerifyInput(in); err != nil {
		return nil, err
	}
	tx, err := d.sql.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	return takeVerifyTx(ctx, tx, in)
}

func validateTakeVerifyInput(in TakeVerifyInput) error {
	if !IsValidSHA256Hex(in.SeedSHA256) {
		return fmt.Errorf("%w: seed_sha256 must be 64 lowercase hex characters", ErrInvalidInput)
	}
	if len(in.Targets) == 0 || len(in.Targets) > TakeMaxVerifyTargets {
		return fmt.Errorf("%w: expected 1 to %d targets", ErrInvalidInput, TakeMaxVerifyTargets)
	}
	for _, t := range in.Targets {
		if t.ItemID == "" || t.AttachmentID == "" {
			return fmt.Errorf("%w: each target requires item_id and attachment_id", ErrInvalidInput)
		}
		if t.ExpectedHash != "" && !IsValidSHA256Hex(t.ExpectedHash) {
			return fmt.Errorf("%w: expected_hash must be 64 lowercase hex characters", ErrInvalidInput)
		}
		if t.ExpectedSize != nil && *t.ExpectedSize < 0 {
			return fmt.Errorf("%w: expected_size must be non-negative", ErrInvalidInput)
		}
	}
	return nil
}

func takeVerifyTx(ctx context.Context, tx *sql.Tx, in TakeVerifyInput) (*TakeVerifyResult, error) {
	if err := validateTakeVerifyInput(in); err != nil {
		return nil, err
	}
	scopes, allowedChannels, err := resolveLiveAuthTx(ctx, tx, in.Scope)
	if err != nil {
		return nil, err
	}
	_, allChannels, canRead := readableAttachmentChannels(scopes, allowedChannels)
	if !canRead {
		return nil, ErrForbidden
	}
	// Scope-consistent verification: never return 200 if caller cannot download /api/v1/attachments/{id}/content.
	if !takeCapabilitiesFromScopes(scopes).CanReadContent {
		return nil, ErrForbidden
	}

	// Sample evalNow AFTER acquiring the SQLite connection and opening the read snapshot.
	evalNow := in.Now.UTC()
	if evalNow.IsZero() {
		evalNow = time.Now().UTC()
	}

	refs := make([]LiveRef, len(in.Targets))
	for i, t := range in.Targets {
		refs[i] = LiveRef{
			ItemID:         t.ItemID,
			AttachmentID:   t.AttachmentID,
			ExpectedHash:   t.ExpectedHash,
			ExpectedSize:   t.ExpectedSize,
			RequireManaged: true,
		}
	}

	slots, err := resolveLive(ctx, tx, in.Scope, evalNow, refs)
	if err != nil {
		return nil, err
	}

	// First pass: verify every target resolved live under the caller's scopes before inspecting
	// channel expectations, managed/virtual markers, self-target, or seed presence (zero metadata leakage).
	for _, slot := range slots {
		if slot.Status != LiveStatusOK {
			if !allChannels {
				return nil, ErrForbidden
			}
			return nil, ErrNotFound
		}
	}

	uniqueItems := make([]string, 0, len(in.Targets))
	seenItems := make(map[string]bool, len(in.Targets))
	uniqueAtts := make([]string, 0, len(in.Targets))
	seenAtts := make(map[string]bool, len(in.Targets))
	for i, slot := range slots {
		t := in.Targets[i]
		if !isEligibleManagedOriginal(slot.AttachmentID, slot.StorageMode, slot.BlobHash, "") {
			if !allChannels {
				return nil, ErrForbidden
			}
			return nil, ErrTakeVirtualTarget
		}
		if t.ExpectedHash != "" && slot.BlobHash != t.ExpectedHash {
			if !allChannels {
				return nil, ErrForbidden
			}
			return nil, ErrNotFound
		}
		if t.ExpectedChannel != "" && slot.ChannelID != t.ExpectedChannel && slot.ChannelSlug != t.ExpectedChannel {
			return nil, ErrTakeTargetChanged
		}
		// A seed original cannot verify as its own companion target.
		if slot.BlobHash == in.SeedSHA256 {
			return nil, ErrTakeSelfTarget
		}
		if !seenAtts[slot.AttachmentID] {
			seenAtts[slot.AttachmentID] = true
			uniqueAtts = append(uniqueAtts, slot.AttachmentID)
		}
		if !seenItems[slot.ItemID] {
			seenItems[slot.ItemID] = true
			uniqueItems = append(uniqueItems, slot.ItemID)
		}
	}

	// Check attachment metadata_json on the same tx using the unified token-scanning predicate.
	attIn, attArgs, err := itemIDFilter(uniqueAtts)
	if err != nil {
		return nil, err
	}
	metaRows, err := tx.QueryContext(ctx, `SELECT id, storage_mode, blob_hash, metadata_json FROM attachments WHERE id IN `+attIn, attArgs...)
	if err != nil {
		return nil, err
	}
	for metaRows.Next() {
		var id, storageMode, blobHash, metaJSON string
		if err := metaRows.Scan(&id, &storageMode, &blobHash, &metaJSON); err != nil {
			metaRows.Close()
			return nil, err
		}
		if !isEligibleManagedOriginal(id, storageMode, blobHash, metaJSON) {
			metaRows.Close()
			if !allChannels {
				return nil, ErrForbidden
			}
			return nil, ErrTakeVirtualTarget
		}
	}
	if err := metaRows.Err(); err != nil {
		metaRows.Close()
		return nil, err
	}
	metaRows.Close()

	// Verify inside the same tx that every distinct target item_id still has at least one
	// live managed non-virtual attachment matching seed_sha256 under the same Go predicate.
	itemIn, itemArgs, err := itemIDFilter(uniqueItems)
	if err != nil {
		return nil, err
	}
	seedArgs := append([]any{in.SeedSHA256}, itemArgs...)
	seedRows, err := tx.QueryContext(ctx, `
		SELECT a.item_id, a.id, a.storage_mode, a.blob_hash, a.metadata_json
		FROM attachments a
		WHERE a.blob_hash = ?
		  AND a.item_id IN `+itemIn+`
		  AND a.deleted_at IS NULL`, seedArgs...)
	if err != nil {
		return nil, err
	}
	hasSeed := make(map[string]bool, len(uniqueItems))
	for seedRows.Next() {
		var itemID, attID, storageMode, blobHash, metaJSON string
		if err := seedRows.Scan(&itemID, &attID, &storageMode, &blobHash, &metaJSON); err != nil {
			seedRows.Close()
			return nil, err
		}
		if isEligibleManagedOriginal(attID, storageMode, blobHash, metaJSON) {
			hasSeed[itemID] = true
		}
	}
	if err := seedRows.Err(); err != nil {
		seedRows.Close()
		return nil, err
	}
	seedRows.Close()

	for _, itemID := range uniqueItems {
		if !hasSeed[itemID] {
			return nil, ErrTakeSeedRemoved
		}
	}

	return &TakeVerifyResult{
		OK:            true,
		VerifiedCount: len(in.Targets),
	}, nil
}
