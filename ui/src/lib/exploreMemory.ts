import { usedTargets, type UsedTarget } from './quickFind.ts';
import type { Attachment, Item } from './types';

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
  fetchMissing: (id: string) => Promise<Item>
) {
  const used = targets(usedTargets(library));
  const opened = recentlyOpened(library);
  const byId = new Map(cached.map((item) => [item.id, item]));
  const ids = new Set([...used, ...opened].map(({ id }) => id));
  await Promise.all([...ids].map(async (id) => {
    if (byId.has(id)) return;
    const item = await fetchMissing(id).catch(() => null);
    if (item?.id === id) byId.set(id, item);
  }));
  const seen = new Set<string>();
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
  return { used: resolve(used, true), opened: resolve(opened, false) };
}

// Tokenize like the hub so a quoted phrase containing "in:" stays intact.
export function withoutChannelScope(query: string): string | null {
  const tokens = query.match(/(?:[^" \t\n]|"[^"]*"?)+/g) ?? [];
  const kept = tokens.filter((token) => !/^(in|channel):.+/i.test(token));
  return kept.length === tokens.length ? null : kept.join(' ');
}
