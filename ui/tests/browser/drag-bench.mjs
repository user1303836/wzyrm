// Run with NODE_PATH, WZYRM_TEST_DAEMON and CHROMIUM_PATH as for live.test.mjs.
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { startHub } from './hub.mjs';

const { chromium } = createRequire(import.meta.url)('playwright');
const hub = await startHub();
let browser;
try {
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
  const page = await browser.newPage({ baseURL: hub.baseURL, serviceWorkers: 'block', viewport: { width: 1280, height: 830 } });
  page.setDefaultTimeout(5000);
  const image = await (await fetch(hub.baseURL + '/icon-192.png')).blob();
  const tileCount = Number(process.env.WZYRM_DRAG_CELLS || 80);
  for (let i = 0; i < tileCount; i += 80) {
    const form = new FormData();
    for (let j = i; j < Math.min(tileCount, i + 80); j++) form.append('files', image, 'tile-' + j + '.png');
    const response = await fetch(hub.baseURL + '/api/v1/channels/general/items', { method: 'POST', body: form });
    if (!response.ok) throw new Error(await response.text());
  }
  await page.request.post('/api/v1/channels/general/items', { data: { body: 'Move this post' } });
  await page.request.post('/api/v1/channels/general/threads', { data: { title: 'Website-redesign' } });
  await page.goto('/');
  const grip = page.locator('[data-move-item-grip]').last();
  await page.locator("main article").last().hover();
  await grip.hover();
  await page.evaluate(() => {
    window.hitCount = window.hitMs = window.reads = 0;
    window.singleCount = window.singleMs = 0;
    const element = document.elementFromPoint.bind(document);
    document.elementFromPoint = (...args) => {
      const start = performance.now();
      const result = element(...args);
      window.singleMs += performance.now() - start;
      window.singleCount++;
      return result;
    };
    const elements = document.elementsFromPoint.bind(document);
    document.elementsFromPoint = (...args) => {
      const start = performance.now();
      const result = elements(...args);
      window.hitMs += performance.now() - start;
      window.hitCount++;
      return result;
    };
    const rect = Element.prototype.getBoundingClientRect;
    Element.prototype.getBoundingClientRect = function() { window.reads++; return rect.call(this); };
    window.frame = () => new Promise(resolve => requestAnimationFrame(resolve));
    window.addEventListener('pointerdown', e => { window.pid = e.pointerId; }, true);
    window.move = (x, y, target = window) => target.dispatchEvent(new PointerEvent('pointermove',
      { pointerId: window.pid, buttons: 1, isPrimary: true, bubbles: true, clientX: x, clientY: y }));
  });
  await page.mouse.down();
  await page.mouse.move(610, 390);
  await page.locator('[data-drag-preview]').waitFor();
  const session = await page.context().newCDPSession(page);
  await session.send('Performance.enable');
  const metrics = async () => Object.fromEntries((await session.send('Performance.getMetrics')).metrics.map(m => [m.name, m.value]));
  const before = await metrics();
  const settle = await page.evaluate(async () => {
    const preview = document.querySelector('[data-drag-preview]');
    const samples = [];
    for (let i = 0; i < 11; i++) {
      const x = i % 2 ? 610 : 110;
      const start = performance.now();
      window.move(x, 390);
      let frames = 0, distance;
      do {
        await window.frame();
        frames++;
        distance = Math.abs(new DOMMatrix(preview.style.transform).m41 - (x + 14));
      } while (distance > 1 && frames < 60);
      samples.push({ frames, ms: performance.now() - start });
    }
    return samples;
  });
  const settled = await metrics();
  const sorted = settle.map(s => s.ms).sort((a,b) => a-b);
  console.log('500px preview steps', settle.map(s => s.frames).join(', '), 'frames, median ms', sorted[5], 'max ms', sorted.at(-1),
    'CDP layouts', settled.LayoutCount - before.LayoutCount, 'styles', settled.RecalcStyleCount - before.RecalcStyleCount);
  const move = await page.evaluate(() => {
    window.hitCount = window.hitMs = window.reads = 0;
    window.singleCount = window.singleMs = 0;
    const n = 5000;
    const now = performance.now();
    for (let i = 0; i < n; i++) window.move(95 + i % 20, 365 + i % 10);
    return { dispatchMs: (performance.now() - now) / n, hitMs: window.hitMs / n,
      elementsFromPoint: window.hitCount, elementFromPoint: window.singleCount, singleMs: window.singleMs / n, rectReads: window.reads };
  });
  const after = await metrics();
  console.log('Preview burst', move, 'CDP layouts', after.LayoutCount - settled.LayoutCount, 'styles', after.RecalcStyleCount - settled.RecalcStyleCount);
  await page.keyboard.press('Escape');
  await page.mouse.up();
  await page.getByRole('button', { name: 'Grid', exact: true }).click();
  const feed = page.locator('[data-wzyrm-part="feed"]');
  await page.locator('[data-sheet-cell]').first().waitFor();
  await feed.evaluate(el => el.scrollTop = 0);
  const { x, y } = await page.locator('[data-sheet-cell]').first().boundingBox();
  await page.mouse.move(x - 6, y + 3);
  await page.mouse.down();
  await page.mouse.move(x + 160, y + 150);
  await page.locator('[data-sheet-marquee]').waitFor();
  const beforeSheet = await metrics();
  const sheet = await page.evaluate(async ({ x, y }) => {
    const surface = document.querySelector('[aria-label="Contact sheet"]');
    const sample = [];
    window.reads = 0;
    const raf = window.requestAnimationFrame;
    let work = 0;
    window.requestAnimationFrame = fn => raf.call(window, t => {
      const now = performance.now();
      fn(t);
      work += performance.now() - now;
    });
    for (let i = 0; i < 90; i++) {
      await new Promise(r => raf.call(window, r));
      sample.push(work);
      work = 0;
      const start = performance.now();
      window.move(x + 140 + i * 43 % 650, y + 120 + i * 37 % 270, surface);
      work += performance.now() - start;
    }
    window.requestAnimationFrame = raf;
    sample.shift();
    sample.sort((a,b) => a-b);
    return { cells: document.querySelectorAll('[data-sheet-cell]').length,
      msPerFrame: sample.reduce((a,b) => a+b) / sample.length, p95: sample[Math.floor(.95 * sample.length)], rectReads: window.reads };
  }, { x, y });
  const afterSheet = await metrics();
  console.log('Marquee dispatch + rAF callbacks', sheet);
  for (const key of ['ScriptDuration', 'RecalcStyleDuration', 'LayoutDuration', 'LayoutCount']) {
    const delta = afterSheet[key] - beforeSheet[key];
    console.log(key, key.endsWith('Count') ? delta : (1000 * delta / 90).toFixed(4) + ' ms/sample');
  }
  await page.mouse.up();
  if (await page.locator('[data-thread-drop-id]').count()) {
    const { hitTarget } = await import('../../src/lib/dragTargets.ts');
    const rail = { left: 0, right: 240, top: 50, bottom: 810 };
    const targets = Array.from({ length: 100 }, (_, i) => ({
      rect: { ...rail, top: 50 + i * 30, bottom: 80 + i * 30 }, inRail: true
    }));
    let matches = 0;
    const n = 500000;
    const then = performance.now();
    for (let i = 0; i < n; i++) if (hitTarget(targets, rail, 60 + i % 360, 50 + i % 760)) matches++;
    console.log('Arithmetic on 100 rows, mean ms', (performance.now() - then) / n, 'hits', matches);

    await page.keyboard.press('Escape');
    await page.evaluate(() => {
      const picks = document.querySelectorAll('[data-sheet-cell] button.check');
      for (const pick of [...picks].slice(0, 18)) pick.click();
    });
    await page.getByRole('button', { name: 'Keep on Shelf' }).click();
    const shelf = page.getByRole('button', { name: 'Drag All' });
    await shelf.waitFor();
    assert.match(await shelf.innerText(), /18\s+on shelf/);
    const target = page.locator('[data-thread-drop-id]').first();
    await target.waitFor();
    const samples = [];
    for (let i = 0; i < Number(process.env.WZYRM_DRAG_RUNS || 9); ++i) {
      await page.evaluate(() => {
        performance.clearResourceTimings();
        window.measureDrop = new Promise(resolve => {
          window.addEventListener('drop', () => {
            const start = performance.now();
            const observer = new MutationObserver(() => {
              if (!document.querySelector('[data-wzyrm-part="action-toast"]')?.textContent.includes('Added 18')) return;
              observer.disconnect();
              const confirmed = performance.now() - start;
              requestAnimationFrame(() => {
                const http = performance.getEntriesByType('resource').filter(e => e.name.endsWith('/items/copy')).at(-1);
                resolve({ confirmed, nextFrame: performance.now() - start, http: http?.duration });
              });
            });
            observer.observe(document.body, { childList: true, subtree: true, characterData: true });
          }, { once: true, capture: true });
        });
      });
      await shelf.dragTo(target);
      await page.locator('[data-wzyrm-part="action-toast"]').filter({ hasText: 'Added 18' }).waitFor();
      samples.push(await page.evaluate(() => window.measureDrop));
      await page.getByRole('button', { name: 'Undo', exact: true }).click();
      await page.locator('[data-wzyrm-part="action-toast"]').filter({ hasText: 'Undone' }).waitFor();
    }
    for (const key of ['confirmed', 'nextFrame', 'http']) {
      const values = samples.map(sample => sample[key]).sort((a,b) => a-b);
      console.log('18 on Shelf to thread, ' + key + ' ms', values.map(t => t?.toFixed(2)).join(', '),
        'median', values[Math.floor(values.length / 2)], 'p95', values[Math.ceil(values.length * 0.95) - 1]);
    }
  }
} finally {
  await browser?.close();
  await hub.close();
}
