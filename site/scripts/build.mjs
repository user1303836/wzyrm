import { cpSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { join } from 'node:path';
import { docs } from '../pages/docs.mjs';
import { origin } from '../pages/layout.mjs';

const dir = fileURLToPath(new URL('../dist', import.meta.url));
const homeHTML = readFileSync(new URL('../pages/home.html', import.meta.url), 'utf8');

const pages = new Map([
  ['/', homeHTML],
  ['/docs', docs()]
]);

rmSync(dir, { recursive: true, force: true });
cpSync(new URL('../public/', import.meta.url), dir, {
  recursive: true,
  filter: path => !path.endsWith('.DS_Store')
});

for (const [route, html] of pages) {
  mkdirSync(join(dir, route), { recursive: true });
  writeFileSync(join(dir, route, 'index.html'), html);
}

writeFileSync(join(dir, 'robots.txt'), `User-agent: *\nAllow: /\nSitemap: ${origin}/sitemap.xml\n`);
writeFileSync(join(dir, 'sitemap.xml'), `<?xml version="1.0" encoding="UTF-8"?>
<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">
  <url><loc>${origin}/</loc></url>
  <url><loc>${origin}/docs/</loc></url>
</urlset>
`);

console.log('Built dist/index.html and dist/docs/index.html');
