import { safeExternalLink } from './externalLink';
import { floatImageDimensions } from './floatBoard';
import { largeImage, thumbnailSource } from './imagePreview';
import type { ShelfEvents } from './shelf';
import type { ShortcutStatus } from './firstRun';
import type { NativeUpdater, UpdateCheck, UpdaterInfo } from './updates';
import { getTauriInvoke, isTauri, isTauriMacOS } from './nativeWindow';
import { normalizeTabUrl, openTabKeys } from './tabResume';
import type { WorkspaceEntry } from './workspaceExport';
import type { Attachment, Item, MatchContext, NearbyHub } from './types';
import { getStoredLibraryId } from './offline';
import { recordFiles } from './usage';
import { fileLink, getAuthToken, getDownloadUrl, getEffectiveHubUrl, isLoopbackHub, resolveAssetUrl } from './api';
import {
  isInternalMoveDragActive,
  setTransparentDragImage,
  startDragPreview,
  startWorkspaceDrag,
  updateDragPreview,
  startBrowserWorkspaceDrag,
  type WorkspaceDrag,
  type DragPreviewPayload,
  stopDragPreview,
  watchDragReset,
  withinDragGrace,
  type DragPreviewThumb
} from './dragPreview';
import { atWindowEdge, selectionEntries, selectionFiles, type WorkspaceSource } from './dragTargets';
import { dismissDragFirst, dismissLayer } from './layerStack';
import {
  classifyDownloadFailure,
  type BatchDownloadFailure,
  type BatchDownloadFailureKind,
  type BatchDownloadResult
} from './batchDownload';
import type { LocalHubStatus } from './localHub';

export type { BatchDownloadFailure, BatchDownloadFailureKind, BatchDownloadResult } from './batchDownload';
export type { LocalHubStatus } from './localHub';

export { isTauri, isTauriMacOS, startWindowDrag } from './nativeWindow';

export const EAGER_PREWARM_MAX_BYTES = 25 * 1024 * 1024; // Skip >25 MiB on hover prewarm

export interface DragAttachment {
  id: string;
  filename: string;
  content_url: string;
  kind?: string;
  thumb_url?: string | null;
  size_bytes?: number;
  library_id?: string | null;
  blob_hash?: string;
  linked?: boolean;
}

export interface InstalledApp {
  name: string;
  path: string;
  bundle_id?: string | null;
  is_default: boolean;
}

export interface WorkspaceExportResult {
  folder_path: string;
  file_count: number;
  skipped_count: number;
}

export interface HubConfig {
  url: string;
  token: string | null;
  autostart_local: boolean;
  library_id?: string | null;
  library_name?: string | null;
  keep_running_in_background?: boolean;
  launch_at_login?: boolean;
  quick_capture_shortcut?: string;
  quick_find_shortcut?: string;
  double_copy_enabled?: boolean;
  device_name?: string;
  accept_clipboard_handoffs?: boolean;
  ui_zoom?: number;
}

export interface HostSettings {
  keep_running_in_background: boolean;
  launch_at_login: boolean;
}

export type FloatImage = DragAttachment & {
  preview_url?: string;
  width?: number;
  height?: number;
};

export interface FloatPayload {
  label: string;
  hub_url: string;
  token: string | null;
  items: FloatImage[];
}

export interface StashEventPayload {
  channel: string;
  count: number;
  item_id: string | null;
  kind: 'text' | 'image' | 'files';
  source: 'double-copy' | 'desktop-drop' | 'quick-capture';
  library_id?: string;
}

export async function notifyQuickCapture(item: Item, library: string) {
  const w = window as Window & { __TAURI__?: { event?: { emitTo?: (target: string, event: string, data: StashEventPayload) => Promise<void> } } };
  await w.__TAURI__?.event?.emitTo?.('main', 'wzyrm://stashed', {
    item_id: item.id, channel: item.channel_slug ?? '', count: item.attachments?.length || 1,
    kind: item.attachments?.length ? 'files' : 'text', source: 'quick-capture', library_id: library
  });
}

export async function showSavedItem(item: Item) {
  if (isTauri()) return openQuickFindResult({ kind: 'item', id: item.id });
  const url = new URL(window.location.href);
  url.searchParams.delete('mode');
  url.hash = `#channel/${encodeURIComponent(item.channel_slug ?? '_')}/item/${encodeURIComponent(item.id)}`;
  window.location.assign(url);
}


export interface DetectedTab {
  url: string;
  title: string;
  pinned: boolean;
}

export interface BrowserWindowTabs {
  browser: string;
  window_id: string;
  window_index: number;
  window_title: string;
  tabs: DetectedTab[];
}

export interface CloseBrowserWindowParams {
  browser: string;
  windowId?: string | null;
  urlsToClose: string[];
  keepPinned: boolean;
}

export interface RevealAttachmentParams {
  attachmentId: string;
  filename: string;
  downloadUrl?: string | null;
  localPath?: string | null;
}

type TauriListenFn = <T>(
  event: string,
  handler: (ev: { payload: T }) => void
) => Promise<() => void>;

function getTauriListen(): TauriListenFn | null {
  if (typeof window === 'undefined') return null;
  const w = window as unknown as {
    __TAURI__?: { event?: { listen?: TauriListenFn } };
  };
  return w.__TAURI__?.event?.listen ?? null;
}

export function fileManagerRevealLabel(): string {
  if (typeof navigator === 'undefined') return 'Open File Location';
  const ua = navigator.platform || navigator.userAgent || '';
  if (/Mac/i.test(ua)) return 'Reveal in Finder';
  if (/Win/i.test(ua)) return 'Show in Explorer';
  return 'Show in File Manager';
}

async function invokeTauri<T>(cmd: string, args?: Record<string, unknown>): Promise<T> {
  const fn = getTauriInvoke();
  if (!fn) {
    throw new Error(`Tauri command "${cmd}" is only available in the desktop app`);
  }
  return fn<T>(cmd, args);
}

export async function listenTauriEvent<T>(
  event: string,
  handler: (payload: T) => void
): Promise<() => void> {
  const listen = getTauriListen();
  if (!listen) return () => {};
  try {
    return await listen<T>(event, (ev) => handler(ev.payload));
  } catch {
    return () => {};
  }
}

const OUTBOUND_DRAG_FAILSAFE_MS = 30000;
let nativeSession: AbortController | undefined;
let nativeGeneration: number | undefined;
let latestGeneration = 0;
let nativeOutboundDragEndedAt = 0;
let outboundSubscribed = false;
let browserSession: AbortController | undefined;
let browserInternalDragEndedAt = 0;

export function markOutboundDragStart(generation?: number): void {
  if (generation !== undefined) {
    if (generation <= latestGeneration) return;
    latestGeneration = generation;
  }
  nativeSession?.abort();
  nativeSession = new AbortController();
  const { signal } = nativeSession;
  nativeGeneration = generation;
  let timer = setTimeout(check, OUTBOUND_DRAG_FAILSAFE_MS);
  signal.addEventListener('abort', () => clearTimeout(timer));
  window.addEventListener('pointerdown', e => {
    if (e.button === 0 && e.isPrimary !== false) markOutboundDragEnd();
  }, { capture: true, signal });
  // A real drag can cross Spaces and remain held for longer than the watchdog.
  window.addEventListener('focus', check, { signal });
  window.addEventListener('visibilitychange', () => { if (!document.hidden) check(); }, { signal });
  function check() {
    clearTimeout(timer);
    const fallback = setTimeout(() => markOutboundDragEnd(), 3000);
    timer = fallback;
    void invokeTauri<boolean>('is_outbound_drag_active').then(active => {
      if (signal.aborted || timer !== fallback) return;
      clearTimeout(timer);
      if (active) timer = setTimeout(check, OUTBOUND_DRAG_FAILSAFE_MS);
      else markOutboundDragEnd();
    }).catch(() => {});
  }
}

