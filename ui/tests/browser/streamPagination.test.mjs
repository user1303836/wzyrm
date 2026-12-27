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

async function tallMediaChannel({ home, page }, total) {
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
      created_at,width,height,thumb_path) VALUES(?,?,'image',?,'image/png',?,?,?,1080,1440,?)`);
    const video = db.prepare(`INSERT INTO attachments(id,item_id,kind,filename,mime_type,size_bytes,blob_hash,
      created_at,width,height,duration_ms,thumb_path) VALUES(?,?,'video',?,'video/mp4',?,?,?,1080,1920,12000,?)`);
    const link = db.prepare(`INSERT INTO link_embeds(id,item_id,url,domain,title,description,status,created_at)
      VALUES(?,?,?,?,?,?, 'ready', ?)`);
    for (let n = 1; n <= total; n++) {
      const id = String(n).padStart(26, '0');
      ids.push(id);
      const stamp = new Date(Date.UTC(2026, 1, 1, 0, n * 185)).toISOString();
      const slot = (n - 1) % 51;
      item.run(id, n, channel, `Media entry ${n}`, stamp, stamp);
      // Mirror tall multi-photo/multi-video shape: 35-photo grids, 27-photo grid, 20-photo + embed,
      // 4-video vertical stack, 2-video + image + embed, 9-photo 3x3 grids, and compact 2-photo embeds.
      let photos = 0;
      let vids = 0;
      let hasLink = false;
      if (slot === 11 || slot === 12) { photos = 35; }
      else if (slot === 17) { photos = 27; }
      else if (slot === 46) { photos = 20; hasLink = true; }
      else if (slot === 10 || slot === 47) { photos = 12; hasLink = slot === 47; }
      else if (slot === 23) { vids = 4; }
      else if (slot === 25) { vids = 2; photos = 1; hasLink = true; }
      else if (slot === 35 || slot === 38 || slot === 39 || slot === 40) { photos = 2; hasLink = true; }
      else if (slot % 3 === 0) { photos = 9; hasLink = slot % 6 === 0; }
      else if (slot % 4 === 1) { vids = 1; hasLink = true; }
      else { photos = 4; }
      for (let p = 0; p < photos; p++) {
        image.run(`img-${n}-${p}`, id, `frame-${n}-${p}.png`, png.length, hash, stamp, thumb);
      }
      for (let v = 0; v < vids; v++) {
        video.run(`vid-${n}-${v}`, id, `clip-${n}-${v}.mp4`, png.length, hash, stamp, thumb);
      }
      if (hasLink) {
        link.run(
          `lnk-${n}`, id, `https://example.org/gallery/${n}`, 'example.org',
          `Gallery ${n}`, `Archived caption for media entry ${n}.`, stamp
        );
      }
    }
    db.exec(`INSERT INTO items_fts(item_id,body) SELECT id,body FROM items;
      UPDATE meta SET value='${total}' WHERE key='seq'; COMMIT`);
    return ids;
  } finally {
    db.close();
  }
}

async function trackStreamScroll(page, direction, run) {
  await page.evaluate(sel => {
    const feed = document.querySelector(sel);
    window.__streamProbe = { blanks: 0, samples: [], running: true };
    const record = kind => {
      const bounds = feed.getBoundingClientRect();
      let first = null;
      let last = null;
      for (const el of feed.querySelectorAll('[data-stream-index]')) {
        const r = el.getBoundingClientRect();
        if (r.height > 0 && r.bottom > bounds.top + 1 && r.top < bounds.bottom - 1) {
          const idx = Number(el.dataset.streamIndex);
          if (first === null) first = idx;
          last = idx;
        }
      }
      if (first === null) window.__streamProbe.blanks++;
      window.__streamProbe.samples.push({ kind, first, last, top: Math.round(feed.scrollTop) });
    };
    window.__streamProbe.onScroll = () => record('scroll');
    feed.addEventListener('scroll', window.__streamProbe.onScroll, { passive: true });
    const step = () => {
      if (!window.__streamProbe.running) return;
      record('raf');
      requestAnimationFrame(step);
    };
    requestAnimationFrame(step);
  }, feedSelector);
  await run();
  await page.waitForTimeout(100);
  const result = await page.evaluate(sel => {
    const feed = document.querySelector(sel);
    window.__streamProbe.running = false;
    feed.removeEventListener('scroll', window.__streamProbe.onScroll);
    return { blanks: window.__streamProbe.blanks, samples: window.__streamProbe.samples };
  }, feedSelector);
  const reversals = [];
  let prev = null;
  for (const s of result.samples) {
    const cur = direction === 'up' ? s.first : s.last;
    if (cur === null) continue;
    if (prev !== null && ((direction === 'up' && cur > prev) || (direction === 'down' && cur < prev))) {
      reversals.push({ from: prev, to: cur, top: s.top, kind: s.kind });
    }
    prev = cur;
  }
  return { blanks: result.blanks, reversals, samples: result.samples.length };
}

