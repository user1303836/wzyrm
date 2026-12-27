import assert from 'node:assert/strict';
import { createHash } from 'node:crypto';
import { mkdirSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { after, before, test } from 'node:test';
import { setTimeout as delay } from 'node:timers/promises';
import { startHub } from './hub.mjs';

const { chromium } = createRequire(import.meta.url)('playwright');
const count = 438;
const feedSelector = '[data-wzyrm-part="feed"]';
const isHistory = url => url.pathname.endsWith('/items') && url.searchParams.has('before_id');
let browser;

before(async () => { browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH }); });
after(async () => browser?.close());

async function workspace(t) {
  const hub = await startHub();
  let page;
  t.after(async () => {
    try { await page?.close(); } finally { await hub.close(); }
  });
  page = await browser.newPage({
    baseURL: hub.baseURL, viewport: { width: 1440, height: 900 }, serviceWorkers: 'block'
  });
  const errors = [];
  page.on('pageerror', error => errors.push(error.message));
  t.after(() => assert.deepEqual(errors, []));
  page.setDefaultTimeout(6000);
  return { page, feed: page.locator(feedSelector), home: hub.home };
}

async function mixedChannel({ home, page }) {
  const png = await (await page.request.get('/icon-512.png')).body();
  const hash = createHash('sha256').update(png).digest('hex');
  const dir = join(home, 'blobs', hash.slice(0, 2), hash.slice(2, 4));
  mkdirSync(dir, { recursive: true });
  const thumb = join(dir, hash);
  writeFileSync(thumb, png);
  const db = new DatabaseSync(join(home, 'wzyrm.db'));
  const ids = [];
  try {
    db.exec('PRAGMA busy_timeout=5000; BEGIN IMMEDIATE');
    const channel = db.prepare("SELECT id FROM channels WHERE slug='general'").get().id;
    const item = db.prepare(`INSERT INTO items(id,seq,channel_id,body,created_at,updated_at,source_device)
      VALUES(?,?,?,?,?,?,'Desk')`);
    const image = db.prepare(`INSERT INTO attachments(id,item_id,kind,filename,mime_type,size_bytes,blob_hash,
      created_at,width,height,thumb_path) VALUES(?,?,'image',?,'image/png',?,?,?,512,512,?)`);
    const link = db.prepare(`INSERT INTO link_embeds(id,item_id,url,domain,title,status,created_at)
      VALUES(?,?,'https://example.org/reference','example.org','Recording notes','ready',?)`);
    for (let n = 1; n <= count; n++) {
      const id = String(n).padStart(26, '0');
      ids.push(id);
      const stamp = new Date(Date.UTC(2026, 0, 1, 0, n * 215)).toISOString();
      const title = n === 180 ? 'clarinetmarker' : 'Take ' + n;
      // The first card alone fills the viewport and the entire upper overscan.
      const lines = n === 339 ? 85 : n % 5 ? 0 : n % 14;
      item.run(id, n, channel, title + '\n\nRoom tone and mic placement.'.repeat(lines), stamp, stamp);
      if (n % 3 === 0) image.run('photo' + n, id, 'take-' + n + '.png', png.length, hash, stamp, thumb);
      if (n % 7 === 0) link.run('link' + n, id, stamp);
    }
    db.exec(`INSERT INTO items_fts(item_id,body) SELECT id,body FROM items;
      UPDATE meta SET value='${count}' WHERE key='seq'; COMMIT`);
    return ids;
  } finally {
    db.close();
  }
}

