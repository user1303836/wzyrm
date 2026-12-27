import assert from 'node:assert/strict';
import test from 'node:test';
import { createClipSaver, createShelfReferenceSender, deletedCaptureMessage, failedDrop, newCapture, saveCaptures, sendDrop } from '../src/lib/capture.ts';
import { createDrafts, TransferDrafts } from '../src/lib/drafts.ts';
import * as offline from '../src/lib/offline.ts';
const { canRetryDrop, editOfflineDrop, listOfflineDrops, removeOfflineDrop } = offline;

const destination = {
  libraryId: 'home', channel: { id: 'ch', slug: 'general' }, threadId: null, isCurrent: () => true
};
const screenshot = () => new File(['pixels'], 'image.png', { type: 'image/png' });
const memo = () => new File(['recording'], 'memo.m4a', { type: 'audio/mp4' });

// Model transaction completion separately from request success, including rollback.
const rows = new Map();
const local = new Map();
Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: {
  getItem: key => local.get(key) ?? null,
  setItem: (key, value) => local.set(key, value),
  removeItem: key => local.delete(key)
} });
let abortNext;
const db = {
  transaction() {
    const changes = [];
    const tx = {
      objectStore: () => ({
        put(row) { changes.push(['put', structuredClone(row)]); return {}; },
        delete(id) { changes.push(['delete', id]); return {}; },
        get(id) { return read(rows.get(id)); },
        getAll() { return read([...rows.values()]); }
      })
    };
    function read(value) {
      const request = { result: structuredClone(value) };
      queueMicrotask(() => request.onsuccess?.());
      return request;
    }
    setImmediate(() => {
      if (abortNext && changes.some(([kind]) => kind === abortNext)) {
        abortNext = undefined;
        tx.error = new DOMException('Storage full', 'QuotaExceededError');
        return tx.onabort();
      }
      for (const [kind, value] of changes) {
        if (kind === 'put') rows.set(value.id, value);
        else rows.delete(value);
      }
      tx.oncomplete?.();
    });
    return tx;
  }
};
globalThis.indexedDB = {
  open() {
    const request = { result: db };
    queueMicrotask(() => request.onsuccess());
    return request;
  }
};
const reload = async () => (await import('../src/lib/offline.ts?reload=' + crypto.randomUUID())).listOfflineDrops('home');

test('a fresh session sees every split file and capture ID before the first request, then only unacknowledged work', async t => {
  const posts = [{ body: 'screen', files: [screenshot()] }, { body: '', files: [memo()] }];
  const seen = [];
  t.mock.method(globalThis, 'fetch', async (_, { body }) => {
    seen.push({ id: body.get('capture_id'), drops: await reload() });
    return Response.json({ id: 'saved-' + seen.length });
  });
  const results = await saveCaptures(destination, posts);
  assert.deepEqual(results.map(item => item.id), ['saved-1', 'saved-2']);
  const [first, second] = seen;
  assert.ok(first.id && second.id && first.id !== second.id);
  assert.deepEqual(first.drops.map(drop => drop.id), [first.id, second.id]);
  assert.deepEqual(first.drops.map(drop => drop.body), ['screen', '']);
  assert.deepEqual(await Promise.all(first.drops.map(drop => drop.files[0].blob.text())), ['pixels', 'recording']);
  assert.deepEqual(second.drops.map(drop => drop.id), [second.id]);
  assert.deepEqual(await reload(), []);
  assert.deepEqual(await listOfflineDrops('home'), []);
});

