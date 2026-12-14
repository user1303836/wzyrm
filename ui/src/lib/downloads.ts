import type { WSEvent } from './types';

export interface DownloadState {
  url?: string;
  platformLabel: string;
  status: 'downloading' | 'failed';
  error?: string;
}

export function updateDownloads(downloads: Record<string, DownloadState[]>, ev: WSEvent) {
  const p: {
    item_id?: string;
    platform?: string;
    platform_label?: string;
    url?: string;
    status?: string;
    error?: string;
  } = ev.payload ?? {};
  const id = p.item_id || ev.item_id;
  if (!id) return;

  // Older hubs send item-wide completions without a URL.
  const next = (downloads[id] ?? []).filter(d => d.url && p.url && d.url !== p.url);
  const platformLabel = p.platform_label || p.platform || 'media';
  if (ev.type === 'xdl.started') {
    next.unshift({ url: p.url, platformLabel, status: 'downloading' });
  } else if (ev.type === 'xdl.finished' && p.status === 'failed') {
    next.push({ url: p.url, platformLabel, status: 'failed', error: p.error });
  }
  if (next.length) downloads[id] = next;
  else delete downloads[id];
}
