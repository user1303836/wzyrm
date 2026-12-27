// Run with Playwright on NODE_PATH, CHROMIUM_PATH, and WZYRM_TEST_DAEMON pointing at a freshly built wzyrmd.
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { after, before, test } from 'node:test';
import { startHub } from './hub.mjs';

const { chromium, request } = createRequire(import.meta.url)('playwright');
const modKey = process.platform === 'darwin' ? 'Meta' : 'Control';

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
const goChannel = async (page, ch) => {
  const slug = typeof ch === 'string' ? ch : ch.slug;
  await railRow(page, slug).click();
  await page.waitForURL(`**/#channel/${slug}`);
  await destination(page, `#${typeof ch === 'string' ? ch : ch.name}`).waitFor();
};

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

async function beforeUnloadAllowed(page) {
  return page.evaluate(() => window.dispatchEvent(new Event('beforeunload', { cancelable: true })));
}

async function outboxCount(page) {
  return page.evaluate(async () => {
    const db = await new Promise((resolve, reject) => {
      const req = indexedDB.open('wzyrm_cache_v1');
      req.onsuccess = () => resolve(req.result);
      req.onerror = () => reject(req.error);
    });
    try {
      const rows = await new Promise((resolve, reject) => {
        const req = db.transaction('outbox').objectStore('outbox').getAll();
        req.onsuccess = () => resolve(req.result);
        req.onerror = () => reject(req.error);
      });
      return rows.length;
    } finally {
      db.close();
    }
  });
}

async function storedDrafts(page) {
  return new Map(await page.evaluate(() =>
    JSON.parse(localStorage.getItem('wzyrm_drafts_v1:' + localStorage.wzyrm_library_id) ?? '[]')));
}

test('Issue #17 Repro A: retrying a failed text save after typing more text leaves no stale transfer or Retry toast', async t => {
  const ch = await createChan('Retry Single');
  const page = await openPage(t);
  await goChannel(page, ch);

  const endpoint = new RegExp(`/api/v1/channels/(${ch.id}|${ch.slug})/items$`);
  const holdAlpha = Promise.withResolvers();
  let intercepted = 0;
  await page.route(endpoint, async route => {
    if (route.request().method() === 'POST' && intercepted === 0) {
      intercepted++;
      holdAlpha.resolve(route);
      return;
    }
    await route.continue();
  });

  await input(page).fill('Alpha');
  await input(page).press('Enter');
  const alphaRoute = await holdAlpha.promise;

  // Type Bravo while Alpha is still in-flight.
  await input(page).fill('Bravo');
  await alphaRoute.fulfill({ status: 503, json: { error: 'storage_offline' } });

  const toast = page.locator('[data-wzyrm-part="action-toast"]');
  const transfers = page.locator('[data-outbox-trigger]');
  await toast.getByRole('button', { name: 'Retry' }).waitFor();
  await transfers.getByText('1 needs attention').waitFor();
  assert.equal(await input(page).inputValue(), 'Alpha\nBravo');

  // Submit combined draft from composer -> saves once, retires stale transfer & Retry toast.
  const saved = page.waitForResponse(r => endpoint.test(r.url()) && r.request().method() === 'POST');
  await input(page).press('Enter');
  assert.equal((await saved).status(), 201);

  await transfers.waitFor({ state: 'detached' });
  assert.equal(await toast.getByRole('button', { name: 'Retry' }).count(), 0);
  assert.equal(await input(page).inputValue(), '');
  assert.equal(await outboxCount(page), 0);

  const items = await listItems(ch.slug);
  assert.equal(items.length, 1);
  assert.equal(items[0].body, 'Alpha\nBravo');
});

