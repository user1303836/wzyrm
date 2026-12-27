import { get, writable, type Writable } from 'svelte/store';
import { captureFiles, newCapture } from './capture.ts';
import type { ChannelIndex } from './channels';
import { removeOfflineDrop, reviseRejectedDrop, stageOfflineDrops, transferFiles } from './offline.ts';
import { planPosts, type CapturePost, type SavePosts } from './stagedFiles.ts';
import type { Channel, QueuedDrop } from './types';

type TransferChanged = (drop: QueuedDrop, keptMemo: boolean) => void;
interface DraftObserver {
  changed: (draft: Draft) => void;
  recovering: (draft: Draft) => boolean;
}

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
const filesStoragePrefix = 'wzyrm_draft_files_v1:';
const filesStorageKey = (library: string) => filesStoragePrefix + library;
const maxTrackedFiles = 50;
const maxTrackedFileName = 160;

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

function sanitizeFileNames(names: string[]): string[] {
  const out: string[] = [];
  for (const raw of names) {
    if (typeof raw !== 'string') continue;
    const name = raw.trim().slice(0, maxTrackedFileName);
    if (name) out.push(name);
    if (out.length >= maxTrackedFiles) break;
  }
  return out;
}

function sameFileNames(a: string[], b: string[]): boolean {
  return a.length === b.length && a.every((name, i) => name === b[i]);
}

function mergeFileNames(lists: string[][]): string[] {
  const merged: string[] = [];
  for (const list of lists) {
    for (const name of list) {
      if (!merged.includes(name)) merged.push(name);
      if (merged.length >= maxTrackedFiles) return merged;
    }
  }
  return merged;
}

export function formatMissingAttachments(names: string[]): string {
  if (!names.length) return '';
  const shown = names.slice(0, 3);
  const rest = names.length - shown.length;
  const list = rest > 0 ? `${shown.join(', ')} and ${rest} more` : shown.join(', ');
  return `${names.length === 1 ? 'Attachment needs' : 'Attachments need'} reattaching: ${list}`;
}

function readFileMeta(library: string): Map<string, string[]> {
  try {
    const rows = JSON.parse(localStorage.getItem(filesStorageKey(library)) ?? '[]');
    if (Array.isArray(rows)) {
      const map = new Map<string, string[]>();
      for (const row of rows.slice(0, draftLimit)) {
        if (!Array.isArray(row) || typeof row[0] !== 'string' || !Array.isArray(row[1])) continue;
        const names = sanitizeFileNames(row[1]);
        if (names.length) map.set(row[0], names);
      }
      return map;
    }
  } catch {}
  return new Map();
}

function writeFileMeta(library: string, key: string, names: string[], previousKey?: string): boolean {
  const rows = readFileMeta(library);
  const clean = sanitizeFileNames(names);
  const current = rows.get(key) ?? [];
  if (sameFileNames(current, clean) && (!previousKey || !rows.has(previousKey))) return true;
  if (previousKey) rows.delete(previousKey);
  rows.delete(key);
  const next: [string, string[]][] = clean.length ? [[key, clean]] : [];
  for (const [id, list] of rows) {
    if (next.length === draftLimit) break;
    next.push([id, list]);
  }
  try {
    if (next.length) localStorage.setItem(filesStorageKey(library), JSON.stringify(next));
    else localStorage.removeItem(filesStorageKey(library));
    return true;
  } catch {
    return false;
  }
}

function limitDraftText(body: string) {
  if (body.length <= draftTextLimit) return body;
  const splitPair = body.codePointAt(draftTextLimit - 1)! > 0xffff;
  return body.slice(0, splitPair ? draftTextLimit - 1 : draftTextLimit);
}

export type DraftWarning = 'conflict' | 'storage' | 'limit' | 'evicted';
type PreviousDraft = { key: string; stored: string };
type EvictionHandler = (library: string, evicted: Map<string, string>) => void;

