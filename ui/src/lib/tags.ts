import { isCompositionKey } from './hotkeys.ts';
import type { Attachment, Item, Tag } from './types';

export interface SelectionTagEditor {
  draft: string;
  saving: boolean;
}

export function hasTag(tags: Tag[] | undefined, name: string) {
  const key = name.normalize('NFC').toLowerCase();
  return tags?.some(tag => tag.name.normalize('NFC').toLowerCase() === key) ?? false;
}

export function fileTags(item: Item, file: Attachment) {
  return file.tags?.filter(tag => !hasTag(item.tags, tag.name)) ?? [];
}

export function matchedAttachments(item: Item): Attachment[] {
  const files = item.attachments ?? [];
  if (!item.matched_attachment_ids?.length) return files;
  const ids = new Set(item.matched_attachment_ids);
  return files.filter(file => ids.has(file.id));
}

// Live updates and cached results carry the full post, without the search response's file IDs.
export function taggedItem(item: Item, names: string[], kinds: string[] = []): Item | null {
  const required = names.filter(name => !hasTag(item.tags, name));
  if (!required.length && !kinds.length) return item;
  const files = matchedAttachments(item).filter(file =>
    (!kinds.length || kinds.includes(file.kind)) && required.every(name => hasTag(file.tags, name))
  );
  return files.length ? { ...item, matched_attachment_ids: files.map(file => file.id) } : null;
}

export function parseTags(value: string, splitSpaces = false): string[] {
  const tags = value.split(splitSpaces ? /[,\s]+/ : ',')
    .map((tag) => tag.trim().replace(/^#+/, '').trim())
    .filter(Boolean);
  return [...new Set(tags)];
}

export function isTagDelimiter(e: KeyboardEvent): boolean {
  if (isCompositionKey(e) || e.defaultPrevented) return false;
  return e.key === 'Enter' || (e.key === ',' && !e.ctrlKey && !e.metaKey && !e.altKey);
}
