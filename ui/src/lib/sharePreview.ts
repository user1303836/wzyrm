import type { Attachment, Item, LinkEmbed } from './types';
import type { shareGrants } from './shelf';

export interface ShareApproval {
  id: string;
  body: string;
  created_at: string;
  links: Pick<LinkEmbed, 'url' | 'domain' | 'title' | 'description'>[];
  attachments: Pick<Attachment, 'id' | 'kind' | 'filename' | 'size_bytes' | 'blob_hash' | 'mime_type' | 'created_at'>[];
}

function visibleLink(link: LinkEmbed) {
  try {
    const url = new URL(link.url);
    return /^https?:$/.test(url.protocol) && !url.username && !url.password;
  } catch {
    return false;
  }
}

export function sharePreview(items: Item[], grants: ReturnType<typeof shareGrants>, includeBody: boolean) {
  const posts = new Map(items.map(item => [item.id, item]));
  const byFile = new Map(items.flatMap(item => (item.attachments ?? []).map(file => [file.id, file] as const)));
  const selected = new Map<string, Attachment[]>();
  for (const id of grants.attachment_ids) {
    const file = byFile.get(id);
    if (!file) continue;
    if (!selected.has(file.item_id)) selected.set(file.item_id, []);
    selected.get(file.item_id)!.push(file);
  }
  // Match the hub's grant order, including the order of individually selected files.
  return [...grants.item_ids, ...selected.keys()].flatMap(id => {
    const item = posts.get(id);
    if (!item) return [];
    const whole = grants.include_post || !selected.has(id);
    const files = whole ? item.attachments ?? [] : selected.get(id)!;
    const approval: ShareApproval = {
      id,
      body: whole || includeBody ? item.body : '',
      created_at: whole ? item.created_at : files[0].created_at,
      links: whole ? (item.links ?? []).filter(visibleLink).map(({ url, domain, title, description }) =>
        ({ url, domain, title, description })) : [],
      attachments: files.map(({ id, kind, filename, size_bytes, blob_hash, mime_type, created_at }) =>
        ({ id, kind, filename, size_bytes, blob_hash, mime_type, created_at }))
    };
    return [{ item, whole, files, approval }];
  });
}

export type SharePreview = ReturnType<typeof sharePreview>;

export function previewText(preview: SharePreview): string {
  return preview.map(({ approval }) => [approval.body,
    ...approval.links.filter(link => !approval.body.includes(link.url))
      .map(link => [link.title, link.url, link.description].filter(Boolean).join('\n'))
  ].filter(Boolean).join('\n\n')).filter(Boolean).join('\n\n');
}
