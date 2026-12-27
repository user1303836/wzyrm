// Run with Playwright (or playwright-core) on NODE_PATH, CHROMIUM_PATH, and WZYRM_TEST_DAEMON pointing at a built wzyrmd.
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { after, before, test } from 'node:test';
import { closeContext, startHub } from './hub.mjs';
import { shelfEntry } from '../../src/lib/shelf.ts';

const require = createRequire(import.meta.url);
function loadPlaywright() {
  const paths = process.env.NODE_PATH ? process.env.NODE_PATH.split(':').filter(Boolean) : [];
  for (const name of ['playwright', 'playwright-core']) {
    try { return require(paths.length ? require.resolve(name, { paths }) : name); } catch {}
    try { return require(name); } catch {}
  }
  throw new Error('playwright or playwright-core must be available on NODE_PATH');
}

const { chromium } = loadPlaywright();
const button = (root, name) => root.getByRole('button', { name, exact: true });
const dock = (page) => page.locator('[data-wzyrm-part="shelf"]');
const tiles = (page) => dock(page).locator('button.tile');

let browser;
const sampleImages = [];

before(async () => {
  browser = await chromium.launch({
    executablePath: process.env.CHROMIUM_PATH || undefined,
    headless: true
  });
  for (let i = 1; i <= 3; i++) {
    const url = new URL('../../../site/public/shared/samples/mj-0' + i + '.jpg', import.meta.url);
    sampleImages.push(new Blob([await readFile(url)], { type: 'image/jpeg' }));
  }
});

after(async () => {
  await browser?.close();
});

async function setup(t, { allowNetworkErrors = false } = {}) {
  const hub = await startHub();
  const context = await browser.newContext({
    baseURL: hub.baseURL,
    serviceWorkers: 'block',
    viewport: { width: 1280, height: 810 }
  });
  await context.addInitScript((origin) => {
    if (location.origin === origin) localStorage.wzyrm_updates_auto = 'false';
  }, hub.baseURL);

  const pageErrors = [];
  const consoleErrors = [];
  context.on('page', (page) => {
    page.setDefaultTimeout(8000);
    page.on('pageerror', (err) => pageErrors.push(err.message));
    page.on('console', (msg) => {
      if (msg.type() !== 'error') return;
      const text = msg.text();
      if (allowNetworkErrors && /503|404|ERR_CONNECTION_RESET|Failed to load resource/i.test(text)) return;
      consoleErrors.push(msg.location().url + ' ' + text);
    });
  });

  t.after(async () => {
    await closeContext(context);
    await hub.close();
    assert.deepEqual(pageErrors, []);
    assert.deepEqual(consoleErrors, []);
  });

  async function apiJSON(method, path, data, expectedStatus) {
    const response = await fetch(hub.baseURL + '/api/v1/' + path, {
      method,
      ...(data instanceof FormData
        ? { body: data }
        : data !== undefined
          ? { body: JSON.stringify(data), headers: { 'Content-Type': 'application/json' } }
          : {})
    });
    if (expectedStatus !== undefined) {
      assert.equal(response.status, expectedStatus, await response.clone().text());
    } else {
      assert.ok(response.ok, `${method} ${path} -> ${response.status} ${await response.clone().text()}`);
    }
    return response.status === 204 ? null : response.json();
  }

  async function ensureChannel(name, extra = {}) {
    const existing = await apiJSON('GET', 'channels', undefined, 200);
    const list = Array.isArray(existing) ? existing : (existing.channels ?? []);
    const lower = name.toLowerCase();
    const found = list.find((ch) => ch.slug === lower || ch.name.toLowerCase() === lower);
    if (found) return found;
    return apiJSON('POST', 'channels', { name, ...extra }, 201);
  }

  async function createChannel(name, extra = {}) {
    return apiJSON('POST', 'channels', { name, ...extra }, 201);
  }

  async function uploadPhotos(count = 2, slug = 'general') {
    const form = new FormData();
    for (let i = 0; i < count; i++) {
      form.append('files', sampleImages[i % sampleImages.length], `Shot ${i + 1}.jpg`);
    }
    const item = await apiJSON('POST', `channels/${slug}/items`, form, 201);
    return item.attachments.map((att) => shelfEntry(item, att));
  }

  async function listChannelItems(channelIdOrSlug) {
    const res = await apiJSON('GET', `channels/${encodeURIComponent(channelIdOrSlug)}/items`, undefined, 200);
    return Array.isArray(res) ? res : (res.items ?? []);
  }

  async function openMain(viewport = { width: 1280, height: 810 }) {
    const page = await context.newPage();
    await page.setViewportSize(viewport);
    await page.goto('/');
    await page.locator('main textarea').waitFor();
    await page.getByTitle('Hub connection & Tailscale setup').filter({ hasText: /Local|Connected|Tailscale/ }).waitFor();
    await page.waitForFunction(() => Boolean(localStorage.wzyrm_library_id));
    return page;
  }

  async function openDetached(viewport = { width: 510, height: 214 }) {
    const page = await context.newPage();
    await page.setViewportSize(viewport);
    await page.goto('/?mode=shelf');
    await page.locator('[data-wzyrm-part="shelf-window"]').waitFor();
    await page.waitForFunction(() => Boolean(localStorage.wzyrm_library_id));
    return page;
  }

  async function seedShelf(page, entries) {
    await page.evaluate((rows) => {
      const key = 'wzyrm_shelf:' + localStorage.wzyrm_library_id;
      const old = JSON.parse(localStorage.getItem(key) || '{}');
      localStorage.setItem(key, JSON.stringify({ ...old, entries: rows, collapsed: false, lastClearedShelf: [] }));
      window.dispatchEvent(new StorageEvent('storage', { key }));
    }, entries);
    await tiles(page).first().waitFor();
  }

  return { hub, context, apiJSON, ensureChannel, createChannel, uploadPhotos, listChannelItems, openMain, openDetached, seedShelf };
}

