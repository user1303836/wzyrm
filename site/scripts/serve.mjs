import { execFileSync } from 'node:child_process';
import { createReadStream, existsSync, statSync } from 'node:fs';
import { createServer } from 'node:http';
import { extname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { parseArgs } from 'node:util';

const dir = fileURLToPath(new URL('../dist/', import.meta.url));
const build = () => execFileSync(process.execPath, [fileURLToPath(new URL('build.mjs', import.meta.url))]);

const types = {
  '.html': 'text/html; charset=utf-8',
  '.css': 'text/css; charset=utf-8',
  '.js': 'text/javascript; charset=utf-8',
  '.mjs': 'text/javascript; charset=utf-8',
  '.txt': 'text/plain; charset=utf-8',
  '.xml': 'application/xml; charset=utf-8',
  '.svg': 'image/svg+xml',
  '.png': 'image/png',
  '.jpg': 'image/jpeg',
  '.jpeg': 'image/jpeg',
  '.webp': 'image/webp',
  '.wav': 'audio/wav'
};

export function preview({ dev = false } = {}) {
  if (!existsSync(join(dir, 'index.html')) || dev) build();
  return createServer((req, res) => {
    if (!['GET', 'HEAD'].includes(req.method)) return res.writeHead(405).end();
    let path;
    try {
      path = decodeURIComponent(new URL(req.url, 'http://localhost').pathname);
    } catch {
      return res.writeHead(400).end();
    }
    if (path === '/') path = '/index.html';
    if (path === '/docs' || path === '/docs/') path = '/docs/index.html';
    if (!/^\/(?:(?:assets|vendor|shared|shared\/samples|docs)\/)?[\w -][\w .-]*$/.test(path)) {
      return res.writeHead(404).end();
    }

    try {
      if (dev && path.endsWith('.html')) build();
      const file = join(dir, path);
      const type = types[extname(path)];
      const stat = statSync(file, { throwIfNoEntry: false });
      if (!type || !stat?.isFile()) return res.writeHead(404).end();
      res.writeHead(200, {
        'Content-Type': type,
        'Content-Length': stat.size,
        'Cache-Control': 'no-cache',
        'X-Content-Type-Options': 'nosniff'
      });
      if (req.method === 'HEAD') return res.end();
      createReadStream(file).on('error', () => res.destroy()).pipe(res);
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
