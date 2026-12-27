import type { IconName } from '../components/Icon.svelte';
import type { Item, NavTarget, SemanticGridMode, TypeFilter } from './types';
import { matchedAttachments } from './tags.ts';

export type ViewMode = 'stream' | 'grid' | 'list' | 'semantic';

export function semanticSliceKeyFor(
  nav: NavTarget,
  typeFilter: TypeFilter,
  dateKey: string,
  mode: SemanticGridMode
): string {
  const base = nav.kind === 'channel'
    ? `ch:${nav.slug}:${nav.threadId ?? ''}`
    : nav.kind === 'lens'
      ? `lens:${nav.lens}`
      : nav.kind === 'tag'
        ? `tag:${nav.tag}`
        : `view:${nav.view.id}:${nav.view.query}`;
  return [base, typeFilter, dateKey, mode].join('|');
}

export const viewModeStorageKey = (library: string | null) => `wzyrm_view_modes_v1:${library ?? 'local'}`;

export function allowedViewModes(nav: NavTarget): ViewMode[] {
  if (nav.kind === 'lens' && nav.lens === 'audio') return ['stream'];
  if ((nav.kind === 'lens' && nav.lens === 'file') ||
      (nav.kind === 'view' && nav.view.view_state?.view_mode === 'list')) {
    return ['stream', 'grid', 'list', 'semantic'];
  }
  return ['stream', 'grid', 'semantic'];
}

export function navViewModeKey(nav: NavTarget): string | null {
  if (nav.kind === 'channel') return nav.threadId ? `ch:${nav.slug}:th:${nav.threadId}` : `ch:${nav.slug}`;
  if (nav.kind === 'lens') return nav.lens === 'audio' ? null : `lens:${nav.lens}`;
  if (nav.kind === 'tag') return `tag:${nav.tag}`;
  return null;
}

function parseSavedViewModes(raw: string | null): Record<string, ViewMode> {
  if (!raw) return {};
  try {
    const parsed = JSON.parse(raw);
    if (!parsed || typeof parsed !== 'object' || Array.isArray(parsed)) return {};
    const out: Record<string, ViewMode> = {};
    for (const [key, val] of Object.entries(parsed)) {
      if (val === 'stream' || val === 'grid' || val === 'list' || val === 'semantic') {
        out[key] = val;
      }
    }
    return out;
  } catch {
    return {};
  }
}

export function readSavedViewMode(raw: string | null, nav: NavTarget): ViewMode | undefined {
  const key = navViewModeKey(nav);
  if (!key) return undefined;
  const mode = parseSavedViewModes(raw)[key];
  return mode && allowedViewModes(nav).includes(mode) ? mode : undefined;
}

export function writeSavedViewMode(raw: string | null, nav: NavTarget, mode: ViewMode): string | null {
  const key = navViewModeKey(nav);
  if (!key || !allowedViewModes(nav).includes(mode)) return raw;
  const map = parseSavedViewModes(raw);
  delete map[key];
  map[key] = mode;
  const keys = Object.keys(map);
  while (keys.length > 128) {
    delete map[keys.shift()!];
  }
  return JSON.stringify(map);
}

export function renameSavedViewMode(raw: string | null, oldSlug: string, newSlug: string): string | null {
  if (!raw || oldSlug === newSlug) return raw;
  return remapSavedViewModes(raw, new Map([[oldSlug, newSlug]])) ?? raw;
}

export function remapSavedViewModes(raw: string | null, slugMap: Map<string, string>): string | null {
  if (!raw || !slugMap.size) return null;
  const map = parseSavedViewModes(raw);
  let changed = false;
  const next: Record<string, ViewMode> = {};
  for (const [key, val] of Object.entries(map)) {
    const match = key.match(/^ch:([^:]+)(:th:.+)?$/);
    if (!match) {
      next[key] = val;
      continue;
    }
    const [, slug, threadSuffix] = match;
    const mapped = slugMap.get(slug) ?? slugMap.get(slug.toLowerCase());
    if (!mapped || mapped === slug) {
      next[key] = val;
      continue;
    }
    changed = true;
    const targetKey = `ch:${mapped}${threadSuffix ?? ''}`;
    // Preserve an explicit mode already stored for the target channel, while always migrating threads.
    if (threadSuffix || !(targetKey in map) && !(targetKey in next)) {
      next[targetKey] = val;
    }
  }
  return changed ? JSON.stringify(next) : null;
}

export const fileLensTypes = 'file,document,image,audio,video';

