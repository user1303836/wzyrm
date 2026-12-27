import assert from 'node:assert/strict';
import { test } from 'node:test';
import { clientId, fetchChannelFolder, HttpError, importChannelFolder, setChannelFolder } from '../src/lib/api.ts';
import { folderError, folderImportSummary } from '../src/lib/channelFolder.ts';

test('folder actions keep paths in the request body, use channel IDs, and distinguish unlink from an empty edit', async t => {
  const calls = [];
  t.mock.method(globalThis, 'fetch', async (url, options) => {
    calls.push({ url, ...options });
    return Response.json({ local_folder: '', online: false });
  });
  const { signal } = new AbortController();
  const path = '/Volumes/Drive A/Mix #1';
  await fetchChannelFolder('mix/2', signal);
  await setChannelFolder('mix/2', path, signal);
  await importChannelFolder('mix/2', signal);
  await setChannelFolder('mix/2', '', signal);
  await setChannelFolder('mix/2', null, signal);
  const endpoint = '/api/v1/channels/mix%2F2/local-folder';
  assert.deepEqual(calls.map(c => [c.method ?? 'GET', c.url]), [
    ['GET', endpoint], ['PUT', endpoint], ['POST', endpoint + '/import'], ['PUT', endpoint], ['DELETE', endpoint]
  ]);
  assert.equal(calls[0].cache, 'no-store');
  assert.deepEqual(JSON.parse(calls[1].body), { path });
  assert.deepEqual(JSON.parse(calls[3].body), { path: '' });
  assert.equal(calls[4].body, undefined);
  for (const call of calls) assert.equal(call.signal, signal);
  for (const call of calls.slice(1)) assert.equal(call.headers['X-Wzyrm-Client'], clientId);
});

test('folder import results distinguish ignored entries, partial scans, and unreadable files', () => {
  assert.equal(folderImportSummary({ imported: 1, skipped: 0, errors: 0 }), 'Imported 1 file.');
  assert.equal(folderImportSummary({ imported: 0, skipped: 3, errors: 0 }), 'Imported 0 files. Skipped 3.');
  assert.equal(folderImportSummary({ imported: 200, skipped: 2, errors: 1, more: true }),
    'Imported 200 files. Skipped 2. Couldn’t read 1 file. Run import again to continue.');
});

test('folder errors give owner and offline guidance without rendering unexpected exceptions', async t => {
  const error = 'Reconnect the drive on the hub.';
  t.mock.method(globalThis, 'fetch', async () => Response.json({ error }, { status: 503 }));
  await assert.rejects(importChannelFolder('offline'), err => folderError(err) === error);
  assert.match(folderError(new HttpError(403, 'forbidden')), /owner access/);
  assert.match(folderError(new HttpError(404, 'not found')), /support local folders/);
  assert.doesNotMatch(folderError(new Error('open /private/path')), /private/);
  assert.doesNotMatch(folderError(new HttpError(500, 'open /private/path')), /private/);
});
