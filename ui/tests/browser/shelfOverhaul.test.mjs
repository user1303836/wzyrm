import { after, before, test } from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import { createRequire } from 'node:module';
import { readFile } from 'node:fs/promises';
import { join } from 'node:path';
import { setTimeout as delay } from 'node:timers/promises';
import { fileURLToPath } from 'node:url';
import { startHub } from './hub.mjs';
import { shelfEntry } from '../../src/lib/shelf.ts';
import { renderWav } from '../../src/lib/sampler/dsp/renderWav.ts';
import { defaultPatch } from '../../src/lib/sampler/types.ts';

const { chromium } = createRequire(import.meta.url)('playwright');
const { WZYRM_SHELF_SHOTS: shots, CHROMIUM_PATH } = process.env;
const button = (root, name) => root.getByRole('button', { name, exact: true });
const dock = page => page.locator('[data-wzyrm-part="shelf"]');
const tiles = page => dock(page).locator('button.tile');
const stored = page => page.evaluate(() => JSON.parse(localStorage['wzyrm_shelf:' + localStorage.wzyrm_library_id]).entries);
const expectCount = (page, length) => page.waitForFunction(n =>
  JSON.parse(localStorage['wzyrm_shelf:' + localStorage.wzyrm_library_id] || '{}').entries?.length === n, length);
let browser;
const images = [];
before(async () => {
  browser = await chromium.launch({ executablePath: CHROMIUM_PATH });
  for (let i = 1; i <= 10; i++) {
    const url = new URL('../../../site/public/shared/samples/mj-' + String(i).padStart(2, '0') + '.jpg', import.meta.url);
    images.push(new Blob([await readFile(url)], { type: 'image/jpeg' }));
  }
});
after(() => browser?.close());

async function setup(t) {
  const hub = await startHub();
  const context = await browser.newContext({
    baseURL: hub.baseURL, serviceWorkers: 'block', viewport: { width: 1280, height: 816 },
    permissions: ['clipboard-read', 'clipboard-write']
  });
  await context.addInitScript(origin => {
    if (location.origin === origin) localStorage.wzyrm_updates_auto = 'false';
  }, hub.baseURL);
  const errors = [];
  context.on('page', page => {
    page.setDefaultTimeout(6500);
    page.on('pageerror', error => errors.push(error.message));
    page.on('console', msg => { if (msg.type() === 'error') errors.push(msg.location().url + ' ' + msg.text()); });
  });
  t.after(async () => {
    await context.close();
    await hub.close();
    assert.deepEqual(errors, []);
  });

  async function post(path, data) {
    const response = await fetch(hub.baseURL + '/api/v1/' + path, {
      method: 'POST', ...(data instanceof FormData ? { body: data }
        : { body: JSON.stringify(data), headers: { 'Content-Type': 'application/json' } })
    });
    assert.equal(response.status, 201, response.ok ? path : await response.text());
    return response.json();
  }

  async function upload(files, slug = 'general') {
    const data = new FormData();
    for (const [name, blob] of files) data.append('files', blob, name);
    return post('channels/' + slug + '/items', data);
  }

  async function photos(count) {
    const result = [];
    for (let i = 0; i < count; i += 10) {
      const files = Array.from({ length: Math.min(count - i, 10) }, (_, j) =>
        ['Study ' + (i + j + 1) + '.jpg', images[j]]);
      const item = await upload(files);
      result.push(...item.attachments.map(file => shelfEntry(item, file)));
    }
    return result;
  }

  async function open(detached = false) {
    const page = await context.newPage();
    if (detached) await page.setViewportSize({ width: 510, height: 214 });
    await page.goto(detached ? '/?mode=shelf' : '/');
    await page.locator(detached ? '[data-wzyrm-part="shelf-window"]' : 'main textarea').waitFor();
    await page.waitForFunction(() => localStorage.wzyrm_library_id);
    return page;
  }
  return { post, upload, photos, open, context, origin: hub.baseURL, home: hub.home };
}

// Exercise migration from the persisted shelf format, using actual item and attachment IDs.
async function seed(page, entries) {
  await page.evaluate(entries => {
    const key = 'wzyrm_shelf:' + localStorage.wzyrm_library_id;
    const old = JSON.parse(localStorage.getItem(key) || '{}');
    localStorage.setItem(key, JSON.stringify({ ...old, entries, collapsed: false, lastClearedShelf: [] }));
    window.dispatchEvent(new StorageEvent('storage', { key }));
  }, entries);
  await tiles(page).first().waitFor();
}

async function fit(page) {
  const issues = await page.evaluate(() => {
    const shelf = document.querySelector('[data-wzyrm-part="shelf"]');
    const nodes = [document.documentElement, shelf, ...shelf.querySelectorAll('.dock,.toolbar,header,.tools,.pill')];
    return nodes.filter(node => node.scrollWidth > node.clientWidth + 1).map(node =>
      [node.className, node.scrollWidth, node.clientWidth]);
  });
  assert.deepEqual(issues, []);
}

