// Run with Playwright available to Node and WZYRM_TEST_DAEMON pointing at a freshly built wzyrmd.
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { after, before, test } from 'node:test';
import { setTimeout as delay } from 'node:timers/promises';
import { startHub } from './hub.mjs';

const req = createRequire(import.meta.url);
let chromium;
try {
  ({ chromium } = req('playwright'));
} catch {
  ({ chromium } = req('playwright-core'));
}

let browser;
before(async () => {
  browser = await chromium.launch({
    headless: true,
    executablePath: process.env.CHROMIUM_PATH || undefined
  });
});
after(() => browser?.close());

async function createFixture(t, { viewport = { width: 1280, height: 800 }, seed, allowConsoleErrors = false } = {}) {
  const hub = await startHub();
  const context = await browser.newContext({
    baseURL: hub.baseURL,
    viewport,
    serviceWorkers: 'block'
  });
  const pageErrors = [];
  const consoleErrors = [];
  context.setDefaultTimeout(8000);
  context.on('weberror', (event) => pageErrors.push(event.error().message));
  context.on('console', (msg) => {
    if (msg.type() === 'error' && !msg.text().includes('Failed to load resource: the server responded with a status of 404')) {
      consoleErrors.push(msg.text());
    }
  });
  t.after(async () => {
    for (const p of context.pages()) {
      await p.unrouteAll({ behavior: 'wait' }).catch(() => {});
    }
    await context.close();
    await hub.close();
    assert.deepEqual(pageErrors, []);
    if (!allowConsoleErrors) assert.deepEqual(consoleErrors, []);
  });
  await context.addInitScript((origin) => {
    if (location.origin !== origin) return;
    localStorage.wzyrm_updates_auto = 'false';
  }, hub.baseURL);

  const seeded = await seed?.(context.request, hub);
  const page = await context.newPage();
  await page.goto('/#channel/general');
  if (viewport.width >= 768) {
    await page.locator('[data-channel-drop-slug="general"]').waitFor();
  }
  await page.locator('main textarea').waitFor();
  return { page, hub, context, seeded };
}

async function saveNote(api, body, pinned = false) {
  const res = await api.post('/api/v1/channels/general/items', { data: { body, pinned } });
  assert.equal(res.status(), 201, await res.text());
  return res.json();
}

function seedManyPins(home, count) {
  const db = new DatabaseSync(join(home, 'wzyrm.db'));
  const ids = [];
  try {
    db.exec('PRAGMA busy_timeout=5000; BEGIN IMMEDIATE');
    const channel = db.prepare("SELECT id FROM channels WHERE slug='general'").get().id;
    const insert = db.prepare(
      `INSERT INTO items(id,seq,channel_id,body,pinned,pinned_at,pinned_by,created_at,updated_at,source_device)
       VALUES(?,?,?,?,1,?,'me',?,?,'Desk')`
    );
    for (let n = 1; n <= count; n++) {
      const id = '01PIN' + String(n).padStart(21, '0');
      ids.push({ n, id, body: `Pinned note #${n}` });
      const totalSec = n;
      const hr = String(Math.floor(totalSec / 3600)).padStart(2, '0');
      const min = String(Math.floor((totalSec % 3600) / 60)).padStart(2, '0');
      const sec = String(totalSec % 60).padStart(2, '0');
      const stamp = `2026-01-01T${hr}:${min}:${sec}.000000000Z`;
      insert.run(id, n, channel, `Pinned note #${n}`, stamp, stamp, stamp);
    }
    db.exec(`INSERT INTO items_fts(item_id,body) SELECT id,body FROM items;
      UPDATE meta SET value='${count}' WHERE key='seq'; COMMIT`);
  } finally {
    db.close();
  }
  return ids;
}

