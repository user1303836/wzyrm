import { test } from 'node:test';
import assert from 'node:assert/strict';
import { acceptsHandoffs, addArrival, fromOtherDevice, handoffSetting, liveArrival, transfer } from '../src/lib/transfers.ts';
import { createDrafts, TransferDrafts } from '../src/lib/drafts.ts';
import { newCapture, quickCapturePost, quickCaptureRecovery } from '../src/lib/capture.ts';
import { permanentDestination } from '../src/lib/channels.ts';
import { changeDestination, enqueueOfflineDrop, listOfflineDrops, queuedDropToOptimisticItem, removeOfflineDrop,
  stageOfflineDrops, transferFiles, transferSummary, updateOfflineDrop } from '../src/lib/offline.ts';
import { itemDragFiles, shelfEntry } from '../src/lib/shelf.ts';

const local = { name: 'Studio', id: 'desktop' };
const remote = { name: 'Galaxy S25', id: 'phone' };
const files = [
  { id: 'a', filename: 'private.wav', kind: 'audio', item_id: 'p' },
  { id: 'b', filename: 'poster.png', kind: 'image', item_id: 'p' }
];
const post = { id: 'p', source_device: remote.name, body: 'Private notes', attachments: files };
const event = { item_id: post.id, client_id: 'phone-tab', actor_id: 'device:phone', payload: post };

test('arrival requires a live, named, remote source and suppresses local echoes', () => {
  assert.equal(liveArrival(event, local, 'main'), true);
  assert.equal(liveArrival(event, remote, 'second-phone-tab'), false);
  assert.equal(liveArrival(event, local, 'phone-tab'), false);
  assert.equal(liveArrival({ ...event, replayed: true }, local, 'main'), false);
  assert.equal(liveArrival({ ...event, restored: true }, local, 'main'), false);
  assert.equal(liveArrival({ ...event, payload: {} }, local, 'main'), false);
  assert.equal(fromOtherDevice('   ', 'local-owner', local), false);
  assert.equal(fromOtherDevice('  STUDIO ', 'local-owner', local), false);
  assert.equal(fromOtherDevice('old name', 'device:desktop', local), false);
  assert.equal(fromOtherDevice('Studio Mac', 'local-owner', local), true);
});

test('a handoff addresses only the requested content even after sibling edits', () => {
  const request = { source_device: remote.name, item_id: 'p', attachment_id: 'b', kind: 'image' };
  const entry = transfer(post, remote.name, request);
  assert.deepEqual(entry.files, [files[1]]);
  assert.equal(entry.label, 'poster.png');
  assert.equal(entry.text, '');
  assert.equal(transfer({ ...post, id: 'other' }, remote.name, request), null);
  assert.equal(transfer({ ...post, attachments: [files[0]] }, remote.name, request), null);
  assert.equal(transfer(post, remote.name, { ...request, attachment_id: null }), null);
  assert.equal(transfer({ ...post, attachments: [{ ...files[1], item_id: 'wrong' }] }, remote.name, request), null);
  const batch = { item_id: 'p', kind: 'file', attachment_ids: ['b', 'a', 'b'] };
  assert.deepEqual(transfer(post, remote.name, batch).files, [files[1], files[0]]);
  assert.equal(transfer(post, remote.name, { ...batch, attachment_ids: ['a', 'gone'] }), null);
});

test('text and link transfers do not pick up files added later', () => {
  const request = { item_id: 'p', kind: 'text', source_device: local.name };
  const text = transfer(post, local.name, request);
  assert.equal(text.text, post.body);
  assert.deepEqual(text.files, []);
  assert.deepEqual(itemDragFiles(text.item).map((file) => file.content_url.split('?')[0]), ['/api/v1/items/p/text']);
  assert.deepEqual(shelfEntry(text.item).item.attachments, []);
  assert.equal(post.attachments.length, 2);
  assert.equal(text.source, 'Studio');
  const link = { id: 'p', body: '', links: [{ url: 'https://example.com' }] };
  assert.equal(transfer(link, remote.name, { ...request, kind: 'link' }).text, 'https://example.com');
  assert.equal(transfer({ id: 'p', body: '' }, remote.name, request), null);
});

