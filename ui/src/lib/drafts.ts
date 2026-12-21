import { get, writable, type Writable } from 'svelte/store';
import { captureFiles, newCapture } from './capture.ts';
import type { ChannelIndex } from './channels';
import { removeOfflineDrop, reviseRejectedDrop, stageOfflineDrops, transferFiles } from './offline.ts';
import { planPosts, type CapturePost, type SavePosts } from './stagedFiles.ts';
import type { Channel, QueuedDrop } from './types';

type TransferChanged = (drop: QueuedDrop, keptMemo: boolean) => void;

export const draftLimit = 32;
export const draftTextLimit = 64 * 1024;
// v0.3.0 stored work typed before bootstrap under this key, even on renamed hubs.
export const pendingDefaultDraft = 'pending:general';
const libraryTextLimit = 256 * 1024;

interface DraftValue {
  body: string;
  files: File[];
  split: boolean;
}

const empty = (body = ''): DraftValue => ({ body, files: [], split: false });
const storagePrefix = 'wzyrm_drafts_v1:';
const storageKey = (library: string) => storagePrefix + library;

function read(library: string): Map<string, string> {
  try {
    const rows = JSON.parse(localStorage.getItem(storageKey(library)) ?? '[]');
    if (Array.isArray(rows)) {
      return new Map(rows.slice(0, draftLimit).filter(row =>
        Array.isArray(row) && typeof row[0] === 'string' && typeof row[1] === 'string'));
    }
  } catch {}
  return new Map();
}

function limitDraftText(body: string) {
  if (body.length <= draftTextLimit) return body;
  const splitPair = body.codePointAt(draftTextLimit - 1)! > 0xffff;
  return body.slice(0, splitPair ? draftTextLimit - 1 : draftTextLimit);
}

type DraftWarning = 'conflict' | 'storage' | 'limit';

function write(library: string, key: string, body: string, expected: string): DraftWarning | null {
  const rows = read(library);
  const current = rows.get(key) ?? '';
  if (current === body) return null;
  if (current !== expected) return 'conflict';
  rows.delete(key);
  const next = body ? [[key, body]] : [];
  let remaining = libraryTextLimit - (next[0]?.[1].length ?? 0);
  for (const [id, text] of rows) {
    if (next.length === draftLimit) break;
    if (remaining < text.length) continue;
    next.push([id, text]);
    remaining -= text.length;
  }
  try {
    if (next.length) localStorage.setItem(storageKey(library), JSON.stringify(next));
    else localStorage.removeItem(storageKey(library));
    return null;
  } catch {
    return 'storage';
  }
}

function combine(before: DraftValue, after: DraftValue): DraftValue {
  return {
    body: [before.body, after.body].filter(Boolean).join('\n'),
    files: [...before.files, ...after.files],
    split: before.files.length ? before.split : after.split
  };
}

function mergeDraftBodies(parts: string[]): string {
  const unique: string[] = [];
  const seen = new Set<string>();
  for (const raw of parts) {
    const trimmed = raw.trim();
    if (!trimmed || seen.has(trimmed)) continue;
    seen.add(trimmed);
    unique.push(raw);
  }
  return limitDraftText(unique.join('\n\n'));
}

function mergeDraftFiles(lists: File[][]): File[] {
  const result: File[] = [];
  const seen = new Set<File>();
  for (const files of lists) {
    for (const file of files) {
      if (!seen.has(file)) {
        seen.add(file);
        result.push(file);
      }
    }
  }
  return result;
}

export class Draft {
  readonly warning = writable<DraftWarning | null>(null);
  private state: Writable<DraftValue>;
  private pending: { value: DraftValue; posts: CapturePost[]; failed: boolean; staged: boolean }[] = [];
  private editing?: QueuedDrop;
  private editingAllowedChannels = new Set<string>();
  private absorbedEditingIds: string[] = [];
  private flushing?: Promise<void>;
  private flushAgain = false;
  private flushKeptMemo = false;
  private changed = false;
  private onTransfer?: TransferChanged;
  private queuedPost?: CapturePost;
  private rejected?: CapturePost;
  private rejectedDrop?: QueuedDrop;
  private timer?: ReturnType<typeof setTimeout>;
  private stored: string;
  private subscribers = 0;
  private library: string | null;
  private key: string;

