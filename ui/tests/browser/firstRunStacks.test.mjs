// Run against ui/dist with Playwright on NODE_PATH. All hub and desktop calls stay in this fixture.
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { join } from 'node:path';
import { after, before, test } from 'node:test';
import { fileURLToPath } from 'node:url';
import { shelfEntry } from '../../src/lib/shelf.ts';

const { chromium } = createRequire(import.meta.url)('playwright');
const dist = fileURLToPath(new URL('../../dist/', import.meta.url));
const origin = 'https://hub.test';
const screenshots = process.env.WZYRM_TEST_SCREENSHOTS;
let browser;

before(async () => { browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH }); });
after(async () => { await browser?.close(); });

const button = (page, name) => page.getByRole('button', { name, exact: true });
const photo = async (page, name) => {
  if (screenshots) await page.screenshot({ path: join(screenshots, name + '.png') });
};

function post(id, body, day = 13) {
  return {
    id, seq: 1, body, channel_id: 'general', channel_slug: 'general', tags: [], attachments: [],
    author_kind: 'user', source_device: 'Desktop', created_at: `2026-12-${day}T12:30:00Z`
  };
}

function image(id, blob, dhash, color, day, width = 640) {
  const item = post('post-' + id, '', day);
  item.attachments.push({
    id, item_id: item.id, kind: 'image', filename: id + '.png', width, height: width * 5 / 8,
    blob_hash: blob, metadata: { dhash, dominant_colors: [color] }, size_bytes: 32000,
    mime_type: 'image/png', content_url: '/fixture/' + id, created_at: item.created_at
  });
  return item;
}

async function workspace(t, { items = [], platform = 'Win32', desktop, prefs, views = [], width = 1180, beforeSave, refresh, broadcast, offlineVolume,
  destinations = [], deviceScaleFactor = 1 } = {}) {
  const context = await browser.newContext({ serviceWorkers: 'block', deviceScaleFactor, viewport: { width, height: 790 } });
  const errors = [];
  context.on('page', page => {
    page.setDefaultTimeout(4000);
    page.on('pageerror', error => errors.push(error.message));
  });
  t.after(async () => {
    await context.close();
    assert.deepEqual(errors, []);
  });
  const sockets = new Set();
  await context.routeWebSocket(/.*/, socket => {
    sockets.add(socket);
    socket.onClose(() => sockets.delete(socket));
  });
  const hub = { version: '0.3.2', server_role: 'desktop', library_id: 'fixture' };
  const status = { hub, storage: { backend: 'local', available: !offlineVolume, volume_label: offlineVolume }, tailscale: { mode: 'none' } };
  const channel = { id: 'general', name: 'general', slug: 'general', kind: 'stream', default_view: 'stream', threads: [] };
  const files = () => items.flatMap(item => item.attachments);
  await context.route('**/*', async route => {
    const request = route.request();
    const { origin: host, pathname: path, searchParams } = new URL(request.url());
    if (host !== origin && host !== 'http://127.0.0.1:19765') return route.abort();
    if (path.startsWith('/fixture/')) {
      if (offlineVolume && !searchParams.has('retry')) return route.fulfill({ status: 503, body: 'Offline' });
      const file = files().find(file => file.content_url === path);
      const fill = file?.metadata.dominant_colors[0];
      return route.fulfill({ contentType: 'image/svg+xml', body:
        `<svg xmlns="http://www.w3.org/2000/svg" width="640" height="400"><rect width="100%" height="100%" fill="${fill}"/></svg>` });
    }
    if (!path.startsWith('/api/')) return route.fulfill({ path: join(dist, path === '/' ? 'index.html' : path) });
    const reply = json => route.fulfill({ json, headers: { 'access-control-allow-origin': '*' } });
    if (path.endsWith('/bootstrap')) return reply({
      status, server_info: hub, prefs: { onboarding_complete: true, ...prefs }, latest_seq: items.length,
      categories: [], channels: [{ ...channel, item_count: items.length },
        ...destinations.map(slug => ({ ...channel, id: slug, name: slug, slug }))], tags: [], saved_views: views,
      custom_themes: [], routing_rules: [], plugin_actions: []
    });
    if (path.endsWith('/items')) {
      if (request.method() === 'POST') {
        await beforeSave;
        const item = request.headers()['content-type']?.startsWith('multipart/form-data')
          ? image('screenshot', 'photo', null, '#598091')
          : post('saved-' + items.length, request.postDataJSON().body);
        items.unshift(item);
        if (broadcast) {
          item.source_device = request.postDataJSON().source_device;
          for (const socket of sockets) socket.send(JSON.stringify({
            seq: items.length, type: 'item.created', payload: item, item_id: item.id, client_id: request.headers()['x-wzyrm-client']
          }));
        }
        return reply(item);
      }
      if (searchParams.has('page')) return reply({ items, total_count: items.length, archive_count: items.length });
      return reply(searchParams.get('lens') === 'recent' ? [] : items);
    }
    if (path.endsWith('/search')) return reply({ results: items, total_count: items.length });
    if (path.endsWith('/views')) {
      if (request.method() === 'POST') {
        const view = { ...request.postDataJSON(), id: 'proofs', position: 0, created_at: post('').created_at };
        views.push(view);
        return reply(view);
      }
      return reply(views);
    }
    if (path.includes('/items/') && request.method() === 'GET') {
      const item = items.find(item => path.endsWith('/' + item.id));
      if (item) return reply(item);
    }
    if (path.endsWith('/status')) return reply(status);
    if (path.endsWith('/devices')) return reply({ devices: [] });
    if (path.endsWith('/metadata')) {
      let attachment = files().find(file => path.includes('/' + file.id + '/'));
      if (refresh && searchParams.get('refresh') === '1') attachment = await refresh(attachment);
      return reply({ attachment, metadata: attachment?.metadata, location: {} });
    }
    if (request.method() === 'DELETE' && path.includes('/attachments/')) {
      const [, id, seq] = path.match(/\/attachments\/([^/]+)\/at\/(\d+)$/);
      const item = items.find(item => item.attachments.some(file => file.id === id));
      if (item.seq !== Number(seq)) return route.fulfill({ status: 409 });
      item.attachments = item.attachments.filter(file => file.id !== id);
      if (!item.attachments.length) items.splice(items.indexOf(item), 1);
      return reply({ item_id: item.id, item_deleted: !item.attachments.length, item });
    }
    return reply([]);
  });
  await context.addInitScript(({ platform, desktop }) => {
    Object.defineProperty(navigator, 'platform', { value: platform });
    Object.defineProperty(navigator, 'clipboard', { value: { writeText: async text => { window.copied = text; } } });
    if (!desktop) return;
    const listeners = new Map();
    window.__TAURI__ = {
      event: { listen: async (name, callback) => { listeners.set(name, callback); return () => listeners.delete(name); } },
      core: { invoke: async (command, args) => {
        switch (command) {
          case 'get_hub_config': return { url: desktop.remote ? location.origin : 'http://127.0.0.1:19765', autostart_local: true };
          case 'get_ui_zoom': return 1;
          case 'get_quick_find_shortcut': return desktop.status;
          case 'get_updater_info': return { current_version: '0.3.2', can_install: false };
          case 'copy_text_to_clipboard': window.copied = args.text; break;
          case 'open_external_url': (window.openedUrls ??= []).push(args.url); break;
          case 'hide_quick_find': listeners.get('wzyrm://quick-find-hidden')?.({}); break;
          case 'prepare_drag_files': return args.items.map(file => '/' + file.filename);
          case 'start_native_drag': window.dragged = args.paths; break;
          default: return null;
        }
      } }
    };
  }, { platform, desktop });
  const page = await context.newPage();
  await page.goto(origin);
  await page.locator('main textarea').waitFor();
  return page;
}

async function save(page, note = 'Piano sketch') {
  const composer = page.locator('main textarea');
  await composer.fill(note);
  await composer.press('Enter');
  await page.locator('main article').filter({ hasText: note }).waitFor();
}

