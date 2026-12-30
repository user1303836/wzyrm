import {
  clientId,
  getAuthToken,
  getEffectiveHubUrl,
  HttpError,
  isLoopbackHub,
  notifyLibraryRelocated,
  resolveApiUrl,
  resolveAssetUrl
} from './api.ts';
import { resolveDateFilterParams, type DateFilterValue } from './dateFilter.ts';
import { detectDefaultDevice } from './format.ts';
import { compareTimestamp } from './trashSync.ts';
import type { Category, Channel, Item } from './types';

export type ImportMode = 'archive_json' | 'api_bot' | 'api_user';

export interface ImportProviderMode {
  id: ImportMode;
  name?: string;
  description?: string;
  enabled: boolean;
  supports_dms: boolean;
  supports_search_api: boolean;
  supports_cdn_refresh: boolean;
  supports_local_media: boolean;
  supports_retry_failed: boolean;
}

export interface ImportProviderInfo {
  id: string;
  name: string;
  modes: ImportProviderMode[];
}

export interface ImportProvidersResponse {
  providers: ImportProviderInfo[];
  local_path_allowed?: boolean;
}

export interface DiscordAccount {
  id: string;
  username: string;
  global_name?: string;
  avatar_url?: string;
  bot?: boolean;
}

export interface ImportSession {
  session_id: string;
  provider: string;
  mode: 'api_bot' | 'api_user';
  account: DiscordAccount;
  application_id?: string;
  invite_url?: string;
  invite_url_private_threads?: string;
  message_content_enabled?: boolean;
  expires_at: string;
}

export interface MessageContentIntentError {
  error: 'message_content_intent_disabled';
  message: string;
  application_id?: string;
  developer_portal_url?: string;
  invite_url?: string;
  invite_url_private_threads?: string;
}

export interface DiscordCategory {
  id: string;
  guild_id?: string;
  name: string;
  position?: number;
}

export interface DiscordChannel {
  id: string;
  guild_id?: string;
  parent_id?: string | null;
  category_id?: string | null;
  name: string;
  type?: number;
  kind?: string;
  topic?: string;
  position?: number;
  archived?: boolean;
  is_thread?: boolean;
  is_private?: boolean;
  message_count?: number;
  message_count_estimate?: number;
  threads?: DiscordChannel[];
}

export interface DiscordGuild {
  id: string;
  name: string;
  icon_url?: string;
  owner?: boolean;
  channel_count?: number;
  categories?: DiscordCategory[];
  channels?: DiscordChannel[];
}

export interface DiscordAuthor {
  id: string;
  username: string;
  global_name?: string;
  display_name?: string;
  is_bot?: boolean;
  bot?: boolean;
  avatar_url?: string;
  message_count?: number;
}

export interface DiscordDMChannel {
  id: string;
  name: string;
  type?: number;
  kind?: string;
  recipients?: DiscordAuthor[];
  message_count_estimate?: number;
}

export interface SourcesListResponse {
  guilds?: DiscordGuild[];
  dms?: DiscordDMChannel[];
  guild_id?: string;
  categories?: DiscordCategory[];
  channels?: DiscordChannel[];
  authors?: DiscordAuthor[];
}

export interface ArchiveSummary {
  archive_id: string;
  format: string;
  label: string;
  guilds: DiscordGuild[];
  categories?: DiscordCategory[];
  channels: DiscordChannel[];
  dms: DiscordDMChannel[];
  authors: DiscordAuthor[];
  message_count_estimate: number;
  has_local_media: boolean;
  expired_attachment_estimate: number;
  warnings: string[];
}

export interface ImportScope {
  guild_id?: string;
  guild_ids?: string[];
  channel_ids: string[];
  thread_ids: string[];
  dm_channel_ids: string[];
  include_threads: boolean;
}

export interface ImportChannelMapping {
  source_channel_id: string;
  source_name?: string;
  target_channel_id?: string | null;
  target_channel_slug?: string;
  target_channel_name?: string;
  target_category_id?: string | null;
  target_category_name?: string;
  create_new?: boolean;
}

export interface ImportMapping {
  mode: 'mirror' | 'single' | 'custom';
  target_channel_id?: string | null;
  target_channel_slug?: string;
  target_category_id?: string | null;
  dm_category_name?: string;
  channel_overrides?: Record<string, string | ImportChannelMapping>;
  category_overrides?: Record<string, string>;
}

export type ContentFilterType =
  | 'link'
  | 'image'
  | 'video'
  | 'audio'
  | 'file'
  | 'embed'
  | 'sticker'
  | 'pinned';

export interface ImportFilters {
  after_ts?: string | null;
  before_ts?: string | null;
  has?: Exclude<ContentFilterType, 'pinned'>[];
  has_match?: 'any' | 'all';
  pinned?: boolean | null;
  author_ids?: string[];
  mention_ids?: string[];
  exclude_bots?: boolean;
  keyword?: string;
  domains?: string[];
}

export interface ImportOptions {
  preserve_timestamps: boolean;
  preserve_threads: boolean;
  download_attachments: boolean;
  include_author_names: boolean;
  include_reply_context: boolean;
  skip_duplicates: boolean;
  exhaustive_scan: boolean;
  max_attachment_mb?: number;
  unfurl_links: boolean;
  download_linked_media: boolean;
  apply_routing_rules: boolean;
  batch_tag?: string;
}

export interface SelectionSpec {
  mode: 'exclude' | 'include';
  ids: string[];
  excluded_author_ids: string[];
  excluded_domains: string[];
}

export type ImportBatchStatus =
  | 'draft'
  | 'staging'
  | 'previewing'
  | 'running'
  | 'paused'
  | 'rate_limited'
  | 'completed'
  | 'partial'
  | 'failed'
  | 'cancelled'
  | 'rolling_back'
  | 'rolled_back';

export interface ImportBatchStats {
  total_estimated?: number;
  total_is_approximate?: boolean;
  scanned_messages?: number;
  matched_messages?: number;
  imported_items: number;
  skipped_duplicates?: number;
  skipped_excluded?: number;
  imported_attachments: number;
  skipped_attachments?: number;
  failed_attachments?: number;
  imported_bytes: number;
  created_categories?: number;
  created_channels?: number;
  created_threads?: number;
  target_channel_slug?: string;
  target_channel_id?: string;
  current_channel_name?: string;
  rate_limit_until?: string | null;
  rate_limit_reason?: string;
  errors?: string[];
  warnings?: string[];
}

export interface ImportPreservedChannel {
  id: string;
  slug: string;
  name: string;
}

export interface ImportRollbackResult {
  batch_id?: string;
  deleted_items?: number;
  removed_thread_ids?: string[];
  removed_channel_ids?: string[];
  removed_category_ids?: string[];
  preserved_channels?: ImportPreservedChannel[];
  deleted_attachment_ids?: string[];
}

export interface ImportBatch {
  id: string;
  provider: string;
  mode: ImportMode;
  label: string;
  status: ImportBatchStatus;
  phase?: string;
  rate_limit_until?: string | null;
  warnings_count?: number;
  needs_reauth?: boolean;
  can_rollback?: boolean;
  scope?: ImportScope;
  mapping?: ImportMapping;
  filters?: ImportFilters;
  options?: ImportOptions;
  selection?: SelectionSpec;
  stats: ImportBatchStats;
  error?: string | null;
  error_message?: string | null;
  warnings?: string[];
  created_at: string;
  updated_at: string;
  started_at?: string | null;
  completed_at?: string | null;
  rolled_back_at?: string | null;
  rollback?: ImportRollbackResult | null;
}

export interface CreateImportBatchRequest {
  provider: 'discord';
  mode: ImportMode;
  session_id?: string;
  refresh_session_id?: string;
  archive_id?: string;
  label?: string;
  scope: ImportScope;
  mapping: ImportMapping;
  filters: ImportFilters;
  options: ImportOptions;
}

