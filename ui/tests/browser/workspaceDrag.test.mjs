import assert from 'node:assert/strict';
import { after, before, test } from 'node:test';
import { createRequire } from 'node:module';
import { readFile } from 'node:fs/promises';
import { join } from 'node:path';
import { startHub } from './hub.mjs';

const { chromium } = createRequire(import.meta.url)('playwright');
let browser;
before(async () => { browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH }); });
after(async () => { await browser?.close(); });

const feed = '[data-wzyrm-part="feed"]';
const tile = '[data-sheet-cell]';
const band = '[data-sheet-marquee]';
const selection = '[aria-label="Selected files actions"]';
const button = (page, name) => page.getByRole('button', { name, exact: true });

async function fixture(t, { count = 12, photos = false, init } = {}) {
  const hub = await startHub();
  const page = await browser.newPage({ baseURL: hub.baseURL, serviceWorkers: 'block', viewport: { width: 1280, height: 830 } });
  const errors = [];
  page.setDefaultTimeout(5000);
  page.on('pageerror', e => errors.push(e.message));
  t.after(async () => {
    await page.close();
    await hub.close();
    assert.deepEqual(errors, []);
  });
  async function post(path, data) {
    const response = await page.request.post('/api/v1/' + path, { data });
    assert.ok(response.ok(), await response.text());
    return response.json();
  }
  await post('channels', { name: 'visual', slug: 'visual' });
  const thread = await post('channels/visual/threads', { title: 'Website-redesign' });
  const form = new FormData();
  const icon = await (await fetch(hub.baseURL + '/icon-192.png')).blob();
  for (let i = 0; i < count; ++i) {
    const file = 'mj-' + String(i % 10 + 1).padStart(2, '0') + '.jpg';
    const image = photos
      ? new Blob([await readFile(new URL('../../../site/public/shared/samples/' + file, import.meta.url))], { type: 'image/jpeg' })
      : icon;
    form.append('files', image, 'reference-' + (i + 1) + (photos ? '.jpg' : '.png'));
  }
  const response = await fetch(hub.baseURL + '/api/v1/channels/visual/items', { method: 'POST', body: form });
  assert.ok(response.ok);
  const source = await response.json();
  if (init) await init(page, post, source);
  await page.goto('/#channel/visual');
  await page.locator('[data-sidebar-thread]').filter({ hasText: 'Website-redesign' }).first().waitFor();
  const items = async (id = thread.id) => (await page.request.get('/api/v1/items?channel=visual' + (id ? '&thread_id=' + id : ''))).json();
  return { page, thread, source, items, post };
}

async function grid(page) {
  await button(page, 'Grid').click();
  await page.locator(tile).first().waitFor();
  await page.locator(feed).evaluate(el => el.scrollTop = 0);
}

async function center(locator) {
  const box = await locator.boundingBox();
  assert.ok(box, String(locator));
  return [box.x + box.width / 2, box.y + box.height / 2];
}

async function startBand(page, from, to, key) {
  if (key) await page.keyboard.down(key);
  await page.mouse.move(...from);
  await page.mouse.down();
  await page.mouse.move(...to, { steps: 4 });
  await page.locator(band).waitFor();
}

async function release(page, key) {
  await page.mouse.up();
  if (key) await page.keyboard.up(key);
  await page.locator(band).waitFor({ state: 'detached' });
}

const picked = page => page.locator(tile + '.selected').evaluateAll(els =>
  els.map(el => el.querySelector('[data-attachment-id]')?.dataset.attachmentId ?? el.dataset.itemId));

