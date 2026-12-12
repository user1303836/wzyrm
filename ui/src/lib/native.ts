import type { Attachment } from './types';
import { getAuthToken, getDownloadUrl, getEffectiveHubUrl, resolveAssetUrl } from './api';

export interface DragAttachment {
  id: string;
  filename: string;
  content_url: string;
}

export interface HubConfig {
  url: string;
  token: string | null;
  autostart_local: boolean;
}

export interface LocalHubStatus {
  reachable: boolean;
  running_managed: boolean;
  url: string;
  binary_path: string | null;
  version: string | null;
  error: string | null;
}

type TauriInvokeFn = <T>(cmd: string, args?: Record<string, unknown>) => Promise<T>;

function getTauriInvoke(): TauriInvokeFn | null {
  if (typeof window === 'undefined') return null;
  const w = window as unknown as {
    __TAURI__?: { core?: { invoke?: TauriInvokeFn } };
    __TAURI_INTERNALS__?: { invoke?: TauriInvokeFn };
  };
  return w.__TAURI__?.core?.invoke ?? w.__TAURI_INTERNALS__?.invoke ?? null;
}

export function isTauri(): boolean {
  return getTauriInvoke() !== null;
}

export function isTauriMacOS(): boolean {
  if (!isTauri() || typeof navigator === 'undefined') return false;
  return /Mac/i.test(navigator.platform || navigator.userAgent || '');
}

async function invokeTauri<T>(cmd: string, args?: Record<string, unknown>): Promise<T> {
  const fn = getTauriInvoke();
  if (!fn) {
    throw new Error(`Tauri command "${cmd}" is only available in the desktop app`);
  }
  return fn<T>(cmd, args);
}

// Local in-memory map of attachment.id -> prepared local disk path for instant drag-out
const preparedPathCache = new Map<string, string>();
const inflightPrepares = new Map<string, Promise<string | null>>();

function toDragAttachment(att: Attachment): DragAttachment {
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

  const missing = attachments.filter((a) => !preparedPathCache.has(a.id) && !a.source_offline);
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
        preparedPathCache.set(att.id, paths[idx]);
      }
    });
  }

  return attachments
    .map((a) => preparedPathCache.get(a.id))
    .filter((p): p is string => Boolean(p));
}

export function prewarmDragAttachments(attachments: Attachment[]): void {
  if (!isTauri() || attachments.length === 0) return;
  const toWarm = attachments.filter(
    (a) => !a.source_offline && !preparedPathCache.has(a.id) && !inflightPrepares.has(a.id)
  );
  if (toWarm.length === 0) return;

  const p = prepareDragFiles(toWarm)
    .then(() => null)
    .catch(() => null)
    .finally(() => {
      for (const a of toWarm) inflightPrepares.delete(a.id);
    });

  for (const a of toWarm) {
    inflightPrepares.set(a.id, p);
  }
}

export function areAttachmentsPrepared(attachments: Attachment[]): boolean {
  if (!isTauri() || attachments.length === 0) return false;
  return attachments.every((a) => preparedPathCache.has(a.id));
}

export async function startNativeDrag(paths: string[], iconPath?: string | null): Promise<void> {
  if (!isTauri() || paths.length === 0) return;
  await invokeTauri<void>('start_native_drag', {
    paths,
    iconPath: iconPath ?? null
  });
}

/**
 * Initiates a native Tauri OS file drag for 1 or more attachments.
 * Uses pre-warmed cache paths immediately when ready; otherwise prepares first.
 */
export async function startNativeDragForAttachments(
  attachments: Attachment[],
  opts?: { onPreparingChange?: (preparing: boolean) => void }
): Promise<boolean> {
  if (!isTauri() || attachments.length === 0) return false;

  const valid = attachments.filter((a) => !a.source_offline);
  if (valid.length === 0) return false;

  const allCached = valid.every((a) => preparedPathCache.has(a.id));
  if (allCached) {
    const paths = valid.map((a) => preparedPathCache.get(a.id)!);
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

/**
 * Pointer-threshold native drag gesture helper for Tauri desktop.
 * Call from onpointerdown on any draggable attachment or SelectionBar handle.
 */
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

  // Pre-warm immediately on press
  prewarmDragAttachments(targets);

  const startX = e.clientX;
  const startY = e.clientY;
  let fired = false;

  const onMove = (me: PointerEvent) => {
    if (fired) return;
    const dx = me.clientX - startX;
    const dy = me.clientY - startY;
    if (Math.hypot(dx, dy) >= 6) {
      fired = true;
      cleanup();
      opts?.onDragStart?.();
      startNativeDragForAttachments(targets, {
        onPreparingChange: opts?.onPreparingChange
      }).catch((err) => {
        opts?.onError?.(err instanceof Error ? err.message : 'Native drag failed');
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

/**
 * Browser fallback: populates HTML5 DataTransfer with DownloadURL (Chromium drag-to-desktop/DAW/Figma)
 * and URI list for a single attachment.
 */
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

export function triggerBrowserDownload(att: Attachment): void {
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
