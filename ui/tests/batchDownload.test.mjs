import assert from 'node:assert/strict';
import { registerHooks } from 'node:module';
import { test } from 'node:test';
import {
  classifyDownloadFailure,
  formatBatchDownloadFeedback,
  formatFailedFilenames
} from '../src/lib/batchDownload.ts';

const hooks = registerHooks({
  resolve(id, context, next) {
    if (!context.parentURL?.endsWith('/native.ts') || !id.startsWith('./')) return next(id, context);
    if (id === './api' || id === './usage' || id === './offline') {
      const stub =
        'export const getEffectiveHubUrl = () => window.hub ?? "https://hub.test", ' +
        'isLoopbackHub = () => false, getAuthToken = () => window.token ?? null, ' +
        'getStoredLibraryId = () => window.library ?? "lib-1", ' +
        'fileLink = f => f.content_url, ' +
        'getDownloadUrl = u => (u.includes("?") ? u + "&download=1" : u + "?download=1"), ' +
        'resolveAssetUrl = url => url, ' +
        'recordFiles = (...args) => window.recorded?.push(args);';
      return { url: 'data:text/javascript,' + encodeURIComponent(stub), shortCircuit: true };
    }
    return next(id + '.ts', context);
  }
});
const native = await import('../src/lib/native.ts');
hooks.deregister();

const makeAtt = (id, filename, extra = {}) => ({
  id,
  item_id: 'item-' + id,
  kind: 'file',
  filename,
  mime_type: 'text/plain',
  size_bytes: 128,
  storage_mode: 'managed',
  storage_backend: 'local',
  content_url: `/api/v1/attachments/${id}/content`,
  created_at: '2026-12-27T00:00:00Z',
  ...extra
});

function setupDesktop(t, invoke) {
  const recorded = [];
  globalThis.window = Object.assign(new EventTarget(), {
    __TAURI__: { core: { invoke } },
    hub: 'https://hub.test',
    library: 'lib-1',
    token: null,
    recorded
  });
  t.after(() => { delete globalThis.window; });
  return { recorded };
}

function setupBrowser(t, fetchImpl) {
  const clicks = [];
  const recorded = [];
  globalThis.window = Object.assign(new EventTarget(), {
    hub: 'https://hub.test',
    library: 'lib-1',
    token: null,
    recorded
  });
  const body = { appendChild: (el) => el };
  globalThis.document = {
    body,
    createElement: () => ({
      href: '',
      download: '',
      rel: '',
      click() { clicks.push({ href: this.href, download: this.download }); },
      remove() {}
    })
  };
  const prevFetch = globalThis.fetch;
  globalThis.fetch = fetchImpl;
  t.after(() => {
    delete globalThis.window;
    delete globalThis.document;
    globalThis.fetch = prevFetch;
  });
  return { clicks, recorded };
}

test('classifyDownloadFailure distinguishes removed 404/410 from retryable transient, offline, and local disk errors', () => {
  const att = makeAtt('1', 'réunion.txt');

  const notFound404 = classifyDownloadFailure(att, 'Could not download the file (HTTP 404 Not Found).');
  assert.equal(notFound404.kind, 'not_found');
  assert.equal(notFound404.status, 404);
  assert.equal(notFound404.notFound, true);
  assert.equal(notFound404.retryable, false);

  const gone410 = classifyDownloadFailure(att, Object.assign(new Error('Gone'), { status: 410 }));
  assert.equal(gone410.kind, 'not_found');
  assert.equal(gone410.notFound, true);
  assert.equal(gone410.retryable, false);

  const transient503 = classifyDownloadFailure(att, 'Could not download the file (HTTP 503 Service Unavailable).');
  assert.equal(transient503.kind, 'transient');
  assert.equal(transient503.status, 503);
  assert.equal(transient503.notFound, false);
  assert.equal(transient503.retryable, true);

  const networkErr = classifyDownloadFailure(att, new TypeError('Failed to fetch'));
  assert.equal(networkErr.kind, 'transient');
  assert.equal(networkErr.notFound, false);
  assert.equal(networkErr.retryable, true);

  const localDirErr = classifyDownloadFailure(att, 'failed to locate Downloads directory: No such file or directory');
  assert.equal(localDirErr.kind, 'error');
  assert.equal(localDirErr.notFound, false);
  assert.equal(localDirErr.retryable, true);

  const offlineAtt = classifyDownloadFailure(makeAtt('2', 'drive.mov', { source_offline: true }), null);
  assert.equal(offlineAtt.kind, 'offline');
  assert.equal(offlineAtt.notFound, false);
  assert.equal(offlineAtt.retryable, true);

  const storageOffline = classifyDownloadFailure(att, 'storage_offline: volume disconnected');
  assert.equal(storageOffline.kind, 'offline');
  assert.equal(storageOffline.notFound, false);
  assert.equal(storageOffline.retryable, true);
});

