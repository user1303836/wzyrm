import assert from 'node:assert/strict';
import { test } from 'node:test';
import { channelIndex } from '../src/lib/channels.ts';
import { ShelfStore, shelfEntry, shelfFiles, collectionEntries, shelfTargets, shareGrants } from '../src/lib/shelf.ts';

const note = { id: 'note', channel_slug: 'ideas', body: 'A note / a link?\ncontinued', updated_at: '2026-01-01' };
const a = { id: 'a', item_id: 'one', filename: 'mix.wav', mime_type: 'audio/wav', waveform: [0, 0.4] };
const b = { id: 'b', item_id: 'one', filename: 'cover.png', mime_type: 'image/png', thumb_url: '/thumb', extracted_text: 'OCR' };
const item = { id: 'one', body: 'First item', channel_slug: 'audio', attachments: [a, b], refs: [{ target: note }] };

function storage(t) {
  const values = new Map();
  const win = new EventTarget();
  Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: {
    getItem: (key) => values.get(key), setItem: (key, val) => values.set(key, val)
  } });
  globalThis.window = win;
  t.after(() => {
    delete globalThis.window;
    delete globalThis.localStorage;
  });
  return values;
}

test('exact targets stay ordered across different channels and multiple files from one post', () => {
  const entries = [shelfEntry(item, b), shelfEntry(note), shelfEntry(item, a)];
  const saved = { metadata: { kind: 'shelf_collection', shelf_entries: shelfTargets(entries) },
    refs: [item, note].map(target => ({ target, target_item_id: target.id })) };
  assert.deepEqual(collectionEntries(saved), entries);
  assert.deepEqual(shelfFiles(entries).map(file => file.id), ['b', 'note-note', 'a']);
  assert.equal(shelfFiles(entries)[1].content_url, '/api/v1/items/note/text?v=2026-01-01');
  assert.deepEqual(shelfFiles([entries[0], shelfEntry(item)]).map(file => file.id), ['b', 'a']);
  assert.deepEqual(shelfFiles([entries[0]]), [{ id: 'b', item_id: 'one', filename: 'cover.png', mime_type: 'image/png', thumb_url: '/thumb' }]);
  assert.equal(entries[0].item.attachments, undefined);
  assert.equal(entries[0].item.refs, undefined);
  assert.equal(entries[2].attachment.waveform, undefined);
  saved.refs[0].target = { ...item, attachments: [a] };
  assert.deepEqual(collectionEntries(saved).map(entry => entry.key), ['item:note', 'attachment:a']);
  assert.throws(() => shelfEntry(note, b));
  assert.throws(() => shelfEntry({ ...note, _queued: true }));
});

test('per-library shelves survive navigation, reorder, reload, collapse, clear and undo', async (t) => {
  storage(t);
  localStorage.setItem('wzyrm_shelf:A', 'bad record');
  const store = new ShelfStore('A');
  const other = new ShelfStore('B');
  const values = [shelfEntry(item, a), shelfEntry(item, b)];
  await store.add([...values, values[0]]);
  await store.setChannel('audio');
  await store.move('attachment:b', 'attachment:a');
  await store.collapse(true);
  let snapshot;
  const stop = new ShelfStore('A').subscribe((value) => snapshot = value);
  assert.deepEqual(snapshot.entries.map(entry => entry.key), ['attachment:b', 'attachment:a']);
  assert.equal(snapshot.collapsed, true);
  assert.equal(snapshot.channel, 'audio');
  stop();
  assert.equal((await other.restore()).entries.length, 0);
  await store.remove();
  await store.remove();
  await store.add([shelfEntry(note)]);
  const restored = await new ShelfStore('A').restore();
  assert.deepEqual(restored.entries.map(entry => entry.key), ['attachment:b', 'attachment:a', 'item:note']);
  assert.deepEqual(restored.lastClearedShelf, []);
  assert.equal(restored.collapsed, false);
  await assert.rejects(new ShelfStore(null).add(values));
});

