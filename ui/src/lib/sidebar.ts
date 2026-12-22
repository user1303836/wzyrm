import type { IconName } from '../components/Icon.svelte';
import type { Channel, GlobalLens } from './types';

export function inlineRename(target: { name: string }, draft: string) {
  const next = draft.trim();
  return next && next !== target.name.trim() ? next : null;
}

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
  collapsedChannels: string[];
  width: number;
  compact: boolean;
  showAll: boolean;
}

// A saved order can put other lenses on either side of Everything.
export function lensRows(visible: GlobalLens[]): GlobalLens[][] {
  function group(ids: GlobalLens[]) {
    if (ids.length <= 3) return ids.length ? [ids] : [];
    const split = Math.ceil(ids.length / 2);
    return [ids.slice(0, split), ids.slice(split)];
  }
  const anchor = visible.indexOf('everything');
  if (anchor < 0) return group(visible);
  return [...group(visible.slice(0, anchor)), ['everything'], ...group(visible.slice(anchor + 1))];
}

const compactCount = new Intl.NumberFormat('en-US', { notation: 'compact', maximumFractionDigits: 1 });

export function lensTile(id: GlobalLens, wide: boolean, libraryCount: number, freshDevices: boolean) {
  const { label, icon } = lenses[id];
  const fresh = id === 'recent' && freshDevices;
  const count = id === 'everything' && libraryCount > 0 ? libraryCount : 0;
  const description = fresh ? 'New saves from another device' : count
    ? `${count.toLocaleString()} ${count === 1 ? 'item' : 'items'} in library` : undefined;
  return {
    label, icon, fresh, description,
    caption: id === 'recent' && !wide ? 'Devices' : label,
    count: count ? compactCount.format(count).replace('K', 'k') : ''
  };
}

export function clampSidebarWidth(width: number) {
  return Number.isFinite(width)
    ? Math.max(sidebarWidth.min, Math.min(sidebarWidth.max, Math.round(width)))
    : sidebarWidth.default;
}

export type SidebarSize = Pick<SidebarPrefs, 'width' | 'compact'>;

export function trackSidebarResize({ width, compact }: SidebarSize) {
  // Keep the thresholds fixed for the gesture. Switching pairs at the snap would immediately undo it.
  const collapseAt = compact ? 96 : sidebarWidth.min - 60;
  const expandAt = collapseAt + 16;
  let tracking = !compact;
  return (edge: number): SidebarSize => {
    if (edge <= collapseAt) {
      compact = true;
      tracking = false;
    } else if (edge >= expandAt) {
      compact = false;
      // Hold the restored width until the pointer reaches its edge.
      if (edge >= width) tracking = true;
    }
    return { compact, width: tracking ? clampSidebarWidth(edge) : width };
  };
}

export function toggleEntry<T>(list: T[], value: T) {
  return list.includes(value) ? list.filter((entry) => entry !== value) : [...list, value];
}

export function pruneThreadFolds(ids: string[], channels: ReadonlyMap<string, Channel>) {
  const next = ids.filter(id => channels.get(id)?.threads?.length);
  return next.length === ids.length ? ids : next;
}

// A refresh of the same thread must respect a subsequent manual collapse.
export function trackThreadNavigation() {
  let previous: { library: string | null; channelId: string; threadId: string } | undefined;
  return (library: string | null, channel: Channel | undefined, threadId?: string | null) => {
    if (!threadId || !channel?.threads?.some(th => th.id === threadId)) {
      previous = undefined;
      return false;
    }
    if (previous?.library === library && previous.channelId === channel.id && previous.threadId === threadId) return false;
    previous = { library, channelId: channel.id, threadId };
    return true;
  };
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
  const collapsedChannels = Array.isArray(saved.collapsedChannels)
    ? [...new Set(saved.collapsedChannels.filter(id => typeof id === 'string' && id.trim()))]
    : [];
  return {
    order,
    hidden: hidden.length < order.length ? hidden : [],
    favorites,
    collapsedChannels,
    width: clampSidebarWidth(saved.width ?? sidebarWidth.default),
    compact: saved.compact === true,
    showAll: saved.showAll === true
  };
}

// Only fold untouched channels from the original seed batch, never a user's own empty channels.
export function isUnusedStarter(channel: Channel, general?: Channel) {
  return !!general && channel.created_at === general.created_at && channel.slug === channel.name &&
    ['audio', 'dev-inspo', 'misc'].includes(channel.slug) && !channel.item_count &&
    !channel.threads?.length && !channel.category_id;
}

export function remapSidebarFavorites(raw: string | null, remapId: (id: string) => string): string | null {
  if (!raw) return null;
  let saved: Record<string, unknown>;
  try {
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return null;
    saved = parsed as Record<string, unknown>;
  } catch {
    return null;
  }
  if (!Array.isArray(saved.favorites) || !saved.favorites.length) return null;
  let changed = false;
  const next: string[] = [];
  const seen = new Set<string>();
  for (const entry of saved.favorites) {
    if (typeof entry !== 'string') continue;
    let mapped = entry;
    if (entry.startsWith('channel:')) {
      const oldId = entry.slice('channel:'.length);
      const nextId = remapId(oldId);
      if (nextId !== oldId) {
        mapped = `channel:${nextId}`;
        changed = true;
      }
    }
    if (seen.has(mapped)) {
      changed = true;
      continue;
    }
    seen.add(mapped);
    next.push(mapped);
  }
  if (!changed) return null;
  return JSON.stringify({ ...saved, favorites: next });
}