async function capture(page, label, themes = ['light', 'charcoal']) {
  if (!shots) return;
  await page.mouse.move(1, 1);
  for (const theme of themes) {
    await page.evaluate(theme => {
      document.documentElement.dataset.theme = theme;
      document.documentElement.classList.toggle('dark', theme === 'charcoal' || theme === 'dark');
      document.documentElement.style.colorScheme = document.documentElement.classList.contains('dark') ? 'dark' : 'light';
    }, theme);
    await page.waitForTimeout(220);
    await page.screenshot({ path: join(shots, 'shelf-overhaul-' + label + '-' + theme + '.png'), animations: 'disabled' });
  }
}

async function grid(page) {
  await button(page, 'Grid').click();
  const files = page.locator('[data-sheet-cell] [data-attachment-id]');
  await files.first().waitFor();
  return files;
}

test('Shelf collects a Grid selection, wheels the filmstrip and carries the collapsed deck', async t => {
  const { photos, open } = await setup(t);
  await photos(18);
  const page = await open();
  const files = await grid(page);
  await files.first().focus();
  await page.keyboard.press('Shift+End');
  await button(page, 'Keep on Shelf').waitFor();
  await page.keyboard.press('Shift+s');
  await expectCount(page, 18);
  const shelf = dock(page);
  await shelf.locator('.strip').waitFor();
  await page.locator('[data-sheet-cell] [aria-label="On shelf"]').first().waitFor();
  await fit(page);
  if (shots) await page.locator('[data-wzyrm-part="action-toast"]').waitFor({ state: 'hidden' });
  await capture(page, 'dock');
  await tiles(page).first().hover();
  await shelf.getByRole('tooltip').waitFor();
  await page.mouse.wheel(0, 210);
  await page.waitForFunction(() => document.querySelector('.shelf .track').scrollLeft > 0);
  await button(shelf, 'Collapse shelf').click();
  await shelf.locator('.deck').waitFor();
  assert.equal(await shelf.locator('.deck > span').count(), 3);
  await fit(page);
  await capture(page, 'pill');
  assert.equal(await button(shelf, 'Drag All').evaluate(el => {
    const dataTransfer = new DataTransfer();
    el.dispatchEvent(new DragEvent('dragstart', { dataTransfer, bubbles: true }));
    el.dispatchEvent(new DragEvent('dragend', { dataTransfer, bubbles: true }));
    return dataTransfer.getData('application/x-wzyrm-attachment').split(',').length;
  }), 18);
  await page.reload();
  await button(shelf, 'Expand shelf').click();
  await tiles(page).first().waitFor();
  assert.equal((await stored(page)).length, 18);
});

test('Shelf handles pointer and keyboard reorder, Quick Look, single removal and reversible clear', async t => {
  const { photos, open } = await setup(t);
  const entries = await photos(5);
  const page = await open();
  await seed(page, entries);
  const shelf = dock(page);
  const tile = tiles(page);
  await tile.first().dragTo(tile.nth(2));
  await page.waitForFunction(key => document.querySelector('.shelf [data-key]').dataset.key === key, entries[1].key);
  await tile.first().focus();
  await page.keyboard.press('ArrowRight');
  assert.equal(await tile.nth(1).evaluate(el => el === document.activeElement), true);
  await page.keyboard.press('Alt+ArrowRight');
  await page.waitForFunction(key => document.activeElement.closest('[data-key]')?.dataset.key === key &&
    document.querySelectorAll('.shelf [data-key]')[2]?.dataset.key === key, entries[2].key);
  await page.keyboard.press('Space');
  const preview = page.getByRole('dialog', { name: 'Quick preview' });
  await preview.waitFor();
  await page.keyboard.press('Escape');
  await preview.waitFor({ state: 'detached' });
  const order = (await stored(page)).map(entry => entry.key);
  await tile.nth(1).press('Backspace');
  await expectCount(page, 4);
  await page.keyboard.press('Control+z');
  await expectCount(page, 5);
  assert.deepEqual((await stored(page)).map(entry => entry.key), order);
  await button(shelf, 'Browse shelf').click();
  await button(shelf, 'Shelf grid').waitFor();
  await page.keyboard.press('Escape');
  await button(shelf, 'Shelf actions').click();
  await button(page, 'Clear shelf').click();
  await shelf.waitFor({ state: 'detached' });
  await button(page, 'Undo').click();
  await expectCount(page, 5);
  assert.deepEqual((await stored(page)).map(entry => entry.key), order);
});

async function collection(fixture) {
  const { post, photos, upload } = fixture;
  const channel = await post('channels', { name: 'visual', slug: 'visual' });
  const thread = await post('channels/visual/threads', { title: 'Website redesign' });
  const note = await post('channels/general/items', { body: 'Composition notes\nTry a wider crop. Keep the skyline just above the fold.' });
  const link = await post('channels/visual/items', { body: 'https://example.invalid/lookbook' });
  const refs = await upload([['In the garden.jpg', images[2]], ['Midnight.jpg', images[4]]], 'visual');
  const sampleRate = 44100;
  const left = Float32Array.from({ length: sampleRate }, (_, n) => Math.sin(n * .08) * (.12 + .68 * Math.abs(Math.sin(n / 4200))));
  const audio = await upload([['Rhodes 92bpm.wav', new Blob([renderWav({ left, sampleRate }, defaultPatch(1))], { type: 'audio/wav' })]]);
  const long = await upload([['مرجع — Étude.日本語.' + 'landscape-'.repeat(8) + '001.jpg', images[7]]], 'visual');
  const imagesOnly = await photos(12);
  const sound = await (await fixture.context.request.get('/api/v1/items/' + audio.id)).json();
  const entries = [shelfEntry(refs), imagesOnly[0], shelfEntry(note), shelfEntry(sound), imagesOnly[1],
    shelfEntry(long, long.attachments[0]), shelfEntry(link), ...imagesOnly.slice(2)];
  return { entries, channel, thread, note, sound };
}

