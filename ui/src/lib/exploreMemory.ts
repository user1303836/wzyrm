import { usageLifetime, usageLimit, usedTargets, type LocalUsage, type UsedTarget } from './quickFind.ts';
import { parseSearchFilters, usageLabels } from './searchFilters.ts';
import type { AssetUsage, Attachment, Item } from './types';

const searchKey = (library: string) => 'wzyrm_recent_searches:' + library;
const openKey = (library: string) => 'wzyrm_recent_opened:' + library;

function read(key: string): unknown[] {
  try {
    const data = JSON.parse(localStorage.getItem(key) ?? '[]');
    if (Array.isArray(data)) return data;
  } catch {}
  return [];
}

function write(key: string, entries: unknown[]) {
  try { localStorage.setItem(key, JSON.stringify(entries)); } catch {}
}

export function recentSearches(library: string | null, scope?: string | null): string[] {
  if (!library) return [];
  const searches = new Map<string, string>();
  for (const entry of read(searchKey(library))) {
    if (typeof entry !== 'string' || !entry.trim() || entry.length > 2048) continue;
    let query = entry.trim();
    if (scope && withoutChannelScope(query) !== null) {
      const prefix = 'in:#' + scope.toLowerCase() + ' ';
      if (!query.toLowerCase().startsWith(prefix)) continue;
      query = query.slice(prefix.length).trim();
    }
    const key = query.toLowerCase();
    if (!searches.has(key)) searches.set(key, query);
    if (searches.size === 10) break;
  }
  return [...searches.values()];
}

export function rememberSearch(library: string | null, query: string) {
  query = query.trim();
  if (!library || !query || query.length > 2048) return;
  const rest = recentSearches(library).filter((q) => q.toLowerCase() !== query.toLowerCase());
  write(searchKey(library), [query, ...rest.slice(0, 9)]);
}

export function clearRecentSearches(library: string | null) {
  if (library) write(searchKey(library), []);
}

export function remapRecentSearches(library: string | null, rewriteQuery: (query: string) => string) {
  if (!library) return;
  const existing = read(searchKey(library));
  if (!existing.length) return;
  let changed = false;
  const next: string[] = [];
  const seen = new Set<string>();
  for (const entry of existing) {
    if (typeof entry !== 'string' || !entry.trim()) continue;
    const mapped = rewriteQuery(entry.trim());
    if (mapped !== entry) changed = true;
    const key = mapped.toLowerCase();
    if (seen.has(key)) {
      changed = true;
      continue;
    }
    seen.add(key);
    next.push(mapped);
  }
  if (changed) write(searchKey(library), next.slice(0, 10));
}

function targets(entries: unknown[]): UsedTarget[] {
  const result = new Map<string, UsedTarget>();
  for (const entry of entries) {
    const { id, attachmentId } = (entry ?? {}) as Partial<UsedTarget>;
    if (typeof id !== 'string' || !id || result.has(id)) continue;
    if (attachmentId != null && typeof attachmentId !== 'string') continue;
    result.set(id, attachmentId ? { id, attachmentId } : { id });
    if (result.size === 8) break;
  }
  return [...result.values()];
}

export function recentlyOpened(library: string | null) {
  return library ? targets(read(openKey(library))) : [];
}

export function rememberOpened(library: string | null, id: string, attachmentId?: string) {
  if (!library || !id || id.startsWith('queued-')) return;
  write(openKey(library), targets([{ id, attachmentId }, ...recentlyOpened(library)]));
}

export type RecallHit = { key: string; item: Item; attachment?: Attachment };
export type FindSelection = UsedTarget & { key?: string };

export function formatUsage(use: AssetUsage, now = Date.now()) {
  const minutes = Math.floor((now - Date.parse(use.used_at)) / 60000);
  const time = minutes < 1 ? 'just now' : minutes < 60 ? minutes + 'm ago'
    : minutes < 1440 ? Math.floor(minutes / 60) + 'h ago' : Math.floor(minutes / 1440) + 'd ago';
  return usageLabels[use.action] + ' ' + time;
}

