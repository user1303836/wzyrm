package db

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/user1303836/wzyrm/internal/model"
)

const (
	interruptedImportPauseMessage = "Paused after hub restart — resume to continue"
	rollbackChunkSize             = 500
)

type ImportBatch struct {
	ID                string     `json:"id"`
	Provider          string     `json:"provider"`
	Mode              string     `json:"mode"`
	Status            string     `json:"status"`
	Label             string     `json:"label"`
	SourceSummaryJSON string     `json:"source_summary_json"`
	ScopeJSON         string     `json:"scope_json"`
	MappingJSON       string     `json:"mapping_json"`
	FilterJSON        string     `json:"filter_json"`
	OptionsJSON       string     `json:"options_json"`
	SelectionJSON     string     `json:"selection_json"`
	CheckpointJSON    string     `json:"checkpoint_json"`
	StatsJSON         string     `json:"stats_json"`
	WarningsJSON      string     `json:"warnings_json"`
	ErrorMessage      string     `json:"error_message"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
	CompletedAt       *time.Time `json:"completed_at,omitempty"`
	RolledBackAt      *time.Time `json:"rolled_back_at,omitempty"`
}

type CreateImportBatchInput struct {
	ID                string
	Provider          string
	Mode              string
	Status            string
	Label             string
	SourceSummaryJSON string
	ScopeJSON         string
	MappingJSON       string
	FilterJSON        string
	OptionsJSON       string
	SelectionJSON     string
	CheckpointJSON    string
	StatsJSON         string
	WarningsJSON      string
	ErrorMessage      string
}

type UpdateImportBatchInput struct {
	Status            *string
	Label             *string
	SourceSummaryJSON *string
	ScopeJSON         *string
	MappingJSON       *string
	FilterJSON        *string
	OptionsJSON       *string
	SelectionJSON     *string
	CheckpointJSON    *string
	StatsJSON         *string
	WarningsJSON      *string
	ErrorMessage      *string
	CompletedAt       *time.Time
	ClearCompletedAt  bool
	RolledBackAt      *time.Time
	ClearRolledBackAt bool
}

type ImportRecord struct {
	BatchID     string    `json:"batch_id"`
	Provider    string    `json:"provider"`
	EntityKind  string    `json:"entity_kind"`
	ExternalKey string    `json:"external_key"`
	WzyrmID     string    `json:"wzyrm_id"`
	CreatedNew  bool      `json:"created_new"`
	CreatedAt   time.Time `json:"created_at"`
}

type EnsureCategoryInput struct {
	BatchID         string
	Provider        string
	ExternalKey     string
	Name            string
	Position        *int
	ReuseExistingID string
	ReuseByName     bool
}

type EnsureChannelInput struct {
	BatchID         string
	Provider        string
	ExternalKey     string
	Name            string
	PreferredSlug   string
	CategoryID      *string
	ReuseExistingID string
	ReuseBySlug     bool
}

type EnsureThreadInput struct {
	BatchID      string
	Provider     string
	ExternalKey  string
	ChannelID    string
	ParentItemID *string
	Title        string
	Archived     bool
	CreatedAt    time.Time
}

type ImportAttachmentInput struct {
	Kind           string
	StorageMode    string
	StorageBackend string
	BlobHash       string
	LinkedPath     string
	Filename       string
	MimeType       string
	SizeBytes      int64
	Width          *int
	Height         *int
	DurationMs     *int64
	SampleRate     *int
	BitDepth       *int
	AudioChannels  *int
	ThumbPath      string
	SpritePath     string
	SpriteFrames   *int
	Waveform       []float32
	ExtractedText  string
	Metadata       map[string]any
}

type ImportLinkInput struct {
	URL           string
	CanonicalURL  string
	Domain        string
	Title         string
	Description   string
	ImageBlobHash string
	FaviconHash   string
}

type ImportItemInput struct {
	ExternalKey       string
	ChannelID         string
	ThreadID          *string
	AuthorKind        string
	AuthorName        string
	Body              string
	ExtractedText     string
	Pinned            bool
	PinnedAt          *time.Time
	PinnedBy          string
	Metadata          map[string]any
	MetadataJSON      string
	Tags              []string
	Attachments       []ImportAttachmentInput
	Links             []ImportLinkInput
	OriginalTimestamp time.Time
	TieBits           uint32
	PreserveTimestamp bool
	EditedAt          *time.Time
}

type ReplyLinkPair struct {
	SourceExternalKey string
	SourceItemID      string
	TargetExternalKey string
}

type ImportCommitResult struct {
	ImportedIDs      []string          `json:"imported_ids"`
	ExternalToItemID map[string]string `json:"external_to_item_id"`
	ImportedCount    int               `json:"imported_count"`
	SkippedCount     int               `json:"skipped_count"`
	LastSeq          int64             `json:"last_seq"`
}

type PreservedChannel struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

type ImportRollbackResult struct {
	BatchID            string               `json:"batch_id"`
	DeletedItems       int                  `json:"deleted_items"`
	RemovedThreadIDs   []string             `json:"removed_thread_ids"`
	RemovedChannelIDs  []string             `json:"removed_channel_ids"`
	RemovedCategoryIDs []string             `json:"removed_category_ids"`
	PreservedChannels  []PreservedChannel   `json:"preserved_channels"`
	DeletedAttachments []string             `json:"deleted_attachment_ids"`
	DeletedViews       []ViewAttachmentInfo `json:"-"`
	OrphanBlobHashes   []string             `json:"orphan_blob_hashes"`
	DerivedPaths       []string             `json:"derived_paths"`
	LastSeq            int64                `json:"last_seq"`
}

func validImportBatchStatus(s string) bool {
	switch s {
	case "draft", "staging", "running", "paused", "completed", "partial", "cancelled", "failed", "rolled_back":
		return true
	default:
		return false
	}
}

func defaultJSON(raw, fallback string) string {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return fallback
	}
	return trimmed
}

func scanImportBatch(row interface{ Scan(dest ...any) error }) (*ImportBatch, error) {
	var b ImportBatch
	var createdAt, updatedAt string
	var completedAt, rolledBackAt sql.NullString
	err := row.Scan(
		&b.ID, &b.Provider, &b.Mode, &b.Status, &b.Label,
		&b.SourceSummaryJSON, &b.ScopeJSON, &b.MappingJSON, &b.FilterJSON,
		&b.OptionsJSON, &b.SelectionJSON, &b.CheckpointJSON, &b.StatsJSON,
		&b.WarningsJSON, &b.ErrorMessage,
		&createdAt, &updatedAt, &completedAt, &rolledBackAt,
	)
	if err != nil {
		return nil, err
	}
	b.CreatedAt = parseTime(createdAt)
	b.UpdatedAt = parseTime(updatedAt)
	b.CompletedAt = parseNullTime(completedAt)
	b.RolledBackAt = parseNullTime(rolledBackAt)
	return &b, nil
}

const importBatchSelectColumns = `
	id, provider, mode, status, label,
	source_summary_json, scope_json, mapping_json, filter_json,
	options_json, selection_json, checkpoint_json, stats_json,
	warnings_json, error_message,
	created_at, updated_at, completed_at, rolled_back_at`

func (d *DB) MarkInterruptedImportBatchesPaused(ctx context.Context) (int64, error) {
	var affected int64
	err := d.withWriteLock(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `
			UPDATE import_batches
			SET status = 'paused', error_message = ?, updated_at = ?
			WHERE status = 'running'`,
			interruptedImportPauseMessage, formatSortableTime(time.Now().UTC()),
		)
		if err != nil {
			return err
		}
		affected, err = res.RowsAffected()
		return err
	})
	return affected, err
}

func (d *DB) CreateImportBatch(ctx context.Context, in CreateImportBatchInput) (*ImportBatch, error) {
	provider := strings.TrimSpace(in.Provider)
	mode := strings.TrimSpace(in.Mode)
	if provider == "" || mode == "" {
		return nil, fmt.Errorf("%w: import provider and mode required", ErrInvalidInput)
	}
	status := strings.TrimSpace(in.Status)
	if status == "" {
		status = "draft"
	}
	if !validImportBatchStatus(status) {
		return nil, fmt.Errorf("%w: invalid import batch status %q", ErrInvalidInput, status)
	}

	var batch *ImportBatch
	err := d.withWriteLock(ctx, func(tx *sql.Tx) error {
		id := strings.TrimSpace(in.ID)
		if id == "" {
			id = d.NewID()
		}
		now := time.Now().UTC()
		nowStr := formatSortableTime(now)
		var completedAt, rolledBackAt *time.Time
		if status == "completed" || status == "partial" {
			t := now
			completedAt = &t
		} else if status == "rolled_back" {
			t := now
			rolledBackAt = &t
		}
		b := &ImportBatch{
			ID:                id,
			Provider:          provider,
			Mode:              mode,
			Status:            status,
			Label:             strings.TrimSpace(in.Label),
			SourceSummaryJSON: defaultJSON(in.SourceSummaryJSON, "{}"),
			ScopeJSON:         defaultJSON(in.ScopeJSON, "{}"),
			MappingJSON:       defaultJSON(in.MappingJSON, "{}"),
			FilterJSON:        defaultJSON(in.FilterJSON, "{}"),
			OptionsJSON:       defaultJSON(in.OptionsJSON, "{}"),
			SelectionJSON:     defaultJSON(in.SelectionJSON, "{}"),
			CheckpointJSON:    defaultJSON(in.CheckpointJSON, "{}"),
			StatsJSON:         defaultJSON(in.StatsJSON, "{}"),
			WarningsJSON:      defaultJSON(in.WarningsJSON, "[]"),
			ErrorMessage:      in.ErrorMessage,
			CreatedAt:         now,
			UpdatedAt:         now,
			CompletedAt:       completedAt,
			RolledBackAt:      rolledBackAt,
		}
		_, err := tx.ExecContext(ctx, `
			INSERT INTO import_batches (
				id, provider, mode, status, label,
				source_summary_json, scope_json, mapping_json, filter_json,
				options_json, selection_json, checkpoint_json, stats_json,
				warnings_json, error_message,
				created_at, updated_at, completed_at, rolled_back_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			b.ID, b.Provider, b.Mode, b.Status, b.Label,
			b.SourceSummaryJSON, b.ScopeJSON, b.MappingJSON, b.FilterJSON,
			b.OptionsJSON, b.SelectionJSON, b.CheckpointJSON, b.StatsJSON,
			b.WarningsJSON, b.ErrorMessage,
			nowStr, nowStr, formatTimePtr(b.CompletedAt), formatTimePtr(b.RolledBackAt),
		)
		if err != nil {
			if strings.Contains(err.Error(), "UNIQUE") || strings.Contains(err.Error(), "PRIMARY KEY") {
				return ErrConflict
			}
			return err
		}
		batch = b
		return nil
	})
	return batch, err
}

