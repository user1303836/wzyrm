import { test } from 'node:test';
import assert from 'node:assert/strict';
import { DEFAULT_CHANNEL, fetchChannels } from '../lib/api.js';
import { retryClip, saveClip, unsentClips } from '../lib/recovery.js';

test('hub timeouts include the body after a successful response header', async t => {
  t.mock.timers.enable({ apis: ['setTimeout'] });
  const reading = Promise.withResolvers();
  const body = Promise.withResolvers();
  t.mock.method(globalThis, 'fetch', async (_url, { signal }) => ({
    ok: true,
    async json() {
      reading.resolve();
      signal.addEventListener('abort', () => body.reject(signal.reason), { once: true });
      return body.promise;
    }
  }));
  const request = fetchChannels({ hubUrl: 'https://stalled.test' }, 25);
  await reading.promise;
  t.mock.timers.tick(26);
  body.resolve([]);
  await assert.rejects(request, /timed out/);
});

test('automatic clips use a permanent channel and keep its identity across retries', async t => {
  const config = { hubUrl: 'https://renamed.test' };
  const channels = [
    { id: 'temp', slug: 'daily', default_ttl_sec: 3600 },
    { id: 'pad', slug: 'scratch', kind: 'scratchpad' },
    { id: 'permanent', slug: 'studio', kind: 'stream' }
  ];
  const posts = [];
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    if (url.endsWith('/channels')) return Response.json(channels);
    posts.push([url, JSON.parse(init.body).capture_id]);
    if (posts.length === 1) throw new TypeError('disconnected');
    return Response.json({ id: 'saved' });
  });
  await assert.rejects(saveClip(config, null, { body: 'from context menu' }));
  const [clip] = await unsentClips(config);
  assert.equal(clip.channel, 'studio');
  channels.unshift({ id: 'other', slug: 'general' });
  await retryClip(config, clip);
  assert.deepEqual(posts, Array(2).fill(['https://renamed.test/api/v1/channels/permanent/items', clip.captureId]));
});

test('an automatic clip waits for a permanent channel and still works with a write-only token', async t => {
  const config = { hubUrl: 'https://temporary.test' };
  let writeOnly = false;
  const posts = [];
  t.mock.method(globalThis, 'fetch', async url => {
    if (url.endsWith('/channels')) {
      if (writeOnly) return new Response(null, { status: 403 });
      return Response.json([{ slug: '_' }, { slug: 'general', default_ttl_sec: 60 }]);
    }
    posts.push(url);
    return Response.json({ id: 'saved' });
  });
  await assert.rejects(saveClip(config, null, { body: 'save permanently' }), /permanent channel/);
  assert.deepEqual(posts, []);
  writeOnly = true;
  await retryClip(config, (await unsentClips(config))[0]);
  assert.deepEqual(posts, ['https://temporary.test/api/v1/channels/general/items']);
});

test('failed menu clips retain the exact note and files per hub and retry once with the original ID', async t => {
  assert.equal(DEFAULT_CHANNEL, 'general');
  const config = { hubUrl: 'https://clips.test', apiToken: 'secret' };
  const other = { hubUrl: 'https://other.test' };
  const calls = [];
  t.mock.method(globalThis, 'fetch', async (url, init) => {
    calls.push([url, init.body]);
    if (calls.length === 1) throw new TypeError('offline');
    return Response.json({ id: 'ok' });
  });
  const payload = { body: 'Keep this selection', files: [{ filename: 'single.png', blob: new Blob(['bytes']) }] };
  await assert.rejects(saveClip(config, DEFAULT_CHANNEL, payload));
  assert.deepEqual(await unsentClips(other), []);
  const [clip] = await unsentClips(config);
  assert.equal(clip.apiToken, undefined);
  assert.equal(clip.body, payload.body);
  await assert.rejects(retryClip(other, clip));
  assert.equal((await retryClip(config, clip)).id, 'ok');
  assert.equal(calls.length, 2);
  for (const [url, form] of calls) {
    assert.equal(url, 'https://clips.test/api/v1/channels/general/items');
    assert.equal(form.get('capture_id'), clip.captureId);
    assert.equal(form.get('files').name, 'single.png');
    assert.equal(await form.get('files').text(), 'bytes');
  }
  assert.deepEqual(await unsentClips(config), []);
});
