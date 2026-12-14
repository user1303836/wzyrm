import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { test } from 'node:test';
import { runInNewContext } from 'node:vm';

const read = (path) => readFileSync(new URL(path, import.meta.url), 'utf8');
const { icons } = JSON.parse(read('../public/manifest.webmanifest'));

test('install icons use the canonical SVG, PNG fallbacks and a separate maskable image', () => {
  assert.equal(read('../public/icon.svg'), read('../../docs/assets/logo.svg'));
  assert.ok(icons.some((icon) => icon.src === '/icon.svg' && icon.type === 'image/svg+xml'));
  for (const size of [192, 512]) {
    assert.ok(icons.some((icon) => icon.src === `/icon-${size}.png` && icon.type === 'image/png' &&
      icon.sizes === `${size}x${size}` && icon.purpose === 'any'));
  }
  assert.ok(icons.some((icon) => icon.src === '/icon-maskable-512.png' && icon.purpose === 'maskable'));
});

test('the offline shell returns each cached icon and manifest at its own URL', async () => {
  const origin = 'https://hub.test';
  const handlers = {};
  const cached = new Set();
  runInNewContext(read('../public/sw.js'), {
    URL,
    self: {
      location: { origin },
      addEventListener: (type, handler) => { handlers[type] = handler; },
      skipWaiting() {}
    },
    caches: {
      open: async () => ({ addAll: (paths) => paths.forEach((path) => cached.add(path)) }),
      match: async (path) => cached.has(path) ? path : undefined
    },
    fetch: async () => { throw new Error('offline'); }
  });
  await new Promise((resolve) => handlers.install({ waitUntil: resolve }));
  const paths = ['/manifest.webmanifest', '/favicon.ico', '/favicon-32.png', '/apple-touch-icon.png', ...icons.map((icon) => icon.src)];
  for (const path of paths) {
    const request = new Request(origin + path);
    const result = await new Promise((resolve) => handlers.fetch({ request, respondWith: resolve }));
    assert.equal(result, path);
  }
});
