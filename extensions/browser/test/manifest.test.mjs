import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import http from 'node:http';
import path from 'node:path';
import vm from 'node:vm';
import { fileURLToPath } from 'node:url';

import {
  DEFAULT_HUB_URL,
  buildPageBody,
  buildTabDumpPayload,
  createMultipartItem,
  createTabDump,
  createTextItem,
  dataUrlToBlob,
  defaultTabDumpTitle,
  detectBrowserName,
  fetchChannels,
  filterDumpableTabs,
  inferImageFilename,
  isDumpableTabUrl,
  isRestrictedTabUrl,
  makeSnapFilename,
  normalizeHubUrl,
  originPatternForUrl,
  scopeDumpableTabs
} from '../lib/api.js';

const __dirname = path.dirname(fileURLToPath(import.meta.url));
const rootDir = path.resolve(__dirname, '..');

let passed = 0;
async function test(name, fn) {
  await fn();
  passed++;
  console.log(`ok - ${name}`);
}

function readPngDimensions(filePath) {
  const buf = fs.readFileSync(filePath);
  const sig = Buffer.from([137, 80, 78, 71, 13, 10, 26, 10]);
  assert.ok(buf.length >= 24 && buf.subarray(0, 8).equals(sig), `${filePath} is not a valid PNG`);
  return {
    width: buf.readUInt32BE(16),
    height: buf.readUInt32BE(20)
  };
}

await test('manifest.json is valid MV3 with required permissions and cross-browser fields', () => {
  const manifestPath = path.join(rootDir, 'manifest.json');
  const manifest = JSON.parse(fs.readFileSync(manifestPath, 'utf8'));

  assert.equal(manifest.manifest_version, 3);
  assert.equal(typeof manifest.name, 'string');
  assert.equal(typeof manifest.version, 'string');

  for (const perm of ['activeTab', 'contextMenus', 'storage', 'scripting', 'tabs']) {
    assert.ok(manifest.permissions.includes(perm), `missing permission: ${perm}`);
  }
  for (const host of ['http://127.0.0.1/*', 'http://localhost/*', 'https://*.ts.net/*', '<all_urls>']) {
    assert.ok(manifest.optional_host_permissions.includes(host), `missing optional host: ${host}`);
  }

  assert.equal(manifest.background.service_worker, 'background.js');
  assert.deepEqual(manifest.background.scripts, ['background.js']);
  assert.equal(manifest.background.type, 'module');
  assert.ok(manifest.browser_specific_settings?.gecko?.id, 'missing Firefox gecko ID');

  assert.ok(fs.existsSync(path.join(rootDir, manifest.action.default_popup)));
  assert.ok(fs.existsSync(path.join(rootDir, manifest.background.service_worker)));
  for (const script of manifest.background.scripts) {
    assert.ok(fs.existsSync(path.join(rootDir, script)), `missing background script: ${script}`);
  }

  for (const iconMap of [manifest.icons, manifest.action.default_icon]) {
    for (const [sizeStr, relPath] of Object.entries(iconMap)) {
      const fullPath = path.join(rootDir, relPath);
      assert.ok(fs.existsSync(fullPath), `missing icon: ${relPath}`);
      const dims = readPngDimensions(fullPath);
      const expected = Number(sizeStr);
      assert.deepEqual(dims, { width: expected, height: expected }, `wrong PNG size for ${relPath}`);
    }
  }
});

await test('popup.html references only existing local assets and has zero emoji chrome', () => {
  const html = fs.readFileSync(path.join(rootDir, 'popup.html'), 'utf8');
  const refs = [
    ...Array.from(html.matchAll(/<(?:script|img)[^>]+src="([^"]+)"/g), (m) => m[1]),
    ...Array.from(html.matchAll(/<link[^>]+href="([^"]+)"/g), (m) => m[1])
  ];
  assert.ok(refs.includes('popup.js'));
  assert.ok(refs.includes('popup.css'));
  assert.ok(refs.includes('icons/icon.svg'));
  assert.deepEqual(fs.readFileSync(path.join(rootDir, 'icons/icon.svg')), fs.readFileSync(path.join(rootDir, '../../docs/assets/logo.svg')));

  for (const ref of refs) {
    assert.ok(fs.existsSync(path.join(rootDir, ref)), `missing asset referenced by popup.html: ${ref}`);
  }

  for (const id of ['tab-tabs', 'panel-tabs', 'tabs-scope-bar', 'btn-scope-current', 'btn-scope-all', 'tabs-keep-pinned', 'tabs-confirm-bar', 'btn-dump-keep', 'btn-dump-close']) {
    assert.ok(html.includes(`id="${id}"`), `popup.html missing Tab Dump element #${id}`);
  }

  const uiFiles = ['popup.html', 'popup.css', 'popup.js', 'content/snap.js'];
  const emojiRegex = /[\u{1F300}-\u{1FAFF}\u{2600}-\u{27BF}]/u;
  for (const rel of uiFiles) {
    const content = fs.readFileSync(path.join(rootDir, rel), 'utf8');
    assert.equal(emojiRegex.test(content), false, `unexpected emoji/symbol chrome in ${rel}`);
  }
});

