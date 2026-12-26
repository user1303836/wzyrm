package importer

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/user1303836/wzyrm/internal/db"
	"github.com/user1303836/wzyrm/internal/events"
	"github.com/user1303836/wzyrm/internal/media"
	"github.com/user1303836/wzyrm/internal/model"
	"github.com/user1303836/wzyrm/internal/storage"
	"github.com/user1303836/wzyrm/internal/unfurl"
	"github.com/user1303836/wzyrm/internal/xdl"
)

var (
	ErrSessionRequired = errors.New("active import session required")
	ErrBatchRunning    = errors.New("import batch is currently running")
	ErrBatchNotActive  = errors.New("import batch is not active")
	ErrInvalidState    = errors.New("invalid import batch state transition")
)

type BatchScope struct {
	GuildID        string   `json:"guild_id,omitempty"`
	GuildIDs       []string `json:"guild_ids"`
	ChannelIDs     []string `json:"channel_ids"`
	ThreadIDs      []string `json:"thread_ids"`
	DMIDs          []string `json:"dm_ids"`
	DMChannelIDs   []string `json:"dm_channel_ids,omitempty"`
	IncludeThreads bool     `json:"include_threads"`
}

func dedupeStrings(in []string) []string {
	if len(in) == 0 {
		return []string{}
	}
	seen := make(map[string]struct{}, len(in))
	out := make([]string, 0, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if s == "" {
			continue
		}
		if _, dup := seen[s]; dup {
			continue
		}
		seen[s] = struct{}{}
		out = append(out, s)
	}
	return out
}

func (s *BatchScope) Normalize() {
	guilds := make([]string, 0, len(s.GuildIDs)+1)
	if g := strings.TrimSpace(s.GuildID); g != "" {
		guilds = append(guilds, g)
	}
	guilds = append(guilds, s.GuildIDs...)
	s.GuildIDs = dedupeStrings(guilds)
	if len(s.GuildIDs) == 1 {
		s.GuildID = s.GuildIDs[0]
	} else if len(s.GuildIDs) == 0 {
		s.GuildID = ""
	}
	s.ChannelIDs = dedupeStrings(s.ChannelIDs)
	s.ThreadIDs = dedupeStrings(s.ThreadIDs)
	dms := make([]string, 0, len(s.DMIDs)+len(s.DMChannelIDs))
	dms = append(dms, s.DMIDs...)
	dms = append(dms, s.DMChannelIDs...)
	s.DMIDs = dedupeStrings(dms)
	s.DMChannelIDs = slices.Clone(s.DMIDs)
}

func (s *BatchScope) UnmarshalJSON(data []byte) error {
	type alias BatchScope
	var raw alias
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*s = BatchScope(raw)
	s.Normalize()
	return nil
}

func (s BatchScope) Equal(other BatchScope) bool {
	s.Normalize()
	other.Normalize()
	if s.IncludeThreads != other.IncludeThreads {
		return false
	}
	sameSet := func(a, b []string) bool {
		if len(a) != len(b) {
			return false
		}
		ca := slices.Clone(a)
		cb := slices.Clone(b)
		sort.Strings(ca)
		sort.Strings(cb)
		return slices.Equal(ca, cb)
	}
	return sameSet(s.GuildIDs, other.GuildIDs) &&
		sameSet(s.ChannelIDs, other.ChannelIDs) &&
		sameSet(s.ThreadIDs, other.ThreadIDs) &&
		sameSet(s.DMIDs, other.DMIDs)
}

type ChannelMappingOverride struct {
	SourceChannelID    string `json:"source_channel_id,omitempty"`
	SourceName         string `json:"source_name,omitempty"`
	TargetChannelID    string `json:"target_channel_id,omitempty"`
	TargetChannelSlug  string `json:"target_channel_slug,omitempty"`
	TargetChannelName  string `json:"target_channel_name,omitempty"`
	TargetCategoryID   string `json:"target_category_id,omitempty"`
	TargetCategoryName string `json:"target_category_name,omitempty"`
	CreateNew          bool   `json:"create_new,omitempty"`
}

func (o *ChannelMappingOverride) UnmarshalJSON(data []byte) error {
	trimmed := strings.TrimSpace(string(data))
	if len(trimmed) > 0 && trimmed[0] == '"' {
		var s string
		if err := json.Unmarshal(data, &s); err != nil {
			return err
		}
		o.TargetChannelID = strings.TrimSpace(s)
		return nil
	}
	type alias ChannelMappingOverride
	var raw alias
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*o = ChannelMappingOverride(raw)
	return nil
}

func (o ChannelMappingOverride) MarshalJSON() ([]byte, error) {
	if o.TargetChannelID != "" && o.SourceChannelID == "" && o.SourceName == "" &&
		o.TargetChannelSlug == "" && o.TargetChannelName == "" &&
		o.TargetCategoryID == "" && o.TargetCategoryName == "" && !o.CreateNew {
		return json.Marshal(o.TargetChannelID)
	}
	type alias ChannelMappingOverride
	return json.Marshal(alias(o))
}

type BatchMapping struct {
	Strategy           string                            `json:"strategy"`
	Mode               string                            `json:"mode,omitempty"`
	TargetChannelID    string                            `json:"target_channel_id,omitempty"`
	TargetChannelSlug  string                            `json:"target_channel_slug,omitempty"`
	TargetCategoryID   string                            `json:"target_category_id,omitempty"`
	TargetCategoryName string                            `json:"target_category_name,omitempty"`
	DMCategoryName     string                            `json:"dm_category_name,omitempty"`
	ChannelOverrides   map[string]ChannelMappingOverride `json:"channel_overrides,omitempty"`
	CategoryOverrides  map[string]string                 `json:"category_overrides,omitempty"`
}

func (m *BatchMapping) Normalize() {
	strat := strings.ToLower(strings.TrimSpace(m.Strategy))
	if strat == "" {
		strat = strings.ToLower(strings.TrimSpace(m.Mode))
	}
	switch strat {
	case "single", "custom", "mirror":
	default:
		strat = "mirror"
	}
	m.Strategy = strat
	m.Mode = strat
	if strings.TrimSpace(m.DMCategoryName) == "" {
		m.DMCategoryName = "Discord DMs"
	}
	if m.ChannelOverrides == nil {
		m.ChannelOverrides = map[string]ChannelMappingOverride{}
	}
}

func (m *BatchMapping) UnmarshalJSON(data []byte) error {
	type alias BatchMapping
	var raw alias
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*m = BatchMapping(raw)
	m.Normalize()
	return nil
}

type BatchFilters struct {
	AfterTS     string   `json:"after_ts,omitempty"`
	BeforeTS    string   `json:"before_ts,omitempty"`
	Has         []string `json:"has"`
	HasMatch    string   `json:"has_match,omitempty"`
	Pinned      *bool    `json:"pinned,omitempty"`
	AuthorIDs   []string `json:"author_ids"`
	MentionIDs  []string `json:"mention_ids"`
	ExcludeBots bool     `json:"exclude_bots,omitempty"`
	Keyword     string   `json:"keyword,omitempty"`
	Query       string   `json:"query,omitempty"`
	Domains     []string `json:"domains"`
}

func (f *BatchFilters) Normalize() {
	f.AfterTS = strings.TrimSpace(f.AfterTS)
	f.BeforeTS = strings.TrimSpace(f.BeforeTS)
	f.Has = dedupeStrings(f.Has)
	if strings.EqualFold(strings.TrimSpace(f.HasMatch), HasMatchAll) {
		f.HasMatch = HasMatchAll
	} else {
		f.HasMatch = HasMatchAny
	}
	f.AuthorIDs = dedupeStrings(f.AuthorIDs)
	f.MentionIDs = dedupeStrings(f.MentionIDs)
	kw := strings.TrimSpace(f.Keyword)
	if kw == "" {
		kw = strings.TrimSpace(f.Query)
	}
	f.Keyword = kw
	f.Query = kw
	normDoms := make([]string, 0, len(f.Domains))
	for _, d := range f.Domains {
		if nd := NormalizeDomain(d); nd != "" {
			normDoms = append(normDoms, nd)
		}
	}
	f.Domains = dedupeStrings(normDoms)
}

func (f *BatchFilters) UnmarshalJSON(data []byte) error {
	type alias BatchFilters
	var raw alias
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	*f = BatchFilters(raw)
	f.Normalize()
	return nil
}

func (f BatchFilters) ToFilterSpec() FilterSpec {
	f.Normalize()
	pinned := f.Pinned
	hasOut := make([]string, 0, len(f.Has))
	hasPinnedToken := false
	for _, h := range f.Has {
		if strings.EqualFold(h, "pinned") {
			hasPinnedToken = true
			continue
		}
		hasOut = append(hasOut, h)
	}
	if hasPinnedToken && pinned == nil {
		v := true
		pinned = &v
	}
	return FilterSpec{
		AfterTS:     f.AfterTS,
		BeforeTS:    f.BeforeTS,
		Has:         hasOut,
		HasMatch:    f.HasMatch,
		Pinned:      pinned,
		AuthorIDs:   slices.Clone(f.AuthorIDs),
		MentionIDs:  slices.Clone(f.MentionIDs),
		ExcludeBots: f.ExcludeBots,
		Keyword:     f.Keyword,
		Domains:     slices.Clone(f.Domains),
	}
}

func (f BatchFilters) Equal(other BatchFilters) bool {
	a := f.ToFilterSpec()
	b := other.ToFilterSpec()
	if a.AfterTS != b.AfterTS || a.BeforeTS != b.BeforeTS || a.HasMatch != b.HasMatch ||
		a.ExcludeBots != b.ExcludeBots || a.Keyword != b.Keyword {
		return false
	}
	if (a.Pinned == nil) != (b.Pinned == nil) {
		return false
	}
	if a.Pinned != nil && *a.Pinned != *b.Pinned {
		return false
	}
	sameSet := func(x, y []string) bool {
		if len(x) != len(y) {
			return false
		}
		cx := slices.Clone(x)
		cy := slices.Clone(y)
		sort.Strings(cx)
		sort.Strings(cy)
		return slices.Equal(cx, cy)
	}
	return sameSet(a.Has, b.Has) && sameSet(a.AuthorIDs, b.AuthorIDs) &&
		sameSet(a.MentionIDs, b.MentionIDs) && sameSet(a.Domains, b.Domains)
}

type BatchOptions struct {
	PreserveTimestamps  bool
	PreserveThreads     bool
	DownloadAttachments bool
	IncludeAuthorNames  bool
	IncludeReplyContext bool
	SkipDuplicates      bool
	ExhaustiveScan      bool
	MaxAttachmentMB     int
	UnfurlLinks         bool
	DownloadLinkedMedia bool
	ApplyRoutingRules   bool
	BatchTag            string
}

