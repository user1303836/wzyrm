import { libraryRows, type LibraryPage } from './library.ts';
import { channelLabel } from './channels.ts';
import type { Attachment, SavedViewState } from './types';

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

const sortKeys = { Name: 'name', Saved: 'date', Size: 'size', Channel: 'channel', Kind: 'type' } as const;

export function fileOrder(sort: FileSort) {
  return sortKeys[sort.column] + '_' + sort.direction;
}

export function fileExtension(filename: string) {
  const base = filename.trim().split(/[\\/]/).pop() ?? '';
  const dot = base.lastIndexOf('.');
  return dot > 0 ? base.slice(dot + 1).toLowerCase() : '';
}

export function fileRows(page: LibraryPage | null) {
  return libraryRows(page).map(({ item, file }) => {
    const extension = fileExtension(file.filename);
    return {
      item, file, extension, kind: extension.toUpperCase() || file.metadata?.friendly_type || 'File',
      channel: channelLabel(item.channel_slug), saved: file.created_at || item.created_at
    };
  });
}
export type FileRow = ReturnType<typeof fileRows>[number];

const natural = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' });

export function extensionFilters(page: LibraryPage | null, selected: string | null) {
  const counts = new Map(Object.entries(page?.extensions ?? {}));
  if (selected !== null && !counts.has(selected)) counts.set(selected, 0);
  if (counts.size < 2 && selected === null) return [];
  return [
    { extension: null, label: 'All', count: page?.total_files ?? 0 },
    ...[...counts].sort(([a], [b]) => natural.compare(a, b)).map(([extension, count]) => ({
      extension, label: extension ? '.' + extension : 'No extension', count
    }))
  ];
}

const textExtensions = new Set([
  'txt', 'md', 'markdown', 'log', 'csv', 'tsv', 'json', 'jsonl', 'yaml', 'yml', 'toml', 'ini', 'sql',
  'js', 'ts', 'jsx', 'tsx', 'mjs', 'go', 'py', 'rb', 'rs', 'java', 'c', 'cpp', 'h', 'sh', 'css', 'html', 'xml', 'svelte'
]);

export function isPDF(file: Attachment) {
  return file.mime_type?.split(';')[0].trim().toLowerCase() === 'application/pdf' || fileExtension(file.filename) === 'pdf';
}

export function previewKind({ file, extension }: FileRow) {
  if (file.source_offline) return 'offline';
  const mime = file.mime_type.split(';')[0].trim().toLowerCase();
  if (isPDF(file)) return 'pdf';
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
