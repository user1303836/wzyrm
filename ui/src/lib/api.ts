import type { Piece } from './pieces';
import { libraryParams, type LibraryQuery, type LibraryPage } from './library.ts';
import { legacyLibrary } from './legacyLibrary.ts';
import { compareVersions } from './updates.ts';
import { applyChannelMerge, mergeChannel, type ChannelUpdate } from './channels.ts';
import { applyChannelMove, type ChannelMove } from './channelOrder.ts';
import type { ChannelFolder, FolderImportResult } from './channelFolder';
import type { ShelfTarget } from './shelf';
import type { ShareApproval } from './sharePreview';
import type {
  APIToken,
  AssetUsage,
  Attachment,
  AttachmentLocationResponse,
  AttachmentMetadataResponse,
  AutoExtractResponse,
  BackupConnection,
  BackupInspectResponse,
  BackupProvider,
  BackupReview,
  BackupSettings,
  BackupSource,
  BackupRestoreResponse,
  BackupStatus,
  BatchItemsPayload,
  BatchItemsResponse,
  BootstrapResponse,
  Category,
  Channel,
  ChannelMergedEvent,
  CreateTabDumpPayload,
  CreateTabDumpResponse,
  DevicesListResponse,
  DiscoveryConfigResponse,
  HandoffInspectResponse,
  HandoffState,
  InstallMediaToolsResponse,
  InstallYtdlpResponse,
  ImageSignature,
  Item,
  ItemsAround,
  ItemsPage,
  LinkEmbed,
  MergeChannelsPreviewResponse,
  MergeChannelsRequest,
  MergeChannelsResponse,
  TrashEntry,
  TrashKind,
  NearbyDiscoveryResponse,
  OfflinePin,
  OfflinePinsResponse,
  OfflinePinTargetKind,
  PairedDevice,
  PairingApproveResponse,
  PairingMethod,
  PairingPollResponse,
  PairingSessionCreated,
  RoutingRule,
  SavedView,
  SavedViewState,
  SearchSort,
  SemanticGridQuery,
  SemanticGridResponse,
  ShareLink,
  ShareStatus,
  StatusResponse,
  StorageInspectResponse,
  StorageMigrationCleanupResponse,
  StorageMigrationState,
  StorageReconnectResponse,
  StorageVolume,
  TabDumpDetailResponse,
  TailscaleActionResponse,
  Thread,
  UserPrefs,
  WSEvent
} from './types';
import type { CustomThemeMeta, ThemeDiagnostic, ThemeValidationResult } from './theme';
import { detectDefaultDevice } from './format.ts';

const CHUNK_THRESHOLD_BYTES = 8 * 1024 * 1024; // >= 8 MB uses resumable chunked upload
const CHUNK_SIZE_BYTES = 4 * 1024 * 1024;
const HUB_URL_STORAGE_KEY = 'wzyrm_hub_url';
const TOKEN_STORAGE_KEY = 'wzyrm_token';

function isTauriOrigin(): boolean {
  if (typeof window === 'undefined') return false;
  return (
    window.location.protocol === 'tauri:' ||
    window.location.hostname === 'tauri.localhost' ||
    '__TAURI_INTERNALS__' in window ||
    '__TAURI__' in window
  );
}

export class HttpError extends Error {
  status: number;
  data?: Record<string, unknown>;
  constructor(status: number, message: string, data?: Record<string, unknown>) {
    super(message);
    this.name = 'HttpError';
    this.status = status;
    this.data = data;
  }
}

let libraryRelocatedHandler: ((targetUrl: string, libraryId?: string) => void) | null = null;

export function setLibraryRelocatedHandler(
  fn: ((targetUrl: string, libraryId?: string) => void) | null
): void {
  libraryRelocatedHandler = fn;
}

export function notifyLibraryRelocated(targetUrl: string, libraryId?: string): void {
  if (targetUrl) libraryRelocatedHandler?.(targetUrl, libraryId);
}

function isLocalHostSpec(hostPort: string): boolean {
  const host = hostPort.split('/')[0].toLowerCase();
  if (host.startsWith('[::1]') || host.startsWith('::1')) return true;
  const [rawBare, port] = host.split(':');
  const bare = rawBare.replace(/\.$/, '');
  if (
    bare === 'localhost' ||
    bare === '127.0.0.1' ||
    bare === '0.0.0.0' ||
    bare.endsWith('.local') ||
    bare.endsWith('.lan') ||
    bare.startsWith('192.168.') ||
    bare.startsWith('10.')
  ) {
    return true;
  }
  const m = bare.match(/^172\.(\d+)\./);
  if (m) {
    const second = Number(m[1]);
    if (second >= 16 && second <= 31) return true;
  }
  const cgnat = bare.match(/^100\.(\d+)\./);
  if (cgnat && port && port !== '443') {
    const second = Number(cgnat[1]);
    if (second >= 64 && second <= 127) return true;
  }
  return false;
}

