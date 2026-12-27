import assert from 'node:assert/strict';
import { test } from 'node:test';
import { channelIndex } from '../src/lib/channels.ts';
import { ShelfStore, createShelfRemovalGuard, hasShelfSource, shelfEntry, shelfFiles, collectionEntries, shelfTargets, shareGrants } from '../src/lib/shelf.ts';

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

test('duplicate and invalid operations skip writes and keep the existing state and scroll order', async t => {
  storage(t);
  const store = new ShelfStore('same');
  const first = shelfEntry(item, a), second = shelfEntry(item, b);
  const initial = await store.add([first, first, second]);
  assert.equal(initial.added, 2);
  assert.equal((await store.move(first.key, second.key)).entries[1], first);
  await store.collapse(true);
  localStorage.setItem = () => assert.fail('unexpected write');
  const repeated = await store.add([first]);
  assert.equal(repeated.added, 0);
  assert.equal(repeated.collapsed, true);
  assert.equal((await store.remove('unknown')).removal, undefined);
  await store.move('unknown', second.key);
  await store.collapse(true);
  await store.reconcile(item.id, item);
  assert.throws(() => shelfEntry({ ...note, deleted_at: 'now' }), /available/);
  assert.throws(() => shelfEntry({ ...note, _queued: true }, b), /saving/);
});

test('removing individual or disjoint entries is reversible by operation even after another window adds a file', async t => {
  storage(t);
  const left = new ShelfStore('shared'), right = new ShelfStore('shared');
  const entries = [shelfEntry(item, b), shelfEntry(note), shelfEntry(item, a), shelfEntry(item)];
  await left.add(entries);
  const partial = await right.remove([entries[0].key, entries[2].key]);
  assert.equal(partial.removal.cleared, false);
  assert.deepEqual(partial.removal.positions, [0, 2]);
  const single = await left.remove(entries[1].key);
  const extra = shelfEntry({ ...note, id: 'extra' });
  await right.add([extra]);
  const keys = state => state.entries.map(entry => entry.key);
  assert.deepEqual(keys(await left.restore(single.removal.id)), [entries[1].key, entries[3].key, extra.key]);
  const restored = await right.restore(partial.removal.id);
  assert.deepEqual(keys(restored), keys({ entries: [...entries, extra] }));
  assert.deepEqual(keys(await left.restore(partial.removal.id)), keys(restored));
  assert.deepEqual(restored.history, []);
});

test('older undo actions cannot resurrect a stale file, clear later additions or override an explicit re-add', async t => {
  storage(t);
  const store = new ShelfStore('conflicts');
  const before = [shelfEntry(item, b), shelfEntry(item, a), shelfEntry(note)];
  await store.add(before);
  const first = await store.remove();
  await store.add([shelfEntry({ ...note, body: 'new copy' })]);
  await store.reconcileMany(new Map([[item.id, { ...item, attachments: [a], channel_slug: 'moved' }]]));
  const later = await store.remove();
  await store.reconcile(item.id);
  const reopened = new ShelfStore('conflicts');
  const noOp = await reopened.restore(first.removal.id);
  assert.deepEqual(noOp.entries, []);
  assert.equal(noOp.lastClearedShelf[0].item.body, 'new copy');
  assert.equal((await reopened.restore(later.removal.id)).entries[0].item.body, 'new copy');
  await reopened.add(before.slice(0, 2));
  const removed = await reopened.remove(before[0].key);
  await reopened.add([before[0]]);
  await reopened.remove(before[0].key);
  assert.equal((await reopened.restore(removed.removal.id)).entries.some(entry => entry.key === before[0].key), false);
});

