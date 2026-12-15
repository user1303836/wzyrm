import type { IconName } from '../components/Icon.svelte';
import type { Item, NavTarget, TypeFilter } from './types';
import { matchedAttachments } from './tags.ts';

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
