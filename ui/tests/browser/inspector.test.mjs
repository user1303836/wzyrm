// Run with Playwright available to Node and WZYRM_TEST_DAEMON pointing at a freshly built wzyrmd.
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { join } from 'node:path';
import { DatabaseSync } from 'node:sqlite';
import { after, before, test } from 'node:test';
import { startHub } from './hub.mjs';
import { longPressSelect } from './touch.mjs';
import { generateSyntheticPng, generateSyntheticWav } from './themeFixture.mjs';

const { chromium } = createRequire(import.meta.url)('playwright');
const panel = '[data-wzyrm-part="inspector-drawer"]';
const photo = (name, i) => [name + '.png', 'image/png', generateSyntheticPng(140, 100, (x, y) => [x, y, i * 51])];
const wav = name => [name + '.wav', 'audio/wav', generateSyntheticWav()];
let hub, browser, a, b, c, d, audio, link;

async function save(body, ...files) {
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
  a = await save('Choose a quieter opening');
  b = await save('Keep the reflection');
  c = await save('Print candidates', photo('riverbank', 1), photo('shorebirds', 2));
  d = await save('Delivery manifest', ['packing-list.txt', 'text/plain', 'Two prints']);
  audio = await save('Field recordings', wav('garden'), wav('evening'));
  link = await save('Artist reference');
  const db = new DatabaseSync(join(hub.home, 'wzyrm.db'));
  try {
    db.exec('PRAGMA busy_timeout=5000');
    db.prepare('UPDATE items SET pinned=1 WHERE id IN (?,?)').run(a.id, b.id);
    db.prepare(`INSERT INTO link_embeds (id,item_id,url,domain,title,status,created_at)
      VALUES ('portfolio',?,?, 'example.invalid','Field journal','ready',?)`)
      .run(link.id, 'https://example.invalid/journal', new Date().toISOString());
  } finally {
    db.close();
  }
});

after(async () => { await browser?.close(); await hub?.close(); });

async function workspace(t, platform, events, touch = false) {
  const context = await browser.newContext({ baseURL: hub.baseURL, viewport: { width: 1440, height: 900 },
    isMobile: touch, hasTouch: touch, serviceWorkers: 'block' });
  if (events) await context.routeWebSocket(/\/api\/v1\/events/, socket => events.resolve(socket));
  if (platform) await context.addInitScript(platform => {
    Object.defineProperty(navigator, 'platform', { value: platform });
    localStorage.wzyrm_hub_url = location.origin;
    localStorage.wzyrm_updates_auto = 'false';
    window.tauriEvents = {};
    const event = { listen: async (name, handler) => {
      window.tauriEvents[name] = handler;
      return () => delete window.tauriEvents[name];
    } };
    window.__TAURI__ = { event, core: { invoke: async (name, args) => {
      if (name === 'get_hub_config') return { url: location.origin };
      if (name === 'prepare_drag_files') return args.items.map(file => '/' + file.filename);
      return null;
    } } };
  }, platform);
  const page = await context.newPage();
  const errors = [];
  page.on('pageerror', e => errors.push(e.message));
  t.after(async () => { await context.close(); assert.deepEqual(errors, []); });
  page.setDefaultTimeout(4500);
  await page.goto('/');
  await page.locator('main textarea').waitFor();
  const card = item => page.locator('main article[data-item-id="' + item.id + '"]');
  const row = file => page.locator('[data-file-row="' + file.id + '"]');
  const tile = file => page.locator('[data-sheet-cell] [data-attachment-id="' + file.id + '"]');
  const drawer = page.locator(panel);
  const mode = name => page.locator('[data-view-mode="' + name + '"]').click();
  const lens = name => page.getByRole('navigation', { name: 'Views' }).getByRole('button', { name, exact: true }).click();
  await card(a).getByText(a.body).click();
  await page.keyboard.press('i');
  const original = await drawer.elementHandle();
  async function showing(item, file) {
    await page.waitForFunction(body => document.querySelector('[data-inspector-note]')?.value === body, item.body);
    assert.ok(await original.evaluate(el => el.isConnected), 'Inspector must stay mounted');
    if (file) await drawer.getByRole('button', { name: 'Download ' + file.filename + ' to this device', exact: true }).waitFor();
  }
  await showing(a);
  return { page, card, row, tile, drawer, mode, lens, showing };
}

for (const platform of [null, 'Win32', 'MacIntel', 'Linux x86_64']) {
  test('Inspector follows Stream A → B, Grid C and Files D in ' + (platform ? 'Tauri mock ' + platform : 'the browser'), async t => {
    const { page, card, tile, row, mode, lens, showing, drawer } = await workspace(t, platform);
    await card(b).getByText(b.body).click();
    await showing(b);
    await mode('grid');
    const [left, right] = c.attachments;
    await tile(right).click();
    await showing(c, right);
    assert.equal(await page.locator('dialog[open]').count(), 0);
    await tile(left).click();
    await showing(c, left);
    await drawer.getByRole('button', { name: right.filename, exact: true }).click();
    await showing(c, right);
    await tile(left).click();
    await showing(c, left);
    await lens('Files');
    const [file] = d.attachments;
    await row(file).locator('.filename').click();
    await showing(d, file);
    assert.equal(await row(file).getAttribute('aria-expanded'), 'true');
    await row(right).locator('.filename').click();
    await showing(c, right);
    await page.keyboard.press('i');
    await drawer.waitFor({ state: 'hidden' });
  });
}