test('#50: failed Shelf Send (HTTP 503) restores exact keyboard focus and Tab order in main workspace and detached Shelf', { timeout: 45000 }, async (t) => {
  const { hub, ensureChannel, createChannel, uploadPhotos, listChannelItems, openMain, openDetached, seedShelf } = await setup(t, {
    allowNetworkErrors: true
  });
  await ensureChannel('misc');
  const notes = await ensureChannel('notes');
  await createChannel('studio');
  const entries = await uploadPhotos(2);

  // 1) Main workspace (1280x810): quick-send "Send to #notes" via Enter on HTTP 503.
  const main = await openMain({ width: 1280, height: 810 });
  await seedShelf(main, entries);

  let failNextNotesPost = true;
  await main.route(`**/api/v1/channels/${notes.id}/items`, async (route) => {
    if (route.request().method() === 'POST' && failNextNotesPost) {
      failNextNotesPost = false;
      await route.fulfill({
        status: 503,
        contentType: 'application/json',
        body: JSON.stringify({ error: 'Hub temporarily unavailable' })
      });
      return;
    }
    await route.continue();
  });

  await dock(main).getByRole('button', { name: /^Send to/ }).click();
  const dialog = main.getByRole('dialog', { name: 'Save as Reference' });
  await dialog.waitFor();

  const mainLabels = await dialog.locator('.destinations button').evaluateAll((els) =>
    els.map((el) => el.getAttribute('aria-label'))
  );
  const notesIdx = mainLabels.indexOf('Send to #notes');
  assert.ok(notesIdx > 0 && notesIdx < mainLabels.length - 1, `unexpected #notes position in ${JSON.stringify(mainLabels)}`);
  const expectedNextAfterNotes = mainLabels[notesIdx + 1];

  const notesBtn = button(dialog, 'Send to #notes');
  await notesBtn.focus();
  await main.keyboard.press('Enter');
  await dialog.getByRole('alert').filter({ hasText: /temporarily unavailable/i }).waitFor();

  // Focus must return to "Send to #notes" (NOT BODY, NOT first destination), and Tab must advance to the exact next row.
  const activeAfter503 = await main.evaluate(() => ({
    tag: document.activeElement?.tagName,
    label: document.activeElement?.getAttribute('aria-label')
  }));
  assert.deepEqual(activeAfter503, { tag: 'BUTTON', label: 'Send to #notes' });

  await main.keyboard.press('Tab');
  const activeAfterTab = await main.evaluate(() => ({
    tag: document.activeElement?.tagName,
    label: document.activeElement?.getAttribute('aria-label')
  }));
  assert.deepEqual(activeAfterTab, { tag: 'BUTTON', label: expectedNextAfterNotes });
  assert.notEqual(activeAfterTab.label, mainLabels[0]);

  // Shift+Tab back to #notes and press Enter to retry immediately -> succeeds.
  await main.keyboard.press('Shift+Tab');
  const retryResponse = main.waitForResponse(
    (r) => r.url().includes(`/channels/${notes.id}/items`) && r.request().method() === 'POST' && r.status() === 201
  );
  await main.keyboard.press('Enter');
  await retryResponse;
  await dialog.waitFor({ state: 'detached' });

  // 2) Main workspace (1280x810): Save as Reference via Save button AND via Enter in Optional note on HTTP 503.
  failNextNotesPost = true;
  await dock(main).getByRole('button', { name: /^Send to/ }).click();
  await dialog.waitFor();
  const noteInput = dialog.getByLabel('Optional note');
  const select = dialog.getByLabel('Destination channel');
  const saveBtn = button(dialog, 'Save');
  await noteInput.fill('Preserve this main note');
  await select.selectOption(notes.id);
  await saveBtn.focus();
  await main.keyboard.press('Enter');
  await dialog.getByRole('alert').filter({ hasText: /temporarily unavailable/i }).waitFor();

  assert.equal(await noteInput.inputValue(), 'Preserve this main note');
  assert.equal(await select.inputValue(), notes.id);
  assert.equal(
    await main.evaluate(() => document.activeElement?.textContent?.trim()),
    'Save'
  );
  const saveRetry = main.waitForResponse(
    (r) => r.url().includes(`/channels/${notes.id}/items`) && r.request().method() === 'POST' && r.status() === 201
  );
  await main.keyboard.press('Enter');
  const savedFromBtn = await (await saveRetry).json();
  assert.equal(savedFromBtn.body, 'Preserve this main note');
  await dialog.waitFor({ state: 'detached' });

  // Submit via Enter inside Optional note on 503 -> restores focus to Optional note and retries cleanly on Enter.
  failNextNotesPost = true;
  await dock(main).getByRole('button', { name: /^Send to/ }).click();
  await dialog.waitFor();
  await noteInput.fill('Retry from note input');
  await select.selectOption(notes.id);
  await noteInput.focus();
  await main.keyboard.press('Enter');
  await dialog.getByRole('alert').filter({ hasText: /temporarily unavailable/i }).waitFor();
  assert.equal(await main.evaluate(() => document.activeElement?.id), 'shelf-note');
  const noteRetry = main.waitForResponse(
    (r) => r.url().includes(`/channels/${notes.id}/items`) && r.request().method() === 'POST' && r.status() === 201
  );
  await main.keyboard.press('Enter');
  const savedFromNote = await (await noteRetry).json();
  assert.equal(savedFromNote.body, 'Retry from note input');
  await dialog.waitFor({ state: 'detached' });

  // 3) Detached Shelf (360x186): quick-send "Send to #notes" HTTP 503 restores focus to #notes and Tab moves to #studio.
  const detachedShort = await openDetached({ width: 360, height: 186 });
  let failDetachedShort = true;
  await detachedShort.route(`**/api/v1/channels/${notes.id}/items`, async (route) => {
    if (route.request().method() === 'POST' && failDetachedShort) {
      failDetachedShort = false;
      await route.fulfill({
        status: 503,
        contentType: 'application/json',
        body: JSON.stringify({ error: 'Detached 503' })
      });
      return;
    }
    await route.continue();
  });

  await dock(detachedShort).getByRole('button', { name: /^Send to/ }).click();
  const shortDialog = detachedShort.getByRole('dialog', { name: 'Save as Reference' });
  await shortDialog.waitFor();
  const shortLabels = await shortDialog.locator('.destinations button').evaluateAll((els) =>
    els.map((el) => el.getAttribute('aria-label'))
  );
  const shortNotesIdx = shortLabels.indexOf('Send to #notes');
  assert.ok(shortNotesIdx > 0 && shortNotesIdx < shortLabels.length - 1, `unexpected detached #notes order ${JSON.stringify(shortLabels)}`);
  const expectedShortNext = shortLabels[shortNotesIdx + 1];

  await button(shortDialog, 'Send to #notes').focus();
  await detachedShort.keyboard.press('Enter');
  await shortDialog.getByRole('alert').filter({ hasText: /Detached 503/ }).waitFor();

  assert.deepEqual(
    await detachedShort.evaluate(() => ({
      tag: document.activeElement?.tagName,
      label: document.activeElement?.getAttribute('aria-label')
    })),
    { tag: 'BUTTON', label: 'Send to #notes' }
  );
  await detachedShort.keyboard.press('Tab');
  assert.deepEqual(
    await detachedShort.evaluate(() => ({
      tag: document.activeElement?.tagName,
      label: document.activeElement?.getAttribute('aria-label')
    })),
    { tag: 'BUTTON', label: expectedShortNext }
  );
  await button(shortDialog, 'Close destinations').click();

  // 4) Detached Shelf (510x214): Save as Reference HTTP 503 preserves note, restores Save focus, Tab stays inside modal, Enter retries.
  const detached = await openDetached({ width: 510, height: 214 });
  let failDetachedSave = true;
  await detached.route(`**/api/v1/channels/${notes.id}/items`, async (route) => {
    if (route.request().method() === 'POST' && failDetachedSave) {
      failDetachedSave = false;
      await route.fulfill({
        status: 503,
        contentType: 'application/json',
        body: JSON.stringify({ error: 'Detached save 503' })
      });
      return;
    }
    await route.continue();
  });

  await dock(detached).getByRole('button', { name: /^Send to/ }).click();
  const detachedDialog = detached.getByRole('dialog', { name: 'Save as Reference' });
  await detachedDialog.waitFor();
  await button(detachedDialog, 'Save as Reference').click();
  const detachedNote = detachedDialog.getByLabel('Optional note');
  const detachedSelect = detachedDialog.getByLabel('Destination channel');
  const detachedSave = button(detachedDialog, 'Save');
  await detachedNote.fill('Detached note survives 503');
  await detachedSelect.selectOption(notes.id);
  await detachedSave.click();
  await detachedDialog.getByRole('alert').filter({ hasText: /Detached save 503/ }).waitFor();

  assert.equal(await detachedNote.inputValue(), 'Detached note survives 503');
  assert.equal(await detachedSelect.inputValue(), notes.id);
  assert.equal(
    await detached.evaluate(() => ({
      tag: document.activeElement?.tagName,
      text: document.activeElement?.textContent?.trim(),
      insideDialog: Boolean(document.activeElement?.closest('dialog[open]'))
    })).then((res) => JSON.stringify(res)),
    JSON.stringify({ tag: 'BUTTON', text: 'Save', insideDialog: true })
  );

  await detached.keyboard.press('Tab');
  assert.equal(
    await detached.evaluate(() => ({
      notBody: document.activeElement !== document.body,
      insideDialog: Boolean(document.activeElement?.closest('dialog[open]'))
    })).then((res) => JSON.stringify(res)),
    JSON.stringify({ notBody: true, insideDialog: true })
  );

  // Shift+Tab wraps right back to Save; Enter retries cleanly.
  await detached.keyboard.press('Shift+Tab');
  const detachedRetry = detached.waitForResponse(
    (r) => r.url().includes(`/channels/${notes.id}/items`) && r.request().method() === 'POST' && r.status() === 201
  );
  await detached.keyboard.press('Enter');
  const detachedItem = await (await detachedRetry).json();
  assert.equal(detachedItem.body, 'Detached note survives 503');
  await detachedDialog.waitFor({ state: 'detached' });

  const notesItems = await listChannelItems(notes.id);
  assert.equal(notesItems.length, 4);

  // 5) Fallback when the targeted destination disappears mid-request -> focus returns to search input (never BODY).
  const transient = await createChannel('vanishing');
  await main.route(`**/api/v1/channels/${transient.id}/items`, async (route) => {
    if (route.request().method() === 'POST') {
      await fetch(`${hub.baseURL}/api/v1/channels/${transient.id}`, { method: 'DELETE' });
      await route.fulfill({
        status: 404,
        contentType: 'application/json',
        body: JSON.stringify({ error: 'not found' })
      });
      return;
    }
    await route.continue();
  });
  await dock(main).getByRole('button', { name: /^Send to/ }).click();
  await dialog.waitFor();
  await button(dialog, 'Send to #vanishing').focus();
  await main.keyboard.press('Enter');
  await dialog.getByRole('alert').waitFor();
  assert.equal(
    await main.evaluate(() => ({
      tag: document.activeElement?.tagName,
      label: document.activeElement?.getAttribute('aria-label'),
      insideDialog: Boolean(document.activeElement?.closest('dialog[open]'))
    })).then((r) => JSON.stringify(r)),
    JSON.stringify({ tag: 'INPUT', label: 'Find a channel or thread', insideDialog: true })
  );
  await button(dialog, 'Close destinations').click();
});