export interface MergeDraftPreview {
  combinedBody: string;
  length: number;
  limit: number;
  exceedsLimit: boolean;
  draftCount: number;
}

function write(
  library: string,
  key: string,
  body: string,
  expected: string,
  previous?: PreviousDraft
): { warning: DraftWarning | null; evicted: Map<string, string> } {
  const emptyEvicted = new Map<string, string>();
  const rows = read(library);
  const current = rows.get(key) ?? '';
  if (current !== expected) return { warning: !previous && current === body ? null : 'conflict', evicted: emptyEvicted };
  if (current === body && !previous?.stored) return { warning: null, evicted: emptyEvicted };
  // Moving a draft must not briefly use two slots and evict unrelated work.
  if (previous && rows.get(previous.key) === previous.stored) rows.delete(previous.key);
  rows.delete(key);
  const next = body ? [[key, body]] : [];
  let remaining = libraryTextLimit - (next[0]?.[1].length ?? 0);
  const evicted = new Map<string, string>();
  for (const [id, text] of rows) {
    if (next.length === draftLimit || remaining < text.length) {
      evicted.set(id, text);
      continue;
    }
    next.push([id, text]);
    remaining -= text.length;
  }
  try {
    if (next.length) localStorage.setItem(storageKey(library), JSON.stringify(next));
    else localStorage.removeItem(storageKey(library));
    return { warning: null, evicted };
  } catch {
    return { warning: 'storage', evicted: emptyEvicted };
  }
}

function combine(before: DraftValue, after: DraftValue): DraftValue {
  return {
    body: [before.body, after.body].filter(Boolean).join('\n'),
    files: [...before.files, ...after.files],
    split: before.files.length ? before.split : after.split
  };
}

