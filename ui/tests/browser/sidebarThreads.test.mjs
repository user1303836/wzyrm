import assert from 'node:assert/strict';
import { writeFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { join } from 'node:path';
import { after, before, test } from 'node:test';
import { startHub } from './hub.mjs';

const { chromium } = createRequire(import.meta.url)('playwright');
const button = (root, name) => root.getByRole('button', { name, exact: true });
const row = (page, slug) => page.locator(`[data-channel-drop-slug="${slug}"]`);
const toggle = (page, slug) => row(page, slug).locator('..').locator('button[aria-controls]');
const thread = (page, id) => page.locator(`[data-sidebar-thread="${id}"]`);
const folds = page => page.evaluate(() => JSON.parse(localStorage['wzyrm_sidebar_v1:' + localStorage.wzyrm_library_id]).collapsedChannels);
let browser;
before(async () => { browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH }); });
after(() => browser?.close());

async function fixture(t, mobile = false) {
  const hub = await startHub();
  const context = await browser.newContext({
    baseURL: hub.baseURL, deviceScaleFactor: 2, hasTouch: mobile, isMobile: mobile,
    viewport: mobile ? { width: 390, height: 844 } : { width: 1280, height: 930 },
    reducedMotion: mobile ? 'reduce' : 'no-preference'
  });
  const errors = [];
  context.setDefaultTimeout(6000);
  context.on('weberror', event => errors.push(event.error().message));
  context.on('console', msg => { if (msg.type() === 'error') errors.push(msg.location().url + ' ' + msg.text()); });
  t.after(async () => {
    await context.close();
    await hub.close();
    assert.deepEqual(errors, []);
  });
  await context.addInitScript(origin => {
    if (location.origin === origin) localStorage.wzyrm_updates_auto = 'false';
  }, hub.baseURL);
  const page = await context.newPage();
  async function post(path, data) {
    const response = await page.request.post('/api/v1/' + path, { data });
    assert.equal(response.status(), 201, await response.text());
    return response.json();
  }
  const category = await post('categories', { name: 'Studio' });
  const channel = await post('channels', { name: 'visual', tint: 'sky', icon: 'crest-star', category_id: category.id });
  const design = await post('channels/visual/threads', { title: 'Website-redesign' });
  const first = await post('channels/general/threads', { title: 'Sketches' });
  await post('channels/general/threads', { title: 'Notes to self' });
  await post('channels/visual/items', { body: 'reviewtypography', thread_id: design.id });
  await page.goto('/#channel/notes');
  await page.locator('main textarea').waitFor();
  if (mobile) await button(page, 'Open channels').tap();
  await thread(page, first.id).waitFor();
  return { page, first, channel, design, post, hub };
}

test('only threaded channels have aligned disclosures, including tints, categories and Favorites', async t => {
  const { page, design } = await fixture(t);
  const rail = page.locator('[data-wzyrm-part="rail"]');
  const visual = row(page, 'visual');
  const disclosure = toggle(page, 'visual');
  assert.equal(await rail.locator('button[aria-controls]').count(), 2);
  assert.equal(await toggle(page, 'notes').count(), 0);
  assert.equal(await visual.locator('..').getAttribute('data-row-tint'), 'sky');
  assert.equal(await disclosure.getAttribute('aria-label'), 'Collapse threads in visual');
  assert.ok(await disclosure.evaluate(el => document.getElementById(el.getAttribute('aria-controls'))
    ?.querySelector('[data-sidebar-thread]')?.textContent.includes('Website-redesign')));
  await disclosure.click();
  await thread(page, design.id).waitFor({ state: 'detached' });
  assert.equal(await row(page, 'notes').getAttribute('aria-current'), 'page');
  await visual.locator('.truncate').click();
  await page.waitForURL('**/#channel/visual');
  await page.reload();
  await button(rail, 'Expand threads in visual').waitFor();
  await visual.click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'Add to Favorites' }).click();
  await rail.getByRole('region', { name: 'Favorites' }).locator('[data-channel-drop-slug="visual"]').waitFor();
  await disclosure.click();
  await thread(page, design.id).waitFor();
  for (const theme of ['light', 'paper', 'mono', 'dark', 'charcoal']) {
    await page.evaluate(value => document.documentElement.dataset.theme = value, theme);
    for (const selector of ['.row-symbol', '.destination .truncate, .category-btn .truncate, [data-sidebar-thread] .truncate',
      'button[aria-controls] svg, .cat-chev svg']) {
      const xs = await rail.locator(selector).evaluateAll(nodes => nodes.map(n => {
        const rect = n.getBoundingClientRect();
        const x = n.matches('.truncate') ? rect.left : rect.left + rect.width / 2;
        return Math.round(x * devicePixelRatio);
      }));
      assert.ok(xs.length > 1 && new Set(xs).size === 1, theme + ' ' + selector + ' ' + xs);
    }
  }
});

