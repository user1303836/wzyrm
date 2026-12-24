import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { registerHooks } from 'node:module';
import { resolve } from 'node:path';
import {
  HttpError,
  TakeProtocolError,
  validateTakeLookupResponse,
  validateTakeVerifyResponse,
  verifyTakeOriginals
} from '../src/lib/api.ts';
import { hasNestedQuickFindPanel } from '../src/lib/quickFind.ts';
import {
  MAX_BROWSER_TAKE_BATCH_BYTES,
  MAX_TAKE_FILE_BYTES,
  MAX_TAKE_PUBLISH_FILES,
  TAKE_LOOKUP_TIMEOUT_MS,
  TakeError,
  buildTakePublishEntries,
  buildTakeVerifyTargets,
  classifyTakeError,
  classifyTakePickerError,
  classifyTakePublishError,
  createTakeOperationGuard,
  digestLocalFile,
  disambiguateTakeFilenames,
  flattenTakeCompanions,
  formatBrowserDownloadLabel,
  formatMatchedSummary,
  formatPutButtonLabel,
  hexFromBytes,
  lookupTakeByHash,
  prepareVerifiedBrowserOriginals,
  resolveTakeHubName,
  revokeBrowserOriginals,
  sanitizeTakeFilename,
  shouldShowTakeColdStartRow,
  splitTakeDiagnosticMessage,
  takeBrowserBatchLimitError,
  takePrivacyDisclosure,
  takeResultCopy,
  takeSelectionLimitError,
  takeTimeoutCopy
} from '../src/lib/take.ts';
import {
  cancelActiveTakeSeedOp,
  cancelBrowserTakePrepare,
  cancelDesktopTakePublish,
  closeTakeSession,
  getTakeSession,
  hasActiveTakeWork,
  isTakeSessionOpen,
  markQuickFindMounted,
  openTakeSession,
  patchTakeSession,
  resetTakeSessionOnLibrarySwitch,
  runBrowserTakePrepare,
  runDesktopTakePublish,
  runTakeLookup,
  runTakeSeedPickAndLookup,
  scheduleQuickFindUnmount,
  subscribeTakeSession,
  syncTakeKnownChannels
} from '../src/lib/takeSession.ts';

const nativeHooks = registerHooks({
  resolve(id, context, next) {
    if (!context.parentURL?.endsWith('/native.ts') || !id.startsWith('./')) return next(id, context);
    if (id === './api' || id === './usage' || id === './offline') {
      const stub =
        'export const getEffectiveHubUrl = () => "http://127.0.0.1:7433", isLoopbackHub = () => true, ' +
        'getAuthToken = () => "tok-test", getStoredLibraryId = () => "lib-1", ' +
        'fileLink = f => f.content_url, getDownloadUrl = u => u, resolveAssetUrl = u => u, recordFiles = () => {}';
      return { url: 'data:text/javascript,' + encodeURIComponent(stub), shortCircuit: true };
    }
    return next(id + '.ts', context);
  }
});
const {
  cancelTakePublish,
  pickLocalFileDigest,
  pickTakeFolder,
  planTakeFilenames,
  takePublishOriginals
} = await import('../src/lib/native.ts');
nativeHooks.deregister();

const HELLO_SHA256 = '2cf24dba5fb0a30e26e83b2ac5b9e29e1b161e5c1fa7425e73043362938b9824';
const utf8 = new TextEncoder();

async function sha256Of(text) {
  const bytes = utf8.encode(text);
  const digest = await crypto.subtle.digest('SHA-256', bytes);
  return hexFromBytes(new Uint8Array(digest));
}

test('digestLocalFile computes SHA-256 locally, returns basename only, and strips paths', async () => {
  const payload = utf8.encode('hello');
  const file = {
    name: '/Users/studio/Sessions/Take 04/kick_01.wav',
    size: payload.byteLength,
    stream: () =>
      new ReadableStream({
        start(controller) {
          controller.enqueue(payload.subarray(0, 2));
          controller.enqueue(payload.subarray(2));
          controller.close();
        }
      })
  };
  const digest = await digestLocalFile(file);
  assert.deepEqual(digest, {
    display_name: 'kick_01.wav',
    size_bytes: 5,
    sha256: HELLO_SHA256
  });
  assert.equal('path' in digest, false);
});

test('digestLocalFile enforces 32 MiB cap before reading and during streaming', async () => {
  let readAttempted = false;
  await assert.rejects(
    () =>
      digestLocalFile({
        name: 'huge.wav',
        size: MAX_TAKE_FILE_BYTES + 1,
        stream() {
          readAttempted = true;
          throw new Error('must not read oversize file');
        },
        arrayBuffer() {
          readAttempted = true;
          throw new Error('must not read oversize file');
        }
      }),
    (err) => err instanceof TakeError && err.kind === 'file_too_large'
  );
  assert.equal(readAttempted, false);

  let cancelled = false;
  const growing = {
    name: 'growing.wav',
    size: 16,
    stream() {
      let sent = 0;
      return new ReadableStream({
        pull(controller) {
          sent++;
          controller.enqueue(new Uint8Array(64));
          if (sent > 5) controller.close();
        },
        cancel() {
          cancelled = true;
        }
      });
    }
  };
  await assert.rejects(
    () => digestLocalFile(growing, { maxBytes: 100 }),
    (err) => err instanceof TakeError && err.kind === 'file_too_large'
  );
  assert.equal(cancelled, true);
});

test('digestLocalFile fails cleanly when crypto.subtle is unavailable without reading bytes', async () => {
  let readAttempted = false;
  await assert.rejects(
    () =>
      digestLocalFile(
        {
          name: 'sample.wav',
          size: 12,
          stream() {
            readAttempted = true;
            throw new Error('should not read when crypto.subtle is missing');
          }
        },
        { subtle: null }
      ),
    (err) =>
      err instanceof TakeError &&
      err.kind === 'crypto_unavailable' &&
      /insecure connection|HTTPS|desktop app/i.test(err.message)
  );
  assert.equal(readAttempted, false);
});

test('digestLocalFile respects AbortSignal cancellation and rejects unreadable files cleanly', async () => {
  const abort = new AbortController();
  abort.abort();
  await assert.rejects(
    () => digestLocalFile({ name: 'a.wav', size: 4, arrayBuffer: async () => new ArrayBuffer(4) }, { signal: abort.signal }),
    (err) => err instanceof TakeError && err.kind === 'cancelled'
  );

  await assert.rejects(
    () =>
      digestLocalFile({
        name: 'dir',
        size: 0,
        stream() {
          return new ReadableStream({
            start(controller) {
              controller.error(new Error('EISDIR'));
            }
          });
        }
      }),
    (err) => err instanceof TakeError && err.kind === 'invalid_file'
  );
});

