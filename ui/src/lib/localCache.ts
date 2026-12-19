import type { Category, Channel, Item, SavedView, Tag } from './types';

export interface LocalSnapshot {
  categories: Category[];
  channels: Channel[];
  tags: Tag[];
  savedViews: SavedView[];
  channelId: string;
  items: Item[];
}

const maxLength = 256 * 1024;
const maxItems = 40;
const cacheKey = (hub: string, library: string) =>
  'wzyrm_start_v1:' + JSON.stringify([hub.replace(/\/+$/, ''), library]);

function valid(snapshot: LocalSnapshot) {
  const { categories, channels, savedViews, tags, channelId, items } = snapshot;
  function rows(value: unknown, max: number, ...keys: string[]) {
    return Array.isArray(value) && value.length <= max && value.every(row =>
      row && typeof row.id === 'string' && row.id && keys.every(key => typeof row[key] === 'string')) &&
      new Set(value.map(row => row.id)).size === value.length;
  }
  return rows(categories, 128, 'name') && rows(tags, 256, 'name') && rows(savedViews, 128, 'name', 'query') &&
    rows(channels, 256, 'name', 'slug') && channels.some(c => c.id === channelId) &&
    channels.every(c => (c.default_view === 'stream' || c.default_view === 'grid' || c.default_view === 'semantic') &&
      (c.threads == null || rows(c.threads, 40, 'title'))) &&
    rows(items, maxItems, 'body', 'created_at') && items.every(item => item.channel_id === channelId && !item._queued &&
      Number.isFinite(Date.parse(item.created_at)) && Number.isFinite(item.seq) &&
      (item.tags == null || rows(item.tags, 256, 'name')) &&
      (item.links == null || rows(item.links, 256, 'url', 'domain')) &&
      (item.attachments == null || (rows(item.attachments, 256, 'filename', 'kind', 'content_url', 'mime_type') &&
        item.attachments.every(file => file.tags == null || rows(file.tags, 256, 'name')))));
}

export function loadLocalCache(hub: string, library: string | null): LocalSnapshot | null {
  if (!hub || !library) return null;
  const key = cacheKey(hub, library);
  try {
    const raw = localStorage.getItem(key);
    if (!raw) return null;
    if (raw.length <= maxLength) {
      const entry = JSON.parse(raw);
      if (entry.scope === key && valid(entry)) return entry;
    }
  } catch {}
  clearLocalCache(hub, library);
  return null;
}

export function clearLocalCache(hub: string, library: string | null) {
  if (!library) return;
  try { localStorage.removeItem(cacheKey(hub, library)); } catch {}
}

export function saveLocalCache(hub: string, library: string | null, data: LocalSnapshot) {
  if (!hub || !library) return;
  const key = cacheKey(hub, library);
  try {
    const channels = data.channels.slice(0, 256);
    const active = data.channels.find(c => c.id === data.channelId);
    if (!active) return;
    if (!channels.includes(active)) channels[channels.length - 1] = active;
    const snapshot = {
      scope: key, channelId: active.id,
      channels: channels.map(c => ({ ...c, threads: c.threads?.slice(0, 40) })),
      categories: data.categories.slice(0, 128), tags: data.tags.slice(0, 256),
      savedViews: data.savedViews.slice(0, 128), items: [] as Item[]
    };
    let remaining = maxLength - JSON.stringify(snapshot).length;
    for (const row of data.items) {
      if (snapshot.items.length === maxItems || remaining <= 0) break;
      if (row._queued || row.channel_id !== active.id || row.body.length > remaining) continue;
      // Leave the complete body intact for copy and edit. Heavy derivatives live in IndexedDB.
      const item = {
        ...row, refs: undefined, match_context: undefined,
        attachments: row.attachments?.map(a => ({ ...a, waveform: undefined, extracted_text: undefined, metadata: undefined })),
        links: row.links?.map(l => ({ ...l, article_text: undefined, article_markdown: undefined, media: undefined }))
      };
      const length = JSON.stringify(item).length + 1;
      if (length > remaining) continue;
      remaining -= length;
      snapshot.items.push(item);
    }
    if (remaining < 0 || !valid(snapshot)) return clearLocalCache(hub, library);
    localStorage.setItem(key, JSON.stringify(snapshot));
  } catch {
    clearLocalCache(hub, library);
  }
}