test('Issue #17 Repro B: double concurrent text 503 rejections retire BOTH transfers on composer submit', async t => {
  const ch = await createChan('Retry Double');
  const page = await openPage(t);
  await goChannel(page, ch);

  const endpoint = new RegExp(`/api/v1/channels/(${ch.id}|${ch.slug})/items$`);
  const heldRoutes = [];
  const gotFirst = Promise.withResolvers();
  const gotSecond = Promise.withResolvers();
  await page.route(endpoint, async route => {
    if (route.request().method() === 'POST' && heldRoutes.length < 2) {
      heldRoutes.push(route);
      if (heldRoutes.length === 1) gotFirst.resolve(route);
      if (heldRoutes.length === 2) gotSecond.resolve(route);
      return;
    }
    await route.continue();
  });

  await input(page).fill('Alpha');
  await input(page).press('Enter');
  const routeAlpha = await gotFirst.promise;

  await input(page).fill('Bravo');
  await input(page).press('Enter');
  const routeBravo = await gotSecond.promise;

  // Reject Bravo first, then Alpha.
  await routeBravo.fulfill({ status: 503, json: { error: 'busy' } });
  const transfers = page.locator('[data-outbox-trigger]');
  await transfers.getByText('1 needs attention').waitFor();
  await routeAlpha.fulfill({ status: 503, json: { error: 'busy' } });
  await transfers.getByText('2 need attention').waitFor();

  const toast = page.locator('[data-wzyrm-part="action-toast"]');
  await toast.getByRole('button', { name: 'Retry' }).waitFor();
  assert.equal(await input(page).inputValue(), 'Alpha\nBravo');

  // Submit recovered composer draft -> hub saves 1 post, BOTH failed transfers & Retry toast retire cleanly.
  const saved = page.waitForResponse(r => endpoint.test(r.url()) && r.request().method() === 'POST');
  await input(page).press('Enter');
  assert.equal((await saved).status(), 201);

  await transfers.waitFor({ state: 'detached' });
  assert.equal(await toast.getByRole('button', { name: 'Retry' }).count(), 0);
  assert.equal(await input(page).inputValue(), '');
  assert.equal(await outboxCount(page), 0);

  const items = await listItems(ch.slug);
  assert.equal(items.length, 1);
  assert.equal(items[0].body, 'Alpha\nBravo');
});

test('Issue #18: active & inactive staged files warn on beforeunload, surface missing-attachment notice after reload, and clear on dismiss/remove/attach/send', async t => {
  const ch = await createChan('Invoices');
  const other = await createChan('Side Notes');
  const page = await openPage(t);
  await goChannel(page, ch);

  // Initially beforeunload is not blocked.
  assert.equal(await beforeUnloadAllowed(page), true);

  await input(page).fill('Invoice attached');
  await composer(page).locator('input[type="file"]').setInputFiles([
    { name: 'invoice.txt', mimeType: 'text/plain', buffer: Buffer.from('invoice-body') },
    { name: 'terms.txt', mimeType: 'text/plain', buffer: Buffer.from('terms-body') }
  ]);
  await composer(page).getByRole('button', { name: 'Remove terms.txt' }).waitFor();

  // Active channel with staged files triggers beforeunload warning.
  assert.equal(await beforeUnloadAllowed(page), false);

  // Switch to another channel -> inactive staged files STILL trigger beforeunload warning!
  await goChannel(page, other);
  assert.equal(await beforeUnloadAllowed(page), false);

  // Force reload while on the other channel.
  await page.reload();
  await destination(page, `#${other.name}`).waitFor();
  assert.equal(await composer(page).locator('[data-missing-attachments]').count(), 0);

  // Return to Invoices -> caption restored with calm missing-attachment notice and Dismiss action.
  await goChannel(page, ch);
  assert.equal(await input(page).inputValue(), 'Invoice attached');
  assert.equal(await composer(page).locator('[data-staged-file]').count(), 0);
  const notice = composer(page).locator('[data-missing-attachments]');
  await notice.waitFor();
  await notice.getByText('Attachments need reattaching: invoice.txt, terms.txt', { exact: true }).waitFor();

  // Dismiss clears notice and persists dismissal across reload.
  await notice.getByRole('button', { name: 'Dismiss', exact: true }).click();
  await notice.waitFor({ state: 'detached' });
  await page.reload();
  await destination(page, `#${ch.name}`).waitFor();
  assert.equal(await input(page).inputValue(), 'Invoice attached');
  assert.equal(await notice.count(), 0);

  // Removing the last staged file clears beforeunload warning immediately.
  await composer(page).locator('input[type="file"]').setInputFiles({
    name: 'invoice.txt', mimeType: 'text/plain', buffer: Buffer.from('invoice-body')
  });
  await composer(page).getByRole('button', { name: 'Remove invoice.txt' }).waitFor();
  assert.equal(await beforeUnloadAllowed(page), false);
  await composer(page).getByRole('button', { name: 'Remove invoice.txt' }).click();
  assert.equal(await beforeUnloadAllowed(page), true);

  // Reload with staged file -> reattaching clears notice -> sending clears beforeunload and notice.
  await composer(page).locator('input[type="file"]').setInputFiles({
    name: 'invoice.txt', mimeType: 'text/plain', buffer: Buffer.from('invoice-body')
  });
  await composer(page).getByRole('button', { name: 'Remove invoice.txt' }).waitFor();
  await page.waitForTimeout(260);
  await page.reload();
  await destination(page, `#${ch.name}`).waitFor();
  await notice.getByText('Attachment needs reattaching: invoice.txt', { exact: true }).waitFor();

  await composer(page).locator('input[type="file"]').setInputFiles({
    name: 'invoice.txt', mimeType: 'text/plain', buffer: Buffer.from('invoice-body')
  });
  await notice.waitFor({ state: 'detached' });
  assert.equal(await beforeUnloadAllowed(page), false);

  const saved = page.waitForResponse(r => r.request().method() === 'POST' && /\/channels\/[^/]+\/items$/.test(r.url()));
  await input(page).press('Enter');
  assert.equal((await saved).status(), 201);
  assert.equal(await beforeUnloadAllowed(page), true);
  await page.reload();
  await destination(page, `#${ch.name}`).waitFor();
  assert.equal(await notice.count(), 0);
  const items = await listItems(ch.slug);
  assert.equal(items.length, 1);
  assert.equal(items[0].body, 'Invoice attached');
  assert.deepEqual(items[0].attachments.map(a => a.filename), ['invoice.txt']);
});