func DefaultBatchOptions() BatchOptions {
	return BatchOptions{
		PreserveTimestamps:  true,
		PreserveThreads:     true,
		DownloadAttachments: true,
		IncludeAuthorNames:  true,
		IncludeReplyContext: true,
		SkipDuplicates:      true,
	}
}

type batchOptionsWire struct {
	PreserveTimestamps  *bool  `json:"preserve_timestamps"`
	PreserveThreads     *bool  `json:"preserve_threads"`
	KeepThreads         *bool  `json:"keep_threads"`
	DownloadAttachments *bool  `json:"download_attachments"`
	IncludeAuthorNames  *bool  `json:"include_author_names"`
	IncludeAuthors      *bool  `json:"include_authors"`
	IncludeReplyContext *bool  `json:"include_reply_context"`
	IncludeReplies      *bool  `json:"include_replies"`
	SkipDuplicates      *bool  `json:"skip_duplicates"`
	ExhaustiveScan      *bool  `json:"exhaustive_scan"`
	MaxAttachmentMB     *int   `json:"max_attachment_mb"`
	UnfurlLinks         *bool  `json:"unfurl_links"`
	ArchiveLinks        *bool  `json:"archive_links"`
	DownloadLinkedMedia *bool   `json:"download_linked_media"`
	DownloadMediaLinks  *bool   `json:"download_media_links"`
	ApplyRoutingRules   *bool   `json:"apply_routing_rules"`
	BatchTag            *string `json:"batch_tag"`
}

func applyBatchOptionsPatch(base BatchOptions, data []byte) (BatchOptions, error) {
	trimmed := strings.TrimSpace(string(data))
	if trimmed == "" || trimmed == "null" || trimmed == "{}" {
		return base, nil
	}
	var w batchOptionsWire
	if err := json.Unmarshal(data, &w); err != nil {
		return base, err
	}
	out := base
	if w.PreserveTimestamps != nil {
		out.PreserveTimestamps = *w.PreserveTimestamps
	}
	if w.PreserveThreads != nil {
		out.PreserveThreads = *w.PreserveThreads
	} else if w.KeepThreads != nil {
		out.PreserveThreads = *w.KeepThreads
	}
	if w.DownloadAttachments != nil {
		out.DownloadAttachments = *w.DownloadAttachments
	}
	if w.IncludeAuthorNames != nil {
		out.IncludeAuthorNames = *w.IncludeAuthorNames
	} else if w.IncludeAuthors != nil {
		out.IncludeAuthorNames = *w.IncludeAuthors
	}
	if w.IncludeReplyContext != nil {
		out.IncludeReplyContext = *w.IncludeReplyContext
	} else if w.IncludeReplies != nil {
		out.IncludeReplyContext = *w.IncludeReplies
	}
	if w.SkipDuplicates != nil {
		out.SkipDuplicates = *w.SkipDuplicates
	}
	if w.ExhaustiveScan != nil {
		out.ExhaustiveScan = *w.ExhaustiveScan
	}
	if w.MaxAttachmentMB != nil && *w.MaxAttachmentMB >= 0 {
		out.MaxAttachmentMB = *w.MaxAttachmentMB
	}
	if w.UnfurlLinks != nil {
		out.UnfurlLinks = *w.UnfurlLinks
	} else if w.ArchiveLinks != nil {
		out.UnfurlLinks = *w.ArchiveLinks
	}
	if w.DownloadLinkedMedia != nil {
		out.DownloadLinkedMedia = *w.DownloadLinkedMedia
	} else if w.DownloadMediaLinks != nil {
		out.DownloadLinkedMedia = *w.DownloadMediaLinks
	}
	if w.ApplyRoutingRules != nil {
		out.ApplyRoutingRules = *w.ApplyRoutingRules
	}
	if w.BatchTag != nil {
		out.BatchTag = strings.TrimSpace(*w.BatchTag)
	}
	return out, nil
}

func (o *BatchOptions) UnmarshalJSON(data []byte) error {
	merged, err := applyBatchOptionsPatch(DefaultBatchOptions(), data)
	if err != nil {
		return err
	}
	*o = merged
	return nil
}

func (o BatchOptions) MarshalJSON() ([]byte, error) {
	return json.Marshal(map[string]any{
		"preserve_timestamps":   o.PreserveTimestamps,
		"preserve_threads":      o.PreserveThreads,
		"keep_threads":          o.PreserveThreads,
		"download_attachments":  o.DownloadAttachments,
		"include_author_names":  o.IncludeAuthorNames,
		"include_authors":       o.IncludeAuthorNames,
		"include_reply_context": o.IncludeReplyContext,
		"include_replies":       o.IncludeReplyContext,
		"skip_duplicates":       o.SkipDuplicates,
		"exhaustive_scan":       o.ExhaustiveScan,
		"max_attachment_mb":     o.MaxAttachmentMB,
		"unfurl_links":          o.UnfurlLinks,
		"archive_links":         o.UnfurlLinks,
		"download_linked_media": o.DownloadLinkedMedia,
		"download_media_links":  o.DownloadLinkedMedia,
		"apply_routing_rules":   o.ApplyRoutingRules,
		"batch_tag":             o.BatchTag,
	})
}

func (o BatchOptions) ToImportOptions() ImportOptions {
	return ImportOptions{
		PreserveTimestamps:  o.PreserveTimestamps,
		PreserveThreads:     o.PreserveThreads,
		DownloadAttachments: o.DownloadAttachments,
		IncludeAuthorNames:  o.IncludeAuthorNames,
		IncludeReplyContext: o.IncludeReplyContext,
		SkipDuplicates:      o.SkipDuplicates,
		ExhaustiveScan:      o.ExhaustiveScan,
		MaxAttachmentMB:     o.MaxAttachmentMB,
		UnfurlLinks:         o.UnfurlLinks,
		DownloadLinkedMedia: o.DownloadLinkedMedia,
		ApplyRoutingRules:   o.ApplyRoutingRules,
		BatchTag:            o.BatchTag,
	}
}

type BatchSourceSummary struct {
	ArchiveID  string                      `json:"archive_id,omitempty"`
	Format     string                      `json:"format,omitempty"`
	GuildNames map[string]string           `json:"guild_names,omitempty"`
	Categories map[string]CategoryInfo     `json:"categories,omitempty"`
	Channels   map[string]ChannelInfo      `json:"channels,omitempty"`
	DMs        map[string]DMChannelSummary `json:"dms,omitempty"`
	Threads    map[string]ThreadInfo       `json:"threads,omitempty"`
}

type BatchStats struct {
	TotalEstimated     *int     `json:"total_estimated,omitempty"`
	TotalIsApproximate bool     `json:"total_is_approximate,omitempty"`
	ScannedMessages    int      `json:"scanned_messages"`
	MatchedMessages    int      `json:"matched_messages"`
	ImportedItems      int      `json:"imported_items"`
	SkippedDuplicates  int      `json:"skipped_duplicates"`
	SkippedExcluded    int      `json:"skipped_excluded"`
	ImportedAtts       int      `json:"imported_attachments"`
	SkippedAtts        int      `json:"skipped_attachments"`
	FailedAtts         int      `json:"failed_attachments"`
	ImportedBytes      int64    `json:"imported_bytes"`
	CreatedCategories  int      `json:"created_categories"`
	CreatedChannels    int      `json:"created_channels"`
	CreatedThreads     int      `json:"created_threads"`
	TargetChannelSlug  string   `json:"target_channel_slug,omitempty"`
	TargetChannelID    string   `json:"target_channel_id,omitempty"`
	CurrentChannelName string   `json:"current_channel_name,omitempty"`
	Phase              string   `json:"phase,omitempty"`
	RateLimitUntil     *string  `json:"rate_limit_until,omitempty"`
	RateLimitReason    string   `json:"rate_limit_reason,omitempty"`
	WarningsCount      int      `json:"warnings_count"`
	Warnings           []string `json:"warnings,omitempty"`
	Errors             []string `json:"errors,omitempty"`
}

type BatchCheckpoint struct {
	Phase             string             `json:"phase,omitempty"`
	StagedCommitted   bool               `json:"staged_committed,omitempty"`
	LastStagedIsThread bool              `json:"last_staged_is_thread,omitempty"`
	LastStagedChannel string             `json:"last_staged_channel,omitempty"`
	LastStagedTS      int64              `json:"last_staged_ts,omitempty"`
	LastStagedMsgID   string             `json:"last_staged_msg_id,omitempty"`
	StreamCursor      string             `json:"stream_cursor,omitempty"`
	SnapshotMaxID     string             `json:"snapshot_max_id,omitempty"`
	StreamDone        bool               `json:"stream_done,omitempty"`
	SkipPreview       bool               `json:"skip_preview,omitempty"`
	PendingReplies    []db.ReplyLinkPair `json:"pending_replies,omitempty"`
}

type BatchView struct {
	ID             string                   `json:"id"`
	Provider       string                   `json:"provider"`
	Mode           string                   `json:"mode"`
	Label          string                   `json:"label"`
	Status         string                   `json:"status"`
	Phase          string                   `json:"phase,omitempty"`
	RateLimitUntil *string                  `json:"rate_limit_until,omitempty"`
	WarningsCount  int                      `json:"warnings_count"`
	NeedsReauth    bool                     `json:"needs_reauth"`
	CanRollback    bool                     `json:"can_rollback"`
	Scope          BatchScope               `json:"scope"`
	Mapping        BatchMapping             `json:"mapping"`
	Filters        BatchFilters             `json:"filters"`
	Options        BatchOptions             `json:"options"`
	Selection      SelectionSpec            `json:"selection"`
	Stats          BatchStats               `json:"stats"`
	Warnings       []string                 `json:"warnings"`
	Error          *string                  `json:"error,omitempty"`
	CreatedAt      time.Time                `json:"created_at"`
	UpdatedAt      time.Time                `json:"updated_at"`
	CompletedAt    *time.Time               `json:"completed_at,omitempty"`
	RolledBackAt   *time.Time               `json:"rolled_back_at,omitempty"`
	Rollback       *db.ImportRollbackResult `json:"rollback,omitempty"`
}

type CreateBatchRequest struct {
	Provider         string       `json:"provider"`
	Mode             string       `json:"mode"`
	SessionID        string       `json:"session_id,omitempty"`
	RefreshSessionID string       `json:"refresh_session_id,omitempty"`
	ArchiveID        string       `json:"archive_id,omitempty"`
	Label            string       `json:"label,omitempty"`
	Scope            BatchScope   `json:"scope"`
	Mapping          BatchMapping `json:"mapping"`
	Filters          BatchFilters `json:"filters"`
	Options          BatchOptions `json:"options"`
}