export function markOutboundDragEnd(generation?: number): void {
  if (generation !== undefined && generation !== nativeGeneration) {
    if (generation <= latestGeneration) return;
    latestGeneration = generation;
  }
  if (!nativeSession) return;
  nativeSession.abort();
  nativeSession = undefined;
  nativeOutboundDragEndedAt = Date.now();
}

export async function checkNativeOutboundDragActive(): Promise<boolean> {
  if (!isTauri()) return isOutboundDragActive();
  try {
    const active = await invokeTauri<boolean>('is_outbound_drag_active');
    return Boolean(active) || isOutboundDragActive();
  } catch {
    return isOutboundDragActive();
  }
}

export function markBrowserInternalDragStart(): void {
  browserSession?.abort();
  const session = new AbortController();
  browserSession = session;
  const { signal } = session;
  const finish = () => {
    session.abort();
    browserSession = undefined;
    browserInternalDragEndedAt = Date.now();
    stopDragPreview();
  };
  watchDragReset(finish, session);
  window.addEventListener('dragend', finish, { capture: true, signal });
  // A handled drop can stop propagation. The grace period still covers delivery.
  window.addEventListener('drop', finish, { capture: true, signal });
  window.addEventListener('pointermove', e => { if (!e.buttons) finish(); }, { signal });
  let timer = setTimeout(finish, OUTBOUND_DRAG_FAILSAFE_MS);
  window.addEventListener('drag', () => {
    clearTimeout(timer);
    timer = setTimeout(finish, OUTBOUND_DRAG_FAILSAFE_MS);
  }, { capture: true, signal });
  signal.addEventListener('abort', () => clearTimeout(timer));
}

export function isOutboundDragActive(): boolean {
  return !!nativeSession || !!browserSession || withinDragGrace(nativeOutboundDragEndedAt)
    || withinDragGrace(browserInternalDragEndedAt) || isInternalMoveDragActive();
}

export function shouldIgnoreFileDrop(e: DragEvent): boolean {
  if (isOutboundDragActive()) return true;
  const types = e.dataTransfer?.types;
  if (types) {
    for (let i = 0; i < types.length; i++) {
      if (types[i].startsWith('application/x-wzyrm-')) return true;
    }
  }
  return false;
}

export async function subscribeNativeOutboundDragEvents(): Promise<() => void> {
  if (!isTauri()) return () => {};
  outboundSubscribed = true;
  type OutboundEvent = { filenames: string[]; generation: number; accepted?: boolean; cancelled?: boolean };
  const [unStart, unEnd] = await Promise.all([
    listenTauriEvent<OutboundEvent>('wzyrm://outbound-drag-start', event => markOutboundDragStart(event.generation)),
    listenTauriEvent<OutboundEvent>('wzyrm://outbound-drag-end', event => {
      markOutboundDragEnd(event.generation);
      finishPendingDragUsage(event.generation, event.accepted);
    })
  ]);
  return () => {
    outboundSubscribed = false;
    unStart();
    unEnd();
  };
}

type DragScope = { hubUrl: string; token: string | null; library: string | null };
type PendingDrag = { files: Attachment[]; promise: Promise<string[]>; cancel: () => void };

let dragScope: DragScope | undefined;
const preparedPathCache = new Map<string, { path: string; itemId: string; id: string; filename: string }>();
const preparedGroupCache = new Set<string>();
const inflightPrepares = new Map<string, PendingDrag>();

function currentDragScope(): DragScope {
  const hubUrl = getEffectiveHubUrl(), token = getAuthToken(), library = getStoredLibraryId();
  if (!dragScope || dragScope.hubUrl !== hubUrl || dragScope.token !== token || dragScope.library !== library) {
    clearDragCache();
    dragScope = { hubUrl, token, library };
  }
  return dragScope;
}

function dragCacheKey(att: Attachment) {
  return JSON.stringify([att.id, att.content_url, att.filename, att.blob_hash, att.size_bytes, att.storage_mode]);
}

function dragGroupKey(attachments: Attachment[]) {
  return JSON.stringify(attachments.map(dragCacheKey));
}

function cachedPaths(files: Attachment[]): string[] | undefined {
  if (files.length > 1 && !preparedGroupCache.has(dragGroupKey(files))) return;
  const paths: string[] = [];
  for (const file of files) {
    const staged = preparedPathCache.get(dragCacheKey(file));
    if (!staged) return;
    paths.push(staged.path);
  }
  return paths;
}

export function attachmentDragTargets(file: Attachment, selected: boolean, selection: Attachment[]): Attachment[] {
  if (!selected || !selection.some(entry => entry.id === file.id)) return [file];
  return selection.map(entry => entry.id === file.id ? file : entry);
}

export function workspaceSelection(
  pick: Attachment | Item, files: Attachment[], posts: Item[] = [], threadId?: string | null
) {
  const file = 'item_id' in pick;
  const selected = (file ? files : posts).some(entry => entry.id === pick.id);
  const attachments = file ? attachmentDragTargets(pick, selected, files) : selected ? files : [];
  const items = selected ? posts : file ? [] : [pick];
  const workspace: WorkspaceSource = { kind: 'selection', entries: selectionEntries(attachments, items), threadId };
  return { files: selectionFiles(attachments, items), workspace };
}

function toDragAttachment(
  att: Pick<Attachment, 'id' | 'filename' | 'content_url'> &
    Partial<Pick<Attachment, 'kind' | 'thumb_url' | 'size_bytes' | 'blob_hash' | 'storage_mode'>>
): DragAttachment {
  return {
    id: att.id,
    filename: att.filename,
    content_url: att.content_url,
    kind: att.kind,
    thumb_url: att.thumb_url ?? null,
    size_bytes: att.size_bytes,
    library_id: getStoredLibraryId(),
    blob_hash: att.blob_hash,
    linked: att.storage_mode === 'linked'
  };
}

function buildAttachmentPreviewThumbs(attachments: Attachment[]): DragPreviewThumb[] {
  return attachments.slice(0, 3).map((a) => ({
    url:
      a.kind === 'image'
        ? resolveAssetUrl(thumbnailSource(a))
        : a.kind === 'video' && a.thumb_url
          ? resolveAssetUrl(a.thumb_url)
          : null,
    icon: a.kind === 'audio' ? 'music' : a.kind === 'video' ? 'video' : a.kind === 'image' ? 'image' : 'file-text',
    isVideo: a.kind === 'video'
  }));
}

export function clearDragCache(): void {
  dragScope = undefined;
  for (const pending of inflightPrepares.values()) pending.cancel();
  preparedPathCache.clear();
  preparedGroupCache.clear();
  inflightPrepares.clear();
}

export function copyNativeText(text: string): Promise<void> {
  return invokeTauri('copy_text_to_clipboard', { text });
}

export async function setDevicePreferences(deviceName?: string, acceptClipboardHandoffs?: boolean): Promise<void> {
  if (isTauri()) await invokeTauri('set_device_preferences', { deviceName, acceptClipboardHandoffs });
}