await test('all JS files pass node --check syntax validation', () => {
  const jsFiles = [
    'background.js',
    'popup.js',
    'lib/api.js',
    'lib/recovery.js',
    'lib/saved.js',
    'content/harvest.js',
    'content/snap.js'
  ];
  for (const rel of jsFiles) {
    const fullPath = path.join(rootDir, rel);
    assert.ok(fs.existsSync(fullPath), `missing script: ${rel}`);
    execFileSync(process.execPath, ['--check', fullPath], { stdio: 'pipe' });
  }
});

await test('lib/api.js helper functions normalize URLs, filenames, and payloads', () => {
  assert.equal(normalizeHubUrl(''), DEFAULT_HUB_URL);
  assert.equal(normalizeHubUrl('http://127.0.0.1:7433///'), 'http://127.0.0.1:7433');
  assert.equal(normalizeHubUrl('https://mac-mini.ts.net/'), 'https://mac-mini.ts.net');
  assert.throws(() => normalizeHubUrl('ftp://example.com'));

  assert.equal(originPatternForUrl('http://127.0.0.1:7433/api/v1/channels'), 'http://127.0.0.1/*');
  assert.equal(originPatternForUrl('https://cdn.example.com:8443/img.png'), 'https://cdn.example.com/*');
  assert.equal(originPatternForUrl('data:image/png;base64,AAAA'), null);

  assert.equal(isRestrictedTabUrl('chrome://extensions'), true);
  assert.equal(isRestrictedTabUrl('https://example.com/article'), false);

  assert.equal(
    buildPageBody({ title: 'Design Notes', url: 'https://example.com', note: 'Great layout #inspo' }),
    'Design Notes\nhttps://example.com\n\nGreat layout #inspo'
  );
  assert.equal(inferImageFilename('https://cdn.example.com/photos/hero?format=webp', 'image/webp', 0), 'hero.webp');
  assert.equal(inferImageFilename('https://cdn.example.com/shot.png', 'image/png', 0), 'shot.png');
  assert.equal(inferImageFilename('data:image/png;base64,AAAA', 'image/png', 2), 'image-3.png');

  const snapName = makeSnapFilename('https://www.linear.app/features', 'article.card');
  assert.match(snapName, /^snap-linear-app-article-card-\d{6}\.png$/);

  const blob = dataUrlToBlob('data:image/png;base64,iVBORw0KGgo=');
  assert.equal(blob.type, 'image/png');
  assert.equal(blob.size, 8);
});

await test('dataUrlToBlob handles raw SVG percent signs, uppercase BASE64, and whitespace', async () => {
  const rawSvg = 'data:image/svg+xml;charset=utf-8,<svg width="100%" height="100%" viewBox="0 0 10 10"/>';
  const svgBlob = dataUrlToBlob(rawSvg);
  assert.equal(svgBlob.type, 'image/svg+xml');
  assert.equal(await svgBlob.text(), '<svg width="100%" height="100%" viewBox="0 0 10 10"/>');

  const hybridSvg = 'DATA:IMAGE/SVG+XML,%3Csvg%20width%3D%22100%%22/%3E';
  const hybridBlob = dataUrlToBlob(hybridSvg);
  assert.equal(hybridBlob.type, 'image/svg+xml');
  assert.equal(await hybridBlob.text(), '<svg width="100%"/>');

  const upperB64 = dataUrlToBlob('DATA:image/png;BASE64, iVBOR\n w0KGgo= ');
  assert.equal(upperB64.type, 'image/png');
  assert.equal(upperB64.size, 8);

  const binary = dataUrlToBlob('data:image/png,%89PNG%0D%0A%1A%0A%00%FF');
  assert.deepEqual([...new Uint8Array(await binary.arrayBuffer())], [137, 80, 78, 71, 13, 10, 26, 10, 0, 255]);
  assert.equal(await dataUrlToBlob('data:image/svg+xml,雪%20%E2%98%83%25').text(), '雪 ☃%');

  assert.equal(inferImageFilename('DATA:IMAGE/SVG+XML,<svg/>', 'image/svg+xml', 1), 'image-2.svg');
});