async function discordChannel({ page, home }) {
  // Discord snowflake order differs from capture order within each millisecond.
  // The middle pair tie exactly, including across every 100-post boundary.
  const messages = Array.from({ length: count }, (_, i) => {
    const ms = Date.UTC(2022, 0, 1 + Math.floor(i / 4) * 12);
    const id = (BigInt(ms - Date.UTC(2015, 0, 1)) << 22n) + BigInt([4, 2, 3, 1][i % 4]);
    const timestamp = new Date(ms).toISOString().replace('000Z', '00000' + [0, 1, 1, 2][i % 4] + 'Z');
    return {
      id: String(id), type: 'Default', timestamp, author: { id: '77', name: 'Sam' },
      content: 'Archive ' + (i + 1) + '\n\nA listening note.'.repeat(i % 6)
    };
  });
  const data = { guild: { id: '5001', name: 'Studio' },
    channel: { id: '6001', type: 'GuildTextChat', name: 'recordings' }, messages };
  const upload = await page.request.post('/api/v1/imports/archives', {
    multipart: { files: { name: 'recordings.json', mimeType: 'application/json', buffer: Buffer.from(JSON.stringify(data)) } }
  });
  assert.ok(upload.ok(), await upload.text());
  const batch = await page.request.post('/api/v1/imports/batches', { data: {
    provider: 'discord', mode: 'archive_json', archive_id: (await upload.json()).archive_id,
    scope: { channel_ids: ['6001'] }, mapping: { strategy: 'mirror' }
  } });
  assert.ok(batch.ok(), await batch.text());
  const path = '/api/v1/imports/batches/' + (await batch.json()).id;
  const start = await page.request.post(path + '/start', { data: {} });
  assert.ok(start.ok(), await start.text());
  let result;
  for (let i = 0; i < 200; i++) {
    result = await (await page.request.get(path)).json();
    if (['completed', 'failed', 'paused'].includes(result.status)) break;
    await delay(50);
  }
  assert.equal(result.status, 'completed', JSON.stringify(result.stats));
  assert.equal(result.stats.imported_items, count);
  const db = new DatabaseSync(join(home, 'wzyrm.db'), { readOnly: true });
  try {
    const rows = db.prepare("SELECT id,body,created_at FROM items WHERE actor_id='import:discord' ORDER BY created_at,id").all();
    assert.equal(rows.length, count);
    assert.ok(rows[0].id > rows[1].id && rows[0].created_at < rows[1].created_at);
    assert.equal(rows[337].created_at, rows[338].created_at);
    assert.deepEqual(rows.map(row => row.body.split('\n')[0]), messages.map(m => m.content.split('\n')[0]));
    return rows.map(row => row.id);
  } finally {
    db.close();
  }
}

function layout(feed) {
  return feed.evaluate(async el => {
    await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)));
    const bounds = el.getBoundingClientRect();
    const visible = [...el.querySelectorAll('article[data-item-id]')].flatMap(row => {
      const rect = row.getBoundingClientRect();
      return rect.bottom > bounds.top && rect.top < bounds.bottom
        ? [{ id: row.dataset.itemId, y: rect.top - bounds.top, height: rect.height }] : [];
    });
    return { top: el.scrollTop, gap: el.scrollHeight - el.scrollTop - el.clientHeight, visible };
  });
}

async function assertPosition(feed, ...anchors) {
  const offsets = await feed.evaluate(async (el, ids) => {
    const samples = ids.map(() => []);
    for (let i = 0; i < 8; i++) {
      await new Promise(done => requestAnimationFrame(done));
      const top = el.getBoundingClientRect().top;
      for (const [n, id] of ids.entries()) {
        const card = el.querySelector(`article[data-item-id="${id}"]`);
        samples[n].push(card && card.getBoundingClientRect().top - top);
      }
    }
    return samples;
  }, anchors.map(row => row.id));
  return Math.max(...anchors.map((anchor, i) => {
    const shift = Math.max(...offsets[i].map(y => y === null ? Infinity : Math.abs(y - anchor.y)));
    assert.ok(shift <= 2, JSON.stringify({ anchor, offsets: offsets[i] }));
    return shift;
  }));
}

async function holdPage(page, match = isHistory) {
  const held = Promise.withResolvers();
  await page.route(match, route => held.resolve(route), { times: 1 });
  return async () => {
    const route = await held.promise;
    const params = new URL(route.request().url()).searchParams;
    return {
      params,
      async resume() {
        const response = page.waitForResponse(r => r.request() === route.request());
        await route.continue();
        return (await response).json();
      }
    };
  };
}

