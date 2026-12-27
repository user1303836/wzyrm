package model

import "time"

type Category struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	Icon      string    `json:"icon,omitempty"`
	Tint      string    `json:"tint,omitempty"`
	Position  int       `json:"position"`
	Collapsed bool      `json:"collapsed"`
	CreatedAt time.Time `json:"created_at"`
}

type Channel struct {
	ID            string         `json:"id"`
	Slug          string         `json:"slug"`
	OldSlug       string         `json:"old_slug,omitempty"` // Only on a slug-changing PATCH and its event.
	Name          string         `json:"name"`
	Icon          string         `json:"icon"`
	Tint          string         `json:"tint,omitempty"`
	CategoryID    *string        `json:"category_id,omitempty"`
	Position      int            `json:"position"`
	Kind          string         `json:"kind"`         // "stream" | "scratchpad"
	DefaultView   string         `json:"default_view"` // "stream" | "grid"
	DefaultTTLSec *int64         `json:"default_ttl_sec,omitempty"`
	Settings      map[string]any `json:"settings,omitempty"`
	LocalFolder   string         `json:"local_folder,omitempty"` // Owner-only channel detail.
	ItemCount     int            `json:"item_count"`
	PinnedCount   int            `json:"pinned_count"`
	Threads       []Thread       `json:"threads,omitempty"`
	CreatedAt     time.Time      `json:"created_at"`
}

type Thread struct {
	ID             string    `json:"id"`
	ChannelID      string    `json:"channel_id"`
	ParentItemID   *string   `json:"parent_item_id,omitempty"`
	Title          string    `json:"title"`
	Icon           string    `json:"icon"`
	Archived       bool      `json:"archived"`
	ItemCount      int       `json:"item_count"`
	CreatedAt      time.Time `json:"created_at"`
	LastActivityAt time.Time `json:"last_activity_at"`
}

type RoutingApplied struct {
	RuleName            string     `json:"rule_name"`
	OriginalChannelSlug string     `json:"original_channel_slug"`
	OriginalChannelID   string     `json:"original_channel_id"`
	OriginalExpiresAt   *time.Time `json:"original_expires_at,omitempty"`
	AddedTags           []string   `json:"added_tags"`
}

type Item struct {
	ID            string         `json:"id"`
	Seq           int64          `json:"seq"`
	ChannelID     string         `json:"channel_id"`
	ChannelSlug   string         `json:"channel_slug,omitempty"`
	ThreadID      *string        `json:"thread_id,omitempty"`
	AuthorKind    string         `json:"author_kind"` // "user" | "agent" | "plugin" | "webhook"
	AuthorName    string         `json:"author_name"`
	ActorID       string         `json:"actor_id,omitempty"`
	SourceDevice  string         `json:"source_device,omitempty"`
	Body          string         `json:"body"`
	Pinned        bool           `json:"pinned"`
	PinnedAt      *time.Time     `json:"pinned_at,omitempty"`
	PinnedBy      string         `json:"pinned_by,omitempty"`
	ExpiresAt     *time.Time     `json:"expires_at,omitempty"`
	Metadata      map[string]any `json:"metadata,omitempty"`
	CreatedAt     time.Time      `json:"created_at"`
	UpdatedAt     time.Time      `json:"updated_at"`
	DeletedAt     *time.Time     `json:"deleted_at,omitempty"`
	Attachments   []Attachment   `json:"attachments,omitempty"`
	Links         []LinkEmbed    `json:"links,omitempty"`
	Tags          []Tag          `json:"tags,omitempty"`
	Refs          []ItemRef      `json:"refs,omitempty"`
	ReplyThreadID *string        `json:"reply_thread_id,omitempty"`
	ReplyCount    int            `json:"reply_count,omitempty"`

	RoutingApplied       *RoutingApplied `json:"routing_applied,omitempty"`
	MatchContext         *MatchContext   `json:"match_context,omitempty"`
	MatchedAttachmentIDs []string        `json:"matched_attachment_ids,omitempty"`
	Similarity           *Similarity     `json:"similarity,omitempty"`
	LastUsed             *AssetUsage     `json:"last_used,omitempty"`
}

