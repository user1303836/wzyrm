import assert from 'node:assert/strict';
import { test } from 'node:test';
import { getEffectiveHubUrl } from '../src/lib/api.ts';
import {
  createShelfReferenceAttemptStore,
  createShelfReferenceSender,
  deletedCaptureMessage,
  shelfEntriesKey,
  uncertainShelfSendMessage
} from '../src/lib/capture.ts';
import {
  captureShelfSendFocusTarget,
  initialShelfDestinationState,
  reconcileShelfDestination,
  resolveShelfSendFocusCandidates,
  restoreShelfSendFocus,
  selectShelfDestination
} from '../src/lib/shelfSend.ts';

function mockControl(opts = {}) {
  const control = {
    isConnected: true,
    open: true,
    disabled: false,
    hidden: false,
    dataset: opts.dataset ?? {},
    children: opts.children ?? [],
    ownerDocument: opts.ownerDocument ?? globalThis.document,
    focused: false,
    focusOptions: null,
    scrolledIntoView: null,
    contains(node) {
      if (node === this) return true;
      return this.children.some((child) => child === node || child.contains?.(node));
    },
    closest(selector) {
      if (selector === '[data-target-id]' && this.dataset?.targetId) return this;
      return this.parent?.closest?.(selector) ?? null;
    },
    matches(selector) {
      if (selector === ':disabled') return Boolean(this.disabled);
      return false;
    },
    hasAttribute(name) {
      return name === 'disabled' && Boolean(this.disabled);
    },
    getAttribute() {
      return null;
    },
    getClientRects() {
      return this.hidden ? [] : [{ width: 100, height: 30 }];
    },
    focus(options) {
      this.focused = true;
      this.focusOptions = options ?? null;
      if (this.ownerDocument) this.ownerDocument.activeElement = this;
    },
    scrollIntoView(options) {
      this.scrolledIntoView = options;
    }
  };
  Object.setPrototypeOf(control, globalThis.HTMLElement.prototype);
  return control;
}

function setupMockDom(t) {
  const prevDoc = globalThis.document;
  const prevEl = globalThis.HTMLElement;
  class FakeHTMLElement {}
  const body = Object.create(FakeHTMLElement.prototype);
  const doc = { body, activeElement: body };
  body.ownerDocument = doc;
  body.focus = () => { doc.activeElement = body; };
  globalThis.HTMLElement = FakeHTMLElement;
  globalThis.document = doc;
  t.after(() => {
    globalThis.document = prevDoc;
    globalThis.HTMLElement = prevEl;
  });
  return { doc, body };
}

function setupMockStorage(t) {
  const prev = globalThis.localStorage;
  const map = new Map();
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true,
    value: {
      getItem: (k) => (map.has(k) ? map.get(k) : null),
      setItem: (k, v) => map.set(k, String(v)),
      removeItem: (k) => map.delete(k)
    }
  });
  t.after(() => {
    if (prev === undefined) delete globalThis.localStorage;
    else Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: prev });
  });
  return map;
}

const general = { id: 'ch-general', slug: 'general', name: 'general', kind: 'channel' };
const notes = { id: 'ch-notes', slug: 'notes', name: 'notes', kind: 'channel' };
const winter = { id: 'ch-winter', slug: 'winter-survey', name: 'Winter survey', kind: 'channel' };
const archive = { id: 'ch-archive', slug: 'archive', name: 'Archive', kind: 'channel' };
const expiring = { id: 'ch-temp', slug: 'temp', name: 'Temp', kind: 'channel', default_ttl_sec: 3600 };
const scratchpad = { id: 'ch-scratch', slug: '_', name: 'Scratchpad', kind: 'scratchpad' };

