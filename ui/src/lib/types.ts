import type { ThemeMode } from './theme';

export interface Category {
  id: string;
  name: string;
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
  category_id?: string | null;
  position: number;
  kind: 'stream' | 'scratchpad';
  default_view: 'stream' | 'grid';
  default_ttl_sec?: number | null;
  item_count: number;
  pinned_count?: number;
  threads?: Thread[];
  created_at: string;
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
  thumb_url?: string;
  content_url: string;
  waveform?: number[];
  extracted_text?: string;
  created_at: string;
}

export interface LinkEmbed {
  id: string;
  item_id: string;
  url: string;
  canonical_url?: string;
  domain: string;
  title?: string;
  description?: string;
  image_url?: string;
  favicon_url?: string;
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

export interface Item {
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
  // Client-only state for offline capture queue
  _queued?: boolean;
  _queueId?: string;
}

export interface PluginAction {
  plugin: string;
  id: string;
  label: string;
  description?: string;
  scope: 'channel' | 'thread' | 'item';
}

export interface ServerInfo {
  version: string;
  storage_backend: string;
  tailscale_mode: string;
  ffmpeg_enabled: boolean;
  ytdlp_enabled?: boolean;
  auto_download_x_media?: boolean;
  actor_id?: string;
}

export interface TailscaleStatus {
  mode: string;
  installed: boolean;
  connected: boolean;
  dns_name?: string;
  tailnet_name?: string;
  serve_active: boolean;
  serve_url?: string;
}

export interface StorageStatus {
  backend: string;
  blob_dir?: string;
  total_blobs: number;
  total_bytes: number;
  views_mirror?: boolean;
  cow_enabled: boolean;
}

export interface HubRuntimeStatus {
  version: string;
  listen: string;
  data_dir?: string;
  uptime_sec: number;
  ffmpeg_enabled: boolean;
  ytdlp_enabled?: boolean;
  auto_download_x_media?: boolean;
  item_count: number;
  channel_count: number;
  pinned_count: number;
}

export interface StatusResponse {
  tailscale: TailscaleStatus;
  storage: StorageStatus;
  hub: HubRuntimeStatus;
}

export interface UserPrefs {
  theme?: ThemeMode;
  hotkeys?: Record<string, string>;
  onboarding_complete?: boolean;
  sidebar_collapsed?: boolean;
  auto_download_x_media?: boolean;
  [key: string]: unknown;
}

export interface BootstrapResponse {
  latest_seq: number;
  categories: Category[];
  channels: Channel[];
  tags: Tag[];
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
  seq: number;
  type: string;
  channel_id?: string;
  thread_id?: string | null;
  item_id?: string;
  actor_id?: string;
  timestamp: string;
  payload?: any;
}

export type GlobalLens = 'everything' | 'media' | 'audio' | 'link' | 'file' | 'pinned';

export type NavTarget =
  | { kind: 'lens'; lens: GlobalLens }
  | { kind: 'channel'; slug: string; threadId?: string | null }
  | { kind: 'tag'; tag: string };

export interface QueuedDrop {
  id: string;
  channelSlug: string;
  channelId: string;
  threadId?: string | null;
  body: string;
  files: { name: string; type: string; size: number; blob: Blob }[];
  createdAt: string;
  sourceDevice: string;
}