type UpdateBatchRequest struct {
	Label            *string         `json:"label,omitempty"`
	SessionID        *string         `json:"session_id,omitempty"`
	RefreshSessionID *string         `json:"refresh_session_id,omitempty"`
	Scope            *BatchScope     `json:"scope,omitempty"`
	Mapping          *BatchMapping   `json:"mapping,omitempty"`
	Filters          *BatchFilters   `json:"filters,omitempty"`
	Options          json.RawMessage `json:"options,omitempty"`
}

const (
	MaxSelectionIDs     = 50_000
	MaxSelectionAuthors = 1_000
	MaxSelectionDomains = 1_000
)

type PreviewAttachmentView struct {
	Ref           string `json:"ref"`
	ID            string `json:"id,omitempty"`
	Filename      string `json:"filename"`
	ContentType   string `json:"content_type,omitempty"`
	MimeType      string `json:"mime_type,omitempty"`
	Kind          string `json:"kind"`
	SizeBytes     int64  `json:"size_bytes,omitempty"`
	Width         int    `json:"width,omitempty"`
	Height        int    `json:"height,omitempty"`
	MediaProxyURL string `json:"media_proxy_url"`
	MediaStatus   string `json:"media_status"`
	Expired       bool   `json:"expired"`
	LocalMedia    bool   `json:"local_media"`
	AltText       string `json:"alt_text,omitempty"`
}

type PreviewEmbedView struct {
	Title       string       `json:"title,omitempty"`
	Description string       `json:"description,omitempty"`
	URL         string       `json:"url,omitempty"`
	Domain      string       `json:"domain,omitempty"`
	SiteName    string       `json:"site_name,omitempty"`
	Footer      string       `json:"footer,omitempty"`
	ImageURL    string       `json:"image_url,omitempty"`
	Fields      []EmbedField `json:"fields,omitempty"`
}

type PreviewReactionView struct {
	Emoji string `json:"emoji"`
	Name  string `json:"name,omitempty"`
	Count int    `json:"count"`
}

type PreviewReplyView struct {
	MessageID  string `json:"message_id,omitempty"`
	AuthorName string `json:"author_name,omitempty"`
	Excerpt    string `json:"excerpt,omitempty"`
}

type PreviewStickerView struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	FormatType int    `json:"format_type,omitempty"`
	URL        string `json:"url,omitempty"`
}

type PreviewMessageView struct {
	ID              string                  `json:"id"`
	ChannelID       string                  `json:"channel_id"`
	ChannelName     string                  `json:"channel_name,omitempty"`
	GuildID         string                  `json:"guild_id,omitempty"`
	GuildName       string                  `json:"guild_name,omitempty"`
	ThreadID        *string                 `json:"thread_id,omitempty"`
	ThreadName      *string                 `json:"thread_name,omitempty"`
	AuthorID        string                  `json:"author_id"`
	AuthorName      string                  `json:"author_name"`
	AuthorUsername  string                  `json:"author_username,omitempty"`
	AuthorIsBot     bool                    `json:"author_is_bot,omitempty"`
	Timestamp       time.Time               `json:"timestamp"`
	Content         string                  `json:"content"`
	Excerpt         string                  `json:"excerpt,omitempty"`
	Pinned          bool                    `json:"pinned,omitempty"`
	JumpURL         string                  `json:"jump_url,omitempty"`
	ReplyTo         *PreviewReplyView       `json:"reply_to,omitempty"`
	Attachments     []PreviewAttachmentView `json:"attachments,omitempty"`
	Embeds          []PreviewEmbedView      `json:"embeds,omitempty"`
	Stickers        []PreviewStickerView    `json:"stickers,omitempty"`
	Domains         []string                `json:"domains,omitempty"`
	Reactions       []PreviewReactionView   `json:"reactions,omitempty"`
	Poll            *NormalizedPoll         `json:"poll,omitempty"`
	AlreadyImported bool                    `json:"already_imported,omitempty"`
}

type PreviewPageResponse struct {
	Items                 []PreviewMessageView `json:"items"`
	NextCursor            *string              `json:"next_cursor,omitempty"`
	HasMore               bool                 `json:"has_more"`
	TotalResults          *int                 `json:"total_results,omitempty"`
	TotalIsApproximate    bool                 `json:"total_is_approximate"`
	ScannedCount          int                  `json:"scanned_count"`
	MatchedCount          int                  `json:"matched_count"`
	PartialScan           bool                 `json:"partial_scan"`
	SnapshotMaxID         string               `json:"snapshot_max_id,omitempty"`
	IndexingRetryAfterMS  int64                `json:"indexing_retry_after_ms,omitempty"`
	RateLimitRetryAfterMS int64                `json:"rate_limit_retry_after_ms,omitempty"`
	QueryEngine           string               `json:"query_engine"`
}

type ManagerConfig struct {
	DataDir    string
	DB         *db.DB
	Store      *storage.Manager
	Bus        *events.Bus
	Media      *media.Processor
	Unfurl     *unfurl.Worker
	XDL        *xdl.Worker
	SessionTTL time.Duration
}

type boundSessions struct {
	sessionID        string
	refreshSessionID string
}

type activeRun struct {
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}

	mu              sync.Mutex
	pauseRequested  bool
	cancelRequested bool
	liveStatus      string
	livePhase       string
	rateLimitUntil  *string
	rateLimitReason string
	lastEmit        time.Time
}

type stagingHandleEntry struct {
	db       *StagingDB
	lastUsed time.Time
}

type Manager struct {
	dataDir string
	db      *db.DB
	store   *storage.Manager
	bus     *events.Bus
	media   *media.Processor
	unfurl  *unfurl.Worker
	xdl     *xdl.Worker

	Sessions *SessionStore
	Archives *ArchiveStore

	rootCtx    context.Context
	rootCancel context.CancelFunc
	wg         sync.WaitGroup

	mu             sync.Mutex
	shuttingDown   bool
	providers      map[string]SourceProvider
	batchSessions  map[string]boundSessions
	runs           map[string]*activeRun
	rollingBack    map[string]bool
	previewing     map[string]int
	stagingHandles map[string]*stagingHandleEntry
	diskReserve    int64
	diskFreeFn     func(string) (int64, bool)
}

func NewManager(cfg ManagerConfig) *Manager {
	rootCtx, rootCancel := context.WithCancel(context.Background())
	m := &Manager{
		dataDir:        cfg.DataDir,
		db:             cfg.DB,
		store:          cfg.Store,
		bus:            cfg.Bus,
		media:          cfg.Media,
		unfurl:         cfg.Unfurl,
		xdl:            cfg.XDL,
		Sessions:       NewSessionStore(cfg.SessionTTL),
		Archives:       NewArchiveStore(cfg.DataDir),
		rootCtx:        rootCtx,
		rootCancel:     rootCancel,
		providers:      make(map[string]SourceProvider),
		batchSessions:  make(map[string]boundSessions),
		runs:           make(map[string]*activeRun),
		rollingBack:    make(map[string]bool),
		previewing:     make(map[string]int),
		stagingHandles: make(map[string]*stagingHandleEntry),
		diskReserve:    DefaultDiskFreeReserveBytes,
		diskFreeFn:     storage.DiskFreeBytes,
	}
	return m
}

func (m *Manager) SetXDownloader(w *xdl.Worker) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.xdl = w
}

func (m *Manager) SetDiskSpaceGuard(reserve int64, freeFn func(string) (int64, bool)) {
	m.mu.Lock()
	m.diskReserve = reserve
	if freeFn != nil {
		m.diskFreeFn = freeFn
	} else {
		m.diskFreeFn = storage.DiskFreeBytes
	}
	m.mu.Unlock()
	m.Archives.SetDiskSpaceGuard(reserve, freeFn)
}

func (m *Manager) RegisterProvider(p SourceProvider) {
	if p == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.providers[p.ID()] = p
}

func (m *Manager) Provider(id string) (SourceProvider, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	p, ok := m.providers[strings.TrimSpace(id)]
	return p, ok
}

func (m *Manager) Capabilities() []ProviderCapability {
	m.mu.Lock()
	defer m.mu.Unlock()
	out := make([]ProviderCapability, 0, len(m.providers))
	for _, p := range m.providers {
		out = append(out, p.Capabilities())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

func (m *Manager) Startup(ctx context.Context) error {
	if _, err := m.db.MarkInterruptedImportBatchesPaused(ctx); err != nil {
		return err
	}
	keepBatches := make(map[string]bool)
	keepArchives := make(map[string]bool)
	if batches, err := m.db.ListImportBatches(ctx, 500); err == nil {
		for _, b := range batches {
			switch b.Status {
			case "draft", "staging", "running", "paused":
				keepBatches[b.ID] = true
				var src BatchSourceSummary
				if json.Unmarshal([]byte(b.SourceSummaryJSON), &src) == nil && src.ArchiveID != "" {
					keepArchives[src.ArchiveID] = true
				}
			}
		}
	}
	_ = CleanupStaleImportTemp(m.dataDir, 7*24*time.Hour, keepBatches, keepArchives)
	m.Sessions.StartSweeper(m.rootCtx)
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		ticker := time.NewTicker(time.Minute)
		defer ticker.Stop()
		for {
			select {
			case <-m.rootCtx.Done():
				return
			case <-ticker.C:
				m.SweepIdleStaging(5 * time.Minute)
			}
		}
	}()
	return nil
}

func (m *Manager) WithShutdownContext(ctx context.Context) (context.Context, context.CancelFunc) {
	derived, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(m.rootCtx, cancel)
	return derived, func() {
		stop()
		cancel()
	}
}

func (m *Manager) enterInflight() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.shuttingDown {
		return false
	}
	m.wg.Add(1)
	return true
}

func (m *Manager) Shutdown(ctx context.Context) {
	m.mu.Lock()
	m.shuttingDown = true
	runs := make([]*activeRun, 0, len(m.runs))
	for _, r := range m.runs {
		r.mu.Lock()
		r.pauseRequested = true
		r.mu.Unlock()
		r.cancel()
		runs = append(runs, r)
	}
	m.mu.Unlock()

	m.rootCancel()

	done := make(chan struct{})
	go func() {
		for _, r := range runs {
			<-r.done
		}
		m.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
	case <-ctx.Done():
	}

	m.mu.Lock()
	for id, entry := range m.stagingHandles {
		_ = entry.db.Close()
		delete(m.stagingHandles, id)
	}
	m.mu.Unlock()

	m.Sessions.WipeAll()
}