test('the exiting list becomes inert immediately and reverses a single transform and opacity animation', async t => {
  const { page } = await fixture(t);
  const result = await toggle(page, 'general').evaluate(async button => {
    const list = document.getElementById(button.getAttribute('aria-controls'));
    const child = list.querySelector('button');
    button.click();
    await Promise.resolve();
    child.focus();
    const inert = list.inert && document.activeElement !== child;
    const [motion] = list.getAnimations();
    const { duration } = motion.effect.getTiming();
    const keys = Object.keys(motion.effect.getKeyframes()[0])
      .filter(key => !['offset', 'computedOffset', 'easing', 'composite'].includes(key)).sort();
    button.click();
    await Promise.resolve();
    const running = list.getAnimations();
    return { inert, duration, keys, reversed: !list.inert && running.length === 1 && running[0] === motion };
  });
  assert.deepEqual(result, { inert: true, duration: 100, keys: ['opacity', 'transform'], reversed: true });
});

test('folding preserves multi-selection, roving focus and rapid keyboard and mouse reversals', async t => {
  const { page, first } = await fixture(t);
  const general = row(page, 'general');
  const disclosure = toggle(page, 'general');
  await general.click({ modifiers: [process.platform === 'darwin' ? 'Meta' : 'Control'] });
  await row(page, 'notes').click({ modifiers: ['Shift'] });
  const selected = page.locator('[data-channel-selected]');
  const count = await selected.count();
  assert.ok(count >= 2);
  await general.press('ArrowLeft');
  await page.keyboard.press('ArrowDown');
  await row(page, 'inspo').and(page.locator(':focus')).waitFor();
  await thread(page, first.id).waitFor({ state: 'detached' });
  await general.press('Tab');
  assert.ok(await disclosure.evaluate(el => document.activeElement === el));
  await page.keyboard.press('Space');
  await page.keyboard.press('ArrowDown');
  await thread(page, first.id).and(page.locator(':focus')).waitFor();
  const stops = await page.locator('.channel-row button, [data-sidebar-thread]').evaluateAll(buttons =>
    buttons.filter(button => button.tabIndex === 0 && !button.closest('[inert]')).map(button => button.dataset.sidebarThread));
  assert.deepEqual(stops, [first.id]);
  await disclosure.dblclick({ delay: 15 });
  await thread(page, first.id).waitFor();
  assert.equal(await disclosure.getAttribute('aria-expanded'), 'true');
  await disclosure.press('Enter');
  await thread(page, first.id).waitFor({ state: 'detached' });
  await disclosure.dblclick();
  await thread(page, first.id).waitFor({ state: 'detached' });
  assert.equal(await disclosure.getAttribute('aria-expanded'), 'false');
  assert.equal(await selected.count(), count);
  assert.equal(await row(page, 'notes').getAttribute('aria-current'), 'page');
  await general.dispatchEvent('click', { ctrlKey: true });
  assert.equal(await selected.count(), count - 1);
  await general.press('ArrowRight');
  await thread(page, first.id).waitFor();
});

test('Space previews the hovered image after a mouse fold and still operates a keyboard-focused disclosure', async t => {
  const { page } = await fixture(t);
  const icon = await page.request.get('/icon-192.png');
  const saved = await page.request.post('/api/v1/channels/notes/items', {
    multipart: { files: { name: 'sample.png', mimeType: 'image/png', buffer: await icon.body() } }
  });
  assert.ok(saved.ok());
  await button(page.locator('nav[aria-label="Views"]'), 'Media').click();
  const image = page.locator('[data-sheet-cell] [data-preview-id]').first();
  await image.waitFor();
  const disclosure = toggle(page, 'general');
  await disclosure.click();
  await image.hover();
  await page.keyboard.down('Space');
  const peek = page.locator('[data-wzyrm-part="lightbox"][data-peek]');
  await peek.waitFor();
  await page.keyboard.up('Space');
  await peek.waitFor({ state: 'detached' });
  assert.equal(await disclosure.getAttribute('aria-expanded'), 'false');
  await row(page, 'general').press('Tab');
  await image.hover();
  await page.keyboard.press('Space');
  assert.equal(await disclosure.getAttribute('aria-expanded'), 'true');
  assert.equal(await page.locator('[data-wzyrm-part="lightbox"]').count(), 0);
});

