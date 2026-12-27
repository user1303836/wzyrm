import type { CustomThemeMeta, ThemeMode } from './theme';
import type { DateFilterValue } from './dateFilter';

export interface Category {
  id: string;
  name: string;
  icon?: string;
  tint?: string;
  position: number;
  collapsed: boolean;
  created_at: string;
}

export interface Thread {
  id: string;
  channel_id: string;
  parent_item_id?: string | null;
  title: string;
  icon: string;
  archived: boolean;
  item_count: number;
  created_at: string;
  last_activity_at: string;
}

export interface Channel {
  id: string;
  slug: string;
  name: string;
  icon: string;
  tint?: string;
  category_id?: string | null;
  position: number;
  kind: 'stream' | 'scratchpad';
  local_folder?: string;
  default_view: 'stream' | 'grid' | 'semantic';
  default_ttl_sec?: number | null;
  item_count: number;
  pinned_count?: number;
  threads?: Thread[];
  created_at: string;
}

export interface AttachmentMetadata {
  source_platform?: string;
  source_link_id?: string;
  source_position?: number;
  source_title?: string;
  source_creator?: string;
  source_detail?: string;
  source_license?: string;
  alt_text?: string;
  dhash?: string;
  bpm?: number;
  key?: string;
  extension?: string;
  friendly_type?: string;
  format?: string;
  dominant_colors?: string[];
  audio_codec?: string;
  video_codec?: string;
  sample_rate?: number;
  channels?: number;
  bit_depth?: number;
  bitrate?: number;
  fps?: number;
  frame_rate?: string;
  pixel_format?: string;
  container?: string;
  [key: string]: unknown;
}

export interface Attachment {
  id: string;
  item_id: string;
  kind: 'image' | 'video' | 'audio' | 'document' | 'file';
  storage_mode: 'managed' | 'cow_clone' | 'linked';
  storage_backend: 'local' | 's3';
  blob_hash?: string;
  linked_path?: string;
  source_offline?: boolean;
  filename: string;
  mime_type: string;
  size_bytes: number;
  width?: number;
  height?: number;
  duration_ms?: number;
  sample_rate?: number;
  bit_depth?: number;
  audio_channels?: number;
  thumb_url?: string;
  preview_url?: string;
  sprite_url?: string;
  sprite_frames?: number;
  content_url: string;
  waveform?: number[];
  extracted_text?: string;
  tags?: Tag[];
  metadata?: AttachmentMetadata;
  created_at: string;
}

export interface LinkMedia {
  url: string;
  blob_url: string;
  mime_type?: string;
  width?: number;
  height?: number;
  size_bytes?: number;
  transparent?: boolean;
}

export interface ArticleVisualAttr {
  name: string;
  value: string;
}

export interface ArticleVisualThemeHooks {
  dark_attrs?: ArticleVisualAttr[];
  light_attrs?: ArticleVisualAttr[];
  dark_classes?: string[];
  light_classes?: string[];
}

export interface ArticleVisualAncestor {
  tag: string;
  ns?: 'html' | 'svg' | 'math';
  attrs?: Record<string, string>;
}

export interface ArticleVisualAssetRef {
  original_url: string;
  mime_type?: string;
  width?: number;
  height?: number;
}

export type ArticleVisualNode =
  | { text: string }
  | {
      tag: string;
      ns?: 'html' | 'svg' | 'math';
      attrs?: Record<string, string>;
      children?: ArticleVisualNode[];
    };

export interface ArticleVisualCapsule {
  id: string;
  kind?: string;
  alt?: string;
  ancestors?: ArticleVisualAncestor[];
  html?: string;
  root?: ArticleVisualNode;
  width?: number;
  height?: number;
  has_dark_css?: boolean;
  assets?: Record<string, ArticleVisualAssetRef>;
}