test('audio rows stretch the existing waveform while resizing and sharpen at the final width', async t => {
  const page = await workspace(t, { deviceScaleFactor: 2, width: 1340 });
  const item = post('take', '');
  item.attachments.push({
    id: 'clip', item_id: item.id, kind: 'audio', filename: 'take.wav', duration_ms: 5000,
    waveform: Array.from({ length: 160 }, (_, i) => (i % 17) / 17)
  });
  await page.route('**/api/v1/audio?*', route => route.fulfill({ json: {
    rows: [{ attachment_id: 'clip' }], items: [item], total_count: 1, total_files: 1, has_more: false
  } }));
  await button(page, 'Audio').click();
  const wave = button(page, 'Seek in take.wav').locator('svg');
  await wave.waitFor();
  const initial = await wave.getAttribute('viewBox');
  const paths = await wave.evaluate(async svg => {
    const list = svg.closest('[data-wzyrm-part="audio-browser"]');
    const seen = new Set();
    for (let i = 0; i < 6; i++) {
      list.style.width = 1000 - i * 27 + 'px';
      await new Promise(resolve => requestAnimationFrame(resolve));
      seen.add(svg.querySelector('path').getAttribute('d'));
    }
    return seen.size;
  });
  assert.equal(paths, 1);
  await page.waitForFunction(({ svg, initial }) => svg.getAttribute('viewBox') !== initial &&
    svg.viewBox.baseVal.width === Math.round(svg.getBoundingClientRect().width * devicePixelRatio),
    { svg: await wave.elementHandle(), initial });
});

test('hidden windows defer periodic status requests and catch up once on return', async t => {
  const page = await workspace(t);
  await page.clock.install();
  await page.reload();
  await page.locator('main textarea').waitFor();
  await page.evaluate(() => {
    window.statusChecks = 0;
    const original = window.fetch;
    window.fetch = (...args) => {
      if (String(args[0]).includes('/api/v1/status')) window.statusChecks++;
      return original(...args);
    };
    window.hiddenTab = hidden => {
      Object.defineProperty(document, 'hidden', { configurable: true, value: hidden });
      document.dispatchEvent(new Event('visibilitychange'));
    };
    window.hiddenTab(true);
  });
  const count = () => page.evaluate(() => window.statusChecks);
  await page.clock.fastForward(65000);
  assert.equal(await count(), 0);
  await page.evaluate(() => window.hiddenTab(false));
  assert.equal(await count(), 1);
  await page.evaluate(() => { window.hiddenTab(true); window.hiddenTab(false); });
  assert.equal(await count(), 1);
  await page.clock.fastForward(31000);
  assert.equal(await count(), 2);
});

test('a fresh browser waits for a confirmed save and retires both hints on copy', async t => {
  const pause = Promise.withResolvers();
  const page = await workspace(t, { beforeSave: pause.promise });
  const welcome = page.locator('[data-welcome-card]');
  await welcome.getByText('Your library is ready.', { exact: true }).waitFor();
  await button(welcome, 'Connect an existing library').waitFor();
  await button(welcome, 'Restore from backup').waitFor();
  await photo(page, 'welcome-browser');
  await button(page, 'Quick Find').click();
  await page.getByText('No recent items.').waitFor();
  assert.equal(await page.locator('[data-reuse-hint]').count(), 0);
  await page.keyboard.press('Escape');
  await page.getByRole('dialog', { name: 'Quick Find' }).waitFor({ state: 'detached' });
  const posting = page.waitForRequest(r => r.method() === 'POST' && r.url().endsWith('/items'));
  const saved = save(page);
  await posting;
  const hint = page.locator('[data-first-save-hint]');
  assert.equal(await hint.count(), 0);
  pause.resolve();
  await saved;
  await hint.waitFor();
  assert.match(await hint.innerText(), /Press Ctrl\+K to find anything instantly\./);
  await photo(page, 'first-save-browser');
  await page.keyboard.press('Control+k');
  const reuse = page.locator('[data-reuse-hint]');
  await reuse.waitFor();
  assert.match(await reuse.innerText(), /Ctrl\+C/);
  await photo(page, 'reuse-browser');
  await page.keyboard.press('Control+c');
  await page.waitForFunction(() => window.copied === 'Piano sketch');
  await reuse.waitFor({ state: 'detached' });
  await page.keyboard.press('Escape');
  await save(page, 'A second note');
  await page.reload();
  await page.locator('article').first().waitFor();
  assert.equal(await hint.count(), 0);
  await button(page, 'Quick Find').click();
  await page.locator('#qf-results [data-item-id]').first().waitFor();
  assert.equal(await reuse.count(), 0);
});

test('a registered custom Mac shortcut opens the shared first reuse experience across windows', async t => {
  const page = await workspace(t, { platform: 'MacIntel', desktop: {
    status: { shortcut: 'CommandOrControl+Shift+Y', registered: true }
  } });
  await page.getByText('Your library is ready on this Mac.').waitFor();
  await photo(page, 'welcome-mac');
  await save(page);
  const hint = page.locator('[data-first-save-hint]');
  await hint.getByText('Find this again from any app').waitFor();
  assert.match(await hint.innerText(), /Press ⌘ Shift Y and drag it straight into your work\./);
  await photo(page, 'first-save-mac');
  const detached = await page.context().newPage();
  await detached.goto(origin + '/?mode=quick-find');
  await detached.locator('[data-reuse-hint]').getByText(/⌘C/).waitFor();
  await hint.waitFor({ state: 'detached' });
  await photo(detached, 'reuse-mac');
  await detached.keyboard.press('Meta+c');
  await detached.waitForFunction(() => window.copied === 'Piano sketch');
  await detached.locator('[data-wzyrm-part="quick-find"]').waitFor({ state: 'detached' });
  await button(page, 'Quick Find').click();
  await page.locator('#qf-results [data-item-id]').first().waitFor();
  assert.equal(await page.locator('[data-reuse-hint]').count(), 0);
});

test('an unregistered desktop shortcut falls back to the configured app shortcut and dismissal sticks', async t => {
  const page = await workspace(t, { desktop: { status: { shortcut: 'Alt+J', registered: false } },
    prefs: { hotkeys: { quick_find: 'Mod+L' } } });
  await page.getByText('Your library is ready on this PC.').waitFor();
  await save(page);
  const hint = page.locator('[data-first-save-hint]');
  await hint.waitFor();
  assert.match(await hint.innerText(), /Ctrl\+L/);
  assert.doesNotMatch(await hint.innerText(), /any app|Alt\+J/);
  await button(page, 'Dismiss Quick Find hint').click();
  await save(page, 'Another sketch');
  assert.equal(await hint.count(), 0);
  await page.keyboard.press('Control+l');
  await button(page, 'Dismiss reuse hint').click();
  await page.keyboard.press('Escape');
  await button(page, 'Quick Find').click();
  await page.locator('#qf-results [data-item-id]').first().waitFor();
  assert.equal(await page.locator('[data-reuse-hint]').count(), 0);
});

test('a real image capture shows recall next to the saved image and is ready to drag immediately', async t => {
  const page = await workspace(t, { platform: 'MacIntel', desktop: { remote: true, status: 'CommandOrControl+Shift+K' } });
  await page.getByText('Your library is ready.', { exact: true }).waitFor();
  await page.locator('main input[type=file]').setInputFiles({
    name: 'screenshot.png', mimeType: 'image/png', buffer: await readFile(join(dist, 'icon-512.png'))
  });
  assert.equal(await page.locator('[data-first-save-hint]').count(), 0);
  await page.locator('main textarea').press('Enter');
  const hint = page.locator('main article[data-item-id="post-screenshot"] + [data-first-save-hint]');
  await hint.waitFor();
  assert.match(await hint.innerText(), /Press ⌘K to find anything instantly\./);
  await photo(page, 'first-screenshot');
  await page.keyboard.press('Meta+k');
  await page.locator('#qf-results [data-attachment-id="screenshot"]').first().waitFor();
  await page.locator('[data-reuse-hint]').waitFor();
  await photo(page, 'reuse-screenshot');
});

test('a first desktop Quick Capture arrives with recall in the main window', async t => {
  const page = await workspace(t, { broadcast: true, desktop: { status: { shortcut: 'Alt+J', registered: true } } });
  await page.locator('[data-welcome-card]').waitFor();
  const capture = await page.context().newPage();
  await capture.goto(origin + '/?mode=quick-capture');
  const editor = capture.locator('[data-wzyrm-part="quick-capture"] textarea');
  await editor.fill('Meet at noon');
  await editor.press('Enter');
  await page.locator('main article').filter({ hasText: 'Meet at noon' }).waitFor();
  await page.locator('[data-first-save-hint]').getByText('Alt+J').waitFor();
  await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: 'Media' }).click();
  await page.locator('[data-first-save-hint]').waitFor({ state: 'detached' });
});