func (m *Manager) openStaging(batchID string) (*StagingDB, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if entry, ok := m.stagingHandles[batchID]; ok {
		entry.lastUsed = time.Now()
		return entry.db, nil
	}
	st, err := OpenStagingDB(m.dataDir, batchID)
	if err != nil {
		return nil, err
	}
	m.stagingHandles[batchID] = &stagingHandleEntry{db: st, lastUsed: time.Now()}
	return st, nil
}

// closeStaging closes the SQLite handle without removing the staging file on disk
// (used on pause/failure and idle preview eviction).
func (m *Manager) closeStaging(batchID string) {
	m.mu.Lock()
	entry, ok := m.stagingHandles[batchID]
	if ok {
		delete(m.stagingHandles, batchID)
	}
	m.mu.Unlock()
	if ok && entry != nil && entry.db != nil {
		_ = entry.db.Close()
	}
}

func (m *Manager) closeAndRemoveStaging(batchID string) {
	m.closeStaging(batchID)
	_ = RemoveStagingDB(m.dataDir, batchID)
}

func (m *Manager) SweepIdleStaging(maxIdle time.Duration) int {
	if maxIdle <= 0 {
		maxIdle = 5 * time.Minute
	}
	cutoff := time.Now().Add(-maxIdle)
	var toClose []*StagingDB

	m.mu.Lock()
	for id, entry := range m.stagingHandles {
		if _, running := m.runs[id]; running || m.previewing[id] > 0 {
			continue
		}
		if entry.lastUsed.Before(cutoff) {
			toClose = append(toClose, entry.db)
			delete(m.stagingHandles, id)
		}
	}
	m.mu.Unlock()

	for _, st := range toClose {
		_ = st.Close()
	}
	return len(toClose)
}

func (m *Manager) OpenStagingCount() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.stagingHandles)
}

func (m *Manager) bindSessions(batchID, sessionID, refreshSessionID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cur := m.batchSessions[batchID]
	if sessionID != "" {
		cur.sessionID = sessionID
	}
	if refreshSessionID != "" {
		cur.refreshSessionID = refreshSessionID
	}
	m.batchSessions[batchID] = cur
}

func (m *Manager) unbindSession(batchID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if cur, ok := m.batchSessions[batchID]; ok {
		cur.sessionID = ""
		m.batchSessions[batchID] = cur
	}
}

func (m *Manager) getBoundSessions(batchID string) boundSessions {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.batchSessions[batchID]
}

