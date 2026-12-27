import assert from 'node:assert/strict';
import { test } from 'node:test';
import { TrashSync, compareTimestamp, itemDeleteTargets } from '../src/lib/trashSync.ts';

const at = (n) => `2026-12-27T12:00:00.${String(n).padStart(9, '0')}Z`;
const item = (id, seq, overrides = {}) => ({
  id,
  seq,
  channel_id: 'ch-general',
  thread_id: null,
  updated_at: at(seq),
  attachments: [],
  ...overrides
});

test('compareTimestamp orders RFC3339Nano strings within the same millisecond', () => {
  assert.equal(compareTimestamp(at(10), at(10)), 0);
  assert.equal(compareTimestamp(at(10), at(11)), -1);
  assert.equal(compareTimestamp(at(11), at(10)), 1);
  assert.equal(compareTimestamp('2026-12-27T12:00:00.5+00:00', '2026-12-27T12:00:00.500000000Z'), 0);
});

test('#25: delayed restore HTTP 200 after remote re-delete is rejected and cannot resurrect ghost item', () => {
  const sync = new TrashSync();
  // Initial delete at seq 11
  sync.observeEvent({ type: 'item.deleted', item_id: 'p1', seq: 11, timestamp: at(11) });

  // Client A starts restore of version at(11); hub commits seq 12 and emits WS restore
  const op = sync.beginRestore('item', 'p1', at(11), { itemId: 'p1' });
  sync.observeEvent({ type: 'item.created', restored: true, item_id: 'p1', seq: 12, timestamp: at(12), payload: item('p1', 12) });

  // Client B deletes p1 again at seq 13 before Client A receives its HTTP 200
  const delObs = sync.observeEvent({ type: 'item.deleted', item_id: 'p1', seq: 13, timestamp: at(13) });
  assert.equal(delObs.staleDeletion, false);

  // Delayed HTTP 200 from seq 12 arrives on Client A
  const staleRestored = item('p1', 12);
  assert.equal(sync.finishRestore(op, staleRestored), false);
  assert.equal(sync.isItemDeleted(staleRestored), true);

  // A subsequent real restore at seq 14 succeeds cleanly
  const op2 = sync.beginRestore('item', 'p1', at(13), { itemId: 'p1' });
  const freshRestored = item('p1', 14);
  assert.equal(sync.finishRestore(op2, freshRestored), true);
  assert.equal(sync.isItemDeleted(freshRestored), false);
});

test('#25: normal restore succeeds whether WS arrives before HTTP 200, after HTTP 200, or original delete arrives late', () => {
  // WS arrives before HTTP 200 (equal seq)
  {
    const sync = new TrashSync();
    sync.observeEvent({ type: 'item.deleted', item_id: 'p1', seq: 11, timestamp: at(11) });
    const op = sync.beginRestore('item', 'p1', at(11));
    sync.observeEvent({ type: 'item.created', restored: true, item_id: 'p1', seq: 12, timestamp: at(12), payload: item('p1', 12) });
    assert.equal(sync.finishRestore(op, item('p1', 12)), true);
  }
  // HTTP 200 arrives before WS
  {
    const sync = new TrashSync();
    sync.observeEvent({ type: 'item.deleted', item_id: 'p1', seq: 11, timestamp: at(11) });
    const op = sync.beginRestore('item', 'p1', at(11));
    assert.equal(sync.finishRestore(op, item('p1', 12)), true);
  }
  // Original delete event arrives late on WS while restore of that exact deletion is in flight
  {
    const sync = new TrashSync();
    const op = sync.beginRestore('item', 'p1', at(11));
    sync.observeEvent({ type: 'item.deleted', item_id: 'p1', seq: 11, timestamp: at(11) });
    assert.equal(sync.finishRestore(op, item('p1', 12)), true);
  }
});