test('Grid marquee covers date space, margins, gutters and modified tiles with reversible live selection', async t => {
  const { page } = await fixture(t, { count: 36 });
  await grid(page);
  const cells = page.locator(tile);
  for (const layout of ['Square', 'Justified']) {
    for (const spacing of ['Tight', 'Comfortable']) {
      await button(page, layout).click();
      await button(page, spacing).click();
      await page.locator(feed).evaluate(el => el.scrollTop = 0);
      const [a, b, c] = await cells.evaluateAll(els => els.slice(0, 3).map(el => {
        const { x, y, width, height } = el.getBoundingClientRect();
        return { x, y, right: x + width, mid: [x + width / 2, y + height / 2],
          id: el.querySelector('[data-attachment-id]').dataset.attachmentId };
      }));
      const margin = [a.x - 7, a.y + 8];
      await page.mouse.move(...margin);
      await page.mouse.down();
      await page.mouse.move(margin[0] + 2, margin[1]);
      assert.equal(await page.locator(band).count(), 0);
      await page.mouse.move(...b.mid);
      await page.locator(band).waitFor();
      assert.deepEqual(await picked(page), [a.id, b.id]);
      await release(page);
      assert.match(await page.locator(selection).innerText(), /2 files selected/);

      await startBand(page, [(b.right + c.x) / 2, c.y + 8], c.mid, 'Shift');
      assert.deepEqual(await picked(page), [a.id, b.id, c.id]);
      await release(page, 'Shift');
      for (const key of ['Control', 'Meta']) {
        await startBand(page, a.mid, b.mid, key);
        assert.deepEqual(await picked(page), [c.id]);
        await page.keyboard.press('Escape');
        await release(page, key);
        assert.deepEqual(await picked(page), [a.id, b.id, c.id]);
      }
      await startBand(page, c.mid, b.mid, 'Control');
      await release(page, 'Control');
      assert.deepEqual(await picked(page), [a.id]);
      await startBand(page, b.mid, c.mid, 'Alt');
      await release(page, 'Alt');
      assert.deepEqual(await picked(page), [b.id, c.id]);
      await startBand(page, [c.mid[0], c.y - 10], c.mid);
      await release(page);
      assert.deepEqual(await picked(page), [c.id]);
      await page.mouse.click(...margin);
      assert.deepEqual(await picked(page), []);
      assert.equal(await page.locator('[data-wzyrm-part="lightbox"]').count(), 0);
    }
  }
});

async function assertBandMatchesTiles(page, start, end) {
  await page.waitForFunction(({ start, end }) => [...document.querySelectorAll('[data-sheet-cell]')].every(el => {
    const r = el.getBoundingClientRect();
    const inside = r.right > start[0] && r.left < end[0] && r.bottom > start[1] && r.top < end[1];
    return el.classList.contains('selected') === inside;
  }), { start, end }, { timeout: 2000 });
}

test('a stationary marquee follows a repacked row even when the canvas stays the same size', async t => {
  const { page } = await fixture(t, { count: 6 });
  await grid(page);
  const cell = page.locator(tile).first();
  const first = await cell.boundingBox();
  const from = [first.x - 6, first.y + 5], to = [first.x + 512, first.y + 58];
  await startBand(page, from, to);
  await assertBandMatchesTiles(page, from, to);
  const initial = await picked(page);
  await page.getByRole('slider', { name: 'Thumbnail size' }).evaluate(el => {
    el.value = '110';
    el.dispatchEvent(new Event('input', { bubbles: true }));
  });
  await page.waitForFunction(w => document.querySelector('[data-sheet-cell]').getBoundingClientRect().width < w, first.width);
  await assertBandMatchesTiles(page, from, to);
  const repacked = await picked(page);
  assert.ok(repacked.length > initial.length);
  await release(page);
  assert.deepEqual(await picked(page), repacked);
});

test('Grid edge scroll extends and retracts the same content-coordinate marquee across screens', async t => {
  const { page } = await fixture(t, { count: 84 });
  await grid(page);
  const a = await page.locator(tile).first().boundingBox();
  const box = await page.locator(feed).boundingBox();
  const x = box.x + box.width - 30;
  await startBand(page, [a.x - 4, a.y + 6], [x, box.y + box.height - 2]);
  await page.waitForFunction(sel => {
    const el = document.querySelector(sel);
    return el.scrollTop > 1.25 * el.clientHeight;
  }, feed);
  const count = (await picked(page)).length;
  assert.ok(count > 12);
  await page.mouse.move(x, box.y + 44);
  await page.waitForFunction(sel => document.querySelector(sel).scrollTop === 0, feed);
  assert.ok((await picked(page)).length < count);
  await page.keyboard.press('Escape');
  await release(page);
  assert.deepEqual(await picked(page), []);
});

const shelf = '[data-wzyrm-part="shelf"]';
const drawer = '[data-wzyrm-part="thread-drawer"]';
const preview = '[data-drag-preview]';
const channel = (page, slug) => page.locator('[data-channel-drop-slug="' + slug + '"]').first();
const website = page => page.locator('[data-thread-drop-id]').filter({ hasText: 'Website-redesign' }).first();
const toast = '[data-wzyrm-part="action-toast"]';

async function hoverDrop(page, from, to, action = 'add') {
  await from.scrollIntoViewIfNeeded();
  const [x, y] = await center(from);
  await page.mouse.move(x, y);
  await page.mouse.down();
  await page.mouse.move(x + 12, y - 42, { steps: 3 });
  await page.locator(preview).waitFor();
  await page.mouse.move(...await center(to), { steps: 6 });
  await page.mouse.move(...await center(to));
  await page.locator('[data-workspace-drop-active="' + action + '"]').first().waitFor();
  assert.equal(await to.getAttribute('data-workspace-drop-active'), action);
}