export function normalizeHubUrl(raw: string): string {
  const trimmed = raw.trim().replace(/\/+$/, '');
  if (!trimmed) return '';
  if (!/^https?:\/\//i.test(trimmed)) {
    const scheme = isLocalHostSpec(trimmed) ? 'http' : 'https';
    const cleaned = trimmed.replace(/^([^/?#]+?)\.($|[:/?#])/, '$1$2');
    return `${scheme}://${cleaned}`;
  }
  return trimmed.replace(/^(https?:\/\/[^/?#]+?)\.($|[:/?#])/i, '$1$2');
}

export function isLoopbackHub(url: string): boolean {
  return /^https?:\/\/(?:localhost|127\.0\.0\.1|\[::1\])(?=[:/]|$)/i.test(url);
}

export function getHubBaseUrl(): string {
  try {
    const saved = localStorage.getItem(HUB_URL_STORAGE_KEY);
    if (saved !== null && saved.trim() !== '') {
      return normalizeHubUrl(saved);
    }
  } catch {}
  // In packaged Tauri webview (tauri://localhost, http://tauri.localhost, or custom Tauri scheme),
  // default to the local wzyrmd hub instead of relative paths against the Tauri asset origin.
  if (
    typeof window !== 'undefined' &&
    (window.location.protocol === 'tauri:' ||
      window.location.hostname === 'tauri.localhost' ||
      (isTauriOrigin() && window.location.port !== '5173'))
  ) {
    return 'http://127.0.0.1:7433';
  }
  return '';
}

export function getEffectiveHubUrl(): string {
  const base = getHubBaseUrl();
  if (base) return base;
  if (typeof window !== 'undefined' && /^https?:$/i.test(window.location.protocol)) {
    // In Vite dev inside Tauri, Vite proxies /api to 127.0.0.1:7433; native Rust side needs real URL
    if (isTauriOrigin() && window.location.port === '5173') {
      return 'http://127.0.0.1:7433';
    }
    return window.location.origin;
  }
  return 'http://127.0.0.1:7433';
}

export function setHubBaseUrl(url: string): void {
  try {
    const norm = url.trim() ? normalizeHubUrl(url) : '';
    if (norm) {
      localStorage.setItem(HUB_URL_STORAGE_KEY, norm);
    } else {
      localStorage.removeItem(HUB_URL_STORAGE_KEY);
    }
  } catch {}
}

export function getAuthToken(): string | null {
  try {
    const t = localStorage.getItem(TOKEN_STORAGE_KEY);
    return t && t.trim() ? t.trim() : null;
  } catch {
    return null;
  }
}

export function setAuthToken(token: string | null): void {
  try {
    if (token && token.trim()) {
      localStorage.setItem(TOKEN_STORAGE_KEY, token.trim());
    } else {
      localStorage.removeItem(TOKEN_STORAGE_KEY);
    }
  } catch {}
}

export function isSameHubOrigin(targetUrl: string): boolean {
  if (typeof window === 'undefined') return false;
  try {
    const baseOrigin = new URL(getEffectiveHubUrl(), window.location.origin).origin;
    const targetOrigin = new URL(targetUrl, window.location.origin).origin;
    return targetOrigin === baseOrigin;
  } catch {
    return false;
  }
}

export function sameOriginAuthHeaders(targetUrl: string): Record<string, string> {
  const tok = getAuthToken();
  if (tok && isSameHubOrigin(targetUrl)) {
    return { Authorization: `Bearer ${tok}` };
  }
  return {};
}

export function resolveApiUrl(path: string): string {
  if (!path) return '';
  if (/^(https?:|blob:|data:)/i.test(path) || path.startsWith('//')) return path;
  const base = getHubBaseUrl();
  if (!base) return path;
  return path.startsWith('/') ? `${base}${path}` : `${base}/${path}`;
}

export { appendAssetQueryParam } from './assetUrl.ts';

export function resolveAssetUrl(path?: string): string {
  if (!path) return '';
  const resolved = resolveApiUrl(path);
  if (/^(blob:|data:)/i.test(resolved)) return resolved;
  const tok = getAuthToken();
  if (tok && isSameHubOrigin(resolved)) {
    try {
      const u = new URL(resolved, typeof window !== 'undefined' ? window.location.origin : 'http://127.0.0.1:7433');
      if (u.pathname.startsWith('/api/')) {
        const sep = resolved.includes('?') ? '&' : '?';
        return `${resolved}${sep}token=${encodeURIComponent(tok)}`;
      }
    } catch {}
  }
  return resolved;
}

export function fileLink(attachment: Attachment): string {
  const url = new URL(resolveApiUrl(attachment.content_url), window.location.origin);
  url.searchParams.delete('token');
  return url.href;
}

export function getDownloadUrl(contentUrl: string): string {
  const resolved = resolveAssetUrl(contentUrl);
  const sep = resolved.includes('?') ? '&' : '?';
  return `${resolved}${sep}download=1`;
}

export const clientId = Array.from(crypto.getRandomValues(new Uint32Array(4)), (n) => n.toString(16)).join('-');
const hubsWithoutClientId = new Set<string>();

function baseHeaders(extra: Record<string, string> = {}, overrideToken?: string | null): Record<string, string> {
  const h: Record<string, string> = {
    'X-Device-Name': detectDefaultDevice(),
    ...extra
  };
  if (/[^\x20-\x7e]/.test(h['X-Device-Name'])) delete h['X-Device-Name'];
  const tok = overrideToken !== undefined ? overrideToken : getAuthToken();
  if (tok) h['Authorization'] = `Bearer ${tok}`;
  return h;
}

async function reqJSON<T>(path: string, init: RequestInit = {}): Promise<T> {
  const headers = baseHeaders(init.headers as Record<string, string> | undefined);
  // Only writes can echo a tab ID. Pre-0.3 hubs reject this header during CORS preflight.
  if (init.method && init.method !== 'GET' && !path.startsWith('/api/v1/audio?') && !hubsWithoutClientId.has(getEffectiveHubUrl())) {
    headers['X-Wzyrm-Client'] = clientId;
  }
  const resp = await fetch(resolveApiUrl(path), { ...init, headers });
  if (!resp.ok) {
    let msg = `HTTP ${resp.status}`;
    let data: Record<string, unknown> | undefined;
    try {
      const err = (await resp.json()) as Record<string, unknown>;
      data = err;
      if (typeof err?.error === 'string' && err.error) msg = err.error;
      if (
        resp.status === 409 &&
        err?.error === 'library_relocated' &&
        typeof err?.relocated_to === 'string' &&
        err.relocated_to
      ) {
        libraryRelocatedHandler?.(
          err.relocated_to,
          typeof err.library_id === 'string' ? err.library_id : undefined
        );
      }
    } catch {}
    throw new HttpError(resp.status, msg, data);
  }
  if (resp.status === 204) return undefined as T;
  return (await resp.json()) as T;
}

export async function fetchWorkspaceBundle(title: string, targets: ShelfTarget[]) {
  const response = await fetch(resolveApiUrl('/api/v1/export/bundle'), {
    method: 'POST',
    headers: baseHeaders({ 'Content-Type': 'application/json' }),
    body: JSON.stringify({ title, targets })
  });
  if (!response.ok || !response.headers.get('Content-Type')?.includes('application/zip')) {
    if (response.status === 403) throw new Error('You don’t have access to every item in this export.');
    if (response.status === 404) throw new Error('A file or post is no longer available.');
    throw new Error('Could not export these items. Check your hub connection.');
  }
  return response;
}

export async function testHubConnection(
  hubUrl: string,
  token?: string | null,
  signal?: AbortSignal
): Promise<{ ok: boolean; status?: StatusResponse; error?: string; retryable?: boolean; needsApproval?: boolean }> {
  const base = normalizeHubUrl(hubUrl);
  if (!base) return { ok: false, error: 'Enter a hub URL', retryable: false };
  const loopback = isLoopbackHub(base);
  const ctrl = new AbortController();
  const abort = () => ctrl.abort();
  const timer = setTimeout(abort, 8000);
  signal?.addEventListener('abort', abort);
  try {
    signal?.throwIfAborted();
    const resp = await fetch(`${base}/api/v1/status`, {
      headers: baseHeaders({}, token ?? null),
      cache: 'no-store',
      redirect: 'error',
      signal: ctrl.signal
    });
    if (resp.status === 401 || resp.status === 403) {
      return {
        ok: false,
        retryable: false,
        needsApproval: !loopback,
        error: loopback
          ? 'The local hub requires an access token. Check your local hub settings.'
          : 'This library needs approval. Request access, enter the 6-digit code, or paste a pairing link from Add a device.'
      };
    }
    if (!resp.ok) {
      return {
        ok: false,
        retryable: resp.status === 408 || resp.status === 429 || resp.status >= 500,
        error: loopback
          ? 'The local hub responded with an unexpected error. Try restarting it or check the app logs.'
          : 'Check the address or paste a fresh pairing link.'
      };
    }
    const status = (await resp.json()) as StatusResponse;
    return { ok: true, status };
  } catch {
    return {
      ok: false,
      retryable: !signal?.aborted,
      error: loopback
        ? 'Couldn’t reach the local hub on this computer. Check that it is running and try again.'
        : 'Couldn’t reach this library. Check that the computer is awake and both devices are on the same Wi-Fi or Tailscale.'
    };
  } finally {
    signal?.removeEventListener('abort', abort);
    clearTimeout(timer);
  }
}

export async function fetchBootstrap(signal?: AbortSignal): Promise<BootstrapResponse> {
  const url = getEffectiveHubUrl();
  const boot = await reqJSON<BootstrapResponse>('/api/v1/bootstrap', { signal, cache: 'no-store', priority: signal ? 'low' : 'auto' });
  const version = boot.status?.hub?.version || boot.server_info?.version;
  if (version && compareVersions(version, '0.3.0') === -1) hubsWithoutClientId.add(url);
  else hubsWithoutClientId.delete(url);
  return boot;
}

export function sendToClipboard(itemId: string, files?: string | string[]): Promise<{ ok: boolean }> {
  const selection = Array.isArray(files) ? { attachment_ids: files } : { attachment_id: files };
  return reqJSON('/api/v1/items/' + encodeURIComponent(itemId) + '/clipboard', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ source_device: detectDefaultDevice(), ...selection })
  });
}

export async function fetchStatus(refresh = false): Promise<StatusResponse> {
  return reqJSON<StatusResponse>(refresh ? '/api/v1/status?refresh=1' : '/api/v1/status', { cache: 'no-store' });
}

export function fetchShareStatus(signal: AbortSignal) {
  return reqJSON<ShareStatus>('/api/v1/status?view=sharing', { signal, cache: 'no-store' });
}

export async function reconnectStorage(): Promise<StorageReconnectResponse> {
  return reqJSON<StorageReconnectResponse>('/api/v1/storage/reconnect', {
    method: 'POST'
  });
}

async function deviceRequest<T>(path: string, init: RequestInit, timeoutMs = 15_000): Promise<T> {
  const controller = new AbortController();
  const abort = () => controller.abort();
  const timer = setTimeout(abort, timeoutMs);
  init.signal?.addEventListener('abort', abort);
  try {
    init.signal?.throwIfAborted();
    return await reqJSON<T>(path, { ...init, cache: 'no-store', signal: controller.signal });
  } catch (err) {
    if (controller.signal.aborted && !init.signal?.aborted) {
      throw new Error('The library took too long to respond. Check your connection and try again.');
    }
    throw err;
  } finally {
    clearTimeout(timer);
    init.signal?.removeEventListener('abort', abort);
  }
}

export async function createPairingSession(method: PairingMethod): Promise<PairingSessionCreated> {
  return deviceRequest<PairingSessionCreated>('/api/v1/pairing', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ method })
  });
}

export async function getPairingSession(id: string, signal?: AbortSignal): Promise<PairingPollResponse> {
  return deviceRequest<PairingPollResponse>(`/api/v1/pairing/${encodeURIComponent(id)}`, { signal });
}

export async function approvePairingSession(id: string): Promise<PairingApproveResponse> {
  return deviceRequest<PairingApproveResponse>(`/api/v1/pairing/${encodeURIComponent(id)}/approve`, {
    method: 'POST'
  });
}

export async function denyPairingSession(id: string): Promise<void> {
  await deviceRequest(`/api/v1/pairing/${encodeURIComponent(id)}/deny`, {
    method: 'POST'
  });
}

export async function listDevices(): Promise<DevicesListResponse> {
  return reqJSON<DevicesListResponse>('/api/v1/devices');
}