  constructor(library: string | null, key: string, onTransfer?: TransferChanged) {
    this.library = library;
    this.key = key;
    this.onTransfer = onTransfer;
    this.stored = library ? read(library).get(key) ?? '' : '';
    this.state = writable(empty(this.stored));
  }

  subscribe(run: (value: DraftValue) => void) {
    this.subscribers++;
    const unsubscribe = this.state.subscribe(run);
    return () => {
      unsubscribe();
      this.subscribers--;
      this.flush();
    };
  }

  get value() { return get(this.state); }
  get hasContent() {
    const { body, files } = this.value;
    return !!body || !!files.length;
  }
  get hasWork() { return this.hasContent || this.pending.length > 0 || !!this.editing; }

  owns(id: string) {
    return this.editing?.id === id || this.pending.some(entry => entry.posts[0].transferId === id);
  }

  recover(drop: QueuedDrop) {
    this.editing = drop;
    this.state.set({ body: drop.body, files: transferFiles(drop), split: !!drop.split });
    this.flush();
  }

  keepMemo(file: File, channel?: Pick<Channel, 'id' | 'slug'>) {
    if (!this.editing) {
      this.editing = {
        ...newCapture({
          libraryId: this.library, channel: channel ?? { id: '', slug: '' },
          threadId: this.key.startsWith('thread:') ? this.key.slice(7) : null,
          replyTo: this.key.startsWith('reply:') ? { id: this.key.slice(6), title: 'Reply thread' } : undefined
        }, this.value),
        state: 'editing'
      };
    }
    this.set({ ...this.value, files: [...this.value.files, file] });
    return this.flush(true);
  }

  discard(id: string) {
    if (this.editing?.id !== id) return;
    this.editing = undefined;
    this.editingAllowedChannels.clear();
    this.absorbedEditingIds = [];
    this.changed = false;
    this.state.set(empty());
    this.flush();
  }

  get canEvict() {
    if (this.subscribers || this.pending.length || this.editing) return false;
    const { body, files } = this.value;
    return !files.length && (!body || body === this.stored) && !get(this.warning);
  }

  // A reply composer can be open before the server creates its thread.
  identify(library: string, key: string) {
    const previous = this.key;
    const saved = this.stored;
    const draft = this.pending.length || this.editing ? this : new Draft(library, key, this.onTransfer);
    if (draft === this) {
      this.library = library;
      this.key = key;
      this.stored = read(library).get(key) ?? '';
      if (this.editing) this.changed = true;
    } else {
      clearTimeout(this.timer);
      this.library = null;
      if (this.hasContent) draft.set(combine(draft.value, this.value));
    }
    draft.flush();
    if (saved && draft.stored === draft.persistedBody()) write(library, previous, '', saved);
    return draft;
  }

  set(value: DraftValue) {
    if (this.rejected && ((!value.body.trim() && !value.files.length) ||
        this.rejected.files.length !== value.files.length ||
        this.rejected.files.some((file, i) => value.files[i] !== file))) this.rejected = undefined;
    if (!this.rejected) this.rejectedDrop = undefined;
    this.queuedPost = undefined;
    this.changed = !!this.editing;
    if (value.files.length < 2) value.split = false;
    this.state.set(value);
    clearTimeout(this.timer);
    this.timer = setTimeout(() => this.flush(), 200);
  }

  corrects(post: CapturePost) {
    return this.rejected === post;
  }

  forgetRejection(post: CapturePost) {
    if (this.rejected === post) {
      this.rejected = undefined;
      this.rejectedDrop = undefined;
    }
  }

  storedInTransfers(post: CapturePost, drop: QueuedDrop) {
    if (this.pending.length && !drop.memoryOnly) this.queuedPost ??= post;
    if (this.pending.length === 1 && this.pending[0].posts.length === 1 && !this.hasContent) this.rejectedDrop = drop;
  }

