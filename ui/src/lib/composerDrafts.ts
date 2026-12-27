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
}

export interface DraftRecovery {
  drafts: UnsentDraft[];
  home?: Channel;
  separate?: boolean;
  resume: (draft?: Draft) => void;
  move: (draft: Draft, channel: Channel) => void;
  discard: (draft: Draft) => void;
}

const pendingKey = (nav: NavTarget) => nav.kind === 'channel' ? `pending:${nav.slug}` : pendingDefaultDraft;
const blocked = (draft: Draft): Capture => ({ draft, threadId: null });

export function createComposerDrafts(onTransfer?: Parameters<typeof createDrafts>[0]) {
  const pickedCapture = writable<Capture | undefined>();
  const recoveries = writable<UnsentDraft[]>([]);
  const missing = new Map<Draft, UnsentDraft>();
  const draftFor = createDrafts(onTransfer, { changed, recovering: draft => missing.has(draft) });
  const transferDrafts = new TransferDrafts();
  const parents = new WeakMap<Draft, { channelId: string; itemId?: string }>();
  let library: string | null = null;
  let index: ChannelIndex | undefined;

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
    recoveries.set([...missing.values()]);
  }

  function changed(draft: Draft) {
    if (!library || draft.libraryId !== library || !index) return;
    if (missing.has(draft)) {
      if (draft.hasContent && unavailable(draft.draftKey)) return;
      missing.delete(draft);
      if (get(pickedCapture)?.draft === draft) pickedCapture.set(undefined);
      recoveries.set([...missing.values()]);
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
    for (const draft of missing.keys()) changed(draft);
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
      detachReply(draft);
      if (current.threadId === threadId) resume(draft);
    }
  }

  function removedItems(ids: ReadonlySet<string>) {
    if (!library || !ids.size) return;
    const removed = (key: string) => key.startsWith('reply:') && ids.has(key.slice(6));
    for (const draft of draftFor.candidates(library, removed)) {
      const parent = parents.get(draft)?.itemId;
      if (removed(draft.draftKey) || (parent && ids.has(parent))) detachReply(draft);
    }
  }

  function detachReply(draft: Draft) {
    // Reply threads never appear in the sidebar. Only a confirmed deletion can orphan one.
    // A pending send can fail or a recording can finish after the drawer has closed.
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

  return { draftFor, transferDrafts, pickedCapture, recoveries, channelDraft, home, reply, pick, resume, selectNav,
    replaceChannels, mergeChannels, removedThread, removedItems, reset };
}
