// Run with the same Chrome, Playwright and WZYRM_TEST_DAEMON as live.test.mjs.
// PERF_TRIALS=3 node ui/tests/browser/perf240.bench.mjs > results.json
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { writeFileSync } from 'node:fs';
import { startHub } from './hub.mjs';
import { trace, distribution } from './perfTrace.mjs';
import { seed, topics } from './perfFixture.mjs';
import { layoutStacks } from '../../src/lib/duplicateStacks.ts';

const { chromium } = createRequire(import.meta.url)('playwright');
const viewport = { width: 1440, height: 900 };
const filter = new RegExp(process.env.PERF_ONLY || '.');
const feed = '[data-wzyrm-part="feed"]';
const frame = page => page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => resolve())));
const pause = (page, ms = 240) => page.waitForTimeout(ms);

async function history(page) {
  const el = page.locator(feed);
  for (let i = 1; i < 10; i++) {
    const height = await el.evaluate(e => { const height = e.scrollHeight; e.scrollTop = 0; return height; });
    await page.waitForFunction(({ feed, height }) => document.querySelector(feed).scrollHeight > height + 3000, {feed, height});
    await frame(page);
  }
  assert.ok(await el.evaluate(e => e.scrollHeight > 100000), 'stream history missing');
  await el.evaluate(e => e.scrollTop = e.scrollHeight * .5);
}

function scroll(page, stream) {
  return page.evaluate(({ feed, stream }) => new Promise(resolve => {
    const el = document.querySelector(feed);
    const from = el.scrollTop;
    const distance = stream ? 60 * 460 : el.scrollHeight - el.clientHeight;
    const steps = stream ? 60 : 48;
    let i = 0;
    function step() {
      i++;
      el.scrollTop = from + (steps - Math.abs(steps - i)) * distance / steps;
      if (i < 2 * steps) requestAnimationFrame(step);
      else resolve();
    }
    requestAnimationFrame(step);
  }), { feed, stream });
}

async function resize(page) {
  for (let i = 1; i <= 20; i++) {
    await page.setViewportSize({ width: viewport.width - 40 * Math.min(i, 20 - i), height: viewport.height });
    await frame(page);
  }
}

function zoom(page) {
  return page.evaluate(() => new Promise(resolve => {
    const input = document.querySelector('[aria-label="Thumbnail size"]');
    let i = 0;
    function step() {
      input.value = String(110 + Math.round(230 * i++ / 59));
      input.dispatchEvent(new Event('input', { bubbles: true }));
      if (i < 60) requestAnimationFrame(step);
      else resolve();
    }
    requestAnimationFrame(step);
  }));
}

// A real pointer enters each file before its checkbox is toggled.
async function select(page, grid) {
  const selector = grid ? '[data-sheet-cell] .check' : 'article .photo [aria-pressed]';
  const step = grid ? 10 : 4;
  for (let i = 0; i < 30; i++) {
    if (i % step === 0) {
      await page.evaluate(selector => {
        const choices = [...document.querySelectorAll(selector)].filter(el => !el.matches('[aria-pressed=true]'));
        const start = choices[0];
        start.scrollIntoView({ block: 'center', behavior: 'instant' });
        window.picks = choices;
      }, selector);
      await frame(page);
    }
    const point = await page.evaluate(index => {
      const el = window.picks[index];
      const box = el.getBoundingClientRect();
      return { x: box.x + 9, y: box.y + 9 };
    }, i % step);
    await page.mouse.move(point.x, point.y);
    await page.evaluate(index => window.picks[index].click(), i % step);
    await frame(page);
  }
  await page.getByText('30 files selected', {exact: true}).waitFor();
  await page.evaluate(() => delete window.picks);
}

async function switchFeeds(page) {
  for (const destination of ['general','media','audio','file','everything','visual','general','audio','file','visual']) {
    await page.evaluate(({destination, feed}) => new Promise((resolve, reject) => {
      const button = document.querySelector('[data-channel-drop-slug="' + destination + '"], [data-lens="' + destination + '"]');
      const previous = document.querySelector(feed + ' [data-item-id]');
      const timer = setTimeout(() => reject(new Error('No content in ' + destination)), 5000);
      const observer = new MutationObserver(() => {
        const row = document.querySelector(feed + ' [data-item-id]');
        if (!row || row === previous) return;
        performance.mark('bench:ready');
        observer.disconnect();
        clearTimeout(timer);
        requestAnimationFrame(() => requestAnimationFrame(() => resolve()));
      });
      observer.observe(document.querySelector('main'), {childList: true, subtree: true});
      performance.mark('bench:input');
      button.click();
    }), {destination, feed});
  }
}