func (d *DB) getImportBatchQ(ctx context.Context, q sqlQueryer, id string) (*ImportBatch, error) {
	b, err := scanImportBatch(q.QueryRowContext(ctx, `SELECT `+importBatchSelectColumns+` FROM import_batches WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return b, err
}

func (d *DB) GetImportBatch(ctx context.Context, id string) (*ImportBatch, error) {
	return d.getImportBatchQ(ctx, d.sql, id)
}

func (d *DB) ListImportBatches(ctx context.Context, limit int) ([]ImportBatch, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := d.sql.QueryContext(ctx, `
		SELECT `+importBatchSelectColumns+`
		FROM import_batches
		ORDER BY created_at DESC, id DESC
		LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make([]ImportBatch, 0)
	for rows.Next() {
		b, err := scanImportBatch(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *b)
	}
	return out, rows.Err()
}

// ImportTempRefs maps every resumable or in-flight batch to its archive ID
// (empty for live imports). Cleanup must never use paginated history.
func (d *DB) ImportTempRefs(ctx context.Context, activeIDs []string) (map[string]string, error) {
	active, err := json.Marshal(activeIDs)
	if err != nil {
		return nil, err
	}
	rows, err := d.sql.QueryContext(ctx, `
		SELECT id, COALESCE(json_extract(source_summary_json, '$.archive_id'), '')
		FROM import_batches
		WHERE status IN ('draft', 'staging', 'running', 'paused', 'failed')
		   OR id IN (SELECT value FROM json_each(?))`, string(active))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	refs := make(map[string]string)
	for rows.Next() {
		var batchID, archiveID string
		if err := rows.Scan(&batchID, &archiveID); err != nil {
			return nil, err
		}
		refs[batchID] = archiveID
	}
	return refs, rows.Err()
}

func (d *DB) UpdateImportBatch(ctx context.Context, id string, in UpdateImportBatchInput) (*ImportBatch, error) {
	var sets []string
	var args []any

	if in.Status != nil {
		status := strings.TrimSpace(*in.Status)
		if !validImportBatchStatus(status) {
			return nil, fmt.Errorf("%w: invalid import batch status %q", ErrInvalidInput, status)
		}
		sets = append(sets, "status = ?")
		args = append(args, status)
	}
	if in.Label != nil {
		sets = append(sets, "label = ?")
		args = append(args, strings.TrimSpace(*in.Label))
	}
	if in.SourceSummaryJSON != nil {
		sets = append(sets, "source_summary_json = ?")
		args = append(args, defaultJSON(*in.SourceSummaryJSON, "{}"))
	}
	if in.ScopeJSON != nil {
		sets = append(sets, "scope_json = ?")
		args = append(args, defaultJSON(*in.ScopeJSON, "{}"))
	}
	if in.MappingJSON != nil {
		sets = append(sets, "mapping_json = ?")
		args = append(args, defaultJSON(*in.MappingJSON, "{}"))
	}
	if in.FilterJSON != nil {
		sets = append(sets, "filter_json = ?")
		args = append(args, defaultJSON(*in.FilterJSON, "{}"))
	}
	if in.OptionsJSON != nil {
		sets = append(sets, "options_json = ?")
		args = append(args, defaultJSON(*in.OptionsJSON, "{}"))
	}
	if in.SelectionJSON != nil {
		sets = append(sets, "selection_json = ?")
		args = append(args, defaultJSON(*in.SelectionJSON, "{}"))
	}
	if in.CheckpointJSON != nil {
		sets = append(sets, "checkpoint_json = ?")
		args = append(args, defaultJSON(*in.CheckpointJSON, "{}"))
	}
	if in.StatsJSON != nil {
		sets = append(sets, "stats_json = ?")
		args = append(args, defaultJSON(*in.StatsJSON, "{}"))
	}
	if in.WarningsJSON != nil {
		sets = append(sets, "warnings_json = ?")
		args = append(args, defaultJSON(*in.WarningsJSON, "[]"))
	}
	if in.ErrorMessage != nil {
		sets = append(sets, "error_message = ?")
		args = append(args, *in.ErrorMessage)
	}

	now := time.Now().UTC()
	nowStr := formatSortableTime(now)
	if in.ClearCompletedAt {
		sets = append(sets, "completed_at = NULL")
	} else if in.CompletedAt != nil {
		sets = append(sets, "completed_at = ?")
		args = append(args, formatSortableTime(*in.CompletedAt))
	} else if in.Status != nil && (strings.TrimSpace(*in.Status) == "completed" || strings.TrimSpace(*in.Status) == "partial") {
		sets = append(sets, "completed_at = COALESCE(completed_at, ?)")
		args = append(args, nowStr)
	}
	if in.ClearRolledBackAt {
		sets = append(sets, "rolled_back_at = NULL")
	} else if in.RolledBackAt != nil {
		sets = append(sets, "rolled_back_at = ?")
		args = append(args, formatSortableTime(*in.RolledBackAt))
	}

	var updated *ImportBatch
	err := d.withWriteLock(ctx, func(tx *sql.Tx) error {
		if len(sets) == 0 {
			var err error
			updated, err = d.getImportBatchQ(ctx, tx, id)
			return err
		}
		sets = append(sets, "updated_at = ?")
		args = append(args, nowStr, id)
		res, err := tx.ExecContext(ctx, `UPDATE import_batches SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...)
		if err != nil {
			return err
		}
		n, _ := res.RowsAffected()
		if n == 0 {
			return ErrNotFound
		}
		updated, err = d.getImportBatchQ(ctx, tx, id)
		return err
	})
	return updated, err
}

func (d *DB) DeleteImportBatch(ctx context.Context, id string) error {
	return d.withWriteLock(ctx, func(tx *sql.Tx) error {
		var status string
		err := tx.QueryRowContext(ctx, `SELECT status FROM import_batches WHERE id = ?`, id).Scan(&status)
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if status == "running" {
			return fmt.Errorf("%w: cannot delete a running import batch", ErrConflict)
		}
		var hasRecords bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM import_records WHERE batch_id = ?)`, id).Scan(&hasRecords); err != nil {
			return err
		}
		if hasRecords {
			return fmt.Errorf("%w: cannot delete an import batch that still has imported records; roll it back first", ErrConflict)
		}
		_, err = tx.ExecContext(ctx, `DELETE FROM import_batches WHERE id = ?`, id)
		return err
	})
}

func (d *DB) recordContainerMappingTx(ctx context.Context, tx *sql.Tx, batchID, provider, entityKind, externalKey, wzyrmID string, createdNew bool, nowStr string) error {
	cn := 0
	if createdNew {
		cn = 1
	}
	_, err := tx.ExecContext(ctx, `
		INSERT INTO import_records (batch_id, provider, entity_kind, external_key, wzyrm_id, created_new, created_at)
		VALUES (?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(provider, entity_kind, external_key) DO NOTHING`,
		batchID, provider, entityKind, externalKey, wzyrmID, cn, nowStr,
	)
	return err
}

func (d *DB) EnsureImportedCategory(ctx context.Context, in EnsureCategoryInput) (*model.Category, bool, error) {
	batchID := strings.TrimSpace(in.BatchID)
	provider := strings.TrimSpace(in.Provider)
	extKey := strings.TrimSpace(in.ExternalKey)
	if batchID == "" || provider == "" || extKey == "" {
		return nil, false, fmt.Errorf("%w: batch_id, provider, and external_key required", ErrInvalidInput)
	}

	var cat *model.Category
	var createdNew bool
	err := d.withWriteLock(ctx, func(tx *sql.Tx) error {
		now := time.Now().UTC()
		nowStr := formatSortableTime(now)

		if reuseID := strings.TrimSpace(in.ReuseExistingID); reuseID != "" {
			existing, err := d.getCategoryQ(ctx, tx, reuseID)
			if err != nil {
				return err
			}
			if err := d.recordContainerMappingTx(ctx, tx, batchID, provider, "category", extKey, existing.ID, false, nowStr); err != nil {
				return err
			}
			cat = existing
			createdNew = false
			return nil
		}

		var recordedID string
		err := tx.QueryRowContext(ctx, `
			SELECT wzyrm_id FROM import_records
			WHERE provider = ? AND entity_kind = 'category' AND external_key = ?`,
			provider, extKey,
		).Scan(&recordedID)
		if err == nil {
			if existing, gErr := d.getCategoryQ(ctx, tx, recordedID); gErr == nil {
				cat = existing
				createdNew = false
				return nil
			} else if !errors.Is(gErr, ErrNotFound) {
				return gErr
			}
			if _, err := tx.ExecContext(ctx, `
				DELETE FROM import_records
				WHERE provider = ? AND entity_kind = 'category' AND external_key = ?`,
				provider, extKey,
			); err != nil {
				return err
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}

		name := strings.TrimSpace(in.Name)
		if in.ReuseByName && name != "" {
			var existingID string
			err := tx.QueryRowContext(ctx, `
				SELECT id FROM categories
				WHERE lower(trim(name)) = lower(?)
				ORDER BY position ASC, created_at ASC
				LIMIT 1`, name).Scan(&existingID)
			if err == nil {
				existing, gErr := d.getCategoryQ(ctx, tx, existingID)
				if gErr != nil {
					return gErr
				}
				if err := d.recordContainerMappingTx(ctx, tx, batchID, provider, "category", extKey, existing.ID, false, nowStr); err != nil {
					return err
				}
				cat = existing
				createdNew = false
				return nil
			} else if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}

		if name == "" {
			name = "Imported"
		}
		var pos int
		if in.Position != nil {
			pos = *in.Position
		} else {
			var maxPos sql.NullInt64
			_ = tx.QueryRowContext(ctx, `SELECT MAX(position) FROM categories`).Scan(&maxPos)
			if maxPos.Valid {
				pos = int(maxPos.Int64) + 1
			}
		}

		c := &model.Category{
			ID:        d.NewID(),
			Name:      name,
			Position:  pos,
			CreatedAt: now,
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO categories (id, name, icon, tint, position, collapsed, created_at)
			VALUES (?, ?, '', '', ?, 0, ?)`,
			c.ID, c.Name, c.Position, nowStr,
		); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO import_records (batch_id, provider, entity_kind, external_key, wzyrm_id, created_new, created_at)
			VALUES (?, ?, 'category', ?, ?, 1, ?)`,
			batchID, provider, extKey, c.ID, nowStr,
		); err != nil {
			return err
		}
		cat = c
		createdNew = true
		return nil
	})
	return cat, createdNew, err
}

func hasASCIIAlnum(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') {
			return true
		}
	}
	return false
}

func safeImportBaseSlug(preferred, name string) (base string, isFallback bool) {
	raw := strings.TrimSpace(preferred)
	if !hasASCIIAlnum(raw) && hasASCIIAlnum(strings.TrimSpace(name)) {
		raw = strings.TrimSpace(name)
	}
	if !hasASCIIAlnum(raw) {
		return "imported", true
	}
	base = slugify(raw)
	// Never target or collide with the scratchpad channel "_".
	if base == "" || base == "_" || !channelSlugRegex.MatchString(base) {
		return "imported", true
	}
	return base, false
}

func nextAvailableChannelSlugTx(ctx context.Context, tx *sql.Tx, base string) (string, error) {
	candidate := base
	for n := 2; ; n++ {
		if candidate != "_" {
			var exists bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM channels WHERE slug = ?)`, candidate).Scan(&exists); err != nil {
				return "", err
			}
			if !exists {
				return candidate, nil
			}
		}
		suffix := fmt.Sprintf("-%d", n)
		prefix := base
		if maxPrefix := 64 - len(suffix); len(prefix) > maxPrefix {
			prefix = strings.TrimRight(prefix[:maxPrefix], "-")
			if prefix == "" {
				prefix = "imported"
			}
		}
		candidate = prefix + suffix
	}
}

func (d *DB) EnsureImportedChannel(ctx context.Context, in EnsureChannelInput) (*model.Channel, bool, error) {
	batchID := strings.TrimSpace(in.BatchID)
	provider := strings.TrimSpace(in.Provider)
	extKey := strings.TrimSpace(in.ExternalKey)
	if batchID == "" || provider == "" || extKey == "" {
		return nil, false, fmt.Errorf("%w: batch_id, provider, and external_key required", ErrInvalidInput)
	}

	var ch *model.Channel
	var createdNew bool
	err := d.withWriteLock(ctx, func(tx *sql.Tx) error {
		now := time.Now().UTC()
		nowStr := formatSortableTime(now)

		if reuseRef := strings.TrimSpace(in.ReuseExistingID); reuseRef != "" {
			targetID, _, _, err := resolveChannelQ(ctx, tx, reuseRef)
			if err != nil {
				return err
			}
			existing, err := d.getChannelExactQ(ctx, tx, targetID)
			if err != nil {
				return err
			}
			if err := d.recordContainerMappingTx(ctx, tx, batchID, provider, "channel", extKey, existing.ID, false, nowStr); err != nil {
				return err
			}
			ch = existing
			createdNew = false
			return nil
		}

		recordKey := extKey
		if !in.ReuseBySlug {
			// Check batch-scoped key first so resuming B2 stays idempotent even if B1 rolled back extKey.
			scopedKey := batchID + ":" + extKey
			var scopedID string
			sErr := tx.QueryRowContext(ctx, `
				SELECT wzyrm_id FROM import_records
				WHERE provider = ? AND entity_kind = 'channel' AND external_key = ?`,
				provider, scopedKey,
			).Scan(&scopedID)
			if sErr == nil {
				if scopedCh, sgErr := d.getChannelExactQ(ctx, tx, scopedID); sgErr == nil {
					ch = scopedCh
					createdNew = false
					return nil
				} else if !errors.Is(sgErr, ErrNotFound) {
					return sgErr
				}
				if _, err := tx.ExecContext(ctx, `
					DELETE FROM import_records
					WHERE provider = ? AND entity_kind = 'channel' AND external_key = ?`,
					provider, scopedKey,
				); err != nil {
					return err
				}
			} else if !errors.Is(sErr, sql.ErrNoRows) {
				return sErr
			}
		}

		var recordedBatchID, recordedID string
		err := tx.QueryRowContext(ctx, `
			SELECT batch_id, wzyrm_id FROM import_records
			WHERE provider = ? AND entity_kind = 'channel' AND external_key = ?`,
			provider, extKey,
		).Scan(&recordedBatchID, &recordedID)
		if err == nil {
			if existing, gErr := d.getChannelExactQ(ctx, tx, recordedID); gErr == nil {
				// Honor ReuseBySlug=false (CreateNew) across batches by scoping new channel records to batchID,
				// while remaining idempotent on same-batch chunks/resumes.
				if in.ReuseBySlug || recordedBatchID == batchID {
					ch = existing
					createdNew = false
					return nil
				}
				recordKey = batchID + ":" + extKey
			} else if !errors.Is(gErr, ErrNotFound) {
				return gErr
			} else {
				if _, err := tx.ExecContext(ctx, `
					DELETE FROM import_records
					WHERE provider = ? AND entity_kind = 'channel' AND external_key = ?`,
					provider, extKey,
				); err != nil {
					return err
				}
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}

		name := strings.TrimSpace(in.Name)
		if name == "" {
			name = "imported"
		}
		baseSlug, isFallback := safeImportBaseSlug(in.PreferredSlug, name)

		if in.ReuseBySlug && !isFallback && baseSlug != "_" {
			var existingID string
			err := tx.QueryRowContext(ctx, `SELECT id FROM channels WHERE slug = ?`, baseSlug).Scan(&existingID)
			if err == nil {
				// Never merge two distinct source channels into the same target within one batch
				// (e.g. Cat A / #general and Cat B / #general in Mirror mode).
				var claimedByOther bool
				if err := tx.QueryRowContext(ctx, `
					SELECT EXISTS(
						SELECT 1 FROM import_records
						WHERE batch_id = ? AND provider = ? AND entity_kind = 'channel' AND wzyrm_id = ? AND external_key != ?
					)`, batchID, provider, existingID, extKey,
				).Scan(&claimedByOther); err != nil {
					return err
				}
				if !claimedByOther {
					existing, gErr := d.getChannelExactQ(ctx, tx, existingID)
					if gErr != nil {
						return gErr
					}
					if err := d.recordContainerMappingTx(ctx, tx, batchID, provider, "channel", extKey, existing.ID, false, nowStr); err != nil {
						return err
					}
					ch = existing
					createdNew = false
					return nil
				}
			} else if !errors.Is(err, sql.ErrNoRows) {
				return err
			}
		}

		slug, err := nextAvailableChannelSlugTx(ctx, tx, baseSlug)
		if err != nil {
			return err
		}
		var maxPos sql.NullInt64
		_ = tx.QueryRowContext(ctx, `SELECT MAX(position) FROM channels`).Scan(&maxPos)
		pos := int(maxPos.Int64) + 1

		var catID *string
		if in.CategoryID != nil {
			if trimmed := strings.TrimSpace(*in.CategoryID); trimmed != "" {
				var catExists bool
				if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM categories WHERE id = ?)`, trimmed).Scan(&catExists); err != nil {
					return err
				}
				if catExists {
					catID = &trimmed
				}
			}
		}

		created := &model.Channel{
			ID:          d.NewID(),
			Slug:        slug,
			Name:        name,
			CategoryID:  catID,
			Position:    pos,
			Kind:        "stream",
			DefaultView: "stream",
			CreatedAt:   now,
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO channels (id, slug, name, icon, tint, category_id, position, kind, default_view, default_ttl_sec, created_at)
			VALUES (?, ?, ?, '', '', ?, ?, 'stream', 'stream', NULL, ?)`,
			created.ID, created.Slug, created.Name, created.CategoryID, created.Position, nowStr,
		); err != nil {
			return err
		}
		if err := clearSlugRedirectTx(ctx, tx, created.Slug); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO import_records (batch_id, provider, entity_kind, external_key, wzyrm_id, created_new, created_at)
			VALUES (?, ?, 'channel', ?, ?, 1, ?)`,
			batchID, provider, recordKey, created.ID, nowStr,
		); err != nil {
			return err
		}
		ev := &model.Event{
			Type:      "channel.created",
			ChannelID: created.ID,
			ActorID:   "import:" + provider,
			Timestamp: now,
			Payload:   created,
		}
		if err := d.appendEventTx(ctx, tx, ev); err != nil {
			return err
		}
		ch = created
		createdNew = true
		return nil
	})
	return ch, createdNew, err
}