  get unsafeToClose() {
    return !!(get(this.warning) && this.value.body) ||
      !!(this.rejected && this.rejectedDrop && this.value.body.trim() !== this.rejectedDrop.body);
  }

  staged(posts: CapturePost[]) {
    const entry = this.pending.find(entry => entry.posts === posts);
    if (entry) {
      entry.staged = true;
      this.flush();
    }
  }

  private persistedBody() {
    const { body } = this.value;
    // A second text-only copy after reload could be sent without its queued files.
    if (this.rejected && this.rejectedDrop && !this.rejectedDrop.memoryOnly && !this.pending.length) return '';
    if (!this.pending.length && this.queuedPost && body.trim() === this.queuedPost.body) return '';
    const storedWithFiles = this.editing?.draftKey && !this.editing.memoryOnly;
    return [...this.pending.filter(entry => !entry.staged).map(entry => entry.value.body), storedWithFiles ? '' : body]
      .filter(Boolean).join('\n');
  }

  storageChanged(key: string | null, rows: Map<string, string>) {
    if (!this.library || (key && key !== storageKey(this.library))) return;
    const current = rows.get(this.key) ?? '';
    const body = this.persistedBody();
    const text = limitDraftText(body);
    if (body && current !== this.stored && current !== text) {
      this.warning.set('conflict');
    } else if (current === text) {
      this.stored = current;
      this.warning.set(body === current ? null : 'limit');
    }
  }

  private saveText() {
    if (!this.library) return;
    const body = this.persistedBody();
    const text = limitDraftText(body);
    if (text !== this.stored || get(this.warning) === 'conflict') {
      const issue = write(this.library, this.key, text, this.stored);
      if (issue) {
        this.warning.set(body ? issue : null);
        return;
      }
      this.stored = text;
    }
    this.warning.set(text === body ? null : 'limit');
  }

  async flush(keptMemo = false): Promise<void> {
    clearTimeout(this.timer);
    this.saveText();
    if (keptMemo) this.flushKeptMemo = true;
    if (this.flushing) {
      this.flushAgain = true;
      return this.flushing;
    }
    const run = (async () => {
      do {
        this.flushAgain = false;
        const memo = this.flushKeptMemo;
        this.flushKeptMemo = false;
        this.saveText();
        const drop = this.rejectedDrop;
        const body = this.value.body.trim();
        if (drop && this.rejected && drop.body !== body) {
          try {
            const next = await reviseRejectedDrop(drop, body);
            if (this.rejectedDrop !== drop) continue;
            if (!next) {
              this.warning.set('conflict');
              continue;
            }
            this.rejectedDrop = next;
            this.onTransfer?.(next, false);
          } catch {
            if (this.rejectedDrop === drop) this.warning.set('storage');
          }
        }
        if (!this.editing || (!this.changed && !this.editing.memoryOnly) || !this.hasContent) continue;
        this.changed = false;
        const value = this.value;
        const editing = this.editing;
        const replaced = [...this.absorbedEditingIds];
        const allowedChannels = [...this.editingAllowedChannels];
        const mode = editing.draftKey && !editing.memoryOnly ? 'edit' : 'stage';
        const [next] = await stageOfflineDrops(
          [{
            ...editing,
            libraryId: this.library ?? undefined,
            draftKey: this.key,
            body: value.body,
            files: captureFiles(value.files),
            split: value.split
          }],
          mode,
          replaced,
          allowedChannels
        );
        if (this.editing?.id !== editing.id) continue;
        this.editing = next;
        if (next) {
          this.editingAllowedChannels.clear();
          this.absorbedEditingIds = this.absorbedEditingIds.filter((id) => !replaced.includes(id));
        }
        this.saveText();
        if (next) this.onTransfer?.(next, memo);
      } while (this.flushAgain);
    })().finally(() => {
      if (this.flushing === run) this.flushing = undefined;
    });
    this.flushing = run;
    return run;
  }

  // A destination with its own unsent work must never have it silently included in this save.
  redirect(target: Draft): Draft {
    if (target === this || target.library !== this.library || this.editing || target.editing) return this;
    if (!this.hasContent) return target;
    if (target.hasContent || target.pending.length || this.pending.length) return this;
    target.set(this.value);
    target.flush();
    this.set(empty());
    this.flush();
    return target;
  }