test('Shelf inspector filters, sorts, selects and sends ordered references to a thread, channel or collection', async t => {
  const fixture = await setup(t);
  const { entries, channel, thread, note } = await collection(fixture);
  const page = await fixture.open();
  await grid(page);
  await seed(page, entries);
  const shelf = dock(page);
  await button(shelf, 'Browse shelf').click();
  await button(shelf, 'Images').waitFor();
  await fit(page);
  assert.ok(await tiles(page).evaluateAll(nodes => nodes[0].offsetTop === nodes[1].offsetTop &&
    nodes[0].getBoundingClientRect().left < nodes[1].getBoundingClientRect().left));
  await button(shelf, 'Audio').click();
  assert.equal(await tiles(page).count(), 1);
  await button(shelf, 'Notes').click();
  assert.equal(await tiles(page).count(), 1);
  await button(shelf, 'All').click();
  const search = shelf.getByRole('searchbox');
  await search.fill('etude');
  assert.equal(await tiles(page).count(), 1);
  await search.fill('');
  const sort = shelf.getByLabel('Sort shelf');
  await sort.selectOption('name');
  const names = await tiles(page).evaluateAll(nodes => nodes.map(el => el.getAttribute('aria-label').slice(8)));
  assert.ok(names.indexOf('Study 2.jpg') >= 0 && names.indexOf('Study 2.jpg') < names.indexOf('Study 10.jpg'), names.join(', '));
  await sort.selectOption('added');
  const check = shelf.getByRole('checkbox');
  await tiles(page).first().hover();
  await check.nth(0).click();
  await check.nth(2).click();
  await button(shelf, 'Drag selected').waitFor();
  await capture(page, 'grid', ['light', 'paper', 'mono', 'dark', 'charcoal']);
  await button(shelf, 'Shelf list').click();
  await fit(page);
  await capture(page, 'list');
  const send = () => shelf.getByRole('button', { name: /^Send to/ }).click();
  const destinations = page.getByRole('dialog', { name: 'Save as Reference' });
  const post = async (name) => {
    const saved = page.waitForResponse(r => /\/channels\/[^/]+\/items$/.test(r.url()) && r.request().method() === 'POST');
    await button(destinations, name).click();
    const result = await (await saved).json();
    await destinations.waitFor({ state: 'detached' });
    return result;
  };
  await send();
  await capture(page, 'send');
  await destinations.getByRole('searchbox').fill('redesign');
  const sent = await post('Send to #visual / Website redesign');
  assert.equal(sent.thread_id, thread.id);
  assert.equal(sent.channel_id, channel.id);
  assert.deepEqual(sent.metadata.shelf_entries.map(row => row.item_id), [entries[0].item.id, note.id]);
  await send();
  const channelPost = await post('Send to #visual');
  assert.equal(channelPost.channel_id, channel.id);
  assert.ok(!channelPost.thread_id);
  assert.equal(channelPost.metadata.shelf_entries.length, entries.length);
  await send();
  await destinations.getByLabel('Optional note').fill('  Homepage references  ');
  await destinations.getByLabel('Destination channel').selectOption(channel.id);
  const saved = await post('Save');
  assert.equal(saved.body, 'Homepage references');
  assert.equal(saved.metadata.kind, 'shelf_collection');
  assert.equal(saved.metadata.shelf_entries[1].attachment_id, entries[1].attachment.id);
  assert.equal((await stored(page)).length, entries.length);
});

test('Shelf copies note text, exports just the selected attachment and reveals its source', async t => {
  const { open, photos, post } = await setup(t);
  const note = await post('channels/general/items', { body: 'A private note for Thursday' });
  const [first, second] = await photos(2);
  const page = await open();
  await seed(page, [shelfEntry(note), first, second]);
  const shelf = dock(page);
  await button(shelf, 'Browse shelf').click();
  await button(shelf, 'Notes').click();
  await button(shelf, 'Copy shelf').click();
  await page.waitForFunction(async text => await navigator.clipboard.readText() === text, note.body);
  await button(shelf, 'Images').click();
  await tiles(page).first().press('x');
  const request = page.waitForRequest('**/api/v1/export/bundle');
  const download = page.waitForEvent('download');
  await button(shelf, 'Export shelf').click();
  assert.deepEqual((await request).postDataJSON().targets, [{ item_id: first.item.id, attachment_id: first.attachment.id }]);
  const zip = await download;
  assert.match(zip.suggestedFilename(), /\.zip$/);
  const bytes = await readFile(await zip.path());
  assert.equal(bytes.subarray(0, 2).toString(), 'PK');
  assert.ok(bytes.includes(Buffer.from(first.attachment.filename)));
  assert.ok(!bytes.includes(Buffer.from(second.attachment.filename)));
  await shelf.getByRole('button', { name: /^Reveal Study 1.jpg/ }).click();
  await button(shelf, 'Browse shelf').waitFor();
  await page.locator('article[data-item-id="' + first.item.id + '"]').waitFor();
});