async function dropCopies(page, target, count) {
  const response = page.waitForResponse(res => res.url().endsWith('/items/copy'));
  await page.mouse.up();
  const res = await response;
  assert.equal(res.status(), 201, await res.text());
  const copies = await res.json();
  assert.equal(copies.length, count);
  assert.ok(copies.every(post => post.refs.some(ref => ref.relation === 'copy')));
  await page.locator(toast).filter({ hasText: 'Added ' + count }).waitFor();
  if (await target.count()) assert.equal(await target.getAttribute('data-workspace-drop-active'), null);
  assert.equal(await page.locator(preview).count(), 0);
  return copies;
}

async function undoDrop(page) {
  const response = page.waitForResponse(res => res.url().endsWith('/items/batch'));
  await page.locator(toast).getByRole('button', { name: 'Undo' }).click();
  assert.equal((await response).status(), 200);
  await page.locator(toast).filter({ hasText: 'Undone' }).waitFor();
}

async function selectRow(page, count = 3) {
  const cells = page.locator(tile);
  const a = await cells.first().boundingBox();
  await startBand(page, [a.x - 6, a.y + 4], await center(cells.nth(count - 1)));
  assert.equal((await picked(page)).length, count);
  await release(page);
}

test('Grid sends just the unselected tile or every marquee pick, and the button offers the same named thread', async t => {
  const { page, source, items } = await fixture(t);
  await grid(page);
  await selectRow(page);
  const target = website(page);
  const files = page.locator(tile + ' [data-attachment-id]');
  await hoverDrop(page, files.nth(3), target);
  assert.match(await page.locator(preview).innerText(), /Add 1 item to Website-redesign/);
  const [single] = await dropCopies(page, target, 1);
  assert.deepEqual(single.attachments.map(file => file.filename), [source.attachments[3].filename]);
  assert.equal((await picked(page)).length, 3);
  await hoverDrop(page, files.nth(1), target);
  assert.equal(await page.locator('[data-drag-preview-count]').innerText(), '3');
  assert.match(await page.locator(preview).innerText(), /Add 3 items to Website-redesign/);
  const batch = await dropCopies(page, target, 3);
  assert.deepEqual(batch.map(post => post.attachments[0].filename), source.attachments.slice(0, 3).map(f => f.filename));
  assert.equal((await items()).length, 4);
  assert.equal((await items(null))[0].attachments.length, 12);
  await undoDrop(page);
  assert.deepEqual((await items()).map(post => post.id), [single.id]);
  await button(page, 'Add to Thread').click();
  await page.getByRole('menuitem', { name: /Website-redesign/ }).click();
  await page.locator(toast).filter({ hasText: 'Added 3' }).waitFor();
  assert.equal((await items()).length, 4);
});