function readActiveMeta(page) {
  return page.evaluate(() => {
    const el = document.activeElement;
    const drawer = document.querySelector('[data-wzyrm-part="pinned-drawer"]');
    const feed = document.querySelector('[data-wzyrm-part="feed"]');
    const article = el?.closest?.('article[data-pinned-id]');
    return {
      tag: el?.tagName ?? null,
      ariaLabel: el?.getAttribute?.('aria-label') ?? null,
      title: el?.getAttribute?.('title') ?? null,
      text: el?.textContent?.trim() ?? null,
      pinnedAction: el instanceof HTMLElement ? el.dataset.pinnedAction ?? null : null,
      pinnedId: article instanceof HTMLElement ? article.dataset.pinnedId ?? null : null,
      isArticle: el?.tagName === 'ARTICLE',
      inDrawer: Boolean(drawer && el && drawer.contains(el)),
      inFeed: Boolean(feed && el && feed.contains(el)),
      inComposer: Boolean(el?.closest?.('main textarea'))
    };
  });
}

test('Issue #57: keyboard unpin in Pinned drawer keeps focus on next/prev row or Close and never leaks ArrowDown/Tab/Escape to the feed', async (t) => {
  const { page, seeded } = await createFixture(t, {
    seed: async (api) => {
      const marker = await saveNote(api, 'Marker 1', false);
      await delay(15);
      const pin1 = await saveNote(api, 'Pin 1', true);
      await delay(15);
      const pin2 = await saveNote(api, 'Pin 2', true);
      await delay(15);
      const pin3 = await saveNote(api, 'Pin 3', true);
      await delay(15);
      const pin4 = await saveNote(api, 'Pin 4', true);
      return { marker, pin1, pin2, pin3, pin4 };
    }
  });

  await page.locator('[data-wzyrm-part="feed"]').getByText('Marker 1', { exact: true }).waitFor();
  const drawer = page.locator('[data-wzyrm-part="pinned-drawer"]');
  const composer = page.locator('main textarea');

  // 1. Focus composer and open Pinned drawer via Ctrl+Shift+P -> focus starts on Close pinned drawer
  await composer.focus();
  await page.keyboard.press('ControlOrMeta+Shift+P');
  await drawer.waitFor();
  await drawer.locator('article[data-pinned-id]').nth(3).waitFor();
  await page.waitForFunction(() => document.activeElement?.getAttribute('aria-label') === 'Close pinned drawer');

  // 2. Press Tab twice -> passes Jump, lands on Unpin item in first pinned card (Pin 4)
  await page.keyboard.press('Tab');
  await page.keyboard.press('Tab');
  let meta = await readActiveMeta(page);
  assert.equal(meta.inDrawer, true);
  assert.equal(meta.pinnedId, seeded.pin4.id);
  assert.equal(meta.pinnedAction, 'unpin');
  assert.equal(meta.ariaLabel, 'Unpin item');

  // 3. Unpin row 1 of 4 (Pin 4) via Enter -> focus lands on row 2 (Pin 3) Unpin item (NOT BODY)
  await page.keyboard.press('Enter');
  await drawer.locator(`article[data-pinned-id="${seeded.pin4.id}"]`).waitFor({ state: 'detached' });
  meta = await readActiveMeta(page);
  assert.notEqual(meta.tag, 'BODY', `focus dropped to BODY after unpinning row 1: ${JSON.stringify(meta)}`);
  assert.equal(meta.inDrawer, true);
  assert.equal(meta.inFeed, false);
  assert.equal(meta.pinnedId, seeded.pin3.id);
  assert.equal(meta.pinnedAction, 'unpin');

  // 4. Press ArrowDown -> navigates inside Pinned drawer to Pin 2 (NEVER feed's Marker 1)
  await page.keyboard.press('ArrowDown');
  meta = await readActiveMeta(page);
  assert.equal(meta.inDrawer, true, `ArrowDown leaked out of Pinned drawer: ${JSON.stringify(meta)}`);
  assert.equal(meta.inFeed, false, `ArrowDown leaked into feed: ${JSON.stringify(meta)}`);
  assert.equal(meta.isArticle, true);
  assert.equal(meta.pinnedId, seeded.pin2.id);

  // 5. Press Tab -> stays inside Pinned drawer on Pin 2's Jump (NEVER feed's Copy content)
  await page.keyboard.press('Tab');
  meta = await readActiveMeta(page);
  assert.equal(meta.inDrawer, true, `Tab leaked out of Pinned drawer: ${JSON.stringify(meta)}`);
  assert.equal(meta.inFeed, false, `Tab leaked into feed: ${JSON.stringify(meta)}`);
  assert.equal(meta.pinnedId, seeded.pin2.id);
  assert.equal(meta.pinnedAction, 'jump');

  // 6. Unpin middle row (Pin 2 of [Pin 3, Pin 2, Pin 1]) -> focus lands on next row (Pin 1) Unpin item
  await page.keyboard.press('Tab');
  meta = await readActiveMeta(page);
  assert.equal(meta.pinnedId, seeded.pin2.id);
  assert.equal(meta.pinnedAction, 'unpin');
  await page.keyboard.press('Enter');
  await drawer.locator(`article[data-pinned-id="${seeded.pin2.id}"]`).waitFor({ state: 'detached' });
  meta = await readActiveMeta(page);
  assert.equal(meta.inDrawer, true);
  assert.equal(meta.pinnedId, seeded.pin1.id);
  assert.equal(meta.pinnedAction, 'unpin');

  // 7. Unpin last row (Pin 1 of [Pin 3, Pin 1]) -> falls back to previous row (Pin 3) Unpin item
  await page.keyboard.press('Enter');
  await drawer.locator(`article[data-pinned-id="${seeded.pin1.id}"]`).waitFor({ state: 'detached' });
  meta = await readActiveMeta(page);
  assert.equal(meta.inDrawer, true);
  assert.equal(meta.pinnedId, seeded.pin3.id);
  assert.equal(meta.pinnedAction, 'unpin');

  // ArrowUp / ArrowDown on single remaining row stay inside drawer
  await page.keyboard.press('ArrowUp');
  meta = await readActiveMeta(page);
  assert.equal(meta.inDrawer, true);
  assert.equal(meta.isArticle, true);
  assert.equal(meta.pinnedId, seeded.pin3.id);

  // 8. Unpin final remaining pin (Pin 3 -> empty state) -> focus lands on Close pinned drawer
  await page.keyboard.press('Tab');
  await page.keyboard.press('Tab');
  meta = await readActiveMeta(page);
  assert.equal(meta.pinnedId, seeded.pin3.id);
  assert.equal(meta.pinnedAction, 'unpin');
  await page.keyboard.press('Enter');
  await drawer.getByText('No pinned items', { exact: true }).waitFor();
  meta = await readActiveMeta(page);
  assert.notEqual(meta.tag, 'BODY', `empty state dropped focus to BODY: ${JSON.stringify(meta)}`);
  assert.equal(meta.inDrawer, true);
  assert.equal(meta.ariaLabel, 'Close pinned drawer');

  // ArrowDown in empty state must not leak focus to the feed
  await page.keyboard.press('ArrowDown');
  meta = await readActiveMeta(page);
  assert.equal(meta.inFeed, false);
  assert.equal(meta.ariaLabel, 'Close pinned drawer');

  // 9. Escape closes the drawer cleanly and restores focus back to the composer opener
  await page.keyboard.press('Escape');
  await drawer.waitFor({ state: 'detached' });
  meta = await readActiveMeta(page);
  assert.equal(meta.inComposer, true, `Escape should restore focus to composer opener, got ${JSON.stringify(meta)}`);
});