async function dropFile(page, target, name) {
  const files = await page.evaluateHandle(async name => {
    const transfer = new DataTransfer();
    transfer.items.add(new File([await (await fetch('/icon-512.png')).blob()], name, { type: 'image/png' }));
    return transfer;
  }, name);
  try {
    await target.dispatchEvent('dragover', { dataTransfer: files });
    await page.locator('[data-shelf-drop].over').waitFor();
    await target.dispatchEvent('drop', { dataTransfer: files });
  } finally { await files.dispose(); }
}

test('Shelf collects Grid drags while collapsed, Lightbox and Quick Find shortcuts, and reports duplicates', async t => {
  const { photos, post, open } = await setup(t);
  const entries = await photos(4);
  const note = await post('channels/general/items', { body: 'Unique research marker' });
  const page = await open();
  const card = page.locator('article[data-item-id="' + note.id + '"]');
  await card.click();
  await page.keyboard.press('Shift+s');
  await expectCount(page, 1);
  await page.mouse.move(2, 2);
  await card.evaluate(el => el.blur());
  await card.getByLabel('On shelf').waitFor();
  await page.keyboard.press('Shift+s');
  await page.getByText('Already on shelf', { exact: true }).waitFor();
  const files = await grid(page);
  const shelf = dock(page);
  await button(shelf, 'Collapse shelf').click();
  const file = page.locator('[data-sheet-cell] [data-attachment-id="' + entries[0].attachment.id + '"]');
  await file.dragTo(button(shelf, 'Expand shelf'));
  await expectCount(page, 2);
  assert.equal((await stored(page))[1].key, entries[0].key);
  await files.nth(1).click();
  const lightbox = page.locator('[data-wzyrm-part="lightbox"]');
  await lightbox.waitFor();
  await page.keyboard.press('Shift+s');
  await expectCount(page, 3);
  await button(lightbox, 'Close lightbox').click();
  await page.keyboard.press('Control+k');
  const qf = page.getByRole('dialog', { name: 'Quick Find' });
  const input = qf.getByRole('combobox');
  await input.fill('Study 4');
  await qf.getByRole('option').filter({ hasText: 'Study 4.jpg' }).first().waitFor();
  await input.press('ControlOrMeta+Shift+s');
  await expectCount(page, 4);
  await input.press('Escape');
  await page.locator('[data-sheet-cell] [aria-label="On shelf"]').first().waitFor();
});

test('Shelf fits phone and compact desktop, syncs detached drops, clear, undo and source deletion', async t => {
  const fixture = await setup(t);
  const { entries, note } = await collection(fixture);
  const page = await fixture.open();
  await seed(page, entries);
  const shelf = dock(page);
  for (const width of [760, 390, 320]) {
    await page.setViewportSize({ width, height: 760 });
    await fit(page);
    if (width !== 320) await capture(page, 'compact-' + width, [width === 390 ? 'charcoal' : 'light']);
    await button(shelf, 'Browse shelf').click();
    await button(shelf, 'Shelf list').waitFor();
    await fit(page);
    if (width === 390) await capture(page, 'phone', ['light', 'charcoal']);
    await button(shelf, 'Close shelf browser').click();
  }
  const floating = await fixture.open(true);
  const panel = dock(floating);
  await tiles(floating).first().waitFor();
  await fit(floating);
  await capture(floating, 'detached');
  await panel.getByRole('button', { name: /^Send to/ }).click();
  await floating.getByRole('searchbox').fill('redesign');
  await capture(floating, 'detached-send', ['light']);
  await button(floating, 'Save as Reference').click();
  await floating.getByLabel('Optional note').fill('A second pass');
  await capture(floating, 'detached-save', ['charcoal']);
  assert.ok(await button(floating, 'Save').evaluate(button => button.getBoundingClientRect().bottom <= innerHeight));
  await button(floating, 'Close destinations').click();
  await button(panel, 'Shelf list').click();
  await floating.setViewportSize({ width: 360, height: 186 });
  await fit(floating);
  await capture(floating, 'detached-list', ['charcoal']);
  await button(floating.locator('footer'), 'Clear shelf').click();
  await shelf.waitFor({ state: 'detached' });
  await button(floating, 'Undo').click();
  await tiles(page).first().waitFor();
  await tiles(floating).first().press('Delete');
  await expectCount(page, entries.length - 1);
  await floating.keyboard.press('Control+z');
  await expectCount(page, entries.length);
  await dropFile(floating, panel, 'floating-drop.png');
  await expectCount(page, entries.length + 1);
  await page.bringToFront();
  await dropFile(page, shelf, 'main-drop.png');
  await expectCount(floating, entries.length + 2);
  const rows = await stored(page);
  assert.deepEqual(rows.slice(-2).map(entry => entry.attachment.filename), ['floating-drop.png', 'main-drop.png']);
  const deleted = await page.request.delete('/api/v1/items/' + note.id);
  assert.ok(deleted.ok());
  await expectCount(floating, entries.length + 1);
  assert.ok(!(await stored(page)).some(row => row.item.id === note.id));
});