function dragData(target) {
  return target.evaluate(element => {
    const dataTransfer = new DataTransfer();
    const event = { dataTransfer, bubbles: true, cancelable: true };
    element.dispatchEvent(new DragEvent('dragstart', event));
    element.dispatchEvent(new DragEvent('dragend', event));
    return dataTransfer.getData('application/x-wzyrm-attachment');
  });
}

for (const desktop of [true, false]) {
  test(`a referenced image drags its original through the ${desktop ? 'desktop' : 'browser'} path`, async t => {
    const original = image('referenced', 'abc', null, '#355466');
    const ref = { ...post('ref', 'See this'), refs: [{ target_item_id: original.id, target: original }] };
    const page = await workspace(t, { platform: 'MacIntel', items: [ref], desktop: desktop ? { remote: true } : undefined });
    const thumb = page.locator('article[data-item-id="ref"] button img');
    await thumb.waitFor();
    assert.equal(await thumb.evaluate(el => el.draggable), false);
    assert.equal(await thumb.evaluate(el => getComputedStyle(el).webkitUserDrag), 'none');
    if (!desktop) {
      assert.equal(await dragData(thumb), 'referenced');
      return;
    }
    await thumb.hover();
    const rect = await thumb.boundingBox();
    await page.mouse.down();
    await page.mouse.move(rect.x + rect.width + 15, rect.y);
    await page.locator('[data-drag-preview]').waitFor();
    assert.equal(await page.evaluate(() => window.dragged), undefined);
    await page.mouse.move(1, rect.y);
    await page.waitForFunction(() => window.dragged?.length);
    await page.mouse.up();
    assert.deepEqual(await page.evaluate(() => window.dragged), ['/referenced.png']);
    assert.equal(await lightbox(page).count(), 0);
  });
}

for (const desktop of [false, true]) {
  test(`a ${desktop ? 'desktop' : 'browser'} result drag retires the reuse hint`, async t => {
    const page = await workspace(t, { items: [image('photo', 'abc', null, '#355466')], desktop: desktop ? {} : undefined });
    await button(page, 'Quick Find').click();
    const hint = page.locator('[data-reuse-hint]');
    await hint.waitFor();
    const result = page.locator('#qf-results [data-attachment-id="photo"]').first();
    if (desktop) {
      await result.hover();
      const box = await result.boundingBox();
      await page.mouse.down();
      await page.mouse.move(box.x + box.width + 15, box.y, { steps: 3 });
      await page.waitForFunction(() => window.dragged?.[0] === '/photo.png');
      await page.mouse.up();
    } else {
      const original = await result.elementHandle();
      await page.getByRole('combobox', { name: 'Quick Find' }).fill('photo');
      await page.waitForFunction(row => !row.isConnected, original);
      await result.waitFor();
      assert.equal(await dragData(original), 'photo');
    }
    await hint.waitFor({ state: 'detached' });
    await page.reload();
    await button(page, 'Quick Find').click();
    await result.waitFor();
    assert.equal(await hint.count(), 0);
  });
}

test('Quick Find renders one page while loading recents and keeps the full offline fallback', async t => {
  const items = Array.from({ length: 100 }, (_, i) => post('cached' + i, 'Cached note ' + i));
  const page = await workspace(t, { items });
  const pending = Promise.withResolvers();
  await page.route('**/api/v1/items?limit=40', route => pending.resolve(route));
  await button(page, 'Quick Find').click();
  const request = await pending.promise;
  const results = page.locator('#qf-results');
  assert.equal(await results.getByRole('option').count(), 40);
  await request.abort();
  await page.locator('#qf-results[aria-busy="false"]').waitFor();
  assert.equal(await results.getByRole('option').count(), 100);
  await page.getByRole('combobox', { name: 'Quick Find' }).press('ArrowUp');
  await results.getByRole('option', { name: 'Cached note 99', selected: true }).waitFor();
});

test('Quick Find defers distant recent thumbnails without moving results or losing keyboard targets', async t => {
  const items = Array.from({ length: 40 }, (_, i) => image('recent' + i, 'entry' + i, null, '#31675f'));
  const page = await workspace(t, { items });
  await button(page, 'Quick Find').click();
  const results = page.locator('#qf-results[aria-busy="false"]');
  const last = results.locator('[data-attachment-id="recent39"]');
  await last.waitFor({ state: 'attached' });
  assert.equal(await results.getByRole('option').count(), 40);
  assert.equal(await last.locator('img').count(), 0);
  const height = await results.evaluate(el => el.scrollHeight);
  await page.getByRole('combobox', { name: 'Quick Find' }).press('ArrowUp');
  await last.locator('img').waitFor();
  assert.equal(await last.getAttribute('aria-selected'), 'true');
  assert.equal(await results.evaluate(el => el.scrollHeight), height);
  assert.ok(await results.evaluate(el => el.scrollTop > 0));
});

const examples = () => [
  image('ridge', 'a', '92a45b6c71a5984d', '#31675f'),
  image('desk', 'c', 'abddfaaaeeff938c', '#834130'),
  image('ridge2', 'b', '92a45b6c71a5984c', '#31685d'),
  image('ridge3', 'a', null, '#31675f'),
  image('red', 'f', '0000000000000000', '#bf2224'),
  image('blue', 'g', '0000000000000000', '#2256a8'),
  image('ridge4', 'a', null, '#31675f', 12),
  image('blue2', 'g', null, '#2256a8', 11),
  image('night', 'k', '29d33cefa896e0f6', '#34314d', 10)
];

const tile = (page, id) => page.locator(`[data-sheet-cell] [data-attachment-id="${id}"]`);
const visible = page => page.locator('[data-sheet-cell] [data-attachment-id]').evaluateAll(files => files.map(el => el.dataset.attachmentId));
const counts = page => page.locator('[data-grid-date-group] h2 .count').allInnerTexts();
const lightbox = page => page.locator('[data-wzyrm-part="lightbox"]');

async function grid(t, items = examples(), options = {}) {
  const page = await workspace(t, { items, ...options });
  await button(page, 'Grid').click();
  await page.locator('[data-sheet-cell]').first().waitFor();
  return page;
}

test('short justified rows keep the filename and narrow portrait controls intact', async t => {
  const items = ['tower', 'video', 'midi', 'wide'].map(id => image(id, id, null, '#31675f'));
  const [tower, video, midi, wide] = items.map(item => item.attachments[0]);
  Object.assign(tower, { width: 800, height: 2400 });
  Object.assign(video, { kind: 'video', width: 480, height: 852, duration_ms: 5000, thumb_url: video.content_url });
  Object.assign(midi, { kind: 'file', filename: 'pulse.mid', width: 0, height: 0 });
  Object.assign(wide, { width: 6000, height: 600 });
  const page = await grid(t, items, { width: 1220, deviceScaleFactor: 2 });
  await page.waitForFunction(() => localStorage.wzyrm_library_id);
  await page.evaluate(entries => {
    const key = 'wzyrm_shelf:' + localStorage.wzyrm_library_id;
    localStorage.setItem(key, JSON.stringify({ entries, collapsed: false, lastClearedShelf: [] }));
    window.dispatchEvent(new StorageEvent('storage', { key }));
  }, items.map(item => shelfEntry(item)));
  await button(page, 'Justified').click();
  await button(page, 'Comfortable').click();
  await page.getByRole('slider', { name: 'Thumbnail size' }).press('Home');
  await page.locator('[data-sheet-cell] [aria-label="On shelf"]').first().waitFor();
  const file = tile(page, 'midi');
  assert.ok((await file.boundingBox()).height < 96);
  assert.ok(await file.locator('.filename').evaluate(el => el.clientHeight >= el.scrollHeight));
  for (const id of ['tower', 'video']) {
    const cell = tile(page, id).locator('../..');
    await cell.hover();
    assert.ok((await cell.boundingBox()).width < 52);
    assert.equal(await cell.locator('[aria-label="On shelf"]').count(), 0);
    assert.equal(await cell.locator('.metadata').isVisible(), false);
    await cell.locator('.check').click();
    assert.equal(await cell.locator('.check').getAttribute('aria-pressed'), 'true');
    assert.ok(await cell.evaluate(el => {
      const tile = el.getBoundingClientRect();
      const check = el.querySelector('.check').getBoundingClientRect();
      const duration = el.querySelector('.video-label')?.getBoundingClientRect();
      return check.left >= tile.left && check.right <= tile.right && (!duration ||
        (duration.top >= check.bottom && duration.left >= tile.left && duration.right <= tile.right));
    }));
  }
  assert.equal((await tile(page, 'video').locator('..').locator('.video-label').textContent()).trim(), '0:05');
});