test('a fold from another tab returns focus to the disclosure without changing the current thread', async t => {
  const { page, first } = await fixture(t);
  const other = await page.context().newPage();
  await other.goto('/#channel/general/thread/' + first.id);
  const active = thread(other, first.id);
  await active.focus();
  await toggle(page, 'general').click();
  await active.waitFor({ state: 'detached' });
  await toggle(other, 'general').and(other.locator(':focus')).waitFor();
  assert.equal(await row(other, 'general').getAttribute('aria-current'), 'location');
  await other.keyboard.press('Space');
  await thread(page, first.id).waitFor();
  assert.equal(await active.getAttribute('aria-current'), 'page');
});

test('a partial startup snapshot keeps folds until the full list confirms removal', async t => {
  const { page, channel } = await fixture(t);
  await toggle(page, 'visual').click();
  await page.waitForFunction(() => Object.keys(localStorage).some(k => k.startsWith('wzyrm_start_v1:')));
  await page.addInitScript(() => {
    const key = Object.keys(localStorage).find(k => k.startsWith('wzyrm_start_v1:'));
    const data = JSON.parse(localStorage[key]);
    data.channels = data.channels.filter(ch => ch.slug !== 'visual');
    localStorage[key] = JSON.stringify(data);
  });
  const pending = Promise.withResolvers();
  await page.route('/api/v1/bootstrap', route => pending.resolve(route), { times: 1 });
  await page.reload();
  await row(page, 'notes').waitFor();
  assert.equal(await row(page, 'visual').count(), 0);
  assert.deepEqual(await folds(page), [channel.id]);
  await (await pending.promise).continue();
  await button(page, 'Expand threads in visual').waitFor();
  assert.ok((await page.request.delete('/api/v1/channels/visual')).ok());
  await row(page, 'visual').waitFor({ state: 'detached' });
  assert.deepEqual(await folds(page), []);
});

test('thread navigation reveals the path and a manual collapse stays put through refreshed data', async t => {
  const { page, design, post } = await fixture(t);
  const disclosure = toggle(page, 'visual');
  const current = thread(page, design.id).and(page.locator('[aria-current="page"]'));
  const category = button(page, 'Studio');
  await disclosure.click();
  await category.click();
  await disclosure.waitFor({ state: 'detached' });
  await button(page, 'Quick Find').click();
  const query = page.getByRole('combobox', { name: 'Quick Find' });
  await query.fill('reviewtypography');
  await page.getByRole('option').filter({ hasText: 'reviewtypography' }).first().waitFor();
  await query.press('Enter');
  await current.waitFor();
  assert.equal(await category.getAttribute('aria-expanded'), 'true');
  assert.equal((await (await page.request.get('/api/v1/categories')).json())[0].collapsed, true);
  await disclosure.click();
  await current.waitFor({ state: 'detached' });
  await post('channels/general/threads', { title: 'Live refresh' });
  await page.locator('[data-sidebar-thread]').filter({ hasText: 'Live refresh' }).waitFor();
  assert.equal(await disclosure.getAttribute('aria-expanded'), 'false');
  assert.equal(await row(page, 'visual').getAttribute('aria-current'), 'location');
  assert.ok(page.url().endsWith('/thread/' + design.id));
  await row(page, 'notes').click();
  await page.goBack();
  await current.waitFor();
  await disclosure.click();
  await page.goForward();
  await page.waitForURL('**/#channel/notes');
  await page.goto('/?open#channel/visual/thread/' + design.id);
  await current.waitFor();
  await disclosure.click();
  await button(page, 'New thread').click();
  const name = page.getByLabel('Thread name', { exact: true });
  await name.fill('New direction');
  await name.press('Enter');
  await page.locator('[data-sidebar-thread][aria-current]').filter({ hasText: 'New direction' }).waitFor();
});