export async function renameDevice(id: string, name: string): Promise<PairedDevice> {
  return reqJSON<PairedDevice>(`/api/v1/devices/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ name })
  });
}

export async function revokeDevice(id: string): Promise<void> {
  await reqJSON(`/api/v1/devices/${encodeURIComponent(id)}`, {
    method: 'DELETE'
  });
}

export async function enableTailscaleServe(): Promise<TailscaleActionResponse> {
  // The CLI can wait 15 seconds for consent before the hub probes status.
  return deviceRequest<TailscaleActionResponse>('/api/v1/tailscale/enable-serve', { method: 'POST' }, 25_000);
}

export async function disableTailscaleServe(): Promise<TailscaleActionResponse> {
  return reqJSON<TailscaleActionResponse>('/api/v1/tailscale/disable-serve', {
    method: 'POST'
  });
}

export async function startEmbeddedTailscale(): Promise<TailscaleActionResponse> {
  return deviceRequest<TailscaleActionResponse>('/api/v1/tailscale/tsnet/start', {
    method: 'POST'
  });
}

export async function stopEmbeddedTailscale(): Promise<TailscaleActionResponse> {
  return reqJSON<TailscaleActionResponse>('/api/v1/tailscale/tsnet/stop', {
    method: 'POST'
  });
}

export async function listStorageVolumes(): Promise<StorageVolume[]> {
  const res = await reqJSON<StorageVolume[] | { volumes: StorageVolume[] }>('/api/v1/storage/volumes');
  return Array.isArray(res) ? res : (res?.volumes ?? []);
}

export async function inspectStorageDestination(
  path: string,
  mode: 'storage' | 'backup' = 'storage'
): Promise<StorageInspectResponse> {
  return reqJSON<StorageInspectResponse>('/api/v1/storage/inspect', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ path, mode })
  });
}

export async function getStorageMigration(): Promise<StorageMigrationState> {
  return reqJSON<StorageMigrationState>('/api/v1/storage/migration');
}

export async function startStorageMigration(
  targetPath: string,
  volumeLabel?: string
): Promise<StorageMigrationState> {
  return reqJSON<StorageMigrationState>('/api/v1/storage/migration/start', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      target_path: targetPath,
      ...(volumeLabel ? { volume_label: volumeLabel } : {})
    })
  });
}

export async function cancelStorageMigration(): Promise<StorageMigrationState> {
  return reqJSON<StorageMigrationState>('/api/v1/storage/migration/cancel', {
    method: 'POST'
  });
}

export async function cleanupStorageMigration(): Promise<StorageMigrationCleanupResponse> {
  return reqJSON<StorageMigrationCleanupResponse>('/api/v1/storage/migration/cleanup', {
    method: 'POST'
  });
}

export async function listOfflinePins(): Promise<OfflinePinsResponse> {
  return reqJSON<OfflinePinsResponse>('/api/v1/offline-pins');
}

export async function addOfflinePin(
  targetKind: OfflinePinTargetKind,
  targetId: string
): Promise<OfflinePinsResponse & { ok?: boolean; pin?: OfflinePin }> {
  return reqJSON<OfflinePinsResponse & { ok?: boolean; pin?: OfflinePin }>('/api/v1/offline-pins', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ target_kind: targetKind, target_id: targetId })
  });
}

export async function removeOfflinePin(
  targetKind: OfflinePinTargetKind,
  targetId: string
): Promise<void> {
  await reqJSON(
    `/api/v1/offline-pins/${encodeURIComponent(targetKind)}/${encodeURIComponent(targetId)}`,
    { method: 'DELETE' }
  );
}

function backupRequest<T>(action: string, body?: unknown, method = 'POST'): Promise<T> {
  return reqJSON<T>('/api/v1/backups/' + action, {
    method,
    cache: 'no-store',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body)
  });
}

export function getBackupStatus() {
  return backupRequest<BackupStatus>('status', undefined, 'GET');
}

export function getBackupProviders() {
  return backupRequest<BackupProvider[]>('providers', undefined, 'GET');
}

export function issueBackupKey() {
  return backupRequest<{ recovery_key: string }>('key');
}

export function startBackupSignIn(provider: BackupProvider['id']) {
  return backupRequest<BackupConnection>('oauth/start', { provider });
}

export function getBackupSignIn(connection_id: string) {
  return backupRequest<BackupConnection>('oauth/status', { connection_id });
}

export function forgetBackupSignIn(connection_id: string) {
  return backupRequest<{ ok: boolean }>('oauth/cancel', { connection_id });
}

export function reviewBackup(settings: BackupSettings) {
  return backupRequest<BackupReview>('review', settings);
}

export function updateBackupConfig(settings: BackupSettings) {
  return backupRequest<BackupStatus>('config', settings, 'PUT');
}

export function runBackupNow(action: 'run' | 'verify' = 'run') {
  return backupRequest<{ ok: boolean; status: BackupStatus; error?: string }>(action);
}

export function cancelBackup() {
  return backupRequest<BackupStatus>('cancel');
}

export function disconnectBackup() {
  return backupRequest<BackupStatus>('disconnect');
}

export function inspectBackup(source: BackupSource) {
  return backupRequest<BackupInspectResponse>('inspect', source);
}

export function restoreBackup(payload: BackupSource & {
  library_id: string;
  snapshot: string;
  target: BackupInspectResponse['target'];
  confirm_replace: boolean;
}) {
  return backupRequest<BackupRestoreResponse>('restore', payload);
}

export async function discoverNearbyHubs(): Promise<NearbyDiscoveryResponse> {
  return reqJSON<NearbyDiscoveryResponse>('/api/v1/discovery/nearby');
}

export async function getDiscoveryConfig(signal?: AbortSignal): Promise<DiscoveryConfigResponse> {
  return deviceRequest<DiscoveryConfigResponse>('/api/v1/discovery/config', { signal });
}

export async function updateDiscoveryConfig(
  lanDiscoveryEnabled: boolean
): Promise<DiscoveryConfigResponse> {
  return deviceRequest<DiscoveryConfigResponse>('/api/v1/discovery/config', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ enabled: lanDiscoveryEnabled })
  });
}

export async function inspectLibraryHandoff(
  targetUrl: string,
  token?: string
): Promise<HandoffInspectResponse> {
  return reqJSON<HandoffInspectResponse>('/api/v1/handoff/inspect', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      target_url: targetUrl,
      ...(token?.trim() ? { token: token.trim() } : {})
    })
  });
}

export async function startLibraryHandoff(payload: {
  target_url: string;
  token?: string;
  retire_source?: boolean;
}): Promise<HandoffState> {
  return reqJSON<HandoffState>('/api/v1/handoff/start', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      target_url: payload.target_url,
      ...(payload.token?.trim() ? { token: payload.token.trim() } : {}),
      retire_source: payload.retire_source ?? true
    })
  });
}

export async function getLibraryHandoffStatus(): Promise<HandoffState> {
  return reqJSON<HandoffState>('/api/v1/handoff/status');
}

export async function unretireLibrary(): Promise<{ ok?: boolean }> {
  return reqJSON<{ ok?: boolean }>('/api/v1/handoff/unretire', {
    method: 'POST'
  });
}

export async function fetchPrefs(): Promise<UserPrefs> {
  return reqJSON<UserPrefs>('/api/v1/prefs');
}

export async function updatePrefs(patch: UserPrefs): Promise<UserPrefs> {
  return reqJSON<UserPrefs>('/api/v1/prefs', {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(patch)
  });
}

export interface PageCursor {
  before?: string;
  after?: string;
  around?: string;
  offset?: number;
}

// A new scope is created on hub switches, live changes and date/type filters.
const legacyLibraries = new WeakMap<LibraryQuery['scope'], {
  query: LibraryQuery;
  items: Item[];
  page: ReturnType<typeof legacyLibrary>;
}>();

async function legacyLibraryItems({ scope, lens }: LibraryQuery, signal: AbortSignal) {
  const search = lens === 'files' ? scope.search?.trim() || undefined : undefined;
  // Older hubs group documents with generic files and omit media-only posts from type=file.
  const types = lens === 'audio' ? ['audio'] : search ? [undefined] : scope.kind === 'all'
    ? ['file', 'audio', 'media'] : [scope.kind === 'other' || scope.kind === 'document' ? 'file' : scope.kind];
  const items = new Map<string, Item>();
  for (const type of types) {
    const cursors = new Set<string>();
    const cursor: PageCursor = {};
    while (true) {
      signal.throwIfAborted();
      const result = await fetchItemsPage({ type, search, date: scope, cursor, sort: 'newest', limit: 200, signal });
      signal.throwIfAborted();
      for (const item of result.items) items.set(item.id, item);
      if (!result.has_older) break;
      const last = result.items.at(-1)?.id;
      if (!last || cursors.has(last)) throw new Error('The hub returned a repeated item cursor.');
      cursors.add(last);
      if (search) cursor.offset = (cursor.offset ?? 0) + result.items.length;
      else cursor.before = last;
    }
  }
  return [...items.values()];
}

export async function fetchLibraryPage(query: LibraryQuery, offset: number, limit: number, signal: AbortSignal) {
  signal.throwIfAborted();
  const cached = legacyLibraries.get(query.scope);
  if (cached?.query.lens === query.lens) {
    if (cached.query !== query) {
      cached.page = legacyLibrary(cached.items, query);
      cached.query = query;
    }
    return cached.page(offset, limit);
  }
  const params = libraryParams(query, offset, limit);
  const estimates = query.lens === 'audio' && query.estimates && Object.keys(query.estimates).length;
  try {
    return await reqJSON<LibraryPage>(`/api/v1/${query.lens}?${params}`, estimates ? {
      signal, method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(query.estimates)
    } : { signal });
  } catch (error) {
    if (!(error instanceof HttpError && error.status === 404)) throw error;
  }
  const items = await legacyLibraryItems(query, signal);
  const page = legacyLibrary(items, query);
  legacyLibraries.set(query.scope, { query, items, page });
  return page(offset, limit);
}

export async function fetchSemanticGrid(
  query: SemanticGridQuery,
  signal?: AbortSignal
): Promise<SemanticGridResponse> {
  const p = new URLSearchParams();
  if (query.q !== undefined && query.q !== '') {
    p.set('q', query.q);
  } else {
    if (query.channel) p.set('channel', query.channel);
    if (query.threadId) p.set('thread_id', query.threadId);
    if (query.lens && query.lens !== 'everything') p.set('lens', query.lens === 'file' ? 'files' : query.lens);
    if (query.lens === 'recent') p.set('device', detectDefaultDevice());
    if (query.type && query.type !== 'all') p.set('type', query.type);
    if (query.date?.after) p.set('after', query.date.after);
    if (query.date?.before) p.set('before', query.date.before);
  }
  if (query.mode && query.mode !== 'semantic') p.set('mode', query.mode);
  if (query.limit) p.set('limit', String(query.limit));
  if (query.topics) p.set('topics', String(query.topics));
  const qs = p.toString();
  return reqJSON<SemanticGridResponse>(qs ? `/api/v1/semantic-grid?${qs}` : '/api/v1/semantic-grid', { signal });
}

export async function fetchItemsPage(opts: {
  channel?: string;
  repliesOnly?: boolean;
  threadId?: string | null;
  lens?: string;
  type?: string;
  date?: { after?: string; before?: string } | null;
  search?: string;
  sort: SearchSort;
  cursor: PageCursor;
  limit: number;
  signal: AbortSignal;
}): Promise<ItemsPage> {
  const { cursor, limit, signal } = opts;
  const p = new URLSearchParams({ page: '1', limit: String(limit) });
  if (opts.search !== undefined) {
    p.set('q', opts.search);
    p.set('sort', opts.sort);
    if (cursor.offset) p.set('offset', String(cursor.offset));
    const result = await reqJSON<SearchPage & Partial<ItemsPage>>(`/api/v1/search?${p}`, { signal });
    const items = result.results ?? [];
    return {
      items, total_count: result.total_count ?? null, archive_count: result.total_count ?? null,
      has_older: result.has_older ?? items.length === limit, has_newer: false
    };
  }
  const path = opts.channel ? `/api/v1/channels/${encodeURIComponent(opts.channel)}/items` : '/api/v1/items';
  if (opts.threadId) p.set('thread_id', opts.threadId);
  if (opts.repliesOnly) p.set('replies_only', 'true');
  if (opts.lens && opts.lens !== 'everything') p.set('lens', opts.lens === 'file' ? 'files' : opts.lens);
  if (opts.lens === 'recent') p.set('device', detectDefaultDevice());
  if (opts.type) p.set('type', opts.type);
  if (opts.date?.after) p.set('after', opts.date.after);
  if (opts.date?.before) p.set('before', opts.date.before);
  if (cursor.before) p.set('before_id', cursor.before);
  if (cursor.after) p.set('after_id', cursor.after);
  if (cursor.around) p.set('around', cursor.around);
  const result = await reqJSON<ItemsPage | Item[]>(`${path}?${p}`, { signal });
  if (!Array.isArray(result)) return result;
  return { items: result, total_count: null, archive_count: null, has_older: result.length === limit, has_newer: false };
}

export async function fetchGlobalItems(
  lens: string,
  before?: string,
  limit = 80,
  opts?: { type?: string; ext?: string; after?: string; beforeDate?: string; date?: string; signal?: AbortSignal }
): Promise<Item[]> {
  const p = new URLSearchParams({ limit: String(limit) });
  if (lens && lens !== 'everything') p.set('lens', lens);
  if (lens === 'recent') p.set('device', detectDefaultDevice());
  if (opts?.type) p.set('type', opts.type);
  if (opts?.ext) p.set('ext', opts.ext);
  if (opts?.after) p.set('after', opts.after);
  if (opts?.date) p.set('date', opts.date);
  if (opts?.beforeDate) p.set('before', opts.beforeDate);
  if (before) p.set(opts?.beforeDate ? 'before_id' : 'before', before);
  return reqJSON<Item[]>(`/api/v1/items?${p.toString()}`, { signal: opts?.signal });
}

export async function fetchChannelItems(
  idOrSlug: string,
  opts: {
    threadId?: string | null;
    arenaSlug?: string;
    repliesOnly?: boolean;
    lens?: string;
    type?: string;
    ext?: string;
    after?: string;
    beforeDate?: string;
    date?: string;
    before?: string;
    limit?: number;
    signal?: AbortSignal;
  } = {}
): Promise<Item[]> {
  const p = new URLSearchParams({ limit: String(opts.limit ?? 80) });
  if (opts.threadId) p.set('thread_id', opts.threadId);
  if (opts.arenaSlug) p.set('arena_slug', opts.arenaSlug);
  if (opts.repliesOnly) p.set('replies_only', 'true');
  if (opts.lens) p.set('lens', opts.lens);
  if (opts.type) p.set('type', opts.type);
  if (opts.ext) p.set('ext', opts.ext);
  if (opts.after) p.set('after', opts.after);
  if (opts.date) p.set('date', opts.date);
  if (opts.beforeDate) p.set('before', opts.beforeDate);
  if (opts.before) p.set(opts.beforeDate ? 'before_id' : 'before', opts.before);
  return reqJSON<Item[]>(`/api/v1/channels/${encodeURIComponent(idOrSlug)}/items?${p.toString()}`, { signal: opts.signal });
}

export async function fetchItem(id: string, signal?: AbortSignal): Promise<Item> {
  return reqJSON<Item>(`/api/v1/items/${encodeURIComponent(id)}`, { signal });
}

export function postUsage(libraryId: string, itemId: string, use: AssetUsage) {
  return reqJSON<{ ok: boolean }>('/api/v1/usage', {
    method: 'POST', keepalive: true,
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ ...use, library_id: libraryId, item_id: itemId })
  });
}

export function fetchUsage(query: string, limit: number, signal: AbortSignal) {
  const params = new URLSearchParams({ limit: String(limit) });
  if (query) params.set('q', query);
  return reqJSON<Item[]>(`/api/v1/usage?${params}`, { signal });
}

export function fetchItemsAround(id: string, windowSec = 3600, limit = 80, signal?: AbortSignal): Promise<ItemsAround> {
  const params = new URLSearchParams({ window_sec: String(windowSec), limit: String(limit) });
  return reqJSON<ItemsAround>(`/api/v1/items/${encodeURIComponent(id)}/around?${params}`, { signal });
}

export type SearchPage = {
  query: string;
  results: Item[];
  total_count?: number;
  has_older?: boolean;
  has_more?: boolean;
  signature?: ImageSignature;
  indexing?: boolean;
};

export function searchPage(query: string, limit = 60, signal?: AbortSignal, sort?: SearchSort, offset = 0) {
  const p = new URLSearchParams({ page: '1', q: query, limit: String(limit) });
  if (offset) p.set('offset', String(offset));
  if (sort) p.set('sort', sort === 'oldest' ? 'newest' : sort);
  return reqJSON<SearchPage>(`/api/v1/search?${p}`, { signal });
}

export function searchSimilar(source: string | File | ImageSignature, query: string, signal: AbortSignal, offset = 0, limit = 40) {
  const params = new URLSearchParams({ page: '1', q: query, limit: String(limit), offset: String(offset) });
  if (typeof source === 'string') {
    return reqJSON<SearchPage>(`/api/v1/attachments/${encodeURIComponent(source)}/similar?${params}`, { signal });
  }
  const upload = source instanceof File;
  return reqJSON<SearchPage>(`/api/v1/search/similar?${params}`, {
    method: 'POST', signal, headers: { 'Content-Type': upload ? source.type || 'application/octet-stream' : 'application/json' },
    body: upload ? source : JSON.stringify(source)
  });
}

export async function createCategory(
  name: string,
  opts?: { position?: number; icon?: string; tint?: string }
): Promise<Category> {
  return reqJSON<Category>('/api/v1/categories', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ name, ...(opts ?? {}) })
  });
}

export async function updateCategory(
  id: string,
  patch: Partial<{ name: string; position: number; collapsed: boolean; icon: string; tint: string }>
): Promise<Category | { ok?: boolean } | void> {
  return reqJSON<Category | { ok?: boolean } | void>(`/api/v1/categories/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(patch)
  });
}

