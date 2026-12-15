import { get, writable, type Writable } from 'svelte/store';
import { planPosts, type CapturePost, type SavePosts } from './stagedFiles.ts';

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
const storageKey = (library: string) => `wzyrm_drafts_v1:${library}`;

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

function write(library: string, key: string, body: string) {
  const rows = read(library);
  rows.delete(key);
  const next = body ? [[key, body.slice(0, draftTextLimit)]] : [];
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
    return true;
  } catch {
    return false;
  }
}

function combine(before: DraftValue, after: DraftValue): DraftValue {
  return {
    body: [before.body, after.body].filter(Boolean).join('\n'),
    files: [...before.files, ...after.files],
    split: before.files.length ? before.split : after.split
  };
}

export class Draft {
  private state: Writable<DraftValue>;
  private pending: { value: DraftValue; failed: boolean }[] = [];
  private queuedPost?: CapturePost;
  private timer?: ReturnType<typeof setTimeout>;
  private stored: string;
  private subscribers = 0;
  private library: string | null;
  private key: string;

  constructor(library: string | null, key: string) {
    this.library = library;
    this.key = key;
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
  get hasWork() { return this.hasContent || this.pending.length > 0; }

  get canEvict() {
    if (this.subscribers || this.pending.length) return false;
    const { body, files } = this.value;
    return !files.length && body === this.stored && body.length <= draftTextLimit;
  }

  // A reply composer can be open before the server creates its thread.
  identify(library: string, key: string) {
    const previous = this.key;
    const saved = this.stored;
    const draft = this.pending.length ? this : new Draft(library, key);
    if (this.pending.length) {
      this.library = library;
      this.key = key;
      this.stored = read(library).get(key) ?? '';
    } else {
      clearTimeout(this.timer);
      this.library = null;
      if (this.hasContent) draft.set(combine(draft.value, this.value));
    }
    draft.flush();
    if (saved && draft.stored === draft.persistedBody()) write(library, previous, '');
    return draft;
  }

  set(value: DraftValue) {
    this.queuedPost = undefined;
    if (value.files.length < 2) value.split = false;
    this.state.set(value);
    clearTimeout(this.timer);
    this.timer = setTimeout(() => this.flush(), 200);
  }

  storedInTransfers(post: CapturePost) {
    if (this.pending.length) this.queuedPost ??= post;
  }

  private persistedBody() {
    const { body } = this.value;
    // A second text-only copy after reload could be sent without its queued files.
    if (!this.pending.length && this.queuedPost && body.trim() === this.queuedPost.body) return '';
    return [...this.pending.map(entry => entry.value.body), body].filter(Boolean).join('\n');
  }

  flush() {
    clearTimeout(this.timer);
    const body = this.persistedBody();
    if (this.library && body !== this.stored && write(this.library, this.key, body)) this.stored = body;
  }

  // A destination with its own unsent work must never have it silently included in this save.
  redirect(target: Draft): Draft {
    if (target === this || target.library !== this.library) return this;
    if (!this.hasContent) return target;
    if (target.hasContent || target.pending.length || this.pending.length) return this;
    target.set(this.value);
    target.flush();
    this.set(empty());
    this.flush();
    return target;
  }

  async submit(save: SavePosts, allowConcurrent = false) {
    if (this.pending.length && !allowConcurrent) return false;
    const original = this.value;
    const posts = planPosts(original.body, original.files, original.split);
    if (!posts.length) return false;
    this.queuedPost = undefined;
    const entry = { value: original, failed: false };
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
      } else {
        entry.failed = true;
        entry.value = saved ? {
          body: posts[saved].body,
          files: original.files.slice(saved),
          split: posts.length - saved > 1
        } : original;
      }
      // Requests can finish out of order. Restore failed captures in submission order.
      if (this.pending.length && this.pending.every(entry => entry.failed)) {
        const restored = this.pending.reduceRight((draft, entry) => combine(entry.value, draft), this.value);
        this.pending = [];
        this.state.set(restored);
      }
      this.flush();
    }
  }
}

export function createDrafts() {
  const session = new Map<string, Draft>();
  return (library: string | null, key: string, provisional?: string) => {
    const id = JSON.stringify([library, key]);
    let draft = session.get(id);
    if (!draft) {
      if (library && provisional) {
        let previous = JSON.stringify([library, provisional]);
        if (!session.has(previous)) previous = JSON.stringify([null, provisional]);
        draft = session.get(previous);
        if (!draft && provisional !== key && read(library).has(provisional)) draft = new Draft(library, provisional);
        if (draft) {
          session.delete(previous);
          draft = draft.identify(library, key);
        }
      }
      draft ??= new Draft(library, key);
      if (session.size >= draftLimit) {
        for (const [key, cached] of session) {
          if (cached.canEvict) session.delete(key);
          if (session.size < draftLimit) break;
        }
      }
      session.set(id, draft);
    }
    return draft;
  };
}

// A rejection can be retried either in the original draft or in Transfers.
export class TransferDrafts {
  private held = new Map<string, { draft: Draft; post: CapturePost }>();

  hold(id: string, draft: Draft, post: CapturePost) {
    this.held.set(id, { draft, post });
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

  find(draft: Draft, post: CapturePost) {
    for (const [id, held] of this.held) {
      if (held.draft === draft && held.post.body === post.body &&
          held.post.files.length === post.files.length &&
          held.post.files.every((file, i) => file === post.files[i])) return id;
    }
  }

  release(id: string, submitted = false) {
    const held = this.held.get(id);
    this.held.delete(id);
    if (!held || submitted) return;
    const { draft, post } = held;
    const value = draft.value;
    if (!post.files.every(file => value.files.includes(file))) return;
    const files = value.files.filter(file => !post.files.includes(file));
    let body = value.body;
    if (!post.files.length || post.files.includes(value.files[0])) {
      if (body.trim() === post.body) {
        body = value.split && files.length ? planPosts(body, value.files, true)[1]?.body ?? '' : '';
      } else if (body.startsWith(post.body + '\n')) body = body.slice(post.body.length + 1);
    }
    draft.set({ ...value, body, files });
    draft.flush();
  }
}
