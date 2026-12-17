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
  if (init) await init(page, post);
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