func hasControlChars(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

// --- Sessions & Source Discovery ---

func (m *Manager) CreateSession(ctx context.Context, providerID, mode, token string) (SessionInfo, error) {
	providerID = strings.TrimSpace(providerID)
	if providerID == "" {
		providerID = "discord"
	}
	p, ok := m.Provider(providerID)
	if !ok {
		return SessionInfo{}, fmt.Errorf("%w: unknown provider %q", db.ErrInvalidInput, providerID)
	}
	mode = strings.TrimSpace(mode)
	if mode != ModeAPIBot && mode != ModeAPIUser {
		return SessionInfo{}, fmt.Errorf("%w: unsupported session mode %q", db.ErrInvalidInput, mode)
	}
	token = strings.TrimSpace(token)
	if token == "" {
		return SessionInfo{}, fmt.Errorf("%w: token is required", db.ErrInvalidInput)
	}
	if hasControlChars(token) {
		return SessionInfo{}, fmt.Errorf("%w: token contains invalid control characters", db.ErrInvalidInput)
	}
	if !m.enterInflight() {
		return SessionInfo{}, context.Canceled
	}
	defer m.wg.Done()
	ctx, cancel := m.WithShutdownContext(ctx)
	defer cancel()

	probe, err := p.Probe(ctx, Credentials{Mode: mode, Token: token})
	if err != nil {
		return SessionInfo{}, err
	}
	return m.Sessions.Create(providerID, mode, token, probe), nil
}

func (m *Manager) DeleteSession(sessionID string) {
	m.Sessions.Delete(sessionID)
}

func (m *Manager) ListSources(ctx context.Context, sessionID string) (SourceInfo, error) {
	if !m.enterInflight() {
		return SourceInfo{}, context.Canceled
	}
	defer m.wg.Done()
	ctx, cancel := m.WithShutdownContext(ctx)
	defer cancel()

	snap, ok := m.Sessions.Get(sessionID)
	if !ok {
		return SourceInfo{}, ErrSessionRequired
	}
	p, ok := m.Provider(snap.Info.Provider)
	if !ok {
		return SourceInfo{}, ErrNotFound
	}
	return p.ListSources(ctx, Credentials{Mode: snap.Info.Mode, Token: snap.Token})
}

func (m *Manager) ListGuildContainers(ctx context.Context, sessionID, guildID string, includeThreads bool) (ContainerTree, error) {
	if !m.enterInflight() {
		return ContainerTree{}, context.Canceled
	}
	defer m.wg.Done()
	ctx, cancel := m.WithShutdownContext(ctx)
	defer cancel()

	snap, ok := m.Sessions.Get(sessionID)
	if !ok {
		return ContainerTree{}, ErrSessionRequired
	}
	p, ok := m.Provider(snap.Info.Provider)
	if !ok {
		return ContainerTree{}, ErrNotFound
	}
	return p.ListGuildContainers(ctx, Credentials{Mode: snap.Info.Mode, Token: snap.Token}, guildID, includeThreads)
}

// --- Batches CRUD ---

func defaultSelection() SelectionSpec {
	return SelectionSpec{
		Mode:              SelectionModeExclude,
		IDs:               []string{},
		ExcludedAuthorIDs: []string{},
		ExcludedDomains:   []string{},
	}
}

func normalizeSelection(sel SelectionSpec) SelectionSpec {
	sel.Mode = sel.NormalizedMode()
	sel.IDs = dedupeStrings(sel.IDs)
	sel.ExcludedAuthorIDs = dedupeStrings(sel.ExcludedAuthorIDs)
	normDoms := make([]string, 0, len(sel.ExcludedDomains))
	for _, d := range sel.ExcludedDomains {
		if nd := NormalizeDomain(d); nd != "" {
			normDoms = append(normDoms, nd)
		}
	}
	sel.ExcludedDomains = dedupeStrings(normDoms)
	return sel
}

func (m *Manager) buildSourceSummary(ctx context.Context, provider SourceProvider, mode, archiveID, sessionID string, scope BatchScope) BatchSourceSummary {
	summary := BatchSourceSummary{
		ArchiveID:  archiveID,
		GuildNames: map[string]string{},
		Categories: map[string]CategoryInfo{},
		Channels:   map[string]ChannelInfo{},
		DMs:        map[string]DMChannelSummary{},
		Threads:    map[string]ThreadInfo{},
	}
	if mode == ModeArchiveJSON && archiveID != "" {
		if arc, ok := m.Archives.Get(archiveID); ok && arc.Summary != nil {
			summary.Format = arc.Summary.Format
			for _, g := range arc.Summary.Guilds {
				summary.GuildNames[g.ID] = g.Name
				for _, cat := range g.Categories {
					summary.Categories[cat.ID] = cat
				}
				for _, ch := range g.Channels {
					summary.Channels[ch.ID] = ch
					for _, th := range ch.Threads {
						summary.Threads[th.ID] = th
					}
				}
			}
			for _, cat := range arc.Summary.Categories {
				summary.Categories[cat.ID] = cat
			}
			for _, ch := range arc.Summary.Channels {
				summary.Channels[ch.ID] = ch
				for _, th := range ch.Threads {
					summary.Threads[th.ID] = th
				}
			}
			for _, dm := range arc.Summary.DMs {
				summary.DMs[dm.ID] = dm
			}
		}
		return summary
	}

	if snap, ok := m.Sessions.Get(sessionID); ok && provider != nil {
		creds := Credentials{Mode: snap.Info.Mode, Token: snap.Token}
		if src, err := provider.ListSources(ctx, creds); err == nil {
			for _, g := range src.Guilds {
				summary.GuildNames[g.ID] = g.Name
			}
			for _, dm := range src.DMs {
				summary.DMs[dm.ID] = dm
			}
		}
		for _, gid := range scope.GuildIDs {
			if gid == "" {
				continue
			}
			if tree, err := provider.ListGuildContainers(ctx, creds, gid, scope.IncludeThreads); err == nil {
				for _, cat := range tree.Categories {
					summary.Categories[cat.ID] = cat
				}
				for _, ch := range tree.Channels {
					summary.Channels[ch.ID] = ch
					for _, th := range ch.Threads {
						summary.Threads[th.ID] = th
					}
				}
			}
		}
	}
	return summary
}

func (m *Manager) CreateBatch(ctx context.Context, req CreateBatchRequest) (*BatchView, error) {
	providerID := strings.TrimSpace(req.Provider)
	if providerID == "" {
		providerID = "discord"
	}
	p, ok := m.Provider(providerID)
	if !ok {
		return nil, fmt.Errorf("%w: unknown provider %q", db.ErrInvalidInput, providerID)
	}
	mode := strings.TrimSpace(req.Mode)
	if mode != ModeArchiveJSON && mode != ModeAPIBot && mode != ModeAPIUser {
		return nil, fmt.Errorf("%w: unsupported mode %q", db.ErrInvalidInput, mode)
	}
	if mode == ModeArchiveJSON {
		if strings.TrimSpace(req.ArchiveID) == "" {
			return nil, fmt.Errorf("%w: archive_id is required for archive_json mode", db.ErrInvalidInput)
		}
		if _, ok := m.Archives.Get(req.ArchiveID); !ok {
			return nil, fmt.Errorf("%w: archive not found", ErrNotFound)
		}
	} else {
		if req.SessionID != "" && !m.Sessions.Has(req.SessionID) {
			return nil, ErrSessionRequired
		}
	}

	req.Scope.Normalize()
	req.Mapping.Normalize()
	req.Filters.Normalize()
	if _, err := CompileFilter(req.Filters.ToFilterSpec()); err != nil {
		return nil, fmt.Errorf("%w: %v", db.ErrInvalidInput, err)
	}

	sourceSummary := m.buildSourceSummary(ctx, p, mode, req.ArchiveID, req.SessionID, req.Scope)
	label := strings.TrimSpace(req.Label)
	if label == "" {
		if mode == ModeArchiveJSON && req.ArchiveID != "" {
			if arc, ok := m.Archives.Get(req.ArchiveID); ok && arc.Summary != nil && arc.Summary.Label != "" {
				label = arc.Summary.Label
			}
		}
		if label == "" {
			label = "Discord import"
		}
	}

	sel := defaultSelection()
	stats := BatchStats{}

	srcJSON, _ := json.Marshal(sourceSummary)
	scopeJSON, _ := json.Marshal(req.Scope)
	mapJSON, _ := json.Marshal(req.Mapping)
	filtJSON, _ := json.Marshal(req.Filters)
	optJSON, _ := json.Marshal(req.Options)
	selJSON, _ := json.Marshal(sel)
	statsJSON, _ := json.Marshal(stats)

	b, err := m.db.CreateImportBatch(ctx, db.CreateImportBatchInput{
		Provider:          providerID,
		Mode:              mode,
		Status:            "draft",
		Label:             label,
		SourceSummaryJSON: string(srcJSON),
		ScopeJSON:         string(scopeJSON),
		MappingJSON:       string(mapJSON),
		FilterJSON:        string(filtJSON),
		OptionsJSON:       string(optJSON),
		SelectionJSON:     string(selJSON),
		CheckpointJSON:    "{}",
		StatsJSON:         string(statsJSON),
		WarningsJSON:      "[]",
	})
	if err != nil {
		return nil, err
	}
	m.bindSessions(b.ID, req.SessionID, req.RefreshSessionID)
	return m.buildBatchView(b, nil), nil
}

func (m *Manager) ListBatches(ctx context.Context, limit int) ([]BatchView, error) {
	list, err := m.db.ListImportBatches(ctx, limit)
	if err != nil {
		return nil, err
	}
	out := make([]BatchView, 0, len(list))
	for i := range list {
		out = append(out, *m.buildBatchView(&list[i], nil))
	}
	return out, nil
}

func (m *Manager) GetBatch(ctx context.Context, batchID string) (*BatchView, error) {
	b, err := m.db.GetImportBatch(ctx, batchID)
	if err != nil {
		return nil, err
	}
	return m.buildBatchView(b, nil), nil
}

func (m *Manager) evictArchiveFromProviders(archivePath string) {
	if strings.TrimSpace(archivePath) == "" {
		return
	}
	m.mu.Lock()
	provs := make([]SourceProvider, 0, len(m.providers))
	for _, p := range m.providers {
		provs = append(provs, p)
	}
	m.mu.Unlock()
	for _, p := range provs {
		if ev, ok := p.(ArchiveEvictor); ok {
			ev.EvictArchive(archivePath)
		}
	}
}

func (m *Manager) archiveReferencedByOtherBatch(ctx context.Context, aid, excludeBatchID string) bool {
	if aid == "" {
		return false
	}
	m.mu.Lock()
	activeIDs := make(map[string]bool)
	for id := range m.runs {
		if id != excludeBatchID {
			activeIDs[id] = true
		}
	}
	for id, cnt := range m.previewing {
		if cnt > 0 && id != excludeBatchID {
			activeIDs[id] = true
		}
	}
	for id := range m.rollingBack {
		if id != excludeBatchID {
			activeIDs[id] = true
		}
	}
	m.mu.Unlock()

	batches, err := m.db.ListImportBatches(ctx, 1000)
	if err != nil {
		return true
	}
	for _, b := range batches {
		if b.ID == excludeBatchID {
			continue
		}
		src := decodeBatchSourceSummary(b.SourceSummaryJSON)
		if src.ArchiveID != aid {
			continue
		}
		if activeIDs[b.ID] {
			return true
		}
		switch b.Status {
		case "draft", "staging", "running", "paused":
			return true
		}
	}
	return false
}

func (m *Manager) deleteArchiveIfUnreferenced(ctx context.Context, aid, excludeBatchID string) {
	if strings.TrimSpace(aid) == "" {
		return
	}
	if m.archiveReferencedByOtherBatch(ctx, aid, excludeBatchID) {
		return
	}
	archivePath := ""
	if arc, ok := m.Archives.Get(aid); ok && arc != nil {
		archivePath = arc.ArchivePath
	}
	_ = m.Archives.Delete(aid)
	m.evictArchiveFromProviders(archivePath)
}

func (m *Manager) DeleteArchive(ctx context.Context, aid string) error {
	aid = strings.TrimSpace(aid)
	if aid == "" {
		return ErrNotFound
	}
	if m.archiveReferencedByOtherBatch(ctx, aid, "") {
		return fmt.Errorf("%w: archive %s is still referenced by an active or draft import batch", ErrBatchRunning, aid)
	}
	archivePath := ""
	if arc, ok := m.Archives.Get(aid); ok && arc != nil {
		archivePath = arc.ArchivePath
	}
	if err := m.Archives.Delete(aid); err != nil {
		return err
	}
	m.evictArchiveFromProviders(archivePath)
	return nil
}

func (m *Manager) UpdateBatch(ctx context.Context, batchID string, req UpdateBatchRequest) (*BatchView, bool, error) {
	m.mu.Lock()
	_, running := m.runs[batchID]
	rb := m.rollingBack[batchID]
	prev := m.previewing[batchID] > 0
	m.mu.Unlock()
	if running || rb || prev {
		return nil, false, ErrBatchRunning
	}

	b, err := m.db.GetImportBatch(ctx, batchID)
	if err != nil {
		return nil, false, err
	}
	switch b.Status {
	case "draft", "staging", "paused", "failed":
	case "running":
		return nil, false, ErrBatchRunning
	default:
		return nil, false, fmt.Errorf("%w: batch in status %q cannot be modified", ErrInvalidState, b.Status)
	}

	oldScope := decodeBatchScope(b.ScopeJSON)
	oldFilters := decodeBatchFilters(b.FilterJSON)
	oldOpts := decodeBatchOptions(b.OptionsJSON)

	newScope := oldScope
	newFilters := oldFilters
	newOpts := oldOpts

	var upd db.UpdateImportBatchInput
	if req.Label != nil {
		upd.Label = req.Label
	}
	if req.Scope != nil {
		cp := *req.Scope
		cp.Normalize()
		newScope = cp
		raw, _ := json.Marshal(cp)
		s := string(raw)
		upd.ScopeJSON = &s
	}
	if req.Mapping != nil {
		cp := *req.Mapping
		cp.Normalize()
		raw, _ := json.Marshal(cp)
		s := string(raw)
		upd.MappingJSON = &s
	}
	if req.Filters != nil {
		cp := *req.Filters
		cp.Normalize()
		if _, err := CompileFilter(cp.ToFilterSpec()); err != nil {
			return nil, false, fmt.Errorf("%w: %v", db.ErrInvalidInput, err)
		}
		newFilters = cp
		raw, _ := json.Marshal(cp)
		s := string(raw)
		upd.FilterJSON = &s
	}
	if trimmedOpts := strings.TrimSpace(string(req.Options)); trimmedOpts != "" && trimmedOpts != "null" {
		merged, err := applyBatchOptionsPatch(oldOpts, req.Options)
		if err != nil {
			return nil, false, fmt.Errorf("%w: invalid options: %v", db.ErrInvalidInput, err)
		}
		newOpts = merged
		raw, _ := json.Marshal(newOpts)
		s := string(raw)
		upd.OptionsJSON = &s
	}

	if req.SessionID != nil {
		sid := strings.TrimSpace(*req.SessionID)
		if sid != "" && !m.Sessions.Has(sid) {
			return nil, false, ErrSessionRequired
		}
		m.bindSessions(batchID, sid, "")
	}
	if req.RefreshSessionID != nil {
		rsid := strings.TrimSpace(*req.RefreshSessionID)
		if rsid != "" && !m.Sessions.Has(rsid) {
			return nil, false, ErrSessionRequired
		}
		m.bindSessions(batchID, "", rsid)
	}

	selectionReset := !oldScope.Equal(newScope) || !oldFilters.Equal(newFilters) || oldOpts.ExhaustiveScan != newOpts.ExhaustiveScan
	if selectionReset {
		selRaw, _ := json.Marshal(defaultSelection())
		selStr := string(selRaw)
		upd.SelectionJSON = &selStr
		cpStr := "{}"
		upd.CheckpointJSON = &cpStr
		m.closeAndRemoveStaging(batchID)
	}

	if req.Scope != nil && !oldScope.Equal(newScope) {
		if p, ok := m.Provider(b.Provider); ok {
			src := decodeBatchSourceSummary(b.SourceSummaryJSON)
			bs := m.getBoundSessions(batchID)
			refreshed := m.buildSourceSummary(ctx, p, b.Mode, src.ArchiveID, bs.sessionID, newScope)
			if refreshed.ArchiveID == "" {
				refreshed.ArchiveID = src.ArchiveID
			}
			if refreshed.Format == "" {
				refreshed.Format = src.Format
			}
			for k, v := range src.GuildNames {
				if refreshed.GuildNames[k] == "" {
					refreshed.GuildNames[k] = v
				}
			}
			for k, v := range src.Categories {
				if _, ok := refreshed.Categories[k]; !ok {
					refreshed.Categories[k] = v
				}
			}
			for k, v := range src.Channels {
				if _, ok := refreshed.Channels[k]; !ok {
					refreshed.Channels[k] = v
				}
			}
			for k, v := range src.DMs {
				if _, ok := refreshed.DMs[k]; !ok {
					refreshed.DMs[k] = v
				}
			}
			raw, _ := json.Marshal(refreshed)
			s := string(raw)
			upd.SourceSummaryJSON = &s
		}
	}

	updated, err := m.db.UpdateImportBatch(ctx, batchID, upd)
	if err != nil {
		return nil, false, err
	}
	return m.buildBatchView(updated, nil), selectionReset, nil
}

func (m *Manager) DeleteBatch(ctx context.Context, batchID string) error {
	m.mu.Lock()
	_, running := m.runs[batchID]
	rb := m.rollingBack[batchID]
	prev := m.previewing[batchID] > 0
	m.mu.Unlock()
	if running || rb || prev {
		return ErrBatchRunning
	}

	b, err := m.db.GetImportBatch(ctx, batchID)
	if err != nil {
		return err
	}
	if b.Status == "running" {
		return ErrBatchRunning
	}
	if err := m.db.DeleteImportBatch(ctx, batchID); err != nil {
		return err
	}
	m.closeAndRemoveStaging(batchID)
	src := decodeBatchSourceSummary(b.SourceSummaryJSON)
	if src.ArchiveID != "" {
		m.deleteArchiveIfUnreferenced(ctx, src.ArchiveID, batchID)
	}
	m.mu.Lock()
	delete(m.batchSessions, batchID)
	m.mu.Unlock()
	return nil
}

func (m *Manager) UpdateSelection(ctx context.Context, batchID string, sel SelectionSpec) (*BatchView, error) {
	m.mu.Lock()
	_, running := m.runs[batchID]
	rb := m.rollingBack[batchID]
	m.mu.Unlock()
	if running || rb {
		return nil, ErrBatchRunning
	}
	b, err := m.db.GetImportBatch(ctx, batchID)
	if err != nil {
		return nil, err
	}
	switch b.Status {
	case "draft", "staging", "paused", "failed":
	case "running":
		return nil, ErrBatchRunning
	default:
		return nil, fmt.Errorf("%w: selection cannot be modified in status %q", ErrInvalidState, b.Status)
	}
	sel = normalizeSelection(sel)
	if len(sel.IDs) > MaxSelectionIDs {
		return nil, fmt.Errorf("%w: selection ids count %d exceeds max %d", db.ErrInvalidInput, len(sel.IDs), MaxSelectionIDs)
	}
	if len(sel.ExcludedAuthorIDs) > MaxSelectionAuthors {
		return nil, fmt.Errorf("%w: excluded_author_ids count %d exceeds max %d", db.ErrInvalidInput, len(sel.ExcludedAuthorIDs), MaxSelectionAuthors)
	}
	if len(sel.ExcludedDomains) > MaxSelectionDomains {
		return nil, fmt.Errorf("%w: excluded_domains count %d exceeds max %d", db.ErrInvalidInput, len(sel.ExcludedDomains), MaxSelectionDomains)
	}
	raw, err := json.Marshal(sel)
	if err != nil {
		return nil, err
	}
	s := string(raw)
	updated, err := m.db.UpdateImportBatch(ctx, batchID, db.UpdateImportBatchInput{SelectionJSON: &s})
	if err != nil {
		return nil, err
	}
	return m.buildBatchView(updated, nil), nil
}

// --- Multi-Target Pagination Wrapper (Supports Multi-Guild & Guild+DM Scopes) ---

type multiCursor struct {
	TargetIdx int    `json:"ti"`
	Inner     string `json:"ic,omitempty"`
	Snapshot  string `json:"sn,omitempty"`
}

func encodeMultiCursor(mc multiCursor) string {
	b, _ := json.Marshal(mc)
	return "mc1:" + base64.RawURLEncoding.EncodeToString(b)
}

func decodeMultiCursor(raw string) (multiCursor, bool) {
	if !strings.HasPrefix(raw, "mc1:") {
		return multiCursor{}, false
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(raw, "mc1:"))
	if err != nil {
		return multiCursor{}, false
	}
	var mc multiCursor
	if json.Unmarshal(b, &mc) != nil {
		return multiCursor{}, false
	}
	return mc, true
}

func scopeTargets(mode string, scope BatchScope, src BatchSourceSummary) []ScopeSpec {
	scope.Normalize()
	// Archives evaluate all selected channels/threads/DMs in a single local pass.
	if mode == ModeArchiveJSON {
		gid := scope.GuildID
		if gid == "" && len(scope.GuildIDs) == 1 {
			gid = scope.GuildIDs[0]
		}
		return []ScopeSpec{{
			GuildID:        gid,
			ChannelIDs:     slices.Clone(scope.ChannelIDs),
			ThreadIDs:      slices.Clone(scope.ThreadIDs),
			DMChannelIDs:   slices.Clone(scope.DMIDs),
			IncludeThreads: scope.IncludeThreads,
		}}
	}

	var targets []ScopeSpec
	if len(scope.GuildIDs) <= 1 {
		if len(scope.GuildIDs) == 1 || len(scope.ChannelIDs) > 0 || len(scope.ThreadIDs) > 0 {
			gid := ""
			if len(scope.GuildIDs) == 1 {
				gid = scope.GuildIDs[0]
			}
			targets = append(targets, ScopeSpec{
				GuildID:        gid,
				ChannelIDs:     slices.Clone(scope.ChannelIDs),
				ThreadIDs:      slices.Clone(scope.ThreadIDs),
				IncludeThreads: scope.IncludeThreads,
			})
		}
	} else {
		// Partition channels/threads per guild using source summary when multiple guilds are chosen.
		for _, gid := range scope.GuildIDs {
			var gChans, gThreads []string
			for _, cid := range scope.ChannelIDs {
				if info, ok := src.Channels[cid]; !ok || info.GuildID == "" || info.GuildID == gid {
					gChans = append(gChans, cid)
				}
			}
			for _, tid := range scope.ThreadIDs {
				if info, ok := src.Threads[tid]; !ok || info.GuildID == "" || info.GuildID == gid {
					gThreads = append(gThreads, tid)
				}
			}
			targets = append(targets, ScopeSpec{
				GuildID:        gid,
				ChannelIDs:     gChans,
				ThreadIDs:      gThreads,
				IncludeThreads: scope.IncludeThreads,
			})
		}
	}

	if len(scope.DMIDs) > 0 {
		targets = append(targets, ScopeSpec{
			DMChannelIDs:   slices.Clone(scope.DMIDs),
			IncludeThreads: scope.IncludeThreads,
		})
	}
	if len(targets) == 0 {
		targets = append(targets, ScopeSpec{IncludeThreads: scope.IncludeThreads})
	}
	return targets
}

func (m *Manager) fetchPageMulti(ctx context.Context, p SourceProvider, creds Credentials, mode string, scope BatchScope, src BatchSourceSummary, filters BatchFilters, opts BatchOptions, cursor, snapshotMaxID string, limit int, forCommit bool) (PageResult, error) {
	targets := scopeTargets(mode, scope, src)
	if len(targets) == 1 {
		return p.FetchPage(ctx, creds, PageRequest{
			Scope:         targets[0],
			Filters:       filters.ToFilterSpec(),
			Options:       opts.ToImportOptions(),
			Cursor:        cursor,
			Limit:         limit,
			SnapshotMaxID: snapshotMaxID,
			ForCommit:     forCommit,
		})
	}

	var mc multiCursor
	if cursor != "" {
		if parsed, ok := decodeMultiCursor(cursor); ok {
			mc = parsed
		}
	}
	if mc.TargetIdx < 0 {
		return PageResult{}, fmt.Errorf("%w: invalid pagination cursor", db.ErrInvalidInput)
	}
	if mc.TargetIdx >= len(targets) {
		return PageResult{Items: []NormalizedMessage{}, HasMore: false}, nil
	}

	// For multi-target scopes, snapshot_max_id MUST stay strictly scoped inside
	// mc.Snapshot so Target 0's snapshot never bleeds into Target 1+ and drops newer items.
	res, err := p.FetchPage(ctx, creds, PageRequest{
		Scope:         targets[mc.TargetIdx],
		Filters:       filters.ToFilterSpec(),
		Options:       opts.ToImportOptions(),
		Cursor:        mc.Inner,
		Limit:         limit,
		SnapshotMaxID: mc.Snapshot,
		ForCommit:     forCommit,
	})
	if err != nil {
		return PageResult{}, err
	}

	if res.HasMore {
		res.NextCursor = encodeMultiCursor(multiCursor{
			TargetIdx: mc.TargetIdx,
			Inner:     res.NextCursor,
			Snapshot:  res.SnapshotMaxID,
		})
	} else if mc.TargetIdx+1 < len(targets) {
		res.HasMore = true
		res.NextCursor = encodeMultiCursor(multiCursor{
			TargetIdx: mc.TargetIdx + 1,
		})
		res.SnapshotMaxID = ""
	}
	return res, nil
}

// --- Credentials Resolution ---

func (m *Manager) resolveCredentials(b *db.ImportBatch, overrideSessionID, overrideRefreshID string) (Credentials, string, string, error) {
	src := decodeBatchSourceSummary(b.SourceSummaryJSON)
	bs := m.getBoundSessions(b.ID)

	if b.Mode == ModeArchiveJSON {
		arc, ok := m.Archives.Get(src.ArchiveID)
		if !ok {
			return Credentials{}, "", "", fmt.Errorf("%w: archive %s not found", ErrNotFound, src.ArchiveID)
		}
		rsid := firstNonEmptyStr(overrideRefreshID, bs.refreshSessionID)
		refreshTok := ""
		if rsid != "" {
			if snap, ok := m.Sessions.Get(rsid); ok {
				refreshTok = snap.Token
			} else {
				rsid = ""
			}
		}
		return Credentials{
			Mode:         ModeArchiveJSON,
			ArchivePath:  arc.ArchivePath,
			MediaDir:     arc.MediaDir,
			RefreshToken: refreshTok,
		}, "", rsid, nil
	}

	sid := firstNonEmptyStr(overrideSessionID, bs.sessionID)
	if sid == "" {
		return Credentials{}, "", "", ErrSessionRequired
	}
	snap, ok := m.Sessions.Get(sid)
	if !ok {
		return Credentials{}, "", "", ErrSessionRequired
	}
	return Credentials{
		Mode:  b.Mode,
		Token: snap.Token,
	}, sid, "", nil
}

// --- Preview & Preview Media Proxy ---

func (m *Manager) PreviewBatch(ctx context.Context, batchID, cursor string, limit int) (*PreviewPageResponse, error) {
	m.mu.Lock()
	if m.shuttingDown {
		m.mu.Unlock()
		return nil, context.Canceled
	}
	if _, running := m.runs[batchID]; running || m.rollingBack[batchID] {
		m.mu.Unlock()
		return nil, ErrBatchRunning
	}
	m.previewing[batchID]++
	m.wg.Add(1)
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.previewing[batchID]--
		if m.previewing[batchID] <= 0 {
			delete(m.previewing, batchID)
		}
		m.mu.Unlock()
		m.wg.Done()
	}()

	ctx, cancel := m.WithShutdownContext(ctx)
	defer cancel()

	b, err := m.db.GetImportBatch(ctx, batchID)
	if err != nil {
		return nil, err
	}
	switch b.Status {
	case "draft", "staging", "paused":
	case "running":
		return nil, ErrBatchRunning
	default:
		return nil, fmt.Errorf("%w: batch in status %q cannot be previewed", ErrInvalidState, b.Status)
	}
	p, ok := m.Provider(b.Provider)
	if !ok {
		return nil, fmt.Errorf("%w: unknown provider %q", db.ErrInvalidInput, b.Provider)
	}
	creds, _, rsid, err := m.resolveCredentials(b, "", "")
	if err != nil {
		return nil, err
	}

	staging, err := m.openStaging(batchID)
	if err != nil {
		return nil, err
	}

	scope := decodeBatchScope(b.ScopeJSON)
	filters := decodeBatchFilters(b.FilterJSON)
	opts := decodeBatchOptions(b.OptionsJSON)
	src := decodeBatchSourceSummary(b.SourceSummaryJSON)

	var prevScanned, prevMatched int
	snapshotMax := ""
	if strings.TrimSpace(cursor) == "" {
		if err := staging.Reset(ctx); err != nil {
			return nil, err
		}
	} else {
		if v, ok, _ := staging.GetMeta(ctx, "snapshot_max_id"); ok {
			snapshotMax = v
		}
		if v, ok, _ := staging.GetMeta(ctx, "scanned_count"); ok {
			prevScanned, _ = strconv.Atoi(v)
		}
		if v, ok, _ := staging.GetMeta(ctx, "matched_count"); ok {
			prevMatched, _ = strconv.Atoi(v)
		}
	}

	if limit <= 0 || limit > 100 {
		limit = 25
	}

	page, err := m.fetchPageMulti(ctx, p, creds, b.Mode, scope, src, filters, opts, cursor, snapshotMax, limit, false)
	if err != nil {
		return nil, err
	}

	// Enrich messages with known channel/guild/thread names before staging.
	for i := range page.Items {
		enrichMessageNames(&page.Items[i], src, page.Threads)
	}

	if _, err := staging.AppendMessages(ctx, page.Items); err != nil {
		return nil, err
	}

	cumScanned := prevScanned + page.ScannedCount
	cumMatched := prevMatched + len(page.Items)
	_ = staging.SetMeta(ctx, "next_cursor", page.NextCursor)
	_ = staging.SetMeta(ctx, "has_more", strconv.FormatBool(page.HasMore))
	if page.SnapshotMaxID != "" {
		_ = staging.SetMeta(ctx, "snapshot_max_id", page.SnapshotMaxID)
	}
	if page.QueryEngine != "" {
		_ = staging.SetMeta(ctx, "query_engine", page.QueryEngine)
	}
	_ = staging.SetMeta(ctx, "scanned_count", strconv.Itoa(cumScanned))
	_ = staging.SetMeta(ctx, "matched_count", strconv.Itoa(cumMatched))
	if page.TotalResults != nil {
		_ = staging.SetMeta(ctx, "total_results", strconv.Itoa(*page.TotalResults))
		_ = staging.SetMeta(ctx, "total_is_approximate", strconv.FormatBool(page.TotalIsApproximate))
	}

	// Merge any newly discovered threads into source_summary_json and advance draft -> staging.
	srcUpdated := false
	if len(page.Threads) > 0 {
		if src.Threads == nil {
			src.Threads = map[string]ThreadInfo{}
		}
		for tid, ti := range page.Threads {
			if _, exists := src.Threads[tid]; !exists {
				src.Threads[tid] = ti
				srcUpdated = true
			}
		}
	}
	var upd db.UpdateImportBatchInput
	if b.Status == "draft" {
		st := "staging"
		upd.Status = &st
	}
	if srcUpdated {
		raw, _ := json.Marshal(src)
		s := string(raw)
		upd.SourceSummaryJSON = &s
	}
	if upd.Status != nil || upd.SourceSummaryJSON != nil {
		_, _ = m.db.UpdateImportBatch(ctx, batchID, upd)
	}

	msgIDs := make([]string, 0, len(page.Items))
	for _, m := range page.Items {
		if m.ID != "" {
			msgIDs = append(msgIDs, m.ID)
		}
	}
	existingMap, _ := m.db.LookupImportedItemIDs(ctx, b.Provider, msgIDs)

	canRefresh := b.Mode != ModeArchiveJSON || rsid != ""
	outItems := make([]PreviewMessageView, 0, len(page.Items))
	for _, msg := range page.Items {
		_, dup := existingMap[msg.ID]
		outItems = append(outItems, toPreviewMessageView(batchID, msg, src, dup, canRefresh))
	}

	var nextCurPtr *string
	if page.NextCursor != "" {
		c := page.NextCursor
		nextCurPtr = &c
	}

	return &PreviewPageResponse{
		Items:                 outItems,
		NextCursor:            nextCurPtr,
		HasMore:               page.HasMore,
		TotalResults:          page.TotalResults,
		TotalIsApproximate:    page.TotalIsApproximate,
		ScannedCount:          cumScanned,
		MatchedCount:          cumMatched,
		PartialScan:           page.PartialScan,
		SnapshotMaxID:         page.SnapshotMaxID,
		IndexingRetryAfterMS:  page.IndexingRetryAfterMS,
		RateLimitRetryAfterMS: page.RateLimitRetryAfterMS,
		QueryEngine:           page.QueryEngine,
	}, nil
}

