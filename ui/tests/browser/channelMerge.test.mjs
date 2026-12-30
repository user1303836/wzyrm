// Run with Playwright, CHROMIUM_PATH, and WZYRM_TEST_DAEMON pointing at a freshly built wzyrmd.
import assert from 'node:assert/strict';
import { createRequire } from 'node:module';
import { mkdir } from 'node:fs/promises';
import { join } from 'node:path';
import { after, before, test } from 'node:test';
import { renderWav } from '../../src/lib/sampler/dsp/renderWav.ts';
import { defaultPatch } from '../../src/lib/sampler/types.ts';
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

  await nameField.focus();
  await page1.keyboard.down('Enter');
  const confirm = modal.locator('[data-confirm-merge-channels="true"]');
  await confirm.waitFor();
  await page1.keyboard.down('Enter');
  assert.ok(await modal.getByRole('button', { name: 'Back' }).evaluate(el => el === document.activeElement));
  await confirm.focus();
  await page1.keyboard.down('Enter');
  await page1.keyboard.up('Enter');
  assert.ok(await confirm.isEnabled());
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

test('red-team regressions: HTTP abort after server merge, live SampleEditor remap, and Undo toast preservation', async (t) => {
  // 1. CHAOS-UI-01 & CHAOS-UI-02: HTTP response drops after server commits + WS arrives.
  const dropA = await createChan('Drop A');
  const dropB = await createChan('Drop B');
  await postItem(dropA.slug, { body: 'Drop A item' });
  await postItem(dropB.slug, { body: 'Drop B item' });

  const page = await openPage(t, 'light');
  const rail = page.locator('[data-wzyrm-part="rail"]');
  await rail.locator(`[data-channel-drop-slug="${dropA.slug}"]`).click({ modifiers: [modKey] });
  await rail.locator(`[data-channel-drop-slug="${dropB.slug}"]`).click({ modifiers: [modKey] });
  await rail.locator(`[data-channel-drop-slug="${dropA.slug}"]`).click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'Merge 2 channels…' }).click();
  const modal = page.locator('[data-merge-channels-modal="true"]');
  await modal.waitFor();
  await modal.getByLabel('Merged channel name').fill('Drop Merged');
  await page.waitForFunction(() => {
    const btn = document.querySelector('[data-merge-channels-modal="true"] button[type="submit"]');
    return btn && !btn.hasAttribute('disabled');
  });
  await modal.getByRole('button', { name: 'Review merge' }).click();

  // Forward merge to server so it commits & publishes WS, then abort HTTP response.
  let resolveRouteDone;
  const routeDone = new Promise((r) => { resolveRouteDone = r; });
  await page.route('**/api/v1/channels/merge', async (route) => {
    try {
      const req = route.request();
      const res = await api.post('/api/v1/channels/merge', {
        data: JSON.parse(req.postData() || '{}'),
        headers: { 'X-Wzyrm-Client': req.headers()['x-wzyrm-client'] || '' }
      });
      assert.equal(res.status(), 200);
      await new Promise((r) => setTimeout(r, 80));
      await route.abort('failed').catch(() => {});
    } finally {
      resolveRouteDone();
    }
  });
  await modal.locator('[data-confirm-merge-channels="true"]').click();
  await modal.waitFor({ state: 'detached' });
  await routeDone;
  await page.waitForURL('**/#channel/drop-merged');
  await page.locator('main article').filter({ hasText: 'Drop A item' }).waitFor();
  await page.locator('main article').filter({ hasText: 'Drop B item' }).waitFor();
  await page.unroute('**/api/v1/channels/merge');

  // 2. CHAOS-UI-03b: Open SampleEditor updates Save target label & channel_id live across merge.
  const audioA = await createChan('Audio Src A');
  const audioB = await createChan('Audio Src B');
  const wavBytes = Buffer.from(renderWav({ left: new Float32Array(24000), right: new Float32Array(24000), sampleRate: 48000 }, defaultPatch(0.5), 16));
  const audioRes = await api.post(`/api/v1/channels/${audioA.slug}/items`, {
    multipart: {
      body: 'Drum loop take',
      files: { name: 'loop.wav', mimeType: 'audio/wav', buffer: wavBytes }
    }
  });
  assert.equal(audioRes.status(), 201);
  await rail.locator(`[data-channel-drop-slug="${audioA.slug}"]`).click();
  await page.waitForURL(`**/#channel/${audioA.slug}`);
  await page.getByRole('button', { name: /Sample Editor/i }).first().click();
  const editor = page.locator('[data-wzyrm-part="sample-editor"]');
  await editor.waitFor();
  await editor.getByRole('button', { name: `Save to #${audioA.slug}` }).waitFor();

  const mergeAudioRes = await api.post('/api/v1/channels/merge', {
    data: { source_channel_ids: [audioA.id, audioB.id], name: 'Audio Merged' }
  });
  assert.equal(mergeAudioRes.status(), 200);
  const saveMergedBtn = editor.getByRole('button', { name: 'Save to #audio-merged' });
  await saveMergedBtn.waitFor();
  await editor.getByRole('button', { name: /Close Sample Editor/i }).click();
  await editor.waitFor({ state: 'detached' });

  // 3. CHAOS-UI-04a: Remote merge does NOT clobber an active Delete Undo toast.
  const undoA = await createChan('Undo A');
  const undoB = await createChan('Undo B');
  const doomed = await postItem(undoA.slug, { body: 'Post to delete and undo across merge' });
  await rail.locator(`[data-channel-drop-slug="${undoA.slug}"]`).click();
  await page.waitForURL(`**/#channel/${undoA.slug}`);
  const doomedCard = page.locator(`article[data-item-id="${doomed.id}"]`);
  await doomedCard.waitFor();
  await doomedCard.click({ button: 'right' });
  await page.getByRole('menuitem', { name: /^Delete/i }).click();
  const undoBtn = page.getByRole('button', { name: 'Undo', exact: true });
  await undoBtn.waitFor();

  const mergeUndoRes = await api.post('/api/v1/channels/merge', {
    data: { source_channel_ids: [undoA.id, undoB.id], name: 'Undo Merged' }
  });
  assert.equal(mergeUndoRes.status(), 200);
  await page.waitForURL('**/#channel/undo-merged');
  // Undo toast MUST still be visible and clickable!
  assert.equal(await undoBtn.isVisible(), true);
  await undoBtn.click();
  await page.locator(`article[data-item-id="${doomed.id}"]`).waitFor();

  // 4. R2-7: Accented & CJK "Keep name" reuses existing source channel ID/slug & rejects unselected twins.
  const cafe = await createChan('Café');
  const jp = await createChan('日本語');
  const intlOther = await createChan('Intl Other');
  await postItem(cafe.slug, { body: 'Espresso note' });
  await postItem(intlOther.slug, { body: 'Matcha note' });
  await rail.locator(`[data-channel-drop-slug="${cafe.slug}"]`).waitFor();
  await rail.locator(`[data-channel-drop-slug="${intlOther.slug}"]`).waitFor();

  await rail.locator(`[data-channel-drop-slug="${cafe.slug}"]`).click({ modifiers: [modKey] });
  await rail.locator(`[data-channel-drop-slug="${intlOther.slug}"]`).click({ modifiers: [modKey] });
  await rail.locator(`[data-channel-drop-slug="${cafe.slug}"]`).click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'Merge 2 channels…' }).click();
  await modal.waitFor();

  // Typing unselected CJK twin "日本語" must be rejected!
  await modal.getByLabel('Merged channel name').fill(jp.name);
  await modal.getByText(/already exists/i).waitFor();
  assert.equal(await modal.getByRole('button', { name: 'Review merge' }).isDisabled(), true);

  // Clicking "Keep name: #Café" reuses Café's exact stored slug ("caf") with zero flip!
  await modal.getByRole('button', { name: `#${cafe.name}` }).click();
  await modal.locator('[data-merge-slug-preview]').filter({ hasText: new RegExp(`Reuses #${cafe.slug}`, 'i') }).waitFor();
  await page.waitForFunction(() => {
    const btn = document.querySelector('[data-merge-channels-modal="true"] button[type="submit"]');
    return btn && !btn.hasAttribute('disabled');
  });
  await modal.getByRole('button', { name: 'Review merge' }).click();
  await modal.locator('[data-confirm-merge-channels="true"]').click();
  await modal.waitFor({ state: 'detached' });
  await page.waitForURL(`**/#channel/${cafe.slug}`);
  await page.locator('main article').filter({ hasText: 'Espresso note' }).waitFor();
  await page.locator('main article').filter({ hasText: 'Matcha note' }).waitFor();

  // 5. R5-UI-CONTEXTMENU: Open right-click ContextMenu on a source channel closes on remote merge.
  const ctxA = await createChan('Ctx Menu A');
  const ctxB = await createChan('Ctx Menu B');
  await rail.locator(`[data-channel-drop-slug="${ctxA.slug}"]`).waitFor();
  await rail.locator(`[data-channel-drop-slug="${ctxA.slug}"]`).click({ button: 'right' });
  const ctxMenu = page.locator('[role="menu"]');
  await ctxMenu.waitFor();
  await ctxMenu.getByRole('menuitem', { name: /Rename Channel/i }).waitFor();

  const mergeCtxRes = await api.post('/api/v1/channels/merge', {
    data: { source_channel_ids: [ctxA.id, ctxB.id], name: 'Ctx Menu Merged' }
  });
  assert.equal(mergeCtxRes.status(), 200);
  await ctxMenu.waitFor({ state: 'detached' });
  await rail.locator('[data-channel-drop-slug="ctx-menu-merged"]').waitFor();
});

