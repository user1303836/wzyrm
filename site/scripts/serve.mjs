import { execFileSync } from 'node:child_process';
import { createReadStream, existsSync, statSync } from 'node:fs';
import { createServer } from 'node:http';
import { extname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { parseArgs } from 'node:util';
import { byteRange } from './media.mjs';
import { reading } from './readings.mjs';

const dir = fileURLToPath(new URL('../dist/', import.meta.url));
const build = () => execFileSync(process.execPath, [fileURLToPath(new URL('build.mjs', import.meta.url))]);

const types = {
  '.html': 'text/html; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.mjs': 'text/javascript; charset=utf-8',
  '.txt': 'text/plain; charset=utf-8',
  '.sh': 'text/plain; charset=utf-8',
  '.xml': 'application/xml; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.jpg': 'image/jpeg',
  '.jpeg': 'image/jpeg',
  '.webp': 'image/webp',
  '.mp3': 'audio/mpeg',
  '.mp4': 'video/mp4',
  '.wav': 'audio/wav'
};

export function preview({ dev = false } = {}) {
  if (!existsSync(join(dir, 'index.html')) || dev) build();
  return createServer(async (req, res) => {
    let path;
    try {
      path = new URL(req.url, 'http://localhost').pathname;
      if (path.startsWith('/readings/')) {
        const result = await reading(path, req.method);
        const bytes = await result.arrayBuffer();
        return res.writeHead(result.status, Object.fromEntries(result.headers)).end(new Uint8Array(bytes));
      }
      if (!['GET', 'HEAD'].includes(req.method)) return res.writeHead(405).end();
      path = decodeURIComponent(path);
    } catch {
      return res.writeHead(400).end();
    }
    if (path === '/') path = '/index.html';
    if (path === '/docs' || path === '/docs/') path = '/docs/index.html';
    if (!/^\/(?:(?:assets|media|vendor|shared|shared\/samples|docs)\/)?[\w -][\w .-]*$/.test(path)) {
      return res.writeHead(404).end();
    }

    try {
      if (dev && path.endsWith('.html')) build();
      const file = join(dir, path);
      const type = types[extname(path)];
      const stat = statSync(file, { throwIfNoEntry: false });
      if (!type || !stat?.isFile()) return res.writeHead(404).end();
      const range = req.method === 'GET' ? byteRange(req.headers.range, stat.size) : null;
      const { start, end } = range ?? { start: 0, end: stat.size - 1 };
      if (range && start > end) return res.writeHead(416, { 'Content-Range': 'bytes */' + stat.size }).end();
      res.writeHead(range ? 206 : 200, {
        'Content-Type': type,
        'Content-Length': end - start + 1,
        'Accept-Ranges': 'bytes',
        ...(range && { 'Content-Range': `bytes ${start}-${end}/${stat.size}` }),
        'Cache-Control': 'no-cache',
        'X-Content-Type-Options': 'nosniff'
      });
      if (req.method === 'HEAD' || !stat.size) return res.end();
      const stream = createReadStream(file, { start, end });
      res.on('close', () => stream.destroy());
      stream.on('error', () => res.destroy()).pipe(res);
    } catch (error) {
      console.error(error.message);
      res.writeHead(500).end('Build failed. Check the terminal for details.');
    }
  });
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const { values } = parseArgs({ options: { dev: { type: 'boolean' }, port: { type: 'string' } } });
  const server = preview(values);
  server.listen(Number(values.port ?? process.env.PORT ?? 4173), '127.0.0.1', () => {
    console.log(`wzyrm.com at http://127.0.0.1:${server.address().port}/`);
  });
}
