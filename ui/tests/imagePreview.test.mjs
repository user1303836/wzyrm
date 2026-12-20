import assert from 'node:assert/strict';
import { test } from 'node:test';
import {
  gridPreviewSource, isSvgImage, thumbnailSource, initialTier, needsOriginal, imageSize, requestImage
} from '../src/lib/imagePreview.ts';

const proof = {
  kind: 'image', width: 6752, height: 2880, size_bytes: 28_500_000,
  thumb_url: '/thumb', preview_url: '/preview', content_url: '/content'
};

test('SVG mats cover diagrams with MIME parameters and older filename-only uploads', () => {
  assert.ok(isSvgImage({ ...proof, filename: 'proof', mime_type: 'image/svg+xml; charset=utf-8' }));
  assert.ok(isSvgImage({ ...proof, filename: 'ink.SVG' }));
  assert.ok(!isSvgImage({ ...proof, filename: 'ink.svg.png', mime_type: 'image/png' }));
  assert.ok(!isSvgImage({ kind: 'file', filename: 'ink.svg' }));
  assert.ok(!isSvgImage(undefined));
});

test('grid resolves real pixel demand for cropped and justified panoramas without fetching big originals', () => {
  const panorama = { ...proof, width: 2400, height: 600 };
  assert.equal(gridPreviewSource(panorama, 370, 370, 2), '/preview');
  assert.equal(gridPreviewSource(panorama, 1118, 279, 2), '/preview');
  assert.equal(gridPreviewSource(panorama, 370, 370, 2, true), '');
  assert.equal(gridPreviewSource(panorama, 200, 50, 2), '');
  assert.equal(gridPreviewSource({ ...panorama, source_offline: true }, 370, 370, 2), '');
  const legacy = { ...panorama, preview_url: undefined };
  assert.equal(gridPreviewSource(legacy, 370, 370, 2), '');
  assert.equal(gridPreviewSource({ ...legacy, size_bytes: 10000 }, 370, 370, 2), '/content');
  assert.equal(gridPreviewSource({ ...legacy, width: 600, height: 2400, size_bytes: 10000 }, 370, 370, 2), '/content');
});

test('a display tier is opt-in per file and large cards never request an original', () => {
  assert.equal(initialTier(proof), 'display');
  assert.equal(thumbnailSource(proof), '/thumb');
  const legacy = { ...proof, preview_url: undefined, thumb_url: undefined };
  assert.equal(initialTier(legacy), 'original');
  assert.equal(thumbnailSource(legacy), '');
  assert.equal(thumbnailSource({ ...legacy, size_bytes: 1000 }), '');
  assert.equal(thumbnailSource({ ...legacy, width: 200, height: 100 }), '');
  const small = { ...legacy, size_bytes: 1000, width: 160, height: 100 };
  assert.equal(thumbnailSource(small), '/content');
  assert.equal(thumbnailSource({ ...small, source_offline: true }), '');
  assert.equal(thumbnailSource({ ...legacy, content_url: 'blob:staged' }), 'blob:staged');
});

test('fit keeps the original coordinate space and precision tools require a decoded original', () => {
  const size = imageSize(proof, 'display', 2400, 1024);
  assert.deepEqual(size, { width: 6752, height: 2880 });
  assert.deepEqual(imageSize(proof, 'thumb', 800, 341), size);
  assert.deepEqual(imageSize(proof, 'display', 1024, 2400), { width: 2880, height: 6752 });
  assert.deepEqual(imageSize(proof, 'original', 4000, 3000), { width: 4000, height: 3000 });
  assert.ok(!needsOriginal('display', size, 2400, null, false));
  assert.ok(!needsOriginal('display', size, 2400, .3, false));
  assert.ok(needsOriginal('display', size, 2400, .5, false));
  assert.ok(needsOriginal('display', size, 2400, 1, false));
  assert.ok(needsOriginal('thumb', size, 800, null, true));
  assert.ok(needsOriginal('display', size, 2400, null, true));
  assert.ok(!needsOriginal('original', size, 6752, 2, true));
});

test('stepping away aborts even a late, successful body without painting or reporting an error', async t => {
  const result = Promise.withResolvers();
  const events = [];
  let signal;
  t.mock.method(globalThis, 'fetch', async (_url, options) => {
    signal = options.signal;
    return { ok: true, headers: new Headers(), blob: () => result.promise };
  });
  const cancel = requestImage('/test', 'display', () => events.push('loaded'), () => events.push('failed'));
  await Promise.resolve();
  cancel();
  assert.ok(signal.aborted);
  result.resolve(new Blob(['late']));
  await new Promise(setImmediate);
  assert.deepEqual(events, []);
});

test('network failures, timeout and a missing disk are distinct and do not automatically repeat the request', async t => {
  const get = t.mock.method(globalThis, 'fetch', async () => Response.json({ error: 'storage_offline' }, { status: 503 }));
  const failure = () => new Promise(resolve => requestImage('/test', 'original', assert.fail, resolve));
  assert.equal(await failure(), 'storage_offline');
  get.mock.mockImplementation(async () => { throw new TypeError('interrupted'); });
  assert.equal(await failure(), 'network');
  t.mock.timers.enable({ apis: ['setTimeout'] });
  get.mock.mockImplementation(async (_url, { signal }) => new Promise((_, reject) =>
    signal.addEventListener('abort', () => reject(signal.reason))));
  const timed = failure();
  t.mock.timers.tick(600000);
  assert.equal(await timed, 'timeout');
  assert.equal(get.mock.callCount(), 3);
});