test('downloadAttachments on desktop retains partial failure filename + reason and supports retrying only failed files', async t => {
  const files = [
    makeAtt('1', 'alpha.txt'),
    makeAtt('2', 'beta.txt'),
    makeAtt('3', 'réunion.txt'),
    makeAtt('4', 'delta.txt'),
    makeAtt('5', 'epsilon.txt'),
    makeAtt('6', 'zeta.txt')
  ];
  const calls = [];
  let failReunion = true;
  setupDesktop(t, async (cmd, args) => {
    assert.equal(cmd, 'save_attachment_to_downloads');
    calls.push(args.att.filename);
    if (args.att.filename === 'réunion.txt' && failReunion) {
      throw 'Could not download the file (HTTP 503 Service Unavailable).';
    }
    return `/Users/tester/Downloads/${args.att.filename}`;
  });

  const first = await native.downloadAttachments(files);
  assert.equal(first.mode, 'desktop');
  assert.equal(first.total, 6);
  assert.equal(first.count, 5);
  assert.equal(first.saved.length, 5);
  assert.equal(first.failed.length, 1);
  assert.equal(first.failed[0].attachment.filename, 'réunion.txt');
  assert.equal(first.failed[0].retryable, true);
  assert.equal(first.failed[0].notFound, false);
  assert.equal(first.lastPath, '/Users/tester/Downloads/zeta.txt');

  const fb = formatBatchDownloadFeedback(first);
  assert.equal(fb.message, 'Saved 5 files · 1 failed (réunion.txt)');
  assert.equal(fb.primaryAction, 'retry');
  assert.equal(fb.secondaryAction, 'reveal');
  assert.equal(fb.revealPath, '/Users/tester/Downloads/zeta.txt');
  assert.equal(fb.wrap, true);
  assert.deepEqual(fb.retryFiles.map(f => f.filename), ['réunion.txt']);

  calls.length = 0;
  failReunion = false;
  const retryRes = await native.downloadAttachments(fb.retryFiles);
  assert.deepEqual(calls, ['réunion.txt']);
  assert.equal(retryRes.count, 1);
  assert.equal(retryRes.failed.length, 0);
  const retryFb = formatBatchDownloadFeedback(retryRes);
  assert.equal(retryFb.message, 'Saved 1 file to Downloads');
  assert.equal(retryFb.primaryAction, 'reveal');
  assert.equal(retryFb.secondaryAction, null);
});

test('downloadAttachments on desktop reports clear feedback and retry when every save fails', async t => {
  const files = Array.from({ length: 6 }, (_, i) => makeAtt(String(i + 1), `doc-${i + 1}.txt`));
  setupDesktop(t, async () => {
    throw 'Could not download the file (HTTP 503 Service Unavailable).';
  });

  const res = await native.downloadAttachments(files);
  assert.equal(res.count, 0);
  assert.equal(res.saved.length, 0);
  assert.equal(res.failed.length, 6);
  assert.equal(res.lastPath, null);

  const fb = formatBatchDownloadFeedback(res);
  assert.equal(fb.message, 'Could not save 6 files (doc-1.txt, doc-2.txt, doc-3.txt, +3 more)');
  assert.equal(fb.primaryAction, 'retry');
  assert.equal(fb.secondaryAction, null);
  assert.equal(fb.revealPath, null);
  assert.equal(fb.retryFiles.length, 6);
  assert.equal(fb.wrap, true);
});

test('downloadAttachments on desktop separates non-retryable 404s from retryable errors', async t => {
  const files = [
    makeAtt('1', 'kept.txt'),
    makeAtt('2', 'gone.txt'),
    makeAtt('3', 'flaky.txt')
  ];
  setupDesktop(t, async (_cmd, args) => {
    if (args.att.filename === 'gone.txt') throw 'Could not download the file (HTTP 404 Not Found).';
    if (args.att.filename === 'flaky.txt') throw 'Could not reach the hub: connection reset';
    return `/Users/tester/Downloads/${args.att.filename}`;
  });

  const res = await native.downloadAttachments(files);
  assert.equal(res.saved.length, 1);
  assert.equal(res.failed.length, 2);
  assert.equal(res.failed[0].notFound, true);
  assert.equal(res.failed[0].retryable, false);
  assert.equal(res.failed[1].notFound, false);
  assert.equal(res.failed[1].retryable, true);

  const fb = formatBatchDownloadFeedback(res);
  assert.equal(fb.message, 'Saved 1 file · 2 failed (gone.txt, flaky.txt · 1 unavailable)');
  assert.equal(fb.primaryAction, 'retry');
  assert.equal(fb.secondaryAction, 'reveal');
  assert.deepEqual(fb.retryFiles.map(f => f.filename), ['flaky.txt']);
});

