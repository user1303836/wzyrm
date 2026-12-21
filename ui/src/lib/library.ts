import { writable } from 'svelte/store';
import { isPlainKey } from './hotkeys.ts';
import type { MusicInfo } from './audioMetadata';
import type { Attachment, Item, TypeFilter } from './types';

export type LibraryHistory = {
  rows: number;
  filename?: string;
  extension?: string | null;
  audio?: { query: string; minimum?: number; maximum?: number; key: string; channel: string; sort: string };
};

export type LibraryScope = {
  source: string;
  revision: number;
  kind: TypeFilter;
  after?: string;
  before?: string;
  search?: string;
  restore?: LibraryHistory;
};

export type LibraryQuery = {
  lens: 'files' | 'audio';
  scope: LibraryScope;
  sort: string;
  extension?: string | null;
  filename?: string;
  text?: string;
  channel?: string;
  key?: string;
  minimum?: number;
  maximum?: number;
  estimates?: Record<string, MusicInfo>;
};

export interface LibraryPage {
  rows: ({ attachment_id: string } & MusicInfo)[];
  items: Item[];
  total_count: number;
  total_files: number;
  has_more: boolean;
  extensions?: Record<string, number>;
  channels?: Record<string, number>;
  keys?: Record<string, number>;
}

export function libraryParams(query: LibraryQuery, offset: number, limit: number) {
  const { scope } = query;
  const params = new URLSearchParams({ sort: query.sort, limit: String(limit), offset: String(offset) });
  if (scope.kind !== 'all') params.set('kind', scope.kind);
  if (scope.after) params.set('after', scope.after);
  if (scope.before) params.set('before', scope.before);
  if (query.lens === 'files') {
    if (scope.search) params.set('q', scope.search);
    if (query.filename?.trim()) params.set('filename', query.filename.trim());
    if (query.extension != null) params.set('ext', query.extension);
  } else {
    if (query.text?.trim()) params.set('q', query.text.trim());
    if (query.channel) params.set('channel', query.channel);
    if (query.key) params.set('key', query.key);
    if (query.minimum != null) params.set('bpm_min', String(query.minimum));
    if (query.maximum != null) params.set('bpm_max', String(query.maximum));
  }
  return params;
}

export function libraryRows(page: LibraryPage | null) {
  if (!page) return [];
  const files = new Map<string, { item: Item; file: Attachment }>();
  for (const item of page.items) {
    for (const file of item.attachments ?? []) files.set(file.id, { item, file });
  }
  return page.rows.flatMap(({ attachment_id, ...info }) => {
    const owner = files.get(attachment_id);
    if (!owner) return [];
    files.delete(attachment_id);
    return [{ ...owner, ...info }];
  });
}

type ReadPage = (query: LibraryQuery, offset: number, limit: number, signal: AbortSignal) => Promise<LibraryPage>;
export type PageChanged = (page: LibraryPage | null) => void;

const pageSize = 100;

export function createLibraryPager(read: ReadPage, onPage: PageChanged) {
  let page: LibraryPage | null = null;
  const state = writable<{ page: LibraryPage | null; loading: boolean; error: boolean }>({ page, loading: true, error: false });
  let active = '';
  let restoreRows = 0;
  let pending = false;
  let request: AbortController | undefined;
  let query: LibraryQuery;
  let failedAppend = false;
  let queued: (() => void) | undefined;

  async function load(append: boolean) {
    if (!request || request.signal.aborted || (append && !page?.has_more)) return;
    const { signal } = request;
    pending = true;
    state.set({ page, loading: true, error: false });
    const target = append ? (page?.rows.length ?? 0) + pageSize : Math.max(pageSize, page?.rows.length ?? restoreRows);
    let base = append ? page : null;
    let restarted = false;
    try {
      // A live save can shift offsets. Re-read the visible prefix if a boundary moved.
      while (true) {
        const offset = base?.rows.length ?? 0;
        const result = await read(query, offset, Math.min(200, target - offset), signal);
        if (signal.aborted) return;
        if (result.has_more && !result.rows.length) throw new Error('Empty page');
        if (base) {
          const ids = new Set(result.rows.map(row => row.attachment_id));
          if (base.total_count !== result.total_count || base.rows.some(row => ids.has(row.attachment_id))) {
            if (restarted) throw new Error('Library changed');
            restarted = true;
            base = null;
            continue;
          }
          const items = new Map(base.items.map(item => [item.id, item]));
          for (const item of result.items) items.set(item.id, item);
          result.items = [...items.values()];
          result.rows = [...base.rows, ...result.rows];
        }
        base = result;
        if (!result.has_more || result.rows.length >= target) break;
      }
      page = base;
      state.set({ page, loading: false, error: false });
      onPage(page);
    } catch {
      if (signal.aborted) return;
      queued = undefined;
      failedAppend = append;
      state.set({ page, loading: false, error: true });
      return;
    } finally {
      if (!signal.aborted) pending = false;
    }
    const next = queued;
    queued = undefined;
    next?.();
  }

  function open(next: LibraryQuery) {
    request?.abort();
    request = new AbortController();
    const identity = next.scope.source + ':' + next.lens + '?' + libraryParams(next, 0, pageSize);
    if (identity !== active) {
      queued = undefined;
      restoreRows = next.scope.restore !== query?.scope.restore ? next.scope.restore?.rows ?? 0 : 0;
    }
    query = next;
    const refresh = active === identity && !!page;
    active = identity;
    if (!refresh) {
      page = null;
      onPage(null);
    }
    pending = true;
    state.set({ page, loading: true, error: false });
    const delay = refresh || next.text || next.filename || next.minimum != null || next.maximum != null ? 90 : 0;
    const controller = request;
    const timer = setTimeout(() => void load(false), delay);
    controller.signal.addEventListener('abort', () => clearTimeout(timer), { once: true });
    return () => controller.abort();
  }
  return {
    subscribe: state.subscribe, open,
    whenReady: (action: () => void) => {
      if (pending && !page) queued = action;
      else action();
    },
    more: () => { if (!pending) return load(true); },
    retry: () => { if (!pending) return load(failedAppend); }
  };
}

export function clearLibrarySearch(event: KeyboardEvent, text: string) {
  if (event.key !== 'Escape' || !text || !isPlainKey(event)) return false;
  event.preventDefault();
  event.stopPropagation();
  return true;
}
