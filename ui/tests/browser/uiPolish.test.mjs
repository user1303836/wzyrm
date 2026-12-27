// Run with Playwright (or playwright-core) available to Node and WZYRM_TEST_DAEMON pointing at a built wzyrmd.
import { after, before, test } from 'node:test';
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { startHub } from './hub.mjs';
import { longPressSelect } from './touch.mjs';
import { generateSyntheticPng } from './themeFixture.mjs';

const require = createRequire(import.meta.url);
let chromium;
try { ({ chromium } = require('playwright')); } catch { ({ chromium } = require('playwright-core')); }

let browser, hub;

async function save(body, files = []) {
  const data = new FormData();
  data.set('body', body);
  for (const [name, type, bytes] of files) data.append('files', new Blob([bytes], { type }), name);
  const res = await fetch(hub.baseURL + '/api/v1/channels/general/items', { method: 'POST', body: data });
  assert.ok(res.ok, `save failed: ${res.status}`);
  return res.json();
}

before(async () => {
  hub = await startHub();
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
  const pngA = generateSyntheticPng(120, 90, (x, y) => [210, y * 2, x * 2]);
  const pngB = generateSyntheticPng(120, 90, (x, y) => [x * 2, 180, y * 2]);
  await save('Two PNG screenshots', [
    ['alpha.png', 'image/png', pngA],
    ['beta.png', 'image/png', pngB]
  ]);
  await save('Six text notes', Array.from({ length: 6 }, (_, i) => [
    `doc-${i + 1}.txt`, 'text/plain', Buffer.from(`note body ${i + 1}`)
  ]));
  // Bring total files to 48 for the phone landscape scroll check (#34).
  for (let batch = 0; batch < 4; batch++) {
    await save(`Batch ${batch + 1}`, Array.from({ length: 10 }, (_, i) => {
      const n = String(batch * 10 + i + 1).padStart(2, '0');
      return [`archive-${n}.txt`, 'text/plain', Buffer.from(`archive payload ${n}`)];
    }));
  }
});

after(async () => {
  await browser?.close();
  await hub?.close();
});

