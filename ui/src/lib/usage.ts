import { fetchUsage, HttpError, postUsage } from './api.ts';
import { mergeUsage } from './exploreMemory.ts';
import { getStoredLibraryId, loadCachedFeed, saveCachedFeed } from './offline.ts';
import { rememberUses, saveUsageHistory, usageHistory, usageLimit, type UsedTarget } from './quickFind.ts';
import type { Attachment, Item, UsageAction } from './types';

export const usageChanged = 'wzyrm-usage-changed';
const syncing = new Map<string, Promise<void>>();

export async function loadUsage(library: string | null, query: string, cached: Item[], signal: AbortSignal, preview = false) {
  const local = usageHistory(library);
  const limit = preview ? 8 : usageLimit;
  try {
    const hub = await fetchUsage(query, limit, signal);
    const merged = mergeUsage(hub, local.filter(row => row.pending), cached, query);
    if (library && !signal.aborted && (!query || query === 'used:true')) {
      void saveCachedFeed(preview ? 'usage-preview' : 'usage', merged, library, limit);
    }
    return merged.slice(0, limit);
  } catch (error) {
    if (signal.aborted || !library || (error instanceof HttpError && [401, 403].includes(error.status))) throw error;
    const saved = await Promise.all(['usage-preview', 'usage'].map(key => loadCachedFeed(key, library).catch(() => null)));
    const items = saved.flatMap(group => group ?? []);
    const history = items.map(item => ({ id: item.id, attachmentId: item.last_used?.attachment_id, lastUsed: item.last_used }));
    return mergeUsage([], [...local, ...history], [...items, ...cached], query).slice(0, limit);
  }
}

export function notifyUsageChanged() {
  if (typeof window !== 'undefined') window.dispatchEvent(new Event(usageChanged));
}

async function sendPending(library: string) {
  while (library === getStoredLibraryId() && navigator.onLine !== false) {
    const entry = usageHistory(library).find(row => row.pending && row.lastUsed);
    if (!entry?.lastUsed) return;
    let removed = false;
    try {
      await postUsage(library, entry.id, { ...entry.lastUsed, attachment_id: entry.attachmentId });
    } catch (error) {
      if (!(error instanceof HttpError && [400, 403, 404].includes(error.status))) return;
      removed = true;
    }
    // Re-read after the request so another drag or window can't lose its pending events.
    const history = usageHistory(library);
    const index = history.findIndex(row => row.pending && row.id === entry.id && row.attachmentId === entry.attachmentId &&
      row.lastUsed?.used_at === entry.lastUsed?.used_at && row.lastUsed?.action === entry.lastUsed?.action);
    if (index < 0) continue;
    if (removed) history.splice(index, 1);
    else history[index].pending = false;
    if (!saveUsageHistory(library, history)) return;
    if (removed) notifyUsageChanged();
  }
}

export function syncUsage(library: string | null) {
  if (!library) return;
  const active = syncing.get(library);
  if (active) return active;
  const task = Promise.resolve().then(() => sendPending(library)).finally(() => syncing.delete(library));
  syncing.set(library, task);
  return task;
}

export function recordTargets(action: UsageAction, targets: UsedTarget[], library = getStoredLibraryId()) {
  if (!library) return;
  const update = rememberUses(library, targets, action);
  if (!update) return;
  if (update.saved) void syncUsage(library);
  else {
    for (const entry of update.entries) {
      void postUsage(library, entry.id, { ...entry.lastUsed, attachment_id: entry.attachmentId }).catch(() => {});
    }
  }
  notifyUsageChanged();
}

export function recordUsage(action: UsageAction, id: string, attachmentId?: string, library = getStoredLibraryId()) {
  recordTargets(action, [{ id, attachmentId }], library);
}

export function recordFiles(action: UsageAction, files: Attachment[], library = getStoredLibraryId()) {
  recordTargets(action, files.map(file => ({
    id: file.item_id, attachmentId: /^(region|note)-/.test(file.id) ? undefined : file.id
  })), library);
}