test('a file dropped on a folded disclosure goes to the channel, and visible threads accept drops', async t => {
  const { page, hub, channel, design } = await fixture(t);
  const disclosure = toggle(page, 'visual');
  const target = thread(page, design.id);
  const input = page.locator('main textarea');
  await input.fill('Unrelated draft');
  await disclosure.click();
  await target.waitFor({ state: 'detached' });
  const session = await page.context().newCDPSession(page);
  const file = join(hub.home, 'layout.txt');
  await writeFile(file, 'Margins');
  async function drop(on, threadId) {
    const box = await on.boundingBox();
    const drag = type => session.send('Input.dispatchDragEvent', {
      type, x: box.x + box.width / 2, y: box.y + box.height / 2,
      data: { items: [], files: [file], dragOperationsMask: 1 }
    });
    await drag('dragEnter');
    await drag('dragOver');
    const saved = page.waitForResponse(r => r.request().method() === 'POST' && r.url().endsWith('/items'));
    await drag('drop');
    const item = await (await saved).json();
    assert.equal(item.channel_id, channel.id);
    assert.equal(item.thread_id ?? null, threadId);
    assert.equal(item.attachments[0].filename, 'layout.txt');
    assert.equal(await input.inputValue(), 'Unrelated draft');
  }
  await drop(disclosure, null);
  assert.equal(await disclosure.getAttribute('aria-expanded'), 'false');
  await disclosure.click();
  await target.waitFor();
  await drop(target, design.id);
});

test('a folded channel accepts moves and Shelf copies at its arrow and keeps its fold when reordered', async t => {
  const { page, channel, design, post } = await fixture(t);
  const disclosure = toggle(page, 'visual');
  await disclosure.click();
  await thread(page, design.id).waitFor({ state: 'detached' });
  const item = await post('channels/notes/items', { body: 'Art direction' });
  const article = page.locator(`article[data-item-id="${item.id}"]`);
  await article.hover();
  await button(article, 'More').click();
  await page.getByRole('menuitem', { name: 'Add to Shelf', exact: true }).click();
  const copied = page.waitForResponse(r => r.url().endsWith('/items/copy'));
  await page.locator('[data-wzyrm-part="shelf"] button.grip').dragTo(disclosure);
  const [copy] = await (await copied).json();
  assert.equal(copy.channel_id, channel.id);
  assert.ok(!copy.thread_id);
  await article.hover();
  await article.locator('[data-move-item-grip]').dragTo(disclosure);
  await article.waitFor({ state: 'detached' });
  const rows = await (await page.request.get('/api/v1/channels/visual/items')).json();
  assert.ok(rows.some(row => row.id === item.id && !row.thread_id));
  const reordered = page.waitForResponse('**/api/v1/channels/reorder');
  await row(page, 'visual').dragTo(toggle(page, 'general'), { targetPosition: { x: 10, y: 3 } });
  assert.ok((await reordered).ok());
  await page.reload();
  await button(page, 'Expand threads in visual').waitFor();
  assert.equal(await page.locator('[data-channel-drop-slug]').first().getAttribute('data-channel-drop-slug'), 'visual');
  assert.equal(await toggle(page, 'general').getAttribute('aria-expanded'), 'true');
});

test('touch disclosure works without hover, respects reduced motion and prunes a deleted last thread', async t => {
  const { page, channel, design } = await fixture(t, true);
  const disclosure = toggle(page, 'visual');
  const box = await disclosure.boundingBox();
  assert.ok(box.width >= 40 && box.height >= 40);
  assert.equal(await disclosure.locator('svg').evaluate(n => getComputedStyle(n).transitionDuration), '0s');
  await disclosure.tap();
  assert.equal(await thread(page, design.id).count(), 0);
  assert.equal(await row(page, 'notes').getAttribute('aria-current'), 'page');
  await disclosure.tap();
  await thread(page, design.id).waitFor();
  assert.equal(await page.locator('.thread-list').evaluateAll(nodes => nodes.flatMap(n => n.getAnimations()).length), 0);
  await disclosure.tap();
  assert.deepEqual(await folds(page), [channel.id]);
  assert.ok((await page.request.delete('/api/v1/threads/' + design.id)).ok());
  await disclosure.waitFor({ state: 'detached' });
  assert.deepEqual(await folds(page), []);
  await row(page, 'visual').tap();
  await page.waitForURL('**/#channel/visual');
});
