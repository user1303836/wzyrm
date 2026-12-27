import { test } from 'node:test';
import assert from 'node:assert/strict';
import { get } from 'svelte/store';
import { createNoteEditor, noteDraftKey, noteDraftStorageKey } from '../src/lib/noteEditor.ts';

function setup() {
  const editor = createNoteEditor();
  editor.open('A', 'Original');
  const writes = [];
  const save = () => editor.save(body => new Promise((resolve, reject) => writes.push({ body, resolve, reject })));
  return { editor, writes, save };
}

test('a blur during a slow save sends the latest revision after the first response', async () => {
  const { editor, writes, save } = setup();
  editor.edit('First save.');
  const done = save();
  editor.edit('First save. Second edit.');
  await save();
  assert.equal(writes.length, 1);
  editor.open('A', 'First save.');
  assert.equal(get(editor).body, 'First save. Second edit.');
  writes[0].resolve();
  await Promise.resolve();
  assert.deepEqual(writes.map(w => w.body), ['First save.', 'First save. Second edit.']);
  assert.equal(get(editor).pending, 'First save. Second edit.');
  writes[1].resolve();
  assert.equal(await done, true);
  assert.equal(get(editor).saved, 'First save. Second edit.');
  assert.equal(get(editor).pending, undefined);
});

test('continued typing is neither overwritten nor marked saved by an older response', async () => {
  const { editor, writes, save } = setup();
  editor.edit('One');
  const done = save();
  editor.edit('One more');
  writes[0].resolve();
  assert.equal(await done, false);
  editor.open('A', 'One');
  assert.equal(get(editor).body, 'One more');
  const blur = save();
  assert.equal(writes[1].body, 'One more');
  writes[1].resolve();
  assert.ok(await blur);
});

test('an untouched Inspector tracks live changes and starts the next edit from the new version', async () => {
  const { editor } = setup();
  editor.open('A', 'From phone');
  assert.equal(get(editor).body, 'From phone');
  const writes = [];
  const write = async (body, expected) => { writes.push({ body, expected }); };
  assert.equal(await editor.save(write), false);
  editor.edit('From phone plus more');
  assert.ok(await editor.save(write));
  assert.deepEqual(writes, [{ body: 'From phone plus more', expected: 'From phone' }]);
});

test('a dirty note keeps both versions and waits for an explicit choice even after reopening', async () => {
  const { editor, save, writes } = setup();
  editor.edit('Mine');
  editor.open('A', 'From phone');
  assert.equal(await save(), false);
  assert.deepEqual(writes, []);
  editor.open('B', 'Other');
  editor.open('A', 'From phone');
  assert.equal(get(editor).body, 'Mine');
  assert.equal(get(editor).conflict, 'From phone');
  const versions = [];
  await editor.save(async (body, expected) => { versions.push([body, expected]); }, true);
  assert.deepEqual(versions, [['Mine', 'From phone']]);
  assert.equal(get(editor).conflict, undefined);
});

test('a conflict returned mid-save stops queued edits, including when the newer note is empty', async () => {
  const { editor, save, writes } = setup();
  editor.edit('Mine');
  const pending = save();
  editor.edit('Mine plus more');
  await save();
  writes[0].resolve({ conflict: '' });
  assert.equal(await pending, false);
  assert.equal(get(editor).body, 'Mine plus more');
  assert.equal(get(editor).conflict, '');
  assert.equal(await save(), false);
  editor.cancel('');
  assert.equal(get(editor).body, '');
  assert.equal(await save(), false);
  assert.equal(writes.length, 1);
});

test('coalesced saves support clearing text, reverting to the original, and Escape during a save', async () => {
  for (const final of ['', 'Original', 'First']) {
    const { editor, writes, save } = setup();
    editor.edit('First');
    const done = save();
    editor.edit('Discarded');
    if (final === 'First') editor.cancel('Original');
    else {
      await save();
      editor.edit(final);
    }
    await save();
    writes[0].resolve();
    await Promise.resolve();
    if (final !== 'First') writes[1].resolve();
    assert.equal(await done, true);
    assert.deepEqual(writes.map(w => w.body), final === 'First' ? ['First'] : ['First', final]);
    assert.equal(get(editor).saved, final);
  }
});

