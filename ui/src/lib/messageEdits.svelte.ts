import { getContext, onDestroy, setContext, tick } from 'svelte';
import { get } from 'svelte/store';
import { editCard } from './editRecent.ts';
import { fetchItem, HttpError, updateItem } from './api.ts';
import type { ItemWrites } from './itemWrites.ts';
import { browserNoteStorage, createNoteEditor, noteDraftKey, noteItemId } from './noteEditor.ts';
import type { Item } from './types.ts';

const context = Symbol('message edits');
export type EditSurface = 'stream' | 'thread' | 'pinned';
export type Message = Pick<Item, 'id' | 'body'>;
type Expanded = { item: Message; origin?: HTMLTextAreaElement };

export function focusMessage(input: HTMLTextAreaElement, from?: HTMLTextAreaElement) {
  input.focus({ preventScroll: true });
  if (from) input.setSelectionRange(from.selectionStart, from.selectionEnd, from.selectionDirection);
  else input.setSelectionRange(input.value.length, input.value.length);
  if (input.scrollHeight > input.clientHeight && input.value.length) {
    const caret = input.selectionDirection === 'backward' ? input.selectionStart : input.selectionEnd;
    input.scrollTop = input.scrollHeight * (caret / input.value.length) - input.clientHeight / 2;
  }
  input.closest('[data-message-editor]')?.scrollIntoView({ block: 'nearest' });
}

export function provideMessageEdits(
  library: () => string | null,
  connected: () => boolean,
  writes: ItemWrites,
  offerUndo: (message: string, run: () => Promise<void>, key: string) => void
) {
  const editor = createNoteEditor({ storage: browserNoteStorage() });
  let inline = $state.raw<{ id: string; surface: EditSurface }>();
  let expanded = $state.raw<Expanded>();
  let checking: AbortController | undefined;
  let checkingId: string | undefined;
  onDestroy(() => checking?.abort());
  const key = (id: string) => noteDraftKey(library(), id);

  function hydrate() {
    const id = library();
    if (id) editor.hydrate(id);
  }
  hydrate();

  function pause() {
    checking?.abort();
    inline = undefined;
    expanded = undefined;
  }

  function observe(item: Item) {
    if (checkingId === item.id) checkingId = undefined;
    if (expanded?.item.id === item.id) expanded = { ...expanded, item };
    editor.restored(key(item.id), item.body ?? '');
  }

  // Cached rows can match a draft by coincidence. Only fresh hub reads can retire it.
  function observePage(items: Item[], changes?: { has(id: string): boolean }) {
    if (!editor.unsafeToClose() && !expanded) return;
    for (const item of items) if (!item._queued && !changes?.has(item.id)) observe(item);
  }

  async function recheck() {
    checking?.abort();
    const scope = library();
    if (!scope || !connected() || !editor.unsafeToClose()) return;
    const request = checking = new AbortController();
    const current = () => !request.signal.aborted && scope === library() && connected();
    for (const [draftKey, draft] of get(editor.drafts)) {
      const id = noteItemId(draftKey);
      if (!id || draft.pending !== undefined) continue;
      if (!current()) return;
      // A later live read can match the base text without changing the draft's identity.
      checkingId = id;
      const relevant = () => current() && checkingId === id && get(editor.drafts).get(draftKey) === draft;
      try {
        const item = await fetchItem(id, request.signal);
        if (relevant()) observe(item);
      } catch (error) {
        if (relevant() && error instanceof HttpError && error.status === 404) deleted(id);
      }
    }
  }

  function deleted(id: string) {
    if (checkingId === id) checkingId = undefined;
    if (expanded?.item.id === id) expanded = undefined;
    if (inline?.id === id) inline = undefined;
    editor.deleted(key(id));
  }

  async function save(id: string, replace: boolean) {
    const scope = library();
    const current = () => scope === library() && connected();
    return editor.save(async (body, expected) => {
      if (!current()) throw new Error('Library changed');
      let conflict = false;
      const response = updateItem(id, { body, expected_body: expected }).catch(error => {
        if (!current() || !(error instanceof HttpError) || error.status !== 409) throw error;
        conflict = true;
        return fetchItem(id);
      });
      const updated = await writes.save(id, response);
      if (!updated && conflict) throw new Error('The post changed again');
      if (!updated) return 'superseded' as const;
      if (conflict) return { conflict: updated.body ?? '' };
    }, replace, key(id)).catch(error => {
      if (current() && error instanceof HttpError && error.status === 404) deleted(id);
      return false;
    });
  }

  function discard(draftKey: string) {
    const undo = editor.discard(draftKey);
    if (!undo) return;
    offerUndo('Edit discarded', async () => {
      if (!undo()) throw new Error('A newer edit is already open.');
    }, 'edit:' + draftKey);
  }

  function expand(item: Message, origin?: HTMLTextAreaElement) {
    expanded = { item, origin };
  }

  function resume(draftKey: string) {
    const draft = get(editor.drafts).get(draftKey);
    const id = noteItemId(draftKey);
    if (id && draft && !draft.deleted) expand({ id, body: draft.conflict ?? draft.saved });
  }

  async function collapse(input?: HTMLTextAreaElement) {
    const origin = expanded?.origin;
    expanded = undefined;
    await tick();
    if (!origin?.isConnected) return;
    focusMessage(origin, input);
  }

  const edits = {
    editor, key, save, discard, observe, observePage, recheck, deleted, hydrate, expand, resume, collapse, pause,
    get expanded() { return expanded; },
    get inline() { return inline; },
    start(id: string, surface: EditSurface) { inline = { id, surface }; },
    editing(id: string, surface: EditSurface) { return inline?.id === id && inline.surface === surface; },
    finish(id: string) {
      if (expanded?.item.id === id) expanded = undefined;
      if (inline?.id === id) inline = undefined;
    },
    fromMenu(item: Item, target: EventTarget | null) {
      const card = target instanceof Element ? target.closest<HTMLElement>('article[data-item-id], article[data-pinned-id]') : null;
      if (card?.isConnected && (card.dataset.itemId ?? card.dataset.pinnedId) === item.id && editCard(card)) return;
      expand(item);
    }
  };
  return setContext(context, edits);
}

export function useMessageEdits() {
  return getContext<ReturnType<typeof provideMessageEdits>>(context);
}