export interface UpdateImportBatchRequest {
  label?: string;
  session_id?: string;
  refresh_session_id?: string;
  scope?: ImportScope;
  mapping?: ImportMapping;
  filters?: ImportFilters;
  options?: ImportOptions;
}

export interface PreviewAttachment {
  ref: string;
  id?: string;
  filename: string;
  content_type?: string;
  mime_type?: string;
  kind?: string;
  size?: number;
  size_bytes?: number;
  width?: number;
  height?: number;
  expired?: boolean;
  media_status?: 'local' | 'cdn_live' | 'cdn_expired' | string;
  media_proxy_url?: string;
  local_media?: boolean;
  alt_text?: string;
  description?: string;
}

export interface PreviewEmbedField {
  name: string;
  value: string;
  inline?: boolean;
}

export interface PreviewEmbed {
  title?: string;
  description?: string;
  url?: string;
  domain?: string;
  site_name?: string;
  provider?: string;
  author_name?: string;
  fields?: PreviewEmbedField[];
  footer?: string;
  image_url?: string;
}

export interface PreviewPollAnswer {
  id?: number;
  text: string;
  emoji?: string;
  count?: number;
}

export interface PreviewPoll {
  question: string;
  answers?: PreviewPollAnswer[];
  finalized?: boolean;
}

export interface PreviewReaction {
  emoji: string;
  name?: string;
  count: number;
}

export interface PreviewSticker {
  id: string;
  name: string;
  format_type?: number;
}

export interface PreviewReplyContext {
  message_id?: string;
  author_name?: string;
  excerpt?: string;
}

export interface PreviewMessage {
  id: string;
  channel_id: string;
  channel_name?: string;
  guild_id?: string;
  guild_name?: string;
  thread_id?: string | null;
  thread_name?: string | null;
  author_id: string;
  author_name: string;
  author_username?: string;
  author_is_bot?: boolean;
  timestamp: string;
  content: string;
  excerpt?: string;
  pinned?: boolean;
  jump_url?: string;
  reply_to?: PreviewReplyContext | null;
  attachments?: PreviewAttachment[];
  embeds?: PreviewEmbed[];
  stickers?: PreviewSticker[];
  poll?: PreviewPoll | null;
  domains?: string[];
  reactions?: PreviewReaction[];
  already_imported?: boolean;
}

export interface PreviewPageResponse {
  items: PreviewMessage[];
  next_cursor?: string | null;
  has_more: boolean;
  total_results?: number | null;
  total_is_approximate?: boolean;
  scanned_count?: number;
  matched_count?: number;
  partial_scan?: boolean;
  snapshot_max_id?: string | null;
  indexing_retry_after_ms?: number | null;
  rate_limit_retry_after_ms?: number | null;
  query_engine?: string;
}

export interface ImportedItemMetadata {
  provider?: string;
  batch_id?: string;
  guild_id?: string;
  guild_name?: string;
  channel_id?: string;
  channel_name?: string;
  thread_id?: string;
  thread_name?: string;
  message_id?: string;
  author_id?: string;
  author_username?: string;
  author_is_bot?: boolean;
  jump_url?: string;
  original_url?: string;
  reply_to?: PreviewReplyContext | null;
  reactions?: Array<{ emoji?: string; name?: string; count: number }>;
}

export const CONTENT_FILTER_OPTIONS: ReadonlyArray<{ id: ContentFilterType; label: string }> = [
  { id: 'link', label: 'Links' },
  { id: 'image', label: 'Images' },
  { id: 'video', label: 'Video' },
  { id: 'audio', label: 'Audio' },
  { id: 'file', label: 'Files' },
  { id: 'embed', label: 'Embeds' },
  { id: 'sticker', label: 'Stickers' },
  { id: 'pinned', label: 'Pinned' }
];

export function defaultImportOptions(): ImportOptions {
  return {
    preserve_timestamps: true,
    preserve_threads: true,
    download_attachments: true,
    include_author_names: true,
    include_reply_context: true,
    skip_duplicates: true,
    exhaustive_scan: false,
    unfurl_links: false,
    download_linked_media: false,
    apply_routing_rules: false,
    batch_tag: ''
  };
}

export function defaultSelectionSpec(): SelectionSpec {
  return {
    mode: 'exclude',
    ids: [],
    excluded_author_ids: [],
    excluded_domains: []
  };
}

export function defaultImportFilters(): ImportFilters {
  return {
    after_ts: null,
    before_ts: null,
    has: [],
    has_match: 'any',
    pinned: null,
    author_ids: [],
    mention_ids: [],
    exclude_bots: false,
    keyword: '',
    domains: []
  };
}

export function defaultImportScope(): ImportScope {
  return {
    guild_id: '',
    guild_ids: [],
    channel_ids: [],
    thread_ids: [],
    dm_channel_ids: [],
    include_threads: true
  };
}

export function defaultImportMapping(): ImportMapping {
  return {
    mode: 'mirror',
    target_channel_id: null,
    target_channel_slug: '',
    target_category_id: null,
    dm_category_name: 'Discord DMs',
    channel_overrides: {}
  };
}

export function isLocalHubConnection(): boolean {
  return isLoopbackHub(getEffectiveHubUrl()) && !getAuthToken();
}

export function isMessageContentIntentError(err: unknown): MessageContentIntentError | null {
  if (!(err instanceof HttpError) || err.status !== 422 || !err.data) return null;
  if (err.data.error !== 'message_content_intent_disabled') return null;
  return {
    error: 'message_content_intent_disabled',
    message:
      typeof err.data.message === 'string' && err.data.message.trim()
        ? err.data.message
        : 'Message Content Intent is turned off for this Discord bot.',
    application_id: typeof err.data.application_id === 'string' ? err.data.application_id : undefined,
    developer_portal_url:
      typeof err.data.developer_portal_url === 'string' ? err.data.developer_portal_url : undefined,
    invite_url: typeof err.data.invite_url === 'string' ? err.data.invite_url : undefined,
    invite_url_private_threads:
      typeof err.data.invite_url_private_threads === 'string'
        ? err.data.invite_url_private_threads
        : undefined
  };
}

