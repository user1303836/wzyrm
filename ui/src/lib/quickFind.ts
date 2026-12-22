import { arenaFileTitle } from './arena.ts';
import { pieceLabel, provenance } from './pieces.ts';
import { normalizePageUrl, parseSearchFilters, usageLabels } from './searchFilters.ts';
import { languageLabel } from './highlight.ts';
import { parseMarkdown, type Inline } from './markdown.ts';
import { detectDefaultDevice } from './format.ts';
import { clipboardFiles, isStagedImage } from './stagedFiles.ts';
import { matchedAttachments, taggedItem } from './tags.ts';
import { quoteOffsets, renderedText } from './quoteRange.ts';
import type { AssetUsage, Attachment, Item, LinkEmbed, MatchContext, UsageAction } from './types';
import type { SearchPage } from './api';

export const quickFindPageSize = 40;

export function quickFindJump() {
  let queued = false;
  let request: AbortController | undefined;
  function cancel() {
    queued = false;
    request?.abort();
    request = undefined;
  }
  return {
    cancel,
    queue() { queued = true; },
    take() {
      const ready = queued;
      queued = false;
      return ready;
    },
    start() {
      cancel();
      return request = new AbortController();
    }
  };
}

export function queryOwnsKey(e: KeyboardEvent, mac: boolean, actions = false) {
  if (actions && !e.shiftKey && !e.metaKey && !e.altKey && !e.ctrlKey && (e.key === 'Home' || e.key === 'End')) return false;
  if (e.altKey || (mac && e.ctrlKey)) return true;
  if (['Home', 'End', 'PageUp', 'PageDown'].includes(e.key)) return true;
  return (e.metaKey || e.ctrlKey || e.shiftKey) &&
    (e.key.startsWith('Arrow') || e.key === 'Backspace' || e.key === 'Delete');
}

export async function quickFindResults(
  read: (offset: number, limit: number) => Promise<SearchPage>,
  signal: AbortSignal, wanted: number, previous: Item[] = [], previousTotal?: number
) {
  let results = previous;
  let total = previousTotal;
  let restarted = false;
  const id = (item: Item) => item.similarity?.attachment_id ?? item.id;
  while (true) {
    const offset = results.length;
    const limit = Math.min(200, wanted - offset);
    const page = await read(offset, limit);
    signal.throwIfAborted();
    const incoming = page.results ?? [];
    const ids = new Set(incoming.map(id));
    if (offset && ((total != null && page.total_count != null && total !== page.total_count)
      || results.some(item => ids.has(id(item))))) {
      if (restarted) throw new Error('Search results changed. Try again.');
      restarted = true;
      results = [];
      continue;
    }
    results = [...results, ...incoming];
    total = page.total_count;
    const more = page.has_more ?? page.has_older ?? (total != null ? results.length < total : incoming.length === limit);
    if (more && !incoming.length) throw new Error('Could not load more results.');
    if (!more || results.length >= wanted) {
      return { results, total: total ?? (more ? undefined : results.length), more, indexing: !!page.indexing };
    }
  }
}

export function clipboardSearch(data: DataTransfer | null, empty: boolean) {
  if (!data) return null;
  const file = clipboardFiles(data).find(isStagedImage);
  if (file) return { kind: 'image' as const, file };
  if (!empty) return null;
  const url = data.getData('text/plain').trim() || data.getData('text/uri-list').trim();
  return normalizePageUrl(url) ? { kind: 'url' as const, url } : null;
}

export interface UsedTarget {
  id: string;
  attachmentId?: string;
}

export type LocalUsage = UsedTarget & { lastUsed?: AssetUsage; pending?: boolean };
const historyKey = (libraryId: string) => `wzyrm_quick_find_used:${libraryId}`;
export const usageLimit = 500;
export const usageLifetime = 90 * 86400000;