func (d *DB) getThreadQ(ctx context.Context, q sqlQueryer, id string) (*model.Thread, error) {
	var th model.Thread
	var parentID sql.NullString
	var archived int
	var createdAt, lastAct string
	err := q.QueryRowContext(ctx, `
		SELECT t.id, t.channel_id, t.parent_item_id, t.title, t.icon, t.archived, t.created_at, t.last_activity_at,
		       (SELECT COUNT(*) FROM items i WHERE i.thread_id = t.id AND i.deleted_at IS NULL) AS item_count
		FROM threads t WHERE t.id = ?`, id,
	).Scan(&th.ID, &th.ChannelID, &parentID, &th.Title, &th.Icon, &archived, &createdAt, &lastAct, &th.ItemCount)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if parentID.Valid {
		v := parentID.String
		th.ParentItemID = &v
	}
	th.Archived = archived != 0
	th.CreatedAt = parseTime(createdAt)
	th.LastActivityAt = parseTime(lastAct)
	return &th, nil
}

func (d *DB) EnsureImportedThread(ctx context.Context, in EnsureThreadInput) (*model.Thread, bool, error) {
	batchID := strings.TrimSpace(in.BatchID)
	provider := strings.TrimSpace(in.Provider)
	extKey := strings.TrimSpace(in.ExternalKey)
	channelID := strings.TrimSpace(in.ChannelID)
	if batchID == "" || provider == "" || extKey == "" || channelID == "" {
		return nil, false, fmt.Errorf("%w: batch_id, provider, external_key, and channel_id required", ErrInvalidInput)
	}

	var thread *model.Thread
	var createdNew bool
	err := d.withWriteLock(ctx, func(tx *sql.Tx) error {
		now := time.Now().UTC()
		nowStr := formatSortableTime(now)

		resolvedChID, _, _, _, err := resolveChannelByIDQ(ctx, tx, channelID)
		if err != nil {
			return err
		}
		channelID = resolvedChID

		recordKey := extKey
		// Check channel-scoped key first so (chB, extKey) stays idempotent even if chA's plain extKey rolls back.
		scopedKey := channelID + ":" + extKey
		var scopedID string
		sErr := tx.QueryRowContext(ctx, `
			SELECT wzyrm_id FROM import_records
			WHERE provider = ? AND entity_kind = 'thread' AND external_key = ?`,
			provider, scopedKey,
		).Scan(&scopedID)
		if sErr == nil {
			if scopedTh, sgErr := d.getThreadQ(ctx, tx, scopedID); sgErr == nil && scopedTh.ChannelID == channelID {
				thread = scopedTh
				createdNew = false
				return nil
			} else if sgErr != nil && !errors.Is(sgErr, ErrNotFound) {
				return sgErr
			}
			if _, err := tx.ExecContext(ctx, `
				DELETE FROM import_records
				WHERE provider = ? AND entity_kind = 'thread' AND external_key = ?`,
				provider, scopedKey,
			); err != nil {
				return err
			}
		} else if !errors.Is(sErr, sql.ErrNoRows) {
			return sErr
		}

		var recordedID string
		err = tx.QueryRowContext(ctx, `
			SELECT wzyrm_id FROM import_records
			WHERE provider = ? AND entity_kind = 'thread' AND external_key = ?`,
			provider, extKey,
		).Scan(&recordedID)
		if err == nil {
			if existing, gErr := d.getThreadQ(ctx, tx, recordedID); gErr == nil {
				if existing.ChannelID == channelID {
					thread = existing
					createdNew = false
					return nil
				}
				// Never reuse a thread belonging to a different wzyrm channel; scope by target channelID.
				recordKey = scopedKey
			} else if !errors.Is(gErr, ErrNotFound) {
				return gErr
			} else {
				if _, err := tx.ExecContext(ctx, `
					DELETE FROM import_records
					WHERE provider = ? AND entity_kind = 'thread' AND external_key = ?`,
					provider, extKey,
				); err != nil {
					return err
				}
			}
		} else if !errors.Is(err, sql.ErrNoRows) {
			return err
		}

		var parentID *string
		if in.ParentItemID != nil && strings.TrimSpace(*in.ParentItemID) != "" {
			pid := strings.TrimSpace(*in.ParentItemID)
			var validParent bool
			if err := tx.QueryRowContext(ctx, `
				SELECT EXISTS(SELECT 1 FROM items WHERE id = ? AND channel_id = ? AND deleted_at IS NULL)`,
				pid, channelID,
			).Scan(&validParent); err != nil {
				return err
			}
			if validParent {
				var existingThreadID string
				err := tx.QueryRowContext(ctx, `SELECT id FROM threads WHERE parent_item_id = ?`, pid).Scan(&existingThreadID)
				if err == nil {
					existing, gErr := d.getThreadQ(ctx, tx, existingThreadID)
					if gErr != nil {
						return gErr
					}
					if err := d.recordContainerMappingTx(ctx, tx, batchID, provider, "thread", recordKey, existing.ID, false, nowStr); err != nil {
						return err
					}
					thread = existing
					createdNew = false
					return nil
				} else if !errors.Is(err, sql.ErrNoRows) {
					return err
				}
				parentID = &pid
			}
		}

		title := strings.TrimSpace(in.Title)
		if title == "" {
			title = "Thread"
		}
		createdAt := now
		threadID := d.NewID()
		if !in.CreatedAt.IsZero() {
			createdAt = clampImportTime(in.CreatedAt, now)
			threadID = d.NewIDAt(createdAt, 0)
		}
		createdStr := formatSortableTime(createdAt)
		archivedInt := 0
		if in.Archived {
			archivedInt = 1
		}

		th := &model.Thread{
			ID:             threadID,
			ChannelID:      channelID,
			ParentItemID:   parentID,
			Title:          title,
			Archived:       in.Archived,
			CreatedAt:      createdAt,
			LastActivityAt: createdAt,
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO threads (id, channel_id, parent_item_id, title, icon, archived, created_at, last_activity_at)
			VALUES (?, ?, ?, ?, '', ?, ?, ?)`,
			th.ID, th.ChannelID, th.ParentItemID, th.Title, archivedInt, createdStr, createdStr,
		); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			INSERT INTO import_records (batch_id, provider, entity_kind, external_key, wzyrm_id, created_new, created_at)
			VALUES (?, ?, 'thread', ?, ?, 1, ?)`,
			batchID, provider, recordKey, th.ID, nowStr,
		); err != nil {
			return err
		}
		thread = th
		createdNew = true
		return nil
	})
	return thread, createdNew, err
}