test('bursts update one card, keep the hovered capture stable and deduplicate handoffs', () => {
  const first = transfer(post, remote.name);
  let queue = [first];
  for (let i = 0; i < 16; i++) queue = addArrival(queue, { item: { id: String(i) } }, true);
  assert.equal(queue.length, 10);
  assert.equal(queue[0], first);
  assert.equal(queue[1].item.id, '15');
  queue = addArrival(queue, { ...first, copied: true }, false);
  assert.equal(queue[0].copied, true);
  assert.equal(queue.filter((entry) => entry.item.id === 'p').length, 1);
});

test('clipboard preference defaults to accepting and respects a saved opt-out', () => {
  const previous = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
  const values = new Map();
  try {
    Object.defineProperty(globalThis, 'localStorage', { configurable: true, value: { getItem: (k) => values.get(k) } });
    assert.equal(acceptsHandoffs(), true);
    values.set(handoffSetting, 'false');
    assert.equal(acceptsHandoffs(), false);
    values.set(handoffSetting, 'true');
    assert.equal(acceptsHandoffs(), true);
  } finally {
    if (previous) Object.defineProperty(globalThis, 'localStorage', previous);
    else delete globalThis.localStorage;
  }
});

test('a failed transaction preserves the original File, note and library in memory', async () => {
  const blob = new File(['data'], 'three.wav', { type: 'audio/wav' });
  const input = { id: 'offline', channelId: 'gone', channelSlug: 'gone', threadId: 'thread',
    libraryId: 'one', files: [{ blob, name: blob.name, type: blob.type, size: blob.size }],
    body: 'keep me', createdAt: new Date().toISOString() };
  const held = await enqueueOfflineDrop(input);
  assert.ok(held.memoryOnly);
  assert.equal(held.state, 'needs_attention');
  assert.deepEqual(await listOfflineDrops('two'), []);
  assert.deepEqual(await listOfflineDrops(null), []);
  const [drop] = await listOfflineDrops('one');
  assert.equal(transferFiles(drop)[0], blob);
  assert.equal(drop.body, input.body);
  const moved = changeDestination(drop, { id: 'ok', slug: 'general' });
  assert.equal(moved.threadId, null);
  await updateOfflineDrop(moved);
  const [changed] = await listOfflineDrops('one');
  assert.equal(changed.channelSlug, 'general');
  assert.equal(await transferFiles(changed)[0].text(), 'data');
  await removeOfflineDrop(held.id);
  assert.deepEqual(await listOfflineDrops('one'), []);
  await enqueueOfflineDrop(changed);
  assert.equal(transferFiles((await listOfflineDrops('one'))[0])[0], blob);
  await removeOfflineDrop(held.id);
});

test('replacing a memory-only attachment refreshes the preview and releases the old bytes', async () => {
  const file = text => {
    const blob = new File([text], 'take.wav', { type: 'audio/wav' });
    return { blob, name: blob.name, type: blob.type, size: blob.size };
  };
  const drop = await enqueueOfflineDrop({ id: 'retake', libraryId: 'offline', channelId: 'notes',
    body: '', createdAt: new Date().toISOString(), files: [file('first')] });
  assert.ok(drop.memoryOnly);
  const preview = row => queuedDropToOptimisticItem(row).attachments[0].content_url;
  const before = preview(drop);
  const renamed = await updateOfflineDrop({ ...drop, body: 'new note' });
  assert.equal(preview(renamed), before);
  const replacement = await updateOfflineDrop({ ...renamed, files: [file('other')] });
  const after = preview(replacement);
  assert.equal(await (await fetch(after)).text(), 'other');
  await assert.rejects(fetch(before));
  await removeOfflineDrop(drop.id);
  await assert.rejects(fetch(after));
});