test('51-post tall-media Stream scrolls smoothly, flings rapidly, and jumps by scrollbar without blanks or reversals', { timeout: 45000 }, async t => {
  const hub = await workspace(t);
  const { page, feed } = hub;
  const ids = await tallMediaChannel(hub, 51);
  await page.goto('/#channel/general');
  await feed.locator(`article[data-item-id="${ids.at(-1)}"]`).waitFor();
  const initial = await layout(feed);
  assert.equal(initial.visible.at(-1)?.id, ids.at(-1));
  assert.ok(initial.gap <= 1 && initial.top > 10000);
  await page.mouse.move(760, 420);

  // Small upward scroll must release bottom pin and stay scrolled up.
  const nudge = await feed.evaluate(async el => {
    const before = el.scrollTop;
    el.scrollTop = Math.max(0, before - 16);
    await new Promise(r => setTimeout(r, 100));
    return { before, after: el.scrollTop };
  });
  assert.ok(nudge.after <= nudge.before - 10, JSON.stringify(nudge));
  await feed.evaluate(el => { el.scrollTop = el.scrollHeight; });
  await delay(60);

  // Cold unmeasured fast fling UP reproduces v0.4.34 blank spacers and backward/forward teleports.
  const flingUp = await trackStreamScroll(page, 'up', async () => {
    for (let i = 0; i < 40; i++) {
      if ((await feed.evaluate(el => el.scrollTop)) <= 0) break;
      await page.mouse.wheel(0, -2400);
      await delay(18);
    }
  });
  assert.equal(flingUp.blanks, 0, JSON.stringify(flingUp));
  assert.deepEqual(flingUp.reversals, []);
  assert.equal((await layout(feed)).visible[0]?.id, ids[0]);

  // Cold reload and direct scrollbar jumps (-5000px) must never hit blank spacers or reverse.
  await page.reload();
  await feed.locator(`article[data-item-id="${ids.at(-1)}"]`).waitFor();
  await delay(60);
  const thumbJumpUp = await trackStreamScroll(page, 'up', async () => {
    for (let i = 0; i < 20; i++) {
      if ((await feed.evaluate(el => el.scrollTop)) <= 0) break;
      await feed.evaluate(el => { el.scrollTop = Math.max(0, el.scrollTop - 5000); });
      await delay(25);
    }
  });
  assert.equal(thumbJumpUp.blanks, 0, JSON.stringify(thumbJumpUp));
  assert.deepEqual(thumbJumpUp.reversals, []);

  // Smooth wheel DOWN then UP across the full channel.
  const smoothDown = await trackStreamScroll(page, 'down', async () => {
    for (let i = 0; i < 180; i++) {
      if ((await feed.evaluate(el => el.scrollHeight - el.scrollTop - el.clientHeight)) <= 2) break;
      await page.mouse.wheel(0, 360);
      await delay(8);
    }
  });
  assert.equal(smoothDown.blanks, 0, JSON.stringify(smoothDown));
  assert.deepEqual(smoothDown.reversals, []);

  const smoothUp = await trackStreamScroll(page, 'up', async () => {
    for (let i = 0; i < 180; i++) {
      if ((await feed.evaluate(el => el.scrollTop)) <= 0) break;
      await page.mouse.wheel(0, -360);
      await delay(8);
    }
  });
  assert.equal(smoothUp.blanks, 0, JSON.stringify(smoothUp));
  assert.deepEqual(smoothUp.reversals, []);
  assert.equal((await layout(feed)).visible[0]?.id, ids[0]);
});

