import { get, writable } from 'svelte/store';
import { channelLabel, permanentDestination, type ChannelIndex } from './channels.ts';
import { createDrafts, pendingDefaultDraft, TransferDrafts, type Draft } from './drafts.ts';
import type { Channel, Item, NavTarget } from './types';

interface Capture {
  channelId?: string;
  threadId: string | null;
  draft: Draft;
  separate?: boolean;
}

export interface PickedReply {
  parentId: string;
  threadId: string | null;
  draft: Draft;
  separate: boolean;
}

interface ReplyTarget {
  itemId?: string;
  threadId?: string;
}

interface ChannelChange {
  libraryId: string | null;
  previous: Channel[];
  next: Channel[];
  channels: ChannelIndex;
  nav: NavTarget;
  current: Capture;
  ready: boolean;
}

export interface UnsentDraft {
  draft: Draft;
  from?: string;
  thread: boolean;
  restoredParent?: Item;
}

export interface DraftRecovery {
  drafts: UnsentDraft[];
  home?: Channel;
  separate?: boolean;
  resume: (draft?: Draft) => void;
  resumeInThread?: (draft: Draft, parent: Item) => void;
  move: (draft: Draft, channel: Channel) => void;
  discard: (draft: Draft) => void;
}

const pendingKey = (nav: NavTarget) => nav.kind === 'channel' ? `pending:${nav.slug}` : pendingDefaultDraft;
const blocked = (draft: Draft): Capture => ({ draft, threadId: null });

function parseOrphanReplyTarget(key: string): ReplyTarget | undefined {
  if (!key.startsWith('orphan:')) return undefined;
  const rest = key.slice(7);
  if (rest.startsWith('reply:')) {
    const id = rest.slice(6).split(':')[0];
    return id ? { itemId: id } : undefined;
  }
  if (rest.startsWith('thread:')) {
    const id = rest.slice(7).split(':')[0];
    return id ? { threadId: id } : undefined;
  }
  return undefined;
}

function matchesReplyTarget(target: ReplyTarget | undefined, item: Item): boolean {
  if (!target || item.deleted_at || item._queued) return false;
  if (target.itemId && target.itemId === item.id) return true;
  if (target.threadId && item.reply_thread_id === target.threadId) return true;
  return false;
}

export function partitionRecoveries(
  all: UnsentDraft[],
  activeReplyParentId: string | undefined,
  activeMainDraft: Draft
): { main: UnsentDraft[]; thread: UnsentDraft[] } {
  if (!activeReplyParentId || !all.length) return { main: all, thread: [] };
  const thread: UnsentDraft[] = [];
  const main: UnsentDraft[] = [];
  for (const row of all) {
    if (row.restoredParent?.id === activeReplyParentId) {
      thread.push(row);
      if (row.draft === activeMainDraft) main.push(row);
    } else {
      main.push(row);
    }
  }
  return { main, thread };
}

