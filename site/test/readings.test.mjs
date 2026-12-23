import assert from 'node:assert/strict';
import test from 'node:test';
import worker from '../scripts/media.mjs';

function request(id, method = 'GET') {
  return worker.fetch(new Request('https://wzyrm.com/readings/' + id, {
    method,
    headers: { Cookie: 'test=1', Authorization: 'Bearer test', Range: 'bytes=0-5' }
  }));
}

test('only the five demo readings can trigger a fixed upstream GET', async t => {
  const fetch = t.mock.method(globalThis, 'fetch', async () => new Response('unreachable'));
  for (const id of ['', 'constructor', 'kache/subpath', 'https://example.com', 'flip%2F']) {
    assert.equal((await request(id)).status, 404);
  }
  const post = await request('flip', 'POST');
  assert.equal(post.status, 405);
  assert.equal(post.headers.get('Allow'), 'GET');
  assert.equal(fetch.mock.callCount(), 0);
});

test('reader sources stay inert and do not inherit request or upstream headers', async t => {
  let text;
  const fetch = t.mock.method(globalThis, 'fetch', async () => new Response(text, {
    headers: { 'Content-Type': 'text/html', 'Set-Cookie': 'id=test' }
  }));
  for (const [id, url] of [
    ['geohot', 'https://geohot.github.io/blog/jekyll/update/2026/12/20/its-already-too-late.html'],
    ['deepseek', 'https://huggingface.co/magnitudedev/DeepSeek-V4.1-Flash-1214-GGUF'],
    ['kache', 'https://api.fxtwitter.com/yacineMTB/status/2135681414938956175'],
    ['flip', 'https://api.fxtwitter.com/flipdotmoney/status/2135381031398383658'],
    ['zoomer', 'https://api.fxtwitter.com/zoomerfied/status/2132854258035032411']
  ]) {
    text = url.includes('fxtwitter') ? '{"tweet":{"text":"hello!"}}' : '<p>é</p><script>1</script>';
    const response = await request(id + '?url=https://example.com');
    const [upstream, options] = fetch.mock.calls.at(-1).arguments;
    assert.equal(upstream, url);
    assert.equal(options.redirect, 'manual');
    assert.deepEqual(options.headers, { 'User-Agent': 'wzyrm preview (https://wzyrm.com/)' });
    assert.ok(options.signal instanceof AbortSignal);
    assert.equal(response.status, 200);
    assert.equal(response.headers.get('Content-Type'), 'text/plain; charset=utf-8');
    assert.equal(response.headers.get('X-Content-Type-Options'), 'nosniff');
    assert.equal(response.headers.has('Set-Cookie'), false);
    assert.equal(await response.text(), text);
  }
});

test('failed, empty and oversized readings are never cached or served partially', async t => {
  const fetch = t.mock.method(globalThis, 'fetch');
  for (const upstream of [
    Response.redirect('https://example.com/', 302),
    new Response('access denied', { status: 403 }),
    new Response(''),
    new Response('large', { headers: { 'Content-Length': '50000000' } }),
    new Response(new Uint8Array(2 * 1024 * 1024 + 1))
  ]) {
    fetch.mock.mockImplementationOnce(async () => upstream);
    const response = await request('deepseek');
    assert.equal(response.status, 502);
    assert.equal(response.headers.get('Cache-Control'), 'no-store');
    assert.equal(await response.text(), '');
  }
  fetch.mock.mockImplementationOnce(async () => { throw new DOMException('Time limit', 'TimeoutError'); });
  assert.equal((await request('geohot')).status, 504);
});
