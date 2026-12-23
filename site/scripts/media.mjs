import { reading } from './readings.mjs';

// Workers Static Assets may return a complete file for a media player's Range request.
export function byteRange(value, size) {
  const match = /^bytes=(\d*)-(\d*)$/i.exec(value ?? '');
  if (!match || (!match[1] && !match[2])) return null;
  const start = match[1] ? Number(match[1]) : Math.max(0, size - Number(match[2]));
  const end = match[1] && match[2] ? Math.min(size - 1, Number(match[2])) : size - 1;
  return { start, end };
}

function slice(body, start, end) {
  const { readable, writable } = new FixedLengthStream(end - start + 1);
  let offset = 0;
  body.pipeThrough(new TransformStream({
    transform(chunk, controller) {
      const from = Math.max(0, start - offset);
      const to = Math.min(chunk.length, end + 1 - offset);
      if (from < to) controller.enqueue(chunk.subarray(from, to));
      offset += chunk.length;
      if (offset > end) controller.terminate();
    }
  })).pipeTo(writable).catch(() => {}); // Browsers cancel the previous stream while scrubbing.
  return readable;
}

export default {
  async fetch(request, env) {
    const path = new URL(request.url).pathname;
    if (path.startsWith('/readings/')) return reading(path, request.method);
    const asset = await env.ASSETS.fetch(request);
    if (asset.status !== 200 || !/\.(mp3|mp4)$/.test(path)) return asset;
    const size = Number(asset.headers.get('Content-Length') ?? asset.headers.get('X-Asset-Size'));
    if (!size) return asset;

    const headers = new Headers(asset.headers);
    headers.delete('X-Asset-Size');
    headers.set('Accept-Ranges', 'bytes');
    headers.set('Content-Length', size);
    const validator = request.headers.get('If-Range');
    const range = request.method === 'GET' && (!validator || validator === headers.get('ETag'))
      && byteRange(request.headers.get('Range'), size);
    if (!range) return new Response(asset.body, { headers });

    const { start, end } = range;
    if (start > end) {
      await asset.body.cancel();
      return new Response(null, { status: 416, headers: { 'Content-Range': 'bytes */' + size } });
    }
    headers.set('Content-Range', `bytes ${start}-${end}/${size}`);
    headers.set('Content-Length', end - start + 1);
    const body = start === 0 && end === size - 1 ? asset.body : slice(asset.body, start, end);
    return new Response(body, { status: 206, headers });
  }
};