export function createComposerDrafts(onTransfer?: Parameters<typeof createDrafts>[0]) {
  const pickedCapture = writable<Capture | undefined>();
  const pickedReply = writable<PickedReply | undefined>();
  const recoveries = writable<UnsentDraft[]>([]);
  const missing = new Map<Draft, UnsentDraft>();
  const draftFor = createDrafts(onTransfer, { changed, recovering: draft => missing.has(draft) });
  const transferDrafts = new TransferDrafts();
  const parents = new WeakMap<Draft, { channelId: string; itemId?: string }>();
  const orphanTargets = new WeakMap<Draft, ReplyTarget>();
  let library: string | null = null;
  let index: ChannelIndex | undefined;

  function emitRecoveries() {
    recoveries.set([...missing.values()]);
  }

  function targetFor(draft: Draft): ReplyTarget | undefined {
    return orphanTargets.get(draft) ?? parseOrphanReplyTarget(draft.draftKey);
  }

  function channelDraft(id: string | null, nav: NavTarget, channel?: Channel | null) {
    const pending = pendingKey(nav);
    return draftFor(id, channel ? `channel:${channel.id}` : pending, pending);
  }

  function home(id: string | null, nav: NavTarget, channel?: Channel | null): Capture {
    const threadId = nav.kind === 'channel' ? nav.threadId ?? null : null;
    const draft = threadId ? draftFor(id, `thread:${threadId}`) : channelDraft(id, nav, channel);
    if (threadId && channel) parents.set(draft, { channelId: channel.id });
    return { channelId: channel?.id, threadId, draft };
  }

  function reply(id: string | null, parent: Item | null, threadId: string | null) {
    if (!parent) return null;
    const provisional = `reply:${parent.id}`;
    const draft = threadId ? draftFor(id, `thread:${threadId}`, provisional) : draftFor(id, provisional);
    parents.set(draft, { channelId: parent.channel_id, itemId: parent.id });
    return draft;
  }

  function pick(channel: Channel, current: Capture, base: Capture) {
    const recovering = missing.has(current.draft);
    const target = channel.id === base.channelId && !recovering ? base : {
      channelId: channel.id, threadId: null, draft: draftFor(current.draft.libraryId, `channel:${channel.id}`)
    };
    const draft = transferDrafts.redirect(current.draft, target.draft, recovering ? channel : undefined);
    pickedCapture.set({ ...target, draft, separate: draft !== target.draft && target.draft.hasContent });
  }

  function resume(draft?: Draft) {
    pickedCapture.set(draft && missing.has(draft) ? blocked(draft) : undefined);
  }

  function clearReplyPick() {
    if (get(pickedReply)) pickedReply.set(undefined);
  }

  function resumeReply(draft: Draft, parent: Item, threadId: string | null = parent.reply_thread_id ?? null) {
    if (!missing.has(draft)) return false;
    if (get(pickedCapture)?.draft === draft) pickedCapture.set(undefined);
    const target = reply(draft.libraryId, parent, threadId);
    if (!target) return false;
    const channel = index?.resolve(parent.channel_id, parent.channel_slug);
    const replyMeta = { threadId, replyTo: { id: parent.id, title: (parent.body || 'Reply thread').slice(0, 48) } };
    const active = transferDrafts.redirect(draft, target, channel, replyMeta);
    if (active === target) {
      if (get(pickedReply)?.draft === draft) pickedReply.set(undefined);
      return true;
    }
    pickedReply.set({ parentId: parent.id, threadId, draft: active, separate: target.hasContent });
    return true;
  }

  function selectNav(key?: string) {
    resume(key ? Array.from(missing.keys()).find(d => d.draftKey === key) : undefined);
  }

  function unavailable(key: string) {
    return key.startsWith('orphan:') || (key.startsWith('channel:') && !index?.resolve(key.slice(8)));
  }

  function keep(draft: Draft, from?: Channel, thread = false) {
    if (!draft.hasContent || draft.libraryId !== library || missing.has(draft)) return;
    if (!unavailable(draft.draftKey)) draftFor.detach(draft);
    missing.set(draft, { draft, thread: thread || /^orphan:(thread|reply):/.test(draft.draftKey),
      from: from && channelLabel(from) });
    emitRecoveries();
  }

  function changed(draft: Draft) {
    if (!library || draft.libraryId !== library || !index) return;
    if (missing.has(draft)) {
      if (draft.hasContent && unavailable(draft.draftKey)) return;
      missing.delete(draft);
      if (get(pickedCapture)?.draft === draft) pickedCapture.set(undefined);
      if (get(pickedReply)?.draft === draft) pickedReply.set(undefined);
      emitRecoveries();
    } else {
      const parent = parents.get(draft);
      const owner = parent?.channelId ?? draft.editingChannel;
      if (unavailable(draft.draftKey) || (owner && !index.resolve(owner))) keep(draft, undefined, !!parent);
    }
  }

  function scan(previous: Channel[]) {
    if (!library || !index) return;
    const removedThreads = new Map<string, Channel>();
    for (const channel of previous) {
      if (index.resolve(channel.id)) continue;
      for (const thread of channel.threads ?? []) removedThreads.set('thread:' + thread.id, channel);
    }
    let updatedRestored = false;
    for (const [draft, row] of missing) {
      if (row.restoredParent) {
        if (!index.resolve(row.restoredParent.channel_id)) {
          missing.set(draft, { ...row, restoredParent: undefined });
          if (get(pickedReply)?.parentId === row.restoredParent.id) pickedReply.set(undefined);
          updatedRestored = true;
        } else {
          const mapped = index.item(row.restoredParent);
          if (mapped !== row.restoredParent) {
            missing.set(draft, { ...row, restoredParent: mapped });
            updatedRestored = true;
          }
        }
      }
      changed(draft);
    }
    if (updatedRestored) emitRecoveries();
    for (const draft of draftFor.candidates(library, key => unavailable(key) || removedThreads.has(key))) {
      const key = draft.draftKey;
      const parent = parents.get(draft);
      const owner = parent?.channelId ?? draft.editingChannel;
      if (removedThreads.has(key)) {
        keep(draft, removedThreads.get(key), true);
      } else if (owner && !index.resolve(owner)) {
        keep(draft, previous.find(ch => ch.id === owner), !!parent);
      } else if (unavailable(key)) {
        keep(draft, previous.find(ch => ch.id === key.slice(8)));
      }
    }
  }

  function reset() {
    library = null;
    index = undefined;
    missing.clear();
    recoveries.set([]);
    pickedCapture.set(undefined);
    pickedReply.set(undefined);
  }

  function replaceChannels({ libraryId, previous, next, channels, nav, current, ready }: ChannelChange) {
    if (library !== libraryId) reset();
    library = libraryId;
    if (!ready) return;
    index = channels;
    const removed = current.channelId && !index.resolve(current.channelId);
    if (removed) {
      const source = previous.find(ch => ch.id === current.channelId);
      keep(current.draft, source, !!current.threadId);
      resume(current.draft);
    } else if (nav.kind !== 'channel' && current.channelId && current.channelId !== permanentDestination(next)?.id &&
        !get(pickedCapture) && current.draft.hasWork) {
      pickedCapture.set(current);
    }
    scan(previous);
  }

  function removedThread(threadId: string, current: Capture) {
    if (!library) return;
    const key = 'thread:' + threadId;
    for (const draft of draftFor.candidates(library, k => k === key)) {
      if (draft.draftKey !== key) continue;
      detachReply(draft, { threadId });
      if (current.threadId === threadId) resume(draft);
    }
    let dirty = false;
    for (const [draft, row] of missing) {
      const target = targetFor(draft);
      if (target?.threadId === threadId || row.restoredParent?.reply_thread_id === threadId) {
        orphanTargets.set(draft, { threadId });
        if (row.restoredParent) {
          missing.set(draft, { ...row, restoredParent: undefined });
          dirty = true;
        }
      }
    }
    if (get(pickedReply)?.threadId === threadId) pickedReply.set(undefined);
    if (dirty) emitRecoveries();
  }

  function removedItems(ids: ReadonlySet<string>) {
    if (!library || !ids.size) return;
    const removed = (key: string) => key.startsWith('reply:') && ids.has(key.slice(6));
    for (const draft of draftFor.candidates(library, removed)) {
      const parent = parents.get(draft)?.itemId;
      if (removed(draft.draftKey) || (parent && ids.has(parent))) {
        const itemId = parent ?? (draft.draftKey.startsWith('reply:') ? draft.draftKey.slice(6) : undefined);
        const threadId = draft.draftKey.startsWith('thread:') ? draft.draftKey.slice(7) : undefined;
        detachReply(draft, { itemId, threadId });
      }
    }
    let dirty = false;
    for (const [draft, row] of missing) {
      if (row.restoredParent && ids.has(row.restoredParent.id)) {
        missing.set(draft, { ...row, restoredParent: undefined });
        dirty = true;
      }
    }
    const activeReply = get(pickedReply);
    if (activeReply && ids.has(activeReply.parentId)) pickedReply.set(undefined);
    if (dirty) emitRecoveries();
  }

  function observeLiveItems(liveItems: Iterable<Item>) {
    if (!library || !missing.size) return;
    let dirty = false;
    for (const raw of liveItems) {
      if (!raw?.id || raw.deleted_at || raw._queued) continue;
      if (index && !index.resolve(raw.channel_id, raw.channel_slug)) continue;
      const item = index ? index.item(raw) : raw;
      for (const [draft, row] of missing) {
        if (!row.thread) continue;
        if (!matchesReplyTarget(targetFor(draft), item)) continue;
        if (row.restoredParent !== item) {
          missing.set(draft, { ...row, restoredParent: item });
          dirty = true;
        }
      }
    }
    if (dirty) emitRecoveries();
  }

  function detachReply(draft: Draft, target?: ReplyTarget) {
    // Reply threads never appear in the sidebar. Only a confirmed deletion can orphan one.
    // A pending send can fail or a recording can finish after the drawer has closed.
    const resolved = target ?? {
      itemId: draft.draftKey.startsWith('reply:') ? draft.draftKey.slice(6) : parents.get(draft)?.itemId,
      threadId: draft.draftKey.startsWith('thread:') ? draft.draftKey.slice(7) : undefined
    };
    if (resolved.itemId || resolved.threadId) orphanTargets.set(draft, resolved);
    draftFor.detach(draft);
    keep(draft, undefined, true);
  }

  function mergeChannels(id: string, channels: ChannelIndex) {
    const moved = draftFor.mergeChannels(id, channels);
    for (const { from, to } of moved) {
      if (from) transferDrafts.remapDraft(from, to);
    }
    const picked = get(pickedCapture);
    if (picked?.channelId && channels.remappedIds.has(picked.channelId)) {
      const channelId = channels.resolveId(picked.channelId);
      const draft = picked.draft.draftKey === 'channel:' + picked.channelId
        ? draftFor(id, 'channel:' + channelId) : picked.draft;
      pickedCapture.set({ ...picked, channelId, draft });
    }
  }

  return { draftFor, transferDrafts, pickedCapture, pickedReply, recoveries, channelDraft, home, reply, pick, resume,
    resumeReply, clearReplyPick, selectNav, replaceChannels, mergeChannels, removedThread, removedItems,
    observeLiveItems, reset };
}