test('native signals and storage events refresh other windows without echo and unsubscribe on teardown', async (t) => {
  const local = storage(t);
  const listeners = new Set();
  let count = 0;
  const events = {
    listen: async (fn) => { listeners.add(fn); return () => listeners.delete(fn); },
    emit: async (id) => { count++; listeners.forEach(fn => fn(id)); }
  };
  const primary = new ShelfStore('A', events);
  let state;
  const stop = new ShelfStore('A', events).subscribe((value) => state = value);
  await primary.add([shelfEntry(note)]);
  assert.equal(state.entries.length, 1);
  assert.equal(count, 1);
  await new ShelfStore('A').remove();
  window.dispatchEvent(Object.assign(new Event('storage'), { key: [...local.keys()][0] }));
  assert.equal(state.entries.length, 0);
  assert.equal(state.lastClearedShelf[0].key, 'item:note');
  localStorage.setItem = () => { throw new Error('quota'); };
  await assert.rejects(primary.restore(), /Could not save/);
  assert.equal(state.entries.length, 0);
  stop();
  await Promise.resolve();
  assert.equal(listeners.size, 0);
});

test('explicit files take precedence over a duplicate parent even on mixed shelves', () => {
  const targets = shelfTargets([shelfEntry(item), shelfEntry(note), shelfEntry(item, b)]);
  assert.deepEqual(shareGrants(targets), { item_ids: ['note'], attachment_ids: ['b'], include_post: false });
  assert.deepEqual(shareGrants(targets, true), { item_ids: ['note'], attachment_ids: ['b'], include_post: true });
});

test('removed files cannot turn into a parent or sibling on restore', async (t) => {
  storage(t);
  const store = new ShelfStore('library');
  await store.add([shelfEntry(item, a), shelfEntry(item, b)]);
  await store.remove();
  await store.reconcile(item.id, { ...item, attachments: [b] });
  const state = await store.restore();
  assert.deepEqual(shelfFiles(state.entries).map((file) => file.id), ['b']);
});

test('channel renames update shelf files, the post destination and undo in this library only', async (t) => {
  storage(t);
  const store = new ShelfStore('rename');
  const other = new ShelfStore('unrelated');
  await store.add([shelfEntry({ ...item, channel_id: 'a' }, a)]);
  await store.remove();
  await store.add([shelfEntry(note), shelfEntry(item, b)]);
  await store.setChannel('audio');
  await other.add([shelfEntry(item, b)]);
  const index = channelIndex([{ id: 'a', slug: 'mixes' }], [{ id: 'a', slug: 'audio' }]);
  const updated = await store.syncChannels(index);
  assert.equal(updated.channel, 'mixes');
  assert.equal(updated.channelId, 'a');
  assert.equal(updated.lastClearedShelf[0].item.channel_slug, 'mixes');
  const restored = await new ShelfStore('rename').restore();
  assert.deepEqual(restored.entries.map((e) => e.item.channel_slug), ['mixes', 'ideas', 'mixes']);
  assert.deepEqual(shelfTargets(restored.entries).map((e) => e.attachment_id), ['a', undefined, 'b']);
  assert.equal((await other.restore()).entries[0].item.channel_slug, 'audio');
});

test('a reopened Shelf follows the saved channel ID even when its old slug is reused', async t => {
  storage(t);
  const store = new ShelfStore('offline-rename');
  await store.setChannel('general', 'saved-id');
  const reopened = new ShelfStore('offline-rename');
  const other = { id: 'new-id', slug: 'general' };
  const saved = { id: 'saved-id', slug: 'kpop' };
  const state = await reopened.syncChannels(channelIndex([other, saved]));
  assert.equal(state.channel, 'kpop');
  assert.equal(state.channelId, 'saved-id');
  const deleted = channelIndex([{ id: 'replacement', slug: 'kpop' }]);
  const missing = await reopened.syncChannels(deleted);
  assert.equal(deleted.resolve(missing.channelId, missing.channel), undefined);
  const empty = await new ShelfStore('fresh').syncChannels(channelIndex([]));
  assert.equal(empty.channel, '');
});