test('350-post tall-media virtualized Stream pages across boundaries without blanks, reversals, or resize drift', { timeout: 60000 }, async t => {
  const hub = await workspace(t);
  const { page, feed } = hub;
  const total = 350;
  const ids = await tallMediaChannel(hub, total);
  await page.goto('/#channel/general');
  await feed.locator(`article[data-item-id="${ids.at(-1)}"]`).waitFor();
  const bottom = await layout(feed);
  assert.equal(bottom.visible.at(-1)?.id, ids.at(-1));
  assert.ok(bottom.gap <= 1);
  await page.mouse.move(760, 420);

  // Page through all 4 batches (100 -> 200 -> 300 -> 350), confirming virtualization engages and anchors hold.
  for (const nextLoaded of [200, 300, 350]) {
    const pending = await holdPage(page);
    await feed.evaluate(el => { el.scrollTop = 200; });
    const { resume } = await pending();
    const { visible } = await layout(feed);
    assert.ok(visible.length > 0);
    await resume();
    await feed.locator(`[data-stream-index="${nextLoaded - 1}"]`).waitFor({ state: 'attached' });
    await assertPosition(feed, ...visible);
  }
  const mountedCount = await feed.locator('[data-stream-index]').count();
  assert.ok(mountedCount > 0 && mountedCount < 80, `expected virtual window, got ${mountedCount} mounted rows`);

  // Return to bottom and test full virtualized upward/downward sweeps through unmeasured tall cards.
  await page.getByRole('button', { name: 'Jump to latest' }).click();
  await feed.locator(`article[data-item-id="${ids.at(-1)}"]`).waitFor();
  await delay(100);
  await page.mouse.move(760, 420);

  const flingUp = await trackStreamScroll(page, 'up', async () => {
    for (let i = 0; i < 160; i++) {
      if ((await feed.evaluate(el => el.scrollTop)) <= 0) break;
      await page.mouse.wheel(0, -2200);
      await delay(16);
    }
  });
  assert.equal(flingUp.blanks, 0, JSON.stringify(flingUp));
  assert.deepEqual(flingUp.reversals, []);
  assert.equal((await layout(feed)).visible[0]?.id, ids[0]);

  const flingDown = await trackStreamScroll(page, 'down', async () => {
    for (let i = 0; i < 160; i++) {
      if ((await feed.evaluate(el => el.scrollHeight - el.scrollTop - el.clientHeight)) <= 2) break;
      await page.mouse.wheel(0, 2200);
      await delay(16);
    }
  });
  assert.equal(flingDown.blanks, 0, JSON.stringify(flingDown));
  assert.deepEqual(flingDown.reversals, []);

  // Scrollbar jumps across the entire 350-post virtualized stream must never expose blank spacers or reverse.
  const thumbUp = await trackStreamScroll(page, 'up', async () => {
    for (let i = 0; i < 70; i++) {
      if ((await feed.evaluate(el => el.scrollTop)) <= 0) break;
      await feed.evaluate(el => { el.scrollTop = Math.max(0, el.scrollTop - 5000); });
      await delay(20);
    }
  });
  assert.equal(thumbUp.blanks, 0, JSON.stringify(thumbUp));
  assert.deepEqual(thumbUp.reversals, []);

  // Mid-feed width resize must keep the visible card anchored within 2px.
  await feed.evaluate(el => { el.scrollTop = Math.round(el.scrollHeight * 0.45); });
  await delay(80);
  const midBefore = (await layout(feed)).visible[0];
  assert.ok(midBefore);
  await page.setViewportSize({ width: 1080, height: 900 });
  await delay(80);
  const midAfter = (await layout(feed)).visible.find(row => row.id === midBefore.id);
  assert.ok(midAfter, 'visible anchor disappeared after width resize');
  assert.ok(Math.abs(midAfter.y - midBefore.y) <= 2, JSON.stringify({ midBefore, midAfter }));
  await page.setViewportSize({ width: 1440, height: 900 });
  await delay(80);

  await page.getByRole('button', { name: 'Jump to latest' }).click();
  await feed.locator(`article[data-item-id="${ids.at(-1)}"]`).waitFor();
  const latest = await layout(feed);
  assert.equal(latest.visible.at(-1)?.id, ids.at(-1));
  assert.ok(latest.gap <= 1);
});