test('a failed save after closing belongs to the original note and can be retried', async () => {
  const { editor, writes, save } = setup();
  editor.edit('Keep this');
  const done = save();
  editor.open('', '');
  editor.open('B', 'Other');
  writes[0].reject(new Error('offline'));
  await assert.rejects(done, /offline/);
  assert.equal(get(editor).body, 'Other');
  assert.equal(get(editor).failed, false);
  editor.open('A', 'Original');
  assert.equal(get(editor).body, 'Keep this');
  assert.equal(get(editor).failed, true);
  const retry = save();
  assert.equal(writes[1].body, 'Keep this');
  writes[1].resolve();
  assert.ok(await retry);
  editor.open('A', 'Updated elsewhere');
  assert.equal(get(editor).body, 'Updated elsewhere');
});

test('switching notes allows independent saves and does not flash success for the wrong note', async () => {
  const { editor, writes, save } = setup();
  editor.edit('One');
  const first = save();
  editor.edit('Two');
  await save();
  editor.open('B', 'Other');
  editor.edit('Other edit');
  const next = save();
  writes[0].reject(new Error('first write failed'));
  await Promise.resolve();
  assert.equal(writes[2].body, 'Two');
  writes[2].resolve();
  assert.equal(await first, false);
  assert.equal(get(editor).pending, 'Other edit');
  writes[1].resolve();
  assert.ok(await next);
});

function memoryStorage(opts = {}) {
  const data = new Map();
  return {
    data,
    getItem: key => data.get(key) ?? null,
    setItem: (key, value) => {
      if (opts.throwOnSet) throw new Error('QuotaExceededError');
      data.set(key, value);
    },
    removeItem: key => { data.delete(key); }
  };
}

test('unsafeToClose covers dirty, failed, conflicting, and pending edits even when closed or switched away, and clears on resolution', async () => {
  const storage = memoryStorage();
  const editor = createNoteEditor({ storage });
  const keyA = noteDraftKey('lib-1', 'item-a');
  const keyB = noteDraftKey('lib-1', 'item-b');
  assert.equal(editor.unsafeToClose(), false);

  // Dirty edit stays unsafe even when drawer closes or another item opens.
  editor.open(keyA, 'Original');
  editor.edit('Unsaved');
  assert.equal(editor.unsafeToClose(), true);
  editor.open('', '');
  assert.equal(editor.unsafeToClose(), true);
  editor.open(keyB, 'Other');
  assert.equal(editor.unsafeToClose(), true);

  // Reverting back to original clears unsafe state and persisted storage.
  editor.open(keyA, 'Original');
  editor.edit('Original');
  assert.equal(editor.unsafeToClose(), false);
  assert.equal(storage.getItem(noteDraftStorageKey('lib-1')), null);

  // Failed save stays unsafe when closed and clears on Escape/cancel.
  editor.edit('Will fail');
  await assert.rejects(editor.save(async () => { throw new Error('503'); }), /503/);
  editor.open('', '');
  assert.equal(editor.unsafeToClose(), true);
  editor.open(keyA, 'Original');
  editor.cancel('Original');
  assert.equal(editor.unsafeToClose(), false);
  assert.equal(storage.getItem(noteDraftStorageKey('lib-1')), null);

  // Conflict stays unsafe across switches and clears on Use latest or Save my version.
  editor.edit('Mine');
  editor.open(keyA, 'Remote v2');
  assert.equal(get(editor).conflict, 'Remote v2');
  editor.open(keyB, 'Other');
  assert.equal(editor.unsafeToClose(), true);
  editor.open(keyA, 'Remote v2');
  editor.cancel('Remote v2');
  assert.equal(editor.unsafeToClose(), false);
  assert.equal(storage.getItem(noteDraftStorageKey('lib-1')), null);

  // In-flight pending save stays unsafe while closed and clears once resolved.
  editor.edit('In flight');
  let finish;
  const saving = editor.save(() => new Promise(resolve => { finish = resolve; }));
  editor.open('', '');
  assert.equal(editor.unsafeToClose(), true);
  finish();
  await saving;
  assert.equal(editor.unsafeToClose(), false);
  assert.equal(storage.getItem(noteDraftStorageKey('lib-1')), null);
});

