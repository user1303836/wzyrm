import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { after, before, test } from 'node:test';
import { CONNECT_RETRY_DELAYS_MS } from '../../src/lib/retry.ts';
import { startHub } from './hub.mjs';
import { generateSyntheticWav } from './themeFixture.mjs';

const { chromium, request } = createRequire(import.meta.url)('playwright');
const feed = '[data-wzyrm-part="feed"]';
const button = (root, name) => root.getByRole('button', { name, exact: true });
let browser;
before(async () => { browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH }); });
after(() => browser?.close());

async function phone(t, { history = 0, clock = false } = {}) {
  const hub = await startHub();
  const remote = await request.newContext({ baseURL: hub.baseURL, extraHTTPHeaders: { 'X-Device-Name': 'android' } });
  const page = await browser.newPage({
    baseURL: hub.baseURL, viewport: { width: 390, height: 844 }, hasTouch: true, isMobile: true,
    reducedMotion: 'reduce', serviceWorkers: 'block'
  });
  const errors = [];
  let documents = 0;
  page.setDefaultTimeout(6000);
  page.on('pageerror', error => errors.push(error.message));
  page.on('request', r => { if (r.resourceType() === 'document') documents++; });
  t.after(async () => {
    await page.close();
    await remote.dispose();
    await hub.close();
    assert.deepEqual(errors, []);
    assert.equal(documents, 1);
  });
  async function post(data, channel = 'general', file) {
    const response = await remote.post('/api/v1/channels/' + channel + '/items',
      file ? { multipart: { ...data, files: file } } : { data });
    assert.equal(response.status(), 201);
    return response.json();
  }
  for (let i = 1; i <= history; i++) await post({ body: 'Earlier note ' + i });
  if (clock) await page.clock.install();
  await page.addInitScript(() => {
    localStorage.wzyrm_updates_auto = 'false';
    window.sockets = [];
    window.WebSocket = class extends WebSocket {
      constructor(...args) {
        super(...args);
        window.sockets.push(this);
        this.addEventListener('message', event => {
          if (this.stalled) event.stopImmediatePropagation();
        });
      }
    };
  });
  await page.goto('/');
  const draft = page.locator('main textarea');
  await draft.waitFor();
  await page.waitForFunction(() => window.sockets[0]?.readyState === WebSocket.OPEN);
  return { page, remote, post, draft, stream: page.locator(feed) };
}

async function atLatest(page, item) {
  await page.waitForFunction(({ feed, id }) => {
    const el = document.querySelector(feed);
    const last = [...el.querySelectorAll('article[data-item-id]')].at(-1);
    return last?.dataset.itemId === id && el.scrollHeight - el.scrollTop - el.clientHeight <= 2 &&
      last.getBoundingClientRect().bottom <= el.getBoundingClientRect().bottom + 1;
  }, { feed, id: item.id });
}

test('a phone follows live posts, preserves history until tapped, and receives edits, replies and deletes', async t => {
  const { page, remote, post, stream } = await phone(t, { history: 30 });
  await atLatest(page, await post({ body: 'Just saved' }));
  await stream.evaluate(el => el.scrollTop = 120);
  await post({ body: 'Another save' });
  const item = await post({ body: 'Last save' });
  const arrivals = button(page, '2 new items');
  await arrivals.waitFor();
  assert.equal(await stream.evaluate(el => el.scrollTop), 120);
  await arrivals.tap();
  await atLatest(page, item);
  await arrivals.waitFor({ state: 'hidden' });
  await button(page, 'Dismiss arrival').tap();
  const card = stream.locator('article[data-item-id="' + item.id + '"]');
  const path = '/api/v1/items/' + item.id;
  assert.ok((await remote.patch(path, { data: { body: 'Edited remotely' } })).ok());
  await card.getByText('Edited remotely').waitFor();
  const file = { name: 'lyrics.txt', mimeType: 'text/plain', buffer: Buffer.from('notes') };
  assert.ok((await remote.post(path + '/attachments', { multipart: { file } })).ok());
  await card.getByText(file.name, { exact: true }).first().waitFor();
  await button(card, 'More').tap();
  await page.getByRole('menuitem', { name: 'Reply', exact: true }).tap();
  const drawer = page.locator('[data-wzyrm-part="thread-drawer"]');
  await drawer.locator('textarea').fill('Unsent reply');
  const thread = await remote.post('/api/v1/channels/general/threads', { data: { parent_item_id: item.id } });
  const reply = await post({ body: 'Remote reply', thread_id: (await thread.json()).id });
  await drawer.getByText(reply.body).waitFor();
  assert.equal(await drawer.locator('textarea').inputValue(), 'Unsent reply');
  await button(drawer, 'Close thread').tap();
  await card.getByText('1 reply').waitFor();
  assert.ok((await remote.delete(path)).ok());
  await card.waitFor({ state: 'detached' });
});

