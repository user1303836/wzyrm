import { writable } from 'svelte/store';

type Draft = {
  key: string;
  body: string;
  saved: string;
  pending?: string;
  failed: boolean;
};

function draft(key: string, body: string): Draft {
  return { key, body, saved: body, failed: false };
}

export function createNoteEditor() {
  const edits = new Map<string, Draft>();
  let current = draft('', '');
  const state = writable(current);

  function publish(note: Draft) {
    if (note.pending !== undefined || note.failed || note.body !== note.saved) edits.set(note.key, note);
    else edits.delete(note.key);
    if (note === current) state.set(note);
  }

  function open(key: string, body: string, focused = false) {
    if (key === current.key && focused) return;
    current = edits.get(key) ?? draft(key, body);
    state.set(current);
  }

  function edit(body: string) {
    current.body = body;
    publish(current);
  }

  function cancel(body: string) {
    current.failed = false;
    if (current.pending === undefined) current.saved = body;
    edit(current.pending ?? body);
  }

  async function save(write: (body: string) => Promise<void>) {
    const note = current;
    if (note.pending !== undefined) {
      // A blur or another explicit save supersedes any queued revision, including an empty note.
      note.pending = note.body;
      return false;
    }
    if (note.body === note.saved && !note.failed) return false;
    note.pending = note.body;
    note.failed = false;
    publish(note);
    try {
      for (;;) {
        const submitted: string = note.pending;
        try {
          await write(submitted);
          note.saved = submitted;
        } catch (error) {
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

  return { subscribe: state.subscribe, open, edit, cancel, save };
}
