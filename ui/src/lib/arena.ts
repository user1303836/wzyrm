import type { Attachment, Item } from './types';

export interface ArenaCollection {
  slug: string;
  title: string;
  owner: string;
  url: string;
  thread_id: string;
  total_blocks: number;
  archived_blocks: number;
  downloaded_files: number;
  remaining_blocks?: number;
  remaining_files?: number;
  failed_files: number;
  preview_attachment_ids: string[];
  preview_video_ids?: string[];
  preview_thumb_ids?: string[];
  status: 'archiving' | 'done' | 'partial';
  message?: string;
  truncated: boolean;
  retryable?: boolean;
}

export const arenaFilters = ['All', 'Images', 'Videos', 'Audio', 'Links', 'Text', 'Files'] as const;
export type ArenaFilter = (typeof arenaFilters)[number];
export type OpenArena = (item: Item, collection: ArenaCollection, focus?: string) => void;
const blockPattern = /^https?:\/\/(?:www\.)?are\.na\/block\/0*([1-9]\d*)(?:[/?#]|$)/i;
const hashName = /^[\da-f]{24,}(?:\.\w+)?$/i;

export function arenaCollections(item: Item): ArenaCollection[] {
  const meta = item.metadata;
  if (!meta?.arena_collection && !meta?.arena_collections) return [];
  const values = [meta.arena_collection, ...Object.values(meta.arena_collections ?? {})];
  return values.filter((c): c is ArenaCollection =>
    !!c && typeof c.slug === 'string' && typeof c.title === 'string' && typeof c.thread_id === 'string' &&
    !!c.thread_id && Array.isArray(c.preview_attachment_ids) && c.preview_attachment_ids.every((id: unknown) => typeof id === 'string')
  );
}

export function arenaURL(c: ArenaCollection) {
  return /^https:\/\/(www\.)?are\.na\//i.test(c.url)
    ? c.url
    : `https://www.are.na/${encodeURIComponent(c.owner)}/${encodeURIComponent(c.slug)}`;
}

export function hasArenaLink(item: Item) {
  if (item.actor_id === 'system:arena') return false;
  return !!item.links?.some(({ url }) => {
    const parts = /^https?:\/\/(?:www\.)?are\.na\/([^/?#]+)\/([^/?#]+)(.*)$/i.exec(url);
    if (!parts) return false;
    const [, user, slug, suffix] = parts;
    if (user.toLowerCase() === 'block') return blockPattern.test(url);
    return !/^(about|explore|search|settings|pricing|blog|developers|log_in|sign_up|blocks|feed|notifications|tools|channels|users|groups|editorial|oauth|login|signup|logout|help|privacy|terms|api)$/i.test(user)
      && /^[\w-]+$/.test(user) && /^[\w-]+$/.test(slug) && /^\/?(?:[?#].*)?$/.test(suffix);
  });
}

export function inlineArenaFile(item: Item) {
  if (item.links?.length !== 1 || !item.attachments?.length) return;
  const link = item.links[0];
  const id = blockPattern.exec(link.url)?.[1];
  if (!id) return;
  if (item.actor_id === 'system:arena') return link;
  const files = item.metadata?.arena_block_files as Record<string, unknown> | undefined;
  const hash = files?.[id];
  if (typeof hash === 'string' && item.attachments.some((a) => a.blob_hash === hash)) return link;
}

export function isArenaBlock(url: string) {
  return blockPattern.test(url);
}

export function collectionLink(url: string, collections: ArenaCollection[]) {
  const slug = /^https?:\/\/(?:www\.)?are\.na\/(?!block\/)[^/?#]+\/([\w-]+)\/?(?:[?#].*)?$/i.exec(url)?.[1];
  return !!slug && collections.some((c) => c.slug === slug);
}

export function arenaCaption(item: Item, collections: ArenaCollection[]) {
  const link = item.links?.[0];
  if (item.actor_id === 'system:arena' && link && (item.body === link.title || item.body === link.article_markdown)) return '';
  if (item.body === link?.url && inlineArenaFile(item)) return '';
  if (!collections.length) return item.body;
  return item.body.replace(/https?:\/\/[^\s<>()]+/gi, (url) => collectionLink(url, collections) ? '' : url).trim();
}

export function arenaCounts(c: ArenaCollection, includeFiles = true) {
  const count = c.remaining_blocks ?? c.archived_blocks;
  const files = c.remaining_files ?? c.downloaded_files;
  const blocks = count < c.total_blocks ? `${count} of ${c.total_blocks}` : String(count);
  const label = `${blocks} ${c.total_blocks === 1 ? 'block' : 'blocks'}`;
  return includeFiles ? `${label} · ${files} ${files === 1 ? 'file' : 'files'}` : label;
}

export function blockMatches(item: Item, filter: ArenaFilter, search: string) {
  const type = item.metadata?.arena_block_type;
  const kind = item.attachments?.[0]?.kind;
  switch (filter) {
    case 'Images': if (kind !== 'image' && type !== 'Image') return false; break;
    case 'Videos': if (kind !== 'video') return false; break;
    case 'Audio': if (kind !== 'audio') return false; break;
    case 'Links': if (type !== 'Link' && type !== 'Embed' && type !== 'Channel') return false; break;
    case 'Text': if (type !== 'Text') return false; break;
    case 'Files': if (kind !== 'file' && kind !== 'document' && !(type === 'Attachment' && !kind)) return false; break;
  }
  const q = search.trim().normalize('NFC').toLowerCase();
  if (!q) return true;
  const link = item.links?.[0];
  return [item.body, link?.title, link?.description, link?.article_text, link?.url, link?.canonical_url,
    item.attachments?.[0]?.filename, ...(item.tags?.map((tag) => '#' + tag.name) ?? [])]
    .some((s) => s?.normalize('NFC').toLowerCase().includes(q));
}

export function blockTitle(item: Item, file = item.attachments?.[0]) {
  const title = item.links?.[0]?.title || file?.filename || item.body.split('\n')[0] || 'Are.na block';
  if (file && (hashName.test(title) || /^\S+\?format=\w+/i.test(title))) {
    if (file.width && file.height) return `${file.width} × ${file.height}`;
    if (item.links?.[0]?.domain && item.links[0].domain !== 'are.na') return item.links[0].domain;
  }
  return title.replace(/^https?:\/\/(?:www\.)?/i, '');
}

export function arenaFileTitle(item: Item, file: Attachment) {
  if (!hashName.test(file.filename) || item.links?.length !== 1) return;
  if (item.actor_id !== 'system:arena' && !inlineArenaFile(item)) return;
  const label = blockTitle(item, file);
  if (!hashName.test(label)) return `${label} · ${file.filename}`;
}

export function blockURL(item: Item) {
  const link = item.links?.[0];
  const url = link?.canonical_url || link?.url;
  return url && /^https?:\/\//i.test(url) ? url : '';
}