test('a corrected refusal reloads as one captioned transfer and a late edit cannot recreate it', async () => {
  const drafts = createDrafts(), held = new TransferDrafts();
  const draft = drafts('home', 'channel:ch');
  draft.set({ body: 'original', files: [screenshot()], split: false });
  await draft.submit(async posts => {
    const [drop] = await offline.stageOfflineDrops([{
      ...newCapture(destination, posts[0]), state: 'needs_attention'
    }]);
    draft.staged(posts);
    held.hold(drop.id, draft, posts[0]);
    draft.storedInTransfers(posts[0], drop);
    return 0;
  });
  draft.set({ ...draft.value, body: 'revised' });
  assert.equal(drafts.unsafeToClose(), true);
  await held.flush();
  assert.equal(drafts.unsafeToClose(), false);
  const recovered = await reload();
  assert.equal(recovered.length, 1);
  assert.equal(recovered[0].body, 'revised');
  assert.equal(await recovered[0].files[0].blob.text(), 'pixels');
  assert.equal(createDrafts()('home', 'channel:ch').hasContent, false);
  await removeOfflineDrop(recovered[0].id);
  assert.equal(await offline.reviseRejectedDrop(recovered[0], 'late'), undefined);
  assert.deepEqual(await reload(), []);
});

test('combining two refused transfers preserves both on rollback and replaces both before upload', async t => {
  const files = [screenshot(), memo()];
  const [first, second] = await offline.stageOfflineDrops(files.map((file, i) => ({
    ...newCapture(destination, { body: '', files: [file] }, 1000 + i), state: 'needs_attention'
  })));
  const calls = [];
  t.mock.method(globalThis, 'fetch', async () => {
    calls.push(await reload());
    return Response.json({ id: 'combined' });
  });
  const retry = () => saveCaptures({ ...destination, replaced: [second.id] },
    [{ transferId: first.id, body: 'Both', files }]);
  abortNext = 'delete';
  await assert.rejects(retry(), /storage is full/);
  assert.equal(calls.length, 0);
  assert.deepEqual((await reload()).map(row => row.id), [first.id, second.id]);
  await retry();
  assert.deepEqual(calls.map(rows => rows.map(row => row.files.map(file => file.name))), [[['image.png', 'memo.m4a']]]);
  assert.deepEqual(await reload(), []);
});

test('a rolled-back write warns before transmitting, keeps the original File and can be flushed without a second upload', async t => {
  const file = memo();
  const events = [];
  abortNext = 'put';
  t.mock.method(globalThis, 'fetch', async () => {
    events.push('network');
    throw new TypeError('offline');
  });
  const [drop] = await saveCaptures({ ...destination, onStaged: ([row]) => events.push(row.memoryOnly) },
    [{ body: 'local', files: [file] }]);
  assert.match(events[0], /storage is full/);
  assert.equal(events[1], 'network');
  assert.ok(drop.memoryOnly);
  assert.equal(drop.files[0].blob, file);
  assert.deepEqual(await reload(), []);
  assert.ok(offline.unsafeToClose());
  await offline.flushMemoryDrops();
  assert.equal(offline.unsafeToClose(), false);
  const [recovered] = await reload();
  assert.equal(recovered.id, drop.id);
  assert.equal(recovered.memoryOnly, undefined);
  assert.equal(await recovered.files[0].blob.text(), 'recording');
  assert.equal(events.length, 2);
  await removeOfflineDrop(recovered.id);
});

test('leaving during an active upload warns and retries local persistence, then clears on ack', async t => {
  const began = Promise.withResolvers();
  const ack = Promise.withResolvers();
  t.mock.method(globalThis, 'fetch', async () => {
    began.resolve();
    return ack.promise;
  });
  abortNext = 'put';
  const saving = saveCaptures(destination, [{ body: 'test', files: [screenshot()] }]);
  await began.promise;
  const [active] = await listOfflineDrops('home');
  assert.equal(active.uploading, true);
  assert.equal(canRetryDrop(active, true), false);
  const leaving = new Event('beforeunload', { cancelable: true });
  await offline.protectOutbox(leaving);
  assert.equal(leaving.defaultPrevented, true);
  assert.equal((await reload())[0].id, active.id);
  ack.resolve(Response.json({ id: 'ack' }));
  await saving;
  assert.deepEqual(await reload(), []);
  const done = new Event('beforeunload', { cancelable: true });
  await offline.protectOutbox(done);
  assert.equal(done.defaultPrevented, false);
});