// LookupImportedItemIDs returns only external keys whose mapped item still exists
// in items so permanently purged items can be re-imported cleanly.
func (d *DB) LookupImportedItemIDs(ctx context.Context, provider string, externalKeys []string) (map[string]string, error) {
	out := make(map[string]string)
	if len(externalKeys) == 0 {
		return out, nil
	}
	keysJSON, err := json.Marshal(externalKeys)
	if err != nil {
		return nil, err
	}
	rows, err := d.sql.QueryContext(ctx, `
		SELECT r.external_key, r.wzyrm_id
		FROM import_records r
		JOIN items i ON i.id = r.wzyrm_id
		WHERE r.provider = ?
		  AND r.entity_kind = 'item'
		  AND r.external_key IN (SELECT value FROM json_each(?))`,
		strings.TrimSpace(provider), string(keysJSON),
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	for rows.Next() {
		var extKey, itemID string
		if err := rows.Scan(&extKey, &itemID); err != nil {
			return nil, err
		}
		out[extKey] = itemID
	}
	return out, rows.Err()
}

func isSafeImportLinkURL(raw string) bool {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || u.Hostname() == "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return scheme == "http" || scheme == "https"
}

func importLinkDomain(rawURL, domain string) string {
	d := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(domain)), "www.")
	if d != "" {
		return d
	}
	if u, err := url.Parse(strings.TrimSpace(rawURL)); err == nil {
		return strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	}
	return ""
}

