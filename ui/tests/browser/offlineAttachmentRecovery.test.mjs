// Run with Playwright on NODE_PATH, CHROMIUM_PATH, and WZYRM_TEST_DAEMON pointing at a freshly built wzyrmd.
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { after, before, test } from 'node:test';
import { startHub } from './hub.mjs';

const { chromium, request } = createRequire(import.meta.url)('playwright');

const RAW_ENGINE_JARGON =
  /object\s+store|blob\/file|indexeddb|datacloneerror|invalidstateerror|unknownerror|idbobjectstore|transaction aborted/i;

let hub, browser, api;

before(async () => {
  hub = await startHub();
  api = await request.newContext({ baseURL: hub.baseURL });
  browser = await chromium.launch({ executablePath: process.env.CHROMIUM_PATH });
});

after(async () => {
  await browser?.close();
  await api?.dispose();
  await hub?.close();
});

const composer = page => page.locator('main [data-wzyrm-part="composer"]');
const input = page => composer(page).getByRole('textbox', { name: 'Drop anything' });
const railRow = (page, slug) => page.locator(`[data-wzyrm-part="rail"] [data-channel-drop-slug="${slug}"]`);
const destination = (page, label) => composer(page).getByRole('button', { name: 'Destination ' + label, exact: true });

async function createChan(name) {
  const res = await api.post('/api/v1/channels', { data: { name } });
  assert.equal(res.status(), 201);
  return res.json();
}

async function listItems(slug) {
  const res = await api.get(`/api/v1/channels/${encodeURIComponent(slug)}/items`);
  assert.ok(res.ok());
  return res.json();
}

async function openPage(t) {
  const context = await browser.newContext({
    baseURL: hub.baseURL,
    viewport: { width: 1280, height: 820 },
    serviceWorkers: 'block'
  });
  const page = await context.newPage();
  const errors = [];
  page.on('pageerror', err => errors.push(err.message));
  page.setDefaultTimeout(7000);
  t.after(async () => {
    await context.close();
    assert.deepEqual(errors, []);
  });
  await page.goto('/');
  await page.getByTitle('Hub connection & Tailscale setup').filter({ hasText: /Local|Connected/ }).waitFor();
  await destination(page, '#general').waitFor();
  return page;
}

async function goChannel(page, ch) {
  await railRow(page, ch.slug).click();
  await page.waitForURL(`**/#channel/${ch.slug}`);
  await destination(page, `#${ch.name}`).waitFor();
}