export interface ArticleVisualBundle {
  schema: 'wzyrm.visual_bundle.v1' | string;
  style_blob_url?: string;
  theme_support?: 'dual' | 'light_only' | 'dark_only' | 'unknown' | string;
  theme_hooks?: ArticleVisualThemeHooks;
  html_attrs?: Record<string, string>;
  body_attrs?: Record<string, string>;
  stylesheets?: string[];
  capsules: Record<string, ArticleVisualCapsule>;
}

export type ArticleOmissionKind =
  | 'canvas'
  | 'interactive_chart'
  | 'embed'
  | 'video'
  | 'audio'
  | 'svg_failed'
  | 'image_failed'
  | 'truncated';

export interface ArticleOmission {
  id: string;
  kind: ArticleOmissionKind;
  label?: string;
  source_url?: string;
  reason?: string;
}

export interface LinkEmbed {
  id: string;
  item_id: string;
  url: string;
  canonical_url?: string;
  domain: string;
  site_name?: string;
  title?: string;
  description?: string;
  image_url?: string;
  favicon_url?: string;
  article_markdown?: string;
  article_text?: string;
  media?: LinkMedia[];
  media_hydrated?: boolean;
  omissions?: ArticleOmission[];
  archive_version?: number;
  capture_mode?: '' | 'static' | 'browser' | string;
  visual_bundle_url?: string;
  visual_style_url?: string;
  status: 'pending' | 'ready' | 'failed';
  created_at: string;
}

export interface Tag {
  id: string;
  name: string;
  source?: string;
  count?: number;
}

export interface ItemRef {
  source_item_id: string;
  target_item_id: string;
  relation: string;
  position: number;
  target?: Item;
}

export interface MatchContext {
  source: 'transcript' | 'ocr' | 'article' | 'body' | 'filename' | 'tag' | 'link' | 'title';
  label: string;
  snippet: string;
  highlights: { start: number; end: number }[];
  attachment_id?: string;
  link_id?: string;
  url?: string;
  timestamp_ms?: number;
}

export interface ImageSignature {
  blob_hash: string;
  dhash: string;
  dominant_colors: string[] | null;
}

export type TrashKind = 'item' | 'attachment';

export interface TrashEntry {
  kind: TrashKind;
  id: string;
  item_id: string;
  channel_id: string;
  channel_slug: string;
  body?: string;
  filename?: string;
  file_count?: number;
  parent_deleted?: boolean;
  deleted_at: string;
}

export interface ItemsPage {
  items: Item[];
  total_count: number | null;
  archive_count: number | null;
  has_older: boolean;
  has_newer: boolean;
}

export type UsageAction = 'drag' | 'copy' | 'download' | 'share' | 'open_with';

export interface AssetUsage {
  attachment_id?: string;
  action: UsageAction;
  source_device: string;
  used_at: string;
}

export interface Item {
  routing_applied?: {
    rule_name: string;
    original_channel_slug: string;
    original_channel_id: string;
    original_expires_at?: string;
    added_tags: string[];
  };
  id: string;
  seq: number;
  channel_id: string;
  channel_slug?: string;
  thread_id?: string | null;
  author_kind: 'user' | 'agent' | 'plugin' | 'webhook';
  author_name: string;
  actor_id?: string;
  source_device?: string;
  body: string;
  pinned: boolean;
  pinned_at?: string | null;
  pinned_by?: string;
  expires_at?: string | null;
  metadata?: Record<string, unknown>;
  created_at: string;
  updated_at: string;
  attachments?: Attachment[];
  links?: LinkEmbed[];
  tags?: Tag[];
  refs?: ItemRef[];
  reply_thread_id?: string | null;
  reply_count?: number;
  match_context?: MatchContext;
  last_used?: AssetUsage;
  deleted_at?: string;
  matched_attachment_ids?: string[];
  similarity?: { attachment_id: string; exact: boolean; distance: number };
  // Client-only state for offline capture queue
  _queued?: boolean;
  _queueId?: string;
  _queueState?: QueuedDropState;
  _queueError?: string;
}

export interface ItemsAround {
  anchor: Item;
  items: Item[];
  window_sec: number;
  before_count: number;
  after_count: number;
  has_earlier: boolean;
  has_later: boolean;
}