func (d *DB) CommitImportChunk(ctx context.Context, batchID, provider string, items []ImportItemInput, checkpointJSON, statsJSON, warningsJSON string) (ImportCommitResult, error) {
	res := ImportCommitResult{
		ImportedIDs:      make([]string, 0, len(items)),
		ExternalToItemID: make(map[string]string, len(items)),
	}
	batchID = strings.TrimSpace(batchID)
	provider = strings.TrimSpace(provider)
	if batchID == "" || provider == "" {
		return res, fmt.Errorf("%w: batch_id and provider required", ErrInvalidInput)
	}

	err := d.withWriteLock(ctx, func(tx *sql.Tx) error {
		var batchStatus string
		if err := tx.QueryRowContext(ctx, `SELECT status FROM import_batches WHERE id = ?`, batchID).Scan(&batchStatus); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}

		extKeys := make([]string, 0, len(items))
		for _, item := range items {
			if k := strings.TrimSpace(item.ExternalKey); k != "" {
				extKeys = append(extKeys, k)
			}
		}
		liveExisting := make(map[string]string)
		if len(extKeys) > 0 {
			keysJSON, err := json.Marshal(extKeys)
			if err != nil {
				return err
			}
			rows, err := tx.QueryContext(ctx, `
				SELECT r.external_key, r.wzyrm_id
				FROM import_records r
				JOIN items i ON i.id = r.wzyrm_id
				WHERE r.provider = ?
				  AND r.entity_kind = 'item'
				  AND r.external_key IN (SELECT value FROM json_each(?))`,
				provider, string(keysJSON),
			)
			if err != nil {
				return err
			}
			for rows.Next() {
				var k, id string
				if err := rows.Scan(&k, &id); err != nil {
					rows.Close()
					return err
				}
				liveExisting[k] = id
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
		}

		now := time.Now().UTC()
		nowStr := formatSortableTime(now)
		actorID := "import:" + provider
		seenInChunk := make(map[string]string, len(items))
		threadMaxActivity := make(map[string]time.Time)
		verifiedChannels := make(map[string]bool)
		verifiedThreads := make(map[string]bool)

		for _, in := range items {
			chID := strings.TrimSpace(in.ChannelID)
			if chID == "" {
				return fmt.Errorf("%w: channel_id required for imported item", ErrInvalidInput)
			}
			extKey := strings.TrimSpace(in.ExternalKey)
			if extKey != "" {
				if existingID, ok := liveExisting[extKey]; ok {
					res.SkippedCount++
					res.ExternalToItemID[extKey] = existingID
					continue
				}
				if existingID, ok := seenInChunk[extKey]; ok {
					res.SkippedCount++
					res.ExternalToItemID[extKey] = existingID
					continue
				}
			}

			var itemID string
			var createdAt, updatedAt time.Time
			if in.PreserveTimestamp && !in.OriginalTimestamp.IsZero() {
				createdAt = clampImportTime(in.OriginalTimestamp, now)
				itemID = d.NewIDAt(createdAt, in.TieBits)
				updatedAt = createdAt
				if in.EditedAt != nil && !in.EditedAt.IsZero() {
					edited := clampImportTime(*in.EditedAt, now)
					if edited.After(createdAt) {
						updatedAt = edited
					}
				}
			} else {
				createdAt = now
				updatedAt = now
				itemID = d.NewID()
			}
			createdAtStr := formatSortableTime(createdAt)
			updatedAtStr := formatSortableTime(updatedAt)

			seq, err := d.nextSeqTx(ctx, tx)
			if err != nil {
				return err
			}
			res.LastSeq = seq

			authorKind := strings.TrimSpace(in.AuthorKind)
			if authorKind == "" {
				authorKind = "user"
			}
			// Preserve empty author_name when caller disabled include_author_names.
			authorName := in.AuthorName

			pinnedInt := 0
			var pinnedAt any
			pinnedBy := ""
			if in.Pinned {
				pinnedInt = 1
				if in.PinnedAt != nil && !in.PinnedAt.IsZero() {
					pinnedAt = formatSortableTime(clampImportTime(*in.PinnedAt, now))
				} else {
					pinnedAt = createdAtStr
				}
				pinnedBy = strings.TrimSpace(in.PinnedBy)
				if pinnedBy == "" {
					pinnedBy = actorID
				}
			}

			metaJSON := "{}"
			if len(in.Metadata) > 0 {
				b, err := json.Marshal(in.Metadata)
				if err != nil {
					return err
				}
				metaJSON = string(b)
			} else if trimmed := strings.TrimSpace(in.MetadataJSON); trimmed != "" {
				metaJSON = trimmed
			}

			if !verifiedChannels[chID] {
				var exists bool
				if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM channels WHERE id = ?)`, chID).Scan(&exists); err != nil {
					return err
				}
				if !exists {
					return fmt.Errorf("%w: target channel %s no longer exists", ErrNotFound, chID)
				}
				verifiedChannels[chID] = true
			}

			var threadID any
			var threadIDStr string
			if in.ThreadID != nil && strings.TrimSpace(*in.ThreadID) != "" {
				threadIDStr = strings.TrimSpace(*in.ThreadID)
				threadCacheKey := chID + ":" + threadIDStr
				if !verifiedThreads[threadCacheKey] {
					var exists bool
					if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM threads WHERE id = ? AND channel_id = ?)`, threadIDStr, chID).Scan(&exists); err != nil {
						return err
					}
					if !exists {
						return fmt.Errorf("%w: target thread %s no longer exists", ErrNotFound, threadIDStr)
					}
					verifiedThreads[threadCacheKey] = true
				}
				threadID = threadIDStr
			}

			if _, err := tx.ExecContext(ctx, `
				INSERT INTO items (
					id, seq, channel_id, thread_id, author_kind, author_name, actor_id, source_device,
					body, pinned, pinned_at, pinned_by, expires_at, metadata_json, created_at, updated_at
				) VALUES (?, ?, ?, ?, ?, ?, ?, '', ?, ?, ?, ?, NULL, ?, ?, ?)`,
				itemID, seq, chID, threadID, authorKind, authorName, actorID,
				in.Body, pinnedInt, pinnedAt, pinnedBy, metaJSON, createdAtStr, updatedAtStr,
			); err != nil {
				return err
			}

			if threadIDStr != "" {
				if prev, ok := threadMaxActivity[threadIDStr]; !ok || createdAt.After(prev) {
					threadMaxActivity[threadIDStr] = createdAt
				}
			}

			var filenames, extracted []string
			if trimmed := strings.TrimSpace(in.ExtractedText); trimmed != "" {
				extracted = append(extracted, trimmed)
			}
			for _, att := range in.Attachments {
				attID := d.NewID()
				kind := strings.TrimSpace(att.Kind)
				if kind == "" {
					kind = "file"
				}
				mode := strings.TrimSpace(att.StorageMode)
				if mode == "" {
					mode = "managed"
				}
				backend := strings.TrimSpace(att.StorageBackend)
				if backend == "" {
					backend = "local"
				}
				mimeType := strings.TrimSpace(att.MimeType)
				if mimeType == "" {
					mimeType = "application/octet-stream"
				}
				wfJSON := ""
				if len(att.Waveform) > 0 {
					if b, err := json.Marshal(att.Waveform); err == nil {
						wfJSON = string(b)
					}
				}
				attMetaJSON := "{}"
				if len(att.Metadata) > 0 {
					if b, err := json.Marshal(att.Metadata); err == nil {
						attMetaJSON = string(b)
					}
				}
				if _, err := tx.ExecContext(ctx, `
					INSERT INTO attachments (
						id, item_id, kind, storage_mode, storage_backend, blob_hash, linked_path,
						filename, mime_type, size_bytes, width, height, duration_ms, sample_rate,
						bit_depth, audio_channels, thumb_path, sprite_path, sprite_frames,
						waveform_json, extracted_text, transcript_cues_json, metadata_json, created_at
					) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?, ?)`,
					attID, itemID, kind, mode, backend, att.BlobHash, att.LinkedPath,
					att.Filename, mimeType, att.SizeBytes, att.Width, att.Height, att.DurationMs, att.SampleRate,
					att.BitDepth, att.AudioChannels, att.ThumbPath, att.SpritePath, att.SpriteFrames,
					wfJSON, att.ExtractedText, attMetaJSON, createdAtStr,
				); err != nil {
					return err
				}
				if att.Filename != "" {
					filenames = append(filenames, att.Filename)
				}
				if att.ExtractedText != "" {
					extracted = append(extracted, att.ExtractedText)
				}
			}

			var linkParts, linkURLs []string
			seenLinks := make(map[string]struct{}, len(in.Links))
			for _, lnk := range in.Links {
				rawURL := strings.TrimSpace(lnk.URL)
				if !isSafeImportLinkURL(rawURL) {
					continue
				}
				if _, dup := seenLinks[rawURL]; dup {
					continue
				}
				seenLinks[rawURL] = struct{}{}

				dom := importLinkDomain(rawURL, lnk.Domain)
				canonical := strings.TrimSpace(lnk.CanonicalURL)
				if canonical != "" && !isSafeImportLinkURL(canonical) {
					canonical = ""
				}
				// status='ready' prevents unfurl.Worker storms while enabling has:link, domain:, and manual Refresh.
				if _, err := tx.ExecContext(ctx, `
					INSERT INTO link_embeds (
						id, item_id, url, canonical_url, domain, title, description,
						image_blob_hash, favicon_hash, status, created_at
					) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, 'ready', ?)`,
					d.NewID(), itemID, rawURL, canonical, dom, lnk.Title, lnk.Description,
					lnk.ImageBlobHash, lnk.FaviconHash, createdAtStr,
				); err != nil {
					return err
				}
				linkURLs = append(linkURLs, rawURL, canonical)
				linkParts = append(linkParts, rawURL, dom, lnk.Title, lnk.Description)
				if canonical != "" && canonical != rawURL {
					linkParts = append(linkParts, canonical)
				}
			}

			var tagList []string
			if len(in.Tags) > 0 {
				seenTags := make(map[string]struct{}, len(in.Tags))
				for _, rawTag := range in.Tags {
					name := normalizeTag(rawTag)
					if name == "" {
						continue
					}
					if _, dup := seenTags[name]; dup {
						continue
					}
					seenTags[name] = struct{}{}
					if err := d.attachTagTx(ctx, tx, itemID, name, "manual", createdAt); err != nil {
						return err
					}
					tagList = append(tagList, name)
				}
				slices.Sort(tagList)
			}

			if len(in.Attachments) > 0 {
				if err := indexFiles(ctx, tx, "a.item_id = ?", itemID); err != nil {
					return err
				}
			}

			if err := d.writeItemFTSTx(ctx, tx, itemID, in.Body,
				strings.Join(filenames, " "),
				strings.Join(extracted, " "),
				strings.Join(linkParts, " "),
				strings.Join(tagList, " "),
				linkURLs...,
			); err != nil {
				return err
			}

			if extKey != "" {
				// Live duplicates were skipped above; ON CONFLICT replaces stale rows from purged items.
				if _, err := tx.ExecContext(ctx, `
					INSERT INTO import_records (batch_id, provider, entity_kind, external_key, wzyrm_id, created_new, created_at)
					VALUES (?, ?, 'item', ?, ?, 1, ?)
					ON CONFLICT(provider, entity_kind, external_key) DO UPDATE SET
						batch_id = excluded.batch_id,
						wzyrm_id = excluded.wzyrm_id,
						created_new = 1,
						created_at = excluded.created_at`,
					batchID, provider, extKey, itemID, nowStr,
				); err != nil {
					return err
				}
				seenInChunk[extKey] = itemID
				res.ExternalToItemID[extKey] = itemID
			}
			res.ImportedIDs = append(res.ImportedIDs, itemID)
			res.ImportedCount++
		}

		for tid, maxAct := range threadMaxActivity {
			var curRaw string
			err := tx.QueryRowContext(ctx, `SELECT last_activity_at FROM threads WHERE id = ?`, tid).Scan(&curRaw)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			// Compare parsed instants rather than raw strings: RFC3339Nano ("...00Z") sorts
			// after fixed-width sortable time ("...00.500000000Z") because ASCII 'Z' > '.'.
			if parseTime(curRaw).Before(maxAct) {
				if _, err := tx.ExecContext(ctx, `UPDATE threads SET last_activity_at = ? WHERE id = ?`, formatSortableTime(maxAct), tid); err != nil {
					return err
				}
			}
		}

		batchSets := []string{"updated_at = ?"}
		batchArgs := []any{nowStr}
		if strings.TrimSpace(checkpointJSON) != "" {
			batchSets = append(batchSets, "checkpoint_json = ?")
			batchArgs = append(batchArgs, strings.TrimSpace(checkpointJSON))
		}
		if strings.TrimSpace(statsJSON) != "" {
			batchSets = append(batchSets, "stats_json = ?")
			batchArgs = append(batchArgs, strings.TrimSpace(statsJSON))
		}
		if strings.TrimSpace(warningsJSON) != "" {
			batchSets = append(batchSets, "warnings_json = ?")
			batchArgs = append(batchArgs, strings.TrimSpace(warningsJSON))
		}
		batchArgs = append(batchArgs, batchID)
		if _, err := tx.ExecContext(ctx, `UPDATE import_batches SET `+strings.Join(batchSets, ", ")+` WHERE id = ?`, batchArgs...); err != nil {
			return err
		}

		if res.LastSeq == 0 {
			_ = tx.QueryRowContext(ctx, `SELECT CAST(value AS INTEGER) FROM meta WHERE key = 'seq'`).Scan(&res.LastSeq)
		}
		return nil
	})
	return res, err
}