test('Shelf serializes simultaneous main and detached window edits and restores both in order', async t => {
  const { photos, open } = await setup(t);
  const entries = await photos(5);
  const main = await open();
  await seed(main, entries);
  const panel = await open(true);
  await tiles(panel).nth(2).waitFor();

  // Hold the real per-library lock until both windows have queued their updates.
  await main.evaluate(() => new Promise(held => {
    const key = 'wzyrm_shelf:' + localStorage.wzyrm_library_id;
    void navigator.locks.request(key, () => new Promise(release => {
      window.releaseShelf = release;
      held();
    }));
  }));
  try {
    await Promise.all([tiles(main).first(), tiles(panel).nth(2)].map(tile =>
      tile.dispatchEvent('keydown', { key: 'Delete', bubbles: true, cancelable: true })));
    await main.waitForFunction(async () => {
      const key = 'wzyrm_shelf:' + localStorage.wzyrm_library_id;
      return (await navigator.locks.query()).pending.filter(lock => lock.name === key).length >= 2;
    });
    assert.equal((await stored(main)).length, 5);
  } finally {
    await main.evaluate(() => window.releaseShelf());
  }
  const keys = rows => rows.map(row => row.key);
  await expectCount(main, 3);
  assert.deepEqual(keys(await stored(main)), keys([entries[1], entries[3], entries[4]]));
  await tiles(panel).nth(3).waitFor({ state: 'detached' });
  await tiles(panel).first().press('Control+z');
  await tiles(main).nth(3).waitFor();
  await tiles(main).first().press('Control+z');
  await tiles(panel).nth(4).waitFor();
  assert.deepEqual(keys(await stored(panel)), keys(entries));

  await Promise.all([dropFile(main, dock(main), 'main.png'), dropFile(panel, dock(panel), 'panel.png')]);
  await expectCount(main, 7);
  assert.deepEqual((await stored(panel)).slice(5).map(row => row.attachment.filename).sort(), ['main.png', 'panel.png']);
});

test('Shelf windows a hundred items and reaches both ends by scroll and keyboard', async t => {
  const { photos, open } = await setup(t);
  const rows = await photos(100);
  const page = await open();
  const cells = await grid(page);
  await seed(page, rows);
  const badges = page.locator('[data-sheet-cell] [aria-label="On shelf"]');
  await badges.first().waitFor();
  assert.ok(await badges.count() < 50);
  await page.locator('[data-wzyrm-part="feed"]').evaluate(el => { el.scrollTop = el.scrollHeight; });
  await page.locator('[data-sheet-cell]').last().getByLabel('On shelf').waitFor();
  assert.ok(await badges.count() < 50);
  const shelf = dock(page);
  const track = shelf.locator('.track');
  await shelf.locator('[data-key]').nth(8).waitFor();
  assert.ok(await tiles(page).count() < 25);
  const profile = await track.evaluate(async el => {
    const frame = () => new Promise(requestAnimationFrame);
    const max = el.scrollWidth - el.clientWidth;
    const samples = [];
    let last = await frame();
    for (let i = 1; i <= 60; i++) {
      el.scrollLeft = max * i / 60;
      const time = await frame();
      samples.push(time - last);
      last = time;
    }
    samples.sort((a, b) => a - b);
    return { median: samples[29], p95: samples[56], max: samples[59] };
  });
  t.diagnostic(JSON.stringify(profile));
  assert.ok(profile.p95 < Math.max(52, 3 * profile.median), JSON.stringify(profile));
  await shelf.locator('[data-key="' + rows.at(-1).key + '"]').waitFor();
  assert.ok(await tiles(page).count() < 25);
  await button(shelf, 'Browse shelf').click();
  await button(shelf, 'Shelf grid').waitFor();
  await tiles(page).first().press('End');
  await page.waitForFunction(key => document.activeElement.closest('[data-key]')?.dataset.key === key, rows.at(-1).key);
  assert.ok(await tiles(page).count() < 55);
  await button(shelf, 'Shelf list').click();
  await tiles(page).first().press('End');
  await page.waitForFunction(key => document.activeElement.closest('[data-key]')?.dataset.key === key, rows.at(-1).key);
  assert.ok(await tiles(page).count() < 20);
  await tiles(page).last().press('Home');
  await page.waitForFunction(key => document.activeElement.closest('[data-key]')?.dataset.key === key, rows[0].key);
});

test('Shelf carries references to sidebar destinations without moving or uploading the source post', async t => {
  const { open, photos, post } = await setup(t);
  const channel = await post('channels', { name: 'sketches' });
  const thread = await post('channels/sketches/threads', { title: 'Launch art' });
  const rows = await photos(3);
  const page = await open();
  await seed(page, rows);
  async function drag(source, target) {
    const request = page.waitForResponse(r => r.request().method() === 'POST' &&
      r.url().endsWith('/channels/' + channel.id + '/items/copy'));
    await source.dragTo(target);
    const saved = await (await request).json();
    assert.ok(Array.isArray(saved) && saved.length > 0);
    assert.ok(saved.every(post => post.channel_id === channel.id));
    assert.equal(await page.locator('[data-workspace-drop-active]').count(), 0);
    return saved;
  }
  const sent = await drag(button(dock(page), 'Drag All'), page.locator('[data-channel-drop-slug="sketches"]'));
  assert.deepEqual(sent.map(post => post.attachments?.[0]?.filename), rows.map(row => row.attachment.filename));
  const reply = await drag(tiles(page).first(), page.locator('[data-sidebar-thread]').filter({ hasText: thread.title }));
  assert.equal(reply.length, 1);
  assert.equal(reply[0].thread_id, thread.id);
  assert.equal(reply[0].attachments?.[0]?.filename, rows[0].attachment.filename);
  const original = await (await page.request.get('/api/v1/items/' + rows[0].item.id)).json();
  assert.equal(original.channel_id, rows[0].item.channel_id);
  assert.equal((await stored(page)).length, 3);
});