export interface PluginAction {
  plugin: string;
  id: string;
  label: string;
  description?: string;
  scope: 'channel' | 'thread' | 'item';
}

export type TypeFilter = 'all' | 'image' | 'video' | 'audio' | 'link' | 'file' | 'document' | 'other' | 'tab_dump' | 'note';
export type SearchSort = 'newest' | 'oldest' | 'relevance';
export type GridDensity = 'compact' | 'standard' | 'large';

export interface SavedViewState {
  view_mode?: 'stream' | 'grid' | 'list' | 'semantic';
  type_filter?: TypeFilter;
  date_filter?: DateFilterValue | null;
  sort?: SearchSort;
  grid_density?: GridDensity;
  contact_layout?: 'square' | 'justified';
  contact_spacing?: 'tight' | 'comfortable';
  tile_size?: number;
  group_by_date?: boolean;
  stack_duplicates?: boolean;
  files_filter?: { filename?: string; extension?: string };
  files_sort?: { key: 'name' | 'kind' | 'size' | 'channel' | 'saved'; dir: 'asc' | 'desc' };
}

export interface SavedView {
  id: string;
  name: string;
  icon?: string;
  query: string;
  view_state?: SavedViewState;
  position: number;
  created_at: string;
}

export interface RoutingRule {
  id: string;
  name: string;
  enabled: boolean;
  priority: number;
  match_channel?: string;
  match_domain?: string;
  match_kind?: string;
  match_ext?: string;
  match_contains?: string;
  action_channel_slug?: string;
  action_add_tags?: string[];
  created_at: string;
}

export interface ShareLink {
  id: string;
  token: string;
  url?: string;
  item_ids: string[];
  attachment_ids?: string[];
  include_post?: boolean;
  include_body?: boolean;
  live: boolean;
  title?: string;
  created_by?: string;
  expires_at: string;
  revoked_at?: string | null;
  created_at: string;
}

export interface MediaDownloaderStatus {
  enabled: boolean;
  ytdlp_enabled: boolean;
  max_download_mb?: number;
  platforms?: Record<string, boolean>;
  supported_platforms?: string[];
}

export interface ServerInfo {
  version: string;
  library_id?: string;
  storage_backend: string;
  tailscale_mode: string;
  ffmpeg_enabled: boolean;
  ytdlp_enabled?: boolean;
  auto_download_x_media?: boolean;
  auto_download_media?: boolean;
  auto_download_direct_files?: boolean;
  actor_id?: string;
}

export interface TailscaleStatus {
  mode: string;
  installed: boolean;
  connected: boolean;
  dns_name?: string;
  tailnet_name?: string;
  serve_active: boolean;
  serve_verified?: boolean;
  serve_url?: string;
  funnel_active?: boolean;
  share_url?: string;
  auth_url?: string;
  embedded_active?: boolean;
  issue?: 'https_disabled' | 'starting' | 'network' | 'listener_failed' | 'cert_pending' | 'cert_failed';
}

export interface StorageStatus {
  backend: string;
  blob_dir?: string;
  volume_id?: string;
  volume_label?: string;
  available?: boolean;
  offline_reason?: string;
  spooled_count?: number;
  spooled_bytes?: number;
  free_bytes?: number;
  total_blobs: number;
  total_bytes: number;
  views_mirror?: boolean;
  cow_enabled: boolean;
}

export interface StorageReconnectResponse {
  available: boolean;
  volume_id?: string;
  volume_label?: string;
  offline_reason?: string;
  flushed_count?: number;
  flushed_bytes?: number;
  spooled_count?: number;
  spooled_bytes?: number;
  storage?: StorageStatus;
}

export interface SupportedPlatformStatus {
  id: string;
  label: string;
  enabled: boolean;
  needs_ytdlp: boolean;
  has_fallback: boolean;
}