test('Grid to empty Shelf, Shelf batch and single thumbnail to thread and channel, with isolated Undo', async t => {
  const { page, source, items } = await fixture(t);
  await grid(page);
  await selectRow(page, 5);
  await hoverDrop(page, page.locator(tile + ' [data-attachment-id]').first(), page.locator('[data-empty-shelf-drop]'), 'keep');
  await page.mouse.up();
  const handle = button(page, 'Drag All');
  await handle.waitFor();
  assert.match(await handle.innerText(), /Shelf\s+5/);
  const target = website(page);
  await hoverDrop(page, handle, target);
  assert.match(await page.locator(preview).innerText(), /Add 5 items to Website-redesign/);
  const copies = await dropCopies(page, target, 5);
  assert.ok(copies.every(post => post.refs[0].target_item_id === source.id));
  assert.equal((await items()).length, 5);
  assert.deepEqual((await items(null)).map(post => post.id), [source.id]);
  await target.click();
  await page.locator('[data-thread-drop-id][aria-current="page"]').first().waitFor();
  await grid(page);
  await page.locator(tile).nth(4).waitFor();
  assert.equal(await page.locator(tile).count(), 5);
  await button(page, 'Stream').click();
  await page.locator('main article').nth(4).waitFor();
  assert.equal(await page.locator('main article [data-preview-id]').count(), 5);
  await undoDrop(page);
  assert.equal((await items()).length, 0);
  await page.locator('main article').first().waitFor({ state: 'detached' });
  assert.equal((await items(null))[0].attachments.length, 12);
  const picked = page.locator(shelf + ' button.tile').nth(1);
  await hoverDrop(page, picked, target);
  const [one] = await dropCopies(page, target, 1);
  assert.equal(one.attachments[0].filename, source.attachments[1].filename);
  const other = channel(page, 'general');
  await hoverDrop(page, handle, other);
  assert.match(await page.locator(preview).innerText(), /Add 5 items to #general/);
  const added = await dropCopies(page, other, 5);
  assert.ok(added.every(post => !post.thread_id && post.channel_slug === 'general'));
  assert.equal((await items(null))[0].attachments.length, 12);
  assert.equal(await page.locator(shelf + ' button.tile').count(), 5);
});

test('Stream keeps card, individual attachment and multi-selection scope distinct, including channel moves', async t => {
  const { page, source, items } = await fixture(t, { count: 4 });
  const article = page.locator('main article[data-item-id="' + source.id + '"]');
  const target = website(page);
  await article.hover();
  const grip = article.locator('[data-move-item-grip]');
  await hoverDrop(page, grip, target);
  const [card] = await dropCopies(page, target, 1);
  assert.equal(card.attachments.length, 4);
  const files = article.locator('[data-preview-id]');
  await hoverDrop(page, files.nth(2), target);
  const [one] = await dropCopies(page, target, 1);
  assert.deepEqual(one.attachments.map(a => a.filename), [source.attachments[2].filename]);
  for (const file of source.attachments.slice(0, 2)) await button(page, 'Select ' + file.filename).click();
  await hoverDrop(page, files.first(), target);
  const copies = await dropCopies(page, target, 2);
  assert.deepEqual(copies.map(post => post.attachments[0].filename), source.attachments.slice(0, 2).map(file => file.filename));
  assert.equal((await items()).length, 4);
  assert.deepEqual((await items(null)).map(post => post.id), [source.id]);
  await button(page, 'Clear selection').click();
  await article.hover();
  await hoverDrop(page, grip, channel(page, 'general'), 'move');
  assert.match(await page.locator(preview).innerText(), /Move to #general/);
  await page.mouse.up();
  await article.waitFor({ state: 'detached' });
  assert.equal((await items(null)).length, 0);
  await page.locator(toast).getByRole('button', { name: 'Undo' }).click();
  await article.waitFor();
  assert.equal((await items(null))[0].attachments.length, 4);
});

test('dropping onto an empty reply drawer creates the thread once and immediately renders the new replies', async t => {
  const { page, items } = await fixture(t, {
    count: 3, init: (_page, post) => post('channels/visual/items', { body: 'Review candidates' })
  });
  const parent = page.locator('main article').filter({ hasText: 'Review candidates' });
  await parent.hover();
  await parent.getByRole('button', { name: 'More', exact: true }).click();
  await page.getByRole('menuitem', { name: 'Reply', exact: true }).click();
  const target = page.locator(drawer);
  await target.waitFor();
  const file = page.locator('main article [data-preview-id]').first();
  await hoverDrop(page, file, target);
  const [copy] = await dropCopies(page, target, 1);
  assert.ok(copy.thread_id);
  await target.locator('[data-item-id="' + copy.id + '"]').waitFor();
  await hoverDrop(page, file, target);
  const [again] = await dropCopies(page, target, 1);
  assert.equal(again.thread_id, copy.thread_id);
  assert.equal((await items(copy.thread_id)).length, 2);
  await undoDrop(page);
  assert.equal((await items(copy.thread_id)).length, 1);
  assert.equal((await items(null)).length, 2);
});

async function desktop(page) {
  await page.addInitScript(() => {
    localStorage.wzyrm_hub_url = location.origin;
    window.exports = [];
    window.staging = Promise.withResolvers();
    window.__TAURI__ = { core: { invoke: async (name, args) => {
      if (name === 'get_hub_config') return { url: location.origin };
      if (name === 'prepare_drag_files') {
        await window.staging.promise;
        return args.items.map(file => '/' + file.filename);
      }
      if (name === 'start_native_drag') window.exports.push(args.paths);
      return null;
    } } };
  });
}

test('desktop pointer capture routes Grid and Shelf internally, cancels an edge handoff on return and exports at all edges', async t => {
  const { page, source, items } = await fixture(t, { count: 6, init: desktop });
  await grid(page);
  await selectRow(page, 3);
  const file = page.locator(tile + ' [data-attachment-id]').nth(1);
  const target = website(page);
  await hoverDrop(page, file, target);
  await page.mouse.move(0, 150);
  await page.mouse.move(...await center(target));
  await page.evaluate(() => window.staging.resolve());
  await dropCopies(page, target, 3);
  assert.deepEqual(await page.evaluate(() => window.exports), []);
  await button(page, 'Keep on Shelf').click();
  const handle = button(page, 'Drag All');
  await hoverDrop(page, handle, target);
  await dropCopies(page, target, 3);
  const thumbnail = page.locator(shelf + ' button.tile').first();
  await hoverDrop(page, thumbnail, target);
  await dropCopies(page, target, 1);
  await hoverDrop(page, handle, target);
  await page.keyboard.press('Escape');
  await page.mouse.up();
  assert.equal(await page.locator(preview).count(), 0);
  assert.equal((await items()).length, 7);
  assert.deepEqual(await page.evaluate(() => window.exports), []);
  const all = source.attachments.slice(0, 3).map(f => '/' + f.filename);
  for (const [from, point, expected] of [
    [file, [-15, 200], [all[1]]], [handle, [800, 1], all],
    [thumbnail, [850, 855], [all[0]]], [handle, [1279, 340], all]
  ]) {
    const [x, y] = await center(from);
    await page.mouse.move(x, y);
    await page.mouse.down();
    await page.mouse.move(x, y - 65, { steps: 4 });
    await page.locator(preview).waitFor();
    assert.deepEqual(await page.evaluate(() => window.exports), []);
    await page.mouse.move(...point);
    await page.waitForFunction(() => window.exports.length === 1);
    await page.mouse.up();
    assert.deepEqual(await page.evaluate(() => window.exports.splice(0)), [expected]);
    assert.equal(await page.locator(preview).count(), 0);
  }
  assert.equal((await items()).length, 7);
});

test('sidebar dwell reveals a folded category only during the gesture and the newly visible thread accepts the drop', async t => {
  const { page } = await fixture(t, { count: 2, init: async (page, post) => {
    const category = await post('categories', { name: 'Projects' });
    for (const [path, data] of [['channels/notes', { category_id: category.id }], ['categories/' + category.id, { collapsed: true }]]) {
      const response = await page.request.patch('/api/v1/' + path, { data });
      assert.ok(response.ok());
    }
    await post('channels/notes/threads', { title: 'Typography' });
  } });
  const thread = page.locator('[data-thread-drop-id]').filter({ hasText: 'Typography' });
  assert.equal(await thread.count(), 0);
  await grid(page);
  await page.mouse.move(...await center(page.locator(tile).first()));
  await page.mouse.down();
  const folded = button(page, 'Projects');
  await page.mouse.move(...await center(folded), { steps: 6 });
  await page.mouse.move(...await center(folded));
  await thread.waitFor();
  await page.mouse.move(...await center(thread), { steps: 4 });
  await page.mouse.move(...await center(thread));
  await page.locator('[data-thread-drop-id][data-workspace-drop-active]').waitFor();
  const [copy] = await dropCopies(page, thread, 1);
  assert.equal(copy.channel_slug, 'notes');
  assert.ok(copy.thread_id);
  await thread.waitFor({ state: 'detached' });
  assert.equal(await folded.getAttribute('aria-expanded'), 'false');
});

test('a desktop drag from a quoted image adds only the original file to the thread', async t => {
  const { page, source, items } = await fixture(t, { count: 3, init: async (page, post, original) => {
    await desktop(page);
    await post('channels/visual/items', { body: 'See this reference', ref_item_ids: [original.id] });
  } });
  const quote = page.locator('main article').filter({ hasText: 'See this reference' });
  const thumb = quote.getByRole('button', { name: 'Preview ' + source.attachments[0].filename, exact: true });
  const target = website(page);
  await hoverDrop(page, thumb, target);
  const [copy] = await dropCopies(page, target, 1);
  assert.deepEqual(copy.attachments.map(file => file.filename), [source.attachments[0].filename]);
  assert.ok(copy.refs.some(ref => ref.target_item_id === source.id && ref.relation === 'copy'));
  assert.equal((await items(null)).length, 2);
  assert.deepEqual(await page.evaluate(() => window.exports), []);
});

test('a copied file can be tagged in Inspector and exported from Lightbox without changing the source', async t => {
  const { page, source, items } = await fixture(t, { count: 3, init: desktop });
  await page.evaluate(() => window.staging.resolve());
  const original = source.attachments[1];
  const target = website(page);
  const card = page.locator('main article[data-item-id="' + source.id + '"]');
  await card.hover();
  await hoverDrop(page, card.locator('[data-move-item-grip]'), target);
  const [post] = await dropCopies(page, target, 1);
  const copy = post.attachments[1];
  assert.equal(copy.blob_hash, original.blob_hash);
  assert.notEqual(copy.id, original.id);
  await target.click();
  await button(page, 'Stream').click();
  const image = page.locator('main article[data-item-id="' + post.id + '"]').getByAltText(original.filename);
  await image.click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'Tag this file', exact: true }).click();
  const inspector = page.locator('[data-wzyrm-part="inspector-drawer"]');
  const input = inspector.getByRole('group', { name: 'This file' }).getByRole('textbox', { name: 'Tag name' });
  await input.fill('reference');
  await input.press('Enter');
  await inspector.getByText('reference', { exact: true }).waitFor();
  await input.press('Escape');
  const [updated] = await items();
  assert.deepEqual(updated.attachments.filter(file => file.tags?.some(tag => tag.name === 'reference')).map(file => file.id), [copy.id]);
  assert.ok((await items(null))[0].attachments.every(file => !file.tags?.length));
  await inspector.getByAltText(original.filename).click();
  const viewer = page.locator('[data-wzyrm-part="lightbox"]');
  const canvas = viewer.locator('[data-pane="A"] img').first();
  await canvas.hover();
  const [x, y] = await center(canvas);
  await page.mouse.down();
  await page.mouse.move(x + 28, y);
  await page.waitForFunction(() => window.exports.length);
  await page.mouse.up();
  assert.deepEqual(await page.evaluate(() => window.exports), [['/' + original.filename]]);
});