func (m *Manager) ResolvePreviewMedia(ctx context.Context, batchID, attRef string) (DownloadSource, error) {
	m.mu.Lock()
	if m.shuttingDown {
		m.mu.Unlock()
		return DownloadSource{}, context.Canceled
	}
	if m.rollingBack[batchID] {
		m.mu.Unlock()
		return DownloadSource{}, ErrBatchRunning
	}
	m.previewing[batchID]++
	m.wg.Add(1)
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		m.previewing[batchID]--
		if m.previewing[batchID] <= 0 {
			delete(m.previewing, batchID)
		}
		m.mu.Unlock()
		m.wg.Done()
	}()
	ctx, cancel := m.WithShutdownContext(ctx)
	defer cancel()

	b, err := m.db.GetImportBatch(ctx, batchID)
	if err != nil {
		return DownloadSource{}, err
	}
	p, ok := m.Provider(b.Provider)
	if !ok {
		return DownloadSource{}, ErrNotFound
	}
	if !StagingDBExists(m.dataDir, batchID) {
		return DownloadSource{}, ErrNotFound
	}
	staging, err := m.openStaging(batchID)
	if err != nil {
		return DownloadSource{}, err
	}
	msg, att, found, err := staging.LookupAttachment(ctx, attRef)
	if err != nil {
		return DownloadSource{}, err
	}
	if !found {
		return DownloadSource{}, ErrNotFound
	}
	creds, _, _, err := m.resolveCredentials(b, "", "")
	if err != nil {
		// Allow local/zip media resolution for archives even without a session;
		// live sessions require valid credentials for remote proxy.
		if b.Mode != ModeArchiveJSON || (att.LocalRelPath == "" && att.ZipEntryPath == "") {
			return DownloadSource{}, err
		}
	}

	src, err := p.ResolveAttachment(ctx, creds, msg, att)
	if err != nil {
		return DownloadSource{}, err
	}
	// Cache refreshed CDN URL back into staging DB so repeated preview requests avoid Discord calls.
	if src.Kind == "remote" && src.URL != "" && src.URL != att.URL {
		_ = staging.UpdateAttachmentURL(ctx, attRef, src.URL, nil)
	}
	return src, nil
}