test('Pinned body and Jump keep the clicked post available to the Inspector shortcut on desktop', async t => {
  const { page, drawer } = await workspace(t);
  const pins = page.locator('[data-wzyrm-part="pinned-drawer"]');
  for (const item of [b, a]) {
    await drawer.getByRole('button', { name: 'Close inspector' }).click();
    await page.getByRole('button', { name: 'Pinned items', exact: true }).click();
    const row = pins.locator('[data-pinned-id="' + item.id + '"]');
    await (item === b ? row.getByText(item.body) : row.getByRole('button', { name: 'Jump', exact: true })).click();
    await page.locator('main article.item-jump-highlight').getByText(item.body).waitFor();
    assert.ok(await pins.isVisible());
    await page.keyboard.press('i');
    await drawer.waitFor();
    assert.equal(await drawer.locator('[data-inspector-note]').inputValue(), item.body);
  }
});

test('Inspector follows Pinned, Links, Media, Audio, Semantic and Quick Find', async t => {
  const { page, card, tile, mode, lens, showing } = await workspace(t);
  await lens('Pinned');
  await card(b).getByText(b.body).click();
  await showing(b);
  await lens('Links');
  await card(link).getByText(link.body).click();
  await showing(link);
  await lens('Media');
  const [left, right] = c.attachments;
  await tile(right).click();
  await showing(c, right);
  await lens('Audio');
  const sample = file => page.locator('[data-audio-row="' + file.id + '"]');
  const [one, two] = audio.attachments;
  await sample(two).locator('.sample-name').click();
  await showing(audio, two);
  await sample(one).locator('.number').first().click();
  await showing(audio, one);
  await page.locator('[data-channel-drop-slug="general"]').click();
  await mode('semantic');
  await page.locator('[data-semantic-cell="' + b.id + '"]').click();
  await showing(b);
  await page.locator('[data-semantic-cell="' + a.id + '"]').click();
  await showing(a);
  const find = async (query, item) => {
    await page.getByRole('button', { name: 'Quick Find', exact: true }).click();
    await page.getByRole('combobox', { name: 'Quick Find' }).fill(query);
    await page.locator('#qf-results[aria-busy="false"] [data-item-id="' + item.id + '"]').first().click();
    await page.locator('#qf-results').waitFor({ state: 'hidden' });
  };
  await find('reflection', b);
  await showing(b);
  await find('shorebirds', c);
  await showing(c, right);
  await card(c).getByRole('button', { name: 'Select ' + left.filename, exact: true }).click();
  await showing(c, right);
});

test('desktop Quick Find and the audio shortcut preserve a specific sibling file', async t => {
  const { page, drawer, showing, lens } = await workspace(t, 'Win32');
  const [, right] = c.attachments;
  await page.evaluate(({ id, file }) => window.tauriEvents['wzyrm://quick-find-result']({
    payload: { kind: 'item', id, target: { attachment_id: file, child_id: file, field: 'file' } }
  }), { id: c.id, file: right.id });
  await showing(c, right);
  await lens('Audio');
  const [, two] = audio.attachments;
  await page.locator('[data-audio-row="' + two.id + '"] .sample-name').click();
  await showing(audio, two);
  await page.keyboard.press('i');
  await drawer.waitFor({ state: 'detached' });
  await page.keyboard.press('i');
  await drawer.getByRole('button', { name: 'Download ' + two.filename + ' to this device', exact: true }).waitFor();
});

async function openCollection(page) {
  const collection = { slug: 'prints', thread_id: 'archive', title: 'Prints', owner: 'studio', status: 'done',
    total_blocks: 3, archived_blocks: 3, downloaded_files: 2, failed_files: 0, preview_attachment_ids: [] };
  await page.route('**/api/v1/channels/*/items?*', async route => {
    const blocks = [a, b, c].map(item => ({ ...item, thread_id: collection.thread_id,
      metadata: { arena_parent_id: link.id, arena_channel_slug: 'prints' } }));
    if (route.request().url().includes('arena_slug=prints')) return route.fulfill({ json: blocks.reverse() });
    await route.fulfill({ json: [{ ...link, metadata: { arena_collection: collection } }] });
  });
  await page.reload();
  await page.getByRole('button', { name: 'Open Are.na collection Prints' }).click();
}

