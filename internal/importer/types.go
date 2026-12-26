package importer

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"time"
)

const (
	ModeArchiveJSON = "archive_json"
	ModeAPIBot      = "api_bot"
	ModeAPIUser     = "api_user"

	QueryEngineSearchAPI    = "search_api"
	QueryEngineHistoryAPI   = "history_api"
	QueryEngineArchiveLocal = "archive_local"

	MediaStatusLocal      = "local"
	MediaStatusCDNLive    = "cdn_live"
	MediaStatusCDNExpired = "cdn_expired"

	SelectionModeExclude = "exclude"
	SelectionModeInclude = "include"

	HasMatchAny = "any"
	HasMatchAll = "all"
)

var (
	ErrAuthFailed        = errors.New("authentication failed")
	ErrForbidden         = errors.New("access forbidden")
	ErrNotFound          = errors.New("resource not found")
	ErrAttachmentExpired = errors.New("attachment URL has expired")
	ErrUnsafePath        = errors.New("unsafe archive or attachment path")
	ErrDisallowedHost    = errors.New("disallowed remote host")
)

type ErrMessageContentIntentDisabled struct {
	ApplicationID           string `json:"application_id"`
	PortalURL               string `json:"developer_portal_url"`
	InviteURL               string `json:"invite_url"`
	InviteURLPrivateThreads string `json:"invite_url_private_threads,omitempty"`
	Message                 string `json:"message"`
}

func (e *ErrMessageContentIntentDisabled) Error() string {
	if e.Message != "" {
		return e.Message
	}
	return fmt.Sprintf("message content intent disabled for application %s", e.ApplicationID)
}

type ErrRateLimited struct {
	RetryAfter time.Duration
	Global     bool
	Shared     bool
}

func (e *ErrRateLimited) Error() string {
	return fmt.Sprintf("rate limited; retry after %s", e.RetryAfter)
}

type ErrIndexing struct {
	RetryAfter time.Duration
	Code       int
}

func (e *ErrIndexing) Error() string {
	return fmt.Sprintf("search index not ready (code %d); retry after %s", e.Code, e.RetryAfter)
}

type ErrInvalidRequestBrake struct {
	Count  int
	Limit  int
	Window time.Duration
}

func (e *ErrInvalidRequestBrake) Error() string {
	return fmt.Sprintf("invalid-request safety brake triggered (%d/%d in %s)", e.Count, e.Limit, e.Window)
}

type Credentials struct {
	Mode         string `json:"mode"`
	Token        string `json:"-"`
	RefreshToken string `json:"-"`
	ArchivePath  string `json:"archive_path,omitempty"`
	MediaDir     string `json:"media_dir,omitempty"`
}

func (c Credentials) String() string {
	return fmt.Sprintf("Credentials{Mode:%q, Token:[REDACTED], RefreshToken:[REDACTED], ArchivePath:%q, MediaDir:%q}",
		c.Mode, c.ArchivePath, c.MediaDir)
}

func (c Credentials) GoString() string {
	return c.String()
}

type ModeCapability struct {
	ID                  string `json:"id"`
	Enabled             bool   `json:"enabled"`
	SupportsDMs         bool   `json:"supports_dms"`
	SupportsSearchAPI   bool   `json:"supports_search_api"`
	SupportsCDNRefresh  bool   `json:"supports_cdn_refresh"`
	SupportsLocalMedia  bool   `json:"supports_local_media"`
	SupportsRetryFailed bool   `json:"supports_retry_failed"`
}

type ProviderCapability struct {
	ID    string           `json:"id"`
	Name  string           `json:"name"`
	Modes []ModeCapability `json:"modes"`
}

type AccountInfo struct {
	ID         string `json:"id"`
	Username   string `json:"username"`
	GlobalName string `json:"global_name,omitempty"`
	AvatarURL  string `json:"avatar_url,omitempty"`
	Bot        bool   `json:"bot,omitempty"`
}