export function normalizePreviewMessage(raw: unknown): PreviewMessage {
  const obj = (raw && typeof raw === 'object' ? raw : {}) as Record<string, unknown>;
  const nestedAuthor = (obj.author && typeof obj.author === 'object' ? obj.author : null) as Record<string, unknown> | null;
  const authorId =
    typeof obj.author_id === 'string' && obj.author_id
      ? obj.author_id
      : typeof nestedAuthor?.id === 'string'
        ? nestedAuthor.id
        : '';
  const authorUsername =
    typeof obj.author_username === 'string' && obj.author_username
      ? obj.author_username
      : typeof nestedAuthor?.username === 'string'
        ? nestedAuthor.username
        : '';
  const authorName =
    typeof obj.author_name === 'string' && obj.author_name
      ? obj.author_name
      : (typeof nestedAuthor?.display_name === 'string' && nestedAuthor.display_name) ||
        (typeof nestedAuthor?.global_name === 'string' && nestedAuthor.global_name) ||
        authorUsername ||
        'Unknown';
  const authorIsBot = Boolean(obj.author_is_bot ?? nestedAuthor?.bot ?? nestedAuthor?.webhook);

  const rawAtts = Array.isArray(obj.attachments) ? (obj.attachments as Record<string, unknown>[]) : [];
  const attachments: PreviewAttachment[] = rawAtts.map((a) => {
    const contentType = typeof a.content_type === 'string' ? a.content_type : typeof a.mime_type === 'string' ? a.mime_type : '';
    const size = typeof a.size_bytes === 'number' ? a.size_bytes : typeof a.size === 'number' ? a.size : 0;
    const mediaStatus = typeof a.media_status === 'string' ? a.media_status : undefined;
    return {
      ref: typeof a.ref === 'string' ? a.ref : typeof a.id === 'string' ? a.id : '',
      id: typeof a.id === 'string' ? a.id : undefined,
      filename: typeof a.filename === 'string' ? a.filename : 'attachment',
      content_type: contentType || undefined,
      mime_type: contentType || undefined,
      kind: typeof a.kind === 'string' ? a.kind : undefined,
      size,
      size_bytes: size,
      width: typeof a.width === 'number' ? a.width : undefined,
      height: typeof a.height === 'number' ? a.height : undefined,
      expired: typeof a.expired === 'boolean' ? a.expired : mediaStatus === 'cdn_expired',
      media_status: mediaStatus,
      media_proxy_url: typeof a.media_proxy_url === 'string' ? a.media_proxy_url : undefined,
      local_media: Boolean(a.local_media) || mediaStatus === 'local',
      alt_text: typeof a.alt_text === 'string' ? a.alt_text : typeof a.description === 'string' ? a.description : undefined,
      description: typeof a.description === 'string' ? a.description : undefined
    };
  });

  const rawEmbeds = Array.isArray(obj.embeds) ? (obj.embeds as Record<string, unknown>[]) : [];
  const embeds: PreviewEmbed[] = rawEmbeds.map((e) => {
    const rawFields = Array.isArray(e.fields) ? (e.fields as Record<string, unknown>[]) : [];
    const fields: PreviewEmbedField[] = rawFields
      .filter((f) => typeof f?.name === 'string' || typeof f?.value === 'string')
      .map((f) => ({
        name: typeof f.name === 'string' ? f.name : '',
        value: typeof f.value === 'string' ? f.value : '',
        inline: Boolean(f.inline)
      }));
    return {
      title: typeof e.title === 'string' ? e.title : undefined,
      description: typeof e.description === 'string' ? e.description : undefined,
      url: typeof e.url === 'string' ? e.url : undefined,
      domain: typeof e.domain === 'string' ? e.domain : undefined,
      site_name: typeof e.site_name === 'string' ? e.site_name : typeof e.provider === 'string' ? e.provider : undefined,
      provider: typeof e.provider === 'string' ? e.provider : undefined,
      author_name: typeof e.author_name === 'string' ? e.author_name : undefined,
      fields: fields.length > 0 ? fields : undefined,
      footer: typeof e.footer === 'string' ? e.footer : undefined,
      image_url: typeof e.image_url === 'string' ? e.image_url : undefined
    };
  });

  const rawPoll = obj.poll && typeof obj.poll === 'object' ? (obj.poll as Record<string, unknown>) : null;
  let poll: PreviewPoll | null = null;
  if (rawPoll && typeof rawPoll.question === 'string' && rawPoll.question.trim()) {
    const rawAnswers = Array.isArray(rawPoll.answers) ? (rawPoll.answers as Record<string, unknown>[]) : [];
    poll = {
      question: rawPoll.question,
      finalized: Boolean(rawPoll.finalized),
      answers: rawAnswers
        .filter((a) => typeof a?.text === 'string' && a.text.trim())
        .map((a) => ({
          id: typeof a.id === 'number' ? a.id : undefined,
          text: String(a.text),
          emoji: typeof a.emoji === 'string' ? a.emoji : undefined,
          count: typeof a.votes === 'number' ? a.votes : typeof a.count === 'number' ? a.count : undefined
        }))
    };
  }

  const rawStickers = Array.isArray(obj.stickers) ? (obj.stickers as Record<string, unknown>[]) : [];
  const stickers: PreviewSticker[] = rawStickers
    .filter((s) => typeof s?.name === 'string' && s.name.trim())
    .map((s) => ({
      id: String(s.id ?? s.name),
      name: String(s.name),
      format_type: typeof s.format_type === 'number' ? s.format_type : undefined
    }));

  return {
    id: String(obj.id ?? ''),
    channel_id: String(obj.channel_id ?? ''),
    channel_name: typeof obj.channel_name === 'string' ? obj.channel_name : undefined,
    guild_id: typeof obj.guild_id === 'string' ? obj.guild_id : undefined,
    guild_name: typeof obj.guild_name === 'string' ? obj.guild_name : undefined,
    thread_id: typeof obj.thread_id === 'string' ? obj.thread_id : null,
    thread_name: typeof obj.thread_name === 'string' ? obj.thread_name : null,
    author_id: authorId,
    author_name: authorName,
    author_username: authorUsername || undefined,
    author_is_bot: authorIsBot,
    timestamp: typeof obj.timestamp === 'string' ? obj.timestamp : '',
    content: typeof obj.content === 'string' ? obj.content : '',
    excerpt: typeof obj.excerpt === 'string' ? obj.excerpt : undefined,
    pinned: Boolean(obj.pinned),
    jump_url: typeof obj.jump_url === 'string' ? obj.jump_url : undefined,
    reply_to: (obj.reply_to && typeof obj.reply_to === 'object' ? obj.reply_to : null) as PreviewReplyContext | null,
    attachments,
    embeds,
    stickers: stickers.length > 0 ? stickers : undefined,
    poll,
    domains: Array.isArray(obj.domains) ? obj.domains.map(String) : undefined,
    reactions: Array.isArray(obj.reactions) ? (obj.reactions as PreviewReaction[]) : undefined,
    already_imported: Boolean(obj.already_imported)
  };
}

export function extractImportBatchFromWSPayload(payload: unknown): ImportBatch | null {
  if (!payload || typeof payload !== 'object') return null;
  const obj = payload as Record<string, unknown>;
  const candidate = (obj.batch && typeof obj.batch === 'object' ? obj.batch : obj) as Record<string, unknown>;
  if (typeof candidate.id !== 'string' || !candidate.id) return null;
  if (typeof candidate.status !== 'string' || !candidate.status) return null;
  return candidate as unknown as ImportBatch;
}

export function applyImportWSEvent(
  ev: { type: string; payload?: unknown },
  cbs: {
    onBatch: (batch: ImportBatch) => void;
    onRolledBack?: (batch: ImportBatch) => void;
    onRefresh: () => void;
    onToast: (msg: string) => void;
  }
): boolean {
  if (ev.type !== 'import.progress' && ev.type !== 'import.batch_committed' && ev.type !== 'import.rolled_back') {
    return false;
  }
  const next = extractImportBatchFromWSPayload(ev.payload);
  if (next) cbs.onBatch(next);
  if (ev.type === 'import.batch_committed') {
    cbs.onRefresh();
    cbs.onToast(
      next
        ? `Imported ${(next.stats?.imported_items ?? 0).toLocaleString()} items from Discord`
        : 'Discord import complete'
    );
  } else if (ev.type === 'import.rolled_back') {
    if (next) cbs.onRolledBack?.(next);
    cbs.onRefresh();
    cbs.onToast(next ? formatRollbackSummary(next) : 'Discord import undone');
  }
  return true;
}

export function mergeActiveImportBatch(
  current: ImportBatch | null,
  next: ImportBatch | null
): ImportBatch | null {
  if (!next) return null;
  if (current === next) return current;
  if (isDraftImportStatus(next.status)) return current;
  if (
    current &&
    current.id !== next.id &&
    isActiveImportStatus(current.status) &&
    !isActiveImportStatus(next.status)
  ) {
    return current;
  }
  if (current && current.id === next.id) {
    if (compareTimestamp(next.updated_at, current.updated_at) < 0) return current;
    // A poll during media cleanup can report rolling_back with the final DB timestamp.
    if (current.status === 'rolled_back' && next.status !== 'rolled_back') return current;
    const terminalNonRetryable =
      current.status === 'completed' ||
      current.status === 'partial' ||
      current.status === 'cancelled';
    if (terminalNonRetryable && (next.status === 'running' || next.status === 'rate_limited')) {
      return current;
    }
    if (
      current.status === 'running' &&
      next.status === 'running' &&
      (current.stats?.imported_items ?? 0) > (next.stats?.imported_items ?? 0)
    ) {
      return current;
    }
  }
  if (!next.rollback && next.status === 'rolled_back' && current?.id === next.id && current.rollback) {
    return { ...next, rollback: current.rollback };
  }
  return next;
}