test('merge review fits source names and counts on phones and refreshes live totals', async t => {
  const a = await createChan('Café Review');
  const b = await createChan('Arrivals');
  const parent = await postItem(a.slug, { body: 'Notes', pinned: true });
  const thread = await (await api.post('/api/v1/channels/' + a.slug + '/threads', {
    data: { title: 'Responses', parent_item_id: parent.id }
  })).json();
  await postItem(a.slug, { body: 'A reply', thread_id: thread.id });
  const deleted = await postItem(a.slug, { body: 'Removed' });
  assert.ok((await api.delete('/api/v1/items/' + deleted.id)).ok());
  await postItem(b.slug, { body: 'Second channel' });
  const page = await openPage(t);
  const row = channel => page.locator('[data-wzyrm-part="rail"] [data-channel-drop-slug="' + channel.slug + '"]');
  for (const channel of [a, b]) await row(channel).click({ modifiers: [modKey] });
  await row(a).click({ button: 'right' });
  await page.getByRole('menuitem', { name: 'Merge 2 channels…' }).click();
  const modal = page.locator('[data-merge-channels-modal]');
  await modal.getByLabel('Merged channel name').fill('Studio Review');
  const counts = modal.getByText(/1 post · 1 reply · 1 thread · 1 pinned · 1 in Trash/);
  await counts.waitFor();
  await page.setViewportSize({ width: 390, height: 844 });
  await t.test('source name and all counts stay in view', async () => {
    assert.ok(await counts.evaluate(el => {
      const row = el.parentElement;
      const name = row.querySelector('span span').getBoundingClientRect();
      const label = el.getBoundingClientRect();
      return name.width > 20 && row.scrollWidth <= row.clientWidth && label.right <= row.getBoundingClientRect().right + 1;
    }));
  });
  await page.setViewportSize({ width: 1360, height: 860 });
  await modal.getByRole('button', { name: 'Review merge' }).click();
  await modal.getByText('2 posts', { exact: true }).waitFor();
  const confirmation = modal.locator('[data-confirm-merge-channels]');
  let gated = false;
  await page.route('**/channels/merge/preview', async route => {
    gated = await confirmation.isDisabled();
    await route.continue();
  });
  await postItem(b.slug, { body: 'Added during confirmation' });
  await modal.getByText('3 posts', { exact: true }).waitFor();
  await modal.locator('[data-confirm-merge-channels]:enabled').waitFor();
  assert.ok(gated);
  await modal.getByText('1 reply', { exact: true }).waitFor();
});