await test('lib/api.js talks cleanly to wzyrm REST endpoints (channels, JSON item, multipart batch)', async () => {
  const requests = [];
  const server = http.createServer((req, res) => {
    const chunks = [];
    req.on('data', (c) => chunks.push(c));
    req.on('end', () => {
      const rawBody = Buffer.concat(chunks);
      requests.push({
        method: req.method,
        url: req.url,
        headers: req.headers,
        body: rawBody.toString('utf8')
      });

      if (req.method === 'GET' && req.url === '/api/v1/channels') {
        res.writeHead(200, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify([
          { id: 'c2', slug: 'design', name: 'design' },
          { id: 'c1', slug: '_', name: '_', kind: 'scratchpad' }
        ]));
        return;
      }

      if (req.method === 'POST' && req.url.startsWith('/api/v1/channels/')) {
        if (req.url.endsWith('/tab-dumps')) {
          res.writeHead(201, { 'Content-Type': 'application/json' });
          res.end(JSON.stringify({ item: { id: 'dump-1' }, thread: { id: 'th-1' }, tab_count: 2, app_tab_count: 1 }));
          return;
        }
        res.writeHead(201, { 'Content-Type': 'application/json' });
        res.end(JSON.stringify({ id: 'item-1', ok: true }));
        return;
      }

      res.writeHead(404);
      res.end();
    });
  });

  await new Promise((resolve) => server.listen(0, '127.0.0.1', resolve));
  const { port } = server.address();
  const config = { hubUrl: `http://127.0.0.1:${port}`, apiToken: 'tok_secret_123' };

  try {
    const channels = await fetchChannels(config);
    assert.deepEqual(channels.map((c) => c.slug), ['design', '_']);
    assert.equal(requests[0].headers.authorization, 'Bearer tok_secret_123');
    assert.equal(requests[0].headers['x-device-name'], 'browser');

    await createTextItem(config, 'design', { body: 'Title\nhttps://example.com #ui' });
    assert.equal(requests[1].url, '/api/v1/channels/design/items');
    assert.deepEqual(JSON.parse(requests[1].body), { body: 'Title\nhttps://example.com #ui' });

    await createMultipartItem(config, '_', {
      body: 'https://example.com/gallery',
      files: [
        { blob: new Blob(['img1'], { type: 'image/png' }), filename: 'one.png' },
        { blob: new Blob(['img2'], { type: 'image/jpeg' }), filename: 'two.jpg' }
      ]
    });
    assert.equal(requests[2].url, '/api/v1/channels/_/items');
    assert.match(requests[2].headers['content-type'], /^multipart\/form-data; boundary=/);
    assert.ok(requests[2].body.includes('filename="one.png"'));
    assert.ok(requests[2].body.includes('filename="two.jpg"'));
    assert.ok(requests[2].body.includes('https://example.com/gallery'));

    const dumpRes = await createTabDump(config, 'design', {
      title: '12/13/2026 Tab Dump',
      browser: 'Chrome',
      tabs: [
        { url: 'https://linear.app/inbox', title: 'Linear', favicon_url: 'https://linear.app/favicon.ico', pinned: true },
        { url: 'https://example.com/article', title: 'Article', pinned: false }
      ]
    });
    assert.equal(dumpRes.tab_count, 2);
    assert.equal(requests[3].url, '/api/v1/channels/design/tab-dumps');
    assert.equal(requests[3].headers.authorization, 'Bearer tok_secret_123');
    assert.equal(requests[3].headers['x-device-name'], 'browser');
    assert.deepEqual(JSON.parse(requests[3].body), {
      title: '12/13/2026 Tab Dump',
      source_device: 'browser',
      browser: 'Chrome',
      tabs: [
        { url: 'https://linear.app/inbox', title: 'Linear', favicon_url: 'https://linear.app/favicon.ico', pinned: true },
        { url: 'https://example.com/article', title: 'Article', pinned: false }
      ]
    });
  } finally {
    await new Promise((resolve) => server.close(resolve));
  }
});