async function openChannel({ page, feed }, slug, ids) {
  const first = page.waitForResponse(r => {
    const url = new URL(r.url());
    return url.pathname.endsWith('/items') && url.searchParams.get('limit') === '100';
  });
  await page.goto('/#channel/' + slug);
  const batch = await (await first).json();
  assert.deepEqual(batch.items.map(row => row.id), ids.slice(-100).reverse());
  assert.ok(batch.has_older && !batch.has_newer);
  await feed.locator(`article[data-item-id="${ids.at(-1)}"]`).waitFor();
  if (slug === 'general') {
    const height = await feed.getByAltText('take-438.png').evaluate(async img => {
      await img.decode();
      return img.getBoundingClientRect().height;
    });
    assert.ok(height > 300);
  }
  const bottom = await layout(feed);
  assert.equal(bottom.visible.at(-1)?.id, ids.at(-1));
  assert.ok(bottom.gap <= 1 && bottom.top > 0);
  await page.mouse.move(760, 360);
}

for (const [slug, seed] of [['general', mixedChannel], ['recordings', discordChannel]]) {
  test('desktop Stream pages through 438 ' + slug + ' posts without losing the reading line', { timeout: 60000 }, async t => {
    const hub = await workspace(t);
    const { page, feed } = hub;
    const ids = await seed(hub);
    const requests = [];
    page.on('request', req => {
      const url = new URL(req.url());
      if (isHistory(url)) requests.push(url.searchParams);
    });
    await openChannel(hub, slug, ids);
    const shifts = [];
    for (let start = count - 100; start > 0; start -= 100) {
      const pending = await holdPage(page);
      // Step through the first page, then alternate flings and smaller wheel movements.
      if (start === count - 100) {
        for (let n = 0; n < 120 && !requests.length; n++) {
          const { top } = await layout(feed);
          if (requests.length || top < 1200) break;
          await page.mouse.wheel(0, -Math.min(820, top - 850));
        }
      }
      const { top } = await layout(feed);
      if (requests.length === shifts.length) {
        await page.mouse.wheel(0, shifts.length % 2 ? -top - 1000 : 240 - top);
      }
      const { params, resume } = await pending();
      assert.equal(params.get('before_id'), ids[start]);
      assert.equal(params.get('limit'), '100');
      for (const key of ['offset', 'after_id', 'around', 'sort']) assert.ok(!params.has(key), key);
      const { visible } = await layout(feed);
      assert.ok(visible.length && ids.indexOf(visible[0].id) >= start);
      const batch = await resume();
      const next = Math.max(0, start - 100);
      assert.deepEqual(batch.items.map(row => row.id), ids.slice(next, start).reverse());
      assert.equal(batch.has_older, next > 0);
      assert.equal(batch.has_newer, true);
      await feed.locator(`[data-stream-index="${count - next - 1}"]`).waitFor({ state: 'attached' });
      shifts.push(await assertPosition(feed, ...visible));
      assert.equal(requests.length, shifts.length, 'an idle edge requested another page');
      assert.ok((await layout(feed)).top > 1000);
    }
    assert.equal(shifts.length, 4);
    t.diagnostic('Maximum anchor shift ' + Math.max(...shifts) + ' CSS px');
    await page.mouse.wheel(0, -100000);
    await feed.locator(`article[data-item-id="${ids[0]}"]`).waitFor();
    const oldest = await layout(feed);
    assert.equal(oldest.top, 0);
    assert.equal(oldest.visible[0]?.id, ids[0]);
    assert.equal(requests.length, 4);
    await page.mouse.wheel(0, 600);
    await page.waitForFunction(sel => document.querySelector(sel).scrollTop > 0, feedSelector);
    await page.getByRole('button', { name: 'Jump to latest' }).click();
    const latest = await layout(feed);
    assert.equal(latest.visible.at(-1)?.id, ids.at(-1));
    assert.ok(latest.gap <= 1);
  });
}