test('Jump to latest reaches the bottom cleanly from top after focusing a mid-feed virtualized card', { timeout: 45000 }, async t => {
  const hub = await workspace(t);
  const { page, feed } = hub;
  const total = 300;
  const ids = await tallMediaChannel(hub, total);
  await page.goto('/#channel/general');
  await feed.locator(`article[data-item-id="${ids.at(-1)}"]`).waitFor();

  // Load all 300 items so the stream is virtualized.
  for (const nextLoaded of [200, 300]) {
    await feed.evaluate(el => { el.scrollTop = 200; });
    await feed.locator(`[data-stream-index="${nextLoaded - 1}"]`).waitFor({ state: 'attached' });
    await delay(100);
  }
  const mountedCount = await feed.locator('[data-stream-index]').count();
  assert.ok(mountedCount > 0 && mountedCount < 80, `expected virtual window, got ${mountedCount}`);

  // 1. Scroll to ~50% and focus a mid-feed card so StreamWindow retains a non-contiguous slice.
  await feed.evaluate(el => { el.scrollTop = Math.round(el.scrollHeight * 0.5); });
  await delay(120);
  const midCard = (await layout(feed)).visible[0];
  assert.ok(midCard);
  await feed.locator(`article[data-item-id="${midCard.id}"]`).click({ position: { x: 12, y: 12 } });
  await delay(60);

  // 2. Scroll to top (retaining the focused mid-feed card between two large spacer gaps).
  await feed.evaluate(el => { el.scrollTop = 0; });
  await feed.locator(`article[data-item-id="${ids[0]}"]`).waitFor();
  await delay(100);
  assert.equal(await feed.locator(`article[data-item-id="${midCard.id}"]`).count(), 1);

  // 3. Click Jump to latest and verify it lands flush at the bottom with Jump to latest hidden.
  const jumpBtn = page.getByRole('button', { name: 'Jump to latest' });
  await jumpBtn.waitFor({ state: 'visible' });
  await jumpBtn.click();
  await jumpBtn.waitFor({ state: 'hidden' });
  await feed.locator(`article[data-item-id="${ids.at(-1)}"]`).waitFor();
  const latest = await layout(feed);
  assert.equal(latest.visible.at(-1)?.id, ids.at(-1));
  assert.ok(latest.gap <= 1, `expected gap <= 1 after Jump to latest, got ${JSON.stringify(latest)}`);

  // 4. Repeat after a Stream -> Grid -> Stream round trip with a focused mid-feed card.
  await feed.evaluate(el => { el.scrollTop = Math.round(el.scrollHeight * 0.5); });
  await delay(120);
  const midCard2 = (await layout(feed)).visible[0];
  assert.ok(midCard2);
  await feed.locator(`article[data-item-id="${midCard2.id}"]`).click({ position: { x: 12, y: 12 } });
  await page.getByRole('button', { name: 'Grid', exact: true }).click();
  await delay(100);
  await page.getByRole('button', { name: 'Stream', exact: true }).click();
  await delay(120);
  await feed.evaluate(el => { el.scrollTop = 0; });
  await feed.locator(`article[data-item-id="${ids[0]}"]`).waitFor();
  await delay(100);
  await jumpBtn.waitFor({ state: 'visible' });
  await jumpBtn.click();
  await jumpBtn.waitFor({ state: 'hidden' });
  await feed.locator(`article[data-item-id="${ids.at(-1)}"]`).waitFor();
  const latest2 = await layout(feed);
  assert.equal(latest2.visible.at(-1)?.id, ids.at(-1));
  assert.ok(latest2.gap <= 1, `expected gap <= 1 after Grid round trip Jump to latest, got ${JSON.stringify(latest2)}`);
});