type ProbeResult struct {
	Provider                  string             `json:"provider"`
	Mode                      string             `json:"mode"`
	Account                   *AccountInfo       `json:"account,omitempty"`
	ApplicationID             string             `json:"application_id,omitempty"`
	InviteURL                 string             `json:"invite_url,omitempty"`
	InviteURLPrivateThreads   string             `json:"invite_url_private_threads,omitempty"`
	MessageContentEnabled     *bool              `json:"message_content_enabled,omitempty"`
	Format                    string             `json:"format,omitempty"`
	Label                     string             `json:"label,omitempty"`
	Guilds                    []GuildSummary     `json:"guilds,omitempty"`
	Channels                  []ChannelInfo      `json:"channels,omitempty"`
	DMs                       []DMChannelSummary `json:"dms,omitempty"`
	Authors                   []AuthorInfo       `json:"authors,omitempty"`
	MessageCountEstimate      int                `json:"message_count_estimate,omitempty"`
	HasLocalMedia             bool               `json:"has_local_media,omitempty"`
	ExpiredAttachmentEstimate int                `json:"expired_attachment_estimate,omitempty"`
	Warnings                  []string           `json:"warnings,omitempty"`
}

type SourceInfo struct {
	Guilds   []GuildSummary     `json:"guilds"`
	DMs      []DMChannelSummary `json:"dms"`
	Warnings []string           `json:"warnings,omitempty"`
}

type GuildSummary struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	IconURL      string `json:"icon_url,omitempty"`
	Owner        bool   `json:"owner,omitempty"`
	ChannelCount int    `json:"channel_count,omitempty"`
}

type DMChannelSummary struct {
	ID            string       `json:"id"`
	Name          string       `json:"name"`
	Type          int          `json:"type"`
	IconURL       string       `json:"icon_url,omitempty"`
	Recipients    []AuthorInfo `json:"recipients,omitempty"`
	LastMessageID string       `json:"last_message_id,omitempty"`
}

type ContainerTree struct {
	GuildID    string         `json:"guild_id"`
	GuildName  string         `json:"guild_name,omitempty"`
	Categories []CategoryInfo `json:"categories"`
	Channels   []ChannelInfo  `json:"channels"`
	Authors    []AuthorInfo   `json:"authors,omitempty"`
	Warnings   []string       `json:"warnings,omitempty"`
}

type CategoryInfo struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Position int    `json:"position"`
}

type ChannelInfo struct {
	ID            string       `json:"id"`
	GuildID       string       `json:"guild_id,omitempty"`
	CategoryID    string       `json:"category_id,omitempty"`
	Name          string       `json:"name"`
	Topic         string       `json:"topic,omitempty"`
	Type          int          `json:"type"`
	Position      int          `json:"position"`
	NSFW          bool         `json:"nsfw,omitempty"`
	LastMessageID string       `json:"last_message_id,omitempty"`
	MessageCount  int          `json:"message_count,omitempty"`
	Threads       []ThreadInfo `json:"threads,omitempty"`
}

type ThreadInfo struct {
	ID               string `json:"id"`
	ParentID         string `json:"parent_id"`
	GuildID          string `json:"guild_id,omitempty"`
	Name             string `json:"name"`
	Type             int    `json:"type"`
	Archived         bool   `json:"archived,omitempty"`
	Locked           bool   `json:"locked,omitempty"`
	OwnerID          string `json:"owner_id,omitempty"`
	MessageCount     int    `json:"message_count,omitempty"`
	LastMessageID    string `json:"last_message_id,omitempty"`
	ArchiveTimestamp string `json:"archive_timestamp,omitempty"`
	CreatedAt        string `json:"created_at,omitempty"`
}

type AuthorInfo struct {
	ID          string `json:"id"`
	Username    string `json:"username"`
	GlobalName  string `json:"global_name,omitempty"`
	DisplayName string `json:"display_name,omitempty"`
	AvatarURL   string `json:"avatar_url,omitempty"`
	Bot         bool   `json:"bot,omitempty"`
	Webhook     bool   `json:"webhook,omitempty"`
}

func (a AuthorInfo) BestName() string {
	if a.DisplayName != "" {
		return a.DisplayName
	}
	if a.GlobalName != "" {
		return a.GlobalName
	}
	if a.Username != "" {
		return a.Username
	}
	return a.ID
}

type ScopeSpec struct {
	GuildID        string   `json:"guild_id,omitempty"`
	ChannelIDs     []string `json:"channel_ids,omitempty"`
	ThreadIDs      []string `json:"thread_ids,omitempty"`
	DMChannelIDs   []string `json:"dm_channel_ids,omitempty"`
	IncludeThreads bool     `json:"include_threads"`
}

type MappingSpec struct {
	Mode              string            `json:"mode"`
	TargetCategoryID  string            `json:"target_category_id,omitempty"`
	TargetChannelID   string            `json:"target_channel_id,omitempty"`
	ChannelOverrides  map[string]string `json:"channel_overrides,omitempty"`
	CategoryOverrides map[string]string `json:"category_overrides,omitempty"`
	DMCategoryName    string            `json:"dm_category_name,omitempty"`
}