test('#04/#14 lookupTakeByHash & verifyTakeOriginals use redirect:error, require HTTP 200, and validate payloads strictly', async () => {
  const prevFetch = globalThis.fetch;
  const requests = [];
  try {
    globalThis.fetch = async (url, init) => {
      requests.push({
        url: String(url),
        method: init?.method,
        redirect: init?.redirect,
        cache: init?.cache,
        body: JSON.parse(String(init?.body))
      });
      return new Response(
        JSON.stringify({
          status: 'not_found',
          scoped_channel_id: 'ch-drums',
          posts: [],
          capabilities: { can_read_content: true, can_jump_channel: false }
        }),
        { status: 200, headers: { 'Content-Type': 'application/json' } }
      );
    };

    const res = await lookupTakeByHash(HELLO_SHA256, 'ch-drums', { hubName: 'studio.ts.net' });
    assert.equal(res.status, 'not_found');
    assert.deepEqual(res.capabilities, { can_read_content: true, can_jump_channel: false });
    assert.equal(requests.length, 1);
    assert.equal(requests[0].url, '/api/v1/take/lookup');
    assert.equal(requests[0].method, 'POST');
    assert.equal(requests[0].redirect, 'error');
    assert.equal(requests[0].cache, 'no-store');
    assert.deepEqual(requests[0].body, { sha256: HELLO_SHA256, channel_id: 'ch-drums' });

    // Reject 204, 206, empty {}, missing companions, unknown status, and malformed capabilities cleanly as protocol errors.
    for (const [label, respFactory] of [
      ['HTTP 204 lookup', () => new Response(null, { status: 204 })],
      ['HTTP 206 lookup', () => new Response(JSON.stringify({ status: 'not_found', scoped_channel_id: '', posts: [] }), { status: 206 })],
      ['empty object {}', () => new Response('{}', { status: 200 })],
      ['unknown status', () => new Response(JSON.stringify({ status: 'mystery', scoped_channel_id: '', posts: [] }), { status: 200 })],
      ['post missing companions', () => new Response(JSON.stringify({ status: 'ok', scoped_channel_id: '', posts: [{ item_id: 'p1', item_seq: 1, channel_id: 'c1', channel_slug: 's', channel_name: 'S', created_at: '2026-01-01T00:00:00Z', snippet: '', matched: [] }] }), { status: 200 })],
      ['malformed capabilities', () => new Response(JSON.stringify({ status: 'not_found', scoped_channel_id: '', posts: [], capabilities: { can_read_content: 'yes', can_jump_channel: true } }), { status: 200 })]
    ]) {
      globalThis.fetch = async () => respFactory();
      await assert.rejects(
        () => lookupTakeByHash(HELLO_SHA256, null, { hubName: 'studio.ts.net' }),
        (err) => err instanceof TakeError && err.kind === 'protocol',
        label
      );
    }

    // verifyTakeOriginals rejects 204, 206, ok:false, and wrong verified_count.
    const verifyTargets = [
      { item_id: 'p1', attachment_id: 'a1', expected_channel: 'c1', expected_hash: HELLO_SHA256, expected_size: 5 }
    ];
    for (const [label, respFactory] of [
      ['verify 204', () => new Response(null, { status: 204 })],
      ['verify 206', () => new Response(JSON.stringify({ ok: true, verified_count: 1 }), { status: 206 })],
      ['verify ok:false', () => new Response(JSON.stringify({ ok: false, verified_count: 0 }), { status: 200 })],
      ['verify wrong count', () => new Response(JSON.stringify({ ok: true, verified_count: 0 }), { status: 200 })]
    ]) {
      globalThis.fetch = async () => respFactory();
      await assert.rejects(
        () => verifyTakeOriginals(HELLO_SHA256, verifyTargets),
        (err) => err instanceof TakeProtocolError,
        label
      );
    }

    // Validated response shapes directly.
    assert.throws(() => validateTakeLookupResponse(null), TakeProtocolError);
    assert.throws(() => validateTakeVerifyResponse({ ok: false, verified_count: 1 }, 1), TakeProtocolError);
    assert.deepEqual(validateTakeVerifyResponse({ ok: true, verified_count: 2 }, 2), { ok: true, verified_count: 2 });

    // Real AbortController timeout produces kind: 'timeout' with hub-named plain-English message.
    globalThis.fetch = (_url, init) =>
      new Promise((_resolve, reject) => {
        init?.signal?.addEventListener('abort', () => {
          reject(new DOMException('Aborted', 'AbortError'));
        });
      });

    await assert.rejects(
      () => lookupTakeByHash(HELLO_SHA256, null, { timeoutMs: 25, hubName: 'studio.ts.net' }),
      (err) =>
        err instanceof TakeError &&
        err.kind === 'timeout' &&
        err.message === 'Couldn’t reach studio.ts.net in time'
    );
    assert.equal(TAKE_LOOKUP_TIMEOUT_MS, 10_000);
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('#03 prepareVerifiedBrowserOriginals checks SHA-256 + size, uses no query token, re-verifies, and fails closed on tampering', async () => {
  const hashA = await sha256Of('ant');
  const hashB = await sha256Of('bee');
  const post = {
    item_id: 'post-1',
    item_seq: 1,
    channel_id: 'ch-1',
    channel_slug: 'notes',
    channel_name: 'Notes',
    created_at: '2026-12-24T10:00:00Z',
    snippet: '',
    matched: [],
    companions: [
      { id: 'att-a', item_id: 'post-1', channel_id: 'ch-1', filename: 'desk.txt', mime_type: 'text/plain', size: 3, sha256: hashA, sort_order: 1 },
      { id: 'att-b', item_id: 'post-1', channel_id: 'ch-1', filename: 'desk.txt', mime_type: 'text/plain', size: 3, sha256: hashB, sort_order: 2 }
    ]
  };
  const rows = flattenTakeCompanions([post]);
  const plannedNames = disambiguateTakeFilenames(rows.map((r) => r.attachment.filename));
  assert.deepEqual(plannedNames, ['desk.txt', 'desk (2).txt']);

  // 1. Happy path: verify #1 -> fetch with redirect:error & zero query token -> verify #2 -> blob URLs created with exact planned names.
  let verifyCalls = 0;
  const fetchedUrls = [];
  const createdUrls = [];
  const revokedUrls = [];
  const ready = await prepareVerifiedBrowserOriginals({
    seedSha256: HELLO_SHA256,
    rows,
    plannedNames,
    verifyFn: async (_seed, targets) => {
      verifyCalls++;
      return { ok: true, verified_count: targets.length };
    },
    fetchFn: async (url, init) => {
      fetchedUrls.push({ url: String(url), redirect: init?.redirect, cache: init?.cache });
      const body = String(url).includes('att-a') ? 'ant' : 'bee';
      return new Response(body, { status: 200, headers: { 'Content-Length': '3' } });
    },
    createObjectURL: () => {
      const u = `blob:test/${createdUrls.length + 1}`;
      createdUrls.push(u);
      return u;
    },
    revokeObjectURL: (u) => revokedUrls.push(u)
  });

  assert.equal(verifyCalls, 2);
  assert.equal(fetchedUrls.length, 2);
  for (const req of fetchedUrls) {
    assert.equal(req.url.includes('token='), false, 'bearer token must never be in query string');
    assert.equal(req.redirect, 'error');
    assert.equal(req.cache, 'no-store');
  }
  assert.deepEqual(
    ready.map((r) => ({ name: r.plannedName, status: r.status, sha256: r.sha256 })),
    [
      { name: 'desk.txt', status: 'queued', sha256: hashA },
      { name: 'desk (2).txt', status: 'queued', sha256: hashB }
    ]
  );

  // Revoke helper cleans up created ObjectURLs cleanly.
  const prevRevoke = URL.revokeObjectURL;
  const revokedViaGlobal = [];
  URL.revokeObjectURL = (u) => revokedViaGlobal.push(u);
  try {
    revokeBrowserOriginals(ready);
    assert.deepEqual(revokedViaGlobal, ['blob:test/1', 'blob:test/2']);
  } finally {
    URL.revokeObjectURL = prevRevoke;
  }

  // 2. Tampered second blob ('bee' -> 'NEW'): fails closed before creating ANY ObjectURL!
  let tamperedCreated = 0;
  await assert.rejects(
    () =>
      prepareVerifiedBrowserOriginals({
        seedSha256: HELLO_SHA256,
        rows,
        plannedNames,
        verifyFn: async (_s, t) => ({ ok: true, verified_count: t.length }),
        fetchFn: async (url) => {
          const body = String(url).includes('att-a') ? 'ant' : 'NEW';
          return new Response(body, { status: 200, headers: { 'Content-Length': '3' } });
        },
        createObjectURL: () => {
          tamperedCreated++;
          return 'blob:should-not-exist';
        }
      }),
    (err) => err instanceof TakeError && err.kind === 'conflict'
  );
  assert.equal(tamperedCreated, 0);

  // 3. HTTP 206 partial content fails closed.
  await assert.rejects(
    () =>
      prepareVerifiedBrowserOriginals({
        seedSha256: HELLO_SHA256,
        rows: [rows[0]],
        plannedNames: ['desk.txt'],
        verifyFn: async () => ({ ok: true, verified_count: 1 }),
        fetchFn: async () => new Response('ant', { status: 206 }),
        createObjectURL: () => 'blob:bad'
      }),
    (err) => err instanceof TakeError && err.kind === 'protocol'
  );

  // 4. Missing second blob (404) fails closed with zero ObjectURLs created.
  let missingCreated = 0;
  await assert.rejects(
    () =>
      prepareVerifiedBrowserOriginals({
        seedSha256: HELLO_SHA256,
        rows,
        plannedNames,
        verifyFn: async (_s, t) => ({ ok: true, verified_count: t.length }),
        fetchFn: async (url) =>
          String(url).includes('att-a')
            ? new Response('ant', { status: 200, headers: { 'Content-Length': '3' } })
            : new Response('missing', { status: 404 }),
        createObjectURL: () => {
          missingCreated++;
          return 'blob:bad';
        }
      }),
    (err) => err instanceof TakeError && err.kind === 'conflict'
  );
  assert.equal(missingCreated, 0);

  assert.equal(formatBrowserDownloadLabel(1), 'Download 1 original');
  assert.equal(formatBrowserDownloadLabel(2), 'Download 2 originals');
});

test('classifyTakeError preserves distinct error kinds including protocol and CANCELLED and sanitizes 400 jargon', () => {
  assert.equal(classifyTakeError(new DOMException('Aborted', 'AbortError'), 'mini').kind, 'cancelled');
  assert.equal(classifyTakeError('CANCELLED: Export cancelled.', 'mini').kind, 'cancelled');
  assert.equal(classifyTakeError(new TakeProtocolError('bad json'), 'mini').kind, 'protocol');

  const timeout = classifyTakeError(Object.assign(new Error('timed out'), { name: 'TimeoutError' }), 'mini');
  assert.equal(timeout.kind, 'timeout');
  assert.equal(timeout.message, 'Couldn’t reach mini in time');

  const offline = classifyTakeError(new TypeError('Failed to fetch'), 'mini');
  assert.equal(offline.kind, 'offline');

  const large = classifyTakeError('FILE_TOO_LARGE: Choose a file up to 32 MB.', 'mini');
  assert.equal(large.kind, 'file_too_large');
  assert.equal(large.message, 'Choose a file up to 32 MB.');

  const invalid = classifyTakePickerError('not a regular file: directory', 'mini');
  assert.equal(invalid.kind, 'invalid_file');

  // F03: Illegal invocation TypeError must NEVER be misclassified as offline.
  const illegalInvoke = classifyTakeError(
    new TypeError("Failed to execute 'fetch' on 'Window': Illegal invocation"),
    'mini'
  );
  assert.equal(illegalInvoke.kind, 'unknown');
  assert.notEqual(illegalInvoke.kind, 'offline');

  const seedRemoved = classifyTakeError(new HttpError(409, 'seed gone', { code: 'seed_removed' }), 'mini');
  assert.equal(seedRemoved.kind, 'seed_removed');
  assert.equal(seedRemoved.message, 'This file is no longer saved alongside the original.');
});

test('#260/#18 result copy covers all states honestly without DB jargon', () => {
  const ok = takeResultCopy('ok', { hubName: 'studio-mac' });
  assert.equal(ok.heading, 'Also on this post');
  assert.equal(/common|varying|session/i.test(ok.heading + ok.detail), false);

  const notFoundScoped = takeResultCopy('not_found', { hubName: 'studio-mac', scopedChannelSlug: 'drums' });
  assert.equal(notFoundScoped.heading, 'No identical file found here');
  assert.match(notFoundScoped.detail, /exact byte/i);
  assert.equal(notFoundScoped.showSearchAllChannels, true);
  assert.equal(notFoundScoped.suggestNarrowChannel, false);

  const notFoundGlobal = takeResultCopy('not_found', { hubName: 'studio-mac', scopedChannelSlug: null });
  assert.equal(notFoundGlobal.heading, 'No identical file found here');
  assert.equal(notFoundGlobal.showSearchAllChannels, false);
  assert.equal(notFoundGlobal.suggestNarrowChannel, false);

  const noCompanions = takeResultCopy('no_companions', { hubName: 'studio-mac', scopedChannelSlug: 'drums' });
  assert.equal(noCompanions.heading, 'No other files on this post');
  assert.equal(noCompanions.detail.includes('managed'), false, 'must say other saved files, not managed files');
  assert.match(noCompanions.detail, /other saved files/i);
  assert.equal(noCompanions.showSearchAllChannels, true);

  const tooManyGlobal = takeResultCopy('too_many_posts', { hubName: 'studio-mac', scopedChannelSlug: null });
  assert.equal(tooManyGlobal.heading, 'Too many matching posts here');
  assert.equal(tooManyGlobal.suggestNarrowChannel, true);

  const tooManyScoped = takeResultCopy('too_many_posts', { hubName: 'studio-mac', scopedChannelSlug: 'drums' });
  assert.equal(tooManyScoped.heading, 'Too many matching posts here');
  assert.equal(tooManyScoped.suggestNarrowChannel, false);

  const tooManyCompanions = takeResultCopy('too_many_companions', { hubName: 'studio-mac' });
  assert.equal(tooManyCompanions.heading, 'Too many files on this post');

  const timeoutCopy = takeTimeoutCopy('studio-mac');
  assert.equal(timeoutCopy.heading, 'Couldn’t reach studio-mac in time');
  assert.notEqual(timeoutCopy.heading, notFoundGlobal.heading);

  assert.equal(resolveTakeHubName({ tailscale: { dns_name: 'mac.tail123.ts.net.' }, hub: { host_name: 'Studio' } }), 'mac.tail123.ts.net');
  assert.equal(resolveTakeHubName({ tailscale: {}, hub: { host_name: 'Studio Mac' } }), 'Studio Mac');
  assert.equal(resolveTakeHubName(null), 'this library');
  assert.equal(
    takePrivacyDisclosure('Studio Mac'),
    'Checks fingerprint only on Studio Mac · file stays here · up to 32 MB'
  );
  assert.equal(formatPutButtonLabel(1), 'Put 1 original here');
  assert.equal(formatPutButtonLabel(3), 'Put 3 originals here');
});

test('flattenTakeCompanions preserves all 24 occurrences across 8 posts without deduplicating aliases', () => {
  const posts = Array.from({ length: 8 }, (_, p) => ({
    item_id: `post-${p + 1}`,
    item_seq: p + 1,
    channel_id: 'ch-1',
    channel_slug: 'drums',
    channel_name: 'Drums',
    created_at: '2026-12-24T10:00:00Z',
    snippet: `Take ${p + 1}`,
    matched: [{ id: `seed-${p}`, item_id: `post-${p + 1}`, channel_id: 'ch-1', filename: 'seed.wav', mime_type: 'audio/wav', size: 1000, sha256: HELLO_SHA256, sort_order: 0 }],
    companions: [
      { id: `c-${p}-1`, item_id: `post-${p + 1}`, channel_id: 'ch-1', filename: 'kick.wav', mime_type: 'audio/wav', size: 2000, sha256: 'a'.repeat(64), sort_order: 1 },
      { id: `c-${p}-2`, item_id: `post-${p + 1}`, channel_id: 'ch-1', filename: 'snare.wav', mime_type: 'audio/wav', size: 3000, sha256: 'b'.repeat(64), sort_order: 2 },
      { id: `c-${p}-3`, item_id: `post-${p + 1}`, channel_id: 'ch-1', filename: 'kick.wav', mime_type: 'audio/wav', size: 2000, sha256: 'a'.repeat(64), sort_order: 3 }
    ]
  }));

  const rows = flattenTakeCompanions(posts);
  assert.equal(rows.length, 24);
  assert.equal(new Set(rows.map((r) => r.key)).size, 24);
  assert.equal(rows[0].attachment.filename, 'kick.wav');
  assert.equal(rows[2].attachment.filename, 'kick.wav');

  const targets = buildTakeVerifyTargets(rows.slice(0, 2));
  assert.deepEqual(targets[0], {
    item_id: 'post-1',
    attachment_id: 'c-0-1',
    expected_channel: 'ch-1',
    expected_hash: 'a'.repeat(64),
    expected_size: 2000
  });
  const entries = buildTakePublishEntries(rows.slice(0, 2));
  assert.deepEqual(entries[0], {
    item_id: 'post-1',
    attachment_id: 'c-0-1',
    channel_id: 'ch-1',
    filename: 'kick.wav',
    sha256: 'a'.repeat(64),
    size: 2000
  });
});

test('#13 disambiguateTakeFilenames matches take-rust 1:1 on C1/BOM/NEL, NFC/NFD collisions, and <=240 UTF-8 bytes', () => {
  const hugeExt = `a.${'x'.repeat(238)}`;
  const planned = disambiguateTakeFilenames([
    '../../dir/Lead.wav',
    'sub\\lead.wav',
    'lead (2).wav',
    'LEAD.WAV',
    'README',
    'readme',
    'archive.tar.gz',
    'archive.tar.gz',
    '..',
    '.env',
    '.env',
    'a\u0081b.bin',
    'a_b.bin',
    '\uFEFFbom\u0085nel.txt',
    'caf\u00e9.txt',
    'cafe\u0301.txt',
    hugeExt,
    hugeExt
  ]);

  assert.deepEqual(planned.slice(0, 16), [
    'Lead.wav',
    'lead (2).wav',
    'lead (2) (2).wav',
    'LEAD (3).WAV',
    'README',
    'readme (2)',
    'archive.tar.gz',
    'archive.tar (2).gz',
    'attachment',
    '.env',
    '.env (2)',
    'a_b.bin',
    'a_b (2).bin',
    'bom_nel.txt',
    'caf\u00e9.txt',
    'cafe\u0301 (2).txt'
  ]);
  for (const name of planned) {
    assert.ok(utf8.encode(name).byteLength <= 240, `exceeded 240 UTF-8 bytes: ${name}`);
  }
  assert.notEqual(planned[16], planned[17]);
  assert.ok(planned[17].endsWith(' (2)'));

  assert.equal(sanitizeTakeFilename('../../etc/passwd'), 'passwd');
  assert.equal(sanitizeTakeFilename('CON.txt'), '_CON.txt');
  assert.equal(sanitizeTakeFilename('..'), 'attachment');
  assert.equal(sanitizeTakeFilename('track:1?.wav'), 'track_1_.wav');
});

test('createTakeOperationGuard cancels and discards stale ops on library switch, new op, or dispose', () => {
  const guard = createTakeOperationGuard('lib-A');
  const op1 = guard.begin();
  assert.equal(op1.isCurrent(), true);
  assert.equal(op1.libraryId, 'lib-A');
  assert.equal(op1.signal.aborted, false);

  const op2 = guard.begin();
  assert.equal(op1.signal.aborted, true);
  assert.equal(op1.isCurrent(), false);
  assert.equal(op2.isCurrent(), true);
  assert.ok(op2.id > op1.id);

  assert.equal(guard.setLibrary('lib-B'), true);
  assert.equal(op2.signal.aborted, true);
  assert.equal(op2.isCurrent(), false);
  assert.equal(guard.libraryId, 'lib-B');

  const op3 = guard.begin();
  assert.equal(op3.libraryId, 'lib-B');
  assert.equal(op3.isCurrent(), true);

  guard.dispose();
  assert.equal(op3.signal.aborted, true);
  assert.equal(op3.isCurrent(), false);
});

test('#09/#13 native Take IPC wrappers support plan_take_filenames, cancel_take_publish, operationId, and untrimmed paths', async () => {
  const prevWindow = globalThis.window;
  const calls = [];
  try {
    globalThis.window = {
      __TAURI__: {
        core: {
          invoke: async (cmd, args) => {
            calls.push({ cmd, args });
            if (cmd === 'pick_local_file_digest') {
              return { display_name: 'loop.wav', size_bytes: 4096, sha256: HELLO_SHA256 };
            }
            if (cmd === 'pick_take_folder') {
              return { path: '/Users/studio/Mix \u00A0', display_name: 'Mix \u00A0' };
            }
            if (cmd === 'plan_take_filenames') {
              return ['kick.wav', 'kick (2).wav'];
            }
            if (cmd === 'cancel_take_publish') {
              return true;
            }
            if (cmd === 'take_publish_originals') {
              return {
                status: 'ok',
                target_dir: args.targetDir,
                written_paths: [`${args.targetDir}/kick.wav`],
                written_names: ['kick.wav'],
                count: 1
              };
            }
            return null;
          }
        }
      }
    };

    const digest = await pickLocalFileDigest('Choose one file');
    assert.deepEqual(digest, { display_name: 'loop.wav', size_bytes: 4096, sha256: HELLO_SHA256 });

    const folder = await pickTakeFolder('Choose folder');
    assert.deepEqual(folder, { path: '/Users/studio/Mix \u00A0', display_name: 'Mix \u00A0' });

    const planned = await planTakeFilenames(['kick.wav', 'kick.wav']);
    assert.deepEqual(planned, ['kick.wav', 'kick (2).wav']);

    const published = await takePublishOriginals({
      targetDir: folder.path,
      seedSha256: HELLO_SHA256,
      operationId: 'op-42',
      entries: [
        {
          item_id: 'item-1',
          attachment_id: 'att-1',
          channel_id: 'ch-1',
          filename: 'kick.wav',
          sha256: 'c'.repeat(64),
          size: 1234
        }
      ]
    });
    assert.equal(published.target_dir, '/Users/studio/Mix \u00A0');
    assert.deepEqual(published.written_names, ['kick.wav']);
    assert.equal(published.count, 1);

    const cancelled = await cancelTakePublish('op-42');
    assert.equal(cancelled, true);

    assert.deepEqual(calls[0], { cmd: 'pick_local_file_digest', args: { title: 'Choose one file' } });
    assert.deepEqual(calls[1], { cmd: 'pick_take_folder', args: { title: 'Choose folder' } });
    assert.deepEqual(calls[2], { cmd: 'plan_take_filenames', args: { names: ['kick.wav', 'kick.wav'] } });
    assert.deepEqual(calls[3], {
      cmd: 'take_publish_originals',
      args: {
        baseUrl: 'http://127.0.0.1:7433',
        token: 'tok-test',
        targetDir: '/Users/studio/Mix \u00A0',
        seedSha256: HELLO_SHA256,
        operationId: 'op-42',
        entries: [
          {
            item_id: 'item-1',
            attachment_id: 'att-1',
            channel_id: 'ch-1',
            filename: 'kick.wav',
            sha256: 'c'.repeat(64),
            size: 1234
          }
        ]
      }
    });
    assert.deepEqual(calls[4], { cmd: 'cancel_take_publish', args: { operationId: 'op-42' } });
  } finally {
    if (prevWindow === undefined) delete globalThis.window;
    else globalThis.window = prevWindow;
  }
});

test('#08 Criterion 4 strict visibility: Take is visible ONLY in completely empty main-window Quick Find', () => {
  assert.equal(
    shouldShowTakeColdStartRow({
      floating: false,
      query: '',
      hasChips: false,
      hasVisual: false,
      takeOpen: false,
      pinning: false
    }),
    true
  );
  assert.equal(shouldShowTakeColdStartRow({ floating: true, query: '', hasChips: false, hasVisual: false, takeOpen: false, pinning: false }), false);
  assert.equal(shouldShowTakeColdStartRow({ floating: false, query: 'k', hasChips: false, hasVisual: false, takeOpen: false, pinning: false }), false);
  assert.equal(shouldShowTakeColdStartRow({ floating: false, query: ' ', hasChips: false, hasVisual: false, takeOpen: false, pinning: false }), false);
  assert.equal(shouldShowTakeColdStartRow({ floating: false, query: '', hasChips: true, hasVisual: false, takeOpen: false, pinning: false }), false);
  assert.equal(shouldShowTakeColdStartRow({ floating: false, query: '', hasChips: false, hasVisual: true, takeOpen: false, pinning: false }), false);
  assert.equal(shouldShowTakeColdStartRow({ floating: false, query: '', hasChips: false, hasVisual: false, takeOpen: true, pinning: false }), false);
  assert.equal(shouldShowTakeColdStartRow({ floating: false, query: '', hasChips: false, hasVisual: false, takeOpen: false, pinning: true }), false);
});

test('TakePanel, QuickFind, and PointerDropPalette enforce Round 1 invariants (#05,#08,#09,#10,#15,#16,#17,#18,#19)', () => {
  const takePanelSrc = readFileSync(resolve(import.meta.dirname, '../src/components/TakePanel.svelte'), 'utf8');
  const takeSessionSrc = readFileSync(resolve(import.meta.dirname, '../src/lib/takeSession.ts'), 'utf8');
  const quickFindSrc = readFileSync(resolve(import.meta.dirname, '../src/components/QuickFind.svelte'), 'utf8');
  const dropPaletteSrc = readFileSync(resolve(import.meta.dirname, '../src/components/PointerDropPalette.svelte'), 'utf8');

  // TakePanel claims [data-qf-nested-panel] so QuickFind yields capture keyboard control.
  assert.ok(takePanelSrc.includes('data-qf-nested-panel'));
  const nestedDoc = {
    querySelector: (sel) => (sel.includes('[data-qf-nested-panel]') ? { dataset: { qfNestedPanel: '' } } : null),
    querySelectorAll: () => []
  };
  assert.equal(hasNestedQuickFindPanel({ contains: () => false, compareDocumentPosition: () => 0 }, null, { doc: nestedDoc }), true);

  // Strictly isolated from audioEngine, zero ad-hoc hex colors, zero transition-all, zero unregistered data-wzyrm-part, zero raw ↑↓ glyphs.
  assert.equal(takePanelSrc.includes('audioEngine'), false);
  assert.equal(/#[0-9a-f]{3,8}\b/i.test(takePanelSrc), false, 'TakePanel must use semantic CSS tokens only');
  assert.equal(takePanelSrc.includes('transition-all') || takePanelSrc.includes('transition: all'), false);
  assert.equal(takePanelSrc.includes('data-wzyrm-part'), false);
  assert.equal(takePanelSrc.includes('↑↓'), false, 'footer must use vector <Icon /> arrows instead of raw Unicode');

  // #05: Jump button keeps focus via aria-busy (never disabled={jumpingItemId === ...}) and QuickFind isolates takeJumpController.
  assert.equal(takePanelSrc.includes('disabled={jumpingItemId'), false);
  assert.ok(takePanelSrc.includes('aria-busy={jumpingItemId === post.item_id}'));
  assert.ok(quickFindSrc.includes('if (takeOpen) return;'));
  assert.ok(quickFindSrc.includes('takeJumpController'));

  // #08: Zero-hit recovery link is completely removed from QuickFind.svelte; stable initialScopeChannelId passed to TakePanel.
  assert.equal(quickFindSrc.includes('data-take-recovery'), false);
  assert.equal(quickFindSrc.includes('Find files saved with it'), false);
  assert.ok(quickFindSrc.includes('initialScopeChannelId={scopeId}'));

  // #16: Coherent listbox/checkbox semantics and >=3:1 contrast border using var(--ink-muted).
  assert.ok(takePanelSrc.includes('aria-multiselectable="true"'));
  assert.ok(takePanelSrc.includes('aria-activedescendant={activeDescendantId}'));
  assert.ok(takePanelSrc.includes('aria-selected={checked}'));
  assert.ok(takePanelSrc.includes('border: 1.5px solid var(--ink-muted);'));

  // #17: Audition number inputs use step="1" so default 500 with min="1" passes HTML5 validity.
  assert.equal(takePanelSrc.includes('step="50"'), false);
  assert.ok(takePanelSrc.includes('step="1"'));

  // #19: PointerDropPalette explicitly ignores drops when [data-qf-nested-panel] is active.
  assert.ok(dropPaletteSrc.includes("document.querySelector('[data-qf-nested-panel]')"));

  // #15, #09, #18, 64-file cap, and library-switch cache/scope reset invariants.
  assert.ok(takePanelSrc.includes('MAX_TAKE_PUBLISH_FILES'));
  assert.ok(takePanelSrc.includes('takeSelectionLimitError'));
  assert.ok(takePanelSrc.includes('audition.clearCache()'));
  assert.ok(takePanelSrc.includes('cancelTakePublish'));
  assert.ok(takePanelSrc.includes('canReadContent'));
  assert.ok(takePanelSrc.includes('canJumpChannel'));

  // Round 2 invariants (F06, F07, F08, F09, F10, F12, F16, F18, F19).
  assert.ok(quickFindSrc.includes('dismissQuickFind'), 'F06: backdrop/Esc/close must route through busy-guarded dismissQuickFind');
  assert.ok(quickFindSrc.includes('hasActiveTakeWork'), 'F06: QuickFind must guard dismiss on active Take work');
  assert.ok(quickFindSrc.includes('markQuickFindMounted') && quickFindSrc.includes('scheduleQuickFindUnmount'), 'F06: QuickFind must preserve Take session across keyed remount');
  assert.ok(takePanelSrc.includes('runDesktopTakePublish') && takePanelSrc.includes('cancelDesktopTakePublish'), 'F06/F07: TakePanel must run desktop publish at session scope');
  assert.ok(takeSessionSrc.includes('classifyTakePickerError'), 'F07: picker errors must use picker-specific classifier');
  assert.ok(takePanelSrc.includes('runTakeSeedPickAndLookup') && takePanelSrc.includes('runTakeLookup'), 'Round 3 P1: seed pick/hash/lookup run at session scope');
  assert.equal(takePanelSrc.includes('written_paths[0] ?? publishResult.target_dir'), false, 'Round 3 F04: reveal must never fall back to unverified target_dir');
  assert.ok(takePanelSrc.includes('take-matched-count'), 'Round 3 F10: normal ok post header renders repeated matched summary');
  assert.ok(takePanelSrc.includes('take-tech-details') && takePanelSrc.includes('splitTakeDiagnosticMessage'), 'Round 3: raw OS errors tucked behind <details> disclosure');
  assert.ok(takePanelSrc.includes("publishResult.status === 'partial'") && takePanelSrc.includes("publishResult.status === 'ok_with_warning'"), 'F07: TakePanel must render partial and ok_with_warning outcomes truthfully');
  assert.ok(takePanelSrc.includes('manual_requested') && takePanelSrc.includes('Stop remaining (') && takePanelSrc.includes('disabled={browserBusy}'), 'F08: single per-file download state machine + disabled Done while queued');
  assert.ok(takePanelSrc.includes('takeBrowserBatchLimitError'), 'F09: browser batch size cap surfaced before fetch');
  assert.ok(takePanelSrc.includes('formatMatchedSummary'), 'F10: bounded matched summary');
  assert.ok(takePanelSrc.includes('cancelActiveJump') && takePanelSrc.includes('lookupGeneration'), 'F12: generation-bound jump cancellation');
  assert.ok(takePanelSrc.includes('{ can_read_content: false, can_jump_channel: false }'), 'F16: fail-closed capabilities fallback');
  assert.ok(takePanelSrc.includes('aria-keyshortcuts="ArrowUp ArrowDown Home End Space X P J Enter"'), 'F18: single-Tab-stop roving listbox shortcuts');
  assert.ok(takePanelSrc.includes('class="take-text-btn take-jump-btn"') && takePanelSrc.includes('tabindex="-1"'), 'F18: interior list controls removed from Tab order');
  assert.ok(takePanelSrc.includes('focusedRowAuditionable') && takePanelSrc.includes("focusedRowAuditionable ? 'Full' : 'Select'"), 'F19: footer hints and bar Play derived from focused row');
  assert.ok(takePanelSrc.includes('.take-post-time') && takePanelSrc.includes('.take-jump-btn'), 'F19: unwrapped timestamp and Jump button styles');
});

test('F03: native browser strict-receiver fetch works in lookup, verify, and prepareVerifiedBrowserOriginals without Illegal invocation', async () => {
  const prevFetch = globalThis.fetch;
  const hashA = await sha256Of('hello-f03');
  const post = {
    item_id: 'post-f03',
    item_seq: 1,
    channel_id: 'ch-1',
    channel_slug: 'general',
    channel_name: 'General',
    created_at: '2026-12-24T10:00:00Z',
    snippet: '',
    matched: [],
    matched_count: 1,
    companions: [
      { id: 'att-f03', item_id: 'post-f03', channel_id: 'ch-1', filename: 'note.txt', mime_type: 'text/plain', size: 9, sha256: hashA, sort_order: 1 }
    ]
  };
  const rows = flattenTakeCompanions([post]);

  // Strict browser-like Window.fetch double requiring exact `this === globalThis` (throws Illegal invocation on undefined or options object).
  function strictWindowFetch(url) {
    if (this !== globalThis) {
      throw new TypeError("Failed to execute 'fetch' on 'Window': Illegal invocation");
    }
    const s = String(url);
    if (s.includes('/api/v1/take/lookup')) {
      return Promise.resolve(
        new Response(
          JSON.stringify({
            status: 'not_found',
            scoped_channel_id: '',
            posts: [],
            capabilities: { can_read_content: true, can_jump_channel: true }
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } }
        )
      );
    }
    if (s.includes('/api/v1/take/verify')) {
      return Promise.resolve(
        new Response(JSON.stringify({ ok: true, verified_count: 1 }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' }
        })
      );
    }
    return Promise.resolve(new Response('hello-f03', { status: 200, headers: { 'Content-Length': '9' } }));
  }

  try {
    globalThis.fetch = strictWindowFetch;
    const lookedUp = await lookupTakeByHash(HELLO_SHA256, null);
    assert.equal(lookedUp.status, 'not_found');

    // Test BOTH default globalThis.fetch AND explicitly passed strictWindowFetch via fetchFn!
    for (const fetchFn of [undefined, strictWindowFetch]) {
      const checked = await prepareVerifiedBrowserOriginals({
        seedSha256: HELLO_SHA256,
        rows,
        plannedNames: ['note.txt'],
        ...(fetchFn ? { fetchFn } : {}),
        createObjectURL: () => 'blob:f03/1',
        revokeObjectURL: () => {}
      });
      assert.equal(checked.length, 1);
      assert.equal(checked[0].plannedName, 'note.txt');
      assert.equal(checked[0].sha256, hashA);
      assert.equal(checked[0].status, 'queued');
    }
  } finally {
    globalThis.fetch = prevFetch;
  }
});

test('F06: takeSession preserves scoped results and active desktop publish across keyed remounts and handles late cancellation', async () => {
  const lib = 'lib-f06';
  const saved = { query: '', literal: false, scopeCleared: false, selected: null, scrollTop: 12 };
  openTakeSession(lib, saved, { id: 'ch-gen', slug: 'general' });
  patchTakeSession(lib, {
    phase: 'result',
    pickedFile: { display_name: 'seed.wav', size_bytes: 100, sha256: HELLO_SHA256 }
  });

  // 1. Synchronous {#key quickFind} remount preserves ordinary scoped results!
  scheduleQuickFindUnmount(lib);
  markQuickFindMounted(lib);
  await new Promise((r) => setTimeout(r, 15));
  assert.equal(isTakeSessionOpen(lib), true);
  assert.equal(getTakeSession(lib).activeScope?.id, 'ch-gen');
  assert.equal(getTakeSession(lib).phase, 'result');

  // 2. Active desktop publish survives unmount + remount and delivers ok_with_warning to re-subscribed UI!
  let finishPublish;
  const observed = [];
  const unsub1 = subscribeTakeSession(lib, (s) => observed.push({ phase: s.phase, status: s.publishResult?.status, commitStarted: s.activePublish?.commitStarted }));
  const publishPromise = runDesktopTakePublish({
    libraryId: lib,
    hubName: 'studio',
    operationId: 'op-f06-1',
    targetDir: '/tmp/out',
    seedSha256: HELLO_SHA256,
    entries: [],
    publishFn: () => new Promise((resolve) => { finishPublish = resolve; }),
    cancelFn: async () => false // too late: commit already started!
  });
  assert.equal(hasActiveTakeWork(lib), true);
  assert.equal(closeTakeSession(lib), null, 'cannot close session while desktop publish is active');

  // Simulate QuickFind unmount while publish is in flight: session stays alive!
  unsub1();
  scheduleQuickFindUnmount(lib);
  await new Promise((r) => setTimeout(r, 15));
  assert.equal(isTakeSessionOpen(lib), true);
  assert.equal(hasActiveTakeWork(lib), true);

  // Remounted TakePanel subscribes and tries late cancel (returns false -> commitStarted = true).
  const observedAfterRemount = [];
  const unsub2 = subscribeTakeSession(lib, (s) => observedAfterRemount.push({ phase: s.phase, status: s.publishResult?.status, commitStarted: s.activePublish?.commitStarted, warning: s.publishResult?.warning }));
  const accepted = await cancelDesktopTakePublish(lib);
  assert.equal(accepted, false);
  assert.equal(getTakeSession(lib).activePublish?.commitStarted, true);

  // Publish settles with ok_with_warning -> remounted UI receives it cleanly!
  finishPublish({
    status: 'ok_with_warning',
    target_dir: '/tmp/out',
    written_paths: ['/tmp/out/a.txt'],
    written_names: ['a.txt'],
    count: 1,
    warning: 'Could not remove private staging directory containing an extra file.'
  });
  await publishPromise;
  assert.equal(hasActiveTakeWork(lib), false);
  assert.equal(getTakeSession(lib).phase, 'done');
  assert.equal(getTakeSession(lib).publishResult?.status, 'ok_with_warning');
  assert.ok(observedAfterRemount.some((e) => e.phase === 'done' && e.status === 'ok_with_warning'));
  unsub2();

  // 3. Genuine close clears session and returns saved QuickFind snapshot.
  const restored = closeTakeSession(lib);
  assert.deepEqual(restored, saved);
  assert.equal(isTakeSessionOpen(lib), false);

  // 4. Library switch cancels in-flight publish and ignores late settlement.
  let cancelledId = null;
  let settleSwitched;
  openTakeSession(lib, saved, null);
  const switchedPub = runDesktopTakePublish({
    libraryId: lib,
    hubName: 'studio',
    operationId: 'op-f06-switch',
    targetDir: '/tmp/out',
    seedSha256: HELLO_SHA256,
    entries: [],
    publishFn: () => new Promise((resolve) => { settleSwitched = resolve; }),
    cancelFn: async (id) => {
      cancelledId = id;
      return true;
    }
  });
  resetTakeSessionOnLibrarySwitch(lib);
  assert.equal(cancelledId, 'op-f06-switch');
  assert.equal(isTakeSessionOpen(lib), false);
  settleSwitched({ status: 'ok', target_dir: '/tmp/out', written_paths: [], written_names: [], count: 0 });
  await switchedPub;
  assert.equal(isTakeSessionOpen(lib), false, 'late settlement from switched library must be ignored');

  // 5. Browser prepare survives keyed remount cleanly (never wedges in publishing), supports cancel, and revokes URLs cleanly.
  openTakeSession(lib, saved, { id: 'ch-gen', slug: 'general' });
  let resolveBrowserPrepare;
  const prepPromise = runBrowserTakePrepare({
    libraryId: lib,
    hubName: 'studio',
    targetCount: 1,
    prepareFn: () => new Promise((resolve) => { resolveBrowserPrepare = resolve; })
  });
  assert.equal(hasActiveTakeWork(lib), true);
  assert.equal(getTakeSession(lib).phase, 'publishing');
  scheduleQuickFindUnmount(lib);
  await new Promise((r) => setTimeout(r, 15));
  assert.equal(hasActiveTakeWork(lib), true, 'browser prepare must survive keyed remount');
  resolveBrowserPrepare([
    { key: 'p1:a1', attachmentId: 'a1', plannedName: 'a.txt', size: 3, sha256: 'a'.repeat(64), blobUrl: 'blob:prep/1', status: 'queued' }
  ]);
  await prepPromise;
  assert.equal(getTakeSession(lib).phase, 'done');
  assert.equal(getTakeSession(lib).browserDispatchActive, true);
  assert.equal(getTakeSession(lib).browserOriginals.length, 1);
  patchTakeSession(lib, { browserDispatchActive: false });
  const prevRevoke = URL.revokeObjectURL;
  const revoked = [];
  URL.revokeObjectURL = (u) => revoked.push(u);
  try {
    closeTakeSession(lib);
    assert.deepEqual(revoked, ['blob:prep/1']);

    // Cancel in-flight browser prepare cleanly returns to result phase.
    openTakeSession(lib, saved, null);
    let abortedSignal = false;
    const cancelPrep = runBrowserTakePrepare({
      libraryId: lib,
      hubName: 'studio',
      targetCount: 1,
      prepareFn: (signal) =>
        new Promise((_resolve, reject) => {
          signal.addEventListener('abort', () => {
            abortedSignal = true;
            reject(new DOMException('Aborted', 'AbortError'));
          });
        })
    });
    assert.equal(cancelBrowserTakePrepare(lib), true);
    await cancelPrep;
    assert.equal(abortedSignal, true);
    assert.equal(getTakeSession(lib).phase, 'result');
    assert.equal(getTakeSession(lib).publishError, 'Download cancelled.');
    closeTakeSession(lib);
  } finally {
    URL.revokeObjectURL = prevRevoke;
  }
});

test('F07: classifyTakePublishError separates Rust publish prefixes from picker directory/file errors', () => {
  // Never misclassify a publish error/warning mentioning "directory" as a seed picker error!
  const stagingWarn = classifyTakePublishError(
    'Could not clean up private staging directory /tmp/stage-123',
    'studio'
  );
  assert.notEqual(stagingWarn.kind, 'invalid_file');
  assert.equal(stagingWarn.message.includes('Choose a regular file'), false);

  assert.equal(classifyTakePublishError('SEED_REMOVED: Seed was removed.', 'studio').kind, 'seed_removed');
  assert.equal(classifyTakePublishError('CONFLICT: kick.wav already exists.', 'studio').kind, 'conflict');
  assert.equal(classifyTakePublishError('NON_LOCAL_VOLUME: Pick a local folder.', 'studio').kind, 'conflict');
  assert.equal(classifyTakePublishError('HUB_UNREACHABLE: Connection refused.', 'studio').kind, 'offline');
  assert.equal(classifyTakePublishError('TARGET_INVALID: Folder was moved.', 'studio').kind, 'conflict');
  assert.equal(classifyTakePublishError('DUPLICATE_OPERATION: Already running.', 'studio').kind, 'conflict');
  assert.equal(classifyTakePublishError('CANCELLED: Export stopped.', 'studio').kind, 'cancelled');

  // Picker classifier still cleanly reports non-regular files.
  assert.equal(classifyTakePickerError('cannot open directory', 'studio').kind, 'invalid_file');
  assert.equal(classifyTakePickerError('FILE_TOO_LARGE: Over 32 MB.', 'studio').kind, 'file_too_large');
});

test('F09: browser batch size cap (32 MiB) rejects oversize selections BEFORE any verify or content fetch', async () => {
  assert.equal(MAX_BROWSER_TAKE_BATCH_BYTES, 32 * 1024 * 1024);
  const bigRowA = {
    key: 'p1:a1',
    postIndex: 0,
    companionIndex: 0,
    post: { item_id: 'p1', channel_id: 'c1' },
    attachment: { id: 'a1', item_id: 'p1', channel_id: 'c1', filename: 'a.bin', mime_type: 'application/octet-stream', size: 20 * 1024 * 1024, sha256: 'a'.repeat(64), sort_order: 1 }
  };
  const bigRowB = {
    key: 'p1:a2',
    postIndex: 0,
    companionIndex: 1,
    post: { item_id: 'p1', channel_id: 'c1' },
    attachment: { id: 'a2', item_id: 'p1', channel_id: 'c1', filename: 'b.bin', mime_type: 'application/octet-stream', size: 13 * 1024 * 1024, sha256: 'b'.repeat(64), sort_order: 2 }
  };
  assert.equal(takeBrowserBatchLimitError([bigRowA]), null);
  assert.match(takeBrowserBatchLimitError([bigRowA, bigRowB]) ?? '', /32 MB|desktop app/i);

  let verifyCalled = false;
  let fetchCalled = false;
  await assert.rejects(
    () =>
      prepareVerifiedBrowserOriginals({
        seedSha256: HELLO_SHA256,
        rows: [bigRowA, bigRowB],
        plannedNames: ['a.bin', 'b.bin'],
        verifyFn: async () => {
          verifyCalled = true;
          return { ok: true, verified_count: 2 };
        },
        fetchFn: async () => {
          fetchCalled = true;
          return new Response('');
        }
      }),
    (err) => err instanceof TakeError && err.kind === 'file_too_large'
  );
  assert.equal(verifyCalled, false);
  assert.equal(fetchCalled, false);
});

test('F10/F11/F16: validateTakeLookupResponse enforces bounded matched_count, unique keys, parent/scope integrity, timestamps, cardinality, and required capabilities', () => {
  const makeAtt = (id, overrides = {}) => ({
    id,
    item_id: 'p1',
    channel_id: 'ch-1',
    filename: `${id}.wav`,
    mime_type: 'audio/wav',
    size: 1024,
    sha256: 'a'.repeat(64),
    sort_order: 0,
    audition_eligible: false,
    ...overrides
  });
  const makePost = (overrides = {}) => ({
    item_id: 'p1',
    item_seq: 1,
    channel_id: 'ch-1',
    channel_slug: 'general',
    channel_name: 'General',
    created_at: '2026-12-24T10:00:00Z',
    snippet: 'session take',
    matched: [makeAtt('seed-1', { sha256: HELLO_SHA256, filename: 'seed.wav' })],
    matched_count: 1,
    companions: [makeAtt('comp-1', { filename: 'kick.wav', sort_order: 1 })],
    ...overrides
  });
  const caps = { can_read_content: true, can_jump_channel: true };

  // F10: 16 matched examples + matched_count: 65 + repeated companion hashes with distinct IDs is valid!
  const matched16 = Array.from({ length: 16 }, (_, i) =>
    makeAtt(`seed-${i}`, { sha256: HELLO_SHA256, filename: 'seed.wav', sort_order: i })
  );
  const valid65 = validateTakeLookupResponse({
    status: 'ok',
    scoped_channel_id: '',
    capabilities: caps,
    posts: [
      makePost({
        matched: matched16,
        matched_count: 65,
        companions: [
          makeAtt('comp-1', { filename: 'kick.wav', sha256: 'b'.repeat(64), sort_order: 16 }),
          makeAtt('comp-2', { filename: 'kick_copy.wav', sha256: 'b'.repeat(64), sort_order: 17 })
        ]
      })
    ]
  });
  assert.equal(valid65.posts[0].matched_count, 65);
  assert.equal(formatMatchedSummary(valid65.posts[0]), 'seed.wav (+64 more)');

  // F11 & F16 invalid envelopes must ALL throw TakeProtocolError before rendering.
  const badCases = [
    ['missing capabilities (F16)', { status: 'not_found', scoped_channel_id: '', posts: [] }, undefined],
    ['matched > 16 examples (F10)', { status: 'ok', scoped_channel_id: '', capabilities: caps, posts: [makePost({ matched: Array.from({ length: 17 }, (_, i) => makeAtt(`m-${i}`, { sha256: HELLO_SHA256 })), matched_count: 17 })] }, undefined],
    ['matched_count < matched.length (F10)', { status: 'ok', scoped_channel_id: '', capabilities: caps, posts: [makePost({ matched: [makeAtt('m1'), makeAtt('m2')], matched_count: 1 })] }, undefined],
    ['duplicate post.item_id (F11)', { status: 'ok', scoped_channel_id: '', capabilities: caps, posts: [makePost(), makePost()] }, undefined],
    ['duplicate companion id in post (F11)', { status: 'ok', scoped_channel_id: '', capabilities: caps, posts: [makePost({ companions: [makeAtt('dup'), makeAtt('dup')] })] }, undefined],
    ['duplicate attachment id across posts (F11)', { status: 'ok', scoped_channel_id: '', capabilities: caps, posts: [makePost({ item_id: 'p1', matched: [makeAtt('s1', { item_id: 'p1', sha256: HELLO_SHA256 })], companions: [makeAtt('shared-att', { item_id: 'p1' })] }), makePost({ item_id: 'p2', matched: [makeAtt('s2', { item_id: 'p2', sha256: HELLO_SHA256 })], companions: [makeAtt('shared-att', { item_id: 'p2' })] })] }, undefined],
    ['impossible calendar date Feb 31 (F11)', { status: 'ok', scoped_channel_id: '', capabilities: caps, posts: [makePost({ created_at: '2026-02-31T12:00:00Z' })] }, undefined],
    ['impossible leap date 2026-02-29 (F11)', { status: 'ok', scoped_channel_id: '', capabilities: caps, posts: [makePost({ created_at: '2026-02-29T12:00:00Z' })] }, undefined],
    ['whitespace-only attachment id (F11)', { status: 'ok', scoped_channel_id: '', capabilities: caps, posts: [makePost({ companions: [makeAtt('   ')] })] }, undefined],
    ['whitespace-only post item_id (F11)', { status: 'ok', scoped_channel_id: '', capabilities: caps, posts: [makePost({ item_id: '   ', matched: [makeAtt('s1', { item_id: '   ', sha256: HELLO_SHA256 })], companions: [makeAtt('c1', { item_id: '   ' })] })] }, undefined],
    ['matched digest does not match requestedSha256 (F11)', { status: 'ok', scoped_channel_id: '', capabilities: caps, posts: [makePost({ matched: [makeAtt('s1', { sha256: 'f'.repeat(64) })] })] }, { requestedSha256: HELLO_SHA256 }],
    ['wrong companion item_id (F11)', { status: 'ok', scoped_channel_id: '', capabilities: caps, posts: [makePost({ companions: [makeAtt('c1', { item_id: 'other-post' })] })] }, undefined],
    ['wrong companion channel_id (F11)', { status: 'ok', scoped_channel_id: '', capabilities: caps, posts: [makePost({ companions: [makeAtt('c1', { channel_id: 'other-ch' })] })] }, undefined],
    ['invalid created_at (F11)', { status: 'ok', scoped_channel_id: '', capabilities: caps, posts: [makePost({ created_at: 'not-a-timestamp' })] }, undefined],
    ['ok with 0 posts (F11)', { status: 'ok', scoped_channel_id: '', capabilities: caps, posts: [] }, undefined],
    ['ok with 0 companions (F11)', { status: 'ok', scoped_channel_id: '', capabilities: caps, posts: [makePost({ companions: [] })] }, undefined],
    ['not_found with posts (F11)', { status: 'not_found', scoped_channel_id: '', capabilities: caps, posts: [makePost()] }, undefined],
    ['no_companions with companions (F11)', { status: 'no_companions', scoped_channel_id: '', capabilities: caps, posts: [makePost()] }, undefined],
    ['too_many_companions with companions (F11)', { status: 'too_many_companions', scoped_channel_id: '', capabilities: caps, posts: [makePost()] }, undefined],
    ['scoped mismatch exactChannelId (F11)', { status: 'ok', scoped_channel_id: 'ch-notes', capabilities: caps, posts: [makePost({ channel_id: 'ch-notes', matched: [makeAtt('s1', { channel_id: 'ch-notes' })], companions: [makeAtt('c1', { channel_id: 'ch-notes' })] })] }, { expectedChannelId: 'ch-1', exactChannelId: true }],
    ['scoped post channel mismatch (F11)', { status: 'ok', scoped_channel_id: 'ch-1', capabilities: caps, posts: [makePost({ channel_id: 'ch-notes', matched: [makeAtt('s1', { channel_id: 'ch-notes' })], companions: [makeAtt('c1', { channel_id: 'ch-notes' })] })] }, { expectedChannelId: 'ch-1', exactChannelId: true }],
    ['unscoped response with non-empty scoped_channel_id (F11)', { status: 'not_found', scoped_channel_id: 'ch-1', capabilities: caps, posts: [] }, { expectedChannelId: null }]
  ];

  for (const [label, payload, opts] of badCases) {
    assert.throws(() => validateTakeLookupResponse(payload, opts), TakeProtocolError, label);
  }
});

test('Round 3 P1: session-owned desktop pick, browser hash, and lookup survive scoped rename remounts + subsequent pick + redirect/deletion copy', async () => {
  const lib = 'lib-r3-remount';
  const saved = { query: '', literal: false, scopeCleared: false, selected: null, scrollTop: 0 };
  const digestA = { display_name: 'seed-a.wav', size_bytes: 128, sha256: HELLO_SHA256 };
  const digestB = { display_name: 'seed-b.wav', size_bytes: 256, sha256: 'e'.repeat(64) };
  const okResponse = (sha, chId = 'ch-1', slug = 'renamed-three') => ({
    status: 'ok',
    scoped_channel_id: chId,
    capabilities: { can_read_content: true, can_jump_channel: true },
    posts: [
      {
        item_id: `post-${sha.slice(0, 6)}`,
        item_seq: 1,
        channel_id: chId,
        channel_slug: slug,
        channel_name: slug,
        created_at: '2026-12-24T10:00:00Z',
        snippet: 'take',
        matched: [
          { id: `m-${sha.slice(0, 6)}`, item_id: `post-${sha.slice(0, 6)}`, channel_id: chId, filename: 'seed.wav', mime_type: 'audio/wav', size: 128, sha256: sha, sort_order: 0 }
        ],
        matched_count: 1,
        companions: [
          { id: `c-${sha.slice(0, 6)}`, item_id: `post-${sha.slice(0, 6)}`, channel_id: chId, filename: 'comp.txt', mime_type: 'text/plain', size: 12, sha256: 'b'.repeat(64), sort_order: 1 }
        ]
      }
    ]
  });

  // 1. Scoped channel rename during pending POST /api/v1/take/lookup completes cleanly with renamed scope (no wedge!).
  openTakeSession(lib, saved, { id: 'ch-1', slug: 'general' });
  syncTakeKnownChannels(lib, [{ id: 'ch-1', slug: 'general' }]);
  let resolveLookup;
  const lookupPromise = runTakeLookup({
    libraryId: lib,
    digest: digestA,
    scope: { id: 'ch-1', slug: 'general' },
    hubName: 'studio',
    lookupFn: () => new Promise((resolve) => { resolveLookup = resolve; })
  });
  assert.equal(getTakeSession(lib).phase, 'loading');
  // Simulate synchronous {#key quickFind} remount + renamed channel list!
  scheduleQuickFindUnmount(lib);
  markQuickFindMounted(lib);
  syncTakeKnownChannels(lib, [{ id: 'ch-1', slug: 'renamed-three' }]);
  assert.equal(getTakeSession(lib).activeScope?.slug, 'renamed-three');
  resolveLookup(okResponse(digestA.sha256, 'ch-1', 'renamed-three'));
  await lookupPromise;
  assert.equal(getTakeSession(lib).phase, 'result');
  assert.equal(getTakeSession(lib).activeScope?.slug, 'renamed-three');
  assert.equal(getTakeSession(lib).scopeMissingConfirmed, false);

  // 2. Scoped channel rename during browser hash chains automatically into lookup with live scope!
  let resolveHash;
  const hashPromise = runTakeSeedPickAndLookup({
    libraryId: lib,
    kind: 'hash',
    hubName: 'studio',
    acquireDigest: () => new Promise((resolve) => { resolveHash = resolve; }),
    lookupFn: async (sha, chId) => okResponse(sha, chId, 'renamed-four')
  });
  assert.equal(getTakeSession(lib).phase, 'hashing');
  scheduleQuickFindUnmount(lib);
  markQuickFindMounted(lib);
  syncTakeKnownChannels(lib, [{ id: 'ch-1', slug: 'renamed-four' }]);
  resolveHash(digestB);
  await hashPromise;
  assert.equal(getTakeSession(lib).phase, 'result');
  assert.equal(getTakeSession(lib).pickedFile?.display_name, 'seed-b.wav');
  assert.equal(getTakeSession(lib).activeScope?.slug, 'renamed-four');

  // 3. Scoped channel rename during desktop picker: cancelled picker returns immediately to actionable state, and subsequent pick works!
  let resolvePick;
  const pickCancelPromise = runTakeSeedPickAndLookup({
    libraryId: lib,
    kind: 'pick',
    hubName: 'studio',
    acquireDigest: () => new Promise((resolve) => { resolvePick = resolve; }),
    lookupFn: async (sha, chId) => okResponse(sha, chId, 'renamed-five')
  });
  assert.equal(getTakeSession(lib).phase, 'hashing');
  scheduleQuickFindUnmount(lib);
  markQuickFindMounted(lib);
  syncTakeKnownChannels(lib, [{ id: 'ch-1', slug: 'renamed-five' }]);
  resolvePick(null); // user cancelled OS picker
  await pickCancelPromise;
  assert.equal(getTakeSession(lib).phase, 'result', 'cancelled picker restores prior actionable phase');
  assert.equal(getTakeSession(lib).activeSeedOp, null);

  // Subsequent seed pick works immediately after recovery!
  await runTakeSeedPickAndLookup({
    libraryId: lib,
    kind: 'pick',
    hubName: 'studio',
    acquireDigest: async () => digestA,
    lookupFn: async (sha, chId) => okResponse(sha, chId, 'renamed-five')
  });
  assert.equal(getTakeSession(lib).phase, 'result');
  assert.equal(getTakeSession(lib).pickedFile?.display_name, 'seed-a.wav');

  // 4. Redirect to uncached channel ID adopts live slug WITHOUT marking "(removed)"!
  await runTakeLookup({
    libraryId: lib,
    digest: digestA,
    scope: { id: 'ch-old', slug: 'old-slug' },
    hubName: 'studio',
    exactChannelId: false,
    lookupFn: async (sha) => okResponse(sha, 'ch-redirected-uncached', 'new-live-slug')
  });
  assert.equal(getTakeSession(lib).activeScope?.id, 'ch-redirected-uncached');
  assert.equal(getTakeSession(lib).activeScope?.slug, 'new-live-slug');
  assert.equal(getTakeSession(lib).scopeMissingConfirmed, false, 'uncached live redirect must NOT show (removed)');

  // Confirmed deletion of a previously known channel DOES set scopeMissingConfirmed!
  syncTakeKnownChannels(lib, [{ id: 'ch-redirected-uncached', slug: 'new-live-slug' }, { id: 'ch-other', slug: 'other' }]);
  assert.equal(getTakeSession(lib).scopeMissingConfirmed, false);
  syncTakeKnownChannels(lib, [{ id: 'ch-other', slug: 'other' }]);
  assert.equal(getTakeSession(lib).scopeMissingConfirmed, true, 'confirmed deletion of known channel sets scopeMissingConfirmed');

  // Explicit cancelActiveTakeSeedOp during a SECOND lookup (after prior result cleared lookup to null) returns cleanly to 'idle', NEVER blank 'result' with lookup === null!
  assert.ok(getTakeSession(lib).lookup !== null, 'precondition: prior result exists before second lookup');
  let lookupAborted = false;
  const abortedLookup = runTakeLookup({
    libraryId: lib,
    digest: digestB,
    scope: null,
    hubName: 'studio',
    lookupFn: (_sha, _ch, opts) =>
      new Promise((_resolve, reject) => {
        opts?.signal?.addEventListener('abort', () => {
          lookupAborted = true;
          reject(new DOMException('Aborted', 'AbortError'));
        });
      })
  });
  assert.equal(cancelActiveTakeSeedOp(lib), true);
  await abortedLookup;
  assert.equal(lookupAborted, true);
  assert.equal(getTakeSession(lib).lookup, null);
  assert.equal(getTakeSession(lib).phase, 'idle', 'cancelling second lookup with cleared lookup must land in idle, never blank result');
  closeTakeSession(lib);
});

test('Round 3 cleanup wording: splitTakeDiagnosticMessage strips raw OS errors into a separate disclosure detail', () => {
  const withOsErr = splitTakeDiagnosticMessage(
    "preserved unexpected entry 'foreign.txt' in staging folder; could not remove private staging directory: Directory not empty (os error 66)"
  );
  assert.equal(/os error 66/i.test(withOsErr.summary), false);
  assert.match(withOsErr.summary, /foreign\.txt/);
  assert.match(withOsErr.summary, /temporary staging folder/i);
  assert.match(withOsErr.detail ?? '', /os error 66/);

  const withErrno = splitTakeDiagnosticMessage('could not clean up: EACCES permission denied');
  assert.equal(/EACCES/.test(withErrno.summary), false);
  assert.match(withErrno.detail ?? '', /EACCES/);

  const plain = splitTakeDiagnosticMessage('The chosen folder moved while saving.');
  assert.equal(plain.summary, 'The chosen folder moved while saving.');
  assert.equal(plain.detail, null);
});

test('64-file batch cap and HTTP 400/415 error sanitization never leak raw backend field jargon', () => {
  assert.equal(MAX_TAKE_PUBLISH_FILES, 64);
  assert.equal(takeSelectionLimitError(0), null);
  assert.equal(takeSelectionLimitError(64), null);
  assert.equal(takeSelectionLimitError(65), 'Select up to 64 files at once.');
  assert.equal(takeSelectionLimitError(128), 'Select up to 64 files at once.');

  const tooMany = classifyTakeError(
    new HttpError(400, 'expected a 64-character lowercase hex seed_sha256 and 1 to 64 targets'),
    'mini'
  );
  assert.equal(tooMany.kind, 'invalid_file');
  assert.equal(tooMany.message, 'Select up to 64 files at once.');
  assert.equal(/seed_sha256|expected_|sha256|item_id|attachment_id/i.test(tooMany.message), false);

  for (const rawBackendError of [
    'sha256 must be 64 lowercase hex characters',
    'each target requires item_id and attachment_id',
    'expected_hash must be 64 lowercase hex characters',
    'expected_size must be non-negative'
  ]) {
    const mapped = classifyTakeError(new HttpError(400, rawBackendError), 'mini');
    assert.equal(mapped.kind, 'invalid_file');
    assert.equal(/seed_sha256|expected_|sha256|item_id|attachment_id/i.test(mapped.message), false, rawBackendError);
  }
});