test('browser selection copy uses honest labels, tooltip, and clipboard feedback across PNGs, text files, fallback, and denial (#33)', async t => {
  const page = await browser.newPage({
    baseURL: hub.baseURL,
    viewport: { width: 1280, height: 800 },
    serviceWorkers: 'block'
  });
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  t.after(async () => { await page.close(); assert.deepEqual(errors, []); });
  page.setDefaultTimeout(6000);

  await page.addInitScript(() => {
    window.__clipMode = { denyImage: false, denyText: false, denyExec: false };
    window.__clipLog = [];
    class MockClipboardItem {
      constructor(items) { this.items = items; }
    }
    Object.defineProperty(window, 'ClipboardItem', { configurable: true, value: MockClipboardItem });
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: {
        async write(items) {
          if (window.__clipMode.denyImage) throw new DOMException('Denied', 'NotAllowedError');
          const entries = [];
          for (const item of items) {
            for (const [mime, blobPromise] of Object.entries(item.items)) {
              const blob = await blobPromise;
              entries.push({ mime, size: blob.size, type: blob.type });
            }
          }
          window.__clipLog.push({ op: 'write', entries });
        },
        async writeText(text) {
          if (window.__clipMode.denyText) throw new DOMException('Denied', 'NotAllowedError');
          window.__clipLog.push({ op: 'writeText', text });
        }
      }
    });
    const origExec = document.execCommand?.bind(document);
    document.execCommand = (cmd, ...rest) => {
      if (cmd === 'copy' && window.__clipMode.denyExec) return false;
      return origExec ? origExec(cmd, ...rest) : false;
    };
  });

  await page.goto('/');
  await page.locator('main textarea').waitFor();
  await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: 'Files', exact: true }).click();
  const list = page.locator('[data-wzyrm-part="files-list"]');
  const search = list.getByRole('searchbox', { name: 'Search filenames' });
  await list.locator('[data-file-row]').nth(5).waitFor();

  const bar = page.getByRole('region', { name: 'Selected files actions' });
  const toast = page.locator('[data-wzyrm-part="action-toast"]');
  const copyFeedback = page.locator('[data-wzyrm-part="copy-feedback"]');

  // Filter to PNGs so alpha.png and beta.png are immediately visible.
  await list.getByRole('group', { name: 'File extensions' }).getByRole('button', { name: /^\.png/ }).click();
  await page.waitForFunction(() => document.querySelectorAll('[data-file-row]').length === 2);

  // 1. 1 PNG selected -> "Copy image" label + tooltip, binary PNG pixels written, "Copied" feedback, no link toast.
  await list.getByRole('checkbox', { name: 'Select alpha.png' }).click();
  const copyImgBtn = bar.getByRole('button', { name: 'Copy image', exact: true });
  await copyImgBtn.waitFor();
  assert.equal((await copyImgBtn.innerText()).trim(), 'Copy image');
  await copyImgBtn.hover();
  await page.locator('.shortcut-tip').filter({ hasText: 'Copy image' }).waitFor();
  await copyImgBtn.click();
  await copyFeedback.waitFor();
  assert.equal((await copyFeedback.textContent()).trim(), 'Copied');
  assert.equal(await toast.count(), 0);
  const logAfter1Png = await page.evaluate(() => window.__clipLog.slice());
  assert.equal(logAfter1Png.length, 1);
  assert.equal(logAfter1Png[0].op, 'write');
  assert.equal(logAfter1Png[0].entries[0].mime, 'image/png');
  assert.ok(logAfter1Png[0].entries[0].size > 32);

  // 2. 2 PNGs selected -> label switches to "Copy links", URLs written, "File links copied" feedback.
  await list.getByRole('checkbox', { name: 'Select beta.png' }).click();
  const copyLinksBtn = bar.getByRole('button', { name: 'Copy links', exact: true });
  await copyLinksBtn.waitFor();
  assert.equal((await copyLinksBtn.innerText()).trim(), 'Copy links');
  await copyLinksBtn.hover();
  await page.locator('.shortcut-tip').filter({ hasText: 'Copy links' }).waitFor();
  await copyLinksBtn.click();
  await toast.getByText('File links copied', { exact: true }).waitFor();
  const logAfter2Png = await page.evaluate(() => window.__clipLog.at(-1));
  assert.equal(logAfter2Png.op, 'writeText');
  const twoUrls = logAfter2Png.text.split('\n');
  assert.equal(twoUrls.length, 2);
  assert.ok(twoUrls.every(u => u.startsWith(hub.baseURL + '/api/v1/attachments/') && u.endsWith('/content')), twoUrls.join(', '));

  // 3. 1 PNG with image clipboard denied -> falls back to hub URL + "File link copied" feedback.
  await bar.getByRole('button', { name: 'Clear selection' }).click();
  await bar.waitFor({ state: 'hidden' });
  await page.evaluate(() => { window.__clipMode = { denyImage: true, denyText: false, denyExec: false }; });
  await list.getByRole('checkbox', { name: 'Select alpha.png' }).click();
  await bar.getByRole('button', { name: 'Copy image', exact: true }).click();
  await toast.getByText('File link copied', { exact: true }).waitFor();
  const logFallback = await page.evaluate(() => window.__clipLog.at(-1));
  assert.equal(logFallback.op, 'writeText');
  assert.ok(logFallback.text.startsWith(hub.baseURL + '/api/v1/attachments/') && logFallback.text.endsWith('/content'), logFallback.text);

  // 4. 1 PNG with both image & text clipboard denied -> "Copy failed" (and no checkmark feedback).
  await copyFeedback.waitFor({ state: 'hidden' });
  await page.evaluate(() => { window.__clipMode = { denyImage: true, denyText: true, denyExec: true }; });
  await bar.getByRole('button', { name: 'Copy image', exact: true }).click();
  await toast.getByText('Copy failed', { exact: true }).waitFor();
  assert.equal(await copyFeedback.count(), 0);

  // 5. 1 text file -> "Copy link" + "File link copied", then 6 text files -> "Copy links" + "File links copied".
  await page.evaluate(() => { window.__clipMode = { denyImage: false, denyText: false, denyExec: false }; });
  await bar.getByRole('button', { name: 'Clear selection' }).click();
  await list.getByRole('group', { name: 'File extensions' }).getByRole('button', { name: /^All/ }).click();
  await search.fill('doc-');
  await page.waitForFunction(() => document.querySelectorAll('[data-file-row]').length === 6);

  await list.getByRole('checkbox', { name: 'Select doc-1.txt' }).click();
  const copyLinkBtn = bar.getByRole('button', { name: 'Copy link', exact: true });
  await copyLinkBtn.waitFor();
  assert.equal((await copyLinkBtn.innerText()).trim(), 'Copy link');
  await copyLinkBtn.click();
  await toast.getByText('File link copied', { exact: true }).waitFor();
  const logOneTxt = await page.evaluate(() => window.__clipLog.at(-1));
  assert.equal(logOneTxt.op, 'writeText');
  assert.ok(logOneTxt.text.startsWith(hub.baseURL + '/api/v1/attachments/') && logOneTxt.text.endsWith('/content'));

  await list.getByRole('checkbox', { name: 'Select all visible files' }).click();
  await bar.getByText('6 files selected').waitFor();
  await bar.getByRole('button', { name: 'Copy links', exact: true }).click();
  await toast.getByText('File links copied', { exact: true }).waitFor();
  const logSix = await page.evaluate(() => window.__clipLog.at(-1));
  assert.equal(logSix.op, 'writeText');
  const sixUrls = logSix.text.split('\n');
  assert.equal(sixUrls.length, 6);
  assert.ok(sixUrls.every(u => u.startsWith(hub.baseURL + '/api/v1/attachments/') && u.endsWith('/content')));
});