export function collectRolledBackItemIds(
  batch: Pick<ImportBatch, 'id' | 'rollback'>,
  candidates: ReadonlyArray<Pick<Item, 'id' | 'channel_id' | 'thread_id' | 'metadata' | 'refs'> | null | undefined>
): string[] {
  const removedChannels = new Set(batch.rollback?.removed_channel_ids ?? []);
  const removedThreads = new Set(batch.rollback?.removed_thread_ids ?? []);
  const matches = (row: Pick<Item, 'channel_id' | 'thread_id' | 'metadata'>): boolean =>
    getImportMeta(row)?.batch_id === batch.id ||
    (Boolean(row.channel_id) && removedChannels.has(row.channel_id)) ||
    (Boolean(row.thread_id) && removedThreads.has(row.thread_id!));

  const ids = new Set<string>();
  for (const row of candidates) {
    if (!row) continue;
    if (matches(row)) ids.add(row.id);
    for (const ref of row.refs ?? []) {
      if (ref.target && matches(ref.target)) ids.add(ref.target.id);
    }
  }
  return [...ids];
}

export function formatImportError(err: unknown, fallback: string): string {
  if (err instanceof HttpError) {
    return err.message?.trim() || fallback;
  }
  if (err instanceof TypeError) {
    return 'Unable to reach the wzyrm hub — check your connection and try again.';
  }
  if (err instanceof Error) {
    const msg = err.message?.trim() || '';
    if (/^(failed to fetch|load failed|networkerror|network request failed|the internet connection appears to be offline)/i.test(msg)) {
      return 'Unable to reach the wzyrm hub — check your connection and try again.';
    }
    if (msg) return msg;
  }
  return fallback;
}

export function formatAuthSessionError(
  err: unknown,
  mode: 'api_bot' | 'api_user',
  fallback: string
): string {
  if (err instanceof HttpError && err.status === 401) {
    return mode === 'api_bot'
      ? 'Discord rejected that bot token. Make sure you copied the Bot Token from the Bot tab (not the Application ID or Public Key) and try again.'
      : 'Discord rejected that account token. Verify you copied your current token cleanly without extra quotes or spaces and try again.';
  }
  return formatImportError(err, fallback);
}

export function getImportMeta(item: Pick<Item, 'metadata'> | null | undefined): ImportedItemMetadata | null {
  const raw = item?.metadata?.import;
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return null;
  return raw as ImportedItemMetadata;
}

export function isDraftImportStatus(status?: ImportBatchStatus | null): boolean {
  return status === 'draft' || status === 'staging' || status === 'previewing';
}

export function isActiveImportStatus(status?: ImportBatchStatus | null): boolean {
  return status === 'running' || status === 'paused' || status === 'rate_limited' || status === 'rolling_back';
}

export function isTerminalImportStatus(status?: ImportBatchStatus | null): boolean {
  return (
    status === 'completed' ||
    status === 'partial' ||
    status === 'failed' ||
    status === 'cancelled' ||
    status === 'rolled_back'
  );
}

export function computeBatchProgressPercent(batch: ImportBatch | null | undefined): number {
  if (!batch) return 0;
  if (batch.status === 'completed' || batch.status === 'partial' || batch.status === 'rolled_back') return 100;
  const total = batch.stats?.total_estimated ?? batch.stats?.matched_messages ?? 0;
  const processed =
    (batch.stats?.imported_items ?? 0) +
    (batch.stats?.skipped_duplicates ?? 0) +
    (batch.stats?.skipped_excluded ?? 0);
  if (total <= 0) return processed > 0 ? 15 : 0;
  return Math.max(0, Math.min(99, Math.round((processed / total) * 100)));
}

export function formatPreservedChannelsNote(rollback: ImportRollbackResult | null | undefined): string {
  const preserved = rollback?.preserved_channels ?? [];
  if (preserved.length === 0) return '';
  const names = preserved
    .map((c) => (c.slug ? `#${c.slug}` : c.name))
    .filter(Boolean);
  if (names.length === 0) return '';
  const verb = names.length === 1 ? 'has' : 'have';
  return `Kept ${names.join(', ')} (${verb} newer posts)`;
}

export function formatRollbackSummary(batch: Pick<ImportBatch, 'label' | 'rollback'>): string {
  const base = `Undid import “${batch.label || 'Discord'}”`;
  const preservedNote = formatPreservedChannelsNote(batch.rollback);
  if (!preservedNote) return base;
  return `${base} · ${preservedNote.charAt(0).toLowerCase()}${preservedNote.slice(1)}`;
}

export interface PreviewAttachmentDisplay {
  isImage: boolean;
  showImage: boolean;
  showExpired: boolean;
  showUnavailable: boolean;
}

export function resolvePreviewAttachmentDisplay(
  att: Pick<PreviewAttachment, 'ref' | 'mime_type' | 'content_type' | 'kind' | 'expired' | 'media_status'>,
  canRefreshCdn: boolean,
  failed: boolean
): PreviewAttachmentDisplay {
  const kindStr = (att.kind || att.mime_type || att.content_type || '').toLowerCase();
  const isImage = kindStr.startsWith('image');
  const expiredCdn = Boolean(att.expired) || att.media_status === 'cdn_expired';
  const unrefreshableExpired = expiredCdn && !canRefreshCdn;
  const hasRef = Boolean(att.ref);
  const showImage = isImage && !unrefreshableExpired && hasRef && !failed;
  const showExpired = unrefreshableExpired || (expiredCdn && failed);
  const showUnavailable = isImage && !showExpired && (!hasRef || failed);
  return { isImage, showImage, showExpired, showUnavailable };
}

export function formatCountdownSeconds(untilIso: string | null | undefined, nowMs = Date.now()): string {
  if (!untilIso) return '';
  const target = Date.parse(untilIso);
  if (!Number.isFinite(target)) return '';
  const sec = Math.max(0, Math.ceil((target - nowMs) / 1000));
  if (sec <= 0) return '0s';
  if (sec < 60) return `${sec}s`;
  const m = Math.floor(sec / 60);
  const rem = sec % 60;
  return rem > 0 ? `${m}m ${rem}s` : `${m}m`;
}

export function authorDisplayName(author: Pick<DiscordAuthor, 'global_name' | 'display_name' | 'username'>): string {
  return author.display_name?.trim() || author.global_name?.trim() || author.username;
}

