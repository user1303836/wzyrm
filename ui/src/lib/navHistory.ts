import { buildPresetDateFilter, type DateFilterValue } from './dateFilter.ts';
import { sheetPreferences, sheetStorageKey, type SheetPreferences } from './contactSheet.ts';
import { filesStorageKey, readFileSort, type FileColumn, type FileSort } from './filesView.ts';
import { fileLensTypes, filterQuery, readSavedViewMode, viewModeStorageKey, type ViewMode } from './workspace.ts';
import type { LibraryHistory } from './library';
import type { MediaPiece, Quote } from './pieces';
import type { GlobalLens, GridDensity, ImageSignature, NavTarget, SavedView, SavedViewState, SearchSort, TypeFilter } from './types';

export interface QuickFindState {
  open: true;
  query: string;
  literal?: boolean;
  visual?: { name: string; source: string | ImageSignature };
  scope: string | null;
  highlightedId: string | null;
  attachmentId?: string;
  grid?: boolean;
  resultCount?: number;
}

export interface WorkspaceState {
  viewMode: ViewMode;
  typeFilter: TypeFilter;
  dateFilter: DateFilterValue | null;
  sort: SearchSort;
  gridDensity: GridDensity;
  sheet: SheetPreferences;
  filesSort: FileSort;
  library?: LibraryHistory;
}

export type TabGroupMode = 'chronological' | 'site' | 'tag' | 'type';

export interface TabDumpHistory {
  selectedTabIds?: string[];
  tabDumpView?: {
    filterText: string;
    groupBy: TabGroupMode;
    mode: 'list' | 'grid';
    destinationId: string;
    scrollTop: number;
  };
}

export interface NavSnapshot extends WorkspaceState, TabDumpHistory {
  activeNav: NavTarget;
  recoveryKey?: string;
  scrollTop: number;
  anchor?: { id: string; offset: number };
  anchorFallback?: { id: string; offset: number };
  following?: boolean;
  focusedItemId: string | null;
  quickFind?: QuickFindState;
  readerLinkId?: string;
  lightboxAttachmentId?: string;
  compareId?: string | null;
  overlayItemId?: string;
  readerQuote?: Quote;
  piece?: MediaPiece;
  activeTabDumpId?: string;
  activeArenaItemId?: string;
  arenaSlug?: string;
  arenaFocusId?: string;
}

export type StreamReadingPosition = Pick<NavSnapshot, 'scrollTop' | 'anchor' | 'anchorFallback'>;

export function recordStreamReadingPosition(
  positions: Map<string, StreamReadingPosition>,
  snapshot: NavSnapshot | null,
  channelId: string | undefined,
  opts: { active: boolean; hasNewer: boolean; atBottom: boolean }
) {
  if (!opts.active || !channelId || !snapshot || snapshot.activeNav.kind !== 'channel' || snapshot.activeNav.threadId ||
      snapshot.viewMode !== 'stream' || snapshot.typeFilter !== 'all' || snapshot.dateFilter || snapshot.sort !== 'newest') return;
  if (!opts.hasNewer && opts.atBottom) positions.delete(channelId);
  else positions.set(channelId, {
    scrollTop: snapshot.scrollTop,
    anchor: snapshot.anchor,
    ...(snapshot.anchorFallback ? { anchorFallback: snapshot.anchorFallback } : {})
  });
}

export function workspaceState(
  nav: NavTarget,
  defaultMode: WorkspaceState['viewMode'] = 'stream',
  library?: string | null,
  useSavedMode = true
): WorkspaceState {
  const saved = nav.kind === 'view' ? nav.view.view_state : undefined;
  const date = saved?.date_filter;
  const lens = nav.kind === 'lens' ? nav.lens : null;
  const gridDensity = saved?.grid_density ?? 'standard';
  let sheet = null, files = null, savedModes = null;
  if (library !== undefined) {
    try {
      sheet = localStorage.getItem(sheetStorageKey(library));
      files = localStorage.getItem(filesStorageKey(library));
      if (useSavedMode && nav.kind !== 'view') savedModes = localStorage.getItem(viewModeStorageKey(library));
    } catch {}
  }
  const rememberedMode = readSavedViewMode(savedModes, nav);
  const savedFilesSort = saved?.files_sort ?? (
    saved?.view_mode === 'list' && saved.sort === 'oldest' ? { key: 'saved' as const, dir: 'asc' as const } :
    saved?.view_mode === 'list' && saved.sort === 'newest' ? { key: 'saved' as const, dir: 'desc' as const } :
    undefined
  );
  return {
    viewMode: saved?.view_mode ?? rememberedMode ?? (lens === 'media' ? 'grid' : lens === 'file' ? 'list' : defaultMode),
    typeFilter: saved?.type_filter ?? 'all',
    dateFilter: date?.preset ? buildPresetDateFilter(date.preset) : date ?? null,
    sort: saved?.sort ?? 'newest',
    gridDensity,
    sheet: sheetPreferences(sheet, gridDensity, saved),
    ...(saved?.files_filter && { library: { rows: 0, ...saved.files_filter } }),
    filesSort: readFileSort(files, savedFilesSort)
  };
}

export type PinSortChoice = SearchSort | 'column';

export function listColumnSortLabel(sort: FileSort): string {
  return `${sort.column} (${sort.direction === 'asc' ? 'ascending' : 'descending'})`;
}