test('a purged upload receipt follows channel merges without matching an unrelated channel', async () => {
  const src = await createChan('Memo Source');
  const other = await createChan('Memo Notes');
  const bytes = Buffer.from('private memo');
  const created = await api.post('/api/v1/uploads', { data: { filename: 'memo.txt', total_size: bytes.length } });
  assert.equal(created.status(), 201);
  const { id } = await created.json();
  const path = '/api/v1/uploads/' + id;
  assert.ok((await api.patch(path, { data: bytes, headers: { 'X-Upload-Offset': '0' } })).ok());
  assert.ok((await api.post(path + '/complete')).ok());
  const data = { body: 'memo', upload_ids: [id], capture_id: 'merge-memo' };
  const item = await postItem(src.id, data);
  const merged = await api.post('/api/v1/channels/merge', {
    data: { source_channel_ids: [src.id, other.id], name: 'Memo Collection' }
  });
  assert.equal(merged.status(), 200);
  const target = (await merged.json()).target_channel;
  assert.ok((await api.delete('/api/v1/items/' + item.id)).ok());
  assert.ok((await api.delete('/api/v1/trash/item/' + item.id)).ok());
  const retry = channel => api.post('/api/v1/channels/' + channel + '/items', { data });
  assert.equal((await retry('general')).status(), 409);
  for (const channel of [src.id, target.id]) {
    const res = await retry(channel);
    assert.equal(res.status(), 410, await res.text());
    assert.equal((await res.json()).code, 'capture_deleted');
  }
});