func (d *DB) LinkImportedReplies(ctx context.Context, batchID, provider string, pairs []ReplyLinkPair) error {
	if len(pairs) == 0 {
		return nil
	}
	provider = strings.TrimSpace(provider)
	if provider == "" {
		return fmt.Errorf("%w: provider required", ErrInvalidInput)
	}

	return d.withWriteLock(ctx, func(tx *sql.Tx) error {
		if bid := strings.TrimSpace(batchID); bid != "" {
			var exists bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM import_batches WHERE id = ?)`, bid).Scan(&exists); err != nil {
				return err
			}
			if !exists {
				return ErrNotFound
			}
		}

		extKeySet := make(map[string]struct{}, len(pairs)*2)
		directIDSet := make(map[string]struct{})
		for _, p := range pairs {
			if k := strings.TrimSpace(p.TargetExternalKey); k != "" {
				extKeySet[k] = struct{}{}
			}
			if id := strings.TrimSpace(p.SourceItemID); id != "" {
				directIDSet[id] = struct{}{}
			} else if k := strings.TrimSpace(p.SourceExternalKey); k != "" {
				extKeySet[k] = struct{}{}
			}
		}

		resolved := make(map[string]string, len(extKeySet))
		if len(extKeySet) > 0 {
			keys := make([]string, 0, len(extKeySet))
			for k := range extKeySet {
				keys = append(keys, k)
			}
			keysJSON, err := json.Marshal(keys)
			if err != nil {
				return err
			}
			rows, err := tx.QueryContext(ctx, `
				SELECT r.external_key, r.wzyrm_id
				FROM import_records r
				JOIN items i ON i.id = r.wzyrm_id
				WHERE r.provider = ?
				  AND r.entity_kind = 'item'
				  AND r.external_key IN (SELECT value FROM json_each(?))`,
				provider, string(keysJSON),
			)
			if err != nil {
				return err
			}
			for rows.Next() {
				var k, id string
				if err := rows.Scan(&k, &id); err != nil {
					rows.Close()
					return err
				}
				resolved[k] = id
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
		}

		liveDirect := make(map[string]bool, len(directIDSet))
		if len(directIDSet) > 0 {
			ids := make([]string, 0, len(directIDSet))
			for id := range directIDSet {
				ids = append(ids, id)
			}
			idsJSON, err := json.Marshal(ids)
			if err != nil {
				return err
			}
			rows, err := tx.QueryContext(ctx, `SELECT id FROM items WHERE id IN (SELECT value FROM json_each(?))`, string(idsJSON))
			if err != nil {
				return err
			}
			for rows.Next() {
				var id string
				if err := rows.Scan(&id); err != nil {
					rows.Close()
					return err
				}
				liveDirect[id] = true
			}
			rows.Close()
			if err := rows.Err(); err != nil {
				return err
			}
		}

		for _, p := range pairs {
			var srcID string
			if id := strings.TrimSpace(p.SourceItemID); id != "" {
				if liveDirect[id] {
					srcID = id
				}
			} else if k := strings.TrimSpace(p.SourceExternalKey); k != "" {
				srcID = resolved[k]
			}
			tgtID := resolved[strings.TrimSpace(p.TargetExternalKey)]
			if srcID == "" || tgtID == "" || srcID == tgtID {
				continue
			}
			if _, err := tx.ExecContext(ctx, `
				INSERT OR IGNORE INTO item_refs (source_item_id, target_item_id, relation, position)
				VALUES (?, ?, 'reply', 0)`,
				srcID, tgtID,
			); err != nil {
				return err
			}
		}
		return nil
	})
}

// LinkImportedThreadParents backfills threads.parent_item_id for threads whose
// starter item was committed after the thread was created (e.g. when 19-digit
// thread IDs sort before 18-digit parent channels or within the same chunk).
func (d *DB) LinkImportedThreadParents(ctx context.Context, batchID, provider string) (int, error) {
	batchID = strings.TrimSpace(batchID)
	provider = strings.TrimSpace(provider)
	if batchID == "" || provider == "" {
		return 0, fmt.Errorf("%w: batch_id and provider required", ErrInvalidInput)
	}

	var linked int
	err := d.withWriteLock(ctx, func(tx *sql.Tx) error {
		var exists bool
		if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM import_batches WHERE id = ?)`, batchID).Scan(&exists); err != nil {
			return err
		}
		if !exists {
			return ErrNotFound
		}

		type threadCandidate struct {
			threadID  string
			channelID string
			extKey    string
		}
		rows, err := tx.QueryContext(ctx, `
			SELECT t.id, t.channel_id, r.external_key
			FROM import_records r
			JOIN threads t ON t.id = r.wzyrm_id
			WHERE r.provider = ?1
			  AND r.entity_kind = 'thread'
			  AND t.parent_item_id IS NULL
			  AND (
				r.batch_id = ?2
				OR EXISTS (
					SELECT 1 FROM import_records ir
					WHERE ir.batch_id = ?2
					  AND ir.provider = ?1
					  AND ir.entity_kind = 'item'
					  AND ir.external_key IN (
						CASE WHEN r.external_key LIKE t.channel_id || ':%' THEN substr(r.external_key, length(t.channel_id) + 2) ELSE r.external_key END,
						?2 || ':' || CASE WHEN r.external_key LIKE t.channel_id || ':%' THEN substr(r.external_key, length(t.channel_id) + 2) ELSE r.external_key END
					  )
				)
			  )
			ORDER BY t.id`,
			provider, batchID,
		)
		if err != nil {
			return err
		}
		var threads []threadCandidate
		for rows.Next() {
			var c threadCandidate
			if err := rows.Scan(&c.threadID, &c.channelID, &c.extKey); err != nil {
				rows.Close()
				return err
			}
			threads = append(threads, c)
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return err
		}

		for _, th := range threads {
			rawKey := th.extKey
			if prefix := th.channelID + ":"; strings.HasPrefix(rawKey, prefix) {
				rawKey = strings.TrimPrefix(rawKey, prefix)
			}
			var starterID string
			// Prefer batch-scoped external key (skip_duplicates=false) before plain key, and
			// exclude items inside the thread itself so Discord forum opening posts stay standalone.
			err := tx.QueryRowContext(ctx, `
				SELECT i.id
				FROM import_records r
				JOIN items i ON i.id = r.wzyrm_id
				WHERE r.provider = ?1
				  AND r.entity_kind = 'item'
				  AND r.external_key IN (?2, ?3)
				  AND i.channel_id = ?4
				  AND i.deleted_at IS NULL
				  AND (i.thread_id IS NULL OR i.thread_id != ?5)
				  AND NOT EXISTS (SELECT 1 FROM threads other WHERE other.parent_item_id = i.id)
				ORDER BY CASE WHEN r.external_key = ?2 THEN 0 ELSE 1 END
				LIMIT 1`,
				provider, batchID+":"+rawKey, rawKey, th.channelID, th.threadID,
			).Scan(&starterID)
			if errors.Is(err, sql.ErrNoRows) {
				continue
			}
			if err != nil {
				return err
			}
			res, err := tx.ExecContext(ctx, `
				UPDATE threads SET parent_item_id = ? WHERE id = ? AND parent_item_id IS NULL`,
				starterID, th.threadID,
			)
			if err != nil {
				return err
			}
			if n, _ := res.RowsAffected(); n > 0 {
				linked += int(n)
			}
		}
		return nil
	})
	return linked, err
}

// The caller holds the storage removal lock until the returned blobs are deleted.
func (d *DB) CollectOrphanImportBlobs(ctx context.Context, candidates map[string]struct{}) ([]string, error) {
	var orphans []string
	err := d.withWriteLock(ctx, func(tx *sql.Tx) error {
		var err error
		orphans, err = collectOrphanBlobsTx(ctx, tx, candidates)
		return err
	})
	return orphans, err
}

func collectOrphanBlobsTx(ctx context.Context, tx *sql.Tx, candidateHashSet map[string]struct{}) ([]string, error) {
	if len(candidateHashSet) == 0 {
		return []string{}, nil
	}
	candidates := make([]string, 0, len(candidateHashSet))
	for h := range candidateHashSet {
		candidates = append(candidates, h)
	}
	candJSON, err := json.Marshal(candidates)
	if err != nil {
		return nil, err
	}
	orows, err := tx.QueryContext(ctx, `
		SELECT DISTINCT h.value FROM json_each(?) h
		WHERE h.value != ''
		  AND NOT EXISTS (SELECT 1 FROM attachments WHERE storage_mode != 'linked' AND blob_hash = h.value)
		  AND NOT EXISTS (SELECT 1 FROM link_embeds WHERE image_blob_hash = h.value OR favicon_hash = h.value)
		  AND NOT EXISTS (SELECT 1 FROM link_embed_media WHERE blob_hash = h.value)
		  AND NOT EXISTS (SELECT 1 FROM upload_sessions WHERE sha256 = h.value AND status = 'complete' AND attached = 0)
		ORDER BY h.value ASC`, string(candJSON))
	if err != nil {
		return nil, err
	}
	orphans := make([]string, 0)
	for orows.Next() {
		var h string
		if err := orows.Scan(&h); err != nil {
			orows.Close()
			return nil, err
		}
		orphans = append(orphans, h)
	}
	orows.Close()
	if err := orows.Err(); err != nil {
		return nil, err
	}
	if len(orphans) > 0 {
		orphansJSON, _ := json.Marshal(orphans)
		if _, err := tx.ExecContext(ctx, `DELETE FROM upload_sessions WHERE attached = 1 AND status = 'complete' AND sha256 IN (SELECT value FROM json_each(?))`, string(orphansJSON)); err != nil {
			return nil, err
		}
	}
	return orphans, nil
}

func recomputeThreadActivityTx(ctx context.Context, tx *sql.Tx, threadSet map[string]struct{}) error {
	if len(threadSet) == 0 {
		return nil
	}
	tids := make([]string, 0, len(threadSet))
	for tid := range threadSet {
		tids = append(tids, tid)
	}
	slices.Sort(tids)
	for _, tid := range tids {
		if _, err := tx.ExecContext(ctx, `
			UPDATE threads
			SET last_activity_at = COALESCE(
				(SELECT created_at FROM items WHERE thread_id = threads.id AND deleted_at IS NULL ORDER BY julianday(created_at) DESC, id DESC LIMIT 1),
				created_at
			)
			WHERE id = ?`, tid); err != nil {
			return err
		}
	}
	return nil
}

func populateRollbackMediaSets(attIDSet, derivedPathSet map[string]struct{}, deletedViews []ViewAttachmentInfo, result *ImportRollbackResult) {
	result.DeletedAttachments = make([]string, 0, len(attIDSet))
	for id := range attIDSet {
		result.DeletedAttachments = append(result.DeletedAttachments, id)
	}
	slices.Sort(result.DeletedAttachments)
	result.DerivedPaths = make([]string, 0, len(derivedPathSet))
	for p := range derivedPathSet {
		result.DerivedPaths = append(result.DerivedPaths, p)
	}
	slices.Sort(result.DerivedPaths)
	result.DeletedViews = append([]ViewAttachmentInfo{}, deletedViews...)
	slices.SortFunc(result.DeletedViews, func(a, b ViewAttachmentInfo) int {
		return strings.Compare(a.ID, b.ID)
	})
}

func (d *DB) finalizePartialRollbackArtifacts(ctx context.Context, candidateHashSet, attIDSet, derivedPathSet, affectedThreadSet map[string]struct{}, deletedViews []ViewAttachmentInfo, result *ImportRollbackResult) {
	populateRollbackMediaSets(attIDSet, derivedPathSet, deletedViews, result)
	if len(candidateHashSet) == 0 && len(affectedThreadSet) == 0 {
		return
	}
	cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()
	_ = d.withWriteLock(cleanupCtx, func(tx *sql.Tx) error {
		if orphans, err := collectOrphanBlobsTx(cleanupCtx, tx, candidateHashSet); err == nil {
			result.OrphanBlobHashes = orphans
		}
		_ = recomputeThreadActivityTx(cleanupCtx, tx, affectedThreadSet)
		_ = tx.QueryRowContext(cleanupCtx, `SELECT CAST(value AS INTEGER) FROM meta WHERE key = 'seq'`).Scan(&result.LastSeq)
		return nil
	})
}