test('a phone following the top of a newest-first grid sees the new tile first', async t => {
  const { page, post, stream } = await phone(t, { history: 30 });
  await page.locator('[data-wzyrm-part="header"] [data-view-switch]').tap();
  await page.getByRole('menuitemradio', { name: 'Grid' }).tap();
  await stream.locator('[data-sheet-cell]').first().waitFor();
  await stream.evaluate(el => el.scrollTop = 0);
  const tile = await post({ body: 'Most recent note' });
  await page.waitForFunction(({ feed, id }) => {
    const viewport = document.querySelector(feed);
    return viewport.scrollTop === 0 && viewport.querySelector('[data-sheet-cell]')?.dataset.itemId === id;
  }, { feed, id: tile.id });
  assert.equal(await button(page, '1 new item').count(), 0);
});

test('another channel updates its count and each open phone lens without a refresh', async t => {
  const { page, remote, post, stream } = await phone(t);
  await button(page, 'Open channels').tap();
  assert.ok((await remote.post('/api/v1/channels', { data: { name: 'studio' } })).ok());
  const channel = page.locator('[data-channel-drop-slug="studio"]');
  await channel.waitFor();
  const first = await post({ body: 'Elsewhere' }, 'studio');
  await channel.getByText('1', { exact: true }).waitFor();
  await page.locator('[data-lens="everything"] .lens-count').getByText('1').waitFor();
  assert.equal(await stream.getByText(first.body).count(), 0);
  const image = { name: 'map.png', mimeType: 'image/png', buffer: await (await remote.get('/icon-512.png')).body() };
  const audio = { name: 'take.wav', mimeType: 'audio/wav', buffer: generateSyntheticWav() };
  for (const [lens, selector, data, file] of [
    ['everything', 'article', { body: 'New note' }],
    ['media', '[data-sheet-cell]', { body: 'New photo' }, image],
    ['audio', '[data-audio-row]', { body: 'New sound' }, audio],
    ['link', 'article', { body: new URL('/guide', page.url()).href }],
    ['file', '[data-file-row]', { body: 'New file' }, image],
    ['pinned', 'article', { body: 'New pin', pinned: true }]
  ]) {
    await page.locator('[data-lens="' + lens + '"]').tap();
    await page.waitForURL('**/#lens/' + lens);
    await page.locator('[data-wzyrm-part="rail"]').waitFor({ state: 'hidden' });
    const added = await post(data, 'studio', file);
    await page.locator('main ' + selector + '[data-item-id="' + added.id + '"]').waitFor();
    await button(page, 'Open channels').tap();
  }
});

function visibility(page, hidden) {
  return page.evaluate(hidden => {
    Object.defineProperty(document, 'hidden', { configurable: true, value: hidden });
    document.dispatchEvent(new Event('visibilitychange'));
  }, hidden);
}

for (const ms of [5000, 65000]) {
  test('a stalled phone catches up after ' + ms + 'ms hidden without losing a draft or duplicating status polls', async t => {
    const { page, draft, post, stream } = await phone(t, { clock: true });
    await draft.fill('Keep this draft');
    let polls = 0;
    page.on('request', r => { if (r.url().endsWith('/api/v1/status')) polls++; });
    await page.evaluate(() => window.sockets[0].stalled = true);
    await visibility(page, true);
    const first = await post({ body: 'Saved while away' });
    const last = await post({ body: 'Share sheet finished' });
    await page.clock.fastForward(ms);
    assert.equal(await stream.getByText(first.body).count(), 0);
    assert.equal(polls, 0);
    await visibility(page, false);
    if (ms > 30000) await page.evaluate(() => window.dispatchEvent(new Event('online')));
    await stream.getByText(first.body).waitFor();
    await atLatest(page, last);
    assert.equal(await draft.inputValue(), 'Keep this draft');
    assert.equal(await page.evaluate(() => window.sockets.length), 2);
    assert.equal(polls, ms > 30000 ? 1 : 0);
    await atLatest(page, await post({ body: 'Still connected' }));
  });
}