test('Are.na lets touch users select individual image and text blocks without previewing them', async t => {
  const { page, drawer } = await workspace(t, null, null, true);
  await page.setViewportSize({ width: 412, height: 915 });
  await openCollection(page);
  const cdp = await page.context().newCDPSession(page);
  const selection = page.getByRole('region', { name: 'Selected blocks' });
  for (const item of [c, a]) {
    const block = page.locator('[data-block-id="' + item.id + '"]');
    await block.waitFor();
    assert.equal(await page.locator('[data-block-id] .check:visible').count(), 0);
    await longPressSelect(page, cdp, block.locator('.target'));
    await selection.getByText('1 selected').waitFor();
    assert.equal(await block.locator('.check').getAttribute('aria-pressed'), 'true');
    assert.equal(await page.locator('[data-block-id] .check:visible').count(), 3);
    assert.equal(await page.locator('[data-wzyrm-part="lightbox"]').count(), 0);
    assert.ok(!await drawer.isVisible());
    await block.locator('.check').tap();
    await selection.waitFor({ state: 'hidden' });
  }
});

test('collection clicks and arrow keys browse blocks without following a range selection', async t => {
  const { page, drawer } = await workspace(t);
  await openCollection(page);
  const block = item => page.locator('[data-block-id="' + item.id + '"] .target');
  const showing = item => page.waitForFunction(body => document.querySelector('[data-inspector-note]')?.value === body, item.body);
  await block(a).click();
  await showing(a);
  await block(b).click();
  await showing(b);
  await page.keyboard.press('ArrowRight');
  await showing(c);
  await page.keyboard.press('Shift+ArrowLeft');
  await showing(c);
  await page.keyboard.press('i');
  await drawer.waitFor({ state: 'detached' });
});

test('actions, links, Lightbox and modified selections keep the inspected file intact', async t => {
  const { page, card, tile, row, drawer, mode, lens, showing } = await workspace(t);
  const [left, right] = c.attachments;
  const unchanged = async () => assert.equal(await drawer.locator('[data-inspector-note]').inputValue(), a.body);
  await card(b).hover();
  await card(b).getByRole('button', { name: 'More', exact: true }).click();
  await page.getByRole('menuitem').first().waitFor();
  await unchanged();
  await page.keyboard.press('Escape');
  const anchor = card(link).locator('a').first();
  await anchor.evaluate(node => node.addEventListener('click', e => {
    window.linkActivated = !e.defaultPrevented;
    e.preventDefault();
  }));
  await anchor.click();
  assert.ok(await page.evaluate(() => window.linkActivated));
  await unchanged();
  const box = page.locator('[data-wzyrm-part="lightbox"]');
  await card(c).getByAltText(right.filename).click();
  await box.waitFor();
  await page.keyboard.press('Escape');
  await box.waitFor({ state: 'hidden' });
  await unchanged();
  await card(c).getByAltText(left.filename).click({ modifiers: ['ControlOrMeta'] });
  await card(c).getByAltText(right.filename).click({ modifiers: ['Shift'] });
  await unchanged();
  assert.equal(await card(c).locator('[data-attachment-select][aria-pressed="true"]').count(), 2);
  await mode('grid');
  await tile(right).click({ modifiers: ['Meta'] });
  await tile(left).dispatchEvent('click', { ctrlKey: true, detail: 1 });
  assert.equal(await page.locator('[data-sheet-cell].selected').count(), 0);
  await unchanged();
  await tile(right).click();
  await showing(c, right);
  await tile(left).hover();
  await page.locator('[data-sheet-cell]').getByRole('button', { name: 'Preview ' + left.filename }).click();
  await box.waitFor();
  await page.keyboard.press('Escape');
  await box.waitFor({ state: 'hidden' });
  await showing(c, right);
  await lens('Files');
  await row(d.attachments[0]).locator('.filename').click({ modifiers: ['ControlOrMeta'] });
  await row(left).locator('.filename').click({ modifiers: ['Shift'] });
  assert.ok(await page.locator('[data-file-row][aria-selected="true"]').count() >= 2);
  await showing(c, right);
});

test('keyboard focus and saving an edited note while switching Inspector do not cross posts', async t => {
  const { page, card, tile, mode, showing, drawer } = await workspace(t);
  await page.keyboard.press('ArrowDown');
  await showing(b);
  const note = await save('First draft');
  await card(note).getByText(note.body).click();
  await showing(note);
  const input = drawer.locator('[data-inspector-note]');
  await input.fill('Approved for printing');
  await card(a).getByText(a.body).click();
  await showing(a);
  await card(note).getByText('Unsaved edit', { exact: true }).waitFor();
  assert.equal((await (await page.request.get('/api/v1/items/' + note.id)).json()).body, note.body);
  await card(note).getByText(note.body).click();
  await showing({ body: 'Approved for printing' });
  const patch = page.waitForResponse(r => r.url().endsWith('/items/' + note.id) && r.request().method() === 'PATCH');
  await input.press('Control+Enter');
  await card(a).getByText(a.body).click();
  await showing(a);
  assert.ok((await patch).ok());
  await card(note).getByText('Approved for printing').waitFor();
  await showing(a);
  await mode('grid');
  const [left, right] = c.attachments;
  await tile(left).click();
  await showing(c, left);
  await page.keyboard.press('ArrowRight');
  await showing(c, right);
  await page.keyboard.press('Space');
  await page.locator('[data-wzyrm-part="lightbox"][aria-label="' + right.filename + '"]').waitFor();
});

