const sources = new Map([
  ['/readings/geohot', 'https://geohot.github.io/blog/jekyll/update/2026/12/20/its-already-too-late.html'],
  ['/readings/deepseek', 'https://huggingface.co/magnitudedev/DeepSeek-V4.1-Flash-1214-GGUF'],
  ['/readings/kache', 'https://api.fxtwitter.com/yacineMTB/status/2135681414938956175'],
  ['/readings/flip', 'https://api.fxtwitter.com/flipdotmoney/status/2135381031398383658'],
  ['/readings/zoomer', 'https://api.fxtwitter.com/zoomerfied/status/2132854258035032411']
]);
const maxBytes = 2 * 1024 * 1024;

function reply(status, body = null) {
  return new Response(body, {
    status,
    headers: {
      'Content-Type': 'text/plain; charset=utf-8',
      'X-Content-Type-Options': 'nosniff',
      'Content-Security-Policy': "default-src 'none'; frame-ancestors 'none'; sandbox",
      'Cache-Control': status === 200 ? 'public, max-age=600' : 'no-store',
      ...(status === 405 && { Allow: 'GET' })
    }
  });
}

export async function reading(path, method) {
  const source = sources.get(path);
  if (!source) return reply(404);
  if (method !== 'GET') return reply(405);
  try {
    const upstream = await fetch(source, {
      headers: { 'User-Agent': 'wzyrm preview (https://wzyrm.com/)' },
      redirect: 'manual',
      signal: AbortSignal.timeout(8000),
      cf: { cacheEverything: true, cacheTtlByStatus: { '200': 3600, '201-599': -1 } }
    });
    if (upstream.status !== 200 || !upstream.body || Number(upstream.headers.get('Content-Length')) > maxBytes) {
      await upstream.body?.cancel();
      return reply(502);
    }
    const chunks = [];
    let size = 0;
    for await (const chunk of upstream.body) {
      size += chunk.byteLength;
      if (size > maxBytes) return reply(502);
      chunks.push(chunk);
    }
    return size ? reply(200, new Blob(chunks)) : reply(502);
  } catch (error) {
    return reply(error.name === 'TimeoutError' ? 504 : 502);
  }
}