  // Merge unsent text, staged files, and recovered/voice-memo editing drops from a merged source channel.
  absorb(source: Draft, targetChannel?: Pick<Channel, 'id' | 'slug'>, deferFlush = false): boolean {
    if (source === this) return false;
    const incoming = source.value;
    if (!incoming.body.trim() && !incoming.files.length && !source.editing) return false;
    clearTimeout(this.timer);
    clearTimeout(source.timer);
    const before = this.value;
    const mergedBody = mergeDraftBodies([before.body, incoming.body]);
    const mergedFiles = mergeDraftFiles([before.files, incoming.files]);
    const mergedSplit = mergedFiles.length >= 2 && (before.split || incoming.split);

    const sourceEditing = source.editing;
    const sourceAllowed = [...source.editingAllowedChannels];
    const sourceAbsorbed = [...source.absorbedEditingIds];
    if (sourceEditing) {
      source.editing = undefined;
      source.editingAllowedChannels.clear();
      source.absorbedEditingIds = [];
      source.changed = false;
      for (const chId of sourceAllowed) this.editingAllowedChannels.add(chId);
      for (const id of sourceAbsorbed) {
        if (!this.absorbedEditingIds.includes(id)) this.absorbedEditingIds.push(id);
      }
      if (!this.editing) {
        this.editingAllowedChannels.add(sourceEditing.channelId);
        this.editing = {
          ...sourceEditing,
          channelId: targetChannel?.id ?? sourceEditing.channelId,
          channelSlug: targetChannel?.slug ?? sourceEditing.channelSlug,
          draftKey: this.key
        };
        this.changed = true;
      } else {
        this.editingAllowedChannels.add(this.editing.channelId);
        this.editing = {
          ...this.editing,
          channelId: targetChannel?.id ?? this.editing.channelId,
          channelSlug: targetChannel?.slug ?? this.editing.channelSlug,
          draftKey: this.key
        };
        this.changed = true;
        if (sourceEditing.id !== this.editing.id && !this.absorbedEditingIds.includes(sourceEditing.id)) {
          this.absorbedEditingIds.push(sourceEditing.id);
        }
      }
    } else if (this.editing) {
      this.editingAllowedChannels.add(this.editing.channelId);
      this.editing = {
        ...this.editing,
        channelId: targetChannel?.id ?? this.editing.channelId,
        channelSlug: targetChannel?.slug ?? this.editing.channelSlug,
        draftKey: this.key
      };
      this.changed = true;
    }

    this.state.set({ body: mergedBody, files: mergedFiles, split: mergedSplit });
    source.state.set(empty());
    source.queuedPost = undefined;
    void source.flush();
    if (!deferFlush) void this.flush();
    return true;
  }

  async submit(save: SavePosts, allowConcurrent = false) {
    if (this.pending.length && !allowConcurrent) return false;
    const original = this.value;
    const posts = planPosts(original.body, original.files, original.split);
    if (!posts.length) return false;
    if (this.rejected?.transferId && posts.length === 1) posts[0].transferId = this.rejected.transferId;
    this.rejected = undefined;
    this.rejectedDrop = undefined;
    this.queuedPost = undefined;
    const editing = this.editing;
    const allowedChannels = [...this.editingAllowedChannels];
    const absorbedIds = this.absorbedEditingIds.splice(0);
    if (editing) posts[0].transferId = editing.id;
    this.editing = undefined;
    this.editingAllowedChannels.clear();
    this.changed = false;
    const entry = { value: original, posts, failed: false, staged: false };
    this.pending.push(entry);
    this.state.set(empty());
    this.flush();
    let saved = 0;
    try {
      saved = await save(posts);
      return saved === posts.length;
    } finally {
      if (saved === posts.length) {
        this.pending.splice(this.pending.indexOf(entry), 1);
        for (const id of absorbedIds) void removeOfflineDrop(id).catch(() => {});
      } else {
        if (!entry.staged && editing) {
          this.editing = editing;
          for (const chId of allowedChannels) this.editingAllowedChannels.add(chId);
        }
        if (absorbedIds.length) this.absorbedEditingIds.push(...absorbedIds);
        entry.failed = true;
        entry.value = saved ? {
          body: posts[saved].body,
          files: original.files.slice(saved),
          split: posts.length - saved > 1
        } : original;
      }
      // Requests can finish out of order. Restore failed captures in submission order.
      if (this.pending.length && this.pending.every(entry => entry.failed)) {
        const [only] = this.pending;
        if (this.pending.length === 1 && only.posts.length === 1 && !this.hasContent) {
          this.rejected = only.posts[0];
        }
        const restored = this.pending.reduceRight((draft, entry) => combine(entry.value, draft), this.value);
        this.pending = [];
        this.state.set(restored);
      }
      this.flush();
    }
  }
}