test('ShelfSend destination reconciliation keeps renames, follows merge redirects, and never falls back to #general on deletion (#51)', () => {
  const channels = [scratchpad, general, notes, winter, expiring];
  const initial = initialShelfDestinationState(channels, general);
  assert.equal(initial.destination, general.id);
  assert.equal(initial.trackedLabel, '#general');
  assert.equal(initial.missingMessage, '');

  // Expiring current channel falls back to permanent destination only on initial open.
  const fromExpiring = initialShelfDestinationState(channels, expiring);
  assert.equal(fromExpiring.destination, general.id);

  // User picks #Winter survey.
  const picked = selectShelfDestination(channels, winter.id);
  assert.equal(picked.destination, winter.id);
  assert.equal(picked.trackedLabel, '#Winter survey');

  // Rename of the same channel keeps selection without disrupting or clearing errors.
  const renamedWinter = { ...winter, name: 'Winter 2026', slug: 'winter-2026' };
  const afterRename = reconcileShelfDestination(picked, [scratchpad, general, notes, renamedWinter, expiring]);
  assert.equal(afterRename.changed, true);
  assert.equal(afterRename.clearedError, false);
  assert.equal(afterRename.state.destination, winter.id);
  assert.equal(afterRename.state.trackedLabel, '#Winter 2026');
  assert.equal(afterRename.state.missingMessage, '');

  // True deletion clears destination, never switches to #general, and names the deleted channel.
  const afterDelete = reconcileShelfDestination(afterRename.state, [scratchpad, general, notes, expiring]);
  assert.equal(afterDelete.changed, true);
  assert.equal(afterDelete.clearedError, true);
  assert.equal(afterDelete.state.destination, '');
  assert.match(afterDelete.state.missingMessage, /#Winter 2026 was deleted/);

  // A later channel created with the same name (new ID) must not auto-select over the deleted state.
  const recreated = { id: 'ch-winter-new', slug: 'winter-2026', name: 'Winter 2026', kind: 'channel' };
  const afterRecreate = reconcileShelfDestination(afterDelete.state, [scratchpad, general, notes, recreated]);
  assert.equal(afterRecreate.changed, false);
  assert.equal(afterRecreate.state.destination, '');
  assert.match(afterRecreate.state.missingMessage, /#Winter 2026 was deleted/);

  // Explicit user selection clears the deleted alert.
  const chosenNotes = selectShelfDestination([scratchpad, general, notes, recreated], notes.id);
  assert.equal(chosenNotes.destination, notes.id);
  assert.equal(chosenNotes.missingMessage, '');

  // Known channel merge redirect follows the permanent merge target cleanly.
  const redirects = { by_id: { [winter.id]: archive.id }, by_slug: { 'winter-survey': archive.id } };
  const afterMerge = reconcileShelfDestination(picked, [scratchpad, general, notes, archive], redirects);
  assert.equal(afterMerge.changed, true);
  assert.equal(afterMerge.clearedError, true);
  assert.equal(afterMerge.state.destination, archive.id);
  assert.equal(afterMerge.state.trackedLabel, '#Archive');
  assert.equal(afterMerge.state.missingMessage, '');

  // Merge into an expiring channel clears destination with an explicit alert instead of falling back to #general.
  const expiringRedirects = { by_id: { [winter.id]: expiring.id }, by_slug: { 'winter-survey': expiring.id } };
  const afterExpiringMerge = reconcileShelfDestination(picked, [scratchpad, general, notes, expiring], expiringRedirects);
  assert.equal(afterExpiringMerge.state.destination, '');
  assert.match(afterExpiringMerge.state.missingMessage, /#Winter survey was merged into #Temp, which expires automatically/);

  // Channel becoming expiring in place clears destination with an explicit alert instead of falling back to #general.
  const winterWithTTL = { ...winter, default_ttl_sec: 86400 };
  const afterTTL = reconcileShelfDestination(picked, [scratchpad, general, notes, winterWithTTL]);
  assert.equal(afterTTL.state.destination, '');
  assert.match(afterTTL.state.missingMessage, /#Winter survey now expires automatically/);
});

test('ShelfSend focus capture and restoration restores exact control or clean fallback (#50)', (t) => {
  const { doc, body } = setupMockDom(t);
  const search = mockControl({ ownerDocument: doc });
  const notesBtn = mockControl({ ownerDocument: doc, dataset: { targetId: notes.id } });
  const archiveBtn = mockControl({ ownerDocument: doc, dataset: { targetId: archive.id } });
  const noteInput = mockControl({ ownerDocument: doc });
  const selectEl = mockControl({ ownerDocument: doc });
  const saveBtn = mockControl({ ownerDocument: doc });
  const closeBtn = mockControl({ ownerDocument: doc });
  const panel = mockControl({
    ownerDocument: doc,
    children: [search, notesBtn, archiveBtn, noteInput, selectEl, saveBtn, closeBtn]
  });
  const dialog = mockControl({ ownerDocument: doc, children: [panel] });

  const destMap = new Map([
    [notes.id, notesBtn],
    [archive.id, archiveBtn]
  ]);
  const controls = {
    dialog,
    panel,
    search,
    note: noteInput,
    select: selectEl,
    save: saveBtn,
    close: closeBtn,
    findDestination: (id) => destMap.get(id) ?? null
  };

  // Capture destination button and restore back to it after busy clears (from parked dialog focus).
  notesBtn.focus();
  const destTarget = captureShelfSendFocusTarget(doc.activeElement, controls, notes.id);
  assert.deepEqual(destTarget, { kind: 'destination', id: notes.id });
  dialog.focus();
  const restoredNotes = restoreShelfSendFocus(destTarget, controls, doc.activeElement);
  assert.equal(restoredNotes, notesBtn);
  assert.equal(doc.activeElement, notesBtn);
  assert.deepEqual(notesBtn.scrolledIntoView, { block: 'nearest', inline: 'nearest' });

  // If that destination merged while in flight, restore to the merged destination button.
  notesBtn.isConnected = false;
  dialog.focus();
  const restoredMerged = restoreShelfSendFocus(destTarget, controls, doc.activeElement, archive.id);
  assert.equal(restoredMerged, archiveBtn);
  assert.equal(doc.activeElement, archiveBtn);

  // If that destination disappeared entirely, fall back to search input (not body).
  archiveBtn.isConnected = false;
  body.focus();
  const restoredSearch = restoreShelfSendFocus(destTarget, controls, doc.activeElement);
  assert.equal(restoredSearch, search);
  assert.equal(doc.activeElement, search);

  // Capture Save button and restore to Save on 503 failure, or fall back to select if Save is disabled.
  saveBtn.focus();
  const saveTarget = captureShelfSendFocusTarget(doc.activeElement, controls);
  assert.deepEqual(saveTarget, { kind: 'save' });
  dialog.focus();
  assert.equal(restoreShelfSendFocus(saveTarget, controls, doc.activeElement), saveBtn);
  saveBtn.disabled = true;
  dialog.focus();
  assert.equal(restoreShelfSendFocus(saveTarget, controls, doc.activeElement), selectEl);

  // Capture Optional note input when Enter submits from note field.
  noteInput.focus();
  const noteTarget = captureShelfSendFocusTarget(doc.activeElement, controls);
  assert.deepEqual(noteTarget, { kind: 'note' });
  dialog.focus();
  assert.equal(restoreShelfSendFocus(noteTarget, controls, doc.activeElement), noteInput);

  // Do not yank focus if the user already focused another enabled control inside the open dialog.
  search.focus();
  assert.equal(restoreShelfSendFocus(noteTarget, controls, doc.activeElement), null);
  assert.equal(doc.activeElement, search);

  // Fallback candidate ordering for search and dialog targets.
  assert.equal(resolveShelfSendFocusCandidates({ kind: 'search' }, controls)[0], search);
  assert.equal(resolveShelfSendFocusCandidates({ kind: 'dialog' }, controls)[0], search);
});

test('Shelf send attempts persist across dialog dismiss/reopen and cross-window storage without blocking deliberate resends (#53)', async (t) => {
  const storage = setupMockStorage(t);
  let nowMs = 1_000_000;
  const storeA = createShelfReferenceAttemptStore({ persist: true, now: () => nowMs });
  const storeB = createShelfReferenceAttemptStore({ persist: true, now: () => nowMs });

  const calls = [];
  t.mock.method(globalThis, 'fetch', async (url, { body }) => {
    const parsed = JSON.parse(body);
    calls.push({ url: String(url), captureId: parsed.capture_id, body: parsed.body, entries: parsed.metadata.shelf_entries });
    if (calls.length === 1) throw new TypeError('Failed to fetch');
    if (calls.length === 2) return Response.json({ id: 'item-saved-once', channel_id: notes.id }, { status: 200 });
    return Response.json({ id: 'item-second-' + calls.length, channel_id: notes.id }, { status: 201 });
  });

  const entries = [{ item_id: 'i1', attachment_id: 'a1' }, { item_id: 'i2', attachment_id: 'a2' }];
  const sender1 = createShelfReferenceSender({ store: storeA, scope: 'lib-1' });

  // First send drops response after committing: must show plain-English uncertain message (not raw Failed to fetch).
  await assert.rejects(
    sender1(notes.id, 'Survey note', entries),
    (err) => {
      assert.equal(err.message, uncertainShelfSendMessage);
      assert.doesNotMatch(err.message, /Failed to fetch/);
      return true;
    }
  );
  assert.ok(storage.has('wzyrm_shelf_pending_send:lib-1'));

  // Simulate dialog dismiss + reopen in a brand-new sender (or detached Shelf window reading the same library scope).
  const pending = storeB.findForEntries(getEffectiveHubUrl(), 'lib-1', shelfEntriesKey(entries));
  assert.equal(pending.length, 1);
  assert.equal(pending[0].uncertain, true);
  assert.equal(pending[0].channelId, notes.id);
  assert.equal(pending[0].body, 'Survey note');

  const sender2 = createShelfReferenceSender({ store: storeB, scope: 'lib-1' });
  const recovered = await sender2(notes.id, 'Survey note', entries);
  assert.equal(recovered.id, 'item-saved-once');
  assert.equal(calls.length, 2);
  assert.equal(calls[0].captureId, calls[1].captureId);
  assert.equal(storage.has('wzyrm_shelf_pending_send:lib-1'), false);

  // Deliberate second send after confirmed success uses a brand-new capture_id.
  const sender3 = createShelfReferenceSender({ store: storeA, scope: 'lib-1' });
  const second = await sender3(notes.id, 'Survey note', entries);
  assert.equal(second.id, 'item-second-3');
  assert.equal(calls.length, 3);
  assert.notEqual(calls[2].captureId, calls[1].captureId);
});

test('Shelf send attempt fingerprints isolate entries order, notes, channels, scopes, merges, and 4xx/410 resets (#53)', async (t) => {
  setupMockStorage(t);
  let nowMs = 2_000_000;
  const store = createShelfReferenceAttemptStore({ persist: true, now: () => nowMs });
  const captureIds = [];
  let mode = 'drop';

  t.mock.method(globalThis, 'fetch', async (_, { body }) => {
    const parsed = JSON.parse(body);
    captureIds.push(parsed.capture_id);
    if (mode === 'drop') throw new TypeError('Failed to fetch');
    if (mode === '404') return Response.json({ error: 'not found' }, { status: 404 });
    if (mode === '410') return Response.json({ code: 'capture_deleted', error: 'deleted' }, { status: 410 });
    return Response.json({ id: 'ok-' + captureIds.length }, { status: 200 });
  });

  const a = [{ item_id: 'i1', attachment_id: 'a1' }, { item_id: 'i2', attachment_id: 'a2' }];
  const reversed = [a[1], a[0]];

  const s1 = createShelfReferenceSender({ store, scope: 'lib-x' });
  await assert.rejects(s1(winter.id, '', a), /response lost/);
  // Reordered entries must NOT reuse the same capture_id (would cause hub 409).
  await assert.rejects(s1(winter.id, '', reversed), /response lost/);
  // Different note must NOT reuse the same capture_id.
  await assert.rejects(s1(winter.id, 'different note', a), /response lost/);
  assert.equal(new Set(captureIds).size, 3);

  // Merge redirect from winter -> archive reuses winter's original capture_id cleanly.
  mode = 'ok';
  const mergedSender = createShelfReferenceSender({
    store,
    scope: 'lib-x',
    resolveChannelId: (id) => (id === winter.id ? archive.id : id)
  });
  await mergedSender(archive.id, '', a);
  assert.equal(captureIds[3], captureIds[0]);

  // Definitive 404 and 410 clear the stored capture_id so a subsequent retry gets a fresh ID.
  mode = '404';
  await assert.rejects(s1(notes.id, '', a), /no longer available/);
  mode = '410';
  await assert.rejects(s1(notes.id, '', a), new RegExp(deletedCaptureMessage));
  assert.notEqual(captureIds[4], captureIds[5]);
  mode = 'ok';
  await s1(notes.id, '', a);
  assert.notEqual(captureIds[5], captureIds[6]);

  // Expired unconfirmed attempts are pruned automatically.
  mode = 'drop';
  await assert.rejects(s1(notes.id, 'ttl-check', a), /response lost/);
  const droppedId = captureIds.at(-1);
  nowMs += 31 * 60 * 1000;
  mode = 'ok';
  await s1(notes.id, 'ttl-check', a);
  assert.notEqual(captureIds.at(-1), droppedId);
});