export const typeFilters = [
  { id: 'all', label: 'All', chip: 'All', icon: 'layers' },
  { id: 'image', label: 'Image', chip: 'Images', icon: 'image' },
  { id: 'video', label: 'Video', chip: 'Videos', icon: 'video' },
  { id: 'audio', label: 'Audio', chip: 'Audio', icon: 'music' },
  { id: 'link', label: 'Link', chip: 'Links', icon: 'link' },
  { id: 'file', label: 'File', chip: 'Files', icon: 'file' },
  { id: 'tab_dump', label: 'Dumps', chip: 'Dumps', icon: 'browser-tabs' },
  { id: 'note', label: 'Note', chip: 'Notes', icon: 'file-text' }
] as const;

export const fileTypeFilters = [
  { id: 'all', label: 'All', chip: 'All', icon: 'layers' },
  { id: 'image', label: 'Images', chip: 'Images', icon: 'image' },
  { id: 'video', label: 'Video', chip: 'Video', icon: 'video' },
  { id: 'audio', label: 'Audio', chip: 'Audio', icon: 'music' },
  { id: 'document', label: 'Documents', chip: 'Documents', icon: 'file-text' },
  { id: 'other', label: 'Other', chip: 'Other', icon: 'file' }
] as const;

export function fileTypeMatches(item: Item, type: TypeFilter) {
  if (type === 'all') return item;
  const kind = type === 'other' ? 'file' : type;
  const ids = matchedAttachments(item).filter(file => file.kind === kind).map(file => file.id);
  return { ...item, matched_attachment_ids: ids };
}

export function matchesType(item: Item, type: TypeFilter) {
  if (type === 'all') return true;
  if (type === 'tab_dump') return item.metadata?.kind === 'tab_dump';
  if (type === 'note') return !!item.body && !item.attachments?.length;
  if (type === 'link') return !!item.links?.length;
  if (type === 'other') return !!item.attachments?.some(({ kind }) => kind === 'file');
  return !!item.attachments?.some(({ kind }) => kind === type || (type === 'file' && kind === 'document'));
}

export function filterQuery(nav: NavTarget, type: TypeFilter, date?: string) {
  if ((nav.kind === 'channel' && nav.threadId) || (nav.kind === 'lens' && nav.lens === 'recent')) return '';
  const terms: string[] = [];
  let kind: string = type;
  if (nav.kind === 'channel') terms.push(`in:#${nav.slug}`);
  if (nav.kind === 'tag') terms.push(`tag:${/\s/.test(nav.tag) ? `"${nav.tag}"` : nav.tag}`);
  if (nav.kind === 'view') terms.push(nav.view.query);
  if (nav.kind === 'lens') {
    if (nav.lens === 'pinned') terms.push('pinned:true');
    if (type === 'all' && ['media', 'audio', 'link', 'file'].includes(nav.lens)) {
      kind = nav.lens === 'file' ? fileLensTypes : nav.lens;
    }
  }
  if (kind !== 'all') terms.push(`type:${kind === 'file' ? 'file,document' : kind === 'other' ? 'file' : kind}`);
  if (date) terms.push(date);
  return terms.join(' ');
}

export type UtilityId = 'pinned' | 'date' | 'thread' | 'tabs' | 'quiet' | 'inspector' | 'plugins';

export interface UtilityAction {
  id: UtilityId;
  label: string;
  icon: IconName;
  shortcut?: string;
  active: boolean;
  indicator?: boolean;
  popup?: 'menu' | 'dialog';
  expanded?: boolean;
}

export function utilityActions(state: {
  channel: boolean;
  pinned: boolean;
  pinCount: number;
  pinShortcut: string;
  quietShortcut: string;
  dateOpen: boolean;
  filteredByDate: boolean;
  threadOpen: boolean;
  tabsOpen: boolean;
  inspecting: boolean;
  plugins: boolean;
  pluginsOpen: boolean;
}): UtilityAction[] {
  const actions: UtilityAction[] = [
    { id: 'pinned', label: 'Pinned items', icon: 'pin', active: state.pinned,
      shortcut: state.pinShortcut, indicator: state.channel && state.pinCount > 0 },
    { id: 'date', label: 'Filter by date', icon: 'calendar', popup: 'dialog', expanded: state.dateOpen,
      active: state.dateOpen || state.filteredByDate, indicator: state.filteredByDate }
  ];
  if (state.channel) actions.push(
    { id: 'thread', label: 'New thread', icon: 'message-square-plus', active: state.threadOpen },
    { id: 'tabs', label: 'Dump browser tabs', icon: 'browser-tabs', popup: 'dialog', active: state.tabsOpen }
  );
  actions.push(
    { id: 'quiet', label: 'Quiet Mode', icon: 'fullscreen', active: false, shortcut: state.quietShortcut },
    { id: 'inspector', label: 'Inspector', icon: 'info', active: state.inspecting, shortcut: 'I' }
  );
  if (state.plugins) actions.push({
    id: 'plugins', label: 'Plugin actions', icon: 'plug', popup: 'menu', active: state.pluginsOpen
  });
  return actions;
}