test('large grid crops use a sharper source and recover the thumbnail on preview failure', async t => {
  const item = image('horizon', 'wide', null, '#31675f');
  Object.assign(item.attachments[0], { width: 2400, height: 600, thumb_url: '/fixture/thumb', preview_url: '/fixture/display' });
  const page = await grid(t, [item], { width: 1440, deviceScaleFactor: 2 });
  const img = tile(page, 'horizon').locator('img');
  await page.getByRole('slider', { name: 'Thumbnail size' }).press('End');
  await img.evaluate(el => el.decode());
  assert.match(await img.getAttribute('src'), /\/fixture\/display$/);
  await button(page, 'Justified').click();
  await img.evaluate(el => el.decode());
  assert.match(await img.getAttribute('src'), /\/fixture\/display$/);
  await page.route('**/fixture/display', route => route.abort());
  await page.reload();
  await page.locator('[data-attachment-id="horizon"] img[src$="/fixture/thumb"]').first().waitFor();
  await img.evaluate(el => el.decode());
  assert.match(await img.getAttribute('src'), /\/fixture\/thumb$/);
});

test('Grid warms thumbnails outside the viewport and sharpens exposed crops after scrolling', async t => {
  const items = Array.from({ length: 160 }, (_, i) => {
    const item = image('wide' + i, 'wide' + i, null, '#31675f');
    Object.assign(item.attachments[0], {
      width: 2400, height: 600, thumb_url: '/fixture/thumb' + i, preview_url: '/fixture/display' + i
    });
    return item;
  });
  const page = await grid(t, items, { width: 1380, deviceScaleFactor: 2 });
  await page.waitForFunction(() => document.querySelector('[data-sheet-cell] img[src*="/fixture/display"]'));
  const id = await page.locator('[data-wzyrm-part="feed"]').evaluate(el => {
    const bottom = el.getBoundingClientRect().bottom;
    const below = [...el.querySelectorAll('[data-sheet-cell] img')].find(img => img.getBoundingClientRect().top > bottom + 200);
    return below?.closest('[data-attachment-id]').dataset.attachmentId;
  });
  assert.ok(id);
  const target = tile(page, id);
  assert.match(await target.locator('img').getAttribute('src'), /\/fixture\/thumb/);
  await target.evaluate(el => el.scrollIntoView({ block: 'center', behavior: 'instant' }));
  await target.locator('img[src*="/fixture/display"]').waitFor();
});

test('Retina resizing keeps decoded thumbnails until the final crop is ready', { timeout: 15000 }, async t => {
  const item = image('landscape', 'wide', null, '#31675f');
  Object.assign(item.attachments[0], { width: 1800, height: 1000, thumb_url: '/fixture/thumb', preview_url: '/fixture/display' });
  const page = await grid(t, [item], { width: 1380, deviceScaleFactor: 2 });
  const img = tile(page, 'landscape').locator('img');
  await img.evaluate(el => el.decode());
  assert.match(await img.getAttribute('src'), /\/fixture\/thumb$/);
  const pending = Promise.withResolvers();
  await page.route('**/fixture/display', route => pending.resolve(route));
  const changes = await img.evaluate(async el => {
    let count = 0;
    const observer = new MutationObserver(entries => count += entries.length);
    observer.observe(el, { attributes: true, attributeFilter: ['src'] });
    const slider = document.querySelector('[aria-label="Thumbnail size"]');
    for (const size of [300, 200, 290, 190, 300]) {
      slider.value = size;
      slider.dispatchEvent(new Event('input', { bubbles: true }));
      await new Promise(requestAnimationFrame);
    }
    observer.disconnect();
    return count;
  });
  assert.equal(changes, 0);
  const route = await pending.promise;
  assert.ok(await img.evaluate(el => el.complete && el.naturalWidth && el.src.endsWith('/fixture/thumb')));
  await route.fallback();
  await page.waitForFunction(() => document.querySelector('[data-sheet-cell] img')?.src.endsWith('/fixture/display'));
  await img.evaluate(el => el.decode());
});

test('reversing a size drag keeps newly exposed grid images mounted until it settles', async t => {
  const items = Array.from({ length: 200 }, (_, i) => image('shot' + i, 'blob' + i, null, '#31675f'));
  const page = await grid(t, items, { width: 1380 });
  const slider = page.getByRole('slider', { name: 'Thumbnail size' });
  const kept = await slider.evaluate(async el => {
    const images = () => [...document.querySelectorAll('[data-sheet-cell] img')];
    const change = async size => {
      el.value = size;
      el.dispatchEvent(new Event('input', { bubbles: true }));
      await Promise.resolve();
    };
    const start = new Set(images());
    await change(el.min);
    const exposed = images().filter(img => !start.has(img));
    await change(el.max);
    await change(el.min);
    await change(el.max);
    return { exposed: exposed.length, detached: exposed.filter(img => !img.isConnected).length, total: images().length };
  });
  assert.ok(kept.exposed > 0);
  assert.equal(kept.detached, 0);
  await page.waitForFunction(total => document.querySelectorAll('[data-sheet-cell] img').length < total, kept.total);
});

test('changing columns keeps the same virtual rows around a deep scroll anchor', async t => {
  const items = Array.from({ length: 500 }, (_, i) => image('slide' + i, 'slide' + i, null, '#31675f'));
  const page = await grid(t, items, { width: 1380, deviceScaleFactor: 2 });
  const feed = page.locator('[data-wzyrm-part="feed"]');
  await feed.evaluate(el => el.scrollTop = el.scrollHeight * 0.5);
  const middle = tile(page, 'slide250');
  await middle.evaluate(el => el.scrollIntoView({ block: 'center', behavior: 'instant' }));
  await middle.focus();
  await page.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))));
  const measure = () => middle.evaluate(el => {
    const rect = el.getBoundingClientRect();
    return rect.top + rect.height / 2 - el.closest('[data-wzyrm-part="feed"]').getBoundingClientRect().top;
  });
  const initial = await measure();
  await feed.evaluate(el => {
    window.mountedIds = [];
    const observer = new MutationObserver(records => {
      for (const { addedNodes } of records) for (const node of addedNodes) {
        if (node.dataset?.sheetCell) window.mountedIds.push(node.dataset.itemId);
      }
    });
    observer.observe(el, { subtree: true, childList: true });
    window.stopMonitoring = () => { observer.disconnect(); return window.mountedIds; };
  });
  for (const width of [1150, 940, 800, 740, 1140, 1380]) {
    await page.setViewportSize({ width, height: 790 });
    await page.evaluate(() => new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done))));
    const offset = await measure();
    assert.ok(Math.abs(offset - initial) <= 1, `${width}: ${initial} to ${offset}`);
  }
  const visited = await page.evaluate(() => window.stopMonitoring());
  const distant = visited.filter(id => Math.abs(Number(id.split('slide')[1]) - 250) >= 60);
  assert.deepEqual(distant, []);
  assert.ok(await middle.evaluate(el => el === document.activeElement));
});