export function normalizeDomainInput(raw: string): string {
  let s = raw.trim().toLowerCase();
  if (!s) return '';
  s = s.replace(/^https?:\/\//, '');
  s = s.replace(/^www\./, '');
  const slash = s.indexOf('/');
  if (slash >= 0) s = s.slice(0, slash);
  const colon = s.indexOf(':');
  if (colon >= 0) s = s.slice(0, colon);
  return s.replace(/\.$/, '');
}

export function messageDomains(msg: PreviewMessage): string[] {
  const out = new Set<string>();
  for (const d of msg.domains ?? []) {
    const norm = normalizeDomainInput(d);
    if (norm) out.add(norm);
  }
  for (const emb of msg.embeds ?? []) {
    const norm = normalizeDomainInput(emb.domain || emb.url || '');
    if (norm) out.add(norm);
  }
  return [...out];
}

export function isExcludedByRule(
  msg: PreviewMessage,
  selection: SelectionSpec
): { kind: 'author' | 'domain'; value: string } | null {
  if (selection.mode !== 'exclude') return null;
  if (msg.author_id && selection.excluded_author_ids.includes(msg.author_id)) {
    return { kind: 'author', value: msg.author_name || msg.author_username || msg.author_id };
  }
  if (selection.excluded_domains.length > 0) {
    const msgDoms = messageDomains(msg);
    for (const dom of selection.excluded_domains) {
      const norm = normalizeDomainInput(dom);
      if (norm && msgDoms.some((d) => d === norm || d.endsWith(`.${norm}`))) {
        return { kind: 'domain', value: norm };
      }
    }
  }
  return null;
}

export function isMessageIncluded(msg: PreviewMessage, selection: SelectionSpec): boolean {
  if (selection.mode === 'include') {
    return selection.ids.includes(msg.id);
  }
  if (selection.ids.includes(msg.id)) return false;
  return isExcludedByRule(msg, selection) === null;
}

export function toggleMessageSelection(selection: SelectionSpec, msg: PreviewMessage): SelectionSpec {
  const ids = new Set(selection.ids);
  if (selection.mode === 'exclude') {
    if (isExcludedByRule(msg, selection)) return selection;
    if (ids.has(msg.id)) ids.delete(msg.id);
    else ids.add(msg.id);
  } else {
    if (ids.has(msg.id)) ids.delete(msg.id);
    else ids.add(msg.id);
  }
  return { ...selection, ids: [...ids] };
}

export function setRangeSelection(
  selection: SelectionSpec,
  messages: PreviewMessage[],
  fromIndex: number,
  toIndex: number,
  include: boolean
): SelectionSpec {
  const start = Math.max(0, Math.min(fromIndex, toIndex));
  const end = Math.min(messages.length - 1, Math.max(fromIndex, toIndex));
  const ids = new Set(selection.ids);
  for (let i = start; i <= end; i++) {
    const msg = messages[i];
    if (!msg) continue;
    if (selection.mode === 'exclude') {
      if (isExcludedByRule(msg, selection)) continue;
      if (include) ids.delete(msg.id);
      else ids.add(msg.id);
    } else {
      if (include) ids.add(msg.id);
      else ids.delete(msg.id);
    }
  }
  return { ...selection, ids: [...ids] };
}

export function switchSelectionMode(
  selection: SelectionSpec,
  nextMode: 'exclude' | 'include',
  loadedMessages: PreviewMessage[]
): SelectionSpec {
  if (selection.mode === nextMode) return selection;
  if (nextMode === 'include') {
    const picked = loadedMessages.filter((m) => isMessageIncluded(m, selection)).map((m) => m.id);
    return {
      mode: 'include',
      ids: picked,
      excluded_author_ids: [],
      excluded_domains: []
    };
  }
  return {
    mode: 'exclude',
    ids: [],
    excluded_author_ids: [],
    excluded_domains: []
  };
}

export function addExcludedAuthor(selection: SelectionSpec, authorId: string): SelectionSpec {
  if (!authorId) return selection;
  if (selection.mode === 'include') return selection;
  if (selection.excluded_author_ids.includes(authorId)) return selection;
  return {
    ...selection,
    excluded_author_ids: [...selection.excluded_author_ids, authorId]
  };
}

export function removeExcludedAuthor(selection: SelectionSpec, authorId: string): SelectionSpec {
  return {
    ...selection,
    excluded_author_ids: selection.excluded_author_ids.filter((id) => id !== authorId)
  };
}

export function addExcludedDomain(selection: SelectionSpec, domain: string): SelectionSpec {
  const norm = normalizeDomainInput(domain);
  if (!norm || selection.mode === 'include') return selection;
  if (selection.excluded_domains.includes(norm)) return selection;
  return {
    ...selection,
    excluded_domains: [...selection.excluded_domains, norm]
  };
}

export function removeExcludedDomain(selection: SelectionSpec, domain: string): SelectionSpec {
  const norm = normalizeDomainInput(domain);
  return {
    ...selection,
    excluded_domains: selection.excluded_domains.filter((d) => d !== norm)
  };
}

export function summarizeSelection(
  selection: SelectionSpec,
  loadedMessages: PreviewMessage[],
  opts: {
    totalResults?: number | null;
    totalIsApproximate?: boolean;
    scannedCount?: number;
    matchedCount?: number;
    partialScan?: boolean;
    queryEngine?: string;
  }
): {
  buttonLabel: string;
  matchSummary: string;
  excludedCount: number;
  selectedCount: number;
  canImport: boolean;
} {
  if (selection.mode === 'include') {
    const count = selection.ids.length;
    const isHistory = opts.queryEngine === 'history' || opts.queryEngine === 'history_api';
    const matchSummary =
      opts.totalResults != null && opts.totalResults >= 0
        ? `${opts.totalIsApproximate ? '~' : ''}${opts.totalResults.toLocaleString()} matches · ${loadedMessages.length.toLocaleString()} loaded`
        : opts.partialScan || isHistory
          ? `${(opts.matchedCount ?? loadedMessages.length).toLocaleString()} matches · scanned ${(opts.scannedCount ?? loadedMessages.length).toLocaleString()} msgs`
          : `${loadedMessages.length.toLocaleString()} loaded`;
    return {
      buttonLabel: count === 1 ? 'Import 1 item' : `Import ${count.toLocaleString()} items`,
      matchSummary,
      excludedCount: Math.max(0, loadedMessages.length - count),
      selectedCount: count,
      canImport: count > 0
    };
  }

  const ruleExcludedLoaded = loadedMessages.filter(
    (m) => !selection.ids.includes(m.id) && isExcludedByRule(m, selection) !== null
  ).length;
  const totalExcludedKnown = selection.ids.length + ruleExcludedLoaded;

  if (opts.totalResults != null && opts.totalResults >= 0) {
    const exactZero = opts.totalResults === 0;
    const approx =
      !exactZero &&
      (Boolean(opts.totalIsApproximate) ||
        selection.excluded_author_ids.length > 0 ||
        selection.excluded_domains.length > 0);
    const est = Math.max(0, opts.totalResults - totalExcludedKnown);
    const prefix = approx && est > 0 ? '~' : '';
    return {
      buttonLabel: est === 1 && !approx ? 'Import 1 item' : `Import ${prefix}${est.toLocaleString()} items`,
      matchSummary: `${opts.totalIsApproximate && !exactZero ? '~' : ''}${opts.totalResults.toLocaleString()} matches · ${loadedMessages.length.toLocaleString()} loaded`,
      excludedCount: totalExcludedKnown,
      selectedCount: est,
      canImport: est > 0 || opts.totalResults > 0
    };
  }

  const matched = opts.matchedCount ?? loadedMessages.length;
  const est = Math.max(0, matched - totalExcludedKnown);
  const scanned = opts.scannedCount ?? loadedMessages.length;
  const isHistory = opts.queryEngine === 'history' || opts.queryEngine === 'history_api';
  const matchSummary =
    opts.partialScan || isHistory
      ? `${matched.toLocaleString()} matches · scanned ${scanned.toLocaleString()} msgs`
      : `${loadedMessages.length.toLocaleString()} loaded`;

  return {
    buttonLabel: opts.partialScan
      ? `Import matching (${est.toLocaleString()}+ found)`
      : est === 1
        ? 'Import 1 item'
        : `Import ${est.toLocaleString()} items`,
    matchSummary,
    excludedCount: totalExcludedKnown,
    selectedCount: est,
    canImport: est > 0 || Boolean(opts.partialScan)
  };
}

export interface FilterPill {
  id: string;
  kind: 'has' | 'pinned' | 'date' | 'author' | 'mention' | 'exclude_bots' | 'keyword' | 'domain';
  value?: string;
  label: string;
}

export function dateFilterToImportTimestamps(dateFilter: DateFilterValue | null): {
  after_ts: string | null;
  before_ts: string | null;
} {
  const resolved = resolveDateFilterParams(dateFilter);
  if (!resolved) return { after_ts: null, before_ts: null };
  return {
    after_ts: resolved.after ?? null,
    before_ts: resolved.before ?? null
  };
}

export function buildActiveFilterPills(
  filters: ImportFilters,
  dateLabel?: string | null,
  authorsById?: Map<string, DiscordAuthor>
): FilterPill[] {
  const pills: FilterPill[] = [];
  for (const h of filters.has ?? []) {
    const opt = CONTENT_FILTER_OPTIONS.find((o) => o.id === h);
    pills.push({ id: `has:${h}`, kind: 'has', value: h, label: opt?.label ?? h });
  }
  if (filters.pinned) {
    pills.push({ id: 'pinned', kind: 'pinned', label: 'Pinned' });
  }
  if (filters.after_ts || filters.before_ts) {
    let label = dateLabel?.trim() || '';
    if (!label) {
      const fmt = (iso: string) => {
        const trimmed = iso.trim();
        const d = /^\d{4}-\d{2}-\d{2}$/.test(trimmed) ? new Date(`${trimmed}T12:00:00`) : new Date(trimmed);
        return Number.isNaN(d.getTime())
          ? trimmed.slice(0, 10)
          : d.toLocaleDateString(undefined, { month: 'short', day: 'numeric', year: 'numeric' });
      };
      if (filters.after_ts && filters.before_ts) {
        const a = fmt(filters.after_ts);
        const b = fmt(filters.before_ts);
        label = a === b ? a : `${a} – ${b}`;
      } else if (filters.after_ts) {
        label = `After ${fmt(filters.after_ts)}`;
      } else if (filters.before_ts) {
        label = `Before ${fmt(filters.before_ts)}`;
      }
    }
    pills.push({ id: 'date', kind: 'date', label });
  }
  for (const id of filters.author_ids ?? []) {
    const author = authorsById?.get(id);
    const name = author ? authorDisplayName(author) : id;
    pills.push({ id: `author:${id}`, kind: 'author', value: id, label: `From ${name}` });
  }
  for (const id of filters.mention_ids ?? []) {
    const author = authorsById?.get(id);
    const name = author ? authorDisplayName(author) : id;
    pills.push({ id: `mention:${id}`, kind: 'mention', value: id, label: `Mentions ${name}` });
  }
  if (filters.exclude_bots) {
    pills.push({ id: 'exclude_bots', kind: 'exclude_bots', label: 'Exclude bots' });
  }
  if (filters.keyword?.trim()) {
    pills.push({ id: 'keyword', kind: 'keyword', label: `"${filters.keyword.trim()}"` });
  }
  for (const dom of filters.domains ?? []) {
    pills.push({ id: `domain:${dom}`, kind: 'domain', value: dom, label: `Domain: ${dom}` });
  }
  return pills;
}

export function removeFilterPill(filters: ImportFilters, pill: FilterPill): ImportFilters {
  switch (pill.kind) {
    case 'has':
      return { ...filters, has: (filters.has ?? []).filter((h) => h !== pill.value) };
    case 'pinned':
      return { ...filters, pinned: null };
    case 'date':
      return { ...filters, after_ts: null, before_ts: null };
    case 'author':
      return { ...filters, author_ids: (filters.author_ids ?? []).filter((id) => id !== pill.value) };
    case 'mention':
      return { ...filters, mention_ids: (filters.mention_ids ?? []).filter((id) => id !== pill.value) };
    case 'exclude_bots':
      return { ...filters, exclude_bots: false };
    case 'keyword':
      return { ...filters, keyword: '' };
    case 'domain':
      return { ...filters, domains: (filters.domains ?? []).filter((d) => d !== pill.value) };
  }
}

export function countActiveFilters(filters: ImportFilters): number {
  let n = 0;
  n += filters.has?.length ?? 0;
  if (filters.pinned) n += 1;
  if (filters.after_ts || filters.before_ts) n += 1;
  n += filters.author_ids?.length ?? 0;
  n += filters.mention_ids?.length ?? 0;
  if (filters.exclude_bots) n += 1;
  if (filters.keyword?.trim()) n += 1;
  n += filters.domains?.length ?? 0;
  return n;
}

export type TriState = 'checked' | 'unchecked' | 'mixed';

export function computeTriState(childIds: readonly string[], selected: ReadonlySet<string>): TriState {
  if (childIds.length === 0) return 'unchecked';
  let hit = 0;
  for (const id of childIds) {
    if (selected.has(id)) hit++;
  }
  if (hit === 0) return 'unchecked';
  if (hit === childIds.length) return 'checked';
  return 'mixed';
}

export function toggleTriStateGroup(childIds: readonly string[], selected: ReadonlySet<string>): Set<string> {
  const next = new Set(selected);
  const state = computeTriState(childIds, selected);
  if (state === 'checked') {
    for (const id of childIds) next.delete(id);
  } else {
    for (const id of childIds) next.add(id);
  }
  return next;
}

export function isThreadChannel(ch: Pick<DiscordChannel, 'is_thread' | 'type' | 'kind'>): boolean {
  return Boolean(ch.is_thread || ch.type === 10 || ch.type === 11 || ch.type === 12 || ch.kind === 'thread');
}

export interface GroupedGuildChannels {
  topChannels: DiscordChannel[];
  orphanThreadIds: Set<string>;
  threadsByParent: Map<string, DiscordChannel[]>;
  catById: Map<string, DiscordCategory>;
  groups: Array<{ id: string; name: string; channels: DiscordChannel[] }>;
}

// Promotes standalone/orphan threads (e.g. DCE single-thread JSON or Data Package threads without a parent channel)
// to selectable top-level items while nesting child threads under their present parent channel.
export function groupGuildChannels(
  guildId: string,
  rawChannels: readonly DiscordChannel[],
  categories: readonly DiscordCategory[]
): GroupedGuildChannels {
  const regularChannels = rawChannels.filter((c) => !isThreadChannel(c));
  const regularIds = new Set(regularChannels.map((c) => c.id));
  const flatThreads = rawChannels.filter((c) => isThreadChannel(c));

  const threadsByParent = new Map<string, DiscordChannel[]>();
  for (const ch of regularChannels) {
    if (ch.threads?.length) threadsByParent.set(ch.id, [...ch.threads]);
  }

  const orphanThreads: DiscordChannel[] = [];
  const orphanThreadIds = new Set<string>();
  for (const th of flatThreads) {
    const pid = th.parent_id || '';
    if (pid && regularIds.has(pid)) {
      if (!threadsByParent.has(pid)) threadsByParent.set(pid, []);
      const arr = threadsByParent.get(pid)!;
      if (!arr.some((x) => x.id === th.id)) arr.push(th);
    } else {
      orphanThreads.push(th);
      orphanThreadIds.add(th.id);
    }
  }

  const topChannels = [...regularChannels, ...orphanThreads];
  const catById = new Map(categories.map((c) => [c.id, c]));
  const byCat = new Map<string, DiscordChannel[]>();
  const uncategorized: DiscordChannel[] = [];

  for (const ch of topChannels) {
    const cid = ch.category_id || (!orphanThreadIds.has(ch.id) ? ch.parent_id || '' : '');
    if (cid && catById.has(cid)) {
      if (!byCat.has(cid)) byCat.set(cid, []);
      byCat.get(cid)!.push(ch);
    } else {
      uncategorized.push(ch);
    }
  }

  const groups: Array<{ id: string; name: string; channels: DiscordChannel[] }> = [];
  if (uncategorized.length > 0) {
    groups.push({ id: `${guildId}:none`, name: 'Channels', channels: uncategorized });
  }
  for (const cat of [...categories].sort((a, b) => (a.position ?? 0) - (b.position ?? 0))) {
    const list = byCat.get(cat.id) ?? [];
    if (list.length > 0) {
      groups.push({ id: `${guildId}:${cat.id}`, name: cat.name, channels: list });
    }
  }

  return { topChannels, orphanThreadIds, threadsByParent, catById, groups };
}

export function ensureCustomMappingOverrides(
  mapping: ImportMapping,
  sources: ReadonlyArray<{ id: string; name: string }>
): ImportMapping {
  if (mapping.mode !== 'custom') return mapping;
  const overrides = { ...(mapping.channel_overrides ?? {}) };
  let changed = false;
  for (const src of sources) {
    if (!overrides[src.id]) {
      overrides[src.id] = {
        source_channel_id: src.id,
        source_name: src.name,
        target_channel_id: null,
        target_channel_slug: slugifyDiscordName(src.name),
        target_channel_name: src.name,
        create_new: true
      };
      changed = true;
    }
  }
  return changed ? { ...mapping, channel_overrides: overrides } : mapping;
}

function slugifyDiscordBase(name: string): { slug: string; isFallback: boolean } {
  const cleaned = name
    .toLowerCase()
    .trim()
    .replace(/[^a-z0-9]+/g, '-')
    .replace(/^-+|-+$/g, '')
    .slice(0, 48)
    .replace(/-+$/, '');
  if (!cleaned || cleaned === '_') {
    return { slug: 'imported', isFallback: true };
  }
  return { slug: cleaned, isFallback: false };
}

export function slugifyDiscordName(name: string): string {
  return slugifyDiscordBase(name).slug;
}

export interface MirrorPreviewEntry {
  sourceId: string;
  sourceName: string;
  slug: string;
  existingChannel: Channel | null;
  categoryName: string;
  existingCategory: Category | null;
  isDM: boolean;
}

export function computeMirrorDestinationPreview(
  selectedSources: Array<{ id: string; name: string; categoryName?: string; isDM?: boolean }>,
  existingChannels: Channel[],
  existingCategories: Category[],
  dmCategoryName = 'Discord DMs'
): MirrorPreviewEntry[] {
  const chBySlug = new Map(existingChannels.map((c) => [c.slug.toLowerCase(), c]));
  const existingSlugs = new Set(chBySlug.keys());
  const catByName = new Map(existingCategories.map((c) => [c.name.trim().toLowerCase(), c]));
  const claimedSlugs = new Set<string>();

  return selectedSources.map((src) => {
    const { slug: base, isFallback } = slugifyDiscordBase(src.name);
    const categoryName = src.isDM ? dmCategoryName : src.categoryName?.trim() || 'Discord';
    let slug = base;
    let existingChannel: Channel | null = null;

    if (!isFallback && chBySlug.has(base) && !claimedSlugs.has(base)) {
      existingChannel = chBySlug.get(base) ?? null;
      claimedSlugs.add(base);
    } else {
      if (claimedSlugs.has(slug) || existingSlugs.has(slug)) {
        let suffix = 2;
        while (claimedSlugs.has(`${base}-${suffix}`) || existingSlugs.has(`${base}-${suffix}`)) {
          suffix++;
        }
        slug = `${base}-${suffix}`;
      }
      claimedSlugs.add(slug);
    }

    return {
      sourceId: src.id,
      sourceName: src.name,
      slug,
      existingChannel,
      categoryName,
      existingCategory: catByName.get(categoryName.toLowerCase()) ?? null,
      isDM: Boolean(src.isDM)
    };
  });
}

export interface VirtualWindow {
  startIndex: number;
  endIndex: number;
  offsetTop: number;
  totalHeight: number;
}

export function computeVirtualWindow(
  scrollTop: number,
  viewportHeight: number,
  totalCount: number,
  rowHeight = 60,
  overscan = 6
): VirtualWindow {
  if (totalCount <= 0 || rowHeight <= 0) {
    return { startIndex: 0, endIndex: 0, offsetTop: 0, totalHeight: 0 };
  }
  const safeTop = Math.max(0, scrollTop);
  const safeHeight = Math.max(rowHeight, viewportHeight);
  const firstVisible = Math.floor(safeTop / rowHeight);
  const visibleCount = Math.ceil(safeHeight / rowHeight);
  const startIndex = Math.max(0, firstVisible - overscan);
  const endIndex = Math.min(totalCount, firstVisible + visibleCount + overscan);
  return {
    startIndex,
    endIndex,
    offsetTop: startIndex * rowHeight,
    totalHeight: totalCount * rowHeight
  };
}

// --- REST Client for /api/v1/imports/* ---

const ARCHIVE_CHUNK_THRESHOLD = 8 * 1024 * 1024;
const ARCHIVE_CHUNK_SIZE = 4 * 1024 * 1024;

function importHeaders(extra: Record<string, string> = {}, write = false): Record<string, string> {
  const h: Record<string, string> = {
    'X-Device-Name': detectDefaultDevice(),
    ...extra
  };
  if (/[^\x20-\x7e]/.test(h['X-Device-Name'])) delete h['X-Device-Name'];
  const tok = getAuthToken();
  if (tok) h['Authorization'] = `Bearer ${tok}`;
  if (write) h['X-Wzyrm-Client'] = clientId;
  return h;
}

async function importJSON<T>(path: string, init: RequestInit = {}): Promise<T> {
  const isWrite = Boolean(init.method && init.method !== 'GET');
  const headers = importHeaders(init.headers as Record<string, string> | undefined, isWrite);
  const resp = await fetch(resolveApiUrl(path), { ...init, headers, cache: 'no-store' });
  if (!resp.ok) {
    let msg = `HTTP ${resp.status}`;
    let data: Record<string, unknown> | undefined;
    try {
      const parsed = (await resp.json()) as Record<string, unknown>;
      data = parsed;
      if (typeof parsed?.message === 'string' && parsed.message) msg = parsed.message;
      else if (typeof parsed?.error === 'string' && parsed.error) msg = parsed.error;
      if (resp.status === 409 && parsed?.error === 'library_relocated') {
        const relocatedTo = typeof parsed.relocated_to === 'string' ? parsed.relocated_to : '';
        if (relocatedTo) {
          notifyLibraryRelocated(
            relocatedTo,
            typeof parsed.library_id === 'string' ? parsed.library_id : undefined
          );
        }
        msg = 'This library has moved to a new hub. Reconnect to the destination hub to continue.';
      }
    } catch {}
    throw new HttpError(resp.status, msg, data);
  }
  if (resp.status === 204) return undefined as T;
  return (await resp.json()) as T;
}

export function getImportProviders(signal?: AbortSignal): Promise<ImportProvidersResponse> {
  return importJSON<ImportProvidersResponse>('/api/v1/imports/providers', { signal });
}

export function createImportSession(
  req: { provider: 'discord'; mode: 'api_bot' | 'api_user'; token: string },
  signal?: AbortSignal
): Promise<ImportSession> {
  return importJSON<ImportSession>('/api/v1/imports/sessions', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(req),
    signal
  });
}

