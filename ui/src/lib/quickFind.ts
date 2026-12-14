import { arenaFileTitle } from './arena.ts';
import { pieceLabel, provenance } from './pieces.ts';
import type { Attachment, Item } from './types';

export interface UsedTarget {
  id: string;
  attachmentId?: string;
}

const historyKey = (libraryId: string) => `wzyrm_quick_find_used:${libraryId}`;

export function usedTargets(libraryId: string | null): UsedTarget[] {
  if (!libraryId) return [];
  try {
    const parsed = JSON.parse(localStorage.getItem(historyKey(libraryId)) ?? '[]');
    if (Array.isArray(parsed)) {
      return parsed.filter((target) => typeof target?.id === 'string').slice(0, 8);
    }
  } catch {}
  return [];
}

export function rememberUse(libraryId: string | null, id: string, attachmentId?: string) {
  if (!libraryId || !id) return;
  const previous = usedTargets(libraryId).filter((target) => target.id !== id);
  try {
    localStorage.setItem(historyKey(libraryId), JSON.stringify([{ id, attachmentId }, ...previous].slice(0, 8)));
  } catch {}
}

function words(value: string) {
  return value.normalize('NFD').replace(/\p{M}/gu, '').replace(/[^\p{L}\p{N}]+/gu, ' ').trim();
}

const kindAliases: Record<string, string> = {
  img: 'image', images: 'image', pic: 'image', photo: 'image', photos: 'image',
  vid: 'video', videos: 'video', sound: 'audio', music: 'audio', wav: 'audio',
  mp3: 'audio', doc: 'document', docs: 'document', pdf: 'document', files: 'file'
};

export function searchTerms(query: string) {
  return (query.toLowerCase().match(/"[^"]+"|\S+/g) ?? [])
    .filter((term) => !term.includes(':') && !term.startsWith('#'))
    .map((term) => term.replace(/^"|"$/g, '').replace(/\*$/, ''))
    .filter(Boolean);
}

// The search API ranks whole items. Resolve the matching file before rendering any actions.
export function matchingAttachments(item: Item, query: string): Attachment[] {
  const attachments = item.attachments ?? [];
  if (!query.trim() || attachments.length <= 1) return attachments;
  const kinds: string[] = [];
  const extensions: string[] = [];
  for (const match of query.toLowerCase().matchAll(/(?:^|\s)(type|has|ext|extension):([^\s]+)/g)) {
    const parts = match[2].replace(/["']/g, '').split(',');
    if (match[1].startsWith('ext')) extensions.push(...parts.map((part) => part.replace(/^\./, '')));
    else kinds.push(...parts.map((part) => kindAliases[part] ?? part));
  }
  const terms = searchTerms(query);
  const scored = attachments.map((attachment) => {
    const name = attachment.filename.toLowerCase();
    const text = terms.length ? attachment.extracted_text?.toLowerCase() : '';
    const normalized = words(name);
    let score = 0;
    if (extensions.some((ext) => name.endsWith(`.${ext}`))) score += 100;
    if (kinds.includes(attachment.kind) ||
        (kinds.includes('media') && ['image', 'video'].includes(attachment.kind))) score += 50;
    for (const term of terms) {
      if (name === term) score += 30;
      else if (name.includes(term)) score += 10;
      else if (words(term) && normalized.includes(words(term))) score += 9;
      else if (text?.includes(term)) score += 5;
    }
    return { attachment, score };
  });
  const best = Math.max(...scored.map((entry) => entry.score));
  return scored.filter((entry) => entry.score === best).map((entry) => entry.attachment);
}

export function itemTitle(item: Item, attachment?: Attachment): string {
  const piece = provenance(item);
  if (!attachment && piece) return pieceLabel(piece);
  const link = item.links?.[0];
  if (attachment) return arenaFileTitle(item, attachment) || attachment.filename;
  return link?.title || item.body?.trim().replace(/\s+/g, ' ') ||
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