test('Issue #57: remote live WS unpin/delete preserves matching Jump/card focus and falls back to Close + opener restore', async (t) => {
  const { page, context, seeded } = await createFixture(t, {
    seed: async (api) => {
      const r1 = await saveNote(api, 'Remote 1', true);
      await delay(15);
      const r2 = await saveNote(api, 'Remote 2', true);
      await delay(15);
      const r3 = await saveNote(api, 'Remote 3', true);
      await delay(15);
      const r4 = await saveNote(api, 'Remote 4 #focuscheck', true);
      return { r1, r2, r3, r4 };
    }
  });

  const openBtn = page.getByRole('button', { name: 'Pinned items', exact: true });
  await openBtn.focus();
  await page.keyboard.press('Enter');
  const drawer = page.locator('[data-wzyrm-part="pinned-drawer"]');
  await drawer.locator('article[data-pinned-id]').nth(3).waitFor();
  await page.waitForFunction(() => document.activeElement?.getAttribute('aria-label') === 'Close pinned drawer');

  // Focus Jump on Remote 4 (row 1), then remotely unpin Remote 4 -> focus lands on Remote 3 Jump
  await page.keyboard.press('Tab');
  let meta = await readActiveMeta(page);
  assert.equal(meta.pinnedId, seeded.r4.id);
  assert.equal(meta.pinnedAction, 'jump');

  const unpin4 = await context.request.patch(`/api/v1/items/${seeded.r4.id}`, { data: { pinned: false } });
  assert.equal(unpin4.status(), 200);
  await drawer.locator(`article[data-pinned-id="${seeded.r4.id}"]`).waitFor({ state: 'detached' });
  meta = await readActiveMeta(page);
  assert.equal(meta.inDrawer, true);
  assert.equal(meta.pinnedId, seeded.r3.id);
  assert.equal(meta.pinnedAction, 'jump');

  // ArrowDown to card focus on Remote 2, then remotely delete Remote 2 -> focus lands on Remote 1 article
  await page.keyboard.press('ArrowDown');
  meta = await readActiveMeta(page);
  assert.equal(meta.isArticle, true);
  assert.equal(meta.pinnedId, seeded.r2.id);

  const del2 = await context.request.delete(`/api/v1/items/${seeded.r2.id}`);
  assert.equal(del2.status(), 200);
  await drawer.locator(`article[data-pinned-id="${seeded.r2.id}"]`).waitFor({ state: 'detached' });
  meta = await readActiveMeta(page);
  assert.equal(meta.inDrawer, true);
  assert.equal(meta.isArticle, true);
  assert.equal(meta.pinnedId, seeded.r1.id);

  // Remotely unpin Remote 3 (unfocused) then Remote 1 (last focused item) -> Close pinned drawer
  assert.equal((await context.request.patch(`/api/v1/items/${seeded.r3.id}`, { data: { pinned: false } })).status(), 200);
  await drawer.locator(`article[data-pinned-id="${seeded.r3.id}"]`).waitFor({ state: 'detached' });
  meta = await readActiveMeta(page);
  assert.equal(meta.pinnedId, seeded.r1.id);

  assert.equal((await context.request.patch(`/api/v1/items/${seeded.r1.id}`, { data: { pinned: false } })).status(), 200);
  await drawer.getByText('No pinned items', { exact: true }).waitFor();
  meta = await readActiveMeta(page);
  assert.equal(meta.ariaLabel, 'Close pinned drawer');

  // Escape restores focus to the header Pinned items button that opened the drawer
  await page.keyboard.press('Escape');
  await drawer.waitFor({ state: 'detached' });
  meta = await readActiveMeta(page);
  assert.equal(meta.ariaLabel, 'Pinned items');
});