test('a file above the old 25 MB ceiling is durable before the chunked upload starts', async t => {
  const file = new File([new Uint8Array(26 * 1024 * 1024)], 'movie.mp4', { type: 'video/mp4' });
  let staged;
  t.mock.method(globalThis, 'fetch', async () => {
    staged = await reload();
    throw new TypeError('offline');
  });
  const [drop] = await saveCaptures(destination, [{ body: '', files: [file] }]);
  assert.equal(drop.state, 'queued');
  assert.equal(drop.memoryOnly, undefined);
  assert.equal(staged[0].files[0].blob.size, file.size);
  assert.equal(staged[0].id, drop.id);
  await removeOfflineDrop(drop.id);
});

test('reload retries a missing acknowledgement with the same ID, even when local cleanup then aborts', async t => {
  const requests = [];
  t.mock.method(globalThis, 'fetch', async (_, { body }) => {
    requests.push(JSON.parse(body).capture_id);
    if (requests.length === 1) throw new TypeError('response lost');
    return Response.json({ id: 'confirmed' });
  });
  const [queued] = await saveCaptures(destination, [{ body: 'one note', files: [] }]);
  assert.equal(queued.state, 'queued');
  const [retry] = await reload();
  abortNext = 'delete';
  await sendDrop(retry);
  const [cleanup] = await reload();
  assert.equal(cleanup.sentItemId, 'confirmed');
  await sendDrop(cleanup);
  assert.deepEqual(requests, [queued.id, queued.id]);
  assert.deepEqual(await reload(), []);
});

test('restore and restart retain a screenshot and captionless memo, skip retry all and save the edit once', async t => {
  const calls = [];
  t.mock.method(globalThis, 'fetch', async (_, { body }) => {
    calls.push({ id: body.get('capture_id'), body: body.get('body') });
    return calls.length === 1 ? Response.json({ error: 'rejected' }, { status: 400 }) : Response.json({ id: 'ack' });
  });
  const [failed] = await saveCaptures(destination, [{ body: '', files: [screenshot(), memo()] }]);
  assert.equal(failed.state, 'needs_attention');
  const draftFor = createDrafts();
  const editing = await editOfflineDrop(failed);
  const original = draftFor.recover(editing);
  assert.equal(original.value.files.length, 2);
  const [drop] = await reload();
  assert.equal(drop.state, 'editing');
  assert.equal(drop.id, failed.id);
  assert.equal(canRetryDrop(drop), false);
  assert.equal(canRetryDrop(drop, true), false);
  const reopen = createDrafts();
  const draft = reopen.recover(drop);
  assert.equal(draft, reopen('home', 'channel:ch'));
  assert.equal(reopen.recover(drop), draft);
  assert.deepEqual(draft.value.files.map(f => f.name), ['image.png', 'memo.m4a']);
  assert.deepEqual(await Promise.all(draft.value.files.map(f => f.text())), ['pixels', 'recording']);
  draft.set({ ...draft.value, body: 'new caption' });
  await draft.flush();
  const [updated] = await reload();
  assert.equal(updated.body, 'new caption');
  const restored = createDrafts().recover(updated);
  await restored.submit(async posts => {
    const [item] = await saveCaptures(destination, posts);
    assert.equal(item.id, 'ack');
    return 1;
  });
  assert.deepEqual(calls, [{ id: failed.id, body: null }, { id: failed.id, body: 'new caption' }]);
  assert.deepEqual(await reload(), []);
});

test('a first reply survives interruption before its thread is created and can only post into that thread', async t => {
  const calls = [];
  t.mock.method(globalThis, 'fetch', async (path, { body }) => {
    calls.push({ path, body, drops: await reload() });
    if (calls.length === 1) throw new TypeError('offline');
    if (path.endsWith('/threads')) return Response.json({ id: 'new-thread' });
    return Response.json({ id: 'saved' });
  });
  const replyTo = { id: 'parent', title: 'Reply thread' };
  const [queued] = await saveCaptures({ ...destination, replyTo }, [{ body: '', files: [memo()] }]);
  assert.ok(calls[0].path.endsWith('/threads'));
  assert.deepEqual(calls[0].drops[0].replyTo, replyTo);
  const [retry] = await reload();
  await sendDrop(retry);
  assert.equal(JSON.parse(calls[1].body).parent_item_id, replyTo.id);
  assert.equal(calls[2].body.get('thread_id'), 'new-thread');
  assert.equal(calls[2].body.get('capture_id'), queued.id);
  assert.deepEqual(await reload(), []);
});