export interface HubRuntimeStatus {
  version: string;
  host_name?: string;
  library_id?: string;
  listen: string;
  share_base_url?: string;
  lan_url?: string;
  share_snapshots?: boolean;
  data_dir?: string;
  uptime_sec: number;
  ffmpeg_managed?: boolean;
  ffmpeg_installing?: boolean;
  ffmpeg_path?: string;
  ffprobe_path?: string;
  ffmpeg_enabled: boolean;
  ytdlp_enabled?: boolean;
  ytdlp_managed?: boolean;
  ytdlp_version?: string;
  ytdlp_installing?: boolean;
  ytdlp_path?: string;
  js_runtime_enabled?: boolean;
  js_runtime_name?: string;
  js_runtime_managed?: boolean;
  js_runtime_path?: string;
  media_tools_ready?: boolean;
  media_tools_installing?: boolean;
  auto_download_x_media?: boolean;
  auto_download_media?: boolean;
  auto_download_direct_files?: boolean;
  media_platforms?: Record<string, boolean>;
  supported_platforms?: SupportedPlatformStatus[];
  max_download_mb?: number;
  auto_tag_enabled?: boolean;
  auto_tag_max?: number;
  auto_tag_vocabulary_only?: boolean;
  auto_tag_provider?: string;
  item_count: number;
  channel_count: number;
  pinned_count: number;
  relocated_to?: string;
  server_role?: 'desktop' | 'nas' | string;
  lan_discovery_enabled?: boolean;
}

export interface InstallYtdlpResponse {
  ok: boolean;
  installed: boolean;
  managed: boolean;
  version?: string;
  path?: string;
}

export interface InstallMediaToolsResponse {
  ok: boolean;
  ready?: boolean;
  installed?: boolean;
  managed?: boolean;
  version?: string;
  path?: string;
  ytdlp?: {
    installed?: boolean;
    managed?: boolean;
    version?: string;
    path?: string;
  };
  ffmpeg_enabled?: boolean;
  ffmpeg_managed?: boolean;
  ffmpeg_path?: string;
  ffprobe_path?: string;
  js_runtime_enabled?: boolean;
  js_runtime_name?: string;
  js_runtime_managed?: boolean;
  error?: string;
}

export interface StatusResponse {
  tailscale: TailscaleStatus;
  storage: StorageStatus;
  hub: HubRuntimeStatus;
  media?: MediaDownloaderStatus;
}

export interface ShareStatus {
  tailscale: TailscaleStatus;
  hub: Pick<HubRuntimeStatus, 'listen' | 'lan_url' | 'server_role' | 'share_base_url' | 'share_snapshots'>;
}

export interface UserPrefs {
  theme?: ThemeMode;
  hotkeys?: Record<string, string>;
  onboarding_complete?: boolean;
  sidebar_collapsed?: boolean;
  auto_download_x_media?: boolean;
  auto_download_media?: boolean;
  auto_download_direct_files?: boolean;
  media_platforms?: Record<string, boolean>;
  auto_tag_enabled?: boolean;
  auto_tag_max?: number;
  auto_tag_vocabulary_only?: boolean;
  require_device_pairing?: boolean;
  [key: string]: unknown;
}

export interface ChannelRedirects {
  by_id: Record<string, string>;
  by_slug: Record<string, string>;
}

export interface MergeChannelSourceSummary {
  id: string;
  slug: string;
  name: string;
  icon: string;
  tint?: string;
  top_level_items: number;
  reply_items: number;
  threads: number;
  archived_threads: number;
  pinned_items: number;
  deleted_items: number;
  deleted_attachments: number;
  attachments: number;
  default_ttl_sec?: number | null;
}

export interface MergeCounts {
  top_level_items: number;
  reply_items: number;
  total_live_items: number;
  threads: number;
  archived_threads: number;
  pinned_items: number;
  deleted_items: number;
  deleted_attachments: number;
  attachments: number;
  incoming_refs?: number;
  outgoing_refs?: number;
  internal_refs?: number;
  saved_views_updated?: number;
  routing_rules_updated?: number;
  offline_pins_migrated?: number;
  ephemeral_items_made_permanent?: number;
}