export function mergeUsage(hub: Item[], local: LocalUsage[], cached: Item[], query = '', now = Date.now()): Item[] {
  const { filters, text } = parseSearchFilters(query, new Date(now), true);
  const types = filters.filter(f => f.kind === 'type').map(f => f.value);
  const channels = filters.filter(f => f.kind === 'in').map(f => f.value);
  const extensions = filters.filter(f => f.kind === 'ext').map(f => f.value);
  const byId = new Map([...cached, ...hub].map(item => [item.id, item]));
  const latest = new Map<string, Item>();
  function add(item: Item, use: AssetUsage) {
    if (item._queued || item.deleted_at || !(Date.parse(use.used_at) >= now - usageLifetime)) return;
    const id = use.attachment_id;
    if (id && !item.attachments?.some(file => file.id === id)) return;
    const key = item.id + ':' + (id ?? '');
    const previous = latest.get(key)?.last_used;
    if (!previous || Date.parse(previous.used_at) < Date.parse(use.used_at)) {
      latest.set(key, { ...item, last_used: use, matched_attachment_ids: id ? [id] : undefined });
    }
  }
  for (const item of hub) if (item.last_used) add(item, item.last_used);
  for (const { id, attachmentId, lastUsed } of local) {
    const item = byId.get(id);
    if (!item || !lastUsed || (channels.length && !channels.includes(item.channel_slug ?? ''))) continue;
    const file = item.attachments?.find(a => a.id === attachmentId);
    if (extensions.length && !extensions.some(ext => file?.filename.normalize('NFC').toLowerCase().endsWith('.' + ext.normalize('NFC')))) continue;
    if (types.length && !types.some(type => file?.kind === type ||
      (type === 'media' && (file?.kind === 'image' || file?.kind === 'video')) ||
      (type === 'link' && item.links?.length) || (type === 'note' && item.body && !item.attachments?.length) ||
      (type === 'tab_dump' && item.metadata?.kind === 'tab_dump'))) continue;
    if (!filters.every(({ kind, value }) => {
      switch (kind) {
        case 'used': return value === 'true' || now - Date.parse(lastUsed.used_at) <= parseInt(value, 10) * 86400000;
        case 'action': return value === lastUsed.action;
        case 'tag': return [...item.tags ?? [], ...file?.tags ?? []].some(tag => tag.name.normalize('NFC').toLowerCase() === value.normalize('NFC').toLowerCase());
        case 'pinned': return item.pinned === /^(true|1|yes)$/.test(value);
        case 'type': case 'ext': case 'in': return true;
        default: return false;
      }
    })) continue;
    const needle = text.trim().normalize('NFC').toLowerCase();
    if (needle && ![item.body, file?.filename, file?.extracted_text].some(s => s?.normalize('NFC').toLowerCase().includes(needle))) continue;
    add(item, { ...lastUsed, attachment_id: attachmentId });
  }
  return [...latest.values()].sort((a, b) => Date.parse(b.last_used!.used_at) - Date.parse(a.last_used!.used_at)).slice(0, usageLimit);
}

export function selectedResult(keys: string[], hits: RecallHit[], choice: FindSelection | null) {
  if (!choice) return 0;
  const exact = keys.indexOf(choice.key ?? choice.id);
  if (exact !== -1) return exact;
  const hit = hits.find((hit) => hit.item.id === choice.id && hit.attachment?.id === choice.attachmentId)
    ?? hits.find((hit) => hit.item.id === choice.id);
  return hit ? keys.indexOf(hit.key) : 0;
}

export async function recallItems(
  library: string | null,
  cached: Item[],
  fetchMissing: (id: string) => Promise<Item>,
  history?: Item[]
) {
  const used = history ? [] : targets(usedTargets(library));
  const opened = recentlyOpened(library);
  const byId = new Map([...(history ?? []), ...cached].map((item) => [item.id, item]));
  const ids = new Set([...used, ...opened].map(({ id }) => id));
  await Promise.all([...ids].map(async (id) => {
    if (byId.has(id)) return;
    const item = await fetchMissing(id).catch(() => null);
    if (item?.id === id) byId.set(id, item);
  }));
  const seen = new Set<string>();
  const recent = history?.slice(0, 8).map(item => {
    const attachment = item.attachments?.find(a => a.id === item.last_used?.attachment_id);
    const key = `used:${item.id}:${attachment?.id ?? ''}`;
    seen.add(key);
    return { key, item, attachment };
  });
  function resolve(entries: UsedTarget[], requireUsedFile: boolean) {
    const hits: RecallHit[] = [];
    for (const { id, attachmentId } of entries) {
      const item = byId.get(id);
      if (!item || item._queued) continue;
      const file = item.attachments?.find((a) => a.id === attachmentId);
      if (requireUsedFile && attachmentId && !file) continue;
      const attachment = file ?? item.attachments?.[0];
      const key = `used:${id}:${attachment?.id ?? ''}`;
      if (seen.has(key)) continue;
      seen.add(key);
      hits.push({ key, item, attachment });
    }
    return hits;
  }
  return { used: recent ?? resolve(used, true), opened: resolve(opened, false) };
}

// Tokenize like the hub so a quoted phrase containing "in:" stays intact.
export function withoutChannelScope(query: string): string | null {
  const tokens = query.match(/(?:[^" \t\n]|"[^"]*"?)+/g) ?? [];
  const kept = tokens.filter((token) => !/^(in|channel):.+/i.test(token));
  return kept.length === tokens.length ? null : kept.join(' ');
}
