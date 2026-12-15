import type { ShelfEntry } from './shelf';
import type { Attachment } from './types';

export interface WorkspaceEntry {
  title: string;
  channel_slug: string;
  created_at: string;
  tags: string[];
  urls: string[];
  body: string;
  attachments: Attachment[];
}

export type ExportNotice = (
  message: string, options?: { actionLabel?: string; onAction?: () => void; durationMs?: number }
) => void;

export function workspaceEntries(entries: ShelfEntry[]): WorkspaceEntry[] {
  const posts = new Map<string, WorkspaceEntry>();
  const files = new Set<string>();
  for (const { item, attachment } of entries) {
    let post = posts.get(item.id);
    if (!post) {
      const sources = item.links?.flatMap(link => [link.url, link.canonical_url || '']) ?? [];
      for (const [url] of item.body.matchAll(/https?:\/\/[^\s<>()]+/gi)) {
        sources.push(url.replace(/[.,;:!?')\]"]+$/, ''));
      }
      post = {
        title: item.links?.find(link => link.title?.trim())?.title ?? '',
        channel_slug: item.channel_slug ?? '',
        created_at: item.created_at.replace(/\.\d+Z$/, 'Z'),
        tags: item.tags?.map(tag => tag.name) ?? [],
        urls: [...new Set(sources.filter(url => /^https?:\/\//i.test(url)))],
        body: item.body,
        attachments: []
      };
      posts.set(item.id, post);
    }
    for (const file of attachment ? [attachment] : item.attachments ?? []) {
      if (file.item_id !== item.id) throw new Error('One of these files belongs to another post.');
      if (files.has(file.id)) continue;
      files.add(file.id);
      post.attachments.push(file);
      for (const tag of file.tags ?? []) {
        if (!post.tags.includes(tag.name)) post.tags.push(tag.name);
      }
    }
  }
  return [...posts.values()];
}

export function workspaceZipName(title: string, date = new Date()) {
  const base = title.toLowerCase().replace(/[^\p{L}\p{N}]+/gu, '-').replace(/^-/, '');
  const bytes = new TextEncoder().encode(base).subarray(0, 80);
  // Streaming mode drops a partial UTF-8 character at the byte limit.
  const slug = new TextDecoder().decode(bytes, { stream: true }).replace(/-$/, '');
  return `${slug || 'wzyrm-shelf'}-${date.toISOString().slice(0, 10)}.zip`;
}