async function find(page) {
  const input = page.getByRole('combobox', { name: 'Quick Find' });
  await input.evaluate(e => e.addEventListener('input', () => performance.mark('bench:input'), { capture: true }));
  for (const query of topics) {
    await input.evaluate(e => e.select());
    await page.keyboard.insertText(query);
    await pause(page, 130);
    await page.locator('#qf-results[aria-busy="false"]').waitFor();
    await frame(page);
  }
}

// Isolate packing from the DOM work of the same 60 slider positions.
async function packTime(page) {
  const width = await page.locator('.canvas').evaluate(e => e.clientWidth);
  const items = await page.evaluate(async () => {
    const res = await fetch('/api/v1/channels/visual/items?limit=100');
    return res.json();
  });
  const tiles = items.flatMap(item => item.attachments.map(att => ({ key: att.id, att, item, kind: 'attachment' })));
  assert.equal(tiles.length, 420);
  const days = [{ key: '', label: '', tiles }];
  const times = [];
  for (let i = 0; i < 360; i++) {
    const prefs = { layout: 'justified', size: 110 + Math.round(230 * (i % 60) / 59), spacing: 'tight', groupByDate: false };
    const start = performance.now();
    const sheet = layoutStacks({ days, stackCount: 0 }, new Set(), new Set(), width, prefs);
    if (i >= 60) times.push(performance.now() - start);
    assert.equal(sheet.cells.length, 420);
  }
  return distribution(times);
}

async function trial(browser, baseURL) {
  const context = await browser.newContext({ baseURL, viewport, serviceWorkers: 'block' });
  const page = await context.newPage();
  page.setDefaultTimeout(12000);
  const errors = [];
  page.on('pageerror', e => { console.error(e); errors.push(e.message); });
  await page.goto('/');
  await page.locator(feed + ' article').first().waitFor();
  await pause(page, 450);
  const results = {};
  async function run(name, fn) {
    if (!filter.test(name)) return;
    await pause(page);
    const row = results[name] = await trace(page, name, fn);
    console.error(name, ...['p50','p95','p99','max','within240','long','forced','layoutMs','recalcMs','scriptMs','nodes','mounted'].map(k => k + '=' + +row[k].toFixed(2)));
    if (row.inputPaint.length) console.error('input', distribution(row.inputPaint));
    if (row.searches.length) console.error('backend', distribution(row.searches));
    assert.deepEqual(errors, []);
  }
  if (['stream','stream-resize','stream-select'].some(s => filter.test(s))) {
    await history(page);
    await run('stream', () => scroll(page, true));
    await run('stream-resize', () => resize(page));
    await page.locator(feed).evaluate(el => el.scrollTop = 0);
    await run('stream-select', () => select(page, false));
    await page.keyboard.press('Escape');
  }
  await page.locator('[data-channel-drop-slug="visual"]').first().click();
  await page.locator('[data-sheet-cell] img').first().waitFor({state: 'attached'});
  const tool = label => page.locator('[data-wzyrm-part="contact-sheet-toolbar"] [aria-label="' + label + '"]');
  await tool('Justified').click();
  await run('grid-date', () => scroll(page, false));
  await tool('Group by date').click();
  await run('grid-justified', () => scroll(page, false));
  await run('grid-zoom', () => zoom(page));
  if (results['grid-zoom']) results['grid-zoom'].packing = await packTime(page);
  await tool('Thumbnail size').evaluate(input => {
    input.value = '200';
    input.dispatchEvent(new Event('input', {bubbles: true}));
  });
  await tool('Square').click();
  await run('grid-square', () => scroll(page, false));
  await run('grid-resize', () => resize(page));
  await run('grid-select', () => select(page, true));
  await page.keyboard.press('Escape');
  await run('switch', () => switchFeeds(page));
  if (filter.test('find')) {
    await page.keyboard.press('Meta+k');
    await page.locator('#qf-results[aria-busy="false"]').waitFor();
    await run('find', () => find(page));
    assert.equal(results.find.searches.length, topics.length);
  }
  await context.close();
  return results;
}

const hub = await startHub();
let browser;
try {
  browser = await chromium.launch({executablePath: process.env.CHROMIUM_PATH});
  await seed(hub.home, browser);
  const out = { chrome: browser.version(), viewport, trials: [] };
  for (let i = 0; i < Number(process.env.PERF_TRIALS ?? 1); i++) {
    out.trials.push(await trial(browser, hub.baseURL));
    if (process.env.PERF_OUT) writeFileSync(process.env.PERF_OUT, JSON.stringify(out, null, 2));
  }
  console.log(JSON.stringify(out));
} finally {
  await browser?.close();
  await hub.close();
}