test('#25: attachment restore is rejected if parent post was deleted or attachment was re-deleted in flight', () => {
  // Parent deleted while attachment restore HTTP 200 is delayed (even when itemId wasn't pre-populated)
  {
    const sync = new TrashSync();
    const op = sync.beginRestore('attachment', 'att1', at(11));
    sync.observeEvent({ type: 'item.deleted', item_id: 'p1', seq: 13, timestamp: at(13) });
    const stale = item('p1', 12, { attachments: [{ id: 'att1' }] });
    assert.equal(sync.finishRestore(op, stale), false);
    assert.equal(sync.isItemDeleted(stale), true);
  }
  // Attachment re-deleted via item.updated (seq 13) while attachment restore HTTP 200 (seq 12) is delayed
  {
    const sync = new TrashSync();
    const op = sync.beginRestore('attachment', 'att1', at(11), { itemId: 'p1' });
    sync.observeEvent({ type: 'item.updated', restored: true, item_id: 'p1', seq: 12, timestamp: at(12), payload: item('p1', 12, { attachments: [{ id: 'att1' }] }) });
    sync.observeEvent({ type: 'item.updated', item_id: 'p1', seq: 13, timestamp: at(13), payload: item('p1', 13, { attachments: [] }) });
    assert.equal(sync.finishRestore(op, item('p1', 12, { attachments: [{ id: 'att1' }] })), false);
  }
});

test('#25: item.purged, channel.deleted, thread.deleted, import rollback, and timestamp-only fallback block stale restores', () => {
  const sync = new TrashSync();
  const opPurge = sync.beginRestore('item', 'p-purge', at(1));
  sync.observeEvent({ type: 'item.purged', item_id: 'p-purge', seq: 5, timestamp: at(5) });
  assert.equal(sync.finishRestore(opPurge, item('p-purge', 4)), false);

  const opCh = sync.beginRestore('item', 'p-ch', at(1), { itemId: 'p-ch', channelId: 'ch-gone' });
  sync.observeEvent({ type: 'channel.deleted', channel_id: 'ch-gone', seq: 10, timestamp: at(10) });
  assert.equal(sync.finishRestore(opCh, item('p-ch', 9, { channel_id: 'ch-gone' })), false);
  assert.equal(sync.isItemDeleted(item('p-ch', 9, { channel_id: 'ch-gone' })), true);

  const opTh = sync.beginRestore('item', 'p-th', at(1), { itemId: 'p-th', threadId: 'th-gone' });
  sync.observeEvent({ type: 'thread.deleted', thread_id: 'th-gone', seq: 12, timestamp: at(12) });
  assert.equal(sync.finishRestore(opTh, item('p-th', 11, { thread_id: 'th-gone' })), false);

  const opRb = sync.beginRestore('item', 'p-rb', at(1));
  sync.recordRemovedItems(['p-rb'], 15, at(15));
  assert.equal(sync.finishRestore(opRb, item('p-rb', 14)), false);

  // Timestamp-only fallback when seq is 0
  const opTs = sync.beginRestore('item', 'p-ts', at(20));
  sync.observeEvent({ type: 'item.deleted', item_id: 'p-ts', seq: 0, timestamp: at(25) });
  assert.equal(sync.finishRestore(opTs, item('p-ts', 0, { updated_at: at(22) })), false);
});

test('#26: delayed delete HTTP 200 after remote restore keeps restored item live and suppresses stale Undo toast', () => {
  const sync = new TrashSync();
  const post = item('p1', 10);
  const op = sync.beginDelete(itemDeleteTargets([post]));

  // Hub commits delete at seq 11 -> both clients receive item.deleted
  sync.observeEvent({ type: 'item.deleted', item_id: 'p1', seq: 11, timestamp: at(11) });

  // Client B restores post at seq 12 -> Client A receives WS restore before its delete HTTP 200 returns
  const restoreObs = sync.observeEvent({
    type: 'item.created',
    restored: true,
    item_id: 'p1',
    seq: 12,
    timestamp: at(12),
    payload: item('p1', 12)
  });
  assert.ok(restoreObs.forgetUndoKeys.includes('trash:item:p1:'));

  // Client A's delayed Delete HTTP 200 finally resolves
  const resolution = sync.finishDelete(op, { p1: at(11) });
  assert.deepEqual(resolution.removeItemIds, []);
  assert.deepEqual(resolution.undoable, []);
});

test('#26: delayed single-item delete (baseSeq 0) and replayed restore without ev.restored still suppress stale Undo toast', () => {
  const sync = new TrashSync();
  const op = sync.beginDelete([{ kind: 'item', id: 'p1', itemId: 'p1', baseSeq: 0 }]);
  sync.observeEvent({ type: 'item.deleted', item_id: 'p1', seq: 11, timestamp: at(11) });
  // Replayed item.created has replayed=true and no restored flag
  sync.observeEvent({ type: 'item.created', replayed: true, item_id: 'p1', seq: 12, timestamp: at(12), payload: item('p1', 12) });

  const resolution = sync.finishDelete(op, { p1: at(11) });
  assert.deepEqual(resolution.removeItemIds, []);
  assert.deepEqual(resolution.undoable, []);
});

