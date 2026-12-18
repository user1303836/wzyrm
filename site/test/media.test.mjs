import assert from 'node:assert/strict';
import test from 'node:test';
import worker from '../scripts/media.mjs';

function request(range, { path = 'sample.mp4', method, validator } = {}) {
  const headers = new Headers();
  if (range) headers.set('Range', range);
  if (validator) headers.set('If-Range', validator);
  const req = new Request('https://wzyrm.com/media/' + path, { method, headers });
  const bytes = new TextEncoder().encode('0123456789');
  const body = method === 'HEAD' ? null : new ReadableStream({
    start(controller) {
      for (let i = 0; i < bytes.length; i += 3) controller.enqueue(bytes.subarray(i, i + 3));
      controller.close();
    }
  });
  const asset = new Response(body, { headers: { 'X-Asset-Size': '10', ETag: '"original"' } });
  return worker.fetch(req, { ASSETS: { fetch: () => asset } });
}

test('the media Worker returns exactly the bytes requested by the player', async t => {
  globalThis.FixedLengthStream = class extends TransformStream { constructor() { super(); } };
  t.after(() => { delete globalThis.FixedLengthStream; });
  for (const [range, expected] of [
    ['0-', '0123456789'], ['0-1', '01'], ['2-7', '234567'], ['4-4', '4'],
    ['7-', '789'], ['8-32', '89'], ['-2', '89'], ['-32', '0123456789']
  ]) {
    const res = await request('bytes=' + range);
    assert.equal(res.status, 206);
    assert.equal(res.headers.get('Content-Range'), `bytes ${expected[0]}-${expected.at(-1)}/10`);
    assert.equal(Number(res.headers.get('Content-Length')), expected.length);
    assert.equal(await res.text(), expected);
  }
});

test('unsatisfiable ranges return the original size and no data', async () => {
  for (const range of ['bytes=10-', 'bytes=3-1', 'bytes=-0']) {
    const res = await request(range);
    assert.equal(res.status, 416);
    assert.equal(res.headers.get('Content-Range'), 'bytes */10');
    assert.equal(await res.text(), '');
  }
});

test('HEAD, unconditional requests, stale validators and non-media files retain full responses', async () => {
  const head = await request('bytes=1-', { method: 'HEAD', path: 'track.mp3' });
  assert.equal(head.status, 200);
  assert.equal(head.headers.get('Accept-Ranges'), 'bytes');
  assert.equal(head.headers.get('Content-Length'), '10');
  assert.equal(head.body, null);
  for (const res of [
    await request(), await request('bytes=0-1,4-8'), await request('bytes=4-', { validator: '"other"' }),
    await request('bytes=0-1', { path: 'art.png' })
  ]) {
    assert.equal(res.status, 200);
    assert.equal(await res.text(), '0123456789');
  }
});
