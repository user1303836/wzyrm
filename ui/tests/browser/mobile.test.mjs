// Run with Playwright available to Node and WZYRM_TEST_DAEMON pointing at a freshly built wzyrmd.
import { after, before, test } from 'node:test';
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { setTimeout as delay } from 'node:timers/promises';
import { startHub } from './hub.mjs';
import { generateSyntheticPng, generateSyntheticWav } from './themeFixture.mjs';

const { chromium } = createRequire(import.meta.url)('playwright');
const feed = '[data-wzyrm-part="feed"]';
const header = '[data-wzyrm-part="header"]';
const lightbox = '[data-wzyrm-part="lightbox"]';
let browser, hub, gallery;

async function save(body, files = []) {
  const data = new FormData();
  data.set('body', body);
  for (const [name, type, bytes] of files) data.append('files', new Blob([bytes], { type }), name);
  const res = await fetch(hub.baseURL + '/api/v1/channels/general/items', { method: 'POST', body: data });
  assert.ok(res.ok);
  return res.json();
}

before(async () => {
  hub = await startHub();
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
  const photo = i => ['frame-' + i + '.png', 'image/png',
    generateSyntheticPng(840, 560, (x, y) => [i * 26, y >> 2, x >> 2])];
  await save('Field recordings\n\n' + 'Recording notes for tomorrow.\n\n'.repeat(30));
  await save('Export\n\n~~~js\nconst source = "' + 'coastline'.repeat(20) + '";\n~~~');
  await save('Room tone', [['pier.wav', 'audio/wav', generateSyntheticWav()]]);
  await save('Earlier frame', [photo(0)]);
  gallery = await save('Contact sheet', Array.from({ length: 7 }, (_, i) => photo(i + 1)));
  const db = new DatabaseSync(join(hub.home, 'wzyrm.db'));
  try {
    db.exec('PRAGMA busy_timeout = 5000');
    const url = 'https://x.com/fieldnotes/status/7';
    db.prepare('UPDATE items SET body=?, source_device=? WHERE id=?').run(url, 'studio-mac', gallery.id);
    db.prepare(`INSERT INTO link_embeds
      (id, item_id, url, domain, title, description, status, media_hydrated, created_at)
      VALUES (?, ?, ?, 'x.com', 'Field Notes (@fieldnotes)', ?, 'ready', 1, ?)`)
      .run('contact-sheet', gallery.id, url, 'Seven views of the shore after sunset. '.repeat(5), new Date().toISOString());
  } finally {
    db.close();
  }
});

after(async () => {
  await browser?.close();
  await hub?.close();
});

async function phone(t, { width = 412, height = 915, native = false, reducedMotion, insets } = {}) {
  const page = await browser.newPage({
    baseURL: hub.baseURL, viewport: { width, height }, isMobile: true, hasTouch: true, serviceWorkers: 'block',
    userAgent: 'Mozilla/5.0 (Linux; Android 15) AppleWebKit/537.36 Chrome/156.0 Mobile Safari/537.36' +
      (native ? ' wzyrm-android/0.4.31' : ''), reducedMotion
  });
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  t.after(async () => { await page.close(); assert.deepEqual(errors, []); });
  const cdp = await page.context().newCDPSession(page);
  if (insets) await cdp.send('Emulation.setSafeAreaInsetsOverride', { insets });
  page.setDefaultTimeout(5000);
  await page.goto('/');
  const card = page.locator(`article[data-item-id="${gallery.id}"]`);
  await card.locator('.photo img').last().waitFor();
  await page.locator('main textarea').waitFor();
  await page.locator(feed).evaluate(el => el.scrollTop = el.scrollHeight);
  return { page, cdp, card };
}

