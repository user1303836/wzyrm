import assert from 'node:assert/strict';
import { registerHooks } from 'node:module';
import { test } from 'node:test';
import {
  rawCollectionOccurrences,
  requireStrictOrderedFiles,
  shelfEntry,
  strictOrderedFiles
} from '../src/lib/shelf.ts';

const recordedUsage = [];

const hooks = registerHooks({
  resolve(id, context, next) {
    if (!context.parentURL?.endsWith('/native.ts') || !id.startsWith('./')) return next(id, context);
    if (id === './api' || id === './usage' || id === './offline') {
      const stub =
        'export const getEffectiveHubUrl = () => window.hub, isLoopbackHub = () => false, getAuthToken = () => window.token, ' +
        'getStoredLibraryId = () => window.library, fileLink = f => f.content_url, getDownloadUrl = null, resolveAssetUrl = url => url, ' +
        'recordFiles = (action, files, library) => window.__recordedUsage.push({ action, ids: files.map(f => f.id), library });';
      return { url: 'data:text/javascript,' + encodeURIComponent(stub), shortCircuit: true };
    }
    return next(id + '.ts', context);
  }
});
const native = await import('../src/lib/native.ts');
hooks.deregister();

function desktop(t, invoke, eventBus) {
  recordedUsage.length = 0;
  const listeners = new Map();
  const listen = async (name, fn) => {
    if (!listeners.has(name)) listeners.set(name, new Set());
    listeners.get(name).add(fn);
    return () => listeners.get(name)?.delete(fn);
  };
  const emitLocal = (name, payload) => {
    for (const fn of listeners.get(name) ?? []) fn({ payload });
  };
  const emitTo = eventBus?.emitTo ?? (async (_target, name, payload) => emitLocal(name, payload));

  globalThis.window = Object.assign(new EventTarget(), {
    __TAURI_INTERNALS__: { invoke },
    __TAURI__: { event: { listen, emitTo } },
    __recordedUsage: recordedUsage,
    hub: 'https://hub.test',
    library: 'lib-1',
    token: null
  });
  t.after(() => {
    native.markOutboundDragEnd();
    native.clearDragCache();
    delete globalThis.window;
  });
  return { listeners, emitLocal };
}

test('pickFolder preserves whitespace-distinct native folder paths without trimming (#258)', async t => {
  const distinct = ['/Volumes/Work/Mix', '/Volumes/Work/Mix ', '/Volumes/Work/Mix\u00A0', '/Volumes/Work/Mix\u3000', '/Volumes/Work/Mix\t'];
  let idx = 0;
  desktop(t, async cmd => {
    assert.equal(cmd, 'pick_folder');
    return distinct[idx++];
  });
  const picked = [];
  for (let i = 0; i < distinct.length; i++) {
    picked.push(await native.pickFolder('Choose folder'));
  }
  assert.deepEqual(picked, distinct);
  assert.equal(new Set(picked).size, 5);
});