type FilterSpec struct {
	AfterTS     string   `json:"after_ts,omitempty"`
	BeforeTS    string   `json:"before_ts,omitempty"`
	Has         []string `json:"has,omitempty"`
	HasMatch    string   `json:"has_match,omitempty"`
	Pinned      *bool    `json:"pinned,omitempty"`
	AuthorIDs   []string `json:"author_ids,omitempty"`
	MentionIDs  []string `json:"mention_ids,omitempty"`
	ExcludeBots bool     `json:"exclude_bots,omitempty"`
	Keyword     string   `json:"keyword,omitempty"`
	Domains     []string `json:"domains,omitempty"`
}

type ImportOptions struct {
	PreserveTimestamps  bool   `json:"preserve_timestamps"`
	PreserveThreads     bool   `json:"preserve_threads"`
	DownloadAttachments bool   `json:"download_attachments"`
	IncludeAuthorNames  bool   `json:"include_author_names"`
	IncludeReplyContext bool   `json:"include_reply_context"`
	SkipDuplicates      bool   `json:"skip_duplicates"`
	ExhaustiveScan      bool   `json:"exhaustive_scan"`
	MaxAttachmentMB     int    `json:"max_attachment_mb,omitempty"`
	UnfurlLinks         bool   `json:"unfurl_links,omitempty"`
	DownloadLinkedMedia bool   `json:"download_linked_media,omitempty"`
	ApplyRoutingRules   bool   `json:"apply_routing_rules,omitempty"`
	BatchTag            string `json:"batch_tag,omitempty"`
}

type SelectionSpec struct {
	Mode              string   `json:"mode"`
	IDs               []string `json:"ids,omitempty"`
	ExcludedAuthorIDs []string `json:"excluded_author_ids,omitempty"`
	ExcludedDomains   []string `json:"excluded_domains,omitempty"`
}

type NormalizedMessage struct {
	ID              string                 `json:"id"`
	Provider        string                 `json:"provider"`
	GuildID         string                 `json:"guild_id,omitempty"`
	ChannelID       string                 `json:"channel_id"`
	ChannelName     string                 `json:"channel_name,omitempty"`
	ParentChannelID string                 `json:"parent_channel_id,omitempty"`
	ThreadID        string                 `json:"thread_id,omitempty"`
	ThreadName      string                 `json:"thread_name,omitempty"`
	Author          AuthorInfo             `json:"author"`
	Content         string                 `json:"content"`
	RawContent      string                 `json:"raw_content,omitempty"`
	Timestamp       time.Time              `json:"timestamp"`
	EditedAt        *time.Time             `json:"edited_at,omitempty"`
	Pinned          bool                   `json:"pinned,omitempty"`
	MessageType     int                    `json:"message_type,omitempty"`
	Flags           int                    `json:"flags,omitempty"`
	SnowflakeLow22  uint32                 `json:"snowflake_low22,omitempty"`
	JumpURL         string                 `json:"jump_url,omitempty"`
	MentionIDs      []string               `json:"mention_ids,omitempty"`
	MentionRoleIDs  []string               `json:"mention_role_ids,omitempty"`
	MentionEveryone bool                   `json:"mention_everyone,omitempty"`
	Links           []string               `json:"links,omitempty"`
	Domains         []string               `json:"domains,omitempty"`
	Attachments     []NormalizedAttachment `json:"attachments,omitempty"`
	Embeds          []NormalizedEmbed      `json:"embeds,omitempty"`
	Stickers        []NormalizedSticker    `json:"stickers,omitempty"`
	Reactions       []NormalizedReaction   `json:"reactions,omitempty"`
	Poll            *NormalizedPoll        `json:"poll,omitempty"`
	ReplyTo         *NormalizedReplyRef    `json:"reply_to,omitempty"`
	Forwarded       bool                   `json:"forwarded,omitempty"`
}

type NormalizedPollAnswer struct {
	ID    int    `json:"id"`
	Text  string `json:"text"`
	Emoji string `json:"emoji,omitempty"`
	Votes int    `json:"votes,omitempty"`
}

type NormalizedPoll struct {
	Question    string                 `json:"question"`
	Answers     []NormalizedPollAnswer `json:"answers,omitempty"`
	TotalVotes  int                    `json:"total_votes,omitempty"`
	Finalized   bool                   `json:"finalized,omitempty"`
	MultiSelect bool                   `json:"multi_select,omitempty"`
	Expiry      string                 `json:"expiry,omitempty"`
}

