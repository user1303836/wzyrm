import { test } from 'node:test';
import assert from 'node:assert/strict';
import { UndoStack, isUndoShortcut, priorLocation, priorRoute, tabRestore, conditionalDelete } from '../src/lib/undo.ts';
import { deleteAttachment, deleteSavedView, deleteItem, purgeTrash, restoreDeleted, updateItem, batchItems } from '../src/lib/api.ts';

test('post and attachment undo carry the exact deletion timestamp returned by the hub', async t => {
  const deleted_at = '2026-12-21T17:00:01.123456789Z';
  const restored = [];
  t.mock.method(globalThis, 'fetch', async (path, options) => {
    const url = new URL(path, 'http://localhost');
    if (options.method === 'DELETE') return Response.json({ deleted_at });
    restored.push([url.pathname, url.searchParams.get('version')]);
    return Response.json({});
  });
  await restoreDeleted('item', 'post', (await deleteItem('post')).deleted_at);
  await restoreDeleted('attachment', 'file', (await deleteAttachment('file', 7)).deleted_at);
  assert.deepEqual(restored, [['/api/v1/items/post/restore', deleted_at], ['/api/v1/attachments/file/restore', deleted_at]]);
});

test('permanent deletion sends the exact confirmed version and refuses unguarded requests', async t => {
  const requests = [];
  t.mock.method(globalThis, 'fetch', async (path, options) => {
    const url = new URL(path, 'http://localhost');
    requests.push([options.method, url.pathname, url.searchParams.get('version')]);
    return Response.json({ purged: 1, cleanup_pending: false });
  });
  const entry = { kind: 'item', id: 'a', deleted_at: '2026-12-21T17:01:02.123456789+00:00' };
  await purgeTrash(entry.deleted_at, entry);
  await purgeTrash('reviewed');
  assert.throws(() => purgeTrash(''));
  assert.deepEqual(requests, [
    ['DELETE', '/api/v1/trash/item/a', entry.deleted_at],
    ['POST', '/api/v1/trash/empty', 'reviewed']
  ]);
});

test('toast and keyboard can undo an action only once and preserve earlier actions', async () => {
  const stack = new UndoStack();
  const calls = [];
  const first = { run: async () => calls.push('post') };
  const second = { run: async () => calls.push('file') };
  stack.push(first);
  stack.push(second);
  assert.deepEqual(await Promise.all([stack.undo(), stack.undo(second)]), [true, false]);
  assert.equal(await stack.undo(second), false);
  assert.equal(await stack.undo(), true);
  assert.deepEqual(calls, ['file', 'post']);
  assert.equal(await stack.undo(), false);
});

test('a failed undo stays retryable and a late completion cannot consume a new action', async () => {
  const stack = new UndoStack();
  const newer = { run: async () => {} };
  let tries = 0;
  stack.push({ run: async () => {
    if (!tries++) throw Error('offline');
    stack.push(newer);
  }});
  await assert.rejects(stack.undo(), /offline/);
  assert.equal(await stack.undo(), true);
  assert.equal(stack.current, newer);
  stack.clear();
  assert.equal(await stack.undo(newer), false);
});

test('purges and manual restores invalidate only affected deletes', async () => {
  const stack = new UndoStack();
  const calls = [];
  for (const key of ['shelf', 'trash:item:1', 'trash:attachment:2']) {
    stack.push({ key, run: async () => calls.push(key) });
  }
  stack.forget('trash:attachment:2');
  assert.equal(stack.current.key, 'trash:item:1');
  stack.forget('trash:');
  await stack.undo();
  assert.deepEqual(calls, ['shelf']);
});

test('plain Cmd or Ctrl Z belongs to the workspace only outside editable controls', () => {
  for (const mod of ['metaKey', 'ctrlKey']) {
    const key = { [mod]: true, key: 'z' };
    assert.ok(isUndoShortcut(key, false));
    assert.ok(!isUndoShortcut(key, true));
    for (const flag of ['shiftKey', 'altKey', 'defaultPrevented', 'repeat', 'isComposing']) {
      assert.ok(!isUndoShortcut({ ...key, [flag]: true }, false));
    }
  }
  assert.ok(!isUndoShortcut({ key: 'z' }, false));
});