export async function deleteCategory(id: string): Promise<void> {
  await reqJSON(`/api/v1/categories/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

export function fetchChannels(): Promise<Channel[]> {
  return reqJSON<Channel[]>('/api/v1/channels');
}

export function reorderChannels(move: ChannelMove): Promise<WSEvent> {
  return reqJSON<WSEvent>('/api/v1/channels/reorder', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(move)
  });
}

export async function createChannel(payload: {
  name: string;
  icon?: string;
  tint?: string;
  category_id?: string | null;
  kind?: 'stream' | 'scratchpad';
  default_view?: 'stream' | 'grid' | 'semantic';
  default_ttl_sec?: number | null;
}): Promise<Channel> {
  return reqJSON<Channel>('/api/v1/channels', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  });
}

export async function updateChannel(
  idOrSlug: string,
  patch: Partial<Pick<Channel, 'name' | 'slug' | 'icon' | 'tint' | 'category_id' | 'position' | 'default_view' | 'default_ttl_sec'>> &
    { clear_category?: boolean; clear_ttl?: boolean }
): Promise<ChannelUpdate> {
  return reqJSON<ChannelUpdate>(`/api/v1/channels/${encodeURIComponent(idOrSlug)}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(patch)
  });
}

export async function deleteChannel(idOrSlug: string): Promise<void> {
  await reqJSON(`/api/v1/channels/${encodeURIComponent(idOrSlug)}`, { method: 'DELETE' });
}

function channelFolderPath(id: string) {
  return `/api/v1/channels/${encodeURIComponent(id)}/local-folder`;
}

export function fetchChannelFolder(id: string, signal?: AbortSignal) {
  return reqJSON<ChannelFolder>(channelFolderPath(id), { cache: 'no-store', signal });
}

export function setChannelFolder(id: string, path: string | null, signal?: AbortSignal) {
  return reqJSON<ChannelFolder>(channelFolderPath(id), path === null ? { method: 'DELETE', signal } : {
    method: 'PUT', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ path }), signal
  });
}

export function importChannelFolder(id: string, signal?: AbortSignal) {
  return reqJSON<FolderImportResult>(channelFolderPath(id) + '/import', { method: 'POST', signal });
}

export async function previewMergeChannels(
  payload: MergeChannelsRequest,
  signal?: AbortSignal
): Promise<MergeChannelsPreviewResponse> {
  return reqJSON<MergeChannelsPreviewResponse>('/api/v1/channels/merge/preview', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
    signal
  });
}

export async function mergeChannels(payload: MergeChannelsRequest): Promise<MergeChannelsResponse> {
  return reqJSON<MergeChannelsResponse>('/api/v1/channels/merge', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  });
}

export function fetchChannelThreads(channel: string, signal?: AbortSignal) {
  return reqJSON<Thread[]>(`/api/v1/channels/${encodeURIComponent(channel)}/threads?archived=true`, { signal });
}

export async function createThread(
  channelIdOrSlug: string,
  payload: { title: string; icon?: string; parent_item_id?: string | null }
): Promise<Thread> {
  return reqJSON<Thread>(`/api/v1/channels/${encodeURIComponent(channelIdOrSlug)}/threads`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  });
}