export function usageHistory(libraryId: string | null): LocalUsage[] {
  if (!libraryId) return [];
  try {
    const parsed = JSON.parse(localStorage.getItem(historyKey(libraryId)) ?? '[]');
    if (Array.isArray(parsed)) {
      const cutoff = Date.now() - usageLifetime;
      return parsed.filter(entry => {
        if (!entry?.id || typeof entry.id !== 'string' || entry.id.startsWith('queued-')) return false;
        if (entry.attachmentId != null && typeof entry.attachmentId !== 'string') return false;
        const use = entry.lastUsed;
        return !use || (typeof use.action === 'string' && Object.hasOwn(usageLabels, use.action) &&
          typeof use.used_at === 'string' && Date.parse(use.used_at) >= cutoff && typeof use.source_device === 'string');
      }).slice(0, usageLimit);
    }
  } catch {}
  return [];
}

export function usedTargets(libraryId: string | null): UsedTarget[] {
  const preview = new Map<string, UsedTarget>();
  for (const { id, attachmentId } of usageHistory(libraryId)) {
    if (!preview.has(id)) preview.set(id, attachmentId ? { id, attachmentId } : { id });
    if (preview.size === 8) break;
  }
  return [...preview.values()];
}

export function saveUsageHistory(libraryId: string, entries: LocalUsage[]) {
  try {
    localStorage.setItem(historyKey(libraryId), JSON.stringify(entries.slice(0, usageLimit)));
    return true;
  } catch { return false; }
}

export function rememberUse(libraryId: string | null, id: string, attachmentId?: string, action: UsageAction = 'copy') {
  return rememberUses(libraryId, [{ id, attachmentId }], action);
}

export function rememberUses(libraryId: string | null, targets: UsedTarget[], action: UsageAction) {
  if (!libraryId) return;
  const lastUsed = { action, used_at: new Date().toISOString(), source_device: detectDefaultDevice() };
  const entries = targets.filter(({ id }) => id && !id.startsWith('queued-'))
    .map(({ id, attachmentId }) => ({ id, attachmentId, lastUsed, pending: true }));
  if (!entries.length) return;
  return { entries, saved: saveUsageHistory(libraryId, [...entries, ...usageHistory(libraryId)]) };
}

function words(value: string) {
  return value.normalize('NFD').replace(/\p{M}/gu, '').replace(/[^\p{L}\p{N}]+/gu, ' ').trim();
}