test('holding a Grid selection on a visible sidebar thread keeps the intended destination', async t => {
  const { page, thread } = await fixture(t, { init: async (page, post) => {
    for (let i = 0; i < 14; i++) await post('channels', { name: 'Room ' + i });
  } });
  await grid(page);
  await selectRow(page);
  const target = website(page);
  const rail = page.locator('[data-workspace-rail]');
  const [, y] = await center(target);
  const box = await rail.boundingBox();
  await rail.evaluate((el, height) => { el.style.flex = '0 0 ' + height + 'px'; }, y - box.y + 49);
  assert.ok(await rail.evaluate(el => el.scrollHeight > el.clientHeight));
  await hoverDrop(page, page.locator(tile + ' [data-attachment-id]').nth(1), target);
  await page.waitForTimeout(300);
  assert.equal(await target.getAttribute('data-workspace-drop-active'), 'add');
  const batch = await dropCopies(page, target, 3);
  assert.ok(batch.every(item => item.thread_id === thread.id));
});

test('holding a desktop post at either rail edge scrolls without a DOM hit test or new input', async t => {
  const { page } = await fixture(t, { count: 2, init: async (page, post) => {
    await desktop(page);
    for (let i = 0; i < 22; i++) await post('channels', { name: 'Room ' + i });
  } });
  const rail = page.locator('[data-workspace-rail]');
  await rail.evaluate(el => el.scrollTop = 0);
  const box = await rail.boundingBox();
  const x = box.x + 65;
  await page.locator('main article').first().hover();
  await page.mouse.move(...await center(page.locator('main [data-move-item-grip]').first()));
  await page.mouse.down();
  await page.evaluate(() => {
    window.hitQueries = 0;
    for (const key of ['elementFromPoint', 'elementsFromPoint']) {
      const find = document[key].bind(document);
      document[key] = (...args) => { window.hitQueries++; return find(...args); };
    }
  });
  await page.mouse.move(x, box.y + box.height - 2, { steps: 8 });
  await page.waitForFunction(() => document.querySelector('[data-workspace-rail]').scrollTop > 80);
  await page.evaluate(() => {
    window.rowMeasures = 0;
    const measure = Element.prototype.getBoundingClientRect;
    Element.prototype.getBoundingClientRect = function () {
      if (this.matches('[data-channel-drop-id]')) window.rowMeasures++;
      return measure.call(this);
    };
  });
  await page.waitForFunction(() => document.querySelector('[data-workspace-rail]').scrollTop > 290);
  assert.equal(await page.evaluate(() => window.rowMeasures), 0);
  await page.mouse.move(x, box.y + 2);
  await page.waitForFunction(() => document.querySelector('[data-workspace-rail]').scrollTop === 0);
  assert.equal(await page.evaluate(() => window.hitQueries), 0);
  await page.keyboard.press('Escape');
  await page.mouse.up();
  assert.equal(await page.locator('[data-workspace-drop-active]').count(), 0);
  assert.equal(await page.locator(preview).count(), 0);
});