export async function deleteThread(id: string): Promise<void> {
  await reqJSON(`/api/v1/threads/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

export interface UploadProgress {
  filename: string;
  loaded: number;
  total: number;
}

export async function uploadFileChunked(
  file: File | Blob,
  filename: string,
  mimeType: string,
  onProgress?: (p: UploadProgress) => void
): Promise<string> {
  const sess = await reqJSON<{ id: string; received_bytes: number }>('/api/v1/uploads', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      filename,
      mime_type: mimeType || 'application/octet-stream',
      total_size: file.size
    })
  });

  let offset = 0;
  while (offset < file.size) {
    const end = Math.min(offset + CHUNK_SIZE_BYTES, file.size);
    const slice = file.slice(offset, end);
    await reqJSON(`/api/v1/uploads/${encodeURIComponent(sess.id)}`, {
      method: 'PATCH',
      headers: { 'X-Upload-Offset': String(offset) },
      body: slice
    });
    offset = end;
    onProgress?.({ filename, loaded: offset, total: file.size });
  }

  await reqJSON(`/api/v1/uploads/${encodeURIComponent(sess.id)}/complete`, { method: 'POST' });
  return sess.id;
}

export async function postItem(
  channelIdOrSlug: string,
  opts: {
    captureId?: string;
    body?: string;
    threadId?: string | null;
    files?: { file: File | Blob; name: string; type: string }[];
    refItemIds?: string[];
    refRelation?: string;
    metadata?: Record<string, unknown>;
    onProgress?: (p: UploadProgress) => void;
  }
): Promise<Item> {
  const files = opts.files ?? [];
  const hasLarge = files.some((f) => f.file.size >= CHUNK_THRESHOLD_BYTES);

  if (files.length > 0 && !hasLarge && !opts.metadata && !(opts.refItemIds && opts.refItemIds.length > 0)) {
    const form = new FormData();
    if (opts.captureId) form.append('capture_id', opts.captureId);
    if (opts.body) form.append('body', opts.body);
    if (opts.threadId) form.append('thread_id', opts.threadId);
    form.append('source_device', detectDefaultDevice());
    for (const f of files) {
      form.append('files', f.file, f.name);
    }
    return reqJSON<Item>(`/api/v1/channels/${encodeURIComponent(channelIdOrSlug)}/items`, {
      method: 'POST',
      priority: 'high',
      body: form
    });
  }

  const uploadIds: string[] = [];
  for (const f of files) {
    const uid = await uploadFileChunked(f.file, f.name, f.type, opts.onProgress);
    uploadIds.push(uid);
  }

  return reqJSON<Item>(`/api/v1/channels/${encodeURIComponent(channelIdOrSlug)}/items`, {
    method: 'POST',
    priority: 'high',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      capture_id: opts.captureId,
      body: opts.body ?? '',
      thread_id: opts.threadId ?? null,
      source_device: detectDefaultDevice(),
      upload_ids: uploadIds,
      ref_item_ids: opts.refItemIds ?? [],
      ref_relation: opts.refRelation,
      metadata: opts.metadata
    })
  });
}

export function savePiece(channel: string | undefined, piece: Piece, options?: { file: Blob; name: string } | { captureId: string }): Promise<Item> {
  if (!channel) throw new Error('Choose an available channel before saving.');
  if (piece.derived_kind === 'video_clip') {
    return reqJSON<Item>(`/api/v1/attachments/${encodeURIComponent(piece.source_attachment_id)}/clips`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        channel_id: channel, start_ms: piece.start_ms, end_ms: piece.end_ms,
        capture_id: options && 'captureId' in options ? options.captureId : undefined,
        source_device: detectDefaultDevice()
      })
    });
  }
  const rendered = options && 'file' in options ? options : undefined;
  const body = piece.derived_kind === 'article_quote'
    ? `${piece.quote.split('\n').map((line) => `> ${line}`).join('\n')}\n\n— ${piece.source_title}\n${piece.source_url}`
    : undefined;
  return postItem(channel, {
    body, files: rendered ? [{ ...rendered, type: piece.derived_kind === 'audio_edit' ? 'audio/wav' : 'image/png' }] : undefined,
    refItemIds: piece.derived_kind === 'tab_collection' ? piece.tab_ids : [piece.source_item_id],
    refRelation: 'derived', metadata: piece
  });
}

export function copyItems(channelId: string, entries: ShelfTarget[], threadId?: string): Promise<Item[]> {
  return reqJSON<Item[]>('/api/v1/channels/' + encodeURIComponent(channelId) + '/items/copy', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ entries, thread_id: threadId })
  });
}

export function postShelfReference(channelId: string, body: string, entries: ShelfTarget[], threadId?: string, captureId?: string): Promise<Item> {
  return postItem(channelId, {
    body, threadId, captureId,
    refItemIds: [...new Set(entries.map((target) => target.item_id))],
    metadata: { kind: 'shelf_collection', shelf_entries: entries }
  });
}

export async function updateItem(
  id: string,
  patch: Partial<{
    body: string;
    expected_body: string;
    pinned: boolean;
    channel_id: string;
    channel_slug: string;
    thread_id: string;
    clear_thread: boolean;
    expires_at: string;
    clear_expiry: boolean;
    remove_rule_tags: string[];
    add_ref_ids: string[];
    metadata_patch: Record<string, unknown>;
  }>,
  atSeq?: number
): Promise<Item> {
  if (atSeq !== undefined && (!Number.isSafeInteger(atSeq) || atSeq < 1)) throw new Error('Missing item revision.');
  const suffix = atSeq === undefined ? '' : '/at/' + atSeq;
  return reqJSON<Item>(`/api/v1/items/${encodeURIComponent(id)}${suffix}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(patch)
  });
}

export function listTrash(countOnly = false, signal?: AbortSignal) {
  return reqJSON<{ items: TrashEntry[]; total_count: number; version?: string }>(
    '/api/v1/trash' + (countOnly ? '?count_only=true' : ''), { signal });
}

export function restoreDeleted(kind: TrashKind, id: string, version: string) {
  return reqJSON<Item>(`/api/v1/${kind}s/${encodeURIComponent(id)}/restore?version=${encodeURIComponent(version)}`, { method: 'POST' });
}

export function purgeTrash(version: string, entry?: TrashEntry) {
  if (!version) throw new Error('Refresh Recently Deleted before deleting again.');
  const path = entry ? `${entry.kind}/${encodeURIComponent(entry.id)}` : 'empty';
  return reqJSON<{ purged: number; cleanup_pending: boolean }>(`/api/v1/trash/${path}?version=${encodeURIComponent(version)}`, {
    method: entry ? 'DELETE' : 'POST'
  });
}

export function renameAttachment(attachmentId: string, filename: string): Promise<Item> {
  return reqJSON<Item>(`/api/v1/attachments/${encodeURIComponent(attachmentId)}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ filename })
  });
}

export function deleteAttachment(id: string, seq: number) {
  if (!Number.isSafeInteger(seq) || seq <= 0) throw new Error('Refresh this post before removing files.');
  return reqJSON<{ item_id: string; item?: Item; item_deleted: boolean; deleted_at?: string; cleanup_pending: boolean }>(
    `/api/v1/attachments/${encodeURIComponent(id)}/at/${seq}`, { method: 'DELETE' }
  );
}

export function deleteItem(id: string) {
  return reqJSON<{ deleted_at?: string }>(`/api/v1/items/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

export async function modifyItemTags(
  id: string,
  add: string[],
  remove: string[] = []
): Promise<Item> {
  return reqJSON<Item>(`/api/v1/items/${encodeURIComponent(id)}/tags`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ add, remove })
  });
}

export function modifyAttachmentTags(attachmentId: string, add: string[], remove: string[] = []): Promise<Item> {
  return reqJSON<Item>(`/api/v1/attachments/${encodeURIComponent(attachmentId)}/tags`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ add, remove })
  });
}

export async function listTokens(): Promise<APIToken[]> {
  return reqJSON<APIToken[]>('/api/v1/tokens');
}

export async function createToken(
  name: string,
  scopes: string[]
): Promise<{ token: string; meta: APIToken }> {
  return reqJSON<{ token: string; meta: APIToken }>('/api/v1/tokens', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ name, scopes })
  });
}

export async function revokeToken(id: string): Promise<void> {
  await reqJSON(`/api/v1/tokens/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

export async function listSavedViews(): Promise<SavedView[]> {
  return reqJSON<SavedView[]>('/api/v1/views');
}

export async function createSavedView(payload: {
  name: string;
  query: string;
  view_state?: SavedViewState;
  icon?: string;
  position?: number;
}): Promise<SavedView> {
  return reqJSON<SavedView>('/api/v1/views', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  });
}

export function updateSavedView(id: string, patch: Partial<Pick<SavedView, 'name' | 'query' | 'view_state'>>): Promise<SavedView> {
  return reqJSON<SavedView>(`/api/v1/views/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(patch)
  });
}

export async function deleteSavedView(view: SavedView): Promise<void> {
  await reqJSON(`/api/v1/views/${encodeURIComponent(view.id)}/if-current`, {
    method: 'DELETE', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(view)
  });
}

export async function listRoutingRules(): Promise<RoutingRule[]> {
  return reqJSON<RoutingRule[]>('/api/v1/rules');
}

export async function createRoutingRule(payload: {
  name: string;
  enabled?: boolean;
  priority?: number;
  match_channel?: string;
  match_domain?: string;
  match_kind?: string;
  match_ext?: string;
  match_contains?: string;
  action_channel_slug?: string;
  action_add_tags?: string[];
}): Promise<RoutingRule> {
  return reqJSON<RoutingRule>('/api/v1/rules', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  });
}

export async function updateRoutingRule(
  id: string,
  patch: Partial<{
    name: string;
    enabled: boolean;
    priority: number;
    match_channel: string;
    match_domain: string;
    match_kind: string;
    match_ext: string;
    match_contains: string;
    action_channel_slug: string;
    action_add_tags: string[];
  }>
): Promise<RoutingRule> {
  return reqJSON<RoutingRule>(`/api/v1/rules/${encodeURIComponent(id)}`, {
    method: 'PATCH',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(patch)
  });
}