for (const native of [true, false]) {
  test((native ? 'Android WebView' : 'browser') + ' applies safe areas once and keeps mobile controls and media in bounds', async t => {
    const { page, cdp, card } = await phone(t, { native });
    for (const [width, height, top, right, bottom, left] of [
      [360, 800, 32, 0, 20, 0], [390, 844, 0, 0, 0, 0], [412, 915, 35, 0, 48, 0],
      [430, 932, 36, 0, 18, 0], [915, 412, 0, 48, 0, 32]
    ]) {
      await page.setViewportSize({ width, height });
      await cdp.send('Emulation.setSafeAreaInsetsOverride', { insets: { top, right, bottom, left } });
      for (const theme of ['light', 'dark', 'charcoal', 'paper', 'mono']) {
        const result = await card.evaluate(async (article, theme) => {
          document.documentElement.dataset.theme = theme;
          await new Promise(done => requestAnimationFrame(() => requestAnimationFrame(done)));
          const bar = document.querySelector('main header');
          const title = bar.querySelector('h1');
          const status = document.querySelector('[data-wzyrm-part="status-strip"]');
          const feed = document.querySelector('[data-wzyrm-part="feed"]');
          const grid = article.querySelector('.photo').parentElement;
          const link = article.querySelector('[data-link-embed]');
          const margins = el => {
            const rect = el.getBoundingClientRect();
            const box = feed.getBoundingClientRect();
            return [rect.left - box.left, box.right - rect.right];
          };
          return {
            title: title.innerText, clipped: title.scrollWidth > title.clientWidth,
            buttons: [...bar.querySelectorAll('button')].filter(b => b.offsetWidth)
              .every(b => b.offsetHeight >= 44 && b.offsetWidth >= 44),
            checks: article.querySelectorAll('[data-attachment-select]').length,
            visible: [...article.querySelectorAll('[data-attachment-select]')].filter(b => b.offsetWidth).length,
            grid: margins(grid), link: margins(link),
            overflow: [document.documentElement, feed, bar, status, grid, link].some(el => el.scrollWidth > el.clientWidth),
            insets: [bar.getBoundingClientRect().top, innerWidth - bar.getBoundingClientRect().right,
              innerHeight - status.getBoundingClientRect().bottom, bar.getBoundingClientRect().left]
          };
        }, theme);
        const info = JSON.stringify({ width, height, theme, result });
        assert.deepEqual(result.insets, native ? [0, 0, 0, 0] : [top, right, bottom, left], info);
        assert.equal(result.title, 'general', info);
        assert.ok(!result.clipped && !result.overflow && result.buttons, info);
        assert.equal(result.checks, 7);
        assert.equal(result.visible, 0);
        for (const [l, r] of [result.grid, result.link]) {
          assert.ok(Math.abs(l - r) <= 1 && (width > 500 || l <= 20), info);
        }
      }
    }
    await page.setViewportSize({ width: 360, height: 800 });
    await cdp.send('Emulation.setSafeAreaInsetsOverride', { insets: {} });
    await page.locator('main textarea').fill('Keyboard test');
    await page.setViewportSize({ width: 360, height: 400 });
    const save = await page.getByRole('button', { name: 'Save', exact: true }).boundingBox();
    const status = await page.locator('[data-wzyrm-part="status-strip"]').boundingBox();
    assert.ok(save.y + save.height <= status.y && status.y + status.height === 400);
    await page.locator(header + ' [data-view-switch]').tap();
    await page.getByRole('menuitemradio', { name: 'Grid' }).tap();
    await page.locator('[data-sheet-cell]').first().waitFor();
    assert.equal(await page.locator('[data-sheet-cell] [data-attachment-select]:visible').count(), 0);
  });
}

async function touch(cdp, type, ...touchPoints) {
  await cdp.send('Input.dispatchTouchEvent', { type, touchPoints });
}

test('a long press and Select enable the touch checkboxes without opening the preview', async t => {
  const { page, card, cdp } = await phone(t);
  const photo = card.locator('.photo').first();
  const box = await photo.boundingBox();
  await touch(cdp, 'touchStart', { x: box.x + 12, y: box.y + 12 });
  const select = page.getByRole('menuitem', { name: 'Select', exact: true });
  await select.waitFor();
  await touch(cdp, 'touchEnd');
  await select.tap();
  assert.equal(await card.locator('[data-attachment-select]:visible').count(), 7);
  await photo.getByRole('button', { name: /^Deselect/ }).tap();
  assert.equal(await card.locator('[data-attachment-select]:visible').count(), 0);
  assert.equal(await page.locator(lightbox).count(), 0);
});