test('a held desktop drag scrolls the feed and then only the open drawer', async t => {
  const { page, source } = await fixture(t, { count: 42, init: async (page, post, original) => {
    await desktop(page);
    const parent = await post('channels/visual/items', { body: 'Review references' });
    const replies = await post('channels/visual/threads', { title: 'Review', parent_item_id: parent.id });
    await post('channels/visual/items/copy', {
      thread_id: replies.id,
      entries: original.attachments.slice(0, 8).map(file => ({ item_id: original.id, attachment_id: file.id }))
    });
  } });
  const parent = page.locator('main article').filter({ hasText: 'Review references' });
  await parent.hover();
  await parent.getByRole('button', { name: 'More', exact: true }).click();
  await page.getByRole('menuitem', { name: 'Reply', exact: true }).click();
  const target = page.locator(drawer);
  await target.locator('article').nth(8).waitFor();
  await grid(page);
  const replies = '[data-drawer-scroll]';
  await page.locator(replies).evaluate(el => el.scrollTop = 0);
  const file = page.locator(tile + ' [data-attachment-id]').first();
  await page.mouse.move(...await center(file));
  await page.mouse.down();
  const seek = async sel => {
    const box = await page.locator(sel).boundingBox();
    await page.mouse.move(box.x + box.width / 2, box.y + box.height - 3, { steps: 4 });
    await page.waitForFunction(key => document.querySelector(key).scrollTop > 95, sel);
  };
  await seek(feed);
  await seek(replies);
  const scroll = () => page.locator(feed).evaluate(el => el.scrollTop);
  const stopped = await scroll();
  await page.waitForFunction(sel => document.querySelector(sel).scrollTop > 245, replies);
  assert.equal(await scroll(), stopped);
  const [copy] = await dropCopies(page, target, 1);
  assert.equal(copy.attachments[0].filename, source.attachments[0].filename);
  assert.deepEqual(await page.evaluate(() => window.exports), []);
});