test('a long contact sheet keeps focus, ranges and the same photo across window boundaries', async t => {
  const items = Array.from({ length: 160 }, (_, i) => image('take' + i, 'blob' + i, null, '#31675f'));
  const page = await grid(t, items);
  const feed = page.locator('[data-wzyrm-part="feed"]');
  const first = tile(page, 'take0'), last = tile(page, 'take159');
  const inView = async target => target.evaluate(el => {
    const view = el.closest('[data-wzyrm-part="feed"]').getBoundingClientRect();
    const rect = el.getBoundingClientRect();
    return rect.bottom > view.top + 42 && rect.top < view.bottom;
  });
  assert.ok((await visible(page)).length < items.length / 2);
  await first.focus();
  await page.keyboard.press('Shift+End');
  await page.getByText('160 files selected', { exact: true }).waitFor();
  assert.ok(await last.evaluate(el => el === document.activeElement));
  assert.ok(await inView(last));
  await page.keyboard.press('Escape');
  await page.keyboard.press('Home');
  assert.ok(await inView(first));
  await button(page, 'Justified').click();
  await button(page, 'Comfortable').click();
  await feed.evaluate(el => el.scrollTop = el.scrollHeight / 2);
  const middle = tile(page, 'take80');
  await middle.waitFor();
  await middle.focus();
  await button(page, 'Stream').click();
  const card = feed.locator('article[data-item-id="post-take80"]');
  await card.waitFor();
  assert.ok(await inView(card));
  await button(page, 'Grid').click();
  await middle.waitFor();
  assert.ok(await inView(middle));
  await page.getByRole('slider', { name: 'Thumbnail size' }).press('End');
  const gap = await feed.evaluate(async el => {
    const frame = () => new Promise(resolve => requestAnimationFrame(resolve));
    await frame();
    el.scrollTop = 0;
    await frame();
    await frame();
    await frame();
    // Inspect the first fling frame, before the next scroll event can extend the window.
    el.scrollTop = 1024;
    const bottoms = [...el.querySelectorAll('[data-sheet-cell]')].map(tile => tile.getBoundingClientRect().bottom);
    return el.getBoundingClientRect().bottom - Math.max(...bottoms);
  });
  assert.ok(gap <= 1, `Uncovered grid space: ${gap}px`);
});

test('focusing one large gallery keeps the grid windowed while extending a range', async t => {
  const album = post('album', '');
  album.attachments = Array.from({ length: 160 }, (_, i) => ({
    ...image('shot' + i, 'blob' + i, null, '#31675f').attachments[0], item_id: album.id
  }));
  const page = await grid(t, [album]);
  await tile(page, 'shot0').focus();
  assert.ok((await visible(page)).length < album.attachments.length / 2);
  await page.keyboard.press('Shift+End');
  await page.getByText('160 files selected', { exact: true }).waitFor();
  assert.ok(await tile(page, 'shot159').evaluate(el => el === document.activeElement));
  assert.ok((await visible(page)).length < album.attachments.length);
});

test('Grid timeline arrows can step back through dates that share the bottom scroll position', async t => {
  const items = Array.from({ length: 14 }, (_, i) => post('day-' + i, 'Field note ' + i, 28 - i));
  const page = await grid(t, items);
  await page.emulateMedia({ reducedMotion: 'reduce' });
  const rail = page.getByRole('slider', { name: 'Browse by date' });
  const value = () => rail.getAttribute('aria-valuenow');
  const frame = () => page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
  await rail.press('End');
  await frame();
  assert.equal(await value(), '14');
  for (let index = 13; index >= 1; --index) {
    await rail.press('ArrowUp');
    await frame();
    assert.equal(await value(), String(index));
  }
  await rail.press('ArrowDown');
  await frame();
  assert.equal(await value(), '2');
});

test('opening an older compact note reveals that post and Back returns to its Grid', async t => {
  const items = Array.from({ length: 48 }, (_, i) => post('note-' + i, 'Field note ' + i));
  const page = await grid(t, items);
  await button(page, 'Justified').click();
  const tile = page.locator('[data-sheet-cell="note-39"] button');
  await tile.scrollIntoViewIfNeeded();
  await tile.click();
  const row = page.locator('article[data-item-id="note-39"]');
  await row.waitFor();
  assert.ok(await row.evaluate(el => {
    const feed = el.closest('[data-wzyrm-part="feed"]').getBoundingClientRect();
    const box = el.getBoundingClientRect();
    return box.top >= feed.top && box.bottom <= feed.bottom;
  }));
  await page.goBack();
  await page.locator('[data-wzyrm-part="contact-sheet"][data-layout="justified"]').waitFor();
  await tile.waitFor();
});

test('stacks preserve dates and totals, expand inline, and Lightbox follows the displayed order', async t => {
  const page = await grid(t);
  const headcounts = ['6', '1', '1', '1'];
  assert.deepEqual(await counts(page), headcounts);
  await photo(page, 'grid');
  await button(page, 'Stack similar').click();
  const badge = page.locator('[data-stack-size]');
  await badge.waitFor();
  assert.match(await badge.innerText(), /3\s*similar/);
  assert.deepEqual(await counts(page), headcounts);
  assert.deepEqual(await visible(page), ['ridge', 'desk', 'red', 'blue', 'ridge4', 'blue2', 'night']);
  await photo(page, 'stacked');
  await button(page, 'Preview cover ridge.png').click();
  const viewer = lightbox(page);
  for (const name of ['ridge', 'desk', 'red']) {
    if (name !== 'ridge') await page.keyboard.press('ArrowRight');
    await page.getByRole('dialog', { name: name + '.png', exact: true }).waitFor();
  }
  await page.keyboard.press('Escape');
  await viewer.waitFor({ state: 'detached' });
  await tile(page, 'ridge').click();
  const close = button(page, 'Collapse stack');
  await close.waitFor();
  assert.deepEqual((await visible(page)).slice(0, 4), ['ridge', 'ridge2', 'ridge3', 'desk']);
  assert.deepEqual(await counts(page), headcounts);
  await photo(page, 'expanded');
  await page.getByText('Same as 1', { exact: false }).waitFor();
  await button(page, 'Compare cover with ridge2.png').click();
  await button(viewer, 'Exit Compare').waitFor();
  await page.keyboard.press('Escape');
  if (await viewer.isVisible()) await page.keyboard.press('Escape');
  await viewer.waitFor({ state: 'detached' });
  await tile(page, 'ridge').click();
  await viewer.waitFor();
  await page.keyboard.press('ArrowRight');
  await page.getByRole('dialog', { name: 'ridge2.png', exact: true }).waitFor();
  await page.keyboard.press('Escape');
  await close.click();
  await badge.waitFor();
  assert.equal(await page.evaluate(() => document.activeElement.dataset.attachmentId), 'ridge');
  await page.keyboard.press('Enter');
  await close.waitFor();
  await tile(page, 'ridge').hover();
  await page.keyboard.press('ArrowRight');
  assert.equal(await page.evaluate(() => document.activeElement.dataset.attachmentId), 'ridge2');
  await page.keyboard.press('Space');
  await viewer.waitFor();
  assert.equal(await viewer.getAttribute('aria-label'), 'ridge2.png');
  await page.keyboard.press('Escape');
  await viewer.waitFor({ state: 'detached' });
  await page.keyboard.press('Escape');
  await badge.waitFor();
  assert.equal(await page.evaluate(() => document.activeElement.dataset.attachmentId), 'ridge');
  await button(page, 'Stack similar').click();
  assert.deepEqual(await visible(page), examples().map(post => post.attachments[0].id));
});

test('cover, stack, Shift ranges, hidden picks and file drags keep their distinct scopes', async t => {
  const page = await grid(t);
  const cover = tile(page, 'ridge');
  await button(page, 'Stack similar').click();
  assert.equal(await dragData(cover), 'ridge');
  await button(page, 'Select cover ridge.png').click();
  await tile(page, 'desk').click({ modifiers: ['Shift'] });
  assert.equal(await dragData(cover), 'ridge,desk');
  const badge = page.locator('[data-stack-size]');
  await badge.click();
  await button(page, 'Select all in stack').click();
  assert.equal(await dragData(tile(page, 'ridge2')), 'ridge,desk,ridge2,ridge3');
  await button(page, 'Deselect stack').click();
  assert.equal(await dragData(tile(page, 'desk')), 'desk');
  await button(page, 'Select ridge2.png').click();
  await button(page, 'Collapse stack').click();
  await page.locator('[data-stack-selected="1"]').waitFor();
  await photo(page, 'collapsed-picks');
  assert.equal(await dragData(cover), 'ridge');
  await tile(page, 'red').click({ modifiers: ['Shift'] });
  assert.equal(await dragData(cover), 'desk,ridge2,ridge,red');
  await badge.click();
  await tile(page, 'ridge3').click({ modifiers: ['Shift'] });
  assert.equal(await dragData(cover), 'desk,ridge2,ridge,red,ridge3');
  await cover.press('Enter');
  await page.locator('[data-stack-selected="3"]').waitFor();
  await button(page, 'Stack similar').click();
  assert.equal(await page.locator('[data-sheet-cell].selected').count(), 5);
});