// RollbackImportBatch removes a non-running batch's imported items in bounded transactions,
// deletes batch-created containers only when completely empty of non-batch content, and
// returns candidate orphan blobs and derived media paths for caller GC.
func (d *DB) RollbackImportBatch(ctx context.Context, batchID string) (ImportRollbackResult, error) {
	result := ImportRollbackResult{
		BatchID:            strings.TrimSpace(batchID),
		RemovedThreadIDs:   []string{},
		RemovedChannelIDs:  []string{},
		RemovedCategoryIDs: []string{},
		PreservedChannels:  []PreservedChannel{},
		DeletedAttachments: []string{},
		DeletedViews:       []ViewAttachmentInfo{},
		OrphanBlobHashes:   []string{},
		DerivedPaths:       []string{},
	}
	if result.BatchID == "" {
		return result, fmt.Errorf("%w: batch_id required", ErrInvalidInput)
	}

	var provider, status string
	err := d.sql.QueryRowContext(ctx, `SELECT provider, status FROM import_batches WHERE id = ?`, result.BatchID).Scan(&provider, &status)
	if errors.Is(err, sql.ErrNoRows) {
		return result, ErrNotFound
	}
	if err != nil {
		return result, err
	}
	if status == "running" {
		return result, fmt.Errorf("%w: cannot rollback a running import batch", ErrConflict)
	}

	var itemIDs []string
	rows, err := d.sql.QueryContext(ctx, `
		SELECT wzyrm_id FROM import_records
		WHERE batch_id = ? AND entity_kind = 'item'
		ORDER BY wzyrm_id`, result.BatchID)
	if err != nil {
		return result, err
	}
	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return result, err
		}
		itemIDs = append(itemIDs, id)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return result, err
	}

	actorID := "import:" + provider
	candidateHashSet := make(map[string]struct{})
	derivedPathSet := make(map[string]struct{})
	attIDSet := make(map[string]struct{})
	affectedThreadSet := make(map[string]struct{})
	var deletedViews []ViewAttachmentInfo

	for start := 0; start < len(itemIDs); start += rollbackChunkSize {
		end := start + rollbackChunkSize
		if end > len(itemIDs) {
			end = len(itemIDs)
		}
		chunk := itemIDs[start:end]
		chunkJSON, err := json.Marshal(chunk)
		if err != nil {
			d.finalizePartialRollbackArtifacts(ctx, candidateHashSet, attIDSet, derivedPathSet, affectedThreadSet, deletedViews, &result)
			return result, err
		}
		chunkArg := string(chunkJSON)

		var chunkHashes, chunkAttIDs, chunkDerived, chunkThreads []string
		var chunkViews []ViewAttachmentInfo
		var chunkDeleted int
		if err := d.withWriteLock(ctx, func(tx *sql.Tx) error {
			var curStatus string
			if err := tx.QueryRowContext(ctx, `SELECT status FROM import_batches WHERE id = ?`, result.BatchID).Scan(&curStatus); err != nil {
				if errors.Is(err, sql.ErrNoRows) {
					return ErrNotFound
				}
				return err
			}
			if curStatus == "running" {
				return fmt.Errorf("%w: cannot rollback a running import batch", ErrConflict)
			}

			const inChunk = `(SELECT value FROM json_each(?1))`
			tidsRows, err := tx.QueryContext(ctx, `SELECT DISTINCT thread_id FROM items WHERE id IN `+inChunk+` AND thread_id IS NOT NULL`, chunkArg)
			if err != nil {
				return err
			}
			for tidsRows.Next() {
				var tid string
				if err := tidsRows.Scan(&tid); err != nil {
					tidsRows.Close()
					return err
				}
				if tid != "" {
					chunkThreads = append(chunkThreads, tid)
				}
			}
			tidsRows.Close()
			if err := tidsRows.Err(); err != nil {
				return err
			}

			arows, err := tx.QueryContext(ctx, `
				SELECT a.id,
				       CASE WHEN a.storage_mode != 'linked' THEN a.blob_hash ELSE '' END,
				       a.thumb_path,
				       a.sprite_path
				FROM attachments a
				WHERE a.item_id IN `+inChunk+`
				UNION ALL
				SELECT '', l.image_blob_hash, '', '' FROM link_embeds l
				WHERE l.item_id IN `+inChunk+` AND l.image_blob_hash != ''
				UNION ALL
				SELECT '', l.favicon_hash, '', '' FROM link_embeds l
				WHERE l.item_id IN `+inChunk+` AND l.favicon_hash != ''
				UNION ALL
				SELECT '', m.blob_hash, '', '' FROM link_embed_media m
				JOIN link_embeds l ON l.id = m.link_id
				WHERE l.item_id IN `+inChunk+` AND m.blob_hash != ''`,
				chunkArg,
			)
			if err != nil {
				return err
			}
			for arows.Next() {
				var attID, hash, thumb, sprite string
				if err := arows.Scan(&attID, &hash, &thumb, &sprite); err != nil {
					arows.Close()
					return err
				}
				if attID != "" {
					chunkAttIDs = append(chunkAttIDs, attID)
				}
				if hash != "" {
					chunkHashes = append(chunkHashes, hash)
				}
				if thumb != "" {
					chunkDerived = append(chunkDerived, thumb)
				}
				if sprite != "" {
					chunkDerived = append(chunkDerived, sprite)
				}
			}
			arows.Close()
			if err := arows.Err(); err != nil {
				return err
			}

			chunkViews, err = listViewsQ(ctx, tx, "a.item_id IN "+inChunk, chunkArg)
			if err != nil {
				return err
			}

			// Detach threads first so deleting a starter item never cascades non-batch replies.
			if _, err := tx.ExecContext(ctx, `UPDATE threads SET parent_item_id = NULL WHERE parent_item_id IN `+inChunk, chunkArg); err != nil {
				return err
			}

			nowStr := formatSortableTime(time.Now().UTC())
			evRes, err := tx.ExecContext(ctx, `
				INSERT INTO events (seq, type, channel_id, thread_id, item_id, actor_id, payload_json, created_at)
				SELECT CAST((SELECT value FROM meta WHERE key = 'seq') AS INTEGER) + ROW_NUMBER() OVER (ORDER BY i.seq, i.id),
				       'item.deleted', i.channel_id, i.thread_id, i.id, ?2,
				       json_object('item_id', i.id, 'channel_id', i.channel_id), ?3
				FROM items i
				WHERE i.id IN `+inChunk+` AND i.deleted_at IS NULL`,
				chunkArg, actorID, nowStr,
			)
			if err != nil {
				return err
			}
			if tombstones, err := evRes.RowsAffected(); err == nil && tombstones > 0 {
				if _, err := tx.ExecContext(ctx, `UPDATE meta SET value = CAST(CAST(value AS INTEGER) + ? AS TEXT) WHERE key = 'seq'`, tombstones); err != nil {
					return err
				}
			}

			for _, stmt := range []string{
				`DELETE FROM events WHERE item_id IN ` + inChunk + ` AND type != 'item.deleted'`,
				`DELETE FROM items_fts WHERE item_id IN ` + inChunk,
				`DELETE FROM file_index WHERE item_id IN ` + inChunk,
				`DELETE FROM item_urls WHERE item_id IN ` + inChunk,
				`DELETE FROM offline_pins WHERE (target_kind = 'item' AND target_id IN ` + inChunk + `) OR (target_kind = 'attachment' AND target_id IN (SELECT id FROM attachments WHERE item_id IN ` + inChunk + `))`,
				`DELETE FROM watched_files WHERE item_id IN ` + inChunk,
				`DELETE FROM link_embed_media WHERE link_id IN (SELECT id FROM link_embeds WHERE item_id IN ` + inChunk + `)`,
				`DELETE FROM link_embeds WHERE item_id IN ` + inChunk,
			} {
				if _, err := tx.ExecContext(ctx, stmt, chunkArg); err != nil {
					return err
				}
			}

			delRes, err := tx.ExecContext(ctx, `DELETE FROM items WHERE id IN `+inChunk, chunkArg)
			if err != nil {
				return err
			}
			if n, err := delRes.RowsAffected(); err == nil {
				chunkDeleted = int(n)
			}

			if _, err := tx.ExecContext(ctx, `
				DELETE FROM import_records
				WHERE batch_id = ?2 AND entity_kind = 'item' AND wzyrm_id IN `+inChunk,
				chunkArg, result.BatchID,
			); err != nil {
				return err
			}
			return nil
		}); err != nil {
			d.finalizePartialRollbackArtifacts(ctx, candidateHashSet, attIDSet, derivedPathSet, affectedThreadSet, deletedViews, &result)
			return result, err
		}

		// Only update in-memory state and caches after the chunk transaction commits.
		result.DeletedItems += chunkDeleted
		deletedViews = append(deletedViews, chunkViews...)
		for _, id := range chunkAttIDs {
			attIDSet[id] = struct{}{}
		}
		for _, h := range chunkHashes {
			candidateHashSet[h] = struct{}{}
		}
		for _, p := range chunkDerived {
			derivedPathSet[p] = struct{}{}
		}
		for _, tid := range chunkThreads {
			affectedThreadSet[tid] = struct{}{}
		}
		d.writeMu.Lock()
		for _, id := range chunk {
			delete(d.ftsRows, id)
		}
		d.writeMu.Unlock()
	}

	err = d.withWriteLock(ctx, func(tx *sql.Tx) error {
		var curStatus string
		if err := tx.QueryRowContext(ctx, `SELECT status FROM import_batches WHERE id = ?`, result.BatchID).Scan(&curStatus); err != nil {
			if errors.Is(err, sql.ErrNoRows) {
				return ErrNotFound
			}
			return err
		}
		if curStatus == "running" {
			return fmt.Errorf("%w: cannot rollback a running import batch", ErrConflict)
		}

		// Evaluate orphan blobs once all batch chunks are gone so blobs shared across chunks are caught.
		orphans, err := collectOrphanBlobsTx(ctx, tx, candidateHashSet)
		if err != nil {
			return err
		}
		result.OrphanBlobHashes = orphans

		// Delete batch-created threads only when completely empty of remaining items.
		trows, err := tx.QueryContext(ctx, `
			SELECT t.id, t.channel_id
			FROM import_records r
			JOIN threads t ON t.id = r.wzyrm_id
			WHERE r.batch_id = ? AND r.entity_kind = 'thread' AND r.created_new = 1
			ORDER BY t.id`, result.BatchID)
		if err != nil {
			return err
		}
		type threadRef struct {
			id        string
			channelID string
		}
		var candidateThreads []threadRef
		for trows.Next() {
			var tr threadRef
			if err := trows.Scan(&tr.id, &tr.channelID); err != nil {
				trows.Close()
				return err
			}
			candidateThreads = append(candidateThreads, tr)
		}
		trows.Close()
		if err := trows.Err(); err != nil {
			return err
		}
		now := time.Now().UTC()
		nowStr := formatSortableTime(now)
		for _, tr := range candidateThreads {
			var hasItems bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM items WHERE thread_id = ?)`, tr.id).Scan(&hasItems); err != nil {
				return err
			}
			if hasItems {
				// If every remaining item in this thread belongs to other import batches,
				// transfer created_new ownership so rolling back those batches later cleans it up.
				var hasNonImport bool
				if err := tx.QueryRowContext(ctx, `
					SELECT EXISTS(
						SELECT 1 FROM items i
						WHERE i.thread_id = ?1
						  AND NOT EXISTS (
							SELECT 1 FROM import_records ir
							WHERE ir.entity_kind = 'item' AND ir.wzyrm_id = i.id AND ir.batch_id != ?2
						  )
					)`, tr.id, result.BatchID,
				).Scan(&hasNonImport); err != nil {
					return err
				}
				if !hasNonImport {
					var nextBatchID string
					if err := tx.QueryRowContext(ctx, `
						SELECT ir.batch_id
						FROM items i
						JOIN import_records ir ON ir.entity_kind = 'item' AND ir.wzyrm_id = i.id
						WHERE i.thread_id = ?1 AND ir.batch_id != ?2
						ORDER BY ir.created_at ASC, ir.batch_id ASC
						LIMIT 1`, tr.id, result.BatchID,
					).Scan(&nextBatchID); err == nil && nextBatchID != "" {
						if _, err := tx.ExecContext(ctx, `
							UPDATE import_records
							SET batch_id = ?1
							WHERE batch_id = ?2 AND entity_kind = 'thread' AND wzyrm_id = ?3 AND created_new = 1`,
							nextBatchID, result.BatchID, tr.id,
						); err != nil {
							return err
						}
					}
				}
				continue
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM threads WHERE id = ?`, tr.id); err != nil {
				return err
			}
			tid := tr.id
			ev := &model.Event{
				Type:      "thread.deleted",
				ChannelID: tr.channelID,
				ThreadID:  &tid,
				ActorID:   actorID,
				Timestamp: now,
				Payload:   map[string]string{"id": tr.id, "channel_id": tr.channelID},
			}
			if err := d.appendEventTx(ctx, tx, ev); err != nil {
				return err
			}
			result.RemovedThreadIDs = append(result.RemovedThreadIDs, tr.id)
		}

		// Recompute last_activity_at for preserved threads that lost imported items.
		if err := recomputeThreadActivityTx(ctx, tx, affectedThreadSet); err != nil {
			return err
		}

		// Delete batch-created channels only when zero items and zero threads remain inside them.
		crows, err := tx.QueryContext(ctx, `
			SELECT c.id, c.slug, c.name
			FROM import_records r
			JOIN channels c ON c.id = r.wzyrm_id
			WHERE r.batch_id = ? AND r.entity_kind = 'channel' AND r.created_new = 1
			ORDER BY c.id`, result.BatchID)
		if err != nil {
			return err
		}
		var candidateChannels []PreservedChannel
		for crows.Next() {
			var ch PreservedChannel
			if err := crows.Scan(&ch.ID, &ch.Slug, &ch.Name); err != nil {
				crows.Close()
				return err
			}
			candidateChannels = append(candidateChannels, ch)
		}
		crows.Close()
		if err := crows.Err(); err != nil {
			return err
		}
		for _, ch := range candidateChannels {
			if ch.Slug == "_" {
				result.PreservedChannels = append(result.PreservedChannels, ch)
				continue
			}
			var nonEmpty bool
			if err := tx.QueryRowContext(ctx, `
				SELECT EXISTS(SELECT 1 FROM items WHERE channel_id = ?1)
				    OR EXISTS(SELECT 1 FROM threads WHERE channel_id = ?1)`, ch.ID,
			).Scan(&nonEmpty); err != nil {
				return err
			}
			if nonEmpty {
				var hasNonImport bool
				if err := tx.QueryRowContext(ctx, `
					SELECT EXISTS(
						SELECT 1 FROM items i
						WHERE i.channel_id = ?1
						  AND NOT EXISTS (
							SELECT 1 FROM import_records ir
							WHERE ir.entity_kind = 'item' AND ir.wzyrm_id = i.id AND ir.batch_id != ?2
						  )
					) OR EXISTS(
						SELECT 1 FROM threads t
						WHERE t.channel_id = ?1
						  AND NOT EXISTS (
							SELECT 1 FROM import_records ir
							WHERE ir.entity_kind = 'thread' AND ir.created_new = 1 AND ir.wzyrm_id = t.id AND ir.batch_id != ?2
						  )
					)`, ch.ID, result.BatchID,
				).Scan(&hasNonImport); err != nil {
					return err
				}
				if !hasNonImport {
					var nextBatchID string
					if err := tx.QueryRowContext(ctx, `
						SELECT batch_id FROM (
							SELECT ir.batch_id, ir.created_at
							FROM items i
							JOIN import_records ir ON ir.entity_kind = 'item' AND ir.wzyrm_id = i.id
							WHERE i.channel_id = ?1 AND ir.batch_id != ?2
							UNION ALL
							SELECT ir.batch_id, ir.created_at
							FROM threads t
							JOIN import_records ir ON ir.entity_kind = 'thread' AND ir.created_new = 1 AND ir.wzyrm_id = t.id
							WHERE t.channel_id = ?1 AND ir.batch_id != ?2
						)
						ORDER BY created_at ASC, batch_id ASC
						LIMIT 1`, ch.ID, result.BatchID,
					).Scan(&nextBatchID); err == nil && nextBatchID != "" {
						if _, err := tx.ExecContext(ctx, `
							UPDATE import_records
							SET batch_id = ?1
							WHERE batch_id = ?2 AND entity_kind = 'channel' AND wzyrm_id = ?3 AND created_new = 1`,
							nextBatchID, result.BatchID, ch.ID,
						); err != nil {
							return err
						}
					}
				}
				result.PreservedChannels = append(result.PreservedChannels, ch)
				continue
			}
			if _, err := tx.ExecContext(ctx, `
				UPDATE api_tokens SET scopes_json = (
					SELECT json_group_array(value) FROM json_each(scopes_json)
					WHERE value NOT IN (?1, ?2, ?3)
				) WHERE EXISTS (SELECT 1 FROM json_each(scopes_json) WHERE value IN (?1, ?2, ?3))`,
				"items:write:"+ch.Slug, "items:read:"+ch.Slug, "channels:read:"+ch.Slug); err != nil {
				return err
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM channels WHERE id = ?`, ch.ID); err != nil {
				return err
			}
			ev := &model.Event{
				Type:      "channel.deleted",
				ChannelID: ch.ID,
				ActorID:   actorID,
				Timestamp: now,
				Payload:   map[string]string{"id": ch.ID, "slug": ch.Slug},
			}
			if err := d.appendEventTx(ctx, tx, ev); err != nil {
				return err
			}
			result.RemovedChannelIDs = append(result.RemovedChannelIDs, ch.ID)
		}

		// Delete batch-created categories only when zero channels remain in them.
		catRows, err := tx.QueryContext(ctx, `
			SELECT r.wzyrm_id
			FROM import_records r
			JOIN categories c ON c.id = r.wzyrm_id
			WHERE r.batch_id = ? AND r.entity_kind = 'category' AND r.created_new = 1
			ORDER BY r.wzyrm_id`, result.BatchID)
		if err != nil {
			return err
		}
		var candidateCategories []string
		for catRows.Next() {
			var cid string
			if err := catRows.Scan(&cid); err != nil {
				catRows.Close()
				return err
			}
			candidateCategories = append(candidateCategories, cid)
		}
		catRows.Close()
		if err := catRows.Err(); err != nil {
			return err
		}
		for _, cid := range candidateCategories {
			var hasChannels bool
			if err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM channels WHERE category_id = ?)`, cid).Scan(&hasChannels); err != nil {
				return err
			}
			if hasChannels {
				var hasNonImport bool
				if err := tx.QueryRowContext(ctx, `
					SELECT EXISTS(
						SELECT 1 FROM channels c
						WHERE c.category_id = ?1
						  AND NOT EXISTS (
							SELECT 1 FROM import_records ir
							WHERE ir.entity_kind = 'channel' AND ir.created_new = 1 AND ir.wzyrm_id = c.id AND ir.batch_id != ?2
						  )
					)`, cid, result.BatchID,
				).Scan(&hasNonImport); err != nil {
					return err
				}
				if !hasNonImport {
					var nextBatchID string
					if err := tx.QueryRowContext(ctx, `
						SELECT ir.batch_id
						FROM channels c
						JOIN import_records ir ON ir.entity_kind = 'channel' AND ir.created_new = 1 AND ir.wzyrm_id = c.id
						WHERE c.category_id = ?1 AND ir.batch_id != ?2
						ORDER BY ir.created_at ASC, ir.batch_id ASC
						LIMIT 1`, cid, result.BatchID,
					).Scan(&nextBatchID); err == nil && nextBatchID != "" {
						if _, err := tx.ExecContext(ctx, `
							UPDATE import_records
							SET batch_id = ?1
							WHERE batch_id = ?2 AND entity_kind = 'category' AND wzyrm_id = ?3 AND created_new = 1`,
							nextBatchID, result.BatchID, cid,
						); err != nil {
							return err
						}
					}
				}
				continue
			}
			if _, err := tx.ExecContext(ctx, `DELETE FROM categories WHERE id = ?`, cid); err != nil {
				return err
			}
			result.RemovedCategoryIDs = append(result.RemovedCategoryIDs, cid)
		}

		if _, err := tx.ExecContext(ctx, pruneOfflinePins); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `DELETE FROM import_records WHERE batch_id = ?`, result.BatchID); err != nil {
			return err
		}
		if _, err := tx.ExecContext(ctx, `
			UPDATE import_batches
			SET status = 'rolled_back',
			    rolled_back_at = COALESCE(rolled_back_at, ?),
			    updated_at = ?
			WHERE id = ?`, nowStr, nowStr, result.BatchID); err != nil {
			return err
		}
		_ = tx.QueryRowContext(ctx, `SELECT CAST(value AS INTEGER) FROM meta WHERE key = 'seq'`).Scan(&result.LastSeq)
		return nil
	})
	if err != nil {
		d.finalizePartialRollbackArtifacts(ctx, candidateHashSet, attIDSet, derivedPathSet, affectedThreadSet, deletedViews, &result)
		return result, err
	}

	populateRollbackMediaSets(attIDSet, derivedPathSet, deletedViews, &result)
	return result, nil
}
