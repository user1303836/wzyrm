import { buildPresetDateFilter, type DateFilterValue } from './dateFilter.ts';
import type { MediaPiece, Quote } from './pieces';
import type { GlobalLens, GridDensity, NavTarget, SavedView, SearchSort, TypeFilter } from './types';

export interface QuickFindState {
  open: true;
  query: string;
  scope: string | null;
  highlightedId: string | null;
  attachmentId?: string;
  grid?: boolean;
}

export interface WorkspaceState {
  viewMode: 'stream' | 'grid' | 'list';
  typeFilter: TypeFilter;
  dateFilter: DateFilterValue | null;
  sort: SearchSort;
  gridDensity: GridDensity;
}

export interface NavSnapshot extends WorkspaceState {
  activeNav: NavTarget;
  scrollTop: number;
  anchor?: { id: string; offset: number };
  following?: boolean;
  focusedItemId: string | null;
  quickFind?: QuickFindState;
  readerLinkId?: string;
  lightboxAttachmentId?: string;
  overlayItemId?: string;
  readerQuote?: Quote;
  piece?: MediaPiece;
  activeTabDumpId?: string;
  selectedTabIds?: string[];
  activeArenaItemId?: string;
  arenaSlug?: string;
  arenaFocusId?: string;
}

export function workspaceState(nav: NavTarget, defaultMode: WorkspaceState['viewMode'] = 'stream'): WorkspaceState {
  const saved = nav.kind === 'view' ? nav.view.view_state : undefined;
  const date = saved?.date_filter;
  const lens = nav.kind === 'lens' ? nav.lens : null;
  return {
    viewMode: saved?.view_mode ?? (lens === 'media' ? 'grid' : lens === 'file' ? 'list' : defaultMode),
    typeFilter: saved?.type_filter ?? 'all',
    dateFilter: date?.preset ? buildPresetDateFilter(date.preset) : date ?? null,
    sort: saved?.sort ?? 'newest',
    gridDensity: saved?.grid_density ?? 'standard'
  };
}

export function workspaceQuery(nav: NavTarget): string {
  switch (nav.kind) {
    case 'channel': return nav.threadId ? '' : `in:#${nav.slug}`;
    case 'tag': return `tag:${nav.tag}`;
    case 'view': return nav.view.query;
    case 'lens': return {
      everything: '*', recent: '', pinned: 'pinned:true', file: 'type:file,document',
      media: 'type:media', link: 'type:link', audio: 'type:audio'
    }[nav.lens];
  }
}

export function navHash(nav: NavTarget) {
  switch (nav.kind) {
    case 'channel': return '#channel/' + encodeURIComponent(nav.slug) + (nav.threadId ? '/thread/' + encodeURIComponent(nav.threadId) : '');
    case 'tag': return '#tag/' + encodeURIComponent(nav.tag);
    case 'view': return '#view/' + encodeURIComponent(nav.view.id);
    case 'lens': return '#lens/' + nav.lens;
  }
}