test('undo restores the original thread and deadline and only removes rule tags', () => {
  const expires_at = '2027-01-01T12:00:00.333Z';
  const original = { channel_id: 'scratch', thread_id: 'thread', expires_at };
  assert.deepEqual(priorLocation(original), original);
  assert.deepEqual(priorLocation({ channel_id: 'general' }), { channel_id: 'general', clear_thread: true, clear_expiry: true });
  const rule = { original_channel_id: 'scratch', original_expires_at: expires_at, added_tags: ['auto'] };
  assert.deepEqual(priorRoute({ channel_id: 'general', routing_applied: rule }), {
    channel_id: 'scratch', clear_thread: true, expires_at, remove_rule_tags: ['auto']
  });
  assert.deepEqual(priorRoute({ channel_id: 'scratch', routing_applied: rule }), { remove_rule_tags: ['auto'] });
  assert.equal(priorRoute({}), undefined);
});

test('move and copy Undo send the exact returned revisions without a destructive fallback', async t => {
  const requests = [];
  t.mock.method(globalThis, 'fetch', async (path, options) => {
    requests.push([new URL(path, 'http://localhost').pathname, JSON.parse(options.body)]);
    return Response.json({ error: 'changed' }, { status: 409 });
  });
  const back = priorLocation({ channel_id: 'home', thread_id: 'old' });
  await assert.rejects(updateItem('moved', back, 93), { status: 409 });
  await assert.rejects(updateItem('moved', back, 0), /revision/);
  const copies = [{ id: 'first', seq: 71 }, { id: 'second', seq: 72 }];
  const removal = conditionalDelete(copies);
  copies[1].seq++;
  await assert.rejects(batchItems(removal), { status: 409 });
  assert.deepEqual(requests, [
    ['/api/v1/items/moved/at/93', back],
    ['/api/v1/items/batch', { action: 'delete_if_current', item_ids: ['first', 'second'], expected_seqs: { first: 71, second: 72 } }]
  ]);
});

test('dismissing a stale Undo leaves earlier actions for the same item available', () => {
  const stack = new UndoStack();
  const first = { key: 'revision:post', run: async () => {} };
  const second = { ...first };
  stack.push(first);
  stack.push(second);
  stack.dismiss(second);
  assert.equal(stack.current, first);
});

test('a tab delete is one undo action and retry only touches outstanding deletion versions', async () => {
  const stack = new UndoStack();
  const restore = tabRestore(['a', 'b', 'c', 'missing'], { a: '1', b: '2', c: '3', extra: '4' });
  const calls = [];
  let offline = true;
  stack.push({ run: async () => assert.fail('unrelated post') });
  stack.push({ run: async () => {
    const skipped = await restore(async (id, version) => {
      calls.push([id, version]);
      if (id === 'b' && offline) throw new Error('disconnected');
      return id !== 'a';
    });
    assert.equal(skipped, 2);
  } });
  await assert.rejects(stack.undo(), /disconnected/);
  offline = false;
  assert.ok(await stack.undo());
  assert.deepEqual(calls, [['a', '1'], ['b', '2'], ['b', '2'], ['c', '3']]);
});

test('view and file deletions carry the reviewed snapshot and parent revision without fallback', async t => {
  const requests = [];
  t.mock.method(globalThis, 'fetch', async (url, opts) => {
    requests.push([opts.method, new URL(url, 'http://localhost').pathname, opts.body && JSON.parse(opts.body)]);
    return Response.json({ error: 'changed' }, { status: 409 });
  });
  const view = { id: 'one', name: 'Study', query: 'sunrise', position: 2, view_state: { view_mode: 'grid' } };
  await assert.rejects(deleteSavedView(view), { status: 409 });
  await assert.rejects(deleteAttachment('a', 51), { status: 409 });
  assert.throws(() => deleteAttachment('a', 0));
  assert.deepEqual(requests, [
    ['DELETE', '/api/v1/views/one/if-current', view],
    ['DELETE', '/api/v1/attachments/a/at/51', undefined]
  ]);
});