test('Grid note and media selections keep the post body, file scope and independent provenance', async t => {
  const { page, source, items } = await fixture(t, { count: 4, init: (_page, post) =>
    post('channels/visual/items', { body: 'Use the winter palette for the homepage' }) });
  await grid(page);
  await selectRow(page, 2);
  assert.match(await page.locator(selection).innerText(), /2 items selected/);
  const note = page.locator(tile).filter({ hasText: 'winter palette' });
  await hoverDrop(page, note, website(page));
  const copies = await dropCopies(page, website(page), 2);
  assert.equal(copies.filter(post => post.body.includes('winter palette')).length, 1);
  assert.deepEqual(copies.flatMap(post => post.attachments ?? []).map(file => file.filename), [source.attachments[0].filename]);
  assert.equal(new Set(copies.map(post => post.refs[0].target_item_id)).size, 2);
  assert.equal((await items(null)).length, 2);
});

test('desktop Stream header and post grip keep the whole post inside, or export every file at the edge', async t => {
  const { page, source, items } = await fixture(t, { count: 3, init: desktop });
  await page.evaluate(() => window.staging.resolve());
  const card = page.locator('main article[data-item-id="' + source.id + '"]');
  await card.hover();
  const target = website(page);
  const header = card.locator('[data-capture-meta]');
  await hoverDrop(page, header, target);
  const [post] = await dropCopies(page, target, 1);
  assert.deepEqual(post.attachments.map(f => f.filename), source.attachments.map(f => f.filename));
  assert.equal((await items(null))[0].id, source.id);
  assert.deepEqual(await page.evaluate(() => window.exports), []);

  await card.hover();
  const grip = card.locator('[data-move-item-grip]');
  await hoverDrop(page, grip, target);
  await page.mouse.move(1279, 380);
  await page.waitForFunction(() => window.exports.length === 1);
  await page.mouse.up();
  assert.deepEqual(await page.evaluate(() => window.exports[0]), source.attachments.map(f => '/' + f.filename));
  assert.equal((await items()).length, 1);
});

test('Grid selection and individual Stream files add to channels without moving the containing post', async t => {
  const { page, source, items } = await fixture(t, { count: 5 });
  const channelRow = channel(page, 'general');
  await grid(page);
  await selectRow(page);
  const selected = page.locator(tile + ' [data-attachment-id]').first();
  await hoverDrop(page, selected, channelRow);
  const copies = await dropCopies(page, channelRow, 3);
  assert.deepEqual(copies.map(it => it.attachments[0].filename), source.attachments.slice(0,3).map(f => f.filename));
  assert.ok(copies.every(it => it.channel_slug === 'general' && !it.thread_id));
  await undoDrop(page);
  await button(page, 'Clear selection').click();
  await button(page, 'Stream').click();
  await hoverDrop(page, page.locator('main article [data-preview-id]').nth(2), channelRow);
  const [one] = await dropCopies(page, channelRow, 1);
  assert.deepEqual(one.attachments.map(f => f.filename), [source.attachments[2].filename]);
  assert.equal((await items(null))[0].attachments.length, 5);
  assert.equal((await items()).length, 0);
});