test('#26: delayed delete after remote restore+re-delete or remote purge suppresses stale Undo without falsely marking item live', () => {
  // Restore + re-delete -> item is deleted under T3, not T1
  {
    const sync = new TrashSync();
    const op = sync.beginDelete(itemDeleteTargets([item('p1', 10)]));
    sync.observeEvent({ type: 'item.deleted', item_id: 'p1', seq: 11, timestamp: at(11) });
    sync.observeEvent({ type: 'item.created', restored: true, item_id: 'p1', seq: 12, timestamp: at(12), payload: item('p1', 12) });
    sync.observeEvent({ type: 'item.deleted', item_id: 'p1', seq: 13, timestamp: at(13) });

    const resolution = sync.finishDelete(op, { p1: at(11) });
    assert.deepEqual(resolution.removeItemIds, ['p1']);
    assert.deepEqual(resolution.undoable, []);
  }
  // Remote Trash purge after our delete committed
  {
    const sync = new TrashSync();
    const op = sync.beginDelete(itemDeleteTargets([item('p1', 10)]));
    sync.observeEvent({ type: 'item.deleted', item_id: 'p1', seq: 11, timestamp: at(11) });
    sync.observeEvent({ type: 'trash.updated', seq: 12, timestamp: at(12) });

    const resolution = sync.finishDelete(op, { p1: at(11) });
    assert.deepEqual(resolution.removeItemIds, ['p1']);
    assert.deepEqual(resolution.undoable, []);
  }
  // Unrelated Trash purge BEFORE our delete committed must NOT suppress our Undo
  {
    const sync = new TrashSync();
    const op = sync.beginDelete(itemDeleteTargets([item('p1', 10)]));
    sync.observeEvent({ type: 'trash.updated', seq: 11, timestamp: at(11) });
    sync.observeEvent({ type: 'item.deleted', item_id: 'p1', seq: 12, timestamp: at(12) });

    const resolution = sync.finishDelete(op, { p1: at(12) });
    assert.deepEqual(resolution.removeItemIds, ['p1']);
    assert.equal(resolution.undoable.length, 1);
    assert.equal(resolution.undoable[0].version, at(12));
  }
});