test('live edits, pins, tags, moves, file changes and deletion follow the inspected post', async t => {
  const { page, card, mode, tile, drawer, showing } = await workspace(t);
  const post = await save('Live proof', photo('contact', 3), photo('final', 4));
  const [left, right] = post.attachments;
  await card(post).waitFor();
  await mode('grid');
  await tile(right).click();
  await showing(post, right);
  const api = async (method, path, data) => {
    const res = await page.request.fetch('/api/v1/' + path, { method, data });
    assert.ok(res.ok(), method + ' ' + path + ' ' + res.status());
    return res.json();
  };
  const item = 'items/' + post.id;
  const file = 'attachments/' + right.id;
  const next = await api('PATCH', item, { body: 'Approved proof', pinned: true });
  await showing(next, right);
  await drawer.getByRole('button', { name: 'Unpin entire post', exact: true }).waitFor();
  await api('POST', item + '/tags', { add: ['spring'] });
  await drawer.getByText('spring', { exact: true }).waitFor();
  await api('POST', file + '/tags', { add: ['printable'] });
  await drawer.getByText('printable', { exact: true }).waitFor();
  await api('PATCH', file, { filename: 'final-print.png' });
  await showing(next, { filename: 'final-print.png' });
  await api('PATCH', item, { channel_slug: 'notes' });
  await tile(right).waitFor({ state: 'detached' });
  await drawer.getByRole('button', { name: '#notes', exact: true }).waitFor();
  await showing(next, { filename: 'final-print.png' });
  const current = await api('GET', item);
  await api('DELETE', file + '/at/' + current.seq);
  await showing(next, left);
  assert.equal(await drawer.getByText('printable', { exact: true }).count(), 0);
  await api('DELETE', item);
  await drawer.waitFor({ state: 'detached' });
});

test('attachment.ready refreshes metadata for the same inspected file', async t => {
  const events = Promise.withResolvers();
  const { page, mode, tile, drawer, showing } = await workspace(t, null, events);
  const [left] = c.attachments;
  let format = 'Initial';
  await page.route('**/attachments/' + left.id + '/metadata', async route => {
    const data = await (await route.fetch()).json();
    data.metadata.format = format;
    await route.fulfill({ json: data });
  });
  try {
    await mode('grid');
    await tile(left).click();
    const table = drawer.locator('[data-inspector-meta-table]');
    await table.getByText(format, { exact: true }).waitFor();
    const seq = 100000;
    format = 'Processed';
    await page.route('**/items/' + c.id, route => route.fulfill({ json: { ...c, seq } }));
    (await events.promise).send(JSON.stringify({
      type: 'attachment.ready', seq, item_id: c.id, channel_id: c.channel_id,
      payload: { item_id: c.id, attachment_id: left.id }
    }));
    await table.getByText(format, { exact: true }).waitFor();
    await showing(c, left);
  } finally {
    if (!page.isClosed()) await page.unrouteAll({ behavior: 'wait' });
  }
});

test('an attachment deletion event drops the inspected sibling from both Inspector and the feed', async t => {
  const events = Promise.withResolvers();
  const { page, card, drawer, showing } = await workspace(t, null, events);
  const [left, right] = c.attachments;
  await card(c).getByText(c.body).click();
  await drawer.getByRole('button', { name: right.filename, exact: true }).click();
  await showing(c, right);
  const seq = 100000;
  await page.route('**/items/' + c.id, route => route.fulfill({ json: { ...c, seq, attachments: [left] } }));
  (await events.promise).send(JSON.stringify({
    type: 'attachment.deleted', seq, item_id: c.id, channel_id: c.channel_id,
    payload: { item_id: c.id, attachment_id: right.id }
  }));
  await showing(c, left);
  assert.equal(await card(c).locator('.photo').count(), 1);
  assert.equal(await drawer.getByRole('button', { name: right.filename, exact: true }).count(), 0);
});

test('a delayed metadata response cannot overwrite a newly inspected attachment', async t => {
  const { page, mode, tile, drawer, showing } = await workspace(t);
  const [left, right] = c.attachments;
  const request = Promise.withResolvers();
  await page.route('**/attachments/' + left.id + '/metadata', r => request.resolve(r), { times: 1 });
  await mode('grid');
  await tile(left).click();
  await showing(c, left);
  const pending = await request.promise;
  const previous = await pending.fetch();
  assert.ok(previous.ok());
  const next = page.waitForResponse(r => r.url().endsWith(right.id + '/metadata'));
  await tile(right).click();
  await showing(c, right);
  await (await next).finished();
  const stale = await previous.json();
  stale.metadata.format = 'old dimensions';
  await pending.fulfill({ json: stale });
  await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
  await showing(c, right);
  assert.equal(await drawer.getByText('old dimensions').count(), 0);
});

async function holdWrite(page, path, method) {
  const held = Promise.withResolvers();
  const pattern = '**/api/v1/' + path;
  await page.route(pattern, async route => {
    if (route.request().method() !== method) return route.continue();
    try {
      const response = await route.fetch();
      assert.ok(response.ok());
      held.resolve(async () => {
        const delivered = page.waitForResponse(res => res.request() === route.request());
        await route.fulfill({ response });
        await (await delivered).finished();
        await page.evaluate(() => new Promise(resolve => requestAnimationFrame(() => requestAnimationFrame(resolve))));
      });
    } catch (error) { held.reject(error); }
  });
  return held;
}