test('downloadAttachments in browser probes via HEAD without triggering broken downloads for 404/503', async t => {
  const files = Array.from({ length: 8 }, (_, i) => makeAtt(String(i + 1), `item-${i + 1}.txt`));
  const methods = [];
  const { clicks } = setupBrowser(t, async (url, init) => {
    methods.push({ url, method: init?.method });
    if (/\/attachments\/[2468]\/content/.test(url)) return new Response(null, { status: 404 });
    return new Response(null, { status: 200 });
  });

  const res = await native.downloadAttachments(files, { delayMs: 0 });
  assert.equal(res.mode, 'browser');
  assert.equal(res.total, 8);
  assert.equal(res.dispatched.length, 4);
  assert.equal(res.count, 4);
  assert.equal(res.failed.length, 4);
  assert.equal(clicks.length, 4);
  assert.deepEqual(clicks.map(c => c.download), ['item-1.txt', 'item-3.txt', 'item-5.txt', 'item-7.txt']);
  assert.ok(methods.every(m => m.method === 'HEAD'));
  assert.ok(res.failed.every(f => f.notFound && !f.retryable && f.status === 404));

  const fb = formatBatchDownloadFeedback(res);
  assert.equal(
    fb.message,
    'Started downloading 4 files · 4 unavailable (item-2.txt, item-4.txt, item-6.txt, item-8.txt)'
  );
  assert.equal(fb.primaryAction, null);
  assert.deepEqual(fb.retryFiles, []);
});

test('downloadAttachments in browser handles 503 retryable failure, 405 HEAD fallback via 1-byte Range, and blob URLs', async t => {
  const files = [
    makeAtt('1', 'video.mp4'),
    makeAtt('2', 'flaky.txt'),
    makeAtt('3', 'generated.png', { content_url: 'blob:https://hub.test/1234' })
  ];
  let rangeCancelled = false;
  const { clicks } = setupBrowser(t, async (url, init) => {
    if (url.includes('/attachments/1/content')) {
      if (init?.method === 'HEAD') return new Response(null, { status: 405 });
      assert.equal(init?.method, 'GET');
      assert.equal(init?.headers?.Range, 'bytes=0-0');
      return {
        ok: true,
        status: 206,
        body: { cancel: async () => { rangeCancelled = true; } }
      };
    }
    if (url.includes('/attachments/2/content')) return new Response(null, { status: 503 });
    throw new Error('blob URL should not be probed over fetch');
  });

  const res = await native.downloadAttachments(files, { delayMs: 0 });
  assert.equal(rangeCancelled, true);
  assert.deepEqual(clicks.map(c => c.download), ['video.mp4', 'generated.png']);
  assert.equal(res.dispatched.length, 2);
  assert.equal(res.failed.length, 1);
  assert.equal(res.failed[0].attachment.filename, 'flaky.txt');
  assert.equal(res.failed[0].status, 503);
  assert.equal(res.failed[0].retryable, true);
  assert.equal(res.failed[0].notFound, false);

  const fb = formatBatchDownloadFeedback(res);
  assert.equal(fb.message, 'Started downloading 2 files · 1 failed (flaky.txt)');
  assert.equal(fb.primaryAction, 'retry');
  assert.deepEqual(fb.retryFiles.map(f => f.filename), ['flaky.txt']);
});

test('formatBatchDownloadFeedback handles empty, all-removed, all-offline, and mixed >4 filename ordering', () => {
  assert.equal(formatBatchDownloadFeedback({
    mode: 'desktop', total: 0, saved: [], dispatched: [], failed: [], count: 0, lastPath: null
  }), null);

  const removedOnly = formatBatchDownloadFeedback({
    mode: 'browser',
    total: 1,
    saved: [],
    dispatched: [],
    failed: [classifyDownloadFailure(makeAtt('1', 'gone.pdf'), Object.assign(new Error('not found'), { status: 404 }))],
    count: 0,
    lastPath: null
  });
  assert.equal(removedOnly.message, 'gone.pdf was removed or is unavailable');
  assert.equal(removedOnly.primaryAction, null);

  const offlineOnly = formatBatchDownloadFeedback({
    mode: 'desktop',
    total: 2,
    saved: [],
    dispatched: [],
    failed: [
      classifyDownloadFailure(makeAtt('1', 'a.wav', { source_offline: true }), null),
      classifyDownloadFailure(makeAtt('2', 'b.wav', { source_offline: true }), null)
    ],
    count: 0,
    lastPath: null
  });
  assert.equal(offlineOnly.message, '2 files are offline (a.wav, b.wav)');
  assert.equal(offlineOnly.primaryAction, 'retry');
  assert.equal(offlineOnly.retryFiles.length, 2);

  const mixed = [
    classifyDownloadFailure(makeAtt('1', 'r1.txt'), { status: 404 }),
    classifyDownloadFailure(makeAtt('2', 'r2.txt'), { status: 404 }),
    classifyDownloadFailure(makeAtt('3', 'r3.txt'), { status: 404 }),
    classifyDownloadFailure(makeAtt('4', 'r4.txt'), { status: 404 }),
    classifyDownloadFailure(makeAtt('5', 'retry-me.txt'), { status: 503 })
  ];
  assert.equal(formatFailedFilenames(mixed), 'retry-me.txt, r1.txt, r2.txt, +2 more');
});