export function createDrafts(onTransfer?: TransferChanged) {
  const session = new Map<string, Draft>();
  function open(library: string | null, key: string, provisional?: string) {
    const id = JSON.stringify([library, key]);
    let draft = session.get(id);
    if (!draft) {
      if (library && provisional) {
        let previous = JSON.stringify([library, provisional]);
        if (!session.has(previous)) previous = JSON.stringify([null, provisional]);
        draft = session.get(previous);
        if (!draft && provisional !== key && read(library).has(provisional)) draft = new Draft(library, provisional, onTransfer);
        if (draft) {
          session.delete(previous);
          draft = draft.identify(library, key);
        }
      }
      draft ??= new Draft(library, key, onTransfer);
      if (session.size >= draftLimit) {
        for (const [key, cached] of session) {
          if (cached.canEvict) session.delete(key);
          if (session.size < draftLimit) break;
        }
      }
      session.set(id, draft);
    }
    return draft;
  }
  return Object.assign(open, {
    storageChanged(key: string | null) {
      if (key && !key.startsWith(storagePrefix)) return;
      const rows = key ? read(key.slice(storagePrefix.length)) : new Map<string, string>();
      for (const draft of session.values()) draft.storageChanged(key, rows);
    },
    unsafeToClose() {
      for (const draft of session.values()) if (draft.unsafeToClose) return true;
      return false;
    },
    recover(drop: QueuedDrop) {
      if (drop.state !== 'editing' || !drop.draftKey) return;
      for (const draft of session.values()) if (draft.owns(drop.id)) return draft;
      const library = drop.libraryId ?? null;
      const primary = open(library, drop.draftKey);
      const draft = primary.hasWork ? open(library, 'transfer:' + drop.id) : primary;
      draft.recover(drop);
      return draft;
    },
    discard(id: string) {
      for (const draft of session.values()) draft.discard(id);
    },
    flush(id: string) {
      for (const draft of session.values()) if (draft.owns(id)) return draft.flush();
    },
    mergeChannels(library: string | null, index: ChannelIndex): Array<{ from?: Draft; to: Draft; sourceId: string; targetId: string }> {
      if (!library || !index.hasRemaps) return [];
      const stored = read(library);
      const grouped = new Map<string, { target: Channel; keys: { key: string; sourceId: string }[] }>();

      function addMapping(target: Channel | undefined, key: string, sourceId: string) {
        if (!target || key === `channel:${target.id}`) return;
        let bucket = grouped.get(target.id);
        if (!bucket) {
          bucket = { target, keys: [] };
          grouped.set(target.id, bucket);
        }
        if (!bucket.keys.some((k) => k.key === key)) bucket.keys.push({ key, sourceId });
      }

      for (const [oldId, targetId] of index.remappedIds) {
        addMapping(index.resolve(targetId), `channel:${oldId}`, oldId);
      }
      for (const [oldSlug, targetSlug] of index.renamed) {
        const target = index.resolve(undefined, targetSlug);
        if (target) addMapping(target, `pending:${oldSlug}`, oldSlug);
      }

      const moved: Array<{ from?: Draft; to: Draft; sourceId: string; targetId: string }> = [];
      for (const { target, keys } of grouped.values()) {
        const activeSources = keys.filter(({ key }) => {
          const id = JSON.stringify([library, key]);
          const live = session.get(id);
          return (live && live.hasWork) || Boolean(stored.get(key));
        });
        if (!activeSources.length) continue;

        const targetDraft = open(library, `channel:${target.id}`);
        let touched = false;
        for (const { key, sourceId } of activeSources) {
          const sessionId = JSON.stringify([library, key]);
          const existing = session.get(sessionId);
          if (existing) {
            if (targetDraft.absorb(existing, target, true)) touched = true;
            moved.push({ from: existing, to: targetDraft, sourceId, targetId: target.id });
            if (existing.canEvict) session.delete(sessionId);
          } else {
            const text = stored.get(key);
            if (text) {
              const cur = targetDraft.value;
              const mergedBody = mergeDraftBodies([cur.body, text]);
              if (mergedBody !== cur.body) {
                targetDraft.set({ ...cur, body: mergedBody });
              }
              touched = true;
              write(library, key, '', text);
              moved.push({ to: targetDraft, sourceId, targetId: target.id });
            }
          }
        }
        if (touched) void targetDraft.flush();
      }
      return moved;
    }
  });
}