await test('content/harvest.js discovers srcset with commas, picture, CSS backgrounds, and meta hero', () => {
  const harvestCode = fs.readFileSync(path.join(rootDir, 'content/harvest.js'), 'utf8');

  const fakeImg = {
    currentSrc: 'https://cdn.example.com/w_400,q_80/card.jpg',
    src: 'https://cdn.example.com/w_400,q_80/card.jpg',
    naturalWidth: 400,
    naturalHeight: 300,
    alt: 'Hero card',
    title: '',
    getBoundingClientRect: () => ({ width: 400, height: 300 }),
    getAttribute: (name) => {
      if (name === 'srcset') {
        return 'https://cdn.example.com/w_400,q_80/card.jpg 400w, https://cdn.example.com/w_1600,q_80/card.jpg 1600w';
      }
      return null;
    }
  };

  const fakeCssDiv = {
    tagName: 'DIV',
    _bg: 'url("/assets/banner.webp")',
    getBoundingClientRect: () => ({ width: 800, height: 400 }),
    getAttribute: () => ''
  };

  const fakeOg = {
    getAttribute: (name) => (name === 'content' ? 'https://example.com/og-cover.png' : null)
  };

  const fakeUpperDataImg = {
    currentSrc: 'DATA:IMAGE/SVG+XML,' + '<svg xmlns="http://www.w3.org/2000/svg" width="100%" height="100%"><rect width="100%" height="100%" fill="#18181b"/></svg>',
    src: '',
    naturalWidth: 256,
    naturalHeight: 256,
    alt: 'Inline SVG',
    title: '',
    getBoundingClientRect: () => ({ width: 256, height: 256 }),
    getAttribute: () => null
  };

  const sandbox = {
    URL,
    location: { href: 'https://example.com/work' },
    window: { devicePixelRatio: 2 },
    getComputedStyle: (el) => ({ backgroundImage: el._bg || 'none' }),
    document: {
      baseURI: 'https://example.com/work',
      title: 'Work Gallery',
      body: { getElementsByTagName: () => [fakeCssDiv] },
      querySelectorAll: (sel) => {
        if (sel === 'picture') return [];
        if (sel === 'img') return [fakeImg, fakeUpperDataImg];
        return [];
      },
      querySelector: (sel) => (sel === 'meta[property="og:image"]' ? fakeOg : null)
    }
  };

  const result = vm.runInNewContext(harvestCode, sandbox);
  assert.equal(result.pageUrl, 'https://example.com/work');
  const urls = result.images.map((i) => i.url);
  assert.ok(urls.includes('https://cdn.example.com/w_1600,q_80/card.jpg'), 'failed to parse comma-containing srcset');
  assert.ok(urls.includes('https://example.com/assets/banner.webp'), 'failed to resolve CSS background-image');
  assert.ok(urls.includes('https://example.com/og-cover.png'), 'failed to capture og:image');
  const inlineSvg = result.images.find((i) => i.alt === 'Inline SVG');
  assert.ok(inlineSvg && inlineSvg.format === 'svg', 'failed to detect uppercase DATA:IMAGE/SVG+XML');
  assert.equal(result.images[0].url, 'https://cdn.example.com/w_1600,q_80/card.jpg', 'expected largest image first');
});

