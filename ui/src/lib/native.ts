import type { Attachment } from './types';
import { getAuthToken, getDownloadUrl, getEffectiveHubUrl, resolveAssetUrl } from './api';
import { setTransparentDragImage, startDragPreview, stopDragPreview } from './dragPreview';

export interface DragAttachment {
  id: string;
  filename: string;
  content_url: string;
}

export interface HubConfig {
  url: string;
  token: string | null;
  autostart_local: boolean;
  quick_capture_shortcut?: string;
  double_copy_enabled?: boolean;
  ui_zoom?: number;
}

export interface FloatPayload {
  label: string;
  hub_url: string;
  token: string | null;
  items: DragAttachment[];
}

export interface StashEventPayload {
  channel: string;
  count: number;
  item_id: string | null;
  kind: 'text' | 'image' | 'files';
  source: 'double-copy' | 'desktop-drop';
}

export interface LocalHubStatus {
  reachable: boolean;
  running_managed: boolean;
  url: string;
  binary_path: string | null;
  version: string | null;
  error: string | null;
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

type TauriInvokeFn = <T>(cmd: string, args?: Record<string, unknown>) => Promise<T>;
type TauriListenFn = <T>(
  event: string,
  handler: (ev: { payload: T }) => void
) => Promise<() => void>;

function getTauriInvoke(): TauriInvokeFn | null {
  if (typeof window === 'undefined') return null;
  const w = window as unknown as {
    __TAURI__?: { core?: { invoke?: TauriInvokeFn } };
    __TAURI_INTERNALS__?: { invoke?: TauriInvokeFn };
  };
  return w.__TAURI__?.core?.invoke ?? w.__TAURI_INTERNALS__?.invoke ?? null;
}

function getTauriListen(): TauriListenFn | null {
  if (typeof window === 'undefined') return null;
  const w = window as unknown as {
    __TAURI__?: { event?: { listen?: TauriListenFn } };
  };
  return w.__TAURI__?.event?.listen ?? null;
}

export function isTauri(): boolean {
  return getTauriInvoke() !== null;
}

export function isTauriMacOS(): boolean {
  if (!isTauri() || typeof navigator === 'undefined') return false;
  return /Mac/i.test(navigator.platform || navigator.userAgent || '');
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

// Key by id + content_url so trimmed audio slices with query params never collide with the full file.
const preparedPathCache = new Map<string, string>();
const inflightPrepares = new Map<string, Promise<string | null>>();

function dragCacheKey(att: Pick<Attachment, 'id' | 'content_url'>): string {
  return `${att.id}::${att.content_url}`;
}

function toDragAttachment(att: Pick<Attachment, 'id' | 'filename' | 'content_url'>): DragAttachment {
  return {
    id: att.id,
    filename: att.filename,
    content_url: att.content_url
  };
}

export function clearDragCache(): void {
  preparedPathCache.clear();
  inflightPrepares.clear();
}

export async function prepareDragFiles(attachments: Attachment[]): Promise<string[]> {
  if (!isTauri() || attachments.length === 0) return [];

  const missing = attachments.filter((a) => !preparedPathCache.has(dragCacheKey(a)) && !a.source_offline);
  if (missing.length > 0) {
    const hubUrl = getEffectiveHubUrl();
    const token = getAuthToken();
    const paths = await invokeTauri<string[]>('prepare_drag_files', {
      hubUrl,
      token,
      items: missing.map(toDragAttachment)
    });
    missing.forEach((att, idx) => {
      if (paths[idx]) {
        preparedPathCache.set(dragCacheKey(att), paths[idx]);
      }
    });
  }

  return attachments
    .map((a) => preparedPathCache.get(dragCacheKey(a)))
    .filter((p): p is string => Boolean(p));
}

export function prewarmDragAttachments(attachments: Attachment[]): void {
  if (!isTauri() || attachments.length === 0) return;
  const toWarm = attachments.filter((a) => {
    const key = dragCacheKey(a);
    return !a.source_offline && !preparedPathCache.has(key) && !inflightPrepares.has(key);
  });
  if (toWarm.length === 0) return;

  const p = prepareDragFiles(toWarm)
    .then(() => null)
    .catch(() => null)
    .finally(() => {
      for (const a of toWarm) inflightPrepares.delete(dragCacheKey(a));
    });

  for (const a of toWarm) {
    inflightPrepares.set(dragCacheKey(a), p);
  }
}

export async function startNativeDrag(paths: string[], iconPath?: string | null): Promise<void> {
  if (!isTauri() || paths.length === 0) return;
  stopDragPreview();
  await invokeTauri<void>('start_native_drag', {
    paths,
    iconPath: iconPath ?? null
  });
}

export async function startNativeDragForAttachments(
  attachments: Attachment[],
  opts?: { onPreparingChange?: (preparing: boolean) => void }
): Promise<boolean> {
  if (!isTauri() || attachments.length === 0) return false;

  const valid = attachments.filter((a) => !a.source_offline);
  if (valid.length === 0) return false;

  const allCached = valid.every((a) => preparedPathCache.has(dragCacheKey(a)));
  if (allCached) {
    const paths = valid.map((a) => preparedPathCache.get(dragCacheKey(a))!);
    await startNativeDrag(paths, null);
    return true;
  }

  opts?.onPreparingChange?.(true);
  try {
    const paths = await prepareDragFiles(valid);
    if (paths.length === 0) return false;
    await startNativeDrag(paths, null);
    return true;
  } finally {
    opts?.onPreparingChange?.(false);
  }
}

export function beginNativePointerDrag(
  e: PointerEvent,
  getTargets: () => Attachment[],
  opts?: {
    onPreparingChange?: (preparing: boolean) => void;
    onDragStart?: () => void;
    onError?: (err: string) => void;
  }
): void {
  if (!isTauri() || e.button !== 0) return;
  const targets = getTargets();
  if (targets.length === 0) return;

  prewarmDragAttachments(targets);

  const startX = e.clientX;
  const startY = e.clientY;
  let fired = false;

  const onMove = (me: PointerEvent) => {
    if (fired) return;
    if (Math.hypot(me.clientX - startX, me.clientY - startY) >= 6) {
      fired = true;
      cleanup();
      opts?.onDragStart?.();
      const valid = targets.filter((a) => !a.source_offline);
      const allCached = valid.length > 0 && valid.every((a) => preparedPathCache.has(dragCacheKey(a)));
      if (!allCached && valid.length > 0) {
        const first = valid[0];
        startDragPreview(
          {
            kind: 'file',
            title: valid.length === 1 ? first.filename : `${valid.length} files`,
            subtitle: 'Preparing native drag…',
            thumbUrl: first.kind === 'image' ? resolveAssetUrl(first.thumb_url || first.content_url) : null,
            icon: first.kind === 'audio' ? 'music' : first.kind === 'video' ? 'video' : 'file-text',
            count: valid.length
          },
          me.clientX,
          me.clientY
        );
      }
      startNativeDragForAttachments(targets, {
        onPreparingChange: opts?.onPreparingChange
      })
        .catch((err) => {
          opts?.onError?.(err instanceof Error ? err.message : 'Native drag failed');
        })
        .finally(() => {
          stopDragPreview();
        });
    }
  };

  const cleanup = () => {
    window.removeEventListener('pointermove', onMove);
    window.removeEventListener('pointerup', cleanup);
    window.removeEventListener('pointercancel', cleanup);
  };

  window.addEventListener('pointermove', onMove);
  window.addEventListener('pointerup', cleanup);
  window.addEventListener('pointercancel', cleanup);
}

export function setBrowserAttachmentDragData(e: DragEvent, att: Attachment): void {
  if (!e.dataTransfer || att.source_offline) return;
  e.stopPropagation();
  const absUrl = new URL(resolveAssetUrl(att.content_url), window.location.origin).href;
  const mime = att.mime_type || 'application/octet-stream';
  const safeName = att.filename.replace(/:/g, '_');
  try {
    e.dataTransfer.setData('DownloadURL', `${mime}:${safeName}:${absUrl}`);
    e.dataTransfer.setData('text/uri-list', absUrl);
    e.dataTransfer.setData('text/plain', absUrl);
    e.dataTransfer.effectAllowed = 'copy';
  } catch {}
  setTransparentDragImage(e);
  startDragPreview(
    {
      kind: 'file',
      title: att.filename,
      subtitle: att.kind === 'audio' ? 'Audio file' : att.kind === 'video' ? 'Video file' : 'Drag to export',
      thumbUrl: att.kind === 'image' ? resolveAssetUrl(att.thumb_url || att.content_url) : null,
      icon: att.kind === 'audio' ? 'music' : att.kind === 'video' ? 'video' : 'file-text',
      count: 1
    },
    e.clientX,
    e.clientY
  );
}

export async function revealInFinder(path: string): Promise<void> {
  if (!isTauri()) return;
  await invokeTauri<void>('reveal_in_finder', { path });
}

export async function saveAttachmentToDownloads(att: Attachment): Promise<string | null> {
  if (att.source_offline) return null;
  if (isTauri()) {
    return invokeTauri<string>('save_attachment_to_downloads', {
      hubUrl: getEffectiveHubUrl(),
      token: getAuthToken(),
      att: toDragAttachment(att)
    });
  }
  triggerBrowserDownload(att);
  return null;
}

export async function downloadAttachments(
  attachments: Attachment[]
): Promise<{ count: number; lastPath: string | null }> {
  const valid = attachments.filter((a) => !a.source_offline);
  let lastPath: string | null = null;
  let count = 0;

  for (const att of valid) {
    if (isTauri()) {
      try {
        lastPath = await saveAttachmentToDownloads(att);
        count++;
      } catch {}
    } else {
      triggerBrowserDownload(att);
      count++;
      if (valid.length > 1) {
        await new Promise((r) => setTimeout(r, 180));
      }
    }
  }
  return { count, lastPath };
}

export function triggerBrowserDownload(att: Pick<Attachment, 'content_url' | 'filename'>): void {
  const a = document.createElement('a');
  a.href = getDownloadUrl(att.content_url);
  a.download = att.filename;
  a.rel = 'noopener';
  document.body.appendChild(a);
  a.click();
  a.remove();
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
  autostartLocal: boolean
): Promise<HubConfig | null> {
  if (!isTauri()) return null;
  return invokeTauri<HubConfig>('set_hub_config', {
    url,
    token,
    autostartLocal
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
  await invokeTauri<void>('set_quick_capture_shortcut', { shortcut });
  return shortcut;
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

export async function openFloatWindow(attachments: Attachment[]): Promise<string | null> {
  if (!isTauri() || attachments.length === 0) return null;
  const items = attachments.slice(0, 8).map(toDragAttachment);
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
  if (!/^https?:\/\//i.test(url)) return false;
  if (isTauri()) {
    await invokeTauri<void>('open_external_url', { url });
    return true;
  }
  window.open(url, '_blank', 'noopener,noreferrer');
  return true;
}

export async function openUrlsInNewBrowserWindow(urls: string[]): Promise<number> {
  const valid = urls.filter((u) => /^https?:\/\//i.test(u)).slice(0, 200);
  if (valid.length === 0) return 0;
  if (isTauri()) {
    return invokeTauri<number>('open_urls_in_new_browser_window', { urls: valid });
  }
  let opened = 0;
  for (const u of valid) {
    const w = window.open(u, '_blank', 'noopener,noreferrer');
    if (w) opened++;
  }
  return opened;
}

export async function detectBrowserTabs(): Promise<BrowserWindowTabs[]> {
  if (!isTauri()) return [];
  return invokeTauri<BrowserWindowTabs[]>('detect_browser_tabs');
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