test('Issue #20: merging channels respects exact 65,536 boundary, warns in modal, preserves full over-limit text in memory, and handles reload cleanly', async t => {
  const fitA = await createChan('Fit A');
  const fitB = await createChan('Fit B');
  const edgeA = await createChan('Edge A');
  const edgeB = await createChan('Edge B');
  const bigA = await createChan('Big A');
  const bigB = await createChan('Big B');

  const page = await openPage(t);

  async function openMergeModal(ch1, ch2) {
    await railRow(page, ch1.slug).click({ modifiers: [modKey] });
    await railRow(page, ch2.slug).click({ modifiers: [modKey] });
    await railRow(page, ch1.slug).click({ button: 'right' });
    await page.getByRole('menuitem', { name: 'Merge 2 channels…' }).click();
    const modal = page.locator('[data-merge-channels-modal="true"]');
    await modal.waitFor();
    return modal;
  }

  // 1. Exact fit boundary: 32,767 + 2 + 32,767 = 65,536 (no warning, full survival across reload).
  const fitBodyA = 'a'.repeat(32763) + 'EndA';
  const fitBodyB = 'b'.repeat(32763) + 'EndB';
  await goChannel(page, fitA);
  await input(page).fill(fitBodyA);
  await goChannel(page, fitB);
  await input(page).fill(fitBodyB);
  await page.waitForTimeout(260);

  const fitModal = await openMergeModal(fitA, fitB);
  assert.equal(await fitModal.locator('[data-merge-draft-warning]').count(), 0);
  await fitModal.getByLabel('Merged channel name').fill('Fit Merged');
  await page.waitForFunction(() => {
    const btn = document.querySelector('[data-merge-channels-modal="true"] button[type="submit"]');
    return btn && !btn.hasAttribute('disabled');
  });
  await fitModal.getByRole('button', { name: 'Review merge' }).click();
  assert.equal(await fitModal.locator('[data-merge-draft-warning]').count(), 0);
  await fitModal.locator('[data-confirm-merge-channels="true"]').click();
  await fitModal.waitFor({ state: 'detached' });
  await page.waitForURL('**/#channel/fit-merged');

  const fitVal = await input(page).inputValue();
  assert.equal(fitVal.length, 65536);
  assert.ok(fitVal.includes('EndA'));
  assert.ok(fitVal.endsWith('EndB'));
  assert.equal(await composer(page).locator('[data-draft-warning]').count(), 0);
  assert.equal(await beforeUnloadAllowed(page), true);
  await page.reload();
  await destination(page, '#Fit Merged').waitFor();
  assert.equal((await input(page).inputValue()).length, 65536);
  assert.ok((await input(page).inputValue()).endsWith('EndB'));
  // Clear fit-merged draft so library budget stays clean for next cases.
  await input(page).fill('');
  await page.waitForTimeout(260);

  // 2. Immediately above boundary: 32,768 + 2 + 32,768 = 65,538 -> modal warning + full text in composer + limit warning.
  const edgeBodyA = 'c'.repeat(32764) + 'EndA';
  const edgeBodyB = 'd'.repeat(32764) + 'EndB';
  await goChannel(page, edgeA);
  await input(page).fill(edgeBodyA);
  await goChannel(page, edgeB);
  await input(page).fill(edgeBodyB);
  await page.waitForTimeout(260);

  const edgeModal = await openMergeModal(edgeA, edgeB);
  await edgeModal.locator('[data-merge-draft-warning]').getByText(/65,538/).waitFor();
  await edgeModal.getByRole('button', { name: 'Copy combined draft' }).waitFor();
  await edgeModal.getByLabel('Merged channel name').fill('Edge Merged');
  await page.waitForFunction(() => {
    const btn = document.querySelector('[data-merge-channels-modal="true"] button[type="submit"]');
    return btn && !btn.hasAttribute('disabled');
  });
  await edgeModal.getByRole('button', { name: 'Review merge' }).click();
  await edgeModal.locator('[data-merge-draft-warning]').getByText(/65,538/).waitFor();
  await edgeModal.locator('[data-confirm-merge-channels="true"]').click();
  await edgeModal.waitFor({ state: 'detached' });
  await page.waitForURL('**/#channel/edge-merged');

  const edgeVal = await input(page).inputValue();
  assert.equal(edgeVal.length, 65538);
  assert.ok(edgeVal.includes('EndA'));
  assert.ok(edgeVal.endsWith('EndB'));
  await composer(page).locator('[data-draft-warning="limit"]').waitFor();
  assert.equal(await beforeUnloadAllowed(page), false);
  await input(page).fill('');
  await page.waitForTimeout(260);

  // 3. Large persisted-only drafts: 40,000 + 40,000 = 80,002 (reload before merge so drafts start persisted-only).
  const bigBodyA = 'x'.repeat(39996) + 'EndA';
  const bigBodyB = 'y'.repeat(39996) + 'EndB';
  await goChannel(page, bigA);
  await input(page).fill(bigBodyA);
  await goChannel(page, bigB);
  await input(page).fill(bigBodyB);
  await page.waitForTimeout(260);
  await goChannel(page, 'general');
  await page.reload();
  await destination(page, '#general').waitFor();

  const bigModal = await openMergeModal(bigA, bigB);
  await bigModal.locator('[data-merge-draft-warning]').getByText(/80,002/).waitFor();
  await bigModal.getByLabel('Merged channel name').fill('Big Merged');
  await page.waitForFunction(() => {
    const btn = document.querySelector('[data-merge-channels-modal="true"] button[type="submit"]');
    return btn && !btn.hasAttribute('disabled');
  });
  await bigModal.getByRole('button', { name: 'Review merge' }).click();
  await bigModal.locator('[data-merge-draft-warning]').getByText(/80,002/).waitFor();
  await bigModal.locator('[data-confirm-merge-channels="true"]').click();
  await bigModal.waitFor({ state: 'detached' });
  await page.waitForURL('**/#channel/big-merged');

  const bigVal = await input(page).inputValue();
  assert.equal(bigVal.length, 80002);
  assert.ok(bigVal.includes('EndA'));
  assert.ok(bigVal.endsWith('EndB'));
  await composer(page).locator('[data-draft-warning="limit"]').waitFor();
  assert.equal(await beforeUnloadAllowed(page), false);

  // Forced reload recovers the persisted 65,536-char prefix cleanly.
  await page.reload();
  await destination(page, '#Big Merged').waitFor();
  const afterReload = await input(page).inputValue();
  assert.equal(afterReload.length, 65536);
  assert.ok(afterReload.includes('EndA'));
});

