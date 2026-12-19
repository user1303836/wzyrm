// Run with Playwright, CHROMIUM_PATH, and WZYRM_TEST_DAEMON pointing at a freshly built wzyrmd.
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { mkdir } from 'node:fs/promises';
import { join } from 'node:path';
import { after, before, test } from 'node:test';
import { startHub } from './hub.mjs';

const { chromium, request } = createRequire(import.meta.url)('playwright');
const modKey = process.platform === 'darwin' ? 'Meta' : 'Control';
const screenshotDir = process.env.MERGE_SCREENSHOT_DIR || '';
let hub, browser, api;

async function shot(page, name) {
  if (!screenshotDir) return;
  await mkdir(screenshotDir, { recursive: true });
  await page.screenshot({ path: join(screenshotDir, name), fullPage: false });
}

async function createChan(name) {
  const res = await api.post('/api/v1/channels', { data: { name } });
  assert.equal(res.status(), 201);
  return res.json();
}

async function postItem(channel, data) {
  const res = await api.post(`/api/v1/channels/${encodeURIComponent(channel)}/items`, { data });
  assert.equal(res.status(), 201);
  return res.json();
}

async function openPage(t, theme = 'light', width = 1360, height = 860) {
  const context = await browser.newContext({
    baseURL: hub.baseURL,
    viewport: { width, height },
    serviceWorkers: 'block'
  });
  const page = await context.newPage();
  const errors = [];
  page.on('pageerror', (err) => errors.push(err.message));
  page.setDefaultTimeout(7000);
  t.after(async () => {
    await context.close();
    assert.deepEqual(errors, []);
  });
  assert.ok((await api.put('/api/v1/prefs', { data: { theme } })).ok());
  await page.goto('/');
  await page.locator('main textarea').waitFor();
  await page.getByTitle('Hub connection & Tailscale setup').filter({ hasText: /Local|Connected/ }).waitFor();
  return page;
}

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