test('Inspector keeps unsent names and post tags with their own posts until cancelled', async t => {
  const { page, card, drawer, showing } = await workspace(t);
  const writes = [];
  page.on('request', r => {
    if (/\/(tags|attachments\/[^/]+)$/.test(r.url()) && r.method() !== 'GET') writes.push(r.url());
  });
  const add = drawer.getByRole('button', { name: 'Add tag to post' });
  const tag = drawer.getByRole('textbox', { name: 'Tag name' });
  const rename = drawer.getByRole('button', { name: 'Rename file' });
  const input = drawer.getByRole('textbox', { name: 'File name' });
  await card(c).getByText(c.body).click();
  await rename.click();
  await input.fill('new-catalog.png');
  await add.click();
  await tag.fill('unsubmitted');
  await card(b).getByText(b.body).click();
  await showing(b);
  await add.click();
  assert.equal(await tag.inputValue(), '');
  await tag.fill('other');
  await card(c).getByText(c.body).click();
  await showing(c);
  await rename.click();
  assert.equal(await input.inputValue(), 'new-catalog.png');
  await input.press('Escape');
  await add.click();
  assert.equal(await tag.inputValue(), 'unsubmitted');
  await tag.press('Escape');
  await rename.click();
  assert.equal(await input.inputValue(), c.attachments[0].filename);
  await add.click();
  assert.equal(await tag.inputValue(), '');
  await card(b).getByText(b.body).click();
  await add.click();
  assert.equal(await tag.inputValue(), 'other');
  assert.deepEqual(writes, []);
});

test('Inspector restores sibling drafts independently on a phone', async t => {
  const { page, card, drawer } = await workspace(t, null, null, true);
  await card(c).getByText(c.body).tap();
  await page.setViewportSize({ width: 412, height: 915 });
  const [left, right] = c.attachments;
  const select = async file => drawer.getByRole('button', { name: file.filename, exact: true }).tap();
  const add = drawer.getByRole('button', { name: 'Add tag to this file' });
  const tag = drawer.getByRole('textbox', { name: 'Tag name' });
  const rename = drawer.getByRole('button', { name: 'Rename file' });
  const input = drawer.getByRole('textbox', { name: 'File name' });
  await select(right);
  await rename.tap();
  await input.fill('new-mobile.png');
  await add.tap();
  await tag.fill('second');
  await select(left);
  await rename.tap();
  assert.equal(await input.inputValue(), left.filename);
  await add.tap();
  assert.equal(await tag.inputValue(), '');
  await select(right);
  await rename.tap();
  assert.equal(await input.inputValue(), 'new-mobile.png');
  await add.tap();
  assert.equal(await tag.inputValue(), 'second');
});

test('a failed rename after switching posts reports the error and retains a retryable filename', { timeout: 15000 }, async t => {
  const { page, card, drawer, showing } = await workspace(t);
  const post = await save('Proof to rename', photo('original', 3));
  const file = post.attachments[0];
  await card(post).getByText(post.body).click();
  const pending = Promise.withResolvers();
  await page.route('**/api/v1/attachments/' + file.id, route => pending.resolve(route), { times: 1 });
  await drawer.getByRole('button', { name: 'Rename file' }).click();
  const input = drawer.getByRole('textbox', { name: 'File name' });
  await input.fill('lost-name.png');
  await input.press('Enter');
  const request = await pending.promise;
  await card(b).getByText(b.body).click();
  await showing(b);
  await request.fulfill({ status: 503, json: { error: 'unavailable' } });
  await page.getByText(/Could not rename/).first().waitFor();
  await showing(b);
  assert.equal(await input.count(), 0);
  await card(post).getByText(post.body).click();
  await drawer.getByRole('alert').filter({ hasText: /Could not rename/ }).waitFor();
  assert.equal(await input.inputValue(), 'lost-name.png');
  await input.press('Enter');
  await showing(post, { filename: 'lost-name.png' });
  await input.waitFor({ state: 'hidden' });
});

test('the visible note follows a newer edit while its earlier save is returning', { timeout: 15000 }, async t => {
  const { page, card, drawer, showing } = await workspace(t);
  const post = await save('Print crop');
  await card(post).getByText(post.body).click();
  await showing(post);
  const held = await holdWrite(page, 'items/' + post.id, 'PATCH');
  const input = drawer.locator('[data-inspector-note]');
  await input.fill('First edit');
  await input.press('Control+Enter');
  const release = await held.promise;
  const edit = await page.request.patch('/api/v1/items/' + post.id, { data: { body: 'Final revision' } });
  assert.ok(edit.ok());
  await card(post).getByText('Final revision').waitFor();
  await release();
  await showing(await edit.json());
  assert.equal(await drawer.getByText('Saved', { exact: true }).count(), 0);
});