test('Issue #57: narrow covering drawer (<720px) and nested tag-button focus recover cleanly on unpin', async (t) => {
  const { page, context, seeded } = await createFixture(t, {
    viewport: { width: 560, height: 760 },
    seed: async (api) => {
      const a = await saveNote(api, 'Narrow pin A', true);
      await delay(15);
      const b = await saveNote(api, 'Narrow pin B #focuscheck', true);
      return { a, b };
    }
  });

  await page.locator('[data-wzyrm-part="feed"]').getByText('Narrow pin A', { exact: true }).waitFor();
  const composer = page.locator('main textarea');
  await composer.focus();
  await page.keyboard.press('ControlOrMeta+Shift+P');
  const drawer = page.locator('[data-wzyrm-part="pinned-drawer"]');
  await drawer.locator('article[data-pinned-id]').nth(1).waitFor();
  await page.waitForFunction(() => document.activeElement?.getAttribute('aria-label') === 'Close pinned drawer');

  // Focus the nested #focuscheck tag button inside row 1 (pin B), then remotely unpin pin B -> recovers to pin A article
  const tagBtn = drawer.locator(`article[data-pinned-id="${seeded.b.id}"] button.mention`, { hasText: 'focuscheck' });
  await tagBtn.focus();
  assert.equal((await context.request.patch(`/api/v1/items/${seeded.b.id}`, { data: { pinned: false } })).status(), 200);
  await drawer.locator(`article[data-pinned-id="${seeded.b.id}"]`).waitFor({ state: 'detached' });
  let meta = await readActiveMeta(page);
  assert.equal(meta.inDrawer, true);
  assert.equal(meta.isArticle, true);
  assert.equal(meta.pinnedId, seeded.a.id);

  // Unpin the last remaining pin (pin A) in narrow covering mode -> lands on Close pinned drawer (not BODY or aside)
  await page.keyboard.press('Tab');
  await page.keyboard.press('Tab');
  meta = await readActiveMeta(page);
  assert.equal(meta.pinnedId, seeded.a.id);
  assert.equal(meta.pinnedAction, 'unpin');
  await page.keyboard.press('Enter');
  await drawer.getByText('No pinned items', { exact: true }).waitFor();
  meta = await readActiveMeta(page);
  assert.equal(meta.ariaLabel, 'Close pinned drawer');

  await page.keyboard.press('Escape');
  await drawer.waitFor({ state: 'detached' });
  meta = await readActiveMeta(page);
  assert.equal(meta.inComposer, true);
});