test('#26: batch delete handles partial restore (1 of 2) and full restore (2 of 2) in flight and while active', async () => {
  // Partial restore while batch delete HTTP 200 is in flight
  {
    const sync = new TrashSync();
    const tabs = [item('t1', 10), item('t2', 11)];
    const op = sync.beginDelete(itemDeleteTargets(tabs));
    sync.observeEvent({ type: 'item.deleted', item_id: 't1', seq: 12, timestamp: at(12) });
    sync.observeEvent({ type: 'item.deleted', item_id: 't2', seq: 13, timestamp: at(13) });
    // Remote client restores ONLY t1
    sync.observeEvent({ type: 'item.created', restored: true, item_id: 't1', seq: 14, timestamp: at(14), payload: item('t1', 14) });

    const res = sync.finishDelete(op, { t1: at(12), t2: at(13) });
    assert.deepEqual(res.removeItemIds, ['t2']);
    assert.deepEqual(res.undoable, [{ kind: 'item', id: 't2', itemId: 't2', version: at(13) }]);
  }

  // Full restore while batch delete HTTP 200 is in flight
  {
    const sync = new TrashSync();
    const tabs = [item('t1', 10), item('t2', 11)];
    const op = sync.beginDelete(itemDeleteTargets(tabs));
    sync.observeEvent({ type: 'item.deleted', item_id: 't1', seq: 12, timestamp: at(12) });
    sync.observeEvent({ type: 'item.deleted', item_id: 't2', seq: 13, timestamp: at(13) });
    sync.observeEvent({ type: 'item.created', restored: true, item_id: 't1', seq: 14, timestamp: at(14), payload: item('t1', 14) });
    sync.observeEvent({ type: 'item.created', restored: true, item_id: 't2', seq: 15, timestamp: at(15), payload: item('t2', 15) });

    const res = sync.finishDelete(op, { t1: at(12), t2: at(13) });
    assert.deepEqual(res.removeItemIds, []);
    assert.deepEqual(res.undoable, []);
  }

  // Active batch undo: partial remote restore skips already-restored item; full restore expires batch key; retry only retries failed item
  {
    const sync = new TrashSync();
    const batch = sync.registerBatchUndo([
      { kind: 'item', id: 't1', itemId: 't1', version: at(12) },
      { kind: 'item', id: 't2', itemId: 't2', version: at(13) },
      { kind: 'item', id: 't3', itemId: 't3', version: at(14) }
    ]);
    // Remote restores t1 -> batch still has t2 and t3, so batch key is NOT expired yet
    const obs1 = sync.observeEvent({ type: 'item.created', restored: true, item_id: 't1', seq: 20, timestamp: at(20), payload: item('t1', 20) });
    assert.ok(!obs1.forgetUndoKeys.includes(batch.key));

    const restoredIds = [];
    const applied = [];
    let failT3Once = true;
    await assert.rejects(
      sync.restoreBatch(batch, async (id, version) => {
        restoredIds.push([id, version]);
        if (id === 't3' && failT3Once) { failT3Once = false; throw new Error('offline'); }
        return item(id, id === 't2' ? 21 : 22);
      }, { isCurrent: () => true, apply: it => applied.push(it.id), isChangedError: () => false }),
      /offline/
    );
    // Retry should ONLY attempt t3 (t1 was remotely restored, t2 already succeeded)
    const skipped = await sync.restoreBatch(batch, async (id, version) => {
      restoredIds.push([id, version]);
      // Simulate #25 race on t3: remote re-deletes t3 before t3's restore resolves!
      sync.observeEvent({ type: 'item.deleted', item_id: 't3', seq: 25, timestamp: at(25) });
      return item(id, 22);
    }, { isCurrent: () => true, apply: it => applied.push(it.id), isChangedError: () => false });

    assert.deepEqual(restoredIds, [['t2', at(13)], ['t3', at(14)], ['t3', at(14)]]);
    assert.deepEqual(applied, ['t2']);
    assert.equal(skipped, 1);

    // Full remote restore of a new active batch expires its key immediately
    const batch2 = sync.registerBatchUndo([{ kind: 'item', id: 'x1', itemId: 'x1', version: at(30) }]);
    const obs2 = sync.observeEvent({ type: 'item.created', restored: true, item_id: 'x1', seq: 31, timestamp: at(31), payload: item('x1', 31) });
    assert.ok(obs2.forgetUndoKeys.includes(batch2.key));
  }
});

test('#26: attachment delete handles last-file post restore, attachment restore, concurrent body edit, and parent deletion', () => {
  // 1. Last file deleted (item_deleted: true) + remote post restore
  {
    const sync = new TrashSync();
    const op = sync.beginDelete([{ kind: 'attachment', id: 'a1', itemId: 'p1', baseSeq: 10 }]);
    sync.observeEvent({ type: 'item.deleted', item_id: 'p1', seq: 11, timestamp: at(11) });
    sync.observeEvent({ type: 'item.created', restored: true, item_id: 'p1', seq: 12, timestamp: at(12), payload: item('p1', 12, { attachments: [{ id: 'a1' }] }) });
    const res = sync.finishDelete(op, { a1: at(11), p1: at(11) });
    assert.deepEqual(res.removeItemIds, []);
    assert.deepEqual(res.undoable, []);
  }
  // 2. Non-last file deleted + remote attachment restore
  {
    const sync = new TrashSync();
    const op = sync.beginDelete([{ kind: 'attachment', id: 'a1', itemId: 'p1', baseSeq: 10 }]);
    sync.observeEvent({ type: 'item.updated', item_id: 'p1', seq: 11, timestamp: at(11), payload: item('p1', 11, { attachments: [{ id: 'a2' }] }) });
    sync.observeEvent({ type: 'item.updated', restored: true, item_id: 'p1', seq: 12, timestamp: at(12), payload: item('p1', 12, { attachments: [{ id: 'a2' }, { id: 'a1' }] }) });
    const res = sync.finishDelete(op, { a1: at(11), p1: at(11) }, item('p1', 11, { attachments: [{ id: 'a2' }] }));
    assert.equal(res.applyUpdatedItem, false);
    assert.deepEqual(res.undoable, []);
  }
  // 3. Non-last file deleted + remote body edit (a1 still deleted!) -> don't clobber body edit, DO keep valid Undo for a1
  {
    const sync = new TrashSync();
    const op = sync.beginDelete([{ kind: 'attachment', id: 'a1', itemId: 'p1', baseSeq: 10 }]);
    sync.observeEvent({ type: 'item.updated', item_id: 'p1', seq: 11, timestamp: at(11), payload: item('p1', 11, { attachments: [{ id: 'a2' }] }) });
    sync.observeEvent({ type: 'item.updated', item_id: 'p1', seq: 12, timestamp: at(12), payload: item('p1', 12, { body: 'edited', attachments: [{ id: 'a2' }] }) });
    const res = sync.finishDelete(op, { a1: at(11), p1: at(11) }, item('p1', 11, { attachments: [{ id: 'a2' }] }));
    assert.equal(res.applyUpdatedItem, false);
    assert.equal(res.undoable.length, 1);
    assert.equal(res.undoable[0].id, 'a1');
  }
  // 4. Non-last file deleted + remote parent post deletion -> don't resurrect deleted parent, suppress broken Undo
  {
    const sync = new TrashSync();
    const op = sync.beginDelete([{ kind: 'attachment', id: 'a1', itemId: 'p1', baseSeq: 10 }]);
    sync.observeEvent({ type: 'item.updated', item_id: 'p1', seq: 11, timestamp: at(11), payload: item('p1', 11, { attachments: [] }) });
    sync.observeEvent({ type: 'item.deleted', item_id: 'p1', seq: 12, timestamp: at(12) });
    const res = sync.finishDelete(op, { a1: at(11), p1: at(11) }, item('p1', 11, { attachments: [] }));
    assert.equal(res.applyUpdatedItem, false);
    assert.deepEqual(res.undoable, []);
  }
});