test('a late recording stays in the original draft across a channel switch and restart', async () => {
  const notices = [];
  const drafts = createDrafts((drop, keptMemo) => notices.push([drop.id, keptMemo, rows.has(drop.id)]));
  const origin = drafts('home', 'channel:ch');
  origin.set({ body: 'keep with these', files: [screenshot()], split: false });
  const next = drafts('home', 'channel:other');
  next.set({ body: 'unrelated', files: [], split: false });
  await origin.keepMemo(memo(), destination.channel);
  assert.equal(next.value.body, 'unrelated');
  assert.deepEqual(next.value.files, []);
  const [drop] = await reload();
  assert.deepEqual(notices, [[drop.id, true, true]]);
  assert.equal(drop.channelId, 'ch');
  assert.equal(drop.state, 'editing');
  assert.equal(canRetryDrop(drop, true), false);
  const reopen = createDrafts();
  assert.equal(reopen.recover(drop), reopen('home', 'channel:ch'));
  const { files, body } = reopen('home', 'channel:ch').value;
  assert.equal(body, 'keep with these');
  assert.deepEqual(await Promise.all(files.map(f => f.text())), ['pixels', 'recording']);
  await removeOfflineDrop(drop.id);
  reopen.discard(drop.id);
  assert.equal(reopen('home', 'channel:ch').hasWork, false);
  assert.deepEqual(await reload(), []);
});

test('a restored transfer can move without starting an upload or replacing another channel draft', async () => {
  const drafts = createDrafts();
  const target = drafts('home', 'channel:second');
  target.set({ body: 'keep separate', files: [], split: false });
  await target.flush();
  const old = drafts('home', 'thread:original');
  await old.keepMemo(memo(), destination.channel);
  const [editing] = await reload();
  const moved = await offline.updateOfflineDrop(offline.changeDestination(editing, { id: 'second', slug: 'ideas' }));
  assert.equal(moved.state, 'editing');
  assert.equal(moved.draftKey, 'channel:second');
  assert.equal(moved.threadId, null);
  assert.equal(canRetryDrop(moved, true), false);
  drafts.discard(editing.id);
  const restored = drafts.recover(moved);
  assert.notEqual(target, restored);
  assert.equal(target.value.body, 'keep separate');
  assert.equal(await restored.value.files[0].text(), 'recording');
  assert.equal(old.hasWork, false);
  await removeOfflineDrop(editing.id);
});

test('a delayed edit cannot resurrect a transfer discarded by a different window', async () => {
  const drafts = createDrafts();
  const draft = drafts('home', 'channel:ch');
  await draft.keepMemo(memo(), destination.channel);
  const [drop] = await reload();
  draft.set({ ...draft.value, body: 'late typing' });
  await removeOfflineDrop(drop.id);
  await draft.flush();
  assert.deepEqual(await reload(), []);
  assert.equal(draft.value.body, 'late typing');
  assert.equal(draft.owns(drop.id), false);
});

test('a failed pause never hands the composer a still-retrying copy', async t => {
  t.mock.method(globalThis, 'fetch', async () => { throw new TypeError('offline'); });
  const [pending] = await saveCaptures(destination, [{ body: 'pending', files: [memo()] }]);
  abortNext = 'put';
  await assert.rejects(editOfflineDrop(pending), /storage is full/);
  const [drop] = await reload();
  assert.equal(drop.state, 'queued');
  assert.equal(await drop.files[0].blob.text(), 'recording');
  assert.equal(createDrafts().recover(drop), undefined);
  await removeOfflineDrop(drop.id);
});