test('Shelf previews and exports the selected audio interval and drops it when the source disappears', async t => {
  const { open, upload, post, context } = await setup(t);
  const sampleRate = 48000;
  const left = Float32Array.from({ length: sampleRate }, (_, n) => Math.sin(n * .1) * .3);
  const wav = renderWav({ left, sampleRate }, defaultPatch(1));
  const source = await upload([['Room tone.wav', new Blob([wav], { type: 'audio/wav' })]]);
  const original = source.attachments[0];
  const saved = await post('channels/general/items', {
    ref_item_ids: [source.id], ref_relation: 'derived', metadata: {
      derived_kind: 'audio_loop', source_item_id: source.id, source_attachment_id: original.id,
      source_filename: original.filename, start_ms: 100, end_ms: 350
    }
  });
  const cut = await (await context.request.get('/api/v1/items/' + saved.id)).json();
  const page = await open();
  const row = shelfEntry(cut);
  assert.ok(row.region);
  await seed(page, [row]);
  await dock(page).getByText('250 ms', { exact: true }).waitFor();
  await tiles(page).first().press('Space');
  const preview = page.getByRole('dialog', { name: 'Quick preview' });
  const player = preview.locator('audio');
  await player.waitFor({ state: 'attached' });
  await preview.getByRole('group', { name: 'Room tone_slice.wav' }).getByText('250 ms', { exact: true }).waitFor();
  const src = await player.getAttribute('src');
  assert.ok(src.includes(row.region.content_url), src);
  await page.keyboard.press('Escape');
  await preview.waitFor({ state: 'detached' });
  await button(dock(page), 'Shelf actions').click();
  const event = page.waitForEvent('download');
  await button(page, 'Export shelf').click();
  const download = await event;
  assert.ok(download.url().includes(row.region.content_url), download.url());
  const samples = await readFile(await download.path());
  assert.equal(samples.subarray(0, 4).toString(), 'RIFF');
  assert.ok(samples.length > 1000 && samples.length < wav.byteLength / 2);
  assert.ok((await page.request.delete('/api/v1/items/' + source.id)).ok());
  await expectCount(page, 0);
});

test('Shelf never stages a group on hover, cancels brushed tiles and stages only the held tile on desktop', async t => {
  const { photos, open, context } = await setup(t);
  const rows = await photos(8);
  await context.addInitScript(() => {
    if (!location.origin.startsWith('http://127.0.0.1:')) return;
    localStorage.wzyrm_hub_url = location.origin;
    window.prepared = [];
    window.__TAURI__ = { core: { invoke: async (name, args) => {
      if (name === 'get_hub_config') return { url: location.origin };
      if (name === 'prepare_drag_files') {
        window.prepared.push({ eager: args.eager, files: args.items.map(file => file.id) });
        return args.items.map(file => '/' + file.filename);
      }
      return null;
    } } };
  });
  const page = await open();
  await seed(page, rows);
  const grip = button(dock(page), 'Drag All');
  await grip.hover();
  await page.waitForTimeout(320);
  assert.deepEqual(await page.evaluate(() => window.prepared), []);
  const first = tiles(page).first();
  await first.hover();
  await grip.hover();
  await page.waitForTimeout(300);
  assert.deepEqual(await page.evaluate(() => window.prepared), []);
  await first.hover();
  await page.waitForFunction(() => window.prepared.length > 0);
  assert.deepEqual(await page.evaluate(() => window.prepared), [{ eager: true, files: [rows[0].attachment.id] }]);
});

test('Shelf destinations reject a stale cross-window selection and duplicate removal is undoable', async t => {
  const { open, photos } = await setup(t);
  const entries = await photos(11);
  const page = await open();
  await seed(page, entries);
  const panel = await open(true);
  await tiles(panel).first().waitFor();
  await page.bringToFront();
  await button(dock(page), 'Shelf actions').click();
  await button(page, 'Remove 1 duplicate file').click();
  await expectCount(page, 10);
  assert.deepEqual((await stored(page)).map(row => row.key), entries.slice(0, 10).map(row => row.key));
  await button(page, 'Undo').click();
  await expectCount(page, 11);
  await dock(page).getByRole('button', { name: /^Send to/ }).click();
  const dialog = page.getByRole('dialog', { name: 'Save as Reference' });
  await dialog.waitFor();
  await tiles(panel).first().press('Delete');
  await dialog.getByText(/Shelf changed/).waitFor();
  assert.ok(await button(dialog, 'Save').isDisabled());
  assert.ok(await button(dialog, 'Send to #general').isDisabled());
  await button(dialog, 'Close destinations').click();
  await expectCount(page, 10);
});