type AssetUsage struct {
	AttachmentID string    `json:"attachment_id,omitempty"`
	Action       string    `json:"action"`
	SourceDevice string    `json:"source_device"`
	UsedAt       time.Time `json:"used_at"`
}

type UsageFilter struct {
	After        time.Time
	Action       string
	PerAsset     bool
	ReadChannels []string
}

type TranscriptCue struct {
	StartMs int64  `json:"start_ms"`
	Text    string `json:"text"`
}

// Highlight offsets count Unicode code points in the snippet, end exclusive.
type Highlight struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

type MatchContext struct {
	Source       string      `json:"source"`
	Label        string      `json:"label"`
	Snippet      string      `json:"snippet"`
	Highlights   []Highlight `json:"highlights"`
	AttachmentID string      `json:"attachment_id,omitempty"`
	LinkID       string      `json:"link_id,omitempty"`
	URL          string      `json:"url,omitempty"`
	TimestampMs  *int64      `json:"timestamp_ms,omitempty"`
}

type Similarity struct {
	AttachmentID string  `json:"attachment_id"`
	Exact        bool    `json:"exact"`
	Distance     float64 `json:"distance"`
}

type ImageSignature struct {
	BlobHash string   `json:"blob_hash"`
	DHash    string   `json:"dhash"`
	Colors   []string `json:"dominant_colors"`
}

type Attachment struct {
	ID             string    `json:"id"`
	ItemID         string    `json:"item_id"`
	Kind           string    `json:"kind"`            // "image" | "video" | "audio" | "document" | "file"
	StorageMode    string    `json:"storage_mode"`    // "managed" | "cow_clone" | "linked"
	StorageBackend string    `json:"storage_backend"` // "local" | "s3"
	BlobHash       string    `json:"blob_hash,omitempty"`
	LinkedPath     string    `json:"linked_path,omitempty"`
	LocalPath      string    `json:"local_path,omitempty"` // Opt-in listing, on the hub filesystem.
	SourceOffline  bool      `json:"source_offline,omitempty"`
	Filename       string    `json:"filename"`
	MimeType       string    `json:"mime_type"`
	SizeBytes      int64     `json:"size_bytes"`
	Width          *int      `json:"width,omitempty"`
	Height         *int      `json:"height,omitempty"`
	DurationMs     *int64    `json:"duration_ms,omitempty"`
	SampleRate     *int      `json:"sample_rate,omitempty"`
	BitDepth       *int      `json:"bit_depth,omitempty"`
	AudioChannels  *int      `json:"audio_channels,omitempty"`
	ThumbPath      string    `json:"-"`
	ThumbURL       string    `json:"thumb_url,omitempty"`
	PreviewURL     string    `json:"preview_url,omitempty"`
	SpritePath     string    `json:"-"`
	SpriteURL      string    `json:"sprite_url,omitempty"`
	SpriteFrames   *int      `json:"sprite_frames,omitempty"`
	ContentURL     string    `json:"content_url"`
	Waveform       []float32      `json:"waveform,omitempty"`
	ExtractedText  string         `json:"extracted_text,omitempty"`
	Tags           []Tag          `json:"tags,omitempty"`
	Metadata       map[string]any `json:"metadata,omitempty"`
	CreatedAt      time.Time      `json:"created_at"`
}

type LinkMedia struct {
	URL         string `json:"url"`
	BlobHash    string `json:"-"`
	BlobURL     string `json:"blob_url"`
	MimeType    string `json:"mime_type,omitempty"`
	Width       int    `json:"width,omitempty"`
	Height      int    `json:"height,omitempty"`
	SizeBytes   int64  `json:"size_bytes,omitempty"`
	Transparent bool   `json:"transparent"`
}