test('a blocked recording write warns, retains the text draft and flushes the original audio when space returns', async () => {
  const notices = [];
  const key = 'channel:phone';
  const draft = createDrafts(row => notices.push(row))('home', key);
  draft.set({ body: 'already saved text', files: [], split: false });
  await draft.flush();
  abortNext = 'put';
  await draft.keepMemo(memo(), { id: 'phone', slug: 'phone' });
  assert.match(notices[0].memoryOnly, /storage is full/);
  assert.equal(createDrafts()('home', key).value.body, 'already saved text');
  assert.equal(await draft.value.files[0].text(), 'recording');
  assert.ok(offline.unsafeToClose());
  await draft.flush();
  assert.equal(offline.unsafeToClose(), false);
  const [recovered] = await reload();
  assert.equal(recovered.state, 'editing');
  assert.equal(recovered.body, 'already saved text');
  assert.equal(recovered.id, notices[0].id);
  assert.equal(await recovered.files[0].blob.text(), 'recording');
  await removeOfflineDrop(recovered.id);
});

test('an unload flush cannot overwrite a newer draft write with a stale memory copy', async () => {
  const draft = createDrafts()('home', 'channel:ch');
  abortNext = 'put';
  await draft.keepMemo(memo(), destination.channel);
  draft.set({ ...draft.value, body: 'last edit', files: [...draft.value.files, screenshot()] });
  const latest = draft.flush();
  const leaving = new Event('beforeunload', { cancelable: true });
  await Promise.all([latest, offline.protectOutbox(leaving)]);
  assert.equal(leaving.defaultPrevented, true);
  const [drop] = await reload();
  assert.equal(drop.body, 'last edit');
  assert.deepEqual(drop.files.map(f => f.name), ['memo.m4a', 'image.png']);
  await removeOfflineDrop(drop.id);
});

test('denied cross-tab locks do not prevent local persistence or duplicate a request', async t => {
  const locks = Object.getOwnPropertyDescriptor(navigator, 'locks');
  const denied = async () => { throw new DOMException('Blocked', 'SecurityError'); };
  Object.defineProperty(navigator, 'locks', { configurable: true, value: { request: denied, query: denied } });
  t.after(() => {
    if (locks) Object.defineProperty(navigator, 'locks', locks);
    else delete navigator.locks;
  });
  let calls = 0;
  let staged;
  t.mock.method(globalThis, 'fetch', async () => {
    calls++;
    staged = await reload();
    throw new TypeError('offline');
  });
  const [drop] = await saveCaptures(destination, [{ body: 'available offline', files: [memo()] }]);
  assert.equal(calls, 1);
  assert.equal(staged[0].id, drop.id);
  assert.equal(await (await reload())[0].files[0].blob.text(), 'recording');
  await removeOfflineDrop(drop.id);
});

test('a retry receiving 410 capture_deleted clears the queued drop cleanly without retrying again', async t => {
  const requests = [];
  t.mock.method(globalThis, 'fetch', async (_, { body }) => {
    requests.push(JSON.parse(body).capture_id);
    if (requests.length === 1) throw new TypeError('response lost');
    return Response.json({ code: 'capture_deleted', error: 'capture was already saved and deleted' }, { status: 410 });
  });
  const [queued] = await saveCaptures(destination, [{ body: 'one save', files: [] }]);
  assert.equal(queued.state, 'queued');
  const [retry] = await reload();
  const result = await sendDrop(retry);
  assert.equal(result, null);
  assert.deepEqual(requests, [queued.id, queued.id]);
  assert.deepEqual(await reload(), []);
  assert.deepEqual(await listOfflineDrops('home'), []);
});

test('a 410 capture_deleted whose local cleanup aborts finishes locally on retry without another request', async t => {
  let requests = 0;
  t.mock.method(globalThis, 'fetch', async () => {
    requests++;
    return Response.json({ code: 'capture_deleted', error: 'capture was already saved and deleted' }, { status: 410 });
  });
  const [staged] = await offline.stageOfflineDrops([newCapture(destination, { body: 'purged', files: [] })]);
  abortNext = 'delete';
  const first = await sendDrop(staged);
  assert.equal(first, null);
  assert.equal(requests, 1);
  const [cleanup] = await reload();
  assert.equal(cleanup.sentItemId, 'deleted');
  assert.equal(cleanup.state, 'needs_attention');
  const second = await sendDrop(cleanup);
  assert.equal(second, null);
  assert.equal(requests, 1);
  assert.deepEqual(await reload(), []);
});