test('an empty toggle explains date boundaries and supports checking across dates', async t => {
  const page = await grid(t, [examples()[0], examples()[6]]);
  const toggle = button(page, 'Stack similar');
  await toggle.click();
  await page.getByText('No similar images within each day').waitFor();
  await photo(page, 'no-stacks');
  await toggle.click();
  await page.getByText('Stacking off').waitFor();
  await toggle.click();
  await button(page, 'Check across dates').click();
  assert.deepEqual(await counts(page), []);
  assert.match(await page.locator('[data-stack-size]').innerText(), /2\s*identical/);
  assert.deepEqual(await visible(page), ['ridge']);
  await button(page, 'Group by date').click();
  assert.deepEqual(await visible(page), ['ridge', 'ridge4']);
});

test('Inspector and Remove this file target one image and the remaining stack survives a new cover', async t => {
  const items = examples().slice(0, 4);
  items.splice(2, 0, image('master', 'd', '92a45b6c71a5984c', '#31685d', 13, 1440));
  const page = await grid(t, items);
  await button(page, 'Stack similar').click();
  const menu = async (id, name) => {
    await tile(page, id).click({ button: 'right' });
    await page.getByRole('menuitem', { name, exact: true }).click();
  };
  await menu('master', 'Inspect');
  const inspector = page.locator('[data-wzyrm-part="inspector-drawer"]');
  await inspector.getByText('master.png', { exact: true }).first().waitFor();
  await page.keyboard.press('Escape');
  await inspector.waitFor({ state: 'detached' });
  await menu('master', 'Remove this file');
  await page.locator('[data-stack-size="3"]').waitFor();
  assert.deepEqual(await visible(page), ['ridge', 'desk']);
  await tile(page, 'ridge').click();
  await menu('ridge2', 'Inspect');
  await inspector.getByText('ridge2.png', { exact: true }).first().waitFor();
  await page.keyboard.press('Escape');
  await inspector.waitFor({ state: 'detached' });
  await button(page, 'Select all in stack').click();
  await menu('ridge', 'Remove this file');
  await tile(page, 'ridge').waitFor({ state: 'detached' });
  await button(page, 'Collapse stack').waitFor();
  assert.deepEqual(await visible(page), ['desk', 'ridge2', 'ridge3']);
  assert.equal(await dragData(tile(page, 'ridge2')), 'ridge2,ridge3');
  await menu('ridge3', 'Remove this file');
  await button(page, 'Collapse stack').waitFor({ state: 'detached' });
  assert.deepEqual(await visible(page), ['desk', 'ridge2']);
  assert.equal(await dragData(tile(page, 'ridge2')), 'ridge2');
});

test('stacking checks older thumbnails on demand, ignores stale responses and reuses the result', async t => {
  const items = examples().slice(0, 3);
  const file = items[2].attachments[0];
  const extracted = structuredClone(file);
  file.metadata = { friendly_type: 'PNG', dominant_colors: ['#31685d'] };
  file.thumb_url = file.content_url;
  const first = Promise.withResolvers();
  const requests = [];
  const page = await grid(t, items, { refresh: async attachment => {
    requests.push(attachment.id);
    if (requests.length === 1) await first.promise;
    return extracted;
  } });
  const toggle = button(page, 'Stack similar');
  assert.deepEqual(requests, []);
  const request = page.waitForRequest('**/attachments/ridge2/metadata?refresh=1');
  await toggle.click();
  await request;
  await page.getByText('Checking older images…').waitFor();
  await toggle.click();
  first.resolve();
  assert.equal((await visible(page)).length, 3);
  await toggle.click();
  const badge = page.locator('[data-stack-size="2"]');
  await badge.waitFor();
  await toggle.click();
  await toggle.click();
  await badge.waitFor();
  assert.deepEqual(requests, ['ridge2', 'ridge2']);
  assert.equal(file.metadata.dhash, undefined);
});

test('saved Grid layouts recover stack, grouping, spacing and thumbnail settings after relaunch', async t => {
  const views = [];
  const page = await grid(t, examples(), { views });
  await button(page, 'Justified').click();
  await button(page, 'Comfortable').click();
  const size = page.getByRole('slider', { name: 'Thumbnail size' });
  await size.press('End');
  await button(page, 'Group by date').click();
  await button(page, 'Stack similar').click();
  await page.locator('[data-stack-size="4"]').waitFor();
  await button(page, 'Filter').click();
  await page.getByRole('menuitem', { name: 'Save view' }).click();
  const dialog = page.getByRole('dialog', { name: 'Save view' });
  await dialog.getByLabel('Name').fill('Proofs');
  await button(dialog, 'Save').click();
  await dialog.waitFor({ state: 'hidden' });
  assert.equal(views[0].view_state.stack_duplicates, true);
  await button(page, 'Stack similar').click();
  await button(page, 'Group by date').click();
  await button(page, 'Square').click();
  await button(page, 'Tight').click();
  await size.press('Home');
  await button(page, 'Stream').click();
  await button(page, 'Proofs').click();
  const stack = page.locator('[data-stack-size="4"]');
  await stack.waitFor();
  await page.reload();
  await stack.waitFor();
  assert.equal(await size.inputValue(), '340');
  assert.equal(await button(page, 'Group by date').getAttribute('aria-pressed'), 'false');
  for (const name of ['Justified', 'Comfortable', 'Stack similar']) {
    assert.equal(await button(page, name).getAttribute('aria-pressed'), 'true');
  }
  await stack.click();
  await photo(page, 'saved-view');
  assert.deepEqual((await visible(page)).slice(0, 5), ['ridge', 'ridge2', 'ridge3', 'ridge4', 'desk']);
});

test('opening a stack mid-sheet keeps the group in place and returns focus to its cover', async t => {
  const extras = Array.from({ length: 36 }, (_, i) => image('extra' + i, 'extra' + i, null, '#5d6071'));
  const page = await grid(t, [...extras.slice(0, 14), ...examples().slice(0, 4), ...extras.slice(14)]);
  await button(page, 'Stack similar').click();
  const stack = page.locator('[data-stack-size]');
  const cover = tile(page, 'ridge');
  const viewport = page.locator('[data-wzyrm-part="feed"]');
  for (const layout of ['Square', 'Justified']) {
    await button(page, layout).click();
    await cover.evaluate(el => el.scrollIntoView({ block: 'center' }));
    assert.ok(await viewport.evaluate(el => el.scrollTop > 200));
    const before = await cover.locator('..').boundingBox();
    await stack.click();
    const close = button(page, 'Collapse stack');
    await close.waitFor();
    const open = await close.locator('../..').boundingBox();
    assert.ok(Math.abs(open.y - before.y) < 12, layout + ' expansion shifted by ' + (open.y - before.y));
    await close.click();
    await stack.waitFor();
    const after = await cover.locator('..').boundingBox();
    assert.ok(Math.abs(after.y - before.y) < 2);
    assert.equal(await page.evaluate(() => document.activeElement.dataset.attachmentId), 'ridge');
  }
});

test('a minimum-size Grid Tab Dump keeps the title and tab count intact in both layouts', async t => {
  const dump = post('tabs', 'North Pier reference material and interviews');
  dump.metadata = { kind: 'tab_dump', total_tabs: 24, domains_count: 1, browser: 'Chrome' };
  const page = await grid(t, [dump, ...examples()], { width: 1440, deviceScaleFactor: 2 });
  await page.getByRole('slider', { name: 'Thumbnail size' }).press('Home');
  const card = page.locator('[data-tab-dump-tile="tabs"]');
  for (const mode of ['Square', 'Justified']) {
    await button(page, mode).click();
    await card.hover();
    assert.ok(await card.evaluate(el => {
      const frame = el.getBoundingClientRect();
      const count = [...el.querySelectorAll('div')].find(d => d.textContent.trim().startsWith('24 tabs'));
      const title = el.querySelector('.line-clamp-2');
      return [title, count].every(d => {
        const b = d.getBoundingClientRect();
        return b.height > 0 && b.bottom <= frame.bottom && b.right <= frame.right && b.top >= frame.top;
      }) && el.scrollHeight <= el.clientHeight && count.scrollWidth <= count.clientWidth;
    }), mode);
  }
});