test('reconnect reconciles visible and undo records in one write, preserving newer data and exact file identity', async t => {
  storage(t);
  const store = new ShelfStore('sync');
  await store.add([shelfEntry({ ...item, seq: 9 }, b), shelfEntry({ ...item, seq: 9 }, a), shelfEntry(note)]);
  const removed = await store.remove('attachment:a');
  const set = localStorage.setItem;
  let writes = 0;
  localStorage.setItem = (key, value) => { writes++; set(key, value); };
  const old = await store.reconcile(item.id, { ...item, seq: 8, attachments: [] });
  assert.equal(old.entries[0].attachment.id, 'b');
  assert.equal(writes, 0);
  const fresh = await store.reconcileMany(new Map([[note.id, undefined], [item.id, {
    ...item, seq: 10, attachments: [a], channel_slug: 'elsewhere'
  }]]));
  assert.equal(writes, 1);
  assert.deepEqual(fresh.entries, []);
  const restored = await store.restore(removed.removal.id);
  assert.deepEqual(restored.entries.map(entry => entry.attachment.id), ['a']);
  assert.equal(restored.entries[0].item.channel_slug, 'elsewhere');
});

test('legacy clears and valid snapshots survive an upgrade alongside malformed and queued records', async t => {
  storage(t);
  const valid = shelfEntry(item, b);
  localStorage.setItem('wzyrm_shelf:upgrade', JSON.stringify({
    entries: [null, { ...valid, key: 'item:wrong' }, { ...valid, attachment: { ...b, item_id: 'other' } },
      { ...valid, item: { ...item, _queued: true } }, { ...valid, item: { ...item, links: 'bad' } }, valid, valid],
    lastClearedShelf: [shelfEntry(note)], channel: 'ideas', collapsed: true
  }));
  const state = await new ShelfStore('upgrade').restore();
  assert.deepEqual(state.entries.map(entry => entry.key), ['item:note', valid.key]);
  assert.equal(state.channel, 'ideas');
  assert.equal(state.history.length, 0);
  assert.equal((await new ShelfStore('upgrade').restore()).entries.length, 2);
});

test('same-library races compose, storage failures roll back, unchanged snapshots serialize once', async t => {
  storage(t);
  const left = new ShelfStore('both'), right = new ShelfStore('both');
  const values = [shelfEntry(note), shelfEntry(item, b)];
  await Promise.all([left.add([values[0]]), right.add([values[1]])]);
  const state = await left.collapse(true);
  assert.equal(state.entries.length, 2);
  const extra = shelfEntry(item, a);
  let serialized = 0;
  extra.toJSON = () => { serialized++; return { ...extra, toJSON: undefined }; };
  await left.add([extra]);
  await left.move(extra.key, values[0].key);
  await left.collapse(true);
  assert.equal(serialized, 1);
  const set = localStorage.setItem;
  localStorage.setItem = () => { throw new Error('no space'); };
  await assert.rejects(left.remove(extra.key), /Could not save/);
  localStorage.setItem = set;
  const recovered = await left.collapse(false);
  assert.equal(recovered.entries[0], extra);
  assert.deepEqual(recovered.history, []);
});

test('a virtual clip tracks the original file without inheriting its waveform, notes or siblings', async t => {
  storage(t);
  const audio = { ...a, kind: 'audio', duration_ms: 1000, waveform: [1, .8, .6, .4, .2, 0, .3, .5, .7, .9] };
  const original = { ...item, body: 'private source', attachments: [audio, b] };
  const cut = {
    id: 'piece', body: '', channel_slug: 'audio',
    metadata: { derived_kind: 'audio_loop', source_item_id: original.id, source_attachment_id: a.id,
      source_filename: audio.filename, start_ms: 200, end_ms: 600 },
    refs: [{ relation: 'derived', target_item_id: original.id, target: original }]
  };
  const store = new ShelfStore('clips');
  const saved = shelfEntry(cut);
  assert.deepEqual(saved.peaks, [60, 40, 20, 0]);
  assert.ok(!JSON.stringify(saved).includes(original.body));
  assert.ok(!JSON.stringify(saved).includes(b.filename));
  assert.equal(saved.region.waveform, undefined);
  const added = await store.add([saved, shelfEntry(note)]);
  assert.ok(hasShelfSource(added, cut.id));
  assert.ok(hasShelfSource(added, original.id));
  await store.reconcile(original.id, original);
  const removed = await store.remove(saved.key);
  assert.ok(hasShelfSource(removed, original.id));
  const pruned = await store.reconcile(original.id, { ...original, attachments: [b] });
  assert.ok(!hasShelfSource(pruned, original.id));
  assert.deepEqual((await store.restore(removed.removal.id)).entries, [shelfEntry(note)]);
  await store.add([saved]);
  assert.deepEqual((await store.reconcile(original.id)).entries, [shelfEntry(note)]);
  const orphan = { ...cut, refs: [] };
  assert.throws(() => shelfEntry(orphan), /source of this clip/);
  await store.add([saved]);
  assert.deepEqual((await store.reconcile(cut.id, orphan)).entries, [shelfEntry(note)]);
  assert.deepEqual(collectionEntries({
    metadata: { kind: 'shelf_collection', shelf_entries: [{ item_id: cut.id }] },
    refs: [{ target_item_id: cut.id, target: orphan }]
  }), []);
});