function freeWords(text: string) {
  return (text.toLowerCase().match(/"[^"]+"|\S+/g) ?? [])
    .map((term) => term.replace(/^"|"$/g, '').replace(/\*$/, ''))
    .filter(Boolean);
}

export function searchTerms(query: string) {
  return freeWords(parseSearchFilters(query, undefined, true).text);
}

// The search API ranks whole items. Resolve the matching file before rendering any actions.
export function matchingAttachments(item: Item, query: string): Attachment[] {
  if (item.last_used) return item.attachments?.filter(file => file.id === item.last_used?.attachment_id) ?? [];
  let attachments = matchedAttachments(item);
  if (!attachments.length || (!query && !item.similarity?.attachment_id && !item.match_context?.attachment_id)) return attachments;
  const { filters, text } = parseSearchFilters(query, undefined, true);
  const tags: string[] = [], kinds: string[] = [], extensions: string[] = [];
  let url = false;
  for (const { kind, value } of filters) {
    if (kind === 'tag') tags.push(value);
    else if (kind === 'type') kinds.push(value);
    else if (kind === 'ext') extensions.push(value);
    else if (kind === 'url') url = true;
  }
  if (url && !kinds.length && !extensions.length && !item.matched_attachment_ids?.length) return [];
  const matchesKind = (file: Attachment) => kinds.includes(file.kind) ||
    (kinds.includes('media') && ['image', 'video'].includes(file.kind));
  const matchesExtension = (file: Attachment) => extensions.some(ext => file.filename.toLowerCase().endsWith(`.${ext}`));
  if (tags.length && !item.matched_attachment_ids?.length && (item.tags || attachments.some(a => a.tags))) {
    const match = taggedItem(item, tags);
    if (!match) return [];
    attachments = matchedAttachments(match);
  }
  // A sibling file can supply the full-text hit for a matching post.
  if (kinds.length && !kinds.some(kind => ['link', 'note', 'tab_dump'].includes(kind))) {
    attachments = attachments.filter(matchesKind);
  }
  if (extensions.length) attachments = attachments.filter(matchesExtension);
  if (attachments.length <= 1) return attachments;
  const filename = text.trim().replace(/^"|"$/g, '').toLowerCase();
  if (filename && !item.similarity) {
    const exact = attachments.filter(file => file.filename.toLowerCase() === filename);
    if (exact.length) return exact;
  }
  const direct = item.similarity?.attachment_id ?? item.match_context?.attachment_id;
  const source = direct && attachments.find(a => a.id === direct);
  if (source && !(tags.length && item.match_context?.source === 'tag')) return [source];
  if (!query.trim()) return attachments;
  const terms = freeWords(text);
  const normalized = terms.map(words);
  const best: Attachment[] = [];
  let high = -1;
  for (const attachment of attachments) {
    const name = attachment.filename.toLowerCase();
    const extracted = terms.length ? attachment.extracted_text?.toLowerCase() : '';
    const plain = words(name);
    let score = 0;
    if (matchesExtension(attachment)) score += 100;
    if (matchesKind(attachment)) score += 50;
    for (let i = 0; i < terms.length; i++) {
      const term = terms[i];
      if (name === term) score += 30;
      else if (name.includes(term)) score += 10;
      else if (normalized[i] && plain.includes(normalized[i])) score += 9;
      else if (extracted?.includes(term)) score += 5;
      else if (attachment.tags?.some(tag => tag.name.toLowerCase().includes(term))) score += 4;
    }
    if (score > high) {
      high = score;
      best.length = 0;
    }
    if (score === high) best.push(attachment);
  }
  return best;
}

export function matchedLink(item: Item): (Partial<LinkEmbed> & Pick<LinkEmbed, 'url' | 'domain'>) | undefined {
  const match = item.match_context;
  if (match?.url && normalizePageUrl(match.url)) {
    return { url: match.url, domain: new URL(match.url).hostname.replace(/^www\./, '') };
  }
  return item.links?.find(link => link.id === match?.link_id) ?? item.links?.[0];
}

function noteTitle(body: string) {
  function label(nodes: Inline[]): string {
    return nodes.map(node => {
      if (node.kind === 'spoiler') return 'Spoiler';
      if ('children' in node) return label(node.children);
      return (node.kind === 'tag' || node.kind === 'channel' ? '#' : '') + node.value;
    }).join('');
  }
  const first = body.trimStart().split('\n', 1)[0].trimEnd();
  let block = parseMarkdown(first)[0];
  while (block?.kind === 'quote') block = block.blocks[0];
  if (block?.kind === 'fence') {
    const language = languageLabel(block.language);
    return language ? language + ' code' : 'Code';
  }
  if (!block || block.kind === 'rule') return first;
  return label(block.kind === 'list' ? block.items[0].children : block.children).replace(/\s+/g, ' ');
}

const titles = new WeakMap<Item, { body: string; title: string }>();

function cachedNoteTitle(item: Item) {
  const cached = titles.get(item);
  if (cached?.body === item.body) return cached.title;
  const title = noteTitle(item.body);
  titles.set(item, { body: item.body, title });
  return title;
}

export function itemTitle(item: Item, attachment?: Attachment): string {
  if (attachment) return arenaFileTitle(item, attachment) || attachment.filename;
  const link = matchedLink(item);
  if (item.match_context?.url && link) return link.url;
  const piece = provenance(item);
  if (piece) return pieceLabel(piece);
  return link?.title || (item.body && cachedNoteTitle(item)) ||
    link?.url || (item.metadata?.kind === 'tab_dump' ? 'Tab dump' : 'Untitled item');
}

export function splitByDevice(items: Item[], device: string) {
  const local = device.trim().toLowerCase();
  const other: Item[] = [];
  const recent: Item[] = [];
  for (const item of items) {
    const source = item.source_device?.trim().toLowerCase();
    if (source && source !== local && other.length < 4) other.push(item);
    else recent.push(item);
  }
  return { other, recent };
}

export function resultSwatches(files: Attachment[], limit = 10): string[] {
  const counts = new Map<string, number>();
  const seen = new Set<string>();
  for (const file of files) {
    const palette = file.metadata?.dominant_colors;
    if (file.kind !== 'image' || seen.has(file.id) || !Array.isArray(palette)) continue;
    seen.add(file.id);
    palette.forEach((value, index) => {
      if (typeof value !== 'string' || !/^#[\da-f]{6}$/i.test(value)) return;
      const hex = value.toLowerCase();
      counts.set(hex, (counts.get(hex) ?? 0) + 1 / (1 + index));
    });
  }
  const top: string[] = [];
  const channel = (hex: string, i: number) => parseInt(hex.slice(i, i + 2), 16);
  for (const [hex] of [...counts].sort((a, b) => b[1] - a[1])) {
    if (top.some(prev => [1, 3, 5].every(i => Math.abs(channel(prev, i) - channel(hex, i)) < 28))) continue;
    top.push(hex);
    if (top.length === limit) break;
  }
  return top;
}

export function matchParts(match: MatchContext) {
  const chars = Array.from(match.snippet);
  const parts: string[] = [];
  let offset = 0;
  for (const { start, end } of match.highlights) {
    parts.push(chars.slice(offset, start).join(''), chars.slice(start, end).join(''));
    offset = end;
  }
  parts.push(chars.slice(offset).join(''));
  return parts;
}

export function youtubeAt(item: Item, match: MatchContext) {
  if (match.timestamp_ms == null || match.source !== 'transcript') return;
  const link = item.links?.find(l => l.id === match.link_id);
  for (const raw of [link?.canonical_url, link?.url]) {
    if (!raw || !URL.canParse(raw)) continue;
    const url = new URL(raw);
    if (!/^https?:$/.test(url.protocol) || !/^(?:youtu\.be|(?:[\w-]+\.)*youtube\.com)$/.test(url.hostname)) continue;
    url.searchParams.set('t', String(Math.floor(match.timestamp_ms / 1000)));
    return url.toString();
  }
}

// Highlight the rendered text, including passages split across Markdown elements.
export function highlightPassage(root: HTMLElement, match: MatchContext, scroller: HTMLElement | undefined, name: string) {
  const parts = matchParts(match);
  parts[0] = parts[0].replace(/^…/, '');
  parts[parts.length - 1] = parts.at(-1)!.replace(/…$/, '');
  const { text, range: makeRange } = renderedText(root);
  const excerpt = quoteOffsets(text, parts.join('')) ?? quoteOffsets(text, parts.slice(1, -1).join(''));
  const ranges: Range[] = [];
  let offset = excerpt?.start ?? 0;
  for (let i = 1; i < parts.length; i += 2) {
    const word = parts[i];
    const relative = quoteOffsets(text.slice(offset, excerpt?.end), word);
    if (!relative) continue;
    const range = makeRange(offset + relative.start, offset + relative.end);
    if (range) ranges.push(range);
    offset += relative.end;
  }
  if (!ranges.length) return;
  const range = ranges[0];
  if (CSS.highlights && typeof Highlight !== 'undefined') {
    CSS.highlights.set(name, new Highlight(...ranges));
  } else {
    const selection = window.getSelection();
    selection?.removeAllRanges();
    selection?.addRange(range);
  }
  const code = range.startContainer.parentElement?.closest('pre');
  if (code && code.scrollWidth > code.clientWidth) {
    const bounds = range.getBoundingClientRect();
    const viewport = code.getBoundingClientRect();
    if (bounds.left < viewport.left || bounds.right > viewport.right) {
      code.scrollLeft += bounds.left - viewport.left - Math.max(0, (viewport.width - bounds.width) / 2);
    }
  }
  if (scroller) {
    const bounds = range.getBoundingClientRect();
    const viewport = scroller.getBoundingClientRect();
    if (bounds.top < viewport.top || bounds.bottom > viewport.bottom) {
      scroller.scrollTop += bounds.top - viewport.top - (viewport.height - bounds.height) / 2;
    }
  }
  return () => {
    CSS.highlights?.delete(name);
    const selection = window.getSelection();
    if (selection?.rangeCount && selection.getRangeAt(0) === range) selection.removeAllRanges();
  };
}
