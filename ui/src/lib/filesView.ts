import { matchedAttachments } from './tags.ts';
import { channelLabel } from './channels.ts';
import type { Attachment, Item, SavedViewState, TypeFilter } from './types';

export const fileColumns = ['Name', 'Kind', 'Size', 'Channel', 'Saved'] as const;
export type FileColumn = typeof fileColumns[number];
export type FileSort = { column: FileColumn; direction: 'asc' | 'desc' };
export const filesStorageKey = (library: string | null) => `wzyrm_files_sort_v1:${library ?? 'local'}`;

export function readFileSort(raw: string | null, saved?: SavedViewState['files_sort']): FileSort {
  const column = saved && fileColumns.find(name => name.toLowerCase() === saved.key);
  if (column && (saved.dir === 'asc' || saved.dir === 'desc')) return { column, direction: saved.dir };
  try {
    const sort = JSON.parse(raw || '{}');
    if (fileColumns.includes(sort.column) && (sort.direction === 'asc' || sort.direction === 'desc')) {
      return { column: sort.column, direction: sort.direction };
    }
  } catch {}
  return { column: 'Saved', direction: 'desc' };
}

export function nextFileSort(sort: FileSort, column: FileColumn): FileSort {
  const descending = sort.column === column ? sort.direction === 'asc' : column === 'Saved' || column === 'Size';
  return { column, direction: descending ? 'desc' : 'asc' };
}

export function fileRows(items: Item[], type: TypeFilter = 'all') {
  return items.flatMap(item => matchedAttachments(item).filter(file =>
    type === 'all' || type === 'link' || type === 'tab_dump' || type === file.kind ||
    (type === 'file' && file.kind === 'document')
  ).map(file => {
    const base = file.filename.trim().split(/[\\/]/).pop() ?? '';
    const dot = base.lastIndexOf('.');
    const extension = dot > 0 ? base.slice(dot + 1).toLowerCase() : '';
    const saved = file.created_at || item.created_at;
    return {
      item, file, extension, kind: extension.toUpperCase() || file.metadata?.friendly_type || 'File',
      channel: channelLabel(item.channel_slug), saved, time: Date.parse(saved) || 0
    };
  }));
}
export type FileRow = ReturnType<typeof fileRows>[number];

const natural = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });

export function sortFileRows(rows: FileRow[], { column, direction }: FileSort) {
  function compare(a: FileRow, b: FileRow) {
    switch (column) {
      case 'Name': return natural.compare(a.file.filename, b.file.filename);
      case 'Kind': return natural.compare(a.kind, b.kind);
      case 'Size': return a.file.size_bytes - b.file.size_bytes;
      case 'Channel': return natural.compare(a.channel, b.channel);
      case 'Saved': return a.time - b.time;
    }
  }
  const sign = direction === 'asc' ? 1 : -1;
  return [...rows].sort((a, b) => sign * compare(a, b));
}

export function extensionFilters(rows: FileRow[]) {
  const counts = new Map<string, number>();
  for (const { extension } of rows) counts.set(extension, (counts.get(extension) ?? 0) + 1);
  if (counts.size < 2) return [];
  return [
    { extension: null, label: 'All', count: rows.length },
    ...[...counts].sort(([a], [b]) => natural.compare(a, b)).map(([extension, count]) => ({
      extension, label: extension ? '.' + extension : 'No extension', count
    }))
  ];
}

const textExtensions = new Set([
  'txt', 'md', 'markdown', 'log', 'csv', 'tsv', 'json', 'jsonl', 'yaml', 'yml', 'toml', 'ini', 'sql',
  'js', 'ts', 'jsx', 'tsx', 'mjs', 'go', 'py', 'rb', 'rs', 'java', 'c', 'cpp', 'h', 'sh', 'css', 'html', 'xml', 'svelte'
]);

export function previewKind({ file, extension }: FileRow) {
  if (file.source_offline) return 'offline';
  const mime = file.mime_type.split(';')[0].trim().toLowerCase();
  if (mime === 'application/pdf' || extension === 'pdf') return 'pdf';
  if (file.kind === 'image' || file.kind === 'audio' || file.kind === 'video') return 'media';
  if (mime.startsWith('text/') || textExtensions.has(extension) ||
    /^application\/(json|xml|javascript)$/.test(mime)) return 'text';
  return 'file';
}

// A remote store may ignore Range or omit Content-Length.
export async function previewBlob(response: Response, limit: number): Promise<Blob> {
  if (!response.ok || !response.body) {
    await response.body?.cancel();
    throw new Error('Preview unavailable');
  }
  const reader = response.body.getReader();
  const chunks: Uint8Array<ArrayBuffer>[] = [];
  let remaining = limit;
  try {
    while (remaining > 0) {
      const { done, value } = await reader.read();
      if (done) break;
      chunks.push(value.length > remaining ? value.slice(0, remaining) : value);
      remaining -= value.length;
    }
  } finally {
    await reader.cancel();
  }
  return new Blob(chunks);
}

export function selectVisible(selected: Attachment[], visible: Attachment[], remove: boolean) {
  const next = new Map(selected.map(file => [file.id, file]));
  for (const file of visible) {
    if (remove) next.delete(file.id);
    else next.set(file.id, file);
  }
  return [...next.values()];
}