test('Issue #52: WebKit Blob/File IndexedDB failure shows plain-English toast & Transfers guidance and Retry uploads full post once', async t => {
  const ch = await createChan('Offline Attachments');
  const page = await openPage(t);
  await goChannel(page, ch);

  // Simulate WebKit failing to serialize Blob/File data into the outbox object store.
  await page.evaluate(() => {
    const original = IDBObjectStore.prototype.put;
    IDBObjectStore.prototype.put = function (...args) {
      if (this.name === 'outbox') {
        throw new DOMException('Error preparing Blob/File data to be stored in object store', 'UnknownError');
      }
      return original.apply(this, args);
    };
  });

  // Go offline for channel item uploads (simulate disconnected hub).
  const endpoint = new RegExp(`/api/v1/channels/(${ch.id}|${ch.slug})/items$`);
  let offline = true;
  await page.route(endpoint, async route => {
    if (offline && route.request().method() === 'POST') {
      await route.abort('internetdisconnected');
      return;
    }
    await route.continue();
  });
  await page.evaluate(() => window.dispatchEvent(new Event('offline')));

  await input(page).fill('Field capture with two files');
  await composer(page).locator('input[type="file"]').setInputFiles([
    { name: 'sketch.png', mimeType: 'image/png', buffer: Buffer.from('png-bytes-123') },
    { name: 'notes.txt', mimeType: 'text/plain', buffer: Buffer.from('plain-notes-456') }
  ]);
  await composer(page).getByRole('button', { name: 'Remove notes.txt' }).waitFor();

  await input(page).press('Enter');

  // 1. Composer toast shows calm plain-English guidance with zero raw engine jargon.
  const toast = page.locator('[data-wzyrm-part="action-toast"]');
  await toast.waitFor();
  const toastText = await toast.locator('> span').innerText();
  assert.match(toastText, /Local storage couldn't save the attached files offline\./);
  assert.match(toastText, /Keep this window open until saved\./);
  assert.match(toastText, /Reconnect and choose Retry to send\./);
  assert.doesNotMatch(toastText, RAW_ENGINE_JARGON);

  // Draft + both files stay preserved in the composer on failure.
  assert.equal(await input(page).inputValue(), 'Field capture with two files');
  assert.deepEqual(
    await page.locator('[data-staged-file]').evaluateAll(els => els.map(el => el.dataset.stagedFile)),
    ['sketch.png', 'notes.txt']
  );

  const transfersTrigger = page.locator('[data-outbox-trigger]');
  await transfersTrigger.getByText('1 needs attention').waitFor();

  // 2. Dismiss toast and reconnect — Transfers must still explain cleanly how to finish.
  await toast.getByRole('button', { name: 'Dismiss' }).click();
  await toast.waitFor({ state: 'detached' });

  offline = false;
  await page.evaluate(() => window.dispatchEvent(new Event('online')));

  await transfersTrigger.click();
  const popover = page.locator('[data-outbox-popover]');
  await popover.waitFor();
  const popoverText = await popover.innerText();
  assert.match(popoverText, /Field capture with two files/);
  assert.match(popoverText, /sketch\.png, notes\.txt/);
  assert.match(popoverText, /Local storage couldn't save the attached files offline\./);
  assert.match(popoverText, /Keep this window open until saved\./);
  assert.match(popoverText, /Reconnect and choose Retry to send\./);
  assert.doesNotMatch(popoverText, RAW_ENGINE_JARGON);

  // 3. Clicking Retry uploads the single post with caption + all attachments intact.
  const retryBtn = popover.locator('[data-outbox-retry]');
  await retryBtn.waitFor();
  const savedResponse = page.waitForResponse(r => endpoint.test(r.url()) && r.request().method() === 'POST');
  await retryBtn.click();
  const res = await savedResponse;
  assert.equal(res.status(), 201);

  await transfersTrigger.waitFor({ state: 'detached' });
  assert.equal(await input(page).inputValue(), '');
  assert.equal(await page.locator('[data-staged-file]').count(), 0);

  const items = await listItems(ch.slug);
  assert.equal(items.length, 1);
  assert.equal(items[0].body, 'Field capture with two files');
  assert.deepEqual(items[0].attachments.map(a => a.filename), ['sketch.png', 'notes.txt']);

  const firstContent = await api.get(items[0].attachments[0].content_url);
  const secondContent = await api.get(items[0].attachments[1].content_url);
  assert.equal(await firstContent.text(), 'png-bytes-123');
  assert.equal(await secondContent.text(), 'plain-notes-456');
});

test('Issue #52: QuotaExceededError during offline attachment save shows storage-full guidance and Retry saves cleanly', async t => {
  const ch = await createChan('Offline Quota');
  const page = await openPage(t);
  await goChannel(page, ch);

  await page.evaluate(() => {
    const original = IDBObjectStore.prototype.put;
    IDBObjectStore.prototype.put = function (...args) {
      if (this.name === 'outbox') {
        throw new DOMException('The quota has been exceeded.', 'QuotaExceededError');
      }
      return original.apply(this, args);
    };
  });

  const endpoint = new RegExp(`/api/v1/channels/(${ch.id}|${ch.slug})/items$`);
  let offline = true;
  await page.route(endpoint, async route => {
    if (offline && route.request().method() === 'POST') {
      await route.abort('internetdisconnected');
      return;
    }
    await route.continue();
  });

  await input(page).fill('Quota fallback post');
  await composer(page).locator('input[type="file"]').setInputFiles([
    { name: 'clip.txt', mimeType: 'text/plain', buffer: Buffer.from('quota-payload') }
  ]);
  await composer(page).getByRole('button', { name: 'Remove clip.txt' }).waitFor();
  await input(page).press('Enter');

  const toast = page.locator('[data-wzyrm-part="action-toast"]');
  await toast.waitFor();
  const toastText = await toast.locator('> span').innerText();
  assert.match(toastText, /Browser storage is full/);
  assert.match(toastText, /Keep this window open until saved\./);
  assert.match(toastText, /Reconnect and choose Retry to send\./);
  assert.doesNotMatch(toastText, RAW_ENGINE_JARGON);

  await toast.getByRole('button', { name: 'Dismiss' }).click();
  offline = false;

  const transfersTrigger = page.locator('[data-outbox-trigger]');
  await transfersTrigger.click();
  const popover = page.locator('[data-outbox-popover]');
  await popover.waitFor();
  const popoverText = await popover.innerText();
  assert.match(popoverText, /Browser storage is full/);
  assert.match(popoverText, /Keep this window open until saved\./);
  assert.match(popoverText, /Reconnect and choose Retry to send\./);
  assert.doesNotMatch(popoverText, RAW_ENGINE_JARGON);

  const savedResponse = page.waitForResponse(r => endpoint.test(r.url()) && r.request().method() === 'POST');
  await popover.locator('[data-outbox-retry]').click();
  assert.equal((await savedResponse).status(), 201);

  await transfersTrigger.waitFor({ state: 'detached' });
  const items = await listItems(ch.slug);
  assert.equal(items.length, 1);
  assert.equal(items[0].body, 'Quota fallback post');
  assert.deepEqual(items[0].attachments.map(a => a.filename), ['clip.txt']);
});

test('Issue #52: async outbox transaction abort with a single file uses singular plain-English copy and composer Retry deduplicates cleanly', async t => {
  const ch = await createChan('Offline Async Abort');
  const page = await openPage(t);
  await goChannel(page, ch);

  await page.evaluate(() => {
    const original = IDBObjectStore.prototype.put;
    IDBObjectStore.prototype.put = function (...args) {
      const request = original.apply(this, args);
      if (this.name === 'outbox') {
        request.addEventListener('success', () => this.transaction.abort());
      }
      return request;
    };
  });

  const endpoint = new RegExp(`/api/v1/channels/(${ch.id}|${ch.slug})/items$`);
  let offline = true;
  await page.route(endpoint, async route => {
    if (offline && route.request().method() === 'POST') {
      await route.abort('internetdisconnected');
      return;
    }
    await route.continue();
  });

  await input(page).fill('Single attachment note');
  await composer(page).locator('input[type="file"]').setInputFiles([
    { name: 'voice.txt', mimeType: 'text/plain', buffer: Buffer.from('single-file-bytes') }
  ]);
  await composer(page).getByRole('button', { name: 'Remove voice.txt' }).waitFor();
  await input(page).press('Enter');

  const toast = page.locator('[data-wzyrm-part="action-toast"]');
  await toast.waitFor();
  const toastText = await toast.locator('> span').innerText();
  assert.match(toastText, /Local storage couldn't save the attached file offline\./);
  assert.match(toastText, /Keep this window open until saved\./);
  assert.match(toastText, /Reconnect and choose Retry to send\./);
  assert.doesNotMatch(toastText, RAW_ENGINE_JARGON);

  await toast.getByRole('button', { name: 'Dismiss' }).click();
  offline = false;
  await page.evaluate(() => window.dispatchEvent(new Event('online')));

  const transfersTrigger = page.locator('[data-outbox-trigger]');
  await transfersTrigger.click();
  const popover = page.locator('[data-outbox-popover]');
  await popover.waitFor();
  const popoverText = await popover.innerText();
  assert.match(popoverText, /Local storage couldn't save the attached file offline\./);
  assert.match(popoverText, /Keep this window open until saved\./);
  assert.match(popoverText, /Reconnect and choose Retry to send\./);
  assert.doesNotMatch(popoverText, RAW_ENGINE_JARGON);

  // Close Transfers and resubmit the preserved draft from the composer -> uploads once and clears Transfers.
  await page.keyboard.press('Escape');
  await popover.waitFor({ state: 'detached' });
  const savedResponse = page.waitForResponse(r => endpoint.test(r.url()) && r.request().method() === 'POST');
  await input(page).press('Enter');
  assert.equal((await savedResponse).status(), 201);

  await transfersTrigger.waitFor({ state: 'detached' });
  const items = await listItems(ch.slug);
  assert.equal(items.length, 1);
  assert.equal(items[0].body, 'Single attachment note');
  assert.deepEqual(items[0].attachments.map(a => a.filename), ['voice.txt']);
});