test('Issues #58, #60, #57: 241 pins across 3 pages keep Load more focus, preserve all 240 rows & scroll on page-3 unpin, and preserve pages on re-pin', { timeout: 25000 }, async (t) => {
  const { page, context, seeded } = await createFixture(t, {
    seed: async (_api, hub) => seedManyPins(hub.home, 241)
  });

  const byNum = new Map(seeded.map((entry) => [entry.n, entry]));
  const drawer = page.locator('[data-wzyrm-part="pinned-drawer"]');
  const articles = drawer.locator('article[data-pinned-id]');
  const loadMore = drawer.getByRole('button', { name: 'Load more pins', exact: true });
  const scroller = drawer.locator('div.overflow-y-auto');

  await page.locator('main textarea').focus();
  await page.keyboard.press('ControlOrMeta+Shift+P');
  await drawer.waitFor();
  await articles.nth(99).waitFor();
  assert.equal(await articles.count(), 100);
  await loadMore.waitFor();

  // Issue #60 (intermediate boundary 100 -> 200, button stays): Enter on Load more moves focus to #141 (first newly loaded pin)
  await loadMore.scrollIntoViewIfNeeded();
  await loadMore.focus();
  await page.keyboard.press('Enter');
  await articles.nth(199).waitFor();
  assert.equal(await articles.count(), 200);
  assert.equal(await loadMore.count(), 1);

  let meta = await readActiveMeta(page);
  assert.notEqual(meta.tag, 'BODY', `Load more (100->200) dropped focus to BODY: ${JSON.stringify(meta)}`);
  assert.equal(meta.inDrawer, true);
  assert.equal(meta.isArticle, true);
  assert.equal(meta.pinnedId, byNum.get(141).id, `expected first new page-2 pin (#141), got ${JSON.stringify(meta)}`);

  // ArrowDown from #141 immediately moves to #140 inside Pinned drawer
  await page.keyboard.press('ArrowDown');
  meta = await readActiveMeta(page);
  assert.equal(meta.inDrawer, true);
  assert.equal(meta.pinnedId, byNum.get(140).id);

  // Issue #60 (final boundary 200 -> 241, button disappears): Enter on Load more moves focus to #41 (first newly loaded pin)
  await loadMore.scrollIntoViewIfNeeded();
  await loadMore.focus();
  await page.keyboard.press('Enter');
  await articles.nth(240).waitFor();
  assert.equal(await articles.count(), 241);
  await loadMore.waitFor({ state: 'detached' });

  meta = await readActiveMeta(page);
  assert.notEqual(meta.tag, 'BODY', `Load more (200->241) dropped focus to BODY: ${JSON.stringify(meta)}`);
  assert.equal(meta.inDrawer, true);
  assert.equal(meta.isArticle, true);
  assert.equal(meta.pinnedId, byNum.get(41).id, `expected first new page-3 pin (#41), got ${JSON.stringify(meta)}`);

  await page.keyboard.press('ArrowDown');
  meta = await readActiveMeta(page);
  assert.equal(meta.inDrawer, true);
  assert.equal(meta.pinnedId, byNum.get(40).id);

  // Issue #58 + #57: scroll to older page-3 item #22, unpin via keyboard -> 240 rows stay loaded, no jump, focus lands on #21 Unpin
  const row22 = drawer.locator(`article[data-pinned-id="${byNum.get(22).id}"]`);
  await row22.scrollIntoViewIfNeeded();
  const scrollBefore = await scroller.evaluate((el) => el.scrollTop);
  assert.ok(scrollBefore > 5000, `expected scrolled deep into page 3, got scrollTop=${scrollBefore}`);

  await row22.getByRole('button', { name: 'Unpin item', exact: true }).focus();
  await page.keyboard.press('Enter');
  await row22.waitFor({ state: 'detached' });
  // Wait briefly to confirm no delayed silent reload truncates pages 2-3 back to 100
  await delay(300);

  assert.equal(await articles.count(), 240, 'unpinning page-3 item must preserve all 240 remaining pins (not truncate to 100)');
  assert.equal(await loadMore.count(), 0, 'Load more pins must not reappear when all pages are loaded');
  assert.equal(await drawer.locator('.workspace-header .font-mono-meta').textContent().then((s) => s?.trim()), '240');

  const scrollAfter = await scroller.evaluate((el) => el.scrollTop);
  assert.ok(
    Math.abs(scrollAfter - scrollBefore) < 160,
    `scroll viewport jumped after unpinning #22: before=${scrollBefore}, after=${scrollAfter}`
  );
  for (const visibleNum of [25, 24, 21]) {
    const visible = await drawer.locator(`article[data-pinned-id="${byNum.get(visibleNum).id}"]`).evaluate((el) => {
      const box = el.getBoundingClientRect();
      const parent = el.closest('div.overflow-y-auto').getBoundingClientRect();
      return box.bottom > parent.top && box.top < parent.bottom;
    });
    assert.equal(visible, true, `expected Pin #${visibleNum} to remain in viewport after unpinning #22`);
  }

  // Focus landed cleanly on #21's Unpin item and ArrowDown reaches #20
  meta = await readActiveMeta(page);
  assert.equal(meta.inDrawer, true);
  assert.equal(meta.pinnedId, byNum.get(21).id);
  assert.equal(meta.pinnedAction, 'unpin');

  await page.keyboard.press('ArrowDown');
  meta = await readActiveMeta(page);
  assert.equal(meta.inDrawer, true);
  assert.equal(meta.isArticle, true);
  assert.equal(meta.pinnedId, byNum.get(20).id);

  // Re-pinning #22 via API preserves all 240 loaded rows and inserts #22 at the top (241 total)
  const repin = await context.request.patch(`/api/v1/items/${byNum.get(22).id}`, { data: { pinned: true } });
  assert.equal(repin.status(), 200);
  await articles.nth(240).waitFor();
  assert.equal(await articles.count(), 241);
  assert.equal(await articles.first().getAttribute('data-pinned-id'), byNum.get(22).id);
});