export interface MergeChannelsRequest {
  source_channel_ids: string[];
  name: string;
  slug?: string;
  icon?: string;
  tint?: string;
  category_id?: string | null;
  dry_run?: boolean;
}

export interface MergeChannelsPreviewResponse {
  sources: MergeChannelSourceSummary[];
  counts: MergeCounts;
  target_name: string;
  target_slug: string;
  reusing_channel_id?: string | null;
  target_default_ttl_sec?: number | null;
  has_ephemeral_sources: boolean;
  name_valid: boolean;
  name_error?: string;
  conflict_channel_id?: string;
  conflict_channel_slug?: string;
}

export interface MergedChannelRef {
  id: string;
  slug: string;
  name: string;
}

export interface ChannelMergedEvent {
  target_channel: Channel;
  merged_channels: MergedChannelRef[];
  source_ids: string[];
  source_slugs: string[];
  removed_channel_ids: string[];
  removed_channel_slugs: string[];
  reused_target_id: boolean;
  counts: MergeCounts;
}

export interface MergeChannelsResponse extends ChannelMergedEvent {
  seq: number;
}

export interface BootstrapResponse {
  device_id?: string;
  device_name?: string;
  latest_seq: number;
  categories: Category[];
  channels: Channel[];
  channel_redirects?: ChannelRedirects;
  tags: Tag[];
  saved_views?: SavedView[];
  views?: SavedView[];
  routing_rules?: RoutingRule[];
  rules?: RoutingRule[];
  custom_themes?: CustomThemeMeta[];
  custom_themes_error?: boolean;
  plugin_actions: PluginAction[];
  server_info: ServerInfo;
  prefs?: UserPrefs;
  status?: StatusResponse;
}

export interface APIToken {
  id: string;
  name: string;
  prefix: string;
  scopes: string[];
  actor_id: string;
  created_at: string;
  last_used_at?: string;
  revoked_at?: string;
}

export interface WSEvent {
  client_id?: string;
  replayed?: boolean;
  restored?: boolean;
  seq: number;
  type: string;
  channel_id?: string;
  thread_id?: string | null;
  item_id?: string;
  actor_id?: string;
  timestamp: string;
  payload?: any;
}

export type GlobalLens = 'everything' | 'recent' | 'media' | 'audio' | 'link' | 'file' | 'pinned';

export type NavTarget =
  | { kind: 'lens'; lens: GlobalLens }
  | { kind: 'channel'; slug: string; threadId?: string | null }
  | { kind: 'tag'; tag: string }
  | { kind: 'view'; view: SavedView };

export type QueuedDropState = 'queued' | 'auth_required' | 'needs_attention' | 'editing';

export interface QueuedDrop {
  id: string;
  batchId?: string;
  uploading?: boolean;
  draftKey?: string;
  replyTo?: { id: string; title: string };
  split?: boolean;
  sentItemId?: string;
  memoryOnly?: string;
  libraryId?: string;
  channelSlug: string;
  channelId: string;
  threadId?: string | null;
  body: string;
  files: { name: string; type: string; size: number; blob: Blob }[];
  createdAt: string;
  sourceDevice: string;
  state?: QueuedDropState;
  lastError?: string;
  attempts?: number;
}

export interface TabDumpTabInput {
  url: string;
  title?: string;
  favicon_url?: string;
  group?: string;
  pinned?: boolean;
}

export interface CreateTabDumpPayload {
  title?: string;
  source_device?: string;
  browser?: string;
  tabs: TabDumpTabInput[];
}

export interface CreateTabDumpResponse {
  item: Item;
  thread: Thread;
  tab_count: number;
  app_tab_count: number;
}

export interface TabDumpStats {
  total: number;
  unfiled: number;
  archived: number;
  pending: number;
  app_tabs: number;
  domains: number;
}

export interface TabDumpDetailResponse {
  item: Item;
  thread: Thread;
  tabs: Item[];
  stats: TabDumpStats;
}

