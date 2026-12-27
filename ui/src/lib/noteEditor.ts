import { writable } from 'svelte/store';

export type NoteDraft = {
  key: string;
  body: string;
  saved: string;
  pending?: string;
  conflict?: string;
  failed: boolean;
};

export interface NoteDraftStorage {
  getItem(key: string): string | null;
  setItem(key: string, value: string): void;
  removeItem(key: string): void;
}

export interface NoteEditorOptions {
  storage?: NoteDraftStorage | null;
}

type PersistedNoteDraft = {
  body: string;
  saved: string;
  failed: boolean;
  conflict?: string;
};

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

function persistedSize(entry: PersistedNoteDraft) {
  return entry.body.length + entry.saved.length + (entry.conflict?.length ?? 0);
}

function readLibraryDrafts(storage: NoteDraftStorage, libraryId: string): Map<string, PersistedNoteDraft> {
  const rows = new Map<string, PersistedNoteDraft>();
  try {
    const parsed = JSON.parse(storage.getItem(noteDraftStorageKey(libraryId)) ?? '[]');
    if (!Array.isArray(parsed)) return rows;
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
        ...(value.conflict !== undefined ? { conflict: value.conflict } : {})
      });
    }
  } catch {}
  return rows;
}

function writeLibraryDraft(storage: NoteDraftStorage, key: string, value: PersistedNoteDraft | null) {
  const parsed = parseNoteKey(key);
  if (!parsed) return;
  const [libraryId, itemId] = parsed;
  const rows = readLibraryDrafts(storage, libraryId);
  rows.delete(itemId);
  const next: [string, PersistedNoteDraft][] = [];
  let remaining = noteLibraryTextLimit;
  if (value) {
    const size = persistedSize(value);
    if (size <= remaining) {
      next.push([itemId, value]);
      remaining -= size;
    }
  }
  for (const [id, entry] of rows) {
    if (next.length >= noteDraftLimit) break;
    const size = persistedSize(entry);
    if (size > remaining) continue;
    next.push([id, entry]);
    remaining -= size;
  }
  try {
    if (next.length) storage.setItem(noteDraftStorageKey(libraryId), JSON.stringify(next));
    else storage.removeItem(noteDraftStorageKey(libraryId));
  } catch {}
}

function readStoredDraft(storage: NoteDraftStorage, key: string): PersistedNoteDraft | undefined {
  const parsed = parseNoteKey(key);
  if (!parsed) return undefined;
  return readLibraryDrafts(storage, parsed[0]).get(parsed[1]);
}

function draft(key: string, body: string): NoteDraft {
  return { key, body, saved: body, failed: false };
}

export function createNoteEditor(options: NoteEditorOptions = {}) {
  const storage = options.storage ?? null;
  const edits = new Map<string, NoteDraft>();
  const removed = new WeakSet<NoteDraft>();
  let current = draft('', '');
  const state = writable(current);

  function publish(note: NoteDraft) {
    if (removed.has(note)) return;
    const unsafe = Boolean(note.key) &&
      (note.pending !== undefined || note.conflict !== undefined || note.failed || note.body !== note.saved);
    if (unsafe) {
      edits.set(note.key, note);
      if (storage) {
        writeLibraryDraft(storage, note.key, {
          body: note.body,
          saved: note.saved,
          // Persist in-flight saves as retryable so an interrupted reload can recover or conflict-check safely.
          failed: note.failed || note.pending !== undefined,
          ...(note.conflict !== undefined ? { conflict: note.conflict } : {})
        });
      }
    } else {
      if (note.key) edits.delete(note.key);
      if (storage && note.key) writeLibraryDraft(storage, note.key, null);
    }
    if (note === current) state.set(note);
  }

  function open(key: string, body: string) {
    const existing = edits.get(key);
    if (existing) {
      if (existing.pending === undefined && existing.body === body) {
        current = draft(key, body);
      } else {
        current = existing;
        if (current.pending === undefined) current.conflict = current.saved === body ? undefined : body;
      }
      publish(current);
      return;
    }
    const stored = storage ? readStoredDraft(storage, key) : undefined;
    if (stored && stored.body !== body) {
      current = {
        key,
        body: stored.body,
        saved: stored.saved,
        failed: stored.failed,
        conflict: stored.saved === body ? undefined : body
      };
    } else {
      current = draft(key, body);
    }
    publish(current);
  }

  function edit(body: string) {
    current.body = body;
    if (current.pending === undefined && current.conflict === undefined && current.body === current.saved) {
      current.failed = false;
    }
    publish(current);
  }

  function cancel(body: string) {
    current.failed = false;
    current.conflict = undefined;
    if (current.pending === undefined) current.saved = body;
    edit(current.pending ?? body);
  }

  function remove(key: string) {
    if (!key) return;
    const existing = edits.get(key);
    if (existing) {
      removed.add(existing);
      edits.delete(key);
    }
    if (storage) writeLibraryDraft(storage, key, null);
    if (current.key === key) {
      removed.add(current);
      current = draft('', '');
      state.set(current);
    }
  }

  function clear() {
    for (const note of edits.values()) removed.add(note);
    edits.clear();
    if (current.key) {
      removed.add(current);
      current = draft('', '');
      state.set(current);
    }
  }

  function unsafeToClose() {
    return edits.size > 0;
  }

  async function save(write: (body: string, expected: string) => Promise<{ conflict: string } | void>, replace = false) {
    const note = current;
    if (note.conflict !== undefined) {
      if (!replace) return false;
      note.saved = note.conflict;
      note.conflict = undefined;
    }
    if (note.pending !== undefined) {
      // A blur or another explicit save supersedes any queued revision, including an empty note.
      note.pending = note.body;
      return false;
    }
    if (note.body === note.saved && !note.failed) {
      publish(note);
      return false;
    }
    note.pending = note.body;
    note.failed = false;
    publish(note);
    try {
      for (;;) {
        const submitted: string = note.pending;
        try {
          const result = await write(submitted, note.saved);
          if (removed.has(note)) return false;
          if (result && result.conflict !== submitted) {
            note.conflict = result.conflict;
            return false;
          }
          note.saved = submitted;
        } catch (error) {
          if (removed.has(note)) return false;
          if (note.pending !== submitted) continue;
          note.failed = true;
          throw error;
        }
        if (note.pending === submitted) return current === note && note.body === submitted;
      }
    } finally {
      note.pending = undefined;
      publish(note);
    }
  }

  return { subscribe: state.subscribe, open, edit, cancel, save, remove, clear, unsafeToClose };
}

export type NoteEditor = ReturnType<typeof createNoteEditor>;