export async function deleteRoutingRule(id: string): Promise<void> {
  await reqJSON(`/api/v1/rules/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

export async function listShares(signal?: AbortSignal): Promise<ShareLink[]> {
  return reqJSON<ShareLink[]>('/api/v1/shares', { signal });
}

export async function createShare(payload: {
  item_ids: string[];
  attachment_ids?: string[];
  include_post?: boolean;
  include_body?: boolean;
  live?: boolean;
  preview?: ShareApproval[];
  expires_at?: string;
  ttl_sec?: number;
  title?: string;
}): Promise<ShareLink> {
  return reqJSON<ShareLink>('/api/v1/shares', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  });
}

export async function deleteShare(id: string): Promise<void> {
  await reqJSON(`/api/v1/shares/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

export async function listCustomThemes(signal?: AbortSignal): Promise<CustomThemeMeta[]> {
  return reqJSON<CustomThemeMeta[]>('/api/v1/themes', { signal });
}

function normalizeDiagnostics(raw: unknown, defaultSeverity: 'error' | 'warning'): ThemeDiagnostic[] {
  if (!Array.isArray(raw)) return [];
  const out: ThemeDiagnostic[] = [];
  for (const item of raw) {
    if (typeof item === 'string' && item.trim()) {
      out.push({ severity: defaultSeverity, code: defaultSeverity, message: item.trim() });
    } else if (item && typeof item === 'object' && typeof (item as { message?: unknown }).message === 'string') {
      const d = item as Record<string, unknown>;
      out.push({
        severity: d.severity === 'warning' ? 'warning' : d.severity === 'error' ? 'error' : defaultSeverity,
        code: typeof d.code === 'string' && d.code ? d.code : defaultSeverity,
        message: String(d.message),
        line: typeof d.line === 'number' ? d.line : undefined,
        column: typeof d.column === 'number' ? d.column : undefined,
        field: typeof d.field === 'string' ? d.field : undefined,
        suggestion: typeof d.suggestion === 'string' ? d.suggestion : undefined
      });
    }
  }
  return out;
}

function normalizeValidationResponse(data: Record<string, unknown>): ThemeValidationResult {
  const errors = normalizeDiagnostics(data.errors, 'error');
  const warnings = normalizeDiagnostics(data.warnings, 'warning');
  const rawMeta = data.meta && typeof data.meta === 'object' ? (data.meta as Record<string, unknown>) : undefined;
  return {
    valid: typeof data.valid === 'boolean' ? data.valid : errors.length === 0,
    slug: typeof data.slug === 'string' && data.slug ? data.slug : undefined,
    revision: typeof data.revision === 'string' && data.revision ? data.revision : undefined,
    size_bytes: typeof data.size_bytes === 'number' ? data.size_bytes : undefined,
    meta: rawMeta
      ? {
          name: typeof rawMeta.name === 'string' ? rawMeta.name : undefined,
          author: typeof rawMeta.author === 'string' ? rawMeta.author : undefined,
          appearance: rawMeta.appearance === 'dark' ? 'dark' : 'light',
          description: typeof rawMeta.description === 'string' ? rawMeta.description : undefined,
          swatches: Array.isArray(rawMeta.swatches)
            ? rawMeta.swatches.filter((s): s is string => typeof s === 'string')
            : undefined
        }
      : undefined,
    errors,
    warnings,
    source: 'server'
  };
}

function buildThemeFormData(payload: {
  id?: string;
  css: string;
  replace?: boolean;
  ifRevision?: string;
  filename?: string;
}): FormData {
  const form = new FormData();
  const fname = payload.filename?.trim() || `${payload.id?.trim() || 'theme'}.css`;
  form.append('file', new Blob([payload.css], { type: 'text/css; charset=utf-8' }), fname);
  if (payload.id) form.append('id', payload.id);
  if (payload.replace !== undefined) form.append('replace', String(payload.replace));
  if (payload.ifRevision) form.append('if_revision', payload.ifRevision);
  return form;
}

export async function validateCustomTheme(payload: {
  id?: string;
  css: string;
  filename?: string;
  signal?: AbortSignal;
}): Promise<ThemeValidationResult | null> {
  const send = async (asMultipart: boolean) => {
    const headers = baseHeaders(asMultipart ? {} : { 'Content-Type': 'application/json' });
    if (!hubsWithoutClientId.has(getEffectiveHubUrl())) {
      headers['X-Wzyrm-Client'] = clientId;
    }
    const body = asMultipart
      ? buildThemeFormData({ id: payload.id, css: payload.css, filename: payload.filename })
      : JSON.stringify({ id: payload.id || undefined, css: payload.css });
    return fetch(resolveApiUrl('/api/v1/themes/validate'), {
      method: 'POST',
      headers,
      body,
      signal: payload.signal
    });
  };

  let resp = await send(typeof FormData !== 'undefined' && typeof Blob !== 'undefined');
  if (resp.status === 415) {
    resp = await send(false);
  }
  if (resp.status === 404) {
    // Older hub without /api/v1/themes/validate: caller falls back to local validation.
    return null;
  }
  let data: Record<string, unknown> | undefined;
  try {
    data = (await resp.json()) as Record<string, unknown>;
  } catch {}

  if (resp.ok && data) {
    return normalizeValidationResponse(data);
  }
  if (resp.status === 400 && data && (Array.isArray(data.errors) || typeof data.valid === 'boolean')) {
    return normalizeValidationResponse({ ...data, valid: false });
  }
  const msg =
    (typeof data?.error === 'string' && data.error) ||
    (resp.status === 401 || resp.status === 403
      ? 'Permission denied while validating theme.'
      : `HTTP ${resp.status}`);
  throw new HttpError(resp.status, msg, data);
}

export async function uploadCustomTheme(payload: {
  id?: string;
  css: string;
  replace?: boolean;
  ifRevision?: string;
  filename?: string;
  signal?: AbortSignal;
}): Promise<CustomThemeMeta> {
  const send = async (asMultipart: boolean) => {
    const headers = baseHeaders(asMultipart ? {} : { 'Content-Type': 'application/json' });
    if (!hubsWithoutClientId.has(getEffectiveHubUrl())) {
      headers['X-Wzyrm-Client'] = clientId;
    }
    const body = asMultipart
      ? buildThemeFormData(payload)
      : JSON.stringify({
          id: payload.id || undefined,
          css: payload.css,
          ...(payload.replace !== undefined ? { replace: payload.replace } : {}),
          ...(payload.ifRevision ? { if_revision: payload.ifRevision } : {})
        });
    return fetch(resolveApiUrl('/api/v1/themes'), {
      method: 'POST',
      headers,
      body,
      signal: payload.signal
    });
  };

  let resp = await send(typeof FormData !== 'undefined' && typeof Blob !== 'undefined');
  if (resp.status === 415) {
    resp = await send(false);
  }
  if (!resp.ok) {
    let msg = `HTTP ${resp.status}`;
    let data: Record<string, unknown> | undefined;
    try {
      const err = (await resp.json()) as Record<string, unknown>;
      data = err;
      if (typeof err?.error === 'string' && err.error) msg = err.error;
    } catch {}
    throw new HttpError(resp.status, msg, data);
  }
  return (await resp.json()) as CustomThemeMeta;
}

export async function deleteCustomTheme(id: string): Promise<void> {
  await reqJSON(`/api/v1/themes/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

export function installFFmpeg(signal?: AbortSignal) {
  return reqJSON<{ ok: boolean; installed: boolean; managed: boolean; ffmpeg_path: string; ffprobe_path: string }>(
    '/api/v1/tools/ffmpeg/install', { method: 'POST', signal }
  );
}

export async function installYtdlp(retryItemId?: string, signal?: AbortSignal): Promise<InstallYtdlpResponse> {
  return reqJSON<InstallYtdlpResponse>('/api/v1/tools/ytdlp/install', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(retryItemId ? { retry_item_id: retryItemId } : {}),
    signal
  });
}

export async function installMediaTools(opts?: {
  retryItemId?: string;
  forceUpdate?: boolean;
  signal?: AbortSignal;
}): Promise<InstallMediaToolsResponse> {
  const body: Record<string, unknown> = {};
  if (opts?.retryItemId) {
    body.retry_item_id = opts.retryItemId;
    body.item_id = opts.retryItemId;
  }
  if (opts?.forceUpdate) body.force_update = true;
  try {
    return await reqJSON<InstallMediaToolsResponse>('/api/v1/tools/media/install', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(body),
      signal: opts?.signal
    });
  } catch (err) {
    // Older hubs expose /api/v1/tools/ytdlp/install instead of the unified endpoint.
    if (err instanceof HttpError && err.status === 404) {
      const legacy = await installYtdlp(opts?.retryItemId, opts?.signal);
      return {
        ok: legacy.ok,
        ready: legacy.installed,
        installed: legacy.installed,
        managed: legacy.managed,
        version: legacy.version,
        path: legacy.path,
        ytdlp: {
          installed: legacy.installed,
          managed: legacy.managed,
          version: legacy.version,
          path: legacy.path
        }
      };
    }
    throw err;
  }
}

export async function retryItemMedia(itemId: string): Promise<{ ok?: boolean }> {
  return reqJSON<{ ok?: boolean }>(`/api/v1/items/${encodeURIComponent(itemId)}/retry-media`, {
    method: 'POST'
  });
}

export async function createTabDump(
  channelIdOrSlug: string,
  payload: CreateTabDumpPayload
): Promise<CreateTabDumpResponse> {
  return reqJSON<CreateTabDumpResponse>(
    `/api/v1/channels/${encodeURIComponent(channelIdOrSlug)}/tab-dumps`,
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({
        ...payload,
        source_device: payload.source_device || detectDefaultDevice()
      })
    }
  );
}

export async function fetchTabDump(itemId: string): Promise<TabDumpDetailResponse> {
  return reqJSON<TabDumpDetailResponse>(`/api/v1/tab-dumps/${encodeURIComponent(itemId)}`);
}

export async function autoExtractTabDump(itemId: string): Promise<AutoExtractResponse> {
  return reqJSON<AutoExtractResponse>(
    `/api/v1/tab-dumps/${encodeURIComponent(itemId)}/auto-extract`,
    {
      method: 'POST'
    }
  );
}

export async function batchItems(payload: BatchItemsPayload): Promise<BatchItemsResponse> {
  return reqJSON<BatchItemsResponse>('/api/v1/items/batch', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  });
}

export async function fetchAttachmentLocation(attachmentId: string): Promise<AttachmentLocationResponse> {
  return reqJSON<AttachmentLocationResponse>(
    `/api/v1/attachments/${encodeURIComponent(attachmentId)}/location`
  );
}

export async function fetchAttachmentMetadata(attachmentId: string, signal?: AbortSignal): Promise<AttachmentMetadataResponse> {
  return reqJSON<AttachmentMetadataResponse>(
    `/api/v1/attachments/${encodeURIComponent(attachmentId)}/metadata`, { signal }
  );
}

export async function uploadExtIcon(ext: string, pngBytes: Uint8Array): Promise<boolean> {
  try {
    const body = new Blob([pngBytes as BlobPart], { type: 'image/png' });
    const resp = await fetch(resolveApiUrl(`/api/v1/ext-icons/${encodeURIComponent(ext)}`), {
      method: 'PUT',
      headers: baseHeaders({ 'Content-Type': 'image/png', 'X-Wzyrm-Icon-Source': 'registered' }),
      body
    });
    return resp.ok;
  } catch {
    return false;
  }
}

export async function invokePluginAction(
  plugin: string,
  action: string,
  payload: Record<string, unknown>
): Promise<{ ok: boolean; output?: string }> {
  return reqJSON(`/api/v1/plugins/actions/${encodeURIComponent(plugin)}/${encodeURIComponent(action)}`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload)
  });
}

function buildWebSocketUrl(qs: URLSearchParams): string {
  const base = getHubBaseUrl();
  if (base) {
    try {
      const u = new URL(base);
      const wsProto = u.protocol === 'https:' ? 'wss:' : 'ws:';
      return `${wsProto}//${u.host}/api/v1/events?${qs.toString()}`;
    } catch {}
  }
  if (typeof window !== 'undefined' && (window.location.protocol === 'tauri:' || window.location.hostname === 'tauri.localhost')) {
    const eff = getEffectiveHubUrl();
    try {
      const u = new URL(eff);
      const wsProto = u.protocol === 'https:' ? 'wss:' : 'ws:';
      return `${wsProto}//${u.host}/api/v1/events?${qs.toString()}`;
    } catch {
      return `ws://127.0.0.1:7433/api/v1/events?${qs.toString()}`;
    }
  }
  const proto = location.protocol === 'https:' ? 'wss:' : 'ws:';
  return `${proto}//${location.host}/api/v1/events?${qs.toString()}`;
}

export function watchChannelUpdates(
  boot: BootstrapResponse,
  onChange: (channels: Channel[], merged?: ChannelMergedEvent) => void,
  onStatus?: (status: StatusResponse) => void,
  onConnectionChange?: (connected: boolean) => void
) {
  let { latest_seq: since, channels } = boot;
  return connectEventSocket({
    getSinceSeq: () => since,
    onStatusChange: (connected) => onConnectionChange?.(connected),
    onEvent: (ev) => {
      since = Math.max(since, ev.seq || 0);
      if (ev.type === 'status.updated' && ev.payload?.hub) return onStatus?.(ev.payload);
      let merged: ChannelMergedEvent | undefined;
      if (ev.type === 'channel.deleted') {
        channels = channels.filter(c => c.id !== ev.channel_id);
      } else if (ev.type === 'channel.merged' && ev.payload?.target_channel?.id) {
        merged = ev.payload as ChannelMergedEvent;
        channels = applyChannelMerge(channels, merged);
      } else if (ev.type === 'channel.created' && ev.payload?.id && ev.payload.slug) {
        if (channels.some(c => c.id === ev.payload.id)) return;
        channels = [...channels, ev.payload];
      } else if (ev.type === 'channel.updated' && ev.payload?.id && ev.payload.slug) {
        channels = mergeChannel(channels, ev.payload);
      } else if (ev.type === 'channels.reordered' && ev.payload?.channel_id) {
        channels = applyChannelMove(channels, ev.payload);
      } else return;
      onChange(channels, merged);
    }
  });
}

export async function cacheLinkMedia(linkId: string): Promise<{ link: LinkEmbed; item: Item }> {
  return reqJSON<{ link: LinkEmbed; item: Item }>(
    `/api/v1/links/${encodeURIComponent(linkId)}/cache-media`,
    { method: 'POST' }
  );
}

export async function refreshLinkArticle(linkId: string): Promise<{ link: LinkEmbed; item: Item }> {
  return reqJSON<{ link: LinkEmbed; item: Item }>(
    `/api/v1/links/${encodeURIComponent(linkId)}/refresh`,
    { method: 'POST' }
  );
}

export interface TakeAttachment {
  id: string;
  item_id: string;
  channel_id: string;
  filename: string;
  mime_type: string;
  size: number;
  sha256: string;
  duration_ms?: number | null;
  sort_order: number;
  audition_eligible?: boolean;
}

export interface TakeMatchedPost {
  item_id: string;
  item_seq: number;
  channel_id: string;
  channel_slug: string;
  channel_name: string;
  created_at: string;
  snippet: string;
  matched: TakeAttachment[];
  matched_count: number;
  companions: TakeAttachment[];
  companion_overflow?: boolean;
}

export interface TakeCapabilities {
  can_read_content: boolean;
  can_jump_channel: boolean;
}

export type TakeLookupStatus =
  | 'ok'
  | 'not_found'
  | 'no_companions'
  | 'too_many_posts'
  | 'too_many_companions';

export interface TakeLookupResponse {
  status: TakeLookupStatus;
  scoped_channel_id: string;
  posts: TakeMatchedPost[];
  capabilities: TakeCapabilities;
}

export interface TakeVerifyTarget {
  item_id: string;
  attachment_id: string;
  expected_channel: string;
  expected_hash: string;
  expected_size: number;
}

export interface TakeVerifyResponse {
  ok: boolean;
  verified_count: number;
}

export class TakeProtocolError extends Error {
  constructor(message = 'The hub returned an unexpected response.') {
    super(message);
    this.name = 'TakeProtocolError';
  }
}

const VALID_TAKE_STATUSES = new Set<string>([
  'ok',
  'not_found',
  'no_companions',
  'too_many_posts',
  'too_many_companions'
]);
const TAKE_SHA256_RE = /^[0-9a-f]{64}$/;
const TAKE_ISO_TIMESTAMP_RE =
  /^(\d{4})-(\d{2})-(\d{2})[T ](\d{2}):(\d{2}):(\d{2})(?:\.(\d+))?(Z|[+-]\d{2}:\d{2})$/;
const MAX_TAKE_POSTS = 8;
const MAX_TAKE_COMPANIONS_PER_POST = 16;
const MAX_TAKE_MATCHED_EXAMPLES_PER_POST = 16;

function isPlainObject(value: unknown): value is Record<string, unknown> {
  return typeof value === 'object' && value !== null && !Array.isArray(value);
}

function isNonBlankString(value: unknown): value is string {
  return typeof value === 'string' && value.trim().length > 0;
}

// F11: reject impossible calendar dates (e.g. 2026-02-31T12:00:00Z) that JS Date.parse would silently roll over.
function isValidTakeTimestamp(value: unknown): value is string {
  if (typeof value !== 'string') return false;
  const match = TAKE_ISO_TIMESTAMP_RE.exec(value);
  if (!match) return false;
  const year = Number(match[1]);
  const month = Number(match[2]);
  const day = Number(match[3]);
  const hour = Number(match[4]);
  const minute = Number(match[5]);
  const second = Number(match[6]);
  if (month < 1 || month > 12 || day < 1 || day > 31) return false;
  if (hour > 23 || minute > 59 || second > 59) return false;
  const utc = new Date(Date.UTC(year, month - 1, day));
  if (
    utc.getUTCFullYear() !== year ||
    utc.getUTCMonth() !== month - 1 ||
    utc.getUTCDate() !== day
  ) {
    return false;
  }
  const tz = match[8];
  if (tz !== 'Z') {
    const offH = Number(tz.slice(1, 3));
    const offM = Number(tz.slice(4, 6));
    if (offH > 23 || offM > 59) return false;
  }
  return !Number.isNaN(Date.parse(value));
}

function validateTakeAttachment(raw: unknown, parentItemId: string, parentChannelId: string): TakeAttachment {
  if (!isPlainObject(raw)) {
    throw new TakeProtocolError('Malformed attachment in Take response.');
  }
  if (
    !isNonBlankString(raw.id) ||
    typeof raw.item_id !== 'string' || raw.item_id !== parentItemId ||
    typeof raw.channel_id !== 'string' || raw.channel_id !== parentChannelId ||
    !isNonBlankString(raw.filename) ||
    typeof raw.mime_type !== 'string' ||
    typeof raw.size !== 'number' || !Number.isInteger(raw.size) || raw.size < 0 ||
    typeof raw.sha256 !== 'string' || !TAKE_SHA256_RE.test(raw.sha256) ||
    typeof raw.sort_order !== 'number' || !Number.isFinite(raw.sort_order)
  ) {
    throw new TakeProtocolError('Malformed attachment fields in Take response.');
  }
  if (raw.duration_ms !== undefined && raw.duration_ms !== null && (typeof raw.duration_ms !== 'number' || !Number.isFinite(raw.duration_ms))) {
    throw new TakeProtocolError('Malformed attachment duration in Take response.');
  }
  if (raw.audition_eligible !== undefined && typeof raw.audition_eligible !== 'boolean') {
    throw new TakeProtocolError('Malformed audition eligibility in Take response.');
  }
  return {
    id: raw.id,
    item_id: raw.item_id,
    channel_id: raw.channel_id,
    filename: raw.filename,
    mime_type: raw.mime_type,
    size: raw.size,
    sha256: raw.sha256,
    duration_ms: raw.duration_ms as number | null | undefined,
    sort_order: raw.sort_order,
    ...(raw.audition_eligible !== undefined ? { audition_eligible: raw.audition_eligible } : {})
  };
}

function validateTakePost(
  raw: unknown,
  seenAttachmentIds: Set<string>,
  requestedSha256?: string
): TakeMatchedPost {
  if (!isPlainObject(raw)) {
    throw new TakeProtocolError('Malformed post in Take response.');
  }
  if (
    !isNonBlankString(raw.item_id) ||
    typeof raw.item_seq !== 'number' || !Number.isFinite(raw.item_seq) ||
    !isNonBlankString(raw.channel_id) ||
    typeof raw.channel_slug !== 'string' ||
    typeof raw.channel_name !== 'string' ||
    !isValidTakeTimestamp(raw.created_at) ||
    typeof raw.snippet !== 'string' ||
    !Array.isArray(raw.matched) || raw.matched.length < 1 || raw.matched.length > MAX_TAKE_MATCHED_EXAMPLES_PER_POST ||
    !Array.isArray(raw.companions) || raw.companions.length > MAX_TAKE_COMPANIONS_PER_POST
  ) {
    throw new TakeProtocolError('Malformed post fields in Take response.');
  }
  if (raw.companion_overflow !== undefined && typeof raw.companion_overflow !== 'boolean') {
    throw new TakeProtocolError('Malformed companion overflow flag in Take response.');
  }
  let matchedCount: number;
  if (raw.matched_count !== undefined) {
    if (
      typeof raw.matched_count !== 'number' ||
      !Number.isInteger(raw.matched_count) ||
      raw.matched_count < raw.matched.length
    ) {
      throw new TakeProtocolError('Malformed matched_count in Take response.');
    }
    matchedCount = raw.matched_count;
  } else {
    matchedCount = raw.matched.length;
  }

  const matched: TakeAttachment[] = [];
  for (const entry of raw.matched) {
    const att = validateTakeAttachment(entry, raw.item_id, raw.channel_id);
    if (seenAttachmentIds.has(att.id)) {
      throw new TakeProtocolError('Duplicate attachment ID in Take response.');
    }
    if (requestedSha256 && att.sha256 !== requestedSha256) {
      throw new TakeProtocolError('Matched example digest did not match requested file.');
    }
    seenAttachmentIds.add(att.id);
    matched.push(att);
  }

  const companions: TakeAttachment[] = [];
  for (const entry of raw.companions) {
    const att = validateTakeAttachment(entry, raw.item_id, raw.channel_id);
    if (seenAttachmentIds.has(att.id)) {
      throw new TakeProtocolError('Duplicate attachment ID in Take response.');
    }
    seenAttachmentIds.add(att.id);
    companions.push(att);
  }

  return {
    item_id: raw.item_id,
    item_seq: raw.item_seq,
    channel_id: raw.channel_id,
    channel_slug: raw.channel_slug,
    channel_name: raw.channel_name,
    created_at: raw.created_at,
    snippet: raw.snippet,
    matched,
    matched_count: matchedCount,
    companions,
    ...(raw.companion_overflow !== undefined ? { companion_overflow: raw.companion_overflow } : {})
  };
}

export function validateTakeLookupResponse(
  raw: unknown,
  opts?: { expectedChannelId?: string | null; exactChannelId?: boolean; requestedSha256?: string }
): TakeLookupResponse {
  if (!isPlainObject(raw)) {
    throw new TakeProtocolError('Malformed Take lookup payload.');
  }
  if (
    typeof raw.status !== 'string' ||
    !VALID_TAKE_STATUSES.has(raw.status) ||
    typeof raw.scoped_channel_id !== 'string' ||
    !Array.isArray(raw.posts) ||
    raw.posts.length > MAX_TAKE_POSTS
  ) {
    throw new TakeProtocolError('Malformed Take lookup envelope.');
  }
  // F16: require explicit capabilities grants; fail closed on missing or malformed capability metadata.
  if (
    !isPlainObject(raw.capabilities) ||
    typeof raw.capabilities.can_read_content !== 'boolean' ||
    typeof raw.capabilities.can_jump_channel !== 'boolean'
  ) {
    throw new TakeProtocolError('Missing or malformed Take capabilities.');
  }
  const capabilities: TakeCapabilities = {
    can_read_content: raw.capabilities.can_read_content,
    can_jump_channel: raw.capabilities.can_jump_channel
  };

  const expectedScope = opts?.expectedChannelId?.trim() || null;
  if (expectedScope) {
    if (!isNonBlankString(raw.scoped_channel_id)) {
      throw new TakeProtocolError('Scoped Take response omitted scoped_channel_id.');
    }
    if (opts?.exactChannelId && raw.scoped_channel_id !== expectedScope) {
      throw new TakeProtocolError('Scoped Take response did not match requested channel.');
    }
  } else if (raw.scoped_channel_id !== '') {
    throw new TakeProtocolError('Unscoped Take response returned unexpected channel scope.');
  }

  const seenPostIds = new Set<string>();
  const seenAttachmentIds = new Set<string>();
  const posts: TakeMatchedPost[] = [];
  let totalCompanions = 0;
  for (const rawPost of raw.posts) {
    const post = validateTakePost(rawPost, seenAttachmentIds, opts?.requestedSha256);
    if (seenPostIds.has(post.item_id)) {
      throw new TakeProtocolError('Duplicate post ID in Take response.');
    }
    if (expectedScope && post.channel_id !== raw.scoped_channel_id) {
      throw new TakeProtocolError('Returned post channel does not match requested channel scope.');
    }
    seenPostIds.add(post.item_id);
    totalCompanions += post.companions.length;
    posts.push(post);
  }

  const status = raw.status as TakeLookupStatus;
  if (status === 'ok' && (posts.length === 0 || totalCompanions === 0)) {
    throw new TakeProtocolError('Invalid ok Take response without companions.');
  }
  if ((status === 'not_found' || status === 'too_many_posts') && posts.length !== 0) {
    throw new TakeProtocolError(`Invalid ${status} Take response with posts.`);
  }
  if ((status === 'no_companions' || status === 'too_many_companions') && (posts.length === 0 || totalCompanions !== 0)) {
    throw new TakeProtocolError(`Invalid ${status} Take response post cardinality.`);
  }

  return {
    status,
    scoped_channel_id: raw.scoped_channel_id,
    posts,
    capabilities
  };
}

export function validateTakeVerifyResponse(raw: unknown, expectedCount: number): TakeVerifyResponse {
  if (!isPlainObject(raw)) {
    throw new TakeProtocolError('Malformed Take verify payload.');
  }
  if (
    raw.ok !== true ||
    typeof raw.verified_count !== 'number' ||
    !Number.isInteger(raw.verified_count) ||
    raw.verified_count !== expectedCount
  ) {
    throw new TakeProtocolError('Take verification did not confirm every selected file.');
  }
  return { ok: true, verified_count: raw.verified_count };
}

async function takePostJSON(
  path: string,
  body: Record<string, unknown>,
  opts?: { signal?: AbortSignal; timeoutMs?: number }
): Promise<unknown> {
  const timeoutMs = opts?.timeoutMs ?? 10_000;
  const controller = new AbortController();
  let timedOut = false;
  const onParentAbort = () => controller.abort();
  opts?.signal?.addEventListener('abort', onParentAbort, { once: true });
  const timer = setTimeout(() => {
    timedOut = true;
    controller.abort();
  }, timeoutMs);
  try {
    if (opts?.signal?.aborted) {
      throw new DOMException('Aborted', 'AbortError');
    }
    const headers = baseHeaders({ 'Content-Type': 'application/json' });
    if (!hubsWithoutClientId.has(getEffectiveHubUrl())) {
      headers['X-Wzyrm-Client'] = clientId;
    }
    const resp = await globalThis.fetch(resolveApiUrl(path), {
      method: 'POST',
      cache: 'no-store',
      redirect: 'error',
      credentials: 'same-origin',
      headers,
      body: JSON.stringify(body),
      signal: controller.signal
    });
    if (!resp.ok) {
      let msg = `HTTP ${resp.status}`;
      let data: Record<string, unknown> | undefined;
      try {
        const err = (await resp.json()) as Record<string, unknown>;
        data = err;
        if (typeof err?.error === 'string' && err.error) msg = err.error;
      } catch {}
      throw new HttpError(resp.status, msg, data);
    }
    if (resp.status !== 200) {
      throw new TakeProtocolError(`Unexpected HTTP ${resp.status} from Take endpoint.`);
    }
    try {
      return await resp.json();
    } catch {
      throw new TakeProtocolError('Hub returned invalid JSON for Take request.');
    }
  } catch (err) {
    if (timedOut && !opts?.signal?.aborted) {
      const timeoutErr = new Error('Take request timed out');
      timeoutErr.name = 'TimeoutError';
      throw timeoutErr;
    }
    throw err;
  } finally {
    clearTimeout(timer);
    opts?.signal?.removeEventListener('abort', onParentAbort);
  }
}

export async function lookupTakeByHash(
  sha256: string,
  channelId?: string | null,
  opts?: { signal?: AbortSignal; timeoutMs?: number; exactChannelId?: boolean }
): Promise<TakeLookupResponse> {
  const payload: Record<string, unknown> = { sha256 };
  if (channelId) payload.channel_id = channelId;
  const raw = await takePostJSON('/api/v1/take/lookup', payload, opts);
  return validateTakeLookupResponse(raw, {
    expectedChannelId: channelId ?? null,
    exactChannelId: opts?.exactChannelId ?? Boolean(channelId),
    requestedSha256: sha256
  });
}

export async function verifyTakeOriginals(
  seedSha256: string,
  targets: TakeVerifyTarget[],
  opts?: { signal?: AbortSignal; timeoutMs?: number }
): Promise<TakeVerifyResponse> {
  const raw = await takePostJSON(
    '/api/v1/take/verify',
    { seed_sha256: seedSha256, targets },
    opts
  );
  return validateTakeVerifyResponse(raw, targets.length);
}

export function connectEventSocket(opts: {
  getSinceSeq: () => number | undefined;
  onEvent: (ev: WSEvent) => void;
  onStatusChange: (connected: boolean, resumed?: boolean) => void;
}): () => void {
  let ws: WebSocket | null = null;
  let closed = false;
  let retryMs = 800;
  let timer: ReturnType<typeof setTimeout> | null = null;

  function connect(resumed = false) {
    if (closed) return;
    timer = null;
    const qs = new URLSearchParams();
    const seq = opts.getSinceSeq();
    if (seq !== undefined && seq >= 0) qs.set('since_seq', String(seq));
    const tok = getAuthToken();
    if (tok) qs.set('token', tok);

    try {
      ws = new WebSocket(buildWebSocketUrl(qs));
    } catch {
      opts.onStatusChange(false);
      timer = setTimeout(connect, retryMs);
      retryMs = Math.min(retryMs * 1.8, 12000);
      return;
    }

    const socket = ws;
    socket.onopen = () => {
      if (closed || ws !== socket) return;
      retryMs = 800;
      opts.onStatusChange(true, resumed);
    };

    socket.onmessage = (msg) => {
      if (closed || ws !== socket) return;
      try {
        const ev = JSON.parse(msg.data) as WSEvent;
        opts.onEvent(ev);
      } catch {}
    };

    socket.onclose = () => {
      if (closed || ws !== socket) return;
      ws = null;
      opts.onStatusChange(false);
      timer = setTimeout(connect, retryMs);
      retryMs = Math.min(retryMs * 1.8, 12000);
    };

    socket.onerror = () => {
      socket.close();
    };
  }

  const browser = typeof document !== 'undefined' && !isTauriOrigin() ? window : null;
  const listeners = new AbortController();
  const { signal } = listeners;
  let hiddenAt = browser && document.hidden ? Date.now() : undefined;
  let resumeOnShow = false;
  let lastResume = -Infinity;

  function resume() {
    if (document.hidden) {
      resumeOnShow = true;
      return;
    }
    resumeOnShow = false;
    // Visibility, pageshow and network changes can all report the same wake.
    const now = Date.now();
    if (ws && now - lastResume < 1000) return;
    lastResume = now;
    if (timer !== null) clearTimeout(timer);
    const stale = ws;
    ws = null;
    stale?.close();
    if (stale) opts.onStatusChange(false);
    connect(true);
  }

  if (browser) {
    document.addEventListener('visibilitychange', () => {
      if (document.hidden) {
        hiddenAt ??= Date.now();
        return;
      }
      // An apparently open socket can be stale well before the hub's next ping.
      const suspended = hiddenAt !== undefined && Date.now() - hiddenAt >= 2000;
      hiddenAt = undefined;
      if (suspended || resumeOnShow || timer !== null) resume();
    }, { signal });
    browser.addEventListener('pageshow', event => { if (event.persisted) resume(); }, { signal });
    browser.addEventListener('offline', () => { lastResume = -Infinity; }, { signal });
    browser.addEventListener('online', resume, { signal });

    const network = (browser.navigator as Navigator & { connection?: EventTarget & { type?: string } }).connection;
    let transport = network?.type;
    network?.addEventListener('change', () => {
      if (network.type === transport) return;
      transport = network.type;
      if (transport && transport !== 'none') resume();
    }, { signal });
  }
  connect();

  return () => {
    closed = true;
    listeners.abort();
    if (timer !== null) clearTimeout(timer);
    ws?.close();
  };
}