test('Issues #58 & #60: unpinning page-1 cursor anchor keeps Load more cursor exact (no gaps/duplicates) and respects mid-load user focus move', { timeout: 25000 }, async (t) => {
  const { page, seeded } = await createFixture(t, {
    seed: async (_api, hub) => seedManyPins(hub.home, 241)
  });

  const byNum = new Map(seeded.map((entry) => [entry.n, entry]));
  const drawer = page.locator('[data-wzyrm-part="pinned-drawer"]');
  const articles = drawer.locator('article[data-pinned-id]');
  const loadMore = drawer.getByRole('button', { name: 'Load more pins', exact: true });

  await page.locator('main textarea').focus();
  await page.keyboard.press('ControlOrMeta+Shift+P');
  await drawer.waitFor();
  await articles.nth(99).waitFor();
  assert.equal(await articles.count(), 100);
  assert.equal(await drawer.locator('.workspace-header .font-mono-meta').textContent().then((s) => s?.trim()), '241');

  // Unpin #142 (the exact 100th / tail cursor anchor item of page 1!)
  const row142 = drawer.locator(`article[data-pinned-id="${byNum.get(142).id}"]`);
  await row142.scrollIntoViewIfNeeded();
  await row142.getByRole('button', { name: 'Unpin item', exact: true }).focus();
  await page.keyboard.press('Enter');
  await row142.waitFor({ state: 'detached' });

  assert.equal(await articles.count(), 99);
  assert.equal(await drawer.locator('.workspace-header .font-mono-meta').textContent().then((s) => s?.trim()), '240');
  let meta = await readActiveMeta(page);
  assert.equal(meta.pinnedId, byNum.get(143).id);
  assert.equal(meta.pinnedAction, 'unpin');

  // Click/Enter Load more pins -> cursor advanced cleanly to #143 (zero 404, zero duplicates, zero gaps!)
  const page2Requests = [];
  page.on('response', (res) => {
    if (res.url().includes('lens=pinned') && res.url().includes('before_id=')) {
      page2Requests.push({ url: res.url(), status: res.status() });
    }
  });
  await loadMore.scrollIntoViewIfNeeded();
  await loadMore.focus();
  await page.keyboard.press('Enter');
  await articles.nth(198).waitFor();
  assert.equal(await articles.count(), 199);
  assert.equal(page2Requests.length, 1);
  assert.equal(page2Requests[0].status, 200, `expected 200 with advanced cursor, got ${JSON.stringify(page2Requests[0])}`);
  assert.ok(page2Requests[0].url.includes(`before_id=${byNum.get(143).id}`), `expected cursor #143, got ${page2Requests[0].url}`);

  // Confirm all 199 IDs are unique, #142 is absent, #143 and #141 are adjacent, and #141 received focus
  const loadedIds = await articles.evaluateAll((els) => els.map((el) => el.dataset.pinnedId));
  assert.equal(new Set(loadedIds).size, 199);
  assert.equal(loadedIds.includes(byNum.get(142).id), false);
  assert.equal(loadedIds[98], byNum.get(143).id);
  assert.equal(loadedIds[99], byNum.get(141).id);
  meta = await readActiveMeta(page);
  assert.equal(meta.pinnedId, byNum.get(141).id);
  assert.equal(meta.isArticle, true);

  // Issue #60 mid-load focus respect: hold page-3 Load more response, move focus to composer mid-load -> focus stays in composer!
  const held = Promise.withResolvers();
  await page.route(
    (url) => url.searchParams.get('lens') === 'pinned' && url.searchParams.has('before_id'),
    async (route) => {
      const response = await route.fetch();
      held.resolve({ route, response });
    },
    { times: 1 }
  );

  await loadMore.scrollIntoViewIfNeeded();
  await loadMore.focus();
  await page.keyboard.press('Enter');
  const { route, response } = await held.promise;

  // User deliberately clicks composer while page 3 is still loading
  const composer = page.locator('main textarea');
  await composer.click();
  meta = await readActiveMeta(page);
  assert.equal(meta.inComposer, true);

  // Complete page-3 load -> all 240 items load, Load more disappears, and focus remains in composer (never stolen!)
  await route.fulfill({ response });
  await articles.nth(239).waitFor();
  await loadMore.waitFor({ state: 'detached' });
  const finalIds = await articles.evaluateAll((els) => els.map((el) => el.dataset.pinnedId));
  assert.equal(finalIds.length, 240);
  assert.equal(new Set(finalIds).size, 240);
  assert.equal(finalIds.includes(byNum.get(142).id), false);
  assert.equal(finalIds[239], byNum.get(1).id);

  meta = await readActiveMeta(page);
  assert.equal(meta.inComposer, true, `mid-load focus move to composer must be respected, got ${JSON.stringify(meta)}`);
});