type ArticleOmission struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"` // canvas | interactive_chart | embed | video | audio | svg_failed | image_failed | truncated
	Label     string `json:"label,omitempty"`
	SourceURL string `json:"source_url,omitempty"`
	Reason    string `json:"reason,omitempty"`
}

type LinkEmbed struct {
	ID              string            `json:"id"`
	ItemID          string            `json:"item_id"`
	URL             string            `json:"url"`
	CanonicalURL    string            `json:"canonical_url,omitempty"`
	Domain          string            `json:"domain"`
	Title           string            `json:"title,omitempty"`
	Description     string            `json:"description,omitempty"`
	ImageBlobHash   string            `json:"-"`
	ImageURL        string            `json:"image_url,omitempty"`
	FaviconHash     string            `json:"-"`
	FaviconURL      string            `json:"favicon_url,omitempty"`
	ArticleMarkdown string            `json:"article_markdown,omitempty"`
	ArticleText     string            `json:"article_text,omitempty"`
	ArchiveVersion  int               `json:"archive_version,omitempty"`
	CaptureMode     string            `json:"capture_mode,omitempty"`
	VisualBundleURL string            `json:"visual_bundle_url,omitempty"`
	VisualStyleURL  string            `json:"visual_style_url,omitempty"`
	Media           []LinkMedia       `json:"media,omitempty"`
	MediaHydrated   bool              `json:"media_hydrated,omitempty"`
	Omissions       []ArticleOmission `json:"omissions,omitempty"`
	Status          string            `json:"status"` // "pending" | "ready" | "failed"
	CreatedAt       time.Time         `json:"created_at"`
}

type Tag struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Source string `json:"source"` // "manual" | "auto" | "plugin"
	Count  int    `json:"count,omitempty"`
}

type ItemRef struct {
	SourceItemID string `json:"source_item_id"`
	TargetItemID string `json:"target_item_id"`
	Relation     string `json:"relation"` // "embed" | "reply" | "derived"
	Position     int    `json:"position"`
	Target       *Item  `json:"target,omitempty"`
}

type UploadSession struct {
	ID            string    `json:"id"`
	Filename      string    `json:"filename"`
	MimeType      string    `json:"mime_type"`
	TotalSize     int64     `json:"total_size"`
	ReceivedBytes int64     `json:"received_bytes"`
	TempPath      string    `json:"-"`
	SHA256        string    `json:"sha256,omitempty"`
	Status        string    `json:"status"` // "open" | "complete" | "aborted"
	CreatedAt     time.Time `json:"created_at"`
}

type APIToken struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Prefix     string     `json:"prefix"`
	Scopes     []string   `json:"scopes"`
	ActorID    string     `json:"actor_id"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt *time.Time `json:"last_used_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

type Event struct {
	ClientID  string    `json:"client_id,omitempty"`
	Replayed  bool      `json:"replayed,omitempty"`
	Restored  bool      `json:"restored,omitempty"`
	Seq       int64     `json:"seq"`
	Type      string    `json:"type"`
	ChannelID string    `json:"channel_id,omitempty"`
	ThreadID  *string   `json:"thread_id,omitempty"`
	ItemID    string    `json:"item_id,omitempty"`
	ActorID   string    `json:"actor_id,omitempty"`
	Timestamp time.Time `json:"timestamp"`
	Payload   any       `json:"payload,omitempty"`
}

type SearchQuery struct {
	Text                string
	Types               []string // image, video, audio, document, file, link, note, tab_dump
	ChannelSlugs        []string
	AllowedChannelSlugs []string // exact authorization boundary; never redirect-resolved
	Tags                []string
	Domains      []string
	URL          string
	Usage        *UsageFilter
	Extensions   []string
	From         string // device or author
	Device       string
	PinnedOnly   *bool
	After        *time.Time
	Before       *time.Time

	Color               string
	Orientation         string
	Screenshot          bool
	MinDurationMs       *int64
	MaxDurationMs       *int64
	SimilarTo           *ImageSignature
	ExcludeAttachmentID string

	OldestFirst bool
	NewestFirst bool
	Limit       int
	Offset      int
}