test('strictOrderedFiles and rawCollectionOccurrences preserve [P·A, Q·B, P·C] order, duplicates [A, B, A], and unavailable gaps (#281)', () => {
  const sameHash = 'a'.repeat(64);
  const a = { id: 'a', item_id: 'p', filename: 'a.wav', storage_mode: 'managed', blob_hash: sameHash, content_url: '/api/v1/attachments/a/content', kind: 'audio', mime_type: 'audio/wav', size_bytes: 8, storage_backend: 'local', created_at: '2026-12-01T00:00:00Z' };
  const c = { id: 'c', item_id: 'p', filename: 'c.wav', storage_mode: 'managed', blob_hash: sameHash, content_url: '/api/v1/attachments/c/content', kind: 'audio', mime_type: 'audio/wav', size_bytes: 8, storage_backend: 'local', created_at: '2026-12-01T00:00:00Z' };
  const b = { id: 'b', item_id: 'q', filename: 'b.wav', storage_mode: 'managed', blob_hash: 'b'.repeat(64), content_url: '/api/v1/attachments/b/content', kind: 'audio', mime_type: 'audio/wav', size_bytes: 8, storage_backend: 'local', created_at: '2026-12-01T00:00:00Z' };
  const p = { id: 'p', seq: 1, channel_id: 'ch1', channel_slug: 'audio', author_kind: 'user', author_name: 'me', body: 'Private note P https://secret.example/p', pinned: false, created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z', attachments: [a, c] };
  const q = { id: 'q', seq: 2, channel_id: 'ch1', channel_slug: 'audio', author_kind: 'user', author_name: 'me', body: 'Private note Q', pinned: false, created_at: '2026-12-01T00:00:00Z', updated_at: '2026-12-01T00:00:00Z', attachments: [b] };

  // Order across interleaved parents must stay [a, b, c] — NOT regrouped into [a, c, b].
  const interleaved = [shelfEntry(p, a), shelfEntry(q, b), shelfEntry(p, c)];
  const ordered = requireStrictOrderedFiles(interleaved);
  assert.deepEqual(ordered.map(f => f.id), ['a', 'b', 'c']);

  // Duplicate occurrences [A, B, A] survive with ordinals 0, 1, 2.
  const repeated = strictOrderedFiles([shelfEntry(p, a), shelfEntry(q, b), shelfEntry(p, a)]);
  assert.equal(repeated.complete, true);
  assert.deepEqual(repeated.slots.map(s => [s.ordinal, s.attachment_id]), [[0, 'a'], [1, 'b'], [2, 'a']]);
  assert.deepEqual(repeated.files.map(f => f.id), ['a', 'b', 'a']);

  // Saved collection with a missing middle row keeps the unavailable gap at ordinal 1 and stops delivery.
  const collection = {
    id: 'col',
    seq: 3,
    channel_id: 'ch1',
    author_kind: 'user',
    author_name: 'me',
    body: '',
    pinned: false,
    created_at: '2026-12-01T00:00:00Z',
    updated_at: '2026-12-01T00:00:00Z',
    metadata: {
      kind: 'shelf_collection',
      shelf_entries: [
        { item_id: 'p', attachment_id: 'a' },
        { item_id: 'deleted-item', attachment_id: 'x' },
        { item_id: 'p', attachment_id: 'a' }
      ]
    },
    refs: [{ source_item_id: 'col', target_item_id: 'p', relation: 'ref', position: 0, target: p }]
  };
  const raw = rawCollectionOccurrences(collection);
  assert.equal(raw.complete, false);
  assert.deepEqual(raw.files, []);
  assert.deepEqual(
    raw.slots.map(s => ({ ordinal: s.ordinal, status: s.status, attachment_id: s.attachment_id, reason: s.reason })),
    [
      { ordinal: 0, status: 'ok', attachment_id: 'a', reason: undefined },
      { ordinal: 1, status: 'unavailable', attachment_id: 'x', reason: 'missing_item' },
      { ordinal: 2, status: 'ok', attachment_id: 'a', reason: undefined }
    ]
  );

  // Offline or linked entries fail strict release explicitly with their exact ordinal.
  const offlineEntry = shelfEntry(p, { ...c, source_offline: true });
  assert.throws(() => requireStrictOrderedFiles([shelfEntry(p, a), offlineEntry]), /#2.*offline/i);
  const linkedEntry = shelfEntry(p, { ...c, storage_mode: 'linked' });
  assert.throws(() => requireStrictOrderedFiles([shelfEntry(p, a), linkedEntry]), /#2.*linked/i);
});

test('startNativeDragForAttachments and exportStrictFilesFolder refuse partial offline selections instead of dropping them (#281)', async t => {
  const calls = [];
  desktop(t, async cmd => {
    calls.push(cmd);
    return ['/a'];
  });
  const live = { id: 'a', item_id: 'p', filename: 'a.wav', storage_mode: 'managed', content_url: '/api/v1/attachments/a/content' };
  const offline = { id: 'b', item_id: 'p', filename: 'b.wav', storage_mode: 'managed', content_url: '/api/v1/attachments/b/content', source_offline: true };

  await assert.rejects(native.startNativeDragForAttachments([live, offline]), /offline/i);
  await assert.rejects(native.prepareDragFiles([live, offline]), /offline/i);
  assert.throws(() => native.exportStrictFilesFolder('Take', [live, offline]), /#2.*offline/i);
  assert.deepEqual(calls, [], 'must reject partial offline selection before invoking native commands');
});

test('Escape-cancelled macOS native drag never logs fake usage while accepted drop logs once (#29, #118)', async t => {
  let gen = 0;
  const { emitLocal } = desktop(t, async cmd => {
    if (cmd === 'prepare_drag_files') return ['/tmp/a.wav'];
    if (cmd === 'start_native_drag') return ++gen;
  });
  const unsub = await native.subscribeNativeOutboundDragEvents();
  t.after(unsub);

  const file = { id: 'a', item_id: 'p', filename: 'a.wav', content_url: '/api/v1/attachments/a/content' };
  const started = [];
  const offStart = native.onFileDragStarted(files => started.push(files.map(f => f.id)));
  t.after(offStart);

  // 1. Escape-cancelled drag (NSDragOperation::None => accepted: false)
  assert.equal(await native.startNativeDragForAttachments([file]), true);
  assert.deepEqual(started, [['a']]);
  assert.deepEqual(recordedUsage, [], 'must not log usage before OS drop outcome is known');
  emitLocal('wzyrm://outbound-drag-end', { filenames: ['a.wav'], generation: 1, accepted: false, cancelled: true });
  assert.deepEqual(recordedUsage, [], 'cancelled drag must never log fake usage');

  // 2. Accepted drop (NSDragOperation::Copy => accepted: true)
  assert.equal(await native.startNativeDragForAttachments([file]), true);
  emitLocal('wzyrm://outbound-drag-end', { filenames: ['a.wav'], generation: 2, accepted: true, cancelled: false });
  assert.deepEqual(recordedUsage, [{ action: 'drag', ids: ['a'], library: 'lib-1' }]);
});

test('floating Quick Find IPC correlation blocks stale match pairing after failed command or library switch (#129, #280)', async t => {
  let failCommand = false;
  let failMatchEmit = false;
  let emitLocalRef;

  const { emitLocal } = desktop(
    t,
    async (cmd, args) => {
      assert.equal(cmd, 'open_quick_find_result');
      if (failCommand) throw new Error('Workspace is closed');
      emitLocalRef('wzyrm://quick-find-result', args.result);
    },
    {
      emitTo: async (_target, name, payload) => {
        if (failMatchEmit) throw new Error('event channel lost');
        emitLocalRef(name, payload);
      }
    }
  );
  emitLocalRef = emitLocal;

  const received = [];
  const stop = await native.listenQuickFindResults((result, match, meta) => {
    received.push({ result, match, meta });
  });
  t.after(stop);

  const matchB = { source: 'filename', label: 'File', snippet: 'atlas.png', highlights: [], attachment_id: 'att-B', field: 'filename', version: 'v1' };
  const matchA = { source: 'ocr', label: 'Text in image', snippet: 'atlas.png', highlights: [], attachment_id: 'att-A', field: 'ocr', version: 'v1' };

  // Replay #280: B's match event arrives, then B's command fails.
  failCommand = true;
  await assert.rejects(native.openQuickFindResult({ kind: 'item', id: 'post-X' }, matchB), /closed/);
  assert.equal(received.length, 0);

  // Next, A targets the SAME post-X, A's match event fails, and A's command succeeds.
  // B's stale match MUST NOT pair with A; receiver must report correlationFailed.
  failCommand = false;
  failMatchEmit = true;
  await native.openQuickFindResult({ kind: 'item', id: 'post-X' }, matchA);
  assert.equal(received.length, 1);
  assert.equal(received[0].match, undefined);
  assert.equal(received[0].meta.correlationFailed, true);
  assert.equal(received[0].meta.target?.attachment_id, 'att-A');

  // Next, an item open WITHOUT a match on the same post-X must also ignore B's stale match cleanly.
  failMatchEmit = false;
  await native.openQuickFindResult({ kind: 'item', id: 'post-X' });
  assert.equal(received.length, 2);
  assert.equal(received[1].match, undefined);
  assert.equal(received[1].meta.correlationFailed, false);

  // Happy path: correlated operation delivers exact match + target + operationId.
  await native.openQuickFindResult({ kind: 'item', id: 'post-X' }, matchB);
  assert.equal(received.length, 3);
  assert.deepEqual(received[2].match, matchB);
  assert.equal(received[2].meta.correlationFailed, false);
  assert.ok(received[2].meta.operationId);
  assert.equal(received[2].meta.libraryId, 'lib-1');
  assert.equal(received[2].meta.target?.child_id, 'att-B');

  // Library switch between emit and receive flags correlationFailed and suppresses stale match.
  await native.openQuickFindResult({ kind: 'item', id: 'post-X', library_id: 'other-lib' }, matchA);
  assert.equal(received.length, 4);
  assert.equal(received[3].match, undefined);
  assert.equal(received[3].meta.correlationFailed, true);
});