test('Issue #60: Load more pins restores focus to button on 503 error and respects mid-load in-drawer ArrowUp focus move', { timeout: 25000 }, async (t) => {
  const { page, seeded } = await createFixture(t, {
    allowConsoleErrors: true,
    seed: async (_api, hub) => seedManyPins(hub.home, 241)
  });

  const byNum = new Map(seeded.map((entry) => [entry.n, entry]));
  const drawer = page.locator('[data-wzyrm-part="pinned-drawer"]');
  const articles = drawer.locator('article[data-pinned-id]');
  const loadMore = drawer.getByRole('button', { name: 'Load more pins', exact: true });

  await page.locator('main textarea').focus();
  await page.keyboard.press('ControlOrMeta+Shift+P');
  await drawer.waitFor();
  await articles.nth(99).waitFor();

  // 1. Fail first Load more with 503 -> focus returns cleanly to Load more pins (NOT BODY)
  await page.route(
    (url) => url.searchParams.get('lens') === 'pinned' && url.searchParams.has('before_id'),
    async (route) => {
      await route.fulfill({ status: 503, contentType: 'application/json', body: JSON.stringify({ error: 'Hub temporarily busy' }) });
    },
    { times: 1 }
  );
  await loadMore.scrollIntoViewIfNeeded();
  await loadMore.focus();
  await page.keyboard.press('Enter');
  await drawer.locator('[role="alert"]').waitFor();
  let meta = await readActiveMeta(page);
  assert.notEqual(meta.tag, 'BODY', `503 Load more must not drop focus to BODY: ${JSON.stringify(meta)}`);
  assert.equal(meta.inDrawer, true);
  assert.equal(meta.text, 'Load more pins');

  // 2. Retry via Enter while holding page-2 response; press ArrowUp mid-load to move to #142 inside drawer -> respected!
  const held = Promise.withResolvers();
  await page.route(
    (url) => url.searchParams.get('lens') === 'pinned' && url.searchParams.has('before_id'),
    async (route) => {
      const response = await route.fetch();
      held.resolve({ route, response });
    },
    { times: 1 }
  );
  await page.keyboard.press('Enter');
  const { route, response } = await held.promise;
  await page.keyboard.press('ArrowUp');
  meta = await readActiveMeta(page);
  assert.equal(meta.inDrawer, true);
  assert.equal(meta.isArticle, true);
  assert.equal(meta.pinnedId, byNum.get(142).id);

  await route.fulfill({ response });
  await articles.nth(199).waitFor();
  meta = await readActiveMeta(page);
  assert.equal(meta.pinnedId, byNum.get(142).id, `in-drawer ArrowUp mid-load must be respected, got ${JSON.stringify(meta)}`);
});