test('an explicit phone note save still pending when Inspector closes cannot restore a deleted gallery', { timeout: 15000 }, async t => {
  const { page, card, drawer } = await workspace(t, null, null, true);
  const post = await save('Phone contact sheet', photo('north', 1), photo('south', 2));
  await card(post).getByText(post.body).tap();
  await page.setViewportSize({ width: 412, height: 915 });
  const path = 'items/' + post.id;
  const held = await holdWrite(page, path, 'PATCH');
  const note = drawer.locator('[data-inspector-note]');
  await note.fill('Closing this post');
  await drawer.getByRole('button', { name: 'Save', exact: true }).tap();
  await drawer.getByRole('button', { name: 'Close inspector' }).tap();
  const release = await held.promise;
  await card(b).getByRole('button', { name: 'More', exact: true }).tap();
  await page.getByRole('menuitem', { name: 'Inspect', exact: true }).tap();
  await note.waitFor();
  assert.equal(await note.inputValue(), b.body);
  assert.ok((await page.request.delete('/api/v1/' + path)).ok());
  await card(post).waitFor({ state: 'detached' });
  await release();
  assert.equal(await note.inputValue(), b.body);
  await drawer.getByRole('button', { name: 'Close inspector' }).tap();
  assert.equal(await card(post).count(), 0);
  assert.equal((await page.request.get('/api/v1/' + path)).status(), 404);
});

for (const [write, later] of [
  ['note', 'delete'], ['tag', 'delete'], ['note', 'edit'], ['tag', 'edit'], ['untag', 'tag'], ['file tag', 'remove file']
]) {
  test(`late Inspector ${write} cannot undo a subsequent ${later}`, { timeout: 15000 }, async t => {
    const { page, card, drawer, showing } = await workspace(t);
    const post = await save('Proof ' + write + ' ' + later, photo('upper', 2), photo('lower', 3));
    const [left, right] = post.attachments;
    const path = 'items/' + post.id;
    const api = async (path, method, data) => {
      const response = await page.request.fetch('/api/v1/' + path, { method, data });
      assert.ok(response.ok(), method + ' ' + path);
      return response.json();
    };
    if (write === 'untag') await api(path + '/tags', 'POST', { add: ['linen'] });
    await card(post).getByText(post.body).click();
    await showing(post);
    const file = write === 'file tag';
    if (file) await drawer.getByRole('button', { name: right.filename, exact: true }).click();
    const tagPath = file ? 'attachments/' + right.id + '/tags' : path + '/tags';
    const held = await holdWrite(page, write === 'note' ? path : tagPath, write === 'note' ? 'PATCH' : 'POST');
    if (write === 'note') {
      await drawer.locator('[data-inspector-note]').fill('First local change');
      await drawer.locator('[data-inspector-note]').press('Control+Enter');
    } else if (write === 'untag') {
      await drawer.getByRole('button', { name: 'Remove tag linen from post' }).click();
    } else {
      await drawer.getByRole('button', { name: file ? 'Add tag to this file' : 'Add tag to post' }).click();
      const input = drawer.getByRole('textbox', { name: 'Tag name' });
      await input.fill('linen');
      await input.press('Enter');
    }
    await card(b).getByText(b.body).click();
    const release = await held.promise;
    await showing(b);
    if (later === 'delete') {
      await api(path, 'DELETE');
      await card(post).waitFor({ state: 'detached' });
      await release();
      assert.equal(await card(post).count(), 0);
      assert.equal((await page.request.get('/api/v1/' + path)).status(), 404);
    } else if (later === 'remove file') {
      const current = await api(path, 'GET');
      await api('attachments/' + right.id + '/at/' + current.seq, 'DELETE');
      await card(post).locator('.photo').nth(1).waitFor({ state: 'detached' });
      await release();
      assert.equal(await card(post).locator('.photo').count(), 1);
      await card(post).getByText(post.body).click();
      await showing(post, left);
      return;
    } else {
      const updated = later === 'edit' ? await api(path, 'PATCH', { body: 'Newer change on phone' })
        : await api(tagPath, 'POST', { add: ['canvas'] });
      const visible = card(post).getByText(later === 'edit' ? updated.body : 'canvas');
      await visible.waitFor();
      await release();
      assert.ok(await visible.isVisible());
      await showing(b);
      await card(post).getByText(updated.body).click();
      await showing(updated);
      if (later === 'tag') await drawer.getByText('canvas', { exact: true }).waitFor();
      return;
    }
    await showing(b);
  });
}

