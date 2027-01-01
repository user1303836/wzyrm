import { writable } from 'svelte/store';

export type NoteDraft = {
  key: string;
  body: string;
  saved: string;
  pending?: string;
  conflict?: string;
  failed: boolean;
  deleted?: boolean;
  volatile?: boolean;
};

export interface NoteDraftStorage {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
  removeItem(key: string): void;
}

export interface NoteEditorOptions {
  storage?: NoteDraftStorage | null;
}

type PersistedNoteDraft = Pick<NoteDraft, 'body' | 'saved' | 'failed' | 'conflict' | 'deleted'>;
type NoteWrite = (body: string, expected: string) => Promise<{ conflict: string } | 'superseded' | void>;

export const noteDraftLimit = 32;
const noteLibraryTextLimit = 512 * 1024;
const storagePrefix = 'wzyrm_note_edits_v1:';

export function noteDraftKey(libraryId: string | null, itemId: string) {
  return JSON.stringify([libraryId, itemId]);
}

export function noteDraftStorageKey(libraryId: string) {
  return storagePrefix + libraryId;
}

export function browserNoteStorage(): NoteDraftStorage | null {
  try {
    return typeof localStorage !== 'undefined' ? localStorage : null;
  } catch {
    return null;
  }
}

function parseNoteKey(key: string): [string, string] | null {
  if (!key) return null;
  try {
    const parsed = JSON.parse(key);
    if (Array.isArray(parsed) && parsed.length === 2 &&
        typeof parsed[0] === 'string' && parsed[0] &&
        typeof parsed[1] === 'string' && parsed[1]) {
      return [parsed[0], parsed[1]];
    }
  } catch {}
  return null;
}

export function noteItemId(key: string): string | undefined {
  return parseNoteKey(key)?.[1];
}

function persistedSize(entry: PersistedNoteDraft) {
  return entry.body.length + entry.saved.length + (entry.conflict?.length ?? 0);
}

function readLibraryDrafts(storage: NoteDraftStorage, libraryId: string) {
  const rows = new Map<string, PersistedNoteDraft>();
  try {
    const parsed = JSON.parse(storage.getItem(noteDraftStorageKey(libraryId)) ?? '[]');
    if (!Array.isArray(parsed)) return null;
    for (const row of parsed.slice(0, noteDraftLimit)) {
      if (!Array.isArray(row) || row.length !== 2 || typeof row[0] !== 'string' || !row[0]) continue;
      const value = row[1];
      if (!value || typeof value !== 'object') continue;
      if (typeof value.body !== 'string' || typeof value.saved !== 'string' || typeof value.failed !== 'boolean') continue;
      if (value.conflict !== undefined && typeof value.conflict !== 'string') continue;
      rows.set(row[0], {
        body: value.body,
        saved: value.saved,
        failed: value.failed,
        conflict: value.conflict,
        deleted: value.deleted === true || undefined
      });
    }
  } catch { return null; }
  return rows;
}

function writeLibraryDraft(storage: NoteDraftStorage, key: string, value: PersistedNoteDraft | null, previous?: PersistedNoteDraft) {
  const parsed = parseNoteKey(key);
  if (!parsed) return false;
  const [libraryId, itemId] = parsed;
  const rows = readLibraryDrafts(storage, libraryId);
  if (!rows) return false;
  // A stale window must not erase another window's draft, even when its own save succeeds.
  const stored = rows.get(itemId);
  if (stored?.body !== previous?.body || stored?.saved !== previous?.saved ||
      stored?.conflict !== previous?.conflict || stored?.failed !== previous?.failed ||
      stored?.deleted !== previous?.deleted) return false;
  if (value) {
    rows.set(itemId, value);
    if (rows.size > noteDraftLimit) return false;
    let remaining = noteLibraryTextLimit;
    for (const row of rows.values()) remaining -= persistedSize(row);
    if (remaining < 0) return false;
  } else if (!rows.delete(itemId)) return true;
  try {
    if (rows.size) storage.setItem(noteDraftStorageKey(libraryId), JSON.stringify([...rows]));
    else storage.removeItem(noteDraftStorageKey(libraryId));
    return true;
  } catch { return false; }
}

function readStoredDraft(storage: NoteDraftStorage, key: string): PersistedNoteDraft | undefined {
  const parsed = parseNoteKey(key);
  if (!parsed) return undefined;
  return readLibraryDrafts(storage, parsed[0])?.get(parsed[1]);
}