type NormalizedAttachment struct {
	Ref              string     `json:"ref"`
	ID               string     `json:"id"`
	Filename         string     `json:"filename"`
	Size             int64      `json:"size,omitempty"`
	ContentType      string     `json:"content_type,omitempty"`
	Width            int        `json:"width,omitempty"`
	Height           int        `json:"height,omitempty"`
	DurationMs       int64      `json:"duration_ms,omitempty"`
	Waveform         []float32  `json:"waveform,omitempty"`
	Description      string     `json:"description,omitempty"`
	URL              string     `json:"url,omitempty"`
	BaseURL          string     `json:"base_url,omitempty"`
	LocalRelPath     string     `json:"local_rel_path,omitempty"`
	ZipEntryPath     string     `json:"zip_entry_path,omitempty"`
	ExpiresAt        *time.Time `json:"expires_at,omitempty"`
	MediaStatus      string     `json:"media_status"`
	RefreshAttempted bool       `json:"refresh_attempted,omitempty"`
}

type EmbedField struct {
	Name   string `json:"name"`
	Value  string `json:"value"`
	Inline bool   `json:"inline,omitempty"`
}

type NormalizedEmbed struct {
	Type        string       `json:"type,omitempty"`
	URL         string       `json:"url,omitempty"`
	Title       string       `json:"title,omitempty"`
	Description string       `json:"description,omitempty"`
	AuthorName  string       `json:"author_name,omitempty"`
	Provider    string       `json:"provider,omitempty"`
	Footer      string       `json:"footer,omitempty"`
	Fields      []EmbedField `json:"fields,omitempty"`
	ImageURL    string       `json:"image_url,omitempty"`
	ThumbURL    string       `json:"thumb_url,omitempty"`
	VideoURL    string       `json:"video_url,omitempty"`
	Domain      string       `json:"domain,omitempty"`
}

type NormalizedSticker struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	FormatType int    `json:"format_type,omitempty"`
	URL        string `json:"url,omitempty"`
}

type NormalizedReaction struct {
	Emoji   string `json:"emoji"`
	EmojiID string `json:"emoji_id,omitempty"`
	Count   int    `json:"count"`
}

type NormalizedReplyRef struct {
	MessageID  string `json:"message_id"`
	ChannelID  string `json:"channel_id,omitempty"`
	GuildID    string `json:"guild_id,omitempty"`
	AuthorID   string `json:"author_id,omitempty"`
	AuthorName string `json:"author_name,omitempty"`
	Excerpt    string `json:"excerpt,omitempty"`
}

type PageRequest struct {
	Scope         ScopeSpec     `json:"scope"`
	Filters       FilterSpec    `json:"filters"`
	Options       ImportOptions `json:"options"`
	Cursor        string        `json:"cursor,omitempty"`
	Limit         int           `json:"limit,omitempty"`
	SnapshotMaxID string        `json:"snapshot_max_id,omitempty"`
	MaxScanPages  int           `json:"max_scan_pages,omitempty"`
	ForCommit     bool          `json:"for_commit,omitempty"`
}

type PageResult struct {
	Items                 []NormalizedMessage   `json:"items"`
	NextCursor            string                `json:"next_cursor,omitempty"`
	HasMore               bool                  `json:"has_more"`
	TotalResults          *int                  `json:"total_results,omitempty"`
	TotalIsApproximate    bool                  `json:"total_is_approximate"`
	ScannedCount          int                   `json:"scanned_count"`
	PartialScan           bool                  `json:"partial_scan"`
	SnapshotMaxID         string                `json:"snapshot_max_id,omitempty"`
	IndexingRetryAfterMS  int64                 `json:"indexing_retry_after_ms,omitempty"`
	RateLimitRetryAfterMS int64                 `json:"rate_limit_retry_after_ms,omitempty"`
	QueryEngine           string                `json:"query_engine"`
	Threads               map[string]ThreadInfo `json:"threads,omitempty"`
	Warnings              []string              `json:"warnings,omitempty"`
}

type DownloadSource struct {
	Kind         string // "local" | "zip" | "remote"
	Root         *os.Root
	RootDir      string
	LocalRelPath string
	ZipPath      string
	ZipEntryPath string
	MaxBytes     int64
	URL          string
	Filename     string
	ContentType  string
	Size         int64
	Headers      http.Header
	HTTPClient   *http.Client
	Open         func(ctx context.Context) (io.ReadCloser, int64, string, error)
}