test('multi-select sidebar, validation, 2-step merge modal, chronological order, shelf, drafts, threads, trash & multi-tab sync (Light & Dark)', async (t) => {
  const alpha = await createChan('Alpha Notes');
  const beta = await createChan('Beta Sketches');
  const keepMe = await createChan('Keep Separate');

  // Interleaved chronological items across alpha and beta.
  const a1 = await postItem(alpha.slug, { body: '01 First in alpha', pinned: true });
  await new Promise((r) => setTimeout(r, 15));
  const b1 = await postItem(beta.slug, { body: '02 Second in beta' });
  await new Promise((r) => setTimeout(r, 15));
  const a2 = await postItem(alpha.slug, { body: '03 Third in alpha (thread root)' });
  const thRes = await api.post(`/api/v1/channels/${alpha.slug}/threads`, {
    data: { title: 'Design discussion', parent_item_id: a2.id }
  });
  assert.equal(thRes.status(), 201);
  const thread = await thRes.json();
  await postItem(alpha.slug, { body: 'Thread reply before merge', thread_id: thread.id });
  await new Promise((r) => setTimeout(r, 15));
  const b2 = await postItem(beta.slug, { body: '04 Fourth in beta', pinned: true });
  const deletedInBeta = await postItem(beta.slug, { body: '05 Soft deleted in beta' });
  assert.ok((await api.delete(`/api/v1/items/${deletedInBeta.id}`)).ok());
  await postItem(keepMe.slug, { body: 'Untouched item in keep-separate' });

  // Open Tab 1 (Light theme) and Tab 2 (simulating another open window/device).
  const page1 = await openPage(t, 'light');
  const page2 = await openPage(t, 'light');

  const rail1 = page1.locator('[data-wzyrm-part="rail"]');
  const rail2 = page2.locator('[data-wzyrm-part="rail"]');

  // Tab 2: type unsent drafts in alpha & beta, put a1 on Shelf, open ThreadDrawer on a2.
  await rail2.locator(`[data-channel-drop-slug="${alpha.slug}"]`).click();
  await page2.waitForURL(`**/#channel/${alpha.slug}`);
  await page2.locator(`article[data-item-id="${a1.id}"]`).waitFor();
  await page2.locator('main textarea').fill('Unsent alpha thought');
  await page2.waitForTimeout(260);

  // Add a1 to Shelf on Tab 2.
  const cardA1 = page2.locator(`article[data-item-id="${a1.id}"]`);
  await cardA1.hover();
  await cardA1.click({ button: 'right' });
  await page2.getByRole('menuitem', { name: /Add to Shelf/i }).click();
  await page2.locator('[data-wzyrm-part="shelf"]').waitFor();

  // Visit beta on Tab 2 and type an unsent draft too (also populates navHistory).
  await rail2.locator(`[data-channel-drop-slug="${beta.slug}"]`).click();
  await page2.waitForURL(`**/#channel/${beta.slug}`);
  await page2.locator(`article[data-item-id="${b1.id}"]`).waitFor();
  await page2.locator('main textarea').fill('Unsent beta thought');
  await page2.waitForTimeout(260);

  // Return Tab 2 to alpha and open ThreadDrawer on a2!
  await rail2.locator(`[data-channel-drop-slug="${alpha.slug}"]`).click();
  await page2.waitForURL(`**/#channel/${alpha.slug}`);
  await page2.locator(`article[data-item-id="${a2.id}"]`).getByRole('button', { name: /1 repl/i }).click();
  await page2.locator('[data-wzyrm-part="thread-drawer"]').waitFor();
  await page2.locator('[data-wzyrm-part="thread-drawer"]').getByText('Thread reply before merge').waitFor();

  // Tab 1: Test multi-select with Cmd/Ctrl-click + Scratchpad exclusion + Escape clear.
  const alphaRow = rail1.locator(`[data-channel-drop-slug="${alpha.slug}"]`);
  const betaRow = rail1.locator(`[data-channel-drop-slug="${beta.slug}"]`);
  const scratchRow = rail1.locator('[data-channel-drop-slug="_"]');
  const keepRow = rail1.locator(`[data-channel-drop-slug="${keepMe.slug}"]`);

  await alphaRow.click({ modifiers: [modKey] });
  await betaRow.click({ modifiers: [modKey] });
  // Scratchpad must NEVER be selectable.
  await scratchRow.click({ modifiers: [modKey] });
  assert.equal(await alphaRow.getAttribute('data-channel-selected'), 'true');
  assert.equal(await betaRow.getAttribute('data-channel-selected'), 'true');
  assert.equal(await scratchRow.getAttribute('data-channel-selected'), null);
  await rail1.locator('[data-sidebar-merge-bar="true"]').waitFor();

  // Escape clears multi-selection cleanly.
  await page1.keyboard.press('Escape');
  assert.equal(await alphaRow.getAttribute('data-channel-selected'), null);
  assert.equal(await rail1.locator('[data-sidebar-merge-bar="true"]').count(), 0);

  // Shift-click range selection: click alpha (navigates), then Shift-click beta.
  await alphaRow.click();
  await page1.waitForURL(`**/#channel/${alpha.slug}`);
  await betaRow.click({ modifiers: ['Shift'] });
  assert.equal(await alphaRow.getAttribute('data-channel-selected'), 'true');
  assert.equal(await betaRow.getAttribute('data-channel-selected'), 'true');

  // Right-click unselected keep-separate -> normal single-channel menu (NO merge option).
  await keepRow.click({ button: 'right' });
  await page1.getByRole('menuitem', { name: 'Rename Channel' }).waitFor();
  assert.equal(await page1.getByRole('menuitem', { name: /Merge .* channels/i }).count(), 0);
  await page1.keyboard.press('Escape');

  // Right-click selected alpha -> shows "Merge 2 channels…".
  await alphaRow.click({ button: 'right' });
  const mergeMenuItem = page1.getByRole('menuitem', { name: 'Merge 2 channels…' });
  await mergeMenuItem.waitFor();
  await shot(page1, 'merge-01-light-sidebar-multiselect.png');
  await mergeMenuItem.click();

  // MergeChannelsModal opens.
  const modal = page1.locator('[data-merge-channels-modal="true"]');
  await modal.waitFor();
  const nameField = modal.getByLabel('Merged channel name');
  await nameField.waitFor();

  // Test collision validation against unselected existing channel.
  await nameField.fill('Keep Separate');
  await modal.getByRole('alert').filter({ hasText: /already exists/i }).waitFor();
  assert.equal(await modal.getByRole('button', { name: 'Review merge' }).isDisabled(), true);

  // Test Go-exact punctuation slugify ("Dan's v2.0" -> "#dans-v20") with zero jump,
  // and verify Review merge stays gated while preview debounce is in flight!
  await nameField.fill("Dan's v2.0");
  assert.equal(await modal.getByRole('button', { name: 'Review merge' }).isDisabled(), true);
  await modal.locator('[data-merge-slug-preview]').filter({ hasText: /Creates #dans-v20/i }).waitFor();
  await page1.waitForFunction(() => {
    const btn = document.querySelector('[data-merge-channels-modal="true"] button[type="submit"]');
    return btn && !btn.hasAttribute('disabled');
  });
  // Verify symbol-only name ("🔥") is accepted and resolves deterministic server ch-<hex> slug.
  await nameField.fill('🔥');
  await modal.locator('[data-merge-slug-preview]').filter({ hasText: /Creates #ch-[0-9a-f]{6}/i }).waitFor();

  // Test one-click Keep Name chip, then type a brand-new merged name.
  await modal.getByRole('button', { name: `#${alpha.name}` }).click();
  assert.equal(await nameField.inputValue(), alpha.name);
  await modal.locator('[data-merge-slug-preview]').filter({ hasText: /Reuses/i }).waitFor();

  await nameField.fill('Studio Archive');
  await modal.locator('[data-merge-slug-preview]').filter({ hasText: /Creates #studio-archive/i }).waitFor();
  await page1.waitForTimeout(200);
  await shot(page1, 'merge-02-light-modal-configure.png');

  // Step 2: explicit confirmation.
  await modal.getByRole('button', { name: 'Review merge' }).click();
  await modal.locator('[data-confirm-merge-channels="true"]').waitFor();
  await shot(page1, 'merge-03-light-modal-confirm.png');

  // Execute merge!
  await modal.locator('[data-confirm-merge-channels="true"]').click();
  await modal.waitFor({ state: 'detached' });

  // Tab 1 lands on #studio-archive with exact chronological order!
  await page1.waitForURL('**/#channel/studio-archive');
  await page1.locator(`article[data-item-id="${a1.id}"]`).waitFor();
  await page1.locator(`article[data-item-id="${b2.id}"]`).waitFor();
  const orderedIds = await page1.locator('main article[data-item-id]').evaluateAll(
    (els) => els.map((el) => el.getAttribute('data-item-id'))
  );
  assert.deepEqual(orderedIds, [a1.id, b1.id, a2.id, b2.id]);
  await shot(page1, 'merge-04-light-post-merge.png');

  // Verify Tab 2 synced live via WS:
  // 1. Navigated from #alpha -> #studio-archive automatically
  await page2.waitForURL('**/#channel/studio-archive');
  // 2. ThreadDrawer stayed open and allows posting a reply after merge!
  const drawer2 = page2.locator('[data-wzyrm-part="thread-drawer"]');
  await drawer2.waitFor();
  await drawer2.locator('textarea').fill('Reply posted after merge');
  await drawer2.locator('textarea').press('Enter');
  await drawer2.getByText('Reply posted after merge').waitFor();
  // 3. Unsent drafts from BOTH alpha and beta were combined without loss!
  const combinedDraft = await page2.locator('main textarea').inputValue();
  assert.match(combinedDraft, /Unsent alpha thought/);
  assert.match(combinedDraft, /Unsent beta thought/);
  // 4. Shelf item stayed intact and its channel badge updated to #studio-archive!
  await page2.getByRole('button', { name: 'Browse shelf' }).click();
  await page2.locator('[data-wzyrm-part="shelf"]').getByText('#studio-archive').waitFor();
  await page2.keyboard.press('Escape');

  // 5. Restore soft-deleted item from Recently Deleted -> lands cleanly in #studio-archive!
  await rail1.getByRole('button', { name: /Recently Deleted/i }).click();
  const trash = page1.locator('[data-wzyrm-part="trash"]');
  await trash.waitFor();
  await trash.getByText('#studio-archive').waitFor();
  await trash.getByRole('button', { name: 'Restore' }).first().click();
  await page1.keyboard.press('Escape');
  await page1.locator(`article[data-item-id="${deletedInBeta.id}"]`).waitFor();

  // Switch to Dark theme and verify multi-select + modal + post-merge in Dark theme!
  const extra = await createChan('Dark Mix');
  await postItem(extra.slug, { body: '06 Dark theme capture' });
  const darkPage = await openPage(t, 'dark');
  const darkRail = darkPage.locator('[data-wzyrm-part="rail"]');
  await darkRail.locator('[data-channel-drop-slug="studio-archive"]').click({ modifiers: [modKey] });
  await darkRail.locator(`[data-channel-drop-slug="${extra.slug}"]`).click({ modifiers: [modKey] });
  await darkRail.locator('[data-channel-drop-slug="studio-archive"]').click({ button: 'right' });
  await darkPage.getByRole('menuitem', { name: 'Merge 2 channels…' }).waitFor();
  await shot(darkPage, 'merge-05-dark-sidebar-multiselect.png');
  await darkPage.getByRole('menuitem', { name: 'Merge 2 channels…' }).click();
  const darkModal = darkPage.locator('[data-merge-channels-modal="true"]');
  await darkModal.waitFor();
  // Keep existing source channel name ("Studio Archive") -> tests reused_target_id: true!
  await darkModal.getByRole('button', { name: '#Studio Archive' }).click();
  await darkModal.locator('[data-merge-slug-preview]').filter({ hasText: /Reuses #studio-archive/i }).waitFor();
  await darkPage.waitForTimeout(200);
  await shot(darkPage, 'merge-06-dark-modal.png');
  await darkModal.getByRole('button', { name: 'Review merge' }).click();
  await darkModal.locator('[data-confirm-merge-channels="true"]').click();
  await darkModal.waitFor({ state: 'detached' });
  await darkPage.waitForURL('**/#channel/studio-archive');
  await darkPage.locator('main article').filter({ hasText: '06 Dark theme capture' }).waitFor();
  await shot(darkPage, 'merge-07-dark-post-merge.png');
});
