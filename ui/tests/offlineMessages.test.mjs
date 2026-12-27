import assert from 'node:assert/strict';
import test from 'node:test';
import { saveCaptures, sendDrop } from '../src/lib/capture.ts';
import {
  describeStorageError,
  enqueueOfflineDrop,
  formatMemoryOnlyNotice,
  listOfflineDrops,
  removeOfflineDrop,
  saveCachedFeed,
  setOfflineStorageErrorHandler
} from '../src/lib/offline.ts';

const RAW_ENGINE_JARGON =
  /indexeddb|object\s+store|blob\/file|datacloneerror|invalidstateerror|unknownerror|transactioninactiveerror|idbobjectstore|transaction aborted|could not be cloned|failed to execute/i;

const local = new Map();
Object.defineProperty(globalThis, 'localStorage', {
  configurable: true,
  value: {
    getItem: key => local.get(key) ?? null,
    setItem: (key, value) => local.set(key, value),
    removeItem: key => local.delete(key)
  }
});

let nextPutFailure = null;
const rows = new Map();
const db = {
  transaction() {
    const changes = [];
    let aborted = false;
    const tx = {
      error: null,
      abort() {
        aborted = true;
      },
      objectStore: () => ({
        put(row) {
          if (nextPutFailure?.mode === 'throw') {
            const err = nextPutFailure.error;
            nextPutFailure = null;
            throw err;
          }
          changes.push(['put', row]);
          return {};
        },
        delete(id) {
          changes.push(['delete', id]);
          return {};
        },
        get(id) {
          const req = { result: rows.get(id) };
          queueMicrotask(() => req.onsuccess?.());
          return req;
        },
        getAll() {
          const req = { result: [...rows.values()] };
          queueMicrotask(() => req.onsuccess?.());
          return req;
        }
      })
    };
    setImmediate(() => {
      if (aborted) return;
      if (nextPutFailure?.mode === 'abort' && changes.some(([kind]) => kind === 'put')) {
        const err = nextPutFailure.error;
        nextPutFailure = null;
        tx.error = err;
        tx.onabort?.();
        return;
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
    const req = { result: db };
    queueMicrotask(() => req.onsuccess());
    return req;
  }
};

test('describeStorageError maps quota and raw IndexedDB/engine errors to calm plain English', () => {
  const quotaCases = [
    new DOMException('The quota has been exceeded.', 'QuotaExceededError'),
    new DOMException('Storage full', 'NS_ERROR_DOM_QUOTA_REACHED'),
    { name: 'Error', code: 22, message: 'QUOTA_EXCEEDED_ERR' },
    new Error('QuotaExceededError: disk limit reached')
  ];
  for (const err of quotaCases) {
    const msg = describeStorageError(err, 'Fallback message.');
    assert.match(msg, /browser storage is full/i);
    assert.doesNotMatch(msg, RAW_ENGINE_JARGON);
  }

  const webkitErr = new Error('Error preparing Blob/File data to be stored in object store');
  const webkitDefault = describeStorageError(webkitErr);
  assert.match(webkitDefault, /local storage couldn't save the attached files offline/i);
  assert.doesNotMatch(webkitDefault, RAW_ENGINE_JARGON);

  const cloneErr = new DOMException('The object could not be cloned.', 'DataCloneError');
  const cloneDefault = describeStorageError(cloneErr);
  assert.match(cloneDefault, /local storage couldn't save the attached files offline/i);
  assert.doesNotMatch(cloneDefault, RAW_ENGINE_JARGON);

  const otherEngineErrors = [
    webkitErr,
    cloneErr,
    new DOMException('Error preparing Blob/File data to be stored in object store', 'UnknownError'),
    new DOMException('An unknown error occurred while writing.', 'UnknownError'),
    new DOMException('A mutation operation was attempted on a database that did not allow mutations.', 'InvalidStateError'),
    new DOMException('The transaction was aborted.', 'AbortError'),
    new DOMException('Transaction is not active.', 'TransactionInactiveError'),
    new Error('IndexedDB transaction aborted'),
    new Error("Failed to execute 'put' on 'IDBObjectStore': The object could not be cloned."),
    new Error('Browser offline storage (IndexedDB) is unavailable'),
    null,
    undefined
  ];

  for (const err of otherEngineErrors) {
    const withFallback = describeStorageError(err, "Local storage couldn't save the attached file offline.");
    assert.equal(withFallback, "Local storage couldn't save the attached file offline.");
    assert.doesNotMatch(withFallback, RAW_ENGINE_JARGON);

    const withoutFallback = describeStorageError(err);
    assert.match(withoutFallback, /local storage couldn't save/i);
    assert.doesNotMatch(withoutFallback, RAW_ENGINE_JARGON);
  }
});

test('formatMemoryOnlyNotice explains local storage failure, keeping window open, and Retry cleanly', () => {
  const oneFile = formatMemoryOnlyNotice({
    memoryOnly: "Local storage couldn't save the attached file offline.",
    state: 'needs_attention'
  });
  assert.equal(
    oneFile,
    "Local storage couldn't save the attached file offline. Keep this window open until saved. Reconnect and choose Retry to send."
  );
  assert.doesNotMatch(oneFile, RAW_ENGINE_JARGON);

  const quota = formatMemoryOnlyNotice({
    memoryOnly: 'Browser storage is full — free some space to keep offline captures.',
    state: 'needs_attention'
  });
  assert.equal(
    quota,
    'Browser storage is full — free some space to keep offline captures. Keep this window open until saved. Reconnect and choose Retry to send.'
  );
  assert.doesNotMatch(quota, RAW_ENGINE_JARGON);

  const editing = formatMemoryOnlyNotice({
    memoryOnly: "Local storage couldn't save the attached file offline.",
    state: 'editing'
  });
  assert.equal(
    editing,
    "Local storage couldn't save the attached file offline. Keep this window open until saved."
  );

  const uploading = formatMemoryOnlyNotice({
    memoryOnly: "Local storage couldn't save the attached file offline.",
    state: 'needs_attention',
    uploading: true
  });
  assert.equal(
    uploading,
    "Local storage couldn't save the attached file offline. Keep this window open until saved."
  );

  const stagingToast = formatMemoryOnlyNotice(
    { memoryOnly: "Local storage couldn't save the attached files offline.", state: 'needs_attention' },
    { includeRetry: false }
  );
  assert.equal(
    stagingToast,
    "Local storage couldn't save the attached files offline. Keep this window open until saved."
  );

  const auth = formatMemoryOnlyNotice({
    memoryOnly: "Local storage couldn't save the attached file offline.",
    state: 'auth_required'
  });
  assert.equal(
    auth,
    "Local storage couldn't save the attached file offline. Keep this window open until saved. Sign in and choose Retry to send."
  );

  // Defense-in-depth: even if a raw engine error were passed directly, sanitize it cleanly.
  const sanitized = formatMemoryOnlyNotice({
    memoryOnly: 'Error preparing Blob/File data to be stored in object store',
    state: 'needs_attention',
    files: [
      { name: 'a.png', type: 'image/png', size: 10, blob: new Blob(['a']) },
      { name: 'b.txt', type: 'text/plain', size: 10, blob: new Blob(['b']) }
    ]
  });
  assert.equal(
    sanitized,
    "Local storage couldn't save the attached files offline. Keep this window open until saved. Reconnect and choose Retry to send."
  );
  assert.doesNotMatch(sanitized, RAW_ENGINE_JARGON);
});

test('WebKit Blob/File IndexedDB failure falls back to memory without leaking jargon and retries cleanly', async t => {
  const destination = {
    libraryId: 'webkit-lib',
    channel: { id: 'ch-1', slug: 'general' },
    threadId: null,
    isCurrent: () => true
  };
  const firstFile = new File(['hello-image'], 'photo.png', { type: 'image/png' });
  const secondFile = new File(['hello-notes'], 'notes.txt', { type: 'text/plain' });

  for (const mode of ['throw', 'abort']) {
    nextPutFailure = {
      mode,
      error: new DOMException('Error preparing Blob/File data to be stored in object store', 'UnknownError')
    };
    const stagedNotices = [];
    let attempt = 0;
    const uploaded = [];
    t.mock.method(globalThis, 'fetch', async (_url, { body }) => {
      attempt++;
      if (attempt === 1) throw new TypeError('Failed to fetch');
      uploaded.push({
        captureId: body.get('capture_id'),
        caption: body.get('body'),
        files: body.getAll('files').map(f => ({ name: f.name, size: f.size }))
      });
      return Response.json({ id: 'saved-' + mode });
    });

    const [drop] = await saveCaptures(
      {
        ...destination,
        onStaged: drops => stagedNotices.push(...drops.map(d => formatMemoryOnlyNotice(d, { includeRetry: false })))
      },
      [{ body: 'Field report', files: [firstFile, secondFile] }]
    );

    assert.equal(drop.state, 'needs_attention');
    assert.equal(drop.memoryOnly, "Local storage couldn't save the attached files offline.");
    assert.doesNotMatch(drop.memoryOnly, RAW_ENGINE_JARGON);
    assert.equal(
      stagedNotices[0],
      "Local storage couldn't save the attached files offline. Keep this window open until saved."
    );
    const transferNotice = formatMemoryOnlyNotice(drop);
    assert.equal(
      transferNotice,
      "Local storage couldn't save the attached files offline. Keep this window open until saved. Reconnect and choose Retry to send."
    );
    assert.doesNotMatch(transferNotice, RAW_ENGINE_JARGON);

    const listed = await listOfflineDrops('webkit-lib');
    assert.equal(listed.length, 1);
    assert.equal(listed[0].body, 'Field report');
    assert.deepEqual(listed[0].files.map(f => f.name), ['photo.png', 'notes.txt']);

    // Retry after reconnecting sends the single post with caption + both attachments intact.
    const saved = await sendDrop(listed[0], { isCurrent: () => true });
    assert.equal(saved.id, 'saved-' + mode);
    assert.equal(uploaded.length, 1);
    assert.equal(uploaded[0].captureId, drop.id);
    assert.equal(uploaded[0].caption, 'Field report');
    assert.deepEqual(uploaded[0].files, [
      { name: 'photo.png', size: firstFile.size },
      { name: 'notes.txt', size: secondFile.size }
    ]);
    assert.deepEqual(await listOfflineDrops('webkit-lib'), []);
  }
});

test('cache write warnings and DataCloneError / UnknownError outbox writes never leak raw engine strings', async t => {
  const warnings = [];
  setOfflineStorageErrorHandler(msg => warnings.push(msg));
  t.after(() => setOfflineStorageErrorHandler(null));

  nextPutFailure = {
    mode: 'abort',
    error: new Error('Error preparing Blob/File data to be stored in object store')
  };
  await saveCachedFeed('ch:general:', [], 'warn-lib');
  assert.equal(warnings.length, 1);
  assert.equal(warnings[0], 'Could not update the local offline cache.');
  assert.doesNotMatch(warnings[0], RAW_ENGINE_JARGON);

  nextPutFailure = {
    mode: 'throw',
    error: new DOMException('The object could not be cloned.', 'DataCloneError')
  };
  const drop = await enqueueOfflineDrop({
    id: 'clone-err',
    libraryId: 'warn-lib',
    channelId: 'ch-1',
    channelSlug: 'general',
    body: 'Caption',
    files: [{ name: 'clip.wav', type: 'audio/wav', size: 4, blob: new File(['wave'], 'clip.wav', { type: 'audio/wav' }) }],
    createdAt: new Date().toISOString(),
    sourceDevice: 'Test'
  });
  assert.equal(drop.memoryOnly, "Local storage couldn't save the attached file offline.");
  assert.doesNotMatch(drop.memoryOnly, RAW_ENGINE_JARGON);
  await removeOfflineDrop(drop.id);
});