test('image history skips a backdated ID at the seam until its actual place at the start', { timeout: 20000 }, async t => {
  const hub = await workspace(t);
  const { page, feed, home } = hub;
  const ids = await mixedChannel(hub);
  const photos = ids.filter((_, i) => (i + 1) % 3 === 0);
  const [oldest] = photos.splice(-101, 1);
  photos.unshift(oldest);
  const db = new DatabaseSync(join(home, 'wzyrm.db'));
  try {
    db.prepare("UPDATE items SET created_at='2022-01-01T00:00:00Z' WHERE id=?").run(oldest);
  } finally {
    db.close();
  }
  await openChannel(hub, 'general', ids);
  const imagePage = r => new URL(r.url()).searchParams.get('type') === 'image' && r.url().includes('/items?');
  const first = page.waitForResponse(imagePage);
  await page.getByRole('button', { name: 'Filter', exact: true }).click();
  await page.getByRole('menuitemradio', { name: 'Image' }).click();
  assert.deepEqual((await (await first).json()).items.map(row => row.id), photos.slice(-100).reverse());
  await feed.locator('article img').first().waitFor();
  await feed.evaluate(el => el.scrollTop = 850);
  const before = await layout(feed);
  assert.ok(before.top > 640);
  const history = page.waitForResponse(r => imagePage(r) && isHistory(new URL(r.url())));
  const anchor = await feed.evaluate(el => {
    el.scrollTop = 200;
    const top = el.getBoundingClientRect().top;
    const row = [...el.querySelectorAll('article[data-item-id]')].find(row => row.getBoundingClientRect().top >= top);
    return { id: row.dataset.itemId, y: row.getBoundingClientRect().top - top };
  });
  const response = await history;
  assert.equal(new URL(response.url()).searchParams.get('before_id'), photos.at(-100));
  const last = await response.json();
  assert.equal(last.items[0].id, photos.at(-101));
  assert.deepEqual(last.items.map(row => row.id), photos.slice(0, -100).reverse());
  assert.ok(!last.has_older && last.has_newer);
  await feed.locator('[data-stream-index="145"]').waitFor({ state: 'attached' });
  await assertPosition(feed, anchor);
  await page.mouse.move(760, 360);
  await page.mouse.wheel(0, -100000);
  await feed.locator(`article[data-item-id="${oldest}"]`).waitFor();
  assert.equal((await layout(feed)).visible[0].id, oldest);
});

test('a pending page follows the reader through a live arrival and a channel round trip', { timeout: 20000 }, async t => {
  const hub = await workspace(t);
  const { page, feed } = hub;
  const ids = await mixedChannel(hub);
  await openChannel(hub, 'general', ids);
  const pending = await holdPage(page);
  await feed.evaluate(el => el.scrollTop = 200);
  const { params, resume } = await pending();
  assert.equal(params.get('before_id'), ids[338]);
  await page.mouse.wheel(0, 1600);
  await page.waitForFunction(sel => document.querySelector(sel).scrollTop > 1500, feedSelector);
  const anchor = (await layout(feed)).visible[0];
  assert.equal(anchor.id, ids[338]);
  const live = await page.request.post('/api/v1/channels/general/items', { data: { body: 'Fresh take' } });
  assert.ok(live.ok());
  const latest = (await live.json()).id;
  await page.getByRole('button', { name: '1 new item', exact: true }).waitFor();
  await assertPosition(feed, anchor);
  const batch = await resume();
  assert.deepEqual(batch.items.map(row => row.id), ids.slice(238, 338).reverse());
  await feed.locator('[data-stream-index="200"]').waitFor({ state: 'attached' });
  await assertPosition(feed, anchor);
  await page.locator('[data-channel-drop-slug="notes"]').click();
  await page.waitForURL('**/#channel/notes');
  const around = page.waitForResponse(r => new URL(r.url()).searchParams.get('around') === anchor.id);
  await page.locator('[data-channel-drop-slug="general"]').click();
  assert.ok((await (await around).json()).has_newer);
  await feed.locator(`article[data-item-id="${anchor.id}"]`).waitFor();
  await assertPosition(feed, anchor);
  await page.getByRole('button', { name: 'Jump to latest' }).click();
  await feed.locator(`article[data-item-id="${latest}"]`).waitFor();
  assert.equal((await layout(feed)).visible.at(-1)?.id, latest);
});

