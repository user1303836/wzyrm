// Run with Playwright on NODE_PATH, CHROMIUM_PATH, and WZYRM_TEST_DAEMON pointing to a freshly built hub.
import assert from 'node:assert/strict';
import { readFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { after, before, test } from 'node:test';
import { startHub } from './hub.mjs';
import { shelfEntry } from '../../src/lib/shelf.ts';

const req = createRequire(import.meta.url);
let chromium;
try {
  ({ chromium } = req('playwright'));
} catch {
  ({ chromium } = req('playwright-core'));
}

let browser;
const sampleImages = [];

before(async () => {
  browser = await chromium.launch({
    headless: true,
    executablePath: process.env.CHROMIUM_PATH || undefined
  });
  for (let i = 1; i <= 4; i++) {
    const url = new URL(`../../../site/public/shared/samples/mj-0${i}.jpg`, import.meta.url);
    sampleImages.push(new Blob([await readFile(url)], { type: 'image/jpeg' }));
  }
});

after(() => browser?.close());

async function createFixture(t) {
  const hub = await startHub();
  const contexts = [];
  const errors = [];

  async function openContext(path = '/#channel/general') {
    const context = await browser.newContext({
      baseURL: hub.baseURL,
      viewport: { width: 1280, height: 800 },
      serviceWorkers: 'block',
      permissions: ['clipboard-read', 'clipboard-write']
    });
    contexts.push(context);
    await context.addInitScript((origin) => {
      if (location.origin === origin) localStorage.wzyrm_updates_auto = 'false';
    }, hub.baseURL);
    context.on('page', (page) => {
      page.setDefaultTimeout(8000);
      page.on('pageerror', (err) => errors.push(err.message));
      page.on('console', (msg) => {
        if (msg.type() === 'error' && !msg.text().includes('Failed to load resource: the server responded with a status of 404')) {
          errors.push(msg.text());
        }
      });
    });
    const page = await context.newPage();
    await page.goto(path);
    await page.getByTitle('Hub connection & Tailscale setup').filter({ hasText: /Local|Connected|Tailscale/ }).waitFor();
    await page.locator('main textarea').waitFor();
    await page.waitForFunction(() => Boolean(localStorage.wzyrm_library_id));
    return { context, page };
  }

  t.after(async () => {
    for (const ctx of contexts) await ctx.close();
    await hub.close();
    assert.deepEqual(errors, []);
  });

  async function postJSON(path, data) {
    const res = await fetch(`${hub.baseURL}/api/v1/${path}`, {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(data)
    });
    assert.equal(res.status, 201, res.status === 201 ? path : await res.text());
    return res.json();
  }

  async function patchJSON(path, data) {
    const res = await fetch(`${hub.baseURL}/api/v1/${path}`, {
      method: 'PATCH',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify(data)
    });
    assert.equal(res.status, 200, res.status === 200 ? path : await res.text());
    return res.json();
  }

  async function uploadImage(slug, filename, blobIndex) {
    const form = new FormData();
    form.append('files', sampleImages[blobIndex % sampleImages.length], filename);
    const res = await fetch(`${hub.baseURL}/api/v1/channels/${slug}/items`, {
      method: 'POST',
      body: form
    });
    assert.equal(res.status, 201, res.status === 201 ? filename : await res.text());
    return res.json();
  }

  async function seedShelfAndSaveReference(page, entries, targetSlug, optionalNote = '') {
    await page.evaluate((rows) => {
      const key = 'wzyrm_shelf:' + localStorage.wzyrm_library_id;
      const prev = JSON.parse(localStorage.getItem(key) || '{}');
      localStorage.setItem(key, JSON.stringify({ ...prev, entries: rows, collapsed: false, lastClearedShelf: [] }));
      window.dispatchEvent(new StorageEvent('storage', { key }));
    }, entries);
    const shelf = page.locator('[data-wzyrm-part="shelf"]');
    await shelf.locator('button.tile').first().waitFor();
    await shelf.getByRole('button', { name: /^Send to/ }).click();
    const dialog = page.getByRole('dialog', { name: 'Save as Reference' });
    await dialog.waitFor();
    if (optionalNote) {
      await dialog.getByLabel('Optional note').fill(optionalNote);
      const option = await dialog.getByLabel('Destination channel').locator('option').evaluateAll((opts, slug) => {
        const match = opts.find((o) => o.textContent?.includes('#' + slug));
        return match ? match.value : null;
      }, targetSlug);
      assert.ok(option, `Expected destination option for #${targetSlug}`);
      await dialog.getByLabel('Destination channel').selectOption(option);
      const saved = page.waitForResponse((r) => /\/channels\/[^/]+\/items$/.test(r.url()) && r.request().method() === 'POST');
      await dialog.getByRole('button', { name: 'Save', exact: true }).click();
      const post = await (await saved).json();
      await dialog.waitFor({ state: 'detached' });
      return post;
    }
    const saved = page.waitForResponse((r) => /\/channels\/[^/]+\/items$/.test(r.url()) && r.request().method() === 'POST');
    await dialog.getByRole('button', { name: `Send to #${targetSlug}`, exact: true }).click();
    const post = await (await saved).json();
    await dialog.waitFor({ state: 'detached' });
    return post;
  }

  return { hub, openContext, postJSON, patchJSON, uploadImage, seedShelfAndSaveReference };
}

test('#54 Deleting the source of an open reference preview restores focus to the closest surviving reference or card control, never BODY', { timeout: 30000 }, async (t) => {
  const { hub, openContext, postJSON, uploadImage, seedShelfAndSaveReference } = await createFixture(t);

  // 1. Save 4 posts with 1 image each in #general.
  const posts = [];
  for (let i = 0; i < 4; i++) {
    posts.push(await uploadImage('general', `ref-shot-${i + 1}.jpg`, i));
  }

  const { page: win1 } = await openContext('/#channel/general');
  const { page: win2 } = await openContext('/#channel/general');

  // Collect all 4 on Shelf and Save as Reference to #notes without a note.
  const entries = posts.map((post) => shelfEntry(post, post.attachments[0]));
  const refPost = await seedShelfAndSaveReference(win1, entries, 'notes');

  // Navigate Window 1 to #notes and verify all 4 reference buttons exist.
  await win1.locator('[data-wzyrm-part="rail"] [data-channel-drop-slug="notes"]').click();
  const card = win1.locator(`article[data-item-id="${refPost.id}"]`);
  const refButtons = card.locator('[data-wzyrm-part="shelf-collection"] button[data-reference-trigger]');
  await refButtons.nth(3).waitFor();
  assert.equal(await refButtons.count(), 4);

  const lightbox = win1.locator('[data-wzyrm-part="lightbox"]');
  const activeState = () =>
    win1.evaluate((cardId) => {
      const el = document.activeElement;
      const article = document.querySelector(`article[data-item-id="${cardId}"]`);
      return {
        tag: el?.tagName ?? null,
        isBody: el === document.body,
        inCard: Boolean(article && el && article.contains(el)),
        isRefTrigger: Boolean(el?.matches?.('button[data-reference-trigger]')),
        disabled: Boolean(el?.matches?.(':disabled')),
        title: el?.getAttribute?.('title') ?? null,
        ariaLabel: el?.getAttribute?.('aria-label') ?? null,
        text: el?.textContent?.trim() ?? null
      };
    }, refPost.id);

  // Control A: Escape on an intact preview restores focus to the exact original button.
  await refButtons.nth(0).focus();
  await win1.keyboard.press('Enter');
  await lightbox.waitFor();
  assert.equal(await lightbox.getAttribute('aria-label'), 'ref-shot-1.jpg');
  await win1.keyboard.press('Escape');
  await lightbox.waitFor({ state: 'detached' });
  const afterEscapeIntact = await activeState();
  assert.equal(afterEscapeIntact.isBody, false);
  assert.equal(afterEscapeIntact.isRefTrigger, true);
  assert.equal(afterEscapeIntact.title, 'ref-shot-1.jpg');

  // Repro #54 (exact 4 -> 3 case): Open Lightbox on #1 via keyboard, delete #1 from Window 2.
  // Remaining 3 triggers are [ref-shot-2.jpg, ref-shot-3.jpg, ref-shot-4.jpg] -> focus lands on #2 (index 0), NOT BODY.
  await win1.keyboard.press('Enter');
  await lightbox.waitFor();
  assert.equal(await lightbox.getAttribute('aria-label'), 'ref-shot-1.jpg');
  await win2.bringToFront();
  const del1 = await win2.request.delete(`/api/v1/items/${posts[0].id}`);
  assert.ok(del1.ok());

  await lightbox.waitFor({ state: 'detached' });
  await win1.waitForFunction((cardId) =>
    document.querySelectorAll(`article[data-item-id="${cardId}"] button[data-reference-trigger]`).length === 3,
    refPost.id
  );
  // Inspect Window 1 BEFORE bringing to front or clicking anywhere — focus must already be restored.
  const afterDeleteFirst = await activeState();
  assert.equal(afterDeleteFirst.isBody, false, `Focus must not strand on BODY: ${JSON.stringify(afterDeleteFirst)}`);
  assert.equal(afterDeleteFirst.inCard, true);
  assert.equal(afterDeleteFirst.isRefTrigger, true);
  assert.equal(afterDeleteFirst.title, 'ref-shot-2.jpg');
  await win1.bringToFront();

  // Control B (also verifies keyboard continuity): pressing Enter opens Lightbox on #2;
  // deleting a DIFFERENT source (#3) keeps Lightbox open on #2, and Escape restores button #2.
  await win1.keyboard.press('Enter');
  await lightbox.waitFor();
  assert.equal(await lightbox.getAttribute('aria-label'), 'ref-shot-2.jpg');
  const del3Other = await win2.request.delete(`/api/v1/items/${posts[2].id}`);
  assert.ok(del3Other.ok());
  await win1.waitForFunction((cardId) =>
    document.querySelectorAll(`article[data-item-id="${cardId}"] button[data-reference-trigger]`).length === 2,
    refPost.id
  );
  assert.equal(await lightbox.isVisible(), true, 'Deleting a non-active source must keep Lightbox open');
  assert.equal(await lightbox.getAttribute('aria-label'), 'ref-shot-2.jpg');
  await win1.keyboard.press('Escape');
  await lightbox.waitFor({ state: 'detached' });
  const afterEscapeOtherDeleted = await activeState();
  assert.equal(afterEscapeOtherDeleted.isBody, false);
  assert.equal(afterEscapeOtherDeleted.isRefTrigger, true);
  assert.equal(afterEscapeOtherDeleted.title, 'ref-shot-2.jpg');

  // Edge case (last index of remaining 2): Focus ref-shot-4.jpg (index 1), open Lightbox, delete #4 from Window 2.
  // Surviving trigger is [ref-shot-2.jpg] -> focus must clamp to index 0 (ref-shot-2.jpg), NOT BODY.
  await refButtons.nth(1).focus();
  await win1.keyboard.press('Enter');
  await lightbox.waitFor();
  assert.equal(await lightbox.getAttribute('aria-label'), 'ref-shot-4.jpg');
  const del4 = await win2.request.delete(`/api/v1/items/${posts[3].id}`);
  assert.ok(del4.ok());
  await lightbox.waitFor({ state: 'detached' });
  await win1.waitForFunction((cardId) =>
    document.querySelectorAll(`article[data-item-id="${cardId}"] button[data-reference-trigger]`).length === 1,
    refPost.id
  );
  const afterDeleteLastOfTwo = await activeState();
  assert.equal(afterDeleteLastOfTwo.isBody, false, `Focus must clamp to surviving reference: ${JSON.stringify(afterDeleteLastOfTwo)}`);
  assert.equal(afterDeleteLastOfTwo.isRefTrigger, true);
  assert.equal(afterDeleteLastOfTwo.title, 'ref-shot-2.jpg');

  // Final surviving source deleted: open Lightbox on sole surviving ref-shot-2.jpg, delete #2 from Window 2.
  // No reference triggers remain -> focus must land on an enabled accessible interactive control inside the still-present card.
  await win1.keyboard.press('Enter');
  await lightbox.waitFor();
  assert.equal(await lightbox.getAttribute('aria-label'), 'ref-shot-2.jpg');
  const del2 = await win2.request.delete(`/api/v1/items/${posts[1].id}`);
  assert.ok(del2.ok());
  await lightbox.waitFor({ state: 'detached' });
  await card.getByText('Referenced items unavailable', { exact: true }).waitFor();

  const afterDeleteOnly = await activeState();
  assert.equal(afterDeleteOnly.isBody, false, `Deleting final reference must not leave focus on BODY: ${JSON.stringify(afterDeleteOnly)}`);
  assert.equal(afterDeleteOnly.inCard, true, `Focus must stay on still-present post card: ${JSON.stringify(afterDeleteOnly)}`);
  assert.equal(afterDeleteOnly.tag, 'BUTTON', `Expected accessible button control in card: ${JSON.stringify(afterDeleteOnly)}`);
  assert.equal(afterDeleteOnly.disabled, false, `Fallback control must be enabled: ${JSON.stringify(afterDeleteOnly)}`);
  assert.ok(afterDeleteOnly.ariaLabel, `Fallback control must have accessible label: ${JSON.stringify(afterDeleteOnly)}`);
  assert.ok(hub.baseURL);
});

test('#55 Reference-only Copy writes resolvable links/content with honest feedback, disables when unavailable, and copies captions when added', { timeout: 30000 }, async (t) => {
  const { hub, openContext, postJSON, patchJSON, uploadImage, seedShelfAndSaveReference } = await createFixture(t);

  const img1 = await uploadImage('general', 'copy-ref-1.jpg', 0);
  const img2 = await uploadImage('general', 'copy-ref-2.jpg', 1);
  const imgSolo = await uploadImage('general', 'copy-ref-solo.jpg', 2);
  const sourceNote = await postJSON('channels/general/items', { body: 'Referenced composition checklist' });
  const sentinelNote = await postJSON('channels/notes/items', { body: 'Sentinel clipboard text' });

  const { page } = await openContext('/#channel/general');
  const multiRefPost = await seedShelfAndSaveReference(
    page,
    [shelfEntry(img1, img1.attachments[0]), shelfEntry(img2, img2.attachments[0])],
    'notes'
  );
  const soloRefPost = await seedShelfAndSaveReference(
    page,
    [shelfEntry(imgSolo, imgSolo.attachments[0])],
    'notes'
  );
  const noteRefPost = await seedShelfAndSaveReference(
    page,
    [shelfEntry(sourceNote)],
    'notes'
  );

  await page.locator('[data-wzyrm-part="rail"] [data-channel-drop-slug="notes"]').click();
  const sentinelCard = page.locator(`article[data-item-id="${sentinelNote.id}"]`);
  const multiCard = page.locator(`article[data-item-id="${multiRefPost.id}"]`);
  const soloCard = page.locator(`article[data-item-id="${soloRefPost.id}"]`);
  const noteRefCard = page.locator(`article[data-item-id="${noteRefPost.id}"]`);
  await multiCard.waitFor();
  await soloCard.waitFor();
  await noteRefCard.waitFor();

  const copyFeedback = page.locator('[data-wzyrm-part="copy-feedback"]');
  const toast = page.locator('[data-wzyrm-part="action-toast"]');
  const readClipboard = () => page.evaluate(() => navigator.clipboard.readText());

  // 1. Plain text control: copies known sentinel value and shows "Copied".
  await sentinelCard.hover();
  await sentinelCard.getByRole('button', { name: 'Copy content', exact: true }).click();
  await copyFeedback.waitFor();
  assert.equal((await copyFeedback.textContent()).trim(), 'Copied');
  assert.equal(await readClipboard(), 'Sentinel clipboard text');

  // 2. Multi-image reference-only post (click): honest label, overwrites sentinel with 2 hub attachment URLs, shows feedback + toast.
  await multiCard.hover();
  const multiCopyBtn = multiCard.getByRole('button', { name: 'Copy reference links', exact: true });
  await multiCopyBtn.waitFor();
  assert.equal(await multiCopyBtn.isDisabled(), false);
  await multiCopyBtn.click();
  await toast.getByText('Reference links copied', { exact: true }).waitFor();
  await copyFeedback.waitFor();
  assert.equal((await copyFeedback.textContent()).trim(), 'Reference links copied');
  const expectedMultiLinks = [
    `${hub.baseURL}${img1.attachments[0].content_url}`,
    `${hub.baseURL}${img2.attachments[0].content_url}`
  ].join('\n');
  assert.equal(await readClipboard(), expectedMultiLinks);

  // Also verify keyboard Enter on the same reference-only post overwrites a restored sentinel value.
  await sentinelCard.hover();
  await sentinelCard.getByRole('button', { name: 'Copy content', exact: true }).click();
  assert.equal(await readClipboard(), 'Sentinel clipboard text');
  await multiCopyBtn.focus();
  await page.keyboard.press('Enter');
  await page.waitForFunction(async (expected) => (await navigator.clipboard.readText()) === expected, expectedMultiLinks);
  await toast.getByText('Reference links copied', { exact: true }).waitFor();

  // 3. Text-note reference-only post: copies referenced note body cleanly and shows "Copied".
  await noteRefCard.hover();
  const noteRefCopyBtn = noteRefCard.getByRole('button', { name: 'Copy reference content', exact: true });
  await noteRefCopyBtn.waitFor();
  await noteRefCopyBtn.click();
  await copyFeedback.filter({ hasText: /^Copied$/ }).waitFor();
  assert.equal((await copyFeedback.textContent()).trim(), 'Copied');
  assert.equal(await readClipboard(), 'Referenced composition checklist');

  // 4. Single-image reference-only post: available -> copies PNG pixels (overwriting sentinel),
  //    then deleting its source disables Copy with a clear accessible reason (never an enabled silent no-op).
  await sentinelCard.hover();
  await sentinelCard.getByRole('button', { name: 'Copy content', exact: true }).click();
  await page.waitForFunction(async () => (await navigator.clipboard.readText()) === 'Sentinel clipboard text');

  await soloCard.hover();
  const soloCopyBtn = soloCard.getByRole('button', { name: 'Copy referenced image', exact: true });
  await soloCopyBtn.waitFor();
  await soloCopyBtn.click();
  await copyFeedback.filter({ hasText: /^(Image copied|Reference link copied)$/ }).waitFor();
  const soloFeedbackText = (await copyFeedback.textContent()).trim();
  assert.ok(soloFeedbackText === 'Image copied' || soloFeedbackText === 'Reference link copied', soloFeedbackText);
  const clipAfterSolo = await page.evaluate(async () => {
    const items = await navigator.clipboard.read();
    const types = items.flatMap((it) => it.types);
    const text = await navigator.clipboard.readText().catch(() => '');
    return { types, text };
  });
  assert.notEqual(clipAfterSolo.text, 'Sentinel clipboard text', 'Single-image reference copy must overwrite previous clipboard contents');
  assert.ok(
    clipAfterSolo.types.includes('image/png') || clipAfterSolo.text.includes(imgSolo.attachments[0].content_url),
    `Expected image/png or attachment URL on clipboard, got ${JSON.stringify(clipAfterSolo)}`
  );

  // Now delete imgSolo's source post -> soloRefPost has NO available targets and NO caption.
  const delSolo = await page.request.delete(`/api/v1/items/${imgSolo.id}`);
  assert.ok(delSolo.ok());
  await soloCard.getByText('Referenced items unavailable', { exact: true }).waitFor();

  const unavailableCopyBtn = soloCard.locator('.card-actions button').first();
  assert.equal(await unavailableCopyBtn.isDisabled(), true, 'Copy button must be disabled when all referenced sources are unavailable');
  assert.match(await unavailableCopyBtn.getAttribute('aria-label') || '', /referenced items unavailable/i);
  assert.match(await unavailableCopyBtn.getAttribute('title') || '', /referenced items unavailable/i);

  // 5. Adding a caption to the reference post re-enables Copy as "Copy content", copies the caption, and shows "Copied".
  await patchJSON(`items/${soloRefPost.id}`, { body: 'Curated reference caption' });
  await soloCard.getByText('Curated reference caption', { exact: true }).waitFor();
  await soloCard.hover();
  const captionedCopyBtn = soloCard.getByRole('button', { name: 'Copy content', exact: true });
  await captionedCopyBtn.waitFor();
  assert.equal(await captionedCopyBtn.isDisabled(), false);
  await captionedCopyBtn.click();
  await copyFeedback.filter({ hasText: /^Copied$/ }).waitFor();
  assert.equal((await copyFeedback.textContent()).trim(), 'Copied');
  assert.equal(await readClipboard(), 'Curated reference caption');
});