type ViewDateFilter struct {
	Mode   string `json:"mode"`
	From   string `json:"from,omitempty"`
	To     string `json:"to,omitempty"`
	Preset string `json:"preset,omitempty"`
}

type ViewFileSort struct {
	Key string `json:"key"`
	Dir string `json:"dir"`
}

type ViewFileFilter struct {
	Filename  string  `json:"filename,omitempty"`
	Extension *string `json:"extension,omitempty"`
}

type SavedViewState struct {
	ViewMode        string          `json:"view_mode,omitempty"`
	TypeFilter      string          `json:"type_filter,omitempty"`
	DateFilter      *ViewDateFilter `json:"date_filter,omitempty"`
	Sort            string          `json:"sort,omitempty"`
	GridDensity     string          `json:"grid_density,omitempty"`
	ContactLayout   string          `json:"contact_layout,omitempty"`
	ContactSpacing  string          `json:"contact_spacing,omitempty"`
	TileSize        *int            `json:"tile_size,omitempty"`
	GroupByDate     *bool           `json:"group_by_date,omitempty"`
	StackDuplicates *bool           `json:"stack_duplicates,omitempty"`
	FilesFilter     *ViewFileFilter `json:"files_filter,omitempty"`
	FilesSort       *ViewFileSort   `json:"files_sort,omitempty"`
}

type SavedView struct {
	ID        string          `json:"id"`
	Name      string          `json:"name"`
	Icon      string          `json:"icon"`
	Query     string          `json:"query"`
	ViewState *SavedViewState `json:"view_state,omitempty"`
	Position  int             `json:"position"`
	CreatedAt time.Time       `json:"created_at"`
}

type RoutingRule struct {
	ID                string    `json:"id"`
	Name              string    `json:"name"`
	Enabled           bool      `json:"enabled"`
	Priority          int       `json:"priority"`
	MatchChannel      string    `json:"match_channel"`
	MatchDomain       string    `json:"match_domain"`
	MatchKind         string    `json:"match_kind"`
	MatchExt          string    `json:"match_ext"`
	MatchContains     string    `json:"match_contains"`
	ActionChannelSlug string    `json:"action_channel_slug"`
	ActionAddTags     []string  `json:"action_add_tags"`
	CreatedAt         time.Time `json:"created_at"`
}

type Share struct {
	ID            string       `json:"id"`
	Token         string       `json:"token"`
	URL           string       `json:"url"`
	ItemIDs       []string     `json:"item_ids"`
	AttachmentIDs []string     `json:"attachment_ids"`
	IncludePost   bool         `json:"include_post"`
	IncludeBody   bool         `json:"include_body"`
	Live          bool         `json:"live"`
	Snapshot      []SharedItem `json:"-"`
	Title         string       `json:"title"`
	CreatedBy     string       `json:"created_by,omitempty"`
	ExpiresAt     time.Time    `json:"expires_at"`
	RevokedAt     *time.Time   `json:"revoked_at,omitempty"`
	CreatedAt     time.Time    `json:"created_at"`
}

// Only recipient-visible fields and file identities belong in a snapshot.
type SharedItem struct {
	ID          string             `json:"id"`
	Body        string             `json:"body"`
	CreatedAt   time.Time          `json:"created_at"`
	Attachments []SharedAttachment `json:"attachments,omitempty"`
	Links       []SharedLink       `json:"links,omitempty"`
}

type SharedAttachment struct {
	ID         string    `json:"id"`
	Kind       string    `json:"kind"`
	Filename   string    `json:"filename"`
	MimeType   string    `json:"mime_type"`
	SizeBytes  int64     `json:"size_bytes"`
	BlobHash   string    `json:"blob_hash,omitempty"`
	CreatedAt  time.Time `json:"created_at"`
	LinkedPath string    `json:"-"`
	LinkedHash string    `json:"linked_hash,omitempty"`
}