export async function copyNativePng(png: Blob): Promise<void> {
  const invoke = getTauriInvoke();
  if (!invoke) throw new Error('Desktop clipboard unavailable.');
  return invoke<void>('copy_png_bytes_to_clipboard', new Uint8Array(await png.arrayBuffer()));
}

async function prepareGeneratedDrag(file: Attachment): Promise<string[]> {
  const invoke = getTauriInvoke();
  if (!invoke) throw new Error('Desktop drag unavailable.');
  const command = file.mime_type === 'audio/wav' ? 'prepare_wav_drag' : 'prepare_png_drag';
  const data = await fetch(file.content_url).then((response) => response.arrayBuffer());
  const path = await invoke<string>(command, new Uint8Array(data), {
    headers: { 'X-Wzyrm-Filename': `filename=${encodeURIComponent(file.filename)}` }
  });
  return [path];
}

export function forgetGeneratedFile(file: Attachment) {
  const key = dragGroupKey([file]);
  inflightPrepares.get(key)?.cancel();
  inflightPrepares.delete(key);
  preparedPathCache.delete(dragCacheKey(file));
}

export function reconcileDragFiles(itemId: string, source?: Item) {
  if (!preparedPathCache.size && !inflightPrepares.size) return;
  const stale = ({ id, filename }: Pick<Attachment, 'id' | 'filename'>) =>
    !(source && id === 'note-' + itemId) && !source?.attachments?.some(file => file.id === id && file.filename === filename);
  for (const [key, staged] of preparedPathCache) {
    if (staged.itemId === itemId && stale(staged)) {
      preparedPathCache.delete(key);
      preparedGroupCache.clear();
    }
  }
  for (const [key, pending] of inflightPrepares) {
    if (pending.files.some(file => file.item_id === itemId && stale(file))) {
      pending.cancel();
      inflightPrepares.delete(key);
    }
  }
}

export async function prepareDragFiles(
  attachments: Attachment[],
  opts?: { eager?: boolean }
): Promise<string[]> {
  if (!isTauri() || attachments.length === 0) return [];
  const eager = Boolean(opts?.eager);
  if (!eager) {
    const offline = attachments.filter(a => a.source_offline);
    if (offline.length) {
      throw new Error(
        offline.length === attachments.length
          ? 'These files are offline.'
          : `${offline.length === 1 ? 'One selected file is' : `${offline.length} selected files are`} offline. Reconnect the source drive before dragging.`
      );
    }
  }
  const files = attachments.filter(a => !a.source_offline && (!eager || (a.size_bytes ?? 0) <= EAGER_PREWARM_MAX_BYTES));
  if (!files.length) return [];

  const scope = currentDragScope();
  const cached = cachedPaths(files);
  if (cached) return cached;
  const key = dragGroupKey(files);
  const pending = inflightPrepares.get(key);
  if (pending) return pending.promise;

  const { hubUrl, token } = scope;
  const request = files.length === 1 && files[0].content_url.startsWith('blob:')
    ? prepareGeneratedDrag(files[0])
    : invokeTauri<string[]>('prepare_drag_files', { hubUrl, token, items: files.map(toDragAttachment), eager });

  // The native download has its own idle timeout. Also bound a lost IPC response.
  const large = files.reduce((sum, file) => sum + (file.size_bytes ?? 0), 0) > EAGER_PREWARM_MAX_BYTES;
  let timer: ReturnType<typeof setTimeout>;
  let cancel!: () => void;
  const cancelled = new Promise<never>((_, reject) => {
    cancel = () => reject(new Error('The file or library changed. Drag again to export.'));
    timer = setTimeout(() => reject(new Error('Preparing files timed out. Check the hub connection and drag again.')),
      large ? 15 * 60_000 : 60_000);
  });
  const promise: Promise<string[]> = Promise.race([request, cancelled]).then(paths => {
    if (scope !== currentDragScope() || inflightPrepares.get(key)?.promise !== promise) {
      throw new Error('The file or library changed. Drag again to export.');
    }
    if (!Array.isArray(paths) || paths.length !== files.length || !files.every((_, i) => typeof paths[i] === 'string' && paths[i].trim())) {
      throw new Error('Could not prepare every file. Drag again to retry.');
    }
    files.forEach((file, i) => {
      preparedPathCache.set(dragCacheKey(file), { path: paths[i], itemId: file.item_id, id: file.id, filename: file.filename });
    });
    if (files.length > 1) preparedGroupCache.add(key);
    return paths;
  }).finally(() => {
    clearTimeout(timer);
    if (inflightPrepares.get(key)?.promise === promise) inflightPrepares.delete(key);
  });
  inflightPrepares.set(key, { files, promise, cancel });
  return promise;
}

export function prewarmDragAttachments(attachments: Attachment[], opts?: { eager?: boolean }): void {
  // A click to preview starts as a potential drag. Wait for real movement
  // before staging heavy images, including selection and non-eager presses.
  void prepareDragFiles(attachments.filter(file => !largeImage(file)), opts).catch(() => {});
}

export async function startNativeDrag(
  paths: string[],
  iconPath?: string | null,
  items?: DragAttachment[] | null
): Promise<number | undefined> {
  if (!isTauri() || !paths.length) throw new Error('Desktop drag unavailable.');
  if (!outboundSubscribed && getTauriListen()) await subscribeNativeOutboundDragEvents();
  stopDragPreview();
  markOutboundDragStart();
  const session = nativeSession;
  try {
    // On macOS, start_native_drag returns when NSDraggingSession begins; wzyrm://outbound-drag-end clears the guard on drop/cancel.
    const generation = await invokeTauri<number | void>('start_native_drag', {
      paths,
      iconPath: iconPath ?? null,
      items: items ?? null
    });
    return typeof generation === 'number' ? generation : undefined;
  } catch (err) {
    if (session === nativeSession) markOutboundDragEnd();
    throw err;
  }
}

const dragListeners = new Set<(files: readonly Attachment[]) => void>();
const pendingDragUsage = new Map<number, { files: Attachment[]; library: string | null }>();
const completedDragAccepted = new Map<number, boolean>();

function finishPendingDragUsage(generation: number, accepted?: boolean) {
  if (typeof accepted !== 'boolean') {
    pendingDragUsage.delete(generation);
    return;
  }
  const pending = pendingDragUsage.get(generation);
  if (pending) {
    pendingDragUsage.delete(generation);
    if (accepted) recordFiles('drag', pending.files, pending.library);
    return;
  }
  completedDragAccepted.set(generation, accepted);
  while (completedDragAccepted.size > 32) {
    const oldest = completedDragAccepted.keys().next().value;
    if (oldest === undefined) break;
    completedDragAccepted.delete(oldest);
  }
}

export function onFileDragStarted(listener: (files: readonly Attachment[]) => void) {
  dragListeners.add(listener);
  return () => dragListeners.delete(listener);
}

function notifyDragStarted(files: Attachment[]) {
  // The result row can be replaced while the OS is preparing the drag.
  for (const listener of dragListeners) listener(files);
}

function recordDrag(files: Attachment[], library = getStoredLibraryId()) {
  notifyDragStarted(files);
  recordFiles('drag', files, library);
}

function recordNativeDragUsage(files: Attachment[], library: string | null, generation?: number) {
  notifyDragStarted(files);
  if (typeof generation === 'number' && outboundSubscribed) {
    if (completedDragAccepted.has(generation)) {
      const accepted = completedDragAccepted.get(generation);
      completedDragAccepted.delete(generation);
      if (accepted) recordFiles('drag', files, library);
      return;
    }
    pendingDragUsage.set(generation, { files, library });
    while (pendingDragUsage.size > 32) {
      const oldest = pendingDragUsage.keys().next().value;
      if (oldest === undefined) break;
      pendingDragUsage.delete(oldest);
    }
    return;
  }
  if (!outboundSubscribed) {
    recordFiles('drag', files, library);
  }
}