test('offline Grid files keep Retry and Reconnect visible and clickable on compact tiles', async t => {
  const items = [image('cover', 'a', null, '#31675f'), image('copy', 'a', null, '#31675f'),
    image('screen', 'b', null, '#2256a8', 12), image('wide', 'c', null, '#834130', 11)];
  items[2].attachments[0].height = 2300;
  items[3].attachments[0].height = 60;
  const page = await grid(t, items, { width: 940, offlineVolume: 'Studio archive' });
  await page.getByRole('slider', { name: 'Thumbnail size' }).press('Home');
  const offline = id => page.locator(`[data-media-nas-offline="${id}"]`);
  for (const mode of ['Square', 'Justified']) {
    await button(page, mode).click();
    if (mode === 'Justified') await button(page, 'Stack similar').click();
    for (const id of ['cover', 'screen', 'wide']) {
      const panel = offline(id);
      await panel.hover();
      for (const action of ['Reconnect', 'Retry']) {
        assert.ok(await panel.getByRole('button', { name: action }).evaluate(el => {
          const box = el.getBoundingClientRect();
          const tile = el.closest('[data-media-nas-offline]').getBoundingClientRect();
          return box.left >= tile.left && box.right <= tile.right && box.top >= tile.top && box.bottom <= tile.bottom &&
            el.contains(document.elementFromPoint(box.x + box.width / 2, box.y + box.height / 2));
        }), [mode, id, action].join(' '));
      }
    }
  }
  await offline('wide').getByRole('button', { name: 'Retry' }).click();
  await tile(page, 'wide').locator('img').evaluate(img => img.decode());
});

test('compact justified stacks keep controls reachable for tall screenshots and panoramas', async t => {
  const items = [image('tall', 'a', null, '#1a3d4c'), image('wide', 'b', null, '#864837'),
    image('tall2', 'a', null, '#1a3d4c'), image('wide2', 'b', null, '#864837')];
  items.forEach(({ attachments: [file] }) => { file.height = file.id.startsWith('tall') ? 3500 : 45; });
  const page = await grid(t, items, { width: 940 });
  await button(page, 'Justified').click();
  await page.getByRole('slider', { name: 'Thumbnail size' }).press('Home');
  await button(page, 'Stack similar').click();
  await photo(page, 'compact');
  for (const id of ['tall', 'wide']) {
    const cell = tile(page, id).locator('..');
    const bounds = await cell.boundingBox();
    for (const part of ['.check', '.preview-cover', '.stack-badge']) {
      const box = await cell.locator(part).boundingBox();
      assert.ok(box.x >= bounds.x - 1 && box.y >= bounds.y - 1 &&
        box.x + box.width <= bounds.x + bounds.width + 1 && box.y + box.height <= bounds.y + bounds.height + 1,
        id + ' crops ' + part);
    }
    await cell.locator('.stack-badge').click();
    await button(page, 'Collapse stack').click();
  }
});

test('the stack header stays reachable while inspecting the lower rows of a large group', async t => {
  const copies = Array.from({ length: 24 }, (_, i) => image('scan' + i, 'scan', null, '#926340'));
  const page = await grid(t, [...copies, ...examples().slice(4, 6)], { prefs: { theme: 'dark' }, width: 1000 });
  await button(page, 'Stack similar').click();
  await page.locator('[data-stack-size="24"]').click();
  const close = button(page, 'Collapse stack');
  await close.waitFor();
  await tile(page, 'scan14').evaluate(el => el.scrollIntoView({ block: 'center' }));
  await button(page, 'Select scan14.png').click();
  const toolbar = await page.locator('[data-wzyrm-part="contact-sheet-toolbar"]').boundingBox();
  const header = await close.boundingBox();
  assert.ok(header.y >= toolbar.y + toolbar.height && header.y < toolbar.y + toolbar.height + 40);
  await photo(page, 'long-stack-dark');
  await close.click();
  await page.locator('[data-stack-selected="1"]').waitFor();
  assert.equal(await page.evaluate(() => document.activeElement.dataset.attachmentId), 'scan0');
  assert.deepEqual(await visible(page), ['scan0', 'red', 'blue']);
});

test('Markdown renders inert HTML, permits only safe link schemes and keeps a pending URL visible', async t => {
  const raw = '<script>window.ran = true</script> <img src=x onerror="window.ran = true">';
  const ready = 'https://example.test/with_preview';
  const pending = 'https://example.test/processing';
  const url = 'https://example.test/path_to/*resource*/a_(b)';
  const items = [
    { ...post('ready', ready), links: [{ id: 'link', url: ready, domain: 'example.test', title: 'Ready' }] },
    { ...post('pending', pending), links: [{ id: 'waiting', url: pending, domain: 'example.test' }] },
    post('safe', [
      raw, '[bad](javascript:alert(1)) [bad](vbscript:run()) [bad](data:text/html,x)',
      '[**Open**](' + url + ') [Write](mailto:artist@example.test)', url,
      '```html', raw, '```'
    ].join('\n'))
  ];
  const page = await workspace(t, { items });
  const body = page.locator('[data-item-id="safe"] [data-message-body]');
  await body.locator('pre').waitFor();
  assert.equal(await page.evaluate(() => window.ran), undefined);
  assert.equal(await body.locator('script, img, [onerror]').count(), 0);
  assert.equal(await body.locator('pre code').textContent(), raw);
  assert.equal(await body.locator('a strong').innerText(), 'Open');
  assert.deepEqual(await body.locator('a').evaluateAll(links => links.map(a => [a.getAttribute('href'), a.target, a.rel])),
    [url, 'mailto:artist@example.test', url].map(href => [href, '_blank', 'noopener noreferrer']));
  await page.locator('[data-item-id="ready"] [data-link-embed]').waitFor();
  assert.equal(await page.locator('[data-item-id="ready"] [data-message-body]').count(), 0);
  assert.equal(await page.locator('[data-item-id="pending"] [data-message-body] a').innerText(), pending);
});

test('expanded link and Reader share the saved article structure, width and copy actions', async t => {
  const url = 'https://journal.example/takes';
  const title = 'Notes from a room';
  const code = 'function listen() {\n  return take;\n}';
  const body = [
    'The first **recording** starts with a few seconds of silence.', 'Move the [microphone](' + url + '#mic).',
    '## Second take', '- Try again\n- Listen back', '> Make a note.', '```js\n' + code + '\n```',
    '![The studio](https://journal.example/room.jpg)', '[unsafe](javascript:alert(1))',
    ...Array(12).fill('Move back a few feet and record another take.')
  ].join('\n\n');
  const link = {
    id: 'saved', item_id: 'clip', domain: 'journal.example', url, title, image_url: '/fixture/cover',
    article_text: 'Old flattened copy', article_markdown: '# NOTES from a room!\n\n' + body
  };
  const page = await workspace(t, { items: [{ ...post('clip', url), links: [link] }] });
  const card = page.locator('[data-link-embed="saved"]');
  await card.waitFor();
  const collapsed = await card.boundingBox();
  assert.equal(await card.locator('[data-article-body]').count(), 0);
  await button(card, 'Expand').press('Enter');
  const article = card.locator('[data-article-body="inline"]');
  await article.locator('pre').waitFor();
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
  const expanded = await card.boundingBox();
  assert.ok(expanded.y > 0 && expanded.height > 790);
  assert.ok((await article.boundingBox()).width >= expanded.width - 56);
  assert.equal(await card.evaluate(el => el.scrollWidth - el.clientWidth), 0);
  async function checkContent(root) {
    assert.equal(await root.getByText(title, { exact: true }).count(), 1);
    const content = root.locator('[data-article-body]');
    assert.equal(await content.locator('h1, img, script, a[href^="javascript:"]').count(), 0);
    assert.equal(await content.locator('p > strong').innerText(), 'recording');
    assert.equal(await content.locator('h2').innerText(), 'Second take');
    assert.equal(await content.locator('li').count(), 2);
    assert.equal(await content.locator('blockquote').innerText(), 'Make a note.');
    assert.equal(await content.locator('pre code').textContent(), code);
    assert.equal(await content.getByRole('link', { name: 'microphone' }).getAttribute('href'), url + '#mic');
    assert.ok(await content.locator('p + p').first().evaluate(p => parseFloat(getComputedStyle(p).marginTop) > 10));
  }
  await checkContent(card);
  await button(article, 'Copy code').click();
  assert.equal(await page.evaluate(() => window.copied), code);
  await button(card, 'Copy text').click();
  assert.match(await page.evaluate(() => window.copied), /^The first recording starts .*\n\nMove the microphone\.\n\nSecond take/);
  await button(card, 'Reader').click();
  const reader = page.locator('[data-wzyrm-part="reader"]');
  await reader.waitFor();
  await checkContent(reader);
  await button(reader, 'Copy Markdown').click();
  assert.equal(await page.evaluate(() => window.copied), body);
  await page.keyboard.press('Escape');
  await reader.waitFor({ state: 'detached' });
  await button(card, 'Collapse').click();
  assert.equal(await card.locator('[data-article-body]').count(), 0);
  assert.equal((await card.boundingBox()).height, collapsed.height);
});