export async function deleteImportSession(sessionId: string): Promise<void> {
  if (!sessionId) return;
  await importJSON(`/api/v1/imports/sessions/${encodeURIComponent(sessionId)}`, { method: 'DELETE' });
}

export function listImportSources(
  sessionId: string,
  opts?: { guildId?: string; includeThreads?: boolean },
  signal?: AbortSignal
): Promise<SourcesListResponse> {
  const p = new URLSearchParams();
  if (opts?.guildId) p.set('guild_id', opts.guildId);
  if (opts?.includeThreads !== undefined) p.set('include_threads', opts.includeThreads ? '1' : '0');
  const qs = p.toString();
  return importJSON<SourcesListResponse>(
    `/api/v1/imports/sessions/${encodeURIComponent(sessionId)}/sources${qs ? `?${qs}` : ''}`,
    { signal }
  );
}

export function completeArchive(archiveId: string, signal?: AbortSignal): Promise<ArchiveSummary> {
  return importJSON<ArchiveSummary>(`/api/v1/imports/archives/${encodeURIComponent(archiveId)}/complete`, {
    method: 'POST',
    signal
  });
}

export async function deleteArchive(archiveId: string): Promise<void> {
  if (!archiveId) return;
  await importJSON(`/api/v1/imports/archives/${encodeURIComponent(archiveId)}`, { method: 'DELETE' });
}