function interruptedDownload(error: unknown) {
  const message = error instanceof Error ? error.message : String(error);
  return /^(Could not reach the hub:|Download interrupted:|File download timed out\.|The downloaded file is incomplete\.)/.test(message)
    || /^Could not download the file \(HTTP (408|5\d\d)\b/.test(message);
}

export async function startNativeDragForAttachments(
  attachments: Attachment[],
  opts?: {
    onPreparingChange?: (preparing: boolean) => void;
    shouldCommit?: () => boolean;
    onCommit?: () => void;
    onDeferredReady?: () => void;
  }
): Promise<boolean> {
  if (!isTauri()) return false;
  if (!attachments.length) throw new Error('No files to drag.');

  const offline = attachments.filter((a) => a.source_offline);
  if (offline.length) {
    throw new Error(
      offline.length === attachments.length
        ? 'These files are offline.'
        : `${offline.length === 1 ? 'One selected file is' : `${offline.length} selected files are`} offline. Reconnect the source drive before dragging.`
    );
  }
  const valid = attachments;

  const scope = currentDragScope();
  const dragItems = valid.map(toDragAttachment);
  const start = async (paths: string[], retry = true): Promise<boolean> => {
    if (scope !== currentDragScope()) throw new Error('The library changed. Drag again to export.');
    if (paths.length !== valid.length) throw new Error('Could not prepare every file. Drag again to retry.');
    if (opts?.shouldCommit && !opts.shouldCommit()) {
      opts.onDeferredReady?.();
      return false;
    }
    opts?.onCommit?.();
    let generation: number | undefined;
    try {
      generation = await startNativeDrag(paths, null, dragItems);
    } catch (error) {
      // Rust can evict staged files while the window still remembers their paths.
      const message = error instanceof Error ? error.message : String(error);
      if (!message.startsWith('file does not exist on disk: ') || scope !== currentDragScope()) throw error;
      for (const file of valid) preparedPathCache.delete(dragCacheKey(file));
      preparedGroupCache.delete(dragGroupKey(valid));
      if (!retry) throw error;
      opts?.onPreparingChange?.(true);
      try {
        return await start(await prepareDragFiles(valid), false);
      } finally {
        opts?.onPreparingChange?.(false);
      }
    }
    recordNativeDragUsage(valid, scope.library, generation);
    return true;
  };
  const cached = cachedPaths(valid);
  if (cached) return start(cached);

  opts?.onPreparingChange?.(true);
  try {
    // A real press may have joined a speculative hover request just as it failed.
    const paths = await prepareDragFiles(valid).catch(error => {
      if (!interruptedDownload(error) || !opts?.shouldCommit?.() || scope !== currentDragScope()) throw error;
      return prepareDragFiles(valid);
    });
    return await start(paths);
  } finally {
    opts?.onPreparingChange?.(false);
  }
}

let pointerGesture = 0;

// AppKit can swallow the release, or WebKit can send a click long after staging began.
function suppressDragClick(source: EventTarget | null) {
  if (!source) return;
  const events = new AbortController();
  const clear = watchDragReset(() => events.abort(), events);
  source.addEventListener('click', event => {
    if (!(event as MouseEvent).detail) return;
    event.preventDefault();
    event.stopImmediatePropagation();
    clear();
  }, { capture: true, signal: events.signal });
}

function filePreview(targets: Attachment[], source?: WorkspaceSource): DragPreviewPayload {
  const att = targets[0];
  const count = source?.entries.length ?? targets.length;
  return {
    kind: 'file',
    title: count === 1 ? att.filename : count + (source && source.entries.some(e => !e.attachment_id) ? ' items' : ' files'),
    subtitle: source ? 'Drag to a thread or channel' : att.kind === 'audio' ? 'Audio file' : att.kind === 'video' ? 'Video file' : 'Drag to export',
    thumbs: buildAttachmentPreviewThumbs(targets),
    icon: att.kind === 'audio' ? 'music' : att.kind === 'video' ? 'video' : 'file-text',
    count
  };
}

export function beginNativePointerDrag(
  e: PointerEvent,
  getTargets: () => Attachment[],
  opts?: {
    workspace?: WorkspaceSource;
    preview?: DragPreviewPayload;
    shouldStart?: (event: PointerEvent) => boolean;
    prewarm?: boolean;
    onPreparingChange?: (preparing: boolean) => void;
    onDragStart?: () => void;
    onDragEnd?: () => void;
    onError?: (err: string) => void;
  }
): void {
  if (!isTauri() || e.button !== 0 || e.isPrimary === false) return;
  const targets = getTargets();
  if (!targets.length) return;
  const gesture = ++pointerGesture;
  const source = e.currentTarget as Element | null;
  const child = (e.target as Element | null)?.closest?.('button, [role="button"]');
  const capture = child && source?.contains?.(child) ? child : source;
  const macMouse = e.pointerType === 'mouse' && e.isTrusted && isTauriMacOS();
  const scope = currentDragScope();
  const events = new AbortController();
  const { signal } = events;
  const options = { capture: true, signal };
  let width = window.innerWidth, height = window.innerHeight;
  let warmed = false;
  let workspace: WorkspaceDrag | undefined;
  let atEdge = false;
  let committed = false;
  let fired = false;
  let released = false;
  let preparing = false;

  function setPreparing(value: boolean) {
    if (preparing === value || signal.aborted) return;
    preparing = value;
    opts?.onPreparingChange?.(value);
  }

  function finish() {
    if (signal.aborted) return;
    setPreparing(false);
    events.abort();
    try {
      if (capture?.hasPointerCapture?.(e.pointerId)) capture.releasePointerCapture(e.pointerId);
    } catch { /* The window may already have lost the pointer. */ }
    workspace?.cancel();
    if (workspace || fired) opts?.onDragEnd?.();
    if (fired) stopDragPreview();
  }

  const onMove = (me: PointerEvent) => {
    if (committed || (fired && !workspace) || me.pointerId !== e.pointerId) return;
    if (workspace && !workspace.active) return finish();
    // WKWebView can deliver a captured left drag with an empty mask. AppKit
    // rechecks the physical button before starting a session.
    if (!(me.buttons & 1) && !(macMouse && me.buttons === 0 && me.isTrusted &&
        me.pointerType === 'mouse' && capture?.hasPointerCapture?.(me.pointerId))) return;
    if (!workspace) {
      if (Math.hypot(me.clientX - e.clientX, me.clientY - e.clientY) < 6) return;
      if (opts?.shouldStart && !opts.shouldStart(me)) return;
      suppressDragClick(source);
      if (scope !== currentDragScope()) {
        finish();
        opts?.onError?.('The library changed. Drag again to export.');
        return;
      }
      dismissDragFirst(finish, signal);
      opts?.onDragStart?.();
      if (opts?.workspace) {
        workspace = startWorkspaceDrag(opts.workspace, opts.preview ?? filePreview(targets, opts.workspace), me.clientX, me.clientY);
      }
    }
    if (workspace) {
      const overTarget = workspace.move(me.clientX, me.clientY);
      const wasAtEdge = atEdge;
      atEdge = atWindowEdge(me.clientX, me.clientY, width, height);
      if (wasAtEdge && !atEdge && !overTarget) updateDragPreview({ subtitle: 'Drag to a thread or channel' });
      if (!atEdge && !fired && !warmed && !overTarget && atWindowEdge(me.clientX, me.clientY, width, height, 80)) {
        warmed = true;
        if (scope === currentDragScope()) void prepareDragFiles(targets).catch(() => {});
      }
      if (!atEdge || fired) return;
      if (scope !== currentDragScope()) return finish();
      updateDragPreview({ subtitle: 'Preparing export…', subtitleTone: 'default' });
    }
    fired = true;
    const valid = targets.filter(a => !a.source_offline);
    if (!workspace && valid.length && !cachedPaths(valid)) {
      startDragPreview({ ...filePreview(valid), subtitle: 'Preparing native drag…' }, me.clientX, me.clientY);
    }
    void startNativeDragForAttachments(targets, {
      onPreparingChange: setPreparing,
      shouldCommit: () => !signal.aborted && gesture === pointerGesture &&
        (!workspace || (atEdge && (committed || workspace.active))),
      // A retry may test whether the press is still valid before the files are ready.
      onCommit: () => {
        committed = true;
        workspace?.cancel();
      },
      onDeferredReady: () => {
        if (released && gesture === pointerGesture) opts?.onError?.('File staged — drag again to export.');
      }
    }).catch(err => {
      if (gesture === pointerGesture && (!signal.aborted || released) && (!workspace || atEdge)) {
        opts?.onError?.(err instanceof Error ? err.message : String(err || 'Native drag failed'));
      }
    }).finally(() => {
      if (workspace && !atEdge && !committed) fired = false;
      else finish();
    });
  };

  // An external editor can change a linked original without updating the post.
  for (const file of targets) {
    if (file.storage_mode === 'linked') preparedPathCache.delete(dragCacheKey(file));
  }
  if (opts?.prewarm !== false) prewarmDragAttachments(targets);
  // Keep a preview button clickable even if its thumbnail is replaced mid-press.
  try { capture?.setPointerCapture?.(e.pointerId); } catch { /* A recycled row may already be detached. */ }
  watchDragReset(finish, events);
  window.addEventListener('resize', () => {
    width = window.innerWidth;
    height = window.innerHeight;
  }, { signal });
  window.addEventListener('pointermove', onMove, options);
  window.addEventListener('pointerup', event => {
    if (event.pointerId !== e.pointerId) return;
    released = fired && atEdge;
    if (workspace && !committed && !atWindowEdge(event.clientX, event.clientY, width, height)) {
      released = false;
      if (scope === currentDragScope()) workspace.drop(event.clientX, event.clientY);
    } else if (!workspace) released = true;
    finish();
  }, options);
  window.addEventListener('pointercancel', event => {
    if (event.pointerId === e.pointerId) finish();
  }, options);
  window.addEventListener('keydown', event => {
    if (event.key !== 'Escape') return;
    if (fired || workspace) dismissLayer(event, [finish]);
    else finish();
  }, options);
  window.addEventListener('dragstart', event => {
    event.preventDefault();
    event.stopPropagation();
  }, options);
}

export function attachmentDragProps(file: Attachment, onError?: (message: string) => void, selection: Attachment[] = []) {
  const native = isTauri();
  const targets = () => attachmentDragTargets(file, true, selection);
  return {
    draggable: !native && !file.source_offline,
    onpointerenter: () => native && prewarmDragAttachments([file], { eager: true }),
    onpointerdown: (event: PointerEvent) => {
      if (native && !file.source_offline) beginNativePointerDrag(event, targets, { onError });
    },
    ondragstart: (event: DragEvent) => {
      if (native || file.source_offline) event.preventDefault();
      else setBrowserAttachmentDragData(event, targets());
    }
  };
}

export function setBrowserAttachmentDragData(e: DragEvent, files: Attachment | Attachment[], workspace?: WorkspaceSource): void {
  const targets = (Array.isArray(files) ? files : [files]).filter((att) => !att.source_offline);
  if (!e.dataTransfer || !targets.length) return;
  e.stopPropagation();
  markBrowserInternalDragStart();
  const att = targets[0];
  const links = targets.map(fileLink);
  try {
    e.dataTransfer.setData('application/x-wzyrm-attachment', targets.map((file) => file.id).join(','));
    if (targets.length === 1) {
      const absUrl = new URL(resolveAssetUrl(att.content_url), window.location.origin).href;
      const mime = att.mime_type || 'application/octet-stream';
      const safeName = att.filename.replace(/:/g, '_');
      e.dataTransfer.setData('DownloadURL', mime + ':' + safeName + ':' + absUrl);
    }
    e.dataTransfer.setData('text/uri-list', links.join('\r\n'));
    e.dataTransfer.setData('text/plain', links.join('\n'));
    e.dataTransfer.effectAllowed = 'copy';
    recordDrag(targets);
  } catch {}
  setTransparentDragImage(e);
  const preview = filePreview(targets, workspace);
  if (workspace) startBrowserWorkspaceDrag(workspace, preview, e);
  else startDragPreview(preview, e.clientX, e.clientY);
}

function originalAttachment(att: Attachment) {
  return {
    ...toDragAttachment(att),
    mime_type: att.mime_type,
    storage_mode: att.storage_mode,
    source_offline: !!att.source_offline
  };
}

export function listOpenWithApps(att: Attachment) {
  const local = isLoopbackHub(getEffectiveHubUrl());
  return invokeTauri<InstalledApp[]>('list_open_with_apps', {
    filename: att.filename,
    mimeType: att.mime_type,
    localPath: local && att.storage_mode === 'linked' ? att.linked_path ?? null : null
  });
}

export function openAttachmentWith(att: Attachment, appPath: string | null, openOriginal: boolean) {
  return invokeTauri<void>('open_attachment_with', { attachment: originalAttachment(att), appPath, openOriginal });
}

export function exportWorkspaceFolder(title: string, entries: WorkspaceEntry[]) {
  return invokeTauri<WorkspaceExportResult | null>('export_workspace_folder', {
    title,
    entries: entries.map(entry => ({ ...entry, attachments: entry.attachments.map(originalAttachment) }))
  });
}

// Strict files-only exact-order export bypassing workspaceExport grouping and rejecting offline/linked gaps.
export function exportStrictFilesFolder(title: string, files: Attachment[], folderName?: string | null) {
  if (!files.length) throw new Error('Choose at least one managed file to export.');
  for (let i = 0; i < files.length; i++) {
    const file = files[i];
    if (file.source_offline) {
      throw new Error(`Item #${i + 1} (${file.filename}) is offline. Reconnect the source drive before exporting.`);
    }
    if (file.storage_mode === 'linked') {
      throw new Error(`Item #${i + 1} (${file.filename}) is a linked file. Strict export requires managed originals.`);
    }
  }
  return invokeTauri<WorkspaceExportResult | null>('export_workspace_folder', {
    title,
    entries: [],
    strictFiles: files.map(originalAttachment),
    strictFolderName: folderName ?? null
  });
}

export async function revealInFinder(path: string): Promise<void> {
  if (!isTauri()) return;
  await invokeTauri<void>('reveal_in_finder', { path });
}

export async function saveAttachmentToDownloads(att: Attachment): Promise<string | null> {
  if (att.source_offline) return null;
  const library = getStoredLibraryId();
  if (isTauri()) {
    const path = await invokeTauri<string>('save_attachment_to_downloads', {
      hubUrl: getEffectiveHubUrl(),
      token: getAuthToken(),
      att: toDragAttachment(att)
    });
    recordFiles('download', [att], library);
    return path;
  }
  triggerBrowserDownload(att);
  return null;
}

async function probeBrowserDownload(url: string): Promise<void> {
  if (/^(blob:|data:)/i.test(url)) return;
  let res = await fetch(url, { method: 'HEAD', cache: 'no-store' });
  if (res.status === 405 || res.status === 501) {
    res = await fetch(url, {
      method: 'GET',
      headers: { Range: 'bytes=0-0' },
      cache: 'no-store'
    });
    try { await res.body?.cancel(); } catch {}
    if (res.status === 416) return;
  }
  if (!res.ok) {
    const err = new Error(`Could not download the file (HTTP ${res.status}).`) as Error & { status?: number };
    err.status = res.status;
    throw err;
  }
}

export async function downloadAttachments(
  attachments: Attachment[],
  opts?: {
    probe?: (att: Attachment, url: string) => Promise<void>;
    delayMs?: number;
  }
): Promise<BatchDownloadResult> {
  const desktop = isTauri();
  const saved: Attachment[] = [];
  const dispatched: Attachment[] = [];
  const failed: BatchDownloadFailure[] = [];
  let lastPath: string | null = null;
  const delayMs = opts?.delayMs ?? 180;
  const probe = opts?.probe ?? ((_att: Attachment, url: string) => probeBrowserDownload(url));

  for (const att of attachments) {
    if (att.source_offline) {
      failed.push(classifyDownloadFailure(att, null, { offline: true }));
      continue;
    }
    if (desktop) {
      try {
        const path = await saveAttachmentToDownloads(att);
        if (!path) {
          failed.push(classifyDownloadFailure(att, new Error('Could not save file to Downloads.')));
          continue;
        }
        lastPath = path;
        saved.push(att);
      } catch (err) {
        failed.push(classifyDownloadFailure(att, err));
      }
    } else {
      try {
        const url = getDownloadUrl(att.content_url);
        await probe(att, url);
        if (dispatched.length > 0 && delayMs > 0) {
          await new Promise((r) => setTimeout(r, delayMs));
        }
        triggerBrowserDownload(att);
        dispatched.push(att);
      } catch (err) {
        failed.push(classifyDownloadFailure(att, err));
      }
    }
  }
  const count = desktop ? saved.length : dispatched.length;
  return {
    mode: desktop ? 'desktop' : 'browser',
    total: attachments.length,
    saved,
    dispatched,
    failed,
    count,
    lastPath
  };
}

export function triggerBrowserDownload(att: Attachment): void {
  const a = document.createElement('a');
  a.href = getDownloadUrl(att.content_url);
  a.download = att.filename;
  a.rel = 'noopener';
  document.body.appendChild(a);
  a.click();
  a.remove();
  recordFiles('download', [att]);
}

export async function getHubConfig(): Promise<HubConfig | null> {
  if (!isTauri()) return null;
  try {
    return await invokeTauri<HubConfig>('get_hub_config');
  } catch {
    return null;
  }
}

export async function setHubConfig(
  url: string,
  token: string | null,
  autostartLocal: boolean,
  libraryId?: string | null,
  libraryName?: string | null
): Promise<HubConfig | null> {
  if (!isTauri()) return null;
  return invokeTauri<HubConfig>('set_hub_config', {
    url,
    token,
    autostartLocal,
    libraryId: libraryId ?? null,
    libraryName: libraryName ?? null
  });
}

export async function checkLocalHub(): Promise<LocalHubStatus | null> {
  if (!isTauri()) return null;
  try {
    return await invokeTauri<LocalHubStatus>('check_local_hub');
  } catch {
    return null;
  }
}

export async function startLocalHub(): Promise<LocalHubStatus> {
  return invokeTauri<LocalHubStatus>('start_local_hub');
}

export async function stopLocalHub(): Promise<void> {
  if (!isTauri()) return;
  await invokeTauri<void>('stop_local_hub');
}

export async function discoverTailscaleHubs(excludeLibraryId?: string | null): Promise<NearbyHub[]> {
  if (!isTauri()) return [];
  try {
    const hubs = await invokeTauri<NearbyHub[]>('discover_tailscale_hubs', {
      excludeLibraryId: excludeLibraryId ?? null
    });
    return Array.isArray(hubs) ? hubs : [];
  } catch {
    return [];
  }
}

export const nativeUpdater: NativeUpdater = {
  getUpdaterInfo: () => invokeTauri<UpdaterInfo>('get_updater_info'),
  checkForUpdate: () => invokeTauri<UpdateCheck>('check_for_update'),
  installUpdate: (updateId) => invokeTauri<void>('install_update', { updateId })
};

export async function showQuickCapture(): Promise<void> {
  if (!isTauri()) return;
  await invokeTauri<void>('show_quick_capture');
}

export async function hideQuickCapture(): Promise<void> {
  if (!isTauri()) return;
  await invokeTauri<void>('hide_quick_capture');
}

export async function getQuickCaptureShortcut(): Promise<string> {
  if (!isTauri()) return 'CommandOrControl+Shift+Space';
  try {
    return await invokeTauri<string>('get_quick_capture_shortcut');
  } catch {
    return 'CommandOrControl+Shift+Space';
  }
}

export async function setQuickCaptureShortcut(shortcut: string): Promise<string> {
  if (!isTauri()) return shortcut;
  return invokeTauri<string>('set_quick_capture_shortcut', { shortcut });
}

export async function showQuickFind(): Promise<void> {
  if (isTauri()) await invokeTauri<void>('show_quick_find');
}

export async function hideQuickFind(): Promise<void> {
  if (isTauri()) await invokeTauri<void>('hide_quick_find');
}

export async function getQuickFindShortcutStatus(): Promise<ShortcutStatus | null> {
  if (!isTauri()) return null;
  const status = await invokeTauri<ShortcutStatus | string>('get_quick_find_shortcut');
  return typeof status === 'string' ? { shortcut: status, registered: false } : status;
}

export async function getQuickFindShortcut(): Promise<string> {
  return (await getQuickFindShortcutStatus())?.shortcut ?? 'CommandOrControl+Shift+K';
}

export async function setQuickFindShortcut(shortcut: string): Promise<string> {
  return isTauri() ? invokeTauri<string>('set_quick_find_shortcut', { shortcut }) : shortcut;
}

export interface QuickFindTarget {
  child_id?: string;
  attachment_id?: string;
  link_id?: string;
  source?: MatchContext['source'];
  field?: string;
  version?: string;
  timestamp_ms?: number;
}

export type QuickFindResult =
  | {
      kind: 'item';
      id: string;
      operation_id?: string;
      library_id?: string | null;
      target?: QuickFindTarget;
      expects_match?: boolean;
    }
  | {
      kind: 'channel';
      slug: string;
      operation_id?: string;
      library_id?: string | null;
    };

export interface QuickFindResultMeta {
  operationId?: string;
  libraryId?: string | null;
  target?: QuickFindTarget;
  correlationFailed: boolean;
}

type QuickFindMatchContext = MatchContext & { field?: string; version?: string };
type QuickFindMatchEnvelope = {
  operation_id: string;
  id: string;
  library_id: string | null;
  target?: QuickFindTarget;
  match?: QuickFindMatchContext;
};

const matchEvent = 'wzyrm://quick-find-match';
const MAX_PENDING_QUICK_FIND_MATCHES = 16;
let quickFindOpSeq = 0;

function nextQuickFindOperationId(): string {
  if (typeof crypto !== 'undefined' && typeof crypto.randomUUID === 'function') {
    return crypto.randomUUID();
  }
  return `qf-${Date.now()}-${++quickFindOpSeq}`;
}

function deriveQuickFindTarget(match?: QuickFindMatchContext): QuickFindTarget | undefined {
  if (!match) return undefined;
  const child_id = match.attachment_id || match.link_id || undefined;
  return {
    ...(child_id ? { child_id } : {}),
    ...(match.attachment_id ? { attachment_id: match.attachment_id } : {}),
    ...(match.link_id ? { link_id: match.link_id } : {}),
    source: match.source,
    field: match.field ?? match.source,
    ...(match.version ? { version: match.version } : {}),
    ...(match.timestamp_ms != null ? { timestamp_ms: match.timestamp_ms } : {})
  };
}

function quickFindTargetsMatch(a?: QuickFindTarget, b?: QuickFindTarget): boolean {
  if (!a && !b) return true;
  if (!a || !b) return false;
  return (a.child_id ?? '') === (b.child_id ?? '')
    && (a.attachment_id ?? '') === (b.attachment_id ?? '')
    && (a.link_id ?? '') === (b.link_id ?? '')
    && (a.source ?? '') === (b.source ?? '')
    && (a.field ?? '') === (b.field ?? '')
    && (a.version ?? '') === (b.version ?? '')
    && (a.timestamp_ms ?? null) === (b.timestamp_ms ?? null);
}

// Carry operation_id, library_id, and exact target through the window command so a failed IPC can never pair a stale match.
export async function openQuickFindResult(result: QuickFindResult, match?: QuickFindMatchContext): Promise<void> {
  const operation_id = result.operation_id || nextQuickFindOperationId();
  const library_id = result.library_id !== undefined ? result.library_id : getStoredLibraryId();
  if (result.kind === 'item') {
    const target = result.target ?? deriveQuickFindTarget(match);
    const expects_match = result.expects_match ?? Boolean(match);
    const payload: QuickFindResult = {
      ...result,
      operation_id,
      library_id,
      ...(target ? { target } : {}),
      expects_match
    };
    if (match) {
      const w = window as Window & {
        __TAURI__?: { event?: { emitTo?: (target: string, event: string, data: QuickFindMatchEnvelope) => Promise<void> } };
      };
      await w.__TAURI__?.event?.emitTo?.('main', matchEvent, {
        operation_id,
        id: result.id,
        library_id,
        ...(target ? { target } : {}),
        match
      }).catch(() => {});
    }
    await invokeTauri<void>('open_quick_find_result', { result: payload });
    return;
  }
  await invokeTauri<void>('open_quick_find_result', {
    result: { ...result, operation_id, library_id }
  });
}

export async function listenQuickFindResults(
  handler: (result: QuickFindResult, match: QuickFindMatchContext | undefined, meta: QuickFindResultMeta) => void
) {
  const pending = new Map<string, QuickFindMatchEnvelope>();
  const offMatch = await listenTauriEvent<QuickFindMatchEnvelope>(matchEvent, data => {
    if (!data?.operation_id) return;
    pending.delete(data.operation_id);
    pending.set(data.operation_id, data);
    while (pending.size > MAX_PENDING_QUICK_FIND_MATCHES) {
      const oldest = pending.keys().next().value;
      if (oldest === undefined) break;
      pending.delete(oldest);
    }
  });
  const offResult = await listenTauriEvent<QuickFindResult>('wzyrm://quick-find-result', result => {
    const currentLibrary = getStoredLibraryId();
    const resultLibrary = result.library_id;
    const libraryMismatch = resultLibrary !== undefined && resultLibrary !== currentLibrary;

    if (result.kind === 'channel') {
      handler(result, undefined, {
        operationId: result.operation_id,
        libraryId: resultLibrary,
        correlationFailed: libraryMismatch
      });
      return;
    }

    const opId = result.operation_id;
    const data = opId ? pending.get(opId) : undefined;
    if (opId) pending.delete(opId);

    const expectsMatch = Boolean(result.expects_match);
    const target = result.target ?? data?.target;
    let matched: QuickFindMatchContext | undefined;
    let correlationFailed = libraryMismatch;

    if (!libraryMismatch && data) {
      const sameOp = data.operation_id === opId;
      const sameItem = data.id === result.id;
      const sameLib = data.library_id === currentLibrary && (resultLibrary === undefined || data.library_id === resultLibrary);
      const sameTarget = result.target ? quickFindTargetsMatch(result.target, data.target) : true;
      if (sameOp && sameItem && sameLib && sameTarget) {
        matched = data.match;
      } else if (expectsMatch) {
        correlationFailed = true;
      }
    } else if (expectsMatch) {
      correlationFailed = true;
    }

    handler(result, correlationFailed ? undefined : matched, {
      operationId: opId,
      libraryId: resultLibrary,
      target,
      correlationFailed
    });
  });
  return () => {
    pending.clear();
    offMatch();
    offResult();
  };
}

export async function copyNativeAttachments(attachments: Attachment[]): Promise<void> {
  await invokeTauri<void>('copy_attachment_to_clipboard', {
    hubUrl: getEffectiveHubUrl(),
    token: getAuthToken(),
    items: attachments.map(toDragAttachment)
  });
}

export interface DoubleCopyCapabilities {
  supported: boolean;
  supports_images: boolean;
  reason: string | null;
}

export async function getDoubleCopyCapabilities(): Promise<DoubleCopyCapabilities> {
  try {
    return await invokeTauri<DoubleCopyCapabilities>('get_double_copy_capabilities');
  } catch {
    return { supported: false, supports_images: false, reason: 'This desktop version can’t confirm Double-Copy support. Use Quick Capture instead.' };
  }
}

export async function getDoubleCopyEnabled(): Promise<boolean> {
  if (!isTauri()) return false;
  try {
    return await invokeTauri<boolean>('get_double_copy_enabled');
  } catch {
    return false;
  }
}

export async function setDoubleCopyEnabled(enabled: boolean): Promise<boolean> {
  if (!isTauri()) return false;
  return invokeTauri<boolean>('set_double_copy_enabled', { enabled });
}

export const shelfEvents: ShelfEvents = {
  listen: (handler) => listenTauriEvent<string>('wzyrm://shelf-changed', handler),
  emit: async (libraryId) => {
    const w = window as Window & { __TAURI__?: { event?: { emit?: (name: string, id: string) => Promise<void> } } };
    await w.__TAURI__?.event?.emit?.('wzyrm://shelf-changed', libraryId);
  }
};

export function openShelfWindow() {
  return invokeTauri<void>('open_shelf_window');
}

export function closeShelfWindow() {
  return invokeTauri<void>('close_shelf_window');
}

export async function openFloatWindow(attachments: Attachment[]): Promise<string | null> {
  if (!isTauri() || attachments.length === 0) return null;
  const items = attachments.slice(0, 8).map(file => {
    const dims = floatImageDimensions(file);
    return {
      ...toDragAttachment(file),
      preview_url: file.preview_url,
      ...(dims ? { width: dims.width, height: dims.height } : {})
    };
  });
  return invokeTauri<string>('open_float_window', {
    hubUrl: getEffectiveHubUrl(),
    token: getAuthToken(),
    items
  });
}

export async function getFloatPayload(label: string): Promise<FloatPayload | null> {
  if (!isTauri()) return null;
  try {
    return await invokeTauri<FloatPayload>('get_float_payload', { label });
  } catch {
    return null;
  }
}

export async function closeFloatWindow(label: string): Promise<void> {
  if (!isTauri()) return;
  await invokeTauri<void>('close_float_window', { label });
}

export async function openExternalUrl(url: string): Promise<boolean> {
  if (!safeExternalLink(url)) return false;
  if (isTauri()) {
    await invokeTauri<void>('open_external_url', { url });
    return true;
  }
  window.open(url, '_blank', 'noopener,noreferrer');
  return true;
}

export async function openUrlsInNewBrowserWindow(urls: string[]): Promise<number> {
  const valid = urls.filter(normalizeTabUrl).slice(0, 200);
  if (valid.length === 0) return 0;
  if (isTauri()) {
    return invokeTauri<number>('open_urls_in_new_browser_window', { urls: valid });
  }
  let opened = 0;
  for (const u of valid) {
    // Opening the destination with noopener directly returns null even on success.
    const tab = window.open('about:blank', '_blank');
    if (!tab) break;
    tab.opener = null;
    const link = tab.document.createElement('a');
    link.rel = 'noreferrer';
    link.href = u;
    link.click();
    opened++;
  }
  return opened;
}

export async function detectBrowserTabs(): Promise<BrowserWindowTabs[]> {
  if (!isTauri()) return [];
  return invokeTauri<BrowserWindowTabs[]>('detect_browser_tabs');
}

export async function detectOpenTabs() {
  if (!isTauri()) return null;
  let timer: ReturnType<typeof setTimeout> | undefined;
  try {
    const timeout = new Promise<BrowserWindowTabs[]>(resolve => {
      timer = setTimeout(() => resolve([]), 5000);
    });
    return openTabKeys(await Promise.race([detectBrowserTabs(), timeout]));
  } catch {
    return null;
  } finally {
    clearTimeout(timer);
  }
}

export async function closeBrowserWindow(params: CloseBrowserWindowParams): Promise<number> {
  if (!isTauri()) return 0;
  return invokeTauri<number>('close_browser_window', {
    browser: params.browser,
    windowId: params.windowId || null,
    urlsToClose: params.urlsToClose,
    keepPinned: params.keepPinned
  });
}

export async function revealAttachmentInFileManager(params: RevealAttachmentParams): Promise<string> {
  if (!isTauri()) {
    throw new Error('Reveal in file manager is only available in the desktop app');
  }
  return invokeTauri<string>('reveal_in_file_manager', {
    attachmentId: params.attachmentId,
    filename: params.filename,
    downloadUrl: params.downloadUrl ?? null,
    localPath: params.localPath ?? null
  });
}

function clampZoom(z: number): number {
  if (!Number.isFinite(z)) return 1;
  return Math.round(Math.max(0.7, Math.min(1.5, z)) * 100) / 100;
}

export async function getUiZoom(): Promise<number> {
  if (!isTauri()) return 1;
  try {
    const z = await invokeTauri<number>('get_ui_zoom');
    return clampZoom(z);
  } catch {
    return 1;
  }
}

export async function setUiZoom(zoom: number): Promise<number> {
  const clamped = clampZoom(zoom);
  if (!isTauri()) return clamped;
  const res = await invokeTauri<number>('set_ui_zoom', { zoom: clamped });
  return clampZoom(typeof res === 'number' ? res : clamped);
}

export async function getHostSettings(): Promise<HostSettings> {
  if (!isTauri()) {
    return { keep_running_in_background: false, launch_at_login: false };
  }
  try {
    return await invokeTauri<HostSettings>('get_host_settings');
  } catch {
    return { keep_running_in_background: false, launch_at_login: false };
  }
}

export async function setHostSettings(opts: {
  keepRunningInBackground: boolean;
  launchAtLogin: boolean;
}): Promise<HostSettings> {
  if (!isTauri()) {
    return {
      keep_running_in_background: opts.keepRunningInBackground,
      launch_at_login: opts.launchAtLogin
    };
  }
  return invokeTauri<HostSettings>('set_host_settings', {
    keepRunningInBackground: opts.keepRunningInBackground,
    launchAtLogin: opts.launchAtLogin
  });
}

export async function saveBackupKey(recoveryKey: string, backupFolder?: string): Promise<string | null> {
  return invokeTauri<string | null>('save_backup_key', { recoveryKey, backupFolder: backupFolder ?? null });
}

export async function pickFolder(title?: string | null): Promise<string | null> {
  if (!isTauri()) return null;
  try {
    const res = await invokeTauri<string | null>('pick_folder', {
      title: title ?? null
    });
    return typeof res === 'string' && res.length > 0 ? res : null;
  } catch {
    return null;
  }
}

export async function getFileTypeIcon(params: {
  extension: string;
  localPath?: string | null;
}): Promise<string | null> {
  if (!isTauri()) return null;
  try {
    const res = await invokeTauri<string | null>('get_file_type_icon', {
      extension: params.extension,
      localPath: params.localPath ?? null
    });
    return typeof res === 'string' && res.startsWith('data:image/png;base64,') ? res : null;
  } catch {
    return null;
  }
}

export interface LocalFileDigest {
  display_name: string;
  size_bytes: number;
  sha256: string;
}

export interface PickedFolder {
  path: string;
  display_name: string;
}

export interface TakePublishEntry {
  item_id: string;
  attachment_id: string;
  channel_id: string;
  filename: string;
  sha256: string;
  size: number;
}

export type TakePublishStatus = 'ok' | 'ok_with_warning' | 'partial' | 'cancelled';

export interface TakePublishResult {
  status: TakePublishStatus;
  target_dir: string;
  written_paths: string[];
  written_names: string[];
  count: number;
  warning?: string | null;
  failed_name?: string | null;
  message?: string | null;
}

export async function pickLocalFileDigest(title?: string | null): Promise<LocalFileDigest | null> {
  if (!isTauri()) return null;
  return invokeTauri<LocalFileDigest | null>('pick_local_file_digest', {
    title: title ?? null
  });
}

export async function pickTakeFolder(title?: string | null): Promise<PickedFolder | null> {
  if (!isTauri()) return null;
  const res = await invokeTauri<PickedFolder | null>('pick_take_folder', {
    title: title ?? null
  });
  return res && typeof res.path === 'string' && res.path.length > 0 ? res : null;
}

export async function planTakeFilenames(names: string[]): Promise<string[]> {
  if (!isTauri()) return names;
  return invokeTauri<string[]>('plan_take_filenames', { names });
}

export async function cancelTakePublish(operationId: string): Promise<boolean> {
  if (!isTauri() || !operationId) return false;
  return invokeTauri<boolean>('cancel_take_publish', { operationId });
}

export async function takePublishOriginals(params: {
  targetDir: string;
  seedSha256: string;
  entries: TakePublishEntry[];
  operationId?: string | null;
  baseUrl?: string;
  token?: string | null;
}): Promise<TakePublishResult> {
  if (!isTauri()) {
    throw new Error('Putting originals directly into a folder is only available in the desktop app.');
  }
  return invokeTauri<TakePublishResult>('take_publish_originals', {
    baseUrl: params.baseUrl ?? getEffectiveHubUrl(),
    token: params.token !== undefined ? params.token : getAuthToken(),
    targetDir: params.targetDir,
    seedSha256: params.seedSha256,
    entries: params.entries,
    operationId: params.operationId ?? null
  });
}
