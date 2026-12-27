import { arenaFileTitle } from './arena.ts';
import { pieceLabel, provenance } from './pieces.ts';
import { normalizePageUrl, parseSearchFilters, usageLabels } from './searchFilters.ts';
import { languageLabel } from './highlight.ts';
import { parseMarkdown, type Inline } from './markdown.ts';
import { detectDefaultDevice } from './format.ts';
import { clipboardFiles, isStagedImage } from './stagedFiles.ts';
import { matchedAttachments, taggedItem } from './tags.ts';
import { allQuoteOffsets, quoteOffsets, renderedText } from './quoteRange.ts';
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

function foldSearchText(value: string) {
  return value.normalize('NFC').toLowerCase();
}

function words(value: string) {
  return value.normalize('NFD').replace(/\p{M}/gu, '').replace(/[^\p{L}\p{N}]+/gu, ' ').trim();
}

function freeWords(text: string) {
  return (foldSearchText(text).match(/"[^"]+"|\S+/g) ?? [])
    .map((term) => term.replace(/^"|"$/g, '').replace(/\*$/, ''))
    .filter(Boolean);
}

export function searchTerms(query: string) {
  return freeWords(parseSearchFilters(query, undefined, true).text);
}

const canonicalSegment = /[\u1100-\u1112][\u1161-\u1175][\u11A8-\u11C2]?\p{M}*|\P{M}\p{M}*|\p{M}+/gu;

export function highlightTitleParts(title: string, terms: readonly string[]): string[] {
  if (!title || !terms.length) return [title];
  const escaped = terms
    .map((word) => foldSearchText(word))
    .filter((word) => word.length >= 2)
    .map((word) => word.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'));
  if (!escaped.length) return [title];
  let norm = '';
  const starts: number[] = [];
  const ends: number[] = [];
  for (const match of title.matchAll(canonicalSegment)) {
    const seg = match[0];
    const start = match.index;
    const end = start + seg.length;
    const folded = foldSearchText(seg);
    norm += folded;
    for (let i = 0; i < folded.length; i++) {
      starts.push(start);
      ends.push(end);
    }
  }
  const re = new RegExp(escaped.join('|'), 'g');
  const parts: string[] = [];
  let cursor = 0;
  for (const match of norm.matchAll(re)) {
    const m = match[0];
    if (!m.length) continue;
    const origStart = starts[match.index];
    const origEnd = ends[match.index + m.length - 1];
    if (origStart == null || origEnd == null || origStart < cursor || origEnd <= origStart) continue;
    parts.push(title.slice(cursor, origStart), title.slice(origStart, origEnd));
    cursor = origEnd;
  }
  if (!parts.length) return [title];
  parts.push(title.slice(cursor));
  return parts;
}

export interface QuickFindTarget {
  child_id?: string;
  attachment_id?: string;
  link_id?: string;
  source?: MatchContext['source'];
  field?: string;
  version?: string;
  timestamp_ms?: number;
}

export type BoundMatchContext = MatchContext & {
  field?: string;
  version?: string;
  aggregate?: boolean;
};

export interface ResolvedQuickFindEvidence {
  attachment?: Attachment;
  link?: Partial<LinkEmbed> & Pick<LinkEmbed, 'url' | 'domain'>;
  match?: BoundMatchContext;
  target: QuickFindTarget;
  aggregate: boolean;
}

function fingerprintText(value: string): string {
  let h1 = 0x811c9dc5;
  let h2 = 0x9e3779b1;
  for (let i = 0; i < value.length; i++) {
    const c = value.charCodeAt(i);
    h1 = Math.imul(h1 ^ c, 0x01000193) >>> 0;
    h2 = Math.imul(h2 ^ (c + i), 0x85ebca6b) >>> 0;
  }
  return h1.toString(16).padStart(8, '0') + h2.toString(16).padStart(8, '0');
}

export function isAggregatePostMatch(match?: MatchContext): boolean {
  return Boolean(match && !match.attachment_id && !match.link_id &&
    (match.label === 'Matched across post' || (match as BoundMatchContext).aggregate));
}

export function evidenceFieldVersion(
  item: Item,
  match?: MatchContext,
  attachment?: Attachment,
  link?: Partial<LinkEmbed>
): string {
  const att = attachment ?? (match?.attachment_id ? item.attachments?.find(a => a.id === match.attachment_id) : undefined);
  if (att) {
    switch (match?.source) {
      case 'filename':
        return `att:${att.id}:filename:${fingerprintText(att.filename ?? '')}`;
      case 'ocr':
        return `att:${att.id}:ocr:${fingerprintText(att.extracted_text ?? '')}`;
      case 'transcript':
        return `att:${att.id}:transcript:${fingerprintText(att.extracted_text ?? '')}:${match.timestamp_ms ?? ''}`;
      case 'tag':
        return `att:${att.id}:tag:${fingerprintText((att.tags ?? []).map(t => t.name).sort().join(','))}`;
      default:
        return `att:${att.id}:file:${att.blob_hash ?? ''}:${fingerprintText(att.filename ?? '')}`;
    }
  }
  const resolvedLink = link ?? (match?.link_id ? item.links?.find(l => l.id === match.link_id) : undefined);
  if (resolvedLink && (match?.link_id || resolvedLink.id)) {
    const linkKey = resolvedLink.id ?? match?.link_id ?? '';
    switch (match?.source) {
      case 'article':
        return `link:${linkKey}:article:${fingerprintText(resolvedLink.article_text ?? '')}:${fingerprintText(resolvedLink.article_markdown ?? '')}`;
      case 'title':
        return `link:${linkKey}:title:${fingerprintText(resolvedLink.title ?? '')}`;
      case 'link':
        return `link:${linkKey}:link:${fingerprintText(resolvedLink.url ?? '')}:${fingerprintText(resolvedLink.canonical_url ?? '')}:${fingerprintText(resolvedLink.description ?? '')}`;
      default:
        return `link:${linkKey}:${fingerprintText(resolvedLink.url ?? '')}`;
    }
  }
  if (match?.source === 'body' && !isAggregatePostMatch(match)) {
    return `item:${item.id}:body:${fingerprintText(item.body ?? '')}`;
  }
  return `item:${item.id}:seq:${item.seq ?? 0}:${item.updated_at ?? ''}`;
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
  const hasFileFilters = Boolean(kinds.some(kind => !['link', 'note', 'tab_dump'].includes(kind)) || extensions.length || item.matched_attachment_ids?.length);
  const filename = foldSearchText(text.trim().replace(/^"|"$/g, ''));
  if (!hasFileFilters && !tags.length && !item.similarity?.attachment_id) {
    if (isAggregatePostMatch(item.match_context)) return [];
    if (item.match_context?.link_id && !item.match_context.attachment_id && ['article', 'title', 'link'].includes(item.match_context.source)) {
      const exact = filename ? attachments.filter(file => foldSearchText(file.filename) === filename) : [];
      if (!exact.length) return [];
    }
  }
  const matchesKind = (file: Attachment) => kinds.includes(file.kind) ||
    (kinds.includes('media') && ['image', 'video'].includes(file.kind));
  const matchesExtension = (file: Attachment) => extensions.some(ext => foldSearchText(file.filename).endsWith(`.${foldSearchText(ext)}`));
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
  if (filename && !item.similarity) {
    const exact = attachments.filter(file => foldSearchText(file.filename) === filename);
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
    const name = foldSearchText(attachment.filename);
    const extracted = terms.length && attachment.extracted_text ? foldSearchText(attachment.extracted_text) : '';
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
      else if (attachment.tags?.some(tag => foldSearchText(tag.name).includes(term))) score += 4;
    }
    if (score > high) {
      high = score;
      best.length = 0;
    }
    if (score === high) best.push(attachment);
  }
  return best;
}

export function resolveQuickFindEvidence(
  item: Item,
  query: string,
  explicitAttachmentId?: string
): ResolvedQuickFindEvidence {
  const { filters, text } = parseSearchFilters(query, undefined, true);
  const hasFileFilters = Boolean(
    filters.some(f => (f.kind === 'type' && !['link', 'note', 'tab_dump'].includes(f.value)) || f.kind === 'ext') ||
    item.matched_attachment_ids?.length
  );
  const rawMatch = item.match_context;
  const aggregate = isAggregatePostMatch(rawMatch) && !explicitAttachmentId && !hasFileFilters;
  const candidates = query ? matchingAttachments(item, query) : matchedAttachments(item);
  const attachment = explicitAttachmentId
    ? candidates.find(file => file.id === explicitAttachmentId) ?? item.attachments?.find(file => file.id === explicitAttachmentId)
    : aggregate ? undefined : candidates[0];

  const cleanFilename = foldSearchText(text.trim().replace(/^"|"$/g, ''));
  let match: BoundMatchContext | undefined;

  if (attachment) {
    if (rawMatch?.attachment_id === attachment.id) {
      match = {
        ...rawMatch,
        field: rawMatch.source,
        version: evidenceFieldVersion(item, rawMatch, attachment)
      };
    } else if (cleanFilename && foldSearchText(attachment.filename) === cleanFilename) {
      const synthesized: MatchContext = {
        source: 'filename',
        label: 'Filename',
        snippet: attachment.filename,
        highlights: [{ start: 0, end: Array.from(attachment.filename).length }],
        attachment_id: attachment.id
      };
      match = {
        ...synthesized,
        field: 'filename',
        version: evidenceFieldVersion(item, synthesized, attachment)
      };
    } else if (rawMatch?.source === 'body' && !rawMatch.attachment_id && !rawMatch.link_id && !isAggregatePostMatch(rawMatch)) {
      // The result describes a note while the preview and Inspector target a file on it.
      match = { ...rawMatch, field: 'body', version: evidenceFieldVersion(item, rawMatch) };
    }
  } else if (aggregate && rawMatch) {
    const postMatch: MatchContext = {
      source: 'body',
      label: 'Matched across post',
      snippet: rawMatch.snippet ?? '',
      highlights: rawMatch.highlights ?? []
    };
    match = {
      ...postMatch,
      aggregate: true,
      field: 'post',
      version: evidenceFieldVersion(item, postMatch)
    };
  } else if (rawMatch && !rawMatch.attachment_id) {
    const linked = rawMatch.link_id ? item.links?.find(l => l.id === rawMatch.link_id) : undefined;
    if (!rawMatch.link_id || linked) {
      match = {
        ...rawMatch,
        field: rawMatch.source,
        version: evidenceFieldVersion(item, rawMatch, undefined, linked)
      };
    }
  }

  const link = attachment ? undefined : matchedLink(item);
  const target: QuickFindTarget = {
    child_id: attachment?.id ?? match?.link_id,
    attachment_id: attachment?.id ?? match?.attachment_id,
    link_id: attachment ? (match?.source === 'transcript' ? match.link_id : undefined) : match?.link_id,
    source: match?.source,
    field: match?.field ?? (attachment ? 'file' : match?.source ?? 'post'),
    version: attachment && !match?.attachment_id ? evidenceFieldVersion(item, undefined, attachment)
      : match?.version ?? evidenceFieldVersion(item, match, attachment, link),
    timestamp_ms: match?.timestamp_ms
  };
  return { attachment, link, match, target, aggregate };
}

export function verifyQuickFindTarget(item: Item, target?: QuickFindTarget, match?: MatchContext): boolean {
  const attId = target?.attachment_id ?? match?.attachment_id;
  if (attId) {
    const att = item.attachments?.find(a => a.id === attId);
    if (!att) return false;
    if (match?.source === 'body' && !match.attachment_id && !verifyQuickFindTarget(item, undefined, match)) return false;
    if (target?.attachment_id && match?.attachment_id && target.attachment_id !== match.attachment_id) return false;
    const expectedVersion = target?.version ?? (match as BoundMatchContext | undefined)?.version;
    if (expectedVersion) {
      const basis: MatchContext | undefined = match ?? (target?.source
        ? { source: target.source, label: '', snippet: '', highlights: [], attachment_id: att.id, timestamp_ms: target.timestamp_ms }
        : undefined);
      if (evidenceFieldVersion(item, basis, att) !== expectedVersion) return false;
    }
    return true;
  }
  const linkId = target?.link_id ?? match?.link_id;
  if (linkId) {
    const link = item.links?.find(l => l.id === linkId);
    if (!link) return false;
    if (target?.link_id && match?.link_id && target.link_id !== match.link_id) return false;
    const expectedVersion = target?.version ?? (match as BoundMatchContext | undefined)?.version;
    if (expectedVersion) {
      const basis: MatchContext | undefined = match ?? (target?.source
        ? { source: target.source, label: '', snippet: '', highlights: [], link_id: link.id }
        : undefined);
      if (evidenceFieldVersion(item, basis, undefined, link) !== expectedVersion) return false;
    }
    return true;
  }
  const expectedVersion = target?.version ?? (match as BoundMatchContext | undefined)?.version;
  if (expectedVersion && (target?.source === 'body' || match?.source === 'body') && !isAggregatePostMatch(match)) {
    const basis: MatchContext = match ?? { source: 'body', label: '', snippet: '', highlights: [] };
    if (evidenceFieldVersion(item, basis) !== expectedVersion) return false;
  }
  return true;
}

export function localAudioSeekTarget(item: Item, match?: MatchContext): { attachment: Attachment; seconds?: number } | null {
  if (!match?.attachment_id) return null;
  const att = item.attachments?.find(a => a.id === match.attachment_id);
  if (!att || att.kind !== 'audio') return null;
  if (
    match.source === 'transcript' &&
    typeof match.timestamp_ms === 'number' &&
    Number.isFinite(match.timestamp_ms) &&
    match.timestamp_ms >= 0 &&
    (att.duration_ms == null || match.timestamp_ms <= att.duration_ms)
  ) {
    return { attachment: att, seconds: match.timestamp_ms / 1000 };
  }
  return { attachment: att };
}

export function hasNestedQuickFindPanel(
  root: Element | null | undefined,
  target: EventTarget | null,
  flags: { sharing?: boolean; aroundAnchor?: unknown; doc?: ParentNode | null } = {}
): boolean {
  if (flags.sharing || flags.aroundAnchor) return true;
  const doc = flags.doc ?? (typeof document !== 'undefined' ? document : null);
  if (doc?.querySelector('[data-wzyrm-context-menu], dialog[open], [data-qf-nested-panel]')) return true;
  if (target && typeof (target as Element).closest === 'function') {
    const el = target as Element;
    if (el.closest('[data-qf-nested-panel]')) return true;
    const dialog = el.closest('[role="dialog"], [aria-modal="true"]');
    if (dialog && root && dialog !== root) return true;
  }
  if (doc && root) {
    for (const dialog of doc.querySelectorAll('[role="dialog"], [aria-modal="true"]')) {
      if (dialog === root) continue;
      if (typeof root.contains === 'function' && root.contains(dialog)) return true;
      if (typeof root.compareDocumentPosition === 'function' && (root.compareDocumentPosition(dialog) & 4)) return true;
    }
  }
  return false;
}

export function matchedLink(item: Item): (Partial<LinkEmbed> & Pick<LinkEmbed, 'url' | 'domain'>) | undefined {
  const match = item.match_context;
  if (match?.url && normalizePageUrl(match.url)) {
    return { url: match.url, domain: new URL(match.url).hostname.replace(/^www\./, '') };
  }
  return item.links?.find(link => link.id === match?.link_id) ?? item.links?.[0];
}

function noteTitle(body: string, rendered = false) {
  function label(nodes: Inline[]): string {
    return nodes.map(node => {
      if (rendered && node.kind === 'tag') return node.value;
      if (node.kind === 'spoiler') return 'Spoiler';
      if (node.kind === 'break') return ' ';
      if (node.kind === 'footnoteRef') return `[${node.label}]`;
      if (node.kind === 'omission') return '';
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
  if (!block || block.kind === 'rule' || block.kind === 'omission') return first;
  if (block.kind === 'math') return block.value.replace(/\s+/g, ' ');
  if (block.kind === 'table') return block.header.map(cell => label(cell)).join(' ').replace(/\s+/g, ' ');
  if (block.kind === 'callout') {
    if (block.title) return block.title;
    const inner = block.blocks[0];
    return inner && 'children' in inner ? label(inner.children).replace(/\s+/g, ' ') : first;
  }
  if (block.kind === 'details') return label(block.summary).replace(/\s+/g, ' ');
  if (block.kind === 'deflist') return label(block.items[0]?.term ?? []).replace(/\s+/g, ' ');
  if (block.kind === 'footnotes') return first;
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
  if (match.attachment_id) {
    const att = item.attachments?.find(a => a.id === match.attachment_id);
    if (att?.kind === 'audio' && att.metadata?.source_platform !== 'youtube' && att.metadata?.source_link_id !== match.link_id) {
      return;
    }
  }
  const link = item.links?.find(l => l.id === match.link_id);
  for (const raw of [link?.canonical_url, link?.url]) {
    if (!raw || !URL.canParse(raw)) continue;
    const url = new URL(raw);
    if (!/^https?:$/.test(url.protocol) || !/^(?:youtu\.be|(?:[\w-]+\.)*youtube\.com)$/.test(url.hostname)) continue;
    url.searchParams.set('t', String(Math.floor(match.timestamp_ms / 1000)));
    return url.toString();
  }
}

export type PassageVerification =
  | { status: 'verified'; excerpt: { start: number; end: number }; ranges: { start: number; end: number }[] }
  | { status: 'missing' | 'ambiguous' };

export function verifyPassageInText(text: string, match: MatchContext): PassageVerification {
  const parts = matchParts(match);
  if (parts.length < 3) return { status: 'missing' };
  parts[0] = parts[0].replace(/^…/, '');
  parts[parts.length - 1] = parts.at(-1)!.replace(/…$/, '');
  const fullSnippet = parts.join('').trim();
  const spanSnippet = parts.slice(1, -1).join('').trim();
  if (!fullSnippet || !spanSnippet) return { status: 'missing' };

  let candidates = allQuoteOffsets(text, fullSnippet, { wordBoundary: true, maxMatches: 2 });
  if (!candidates.length && (fullSnippet.includes('\n') || match.source === 'body')) {
    const leftTail = parts[0].split('\n').at(-1) ?? '';
    const rightHead = parts.at(-1)!.split('\n')[0] ?? '';
    const sameLine = (leftTail + spanSnippet + rightHead).trim();
    if (sameLine && sameLine !== fullSnippet && (leftTail.trim() || rightHead.trim() || fullSnippet === spanSnippet)) {
      candidates = allQuoteOffsets(text, sameLine, { wordBoundary: true, maxMatches: 2 });
    }
    if (!candidates.length && match.source === 'body' && !isAggregatePostMatch(match)) {
      const rendered = noteTitle(sameLine, true);
      if (rendered !== sameLine && rendered.includes(spanSnippet)) {
        candidates = allQuoteOffsets(text, rendered, { wordBoundary: true, maxMatches: 2 });
      }
    }
  }
  if (candidates.length > 1) return { status: 'ambiguous' };
  if (candidates.length !== 1) return { status: 'missing' };

  const excerpt = candidates[0];
  const ranges: { start: number; end: number }[] = [];
  let offset = excerpt.start;
  for (let i = 1; i < parts.length; i += 2) {
    const word = parts[i];
    if (!word.trim()) continue;
    const relative = quoteOffsets(text.slice(offset, excerpt.end), word, 0, { wordBoundary: true });
    if (!relative) return { status: 'missing' };
    ranges.push({ start: offset + relative.start, end: offset + relative.end });
    offset += relative.end;
  }
  return ranges.length ? { status: 'verified', excerpt, ranges } : { status: 'missing' };
}

function openAncestorDetails(node: Node | null | undefined) {
  let cur: Element | null = node && node.nodeType === 1 ? (node as Element) : node?.parentElement ?? null;
  while (cur) {
    if (cur.tagName === 'DETAILS' && !(cur as HTMLDetailsElement).open) {
      (cur as HTMLDetailsElement).open = true;
    }
    cur = cur.parentElement;
  }
}

export function openRangeAncestors(ranges: Range | readonly Range[]) {
  const list = Array.isArray(ranges) ? ranges : [ranges];
  for (const range of list) {
    openAncestorDetails(range.startContainer);
    openAncestorDetails(range.endContainer);
  }
}

export function revealHighlightedRange(range: Range, scroller?: HTMLElement) {
  openRangeAncestors(range);
  if (typeof range.getBoundingClientRect !== 'function') return;
  const hScroll = range.startContainer.parentElement?.closest?.('pre, [data-article-table-scroll]') as HTMLElement | null | undefined;
  if (hScroll && hScroll.scrollWidth > hScroll.clientWidth) {
    const bounds = range.getBoundingClientRect();
    const viewport = hScroll.getBoundingClientRect();
    if (bounds.left < viewport.left || bounds.right > viewport.right) {
      hScroll.scrollLeft += bounds.left - viewport.left - Math.max(0, (viewport.width - bounds.width) / 2);
    }
  }
  if (scroller) {
    const bounds = range.getBoundingClientRect();
    const viewport = scroller.getBoundingClientRect();
    if (bounds.top < viewport.top || bounds.bottom > viewport.bottom) {
      scroller.scrollTop += bounds.top - viewport.top - Math.max(12, (viewport.height - bounds.height) / 2);
    }
  }
}

export function highlightPassageChecked(
  root: HTMLElement,
  match: MatchContext,
  scroller: HTMLElement | undefined,
  name: string
): { status: 'verified' | 'missing' | 'ambiguous'; clear?: () => void } {
  const { text, range: makeRange } = renderedText(root);
  const verified = verifyPassageInText(text, match);
  if (verified.status !== 'verified') return { status: verified.status };
  const ranges: Range[] = [];
  for (const span of verified.ranges) {
    const range = makeRange(span.start, span.end);
    if (!range) return { status: 'missing' };
    ranges.push(range);
  }
  if (!ranges.length) return { status: 'missing' };
  const range = ranges[0];
  // Open all closed <details> ancestors before registering highlights or measuring range geometry.
  openRangeAncestors(ranges);
  if (typeof CSS !== 'undefined' && CSS.highlights && typeof Highlight !== 'undefined') {
    CSS.highlights.set(name, new Highlight(...ranges));
  } else {
    const selection = window.getSelection();
    selection?.removeAllRanges();
    selection?.addRange(range);
  }
  revealHighlightedRange(range, scroller);
  return {
    status: 'verified',
    clear: () => {
      if (typeof CSS !== 'undefined') CSS.highlights?.delete(name);
      const selection = window.getSelection();
      if (selection?.rangeCount && selection.getRangeAt(0) === range) selection.removeAllRanges();
    }
  };
}

// Highlight the rendered text only when the exact matched passage is uniquely verified.
export function highlightPassage(root: HTMLElement, match: MatchContext, scroller: HTMLElement | undefined, name: string) {
  return highlightPassageChecked(root, match, scroller, name).clear;
}