test('quota pressure evicts only older undo records and keeps the latest clear reversible after reload', async t => {
  storage(t);
  const store = new ShelfStore('quota');
  await store.add([shelfEntry(item, a), shelfEntry(item, b), shelfEntry(note)]);
  await store.remove('attachment:a');
  await store.remove('attachment:b');
  const save = localStorage.setItem;
  localStorage.setItem = (key, value) => {
    if (JSON.parse(value).history.length > 1) throw new DOMException('Full', 'QuotaExceededError');
    save(key, value);
  };
  const cleared = await store.remove();
  assert.equal(cleared.history.length, 1);
  const restored = await new ShelfStore('quota').restore();
  assert.deepEqual(restored.entries.map(entry => entry.key), ['item:note']);
  assert.equal(restored.history.length, 0);
});

test('live metadata bursts share one write with the next action and never overwrite a newer snapshot', async t => {
  storage(t);
  const store = new ShelfStore('live');
  const rows = [shelfEntry({ ...item, seq: 1 }, a), shelfEntry(note)];
  await store.add(rows);
  let writes = 0;
  const set = localStorage.setItem;
  localStorage.setItem = (key, value) => { writes++; set(key, value); };
  const errors = [];
  const update = source => store.queueSource(source, () => errors.push('write failed'));
  for (let seq = 2; seq <= 50; seq++) update({ ...item, seq, body: 'version ' + seq });
  update({ ...item, seq: 10, body: 'older' });
  update({ ...note, seq: 4, channel_slug: 'visual' });
  assert.equal(writes, 0);
  const removed = await store.remove(rows[0].key);
  assert.equal(writes, 1);
  assert.equal(removed.entries[0].item.channel_slug, 'visual');
  assert.equal(removed.removal.entries[0].item.body, 'version 50');
  update({ ...item, seq: 51, body: 'newer' });
  const restored = await store.restore(removed.removal.id);
  assert.equal(writes, 2);
  assert.equal(restored.entries[0].item.body, 'newer');
  update({ ...item, seq: 52 });
  await store.reconcile(item.id);
  assert.equal(writes, 3);
  assert.deepEqual((await new ShelfStore('live').restore()).entries.map(entry => entry.item.id), [note.id]);
  assert.deepEqual(errors, []);
});

test('the final subscription flushes pending Shelf metadata on teardown and cancels its timer', async t => {
  storage(t);
  const store = new ShelfStore('teardown');
  const stop = store.subscribe(() => {});
  await store.add([shelfEntry(note)]);
  store.queueSource({ ...note, body: 'Updated', seq: 9 }, assert.fail);
  stop();
  const reopened = await new ShelfStore('teardown').restore();
  assert.equal(reopened.entries[0].item.body, 'Updated');
});