export function navFromHash(hash: string, views: SavedView[] = []): NavTarget | null {
  try {
    const [kind, id, sub, thread] = hash.replace(/^#/, '').split('/').map(decodeURIComponent);
    if (!id) return null;
    if (kind === 'channel') return { kind, slug: id, threadId: sub === 'thread' && thread ? thread : null };
    if (kind === 'tag') return { kind, tag: id };
    if (kind === 'view') {
      const view = views.find((v) => v.id === id);
      if (view) return { kind, view };
    }
    if (kind === 'lens' && ['everything', 'recent', 'media', 'audio', 'link', 'file', 'pinned'].includes(id)) {
      return { kind, lens: id as GlobalLens };
    }
  } catch {}
  return null;
}

export function sameWorkspace(a: NavSnapshot, b: NavSnapshot) {
  const x = a.dateFilter, y = b.dateFilter;
  return navHash(a.activeNav) === navHash(b.activeNav) && a.viewMode === b.viewMode &&
    a.typeFilter === b.typeFilter && a.sort === b.sort && a.gridDensity === b.gridDensity &&
    x?.mode === y?.mode && x?.from === y?.from && x?.to === y?.to && x?.preset === y?.preset;
}

function sameDestination(a: NavSnapshot, b: NavSnapshot) {
  return sameWorkspace(a, b) && a.focusedItemId === b.focusedItemId &&
    a.readerLinkId === b.readerLinkId && a.lightboxAttachmentId === b.lightboxAttachmentId &&
    a.activeTabDumpId === b.activeTabDumpId && a.activeArenaItemId === b.activeArenaItemId &&
    a.arenaSlug === b.arenaSlug && a.arenaFocusId === b.arenaFocusId &&
    a.quickFind?.query === b.quickFind?.query && a.quickFind?.scope === b.quickFind?.scope &&
    a.quickFind?.highlightedId === b.quickFind?.highlightedId && a.quickFind?.attachmentId === b.quickFind?.attachmentId &&
    a.quickFind?.grid === b.quickFind?.grid;
}

type Entry = { id: number; snapshot: NavSnapshot };
type BrowserHistory = Pick<History, 'go' | 'replaceState' | 'pushState' | 'state'>;
export type NavControls = { canBack: boolean; canForward: boolean };

export function createNavHistory(
  capture: () => NavSnapshot,
  restore: (snapshot: NavSnapshot) => void | Promise<void>,
  changed: (controls: NavControls) => void,
  limit = 50
) {
  let browser: BrowserHistory | undefined;
  let entries: Entry[] = [];
  let cursor = -1;
  let sequence = 0;
  let restoring: Promise<void> | undefined;
  const session = Math.random().toString(36).slice(2);

  function notify() {
    changed({ canBack: cursor > 0, canForward: cursor + 1 < entries.length });
  }

  // Keep queries and item details in this window. Native history only needs an opaque cursor.
  function write(method: 'replaceState' | 'pushState') {
    if (!browser || cursor < 0) return;
    const { id, snapshot } = entries[cursor];
    try {
      browser[method]({ ...browser.state, wzyrmNav: { session, id } }, '', navHash(snapshot.activeNav));
    } catch {
      browser = undefined;
    }
  }

  function reset(port = browser) {
    browser = port;
    restoring = undefined;
    entries = [{ id: ++sequence, snapshot: capture() }];
    cursor = 0;
    write('replaceState');
    notify();
  }

  function saveDeparture(snapshot: NavSnapshot) {
    const entry = entries[cursor];
    // Keep a preview's IDs if traversal interrupts the request to reopen it.
    entry.snapshot = restoring
      ? { ...entry.snapshot, scrollTop: snapshot.scrollTop, following: snapshot.following }
      : snapshot;
    restoring = undefined;
  }

  function push(before: NavSnapshot) {
    const snapshot = capture();
    if (cursor < 0) return reset();
    if (sameDestination(before, snapshot)) return;
    saveDeparture(before);
    entries.splice(cursor + 1, Infinity, { id: ++sequence, snapshot });
    if (entries.length > limit) entries.shift();
    cursor = entries.length - 1;
    write('pushState');
    notify();
  }

  function travel(index: number) {
    saveDeparture(capture());
    cursor = index;
    notify();
    const pending = restore(entries[index].snapshot);
    if (pending instanceof Promise) {
      restoring = pending;
      void pending.finally(() => {
        if (restoring === pending) restoring = undefined;
      });
    }
  }

  function go(delta: -1 | 1) {
    const index = cursor + delta;
    if (!entries[index]) return false;
    if (browser) {
      try {
        browser.go(delta);
        return true;
      } catch {
        browser = undefined;
      }
    }
    travel(index);
    return true;
  }

  function pop(state: unknown) {
    const marker = (state as { wzyrmNav?: { session: string; id: number } } | null)?.wzyrmNav;
    if (!browser || marker?.session !== session) return;
    const index = entries.findIndex((entry) => entry.id === marker.id);
    if (index < 0 || index === cursor) return;
    travel(index);
    // A channel can be renamed or removed while its browser entry is inactive.
    if (typeof location !== 'undefined' && location.hash !== navHash(entries[index].snapshot.activeNav)) {
      write('replaceState');
    }
  }

  function rewrite(map: (snapshot: NavSnapshot) => NavSnapshot) {
    const active = entries[cursor]?.snapshot.activeNav;
    for (const entry of entries) entry.snapshot = map(entry.snapshot);
    if (active && navHash(active) !== navHash(entries[cursor].snapshot.activeNav)) write('replaceState');
  }

  return { reset, push, go, pop, rewrite, get current() { return entries[cursor]?.snapshot; } };
}