// A rejection can be retried either in the original draft or in Transfers.
export class TransferDrafts {
  private held = new Map<string, { draft: Draft; post: CapturePost }>();

  hold(id: string, draft: Draft, post: CapturePost) {
    post.transferId = id;
    this.held.set(id, { draft, post });
  }

  retryBody(id: string) {
    const held = this.held.get(id);
    if (!held || !held.draft.corrects(held.post)) return;
    return held.draft.value.body.trim();
  }

  async flush(ids?: string[]) {
    const drafts = new Set<Draft>();
    for (const [id, held] of this.held) {
      if ((!ids || ids.includes(id)) && held.draft.corrects(held.post)) drafts.add(held.draft);
    }
    await Promise.all(Array.from(drafts, draft => draft.flush()));
  }

  remapDraft(from: Draft, to: Draft) {
    if (from === to) return;
    for (const held of this.held.values()) {
      if (held.draft === from) held.draft = to;
    }
  }

  redirect(from: Draft, to: Draft) {
    const moving = from.hasContent;
    const draft = from.redirect(to);
    if (moving && draft !== from) {
      for (const held of this.held.values()) {
        if (held.draft === from) held.draft = draft;
      }
    }
    return draft;
  }

  prepareRetry(draft: Draft, posts: CapturePost[]) {
    const replaced: string[] = [];
    if (!this.held.size) return replaced;
    const byFile = new Map<File, CapturePost>();
    for (const post of posts) for (const file of post.files) byFile.set(file, post);
    for (const [id, held] of this.held) {
      if (held.draft !== draft) continue;
      // File objects survive reordering and splitting. A new file with the same name is unrelated.
      const post = held.post.files.length
        ? held.post.files.map(file => byFile.get(file)).find(Boolean)
        : posts.find(p => !p.files.length && !p.transferId && p.body === held.post.body);
      if (!post) continue;
      if (!post.transferId) post.transferId = id;
      else if (post.transferId !== id) replaced.push(id);
    }
    return replaced;
  }

  submitted(id: string) {
    const held = this.held.get(id);
    this.held.delete(id);
    held?.draft.forgetRejection(held.post);
  }

  release({ id, body: reviewed }: Pick<QueuedDrop, 'id' | 'body'>) {
    const held = this.held.get(id);
    if (!held) return;
    const { draft, post } = held;
    const corrected = draft.corrects(post);
    this.submitted(id);
    const value = draft.value;
    if (corrected && value.body.trim() !== reviewed) return;
    const files = value.files.filter(file => !post.files.includes(file));
    if (post.files.length && files.length === value.files.length) return;
    let body = value.body;
    if (!post.files.length || post.files.includes(value.files[0])) {
      if (body.trim() === reviewed) {
        body = value.split && files.length ? planPosts(body, value.files, true)[1]?.body ?? '' : '';
      } else if (body.startsWith(post.body + '\n')) body = body.slice(post.body.length + 1);
    }
    draft.set({ ...value, body, files });
    draft.flush();
  }
}
