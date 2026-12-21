import { deepStrictEqual } from 'node:assert';
import { appendFileSync, cpSync, mkdirSync, readdirSync, readFileSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { join } from 'node:path';
import { docs } from '../pages/docs.mjs';
import { home } from './home.mjs';
import { origin } from '../pages/layout.mjs';
import { fallback } from '../public/assets/releases.js';

const installer = readFileSync(new URL('../../install.sh', import.meta.url), 'utf8');
deepStrictEqual(installer.match(/^(?:release|arm_sha|intel_sha)=.*$/gm), [
  'release=' + fallback.tag.slice(1),
  'arm_sha=' + fallback.assets.silicon.sha256,
  'intel_sha=' + fallback.assets.intel.sha256
], 'Sync the version and both DMG digests in install.sh with the published release catalog.');

const dir = fileURLToPath(new URL('../dist', import.meta.url));
rmSync(dir, { recursive: true, force: true });
cpSync(new URL('../public/', import.meta.url), dir, {
  recursive: true,
  filter: path => !path.endsWith('.DS_Store')
});
writeFileSync(join(dir, 'install.sh'), installer, { flag: 'wx' });

const pages = new Map([
  ['/', home(dir)],
  ['/docs', docs()]
]);

// The Workers asset binding omits Content-Length before the response reaches the edge.
for (const file of readdirSync(join(dir, 'media'))) {
  if (!/\.(mp3|mp4)$/.test(file)) continue;
  const { size } = statSync(join(dir, 'media', file));
  appendFileSync(join(dir, '_headers'), `\n/media/${file}\n  X-Asset-Size: ${size}\n`);
}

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
