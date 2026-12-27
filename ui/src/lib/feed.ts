import type { Attachment, Item, NavTarget, TypeFilter } from './types';
import { matchesDateFilter, type ResolvedDateParams } from './dateFilter.ts';
import { taggedItem } from './tags.ts';
import { fromOtherDevice, type DeviceIdentity } from './transfers.ts';
import { matchesType } from './workspace.ts';

export interface FeedMatchContext {
  typeFilter: TypeFilter;
  dateFilter: Pick<ResolvedDateParams, 'after' | 'before'> | null;
  activeChannelId?: string;
  device: DeviceIdentity;
}

export function matchFeedItem(
  it: Item,
  nav: Exclude<NavTarget, { kind: 'view' }>,
  ctx: FeedMatchContext
): Item | null {
  if (!matchesType(it, ctx.typeFilter)) return null;
  if (!matchesDateFilter(it.created_at, ctx.dateFilter)) return null;
  if (nav.kind === 'channel') {
    return (it.channel_slug === nav.slug || it.channel_id === ctx.activeChannelId) &&
      (it.thread_id ?? null) === (nav.threadId ?? null) ? it : null;
  }
  if (nav.kind === 'tag') {
    const kinds = ctx.typeFilter === 'file' ? ['document', 'file']
      : ['image', 'video', 'audio'].includes(ctx.typeFilter) ? [ctx.typeFilter] : [];
    return taggedItem(it, [nav.tag], kinds);
  }
  const archivedBlock = Boolean(it.thread_id && it.actor_id === 'system:arena');
  switch (nav.lens) {
    case 'everything': return !archivedBlock ? it : null;
    case 'recent': return !archivedBlock && fromOtherDevice(it.source_device, it.actor_id, ctx.device) ? it : null;
    case 'pinned': return it.pinned ? it : null;
    case 'media': return it.attachments?.some((a) => a.kind === 'image' || a.kind === 'video') ? it : null;
    case 'audio': return it.attachments?.some((a) => a.kind === 'audio') ? it : null;
    case 'file': return it.attachments?.length ? it : null;
    case 'link': return it.links?.length ? it : null;
  }
}

function standalone(item: Item) {
  return !item.pinned && !item.expires_at && !item._queued && !item.reply_thread_id && !item.reply_count &&
    item.metadata?.kind !== 'tab_dump';
}

function importMetaOf(item: Item): Record<string, unknown> | null {
  const raw = item.metadata?.import;
  return raw && typeof raw === 'object' && !Array.isArray(raw) ? (raw as Record<string, unknown>) : null;
}

export function continuesCapture(previous: Item | undefined, current: Item): boolean {
  if (!previous || !standalone(previous) || !standalone(current)) return false;
  if (previous.channel_id !== current.channel_id || (previous.thread_id ?? null) !== (current.thread_id ?? null) ||
      previous.author_kind !== current.author_kind || previous.author_name !== current.author_name ||
      previous.actor_id !== current.actor_id) return false;
  const device = current.source_device?.trim().toLowerCase() ?? '';
  const prevDevice = previous.source_device?.trim().toLowerCase() ?? '';
  if (device || prevDevice) {
    if (!device || device !== prevDevice) return false;
  } else {
    const prevImp = importMetaOf(previous);
    const curImp = importMetaOf(current);
    if (!prevImp || !curImp || curImp.reply_to) return false;
    if ((prevImp.author_id ?? '') !== (curImp.author_id ?? '')) return false;
  }
  const before = new Date(previous.created_at);
  const now = new Date(current.created_at);
  const gap = now.getTime() - before.getTime();
  return gap >= 0 && gap <= 5 * 60_000 && before.toDateString() === now.toDateString();
}

type AttachmentGroup = { kind: 'image' | 'video' | 'audio' | 'file'; files: Attachment[] };

export function streamGroups(files: Attachment[]): AttachmentGroup[] {
  const groups: AttachmentGroup[] = [];
  const ordered = files.some(file => file.metadata?.source_position);
  for (const file of files) {
    const kind = file.kind === 'document' ? 'file' : file.kind;
    const previous = ordered ? groups.at(-1) : groups.find(group => group.kind === kind);
    if (previous?.kind === kind) previous.files.push(file);
    else groups.push({ kind, files: [file] });
  }
  if (!ordered) {
    const rank = { image: 0, video: 1, audio: 2, file: 3 };
    groups.sort((a, b) => rank[a.kind] - rank[b.kind]);
  }
  return groups;
}

export function selectAttachmentClick(
  event: MouseEvent, file: Attachment, scope: Attachment[],
  toggle?: (file: Attachment) => void,
  range?: (file: Attachment, scope: Attachment[]) => void,
  checkbox = false
) {
  if (event.shiftKey && range) range(file, scope);
  else if (toggle && (checkbox || event.metaKey || event.ctrlKey)) toggle(file);
  else return false;
  event.preventDefault();
  event.stopPropagation();
  return true;
}

// Both values come from the JSON API. Avoid serializing entire articles and waveforms on every refresh.
export function sameFeedData(a: unknown, b: unknown, depth = 0): boolean {
  if (a === b) return true;
  if (!a || !b || typeof a !== 'object' || typeof b !== 'object' || depth >= 64) return false;
  if (Array.isArray(a)) {
    if (!Array.isArray(b) || a.length !== b.length) return false;
    for (let i = 0; i < a.length; i++) {
      if (!sameFeedData(a[i], b[i], depth + 1)) return false;
    }
    return true;
  }
  if (Array.isArray(b)) return false;
  const left = a as Record<string, unknown>;
  const right = b as Record<string, unknown>;
  const keys = Object.keys(left);
  if (keys.length !== Object.keys(right).length) return false;
  for (const key of keys) {
    if (!Object.hasOwn(right, key) || !sameFeedData(left[key], right[key], depth + 1)) return false;
  }
  return true;
}
