import type { IconName } from '../components/Icon.svelte';
import type { Channel, GlobalLens } from './types';

export const lenses: Record<GlobalLens, { label: string; icon: IconName }> = {
  everything: { label: 'Everything', icon: 'layers' },
  recent: { label: 'From devices', icon: 'smartphone' },
  media: { label: 'Media', icon: 'image' },
  audio: { label: 'Audio', icon: 'music' },
  link: { label: 'Links', icon: 'link' },
  file: { label: 'Files', icon: 'file' },
  pinned: { label: 'Pinned', icon: 'pin' }
};

const defaultOrder = Object.keys(lenses) as GlobalLens[];
export const sidebarWidth = { min: 196, max: 360, default: 240 };
export const sidebarStorageKey = (libraryId: string | null) => `wzyrm_sidebar_v1:${libraryId ?? 'local'}`;

export interface SidebarPrefs {
  order: GlobalLens[];
  hidden: GlobalLens[];
  favorites: string[];
  width: number;
  showAll: boolean;
}

export function clampSidebarWidth(width: number) {
  return Number.isFinite(width)
    ? Math.max(sidebarWidth.min, Math.min(sidebarWidth.max, Math.round(width)))
    : sidebarWidth.default;
}

export function toggleEntry<T>(list: T[], value: T) {
  return list.includes(value) ? list.filter((entry) => entry !== value) : [...list, value];
}

export function moveLens(order: GlobalLens[], lens: GlobalLens, delta: -1 | 1): GlobalLens[] {
  const index = order.indexOf(lens);
  const to = index + delta;
  if (index < 0 || to < 0 || to >= order.length) return order;
  const next = [...order];
  next[index] = next[to];
  next[to] = lens;
  return next;
}

export function sidebarPrefs(raw: string | null): SidebarPrefs {
  let saved: Partial<SidebarPrefs> = {};
  try { saved = JSON.parse(raw || '{}') ?? {}; } catch {}
  const known = (ids?: GlobalLens[]) => Array.isArray(ids) ? ids.filter((id) => defaultOrder.includes(id)) : [];
  const order = [...new Set([...known(saved.order), ...defaultOrder])];
  const hidden = [...new Set(known(saved.hidden))];
  const favorites = Array.isArray(saved.favorites)
    ? [...new Set(saved.favorites.filter((key) => typeof key === 'string' && /^(channel|view):.+/.test(key)))]
    : [];
  return {
    order,
    hidden: hidden.length < order.length ? hidden : [],
    favorites,
    width: clampSidebarWidth(saved.width ?? sidebarWidth.default),
    showAll: saved.showAll === true
  };
}

// Only fold untouched channels from the original seed batch, never a user's own empty channels.
export function isUnusedStarter(channel: Channel, general?: Channel) {
  return !!general && channel.created_at === general.created_at && channel.slug === channel.name &&
    ['audio', 'dev-inspo', 'misc'].includes(channel.slug) && !channel.item_count &&
    !channel.threads?.length && !channel.category_id;
}