test('online recovery replays missed posts while the composer stays mounted', async t => {
  const { page, post, draft, stream } = await phone(t);
  await draft.fill('Offline draft');
  const original = await draft.elementHandle();
  await page.evaluate(() => window.sockets[0].stalled = true);
  await page.context().setOffline(true);
  const item = await post({ body: 'From the computer' });
  assert.equal(await stream.getByText(item.body).count(), 0);
  await page.context().setOffline(false);
  await atLatest(page, item);
  assert.ok(await original.evaluate(el => el.isConnected));
  assert.equal(await draft.inputValue(), 'Offline draft');
});

test('a post survives a connection loss between its socket event and the item read', async t => {
  const { page, post, draft } = await phone(t);
  await draft.fill('Still editing');
  const attempts = CONNECT_RETRY_DELAYS_MS.length + 1;
  await page.route('**/api/v1/items/*', route => route.abort('internetdisconnected'), { times: attempts });
  let failures = 0;
  const exhausted = page.waitForEvent('requestfailed', request =>
    request.url().includes('/api/v1/items/') && ++failures === attempts);
  const item = await post({ body: 'Caught between networks' });
  assert.ok((await exhausted).url().endsWith('/' + item.id));
  await page.evaluate(() => window.dispatchEvent(new Event('online')));
  await atLatest(page, item);
  assert.equal(await draft.inputValue(), 'Still editing');
});

test('a phone recovers an interrupted thread list and follows live saves in that thread', async t => {
  const { page, remote, post } = await phone(t);
  await button(page, 'Open channels').tap();
  await page.route('**/api/v1/bootstrap', route => route.fulfill({ status: 503 }), { times: 1 });
  const failed = page.waitForResponse('**/api/v1/bootstrap');
  const response = await remote.post('/api/v1/channels/general/threads', { data: { title: 'Sketches' } });
  assert.ok(response.ok());
  const thread = await response.json();
  await (await failed).finished();
  await page.evaluate(() => window.dispatchEvent(new Event('online')));
  const row = page.locator('[data-sidebar-thread="' + thread.id + '"]');
  await row.tap();
  await page.waitForURL('**/#channel/general/thread/' + thread.id);
  await atLatest(page, await post({ body: 'New sketch', thread_id: thread.id }));
  await button(page, 'Open channels').tap();
  await row.waitFor();
  assert.ok((await remote.delete('/api/v1/threads/' + thread.id)).ok());
  await row.waitFor({ state: 'detached' });
  await page.waitForURL('**/#channel/general');
});

test('a sidebar refresh cannot acknowledge an unseen post before the page is restored', { timeout: 15000 }, async t => {
  const { page, post, stream } = await phone(t, { history: 30 });
  const pending = Promise.withResolvers();
  await page.route('**/api/v1/bootstrap', route => pending.resolve(route), { times: 1 });
  const seen = await post({ body: 'Before the interruption' });
  await atLatest(page, seen);
  await stream.evaluate(el => el.scrollTop = 120);
  await page.evaluate(() => window.sockets[0].stalled = true);
  const missed = await post({ body: 'Saved during a sidebar refresh' });
  const response = page.waitForResponse('**/api/v1/bootstrap');
  await (await pending.promise).continue();
  assert.equal((await (await response).json()).latest_seq, missed.seq);
  await button(page, 'Open channels').tap();
  await page.locator('[data-channel-drop-slug="general"]').getByText('32', { exact: true }).waitFor();
  await page.keyboard.press('Escape');
  await page.evaluate(() => window.dispatchEvent(new PageTransitionEvent('pageshow', { persisted: true })));
  await stream.getByText(missed.body).waitFor();
  const since = await page.evaluate(() => new URL(window.sockets[1].url).searchParams.get('since_seq'));
  assert.equal(since, String(seen.seq));
  assert.equal(await stream.evaluate(el => el.scrollTop), 120);
  await button(page, '1 new item').tap();
  await atLatest(page, missed);
});