test('attachment renames refresh shelf files, whole posts and undo history across windows and reload', async t => {
  storage(t);
  const main = new ShelfStore('main');
  const other = new ShelfStore('other');
  const original = { ...item, seq: 1 };
  const entries = [shelfEntry(original, a), shelfEntry(original, b), shelfEntry(original)];
  await main.add(entries);
  await other.add(entries);
  const removed = await main.remove('attachment:a');
  const renamed = { ...a, filename: 'new mix.wav' };
  const updated = { ...item, seq: 2, attachments: [renamed, b] };
  const detached = new ShelfStore('main');
  const fresh = await detached.reconcile(item.id, updated);
  assert.equal(fresh.entries[0].attachment.filename, b.filename);
  assert.equal(fresh.entries[1].item.attachments[0].filename, renamed.filename);
  await main.reconcile(item.id, original);
  const restored = await new ShelfStore('main').restore(removed.removal.id);
  assert.deepEqual(restored.entries.map(row => row.key), entries.map(row => row.key));
  assert.equal(restored.entries[0].attachment.filename, renamed.filename);
  assert.equal(restored.entries[2].item.attachments[0].filename, renamed.filename);
  assert.deepEqual(shelfFiles(restored.entries).map(file => file.filename), [renamed.filename, b.filename]);
  assert.equal((await other.restore()).entries[0].attachment.filename, a.filename);
});

test('createShelfRemovalGuard intercepts rapid Undo while a shelf removal is in flight (#37)', async t => {
  storage(t);
  const store = new ShelfStore('rapid-undo');
  const otherStore = new ShelfStore('other-library');
  const entries = [shelfEntry(item, a), shelfEntry(item, b), shelfEntry(note)];
  await store.add(entries);

  const guard = createShelfRemovalGuard();
  const gate = Promise.withResolvers();
  const removeTask = (async () => {
    const result = await store.remove([entries[0].key, entries[1].key]);
    await gate.promise;
    return result;
  })();
  const pending = guard.begin(store, removeTask);
  assert.equal(guard.active, true);

  // An unrelated library must not consume this store's pending removal.
  let notices = 0;
  let errors = 0;
  assert.equal(guard.undoPending(otherStore, () => notices++, () => errors++), false);

  // Rapid Ctrl+Z arrives while the removal lock/write is still settling.
  assert.equal(guard.undoPending(store, () => notices++, () => errors++), true);
  // A second immediate Ctrl+Z while restore is still queued must also be consumed rather than falling through.
  assert.equal(guard.undoPending(store, () => notices++, () => errors++), true);

  gate.resolve();
  const result = await removeTask;
  assert.equal(pending.finish(), true);
  await pending.settled;

  assert.equal(guard.active, false);
  assert.equal(notices, 1);
  assert.equal(errors, 0);
  assert.ok(result.removal);
  let snapshot;
  const stop = store.subscribe(value => snapshot = value);
  stop();
  assert.deepEqual(snapshot.entries.map(row => row.key), entries.map(row => row.key));
  assert.equal(snapshot.history.length, 0);

  // Back-to-back removals restore LIFO while leaving the earlier removal available for normal Undo registration.
  const gateA = Promise.withResolvers();
  const gateB = Promise.withResolvers();
  const taskA = (async () => {
    const res = await store.remove([entries[0].key]);
    await gateA.promise;
    return res;
  })();
  const pendingA = guard.begin(store, taskA);
  const taskB = (async () => {
    await gateA.promise;
    const res = await store.remove([entries[2].key]);
    await gateB.promise;
    return res;
  })();
  const pendingB = guard.begin(store, taskB);

  assert.equal(guard.undoPending(store, () => notices++, () => errors++), true);
  gateA.resolve();
  await taskA;
  assert.equal(pendingA.finish(), false);
  gateB.resolve();
  await taskB;
  assert.equal(pendingB.finish(), true);
  await pendingB.settled;

  const stop2 = store.subscribe(value => snapshot = value);
  stop2();
  assert.deepEqual(snapshot.entries.map(row => row.key), [entries[1].key, entries[2].key]);
  assert.equal(notices, 2);

  // Failed removal cleans up without reporting duplicate restore errors or leaving guard stuck active.
  const failing = Promise.reject(new Error('quota'));
  const pendingFail = guard.begin(store, failing);
  assert.equal(guard.undoPending(store, () => notices++, () => errors++), true);
  await assert.rejects(failing, /quota/);
  assert.equal(pendingFail.finish(), true);
  await pendingFail.settled;
  assert.equal(guard.active, false);
  assert.equal(errors, 0);
});
