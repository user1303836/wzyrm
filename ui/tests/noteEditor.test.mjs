import { test } from 'node:test';
import assert from 'node:assert/strict';
import { get } from 'svelte/store';
import { createNoteEditor } from '../src/lib/noteEditor.ts';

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