test('Files List keeps readable, tappable file rows across phone landscape viewports and restores portrait (#34)', async t => {
  const page = await browser.newPage({
    baseURL: hub.baseURL,
    viewport: { width: 390, height: 844 },
    isMobile: true,
    hasTouch: true,
    serviceWorkers: 'block',
    userAgent: 'Mozilla/5.0 (Linux; Android 15) AppleWebKit/537.36 Chrome/156.0 Mobile Safari/537.36'
  });
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  t.after(async () => { await page.close(); assert.deepEqual(errors, []); });
  const cdp = await page.context().newCDPSession(page);
  page.setDefaultTimeout(6000);

  await page.goto('/');
  await page.getByRole('button', { name: 'Open channels' }).tap();
  await page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name: 'Files', exact: true }).tap();
  const list = page.locator('[data-wzyrm-part="files-list"]');
  const rows = list.locator('[data-file-row]');
  await rows.nth(5).waitFor();
  const totalLoaded = await rows.count();
  assert.ok(totalLoaded >= 48, `expected >= 48 rows loaded, got ${totalLoaded}`);

  // Long-press second file on portrait 390x844 -> tap Select.
  await longPressSelect(page, cdp, rows.nth(1).locator('.filename'));
  const bar = page.getByRole('region', { name: 'Selected files actions' });
  await bar.getByText('1 file selected').waitFor();
  assert.equal(await rows.nth(1).getAttribute('aria-selected'), 'true');

  for (const [width, height] of [[568, 320], [640, 320], [600, 300]]) {
    await page.setViewportSize({ width, height });
    await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));

    // Reset scroll to top and inspect immediate post-rotation geometry.
    await page.locator('[data-wzyrm-part="feed"]').evaluate(el => { el.scrollTop = 0; });
    await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));

    const topMetrics = await page.evaluate(() => {
      const feed = document.querySelector('[data-wzyrm-part="feed"]');
      const tools = document.querySelector('[data-wzyrm-part="files-list"] .tools');
      const thead = document.querySelector('[data-wzyrm-part="files-list"] thead');
      const composer = document.querySelector('[data-wzyrm-part="composer"]');
      const selBar = document.querySelector('[data-wzyrm-part="selection-bar"]');
      const feedRect = feed.getBoundingClientRect();
      const theadRect = thead.getBoundingClientRect();
      const barRect = selBar.getBoundingClientRect();
      const rowEls = [...document.querySelectorAll('[data-file-row]')];
      const checkHit = (idx) => {
        const cb = rowEls[idx].querySelector('input[type="checkbox"]');
        const r = cb.getBoundingClientRect();
        const cx = r.left + r.width / 2;
        const cy = r.top + r.height / 2;
        const hit = document.elementFromPoint(cx, cy);
        return {
          inFeed: cy >= feedRect.top && cy <= feedRect.bottom,
          rect: r.toJSON(),
          hitSelf: hit === cb || cb.contains(hit),
          hitTag: hit ? `${hit.tagName}:${hit.getAttribute('aria-label') || hit.className}` : 'null'
        };
      };
      return {
        overflow: document.documentElement.scrollWidth > document.documentElement.clientWidth,
        toolsPos: getComputedStyle(tools).position,
        theadPos: getComputedStyle(thead).position,
        composerHeight: composer ? composer.getBoundingClientRect().height : 0,
        feedHeight: feedRect.height,
        usableAtTop: feedRect.bottom - Math.max(feedRect.top, theadRect.bottom),
        feedClearsBar: feedRect.bottom <= barRect.top + 1,
        barHeight: barRect.height,
        row0: checkHit(0),
        row1: checkHit(1)
      };
    });

    const ctx = JSON.stringify({ width, height, topMetrics });
    assert.equal(topMetrics.overflow, false, ctx);
    assert.equal(topMetrics.toolsPos, 'static', ctx);
    assert.equal(topMetrics.theadPos, 'static', ctx);
    assert.equal(topMetrics.composerHeight, 0, ctx);
    assert.equal(topMetrics.feedClearsBar, true, ctx);
    assert.ok(topMetrics.usableAtTop >= 45, `usable strip at top must be >= 45px: ${ctx}`);
    assert.ok(topMetrics.feedHeight >= 140, `feed viewport must fit >= 3 rows when scrolled: ${ctx}`);
    assert.ok(topMetrics.row0.inFeed && topMetrics.row0.hitSelf, `row 0 checkbox not hittable: ${ctx}`);
    assert.ok(topMetrics.row1.inFeed && topMetrics.row1.hitSelf, `row 1 checkbox not hittable: ${ctx}`);

    // Actually tap row 0's checkbox via touchscreen and verify selection toggles cleanly.
    const r0 = topMetrics.row0.rect;
    await page.touchscreen.tap(r0.x + r0.width / 2, r0.y + r0.height / 2);
    await bar.getByText('2 files selected').waitFor();

    // Capture the requested full-window screenshot at 640x320 landscape with clearly visible, tappable rows.
    if (width === 640 && height === 320 && process.env.UI_POLISH_SHOT) {
      await page.locator('[data-wzyrm-part="feed"]').evaluate(el => { el.scrollTop = 96; });
      await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
      await page.screenshot({ path: process.env.UI_POLISH_SHOT });
      await page.locator('[data-wzyrm-part="feed"]').evaluate(el => { el.scrollTop = 0; });
      await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
    }

    await page.touchscreen.tap(r0.x + r0.width / 2, r0.y + r0.height / 2);
    await bar.getByText('1 file selected').waitFor();

    // Scroll mid-list (past .tools and thead) and to the 48th file -> verify 2+ full rows and checkbox hit-testing.
    const scrolledMetrics = await page.evaluate(async () => {
      const feed = document.querySelector('[data-wzyrm-part="feed"]');
      const rowEls = [...document.querySelectorAll('[data-file-row]')];
      feed.scrollTop = 140;
      await new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r)));
      const feedRect = feed.getBoundingClientRect();
      const fullRowsMid = rowEls.filter(tr => {
        const r = tr.getBoundingClientRect();
        return r.top >= feedRect.top - 1 && r.bottom <= feedRect.bottom + 1;
      });
      const midCb = fullRowsMid[0]?.querySelector('input[type="checkbox"]');
      const midRect = midCb?.getBoundingClientRect();
      const midHit = midRect ? document.elementFromPoint(midRect.left + midRect.width / 2, midRect.top + midRect.height / 2) : null;

      feed.scrollTop = feed.scrollHeight;
      await new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r)));
      const lastRow = rowEls.at(-1);
      const lastCb = lastRow.querySelector('input[type="checkbox"]');
      const lastRect = lastCb.getBoundingClientRect();
      const lastHit = document.elementFromPoint(lastRect.left + lastRect.width / 2, lastRect.top + lastRect.height / 2);
      return {
        fullRowsMidCount: fullRowsMid.length,
        midHitSelf: Boolean(midCb && (midHit === midCb || midCb.contains(midHit))),
        lastInFeed: lastRect.top >= feedRect.top - 1 && lastRect.bottom <= feedRect.bottom + 1,
        lastHitSelf: lastHit === lastCb || lastCb.contains(lastHit)
      };
    });
    const scrollCtx = JSON.stringify({ width, height, scrolledMetrics });
    assert.ok(scrolledMetrics.fullRowsMidCount >= 2, scrollCtx);
    assert.equal(scrolledMetrics.midHitSelf, true, scrollCtx);
    assert.equal(scrolledMetrics.lastInFeed, true, scrollCtx);
    assert.equal(scrolledMetrics.lastHitSelf, true, scrollCtx);
  }

  // Rotate back to portrait (320x568 and 390x844) -> full layout restores cleanly.
  for (const [width, height] of [[320, 568], [390, 844]]) {
    await page.setViewportSize({ width, height });
    await page.evaluate(() => new Promise(r => requestAnimationFrame(() => requestAnimationFrame(r))));
    const portrait = await page.evaluate(() => {
      const tools = document.querySelector('[data-wzyrm-part="files-list"] .tools');
      const thead = document.querySelector('[data-wzyrm-part="files-list"] thead');
      const composer = document.querySelector('[data-wzyrm-part="composer"]');
      return {
        toolsPos: getComputedStyle(tools).position,
        theadPos: getComputedStyle(thead).position,
        composerHeight: composer ? composer.getBoundingClientRect().height : 0
      };
    });
    const pCtx = JSON.stringify({ width, height, portrait });
    assert.equal(portrait.toolsPos, 'sticky', pCtx);
    assert.equal(portrait.theadPos, 'sticky', pCtx);
    assert.ok(portrait.composerHeight >= 44, pCtx);
  }

  await bar.getByRole('button', { name: 'Clear selection' }).tap();
  await bar.waitFor({ state: 'hidden' });
});