test('saveCaptures preserves positional results when one part is 410 capture_deleted and stops auto-retry on 409', async t => {
  const calls = [];
  t.mock.method(globalThis, 'fetch', async (_, { body }) => {
    const id = body instanceof FormData ? body.get('capture_id') : JSON.parse(body).capture_id;
    calls.push(id);
    if (calls.length === 1) {
      return Response.json({ code: 'capture_deleted', error: 'capture was already saved and deleted' }, { status: 410 });
    }
    if (calls.length === 2) {
      return Response.json({ id: 'kept-2' });
    }
    return Response.json({ error: 'conflict: capture already saved with different content' }, { status: 409 });
  });
  const results = await saveCaptures(destination, [
    { body: 'already purged', files: [] },
    { body: 'fresh sibling', files: [] }
  ]);
  assert.equal(results.length, 2);
  assert.equal(results[0], null);
  assert.equal(results[1].id, 'kept-2');
  assert.deepEqual(await reload(), []);

  const [conflicted] = await saveCaptures(destination, [{ body: 'different body', files: [] }]);
  assert.equal(conflicted.state, 'needs_attention');
  assert.equal(canRetryDrop(conflicted), false);
  await removeOfflineDrop(conflicted.id);

  // Also verify failedDrop marks 409 non-auto-retryable directly.
  const [staged] = await offline.stageOfflineDrops([newCapture(destination, { body: 'x', files: [] })]);
  const rejected = await failedDrop(staged, new (await import('../src/lib/api.ts')).HttpError(409, 'conflict'));
  assert.equal(rejected.state, 'needs_attention');
  assert.equal(canRetryDrop(rejected), false);
  await removeOfflineDrop(staged.id);
});

test('createClipSaver clears its cached capture_id after 410 capture_deleted so a later save uses a new ID', async t => {
  const captureIds = [];
  t.mock.method(globalThis, 'fetch', async (_, { body }) => {
    const parsed = JSON.parse(body);
    captureIds.push(parsed.capture_id);
    if (captureIds.length === 1) {
      return Response.json({ code: 'capture_deleted', error: 'capture was already saved and deleted' }, { status: 410 });
    }
    return Response.json({
      id: 'new-clip-item',
      attachments: [{ id: 'new-clip-att', kind: 'video', content_url: '/api/v1/attachments/new-clip-att/content' }]
    });
  });
  const saveClip = createClipSaver(() => {});
  const source = { id: 'src-att', item_id: 'src-item', filename: 'clip.mp4', kind: 'video' };
  const region = { start_ms: 0, end_ms: 1000 };
  await assert.rejects(saveClip('ch', source, region), new RegExp(deletedCaptureMessage));
  const saved = await saveClip('ch', source, region);
  assert.equal(saved.id, 'new-clip-item');
  assert.equal(captureIds.length, 2);
  assert.ok(captureIds[0] && captureIds[1] && captureIds[0] !== captureIds[1]);
});

test('createShelfReferenceSender reuses capture_id on transient failure, resets on 410 capture_deleted, and succeeds on next send', async t => {
  const captureIds = [];
  t.mock.method(globalThis, 'fetch', async (_, { body }) => {
    const parsed = JSON.parse(body);
    captureIds.push(parsed.capture_id);
    if (captureIds.length === 1) throw new TypeError('response lost');
    if (captureIds.length === 2) {
      return Response.json({ code: 'capture_deleted', error: 'capture was already saved and deleted' }, { status: 410 });
    }
    return Response.json({ id: 'fresh-shelf-post' });
  });
  const sendShelf = createShelfReferenceSender();
  const entries = [{ item_id: 'item-1' }];
  await assert.rejects(sendShelf('ch', 'note', entries), /response lost/);
  await assert.rejects(sendShelf('ch', 'note', entries), new RegExp(deletedCaptureMessage));
  const saved = await sendShelf('ch', 'note', entries);
  assert.equal(saved.id, 'fresh-shelf-post');
  assert.equal(captureIds.length, 3);
  assert.equal(captureIds[0], captureIds[1]);
  assert.notEqual(captureIds[1], captureIds[2]);
});
