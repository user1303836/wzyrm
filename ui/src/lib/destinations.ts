import { channelLabel } from './channels.ts';
import { sidebarPrefs, sidebarStorageKey } from './sidebar.ts';
import type { Channel } from './types';

export function filterChannels(channels: Channel[], query: string) {
  const text = query.trim().replace(/^#/, '').normalize('NFC').toLowerCase();
  if (!text) return channels;
  const matches: Channel[][] = [[], [], []];
  for (const channel of channels) {
    const names = [channel.slug, channel.name, channelLabel(channel.slug, false)].map(name => name.normalize('NFC').toLowerCase());
    if (names.includes(text)) matches[0].push(channel);
    else if (names.some(name => name.startsWith(text))) matches[1].push(channel);
    else if (names.some(name => name.includes(text))) matches[2].push(channel);
  }
  return matches.flat();
}

const recentKey = (library: string) => `wzyrm_recent_channels_v1:${library}`;

function recentChannels(library: string): string[] {
  try {
    const list = JSON.parse(localStorage.getItem(recentKey(library)) ?? '[]');
    if (Array.isArray(list)) return list.filter(id => typeof id === 'string');
  } catch {}
  return [];
}

export function rememberChannel(library: string | null, id: string) {
  if (!library || !id) return;
  const ids = new Set([id, ...recentChannels(library)]);
  try { localStorage.setItem(recentKey(library), JSON.stringify([...ids].slice(0, 8))); } catch {}
}

export function remapRecentChannels(library: string | null, remapId: (id: string) => string) {
  if (!library) return;
  const existing = recentChannels(library);
  if (!existing.length) return;
  let changed = false;
  const next: string[] = [];
  const seen = new Set<string>();
  for (const id of existing) {
    const mapped = remapId(id);
    if (mapped !== id) changed = true;
    if (seen.has(mapped)) {
      changed = true;
      continue;
    }
    seen.add(mapped);
    next.push(mapped);
  }
  if (!changed) return;
  try { localStorage.setItem(recentKey(library), JSON.stringify(next.slice(0, 8))); } catch {}
}

export function paletteChannels(channels: Channel[], library: string | null) {
  let favorites: string[] = [];
  try {
    const prefs = sidebarPrefs(localStorage.getItem(sidebarStorageKey(library)));
    favorites = prefs.favorites.filter(key => key.startsWith('channel:')).map(key => key.slice('channel:'.length));
  } catch {}
  const recent = library ? recentChannels(library) : [];
  const top = [...channels].sort((a, b) => b.item_count - a.item_count || a.position - b.position);
  const byId = new Map(channels.map(ch => [ch.id, ch]));
  const order = new Set([...favorites, ...recent, ...top.map(ch => ch.id)]);
  const scratchpad = channels.find(ch => ch.kind === 'scratchpad');
  const rows: Channel[] = [];
  for (const id of order) {
    const channel = byId.get(id);
    if (channel && channel !== scratchpad) rows.push(channel);
    if (rows.length === (scratchpad ? 7 : 8)) break;
  }
  if (scratchpad) rows.push(scratchpad);
  return rows;
}

export function palettePosition(
  pointer: { x: number; y: number },
  size: { width: number; height: number },
  viewport: { width: number; height: number }
) {
  const edge = 8;
  const gap = 12;
  const right = pointer.x + gap;
  const left = pointer.x - size.width - gap;
  const x = right + size.width <= viewport.width - edge ? right : left;
  const y = pointer.y - size.height / 2;
  return {
    left: Math.max(edge, Math.min(x, viewport.width - size.width - edge)),
    top: Math.max(edge, Math.min(y, viewport.height - size.height - edge))
  };
}