function draft(key: string, body: string): NoteDraft {
  return { key, body, saved: body, failed: false };
}

export function createNoteEditor(options: NoteEditorOptions = {}) {
  const storage = options.storage;
  const edits = new Map<string, NoteDraft>();
  const memoryOnly = new Map<string, NoteDraft>();
  const drafts = writable(new Map<string, NoteDraft>());
  const persisted = new WeakMap<NoteDraft, PersistedNoteDraft>();
  const observed = new WeakMap<NoteDraft, string>();
  const discarded = new Map<string, { latest: string; deleted?: boolean }>();
  let current = draft('', '');
  const state = writable(current);

  function select(note: NoteDraft) {
    current = note;
    state.set({ ...note });
  }

  // Keep a stable object for each in-flight writer, but give Svelte a fresh value for changed keys.
  function notify(key: string) {
    drafts.update(rows => {
      const note = edits.get(key);
      const next = new Map(rows);
      if (note) next.set(key, { ...note });
      else next.delete(key);
      return next;
    });
  }

  function publish(note: NoteDraft) {
    if (!note.key) return;
    const unsafe = note.pending !== undefined || note.conflict !== undefined || note.failed ||
      note.deleted || note.body !== note.saved;
    if (unsafe) {
      discarded.delete(note.key);
      edits.set(note.key, note);
    } else edits.delete(note.key);
    const value = unsafe ? {
      body: note.body,
      saved: note.saved,
      // An interrupted save must be checked against the hub before retrying.
      failed: note.failed || note.pending !== undefined,
      conflict: note.conflict,
      deleted: note.deleted
    } : null;
    const written = storage && writeLibraryDraft(storage, note.key, value, persisted.get(note));
    if (written && value) persisted.set(note, value);
    if (!value) persisted.delete(note);
    note.volatile = !!value && !written;
    if (note.key === current.key) select(note);
    notify(note.key);
  }

  function recover(key: string, stored: PersistedNoteDraft) {
    const note = { key, ...stored };
    persisted.set(note, stored);
    edits.set(key, note);
    if (key === current.key) select(note);
    notify(key);
    return note;
  }

  function hydrate(libraryId: string | null) {
    if (!libraryId) return;
    for (const [key, note] of memoryOnly) {
      if (parseNoteKey(key)?.[0] !== libraryId) continue;
      memoryOnly.delete(key);
      publish(note);
    }
    if (!storage) return;
    for (const [itemId, stored] of readLibraryDrafts(storage, libraryId) ?? []) {
      const key = noteDraftKey(libraryId, itemId);
      if (!edits.has(key)) recover(key, stored);
    }
  }

  function reconcile(key: string, body: string, restored = false) {
    const undo = discarded.get(key);
    if (undo) {
      undo.latest = body;
      if (restored) undo.deleted = undefined;
    }
    const note = edits.get(key);
    if (!note) {
      if (key === current.key && current.body !== body) select(draft(key, body));
      return;
    }
    if (note.deleted && !restored) return;
    if (note.pending !== undefined) {
      observed.set(note, body);
      return;
    }
    // A reload can see the old body before an interrupted write lands. Keep a later local revert.
    if (note.body === body && !(note.failed && note.saved === body)) {
      note.saved = body;
      note.failed = false;
      note.conflict = undefined;
    } else {
      const conflict = note.saved === body ? undefined : body;
      if (!note.deleted && note.conflict === conflict) return;
      note.conflict = conflict;
    }
    note.deleted = undefined;
    publish(note);
  }

  function restored(key: string, body: string) {
    reconcile(key, body, true);
  }

  function open(key: string, body: string) {
    let note = edits.get(key);
    if (!note && storage) {
      const stored = readStoredDraft(storage, key);
      if (stored) note = recover(key, stored);
    }
    reconcile(key, body);
    select(note ?? draft(key, body));
  }

  function edit(body: string, key = current.key, latestBody?: string) {
    const note = edits.get(key) ?? (key === current.key && latestBody === undefined
      ? current : draft(key, latestBody ?? ''));
    if (note.deleted) return;
    note.body = body;
    if (note.pending === undefined && note.conflict === undefined && note.body === note.saved) {
      note.failed = false;
    }
    publish(note);
  }

  function cancel(body: string) {
    current.failed = false;
    current.conflict = undefined;
    if (current.pending === undefined) current.saved = body;
    edit(current.pending ?? body);
  }

  function remove(key: string, fallback = draft('', '')) {
    if (!key) return;
    const note = edits.get(key);
    edits.delete(key);
    discarded.delete(key);
    if (storage) writeLibraryDraft(storage, key, null, note ? persisted.get(note) : readStoredDraft(storage, key));
    if (current.key === key) select(fallback);
    notify(key);
  }

  function discard(key: string) {
    const note = edits.get(key);
    if (!note || note.pending !== undefined) return;
    const undo = { latest: note.conflict ?? note.saved, deleted: note.deleted };
    remove(key, draft(key, undo.latest));
    discarded.set(key, undo);
    if (discarded.size > 50) discarded.delete(discarded.keys().next().value!);
    return () => {
      if (discarded.get(key) !== undo || edits.has(key)) return false;
      discarded.delete(key);
      persisted.delete(note);
      note.deleted = undo.deleted;
      note.conflict = note.saved === undo.latest ? undefined : undo.latest;
      if (note.body === undo.latest && !note.deleted && !(note.failed && note.saved === undo.latest)) return true;
      publish(note);
      return true;
    };
  }

  // Detach pending writers so a late response cannot consume a recovery copy.
  function detach(note: NoteDraft): NoteDraft {
    const copy = { ...note, pending: undefined, failed: note.failed || note.pending !== undefined };
    const stored = persisted.get(note);
    if (stored) persisted.set(copy, stored);
    return copy;
  }

  function deleted(key: string) {
    const undo = discarded.get(key);
    if (undo) undo.deleted = true;
    const note = edits.get(key);
    if (!note || note.deleted) return;
    const copy = detach(note);
    copy.deleted = true;
    publish(copy);
  }

  function clear() {
    for (const [key, note] of edits) {
      if (note.volatile && parseNoteKey(key)) memoryOnly.set(key, detach(note));
    }
    edits.clear();
    discarded.clear();
    drafts.set(new Map());
    select(draft('', ''));
  }

  function unsafeToClose() {
    return edits.size > 0 || memoryOnly.size > 0;
  }

  async function save(write: NoteWrite, replace = false, key?: string) {
    const note = key === undefined ? current : edits.get(key);
    if (!note || note.deleted) return false;
    if (note.conflict !== undefined) {
      if (!replace) return false;
      note.saved = note.conflict;
      note.conflict = undefined;
    }
    if (note.pending !== undefined) {
      // Only an explicit save can queue another revision, including an empty note.
      note.pending = note.body;
      publish(note);
      return false;
    }
    if (note.body === note.saved && !note.failed) {
      publish(note);
      return false;
    }
    note.pending = note.body;
    note.failed = false;
    publish(note);
    const active = () => edits.get(note.key) === note;
    try {
      for (;;) {
        const submitted: string = note.pending;
        observed.delete(note);
        try {
          const result = await write(submitted, note.saved);
          if (!active()) return false;
          if (result && result !== 'superseded' && result.conflict !== submitted) {
            if (result.conflict === note.body) note.saved = note.body;
            else note.conflict = result.conflict;
            return false;
          }
          const latest = observed.get(note);
          const superseded = result === 'superseded' ||
            (latest !== undefined && latest !== submitted && latest !== note.saved);
          note.saved = submitted;
          if (superseded) {
            if (note.body === submitted || note.body === latest) note.body = note.saved = latest ?? submitted;
            else if (latest !== submitted) note.conflict = latest;
            return false;
          }
        } catch (error) {
          if (!active()) return false;
          const latest = observed.get(note);
          if (latest !== undefined && latest !== note.saved && latest !== submitted) {
            note.conflict = latest;
            return false;
          }
          if (note.pending !== submitted) continue;
          note.failed = true;
          throw error;
        }
        if (note.pending === submitted) return (key !== undefined || current === note) && note.body === submitted;
      }
    } finally {
      note.pending = undefined;
      if (active()) publish(note);
    }
  }

  return {
    subscribe: state.subscribe, drafts: { subscribe: drafts.subscribe },
    hydrate, reconcile, open, edit, cancel, save, discard, deleted, restored, remove, clear, unsafeToClose
  };
}

export type NoteEditor = ReturnType<typeof createNoteEditor>;