export function mergeDraftBodies(parts: string[]): string {
  const unique: string[] = [];
  const seen = new Set<string>();
  for (const raw of parts) {
    const trimmed = raw.trim();
    if (!trimmed || seen.has(trimmed)) continue;
    seen.add(trimmed);
    unique.push(raw);
  }
  return unique.join('\n\n');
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
  readonly missingFiles: Writable<string[]>;
  private state: Writable<DraftValue>;
  private pending: {
    value: DraftValue;
    posts: CapturePost[];
    failed: boolean;
    staged: boolean;
    saved: number;
    recovered: CapturePost[];
    drop?: QueuedDrop;
  }[] = [];
  private editing?: QueuedDrop;
  private editingAllowedChannels = new Set<string>();
  private absorbedEditingIds: string[] = [];
  private flushing?: Promise<void>;
  private flushAgain = false;
  private flushKeptMemo = false;
  private changed = false;
  private onTransfer?: TransferChanged;
  private observer?: DraftObserver;
  private onEvicted?: EvictionHandler;
  private untouched = true;
  private queuedPost?: CapturePost;
  private rejected?: CapturePost;
  private rejectedDrop?: QueuedDrop;
  private recoveredText = new Set<CapturePost>();
  private timer?: ReturnType<typeof setTimeout>;
  private stored: string;
  private storedFiles: string[];
  private previous?: PreviousDraft;
  private previousFilesKey?: string;
  private subscribers = 0;
  private library: string | null;
  private key: string;

  constructor(
    library: string | null,
    key: string,
    onTransfer?: TransferChanged,
    observer?: DraftObserver,
    onEvicted?: EvictionHandler
  ) {
    this.library = library;
    this.key = key;
    this.onTransfer = onTransfer;
    this.observer = observer;
    this.onEvicted = onEvicted;
    this.stored = library ? read(library).get(key) ?? '' : '';
    this.storedFiles = library ? readFileMeta(library).get(key) ?? [] : [];
    this.missingFiles = writable([...this.storedFiles]);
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
  get libraryId() { return this.library; }
  get draftKey() { return this.key; }
  get transferId() { return this.editing?.id ?? this.rejectedDrop?.id; }
  get editingChannel() { return this.editing?.channelId; }
  get hasContent() {
    const { body, files } = this.value;
    return !!body || !!files.length;
  }
  get hasWork() { return this.hasContent || this.pending.length > 0 || !!this.editing; }

  owns(id: string) {
    return this.editing?.id === id || this.pending.some(entry => entry.posts[0].transferId === id);
  }

  recover(drop: QueuedDrop) {
    this.untouched = false;
    this.editing = drop;
    const files = transferFiles(drop);
    if (files.length && get(this.missingFiles).length) this.missingFiles.set([]);
    this.state.set({ body: drop.body, files, split: !!drop.split });
    this.observer?.changed(this);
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

  discard(id?: string) {
    if (this.editing?.id !== id) return;
    this.editing = undefined;
    this.editingAllowedChannels.clear();
    this.absorbedEditingIds = [];
    this.changed = false;
    if (get(this.missingFiles).length) this.missingFiles.set([]);
    this.set(empty());
    this.flush();
  }

  dismissMissingFiles() {
    if (!get(this.missingFiles).length) return;
    this.missingFiles.set([]);
    this.saveFilesMeta();
  }

  get canEvict() {
    if (this.subscribers || this.pending.length || this.editing || this.rejected || this.recoveredText.size ||
        this.observer?.recovering(this)) return false;
    const { body, files } = this.value;
    return !files.length && (!body || body === this.stored) &&
      sameFileNames(this.persistedFileNames(), this.storedFiles) && !get(this.warning);
  }

  // A reply composer can be open before the server creates its thread.
  identify(library: string, key: string) {
    const previous = this.key;
    const saved = this.stored;
    const savedFiles = this.storedFiles;
    const draft = this.pending.length || this.editing ? this : new Draft(library, key, this.onTransfer, this.observer, this.onEvicted);
    if (draft === this) {
      this.library = library;
      this.key = key;
      if (savedFiles.length && previous !== key) this.previousFilesKey = previous;
      this.stored = read(library).get(key) ?? '';
      this.storedFiles = readFileMeta(library).get(key) ?? [];
      if (!this.value.files.length) {
        const currentMissing = get(this.missingFiles);
        const mergedMissing = mergeFileNames([this.storedFiles, currentMissing]);
        if (!sameFileNames(currentMissing, mergedMissing)) this.missingFiles.set(mergedMissing);
      }
      if (this.editing) this.changed = true;
    } else {
      clearTimeout(this.timer);
      const recovered = [...this.recoveredText];
      const missing = get(this.missingFiles);
      this.recoveredText.clear();
      this.library = null;
      if (this.hasContent) draft.set(combine(draft.value, this.value));
      for (const post of recovered) draft.recoveredText.add(post);
      if (missing.length && !draft.value.files.length) {
        const mergedMissing = mergeFileNames([get(draft.missingFiles), missing]);
        if (!sameFileNames(get(draft.missingFiles), mergedMissing)) draft.missingFiles.set(mergedMissing);
      }
    }
    draft.flush();
    if (saved && draft.stored === draft.persistedBody()) this.writeStorage(library, previous, '', saved);
    if (savedFiles.length && previous !== key) writeFileMeta(library, previous, []);
    return draft;
  }

  detach(key: string, stored = '') {
    if (this.stored) this.previous = { key: this.key, stored: this.stored };
    if (this.storedFiles.length && this.key !== key) this.previousFilesKey = this.key;
    this.key = key;
    this.stored = stored;
    this.storedFiles = this.library ? readFileMeta(this.library).get(key) ?? [] : [];
    if (this.editing) this.changed = true;
    void this.flush();
  }

  set(value: DraftValue) {
    this.untouched = false;
    if (this.rejected && ((!value.body.trim() && !value.files.length) ||
        this.rejected.files.length !== value.files.length ||
        this.rejected.files.some((file, i) => value.files[i] !== file))) this.rejected = undefined;
    if (!this.rejected) this.rejectedDrop = undefined;
    if (!value.body.trim()) this.recoveredText.clear();
    if (value.files.length > 0 || (!value.body.trim() && !value.files.length)) {
      if (get(this.missingFiles).length) this.missingFiles.set([]);
    }
    this.queuedPost = undefined;
    this.changed = !!this.editing;
    if (value.files.length < 2) value.split = false;
    this.state.set(value);
    this.observer?.changed(this);
    clearTimeout(this.timer);
    this.timer = setTimeout(() => this.flush(), 200);
  }

  corrects(post: CapturePost) {
    return this.rejected === post;
  }

  claims(post: CapturePost, posts: CapturePost[]) {
    if (this.recoveredText.has(post)) return true;
    const entry = this.pending.find(e => e.posts === posts);
    return !!entry && entry.recovered.includes(post);
  }

  forgetRejection(post: CapturePost) {
    this.recoveredText.delete(post);
    for (const entry of this.pending) {
      const idx = entry.recovered.indexOf(post);
      if (idx !== -1) entry.recovered.splice(idx, 1);
      if (entry.posts.length === 1 && entry.posts[0] === post) entry.drop = undefined;
    }
    if (this.rejected === post) {
      this.rejected = undefined;
      this.rejectedDrop = undefined;
    }
  }

  storedInTransfers(post: CapturePost, drop: QueuedDrop) {
    if (this.pending.length && !drop.memoryOnly) this.queuedPost ??= post;
    const entry = this.pending.find(e => e.posts.length === 1 && e.posts[0] === post);
    if (entry) entry.drop = drop;
    if (this.pending.length === 1 && this.pending[0].posts.length === 1 && !this.hasContent) this.rejectedDrop = drop;
  }

  get unsafeToClose() {
    const filesPersisted = Boolean(
      (this.editing && !this.editing.memoryOnly && !this.changed) ||
      (this.rejectedDrop && !this.rejectedDrop.memoryOnly)
    );
    return (this.value.files.length > 0 && !filesPersisted) ||
      !!(get(this.warning) && this.value.body) ||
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

  private persistedFileNames(): string[] {
    const filesPersisted = Boolean(
      (this.editing?.draftKey && !this.editing.memoryOnly) ||
      (this.rejectedDrop && !this.rejectedDrop.memoryOnly)
    );
    const pendingNames = this.pending
      .filter(entry => !entry.staged)
      .flatMap(entry => entry.value.files.map(file => file.name));
    const liveNames = filesPersisted ? [] : this.value.files.map(file => file.name);
    const names = [...pendingNames, ...liveNames];
    if (names.length) return sanitizeFileNames(names);
    return get(this.missingFiles);
  }

  private writeStorage(library: string, key: string, body: string, expected: string, previous?: PreviousDraft): DraftWarning | null {
    const { warning, evicted } = write(library, key, body, expected, previous);
    if (!warning && evicted.size) this.onEvicted?.(library, evicted);
    return warning;
  }

  evictedFromStorage(evictedText: string) {
    if (this.previous && evictedText === this.previous.stored) this.previous = undefined;
    if (!this.stored || evictedText !== this.stored) return;
    this.stored = '';
    const body = this.persistedBody();
    if (!body) {
      if (get(this.warning) !== 'conflict') this.warning.set(null);
      return;
    }
    if (get(this.warning) !== 'conflict') this.warning.set('evicted');
  }

  storageChanged(key: string | null, rows: Map<string, string>, fileRows?: Map<string, string[]>) {
    if (!this.library) return;
    if (key === filesStorageKey(this.library) || (!key && fileRows)) {
      const nextFiles = fileRows?.get(this.key) ?? [];
      if (!this.value.files.length && sameFileNames(get(this.missingFiles), this.storedFiles)) {
        this.storedFiles = nextFiles;
        if (!sameFileNames(get(this.missingFiles), nextFiles)) this.missingFiles.set([...nextFiles]);
      }
      if (key === filesStorageKey(this.library)) return;
    }
    if (key && key !== storageKey(this.library)) return;
    const current = rows.get(this.key) ?? '';
    // Another window owns a recovery preview until we edit or submit it here.
    if (this.untouched && this.observer?.recovering(this) && current !== this.stored) {
      this.stored = current;
      this.state.set(empty(current));
      this.observer.changed(this);
      return;
    }
    const body = this.persistedBody();
    const text = limitDraftText(body);
    if (body && current !== this.stored && current !== text) {
      this.warning.set('conflict');
    } else if (current === text) {
      this.stored = current;
      this.warning.set(body === current ? null : 'limit');
    }
  }

  private saveFilesMeta() {
    if (!this.library) return;
    const names = this.persistedFileNames();
    if (this.previousFilesKey || !sameFileNames(names, this.storedFiles)) {
      if (writeFileMeta(this.library, this.key, names, this.previousFilesKey)) {
        this.previousFilesKey = undefined;
        this.storedFiles = names;
      }
    }
  }

  private saveText() {
    if (!this.library) return;
    this.saveFilesMeta();
    const body = this.persistedBody();
    const text = limitDraftText(body);
    if (this.previous || text !== this.stored || get(this.warning) === 'conflict') {
      const issue = this.writeStorage(this.library, this.key, text, this.stored, this.previous);
      if (issue) {
        this.warning.set(body ? issue : null);
        return;
      }
      this.previous = undefined;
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
  redirect(
    target: Draft,
    channel?: Channel,
    reply?: { threadId?: string | null; replyTo?: { id: string; title: string } }
  ): Draft {
    if (target === this || target.library !== this.library || target.editing || (this.editing && !channel)) return this;
    if (!this.hasContent) return target;
    if (target.hasContent || target.pending.length || this.pending.length) return this;
    if (this.library && !this.editing && !this.rejectedDrop) {
      const body = limitDraftText(this.value.body);
      if (this.writeStorage(this.library, target.key, body, target.stored, { key: this.key, stored: this.stored })) return this;
      this.stored = '';
      target.stored = body;
    } else if (this.library && read(this.library).has(target.key)) return this;
    const recovered = [...this.recoveredText];
    const missing = get(this.missingFiles);
    if (this.editing && channel) {
      target.editingAllowedChannels = this.editingAllowedChannels;
      target.editingAllowedChannels.add(this.editing.channelId);
      target.absorbedEditingIds = this.absorbedEditingIds;
      target.editing = {
        ...this.editing,
        channelId: channel.id,
        channelSlug: channel.slug,
        threadId: reply ? (reply.threadId ?? null) : null,
        replyTo: reply ? reply.replyTo : undefined
      };
      this.editing = undefined;
      this.editingAllowedChannels = new Set();
      this.absorbedEditingIds = [];
    }
    target.set(this.value);
    for (const post of recovered) target.recoveredText.add(post);
    if (missing.length && !this.value.files.length) target.missingFiles.set(missing);
    target.flush();
    if (missing.length) this.missingFiles.set([]);
    this.set(empty());
    this.flush();
    return target;
  }

  // Merge unsent text, staged files, and recovered/voice-memo editing drops from a merged source channel.
  absorb(source: Draft, targetChannel?: Pick<Channel, 'id' | 'slug'>, deferFlush = false): boolean {
    if (source === this) return false;
    const incoming = source.value;
    const sourceMissing = get(source.missingFiles);
    if (!incoming.body.trim() && !incoming.files.length && !source.editing && !sourceMissing.length) return false;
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

    for (const post of source.recoveredText) this.recoveredText.add(post);
    source.recoveredText.clear();
    if (mergedFiles.length > 0) {
      if (get(this.missingFiles).length) this.missingFiles.set([]);
    } else if (sourceMissing.length) {
      const mergedMissing = mergeFileNames([get(this.missingFiles), sourceMissing]);
      if (!sameFileNames(get(this.missingFiles), mergedMissing)) this.missingFiles.set(mergedMissing);
    }
    if (sourceMissing.length) source.missingFiles.set([]);

    this.untouched = false;
    this.state.set({ body: mergedBody, files: mergedFiles, split: mergedSplit });
    source.state.set(empty());
    source.observer?.changed(source);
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
    const recovered = [...this.recoveredText];
    this.recoveredText.clear();
    this.rejected = undefined;
    this.rejectedDrop = undefined;
    this.queuedPost = undefined;
    if (get(this.missingFiles).length) this.missingFiles.set([]);
    const editing = this.editing;
    const allowedChannels = [...this.editingAllowedChannels];
    const absorbedIds = this.absorbedEditingIds.splice(0);
    if (editing) posts[0].transferId = editing.id;
    this.editing = undefined;
    this.editingAllowedChannels.clear();
    this.changed = false;
    const entry: Draft['pending'][number] = { value: original, posts, failed: false, staged: false, saved: 0, recovered };
    this.untouched = false;
    this.pending.push(entry);
    this.state.set(empty());
    this.flush();
    let saved = 0;
    try {
      // Let the sender read its one-time destination before retiring the empty editor.
      const saving = save(posts);
      this.observer?.changed(this);
      saved = await saving;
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
        entry.saved = saved;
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
          if (only.drop) this.rejectedDrop = only.drop;
        }
        for (const failed of this.pending) {
          for (const post of failed.posts.slice(failed.saved)) {
            if (!post.files.length) this.recoveredText.add(post);
          }
          if (!failed.staged) {
            for (const post of failed.recovered) this.recoveredText.add(post);
          }
        }
        const restored = this.pending.reduceRight((draft, entry) => combine(entry.value, draft), this.value);
        this.pending = [];
        this.state.set(restored);
      }
      this.observer?.changed(this);
      this.flush();
    }
  }
}

export function createDrafts(onTransfer?: TransferChanged, observer?: DraftObserver) {
  const session = new Map<string, Draft>();
  const handleEvicted: EvictionHandler = (library, evicted) => {
    for (const [evictedKey, evictedText] of evicted) {
      const live = session.get(JSON.stringify([library, evictedKey]));
      live?.evictedFromStorage(evictedText);
    }
  };
  function open(library: string | null, key: string, provisional?: string) {
    const id = JSON.stringify([library, key]);
    let draft = session.get(id);
    if (!draft) {
      if (library && provisional) {
        let previous = JSON.stringify([library, provisional]);
        if (!session.has(previous)) previous = JSON.stringify([null, provisional]);
        draft = session.get(previous);
        if (!draft && provisional !== key && (read(library).has(provisional) || readFileMeta(library).has(provisional))) {
          draft = new Draft(library, provisional, onTransfer, observer, handleEvicted);
        }
        if (draft) {
          session.delete(previous);
          draft = draft.identify(library, key);
        }
      }
      draft ??= new Draft(library, key, onTransfer, observer, handleEvicted);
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
    *candidates(library: string, includeStored?: (key: string) => boolean) {
      const stored = includeStored && read(library);
      for (const draft of [...session.values()]) {
        if (draft.libraryId !== library) continue;
        stored?.delete(draft.draftKey);
        yield draft;
      }
      if (stored && includeStored) {
        for (const key of stored.keys()) if (includeStored(key)) yield open(library, key);
      }
    },
    detach(draft: Draft) {
      const library = draft.libraryId;
      if (!library || draft.draftKey.startsWith('orphan:')) return;
      const previous = JSON.stringify([library, draft.draftKey]);
      if (session.get(previous) !== draft) return;
      // Two windows can receive the same deletion. Share its text key unless it already holds different work.
      let key = 'orphan:' + draft.draftKey;
      let existing = read(library).get(key);
      if (session.has(JSON.stringify([library, key])) || (existing && existing !== draft.value.body)) {
        key += ':' + (crypto.randomUUID?.() ?? Math.random());
        existing = undefined;
      }
      session.delete(previous);
      session.set(JSON.stringify([library, key]), draft);
      draft.detach(key, existing);
    },
    storageChanged(key: string | null) {
      if (key && !key.startsWith(storagePrefix) && !key.startsWith(filesStoragePrefix)) return;
      const library = key
        ? key.slice(key.startsWith(storagePrefix) ? storagePrefix.length : filesStoragePrefix.length)
        : null;
      const rows = library && (!key || key.startsWith(storagePrefix)) ? read(library) : new Map<string, string>();
      const fileRows = library && (!key || key.startsWith(filesStoragePrefix)) ? readFileMeta(library) : new Map<string, string[]>();
      for (const draft of session.values()) draft.storageChanged(key, rows, fileRows);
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
    previewMergeDraft(library: string | null, sources: Array<Pick<Channel, 'id' | 'slug'>>): MergeDraftPreview {
      if (!library || !sources.length) {
        return { combinedBody: '', length: 0, limit: draftTextLimit, exceedsLimit: false, draftCount: 0 };
      }
      const stored = read(library);
      const parts: string[] = [];
      const seenKeys = new Set<string>();
      for (const ch of sources) {
        for (const key of [`channel:${ch.id}`, `pending:${ch.slug}`]) {
          if (seenKeys.has(key)) continue;
          seenKeys.add(key);
          const live = session.get(JSON.stringify([library, key]));
          const text = live ? live.value.body : (stored.get(key) ?? '');
          if (text.trim()) parts.push(text);
        }
      }
      const combinedBody = mergeDraftBodies(parts);
      return {
        combinedBody,
        length: combinedBody.length,
        limit: draftTextLimit,
        exceedsLimit: combinedBody.length > draftTextLimit,
        draftCount: parts.length
      };
    },
    mergeChannels(library: string | null, index: ChannelIndex): Array<{ from?: Draft; to: Draft; sourceId: string; targetId: string }> {
      if (!library || !index.hasRemaps) return [];
      const stored = read(library);
      const storedFiles = readFileMeta(library);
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
          return (live && (live.hasWork || get(live.missingFiles).length > 0)) ||
            Boolean(stored.get(key)) || Boolean(storedFiles.get(key)?.length);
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
            const files = storedFiles.get(key);
            if (text || files?.length) {
              if (text) {
                const cur = targetDraft.value;
                const mergedBody = mergeDraftBodies([cur.body, text]);
                if (mergedBody !== cur.body) {
                  targetDraft.set({ ...cur, body: mergedBody });
                }
                write(library, key, '', text);
              }
              if (files?.length) {
                if (!targetDraft.value.files.length) {
                  targetDraft.missingFiles.set(mergeFileNames([get(targetDraft.missingFiles), files]));
                }
                writeFileMeta(library, key, []);
              }
              touched = true;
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

  redirect(
    from: Draft,
    to: Draft,
    channel?: Channel,
    reply?: { threadId?: string | null; replyTo?: { id: string; title: string } }
  ) {
    const moving = from.hasContent;
    const draft = from.redirect(to, channel, reply);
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
        : draft.claims(held.post, posts)
          ? posts.find(p => p.body.length > 0) ?? posts[0]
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
      } else if (post.body) {
        if (body.startsWith(post.body + '\n')) body = body.slice(post.body.length + 1);
        else if (body.endsWith('\n' + post.body)) body = body.slice(0, -(post.body.length + 1));
        else {
          const marker = '\n' + post.body + '\n';
          const idx = body.indexOf(marker);
          if (idx !== -1) body = body.slice(0, idx) + '\n' + body.slice(idx + marker.length);
        }
      }
    }
    draft.set({ ...value, body, files });
    draft.flush();
  }
}