test('Back button, browser Back, Alt+Left, and sidebar return keep a 100-item stream reading position after 25 new posts arrive', { timeout: 30000 }, async t => {
  const hub = await workspace(t);
  const { page, feed, home } = hub;

  // Seed exactly 100 short text posts (non-virtualized single page).
  const db = new DatabaseSync(join(home, 'wzyrm.db'));
  const ids = [];
  try {
    db.exec('PRAGMA busy_timeout=5000; BEGIN IMMEDIATE');
    const channel = db.prepare("SELECT id FROM channels WHERE slug='general'").get().id;
    const insert = db.prepare(`INSERT INTO items(id,seq,channel_id,body,created_at,updated_at,source_device)
      VALUES(?,?,?,?,?,?,'Desk')`);
    for (let n = 1; n <= 100; n++) {
      const id = String(n).padStart(26, '0');
      ids.push(id);
      const stamp = new Date(Date.UTC(2026, 0, 1, 0, n * 60)).toISOString();
      insert.run(id, n, channel, `Post ${n}`, stamp, stamp);
    }
    db.exec(`INSERT INTO items_fts(item_id,body) SELECT id,body FROM items;
      UPDATE meta SET value='100' WHERE key='seq'; COMMIT`);
  } finally {
    db.close();
  }

  const initial = page.waitForResponse(r => {
    const url = new URL(r.url());
    return url.pathname.endsWith('/items') && url.searchParams.get('limit') === '100';
  });
  await page.goto('/#channel/general');
  const firstPage = await (await initial).json();
  assert.equal(firstPage.items.length, 100);
  assert.equal(firstPage.has_older, false);
  assert.equal(firstPage.has_newer, false);
  await feed.locator(`article[data-item-id="${ids[99]}"]`).waitFor();
  assert.ok((await layout(feed)).gap <= 1);

  // Scroll halfway up so mid-feed posts (~39..60) are visible.
  await feed.evaluate(el => {
    el.scrollTop = Math.round((el.scrollHeight - el.clientHeight) * 0.45);
  });
  const saved = await layout(feed);
  assert.ok(saved.top > 200 && saved.gap > 200, JSON.stringify(saved));
  assert.ok(saved.visible.length >= 4, JSON.stringify(saved));
  const [anchor, second] = saved.visible;
  const anchorNum = ids.indexOf(anchor.id) + 1;
  assert.ok(anchorNum >= 25 && anchorNum <= 65, `expected mid-feed post, got Post ${anchorNum}`);

  // Switch to channel B via sidebar.
  await page.locator('[data-channel-drop-slug="notes"]').click();
  await page.waitForURL('**/#channel/notes');

  // Add 25 new posts (Post 101..Post 125) to channel A from another client.
  for (let n = 101; n <= 125; n++) {
    const res = await page.request.post('/api/v1/channels/general/items', { data: { body: `Post ${n}` } });
    assert.ok(res.ok(), `failed creating Post ${n}`);
  }

  async function expectRestored(trigger, expectedAnchor, checkOffsets = [anchor, second]) {
    const around = page.waitForResponse(r => {
      const url = new URL(r.url());
      return url.pathname.endsWith('/items') && url.searchParams.get('around') === expectedAnchor.id;
    });
    await trigger();
    await page.waitForURL('**/#channel/general');
    const batch = await (await around).json();
    assert.ok(batch.items.some(row => row.id === expectedAnchor.id));
    await feed.locator(`article[data-item-id="${expectedAnchor.id}"]`).waitFor();
    await assertPosition(feed, ...checkOffsets);
    await page.getByRole('button', { name: 'Jump to latest' }).waitFor();
  }

  // 1) Return via Back button.
  await expectRestored(() => page.getByRole('button', { name: 'Back', exact: true }).click(), anchor);

  // 2) Forward to B, then return via browser Back.
  await page.getByRole('button', { name: 'Forward', exact: true }).click();
  await page.waitForURL('**/#channel/notes');
  await expectRestored(() => page.goBack(), anchor);

  // 3) Forward to B, then return via Alt+Left.
  await page.getByRole('button', { name: 'Forward', exact: true }).click();
  await page.waitForURL('**/#channel/notes');
  await expectRestored(() => page.keyboard.press('Alt+ArrowLeft'), anchor);

  // 4) Switch to B and return via sidebar click.
  await page.locator('[data-channel-drop-slug="notes"]').click();
  await page.waitForURL('**/#channel/notes');
  await expectRestored(() => page.locator('[data-channel-drop-slug="general"]').click(), anchor);

  // 5) Delete primary anchor post while away -> falls back cleanly to the next visible post.
  await page.locator('[data-channel-drop-slug="notes"]').click();
  await page.waitForURL('**/#channel/notes');
  assert.ok((await page.request.delete('/api/v1/items/' + anchor.id)).ok());
  await expectRestored(() => page.getByRole('button', { name: 'Back', exact: true }).click(), second, [second]);

  // 6) Delete fallback post too while away -> falls back gracefully to the latest page without error.
  await page.locator('[data-channel-drop-slug="notes"]').click();
  await page.waitForURL('**/#channel/notes');
  assert.ok((await page.request.delete('/api/v1/items/' + second.id)).ok());
  await page.getByRole('button', { name: 'Back', exact: true }).click();
  await page.waitForURL('**/#channel/general');
  await feed.locator('article[data-item-id]').first().waitFor();
});