// --- Helpers ---

func enrichMessageNames(msg *NormalizedMessage, src BatchSourceSummary, pageThreads map[string]ThreadInfo) {
	if msg.ThreadID == "" {
		if ti, ok := pageThreads[msg.ChannelID]; ok {
			msg.ThreadID = ti.ID
			msg.ThreadName = ti.Name
			if msg.ParentChannelID == "" {
				msg.ParentChannelID = ti.ParentID
			}
		} else if ti, ok := src.Threads[msg.ChannelID]; ok {
			msg.ThreadID = ti.ID
			msg.ThreadName = ti.Name
			if msg.ParentChannelID == "" {
				msg.ParentChannelID = ti.ParentID
			}
		}
	}
	if msg.ChannelName == "" {
		lookupID := msg.ChannelID
		if msg.ParentChannelID != "" {
			lookupID = msg.ParentChannelID
		}
		if ch, ok := src.Channels[lookupID]; ok && ch.Name != "" {
			msg.ChannelName = ch.Name
		} else if dm, ok := src.DMs[msg.ChannelID]; ok && dm.Name != "" {
			msg.ChannelName = dm.Name
		}
	}
}

func toPreviewMessageView(batchID string, msg NormalizedMessage, src BatchSourceSummary, alreadyImported, canRefresh bool) PreviewMessageView {
	guildName := ""
	if msg.GuildID != "" {
		guildName = src.GuildNames[msg.GuildID]
	}
	var threadIDPtr, threadNamePtr *string
	if msg.ThreadID != "" {
		tid := msg.ThreadID
		threadIDPtr = &tid
		if msg.ThreadName != "" {
			tn := msg.ThreadName
			threadNamePtr = &tn
		}
	}

	var replyView *PreviewReplyView
	if msg.ReplyTo != nil {
		replyView = &PreviewReplyView{
			MessageID:  msg.ReplyTo.MessageID,
			AuthorName: msg.ReplyTo.AuthorName,
			Excerpt:    msg.ReplyTo.Excerpt,
		}
	}

	atts := make([]PreviewAttachmentView, 0, len(msg.Attachments))
	seenRef := make(map[string]struct{}, len(msg.Attachments))
	for i, a := range msg.Attachments {
		ref := strings.TrimSpace(a.Ref)
		if ref == "" {
			aid := strings.TrimSpace(a.ID)
			if aid == "" {
				aid = strconv.Itoa(i)
			}
			ref = msg.ID + ":" + aid
		}
		if _, dup := seenRef[ref]; dup {
			base := ref
			for suffix := i; ; suffix++ {
				cand := base + "-" + strconv.Itoa(suffix)
				if _, exists := seenRef[cand]; !exists {
					ref = cand
					break
				}
			}
		}
		seenRef[ref] = struct{}{}
		kind, normMime := storage.ClassifyAttachment(a.Filename, a.ContentType)
		status := a.MediaStatus
		if status == "" {
			if a.LocalRelPath != "" || a.ZipEntryPath != "" {
				status = MediaStatusLocal
			} else {
				status = MediaStatusCDNLive
			}
		}
		expired := status == MediaStatusCDNExpired && !canRefresh
		atts = append(atts, PreviewAttachmentView{
			Ref:           ref,
			ID:            a.ID,
			Filename:      a.Filename,
			ContentType:   normMime,
			MimeType:      normMime,
			Kind:          kind,
			SizeBytes:     a.Size,
			Width:         a.Width,
			Height:        a.Height,
			MediaProxyURL: "/api/v1/imports/batches/" + url.PathEscape(batchID) + "/media/" + url.PathEscape(ref),
			MediaStatus:   status,
			Expired:       expired,
			LocalMedia:    status == MediaStatusLocal,
			AltText:       a.Description,
		})
	}

	embeds := make([]PreviewEmbedView, 0, len(msg.Embeds))
	for _, e := range msg.Embeds {
		safeURL := ""
		if isSafeHTTPURL(e.URL) {
			safeURL = strings.TrimSpace(e.URL)
		}
		safeImg := ""
		if isSafeHTTPURL(e.ImageURL) {
			safeImg = strings.TrimSpace(e.ImageURL)
		}
		embeds = append(embeds, PreviewEmbedView{
			Title:       e.Title,
			Description: e.Description,
			URL:         safeURL,
			Domain:      e.Domain,
			SiteName:    firstNonEmptyStr(e.Provider, e.AuthorName),
			Footer:      e.Footer,
			ImageURL:    safeImg,
			Fields:      e.Fields,
		})
	}

	stickers := make([]PreviewStickerView, 0, len(msg.Stickers))
	for _, st := range msg.Stickers {
		safeURL := ""
		if isSafeHTTPURL(st.URL) {
			safeURL = strings.TrimSpace(st.URL)
		}
		stickers = append(stickers, PreviewStickerView{
			ID:         st.ID,
			Name:       st.Name,
			FormatType: st.FormatType,
			URL:        safeURL,
		})
	}

	reactions := make([]PreviewReactionView, 0, len(msg.Reactions))
	for _, r := range msg.Reactions {
		reactions = append(reactions, PreviewReactionView{
			Emoji: r.Emoji,
			Name:  r.Emoji,
			Count: r.Count,
		})
	}

	excerpt := truncateRunes(strings.TrimSpace(msg.Content), 180)
	if excerpt == "" && msg.Poll != nil && strings.TrimSpace(msg.Poll.Question) != "" {
		excerpt = truncateRunes("Poll: "+strings.TrimSpace(msg.Poll.Question), 180)
	}
	if excerpt == "" && len(embeds) > 0 {
		for _, em := range embeds {
			if sum := summarizeEmbedExcerpt(em); sum != "" {
				excerpt = truncateRunes(sum, 180)
				break
			}
		}
	}
	if excerpt == "" && len(stickers) > 0 && stickers[0].Name != "" {
		excerpt = "[Sticker: " + stickers[0].Name + "]"
	}

	safeJump := ""
	if isSafeHTTPURL(msg.JumpURL) {
		safeJump = strings.TrimSpace(msg.JumpURL)
	}

	return PreviewMessageView{
		ID:              msg.ID,
		ChannelID:       msg.ChannelID,
		ChannelName:     msg.ChannelName,
		GuildID:         msg.GuildID,
		GuildName:       guildName,
		ThreadID:        threadIDPtr,
		ThreadName:      threadNamePtr,
		AuthorID:        msg.Author.ID,
		AuthorName:      msg.Author.BestName(),
		AuthorUsername:  msg.Author.Username,
		AuthorIsBot:     msg.Author.Bot || msg.Author.Webhook,
		Timestamp:       msg.Timestamp.UTC(),
		Content:         msg.Content,
		Excerpt:         excerpt,
		Pinned:          msg.Pinned,
		JumpURL:         safeJump,
		ReplyTo:         replyView,
		Attachments:     atts,
		Embeds:          embeds,
		Stickers:        stickers,
		Domains:         slices.Clone(msg.Domains),
		Reactions:       reactions,
		Poll:            msg.Poll,
		AlreadyImported: alreadyImported,
	}
}