await test('tab dump filtering strips internal/hub pages and preserves pinned tabs cleanly', () => {
  const hubUrl = 'http://127.0.0.1:7433';
  assert.equal(isDumpableTabUrl('chrome://extensions', hubUrl), false);
  assert.equal(isDumpableTabUrl('about:blank', hubUrl), false);
  assert.equal(isDumpableTabUrl('edge://settings', hubUrl), false);
  assert.equal(isDumpableTabUrl('brave://newtab', hubUrl), false);
  assert.equal(isDumpableTabUrl('chrome-extension://abc/popup.html', hubUrl), false);
  assert.equal(isDumpableTabUrl('moz-extension://xyz/popup.html', hubUrl), false);
  assert.equal(isDumpableTabUrl('http://127.0.0.1:7433/#_', hubUrl), false);
  assert.equal(isDumpableTabUrl('https://example.com/doc', hubUrl), true);

  const filtered = filterDumpableTabs([
    { id: 1, windowId: 10, url: 'chrome://settings', title: 'Settings', pinned: false },
    { id: 2, windowId: 10, url: 'http://127.0.0.1:7433/', title: 'wzyrm', pinned: true },
    { id: 3, windowId: 10, url: 'https://mail.google.com/mail/u/0/', title: 'Inbox', favIconUrl: 'https://ssl.gstatic.com/ui/v1/icons/mail/rfr/gmail.ico', pinned: true },
    { id: 4, windowId: 10, url: 'https://example.com/a', title: 'Alpha', favIconUrl: 'chrome://favicon/https://example.com', pinned: false },
    { id: 5, windowId: 10, url: 'https://example.com/a', title: 'Alpha dup', pinned: false },
    { id: 6, windowId: 10, url: 'https://example.com/b', title: 'Beta', pinned: false }
  ], hubUrl);

  assert.deepEqual(filtered.map((t) => t.id), [3, 4, 5, 6]);
  assert.equal(filtered[0].favicon_url, 'https://ssl.gstatic.com/ui/v1/icons/mail/rfr/gmail.ico');
  assert.equal(filtered[1].favicon_url, '');

  const kept = buildTabDumpPayload(filtered, { keepPinned: true, activeTabId: 4, currentWindowId: 10 });
  assert.equal(kept.tabs.length, 3);
  assert.deepEqual(kept.tabIdsToClose, [5, 6, 4]);
  assert.equal(kept.closeWindowCount, 1);

  const closeAll = buildTabDumpPayload(filtered, { keepPinned: false });
  assert.deepEqual(closeAll.tabIdsToClose, [3, 4, 5, 6]);

  assert.equal(defaultTabDumpTitle(new Date(2026, 11, 13)), '12/13/2026 Tab Dump');
  assert.equal(detectBrowserName('Mozilla/5.0 Chrome/130.0.0.0 Edg/130.0.0.0'), 'Edge');
  assert.equal(detectBrowserName('Mozilla/5.0 Gecko/20100101 Firefox/132.0'), 'Firefox');
});

await test('multi-window tab dump scopes current vs all windows and closes other windows first', () => {
  const hubUrl = 'http://127.0.0.1:7433';
  const all = filterDumpableTabs([
    { id: 21, windowId: 20, url: 'https://linear.app/inbox', title: 'Linear', pinned: false },
    { id: 22, windowId: 20, url: 'https://figma.com/file/abc', title: 'Figma', pinned: true },
    { id: 11, windowId: 10, url: 'https://example.com/one', title: 'One', pinned: false },
    { id: 12, windowId: 10, url: 'https://example.com/two', title: 'Two', pinned: false },
    { id: 31, windowId: 30, url: 'https://example.com/one', title: 'One dup', pinned: false }
  ], hubUrl);

  const singleScoped = scopeDumpableTabs(all, 10, 'current');
  assert.equal(singleScoped.hasMultipleWindows, true);
  assert.equal(singleScoped.currentCount, 2);
  assert.equal(singleScoped.allCount, 5);
  assert.equal(singleScoped.windowCount, 3);
  assert.deepEqual(singleScoped.tabs.map((t) => t.id), [11, 12]);

  const allScoped = scopeDumpableTabs(all, 10, 'all');
  assert.deepEqual(allScoped.tabs.map((t) => t.id), [11, 12, 21, 22, 31]);

  const payload = buildTabDumpPayload(allScoped.tabs, {
    keepPinned: true,
    activeTabId: 11,
    currentWindowId: 10
  });
  assert.equal(payload.tabs.length, 4);
  assert.equal(payload.closeWindowCount, 3);
  assert.deepEqual(payload.tabIdsToClose, [21, 31, 12, 11]);

  // Current window has 0 dumpable tabs, but another window has tabs -> scope toggle still appears.
  const emptyCurrent = scopeDumpableTabs(all.filter((t) => t.windowId === 20), 10, 'current');
  assert.equal(emptyCurrent.currentCount, 0);
  assert.equal(emptyCurrent.allCount, 2);
  assert.equal(emptyCurrent.hasMultipleWindows, true);
});

await test('content/snap.js clamps to client viewport, measures dim badge width, and hides HUD before size guard', () => {
  const snapCode = fs.readFileSync(path.join(rootDir, 'content/snap.js'), 'utf8');
  assert.ok(snapCode.includes('document.documentElement.clientWidth || window.innerWidth'));
  assert.ok(snapCode.includes('dimEl.offsetWidth'));
  const hideIdx = snapCode.indexOf("hudEl.style.display = 'none'");
  const sizeGuardIdx = snapCode.indexOf('if (rect.width < 4 || rect.height < 4)');
  assert.ok(hideIdx > 0 && sizeGuardIdx > hideIdx, 'HUD must hide before tiny-element early return');
});

console.log(`\nAll ${passed} browser extension checks passed.`);