type SharedLink struct {
	URL         string `json:"url"`
	Domain      string `json:"domain"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description,omitempty"`
}

type PlatformInfo struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Enabled     bool   `json:"enabled"`
	NeedsYtdlp  bool   `json:"needs_ytdlp"`
	HasFallback bool   `json:"has_fallback"`
}

type CustomTheme struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Author      string    `json:"author,omitempty"`
	Appearance  string    `json:"appearance"`
	Description string    `json:"description,omitempty"`
	Swatches    []string  `json:"swatches,omitempty"`
	CSSURL      string    `json:"css_url"`
	Revision    string    `json:"revision,omitempty"`
	SizeBytes   int64     `json:"size_bytes"`
	UpdatedAt   time.Time `json:"updated_at"`
}

type WorkspaceBootstrap struct {
	LatestSeq         int64             `json:"latest_seq"`
	Categories        []Category        `json:"categories"`
	Channels          []Channel         `json:"channels"`
	ChannelRedirects  *ChannelRedirects `json:"channel_redirects,omitempty"`
	Tags              []Tag             `json:"tags"`
	Views             []SavedView       `json:"views"`
	Rules             []RoutingRule     `json:"rules"`
	CustomThemes      []CustomTheme     `json:"custom_themes,omitempty"`
	CustomThemesError bool              `json:"custom_themes_error,omitempty"`
	Prefs             map[string]any    `json:"prefs"`
	Status            *SystemStatus     `json:"status,omitempty"`
	ServerInfo        ServerInfo        `json:"server_info"`
}

type ChannelRedirects struct {
	ByID   map[string]string `json:"by_id"`
	BySlug map[string]string `json:"by_slug"`
}

type MergedChannelRef struct {
	ID   string `json:"id"`
	Slug string `json:"slug"`
	Name string `json:"name"`
}

type MergeSourceSummary struct {
	ID                 string `json:"id"`
	Slug               string `json:"slug"`
	Name               string `json:"name"`
	Icon               string `json:"icon"`
	Tint               string `json:"tint,omitempty"`
	TopLevelItems      int    `json:"top_level_items"`
	ReplyItems         int    `json:"reply_items"`
	Threads            int    `json:"threads"`
	ArchivedThreads    int    `json:"archived_threads"`
	PinnedItems        int    `json:"pinned_items"`
	DeletedItems       int    `json:"deleted_items"`
	DeletedAttachments int    `json:"deleted_attachments"`
	Attachments        int    `json:"attachments"`
	DefaultTTLSec      *int64 `json:"default_ttl_sec,omitempty"`
}

type MergeCounts struct {
	TopLevelItems               int `json:"top_level_items"`
	ReplyItems                  int `json:"reply_items"`
	TotalLiveItems              int `json:"total_live_items"`
	Threads                     int `json:"threads"`
	ArchivedThreads             int `json:"archived_threads"`
	PinnedItems                 int `json:"pinned_items"`
	DeletedItems                int `json:"deleted_items"`
	DeletedAttachments          int `json:"deleted_attachments"`
	Attachments                 int `json:"attachments"`
	IncomingRefs                int `json:"incoming_refs"`
	OutgoingRefs                int `json:"outgoing_refs"`
	InternalRefs                int `json:"internal_refs"`
	SavedViewsUpdated           int `json:"saved_views_updated"`
	RoutingRulesUpdated         int `json:"routing_rules_updated"`
	OfflinePinsMigrated         int `json:"offline_pins_migrated"`
	EphemeralItemsMadePermanent int `json:"ephemeral_items_made_permanent"`
}