func summarizeEmbedExcerpt(e PreviewEmbedView) string {
	var parts []string
	if t := strings.TrimSpace(e.Title); t != "" {
		parts = append(parts, t)
	}
	if d := strings.TrimSpace(e.Description); d != "" {
		parts = append(parts, d)
	}
	if len(parts) == 0 && len(e.Fields) > 0 {
		for _, f := range e.Fields {
			n := strings.TrimSpace(f.Name)
			v := strings.TrimSpace(f.Value)
			if n != "" && v != "" {
				parts = append(parts, n+": "+v)
				break
			} else if n != "" {
				parts = append(parts, n)
				break
			} else if v != "" {
				parts = append(parts, v)
				break
			}
		}
	}
	if len(parts) == 0 {
		if ft := strings.TrimSpace(e.Footer); ft != "" {
			parts = append(parts, ft)
		}
	}
	return strings.Join(parts, " — ")
}

func isSafeHTTPURL(raw string) bool {
	s := strings.TrimSpace(raw)
	if s == "" {
		return false
	}
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	return (scheme == "http" || scheme == "https") && u.Hostname() != ""
}

func truncateRunes(s string, maxRunes int) string {
	if maxRunes <= 0 || len(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes]) + "…"
}

func (m *Manager) buildBatchView(b *db.ImportBatch, rollback *db.ImportRollbackResult) *BatchView {
	scope := decodeBatchScope(b.ScopeJSON)
	mapping := decodeBatchMapping(b.MappingJSON)
	filters := decodeBatchFilters(b.FilterJSON)
	opts := decodeBatchOptions(b.OptionsJSON)
	sel := decodeBatchSelection(b.SelectionJSON)
	stats := decodeBatchStats(b.StatsJSON)
	warnings := decodeBatchWarnings(b.WarningsJSON)

	status := b.Status
	phase := stats.Phase
	rateLimitUntil := stats.RateLimitUntil

	m.mu.Lock()
	run := m.runs[b.ID]
	rb := m.rollingBack[b.ID]
	bs := m.batchSessions[b.ID]
	m.mu.Unlock()

	if rb {
		status = "rolling_back"
		phase = "rolling_back"
	} else if status == "rolled_back" {
		phase = "rolled_back"
	} else if run != nil {
		run.mu.Lock()
		if run.liveStatus != "" {
			status = run.liveStatus
		}
		if run.livePhase != "" {
			phase = run.livePhase
		}
		if run.rateLimitUntil != nil {
			u := *run.rateLimitUntil
			rateLimitUntil = &u
			stats.RateLimitUntil = &u
			stats.RateLimitReason = run.rateLimitReason
		}
		run.mu.Unlock()
	}

	totalWarnings := max(stats.WarningsCount, len(warnings))
	viewWarnings := warnings
	if totalWarnings > len(warnings) {
		viewWarnings = append(slices.Clone(warnings), fmt.Sprintf("... and %d more warnings", totalWarnings-len(warnings)))
	}
	stats.Phase = phase
	stats.WarningsCount = totalWarnings
	stats.Warnings = nil

	needsReauth := false
	if b.Mode != ModeArchiveJSON && (status == "paused" || status == "failed") {
		if bs.sessionID == "" || !m.Sessions.Has(bs.sessionID) {
			needsReauth = true
		}
	}

	canRollback := false
	switch status {
	case "completed", "partial", "cancelled", "failed", "paused":
		canRollback = stats.ImportedItems > 0
	}

	var errPtr *string
	if strings.TrimSpace(b.ErrorMessage) != "" {
		e := b.ErrorMessage
		errPtr = &e
	}

	return &BatchView{
		ID:             b.ID,
		Provider:       b.Provider,
		Mode:           b.Mode,
		Label:          b.Label,
		Status:         status,
		Phase:          phase,
		RateLimitUntil: rateLimitUntil,
		WarningsCount:  totalWarnings,
		NeedsReauth:    needsReauth,
		CanRollback:    canRollback,
		Scope:          scope,
		Mapping:        mapping,
		Filters:        filters,
		Options:        opts,
		Selection:      sel,
		Stats:          stats,
		Warnings:       viewWarnings,
		Error:          errPtr,
		CreatedAt:      b.CreatedAt,
		UpdatedAt:      b.UpdatedAt,
		CompletedAt:    b.CompletedAt,
		RolledBackAt:   b.RolledBackAt,
		Rollback:       rollback,
	}
}

func decodeBatchScope(raw string) BatchScope {
	var s BatchScope
	_ = json.Unmarshal([]byte(raw), &s)
	s.Normalize()
	return s
}

func decodeBatchMapping(raw string) BatchMapping {
	var m BatchMapping
	_ = json.Unmarshal([]byte(raw), &m)
	m.Normalize()
	return m
}

func decodeBatchFilters(raw string) BatchFilters {
	var f BatchFilters
	_ = json.Unmarshal([]byte(raw), &f)
	f.Normalize()
	return f
}

func decodeBatchOptions(raw string) BatchOptions {
	o := DefaultBatchOptions()
	if strings.TrimSpace(raw) != "" && strings.TrimSpace(raw) != "{}" {
		_ = json.Unmarshal([]byte(raw), &o)
	}
	return o
}

func decodeBatchSelection(raw string) SelectionSpec {
	sel := defaultSelection()
	if strings.TrimSpace(raw) != "" && strings.TrimSpace(raw) != "{}" {
		_ = json.Unmarshal([]byte(raw), &sel)
	}
	return normalizeSelection(sel)
}

func decodeBatchSourceSummary(raw string) BatchSourceSummary {
	var s BatchSourceSummary
	_ = json.Unmarshal([]byte(raw), &s)
	if s.GuildNames == nil {
		s.GuildNames = map[string]string{}
	}
	if s.Categories == nil {
		s.Categories = map[string]CategoryInfo{}
	}
	if s.Channels == nil {
		s.Channels = map[string]ChannelInfo{}
	}
	if s.DMs == nil {
		s.DMs = map[string]DMChannelSummary{}
	}
	if s.Threads == nil {
		s.Threads = map[string]ThreadInfo{}
	}
	return s
}

func decodeBatchStats(raw string) BatchStats {
	var s BatchStats
	_ = json.Unmarshal([]byte(raw), &s)
	return s
}

func decodeBatchCheckpoint(raw string) BatchCheckpoint {
	var c BatchCheckpoint
	_ = json.Unmarshal([]byte(raw), &c)
	return c
}

func decodeBatchWarnings(raw string) []string {
	var w []string
	_ = json.Unmarshal([]byte(raw), &w)
	if w == nil {
		return []string{}
	}
	return w
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}

func cloneStringMap(in map[string]string) map[string]string {
	if len(in) == 0 {
		return map[string]string{}
	}
	return maps.Clone(in)
}

func (m *Manager) publishProgress(b *db.ImportBatch, run *activeRun, stats BatchStats, warnings []string, force bool) {
	if m.bus == nil {
		return
	}
	now := time.Now()
	if run != nil && !force {
		run.mu.Lock()
		if !run.lastEmit.IsZero() && now.Sub(run.lastEmit) < 250*time.Millisecond {
			run.mu.Unlock()
			return
		}
		run.lastEmit = now
		run.mu.Unlock()
	} else if run != nil {
		run.mu.Lock()
		run.lastEmit = now
		run.mu.Unlock()
	}

	cp := *b
	if raw, err := json.Marshal(stats); err == nil {
		cp.StatsJSON = string(raw)
	}
	if raw, err := json.Marshal(warnings); err == nil {
		cp.WarningsJSON = string(raw)
	}
	view := m.buildBatchView(&cp, nil)
	m.bus.Publish(&model.Event{
		Seq:       0,
		Type:      "import.progress",
		ActorID:   "import:" + b.Provider,
		Timestamp: now.UTC(),
		Payload:   view,
	})
}