test('persisted note drafts survive reload per (libraryId, itemId), surface conflicts without overwriting remote, and clear on save or discard', async () => {
  const storage = memoryStorage();
  const keyA = noteDraftKey('lib-1', 'item-a');
  const keyB = noteDraftKey('lib-1', 'item-b');
  const keyOtherLib = noteDraftKey('lib-2', 'item-a');

  // 1) Dirty edit (including clearing to empty string) recovers after simulated reload.
  const tab1 = createNoteEditor({ storage });
  tab1.open(keyA, 'Original A');
  tab1.edit('Recovered A');
  tab1.open(keyB, 'Original B');
  tab1.edit('');
  assert.ok(storage.getItem(noteDraftStorageKey('lib-1')));
  assert.equal(storage.getItem(noteDraftStorageKey('lib-2')), null);

  const tab2 = createNoteEditor({ storage });
  // Isolated per library.
  tab2.open(keyOtherLib, 'Original A');
  assert.equal(get(tab2).body, 'Original A');
  assert.equal(tab2.unsafeToClose(), false);

  tab2.open(keyA, 'Original A');
  assert.equal(get(tab2).body, 'Recovered A');
  assert.equal(get(tab2).failed, false);
  assert.equal(get(tab2).conflict, undefined);
  assert.equal(tab2.unsafeToClose(), true);

  tab2.open(keyB, 'Original B');
  assert.equal(get(tab2).body, '');
  assert.equal(get(tab2).saved, 'Original B');

  // 2) Remote change while away surfaces conflict UI and refuses silent overwrite.
  const tab3 = createNoteEditor({ storage });
  tab3.open(keyA, 'Remote v2');
  assert.equal(get(tab3).body, 'Recovered A');
  assert.equal(get(tab3).conflict, 'Remote v2');
  const writes = [];
  assert.equal(await tab3.save(async (body, expected) => { writes.push([body, expected]); }), false);
  assert.deepEqual(writes, []);
  // Save my version sends expected=Remote v2 and clears storage + unsafeToClose.
  assert.equal(await tab3.save(async (body, expected) => { writes.push([body, expected]); }, true), true);
  assert.deepEqual(writes, [['Recovered A', 'Remote v2']]);
  assert.equal(tab3.unsafeToClose(), false);

  // 3) Interrupted in-flight save recovers as retryable if uncommitted, or cleans up if committed.
  const tab4 = createNoteEditor({ storage });
  tab4.open(keyA, 'Base');
  tab4.edit('Pending edit');
  void tab4.save(() => new Promise(() => {}));
  // Reload while uncommitted -> recovers with failed=true so Retry save is offered.
  const tab5 = createNoteEditor({ storage });
  tab5.open(keyA, 'Base');
  assert.equal(get(tab5).body, 'Pending edit');
  assert.equal(get(tab5).failed, true);
  assert.equal(tab5.unsafeToClose(), true);
  // Reload when server actually committed it -> cleans up storage cleanly.
  const tab6 = createNoteEditor({ storage });
  tab6.open(keyA, 'Pending edit');
  assert.equal(get(tab6).body, 'Pending edit');
  assert.equal(get(tab6).failed, false);
  assert.equal(tab6.unsafeToClose(), false);
  // Discard remaining keyB so lib-1 storage key is removed completely.
  tab6.open(keyB, 'Original B');
  tab6.cancel('Original B');
  assert.equal(storage.getItem(noteDraftStorageKey('lib-1')), null);
});

test('remove() discards deleted post edits even mid-save, clear() preserves disk drafts across library switch, and storage errors fail safely', async () => {
  const storage = memoryStorage();
  const keyA = noteDraftKey('lib-1', 'item-a');
  const editor = createNoteEditor({ storage });
  editor.open(keyA, 'Original');
  editor.edit('Unsaved');
  let rejectWrite;
  const pending = editor.save(() => new Promise((_, reject) => { rejectWrite = reject; }));
  editor.remove(keyA);
  assert.equal(editor.unsafeToClose(), false);
  assert.equal(storage.getItem(noteDraftStorageKey('lib-1')), null);
  rejectWrite(new Error('404'));
  assert.equal(await pending, false);
  assert.equal(editor.unsafeToClose(), false);
  assert.equal(storage.getItem(noteDraftStorageKey('lib-1')), null);

  // clear() drops in-memory unsafe state on library switch while keeping persisted backup.
  editor.open(keyA, 'Original');
  editor.edit('Keep for later');
  editor.clear();
  assert.equal(editor.unsafeToClose(), false);
  assert.ok(storage.getItem(noteDraftStorageKey('lib-1')));
  editor.open(keyA, 'Original');
  assert.equal(get(editor).body, 'Keep for later');

  // Storage quota failures never throw and keep in-memory beforeunload protection active.
  const full = createNoteEditor({ storage: memoryStorage({ throwOnSet: true }) });
  full.open(keyA, 'Original');
  full.edit('Still protected');
  assert.equal(full.unsafeToClose(), true);
});