test('Shelf batch and Grid both target the open drawer, including its first reply', async t => {
  const { page, items } = await fixture(t, {
    count: 4, init: (_page, post) => post('channels/visual/items', { body: 'Design direction' })
  });
  const files = page.locator('main article [data-preview-id]');
  for (let i = 0; i < 2; i++) await files.nth(i).click({ modifiers: ['Meta'] });
  await button(page, 'Keep on Shelf').click();
  const parent = page.locator('main article').filter({ hasText: 'Design direction' });
  await parent.hover();
  await parent.getByRole('button', { name: 'More', exact: true }).click();
  await page.getByRole('menuitem', { name: 'Reply', exact: true }).click();
  const target = page.locator(drawer);
  await target.waitFor();
  await hoverDrop(page, button(page, 'Drag All'), target);
  const copies = await dropCopies(page, target, 2);
  assert.ok(copies[0].thread_id && copies[0].thread_id === copies[1].thread_id);
  await target.locator('[data-item-id="' + copies[1].id + '"]').waitFor();
  await grid(page);
  await hoverDrop(page, page.locator(tile + ' [data-attachment-id]').nth(2), target);
  const [added] = await dropCopies(page, target, 1);
  assert.equal(added.thread_id, copies[0].thread_id);
  assert.equal((await items(added.thread_id)).length, 3);
  await undoDrop(page);
  assert.equal((await items(added.thread_id)).length, 2);
  assert.equal(await page.locator(shelf + ' button.tile').count(), 2);
});

test('legacy hub offers an explicit collection preserving just the selected files', async t => {
  const { page, source, items } = await fixture(t, { count: 6 });
  await grid(page);
  await selectRow(page, 3);
  await page.route('**/items/copy', route => route.fulfill({ status: 405, body: 'Method not allowed' }));
  const handle = page.locator(selection).getByRole('button', { name: '3 files selected', exact: true });
  await hoverDrop(page, handle, website(page));
  await page.mouse.up();
  const save = button(page, 'Save collection');
  await save.waitFor();
  assert.equal((await items()).length, 0);
  await save.click();
  await page.locator(toast).filter({ hasText: 'Added 1' }).waitFor();
  const [collection] = await items();
  assert.equal(collection.metadata.kind, 'shelf_collection');
  assert.deepEqual(collection.metadata.shelf_entries.map(e => e.attachment_id), source.attachments.slice(0,3).map(f => f.id));
  await undoDrop(page);
  assert.equal((await items()).length, 0);
  assert.equal((await items(null))[0].attachments.length, 6);
});

const screenshots = process.env.WZYRM_DRAG_SCREENSHOTS;
for (const theme of ['light', 'charcoal']) {
  test('visual reference board in ' + theme, { skip: !screenshots }, async t => {
    const { page, items } = await fixture(t, {
      count: 18, photos: true,
      init: page => page.addInitScript(theme => { localStorage.wzyrm_theme = theme; }, theme)
    });
    const capture = async name => {
      await page.evaluate(() => document.fonts.ready);
      await page.screenshot({ path: join(screenshots, 'drag-marquee-' + theme + '-' + name + '.png'), animations: 'disabled' });
    };
    const sheet = async () => {
      await grid(page);
      await button(page, 'Justified').click();
      await button(page, 'Tight').click();
      await page.getByRole('slider', { name: 'Thumbnail size' }).evaluate(el => {
        el.value = '119';
        el.dispatchEvent(new Event('input', { bubbles: true }));
      });
      await page.locator(feed).evaluate(el => el.scrollTop = 0);
      await page.waitForFunction(() => {
        const photos = [...document.querySelectorAll('[data-sheet-cell] .target img')];
        return photos.length === 18 && photos.every(img => img.complete && img.naturalWidth);
      });
    };
    await sheet();
    const cells = page.locator(tile);
    const first = await cells.first().boundingBox();
    const box = await page.locator(feed).boundingBox();
    const from = [first.x - 7, first.y - 7];
    const to = [first.x + box.width * 0.65, first.y + 260];
    await startBand(page, from, to);
    await assertBandMatchesTiles(page, from, to);
    const count = (await picked(page)).length;
    assert.ok(count > 4 && count < 18);
    await capture('marquee');
    const last = await cells.last().boundingBox();
    await page.mouse.move(box.x + box.width - 28, Math.min(last.y + last.height - 4, box.y + box.height - 3));
    await page.waitForFunction(() => document.querySelectorAll('[data-sheet-cell].selected').length === 18);
    await release(page);
    await button(page, 'Keep on Shelf').click();
    await page.getByText('Added 18 to shelf').waitFor();
    await page.getByText('Added 18 to shelf').waitFor({ state: 'detached' });
    const target = website(page);
    await hoverDrop(page, button(page, 'Drag All'), target);
    assert.match(await page.locator(preview).innerText(), /Add 18 items to Website-redesign/);
    await capture('hover');
    await dropCopies(page, target, 18);
    assert.equal((await items()).length, 18);
    assert.equal((await items(null))[0].attachments.length, 18);
    await target.click();
    await page.locator('[data-thread-drop-id][aria-current="page"]').first().waitFor();
    await sheet();
    await page.mouse.move(165, 95);
    await capture('thread');
    await undoDrop(page);
    assert.equal((await items()).length, 0);
  });
}