test('a grouped gallery hover keeps the first line free of floating actions', async t => {
  const gallery = image('gallery', 'proof', null, '#31675f');
  gallery.body = 'Final shortlist for the print wall — choose three crops';
  const page = await workspace(t, { items: [gallery, post('note', 'Reference')], width: 800 });
  const card = page.locator('article[data-grouped][data-item-id="post-gallery"]');
  await card.locator('img').first().hover();
  const tools = await card.locator('.card-actions').boundingBox();
  const text = await card.locator('[data-message-body]').boundingBox();
  assert.ok(tools.y + tools.height <= text.y);
  await card.evaluate(el => {
    const feed = el.closest('[data-wzyrm-part="feed"]');
    feed.style.paddingBottom = '100vh';
    feed.scrollTop += el.getBoundingClientRect().top - feed.getBoundingClientRect().top - 1;
  });
  const imageBox = await card.locator('img').first().boundingBox();
  await page.mouse.move(imageBox.x + 48, imageBox.y + 48);
  const feed = await page.locator('[data-wzyrm-part="feed"]').boundingBox();
  assert.ok(Math.abs((await card.boundingBox()).y - feed.y) < 3);
  await page.waitForFunction(() => {
    const el = document.querySelector('article[data-grouped] .card-actions');
    const rect = el.getBoundingClientRect();
    const body = el.closest('article').querySelector('[data-message-body]').getBoundingClientRect();
    return (rect.bottom <= body.top || rect.top >= body.bottom) && [...el.querySelectorAll('button')].every(b => {
      const r = b.getBoundingClientRect();
      return b.contains(document.elementFromPoint(r.x + r.width / 2, r.y + r.height / 2));
    });
  }, null, { timeout: 1500 });
});

test('a grouped gallery at the feed header keeps every first-row checkbox clickable', async t => {
  const gallery = post('shortlist', 'Final shortlist for the print wall — choose three crops #print');
  gallery.attachments = Array.from({ length: 15 }, (_, i) => ({
    ...image('crop' + i, 'blob' + i, null, '#31675f').attachments[0], item_id: gallery.id
  }));
  const page = await workspace(t, { items: [gallery, post('note', 'Reference')], width: 800 });
  const card = page.locator('article[data-grouped][data-item-id="shortlist"]');
  await card.evaluate(el => {
    const feed = el.closest('[data-wzyrm-part="feed"]');
    feed.style.paddingBottom = '100vh';
    feed.scrollTop += el.getBoundingClientRect().top - feed.getBoundingClientRect().top - 1;
  });
  await card.locator('img').first().hover();
  await button(card, 'Select crop0.png').click();
  await card.locator('img').nth(2).hover();
  for (const i of [1, 2]) {
    const pick = button(card, 'Select crop' + i + '.png');
    const hit = await pick.evaluate(el => {
      const box = el.getBoundingClientRect();
      return document.elementFromPoint(box.x + box.width / 2, box.y + box.height / 2)?.closest('button')?.ariaLabel;
    });
    assert.equal(hit, 'Select crop' + i + '.png');
  }
  await button(card, 'Select crop2.png').click();
  await button(card, 'Deselect crop2.png').waitFor();
  await button(card, 'Deselect crop0.png').waitFor();
  await button(card, 'Pin entire post').waitFor();
});

test('Move requires a separate destination click when the submenu cannot fit beside the trigger', async t => {
  const destinations = ['_', 'commissions-and-research-from-the-north-pier', ...Array.from({ length: 9 }, (_, i) => 'channel-' + i)];
  const page = await workspace(t, { width: 390, destinations, items: [post('note', 'Keep this post here')] });
  const note = page.locator('article[data-item-id="note"]');
  for (const [x, y] of [[366, 600], [20, 600], [366, 90]]) {
    await note.evaluate((el, [clientX, clientY]) => el.dispatchEvent(new MouseEvent('contextmenu',
      { clientX, clientY, button: 2, bubbles: true, cancelable: true })), [x, y]);
    const move = page.getByRole('menuitem', { name: /^Move to/ });
    const box = await move.boundingBox();
    const point = [box.x + 24, box.y + box.height / 2];
    await page.mouse.move(...point);
    await page.mouse.click(...point);
    const submenu = page.locator('[data-wzyrm-context-submenu="move-channel"]');
    await submenu.waitFor();
    const sub = await submenu.boundingBox();
    assert.ok(sub.y + sub.height <= box.y + .5 || sub.y >= box.y + box.height - .5);
    await page.keyboard.press('Escape');
    await submenu.waitFor({ state: 'detached' });
    assert.ok(await move.evaluate(el => document.activeElement === el));
    await page.keyboard.press('Escape');
  }
});

test('a repeated copy in Settings gets a full confirmation interval', async t => {
  const page = await workspace(t, { items: [post('note', 'Test')] });
  await button(page, 'Settings').click();
  const copy = button(page, 'Copy Starter CSS');
  await copy.waitFor();
  await page.clock.install();
  await copy.click();
  await page.clock.fastForward(1100);
  const copied = button(page, 'Template Copied');
  await copied.click();
  await page.clock.fastForward(650);
  assert.ok(await copied.isVisible());
  await page.clock.fastForward(1000);
  assert.ok(await copy.isVisible());
  await copy.click();
  await page.keyboard.press('Escape');
  await button(page, 'Settings').click();
  await copy.waitFor();
  assert.equal(await copied.count(), 0);
});

test('Markdown leaves grouped code selectable and Copy accessible next to the post toolbar', async t => {
  const code = 'let sampleName = "Keys";';
  const items = [post('code', '```ts\n' + code + '\n```'), post('note', 'Two ||separate|| **bold** ||bits||')];
  const page = await workspace(t, { items, desktop: {} });
  const spoiler = button(page, 'Reveal spoiler');
  await spoiler.first().click();
  await page.locator('.revealed').getByText('separate').waitFor();
  assert.equal(await spoiler.count(), 1);
  await spoiler.press('Enter');
  assert.equal(await spoiler.count(), 0);
  const frame = page.locator('main pre code');
  await frame.hover();
  const box = await frame.boundingBox();
  await page.mouse.move(box.x + 1, box.y + box.height / 2);
  await page.mouse.down();
  await page.mouse.move(box.x + box.width - 1, box.y + box.height / 2, { steps: 8 });
  await page.mouse.up();
  assert.equal(await page.evaluate(() => getSelection().toString()), code);
  const copy = button(page, 'Copy code');
  await copy.click();
  assert.equal(await page.evaluate(() => window.copied), code);
  const toolbar = page.locator('[data-item-id="code"] .card-actions');
  const actions = await toolbar.boundingBox();
  const target = await copy.boundingBox();
  assert.equal(await page.locator('article[data-grouped][data-item-id="code"]').count(), 1);
  assert.ok(actions.y + actions.height <= target.y, 'post actions obscure part of Copy');
});

test('Markdown sends only supported external links through the desktop bridge', async t => {
  const email = 'mailto:artist@example.test?subject=Feedback';
  const web = 'https://example.test/first_mix';
  const body = '[Mix](' + web + ') [Mail](' + email + ') [invalid](javascript:run())';
  const page = await workspace(t, { items: [post('links', body)], desktop: {} });
  const anchors = page.locator('main [data-message-body] a');
  await anchors.first().waitFor();
  assert.equal(await anchors.count(), 2);
  await anchors.first().click();
  await anchors.last().click();
  assert.deepEqual(await page.evaluate(() => window.openedUrls), [web, email]);
});