type MergeChannelsPreview struct {
	Sources             []MergeSourceSummary `json:"sources"`
	Counts              MergeCounts          `json:"counts"`
	TargetName          string               `json:"target_name"`
	TargetSlug          string               `json:"target_slug"`
	ReusingChannelID    *string              `json:"reusing_channel_id,omitempty"`
	TargetDefaultTTLSec *int64               `json:"target_default_ttl_sec,omitempty"`
	HasEphemeralSources bool                 `json:"has_ephemeral_sources"`
	NameValid           bool                 `json:"name_valid"`
	NameError           string               `json:"name_error,omitempty"`
	ConflictChannelID   string               `json:"conflict_channel_id,omitempty"`
	ConflictChannelSlug string               `json:"conflict_channel_slug,omitempty"`
}

type ChannelMergedPayload struct {
	TargetChannel       Channel            `json:"target_channel"`
	MergedChannels      []MergedChannelRef `json:"merged_channels"`
	SourceIDs           []string           `json:"source_ids"`
	SourceSlugs         []string           `json:"source_slugs"`
	RemovedChannelIDs   []string           `json:"removed_channel_ids"`
	RemovedChannelSlugs []string           `json:"removed_channel_slugs"`
	ReusedTargetID      bool               `json:"reused_target_id"`
	Counts              MergeCounts        `json:"counts"`
}

type MergeChannelsResult struct {
	ChannelMergedPayload
	Seq int64 `json:"seq"`
}

type ServerInfo struct {
	Version                 string `json:"version"`
	LibraryID               string `json:"library_id"`
	StorageBackend          string `json:"storage_backend"`
	TailscaleMode           string `json:"tailscale_mode"`
	FFmpegEnabled           bool   `json:"ffmpeg_enabled"`
	YtdlpEnabled            bool   `json:"ytdlp_enabled"`
	AutoDownloadMedia       bool   `json:"auto_download_media"`
	AutoDownloadDirectFiles bool   `json:"auto_download_direct_files"`
	AutoDownloadXMedia      bool   `json:"auto_download_x_media"`
	ActorID                 string `json:"actor_id,omitempty"`
}

type OfflinePin struct {
	TargetKind string    `json:"target_kind"` // attachment | item | channel
	TargetID   string    `json:"target_id"`
	CreatedAt  time.Time `json:"created_at"`
}