test('Quick Find opens a middle page and downward flings load only the adjacent newer posts', { timeout: 20000 }, async t => {
  const hub = await workspace(t);
  const { page, feed } = hub;
  const ids = await mixedChannel(hub);
  await page.goto('/#channel/notes');
  await page.getByRole('button', { name: 'Quick Find', exact: true }).click();
  const input = page.getByRole('combobox', { name: 'Quick Find' });
  await input.fill('clarinetmarker');
  await page.locator('#qf-results[aria-busy="false"]').getByText('clarinetmarker').first().waitFor();
  const around = page.waitForResponse(r => new URL(r.url()).searchParams.get('around') === ids[179]);
  await input.press('Enter');
  const middle = await (await around).json();
  assert.ok(middle.has_newer && middle.has_older);
  assert.deepEqual(middle.items.map(row => row.id), ids.slice(130, 230).reverse());
  await feed.locator(`article[data-item-id="${ids[179]}"]`).waitFor();
  assert.ok((await layout(feed)).visible.some(row => row.id === ids[179]));
  const isNewer = url => url.pathname.endsWith('/items') && url.searchParams.has('after_id');
  let requests = 0;
  page.on('request', req => { if (isNewer(new URL(req.url()))) requests++; });
  await page.mouse.move(760, 360);
  for (const start of [230, 330, 430]) {
    const pending = await holdPage(page, isNewer);
    await page.mouse.wheel(0, 100000);
    const { params, resume } = await pending();
    assert.equal(params.get('after_id'), ids[start - 1]);
    const anchor = (await layout(feed)).visible[0];
    const batch = await resume();
    assert.deepEqual(batch.items.map(row => row.id), ids.slice(start, start + 100).reverse());
    assert.equal(batch.has_newer, start + 100 < count);
    assert.ok(batch.has_older);
    await feed.locator(`article[data-item-id="${batch.items[0].id}"]`).waitFor({ state: 'attached' });
    await assertPosition(feed, anchor);
    assert.equal(requests, (start - 130) / 100);
  }
  await page.mouse.wheel(0, 100000);
  await page.getByRole('button', { name: 'Jump to latest' }).waitFor({ state: 'hidden' });
  assert.equal((await layout(feed)).visible.at(-1)?.id, ids.at(-1));
  assert.equal(requests, 3);
});

test('an oldest-first saved Stream uses search offsets through the transition to a virtual window', { timeout: 20000 }, async t => {
  const hub = await workspace(t);
  const { page, feed } = hub;
  const ids = await discordChannel(hub);
  const view = await page.request.post('/api/v1/views', { data: {
    name: 'Archive order', query: 'in:#recordings', view_state: { sort: 'oldest', view_mode: 'stream' }
  } });
  assert.ok(view.ok(), await view.text());
  const search = url => url.pathname.endsWith('/search') && url.searchParams.get('sort') === 'oldest';
  const initial = page.waitForResponse(r => search(new URL(r.url())));
  await page.goto('/#view/' + (await view.json()).id);
  assert.deepEqual((await (await initial).json()).results.map(row => row.id), ids.slice(0, 100));
  await feed.locator(`article[data-item-id="${ids[0]}"]`).waitFor();
  assert.equal((await layout(feed)).top, 0);
  await page.mouse.move(760, 360);
  for (const start of [100, 200, 300, 400]) {
    const pending = await holdPage(page, search);
    await page.mouse.wheel(0, 100000);
    const { params, resume } = await pending();
    assert.equal(params.get('offset'), String(start));
    assert.ok(!params.has('before_id') && !params.has('after_id'));
    const anchor = (await layout(feed)).visible[0];
    const batch = await resume();
    assert.deepEqual(batch.results.map(row => row.id), ids.slice(start, start + 100));
    await feed.locator(`[data-stream-index="${start}"]`).waitFor({ state: 'attached' });
    await assertPosition(feed, anchor);
  }
  await page.mouse.wheel(0, 100000);
  await feed.locator(`article[data-item-id="${ids.at(-1)}"]`).waitFor();
  assert.equal((await layout(feed)).visible.at(-1)?.id, ids.at(-1));
  const newest = page.waitForResponse(r => new URL(r.url()).searchParams.get('sort') === 'newest');
  await page.getByRole('button', { name: 'Jump to latest' }).click();
  assert.deepEqual((await (await newest).json()).results.map(row => row.id), ids.slice(-100).reverse());
  await feed.locator(`article[data-item-id="${ids.at(-1)}"]`).waitFor();
  assert.ok((await layout(feed)).gap <= 1);
});