test('normal delete control cases, overlapping delete generations, late stale WS deletion, and reset()', () => {
  const sync = new TrashSync();

  // Normal delete (WS arrives before HTTP 200) -> offers Undo
  const op1 = sync.beginDelete(itemDeleteTargets([item('p1', 10)]));
  sync.observeEvent({ type: 'item.deleted', item_id: 'p1', seq: 11, timestamp: at(11) });
  const r1 = sync.finishDelete(op1, { p1: at(11) });
  assert.deepEqual(r1.removeItemIds, ['p1']);
  assert.deepEqual(r1.undoable, [{ kind: 'item', id: 'p1', itemId: 'p1', version: at(11) }]);

  // Normal delete (HTTP 200 arrives before WS) -> offers Undo
  const op2 = sync.beginDelete(itemDeleteTargets([item('p2', 20)]));
  const r2 = sync.finishDelete(op2, { p2: at(21) });
  assert.deepEqual(r2.removeItemIds, ['p2']);
  assert.deepEqual(r2.undoable, [{ kind: 'item', id: 'p2', itemId: 'p2', version: at(21) }]);

  // Fast HTTP restore at seq 22 followed by out-of-order late WS item.deleted at seq 21 -> marked staleDeletion!
  sync.observeItem(item('p2', 22));
  assert.equal(sync.observeEvent({ type: 'item.deleted', item_id: 'p2', seq: 21, timestamp: at(21) }).staleDeletion, true);
  assert.equal(sync.observeEvent({ type: 'item.deleted', item_id: 'p2', seq: 23, timestamp: at(23) }).staleDeletion, false);

  // Overlapping first delayed delete + remote restore + second fast delete
  const oldDel = sync.beginDelete(itemDeleteTargets([item('p3', 30)]));
  sync.observeEvent({ type: 'item.deleted', item_id: 'p3', seq: 31, timestamp: at(31) });
  sync.observeEvent({ type: 'item.created', restored: true, item_id: 'p3', seq: 32, timestamp: at(32), payload: item('p3', 32) });
  const newDel = sync.beginDelete(itemDeleteTargets([item('p3', 32)]));
  sync.observeEvent({ type: 'item.deleted', item_id: 'p3', seq: 33, timestamp: at(33) });
  assert.deepEqual(sync.finishDelete(newDel, { p3: at(33) }).undoable, [{ kind: 'item', id: 'p3', itemId: 'p3', version: at(33) }]);
  assert.deepEqual(sync.finishDelete(oldDel, { p3: at(31) }).undoable, []);

  // reset() clears tombstones so restored/switched libraries start clean
  sync.reset();
  assert.equal(sync.isItemDeleted(item('p1', 1)), false);
});