export interface AutoExtractResponse {
  moved: number;
  remaining: number;
  moved_ids: string[];
}

export interface BatchItemsPayload {
  item_ids?: string[];
  attachment_ids?: string[];
  action: 'move' | 'tag' | 'delete' | 'delete_if_current';
  expected_seqs?: Record<string, number>;
  channel_slug?: string;
  channel_id?: string;
  clear_thread?: boolean;
  add_tags?: string[];
  remove_tags?: string[];
}

export interface BatchItemsResponse {
  ok: boolean;
  affected: number;
  affected_items?: number;
  deletion_versions?: Record<string, string>;
}

export interface AttachmentLocationResponse {
  attachment_id: string;
  filename: string;
  local_path: string;
  exists_on_hub: boolean;
  kind: 'linked' | 'view' | 'blob' | 'remote';
}

export interface AttachmentMetadataResponse {
  attachment: Attachment;
  metadata: AttachmentMetadata;
  location?: AttachmentLocationResponse;
}

export type DeviceKind = 'desktop' | 'android' | 'ios' | 'web';

export interface PairedDevice {
  id: string;
  name: string;
  kind: DeviceKind | string;
  platform?: string;
  created_at: string;
  last_seen_at?: string | null;
  revoked_at?: string | null;
}

export interface DevicesListResponse {
  devices: PairedDevice[];
  require_device_pairing: boolean;
}

export type PairingMethod = 'lan' | 'tailscale';
export type PairingState = 'waiting' | 'approved' | 'connected' | 'denied' | 'expired';
export type PairingStatus = PairingState | 'requested' | 'claimed';

export interface PairingSessionCreated {
  method: PairingMethod;
  state: 'waiting';
  id: string;
  pair_token: string;
  verify_code: string;
  pair_url: string;
  expires_at: string;
}

export interface PairingRequestResponse {
  id: string;
  verify_code: string;
  status: PairingStatus;
  state?: PairingState;
  library_id?: string;
  hub_name?: string;
  expires_at?: string;
}

export interface PairingPollResponse {
  issued_device_id?: string;
  created_at?: string;
  id: string;
  status: PairingStatus;
  state?: PairingState;
  verify_code: string;
  device_name?: string;
  device_kind?: string;
  device_platform?: string;
  expires_at?: string;
  tailscale_url?: string;
  transport?: string;
  tailscale_user?: string;
}

export interface PairingApproveResponse {
  id: string;
  status: PairingStatus;
  state?: PairingState;
  verify_code: string;
  device: PairedDevice;
}

export interface PairingClaimResponse {
  state?: 'connected';
  device: PairedDevice;
  session_token: string;
  library_id?: string;
  tailscale_url?: string;
}

export interface PairingRequestedEvent {
  approved_device?: PairedDevice;
  id: string;
  verify_code: string;
  device_name: string;
  device_kind?: string;
  device_platform?: string;
  transport?: string;
  tailscale_user?: string;
  expires_at?: string;
}

export interface TailscaleActionResponse {
  ok?: boolean;
  consent_url?: string;
  auth_url?: string;
  output?: string;
  error?: string;
  status?: TailscaleStatus | StatusResponse;
  tailscale?: TailscaleStatus;
}

export interface StorageVolume {
  path: string;
  label: string;
  kind: 'local' | 'external' | 'network' | 'cloud_sync' | string;
  free_bytes: number;
  current: boolean;
  has_existing_blobs: boolean;
  has_backup: boolean;
}

export interface StorageInspectResponse {
  ok: boolean;
  path: string;
  resolved_blob_dir?: string;
  label: string;
  kind: string;
  writable: boolean;
  free_bytes: number;
  total_files: number;
  total_bytes: number;
  files_to_copy: number;
  bytes_to_copy: number;
  existing_blobs: number;
  existing_library_id?: string;
  has_backup: boolean;
  same_volume_as_storage: boolean;
  warning?: string;
  error?: string;
}