export async function registerLocalArchive(
  localPath: string,
  mediaDir?: string,
  signal?: AbortSignal
): Promise<ArchiveSummary> {
  const res = await importJSON<Partial<ArchiveSummary> & { archive_id: string }>('/api/v1/imports/archives', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ local_path: localPath, ...(mediaDir ? { media_dir: mediaDir } : {}) }),
    signal
  });
  if (res.format && Array.isArray(res.channels)) return res as ArchiveSummary;
  return completeArchive(res.archive_id, signal);
}

export async function uploadArchiveFiles(
  files: File[],
  onProgress?: (pct: number) => void,
  signal?: AbortSignal
): Promise<ArchiveSummary> {
  if (files.length === 0) throw new Error('Select at least one archive file.');
  signal?.throwIfAborted();

  if (files.length === 1 && files[0].size >= ARCHIVE_CHUNK_THRESHOLD) {
    const file = files[0];
    onProgress?.(0);
    const init = await importJSON<{ archive_id: string; upload_url?: string; offset?: number }>(
      '/api/v1/imports/archives',
      {
        method: 'POST',
        headers: { 'Content-Type': 'application/json' },
        body: JSON.stringify({ filename: file.name, total_size: file.size }),
        signal
      }
    );
    let offset = init.offset ?? 0;
    const patchPath = init.upload_url || `/api/v1/imports/archives/${encodeURIComponent(init.archive_id)}`;
    while (offset < file.size) {
      signal?.throwIfAborted();
      const end = Math.min(offset + ARCHIVE_CHUNK_SIZE, file.size);
      const chunk = file.slice(offset, end);
      const next = await importJSON<{ archive_id: string; offset: number }>(patchPath, {
        method: 'PATCH',
        headers: {
          'Content-Type': 'application/octet-stream',
          'X-Upload-Offset': String(offset)
        },
        body: chunk,
        signal
      });
      offset = typeof next?.offset === 'number' && next.offset > offset ? next.offset : end;
      onProgress?.(Math.min(98, Math.round((offset / file.size) * 98)));
    }
    const summary = await completeArchive(init.archive_id, signal);
    onProgress?.(100);
    return summary;
  }

  const form = new FormData();
  if (files.length === 1) {
    form.append('file', files[0], files[0].name);
  } else {
    for (const file of files) {
      const rel = (file as File & { webkitRelativePath?: string }).webkitRelativePath || file.name;
      form.append('files', file, rel);
    }
  }
  onProgress?.(25);
  const res = await importJSON<Partial<ArchiveSummary> & { archive_id: string }>('/api/v1/imports/archives', {
    method: 'POST',
    body: form,
    signal
  });
  onProgress?.(85);
  const summary = res.format && Array.isArray(res.channels)
    ? (res as ArchiveSummary)
    : await completeArchive(res.archive_id, signal);
  onProgress?.(100);
  return summary;
}

