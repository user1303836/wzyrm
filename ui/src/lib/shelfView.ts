import { channelLabel } from './channels.ts';
import { fileExtension, formatBytes, formatMediaLength } from './format.ts';
import { largeImage } from './imagePreview.ts';
import { itemTitle } from './quickFind.ts';
import type { ShelfEntry } from './shelf';
import type { Attachment } from './types';

export const shelfKinds = {
  all: 'All', image: 'Images', video: 'Video', audio: 'Audio', link: 'Links', note: 'Notes', file: 'Files'
};
export type ShelfKind = keyof typeof shelfKinds;
export type ShelfSort = 'added' | 'name' | 'type' | 'channel';
export type ShelfLayout = 'strip' | 'grid' | 'list';

export function firstFile(entry: ShelfEntry) {
  return entry.attachment ?? entry.region ?? entry.item.attachments?.[0];
}

export function shelfKind(entry: ShelfEntry): Exclude<ShelfKind, 'all'> {
  const file = firstFile(entry);
  if (!file) return entry.item.links?.length || /^https?:\/\/\S+$/i.test(entry.item.body.trim()) ? 'link' : 'note';
  if (file.kind === 'image' || file.kind === 'video' || file.kind === 'audio') return file.kind;
  return 'file';
}

function domain(entry: ShelfEntry) {
  const link = entry.item.links?.[0];
  if (link?.domain) return link.domain;
  try { return new URL(link?.url || entry.item.body.trim()).hostname.replace(/^www\./, ''); }
  catch { return ''; }
}

export function shelfTitle(entry: ShelfEntry) {
  return itemTitle(entry.item, entry.region ? undefined : firstFile(entry));
}

export function shelfDetails(entry: ShelfEntry) {
  const file = firstFile(entry);
  const kind = shelfKind(entry);
  const count = !entry.attachment && !entry.region ? entry.item.attachments?.length ?? 0 : 1;
  const size = count > 1 ? entry.item.attachments!.reduce((n, f) => n + f.size_bytes, 0) : file?.size_bytes;
  const length = entry.region ? Number(entry.item.metadata?.end_ms) - Number(entry.item.metadata?.start_ms) : file?.duration_ms;
  const duration = formatMediaLength(length);
  const type = count > 1 ? `${count} files` : file ? fileExtension(file.filename) : kind === 'link' ? domain(entry) || 'Link' : 'Note';
  const detail = [type, duration, size && !entry.region && formatBytes(size), file?.source_offline && 'Offline'].filter(Boolean).join(' · ');
  const caption = [count > 1 ? null : type, size && !entry.region && formatBytes(size)].filter(Boolean).join(' · ') || type;
  return { title: shelfTitle(entry), file, kind, count, duration, detail, caption };
}

function normalize(value: string) {
  return value.normalize('NFKD').replace(/\p{M}/gu, '').toLowerCase();
}

const collator = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });
export function shelfView(entries: ShelfEntry[], kind: ShelfKind, query: string, sort: ShelfSort) {
  const words = normalize(query.trim()).split(/\s+/).filter(Boolean);
  const matches = kind === 'all' && !words.length ? entries : entries.filter(entry => {
    if (kind !== 'all' && shelfKind(entry) !== kind) return false;
    if (!words.length) return true;
    const { item, attachment, region } = entry;
    const files = attachment || region ? [attachment ?? region!] : item.attachments;
    const text = normalize([shelfTitle(entry), item.body, channelLabel(item.channel_slug),
      ...files?.map(file => file.filename) ?? [], ...item.tags?.map(tag => '#' + tag.name) ?? [],
      ...item.links?.map(link => link.title + ' ' + link.url) ?? []].join(' '));
    return words.every(word => text.includes(word));
  });
  if (sort === 'added') return matches;
  const value = (entry: ShelfEntry) => sort === 'name' ? shelfTitle(entry)
    : sort === 'type' ? shelfKind(entry) : entry.item.channel_slug ?? '';
  return matches.map(entry => ({ entry, value: value(entry) }))
    .sort((a, b) => collator.compare(a.value, b.value)).map(row => row.entry);
}

export function shelfRange(length: number, offset: number, viewport: number, step: number, columns: number) {
  // Advance in small blocks, leaving at least one row on either side of the viewport.
  const start = Math.max(0, Math.floor((offset / step - 1) / 3) * 3);
  const rows = Math.ceil(length / columns);
  const visible = Math.ceil(viewport / step) + 5;
  const first = Math.min(start, Math.max(0, rows - visible));
  return { start: first * columns, end: Math.min(length, (first + visible) * columns) };
}

export function canWarmShelf(files: Attachment[]) {
  const f = files[0];
  return files.length === 1 && !f.source_offline && f.storage_backend !== 's3' && f.storage_mode !== 'linked' &&
    !largeImage(f) && f.size_bytes > 0 &&
    f.size_bytes <= 1024 * 1024 && !f.id.startsWith('region-') && !f.id.startsWith('note-');
}

export function duplicateFileKeys(entries: ShelfEntry[]) {
  const seen = new Set<string>();
  const duplicates: string[] = [];
  for (const { key, attachment: file } of entries) {
    if (!file?.blob_hash || file.storage_mode === 'linked' || file.source_offline) continue;
    if (seen.has(file.blob_hash)) duplicates.push(key);
    else seen.add(file.blob_hash);
  }
  return duplicates;
}

export function waveformPath(peaks: number[]) {
  return peaks.map((peak, i) => {
    const height = Math.max(1, Math.round(peak * .16));
    return `M${i * 3 + 1.5} ${18 - height}v${2 * height}`;
  }).join('');
}
