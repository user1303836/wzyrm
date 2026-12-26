import assert from 'node:assert/strict';
import { test } from 'node:test';
import { ItemWrites, olderItem } from '../src/lib/itemWrites.ts';

const row = (seq, files = ['a', 'b']) => ({
  id: 'post', seq, updated_at: `2026-12-26T12:00:00.00000000${seq}Z`,
  attachments: files.map(id => ({ id }))
});

function setup() {
  const applied = [];
  const writes = new ItemWrites(item => {
    applied.push(item.seq);
    writes.observe(item);
    return true;
  });
  const pending = () => {
    const { promise, resolve } = Promise.withResolvers();
    const complete = writes.save('post', promise);
    return item => { resolve(item); return complete; };
  };
  return { applied, writes, pending };
}

test('a delete invalidates outstanding writes even after restore and reuse of the same ID', async () => {
  const { applied, writes, pending } = setup();
  const stale = pending();
  writes.event({ type: 'item.deleted', item_id: 'post', seq: 3 });
  const restored = pending();
  await stale(row(2));
  await restored(row(4));
  const otherLibrary = pending();
  writes.clear();
  await otherLibrary(row(5));
  assert.deepEqual(applied, [4]);
});

test('a newer socket revision wins before the live GET completes, including sub-millisecond changes', async () => {
  const { applied, writes, pending } = setup();
  const stale = pending();
  writes.event({ type: 'item.tagged', item_id: 'post', seq: 4, payload: row(4) });
  await stale(row(3));
  const older = pending();
  const newer = pending();
  await newer(row(6));
  await older({ ...row(5), seq: 6 });
  assert.deepEqual(applied, [6]);
  assert.ok(olderItem({ ...row(5), seq: 0 }, { ...row(6), seq: 0 }));
  assert.equal(olderItem(row(7), row(6)), false);
});

test('post snapshots and explicit file deletions both block a stale attachment at equal revision', async () => {
  for (const explicit of [true, false]) {
    const { applied, writes, pending } = setup();
    const stale = pending();
    writes.observe(row(1));
    if (explicit) writes.event({ type: 'attachment.deleted', seq: 3, item_id: 'post', payload: { attachment_id: 'b' } });
    else writes.event({ type: 'item.updated', seq: 3, item_id: 'post', payload: row(3, ['a']) });
    await stale(row(3));
    assert.deepEqual(applied, []);
  }
});

test('other posts and usage events never suppress a valid write', async () => {
  const { applied, writes, pending } = setup();
  const done = pending();
  writes.event({ type: 'item.deleted', item_id: 'other', seq: 7 });
  writes.event({ type: 'usage.updated', item_id: 'post', seq: 8 });
  await done(row(2));
  assert.deepEqual(applied, [2]);
});

test('a file tombstone survives a repeated snapshot until a newer restore is observed', async () => {
  const { applied, writes, pending } = setup();
  const stale = pending();
  const restored = pending();
  writes.event({ type: 'attachment.deleted', seq: 3, item_id: 'post', payload: { attachment_id: 'b' } });
  writes.observe(row(3));
  await stale(row(3));
  writes.event({ type: 'item.updated', seq: 4, restored: true, item_id: 'post', payload: row(4) });
  await restored(row(4));
  assert.deepEqual(applied, [4]);
});