test('unavailable storage keeps a plain Blob recoverable by filename and type', async () => {
  const blob = new Blob(['payload']);
  const drop = await enqueueOfflineDrop({ id: 'large', libraryId: 'copy', files: [
    { blob, name: 'session.mov', type: 'video/quicktime', size: blob.size }
  ] });
  assert.match(drop.memoryOnly, /IndexedDB/);
  const [file] = transferFiles(drop);
  assert.equal(file.type, 'video/quicktime');
  assert.equal(file.name, 'session.mov');
  assert.equal(await file.text(), 'payload');
  await removeOfflineDrop(drop.id);
});

test('waiting and failed transfer counts are distinct', () => {
  assert.equal(transferSummary([{ state: 'needs_attention' }]).label, '1 needs attention');
  assert.equal(transferSummary([{}, { state: 'queued' }, { state: 'auth_required' }]).label, '2 waiting · 1 needs attention');
  assert.equal(transferSummary([{ state: 'auth_required' }, { state: 'needs_attention' }]).label, '2 need attention');
});

test('combining failed saves without IndexedDB keeps a single recoverable copy in memory', async () => {
  const rows = ['a', 'b'].map(id => ({
    id, channelId: 'channel', libraryId: 'memory', body: '', createdAt: new Date().toISOString(),
    files: [{ name: id, blob: new File([id], id) }]
  }));
  await stageOfflineDrops(rows);
  const [combined] = await stageOfflineDrops([{ ...rows[0], files: rows.flatMap(row => row.files) }], 'stage', ['b']);
  assert.ok(combined.memoryOnly);
  assert.deepEqual((await listOfflineDrops('memory')).map(row => row.files.map(file => file.name)), [['a', 'b']]);
  await removeOfflineDrop(combined.id);
});

function retryId(held, draft, post) {
  held.prepareRetry(draft, [post]);
  return post.transferId;
}

test('retrying a split in Transfers removes only the retried file and keeps the other draft', async () => {
  const held = new TransferDrafts();
  const draft = createDrafts()(null, 'channel');
  const files = ['first', 'second', 'third'].map(s => new File([s], s));
  draft.set({ body: 'first #idea', files, split: true });
  await draft.submit(async posts => {
    held.hold('second', draft, posts[1]);
    held.hold('third', draft, posts[2]);
    return 1;
  });
  assert.equal(retryId(held, draft, { body: '#idea', files: [files[1]] }), 'second');
  held.release({ id: 'second', body: '#idea' });
  assert.deepEqual(draft.value, { body: '#idea', files: [files[2]], split: false });
  draft.set({ ...draft.value, body: '#idea\nnew work' });
  held.release({ id: 'third', body: '#idea' });
  assert.deepEqual(draft.value, { body: 'new work', files: [], split: false });
});

test('correcting a rejected post keeps one transfer through toast retry or composer submission', async () => {
  for (const files of [[], [new File(['document'], 'document.txt')]]) {
    const held = new TransferDrafts();
    const draft = createDrafts()(null, 'channel');
    draft.set({ body: 'old', files, split: false });
    await draft.submit(async posts => {
      held.hold('retry', draft, posts[0]);
      return 0;
    });
    draft.set({ ...draft.value, body: 'corrected' });
    assert.equal(held.retryBody('retry'), 'corrected');
    if (files.length) {
      held.release({ id: 'retry', body: 'corrected' });
      assert.equal(draft.hasContent, false);
    } else {
      await draft.submit(async posts => {
        assert.equal(posts[0].transferId, 'retry');
        assert.equal(posts[0].body, 'corrected');
        held.submitted('retry');
        return 1;
      });
    }
    assert.equal(held.retryBody('retry'), undefined);
  }
});

test('clearing a rejected text draft detaches the next unrelated submission', async () => {
  const held = new TransferDrafts();
  const draft = createDrafts()(null, 'channel');
  draft.set({ body: 'old', files: [], split: false });
  await draft.submit(async posts => {
    held.hold('old', draft, posts[0]);
    return 0;
  });
  draft.set({ ...draft.value, body: '' });
  draft.set({ ...draft.value, body: 'new' });
  assert.equal(held.retryBody('old'), undefined);
  await draft.submit(async posts => {
    assert.equal(retryId(held, draft, posts[0]), undefined);
    return 1;
  });
});