test('Shelf accepts the first Grid or Stream drag in an empty workspace without affecting the draft', async t => {
  const { photos, open, post } = await setup(t);
  await photos(3);
  const note = await post('channels/general/items', { body: 'Keep the reflections in the water' });
  const page = await open();
  const draft = page.locator('main textarea').first();
  await draft.fill('Unfinished draft');
  const writes = [];
  page.on('request', req => {
    if (req.method() === 'POST' && /\/items$/.test(req.url())) writes.push(req.url());
  });
  const card = page.locator('article[data-item-id="' + note.id + '"]');
  await card.hover();
  async function collect(source) {
    const box = await source.boundingBox();
    await page.mouse.move(box.x + box.width / 2, box.y + box.height / 2);
    await page.mouse.down();
    await page.mouse.move(622, 440, { steps: 12 });
    const zone = page.locator('[data-shelf-drop]');
    await zone.waitFor();
    const rect = await zone.boundingBox();
    await page.mouse.move(rect.x + rect.width / 2, rect.y + rect.height / 2, { steps: 10 });
    await page.locator('[data-shelf-drop].over').waitFor();
    await page.mouse.up();
    await expectCount(page, 1);
    assert.equal(await draft.inputValue(), 'Unfinished draft');
  }
  await collect(card.locator('[data-move-item-grip]'));
  assert.equal((await stored(page))[0].key, 'item:' + note.id);
  await tiles(page).first().press('Delete');
  await dock(page).waitFor({ state: 'detached' });
  const files = await grid(page);
  const id = await files.first().getAttribute('data-attachment-id');
  await collect(files.first());
  assert.equal((await stored(page))[0].key, 'attachment:' + id);
  assert.deepEqual(writes, []);
});

test('Shelf handles remapped collect, range growth and reversal, and reorder with workspace history', async t => {
  const { photos, open, context, origin } = await setup(t);
  await photos(8);
  await context.addInitScript(origin => {
    if (location.origin === origin) localStorage.wzyrm_hotkeys_v1 = JSON.stringify({ add_to_shelf: 'Shift+B' });
  }, origin);
  const page = await open();
  const files = await grid(page);
  await files.first().focus();
  await page.keyboard.press('Shift+End');
  assert.equal(await button(page, 'Keep on Shelf').getAttribute('aria-keyshortcuts'), 'Shift+B');
  await page.keyboard.press('Shift+b');
  await expectCount(page, 8);
  const shelf = dock(page);
  await button(shelf, 'Browse shelf').click();
  await tiles(page).first().focus();
  const picked = shelf.getByRole('checkbox', { checked: true });
  await page.keyboard.press('Shift+ArrowRight');
  await page.keyboard.press('Shift+ArrowRight');
  assert.equal(await picked.count(), 3);
  await page.keyboard.press('Shift+ArrowLeft');
  assert.equal(await picked.count(), 2);
  await page.keyboard.press('Delete');
  await expectCount(page, 6);
  await page.keyboard.press('Control+z');
  await expectCount(page, 8);
  const active = (await stored(page))[1].key;
  await tiles(page).nth(1).press('Alt+ArrowLeft');
  await page.waitForFunction(key => document.querySelector('.shelf [data-key]').dataset.key === key, active);
  await button(shelf, 'Close shelf browser').click();
  await files.first().waitFor();
});

test('Shelf restores individual removals after reload and closes a preview pruned in another window', async t => {
  const { photos, post, open } = await setup(t);
  const note = await post('channels/general/items', { body: 'Temporary reference' });
  const rows = [shelfEntry(note), ...await photos(3)];
  const page = await open();
  await seed(page, rows);
  await tiles(page).nth(1).press('Delete');
  await expectCount(page, 3);
  await tiles(page).nth(1).press('Delete');
  await expectCount(page, 2);
  await page.reload();
  const shelf = dock(page);
  await button(shelf, 'Shelf actions').click();
  await button(page, 'Undo removal').click();
  await expectCount(page, 3);
  await tiles(page).first().press('Control+z');
  await expectCount(page, 4);
  assert.deepEqual((await stored(page)).map(row => row.key), rows.map(row => row.key));
  await tiles(page).first().press('Space');
  const preview = page.getByRole('dialog', { name: 'Quick preview' });
  await preview.waitFor();
  const floating = await open(true);
  await tiles(floating).first().press('Delete');
  await preview.waitFor({ state: 'detached' });
  await expectCount(page, 3);
  await tiles(page).first().press('Control+z');
  await expectCount(floating, 4);
});

test('Shelf in the detached window alone prunes removed threads, channels and stale undo entries', async t => {
  const { post, open } = await setup(t);
  const channel = await post('channels', { name: 'Proofs', slug: 'proofs' });
  const thread = await post('channels/proofs/threads', { title: 'Contact sheets' });
  const a = await post('channels/proofs/items', { body: 'Annotations', thread_id: thread.id });
  const b = await post('channels/proofs/items', { body: 'Key frame' });
  const c = await post('channels/general/items', { body: 'Kept elsewhere' });
  const page = await open();
  await seed(page, [a, b, c].map(item => shelfEntry(item)));
  const floating = await open(true);
  await tiles(floating).first().waitFor();
  await page.close();
  await tiles(floating).nth(1).press('Delete');
  await expectCount(floating, 2);
  assert.ok((await floating.request.delete('/api/v1/threads/' + thread.id)).ok());
  await expectCount(floating, 1);
  assert.ok((await floating.request.delete('/api/v1/channels/' + channel.id)).ok());
  await floating.waitForFunction(() => JSON.parse(localStorage['wzyrm_shelf:' + localStorage.wzyrm_library_id]).history.length === 0);
  assert.deepEqual((await stored(floating)).map(entry => entry.item.id), [c.id]);
});