type Device struct {
	ID         string     `json:"id"`
	Name       string     `json:"name"`
	Kind       string     `json:"kind"` // desktop | android | ios | web
	Platform   string     `json:"platform,omitempty"`
	CreatedAt  time.Time  `json:"created_at"`
	LastSeenAt *time.Time `json:"last_seen_at,omitempty"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
}

type PairingSession struct {
	ID             string    `json:"id"`
	VerifyCode     string    `json:"verify_code"`
	Status         string    `json:"status"` // waiting | requested | approved | denied | claimed | expired
	DeviceName     string    `json:"device_name,omitempty"`
	DeviceKind     string    `json:"device_kind,omitempty"`
	DevicePlatform string    `json:"device_platform,omitempty"`
	IssuedDeviceID string    `json:"issued_device_id,omitempty"`
	ExpiresAt      time.Time `json:"expires_at"`
	CreatedAt      time.Time `json:"created_at"`
}

// State groups the wire-compatible pairing statuses into user-visible steps.
func (p PairingSession) State() string {
	switch p.Status {
	case "requested":
		return "waiting"
	case "claimed":
		return "connected"
	default:
		return p.Status
	}
}

type TailscaleStatus struct {
	Mode           string  `json:"mode"`
	Installed      bool    `json:"installed"`
	Connected      bool    `json:"connected"`
	DNSName        string  `json:"dns_name"`
	TailnetName    string  `json:"tailnet_name"`
	ServeActive    bool    `json:"serve_active"`
	ServeVerified  bool    `json:"serve_verified"`
	ServeURL       string  `json:"serve_url"`
	FunnelActive   bool    `json:"funnel_active"`
	ShareURL       *string `json:"share_url,omitempty"`
	AuthURL        string  `json:"auth_url,omitempty"`
	EmbeddedActive bool    `json:"embedded_active,omitempty"`
	Issue          string  `json:"issue,omitempty"`
	SelfIP         string  `json:"-"`
}

type StorageStatus struct {
	Backend       string `json:"backend"`
	BlobDir       string `json:"blob_dir"`
	VolumeID      string `json:"volume_id,omitempty"`
	VolumeLabel   string `json:"volume_label,omitempty"`
	Available     bool   `json:"available"`
	OfflineReason string `json:"offline_reason,omitempty"`
	SpooledCount  int64  `json:"spooled_count"`
	SpooledBytes  int64  `json:"spooled_bytes"`
	FreeBytes     int64  `json:"free_bytes"`
	TotalBlobs    int64  `json:"total_blobs"`
	TotalBytes    int64  `json:"total_bytes"`
	ViewsMirror   bool   `json:"views_mirror"`
	CoWEnabled    bool   `json:"cow_enabled"`
}

type HubNetworkStatus struct {
	ServerRole     string `json:"server_role,omitempty"`
	Listen         string `json:"listen"`
	ShareBaseURL   string `json:"share_base_url,omitempty"`
	LANURL         string `json:"lan_url,omitempty"`
	ShareSnapshots bool   `json:"share_snapshots"`
}

type HubStatus struct {
	HubNetworkStatus
	Version                 string          `json:"version"`
	HostName                string          `json:"host_name"`
	LibraryID               string          `json:"library_id"`
	RelocatedTo             string          `json:"relocated_to,omitempty"`
	DataDir                 string          `json:"data_dir"`
	UptimeSec               int64           `json:"uptime_sec"`
	FFmpegEnabled           bool            `json:"ffmpeg_enabled"`
	FFmpegManaged           bool            `json:"ffmpeg_managed"`
	FFmpegInstalling        bool            `json:"ffmpeg_installing"`
	FFmpegPath              string          `json:"ffmpeg_path"`
	FFprobePath             string          `json:"ffprobe_path"`
	YtdlpEnabled            bool            `json:"ytdlp_enabled"`
	YtdlpManaged            bool            `json:"ytdlp_managed"`
	YtdlpVersion            string          `json:"ytdlp_version"`
	YtdlpInstalling         bool            `json:"ytdlp_installing"`
	YtdlpPath               string          `json:"ytdlp_path"`
	JSRuntimeEnabled        bool            `json:"js_runtime_enabled"`
	JSRuntimeName           string          `json:"js_runtime_name,omitempty"`
	JSRuntimeManaged        bool            `json:"js_runtime_managed"`
	JSRuntimePath           string          `json:"js_runtime_path,omitempty"`
	MediaToolsReady         bool            `json:"media_tools_ready"`
	MediaToolsInstalling    bool            `json:"media_tools_installing"`
	AutoDownloadMedia       bool            `json:"auto_download_media"`
	AutoDownloadDirectFiles bool            `json:"auto_download_direct_files"`
	AutoDownloadXMedia      bool            `json:"auto_download_x_media"`
	MediaPlatforms          map[string]bool `json:"media_platforms"`
	SupportedPlatforms      []PlatformInfo  `json:"supported_platforms"`
	MaxDownloadMB           int64           `json:"max_download_mb"`
	AutoTagEnabled          bool            `json:"auto_tag_enabled"`
	AutoTagMax              int             `json:"auto_tag_max"`
	AutoTagVocabularyOnly   bool            `json:"auto_tag_vocabulary_only"`
	AutoTagProvider         string          `json:"auto_tag_provider"`
	ItemCount               int64           `json:"item_count"`
	ChannelCount            int64           `json:"channel_count"`
	PinnedCount             int64           `json:"pinned_count"`
}

type SystemStatus struct {
	Tailscale TailscaleStatus `json:"tailscale"`
	Storage   StorageStatus   `json:"storage"`
	Hub       HubStatus       `json:"hub"`
}