export function createImportBatch(
  req: CreateImportBatchRequest,
  signal?: AbortSignal
): Promise<ImportBatch> {
  return importJSON<ImportBatch>('/api/v1/imports/batches', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(req),
    signal
  });
}

export async function listImportBatches(signal?: AbortSignal): Promise<ImportBatch[]> {
  const res = await importJSON<ImportBatch[] | { batches: ImportBatch[] }>('/api/v1/imports/batches', { signal });
  return Array.isArray(res) ? res : (res?.batches ?? []);
}

export async function fetchActiveImportBatch(signal?: AbortSignal): Promise<ImportBatch | null> {
  try {
    const batches = await listImportBatches(signal);
    return batches.find((b) => isActiveImportStatus(b.status)) ?? null;
  } catch {
    return null;
  }
}

export function getImportBatch(batchId: string, signal?: AbortSignal): Promise<ImportBatch> {
  return importJSON<ImportBatch>(`/api/v1/imports/batches/${encodeURIComponent(batchId)}`, { signal });
}

export function updateImportBatch(
  batchId: string,
  patch: UpdateImportBatchRequest,
  signal?: AbortSignal
): Promise<{ batch: ImportBatch; selection_reset: boolean }> {
  return importJSON<{ batch: ImportBatch; selection_reset: boolean }>(
    `/api/v1/imports/batches/${encodeURIComponent(batchId)}`,
    {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(patch),
      signal
    }
  );
}

export async function deleteImportBatch(batchId: string): Promise<void> {
  await importJSON(`/api/v1/imports/batches/${encodeURIComponent(batchId)}`, { method: 'DELETE' });
}

export async function fetchImportPreview(
  batchId: string,
  params: { cursor?: string | null; limit?: number } = {},
  signal?: AbortSignal
): Promise<PreviewPageResponse> {
  const res = await importJSON<PreviewPageResponse>(`/api/v1/imports/batches/${encodeURIComponent(batchId)}/preview`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      ...(params.cursor ? { cursor: params.cursor } : {}),
      ...(params.limit ? { limit: params.limit } : {})
    }),
    signal
  });
  return {
    ...res,
    items: (res.items ?? []).map(normalizePreviewMessage)
  };
}

// Always proxy Discord preview media through wzyrmd so raw CDN URLs never load in the browser.
export function importPreviewMediaUrl(batchId: string, attRef: string, proxyUrl?: string): string {
  if (proxyUrl && proxyUrl.startsWith('/api/v1/imports/')) {
    return resolveAssetUrl(proxyUrl);
  }
  return resolveAssetUrl(
    `/api/v1/imports/batches/${encodeURIComponent(batchId)}/media/${encodeURIComponent(attRef)}`
  );
}

export function updateImportSelection(
  batchId: string,
  selection: SelectionSpec,
  signal?: AbortSignal
): Promise<{ batch?: ImportBatch; selection?: SelectionSpec }> {
  return importJSON<{ batch?: ImportBatch; selection?: SelectionSpec }>(
    `/api/v1/imports/batches/${encodeURIComponent(batchId)}/selection`,
    {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(selection),
      signal
    }
  );
}

export function startImportBatch(
  batchId: string,
  body: { session_id?: string; refresh_session_id?: string; skip_preview?: boolean } = {},
  signal?: AbortSignal
): Promise<ImportBatch> {
  return importJSON<ImportBatch>(`/api/v1/imports/batches/${encodeURIComponent(batchId)}/start`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body),
    signal
  });
}

export function pauseImportBatch(batchId: string): Promise<ImportBatch> {
  return importJSON<ImportBatch>(`/api/v1/imports/batches/${encodeURIComponent(batchId)}/pause`, {
    method: 'POST'
  });
}

export function resumeImportBatch(
  batchId: string,
  body: { session_id?: string; refresh_session_id?: string } = {}
): Promise<ImportBatch> {
  return importJSON<ImportBatch>(`/api/v1/imports/batches/${encodeURIComponent(batchId)}/resume`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body)
  });
}

export function cancelImportBatch(batchId: string): Promise<ImportBatch> {
  return importJSON<ImportBatch>(`/api/v1/imports/batches/${encodeURIComponent(batchId)}/cancel`, {
    method: 'POST'
  });
}

export function rollbackImportBatch(batchId: string): Promise<ImportBatch> {
  return importJSON<ImportBatch>(`/api/v1/imports/batches/${encodeURIComponent(batchId)}/rollback`, {
    method: 'POST'
  });
}