test('Shelf recognizes a real video poster, bounded waveform, document, link and multi-file post together', async t => {
  const fixture = await setup(t);
  const { home, open, context, upload } = fixture;
  const path = join(home, 'cut.mp4');
  try {
    execFileSync('ffprobe', ['-version'], { timeout: 3000 });
    const image = fileURLToPath(new URL('../../../site/public/shared/samples/mj-06.jpg', import.meta.url));
    execFileSync('ffmpeg', ['-nostdin', '-v', 'error', '-loop', '1', '-i', image,
      '-r', '12', '-t', '2', '-vf', 'scale=480:270:force_original_aspect_ratio=increase,crop=480:270,format=yuv420p',
      '-c:v', 'libx264', '-preset', 'ultrafast', path], { timeout: 10000 });
  } catch (err) {
    if (err.code === 'ENOENT') return t.skip('Requires ffmpeg and ffprobe');
    throw err;
  }
  const movie = await upload([['Opening shot.mp4', new Blob([await readFile(path)], { type: 'video/mp4' })]]);
  const { entries, sound } = await collection(fixture);
  const document = await upload([['Timing cues.txt', new Blob(['Fade in after the downbeat'], { type: 'text/plain' })]], 'visual');
  async function complete(item, ready) {
    for (let i = 0; i < 40; i++) {
      const row = await (await context.request.get('/api/v1/items/' + item.id)).json();
      if (ready(row.attachments[0])) return shelfEntry(row);
      await delay(100);
    }
    assert.fail('Media details did not arrive for ' + item.attachments[0].filename);
  }
  const audio = await complete(sound, file => file.waveform?.length && file.duration_ms);
  const video = await complete(movie, file => file.thumb_url && file.duration_ms);
  const page = await open();
  await grid(page);
  const rows = [entries[0], entries[1], entries[2], audio, video, shelfEntry(document), ...entries.slice(4, -1)];
  const iconRequests = [];
  page.on('request', request => { if (request.url().includes('/api/v1/ext-icons/')) iconRequests.push(request.url()); });
  await seed(page, rows);
  const shelf = dock(page);
  await shelf.locator('.wave path').waitFor();
  await tiles(page).nth(4).hover();
  await shelf.getByRole('tooltip').filter({ hasText: 'Opening shot.mp4' }).waitFor();
  if (shots) await page.screenshot({ path: join(shots, 'shelf-overhaul-hover-light.png'), animations: 'disabled' });
  await button(shelf, 'Browse shelf').click();
  await button(shelf, 'Files').waitFor();
  await fit(page);
  await capture(page, 'mixed');
  for (const [type, title] of [['Video', 'Opening shot.mp4'], ['Audio', 'Rhodes 92bpm.wav'], ['Files', 'Timing cues.txt']]) {
    await button(shelf, type).click();
    assert.equal(await tiles(page).count(), 1);
    assert.equal(await tiles(page).first().getAttribute('aria-label'), 'Preview ' + title);
  }
  await button(shelf, 'Video').click();
  assert.equal(await shelf.locator('.mark').innerText(), '0:02');
  await shelf.locator('.art img').evaluate(img => img.decode());
  await button(shelf, 'Files').click();
  await tiles(page).first().press('Space');
  await page.getByRole('dialog', { name: 'Quick preview' }).locator('[data-file-type-icon="txt"]').waitFor();
  await page.keyboard.press('Escape');
  assert.deepEqual(iconRequests, []);
  await button(shelf, 'All').click();
  await button(shelf, 'Links').click();
  assert.equal(await tiles(page).count(), 1);
  await button(shelf, 'Close shelf browser').click();
  await expectCount(page, 18);
});

test('long destination labels leave Save visible in main and detached Shelf', async t => {
  const { open, photos, post } = await setup(t);
  await post('channels', { name: '資料 日本語 Café — Field recordings from the North Atlantic and photography references' });
  const short = await post('channels', { name: 'Short' });
  const entries = await photos(1);
  const main = await open();
  await seed(main, entries);
  const detached = await open(true);
  await detached.setViewportSize({ width: 480, height: 540 });
  for (const page of [main, detached]) {
    await page.bringToFront();
    await dock(page).getByRole('button', { name: /^Send to/ }).click();
    const dialog = page.getByRole('dialog', { name: 'Save as Reference' });
    await dialog.getByLabel('Destination channel').selectOption(short.id);
    await dialog.getByLabel('Optional note').fill('Keep for tomorrow');
    await page.keyboard.press('Tab');
    await page.keyboard.press('Tab');
    assert.ok(await button(dialog, 'Save').evaluate(el => {
      const form = el.closest('form');
      const box = form.getBoundingClientRect();
      const save = el.getBoundingClientRect();
      return box.left >= 0 && box.right <= innerWidth && form.scrollWidth <= form.clientWidth &&
        save.right <= box.right && el.contains(document.elementFromPoint(save.x + save.width / 2, save.y + save.height / 2));
    }));
    await button(dialog, 'Close destinations').click();
  }
});