test('Inspector note edits protect against reload across dirty, 503 failed, conflict, and in-flight states and recover safely', { timeout: 45000 }, async t => {
  const { page, card, drawer } = await workspace(t);
  await drawer.getByRole('button', { name: 'Close inspector' }).click();
  await drawer.waitFor({ state: 'detached' });

  async function openEditNote(item) {
    await card(item).scrollIntoViewIfNeeded();
    await card(item).hover();
    await card(item).getByRole('button', { name: 'More', exact: true }).click();
    await page.getByRole('menuitem', { name: 'Inspect', exact: true }).click();
    const input = drawer.locator('[data-inspector-note]');
    await input.waitFor();
    return input;
  }

  async function expectBeforeUnload(action) {
    const dialog = Promise.withResolvers();
    const handler = async d => {
      if (d.type() === 'beforeunload') {
        if (action === 'accept') await d.accept();
        else await d.dismiss();
        dialog.resolve(true);
      } else {
        await d.dismiss();
      }
    };
    page.once('dialog', handler);
    const reload = page.reload({ waitUntil: 'domcontentloaded', timeout: action === 'dismiss' ? 1200 : 4500 }).catch(() => {});
    try {
      const fired = await Promise.race([
        dialog.promise,
        reload.then(() => false)
      ]);
      assert.equal(fired, true, `expected beforeunload dialog on reload (${action})`);
      if (action === 'accept') {
        await reload;
        await page.locator('main textarea').waitFor();
      }
    } finally {
      page.off('dialog', handler);
    }
  }

  async function expectCleanReload() {
    let dialogs = 0;
    const handler = async dialog => { dialogs++; await dialog.accept(); };
    page.on('dialog', handler);
    try {
      await page.reload({ waitUntil: 'domcontentloaded' });
      await page.locator('main textarea').waitFor();
    } finally {
      page.off('dialog', handler);
    }
    assert.equal(dialogs, 0, 'expected clean reload with no beforeunload warning');
  }

  // (a) Dirty focused edits survive reload and clear only on explicit discard or save.
  const p1 = await save('Original note A');
  await card(p1).waitFor();
  let input = await openEditNote(p1);
  await input.fill('Unsaved focused draft');
  await expectBeforeUnload('dismiss');
  await expectBeforeUnload('accept');
  await card(p1).getByText('Unsaved edit', { exact: true }).waitFor();
  input = await openEditNote(p1);
  assert.equal(await input.inputValue(), 'Unsaved focused draft');
  await expectBeforeUnload('dismiss');
  await input.press('Escape');
  assert.equal(await input.inputValue(), 'Unsaved focused draft');
  await drawer.getByRole('button', { name: 'Discard', exact: true }).click();
  assert.equal(await input.inputValue(), 'Original note A');
  await expectCleanReload();
  input = await openEditNote(p1);
  assert.equal(await input.inputValue(), 'Original note A');
  // Ordinary successful save clears both persisted edit and beforeunload warning.
  await input.fill('Saved note A');
  const okPatch = page.waitForResponse(r => r.url().endsWith('/items/' + p1.id) && r.request().method() === 'PATCH');
  await input.press('Control+Enter');
  assert.ok((await okPatch).ok());
  await card(p1).getByText('Saved note A').waitFor();
  await expectCleanReload();
  await drawer.waitFor({ state: 'detached' });

  // Remote edit while away surfaces conflict UI cleanly on reopen without overwriting remote.
  input = await openEditNote(p1);
  await input.fill('Offline local edit A');
  await expectBeforeUnload('accept');
  assert.ok((await page.request.patch('/api/v1/items/' + p1.id, { data: { body: 'Remote while away A' } })).ok());
  await card(p1).getByText('Remote while away A').waitFor();
  input = await openEditNote(p1);
  assert.equal(await input.inputValue(), 'Offline local edit A');
  await drawer.getByText('Remote while away A', { exact: true }).waitFor();
  await drawer.getByRole('button', { name: 'Use latest', exact: true }).click();
  assert.equal(await input.inputValue(), 'Remote while away A');
  await expectCleanReload();

  // (b) 503 failed save warns while open, while closed, and while another item is selected; recovers with Retry save.
  const p2 = await save('Original note B');
  await card(p2).waitFor();
  const failPattern = '**/api/v1/items/' + p2.id;
  await page.route(failPattern, route =>
    route.request().method() === 'PATCH'
      ? route.fulfill({ status: 503, json: { error: 'unavailable' } })
      : route.continue()
  );
  input = await openEditNote(p2);
  await input.fill('Retryable edit B');
  await input.press('Control+Enter');
  await drawer.getByText(/Couldn't save/).waitFor();
  await drawer.getByRole('button', { name: 'Retry save', exact: true }).waitFor();
  await expectBeforeUnload('dismiss');

  // Close drawer -> beforeunload must STILL fire.
  await drawer.getByRole('button', { name: 'Close inspector' }).click();
  await drawer.waitFor({ state: 'detached' });
  await expectBeforeUnload('dismiss');

  // Select another item -> beforeunload must STILL fire; accept reload and recover.
  await card(a).getByText(a.body).click();
  await page.keyboard.press('i');
  await drawer.waitFor();
  await expectBeforeUnload('accept');
  await page.unroute(failPattern);

  input = await openEditNote(p2);
  assert.equal(await input.inputValue(), 'Retryable edit B');
  const retryBtn = drawer.getByRole('button', { name: 'Retry save', exact: true });
  await retryBtn.waitFor();
  const retryPatch = page.waitForResponse(r => r.url().endsWith('/items/' + p2.id) && r.request().method() === 'PATCH');
  await retryBtn.click();
  assert.ok((await retryPatch).ok());
  await card(p2).getByText('Retryable edit B').waitFor();
  await expectCleanReload();

  // Closing alone leaves the draft local even when the hub is available.
  const writes = [];
  page.on('request', r => {
    if (r.method() === 'PATCH' && r.url().endsWith('/items/' + p2.id)) writes.push(r.postDataJSON());
  });
  input = await openEditNote(p2);
  await input.fill('Closed drawer edit');
  await drawer.getByRole('button', { name: 'Close inspector' }).click();
  await drawer.waitFor({ state: 'detached' });
  await card(p2).getByText('Unsaved edit', { exact: true }).waitFor();
  await expectBeforeUnload('dismiss');
  input = await openEditNote(p2);
  assert.equal(await input.inputValue(), 'Closed drawer edit');
  assert.deepEqual(writes, []);

  // A failure arriving after the drawer closes must not consume the draft.
  const pending = Promise.withResolvers();
  await page.route(failPattern, route => {
    if (route.request().method() !== 'PATCH') return route.continue();
    pending.resolve(route);
  });
  await input.press('Control+Enter');
  const route = await pending.promise;
  await drawer.getByRole('button', { name: 'Close inspector' }).click();
  await drawer.waitFor({ state: 'detached' });
  await route.fulfill({ status: 503, json: { error: 'unavailable' } });
  await expectBeforeUnload('dismiss');
  await page.unroute(failPattern);
  input = await openEditNote(p2);
  await drawer.getByRole('button', { name: 'Retry save', exact: true }).waitFor();
  assert.equal(await input.inputValue(), 'Closed drawer edit');
  await drawer.getByRole('button', { name: 'Discard', exact: true }).click();
  await expectCleanReload();

  // (c) Remote conflict warns on reload, recovers conflict UI without overwriting remote, and clears on Use latest / Save my version.
  const p3 = await save('Original note C1');
  const p4 = await save('Original note C2');
  await card(p4).waitFor();

  input = await openEditNote(p3);
  await input.fill('Local conflict C1');
  assert.ok((await page.request.patch('/api/v1/items/' + p3.id, { data: { body: 'Remote winner C1' } })).ok());
  await drawer.getByRole('button', { name: 'Use latest', exact: true }).waitFor();
  await drawer.getByRole('button', { name: 'Save my version', exact: true }).waitFor();
  await expectBeforeUnload('accept');

  input = await openEditNote(p3);
  assert.equal(await input.inputValue(), 'Local conflict C1');
  await drawer.getByText('Remote winner C1', { exact: true }).waitFor();
  await drawer.getByRole('button', { name: 'Use latest', exact: true }).waitFor();
  // Blurring without choosing must NOT overwrite remote.
  await page.locator('main textarea').click();
  const afterBlur = await (await page.request.get('/api/v1/items/' + p3.id)).json();
  assert.equal(afterBlur.body, 'Remote winner C1');
  await drawer.getByRole('button', { name: 'Use latest', exact: true }).click();
  assert.equal(await input.inputValue(), 'Remote winner C1');
  await expectCleanReload();

  input = await openEditNote(p4);
  await input.fill('Local winner C2');
  assert.ok((await page.request.patch('/api/v1/items/' + p4.id, { data: { body: 'Remote other C2' } })).ok());
  await drawer.getByRole('button', { name: 'Save my version', exact: true }).waitFor();
  await expectBeforeUnload('accept');

  input = await openEditNote(p4);
  assert.equal(await input.inputValue(), 'Local winner C2');
  const forcePatch = page.waitForResponse(r => r.url().endsWith('/items/' + p4.id) && r.request().method() === 'PATCH');
  await drawer.getByRole('button', { name: 'Save my version', exact: true }).click();
  assert.ok((await forcePatch).ok());
  await card(p4).getByText('Local winner C2').waitFor();
  await expectCleanReload();

  // (d) In-flight Saving… PATCH warns on reload (open and closed) and recovers safely when interrupted.
  const p5 = await save('Original note D');
  await card(p5).waitFor();
  const holdPattern = '**/api/v1/items/' + p5.id;
  const heldReq = Promise.withResolvers();
  await page.route(holdPattern, route => {
    if (route.request().method() !== 'PATCH') return route.continue();
    heldReq.resolve(route);
  });
  input = await openEditNote(p5);
  await input.fill('In flight draft D');
  await input.press('Control+Enter');
  await heldReq.promise;
  await drawer.getByText('Saving…', { exact: true }).waitFor();
  await expectBeforeUnload('dismiss');
  await drawer.getByRole('button', { name: 'Close inspector' }).click();
  await drawer.waitFor({ state: 'detached' });
  await expectBeforeUnload('accept');
  await page.unroute(holdPattern);

  input = await openEditNote(p5);
  assert.equal(await input.inputValue(), 'In flight draft D');
  const finishPatch = page.waitForResponse(r => r.url().endsWith('/items/' + p5.id) && r.request().method() === 'PATCH');
  await drawer.getByRole('button', { name: 'Retry save', exact: true }).click();
  assert.ok((await finishPatch).ok());
  await card(p5).getByText('In flight draft D').waitFor();
  await expectCleanReload();
});