export type StorageMigrationPhase =
  | 'idle'
  | 'inspecting'
  | 'inventory'
  | 'copying'
  | 'verifying'
  | 'catching_up'
  | 'switching'
  | 'completed'
  | 'failed'
  | 'cancelled';

export interface StorageMigrationState {
  phase: StorageMigrationPhase | string;
  source_blob_dir?: string;
  target_path?: string;
  target_blob_dir?: string;
  target_volume_id?: string;
  volume_label?: string;
  files_done: number;
  total_files: number;
  bytes_done: number;
  total_bytes: number;
  percent: number;
  eta_seconds?: number;
  error?: string;
  reclaimable_bytes?: number;
  reclaimable_files?: number;
  can_cleanup?: boolean;
  cleaned_up?: boolean;
  started_at?: string;
  updated_at?: string;
  completed_at?: string;
}

export interface StorageMigrationCleanupResponse {
  ok: boolean;
  freed_bytes: number;
  deleted_files: number;
  error?: string;
}

export type OfflinePinTargetKind = 'attachment' | 'item' | 'channel';

export interface OfflinePin {
  target_kind: OfflinePinTargetKind;
  target_id: string;
  created_at?: string;
}

export interface OfflinePinsResponse {
  pins: OfflinePin[];
  cached_blobs: number;
  cached_bytes: number;
}

export type BackupDestination = 'folder' | 'gdrive' | 'dropbox' | 'onedrive';

export interface BackupProvider {
  id: Exclude<BackupDestination, 'folder'>;
  name: string;
  configured: boolean;
  local_only: boolean;
}

export interface BackupConnection {
  connection_id: string;
  url?: string;
  connected: boolean;
  account?: string;
}

export interface BackupCoverage {
  items: number;
  managed: number;
  managed_bytes: number;
  linked_bytes: number;
  linked_included: number;
  linked_excluded: number;
  linked_unavailable: number;
}

export interface BackupReview extends BackupCoverage {
  host: string;
  library_name: string;
  library_id: string;
  estimated_bytes: number;
  review_id?: string;
  destination?: string;
  legacy_available: boolean;
  available_bytes?: number;
  same_volume_as_storage: boolean;
  synced_folder: boolean;
  account?: string;
}

export interface BackupSettings {
  review_id?: string;
  library_id?: string;
  provider: BackupDestination;
  destination?: string;
  enabled: boolean;
  interval_hours: number;
  include_linked_originals: boolean;
  synced_folder?: boolean;
  connection_id?: string;
  recovery_key?: string;
  key_saved?: boolean;
}

export interface BackupStatus {
  provider?: BackupDestination;
  destination: string;
  label?: string;
  host: string;
  library_id?: string;
  enabled: boolean;
  encrypted: boolean;
  interval_hours: number;
  include_linked_originals: boolean;
  synced_folder: boolean;
  legacy_available: boolean;
  last_attempt_at?: string;
  last_success_at?: string;
  last_verified_at?: string;
  last_deep_verify_at?: string;
  last_deep_verify_attempt_at?: string;
  last_deep_verify_error?: string;
  next_deep_verify_at?: string;
  verification_level: 'unverified' | 'folder_verified' | 'cloud_verified' | 'restore_tested';
  last_status: string;
  last_error?: string;
  warning?: string;
  retry_at?: string;
  protected_items: number;
  database_bytes: number;
  protected_bytes: number;
  protected_blobs: number;
  snapshots_count: number;
  same_volume_as_storage: boolean;
  running: boolean;
  progress: { phase?: string; completed: number; total: number };
  coverage: BackupCoverage;
}

export interface BackupSource {
  provider?: BackupDestination;
  path?: string;
  connection_id?: string;
  recovery_key?: string;
  active?: boolean;
  legacy?: boolean;
}

export interface BackupSnapshotInfo {
  filename: string;
  created_at: string;
  library_name: string;
  size_bytes: number;
  total_bytes: number;
  blob_count: number;
  required_bytes: number;
  coverage: BackupCoverage;
}