test('editing a rejected caption retries the same attachments without claiming another capture', () => {
  const held = new TransferDrafts();
  const draft = createDrafts()(null, 'channel');
  const memo = new File(['voice'], 'memo.webm');
  held.hold('retry', draft, { body: 'first', files: [memo] });
  assert.equal(retryId(held, draft, { body: 'edited', files: [memo] }), 'retry');
  assert.equal(retryId(held, draft, { body: 'edited', files: [new File(['second'], 'memo.webm')] }), undefined);
  held.hold('text', draft, { body: 'note', files: [] });
  assert.equal(retryId(held, draft, { body: 'unrelated', files: [] }), undefined);
});

test('ordinary capture destinations never fall back to a temporary channel', () => {
  const scratch = { slug: '_', kind: 'scratchpad' };
  const temporary = { slug: 'prune', default_ttl_sec: 86400 };
  assert.equal(permanentDestination([scratch, temporary]), undefined);
  assert.equal(permanentDestination([scratch, temporary, { slug: 'safe' }, { slug: 'general' }]).slug, 'general');
});

test('a late rejection cannot attach a Quick Capture to another channel or to a newer draft', () => {
  const original = new File(['first'], 'general.txt');
  const failed = { library: 'L', channel: 'general', body: 'general copy', files: [original], id: 'pending' };
  const blank = { library: 'L', channel: 'general', body: '', files: [] };
  assert.equal(quickCaptureRecovery(failed, blank, false), 'restore');
  assert.equal(quickCaptureRecovery(failed, blank, true), 'transfers');
  for (const next of [
    { channel: 'notes' }, { library: 'other' }, { body: 'new in notes' }, { files: [new File(['second'], 'notes.txt')] }
  ]) {
    const draft = { ...blank, ...next };
    assert.equal(quickCaptureRecovery(failed, draft, false), 'transfers');
    assert.equal(quickCaptureRecovery({ ...failed, memoryOnly: true }, draft, false), 'keep');
    assert.equal(quickCaptureRecovery({ ...failed, id: undefined }, draft, false), 'keep');
    assert.equal(draft.files.includes(original), false);
    assert.equal(quickCapturePost(draft, draft.library).transferId, undefined);
  }
});

test('correcting a rejected Quick Capture updates one transfer and retries the same capture ID', async () => {
  const destination = { libraryId: 'test', channel: { id: 'one', slug: 'general' }, threadId: null };
  const draft = { library: 'test', channel: 'one', body: 'typo', files: [], id: 'quick-retry' };
  try {
    await enqueueOfflineDrop(newCapture(destination, quickCapturePost(draft, 'test')));
    const post = quickCapturePost({ ...draft, body: ' corrected ' }, 'test');
    await enqueueOfflineDrop(newCapture(destination, post));
    assert.deepEqual((await listOfflineDrops('test')).map(row => [row.id, row.body]), [['quick-retry', 'corrected']]);
    assert.throws(() => quickCapturePost(draft, 'other'), /original library/);
  } finally {
    await removeOfflineDrop(draft.id);
  }
});

test('changing, restoring or discarding a corrected transfer releases only its reviewed caption and file', async () => {
  for (const newer of [false, true]) {
    const draft = createDrafts()(null, 'channel:general');
    const held = new TransferDrafts();
    const file = new File(['change'], 'change.txt');
    draft.set({ body: 'original', files: [file], split: false });
    await draft.submit(async ([post]) => {
      held.hold('change', draft, post);
      return 0;
    });
    draft.set({ ...draft.value, body: 'corrected' });
    const reviewed = { id: 'change', body: held.retryBody('change') };
    if (newer) draft.set({ ...draft.value, body: 'still editing' });
    held.release(reviewed);
    assert.equal(draft.value.body, newer ? 'still editing' : '');
    assert.deepEqual(draft.value.files, newer ? [file] : []);
  }
});