test('Issue #21: single-tab 5x 53k draft eviction clears false conflict and persists replacement edits across reload', async t => {
  const chans = [];
  for (const label of ['Evict A', 'Evict B', 'Evict C', 'Evict D', 'Evict E']) {
    chans.push(await createChan(label));
  }
  const page = await openPage(t);

  for (let i = 0; i < chans.length; i++) {
    const ch = chans[i];
    await goChannel(page, ch);
    await input(page).fill(String.fromCharCode(65 + i).repeat(53000));
    await page.waitForTimeout(260);
  }

  // Confirm channel A was evicted from localStorage while remaining live in memory.
  const beforeClear = await storedDrafts(page);
  assert.equal(beforeClear.has(`channel:${chans[0].id}`), false);
  assert.equal(beforeClear.has(`channel:${chans[4].id}`), true);

  // Clear E (freeing budget).
  await input(page).fill('');
  await page.waitForTimeout(260);

  // Return to A -> must show accurate local-only eviction warning (NOT false other-window conflict).
  await goChannel(page, chans[0]);
  assert.equal(await composer(page).locator('[data-draft-warning="conflict"]').count(), 0);
  assert.equal(await composer(page).getByText(/Another window saved a different draft/).count(), 0);
  await composer(page).locator('[data-draft-warning="evicted"]').waitFor();

  // Replace A with a short note -> warning disappears, zero false conflict, persists across reload!
  await input(page).fill('New note A for replacement');
  await page.waitForTimeout(260);
  assert.equal(await composer(page).locator('[data-draft-warning]').count(), 0);
  assert.equal(await beforeUnloadAllowed(page), true);

  await page.reload();
  await destination(page, `#${chans[0].name}`).waitFor();
  assert.equal(await input(page).inputValue(), 'New note A for replacement');
  assert.equal(await composer(page).locator('[data-draft-warning]').count(), 0);
});