export function pinViewDefaults(
  workspace: WorkspaceState | undefined,
  search: string,
  grid: boolean
): { mode: ViewMode; sort: PinSortChoice; density: GridDensity; includeFilters: boolean } {
  const mode: ViewMode = search ? (grid ? 'grid' : 'stream') : workspace?.viewMode ?? 'stream';
  let sort: PinSortChoice;
  if (search) {
    sort = 'relevance';
  } else if (workspace?.viewMode === 'list') {
    sort = workspace.filesSort.column === 'Saved'
      ? (workspace.filesSort.direction === 'asc' ? 'oldest' : 'newest')
      : 'column';
  } else {
    sort = workspace?.sort ?? 'newest';
  }
  return {
    mode,
    sort,
    density: workspace?.gridDensity ?? 'standard',
    includeFilters: !search
  };
}

export function pinnedViewState(
  base: WorkspaceState,
  opts: { viewMode: ViewMode; sort: PinSortChoice; gridDensity: GridDensity; includeFilters: boolean }
): SavedViewState {
  const sheet = opts.gridDensity === base.gridDensity
    ? base.sheet
    : { ...base.sheet, size: sheetPreferences(null, opts.gridDensity).size };
  const sort: SearchSort = opts.sort === 'column' ? base.sort : opts.sort;
  let filesSort: FileSort = base.filesSort;
  if (opts.viewMode === 'list') {
    if (opts.sort === 'column') filesSort = base.filesSort;
    else if (opts.sort === 'oldest') filesSort = { column: 'Saved', direction: 'asc' };
    else filesSort = { column: 'Saved', direction: 'desc' };
  }
  return savedViewState({
    library: opts.includeFilters ? base.library : undefined,
    sheet,
    filesSort,
    viewMode: opts.viewMode,
    sort,
    gridDensity: opts.gridDensity,
    typeFilter: opts.includeFilters ? base.typeFilter : 'all',
    dateFilter: opts.includeFilters ? base.dateFilter : null
  });
}

export function savedViewState({ viewMode, typeFilter, dateFilter, sort, gridDensity, sheet, filesSort, library }: WorkspaceState): SavedViewState {
  const filename = library?.filename?.trim() || undefined;
  const extension = library?.extension ?? undefined;
  // These exact kinds are already in the saved query. Older hubs only accept the combined file filter here.
  const type = typeFilter === 'document' || typeFilter === 'other' ? 'all' : typeFilter;
  return {
    view_mode: viewMode, type_filter: type, date_filter: dateFilter ?? undefined, sort, grid_density: gridDensity,
    contact_layout: sheet.layout, contact_spacing: sheet.spacing, tile_size: sheet.size,
    group_by_date: sheet.groupByDate, stack_duplicates: sheet.stackDuplicates,
    ...(viewMode === 'list' && (filename || extension !== undefined) && { files_filter: { filename, extension } }),
    files_sort: { key: filesSort.column.toLowerCase() as Lowercase<FileColumn>, dir: filesSort.direction }
  };
}

export function workspaceQuery(nav: NavTarget): string {
  switch (nav.kind) {
    case 'channel': return nav.threadId ? '' : `in:#${nav.slug}`;
    case 'tag': return `tag:${/\s/.test(nav.tag) ? `"${nav.tag}"` : nav.tag}`;
    case 'view': return nav.view.query;
    case 'lens': return {
      everything: '*', recent: '', pinned: 'pinned:true', file: 'type:' + fileLensTypes,
      media: 'type:media', link: 'type:link', audio: 'type:audio'
    }[nav.lens];
  }
}

export function savedViewQuery(nav: NavTarget, type: TypeFilter = 'all'): string {
  const base = workspaceQuery(nav);
  if (!base) return '';
  // savedViewState collapses document/other to 'all' (hubs only store combined file in type_filter),
  // so keep those exact file-lens kinds in the query while storing removable type & date filters
  // once in structured view_state.
  if (type === 'document' || type === 'other') return filterQuery(nav, type);
  return base;
}

export function draftSavedView(
  nav: NavTarget,
  title: string,
  typeFilter: TypeFilter,
  typeLabel?: string,
  dateLabel?: string
): { name: string; query: string } | null {
  const query = savedViewQuery(nav, typeFilter);
  if (!query) return null;
  const name = [
    nav.kind === 'tag' ? `Tag ${nav.tag}` : title,
    typeFilter === 'all' ? '' : typeLabel,
    dateLabel
  ].filter(Boolean).join(' · ');
  return { name, query };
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
    a.sheet.layout === b.sheet.layout && a.sheet.spacing === b.sheet.spacing && a.sheet.size === b.sheet.size &&
    a.sheet.groupByDate === b.sheet.groupByDate && a.sheet.stackDuplicates === b.sheet.stackDuplicates &&
    a.filesSort.column === b.filesSort.column && a.filesSort.direction === b.filesSort.direction &&
    x?.mode === y?.mode && x?.from === y?.from && x?.to === y?.to && x?.preset === y?.preset;
}

function sameDestination(a: NavSnapshot, b: NavSnapshot) {
  return sameWorkspace(a, b) && a.focusedItemId === b.focusedItemId &&
    a.readerLinkId === b.readerLinkId && a.lightboxAttachmentId === b.lightboxAttachmentId && a.compareId === b.compareId &&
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
      ? {
          ...entry.snapshot,
          scrollTop: snapshot.scrollTop,
          following: snapshot.following,
          ...(snapshot.anchor !== undefined || entry.snapshot.anchor !== undefined ? { anchor: snapshot.anchor } : {}),
          ...(snapshot.anchorFallback !== undefined || entry.snapshot.anchorFallback !== undefined
            ? { anchorFallback: snapshot.anchorFallback }
            : {})
        }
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