export interface BackupInspectResponse {
  found: boolean;
  path: string;
  library_id?: string;
  library_name?: string;
  snapshots: BackupSnapshotInfo[];
  encrypted: boolean;
  locked: boolean;
  legacy_available: boolean;
  target: { library_id: string; seq: number; item_count: number; populated: boolean };
  available_bytes?: number;
  warning?: string;
  error?: string;
}

export interface BackupRestoreResponse {
  ok: boolean;
  library_id: string;
  restored_blobs: number;
  snapshot: string;
  verification_level: 'restore_tested';
  safety_copy: string;
}

export interface NearbyHub {
  name: string;
  host: string;
  ip: string;
  port: number;
  url: string;
  library_id: string;
  role: 'desktop' | 'nas' | string;
  pair_enabled: boolean;
  transport?: 'lan' | 'tailscale' | string;
  tailscale_url?: string;
}

export interface NearbyDiscoveryResponse {
  hubs: NearbyHub[];
  lan_discovery_enabled: boolean;
  local_lan_url?: string;
}

export interface DiscoveryConfigResponse {
  ok?: boolean;
  lan_discovery_enabled: boolean;
  local_lan_url?: string;
}

export interface HandoffInspectResponse {
  ok: boolean;
  target_url: string;
  target_library_id?: string;
  target_role?: string;
  target_item_count?: number;
  free_bytes: number;
  total_blobs: number;
  existing_blobs: number;
  missing_blobs: number;
  bytes_to_transfer: number;
  warning?: string;
  error?: string;
}

export type HandoffPhase =
  | 'idle'
  | 'inspecting'
  | 'transferring_blobs'
  | 'snapshotting'
  | 'committing'
  | 'retiring'
  | 'completed'
  | 'failed';

export interface HandoffState {
  phase: HandoffPhase | string;
  target_url?: string;
  target_library_id?: string;
  target_role?: string;
  total_blobs: number;
  existing_blobs: number;
  missing_blobs: number;
  blobs_transferred: number;
  bytes_transferred: number;
  bytes_to_transfer: number;
  percent: number;
  retire_source?: boolean;
  relocated_to?: string;
  error?: string;
  started_at?: string;
  completed_at?: string;
}

export type SemanticGridMode = 'semantic' | 'color';

export type SemanticCellKind =
  | 'note'
  | 'code'
  | 'image'
  | 'video'
  | 'audio'
  | 'link'
  | 'file'
  | 'tab_dump';

export interface SemanticGridCoord {
  col: number;
  row: number;
}

export interface SemanticGridBounds {
  min_col: number;
  max_col: number;
  min_row: number;
  max_row: number;
}

export interface SemanticGridTopic {
  id: string;
  label: string;
  summary: string;
  terms: string[];
  color_slot: number;
  dominant_color?: string;
  count: number;
  centroid: SemanticGridCoord;
  anchor: SemanticGridCoord;
  bounds: SemanticGridBounds;
}

export interface SemanticRelatedItem {
  item_id: string;
  title: string;
  topic_id: string;
  score: number;
}

export interface SemanticGridCell {
  item_id: string;
  col: number;
  row: number;
  topic_id: string;
  title: string;
  full_title: string;
  excerpt: string;
  kind: SemanticCellKind;
  dominant_color?: string;
  related: SemanticRelatedItem[];
  item: Item;
}

export interface SemanticGridResponse {
  version: 1;
  seq: number;
  mode: SemanticGridMode;
  color_capable: boolean;
  total_items: number;
  item_count: number;
  truncated: boolean;
  cols: number;
  rows: number;
  topics: SemanticGridTopic[];
  cells: SemanticGridCell[];
  compute_ms: number;
  cached: boolean;
  method: string;
}

export interface SemanticGridQuery {
  channel?: string;
  threadId?: string | null;
  lens?: string;
  type?: string;
  q?: string;
  date?: { after?: string; before?: string } | null;
  mode?: SemanticGridMode;
  limit?: number;
  topics?: number;
}