test('#51: deleted channel never falls back to #general, rename stays selected, and channel merge follows target in main and detached Shelf', { timeout: 45000 }, async (t) => {
  const { apiJSON, ensureChannel, createChannel, uploadPhotos, listChannelItems, openMain, openDetached, seedShelf } = await setup(t);
  const notes = await ensureChannel('notes');
  const winter = await createChannel('Winter survey');
  const entries = await uploadPhotos(2);
  const initialGeneralCount = (await listChannelItems('general')).length;

  // 1) Main workspace (1280x810): select 2 Shelf files, open Save as Reference, choose #Winter survey, type note, delete channel via API.
  const main = await openMain({ width: 1280, height: 810 });
  await seedShelf(main, entries);
  await button(dock(main), 'Browse shelf').click();
  const checks = dock(main).getByRole('checkbox');
  await tiles(main).first().hover();
  await checks.nth(0).click();
  await checks.nth(1).click();
  await button(dock(main), 'Drag selected').waitFor();

  await dock(main).getByRole('button', { name: /^Send to/ }).click();
  const dialog = main.getByRole('dialog', { name: 'Save as Reference' });
  await dialog.waitFor();
  const select = dialog.getByLabel('Destination channel');
  const noteInput = dialog.getByLabel('Optional note');
  const saveBtn = button(dialog, 'Save');

  await select.selectOption(winter.id);
  await noteInput.fill('This belongs to the winter survey');

  const postRequests = [];
  main.on('request', (req) => {
    if (req.method() === 'POST' && /\/api\/v1\/channels\/[^/]+\/items$/.test(req.url())) {
      postRequests.push(req.url());
    }
  });

  // Delete "Winter survey" from another client while the form stays open.
  await apiJSON('DELETE', `channels/${winter.id}`);

  // Must NOT silently switch to #general; must show deleted alert and disable Save + Enter.
  await dialog.getByRole('alert').filter({ hasText: /#Winter survey was deleted/ }).waitFor();
  assert.equal(await select.inputValue(), '');
  assert.equal(await saveBtn.isDisabled(), true);
  assert.equal(await noteInput.inputValue(), 'This belongs to the winter survey');

  await noteInput.focus();
  await main.keyboard.press('Enter');
  await main.waitForTimeout(200);
  assert.equal(postRequests.length, 0, 'Enter in note field must not post when destination was deleted');
  assert.equal((await listChannelItems('general')).length, initialGeneralCount, '0 posts created in #general');
  assert.equal(await noteInput.inputValue(), 'This belongs to the winter survey');
  assert.equal(await dock(main).getByRole('checkbox', { checked: true }).count(), 2);

  // Explicitly choosing #notes clears the alert, re-enables Save, and posts both refs to #notes.
  await select.selectOption(notes.id);
  assert.equal(await dialog.getByRole('alert').count(), 0);
  assert.equal(await saveBtn.isDisabled(), false);
  const postedToNotes = main.waitForResponse(
    (r) => r.url().includes(`/channels/${notes.id}/items`) && r.request().method() === 'POST' && r.status() === 201
  );
  await noteInput.focus();
  await main.keyboard.press('Enter');
  const saved = await (await postedToNotes).json();
  assert.equal(saved.channel_id, notes.id);
  assert.equal(saved.body, 'This belongs to the winter survey');
  assert.equal(saved.metadata.shelf_entries.length, 2);
  await dialog.waitFor({ state: 'detached' });
  assert.equal((await listChannelItems('general')).length, initialGeneralCount);

  // 2) Rename of the same channel keeps selection and allows Enter to succeed.
  const autumn = await createChannel('Autumn survey');
  await dock(main).getByRole('button', { name: /^Send to/ }).click();
  await dialog.waitFor();
  await select.selectOption(autumn.id);
  await noteInput.fill('Follows rename cleanly');

  await apiJSON('PATCH', `channels/${autumn.id}`, { name: 'Autumn archive' }, 200);
  await main.waitForFunction(
    (id) => {
      const opt = document.querySelector(`dialog[open] select option[value="${id}"]`);
      return opt?.textContent?.includes('Autumn archive');
    },
    autumn.id
  );
  assert.equal(await select.inputValue(), autumn.id);
  assert.equal(await dialog.getByRole('alert').count(), 0);
  assert.equal(await saveBtn.isDisabled(), false);

  const renamedPost = main.waitForResponse(
    (r) => r.url().includes(`/channels/${autumn.id}/items`) && r.request().method() === 'POST' && r.status() === 201
  );
  await noteInput.focus();
  await main.keyboard.press('Enter');
  const savedRenamed = await (await renamedPost).json();
  assert.equal(savedRenamed.channel_id, autumn.id);
  assert.equal(savedRenamed.body, 'Follows rename cleanly');
  await dialog.waitFor({ state: 'detached' });

  // 3) Channel merge redirect follows the merged target channel cleanly.
  const mergeSrcA = await createChannel('Merge A');
  const mergeSrcB = await createChannel('Merge B');
  await dock(main).getByRole('button', { name: /^Send to/ }).click();
  await dialog.waitFor();
  await select.selectOption(mergeSrcA.id);
  await noteInput.fill('Follows merge redirect');

  const merged = await apiJSON(
    'POST',
    'channels/merge',
    { source_channel_ids: [mergeSrcA.id, mergeSrcB.id], name: 'Merged Survey' },
    200
  );
  const mergedTargetId = merged.target_channel.id;
  await main.waitForFunction(
    (id) => document.querySelector('dialog[open] select')?.value === id,
    mergedTargetId
  );
  assert.equal(await dialog.getByRole('alert').count(), 0);
  assert.equal(await saveBtn.isDisabled(), false);
  assert.equal(await noteInput.inputValue(), 'Follows merge redirect');

  const mergedPost = main.waitForResponse(
    (r) => r.url().includes(`/channels/${mergedTargetId}/items`) && r.request().method() === 'POST' && r.status() === 201
  );
  await noteInput.focus();
  await main.keyboard.press('Enter');
  const savedMerged = await (await mergedPost).json();
  assert.equal(savedMerged.channel_id, mergedTargetId);
  assert.equal(savedMerged.body, 'Follows merge redirect');
  await dialog.waitFor({ state: 'detached' });

  // 4) Detached Shelf (360x186): channel deletion shows deleted alert, blocks Enter, never posts to #general, and recovers on channel pick.
  const detachedWinter = await createChannel('Detached survey');
  const detached = await openDetached({ width: 360, height: 186 });
  await tiles(detached).first().waitFor();
  await dock(detached).getByRole('button', { name: /^Send to/ }).click();
  const dDialog = detached.getByRole('dialog', { name: 'Save as Reference' });
  await dDialog.waitFor();
  await button(dDialog, 'Save as Reference').click();
  const dSelect = dDialog.getByLabel('Destination channel');
  const dNote = dDialog.getByLabel('Optional note');
  const dSave = button(dDialog, 'Save');

  await dSelect.selectOption(detachedWinter.id);
  await dNote.fill('Detached winter draft');

  const detachedPosts = [];
  detached.on('request', (req) => {
    if (req.method() === 'POST' && /\/api\/v1\/channels\/[^/]+\/items$/.test(req.url())) {
      detachedPosts.push(req.url());
    }
  });

  await apiJSON('DELETE', `channels/${detachedWinter.id}`);
  await dDialog.getByRole('alert').filter({ hasText: /#Detached survey was deleted/ }).waitFor();
  assert.equal(await dSelect.inputValue(), '');
  assert.equal(await dSave.isDisabled(), true);

  await dNote.focus();
  await detached.keyboard.press('Enter');
  await detached.waitForTimeout(200);
  assert.equal(detachedPosts.length, 0);
  assert.equal((await listChannelItems('general')).length, initialGeneralCount);
  assert.equal(await dNote.inputValue(), 'Detached winter draft');

  await dSelect.selectOption(notes.id);
  assert.equal(await dDialog.getByRole('alert').count(), 0);
  assert.equal(await dSave.isDisabled(), false);
  const detachedPosted = detached.waitForResponse(
    (r) => r.url().includes(`/channels/${notes.id}/items`) && r.request().method() === 'POST' && r.status() === 201
  );
  await dNote.focus();
  await detached.keyboard.press('Enter');
  const savedDetached = await (await detachedPosted).json();
  assert.equal(savedDetached.channel_id, notes.id);
  assert.equal(savedDetached.body, 'Detached winter draft');
  await dDialog.waitFor({ state: 'detached' });
  assert.equal((await listChannelItems('general')).length, initialGeneralCount);
});

test('#53: dropped response after hub commit deduplicates across dialog dismiss and reopen without blocking deliberate second sends', { timeout: 45000 }, async (t) => {
  const { ensureChannel, createChannel, uploadPhotos, listChannelItems, openMain, openDetached, seedShelf } = await setup(t, {
    allowNetworkErrors: true
  });
  const notes = await ensureChannel('notes');
  const notesRef = await createChannel('notes-ref');
  const detachedRef = await createChannel('detached-ref');
  const entries = await uploadPhotos(2);

  const main = await openMain({ width: 1280, height: 810 });
  await seedShelf(main, entries);

  // 1) Quick "Send to #notes": commit 201 on hub -> abort('connectionreset') -> Escape dismiss -> reopen -> retry gets HTTP 200 and 1 post.
  const quickLog = [];
  let dropQuickOnce = true;
  await main.route(`**/api/v1/channels/${notes.id}/items`, async (route) => {
    if (route.request().method() !== 'POST') return route.continue();
    const payload = route.request().postDataJSON();
    const response = await route.fetch();
    quickLog.push({ status: response.status(), captureId: payload.capture_id });
    if (dropQuickOnce) {
      dropQuickOnce = false;
      assert.equal(response.status(), 201);
      await route.abort('connectionreset');
      return;
    }
    await route.fulfill({ response });
  });

  const dialog = main.getByRole('dialog', { name: 'Save as Reference' });
  await dock(main).getByRole('button', { name: /^Send to/ }).click();
  await dialog.waitFor();
  await button(dialog, 'Send to #notes').click();

  const quickAlert = dialog.getByRole('alert');
  await quickAlert.waitFor();
  const quickAlertText = await quickAlert.textContent();
  assert.doesNotMatch(quickAlertText || '', /Failed to fetch/i);
  assert.match(quickAlertText || '', /confirm|response lost/i);
  assert.match(quickAlertText || '', /retry/i);

  // Dismiss via Escape, reopen Send, verify plain-English hint, then send to #notes again.
  await main.keyboard.press('Escape');
  await dialog.waitFor({ state: 'detached' });

  await dock(main).getByRole('button', { name: /^Send to/ }).click();
  await dialog.waitFor();
  await dialog.getByRole('status').filter({ hasText: /#notes.*won't duplicate/i }).waitFor();
  await button(dialog, 'Send to #notes').click();
  await dialog.waitFor({ state: 'detached' });

  assert.equal(quickLog.length, 2);
  assert.equal(quickLog[0].captureId, quickLog[1].captureId);
  assert.equal(quickLog[0].status, 201);
  assert.equal(quickLog[1].status, 200);
  assert.equal((await listChannelItems(notes.id)).length, 1);

  // Deliberate second send after confirmed success MUST create a second post (HTTP 201).
  await dock(main).getByRole('button', { name: /^Send to/ }).click();
  await dialog.waitFor();
  assert.equal(await dialog.getByRole('status').count(), 0);
  await button(dialog, 'Send to #notes').click();
  await dialog.waitFor({ state: 'detached' });

  assert.equal(quickLog.length, 3);
  assert.notEqual(quickLog[2].captureId, quickLog[1].captureId);
  assert.equal(quickLog[2].status, 201);
  assert.equal((await listChannelItems(notes.id)).length, 2);

  // 2) Save as Reference with optional note + backdrop click dismiss -> reopen -> re-enter same note -> HTTP 200 and 1 post.
  const refLog = [];
  let dropRefOnce = true;
  await main.route(`**/api/v1/channels/${notesRef.id}/items`, async (route) => {
    if (route.request().method() !== 'POST') return route.continue();
    const payload = route.request().postDataJSON();
    const response = await route.fetch();
    refLog.push({ status: response.status(), captureId: payload.capture_id, body: payload.body });
    if (dropRefOnce) {
      dropRefOnce = false;
      assert.equal(response.status(), 201);
      await route.abort('connectionreset');
      return;
    }
    await route.fulfill({ response });
  });

  await dock(main).getByRole('button', { name: /^Send to/ }).click();
  await dialog.waitFor();
  await dialog.getByLabel('Optional note').fill('Reference batch A');
  await dialog.getByLabel('Destination channel').selectOption(notesRef.id);
  await button(dialog, 'Save').click();

  const refAlert = dialog.getByRole('alert');
  await refAlert.waitFor();
  assert.doesNotMatch((await refAlert.textContent()) || '', /Failed to fetch/i);

  // Dismiss by clicking outside the dialog backdrop.
  await main.mouse.click(20, 20);
  await dialog.waitFor({ state: 'detached' });

  await dock(main).getByRole('button', { name: /^Send to/ }).click();
  await dialog.waitFor();
  await dialog.getByRole('status').filter({ hasText: /#notes-ref.*same note.*won't duplicate/i }).waitFor();
  await dialog.getByLabel('Optional note').fill('Reference batch A');
  await dialog.getByLabel('Destination channel').selectOption(notesRef.id);
  await button(dialog, 'Save').click();
  await dialog.waitFor({ state: 'detached' });

  assert.equal(refLog.length, 2);
  assert.equal(refLog[0].captureId, refLog[1].captureId);
  assert.equal(refLog[0].status, 201);
  assert.equal(refLog[1].status, 200);
  const refItems = await listChannelItems(notesRef.id);
  assert.equal(refItems.length, 1);
  assert.equal(refItems[0].body, 'Reference batch A');

  // Deliberate second Save as Reference after confirmed success creates a second post.
  await dock(main).getByRole('button', { name: /^Send to/ }).click();
  await dialog.waitFor();
  await dialog.getByLabel('Optional note').fill('Reference batch A');
  await dialog.getByLabel('Destination channel').selectOption(notesRef.id);
  await button(dialog, 'Save').click();
  await dialog.waitFor({ state: 'detached' });
  assert.equal(refLog.length, 3);
  assert.equal(refLog[2].status, 201);
  assert.equal((await listChannelItems(notesRef.id)).length, 2);

  // 3) Detached Shelf (510x214): dropped response -> Escape dismiss -> reopen -> retry gets HTTP 200 and 1 post.
  const detached = await openDetached({ width: 510, height: 214 });
  await tiles(detached).first().waitFor();
  const detachedLog = [];
  let dropDetachedOnce = true;
  await detached.route(`**/api/v1/channels/${detachedRef.id}/items`, async (route) => {
    if (route.request().method() !== 'POST') return route.continue();
    const payload = route.request().postDataJSON();
    const response = await route.fetch();
    detachedLog.push({ status: response.status(), captureId: payload.capture_id });
    if (dropDetachedOnce) {
      dropDetachedOnce = false;
      assert.equal(response.status(), 201);
      await route.abort('connectionreset');
      return;
    }
    await route.fulfill({ response });
  });

  const dDialog = detached.getByRole('dialog', { name: 'Save as Reference' });
  await dock(detached).getByRole('button', { name: /^Send to/ }).click();
  await dDialog.waitFor();
  await button(dDialog, 'Save as Reference').click();
  await dDialog.getByLabel('Optional note').fill('Detached batch');
  await dDialog.getByLabel('Destination channel').selectOption(detachedRef.id);
  await button(dDialog, 'Save').click();
  await dDialog.getByRole('alert').filter({ hasText: /response lost/i }).waitFor();

  await detached.keyboard.press('Escape');
  await dDialog.waitFor({ state: 'detached' });

  await dock(detached).getByRole('button', { name: /^Send to/ }).click();
  await dDialog.waitFor();
  await button(dDialog, 'Save as Reference').click();
  await dDialog.getByRole('status').filter({ hasText: /#detached-ref.*won't duplicate/i }).waitFor();
  await dDialog.getByLabel('Optional note').fill('Detached batch');
  await dDialog.getByLabel('Destination channel').selectOption(detachedRef.id);
  await button(dDialog, 'Save').click();
  await dDialog.waitFor({ state: 'detached' });

  assert.equal(detachedLog.length, 2);
  assert.equal(detachedLog[0].captureId, detachedLog[1].captureId);
  assert.equal(detachedLog[0].status, 201);
  assert.equal(detachedLog[1].status, 200);
  assert.equal((await listChannelItems(detachedRef.id)).length, 1);
});
